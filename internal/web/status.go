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
	Status          status
	Assignment      *db.Assignment
	Submission      *db.Submission             // the latest one, or nil if nothing was submitted
	Grading         *db.SubmissionGradingState // set when returned
	OriginalGrading *db.SubmissionGradingState // the original submission's, set when a resubmission is returned
	CanResubmit     bool
	Missed          bool    // past due with nothing submitted
	Stuck           bool    // grading, but it needs someone's attention to finish
	Score           float64 // known when Scored()
	Points          float64 // what the score is out of, excluding bonuses
	Bonus           float64 // bonus points available
}

// Resubmitted reports whether the latest submission is a resubmission.
func (p progress) Resubmitted() bool { return p.Submission != nil && p.Submission.IsResubmission }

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

// countedPoints returns the points that count for a problem with the given
// result. They can be fewer than it earned if the assignment was resubmitted.
func (p progress) countedPoints(problem db.Problem, result *db.ProblemResult) float64 {
	original := p.originalResult(problem.ID)
	if original == nil {
		return result.EarnedPoints
	}
	return db.ResubmissionPoints(original.EarnedPoints, result.EarnedPoints, problem.Points)
}

// originalResult returns the result of a problem in the original submission, or
// nil if the assignment wasn't resubmitted or the problem was added since.
func (p progress) originalResult(problemID string) *db.ProblemResult {
	if p.OriginalGrading == nil {
		return nil
	}
	if st := p.OriginalGrading.Problem(problemID); st != nil {
		return st.Result
	}
	return nil
}

// submissionState is what's stored about the submission to an assignment.
type submissionState struct {
	Latest          *db.Submission             // nil if nothing was submitted
	Grading         *db.SubmissionGradingState // of Latest; nil if it hasn't started
	OriginalGrading *db.SubmissionGradingState // of the original submission; nil unless Latest is a resubmission
}

// progress reads where an assignment stands at now.
func (s *Server) progress(a *db.Assignment, now time.Time) (progress, error) {
	st, err := s.submissionState(a)
	if err != nil {
		return progress{}, err
	}
	return progressOf(a, st, now), nil
}

func (s *Server) submissionState(a *db.Assignment) (submissionState, error) {
	latest, err := s.db.LatestSubmission(a.Key())
	if err != nil || latest == nil {
		return submissionState{}, err
	}
	st := submissionState{Latest: latest}
	st.Grading, err = s.db.GradingState(latest.ID)
	if err != nil {
		return submissionState{}, err
	}
	if latest.IsResubmission {
		original, err := s.db.OriginalSubmission(a.Key())
		if err != nil {
			return submissionState{}, err
		}
		st.OriginalGrading, err = s.db.GradingState(original.ID)
		if err != nil {
			return submissionState{}, err
		}
	}
	return st, nil
}

// progressOf is where a stands at now, given what's stored about its submission.
func progressOf(a *db.Assignment, st submissionState, now time.Time) progress {
	p := progress{Assignment: a, Submission: st.Latest}
	p.Points, p.Bonus = a.TotalPoints()
	if now.Before(a.Due) {
		p.Status = statusOpen
		return p
	}

	p.Status = statusGrading
	p.Missed = st.Latest == nil
	if st.Grading == nil {
		return p
	}
	p.Stuck = st.Grading.NeedsAttention()
	if st.Grading.ResultsVisibleAt(now) {
		p.Status, p.Grading, p.OriginalGrading = statusReturned, st.Grading, st.OriginalGrading
		p.CanResubmit = db.CheckResubmission(st.Latest, st.Grading, now) == nil
		for _, problem := range a.Problems {
			if result := p.result(problem.ID); result != nil {
				p.Score += p.countedPoints(problem, result)
			}
		}
	}
	return p
}
