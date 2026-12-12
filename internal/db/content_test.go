package db

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func writeTree(t *testing.T, files map[string]string) string {
	dir := t.TempDir()
	for name, body := range files {
		p := filepath.Join(dir, filepath.FromSlash(name))
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// assignment is a valid assignment.toml, with extra top-level keys.
func assignment(extra string) string {
	return extra + validAssignment
}

const validAssignment = `
title = "A1"
due = 2026-12-20T23:59:00-05:00
[[problems]]
id = "1"
points = 5
statement = "Prove it."
`

func TestLoadInheritance(t *testing.T) {
	dir := writeTree(t, map[string]string{
		"grader.md": "global prompt",
		"courses/cs/course.toml": `
name = "CS 1: Intro"
code = "CS 1"`,
		"courses/cs/grader.md":          "course prompt",
		"courses/cs/a1/assignment.toml": assignment(""),
		"adhoc/w/assignment.toml":       assignment(`code = "Warm-up"`),
		"adhoc/w/figs/tree.svg":         "<svg/>",
		"adhoc/w/.DS_Store":             "junk",
	})
	c, err := LoadContent(dir)
	if err != nil {
		t.Fatal(err)
	}
	a := c.Assignment("cs", "a1")
	if a == nil || a.Code != "CS 1" {
		t.Fatalf("course assignment: %+v", a)
	}
	if a.Course.GraderPrompt != "course prompt" {
		t.Errorf("course prompt: %q", a.Course.GraderPrompt)
	}
	w := c.Assignment(AdhocID, "w")
	if w == nil || w.Code != "Warm-up" || w.Course.GraderPrompt != "global prompt" {
		t.Fatalf("ad-hoc assignment: %+v", w)
	}
	if len(w.Files) != 1 || string(w.Files["figs/tree.svg"]) != "<svg/>" {
		t.Errorf("ad-hoc files: %v", w.Files)
	}
}

func TestLoadErrors(t *testing.T) {
	dir := writeTree(t, map[string]string{
		"courses/cs/course.toml":        `name = "CS"`,
		"courses/graded/course.toml":    "name = \"G\"\n[grader]\nmodel = \"m\"",
		"courses/delayed/course.toml":   "name = \"D\"\ngrade_delay = \"3h\"",
		"courses/nameless/course.toml":  `code = "X"`,
		"courses/cs/a1/assignment.toml": assignment(`grade_delay = "1h"`),
		"courses/cs/a2/assignment.toml": strings.Replace(assignment(""), `points = 5`, `points = 0.3`, 1),
		"courses/cs/a3/assignment.toml": assignment("typo = 1"),
		"courses/cs/a4/assignment.toml": assignment(""),
		"courses/cs/a5/assignment.toml": assignment("") + "bonus = true",
	})
	c, err := LoadContent(dir)
	if err == nil {
		t.Fatal("expected errors")
	}
	for _, want := range []string{"grader.md: missing", "half points", "must not be a bonus", "unknown keys: typo", "unknown keys: grader", "unknown keys: grade_delay", "name is required"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("errors don't mention %q:\n%v", want, err)
		}
	}
	if c.Course("graded") != nil || c.Course("delayed") != nil {
		t.Error("a course with [grader] or grade_delay was loaded")
	}
	if c.Course("nameless") != nil {
		t.Error("a course without a name was loaded")
	}
	if got := len(c.Course("cs").Assignments); got != 1 {
		t.Errorf("%d valid assignments loaded, want 1 (a1 sets grade_delay)", got)
	}
}

func TestCreateContentDir(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "content")
	prompt := filepath.Join(dir, "grader.md")
	want := []string{dir, filepath.Join(dir, "courses"), filepath.Join(dir, "adhoc"), prompt}
	if created, err := CreateContentDir(dir, "default"); err != nil || !slices.Equal(created, want) {
		t.Fatalf("CreateContentDir = %v, %v; want %v", created, err, want)
	}
	if _, err := LoadContent(dir); err != nil {
		t.Errorf("the new content is invalid: %v", err)
	}

	// Only what's missing is made again.
	if err := os.WriteFile(prompt, []byte("mine"), 0o600); err != nil {
		t.Fatal(err)
	}
	adhoc := filepath.Join(dir, "adhoc")
	if err := os.Remove(adhoc); err != nil {
		t.Fatal(err)
	}
	if created, err := CreateContentDir(dir, "default"); err != nil || !slices.Equal(created, []string{adhoc}) {
		t.Errorf("second CreateContentDir = %v, %v", created, err)
	}
	if b, _ := os.ReadFile(prompt); string(b) != "mine" {
		t.Errorf("the prompt was overwritten: %q", b)
	}
}
