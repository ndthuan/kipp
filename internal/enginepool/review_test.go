package enginepool

import (
	"context"
	"slices"
	"sync"
	"testing"

	"github.com/ndthuan/kipp/internal/engine/docker"
	"github.com/ndthuan/kipp/internal/store"
)

const engineKey = "/home/kipp/.ssh/id_engine"

func (f *fixture) record(enabled bool) *store.Engine {
	return &store.Engine{Name: "fake", Kind: "docker", URL: f.engine.URL(), Labels: []string{"linux"}, Max: 2, Enabled: enabled, SSHKey: engineKey}
}

func (f *fixture) hungUp() bool {
	f.pool.mu.Lock()
	defer f.pool.mu.Unlock()
	en := f.pool.engines["fake"]
	return en == nil || en.client == nil
}

func (f *fixture) left() int { return len(f.engine.Containers()) }

func TestAnEngineRemovedWhileABuildRunsOnItIsDialledWithItsKeyToEndTheBuild(t *testing.T) {
	var mu sync.Mutex
	var keys []string
	f := newFixture(t, 2, func(o *Options) {
		o.Dial = func(ctx context.Context, e *store.Engine) (*docker.Client, error) {
			mu.Lock()
			keys = append(keys, e.SSHKey)
			mu.Unlock()
			return docker.Dial(ctx, e.URL, docker.Options{})
		}
	})
	f.pool.SetEngines([]*store.Engine{f.record(true)})
	f.reachable()
	f.acquire(build(1), "golang:1.27")
	mu.Lock()
	keys = nil
	mu.Unlock()
	f.pool.SetEngines(nil)
	if cs := f.pool.Candidates(2, "golang:1.27"); len(cs) != 0 {
		t.Fatalf("a removed engine is offered to a stage: %+v", cs)
	}
	f.pool.mu.Lock()
	f.pool.engines["fake"].closeClient()
	f.pool.mu.Unlock()
	f.pool.EndBuild(context.Background(), 1)
	if n := f.left(); n != 0 {
		t.Fatalf("%d containers left on the removed engine", n)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(keys) == 0 || slices.Contains(keys, "") {
		t.Fatalf("the engine was dialled without its ssh key: %q", keys)
	}
}

func TestAnEngineThatIsRemovedIsForgottenOnceItsContainersAreGone(t *testing.T) {
	f := newFixture(t, 2)
	f.reachable()
	f.acquire(build(1), "golang:1.27")
	stray := f.engine.Add(map[string]string{LabelServer: "http://kipp.test", LabelBuild: "41"}, true)
	f.pool.SetEngines(nil)
	eventually(t, "the container no build runs is removed from the removed engine", func() bool {
		_, ok := f.engine.Containers()[stray]
		return !ok
	})
	if st := f.pool.Status(); len(st) != 1 || st[0].Enabled || len(st[0].Running) != 1 || f.left() != 1 {
		t.Fatalf("the engine went before its build's container: %+v, %d containers", st, f.left())
	}
	f.pool.EndBuild(context.Background(), 1)
	if n := f.left(); n != 0 {
		t.Fatalf("%d containers left on the removed engine", n)
	}
	eventually(t, "the removed engine is forgotten", func() bool { return len(f.pool.Status()) == 0 })
	if !f.hungUp() {
		t.Fatal("the removed engine's client is still open")
	}
}

func TestADisabledEngineIsSweptOfWhatNoBuildRunsAndThenHungUp(t *testing.T) {
	f := newFixture(t, 2)
	f.reachable()
	f.acquire(build(1), "golang:1.27")
	stray := f.engine.Add(map[string]string{LabelServer: "http://kipp.test", LabelBuild: "41"}, true)
	off := f.record(false)
	f.pool.SetEngines([]*store.Engine{off})
	eventually(t, "the container no build runs is removed from the disabled engine", func() bool {
		_, ok := f.engine.Containers()[stray]
		return !ok
	})
	if f.left() != 1 || f.hungUp() {
		t.Fatalf("%d containers, hung up %v: the running build's container must stay and stay reachable", f.left(), f.hungUp())
	}
	f.pool.EndBuild(context.Background(), 1)
	if n := f.left(); n != 0 {
		t.Fatalf("%d containers left on the disabled engine", n)
	}
	eventually(t, "the disabled engine's client is closed", f.hungUp)
	if st := f.pool.Status(); len(st) != 1 || st[0].Enabled {
		t.Fatalf("a disabled engine is still shown: %+v", st)
	}
}

func TestAnEngineAddedBackWhileItsContainersEndIsKept(t *testing.T) {
	f := newFixture(t, 2)
	f.reachable()
	f.acquire(build(1), "golang:1.27")
	f.pool.SetEngines(nil)
	f.pool.SetEngines([]*store.Engine{f.record(true)})
	f.pool.EndBuild(context.Background(), 1)
	f.reachable()
	f.acquire(build(2), "golang:1.27")
	if st := f.pool.Status(); len(st) != 1 || !st[0].Enabled || len(st[0].Running) != 1 {
		t.Fatalf("%+v", st)
	}
}
