// Package oidc holds what kipp knows of OpenID Connect providers: who a
// provider's rules let sign in, and where a provider's endpoints are.
package oidc

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

// SecretName is the name a provider's client secret is sealed under, so
// that a sealed value moved from a secret's row does not open as it.
func SecretName(provider string) string { return "oidc:" + provider }

// Rules say who may sign in through a provider. A sign-in passes when any
// one of them matches; with none, nobody passes.
type Rules struct {
	Emails  []string
	Domains []string
	Claims  []string
}

// Empty reports whether there is no rule at all.
func (r Rules) Empty() bool {
	return len(r.Emails) == 0 && len(r.Domains) == 0 && len(r.Claims) == 0
}

// Allow reports whether an id_token's claims pass any one rule. Email and
// domain rules read the email claim only when email_verified is true, and
// compare without case; a claim rule name=value matches a claim equal to
// the value, or a list claim that holds it.
func (r Rules) Allow(claims map[string]any) bool {
	if email, ok := VerifiedEmail(claims); ok {
		_, domain, _ := strings.Cut(email, "@")
		if containsFold(r.Emails, email) || containsFold(r.Domains, domain) {
			return true
		}
	}
	for _, rule := range r.Claims {
		name, value, _ := strings.Cut(rule, "=")
		if claimHolds(claims[name], value) {
			return true
		}
	}
	return false
}

// VerifiedEmail is the email claim when email_verified is true.
func VerifiedEmail(claims map[string]any) (string, bool) {
	email, _ := claims["email"].(string)
	if email == "" {
		return "", false
	}
	switch v := claims["email_verified"].(type) {
	case bool:
		return email, v
	case string:
		return email, v == "true"
	}
	return "", false
}

func containsFold(list []string, s string) bool {
	for _, item := range list {
		if strings.EqualFold(item, s) {
			return true
		}
	}
	return false
}

func claimHolds(claim any, value string) bool {
	if list, ok := claim.([]any); ok {
		for _, item := range list {
			if s, ok := scalar(item); ok && s == value {
				return true
			}
		}
		return false
	}
	s, ok := scalar(claim)
	return ok && s == value
}

func scalar(v any) (string, bool) {
	switch v := v.(type) {
	case string:
		return v, true
	case bool:
		return strconv.FormatBool(v), true
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64), true
	}
	return "", false
}

var (
	localRe     = regexp.MustCompile(`^[A-Za-z0-9.!#$%&'*+/=?^_` + "`" + `{|}~-]+$`)
	labelRe     = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9-]*[A-Za-z0-9])?$`)
	claimNameRe = regexp.MustCompile(`^[A-Za-z0-9_.:/-]+$`)
)

// CheckEmail refuses what is not a bare address, local@domain.
func CheckEmail(s string) error {
	local, domain, ok := strings.Cut(s, "@")
	if !ok || len(s) > 254 || !localRe.MatchString(local) || CheckDomain(domain) != nil {
		return fmt.Errorf("%q is not an email address", s)
	}
	return nil
}

// CheckDomain refuses what is not a domain name: labels of letters, digits
// and inner dashes, joined by dots.
func CheckDomain(s string) error {
	if s == "" || len(s) > 253 {
		return fmt.Errorf("%q is not a domain", s)
	}
	for label := range strings.SplitSeq(s, ".") {
		if len(label) > 63 || !labelRe.MatchString(label) {
			return fmt.Errorf("%q is not a domain", s)
		}
	}
	return nil
}

// CheckClaim refuses a claim rule that is not name=value, both given, the
// value on one line.
func CheckClaim(s string) error {
	name, value, ok := strings.Cut(s, "=")
	if !ok || !claimNameRe.MatchString(name) || value == "" || strings.ContainsAny(value, "\r\n") {
		return fmt.Errorf("%q is not a claim rule: name=value", s)
	}
	return nil
}

// CheckIssuer refuses an issuer that is not https://, or http:// on this
// machine, or that carries credentials, a query or a fragment.
func CheckIssuer(s string) error {
	if err := checkURL(s); err != nil {
		return fmt.Errorf("%q %w", s, err)
	}
	return nil
}

var errNotURL = errors.New("must be an https:// URL (http:// only for localhost or a loopback address), with no credentials, query or fragment")

func checkURL(s string) error {
	u, err := url.Parse(s)
	switch {
	case err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Opaque != "":
		return errNotURL
	case u.Scheme == "https":
		return nil
	case u.Scheme == "http" && isLoopbackHost(u.Hostname()):
		return nil
	}
	return errNotURL
}

func isLoopbackHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}
