package oidc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

const (
	// FetchTimeout bounds every call kipp makes to a provider.
	FetchTimeout = 10 * time.Second
	// MaxDocument is the most kipp reads of a provider's answer.
	MaxDocument = 1 << 20
)

// Discovery is what kipp reads of a provider's discovery document.
type Discovery struct {
	Issuer                string `json:"issuer"`
	AuthorizationEndpoint string `json:"authorization_endpoint"`
	TokenEndpoint         string `json:"token_endpoint"`
	JWKSURI               string `json:"jwks_uri"`
}

// NewHTTPClient is the client kipp calls providers with: a timeout of
// FetchTimeout, and redirects only to an address an issuer could have.
func NewHTTPClient() *http.Client {
	return &http.Client{
		Timeout: FetchTimeout,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) > 3 || checkURL(req.URL.String()) != nil {
				return errors.New("a redirect to an address no issuer could have, or too many")
			}
			return nil
		},
	}
}

// Discover reads <issuer>/.well-known/openid-configuration and refuses a
// document that names another issuer or lacks an endpoint kipp needs. A
// nil hc is NewHTTPClient.
func Discover(ctx context.Context, hc *http.Client, issuer string) (*Discovery, error) {
	if err := CheckIssuer(issuer); err != nil {
		return nil, err
	}
	if hc == nil {
		hc = NewHTTPClient()
	}
	body, err := get(ctx, hc, strings.TrimSuffix(issuer, "/")+"/.well-known/openid-configuration")
	if err != nil {
		return nil, fmt.Errorf("the discovery document of %s: %w", issuer, err)
	}
	var d Discovery
	if err := json.Unmarshal(body, &d); err != nil {
		return nil, fmt.Errorf("the discovery document of %s is not a JSON object", issuer)
	}
	if d.Issuer != issuer {
		return nil, fmt.Errorf("the discovery document of %s names the issuer %s", issuer, d.Issuer)
	}
	for name, v := range map[string]string{"authorization_endpoint": d.AuthorizationEndpoint, "token_endpoint": d.TokenEndpoint, "jwks_uri": d.JWKSURI} {
		if err := checkURL(v); err != nil {
			return nil, fmt.Errorf("the discovery document of %s: %s %q %w", issuer, name, v, err)
		}
	}
	return &d, nil
}

func get(ctx context.Context, hc *http.Client, url string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	res, err := hc.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("it answered %d", res.StatusCode)
	}
	return readLimited(res)
}

func readLimited(res *http.Response) ([]byte, error) {
	body, err := io.ReadAll(io.LimitReader(res.Body, MaxDocument+1))
	switch {
	case err != nil:
		return nil, err
	case len(body) > MaxDocument:
		return nil, errors.New("it is larger than 1 MiB")
	}
	return body, nil
}
