package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func refusedJob(t *testing.T, src, want string) {
	t.Helper()
	_, err := ParseJob("ci.yml", []byte(src))
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("got %v, want an error with %q", err, want)
	}
}

func TestAJobFileWhoseEndingIsYmlInAnotherCaseIsRefusedNotIgnored(t *testing.T) {
	for _, name := range []string{"deploy.YML", "deploy.Yml", "deploy.YAML", "deploy.Yaml"} {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, name), []byte("name: deploy\nstages:\n  s: {run: true}\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		_, err := ReadDir(dir)
		if err == nil || !strings.Contains(err.Error(), "rename it to deploy.yml") {
			t.Fatalf("%s: got %v, want it refused with the name to give it", name, err)
		}
	}
}

func TestAKeyOfTagsWrittenTwiceIsRefused(t *testing.T) {
	const job = "name: ci\ntriggers: {webhook: {repo: o/r, tags: %s}}\nstages:\n  s: {run: true}\n"
	refusedJob(t, strings.Replace(job, "%s", `{exclude: ["rc*"], exclude: ["beta*"]}`, 1), "exclude twice")
	refusedJob(t, strings.Replace(job, "%s", `{keep: {builds: 2, days: 3, days: 9}}`, 1), "days twice")
}

func TestTwoReposOfAnOwnerThatDifferOnlyInCaseAreRefused(t *testing.T) {
	refusedJob(t, "name: ci\nowner:\n  login: acme\n  token: GH_TOKEN\n  repos:\n    Site: {env: {A: b}}\n    site: {env: {A: c}}\n", "twice")
}

func TestASourcePathOrAJunitPatternThatLeavesItsDirectoryIsRefusedWhenRead(t *testing.T) {
	refusedJob(t, "name: ci\nsource: {repo: o/r, path: ../x.yml}\n", "source.path")
	refusedJob(t, "name: ci\nstages:\n  s: {run: true, junit: ../r/*.xml}\n", "junit")
	refusedJob(t, "name: ci\nstages:\n  s: {run: true, junit: /r/*.xml}\n", "junit")
	if _, err := ParseJob("ci.yml", []byte("name: ci\nstages:\n  s: {run: true, junit: build/r/*.xml}\n")); err != nil {
		t.Fatal(err)
	}
}

func TestTwoJobsThatTakeDeliveriesMayNotShareAWebhookSecret(t *testing.T) {
	hooked := func(name string) []byte {
		return []byte("name: " + name + "\ntriggers: {webhook: {repo: o/" + name + "}}\nstages:\n  s: {run: true}\n")
	}
	if WebhookSecret("a-b.c") != "GITHUB_WEBHOOK_A_B_C" {
		t.Fatalf("secret name %q", WebhookSecret("a-b.c"))
	}
	_, err := Check(Files{FileName("a-b"): hooked("a-b"), FileName("a_b"): hooked("a_b")})
	if err == nil || !strings.Contains(err.Error(), "GITHUB_WEBHOOK_A_B") {
		t.Fatalf("got %v, want the two refused for sharing a secret", err)
	}
	plain := []byte("name: a.b\nstages:\n  s: {run: true}\n")
	if _, err := Check(Files{FileName("a-b"): hooked("a-b"), FileName("a.b"): plain}); err != nil {
		t.Fatalf("a job that takes no delivery shares no secret: %v", err)
	}
}

func TestTheCloneURLOfARepoWithoutOneIsGitHubs(t *testing.T) {
	if got := CloneURL("acme/site"); got != "https://github.com/acme/site.git" {
		t.Fatal(got)
	}
}
