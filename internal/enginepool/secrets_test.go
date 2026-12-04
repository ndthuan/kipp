package enginepool

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/ndthuan/kipp/internal/config"
	"github.com/ndthuan/kipp/internal/engine/docker/dockertest"
	"github.com/ndthuan/kipp/internal/store"
)

type fakeSecret struct {
	kind string
	data []byte
}

func opener(secrets map[string]fakeSecret, opened *[]string) Opener {
	return func(_ context.Context, name string) (string, []byte, error) {
		*opened = append(*opened, name)
		s, ok := secrets[name]
		if !ok {
			return "", nil, store.ErrNotFound
		}
		return s.kind, s.data, nil
	}
}

func TestAnEngineReadsASecretInMemoryAndAPathAsAFile(t *testing.T) {
	key := dockertest.SSHKey(t)
	var opened []string
	p := New(Options{Log: quiet, Secret: opener(map[string]fakeSecret{
		"BOX_KEY": {config.SecretFile, key},
		"NOTE":    {config.SecretText, []byte("a text")},
	}, &opened)})
	read := p.reader(context.Background())

	got, err := read("secret:BOX_KEY")
	if err != nil || string(got) != string(key) {
		t.Fatalf("%q %v", got, err)
	}
	path := filepath.Join(t.TempDir(), "id")
	if err := os.WriteFile(path, []byte("on disk"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, err := read(path); err != nil || string(got) != "on disk" {
		t.Fatalf("%q %v", got, err)
	}
	if _, err := read("secret:NOTE"); err == nil || !strings.Contains(err.Error(), "secret NOTE is a text secret; an engine reads a file secret") {
		t.Fatal(err)
	}
	if _, err := read("secret:GONE"); err == nil || !strings.Contains(err.Error(), "secret GONE is not set") {
		t.Fatal(err)
	}
	if !slices.Equal(opened, []string{"BOX_KEY", "NOTE", "GONE"}) {
		t.Fatalf("opened %v", opened)
	}
}

func TestAnEngineWithNoSecretStoreRefusesASecretItNames(t *testing.T) {
	read := New(Options{Log: quiet}).reader(context.Background())
	if _, err := read("secret:BOX_KEY"); err == nil || !strings.Contains(err.Error(), "secret BOX_KEY") {
		t.Fatal(err)
	}
}

func TestAnEnginesSecretsAreCheckedOnSaveForBeingThereAFileAndTheRightMaterial(t *testing.T) {
	cert, key := dockertest.CertAndKey(t)
	_, otherKey := dockertest.CertAndKey(t)
	secrets := map[string]fakeSecret{
		"BOX_KEY":   {config.SecretFile, dockertest.SSHKey(t)},
		"NOTE":      {config.SecretText, []byte("a text")},
		"CA":        {config.SecretFile, cert},
		"CERT":      {config.SecretFile, cert},
		"KEY":       {config.SecretFile, key},
		"OTHER_KEY": {config.SecretFile, otherKey},
	}
	cases := map[string]struct {
		e    store.Engine
		want string
	}{
		"an ssh key":                      {store.Engine{SSHKey: "secret:BOX_KEY"}, ""},
		"tls from secrets":                {store.Engine{TLSCA: "secret:CA", TLSCert: "secret:CERT", TLSKey: "secret:KEY"}, ""},
		"paths are not opened":            {store.Engine{SSHKey: "/etc/kipp/id", TLSCA: "/etc/kipp/ca.pem"}, ""},
		"a secret that is not there":      {store.Engine{SSHKey: "secret:GONE"}, "ssh key: secret GONE is not set"},
		"a text secret":                   {store.Engine{SSHKey: "secret:NOTE"}, "ssh key: secret NOTE is a text secret; an engine reads a file secret"},
		"a name no secret can have":       {store.Engine{SSHKey: "secret:box-key"}, `ssh key: "secret:box-key" names no secret`},
		"a certificate as the ssh key":    {store.Engine{SSHKey: "secret:CERT"}, "ssh key: secret CERT: the ssh key is not an ssh private key"},
		"an ssh key as the ca":            {store.Engine{TLSCA: "secret:BOX_KEY"}, "tls ca: secret BOX_KEY: the tls ca is not a PEM certificate"},
		"a certificate and another key":   {store.Engine{TLSCert: "secret:CERT", TLSKey: "secret:OTHER_KEY"}, "the client certificate and key are not a pair"},
		"a key from a file is not paired": {store.Engine{TLSCert: "secret:CERT", TLSKey: "/etc/kipp/key.pem"}, ""},
	}
	for what, c := range cases {
		t.Run(what, func(t *testing.T) {
			var opened []string
			err := CheckSecrets(context.Background(), &c.e, opener(secrets, &opened))
			switch {
			case c.want == "" && err != nil:
				t.Fatal(err)
			case c.want != "" && (err == nil || !strings.Contains(err.Error(), c.want)):
				t.Fatalf("%v, want %q", err, c.want)
			}
			for _, name := range opened {
				if !slices.Contains(Secrets(&c.e), name) {
					t.Fatalf("opened %s, which the engine does not name", name)
				}
			}
		})
	}
}

func TestTheSecretsAnEngineNamesAreListedOnceEach(t *testing.T) {
	e := &store.Engine{SSHKey: "secret:BOX_KEY", TLSCA: "/etc/ca.pem", TLSCert: "secret:PAIR", TLSKey: "secret:PAIR"}
	if got := Secrets(e); !slices.Equal(got, []string{"BOX_KEY", "PAIR"}) {
		t.Fatal(got)
	}
	if got := Secrets(&store.Engine{SSHKey: "secret:"}); len(got) != 0 {
		t.Fatal(got)
	}
}

func TestAnOpenErrorOtherThanMissingIsSaidAsItIs(t *testing.T) {
	broken := func(context.Context, string) (string, []byte, error) { return "", nil, errors.New("disk on fire") }
	err := CheckSecrets(context.Background(), &store.Engine{SSHKey: "secret:BOX_KEY"}, broken)
	if err == nil || !strings.Contains(err.Error(), "disk on fire") {
		t.Fatal(err)
	}
}
