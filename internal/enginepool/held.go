package enginepool

import (
	"context"
	"fmt"

	"github.com/ndthuan/kipp/internal/config"
	"github.com/ndthuan/kipp/internal/engine/docker"
	"github.com/ndthuan/kipp/internal/store"
)

// Hold is a file of an engine that is read from a secret.
type Hold struct {
	Engine   string
	Material docker.Material
}

// String is the hold in the words a refusal gives it.
func (h Hold) String() string {
	return fmt.Sprintf("engine %s reads its %s from it", h.Engine, h.Material)
}

// Holds are the engine files read from the secret called name.
func Holds(ctx context.Context, st *store.Store, name string) ([]Hold, error) {
	engines, err := st.Engines(ctx)
	if err != nil {
		return nil, err
	}
	var out []Hold
	for _, e := range engines {
		for _, u := range SecretUses(e) {
			if u.Name == name {
				out = append(out, Hold{e.Name, u.Material})
			}
		}
	}
	return out, nil
}

// CheckHeld says why the secret called name may not be set to data of
// kind while holds read it, or nil: it stays a file, and the file each
// engine needs.
func CheckHeld(holds []Hold, name, kind string, data []byte) error {
	for _, h := range holds {
		if kind != config.SecretFile {
			return fmt.Errorf("secret %s stays a file secret: %s", name, h)
		}
		if err := docker.CheckMaterial(h.Material, data); err != nil {
			return fmt.Errorf("secret %s: %s, and %w", name, h, err)
		}
	}
	return nil
}

// CheckFree says why the secret called name may not be deleted while
// holds read it, or nil.
func CheckFree(holds []Hold, name string) error {
	if len(holds) == 0 {
		return nil
	}
	return fmt.Errorf("secret %s is not deleted: %s; give the engine another file first, or remove the engine", name, holds[0])
}
