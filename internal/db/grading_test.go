package db

import (
	"reflect"
	"testing"
	"time"
)

func TestGradingState(t *testing.T) {
	d := openTest(t)
	if st, err := d.GradingState("c/a"); st != nil || err != nil {
		t.Fatalf("missing state: %+v, %v", st, err)
	}
	sub, err := d.SaveSubmission("c/a", &Upload{}, t0)
	if err != nil {
		t.Fatal(err)
	}
	// The problems aren't in the order their IDs sort.
	p10, p2 := &ProblemGradingState{ProblemID: "10", MaxPoints: 5}, &ProblemGradingState{ProblemID: "2", MaxPoints: 2.5}
	want := &AssignmentGradingState{
		GradedSubmissionID: sub.ID, GradingStartedAt: t0, ScheduledReturnAt: t0.Add(time.Hour),
		Problems: []*ProblemGradingState{p10, p2},
	}
	check := func(what string, err error) {
		t.Helper()
		if err != nil {
			t.Fatalf("%s: %v", what, err)
		}
		if got, err := d.GradingState("c/a"); err != nil || !reflect.DeepEqual(got, want) {
			t.Fatalf("%s: got %+v, %v\nwant %+v", what, got, err, want)
		}
	}
	// A failed start leaves nothing behind.
	twice := &AssignmentGradingState{GradingStartedAt: t0, ScheduledReturnAt: t0, Problems: []*ProblemGradingState{p10, p10}}
	if err := d.StartGrading("c/a", twice); err == nil {
		t.Error("started with the same problem twice")
	}
	check("start", d.StartGrading("c/a", want))
	if err := d.StartGrading("c/a", want); err == nil {
		t.Error("started twice")
	}

	// Calls are counted up to the limit, and corrected afterwards.
	start := func(limit, want int) {
		t.Helper()
		if n, err := d.StartLLMCall("c/a", "10", limit); n != want || err != nil {
			t.Fatalf("StartLLMCall = %v, %v; want %d", n, err, want)
		}
	}
	start(2, 1)
	start(2, 2)
	start(2, 0)
	p10.LLMCallCount = 2
	check("ordinary call", d.FinishLLMCall("c/a", "10", 1))
	p10.LLMCallCount = 1
	check("free call", d.FinishLLMCall("c/a", "10", 0))

	p10.LastGradingError = "bad"
	check("error", d.SaveProblemError("c/a", "10", "bad", 0))
	if want.NeedsAttention() {
		t.Error("the state shouldn't need attention yet")
	}
	p10.GaveUpAtCallLimit = 3
	check("giving up", d.SaveProblemError("c/a", "10", "bad", 3))
	if want.Complete() || !want.NeedsAttention() {
		t.Error("the state should need attention")
	}
	start(4, 2) // resumes
	p10.LLMCallCount, p10.GaveUpAtCallLimit = 2, 0
	check("resuming", nil)

	// 0 points is a result, and no comments an empty list.
	p10.LastGradingError = ""
	p10.Result = &ProblemResult{EarnedPoints: 4, FeedbackSummary: "s",
		FeedbackComments: []Comment{{Quote: "q", Comment: "c", Deduction: 1, Serious: true}}}
	check("result", d.SaveProblemResult("c/a", "10", p10.Result))
	p2.Result = &ProblemResult{FeedbackSummary: "none", FeedbackComments: []Comment{}}
	check("no points", d.SaveProblemResult("c/a", "2", &ProblemResult{FeedbackSummary: "none"}))
	if !want.Complete() || want.NeedsAttention() {
		t.Error("the state should be complete")
	}

	for what, err := range map[string]error{
		"result": d.SaveProblemResult("c/a", "9", p2.Result),
		"error":  d.SaveProblemError("c/a", "9", "bad", 0),
		"count":  d.FinishLLMCall("c/a", "9", 2),
	} {
		if err == nil {
			t.Errorf("saved the %s of an unknown problem", what)
		}
	}

	if ok, err := d.DeleteGradingState("c/a"); !ok || err != nil {
		t.Fatalf("DeleteGradingState = %v, %v", ok, err)
	}
	if ok, err := d.DeleteGradingState("c/a"); ok || err != nil {
		t.Fatalf("deleting it again = %v, %v", ok, err)
	}
	if st, err := d.GradingState("c/a"); st != nil || err != nil {
		t.Errorf("after deleting: %+v, %v", st, err)
	}
	if got, err := d.RecordedAssignments(); err != nil || !reflect.DeepEqual(got, []string{"c/a"}) {
		t.Errorf("recorded = %v, %v; the submission should remain", got, err)
	}
}

func TestGradedPoints(t *testing.T) {
	a := &Assignment{Problems: []Problem{{ID: "1", Points: 5}, {ID: "2(a)", Points: 2.5, Bonus: true}}}
	st := &AssignmentGradingState{Problems: []*ProblemGradingState{
		{ProblemID: "1", MaxPoints: 10, Result: &ProblemResult{EarnedPoints: 9}},
		{ProblemID: "2(a)", MaxPoints: 4, Result: &ProblemResult{EarnedPoints: 3}}, // a bonus
	}}
	if score, points := st.Totals(a); score != 12 || points != 10 {
		t.Errorf("totals = %v/%v, want 12/10", score, points)
	}
	if got := st.WithGradedPoints(a); got.Problems[0].Points != 10 || a.Problems[0].Points != 5 {
		t.Errorf("graded points %v, and the original's are now %v", got.Problems[0].Points, a.Problems[0].Points)
	}
}
