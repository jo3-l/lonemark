// Package web serves the site: the student-facing pages, and the admin pages for
// managing courses and assignments (admin*.go).
package web

import (
	"bytes"
	"embed"
	"fmt"
	"html/template"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/jo3-l/lonemark/internal/db"
	"github.com/jo3-l/lonemark/internal/typst"
)

//go:embed templates/*.html
var templateFS embed.FS

// fontFS holds the bundled web fonts and their licences, served under /fonts/.
//
//go:embed fonts
var fontFS embed.FS

var templates = template.Must(template.New("").
	Funcs(template.FuncMap{"join": strings.Join}).
	ParseFS(templateFS, "templates/*.html"))

// Server serves the pages.
type Server struct {
	db    *db.DB
	typst *typst.Renderer
	log   *log.Logger

	Now func() time.Time // overridable for tests
}

func NewServer(db *db.DB, renderer *typst.Renderer, logger *log.Logger) *Server {
	return &Server{db: db, typst: renderer, log: logger, Now: time.Now}
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", s.home)
	mux.HandleFunc("GET /c/{course}", s.course)
	mux.HandleFunc("GET /a/{course}/{id}", s.assignment)
	mux.HandleFunc("GET /a/{course}/{id}/template", s.downloadTemplate)
	mux.HandleFunc("POST /a/{course}/{id}/submit", s.submit)
	mux.Handle("GET /fonts/", fontHandler())
	s.handleAdmin(mux)
	// There is no login, so stop other websites from submitting forms to this one.
	return http.NewCrossOriginProtection().Handler(mux)
}

// page is the data every page template gets.
type page struct {
	Title   string
	Style   template.CSS // Typst's MathML CSS
	Nav     []navItem    // the sidebar's courses
	Current string       // the current course's ID, highlighted in the sidebar
	Admin   bool         // whether it's an admin page
	Crumbs  []crumb      // the breadcrumb trail; the last one is the current page
}

type navItem struct{ ID, Label, Href string }

type crumb struct{ Label, Href string }

// newPage returns a page whose sidebar lists the courses.
func (s *Server) newPage(title string) (page, error) {
	courses, err := s.db.Courses(db.IncludeAdhocIfNonempty)
	if err != nil {
		return page{}, err
	}
	p := page{Title: title, Style: template.CSS(s.typst.MathCSS())}
	for _, co := range courses {
		p.Nav = append(p.Nav, navItem{ID: co.ID, Label: co.Name, Href: courseHref(co)})
	}
	return p, nil
}

func (s *Server) render(w http.ResponseWriter, status int, name string, data any) {
	var buf bytes.Buffer
	if err := templates.ExecuteTemplate(&buf, name, data); err != nil {
		s.serverError(w, fmt.Errorf("template %s: %w", name, err))
		return
	}
	w.Header().Set("content-type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	buf.WriteTo(w)
}

// serverError logs err and responds 500.
func (s *Server) serverError(w http.ResponseWriter, err error) {
	s.log.Print(err)
	http.Error(w, err.Error(), http.StatusInternalServerError)
}

// lookupAssignment finds the assignment named in the URL. If there is none, or
// it can't be read, it responds with an error and returns nil.
func (s *Server) lookupAssignment(w http.ResponseWriter, r *http.Request) *db.Assignment {
	a, err := s.db.Assignment(r.PathValue("course") + "/" + r.PathValue("id"))
	if err != nil {
		s.serverError(w, err)
		return nil
	}
	if a == nil {
		http.NotFound(w, r)
	}
	return a
}

// lookupCourse finds the course named in the URL. If there is none, or it can't
// be read, it responds with an error and returns nil.
func (s *Server) lookupCourse(w http.ResponseWriter, r *http.Request) *db.Course {
	co, err := s.db.Course(r.PathValue("course"))
	if err != nil {
		s.serverError(w, err)
		return nil
	}
	if co == nil {
		http.NotFound(w, r)
	}
	return co
}

// fontHandler serves the bundled fonts. They never change between builds,
// so browsers may cache them for a long time.
func fontHandler() http.Handler {
	fs := http.FileServerFS(fontFS)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "public, max-age=604800")
		fs.ServeHTTP(w, r)
	})
}
