package answerfile

import (
	"strings"
	"testing"
	"time"

	"github.com/jo3-l/lonemark/internal/db"
)

func testAssignment() *db.Assignment {
	return &db.Assignment{
		Title: "Assignment 3",
		Due:   time.Date(2026, 12, 20, 23, 59, 0, 0, time.UTC),
		Num:   int64(3),
		Problems: []db.Problem{
			{ID: "1", Points: 10, Statement: "Show that $x = y$.\n\nHint: induction.\n"},
			{ID: "2(a)", Points: 5, Statement: "Prove it.\n"},
			{ID: "2(b)", Points: 5, Statement: "  - indented list\n  - item\n"},
		},
		Code:   "CS 341",
		Course: &db.Course{ID: "cs341", Code: "CS 341"},
	}
}

func TestTemplateRoundTrip(t *testing.T) {
	a := testAssignment()
	tpl := Template(a)
	if !strings.HasPrefix(tpl, ImportLine+"\n#show: assignment.with(course: \"CS 341\", num: 3)\n") {
		t.Fatalf("unexpected header:\n%s", tpl)
	}
	s, err := ExtractAnswers(a, tpl)
	if err != nil {
		t.Fatal(err)
	}
	for id, ans := range s.ByProblem {
		if ans != "" {
			t.Errorf("template answer %s should be empty, got %q", id, ans)
		}
	}
	if s.Preamble != ImportLine+"\n"+HeaderLine(a) {
		t.Errorf("preamble = %q", s.Preamble)
	}
}

func TestBonusProblem(t *testing.T) {
	a := testAssignment()
	a.Problems[2].Bonus = true
	tpl := Template(a)
	if !strings.Contains(tpl, "#problem[2(b) (bonus)][\n") {
		t.Fatalf("bonus not labelled:\n%s", tpl)
	}
	s, err := ExtractAnswers(a, strings.TrimSuffix(tpl, EmptySolution+"\n")+"#solution[ok]")
	if err != nil || s.ByProblem["2(b)"] != "#solution[ok]" {
		t.Errorf("got %+v, %v", s, err)
	}
}

func TestExtractAnswers(t *testing.T) {
	a := testAssignment()
	tpl := Template(a)
	fill := func(id, ans string) func(string) string {
		return func(s string) string {
			b := ProblemBlock(a.Problems[indexOf(a, id)]) + "\n\n" + EmptySolution
			return strings.Replace(s, b, ProblemBlock(a.Problems[indexOf(a, id)])+"\n\n"+ans, 1)
		}
	}
	tests := []struct {
		name     string
		edit     func(string) string
		answers  map[string]string
		preamble string
		err      string
	}{
		{
			name: "answers",
			edit: func(s string) string {
				return fill("2(a)", "#solution[\n  By induction.\n]")(fill("1", "#solution[ Trivial. ]")(s))
			},
			answers: map[string]string{"1": "#solution[ Trivial. ]", "2(a)": "#solution[\n  By induction.\n]", "2(b)": ""},
		},
		{
			name: "crlf and trailing spaces",
			edit: func(s string) string {
				s = fill("2(b)", "#solution[ok]   ")(s)
				return strings.ReplaceAll(strings.ReplaceAll(s, "\n", "  \r\n"), "Prove it.", "Prove it.\t")
			},
			answers: map[string]string{"1": "", "2(a)": "", "2(b)": "#solution[ok]"},
		},
		{
			name: "preamble additions",
			edit: func(s string) string {
				return strings.Replace(s, "\n\n#problem[1]", "\n#let lem = 1\n\n#problem[1]", 1)
			},
			answers:  map[string]string{"1": "", "2(a)": "", "2(b)": ""},
			preamble: ImportLine + "\n#show: assignment.with(course: \"CS 341\", num: 3)\n#let lem = 1",
		},
		{
			name:    "whitespace-only solution is empty",
			edit:    fill("1", "#solution[\n   \n\n ]\n\n"),
			answers: map[string]string{"1": "", "2(a)": "", "2(b)": ""},
		},
		{
			name: "statement edited",
			edit: func(s string) string { return strings.Replace(s, "Prove it.", "Prove it!", 1) },
			err:  "problem 2(a) was changed or removed",
		},
		{
			name: "duplicate",
			edit: func(s string) string { return s + "\n" + ProblemBlock(a.Problems[0]) + "\n" },
			err:  "appears 2 times",
		},
		{
			name: "reordered",
			edit: func(s string) string {
				s = fill("2(a)", "#solution[A]")(fill("2(b)", "#solution[B]")(s))
				b1, b2 := ProblemBlock(a.Problems[1]), ProblemBlock(a.Problems[2])
				i, j := strings.Index(s, b1), strings.Index(s, b2)
				return s[:i] + s[j:] + "\n" + s[i:j]
			},
			answers: map[string]string{"1": "", "2(a)": "#solution[A]", "2(b)": "#solution[B]"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			s, err := ExtractAnswers(a, tc.edit(tpl))
			if tc.err != "" {
				if err == nil || !strings.Contains(err.Error(), tc.err) {
					t.Fatalf("err = %v, want %q", err, tc.err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			for id, want := range tc.answers {
				if got := s.ByProblem[id]; got != want {
					t.Errorf("answer %s = %q, want %q", id, got, want)
				}
			}
			if tc.preamble != "" && s.Preamble != tc.preamble {
				t.Errorf("preamble = %q, want %q", s.Preamble, tc.preamble)
			}
		})
	}
}

func indexOf(a *db.Assignment, id string) int {
	for i, p := range a.Problems {
		if p.ID == id {
			return i
		}
	}
	panic(id)
}
