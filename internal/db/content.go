package db

import (
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// Courses lists the courses by ID. The ad-hoc pseudo-course is last, and is
// left out if it has no assignments.
func (d *DB) Courses() ([]*Course, error) {
	rows, err := d.conn.Query(`SELECT course_id, name, code, grader_prompt FROM courses
		WHERE course_id != ?1 OR EXISTS (SELECT 1 FROM assignments WHERE course_id = ?1)
		ORDER BY course_id = ?1, course_id`, AdhocID)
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
	assignments, err := d.queryAssignments("TRUE")
	if err != nil {
		return nil, fmt.Errorf("listing the assignments: %w", err)
	}
	return assignments, nil
}

// Assignments lists the assignments of a course by due date.
func (d *DB) Assignments(courseID string) ([]*Assignment, error) {
	assignments, err := d.queryAssignments("a.course_id = ?", courseID)
	if err != nil {
		return nil, fmt.Errorf("listing the assignments of %s: %w", courseID, err)
	}
	return assignments, nil
}

// Assignment returns an assignment, or (nil, nil) if it doesn't exist.
func (d *DB) Assignment(assignmentKey string) (*Assignment, error) {
	assignments, err := d.queryAssignments("a.assignment_id = ?", assignmentKey)
	if err != nil {
		return nil, fmt.Errorf("reading the assignment %s: %w", assignmentKey, err)
	}
	if len(assignments) == 0 {
		return nil, nil
	}
	return assignments[0], nil
}

// queryAssignments returns the assignments that match an SQL condition, with
// their courses and problems, by due date.
func (d *DB) queryAssignments(condition string, args ...any) ([]*Assignment, error) {
	// Use a single query: an assignment may be edited between separate ones.
	rows, err := d.conn.Query(`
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
	var current *Assignment // the one that the previous row belongs to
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
	files, err := d.queryFiles(`SELECT file_path, file_content FROM assignment_files
		WHERE assignment_id = ?`, assignmentKey)
	if err != nil {
		return nil, fmt.Errorf("reading the files of %s: %w", assignmentKey, err)
	}
	return files, nil
}

// queryFiles runs a query that selects the paths and contents of the files that
// belong to ownerID.
func (d *DB) queryFiles(query string, ownerID any) (map[string][]byte, error) {
	rows, err := d.conn.Query(query, ownerID)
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

// SaveAssignment adds an assignment to its course, which must exist, or
// replaces the one with its key. files are the figures that its statements
// use, by slash-separated path. Submissions and grades are kept.
func (d *DB) SaveAssignment(a *Assignment, files map[string][]byte) error {
	if err := validateAssignment(a); err != nil {
		return err
	}
	key := a.Key()
	err := inTx(d.conn, func(tx *sql.Tx) error {
		// Update an existing row in place, since submissions refer to it.
		if _, err := tx.Exec(`INSERT INTO assignments
			(assignment_id, course_id, title, short_title, due, num, code, grading_notes) VALUES (?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT DO UPDATE SET title = excluded.title, short_title = excluded.short_title, due = excluded.due,
				num = excluded.num, code = excluded.code, grading_notes = excluded.grading_notes`,
			key, a.Course.ID, a.Title, a.ShortTitle, formatTime(a.Due), a.Num, a.Code, a.GradingNotes); err != nil {
			return err
		}
		if _, err := tx.Exec(`DELETE FROM problems WHERE assignment_id = ?`, key); err != nil {
			return err
		}
		for i, p := range a.Problems {
			if _, err := tx.Exec(`INSERT INTO problems
				(assignment_id, problem_id, position, points, bonus, statement, short_statement, grading_notes)
				VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
				key, p.ID, i, p.Points, p.Bonus, p.Statement, p.ShortStatement, p.GradingNotes); err != nil {
				return fmt.Errorf("problem %s: %w", p.ID, err)
			}
		}
		if _, err := tx.Exec(`DELETE FROM assignment_files WHERE assignment_id = ?`, key); err != nil {
			return err
		}
		return insertFiles(tx, `INSERT INTO assignment_files (assignment_id, file_path, file_content) VALUES (?, ?, ?)`, key, files)
	})
	if err != nil {
		return fmt.Errorf("saving the assignment %s: %w", key, err)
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

// validateCourse returns an error joining everything that is wrong with a
// course.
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

// validateAssignment returns an error joining everything that is wrong with an
// assignment.
func validateAssignment(a *Assignment) error {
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
