package db

import (
	"cmp"
	"slices"
	"time"
)

// AdhocID is the pseudo-course that holds assignments not in a course.
const AdhocID = "adhoc"

// Course is courses/<id>/course.toml.
type Course struct {
	Name string `toml:"name"`
	Code string `toml:"code"`

	ID           string        `toml:"-"`
	GraderPrompt string        `toml:"-"` // the course's grader.md, else the global one
	Assignments  []*Assignment `toml:"-"` // sorted by due date
}

type Problem struct {
	ID             string  `toml:"id"`
	Points         float64 `toml:"points"`
	Statement      string  `toml:"statement"`
	GradingNotes   string  `toml:"grading_notes"`
	Bonus          bool    `toml:"bonus"`
	ShortStatement string  `toml:"short"`
}

// SiteStatement is the Typst markup the site shows for the problem. The
// template and the grader always use the full statement.
func (p *Problem) SiteStatement() string { return cmp.Or(p.ShortStatement, p.Statement) }

// Assignment is <course>/<id>/assignment.toml. Code starts as the course's;
// assignment.toml may override it.
type Assignment struct {
	Title        string    `toml:"title"`
	ShortTitle   string    `toml:"short"` // for lists, e.g. "A3"; optional
	Due          time.Time `toml:"due"`
	Num          any       `toml:"num"` // int64 or string
	GradingNotes string    `toml:"grading_notes"`
	Problems     []Problem `toml:"problems"`
	Code         string    `toml:"code"`

	ID     string            `toml:"-"`
	Course *Course           `toml:"-"`
	Files  map[string][]byte `toml:"-"` // the folder's other files (figures), by slash-separated path
}

// Key identifies the assignment: "cs341/a3" or "adhoc/measure-warmup".
func (a *Assignment) Key() string { return a.Course.ID + "/" + a.ID }

// ShortName is the assignment's short title, or its title if it has none.
func (a *Assignment) ShortName() string { return cmp.Or(a.ShortTitle, a.Title) }

// TotalPoints is what the assignment is out of, and the bonus points
// available on top of that.
func (a *Assignment) TotalPoints() (points, bonus float64) {
	for _, p := range a.Problems {
		if p.Bonus {
			bonus += p.Points
		} else {
			points += p.Points
		}
	}
	return
}

// Content represents course and assignment data.
type Content struct {
	GraderPrompt string    // the global grader.md
	Courses      []*Course // sorted by ID with the ad-hoc pseudo-course last, if it has assignments

	byKey    map[string]*Assignment
	byCourse map[string]*Course
}

func NewContent(graderPrompt string, courses []*Course) *Content {
	c := &Content{
		GraderPrompt: graderPrompt, Courses: courses,
		byKey: map[string]*Assignment{}, byCourse: map[string]*Course{},
	}
	for _, co := range courses {
		c.byCourse[co.ID] = co
		for _, a := range co.Assignments {
			c.byKey[a.Key()] = a
		}
	}
	return c
}

func (c *Content) Assignment(courseID, id string) *Assignment { return c.byKey[courseID+"/"+id] }
func (c *Content) Course(id string) *Course                   { return c.byCourse[id] }

func (c *Content) AllAssignments() []*Assignment {
	var out []*Assignment
	for _, co := range c.Courses {
		out = append(out, co.Assignments...)
	}
	return out
}

// Submission records that a submission was made. What was submitted is in its
// SubmissionContent.
type Submission struct {
	ID          int64
	SubmittedAt time.Time
}

// LatestSubmission returns the newest of subs made no later than cutoff, or
// nil if no such submission exists. It assumes that subs is sorted oldest first.
func LatestSubmission(subs []Submission, cutoff time.Time) *Submission {
	for i := len(subs) - 1; i >= 0; i-- {
		if !subs[i].SubmittedAt.After(cutoff) {
			return &subs[i]
		}
	}
	return nil
}

// FindSubmission returns the submission with the given ID, or nil if no
// such submission exists.
func FindSubmission(subs []Submission, id int64) *Submission {
	for i := range subs {
		if subs[i].ID == id {
			return &subs[i]
		}
	}
	return nil
}

// SubmissionContent is what a student handed in: the .typ source, and any images it uses.
type SubmissionContent struct {
	Source  string
	Answers Answers           // extracted from Source when it was uploaded
	Files   map[string][]byte // slash-separated relative paths
}

// Answers is what a filled-in template has in it, besides the problems.
type Answers struct {
	Preamble  string            // everything before the first problem block
	ByProblem map[string]string // problem id -> answer source; "" if unanswered
}

// AssignmentGradingState is the grading of one assignment, from when it
// starts.
type AssignmentGradingState struct {
	GradedSubmissionID int64 // 0 if nothing was submitted
	GradingStartedAt   time.Time
	ScheduledReturnAt  time.Time // when the student may see the results; fixed when grading starts
	Problems           []*ProblemGradingState
}

// ProblemGradingState is how grading one problem is going.
type ProblemGradingState struct {
	ProblemID string

	// LLMCallCount counts the LLM calls made for the problem that may have
	// been billed, including one in progress. ForceResumeGrading resets it.
	LLMCallCount     int
	LastGradingError string // "" if the last attempt didn't fail
	// GaveUp is whether grading gave up on the problem. Grading it resumes only
	// after ForceResumeGrading.
	GaveUp bool

	Result *ProblemResult // nil until the problem is graded
}

// ProblemResult is the outcome of grading a problem.
type ProblemResult struct {
	EarnedPoints     float64
	FeedbackSummary  string
	FeedbackComments []Comment
}

// Comment is one grader comment. Comment text is conventionally--but not
// guaranteed to be--Typst markup.
type Comment struct {
	Quote     string  `json:"quote"` // exact substring of the answer, or ""
	Comment   string  `json:"comment"`
	Deduction float64 `json:"deduction"`
	Serious   bool    `json:"serious,omitzero"`
}

// Complete reports whether every problem in the assignment has been graded.
func (st *AssignmentGradingState) Complete() bool {
	return !slices.ContainsFunc(st.Problems, func(p *ProblemGradingState) bool { return p.Result == nil })
}

// NeedsAttention reports whether grading gave up on some problem, either
// because it reached the LLM call limit or because of an error that retrying
// wouldn't fix.
func (st *AssignmentGradingState) NeedsAttention() bool {
	return slices.ContainsFunc(st.Problems, func(p *ProblemGradingState) bool {
		return p.Result == nil && p.GaveUp
	})
}

// ResultsVisibleAt reports whether the student may see the results at time t.
func (st *AssignmentGradingState) ResultsVisibleAt(t time.Time) bool {
	return st.Complete() && !t.Before(st.ScheduledReturnAt)
}

func (st *AssignmentGradingState) Problem(id string) *ProblemGradingState {
	for _, p := range st.Problems {
		if p.ProblemID == id {
			return p
		}
	}
	return nil
}

// EarnedPoints returns the total points earned on the problems graded so far,
// including bonus problems.
func (st *AssignmentGradingState) EarnedPoints() float64 {
	var total float64
	for _, p := range st.Problems {
		if p.Result != nil {
			total += p.Result.EarnedPoints
		}
	}
	return total
}
