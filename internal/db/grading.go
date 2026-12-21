package db

import (
	"database/sql"
	"encoding/json/v2"
	"errors"
	"fmt"
	"time"
)

// GradingState reads a submission's grading state, with the results so far.
// It returns (nil, nil) if grading hasn't started.
func (d *DB) GradingState(submissionID int64) (*SubmissionGradingState, error) {
	st, err := queryGradingState(d.conn, submissionID)
	if err != nil {
		return nil, fmt.Errorf("reading the grading state of submission %d: %w", submissionID, err)
	}
	return st, nil
}

func queryGradingState(q querier, submissionID int64) (*SubmissionGradingState, error) {
	// Use a single query: grading may save results between separate ones.
	rows, err := q.Query(`
		SELECT s.grading_started_at, s.scheduled_return_at,
			p.problem_id, p.llm_call_count, p.last_grading_error, p.gave_up,
			r.earned_points, r.feedback_summary, r.feedback_comments
		FROM submission_grading_state s
		JOIN problem_grading_state p USING (submission_id)
		LEFT JOIN problem_results r USING (submission_id, problem_id)
		WHERE s.submission_id = ? ORDER BY p.rowid`, submissionID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var st *SubmissionGradingState
	for rows.Next() {
		var (
			started, returns           string
			lastErr, summary, comments sql.NullString
			earned                     sql.NullFloat64
			p                          ProblemGradingState
		)
		if err := rows.Scan(&started, &returns,
			&p.ProblemID, &p.LLMCallCount, &lastErr, &p.GaveUp,
			&earned, &summary, &comments); err != nil {
			return nil, err
		}
		if st == nil {
			st = &SubmissionGradingState{}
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

// StartGrading records that grading a submission has started. It returns an
// error if grading was already started. As grading goes on, the state is changed
// with StartLLMCall, UncountLLMCall, SaveProblemResult and SaveProblemError.
func (d *DB) StartGrading(submissionID int64, st *SubmissionGradingState) error {
	err := inTx(d.conn, func(tx *sql.Tx) error {
		if _, err := tx.Exec(`INSERT INTO submission_grading_state
			(submission_id, grading_started_at, scheduled_return_at) VALUES (?, ?, ?)`,
			submissionID, formatTime(st.GradingStartedAt), formatTime(st.ScheduledReturnAt)); err != nil {
			return err
		}
		for _, p := range st.Problems {
			if _, err := tx.Exec(`INSERT INTO problem_grading_state
				(submission_id, problem_id, llm_call_count) VALUES (?, ?, 0)`,
				submissionID, p.ProblemID); err != nil {
				return fmt.Errorf("problem %s: %w", p.ProblemID, err)
			}
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("starting the grading of submission %d: %w", submissionID, err)
	}
	return nil
}

// ErrLLMCallLimit is returned by StartLLMCall if the limit has been reached.
var ErrLLMCallLimit = errors.New("LLM call limit reached")

// StartLLMCall counts an LLM call that is about to be made for a problem, and
// returns its call number (1-based). If limit calls were already counted, it
// changes nothing and returns ErrLLMCallLimit.
func (d *DB) StartLLMCall(submissionID int64, problemID string, limit int) (callNumber int, err error) {
	err = inTx(d.conn, func(tx *sql.Tx) error {
		return tx.QueryRow(`UPDATE problem_grading_state
			SET llm_call_count = llm_call_count + 1
			WHERE submission_id = ? AND problem_id = ? AND llm_call_count < ?
			RETURNING llm_call_count`, submissionID, problemID, limit).Scan(&callNumber)
	})
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrLLMCallLimit
	}
	if err != nil {
		return 0, fmt.Errorf("counting an LLM call for submission %d, problem %s: %w", submissionID, problemID, err)
	}
	return callNumber, nil
}

// UncountLLMCall decrements the LLM call count for problemID. It's typically used
// to correct the counter when an LLM call counted by StartLLMCall is rejected.
func (d *DB) UncountLLMCall(submissionID int64, problemID string) error {
	return d.updateProblem(submissionID, problemID, `UPDATE problem_grading_state
		SET llm_call_count = max(0, llm_call_count - 1) WHERE submission_id = ? AND problem_id = ?`, submissionID, problemID)
}

// LLMCallCount returns how many LLM calls are counted for a problem, whose
// grading must have started.
func (d *DB) LLMCallCount(submissionID int64, problemID string) (int, error) {
	var count int
	err := d.conn.QueryRow(`SELECT llm_call_count FROM problem_grading_state
		WHERE submission_id = ? AND problem_id = ?`, submissionID, problemID).Scan(&count)
	if err != nil {
		return 0, fmt.Errorf("reading the count of LLM calls for submission %d, problem %s: %w", submissionID, problemID, err)
	}
	return count, nil
}

// SaveProblemError records why the last attempt to grade a problem failed.
// gaveUp is whether grading gave up on the problem, rather than retrying later.
func (d *DB) SaveProblemError(submissionID int64, problemID, msg string, gaveUp bool) error {
	return d.updateProblem(submissionID, problemID, `UPDATE problem_grading_state
		SET last_grading_error = ?, gave_up = ? WHERE submission_id = ? AND problem_id = ?`,
		msg, gaveUp, submissionID, problemID)
}

// ForceResumeGrading lets grading resume on the problems of a submission that
// it gave up on, with their counts of LLM calls back at 0. It returns the number
// of problems that were reset.
func (d *DB) ForceResumeGrading(submissionID int64) (int, error) {
	res, err := d.conn.Exec(`UPDATE problem_grading_state SET gave_up = 0, llm_call_count = 0
		WHERE submission_id = ? AND gave_up`, submissionID)
	if err != nil {
		return 0, fmt.Errorf("resetting the problems of submission %d that grading gave up on: %w", submissionID, err)
	}
	n, err := res.RowsAffected()
	return int(n), err
}

// ReturnResultsEarly moves a submission's scheduled return time up to now.
// It doesn't do anything if the scheduled return time has already passed or
// if grading hasn't started.
func (d *DB) ReturnResultsEarly(submissionID int64, now time.Time) error {
	_, err := d.conn.Exec(`UPDATE submission_grading_state SET scheduled_return_at = ?1
		WHERE submission_id = ?2 AND scheduled_return_at > ?1`, formatTime(now), submissionID)
	if err != nil {
		return fmt.Errorf("returning the results of submission %d early: %w", submissionID, err)
	}
	return nil
}

// updateProblem runs an update of a problem's grading state, which must exist.
func (d *DB) updateProblem(submissionID int64, problemID, query string, args ...any) error {
	res, err := d.conn.Exec(query, args...)
	if err != nil {
		return fmt.Errorf("saving the grading state of submission %d, problem %s: %w", submissionID, problemID, err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return fmt.Errorf("grading of submission %d, problem %s, hasn't started", submissionID, problemID)
	}
	return nil
}

// SaveProblemResult records the outcome of grading a problem.
func (d *DB) SaveProblemResult(submissionID int64, problemID string, result *ProblemResult) error {
	comments, err := json.Marshal(result.FeedbackComments)
	if err != nil {
		return err
	}
	err = inTx(d.conn, func(tx *sql.Tx) error {
		if _, err := tx.Exec(`UPDATE problem_grading_state
			SET last_grading_error = NULL, gave_up = 0
			WHERE submission_id = ? AND problem_id = ?`, submissionID, problemID); err != nil {
			return err
		}
		_, err := tx.Exec(`INSERT INTO problem_results
			(submission_id, problem_id, earned_points, feedback_summary, feedback_comments) VALUES (?, ?, ?, ?, ?)`,
			submissionID, problemID, result.EarnedPoints, result.FeedbackSummary, string(comments))
		return err
	})
	if err != nil {
		return fmt.Errorf("saving the result of submission %d, problem %s: %w", submissionID, problemID, err)
	}
	return nil
}

// NotifiedChannels returns the notification channels that have handled a
// submission's returned results.
func (d *DB) NotifiedChannels(submissionID int64) ([]string, error) {
	rows, err := d.conn.Query(`SELECT channel FROM results_notifications WHERE submission_id = ?`, submissionID)
	if err != nil {
		return nil, fmt.Errorf("reading the notifications of submission %d: %w", submissionID, err)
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

// MarkNotified records that a notification channel has handled a
// submission's returned results. The submission's grading must have started.
func (d *DB) MarkNotified(submissionID int64, channel string) error {
	_, err := d.conn.Exec(`INSERT OR IGNORE INTO results_notifications (submission_id, channel) VALUES (?, ?)`,
		submissionID, channel)
	if err != nil {
		return fmt.Errorf("recording the %s notification of submission %d: %w", channel, submissionID, err)
	}
	return nil
}

// DeleteGradingState deletes a submission's grading state, including its
// results and the record of their notifications, so that the submission is
// graded again. It returns false if grading hadn't started.
func (d *DB) DeleteGradingState(submissionID int64) (bool, error) {
	res, err := d.conn.Exec(`DELETE FROM submission_grading_state WHERE submission_id = ?`, submissionID)
	if err != nil {
		return false, fmt.Errorf("deleting the grading state of submission %d: %w", submissionID, err)
	}
	n, err := res.RowsAffected()
	return n > 0, err
}
