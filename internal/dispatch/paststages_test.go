package dispatch

import (
	"context"
	"errors"
	"io"
	"testing"

	"github.com/ndthuan/kipp/internal/store"
)

func (h *harness) scheduleWhileSettling() {
	h.d.settling = func() { h.d.schedule(context.Background()) }
}

func (h *harness) assertHeldByQuiet(t *testing.T, id int64) {
	t.Helper()
	q := h.queue(t)
	for _, w := range q.Queued {
		if w.Build.ID == id {
			if w.Waiting != WaitQuiet {
				t.Fatalf("build %d waits for %q, want quiet", id, w.Waiting)
			}
			return
		}
	}
	t.Fatalf("build %d left the queue while quiet held it: %s", id, h.build(t, id).Status)
}

func TestTheLastStageOfABuildFromBeforeQuietFreesNoExecutorForAQueuedBuild(t *testing.T) {
	block, open := gated(t)
	h := newHarness(t, map[string]string{
		"a": "name: a\nstages:\n  s: {run: '" + block + "'}\n",
		"b": "name: b\nstages:\n  s: {run: 'true'}\n",
	}, func(o *Options) { o.Executors = 1 })
	h.scheduleWhileSettling()
	first := h.trigger(t, "a")
	h.untilOnlyStageRuns(t, "s")
	queued := h.trigger(t, "b")
	if _, err := h.d.SetQuiet(context.Background(), true); err != nil {
		t.Fatal(err)
	}
	open()
	h.wait(t, first.ID)
	h.assertHeldByQuiet(t, queued.ID)
}

func TestTheLastStageOfABuildFromBeforeQuietFreesNoLockForAQueuedBuild(t *testing.T) {
	block, open := gated(t)
	h := newHarness(t, map[string]string{
		"a": "name: a\nstages:\n  s: {run: '" + block + "', locks: [x]}\n",
		"b": "name: b\nlocks: [x]\nstages:\n  s: {run: 'true'}\n",
	})
	h.scheduleWhileSettling()
	first := h.trigger(t, "a")
	h.untilOnlyStageRuns(t, "s")
	queued := h.trigger(t, "b")
	h.queueUntil(t, "b waits for the lock", func(q *Queue) bool {
		return len(q.Queued) == 1 && q.Queued[0].Waiting == WaitLock
	})
	if _, err := h.d.SetQuiet(context.Background(), true); err != nil {
		t.Fatal(err)
	}
	open()
	h.wait(t, first.ID)
	h.assertHeldByQuiet(t, queued.ID)
}

func TestAFailedPrepareOfABuildFromBeforeQuietFreesNoExecutorForAQueuedBuild(t *testing.T) {
	cloning, fail := make(chan struct{}), make(chan struct{})
	h := newHarness(t, map[string]string{
		"a": "name: a\nsource: {repo: o/r, ref: main, path: kipp.yml}\n",
		"b": "name: b\nstages:\n  s: {run: 'true'}\n",
	}, func(o *Options) {
		o.Executors = 1
		o.Clone = func(context.Context, string, string, string, io.Writer) error {
			close(cloning)
			<-fail
			return errors.New("no such repository")
		}
	})
	h.scheduleWhileSettling()
	first := h.trigger(t, "a")
	<-cloning
	queued := h.trigger(t, "b")
	if _, err := h.d.SetQuiet(context.Background(), true); err != nil {
		t.Fatal(err)
	}
	close(fail)
	if b := h.wait(t, first.ID); b.Status != store.Failed {
		t.Fatalf("a: %s, want failed in prepare", b.Status)
	}
	h.assertHeldByQuiet(t, queued.ID)
}
