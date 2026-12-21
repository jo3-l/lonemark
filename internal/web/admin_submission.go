package web

import (
	"net/http"
	"time"

	"github.com/jo3-l/lonemark/internal/db"
)

// adminSubmissionView is the admin page for the submission to an assignment.
type adminSubmissionView struct {
	page
	submissionView
	AssignmentTitle string
	EditHref        string
	Action          string // the page's own path, which the forms add to
	Summary         gradingSummary
}

// gradingSummary is what the submission page says about grading. It has no
// scores or feedback.
type gradingSummary struct {
	Title            string
	Message          string
	RetryError       string           // why the last LLM API call failed, if it will be retried
	GaveUp           []problemFailure // the problems that grading gave up on
	CanReturnNow     bool
	CanRegradeFailed bool
	CanRegradeAll    bool
}

type problemFailure struct{ ProblemID, Error string }

func adminSubmissionHref(a *db.Assignment) string { return adminAssignmentHref(a) + "/submission" }

func (s *Server) adminSubmission(w http.ResponseWriter, r *http.Request) {
	a := s.lookupAssignment(w, r)
	if a == nil {
		return
	}
	latest, state, err := s.latestSubmission(a)
	if err != nil {
		s.serverError(w, err)
		return
	}
	figures, err := s.db.AssignmentFiles(a.Key())
	if err != nil {
		s.serverError(w, err)
		return
	}
	pg, err := s.newAdminPage(a.Title+": submission", crumb{courseLabel(a.Course), adminCourseHref(a.Course)},
		crumb{a.ShortName(), adminAssignmentHref(a)}, crumb{"Submission", ""})
	if err != nil {
		s.serverError(w, err)
		return
	}
	pg.Current = a.Course.ID
	now := s.Now()
	p := progressOf(a, latest, state, now)
	s.render(w, http.StatusOK, "admin_submission.html", adminSubmissionView{
		page:            pg,
		submissionView:  s.newSubmissionView(r.Context(), p, figures),
		AssignmentTitle: a.Title,
		EditHref:        adminAssignmentHref(a),
		Action:          adminSubmissionHref(a),
		Summary:         summarizeGrading(p, state, now),
	})
}

// summarizeGrading describes the grading of an assignment that stands at p.
// state is nil if grading hasn't started.
func summarizeGrading(p progress, state *db.SubmissionGradingState, now time.Time) gradingSummary {
	switch {
	case p.Status == statusOpen:
		return gradingSummary{Title: "Not graded yet", Message: "Grading starts after the deadline."}
	case p.Missed:
		return gradingSummary{Title: "Nothing was submitted"}
	case p.Status == statusReturned:
		return gradingSummary{Title: "Graded", CanRegradeAll: true}
	case p.Stuck:
		summary := gradingSummary{Title: "Grading needs attention", CanRegradeFailed: true}
		for _, ps := range state.Problems {
			if ps.Result == nil && ps.GaveUp {
				summary.GaveUp = append(summary.GaveUp, problemFailure{ps.ProblemID, ps.LastGradingError})
			}
		}
		return summary
	case state == nil:
		return gradingSummary{Title: "Grading in progress"}
	}

	summary := gradingSummary{Title: "Grading in progress", Message: "Results are returned " + formatDue(state.ScheduledReturnAt) + "."}
	if state.Complete() {
		summary.Title = "Graded"
		summary.CanReturnNow = true
	} else if !now.Before(state.ScheduledReturnAt) {
		summary.Message = "Results are returned once grading finishes."
	}
	for _, ps := range state.Problems {
		if ps.Result == nil && ps.LastGradingError != "" {
			summary.RetryError = ps.LastGradingError
			break
		}
	}
	return summary
}

// adminReturnNow returns the results of the latest submission without waiting
// for their scheduled time.
func (s *Server) adminReturnNow(w http.ResponseWriter, r *http.Request) {
	a, submission := s.lookupLatestSubmission(w, r)
	if submission == nil {
		return
	}
	if err := s.db.ReturnResultsEarly(submission.ID, s.Now()); err != nil {
		s.serverError(w, err)
		return
	}
	http.Redirect(w, r, adminSubmissionHref(a), http.StatusSeeOther)
}

// adminRegradeFailed lets the grader try again on the problems that it gave up on.
func (s *Server) adminRegradeFailed(w http.ResponseWriter, r *http.Request) {
	a, submission := s.lookupLatestSubmission(w, r)
	if submission == nil {
		return
	}
	if _, err := s.db.ForceResumeGrading(submission.ID); err != nil {
		s.serverError(w, err)
		return
	}
	http.Redirect(w, r, adminSubmissionHref(a), http.StatusSeeOther)
}

// adminRegradeAll discards the results of the latest submission, so that the
// grader starts over.
func (s *Server) adminRegradeAll(w http.ResponseWriter, r *http.Request) {
	a, submission := s.lookupLatestSubmission(w, r)
	if submission == nil {
		return
	}
	if _, err := s.db.DeleteGradingState(submission.ID); err != nil {
		s.serverError(w, err)
		return
	}
	http.Redirect(w, r, adminSubmissionHref(a), http.StatusSeeOther)
}

// lookupLatestSubmission finds the assignment named in the URL and its latest
// submission. If either doesn't exist or can't be read, it responds with an error
// and returns a nil submission.
func (s *Server) lookupLatestSubmission(w http.ResponseWriter, r *http.Request) (*db.Assignment, *db.Submission) {
	a := s.lookupAssignment(w, r)
	if a == nil {
		return nil, nil
	}
	latest, err := s.db.LatestSubmission(a.Key())
	if err != nil {
		s.serverError(w, err)
		return nil, nil
	}
	if latest == nil {
		http.NotFound(w, r)
	}
	return a, latest
}
