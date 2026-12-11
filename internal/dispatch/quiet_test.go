package dispatch

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/ndthuan/kipp/internal/config"
	"github.com/ndthuan/kipp/internal/store"
	"github.com/ndthuan/kipp/internal/waitfor"
)

func TestQuietRefusesEveryTriggerAndSaysWhy(t *testing.T) {
	h := newHarness(t, map[string]string{"a": "name: a\nstages:\n  s: {run: 'true'}\n"})
	ctx := context.Background()
	st, err := h.d.SetQuiet(ctx, true)
	if err != nil || !st.On || st.Since.IsZero() {
		t.Fatalf("%+v %v", st, err)
	}
	for _, kind := range []string{"api", "web", "webhook", "scan", "after", "cron"} {
		_, err := h.d.Trigger(ctx, TriggerRequest{Job: "a", Kind: kind, By: "test"})
		if !errors.Is(err, ErrQuiet) {
			t.Errorf("a %s trigger: %v, want ErrQuiet", kind, err)
		}
	}
	if err := ErrQuiet; err.Error() != "kipp is quiet: restarting once running builds end" {
		t.Errorf("the message is %q", err)
	}
	if st, _ = h.d.SetQuiet(ctx, false); st.On {
		t.Fatal("still quiet")
	}
	if b := h.trigger(t, "a"); h.wait(t, b.ID).Status != store.Success {
		t.Fatal("a trigger after quiet did not build")
	}
}

func TestQuietLetsARunningBuildEndAndHoldsTheQueuedOnesOnceItHasEnded(t *testing.T) {
	block, open := gated(t)
	h := newHarness(t, map[string]string{"a": "name: a\nstages:\n  s: {run: '" + block + "'}\n"})
	ctx := context.Background()
	first := h.trigger(t, "a")
	h.untilRunning(t, first.ID)
	second := h.trigger(t, "a")
	st, err := h.d.SetQuiet(ctx, true)
	if err != nil || st.Running != 1 || st.Queued != 1 {
		t.Fatalf("%+v %v, want 1 running and 1 queued", st, err)
	}
	third, err := h.d.Trigger(ctx, TriggerRequest{Job: "a", Kind: "api", By: "test"})
	if err != nil {
		t.Fatalf("a trigger while a build from before quiet runs: %v", err)
	}
	open()
	if b := h.wait(t, first.ID); b.Status != store.Success {
		t.Fatalf("#%d ended %v: quiet must not cut a build short", b.Number, b.Status)
	}
	h.d.schedule(ctx)
	for _, q := range []*store.Build{second, third} {
		if b, _ := h.st.Build(ctx, q.ID); b.Status != store.Queued {
			t.Fatalf("#%d is %v while quiet, want it held queued", b.Number, b.Status)
		}
	}
	if st, _ := h.d.QuietState(ctx); !st.On || st.Running != 0 || st.Queued != 2 {
		t.Fatalf("%+v, want nothing running and the two held queued", st)
	}
	if _, err := h.d.Trigger(ctx, TriggerRequest{Job: "a", Kind: "api", By: "test"}); !errors.Is(err, ErrQuiet) {
		t.Fatalf("a trigger once nothing from before quiet runs: %v, want ErrQuiet", err)
	}
	if _, err := h.d.SetQuiet(ctx, false); err != nil {
		t.Fatal(err)
	}
	for _, q := range []*store.Build{second, third} {
		if b := h.wait(t, q.ID); b.Status != store.Success {
			t.Fatalf("#%d ended %v after quiet", b.Number, b.Status)
		}
	}
}

func TestWhileABuildFromBeforeQuietRunsQueuedBuildsStartAndTriggersAreTaken(t *testing.T) {
	block, open := gated(t)
	defer open()
	h := newHarness(t, map[string]string{
		"long": "name: long\nstages:\n  s: {run: '" + block + "'}\n",
		"ci":   "name: ci\nstages:\n  s: {run: 'true'}\n",
	})
	ctx := context.Background()
	long := h.trigger(t, "long")
	h.untilRunning(t, long.ID)
	if _, err := h.d.SetQuiet(ctx, true); err != nil {
		t.Fatal(err)
	}
	for _, kind := range []string{"api", "web", "webhook", "scan", "after", "cron"} {
		b, err := h.d.Trigger(ctx, TriggerRequest{Job: "ci", Kind: kind, By: "test"})
		if err != nil {
			t.Fatalf("a %s trigger while long runs: %v", kind, err)
		}
		if b = h.wait(t, b.ID); b.Status != store.Success {
			t.Fatalf("the %s build ended %v while quiet waits on long", kind, b.Status)
		}
	}
	if !h.d.Quiet() || h.d.HoldsBack() {
		t.Fatalf("quiet %v, holds back %v: want quiet on, holding nothing back while long runs", h.d.Quiet(), h.d.HoldsBack())
	}
}

func TestQuietWaitsForTheBuildsItStartedAndStartsNoMoreOnceThoseFromBeforeItEnd(t *testing.T) {
	blockLong, openLong := gated(t)
	blockMid, openMid := gated(t)
	defer openMid()
	h := newHarness(t, map[string]string{
		"long": "name: long\nstages:\n  s: {run: '" + blockLong + "'}\n",
		"mid":  "name: mid\nstages:\n  s: {run: '" + blockMid + "'}\n",
		"ci":   "name: ci\nstages:\n  s: {run: 'true'}\n",
	})
	ctx := context.Background()
	long := h.trigger(t, "long")
	h.untilRunning(t, long.ID)
	if _, err := h.d.SetQuiet(ctx, true); err != nil {
		t.Fatal(err)
	}
	mid := h.trigger(t, "mid")
	h.untilRunning(t, mid.ID)
	openLong()
	if b := h.wait(t, long.ID); b.Status != store.Success {
		t.Fatalf("long ended %v", b.Status)
	}
	if !h.d.HoldsBack() {
		t.Fatal("quiet holds nothing back once only a build it started runs")
	}
	if _, err := h.d.Trigger(ctx, TriggerRequest{Job: "ci", Kind: "api", By: "test"}); !errors.Is(err, ErrQuiet) {
		t.Fatalf("a trigger once long ended: %v, want ErrQuiet", err)
	}
	if st, err := h.d.QuietState(ctx); err != nil || st.Running != 1 || st.Idle() {
		t.Fatalf("%+v %v: quiet waits for mid, which it started", st, err)
	}
	openMid()
	h.wait(t, mid.ID)
	if st, err := h.d.QuietState(ctx); err != nil || !st.Idle() {
		t.Fatalf("%+v %v, want idle", st, err)
	}
}

func TestABuildStartedInAnEarlierQuietHoldsTheNextOneOpen(t *testing.T) {
	blockLong, openLong := gated(t)
	blockMid, openMid := gated(t)
	defer openLong()
	defer openMid()
	h := newHarness(t, map[string]string{
		"long": "name: long\nstages:\n  s: {run: '" + blockLong + "'}\n",
		"mid":  "name: mid\nstages:\n  s: {run: '" + blockMid + "'}\n",
		"ci":   "name: ci\nstages:\n  s: {run: 'true'}\n",
	})
	ctx := context.Background()
	long := h.trigger(t, "long")
	h.untilRunning(t, long.ID)
	if _, err := h.d.SetQuiet(ctx, true); err != nil {
		t.Fatal(err)
	}
	mid := h.trigger(t, "mid")
	h.untilRunning(t, mid.ID)
	if _, err := h.d.SetQuiet(ctx, false); err != nil {
		t.Fatal(err)
	}
	openLong()
	h.wait(t, long.ID)
	if _, err := h.d.SetQuiet(ctx, true); err != nil {
		t.Fatal(err)
	}
	b, err := h.d.Trigger(ctx, TriggerRequest{Job: "ci", Kind: "api", By: "test"})
	if err != nil {
		t.Fatalf("mid ran before this quiet, so it holds it open: %v", err)
	}
	if b = h.wait(t, b.ID); b.Status != store.Success {
		t.Fatalf("ci ended %v", b.Status)
	}
}

func TestTheEndOfQuietStartsAHeldBuildAtOnce(t *testing.T) {
	rescan = time.Hour
	t.Cleanup(func() { rescan = time.Second })
	h := newHarness(t, map[string]string{"a": "name: a\nstages:\n  s: {run: 'true'}\n"})
	ctx := context.Background()
	if _, err := h.d.SetQuiet(ctx, true); err != nil {
		t.Fatal(err)
	}
	b := &store.Build{Job: "a", Status: store.Queued, Trigger: "api", StartedBy: "test", ConfigHash: h.d.Snapshot().Hash}
	if err := h.st.CreateBuild(ctx, b); err != nil {
		t.Fatal(err)
	}
	h.d.schedule(ctx)
	if got, _ := h.st.Build(ctx, b.ID); got.Status != store.Queued {
		t.Fatalf("#%d is %v while quiet", got.Number, got.Status)
	}
	if _, err := h.d.SetQuiet(ctx, false); err != nil {
		t.Fatal(err)
	}
	if got := h.wait(t, b.ID); got.Status != store.Success {
		t.Fatalf("#%d ended %v", got.Number, got.Status)
	}
}

func TestQuietStillEndsAQueuedBuildWhoseJobIsGone(t *testing.T) {
	block, open := gated(t)
	defer open()
	h := newHarness(t, map[string]string{"a": "name: a\nstages:\n  s: {run: '" + block + "'}\n"})
	ctx := context.Background()
	first := h.trigger(t, "a")
	h.untilRunning(t, first.ID)
	second := h.trigger(t, "a")
	if _, err := h.d.SetQuiet(ctx, true); err != nil {
		t.Fatal(err)
	}
	h.d.SetSnapshot(&config.Snapshot{Jobs: map[string]*config.Job{}})
	h.d.schedule(ctx)
	if b, _ := h.st.Build(ctx, second.ID); b.Status != store.Failed {
		t.Fatalf("#%d is %v, want failed: quiet holds only builds that may start", b.Number, b.Status)
	}
}

func TestACronFireRefusedDuringQuietRunsOnceWhenItEnds(t *testing.T) {
	h := newHarness(t, map[string]string{"c": "name: c\ntriggers: {cron: '* * * * *'}\nstages:\n  s: {run: 'true'}\n"})
	ctx := context.Background()
	if _, err := h.d.SetQuiet(ctx, true); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	for i := range 3 {
		h.d.Tick(ctx, now.Add(time.Duration(i)*time.Minute))
	}
	if builds, _ := h.st.BuildsWithStatus(ctx, store.Queued, store.Running, store.Success); len(builds) != 0 {
		t.Fatalf("%d builds during quiet", len(builds))
	}
	if _, err := h.d.SetQuiet(ctx, false); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the kept fire ran", func() bool {
		builds, _ := h.st.BuildsWithStatus(ctx, store.Success)
		return len(builds) == 1 && builds[0].Trigger == "cron"
	})
	h.d.schedule(ctx)
	if builds, _ := h.st.BuildsWithStatus(ctx, store.Queued, store.Running, store.Success); len(builds) != 1 {
		t.Fatalf("%d builds, want the one", len(builds))
	}
	for _, on := range []bool{false, true, true, false} {
		if _, err := h.d.SetQuiet(ctx, on); err != nil {
			t.Fatal(err)
		}
	}
	if h.d.Quiet() {
		t.Fatal("still quiet")
	}
}

func upAndDown(block string) map[string]string {
	return map[string]string{
		"up":   "name: up\nstages:\n  s: {run: '" + block + "'}\n",
		"down": "name: down\ntriggers: {after: [up]}\nstages:\n  s: {run: 'echo from=$KIPP_UPSTREAM_BUILD'}\n",
	}
}

func (h *harness) endUpstreamDuringQuiet(t *testing.T, open func()) *store.Build {
	t.Helper()
	ctx := context.Background()
	up := h.trigger(t, "up")
	h.untilRunning(t, up.ID)
	if _, err := h.d.SetQuiet(ctx, true); err != nil {
		t.Fatal(err)
	}
	open()
	if b := h.wait(t, up.ID); b.Status != store.Success {
		t.Fatalf("up ended %v", b.Status)
	}
	if downs, _ := h.st.Builds(ctx, "down", 5); len(downs) != 0 {
		t.Fatalf("down was queued while quiet: %+v", downs)
	}
	return up
}

func (h *harness) downAfter(t *testing.T, up *store.Build) {
	t.Helper()
	var downs []*store.Build
	eventually(t, "down was triggered", func() bool {
		downs, _ = h.st.Builds(context.Background(), "down", 5)
		return len(downs) > 0
	})
	if len(downs) != 1 {
		t.Fatalf("%d builds of down, want one", len(downs))
	}
	down := h.wait(t, downs[0].ID)
	want := fmt.Sprintf("up#%d", up.Number)
	if down.Status != store.Success || down.Trigger != "after" || down.TriggerDetail != want || down.UpstreamStatus != store.Success {
		t.Fatalf("down %+v, want a green after trigger from %s", down, want)
	}
	if !strings.Contains(h.log(t, down, "s"), "from="+want) {
		t.Fatalf("down's log %q", h.log(t, down, "s"))
	}
}

func TestAnAfterTriggerRefusedDuringQuietRunsAfterTheRestart(t *testing.T) {
	block, open := gated(t)
	h := newHarness(t, upAndDown(block))
	up := h.endUpstreamDuringQuiet(t, open)
	h2, _ := h.restart(t)
	h2.downAfter(t, up)
	if pending, err := h2.st.PendingAfters(context.Background()); err != nil || len(pending) != 0 {
		t.Fatalf("still kept %+v %v", pending, err)
	}
}

func TestAnAfterTriggerRefusedDuringQuietRunsOnceWhenItEnds(t *testing.T) {
	block, open := gated(t)
	h := newHarness(t, upAndDown(block))
	ctx := context.Background()
	up := h.endUpstreamDuringQuiet(t, open)
	if _, err := h.d.SetQuiet(ctx, false); err != nil {
		t.Fatal(err)
	}
	h.downAfter(t, up)
	h.d.TriggerKeptAfters(ctx)
	if downs, _ := h.st.Builds(ctx, "down", 5); len(downs) != 1 {
		t.Fatalf("%d builds of down, want the one", len(downs))
	}
}

func TestAKeptAfterTriggerStaysKeptWhileTheServerIsQuietAgain(t *testing.T) {
	block, open := gated(t)
	h := newHarness(t, upAndDown(block))
	ctx := context.Background()
	h.endUpstreamDuringQuiet(t, open)
	h.d.TriggerKeptAfters(ctx)
	if pending, err := h.st.PendingAfters(ctx); err != nil || len(pending) != 1 || pending[0].Job != "down" {
		t.Fatalf("kept %+v %v, want down still kept", pending, err)
	}
	if downs, _ := h.st.Builds(ctx, "down", 5); len(downs) != 0 {
		t.Fatalf("down was queued while quiet: %+v", downs)
	}
}

func TestACronFireRefusedDuringQuietRunsOnceAfterARestart(t *testing.T) {
	h := newHarness(t, map[string]string{"c": "name: c\ntriggers: {cron: '* * * * *'}\nstages:\n  s: {run: 'true'}\n"})
	ctx := context.Background()
	if _, err := h.d.SetQuiet(ctx, true); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	for i := range 3 {
		h.d.Tick(ctx, now.Add(time.Duration(i)*time.Minute))
	}
	again, _ := h.restart(t)
	eventually(t, "the kept fire ran", func() bool {
		builds, _ := h.st.BuildsWithStatus(ctx, store.Success)
		return len(builds) == 1 && builds[0].Trigger == "cron"
	})
	again.d.schedule(ctx)
	if builds, _ := h.st.BuildsWithStatus(ctx, store.Queued, store.Running, store.Success); len(builds) != 1 {
		t.Fatalf("%d builds, want the one", len(builds))
	}
	if kept, _ := h.st.PendingCrons(ctx); len(kept) != 0 {
		t.Fatalf("kept after running: %v", kept)
	}
}

type whileKeepingACron struct {
	context.Context
	do func()
}

func (c whileKeepingACron) Done() <-chan struct{} {
	pcs := make([]uintptr, 64)
	frames := runtime.CallersFrames(pcs[:runtime.Callers(2, pcs)])
	for {
		f, more := frames.Next()
		if strings.HasSuffix(f.Function, "(*Store).KeepCron") {
			c.do()
			break
		}
		if !more {
			break
		}
	}
	return c.Context.Done()
}

func TestTriggeringTheKeptCronFiresNeverWaitsForItselfWhenQuietEndsMeanwhile(t *testing.T) {
	h := newHarness(t, map[string]string{"c": "name: c\nstages:\n  s: {run: 'true'}\n"})
	ctx := context.Background()
	if _, err := h.d.SetQuiet(ctx, true); err != nil {
		t.Fatal(err)
	}
	if _, err := h.d.Trigger(ctx, TriggerRequest{Job: "c", Kind: "cron", By: "kipp"}); !errors.Is(err, ErrQuiet) {
		t.Fatalf("a cron fire while quiet: %v", err)
	}
	quietEnds := whileKeepingACron{ctx, func() {
		h.d.mu.Lock()
		h.d.quiet = time.Time{}
		h.d.mu.Unlock()
	}}
	returned := make(chan struct{})
	go func() { h.d.TriggerKeptCrons(quietEnds); close(returned) }()
	select {
	case <-returned:
	case <-time.After(waitfor.Safety):
		t.Fatal("TriggerKeptCrons waits for the lock it holds itself")
	}
	if _, err := h.d.SetQuiet(ctx, false); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the kept fire is built once", func() bool {
		builds, err := h.st.Builds(ctx, "c", 5)
		return err == nil && len(builds) == 1 && builds[0].Trigger == "cron"
	})
	if kept, _ := h.st.PendingCrons(ctx); len(kept) != 0 {
		t.Fatalf("still kept: %v", kept)
	}
}
