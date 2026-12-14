package web

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/jo3-l/lonemark/internal/typst"
)

type annotation struct {
	N int
	// Quote is expected but not guaranteed to be a unique substring of the
	// source text.
	Quote string
}

// applyAnnotations searches for each annotated quote in src and wraps it in
// #lm-mark(N)[...], doing its best to skip quotes that cannot be safely
// wrapped. It returns the annotated source and the numbers of the annotations
// applied in ascending order.
func applyAnnotations(src string, annotations []annotation) (string, []int) {
	type highlight struct {
		span
		n int
	}
	var highlights []highlight
	rawTexts := rawSpans(src)
	for _, an := range annotations {
		if strings.TrimSpace(an.Quote) == "" || strings.Count(src, an.Quote) != 1 {
			continue
		}
		start := strings.Index(src, an.Quote)
		quote := span{start, start + len(an.Quote)}

		// Don't insert markup inside raw text.
		cutsRawText := slices.ContainsFunc(rawTexts, func(raw span) bool {
			return raw.contains(quote.start) || raw.contains(quote.end)
		})
		overlapsEarlier := slices.ContainsFunc(highlights, func(h highlight) bool {
			return quote.overlaps(h.span)
		})
		if cutsRawText || overlapsEarlier {
			continue
		}
		highlights = append(highlights, highlight{quote, an.N})
	}
	slices.SortFunc(highlights, func(a, b highlight) int { return cmp.Compare(a.start, b.start) })

	var annotated strings.Builder
	var applied []int
	copied := 0 // src[:copied] has been written to annotated
	for _, h := range highlights {
		annotated.WriteString(src[copied:h.start])
		fmt.Fprintf(&annotated, "#lm-mark(%d)[%s]", h.n, src[h.start:h.end])
		copied = h.end
		applied = append(applied, h.n)
	}
	annotated.WriteString(src[copied:])
	slices.Sort(applied)
	return annotated.String(), applied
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

// renderAnnotated renders one answer with annotations. If the annotated source
// doesn't compile (a quote that cuts through markup, say), annotations are
// added back one at a time, keeping those that compile. It returns the HTML
// and the numbers of the annotations that ended up in it.
func renderAnnotated(ctx context.Context, r *typst.Renderer, preamble, answer string, annotations []annotation, files map[string][]byte) (string, []int, error) {
	compile := func(src string) (string, error) {
		return r.RenderHTML(ctx, typst.Job{Source: preamble + "\n\n" + src + "\n", Files: files})
	}
	annotated, applied := applyAnnotations(answer, annotations)
	if html, err := compile(annotated); err == nil {
		return html, applied, nil
	}
	html, err := compile(answer)
	if err != nil {
		return "", nil, err
	}
	var kept []annotation
	applied = nil
	for _, an := range annotations {
		annotated, app := applyAnnotations(answer, append(slices.Clone(kept), an))
		if h, err := compile(annotated); err == nil {
			kept, html, applied = append(kept, an), h, app
		}
	}
	return html, applied, nil
}
