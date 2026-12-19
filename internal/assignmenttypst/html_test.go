package assignmenttypst

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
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
			if got := render(start + importLines + "\n" + header + body); got != want {
				t.Errorf("%q%q: got %s\nwant %s", start, header, got, want)
			}
		}
	}
}

// A lemma whose body has several blocks renders correctly as HTML.
func TestLemmaWithBlocks(t *testing.T) {
	r := newTestRenderer(t)
	src := htmlHeader + "\n\n#lemma[\n  Let $n >= 1$. Then\n  $ n > 0. $\n  - one\n  - two\n] <l>\n\nBy @l.\n"
	html, err := r.RenderHTML(context.Background(), typst.Job{Source: src})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`<p><strong style="font-style: normal">Lemma 1.</strong> Let`,
		"<a href=\"#l\">Lemma\u00a01</a>",
	} {
		if !strings.Contains(html, want) {
			t.Errorf("missing %q in %s", want, html)
		}
	}
}

// The prelude's boxed and indented keep their contents in HTML.
func TestBoxedAndIndented(t *testing.T) {
	r := newTestRenderer(t)
	src := htmlHeader + "\n\n#boxed($x$) #boxed(display: false, $y$)\n\n#indented[Indented text.]\n"
	html, err := r.RenderHTML(context.Background(), typst.Job{Source: src})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`<math><mi displaystyle="true">𝑥</mi>`,
		`<math><mi>𝑦</mi>`,
		`>Indented text.</div>`,
	} {
		if !strings.Contains(html, want) {
			t.Errorf("missing %q in %s", want, html)
		}
	}
}

// Statements and feedback can use the prelude's macros, in HTML and in the paged
// template.
func TestPreludeMacros(t *testing.T) {
	r := newTestRenderer(t)
	a := testAssignment()
	a.Problems[0].Statement = "Show that $A cap B subseteq A$ #implies the rest.\n\n#indented[Hint: $dv(f, x)$.]\n"
	a.Problems[0].ShortStatement = "$A cup B$"
	if errs := CheckCompiles(context.Background(), r, a, nil); len(errs) > 0 {
		t.Fatal(strings.Join(errs, "\n"))
	}
	for _, part := range RenderSnippets(context.Background(), r, []string{"Use $a cdot b$ here."}, nil) {
		if part.Err != "" {
			t.Fatalf("feedback: %s", part.Err)
		}
	}

	dir := t.TempDir()
	if err := CopyTypstCommon(dir); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "a.typ"), []byte(Template(a)), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("typst", "compile", "--root", dir, filepath.Join(dir, "a.typ")).CombinedOutput(); err != nil {
		t.Fatalf("paged template does not compile: %v\n%s", err, out)
	}
}

