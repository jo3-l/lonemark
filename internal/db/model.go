package db

import (
	"cmp"
	"slices"
	"strconv"
	"time"
)

// AdhocID is the pseudo-course that holds assignments not in a course.
const AdhocID = "adhoc"

type Course struct {
	ID           string // "cs341"
	Name         string
	Code         string // "CS 341"; "" if it has none
	GraderPrompt string // "" to use the default
}

type Problem struct {
	ID             string // "2(a)"
	Points         float64
	Bonus          bool
	Statement      string // Typst markup
	ShortStatement string // Typst markup; "" to show the statement
	GradingNotes   string
}

// SiteStatement is the Typst markup the site shows for the problem. The
// template and the grader always use the full statement.
func (p *Problem) SiteStatement() string { return cmp.Or(p.ShortStatement, p.Statement) }

type Assignment struct {
	ID           string // "a3"
	Course       *Course
	Title        string
	ShortTitle   string // for lists, e.g. "A3"; "" if it has none
	Due          time.Time
	Num          any    // int64 or string; nil if it has none
	Code         string // "" to use the course's; see HeaderCode
	GradingNotes string
	Problems     []Problem
}

// ParseNum returns an assignment's Num as someone typed it: an integer if it is
// one, or nil if it's empty.
func ParseNum(s string) any {
	if s == "" {
		return nil
	}
	if n, err := strconv.ParseInt(s, 10, 64); err == nil {
		return n
	}
	return s
}

// Key identifies the assignment: "cs341/a3" or "adhoc/measure-warmup".
func (a *Assignment) Key() string { return a.Course.ID + "/" + a.ID }

// HeaderCode is the course code that the assignment's Typst header shows.
func (a *Assignment) HeaderCode() string { return cmp.Or(a.Code, a.Course.Code) }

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

// Submission records that a submission was made. What was submitted is in its
// SubmissionContent.
type Submission struct {
	ID          int64
	SubmittedAt time.Time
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
	GradedSubmission  *Submission // nil if nothing was submitted
	GradingStartedAt  time.Time
	ScheduledReturnAt time.Time // when the student may see the results; fixed when grading starts
	Problems          []*ProblemGradingState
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
