package web

import (
	"fmt"
	"html/template"
	"net/http"
	"slices"

	"github.com/jo3-l/lonemark/internal/db"
)

type courseRow struct {
	Title, Href, Due, Status, Score string
	Kind                            string // the status pill's style: done, wait, sub, miss or ""
}

func (s *Server) course(w http.ResponseWriter, r *http.Request) {
	co, err := s.db.Course(r.PathValue("course"))
	if err != nil {
		s.serverError(w, err)
		return
	}
	if co == nil {
		http.NotFound(w, r)
		return
	}
	assignments, err := s.db.Assignments(co.ID)
	if err != nil {
		s.serverError(w, err)
		return
	}
	pg, err := s.newPage(courseName(co))
	if err != nil {
		s.serverError(w, err)
		return
	}
	pg.Current = co.ID
	pg.Crumbs = []crumb{{"Courses", "/"}, {courseLabel(co), ""}}
	data := struct {
		page
		Code, Name, Returned, Pct string
		Rows                      []courseRow
		Chart                     template.HTML
	}{page: pg, Code: co.Code, Name: courseName(co)}
	if co.ID == db.AdhocID {
		data.Code = "Not in a course"
	}

	var upcoming, past []courseRow // past is newest first
	var chart []chartPoint
	var score, points float64
	now := s.Now()
	for _, a := range assignments {
		p, err := s.progress(a, now)
		if err != nil {
			s.serverError(w, err)
			return
		}
		row := courseRow{Title: a.Title, Href: assignmentHref(a), Due: formatDue(a.Due)}
		row.Status, row.Kind = statusPill(p)
		if p.Scored() {
			row.Score = formatPercent(p.Score, p.Points)
			score += p.Score
			points += p.Points
			chart = append(chart, chartPoint{Label: a.ShortName(), Due: a.Due, Pct: 100 * p.Score / p.Points})
		}
		if p.Status == statusOpen {
			upcoming = append(upcoming, row)
		} else {
			past = append(past, row)
		}
	}
	slices.Reverse(past)
	data.Rows = append(upcoming, past...)
	data.Returned = fmt.Sprintf("%d of %d returned", len(chart), len(assignments))
	if points > 0 {
		data.Pct = formatPercent(score, points)
	}
	if len(chart) > 0 {
		data.Chart = chartSVG(chart)
	}
	s.render(w, http.StatusOK, "course.html", data)
}

// statusPill returns the label and kind (see courseRow) of an assignment's
// status pill.
func statusPill(p progress) (label, kind string) {
	switch {
	case p.Missed:
		return "Missed", "miss"
	case p.Status == statusReturned:
		return "Graded", "done"
	case p.Stuck:
		return "Needs attention", "miss"
	case p.Status == statusGrading:
		return "Grading", "wait"
	case p.Submission != nil:
		return "Submitted", "sub"
	default:
		return "Not submitted", ""
	}
}
