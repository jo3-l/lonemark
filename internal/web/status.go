package web

import (
	"time"

	"github.com/jo3-l/lonemark/internal/db"
)

type status int

const (
	statusOpen     status = iota // before the deadline
	statusGrading                // after the deadline, not yet returned
	statusReturned               // result visible
)

// progress is where an assignment stands for the student.
type progress struct {
	Status     status
	Assignment *db.Assignment
	Submission *db.Submission             // the latest one, or nil if nothing was submitted
	Grading    *db.SubmissionGradingState // set when returned
	Missed     bool                       // past due with nothing submitted
	Stuck      bool                       // grading, but it needs someone's attention to finish
	Score      float64                    // known when Scored()
	Points     float64                    // what the score is out of, excluding bonuses
	Bonus      float64                    // bonus points available
}

// Scored reports whether the final score is known: returned, or missed
// (nothing to grade).
func (p progress) Scored() bool { return p.Status == statusReturned || p.Missed }

// result returns the student's result for a problem, or nil if results aren't
// visible yet or the problem wasn't graded.
func (p progress) result(problemID string) *db.ProblemResult {
	if p.Grading == nil {
		return nil
	}
	if st := p.Grading.Problem(problemID); st != nil {
		return st.Result
	}
	return nil
}

// progress reads where an assignment stands at now.
func (s *Server) progress(a *db.Assignment, now time.Time) (progress, error) {
	latest, st, err := s.latestSubmission(a)
	if err != nil {
		return progress{}, err
	}
	return progressOf(a, latest, st, now), nil
}

// latestSubmission reads the latest submission to an assignment and its grading
// state. The submission is nil if nothing was submitted, and the state is nil if
// its grading hasn't started.
func (s *Server) latestSubmission(a *db.Assignment) (*db.Submission, *db.SubmissionGradingState, error) {
	latest, err := s.db.LatestSubmission(a.Key())
	if err != nil || latest == nil {
		return nil, nil, err
	}
	st, err := s.db.GradingState(latest.ID)
	return latest, st, err
}

// progressOf is where a stands at now, given its latest submission (nil if
// nothing was submitted) and its grading state (nil if grading hasn't started).
func progressOf(a *db.Assignment, latest *db.Submission, st *db.SubmissionGradingState, now time.Time) progress {
	p := progress{Assignment: a, Submission: latest}
	p.Points, p.Bonus = a.TotalPoints()
	if now.Before(a.Due) {
		p.Status = statusOpen
		return p
	}

	p.Status = statusGrading
	if st != nil {
		p.Stuck = st.NeedsAttention()
		if st.ResultsVisibleAt(now) {
			p.Status, p.Grading = statusReturned, st
			p.Score = st.EarnedPoints()
		}
	}
	p.Missed = p.Submission == nil
	return p
}
