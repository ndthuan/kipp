package mcp

import (
	"context"
	"testing"
	"time"

	"github.com/ndthuan/kipp/internal/store"
)

func TestAStagesDurationRunsFromItsPlacementAndAStageNeverPlacedHasNone(t *testing.T) {
	e := newEnv(t, nil)
	ctx := context.Background()
	left := time.Date(2026, 3, 1, 9, 0, 0, 0, time.UTC)
	placed, ended := left.Add(10*time.Minute), left.Add(12*time.Minute)
	b := &store.Build{Job: "smoke", Status: store.Running, Trigger: "cli", QueuedAt: left.Add(-time.Minute)}
	mustDo(t, e.st.CreateBuild(ctx, b))
	mustDo(t, e.st.PutStages(ctx, b.ID, []string{"ran", "waited"}, nil))
	mustDo(t, e.st.SetBuildStatus(ctx, b.ID, store.Running, left))
	for _, s := range []string{"ran", "waited"} {
		mustDo(t, e.st.SetStage(ctx, b.ID, s, store.StageRunning, nil, left))
	}
	mustDo(t, e.st.PlaceStage(ctx, b.ID, "ran", placed))
	mustDo(t, e.st.SetStage(ctx, b.ID, "ran", store.StageSuccess, new(0), ended))
	mustDo(t, e.st.SetStage(ctx, b.ID, "waited", store.StageCancelled, nil, ended))
	mustDo(t, e.st.SetBuildStatus(ctx, b.ID, store.Cancelled, ended))
	var got getBuildOut
	ok(t, e.session(t, e.admin), "get_build", map[string]any{"job": "smoke", "number": b.Number}, &got)
	if got.StartedAt != placed.Format(time.RFC3339) {
		t.Fatalf("the build started %q, want its placement %v", got.StartedAt, placed)
	}
	byName := map[string]stageOut{}
	for _, st := range got.Stages {
		byName[st.Name] = st
	}
	if r := byName["ran"]; r.DurationSeconds == nil || *r.DurationSeconds != 120 {
		t.Fatalf("the stage placed 2m before it ended reads %+v", r)
	}
	if w := byName["waited"]; w.DurationSeconds != nil || w.StartedAt != "" {
		t.Fatalf("a stage never placed reads %+v", w)
	}
}

func mustDo(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
