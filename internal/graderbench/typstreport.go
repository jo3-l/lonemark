package graderbench

import (
	"context"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/jo3-l/lonemark/internal/assignmenttypst"
	"github.com/jo3-l/lonemark/internal/typst"
)

const (
	// Statements and feedback can use the prelude's names, as submissions do.
	snippetHeader = `#import "typst-common/prelude.typ": *`

	reportHeader = snippetHeader + `

#set page(paper: "us-letter", margin: 2cm, numbering: "1")
#set text(size: 10pt)
#set table(stroke: none, inset: (x: 6pt, y: 3pt))
#show raw: set text(size: 8pt)
#show heading.where(level: 2): set block(above: 2em)
`
)

// ReportWriter writes the detailed report of a run as a Typst document.
type ReportWriter struct {
	renderer *typst.Renderer
}

// NewReportWriter returns a report writer that runs typstBin to check which
// statements and feedback compile. It needs an empty folder for temporary files.
func NewReportWriter(typstBin, tempDir string) (*ReportWriter, error) {
	renderer, err := assignmenttypst.NewRenderer(typstBin, tempDir, "")
	if err != nil {
		return nil, err
	}
	return &ReportWriter{renderer}, nil
}

// Write writes the report of run to <dir>/<run name>.typ, and returns its path. c
// compares the run with a baseline, and is nil if there is none.
func (w *ReportWriter) Write(ctx context.Context, dir string, run *Run, c *Comparison) (string, error) {
	if err := assignmenttypst.CopyTypstCommon(dir); err != nil {
		return "", err
	}
	path := filepath.Join(dir, run.Name+".typ")
	return path, os.WriteFile(path, []byte(w.report(ctx, run, c)), 0o600)
}

func (w *ReportWriter) report(ctx context.Context, run *Run, c *Comparison) string {
	var b strings.Builder
	b.WriteString(reportHeader)
	fmt.Fprintf(&b, "\n= #%s\n\n", typstString(run.Name))

	s := summarizeRun(run, c)
	for _, p := range s.paragraphs {
		fmt.Fprintf(&b, "#%s\n\n", typstString(p))
	}
	if c != nil && len(c.Diffs) > 0 {
		fmt.Fprintf(&b, "#%s\n\n", typstString(fmt.Sprintf("The two marks for an answer differ by %.2f on average.", c.averageDifference())))
	}
	for _, t := range s.tables {
		b.WriteString(t.typst())
	}

	important, rest := reportEntries(run, c)
	for _, section := range []struct {
		title   string
		entries []reportEntry
	}{{"Look at these first", important}, {"Everything else", rest}} {
		if len(section.entries) == 0 {
			continue
		}
		fmt.Fprintf(&b, "\n#pagebreak()\n= %s\n", section.title)
		for _, e := range section.entries {
			b.WriteString(w.entry(ctx, e))
		}
	}
	return b.String()
}

// reportEntry is an answer in the report.
type reportEntry struct {
	results []Result // the baseline's, if there is one, and the run's
	names   []string // the models that they're from
}

// reportEntries splits the answers in a run into those that are important to look
// at and the rest. An answer is important if a model marked it outside the accepted
// marks or not at all, or if its mark moved by at least half a point. Those that
// moved the most are first.
func reportEntries(run *Run, c *Comparison) (important, rest []reportEntry) {
	diffs := map[string]ResultDiff{}
	if c != nil {
		for _, d := range c.Diffs {
			diffs[d.New.Label] = d
		}
	}
	change := func(label string) float64 {
		d, compared := diffs[label]
		if !compared {
			return 0
		}
		return math.Abs(d.markChange())
	}
	for _, r := range run.Results {
		e := reportEntry{[]Result{r}, []string{run.ModelName}}
		if d, compared := diffs[r.Label]; compared {
			e = reportEntry{[]Result{d.Base, d.New}, []string{c.BaseRun.ModelName, run.ModelName}}
		}
		isWrong := func(r Result) bool { return len(r.marks()) == 0 || r.tooHigh() || r.tooLow() }
		if slices.ContainsFunc(e.results, isWrong) || change(r.Label) >= 0.5 {
			important = append(important, e)
		} else {
			rest = append(rest, e)
		}
	}
	slices.SortStableFunc(important, func(a, b reportEntry) int {
		changeA, changeB := change(a.results[0].Label), change(b.results[0].Label)
		switch {
		case changeA > changeB:
			return -1
		case changeA < changeB:
			return 1
		}
		return 0
	})
	return important, rest
}

func (w *ReportWriter) entry(ctx context.Context, e reportEntry) string {
	last := e.results[len(e.results)-1]
	snippets := []string{last.Statement}
	for _, r := range e.results {
		for _, t := range r.distinctTrials() {
			snippets = append(snippets, t.Summary)
			for _, comment := range t.Comments {
				snippets = append(snippets, comment.Comment)
			}
		}
	}
	markup := w.markup(ctx, snippets)

	var b strings.Builder
	fmt.Fprintf(&b, "\n== #%s\n\n", typstString(last.Label))
	fmt.Fprintf(&b, "#block(fill: luma(245), inset: 8pt, width: 100%%)[%s]\n", markup[last.Statement])
	if last.Accept != nil {
		fmt.Fprintf(&b, "\nYou accept %s of %g.\n", last.Accept, last.Points)
	}
	fmt.Fprintf(&b, "\n#grid(columns: (1fr,) * %d, gutter: 1.5em,\n", len(e.results))
	for i, r := range e.results {
		fmt.Fprintf(&b, "[*#%s: #%s*\n", typstString(e.names[i]), typstString(r.describeMarks()))
		trials := r.distinctTrials()
		for _, t := range trials {
			if len(trials) > 1 {
				fmt.Fprintf(&b, "\n_#%s:_\n", typstString(t.describeMark(r.Points)))
			} else if t.Error != "" {
				fmt.Fprintf(&b, "\n#%s\n", typstString(t.Error))
			}
			if t.Error != "" {
				continue
			}
			fmt.Fprintf(&b, "\n%s\n", markup[t.Summary])
			for _, comment := range t.Comments {
				fmt.Fprintf(&b, "\n- *#%s* %s\n", typstString(describeDeduction(comment.Deduction)), markup[comment.Comment])
				if comment.Quote != "" {
					fmt.Fprintf(&b, "\n  #raw(%s)\n", typstString(comment.Quote))
				}
			}
		}
		b.WriteString("],\n")
	}
	b.WriteString(")\n")
	return b.String()
}

// distinctTrials returns the first trial with each mark or error, since the others
// rarely add anything.
func (r Result) distinctTrials() []Trial {
	var distinct []Trial
	for _, t := range r.Trials {
		if !slices.ContainsFunc(distinct, func(d Trial) bool { return d.Mark == t.Mark && d.Error == t.Error }) {
			distinct = append(distinct, t)
		}
	}
	return distinct
}

// markup returns Typst that can be put inside other content, for each of snippets.
// A snippet that doesn't compile is shown as source.
func (w *ReportWriter) markup(ctx context.Context, snippets []string) map[string]string {
	markup := map[string]string{}
	for i, part := range w.renderer.RenderHTMLParts(ctx, snippetHeader, snippets, nil) {
		snippet := snippets[i]
		// An unclosed comment compiles, but would hide the rest of the report.
		if part.Err != "" || strings.Contains(snippet, "/*") {
			markup[snippet] = "#raw(" + typstString(snippet) + ")"
		} else {
			markup[snippet] = "#[\n" + snippet + "\n]"
		}
	}
	return markup
}

func (t table) typst() string {
	var b strings.Builder
	fmt.Fprintf(&b, "#table(columns: %d, align: (x, _) => if x == 0 { left } else { right },\n", len(t[0]))
	for i, row := range t {
		for _, cell := range row {
			if i == 0 {
				fmt.Fprintf(&b, "  strong(%s),", typstString(cell))
			} else {
				fmt.Fprintf(&b, "  %s,", typstString(cell))
			}
		}
		b.WriteString("\n")
	}
	b.WriteString(")\n\n")
	return b.String()
}

// typstString returns a Typst string literal.
func typstString(s string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s) + `"`
}
