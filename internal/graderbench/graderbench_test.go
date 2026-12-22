package graderbench

import (
	"context"
	"errors"
	"io"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/jo3-l/lonemark/internal/config"
	"github.com/jo3-l/lonemark/internal/llmgrader"
)

const goodReply = `{"summary":"ok","comments":[{"comment":"gap","deduction":0.5}]}`

// stubClient gives every request the same reply, and counts them.
type stubClient struct {
	calls atomic.Int64
	text  string
	usage llmgrader.Usage
	err   error
}

func (c *stubClient) Complete(context.Context, llmgrader.Request) (llmgrader.Reply, error) {
	c.calls.Add(1)
	return llmgrader.Reply{Text: c.text, Usage: c.usage}, c.err
}

// writeFiles writes files, by name, to a new folder and returns it.
func writeFiles(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

const testSubmission = `#problem[1][One.]
#solution[First.]
#problem[2(a)][Two.]
#solution[]
#problem[2(b)][Three.]
#solution[Third.]
`

const testAssignment = `
grading_notes = "Lemma 3 is fine."

[[problem]]
id = "1"
points = 2
accept = [1, 1.5]
statement = "One."

[[problem]]
id = "2(a)"
points = 1
statement = "Two."

[[problem]]
id = "2(b)"
points = 3
statement = "Three."
`

func testProblems(t *testing.T) []*Problem {
	t.Helper()
	dir := writeFiles(t, map[string]string{"c-a1.toml": testAssignment, "c-a1.typ": testSubmission})
	problems, err := LoadCorpus(dir)
	if err != nil {
		t.Fatal(err)
	}
	return problems
}

// testModel costs $1 per output token, and can output 10 tokens per call.
func testModel() *Model {
	return &Model{Name: "m", Prices: USDPerMillionTokens{Output: 1e6},
		Grader: config.GraderConfig{Provider: "stub", Model: "m", DefaultPrompt: "Grade.", MaxTokensPerCall: 10}}
}

func newTestGrader(t *testing.T, model *Model, repliesCachePath string, maxSpend float64) *Grader {
	t.Helper()
	g, err := NewGrader(model, repliesCachePath, false, maxSpend, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	return g
}

func TestLoadCorpus(t *testing.T) {
	problems := testProblems(t)
	if len(problems) != 2 || problems[0].Label != "c-a1 1" || problems[1].Label != "c-a1 2(b)" {
		t.Fatalf("got %+v; want the two answered problems", problems)
	}
	if got := problems[0].accept; got == nil || *got != (MarkRange{1, 1.5}) {
		t.Errorf("accept = %v, want 1 to 1.5", got)
	}
	if problems[1].accept != nil {
		t.Errorf("accept = %v, want nil", problems[1].accept)
	}
	request := problems[1].gradingRequest("Grade.")
	if !strings.Contains(request.System, "Lemma 3 is fine.") {
		t.Errorf("the system prompt lacks the grading notes:\n%s", request.System)
	}
	if got := request.Messages[0].Text; !strings.Contains(got, "Third.") || !strings.Contains(got, "2(a) Two.") {
		t.Errorf("the request lacks the answer or the earlier part:\n%s", got)
	}
}

func TestLoadAssignmentErrors(t *testing.T) {
	tests := []struct{ name, old, new, want string }{
		{"no points", "points = 2", "points = 0", "needs an id, a statement and points"},
		{"accept above the points", "[1, 1.5]", "[1, 2.5]", "accept must be"},
		{"accept backwards", "[1, 1.5]", "[1.5, 1]", "accept must be"},
		{"accept with one mark", "[1, 1.5]", "[1]", "accept must be"},
		{"unknown key", "points = 2", "points = 2\nmark = 1", "unknown keys"},
		{"problem not in the submission", `"2(b)"`, `"2(c)"`, "#problem[2(c)] is missing"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			dir := writeFiles(t, map[string]string{
				"a.toml": strings.Replace(testAssignment, tc.old, tc.new, 1), "a.typ": testSubmission,
			})
			if _, err := LoadAssignment(filepath.Join(dir, "a.toml")); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("error = %v, want %q", err, tc.want)
			}
		})
	}
}

func TestGradeReusesReplies(t *testing.T) {
	problems := testProblems(t)
	path := filepath.Join(t.TempDir(), "replies.jsonl")
	client := &stubClient{text: goodReply, usage: llmgrader.Usage{OutputTokens: 2}}

	// Opens the replies file again each time, as separate commands would.
	grade := func(model *Model, trials, wantNewCalls int) []Result {
		t.Helper()
		g := newTestGrader(t, model, path, 1000)
		before := client.calls.Load()
		if planned, _ := g.DryRun(problems, trials); planned != wantNewCalls {
			t.Errorf("DryRun = %d, want %d", planned, wantNewCalls)
		}
		results, err := g.Grade(t.Context(), client, problems, trials)
		if err != nil {
			t.Fatal(err)
		}
		if calls := int(client.calls.Load() - before); calls != wantNewCalls || g.SpentUSD() != float64(2*wantNewCalls) {
			t.Errorf("%d calls for $%v, want %d at $2 each", calls, g.SpentUSD(), wantNewCalls)
		}
		return results
	}
	grade(testModel(), 1, 2)
	results := grade(testModel(), 2, 2) // only the second trials are new
	grade(testModel(), 2, 0)
	for i, want := range []float64{1.5, 2.5} {
		for _, trial := range results[i].Trials {
			if len(results[i].Trials) != 2 || trial.Mark != want || trial.CostUSD != 2 {
				t.Errorf("%s: %+v, want 2 trials with mark %v", results[i].Label, results[i].Trials, want)
			}
		}
	}

	newPrompt := testModel()
	newPrompt.Grader.DefaultPrompt = "Be nice."
	grade(newPrompt, 1, 2)
	newKey := testModel()
	newKey.Grader.APIKey = "different"
	grade(newKey, 2, 0)
}

func TestGradeNoCache(t *testing.T) {
	problems := testProblems(t)
	path := filepath.Join(t.TempDir(), "replies.jsonl")
	client := &stubClient{usage: llmgrader.Usage{OutputTokens: 2}}

	grade := func(noCache bool, replyText string, wantNewCalls int, wantSummary string) {
		t.Helper()
		g, err := NewGrader(testModel(), path, noCache, 1000, io.Discard)
		if err != nil {
			t.Fatal(err)
		}
		client.calls.Store(0)
		client.text = replyText
		if planned, _ := g.DryRun(problems, 2); planned != wantNewCalls {
			t.Errorf("DryRun = %d, want %d", planned, wantNewCalls)
		}
		results, err := g.Grade(t.Context(), client, problems, 2)
		if err != nil {
			t.Fatal(err)
		}
		if calls := int(client.calls.Load()); calls != wantNewCalls {
			t.Errorf("%d calls, want %d", calls, wantNewCalls)
		}
		for _, r := range results {
			for _, trial := range r.Trials {
				if trial.Summary != wantSummary {
					t.Errorf("%s: summary %q, want %q", r.Label, trial.Summary, wantSummary)
				}
			}
		}
	}
	grade(false, `{"summary":"old","comments":[]}`, 4, "old")
	grade(true, `{"summary":"new","comments":[]}`, 4, "new")
	grade(false, `{"summary":"unused","comments":[]}`, 0, "new")
}

func TestGradeStops(t *testing.T) {
	maxCost := 10.0 // of one call
	fullUsage := llmgrader.Usage{OutputTokens: 10}
	tests := []struct {
		name         string
		client       *stubClient
		maxSpend     float64
		wantCalls    int
		wantSaved    int
		wantSpentUSD float64
		wantErr      error // nil if every problem should be graded
	}{
		{"all fit", &stubClient{text: goodReply, usage: fullUsage}, 2 * maxCost, 2, 2, 20, nil},
		{"no room for the second call", &stubClient{text: goodReply, usage: fullUsage}, 2*maxCost - 1, 1, 1, 10, ErrOverBudget},
		{"no room for any call", &stubClient{text: goodReply, usage: fullUsage}, maxCost - 1, 0, 0, 0, ErrOverBudget},
		{"unknown usage counts in full", &stubClient{text: goodReply}, 2*maxCost - 1, 1, 1, 10, ErrOverBudget},
		{"rejected", &stubClient{err: llmgrader.ErrRejected}, 100, 1, 0, 0, llmgrader.ErrRejected},
		{"timed out, so perhaps billed", &stubClient{err: context.DeadlineExceeded}, 100, 1, 0, 10, context.DeadlineExceeded},
		{"refused", &stubClient{err: llmgrader.ErrFinal, usage: fullUsage}, 100, 2, 2, 20, nil},
		{"not JSON", &stubClient{text: "Looks fine!", usage: fullUsage}, 100, 2, 2, 20, nil},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "replies.jsonl")
			g := newTestGrader(t, testModel(), path, tc.maxSpend)
			results, err := g.Grade(t.Context(), tc.client, testProblems(t), 1)
			calls := int(tc.client.calls.Load())
			if !errors.Is(err, tc.wantErr) || calls != tc.wantCalls || math.Abs(g.SpentUSD()-tc.wantSpentUSD) > 1e-9 {
				t.Errorf("%d calls, $%v spent, error %v; want %d, $%v, %v", calls, g.SpentUSD(), err, tc.wantCalls, tc.wantSpentUSD, tc.wantErr)
			}
			saved, err := loadReplies(path)
			if err != nil || len(saved) != tc.wantSaved {
				t.Errorf("%d replies saved (%v), want %d", len(saved), err, tc.wantSaved)
			}
			unusable := tc.client.text != goodReply
			for _, r := range results {
				if got := r.Trials[0].Error != ""; got != unusable {
					t.Errorf("%s: %+v, want unusable = %v", r.Label, r.Trials[0], unusable)
				}
			}
		})
	}
}

// slowClient takes a minute to reply. It has a prompt cache, like the real ones.
type slowClient struct {
	mu            sync.Mutex
	cached        map[string]bool // by submission
	cacheMisses   int
	inProgress    int
	maxInProgress int
}

func (c *slowClient) Complete(_ context.Context, request llmgrader.Request) (llmgrader.Reply, error) {
	c.mu.Lock()
	c.inProgress++
	c.maxInProgress = max(c.maxInProgress, c.inProgress)
	if !c.cached[request.Context] {
		c.cacheMisses++
	}
	c.mu.Unlock()

	time.Sleep(time.Minute)

	c.mu.Lock()
	defer c.mu.Unlock()
	c.inProgress--
	c.cached[request.Context] = true
	return llmgrader.Reply{Text: goodReply, Usage: llmgrader.Usage{OutputTokens: 2}}, nil
}

func TestGradeInParallel(t *testing.T) {
	problems, err := LoadCorpus(writeFiles(t, map[string]string{
		"a1.toml": testAssignment, "a1.typ": testSubmission,
		"a2.toml": testAssignment, "a2.typ": strings.Replace(testSubmission, "First.", "Other.", 1),
	}))
	if err != nil {
		t.Fatal(err)
	}
	// Each assignment needs 2 calls per trial, and the first one is made alone.
	tests := []struct {
		name              string
		trials            int
		maxSpend          float64 // each call costs $2, but could cost $10
		wantMaxInProgress int
	}{
		{"a whole assignment at a time", 3, 1000, 5},
		{"more calls than the limit", 6, 1000, maxParallelCalls},
		{"limited by the budget", 3, 35, 3},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "replies.jsonl")
			synctest.Test(t, func(t *testing.T) {
				client := &slowClient{cached: map[string]bool{}}
				g := newTestGrader(t, testModel(), path, tc.maxSpend)
				results, err := g.Grade(t.Context(), client, problems, tc.trials)
				if err != nil {
					t.Fatal(err)
				}
				if client.maxInProgress != tc.wantMaxInProgress || client.cacheMisses != 2 {
					t.Errorf("up to %d calls at once and %d cache misses, want %d and 2",
						client.maxInProgress, client.cacheMisses, tc.wantMaxInProgress)
				}
				for i, p := range problems {
					if results[i].Label != p.Label || len(results[i].Trials) != tc.trials || results[i].Trials[tc.trials-1].CostUSD != 2 {
						t.Errorf("result %d is %+v, want %d trials of %s", i, results[i], tc.trials, p.Label)
					}
				}
				wantCalls := len(problems) * tc.trials
				if saved, err := loadReplies(path); err != nil || len(saved) != wantCalls || g.SpentUSD() != float64(2*wantCalls) {
					t.Errorf("%d replies saved (%v) for $%v, want %d at $2 each", len(saved), err, g.SpentUSD(), wantCalls)
				}
			})
		})
	}
}

func TestSaveRun(t *testing.T) {
	model := testModel()
	model.Grader.APIKey = "sk-secret"
	run := NewRun(model, time.Date(2026, 12, 14, 20, 30, 15, 0, time.UTC), []Result{{Label: "c-a1 1"}})
	dir := filepath.Join(t.TempDir(), "runs")
	if err := run.Save(dir); err != nil {
		t.Fatal(err)
	}
	content, err := os.ReadFile(filepath.Join(dir, "m-20261214-203015.json"))
	if err != nil || strings.Contains(string(content), "sk-secret") {
		t.Errorf("saved (%v), want a run without the API key:\n%s", err, content)
	}
	loaded, err := LoadRun(dir, "m-20261214-203015")
	if err != nil || loaded.Results[0].Label != "c-a1 1" || loaded.Settings != run.Settings {
		t.Errorf("LoadRun = %+v, %v; want %+v", loaded, err, run)
	}
	if err := run.Save(dir); err == nil {
		t.Error("saving again overwrote the run")
	}
}
