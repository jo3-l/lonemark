package web

import (
	"net/http"
	"sort"
	"time"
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
	c, contentErr := s.db.Content()
	p := s.newPage("lonemark", c, contentErr)
	p.Crumbs = []crumb{{"Courses", ""}}
	data := struct {
		page
		Due     []dueRow
		Courses []homeCourse
	}{page: p}

	now := s.Now()
	for _, co := range c.Courses {
		data.Courses = append(data.Courses, homeCourse{
			Code: co.Code, Name: courseName(co), Href: courseHref(co), Count: len(co.Assignments),
		})
		for _, a := range co.Assignments {
			if !now.Before(a.Due) {
				continue
			}
			latest, err := s.db.LatestSubmission(a.Key())
			if err != nil {
				s.serverError(w, err)
				return
			}
			data.Due = append(data.Due, dueRow{
				Title: a.Title, Course: courseLabel(co), Href: assignmentHref(a),
				Left: timeLeft(a.Due.Sub(now)), due: a.Due,
				Submitted: latest != nil,
			})
		}
	}
	sort.Slice(data.Due, func(i, j int) bool { return data.Due[i].due.Before(data.Due[j].due) })
	s.render(w, http.StatusOK, "home.html", data)
}
