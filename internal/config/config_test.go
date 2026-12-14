package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLimitsMustBePositive(t *testing.T) {
	for _, setting := range []string{"max_calls_per_problem", "max_tokens_per_call"} {
		path := filepath.Join(t.TempDir(), "lonemark.toml")
		if err := os.WriteFile(path, []byte("[grader]\n"+setting+" = 0"), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := Load(path); err == nil || !strings.Contains(err.Error(), setting) {
			t.Errorf("%s = 0: error = %v, want one about it", setting, err)
		}
	}
}

func TestCreate(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "lonemark.toml")
	if ok, err := Create(path); err != nil || !ok {
		t.Fatalf("Create = %v, %v", ok, err)
	}
	if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("config: %v, %v", info, err)
	}
	got, err := Load(path)
	if err != nil {
		t.Fatalf("the default config file is invalid: %v", err)
	}
	empty := filepath.Join(dir, "empty.toml")
	if err := os.WriteFile(empty, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	want, err := Load(empty)
	if err != nil {
		t.Fatal(err)
	}
	if *got != *want {
		t.Errorf("the default config file gives %+v, an empty one %+v", got, want)
	}

	if err := os.WriteFile(path, []byte("# mine"), 0o600); err != nil {
		t.Fatal(err)
	}
	if ok, err := Create(path); err != nil || ok {
		t.Errorf("second Create = %v, %v", ok, err)
	}
	if b, _ := os.ReadFile(path); string(b) != "# mine" {
		t.Errorf("the config was overwritten: %q", b)
	}
}
