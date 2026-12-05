package cachesrv

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/ndthuan/kipp/internal/cache"
	"github.com/ndthuan/kipp/internal/store"
)

func TestASaveWhoseRowAnotherSaveWroteFirstIsToldNoErrorSoItsFileStays(t *testing.T) {
	r := newRig(t)
	g := Grant{Build: 2, Scopes: []string{"acme"}, Namespace: cache.Default}
	entry := []byte{0x28, 0xb5, 0x2f, 0xfd, 0, 0}
	final := r.svc.file("acme", cache.Default, "race")
	if err := os.MkdirAll(filepath.Dir(final), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(final, entry, 0o600); err != nil {
		t.Fatal(err)
	}
	if kept, err := r.svc.Save(ctx, g, "acme", "race", bytes.NewReader(entry)); kept || err != nil {
		t.Fatalf("the save that found the file linked: kept %v err %v", kept, err)
	}
	first := store.CacheEntry{Scope: "acme", Namespace: string(cache.Default), Key: "race", Size: int64(len(entry)), SavedAt: r.now, SavedByBuild: 1}
	if put, err := r.st.PutCacheEntry(ctx, &first); put || err != nil {
		t.Fatalf("the row of the save that linked the file: put %v err %v, want neither", put, err)
	}
	all, err := r.st.CacheEntries(ctx)
	if err != nil || len(all) != 1 {
		t.Fatalf("entries %v %v, want one", all, err)
	}
}
