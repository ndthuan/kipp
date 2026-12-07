package oidc

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func provider(t *testing.T, doc func(issuer string) any) *httptest.Server {
	t.Helper()
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/.well-known/openid-configuration" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(doc(srv.URL))
	}))
	t.Cleanup(srv.Close)
	return srv
}

func goodDoc(issuer string) any {
	return map[string]any{
		"issuer":                 issuer,
		"authorization_endpoint": issuer + "/authorize",
		"token_endpoint":         issuer + "/token",
		"jwks_uri":               issuer + "/jwks",
	}
}

func TestDiscoveryReadsTheProvidersEndpoints(t *testing.T) {
	srv := provider(t, goodDoc)
	d, err := Discover(t.Context(), nil, srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	if d.Issuer != srv.URL || d.AuthorizationEndpoint != srv.URL+"/authorize" || d.TokenEndpoint != srv.URL+"/token" || d.JWKSURI != srv.URL+"/jwks" {
		t.Fatalf("got %+v", d)
	}
	if _, err := Discover(t.Context(), nil, srv.URL+"/"); err == nil {
		t.Fatal("an issuer written with a slash the document does not have passed")
	}
}

func endpoints(issuer, authorize, token, jwks string) map[string]any {
	doc := map[string]any{"issuer": issuer}
	for name, v := range map[string]string{"authorization_endpoint": authorize, "token_endpoint": token, "jwks_uri": jwks} {
		if v != "" {
			doc[name] = v
		}
	}
	return doc
}

func TestDiscoveryRefusesADocumentThatIsNotTheIssuers(t *testing.T) {
	const other = "https://other.example"
	for what, c := range map[string]struct {
		doc  func(string) any
		says string
	}{
		"another issuer":                        {func(string) any { return endpoints(other, other+"/a", other+"/t", other+"/k") }, "names the issuer https://other.example"},
		"no authorization endpoint":             {func(i string) any { return endpoints(i, "", i+"/t", i+"/k") }, "authorization_endpoint"},
		"no token endpoint":                     {func(i string) any { return endpoints(i, i+"/a", "", i+"/k") }, "token_endpoint"},
		"no jwks uri":                           {func(i string) any { return endpoints(i, i+"/a", i+"/t", "") }, "jwks_uri"},
		"an endpoint over plain http elsewhere": {func(i string) any { return endpoints(i, "http://192.0.2.1/a", i+"/t", i+"/k") }, "authorization_endpoint"},
		"not JSON":                              {func(string) any { return "a string" }, "not a JSON object"},
	} {
		srv := provider(t, c.doc)
		_, err := Discover(t.Context(), nil, srv.URL)
		if err == nil || !strings.Contains(err.Error(), c.says) {
			t.Errorf("%s: got %v, want it to say %q", what, err, c.says)
		}
	}
}

func TestDiscoveryRefusesAMissingDocument(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	t.Cleanup(srv.Close)
	_, err := Discover(t.Context(), nil, srv.URL)
	if err == nil || !strings.Contains(err.Error(), "answered 404") {
		t.Fatalf("got %v", err)
	}
}

func TestDiscoveryGivesUpOnASlowProvider(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-release:
		}
	}))
	t.Cleanup(srv.Close)
	t.Cleanup(func() { close(release) })
	_, err := Discover(t.Context(), &http.Client{Timeout: 50 * time.Millisecond}, srv.URL)
	if err == nil {
		t.Fatal("a provider that never answered passed")
	}
}

func TestTheDefaultFetchHasATenSecondTimeout(t *testing.T) {
	if got := NewHTTPClient().Timeout; got != 10*time.Second {
		t.Fatalf("got %v", got)
	}
}

func TestDiscoveryRefusesADocumentOverOneMiB(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"issuer":"` + strings.Repeat("x", MaxDocument) + `"}`))
	}))
	t.Cleanup(srv.Close)
	_, err := Discover(t.Context(), nil, srv.URL)
	if err == nil || !strings.Contains(err.Error(), "larger than 1 MiB") {
		t.Fatalf("got %v", err)
	}
}
