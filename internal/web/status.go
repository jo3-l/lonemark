package web

import (
	"time"

	"github.com/jo3-l/lonemark/internal/db"
)

type status int

const (
	open     status = iota // before the deadline
	grading                // after the deadline, not yet returned
	returned               // result visible
)

// progress is where an assignment stands for the student.
type progress struct {
	Status     status
	Assignment *db.Assignment             // once grading starts, with the points it's graded out of
	Submission *db.Submission             // latest upload; once grading starts, the graded one
	Grading    *db.AssignmentGradingState // set when returned
	Missed     bool                       // past due with nothing submitted
	Stuck      bool                       // grading, but it needs someone's attention to finish
	Score      float64                    // known when Scored()
	Points     float64                    // what the score is out of, excluding bonuses
	Bonus      float64                    // bonus points available
}

// Scored reports whether the final score is known: returned, or missed
// (nothing to grade).
func (p progress) Scored() bool { return p.Status == returned || p.Missed }

// progress reads where an assignment stands.
func (s *Server) progress(a *db.Assignment) progress {
	subs, err := s.db.Submissions(a.Key())
	if err != nil {
		s.log.Printf("%s: %v", a.Key(), err)
	}
	st, err := s.db.GradingState(a.Key())
	if err != nil {
		s.log.Printf("%s: %v", a.Key(), err)
	}
	return progressOf(a, subs, st, s.Now())
}

// shownSubmission is the submission that a's page is about at now, or nil:
// the latest one, and once grading starts the graded one.
func shownSubmission(a *db.Assignment, subs []db.Submission, st *db.AssignmentGradingState, now time.Time) *db.Submission {
	if st == nil || now.Before(a.Due) {
		return db.LatestSubmission(subs, a.Due)
	}
	return db.FindSubmission(subs, st.GradedSubmissionID)
}

// progressOf is where a stands at now, given its submissions (oldest first)
// and grading state (nil if grading hasn't started).
func progressOf(a *db.Assignment, subs []db.Submission, st *db.AssignmentGradingState, now time.Time) progress {
	p := progress{Assignment: a, Submission: shownSubmission(a, subs, st, now)}
	if now.Before(a.Due) {
		p.Status = open
		p.Points, p.Bonus = a.TotalPoints()
		return p
	}

	p.Status = grading
	p.Missed = p.Submission == nil
	if st != nil {
		p.Assignment = st.WithGradedPoints(a)
		p.Stuck = st.NeedsAttention()
	}
	p.Points, p.Bonus = p.Assignment.TotalPoints()
	if st != nil && st.Returned(now) {
		p.Status, p.Grading = returned, st
		p.Score, p.Points = st.Totals(a)
	}
	return p
}
