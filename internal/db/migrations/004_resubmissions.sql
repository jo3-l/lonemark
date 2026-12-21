-- An assignment can be resubmitted once, after its results are returned.
ALTER TABLE submissions ADD COLUMN is_resubmission INTEGER NOT NULL DEFAULT 0;  -- 1 if it is the assignment's resubmission
CREATE UNIQUE INDEX one_resubmission ON submissions (assignment_id) WHERE is_resubmission;
