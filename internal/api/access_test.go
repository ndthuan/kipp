package api

import (
	"context"
	"testing"
	"time"

	"github.com/ndthuan/kipp/internal/store"
)

func accessFixture(t *testing.T) (*env, *store.User, *store.User) {
	t.Helper()
	e := newEnv(t)
	ctx := context.Background()
	for _, name := range []string{"one", "two"} {
		must(t, e.st.AddOIDCProvider(ctx, store.OIDCProvider{Name: name, Label: name, Issuer: "https://id.example", ClientID: "c",
			Secret: []byte("sealed"), AllowDomains: []string{"id.example"}}))
	}
	ann := e.person(t, "ann", false).u
	bob := e.person(t, "bob", false).u
	must(t, e.st.ResetPassword(ctx, bob.ID, ""))
	for _, l := range []struct {
		provider string
		user     *store.User
	}{{"one", ann}, {"one", bob}, {"two", bob}} {
		email := l.user.Name + "@id.example"
		must(t, e.st.AddPendingLink(ctx, l.provider, email, l.user.ID))
		_, err := e.st.UsePendingLink(ctx, l.provider, email, "sub-"+l.user.Name, map[string]any{"email": email, "email_verified": true}, time.Now())
		must(t, err)
	}
	return e, ann, bob
}

func TestLosingAccessNamesWhoseOnlyWayInGoes(t *testing.T) {
	e, ann, bob := accessFixture(t)
	ctx := context.Background()
	losses, err := LosingAccess(ctx, e.st, AccessChange{Provider: "one", Removed: true})
	must(t, err)
	eq(t, "losses", len(losses), 2)
	eq(t, "ann first", losses[0].User.ID, ann.ID)
	eq(t, "ann keeps her password", losses[0].Revoke, false)
	eq(t, "bob keeps two", losses[1].Revoke, false)

	losses, err = LosingAccess(ctx, e.st, AccessChange{Provider: "two", Unlink: bob})
	must(t, err)
	eq(t, "bob loses two", len(losses), 1)
	eq(t, "bob still has one", losses[0].Revoke, false)

	losses, err = LosingAccess(ctx, e.st, AccessChange{Provider: "one", Rules: ProviderRules(&store.OIDCProvider{AllowEmails: []string{"ann@id.example"}})})
	must(t, err)
	eq(t, "a narrower rule", len(losses), 1)
	eq(t, "takes bob", losses[0].User.ID, bob.ID)
}

func TestEndAccessEndsSessionsAndRevokesWhenNothingIsLeft(t *testing.T) {
	e, _, bob := accessFixture(t)
	ctx := context.Background()
	_, err := e.st.CreateToken(ctx, bob.ID, "ci", "a-token-hash")
	must(t, err)
	loss := AccessLoss{User: bob}
	detail, err := EndAccess(ctx, e.st, "one", loss)
	must(t, err)
	eq(t, "no revocation, no detail", detail, "")
	loss.Revoke = true
	detail, err = EndAccess(ctx, e.st, "one", loss)
	must(t, err)
	eq(t, "detail", detail, "one: no password and no sign-in left; 1 token, 0 apps revoked")
	eq(t, "says", loss.Says("one"), "bob: loses sign-in through one; no password and no other sign-in is left, so their tokens and connected apps are revoked")
	eq(t, "says sessions", AccessLoss{User: bob}.Says("one"), "bob: loses sign-in through one; their sessions end")
}
