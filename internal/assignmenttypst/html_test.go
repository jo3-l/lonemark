package assignmenttypst

import (
	"testing"

	"github.com/jo3-l/lonemark/internal/db"
)

func TestUseHTMLHeader(t *testing.T) {
	want := importLine + "\n" + HTMLHeader + "\nbody"
	for _, header := range []string{
		headerLine(&db.Assignment{Course: &db.Course{}, Code: "C (1)", Num: int64(1)}) + "\n",
		headerLine(&db.Assignment{Course: &db.Course{}}) + "\n",
		"", // removed
	} {
		if got := UseHTMLHeader(importLine + "\n" + header + "body"); got != want {
			t.Errorf("header %q: got %q", header, got)
		}
	}
}
