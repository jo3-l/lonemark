package web

import (
	"context"
	"fmt"
	"html/template"
	"net/http"
	"strings"

	"github.com/jo3-l/lonemark/internal/db"
	"github.com/jo3-l/lonemark/internal/typst"
)

// assignmentView is the assignment page. It has one layout for every
// status: only which parts are filled in changes.
type assignmentView struct {
	page
	submissionView
	CourseHref, CourseLabel string
	TemplateHref            string
	SubmitHref              string
	UploadTypes             string // the file input's accept attribute
	Open                    bool
	DueAt, Left             string // while open
	ResubmitBy              string // when resubmitting closes; "" if it isn't possible
	ResubmissionCap         string // "75%"
	Notice                  uploadNotice
	SubmittedAt             string
}

// submissionView is the part of a submission that students and admins both see.
type submissionView struct {
	Meta       []string // muted line under the title
	Pct        string   // total, "" until known
	Grading    string   // shown instead of the score until it's known
	PointsLine string   // "25 points", "25 points + 5 bonus" or "21.5/30"
	Problems   []problemView
}

type problemView struct {
	ID, Anchor   string
	Points       string
	Bonus        bool
	Earned       string // "" until known
	ScoreClass   string // the score box's style: full, part, zero, tbd or ""
	ScoreNote    string // why the score is less than the answer earned; "" if it isn't
	Statement    template.HTML
	StatementErr string
	Answer       answerView
}

// answerView is the submitted answer to a problem. The zero value represents
// that no answer was submitted.
type answerView struct {
	Source   string // shown when the answer can't be rendered
	HTML     template.HTML
	Err      string
	Feedback *feedbackView // nil until grades are returned
}

type feedbackView struct {
	Summary  template.HTML
	Comments []commentView
}

type commentView struct {
	N       int // highlight number; 0 if the comment has no highlight
	HTML    template.HTML
	Ded     string // deduction, "" when none
	Serious bool
}

// uploadNotice is the outcome of an upload, shown above the upload form, or at the
// top of the page if there is no form.
type uploadNotice struct {
	Err *uploadError
	OK  bool
}

func (s *Server) assignment(w http.ResponseWriter, r *http.Request) {
	if a := s.lookupAssignment(w, r); a != nil {
		s.showAssignment(w, r, a, http.StatusOK, uploadNotice{OK: r.URL.Query().Has("ok")})
	}
}

func (s *Server) showAssignment(w http.ResponseWriter, r *http.Request, a *db.Assignment, code int, notice uploadNotice) {
	now := s.Now()
	p, err := s.progress(a, now)
	if err != nil {
		s.serverError(w, err)
		return
	}
	figures, err := s.db.AssignmentFiles(a.Key())
	if err != nil {
		s.serverError(w, err)
		return
	}
	pg, err := s.newPage(a.Title)
	if err != nil {
		s.serverError(w, err)
		return
	}
	pg.Current = a.Course.ID
	pg.Crumbs = []crumb{{"Courses", "/"}, {courseLabel(a.Course), courseHref(a.Course)}, {a.ShortName(), ""}}
	v := assignmentView{
		page:           pg,
		submissionView: s.newSubmissionView(r.Context(), p, figures),
		CourseHref:     courseHref(a.Course),
		CourseLabel:    courseLabel(a.Course),
		TemplateHref:   assignmentHref(a) + "/template",
		SubmitHref:     assignmentHref(a) + "/submit",
		UploadTypes:    ".typ," + strings.Join(typst.ImageExts, ","),
		Open:           p.Status == statusOpen,
		Notice:         notice,
	}
	// The address still says ok if the page is opened again later.
	v.Notice.OK = notice.OK && (p.Status == statusOpen || p.Status == statusGrading && p.Resubmitted())
	if p.CanResubmit {
		v.ResubmitBy = formatDue(p.Grading.ResubmissionDeadline())
		v.ResubmissionCap = formatPercent(db.ResubmissionCap, 1)
	}
	if p.Status == statusOpen {
		v.DueAt, v.Left = formatDue(a.Due), timeLeft(a.Due.Sub(now))
		if p.Submission != nil {
			v.SubmittedAt = formatTime(p.Submission.SubmittedAt)
		}
	}
	s.render(w, code, "assignment.html", v)
}

// newSubmissionView renders the submission that p is about. figures are the
// assignment's.
func (s *Server) newSubmissionView(ctx context.Context, p progress, figures map[string][]byte) submissionView {
	v := submissionView{
		Meta:       metaLine(p),
		Grading:    gradingLabel(p),
		PointsLine: formatPoints(p.Points) + " points",
		Problems:   s.renderProblems(ctx, p, figures),
	}
	if p.Bonus > 0 {
		v.PointsLine += " + " + formatPoints(p.Bonus) + " bonus"
	}
	if p.Scored() {
		v.Pct = formatPercent(p.Score, p.Points)
		v.PointsLine = fmt.Sprintf("%s/%s", formatPoints(p.Score), formatPoints(p.Points))
	}
	return v
}

// metaLine returns the parts of the line under the assignment's title.
func metaLine(p progress) []string {
	due := formatDue(p.Assignment.Due)
	if p.Missed {
		return []string{"Missed: nothing submitted by " + due}
	}
	switch p.Status {
	case statusOpen:
		if p.Submission != nil {
			return []string{"Submitted " + formatTime(p.Submission.SubmittedAt)}
		}
		return []string{"Not submitted yet"}
	case statusGrading:
		submitted := "submitted "
		if p.Resubmitted() {
			submitted = "resubmitted "
		}
		return []string{"Closed " + due, strings.ToLower(gradingLabel(p)), submitted + formatTime(p.Submission.SubmittedAt)}
	default:
		meta := []string{"Returned " + p.Grading.ScheduledReturnAt.Local().Format("Mon Jan 2")}
		if p.Resubmitted() {
			meta = append(meta, "resubmitted "+formatTime(p.Submission.SubmittedAt))
		}
		return meta
	}
}

// gradingLabel describes grading that isn't finished.
func gradingLabel(p progress) string {
	if p.Stuck {
		return "Grading needs attention"
	}
	return "Grading"
}

func anchorID(problemID string) string {
	return "p-" + strings.NewReplacer("(", "", ")", "", ".", "-").Replace(strings.ToLower(problemID))
}
