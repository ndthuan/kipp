package runnerhub

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/ndthuan/kipp/internal/auth"
	"github.com/ndthuan/kipp/internal/runner"
	"github.com/ndthuan/kipp/internal/runnerproto"
)

const otherToken = "kippa_other-token-for-tests"

func (f *fixture) ask(token, method, path string) (int, []byte) {
	f.t.Helper()
	req, err := http.NewRequest(method, f.srv.URL+path, strings.NewReader(`{"Version":"v-test"}`))
	if err != nil {
		f.t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		f.t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		f.t.Fatal(err)
	}
	return resp.StatusCode, body
}

func (f *fixture) takes() runnerproto.Claim {
	f.t.Helper()
	status, body := f.ask(boxToken, http.MethodGet, runnerproto.ClaimPath)
	var c runnerproto.Claim
	if err := json.Unmarshal(body, &c); err != nil || status != http.StatusOK {
		f.t.Fatalf("claim answered %d %s: %v", status, body, err)
	}
	return c
}

func unwrapped(h *Hub, method, path string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(method, path, strings.NewReader(`{"Version":"v-test"}`))
	req.Header.Set("Authorization", "Bearer "+boxToken)
	h.Handler().ServeHTTP(rec, req)
	return rec
}

func TestATokenThatCouldNotBeLookedUpAnswers503AndOneNoRunnerHasAnswers401(t *testing.T) {
	failing := New(Options{Version: "v-test", Log: quiet, Standing: func(context.Context, string) (*Identity, error) {
		return nil, errors.New("the database is locked")
	}})
	if rec := unwrapped(failing, http.MethodPost, runnerproto.ConnectPath); rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), `"Error"`) {
		t.Fatalf("a lookup that failed answered %d %s, want 503 and a refusal", rec.Code, rec.Body)
	}
	for name, standing := range map[string]func(context.Context, string) (*Identity, error){
		"no runner has the token": func(context.Context, string) (*Identity, error) { return nil, nil },
		"no standing runners":     nil,
	} {
		none := New(Options{Version: "v-test", Log: quiet, Standing: standing})
		if rec := unwrapped(none, http.MethodPost, runnerproto.ConnectPath); rec.Code != http.StatusUnauthorized {
			t.Fatalf("%s: answered %d, want 401", name, rec.Code)
		}
	}
}

func TestADoneSaidAgainForAStageItEndedAnswers204AndOneNeverSaidAnswers410(t *testing.T) {
	f := newFixture(t)
	f.known[auth.HashToken(otherToken)] = &Identity{ID: 2, Name: "other", Labels: []string{"linux"}, Executors: 2, Enabled: true}
	f.ask(boxToken, http.MethodPost, runnerproto.ConnectPath)
	f.ask(otherToken, http.MethodPost, runnerproto.ConnectPath)
	p, _ := f.start(context.Background(), "echo ran", StageMeta{})
	as := f.takes().Assignment
	if as == nil {
		t.Fatal("no assignment")
	}
	done := runnerproto.StagePath + as.ID + runnerproto.DoneSuffix
	for i := range 2 {
		if status, body := f.ask(boxToken, http.MethodPost, done+"?exit=3"); status != http.StatusNoContent {
			t.Fatalf("done %d answered %d %s, want 204", i+1, status, body)
		}
	}
	if code, err := p.Wait(); code != 3 || err != nil {
		t.Fatalf("code %d err %v", code, err)
	}
	if status, _ := f.ask(otherToken, http.MethodPost, done+"?exit=3"); status != http.StatusGone {
		t.Fatalf("another runner's done of the stage answered %d, want 410", status)
	}
	if status, _ := f.ask(boxToken, http.MethodPost, runnerproto.StagePath+"never"+runnerproto.DoneSuffix+"?exit=0"); status != http.StatusGone {
		t.Fatalf("a done of a stage the hub never had answered %d, want 410", status)
	}
	q, _ := f.start(context.Background(), "echo ran", StageMeta{})
	lost := f.takes().Assignment
	f.hub.SetStanding(nil)
	if code, err := q.Wait(); code != -1 || !errors.Is(err, ErrRemoved) {
		t.Fatalf("code %d err %v", code, err)
	}
	if status, _ := f.ask(boxToken, http.MethodPost, runnerproto.StagePath+lost.ID+runnerproto.DoneSuffix+"?exit=0"); status != http.StatusGone {
		t.Fatalf("a done of a stage that ended without one answered %d, want 410", status)
	}
}

func TestTheHubRemembersNoMoreDoneStagesThanItsLimit(t *testing.T) {
	h := New(Options{Log: quiet})
	h.mu.Lock()
	defer h.mu.Unlock()
	for i := range doneKept + 5 {
		h.remember(strconv.Itoa(i), box)
	}
	if _, ok := h.said["4"]; ok || len(h.said) != doneKept || len(h.saidOrder) != doneKept {
		t.Fatalf("%d remembered in a list of %d, the oldest still there: %v", len(h.said), len(h.saidOrder), ok)
	}
	if _, ok := h.said[strconv.Itoa(doneKept+4)]; !ok {
		t.Fatal("the newest is forgotten")
	}
}

func TestAStageWhoseDoneWasAnsweredIntoALostConnectionKeepsItsBuildsWorkspace(t *testing.T) {
	f := newFixture(t)
	f.known[auth.HashToken(boxToken)].Executors = 1
	hub := *f.handler.Load()
	var dones atomic.Int32
	f.handler.Store(new(http.Handler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, runnerproto.DoneSuffix) || dones.Add(1) > 1 {
			hub.ServeHTTP(w, r)
			return
		}
		hub.ServeHTTP(httptest.NewRecorder(), r)
		panic(http.ErrAbortHandler)
	}))))
	dir := t.TempDir()
	f.runRunner(dir)
	f.online()
	meta := StageMeta{BuildID: 5, Job: "j", Number: 5, Stage: "one", Workspace: "j/5"}
	p, _ := f.start(context.Background(), "echo x > file", meta)
	if code, err := p.Wait(); code != 0 || err != nil {
		t.Fatal(code, err)
	}
	meta.Stage = "two"
	eventually(t, "the runner is free for the build's next stage", func() bool { return f.hub.Free(box) })
	q, out := f.start(context.Background(), "test -f file", meta)
	if code, err := q.Wait(); code != 0 || err != nil {
		t.Fatalf("the next stage of the build lost what the first left: code %d err %v: %s", code, err, out.String())
	}
	if dones.Load() < 3 {
		t.Fatalf("%d dones, want the first said twice and the second's", dones.Load())
	}
	if _, err := os.Stat(filepath.Join(dir, "j", "5", "file")); err != nil {
		t.Fatal(err)
	}
}

func (f *fixture) stopped() {
	f.t.Helper()
	f.stopHub()
	eventually(f.t, "the hub stopped", func() bool {
		_, err := f.hub.Start(context.Background(), box, runner.Spec{Command: "echo ran", Output: &syncBuffer{}}, StageMeta{BuildID: 9, Job: "j", Number: 9, Stage: "s"})
		return errors.Is(err, ErrStopped)
	})
}

func TestAClaimOfAStoppedHubAnswers503SoThatItsRunnerWaitsBeforeTheNext(t *testing.T) {
	f := newFixture(t)
	f.ask(boxToken, http.MethodPost, runnerproto.ConnectPath)
	f.stopped()
	if rec := unwrapped(f.hub, http.MethodGet, runnerproto.ClaimPath); rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), `"Error"`) {
		t.Fatalf("answered %d %s, want 503 and a refusal", rec.Code, rec.Body)
	}
}

func TestAControlPollOfAStoppedHubIsRefusedAsGoneWhichEndsTheRunnersPolling(t *testing.T) {
	f := newFixture(t)
	f.ask(boxToken, http.MethodPost, runnerproto.ConnectPath)
	p, _ := f.start(context.Background(), "echo ran", StageMeta{})
	as := f.takes().Assignment
	f.stopped()
	if code, err := p.Wait(); code != -1 || !errors.Is(err, ErrStopped) {
		t.Fatalf("code %d err %v", code, err)
	}
	if status, body := f.ask(boxToken, http.MethodGet, runnerproto.StagePath+as.ID+runnerproto.ControlSuffix); status != http.StatusGone {
		t.Fatalf("answered %d %s, want 410", status, body)
	}
}

type brokenWriter struct{ header http.Header }

func (b *brokenWriter) Header() http.Header       { return b.header }
func (b *brokenWriter) WriteHeader(int)           {}
func (b *brokenWriter) Write([]byte) (int, error) { return 0, errors.New("the connection is gone") }

type unflushedWriter struct{ *httptest.ResponseRecorder }

func (u unflushedWriter) FlushError() error { return errors.New("the connection is gone") }

func TestWorkspacesToRemoveThatAClaimCouldNotWriteAreInTheNextClaim(t *testing.T) {
	for name, broken := range map[string]http.ResponseWriter{
		"the write fails": &brokenWriter{header: http.Header{}},
		"the flush fails": unflushedWriter{httptest.NewRecorder()},
	} {
		f := newFixture(t)
		f.ask(boxToken, http.MethodPost, runnerproto.ConnectPath)
		p, _ := f.start(context.Background(), "echo ran", StageMeta{BuildID: 5, Job: "j", Number: 5, Stage: "s", Workspace: "j/5"})
		p.Kill(0)
		f.hub.EndBuild(5)
		req := httptest.NewRequest(http.MethodGet, runnerproto.ClaimPath, nil)
		req.Header.Set("Authorization", "Bearer "+boxToken)
		f.hub.Handler().ServeHTTP(broken, req)
		got := f.takes().Ended
		if len(got) != 1 || got[0].Workspace != "j/5" {
			t.Fatalf("%s: the next claim has %+v, want the workspace j/5", name, got)
		}
		if again := f.takes().Ended; len(again) != 0 {
			t.Fatalf("%s: a workspace the runner was told of is told again: %+v", name, again)
		}
	}
}
