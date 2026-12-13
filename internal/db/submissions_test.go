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
