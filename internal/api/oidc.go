package api

import (
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/ndthuan/kipp/internal/config"
	"github.com/ndthuan/kipp/internal/oidc"
	"github.com/ndthuan/kipp/internal/store"
)

// The limits of a sign-in provider's fields.
const (
	MaxProviderName  = 64
	MaxProviderLabel = 64
	MaxClientID      = 256
	MaxClientSecret  = 4096
)

// The fields a ProviderError names, as the kipp command's flags are called.
const (
	FieldName        = "name"
	FieldIssuer      = "issuer"
	FieldClientID    = "client-id"
	FieldLabel       = "label"
	FieldAllowEmail  = "allow-email"
	FieldAllowDomain = "allow-domain"
	FieldAllowClaim  = "allow-claim"
	FieldAdminEmail  = "admin-email"
	FieldSecret      = "secret"
	FieldRules       = "rules"
)

// ProviderError is why a sign-in provider's fields were refused: the
// field, and what is wrong with it said after the field's name. A
// FieldName or FieldRules problem is a sentence of its own.
type ProviderError struct{ Field, Problem string }

func (e *ProviderError) Error() string {
	if e.Field == FieldName || e.Field == FieldRules {
		return e.Problem
	}
	return e.Field + " " + e.Problem
}

// Unwrap makes every ProviderError an ErrBadInput.
func (e *ProviderError) Unwrap() error { return ErrBadInput }

// CheckProvider refuses a provider whose fields are not ones it may have,
// with a ProviderError. It reads nothing from the issuer.
func CheckProvider(p *store.OIDCProvider) error {
	switch {
	case !config.ValidName(p.Name) || len(p.Name) > MaxProviderName:
		return &ProviderError{FieldName, fmt.Sprintf("%q is not a name a provider can have: 1 to %d lower-case letters, digits, dot, dash and underscore, starting with a letter or digit", p.Name, MaxProviderName)}
	case p.Issuer == "":
		return &ProviderError{FieldIssuer, "is required"}
	case p.ClientID == "":
		return &ProviderError{FieldClientID, "is required"}
	case len(p.ClientID) > MaxClientID || strings.ContainsAny(p.ClientID, "\r\n"):
		return &ProviderError{FieldClientID, fmt.Sprintf("is one line of at most %d characters", MaxClientID)}
	case utf8.RuneCountInString(p.Label) > MaxProviderLabel || strings.ContainsAny(p.Label, "\r\n"):
		return &ProviderError{FieldLabel, fmt.Sprintf("is one line of at most %d characters", MaxProviderLabel)}
	}
	if err := oidc.CheckIssuer(p.Issuer); err != nil {
		return &ProviderError{FieldIssuer, err.Error()}
	}
	for _, c := range []struct {
		field string
		list  []string
		check func(string) error
	}{
		{FieldAllowEmail, p.AllowEmails, oidc.CheckEmail},
		{FieldAllowDomain, p.AllowDomains, oidc.CheckDomain},
		{FieldAllowClaim, p.AllowClaims, oidc.CheckClaim},
		{FieldAdminEmail, p.AdminEmails, oidc.CheckEmail},
	} {
		for _, v := range c.list {
			if err := c.check(v); err != nil {
				return &ProviderError{c.field, err.Error()}
			}
		}
	}
	if ProviderRules(p).Empty() {
		return &ProviderError{FieldRules, "a provider needs at least one allowed email, domain or claim: with none, nobody could sign in"}
	}
	return nil
}

// CheckClientSecret refuses a client secret that is empty, longer than
// MaxClientSecret or more than one line.
func CheckClientSecret(secret string) error {
	switch {
	case secret == "":
		return &ProviderError{FieldSecret, "is required"}
	case len(secret) > MaxClientSecret || strings.ContainsAny(secret, "\r\n"):
		return &ProviderError{FieldSecret, fmt.Sprintf("is one line of at most %d bytes", MaxClientSecret)}
	}
	return nil
}

// OIDCProviderDetail is the audit's account of a sign-in provider: every
// field but its client secret.
func OIDCProviderDetail(p *store.OIDCProvider) string {
	parts := []string{"issuer " + p.Issuer, "client id " + p.ClientID, "label " + p.Label}
	for _, l := range []struct {
		name string
		list []string
	}{{"allow email", p.AllowEmails}, {"allow domain", p.AllowDomains}, {"allow claim", p.AllowClaims}, {"admin email", p.AdminEmails}} {
		if len(l.list) > 0 {
			parts = append(parts, l.name+" "+strings.Join(l.list, " "))
		}
	}
	return strings.Join(append(parts, "create users "+onOff(p.CreateUsers)), ", ")
}

func onOff(on bool) string {
	if on {
		return "on"
	}
	return "off"
}
