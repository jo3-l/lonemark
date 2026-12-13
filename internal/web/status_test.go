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
	graded := &db.AssignmentGradingState{GradedSubmission: first, ScheduledReturnAt: due.Add(2 * time.Hour),
		Problems: []*db.ProblemGradingState{{ProblemID: "1", Result: &db.ProblemResult{EarnedPoints: 3}}}}

	stopped := &db.AssignmentGradingState{GradedSubmission: first, ScheduledReturnAt: due.Add(2 * time.Hour),
		Problems: []*db.ProblemGradingState{{ProblemID: "1", GaveUp: true}}}

	tests := []struct {
		name   string
		latest *db.Submission
		st     *db.AssignmentGradingState
		now    time.Time
		status status
		sub    int64 // 0 if no submission
		missed bool
		score  float64
	}{
		{"open", first, nil, due.Add(-time.Minute), statusOpen, 1, false, 0},
		{"reopened after grading started", second, graded, due.Add(-time.Minute), statusOpen, 2, false, 0},
		{"closed, grading not started", second, nil, due.Add(90 * time.Minute), statusGrading, 2, false, 0},
		{"graded, not yet returned", second, graded, due.Add(90 * time.Minute), statusGrading, 1, false, 0},
		{"returned", second, graded, due.Add(3 * time.Hour), statusReturned, 1, false, 3},
		{"given up", second, stopped, due.Add(3 * time.Hour), statusGrading, 1, false, 0},
		{"missed", nil, nil, due.Add(90 * time.Minute), statusGrading, 0, true, 0},
	}
	for _, tc := range tests {
		p := progressOf(a, tc.latest, tc.st, tc.now)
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
	if p := progressOf(a, nil, nil, due.Add(-time.Hour)); p.Points != 10 || p.Bonus != 4 {
		t.Errorf("open: got %+v", p)
	}
	submission := &db.Submission{ID: 1, SubmittedAt: due.Add(-time.Hour)}
	for _, tc := range []struct{ bonus, want float64 }{{0, 9}, {3, 12}} {
		st := &db.AssignmentGradingState{GradedSubmission: submission, ScheduledReturnAt: due, Problems: []*db.ProblemGradingState{
			{ProblemID: "1", Result: &db.ProblemResult{EarnedPoints: 9}},
			{ProblemID: "2", Result: &db.ProblemResult{EarnedPoints: tc.bonus}}}}
		p := progressOf(a, submission, st, due.Add(time.Hour))
		if p.Score != tc.want || p.Points != 10 {
			t.Errorf("bonus %v: got %v/%v, want %v/10", tc.bonus, p.Score, p.Points, tc.want)
		}
	}
}
