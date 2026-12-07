package web

import (
	"bytes"
	"context"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	jose "github.com/go-jose/go-jose/v4"

	"github.com/ndthuan/kipp/internal/oidc"
	"github.com/ndthuan/kipp/internal/oidc/oidctest"
	"github.com/ndthuan/kipp/internal/store"
)

const publicURL = "https://ci.example.com"

type signInEnv struct {
	*env
	fake *oidctest.Provider
}

func signInSite(t *testing.T, rules ...func(*store.OIDCProvider)) *signInEnv {
	t.Helper()
	return signInOn(t, func(opts []Option) *env { return siteWith(t, opts) }, rules...)
}

func signInOn(t *testing.T, build func([]Option) *env, rules ...func(*store.OIDCProvider)) *signInEnv {
	t.Helper()
	fake := oidctest.New(t, "kipp-ci", "an obvious client secret")
	e := build([]Option{WithSignIn(SignIn{
		BaseURL: publicURL, Key: []byte("an obvious test device key 32 b."), Client: oidc.NewClient(nil),
		OpenSecret: func(provider string, sealed []byte) ([]byte, error) {
			if provider != "some-id" {
				t.Errorf("opened the secret of %q", provider)
			}
			return sealed, nil
		},
	})})
	p := store.OIDCProvider{Name: "some-id", Label: "Some ID", Issuer: fake.Issuer, ClientID: "kipp-ci",
		Secret: []byte("an obvious client secret"), AllowDomains: []string{"id.example"}}
	for _, f := range rules {
		f(&p)
	}
	must(t, e.st.AddOIDCProvider(context.Background(), p))
	return &signInEnv{env: e, fake: fake}
}

func (e *signInEnv) linkBobAhead(t *testing.T, email string) {
	t.Helper()
	u, err := e.st.UserByName(context.Background(), "bob")
	must(t, err)
	must(t, e.st.AddPendingLink(context.Background(), "some-id", email, u.ID))
}

func (e *signInEnv) start(t *testing.T, c *http.Client, next string) *http.Response {
	t.Helper()
	u := e.srv.URL + "/login/oidc/some-id"
	if next != "" {
		u += "?next=" + url.QueryEscape(next)
	}
	req, err := http.NewRequest(http.MethodGet, u, nil)
	must(t, err)
	res, _ := do(t, c, req)
	return res
}

func (e *signInEnv) callbackFrom(t *testing.T, authorize string) string {
	t.Helper()
	hc := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := hc.Get(authorize)
	must(t, err)
	_ = res.Body.Close()
	back, err := url.Parse(res.Header.Get("Location"))
	must(t, err)
	eq(t, "the provider sends the browser back to", back.Scheme+"://"+back.Host+back.Path, publicURL+"/login/oidc/some-id/callback")
	return e.srv.URL + back.Path + "?" + back.RawQuery
}

func (e *signInEnv) signIn(t *testing.T, c *http.Client, next string, claims map[string]any) (*http.Response, string) {
	t.Helper()
	e.fake.SignIn(claims)
	res := e.start(t, c, next)
	eq(t, "the start of a sign-in", res.StatusCode, http.StatusSeeOther)
	req, err := http.NewRequest(http.MethodGet, e.callbackFrom(t, res.Header.Get("Location")), nil)
	must(t, err)
	return do(t, c, req)
}

func person(sub, email string, verified bool) map[string]any {
	return map[string]any{"sub": sub, "email": email, "email_verified": verified}
}

func TestALinkedUserSignsInThroughTheProviderAndLandsWhereTheyAsked(t *testing.T) {
	e := signInSite(t)
	e.linkBobAhead(t, "bob@id.example")
	c := e.anon(t)
	res, _ := e.signIn(t, c, "/jobs/smoke", person("sub-bob", "Bob@Id.Example", true))
	eq(t, "the callback", res.StatusCode, http.StatusSeeOther)
	eq(t, "where it leads", res.Header.Get("Location"), "/jobs/smoke")
	code, body := get(t, c, e.srv.URL+"/jobs/smoke")
	eq(t, "a page as bob", code, http.StatusOK)
	contains(t, body, "bob")
	for _, ck := range res.Cookies() {
		if ck.Name == "__Host-kipp_device" {
			t.Fatal("a sign-in through a provider set the password throttle's device cookie")
		}
	}

	again := e.anon(t)
	res, _ = e.signIn(t, again, "https://elsewhere.example/x", person("sub-bob", "bob@id.example", true))
	eq(t, "a second sign-in, by the identity", res.StatusCode, http.StatusSeeOther)
	eq(t, "an off-site next is not followed", res.Header.Get("Location"), "/")
	id, err := e.st.Identity(context.Background(), "some-id", "sub-bob")
	must(t, err)
	eq(t, "the identity's last-seen email", id.Email, "bob@id.example")

	u, err := e.st.UserByName(context.Background(), "bob")
	must(t, err)
	if u.LastLoginAt == nil {
		t.Fatal("the sign-in was not recorded as bob's last login")
	}
	rows, err := e.st.AuditBefore(context.Background(), 0, 100)
	must(t, err)
	var linked []string
	for _, a := range rows {
		if a.Action == "identity.link" {
			linked = append(linked, a.Actor+" "+a.Target+": "+a.Detail)
		}
	}
	eq(t, "the audit of the first sign-in", strings.Join(linked, "\n"), "kipp bob: some-id Bob@Id.Example")
}

func TestAPendingLinkIsUsedOnceAndOnlyByAVerifiedEmail(t *testing.T) {
	e := signInSite(t, func(p *store.OIDCProvider) { p.AllowClaims = []string{"groups=ci"} })
	e.linkBobAhead(t, "bob@id.example")
	unverified := person("sub-x", "bob@id.example", false)
	unverified["groups"] = []string{"ci"}
	_, body := e.signIn(t, e.anon(t), "", unverified)
	contains(t, body, "No kipp user is linked to this account. Ask an admin.")
	res, _ := e.signIn(t, e.anon(t), "", person("sub-bob", "bob@id.example", true))
	eq(t, "the verified email", res.StatusCode, http.StatusSeeOther)
	res, body = e.signIn(t, e.anon(t), "", person("sub-other", "bob@id.example", true))
	eq(t, "another account with the used email", res.StatusCode, http.StatusForbidden)
	contains(t, body, "No kipp user is linked to this account. Ask an admin.")
}

func TestAnAccountTheRulesRefuseOpensNoSession(t *testing.T) {
	e := signInSite(t)
	e.linkBobAhead(t, "bob@else.example")
	c := e.anon(t)
	res, body := e.signIn(t, c, "", person("sub-bob", "bob@else.example", true))
	eq(t, "a refused account", res.StatusCode, http.StatusForbidden)
	contains(t, body, "This Some ID account may not sign in here.")
	lacks(t, body, "else.example")
	code, _ := get(t, c, e.srv.URL+"/jobs")
	eq(t, "a page after the refusal", code, http.StatusSeeOther)
}

func TestTheProvidersRefusalIsSaidInKippsWords(t *testing.T) {
	e := signInSite(t)
	_, body := e.signIn(t, e.anon(t), "", nil)
	contains(t, body, "Some ID did not sign you in.")
	lacks(t, body, "access_denied")
}

func TestACallbackWithoutTheBrowsersSignInIsRefusedBeforeTheProviderIsAsked(t *testing.T) {
	e := signInSite(t)
	e.linkBobAhead(t, "bob@id.example")
	e.fake.SignIn(person("sub-bob", "bob@id.example", true))

	started := e.anon(t)
	res := e.start(t, started, "")
	callback := e.callbackFrom(t, res.Header.Get("Location"))

	code, body := get(t, e.anon(t), callback)
	eq(t, "a callback in a browser that never started it", code, http.StatusBadRequest)
	contains(t, body, "That sign-in was not started here")

	wrong := strings.Replace(callback, "state=", "state=x", 1)
	code, _ = get(t, started, wrong)
	eq(t, "a callback with another state", code, http.StatusBadRequest)
	eq(t, "calls to the token endpoint", e.fake.TokenCalls.Load(), int64(0))

	res = e.start(t, started, "")
	callback = e.callbackFrom(t, res.Header.Get("Location"))
	code, _ = get(t, started, callback)
	eq(t, "the callback of the browser's own sign-in", code, http.StatusSeeOther)
}

func TestAnIDTokenThatFailsItsChecksOpensNoSession(t *testing.T) {
	for what, claims := range map[string]map[string]any{
		"a wrong nonce":    {"nonce": "not-the-one"},
		"a wrong audience": {"aud": "someone-else"},
		"a wrong issuer":   {"iss": "https://id.example"},
		"an expired token": {"exp": time.Now().Add(-10 * time.Minute).Unix()},
	} {
		e := signInSite(t)
		e.linkBobAhead(t, "bob@id.example")
		claims["sub"], claims["email"], claims["email_verified"] = "sub-bob", "bob@id.example", true
		c := e.anon(t)
		res, body := e.signIn(t, c, "", claims)
		eq(t, what, res.StatusCode, http.StatusBadGateway)
		contains(t, body, "The answer of Some ID could not be checked.")
	}
	e := signInSite(t)
	e.linkBobAhead(t, "bob@id.example")
	e.fake.SignWithAStrangerKey()
	res, _ := e.signIn(t, e.anon(t), "", person("sub-bob", "bob@id.example", true))
	eq(t, "a bad signature", res.StatusCode, http.StatusBadGateway)
}

func TestARotatedSigningKeyIsPickedUp(t *testing.T) {
	e := signInSite(t)
	e.linkBobAhead(t, "bob@id.example")
	res, _ := e.signIn(t, e.anon(t), "", person("sub-bob", "bob@id.example", true))
	eq(t, "before the rotation", res.StatusCode, http.StatusSeeOther)
	e.fake.Rotate(jose.ES256)
	res, _ = e.signIn(t, e.anon(t), "", person("sub-bob", "bob@id.example", true))
	eq(t, "after the rotation", res.StatusCode, http.StatusSeeOther)
}

func TestTheSignInCookieIsSignedShortLivedAndForThisSiteOnly(t *testing.T) {
	e := signInSite(t)
	res := e.start(t, e.anon(t), "/queue")
	var state *http.Cookie
	for _, ck := range res.Cookies() {
		if ck.Name == "__Host-kipp_signin" {
			state = ck
		}
	}
	if state == nil {
		t.Fatal("no sign-in cookie")
	}
	if !state.Secure || !state.HttpOnly || state.SameSite != http.SameSiteLaxMode || state.Path != "/" || state.Domain != "" || state.MaxAge != 600 {
		t.Fatalf("cookie %+v", state)
	}
	authorize, err := url.Parse(res.Header.Get("Location"))
	must(t, err)
	q := authorize.Query()
	eq(t, "the redirect URI", q.Get("redirect_uri"), publicURL+"/login/oidc/some-id/callback")
	lacks(t, state.Value, q.Get("code_challenge"))
}

func TestTheLoginPageOffersEachProviderOnlyWithABaseURL(t *testing.T) {
	e := signInSite(t, func(p *store.OIDCProvider) { p.Label = "Some <ID>" })
	must(t, e.st.AddOIDCProvider(context.Background(), store.OIDCProvider{Name: "another", Label: "Another", Issuer: "https://id.example", ClientID: "c", Secret: []byte("s"), AllowDomains: []string{"id.example"}}))
	_, body := get(t, e.anon(t), e.srv.URL+"/login?next=/queue")
	contains(t, body, `<a class="action" href="/login/oidc/another?next=%2fqueue">Sign in with Another</a>`,
		`<a class="action" href="/login/oidc/some-id?next=%2fqueue">Sign in with Some &lt;ID&gt;</a>`)
	if strings.Index(body, "Another") > strings.Index(body, "Some &lt;ID&gt;") {
		t.Fatal("the providers are not in name order")
	}

	plain := site(t)
	must(t, plain.st.AddOIDCProvider(context.Background(), store.OIDCProvider{Name: "another", Label: "Another", Issuer: "https://id.example", ClientID: "c", Secret: []byte("s"), AllowDomains: []string{"id.example"}}))
	_, body = get(t, plain.anon(t), plain.srv.URL+"/login")
	lacks(t, body, "Sign in with")
	code, _ := get(t, plain.anon(t), plain.srv.URL+"/login/oidc/another")
	eq(t, "the start without a base URL", code, http.StatusNotFound)
	code, _ = get(t, e.anon(t), e.srv.URL+"/login/oidc/none")
	eq(t, "an unknown provider", code, http.StatusNotFound)
}

type logLines struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (l *logLines) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.Write(p)
}

func TestARefusedSignInIsLoggedWithTheProviderAndTheEmail(t *testing.T) {
	lines := &logLines{}
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(lines, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })
	e := signInSite(t)
	e.signIn(t, e.anon(t), "", person("sub-eve", "eve@id.example", true))
	lines.mu.Lock()
	defer lines.mu.Unlock()
	contains(t, lines.buf.String(), "level=WARN", "a sign-in was refused", "provider=some-id", "email=eve@id.example")
}

func TestAProviderThatCannotBeReachedIsSaidSoOnTheLoginPage(t *testing.T) {
	e := signInSite(t, func(p *store.OIDCProvider) { p.Issuer = "http://127.0.0.1:1" })
	code, body := get(t, e.anon(t), e.srv.URL+"/login/oidc/some-id")
	eq(t, "the start", code, http.StatusBadGateway)
	contains(t, body, "Some ID cannot be reached now.")
}

func auditOf(t *testing.T, st *store.Store, action string) []string {
	t.Helper()
	rows, err := st.AuditBefore(context.Background(), 0, 1000)
	must(t, err)
	var out []string
	for _, a := range rows {
		if a.Action == action {
			out = append([]string{a.Actor + " " + a.Target + ": " + a.Detail}, out...)
		}
	}
	return out
}

func TestASignInWithCreateUsersMakesAUserWithNoPasswordAdminOrGrants(t *testing.T) {
	e := signInSite(t, func(p *store.OIDCProvider) { p.CreateUsers = true })
	c := e.anon(t)
	res, _ := e.signIn(t, c, "/account", person("sub-carol", "Carol.Lee@id.example", true))
	eq(t, "the first sign-in", res.StatusCode, http.StatusSeeOther)
	u, err := e.st.UserByName(context.Background(), "carol.lee")
	must(t, err)
	perms, err := e.st.Permissions(context.Background(), u.ID)
	must(t, err)
	if u.Hash != "" || u.Admin || len(perms) != 0 {
		t.Fatalf("made %+v with grants %v", u, perms)
	}
	eq(t, "the audit", strings.Join(auditOf(t, e.st, "user.add"), "\n"), "kipp carol.lee: user, made by a sign-in through some-id")

	code, body := get(t, c, e.srv.URL+"/account")
	eq(t, "the account page", code, http.StatusOK)
	lacks(t, body, "Update the password")

	res, _ = e.signIn(t, e.anon(t), "", person("sub-other", "carol.lee@id.example", true))
	eq(t, "another account of the same name", res.StatusCode, http.StatusSeeOther)
	_, err = e.st.UserByName(context.Background(), "carol.lee-2")
	must(t, err)

	res = post(t, e.anon(t), e.srv.URL+"/login", url.Values{"name": {"carol.lee"}, "password": {""}})
	eq(t, "a password login to a user with none", res.StatusCode, http.StatusUnauthorized)
}

func TestTwoFirstSignInsOfOneAccountAtOnceMakeOneUser(t *testing.T) {
	e := signInSite(t, func(p *store.OIDCProvider) { p.CreateUsers = true })
	e.fake.SignIn(person("sub-dan", "dan@id.example", true))
	callbacks := make([]string, 2)
	clients := []*http.Client{e.anon(t), e.anon(t)}
	for i, c := range clients {
		callbacks[i] = e.callbackFrom(t, e.start(t, c, "").Header.Get("Location"))
	}
	var wg sync.WaitGroup
	codes := make([]int, 2)
	for i, c := range clients {
		wg.Go(func() {
			req, err := http.NewRequest(http.MethodGet, callbacks[i], nil)
			if err != nil {
				return
			}
			res, err := c.Do(req)
			if err == nil {
				codes[i] = res.StatusCode
				_ = res.Body.Close()
			}
		})
	}
	wg.Wait()
	eq(t, "the first", codes[0], http.StatusSeeOther)
	eq(t, "the second", codes[1], http.StatusSeeOther)
	users, err := e.st.Users(context.Background())
	must(t, err)
	made := 0
	for _, u := range users {
		if strings.HasPrefix(u.Name, "dan") {
			made++
		}
	}
	eq(t, "users made", made, 1)
}

func TestAnAdminEmailMakesAnAdminOnceAndLeavingTheListDemotesNobody(t *testing.T) {
	e := signInSite(t, func(p *store.OIDCProvider) { p.AdminEmails = []string{"BOB@id.example"} })
	e.linkBobAhead(t, "bob@id.example")
	res, _ := e.signIn(t, e.anon(t), "", person("sub-bob", "bob@id.example", true))
	eq(t, "the sign-in", res.StatusCode, http.StatusSeeOther)
	u, err := e.st.UserByName(context.Background(), "bob")
	must(t, err)
	if !u.Admin {
		t.Fatal("the admin email made no admin")
	}
	e.signIn(t, e.anon(t), "", person("sub-bob", "bob@id.example", true))
	eq(t, "the audit", strings.Join(auditOf(t, e.st, "user.admin"), "\n"), "kipp bob: on, by a sign-in through some-id")

	p, err := e.st.OIDCProvider(context.Background(), "some-id")
	must(t, err)
	p.AdminEmails = nil
	must(t, e.st.UpdateOIDCProvider(context.Background(), *p))
	e.signIn(t, e.anon(t), "", person("sub-bob", "bob@id.example", true))
	u, err = e.st.UserByName(context.Background(), "bob")
	must(t, err)
	if !u.Admin {
		t.Fatal("leaving the admin emails took admin away")
	}
}

func TestAnUnverifiedAdminEmailMakesNoAdmin(t *testing.T) {
	e := signInSite(t, func(p *store.OIDCProvider) {
		p.AdminEmails = []string{"bob@id.example"}
		p.AllowClaims = []string{"groups=ci"}
	})
	u, err := e.st.UserByName(context.Background(), "bob")
	must(t, err)
	must(t, e.st.AddPendingLink(context.Background(), "some-id", "bob@id.example", u.ID))
	_, err = e.st.UsePendingLink(context.Background(), "some-id", "bob@id.example", "sub-bob", nil, time.Now())
	must(t, err)
	claims := person("sub-bob", "bob@id.example", false)
	claims["groups"] = []string{"ci"}
	res, _ := e.signIn(t, e.anon(t), "", claims)
	eq(t, "the sign-in", res.StatusCode, http.StatusSeeOther)
	u, err = e.st.UserByName(context.Background(), "bob")
	must(t, err)
	if u.Admin {
		t.Fatal("an unverified admin email made an admin")
	}
}
