package store

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestARenameCarriesTheGrantsTheScopesAndTheWebhookSecretOfTheJob(t *testing.T) {
	s := open(t)
	u, err := s.CreateUser(ctx, "ann", "x", false)
	must(t, err)
	must(t, s.Grant(ctx, u.ID, "site", []string{"view", "build"}))
	must(t, s.PutSecretKind(ctx, "DEPLOY_KEY", "text", "", []byte("v"), []string{"job:site", "group:web"}))
	must(t, s.PutSecretKind(ctx, "GITHUB_WEBHOOK_SITE", "text", "", []byte("old seal"), nil))
	r := &Rename{Old: "site", New: "web", At: time.Now(),
		Secrets: []MovedSecret{{From: "GITHUB_WEBHOOK_SITE", To: "GITHUB_WEBHOOK_WEB", Sealed: []byte("new seal")}}}
	must(t, s.ApplyJobChanges(ctx, JobChanges{Rename: r}))

	perms, err := s.Permissions(ctx, u.ID)
	must(t, err)
	if p := perms["web"]; !p.View || !p.Build || perms["site"] != (Perm{}) {
		t.Fatalf("the grant did not follow the job: %+v", perms)
	}
	rec, err := s.SecretRecord(ctx, "DEPLOY_KEY")
	must(t, err)
	if !slices.Equal(rec.Scopes, []string{"job:web", "group:web"}) {
		t.Fatalf("scopes = %v", rec.Scopes)
	}
	sealed, err := s.Secret(ctx, "GITHUB_WEBHOOK_WEB")
	must(t, err)
	if string(sealed) != "new seal" {
		t.Fatalf("the webhook secret is %q", sealed)
	}
	if _, err := s.Secret(ctx, "GITHUB_WEBHOOK_SITE"); err == nil {
		t.Fatal("the webhook secret stays under the old name too")
	}
}

func TestARenameLeavesAMetricStoreAJobNamesInItsFile(t *testing.T) {
	s := open(t)
	b := &Build{Job: "site", Status: Success, Trigger: "api"}
	must(t, s.CreateBuild(ctx, b))
	cov := []Metric{{Name: "coverage", Values: map[string]float64{"total": 80}}}
	must(t, s.PutMetricHistory(ctx, b.ID, "site", "test", cov))
	must(t, s.Remember(ctx, "site", Origin{BuildID: b.ID, Job: "site", Number: b.Number}, time.Now(), cov))
	must(t, s.ApplyJobChanges(ctx, JobChanges{Rename: &Rename{Old: "site", New: "web", At: time.Now(), KeepStores: map[string]bool{"site": true}}}))
	kept, err := s.RememberedValues(ctx, "site", "coverage")
	must(t, err)
	if len(kept) != 1 || kept[0].Job != "web" {
		t.Fatalf("the named store moved, or its origin did not: %+v", kept)
	}
}

func TestARenameThatDoesNotCommitPutsTheFilesBack(t *testing.T) {
	s := open(t)
	undone := false
	r := &Rename{Old: "site", New: "web", At: time.Now(), Files: func(moved map[string]string) (func(), error) {
		if moved["site"] != "web" {
			t.Errorf("moved = %v", moved)
		}
		return func() { undone = true }, nil
	}}
	err := s.ApplyJobChanges(ctx, JobChanges{Rename: r, Versions: []*JobVersion{{Job: "web", Text: "name: web", Hash: "h", Author: "ann", How: "nonsense", At: time.Now()}}})
	if err == nil || !undone {
		t.Fatalf("err %v, undone %v", err, undone)
	}
	if to, err := s.RenamedTo(ctx, "site"); err != nil || to != "" {
		t.Fatalf("the rename was kept: %q %v", to, err)
	}
}

func TestARenameBackAndForthLeadsEveryOldNameToTheNewest(t *testing.T) {
	s := open(t)
	for _, step := range [][2]string{{"a", "b"}, {"b", "c"}, {"c", "a"}} {
		must(t, s.ApplyJobChanges(ctx, JobChanges{Rename: &Rename{Old: step[0], New: step[1], At: time.Now()}}))
	}
	for name, want := range map[string]string{"a": "", "b": "a", "c": "a"} {
		got, err := s.RenamedTo(ctx, name)
		must(t, err)
		if got != want {
			t.Errorf("%s leads to %q, want %q", name, got, want)
		}
	}
	from, err := s.RenamedFrom(ctx, "a")
	must(t, err)
	if !slices.Equal(from, []string{"b", "c"}) {
		t.Fatalf("from = %v", from)
	}
}

func TestARenameOfAnOwnerJobMovesItsReposAndTheirChildren(t *testing.T) {
	s := open(t)
	now := time.Now()
	must(t, s.PutOwnerRepo(ctx, OwnerRepo{Owner: "acme", Key: "site", Repo: "acme/site", State: "live", LastSeenAt: now}))
	must(t, s.PutChild(ctx, Child{Parent: "acme.site", Key: "main", Kind: "branch", Branch: "main", State: "live", LastSeenAt: now}))
	b := &Build{Job: "acme.site.main", Parent: "acme.site", Status: Success, Trigger: "webhook"}
	must(t, s.CreateBuild(ctx, b))
	r := &Rename{Old: "acme", New: "corp", At: now}
	must(t, s.ApplyJobChanges(ctx, JobChanges{Rename: r}))
	if r.Moved["acme.site"] != "corp.site" || r.Moved["acme.site.main"] != "corp.site.main" {
		t.Fatalf("moved = %v", r.Moved)
	}
	got, err := s.BuildByNumber(ctx, "corp.site.main", b.Number)
	must(t, err)
	if got.ID != b.ID || got.Parent != "corp.site" {
		t.Fatalf("build = %+v", got)
	}
	folder, err := s.FolderOf(ctx, "corp.site.main")
	must(t, err)
	if folder != "corp" {
		t.Fatalf("folder = %q", folder)
	}
}

func TestARenameIsRefusedByABuildThatIsNotOverAndByANameInUse(t *testing.T) {
	s := open(t)
	b := &Build{Job: "site", Status: Running, Trigger: "api"}
	must(t, s.CreateBuild(ctx, b))
	err := s.ApplyJobChanges(ctx, JobChanges{Rename: &Rename{Old: "site", New: "web", At: time.Now()}})
	if !errors.Is(err, ErrBusy) || !strings.Contains(err.Error(), "site #1 is running") {
		t.Fatalf("err = %v", err)
	}
	must(t, s.SetBuildStatus(ctx, b.ID, Success, time.Now()))
	err = s.ApplyJobChanges(ctx, JobChanges{Rename: &Rename{Old: "site", New: "web", At: time.Now(), Taken: func(n string) bool { return n == "web" }}})
	if !errors.Is(err, ErrNameTaken) {
		t.Fatalf("err = %v", err)
	}
	must(t, s.CreateBuild(ctx, &Build{Job: "web", Status: Success, Trigger: "api"}))
	err = s.ApplyJobChanges(ctx, JobChanges{Rename: &Rename{Old: "site", New: "web", At: time.Now()}})
	if !errors.Is(err, ErrNameTaken) || !strings.Contains(err.Error(), "builds of a job called web") {
		t.Fatalf("err = %v", err)
	}
}
