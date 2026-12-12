package db

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"

	"github.com/jo3-l/lonemark/internal/tomlx"
)

// CreateContentDir makes whatever is missing of the content directory's skeleton at
// dir, with graderPrompt as the global grader prompt, and returns the paths it
// made. It never changes what's there.
func CreateContentDir(dir, graderPrompt string) ([]string, error) {
	var created []string
	for _, d := range []string{dir, filepath.Join(dir, "courses"), filepath.Join(dir, "adhoc")} {
		if _, err := os.Stat(d); err == nil {
			continue
		}
		if err := os.MkdirAll(d, 0o700); err != nil {
			return created, err
		}
		created = append(created, d)
	}
	path := filepath.Join(dir, "grader.md")
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if errors.Is(err, fs.ErrExist) {
		return created, nil
	}
	if err != nil {
		return created, err
	}
	_, err = f.WriteString(graderPrompt)
	if err := errors.Join(err, f.Close()); err != nil {
		return created, err
	}
	return append(created, path), nil
}

// OnContentChange registers f to run after every reload of the content, with the
// errors of that reload (nil if it was valid). f runs while the database is
// locked, so it must not call the database.
func (d *DB) OnContentChange(f func(err error)) { d.onContentChange = f }

// Content returns the current content (nil if it never loaded) and the
// errors of the latest load. The content directory is reloaded when its
// files change; while it is invalid, the last good content is kept.
func (d *DB) Content() (*Content, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	fingerprint := fingerprintDir(d.contentDir)
	if fingerprint == d.contentFingerprint && d.content != nil {
		return d.content, d.contentErr
	}
	d.contentFingerprint = fingerprint
	c, err := LoadContent(d.contentDir)
	if err == nil || d.content == nil {
		d.content = c
	}
	d.contentErr = err
	if d.onContentChange != nil {
		d.onContentChange(err)
	}
	return d.content, d.contentErr
}

// fingerprintDir summarizes a directory's files (paths, sizes, mtimes), so a
// reload is needed only when it changes.
func fingerprintDir(dir string) string {
	var b strings.Builder
	filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() && p != dir && strings.HasPrefix(d.Name(), ".") {
			return filepath.SkipDir
		}
		if info, err := d.Info(); err == nil && !d.IsDir() {
			fmt.Fprintf(&b, "%s %d %d\n", p, info.Size(), info.ModTime().UnixNano())
		}
		return nil
	})
	return b.String()
}

// contentErrors collects content errors, each prefixed with its file.
type contentErrors []error

func (e contentErrors) Error() string { return errors.Join(e...).Error() }

func (e contentErrors) Unwrap() []error { return e }

func (e *contentErrors) add(path, format string, args ...any) {
	*e = append(*e, errors.New(path+": "+fmt.Sprintf(format, args...)))
}

// LoadContent reads and validates the content directory. Invalid courses and
// assignments are left out and reported in the returned error, which
// unwraps to one error for each; the content is nil only if dir can't be
// resolved.
func LoadContent(dir string) (*Content, error) {
	dir, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	var errs contentErrors
	prompt := loadGraderPrompt(filepath.Join(dir, "grader.md"), &errs)
	c := NewContent(prompt, loadCourses(dir, prompt, &errs))
	if len(errs) > 0 {
		return c, errs
	}
	return c, nil
}

func loadGraderPrompt(path string, errs *contentErrors) string {
	prompt, err := os.ReadFile(path)
	if err != nil {
		errs.add(path, "missing; it holds the default grader prompt")
	}
	return string(prompt)
}

// loadCourses loads the courses in the content directory dir.
func loadCourses(dir, defaultGraderPrompt string, errs *contentErrors) []*Course {
	var out []*Course
	entries, _ := os.ReadDir(filepath.Join(dir, "courses"))
	for _, e := range entries {
		if !e.IsDir() || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		if co := loadCourse(filepath.Join(dir, "courses", e.Name()), defaultGraderPrompt, errs); co != nil {
			out = append(out, co)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })

	adhoc := &Course{ID: AdhocID, Name: "Ad hoc", GraderPrompt: defaultGraderPrompt}
	loadAssignments(adhoc, filepath.Join(dir, "adhoc"), errs)
	if len(adhoc.Assignments) > 0 {
		out = append(out, adhoc)
	}
	return out
}

// loadCourse returns nil (and adds errors) if the course itself is invalid.
// Its invalid assignments are only left out.
func loadCourse(dir, defaultGraderPrompt string, errs *contentErrors) *Course {
	id := filepath.Base(dir)
	switch {
	case id == AdhocID:
		errs.add(dir, "the course id %q is reserved", AdhocID)
		return nil
	case !idRe.MatchString(id):
		errs.add(dir, "course directory names must match %s", idRe)
		return nil
	}
	co := &Course{ID: id, GraderPrompt: defaultGraderPrompt}
	path := filepath.Join(dir, "course.toml")
	if err := tomlx.DecodeFileStrict(path, co); err != nil {
		*errs = append(*errs, err)
		return nil
	}
	if co.Name == "" {
		errs.add(path, "name is required")
		return nil
	}
	if b, err := os.ReadFile(filepath.Join(dir, "grader.md")); err == nil {
		co.GraderPrompt = string(b)
	}
	loadAssignments(co, dir, errs)
	return co
}

func loadAssignments(co *Course, dir string, errs *contentErrors) {
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		adir := filepath.Join(dir, e.Name())
		if _, err := os.Stat(filepath.Join(adir, "assignment.toml")); err != nil || !e.IsDir() {
			continue
		}
		if a := loadAssignment(co, adir, errs); a != nil {
			co.Assignments = append(co.Assignments, a)
		}
	}
	sort.Slice(co.Assignments, func(i, j int) bool {
		ai, aj := co.Assignments[i], co.Assignments[j]
		if !ai.Due.Equal(aj.Due) {
			return ai.Due.Before(aj.Due)
		}
		return ai.ID < aj.ID
	})
}

// loadAssignment returns nil (and adds errors) if the assignment is invalid, so
// that it isn't served.
func loadAssignment(co *Course, dir string, errs *contentErrors) *Assignment {
	path := filepath.Join(dir, "assignment.toml")
	if !idRe.MatchString(filepath.Base(dir)) {
		errs.add(dir, "assignment directory names must match %s", idRe)
		return nil
	}
	a := &Assignment{ID: filepath.Base(dir), Course: co, Code: co.Code}
	if err := tomlx.DecodeFileStrict(path, a); err != nil {
		*errs = append(*errs, err)
		return nil
	}
	problems := validateAssignment(a)
	files, err := readFiles(dir)
	if err != nil {
		problems = append(problems, err.Error())
	}
	a.Files = files
	for _, p := range problems {
		errs.add(path, "%s", p)
	}
	if len(problems) > 0 {
		return nil
	}
	return a
}

var (
	idRe        = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]*$`)
	problemIDRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9().\-]*$`)
)

// validateAssignment returns what is wrong with a decoded assignment.
func validateAssignment(a *Assignment) []string {
	var errs []string
	add := func(format string, args ...any) { errs = append(errs, fmt.Sprintf(format, args...)) }
	if a.Title == "" {
		add("title is required")
	}
	if a.Due.IsZero() {
		add("due is required (a TOML datetime with offset, e.g. 2026-12-20T23:59:00-05:00)")
	}
	switch a.Num.(type) {
	case nil, int64, string:
	default:
		add("num must be an integer or a string")
	}
	if len(a.Problems) == 0 {
		add("at least one [[problems]] entry is required")
	} else if !slices.ContainsFunc(a.Problems, func(p Problem) bool { return !p.Bonus }) {
		add("at least one problem must not be a bonus")
	}
	seen := map[string]bool{}
	for i, p := range a.Problems {
		where := fmt.Sprintf("problem %d", i+1)
		if p.ID != "" {
			where = fmt.Sprintf("problem %q", p.ID)
		}
		if !problemIDRe.MatchString(p.ID) {
			add("%s: id must be non-empty and use only letters, digits, '.', '-', '(' and ')' (e.g. \"2(a)\")", where)
		}
		if seen[p.ID] {
			add("%s: duplicate id", where)
		}
		seen[p.ID] = true
		if p.Points <= 0 || p.Points*2 != float64(int(p.Points*2)) {
			add("%s: points must be positive, in half points", where)
		}
		if strings.TrimSpace(p.Statement) == "" {
			add("%s: statement is required", where)
		}
		if p.ShortStatement != "" && strings.TrimSpace(p.ShortStatement) == "" {
			add("%s: short is blank; leave it out to show the statement", where)
		}
		if !bracketsBalanced(p.Statement) {
			add("%s: statement has unbalanced [ ] brackets", where)
		}
	}
	return errs
}

// bracketsBalanced is a rough check that a statement can be wrapped in [ ].
func bracketsBalanced(s string) bool {
	depth := 0
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '\\':
			i++
		case '[':
			depth++
		case ']':
			depth--
		}
	}
	return depth == 0
}

// readFiles reads every file under dir except assignment.toml and dot
// files.
func readFiles(dir string) (map[string][]byte, error) {
	files := map[string][]byte{}
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		switch {
		case err != nil:
			return err
		case p != dir && strings.HasPrefix(d.Name(), "."):
			if d.IsDir() {
				return filepath.SkipDir
			}
		case !d.IsDir() && d.Name() != "assignment.toml":
			b, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			rel, _ := filepath.Rel(dir, p)
			files[filepath.ToSlash(rel)] = b
		}
		return nil
	})
	return files, err
}
