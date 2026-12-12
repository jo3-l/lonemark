// Package web serves the student-facing pages.
package web

import (
	"bytes"
	"embed"
	"html/template"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/jo3-l/lonemark/internal/db"
	"github.com/jo3-l/lonemark/internal/typsthtml"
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

// Server serves the pages. Handlers read what they need from the database
// (content, submissions, results), derive their views with pure functions,
// and render.
type Server struct {
	db    *db.DB
	typst *typsthtml.Renderer
	log   *log.Logger

	Now func() time.Time // overridable for tests
}

func NewServer(db *db.DB, typst *typsthtml.Renderer, logger *log.Logger) *Server {
	return &Server{db: db, typst: typst, log: logger, Now: time.Now}
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", s.home)
	mux.HandleFunc("GET /c/{course}", s.course)
	mux.HandleFunc("GET /a/{course}/{id}", s.assignment)
	mux.HandleFunc("GET /a/{course}/{id}/template", s.downloadTemplate)
	mux.HandleFunc("POST /a/{course}/{id}/submit", s.submit)
	mux.Handle("GET /fonts/", fontHandler())
	return mux
}

// page is the data every page template gets.
type page struct {
	Title      string
	ContentErr string       // shown in a banner
	Style      template.CSS // Typst's MathML CSS
	Nav        []navItem    // the sidebar's courses
	Current    string       // the current course's ID, highlighted in the sidebar
	Crumbs     []crumb      // the breadcrumb trail; the last one is the current page
}

type navItem struct{ ID, Label, Href string }

type crumb struct{ Label, Href string }

// begin loads the content and starts a page.
func (s *Server) begin(title string) (page, *db.Content) {
	c, err := s.db.Content()
	p := page{Title: title, Style: template.CSS(s.typst.Style())}
	if err != nil {
		p.ContentErr = err.Error()
	}
	if c != nil {
		for _, co := range c.Courses {
			p.Nav = append(p.Nav, navItem{ID: co.ID, Label: co.Name, Href: courseHref(co)})
		}
	}
	return p, c
}

func (s *Server) render(w http.ResponseWriter, status int, name string, data any) {
	var buf bytes.Buffer
	if err := templates.ExecuteTemplate(&buf, name, data); err != nil {
		s.log.Printf("template %s: %v", name, err)
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("content-type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	buf.WriteTo(w)
}

// lookupAssignment finds the assignment named in the URL, or responds 404.
func (s *Server) lookupAssignment(w http.ResponseWriter, r *http.Request) *db.Assignment {
	var a *db.Assignment
	if c, _ := s.db.Content(); c != nil {
		a = c.Assignment(r.PathValue("course"), r.PathValue("id"))
	}
	if a == nil {
		http.NotFound(w, r)
	}
	return a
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
