package web

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/ndthuan/kipp/internal/api"
	"github.com/ndthuan/kipp/internal/auth"
	"github.com/ndthuan/kipp/internal/dispatch"
	"github.com/ndthuan/kipp/internal/store"
)

func TestTheRunnersPageIsForAnAdminOnly(t *testing.T) {
	e := site(t)
	bob := e.login(t, "bob")
	code, _ := get(t, bob, e.srv.URL+"/admin/runners")
	eq(t, "a user", code, http.StatusForbidden)
	res, _ := e.form(t, bob, "/admin/runners/engines", url.Values{"name": {"mac"}, "url": {"unix:///d.sock"}, "labels": {"linux"}, "max": {"1"}})
	eq(t, "a user adding an engine", res.StatusCode, http.StatusForbidden)
	_, page := get(t, e.login(t, "admin"), e.srv.URL+"/jobs/smoke")
	contains(t, page, `<a href="/admin/runners">Runners</a>`)
	if strings.Index(page, `href="/admin/secrets"`) > strings.Index(page, `href="/admin/runners"`) || strings.Index(page, `href="/admin/runners"`) > strings.Index(page, `href="/admin/server"`) {
		t.Fatal("Runners is not between Secrets and Server")
	}
}

func TestTheRunnersPageAddsAnEngineAndAnRunnerWhoseTokenIsShownOnce(t *testing.T) {
	e := site(t)
	admin := e.login(t, "admin")
	code, page := get(t, admin, e.srv.URL+"/admin/runners")
	eq(t, "runners", code, http.StatusOK)
	selfContained(t, page)
	contains(t, page, "No engine is registered.", "No standing runner is registered.", `action="/admin/runners/engines"`, `action="/admin/runners/runners"`)

	engine := url.Values{"name": {"mac"}, "url": {"ssh://me@192.0.2.1?socket=/s.sock"}, "labels": {"linux,arm64"}, "max": {"2"}}
	res, _ := e.form(t, admin, "/admin/runners/engines", engine)
	eq(t, "without sudo", res.StatusCode, http.StatusForbidden)
	e.sudo(t, admin)
	res, _ = e.form(t, admin, "/admin/runners/engines", engine)
	eq(t, "add an engine", res.StatusCode, http.StatusSeeOther)
	got, err := e.st.Engine(context.Background(), "mac")
	must(t, err)
	if got.URL != "ssh://me@192.0.2.1?socket=/s.sock" || got.Max != 2 || len(got.Labels) != 2 || !got.Enabled {
		t.Fatalf("%+v", got)
	}
	res, page = e.form(t, admin, "/admin/runners/engines", url.Values{"name": {"tcp"}, "url": {"tcp://host:2376"}, "labels": {"linux"}, "max": {"1"}})
	eq(t, "an engine kipp would not dial", res.StatusCode, http.StatusBadRequest)
	contains(t, page, "a tcp engine needs --tls-ca, --tls-cert and --tls-key", `value="tcp://host:2376"`, `role="alert"`)

	res, page = e.form(t, admin, "/admin/runners/runners", url.Values{"name": {"box"}, "labels": {"linux"}, "executors": {"2"}})
	eq(t, "add a runner", res.StatusCode, http.StatusOK)
	contains(t, page, "Token for the runner box", "KIPP_RUNNER_TOKEN")
	token := onceValue(t, page)
	a, err := e.st.RunnerByTokenHash(context.Background(), auth.HashToken(token))
	must(t, err)
	eq(t, "the runner", a.Name, "box")
	_, page = get(t, admin, e.srv.URL+"/admin/runners")
	contains(t, page, "<code>linux, arm64</code>", "box", "never seen", "0 of 2", "not asked yet")
	lacks(t, page, token)
	lacks(t, e.audit(t), token)
	contains(t, e.audit(t), "admin engine.add mac", "admin runner.add box")
}

// Disabling, enabling and removing an engine or a runner shows no
// credential, so an admin does it without the password step; a new token
// for a runner shows one, so it still asks.
func TestAnEngineAndAnRunnerAreDisabledAndRemovedWithoutSudoAfterAPageThatAsks(t *testing.T) {
	e := site(t)
	admin := e.login(t, "admin")
	ctx := context.Background()
	must(t, e.st.PutEngine(ctx, store.Engine{Name: "mac", Kind: "docker", URL: "unix:///d.sock", Labels: []string{"linux"}, Max: 1, Enabled: true}))
	must(t, e.st.PutRunner(ctx, store.Runner{Name: "box", Labels: []string{"linux"}, Executors: 1, Enabled: true, TokenHash: "old"}))
	for _, path := range []string{"/admin/runners/engines/mac/disable", "/admin/runners/runners/box/disable", "/admin/runners/engines/mac/enable", "/admin/runners/runners/box/enable"} {
		res, page := e.form(t, admin, path, nil)
		eq(t, path, res.StatusCode, http.StatusSeeOther)
		lacks(t, page, "Confirm your password")
	}
	en, err := e.st.Engine(ctx, "mac")
	must(t, err)
	ag, err := e.st.Runner(ctx, "box")
	must(t, err)
	if !en.Enabled || !ag.Enabled {
		t.Fatal("not enabled again")
	}
	for _, path := range []string{"/admin/runners/engines/mac/disable", "/admin/runners/runners/box/disable"} {
		res, _ := e.form(t, admin, path, nil)
		eq(t, path, res.StatusCode, http.StatusSeeOther)
	}
	en, err = e.st.Engine(ctx, "mac")
	must(t, err)
	ag, err = e.st.Runner(ctx, "box")
	must(t, err)
	if en.Enabled || ag.Enabled {
		t.Fatal("not disabled")
	}
	_, page := get(t, admin, e.srv.URL+"/admin/runners")
	contains(t, page, `<span class="tag">disabled</span>`, `action="/admin/runners/engines/mac/enable"`, `action="/admin/runners/runners/box/enable"`)

	code, page := get(t, admin, e.srv.URL+"/admin/runners/runners/box/token")
	eq(t, "confirm a new token", code, http.StatusOK)
	contains(t, page, "A new token for the runner box?")
	res, page := e.form(t, admin, "/admin/runners/runners/box/token", nil)
	eq(t, "a new token without sudo", res.StatusCode, http.StatusForbidden)
	contains(t, page, "Confirm your password")
	e.sudo(t, admin)
	res, page = e.form(t, admin, "/admin/runners/runners/box/token", nil)
	eq(t, "a new token", res.StatusCode, http.StatusOK)
	if _, err := e.st.RunnerByTokenHash(ctx, auth.HashToken(onceValue(t, page))); err != nil {
		t.Fatal(err)
	}

	another := e.login(t, "admin")
	for _, which := range []string{"engines/mac", "runners/box"} {
		code, page := get(t, another, e.srv.URL+"/admin/runners/"+which+"/delete")
		eq(t, "confirm "+which, code, http.StatusOK)
		contains(t, page, "Remove the")
		res, page := e.form(t, another, "/admin/runners/"+which+"/delete", nil)
		eq(t, "remove "+which+" without sudo", res.StatusCode, http.StatusSeeOther)
		lacks(t, page, "Confirm your password")
	}
	if _, err := e.st.Engine(ctx, "mac"); err == nil {
		t.Fatal("the engine is still there")
	}
	if _, err := e.st.Runner(ctx, "box"); err == nil {
		t.Fatal("the runner is still there")
	}
	code, _ = get(t, admin, e.srv.URL+"/admin/runners/runners/none/delete")
	eq(t, "no such runner", code, http.StatusNotFound)
}

func TestTheBuildPageSaysWhereEachStageRan(t *testing.T) {
	e := site(t)
	ctx := context.Background()
	b := &store.Build{Job: "smoke", Status: store.Success, Trigger: "api"}
	must(t, e.st.CreateBuild(ctx, b))
	must(t, e.st.PutStages(ctx, b.ID, []string{"a", "b"}, nil))
	must(t, e.st.SetStageRanOn(ctx, b.ID, "a", "mac/1"))
	must(t, e.st.SetStageRanOn(ctx, b.ID, "b", "local"))
	_, page := get(t, e.login(t, "admin"), e.srv.URL+"/jobs/smoke/"+strconv.Itoa(b.Number))
	contains(t, page, "<th>On</th>", "<code>mac/1</code>", `<span class="sub">the server</span>`)
}

func TestTheBuildPageHasNoColumnOfPlacesForOneWhoIsNotAnAdmin(t *testing.T) {
	e := site(t)
	ctx := context.Background()
	b := &store.Build{Job: "smoke", Status: store.Success, Trigger: "api"}
	must(t, e.st.CreateBuild(ctx, b))
	must(t, e.st.PutStages(ctx, b.ID, []string{"a", "b"}, nil))
	must(t, e.st.SetStageRanOn(ctx, b.ID, "a", "mac/1"))
	code, page := get(t, e.login(t, "alice"), e.srv.URL+"/jobs/smoke/"+strconv.Itoa(b.Number))
	eq(t, "the build page", code, http.StatusOK)
	contains(t, page, "<th>Took</th>")
	lacks(t, page, "<th>On</th>", "mac/1", `data-label="On"`)
}

func TestTheQueueSaysWhatAStageWaitsForToBePlaced(t *testing.T) {
	e := site(t)
	rec := httptest.NewRecorder()
	q := &api.QueueView{Running: []api.RunningView{{
		Build:   &store.Build{ID: 1, Job: "smoke", Number: 3, Status: store.Running},
		Stages:  []string{"s"},
		Waiting: map[string]string{"s": "waiting for a runner with labels [linux]"},
	}}}
	e.site.render(rec, httptest.NewRequest(http.MethodGet, "/queue", nil), "queue", http.StatusOK, page{Title: "Queue", Data: queueData{Queue: q, Full: true}, Queue: q})
	eq(t, "status", rec.Code, http.StatusOK)
	contains(t, rec.Body.String(), `<span class="sub">s: waiting for runner (label linux)</span>`)
}

func TestTheBuildPageSaysHowManyTriesAStageTookOnlyWhenItWasMoreThanOne(t *testing.T) {
	e := site(t)
	ctx := context.Background()
	b := &store.Build{Job: "smoke", Status: store.Success, Trigger: "api"}
	must(t, e.st.CreateBuild(ctx, b))
	must(t, e.st.PutStages(ctx, b.ID, []string{"a", "b"}, nil))
	must(t, e.st.SetStage(ctx, b.ID, "a", store.StageSuccess, nil, time.Now()))
	must(t, e.st.SetStage(ctx, b.ID, "b", store.StageSuccess, nil, time.Now()))
	must(t, e.st.SetStageTries(ctx, b.ID, "a", 2))
	_, page := get(t, e.login(t, "admin"), e.srv.URL+"/jobs/smoke/"+strconv.Itoa(b.Number))
	contains(t, page, `>success</span><span class="sub">, 2 tries</span>`)
	if strings.Count(page, " tries</span>") != 1 {
		t.Fatalf("a stage that ran once says its tries:\n%s", page)
	}
}

func renderQueue(t *testing.T, e *env, q *api.QueueView) string {
	t.Helper()
	rec := httptest.NewRecorder()
	e.site.render(rec, httptest.NewRequest(http.MethodGet, "/queue", nil), "queue", http.StatusOK, page{Title: "Queue", Data: queueData{Queue: q, Full: true}, Queue: q})
	eq(t, "status", rec.Code, http.StatusOK)
	return rec.Body.String()
}

func runningBuilds(n int) []api.RunningView {
	var out []api.RunningView
	for i := 1; i <= n; i++ {
		out = append(out, api.RunningView{Build: &store.Build{ID: int64(i), Job: "smoke", Number: i, Status: store.Running}, Stages: []string{"s"}})
	}
	return out
}

func loads(busy, limit int, more ...api.RunnerLoad) []api.RunnerLoad {
	return append([]api.RunnerLoad{{Name: "built-in", Kind: api.KindBuiltIn, Busy: busy, Limit: limit, State: api.StateOnline}}, more...)
}

func TestTheQueueHeadingCountsBuildsFirstAndEachRunnersLoadOnlyForAnAdmin(t *testing.T) {
	e := site(t)
	contains(t, renderQueue(t, e, &api.QueueView{Running: runningBuilds(3), Executors: 8, Busy: 2, Runners: loads(2, 8,
		api.RunnerLoad{Name: "build-box", Kind: api.KindRunner, Busy: 1, Limit: 2, State: api.StateOnline},
		api.RunnerLoad{Name: "idle-box", Kind: api.KindRunner, Limit: 1, State: api.StateOffline},
		api.RunnerLoad{Name: "off-box", Kind: api.KindRunner, Limit: 3, State: api.StateDisabled},
		api.RunnerLoad{Name: "wide-box", Kind: api.KindRunner, Busy: 5, State: api.StateOnline},
		api.RunnerLoad{Name: "pool", Kind: api.KindEngine, Busy: 1, Limit: 3, State: api.StateOnline})}),
		`<h2>Now <span class="sub">3 running</span> <span class="sub">built-in 2/8 &middot; build-box 1/2 &middot; idle-box offline &middot; off-box disabled &middot; wide-box 5/no limit &middot; pool 1/3</span></h2>`)
	body := renderQueue(t, e, &api.QueueView{Running: runningBuilds(1)})
	contains(t, body, `<h2>Now <span class="sub">1 running</span></h2>`)
	lacks(t, body, "built-in", "slots", "<h2>Waiting")
}

func TestTheQueueHeadingSaysAStandingRunnersWeightWhenItIsSet(t *testing.T) {
	e := site(t)
	l := append(loads(1, 4), api.RunnerLoad{Name: "pc", Kind: api.KindRunner, Busy: 0, Limit: 2, State: api.StateOnline, Weight: 10},
		api.RunnerLoad{Name: "off", Kind: api.KindRunner, State: api.StateOffline, Weight: 5})
	contains(t, renderQueue(t, e, &api.QueueView{Running: runningBuilds(1), Executors: 4, Busy: 1, Runners: l}),
		`built-in 1/4 &middot; pc 0/2 weight 10 &middot; off offline weight 5</span>`)
}

func TestTheQueueHeadingSaysTheBuiltInRunnerOfAServerOfNoExecutorsOnlyPrepares(t *testing.T) {
	e := site(t)
	l := loads(1, 4)
	l[0].PreparesOnly = true
	contains(t, renderQueue(t, e, &api.QueueView{Running: runningBuilds(1), Executors: 4, Busy: 1, Runners: l}),
		`<span class="sub">built-in 1/4 prepares</span>`)
}

func TestTheQueueShowsABuildWhoseEveryStageWaitsToBePlacedWithTheBuildsThatWait(t *testing.T) {
	e := site(t)
	r := runningBuilds(3)
	r[1].Waiting = map[string]string{"s": "waiting for a runner with labels [mac]"}
	r[1].Build.QueuedAt = time.Now().Add(-time.Hour)
	r[2].Stages = []string{"s", "t"}
	r[2].Waiting = map[string]string{"s": "waiting for a runner with labels [mac]"}
	queued := api.QueuedView{Build: &store.Build{ID: 9, Job: "later", Number: 1, Status: store.Queued}, Waiting: dispatch.WaitExecutor}
	body := renderQueue(t, e, &api.QueueView{Running: r, Queued: []api.QueuedView{queued}, Executors: 8, Busy: 2, Runners: loads(2, 8)})
	contains(t, body,
		`<h2>Now <span class="sub">2 running &middot; 2 waiting</span> <span class="sub">built-in 2/8</span></h2>`,
		`<span class="status queued">waiting</span><br><span class="sub">s: waiting for runner (label mac)</span>`,
		`<br><span class="sub">waited <time class="elapsed" datetime="`+r[1].Build.QueuedAt.UTC().Format(time.RFC3339)+`"`)
	lacks(t, body, `<span class="tl">started </span>`, `<span class="tl">queued </span>`)
	if n := nowOf(&api.QueueView{Running: r, Queued: []api.QueuedView{queued}}); len(n.Running) != 2 || n.Waiting() != 2 {
		t.Fatalf("badge counts %d running and %d waiting, want 2 and 2", len(n.Running), n.Waiting())
	}
	waiting := strings.Index(body, "smoke #2")
	for _, b := range []string{"smoke #1", "smoke #3"} {
		if i := strings.Index(body, b); i < 0 || i > waiting {
			t.Fatalf("%s, which runs a stage, is not above the builds that wait:\n%s", b, body)
		}
	}
	for _, b := range []string{"smoke #2", "later #1"} {
		if strings.Index(body, b) < waiting {
			t.Fatalf("%s, which runs nothing, is not with the builds that wait:\n%s", b, body)
		}
	}

	body = renderQueue(t, e, &api.QueueView{Running: r[1:2], Executors: 8, Runners: loads(0, 8)})
	contains(t, body, `<h2>Now <span class="sub">1 waiting</span> <span class="sub">built-in 0/8</span></h2>`)
	lacks(t, body, "running</span>")
}

func TestTheQueueTimesABuildOnlyFromItsStartAndShowsTheWaitOnItsOwnClock(t *testing.T) {
	e := site(t)
	r := runningBuilds(2)
	queued, started := time.Now().Add(-time.Hour), time.Now().Add(-time.Minute)
	r[0].Build.QueuedAt, r[0].Build.StartedAt = queued, &started
	r[1].Build.QueuedAt, r[1].Stages = queued, []string{}
	body := renderQueue(t, e, &api.QueueView{Running: r})
	contains(t, body,
		`<span class="tl">running </span><time class="elapsed" datetime="`+started.UTC().Format(time.RFC3339)+`"`,
		`<br><span class="sub">waited <time class="elapsed" datetime="`+queued.UTC().Format(time.RFC3339)+`"`,
		`<td class="lead" data-label="For"></td>`)
	lacks(t, body, `<span class="tl">queued </span>`)
}

func TestTheQueueSaysWhereAStageRunsAndWhatItWaitsForInFewWords(t *testing.T) {
	e := site(t)
	r := runningBuilds(1)[0]
	r.Stages = []string{"a", "b", "c", "d"}
	r.Waiting = map[string]string{"b": "waiting for a runner with labels [mac]", "c": "waiting for a runner with labels [linux, arm64]"}
	r.Remote = map[string]string{"a": "mac"}
	body := renderQueue(t, e, &api.QueueView{Running: []api.RunningView{r}})
	contains(t, body, `<span class="sub stages">stage: d</span>`,
		`<span class="sub">a: on mac</span>`,
		`<span class="sub">b: waiting for runner (label mac)</span>`,
		`<span class="sub">c: waiting for runner (labels linux, arm64)</span>`)
	lacks(t, body, "with labels")
	r.Remote = map[string]string{"a": ""}
	contains(t, renderQueue(t, e, &api.QueueView{Running: []api.RunningView{r}}), `<span class="sub">a: on another machine</span>`)
}

func waitingBuild() *api.BuildView {
	started := time.Now().Add(-time.Minute)
	return &api.BuildView{
		Build:   &store.Build{ID: 1, Job: "site", Number: 21, Status: store.Running, Trigger: "api", QueuedAt: started.Add(-time.Minute), StartedAt: &started},
		Stages:  []*store.Stage{{Name: "clone", Status: store.StageSuccess}, {Name: "run", Status: store.StageRunning}},
		Needs:   map[string][]string{"clone": nil, "run": {"clone"}},
		Waiting: map[string]string{"run": "waiting for a runner with labels [mac]"},
	}
}

func renderBuild(t *testing.T, e *env, v *api.BuildView) string {
	t.Helper()
	data := &buildData{View: v}
	data.Status = showWaiting(v)
	data.Logs = []logView{{Name: "clone", Status: v.Stages[0].Status}, {Name: "run", Open: true, Status: v.Stages[1].Status}}
	rec := httptest.NewRecorder()
	e.site.render(rec, httptest.NewRequest(http.MethodGet, "/jobs/site/21", nil), "build", http.StatusOK, page{Title: "site #21", Data: data})
	eq(t, "status", rec.Code, http.StatusOK)
	return rec.Body.String()
}

func TestABuildWhoseEveryRunningStageWaitsForAPlaceSaysWaitingAndWhatFor(t *testing.T) {
	e := site(t)
	body := renderBuild(t, e, waitingBuild())
	contains(t, body,
		`<span>#21</span> <span class="status waiting">waiting</span>`,
		`<span class="status waiting">waiting</span><span class="sub">, waiting for runner (label mac)</span>`,
		` run=waiting `, `<span>queued <time class="when"`)
	lacks(t, body, `status running`, `<span>started `, `<span>took `)
}

func TestABuildWhoseEveryStageWaitsToBePlacedIsQueuedNotStarted(t *testing.T) {
	e := site(t)
	v := waitingBuild()
	v.Build.StartedAt, v.Build.QueuedAt = nil, time.Now().Add(-time.Hour)
	v.Stages = v.Stages[1:]
	v.Stages = append(v.Stages, &store.Stage{Name: "clone", Status: store.StagePending})
	body := renderBuild(t, e, v)
	contains(t, body, `<span class="status waiting">waiting</span>`, `<span>queued <time class="when"`)
	lacks(t, body, `<span>started `, `<span>took `, `<span>waited `)
}

func TestABuildThatRunsAStageWhileAnotherWaitsSaysRunning(t *testing.T) {
	e := site(t)
	v := waitingBuild()
	v.Stages = append(v.Stages, &store.Stage{Name: "lint", Status: store.StageRunning})
	v.Needs["lint"] = []string{"clone"}
	body := renderBuild(t, e, v)
	contains(t, body, `<span>#21</span> <span class="status running">running</span>`, `<span class="status waiting">waiting</span>`, `<span>started <time class="when"`)
}

// The server's own executors are a runner like the others, listed apart:
// its limit, what it runs now and which stages go to it.
func TestTheRunnersPageListsTheBuiltInRunnerWithItsLimitAndWhatItRuns(t *testing.T) {
	e := site(t)
	e.lockJobs(t)
	admin := e.login(t, "admin")
	e.build(t, admin, "hold", nil)
	e.queued(t, 1, 0)
	_, page := get(t, admin, e.srv.URL+"/admin/runners")
	contains(t, page, "<h2>Built-in runner</h2>", `<td>built-in</td>`, "stages that name no <code>runs_on</code>",
		`<td>1 of 4 <span class="sub">hold#1/s</span>`)
}

// Each runner's limit and labels are changed on its row: a standing
// runner's, an engine's and the built-in runner's, with no password step,
// and with the form's usual error for a value that is not one.
func TestTheRunnersPageChangesEachRunnersLimitOnItsRow(t *testing.T) {
	e := site(t)
	admin := e.login(t, "admin")
	ctx := context.Background()
	must(t, e.st.PutEngine(ctx, store.Engine{Name: "mac", Kind: "docker", URL: "unix:///d.sock", Labels: []string{"linux"}, Max: 1, Enabled: true}))
	must(t, e.st.PutRunner(ctx, store.Runner{Name: "box", Labels: []string{"linux"}, Executors: 1, Enabled: true, TokenHash: "h"}))
	_, page := get(t, admin, e.srv.URL+"/admin/runners")
	contains(t, page, `action="/admin/runners/built-in"`, `action="/admin/runners/engines/mac"`, `action="/admin/runners/runners/box"`)

	for path, fields := range map[string]url.Values{
		"/admin/runners/runners/box": {"labels": {"linux,arm64"}, "executors": {"0"}, "weight": {"10"}},
		"/admin/runners/engines/mac": {"labels": {"linux,amd64"}, "max": {"3"}},
		"/admin/runners/built-in":    {"executors": {"6"}},
	} {
		res, page := e.form(t, admin, path, fields)
		eq(t, path+" without sudo", res.StatusCode, http.StatusSeeOther)
		lacks(t, page, "Confirm your password")
	}
	a, err := e.st.Runner(ctx, "box")
	must(t, err)
	en, err := e.st.Engine(ctx, "mac")
	must(t, err)
	if a.Executors != 0 || a.Weight != 10 || len(a.Labels) != 2 || en.Max != 3 || len(en.Labels) != 2 {
		t.Fatalf("runner %+v, engine %+v", a, en)
	}
	_, page = get(t, admin, e.srv.URL+"/admin/runners?done=builtin-set")
	contains(t, page, "0 of no limit", "0 of 6", "The built-in runner&#39;s limit is changed")
	contains(t, e.audit(t), "admin runner.set box labels linux,arm64, executors 0, enabled, weight 10", "admin engine.set mac", "admin runner.set built-in executors 6")

	res, page := e.form(t, admin, "/admin/runners/runners/box", url.Values{"labels": {"linux"}, "executors": {"many"}})
	eq(t, "executors that are no number", res.StatusCode, http.StatusBadRequest)
	contains(t, page, "executors: a whole number", `role="alert"`, `value="many"`)
	res, page = e.form(t, admin, "/admin/runners/runners/box", url.Values{"labels": {"linux"}, "executors": {"1"}, "weight": {"heavy"}})
	eq(t, "a weight that is no number", res.StatusCode, http.StatusBadRequest)
	contains(t, page, "weight: a whole number", `value="heavy"`)
	_, page = get(t, admin, e.srv.URL+"/admin/runners")
	contains(t, page, "<th>Weight</th>", `name="weight" type="number" value="10"`)
	res, page = e.form(t, admin, "/admin/runners/built-in", url.Values{"executors": {"0"}})
	eq(t, "a built-in runner of no executor", res.StatusCode, http.StatusBadRequest)
	contains(t, page, "the built-in runner&#39;s executors is at least 1", `role="alert"`)
	res, page = e.form(t, admin, "/admin/runners/engines/mac", url.Values{"labels": {"Linux"}, "max": {"1"}})
	eq(t, "a label that is not one", res.StatusCode, http.StatusBadRequest)
	contains(t, page, `label &#34;Linux&#34;`, `role="alert"`)
}

func TestAStageThatWaitsForALockSaysWhichAndWhoHoldsIt(t *testing.T) {
	e := site(t)
	v := waitingBuild()
	v.Waiting = map[string]string{"run": dispatch.LockWaitLine("production")}
	v.LockWaits = map[string]dispatch.StageLockWait{"run": {Lock: "production", Blocker: &store.Build{ID: 7, Job: "deploy", Number: 4, Status: store.Running}}}
	contains(t, renderBuild(t, e, v),
		`<span class="status waiting">waiting</span><span class="sub">, waiting for lock production</span><span class="sub">, held by <a class="link" href="/jobs/deploy/4">deploy #4</a></span>`)
	v.LockWaits["run"] = dispatch.StageLockWait{Lock: "production"}
	body := renderBuild(t, e, v)
	contains(t, body, `<span class="sub">, waiting for lock production</span>`)
	lacks(t, body, "held by")
}

func TestARunnerIsRenamedFromItsRowAndAWrongNameSaysWhy(t *testing.T) {
	e := site(t)
	admin := e.login(t, "admin")
	ctx := context.Background()
	must(t, e.st.PutRunner(ctx, store.Runner{Name: "box", Labels: []string{"linux"}, Executors: 1, Enabled: true, TokenHash: "h"}))
	must(t, e.st.PutRunner(ctx, store.Runner{Name: "pc", Labels: []string{"linux"}, Executors: 1, Enabled: true, TokenHash: "h2"}))
	_, page := get(t, admin, e.srv.URL+"/admin/runners")
	contains(t, page, `id="runner-name-box" name="name" value="box"`)
	res, page := e.form(t, admin, "/admin/runners/runners/box", url.Values{"name": {"pc"}, "labels": {"linux"}, "executors": {"1"}})
	eq(t, "a name taken", res.StatusCode, http.StatusBadRequest)
	contains(t, page, "a runner called pc is there already", `role="alert"`, `value="pc"`)
	res, _ = e.form(t, admin, "/admin/runners/runners/box", url.Values{"name": {"mac-1"}, "labels": {"linux"}, "executors": {"1"}})
	eq(t, "a rename", res.StatusCode, http.StatusSeeOther)
	a, err := e.st.RunnerByTokenHash(ctx, "h")
	must(t, err)
	eq(t, "name", a.Name, "mac-1")
	contains(t, e.audit(t), "admin runner.set mac-1 renamed from box, labels linux")
}

func TestEachRowOfTheRunnersPageIsEditedFromItsActionsWithLabelsAsTags(t *testing.T) {
	e := site(t)
	admin := e.login(t, "admin")
	ctx := context.Background()
	must(t, e.st.PutEngine(ctx, store.Engine{Name: "mac", Kind: "docker", URL: "unix:///d.sock", Labels: []string{"linux", "arm64"}, Max: 1, Enabled: true}))
	must(t, e.st.PutRunner(ctx, store.Runner{Name: "box", Labels: []string{"linux", "gpu"}, Executors: 1, Enabled: true, TokenHash: "h"}))
	_, page := get(t, admin, e.srv.URL+"/admin/runners")
	contains(t, page, `tags.js`,
		`<datalist id="known-labels"><option value="arm64"></option><option value="gpu"></option><option value="linux"></option></datalist>`,
		`<td class="row-actions"><details class="build drop"><summary class="action action-quiet action-small">Edit</summary>
<form class="panel stack pop" method="post" action="/admin/runners/runners/box">`,
		`<td class="row-actions"><details class="build drop"><summary class="action action-quiet action-small">Edit</summary>
<form class="panel stack pop" method="post" action="/admin/runners/engines/mac">`,
		">Update box</button>", ">Update mac</button>", ">Update the limit</button>")
	for _, id := range []string{"engine-labels", "runner-labels", "engine-labels-mac", "runner-labels-box"} {
		_, rest, found := strings.Cut(page, `id="`+id+`" name="labels"`)
		input, _, _ := strings.Cut(rest, ">")
		if !found || !strings.Contains(input, `data-tags list="known-labels"`) {
			t.Errorf("%s is no tag entry", id)
		}
	}
	lacks(t, page, ">Change<", ">Change ", "Comma-separated")
}
