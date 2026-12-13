package llmgrader

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"errors"
	"io"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jo3-l/lonemark/internal/answerfile"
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

const oneProblem = `
[[problems]]
id = "1"
points = 5
statement = "Prove it."
`

// workerTest is a worker with a real database and one assignment, c/a1, that
// is due at due, at which time the clock starts.
type workerTest struct {
	*Worker
	t          *testing.T
	contentDir string
	cfg        *config.Config
	llm        *fakeLLM
	now        time.Time
	failedRuns int // how many runs in a row have failed
}

// newWorkerTest makes an assignment with the given problems (TOML).
func newWorkerTest(t *testing.T, llm *fakeLLM, problems string) *workerTest {
	dir := t.TempDir()
	wt := &workerTest{
		t: t, contentDir: filepath.Join(dir, "content"), llm: llm, now: due,
		cfg: &config.Config{Grader: config.GraderConfig{MaxCallsPerProblem: 3}},
	}
	wt.write("grader.md", "Grade.")
	wt.write("courses/c/course.toml", `name = "Course"`)
	wt.writeProblems(problems)
	dbPath := filepath.Join(dir, "lonemark.db")
	if _, err := db.CreateSQLiteDB(dbPath); err != nil {
		t.Fatal(err)
	}
	d, err := db.Open(wt.contentDir, dbPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	wt.restart(d)
	return wt
}

// newAnsweredTest has one problem, answered an hour before the deadline.
func newAnsweredTest(t *testing.T, llm *fakeLLM) *workerTest {
	wt := newWorkerTest(t, llm, oneProblem)
	wt.submit("#solution[ My proof. ]", due.Add(-time.Hour))
	return wt
}

// run grades what's due, as the worker's loop does, and returns when to run next.
func (wt *workerTest) run() time.Time {
	nextRun, failed := wt.GradeDueAssignments(context.Background(), wt.failedRuns)
	if failed {
		wt.failedRuns++
	} else {
		wt.failedRuns = 0
	}
	return nextRun
}

// restart replaces the worker, keeping only what's stored.
func (wt *workerTest) restart(d *db.DB) {
	wt.failedRuns = 0
	wt.Worker = NewWorker(d, wt.cfg, log.New(io.Discard, "", 0), io.Discard)
	wt.Now = func() time.Time { return wt.now }
	wt.NewClient = func(config.GraderConfig) (Client, error) { return wt.llm, nil }
}

func (wt *workerTest) write(name, body string) {
	wt.t.Helper()
	path := filepath.Join(wt.contentDir, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		wt.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		wt.t.Fatal(err)
	}
}

func (wt *workerTest) writeProblems(problems string) {
	wt.t.Helper()
	wt.write("courses/c/a1/assignment.toml", "title = \"A\"\ndue = "+due.Format(time.RFC3339)+"\n"+problems)
}

func (wt *workerTest) assignment() *db.Assignment {
	wt.t.Helper()
	c, err := wt.db.Content()
	if err != nil {
		wt.t.Fatal(err)
	}
	return c.Assignment("c", "a1")
}

// submit hands in the template with its first answer filled in.
func (wt *workerTest) submit(answer string, at time.Time) db.Submission {
	wt.t.Helper()
	a := wt.assignment()
	src := strings.Replace(answerfile.Template(a), answerfile.EmptySolution, answer, 1)
	answers, err := answerfile.Cut(a, src)
	if err != nil {
		wt.t.Fatal(err)
	}
	sub, err := wt.db.SaveSubmission(a.Key(), &db.SubmissionContent{Source: src, Answers: answers}, at)
	if err != nil {
		wt.t.Fatal(err)
	}
	return sub
}

// state reads what's stored.
func (wt *workerTest) state() *db.AssignmentGradingState {
	wt.t.Helper()
	state, err := wt.db.GradingState("c/a1")
	if err != nil {
		wt.t.Fatal(err)
	}
	return state
}

func TestInitGradingState(t *testing.T) {
	wt := newWorkerTest(t, &fakeLLM{}, oneProblem)
	sub := wt.submit("#solution[ My proof. ]", due)
	wt.cfg.GradeDelay = config.Duration{Duration: 2*time.Hour + 30*time.Second}
	st, err := wt.initGradingState(wt.assignment())
	if err != nil {
		t.Fatal(err)
	}
	if st.GradedSubmission == nil || *st.GradedSubmission != sub {
		t.Errorf("graded submission %+v, want %+v", st.GradedSubmission, sub)
	}
	if want := due.Add(2 * time.Hour); !st.ScheduledReturnAt.Equal(want) {
		t.Errorf("return at %v, want %v", st.ScheduledReturnAt, want)
	}
	if len(st.Problems) != 1 || st.Problems[0].ProblemID != "1" {
		t.Errorf("problems %+v", st.Problems)
	}
}

func TestGrade(t *testing.T) {
	g := newWorkerTest(t, &fakeLLM{fail: true}, oneProblem+`
[[problems]]
id = "2"
points = 5
statement = "And this."
bonus = true
`)
	g.cfg.GradeDelay = config.Duration{Duration: time.Hour}
	g.submit("#solution[]", due.Add(-time.Hour))
	latest := g.submit("#solution[ My proof. ]", due.Add(-time.Minute))

	// Before the deadline: nothing graded, next run at the deadline.
	g.now = due.Add(-time.Minute)
	if next := g.run(); !next.Equal(due) {
		t.Fatalf("next = %v, want %v", next, due)
	}

	// The LLM fails: a partial result is kept and a retry scheduled.
	g.now = due.Add(time.Minute)
	if next := g.run(); !next.Equal(g.now.Add(initialRetryDelay)) {
		t.Fatalf("next = %v", next)
	}
	st := g.state()
	if st == nil || st.GradedSubmission == nil || st.GradedSubmission.ID != latest.ID || st.Complete() || st.Problem("1").Result != nil || st.Problem("2").Result == nil {
		t.Fatalf("partial state wrong: %+v", st)
	}
	returnAt := st.ScheduledReturnAt

	// The LLM recovers: the result completes with the same return time.
	g.llm.fail = false
	if next := g.run(); !next.IsZero() {
		t.Fatalf("next = %v, want zero", next)
	}
	st = g.state()
	if !st.Complete() || !st.ScheduledReturnAt.Equal(returnAt) {
		t.Fatalf("state: %+v", st)
	}
	if got := st.EarnedPoints(); got != 4 {
		t.Fatalf("earned %v, want 4", got)
	}
	if st.ResultsVisibleAt(due.Add(30*time.Minute)) || !st.ResultsVisibleAt(due.Add(2*time.Hour)) {
		t.Fatal("return time not respected")
	}
	if g.llm.calls != 2 {
		t.Fatalf("calls = %d, want 2 (problem 2 is unanswered)", g.llm.calls)
	}
}

// However grading fails and however often the server restarts, a problem gets at
// most max_calls_per_problem calls until it's reset.
func TestCallCap(t *testing.T) {
	tests := []struct {
		name  string
		llm   *fakeLLM
		calls int
	}{
		{"invalid output", &fakeLLM{text: "not json"}, 3},
		{"unknown errors", &fakeLLM{fail: true}, 3},
		{"truncated or refused", &fakeLLM{text: "{", err: errFinal}, 1},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			wt := newAnsweredTest(t, tc.llm)
			var next time.Time
			for range 20 {
				wt.restart(wt.db)
				if next = wt.run(); !next.IsZero() {
					wt.now = next
				}
			}
			st := wt.state()
			if wt.llm.calls != tc.calls || st.Problem("1").LLMCallCount != tc.calls {
				t.Errorf("made %d calls and counted %d, want %d", wt.llm.calls, st.Problem("1").LLMCallCount, tc.calls)
			}
			if !next.IsZero() || !st.NeedsAttention() || st.Complete() {
				t.Errorf("next = %v, state = %+v; want it to need attention", next, st)
			}

			// Resetting it resumes grading, with as many calls again.
			wt.llm.fail, wt.llm.text, wt.llm.err = false, "", nil
			if n, err := wt.db.ForceResumeGrading("c/a1"); n != 1 || err != nil {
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

// Rejected requests cost nothing, so they're retried for as long as it
// takes, less and less often.
func TestRejectedCallsAreFree(t *testing.T) {
	wt := newAnsweredTest(t, &fakeLLM{err: errRejected})
	var waits []time.Duration
	for range 6 {
		next := wt.run()
		waits = append(waits, next.Sub(wt.now)/time.Minute)
		wt.now = next
	}
	if want := []time.Duration{10, 20, 40, 80, 120, 120}; !slices.Equal(waits, want) {
		t.Errorf("waits = %d minutes, want %d", waits, want)
	}
	if ps := wt.state().Problem("1"); ps.LLMCallCount != 0 || ps.GaveUp {
		t.Errorf("rejected calls were counted: %+v", ps)
	}
	wt.llm.err = nil
	if next := wt.run(); !next.IsZero() || !wt.state().Complete() {
		t.Errorf("didn't recover: next = %v, state = %+v", next, wt.state())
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
	wt.writeProblems(strings.Replace(oneProblem, "Prove it.", "Prove it carefully.", 1))

	var prompt string
	wt.NewClient = func(config.GraderConfig) (Client, error) {
		return clientFunc(func(ctx context.Context, r Request) (Reply, error) {
			prompt = r.Messages[0].Text
			return wt.llm.Complete(ctx, r)
		}), nil
	}
	if next := wt.run(); !next.IsZero() || !wt.state().Complete() {
		t.Fatalf("next = %v, state = %+v", next, wt.state())
	}
	for _, want := range []string{"Prove it carefully.", "<answer>\n#solution[ My proof. ]\n</answer>"} {
		if !strings.Contains(prompt, want) {
			t.Errorf("the grader didn't get %q:\n%s", want, prompt)
		}
	}
}

// A problem removed while it's being graded isn't given up or graded as
// unanswered: grading resumes once it's back.
func TestProblemRemovedWhileGrading(t *testing.T) {
	wt := newAnsweredTest(t, &fakeLLM{fail: true})
	wt.run()
	wt.llm.fail = false
	wt.writeProblems(strings.Replace(oneProblem, `id = "1"`, `id = "9"`, 1))
	if next := wt.run(); next.IsZero() || wt.state().Complete() || wt.llm.calls != 1 {
		t.Errorf("removed: next = %v, %d calls, state %+v", next, wt.llm.calls, wt.state())
	}
	wt.writeProblems(oneProblem)
	if next := wt.run(); !next.IsZero() || !wt.state().Complete() {
		t.Errorf("put back: next = %v, state %+v", next, wt.state())
	}
}

// With nothing submitted, every problem gets 0 without an LLM.
func TestNothingSubmitted(t *testing.T) {
	wt := newWorkerTest(t, &fakeLLM{}, oneProblem)
	wt.run()
	if st := wt.state(); !st.Complete() || st.GradedSubmission != nil || wt.llm.calls != 0 {
		t.Errorf("%d calls, state %+v", wt.llm.calls, st)
	}
}

// Grading with nothing submitted can resume after it stopped partway.
func TestResumeNothingSubmitted(t *testing.T) {
	wt := newWorkerTest(t, &fakeLLM{}, oneProblem+`
[[problems]]
id = "2"
points = 5
statement = "Prove it too."
`)
	if _, err := wt.initGradingState(wt.assignment()); err != nil {
		t.Fatal(err)
	}
	if err := wt.markUnanswered("c/a1", "1"); err != nil {
		t.Fatal(err)
	}
	wt.run()
	if st := wt.state(); !st.Complete() || wt.failedRuns != 0 {
		t.Errorf("%d failed runs, state %+v", wt.failedRuns, st)
	}
}

// A run that can't read the grading state is retried.
func TestDatabaseError(t *testing.T) {
	wt := newAnsweredTest(t, &fakeLLM{})
	wt.db.Close()
	next := wt.run()
	if want := due.Add(initialRetryDelay); wt.failedRuns != 1 || !next.Equal(want) {
		t.Errorf("%d failed runs, next run at %v; want 1 and %v", wt.failedRuns, next, want)
	}
}

// After an invalid reply, the LLM is asked again until the calls run out. The
// saved error says what was wrong with the last reply.
func TestCallLimitAfterInvalidReply(t *testing.T) {
	wt := newAnsweredTest(t, &fakeLLM{text: "not json"})
	wt.cfg.Grader.MaxCallsPerProblem = 5
	wt.run()
	ps := wt.state().Problem("1")
	if wt.llm.calls != 5 || !ps.GaveUp || !strings.Contains(ps.LastGradingError, "all 5 calls used") || !strings.Contains(ps.LastGradingError, "no JSON object found") {
		t.Errorf("%d calls, problem state %+v", wt.llm.calls, ps)
	}
}

// Without a usable provider nothing is lost or counted, and it's retried.
func TestNoProvider(t *testing.T) {
	wt := newAnsweredTest(t, &fakeLLM{})
	wt.NewClient = NewClient
	if next := wt.run(); next.IsZero() {
		t.Error("no retry is scheduled")
	}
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
	problems := ""
	for _, id := range []string{"1", "2", "3", "4"} {
		problems += strings.Replace(oneProblem, `id = "1"`, `id = "`+id+`"`, 1)
	}
	wt := newWorkerTest(t, &fakeLLM{}, problems)
	answers := map[string]string{"1": "one", "2": "two", "3": "", "4": "four"}
	_, err := wt.db.SaveSubmission("c/a1", &db.SubmissionContent{Answers: db.Answers{ByProblem: answers}}, due.Add(-time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	_, err = wt.initGradingState(wt.assignment())
	if err != nil {
		t.Fatal(err)
	}
	err = wt.db.SaveProblemResult("c/a1", "1", &db.ProblemResult{EarnedPoints: 5, FeedbackSummary: "graded before"})
	if err != nil {
		t.Fatal(err)
	}
	err = wt.db.SaveProblemError("c/a1", "2", "bad", true)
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

// If the server stops after some of the answers were graded, gradeAssignment
// returns an error, because the other answers still need grading.
func TestStopWhileGrading(t *testing.T) {
	wt := newWorkerTest(t, &fakeLLM{}, oneProblem+strings.Replace(oneProblem, `id = "1"`, `id = "2"`, 1))
	answers := map[string]string{"1": "one", "2": "two"}
	_, err := wt.db.SaveSubmission("c/a1", &db.SubmissionContent{Answers: db.Answers{ByProblem: answers}}, due.Add(-time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	state, err := wt.initGradingState(wt.assignment())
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
	err = wt.gradeAssignment(ctx, wt.assignment(), state)
	if !errors.Is(err, context.Canceled) {
		t.Errorf("gradeAssignment = %v, want context.Canceled", err)
	}
	st := wt.state()
	if st.Problem("1").Result == nil || st.Problem("2").Result != nil || wt.llm.calls != 1 {
		t.Errorf("%d calls, state %+v; want only problem 1 graded", wt.llm.calls, st)
	}
}

// Extra calls that the provider made for a request count too.
func TestExtraCallsCount(t *testing.T) {
	wt := newAnsweredTest(t, &fakeLLM{})
	calls := 0
	wt.NewClient = func(config.GraderConfig) (Client, error) {
		return clientFunc(func(context.Context, Request) (Reply, error) {
			calls++
			return Reply{Text: "not json", ExtraCalls: 1}, nil
		}), nil
	}
	wt.run()
	// The second request starts below the limit of 3, and takes the count to 4.
	if ps := wt.state().Problem("1"); calls != 2 || ps.LLMCallCount != 4 || !ps.GaveUp {
		t.Errorf("%d requests, state %+v", calls, ps)
	}
}
