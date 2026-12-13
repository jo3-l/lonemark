// Package llmgrader implements a provider-agnostic interface to LLMs and a
// background worker that grades each due assignment using the LLM interface,
// one answer at a time.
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

// initialRetryDelay is how long to wait before retrying an incomplete grading.
// The delay doubles with each failed run in a row, up to maxRetryDelay.
const (
	initialRetryDelay = 10 * time.Minute
	maxRetryDelay     = 2 * time.Hour
)

// Worker grades assignments in the background, after their deadlines,
// keeping its state and results in the database.
type Worker struct {
	db            *db.DB
	cfg           *config.Config
	defaultPrompt string // for courses without their own
	log           *log.Logger
	llmCallLog    io.Writer

	// Overridable for tests.
	Now       func() time.Time
	NewClient func(config.GraderConfig) (Client, error)
}

// NewWorker returns a worker that grades what's in d. cfg selects the LLM and
// the delay before results are returned. defaultPrompt is the grader prompt for
// courses without their own. Every LLM call is written to llmCallLog as a line
// of JSON.
func NewWorker(d *db.DB, cfg *config.Config, defaultPrompt string, logger *log.Logger, llmCallLog io.Writer) *Worker {
	return &Worker{
		db: d, cfg: cfg, defaultPrompt: defaultPrompt, log: logger, llmCallLog: llmCallLog,
		Now:       time.Now,
		NewClient: NewClient,
	}
}

// Run grades due assignments until ctx is done.
func (w *Worker) Run(ctx context.Context) {
	const defaultWait = 24 * time.Hour

	timer := time.NewTimer(0)
	defer timer.Stop()
	failedRuns := 0 // how many runs in a row have failed
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		}
		nextRun, failed := w.GradeDueAssignments(ctx, failedRuns)
		if failed {
			failedRuns++
		} else {
			failedRuns = 0
		}
		wait := defaultWait
		if !nextRun.IsZero() {
			wait = max(nextRun.Sub(w.Now()), time.Second)
			w.log.Printf("grader: next run at %s", nextRun.Local().Format(time.DateTime))
		}
		timer.Reset(wait)
	}
}

// GradeDueAssignments grades every assignment that is past due and not
// completely graded. Problems it gave up on are left alone until they are reset
// with db.ForceResumeGrading.
//
// The return value nextRun indicates when to call GradeDueAssignments again, or
// the zero time if no assignment is waiting to be graded. The return value
// failed indicates whether grading an assignment failed in a way that retrying
// may fix; in such case the delay until nextRun is computed dynamically based
// on the number of previously failed runs.
func (w *Worker) GradeDueAssignments(ctx context.Context, prevFailedRuns int) (nextRun time.Time, failed bool) {
	assignments, err := w.db.AllAssignments()
	if err != nil {
		w.log.Printf("grader: %v (will retry)", err)
		return w.Now().Add(retryDelay(prevFailedRuns)), true
	}
	updateNextRun := func(t time.Time) {
		if nextRun.IsZero() || t.Before(nextRun) {
			nextRun = t
		}
	}
	for _, assignment := range assignments {
		state, err := w.db.GradingState(assignment.Key())
		switch {
		case err != nil:
			w.log.Printf("grader: %v (will retry)", err)
			failed = true
		case state != nil && len(problemsToGrade(state)) == 0:
			// nothing to do
		case w.Now().Before(assignment.Due):
			updateNextRun(assignment.Due)
		default:
			err = w.startOrResumeGrading(ctx, assignment, state)
			if err != nil {
				w.log.Printf("grader: %s: %v (will retry)", assignment.Key(), err)
				failed = true
			}
		}
		if ctx.Err() != nil {
			return time.Time{}, failed
		}
	}
	if failed {
		updateNextRun(w.Now().Add(retryDelay(prevFailedRuns)))
	}
	return nextRun, failed
}

func retryDelay(prevFailedRuns int) time.Duration {
	delay := initialRetryDelay
	for range prevFailedRuns {
		delay = min(2*delay, maxRetryDelay)
	}
	return delay
}

// problemsToGrade returns the problems that are neither graded nor given up.
func problemsToGrade(state *db.AssignmentGradingState) []*db.ProblemGradingState {
	var toGrade []*db.ProblemGradingState
	for _, ps := range state.Problems {
		if ps.Result == nil && !ps.GaveUp {
			toGrade = append(toGrade, ps)
		}
	}
	return toGrade
}

// startOrResumeGrading grades an assignment, continuing from state, or from a new
// state if state is nil. It returns an error if retrying may help.
func (w *Worker) startOrResumeGrading(ctx context.Context, assignment *db.Assignment, state *db.AssignmentGradingState) error {
	var err error
	if state == nil {
		state, err = w.initGradingState(assignment)
		if err != nil {
			return err
		}
	}
	err = w.gradeAssignment(ctx, assignment, state)
	if err != nil {
		return err
	}
	w.log.Printf("grader: %s: finished", assignment.Key())
	return nil
}

// gradeAssignment grades the problems of an assignment that still need grading
// according to state. The input state is not mutated. It returns an error if
// retrying may help; otherwise one may assume every problem is either graded or
// given up.
func (w *Worker) gradeAssignment(ctx context.Context, assignment *db.Assignment, state *db.AssignmentGradingState) error {
	assignmentKey := assignment.Key()
	if state.GradedSubmission == nil {
		// The student submitted nothing.
		for _, ps := range problemsToGrade(state) {
			err := w.markUnanswered(assignmentKey, ps.ProblemID)
			if err != nil {
				return err
			}
		}
		return nil
	}

	submission, err := w.db.SubmissionContent(state.GradedSubmission.ID)
	if err != nil {
		return err
	}
	var answered []db.Problem // for the LLM to grade
	for _, ps := range problemsToGrade(state) {
		if submission.Answers.ByProblem[ps.ProblemID] == "" {
			err = w.markUnanswered(assignmentKey, ps.ProblemID)
			if err != nil {
				return err
			}
			continue
		}
		i := slices.IndexFunc(assignment.Problems, func(p db.Problem) bool { return p.ID == ps.ProblemID })
		if i < 0 {
			return fmt.Errorf("problem %s was removed while the assignment is being graded; put it back or regrade", ps.ProblemID)
		}
		answered = append(answered, assignment.Problems[i])
	}

	return w.gradeAnswers(ctx, assignment, submission, answered)
}

// markUnanswered saves a score of 0 for a problem without an answer.
func (w *Worker) markUnanswered(assignmentKey, problemID string) error {
	return w.db.SaveProblemResult(assignmentKey, problemID, &db.ProblemResult{FeedbackSummary: "No answer submitted."})
}

// initGradingState saves and returns the state that grading an assignment begins
// with. The submission to grade is the latest one.
func (w *Worker) initGradingState(assignment *db.Assignment) (*db.AssignmentGradingState, error) {
	submission, err := w.db.LatestSubmission(assignment.Key())
	if err != nil {
		return nil, err
	}
	jitter := time.Duration(rand.Float64() * float64(w.cfg.GradeJitter.Duration))
	state := &db.AssignmentGradingState{
		GradedSubmission:  submission,
		GradingStartedAt:  w.Now(),
		ScheduledReturnAt: assignment.Due.Add(w.cfg.GradeDelay.Duration + jitter).Truncate(time.Minute),
	}
	for _, p := range assignment.Problems {
		state.Problems = append(state.Problems, &db.ProblemGradingState{ProblemID: p.ID})
	}
	err = w.db.StartGrading(assignment.Key(), state)
	if err != nil {
		return nil, err
	}
	w.log.Printf("grader: %s: grading (returns %s)", assignment.Key(), state.ScheduledReturnAt.Local().Format(time.DateTime))
	return state, nil
}

// gradeAnswers grades a submission's answers to the given problems with the LLM.
func (w *Worker) gradeAnswers(ctx context.Context, assignment *db.Assignment, submission *db.SubmissionContent, problems []db.Problem) error {
	if len(problems) == 0 {
		return nil
	}

	client, err := w.NewClient(w.cfg.Grader)
	if err != nil {
		return err
	}
	var errs []error // keep going after an error, to grade all the answers
	for _, problem := range problems {
		if ctx.Err() != nil {
			errs = append(errs, ctx.Err())
			break
		}

		req := buildRequest(w.defaultPrompt, assignment, problem, submission.Source, submission.Answers.ByProblem[problem.ID])
		errs = append(errs, w.gradeAnswer(ctx, client, assignment.Key(), problem, req))
	}
	return errors.Join(errs...)
}

// gradeAnswer grades the answer to one problem by sending req to the LLM, and
// saves the outcome: the result, or why grading failed. It returns an error if
// retrying may help.
func (w *Worker) gradeAnswer(ctx context.Context, client Client, assignmentKey string, problem db.Problem, req Request) error {
	feedback, err := w.requestFeedback(ctx, client, assignmentKey, problem.ID, req)
	if err != nil {
		return w.saveFailure(assignmentKey, problem.ID, err)
	}
	return w.db.SaveProblemResult(assignmentKey, problem.ID, feedback.ToResult(problem.Points))
}

// saveFailure saves that grading a problem failed with gradingErr, and gives up
// on the problem if retrying can't help or its LLM calls are used up. It returns
// an error if retrying may help.
func (w *Worker) saveFailure(assignmentKey, problemID string, gradingErr error) error {
	calls, err := w.db.LLMCallCount(assignmentKey, problemID)
	if err != nil {
		return errors.Join(gradingErr, err)
	}
	gaveUp := errors.Is(gradingErr, errFinal) || calls >= w.cfg.Grader.MaxCallsPerProblem
	err = w.db.SaveProblemError(assignmentKey, problemID, gradingErr.Error(), gaveUp)
	if gaveUp {
		w.log.Printf("grader: %s: problem %s needs attention, gave up after %d calls: %v (to retry, stop the server and run \"lonemark retry-grading %s\")", assignmentKey, problemID, calls, gradingErr, assignmentKey)
		return err
	}
	return errors.Join(fmt.Errorf("problem %s: %w", problemID, gradingErr), err)
}

// requestFeedback sends req to the LLM and returns the feedback in its reply. If
// the reply is invalid, it asks again until the problem's LLM calls are used up.
func (w *Worker) requestFeedback(ctx context.Context, client Client, assignmentKey, problemID string, req Request) (*Feedback, error) {
	var invalidReplyErr error // what was wrong with the previous reply
	for {
		reply, err := w.callLLM(ctx, client, assignmentKey, problemID, req)
		if err != nil {
			if invalidReplyErr != nil {
				err = fmt.Errorf("%w (the previous reply was invalid: %v)", err, invalidReplyErr)
			}
			return nil, err
		}
		feedback, err := parseFeedback(reply.Text)
		if err == nil {
			return feedback, nil
		}
		w.log.Printf("grader: %s: problem %s: invalid reply: %v", assignmentKey, problemID, err)
		invalidReplyErr = err
		req.Messages = append(req.Messages,
			Message{"assistant", reply.Text},
			Message{"user", "That response was invalid: " + err.Error() + "\nReply again with only the JSON object."})
	}
}

// callLLM makes one LLM call for a problem, unless it has used up its max_calls_per_problem.
func (w *Worker) callLLM(ctx context.Context, client Client, assignmentKey, problemID string, req Request) (Reply, error) {
	if ctx.Err() != nil {
		return Reply{}, ctx.Err()
	}
	maxCalls := w.cfg.Grader.MaxCallsPerProblem
	callNumber, err := w.db.StartLLMCall(assignmentKey, problemID, maxCalls)
	if errors.Is(err, db.ErrLLMCallLimit) {
		return Reply{}, fmt.Errorf("%w: all %d calls used", errFinal, maxCalls)
	}
	if err != nil {
		return Reply{}, err
	}
	reply, err := client.Complete(ctx, req)
	w.logCall(assignmentKey, problemID, callNumber, reply, err)

	delta := reply.ExtraCalls
	if errors.Is(err, errRejected) {
		delta--
	}
	return reply, errors.Join(err, w.db.AdjustLLMCallCount(assignmentKey, problemID, delta))
}
