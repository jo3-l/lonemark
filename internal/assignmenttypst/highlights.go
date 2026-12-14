package assignmenttypst

import (
	"cmp"
	"context"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/jo3-l/lonemark/internal/typst"
)

// Highlight is a quoted part of an answer.
type Highlight struct {
	N int
	// Quote is expected but not guaranteed to be a unique substring of the
	// answer's source text.
	Quote string
}

// ApplyHighlights searches for each highlight's quote in src and wraps it in
// #lm-mark(N)[...], skipping quotes that are not unique or that overlap an
// earlier one. It returns the transformed Typst markup and the numbers of the
// highlights applied in ascending order.
//
// If all the highlights are valid, compiling the resulting Typst markup to
// HTML will wrap each highlighted part of the answer in a <mark data-c="N"> ... </mark>
// element. However, the resulting markup is not guaranteed to compile
// (and even if so, certain highlights may not display correctly,
// for instance if a highlight is in the middle of raw text).
// Use [IntactHighlights] to determine which highlights were correctly placed
// after the fact and [RenderWorkingHighlights] to recover from invalid
// highlights.
func ApplyHighlights(src string, highlights []Highlight) (string, []int) {
	type mark struct {
		span
		n int
	}
	var marks []mark
	for _, h := range highlights {
		if strings.TrimSpace(h.Quote) == "" || strings.Count(src, h.Quote) != 1 {
			continue
		}
		start := strings.Index(src, h.Quote)
		quote := span{start, start + len(h.Quote)}
		overlapsEarlier := slices.ContainsFunc(marks, func(m mark) bool {
			return quote.overlaps(m.span)
		})
		if overlapsEarlier {
			continue
		}
		marks = append(marks, mark{quote, h.N})
	}
	slices.SortFunc(marks, func(a, b mark) int { return cmp.Compare(a.start, b.start) })

	var highlighted strings.Builder
	var applied []int
	copied := 0 // src[:copied] has been written to highlighted
	for _, m := range marks {
		highlighted.WriteString(src[copied:m.start])
		fmt.Fprintf(&highlighted, "#lm-mark(%d)[%s]", m.n, src[m.start:m.end])
		copied = m.end
		applied = append(applied, m.n)
	}
	highlighted.WriteString(src[copied:])
	slices.Sort(applied)
	return highlighted.String(), applied
}

// span is the range [start, end) of byte offsets in a source.
type span struct{ start, end int }

func (s span) overlaps(other span) bool { return s.start < other.end && other.start < s.end }

// mathOrHighlightTag matches the start of a <math> tag, a </math> tag, or the
// <mark> tag corresponding to #lm-mark(N), capturing N.
var mathOrHighlightTag = regexp.MustCompile(`<math\b|</math>|<mark data-c="(\d+)">`)

// IntactHighlights returns the numbers of the highlights that the rendered answer
// html shows properly, in ascending order. (A highlight in raw text, for instance,
// does not render properly and is not considered intact.)
func IntactHighlights(html string) []int {
	var intact []int
	mathDepth := 0
	for _, tag := range mathOrHighlightTag.FindAllStringSubmatch(html, -1) {
		switch tag[0] {
		case "<math":
			mathDepth++
		case "</math>":
			mathDepth--
		default:
			// We require mathDepth == 0 since highlights inside formulas are usually broken:
			// $#lm-mark(1)[x]$ doesn't render the x as math.
			// TODO: fix the root issue?
			if n, err := strconv.Atoi(tag[1]); err == nil && mathDepth == 0 {
				intact = append(intact, n)
			}
		}
	}
	slices.Sort(intact)
	return slices.Compact(intact)
}

// RenderWorkingHighlights tries hard to render answer including as many
// highlights as possible, leaving out broken ones. It returns the HTML and the
// numbers of the highlights in it. It is guaranteed to succeed as long as the
// answer compiles correctly alone (which is the final fallback case).
//
// Note that RenderWorkingHighlights should only be used after first trying to
// render answer with all its highlights directly, since it can be a bit slow.
func RenderWorkingHighlights(ctx context.Context, r *typst.Renderer, preamble, answer string, highlights []Highlight, files map[string][]byte) (string, []int, error) {
	// 1. Apply each of the highlights separately to the answer and determine
	// which of them compile and render properly.

	trials := make([]string, len(highlights))
	for i, h := range highlights {
		trials[i], _ = ApplyHighlights(answer, []Highlight{h})
	}
	// HACK: The trials are copies of the same answer, so rendering them at the
	// same time wth RenderHTMLParts is not really morally right. But
	// RenderHTMLParts does the right thing for this purpose and it does the job
	// efficiently, so...
	var working []Highlight
	for i, trial := range r.RenderHTMLParts(ctx, preamble, trials, files) {
		if slices.Contains(IntactHighlights(trial.HTML), highlights[i].N) {
			working = append(working, highlights[i])
		}
	}

	compile := func(src string) (string, error) {
		return r.RenderHTML(ctx, typst.Job{Source: preamble + "\n\n" + src + "\n", Files: files})
	}

	// 2. Recompile the answer with only the highlights that compile correctly
	// alone. Highlights that work separately should also work together, since
	// they don't overlap and each leaves the markup around it intact. So the
	// following compilation should probably not fail.
	highlighted, applied := ApplyHighlights(answer, working)
	if html, err := compile(highlighted); err == nil {
		return html, applied, nil
	}

	// 3. However, as a final fallback, render the answer without any highlights at all.
	html, err := compile(answer)
	return html, nil, err
}
