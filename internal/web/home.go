package web

import (
	"net/http"
	"sort"
	"time"

	"github.com/jo3-l/lonemark/internal/db"
)

type homeCourse struct {
	Code, Name, Href string
	Count            int // assignments
}

type dueRow struct {
	Title, Course, Href, Left string
	Submitted                 bool
	due                       time.Time
}

func (s *Server) home(w http.ResponseWriter, r *http.Request) {
	p, c := s.begin("lonemark")
	p.Crumbs = []crumb{{"Courses", ""}}
	data := struct {
		page
		Due     []dueRow
		Courses []homeCourse
	}{page: p}
	if c != nil {
		now := s.Now()
		for _, co := range c.Courses {
			hc := homeCourse{Code: co.Code, Name: courseName(co), Href: courseHref(co), Count: len(co.Assignments)}
			if co.ID == db.AdhocID {
				hc.Code = ""
			}
			data.Courses = append(data.Courses, hc)
			for _, a := range co.Assignments {
				if now.Before(a.Due) {
					data.Due = append(data.Due, dueRow{
						Title: a.Title, Course: courseLabel(co), Href: assignmentHref(a),
						Left: timeLeft(a.Due.Sub(now)), due: a.Due,
						Submitted: s.progress(a).Submission != nil,
					})
				}
			}
		}
		sort.Slice(data.Due, func(i, j int) bool { return data.Due[i].due.Before(data.Due[j].due) })
	}
	s.render(w, http.StatusOK, "home.html", data)
}
