package oidc

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	jose "github.com/go-jose/go-jose/v4"
)

const (
	discoveryFor = time.Hour
	clockSkew    = time.Minute
	scopes       = "openid email profile"
)

var algorithms = []jose.SignatureAlgorithm{jose.RS256, jose.ES256}

// Provider is what the client needs of a provider: its issuer and kipp's
// client there, the secret opened.
type Provider struct {
	Issuer, ClientID, ClientSecret string
}

// Request is what one sign-in carries from its start to its callback.
type Request struct {
	State, Nonce, Verifier string
}

// NewRequest makes a sign-in's random state, nonce and PKCE verifier.
func NewRequest() Request {
	return Request{State: rand.Text(), Nonce: rand.Text(), Verifier: rand.Text() + rand.Text()}
}

// Claims are an id_token's claims, checked.
type Claims map[string]any

// Subject is the sub claim: who the person is at the provider.
func (c Claims) Subject() string {
	s, _ := c["sub"].(string)
	return s
}

// AuthTime is the auth_time claim, when the person last gave the provider
// their credentials; false when the id_token has none.
func (c Claims) AuthTime() (time.Time, bool) {
	n, ok := c["auth_time"].(float64)
	if !ok {
		return time.Time{}, false
	}
	return time.Unix(int64(n), 0), true
}

// Client signs people in at providers. It keeps each provider's discovery
// document for an hour and its keys until an id_token names one it does
// not hold.
type Client struct {
	hc  *http.Client
	now func() time.Time

	mu    sync.Mutex
	docs  map[string]cachedDiscovery
	jwks  map[string]*jose.JSONWebKeySet
	fetch sync.Mutex
}

type cachedDiscovery struct {
	doc *Discovery
	at  time.Time
}

// NewClient makes a client that calls providers with hc, NewHTTPClient
// when nil.
func NewClient(hc *http.Client) *Client {
	if hc == nil {
		hc = NewHTTPClient()
	}
	return &Client{hc: hc, now: time.Now, docs: map[string]cachedDiscovery{}, jwks: map[string]*jose.JSONWebKeySet{}}
}

// Discovery is the provider's discovery document, read again once it is
// an hour old.
func (c *Client) Discovery(ctx context.Context, issuer string) (*Discovery, error) {
	c.mu.Lock()
	cached, ok := c.docs[issuer]
	c.mu.Unlock()
	if ok && c.now().Sub(cached.at) < discoveryFor {
		return cached.doc, nil
	}
	doc, err := Discover(ctx, c.hc, issuer)
	if err != nil {
		return nil, err
	}
	c.mu.Lock()
	c.docs[issuer] = cachedDiscovery{doc: doc, at: c.now()}
	c.mu.Unlock()
	return doc, nil
}

// AuthURL is where the browser goes to sign in: an authorization code
// request with PKCE S256, the request's state and nonce, and extra.
func (c *Client) AuthURL(ctx context.Context, p Provider, redirectURI string, req Request, extra url.Values) (string, error) {
	doc, err := c.Discovery(ctx, p.Issuer)
	if err != nil {
		return "", err
	}
	u, err := url.Parse(doc.AuthorizationEndpoint)
	if err != nil {
		return "", err
	}
	q := u.Query()
	maps.Copy(q, extra)
	sum := sha256.Sum256([]byte(req.Verifier))
	for k, v := range map[string]string{
		"response_type": "code", "client_id": p.ClientID, "redirect_uri": redirectURI, "scope": scopes,
		"state": req.State, "nonce": req.Nonce, "code_challenge": base64.RawURLEncoding.EncodeToString(sum[:]),
		"code_challenge_method": "S256",
	} {
		q.Set(k, v)
	}
	u.RawQuery = q.Encode()
	return u.String(), nil
}

// Redeem exchanges code at the token endpoint, with HTTP Basic client
// authentication and the request's verifier, and returns the claims of the
// id_token once its signature, issuer, audience, expiry and nonce hold.
func (c *Client) Redeem(ctx context.Context, p Provider, redirectURI, code string, req Request) (Claims, error) {
	doc, err := c.Discovery(ctx, p.Issuer)
	if err != nil {
		return nil, err
	}
	raw, err := c.exchange(ctx, doc.TokenEndpoint, p, redirectURI, code, req.Verifier)
	if err != nil {
		return nil, err
	}
	return c.verify(ctx, doc.JWKSURI, p, raw, req.Nonce)
}

func (c *Client) exchange(ctx context.Context, endpoint string, p Provider, redirectURI, code, verifier string) (string, error) {
	form := url.Values{"grant_type": {"authorization_code"}, "code": {code}, "redirect_uri": {redirectURI}, "code_verifier": {verifier}}
	hreq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return "", err
	}
	hreq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	hreq.Header.Set("Accept", "application/json")
	hreq.SetBasicAuth(url.QueryEscape(p.ClientID), url.QueryEscape(p.ClientSecret))
	res, err := c.hc.Do(hreq)
	if err != nil {
		return "", err
	}
	defer func() { _ = res.Body.Close() }()
	body, err := readLimited(res)
	if err != nil {
		return "", fmt.Errorf("the token endpoint: %w", err)
	}
	if res.StatusCode != http.StatusOK {
		return "", fmt.Errorf("the token endpoint answered %d", res.StatusCode)
	}
	var answer struct {
		IDToken string `json:"id_token"`
	}
	if err := json.Unmarshal(body, &answer); err != nil || answer.IDToken == "" {
		return "", errors.New("the token endpoint gave no id_token")
	}
	return answer.IDToken, nil
}

func (c *Client) verify(ctx context.Context, jwksURI string, p Provider, raw, nonce string) (Claims, error) {
	jws, err := jose.ParseSignedCompact(raw, algorithms)
	if err != nil {
		return nil, fmt.Errorf("the id_token: %w", err)
	}
	if len(jws.Signatures) != 1 {
		return nil, errors.New("the id_token carries no single signature")
	}
	payload, err := c.verifySignature(ctx, jwksURI, jws)
	if err != nil {
		return nil, err
	}
	var claims Claims
	if err := json.Unmarshal(payload, &claims); err != nil {
		return nil, errors.New("the id_token's claims are not a JSON object")
	}
	return claims, checkClaims(claims, p, nonce, c.now())
}

func (c *Client) verifySignature(ctx context.Context, jwksURI string, jws *jose.JSONWebSignature) ([]byte, error) {
	kid := jws.Signatures[0].Header.KeyID
	for refresh := range 2 {
		keys, err := c.keys(ctx, jwksURI, refresh == 1)
		if err != nil {
			return nil, err
		}
		candidates := keys.Keys
		if kid != "" {
			candidates = keys.Key(kid)
		}
		if len(candidates) == 0 {
			continue
		}
		for _, k := range candidates {
			if payload, err := jws.Verify(k); err == nil {
				return payload, nil
			}
		}
		return nil, errors.New("the id_token's signature is not the provider's")
	}
	return nil, errors.New("the id_token's signature names a key the provider does not publish")
}

func (c *Client) keys(ctx context.Context, jwksURI string, refresh bool) (*jose.JSONWebKeySet, error) {
	c.fetch.Lock()
	defer c.fetch.Unlock()
	c.mu.Lock()
	keys, ok := c.jwks[jwksURI]
	c.mu.Unlock()
	if ok && !refresh {
		return keys, nil
	}
	body, err := get(ctx, c.hc, jwksURI)
	if err != nil {
		return nil, fmt.Errorf("the provider's keys: %w", err)
	}
	keys = &jose.JSONWebKeySet{}
	if err := json.Unmarshal(body, keys); err != nil {
		return nil, errors.New("the provider's keys are not a JWK set")
	}
	c.mu.Lock()
	c.jwks[jwksURI] = keys
	c.mu.Unlock()
	return keys, nil
}

func checkClaims(claims Claims, p Provider, nonce string, now time.Time) error {
	if iss, _ := claims["iss"].(string); iss != p.Issuer {
		return fmt.Errorf("the id_token's issuer is %q", iss)
	}
	aud := audience(claims["aud"])
	if !slices.Contains(aud, p.ClientID) || (len(aud) > 1 && claims["azp"] == nil) {
		return errors.New("the id_token's audience is not kipp's client")
	}
	if azp, ok := claims["azp"]; ok && azp != p.ClientID {
		return errors.New("the id_token's azp is not kipp's client")
	}
	exp, ok := claims["exp"].(float64)
	if !ok || now.After(time.Unix(int64(exp), 0).Add(clockSkew)) {
		return errors.New("the id_token has expired")
	}
	if got, _ := claims["nonce"].(string); got == "" || got != nonce {
		return errors.New("the id_token's nonce is not the sign-in's")
	}
	if claims.Subject() == "" {
		return errors.New("the id_token has no sub")
	}
	return nil
}

func audience(v any) []string {
	switch v := v.(type) {
	case string:
		return []string{v}
	case []any:
		var out []string
		for _, a := range v {
			if s, ok := a.(string); ok {
				out = append(out, s)
			}
		}
		return out
	}
	return nil
}
