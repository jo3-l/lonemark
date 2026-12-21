package web

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"html/template"
	"net/http"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/jo3-l/lonemark/internal/db"
)

// handleAdmin adds the pages for managing courses and assignments. There is no
// login: the site is meant to be served only locally.
func (s *Server) handleAdmin(mux *http.ServeMux) {
	mux.HandleFunc("GET /admin", s.adminHome)
	mux.HandleFunc("GET /admin/agents", s.adminAgents)
	mux.HandleFunc("POST /admin/preview", s.adminPreview)

	mux.HandleFunc("GET /admin/new-course", s.adminNewCourse)
	mux.HandleFunc("POST /admin/new-course", s.adminCreateCourse)
	mux.HandleFunc("GET /admin/c/{course}", s.adminCourse)
	mux.HandleFunc("POST /admin/c/{course}", s.adminSaveCourse)
	mux.HandleFunc("POST /admin/c/{course}/delete", s.adminDeleteCourse)

	mux.HandleFunc("GET /admin/c/{course}/new-assignment", s.adminNewAssignment)
	mux.HandleFunc("POST /admin/c/{course}/new-assignment", s.adminCreateAssignment)
	mux.HandleFunc("GET /admin/a/{course}/{id}", s.adminAssignment)
	mux.HandleFunc("POST /admin/a/{course}/{id}", s.adminSaveAssignment)
	mux.HandleFunc("POST /admin/a/{course}/{id}/delete", s.adminDeleteAssignment)
	mux.HandleFunc("GET /admin/a/{course}/{id}/submission", s.adminSubmission)
	mux.HandleFunc("POST /admin/a/{course}/{id}/submission/return-now", s.adminReturnNow)
	mux.HandleFunc("POST /admin/a/{course}/{id}/submission/regrade-failed", s.adminRegradeFailed)
	mux.HandleFunc("POST /admin/a/{course}/{id}/submission/regrade-all", s.adminRegradeAll)
}

func adminCourseHref(co *db.Course) string        { return "/admin" + courseHref(co) }
func adminAssignmentHref(a *db.Assignment) string { return "/admin" + assignmentHref(a) }

// newAdminPage returns an admin page whose sidebar lists the courses. crumbs
// come after the one for the admin home page.
func (s *Server) newAdminPage(title string, crumbs ...crumb) (page, error) {
	courses, err := s.db.Courses(db.IncludeAdhocAlways)
	if err != nil {
		return page{}, err
	}
	p := page{Title: title + " · Admin", Style: template.CSS(s.typst.MathCSS()), Admin: true}
	p.Crumbs = append([]crumb{{"Admin", "/admin"}}, crumbs...)
	for _, co := range courses {
		p.Nav = append(p.Nav, navItem{ID: co.ID, Label: co.Name, Href: adminCourseHref(co)})
	}
	return p, nil
}

type adminCourseRow struct {
	Name, Href, NewHref string
	Assignments         []adminAssignmentRow
}

type adminAssignmentRow struct {
	Title, Href, Due string
	Problems         int
	Status, Kind     string // as in courseRow
	SubmissionHref   string // "" if nothing was submitted
}

func (s *Server) adminHome(w http.ResponseWriter, r *http.Request) {
	p, err := s.newAdminPage("Courses")
	if err != nil {
		s.serverError(w, err)
		return
	}
	p.Crumbs = []crumb{{"Admin", ""}}
	courses, err := s.db.Courses(db.IncludeAdhocAlways)
	if err != nil {
		s.serverError(w, err)
		return
	}
	data := struct {
		page
		Courses []adminCourseRow
	}{page: p}
	for _, co := range courses {
		rows, err := s.adminAssignmentRows(co)
		if err != nil {
			s.serverError(w, err)
			return
		}
		data.Courses = append(data.Courses, adminCourseRow{
			Name: co.Name, Href: adminCourseHref(co), NewHref: adminCourseHref(co) + "/new-assignment", Assignments: rows,
		})
	}
	s.render(w, http.StatusOK, "admin_home.html", data)
}

// adminAssignmentRows lists the assignments of a course, latest due date first.
func (s *Server) adminAssignmentRows(co *db.Course) ([]adminAssignmentRow, error) {
	assignments, err := s.db.Assignments(co.ID)
	if err != nil {
		return nil, err
	}
	now := s.Now()
	var rows []adminAssignmentRow
	for i := len(assignments) - 1; i >= 0; i-- {
		a := assignments[i]
		p, err := s.progress(a, now)
		if err != nil {
			return nil, err
		}
		row := adminAssignmentRow{Title: a.Title, Href: adminAssignmentHref(a), Due: formatDue(a.Due), Problems: len(a.Problems)}
		row.Status, row.Kind = statusPill(p)
		if p.Submission != nil {
			row.SubmissionHref = adminSubmissionHref(a)
		}
		rows = append(rows, row)
	}
	return rows, nil
}

func textField(r *http.Request, name string) string {
	return normalizeText(r.FormValue(name))
}

// normalizeText prepares typed text for saving.
func normalizeText(s string) string {
	return strings.TrimSpace(strings.ReplaceAll(s, "\r\n", "\n"))
}

// adminAgents shows how to connect AI agents to "lonemark mcp".
func (s *Server) adminAgents(w http.ResponseWriter, r *http.Request) {
	p, err := s.newAdminPage("Connect an agent", crumb{"Connect an agent", ""})
	if err != nil {
		s.serverError(w, err)
		return
	}
	// Claude Desktop doesn't get the shell's PATH, so it needs the full path of
	// lonemark, and a PATH that has typst.
	lonemarkPath, err := exec.LookPath("lonemark")
	if err != nil {
		lonemarkPath = "/path/to/lonemark"
	}
	path := "/usr/bin:/bin"
	if typst, err := exec.LookPath("typst"); err == nil {
		path = filepath.Dir(typst) + ":" + path
	}
	type mcpServer struct {
		Command string            `json:"command"`
		Args    []string          `json:"args"`
		Env     map[string]string `json:"env"`
	}
	claudeDesktop, err := json.Marshal(map[string]map[string]mcpServer{
		"mcpServers": {"lonemark": {lonemarkPath, []string{"mcp"}, map[string]string{"PATH": path}}},
	}, jsontext.WithIndent("  "))
	if err != nil {
		s.serverError(w, err)
		return
	}
	s.render(w, http.StatusOK, "admin_agents.html", struct {
		page
		ClaudeDesktop string
	}{p, string(claudeDesktop)})
}
