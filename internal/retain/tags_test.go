package retain

import (
	"context"
	"path/filepath"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/ndthuan/kipp/internal/config"
	"github.com/ndthuan/kipp/internal/store"
)

func tagsChild(t *testing.T, tags string) *config.Job {
	t.Helper()
	parent, err := config.ParseJob("site.yml", []byte("name: site\nkeep: {builds: 1}\nmultibranch: {repo: acme/site, tags: "+tags+"}\n"))
	if err != nil {
		t.Fatal(err)
	}
	return parent.Child(config.ChildRecord{Parent: "site", Key: config.TagsKey, Kind: config.KindTag, State: config.ChildLive})
}

func numbers(t *testing.T, st *store.Store) []int {
	t.Helper()
	left, err := st.Builds(context.Background(), "site.tags", 100)
	if err != nil {
		t.Fatal(err)
	}
	var out []int
	for _, b := range left {
		out = append(out, b.Number)
	}
	slices.Sort(out)
	return out
}

func keptBy(t *testing.T, st *store.Store, number int, by string, now time.Time) {
	t.Helper()
	b, err := st.BuildByNumber(context.Background(), "site.tags", number)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.KeepBuild(context.Background(), b.ID, by, now); err != nil {
		t.Fatal(err)
	}
}

func TestTagsKeepKeepsTheNewestEndedTagBuildsAndRemovesTheRestPastItsDays(t *testing.T) {
	st, logs := openStore(t)
	ctx := context.Background()
	now := time.Now()
	seedEvery(t, st, logs, "site.tags", 6, now, 23*time.Hour)
	keptBy(t, st, 1, "ada", now)
	keptBy(t, st, 2, "kipp", now)
	keptBy(t, st, 6, "kipp", now)
	running := &store.Build{Job: "site.tags", Status: store.Running, Trigger: "webhook", QueuedAt: now}
	if err := st.CreateBuild(ctx, running); err != nil {
		t.Fatal(err)
	}
	job := tagsChild(t, "{include: [\"v*\"], keep: {builds: 2, days: 3}}")
	if err := Job(ctx, st, job, logs, now); err != nil {
		t.Fatal(err)
	}
	if got, want := numbers(t, st), []int{1, 4, 5, 6, 7}; !slices.Equal(got, want) {
		t.Fatalf("left %v, want %v: the newest 2 ended, those within 3 days, the one kept by hand and the running one", got, want)
	}
	if exists(filepath.Join(logs, "site.tags", "2")) || !exists(filepath.Join(logs, "site.tags", "4", "s.log")) {
		t.Fatal("a removed tag build kept its logs, or a kept one lost them")
	}
	six, _ := st.BuildByNumber(ctx, "site.tags", 6)
	one, _ := st.BuildByNumber(ctx, "site.tags", 1)
	if six.KeptAt != nil || one.KeptAt == nil || one.KeptBy != "ada" {
		t.Fatalf("kept: #6 by %q, #1 by %q; kipp's own keep should be gone and a user's stay", six.KeptBy, one.KeptBy)
	}
}

func TestTagsKeepWithZeroDaysLeavesTheNewestAloneAndTheParentsKeepDoesNotHold(t *testing.T) {
	st, logs := openStore(t)
	ctx := context.Background()
	now := time.Now()
	seedEvery(t, st, logs, "site.tags", 5, now, time.Minute)
	seedAs(t, st, logs, "site.tags", 1, now, time.Second, store.Failed)
	if err := Job(ctx, st, tagsChild(t, "{keep: {builds: 3, days: 0}}"), logs, now); err != nil {
		t.Fatal(err)
	}
	if got, want := numbers(t, st), []int{4, 5, 6}; !slices.Equal(got, want) {
		t.Fatalf("left %v, want %v", got, want)
	}
}

func TestTagsKeepArtifactsDaysTakesTheArtifactsAndLeavesTheBuildAndItsLog(t *testing.T) {
	st, logs := openStore(t)
	ctx := context.Background()
	now := time.Now()
	arts := ArtifactsDir(logs)
	seed(t, st, logs, "site.tags", 4, now)
	builds, _ := st.Builds(ctx, "site.tags", 10)
	for _, b := range builds {
		keepFile(t, st, arts, b, 8)
	}
	keptBy(t, st, 1, "ada", now)
	if err := Job(ctx, st, tagsChild(t, "{keep: {builds: 1, artifacts_days: 1}}"), logs, now); err != nil {
		t.Fatal(err)
	}
	if got, want := numbers(t, st), []int{1, 2, 3, 4}; !slices.Equal(got, want) {
		t.Fatalf("left %v, want every build: with no days a tag build stays", got)
	}
	for n, want := range map[int]bool{1: true, 2: false, 3: false, 4: true} {
		b, _ := st.BuildByNumber(ctx, "site.tags", n)
		rows, _ := st.Artifacts(ctx, b.ID)
		has := exists(filepath.Join(arts, "site.tags", strconv.Itoa(b.Number), "s", "out.bin"))
		if has != want || (len(rows) == 1) != want {
			t.Errorf("#%d: artifacts on disk %v, rows %d, want %v", n, has, len(rows), want)
		}
		if !exists(filepath.Join(logs, "site.tags", strconv.Itoa(b.Number), "s.log")) {
			t.Errorf("#%d lost its log", n)
		}
	}
	audit, err := st.AuditBefore(ctx, 0, 10)
	if err != nil {
		t.Fatal(err)
	}
	removed := 0
	for _, a := range audit {
		if a.Action == "artifacts.remove" && a.Actor == "kipp" {
			removed++
		}
	}
	if removed != 2 {
		t.Fatalf("%d audit rows of removed artifacts, want 2: %+v", removed, audit)
	}
}

func TestATagsChildWithNoTagsKeepKeepsWhatKippKeptUnderTheParentsKeep(t *testing.T) {
	st, logs := openStore(t)
	ctx := context.Background()
	now := time.Now()
	seed(t, st, logs, "site.tags", 3, now)
	keptBy(t, st, 1, "kipp", now)
	if err := Job(ctx, st, tagsChild(t, "[\"v*\"]"), logs, now); err != nil {
		t.Fatal(err)
	}
	if got, want := numbers(t, st), []int{1, 3}; !slices.Equal(got, want) {
		t.Fatalf("left %v, want %v", got, want)
	}
}

func TestTheSweepHoldsTheTagsChildToTagsKeep(t *testing.T) {
	st, logs := openStore(t)
	ctx := context.Background()
	now := time.Now()
	seed(t, st, logs, "site.tags", 4, now)
	keptBy(t, st, 2, "kipp", now)
	job := tagsChild(t, "{keep: {builds: 1, days: 1}}")
	snap := &config.Snapshot{Jobs: map[string]*config.Job{job.Name: job}, Names: []string{job.Name}}
	if _, err := Sweep(ctx, st, snap, logs, now); err != nil {
		t.Fatal(err)
	}
	if got, want := numbers(t, st), []int{4}; !slices.Equal(got, want) {
		t.Fatalf("left %v, want %v", got, want)
	}
}
