package web

import (
	"context"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/jo3-l/lonemark/internal/config"
	"github.com/jo3-l/lonemark/internal/db"
	"github.com/jo3-l/lonemark/internal/llmgrader"
)

func TestSummarizeGrading(t *testing.T) {
	due := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	returnAt := due.Add(2 * time.Hour)
	beforeReturn, afterReturn := due.Add(time.Hour), due.Add(3*time.Hour)
	a := &db.Assignment{Due: due, Problems: []db.Problem{{ID: "1", Points: 4}, {ID: "2", Points: 4}}}
	submission := &db.Submission{ID: 1, SubmittedAt: due.Add(-time.Hour)}
	grading := func(second db.ProblemGradingState) *db.AssignmentGradingState {
		second.ProblemID = "2"
		return &db.AssignmentGradingState{GradedSubmission: submission, ScheduledReturnAt: returnAt,
			Problems: []*db.ProblemGradingState{{ProblemID: "1", Result: &db.ProblemResult{EarnedPoints: 3}}, &second}}
	}
	returns := "Results are returned " + formatDue(returnAt) + "."

	for _, tc := range []struct {
		name   string
		latest *db.Submission
		state  *db.AssignmentGradingState
		now    time.Time
		want   gradingSummary
	}{
		{"open", submission, nil, due.Add(-time.Minute),
			gradingSummary{Title: "Not graded yet", Message: "Grading starts after the deadline."}},
		{"nothing submitted", nil, nil, beforeReturn, gradingSummary{Title: "Nothing was submitted"}},
		{"not started", submission, nil, beforeReturn, gradingSummary{Title: "Grading in progress"}},
		{"in progress", submission, grading(db.ProblemGradingState{}), beforeReturn,
			gradingSummary{Title: "Grading in progress", Message: returns}},
		{"late", submission, grading(db.ProblemGradingState{}), afterReturn,
			gradingSummary{Title: "Grading in progress", Message: "Results are returned once grading finishes."}},
		{"retrying", submission, grading(db.ProblemGradingState{LastGradingError: "bad key"}), beforeReturn,
			gradingSummary{Title: "Grading in progress", Message: returns, RetryError: "bad key"}},
		{"gave up", submission, grading(db.ProblemGradingState{LastGradingError: "refused", GaveUp: true}), beforeReturn,
			gradingSummary{Title: "Grading needs attention", GaveUp: []problemFailure{{"2", "refused"}}, CanRegradeFailed: true}},
		{"graded, not returned", submission, grading(db.ProblemGradingState{Result: &db.ProblemResult{}}), beforeReturn,
			gradingSummary{Title: "Graded", Message: returns, CanReturnNow: true}},
		{"returned", submission, grading(db.ProblemGradingState{Result: &db.ProblemResult{}}), afterReturn,
			gradingSummary{Title: "Graded", CanRegradeAll: true}},
	} {
		p := progressOf(a, tc.latest, tc.state, tc.now)
		if got := summarizeGrading(p, tc.state, tc.now); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s: got %+v, want %+v", tc.name, got, tc.want)
		}
	}
}

// Scores and feedback are on the submission page only once they're returned, and
// regrading discards them.
func TestAdminSubmission(t *testing.T) {
	t.Parallel()
	const path = "/admin/a/c/a/submission"
	site := newTestSite(t)
	expect := func(when string, has, hasNot []string) {
		t.Helper()
		w := site.get(path)
		if w.Code != http.StatusOK {
			t.Fatalf("%s: status %d: %s", when, w.Code, w.Body)
		}
		for _, x := range has {
			if !strings.Contains(w.Body.String(), x) {
				t.Errorf("%s: the page lacks %q", when, x)
			}
		}
		for _, x := range hasNot {
			if strings.Contains(w.Body.String(), x) {
				t.Errorf("%s: the page has %q", when, x)
			}
		}
	}
	results := []string{"Fake grader", "3.5/4"}

	if strings.Contains(site.get("/admin").Body.String(), path) {
		t.Error("the admin home page links to a submission before there is one")
	}
	if w := site.submit("My complete answer."); w.Code != http.StatusSeeOther {
		t.Fatalf("submitting: status %d: %s", w.Code, w.Body)
	}
	for _, page := range []string{"/admin", "/admin/c/c", "/admin/a/c/a"} {
		if !strings.Contains(site.get(page).Body.String(), path) {
			t.Errorf("%s doesn't link to the submission", page)
		}
	}
	expect("open", []string{"My complete answer", "Not graded yet"}, nil)

	cfg := &config.Config{
		GradeDelay: config.Duration{Duration: 2 * time.Hour},
		Grader:     config.GraderConfig{Provider: "fake", DefaultPrompt: "Grade.", MaxCallsPerProblem: 3},
	}
	grader := llmgrader.NewWorker(site.db, cfg, site.log, io.Discard)
	grader.Now = site.Now
	site.now = testDue.Add(time.Hour)
	grader.GradeDueAssignments(context.Background())
	expect("graded", []string{"My complete answer", "Results are returned", "Return results now"}, append(results, "Regrade"))
	site.now = testDue.Add(3 * time.Hour)
	expect("returned", append(results, "My complete answer", "Regrade all problems"), []string{"Regrade failed problems", "Return results now"})

	site.mustAccept(path+"/regrade-all", nil)
	expect("regrading", []string{"My complete answer", "Grading in progress"}, results)
	grader.GradeDueAssignments(context.Background())
	expect("regraded", results, nil)
}

func TestAdminReturnNow(t *testing.T) {
	t.Parallel()
	site := newTestSite(t)
	if w := site.submit("My answer."); w.Code != http.StatusSeeOther {
		t.Fatalf("submitting: status %d: %s", w.Code, w.Body)
	}
	latest, err := site.db.LatestSubmission("c/a")
	if err != nil {
		t.Fatal(err)
	}
	site.now = testDue.Add(time.Hour)
	err = site.db.StartGrading("c/a", &db.AssignmentGradingState{GradedSubmission: latest, GradingStartedAt: site.now,
		ScheduledReturnAt: testDue.Add(24 * time.Hour), Problems: []*db.ProblemGradingState{{ProblemID: "1"}}})
	if err != nil {
		t.Fatal(err)
	}
	err = site.db.SaveProblemResult("c/a", "1", &db.ProblemResult{EarnedPoints: 3, FeedbackSummary: "Nice proof"})
	if err != nil {
		t.Fatal(err)
	}
	site.expect("before returning", nil, []string{"Nice proof"})
	site.mustAccept("/admin/a/c/a/submission/return-now", nil)
	site.expect("after returning", []string{"Nice proof"}, nil)
}

func TestAdminRegradeFailed(t *testing.T) {
	t.Parallel()
	site := newTestSite(t)
	if w := site.submit("My answer."); w.Code != http.StatusSeeOther {
		t.Fatalf("submitting: status %d: %s", w.Code, w.Body)
	}
	site.now = testDue.Add(time.Hour)
	latest, err := site.db.LatestSubmission("c/a")
	if err != nil {
		t.Fatal(err)
	}
	err = site.db.StartGrading("c/a", &db.AssignmentGradingState{GradedSubmission: latest, GradingStartedAt: site.now, ScheduledReturnAt: site.now,
		Problems: []*db.ProblemGradingState{{ProblemID: "1"}}})
	if err != nil {
		t.Fatal(err)
	}
	if err := site.db.SaveProblemError("c/a", "1", "the model refused", true); err != nil {
		t.Fatal(err)
	}
	body := site.get("/admin/a/c/a/submission").Body.String()
	for _, x := range []string{"Grading needs attention", "the model refused", "Regrade failed problems"} {
		if !strings.Contains(body, x) {
			t.Errorf("the page lacks %q", x)
		}
	}
	if strings.Contains(body, "Regrade all problems") {
		t.Error("the page offers to regrade all problems before results are returned")
	}
	site.mustAccept("/admin/a/c/a/submission/regrade-failed", nil)
	state, err := site.db.GradingState("c/a")
	if err != nil {
		t.Fatal(err)
	}
	if state.NeedsAttention() || state.GradedSubmission == nil || state.GradedSubmission.ID != latest.ID {
		t.Errorf("state = %+v; want the same submission, to be graded again", state)
	}
}
