package store

import (
	"errors"
	"testing"
	"time"
)

func TestBuildsThatHaveNotEndedAreNotAmongTheNewestKept(t *testing.T) {
	s := open(t)
	now := time.Date(2026, 10, 10, 0, 0, 0, 0, time.UTC)
	var ended []int64
	for i := range 3 {
		b := &Build{Job: "a", Status: Success, Trigger: "cli", QueuedAt: now.AddDate(0, 0, -10+i)}
		must(t, s.CreateBuild(ctx, b))
		ended = append(ended, b.ID)
	}
	for range 2 {
		must(t, s.CreateBuild(ctx, &Build{Job: "a", Status: Queued, Trigger: "cli", QueuedAt: now}))
	}
	old, err := s.OldBuilds(ctx, "a", 2, 0, now)
	must(t, err)
	if len(old) != 1 || old[0] != ended[0] {
		t.Fatalf("old builds = %v, want only %d: two queued builds took the place of the two newest ended ones", old, ended[0])
	}
}

func TestAHashIsRenewedOnlyWhileThePasswordIsTheOneItWasMadeFrom(t *testing.T) {
	s := open(t)
	u, err := s.CreateUser(ctx, "ann", "old-hash", false)
	must(t, err)
	must(t, s.ResetPassword(ctx, u.ID, "reset-hash"))
	must(t, s.SetUserHash(ctx, u.ID, "old-hash", "old-password-hashed-again"))
	got, err := s.UserByName(ctx, "ann")
	must(t, err)
	if got.Hash != "reset-hash" {
		t.Fatalf("hash = %q: a renewal undid a reset made meanwhile", got.Hash)
	}
	must(t, s.SetUserHash(ctx, u.ID, "reset-hash", "renewed"))
	if got, err = s.UserByName(ctx, "ann"); err != nil || got.Hash != "renewed" {
		t.Fatalf("hash = %q, %v", got.Hash, err)
	}
}

func TestASecondUserOfANameIsRefusedAsTaken(t *testing.T) {
	s := open(t)
	_, err := s.CreateUser(ctx, "ann", "h", false)
	must(t, err)
	if _, err := s.CreateUser(ctx, "ann", "h2", true); !errors.Is(err, ErrNameTaken) {
		t.Fatalf("err = %v, want ErrNameTaken", err)
	}
}

func TestAddingARunnerOrAnEngineNeverReplacesOneOfThatName(t *testing.T) {
	s := open(t)
	must(t, s.AddRunner(ctx, Runner{Name: "mac", Executors: 1, Enabled: true, TokenHash: "first"}))
	if err := s.AddRunner(ctx, Runner{Name: "mac", Executors: 2, Enabled: true, TokenHash: "second"}); !errors.Is(err, ErrNameTaken) {
		t.Fatalf("err = %v, want ErrNameTaken", err)
	}
	if a, err := s.Runner(ctx, "mac"); err != nil || a.TokenHash != "first" {
		t.Fatalf("runner = %+v, %v", a, err)
	}
	must(t, s.AddEngine(ctx, Engine{Name: "box", Kind: "docker", URL: "unix:///a", Max: 1, Enabled: true}))
	if err := s.AddEngine(ctx, Engine{Name: "box", Kind: "docker", URL: "unix:///b", Max: 1, Enabled: true}); !errors.Is(err, ErrNameTaken) {
		t.Fatalf("err = %v, want ErrNameTaken", err)
	}
	if e, err := s.Engine(ctx, "box"); err != nil || e.URL != "unix:///a" {
		t.Fatalf("engine = %+v, %v", e, err)
	}
}

func TestAnEditOfARunnerKeepsTheTokenSetMeanwhileAndDoesNotBringBackARemovedOne(t *testing.T) {
	s := open(t)
	must(t, s.AddRunner(ctx, Runner{Name: "mac", Executors: 1, Enabled: true, TokenHash: "old"}))
	stale, err := s.Runner(ctx, "mac")
	must(t, err)
	must(t, s.SetRunnerToken(ctx, "mac", "new"))
	stale.Executors, stale.Name = 4, "mini"
	must(t, s.UpdateRunner(ctx, *stale))
	got, err := s.Runner(ctx, "mini")
	must(t, err)
	if got.TokenHash != "new" || got.Executors != 4 || got.ID != stale.ID {
		t.Fatalf("runner = %+v", got)
	}
	must(t, s.AddRunner(ctx, Runner{Name: "other", Executors: 1, Enabled: true, TokenHash: "t"}))
	got.Name = "other"
	if err := s.UpdateRunner(ctx, *got); !errors.Is(err, ErrNameTaken) {
		t.Fatalf("err = %v, want ErrNameTaken", err)
	}
	got.Name = "mini"
	must(t, s.DeleteRunner(ctx, "mini"))
	if err := s.UpdateRunner(ctx, *got); !errors.Is(err, ErrNotFound) {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
	if err := s.SetRunnerToken(ctx, "mini", "x"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
}

func TestAnEditOfAnEngineDoesNotBringBackARemovedOne(t *testing.T) {
	s := open(t)
	e := Engine{Name: "box", Kind: "docker", URL: "unix:///a", Max: 1, Enabled: true}
	must(t, s.AddEngine(ctx, e))
	e.Max = 3
	must(t, s.UpdateEngine(ctx, e))
	if got, err := s.Engine(ctx, "box"); err != nil || got.Max != 3 {
		t.Fatalf("engine = %+v, %v", got, err)
	}
	must(t, s.DeleteEngine(ctx, "box"))
	if err := s.UpdateEngine(ctx, e); !errors.Is(err, ErrNotFound) {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
}
