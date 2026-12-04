package api

import (
	"context"
	"encoding/json"
	"strconv"
	"testing"
	"time"

	"github.com/ndthuan/kipp/internal/store"
)

type stampsAnswer struct {
	StartedAt *time.Time `json:"started_at"`
	Stages    []struct {
		Name      string     `json:"name"`
		Status    string     `json:"status"`
		StartedAt *time.Time `json:"started_at"`
	} `json:"stages"`
}

func (e *env) stamps(t *testing.T, id int64) stampsAnswer {
	t.Helper()
	text, _ := e.call(t, 200, e.admin, "GET", "/api/v1/builds/"+strconv.FormatInt(id, 10), "")
	var a stampsAnswer
	if err := json.Unmarshal([]byte(text), &a); err != nil {
		t.Fatalf("%v: %s", err, text)
	}
	return a
}

func TestABuildsAndItsStagesStartedAtAreTheirPlacementsAndNullUntilThen(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	left := time.Date(2026, 3, 1, 9, 0, 0, 0, time.UTC)
	b := &store.Build{Job: "smoke", Status: store.Running, Trigger: "cli", QueuedAt: left.Add(-time.Minute)}
	must(t, e.st.CreateBuild(ctx, b))
	must(t, e.st.PutStages(ctx, b.ID, []string{"one", "two"}, nil))
	must(t, e.st.SetBuildStatus(ctx, b.ID, store.Running, left))
	for _, s := range []string{"one", "two"} {
		must(t, e.st.SetStage(ctx, b.ID, s, store.StageRunning, nil, left))
	}
	a := e.stamps(t, b.ID)
	if a.StartedAt != nil || a.Stages[0].StartedAt != nil || a.Stages[1].StartedAt != nil {
		t.Fatalf("a build whose stages wait to be placed reads started: %+v", a)
	}
	placed := left.Add(7 * time.Minute)
	must(t, e.st.PlaceStage(ctx, b.ID, "one", placed))
	a = e.stamps(t, b.ID)
	if a.StartedAt == nil || !a.StartedAt.Equal(placed) || a.Stages[0].StartedAt == nil || !a.Stages[0].StartedAt.Equal(placed) ||
		a.Stages[1].Status != "running" || a.Stages[1].StartedAt != nil {
		t.Fatalf("want the build and stage one started at %v and stage two not yet: %+v", placed, a)
	}
}
