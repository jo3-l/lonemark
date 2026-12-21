-- Keys grading by submission instead of assignment, so that an assignment can
-- have more than one graded submission. Assignments with nothing submitted no
-- longer have a grading state.

-- One row per submission whose grading has started. Grading has finished once
-- every problem has a result.
CREATE TABLE submission_grading_state (
  submission_id       INTEGER PRIMARY KEY REFERENCES submissions(id),
  grading_started_at  TEXT NOT NULL,
  scheduled_return_at TEXT NOT NULL  -- when the student may see the results
) STRICT;
INSERT INTO submission_grading_state
  SELECT graded_submission_id, grading_started_at, scheduled_return_at
  FROM assignment_grading_state WHERE graded_submission_id IS NOT NULL;

-- How grading each problem is going. Every problem gets a row when grading starts.
CREATE TABLE new_problem_grading_state (
  submission_id      INTEGER NOT NULL REFERENCES submission_grading_state(submission_id) ON DELETE CASCADE,
  problem_id         TEXT NOT NULL,               -- may since have been removed from the assignment
  llm_call_count     INTEGER NOT NULL,            -- counts toward max_calls_per_problem
  last_grading_error TEXT,                        -- NULL if the last attempt didn't fail
  gave_up            INTEGER NOT NULL DEFAULT 0,  -- 1 if grading gave up; "Regrade failed problems" resets it
  PRIMARY KEY (submission_id, problem_id)
) STRICT;
INSERT INTO new_problem_grading_state
  SELECT a.graded_submission_id, p.problem_id, p.llm_call_count, p.last_grading_error, p.gave_up
  FROM problem_grading_state p JOIN assignment_grading_state a USING (assignment_id)
  WHERE a.graded_submission_id IS NOT NULL ORDER BY p.rowid;

-- The outcome. A problem gets a row only once it's graded.
CREATE TABLE new_problem_results (
  submission_id     INTEGER NOT NULL,
  problem_id        TEXT NOT NULL,
  earned_points     REAL NOT NULL,
  feedback_summary  TEXT NOT NULL,
  feedback_comments TEXT NOT NULL,  -- JSON list, read and written whole
  PRIMARY KEY (submission_id, problem_id),
  FOREIGN KEY (submission_id, problem_id)
    REFERENCES new_problem_grading_state(submission_id, problem_id) ON DELETE CASCADE
) STRICT;
INSERT INTO new_problem_results
  SELECT a.graded_submission_id, r.problem_id, r.earned_points, r.feedback_summary, r.feedback_comments
  FROM problem_results r JOIN assignment_grading_state a USING (assignment_id)
  WHERE a.graded_submission_id IS NOT NULL;

-- Records which notification channels have handled a submission's returned
-- results, one row per submission and channel. A channel handles grading
-- results by sending a notification, or by skipping it because the results came
-- back over a day ago.
CREATE TABLE new_results_notifications (
  submission_id INTEGER NOT NULL REFERENCES submission_grading_state(submission_id) ON DELETE CASCADE,
  channel       TEXT NOT NULL,  -- "desktop" or "ntfy"
  PRIMARY KEY (submission_id, channel)
) STRICT;
INSERT INTO new_results_notifications
  SELECT a.graded_submission_id, n.channel
  FROM results_notifications n JOIN assignment_grading_state a USING (assignment_id)
  WHERE a.graded_submission_id IS NOT NULL;

DROP TABLE results_notifications;
DROP TABLE problem_results;
DROP TABLE problem_grading_state;
DROP TABLE assignment_grading_state;
-- Renaming a table also updates the foreign keys that refer to it.
ALTER TABLE new_problem_grading_state RENAME TO problem_grading_state;
ALTER TABLE new_problem_results RENAME TO problem_results;
ALTER TABLE new_results_notifications RENAME TO results_notifications;
