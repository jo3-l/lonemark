// Package assignmenttypst generates the Typst template that students fill in for
// an assignment, extracts their answers from it, sets up its HTML rendering, and
// highlights quotes in answers.
package assignmenttypst

import (
	"context"
	"embed"
	"fmt"
	"io/fs"
	"os"
	"strings"

	"github.com/jo3-l/lonemark/internal/db"
	"github.com/jo3-l/lonemark/internal/typst"
)

// HTMLHeader replaces the template's paged layout (headerLine) for HTML export.
const HTMLHeader = `#import "assignment-template-html.typ": *; #show: lm-rules` // one line so Typst's line numbers match the user's file

//go:embed assignment-template-html.typ
var assignmentTemplateHTML []byte

// builtinTypstCommon has the built-in typst-common folder. Update it with
// "just sync-typst-common".
//
//go:embed typst-common
var builtinTypstCommon embed.FS

// NewRenderer returns a renderer whose documents can import typst-common and
// assignment-template-html.typ. If typstCommonDir is nonempty, it is used instead
// of the built-in typst-common contents.
func NewRenderer(typstBin, cacheDir, typstCommonDir string) (*typst.Renderer, error) {
	typstCommon, err := fs.Sub(builtinTypstCommon, "typst-common")
	if err != nil {
		return nil, err
	}
	if typstCommonDir != "" {
		typstCommon = os.DirFS(typstCommonDir)
	}
	commonFiles, err := readTree(typstCommon)
	if err != nil {
		return nil, fmt.Errorf("reading typst-common: %w", err)
	}
	files := map[string][]byte{"assignment-template-html.typ": assignmentTemplateHTML}
	for name, b := range commonFiles {
		files["typst-common/"+name] = b
	}
	return typst.NewRenderer(typstBin, cacheDir, files)
}

// readTree reads every file in fsys, by path, skipping dot files and folders.
func readTree(fsys fs.FS) (map[string][]byte, error) {
	files := map[string][]byte{}
	err := fs.WalkDir(fsys, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if p != "." && strings.HasPrefix(d.Name(), ".") {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() {
			return nil
		}
		b, err := fs.ReadFile(fsys, p)
		if err != nil {
			return err
		}
		files[p] = b
		return nil
	})
	return files, err
}

// UseHTMLHeader replaces the header line of src with HTMLHeader. If no existing
// header line is found, HTMLHeader is inserted after the first line (the template
// import) instead.
func UseHTMLHeader(src string) string {
	src = strings.TrimPrefix(src, "\ufeff") // only valid at the very start
	lines := strings.Split(src, "\n")
	for i, l := range lines {
		if isHeaderLine(l) {
			lines[i] = HTMLHeader
			return strings.Join(lines, "\n")
		}
	}
	if strings.HasPrefix(lines[0], "#import") {
		lines[0] += "\n" + HTMLHeader
		return strings.Join(lines, "\n")
	}
	return HTMLHeader + "\n" + src
}

// CheckCompiles compiles a's statements, short texts and template to HTML, and
// returns one message per failure. The assignment's text may refer to the files
// in figures.
func CheckCompiles(ctx context.Context, r *typst.Renderer, a *db.Assignment, figures map[string][]byte) []string {
	var errs []string
	check := func(what, source string) {
		if _, err := r.RenderHTML(ctx, typst.Job{Source: source, Files: figures}); err != nil {
			errs = append(errs, fmt.Sprintf("%s: %s does not compile:\n%s", a.Key(), what, indent(err.Error())))
		}
	}
	for _, p := range a.Problems {
		check("problem "+p.ID, HTMLHeader+"\n\n"+p.Statement+"\n")
		if p.ShortStatement != "" {
			check("problem "+p.ID+": short", HTMLHeader+"\n\n"+p.ShortStatement+"\n")
		}
	}
	check("the generated template", UseHTMLHeader(Template(a)))
	return errs
}

func indent(s string) string {
	return "    " + strings.ReplaceAll(strings.TrimSpace(s), "\n", "\n    ")
}
