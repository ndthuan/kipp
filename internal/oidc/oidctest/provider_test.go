package oidctest

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"

	jose "github.com/go-jose/go-jose/v4"
)

const (
	clientID     = "kipp-ci"
	clientSecret = "an obvious client secret"
	redirectURI  = "https://ci.example.com/login/oidc/some-id/callback"
	verifier     = "an-obvious-code-verifier-of-enough-length-for-pkce"
)

var noRedirects = &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

func challenge() string {
	sum := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

func authorize(t *testing.T, p *Provider, q url.Values) url.Values {
	t.Helper()
	res, err := noRedirects.Get(p.Issuer + "/authorize?" + q.Encode())
	if err != nil {
		t.Fatal(err)
	}
	_ = res.Body.Close()
	if res.StatusCode != http.StatusFound {
		t.Fatalf("authorize: %d", res.StatusCode)
	}
	back, err := url.Parse(res.Header.Get("Location"))
	if err != nil {
		t.Fatal(err)
	}
	return back.Query()
}

func goodAuthorize() url.Values {
	return url.Values{"client_id": {clientID}, "response_type": {"code"}, "code_challenge_method": {"S256"}, "code_challenge": {challenge()},
		"redirect_uri": {redirectURI}, "state": {"a-state"}, "nonce": {"a-nonce"}}
}

func redeem(t *testing.T, p *Provider, secret string, form url.Values) (int, map[string]string) {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, p.Issuer+"/token", strings.NewReader(form.Encode()))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.SetBasicAuth(url.QueryEscape(clientID), url.QueryEscape(secret))
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	var body map[string]string
	if err := json.NewDecoder(res.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	return res.StatusCode, body
}

func claimsOf(t *testing.T, p *Provider, raw string) map[string]any {
	t.Helper()
	jws, err := jose.ParseSignedCompact(raw, []jose.SignatureAlgorithm{jose.RS256, jose.ES256})
	if err != nil {
		t.Fatal(err)
	}
	res, err := http.Get(p.Issuer + "/jwks")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	var keys jose.JSONWebKeySet
	if err := json.NewDecoder(res.Body).Decode(&keys); err != nil {
		t.Fatal(err)
	}
	if len(keys.Keys) != 1 {
		t.Fatalf("the JWKS has %d keys", len(keys.Keys))
	}
	payload, err := jws.Verify(keys.Keys[0])
	if err != nil {
		return nil
	}
	var claims map[string]any
	if err := json.Unmarshal(payload, &claims); err != nil {
		t.Fatal(err)
	}
	return claims
}

func TestTheFakeProviderPublishesItsEndpoints(t *testing.T) {
	p := New(t, clientID, clientSecret)
	res, err := http.Get(p.Issuer + "/.well-known/openid-configuration")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	var d map[string]string
	if err := json.NewDecoder(res.Body).Decode(&d); err != nil {
		t.Fatal(err)
	}
	if d["issuer"] != p.Issuer || d["token_endpoint"] != p.Issuer+"/token" || d["jwks_uri"] != p.Issuer+"/jwks" || d["authorization_endpoint"] != p.Issuer+"/authorize" {
		t.Fatalf("discovery: %v", d)
	}
}

func TestTheFakeProviderSignsInWhoeverTheTestSaysOnceAndOnlyWithItsClientAndVerifier(t *testing.T) {
	p := New(t, clientID, clientSecret)
	p.SignIn(map[string]any{"sub": "sub-ann", "email": "ann@id.example"})
	back := authorize(t, p, goodAuthorize())
	if back.Get("state") != "a-state" || back.Get("code") == "" {
		t.Fatalf("authorize answered %v", back)
	}
	if p.Authorized().Get("nonce") != "a-nonce" {
		t.Fatal("the authorize request was not kept")
	}
	form := url.Values{"grant_type": {"authorization_code"}, "code": {back.Get("code")}, "redirect_uri": {redirectURI}, "code_verifier": {verifier}}
	if code, body := redeem(t, p, "a wrong secret", form); code != http.StatusUnauthorized || body["error"] != "invalid_client" {
		t.Fatalf("a wrong secret: %d %v", code, body)
	}
	bad := url.Values{"grant_type": {"authorization_code"}, "code": {back.Get("code")}, "redirect_uri": {redirectURI}, "code_verifier": {"another verifier"}}
	if code, body := redeem(t, p, clientSecret, bad); code != http.StatusBadRequest || body["error"] != "invalid_grant" {
		t.Fatalf("a wrong verifier: %d %v", code, body)
	}
	back = authorize(t, p, goodAuthorize())
	form.Set("code", back.Get("code"))
	code, body := redeem(t, p, clientSecret, form)
	if code != http.StatusOK {
		t.Fatalf("redeem: %d %v", code, body)
	}
	claims := claimsOf(t, p, body["id_token"])
	if claims["sub"] != "sub-ann" || claims["nonce"] != "a-nonce" || claims["aud"] != clientID || claims["iss"] != p.Issuer {
		t.Fatalf("claims: %v", claims)
	}
	if code, _ := redeem(t, p, clientSecret, form); code != http.StatusBadRequest {
		t.Fatalf("a code used twice: %d", code)
	}
	if p.TokenCalls.Load() != 4 {
		t.Fatalf("token calls: %d", p.TokenCalls.Load())
	}
}

func TestTheFakeProviderRefusesABadAuthorizeRequestAndSaysNoWhenNobodySignsIn(t *testing.T) {
	p := New(t, clientID, clientSecret)
	q := goodAuthorize()
	q.Set("code_challenge_method", "plain")
	res, err := noRedirects.Get(p.Issuer + "/authorize?" + q.Encode())
	if err != nil {
		t.Fatal(err)
	}
	_ = res.Body.Close()
	if res.StatusCode != http.StatusBadRequest {
		t.Fatalf("a plain challenge: %d", res.StatusCode)
	}
	if back := authorize(t, p, goodAuthorize()); back.Get("error") != "access_denied" || back.Get("code") != "" {
		t.Fatalf("nobody signed in: %v", back)
	}
}

func TestTheFakeProviderRotatesItsKeyAndSignsWithAStrangerWhenAsked(t *testing.T) {
	p := New(t, clientID, clientSecret)
	p.Rotate(jose.ES256)
	if claims := claimsOf(t, p, p.IDToken("n", map[string]any{"sub": "s"})); claims["sub"] != "s" {
		t.Fatalf("an ES256 token: %v", claims)
	}
	p.SignWithAStrangerKey()
	if claims := claimsOf(t, p, p.IDToken("n", map[string]any{"sub": "s"})); claims != nil {
		t.Fatal("a stranger's signature checked out against the JWKS")
	}
}

func TestTheFakeProviderSendsTheBrowserBackOnlyToTheTestsHost(t *testing.T) {
	p := New(t, clientID, clientSecret)
	p.SignIn(map[string]any{"sub": "sub-ann"})
	for _, uri := range []string{
		"https://elsewhere.example.com/login/oidc/some-id/callback",
		"http://ci.example.com/login/oidc/some-id/callback",
		"//elsewhere.example.com/callback",
		"/login/oidc/some-id/callback",
	} {
		q := goodAuthorize()
		q.Set("redirect_uri", uri)
		res, err := noRedirects.Get(p.Issuer + "/authorize?" + q.Encode())
		if err != nil {
			t.Fatal(err)
		}
		_ = res.Body.Close()
		if res.StatusCode != http.StatusBadRequest || res.Header.Get("Location") != "" {
			t.Fatalf("%s: %d to %q", uri, res.StatusCode, res.Header.Get("Location"))
		}
	}
	back := authorize(t, p, goodAuthorize())
	if back.Get("code") == "" {
		t.Fatalf("the test's own redirect URI: %v", back)
	}
}
