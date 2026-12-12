package typsthtml

import (
	"context"
	"fmt"
	"strings"
	"sync"
)

// Part is the rendering of one piece of a combined document, e.g. a
// problem's statement or answer.
type Part struct {
	HTML string
	Err  string // compile error, if this part couldn't be rendered
}

// RenderHTMLParts renders markup pieces that share a prefix (header, the user's
// #lets, ...). It first compiles them as one document, each wrapped in a
// div, so that cross-references and counters work as in the PDF. If that
// fails, each part is compiled on its own, so one broken part doesn't hide
// the others.
func (r *Renderer) RenderHTMLParts(ctx context.Context, prefix string, parts []string, files map[string][]byte) []Part {
	out := make([]Part, len(parts))
	var b strings.Builder
	b.WriteString(prefix + "\n")
	for i, p := range parts {
		fmt.Fprintf(&b, "\n#html.elem(\"div\", attrs: (class: \"lm-part\", id: \"lm-part-%d\"))[\n%s\n]\n", i, p)
	}
	if body, err := r.RenderHTML(ctx, Job{Source: b.String(), Files: files}); err == nil {
		if split, ok := splitParts(body, len(parts)); ok {
			for i, html := range split {
				out[i].HTML = html
			}
			return out
		}
	}

	var wg sync.WaitGroup
	for i, p := range parts {
		wg.Go(func() {
			html, err := r.RenderHTML(ctx, Job{Source: prefix + "\n\n" + p + "\n", Files: files})
			if err != nil {
				out[i].Err = err.Error()
			}
			out[i].HTML = html
		})
	}
	wg.Wait()
	return out
}

// splitParts cuts a combined body at the part wrappers. Output before the
// first wrapper (from the prefix) is dropped.
func splitParts(body string, n int) ([]string, bool) {
	open := func(i int) string { return fmt.Sprintf(`<div class="lm-part" id="lm-part-%d">`, i) }
	starts := make([]int, n)
	for i := range n {
		starts[i] = strings.Index(body, open(i))
		if starts[i] < 0 || (i > 0 && starts[i] < starts[i-1]) {
			return nil, false
		}
	}
	out := make([]string, n)
	for i := range n {
		end := len(body)
		if i+1 < n {
			end = starts[i+1]
		}
		part := strings.TrimSpace(body[starts[i]+len(open(i)) : end])
		part, ok := strings.CutSuffix(part, "</div>")
		if !ok {
			return nil, false
		}
		out[i] = part
	}
	return out, true
}
