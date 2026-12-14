package web

import (
	"net/http"

	"github.com/jo3-l/lonemark/internal/db"
)

type homeCourse struct {
	Code, Name, Href string
	Count            int // assignments
}

type dueRow struct {
	Title, Course, Href, Left string
	Submitted                 bool
}

func (s *Server) home(w http.ResponseWriter, r *http.Request) {
	p, err := s.newPage("lonemark")
	if err != nil {
		s.serverError(w, err)
		return
	}
	p.Crumbs = []crumb{{"Courses", ""}}
	courses, err := s.db.Courses(db.IncludeAdhocIfNonempty)
	if err != nil {
		s.serverError(w, err)
		return
	}
	assignments, err := s.db.AllAssignments()
	if err != nil {
		s.serverError(w, err)
		return
	}
	data := struct {
		page
		Due     []dueRow
		Courses []homeCourse
	}{page: p}

	now := s.Now()
	assignmentCounts := map[string]int{} // by course ID
	for _, a := range assignments {
		assignmentCounts[a.Course.ID]++
		if !now.Before(a.Due) {
			continue
		}
		latest, err := s.db.LatestSubmission(a.Key())
		if err != nil {
			s.serverError(w, err)
			return
		}
		data.Due = append(data.Due, dueRow{
			Title: a.Title, Course: courseLabel(a.Course), Href: assignmentHref(a),
			Left: timeLeft(a.Due.Sub(now)), Submitted: latest != nil,
		})
	}
	for _, co := range courses {
		data.Courses = append(data.Courses, homeCourse{
			Code: co.Code, Name: courseName(co), Href: courseHref(co), Count: assignmentCounts[co.ID],
		})
	}
	s.render(w, http.StatusOK, "home.html", data)
}
