package dispatch

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ndthuan/kipp/internal/runnerhub"
	"github.com/ndthuan/kipp/internal/store"
)

type pinnedClock struct{ at atomic.Int64 }

func newPinnedClock(at time.Time) *pinnedClock {
	c := &pinnedClock{}
	c.set(at)
	return c
}

func (c *pinnedClock) now() time.Time { return time.Unix(0, c.at.Load()).UTC() }

func (c *pinnedClock) set(at time.Time) { c.at.Store(at.UnixNano()) }

func (c *pinnedClock) opts(o *Options) { o.Now = c.now }

func (h *harness) build(t *testing.T, id int64) *store.Build {
	t.Helper()
	b, err := h.st.Build(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func sameTime(got *time.Time, want time.Time) bool { return got != nil && got.Equal(want) }

func TestABuildWhoseOnlyStageWaitsForARunnerRunsButStartsWhenTheRunnerTakesIt(t *testing.T) {
	ag := newRunners(t, runnerhub.Identity{Name: "pc", Labels: []string{"linux"}, Executors: 1, Enabled: true})
	left := time.Date(2026, 3, 1, 9, 0, 0, 0, time.UTC)
	clock := newPinnedClock(left)
	h := newHarness(t, map[string]string{"a": "name: a\nstages:\n  s: {runs_on: linux, run: echo ran}\n"}, ag.opts, clock.opts)
	b := h.trigger(t, "a")
	eventually(t, "the stage waits for a runner", func() bool { return h.d.Waiting(b.ID)["s"] != "" })
	got, st := h.build(t, b.ID), h.stages(t, b.ID)["s"]
	if got.Status != store.Running || got.StartedAt != nil || st.Status != store.StageRunning || st.StartedAt != nil {
		t.Fatalf("waiting for a runner: build %s started %v, stage %s started %v", got.Status, got.StartedAt, st.Status, st.StartedAt)
	}
	placed := left.Add(9 * time.Minute)
	clock.set(placed)
	ag.run("pc", t.TempDir())
	got = h.wait(t, b.ID)
	st = h.stages(t, b.ID)["s"]
	if got.Status != store.Success || !sameTime(got.StartedAt, placed) || !sameTime(st.StartedAt, placed) {
		t.Fatalf("want both started at the placement %v: build %s started %v, stage started %v", placed, got.Status, got.StartedAt, st.StartedAt)
	}
}

func TestABuildWithOnePlacedStageAndOneWaitingStartedAtThePlacement(t *testing.T) {
	ag := newRunners(t, runnerhub.Identity{Name: "box", Labels: []string{"linux"}, Executors: 1, Enabled: true})
	ag.runBox(t.TempDir())
	hold, open := gated(t)
	left := time.Date(2026, 3, 1, 9, 0, 0, 0, time.UTC)
	clock := newPinnedClock(left)
	h := newHarness(t, map[string]string{"a": "name: a\nstages:\n  one: {runs_on: linux, run: '" + hold + "'}\n  two: {runs_on: linux, run: '" + hold + "'}\n"}, ag.opts, clock.opts)
	b := h.trigger(t, "a")
	var waiting, placed string
	eventually(t, "one stage holds the runner and the other waits for it", func() bool {
		w := h.d.Waiting(b.ID)
		st := h.stages(t, b.ID)
		for _, pair := range [][2]string{{"one", "two"}, {"two", "one"}} {
			if len(w) == 1 && w[pair[1]] == "waiting for a runner with labels [linux]" && st[pair[0]].StartedAt != nil {
				placed, waiting = pair[0], pair[1]
				return true
			}
		}
		return false
	})
	got, st := h.build(t, b.ID), h.stages(t, b.ID)
	if got.Status != store.Running || !sameTime(got.StartedAt, left) || !sameTime(st[placed].StartedAt, left) {
		t.Fatalf("want running, started at the placement %v: %s started %v, %s started %v", left, got.Status, got.StartedAt, placed, st[placed].StartedAt)
	}
	if st[waiting].Status != store.StageRunning || st[waiting].StartedAt != nil {
		t.Fatalf("the stage that waits for the runner reads %s, started %v", st[waiting].Status, st[waiting].StartedAt)
	}
	open()
	if got := h.wait(t, b.ID); got.Status != store.Success || !sameTime(got.StartedAt, left) {
		t.Fatalf("%s started %v, want the first placement %v", got.Status, got.StartedAt, left)
	}
}

func TestAStageThatWaitsForALockStartsWhenItGetsTheLock(t *testing.T) {
	hold, open := gated(t)
	h := newHarness(t, map[string]string{
		"f": "name: f\nstages:\n  s: {run: '" + hold + "', locks: [x]}\n",
		"g": "name: g\nstages:\n  s: {run: 'true', locks: [x]}\n",
	})
	f := h.trigger(t, "f")
	h.untilStage(t, f.ID, "s", store.StageRunning)
	g := h.trigger(t, "g")
	h.untilLockWait(t, g.ID, "s", "x", f.ID)
	h.untilStage(t, g.ID, "s", store.StageRunning)
	if b, st := h.build(t, g.ID), h.stages(t, g.ID)["s"]; b.StartedAt != nil || st.Status != store.StageRunning || st.StartedAt != nil {
		t.Fatalf("waiting for the lock: build started %v, stage %s started %v", b.StartedAt, st.Status, st.StartedAt)
	}
	open()
	h.assertStatus(t, f.ID, store.Success)
	gb := h.assertStatus(t, g.ID, store.Success)
	h.assertAfter(t, f.ID, "s", g.ID, "s")
	if st := h.stages(t, g.ID)["s"]; !sameTime(gb.StartedAt, *st.StartedAt) {
		t.Fatalf("the build started %v, its only stage %v", gb.StartedAt, st.StartedAt)
	}
}

func TestABuildThatFailsInPrepareNeverStarted(t *testing.T) {
	h := newHarness(t, map[string]string{"a": "name: a\nsource: {repo: o/r, ref: main, path: kipp.yml}\n"}, withRepoFile("stages:\n  s: {run: 'echo ran', locks: [production]}\n"))
	b := h.wait(t, h.trigger(t, "a").ID)
	if b.Status != store.Failed || b.StartedAt != nil || b.FinishedAt == nil {
		t.Fatalf("a build that ran no stage: %s, started %v, finished %v", b.Status, b.StartedAt, b.FinishedAt)
	}
}
