package web

import (
	"maps"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ndthuan/kipp/internal/api"
	"github.com/ndthuan/kipp/internal/config"
	"github.com/ndthuan/kipp/internal/store"
)

func (e *env) headerForm(t *testing.T, c *http.Client, path string, fields url.Values) (*http.Response, string) {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, e.srv.URL+path, strings.NewReader(fields.Encode()))
	must(t, err)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set(api.CSRFHeader, e.token(t, c))
	return do(t, c, req)
}

func TestAFormSentWithTheTokenInAHeaderIsReadLikeAnyOther(t *testing.T) {
	e := site(t)
	admin := e.login(t, "admin")
	e.sudo(t, admin)
	res, _ := e.headerForm(t, admin, "/admin/users/bob/grants", url.Values{"view": {"ask", "smoke"}, "build": {"smoke"}})
	eq(t, "saved", res.StatusCode, http.StatusSeeOther)
	if got, want := e.perms(t, "bob"), map[string]store.Perm{"ask": {View: true}, "smoke": {View: true, Build: true}}; !maps.Equal(got, want) {
		t.Fatalf("grants: got %v, want %v", got, want)
	}
}

func TestTheSecretsFormTakesTheLargestValueWithTheTokenInAHeader(t *testing.T) {
	e := site(t)
	admin := e.login(t, "admin")
	e.sudo(t, admin)
	value := strings.Repeat("+", config.MaxSecret)
	if len(url.Values{"value": {value}}.Encode()) <= maxForm {
		t.Fatal("the value fits the ordinary limit and shows nothing")
	}
	res, _ := e.headerForm(t, admin, "/admin/secrets", url.Values{"name": {"BIG_KEY"}, "value": {value}})
	eq(t, "a value of MaxSecret bytes", res.StatusCode, http.StatusSeeOther)
	if _, err := e.st.Secret(t.Context(), "BIG_KEY"); err != nil {
		t.Fatal("BIG_KEY is not set")
	}
}

func TestAFormOverItsLimitIsToldItIsTooLargeNotOutOfDate(t *testing.T) {
	e := site(t)
	admin := e.login(t, "admin")
	e.sudo(t, admin)
	pad := url.Values{"name": {"carol"}, "pad": {strings.Repeat("x", maxForm)}}
	for what, send := range map[string]func() (*http.Response, string){
		"the token in the form": func() (*http.Response, string) { return e.form(t, admin, "/admin/users", pad) },
		"the token in a header": func() (*http.Response, string) { return e.headerForm(t, admin, "/admin/users", pad) },
		"a job file too large":  func() (*http.Response, string) { return e.form(t, admin, "/jobs/smoke/edit", pad) },
		"a secret file too large": func() (*http.Response, string) {
			return e.uploadSecret(t, admin, url.Values{"name": {"F"}, "kind": {"file"}}, make([]byte, maxSecretForm))
		},
	} {
		res, page := send()
		eq(t, what, res.StatusCode, http.StatusRequestEntityTooLarge)
		eq(t, what+" type", res.Header.Get("Content-Type"), "text/html; charset=utf-8")
		contains(t, page, "<h1>Request Entity Too Large</h1>", `role="alert"`, "This form is too large")
		lacks(t, page, "out of date")
	}
	if _, err := e.st.UserByName(t.Context(), "carol"); err == nil {
		t.Fatal("carol was added from a form over the limit")
	}

	res, page := postBody(t, admin, e.srv.URL+"/admin/users", url.Values{"name": {"carol"}, config.CSRFField: {"from-another-login"}})
	eq(t, "a stale token", res.StatusCode, http.StatusForbidden)
	contains(t, page, "This form is out of date")
}

func TestAnAppsKeyIsNotAskedOfGitHubUntilItCanBeKeptAndThePageCanBeLoadedAgain(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root writes into a directory without write permission")
	}
	for what, locked := range map[string]func(dir string) string{
		"a data directory that takes no directory": func(dir string) string { return dir },
		"a key directory that takes no file": func(dir string) string {
			must(t, os.Mkdir(filepath.Join(dir, "apps"), 0o700))
			return filepath.Join(dir, "apps")
		},
	} {
		gh, calls := githubApps(t, http.StatusCreated)
		e := site(t)
		dir := e.appsOn(t, gh, "https://kipp.example")
		admin := e.login(t, "admin")
		e.sudo(t, admin)
		_, _, state := e.startApp(t, admin, "ci", "")
		at := locked(dir)
		must(t, os.Chmod(at, 0o500))
		t.Cleanup(func() { _ = os.Chmod(at, 0o700) })
		res, page := getRes(t, admin, e.srv.URL+"/admin/apps/created?code=CODE&state="+state)
		eq(t, what, res.StatusCode, http.StatusConflict)
		contains(t, page, `role="alert"`, "did not ask GitHub", "load this page again")
		eq(t, what+": conversions asked of GitHub", calls.Load(), 0)
		if _, err := e.st.Secret(t.Context(), "GITHUB_APP_WEBHOOK_CI"); err == nil {
			t.Fatal("a secret was stored for nothing")
		}

		must(t, os.Chmod(at, 0o700))
		res, _ = getRes(t, admin, e.srv.URL+"/admin/apps/created?code=CODE&state="+state)
		eq(t, what+": the same page once it can be kept", res.StatusCode, http.StatusSeeOther)
		eq(t, what+": conversions asked of GitHub then", calls.Load(), 1)
		if _, err := os.Stat(filepath.Join(dir, "apps", "ci.pem")); err != nil {
			t.Fatal("the key was not kept")
		}
	}
}

func TestAPageGitHubDidNotLeadToMakesNoKeyDirectory(t *testing.T) {
	gh, calls := githubApps(t, http.StatusCreated)
	e := site(t)
	dir := e.appsOn(t, gh, "https://kipp.example")
	admin := e.login(t, "admin")
	e.sudo(t, admin)
	res, _ := getRes(t, admin, e.srv.URL+"/admin/apps/created?code=CODE&state=not-one-given")
	eq(t, "refused", res.StatusCode, http.StatusBadRequest)
	eq(t, "conversions asked of GitHub", calls.Load(), 0)
	if _, err := os.Stat(filepath.Join(dir, "apps")); err == nil {
		t.Fatal("a directory was made for nothing")
	}
}

func TestAnAppsKeyDirectoryIsCheckedWithoutLeavingAFileInIt(t *testing.T) {
	gh, calls := githubApps(t, http.StatusCreated)
	e := site(t)
	dir := e.appsOn(t, gh, "https://kipp.example")
	admin := e.login(t, "admin")
	e.sudo(t, admin)
	_, _, state := e.startApp(t, admin, "ci", "")
	res, _ := getRes(t, admin, e.srv.URL+"/admin/apps/created?code=CODE&state="+state)
	eq(t, "made", res.StatusCode, http.StatusSeeOther)
	eq(t, "conversions asked of GitHub", calls.Load(), 1)
	files, err := filepath.Glob(filepath.Join(dir, "apps", "*"))
	must(t, err)
	eq(t, "files kept", strings.Join(files, " "), filepath.Join(dir, "apps", "ci.json")+" "+filepath.Join(dir, "apps", "ci.pem"))
}
