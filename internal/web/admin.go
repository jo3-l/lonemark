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
// login: the site is meant to be served only to this computer.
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
}

func adminCourseHref(co *db.Course) string        { return "/admin" + courseHref(co) }
func adminAssignmentHref(a *db.Assignment) string { return "/admin" + assignmentHref(a) }

// adminCourses lists the courses, always with the ad-hoc one.
func (s *Server) adminCourses() ([]*db.Course, error) {
	courses, err := s.db.Courses()
	if err != nil {
		return nil, err
	}
	if len(courses) == 0 || courses[len(courses)-1].ID != db.AdhocID {
		adhoc, err := s.db.Course(db.AdhocID)
		if err != nil {
			return nil, err
		}
		courses = append(courses, adhoc)
	}
	return courses, nil
}

// newAdminPage returns an admin page whose sidebar lists the courses. crumbs
// come after the one for the admin home page.
func (s *Server) newAdminPage(title string, crumbs ...crumb) (page, error) {
	courses, err := s.adminCourses()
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
	Closed           bool
}

func (s *Server) adminHome(w http.ResponseWriter, r *http.Request) {
	p, err := s.newAdminPage("Courses")
	if err != nil {
		s.serverError(w, err)
		return
	}
	p.Crumbs = []crumb{{"Admin", ""}}
	courses, err := s.adminCourses()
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
	var rows []adminAssignmentRow
	for i := len(assignments) - 1; i >= 0; i-- {
		a := assignments[i]
		rows = append(rows, adminAssignmentRow{Title: a.Title, Href: adminAssignmentHref(a), Due: formatDue(a.Due),
			Problems: len(a.Problems), Closed: !s.Now().Before(a.Due)})
	}
	return rows, nil
}

func textField(r *http.Request, name string) string {
	return normalizeText(r.FormValue(name))
}

// normalizeText prepares typed text for saving: it uses "\n" for line endings,
// which browsers send as "\r\n", and removes surrounding blank space.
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
