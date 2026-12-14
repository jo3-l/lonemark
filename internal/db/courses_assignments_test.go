package db

import (
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

// validAssignment returns an assignment of co with every optional field left out.
func validAssignment(co *Course, id string, due time.Time) *Assignment {
	return &Assignment{ID: id, Course: co, Title: "A1", Due: due,
		Problems: []Problem{{ID: "1", Points: 5, Statement: "Prove it."}}}
}

// addTestAssignment saves the course c and its assignment a.
func addTestAssignment(t *testing.T, d *DB) *Assignment {
	t.Helper()
	co := &Course{ID: "c", Name: "Course"}
	if err := d.SaveCourse(co); err != nil {
		t.Fatal(err)
	}
	a := validAssignment(co, "a", t0)
	if err := d.CreateAssignment(a, nil, beforeDue); err != nil {
		t.Fatal(err)
	}
	return a
}

func TestCourseAndAssignmentRoundTrip(t *testing.T) {
	d := openTest(t)
	co := &Course{ID: "cs341", Name: "CS 341: Algorithms", Code: "CS 341", GraderPrompt: "Be fair."}
	if err := d.SaveCourse(co); err != nil {
		t.Fatal(err)
	}
	if got, err := d.Course("cs341"); err != nil || !reflect.DeepEqual(got, co) {
		t.Errorf("course = %+v, %v; want %+v", got, err, co)
	}
	full := &Assignment{
		ID: "a3", Course: co, Title: "Assignment 3", ShortTitle: "A3", Due: t0, Num: int64(3),
		Code: "CS 341E", GradingNotes: "Be strict.",
		// The problems aren't in the order their IDs sort.
		Problems: []Problem{
			{ID: "10", Points: 2.5, Statement: "'''\\ \"x\"\n", ShortStatement: "Short", GradingNotes: "Note"},
			{ID: "2(a)", Points: 5, Bonus: true, Statement: "Prove it."},
		},
	}
	files := map[string][]byte{"figs/tree.svg": []byte("<svg/>"), "empty": {}}
	textNum := validAssignment(co, "a4", t0)
	textNum.Num = "3"
	noNum := validAssignment(&Course{ID: AdhocID, Name: "Ad hoc"}, "warmup", t0)
	for _, tc := range []struct {
		a     *Assignment
		files map[string][]byte
	}{{full, files}, {textNum, map[string][]byte{}}, {noNum, map[string][]byte{}}} {
		if err := d.CreateAssignment(tc.a, tc.files, beforeDue); err != nil {
			t.Fatal(err)
		}
		if got, err := d.Assignment(tc.a.Key()); err != nil || !reflect.DeepEqual(got, tc.a) {
			t.Errorf("assignment = %+v, %v; want %+v", got, err, tc.a)
		}
		if got, err := d.AssignmentFiles(tc.a.Key()); err != nil || !reflect.DeepEqual(got, tc.files) {
			t.Errorf("files of %s = %v, %v; want %v", tc.a.Key(), got, err, tc.files)
		}
	}

	if co, err := d.Course("none"); co != nil || err != nil {
		t.Errorf("missing course = %+v, %v", co, err)
	}
	if a, err := d.Assignment("cs341/none"); a != nil || err != nil {
		t.Errorf("missing assignment = %+v, %v", a, err)
	}
}

func TestListCoursesAndAssignments(t *testing.T) {
	d := openTest(t)
	courseIDs := func(adhocPolicy AdhocPolicy) []string {
		t.Helper()
		courses, err := d.Courses(adhocPolicy)
		if err != nil {
			t.Fatal(err)
		}
		var ids []string
		for _, co := range courses {
			ids = append(ids, co.ID)
		}
		return ids
	}
	if got := courseIDs(IncludeAdhocIfNonempty); len(got) > 0 {
		t.Errorf("a new database has the courses %v", got)
	}
	if got, want := courseIDs(IncludeAdhocAlways), []string{AdhocID}; !slices.Equal(got, want) {
		t.Errorf("a new database has the courses %v, want %v", got, want)
	}
	b, z := &Course{ID: "b", Name: "B"}, &Course{ID: "z", Name: "Z"}
	for _, co := range []*Course{z, b} {
		if err := d.SaveCourse(co); err != nil {
			t.Fatal(err)
		}
	}
	for _, a := range []*Assignment{
		validAssignment(b, "late", t0.Add(time.Hour)),
		validAssignment(b, "tied2", t0),
		validAssignment(b, "tied1", t0),
		validAssignment(&Course{ID: AdhocID}, "w", t0.Add(time.Minute)),
	} {
		if err := d.CreateAssignment(a, nil, beforeDue); err != nil {
			t.Fatal(err)
		}
	}
	for _, adhocPolicy := range []AdhocPolicy{IncludeAdhocAlways, IncludeAdhocIfNonempty} {
		if got, want := courseIDs(adhocPolicy), []string{"b", "z", AdhocID}; !slices.Equal(got, want) {
			t.Errorf("courses with policy %v = %v, want %v", adhocPolicy, got, want)
		}
	}

	keys := func(assignments []*Assignment, err error) []string {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		var keys []string
		for _, a := range assignments {
			keys = append(keys, a.Key())
		}
		return keys
	}
	if got, want := keys(d.Assignments("b")), []string{"b/tied1", "b/tied2", "b/late"}; !slices.Equal(got, want) {
		t.Errorf("assignments of b = %v, want %v", got, want)
	}
	if got := keys(d.Assignments("z")); len(got) > 0 {
		t.Errorf("assignments of z = %v", got)
	}
	if got, want := keys(d.AllAssignments()), []string{"b/tied1", "b/tied2", "adhoc/w", "b/late"}; !slices.Equal(got, want) {
		t.Errorf("all assignments = %v, want %v", got, want)
	}
}

// Saving a course again replaces it, and keeps its assignments.
func TestReplaceCourse(t *testing.T) {
	d := openTest(t)
	a := addTestAssignment(t, d)
	a.Course.Name = "Renamed"
	if err := d.SaveCourse(a.Course); err != nil {
		t.Fatal(err)
	}
	if got, err := d.Assignment("c/a"); err != nil || !reflect.DeepEqual(got, a) {
		t.Errorf("assignment = %+v, %v; want %+v", got, err, a)
	}
}

// Every mistake is reported, and nothing is stored.
func TestInvalidCoursesAndAssignments(t *testing.T) {
	d := openTest(t)
	for _, tc := range []struct {
		co   Course
		want []string
	}{
		{Course{ID: "Bad ID"}, []string{"must match", "name is required"}},
		{Course{ID: AdhocID, Name: "Mine"}, []string{"reserved"}},
	} {
		expectErrors(t, d.SaveCourse(&tc.co), tc.want)
	}

	co := &Course{ID: "c", Name: "Course"}
	if err := d.SaveCourse(co); err != nil {
		t.Fatal(err)
	}
	expectErrors(t, d.CreateAssignment(&Assignment{ID: "Bad ID", Course: co, Num: 1.5}, nil, beforeDue),
		[]string{"must match", "title is required", "due is required", "num must be", "at least one problem is required"})
	bad := validAssignment(co, "a", t0)
	bad.Problems = []Problem{
		{ID: "1", Points: 0.3, Statement: "[", Bonus: true},
		{ID: "1", Points: 1, ShortStatement: " ", Bonus: true},
		{ID: "a b", Points: 1, Statement: "x", Bonus: true},
	}
	expectErrors(t, d.CreateAssignment(bad, nil, beforeDue), []string{"must not be a bonus", "half points", "unbalanced",
		"duplicate id", "statement is required", "short is blank", "use only letters"})
	if all, err := d.AllAssignments(); err != nil || len(all) > 0 {
		t.Errorf("stored %v, %v", all, err)
	}

	if _, err := d.SaveSubmission("c/none", &SubmissionContent{}, t0); err == nil {
		t.Error("saved a submission to an unknown assignment")
	}
}

func expectErrors(t *testing.T, err error, want []string) {
	t.Helper()
	if err == nil {
		t.Errorf("no error; want %q", want)
		return
	}
	for _, msg := range want {
		if !strings.Contains(err.Error(), msg) {
			t.Errorf("the error doesn't mention %q:\n%v", msg, err)
		}
	}
}
