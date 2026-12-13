package web

import (
	"fmt"
	"html/template"
	"net/http"
	"strings"

	"github.com/jo3-l/lonemark/internal/db"
)

// assignmentView is the assignment page. It has one layout for every
// status: only which parts are filled in changes.
type assignmentView struct {
	page
	CourseHref, CourseLabel string
	Title                   string
	Meta                    []string // muted line under the title
	TemplateHref            string
	SubmitHref              string
	Open                    bool
	DueAt, Left             string // while open
	Pct                     string // total %, "" until known
	Grading                 string // shown instead of the score until it's known
	PointsLine              string // "25 points", "25 points + 5 bonus" or "21.5/30"
	Problems                []problemView
	Notice                  uploadNotice
	SubmittedAt             string
}

type problemView struct {
	ID, Anchor   string
	Points       string
	Bonus        bool
	Earned       string // "" until known
	Lost         bool
	Statement    template.HTML
	StatementErr string
	Answered     bool
	Answer       template.HTML
	AnswerErr    string
	AnswerSrc    string // shown when the answer can't be rendered
	Feedback     bool   // show the feedback panel
	Summary      template.HTML
	Comments     []commentView
}

type commentView struct {
	N       int    // annotation number; 0 if the comment isn't anchored to a passage
	Num     string // "1", "2", ... or "·" when unanchored
	HTML    template.HTML
	Ded     string // deduction, "" when none
	Serious bool
}

// uploadNotice is the outcome of an upload, shown under the upload form. After
// the deadline there is no form, and Err is shown at the top of the page.
type uploadNotice struct {
	Err string
	OK  bool
}

func (s *Server) assignment(w http.ResponseWriter, r *http.Request) {
	if a := s.lookupAssignment(w, r); a != nil {
		s.showAssignment(w, r, a, http.StatusOK, uploadNotice{OK: r.URL.Query().Has("ok")})
	}
}

func (s *Server) showAssignment(w http.ResponseWriter, r *http.Request, a *db.Assignment, code int, notice uploadNotice) {
	p := s.progress(a)
	pg, _ := s.begin(a.Title)
	pg.Current = a.Course.ID
	pg.Crumbs = []crumb{{"Courses", "/"}, {courseLabel(a.Course), courseHref(a.Course)}, {a.ShortName(), ""}}
	v := assignmentView{
		page:         pg,
		CourseHref:   courseHref(a.Course),
		CourseLabel:  courseLabel(a.Course),
		Title:        a.Title,
		Meta:         s.metaLine(a, p),
		TemplateHref: assignmentHref(a) + "/template",
		SubmitHref:   assignmentHref(a) + "/submit",
		Open:         p.Status == open,
		Notice:       notice,
		Grading:      gradingLabel(p),
		PointsLine:   formatPoints(p.Points) + " points",
		Problems:     s.renderProblems(r.Context(), p),
	}
	if p.Bonus > 0 {
		v.PointsLine += " + " + formatPoints(p.Bonus) + " bonus"
	}
	if p.Scored() {
		v.Pct = pct(p.Score, p.Points)
		v.PointsLine = fmt.Sprintf("%s/%s", formatPoints(p.Score), formatPoints(p.Points))
	}
	if p.Status == open {
		v.DueAt, v.Left = fmtDue(a.Due), timeLeft(a.Due.Sub(s.Now()))
		if p.Submission != nil {
			v.SubmittedAt = fmtTime(p.Submission.SubmittedAt)
		}
	}
	s.render(w, code, "assignment.html", v)
}

func (s *Server) metaLine(a *db.Assignment, p progress) []string {
	switch p.Status {
	case open:
		if p.Submission != nil {
			return []string{"Submitted " + fmtTime(p.Submission.SubmittedAt)}
		}
		return []string{"Not submitted yet"}
	case grading:
		if p.Missed {
			return []string{"Closed " + fmtDue(a.Due), "nothing submitted"}
		}
		return []string{"Closed " + fmtDue(a.Due), strings.ToLower(gradingLabel(p)), "submitted " + fmtTime(p.Submission.SubmittedAt)}
	default:
		if p.Missed {
			return []string{"Missed: nothing submitted by " + fmtDue(a.Due)}
		}
		return []string{"Returned " + p.Grading.ScheduledReturnAt.Local().Format("Mon Jan 2")}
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
