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
)

var testDue = time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)

// testSite is a site with one assignment, c/a, due at testDue. It uses the real
// database and typst.
type testSite struct {
	*Server
	t          *testing.T
	contentDir string
	now        time.Time // starts an hour before testDue
}

func newTestSite(t *testing.T) *testSite {
	t.Helper()
	if _, err := exec.LookPath("typst"); err != nil {
		t.Skip("typst not installed")
	}
	dir := t.TempDir()
	site := &testSite{t: t, contentDir: filepath.Join(dir, "content"), now: testDue.Add(-time.Hour)}
	site.writeContent("grader.md", "Grade.")
	site.writeContent("courses/c/course.toml", `name = "Course"`)
	site.writeAssignment(1, "Original statement.")

	dbPath := filepath.Join(dir, "lonemark.db")
	if _, err := db.CreateSQLiteDB(dbPath); err != nil {
		t.Fatal(err)
	}
	d, err := db.Open(site.contentDir, dbPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	renderer, err := NewTypstRenderer("typst", filepath.Join(dir, "cache"), typstcommon.Files())
	if err != nil {
		t.Fatal(err)
	}
	site.Server = NewServer(d, renderer, log.New(io.Discard, "", 0))
	site.Now = func() time.Time { return site.now }
	return site
}

func (site *testSite) writeContent(name, body string) {
	site.t.Helper()
	p := filepath.Join(site.contentDir, name)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		site.t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		site.t.Fatal(err)
	}
}

func (site *testSite) writeAssignment(num int, statement string) {
	site.t.Helper()
	site.writeContent("courses/c/a/assignment.toml", fmt.Sprintf(
		"title = \"Homework\"\nnum = %d\ndue = %s\n[[problems]]\nid = \"1\"\npoints = 4\nstatement = %q\n",
		num, testDue.Format(time.RFC3339), statement))
}

func (site *testSite) get(path string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	site.Handler().ServeHTTP(w, httptest.NewRequest("GET", path, nil))
	return w
}

// submit uploads the assignment's template with answer filled in.
func (site *testSite) submit(answer string) *httptest.ResponseRecorder {
	site.t.Helper()
	c, err := site.db.Content()
	if err != nil {
		site.t.Fatal(err)
	}
	src := strings.Replace(answerfile.Template(c.Assignment("c", "a")), answerfile.EmptySolution, "#solution["+answer+"]", 1)
	var form bytes.Buffer
	mw := multipart.NewWriter(&form)
	fw, _ := mw.CreateFormFile("files", "hw.typ")
	io.WriteString(fw, src)
	mw.Close()
	req := httptest.NewRequest("POST", "/a/c/a/submit", &form)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	w := httptest.NewRecorder()
	site.Handler().ServeHTTP(w, req)
	return w
}

// expect checks what the assignment's page has and doesn't have.
func (site *testSite) expect(when string, has, hasNot []string) {
	site.t.Helper()
	w := site.get("/a/c/a")
	if w.Code != http.StatusOK {
		site.t.Fatalf("%s: status %d: %s", when, w.Code, w.Body)
	}
	for _, x := range has {
		if !strings.Contains(w.Body.String(), x) {
			site.t.Errorf("%s: the page lacks %q", when, x)
		}
	}
	for _, x := range hasNot {
		if strings.Contains(w.Body.String(), x) {
			site.t.Errorf("%s: the page has %q", when, x)
		}
	}
}

// Editing an assignment's file after submitting keeps the answers, which are
// shown and graded with the current version. Grading uses the fake LLM.
func TestEditedAfterSubmitting(t *testing.T) {
	site := newTestSite(t)
	if w := site.submit("My complete answer."); w.Code != http.StatusSeeOther {
		t.Fatalf("submitting: status %d: %s", w.Code, w.Body)
	}
	site.expect("submitted", []string{"My complete answer", "Original statement"}, nil)

	// The submission still has the old number in its header.
	site.writeAssignment(22, "Edited statement.")
	has := []string{"My complete answer", "Edited statement"}
	hasNot := []string{"Original statement", "Could not read", "couldn't be rendered"}
	site.expect("open", append(has, `class="sb tbd"`), hasNot)

	site.now = testDue.Add(time.Minute)
	site.expect("closed", append(has, `class="sb tbd"`), hasNot)

	cfg := &config.Config{Grader: config.GraderConfig{Provider: "fake", MaxCallsPerProblem: 3}}
	g := llmgrader.NewWorker(site.db, cfg, site.log, io.Discard)
	g.Now = site.Now
	if next, _ := g.GradeDueAssignments(context.Background(), 0); !next.IsZero() {
		t.Fatalf("grading didn't finish; next = %v", next)
	}
	site.expect("returned", append(has, "Fake grader", "3.5/4", "88%", `class="sb part"`), hasNot)
}

func TestNothingSubmitted(t *testing.T) {
	site := newTestSite(t)
	site.expect("open", []string{"Not submitted yet", "No answer submitted", `class="sb tbd"`}, nil)
	site.now = testDue.Add(time.Minute)
	site.expect("closed", []string{"nothing submitted", "No answer submitted", "0%", `class="sb zero"`}, nil)
}

// An upload isn't saved if the deadline passes while it's being checked.
func TestSubmitAcrossDeadline(t *testing.T) {
	site := newTestSite(t)
	site.now = testDue.Add(-time.Second)
	site.Now = func() time.Time {
		defer func() { site.now = testDue.Add(time.Second) }()
		return site.now
	}
	w := site.submit("Too late.")
	if w.Code != http.StatusUnprocessableEntity || !strings.Contains(w.Body.String(), "The deadline passed before") {
		t.Errorf("status %d: %s", w.Code, w.Body)
	}
	latest, err := site.db.LatestSubmission("c/a")
	if err != nil {
		t.Fatal(err)
	}
	if latest != nil {
		t.Errorf("saved %+v", latest)
	}
}

// Pages that can't read the database fail, rather than show work as missing.
func TestDatabaseError(t *testing.T) {
	site := newTestSite(t)
	site.db.Close()
	for _, path := range []string{"/", "/c/c", "/a/c/a"} {
		if w := site.get(path); w.Code != http.StatusInternalServerError {
			t.Errorf("%s: status %d, want 500", path, w.Code)
		}
	}
}
