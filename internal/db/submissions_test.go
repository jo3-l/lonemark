package db

import (
	"reflect"
	"testing"
	"time"
)

func TestSubmissions(t *testing.T) {
	d := openTest(t)
	addTestAssignment(t, d)
	up := &SubmissionContent{Source: "src", Files: map[string][]byte{"img/fig.png": []byte("png"), "empty": {}},
		Answers: Answers{Preamble: "pre", ByProblem: map[string]string{"1": "", "2(a)": "#solution[ok]"}}}
	second, err := d.SaveSubmission("c/a", up, t0.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.SaveSubmission("c/a", &SubmissionContent{Source: "old"}, t0.In(time.FixedZone("", -5*3600))); err != nil {
		t.Fatal(err)
	}

	latest, err := d.LatestSubmission("c/a") // by time, not by ID
	if err != nil || latest == nil || *latest != second {
		t.Fatalf("latest submission %+v, %v; want %+v", latest, err, second)
	}
	got, err := d.SubmissionContent(second.ID)
	if err != nil || !reflect.DeepEqual(got, up) {
		t.Fatalf("upload %+v, %v", got, err)
	}
	latest, err = d.LatestSubmission("c/none")
	if err != nil || latest != nil {
		t.Fatalf("no submissions: %+v, %v", latest, err)
	}
}

func TestResubmit(t *testing.T) {
	d := openTest(t)
	addTestAssignment(t, d)
	returnAt := t0.Add(24 * time.Hour)
	content := &SubmissionContent{Source: "new", Answers: Answers{ByProblem: map[string]string{"1": "new"}}, Files: map[string][]byte{}}
	refuse := func(want string, now time.Time) {
		t.Helper()
		_, err := d.SaveResubmission("c/a", content, now)
		expectErrors(t, err, []string{want})
	}

	refuse("nothing was submitted", returnAt)
	original, err := d.SaveSubmission("c/a", &SubmissionContent{}, beforeDue)
	if err != nil {
		t.Fatal(err)
	}
	refuse("haven't been returned", returnAt) // not graded
	err = d.StartGrading(original.ID, &SubmissionGradingState{GradingStartedAt: t0, ScheduledReturnAt: returnAt,
		Problems: []*ProblemGradingState{{ProblemID: "1"}}})
	if err != nil {
		t.Fatal(err)
	}
	refuse("haven't been returned", returnAt) // partly graded
	if err := d.SaveProblemResult(original.ID, "1", &ProblemResult{EarnedPoints: 1}); err != nil {
		t.Fatal(err)
	}
	refuse("haven't been returned", returnAt.Add(-time.Second))
	refuse("is over", returnAt.Add(resubmissionPeriod))

	resubmittedAt := returnAt.Add(resubmissionPeriod - time.Second)
	resubmission, err := d.SaveResubmission("c/a", content, resubmittedAt)
	if err != nil {
		t.Fatal(err)
	}
	if !resubmission.IsResubmission || !resubmission.SubmittedAt.Equal(resubmittedAt) {
		t.Errorf("resubmission = %+v", resubmission)
	}
	if got, err := d.LatestSubmission("c/a"); err != nil || got == nil || *got != resubmission {
		t.Errorf("latest submission = %+v, %v; want %+v", got, err, resubmission)
	}
	if got, err := d.OriginalSubmission("c/a"); err != nil || got == nil || *got != original {
		t.Errorf("original submission = %+v, %v; want %+v", got, err, original)
	}
	if got, err := d.SubmissionContent(resubmission.ID); err != nil || !reflect.DeepEqual(got, content) {
		t.Errorf("content = %+v, %v; want %+v", got, err, content)
	}
	refuse("already resubmitted", resubmittedAt)
}

func TestResubmissionPoints(t *testing.T) {
	for _, tc := range []struct{ original, resubmitted, maxPoints, want float64 }{
		{9, 6, 10, 6}, // a worse answer counts
		{6, 4, 10, 4},
		{9, 10, 10, 9},   // up to the original
		{4, 10, 10, 7.5}, // up to 75%
		{7.5, 10, 10, 7.5},
		{4, 6, 10, 6},
		{0, 5, 5, 3.75}, // not rounded
	} {
		if got := ResubmissionPoints(tc.original, tc.resubmitted, tc.maxPoints); got != tc.want {
			t.Errorf("ResubmissionPoints(%v, %v, %v) = %v, want %v", tc.original, tc.resubmitted, tc.maxPoints, got, tc.want)
		}
	}
}
