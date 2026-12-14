package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/BurntSushi/toml"
)

const submission = `#import "typst-common/prelude.typ": *
#show: assignment.with(num: 1)

Let $f$ be smooth.

#problem[1(a)][
  Find $f'''$.

    - indented
]
#solution[
  Done.
]

#pagebreak()
// a comment
#let x = 1

Let $g$ be continuous.

#problem[1(b)][Find $g$.]
#solution[]
`

func TestDraftAssignment(t *testing.T) {
	typPath := filepath.Join(t.TempDir(), "c-a1.typ")
	if err := os.WriteFile(typPath, []byte(submission), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := draftAssignment(typPath); err != nil {
		t.Fatal(err)
	}

	var draft struct {
		Problem []struct {
			ID, Statement string
			Points        float64
		}
	}
	if _, err := toml.DecodeFile(strings.TrimSuffix(typPath, ".typ")+".toml", &draft); err != nil {
		t.Fatal(err)
	}
	want := []struct{ id, statement string }{
		{"1(a)", "Let $f$ be smooth.\n\nFind $f'''$.\n\n  - indented"},
		{"1(b)", "Let $g$ be continuous.\n\nFind $g$."},
	}
	if len(draft.Problem) != len(want) {
		t.Fatalf("drafted %+v, want %d problems", draft.Problem, len(want))
	}
	for i, p := range draft.Problem {
		if statement := strings.TrimSuffix(p.Statement, "\n"); p.ID != want[i].id || statement != want[i].statement {
			t.Errorf("drafted %q: %q, want %q: %q", p.ID, statement, want[i].id, want[i].statement)
		}
	}

	if err := draftAssignment(typPath); err == nil {
		t.Error("drafting again overwrote the file")
	}
}

func TestDraftProblemsErrors(t *testing.T) {
	tests := []struct{ name, source, wantErr string }{
		{"no problems", "Hello.", "no #problem"},
		{"no solution", "#problem[1][Prove it.]", "has no #solution"},
		{"text after the statement", "#problem[1][Prove it.] Hint. #solution[Done.]", "expected only a [statement]"},
		{"repeated ID", "#problem[1][A.] #solution[B.] #problem[1][C.] #solution[D.]", "appears 2 times"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := draftProblems(tc.source); err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Errorf("error = %v, want it to contain %q", err, tc.wantErr)
			}
		})
	}
}
