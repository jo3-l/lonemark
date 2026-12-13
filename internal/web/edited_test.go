package web

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"log"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jo3-l/lonemark/internal/answerfile"
	"github.com/jo3-l/lonemark/internal/config"
	"github.com/jo3-l/lonemark/internal/db"
	"github.com/jo3-l/lonemark/internal/llmgrader"
	"github.com/jo3-l/lonemark/internal/typstcommon"
	"github.com/jo3-l/lonemark/internal/typsthtml"
)

// Editing an assignment's file after submitting keeps the answers, which are
// shown and graded with the current version. This goes through the real
// database, grader (with the fake LLM) and typst.
func TestEditedAfterSubmitting(t *testing.T) {
	if _, err := exec.LookPath("typst"); err != nil {
		t.Skip("typst not installed")
	}
	dir := t.TempDir()
	due := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	write := func(name, body string) {
		t.Helper()
		p := filepath.Join(dir, "content", name)
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	writeAssignment := func(num int, statement string) {
		write("courses/c/a/assignment.toml", fmt.Sprintf(
			"title = \"Homework\"\nnum = %d\ndue = %s\n[[problems]]\nid = \"1\"\npoints = 4\nstatement = %q\n",
			num, due.Format(time.RFC3339), statement))
	}
	write("grader.md", "Grade.")
	write("courses/c/course.toml", `name = "Course"`)
	writeAssignment(1, "Original statement.")

	dbPath := filepath.Join(dir, "lonemark.db")
	if _, err := db.CreateSQLiteDB(dbPath); err != nil {
		t.Fatal(err)
	}
	d, err := db.Open(filepath.Join(dir, "content"), dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	common, err := typsthtml.ReadTree(typstcommon.Files())
	if err != nil {
		t.Fatal(err)
	}
	renderer, err := NewTypstRenderer("typst", filepath.Join(dir, "cache"), common)
	if err != nil {
		t.Fatal(err)
	}
	logger := log.New(io.Discard, "", 0)
	now := due.Add(-time.Hour)
	clock := func() time.Time { return now }
	s := NewServer(d, renderer, logger)
	s.Now = clock
	get := func() string {
		t.Helper()
		w := httptest.NewRecorder()
		s.Handler().ServeHTTP(w, httptest.NewRequest("GET", "/a/c/a", nil))
		if w.Code != http.StatusOK {
			t.Fatalf("status %d: %s", w.Code, w.Body)
		}
		return w.Body.String()
	}
	expect := func(when string, has, hasNot []string) {
		t.Helper()
		page := get()
		for _, x := range has {
			if !strings.Contains(page, x) {
				t.Errorf("%s: the page lacks %q", when, x)
			}
		}
		for _, x := range hasNot {
			if strings.Contains(page, x) {
				t.Errorf("%s: the page has %q", when, x)
			}
		}
	}

	c, _ := d.Content()
	src := strings.Replace(answerfile.Template(c.Assignment("c", "a")), answerfile.EmptySolution, "#solution[My complete answer.]", 1)
	submit := func(src string) *httptest.ResponseRecorder {
		var form bytes.Buffer
		mw := multipart.NewWriter(&form)
		fw, _ := mw.CreateFormFile("files", "hw.typ")
		io.WriteString(fw, src)
		mw.Close()
		req := httptest.NewRequest("POST", "/a/c/a/submit", &form)
		req.Header.Set("Content-Type", mw.FormDataContentType())
		w := httptest.NewRecorder()
		s.Handler().ServeHTTP(w, req)
		return w
	}
	w := submit(src)
	if w.Code != http.StatusSeeOther {
		t.Fatalf("submitting: status %d: %s", w.Code, w.Body)
	}

	answer := []string{"My complete answer"}
	expect("submitted", append(answer, "Original statement"), nil)

	// The submission still has the old number in its header.
	writeAssignment(22, "Edited statement.")
	bad := []string{"Original statement", "Could not read", "couldn't be rendered"}
	expect("open", append(answer, "Edited statement"), bad)

	// The deadline passes while an upload is being checked: it isn't saved.
	before, err := d.LatestSubmission("c/a")
	if err != nil {
		t.Fatal(err)
	}
	now = due.Add(-time.Second)
	s.Now = func() time.Time {
		defer func() { now = due.Add(time.Second) }()
		return now
	}
	w = submit(strings.Replace(src, "My complete answer.", "Too late.", 1))
	if w.Code != http.StatusUnprocessableEntity || !strings.Contains(w.Body.String(), "The deadline passed before") {
		t.Errorf("submitting across the deadline: status %d: %s", w.Code, w.Body)
	}
	after, err := d.LatestSubmission("c/a")
	if err != nil {
		t.Fatal(err)
	}
	if *after != *before {
		t.Errorf("submitting across the deadline saved %+v", after)
	}
	s.Now = clock

	now = due.Add(time.Minute)
	expect("closed", append(answer, "Edited statement"), bad)

	cfg := &config.Config{Grader: config.GraderConfig{Provider: "fake", MaxCallsPerProblem: 3}}
	g := llmgrader.NewWorker(d, cfg, logger, io.Discard)
	g.Now = clock
	if next, _ := g.GradeDueAssignments(context.Background(), 0); !next.IsZero() {
		t.Fatalf("grading didn't finish; next = %v", next)
	}
	expect("returned", append(answer, "Edited statement", "Fake grader", "3.5/4"), bad)
}
