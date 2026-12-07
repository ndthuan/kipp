package api

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ndthuan/kipp/internal/config"
	"github.com/ndthuan/kipp/internal/index"
	"github.com/ndthuan/kipp/internal/secretbox"
	"github.com/ndthuan/kipp/internal/store"
)

const ownerJob = "name: acme\ngroup: web\nowner: {login: acme, token: GH_TOKEN, scan: 0}\n"

func (e *env) ownerWithBuilds(t *testing.T) (tok string, first *store.Build) {
	t.Helper()
	ctx := context.Background()
	now := time.Now()
	ix := index.New(e.st, e.api.deps.Dispatch.SetSnapshot)
	through := func(ctx context.Context, snap *config.Snapshot) { must(t, ix.SetBase(ctx, snap)) }
	e.publish.Store(&through)
	must(t, e.st.PutOwnerRepo(ctx, store.OwnerRepo{Owner: "acme", Key: "site", Repo: "acme/site", State: config.RepoLive, LastSeenAt: now}))
	must(t, e.st.PutChild(ctx, store.Child{Parent: "acme.site", Key: "main", Kind: "branch", Branch: "main", HeadSHA: "abc", State: "live", LastSeenAt: now}))
	must(t, e.st.PutChild(ctx, store.Child{Parent: "acme.site", Key: "pr-7", Kind: "pr", PR: 7, HeadSHA: "def", State: "live", LastSeenAt: now}))
	e.object(t, http.StatusCreated, e.admin, "POST", "/api/v1/jobs", bodyOf(t, map[string]string{"name": "acme", "yaml": ownerJob}))
	if e.api.deps.Dispatch.Snapshot().Jobs["acme.site.main"] == nil {
		t.Fatal("the owner job's child does not serve")
	}
	for range 2 {
		b := &store.Build{Job: "acme.site.main", Parent: "acme.site", Status: store.Queued, Trigger: "webhook", TriggerBranch: "main"}
		must(t, e.st.CreateBuild(ctx, b))
		must(t, e.st.PutStages(ctx, b.ID, []string{"test"}, nil))
		must(t, e.st.SetBuildStatus(ctx, b.ID, store.Success, now))
		must(t, e.st.PutTests(ctx, b.ID, []store.Test{{Stage: "test", Suite: "unit", Name: "adds", Status: "passed"}}))
		must(t, e.st.PutMetricHistory(ctx, b.ID, "acme.site.main", "test", []store.Metric{{Name: "coverage", Values: map[string]float64{"total": 80}}}))
		must(t, e.st.Remember(ctx, "acme.site.main", store.Origin{BuildID: b.ID, Job: b.Job, Number: b.Number}, now, []store.Metric{{Name: "coverage", Values: map[string]float64{"total": 80}}}))
		logs := filepath.Join(e.dir, "logs", b.Job, fmt.Sprint(b.Number))
		must(t, os.MkdirAll(logs, 0o750))
		must(t, os.WriteFile(filepath.Join(logs, "test.log"), []byte(fmt.Sprintf("log of #%d\n", b.Number)), 0o600))
		arts := filepath.Join(e.dir, "artifacts", b.Job, fmt.Sprint(b.Number), "test")
		must(t, os.MkdirAll(arts, 0o750))
		must(t, os.WriteFile(filepath.Join(arts, "out.txt"), []byte("kept"), 0o600))
		must(t, e.st.PutArtifacts(ctx, b.ID, "test", []store.Artifact{{Path: "out.txt", Size: 4, SHA256: strings.Repeat("0", 64)}}))
		if first == nil {
			first = b
		}
	}
	return token(t, e.st, "acme-dev", false, map[string][]string{"acme": {"view"}}), first
}

func (e *env) renameBody(t *testing.T, name string) string {
	t.Helper()
	return bodyOf(t, map[string]string{"name": name})
}

func TestARenamedOwnerJobKeepsEveryBuildOfItsChildrenUnderTheNewNames(t *testing.T) {
	e := newEnv(t)
	tok, first := e.ownerWithBuilds(t)
	ctx := context.Background()
	etag := e.object(t, http.StatusOK, e.admin, "GET", "/api/v1/jobs/acme/definition", "")["etag"].(string)

	got := e.object(t, http.StatusOK, e.admin, "POST", "/api/v1/jobs/acme/rename", e.renameBody(t, "corp"), "If-Match", etag)
	eq(t, "name", got["name"].(string), "corp")
	eq(t, "from", got["from"].(string), "acme")
	contains(t, got["yaml"].(string), "name: corp")
	moved := map[string]string{}
	for _, m := range got["moved"].([]any) {
		row := m.(map[string]any)
		moved[row["from"].(string)] = row["to"].(string)
	}
	eq(t, "the repo moved", moved["acme.site"], "corp.site")
	eq(t, "the branch moved", moved["acme.site.main"], "corp.site.main")
	eq(t, "the pull request moved", moved["acme.site.pr-7"], "corp.site.pr-7")
	contains(t, fmt.Sprint(got["notes"]), "kipp/corp")
	contains(t, e.lastAudit(t), "job.rename corp")

	b := e.object(t, http.StatusOK, tok, "GET", "/api/v1/jobs/corp.site.main/builds/1", "")
	eq(t, "the same build", int64(b["id"].(float64)), first.ID)
	e.call(t, http.StatusNotFound, e.admin, "GET", "/api/v1/jobs/acme.site.main/builds/1", "")
	log, _ := e.call(t, http.StatusOK, tok, "GET", fmt.Sprintf("/api/v1/builds/%d/stages/test/log", first.ID), "")
	contains(t, log, "log of #1")
	art, _ := e.call(t, http.StatusOK, tok, "GET", fmt.Sprintf("/api/v1/builds/%d/stages/test/artifacts/out.txt", first.ID), "")
	eq(t, "the artifact", art, "kept")
	if e.api.deps.Dispatch.Snapshot().Jobs["corp.site.main"] == nil || e.api.deps.Dispatch.Snapshot().Jobs["acme.site.main"] != nil {
		t.Fatal("the child serves under its old name, or not under its new one")
	}

	next := &store.Build{Job: "corp.site.main", Parent: "corp.site", Status: store.Success, Trigger: "webhook"}
	must(t, e.st.CreateBuild(ctx, next))
	eq(t, "the next number", next.Number, 3)
	tests, err := e.st.TestHistory(ctx, "corp.site.main", 10)
	must(t, err)
	eq(t, "test history across the rename", len(tests), 2)
	history, err := e.st.MetricHistory(ctx, "corp.site.main", "coverage", "total", 0, 0, 10)
	must(t, err)
	eq(t, "metric history across the rename", len(history), 2)
	remembered, err := e.st.RememberedValues(ctx, "corp.site.main", "coverage")
	must(t, err)
	eq(t, "the remembered value", len(remembered), 1)

	versions := e.list(t, e.admin, "/api/v1/jobs/corp/versions")
	eq(t, "versions", len(versions), 2)
	eq(t, "the rename is a version", versions[0]["how"].(string), "rename")
	activity, err := e.st.Activity(ctx, "corp.site.main", 5)
	must(t, err)
	contains(t, activity[0].Line, "renamed from acme.site.main")
	to, err := e.st.RenamedTo(ctx, "acme.site.main")
	must(t, err)
	eq(t, "the old name leads to the new", to, "corp.site.main")
}

func TestARenameToANameInUseIsRefused(t *testing.T) {
	e := newEnv(t)
	_, etag := e.smoke(t)
	e.asProblem(t, http.StatusConflict, "conflict", e.admin, "POST", "/api/v1/jobs/smoke/rename", e.renameBody(t, "gc"), "If-Match", etag)
	e.asProblem(t, http.StatusPreconditionRequired, "precondition_required", e.admin, "POST", "/api/v1/jobs/smoke/rename", e.renameBody(t, "fresh"))
	e.asProblem(t, http.StatusForbidden, "forbidden", e.aide, "POST", "/api/v1/jobs/smoke/rename", e.renameBody(t, "fresh"), "If-Match", etag)
	must(t, e.st.CreateBuild(context.Background(), &store.Build{Job: "kept", Status: store.Success, Trigger: "api"}))
	d, _ := e.asProblem(t, http.StatusConflict, "conflict", e.admin, "POST", "/api/v1/jobs/smoke/rename", e.renameBody(t, "kept"), "If-Match", etag)
	contains(t, d.Detail, "builds of a job called kept")
	e.call(t, http.StatusOK, e.admin, "GET", "/api/v1/jobs/smoke/definition", "")
}

func TestARenameOfAJobWithABuildQueuedOrRunningIsRefusedAndNamesIt(t *testing.T) {
	e := newEnv(t)
	etag := e.object(t, http.StatusOK, e.admin, "GET", "/api/v1/jobs/slow/definition", "")["etag"].(string)
	b := &store.Build{Job: "slow", Status: store.Queued, Trigger: "api"}
	must(t, e.st.CreateBuild(context.Background(), b))
	d, _ := e.asProblem(t, http.StatusConflict, "conflict", e.admin, "POST", "/api/v1/jobs/slow/rename", e.renameBody(t, "fresh"), "If-Match", etag)
	contains(t, d.Detail, fmt.Sprintf("slow #%d is ", b.Number))
	e.call(t, http.StatusOK, e.admin, "GET", "/api/v1/jobs/slow/definition", "")
	e.call(t, http.StatusNotFound, e.admin, "GET", "/api/v1/jobs/fresh/definition", "")
}

func TestARenamedJobKeepsItsWebhookSecretSealedUnderItsNewName(t *testing.T) {
	e := newEnv(t, func(a *API) {
		a.deps.Open = func(name string, sealed []byte) ([]byte, error) { return secretbox.Open(testSecretKey, name, sealed) }
	})
	ctx := context.Background()
	sealed, err := e.api.deps.Seal("GITHUB_WEBHOOK_SLOW", []byte("hook secret"))
	must(t, err)
	must(t, e.st.PutSecretKind(ctx, "GITHUB_WEBHOOK_SLOW", "text", "", sealed, nil))
	etag := e.object(t, http.StatusOK, e.admin, "GET", "/api/v1/jobs/slow/definition", "")["etag"].(string)
	e.object(t, http.StatusOK, e.admin, "POST", "/api/v1/jobs/slow/rename", e.renameBody(t, "quick"), "If-Match", etag)
	moved, err := e.st.Secret(ctx, "GITHUB_WEBHOOK_QUICK")
	must(t, err)
	plain, err := secretbox.Open(testSecretKey, "GITHUB_WEBHOOK_QUICK", moved)
	must(t, err)
	eq(t, "the secret", string(plain), "hook secret")
}
