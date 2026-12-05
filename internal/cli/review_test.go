package cli

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/ndthuan/kipp/internal/auth"
	"github.com/ndthuan/kipp/internal/engine/docker/dockertest"
	"github.com/ndthuan/kipp/internal/store"
	"github.com/ndthuan/kipp/internal/upgrade/launch"
)

func TestAStageThatAsksForTheSecretTheServersSSHKeyNamesEndsBeforeItRuns(t *testing.T) {
	s := &served{t: t, stderr: &syncBuffer{}, args: []string{"--ssh-key", "secret:API_KEY"}}
	s.data, s.jobs, s.token = dataAndJobs(t, map[string]string{"hello.yml": helloJob})
	keyPEM := dockertest.SSHKey(t)
	ok(t, "", "secret", "set", "API_KEY", "--file", pemFile(t, "id", keyPEM), "--data", s.data)
	s.serve()
	code, out, errOut := s.kipp("run", "hello", "--wait")
	eq(t, "a build that asks for the server's ssh key", code, 1)
	contains(t, out, "[prepare] ", "secret API_KEY is what the server's --ssh-key reads; no stage is given it")
	lacks(t, out+errOut, "PRIVATE KEY", string(keyPEM[40:80]))
}

func TestServeRefusesAnSSHKeySecretThatIsNotAnSSHKeyInTheStore(t *testing.T) {
	data, jobs, _ := dataAndJobs(t, map[string]string{})
	ok(t, "a value long enough", "secret", "set", "NOTE", "--data", data)
	for key, want := range map[string]string{
		"secret:GONE":    "--ssh-key: ssh key: secret GONE is not set",
		"secret:NOTE":    "--ssh-key: ssh key: secret NOTE is a text secret",
		"secret:box-key": `--ssh-key: ssh key: "secret:box-key" names no secret`,
	} {
		code, _, errOut := kipp("", "serve", "--data", data, "--jobs", jobs, "--listen", "127.0.0.1:0", "--ssh-key", key)
		eq(t, key, code, 2)
		contains(t, errOut, want)
	}
}

func closedStore(t *testing.T) *store.Store {
	t.Helper()
	st, err := openStore(newData(t), false)
	must(t, err)
	must(t, st.Close())
	return st
}

func TestABuildThatAsksForNoSecretNeedsNothingOfTheStore(t *testing.T) {
	s := &server{st: closedStore(t)}
	if got, err := s.secrets(context.Background(), nil); err != nil || len(got) != 0 {
		t.Fatalf("secrets = %v, %v", got, err)
	}
}

func TestATokenNoRunnerHasIsUnknownAndAStoreThatFailsIsAnError(t *testing.T) {
	st, err := openStore(newData(t), false)
	must(t, err)
	s := &server{st: st}
	if id, err := s.standing(context.Background(), auth.HashToken("nobody's")); id != nil || err != nil {
		t.Fatalf("an unknown token: %v, %v", id, err)
	}
	must(t, st.Close())
	if id, err := s.standing(context.Background(), auth.HashToken("nobody's")); id != nil || err == nil {
		t.Fatalf("a store that fails: %v, %v", id, err)
	}
}

func TestAValueOfARunnersFlagIsNotTakenForAnAdminCommand(t *testing.T) {
	for _, c := range []struct {
		args []string
		want bool
	}{
		{[]string{"add", "mac", "--labels", "mac"}, true},
		{[]string{"--data", "d", "ls"}, true},
		{[]string{"set", "mac", "--disable"}, true},
		{[]string{"--disable", "set", "mac"}, true},
		{[]string{"--data=d", "rm", "mac"}, true},
		{[]string{"--url", "https://ci.example.com", "--workdir", "add"}, false},
		{[]string{"--workdir", "ls", "--url", "https://ci.example.com"}, false},
		{[]string{"--url", "https://ci.example.com"}, false},
	} {
		if got := isRunnerAdmin(c.args); got != c.want {
			t.Errorf("isRunnerAdmin(%q) = %v, want %v", c.args, got, c.want)
		}
	}
}

func TestSecretAndEngineCommandsMakeNoNewKeyBesideSecretsSealedWithALostOne(t *testing.T) {
	data := newData(t)
	ok(t, "a value long enough", "secret", "set", "NOTE", "--data", data)
	must(t, os.Remove(filepath.Join(data, keyFile)))
	code, _, errOut := kipp("another value long enough", "secret", "set", "OTHER", "--data", data)
	eq(t, "secret set without the key", code, 2)
	contains(t, errOut, keyFile, "is missing")
	if _, err := os.Stat(filepath.Join(data, keyFile)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a new key was made: %v", err)
	}
}

func TestServeMakesNoNewKeyBesideSecretsSealedWithALostOne(t *testing.T) {
	data, jobs, _ := dataAndJobs(t, map[string]string{})
	ok(t, "a value long enough", "secret", "set", "NOTE", "--data", data)
	must(t, os.Remove(filepath.Join(data, keyFile)))
	code, _, errOut := kipp("", "serve", "--data", data, "--jobs", jobs, "--listen", "127.0.0.1:0")
	eq(t, "serve without the key", code, 2)
	contains(t, errOut, keyFile, "is missing")
	if _, err := os.Stat(filepath.Join(data, keyFile)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a new key was made: %v", err)
	}
}

func TestEverySecretCanBeRemovedWithoutTheLostKeyAndANewKeyIsMadeAfter(t *testing.T) {
	data := newData(t)
	ok(t, "a value long enough", "secret", "set", "NOTE", "--data", data)
	ok(t, "a value long enough", "secret", "set", "GITHUB_APP_WEBHOOK_SITE", "--data", data)
	ok(t, "", "secret", "set", "BOX_KEY", "--file", pemFile(t, "id", dockertest.SSHKey(t)), "--data", data)
	ok(t, "", "engine", "add", "box", "--docker", "ssh://builder@192.0.2.1", "--labels", "linux", "--ssh-key", "secret:BOX_KEY", "--data", data)
	must(t, os.Remove(filepath.Join(data, keyFile)))

	code, _, errOut := kipp("another value long enough", "secret", "set", "OTHER", "--data", data)
	eq(t, "secret set without the key", code, 2)
	contains(t, errOut, "kipp secret unset", "kipp engine rm")
	code, _, errOut = kipp("", "secret", "unset", "BOX_KEY", "--data", data)
	eq(t, "unsetting the secret the engine reads", code, 2)
	contains(t, errOut, "remove the engine")
	ok(t, "", "engine", "rm", "box", "--data", data)
	for _, name := range []string{"NOTE", "GITHUB_APP_WEBHOOK_SITE", "BOX_KEY"} {
		ok(t, "", "secret", "unset", name, "--data", data)
	}
	ok(t, "another value long enough", "secret", "set", "OTHER", "--data", data)
	if _, err := os.Stat(filepath.Join(data, keyFile)); err != nil {
		t.Fatalf("no new key was made: %v", err)
	}
}

func TestServeListensByDefaultWhereTheLauncherAsksAfterItsHealth(t *testing.T) {
	f, err := parseServeFlags([]string{"--data", t.TempDir(), "--jobs", t.TempDir()}, os.Stderr)
	must(t, err)
	eq(t, "the default --listen", f.listen, launch.DefaultListen)
}

func TestASecretAnEngineReadsIsNeitherUnsetNorSetAsAnotherKindFromTheCommandLine(t *testing.T) {
	data := newData(t)
	keyPEM := pemFile(t, "id", dockertest.SSHKey(t))
	ok(t, "", "secret", "set", "BOX_KEY", "--file", keyPEM, "--data", data)
	ok(t, "", "engine", "add", "box", "--docker", "ssh://builder@192.0.2.1", "--labels", "linux", "--ssh-key", "secret:BOX_KEY", "--data", data)
	code, _, errOut := kipp("", "secret", "unset", "BOX_KEY", "--data", data)
	eq(t, "unset of an engine's key", code, 2)
	contains(t, errOut, "engine box reads its ssh key from it")
	code, _, errOut = kipp("a value long enough", "secret", "set", "BOX_KEY", "--data", data)
	eq(t, "an engine's key set as text", code, 2)
	contains(t, errOut, "engine box reads its ssh key from it")
	ok(t, "", "secret", "set", "BOX_KEY", "--file", keyPEM, "--data", data)
}
