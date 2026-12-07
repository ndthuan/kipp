package web

import (
	"context"
	"errors"
	"html"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/ndthuan/kipp/internal/api"
	"github.com/ndthuan/kipp/internal/config"
	"github.com/ndthuan/kipp/internal/jobstore"
	"github.com/ndthuan/kipp/internal/store"
)

type jobsEnv struct {
	*env
	jobs *jobstore.Jobs
	dir  string
}

func jobsSite(t *testing.T, mode jobstore.Mode) *jobsEnv {
	t.Helper()
	return jobsSiteWith(t, mode, nil)
}

func jobsSiteWith(t *testing.T, mode jobstore.Mode, opts []Option) *jobsEnv {
	t.Helper()
	dir := t.TempDir()
	for name, body := range jobFiles {
		must(t, os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600))
	}
	je := &jobsEnv{dir: dir}
	je.env = siteWith(t, opts, func(d *api.Deps) {
		dispatcher := d.Dispatch
		je.jobs = jobstore.New(jobstore.Options{Mode: mode, Dir: dir, Store: d.Store, Log: slog.New(slog.DiscardHandler),
			Publish: func(_ context.Context, snap *config.Snapshot) { dispatcher.SetSnapshot(snap) }})
		_, err := je.jobs.Load(context.Background())
		must(t, err)
		d.Jobs = je.jobs
	})
	return je
}

func (je *jobsEnv) sudoAdmin(t *testing.T) *http.Client {
	t.Helper()
	c := je.login(t, "admin")
	je.sudo(t, c)
	return c
}

func (je *jobsEnv) definition(t *testing.T, name string) jobstore.Definition {
	t.Helper()
	d, err := je.jobs.Definition(name)
	must(t, err)
	return d
}

var versionFieldRe = regexp.MustCompile(`name="version" value="([^"]*)"`)

func versionOf(t *testing.T, page string) string {
	t.Helper()
	m := versionFieldRe.FindStringSubmatch(page)
	if m == nil {
		t.Fatalf("no version field in:\n%s", page)
	}
	return html.UnescapeString(m[1])
}

func textareaOf(t *testing.T, page string) string {
	t.Helper()
	_, rest, ok := strings.Cut(page, `<textarea class="entry entry-code"`)
	if !ok {
		t.Fatalf("no editor in:\n%s", page)
	}
	_, rest, _ = strings.Cut(rest, ">\n")
	text, _, _ := strings.Cut(rest, "</textarea>")
	return html.UnescapeString(text)
}

const smokeChanged = "name: smoke\ngroup: backend\nstages:\n  lint: {run: echo changed-lint}\n"

func TestOnlyAnAdminSeesTheJobControlsAndTheYAML(t *testing.T) {
	je := jobsSite(t, jobstore.Store)
	bob := je.login(t, "bob")
	code, page := get(t, bob, je.srv.URL+"/jobs/smoke")
	eq(t, "bob's job page", code, http.StatusOK)
	contains(t, page, `<span class="tag origin" title="Where this job comes from">file</span>`)
	lacks(t, page, "/jobs/smoke/edit", "/jobs/smoke/history", "echo lint")
	for _, path := range []string{"/jobs/smoke/edit", "/jobs/smoke/history", "/jobs/smoke/delete", "/admin/jobs/new", "/admin/jobs/deleted"} {
		code, page := get(t, bob, je.srv.URL+path)
		eq(t, "bob at "+path, code, http.StatusForbidden)
		lacks(t, page, "echo lint")
	}
	_, page = get(t, bob, je.srv.URL+"/jobs")
	lacks(t, page, "New job", "Deleted jobs", "/admin/jobs/deleted")
	res, _ := je.form(t, bob, "/jobs/smoke/edit", url.Values{"yaml": {smokeChanged}, "version": {"*"}})
	eq(t, "bob saves", res.StatusCode, http.StatusForbidden)

	admin := je.login(t, "admin")
	_, page = get(t, admin, je.srv.URL+"/jobs/smoke")
	contains(t, page, `href="/jobs/smoke/edit"`, `href="/jobs/smoke/history"`, `aria-current="page">Builds`)
	_, page = get(t, admin, je.srv.URL+"/jobs")
	contains(t, page, `href="/admin/jobs/new"`)
	code, page = get(t, admin, je.srv.URL+"/jobs/smoke/edit")
	eq(t, "the editor", code, http.StatusOK)
	eq(t, "the editor's text", textareaOf(t, page), jobFiles["smoke.yml"])
	eq(t, "the editor's version", versionOf(t, page), je.definition(t, "smoke").Hash)
}

func TestASaveNeedsThePasswordAndTheTextComesBackFromThePasswordStep(t *testing.T) {
	je := jobsSite(t, jobstore.Store)
	admin := je.login(t, "admin")
	_, page := get(t, admin, je.srv.URL+"/jobs/smoke/edit")
	version := versionOf(t, page)
	res, page := je.form(t, admin, "/jobs/smoke/edit", url.Values{"yaml": {smokeChanged}, "version": {version}})
	eq(t, "without sudo", res.StatusCode, http.StatusForbidden)
	contains(t, page, "You were about to change a job", "<strong>smoke</strong>")
	eq(t, "nothing changed", string(je.definition(t, "smoke").Text), jobFiles["smoke.yml"])

	fields := hiddenOf(page)
	fields.Set("password", "pw")
	res, page = postBody(t, admin, je.srv.URL+"/sudo", fields)
	eq(t, "the password step", res.StatusCode, http.StatusOK)
	contains(t, page, "Your password is confirmed")
	eq(t, "the text back", textareaOf(t, page), smokeChanged)
	eq(t, "the version back", versionOf(t, page), version)

	res, _ = je.form(t, admin, "/jobs/smoke/edit", url.Values{"yaml": {strings.ReplaceAll(smokeChanged, "\n", "\r\n")}, "version": {version}})
	eq(t, "saved", res.StatusCode, http.StatusSeeOther)
	eq(t, "back to", res.Header.Get("Location"), "/jobs/smoke?done=job-saved")
	d := je.definition(t, "smoke")
	eq(t, "the text, with a file's line ends", string(d.Text), smokeChanged)
	eq(t, "where it comes from", d.Origin, jobstore.StoreOverFile)
	vs, err := je.st.JobVersions(context.Background(), "smoke", 0, 1)
	must(t, err)
	eq(t, "how", vs[0].How, store.HowWeb)
	contains(t, je.audit(t), "admin job.update smoke")
	_, page = get(t, admin, je.srv.URL+"/jobs/smoke?done=job-saved")
	contains(t, page, "The job is saved.", `title="Where this job comes from">store over file</span>`)
}

func TestAStaleSaveKeepsTheTextAndShowsTheJobAsItIsNow(t *testing.T) {
	je := jobsSite(t, jobstore.Store)
	admin := je.sudoAdmin(t)
	_, page := get(t, admin, je.srv.URL+"/jobs/smoke/edit")
	opened := versionOf(t, page)
	meanwhile := strings.Replace(smokeChanged, "changed-lint", "meanwhile-lint", 1)
	_, err := je.jobs.Replace(context.Background(), "smoke", []byte(meanwhile), opened, jobstore.Who{Author: "bob", How: store.HowAPI})
	must(t, err)

	mine := strings.Replace(smokeChanged, "changed-lint", "my-lint", 1)
	res, page := je.form(t, admin, "/jobs/smoke/edit", url.Values{"yaml": {mine}, "version": {opened}})
	eq(t, "stale", res.StatusCode, http.StatusPreconditionFailed)
	contains(t, page, "The job changed since you opened it", "The job now", "Your text", "meanwhile-lint")
	eq(t, "my text kept", textareaOf(t, page), mine)
	now := je.definition(t, "smoke")
	eq(t, "the form carries the job as it is now", versionOf(t, page), now.Hash)
	eq(t, "nothing saved", string(now.Text), meanwhile)

	res, _ = je.form(t, admin, "/jobs/smoke/edit", url.Values{"yaml": {mine}, "version": {versionOf(t, page)}})
	eq(t, "saved once seen", res.StatusCode, http.StatusSeeOther)
}

func TestARefusedSaveListsEveryErrorByLineAndKeepsTheText(t *testing.T) {
	je := jobsSite(t, jobstore.Store)
	admin := je.sudoAdmin(t)
	version := je.definition(t, "smoke").Hash
	bad := "name: smoke\nstages:\n  lint: {run: echo lint}\nnot_a_key: 1\nalso_not: 2\n"
	res, page := je.form(t, admin, "/jobs/smoke/edit", url.Values{"yaml": {bad}, "version": {version}})
	eq(t, "refused", res.StatusCode, http.StatusUnprocessableEntity)
	contains(t, page, "The job was refused, and nothing changed", "<strong>Line 4:</strong>", "<strong>Line 5:</strong>", "not_a_key")
	eq(t, "the text kept", textareaOf(t, page), bad)

	broken := "name: smoke\nstages:\n  lint: {needs: [nowhere], run: echo lint}\n"
	res, page = je.form(t, admin, "/jobs/smoke/edit", url.Values{"yaml": {broken}, "version": {version}})
	eq(t, "refused by the set", res.StatusCode, http.StatusUnprocessableEntity)
	contains(t, page, "nowhere")
	eq(t, "nothing changed", string(je.definition(t, "smoke").Text), jobFiles["smoke.yml"])
}

func TestCreateTakesTheNameFromTheTextAndADeletedJobIsRestoredFromItsHistory(t *testing.T) {
	je := jobsSite(t, jobstore.Store)
	admin := je.sudoAdmin(t)
	code, page := get(t, admin, je.srv.URL+"/admin/jobs/new?mode=yaml")
	eq(t, "new job page", code, http.StatusOK)
	eq(t, "the template", textareaOf(t, page), newJobTemplate)

	res, page := je.form(t, admin, "/admin/jobs", url.Values{"yaml": {"stages:\n  s: {run: 'true'}\n"}})
	eq(t, "no name", res.StatusCode, http.StatusUnprocessableEntity)
	contains(t, page, "the job has no name")
	res, page = je.form(t, admin, "/admin/jobs", url.Values{"yaml": {jobFiles["slow.yml"]}})
	eq(t, "a name taken", res.StatusCode, http.StatusConflict)
	contains(t, page, "A job of that name exists already.")

	fresh := "name: fresh\n# kept as written\nstages:\n  s: {run: echo fresh}\n"
	res, _ = je.form(t, admin, "/admin/jobs", url.Values{"yaml": {fresh}})
	eq(t, "created", res.StatusCode, http.StatusSeeOther)
	eq(t, "to its page", res.Header.Get("Location"), "/jobs/fresh?done=job-created")
	_, page = get(t, admin, je.srv.URL+"/jobs/fresh?done=job-created")
	contains(t, page, "The job is created.", `title="Where this job comes from">store</span>`)

	code, page = get(t, admin, je.srv.URL+"/jobs/fresh/delete")
	eq(t, "the confirmation", code, http.StatusOK)
	contains(t, page, "Delete the job fresh?", "Delete fresh")
	res, _ = je.form(t, admin, "/jobs/fresh/delete", url.Values{"version": {"stale"}})
	eq(t, "a stale delete", res.StatusCode, http.StatusPreconditionFailed)
	res, _ = je.form(t, admin, "/jobs/fresh/delete", url.Values{"version": {versionOf(t, page)}})
	eq(t, "deleted", res.StatusCode, http.StatusSeeOther)
	eq(t, "to the deleted jobs", res.Header.Get("Location"), "/admin/jobs/deleted?done=job-deleted")
	if _, err := je.jobs.Definition("fresh"); !errors.Is(err, jobstore.ErrNoJob) {
		t.Fatalf("fresh still serves: %v", err)
	}

	_, page = get(t, admin, je.srv.URL+"/admin/jobs/deleted?done=job-deleted")
	contains(t, page, "The job is deleted.", `href="/jobs/fresh/history"`)
	_, page = get(t, admin, je.srv.URL+"/jobs/fresh/history")
	contains(t, page, "This job serves no more.", "deleted</span>", `action="/jobs/fresh/history/`)
	m := regexp.MustCompile(`action="/jobs/fresh/history/(\d+)/restore"`).FindStringSubmatch(page)
	res, _ = je.form(t, admin, "/jobs/fresh/history/"+m[1]+"/restore", url.Values{"version": {""}})
	eq(t, "restored", res.StatusCode, http.StatusSeeOther)
	eq(t, "to its page", res.Header.Get("Location"), "/jobs/fresh?done=job-restored")
	eq(t, "the text back", string(je.definition(t, "fresh").Text), fresh)
	contains(t, je.audit(t), "admin job.create fresh", "admin job.delete fresh", "admin job.revert fresh")
	_, page = get(t, admin, je.srv.URL+"/admin/jobs/deleted")
	contains(t, page, "No job is deleted.")
}

func TestHistoryShowsEachVersionWithItsDiffAndARestoreWhereOneChangesSomething(t *testing.T) {
	je := jobsSite(t, jobstore.Store)
	admin := je.sudoAdmin(t)
	res, _ := je.form(t, admin, "/jobs/smoke/edit", url.Values{"yaml": {smokeChanged}, "version": {je.definition(t, "smoke").Hash}})
	eq(t, "saved", res.StatusCode, http.StatusSeeOther)
	code, page := get(t, admin, je.srv.URL+"/jobs/smoke/history")
	eq(t, "history", code, http.StatusOK)
	contains(t, page, `aria-current="page">History`, "by admin through web", `<span class="dl dl-add">`, `<span class="dl dl-del">`, "changed-lint", "The first version")
	restores := regexp.MustCompile(`action="/jobs/smoke/history/(\d+)/restore"`).FindAllStringSubmatch(page, -1)
	eq(t, "a restore for the older version alone", len(restores), 1)
	eq(t, "it carries the version that serves", versionOf(t, page), je.definition(t, "smoke").Hash)
	res, _ = je.form(t, admin, "/jobs/smoke/history/"+restores[0][1]+"/restore", url.Values{"version": {je.definition(t, "smoke").Hash}})
	eq(t, "restored", res.StatusCode, http.StatusSeeOther)
	eq(t, "the file's text back", string(je.definition(t, "smoke").Text), jobFiles["smoke.yml"])

	code, _ = get(t, admin, je.srv.URL+"/jobs/nothing-here/history")
	eq(t, "a job with no versions", code, http.StatusNotFound)
	code, _ = get(t, admin, je.srv.URL+"/jobs/smoke/history?before=x")
	eq(t, "a bad before", code, http.StatusNotFound)
}

func TestHistoryPagesThroughManyVersions(t *testing.T) {
	je := jobsSite(t, jobstore.Store)
	for i := range historyPage + 2 {
		text := strings.Replace(smokeChanged, "changed-lint", "lint-"+strconv.Itoa(i), 1)
		_, err := je.jobs.Replace(context.Background(), "smoke", []byte(text), je.definition(t, "smoke").Hash, jobstore.Who{Author: "admin", How: store.HowAPI})
		must(t, err)
	}
	admin := je.login(t, "admin")
	_, page := get(t, admin, je.srv.URL+"/jobs/smoke/history")
	eq(t, "a page", strings.Count(page, `<li class="version">`), historyPage)
	m := regexp.MustCompile(`history\?before=(\d+)`).FindStringSubmatch(page)
	if m == nil {
		t.Fatal("no link to older versions")
	}
	_, page = get(t, admin, je.srv.URL+"/jobs/smoke/history?before="+m[1])
	contains(t, page, "Newest versions", "The first version")
	eq(t, "the rest", strings.Count(page, `<li class="version">`), 3)
}

func TestAConflictShowsTheFileBesideTheEditAndIsSettledEitherWay(t *testing.T) {
	je := jobsSite(t, jobstore.Store)
	admin := je.sudoAdmin(t)
	conflict := func(fileRun string) {
		t.Helper()
		text := strings.Replace(jobFiles["smoke.yml"], "echo lint", fileRun, 1)
		must(t, os.WriteFile(filepath.Join(je.dir, "smoke.yml"), []byte(text), 0o600))
		r, err := je.jobs.Load(context.Background())
		must(t, err)
		eq(t, "conflicts", r.Conflicts, 1)
	}
	res, _ := je.form(t, admin, "/jobs/smoke/edit", url.Values{"yaml": {smokeChanged}, "version": {je.definition(t, "smoke").Hash}})
	eq(t, "saved", res.StatusCode, http.StatusSeeOther)
	conflict("echo file-lint")

	_, page := get(t, admin, je.srv.URL+"/jobs/smoke")
	contains(t, page, "An edit of this job waits", "The job file changed under the edit", "The job file", "Your edit", "file-lint", "changed-lint", "Use the file", "Keep my edit")
	_, page = get(t, je.login(t, "bob"), je.srv.URL+"/jobs/smoke")
	lacks(t, page, "An edit of this job waits", "changed-lint")
	_, page = get(t, admin, je.srv.URL+"/admin/server")
	contains(t, page, "1 job edit waits in conflict", `href="/jobs/smoke#conflict"`, "<code>store</code>")

	res, _ = je.form(t, admin, "/jobs/smoke/resolve", url.Values{"keep": {"edit"}})
	eq(t, "kept the edit", res.StatusCode, http.StatusSeeOther)
	eq(t, "back to", res.Header.Get("Location"), "/jobs/smoke?done=kept-edit")
	eq(t, "the edit serves", string(je.definition(t, "smoke").Text), smokeChanged)

	conflict("echo other-lint")
	res, _ = je.form(t, admin, "/jobs/smoke/resolve", url.Values{"keep": {"file"}})
	eq(t, "kept the file", res.StatusCode, http.StatusSeeOther)
	d := je.definition(t, "smoke")
	contains(t, string(d.Text), "other-lint")
	eq(t, "from the file", d.Origin, jobstore.FromFile)
	contains(t, je.audit(t), "job.resolve smoke kept the edit", "job.resolve smoke kept the file")
	res, _ = je.form(t, admin, "/jobs/smoke/resolve", url.Values{"keep": {"file"}})
	eq(t, "nothing waits", res.StatusCode, http.StatusNotFound)
}

func TestEveryJobChangeNeedsThePasswordStep(t *testing.T) {
	je := jobsSite(t, jobstore.Store)
	admin := je.login(t, "admin")
	for path, what := range map[string]string{
		"/admin/jobs":                   "create a job",
		"/admin/jobs/form":              "create a job",
		"/jobs/smoke/delete":            "delete a job",
		"/jobs/smoke/history/1/restore": "restore a version of a job",
		"/jobs/smoke/resolve":           "settle a job&#39;s conflict",
		"/jobs/smoke/edit":              "change a job",
		"/jobs/smoke/form":              "change a job",
		"/jobs/smoke/disable":           "disable a job",
		"/jobs/smoke/enable":            "enable a job",
	} {
		res, page := je.form(t, admin, path, url.Values{"yaml": {smokeChanged}, "keep": {"file"}, "name": {"fresh"}})
		eq(t, path, res.StatusCode, http.StatusForbidden)
		contains(t, page, "You were about to "+what)
	}
	eq(t, "nothing changed", string(je.definition(t, "smoke").Text), jobFiles["smoke.yml"])
}

func TestOffModeHasNoControlsAndTheJobPageSaysEditsAreOff(t *testing.T) {
	je := jobsSite(t, jobstore.Off)
	admin := je.sudoAdmin(t)
	_, page := get(t, admin, je.srv.URL+"/jobs/smoke")
	contains(t, page, "Job edits are off on this server", `href="/jobs/smoke/history"`)
	lacks(t, page, `href="/jobs/smoke/edit"`)
	_, page = get(t, admin, je.srv.URL+"/jobs")
	lacks(t, page, "/admin/jobs/new")
	for _, path := range []string{"/jobs/smoke/edit", "/admin/jobs/new", "/jobs/smoke/delete"} {
		code, page := get(t, admin, je.srv.URL+path)
		eq(t, path, code, http.StatusConflict)
		contains(t, page, "Job edits are off")
	}
	res, _ := je.form(t, admin, "/admin/jobs", url.Values{"yaml": {"name: fresh\nstages:\n  s: {run: 'true'}\n"}})
	eq(t, "a create", res.StatusCode, http.StatusConflict)
	_, page = get(t, admin, je.srv.URL+"/admin/server")
	contains(t, page, "<dt>Job edits</dt><dd><code>off</code>")
}

func TestJobErrorsReadTheLineEachErrorIsAbout(t *testing.T) {
	errs := jobErrors(&config.Errors{Items: []error{
		errors.New("smoke.yml: yaml: unmarshal errors:\n  line 4: field not_a_key not found in type config.file"),
		errors.New("smoke.yml: stage lint needs nowhere, which is not a stage"),
	}})
	eq(t, "errors", len(errs), 2)
	eq(t, "line", errs[0].Line, 4)
	eq(t, "text", errs[0].Text, "field not_a_key not found in type config.file")
	eq(t, "no line", errs[1].Line, 0)
	eq(t, "a plain error", jobErrors(errors.New("yaml: line 2: did not find expected key"))[0], jobError{Line: 2, Text: "did not find expected key"})
}

func TestJobRefusalsAreAnsweredInWords(t *testing.T) {
	for err, want := range map[error]int{
		jobstore.ErrEditsOff:     http.StatusConflict,
		jobstore.ErrStale:        http.StatusPreconditionFailed,
		jobstore.ErrFilesChanged: http.StatusConflict,
		jobstore.ErrExists:       http.StatusConflict,
		jobstore.ErrDeletion:     http.StatusConflict,
		jobstore.ErrNoJob:        http.StatusNotFound,
		&jobstore.WriteError{Path: "x.yml", Err: errors.New("disk full")}: http.StatusInternalServerError,
		&config.Errors{Items: []error{errors.New("bad")}}:                 http.StatusUnprocessableEntity,
		errors.New("something else"):                                      0,
	} {
		code, msg := jobRefusal(err)
		eq(t, err.Error(), code, want)
		if want != 0 && msg == "" {
			t.Errorf("%v has no words", err)
		}
	}
}

func (je *jobsEnv) createJob(t *testing.T, c *http.Client, name string) {
	t.Helper()
	res, _ := je.form(t, c, "/admin/jobs", url.Values{"yaml": {"name: " + name + "\nstages:\n  s: {run: echo " + name + "}\n"}})
	eq(t, "create "+name, res.StatusCode, http.StatusSeeOther)
}

func (je *jobsEnv) deleteJob(t *testing.T, c *http.Client, name string) {
	t.Helper()
	_, page := get(t, c, je.srv.URL+"/jobs/"+name+"/delete")
	res, _ := je.form(t, c, "/jobs/"+name+"/delete", url.Values{"version": {versionOf(t, page)}})
	eq(t, "delete "+name, res.StatusCode, http.StatusSeeOther)
}

func TestDeletedJobsListsOnceEachWhatWasDeletedAndWhatLostItsFile(t *testing.T) {
	je := jobsSite(t, jobstore.Store)
	admin := je.sudoAdmin(t)
	je.createJob(t, admin, "unbuilt")
	je.deleteJob(t, admin, "unbuilt")
	je.createJob(t, admin, "both")
	je.wait(t, je.build(t, admin, "both", nil))
	je.deleteJob(t, admin, "both")
	je.wait(t, je.build(t, admin, "smoke", nil))
	je.drop("smoke")

	code, page := get(t, admin, je.srv.URL+"/admin/jobs/deleted")
	eq(t, "the list", code, http.StatusOK)
	contains(t, page, "<h1 class=\"crumbs\">", "Deleted jobs", `<th>Last build</th>`, `<th>Builds kept</th>`)
	_, body, _ := strings.Cut(page, "<tbody>")
	rows := strings.Split(body, "<tr>")[1:]
	eq(t, "rows", len(rows), 3)
	byJob := map[string]string{}
	for _, r := range rows {
		m := regexp.MustCompile(`class="lead" data-label="Job"><a class="link" href="/jobs/([a-z]+)`).FindStringSubmatch(r)
		byJob[m[1]] = r
	}
	contains(t, byJob["unbuilt"], `href="/jobs/unbuilt/history">unbuilt`, `href="/jobs/unbuilt/history">History`, "through")
	lacks(t, byJob["unbuilt"], `href="/jobs/unbuilt/1"`)
	contains(t, byJob["both"], `href="/jobs/both">both`, `href="/jobs/both/1">#1`, `href="/jobs/both/history">History`, "through", `data-label="Builds kept">1`)
	contains(t, byJob["smoke"], `href="/jobs/smoke">smoke`, `href="/jobs/smoke/1">#1`, `data-label="Builds kept">1`)
	lacks(t, byJob["smoke"], "through")

	_, page = get(t, admin, je.srv.URL+"/admin/jobs/deleted")
	if strings.Index(page, `>both</a>`) > strings.Index(page, `>unbuilt</a>`) {
		t.Fatal("the job deleted last is not listed first")
	}
}

func TestDeletedJobsOfAServerWithNoJobStoreListsTheJobsWithBuildsAndNoFile(t *testing.T) {
	e := site(t)
	admin := e.login(t, "admin")
	e.wait(t, e.build(t, admin, "smoke", nil))
	e.drop("smoke")
	code, page := get(t, admin, e.srv.URL+"/admin/jobs/deleted")
	eq(t, "the list", code, http.StatusOK)
	contains(t, page, `href="/jobs/smoke">smoke`, `href="/jobs/smoke/1">#1`)
	lacks(t, page, ">History<")
}

func TestJobsRemovedLeadsToTheDeletedJobsAndOnlyAnAdminMayOpenThem(t *testing.T) {
	e := site(t)
	for _, from := range []string{"/jobs?only=removed", "/jobs?only=removed&status=failing"} {
		res, _ := do(t, e.login(t, "admin"), mustGet(t, e.srv.URL+from))
		eq(t, from+" status", res.StatusCode, http.StatusMovedPermanently)
		eq(t, from+" leads to", res.Header.Get("Location"), "/admin/jobs/deleted")
	}
	code, _ := get(t, e.login(t, "admin"), e.srv.URL+"/admin/jobs/deleted")
	eq(t, "an admin", code, http.StatusOK)
	code, _ = get(t, e.login(t, "bob"), e.srv.URL+"/admin/jobs/deleted")
	eq(t, "a non-admin", code, http.StatusForbidden)
}

func TestATextThatIsNoJobIsNotReadForSomeoneWhoMayNotCreateJobs(t *testing.T) {
	je := jobsSite(t, jobstore.Store)
	res, page := je.form(t, je.login(t, "bob"), "/admin/jobs", url.Values{"yaml": {"name: [\n"}})
	eq(t, "bob creates", res.StatusCode, http.StatusForbidden)
	lacks(t, page, "<textarea")
}

func TestTheDisableButtonChangesOnlyTheDisabledLineAndEnableTakesItBack(t *testing.T) {
	je := jobsSite(t, jobstore.Store)
	admin := je.login(t, "admin")
	_, page := get(t, admin, je.srv.URL+"/jobs/smoke")
	contains(t, page, `action="/jobs/smoke/disable"`, ">Disable</button>")
	version := versionOf(t, page)

	res, page := je.form(t, admin, "/jobs/smoke/disable", url.Values{"version": {version}})
	eq(t, "without sudo", res.StatusCode, http.StatusForbidden)
	contains(t, page, "You were about to disable a job")
	je.sudo(t, admin)

	res, _ = je.form(t, admin, "/jobs/smoke/disable", url.Values{"version": {version}})
	eq(t, "disabled", res.StatusCode, http.StatusSeeOther)
	eq(t, "back to", res.Header.Get("Location"), "/jobs/smoke?done=job-disabled")
	want := strings.Replace(jobFiles["smoke.yml"], "group: backend\n", "group: backend\ndisabled: true\n", 1)
	eq(t, "the text", string(je.definition(t, "smoke").Text), want)
	contains(t, je.audit(t), "admin job.update smoke")
	_, page = get(t, admin, je.srv.URL+"/jobs/smoke?done=job-disabled")
	contains(t, page, "The job is disabled:", "This job is disabled:", `action="/jobs/smoke/enable"`, ">Enable</button>")

	res, _ = je.form(t, admin, "/jobs/smoke/enable", url.Values{"version": {version}})
	eq(t, "a stale enable", res.StatusCode, http.StatusPreconditionFailed)
	res, _ = je.form(t, admin, "/jobs/smoke/enable", url.Values{"version": {versionOf(t, page)}})
	eq(t, "enabled", res.StatusCode, http.StatusSeeOther)
	eq(t, "the text back", string(je.definition(t, "smoke").Text), jobFiles["smoke.yml"])
}

func TestOnlyAnAdminWithEditsOnSeesTheDisableButton(t *testing.T) {
	je := jobsSite(t, jobstore.Store)
	_, page := get(t, je.login(t, "bob"), je.srv.URL+"/jobs/smoke")
	lacks(t, page, "/jobs/smoke/disable")
	res, _ := je.form(t, je.login(t, "bob"), "/jobs/smoke/disable", url.Values{"version": {"*"}})
	eq(t, "bob disables", res.StatusCode, http.StatusForbidden)
	eq(t, "nothing changed", string(je.definition(t, "smoke").Text), jobFiles["smoke.yml"])

	off := jobsSite(t, jobstore.Off)
	_, page = get(t, off.sudoAdmin(t), off.srv.URL+"/jobs/smoke")
	lacks(t, page, "/jobs/smoke/disable")
}

var (
	templateRe = regexp.MustCompile(`(?s)<template.*?</template>`)
	fieldRe    = regexp.MustCompile(`(?s)<fieldset[^>]*>|</fieldset>|<input[^>]*>|<select[^>]*>.*?</select>|<textarea[^>]*>.*?</textarea>`)
	attrRe     = regexp.MustCompile(`([a-z]+)="([^"]*)"`)
	selectedRe = regexp.MustCompile(`<option value="([^"]*)" selected>`)
)

func formFieldsOf(t *testing.T, page string) url.Values {
	t.Helper()
	_, body, ok := strings.Cut(page, `/form">`)
	if !ok {
		t.Fatalf("no job form in:\n%s", page)
	}
	body, _, _ = strings.Cut(body, "</form>")
	out := url.Values{}
	off := false
	for _, tag := range fieldRe.FindAllString(templateRe.ReplaceAllString(body, ""), -1) {
		head, _, _ := strings.Cut(tag, ">")
		attrs := map[string]string{}
		for _, m := range attrRe.FindAllStringSubmatch(head, -1) {
			attrs[m[1]] = html.UnescapeString(m[2])
		}
		switch {
		case strings.HasPrefix(tag, "<fieldset"):
			off = strings.Contains(head, " disabled")
		case tag == "</fieldset>":
			off = false
		case off || attrs["name"] == "csrf":
		case strings.HasPrefix(tag, "<textarea"):
			_, text, _ := strings.Cut(tag, ">\n")
			out.Add(attrs["name"], html.UnescapeString(strings.TrimSuffix(text, "</textarea>")))
		case strings.HasPrefix(tag, "<select"):
			v := ""
			if m := selectedRe.FindStringSubmatch(tag); m != nil {
				v = html.UnescapeString(m[1])
			}
			out.Add(attrs["name"], v)
		case attrs["type"] == "checkbox":
			if strings.Contains(head, " checked") {
				out.Add(attrs["name"], attrs["value"])
			}
		default:
			out.Add(attrs["name"], attrs["value"])
		}
	}
	return out
}

func TestTheEditTabOpensInYAMLAndItsFormShowsTheFieldsAsTheTextWritesThem(t *testing.T) {
	je := jobsSite(t, jobstore.Store)
	admin := je.login(t, "admin")
	_, page := get(t, admin, je.srv.URL+"/jobs/smoke/edit")
	contains(t, page, `href="/jobs/smoke/edit?mode=form">Form</a>`, `href="/jobs/smoke/edit?mode=yaml" aria-current="page">YAML</a>`)
	eq(t, "the text box", textareaOf(t, page), jobFiles["smoke.yml"])

	code, page := get(t, admin, je.srv.URL+"/jobs/smoke/edit?mode=form")
	eq(t, "the form", code, http.StatusOK)
	contains(t, page, `aria-current="page">Form</a>`, `<option value="" selected>Not set (queue)</option>`)
	lacks(t, page, `id="yaml"`, "cannot be changed through the form")
	got := formFieldsOf(t, page)
	want := url.Values{"version": {je.definition(t, "smoke").Hash}, "description": {""}, "group": {"backend"}, "cron": {""}, "timeout": {"20m"}, "concurrency": {""},
		"block": {"params", "env", "secrets"}, "param.name": {"TIER", ""}, "param.type": {"choice", "string"}, "param.default": {"", ""},
		"param.options": {"quick, full", ""}, "param.description": {"", ""}, "env.name": {""}, "env.value": {""}, "secret": {""},
		"stage.was": {"lint", "unit", "smoke", ""}, "stage.name": {"lint", "unit", "smoke", ""}, "stage.run": {"echo lint", "echo unit", "echo smoke", ""},
		"stage.needs": {"", "", "lint, unit", ""}, "stage.runs_on": {"", "", "", ""}}
	want["block"] = append(want["block"], "stages")
	eq(t, "the fields", got.Encode(), want.Encode())
}

func TestAFormSaveNeedsThePasswordCarriesEveryFieldAndChangesOnlyTheirLines(t *testing.T) {
	je := jobsSite(t, jobstore.Store)
	admin := je.login(t, "admin")
	_, page := get(t, admin, je.srv.URL+"/jobs/smoke/edit?mode=form")
	fields := formFieldsOf(t, page)
	fields.Set("description", "Checks <everything>")
	fields.Set("group", "")
	fields.Set("disabled", "true")
	fields.Set("cron", "0 3 * * *")
	fields.Set("timeout", "1h")
	fields.Set("concurrency", "drop")
	res, page := je.form(t, admin, "/jobs/smoke/form", fields)
	eq(t, "without sudo", res.StatusCode, http.StatusForbidden)
	contains(t, page, "You were about to change a job", "<strong>smoke</strong>")
	eq(t, "nothing changed", string(je.definition(t, "smoke").Text), jobFiles["smoke.yml"])

	step := hiddenOf(page)
	step.Set("password", "pw")
	res, page = postBody(t, admin, je.srv.URL+"/sudo", step)
	eq(t, "the password step", res.StatusCode, http.StatusOK)
	contains(t, page, "Your password is confirmed", `action="/jobs/smoke/form"`)
	eq(t, "every field back", formFieldsOf(t, page).Encode(), fields.Encode())

	res, _ = je.form(t, admin, "/jobs/smoke/form", fields)
	eq(t, "saved", res.StatusCode, http.StatusSeeOther)
	eq(t, "back to", res.Header.Get("Location"), "/jobs/smoke?done=job-saved")
	want := "name: smoke\ndescription: Checks <everything>\ndisabled: true\ntimeout: 1h\nparams:\n  TIER: {type: choice, options: [quick, full]}\n" +
		"triggers:\n  cron: 0 3 * * *\nconcurrency: drop\nstages:\n  lint: {run: echo lint}\n  unit: {run: echo unit}\n  smoke: {needs: [lint, unit], run: echo smoke}\n"
	eq(t, "the text", string(je.definition(t, "smoke").Text), want)
	contains(t, je.audit(t), "admin job.update smoke")
	vs, err := je.st.JobVersions(context.Background(), "smoke", 0, 1)
	must(t, err)
	eq(t, "how", vs[0].How, store.HowWeb)

	_, page = get(t, admin, je.srv.URL+"/jobs/smoke/edit?mode=form")
	res, _ = je.form(t, admin, "/jobs/smoke/form", formFieldsOf(t, page))
	eq(t, "an unchanged form", res.StatusCode, http.StatusSeeOther)
	vs, err = je.st.JobVersions(context.Background(), "smoke", 0, 10)
	must(t, err)
	eq(t, "no new version", len(vs), 2)
}

func TestAStaleFormShowsTheJobBesideWhatTheFormMakesOfItAndSavesOverTheNewerJob(t *testing.T) {
	je := jobsSite(t, jobstore.Store)
	admin := je.sudoAdmin(t)
	_, page := get(t, admin, je.srv.URL+"/jobs/smoke/edit?mode=form")
	fields := formFieldsOf(t, page)
	meanwhile := strings.Replace(jobFiles["smoke.yml"], "timeout: 20m\n", "timeout: 20m\nlocks: [meanwhile-db]\n", 1)
	_, err := je.jobs.Replace(context.Background(), "smoke", []byte(meanwhile), fields.Get("version"), jobstore.Who{Author: "bob", How: store.HowAPI})
	must(t, err)

	fields.Set("timeout", "45m")
	res, page := je.form(t, admin, "/jobs/smoke/form", fields)
	eq(t, "stale", res.StatusCode, http.StatusPreconditionFailed)
	contains(t, page, "The job changed since you opened it", "The job now", "The job with your form", "meanwhile-db", "timeout: 45m")
	refilled := formFieldsOf(t, page)
	now := je.definition(t, "smoke")
	eq(t, "the version moved to the newest", refilled.Get("version"), now.Hash)
	eq(t, "the form refilled", refilled.Get("timeout"), "45m")
	eq(t, "nothing saved", string(now.Text), meanwhile)

	res, _ = je.form(t, admin, "/jobs/smoke/form", refilled)
	eq(t, "saved once seen", res.StatusCode, http.StatusSeeOther)
	eq(t, "over the newer job", string(je.definition(t, "smoke").Text), strings.Replace(meanwhile, "timeout: 20m", "timeout: 45m", 1))
}

func TestARefusedFormListsTheErrorAndComesBackFilled(t *testing.T) {
	je := jobsSite(t, jobstore.Store)
	admin := je.sudoAdmin(t)
	_, page := get(t, admin, je.srv.URL+"/jobs/smoke/edit?mode=form")
	fields := formFieldsOf(t, page)
	fields.Set("cron", "every day")
	fields.Set("group", "front")
	res, page := je.form(t, admin, "/jobs/smoke/form", fields)
	eq(t, "refused", res.StatusCode, http.StatusUnprocessableEntity)
	contains(t, page, "The job was refused, and nothing changed", "every day")
	lacks(t, page, "<strong>Line")
	eq(t, "the form refilled", formFieldsOf(t, page).Encode(), fields.Encode())
	eq(t, "nothing changed", string(je.definition(t, "smoke").Text), jobFiles["smoke.yml"])

	fields.Set("cron", "")
	fields.Set("description", "two\nlines")
	res, page = je.form(t, admin, "/jobs/smoke/form", fields)
	eq(t, "a description of two lines", res.StatusCode, http.StatusUnprocessableEntity)
	contains(t, page, "description: one line only")
}

func TestAJobFileTheFormCannotChangeLineByLineIsShownReadOnly(t *testing.T) {
	je := jobsSite(t, jobstore.Store)
	admin := je.sudoAdmin(t)
	_, err := je.jobs.Create(context.Background(), "flowy", []byte("{name: flowy, stages: {s: {run: 'true'}}}\n"), jobstore.Who{Author: "admin", How: store.HowAPI})
	must(t, err)
	code, page := get(t, admin, je.srv.URL+"/jobs/flowy/edit?mode=form")
	eq(t, "the form", code, http.StatusOK)
	contains(t, page, "This job file cannot be changed through the form: use", `<fieldset class="stack" disabled>`, `href="/jobs/flowy/edit?mode=yaml"`)
	res, page := je.form(t, admin, "/jobs/flowy/form", url.Values{"version": {je.definition(t, "flowy").Hash}, "timeout": {"5m"}})
	eq(t, "a save", res.StatusCode, http.StatusUnprocessableEntity)
	contains(t, page, "cannot be changed line by line")
}

func TestOnlyAnAdminWithEditsOnHasTheForm(t *testing.T) {
	je := jobsSite(t, jobstore.Store)
	bob := je.login(t, "bob")
	code, page := get(t, bob, je.srv.URL+"/jobs/smoke/edit?mode=form")
	eq(t, "bob opens the form", code, http.StatusForbidden)
	lacks(t, page, `name="group"`, "20m")
	res, _ := je.form(t, bob, "/jobs/smoke/form", url.Values{"version": {"*"}, "group": {"bob"}})
	eq(t, "bob saves", res.StatusCode, http.StatusForbidden)
	eq(t, "nothing changed", string(je.definition(t, "smoke").Text), jobFiles["smoke.yml"])

	off := jobsSite(t, jobstore.Off)
	admin := off.sudoAdmin(t)
	code, page = get(t, admin, off.srv.URL+"/jobs/smoke/edit?mode=form")
	eq(t, "the form with edits off", code, http.StatusConflict)
	lacks(t, page, `/form"`)
	res, _ = off.form(t, admin, "/jobs/smoke/form", url.Values{"version": {off.definition(t, "smoke").Hash}, "group": {"x"}})
	eq(t, "a save with edits off", res.StatusCode, http.StatusConflict)
}

func TestAFormSaveRewritesOnlyTheBlocksThatChanged(t *testing.T) {
	je := jobsSite(t, jobstore.Store)
	admin := je.sudoAdmin(t)
	_, page := get(t, admin, je.srv.URL+"/jobs/smoke/edit?mode=form")
	lacks(t, page, "Comments inside this block are lost", "cannot be changed through the form")
	fields := formFieldsOf(t, page)
	fields["env.name"] = []string{"MODE"}
	fields["env.value"] = []string{"fast"}
	fields["secret"] = []string{"DEPLOY_KEY", ""}
	res, _ := je.form(t, admin, "/jobs/smoke/form", fields)
	eq(t, "saved", res.StatusCode, http.StatusSeeOther)
	want := strings.Replace(jobFiles["smoke.yml"], "stages:\n", "env:\n  MODE: fast\nsecrets: [DEPLOY_KEY]\nstages:\n", 1)
	eq(t, "the text", string(je.definition(t, "smoke").Text), want)

	_, page = get(t, admin, je.srv.URL+"/jobs/smoke/edit?mode=form")
	fields = formFieldsOf(t, page)
	fields["param.type"][0], fields["param.options"][0] = "choice", ""
	res, page = je.form(t, admin, "/jobs/smoke/form", fields)
	eq(t, "a choice with no options", res.StatusCode, http.StatusUnprocessableEntity)
	contains(t, page, "choice needs options")
	eq(t, "the form refilled", formFieldsOf(t, page).Get("param.options"), "")

	fields["param.name"][0], fields["param.options"][0] = "", "quick"
	res, page = je.form(t, admin, "/jobs/smoke/form", fields)
	eq(t, "a param with no name", res.StatusCode, http.StatusUnprocessableEntity)
	contains(t, page, "a param with no name")
	eq(t, "nothing changed", string(je.definition(t, "smoke").Text), want)
}

func TestTheFormSaysWhichBlocksLoseTheirCommentsAndShowsOneItCannotWriteReadOnly(t *testing.T) {
	je := jobsSite(t, jobstore.Store)
	admin := je.sudoAdmin(t)
	text := "name: noted\nenv:\n  # the region\n  REGION: eu\nstages:\n  s:\n    run: |\n      echo # not a comment\n"
	_, err := je.jobs.Create(context.Background(), "noted", []byte(text), jobstore.Who{Author: "admin", How: store.HowAPI})
	must(t, err)
	_, page := get(t, admin, je.srv.URL+"/jobs/noted/edit?mode=form")
	eq(t, "one note", strings.Count(page, "Comments inside this block are lost when it changes."), 1)
	_, env, _ := strings.Cut(page, "<legend class=\"entry-label\">Env</legend>")
	env, _, _ = strings.Cut(env, "</fieldset>")
	contains(t, env, "Comments inside this block are lost")

	_, page = get(t, admin, je.srv.URL+"/jobs/ask/edit?mode=form")
	contains(t, page, "These params cannot be changed through the form", `name="param.name" value="REQUEST"`)
	fields := formFieldsOf(t, page)
	if fields.Has("param.name") {
		t.Fatalf("a read-only block is sent: %v", fields)
	}
	fields.Set("timeout", "5m")
	res, _ := je.form(t, admin, "/jobs/ask/form", fields)
	eq(t, "saved", res.StatusCode, http.StatusSeeOther)
	eq(t, "the params as they were", string(je.definition(t, "ask").Text), strings.Replace(jobFiles["ask.yml"], "stages:\n", "timeout: 5m\nstages:\n", 1))
}

func TestAStageRenamedThroughTheFormChangesOnlyTheStagesInHistory(t *testing.T) {
	je := jobsSite(t, jobstore.Store)
	admin := je.sudoAdmin(t)
	_, page := get(t, admin, je.srv.URL+"/jobs/smoke/edit?mode=form")
	fields := formFieldsOf(t, page)
	fields["stage.name"][0] = "check"
	res, _ := je.form(t, admin, "/jobs/smoke/form", fields)
	eq(t, "saved", res.StatusCode, http.StatusSeeOther)
	head, _, _ := strings.Cut(jobFiles["smoke.yml"], "stages:\n")
	want := head + "stages:\n  check:\n    run: echo lint\n  unit:\n    run: echo unit\n  smoke:\n    needs: [check, unit]\n    run: echo smoke\n"
	eq(t, "the text", string(je.definition(t, "smoke").Text), want)

	_, page = get(t, admin, je.srv.URL+"/jobs/smoke/history")
	_, newest, _ := strings.Cut(page, `<li class="version">`)
	newest, _, _ = strings.Cut(newest, `<li class="version">`)
	changed := regexp.MustCompile(`dl dl-(?:add|del)">(?:<span class="dl-[a-z]+">[^<]*</span>)*([^<]*)</span>`).FindAllStringSubmatch(newest, -1)
	if len(changed) == 0 {
		t.Fatalf("no change in:\n%s", newest)
	}
	for _, m := range changed {
		line := html.UnescapeString(m[1])
		if !strings.HasPrefix(line, "  ") {
			t.Errorf("a line outside the stages changed: %q", line)
		}
	}
}

func TestNewJobOpensInFormModeAndCreatesTheJobFromItsFields(t *testing.T) {
	je := jobsSite(t, jobstore.Store)
	admin := je.login(t, "admin")
	code, page := get(t, admin, je.srv.URL+"/admin/jobs/new")
	eq(t, "new job", code, http.StatusOK)
	contains(t, page, `action="/admin/jobs/form"`, `href="/admin/jobs/new?mode=yaml">YAML</a>`, ">Create the job</button>")
	lacks(t, page, `id="yaml"`, "Delete...", `name="version"`)
	fields := formFieldsOf(t, page)
	eq(t, "the name", fields.Get("name"), "my-job")
	eq(t, "the description", fields.Get("description"), "What this job does.")
	eq(t, "the stage", fields["stage.run"][0], "echo hello")

	fields.Set("name", "fresh")
	fields.Set("description", "Made from the form")
	fields.Set("cron", "0 3 * * *")
	fields["param.name"] = []string{"WHO"}
	fields["param.type"] = []string{"string"}
	fields["param.default"] = []string{"world"}
	fields["param.options"] = []string{""}
	fields["param.description"] = []string{""}
	fields["stage.was"] = []string{"build", ""}
	fields["stage.name"] = []string{"build", "test"}
	fields["stage.run"] = []string{"echo hello $WHO", "echo test"}
	fields["stage.needs"] = []string{"", "build"}
	fields["stage.runs_on"] = []string{"", ""}
	res, page := je.form(t, admin, "/admin/jobs/form", fields)
	eq(t, "without sudo", res.StatusCode, http.StatusForbidden)
	contains(t, page, "You were about to create a job")
	step := hiddenOf(page)
	step.Set("password", "pw")
	res, page = postBody(t, admin, je.srv.URL+"/sudo", step)
	eq(t, "the password step", res.StatusCode, http.StatusOK)
	contains(t, page, "Your password is confirmed", `action="/admin/jobs/form"`)
	back := formFieldsOf(t, page)
	eq(t, "the name back", back.Get("name"), "fresh")
	if !reflect.DeepEqual(postedForm(back), postedForm(fields)) {
		t.Fatalf("the fields back:\n%+v\nwant\n%+v", postedForm(back), postedForm(fields))
	}

	res, _ = je.form(t, admin, "/admin/jobs/form", back)
	eq(t, "created", res.StatusCode, http.StatusSeeOther)
	eq(t, "to its page", res.Header.Get("Location"), "/jobs/fresh?done=job-created")
	want := "name: fresh\ndescription: Made from the form\ntriggers:\n  cron: 0 3 * * *\nparams:\n  WHO:\n    default: world\n" +
		"stages:\n  build:\n    run: echo hello $WHO\n  test:\n    run: echo test\n    needs: [build]\n"
	eq(t, "the text", string(je.definition(t, "fresh").Text), want)
	contains(t, je.audit(t), "admin job.create fresh")
}

func TestANewJobFromTheFormIsRefusedWithTheFormFilled(t *testing.T) {
	je := jobsSite(t, jobstore.Store)
	admin := je.sudoAdmin(t)
	_, page := get(t, admin, je.srv.URL+"/admin/jobs/new")
	fields := formFieldsOf(t, page)

	fields.Set("name", "smoke")
	res, page := je.form(t, admin, "/admin/jobs/form", fields)
	eq(t, "a name taken", res.StatusCode, http.StatusConflict)
	contains(t, page, "A job of that name exists already.")
	eq(t, "the form refilled", formFieldsOf(t, page).Encode(), fields.Encode())

	fields.Set("name", "fresh")
	fields["stage.needs"][0] = "nowhere"
	res, page = je.form(t, admin, "/admin/jobs/form", fields)
	eq(t, "refused", res.StatusCode, http.StatusUnprocessableEntity)
	contains(t, page, "nowhere", "The job was refused")
	eq(t, "the form refilled", formFieldsOf(t, page).Get("stage.needs"), "nowhere")

	fields.Set("name", "")
	fields["stage.needs"][0] = ""
	res, page = je.form(t, admin, "/admin/jobs/form", fields)
	eq(t, "no name", res.StatusCode, http.StatusUnprocessableEntity)
	contains(t, page, "the job has no name")
	if _, err := je.jobs.Definition("fresh"); !errors.Is(err, jobstore.ErrNoJob) {
		t.Fatalf("fresh was created: %v", err)
	}

	res, _ = je.form(t, je.login(t, "bob"), "/admin/jobs/form", url.Values{"name": {"bobs"}})
	eq(t, "bob", res.StatusCode, http.StatusForbidden)
}

func TestARenameFromTheJobsSettingsMovesItsBuildsAndTheOldLinksLeadToTheNewName(t *testing.T) {
	je := jobsSite(t, jobstore.Store)
	admin := je.sudoAdmin(t)
	b := &store.Build{Job: "smoke", Status: store.Success, Trigger: "api"}
	must(t, je.st.CreateBuild(context.Background(), b))
	_, page := get(t, admin, je.srv.URL+"/jobs/smoke/edit")
	contains(t, page, `href="/jobs/smoke/rename"`)
	code, page := get(t, admin, je.srv.URL+"/jobs/smoke/rename")
	eq(t, "the rename page", code, http.StatusOK)
	contains(t, page, "Rename the job smoke", `name="to"`, "Rename smoke")
	res, _ := je.form(t, admin, "/jobs/smoke/rename", url.Values{"to": {"slow"}, "version": {versionOf(t, page)}})
	eq(t, "a name taken", res.StatusCode, http.StatusConflict)
	res, _ = je.form(t, admin, "/jobs/smoke/rename", url.Values{"to": {"checks"}, "version": {versionOf(t, page)}})
	eq(t, "renamed", res.StatusCode, http.StatusSeeOther)
	eq(t, "to its new page", res.Header.Get("Location"), "/jobs/checks?done=job-renamed")
	_, page = get(t, admin, je.srv.URL+"/jobs/checks?done=job-renamed")
	contains(t, page, "The job is renamed")
	code, _ = get(t, admin, je.srv.URL+"/jobs/checks/"+strconv.Itoa(b.Number))
	eq(t, "the build under the new name", code, http.StatusOK)
	for old, want := range map[string]string{
		"/jobs/smoke":                           "/jobs/checks",
		"/jobs/smoke/" + strconv.Itoa(b.Number): "/jobs/checks/" + strconv.Itoa(b.Number),
		"/jobs/smoke/history?before=3":          "/jobs/checks/history?before=3",
	} {
		req, err := http.NewRequest(http.MethodGet, je.srv.URL+old, nil)
		must(t, err)
		res, _ := do(t, admin, req)
		eq(t, old+" redirects", res.StatusCode, http.StatusFound)
		eq(t, old+" leads to", res.Header.Get("Location"), want)
	}
	contains(t, je.audit(t), "admin job.rename checks")
}
