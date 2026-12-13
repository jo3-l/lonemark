package db

import (
	"database/sql"
	"errors"
	"fmt"
	"maps"
	"slices"
	"time"
)

// CreateAssignment adds an assignment to its course. The assignment questions may
// include figures from the filesystem files, keyed by slash-separated path. An
// error is returned if the course does not exist or if the assignment is due
// before now.
func (d *DB) CreateAssignment(a *Assignment, files map[string][]byte, now time.Time) error {
	if err := validateAssignment(a, files); err != nil {
		return err
	}
	key := a.Key()
	if a.Due.Before(now) {
		return fmt.Errorf("assignment %q: the due date is in the past", key)
	}
	err := inTx(d.conn, func(tx *sql.Tx) error {
		courseExists, err := exists(tx, `SELECT 1 FROM courses WHERE course_id = ?`, a.Course.ID)
		if err != nil {
			return err
		}
		if !courseExists {
			return fmt.Errorf("there is no course %q", a.Course.ID)
		}
		taken, err := exists(tx, `SELECT 1 FROM assignments WHERE assignment_id = ?`, key)
		if err != nil {
			return err
		}
		if taken {
			return errors.New("it already exists")
		}
		_, err = tx.Exec(`INSERT INTO assignments
			(assignment_id, course_id, title, short_title, due, num, code, grading_notes) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
			key, a.Course.ID, a.Title, a.ShortTitle, formatTime(a.Due), a.Num, a.Code, a.GradingNotes)
		if err != nil {
			return err
		}
		return upsertProblemsAndFiles(tx, a, files)
	})
	if err != nil {
		return fmt.Errorf("creating the assignment %s: %w", key, err)
	}
	return nil
}

// UpdateAssignment changes an assignment with edit, which is given the current
// version and its figures to modify. edit can't change the assignment's ID or
// course, and must not use the database, which is locked while it runs.
//
// The due date can't be moved to before now, and can't be changed once grading has
// started.
func (d *DB) UpdateAssignment(assignmentKey string, edit func(a *Assignment, files map[string][]byte) error, now time.Time) error {
	// Everything is in one transaction, so that no other edit is overwritten and no
	// grading starts between checking the edit and saving it.
	err := inTx(d.conn, func(tx *sql.Tx) error {
		matches, err := queryAssignments(tx, "a.assignment_id = ?", assignmentKey)
		if err != nil {
			return err
		}
		if len(matches) == 0 {
			return errors.New("it doesn't exist")
		}
		old := matches[0]
		oldFiles, err := queryAssignmentFiles(tx, assignmentKey)
		if err != nil {
			return err
		}

		// 1. Check that the edit is valid.

		edited, files := *old, maps.Clone(oldFiles)
		edited.Problems = slices.Clone(old.Problems)
		if err := edit(&edited, files); err != nil {
			return err
		}
		if edited.Key() != assignmentKey {
			return errors.New("the id and course can't be changed")
		}
		if err := validateAssignment(&edited, files); err != nil {
			return err
		}

		if !edited.Due.Equal(old.Due) {
			gradingStarted, err := exists(tx, `SELECT 1 FROM assignment_grading_state WHERE assignment_id = ?`, assignmentKey)
			if err != nil {
				return err
			}
			if gradingStarted {
				return errors.New("the due date can't be changed, since grading has started")
			}
			if edited.Due.Before(now) {
				return errors.New("the new due date is in the past")
			}
		}

		// 2. Apply the edit.
		return writeEdit(tx, old, &edited, oldFiles, files)
	})
	if err != nil {
		return fmt.Errorf("updating the assignment %s: %w", assignmentKey, err)
	}
	return nil
}

// writeEdit updates the stored assignment old, with the figures oldFiles, to
// edited and editedFiles.
func writeEdit(tx *sql.Tx, old, edited *Assignment, oldFiles, editedFiles map[string][]byte) error {
	key := old.Key()
	_, err := tx.Exec(`UPDATE assignments
		SET title = ?, short_title = ?, due = ?, num = ?, code = ?, grading_notes = ? WHERE assignment_id = ?`,
		edited.Title, edited.ShortTitle, formatTime(edited.Due), edited.Num, edited.Code, edited.GradingNotes, key)
	if err != nil {
		return err
	}
	editedProblems := problemsByID(edited)
	for _, p := range old.Problems {
		if _, kept := editedProblems[p.ID]; kept {
			continue
		}
		_, err := tx.Exec(`DELETE FROM problems WHERE assignment_id = ? AND problem_id = ?`, key, p.ID)
		if err != nil {
			return fmt.Errorf("problem %s: %w", p.ID, err)
		}
	}
	for path := range oldFiles {
		if _, kept := editedFiles[path]; kept {
			continue
		}
		_, err := tx.Exec(`DELETE FROM assignment_files WHERE assignment_id = ? AND file_path = ?`, key, path)
		if err != nil {
			return fmt.Errorf("%s: %w", path, err)
		}
	}
	return upsertProblemsAndFiles(tx, edited, editedFiles)
}

// DeleteAssignment deletes an assignment. It returns an error if anything was
// submitted to it.
func (d *DB) DeleteAssignment(assignmentKey string) error {
	err := inTx(d.conn, func(tx *sql.Tx) error {
		submitted, err := exists(tx, `SELECT 1 FROM submissions WHERE assignment_id = ?`, assignmentKey)
		if err != nil {
			return err
		}
		if submitted {
			return errors.New("it has submissions")
		}
		// If the deadline passed, it was graded as missed.
		if _, err := tx.Exec(`DELETE FROM assignment_grading_state WHERE assignment_id = ?`, assignmentKey); err != nil {
			return err
		}
		return deleteOne(tx, `DELETE FROM assignments WHERE assignment_id = ?`, assignmentKey)
	})
	if err != nil {
		return fmt.Errorf("deleting the assignment %s: %w", assignmentKey, err)
	}
	return nil
}

func problemsByID(a *Assignment) map[string]Problem {
	byID := map[string]Problem{}
	for _, p := range a.Problems {
		byID[p.ID] = p
	}
	return byID
}

// upsertProblemsAndFiles adds the problems and figures of an assignment, or
// updates those that are already stored.
func upsertProblemsAndFiles(tx *sql.Tx, a *Assignment, files map[string][]byte) error {
	for i, p := range a.Problems {
		_, err := tx.Exec(`INSERT INTO problems
			(assignment_id, problem_id, position, points, bonus, statement, short_statement, grading_notes)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT DO UPDATE SET position = excluded.position, points = excluded.points, bonus = excluded.bonus,
				statement = excluded.statement, short_statement = excluded.short_statement, grading_notes = excluded.grading_notes`,
			a.Key(), p.ID, i, p.Points, p.Bonus, p.Statement, p.ShortStatement, p.GradingNotes)
		if err != nil {
			return fmt.Errorf("problem %s: %w", p.ID, err)
		}
	}
	return insertFiles(tx, `INSERT INTO assignment_files (assignment_id, file_path, file_content) VALUES (?, ?, ?)
		ON CONFLICT DO UPDATE SET file_content = excluded.file_content`, a.Key(), files)
}

// exists returns whether a query selects any rows.
func exists(tx *sql.Tx, query string, args ...any) (bool, error) {
	var found bool
	err := tx.QueryRow(`SELECT EXISTS (`+query+`)`, args...).Scan(&found)
	return found, err
}

// deleteOne runs a statement that deletes the row with the given ID, and returns
// an error if there is no such row.
func deleteOne(tx *sql.Tx, statement, id string) error {
	res, err := tx.Exec(statement, id)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err == nil && n == 0 {
		err = errors.New("it doesn't exist")
	}
	return err
}
