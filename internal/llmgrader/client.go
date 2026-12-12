package llmgrader

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/anthropics/anthropic-sdk-go"
	aoption "github.com/anthropics/anthropic-sdk-go/option"
	"github.com/anthropics/anthropic-sdk-go/shared/constant"
	"github.com/openai/openai-go/v3"
	ooption "github.com/openai/openai-go/v3/option"
	"github.com/openai/openai-go/v3/shared"

	"github.com/jo3-l/lonemark/internal/config"
)

// Message is one turn of a conversation.
type Message struct {
	Role string // "user" or "assistant"
	Text string
}

// Request is a provider-neutral completion request.
type Request struct {
	System string
	// Context starts the first user message. System and Context are the same
	// for every problem of a submission, so providers can cache them.
	Context  string
	Messages []Message
}

// Reply is the model's reply to a Request.
type Reply struct {
	Text  string
	Usage Usage
	// ExtraCalls is how many more model calls the provider made to serve the
	// request, beyond the first (refusal fallbacks).
	ExtraCalls int
}

// Usage counts LLM tokens. InputTokens excludes the cached ones.
type Usage struct {
	InputTokens      int64 `json:"input_tokens"`
	CacheWriteTokens int64 `json:"cache_write_tokens"`
	CacheReadTokens  int64 `json:"cache_read_tokens"`
	OutputTokens     int64 `json:"output_tokens"`
}

func (u *Usage) Add(v Usage) {
	u.InputTokens += v.InputTokens
	u.CacheWriteTokens += v.CacheWriteTokens
	u.CacheReadTokens += v.CacheReadTokens
	u.OutputTokens += v.OutputTokens
}

// Client turns a request into the model's reply. One Complete sends one HTTP
// request: it never retries, so that callers can count what may be billed.
// The reply to a failed request has whatever is known of it.
type Client interface {
	Complete(ctx context.Context, req Request) (Reply, error)
}

// Errors from a Client wrap one of these if it's known what to do next.
var (
	// errRejected: the provider turned the request away without running the
	// model (rate limits, outages, bad credentials), so it cost nothing.
	errRejected = errors.New("request rejected")
	// errFinal: the same request would fail again, so don't retry.
	errFinal = errors.New("gave up")
)

// requestError wraps the error of a request whose response was res (nil if
// there was none). Anything that isn't clearly a rejection may have been
// billed: timeouts, in particular, can hit after the model has run.
func requestError(res *http.Response, err error) error {
	rejected := false
	if res != nil {
		rejected = res.StatusCode >= 400 &&
			res.StatusCode != http.StatusRequestTimeout && res.StatusCode != http.StatusGatewayTimeout
	} else if op := (*net.OpError)(nil); errors.As(err, &op) {
		rejected = op.Op == "dial" // never connected
	}
	if rejected {
		return fmt.Errorf("%w: %w", errRejected, err)
	}
	return err
}

// Each request may take a while (long answers, high effort); setting the
// timeout also lifts the Anthropic SDK's limit on non-streaming requests.
const requestTimeout = 15 * time.Minute

// NewClient builds the client for the provider named in the config.
func NewClient(c config.GraderConfig) (Client, error) {
	if c.MaxTokensPerCall == 0 {
		c.MaxTokensPerCall = 16000
	}
	switch c.Provider {
	case "anthropic":
		if c.APIKey == "" {
			return nil, fmt.Errorf("[grader] api_key is required for provider anthropic")
		}
		if c.Model == "" {
			c.Model = "claude-opus-5-5"
		}
		opts := []aoption.RequestOption{aoption.WithAPIKey(c.APIKey),
			aoption.WithRequestTimeout(requestTimeout), aoption.WithMaxRetries(0)}
		if c.BaseURL != "" {
			opts = append(opts, aoption.WithBaseURL(c.BaseURL))
		}
		return &anthropicClient{anthropic.NewClient(opts...), c}, nil
	case "openai":
		if c.Model == "" {
			return nil, fmt.Errorf("[grader] model is required for provider openai")
		}
		opts := []ooption.RequestOption{ooption.WithRequestTimeout(requestTimeout), ooption.WithMaxRetries(0)}
		if c.APIKey != "" { // local endpoints may need none
			opts = append(opts, ooption.WithAPIKey(c.APIKey))
		}
		if c.BaseURL != "" {
			opts = append(opts, ooption.WithBaseURL(c.BaseURL))
		}
		return &openaiClient{openai.NewClient(opts...), c}, nil
	case "fake":
		return fakeClient{}, nil
	case "":
		return nil, fmt.Errorf("[grader] provider is not set in lonemark.toml")
	default:
		return nil, fmt.Errorf("[grader] unknown provider %q (use \"anthropic\" or \"openai\")", c.Provider)
	}
}

// anthropicClient uses the Anthropic Messages API.
type anthropicClient struct {
	api anthropic.Client
	cfg config.GraderConfig
}

// Models that accept server-side refusal fallbacks.
var anthropicFallbackModels = map[string]bool{
	"claude-fable-5-2": true, "claude-fable-5-1": true, "claude-opus-5-5": true,
	"claude-opus-5": true, "claude-sonnet-5-5": true,
}

func (c *anthropicClient) Complete(ctx context.Context, r Request) (Reply, error) {
	params := anthropic.BetaMessageNewParams{
		Model:        anthropic.Model(c.cfg.Model),
		MaxTokens:    int64(c.cfg.MaxTokensPerCall),
		System:       []anthropic.BetaTextBlockParam{{Text: r.System}},
		OutputConfig: anthropic.BetaOutputConfigParam{Effort: anthropic.BetaOutputConfigEffort(c.cfg.Effort)},
	}
	for i, m := range r.Messages {
		var content []anthropic.BetaContentBlockParamUnion
		if i == 0 && r.Context != "" {
			// Cache everything up to here: the problems of a submission are
			// graded one after another, so later ones reuse it.
			content = append(content, anthropic.BetaContentBlockParamUnion{OfText: &anthropic.BetaTextBlockParam{
				Text: r.Context, CacheControl: anthropic.NewBetaCacheControlEphemeralParam(),
			}})
		}
		params.Messages = append(params.Messages, anthropic.BetaMessageParam{
			Role:    anthropic.BetaMessageParamRole(m.Role),
			Content: append(content, anthropic.NewBetaTextBlock(m.Text)),
		})
	}
	if anthropicFallbackModels[c.cfg.Model] {
		// If a safety classifier declines, retry on a fallback model server-side.
		params.Fallbacks = anthropic.BetaFallbacksParamUnion{OfDefault: constant.ValueOf[constant.Default]()}
		params.Betas = []anthropic.AnthropicBeta{anthropic.AnthropicBetaServerSideFallback2026_07_01}
	}
	var res *http.Response
	msg, err := c.api.Beta.Messages.New(ctx, params, aoption.WithResponseInto(&res))
	if err != nil {
		return Reply{}, requestError(res, err)
	}
	var text strings.Builder
	for _, b := range msg.Content {
		if b.Type == "text" {
			text.WriteString(b.Text)
		}
	}
	reply := Reply{Text: text.String()}
	reply.Usage, reply.ExtraCalls = anthropicUsage(msg.Usage)
	switch msg.StopReason {
	case anthropic.BetaStopReasonRefusal:
		err := "model declined to grade"
		if d := msg.StopDetails; d.Category != "" || d.Explanation != "" {
			err += fmt.Sprintf(" (%s: %s)", d.Category, d.Explanation)
		}
		return reply, fmt.Errorf("%w: %s", errFinal, err)
	case anthropic.BetaStopReasonMaxTokens:
		return reply, fmt.Errorf("%w: response hit the token limit (%d); raise [grader] max_tokens_per_call", errFinal, c.cfg.MaxTokensPerCall)
	}
	return reply, nil
}

// anthropicUsage totals the usage of a request, and counts the model calls
// after the first. With fallbacks, the top-level usage covers only the last
// model tried; Iterations has all of them.
func anthropicUsage(u anthropic.BetaUsage) (total Usage, extraCalls int) {
	for _, it := range u.Iterations {
		total.Add(Usage{
			InputTokens: it.InputTokens, OutputTokens: it.OutputTokens,
			CacheWriteTokens: it.CacheCreationInputTokens, CacheReadTokens: it.CacheReadInputTokens,
		})
	}
	if len(u.Iterations) > 0 {
		return total, len(u.Iterations) - 1
	}
	return Usage{
		InputTokens: u.InputTokens, OutputTokens: u.OutputTokens,
		CacheWriteTokens: u.CacheCreationInputTokens, CacheReadTokens: u.CacheReadInputTokens,
	}, 0
}

// openaiClient uses any OpenAI-compatible Chat Completions endpoint.
type openaiClient struct {
	api openai.Client
	cfg config.GraderConfig
}

func (c *openaiClient) Complete(ctx context.Context, r Request) (Reply, error) {
	params := openai.ChatCompletionNewParams{
		Model:               shared.ChatModel(c.cfg.Model),
		MaxCompletionTokens: openai.Int(int64(c.cfg.MaxTokensPerCall)),
		ReasoningEffort:     shared.ReasoningEffort(c.cfg.Effort),
		Messages:            []openai.ChatCompletionMessageParamUnion{openai.SystemMessage(r.System)},
	}
	for i, m := range r.Messages {
		if i == 0 {
			m.Text = r.Context + m.Text // OpenAI caches shared prefixes by itself
		}
		if m.Role == "assistant" {
			params.Messages = append(params.Messages, openai.AssistantMessage(m.Text))
		} else {
			params.Messages = append(params.Messages, openai.UserMessage(m.Text))
		}
	}
	var res *http.Response
	resp, err := c.api.Chat.Completions.New(ctx, params, ooption.WithResponseInto(&res))
	if err != nil {
		return Reply{}, requestError(res, err)
	}
	cached := resp.Usage.PromptTokensDetails.CachedTokens
	reply := Reply{Usage: Usage{
		InputTokens: resp.Usage.PromptTokens - cached, CacheReadTokens: cached,
		OutputTokens: resp.Usage.CompletionTokens,
	}}
	if len(resp.Choices) == 0 {
		return reply, fmt.Errorf("no choices in response")
	}
	ch := resp.Choices[0]
	reply.Text = ch.Message.Content
	switch ch.FinishReason {
	case "length":
		return reply, fmt.Errorf("%w: response hit the token limit (%d); raise [grader] max_tokens_per_call", errFinal, c.cfg.MaxTokensPerCall)
	case "content_filter":
		return reply, fmt.Errorf("%w: model declined to grade (content filter)", errFinal)
	}
	return reply, nil
}

// fakeClient is for trying the app without an LLM: it highlights the first
// line of the answer and deducts half a point.
type fakeClient struct{}

func (fakeClient) Complete(ctx context.Context, r Request) (Reply, error) {
	last := r.Messages[len(r.Messages)-1].Text
	ans := last
	if i := strings.LastIndex(last, "<answer>\n"); i >= 0 {
		ans = last[i+len("<answer>\n"):]
		ans, _, _ = strings.Cut(ans, "\n</answer>")
	}
	quote := ""
	for _, l := range strings.Split(ans, "\n") {
		l = strings.TrimSpace(l)
		if len(l) > 12 && !strings.HasPrefix(l, "#") && !strings.HasPrefix(l, "$") {
			quote = l
			if len(quote) > 60 {
				quote = quote[:strings.LastIndex(quote[:60], " ")]
			}
			break
		}
	}
	out := map[string]any{
		"summary": "Fake grader: this is placeholder feedback.",
		"comments": []map[string]any{
			{"quote": quote, "comment": "Justify this step; why does $n >= 1$ hold here?", "deduction": 0.5, "serious": false},
			{"quote": "", "comment": "A remark that costs nothing.", "deduction": 0},
		},
	}
	b, _ := json.Marshal(out)
	return Reply{Text: string(b)}, nil
}
