package web

import (
	"bytes"
	"context"
	"io"
	"log"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jo3-l/lonemark/internal/assignmenttypst"
	"github.com/jo3-l/lonemark/internal/config"
	"github.com/jo3-l/lonemark/internal/db"
	"github.com/jo3-l/lonemark/internal/llmgrader"
)

var testDue = time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)

// testSite is a site with one assignment, c/a, due at testDue. It uses the real
// database and typst.
type testSite struct {
	*Server
	t   *testing.T
	now time.Time // starts an hour before testDue
}

func newTestSite(t *testing.T) *testSite {
	t.Helper()
	if _, err := exec.LookPath("typst"); err != nil {
		t.Skip("typst not installed")
	}
	dir := t.TempDir()
	site := &testSite{t: t, now: testDue.Add(-time.Hour)}
	dbPath := filepath.Join(dir, "lonemark.db")
	if _, err := db.CreateSQLiteDB(dbPath); err != nil {
		t.Fatal(err)
	}
	d, err := db.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	renderer, err := assignmenttypst.NewRenderer("typst", filepath.Join(dir, "cache"), "")
	if err != nil {
		t.Fatal(err)
	}
	site.Server = NewServer(d, renderer, log.New(io.Discard, "", 0))
	site.Now = func() time.Time { return site.now }
	if err := d.SaveCourse(&db.Course{ID: "c", Name: "Course"}); err != nil {
		t.Fatal(err)
	}
	err = d.CreateAssignment(&db.Assignment{
		ID: "a", Course: &db.Course{ID: "c"}, Title: "Homework", Num: int64(1), Due: testDue,
		Problems: []db.Problem{{ID: "1", Points: 4, Statement: "Original statement."}},
	}, nil, site.now)
	if err != nil {
		t.Fatal(err)
	}
	return site
}

func (site *testSite) get(path string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	site.Handler().ServeHTTP(w, httptest.NewRequest("GET", path, nil))
	return w
}

// submit uploads the assignment's template with answer filled in.
func (site *testSite) submit(answer string) *httptest.ResponseRecorder {
	site.t.Helper()
	a, err := site.db.Assignment("c/a")
	if err != nil {
		site.t.Fatal(err)
	}
	src := strings.Replace(assignmenttypst.Template(a), assignmenttypst.EmptySolution, "#solution["+answer+"]", 1)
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

// Editing an assignment after submitting keeps the answers, which are
// shown and graded with the current version. Grading uses the fake LLM.
func TestEditedAfterSubmitting(t *testing.T) {
	t.Parallel()
	site := newTestSite(t)
	if w := site.submit("My complete answer."); w.Code != http.StatusSeeOther {
		t.Fatalf("submitting: status %d: %s", w.Code, w.Body)
	}
	site.expect("submitted", []string{"My complete answer", "Original statement"}, nil)

	// The submission still has the old number in its header.
	edited := site.mustAssignment("c/a")
	edited.Num, edited.Problems[0].Statement = int64(22), "Edited statement."
	if err := site.db.UpdateAssignment(edited, nil, site.now); err != nil {
		t.Fatal(err)
	}
	has := []string{"My complete answer", "Edited statement"}
	hasNot := []string{"Original statement", "Could not read", "couldn't be rendered"}
	site.expect("open", append(has, `class="sb tbd"`), hasNot)

	site.now = testDue.Add(time.Minute)
	site.expect("closed", append(has, `class="sb tbd"`), hasNot)

	cfg := &config.Config{Grader: config.GraderConfig{Provider: "fake", DefaultPrompt: "Grade.", MaxCallsPerProblem: 3}}
	g := llmgrader.NewWorker(site.db, cfg, site.log, io.Discard)
	site.now = testDue.Add(time.Hour)
	g.Now = site.Now
	g.GradeDueAssignments(context.Background())
	site.expect("returned", append(has, "Fake grader", "3.5/4", "88%", `class="sb part"`), hasNot)
}

func TestNothingSubmitted(t *testing.T) {
	t.Parallel()
	site := newTestSite(t)
	site.expect("open", []string{"Not submitted yet", "No answer submitted", `class="sb tbd"`}, nil)
	site.now = testDue.Add(time.Minute)
	site.expect("closed", []string{"nothing submitted", "No answer submitted", "0%", `class="sb zero"`}, nil)
}

// An upload counts if it arrives before the deadline, even if the deadline
// passes while it's being checked.
func TestSubmitAcrossDeadline(t *testing.T) {
	t.Parallel()
	site := newTestSite(t)
	receivedAt := testDue.Add(-time.Second)
	site.now = receivedAt
	site.Now = func() time.Time {
		defer func() { site.now = testDue.Add(time.Second) }()
		return site.now
	}
	if w := site.submit("Just in time."); w.Code != http.StatusSeeOther {
		t.Errorf("before the deadline: status %d: %s", w.Code, w.Body)
	}
	w := site.submit("Too late.")
	if w.Code != http.StatusUnprocessableEntity || !strings.Contains(w.Body.String(), "Your previous submission from") {
		t.Errorf("after the deadline: status %d: %s", w.Code, w.Body)
	}
	latest, err := site.db.LatestSubmission("c/a")
	if err != nil {
		t.Fatal(err)
	}
	if latest == nil || !latest.SubmittedAt.Equal(receivedAt) {
		t.Errorf("latest submission = %+v, want the one received at %v", latest, receivedAt)
	}
}

// Pages that can't read the database fail, rather than show work as missing.
func TestDatabaseError(t *testing.T) {
	t.Parallel()
	site := newTestSite(t)
	site.db.Close()
	for _, path := range []string{"/", "/c/c", "/a/c/a"} {
		if w := site.get(path); w.Code != http.StatusInternalServerError {
			t.Errorf("%s: status %d, want 500", path, w.Code)
		}
	}
}

// A returned assignment can be resubmitted once, within a week.
func TestResubmit(t *testing.T) {
	t.Parallel()
	site := newTestSite(t)
	form := []string{"I understand that I can't undo this", "<h2>Resubmit</h2>"}
	grade := func(points float64) {
		t.Helper()
		latest, err := site.db.LatestSubmission("c/a")
		if err != nil {
			t.Fatal(err)
		}
		err = site.db.StartGrading(latest.ID, &db.SubmissionGradingState{GradingStartedAt: site.now, ScheduledReturnAt: site.now,
			Problems: []*db.ProblemGradingState{{ProblemID: "1"}}})
		if err != nil {
			t.Fatal(err)
		}
		if err := site.db.SaveProblemResult(latest.ID, "1", &db.ProblemResult{EarnedPoints: points}); err != nil {
			t.Fatal(err)
		}
	}
	refuse := func(want, answer string) {
		t.Helper()
		if w := site.submit(answer); w.Code != http.StatusUnprocessableEntity || !strings.Contains(w.Body.String(), want) {
			t.Errorf("submitting %q: status %d, want an error with %q", answer, w.Code, want)
		}
	}

	if w := site.submit("First answer."); w.Code != http.StatusSeeOther {
		t.Fatalf("submitting: status %d: %s", w.Code, w.Body)
	}
	site.now = testDue.Add(time.Hour)
	site.expect("grading", nil, form)
	refuse("the deadline has passed", "Too late.")
	grade(1)
	returnedAt := site.now
	site.expect("returned", append(form, "First answer", "25%", "is capped at 75%, or"), nil)

	site.now = returnedAt.Add(7 * 24 * time.Hour)
	site.expect("after a week", []string{"First answer"}, form)
	refuse("the time to resubmit is over", "Too late.")

	// A refused upload doesn't use up the attempt.
	site.now = returnedAt.Add(time.Hour)
	refuse("Fix the error below", "#undefined-name")
	w := site.submit("Second answer.")
	if w.Code != http.StatusSeeOther {
		t.Fatalf("resubmitting: status %d: %s", w.Code, w.Body)
	}
	if body := site.get("/a/c/a?ok").Body.String(); !strings.Contains(body, "Resubmission received") {
		t.Error("the page doesn't say that the resubmission was received")
	}
	site.expect("regrading", []string{"Second answer", "resubmitted"}, append(form, "First answer", "25%", "Resubmission received"))
	refuse("already resubmitted", "Third answer.")

	grade(4)
	site.expect("returned again", []string{"Second answer", "75%", "3/4", "Resubmission graded 4/4, capped at 75%."}, append(form, "First answer"))
	refuse("already resubmitted", "Third answer.")
}
