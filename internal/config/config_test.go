package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMaxCallsPerProblem(t *testing.T) {
	tests := []struct {
		grader string
		want   int // 0: an error
	}{
		{"", 3},
		{"[grader]\nprovider = \"fake\"", 3},
		{"[grader]\nmax_calls_per_problem = 5", 5},
		{"[grader]\nmax_calls_per_problem = 0", 0},
	}
	for _, tc := range tests {
		dir := t.TempDir()
		path := filepath.Join(dir, "lonemark.toml")
		os.WriteFile(filepath.Join(dir, "assignment-template.typ"), nil, 0o644)
		os.WriteFile(path, []byte("typst_common = \".\"\n"+tc.grader), 0o644)
		cfg, err := Load(path)
		if tc.want == 0 {
			if err == nil || !strings.Contains(err.Error(), "max_calls_per_problem") {
				t.Errorf("%q: error = %v, want one about max_calls_per_problem", tc.grader, err)
			}
		} else if err != nil || cfg.Grader.MaxCallsPerProblem != tc.want {
			t.Errorf("%q: got %+v, %v; want max_calls_per_problem %d", tc.grader, cfg, err, tc.want)
		}
	}
}

func TestMaxTokensPerCall(t *testing.T) {
	tests := []struct {
		grader string
		want   int // 0: an error
	}{
		{"", 16000},
		{"[grader]\nprovider = \"fake\"", 16000},
		{"[grader]\nmax_tokens_per_call = 500", 500},
		{"[grader]\nmax_tokens_per_call = 0", 0},
		{"[grader]\nmax_tokens_per_call = -1", 0},
	}
	for _, tc := range tests {
		path := filepath.Join(t.TempDir(), "lonemark.toml")
		os.WriteFile(path, []byte(tc.grader), 0o644)
		cfg, err := Load(path)
		if tc.want == 0 {
			if err == nil || !strings.Contains(err.Error(), "max_tokens_per_call") {
				t.Errorf("%q: error = %v, want one about max_tokens_per_call", tc.grader, err)
			}
		} else if err != nil || cfg.Grader.MaxTokensPerCall != tc.want {
			t.Errorf("%q: got %+v, %v; want max_tokens_per_call %d", tc.grader, cfg, err, tc.want)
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
