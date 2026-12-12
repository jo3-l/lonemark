package web

import (
	"fmt"
	"html/template"
	"math"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/jo3-l/lonemark/internal/db"
)

type courseRow struct {
	Title, Href, Due, Status, Score string
	Kind                            string // the status pill's style: done, wait, sub, miss or ""
}

func (s *Server) course(w http.ResponseWriter, r *http.Request) {
	p, c := s.begin("")
	var co *db.Course
	if c != nil {
		co = c.Course(r.PathValue("course"))
	}
	if co == nil {
		http.NotFound(w, r)
		return
	}
	p.Title = courseName(co)
	p.Current = co.ID
	p.Crumbs = []crumb{{"Courses", "/"}, {courseLabel(co), ""}}
	data := struct {
		page
		Code, Name, Returned, Pct string
		Rows                      []courseRow
		Chart                     template.HTML
	}{page: p, Code: co.Code, Name: courseName(co)}
	if co.ID == db.AdhocID {
		data.Code = "Not in a course"
	}

	var upcoming, past []courseRow // past is newest first
	var chart []chartPoint
	var score, points float64
	for _, a := range co.Assignments {
		p := s.progress(a)
		row := courseRow{Title: a.Title, Href: assignmentHref(a), Due: fmtDue(a.Due)}
		switch {
		case p.Missed:
			row.Status, row.Kind = "Missed", "miss"
		case p.Status == returned:
			row.Status, row.Kind = "Graded", "done"
		case p.Stuck:
			row.Status, row.Kind = "Needs attention", "miss"
		case p.Status == grading:
			row.Status, row.Kind = "Grading", "wait"
		case p.Submission != nil:
			row.Status, row.Kind = "Submitted", "sub"
		default:
			row.Status = "Not submitted"
		}
		if p.Scored() {
			row.Score = pct(p.Score, p.Points) + "%"
			score += p.Score
			points += p.Points
			chart = append(chart, chartPoint{Label: a.ShortName(), Due: a.Due, Pct: 100 * p.Score / p.Points})
		}
		if p.Status == open {
			upcoming = append(upcoming, row)
		} else {
			past = append(past, row)
		}
	}
	slices.Reverse(past)
	data.Rows = append(upcoming, past...)
	data.Returned = fmt.Sprintf("%d of %d returned", len(chart), len(co.Assignments))
	if points > 0 {
		data.Pct = pct(score, points) + "%"
	}
	if len(chart) > 0 {
		data.Chart = chartSVG(chart)
	}
	s.render(w, http.StatusOK, "course.html", data)
}

type chartPoint struct {
	Label string
	Due   time.Time
	Pct   float64
}

// chartSVG draws a small line chart of score % against due date. The y axis
// runs from 50% to 100%, or further if a score is outside that.
func chartSVG(pts []chartPoint) template.HTML {
	const width, height = 480.0, 150.0
	const left, right, top, bottom, pad = 36.0, 470.0, 16.0, 136.0, 30.0
	lo, hi := 50.0, 100.0
	for _, p := range pts {
		lo = math.Min(lo, math.Floor(p.Pct/25)*25)
		hi = math.Max(hi, math.Ceil(p.Pct/25)*25)
	}
	y := func(v float64) float64 { return bottom - (v-lo)/(hi-lo)*(bottom-top) }
	first, span := pts[0].Due, pts[len(pts)-1].Due.Sub(pts[0].Due).Seconds()
	x := func(i int) float64 {
		switch {
		case len(pts) == 1:
			return (left + right) / 2
		case span <= 0:
			return left + pad + float64(i)/float64(len(pts)-1)*(right-left-2*pad)
		}
		return left + pad + pts[i].Due.Sub(first).Seconds()/span*(right-left-2*pad)
	}

	var b strings.Builder
	var label []string
	for _, p := range pts {
		label = append(label, fmt.Sprintf("%s %s%%", p.Label, pct(p.Pct, 100)))
	}
	fmt.Fprintf(&b, `<svg viewBox="0 0 %g %g" class="chart" role="img" aria-label="%s">`,
		width, height, template.HTMLEscapeString("Score: "+strings.Join(label, ", ")))
	b.WriteString(`<g stroke="#EEEEEA" stroke-width="1">`)
	for v := lo; v <= hi; v += 25 {
		fmt.Fprintf(&b, `<line x1="%g" y1="%.1f" x2="%g" y2="%.1f"/>`, left, y(v), right, y(v))
	}
	b.WriteString(`</g><g font-size="10" fill="#6B6B6B">`)
	for v := lo; v <= hi; v += 25 {
		fmt.Fprintf(&b, `<text x="30" y="%.1f" text-anchor="end">%g%%</text>`, y(v)+4, v)
	}
	b.WriteString(`</g>`)
	var line []string
	for i, p := range pts {
		line = append(line, fmt.Sprintf("%.1f,%.1f", x(i), y(p.Pct)))
	}
	fmt.Fprintf(&b, `<polyline points="%s" fill="none" stroke="#1F4E8C" stroke-width="2"/>`, strings.Join(line, " "))
	b.WriteString(`<g fill="#1F4E8C">`)
	for i, p := range pts {
		fmt.Fprintf(&b, `<circle cx="%.1f" cy="%.1f" r="3.5"/>`, x(i), y(p.Pct))
	}
	b.WriteString(`</g><g font-size="10" fill="#3C3C3C" text-anchor="middle">`)
	for i, p := range pts {
		fmt.Fprintf(&b, `<text x="%.1f" y="%.1f">%s</text>`, x(i), y(p.Pct)-8, template.HTMLEscapeString(p.Label))
	}
	b.WriteString(`</g></svg>`)
	return template.HTML(b.String())
}
