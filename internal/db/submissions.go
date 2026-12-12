package db

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"time"
)

// Submissions lists an assignment's submissions, oldest first.
func (d *DB) Submissions(key string) ([]Submission, error) {
	rows, err := d.conn.Query(`SELECT id, submitted_at FROM submissions
		WHERE assignment_id = ? ORDER BY submitted_at, id`, key)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Submission
	for rows.Next() {
		var s Submission
		var at string
		if err := rows.Scan(&s.ID, &at); err != nil {
			return nil, err
		}
		if s.SubmittedAt, err = parseTime(at); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// GetUpload reads what was uploaded as a submission.
func (d *DB) GetUpload(submissionID int64) (*Upload, error) {
	up := &Upload{}
	var answers []byte
	err := d.conn.QueryRow(`SELECT submission_source, submission_preamble, submission_answers
		FROM submissions WHERE id = ?`, submissionID).Scan(&up.Source, &up.Answers.Preamble, &answers)
	if err == nil {
		err = json.Unmarshal(answers, &up.Answers.ByProblem)
	}
	if err == nil {
		up.Files, err = d.submissionFiles(submissionID)
	}
	if err != nil {
		return nil, fmt.Errorf("reading submission %d: %w", submissionID, err)
	}
	return up, nil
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

// SaveSubmission stores an upload as a new submission to an assignment, made
// at now.
func (d *DB) SaveSubmission(key string, up *Upload, now time.Time) (Submission, error) {
	answers, err := json.Marshal(up.Answers.ByProblem)
	if err != nil {
		return Submission{}, err
	}
	s := Submission{SubmittedAt: now.UTC().Truncate(time.Millisecond)}
	err = inTx(d.conn, func(tx *sql.Tx) error {
		res, err := tx.Exec(`INSERT INTO submissions
			(assignment_id, submitted_at, submission_source, submission_preamble, submission_answers) VALUES (?, ?, ?, ?, ?)`,
			key, formatTime(s.SubmittedAt), up.Source, up.Answers.Preamble, string(answers))
		if err != nil {
			return err
		}
		if s.ID, err = res.LastInsertId(); err != nil {
			return err
		}
		for path, content := range up.Files {
			if content == nil {
				content = []byte{} // an empty file, not NULL
			}
			if _, err := tx.Exec(`INSERT INTO submission_files
				(submission_id, file_path, file_content) VALUES (?, ?, ?)`, s.ID, path, content); err != nil {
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
		var key string
		if err := rows.Scan(&key); err != nil {
			return nil, err
		}
		out = append(out, key)
	}
	return out, rows.Err()
}
