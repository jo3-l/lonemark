package graderbench

import (
	"math"
	"slices"
)

// Stats summarizes how one model graded a set of answers.
type Stats struct {
	// The marks that the model gave. These leave out answers without any usable reply.
	MarksOnAll    MarkTotals
	MarksOnGood   MarkTotals // on answers that you accept full marks for
	MarksOnFlawed MarkTotals // on answers that you don't accept full marks for
	NoAccept      int        // answers that have no accepted marks in the assignment file

	TooHigh []Result // flawed answers marked above the accepted marks
	TooLow  []Result // good answers marked below the accepted marks

	Repeated   int // answers with several usable trials
	Consistent int // answers with several usable trials that all gave the same mark

	Replies  int // from all trials, including unusable ones
	Unusable int
	CostUSD  float64
}

// MarkTotals adds up the marks for a group of answers, such as the flawed ones.
type MarkTotals struct {
	Answers           int // how many answers these totals are for
	Earned, Available float64
}

// Percent returns the average grade, which is NaN if there are no answers.
func (m MarkTotals) Percent() float64 { return 100 * m.Earned / m.Available }

func (m *MarkTotals) add(r Result) {
	m.Answers++
	m.Earned += r.meanMark()
	m.Available += r.Points
}

// marks returns the marks from the usable trials.
func (r Result) marks() []float64 {
	var marks []float64
	for _, t := range r.Trials {
		if t.Error == "" {
			marks = append(marks, t.Mark)
		}
	}
	return marks
}

func (r Result) meanMark() float64 {
	var total float64
	marks := r.marks()
	for _, m := range marks {
		total += m
	}
	return total / float64(len(marks))
}

func (r Result) medianMark() float64 {
	marks := slices.Sorted(slices.Values(r.marks()))
	middle := len(marks) / 2
	if len(marks)%2 == 0 {
		return (marks[middle-1] + marks[middle]) / 2
	}
	return marks[middle]
}

func (r Result) isFlawed() bool { return r.Accept != nil && r.Accept.Max < r.Points }
func (r Result) isGood() bool   { return r.Accept != nil && r.Accept.Max == r.Points }

// The median is used here so that one odd trial doesn't count.
func (r Result) tooHigh() bool { return r.isFlawed() && r.medianMark() > r.Accept.Max }
func (r Result) tooLow() bool  { return r.isGood() && r.medianMark() < r.Accept.Min }

// Summarize returns the statistics of some results.
func Summarize(results []Result) Stats {
	var s Stats
	for _, r := range results {
		s.addReplies(r)
		if len(r.marks()) > 0 {
			s.addMarks(r)
		}
	}
	return s
}

func (s *Stats) addReplies(r Result) {
	for _, t := range r.Trials {
		s.Replies++
		s.CostUSD += t.CostUSD
		if t.Error != "" {
			s.Unusable++
		}
	}
}

// addMarks needs r to have at least one usable trial.
func (s *Stats) addMarks(r Result) {
	s.MarksOnAll.add(r)
	switch {
	case r.isGood():
		s.MarksOnGood.add(r)
	case r.isFlawed():
		s.MarksOnFlawed.add(r)
	default:
		s.NoAccept++
	}
	if r.tooHigh() {
		s.TooHigh = append(s.TooHigh, r)
	}
	if r.tooLow() {
		s.TooLow = append(s.TooLow, r)
	}
	if marks := r.marks(); len(marks) > 1 {
		s.Repeated++
		if slices.Min(marks) == slices.Max(marks) {
			s.Consistent++
		}
	}
}

// ResultDiff has the results of both runs for the same answer.
type ResultDiff struct{ Base, New Result }

// markChange returns how many more marks the new model gave.
func (d ResultDiff) markChange() float64 { return d.New.meanMark() - d.Base.meanMark() }

// Comparison compares a run with a baseline, on the problems that both graded.
type Comparison struct {
	BaseRun, NewRun *Run
	Diffs           []ResultDiff
	Skipped         []SkippedProblem // in the new run, but not compared
	// Base and New are about Diffs, except that their replies and costs include
	// the problems without a usable reply.
	Base, New Stats

	// The change in the average grade, in percentage points, and the range that the
	// real change is probably in.
	Change, ChangeLow, ChangeHigh float64
	Verdict                       Verdict
}

// SkippedProblem is a problem that couldn't be compared.
type SkippedProblem struct{ Label, Reason string }

// Verdict is how the strictness of the new model compares with the baseline.
type Verdict int

const (
	TooFewProblems Verdict = iota
	CannotTell
	AboutAsStrict
	Stricter
	MoreLenient
)

const (
	// similarChange is the largest change in the average grade, in percentage
	// points, for two models to count as about as strict.
	similarChange = 4
	// minCompared is how many problems a verdict needs. With only a few, they may
	// all happen to agree.
	minCompared = 20
	// minMissedFlaws is how many flawed answers must be marked too high for a
	// warning.
	minMissedFlaws = 2
)

// MissesFlaws reports whether the new model marked several flawed answers too high.
// This is separate from the verdict, since strictness on other answers can hide it.
func (c *Comparison) MissesFlaws() bool { return len(c.New.TooHigh) >= minMissedFlaws }

// Compare compares newRun with baseRun. It checks both against the accepted marks in
// newRun, as they may have been edited since baseRun.
func Compare(baseRun, newRun *Run) *Comparison {
	c := &Comparison{BaseRun: baseRun, NewRun: newRun}
	baseByLabel := map[string]Result{}
	for _, r := range baseRun.Results {
		baseByLabel[r.Label] = r
	}
	for _, r := range newRun.Results {
		base, found := baseByLabel[r.Label]
		skip := func(reason string) { c.Skipped = append(c.Skipped, SkippedProblem{r.Label, reason}) }
		if !found {
			skip("not in the baseline")
			continue
		}
		if base.Points != r.Points || base.Statement != r.Statement || base.Answer != r.Answer || base.GradingNotes != r.GradingNotes {
			skip("changed since the baseline")
			continue
		}
		base.Accept = r.Accept
		c.Base.addReplies(base)
		c.New.addReplies(r)
		if len(base.marks()) == 0 || len(r.marks()) == 0 {
			skip("no usable reply from one of the models")
			continue
		}
		c.Base.addMarks(base)
		c.New.addMarks(r)
		c.Diffs = append(c.Diffs, ResultDiff{base, r})
	}
	if len(c.Diffs) == 0 {
		return c
	}
	c.Change = changeInGrade(c.Diffs)
	c.ChangeLow, c.ChangeHigh = probableChange(c.Diffs)
	c.Verdict = verdict(len(c.Diffs), c.ChangeLow, c.ChangeHigh)
	return c
}

func verdict(problems int, changeLow, changeHigh float64) Verdict {
	switch {
	case problems < minCompared:
		return TooFewProblems
	case changeLow > -similarChange && changeHigh < similarChange:
		return AboutAsStrict
	case changeHigh < 0:
		return Stricter
	case changeLow > 0:
		return MoreLenient
	}
	return CannotTell
}

// changeInGrade returns the change in the average grade, in percentage points.
func changeInGrade(diffs []ResultDiff) float64 {
	var change, available float64
	for _, d := range diffs {
		change += d.markChange()
		available += d.New.Points
	}
	return 100 * change / available
}

// probableChange returns a 95% confidence interval for the change in the average
// grade, in percentage points. The verdict is based on it, and the summary shows it as
// what the real change probably is. It is too narrow if the new model is stricter in
// some courses than in others, since the corpus only has a few courses.
func probableChange(diffs []ResultDiff) (low, high float64) {
	// Treat each answer's mark change X and points P as a random draw from all homework.
	// We want E[X]/E[P], and estimate it with sum(X)/sum(P). The estimate's error comes
	// from the deviations X - P*E[X]/E[P], which average 0 over all homework, so its
	// standard error is that of their mean, divided by the mean of P.
	change := changeInGrade(diffs)
	var sumOfSquares, available float64
	for _, d := range diffs {
		deviation := d.markChange() - change/100*d.New.Points
		sumOfSquares += deviation * deviation
		available += d.New.Points
	}
	n := float64(len(diffs))
	standardError := 100 * math.Sqrt(sumOfSquares*n/(n-1)) / available
	return change - 1.96*standardError, change + 1.96*standardError
}

// averageDifference returns how far apart the two models' marks for an answer are,
// on average.
func (c *Comparison) averageDifference() float64 {
	var total float64
	for _, d := range c.Diffs {
		total += math.Abs(d.markChange())
	}
	return total / float64(len(c.Diffs))
}
