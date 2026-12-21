package llmgrader

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"errors"
	"io"
	"log"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/jo3-l/lonemark/internal/assignmenttypst"
	"github.com/jo3-l/lonemark/internal/config"
	"github.com/jo3-l/lonemark/internal/db"
)

// fakeLLM answers every request the same way, or fails.
type fakeLLM struct {
	calls int
	fail  bool
	text  string // if set, the reply
	err   error  // if set, returned with the reply
}

func (p *fakeLLM) Complete(ctx context.Context, r Request) (Reply, error) {
	p.calls++
	if p.fail {
		return Reply{}, io.ErrUnexpectedEOF
	}
	text := p.text
	if text == "" {
		text = `{"summary":"fine","comments":[{"quote":"","comment":"gap","deduction":1}]}`
	}
	return Reply{Text: text, Usage: Usage{OutputTokens: 100}}, p.err
}

var due = time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)

// problem returns a problem worth 5 points.
func problem(id string) db.Problem { return db.Problem{ID: id, Points: 5, Statement: "Prove it."} }

// workerTest is a worker with a real database and one assignment, c/a1, that
// is due at due. The clock starts when it can first be graded.
type workerTest struct {
	*Worker
	t   *testing.T
	cfg *config.Config
	llm *fakeLLM
	now time.Time
}

// newWorkerTest makes an assignment with the given problems.
func newWorkerTest(t *testing.T, llm *fakeLLM, problems ...db.Problem) *workerTest {
	wt := &workerTest{
		t: t, llm: llm, now: due.Add(gradingGracePeriod),
		cfg: &config.Config{Grader: config.GraderConfig{DefaultPrompt: "Grade.", MaxCallsPerProblem: 3}},
	}
	dbPath := filepath.Join(t.TempDir(), "lonemark.db")
	if _, err := db.CreateSQLiteDB(dbPath); err != nil {
		t.Fatal(err)
	}
	d, err := db.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	wt.restart(d)
	if err := d.SaveCourse(&db.Course{ID: "c", Name: "Course"}); err != nil {
		t.Fatal(err)
	}
	a := &db.Assignment{ID: "a1", Course: &db.Course{ID: "c"}, Title: "A", Due: due, Problems: problems}
	if err := d.CreateAssignment(a, nil, due.Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	return wt
}

// newAnsweredTest has one problem, answered an hour before the deadline.
func newAnsweredTest(t *testing.T, llm *fakeLLM) *workerTest {
	wt := newWorkerTest(t, llm, problem("1"))
	wt.submit("#solution[ My proof. ]", due.Add(-time.Hour))
	return wt
}

// run grades what's due, as the worker's loop does.
func (wt *workerTest) run() { wt.GradeDueAssignments(context.Background()) }

// restart replaces the worker, keeping only what's stored.
func (wt *workerTest) restart(d *db.DB) {
	wt.Worker = NewWorker(d, wt.cfg, log.New(io.Discard, "", 0), io.Discard)
	wt.Now = func() time.Time { return wt.now }
	wt.NewClient = func(config.GraderConfig) (Client, error) { return wt.llm, nil }
}

// replaceProblems replaces the assignment's problems.
func (wt *workerTest) replaceProblems(problems ...db.Problem) {
	wt.t.Helper()
	a := wt.assignment()
	a.Problems = problems
	if err := wt.db.UpdateAssignment(a, nil, wt.now); err != nil {
		wt.t.Fatal(err)
	}
}

func (wt *workerTest) assignment() *db.Assignment {
	wt.t.Helper()
	a, err := wt.db.Assignment("c/a1")
	if err != nil {
		wt.t.Fatal(err)
	}
	return a
}

// submit hands in the template with its first answer filled in.
func (wt *workerTest) submit(answer string, at time.Time) db.Submission {
	wt.t.Helper()
	a := wt.assignment()
	src := strings.Replace(assignmenttypst.Template(a), assignmenttypst.EmptySolution, answer, 1)
	answers, err := assignmenttypst.CutAnswers(a, src)
	if err != nil {
		wt.t.Fatal(err)
	}
	sub, err := wt.db.SaveSubmission(a.Key(), &db.SubmissionContent{Source: src, Answers: answers}, at)
	if err != nil {
		wt.t.Fatal(err)
	}
	return sub
}

// submission returns the latest submission.
func (wt *workerTest) submission() *db.Submission {
	wt.t.Helper()
	latest, err := wt.db.LatestSubmission("c/a1")
	if err != nil || latest == nil {
		wt.t.Fatalf("latest submission = %v, %v", latest, err)
	}
	return latest
}

// state reads the stored state of the latest submission.
func (wt *workerTest) state() *db.SubmissionGradingState {
	wt.t.Helper()
	state, err := wt.db.GradingState(wt.submission().ID)
	if err != nil {
		wt.t.Fatal(err)
	}
	return state
}

func TestGrade(t *testing.T) {
	bonus := problem("2")
	bonus.Bonus = true
	g := newWorkerTest(t, &fakeLLM{fail: true}, problem("1"), bonus)
	g.cfg.GradeDelay = config.Duration{Duration: time.Hour}
	g.submit("#solution[]", due.Add(-time.Hour))
	g.submit("#solution[ My proof. ]", due.Add(-time.Minute))

	// During the grace period: grading doesn't start.
	g.now = due.Add(gradingGracePeriod - time.Second)
	g.run()
	if st := g.state(); st != nil {
		t.Fatalf("grading started early: %+v", st)
	}

	// The LLM fails: a partial result is kept.
	g.now = due.Add(gradingGracePeriod)
	g.run()
	st := g.state()
	if st == nil || st.Complete() || st.Problem("1").Result != nil || st.Problem("2").Result == nil {
		t.Fatalf("partial state wrong: %+v", st)
	}
	returnAt := st.ScheduledReturnAt

	// The LLM recovers: the result completes with the same return time.
	g.llm.fail = false
	g.run()
	st = g.state()
	if !st.Complete() || !st.ScheduledReturnAt.Equal(returnAt) {
		t.Fatalf("state: %+v", st)
	}
	if got := st.Problem("1").Result.EarnedPoints; got != 4 {
		t.Fatalf("earned %v, want 4", got)
	}
	if st.ResultsVisibleAt(due.Add(30*time.Minute)) || !st.ResultsVisibleAt(due.Add(2*time.Hour)) {
		t.Fatal("return time not respected")
	}
	if g.llm.calls != 2 {
		t.Fatalf("calls = %d, want 2 (problem 2 is unanswered)", g.llm.calls)
	}
}

// A resubmission is graded from scratch, and its results are returned after a
// delay that counts from when it was made. The original's results are kept.
func TestGradeResubmission(t *testing.T) {
	wt := newAnsweredTest(t, &fakeLLM{})
	wt.cfg.GradeDelay = config.Duration{Duration: time.Hour}
	wt.run()
	original, originalState := wt.submission(), wt.state()

	resubmittedAt := due.Add(48 * time.Hour)
	wt.now = resubmittedAt
	content := &db.SubmissionContent{Answers: db.Answers{ByProblem: map[string]string{"1": "My new proof."}}}
	if _, err := wt.db.SaveResubmission("c/a1", content, wt.now); err != nil {
		t.Fatal(err)
	}
	var prompt string
	wt.NewClient = func(config.GraderConfig) (Client, error) {
		return clientFunc(func(ctx context.Context, r Request) (Reply, error) {
			prompt = r.Messages[0].Text
			return wt.llm.Complete(ctx, r)
		}), nil
	}
	wt.run()
	wt.run()
	st := wt.state()
	if !st.Complete() || wt.llm.calls != 2 || !strings.Contains(prompt, "My new proof.") {
		t.Errorf("%d calls, state %+v, prompt %q; want the new answer graded once", wt.llm.calls, st, prompt)
	}
	if want := resubmittedAt.Add(time.Hour); !st.ScheduledReturnAt.Equal(want) {
		t.Errorf("results are returned at %v, want %v", st.ScheduledReturnAt, want)
	}
	if got, err := wt.db.GradingState(original.ID); err != nil || !reflect.DeepEqual(got, originalState) {
		t.Errorf("the original's grading state = %+v, %v; want %+v", got, err, originalState)
	}
}

// However grading fails and however often the server restarts, a problem gets at
// most max_calls_per_problem calls until it's reset.
func TestCallCap(t *testing.T) {
	tests := []struct {
		name       string
		llm        *fakeLLM
		calls      int
		savedError string
	}{
		{"invalid output", &fakeLLM{text: "not json"}, 3, "no JSON object found"},
		{"unknown errors", &fakeLLM{fail: true}, 3, io.ErrUnexpectedEOF.Error()},
		{"truncated or refused", &fakeLLM{text: "{", err: ErrFinal}, 1, ErrFinal.Error()},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			wt := newAnsweredTest(t, tc.llm)
			for range 20 {
				wt.restart(wt.db)
				wt.run()
			}
			st := wt.state()
			if wt.llm.calls != tc.calls || st.Problem("1").LLMCallCount != tc.calls {
				t.Errorf("made %d calls and counted %d, want %d", wt.llm.calls, st.Problem("1").LLMCallCount, tc.calls)
			}
			if !st.NeedsAttention() || st.Complete() {
				t.Errorf("state = %+v; want it to need attention", st)
			}
			if got := st.Problem("1").LastGradingError; !strings.Contains(got, tc.savedError) {
				t.Errorf("saved error = %q, want it to mention %q", got, tc.savedError)
			}

			// Resetting it resumes grading, with as many calls again.
			wt.llm.fail, wt.llm.text, wt.llm.err = false, "", nil
			if n, err := wt.db.ForceResumeGrading(wt.submission().ID); n != 1 || err != nil {
				t.Fatalf("ForceResumeGrading = %v, %v; want 1", n, err)
			}
			wt.restart(wt.db)
			wt.run()
			if st := wt.state(); !st.Complete() || st.NeedsAttention() || wt.llm.calls != tc.calls+1 || st.Problem("1").LLMCallCount != 1 {
				t.Errorf("after resetting: %d calls, state %+v", wt.llm.calls, st)
			}
		})
	}
}

// Rejected requests cost nothing, so they're retried for as long as it takes.
func TestRejectedCallsAreFree(t *testing.T) {
	wt := newAnsweredTest(t, &fakeLLM{err: ErrRejected})
	for range 6 {
		wt.run()
	}
	if ps := wt.state().Problem("1"); wt.llm.calls != 6 || ps.LLMCallCount != 0 || ps.GaveUp {
		t.Errorf("made %d calls, want 6 uncounted ones: %+v", wt.llm.calls, ps)
	}
	wt.llm.err = nil
	wt.run()
	if st := wt.state(); !st.Complete() {
		t.Errorf("didn't recover: %+v", st)
	}
}

// A call is in the stored state before it's made, in case of a crash.
func TestCallSavedFirst(t *testing.T) {
	wt := newAnsweredTest(t, &fakeLLM{})
	stored := -1
	wt.NewClient = func(config.GraderConfig) (Client, error) {
		return clientFunc(func(ctx context.Context, r Request) (Reply, error) {
			stored = wt.state().Problem("1").LLMCallCount
			return wt.llm.Complete(ctx, r)
		}), nil
	}
	wt.run()
	if stored != 1 {
		t.Errorf("stored count during the first call = %d, want 1", stored)
	}
}

type clientFunc func(context.Context, Request) (Reply, error)

func (f clientFunc) Complete(ctx context.Context, r Request) (Reply, error) { return f(ctx, r) }

// Answers are graded against the current assignment, even if the statement was
// edited after submitting.
func TestGradeEditedAssignment(t *testing.T) {
	wt := newAnsweredTest(t, &fakeLLM{})
	edited := problem("1")
	edited.Statement = "Prove it carefully."
	wt.replaceProblems(edited)

	var prompt string
	wt.NewClient = func(config.GraderConfig) (Client, error) {
		return clientFunc(func(ctx context.Context, r Request) (Reply, error) {
			prompt = r.Messages[0].Text
			return wt.llm.Complete(ctx, r)
		}), nil
	}
	wt.run()
	if st := wt.state(); !st.Complete() {
		t.Fatalf("state = %+v", st)
	}
	for _, want := range []string{"Prove it carefully.", "<answer>\n#solution[ My proof. ]\n</answer>"} {
		if !strings.Contains(prompt, want) {
			t.Errorf("the grader didn't get %q:\n%s", want, prompt)
		}
	}
}

// If an assignment is regraded during an LLM call, the reply to that call isn't
// saved, and the next run starts over.
func TestRegradeDuringCall(t *testing.T) {
	wt := newAnsweredTest(t, &fakeLLM{})
	wt.NewClient = func(config.GraderConfig) (Client, error) {
		return clientFunc(func(ctx context.Context, r Request) (Reply, error) {
			if wt.llm.calls == 0 {
				if ok, err := wt.db.DeleteGradingState(wt.submission().ID); !ok || err != nil {
					t.Errorf("DeleteGradingState = %v, %v", ok, err)
				}
			}
			return wt.llm.Complete(ctx, r)
		}), nil
	}
	wt.run()
	if st, err := wt.db.GradingState(wt.submission().ID); st != nil || err != nil {
		t.Errorf("after the interrupted run: state %+v, %v; want none", st, err)
	}
	wt.run()
	if st := wt.state(); !st.Complete() || wt.llm.calls != 2 {
		t.Errorf("after the next run: %d calls, state %+v", wt.llm.calls, st)
	}
}

// With nothing submitted, there is nothing to grade.
func TestNothingSubmitted(t *testing.T) {
	wt := newWorkerTest(t, &fakeLLM{}, problem("1"), problem("2"))
	var logged bytes.Buffer
	wt.log.SetOutput(&logged)
	wt.run()
	if wt.llm.calls != 0 || logged.Len() > 0 {
		t.Errorf("%d calls, logged %q; want neither", wt.llm.calls, logged.String())
	}
}

// An assignment edited while another is being graded is graded as edited.
func TestEditedDuringRun(t *testing.T) {
	wt := newAnsweredTest(t, &fakeLLM{})
	second := &db.Assignment{ID: "a2", Course: &db.Course{ID: "c"}, Title: "B", Due: due, Problems: []db.Problem{problem("1")}}
	if err := wt.db.CreateAssignment(second, nil, due.Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	content := &db.SubmissionContent{Answers: db.Answers{ByProblem: map[string]string{"1": "one"}}}
	if _, err := wt.db.SaveSubmission("c/a2", content, due.Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	var prompts []string
	wt.NewClient = func(config.GraderConfig) (Client, error) {
		return clientFunc(func(ctx context.Context, r Request) (Reply, error) {
			prompts = append(prompts, r.Messages[0].Text)
			edited := *second
			edited.Problems = []db.Problem{problem("1")}
			edited.Problems[0].Statement = "Prove it carefully."
			if err := wt.db.UpdateAssignment(&edited, nil, wt.now); err != nil {
				t.Error(err)
			}
			return wt.llm.Complete(ctx, r)
		}), nil
	}
	wt.run()
	if len(prompts) != 2 || !strings.Contains(prompts[1], "Prove it carefully.") {
		t.Errorf("the grader got %q; want the second assignment's prompt to have its new statement", prompts)
	}
}

// Without a usable provider nothing is lost or counted, and it's retried.
func TestNoProvider(t *testing.T) {
	wt := newAnsweredTest(t, &fakeLLM{})
	wt.NewClient = NewClient
	wt.run()
	if st := wt.state(); st.Complete() || st.NeedsAttention() || st.Problem("1").LLMCallCount != 0 {
		t.Errorf("state = %+v", st)
	}
}

func TestCallLog(t *testing.T) {
	wt := newAnsweredTest(t, &fakeLLM{text: "not json"})
	var buf bytes.Buffer
	wt.llmCallLog = &buf
	wt.run()
	lines := strings.Split(strings.TrimSpace(buf.String()), "\n")
	if len(lines) != 3 {
		t.Fatalf("%d lines, want one per call:\n%s", len(lines), buf.String())
	}
	var rec callRecord
	if err := json.Unmarshal([]byte(lines[1]), &rec); err != nil {
		t.Fatal(err)
	}
	if rec.AssignmentID != "c/a1" || rec.ProblemID != "1" || rec.CallNumber != 2 || rec.Usage.OutputTokens != 100 || rec.ResponseText != "not json" {
		t.Errorf("record = %+v", rec)
	}
}

// Only answered problems that are neither graded nor given up go to the LLM.
func TestResumeGrading(t *testing.T) {
	wt := newWorkerTest(t, &fakeLLM{}, problem("1"), problem("2"), problem("3"), problem("4"))
	answers := map[string]string{"1": "one", "2": "two", "3": "", "4": "four"}
	_, err := wt.db.SaveSubmission("c/a1", &db.SubmissionContent{Answers: db.Answers{ByProblem: answers}}, due.Add(-time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	_, err = wt.initGradingState(wt.assignment(), wt.submission())
	if err != nil {
		t.Fatal(err)
	}
	err = wt.db.SaveProblemResult(wt.submission().ID, "1", &db.ProblemResult{EarnedPoints: 5, FeedbackSummary: "graded before"})
	if err != nil {
		t.Fatal(err)
	}
	err = wt.db.SaveProblemError(wt.submission().ID, "2", "bad", true)
	if err != nil {
		t.Fatal(err)
	}

	wt.run()
	if wt.llm.calls != 1 {
		t.Errorf("made %d calls, want 1 (for problem 4)", wt.llm.calls)
	}
	st := wt.state()
	if result := st.Problem("2").Result; result != nil {
		t.Errorf("problem 2 was given up, but has the result %+v", result)
	}
	for id, want := range map[string]string{"1": "graded before", "3": "No answer submitted.", "4": "fine"} {
		result := st.Problem(id).Result
		if result == nil || result.FeedbackSummary != want {
			t.Errorf("problem %s: result %+v, want the summary %q", id, result, want)
		}
	}
}

// If the server stops after some of the answers were graded, gradeSubmission
// returns an error, because the other answers still need grading.
func TestStopWhileGrading(t *testing.T) {
	wt := newWorkerTest(t, &fakeLLM{}, problem("1"), problem("2"))
	answers := map[string]string{"1": "one", "2": "two"}
	_, err := wt.db.SaveSubmission("c/a1", &db.SubmissionContent{Answers: db.Answers{ByProblem: answers}}, due.Add(-time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	state, err := wt.initGradingState(wt.assignment(), wt.submission())
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	wt.NewClient = func(config.GraderConfig) (Client, error) {
		return clientFunc(func(ctx context.Context, r Request) (Reply, error) {
			cancel() // the server stops during the first call, which still succeeds
			return wt.llm.Complete(ctx, r)
		}), nil
	}
	err = wt.gradeSubmission(ctx, wt.assignment(), wt.submission().ID, state)
	if !errors.Is(err, context.Canceled) {
		t.Errorf("gradeSubmission = %v, want context.Canceled", err)
	}
	st := wt.state()
	if st.Problem("1").Result == nil || st.Problem("2").Result != nil || wt.llm.calls != 1 {
		t.Errorf("%d calls, state %+v; want only problem 1 graded", wt.llm.calls, st)
	}
}
