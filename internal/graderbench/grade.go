package graderbench

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/jo3-l/lonemark/internal/db"
	"github.com/jo3-l/lonemark/internal/llmgrader"
)

// Settings are the parts of a model file that affect the LLM's replies.
type Settings struct {
	Provider         string `json:"provider"`
	BaseURL          string `json:"base_url,omitempty"`
	Model            string `json:"model"`
	Effort           string `json:"effort,omitempty"`
	MaxTokensPerCall int    `json:"max_tokens_per_call"`
	Prompt           string `json:"prompt"`
}

func (m *Model) settings() Settings {
	g := m.Grader
	return Settings{g.Provider, g.BaseURL, g.Model, g.Effort, g.MaxTokensPerCall, g.DefaultPrompt}
}

// Result is an answer and how one model graded it.
type Result struct {
	Label        string     `json:"label"`
	Points       float64    `json:"points"`
	Accept       *MarkRange `json:"accept,omitempty"`
	GradingNotes string     `json:"grading_notes,omitempty"`
	Statement    string     `json:"statement"`
	Answer       string     `json:"answer"`
	Trials       []Trial    `json:"trials"`
}

// Trial is one attempt at grading an answer.
type Trial struct {
	// Error is why the reply was unusable. If it's set, there is no mark.
	Error    string       `json:"error,omitempty"`
	Mark     float64      `json:"mark"`
	Summary  string       `json:"summary,omitempty"`
	Comments []db.Comment `json:"comments,omitempty"`
	// CostUSD is what the reply cost when it was made, even if it was reused.
	CostUSD float64 `json:"cost_usd"`
}

// ErrOverBudget means that the next LLM call could exceed the spending limit.
var ErrOverBudget = errors.New("stopped to stay within the spending limit")

// maxParallelCalls is how many LLM calls a Grader makes at once.
// TODO: tune this value?
const maxParallelCalls = 8

// Grader grades answers with one model. It saves every reply, and reuses them
// instead of asking again.
type Grader struct {
	model            *Model
	replies          map[string]savedReply // by requestKey
	repliesCachePath string
	maxSpendUSD      float64
	spentUSD         float64 // see SpentUSD
	progress         io.Writer
}

// savedReply is a line of the replies file.
type savedReply struct {
	Key     string          `json:"key"`
	Time    time.Time       `json:"time"`
	Model   string          `json:"model"`
	Problem string          `json:"problem"`
	Text    string          `json:"text"`
	Error   string          `json:"error,omitempty"` // why the client says the reply is unusable
	Usage   llmgrader.Usage `json:"usage"`
	CostUSD float64         `json:"cost_usd"`
}

// NewGrader returns a grader that saves replies in the file at repliesCachePath, and
// writes a line to progress for each new one. If noCache is set, it ignores the replies
// already in the file, and the new ones replace them for later graders.
//
// It spends at most maxSpendUSD. Finished calls count at their actual cost, from
// the token usage that the provider reports. A new call is made only if the most it
// can cost still fits.
func NewGrader(model *Model, repliesCachePath string, noCache bool, maxSpendUSD float64, progress io.Writer) (*Grader, error) {
	replies := map[string]savedReply{}
	if !noCache {
		var err error
		replies, err = loadReplies(repliesCachePath)
		if err != nil {
			return nil, err
		}
	}
	return &Grader{
		model: model, replies: replies, repliesCachePath: repliesCachePath,
		maxSpendUSD: maxSpendUSD, progress: progress,
	}, nil
}

// loadReplies returns the replies in the file at path by key. If a key occurs more than
// once, the last reply counts.
func loadReplies(path string) (map[string]savedReply, error) {
	replies := map[string]savedReply{}
	content, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return replies, nil
	}
	if err != nil {
		return nil, err
	}
	lineNumber := 0
	for line := range strings.Lines(string(content)) {
		lineNumber++
		var r savedReply
		if err := json.Unmarshal([]byte(line), &r); err != nil {
			return nil, fmt.Errorf("%s:%d: %w", path, lineNumber, err)
		}
		replies[r.Key] = r
	}
	return replies, nil
}

// SpentUSD is how much the calls made by g cost. A call whose cost is unknown, such
// as one that timed out, counts as the most it can cost.
func (g *Grader) SpentUSD() float64 { return g.spentUSD }

// call is an LLM call to make.
type call struct {
	problem *Problem
	request llmgrader.Request
	key     string // see requestKey
}

// unsavedCalls returns the calls that grading each problem the given number of times
// needs, leaving out the ones whose replies are saved.
func (g *Grader) unsavedCalls(problems []*Problem, trials int) []call {
	var calls []call
	for _, p := range problems {
		request := p.gradingRequest(g.model.Grader.DefaultPrompt)
		for trial := range trials {
			key := g.requestKey(request, trial)
			if _, saved := g.replies[key]; !saved {
				calls = append(calls, call{p, request, key})
			}
		}
	}
	return calls
}

// DryRun returns how many LLM calls Grade would make for problems and trials, and
// the most they can cost.
func (g *Grader) DryRun(problems []*Problem, trials int) (callCount int, maxCostUSD float64) {
	calls := g.unsavedCalls(problems, trials)
	for _, c := range calls {
		maxCostUSD += g.maxCostUSD(c.request)
	}
	return len(calls), maxCostUSD
}

// Grade grades each problem the given number of times. If it fails, calling it again
// continues where it stopped.
func (g *Grader) Grade(ctx context.Context, client llmgrader.Client, problems []*Problem, trials int) ([]Result, error) {
	problemsByAssignment := map[*pastAssignment][]*Problem{}
	for _, p := range problems {
		problemsByAssignment[p.assignment] = append(problemsByAssignment[p.assignment], p)
	}
	// Only calls for the same assignment run in parallel, to take advantage of prompt
	// caching. The assignments themselves are graded one after another.
	for _, assignmentProblems := range problemsByAssignment {
		calls := g.unsavedCalls(assignmentProblems, trials)
		err := g.makeCalls(ctx, client, calls)
		if err != nil {
			return nil, err
		}
	}

	// Every reply is saved now.
	var results []Result
	for _, p := range problems {
		result := Result{Label: p.Label, Points: p.problem.Points, Accept: p.accept,
			GradingNotes: p.assignment.GradingNotes, Statement: p.problem.Statement, Answer: p.answer}
		request := p.gradingRequest(g.model.Grader.DefaultPrompt)
		for trial := range trials {
			reply := g.replies[g.requestKey(request, trial)]
			result.Trials = append(result.Trials, newTrial(reply, p.problem.Points))
		}
		results = append(results, result)
	}
	return results, nil
}

// makeCalls makes the calls for one assignment in batches, and saves the replies after
// each batch.
func (g *Grader) makeCalls(ctx context.Context, client llmgrader.Client, calls []call) error {
	// The first call is made alone. It puts the submission in the LLM's prompt cache,
	// which makes the other calls cheaper.
	maxBatchSize := 1
	for len(calls) > 0 {
		batch := g.affordableCalls(calls[:min(maxBatchSize, len(calls))])
		if len(batch) == 0 {
			return fmt.Errorf("%s: %w: spent $%.2f of $%.2f, and the next call could cost $%.2f", calls[0].problem.Label,
				ErrOverBudget, g.spentUSD, g.maxSpendUSD, g.maxCostUSD(calls[0].request))
		}
		if err := g.makeBatch(ctx, client, batch); err != nil {
			return err
		}
		calls = calls[len(batch):]
		maxBatchSize = maxParallelCalls
	}
	return nil
}

// affordableCalls returns as many of the first calls as are sure to fit in the
// spending limit together.
func (g *Grader) affordableCalls(calls []call) []call {
	spentUSD := g.spentUSD
	for i, c := range calls {
		spentUSD += g.maxCostUSD(c.request)
		if spentUSD > g.maxSpendUSD {
			return calls[:i]
		}
	}
	return calls
}

// makeBatch makes the calls at the same time, and saves the replies. If some fail,
// it still saves the others, and returns the first error.
func (g *Grader) makeBatch(ctx context.Context, client llmgrader.Client, batch []call) error {
	replies := make([]llmgrader.Reply, len(batch))
	errs := make([]error, len(batch))
	var wg sync.WaitGroup
	for i, c := range batch {
		wg.Go(func() { replies[i], errs[i] = client.Complete(ctx, c.request) })
	}
	wg.Wait()

	var firstErr error
	for i, c := range batch {
		if err := g.saveReply(c, replies[i], errs[i]); err != nil && firstErr == nil {
			firstErr = fmt.Errorf("%s: %w", c.problem.Label, err)
		}
	}
	return firstErr
}

// requestKey identifies a request and everything else that affects its reply.
// Trials of the same request have different keys.
func (g *Grader) requestKey(request llmgrader.Request, trial int) string {
	b, err := json.Marshal(struct {
		Settings Settings
		Request  llmgrader.Request
		Trial    int
	}{g.model.settings(), request, trial})
	if err != nil {
		panic(err)
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// maxCostUSD is an upper bound on the cost of one call for request. The actual cost
// is usually far lower.
func (g *Grader) maxCostUSD(request llmgrader.Request) float64 {
	inputBytes := len(request.System) + len(request.Context)
	for _, m := range request.Messages {
		inputBytes += len(m.Text)
	}
	// A token is at least one byte. The extra 1000 are for the API's own
	// formatting of the messages.
	maxInputTokens := int64(inputBytes + 1000)
	prices := g.model.Prices
	return max(
		prices.costUSD(llmgrader.Usage{InputTokens: maxInputTokens}),
		prices.costUSD(llmgrader.Usage{CacheWriteTokens: maxInputTokens}),
	) + prices.costUSD(llmgrader.Usage{OutputTokens: int64(g.model.Grader.MaxTokensPerCall)})
}

// saveReply saves the outcome of a call and counts its cost. If the model replied,
// but not usefully, the saved reply's Error says why. Any other callErr is returned.
func (g *Grader) saveReply(c call, reply llmgrader.Reply, callErr error) error {
	maxCost := g.maxCostUSD(c.request)
	if callErr != nil && !errors.Is(callErr, llmgrader.ErrFinal) {
		// Asking again may work, so there's nothing to save.
		if errors.Is(callErr, llmgrader.ErrRejected) {
			return callErr
		}
		g.spentUSD += maxCost
		return fmt.Errorf("%w (this call may have been billed, for up to $%.2f)", callErr, maxCost)
	}

	cost := g.model.Prices.costUSD(reply.Usage)
	if reply.Usage == (llmgrader.Usage{}) {
		cost = maxCost // the provider didn't say
	}
	g.spentUSD += cost
	saved := savedReply{
		Key: c.key, Time: time.Now().UTC(), Model: g.model.Name, Problem: c.problem.Label,
		Text: reply.Text, Usage: reply.Usage, CostUSD: cost,
	}
	if callErr != nil {
		saved.Error = strings.ToValidUTF8(callErr.Error(), "?")
	}
	if err := appendJSONLine(g.repliesCachePath, saved); err != nil {
		return err
	}
	g.replies[c.key] = saved
	points := c.problem.problem.Points
	fmt.Fprintf(g.progress, "%s: %s, $%.3f\n", c.problem.Label, newTrial(saved, points).describeMark(points), cost)
	return nil
}

func appendJSONLine(path string, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write(append(b, '\n'))
	return errors.Join(err, f.Close())
}

func newTrial(reply savedReply, points float64) Trial {
	trial := Trial{Error: reply.Error, CostUSD: reply.CostUSD}
	if trial.Error != "" {
		return trial
	}
	feedback, err := llmgrader.ParseFeedback(reply.Text)
	if err != nil {
		trial.Error = "invalid reply: " + err.Error()
		return trial
	}
	graded := feedback.ToResult(points)
	trial.Mark, trial.Summary, trial.Comments = graded.EarnedPoints, graded.FeedbackSummary, graded.FeedbackComments
	return trial
}
