package dispatch

import (
	"os"
	"path/filepath"
	"testing"
)

func TestMoveJobDirsMovesEveryDirectoryOfTheJobAndUndoMovesThemBack(t *testing.T) {
	d := New(nil, nil, Options{DataDir: t.TempDir()})
	for _, base := range []string{d.LogsDir(), d.ArtifactsDir()} {
		noErr(t, os.MkdirAll(filepath.Join(base, "site", "1"), 0o750))
	}
	undo, err := d.MoveJobDirs(map[string]string{"site": "web", "none": "nothing"})
	noErr(t, err)
	for _, base := range []string{d.LogsDir(), d.ArtifactsDir()} {
		if _, err := os.Stat(filepath.Join(base, "web", "1")); err != nil {
			t.Fatalf("not moved: %v", err)
		}
	}
	undo()
	for _, base := range []string{d.LogsDir(), d.ArtifactsDir()} {
		if _, err := os.Stat(filepath.Join(base, "site", "1")); err != nil {
			t.Fatalf("not moved back: %v", err)
		}
	}
}

func TestMoveJobDirsRefusesADirectoryOfTheNewNameAndMovesNothing(t *testing.T) {
	d := New(nil, nil, Options{DataDir: t.TempDir()})
	noErr(t, os.MkdirAll(filepath.Join(d.LogsDir(), "site"), 0o750))
	noErr(t, os.MkdirAll(filepath.Join(d.ArtifactsDir(), "site"), 0o750))
	noErr(t, os.MkdirAll(filepath.Join(d.ArtifactsDir(), "web"), 0o750))
	if _, err := d.MoveJobDirs(map[string]string{"site": "web"}); err == nil {
		t.Fatal("a directory of the new name was moved over")
	}
	if _, err := os.Stat(filepath.Join(d.LogsDir(), "site")); err != nil {
		t.Fatalf("the logs were not moved back: %v", err)
	}
}

func noErr(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
