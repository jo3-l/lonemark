package db

import (
	"errors"
	"reflect"
	"slices"
	"testing"
	"time"
)

func TestGradingState(t *testing.T) {
	d := openTest(t)
	addTestAssignment(t, d)
	sub, err := d.SaveSubmission("c/a", &SubmissionContent{}, t0)
	if err != nil {
		t.Fatal(err)
	}
	other, err := d.SaveSubmission("c/a", &SubmissionContent{}, t0.Add(-time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if st, err := d.GradingState(sub.ID); st != nil || err != nil {
		t.Fatalf("missing state: %+v, %v", st, err)
	}
	// The problems aren't in the order their IDs sort.
	p10, p2 := &ProblemGradingState{ProblemID: "10"}, &ProblemGradingState{ProblemID: "2"}
	want := &SubmissionGradingState{
		GradingStartedAt: t0, ScheduledReturnAt: t0.Add(time.Hour),
		Problems: []*ProblemGradingState{p10, p2},
	}
	check := func(what string, err error) {
		t.Helper()
		if err != nil {
			t.Fatalf("%s: %v", what, err)
		}
		if got, err := d.GradingState(sub.ID); err != nil || !reflect.DeepEqual(got, want) {
			t.Fatalf("%s: got %+v, %v\nwant %+v", what, got, err, want)
		}
	}
	// A failed start leaves nothing behind.
	twice := &SubmissionGradingState{GradingStartedAt: t0, ScheduledReturnAt: t0, Problems: []*ProblemGradingState{p10, p10}}
	if err := d.StartGrading(sub.ID, twice); err == nil {
		t.Error("started with the same problem twice")
	}
	check("start", d.StartGrading(sub.ID, want))
	if err := d.StartGrading(sub.ID, want); err == nil {
		t.Error("started twice")
	}

	// Calls are counted up to the limit, and corrected afterwards.
	check("uncounting a call that wasn't counted", d.UncountLLMCall(sub.ID, "10"))
	start := func(limit, want int, wantErr error) {
		t.Helper()
		if n, err := d.StartLLMCall(sub.ID, "10", limit); n != want || !errors.Is(err, wantErr) {
			t.Fatalf("StartLLMCall = %v, %v; want %d, %v", n, err, want, wantErr)
		}
	}
	start(2, 1, nil)
	start(2, 2, nil)
	start(2, 0, ErrLLMCallLimit)
	p10.LLMCallCount = 1
	check("free call", d.UncountLLMCall(sub.ID, "10"))
	count, err := d.LLMCallCount(sub.ID, "10")
	if count != 1 || err != nil {
		t.Errorf("LLMCallCount = %v, %v; want 1", count, err)
	}
	_, err = d.LLMCallCount(sub.ID, "none")
	if err == nil {
		t.Error("LLMCallCount of a missing problem should fail")
	}

	p10.LastGradingError = "bad"
	check("error", d.SaveProblemError(sub.ID, "10", "bad", false))
	if want.NeedsAttention() {
		t.Error("the state shouldn't need attention yet")
	}
	p10.GaveUp = true
	check("giving up", d.SaveProblemError(sub.ID, "10", "bad", true))
	if want.Complete() || !want.NeedsAttention() {
		t.Error("the state should need attention")
	}
	reset := func(submissionID int64, want int) {
		t.Helper()
		if n, err := d.ForceResumeGrading(submissionID); n != want || err != nil {
			t.Fatalf("ForceResumeGrading(%d) = %v, %v; want %d", submissionID, n, err, want)
		}
	}
	reset(other.ID, 0)
	check("resetting another submission", nil)
	reset(sub.ID, 1)
	p10.LLMCallCount, p10.GaveUp = 0, false
	check("resetting", nil)
	reset(sub.ID, 0)

	// 0 points is a result, and no comments an empty list.
	p10.LastGradingError = ""
	p10.Result = &ProblemResult{EarnedPoints: 4, FeedbackSummary: "s",
		FeedbackComments: []Comment{{Quote: "q", Comment: "c", Deduction: 1, Serious: true}}}
	check("result", d.SaveProblemResult(sub.ID, "10", p10.Result))
	p2.Result = &ProblemResult{FeedbackSummary: "none", FeedbackComments: []Comment{}}
	check("no points", d.SaveProblemResult(sub.ID, "2", &ProblemResult{FeedbackSummary: "none"}))
	if !want.Complete() || want.NeedsAttention() {
		t.Error("the state should be complete")
	}

	want.ScheduledReturnAt = t0.Add(time.Minute)
	check("returning early", d.ReturnResultsEarly(sub.ID, t0.Add(time.Minute)))
	check("returning again", d.ReturnResultsEarly(sub.ID, t0.Add(2*time.Minute)))

	for what, err := range map[string]error{
		"result": d.SaveProblemResult(sub.ID, "9", p2.Result),
		"error":  d.SaveProblemError(sub.ID, "9", "bad", false),
		"count":  d.UncountLLMCall(sub.ID, "9"),
	} {
		if err == nil {
			t.Errorf("saved the %s of an unknown problem", what)
		}
	}

	if ok, err := d.DeleteGradingState(sub.ID); !ok || err != nil {
		t.Fatalf("DeleteGradingState = %v, %v", ok, err)
	}
	if ok, err := d.DeleteGradingState(sub.ID); ok || err != nil {
		t.Fatalf("deleting it again = %v, %v", ok, err)
	}
	if st, err := d.GradingState(sub.ID); st != nil || err != nil {
		t.Errorf("after deleting: %+v, %v", st, err)
	}
	if latest, err := d.LatestSubmission("c/a"); err != nil || latest == nil {
		t.Errorf("latest submission = %v, %v; it should remain", latest, err)
	}
}

func TestResultsNotifications(t *testing.T) {
	d := openTest(t)
	addTestAssignment(t, d)
	sub, err := d.SaveSubmission("c/a", &SubmissionContent{}, t0)
	if err != nil {
		t.Fatal(err)
	}
	if err := d.MarkNotified(sub.ID, "ntfy"); err == nil {
		t.Error("marked a notification before grading started")
	}
	st := &SubmissionGradingState{GradingStartedAt: t0, ScheduledReturnAt: t0}
	if err := d.StartGrading(sub.ID, st); err != nil {
		t.Fatal(err)
	}
	notified := func(want ...string) {
		t.Helper()
		got, err := d.NotifiedChannels(sub.ID)
		slices.Sort(got)
		if err != nil || !slices.Equal(got, want) {
			t.Fatalf("NotifiedChannels = %v, %v; want %v", got, err, want)
		}
	}
	notified()
	for _, channel := range []string{"ntfy", "desktop", "ntfy"} {
		if err := d.MarkNotified(sub.ID, channel); err != nil {
			t.Fatal(err)
		}
	}
	notified("desktop", "ntfy")

	// Regrading forgets the notifications.
	if _, err := d.DeleteGradingState(sub.ID); err != nil {
		t.Fatal(err)
	}
	if err := d.StartGrading(sub.ID, st); err != nil {
		t.Fatal(err)
	}
	notified()
}
