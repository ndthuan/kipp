package web

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/ndthuan/kipp/internal/oidc/oidctest"
	"github.com/ndthuan/kipp/internal/store"
)

const replacement = "a new obvious client secret"

func newProviderForm(issuer string) url.Values {
	return url.Values{"name": {"other-id"}, "label": {"Other ID"}, "issuer": {issuer}, "client_id": {"kipp-other"},
		"allow_email": {"ann@id.example\r\n\r\nbob@id.example"}, "allow_domain": {"team.example"}, "admin_email": {"ann@id.example"},
		"create_users": {"on"}, "secret": {replacement}}
}

func (e *signInEnv) bobSignedIn(t *testing.T) {
	t.Helper()
	ctx := context.Background()
	e.linkBobAhead(t, "bob@id.example")
	_, err := e.st.UsePendingLink(ctx, "some-id", "bob@id.example", "sub-bob", map[string]any{"email": "bob@id.example", "email_verified": true}, time.Now())
	must(t, err)
}

func (e *env) provider(t *testing.T, name string) *store.OIDCProvider {
	t.Helper()
	p, err := e.st.OIDCProvider(context.Background(), name)
	if err != nil {
		return nil
	}
	return p
}

func TestTheSignInPageShowsEachProviderAndItsRedirectURIAndNeverASecret(t *testing.T) {
	e := signInSite(t)
	e.bobSignedIn(t)
	admin := e.login(t, "admin")
	code, page := get(t, admin, e.srv.URL+"/admin/sign-in")
	eq(t, "sign-in", code, http.StatusOK)
	selfContained(t, page)
	contains(t, page, "<h1>Sign-in</h1>", "Some ID", "<code>some-id</code>", "<code>"+e.fake.Issuer+"</code>", "<code>kipp-ci</code>",
		"<code>"+publicURL+"/login/oidc/some-id/callback</code>", "id.example", "1 user",
		`action="/admin/sign-in"`, `action="/admin/sign-in/some-id"`, `action="/admin/sign-in/some-id/secret"`, `href="/admin/sign-in/some-id/remove"`,
		`href="/admin/sign-in" aria-current="page">Sign-in</a>`, `data-list="a domain"`, "lists.js")
	lacks(t, page, "an obvious client secret", "no sign-in is offered")
}

func TestWithoutABaseURLTheSignInPageSaysNoSignInIsOffered(t *testing.T) {
	e := site(t)
	admin := e.login(t, "admin")
	code, page := get(t, admin, e.srv.URL+"/admin/sign-in")
	eq(t, "sign-in", code, http.StatusOK)
	contains(t, page, "no sign-in is offered", "No provider is added")
	fake := oidctest.New(t, "kipp-ci", "an obvious client secret")
	e.sudo(t, admin)
	res, _ := e.form(t, admin, "/admin/sign-in", newProviderForm(fake.Issuer))
	eq(t, "added", res.StatusCode, http.StatusSeeOther)
	_, page = get(t, admin, e.srv.URL+"/admin/sign-in")
	contains(t, page, "none without <code>--base-url</code>")
	lacks(t, page, "/login/oidc/other-id/callback")
}

func TestAnAdminAddsAProviderUnderSudoAndTheFormComesBackFilledButTheSecret(t *testing.T) {
	e := signInSite(t)
	admin := e.login(t, "admin")
	form := newProviderForm(e.fake.Issuer)
	res, page := e.form(t, admin, "/admin/sign-in", form)
	eq(t, "without sudo", res.StatusCode, http.StatusForbidden)
	contains(t, page, "add a sign-in provider", `name="carry.issuer" value="`+e.fake.Issuer+`"`, `name="carry.create_users" value="on"`)
	lacks(t, page, replacement)
	if e.provider(t, "other-id") != nil {
		t.Fatal("added without sudo")
	}

	e.sudo(t, admin)
	bad := newProviderForm("http://192.0.2.1")
	res, page = e.form(t, admin, "/admin/sign-in", bad)
	eq(t, "a bad issuer", res.StatusCode, http.StatusBadRequest)
	contains(t, page, `role="alert"`, "Issuer &#34;http://192.0.2.1&#34; must be an https:// URL", `value="http://192.0.2.1"`, `value="Other ID"`, "ann@id.example\nbob@id.example</textarea>")
	lacks(t, page, replacement)
	for what, c := range map[string]struct {
		field, value, says string
	}{
		"no rule":           {"allow_email", "", "A provider needs at least one allowed email, domain or claim"},
		"a bad name":        {"name", "Other ID", "is not a name a provider can have"},
		"a bad claim":       {"allow_claim", "groups", "Allowed claims: &#34;groups&#34; is not a claim rule"},
		"no secret":         {"secret", "", "Client secret is required"},
		"no discovery":      {"issuer", e.fake.Issuer + "/nothing", "Issuer was not read"},
		"a name taken":      {"name", "some-id", "a provider called some-id is there already"},
		"a client id empty": {"client_id", "", "Client id is required"},
	} {
		f := newProviderForm(e.fake.Issuer)
		f.Set(c.field, c.value)
		if what == "no rule" {
			f.Del("allow_domain")
		}
		res, page = e.form(t, admin, "/admin/sign-in", f)
		if res.StatusCode != http.StatusBadRequest && res.StatusCode != http.StatusConflict {
			t.Fatalf("%s: %d", what, res.StatusCode)
		}
		contains(t, page, c.says)
	}
	if e.provider(t, "other-id") != nil {
		t.Fatal("a refused form added a provider")
	}

	unreachable := newProviderForm("https://127.0.0.1:1")
	unreachable.Set("name", "unreachable")
	res, _ = e.form(t, admin, "/admin/sign-in", unreachable)
	eq(t, "an issuer not reached", res.StatusCode, http.StatusBadRequest)
	unreachable.Set("no_check", "on")
	res, _ = e.form(t, admin, "/admin/sign-in", unreachable)
	eq(t, "not checked", res.StatusCode, http.StatusSeeOther)
	must(t, e.st.DeleteOIDCProvider(context.Background(), "unreachable"))

	_, page = get(t, admin, e.srv.URL+"/admin/sign-in")
	form.Set("once", oneTimeOf(t, page))
	res, _ = e.form(t, admin, "/admin/sign-in", form)
	eq(t, "added", res.StatusCode, http.StatusSeeOther)
	eq(t, "led to", res.Header.Get("Location"), "/admin/sign-in?done=provider-added")
	res, _ = e.form(t, admin, "/admin/sign-in", form)
	eq(t, "sent again", res.StatusCode, http.StatusConflict)
	p := e.provider(t, "other-id")
	eq(t, "the label", p.Label, "Other ID")
	eq(t, "the emails", strings.Join(p.AllowEmails, " "), "ann@id.example bob@id.example")
	eq(t, "create users", p.CreateUsers, true)
	ps, err := e.st.OIDCProviders(context.Background())
	must(t, err)
	eq(t, "providers", len(ps), 2)
	audit := e.audit(t)
	contains(t, audit, "admin auth.add other-id issuer "+e.fake.Issuer)
	lacks(t, audit, replacement)
	_, page = get(t, admin, e.srv.URL+"/admin/sign-in?done=provider-added")
	contains(t, page, "The provider is added.", "Other ID")
	lacks(t, page, replacement)
}

func TestNobodyButAnAdminReachesTheSignInPageOrItsForms(t *testing.T) {
	e := signInSite(t)
	bob := e.login(t, "bob")
	code, _ := get(t, bob, e.srv.URL+"/admin/sign-in")
	eq(t, "the page", code, http.StatusForbidden)
	code, _ = get(t, bob, e.srv.URL+"/admin/sign-in/some-id/remove")
	eq(t, "the removal's page", code, http.StatusForbidden)
	for _, path := range []string{"/admin/sign-in", "/admin/sign-in/some-id", "/admin/sign-in/some-id/secret", "/admin/sign-in/some-id/remove",
		"/admin/users/alice/links", "/admin/users/alice/links/some-id/remove"} {
		res, _ := e.form(t, bob, path, url.Values{"confirmed": {"1"}, "secret": {"x"}, "provider": {"some-id"}, "email": {"a@id.example"}})
		eq(t, path, res.StatusCode, http.StatusForbidden)
	}
	_, page := get(t, bob, e.srv.URL+"/")
	lacks(t, page, `href="/admin/sign-in"`)
	if e.provider(t, "some-id") == nil {
		t.Fatal("a user removed the provider")
	}
}

func TestAChangeThatTakesSignInNamesWhoAndWaitsForTheConfirmation(t *testing.T) {
	e := signInSite(t)
	e.bobSignedIn(t)
	admin := e.login(t, "admin")
	e.sudo(t, admin)
	change := url.Values{"label": {"Some ID"}, "issuer": {e.fake.Issuer}, "client_id": {"kipp-ci"}, "allow_domain": {"elsewhere.example"}}
	res, page := e.form(t, admin, "/admin/sign-in/some-id", change)
	eq(t, "asked", res.StatusCode, http.StatusOK)
	contains(t, page, "take sign-in from bob?", "bob: loses sign-in through some-id; their sessions end", "Nothing is changed until you confirm",
		`name="confirmed" value="1"`, `name="allow_domain" value="elsewhere.example"`, `action="/admin/sign-in/some-id"`)
	eq(t, "unchanged", strings.Join(e.provider(t, "some-id").AllowDomains, " "), "id.example")

	change.Set("confirmed", "1")
	res, _ = e.form(t, admin, "/admin/sign-in/some-id", change)
	eq(t, "changed", res.StatusCode, http.StatusSeeOther)
	eq(t, "led to", res.Header.Get("Location"), "/admin/sign-in?done=provider-changed")
	eq(t, "the rule", strings.Join(e.provider(t, "some-id").AllowDomains, " "), "elsewhere.example")
	contains(t, e.audit(t), "admin auth.set some-id")

	change = url.Values{"label": {"Renamed"}, "issuer": {e.fake.Issuer}, "client_id": {"kipp-ci"}, "allow_domain": {"elsewhere.example"}}
	res, _ = e.form(t, admin, "/admin/sign-in/some-id", change)
	eq(t, "a change nobody loses by", res.StatusCode, http.StatusSeeOther)
	eq(t, "the label", e.provider(t, "some-id").Label, "Renamed")

	change.Set("allow_domain", "")
	res, page = e.form(t, admin, "/admin/sign-in/some-id", change)
	eq(t, "refused", res.StatusCode, http.StatusBadRequest)
	contains(t, page, "A provider needs at least one", `value="Renamed"`)
}

func TestANewClientSecretIsSealedAndNeverShown(t *testing.T) {
	e := signInSite(t)
	admin := e.login(t, "admin")
	res, _ := e.form(t, admin, "/admin/sign-in/some-id/secret", url.Values{"secret": {replacement}})
	eq(t, "without sudo", res.StatusCode, http.StatusForbidden)
	e.sudo(t, admin)
	res, page := e.form(t, admin, "/admin/sign-in/some-id/secret", url.Values{"secret": {""}})
	eq(t, "empty", res.StatusCode, http.StatusBadRequest)
	contains(t, page, "Client secret is required")
	res, _ = e.form(t, admin, "/admin/sign-in/some-id/secret", url.Values{"secret": {replacement}})
	eq(t, "set", res.StatusCode, http.StatusSeeOther)
	eq(t, "sealed", string(e.provider(t, "some-id").Secret), "the-sealed-bytes")
	contains(t, e.audit(t), "admin auth.secret some-id")
	lacks(t, e.audit(t), replacement)
	_, page = get(t, admin, e.srv.URL+"/admin/sign-in?done=provider-rekeyed")
	contains(t, page, "The client secret is set.")
	lacks(t, page, replacement, "the-sealed-bytes")
}

func TestARemovalAsksFirstNamingWhoLosesSignIn(t *testing.T) {
	e := signInSite(t)
	e.bobSignedIn(t)
	admin := e.login(t, "admin")
	e.sudo(t, admin)
	code, page := get(t, admin, e.srv.URL+"/admin/sign-in/some-id/remove")
	eq(t, "asked", code, http.StatusOK)
	contains(t, page, "Remove the sign-in provider some-id?", "bob: loses sign-in through some-id", `name="confirmed" value="1"`)
	res, page := e.form(t, admin, "/admin/sign-in/some-id/remove", nil)
	eq(t, "unconfirmed", res.StatusCode, http.StatusOK)
	contains(t, page, "Remove the sign-in provider some-id?")
	if e.provider(t, "some-id") == nil {
		t.Fatal("removed before it was confirmed")
	}
	res, _ = e.form(t, admin, "/admin/sign-in/some-id/remove", url.Values{"confirmed": {"1"}})
	eq(t, "removed", res.StatusCode, http.StatusSeeOther)
	if e.provider(t, "some-id") != nil {
		t.Fatal("still there")
	}
	contains(t, e.audit(t), "admin auth.remove some-id")
	code, _ = get(t, admin, e.srv.URL+"/admin/sign-in/some-id/remove")
	eq(t, "gone", code, http.StatusNotFound)
}

func TestAUsersPageLinksAndUnlinksAndAsksFirstWhenUnlinkingEndsAccess(t *testing.T) {
	e := signInSite(t)
	e.bobSignedIn(t)
	admin := e.login(t, "admin")
	e.sudo(t, admin)
	code, page := get(t, admin, e.srv.URL+"/admin/users/bob")
	eq(t, "bob", code, http.StatusOK)
	contains(t, page, "Some ID: bob@id.example, last sign-in", `action="/admin/users/bob/links/some-id/remove"`, `action="/admin/users/bob/links"`,
		`<option value="some-id">Some ID</option>`)

	res, page := e.form(t, admin, "/admin/users/alice/links", url.Values{"provider": {"some-id"}, "email": {"bob@id.example"}})
	eq(t, "bob's email", res.StatusCode, http.StatusConflict)
	contains(t, page, "identity of bob", `value="bob@id.example"`, `role="alert"`)
	res, _ = e.form(t, admin, "/admin/users/alice/links", url.Values{"provider": {"some-id"}, "email": {"alice"}})
	eq(t, "not an email", res.StatusCode, http.StatusBadRequest)
	res, _ = e.form(t, admin, "/admin/users/alice/links", url.Values{"provider": {"some-id"}, "email": {"alice@id.example"}})
	eq(t, "linked", res.StatusCode, http.StatusSeeOther)
	eq(t, "led to", res.Header.Get("Location"), "/admin/users/alice?done=linked")
	contains(t, e.audit(t), "admin user.link alice some-id alice@id.example")
	_, page = get(t, admin, e.srv.URL+"/admin/users/alice?done=linked")
	contains(t, page, "Some ID: alice@id.example, <span class=\"sub\">pending")

	res, _ = e.form(t, admin, "/admin/users/alice/links/some-id/remove", nil)
	eq(t, "a pending link goes at once", res.StatusCode, http.StatusSeeOther)
	contains(t, e.audit(t), "admin user.unlink alice some-id: 0 identities, 1 pending link")

	res, page = e.form(t, admin, "/admin/users/bob/links/some-id/remove", nil)
	eq(t, "asked", res.StatusCode, http.StatusOK)
	contains(t, page, "Unlink bob from some-id?", "bob: loses sign-in through some-id", `name="confirmed" value="1"`)
	ids, err := e.st.UserIdentities(context.Background(), e.userID(t, "bob"))
	must(t, err)
	eq(t, "still linked", len(ids), 1)
	res, _ = e.form(t, admin, "/admin/users/bob/links/some-id/remove", url.Values{"confirmed": {"1"}})
	eq(t, "unlinked", res.StatusCode, http.StatusSeeOther)
	ids, err = e.st.UserIdentities(context.Background(), e.userID(t, "bob"))
	must(t, err)
	eq(t, "unlinked", len(ids), 0)
}

func (e *env) userID(t *testing.T, name string) int64 {
	t.Helper()
	u, err := e.st.UserByName(context.Background(), name)
	must(t, err)
	return u.ID
}

func TestTheAccountPageListsTheUsersOwnIdentities(t *testing.T) {
	e := signInSite(t)
	e.bobSignedIn(t)
	_, page := get(t, e.login(t, "bob"), e.srv.URL+"/account")
	contains(t, page, "Some ID: bob@id.example")
	_, page = get(t, e.login(t, "alice"), e.srv.URL+"/account")
	lacks(t, page, "Some ID", `id="signin-heading"`)
}
