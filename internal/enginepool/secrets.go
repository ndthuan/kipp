package enginepool

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/ndthuan/kipp/internal/config"
	"github.com/ndthuan/kipp/internal/engine/docker"
	"github.com/ndthuan/kipp/internal/store"
)

// SecretPrefix starts an engine's ssh key or TLS file that is a file secret
// of kipp's instead of a path on the server: secret:<NAME>.
const SecretPrefix = "secret:"

// Opener gives the kind of the secret called name and its opened value; a
// secret that is not set is store.ErrNotFound.
type Opener func(ctx context.Context, name string) (kind string, value []byte, err error)

func secretOf(v string) (name string, ok bool) {
	return strings.CutPrefix(v, SecretPrefix)
}

type material struct {
	m     docker.Material
	value string
}

func materials(e *store.Engine) []material {
	return []material{{docker.SSHKey, e.SSHKey}, {docker.TLSCA, e.TLSCA}, {docker.TLSCert, e.TLSCert}, {docker.TLSKey, e.TLSKey}}
}

// SecretUse is a file of an engine's that it reads from a secret.
type SecretUse struct {
	Material docker.Material
	Name     string
}

// SecretUses are the files of e that name a secret, in the order ssh key,
// tls ca, tls cert, tls key.
func SecretUses(e *store.Engine) []SecretUse {
	var out []SecretUse
	for _, m := range materials(e) {
		if name, ok := secretOf(m.value); ok {
			out = append(out, SecretUse{m.m, name})
		}
	}
	return out
}

// Secrets are the names of the secrets e reads its ssh key or TLS files
// from, each once.
func Secrets(e *store.Engine) []string {
	var out []string
	for _, u := range SecretUses(e) {
		if config.ValidEnvName(u.Name) && !slices.Contains(out, u.Name) {
			out = append(out, u.Name)
		}
	}
	return out
}

// StoreOpener opens the secrets in st with open, which unseals the stored
// value of the secret called name.
func StoreOpener(st *store.Store, open func(name string, sealed []byte) ([]byte, error)) Opener {
	return func(ctx context.Context, name string) (string, []byte, error) {
		rec, err := st.SecretRecord(ctx, name)
		if err != nil {
			return "", nil, err
		}
		value, err := open(name, rec.Sealed)
		if err != nil {
			return "", nil, fmt.Errorf("it does not open with this data directory's key: %w", err)
		}
		return rec.Kind, value, nil
	}
}

func openFile(ctx context.Context, open Opener, name string) ([]byte, error) {
	if open == nil {
		return nil, fmt.Errorf("secret %s: this command reads no secrets", name)
	}
	kind, value, err := open(ctx, name)
	switch {
	case errors.Is(err, store.ErrNotFound):
		return nil, fmt.Errorf("secret %s is not set (kipp secret set %s --file <path>)", name, name)
	case err != nil:
		return nil, fmt.Errorf("secret %s: %w", name, err)
	case kind != config.SecretFile:
		return nil, fmt.Errorf("secret %s is a %s secret; an engine reads a file secret", name, kind)
	}
	return value, nil
}

// CheckSecrets says why a secret e names for its ssh key or TLS files
// cannot be: one not set, not a file secret, or not the key or
// certificate it stands for. A path is not read: it is the server's to
// read when it dials.
func CheckSecrets(ctx context.Context, e *store.Engine, open Opener) error {
	got := map[docker.Material][]byte{}
	for _, m := range materials(e) {
		name, ok := secretOf(m.value)
		if !ok {
			continue
		}
		if !config.ValidEnvName(name) {
			return fmt.Errorf("%s: %q names no secret: secret:<NAME>, a name of letters, digits and underscores", m.m, m.value)
		}
		value, err := openFile(ctx, open, name)
		if err != nil {
			return fmt.Errorf("%s: %w", m.m, err)
		}
		if err := docker.CheckMaterial(m.m, value); err != nil {
			return fmt.Errorf("%s: secret %s: %w", m.m, name, err)
		}
		got[m.m] = value
	}
	if cert, key := got[docker.TLSCert], got[docker.TLSKey]; cert != nil && key != nil {
		return docker.CheckPair(cert, key)
	}
	return nil
}

func (p *Pool) reader(ctx context.Context) func(string) ([]byte, error) {
	return func(v string) ([]byte, error) {
		if name, ok := secretOf(v); ok {
			return openFile(ctx, p.o.Secret, name)
		}
		return os.ReadFile(v)
	}
}
