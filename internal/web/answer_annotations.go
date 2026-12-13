package web

import (
	"context"
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/jo3-l/lonemark/internal/typst"
)

// annotation ties a grader comment to the passage of the answer it's about:
// Quote is wrapped as #lm-mark(N)[...] (defined in
// assignmenttypst/assignment-template-html.typ), which highlights and numbers it.
type annotation struct {
	N     int
	Quote string
}

// applyAnnotations wraps each annotation's quote in src. Quotes that are empty,
// don't occur exactly once, overlap an earlier annotation, or start or end
// inside raw text (where markup would show up literally) are skipped. It
// returns the annotated source and the numbers of the annotations applied,
// ascending.
func applyAnnotations(src string, annotations []annotation) (string, []int) {
	type span struct{ start, end, n int }
	var spans []span
	raw := rawSpans(src)
	cutsRaw := func(sp span) bool {
		return slices.ContainsFunc(raw, func(r [2]int) bool {
			return r[0] < sp.start && sp.start < r[1] || r[0] < sp.end && sp.end < r[1]
		})
	}
	for _, an := range annotations {
		if strings.TrimSpace(an.Quote) == "" || strings.Count(src, an.Quote) != 1 {
			continue
		}
		start := strings.Index(src, an.Quote)
		sp := span{start, start + len(an.Quote), an.N}
		if !cutsRaw(sp) && !slices.ContainsFunc(spans, func(o span) bool { return sp.start < o.end && o.start < sp.end }) {
			spans = append(spans, sp)
		}
	}
	// Insert from the end so earlier offsets stay valid.
	sort.Slice(spans, func(i, j int) bool { return spans[i].start > spans[j].start })
	var applied []int
	for _, sp := range spans {
		src = src[:sp.start] + fmt.Sprintf("#lm-mark(%d)[", sp.n) + src[sp.start:sp.end] + "]" + src[sp.end:]
		applied = append(applied, sp.n)
	}
	slices.Sort(applied)
	return src, applied
}

// rawSpans returns the [start, end) offsets of src's raw text, such as `x` and
// ``` blocks, including the backticks.
func rawSpans(src string) [][2]int {
	run := func(i int) int { return len(src[i:]) - len(strings.TrimLeft(src[i:], "`")) }
	var out [][2]int
	for i := 0; i < len(src); i++ {
		if src[i] == '\\' {
			i++ // escaped character
			continue
		}
		n := run(i)
		if n == 0 {
			continue
		}
		end := i + n
		if n != 2 { // `` is empty raw text
			if j := strings.Index(src[end:], strings.Repeat("`", n)); j >= 0 {
				end += j + n
			} else {
				end = len(src)
			}
		}
		out = append(out, [2]int{i, end})
		i = end - 1
	}
	return out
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
