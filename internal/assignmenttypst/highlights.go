package assignmenttypst

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/jo3-l/lonemark/internal/typst"
)

// Highlight is a quote from an answer to highlight, and the number to show
// beside it.
type Highlight struct {
	N int
	// Quote is expected but not guaranteed to be a unique substring of the
	// answer's source text.
	Quote string
}

// ApplyHighlights searches for each highlight's quote in src and wraps it in
// #lm-mark(N)[...], doing its best to skip quotes that cannot be safely
// wrapped. It returns the highlighted source and the numbers of the highlights
// applied in ascending order.
func ApplyHighlights(src string, highlights []Highlight) (string, []int) {
	type mark struct {
		span
		n int
	}
	var marks []mark
	rawTexts := rawSpans(src)
	for _, h := range highlights {
		if strings.TrimSpace(h.Quote) == "" || strings.Count(src, h.Quote) != 1 {
			continue
		}
		start := strings.Index(src, h.Quote)
		quote := span{start, start + len(h.Quote)}

		// Don't insert markup inside raw text.
		cutsRawText := slices.ContainsFunc(rawTexts, func(raw span) bool {
			return raw.contains(quote.start) || raw.contains(quote.end)
		})
		overlapsEarlier := slices.ContainsFunc(marks, func(m mark) bool {
			return quote.overlaps(m.span)
		})
		if cutsRawText || overlapsEarlier {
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

func (s span) contains(offset int) bool { return s.start < offset && offset < s.end }

// rawSpans returns the spans of src's raw text, such as `x` and ``` blocks,
// including the backticks.
func rawSpans(src string) []span {
	var spans []span
	for i := 0; i < len(src); {
		switch src[i] {
		case '\\':
			i += 2 // skip the escaped character
		case '`':
			fenceLen := len(src[i:]) - len(strings.TrimLeft(src[i:], "`"))
			end := i + fenceLen
			if fenceLen != 2 { // `` is empty raw text
				fence := src[i:end]
				if j := strings.Index(src[end:], fence); j >= 0 {
					end += j + fenceLen
				} else {
					end = len(src)
				}
			}
			spans = append(spans, span{i, end})
			i = end
		default:
			i++
		}
	}
	return spans
}

// RenderHighlighted renders one answer with highlights. If the highlighted
// source doesn't compile (a quote that cuts through markup, say), highlights are
// added back one at a time, keeping those that compile. It returns the HTML
// and the numbers of the highlights that ended up in it.
func RenderHighlighted(ctx context.Context, r *typst.Renderer, preamble, answer string, highlights []Highlight, files map[string][]byte) (string, []int, error) {
	compile := func(src string) (string, error) {
		return r.RenderHTML(ctx, typst.Job{Source: preamble + "\n\n" + src + "\n", Files: files})
	}
	highlighted, applied := ApplyHighlights(answer, highlights)
	if html, err := compile(highlighted); err == nil {
		return html, applied, nil
	}
	html, err := compile(answer)
	if err != nil {
		return "", nil, err
	}
	var kept []Highlight
	applied = nil
	for _, h := range highlights {
		highlighted, app := ApplyHighlights(answer, append(slices.Clone(kept), h))
		if newHTML, err := compile(highlighted); err == nil {
			kept, html, applied = append(kept, h), newHTML, app
		}
	}
	return html, applied, nil
}
