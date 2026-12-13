// Package answerfile generates the Typst file that students fill in with their
// answers to an assignment, and cuts a filled-in copy back into those answers.
package answerfile

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/jo3-l/lonemark/internal/db"
)

// ImportLine is the first line of every generated template.
const ImportLine = `#import "typst-common/assignment-template.typ": *`

// EmptySolution is the answer placeholder after each problem block.
const EmptySolution = "#solution[\n\n]"

// Template generates a handout file for assignment a with solutions to be filled in.
func Template(a *db.Assignment) string {
	var b strings.Builder
	b.WriteString(ImportLine + "\n")
	b.WriteString(HeaderLine(a) + "\n")
	for _, p := range a.Problems {
		b.WriteString("\n" + problemBlock(p) + "\n\n" + EmptySolution + "\n")
	}
	return b.String()
}

// HeaderLine is the line of the template that sets up its paged layout.
func HeaderLine(a *db.Assignment) string {
	var args []string
	if code := a.HeaderCode(); code != "" {
		args = append(args, "course: "+strconv.Quote(code))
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
// It's used by HTML export to replace the show rule with a HTML-specific one.
func IsHeaderLine(line string) bool {
	line = strings.TrimSpace(line)
	return line == "#show: assignment" ||
		strings.HasPrefix(line, "#show: assignment.with(") && strings.HasSuffix(line, ")")
}

// problemBlock is the "#problem[label][statement]" block that states p in the
// template.
func problemBlock(p db.Problem) string {
	var b strings.Builder
	b.WriteString(problemMarker(p) + "[\n")
	for line := range strings.SplitSeq(strings.Trim(p.Statement, "\n"), "\n") {
		if line != "" {
			b.WriteString("  " + line)
		}
		b.WriteString("\n")
	}
	b.WriteString("]")
	return b.String()
}

// problemMarker begins p's block in the template. Cut finds the problem using it.
func problemMarker(p db.Problem) string {
	label := p.ID
	if p.Bonus {
		label += " (bonus)"
	}
	return "#problem[" + label + "]"
}

// Cut extracts the answers for each problem in assignment a from src.
func Cut(a *db.Assignment, src string) (db.Answers, error) {
	// First find all the #problem[...] markers.
	type block struct {
		marker, problemID string
		start             int // offset in src
	}
	var blocks []block
	for _, p := range a.Problems {
		marker := problemMarker(p)
		switch n := strings.Count(src, marker); {
		case n == 0:
			return db.Answers{}, fmt.Errorf("%s is missing", marker)
		case n > 1:
			return db.Answers{}, fmt.Errorf("%s appears %d times; it must appear exactly once", marker, n)
		}
		blocks = append(blocks, block{marker, p.ID, strings.Index(src, marker)})
	}
	slices.SortFunc(blocks, func(a, b block) int { return a.start - b.start })

	// Then extract the answers by searching for #solution[...] between problem blocks.
	answers := db.Answers{
		Preamble:  strings.TrimSpace(src[:blocks[0].start]),
		ByProblem: map[string]string{},
	}
	for i, b := range blocks {
		next := len(src)
		if i+1 < len(blocks) {
			next = blocks[i+1].start
		}
		text := src[b.start:next]
		start := strings.Index(text, "#solution[")
		if start < 0 {
			return db.Answers{}, fmt.Errorf("%s has no #solution[...] after it (leave it empty to skip the problem)", b.marker)
		}
		answer := strings.TrimSpace(text[start:])
		if isEmptyAnswer(answer) {
			answer = ""
		}
		answers.ByProblem[b.problemID] = answer
	}
	return answers, nil
}

func isEmptyAnswer(ans string) bool {
	return strings.Join(strings.Fields(ans), "") == "#solution[]"
}
