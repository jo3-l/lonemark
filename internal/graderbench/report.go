package graderbench

import (
	"fmt"
	"io"
	"strings"
)

// describeMark returns "2.5 of 3", or why there is no mark.
func (t Trial) describeMark(points float64) string {
	if t.Error != "" {
		return "unusable reply (" + t.Error + ")"
	}
	return fmt.Sprintf("%g of %g", t.Mark, points)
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
				deduction := "note"
				if c.Deduction > 0 {
					deduction = fmt.Sprintf("-%g", c.Deduction)
				}
				fmt.Fprintf(w, "\n  %-5s %s\n", deduction, c.Comment)
				if c.Quote != "" {
					fmt.Fprintf(w, "        on: %s\n", strings.Join(strings.Fields(c.Quote), " "))
				}
			}
			fmt.Fprintln(w)
		}
	}
}

// WriteSummary writes the marks in a run, the average grade and the cost.
func WriteSummary(w io.Writer, run *Run) {
	labelWidth := 0
	for _, result := range run.Results {
		labelWidth = max(labelWidth, len(result.Label))
	}
	var earned, available, cost float64
	unusable, replies := 0, 0
	for _, result := range run.Results {
		var marks []string
		for _, trial := range result.Trials {
			replies++
			cost += trial.CostUSD
			if trial.Error != "" {
				unusable++
				marks = append(marks, "unusable")
				continue
			}
			earned += trial.Mark
			available += result.Points
			marks = append(marks, fmt.Sprintf("%g", trial.Mark))
		}
		fmt.Fprintf(w, "%-*s  %s of %g", labelWidth, result.Label, strings.Join(marks, ", "), result.Points)
		if result.Accept != nil {
			fmt.Fprintf(w, "  (you accept %s)", result.Accept)
		}
		fmt.Fprintln(w)
	}
	fmt.Fprintln(w)
	if available > 0 {
		fmt.Fprintf(w, "Average grade     %.1f%%\n", 100*earned/available)
	}
	fmt.Fprintf(w, "Unusable replies  %d of %d\n", unusable, replies)
	fmt.Fprintf(w, "Cost              $%.2f\n", cost)
}
