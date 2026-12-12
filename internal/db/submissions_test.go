package db

import (
	"reflect"
	"testing"
	"time"
)

func TestSubmissions(t *testing.T) {
	d := openTest(t)
	up := &SubmissionContent{Source: "src", Files: map[string][]byte{"img/fig.png": []byte("png"), "empty": {}},
		Answers: Answers{Preamble: "pre", ByProblem: map[string]string{"1": "", "2(a)": "#solution[ok]"}}}
	second, err := d.SaveSubmission("c/a", up, t0.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.SaveSubmission("c/a", &SubmissionContent{Source: "old"}, t0.In(time.FixedZone("", -5*3600))); err != nil {
		t.Fatal(err)
	}

	subs, err := d.Submissions("c/a")
	if err != nil || len(subs) != 2 || subs[1] != second || !subs[0].SubmittedAt.Equal(t0) {
		t.Fatalf("submissions %+v, %v", subs, err)
	}
	got, err := d.SubmissionContent(second.ID)
	if err != nil || !reflect.DeepEqual(got, up) {
		t.Fatalf("upload %+v, %v", got, err)
	}
	if subs, err := d.Submissions("c/none"); err != nil || subs != nil {
		t.Fatalf("no submissions: %+v, %v", subs, err)
	}
}
