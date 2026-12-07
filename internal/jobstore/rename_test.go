package jobstore

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/ndthuan/kipp/internal/config"
	"github.com/ndthuan/kipp/internal/store"
)

func TestARenameInFilesModeRenamesTheJobFileAndKeepsItsVersions(t *testing.T) {
	f := newFixture(t, Files, map[string]string{"site.yml": jobText("site", "echo one")})
	if _, err := f.jobs.Replace(ctx, "site", []byte(jobText("site", "echo two")), f.etag("site"), byAPI); err != nil {
		t.Fatal(err)
	}
	if _, err := f.jobs.Rename(ctx, "site", "web", f.etag("site"), byAPI, &store.Rename{}); err != nil {
		t.Fatal(err)
	}
	f.serves("web", "echo two", FromFile)
	f.absent("site")
	if _, err := os.Stat(filepath.Join(f.dir, "site.yml")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the old file stays: %v", err)
	}
	vs, err := f.jobs.Versions(ctx, "web", 0, 10)
	must(t, err)
	if len(vs) < 2 || vs[0].How != store.HowRename {
		t.Fatalf("versions = %+v", vs)
	}
	f.load()
	f.serves("web", "echo two", FromFile)
	restored, err := f.jobs.Restore(ctx, "web", vs[len(vs)-1].ID, f.etag("web"), "admin")
	if err != nil {
		t.Fatalf("a version from before the rename is not restored: %v", err)
	}
	if restored.Job != "web" {
		t.Fatalf("restored as %s", restored.Job)
	}
}

func TestARenameInStoreModeKeepsADeletionOverTheOldFile(t *testing.T) {
	f := newFixture(t, Store, map[string]string{"site.yml": jobText("site", "echo one")})
	if _, err := f.jobs.Rename(ctx, "site", "web", f.etag("site"), byAPI, &store.Rename{}); err != nil {
		t.Fatal(err)
	}
	f.serves("web", "echo one", FromStore)
	f.absent("site")
	f.load()
	f.serves("web", "echo one", FromStore)
	f.absent("site")
}

func TestARenameThatTheStoreRefusesLeavesTheJobFilesAsTheyWere(t *testing.T) {
	f := newFixture(t, Files, map[string]string{"site.yml": jobText("site", "echo one")})
	must(t, f.st.CreateBuild(ctx, &store.Build{Job: "site", Status: store.Queued, Trigger: "api"}))
	_, err := f.jobs.Rename(ctx, "site", "web", f.etag("site"), byAPI, &store.Rename{})
	if !errors.Is(err, store.ErrBusy) {
		t.Fatalf("err = %v", err)
	}
	f.serves("site", "echo one", FromFile)
	if _, err := os.Stat(filepath.Join(f.dir, "web.yml")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the new file was written: %v", err)
	}
	if _, err := os.Stat(filepath.Join(f.dir, "site.yml")); err != nil {
		t.Fatal(err)
	}
}

func TestARenameToANameThatServesIsRefused(t *testing.T) {
	f := newFixture(t, Store, map[string]string{"site.yml": jobText("site", "echo one"), "web.yml": jobText("web", "echo two")})
	if _, err := f.jobs.Rename(ctx, "site", "web", f.etag("site"), byAPI, &store.Rename{}); !errors.Is(err, ErrExists) {
		t.Fatalf("err = %v", err)
	}
}

func TestARenameWhoseDataCannotMovePutsTheJobFileBack(t *testing.T) {
	f := newFixture(t, Files, map[string]string{"site.yml": jobText("site", "echo one")})
	refused := errors.New("the data directory refused")
	r := &store.Rename{Files: func(map[string]string) (func(), error) { return nil, refused }}
	if _, err := f.jobs.Rename(ctx, "site", "web", f.etag("site"), byAPI, r); !errors.Is(err, refused) {
		t.Fatalf("err = %v", err)
	}
	f.serves("site", "echo one", FromFile)
	if _, err := os.Stat(filepath.Join(f.dir, "web.yml")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the new file stays: %v", err)
	}
	f.load()
	f.serves("site", "echo one", FromFile)
}

func TestARenameTheSetOrThePolicyRefusesChangesNothing(t *testing.T) {
	after := "name: deploy\ntriggers: {after: [site]}\nstages:\n  s: {run: 'echo deploy'}\n"
	f := newFixture(t, Store, map[string]string{"site.yml": jobText("site", "echo one"), "deploy.yml": after, "web.yml": jobText("web", "echo web")})
	var refused *config.Errors
	if _, err := f.jobs.Rename(ctx, "site", "web", f.etag("site"), byAPI, &store.Rename{}); !errors.Is(err, ErrExists) {
		t.Fatalf("a name that serves: %v", err)
	}
	if _, err := f.jobs.Rename(ctx, "site", "Not A Name", f.etag("site"), byAPI, &store.Rename{}); !errors.As(err, &refused) {
		t.Fatalf("a bad name: %v", err)
	}
	if _, err := f.jobs.Rename(ctx, "site", "renamed", f.etag("site"), byAPI, &store.Rename{}); !errors.As(err, &refused) {
		t.Fatalf("a job another runs after: %v", err)
	}
	if _, err := f.jobs.Rename(ctx, "web", "www", `"stale"`, byAPI, &store.Rename{}); !errors.Is(err, ErrStale) {
		t.Fatalf("a stale etag: %v", err)
	}
	f.policy(&Policy{Path: policyScript(t, "echo no renames; exit 1")})
	if _, err := f.jobs.Rename(ctx, "web", "www", f.etag("web"), byAPI, &store.Rename{}); !errors.As(err, &refused) {
		t.Fatalf("the policy: %v", err)
	}
	f.serves("site", "echo one", FromFile)
	f.serves("web", "echo web", FromFile)
	f.absent("www")
}

func TestARenameOfAJobWhoseNameLineCannotBeChangedIsRefused(t *testing.T) {
	f := newFixture(t, Store, map[string]string{"site.yml": "{name: site, stages: {s: {run: 'echo one'}}}\n"})
	var refused *config.Errors
	if _, err := f.jobs.Rename(ctx, "site", "web", f.etag("site"), byAPI, &store.Rename{}); !errors.As(err, &refused) {
		t.Fatalf("err = %v", err)
	}
}
