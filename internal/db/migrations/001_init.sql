-- Timestamps are UTC text like 2026-12-20T23:59:00.000Z, so they sort by time.

CREATE TABLE courses (
  course_id     TEXT PRIMARY KEY,  -- "cs341"
  name          TEXT NOT NULL,
  code          TEXT NOT NULL,     -- "CS 341"; "" if it has none
  grader_prompt TEXT NOT NULL      -- "" to use the default
) STRICT;
-- Holds the assignments that aren't in a course.
INSERT INTO courses VALUES ('adhoc', 'Ad hoc', '', '');

CREATE TABLE assignments (
  assignment_id TEXT PRIMARY KEY,  -- "cs341/a3"
  course_id     TEXT NOT NULL REFERENCES courses(course_id),
  title         TEXT NOT NULL,
  short_title   TEXT NOT NULL,  -- "" if it has none
  due           TEXT NOT NULL,
  num           ANY,            -- integer or text, shown in the Typst header; NULL if it has none
  code          TEXT NOT NULL,  -- "" to use the course's
  grading_notes TEXT NOT NULL
) STRICT;

CREATE TABLE problems (
  assignment_id   TEXT NOT NULL REFERENCES assignments(assignment_id) ON DELETE CASCADE,
  problem_id      TEXT NOT NULL,     -- "2(a)"
  position        INTEGER NOT NULL,  -- order in the assignment, from 0
  points          REAL NOT NULL,
  bonus           INTEGER NOT NULL,  -- 1 if it's a bonus
  statement       TEXT NOT NULL,     -- Typst
  short_statement TEXT NOT NULL,     -- Typst; "" to show the statement
  grading_notes   TEXT NOT NULL,
  PRIMARY KEY (assignment_id, problem_id)
) STRICT;

-- Figures that statements use.
CREATE TABLE assignment_files (
  assignment_id TEXT NOT NULL REFERENCES assignments(assignment_id) ON DELETE CASCADE,
  file_path     TEXT NOT NULL,
  file_content  BLOB NOT NULL,
  PRIMARY KEY (assignment_id, file_path)
) STRICT;

-- One row per upload. All are kept; the latest before the deadline is graded.
CREATE TABLE submissions (
  id                  INTEGER PRIMARY KEY,
  assignment_id       TEXT NOT NULL REFERENCES assignments(assignment_id),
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
  assignment_id        TEXT PRIMARY KEY REFERENCES assignments(assignment_id),
  graded_submission_id INTEGER REFERENCES submissions(id),  -- NULL if nothing was submitted
  grading_started_at   TEXT NOT NULL,
  scheduled_return_at  TEXT NOT NULL  -- when the student may see the results
) STRICT;

-- How grading each problem is going. Every problem gets a row when grading starts.
CREATE TABLE problem_grading_state (
  assignment_id      TEXT NOT NULL REFERENCES assignment_grading_state(assignment_id) ON DELETE CASCADE,
  problem_id         TEXT NOT NULL,               -- may since have been removed from the assignment
  llm_call_count     INTEGER NOT NULL,            -- counts toward max_calls_per_problem
  last_grading_error TEXT,                        -- NULL if the last attempt didn't fail
  gave_up            INTEGER NOT NULL DEFAULT 0,  -- 1 if grading gave up; "lonemark retry-grading" resets it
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
