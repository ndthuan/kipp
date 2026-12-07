package api

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/ndthuan/kipp/internal/oidc/oidctest"
	"github.com/ndthuan/kipp/internal/secretbox"
	"github.com/ndthuan/kipp/internal/store"
)

const someClientSecret = "an obvious client secret"

func someInput(issuer string) ProviderInput {
	return ProviderInput{Name: "some-id", Label: "Some ID", Issuer: issuer, ClientID: "kipp-ci", AllowDomains: []string{"id.example"}}
}

func TestAnAdminAddsASignInProviderWithItsSecretSealedAndKeptOutOfTheAudit(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	root := e.root(t)
	fake := oidctest.New(t, "kipp-ci", someClientSecret)
	must(t, e.api.svc.AddSignInProvider(ctx, root.u, root.sess, someInput(fake.Issuer), someClientSecret))
	p, err := e.st.OIDCProvider(ctx, "some-id")
	must(t, err)
	opened, err := secretbox.Open(testSecretKey, "oidc:some-id", p.Secret)
	must(t, err)
	eq(t, "the secret", string(opened), someClientSecret)
	eq(t, "audit", e.lastAudit(t), "root auth.add some-id: issuer "+fake.Issuer+", client id kipp-ci, label Some ID, allow domain id.example, create users off")

	err = e.api.svc.AddSignInProvider(ctx, root.u, root.sess, someInput(fake.Issuer), someClientSecret)
	is(t, "a name taken", err, ErrConflict)
	contains(t, err.Error(), "a provider called some-id is there already")

	in := someInput(fake.Issuer)
	in.Name, in.Label = "other", ""
	must(t, e.api.svc.AddSignInProvider(ctx, root.u, root.sess, in, someClientSecret))
	other, err := e.st.OIDCProvider(ctx, "other")
	must(t, err)
	eq(t, "a label left out is the name", other.Label, "other")

	all, err := e.api.svc.SignInProviders(ctx, root.u)
	must(t, err)
	eq(t, "providers", len(all), 2)
	eq(t, "by name", all[0].Name, "other")
	for _, a := range e.audit(t) {
		if strings.Contains(a.Detail, someClientSecret) {
			t.Fatalf("the audit holds the client secret: %s", a.Detail)
		}
	}
}

func TestAProviderIsRefusedForEachFieldItMayNotHaveAndForAnIssuerThatIsNotOne(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	root := e.root(t)
	fake := oidctest.New(t, "kipp-ci", someClientSecret)
	for what, c := range map[string]struct {
		tune   func(*ProviderInput)
		secret string
		field  string
	}{
		"a bad name":            {func(in *ProviderInput) { in.Name = "Some ID" }, someClientSecret, FieldName},
		"no issuer":             {func(in *ProviderInput) { in.Issuer = "" }, someClientSecret, FieldIssuer},
		"an issuer over http":   {func(in *ProviderInput) { in.Issuer = "http://192.0.2.1" }, someClientSecret, FieldIssuer},
		"no client id":          {func(in *ProviderInput) { in.ClientID = "" }, someClientSecret, FieldClientID},
		"a label of two lines":  {func(in *ProviderInput) { in.Label = "a\nb" }, someClientSecret, FieldLabel},
		"a bad email":           {func(in *ProviderInput) { in.AllowEmails = []string{"nobody"} }, someClientSecret, FieldAllowEmail},
		"a bad domain":          {func(in *ProviderInput) { in.AllowDomains = []string{"-x-"} }, someClientSecret, FieldAllowDomain},
		"a bad claim":           {func(in *ProviderInput) { in.AllowClaims = []string{"groups"} }, someClientSecret, FieldAllowClaim},
		"a bad admin email":     {func(in *ProviderInput) { in.AdminEmails = []string{"x@"} }, someClientSecret, FieldAdminEmail},
		"no allow rule":         {func(in *ProviderInput) { in.AllowDomains = nil }, someClientSecret, FieldRules},
		"no secret":             {func(*ProviderInput) {}, "", FieldSecret},
		"a secret of two lines": {func(*ProviderInput) {}, "a\nb", FieldSecret},
		"no discovery document": {func(in *ProviderInput) { in.Issuer += "/nothing" }, someClientSecret, FieldIssuer},
	} {
		in := someInput(fake.Issuer)
		c.tune(&in)
		err := e.api.svc.AddSignInProvider(ctx, root.u, root.sess, in, c.secret)
		is(t, what, err, ErrBadInput)
		var pe *ProviderError
		if !errors.As(err, &pe) || pe.Field != c.field {
			t.Fatalf("%s: %v, want a refusal of %s", what, err, c.field)
		}
	}
	all, err := e.api.svc.SignInProviders(ctx, root.u)
	must(t, err)
	eq(t, "providers added", len(all), 0)
}

func TestOnlyAnAdminInSudoModeChangesSignIn(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	root, alice := e.root(t), e.person(t, "alice", false)
	stale := e.person(t, "stale", true)
	fake := oidctest.New(t, "kipp-ci", someClientSecret)
	must(t, e.api.svc.AddSignInProvider(ctx, root.u, root.sess, someInput(fake.Issuer), someClientSecret))
	for who, p := range map[string]*person{"a user": alice, "an admin out of sudo mode": stale} {
		want := ErrForbidden
		if p.u.Admin {
			want = ErrSudoRequired
		}
		is(t, who+" adds", e.api.svc.AddSignInProvider(ctx, p.u, p.sess, ProviderInput{Name: "x"}, someClientSecret), want)
		_, _, err := e.api.svc.ChangeSignInProvider(ctx, p.u, p.sess, someInput(fake.Issuer), true)
		is(t, who+" changes", err, want)
		is(t, who+" sets a secret", e.api.svc.SetSignInProviderSecret(ctx, p.u, p.sess, "some-id", "x"), want)
		_, _, err = e.api.svc.RemoveSignInProvider(ctx, p.u, p.sess, "some-id", true)
		is(t, who+" removes", err, want)
		is(t, who+" links", e.api.svc.LinkUser(ctx, p.u, p.sess, "alice", "some-id", "a@id.example"), want)
		_, _, err = e.api.svc.UnlinkUser(ctx, p.u, p.sess, "alice", "some-id", true)
		is(t, who+" unlinks", err, want)
	}
	_, err := e.api.svc.SignInProviders(ctx, alice.u)
	is(t, "a user reads the providers", err, ErrForbidden)
	_, err = e.api.svc.UserSignIns(ctx, alice.u, "root")
	is(t, "a user reads another's identities", err, ErrForbidden)
	_, err = e.api.svc.LosingSignIn(ctx, alice.u, "some-id", "")
	is(t, "a user asks who loses sign-in", err, ErrForbidden)
}

func signedInThrough(t *testing.T, e *env, provider, name, email string) {
	t.Helper()
	ctx := context.Background()
	u := e.user(t, name)
	must(t, e.st.AddPendingLink(ctx, provider, email, u.ID))
	_, err := e.st.UsePendingLink(ctx, provider, email, "sub-"+name, map[string]any{"email": email, "email_verified": true}, time.Now())
	must(t, err)
}

func TestAChangeThatTakesSignInIsMadeOnlyWhenConfirmedAndEndsWhatGoesWithIt(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	root := e.root(t)
	e.person(t, "bob", false)
	fake := oidctest.New(t, "kipp-ci", someClientSecret)
	must(t, e.api.svc.AddSignInProvider(ctx, root.u, root.sess, someInput(fake.Issuer), someClientSecret))
	signedInThrough(t, e, "some-id", "bob", "bob@id.example")
	must(t, e.st.ResetPassword(ctx, e.user(t, "bob").ID, ""))

	in := someInput(fake.Issuer)
	in.AllowDomains = []string{"elsewhere.example"}
	losses, done, err := e.api.svc.ChangeSignInProvider(ctx, root.u, root.sess, in, false)
	must(t, err)
	eq(t, "made", done, false)
	eq(t, "losses", len(losses), 1)
	eq(t, "who", losses[0].User.Name, "bob")
	eq(t, "revoked", losses[0].Revoke, true)
	p, err := e.st.OIDCProvider(ctx, "some-id")
	must(t, err)
	eq(t, "the rules are as they were", strings.Join(p.AllowDomains, " "), "id.example")

	_, done, err = e.api.svc.ChangeSignInProvider(ctx, root.u, root.sess, in, true)
	must(t, err)
	eq(t, "made", done, true)
	rows := e.audit(t)
	eq(t, "the change", rows[len(rows)-2].Action, "auth.set")
	eq(t, "the revocation", e.lastAudit(t), "root user.access.revoke bob: some-id: no password and no sign-in left; 0 tokens, 0 apps revoked")

	in.AllowDomains = []string{"id.example"}
	in.Label = "Some other ID"
	losses, done, err = e.api.svc.ChangeSignInProvider(ctx, root.u, root.sess, in, false)
	must(t, err)
	eq(t, "a change nobody loses by is made at once", done, true)
	eq(t, "losses", len(losses), 0)
	_, _, err = e.api.svc.ChangeSignInProvider(ctx, root.u, root.sess, ProviderInput{Name: "none", Issuer: fake.Issuer, ClientID: "c", AllowDomains: []string{"id.example"}}, true)
	is(t, "no such provider", err, ErrNotFound)
}

func TestARemovalAndAnUnlinkSayWhoLosesSignInFirst(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	root := e.root(t)
	e.person(t, "bob", false)
	fake := oidctest.New(t, "kipp-ci", someClientSecret)
	must(t, e.api.svc.AddSignInProvider(ctx, root.u, root.sess, someInput(fake.Issuer), someClientSecret))
	signedInThrough(t, e, "some-id", "bob", "bob@id.example")

	losses, err := e.api.svc.LosingSignIn(ctx, root.u, "some-id", "")
	must(t, err)
	eq(t, "removing loses", len(losses), 1)
	losses, err = e.api.svc.LosingSignIn(ctx, root.u, "some-id", "bob")
	must(t, err)
	eq(t, "unlinking bob loses", len(losses), 1)
	eq(t, "bob keeps his password", losses[0].Revoke, false)
	losses, err = e.api.svc.LosingSignIn(ctx, root.u, "some-id", "root")
	must(t, err)
	eq(t, "unlinking root loses", len(losses), 0)

	_, done, err := e.api.svc.UnlinkUser(ctx, root.u, root.sess, "bob", "some-id", false)
	must(t, err)
	eq(t, "unlinked unconfirmed", done, false)
	_, done, err = e.api.svc.UnlinkUser(ctx, root.u, root.sess, "bob", "some-id", true)
	must(t, err)
	eq(t, "unlinked", done, true)
	eq(t, "audit", e.lastAudit(t), "root user.unlink bob: some-id: 1 identity, 0 pending links, sessions ended")

	signedInThrough(t, e, "some-id", "bob", "bob@id.example")
	_, done, err = e.api.svc.RemoveSignInProvider(ctx, root.u, root.sess, "some-id", false)
	must(t, err)
	eq(t, "removed unconfirmed", done, false)
	_, done, err = e.api.svc.RemoveSignInProvider(ctx, root.u, root.sess, "some-id", true)
	must(t, err)
	eq(t, "removed", done, true)
	eq(t, "audit", e.lastAudit(t), "root auth.remove some-id: ")
	_, err = e.st.OIDCProvider(ctx, "some-id")
	is(t, "gone", err, store.ErrNotFound)
}

func TestAnAdminLinksAUserAheadAndSetsASecret(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	root := e.root(t)
	e.person(t, "bob", false)
	fake := oidctest.New(t, "kipp-ci", someClientSecret)
	must(t, e.api.svc.AddSignInProvider(ctx, root.u, root.sess, someInput(fake.Issuer), someClientSecret))

	must(t, e.api.svc.LinkUser(ctx, root.u, root.sess, "bob", "some-id", "Bob@id.example"))
	eq(t, "audit", e.lastAudit(t), "root user.link bob: some-id Bob@id.example")
	before := len(e.audit(t))
	must(t, e.api.svc.LinkUser(ctx, root.u, root.sess, "bob", "some-id", "bob@id.example"))
	eq(t, "a link bob has is no change", len(e.audit(t)), before)
	err := e.api.svc.LinkUser(ctx, root.u, root.sess, "root", "some-id", "bob@id.example")
	is(t, "an email that is bob's", err, ErrConflict)
	contains(t, err.Error(), "pending for bob")
	is(t, "a bad email", e.api.svc.LinkUser(ctx, root.u, root.sess, "bob", "some-id", "bob"), ErrBadInput)
	is(t, "no such provider", e.api.svc.LinkUser(ctx, root.u, root.sess, "bob", "none", "bob@id.example"), ErrNotFound)
	is(t, "no such user", e.api.svc.LinkUser(ctx, root.u, root.sess, "nobody", "some-id", "x@id.example"), ErrNotFound)
	ins, err := e.api.svc.UserSignIns(ctx, root.u, "bob")
	must(t, err)
	eq(t, "pending", len(ins.Pending), 1)
	eq(t, "identities", len(ins.Identities), 0)
	own, err := e.api.svc.OwnSignIns(ctx, e.user(t, "bob"))
	must(t, err)
	eq(t, "bob's own", own.Pending[0].Email, "Bob@id.example")
	all, err := e.api.svc.SignInProviders(ctx, root.u)
	must(t, err)
	eq(t, "linked", all[0].Linked, 1)

	must(t, e.api.svc.SetSignInProviderSecret(ctx, root.u, root.sess, "some-id", "a new obvious client secret"))
	eq(t, "audit", e.lastAudit(t), "root auth.secret some-id: ")
	p, err := e.st.OIDCProvider(ctx, "some-id")
	must(t, err)
	opened, err := secretbox.Open(testSecretKey, "oidc:some-id", p.Secret)
	must(t, err)
	eq(t, "the secret", string(opened), "a new obvious client secret")
	is(t, "an empty secret", e.api.svc.SetSignInProviderSecret(ctx, root.u, root.sess, "some-id", ""), ErrBadInput)
	is(t, "no such provider", e.api.svc.SetSignInProviderSecret(ctx, root.u, root.sess, "none", "x"), ErrNotFound)
}

func TestNoCheckAddsAProviderWhoseIssuerCannotBeReachedYet(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	root := e.root(t)
	in := someInput("https://127.0.0.1:1")
	is(t, "checked", e.api.svc.AddSignInProvider(ctx, root.u, root.sess, in, someClientSecret), ErrBadInput)
	in.NoCheck = true
	must(t, e.api.svc.AddSignInProvider(ctx, root.u, root.sess, in, someClientSecret))
	in.Issuer, in.NoCheck = "https://127.0.0.1:2", false
	_, _, err := e.api.svc.ChangeSignInProvider(ctx, root.u, root.sess, in, true)
	is(t, "a new issuer checked", err, ErrBadInput)
	in.NoCheck = true
	_, done, err := e.api.svc.ChangeSignInProvider(ctx, root.u, root.sess, in, true)
	must(t, err)
	eq(t, "changed", done, true)
}

func TestAProviderErrorNamesItsFieldAndALossSaysWhatGoesWithIt(t *testing.T) {
	eq(t, "a field", (&ProviderError{FieldIssuer, "is required"}).Error(), "issuer is required")
	eq(t, "the rules", (&ProviderError{FieldRules, "a provider needs a rule"}).Error(), "a provider needs a rule")
	is(t, "a bad input", &ProviderError{FieldLabel, "is too long"}, ErrBadInput)
	bob := &store.User{Name: "bob"}
	eq(t, "sessions", AccessLoss{User: bob}.Says("some-id"), "bob: loses sign-in through some-id; their sessions end")
	contains(t, AccessLoss{User: bob, Revoke: true}.Says("some-id"), "their tokens and connected apps are revoked")
}
