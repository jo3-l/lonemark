-- Timestamps are UTC text like 2026-12-20T23:59:00.000Z, so they sort by time.

-- One row per upload. All are kept; the latest before the deadline is graded.
CREATE TABLE submissions (
  id                  INTEGER PRIMARY KEY,
  assignment_id       TEXT NOT NULL,  -- "cs341/a3"
  submitted_at        TEXT NOT NULL,
  submission_source   TEXT NOT NULL,  -- the .typ file the student uploaded
  submission_preamble TEXT NOT NULL,  -- what's before its first problem
  submission_answers  TEXT NOT NULL   -- JSON: its answers by problem id, read and written whole
) STRICT;
CREATE INDEX submissions_by_time ON submissions (assignment_id, submitted_at);

-- Images the student uploaded.
CREATE TABLE submission_files (
  submission_id INTEGER NOT NULL REFERENCES submissions(id) ON DELETE CASCADE,
  file_path     TEXT NOT NULL,
  file_content  BLOB NOT NULL,
  PRIMARY KEY (submission_id, file_path)
) STRICT;

-- One row per assignment whose grading has started. Grading has finished once
-- every problem has a result.
CREATE TABLE assignment_grading_state (
  assignment_id        TEXT PRIMARY KEY,
  graded_submission_id INTEGER REFERENCES submissions(id),  -- NULL if nothing was submitted
  grading_started_at   TEXT NOT NULL,
  scheduled_return_at  TEXT NOT NULL  -- when the student may see the results
) STRICT;

-- How grading each problem is going. Every problem gets a row when grading starts.
CREATE TABLE problem_grading_state (
  assignment_id         TEXT NOT NULL REFERENCES assignment_grading_state(assignment_id) ON DELETE CASCADE,
  problem_id            TEXT NOT NULL,     -- "2(a)"
  max_points            REAL NOT NULL,     -- fixed when grading starts
  llm_call_count        INTEGER NOT NULL,  -- counts toward max_calls
  last_grading_error    TEXT,              -- NULL if the last attempt didn't fail
  gave_up_at_call_limit INTEGER,           -- max_calls when grading gave up; NULL if it didn't
  PRIMARY KEY (assignment_id, problem_id)
) STRICT;

-- The outcome. A problem gets a row only once it's graded.
CREATE TABLE problem_results (
  assignment_id     TEXT NOT NULL,
  problem_id        TEXT NOT NULL,
  earned_points     REAL NOT NULL,
  feedback_summary  TEXT NOT NULL,
  feedback_comments TEXT NOT NULL,  -- JSON list, read and written whole
  PRIMARY KEY (assignment_id, problem_id),
  FOREIGN KEY (assignment_id, problem_id)
    REFERENCES problem_grading_state(assignment_id, problem_id) ON DELETE CASCADE
) STRICT;
