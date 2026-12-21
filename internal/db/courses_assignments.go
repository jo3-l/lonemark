package db

import (
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"regexp"
	"slices"
	"strings"
)

// AdhocPolicy controls when Courses includes the ad-hoc pseudo-course.
type AdhocPolicy int

const (
	IncludeAdhocAlways     AdhocPolicy = iota
	IncludeAdhocIfNonempty             // only if it has assignments
)

// Courses lists the courses by ID, with the ad-hoc pseudo-course last.
func (d *DB) Courses(adhocPolicy AdhocPolicy) ([]*Course, error) {
	rows, err := d.conn.Query(`SELECT course_id, name, code, grader_prompt FROM courses
		WHERE course_id != ?1 OR ?2 OR EXISTS (SELECT 1 FROM assignments WHERE course_id = ?1)
		ORDER BY course_id = ?1, course_id`, AdhocID, adhocPolicy == IncludeAdhocAlways)
	if err != nil {
		return nil, fmt.Errorf("listing the courses: %w", err)
	}
	defer rows.Close()
	var out []*Course
	for rows.Next() {
		co := &Course{}
		if err := rows.Scan(&co.ID, &co.Name, &co.Code, &co.GraderPrompt); err != nil {
			return nil, fmt.Errorf("listing the courses: %w", err)
		}
		out = append(out, co)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("listing the courses: %w", err)
	}
	return out, nil
}

// Course returns a course, or (nil, nil) if it doesn't exist.
func (d *DB) Course(id string) (*Course, error) {
	co := &Course{}
	err := d.conn.QueryRow(`SELECT course_id, name, code, grader_prompt FROM courses WHERE course_id = ?`, id).
		Scan(&co.ID, &co.Name, &co.Code, &co.GraderPrompt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("reading the course %s: %w", id, err)
	}
	return co, nil
}

// AllAssignments lists the assignments of every course by due date.
func (d *DB) AllAssignments() ([]*Assignment, error) {
	assignments, err := queryAssignments(d.conn, "TRUE")
	if err != nil {
		return nil, fmt.Errorf("listing the assignments: %w", err)
	}
	return assignments, nil
}

// Assignments lists the assignments of a course by due date.
func (d *DB) Assignments(courseID string) ([]*Assignment, error) {
	assignments, err := queryAssignments(d.conn, "a.course_id = ?", courseID)
	if err != nil {
		return nil, fmt.Errorf("listing the assignments of %s: %w", courseID, err)
	}
	return assignments, nil
}

// Assignment returns an assignment, or (nil, nil) if it doesn't exist.
func (d *DB) Assignment(assignmentKey string) (*Assignment, error) {
	assignments, err := queryAssignments(d.conn, "a.assignment_id = ?", assignmentKey)
	if err != nil {
		return nil, fmt.Errorf("reading the assignment %s: %w", assignmentKey, err)
	}
	if len(assignments) == 0 {
		return nil, nil
	}
	return assignments[0], nil
}

// querier is a *sql.DB or a *sql.Tx.
type querier interface {
	Query(query string, args ...any) (*sql.Rows, error)
	QueryRow(query string, args ...any) *sql.Row
}

// queryAssignments returns the assignments that match an SQL condition, with
// their courses and problems, by due date.
func queryAssignments(q querier, condition string, args ...any) ([]*Assignment, error) {
	// Use a single query: an assignment may be edited between separate ones.
	rows, err := q.Query(`
		SELECT a.assignment_id, a.title, a.short_title, a.due, a.num, a.code, a.grading_notes,
			c.course_id, c.name, c.code, c.grader_prompt,
			p.problem_id, p.points, p.bonus, p.statement, p.short_statement, p.grading_notes
		FROM assignments a
		JOIN courses c USING (course_id)
		JOIN problems p USING (assignment_id)
		WHERE `+condition+` ORDER BY a.due, a.assignment_id, p.position`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	// There is a row for each problem, and an assignment's rows are consecutive.
	var out []*Assignment
	var current *Assignment // the assignment that the previous row belongs to
	for rows.Next() {
		var (
			a        Assignment
			co       Course
			p        Problem
			key, due string
		)
		if err := rows.Scan(&key, &a.Title, &a.ShortTitle, &due, &a.Num, &a.Code, &a.GradingNotes,
			&co.ID, &co.Name, &co.Code, &co.GraderPrompt,
			&p.ID, &p.Points, &p.Bonus, &p.Statement, &p.ShortStatement, &p.GradingNotes); err != nil {
			return nil, err
		}
		if current == nil || current.Key() != key {
			a.ID, a.Course = strings.TrimPrefix(key, co.ID+"/"), &co
			if a.Due, err = parseTime(due); err != nil {
				return nil, err
			}
			current = &a
			out = append(out, current)
		}
		current.Problems = append(current.Problems, p)
	}
	return out, rows.Err()
}

// AssignmentFiles returns the figures that an assignment's statements use, by
// slash-separated path.
func (d *DB) AssignmentFiles(assignmentKey string) (map[string][]byte, error) {
	files, err := queryAssignmentFiles(d.conn, assignmentKey)
	if err != nil {
		return nil, fmt.Errorf("reading the files of %s: %w", assignmentKey, err)
	}
	return files, nil
}

func queryAssignmentFiles(q querier, assignmentKey string) (map[string][]byte, error) {
	return queryFiles(q, `SELECT file_path, file_content FROM assignment_files WHERE assignment_id = ?`, assignmentKey)
}

// queryFiles runs a query that selects the paths and contents of the files that
// belong to ownerID.
func queryFiles(q querier, query string, ownerID any) (map[string][]byte, error) {
	rows, err := q.Query(query, ownerID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	files := map[string][]byte{}
	for rows.Next() {
		var path string
		var content []byte
		if err := rows.Scan(&path, &content); err != nil {
			return nil, err
		}
		files[path] = content
	}
	return files, rows.Err()
}

// SaveCourse adds a course, or replaces the one with its ID. Its assignments
// are kept.
func (d *DB) SaveCourse(co *Course) error {
	if err := validateCourse(co); err != nil {
		return err
	}
	_, err := d.conn.Exec(`INSERT INTO courses (course_id, name, code, grader_prompt) VALUES (?, ?, ?, ?)
		ON CONFLICT DO UPDATE SET name = excluded.name, code = excluded.code, grader_prompt = excluded.grader_prompt`,
		co.ID, co.Name, co.Code, co.GraderPrompt)
	if err != nil {
		return fmt.Errorf("saving the course %s: %w", co.ID, err)
	}
	return nil
}

// DeleteCourse deletes a course. It returns an error if the course has
// assignments.
func (d *DB) DeleteCourse(id string) error {
	err := inTx(d.conn, func(tx *sql.Tx) error {
		if id == AdhocID {
			return errors.New("it's built in")
		}
		hasAssignments, err := exists(tx, `SELECT 1 FROM assignments WHERE course_id = ?`, id)
		if err != nil {
			return err
		}
		if hasAssignments {
			return errors.New("it has assignments")
		}
		return deleteOne(tx, `DELETE FROM courses WHERE course_id = ?`, id)
	})
	if err != nil {
		return fmt.Errorf("deleting the course %s: %w", id, err)
	}
	return nil
}

// insertFiles runs a statement that inserts an owner's ID, a path and a
// content, for each of files.
func insertFiles(tx *sql.Tx, statement string, ownerID any, files map[string][]byte) error {
	for path, content := range files {
		if content == nil {
			content = []byte{} // an empty file, not NULL
		}
		if _, err := tx.Exec(statement, ownerID, path, content); err != nil {
			return fmt.Errorf("%s: %w", path, err)
		}
	}
	return nil
}

var (
	idRe        = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]*$`)
	problemIDRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9().\-]*$`)
)

func validateCourse(co *Course) error {
	var errs []error
	add := func(format string, args ...any) {
		errs = append(errs, fmt.Errorf("course %q: "+format, append([]any{co.ID}, args...)...))
	}
	if co.ID == AdhocID {
		add("this id is reserved")
	}
	if !idRe.MatchString(co.ID) {
		add("the id must match %s", idRe)
	}
	if co.Name == "" {
		add("name is required")
	}
	return errors.Join(errs...)
}

func validateAssignment(a *Assignment, files map[string][]byte) error {
	var errs []error
	add := func(format string, args ...any) {
		errs = append(errs, fmt.Errorf("assignment %q: "+format, append([]any{a.Key()}, args...)...))
	}
	if !idRe.MatchString(a.ID) {
		add("the id must match %s", idRe)
	}
	if a.Title == "" {
		add("title is required")
	}
	if a.Due.IsZero() {
		add("due is required")
	}
	switch a.Num.(type) {
	case nil, int64, string:
	default:
		add("num must be an integer or a string")
	}
	if len(a.Problems) == 0 {
		add("at least one problem is required")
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
	for path := range files {
		// Figures are written to disk under their paths to compile the statements.
		if !fs.ValidPath(path) || path == "." {
			add("figure %q: the path must be relative, without \"..\"", path)
		}
	}
	return errors.Join(errs...)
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
