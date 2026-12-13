package web

import (
	"testing"

	"github.com/jo3-l/lonemark/internal/answerfile"
	"github.com/jo3-l/lonemark/internal/db"
)

func TestUseHTMLHeader(t *testing.T) {
	want := answerfile.ImportLine + "\n" + htmlHeader + "\nbody"
	for _, header := range []string{
		answerfile.HeaderLine(&db.Assignment{Course: &db.Course{}, Code: "C (1)", Num: int64(1)}) + "\n",
		answerfile.HeaderLine(&db.Assignment{Course: &db.Course{}}) + "\n",
		"", // removed
	} {
		if got := useHTMLHeader(answerfile.ImportLine + "\n" + header + "body"); got != want {
			t.Errorf("header %q: got %q", header, got)
		}
	}
}
