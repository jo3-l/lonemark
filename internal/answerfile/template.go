package answerfile

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/jo3-l/lonemark/internal/db"
)

// ImportLine is the first line of every generated template.
const ImportLine = `#import "typst-common/assignment-template.typ": *`

// EmptySolution is the answer placeholder after each problem block.
const EmptySolution = "#solution[\n\n]"

// HeaderLine is the line of the template that sets up its paged layout.
func HeaderLine(a *db.Assignment) string {
	var args []string
	if a.Code != "" {
		args = append(args, "course: "+strconv.Quote(a.Code))
	}
	switch n := a.Num.(type) {
	case int64:
		args = append(args, "num: "+strconv.FormatInt(n, 10))
	case string:
		args = append(args, "num: "+strconv.Quote(n))
	}
	if len(args) == 0 {
		return "#show: assignment"
	}
	return "#show: assignment.with(" + strings.Join(args, ", ") + ")"
}

// IsHeaderLine reports whether line is a HeaderLine, of any assignment.
func IsHeaderLine(line string) bool {
	line = strings.TrimSpace(line)
	return line == "#show: assignment" ||
		strings.HasPrefix(line, "#show: assignment.with(") && strings.HasSuffix(line, ")")
}

func problemLabel(p db.Problem) string {
	if p.Bonus {
		return p.ID + " (bonus)"
	}
	return p.ID
}

// ProblemBlock is the "#problem[label][statement]" block that states p in the
// template. ExtractAnswers finds the answers by these blocks.
func ProblemBlock(p db.Problem) string {
	var b strings.Builder
	fmt.Fprintf(&b, "#problem[%s][\n", problemLabel(p))
	for line := range strings.SplitSeq(normalize(p.Statement), "\n") {
		if line != "" {
			b.WriteString("  " + line)
		}
		b.WriteString("\n")
	}
	b.WriteString("]")
	return b.String()
}

// Template is the downloadable assignment file.
func Template(a *db.Assignment) string {
	var b strings.Builder
	b.WriteString(ImportLine + "\n")
	b.WriteString(HeaderLine(a) + "\n")
	for _, p := range a.Problems {
		b.WriteString("\n" + ProblemBlock(p) + "\n\n" + EmptySolution + "\n")
	}
	return b.String()
}
