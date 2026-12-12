// Package typsthtml compiles Typst to HTML fragments with `typst compile
// --format html`. Jobs are plain data (a source and its files); each is
// compiled in a throwaway workdir, and outputs are cached by content hash.
package typsthtml

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"
)

// Renderer runs typst.
type Renderer struct {
	bin        string
	shared     map[string][]byte // files every job sees
	sharedHash string
	cacheDir   string
	version    string
	sem        chan struct{} // limits concurrent compiles

	mu    sync.Mutex
	style string // Typst's MathML CSS, from the latest compile
}

// NewRenderer checks that bin runs. Every job also sees the shared files
// (slash-separated paths), which jobs can't replace. cacheDir holds
// rendered fragments and temporary workdirs.
func NewRenderer(bin, cacheDir string, shared map[string][]byte) (*Renderer, error) {
	out, err := exec.Command(bin, "--version").Output()
	if err != nil {
		return nil, fmt.Errorf("could not run %q: %v; is typst installed?", bin, err)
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
		bin: bin, cacheDir: cacheDir,
		shared: shared, sharedHash: hashFiles(shared),
		version: strings.TrimSpace(string(out)),
		sem:     make(chan struct{}, max(2, runtime.NumCPU())),
	}
	if b, err := os.ReadFile(r.stylePath()); err == nil {
		r.style = string(b)
	}
	return r, nil
}

// Version is `typst --version`.
func (r *Renderer) Version() string { return r.version }

// Style is the CSS Typst puts in <head> (MathML layout rules).
func (r *Renderer) Style() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.style
}

func (r *Renderer) stylePath() string { return filepath.Join(r.cacheDir, "style.css") }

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
	key := r.cacheKey(j)
	cachePath := filepath.Join(r.cacheDir, key[:2], key+".html")
	if b, err := os.ReadFile(cachePath); err == nil {
		return string(b), nil
	}

	r.sem <- struct{}{}
	defer func() { <-r.sem }()
	out, err := r.compile(ctx, j)
	if err != nil {
		return "", err
	}
	style, body := splitHTML(out)
	r.saveStyle(style)
	os.MkdirAll(filepath.Dir(cachePath), 0o755)
	os.WriteFile(cachePath, []byte(body), 0o644)
	return body, nil
}

// compile runs typst in a fresh workdir and returns the HTML document.
func (r *Renderer) compile(ctx context.Context, j Job) (string, error) {
	work, err := os.MkdirTemp(r.cacheDir, "work-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(work)
	// The job's files can't replace main.typ or the shared files.
	files := map[string][]byte{}
	maps.Copy(files, j.Files)
	maps.Copy(files, r.shared)
	files["main.typ"] = []byte(j.Source)
	if err := writeFiles(work, files); err != nil {
		return "", err
	}

	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, r.bin, "compile", "--root", work, "--features", "html", "--format", "html",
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

func (r *Renderer) saveStyle(style string) {
	if style == "" {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.style != style {
		r.style = style
		os.WriteFile(r.stylePath(), []byte(style), 0o644)
	}
}

var (
	styleRe = regexp.MustCompile(`(?s)<style>(.*?)</style>`)
	bodyRe  = regexp.MustCompile(`(?s)<body>(.*)</body>`)
)

// splitHTML returns the <head> styles and the <body> contents of a document.
func splitHTML(doc string) (style, body string) {
	head, _, _ := strings.Cut(doc, "<body>")
	for _, m := range styleRe.FindAllStringSubmatch(head, -1) {
		style += m[1] + "\n"
	}
	if m := bodyRe.FindStringSubmatch(doc); m != nil {
		body = m[1]
	}
	return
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

// cacheKey hashes everything that affects a compile's output.
func (r *Renderer) cacheKey(j Job) string {
	h := sha256.New()
	fmt.Fprintf(h, "%s\x00%s\x00%s\x00%s", r.version, r.sharedHash, j.Source, hashFiles(j.Files))
	return hex.EncodeToString(h.Sum(nil))
}

// hashFiles hashes a file set's paths and contents.
func hashFiles(files map[string][]byte) string {
	h := sha256.New()
	for _, name := range slices.Sorted(maps.Keys(files)) {
		fmt.Fprintf(h, "%s\x00%d\x00", name, len(files[name]))
		h.Write(files[name])
	}
	return hex.EncodeToString(h.Sum(nil))
}

// ReadTree reads every file in fsys, by path, skipping dot files and folders.
func ReadTree(fsys fs.FS) (map[string][]byte, error) {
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

// writeFiles writes files (slash-separated relative paths) under dir.
func writeFiles(dir string, files map[string][]byte) error {
	for name, data := range files {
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
