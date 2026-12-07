package oidc_test

import (
	"crypto/sha256"
	"encoding/base64"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	jose "github.com/go-jose/go-jose/v4"

	"github.com/ndthuan/kipp/internal/oidc"
	"github.com/ndthuan/kipp/internal/oidc/oidctest"
)

const redirectURI = "https://ci.example.com/login/oidc/p/callback"

func setup(t *testing.T) (*oidctest.Provider, *oidc.Client, oidc.Provider) {
	t.Helper()
	fake := oidctest.New(t, "kipp-ci", "an obvious client secret")
	return fake, oidc.NewClient(nil), oidc.Provider{Issuer: fake.Issuer, ClientID: "kipp-ci", ClientSecret: "an obvious client secret"}
}

func codeFor(t *testing.T, c *oidc.Client, p oidc.Provider, req oidc.Request) string {
	t.Helper()
	at, err := c.AuthURL(t.Context(), p, redirectURI, req, nil)
	if err != nil {
		t.Fatal(err)
	}
	hc := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := hc.Get(at)
	if err != nil {
		t.Fatal(err)
	}
	_ = res.Body.Close()
	back, err := url.Parse(res.Header.Get("Location"))
	if err != nil {
		t.Fatal(err)
	}
	if back.Query().Get("state") != req.State {
		t.Fatalf("the provider returned the state %q", back.Query().Get("state"))
	}
	return back.Query().Get("code")
}

func newRequest(*testing.T) oidc.Request { return oidc.NewRequest() }

func TestTheAuthorizeAddressAsksForACodeWithPKCEAndTheScopes(t *testing.T) {
	fake, c, p := setup(t)
	req := newRequest(t)
	if len(req.Verifier) < 43 || req.State == "" || req.Nonce == "" || req.State == req.Nonce {
		t.Fatalf("request: %+v", req)
	}
	at, err := c.AuthURL(t.Context(), p, redirectURI, req, url.Values{"max_age": {"0"}})
	if err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(at)
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	sum := sha256.Sum256([]byte(req.Verifier))
	for k, want := range map[string]string{
		"response_type": "code", "client_id": "kipp-ci", "redirect_uri": redirectURI, "scope": "openid email profile",
		"state": req.State, "nonce": req.Nonce, "code_challenge_method": "S256",
		"code_challenge": base64.RawURLEncoding.EncodeToString(sum[:]), "max_age": "0",
	} {
		if q.Get(k) != want {
			t.Errorf("%s: got %q, want %q", k, q.Get(k), want)
		}
	}
	if !strings.HasPrefix(at, fake.Issuer+"/authorize?") {
		t.Fatalf("authorize at %s", at)
	}
	if q.Has("client_secret") || strings.Contains(at, p.ClientSecret) {
		t.Fatal("the secret is in the address")
	}
}

func TestACodeIsRedeemedForTheClaimsOfACheckedIDToken(t *testing.T) {
	fake, c, p := setup(t)
	fake.SignIn(map[string]any{"sub": "sub-1", "email": "ann@id.example", "email_verified": true})
	req := newRequest(t)
	claims, err := c.Redeem(t.Context(), p, redirectURI, codeFor(t, c, p, req), req)
	if err != nil {
		t.Fatal(err)
	}
	if claims.Subject() != "sub-1" || claims["email"] != "ann@id.example" {
		t.Fatalf("claims %v", claims)
	}
}

func TestAnIDTokenThatFailsACheckIsRefused(t *testing.T) {
	for what, c := range map[string]struct {
		claims map[string]any
		says   string
	}{
		"another nonce":     {map[string]any{"sub": "s", "nonce": "not-the-one"}, "nonce"},
		"another audience":  {map[string]any{"sub": "s", "aud": "someone-else"}, "audience"},
		"audiences without": {map[string]any{"sub": "s", "aud": []string{"a", "b"}}, "audience"},
		"another azp":       {map[string]any{"sub": "s", "aud": []string{"kipp-ci", "b"}, "azp": "b"}, "azp"},
		"another issuer":    {map[string]any{"sub": "s", "iss": "https://id.example"}, "issuer"},
		"expired":           {map[string]any{"sub": "s", "exp": time.Now().Add(-5 * time.Minute).Unix()}, "expired"},
		"no expiry":         {map[string]any{"sub": "s", "exp": nil}, "expired"},
		"no subject":        {map[string]any{"email": "x@id.example"}, "sub"},
	} {
		fake, client, p := setup(t)
		fake.SignIn(c.claims)
		req := newRequest(t)
		_, err := client.Redeem(t.Context(), p, redirectURI, codeFor(t, client, p, req), req)
		if err == nil || !strings.Contains(err.Error(), c.says) {
			t.Errorf("%s: got %v, want it to say %q", what, err, c.says)
		}
	}
}

func TestAnIDTokenSignedWithAKeyNotPublishedIsRefused(t *testing.T) {
	fake, c, p := setup(t)
	fake.SignIn(map[string]any{"sub": "s"})
	fake.SignWithAStrangerKey()
	req := newRequest(t)
	_, err := c.Redeem(t.Context(), p, redirectURI, codeFor(t, c, p, req), req)
	if err == nil || !strings.Contains(err.Error(), "signature") {
		t.Fatalf("got %v", err)
	}
}

func TestARotatedKeyIsReadAgainAndES256IsTaken(t *testing.T) {
	fake, c, p := setup(t)
	fake.SignIn(map[string]any{"sub": "s"})
	req := newRequest(t)
	if _, err := c.Redeem(t.Context(), p, redirectURI, codeFor(t, c, p, req), req); err != nil {
		t.Fatal(err)
	}
	fake.Rotate(jose.ES256)
	req = newRequest(t)
	if _, err := c.Redeem(t.Context(), p, redirectURI, codeFor(t, c, p, req), req); err != nil {
		t.Fatalf("after the provider rotated its key: %v", err)
	}
}

func TestAWrongClientSecretIsRefusedByTheProvider(t *testing.T) {
	fake, c, p := setup(t)
	fake.SignIn(map[string]any{"sub": "s"})
	p.ClientSecret = "not the secret"
	req := newRequest(t)
	_, err := c.Redeem(t.Context(), p, redirectURI, codeFor(t, c, p, req), req)
	if err == nil || !strings.Contains(err.Error(), "token endpoint answered 401") {
		t.Fatalf("got %v", err)
	}
}

func TestAWrongVerifierIsRefusedByTheProvider(t *testing.T) {
	fake, c, p := setup(t)
	fake.SignIn(map[string]any{"sub": "s"})
	req := newRequest(t)
	code := codeFor(t, c, p, req)
	req.Verifier = strings.Repeat("x", 43)
	if _, err := c.Redeem(t.Context(), p, redirectURI, code, req); err == nil {
		t.Fatal("a wrong verifier was taken")
	}
}

func TestAuthTimeIsTheClaimInSecondsAndAbsentWhenNotANumber(t *testing.T) {
	at, ok := oidc.Claims{"auth_time": float64(1700000000)}.AuthTime()
	if !ok || !at.Equal(time.Unix(1700000000, 0)) {
		t.Fatalf("auth_time = %v, %v", at, ok)
	}
	for _, c := range []oidc.Claims{{}, {"auth_time": "1700000000"}} {
		if _, ok := c.AuthTime(); ok {
			t.Fatalf("an auth_time read from %v", c)
		}
	}
	if oidc.SecretName("some-id") != "oidc:some-id" {
		t.Fatal("the sealing name of a provider's secret changed: secrets sealed before would not open")
	}
}
