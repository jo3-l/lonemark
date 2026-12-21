package db

import (
	"database/sql"
	"encoding/json/v2"
	"errors"
	"fmt"
	"time"
)

// GradingState reads an assignment's grading state, with the results so far.
// It returns (nil, nil) if grading hasn't started.
func (d *DB) GradingState(assignmentKey string) (*AssignmentGradingState, error) {
	st, err := d.gradingState(assignmentKey)
	if err != nil {
		return nil, fmt.Errorf("reading the grading state of %s: %w", assignmentKey, err)
	}
	return st, nil
}

func (d *DB) gradingState(assignmentKey string) (*AssignmentGradingState, error) {
	// Use a single query: grading may save results between separate ones.
	rows, err := d.conn.Query(`
		SELECT s.id, s.submitted_at, a.grading_started_at, a.scheduled_return_at,
			p.problem_id, p.llm_call_count, p.last_grading_error, p.gave_up,
			r.earned_points, r.feedback_summary, r.feedback_comments
		FROM assignment_grading_state a
		JOIN problem_grading_state p USING (assignment_id)
		LEFT JOIN problem_results r USING (assignment_id, problem_id)
		LEFT JOIN submissions s ON s.id = a.graded_submission_id
		WHERE a.assignment_id = ? ORDER BY p.rowid`, assignmentKey)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var st *AssignmentGradingState
	for rows.Next() {
		var (
			submissionID               sql.NullInt64
			submittedAt                sql.NullString
			started, returns           string
			lastErr, summary, comments sql.NullString
			earned                     sql.NullFloat64
			p                          ProblemGradingState
		)
		if err := rows.Scan(&submissionID, &submittedAt, &started, &returns,
			&p.ProblemID, &p.LLMCallCount, &lastErr, &p.GaveUp,
			&earned, &summary, &comments); err != nil {
			return nil, err
		}
		if st == nil {
			st = &AssignmentGradingState{}
			if submissionID.Valid {
				st.GradedSubmission = &Submission{ID: submissionID.Int64}
				st.GradedSubmission.SubmittedAt, err = parseTime(submittedAt.String)
				if err != nil {
					return nil, err
				}
			}
			if st.GradingStartedAt, err = parseTime(started); err != nil {
				return nil, err
			}
			if st.ScheduledReturnAt, err = parseTime(returns); err != nil {
				return nil, err
			}
		}
		p.LastGradingError = lastErr.String
		if earned.Valid {
			p.Result = &ProblemResult{EarnedPoints: earned.Float64, FeedbackSummary: summary.String}
			if err := json.Unmarshal([]byte(comments.String), &p.Result.FeedbackComments); err != nil {
				return nil, err
			}
		}
		st.Problems = append(st.Problems, &p)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return st, nil
}

// StartGrading records that grading an assignment has started. It returns an
// error if grading was already started. As grading goes on, the state is changed
// with StartLLMCall, UncountLLMCall, SaveProblemResult and SaveProblemError.
func (d *DB) StartGrading(assignmentKey string, st *AssignmentGradingState) error {
	var submissionID sql.NullInt64 // NULL if nothing was submitted
	if st.GradedSubmission != nil {
		submissionID = sql.NullInt64{Int64: st.GradedSubmission.ID, Valid: true}
	}
	err := inTx(d.conn, func(tx *sql.Tx) error {
		if _, err := tx.Exec(`INSERT INTO assignment_grading_state
			(assignment_id, graded_submission_id, grading_started_at, scheduled_return_at) VALUES (?, ?, ?, ?)`,
			assignmentKey, submissionID, formatTime(st.GradingStartedAt), formatTime(st.ScheduledReturnAt)); err != nil {
			return err
		}
		for _, p := range st.Problems {
			if _, err := tx.Exec(`INSERT INTO problem_grading_state
				(assignment_id, problem_id, llm_call_count) VALUES (?, ?, 0)`,
				assignmentKey, p.ProblemID); err != nil {
				return fmt.Errorf("problem %s: %w", p.ProblemID, err)
			}
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("starting the grading of %s: %w", assignmentKey, err)
	}
	return nil
}

// ErrLLMCallLimit is returned by StartLLMCall if the limit has been reached.
var ErrLLMCallLimit = errors.New("LLM call limit reached")

// StartLLMCall counts an LLM call that is about to be made for a problem, and
// returns its call number (1-based). If limit calls were already counted, it
// changes nothing and returns ErrLLMCallLimit.
func (d *DB) StartLLMCall(assignmentKey, problemID string, limit int) (callNumber int, err error) {
	err = inTx(d.conn, func(tx *sql.Tx) error {
		return tx.QueryRow(`UPDATE problem_grading_state
			SET llm_call_count = llm_call_count + 1
			WHERE assignment_id = ? AND problem_id = ? AND llm_call_count < ?
			RETURNING llm_call_count`, assignmentKey, problemID, limit).Scan(&callNumber)
	})
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrLLMCallLimit
	}
	if err != nil {
		return 0, fmt.Errorf("counting an LLM call for %s, problem %s: %w", assignmentKey, problemID, err)
	}
	return callNumber, nil
}

// UncountLLMCall decrements the LLM call count for problemID. It's typically used
// to correct the counter when an LLM call counted by StartLLMCall is rejected.
func (d *DB) UncountLLMCall(assignmentKey, problemID string) error {
	return d.updateProblem(assignmentKey, problemID, `UPDATE problem_grading_state
		SET llm_call_count = max(0, llm_call_count - 1) WHERE assignment_id = ? AND problem_id = ?`, assignmentKey, problemID)
}

// LLMCallCount returns how many LLM calls are counted for a problem, whose
// grading must have started.
func (d *DB) LLMCallCount(assignmentKey, problemID string) (int, error) {
	var count int
	err := d.conn.QueryRow(`SELECT llm_call_count FROM problem_grading_state
		WHERE assignment_id = ? AND problem_id = ?`, assignmentKey, problemID).Scan(&count)
	if err != nil {
		return 0, fmt.Errorf("reading the count of LLM calls for %s, problem %s: %w", assignmentKey, problemID, err)
	}
	return count, nil
}

// SaveProblemError records why the last attempt to grade a problem failed.
// gaveUp is whether grading gave up on the problem, rather than retrying later.
func (d *DB) SaveProblemError(assignmentKey, problemID, msg string, gaveUp bool) error {
	return d.updateProblem(assignmentKey, problemID, `UPDATE problem_grading_state
		SET last_grading_error = ?, gave_up = ? WHERE assignment_id = ? AND problem_id = ?`,
		msg, gaveUp, assignmentKey, problemID)
}

// ForceResumeGrading lets grading resume on the problems of an assignment that
// it gave up on, with their counts of LLM calls back at 0. It returns the number
// of problems that were reset.
func (d *DB) ForceResumeGrading(assignmentKey string) (int, error) {
	res, err := d.conn.Exec(`UPDATE problem_grading_state SET gave_up = 0, llm_call_count = 0
		WHERE assignment_id = ? AND gave_up`, assignmentKey)
	if err != nil {
		return 0, fmt.Errorf("resetting the problems of %s that grading gave up on: %w", assignmentKey, err)
	}
	n, err := res.RowsAffected()
	return int(n), err
}

// ReturnResultsEarly moves an assignment's scheduled return time up to now.
// It doesn't do anything if the scheduled return time has already passed or
// if grading hasn't started.
func (d *DB) ReturnResultsEarly(assignmentKey string, now time.Time) error {
	_, err := d.conn.Exec(`UPDATE assignment_grading_state SET scheduled_return_at = ?1
		WHERE assignment_id = ?2 AND scheduled_return_at > ?1`, formatTime(now), assignmentKey)
	if err != nil {
		return fmt.Errorf("returning the results of %s early: %w", assignmentKey, err)
	}
	return nil
}

// updateProblem runs an update of a problem's grading state, which must exist.
func (d *DB) updateProblem(assignmentKey, problemID, query string, args ...any) error {
	res, err := d.conn.Exec(query, args...)
	if err != nil {
		return fmt.Errorf("saving the grading state of %s, problem %s: %w", assignmentKey, problemID, err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return fmt.Errorf("grading of %s, problem %s, hasn't started", assignmentKey, problemID)
	}
	return nil
}

// SaveProblemResult records the outcome of grading a problem.
func (d *DB) SaveProblemResult(assignmentKey, problemID string, result *ProblemResult) error {
	comments, err := json.Marshal(result.FeedbackComments)
	if err != nil {
		return err
	}
	err = inTx(d.conn, func(tx *sql.Tx) error {
		if _, err := tx.Exec(`UPDATE problem_grading_state
			SET last_grading_error = NULL, gave_up = 0
			WHERE assignment_id = ? AND problem_id = ?`, assignmentKey, problemID); err != nil {
			return err
		}
		_, err := tx.Exec(`INSERT INTO problem_results
			(assignment_id, problem_id, earned_points, feedback_summary, feedback_comments) VALUES (?, ?, ?, ?, ?)`,
			assignmentKey, problemID, result.EarnedPoints, result.FeedbackSummary, string(comments))
		return err
	})
	if err != nil {
		return fmt.Errorf("saving the result of %s, problem %s: %w", assignmentKey, problemID, err)
	}
	return nil
}

// NotifiedChannels returns the notification channels that have handled an
// assignment's returned results.
func (d *DB) NotifiedChannels(assignmentKey string) ([]string, error) {
	rows, err := d.conn.Query(`SELECT channel FROM results_notifications WHERE assignment_id = ?`, assignmentKey)
	if err != nil {
		return nil, fmt.Errorf("reading the notifications of %s: %w", assignmentKey, err)
	}
	defer rows.Close()
	var channels []string
	for rows.Next() {
		var channel string
		if err := rows.Scan(&channel); err != nil {
			return nil, err
		}
		channels = append(channels, channel)
	}
	return channels, rows.Err()
}

// MarkNotified records that a notification channel has handled an
// assignment's returned results. The assignment's grading must have started.
func (d *DB) MarkNotified(assignmentKey, channel string) error {
	_, err := d.conn.Exec(`INSERT OR IGNORE INTO results_notifications (assignment_id, channel) VALUES (?, ?)`,
		assignmentKey, channel)
	if err != nil {
		return fmt.Errorf("recording the %s notification of %s: %w", channel, assignmentKey, err)
	}
	return nil
}

// DeleteGradingState deletes an assignment's grading state, including its
// results and the record of their notifications, so that the assignment is graded again. It returns false if grading
// hadn't started.
func (d *DB) DeleteGradingState(assignmentKey string) (bool, error) {
	res, err := d.conn.Exec(`DELETE FROM assignment_grading_state WHERE assignment_id = ?`, assignmentKey)
	if err != nil {
		return false, fmt.Errorf("deleting the grading state of %s: %w", assignmentKey, err)
	}
	n, err := res.RowsAffected()
	return n > 0, err
}
