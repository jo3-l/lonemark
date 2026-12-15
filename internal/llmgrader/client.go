package llmgrader

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/jo3-l/lonemark/internal/config"
)

// This file calls the LLM APIs directly because the Anthropic and OpenAI Go SDKs
// add about 75 MB to the binary.

const (
	defaultAnthropicBaseURL = "https://api.anthropic.com"
	// Base URLs of OpenAI-compatible APIs include the version.
	defaultOpenAIBaseURL = "https://api.openai.com/v1"

	// anthropicVersion is the API version that every Anthropic request must include.
	// See https://platform.claude.com/docs/en/api/versioning.
	anthropicVersion = "2023-06-01"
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
}

// Usage counts LLM tokens. InputTokens excludes the cached ones.
type Usage struct {
	InputTokens      int64 `json:"input_tokens"`
	CacheWriteTokens int64 `json:"cache_write_tokens"`
	CacheReadTokens  int64 `json:"cache_read_tokens"`
	OutputTokens     int64 `json:"output_tokens"`
}

// Client turns a request into the model's reply. One Complete sends one HTTP
// request: it never retries, so that callers can count what may be billed.
// The reply to a failed request has whatever is known of it.
type Client interface {
	Complete(ctx context.Context, req Request) (Reply, error)
}

// Errors from a Client wrap one of these if it's known what to do next.
var (
	// ErrRejected: the provider turned the request away without running the
	// model (rate limits, outages, bad credentials), so it cost nothing.
	ErrRejected = errors.New("request rejected")
	// ErrFinal: the same request would fail again, so don't retry.
	ErrFinal = errors.New("gave up")
)

// Each request may take a while (long answers, high effort).
var httpClient = &http.Client{Timeout: 15 * time.Minute}

// postJSON sends body to endpoint and decodes the response into reply. Its error
// wraps ErrRejected only if the request clearly wasn't billed. Timeouts, in
// particular, can hit after the model has run.
func postJSON(ctx context.Context, endpoint string, header http.Header, body, reply any) error {
	reqBody, err := json.Marshal(body)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(reqBody))
	if err != nil {
		return err
	}
	req.Header = header.Clone()
	req.Header.Set("Content-Type", "application/json")

	res, err := httpClient.Do(req)
	if err != nil {
		if op := (*net.OpError)(nil); errors.As(err, &op) && op.Op == "dial" { // never connected
			return fmt.Errorf("%w: %w", ErrRejected, err)
		}
		return err
	}
	defer res.Body.Close()
	resBody, readErr := io.ReadAll(res.Body)

	if res.StatusCode >= 400 {
		err := fmt.Errorf("POST %s: %s: %.1000s", endpoint, res.Status, resBody)
		if res.StatusCode == http.StatusRequestTimeout || res.StatusCode == http.StatusGatewayTimeout {
			return err
		}
		return fmt.Errorf("%w: %w", ErrRejected, err)
	}
	if readErr != nil {
		return fmt.Errorf("read response: %w", readErr)
	}
	if err := json.Unmarshal(resBody, reply); err != nil {
		return fmt.Errorf("decode response: %w", err)
	}
	return nil
}

// NewClient builds the client for the provider named in the config.
func NewClient(c config.GraderConfig) (Client, error) {
	switch c.Provider {
	case "anthropic":
		if c.APIKey == "" {
			return nil, fmt.Errorf("[grader] api_key is required for provider anthropic")
		}
		if c.Model == "" {
			return nil, fmt.Errorf("[grader] model is required for provider anthropic")
		}
		endpoint, err := url.JoinPath(cmp.Or(c.BaseURL, defaultAnthropicBaseURL), "v1/messages")
		if err != nil {
			return nil, fmt.Errorf("[grader] base_url: %w", err)
		}
		return &anthropicClient{endpoint, c}, nil
	case "openai":
		if c.Model == "" {
			return nil, fmt.Errorf("[grader] model is required for provider openai")
		}
		endpoint, err := url.JoinPath(cmp.Or(c.BaseURL, defaultOpenAIBaseURL), "chat/completions")
		if err != nil {
			return nil, fmt.Errorf("[grader] base_url: %w", err)
		}
		return &openaiClient{endpoint, c}, nil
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
	endpoint string
	cfg      config.GraderConfig
}

type anthropicRequest struct {
	Model        string             `json:"model"`
	MaxTokens    int                `json:"max_tokens"`
	System       []anthropicBlock   `json:"system"`
	Messages     []anthropicMessage `json:"messages"`
	OutputConfig struct {
		Effort string `json:"effort"`
	} `json:"output_config,omitzero"`
}

type anthropicMessage struct {
	Role    string           `json:"role"`
	Content []anthropicBlock `json:"content"`
}

// anthropicBlock is a block of content.
type anthropicBlock struct {
	Type         string `json:"type"`
	Text         string `json:"text"` // only set if Type is "text"
	CacheControl struct {
		Type string `json:"type"`
	} `json:"cache_control,omitzero"`
}

type anthropicReply struct {
	Content     []anthropicBlock `json:"content"`
	StopReason  string           `json:"stop_reason"`
	StopDetails struct {
		Category    string `json:"category"`
		Explanation string `json:"explanation"`
	} `json:"stop_details"`
	Usage struct {
		InputTokens              int64 `json:"input_tokens"`
		CacheCreationInputTokens int64 `json:"cache_creation_input_tokens"`
		CacheReadInputTokens     int64 `json:"cache_read_input_tokens"`
		OutputTokens             int64 `json:"output_tokens"`
	} `json:"usage"`
}

func (c *anthropicClient) Complete(ctx context.Context, r Request) (Reply, error) {
	req := anthropicRequest{
		Model:     c.cfg.Model,
		MaxTokens: c.cfg.MaxTokensPerCall,
		System:    []anthropicBlock{{Type: "text", Text: r.System}},
	}
	req.OutputConfig.Effort = c.cfg.Effort
	for i, m := range r.Messages {
		var content []anthropicBlock
		if i == 0 && r.Context != "" {
			// Cache everything up to here: the problems of a submission are
			// graded one after another, so later ones reuse it.
			shared := anthropicBlock{Type: "text", Text: r.Context}
			shared.CacheControl.Type = "ephemeral"
			content = append(content, shared)
		}
		content = append(content, anthropicBlock{Type: "text", Text: m.Text})
		req.Messages = append(req.Messages, anthropicMessage{m.Role, content})
	}

	header := http.Header{}
	header.Set("X-Api-Key", c.cfg.APIKey)
	header.Set("Anthropic-Version", anthropicVersion)
	var msg anthropicReply
	if err := postJSON(ctx, c.endpoint, header, req, &msg); err != nil {
		return Reply{}, err
	}

	var text strings.Builder
	for _, b := range msg.Content {
		if b.Type == "text" {
			text.WriteString(b.Text)
		}
	}
	reply := Reply{Text: text.String(), Usage: Usage{
		InputTokens: msg.Usage.InputTokens, OutputTokens: msg.Usage.OutputTokens,
		CacheWriteTokens: msg.Usage.CacheCreationInputTokens, CacheReadTokens: msg.Usage.CacheReadInputTokens,
	}}
	switch msg.StopReason {
	case "refusal":
		err := "model declined to grade"
		if d := msg.StopDetails; d.Category != "" || d.Explanation != "" {
			err += fmt.Sprintf(" (%s: %s)", d.Category, d.Explanation)
		}
		return reply, fmt.Errorf("%w: %s", ErrFinal, err)
	case "max_tokens":
		return reply, fmt.Errorf("%w: response hit the token limit (%d); raise [grader] max_tokens_per_call", ErrFinal, c.cfg.MaxTokensPerCall)
	}
	return reply, nil
}

// openaiClient uses any OpenAI-compatible Chat Completions endpoint.
type openaiClient struct {
	endpoint string
	cfg      config.GraderConfig
}

type openaiRequest struct {
	Model               string          `json:"model"`
	MaxCompletionTokens int             `json:"max_completion_tokens"`
	ReasoningEffort     string          `json:"reasoning_effort,omitzero"`
	Messages            []openaiMessage `json:"messages"`
}

type openaiMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type openaiReply struct {
	Choices []struct {
		FinishReason string        `json:"finish_reason"`
		Message      openaiMessage `json:"message"`
	} `json:"choices"`
	Usage struct {
		PromptTokens        int64 `json:"prompt_tokens"`
		CompletionTokens    int64 `json:"completion_tokens"`
		PromptTokensDetails struct {
			CachedTokens int64 `json:"cached_tokens"`
		} `json:"prompt_tokens_details"`
	} `json:"usage"`
}

func (c *openaiClient) Complete(ctx context.Context, r Request) (Reply, error) {
	req := openaiRequest{
		Model:               c.cfg.Model,
		MaxCompletionTokens: c.cfg.MaxTokensPerCall,
		ReasoningEffort:     c.cfg.Effort,
		Messages:            []openaiMessage{{"system", r.System}},
	}
	for i, m := range r.Messages {
		if i == 0 {
			m.Text = r.Context + m.Text // OpenAI caches shared prefixes by itself
		}
		req.Messages = append(req.Messages, openaiMessage{m.Role, m.Text})
	}

	header := http.Header{}
	if c.cfg.APIKey != "" { // local endpoints may need none
		header.Set("Authorization", "Bearer "+c.cfg.APIKey)
	}
	var resp openaiReply
	if err := postJSON(ctx, c.endpoint, header, req, &resp); err != nil {
		return Reply{}, err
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
		return reply, fmt.Errorf("%w: response hit the token limit (%d); raise [grader] max_tokens_per_call", ErrFinal, c.cfg.MaxTokensPerCall)
	case "content_filter":
		return reply, fmt.Errorf("%w: model declined to grade (content filter)", ErrFinal)
	}
	return reply, nil
}

// fakeClient is for developing lonemark without an LLM. It highlights the first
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
