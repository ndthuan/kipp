package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ndthuan/kipp/internal/engine/docker/dockertest"
)

func pemFile(t *testing.T, name string, data []byte) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	must(t, os.WriteFile(path, data, 0o600))
	return path
}

func TestAnEngineReadsItsKeyAndTLSFromFileSecretsEachCheckedWhenSaved(t *testing.T) {
	data := newData(t)
	cert, key := dockertest.CertAndKey(t)
	ok(t, "", "secret", "set", "BOX_KEY", "--file", pemFile(t, "id", dockertest.SSHKey(t)), "--data", data)
	ok(t, "", "secret", "set", "CA", "--file", pemFile(t, "ca.pem", cert), "--data", data)
	ok(t, "", "secret", "set", "CERT", "--file", pemFile(t, "cert.pem", cert), "--data", data)
	ok(t, "", "secret", "set", "KEY", "--file", pemFile(t, "key.pem", key), "--data", data)
	ok(t, "a value long enough", "secret", "set", "NOTE", "--data", data)

	for args, want := range map[string]string{
		"engine add e --docker ssh://me@192.0.2.1 --labels linux --ssh-key secret:GONE --data D":                                                 "ssh key: secret GONE is not set",
		"engine add e --docker ssh://me@192.0.2.1 --labels linux --ssh-key secret:NOTE --data D":                                                 "ssh key: secret NOTE is a text secret; an engine reads a file secret",
		"engine add e --docker ssh://me@192.0.2.1 --labels linux --ssh-key secret:CERT --data D":                                                 "ssh key: secret CERT: the ssh key is not an ssh private key",
		"engine add e --docker ssh://me@192.0.2.1 --labels linux --ssh-key secret:box-key --data D":                                              `"secret:box-key" names no secret`,
		"engine add e --docker tcp://192.0.2.1:2376 --labels linux --tls-ca secret:BOX_KEY --tls-cert secret:CERT --tls-key secret:KEY --data D": "tls ca: secret BOX_KEY: the tls ca is not a PEM certificate",
	} {
		code, _, errOut := kipp("", strings.Fields(strings.ReplaceAll(args, " D", " "+data))...)
		eq(t, args, code, 2)
		contains(t, errOut, want)
	}

	ok(t, "", "engine", "add", "box", "--docker", "ssh://builder@192.0.2.1", "--labels", "linux", "--ssh-key", "secret:BOX_KEY", "--data", data)
	ok(t, "", "engine", "add", "tls", "--docker", "tcp://192.0.2.2:2376", "--labels", "linux",
		"--tls-ca", "secret:CA", "--tls-cert", "secret:CERT", "--tls-key", "secret:KEY", "--data", data)
	st := openDB(t, data)
	e, err := st.Engine(t.Context(), "box")
	must(t, err)
	eq(t, "the engine keeps the name, not the key", e.SSHKey, "secret:BOX_KEY")
	got := strings.Join(audit(t, st), "\n")
	contains(t, got,
		"cli engine.add box: ssh://builder@192.0.2.1, labels linux, max 1, enabled, ssh key secret:BOX_KEY",
		"cli engine.add tls: tcp://192.0.2.2:2376, labels linux, max 1, enabled, tls ca secret:CA, tls cert secret:CERT, tls key secret:KEY")

	code, _, errOut := kipp("", "secret", "unset", "BOX_KEY", "--data", data)
	eq(t, "unsetting the secret the engine reads", code, 2)
	contains(t, errOut, "engine box reads its ssh key from it")
	ok(t, "", "engine", "set", "box", "--disable", "--data", data)
	ok(t, "", "engine", "set", "box", "--ssh-key", "secret:BOX_KEY", "--data", data)
}

func TestAStageThatAsksForASecretAnEngineReadsEndsBeforeItRuns(t *testing.T) {
	s := &served{t: t, stderr: &syncBuffer{}}
	s.data, s.jobs, s.token = dataAndJobs(t, map[string]string{"hello.yml": helloJob})
	keyPEM := dockertest.SSHKey(t)
	ok(t, "", "secret", "set", "API_KEY", "--file", pemFile(t, "id", keyPEM), "--data", s.data)
	ok(t, "", "engine", "add", "box", "--docker", "ssh://builder@192.0.2.1", "--labels", "linux", "--ssh-key", "secret:API_KEY", "--data", s.data)
	s.serve()
	code, out, errOut := s.kipp("run", "hello", "--wait")
	eq(t, "a build that asks for an engine's key", code, 1)
	contains(t, out, "[prepare] ", "secret API_KEY is what engine box reads its ssh key from; no stage is given it")
	lacks(t, out+errOut, "PRIVATE KEY", string(keyPEM[40:80]))
}
