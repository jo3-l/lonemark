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
	"time"

	"github.com/jo3-l/lonemark/internal/config"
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

// Grader grades answers with one model. It saves every reply, and reuses them
// instead of asking again.
type Grader struct {
	model            *Model
	client           llmgrader.Client      // nil until the first new call
	replies          map[string]savedReply // by requestKey
	repliesCachePath string
	maxSpendUSD      float64
	spentUSD         float64 // see SpentUSD
	progress         io.Writer

	// Overridable for tests.
	newClient func(config.GraderConfig) (llmgrader.Client, error)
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
// writes a line to progress for each new one.
//
// It spends at most maxSpendUSD. Finished calls count at their actual cost, from
// the token usage that the provider reports. A new call is made only if the most it
// can cost still fits.
func NewGrader(model *Model, repliesCachePath string, maxSpendUSD float64, progress io.Writer) (*Grader, error) {
	replies, err := loadReplies(repliesCachePath)
	if err != nil {
		return nil, err
	}
	return &Grader{
		model: model, replies: replies, repliesCachePath: repliesCachePath,
		maxSpendUSD: maxSpendUSD, progress: progress,
		newClient: llmgrader.NewClient,
	}, nil
}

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

// NewCalls returns how many LLM calls Grade(problems, trials) would make, and the
// maximum cost of that invocation of Grade.
func (g *Grader) NewCalls(problems []*Problem, trials int) (calls int, maxCostUSD float64) {
	for _, p := range problems {
		request := p.gradingRequest(g.model.Grader.DefaultPrompt)
		for trial := range trials {
			if _, saved := g.replies[g.requestKey(request, trial)]; !saved {
				calls++
				maxCostUSD += g.maxCostUSD(request)
			}
		}
	}
	return calls, maxCostUSD
}

// Grade grades each problem the given number of times. If it fails, calling it
// again continues where it stopped.
func (g *Grader) Grade(ctx context.Context, problems []*Problem, trials int) ([]Result, error) {
	var results []Result
	// All the requests for a submission are made in a row, so that they share its
	// prompt cache.
	for _, p := range problems {
		result := Result{Label: p.Label, Points: p.problem.Points, Accept: p.accept,
			GradingNotes: p.assignment.GradingNotes, Statement: p.problem.Statement, Answer: p.answer}
		request := p.gradingRequest(g.model.Grader.DefaultPrompt)
		for trialIndex := range trials {
			key := g.requestKey(request, trialIndex)
			reply, saved := g.replies[key]
			if !saved {
				var err error
				reply, err = g.newReply(ctx, p.Label, request, key)
				if err != nil {
					return nil, fmt.Errorf("%s: %w", p.Label, err)
				}
			}
			trial := newTrial(reply, p.problem.Points)
			if !saved {
				fmt.Fprintf(g.progress, "%s: %s, $%.3f\n", p.Label, trial.describeMark(p.problem.Points), reply.CostUSD)
			}
			result.Trials = append(result.Trials, trial)
		}
		results = append(results, result)
	}
	return results, nil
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

// newReply asks the LLM, and saves its reply under key. If the model replied, but
// not usefully, the reply's Error says why.
func (g *Grader) newReply(ctx context.Context, label string, request llmgrader.Request, key string) (savedReply, error) {
	maxCost := g.maxCostUSD(request)
	if g.spentUSD+maxCost > g.maxSpendUSD {
		return savedReply{}, fmt.Errorf("%w: spent $%.2f of $%.2f, and the next call could cost $%.2f", ErrOverBudget, g.spentUSD, g.maxSpendUSD, maxCost)
	}
	if g.client == nil {
		client, err := g.newClient(g.model.Grader)
		if err != nil {
			return savedReply{}, err
		}
		g.client = client
	}
	reply, err := g.client.Complete(ctx, request)
	if err != nil && !errors.Is(err, llmgrader.ErrFinal) {
		// Asking again may work, so there's nothing to save.
		if !errors.Is(err, llmgrader.ErrRejected) {
			g.spentUSD += maxCost
			err = fmt.Errorf("%w (this call may have been billed, for up to $%.2f)", err, maxCost)
		}
		return savedReply{}, err
	}

	cost := g.model.Prices.costUSD(reply.Usage)
	if reply.Usage == (llmgrader.Usage{}) {
		cost = maxCost // the provider didn't say
	}
	g.spentUSD += cost
	saved := savedReply{
		Key: key, Time: time.Now().UTC(), Model: g.model.Name, Problem: label,
		Text: reply.Text, Usage: reply.Usage, CostUSD: cost,
	}
	if err != nil {
		saved.Error = strings.ToValidUTF8(err.Error(), "?")
	}
	if err := appendJSONLine(g.repliesCachePath, saved); err != nil {
		return savedReply{}, err
	}
	g.replies[key] = saved
	return saved, nil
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
