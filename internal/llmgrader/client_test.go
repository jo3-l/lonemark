package llmgrader

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/jo3-l/lonemark/internal/config"
	"github.com/jo3-l/lonemark/internal/db"
)

// Two problems of a submission must send the same bytes up to the cache
// breakpoint, or the cache never hits.
func TestPromptCaching(t *testing.T) {
	a := &db.Assignment{Course: &db.Course{GraderPrompt: "Be fair."}, GradingNotes: "Assignment note.", Problems: []db.Problem{
		{ID: "1", Statement: "One.", GradingNotes: "Problem note."},
		{ID: "2(a)", Statement: "Setup A."},
		{ID: "2(b)", Statement: "Then B."},
	}}

	type block struct {
		Text         string         `json:"text"`
		CacheControl jsontext.Value `json:"cache_control"`
	}
	type body struct {
		System   jsontext.Value `json:"system"`
		Messages []struct {
			Content jsontext.Value `json:"content"`
		} `json:"messages"`
	}
	tests := []struct {
		provider, reply string
	}{
		{"anthropic", `{"type":"message","role":"assistant","stop_reason":"end_turn","content":[{"type":"text","text":"ok"}]}`},
		{"openai", `{"choices":[{"finish_reason":"stop","message":{"role":"assistant","content":"ok"}}]}`},
	}
	for _, tc := range tests {
		t.Run(tc.provider, func(t *testing.T) {
			var got []body
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				raw, _ := io.ReadAll(r.Body)
				var b body
				if err := json.Unmarshal(raw, &b); err != nil {
					t.Errorf("request: %v", err)
				}
				got = append(got, b)
				w.Header().Set("Content-Type", "application/json")
				io.WriteString(w, tc.reply)
			}))
			defer srv.Close()
			c, err := NewClient(config.GraderConfig{Provider: tc.provider, Model: "test", APIKey: "test", BaseURL: srv.URL, MaxTokensPerCall: 16000})
			if err != nil {
				t.Fatal(err)
			}
			for _, p := range a.Problems {
				reply, err := c.Complete(context.Background(), buildRequest("", a, p, "SOURCE", "ANSWER"))
				if err != nil || reply.Text != "ok" {
					t.Fatalf("Complete = %+v, %v", reply, err)
				}
			}

			var first string
			for i, b := range got {
				var prefix, task string
				if tc.provider == "anthropic" {
					var blocks []block
					if err := json.Unmarshal(b.Messages[0].Content, &blocks); err != nil || len(blocks) != 2 {
						t.Fatalf("content = %s (%v)", b.Messages[0].Content, err)
					}
					if !strings.Contains(string(blocks[0].CacheControl), "ephemeral") || blocks[1].CacheControl != nil {
						t.Errorf("cache breakpoint not on the first block only: %s", b.Messages[0].Content)
					}
					prefix, task = string(b.System)+blocks[0].Text, blocks[1].Text
				} else {
					var user string
					if err := json.Unmarshal(b.Messages[1].Content, &user); err != nil {
						t.Fatal(err)
					}
					before, after, _ := strings.Cut(user, "Grade problem ")
					prefix, task = string(b.Messages[0].Content)+before, "Grade problem "+after
				}
				if i == 0 {
					first = prefix
				}
				if prefix != first || !strings.Contains(prefix, "SOURCE") {
					t.Errorf("request %d: prefix differs or lacks the submission:\n%s", i, prefix)
				}
				if !strings.HasPrefix(task, "Grade problem "+a.Problems[i].ID+" ") || strings.Contains(task, "Problem note.") != (i == 0) {
					t.Errorf("request %d: task = %s", i, task)
				}
			}
		})
	}
}

func TestModelRequired(t *testing.T) {
	for _, provider := range []string{"anthropic", "openai"} {
		_, err := NewClient(config.GraderConfig{Provider: provider, APIKey: "test"})
		if err == nil || !strings.Contains(err.Error(), "model is required") {
			t.Errorf("%s: error = %v, want one about the model", provider, err)
		}
	}
}

// Every Complete must send exactly one request, and say whether a failure
// was free, may have been billed, or would repeat.
func TestClientErrors(t *testing.T) {
	const anthropicUsage = `"usage":{"input_tokens":10,"cache_read_input_tokens":5,"output_tokens":7}`
	tests := []struct {
		name, provider string
		status         int
		contentType    string
		body           string
		want           error // nil: neither errRejected nor errFinal
		usage          Usage
		extra          int
	}{
		{"rate limit", "anthropic", 429, "application/json", `{"type":"error","error":{"type":"rate_limit_error","message":"slow down"}}`, errRejected, Usage{}, 0},
		{"rate limit", "openai", 429, "application/json", `{"error":{"message":"slow down"}}`, errRejected, Usage{}, 0},
		{"HTML outage", "anthropic", 502, "text/html", `<html>`, errRejected, Usage{}, 0},
		{"HTML outage", "openai", 502, "text/html", `<html>`, errRejected, Usage{}, 0},
		{"gateway timeout", "anthropic", 504, "application/json", `{}`, nil, Usage{}, 0},
		{"gateway timeout", "openai", 504, "application/json", `{}`, nil, Usage{}, 0},
		{"garbled reply", "anthropic", 200, "application/json", `{`, nil, Usage{}, 0},
		{"garbled reply", "openai", 200, "application/json", `{`, nil, Usage{}, 0},
		{"truncated", "anthropic", 200, "application/json", `{"stop_reason":"max_tokens","content":[],` + anthropicUsage + `}`,
			errFinal, Usage{InputTokens: 10, CacheReadTokens: 5, OutputTokens: 7}, 0},
		{"truncated", "openai", 200, "application/json",
			`{"choices":[{"finish_reason":"length","message":{"content":"{"}}],"usage":{"prompt_tokens":15,"completion_tokens":7,"prompt_tokens_details":{"cached_tokens":5}}}`,
			errFinal, Usage{InputTokens: 10, CacheReadTokens: 5, OutputTokens: 7}, 0},
		{"refused after a fallback", "anthropic", 200, "application/json",
			`{"stop_reason":"refusal","content":[],"usage":{"input_tokens":1,"output_tokens":2,"iterations":[{"type":"message","input_tokens":10,"output_tokens":20},{"type":"fallback_message","input_tokens":1,"output_tokens":2}]}}`,
			errFinal, Usage{InputTokens: 11, OutputTokens: 22}, 1},
	}
	for _, tc := range tests {
		t.Run(tc.provider+" "+tc.name, func(t *testing.T) {
			requests := 0
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requests++
				w.Header().Set("Content-Type", tc.contentType)
				w.WriteHeader(tc.status)
				io.WriteString(w, tc.body)
			}))
			defer srv.Close()
			c, err := NewClient(config.GraderConfig{Provider: tc.provider, Model: "test", APIKey: "test", BaseURL: srv.URL, MaxTokensPerCall: 16000})
			if err != nil {
				t.Fatal(err)
			}
			reply, err := c.Complete(context.Background(), Request{Messages: []Message{{"user", "hi"}}})
			if err == nil || errors.Is(err, errRejected) != (tc.want == errRejected) || errors.Is(err, errFinal) != (tc.want == errFinal) {
				t.Errorf("error = %v, want kind %v", err, tc.want)
			}
			if requests != 1 {
				t.Errorf("sent %d requests, want 1", requests)
			}
			if reply.Usage != tc.usage || reply.ExtraCalls != tc.extra {
				t.Errorf("reply = %+v, want usage %+v and %d extra calls", reply, tc.usage, tc.extra)
			}
		})
	}

	// Nothing is sent if the connection fails.
	srv := httptest.NewServer(nil)
	srv.Close()
	for _, provider := range []string{"anthropic", "openai"} {
		c, _ := NewClient(config.GraderConfig{Provider: provider, Model: "test", APIKey: "test", BaseURL: srv.URL, MaxTokensPerCall: 16000})
		if _, err := c.Complete(context.Background(), Request{Messages: []Message{{"user", "hi"}}}); !errors.Is(err, errRejected) {
			t.Errorf("%s: connection refused: %v, want errRejected", provider, err)
		}
	}
}
