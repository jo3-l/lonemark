package web

import (
	"context"
	_ "embed"
	"fmt"
	"strings"

	"github.com/jo3-l/lonemark/internal/answerfile"
	"github.com/jo3-l/lonemark/internal/db"
	"github.com/jo3-l/lonemark/internal/typsthtml"
)

// htmlHeader replaces the template's paged layout (answerfile.HeaderLine) for
// HTML export. It is one line so that Typst's line numbers still match the
// user's file. The imported file re-exports the template's functions.
const htmlHeader = `#import "assignment-template-html.typ": *; #show: lm-rules`

//go:embed assignment-template-html.typ
var assignmentTemplateHTML []byte

// NewTypstRenderer starts a renderer for the site's Typst: typstBin is the
// binary, common the course's typst-common files (by path inside that
// folder), and rendered fragments are cached under cacheDir.
func NewTypstRenderer(typstBin, cacheDir string, common map[string][]byte) (*typsthtml.Renderer, error) {
	files := map[string][]byte{"assignment-template-html.typ": assignmentTemplateHTML}
	for name, b := range common {
		files["typst-common/"+name] = b
	}
	return typsthtml.NewRenderer(typstBin, cacheDir, files)
}

// useHTMLHeader replaces the header line of src, a filled-in template, with
// htmlHeader, whatever its arguments: the assignment may have been renumbered
// since. If the user removed that line, htmlHeader is inserted after the first
// line (the template import) instead.
func useHTMLHeader(src string) string {
	src = strings.TrimPrefix(src, "\ufeff") // only valid at the very start
	lines := strings.Split(src, "\n")
	for i, l := range lines {
		if answerfile.IsHeaderLine(l) {
			lines[i] = htmlHeader
			return strings.Join(lines, "\n")
		}
	}
	if strings.HasPrefix(lines[0], "#import") {
		lines[0] += "\n" + htmlHeader
		return strings.Join(lines, "\n")
	}
	return htmlHeader + "\n" + src
}

// CheckTypstCompiles compiles a's statements and short texts as the site
// renders them, each on its own so errors name the problem, then the whole template as a student
// would start from it. It returns one message per failure.
func CheckTypstCompiles(ctx context.Context, r *typsthtml.Renderer, a *db.Assignment) []string {
	var errs []string
	compile := func(id, what, markup string) {
		src := htmlHeader + "\n\n" + markup + "\n"
		if _, err := r.RenderHTML(ctx, typsthtml.Job{Source: src, Files: a.Files}); err != nil {
			errs = append(errs, fmt.Sprintf("%s: problem %s%s does not compile:\n%s", a.Key(), id, what, indent(err.Error())))
		}
	}
	for _, p := range a.Problems {
		compile(p.ID, "", p.Statement)
		if p.ShortStatement != "" {
			compile(p.ID, ": short", p.ShortStatement)
		}
	}
	src := useHTMLHeader(answerfile.Template(a))
	if _, err := r.RenderHTML(ctx, typsthtml.Job{Source: src, Files: a.Files}); err != nil {
		errs = append(errs, fmt.Sprintf("%s: the generated template does not compile:\n%s", a.Key(), indent(err.Error())))
	}
	return errs
}

func indent(s string) string {
	return "    " + strings.ReplaceAll(strings.TrimSpace(s), "\n", "\n    ")
}
