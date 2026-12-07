package cli

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ndthuan/kipp/internal/oidc/oidctest"
	"github.com/ndthuan/kipp/internal/secretbox"
)

const clientSecret = "an obvious client secret"

func discoveryServer(t *testing.T, issuerOf func(self string) string) string {
	t.Helper()
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/.well-known/openid-configuration" {
			http.NotFound(w, r)
			return
		}
		iss := issuerOf(srv.URL)
		_ = json.NewEncoder(w).Encode(map[string]string{
			"issuer": iss, "authorization_endpoint": iss + "/authorize", "token_endpoint": iss + "/token", "jwks_uri": iss + "/jwks",
		})
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

func itself(self string) string { return self }

func TestAnOIDCProviderIsAddedChangedListedAndRemovedWithItsSecretNeverShown(t *testing.T) {
	data := newData(t)
	issuer := discoveryServer(t, itself)
	out := ok(t, clientSecret+"\nsecond line\n", "auth", "add", "some-id", "--issuer", issuer, "--client-id", "kipp-ci",
		"--label", "Some ID", "--allow-email", "Ann@Id.Example", "--allow-domain", "team.example", "--allow-claim", "hd=team.example",
		"--admin-email", "ann@id.example", "--create-users", "--data", data)
	eq(t, "add", out, "some-id: added\n")

	want := "some-id  Some ID\n" +
		"  issuer        " + issuer + "\n" +
		"  client id     kipp-ci\n" +
		"  allow email   Ann@Id.Example\n" +
		"  allow domain  team.example\n" +
		"  allow claim   hd=team.example\n" +
		"  admin email   ann@id.example\n" +
		"  create users  on\n"
	eq(t, "list", ok(t, "", "auth", "list", "--data", data), want)

	ok(t, "", "auth", "set", "some-id", "--allow-domain", "other.example", "--allow-domain", "more.example", "--allow-email", "", "--no-check", "--data", data)
	got := ok(t, "", "auth", "list", "--data", data)
	contains(t, got, "  allow domain  other.example, more.example\n", "  allow claim   hd=team.example\n", "  admin email   ann@id.example\n")
	lacks(t, got, "allow email", " team.example")

	ok(t, "", "auth", "set", "some-id", "--create-users=false", "--label", "", "--data", data)
	contains(t, ok(t, "", "auth", "list", "--data", data), "some-id  some-id\n", "  create users  off\n")

	st := openDB(t, data)
	p, err := st.OIDCProvider(t.Context(), "some-id")
	must(t, err)
	if bytes.Contains(p.Secret, []byte(clientSecret)) {
		t.Fatal("the database holds the client secret in the clear")
	}
	key, err := secretbox.LoadOrCreateKey(filepath.Join(data, "secret.key"))
	must(t, err)
	plain, err := secretbox.Open(key, "oidc:some-id", p.Secret)
	must(t, err)
	eq(t, "the sealed secret, first line of stdin", string(plain), clientSecret)
	if _, err := secretbox.Open(key, "some-id", p.Secret); err == nil {
		t.Fatal("the sealed client secret opens as a secret called by the provider's name")
	}

	eq(t, "secret", ok(t, "a new client secret\n", "auth", "secret", "some-id", "--data", data), "some-id: secret set\n")
	p, err = st.OIDCProvider(t.Context(), "some-id")
	must(t, err)
	plain, err = secretbox.Open(key, "oidc:some-id", p.Secret)
	must(t, err)
	eq(t, "the new secret", string(plain), "a new client secret")

	eq(t, "remove", ok(t, "", "auth", "remove", "some-id", "--data", data), "some-id: removed\n")
	eq(t, "list after remove", ok(t, "", "auth", "list", "--data", data), "")

	rows := strings.Join(audit(t, st), "\n")
	eq(t, "the audit", rows, strings.Join([]string{
		"cli auth.add some-id: issuer " + issuer + ", client id kipp-ci, label Some ID, allow email Ann@Id.Example, allow domain team.example, allow claim hd=team.example, admin email ann@id.example, create users on",
		"cli auth.set some-id: issuer " + issuer + ", client id kipp-ci, label Some ID, allow domain other.example more.example, allow claim hd=team.example, admin email ann@id.example, create users on",
		"cli auth.set some-id: issuer " + issuer + ", client id kipp-ci, label some-id, allow domain other.example more.example, allow claim hd=team.example, admin email ann@id.example, create users off",
		"cli auth.secret some-id: ",
		"cli auth.remove some-id: ",
	}, "\n"))
	lacks(t, rows, clientSecret, "new client secret")
}

func TestAProviderThatBreaksARuleIsRefusedNamingTheFlag(t *testing.T) {
	data := newData(t)
	issuer := discoveryServer(t, itself)
	elsewhere := discoveryServer(t, func(string) string { return "https://id.example" })
	good := []string{"--issuer", issuer, "--client-id", "kipp-ci", "--allow-domain", "id.example"}
	for what, c := range map[string]struct {
		stdin string
		args  []string
		says  string
	}{
		"no allow rule":            {clientSecret, []string{"add", "p", "--issuer", issuer, "--client-id", "c"}, "at least one --allow-email, --allow-domain or --allow-claim"},
		"a name no job could have": {clientSecret, append([]string{"add", "Bad_Name!"}, good...), `"Bad_Name!" is not a name`},
		"an issuer over http":      {clientSecret, []string{"add", "p", "--issuer", "http://192.0.2.1", "--client-id", "c", "--allow-domain", "id.example"}, "--issuer"},
		"no issuer":                {clientSecret, []string{"add", "p", "--client-id", "c", "--allow-domain", "id.example"}, "--issuer"},
		"no client id":             {clientSecret, []string{"add", "p", "--issuer", issuer, "--allow-domain", "id.example"}, "--client-id"},
		"a malformed email":        {clientSecret, append([]string{"add", "p", "--allow-email", "ann"}, good...), "--allow-email"},
		"a malformed domain":       {clientSecret, append([]string{"add", "p", "--allow-domain", "@id.example"}, good...), "--allow-domain"},
		"a malformed claim":        {clientSecret, append([]string{"add", "p", "--allow-claim", "hd"}, good...), "--allow-claim"},
		"a malformed admin email":  {clientSecret, append([]string{"add", "p", "--admin-email", "x@"}, good...), "--admin-email"},
		"a label of two lines":     {clientSecret, append([]string{"add", "p", "--label", "a\nb"}, good...), "--label"},
		"no client secret":         {"", append([]string{"add", "p"}, good...), "no client secret on stdin"},
		"no discovery document":    {clientSecret, []string{"add", "p", "--issuer", issuer + "/nothing", "--client-id", "c", "--allow-domain", "id.example"}, "--no-check"},
		"another issuer's document": {clientSecret, []string{"add", "p", "--issuer", elsewhere, "--client-id", "c", "--allow-domain", "id.example"},
			"names the issuer https://id.example"},
	} {
		code, out, errOut := kipp(c.stdin, append(append([]string{"auth"}, c.args...), "--data", data)...)
		eq(t, what, code, 2)
		contains(t, errOut, c.says)
		lacks(t, out+errOut, clientSecret)
	}
	eq(t, "nothing refused was stored", ok(t, "", "auth", "list", "--data", data), "")

	ok(t, clientSecret, append([]string{"auth", "add", "p", "--data", data}, good...)...)
	code, _, errOut := kipp(clientSecret, append([]string{"auth", "add", "p", "--data", data}, good...)...)
	eq(t, "a second add", code, 2)
	contains(t, errOut, "kipp auth set changes it")
	code, _, errOut = kipp("", "auth", "set", "p", "--allow-domain", "", "--data", data)
	eq(t, "a set that leaves no rule", code, 2)
	contains(t, errOut, "at least one --allow-email")
	code, _, errOut = kipp("", "auth", "set", "p", "--issuer", "http://192.0.2.1", "--data", data)
	eq(t, "a set to a bad issuer", code, 2)
	contains(t, errOut, "--issuer")
	code, _, errOut = kipp("", "auth", "set", "none", "--label", "x", "--data", data)
	eq(t, "changing no provider", code, 1)
	contains(t, errOut, "no provider called none")
	code, _, errOut = kipp("", "auth", "remove", "none", "--data", data)
	eq(t, "removing no provider", code, 1)
	contains(t, errOut, "no provider called none")
	eq(t, "the audit", strings.Join(audit(t, openDB(t, data)), "\n"),
		"cli auth.add p: issuer "+issuer+", client id kipp-ci, label p, allow domain id.example, create users off")
}

func TestNoCheckAddsAProviderWhoseIssuerCannotBeReached(t *testing.T) {
	data := newData(t)
	ok(t, clientSecret, "auth", "add", "p", "--issuer", "https://id.example", "--client-id", "c", "--allow-claim", "groups=ci", "--no-check", "--data", data)
	contains(t, ok(t, "", "auth", "list", "--data", data), "  issuer        https://id.example\n")
}

func TestAStoreWithAProviderAndNoSecretKeyIsRefusedANewKey(t *testing.T) {
	data := newData(t)
	ok(t, clientSecret, "auth", "add", "p", "--issuer", "https://id.example", "--client-id", "c", "--allow-domain", "id.example", "--no-check", "--data", data)
	must(t, os.Remove(filepath.Join(data, "secret.key")))
	for _, c := range []struct {
		stdin string
		args  []string
	}{
		{"a value long enough", []string{"secret", "set", "TOKEN"}},
		{"another client secret", []string{"auth", "secret", "p"}},
		{clientSecret, []string{"auth", "add", "q", "--issuer", "https://id.example", "--client-id", "c", "--allow-domain", "id.example", "--no-check"}},
	} {
		code, _, errOut := kipp(c.stdin, append(c.args, "--data", data)...)
		eq(t, strings.Join(c.args, " "), code, 2)
		contains(t, errOut, "secret.key is missing")
	}
	if _, err := os.Stat(filepath.Join(data, "secret.key")); err == nil {
		t.Fatal("a new key was made")
	}
}

func linkedData(t *testing.T) string {
	t.Helper()
	data := newData(t)
	ok(t, "", "user", "add", "root", "--admin", "--data", data)
	ok(t, "a password long enough\n", "user", "add", "ann", "--password-stdin", "--data", data)
	ok(t, "a password long enough\n", "user", "add", "bob", "--password-stdin", "--data", data)
	for _, p := range []string{"one", "two"} {
		ok(t, clientSecret, "auth", "add", p, "--issuer", "https://id.example", "--client-id", "c", "--allow-domain", "id.example", "--no-check", "--data", data)
	}
	return data
}

func TestAUserIsLinkedAheadToAProviderAndAnEmail(t *testing.T) {
	data := linkedData(t)
	eq(t, "link", ok(t, "", "user", "link", "ann", "--provider", "one", "--email", "Ann@Id.Example", "--data", data),
		"ann: linked to one for Ann@Id.Example; the first sign-in with that verified email becomes their identity\n")
	ok(t, "", "user", "link", "ann", "--provider", "two", "--email", "ann@id.example", "--data", data)
	eq(t, "the same link again", ok(t, "", "user", "link", "ann", "--provider", "one", "--email", "ann@id.example", "--data", data),
		"ann: already linked to one for Ann@Id.Example\n")

	for what, c := range map[string]struct {
		args []string
		says string
	}{
		"no such user":              {[]string{"user", "link", "eve", "--provider", "one", "--email", "eve@id.example"}, `no user called "eve"`},
		"no such provider":          {[]string{"user", "link", "bob", "--provider", "none", "--email", "bob@id.example"}, "no provider called none"},
		"a malformed email":         {[]string{"user", "link", "bob", "--provider", "one", "--email", "bob"}, "--email"},
		"no email":                  {[]string{"user", "link", "bob", "--provider", "one"}, "--email"},
		"no provider":               {[]string{"user", "link", "bob", "--email", "bob@id.example"}, "--provider"},
		"an email pending for ann":  {[]string{"user", "link", "bob", "--provider", "one", "--email", "ANN@id.example"}, "pending for ann"},
		"unlink with no --provider": {[]string{"user", "unlink", "bob"}, "--provider"},
	} {
		code, _, errOut := kipp("", append(c.args, "--data", data)...)
		eq(t, what, code, 2)
		contains(t, errOut, c.says)
	}

	st := openDB(t, data)
	_, err := st.UsePendingLink(t.Context(), "one", "ann@id.example", "sub-ann", map[string]any{"email": "ann@id.example"}, time.Date(2026, 3, 4, 5, 6, 7, 0, time.UTC))
	must(t, err)
	code, _, errOut := kipp("", "user", "link", "bob", "--provider", "one", "--email", "ann@id.example", "--data", data)
	eq(t, "the email of ann's identity", code, 2)
	contains(t, errOut, "that of an identity of ann")
	ok(t, "", "user", "link", "bob", "--provider", "one", "--email", "ann@id.example.org", "--data", data)

	list := ok(t, "", "user", "list", "--data", data)
	contains(t, list,
		"ann  user\nann  identity one: ann@id.example, last sign-in 2026-03-04 05:06 UTC\nann  pending two: ann@id.example\n",
		"bob  user\nbob  pending one: ann@id.example.org\n")
	eq(t, "the audit", strings.Join(audit(t, st)[5:], "\n"), strings.Join([]string{
		"cli user.link ann: one Ann@Id.Example",
		"cli user.link ann: two ann@id.example",
		"cli user.link bob: one ann@id.example.org",
	}, "\n"))
}

func TestUnlinkRemovesTheUsersIdentitiesAndPendingLinksAndEndsTheirSessions(t *testing.T) {
	data := linkedData(t)
	ok(t, "", "user", "link", "ann", "--provider", "one", "--email", "ann@id.example", "--data", data)
	ok(t, "", "user", "link", "ann", "--provider", "one", "--email", "ann.two@id.example", "--data", data)
	ok(t, "", "user", "link", "ann", "--provider", "two", "--email", "ann@id.example", "--data", data)
	st := openDB(t, data)
	_, err := st.UsePendingLink(t.Context(), "one", "ann@id.example", "sub-ann", map[string]any{"email": "ann@id.example"}, time.Now())
	must(t, err)
	session(t, st, "ann", "ann-session")
	session(t, st, "bob", "bob-session")

	eq(t, "unlink", ok(t, "", "user", "unlink", "ann", "--provider", "one", "--data", data),
		"ann: unlinked from one (1 identity, 1 pending link); their sessions ended\n")
	list := ok(t, "", "user", "list", "--data", data)
	contains(t, list, "ann  user\nann  pending two: ann@id.example\nbob  user\n")
	eq(t, "ann's sessions", sessions(t, st, "ann"), 0)
	eq(t, "bob's sessions", sessions(t, st, "bob"), 1)

	eq(t, "nothing to unlink", ok(t, "", "user", "unlink", "ann", "--provider", "one", "--data", data), "ann: nothing linked to one\n")
	code, _, errOut := kipp("", "user", "unlink", "ann", "--provider", "none", "--data", data)
	eq(t, "unlink from no provider", code, 2)
	contains(t, errOut, "no provider called none")
	got := audit(t, st)
	eq(t, "the last audit row", got[len(got)-1], "cli user.unlink ann: one: 1 identity, 1 pending link, sessions ended")
}

func TestServeOffersTheProvidersOnlyWithABaseURLAndSaysWhyOnce(t *testing.T) {
	fake := oidctest.New(t, "kipp-ci", clientSecret)
	s := &served{t: t, stderr: &syncBuffer{}}
	s.data, s.jobs, s.token = dataAndJobs(t, map[string]string{"hello.yml": helloJob})
	ok(t, clientSecret, "auth", "add", "some-id", "--label", "Some ID", "--issuer", fake.Issuer, "--client-id", "kipp-ci", "--allow-domain", "id.example", "--data", s.data)
	s.serve()
	_, body := s.get("/login", nil)
	lacks(t, body, "Sign in with")
	eq(t, "the stop", s.stop(), 0)
	eq(t, "lines that say why", strings.Count(s.stderr.String(), "serve has no --base-url to send people back to"), 1)

	with := &served{t: t, stderr: &syncBuffer{}, data: s.data, jobs: s.jobs, token: s.token, args: []string{"--base-url", "https://ci.example.com"}}
	with.serve()
	_, body = with.get("/login", nil)
	contains(t, body, "Sign in with Some ID")
	noFollow := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := noFollow.Get(with.url + "/login/oidc/some-id")
	must(t, err)
	_ = res.Body.Close()
	eq(t, "the start of a sign-in", res.StatusCode, http.StatusSeeOther)
	contains(t, res.Header.Get("Location"), fake.Issuer+"/authorize?", url.QueryEscape("https://ci.example.com/login/oidc/some-id/callback"))
	eq(t, "the stop", with.stop(), 0)
	lacks(t, with.stderr.String(), "no --base-url", clientSecret)
}

func signedIn(t *testing.T, data, provider, user, sub, email string) {
	t.Helper()
	st := openDB(t, data)
	ok(t, "", "user", "link", user, "--provider", provider, "--email", email, "--data", data)
	_, err := st.UsePendingLink(t.Context(), provider, email, sub, map[string]any{"sub": sub, "email": email, "email_verified": true}, time.Now())
	must(t, err)
	session(t, st, user, user+"-session-"+provider)
	ok(t, "", "token", "create", user, "--label", "t-"+provider, "--data", data)
}

func tokens(t *testing.T, data, user string) int {
	t.Helper()
	return strings.Count(ok(t, "", "token", "list", user, "--data", data), "\n")
}

func noPassword(t *testing.T, data, user string) {
	t.Helper()
	st := openDB(t, data)
	u, err := st.UserByName(t.Context(), user)
	must(t, err)
	must(t, st.ResetPassword(t.Context(), u.ID, ""))
}

func TestARuleChangeThatDropsAnAddressEndsAccessOnlyWithYes(t *testing.T) {
	data := linkedData(t)
	ok(t, "", "auth", "set", "one", "--allow-email", "ann@id.example", "--allow-email", "bob@id.example", "--allow-domain", "", "--data", data)
	noPassword(t, data, "ann")
	signedIn(t, data, "one", "ann", "sub-ann", "ann@id.example")
	signedIn(t, data, "one", "bob", "sub-bob", "bob@id.example")
	st := openDB(t, data)

	code, out, errOut := kipp("", "auth", "set", "one", "--allow-email", "carol@id.example", "--data", data)
	eq(t, "a change that takes access without --yes", code, 2)
	contains(t, out, "ann: loses sign-in through one; no password and no other sign-in is left, so their tokens and connected apps are revoked\n",
		"bob: loses sign-in through one; their sessions end\n")
	contains(t, errOut, "--yes")
	contains(t, ok(t, "", "auth", "list", "--data", data), "ann@id.example, bob@id.example")
	eq(t, "ann's sessions before --yes", sessions(t, st, "ann"), 1)

	ok(t, "", "auth", "set", "one", "--allow-email", "carol@id.example", "--yes", "--data", data)
	eq(t, "ann's sessions", sessions(t, st, "ann"), 0)
	eq(t, "bob's sessions", sessions(t, st, "bob"), 0)
	eq(t, "ann's tokens", tokens(t, data, "ann"), 0)
	eq(t, "bob's tokens", tokens(t, data, "bob"), 1)
	rows := audit(t, st)
	contains(t, strings.Join(rows, "\n"), "cli user.access.revoke ann: one: no password and no sign-in left; 1 token, 0 apps revoked")
	lacks(t, strings.Join(rows, "\n"), "user.access.revoke bob")

	ok(t, "", "auth", "set", "one", "--allow-email", "ann@id.example", "--data", data)
	_, err := st.UserByName(t.Context(), "ann")
	must(t, err)
}

func TestAUserWithAnotherSignInKeepsTheirTokens(t *testing.T) {
	data := linkedData(t)
	noPassword(t, data, "ann")
	signedIn(t, data, "one", "ann", "sub-ann", "ann@id.example")
	signedIn(t, data, "two", "ann", "sub-ann-2", "ann@id.example")
	ok(t, "", "auth", "remove", "one", "--yes", "--data", data)
	eq(t, "ann's tokens", tokens(t, data, "ann"), 2)
	eq(t, "ann's sessions", sessions(t, openDB(t, data), "ann"), 0)
}

func TestRemovingAProviderAndUnlinkingNameWhoLosesAccessAndNeedYes(t *testing.T) {
	data := linkedData(t)
	noPassword(t, data, "ann")
	noPassword(t, data, "bob")
	signedIn(t, data, "one", "ann", "sub-ann", "ann@id.example")
	signedIn(t, data, "two", "bob", "sub-bob", "bob@id.example")
	st := openDB(t, data)

	code, out, _ := kipp("", "auth", "remove", "one", "--data", data)
	eq(t, "remove without --yes", code, 2)
	contains(t, out, "ann: loses sign-in through one")
	contains(t, ok(t, "", "auth", "list", "--data", data), "one  one")
	ok(t, "", "auth", "remove", "one", "--yes", "--data", data)
	eq(t, "ann's tokens after the removal", tokens(t, data, "ann"), 0)

	code, out, _ = kipp("", "user", "unlink", "bob", "--provider", "two", "--data", data)
	eq(t, "unlink without --yes", code, 2)
	contains(t, out, "bob: loses sign-in through two")
	eq(t, "bob's sessions before --yes", sessions(t, st, "bob"), 1)
	ok(t, "", "user", "unlink", "bob", "--provider", "two", "--yes", "--data", data)
	eq(t, "bob's tokens after the unlink", tokens(t, data, "bob"), 0)
	eq(t, "bob's sessions", sessions(t, st, "bob"), 0)
	contains(t, strings.Join(audit(t, st), "\n"), "cli user.access.revoke bob: two: no password and no sign-in left; 1 token, 0 apps revoked")
}

func TestAChangeThatTakesNobodysAccessNeedsNoYes(t *testing.T) {
	data := linkedData(t)
	signedIn(t, data, "one", "ann", "sub-ann", "ann@id.example")
	ok(t, "", "auth", "set", "one", "--allow-domain", "id.example", "--allow-claim", "groups=ci", "--data", data)
	ok(t, "", "user", "link", "bob", "--provider", "one", "--email", "bob@id.example", "--data", data)
	ok(t, "", "user", "unlink", "bob", "--provider", "one", "--data", data)
	ok(t, "", "auth", "remove", "two", "--data", data)
}
