package assignmenttypst

import (
	"context"
	"os/exec"
	"strings"
	"testing"

	"github.com/jo3-l/lonemark/internal/typst"
)

func newTestRenderer(t *testing.T) *typst.Renderer {
	t.Helper()
	if _, err := exec.LookPath("typst"); err != nil {
		t.Skip("typst not installed")
	}
	r, err := NewRenderer("typst", t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// A template renders with the HTML layout however its header is formatted.
func TestTemplateHeaderFormatting(t *testing.T) {
	r := newTestRenderer(t)
	render := func(src string) string {
		t.Helper()
		html, err := r.RenderHTML(context.Background(), typst.Job{Source: src})
		if err != nil {
			t.Fatal(err)
		}
		return html
	}
	body := "\n#solution[\n  ```\n  code\n  ```\n]\n"
	want := render(htmlHeader + body)
	if strings.Contains(want, "zebraw") {
		t.Fatalf("rendered with the paged layout: %s", want)
	}
	for _, header := range []string{
		`#show: assignment.with(course: "CS 341", num: 3)`,
		"#show: assignment.with(\n  course: \"CS 341\",\n  num: 3,\n)",
	} {
		for _, start := range []string{"", "\ufeff"} {
			if got := render(start + importLine + "\n" + header + body); got != want {
				t.Errorf("%q%q: got %s\nwant %s", start, header, got, want)
			}
		}
	}
}
