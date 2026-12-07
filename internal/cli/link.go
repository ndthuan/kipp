package cli

import (
	"context"
	"errors"
	"fmt"
	"strconv"

	"github.com/ndthuan/kipp/internal/api"
	"github.com/ndthuan/kipp/internal/oidc"
	"github.com/ndthuan/kipp/internal/store"
)

func (c *userCmd) link(ctx context.Context, st *store.Store, name string) error {
	if c.provider == "" {
		return refused("link needs --provider")
	}
	if err := oidc.CheckEmail(c.email); err != nil {
		return refused("--email " + err.Error())
	}
	u, p, err := userAndProvider(ctx, st, name, c.provider)
	if err != nil {
		return err
	}
	if have, err := st.PendingLink(ctx, p.Name, c.email); err == nil && have.UserID == u.ID {
		say(c.stdout, "%s: already linked to %s for %s", u.Name, p.Name, have.Email)
		return nil
	} else if err != nil && !errors.Is(err, store.ErrNotFound) {
		return err
	}
	var taken *store.LinkTakenError
	if err := st.AddPendingLink(ctx, p.Name, c.email, u.ID); errors.As(err, &taken) {
		return refused(fmt.Sprintf("%s at %s: %v", c.email, p.Name, taken))
	} else if err != nil {
		return err
	}
	say(c.stdout, "%s: linked to %s for %s; the first sign-in with that verified email becomes their identity", u.Name, p.Name, c.email)
	return record(ctx, st, "user.link", u.Name, p.Name+" "+c.email)
}

func (c *userCmd) unlink(ctx context.Context, st *store.Store, name string) error {
	if c.provider == "" {
		return refused("unlink needs --provider")
	}
	u, p, err := userAndProvider(ctx, st, name, c.provider)
	if err != nil {
		return err
	}
	return takeAccess(ctx, st, api.AccessChange{Provider: p.Name, Unlink: u}, c.yes, c.stdout, func() error {
		identities, links, err := st.Unlink(ctx, u.ID, p.Name)
		if err != nil {
			return err
		}
		if identities+links == 0 {
			say(c.stdout, "%s: nothing linked to %s", u.Name, p.Name)
			return nil
		}
		what := count(identities, "identity", "identities") + ", " + count(links, "pending link", "pending links")
		say(c.stdout, "%s: unlinked from %s (%s); their sessions ended", u.Name, p.Name, what)
		return record(ctx, st, "user.unlink", u.Name, p.Name+": "+api.UnlinkedDetail(identities, links))
	})
}

func count(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return strconv.Itoa(n) + " " + many
}

func userAndProvider(ctx context.Context, st *store.Store, user, provider string) (*store.User, *store.OIDCProvider, error) {
	u, err := findUser(ctx, st, user)
	if err != nil {
		return nil, nil, refused(err.Error())
	}
	p, err := st.OIDCProvider(ctx, provider)
	if errors.Is(err, store.ErrNotFound) {
		return nil, nil, refused("no provider called " + provider)
	}
	return u, p, err
}

func (c *userCmd) listLinks(ctx context.Context, st *store.Store, u *store.User) error {
	ids, err := st.UserIdentities(ctx, u.ID)
	if err != nil {
		return err
	}
	for _, id := range ids {
		last := "never signed in"
		if id.LastLoginAt != nil {
			last = "last sign-in " + id.LastLoginAt.UTC().Format("2006-01-02 15:04") + " UTC"
		}
		say(c.stdout, "%s  identity %s: %s, %s", u.Name, id.Provider, id.Email, last)
	}
	links, err := st.UserPendingLinks(ctx, u.ID)
	if err != nil {
		return err
	}
	for _, l := range links {
		say(c.stdout, "%s  pending %s: %s", u.Name, l.Provider, l.Email)
	}
	return nil
}
