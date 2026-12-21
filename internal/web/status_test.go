package web

import (
	"testing"
	"time"

	"github.com/jo3-l/lonemark/internal/db"
)

func TestProgressOf(t *testing.T) {
	due := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	a := &db.Assignment{Due: due, Problems: []db.Problem{{ID: "1", Points: 4}}}
	first := &db.Submission{ID: 1, SubmittedAt: due.Add(-time.Hour)}
	second := &db.Submission{ID: 2, SubmittedAt: due.Add(-time.Minute)}
	graded := &db.SubmissionGradingState{ScheduledReturnAt: due.Add(2 * time.Hour),
		Problems: []*db.ProblemGradingState{{ProblemID: "1", Result: &db.ProblemResult{EarnedPoints: 3}}}}

	stopped := &db.SubmissionGradingState{ScheduledReturnAt: due.Add(2 * time.Hour),
		Problems: []*db.ProblemGradingState{{ProblemID: "1", GaveUp: true}}}

	tests := []struct {
		name   string
		latest *db.Submission
		st     *db.SubmissionGradingState
		now    time.Time
		status status
		sub    int64 // 0 if no submission
		missed bool
		score  float64
	}{
		{"open", first, nil, due.Add(-time.Minute), statusOpen, 1, false, 0},
		{"closed, grading not started", second, nil, due.Add(90 * time.Minute), statusGrading, 2, false, 0},
		{"graded, not yet returned", second, graded, due.Add(90 * time.Minute), statusGrading, 2, false, 0},
		{"returned", second, graded, due.Add(3 * time.Hour), statusReturned, 2, false, 3},
		{"given up", second, stopped, due.Add(3 * time.Hour), statusGrading, 2, false, 0},
		{"missed", nil, nil, due.Add(90 * time.Minute), statusGrading, 0, true, 0},
	}
	for _, tc := range tests {
		p := progressOf(a, submissionState{Latest: tc.latest, Grading: tc.st}, tc.now)
		sub := int64(0)
		if p.Submission != nil {
			sub = p.Submission.ID
		}
		if p.Status != tc.status || sub != tc.sub || p.Missed != tc.missed || p.Score != tc.score || p.Stuck != (tc.st == stopped) {
			t.Errorf("%s: got %+v", tc.name, p)
		}
	}
}

func TestBonusTotals(t *testing.T) {
	due := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	a := &db.Assignment{Due: due, Problems: []db.Problem{{ID: "1", Points: 10}, {ID: "2", Points: 4, Bonus: true}}}
	if p := progressOf(a, submissionState{}, due.Add(-time.Hour)); p.Points != 10 || p.Bonus != 4 {
		t.Errorf("open: got %+v", p)
	}
	submission := &db.Submission{ID: 1, SubmittedAt: due.Add(-time.Hour)}
	for _, tc := range []struct{ bonus, want float64 }{{0, 9}, {3, 12}} {
		st := &db.SubmissionGradingState{ScheduledReturnAt: due, Problems: []*db.ProblemGradingState{
			{ProblemID: "1", Result: &db.ProblemResult{EarnedPoints: 9}},
			{ProblemID: "2", Result: &db.ProblemResult{EarnedPoints: tc.bonus}}}}
		p := progressOf(a, submissionState{Latest: submission, Grading: st}, due.Add(time.Hour))
		if p.Score != tc.want || p.Points != 10 {
			t.Errorf("bonus %v: got %v/%v, want %v/10", tc.bonus, p.Score, p.Points, tc.want)
		}
	}
}

func TestResubmissionScore(t *testing.T) {
	due := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	a := &db.Assignment{Due: due, Problems: []db.Problem{{ID: "1", Points: 10}, {ID: "2", Points: 10}, {ID: "added", Points: 10}}}
	graded := func(points map[string]float64) *db.SubmissionGradingState {
		st := &db.SubmissionGradingState{ScheduledReturnAt: due}
		for id, earned := range points {
			st.Problems = append(st.Problems, &db.ProblemGradingState{ProblemID: id, Result: &db.ProblemResult{EarnedPoints: earned}})
		}
		return st
	}
	p := progressOf(a, submissionState{
		Latest:          &db.Submission{ID: 2, SubmittedAt: due.Add(time.Hour), IsResubmission: true},
		Grading:         graded(map[string]float64{"1": 10, "2": 6, "added": 10}),
		OriginalGrading: graded(map[string]float64{"1": 4, "2": 9}),
	}, due.Add(2*time.Hour))
	if want := 7.5 + 6 + 10; p.Score != want || p.CanResubmit {
		t.Errorf("got %+v; want the score %v, and no way to resubmit again", p, want)
	}
	for i, want := range []string{"Resubmission graded 10/10, capped at 75%.", "", ""} {
		problem := a.Problems[i]
		if got := p.scoreNote(problem, p.result(problem.ID)); got != want {
			t.Errorf("problem %s: note %q, want %q", problem.ID, got, want)
		}
	}
	better := &db.ProblemResult{EarnedPoints: 10}
	if got, want := p.scoreNote(a.Problems[1], better), "Resubmission graded 10/10, capped at the original score."; got != want {
		t.Errorf("above the original score: note %q, want %q", got, want)
	}
}
