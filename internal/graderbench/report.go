package graderbench

import (
	"fmt"
	"io"
	"slices"
	"strings"
	"unicode/utf8"
)

// describeMark returns "2.5 of 3", or why there is no mark.
func (t Trial) describeMark(points float64) string {
	if t.Error != "" {
		return "unusable reply (" + t.Error + ")"
	}
	return fmt.Sprintf("%g of %g", t.Mark, points)
}

// describeMarks returns the mark from each trial, e.g. "2.5, 3, unusable of 3".
func (r Result) describeMarks() string {
	var marks []string
	for _, t := range r.Trials {
		if t.Error != "" {
			marks = append(marks, "unusable")
		} else {
			marks = append(marks, fmt.Sprintf("%g", t.Mark))
		}
	}
	return fmt.Sprintf("%s of %g", strings.Join(marks, ", "), r.Points)
}

func (r MarkRange) String() string {
	if r.Min == r.Max {
		return fmt.Sprintf("%g", r.Min)
	}
	return fmt.Sprintf("%g to %g", r.Min, r.Max)
}

// WriteFeedback writes the marks and feedback for people to read.
func WriteFeedback(w io.Writer, results []Result) {
	for _, result := range results {
		for i, trial := range result.Trials {
			fmt.Fprintf(w, "%s: %s", result.Label, trial.describeMark(result.Points))
			if len(result.Trials) > 1 {
				fmt.Fprintf(w, " (trial %d)", i+1)
			}
			if result.Accept != nil {
				fmt.Fprintf(w, ", you accept %s", result.Accept)
			}
			fmt.Fprintln(w)
			if trial.Summary != "" {
				fmt.Fprintf(w, "\n  %s\n", trial.Summary)
			}
			for _, c := range trial.Comments {
				fmt.Fprintf(w, "\n  %-5s %s\n", describeDeduction(c.Deduction), c.Comment)
				if c.Quote != "" {
					fmt.Fprintf(w, "        on: %s\n", strings.Join(strings.Fields(c.Quote), " "))
				}
			}
			fmt.Fprintln(w)
		}
	}
}

func describeDeduction(deduction float64) string {
	if deduction == 0 {
		return "note"
	}
	return fmt.Sprintf("-%g", deduction)
}

// summary is the main findings of a run, for the terminal and the report.
type summary struct {
	paragraphs []string
	tables     []table
}

// table has a header row. Cells are right-aligned, except in the first column.
type table [][]string

// summarizeRun returns the findings of run. c compares it with a baseline, and is nil
// if there is none.
func summarizeRun(run *Run, c *Comparison) summary {
	if c == nil {
		stats := Summarize(run.Results)
		return summary{
			paragraphs: append([]string{fmt.Sprintf("%s graded %d answers.", run.ModelName, len(run.Results))},
				acceptParagraphs(stats)...),
			tables: statsTables([]string{run.ModelName}, []Stats{stats}),
		}
	}

	baseName, newName := c.BaseRun.ModelName, c.NewRun.ModelName
	if baseName == newName {
		baseName, newName = c.BaseRun.Name, c.NewRun.Name
	}
	s := summary{paragraphs: []string{c.conclusion(baseName, newName)}}
	if differences := settingsDifferences(c.BaseRun.Settings, c.NewRun.Settings); len(differences) > 0 {
		s.paragraphs = append(s.paragraphs, "The runs also differ in: "+strings.Join(differences, ", ")+".")
	}
	for _, skipped := range c.Skipped {
		s.paragraphs = append(s.paragraphs, fmt.Sprintf("Not compared: %s (%s).", skipped.Label, skipped.Reason))
	}
	if len(c.Diffs) == 0 {
		return s
	}
	change := fmt.Sprintf("On the %d answers that both graded, the average grade changed by %+.1f%%.", len(c.Diffs), c.Change)
	// The range is misleadingly narrow if there are only a few answers.
	if c.Verdict != TooFewProblems {
		change += fmt.Sprintf(" Allowing for the small number of answers, the real change is probably between %+.1f%% and %+.1f%%.", c.ChangeLow, c.ChangeHigh)
	}
	s.paragraphs = append(s.paragraphs, change)
	s.paragraphs = append(s.paragraphs, acceptParagraphs(c.New)...)
	s.tables = statsTables([]string{baseName, newName}, []Stats{c.Base, c.New})
	return s
}

// conclusion is the first sentence of a comparison.
func (c *Comparison) conclusion(baseName, newName string) string {
	var strictness string
	switch c.Verdict {
	case TooFewProblems:
		strictness = fmt.Sprintf("With only %d answers to compare, it's too early to say whether %s is as strict as %s", len(c.Diffs), newName, baseName)
	case CannotTell:
		strictness = fmt.Sprintf("It's unclear whether %s is as strict as %s", newName, baseName)
	case AboutAsStrict:
		strictness = fmt.Sprintf("%s is about as strict as %s", newName, baseName)
	case Stricter:
		strictness = fmt.Sprintf("%s is stricter than %s", newName, baseName)
	case MoreLenient:
		strictness = fmt.Sprintf("%s is more lenient than %s", newName, baseName)
	}
	if !c.MissesFlaws() {
		return strictness + "."
	}
	if c.Verdict == MoreLenient {
		return strictness + ", and it misses flaws."
	}
	return strictness + ", but it misses flaws."
}

// settingsDifferences names the settings that differ, besides the model.
func settingsDifferences(a, b Settings) []string {
	var differences []string
	add := func(name string, differs bool) {
		if differs {
			differences = append(differences, name)
		}
	}
	add("prompt", a.Prompt != b.Prompt)
	add("effort", a.Effort != b.Effort)
	add("token limit", a.MaxTokensPerCall != b.MaxTokensPerCall)
	add("provider", a.Provider != b.Provider || a.BaseURL != b.BaseURL)
	return differences
}

// acceptParagraphs says if answers can't be checked, as they have no accepted marks.
func acceptParagraphs(s Stats) []string {
	if s.NoAccept == 0 {
		return nil
	}
	return []string{fmt.Sprintf("%d of %d answers have no accepted marks, so they only count towards the average grade. To check them too, set accept = [min, max] in the assignment files.", s.NoAccept, s.MarksOnAll.Answers)}
}

// statsTables returns tables with a column for each of stats. They leave out rows
// that don't apply.
func statsTables(names []string, stats []Stats) []table {
	row := func(label string, cell func(Stats) string) []string {
		cells := []string{label}
		for _, s := range stats {
			cells = append(cells, cell(s))
		}
		return cells
	}
	header := func(title string) []string { return append([]string{title}, names...) }
	percent := func(m MarkTotals) string {
		if m.Answers == 0 {
			return "-"
		}
		return fmt.Sprintf("%.1f%%", m.Percent())
	}
	// Both runs have the same answers and accepted marks, so either will do.
	good, flawed := stats[0].MarksOnGood.Answers, stats[0].MarksOnFlawed.Answers

	grades := table{
		header("Average grade"),
		row("All answers", func(s Stats) string { return percent(s.MarksOnAll) }),
	}
	checks := table{header("Outside your accepted marks")}
	if good > 0 {
		grades = append(grades, row("Good answers", func(s Stats) string { return percent(s.MarksOnGood) }))
		checks = append(checks, row("Good answers, too low", func(s Stats) string { return fmt.Sprintf("%d of %d", len(s.TooLow), good) }))
	}
	if flawed > 0 {
		grades = append(grades, row("Flawed answers", func(s Stats) string { return percent(s.MarksOnFlawed) }))
		checks = append(checks, row("Flawed answers, too high", func(s Stats) string { return fmt.Sprintf("%d of %d", len(s.TooHigh), flawed) }))
	}
	tables := []table{grades}
	if len(checks) > 1 {
		tables = append(tables, checks)
	}

	// The last column is the run that the summary is about.
	last := len(stats) - 1
	if wrong := wrongMarksTable(names[last], stats[last]); len(wrong) > 1 {
		tables = append(tables, wrong)
	}

	reliability := table{header("Reliability")}
	if slices.ContainsFunc(stats, func(s Stats) bool { return s.Repeated > 0 }) {
		reliability = append(reliability, row("Same mark in every trial", func(s Stats) string {
			if s.Repeated == 0 {
				return "-"
			}
			return fmt.Sprintf("%d of %d", s.Consistent, s.Repeated)
		}))
	}
	return append(tables, append(reliability,
		row("Unusable replies", func(s Stats) string { return fmt.Sprintf("%d of %d", s.Unusable, s.Replies) }),
		row("Cost", func(s Stats) string { return fmt.Sprintf("$%.2f", s.CostUSD) }),
	))
}

// wrongMarksTable lists the answers that a model marked too high or too low.
func wrongMarksTable(name string, s Stats) table {
	wrong := table{{"Marked wrongly by " + name, "", "mark", "you accept"}}
	add := func(problem string, results []Result) {
		for _, r := range results {
			wrong = append(wrong, []string{r.Label, problem, r.describeMarks(), r.Accept.String()})
		}
	}
	add("too high", s.TooHigh)
	add("too low", s.TooLow)
	return wrong
}

// WriteSummary writes the main findings of run for the terminal. c compares it with a
// baseline, and is nil if there is none.
func WriteSummary(w io.Writer, run *Run, c *Comparison) {
	s := summarizeRun(run, c)
	for _, p := range s.paragraphs {
		fmt.Fprintf(w, "%s\n\n", wrap(p, 80))
	}
	for _, t := range s.tables {
		t.write(w)
		fmt.Fprintln(w)
	}
}

func (t table) write(w io.Writer) {
	widths := make([]int, len(t[0]))
	for _, row := range t {
		for i, cell := range row {
			widths[i] = max(widths[i], utf8.RuneCountInString(cell))
		}
	}
	for i, row := range t {
		label := row[0]
		if i > 0 {
			label = "  " + label
		}
		var line strings.Builder
		fmt.Fprintf(&line, "%-*s", max(widths[0]+2, 30), label)
		for j, cell := range row[1:] {
			fmt.Fprintf(&line, "  %*s", max(widths[j+1], 8), cell)
		}
		fmt.Fprintln(w, strings.TrimRight(line.String(), " "))
	}
}

// wrap breaks text into lines of at most width characters, if its words fit.
func wrap(text string, width int) string {
	var b strings.Builder
	lineLength := 0
	for _, word := range strings.Fields(text) {
		length := utf8.RuneCountInString(word)
		if lineLength > 0 && lineLength+1+length > width {
			b.WriteString("\n")
			lineLength = 0
		} else if lineLength > 0 {
			b.WriteString(" ")
			lineLength++
		}
		b.WriteString(word)
		lineLength += length
	}
	return b.String()
}
