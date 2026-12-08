// Package oidctest is a fake OpenID Connect provider for tests: discovery,
// keys, an authorize endpoint that signs in whoever the test says, and a
// token endpoint that checks the client and PKCE and hands out id_tokens.
package oidctest

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	jose "github.com/go-jose/go-jose/v4"
)

// RedirectHost is the one host the provider sends a browser back to, over
// https, as a real provider sends it back only to a registered redirect URI:
// the made-up host every test names in its redirect_uri.
const RedirectHost = "ci.example.com"

// Provider is the fake provider. Its issuer is its server's URL, and
// TokenCalls counts the calls to its token endpoint, good or not.
type Provider struct {
	Issuer, ClientID, ClientSecret string
	TokenCalls                     atomic.Int64

	srv *httptest.Server
	t   *testing.T

	mu         sync.Mutex
	key        signingKey
	stranger   bool
	next       map[string]any
	codes      map[string]grant
	authorized url.Values
	keyCount   int
}

type signingKey struct {
	kid string
	alg jose.SignatureAlgorithm
	key crypto.Signer
}

type grant struct {
	redirect, challenge, nonce string
	claims                     map[string]any
}

// New starts a provider whose client is clientID with secret, signing with
// an RS256 key.
func New(t *testing.T, clientID, secret string) *Provider {
	t.Helper()
	p := &Provider{ClientID: clientID, ClientSecret: secret, t: t, codes: map[string]grant{}}
	p.key = p.newKey(jose.RS256)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /.well-known/openid-configuration", p.discovery)
	mux.HandleFunc("GET /jwks", p.jwks)
	mux.HandleFunc("GET /authorize", p.authorize)
	mux.HandleFunc("POST /token", p.token)
	p.srv = httptest.NewServer(mux)
	p.Issuer = p.srv.URL
	t.Cleanup(p.srv.Close)
	return p
}

func (p *Provider) newKey(alg jose.SignatureAlgorithm) signingKey {
	p.keyCount++
	kid := "key-" + strconv.Itoa(p.keyCount)
	var key crypto.Signer
	var err error
	if alg == jose.ES256 {
		key, err = ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	} else {
		key, err = rsa.GenerateKey(rand.Reader, 2048)
	}
	if err != nil {
		p.t.Fatal(err)
	}
	return signingKey{kid: kid, alg: alg, key: key}
}

// SignIn sets the claims of whoever signs in next. The provider fills in
// iss, aud, iat, exp and nonce unless claims set them.
func (p *Provider) SignIn(claims map[string]any) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.next = maps.Clone(claims)
}

// Rotate signs with a new key of alg from now on and publishes only it.
func (p *Provider) Rotate(alg jose.SignatureAlgorithm) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.key = p.newKey(alg)
}

// SignWithAStrangerKey signs the next id_tokens with a key the JWKS does
// not hold, under the published key's id.
func (p *Provider) SignWithAStrangerKey() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.stranger = true
}

// Authorized is the query of the last authorize request.
func (p *Provider) Authorized() url.Values {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.authorized
}

func (p *Provider) discovery(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, map[string]string{
		"issuer": p.Issuer, "authorization_endpoint": p.Issuer + "/authorize",
		"token_endpoint": p.Issuer + "/token", "jwks_uri": p.Issuer + "/jwks",
	})
}

func (p *Provider) jwks(w http.ResponseWriter, _ *http.Request) {
	p.mu.Lock()
	k := p.key
	p.mu.Unlock()
	writeJSON(w, jose.JSONWebKeySet{Keys: []jose.JSONWebKey{{Key: k.key.Public(), KeyID: k.kid, Algorithm: string(k.alg), Use: "sig"}}})
}

func (p *Provider) authorize(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	p.mu.Lock()
	p.authorized = q
	claims := p.next
	p.mu.Unlock()
	redirect, err := url.Parse(q.Get("redirect_uri"))
	if err != nil || q.Get("client_id") != p.ClientID || q.Get("response_type") != "code" || q.Get("code_challenge_method") != "S256" {
		http.Error(w, "bad authorize request", http.StatusBadRequest)
		return
	}
	if redirect.Hostname() != RedirectHost || redirect.Scheme != "https" {
		http.Error(w, "redirect_uri is not registered", http.StatusBadRequest)
		return
	}
	back := redirect.Query()
	back.Set("state", q.Get("state"))
	if claims == nil {
		back.Set("error", "access_denied")
	} else {
		code := rand.Text()
		p.mu.Lock()
		p.codes[code] = grant{redirect: q.Get("redirect_uri"), challenge: q.Get("code_challenge"), nonce: q.Get("nonce"), claims: claims}
		p.mu.Unlock()
		back.Set("code", code)
	}
	redirect.RawQuery = back.Encode()
	http.Redirect(w, r, redirect.String(), http.StatusFound)
}

func (p *Provider) token(w http.ResponseWriter, r *http.Request) {
	p.TokenCalls.Add(1)
	id, secret, ok := r.BasicAuth()
	if ok {
		id, _ = url.QueryUnescape(id)
		secret, _ = url.QueryUnescape(secret)
	}
	if !ok || id != p.ClientID || secret != p.ClientSecret {
		w.WriteHeader(http.StatusUnauthorized)
		writeJSON(w, map[string]string{"error": "invalid_client"})
		return
	}
	code := r.PostFormValue("code")
	p.mu.Lock()
	g, found := p.codes[code]
	delete(p.codes, code)
	p.mu.Unlock()
	sum := sha256.Sum256([]byte(r.PostFormValue("code_verifier")))
	if !found || r.PostFormValue("grant_type") != "authorization_code" || r.PostFormValue("redirect_uri") != g.redirect ||
		base64.RawURLEncoding.EncodeToString(sum[:]) != g.challenge {
		w.WriteHeader(http.StatusBadRequest)
		writeJSON(w, map[string]string{"error": "invalid_grant"})
		return
	}
	writeJSON(w, map[string]string{"access_token": "an-access-token", "token_type": "Bearer", "id_token": p.IDToken(g.nonce, g.claims)})
}

// IDToken signs claims as the provider would for nonce.
func (p *Provider) IDToken(nonce string, claims map[string]any) string {
	full := map[string]any{"iss": p.Issuer, "aud": p.ClientID, "iat": time.Now().Unix(), "exp": time.Now().Add(5 * time.Minute).Unix(), "nonce": nonce}
	maps.Copy(full, claims)
	payload, err := json.Marshal(full)
	if err != nil {
		p.t.Fatal(err)
	}
	p.mu.Lock()
	k := p.key
	if p.stranger {
		k = p.newKey(k.alg)
		k.kid = p.key.kid
	}
	p.mu.Unlock()
	signer, err := jose.NewSigner(jose.SigningKey{Algorithm: k.alg, Key: jose.JSONWebKey{Key: k.key, KeyID: k.kid}}, nil)
	if err != nil {
		p.t.Fatal(err)
	}
	jws, err := signer.Sign(payload)
	if err != nil {
		p.t.Fatal(err)
	}
	raw, err := jws.CompactSerialize()
	if err != nil {
		p.t.Fatal(err)
	}
	return raw
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}
