package web

import (
	"bytes"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jo3-l/lonemark/internal/db"
)

// post submits a form whose fields alternate between names and values.
func (site *testSite) post(path string, fields ...string) *httptest.ResponseRecorder {
	form := url.Values{}
	for i := 0; i < len(fields); i += 2 {
		form.Set(fields[i], fields[i+1])
	}
	req := httptest.NewRequest("POST", path, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w := httptest.NewRecorder()
	site.Handler().ServeHTTP(w, req)
	return w
}

// mustPost submits a form and checks that it's accepted.
func (site *testSite) mustPost(path string, fields ...string) {
	site.t.Helper()
	if w := site.post(path, fields...); w.Code != http.StatusSeeOther {
		site.t.Fatalf("POST %s: status %d, body:\n%s", path, w.Code, w.Body)
	}
}

// mustReject submits a form and checks that the page shown has every text.
func (site *testSite) mustReject(path string, texts []string, fields ...string) {
	site.t.Helper()
	w := site.post(path, fields...)
	if w.Code != http.StatusUnprocessableEntity {
		site.t.Errorf("POST %s: status %d, want it rejected", path, w.Code)
	}
	for _, text := range append(texts, "Nothing was changed.") {
		if !strings.Contains(w.Body.String(), text) {
			site.t.Errorf("POST %s: the page doesn't have %q", path, text)
		}
	}
}

func (site *testSite) mustAssignment(key string) *db.Assignment {
	site.t.Helper()
	a, err := site.db.Assignment(key)
	if err != nil || a == nil {
		site.t.Fatalf("assignment %s: %v, %v", key, a, err)
	}
	return a
}

func TestAdminPages(t *testing.T) {
	site := newTestSite(t)
	for _, path := range []string{"/admin", "/admin/agents", "/admin/new-course", "/admin/c/c", "/admin/c/adhoc",
		"/admin/c/c/new-assignment", "/admin/a/c/a"} {
		if w := site.get(path); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "</html>") {
			t.Errorf("GET %s: status %d, body:\n%s", path, w.Code, w.Body)
		}
	}
	for _, path := range []string{"/admin/c/none", "/admin/a/c/none", "/admin/c/none/new-assignment"} {
		if w := site.get(path); w.Code != http.StatusNotFound {
			t.Errorf("GET %s: status %d, want 404", path, w.Code)
		}
	}
}

func TestAdminCourse(t *testing.T) {
	site := newTestSite(t)
	site.mustPost("/admin/new-course", "id", "d", "name", "Second")
	site.mustReject("/admin/new-course", []string{"already a course", "Typed name"}, "id", "d", "name", "Typed name")
	site.mustPost("/admin/c/d", "name", "Renamed", "code", "D 1", "grader_prompt", "Line 1\r\nLine 2")
	course, err := site.db.Course("d")
	if err != nil {
		t.Fatal(err)
	}
	if want := (db.Course{ID: "d", Name: "Renamed", Code: "D 1", GraderPrompt: "Line 1\nLine 2"}); *course != want {
		t.Errorf("course = %+v, want %+v", *course, want)
	}
	site.mustPost("/admin/c/d/delete")
	site.mustReject("/admin/c/c/delete", nil)
}

// assignmentForm is the form on an assignment's page. Fields may be repeated.
type assignmentForm struct {
	url.Values
	figures map[string]string // name to content
}

// openForm returns the form as the page for c/a would submit it if nothing were
// changed.
func (site *testSite) openForm() assignmentForm {
	site.t.Helper()
	a := site.mustAssignment("c/a")
	version, err := assignmentVersion(a)
	if err != nil {
		site.t.Fatal(err)
	}
	if body := site.get("/admin/a/c/a").Body.String(); !strings.Contains(body, version) {
		site.t.Error("the page doesn't have the assignment's version")
	}
	form := assignmentForm{Values: url.Values{"version": {version}, "title": {a.Title}, "due": {a.Due.Local().Format(dueLayout)}}}
	for _, p := range a.Problems {
		form.addProblem(p.ID, formatPoints(p.Points), p.Statement)
	}
	return form
}

func (form assignmentForm) addProblem(id, points, statement string) {
	form.Add("problem_id", id)
	form.Add("problem_points", points)
	form.Add("problem_bonus", "no")
	form.Add("problem_statement", statement)
	form.Add("problem_short_statement", "")
	form.Add("problem_grading_notes", "")
}

func (site *testSite) postForm(path string, form assignmentForm) *httptest.ResponseRecorder {
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	for name, values := range form.Values {
		for _, value := range values {
			mw.WriteField(name, value)
		}
	}
	for name, content := range form.figures {
		fw, _ := mw.CreateFormFile("figures", name)
		io.WriteString(fw, content)
	}
	mw.Close()
	req := httptest.NewRequest("POST", path, &body)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	w := httptest.NewRecorder()
	site.Handler().ServeHTTP(w, req)
	return w
}

func (site *testSite) mustSave(path string, form assignmentForm) {
	site.t.Helper()
	if w := site.postForm(path, form); w.Code != http.StatusSeeOther {
		site.t.Fatalf("POST %s: status %d, body:\n%s", path, w.Code, w.Body)
	}
}

func (site *testSite) mustNotSave(path string, form assignmentForm, reason string) {
	site.t.Helper()
	w := site.postForm(path, form)
	if w.Code != http.StatusUnprocessableEntity || !strings.Contains(w.Body.String(), reason) {
		site.t.Errorf("POST %s: status %d, body:\n%s\nwant it refused with %q", path, w.Code, w.Body, reason)
	}
}

const boxSVG = `<svg xmlns="http://www.w3.org/2000/svg" width="9" height="9"/>`

func TestAdminCreateAssignment(t *testing.T) {
	site := newTestSite(t)
	form := assignmentForm{url.Values{"id": {"b"}, "title": {"Second"}, "number": {"2"}, "due": {testDue.Local().Format(dueLayout)}},
		map[string]string{"box.svg": boxSVG}}
	form.addProblem("1(a)", "2.5", "Show\r\n$x = x$.")
	form.addProblem("1(b)", "3", `#image("box.svg", alt: "A box")`)
	form.Values["problem_bonus"][1] = "yes"
	site.mustSave("/admin/c/c/new-assignment", form)
	site.mustNotSave("/admin/c/c/new-assignment", form, "already exists")

	a := site.mustAssignment("c/b")
	want := []db.Problem{{ID: "1(a)", Points: 2.5, Statement: "Show\n$x = x$."},
		{ID: "1(b)", Points: 3, Bonus: true, Statement: `#image("box.svg", alt: "A box")`}}
	if a.Title != "Second" || a.Num != int64(2) || !a.Due.Equal(testDue) || !slices.Equal(a.Problems, want) {
		t.Errorf("created %+v", a)
	}
}

func TestAdminSaveAssignment(t *testing.T) {
	site := newTestSite(t)
	form := site.openForm()
	form.Set("title", "Renamed")
	form.addProblem("2", "3", "New.")
	slices.Reverse(form.Values["problem_id"])
	slices.Reverse(form.Values["problem_points"])
	slices.Reverse(form.Values["problem_statement"])
	site.mustSave("/admin/a/c/a", form)
	a := site.mustAssignment("c/a")
	want := []db.Problem{{ID: "2", Points: 3, Statement: "New."}, {ID: "1", Points: 4, Statement: "Original statement."}}
	if a.Title != "Renamed" || a.Num != nil || !slices.Equal(a.Problems, want) {
		t.Errorf("saved %+v", a)
	}

	form = site.openForm()
	form.Set("due", "2020-01-01T00:00")
	site.mustNotSave("/admin/a/c/a", form, "in the past")
	form = site.openForm()
	form.addProblem("3", "1", "$undefinedname$")
	site.mustNotSave("/admin/a/c/a", form, "problem 3 does not compile")
	form = site.openForm()
	form.Values["problem_points"][0] = "many"
	site.mustNotSave("/admin/a/c/a", form, "points must be a number")
	form = site.openForm()
	form.Values["problem_points"] = form.Values["problem_points"][1:]
	site.mustNotSave("/admin/a/c/a", form, "missing")
}

// Saving a page that is out of date must not undo what an agent did meanwhile.
func TestAdminSaveAfterEditElsewhere(t *testing.T) {
	site := newTestSite(t)
	form := site.openForm()
	err := site.db.UpdateAssignment("c/a", func(a *db.Assignment, _ map[string][]byte) error {
		a.Problems = append(a.Problems, db.Problem{ID: "2", Points: 1, Statement: "Added by an agent."})
		return nil
	}, site.now)
	if err != nil {
		t.Fatal(err)
	}
	site.mustNotSave("/admin/a/c/a", form, "changed elsewhere")
	if a := site.mustAssignment("c/a"); len(a.Problems) != 2 {
		t.Errorf("problems = %+v", a.Problems)
	}
}

// The form shows the due date without its seconds, which must not be lost (or
// count as a change of a due date that has passed).
func TestAdminKeepsDueSeconds(t *testing.T) {
	site := newTestSite(t)
	due := testDue.Add(59 * time.Second)
	err := site.db.UpdateAssignment("c/a", func(a *db.Assignment, _ map[string][]byte) error {
		a.Due = due
		return nil
	}, site.now)
	if err != nil {
		t.Fatal(err)
	}
	site.now = due.Add(time.Second)
	site.mustSave("/admin/a/c/a", site.openForm())
	if a := site.mustAssignment("c/a"); !a.Due.Equal(due) {
		t.Errorf("due = %v, want %v", a.Due, due)
	}
}

func TestAdminFigures(t *testing.T) {
	site := newTestSite(t)
	statement := `#image("box.svg", alt: "A box")`
	preview := assignmentForm{Values: url.Values{"assignment": {"c/a"}, "source": {statement}}}
	checkPreview := func(want string) {
		t.Helper()
		if body := site.postForm("/admin/preview", preview).Body.String(); !strings.Contains(body, want) {
			t.Errorf("the preview doesn't have %q:\n%s", want, body)
		}
	}
	checkPreview("doesn't compile")
	preview.figures = map[string]string{"box.svg": boxSVG}
	checkPreview("A box")

	form := site.openForm()
	form.figures = map[string]string{"notes.txt": "x"}
	site.mustNotSave("/admin/a/c/a", form, "isn't an image")
	form.figures = map[string]string{"box.svg": boxSVG}
	form.Values["problem_statement"][0] = statement
	site.mustSave("/admin/a/c/a", form)
	preview.figures = nil
	checkPreview("A box")

	form = site.openForm()
	form.Set("remove_figure", "box.svg")
	site.mustNotSave("/admin/a/c/a", form, "does not compile")
	form.Values["problem_statement"][0] = "Text."
	site.mustSave("/admin/a/c/a", form)
	if figures, err := site.db.AssignmentFiles("c/a"); err != nil || len(figures) > 0 {
		t.Errorf("after removing it: %v, %v", figures, err)
	}
}

func TestAdminDeleteAssignment(t *testing.T) {
	site := newTestSite(t)
	site.submit("Answer.")
	if w := site.post("/admin/a/c/a/delete"); w.Code != http.StatusUnprocessableEntity {
		t.Errorf("with a submission: status %d", w.Code)
	}
	site = newTestSite(t)
	site.mustPost("/admin/a/c/a/delete")
	if a, err := site.db.Assignment("c/a"); a != nil || err != nil {
		t.Errorf("after deleting it: %v, %v", a, err)
	}
}

func TestCrossOriginPostRefused(t *testing.T) {
	site := newTestSite(t)
	req := httptest.NewRequest("POST", "/admin/a/c/a/delete", nil)
	req.Header.Set("Sec-Fetch-Site", "cross-site")
	w := httptest.NewRecorder()
	site.Handler().ServeHTTP(w, req)
	if w.Code != http.StatusForbidden {
		t.Errorf("status %d, want 403", w.Code)
	}
	site.mustAssignment("c/a")
}
