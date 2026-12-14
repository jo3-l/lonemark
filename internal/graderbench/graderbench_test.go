package graderbench

import (
	"context"
	"errors"
	"io"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jo3-l/lonemark/internal/config"
	"github.com/jo3-l/lonemark/internal/llmgrader"
)

const goodReply = `{"summary":"ok","comments":[{"comment":"gap","deduction":0.5}]}`

// stubClient gives every request the same reply, and counts them.
type stubClient struct {
	calls int
	text  string
	usage llmgrader.Usage
	err   error
}

func (c *stubClient) Complete(context.Context, llmgrader.Request) (llmgrader.Reply, error) {
	c.calls++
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

func newTestGrader(t *testing.T, model *Model, client *stubClient, repliesCachePath string, maxSpend float64) *Grader {
	t.Helper()
	g, err := NewGrader(model, repliesCachePath, maxSpend, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	g.newClient = func(config.GraderConfig) (llmgrader.Client, error) { return client, nil }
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
		g := newTestGrader(t, model, client, path, 1000)
		before := client.calls
		if planned, _ := g.NewCalls(problems, trials); planned != wantNewCalls {
			t.Errorf("NewCalls = %d, want %d", planned, wantNewCalls)
		}
		results, err := g.Grade(t.Context(), problems, trials)
		if err != nil {
			t.Fatal(err)
		}
		if calls := client.calls - before; calls != wantNewCalls || g.SpentUSD() != float64(2*wantNewCalls) {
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

func TestGradeStops(t *testing.T) {
	maxCost := 10.0 // of one call
	fullUsage := llmgrader.Usage{OutputTokens: 10}
	tests := []struct {
		name         string
		client       stubClient
		maxSpend     float64
		wantCalls    int
		wantSaved    int
		wantSpentUSD float64
		wantErr      error // nil if every problem should be graded
	}{
		{"all fit", stubClient{text: goodReply, usage: fullUsage}, 2 * maxCost, 2, 2, 20, nil},
		{"no room for the second call", stubClient{text: goodReply, usage: fullUsage}, 2*maxCost - 1, 1, 1, 10, ErrOverBudget},
		{"no room for any call", stubClient{text: goodReply, usage: fullUsage}, maxCost - 1, 0, 0, 0, ErrOverBudget},
		{"unknown usage counts in full", stubClient{text: goodReply}, 2*maxCost - 1, 1, 1, 10, ErrOverBudget},
		{"rejected", stubClient{err: llmgrader.ErrRejected}, 100, 1, 0, 0, llmgrader.ErrRejected},
		{"timed out, so perhaps billed", stubClient{err: context.DeadlineExceeded}, 100, 1, 0, 10, context.DeadlineExceeded},
		{"refused", stubClient{err: llmgrader.ErrFinal, usage: fullUsage}, 100, 2, 2, 20, nil},
		{"not JSON", stubClient{text: "Looks fine!", usage: fullUsage}, 100, 2, 2, 20, nil},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "replies.jsonl")
			g := newTestGrader(t, testModel(), &tc.client, path, tc.maxSpend)
			results, err := g.Grade(t.Context(), testProblems(t), 1)
			if !errors.Is(err, tc.wantErr) || tc.client.calls != tc.wantCalls || math.Abs(g.SpentUSD()-tc.wantSpentUSD) > 1e-9 {
				t.Errorf("%d calls, $%v spent, error %v; want %d, $%v, %v", tc.client.calls, g.SpentUSD(), err, tc.wantCalls, tc.wantSpentUSD, tc.wantErr)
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
