package db

import (
	"database/sql"
	"encoding/json/v2"
	"errors"
	"fmt"
	"time"
)

// LatestSubmission returns the latest submission to an assignment, or (nil, nil)
// if no submission exists.
func (d *DB) LatestSubmission(assignmentKey string) (*Submission, error) {
	var s Submission
	var at string
	err := d.conn.QueryRow(`SELECT id, submitted_at FROM submissions
		WHERE assignment_id = ? ORDER BY submitted_at DESC, id DESC LIMIT 1`, assignmentKey).Scan(&s.ID, &at)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("finding the latest submission to %s: %w", assignmentKey, err)
	}
	s.SubmittedAt, err = parseTime(at)
	if err != nil {
		return nil, fmt.Errorf("parsing the time of submission %d: %w", s.ID, err)
	}
	return &s, nil
}

// SubmissionContent returns the source, answers and files of the submission
// with the given ID.
func (d *DB) SubmissionContent(submissionID int64) (*SubmissionContent, error) {
	content := &SubmissionContent{}
	var answers []byte
	err := d.conn.QueryRow(`SELECT submission_source, submission_preamble, submission_answers
		FROM submissions WHERE id = ?`, submissionID).Scan(&content.Source, &content.Answers.Preamble, &answers)
	if err != nil {
		return nil, fmt.Errorf("reading submission %d: %w", submissionID, err)
	}
	err = json.Unmarshal(answers, &content.Answers.ByProblem)
	if err != nil {
		return nil, fmt.Errorf("parsing the answers of submission %d: %w", submissionID, err)
	}
	content.Files, err = d.submissionFiles(submissionID)
	if err != nil {
		return nil, fmt.Errorf("reading the files of submission %d: %w", submissionID, err)
	}
	return content, nil
}

func (d *DB) submissionFiles(submissionID int64) (map[string][]byte, error) {
	rows, err := d.conn.Query(`SELECT file_path, file_content FROM submission_files
		WHERE submission_id = ?`, submissionID)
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

// SaveSubmission stores content as a new submission to an assignment, made at
// now.
func (d *DB) SaveSubmission(assignmentKey string, content *SubmissionContent, now time.Time) (Submission, error) {
	answers, err := json.Marshal(content.Answers.ByProblem)
	if err != nil {
		return Submission{}, err
	}
	s := Submission{SubmittedAt: now.UTC().Truncate(time.Millisecond)}
	err = inTx(d.conn, func(tx *sql.Tx) error {
		res, err := tx.Exec(`INSERT INTO submissions
			(assignment_id, submitted_at, submission_source, submission_preamble, submission_answers) VALUES (?, ?, ?, ?, ?)`,
			assignmentKey, formatTime(s.SubmittedAt), content.Source, content.Answers.Preamble, string(answers))
		if err != nil {
			return err
		}
		if s.ID, err = res.LastInsertId(); err != nil {
			return err
		}
		for path, b := range content.Files {
			if b == nil {
				b = []byte{} // an empty file, not NULL
			}
			if _, err := tx.Exec(`INSERT INTO submission_files
				(submission_id, file_path, file_content) VALUES (?, ?, ?)`, s.ID, path, b); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return Submission{}, fmt.Errorf("saving the submission: %w", err)
	}
	return s, nil
}

// RecordedAssignments lists the keys of assignments that have submissions or
// grading state, whether or not the content still has them.
func (d *DB) RecordedAssignments() ([]string, error) {
	rows, err := d.conn.Query(`SELECT assignment_id FROM submissions
		UNION SELECT assignment_id FROM assignment_grading_state ORDER BY 1`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var assignmentKey string
		if err := rows.Scan(&assignmentKey); err != nil {
			return nil, err
		}
		out = append(out, assignmentKey)
	}
	return out, rows.Err()
}
