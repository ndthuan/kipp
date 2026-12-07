package dispatch

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
)

// Hold runs f while no build is queued or started: a change of the job
// set that must not race a trigger, such as a rename, is made inside it.
func (d *Dispatcher) Hold(f func() error) error {
	d.queueMu.Lock()
	defer d.queueMu.Unlock()
	return f()
}

// MoveJobDirs renames what the data directory keeps under each job name
// moved, old to new: the logs, the artifacts and the workspace. A
// directory of the new name that is already there refuses it, and what was
// moved is moved back. It returns how to move everything back.
func (d *Dispatcher) MoveJobDirs(moved map[string]string) (undo func(), err error) {
	var done [][2]string
	undo = func() {
		for _, m := range slices.Backward(done) {
			if err := os.Rename(m[1], m[0]); err != nil {
				d.log.Error("moving a job's directory back", "from", m[1], "to", m[0], "err", err)
			}
		}
	}
	for old, name := range moved {
		for _, base := range []string{d.LogsDir(), d.ArtifactsDir(), filepath.Join(d.opts.DataDir, "workspace")} {
			src, dst := filepath.Join(base, old), filepath.Join(base, name)
			ok, err := moveDir(src, dst)
			if err != nil {
				undo()
				return nil, err
			}
			if ok {
				done = append(done, [2]string{src, dst})
			}
		}
	}
	return undo, nil
}

func moveDir(src, dst string) (bool, error) {
	if _, err := os.Lstat(src); errors.Is(err, fs.ErrNotExist) {
		return false, nil
	} else if err != nil {
		return false, err
	}
	if _, err := os.Lstat(dst); err == nil {
		return false, fmt.Errorf("%s is there already; move or remove it first", dst)
	} else if !errors.Is(err, fs.ErrNotExist) {
		return false, err
	}
	return true, os.Rename(src, dst)
}
