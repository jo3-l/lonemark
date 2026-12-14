package graderbench

import (
	"fmt"
	"math"
	"os/exec"
	"slices"
	"strings"
	"testing"

	"github.com/jo3-l/lonemark/internal/db"
)

// answer returns a result worth 4 points with the given mark in each trial. A mark
// below 0 stands for an unusable reply.
func answer(label string, accept *MarkRange, marks ...float64) Result {
	r := Result{Label: label, Points: 4, Accept: accept, Statement: "Prove it.", Answer: "Done."}
	for _, m := range marks {
		if m < 0 {
			r.Trials = append(r.Trials, Trial{Error: "refused", CostUSD: 1})
		} else {
			r.Trials = append(r.Trials, Trial{Mark: m, Summary: "Summary.", CostUSD: 1})
		}
	}
	return r
}

func testRun(name string, results ...Result) *Run {
	return &Run{Name: name + "-1", ModelName: name, Results: results}
}

func labels(results []Result) string {
	var all []string
	for _, r := range results {
		all = append(all, r.Label)
	}
	return strings.Join(all, " ")
}

func TestSummarize(t *testing.T) {
	good, flawed := &MarkRange{3.5, 4}, &MarkRange{1, 2}
	s := Summarize([]Result{
		answer("good", good, 4, 4, 4),
		answer("one-odd-trial", good, 4, 4, 1),
		answer("too-low", good, 3, 3, 4),
		answer("flawed", flawed, 2, 1),
		answer("too-high", flawed, 4),
		answer("too-low-but-flawed", flawed, 0),
		answer("no-range", nil, 2),
		answer("partly-refused", good, -1, 4),
		answer("refused", good, -1),
	})
	if got := labels(s.TooLow); got != "too-low" {
		t.Errorf("too low: %s", got)
	}
	if got := labels(s.TooHigh); got != "too-high" {
		t.Errorf("too high: %s", got)
	}
	if s.MarksOnAll.Answers != 8 || s.MarksOnGood.Answers != 4 || s.MarksOnFlawed.Answers != 3 || s.NoAccept != 1 {
		t.Errorf("counts are wrong: %+v", s)
	}
	if s.Repeated != 4 || s.Consistent != 1 || s.Replies != 17 || s.Unusable != 2 || s.CostUSD != 17 {
		t.Errorf("reliability is wrong: %+v", s)
	}
	if want := 100 * (1.5 + 4 + 0) / 12; math.Abs(s.MarksOnFlawed.Percent()-want) > 1e-9 {
		t.Errorf("flawed grade = %v, want %v", s.MarksOnFlawed.Percent(), want)
	}
}

func TestVerdict(t *testing.T) {
	good, flawed := &MarkRange{4, 4}, &MarkRange{0, 2}
	// Each case has 24 good and 6 flawed answers, which the baseline gives 4 and 2.
	tests := []struct {
		name            string
		goodMark        func(i int) float64
		flawedMark      func(i int) float64
		want            Verdict
		wantMissesFlaws bool
	}{
		{"same", func(int) float64 { return 4 }, func(int) float64 { return 2 }, AboutAsStrict, false},
		{"harsh", func(i int) float64 { return 4 - float64(i%2) }, func(int) float64 { return 2 }, Stricter, false},
		{"always full marks", func(int) float64 { return 4 }, func(int) float64 { return 4 }, MoreLenient, true},
		{"harsh but misses flaws", func(i int) float64 { return 4 - float64(i%2) }, func(int) float64 { return 4 }, CannotTell, true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var base, new []Result
			for i := range 24 {
				base = append(base, answer(fmt.Sprint("good", i), good, 4))
				new = append(new, answer(fmt.Sprint("good", i), good, tc.goodMark(i)))
			}
			for i := range 6 {
				base = append(base, answer(fmt.Sprint("flawed", i), flawed, 2))
				new = append(new, answer(fmt.Sprint("flawed", i), flawed, tc.flawedMark(i)))
			}
			c := Compare(testRun("base", base...), testRun("new", new...))
			if c.Verdict != tc.want || c.MissesFlaws() != tc.wantMissesFlaws {
				t.Errorf("verdict %v, misses flaws %v (%.1f to %.1f); want %v, %v", c.Verdict, c.MissesFlaws(), c.ChangeLow, c.ChangeHigh, tc.want, tc.wantMissesFlaws)
			}
			if c.Change < c.ChangeLow || c.Change > c.ChangeHigh {
				t.Errorf("the change %v isn't between %v and %v", c.Change, c.ChangeLow, c.ChangeHigh)
			}
			few := Compare(testRun("base", base[:5]...), testRun("new", new[:5]...))
			if few.Verdict != TooFewProblems {
				t.Errorf("the verdict on 5 answers is %v", few.Verdict)
			}
		})
	}
}

func TestProbableChange(t *testing.T) {
	// The answers are worth 4 points each, so the changes are -25%, 0%, 0% and -25%.
	// Their mean is -12.5%, and their standard deviation is 14.434%.
	var diffs []ResultDiff
	for _, mark := range []float64{3, 4, 4, 3} {
		diffs = append(diffs, ResultDiff{answer("a", nil, 4), answer("a", nil, mark)})
	}
	low, high := probableChange(diffs)
	margin := 1.96 * 14.434 / math.Sqrt(4)
	if math.Abs(low-(-12.5-margin)) > 0.01 || math.Abs(high-(-12.5+margin)) > 0.01 {
		t.Errorf("probableChange = %.2f to %.2f, want -12.5 ± %.2f", low, high, margin)
	}
}

func TestCompareSkips(t *testing.T) {
	oldRange, newRange := &MarkRange{4, 4}, &MarkRange{0, 2}
	edited := answer("edited", nil, 4)
	edited.Answer = "Done differently."
	c := Compare(
		testRun("base", answer("same", oldRange, 4), answer("edited", nil, 4), answer("refused", nil, 4), answer("only-in-base", nil, 4)),
		testRun("new", answer("same", newRange, 2), edited, answer("refused", nil, -1), answer("only-in-new", nil, 4)),
	)
	if len(c.Diffs) != 1 || c.Diffs[0].New.Label != "same" {
		t.Errorf("compared %+v, want only \"same\"", c.Diffs)
	}
	var skipped []string
	for _, s := range c.Skipped {
		skipped = append(skipped, s.Label)
	}
	if want := []string{"edited", "refused", "only-in-new"}; !slices.Equal(skipped, want) {
		t.Errorf("skipped %v, want %v", skipped, want)
	}
	// The baseline is checked against the new accepted marks.
	if labels(c.Base.TooHigh) != "same" || len(c.New.TooHigh) != 0 {
		t.Errorf("too high: %v in the baseline and %v in the new run", c.Base.TooHigh, c.New.TooHigh)
	}
	// A refusal isn't a mark, but it's still counted.
	if c.New.Unusable != 1 || c.New.MarksOnAll.Answers != 1 || c.Base.CostUSD != 2 {
		t.Errorf("stats = %+v and %+v", c.Base, c.New)
	}
}

func TestReportCompiles(t *testing.T) {
	typstBin, err := exec.LookPath("typst")
	if err != nil {
		t.Skip("typst isn't installed")
	}
	base, new := answer("c-a1 1", &MarkRange{4, 4}, 4), answer("c-a1 1", &MarkRange{4, 4}, 2, 3, -1)
	new.Trials[0].Summary = `Correct: $1 < 2$ and $A subseteq B$.`
	new.Trials[0].Comments = []db.Comment{
		{Comment: "Uses $undefinedmacro$.", Quote: "a \\\\ \"quote\" with `ticks`", Deduction: 1},
		{Comment: "An unclosed [ bracket and $ dollar.", Deduction: 1},
		{Comment: "] closes it", Deduction: 0},
		{Comment: "/* never closed", Deduction: 0},
	}
	baseRun, newRun := testRun("base", base), testRun("new", new, answer("c-a1 2", nil, -1))
	w, err := NewReportWriter(typstBin, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []*Comparison{nil, Compare(baseRun, newRun)} {
		path, err := w.Write(t.Context(), t.TempDir(), newRun, c)
		if err != nil {
			t.Fatal(err)
		}
		if out, err := exec.Command(typstBin, "compile", path, path+".pdf").CombinedOutput(); err != nil {
			t.Errorf("the report doesn't compile: %v\n%s", err, out)
		}
	}
}
