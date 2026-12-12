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
	ID           string  `toml:"id"`
	Points       float64 `toml:"points"`
	Statement    string  `toml:"statement"`
	GradingNotes string  `toml:"grading_notes"`
	Bonus        bool    `toml:"bonus"` // adds to the score but not to the total it's out of

	// ShortStatement is shown on the site instead of Statement, e.g. the
	// problem's name. Typst markup, optional.
	ShortStatement string `toml:"short"`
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

// Key identifies an assignment: "cs341/a3" or "adhoc/measure-warmup".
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

// Content is everything authored: the courses and their assignments.
type Content struct {
	GraderPrompt string    // the global grader.md
	Courses      []*Course // sorted by ID; the ad-hoc pseudo-course last, if it has assignments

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

type Submission struct {
	ID          int64
	SubmittedAt time.Time
}

// LatestSubmission returns the newest of subs made no later than cutoff, or
// nil. It assumes that subs is sorted oldest first.
func LatestSubmission(subs []Submission, cutoff time.Time) *Submission {
	for i := len(subs) - 1; i >= 0; i-- {
		if !subs[i].SubmittedAt.After(cutoff) {
			return &subs[i]
		}
	}
	return nil
}

// FindSubmission returns the submission with the given ID, or nil.
func FindSubmission(subs []Submission, id int64) *Submission {
	for i := range subs {
		if subs[i].ID == id {
			return &subs[i]
		}
	}
	return nil
}

// Upload is what a student handed in: the .typ source, and any images it uses.
type Upload struct {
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
	MaxPoints float64 // fixed when grading starts

	// LLMCallCount counts the LLM calls made for the problem that may have
	// been billed, including one in progress.
	LLMCallCount     int
	LastGradingError string // "" if the last attempt didn't fail
	// GaveUpAtCallLimit is the max_calls_per_problem in effect when grading
	// the problem was given up; 0 if it wasn't. Grading resumes once
	// max_calls_per_problem is higher.
	GaveUpAtCallLimit int

	Result *ProblemResult // nil until the problem is graded
}

// ProblemResult is the outcome of grading a problem.
type ProblemResult struct {
	EarnedPoints     float64
	FeedbackSummary  string
	FeedbackComments []Comment
}

// Comment is one grader comment. Comment text is Typst markup.
type Comment struct {
	Quote     string  `json:"quote"` // exact substring of the answer, or ""
	Comment   string  `json:"comment"`
	Deduction float64 `json:"deduction"`
	Serious   bool    `json:"serious,omitempty"`
}

// Complete reports whether every problem is graded.
func (st *AssignmentGradingState) Complete() bool {
	return !slices.ContainsFunc(st.Problems, func(p *ProblemGradingState) bool { return p.Result == nil })
}

// NeedsAttention reports whether grading gave up on some problem, so it can't
// complete by itself.
func (st *AssignmentGradingState) NeedsAttention() bool {
	return slices.ContainsFunc(st.Problems, func(p *ProblemGradingState) bool {
		return p.Result == nil && p.GaveUpAtCallLimit > 0
	})
}

// Returned reports whether the results are visible at time now.
func (st *AssignmentGradingState) Returned(now time.Time) bool {
	return st.Complete() && !now.Before(st.ScheduledReturnAt)
}

func (st *AssignmentGradingState) Problem(id string) *ProblemGradingState {
	for _, p := range st.Problems {
		if p.ProblemID == id {
			return p
		}
	}
	return nil
}

// Totals is the score on a, including points earned on bonus problems, and
// what it's out of, which excludes them. So score can exceed points.
func (st *AssignmentGradingState) Totals(a *Assignment) (score, points float64) {
	bonus := map[string]bool{}
	for _, p := range a.Problems {
		bonus[p.ID] = p.Bonus
	}
	for _, p := range st.Problems {
		if p.Result != nil {
			score += p.Result.EarnedPoints
		}
		if !bonus[p.ProblemID] {
			points += p.MaxPoints
		}
	}
	return
}

// WithGradedPoints returns a with the points its problems are graded out of,
// which may have been edited since.
func (st *AssignmentGradingState) WithGradedPoints(a *Assignment) *Assignment {
	out := *a
	out.Problems = slices.Clone(a.Problems)
	for i := range out.Problems {
		if p := st.Problem(out.Problems[i].ID); p != nil {
			out.Problems[i].Points = p.MaxPoints
		}
	}
	return &out
}
