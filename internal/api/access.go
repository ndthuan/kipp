package api

import (
	"context"
	"fmt"
	"maps"
	"slices"

	"github.com/ndthuan/kipp/internal/oidc"
	"github.com/ndthuan/kipp/internal/store"
)

// AccessChange is a change that may take sign-in away from people: a
// provider's rules changed, the provider removed, or a user unlinked from
// it.
type AccessChange struct {
	Provider string
	Rules    oidc.Rules
	Removed  bool
	Unlink   *store.User
}

// AccessLoss is a user a change leaves with an identity that passed and
// passes no more. Revoke says they have no password and no other identity
// that passes, so their tokens and connected apps go too.
type AccessLoss struct {
	User   *store.User
	Revoke bool
}

// Says is what the loss means, in a line.
func (l AccessLoss) Says(provider string) string {
	if l.Revoke {
		return l.User.Name + ": loses sign-in through " + provider + "; no password and no other sign-in is left, so their tokens and connected apps are revoked"
	}
	return l.User.Name + ": loses sign-in through " + provider + "; their sessions end"
}

// LosingAccess is who loses sign-in by the change, judged on the claims
// each identity last signed in with, in the order of their identities.
func LosingAccess(ctx context.Context, st *store.Store, c AccessChange) ([]AccessLoss, error) {
	now, err := providerRules(ctx, st)
	if err != nil {
		return nil, err
	}
	after := maps.Clone(now)
	switch {
	case c.Removed:
		delete(after, c.Provider)
	case c.Unlink == nil:
		after[c.Provider] = c.Rules
	}
	passesAfter := func(id *store.Identity) bool {
		if c.Unlink != nil && id.UserID == c.Unlink.ID && id.Provider == c.Provider {
			return false
		}
		return passes(after, id)
	}
	ids, err := st.ProviderIdentities(ctx, c.Provider)
	if err != nil {
		return nil, err
	}
	var losing []int64
	for _, id := range ids {
		if passes(now, id) && !passesAfter(id) && !slices.Contains(losing, id.UserID) {
			losing = append(losing, id.UserID)
		}
	}
	losses := make([]AccessLoss, 0, len(losing))
	for _, userID := range losing {
		loss, err := accessLoss(ctx, st, userID, passesAfter)
		if err != nil {
			return nil, err
		}
		losses = append(losses, loss)
	}
	return losses, nil
}

func accessLoss(ctx context.Context, st *store.Store, userID int64, passesAfter func(*store.Identity) bool) (AccessLoss, error) {
	u, err := st.UserByID(ctx, userID)
	if err != nil {
		return AccessLoss{}, err
	}
	ids, err := st.UserIdentities(ctx, userID)
	if err != nil {
		return AccessLoss{}, err
	}
	return AccessLoss{User: u, Revoke: u.Hash == "" && !slices.ContainsFunc(ids, passesAfter)}, nil
}

func providerRules(ctx context.Context, st *store.Store) (map[string]oidc.Rules, error) {
	ps, err := st.OIDCProviders(ctx)
	if err != nil {
		return nil, err
	}
	rules := map[string]oidc.Rules{}
	for _, p := range ps {
		rules[p.Name] = ProviderRules(p)
	}
	return rules, nil
}

// ProviderRules are the rules of who may sign in through p.
func ProviderRules(p *store.OIDCProvider) oidc.Rules {
	return oidc.Rules{Emails: p.AllowEmails, Domains: p.AllowDomains, Claims: p.AllowClaims}
}

func passes(rules map[string]oidc.Rules, id *store.Identity) bool {
	r, ok := rules[id.Provider]
	return ok && r.Allow(id.Claims)
}

// EndAccess ends the sessions of the user who lost sign-in through
// provider and, when the loss says so, revokes their tokens and connected
// apps. It returns the audit's detail of a revocation, "" for none.
func EndAccess(ctx context.Context, st *store.Store, provider string, loss AccessLoss) (string, error) {
	tokens, apps, err := st.EndAccess(ctx, loss.User.ID, loss.Revoke)
	if err != nil || !loss.Revoke {
		return "", err
	}
	return fmt.Sprintf("%s: no password and no sign-in left; %s, %s revoked", provider, amount(tokens, "token"), amount(apps, "app")), nil
}

func amount(n int, unit string) string {
	if n == 1 {
		return "1 " + unit
	}
	return fmt.Sprintf("%d %ss", n, unit)
}

// ChangeAccess makes change once nobody loses sign-in by c, or anyway
// with yes, and then ends the access of whoever did, recording each
// revocation as user.access.revoke. It returns who loses sign-in, and
// whether the change was made: without yes and with a loss, it is not.
func ChangeAccess(ctx context.Context, st *store.Store, c AccessChange, yes bool, change func() error, record func(action, target, detail string) error) ([]AccessLoss, bool, error) {
	losses, err := LosingAccess(ctx, st, c)
	if err != nil {
		return nil, false, err
	}
	if len(losses) > 0 && !yes {
		return losses, false, nil
	}
	if err := change(); err != nil {
		return losses, false, err
	}
	for _, l := range losses {
		detail, err := EndAccess(ctx, st, c.Provider, l)
		if err != nil {
			return losses, true, err
		}
		if detail == "" {
			continue
		}
		if err := record("user.access.revoke", l.User.Name, detail); err != nil {
			return losses, true, err
		}
	}
	return losses, true, nil
}
