// Package assignmenttypst generates the Typst template that students fill in for
// an assignment, extracts their answers from it, sets up its HTML rendering, and
// highlights quotes in answers.
package assignmenttypst

import (
	"context"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/jo3-l/lonemark/internal/db"
	"github.com/jo3-l/lonemark/internal/typst"
)

// htmlHeader begins a document made of snippets (see RenderSnippets).
const htmlHeader = importLines + "\n#show: assignment"

//go:embed assignment-template-html.typ
var assignmentTemplateHTML []byte

// builtinTypstCommon has the built-in typst-common folder. Update it with
// "just sync-typst-common".
//
//go:embed typst-common
var builtinTypstCommon embed.FS

// NewRenderer returns a renderer whose documents can import typst-common, with the
// paged assignment template replaced with one suitable for HTML rendering. If
// typstCommonDir is nonempty, it is used instead of the built-in typst-common
// contents.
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
	files := map[string][]byte{}
	for name, b := range commonFiles {
		files["typst-common/"+name] = b
	}
	// The HTML version imports the original under its new name.
	files["typst-common/assignment-template-paged.typ"] = files["typst-common/assignment-template.typ"]
	files["typst-common/assignment-template.typ"] = assignmentTemplateHTML
	return typst.NewRenderer(typstBin, cacheDir, files)
}

// CopyTypstCommon copies the built-in typst-common folder into dir, so that documents
// in dir can import it. It does nothing if dir already has one.
func CopyTypstCommon(dir string) error {
	_, err := os.Stat(filepath.Join(dir, "typst-common"))
	if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return os.CopyFS(dir, builtinTypstCommon)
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

// RenderSnippets renders pieces of Typst that aren't part of a filled-in template,
// such as problem statements and feedback. They may use the images in files.
func RenderSnippets(ctx context.Context, r *typst.Renderer, snippets []string, files map[string][]byte) []typst.RenderedPart {
	return r.RenderHTMLParts(ctx, htmlHeader, snippets, files)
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
		check("problem "+p.ID, htmlHeader+"\n\n"+p.Statement+"\n")
		if p.ShortStatement != "" {
			check("problem "+p.ID+": short", htmlHeader+"\n\n"+p.ShortStatement+"\n")
		}
	}
	check("the generated template", Template(a))
	return errs
}

func indent(s string) string {
	return "    " + strings.ReplaceAll(strings.TrimSpace(s), "\n", "\n    ")
}
