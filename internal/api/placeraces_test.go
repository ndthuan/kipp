package api

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/ndthuan/kipp/internal/auth"
	"github.com/ndthuan/kipp/internal/store"
)

const adders = 8

func together(n int, f func(i int)) {
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := range n {
		wg.Go(func() {
			<-start
			f(i)
		})
	}
	close(start)
	wg.Wait()
}

func TestOfAddsOfOneRunnerNameOneWinsAndItsTokenStillWorks(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	admin := e.person(t, "boss", true)
	e.sudo(t, admin)
	tokens, errs := make([]string, adders), make([]error, adders)
	together(adders, func(i int) {
		tokens[i], errs[i] = e.api.svc.AddRunner(ctx, admin.u, admin.sess, "box", []string{"linux"}, i+1)
	})
	won := -1
	for i, err := range errs {
		switch {
		case err == nil && won >= 0:
			t.Fatalf("adds %d and %d of the same name were both taken", won, i)
		case err == nil:
			won = i
		case !errors.Is(err, ErrConflict):
			t.Fatalf("add %d: %v, want a conflict", i, err)
		}
	}
	if won < 0 {
		t.Fatal("no add was taken")
	}
	a, err := e.st.RunnerByTokenHash(ctx, auth.HashToken(tokens[won]))
	if err != nil || a.Name != "box" || a.Executors != won+1 {
		t.Fatalf("the runner that was added is not as its add left it: %+v, %v", a, err)
	}
}

func TestOfAddsOfOneEngineNameOneWinsAndStaysAsItWas(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	admin := e.person(t, "boss", true)
	e.sudo(t, admin)
	errs := make([]error, adders)
	together(adders, func(i int) {
		errs[i] = e.api.svc.AddEngine(ctx, admin.u, admin.sess, store.Engine{Name: "mac", URL: "unix:///var/run/docker.sock", Labels: []string{"linux"}, Max: i + 1})
	})
	won := -1
	for i, err := range errs {
		switch {
		case err == nil && won >= 0:
			t.Fatalf("adds %d and %d of the same name were both taken", won, i)
		case err == nil:
			won = i
		case !errors.Is(err, ErrConflict):
			t.Fatalf("add %d: %v, want a conflict", i, err)
		}
	}
	got, err := e.st.Engine(ctx, "mac")
	if err != nil || won < 0 || got.Max != won+1 {
		t.Fatalf("the engine that was added is not as its add left it: %+v, %v, add %d", got, err, won)
	}
}

func TestAnEditOfARunnerKeepsATokenSetMeanwhile(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	must(t, e.st.AddRunner(ctx, store.Runner{Name: "box", Labels: []string{"linux"}, Executors: 1, Enabled: true, TokenHash: "old"}))
	two := 2
	a, err := editedRunner(ctx, e.st, "box", RunnerEdit{Name: "crate", Executors: &two})
	must(t, err)
	must(t, e.st.SetRunnerToken(ctx, "box", "new"))
	must(t, keepRunner(ctx, e.st, a))
	got, err := e.st.Runner(ctx, "crate")
	must(t, err)
	if got.TokenHash != "new" || got.Executors != 2 {
		t.Fatalf("token %q, executors %d: want the token set meanwhile and the edit", got.TokenHash, got.Executors)
	}
}

func TestAnEditOfARunnerRemovedMeanwhileIsNotFoundAndDoesNotBringItBack(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	must(t, e.st.AddRunner(ctx, store.Runner{Name: "box", Labels: []string{"linux"}, Executors: 1, Enabled: true, TokenHash: "old"}))
	two := 2
	a, err := editedRunner(ctx, e.st, "box", RunnerEdit{Executors: &two})
	must(t, err)
	must(t, e.st.DeleteRunner(ctx, "box"))
	is(t, "the edit", keepRunner(ctx, e.st, a), ErrNotFound)
	if _, err := e.st.Runner(ctx, "box"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("the removed runner is back: %v", err)
	}
}

func TestAnEditOfARunnerToAnotherRunnersNameIsAConflictAndChangesNeither(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	must(t, e.st.AddRunner(ctx, store.Runner{Name: "box", Labels: []string{"linux"}, Executors: 1, Enabled: true, TokenHash: "h1"}))
	must(t, e.st.AddRunner(ctx, store.Runner{Name: "crate", Labels: []string{"linux"}, Executors: 3, Enabled: true, TokenHash: "h2"}))
	two := 2
	_, err := EditRunner(ctx, e.st, "box", RunnerEdit{Name: "crate", Executors: &two})
	is(t, "the edit", err, ErrConflict)
	box, err := e.st.Runner(ctx, "box")
	must(t, err)
	crate, err := e.st.Runner(ctx, "crate")
	must(t, err)
	if box.Executors != 1 || crate.Executors != 3 || crate.TokenHash != "h2" {
		t.Fatalf("box %+v, crate %+v", box, crate)
	}
}

func TestAnEditOfAnEngineRemovedMeanwhileIsNotFoundAndDoesNotBringItBack(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	must(t, e.st.AddEngine(ctx, store.Engine{Name: "mac", Kind: "docker", URL: "unix:///var/run/docker.sock", Labels: []string{"linux"}, Max: 1, Enabled: true}))
	two := 2
	eng, err := editedEngine(ctx, e.st, "mac", EngineEdit{Max: &two})
	must(t, err)
	must(t, e.st.DeleteEngine(ctx, "mac"))
	is(t, "the edit", keepEngine(ctx, e.st, eng), ErrNotFound)
	if _, err := e.st.Engine(ctx, "mac"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("the removed engine is back: %v", err)
	}
}

func TestANewTokenLeavesAnEditMadeMeanwhileAndIsNotFoundForARunnerThatIsGone(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	must(t, e.st.AddRunner(ctx, store.Runner{Name: "box", Labels: []string{"linux"}, Executors: 1, Enabled: true, TokenHash: "old"}))
	a, err := e.st.Runner(ctx, "box")
	must(t, err)
	a.Executors = 4
	must(t, e.st.UpdateRunner(ctx, *a))
	must(t, keepToken(ctx, e.st, "box", "new"))
	got, err := e.st.Runner(ctx, "box")
	must(t, err)
	if got.TokenHash != "new" || got.Executors != 4 {
		t.Fatalf("token %q, executors %d: want the new token and the edit made meanwhile", got.TokenHash, got.Executors)
	}
	must(t, e.st.DeleteRunner(ctx, "box"))
	is(t, "a token for a runner that is gone", keepToken(ctx, e.st, "box", "newer"), ErrNotFound)
	if _, err := e.st.Runner(ctx, "box"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("the removed runner is back: %v", err)
	}
}

func TestOfAddsOfOneUserNameOneWinsAndTheRestAreConflicts(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	admin := e.person(t, "boss", true)
	e.sudo(t, admin)
	errs := make([]error, adders)
	together(adders, func(i int) {
		_, errs[i] = e.api.svc.AddUser(ctx, admin.u, admin.sess, "newcomer", false)
	})
	won := 0
	for i, err := range errs {
		switch {
		case err == nil:
			won++
		case !errors.Is(err, ErrConflict):
			t.Fatalf("add %d: %v, want a conflict", i, err)
		}
	}
	eq(t, "adds taken", won, 1)
}
