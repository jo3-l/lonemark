package main

import (
	"path/filepath"
	"testing"
)

func TestCreateLockFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "lock")
	unlock, err := createLockFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := createLockFile(path); err == nil {
		t.Fatal("locked twice")
	}
	unlock()
	unlock, err = createLockFile(path)
	if err != nil {
		t.Fatalf("after unlocking: %v", err)
	}
	unlock()
	if _, err := createLockFile(filepath.Join(t.TempDir(), "none", "lock")); err == nil {
		t.Error("locked a folder that doesn't exist")
	}
}
