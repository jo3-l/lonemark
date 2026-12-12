// Package llmgrader grades submissions with an LLM. Worker grades each
// assignment in the background once its deadline passes, one answer at a time
// (bgworker.go). What it sends the LLM and expects back is in prompt.go, the
// providers are in client.go, and every call is logged (calllog.go).
package llmgrader

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"math/rand/v2"
	"slices"
	"time"

	"github.com/jo3-l/lonemark/internal/config"
	"github.com/jo3-l/lonemark/internal/db"
)

// retryAfter is how long to wait before retrying an incomplete grading. It
// doubles with each failed run in a row, up to maxRetryAfter.
const (
	retryAfter    = 10 * time.Minute
	maxRetryAfter = 2 * time.Hour
)

// maxInvalid is how many invalid replies to accept before starting over.
const maxInvalid = 3

// Worker grades assignments in the background, after their deadlines,
// keeping its state and results in the database.
type Worker struct {
	db         *db.DB
	cfg        *config.Config
	log        *log.Logger
	llmCallLog io.Writer
	kick       chan struct{}

	// Overridable for tests.
	Now       func() time.Time
	NewClient func(config.GraderConfig) (Client, error)
}

// NewWorker returns a worker that grades what's in d. cfg selects the LLM and
// the delay before results are returned. Every LLM call is written to
// llmCallLog as a line of JSON.
func NewWorker(d *db.DB, cfg *config.Config, logger *log.Logger, llmCallLog io.Writer) *Worker {
	return &Worker{
		db: d, cfg: cfg, log: logger, llmCallLog: llmCallLog,
		kick:      make(chan struct{}, 1),
		Now:       time.Now,
		NewClient: NewClient,
	}
}

// Kick makes Run recheck deadlines soon, e.g. after content changed.
func (w *Worker) Kick() {
	select {
	case w.kick <- struct{}{}:
	default:
	}
}

// Run grades due assignments until ctx is done.
func (w *Worker) Run(ctx context.Context) {
	timer := time.NewTimer(0)
	defer timer.Stop()
	var retryDelay time.Duration
	for {
		select {
		case <-ctx.Done():
			return
		case <-w.kick:
		case <-timer.C:
		}
		var nextRun time.Time
		nextRun, retryDelay = w.GradeDueAssignments(ctx, retryDelay)
		wait := 24 * time.Hour // nothing pending; a Kick will wake us
		if !nextRun.IsZero() {
			wait = max(nextRun.Sub(w.Now()), time.Second)
			w.log.Printf("grader: next run at %s", nextRun.Local().Format(time.DateTime))
		}
		timer.Reset(wait)
	}
}

// GradeDueAssignments grades every assignment that is past due and not
// completely graded, and returns when to run next (zero: nothing pending).
// Problems it gave up on are left alone until max_calls_per_problem is raised.
//
// lastRetryDelay is the retryDelay returned by the run before: how long to
// wait before retrying what failed, or 0 if nothing did.
func (w *Worker) GradeDueAssignments(ctx context.Context, lastRetryDelay time.Duration) (nextRun time.Time, retryDelay time.Duration) {
	c, _ := w.db.Content()
	if c == nil {
		return time.Time{}, lastRetryDelay
	}
	updateNextRun := func(t time.Time) {
		if nextRun.IsZero() || t.Before(nextRun) {
			nextRun = t
		}
	}
	failed := false
	for _, assignment := range c.AllAssignments() {
		state, err := w.db.GradingState(assignment.Key())
		switch {
		case err != nil:
			w.log.Printf("grader: %v", err)
		case state != nil && !canProgress(state, w.cfg.Grader.MaxCallsPerProblem):
			// do nothing
		case w.Now().Before(assignment.Due):
			updateNextRun(assignment.Due)
		default:
			if err := w.gradeAssignment(ctx, assignment); err != nil {
				w.log.Printf("grader: %s: %v (will retry)", assignment.Key(), err)
				failed = true
			}
		}
		if ctx.Err() != nil {
			return time.Time{}, lastRetryDelay
		}
	}
	if failed {
		retryDelay = min(max(2*lastRetryDelay, retryAfter), maxRetryAfter)
		updateNextRun(w.Now().Add(retryDelay))
	}
	return nextRun, retryDelay
}

// canProgress reports whether grading has a problem left to work on: one that
// is neither graded nor given up.
func canProgress(state *db.AssignmentGradingState, maxCalls int) bool {
	return slices.ContainsFunc(state.Problems, func(ps *db.ProblemGradingState) bool {
		return ps.Result == nil && !gaveUp(ps, maxCalls)
	})
}

// gaveUp reports whether grading ps was given up, and max_calls_per_problem hasn't been
// raised since.
func gaveUp(ps *db.ProblemGradingState, maxCalls int) bool {
	return ps.GaveUpAtCallLimit > 0 && ps.GaveUpAtCallLimit >= maxCalls
}

// gradeAssignment grades one assignment, continuing where it left off if
// grading had started. Problems are saved as they're graded, so a failure
// loses nothing. It returns an error if retrying may help; problems it gave up
// on are logged, and leave the grading incomplete.
func (w *Worker) gradeAssignment(ctx context.Context, assignment *db.Assignment) error {
	plan, err := w.planGrading(assignment)
	if err != nil {
		return err
	}
	return w.execute(ctx, plan)
}

// gradingPlan is what's left to do to grade an assignment.
type gradingPlan struct {
	assignment *db.Assignment // with the points it's graded out of
	source     string         // the whole submission

	start      *db.AssignmentGradingState // the state to start with; nil if grading had started
	unanswered []string                   // problem ids that get 0, without the LLM
	toGrade    []answerToGrade            // what the LLM has to grade
}

type answerToGrade struct {
	problem db.Problem
	answer  string
}

// planGrading works out what's left to do to grade an assignment. It only
// reads from the database.
func (w *Worker) planGrading(assignment *db.Assignment) (*gradingPlan, error) {
	plan := &gradingPlan{}
	state, err := w.db.GradingState(assignment.Key())
	if err != nil {
		return nil, err
	}
	if state == nil {
		subs, err := w.db.Submissions(assignment.Key())
		if err != nil {
			return nil, err
		}
		var submissionID int64 // 0 if nothing was submitted
		if sub := db.LatestSubmission(subs, assignment.Due); sub != nil {
			submissionID = sub.ID
		}
		jitter := time.Duration(rand.Float64() * float64(w.cfg.GradeJitter.Duration))
		state = startState(assignment, submissionID, w.Now(), w.cfg.GradeDelay.Duration+jitter)
		plan.start = state
	}
	plan.assignment = state.WithGradedPoints(assignment)

	var answers map[string]string
	if state.GradedSubmissionID != 0 {
		upload, err := w.db.GetUpload(state.GradedSubmissionID)
		if err != nil {
			return nil, err
		}
		plan.source, answers = upload.Source, upload.Answers.ByProblem
	}
	for _, ps := range state.Problems {
		answer := answers[ps.ProblemID]
		switch {
		case ps.Result != nil || gaveUp(ps, w.cfg.Grader.MaxCallsPerProblem):
			// do nothing
		case answer == "":
			plan.unanswered = append(plan.unanswered, ps.ProblemID)
		default:
			i := slices.IndexFunc(plan.assignment.Problems, func(p db.Problem) bool { return p.ID == ps.ProblemID })
			if i < 0 {
				return nil, fmt.Errorf("problem %s was removed while the assignment is being graded; put it back or regrade", ps.ProblemID)
			}
			plan.toGrade = append(plan.toGrade, answerToGrade{plan.assignment.Problems[i], answer})
		}
	}
	return plan, nil
}

// startState is the state that grading begins with at now. It fixes which
// submission is graded (0: none was made), what each problem is worth, and the
// return time, delay after the deadline.
func startState(a *db.Assignment, submissionID int64, now time.Time, delay time.Duration) *db.AssignmentGradingState {
	state := &db.AssignmentGradingState{
		GradedSubmissionID: submissionID,
		GradingStartedAt:   now,
		ScheduledReturnAt:  a.Due.Add(delay).Truncate(time.Minute),
	}
	for _, p := range a.Problems {
		state.Problems = append(state.Problems, &db.ProblemGradingState{ProblemID: p.ID, MaxPoints: p.Points})
	}
	return state
}

// execute carries out a plan, saving each outcome as it goes. Its errors are
// as gradeAssignment's.
func (w *Worker) execute(ctx context.Context, plan *gradingPlan) error {
	key := plan.assignment.Key()
	if plan.start != nil {
		if err := w.db.StartGrading(key, plan.start); err != nil {
			return err
		}
		w.log.Printf("grader: %s: grading (returns %s)", key, plan.start.ScheduledReturnAt.Local().Format(time.DateTime))
	}
	for _, id := range plan.unanswered {
		if err := w.db.SaveProblemResult(key, id, &db.ProblemResult{FeedbackSummary: "No answer submitted."}); err != nil {
			return err
		}
	}
	if len(plan.toGrade) > 0 {
		client, err := w.NewClient(w.cfg.Grader)
		if err != nil {
			return err
		}
		var firstErr error
		for _, todo := range plan.toGrade {
			err := w.gradeProblem(ctx, client, plan, todo)
			if firstErr == nil {
				firstErr = err
			}
			if ctx.Err() != nil {
				break
			}
		}
		if firstErr != nil {
			return firstErr
		}
	}
	state, err := w.db.GradingState(key)
	if err != nil {
		return err
	}
	if state.Complete() {
		w.log.Printf("grader: %s: done", key)
	}
	return nil
}

// gradeProblem grades one answer and saves the outcome: the result, or why it
// failed. It returns an error if retrying may help.
func (w *Worker) gradeProblem(ctx context.Context, client Client, plan *gradingPlan, todo answerToGrade) error {
	key, p, maxCalls := plan.assignment.Key(), todo.problem, w.cfg.Grader.MaxCallsPerProblem
	feedback, gradingErr := w.gradeAnswer(ctx, client, plan, todo)
	if gradingErr == nil {
		return w.db.SaveProblemResult(key, p.ID, feedback.Result(p.Points))
	}

	state, err := w.db.GradingState(key) // for the calls used by now
	if err != nil {
		return errors.Join(gradingErr, err)
	}
	calls := state.Problem(p.ID).LLMCallCount
	if errors.Is(gradingErr, errFinal) || calls >= maxCalls {
		w.log.Printf("grader: %s: problem %s needs attention, not retrying after %d calls: %v", key, p.ID, calls, gradingErr)
		return w.db.SaveProblemError(key, p.ID, gradingErr.Error(), maxCalls)
	}
	return errors.Join(fmt.Errorf("problem %s: %w", p.ID, gradingErr), w.db.SaveProblemError(key, p.ID, gradingErr.Error(), 0))
}

// gradeAnswer has the LLM grade one answer of a plan. Invalid output is sent
// back to the model with the validation error.
func (w *Worker) gradeAnswer(ctx context.Context, client Client, plan *gradingPlan, todo answerToGrade) (*Feedback, error) {
	req := buildRequest(plan.assignment, todo.problem, plan.source, todo.answer)
	var invalid error // why the last reply was rejected
	for attempt := 1; ; attempt++ {
		reply, err := w.callLLM(ctx, client, plan.assignment.Key(), todo.problem.ID, req)
		if err != nil {
			if invalid != nil {
				err = fmt.Errorf("%w (the reply before was invalid: %v)", err, invalid)
			}
			return nil, err
		}
		var fb *Feedback
		if fb, invalid = parseFeedback(reply.Text); invalid == nil {
			return fb, nil
		}
		if attempt == maxInvalid {
			return nil, fmt.Errorf("invalid grader output after %d tries: %v", attempt, invalid)
		}
		req.Messages = append(req.Messages,
			Message{"assistant", reply.Text},
			Message{"user", "That response was invalid: " + invalid.Error() + "\nReply again with only the JSON object."})
	}
}

// callLLM makes one LLM call for a problem, unless it has used up its
// max_calls_per_problem. This is what caps the cost of grading, so every call must go
// through it. The call is counted in the database before it's made, so neither
// retries nor restarts reset the count. Calls the provider rejected are free
// and don't count.
func (w *Worker) callLLM(ctx context.Context, client Client, key, problemID string, req Request) (Reply, error) {
	if err := ctx.Err(); err != nil {
		return Reply{}, err
	}
	maxCalls := w.cfg.Grader.MaxCallsPerProblem
	callNumber, err := w.db.StartLLMCall(key, problemID, maxCalls)
	if err != nil {
		return Reply{}, err // a call that can't be counted isn't made
	}
	if callNumber == 0 {
		return Reply{}, fmt.Errorf("%w: all %d calls used", errFinal, maxCalls)
	}
	reply, err := client.Complete(ctx, req)
	w.logCall(key, problemID, callNumber, reply, err)

	callsUsed := 1 + reply.ExtraCalls
	if errors.Is(err, errRejected) {
		callsUsed--
	}
	return reply, errors.Join(err, w.db.FinishLLMCall(key, problemID, callsUsed))
}
