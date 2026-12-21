package db

import (
	"database/sql"
	"encoding/json/v2"
	"errors"
	"fmt"
	"time"
)

// LatestSubmission returns the latest submission to an assignment, or (nil, nil)
// if no submission exists. If the assignment was resubmitted, the latest
// submission is the resubmission.
func (d *DB) LatestSubmission(assignmentKey string) (*Submission, error) {
	return queryLatestSubmission(d.conn, "assignment_id = ?", assignmentKey)
}

// OriginalSubmission returns the latest submission to an assignment that isn't a
// resubmission, or (nil, nil) if no submission exists.
func (d *DB) OriginalSubmission(assignmentKey string) (*Submission, error) {
	return queryLatestSubmission(d.conn, "assignment_id = ? AND NOT is_resubmission", assignmentKey)
}

// queryLatestSubmission returns the latest submission to an assignment that meets
// condition, whose parameter is the assignment's key.
func queryLatestSubmission(q querier, condition, assignmentKey string) (*Submission, error) {
	var s Submission
	var at string
	err := q.QueryRow(`SELECT id, submitted_at, is_resubmission FROM submissions
		WHERE `+condition+` ORDER BY submitted_at DESC, id DESC LIMIT 1`, assignmentKey).Scan(&s.ID, &at, &s.IsResubmission)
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
	content.Files, err = queryFiles(d.conn, `SELECT file_path, file_content FROM submission_files
		WHERE submission_id = ?`, submissionID)
	if err != nil {
		return nil, fmt.Errorf("reading the files of submission %d: %w", submissionID, err)
	}
	return content, nil
}

// SaveSubmission stores content as a new submission to an assignment, made at
// now.
func (d *DB) SaveSubmission(assignmentKey string, content *SubmissionContent, now time.Time) (Submission, error) {
	s := newSubmission(now, false)
	err := inTx(d.conn, func(tx *sql.Tx) (err error) {
		s.ID, err = insertSubmission(tx, assignmentKey, s, content)
		return err
	})
	if err != nil {
		return Submission{}, fmt.Errorf("saving the submission: %w", err)
	}
	return s, nil
}

// SaveResubmission stores content as the resubmission of an assignment, made at
// now. It returns an error if CheckResubmission doesn't allow it.
func (d *DB) SaveResubmission(assignmentKey string, content *SubmissionContent, now time.Time) (Submission, error) {
	s := newSubmission(now, true)
	err := inTx(d.conn, func(tx *sql.Tx) error {
		latest, err := queryLatestSubmission(tx, "assignment_id = ?", assignmentKey)
		if err != nil {
			return err
		}
		var st *SubmissionGradingState
		if latest != nil {
			st, err = queryGradingState(tx, latest.ID)
			if err != nil {
				return err
			}
		}
		if err := CheckResubmission(latest, st, now); err != nil {
			return err
		}
		s.ID, err = insertSubmission(tx, assignmentKey, s, content)
		return err
	})
	if err != nil {
		return Submission{}, fmt.Errorf("resubmitting %s: %w", assignmentKey, err)
	}
	return s, nil
}

// newSubmission returns a submission made at now that isn't stored yet, with the
// precision that times are stored with.
func newSubmission(now time.Time, isResubmission bool) Submission {
	return Submission{SubmittedAt: now.UTC().Truncate(time.Millisecond), IsResubmission: isResubmission}
}

// insertSubmission stores s, which has no ID yet, with its content, and returns
// its new ID.
func insertSubmission(tx *sql.Tx, assignmentKey string, s Submission, content *SubmissionContent) (int64, error) {
	answers, err := json.Marshal(content.Answers.ByProblem)
	if err != nil {
		return 0, err
	}
	res, err := tx.Exec(`INSERT INTO submissions
		(assignment_id, submitted_at, submission_source, submission_preamble, submission_answers, is_resubmission) VALUES (?, ?, ?, ?, ?, ?)`,
		assignmentKey, formatTime(s.SubmittedAt), content.Source, content.Answers.Preamble, string(answers), s.IsResubmission)
	if err != nil {
		return 0, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return 0, err
	}
	return id, insertFiles(tx, `INSERT INTO submission_files (submission_id, file_path, file_content) VALUES (?, ?, ?)`, id, content.Files)
}
