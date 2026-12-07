package api

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/ndthuan/kipp/internal/oidc"
	"github.com/ndthuan/kipp/internal/store"
)

// SignInProvider is a sign-in provider as an admin sees it: every field
// but its client secret, and how many users are linked to it by an
// identity or a pending link.
type SignInProvider struct {
	Name, Label, Issuer, ClientID string
	AllowEmails, AllowDomains     []string
	AllowClaims, AdminEmails      []string
	CreateUsers                   bool
	Linked                        int
	UpdatedAt                     time.Time
}

func signInProviderOf(p *store.OIDCProvider, linked int) SignInProvider {
	return SignInProvider{Name: p.Name, Label: p.Label, Issuer: p.Issuer, ClientID: p.ClientID,
		AllowEmails: p.AllowEmails, AllowDomains: p.AllowDomains, AllowClaims: p.AllowClaims, AdminEmails: p.AdminEmails,
		CreateUsers: p.CreateUsers, Linked: linked, UpdatedAt: p.UpdatedAt}
}

// SignInProviders are the sign-in providers by name, for an admin.
func (s *Service) SignInProviders(ctx context.Context, u *store.User) ([]SignInProvider, error) {
	if !u.Admin {
		return nil, ErrForbidden
	}
	ps, err := s.deps.Store.OIDCProviders(ctx)
	if err != nil {
		return nil, err
	}
	linked, err := s.deps.Store.LinkedUsers(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]SignInProvider, len(ps))
	for i, p := range ps {
		out[i] = signInProviderOf(p, linked[p.Name])
	}
	return out, nil
}

// ProviderInput is what an admin gives a sign-in provider. An empty
// Label is the provider's name. NoCheck leaves the issuer's discovery
// document unread, for a provider this server cannot reach yet.
type ProviderInput struct {
	Name, Label, Issuer, ClientID string
	AllowEmails, AllowDomains     []string
	AllowClaims, AdminEmails      []string
	CreateUsers, NoCheck          bool
}

func (in ProviderInput) onto(p *store.OIDCProvider) {
	p.Label, p.Issuer, p.ClientID = in.Label, in.Issuer, in.ClientID
	if p.Label == "" {
		p.Label = p.Name
	}
	p.AllowEmails, p.AllowDomains, p.AllowClaims, p.AdminEmails = in.AllowEmails, in.AllowDomains, in.AllowClaims, in.AdminEmails
	p.CreateUsers = in.CreateUsers
}

func providerTaken(name string) error {
	return fmt.Errorf("%w: a provider called %s is there already", ErrConflict, name)
}

func noProvider(name string) error {
	return fmt.Errorf("%w: no provider called %s", ErrNotFound, name)
}

// AddSignInProvider adds a sign-in provider once its fields pass, its
// issuer's discovery document is read and its client secret is sealed.
func (s *Service) AddSignInProvider(ctx context.Context, u *store.User, sess *store.Session, in ProviderInput, secret string) error {
	if err := administers(u, sess); err != nil {
		return err
	}
	p := &store.OIDCProvider{Name: in.Name}
	in.onto(p)
	if err := CheckProvider(p); err != nil {
		return err
	}
	if err := CheckClientSecret(secret); err != nil {
		return err
	}
	if _, err := s.deps.Store.OIDCProvider(ctx, p.Name); err == nil {
		return providerTaken(p.Name)
	} else if !errors.Is(err, store.ErrNotFound) {
		return err
	}
	if err := discovered(ctx, in, p.Issuer); err != nil {
		return err
	}
	sealed, err := s.deps.Seal(oidc.SecretName(p.Name), []byte(secret))
	if err != nil {
		return fmt.Errorf("the client secret of %s was not sealed: %w", p.Name, err)
	}
	p.Secret = sealed
	if err := s.deps.Store.AddOIDCProvider(ctx, *p); errors.Is(err, store.ErrNameTaken) {
		return providerTaken(p.Name)
	} else if err != nil {
		return err
	}
	s.record(ctx, u.Name, "auth.add", p.Name, OIDCProviderDetail(p))
	return nil
}

func discovered(ctx context.Context, in ProviderInput, issuer string) error {
	if in.NoCheck {
		return nil
	}
	if _, err := oidc.Discover(ctx, nil, issuer); err != nil {
		return &ProviderError{FieldIssuer, "was not read: " + err.Error()}
	}
	return nil
}

// ChangeSignInProvider gives the provider called in.Name the fields of in,
// reading the discovery document of an issuer that changed. When the
// change takes sign-in from someone it is made only with yes; either way
// it returns who loses it, and whether the change was made.
func (s *Service) ChangeSignInProvider(ctx context.Context, u *store.User, sess *store.Session, in ProviderInput, yes bool) ([]AccessLoss, bool, error) {
	if err := administers(u, sess); err != nil {
		return nil, false, err
	}
	p, err := s.provider(ctx, in.Name)
	if err != nil {
		return nil, false, err
	}
	issuer := p.Issuer
	in.onto(p)
	if err := CheckProvider(p); err != nil {
		return nil, false, err
	}
	if p.Issuer != issuer {
		if err := discovered(ctx, in, p.Issuer); err != nil {
			return nil, false, err
		}
	}
	c := AccessChange{Provider: p.Name, Rules: ProviderRules(p)}
	return s.changeAccess(ctx, u, c, yes, func() error {
		if err := s.deps.Store.UpdateOIDCProvider(ctx, *p); errors.Is(err, store.ErrNotFound) {
			return noProvider(p.Name)
		} else if err != nil {
			return err
		}
		s.record(ctx, u.Name, "auth.set", p.Name, OIDCProviderDetail(p))
		return nil
	})
}

func (s *Service) changeAccess(ctx context.Context, u *store.User, c AccessChange, yes bool, change func() error) ([]AccessLoss, bool, error) {
	return ChangeAccess(ctx, s.deps.Store, c, yes, change, func(action, target, detail string) error {
		s.record(ctx, u.Name, action, target, detail)
		return nil
	})
}

func (s *Service) provider(ctx context.Context, name string) (*store.OIDCProvider, error) {
	p, err := s.deps.Store.OIDCProvider(ctx, name)
	if errors.Is(err, store.ErrNotFound) {
		return nil, noProvider(name)
	}
	return p, err
}

// SetSignInProviderSecret gives a provider a new client secret.
func (s *Service) SetSignInProviderSecret(ctx context.Context, u *store.User, sess *store.Session, name, secret string) error {
	if err := administers(u, sess); err != nil {
		return err
	}
	if _, err := s.provider(ctx, name); err != nil {
		return err
	}
	if err := CheckClientSecret(secret); err != nil {
		return err
	}
	sealed, err := s.deps.Seal(oidc.SecretName(name), []byte(secret))
	if err != nil {
		return fmt.Errorf("the client secret of %s was not sealed: %w", name, err)
	}
	if err := s.deps.Store.SetOIDCProviderSecret(ctx, name, sealed); errors.Is(err, store.ErrNotFound) {
		return noProvider(name)
	} else if err != nil {
		return err
	}
	s.record(ctx, u.Name, "auth.secret", name, "")
	return nil
}

// RemoveSignInProvider removes a provider with its identities and pending
// links. When that takes sign-in from someone it is done only with yes;
// either way it returns who loses it, and whether it was done.
func (s *Service) RemoveSignInProvider(ctx context.Context, u *store.User, sess *store.Session, name string, yes bool) ([]AccessLoss, bool, error) {
	if err := administers(u, sess); err != nil {
		return nil, false, err
	}
	if _, err := s.provider(ctx, name); err != nil {
		return nil, false, err
	}
	return s.changeAccess(ctx, u, AccessChange{Provider: name, Removed: true}, yes, func() error {
		if err := s.deps.Store.DeleteOIDCProvider(ctx, name); errors.Is(err, store.ErrNotFound) {
			return noProvider(name)
		} else if err != nil {
			return err
		}
		s.record(ctx, u.Name, "auth.remove", name, "")
		return nil
	})
}

// LosingSignIn is who would lose sign-in by removing the provider, or,
// given a user's name, by unlinking that user from it: what an admin is
// told before either is done.
func (s *Service) LosingSignIn(ctx context.Context, u *store.User, provider, user string) ([]AccessLoss, error) {
	if !u.Admin {
		return nil, ErrForbidden
	}
	if _, err := s.provider(ctx, provider); err != nil {
		return nil, err
	}
	c := AccessChange{Provider: provider, Removed: true}
	if user != "" {
		who, err := s.someone(ctx, user)
		if err != nil {
			return nil, err
		}
		c = AccessChange{Provider: provider, Unlink: who}
	}
	return LosingAccess(ctx, s.deps.Store, c)
}

// SignIns are a user's identities and pending links, by provider.
type SignIns struct {
	Identities []*store.Identity
	Pending    []*store.PendingLink
}

// UserSignIns are the identities and pending links of the user called
// name, for an admin.
func (s *Service) UserSignIns(ctx context.Context, u *store.User, name string) (*SignIns, error) {
	if !u.Admin {
		return nil, ErrForbidden
	}
	who, err := s.someone(ctx, name)
	if err != nil {
		return nil, err
	}
	return s.signIns(ctx, who.ID)
}

// OwnSignIns are u's own identities and pending links.
func (s *Service) OwnSignIns(ctx context.Context, u *store.User) (*SignIns, error) {
	return s.signIns(ctx, u.ID)
}

func (s *Service) signIns(ctx context.Context, userID int64) (*SignIns, error) {
	ids, err := s.deps.Store.UserIdentities(ctx, userID)
	if err != nil {
		return nil, err
	}
	links, err := s.deps.Store.UserPendingLinks(ctx, userID)
	if err != nil {
		return nil, err
	}
	return &SignIns{Identities: ids, Pending: links}, nil
}

// LinkUser links the user called name ahead to the first sign-in through
// provider with the verified email. A link they already have is no
// change; an email another user of the provider has is refused.
func (s *Service) LinkUser(ctx context.Context, u *store.User, sess *store.Session, name, provider, email string) error {
	if err := administers(u, sess); err != nil {
		return err
	}
	if err := oidc.CheckEmail(email); err != nil {
		return fmt.Errorf("%w: %w", ErrBadInput, err)
	}
	who, err := s.someone(ctx, name)
	if err != nil {
		return err
	}
	p, err := s.provider(ctx, provider)
	if err != nil {
		return err
	}
	if have, err := s.deps.Store.PendingLink(ctx, p.Name, email); err == nil && have.UserID == who.ID {
		return nil
	} else if err != nil && !errors.Is(err, store.ErrNotFound) {
		return err
	}
	var taken *store.LinkTakenError
	if err := s.deps.Store.AddPendingLink(ctx, p.Name, email, who.ID); errors.As(err, &taken) {
		return fmt.Errorf("%w: %s at %s: %w", ErrConflict, email, p.Name, taken)
	} else if err != nil {
		return err
	}
	s.record(ctx, u.Name, "user.link", who.Name, p.Name+" "+email)
	return nil
}

// UnlinkUser removes the identities and pending links the user called
// name has at provider, and ends their sessions. When that takes their
// sign-in it is done only with yes; either way it returns the loss, and
// whether it was done.
func (s *Service) UnlinkUser(ctx context.Context, u *store.User, sess *store.Session, name, provider string, yes bool) ([]AccessLoss, bool, error) {
	if err := administers(u, sess); err != nil {
		return nil, false, err
	}
	who, err := s.someone(ctx, name)
	if err != nil {
		return nil, false, err
	}
	if _, err := s.provider(ctx, provider); err != nil {
		return nil, false, err
	}
	return s.changeAccess(ctx, u, AccessChange{Provider: provider, Unlink: who}, yes, func() error {
		identities, links, err := s.deps.Store.Unlink(ctx, who.ID, provider)
		if err != nil || identities+links == 0 {
			return err
		}
		s.record(ctx, u.Name, "user.unlink", who.Name, provider+": "+UnlinkedDetail(identities, links))
		return nil
	})
}

// UnlinkedDetail says what an unlink removed, for the audit.
func UnlinkedDetail(identities, links int) string {
	return countOf(identities, "identity", "identities") + ", " + countOf(links, "pending link", "pending links") + ", sessions ended"
}

func countOf(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return strconv.Itoa(n) + " " + many
}
