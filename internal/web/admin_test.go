package web

import (
	"bytes"
	"fmt"
	"io"
	"maps"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"github.com/jo3-l/lonemark/internal/db"
)

const boxSVG = `<svg xmlns="http://www.w3.org/2000/svg" width="9" height="9"/>`

// boxProblem needs the figure box.svg.
var boxProblem = db.Problem{ID: "1", Points: 4, Statement: `#image("box.svg", alt: "A box")`}

// postForm submits a form. Every uploaded figure has the content boxSVG.
func (site *testSite) postForm(path string, form url.Values, figureNames ...string) *httptest.ResponseRecorder {
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	for name, values := range form {
		for _, value := range values {
			mw.WriteField(name, value)
		}
	}
	for _, name := range figureNames {
		fw, _ := mw.CreateFormFile("figures", name)
		io.WriteString(fw, boxSVG)
	}
	mw.Close()
	req := httptest.NewRequest("POST", path, &body)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	w := httptest.NewRecorder()
	site.Handler().ServeHTTP(w, req)
	return w
}

// mustAccept submits a form and checks that it's accepted.
func (site *testSite) mustAccept(path string, form url.Values, figureNames ...string) {
	site.t.Helper()
	if w := site.postForm(path, form, figureNames...); w.Code != http.StatusSeeOther {
		site.t.Fatalf("POST %s: status %d, body:\n%s", path, w.Code, w.Body)
	}
}

// mustReject submits a form and checks that it's rejected for the given reason.
func (site *testSite) mustReject(reason, path string, form url.Values, figureNames ...string) {
	site.t.Helper()
	w := site.postForm(path, form, figureNames...)
	if w.Code != http.StatusUnprocessableEntity || !strings.Contains(w.Body.String(), reason) {
		site.t.Errorf("POST %s: status %d, body:\n%s\nwant it rejected with %q", path, w.Code, w.Body, reason)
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

var versionInput = regexp.MustCompile(`name="version" value="(\w+)"`)

// openForm opens the admin page of c/a and returns its form, with nothing changed.
func (site *testSite) openForm() url.Values {
	site.t.Helper()
	version := versionInput.FindStringSubmatch(site.get("/admin/a/c/a").Body.String())
	if version == nil {
		site.t.Fatal("the page doesn't have the assignment's version")
	}
	a := site.mustAssignment("c/a")
	form := url.Values{"version": {version[1]}, "title": {a.Title}, "number": {fmt.Sprint(a.Num)},
		"due": {a.Due.Local().Format(dueLayout)}}
	setProblems(form, a.Problems...)
	return form
}

// setProblems replaces the problems in an assignment's form.
func setProblems(form url.Values, problems ...db.Problem) {
	maps.DeleteFunc(form, func(name string, _ []string) bool { return strings.HasPrefix(name, "problem_") })
	for _, p := range problems {
		bonus := "no"
		if p.Bonus {
			bonus = "yes"
		}
		form.Add("problem_id", p.ID)
		form.Add("problem_points", formatPoints(p.Points))
		form.Add("problem_bonus", bonus)
		form.Add("problem_statement", p.Statement)
		form.Add("problem_short_statement", p.ShortStatement)
		form.Add("problem_grading_notes", p.GradingNotes)
	}
}

func TestAdminCreateAndEditCourse(t *testing.T) {
	t.Parallel()
	site := newTestSite(t)
	expectCourse := func(want db.Course) {
		t.Helper()
		if got, err := site.db.Course(want.ID); err != nil || !reflect.DeepEqual(got, &want) {
			t.Errorf("course = %+v, %v; want %+v", got, err, want)
		}
	}
	site.mustAccept("/admin/new-course", url.Values{"id": {"d"}, "name": {"New"}})
	expectCourse(db.Course{ID: "d", Name: "New"})
	site.mustAccept("/admin/c/d", url.Values{"name": {"Renamed"}, "code": {"D 1"}, "grader_prompt": {"Be fair."}})
	expectCourse(db.Course{ID: "d", Name: "Renamed", Code: "D 1", GraderPrompt: "Be fair."})
}

// Creating a course must not overwrite one that has the same ID.
func TestAdminCreateDuplicateCourse(t *testing.T) {
	t.Parallel()
	site := newTestSite(t)
	w := site.postForm("/admin/new-course", url.Values{"id": {"c"}, "name": {"Typed name"}})
	if w.Code != http.StatusUnprocessableEntity {
		t.Errorf("status %d, want 422", w.Code)
	}
	for _, text := range []string{"already a course", "Typed name"} {
		if !strings.Contains(w.Body.String(), text) {
			t.Errorf("the page doesn't have %q", text)
		}
	}
	if course, err := site.db.Course("c"); err != nil || course.Name != "Course" {
		t.Errorf("existing course = %+v, %v; want it unchanged", course, err)
	}
}

func TestAdminCreateAssignment(t *testing.T) {
	t.Parallel()
	site := newTestSite(t)
	want := &db.Assignment{
		ID: "b", Course: &db.Course{ID: "c", Name: "Course"}, Title: "Second", Num: int64(2), Due: testDue,
		Problems: []db.Problem{
			{ID: "1(a)", Points: 2.5, Statement: "Show\n$x = x$.", ShortStatement: "Identity", GradingNotes: "Be strict."},
			{ID: "1(b)", Points: 3, Bonus: true, Statement: boxProblem.Statement},
		},
	}
	form := url.Values{"id": {"b"}, "title": {"Second"}, "number": {"2"}, "due": {testDue.Local().Format(dueLayout)}}
	setProblems(form, want.Problems...)
	form["problem_statement"][0] = "Show\r\n$x = x$." // browsers send line breaks as \r\n
	site.mustAccept("/admin/c/c/new-assignment", form, "box.svg")

	if got := site.mustAssignment("c/b"); !reflect.DeepEqual(got, want) {
		t.Errorf("assignment = %+v\nwant %+v", got, want)
	}
	if figures, err := site.db.AssignmentFiles("c/b"); err != nil || string(figures["box.svg"]) != boxSVG {
		t.Errorf("figures = %q, %v; want box.svg", figures, err)
	}
}

func TestAdminSaveAssignment(t *testing.T) {
	t.Parallel()
	site := newTestSite(t)
	want := site.mustAssignment("c/a")
	want.Title, want.Num = "Renamed", nil
	want.Problems = []db.Problem{{ID: "2", Points: 3, Statement: "Added above."}, want.Problems[0]}

	form := site.openForm()
	form.Set("title", "Renamed")
	form.Set("number", "")
	setProblems(form, want.Problems...)
	site.mustAccept("/admin/a/c/a", form)
	if got := site.mustAssignment("c/a"); !reflect.DeepEqual(got, want) {
		t.Errorf("assignment = %+v\nwant %+v", got, want)
	}
}

func TestAdminInvalidProblems(t *testing.T) {
	t.Parallel()
	site := newTestSite(t)
	before := site.mustAssignment("c/a")
	for _, tc := range []struct {
		reason string
		edit   func(form url.Values)
	}{
		{"problem 1 does not compile", func(form url.Values) { form.Set("problem_statement", "$undefinedname$") }},
		{"points must be a number", func(form url.Values) { form.Set("problem_points", "many") }},
		{"fields of the problems are missing", func(form url.Values) { form.Del("problem_points") }},
	} {
		form := site.openForm()
		tc.edit(form)
		site.mustReject(tc.reason, "/admin/a/c/a", form)
	}
	if got := site.mustAssignment("c/a"); !reflect.DeepEqual(got, before) {
		t.Errorf("assignment = %+v\nwant it unchanged: %+v", got, before)
	}
}

// Saving a page that is out of date must not undo what an agent did meanwhile.
func TestAdminSaveAfterEditElsewhere(t *testing.T) {
	t.Parallel()
	site := newTestSite(t)
	form := site.openForm()

	edited := site.mustAssignment("c/a")
	edited.Title = "Edited by an agent"
	if err := site.db.UpdateAssignment(edited, nil, site.now); err != nil {
		t.Fatal(err)
	}

	site.mustReject("changed elsewhere", "/admin/a/c/a", form)
	if got := site.mustAssignment("c/a"); got.Title != edited.Title {
		t.Errorf("title = %q, want the agent's", got.Title)
	}
}

func TestAdminFigures(t *testing.T) {
	t.Parallel()
	site := newTestSite(t)
	form := site.openForm()
	setProblems(form, boxProblem)
	site.mustReject("isn't an image", "/admin/a/c/a", form, "notes.txt")
	site.mustAccept("/admin/a/c/a", form, "box.svg")

	// Saving without uploading it again keeps it.
	site.mustAccept("/admin/a/c/a", site.openForm())
	if figures, err := site.db.AssignmentFiles("c/a"); err != nil || string(figures["box.svg"]) != boxSVG {
		t.Errorf("figures = %q, %v; want box.svg", figures, err)
	}

	// It can be removed only once no problem uses it.
	form = site.openForm()
	form.Set("remove_figure", "box.svg")
	site.mustReject("problem 1 does not compile", "/admin/a/c/a", form)
	form.Set("problem_statement", "No figure.")
	site.mustAccept("/admin/a/c/a", form)
	if figures, err := site.db.AssignmentFiles("c/a"); err != nil || len(figures) > 0 {
		t.Errorf("figures = %q, %v; want none", figures, err)
	}
}

// A preview can use both figures that are being uploaded and saved ones.
func TestAdminPreview(t *testing.T) {
	t.Parallel()
	site := newTestSite(t)
	form := url.Values{"assignment": {"c/a"}, "source": {boxProblem.Statement}}
	expectPreview := func(when, want string, figureNames ...string) {
		t.Helper()
		if body := site.postForm("/admin/preview", form, figureNames...).Body.String(); !strings.Contains(body, want) {
			t.Errorf("%s: the preview doesn't have %q:\n%s", when, want, body)
		}
	}
	expectPreview("without the figure", "doesn't compile")
	expectPreview("uploading the figure", `alt="A box"`, "box.svg")

	if err := site.db.UpdateAssignment(site.mustAssignment("c/a"), map[string][]byte{"box.svg": []byte(boxSVG)}, site.now); err != nil {
		t.Fatal(err)
	}
	expectPreview("with the figure saved", `alt="A box"`)
}

// Other websites can't submit forms to this one, which has no login.
func TestCrossOriginPostRefused(t *testing.T) {
	t.Parallel()
	site := newTestSite(t)
	deleteFrom := func(fetchSite string) int {
		req := httptest.NewRequest("POST", "/admin/a/c/a/delete", nil)
		req.Header.Set("Sec-Fetch-Site", fetchSite)
		w := httptest.NewRecorder()
		site.Handler().ServeHTTP(w, req)
		return w.Code
	}
	if code := deleteFrom("cross-site"); code != http.StatusForbidden {
		t.Errorf("from another site: status %d, want 403", code)
	}
	site.mustAssignment("c/a")
	if code := deleteFrom("same-origin"); code != http.StatusSeeOther {
		t.Errorf("from this site: status %d, want 303", code)
	}
	if a, err := site.db.Assignment("c/a"); a != nil || err != nil {
		t.Errorf("after deleting it: %v, %v", a, err)
	}
}
