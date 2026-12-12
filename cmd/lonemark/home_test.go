package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestResolveHomeFolder(t *testing.T) {
	user := t.TempDir()
	t.Setenv("HOME", user)
	for _, tc := range []struct{ env, want string }{
		{"", filepath.Join(user, ".lonemark")},
		{"/env", "/env"},
	} {
		t.Setenv(homeEnvVar, tc.env)
		if got, err := resolveHomeFolder(); err != nil || got != tc.want {
			t.Errorf("resolveHomeFolder() with %q = %v, %v; want %v", tc.env, got, err, tc.want)
		}
	}
	if entries, _ := os.ReadDir(user); len(entries) > 0 {
		t.Error("resolveHomeFolder created something")
	}
}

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

func TestOpenLLMLog(t *testing.T) {
	path := filepath.Join(t.TempDir(), "logs", "llm.jsonl")
	for range 2 { // the second time, the folder and file exist
		f, err := openLLMLog(path)
		if err != nil {
			t.Fatal(err)
		}
		f.WriteString("x")
		f.Close()
	}
	if b, err := os.ReadFile(path); string(b) != "xx" {
		t.Errorf("log = %q, %v", b, err)
	}
	if info, err := os.Stat(filepath.Dir(path)); err != nil || info.Mode().Perm() != 0o700 {
		t.Errorf("logs folder: %v, %v", info, err)
	}
}
