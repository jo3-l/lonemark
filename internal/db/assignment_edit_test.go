package db

import (
	"reflect"
	"slices"
	"testing"
	"time"
)

// beforeDue is a time at which test assignments aren't due yet.
var beforeDue = t0.Add(-time.Hour)

func TestCreateAssignment(t *testing.T) {
	d := openTest(t)
	a := addTestAssignment(t, d)
	expectErrors(t, d.CreateAssignment(a, nil, beforeDue), []string{"c/a", "already exists"})
	expectErrors(t, d.CreateAssignment(validAssignment(a.Course, "late", beforeDue), nil, t0), []string{"in the past"})
	expectErrors(t, d.CreateAssignment(validAssignment(&Course{ID: "none"}, "a", t0), nil, beforeDue), []string{`no course "none"`})
	if all, err := d.AllAssignments(); err != nil || len(all) != 1 {
		t.Errorf("stored %v, %v; want only c/a", all, err)
	}
}

// Problems and figures can be changed, added, removed and reordered.
func TestUpdateAssignment(t *testing.T) {
	d := openTest(t)
	co := &Course{ID: "c", Name: "Course"}
	if err := d.SaveCourse(co); err != nil {
		t.Fatal(err)
	}
	want := validAssignment(co, "a", t0)
	want.Num, want.GradingNotes = int64(3), "Be strict."
	want.Problems = append(want.Problems,
		Problem{ID: "2", Points: 5, Statement: "Prove it too."},
		Problem{ID: "removed", Points: 5, Statement: "Never mind."})
	files := map[string][]byte{"kept.svg": []byte("kept"), "changed.svg": []byte("before"), "old.svg": []byte("old")}
	if err := d.CreateAssignment(want, files, beforeDue); err != nil {
		t.Fatal(err)
	}

	want.Due = t0.Add(time.Hour)
	want.Problems[1].Points = 10
	want.Problems = append(want.Problems[:2], Problem{ID: "added", Points: 5, Statement: "One more."})
	slices.Reverse(want.Problems)
	wantFiles := map[string][]byte{"kept.svg": []byte("kept"), "changed.svg": []byte("after"), "new.svg": []byte("new")}
	if err := d.UpdateAssignment(want, wantFiles, beforeDue); err != nil {
		t.Fatal(err)
	}
	if got, err := d.Assignment("c/a"); err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("assignment = %+v, %v; want %+v", got, err, want)
	}
	if got, err := d.AssignmentFiles("c/a"); err != nil || !reflect.DeepEqual(got, wantFiles) {
		t.Errorf("files = %v, %v; want %v", got, err, wantFiles)
	}
}

// A rejected edit changes nothing.
func TestRejectedEdits(t *testing.T) {
	d := openTest(t)
	a := addTestAssignment(t, d)
	for _, tc := range []struct {
		want string
		edit func(a *Assignment, files map[string][]byte)
	}{
		{"doesn't exist", func(a *Assignment, _ map[string][]byte) { a.ID = "none" }},
		{"title is required", func(a *Assignment, _ map[string][]byte) { a.Title = "" }},
		{"in the past", func(a *Assignment, _ map[string][]byte) { a.Due = beforeDue.Add(-time.Minute) }},
		{"path must be relative", func(_ *Assignment, files map[string][]byte) { files["../x.svg"] = nil }},
	} {
		edited, files := *a, map[string][]byte{}
		tc.edit(&edited, files)
		expectErrors(t, d.UpdateAssignment(&edited, files, beforeDue), []string{tc.want})
		if got, err := d.Assignment("c/a"); err != nil || !reflect.DeepEqual(got, a) {
			t.Errorf("after %q: assignment = %+v, %v; want %+v", tc.want, got, err, a)
		}
	}
}

// Submissions and grading are kept when the problems they belong to are edited.
func TestUpdateKeepsSubmittedWork(t *testing.T) {
	d := openTest(t)
	a := addTestAssignment(t, d)
	sub, err := d.SaveSubmission("c/a", &SubmissionContent{}, beforeDue)
	if err != nil {
		t.Fatal(err)
	}
	startTestGrading(t, d)
	state, err := d.GradingState("c/a")
	if err != nil {
		t.Fatal(err)
	}
	a.Problems[0].Points, a.Problems[0].Statement = 1, "New."
	if err := d.UpdateAssignment(a, nil, t0); err != nil {
		t.Fatal(err)
	}
	if latest, err := d.LatestSubmission("c/a"); err != nil || latest == nil || *latest != sub {
		t.Errorf("latest submission = %+v, %v; want %+v", latest, err, sub)
	}
	if got, err := d.GradingState("c/a"); err != nil || !reflect.DeepEqual(got, state) {
		t.Errorf("grading state = %+v, %v; want %+v", got, err, state)
	}
}

// Removing a problem after the deadline would orphan its answers and grading.
func TestProblemsLockedAfterDeadline(t *testing.T) {
	d := openTest(t)
	a := addTestAssignment(t, d)
	a.Problems = []Problem{{ID: "9", Points: 1, Statement: "New."}}
	expectErrors(t, d.UpdateAssignment(a, nil, a.Due), []string{"problem 1 can't be removed"})
	if err := d.UpdateAssignment(a, nil, a.Due.Add(-time.Second)); err != nil {
		t.Errorf("before the deadline: %v", err)
	}
}

func TestDueLockedOnceGrading(t *testing.T) {
	d := openTest(t)
	a := addTestAssignment(t, d)
	startTestGrading(t, d)
	a.Due = t0.Add(time.Hour)
	expectErrors(t, d.UpdateAssignment(a, nil, t0), []string{"grading has started"})
}

func TestDelete(t *testing.T) {
	d := openTest(t)
	a := addTestAssignment(t, d)
	expectErrors(t, d.DeleteCourse("c"), []string{"has assignments"})
	expectErrors(t, d.DeleteCourse(AdhocID), []string{"built in"})
	expectErrors(t, d.DeleteCourse("none"), []string{"doesn't exist"})
	expectErrors(t, d.DeleteAssignment("c/none"), []string{"doesn't exist"})

	// An assignment graded as missed can be deleted.
	startTestGrading(t, d)
	if err := d.DeleteAssignment("c/a"); err != nil {
		t.Fatal(err)
	}
	if got, err := d.Assignment("c/a"); got != nil || err != nil {
		t.Errorf("deleted assignment = %+v, %v", got, err)
	}

	if err := d.CreateAssignment(a, nil, beforeDue); err != nil {
		t.Fatal(err)
	}
	if _, err := d.SaveSubmission("c/a", &SubmissionContent{}, beforeDue); err != nil {
		t.Fatal(err)
	}
	expectErrors(t, d.DeleteAssignment("c/a"), []string{"has submissions"})

	if err := d.SaveCourse(&Course{ID: "empty", Name: "Empty"}); err != nil {
		t.Fatal(err)
	}
	if err := d.DeleteCourse("empty"); err != nil {
		t.Fatal(err)
	}
	if co, err := d.Course("empty"); co != nil || err != nil {
		t.Errorf("deleted course = %+v, %v", co, err)
	}
}

// startTestGrading starts grading c/a, which has the problem 1, as if nothing
// was submitted.
func startTestGrading(t *testing.T, d *DB) {
	t.Helper()
	err := d.StartGrading("c/a", &AssignmentGradingState{GradingStartedAt: t0, ScheduledReturnAt: t0,
		Problems: []*ProblemGradingState{{ProblemID: "1"}}})
	if err != nil {
		t.Fatal(err)
	}
}
