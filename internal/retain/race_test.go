package retain

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

func TestABuildKeptAfterItWasListedSurvivesTheRemovalWithItsLogs(t *testing.T) {
	st, logs := openStore(t)
	ctx := context.Background()
	now := time.Now()
	seed(t, st, logs, "a", 3, now)
	ids, err := st.OldBuilds(ctx, "a", 1, 0, now)
	if err != nil || len(ids) != 2 {
		t.Fatalf("listed %v, %v; want the two oldest", ids, err)
	}
	kept := keepBuild(t, st, "a", 1, now)
	n, err := removeAll(ctx, st, "a", logs, ids)
	if err != nil || n != 1 {
		t.Fatalf("removed %d, %v; want the one build that is not kept", n, err)
	}
	if _, err := st.Build(ctx, kept.ID); err != nil {
		t.Fatalf("the build kept after it was listed was removed: %v", err)
	}
	if !exists(filepath.Join(logs, "a", "1")) {
		t.Fatal("the build kept after it was listed lost its logs")
	}
	if exists(filepath.Join(logs, "a", "2")) {
		t.Fatal("the build that was not kept still has its logs")
	}
}
