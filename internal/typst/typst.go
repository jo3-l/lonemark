// Package typst compiles Typst to HTML fragments with `typst compile
// --format html`, and caches them on disk.
package typst

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"
)

// Renderer runs typst.
type Renderer struct {
	typstBin        string
	compilerVersion string
	mathCSS         string
	sharedFiles     map[string][]byte // files every job sees
	cacheDir        string
	sem             chan struct{} // limits concurrent compiles
}

// NewRenderer checks that typstBin works. Every job also sees sharedFiles
// (by slash-separated path), which jobs can't replace. cacheDir holds
// rendered fragments and temporary workdirs.
func NewRenderer(typstBin, cacheDir string, sharedFiles map[string][]byte) (*Renderer, error) {
	version, err := exec.Command(typstBin, "--version").Output()
	if err != nil {
		return nil, fmt.Errorf("could not run %q: %v; is typst installed?", typstBin, err)
	}
	// Absolute, since typst runs inside the workdir and is given paths
	// under cacheDir.
	cacheDir, err = filepath.Abs(cacheDir)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(cacheDir, 0o755); err != nil {
		return nil, err
	}
	r := &Renderer{
		typstBin:        typstBin,
		compilerVersion: strings.TrimSpace(string(version)),
		sharedFiles:     sharedFiles,
		cacheDir:        cacheDir,
		sem:             make(chan struct{}, max(2, runtime.NumCPU())),
	}
	r.mathCSS, err = r.compileMathCSS()
	if err != nil {
		return nil, fmt.Errorf("getting Typst's math CSS: %w", err)
	}
	return r, nil
}

// compileMathCSS returns the CSS that Typst puts in the <head> of documents
// with math.
func (r *Renderer) compileMathCSS() (string, error) {
	// As of Typst 0.15, all documents with math get the same CSS, so any
	// formula will do.
	doc, err := r.compile(context.Background(), map[string][]byte{"main.typ": []byte("$x$")})
	if err != nil {
		return "", err
	}
	_, rest, _ := strings.Cut(doc, "<style>")
	css, _, ok := strings.Cut(rest, "</style>")
	if !ok {
		return "", errors.New("typst's HTML has no <style>")
	}
	return css, nil
}

// TypstVersion is the output of `typst --version`.
func (r *Renderer) TypstVersion() string { return r.compilerVersion }

// MathCSS is the CSS that pages need to lay out the math in rendered fragments.
func (r *Renderer) MathCSS() string { return r.mathCSS }

// Job is one document to compile.
type Job struct {
	Source string            // full Typst source, compiled as main.typ
	Files  map[string][]byte // files it can read (figures, images), by slash-separated path
}

// CompileError is Typst's diagnostic output for a failed compile.
type CompileError struct{ Msg string }

func (e *CompileError) Error() string { return e.Msg }

// RenderHTML compiles one job and returns the contents of the HTML <body>.
func (r *Renderer) RenderHTML(ctx context.Context, j Job) (string, error) {
	// The job's files can't replace main.typ or the shared files.
	files := map[string][]byte{}
	maps.Copy(files, j.Files)
	maps.Copy(files, r.sharedFiles)
	files["main.typ"] = []byte(j.Source)

	key := r.cacheKey(files)
	cachePath := filepath.Join(r.cacheDir, key[:2], key+".html")
	if b, err := os.ReadFile(cachePath); err == nil {
		return string(b), nil
	}

	r.sem <- struct{}{}
	defer func() { <-r.sem }()
	out, err := r.compile(ctx, files)
	if err != nil {
		return "", err
	}
	_, rest, _ := strings.Cut(out, "<body>")
	body, _, _ := strings.Cut(rest, "</body>")
	// If caching fails, the next render compiles again.
	os.MkdirAll(filepath.Dir(cachePath), 0o755)
	os.WriteFile(cachePath, []byte(body), 0o644)
	return body, nil
}

// compile runs typst on main.typ in a fresh workdir with the given files, and
// returns the HTML document. If main.typ doesn't compile, the error is a
// *CompileError.
func (r *Renderer) compile(ctx context.Context, files map[string][]byte) (string, error) {
	work, err := os.MkdirTemp(r.cacheDir, "work-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(work)
	if err := writeFiles(work, files); err != nil {
		return "", err
	}

	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, r.typstBin, "compile", "--root", work, "--features", "html", "--format", "html",
		"--diagnostic-format", "short", "main.typ", "out.html")
	cmd.Dir = work
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		if msg := errorLines(stderr.String(), work); msg != "" {
			return "", &CompileError{Msg: msg}
		}
		return "", err
	}
	out, err := os.ReadFile(filepath.Join(work, "out.html"))
	return string(out), err
}

// errorLines keeps the error lines of typst's short diagnostics, with the
// workdir removed from paths.
func errorLines(stderr, work string) string {
	var out []string
	for line := range strings.SplitSeq(stderr, "\n") {
		if strings.Contains(line, "error:") {
			out = append(out, strings.ReplaceAll(line, work+string(filepath.Separator), ""))
		}
	}
	return strings.Join(out, "\n")
}

// cacheKey hashes everything that affects the output of compiling files.
func (r *Renderer) cacheKey(files map[string][]byte) string {
	h := sha256.New()
	fmt.Fprintf(h, "%s\x00", r.compilerVersion)
	for _, name := range slices.Sorted(maps.Keys(files)) {
		fmt.Fprintf(h, "%s\x00%d\x00", name, len(files[name]))
		h.Write(files[name])
	}
	return hex.EncodeToString(h.Sum(nil))
}

// writeFiles writes files (slash-separated relative paths) under dir. It returns
// an error if a path leads outside dir.
func writeFiles(dir string, files map[string][]byte) error {
	for name, data := range files {
		if !filepath.IsLocal(filepath.FromSlash(name)) {
			return fmt.Errorf("the file path %q must be relative, without \"..\"", name)
		}
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(p, data, 0o644); err != nil {
			return err
		}
	}
	return nil
}

// ImageExts are the file extensions of the image formats that Typst reads.
var ImageExts = []string{".png", ".jpg", ".jpeg", ".gif", ".svg", ".webp"}

// IsImageName reports whether a file name has one of ImageExts, in any case.
func IsImageName(name string) bool {
	return slices.Contains(ImageExts, strings.ToLower(path.Ext(name)))
}
