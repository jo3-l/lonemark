package answerfile

import (
	"fmt"
	"slices"
	"strings"

	"github.com/jo3-l/lonemark/internal/db"
)

// ExtractAnswers cuts src, a filled-in template of a, at its problem blocks. A
// problem's answer is what's between its block and the next one, whatever
// order the blocks are in. Line endings and trailing whitespace may differ
// from the template's, and are normalized in the result.
func ExtractAnswers(a *db.Assignment, src string) (db.Answers, error) {
	src = normalize(src)
	type block struct {
		problemID  string
		start, end int // offsets in src
	}
	var blocks []block
	for _, p := range a.Problems {
		text := ProblemBlock(p)
		switch n := strings.Count(src, text); {
		case n == 0:
			return db.Answers{}, fmt.Errorf("the statement of problem %s was changed or removed (its #problem[%s][...] block must match the template exactly)", p.ID, problemLabel(p))
		case n > 1:
			return db.Answers{}, fmt.Errorf("the #problem[%s][...] block appears %d times; it must appear exactly once", problemLabel(p), n)
		}
		start := strings.Index(src, text)
		blocks = append(blocks, block{p.ID, start, start + len(text)})
	}
	slices.SortFunc(blocks, func(a, b block) int { return a.start - b.start })

	answers := db.Answers{Preamble: strings.TrimRight(src[:blocks[0].start], "\n"), ByProblem: map[string]string{}}
	for i, b := range blocks {
		next := len(src)
		if i+1 < len(blocks) {
			next = blocks[i+1].start
		}
		if next < b.end {
			return db.Answers{}, fmt.Errorf("the #problem blocks of %s and %s overlap", b.problemID, blocks[i+1].problemID)
		}
		answer := strings.Trim(src[b.end:next], "\n")
		if isEmptyAnswer(answer) {
			answer = ""
		}
		answers.ByProblem[b.problemID] = answer
	}
	return answers, nil
}

func isEmptyAnswer(ans string) bool {
	f := strings.Join(strings.Fields(ans), "")
	return f == "" || f == "#solution[]"
}

// normalize converts CRLF to LF, strips trailing whitespace from every line,
// and trims leading and trailing blank lines. Editors may change these without
// the student noticing, so problem blocks are compared without them.
func normalize(s string) string {
	s = strings.TrimPrefix(s, "\ufeff")
	var b strings.Builder
	for line := range strings.Lines(s) {
		b.WriteString(strings.TrimRight(line, " \t\r\n"))
		b.WriteByte('\n')
	}
	return strings.Trim(b.String(), "\n")
}
