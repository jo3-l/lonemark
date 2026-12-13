package typsthtml

import (
	"context"
	"fmt"
	"strings"
	"sync"
)

// RenderedPart is the rendering of one piece of a combined document, e.g. a
// problem's statement or answer.
type RenderedPart struct {
	HTML string
	Err  string // why this part couldn't be rendered, or ""
}

// RenderHTMLParts renders markup pieces that share a prefix (header, the user's
// #lets, ...). It first compiles them as one document, so that
// cross-references and counters work as in the PDF. If that fails, each part
// is compiled on its own, so one broken part doesn't hide the others.
func (r *Renderer) RenderHTMLParts(ctx context.Context, prefix string, parts []string, files map[string][]byte) []RenderedPart {
	out := make([]RenderedPart, len(parts))
	var b strings.Builder
	b.WriteString(prefix + "\n")
	for _, p := range parts {
		fmt.Fprintf(&b, "\n#html.elem(\"div\", attrs: (class: \"lm-part\"))[\n%s\n]\n", p)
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

// splitParts cuts the body of a combined document into the contents of its n
// lm-part divs. It returns false if the body has anything else after the first
// div, such as footnotes. Output before the first div (from the prefix) is dropped.
func splitParts(body string, n int) ([]string, bool) {
	parts := strings.Split(body, `<div class="lm-part">`)[1:]
	if len(parts) != n {
		return nil, false
	}
	for i, part := range parts {
		content, ok := strings.CutSuffix(strings.TrimSpace(part), "</div>")
		if !ok {
			return nil, false
		}
		parts[i] = content
	}
	return parts, true
}
