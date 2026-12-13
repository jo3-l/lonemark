package web

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json/v2"
	"errors"
	"fmt"
	"html/template"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jo3-l/lonemark/internal/db"
	"github.com/jo3-l/lonemark/internal/typsthtml"
)

// adminAssignmentView is the page for a new or existing assignment. It is one
// form, which the page's script submits: if saving fails, it shows the response
// and keeps what was typed.
type adminAssignmentView struct {
	page
	New             bool
	Assignment      *db.Assignment // without problems if it's new
	Due             string         // as in dueLayout
	TimeZone        string         // of Due
	Version         string         // see assignmentVersion
	Action          string         // where the form is sent
	Problems        []adminProblemItem
	BlankProblem    adminProblemItem // copied to add a problem
	Figures         []string
	FigureTypes     string // the file input's accept attribute
	Saved           bool   // whether it was just saved
	Meta            []string
	StudentViewHref string
	Submitted       bool // whether there are submissions, so it can't be deleted
}

type adminProblemItem struct {
	Problem db.Problem
	Points  string
	Preview problemPreview
	Editing bool // whether its fields are shown at first
}

// problemPreview is a rendered statement, or the error if it doesn't compile.
type problemPreview struct {
	HTML template.HTML
	Err  string
}

func (s *Server) adminNewAssignment(w http.ResponseWriter, r *http.Request) {
	course := s.lookupCourse(w, r)
	if course == nil {
		return
	}
	p, err := s.newAdminPage("New assignment", crumb{courseLabel(course), adminCourseHref(course)}, crumb{"New assignment", ""})
	if err != nil {
		s.serverError(w, err)
		return
	}
	p.Current = course.ID
	s.render(w, http.StatusOK, "admin_assignment.html", adminAssignmentView{
		page: p, New: true, Assignment: &db.Assignment{Course: course}, TimeZone: s.Now().Local().Format("MST"),
		Action:       adminCourseHref(course) + "/new-assignment",
		Problems:     []adminProblemItem{{Problem: db.Problem{ID: "1"}, Points: "10", Editing: true}},
		BlankProblem: adminProblemItem{Points: "10", Editing: true},
		FigureTypes:  strings.Join(typsthtml.ImageExts, ","),
	})
}

func (s *Server) adminAssignment(w http.ResponseWriter, r *http.Request) {
	a := s.lookupAssignment(w, r)
	if a == nil {
		return
	}
	p, err := s.newAdminPage(a.Title, crumb{courseLabel(a.Course), adminCourseHref(a.Course)}, crumb{a.ShortName(), ""})
	if err != nil {
		s.serverError(w, err)
		return
	}
	p.Current = a.Course.ID
	figures, err := s.db.AssignmentFiles(a.Key())
	if err != nil {
		s.serverError(w, err)
		return
	}
	latest, err := s.db.LatestSubmission(a.Key())
	if err != nil {
		s.serverError(w, err)
		return
	}
	version, err := assignmentVersion(a)
	if err != nil {
		s.serverError(w, err)
		return
	}
	v := adminAssignmentView{
		page: p, Assignment: a, Due: a.Due.Local().Format(dueLayout), TimeZone: a.Due.Local().Format("MST"),
		Version: version, Action: adminAssignmentHref(a),
		BlankProblem: adminProblemItem{Points: "10", Editing: true},
		Figures:      slices.Sorted(maps.Keys(figures)), FigureTypes: strings.Join(typsthtml.ImageExts, ","),
		Saved: r.URL.Query().Has("saved"), StudentViewHref: assignmentHref(a), Submitted: latest != nil,
	}
	points, bonus := a.TotalPoints()
	v.Meta = []string{a.Key(), formatPoints(points) + " points"}
	if bonus > 0 {
		v.Meta = append(v.Meta, formatPoints(bonus)+" bonus")
	}
	if latest != nil {
		v.Meta = append(v.Meta, "submitted "+formatTime(latest.SubmittedAt))
	}
	var statements []string
	for _, problem := range a.Problems {
		statements = append(statements, problem.Statement)
	}
	for i, part := range s.typst.RenderHTMLParts(r.Context(), htmlHeader, statements, figures) {
		v.Problems = append(v.Problems, adminProblemItem{Problem: a.Problems[i], Points: formatPoints(a.Problems[i].Points),
			Preview: problemPreview{template.HTML(part.HTML), part.Err}})
	}
	s.render(w, http.StatusOK, "admin_assignment.html", v)
}

// adminPreview renders the Typst in the form field "source". It may use the
// figures of the assignment whose key is in the field "assignment", if any, and
// those uploaded with it.
func (s *Server) adminPreview(w http.ResponseWriter, r *http.Request) {
	figures, err := readAssignmentUpload(w, r)
	if err != nil {
		http.Error(w, err.Error(), http.StatusUnprocessableEntity)
		return
	}
	if key := r.FormValue("assignment"); key != "" {
		saved, err := s.db.AssignmentFiles(key)
		if err != nil {
			s.serverError(w, err)
			return
		}
		figures = mergeFiles(saved, figures)
	}
	var preview problemPreview
	html, err := s.typst.RenderHTML(r.Context(), typsthtml.Job{Source: htmlHeader + "\n\n" + textField(r, "source") + "\n", Files: figures})
	if err != nil {
		preview.Err = err.Error()
	}
	preview.HTML = template.HTML(html)
	s.render(w, http.StatusOK, "problem-preview", preview)
}

func (s *Server) adminCreateAssignment(w http.ResponseWriter, r *http.Request) {
	course := s.lookupCourse(w, r)
	if course == nil {
		return
	}
	figures, err := readAssignmentUpload(w, r)
	if err != nil {
		http.Error(w, err.Error(), http.StatusUnprocessableEntity)
		return
	}
	a := &db.Assignment{ID: textField(r, "id"), Course: course}
	err = applyAssignmentForm(r, a)
	if err == nil {
		err = CreateAssignment(r.Context(), s.db, s.typst, a, figures, s.Now())
	}
	if err != nil {
		http.Error(w, err.Error(), http.StatusUnprocessableEntity)
		return
	}
	http.Redirect(w, r, adminAssignmentHref(a)+"?saved", http.StatusSeeOther)
}

func (s *Server) adminSaveAssignment(w http.ResponseWriter, r *http.Request) {
	a := s.lookupAssignment(w, r)
	if a == nil {
		return
	}
	newFigures, err := readAssignmentUpload(w, r)
	if err != nil {
		http.Error(w, err.Error(), http.StatusUnprocessableEntity)
		return
	}
	err = UpdateAssignment(r.Context(), s.db, s.typst, a.Key(), func(a *db.Assignment, figures map[string][]byte) error {
		version, err := assignmentVersion(a)
		if err != nil {
			return err
		}
		if version != r.FormValue("version") {
			return errors.New("it was changed elsewhere, perhaps by an agent, since you opened this page; copy what you need and reload")
		}
		for _, name := range r.Form["remove_figure"] {
			delete(figures, name)
		}
		maps.Copy(figures, newFigures)
		return applyAssignmentForm(r, a)
	}, s.Now())
	if err != nil {
		http.Error(w, err.Error(), http.StatusUnprocessableEntity)
		return
	}
	http.Redirect(w, r, adminAssignmentHref(a)+"?saved", http.StatusSeeOther)
}

func (s *Server) adminDeleteAssignment(w http.ResponseWriter, r *http.Request) {
	a := s.lookupAssignment(w, r)
	if a == nil {
		return
	}
	if err := s.db.DeleteAssignment(a.Key()); err != nil {
		http.Error(w, err.Error(), http.StatusUnprocessableEntity)
		return
	}
	http.Redirect(w, r, adminCourseHref(a.Course), http.StatusSeeOther)
}

// assignmentVersion identifies the contents of an assignment, less its figures.
// The page sends back the version it showed, so that saving it can't undo a
// change made elsewhere in the meantime.
func assignmentVersion(a *db.Assignment) (string, error) {
	data, err := json.Marshal(a)
	if err != nil {
		return "", err
	}
	hash := sha256.Sum256(data)
	return hex.EncodeToString(hash[:]), nil
}

// readAssignmentUpload parses the form in a request and returns the figures
// uploaded with it.
func readAssignmentUpload(w http.ResponseWriter, r *http.Request) (map[string][]byte, error) {
	r.Body = http.MaxBytesReader(w, r.Body, maxUploadBytes)
	if err := r.ParseMultipartForm(maxUploadBytes); err != nil {
		return nil, fmt.Errorf("the upload failed: %w", err)
	}
	figures := map[string][]byte{}
	for _, h := range r.MultipartForm.File["figures"] {
		if h.Filename == "" {
			continue // browsers send this if no file is chosen
		}
		if !typsthtml.IsImageName(h.Filename) {
			return nil, fmt.Errorf("%s isn't an image that Typst can read (%s)", h.Filename, strings.Join(typsthtml.ImageExts, ", "))
		}
		data, err := readFormFile(h)
		if err != nil {
			return nil, err
		}
		figures[h.Filename] = data
	}
	return figures, nil
}

// dueLayout is how <input type="datetime-local"> writes times, which are in this
// computer's time zone.
const dueLayout = "2006-01-02T15:04"

// applyAssignmentForm sets an assignment's details and problems to those in the
// form.
func applyAssignmentForm(r *http.Request, a *db.Assignment) error {
	// The input has no seconds. If it wasn't changed, keep those of the due date.
	if typed := textField(r, "due"); typed != a.Due.Local().Format(dueLayout) {
		due, err := time.ParseInLocation(dueLayout, typed, time.Local)
		if err != nil {
			return errors.New("choose a due date and time")
		}
		a.Due = due
	}
	a.Title, a.ShortTitle, a.Code = textField(r, "title"), textField(r, "short_title"), textField(r, "code")
	a.Num = db.ParseNum(textField(r, "number"))
	a.GradingNotes = textField(r, "grading_notes")

	// Every problem has all of these fields, in the order of the problems.
	ids, points, bonuses := r.Form["problem_id"], r.Form["problem_points"], r.Form["problem_bonus"]
	statements, shortStatements, gradingNotes := r.Form["problem_statement"], r.Form["problem_short_statement"], r.Form["problem_grading_notes"]
	for _, values := range [][]string{points, bonuses, statements, shortStatements, gradingNotes} {
		if len(values) != len(ids) {
			return errors.New("some fields of the problems are missing")
		}
	}
	a.Problems = nil
	for i, id := range ids {
		id = normalizeText(id)
		p, err := strconv.ParseFloat(normalizeText(points[i]), 64)
		if err != nil {
			return fmt.Errorf("problem %q: points must be a number", id)
		}
		a.Problems = append(a.Problems, db.Problem{ID: id, Points: p, Bonus: bonuses[i] == "yes", Statement: normalizeText(statements[i]),
			ShortStatement: normalizeText(shortStatements[i]), GradingNotes: normalizeText(gradingNotes[i])})
	}
	return nil
}

// CreateAssignment adds an assignment to d if it's valid and all its Typst
// compiles. figures are the files that its statements use.
func CreateAssignment(ctx context.Context, d *db.DB, r *typsthtml.Renderer, a *db.Assignment, figures map[string][]byte, now time.Time) error {
	if err := checkCompiles(ctx, r, a, figures); err != nil {
		return err
	}
	return d.CreateAssignment(a, figures, now)
}

// UpdateAssignment changes an assignment in d with edit, if the result is valid
// and all its Typst compiles. edit is called twice, and must make the same
// changes both times; see db.UpdateAssignment.
func UpdateAssignment(ctx context.Context, d *db.DB, r *typsthtml.Renderer, assignmentKey string, edit func(a *db.Assignment, figures map[string][]byte) error, now time.Time) error {
	// Compile an edited copy first: db.UpdateAssignment locks the database while
	// it applies the edit, and compiling takes a while.
	edited, err := d.Assignment(assignmentKey)
	if err != nil {
		return err
	}
	if edited == nil {
		return fmt.Errorf("there is no assignment %q", assignmentKey)
	}
	figures, err := d.AssignmentFiles(assignmentKey)
	if err != nil {
		return err
	}
	if err := edit(edited, figures); err != nil {
		return err
	}
	if err := checkCompiles(ctx, r, edited, figures); err != nil {
		return err
	}
	return d.UpdateAssignment(assignmentKey, edit, now)
}

// checkCompiles returns an error if any of an assignment's Typst doesn't compile.
func checkCompiles(ctx context.Context, r *typsthtml.Renderer, a *db.Assignment, figures map[string][]byte) error {
	if errs := CheckTypstCompiles(ctx, r, a, figures); len(errs) > 0 {
		return errors.New(strings.Join(errs, "\n"))
	}
	return nil
}
