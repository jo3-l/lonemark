package db

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
)

// GradingState reads an assignment's grading state, with the results so far;
// (nil, nil) if grading hasn't started.
func (d *DB) GradingState(key string) (*AssignmentGradingState, error) {
	st, err := d.gradingState(key)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("reading the grading state of %s: %w", key, err)
	}
	return st, nil
}

func (d *DB) gradingState(key string) (*AssignmentGradingState, error) {
	// One query, so that everything it reads is from the same moment.
	rows, err := d.conn.Query(`
		SELECT a.graded_submission_id, a.grading_started_at, a.scheduled_return_at,
			p.problem_id, p.max_points, p.llm_call_count, p.last_grading_error, p.gave_up_at_call_limit,
			r.earned_points, r.feedback_summary, r.feedback_comments
		FROM assignment_grading_state a
		JOIN problem_grading_state p USING (assignment_id)
		LEFT JOIN problem_results r USING (assignment_id, problem_id)
		WHERE a.assignment_id = ? ORDER BY p.rowid`, key)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var st *AssignmentGradingState
	for rows.Next() {
		var (
			submission, gaveUp         sql.NullInt64
			started, returns           string
			lastErr, summary, comments sql.NullString
			earned                     sql.NullFloat64
			p                          ProblemGradingState
		)
		if err := rows.Scan(&submission, &started, &returns,
			&p.ProblemID, &p.MaxPoints, &p.LLMCallCount, &lastErr, &gaveUp,
			&earned, &summary, &comments); err != nil {
			return nil, err
		}
		if st == nil {
			st = &AssignmentGradingState{GradedSubmissionID: submission.Int64}
			if st.GradingStartedAt, err = parseTime(started); err != nil {
				return nil, err
			}
			if st.ScheduledReturnAt, err = parseTime(returns); err != nil {
				return nil, err
			}
		}
		p.LastGradingError, p.GaveUpAtCallLimit = lastErr.String, int(gaveUp.Int64)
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
	if st == nil {
		return nil, sql.ErrNoRows
	}
	return st, nil
}

// StartGrading records that grading an assignment has started. It fails if it
// already had. As grading goes on, the state is changed with StartLLMCall,
// FinishLLMCall, SaveProblemResult and SaveProblemError.
func (d *DB) StartGrading(key string, st *AssignmentGradingState) error {
	err := inTx(d.conn, func(tx *sql.Tx) error {
		if _, err := tx.Exec(`INSERT INTO assignment_grading_state
			(assignment_id, graded_submission_id, grading_started_at, scheduled_return_at) VALUES (?, ?, ?, ?)`,
			key, nullIfZero(st.GradedSubmissionID), formatTime(st.GradingStartedAt), formatTime(st.ScheduledReturnAt)); err != nil {
			return err
		}
		for _, p := range st.Problems {
			if _, err := tx.Exec(`INSERT INTO problem_grading_state
				(assignment_id, problem_id, max_points, llm_call_count) VALUES (?, ?, ?, 0)`,
				key, p.ProblemID, p.MaxPoints); err != nil {
				return fmt.Errorf("problem %s: %w", p.ProblemID, err)
			}
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("starting the grading of %s: %w", key, err)
	}
	return nil
}

// StartLLMCall counts an LLM call that is about to be made for a problem, and
// returns its number, from 1. If limit calls were already counted, it changes
// nothing and returns 0: the call may not be made.
func (d *DB) StartLLMCall(key, problemID string, limit int) (callNumber int, err error) {
	err = inTx(d.conn, func(tx *sql.Tx) error {
		return tx.QueryRow(`UPDATE problem_grading_state
			SET llm_call_count = llm_call_count + 1, gave_up_at_call_limit = NULL
			WHERE assignment_id = ? AND problem_id = ? AND llm_call_count < ?
			RETURNING llm_call_count`, key, problemID, limit).Scan(&callNumber)
	})
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	if err != nil {
		return 0, fmt.Errorf("counting an LLM call for %s, problem %s: %w", key, problemID, err)
	}
	return callNumber, nil
}

// FinishLLMCall corrects a problem's count of LLM calls after a call counted
// by StartLLMCall, which turned out to use up callsUsed calls: 0 if it was
// free, or more than 1 if the provider made extra calls for it.
func (d *DB) FinishLLMCall(key, problemID string, callsUsed int) error {
	if callsUsed == 1 {
		return nil // as already counted
	}
	return d.updateProblem(key, problemID, `UPDATE problem_grading_state
		SET llm_call_count = llm_call_count + ? WHERE assignment_id = ? AND problem_id = ?`, callsUsed-1, key, problemID)
}

// SaveProblemError records why the last attempt to grade a problem failed.
// gaveUpAtCallLimit is the max_calls_per_problem in effect if grading it is given up, else 0.
func (d *DB) SaveProblemError(key, problemID, msg string, gaveUpAtCallLimit int) error {
	return d.updateProblem(key, problemID, `UPDATE problem_grading_state
		SET last_grading_error = ?, gave_up_at_call_limit = ? WHERE assignment_id = ? AND problem_id = ?`,
		msg, nullIfZero(gaveUpAtCallLimit), key, problemID)
}

// updateProblem runs an update of a problem's grading state, which must exist.
func (d *DB) updateProblem(key, problemID, query string, args ...any) error {
	res, err := d.conn.Exec(query, args...)
	if err == nil {
		var n int64
		if n, err = res.RowsAffected(); err == nil && n == 0 {
			err = errors.New("its grading hasn't started")
		}
	}
	if err != nil {
		return fmt.Errorf("saving the grading state of %s, problem %s: %w", key, problemID, err)
	}
	return nil
}

// SaveProblemResult records the outcome of grading a problem, which completes
// it.
func (d *DB) SaveProblemResult(key, problemID string, result *ProblemResult) error {
	comments := result.FeedbackComments
	if comments == nil {
		comments = []Comment{} // [] in JSON, not null
	}
	b, err := json.Marshal(comments)
	if err != nil {
		return err
	}
	err = inTx(d.conn, func(tx *sql.Tx) error {
		if _, err := tx.Exec(`UPDATE problem_grading_state
			SET last_grading_error = NULL, gave_up_at_call_limit = NULL
			WHERE assignment_id = ? AND problem_id = ?`, key, problemID); err != nil {
			return err
		}
		_, err := tx.Exec(`INSERT INTO problem_results
			(assignment_id, problem_id, earned_points, feedback_summary, feedback_comments) VALUES (?, ?, ?, ?, ?)`,
			key, problemID, result.EarnedPoints, result.FeedbackSummary, string(b))
		return err
	})
	if err != nil {
		return fmt.Errorf("saving the result of %s, problem %s: %w", key, problemID, err)
	}
	return nil
}

// DeleteGradingState forgets an assignment's grading, results included, so
// that it's graded again. It reports whether there was any.
func (d *DB) DeleteGradingState(key string) (bool, error) {
	st, err := d.GradingState(key)
	if st == nil || err != nil {
		return false, err
	}
	// The problems' state and results are deleted with it: they cascade.
	_, err = d.conn.Exec(`DELETE FROM assignment_grading_state WHERE assignment_id = ?`, key)
	return err == nil, err
}

// nullIfZero is v, or NULL for the zero value.
func nullIfZero[T comparable](v T) any {
	var zero T
	if v == zero {
		return nil
	}
	return v
}
