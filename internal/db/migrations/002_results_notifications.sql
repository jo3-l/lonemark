-- Records which notification channels have handled an assignment's returned
-- results, one row per assignment and channel. A channel handles grading
-- results by sending a notification, or by skipping it because nothing was
-- submitted or the results came back over a day ago.
CREATE TABLE results_notifications (
  assignment_id TEXT NOT NULL REFERENCES assignment_grading_state(assignment_id) ON DELETE CASCADE,
  channel       TEXT NOT NULL,  -- "desktop" or "ntfy"
  PRIMARY KEY (assignment_id, channel)
) STRICT;
