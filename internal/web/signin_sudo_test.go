package web

import (
	"context"
	"log/slog"
	"maps"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/ndthuan/kipp/internal/jobstore"
	"github.com/ndthuan/kipp/internal/mcp"
	"github.com/ndthuan/kipp/internal/oauth"
	"github.com/ndthuan/kipp/internal/store"
)

func freshly(sub, email string, at time.Time) map[string]any {
	claims := person(sub, email, true)
	claims["auth_time"] = at.Unix()
	return claims
}

func (e *signInEnv) signedInAs(t *testing.T, user, sub string) *http.Client {
	t.Helper()
	u, err := e.st.UserByName(context.Background(), user)
	must(t, err)
	email := user + "@id.example"
	must(t, e.st.AddPendingLink(context.Background(), "some-id", email, u.ID))
	c := e.anon(t)
	res, _ := e.signIn(t, c, "", person(sub, email, true))
	eq(t, "the sign-in of "+user, res.StatusCode, http.StatusSeeOther)
	return c
}

func providerForm(t *testing.T, page string) url.Values {
	t.Helper()
	_, rest, ok := strings.Cut(page, `action="/sudo/oidc/some-id"`)
	if !ok {
		t.Fatalf("no Confirm with the provider in:\n%s", page)
	}
	form, _, _ := strings.Cut(rest, "</form>")
	return hiddenOf(form)
}

func (e *signInEnv) confirm(t *testing.T, c *http.Client, fields url.Values, claims map[string]any) (*http.Response, string) {
	t.Helper()
	e.fake.SignIn(claims)
	res, _ := postBody(t, c, e.srv.URL+"/sudo/oidc/some-id", fields)
	eq(t, "the start of the confirmation", res.StatusCode, http.StatusSeeOther)
	callback := e.callbackFrom(t, res.Header.Get("Location"))
	eq(t, "max_age", e.fake.Authorized().Get("max_age"), "0")
	req, err := http.NewRequest(http.MethodGet, callback, nil)
	must(t, err)
	return do(t, c, req)
}

func (e *signInEnv) sudoUntil(t *testing.T, c *http.Client) *time.Time {
	t.Helper()
	u, err := url.Parse(e.srv.URL)
	must(t, err)
	sess, err := e.st.Session(context.Background(), cookieNamed(t, c, u, "__Host-kipp_session").Value)
	must(t, err)
	return sess.SudoUntil
}

func TestAFreshSignInAtTheProviderGivesSudoAndRefillsTheRefusedForm(t *testing.T) {
	e := signInSite(t)
	bob := e.signedInAs(t, "bob", "sub-bob")
	res, page := e.form(t, bob, "/account/tokens", url.Values{"label": {"laptop"}, "days": {"30"}})
	eq(t, "a token without sudo", res.StatusCode, http.StatusForbidden)
	contains(t, page, "Confirm with Some ID", `action="/sudo"`, "Your password")
	contains(t, res.Header.Get("Content-Security-Policy"), "form-action 'self' http://127.0.0.1:*")

	res, _ = e.confirm(t, bob, providerForm(t, page), freshly("sub-bob", "bob@id.example", time.Now().Add(-time.Minute)))
	eq(t, "the confirmation", res.StatusCode, http.StatusSeeOther)
	eq(t, "back to the form, filled", res.Header.Get("Location"), "/account?days=30&fill=token&label=laptop")
	until := e.sudoUntil(t, bob)
	if until == nil || until.Before(time.Now().Add(119*time.Minute)) {
		t.Fatalf("sudo until %v", until)
	}
	res, _ = e.form(t, bob, "/account/tokens", url.Values{"label": {"laptop"}, "days": {"30"}})
	eq(t, "the token, sent again", res.StatusCode, http.StatusOK)
}

func TestNoOtherPageWidensWhereFormsMayGo(t *testing.T) {
	e := signInSite(t)
	bob := e.signedInAs(t, "bob", "sub-bob")
	for _, path := range []string{"/account", "/jobs", "/login"} {
		req, err := http.NewRequest(http.MethodGet, e.srv.URL+path, nil)
		must(t, err)
		res, _ := do(t, bob, req)
		contains(t, res.Header.Get("Content-Security-Policy"), "form-action 'self';")
	}
}

func TestAGrantsFormIsAppliedOnceAfterAFreshSignIn(t *testing.T) {
	e := signInSite(t)
	admin := e.signedInAs(t, "admin", "sub-admin")
	res, page := e.form(t, admin, "/admin/users/bob/grants", url.Values{"view": {"ask", "smoke"}, "build": {"ask"}})
	eq(t, "the grants without sudo", res.StatusCode, http.StatusForbidden)
	res, body := e.confirm(t, admin, providerForm(t, page), freshly("sub-admin", "admin@id.example", time.Now()))
	if res.StatusCode != http.StatusSeeOther {
		t.Fatalf("the confirmation: %d\n%s", res.StatusCode, body)
	}
	eq(t, "saved", res.Header.Get("Location"), "/admin/users/bob?done=grants")
	want := map[string]store.Perm{"ask": {View: true, Build: true}, "smoke": {View: true}}
	if got := e.perms(t, "bob"); !maps.Equal(got, want) {
		t.Fatalf("grants: got %v, want %v", got, want)
	}
	eq(t, "audited once", strings.Count(e.audit(t), "grants.set bob"), 1)
}

func TestAJobEditComesBackToTheEditorAfterAFreshSignIn(t *testing.T) {
	var je *jobsEnv
	e := signInOn(t, func(opts []Option) *env { je = jobsSiteWith(t, jobstore.Store, opts); return je.env })
	admin := e.signedInAs(t, "admin", "sub-admin")
	_, page := get(t, admin, e.srv.URL+"/jobs/smoke/edit")
	version := versionOf(t, page)
	res, page := e.form(t, admin, "/jobs/smoke/edit", url.Values{"yaml": {smokeChanged}, "version": {version}})
	eq(t, "without sudo", res.StatusCode, http.StatusForbidden)
	res, page = e.confirm(t, admin, providerForm(t, page), freshly("sub-admin", "admin@id.example", time.Now()))
	eq(t, "the confirmation", res.StatusCode, http.StatusOK)
	eq(t, "the text back", textareaOf(t, page), smokeChanged)
	eq(t, "nothing changed yet", string(je.definition(t, "smoke").Text), jobFiles["smoke.yml"])
}

func TestASignInThatIsNotFreshOrNotTheUsersGivesNoSudo(t *testing.T) {
	for what, claims := range map[string]map[string]any{
		"no auth_time":           person("sub-bob", "bob@id.example", true),
		"an auth_time 6m old":    freshly("sub-bob", "bob@id.example", time.Now().Add(-6*time.Minute)),
		"another identity":       freshly("sub-unknown", "bob@id.example", time.Now()),
		"another user's":         freshly("sub-alice", "alice@id.example", time.Now()),
		"the provider's refusal": nil,
	} {
		e := signInSite(t)
		e.signedInAs(t, "alice", "sub-alice")
		bob := e.signedInAs(t, "bob", "sub-bob")
		_, page := e.form(t, bob, "/account/tokens", url.Values{"label": {"laptop"}, "days": {"30"}})
		res, page := e.confirm(t, bob, providerForm(t, page), claims)
		eq(t, what, res.StatusCode, http.StatusForbidden)
		contains(t, page, "Confirm with Some ID", `name="carry.label" value="laptop"`)
		if e.sudoUntil(t, bob) != nil {
			t.Fatalf("%s gave sudo", what)
		}
		if what == "no auth_time" || what == "an auth_time 6m old" {
			contains(t, page, "Some ID did not confirm a fresh sign-in.")
		}
	}
}

func TestACallbackUnderAnotherSessionGivesNoSudo(t *testing.T) {
	e := signInSite(t)
	bob := e.signedInAs(t, "bob", "sub-bob")
	_, page := e.form(t, bob, "/account/tokens", url.Values{"label": {"laptop"}, "days": {"30"}})
	e.fake.SignIn(freshly("sub-bob", "bob@id.example", time.Now()))
	res, _ := postBody(t, bob, e.srv.URL+"/sudo/oidc/some-id", providerForm(t, page))
	callback := e.callbackFrom(t, res.Header.Get("Location"))

	other := e.signedInAs(t, "bob", "sub-bob")
	u, err := url.Parse(e.srv.URL)
	must(t, err)
	other.Jar.SetCookies(u, []*http.Cookie{cookieNamed(t, bob, u, "__Host-kipp_signin")})
	code, body := get(t, other, callback)
	eq(t, "a callback in another session", code, http.StatusForbidden)
	contains(t, body, "started in another session")
	if e.sudoUntil(t, other) != nil {
		t.Fatal("another session got sudo")
	}
}

func TestAFifthConfirmationDropsTheFirstsFormAndItsCallbackOnlyGivesSudo(t *testing.T) {
	e := signInSite(t)
	bob := e.signedInAs(t, "bob", "sub-bob")
	u, err := url.Parse(e.srv.URL)
	must(t, err)
	_, page := e.form(t, bob, "/account/tokens", url.Values{"label": {"first"}, "days": {"30"}})
	fields := providerForm(t, page)
	var callbacks []string
	var cookies []*http.Cookie
	for _, label := range []string{"first", "2", "3", "4", "5"} {
		e.fake.SignIn(freshly("sub-bob", "bob@id.example", time.Now()))
		fields.Set("carry.label", label)
		res, _ := postBody(t, bob, e.srv.URL+"/sudo/oidc/some-id", fields)
		callbacks = append(callbacks, e.callbackFrom(t, res.Header.Get("Location")))
		cookies = append(cookies, cookieNamed(t, bob, u, "__Host-kipp_signin"))
	}
	follow := func(i int) *http.Response {
		bob.Jar.SetCookies(u, []*http.Cookie{cookies[i]})
		req, err := http.NewRequest(http.MethodGet, callbacks[i], nil)
		must(t, err)
		res, _ := do(t, bob, req)
		return res
	}
	res := follow(4)
	eq(t, "the fifth", res.Header.Get("Location"), "/account?days=30&fill=token&label=5")
	res = follow(0)
	eq(t, "the first, whose form is gone", res.StatusCode, http.StatusSeeOther)
	eq(t, "back to the page, to send again", res.Header.Get("Location"), "/account")
}

func TestTheSudoPageOffersWhatTheUserHas(t *testing.T) {
	e := signInSite(t)
	bob := e.signedInAs(t, "bob", "sub-bob")
	_, page := e.form(t, bob, "/account/tokens", url.Values{"label": {"x"}, "days": {"30"}})
	contains(t, page, "Your password", "Confirm with Some ID")

	_, _, err := e.st.CreateUserWithIdentity(context.Background(), func(int) string { return "carol" }, "some-id", "sub-carol", "carol@id.example", nil, time.Now())
	must(t, err)
	c := e.anon(t)
	res, _ := e.signIn(t, c, "", person("sub-carol", "carol@id.example", true))
	eq(t, "carol's sign-in", res.StatusCode, http.StatusSeeOther)
	_, page = e.form(t, c, "/account/tokens", url.Values{"label": {"x"}, "days": {"30"}})
	contains(t, page, "Confirm with Some ID", "Confirm it is you")
	lacks(t, page, "Your password", `action="/sudo"`)

	plain := e.login(t, "alice")
	_, page = e.form(t, plain, "/account/tokens", url.Values{"label": {"x"}, "days": {"30"}})
	contains(t, page, "Your password")
	lacks(t, page, "Confirm with")
}

func TestASignInStraightToTheConsentPageGivesSudoOnlyWhenFresh(t *testing.T) {
	withOAuth := func(s *Site) {
		s.oauth = oauth.New(oauth.Config{Store: s.st, BaseURL: publicURL, ResourcePath: mcp.Path, Logger: slog.New(slog.DiscardHandler)})
	}
	for _, c := range []struct {
		claims map[string]any
		sudo   bool
	}{
		{freshly("sub-bob", "bob@id.example", time.Now()), true},
		{person("sub-bob", "bob@id.example", true), false},
		{freshly("sub-bob", "bob@id.example", time.Now().Add(-10*time.Minute)), false},
	} {
		e := signInOn(t, func(opts []Option) *env { return siteWith(t, append(opts, withOAuth)) })
		e.linkBobAhead(t, "bob@id.example")
		bob := e.anon(t)
		res, _ := e.signIn(t, bob, "/oauth/authorize?client_id=x", c.claims)
		eq(t, "the sign-in", res.StatusCode, http.StatusSeeOther)
		if got := e.sudoUntil(t, bob) != nil; got != c.sudo {
			t.Fatalf("auth_time %v: sudo %v, want %v", c.claims["auth_time"], got, c.sudo)
		}
	}
}
