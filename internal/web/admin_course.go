package web

import (
	"net/http"

	"github.com/jo3-l/lonemark/internal/db"
)

type adminCourseView struct {
	page
	Course      *db.Course // what the form shows
	New         bool
	Adhoc       bool // whether it's the built-in course, which can't be edited
	Action      string
	Assignments []adminAssignmentRow
	Err         string
	Saved       bool
}

func (s *Server) adminNewCourse(w http.ResponseWriter, r *http.Request) {
	s.showAdminCourse(w, http.StatusOK, adminCourseView{Course: &db.Course{}, New: true})
}

func (s *Server) adminCreateCourse(w http.ResponseWriter, r *http.Request) {
	course := readCourseForm(r, textField(r, "id"))
	fail := func(msg string) {
		s.showAdminCourse(w, http.StatusUnprocessableEntity, adminCourseView{Course: course, New: true, Err: msg})
	}
	existing, err := s.db.Course(course.ID)
	if err != nil {
		s.serverError(w, err)
		return
	}
	if existing != nil {
		fail("There is already a course with this ID.")
		return
	}
	if err := s.db.SaveCourse(course); err != nil {
		fail(err.Error())
		return
	}
	http.Redirect(w, r, adminCourseHref(course)+"?saved", http.StatusSeeOther)
}

func readCourseForm(r *http.Request, id string) *db.Course {
	return &db.Course{ID: id, Name: textField(r, "name"), Code: textField(r, "code"), GraderPrompt: textField(r, "grader_prompt")}
}

func (s *Server) adminCourse(w http.ResponseWriter, r *http.Request) {
	if course := s.lookupCourse(w, r); course != nil {
		s.showAdminCourse(w, http.StatusOK, adminCourseView{Course: course, Saved: r.URL.Query().Has("saved")})
	}
}

func (s *Server) adminSaveCourse(w http.ResponseWriter, r *http.Request) {
	course := s.lookupCourse(w, r)
	if course == nil {
		return
	}
	edited := readCourseForm(r, course.ID)
	if err := s.db.SaveCourse(edited); err != nil {
		s.showAdminCourse(w, http.StatusUnprocessableEntity, adminCourseView{Course: edited, Err: err.Error()})
		return
	}
	http.Redirect(w, r, adminCourseHref(course)+"?saved", http.StatusSeeOther)
}

func (s *Server) adminDeleteCourse(w http.ResponseWriter, r *http.Request) {
	course := s.lookupCourse(w, r)
	if course == nil {
		return
	}
	if err := s.db.DeleteCourse(course.ID); err != nil {
		s.showAdminCourse(w, http.StatusUnprocessableEntity, adminCourseView{Course: course, Err: err.Error()})
		return
	}
	http.Redirect(w, r, "/admin", http.StatusSeeOther)
}

// showAdminCourse completes v, which has its Course, and renders it.
func (s *Server) showAdminCourse(w http.ResponseWriter, code int, v adminCourseView) {
	title := "New course"
	v.Action = "/admin/new-course"
	if !v.New {
		title = courseLabel(v.Course)
		v.Action = adminCourseHref(v.Course)
		v.Adhoc = v.Course.ID == db.AdhocID
		var err error
		v.Assignments, err = s.adminAssignmentRows(v.Course)
		if err != nil {
			s.serverError(w, err)
			return
		}
	}
	var err error
	v.page, err = s.newAdminPage(title, crumb{title, ""})
	if err != nil {
		s.serverError(w, err)
		return
	}
	v.Current = v.Course.ID
	s.render(w, code, "admin_course.html", v)
}
