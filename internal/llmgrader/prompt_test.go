package llmgrader

import (
	"strings"
	"testing"

	"github.com/jo3-l/lonemark/internal/db"
)

func TestParseFeedback(t *testing.T) {
	tests := []struct {
		in, err string
	}{
		{`{"summary":"ok","comments":[]}`, ""},
		{"```json\n{\"summary\":\"ok\",\"comments\":[{\"quote\":\"x\",\"comment\":\"c\",\"deduction\":1}]}\n```", ""},
		{`no json here`, "no JSON object"},
		{`{"summary":"","comments":[]}`, "summary is empty"},
		{`{"summary":"s","comments":[{"comment":"c","deduction":-1}]}`, "deduction must be >= 0"},
		{`{"summary":"s","score":3}`, "unknown object member"},
	}
	for _, tc := range tests {
		_, err := ParseFeedback(tc.in)
		if tc.err == "" && err != nil || tc.err != "" && (err == nil || !strings.Contains(err.Error(), tc.err)) {
			t.Errorf("ParseFeedback(%q) = %v, want %q", tc.in, err, tc.err)
		}
	}
}

func TestFeedbackResult(t *testing.T) {
	fb := &Feedback{Summary: "s", Comments: []db.Comment{{Comment: "a", Deduction: 1.3}, {Comment: "b", Deduction: 10}}}
	if r := fb.ToResult(5); r.FeedbackComments[0].Deduction != 1.5 || r.EarnedPoints != 0 || r.FeedbackSummary != "s" {
		t.Fatalf("got %+v", r)
	}
	fb = &Feedback{Summary: "s", Comments: []db.Comment{{Comment: "a", Deduction: 0.5}}}
	if r := fb.ToResult(5); r.EarnedPoints != 4.5 {
		t.Fatalf("score = %v", r.EarnedPoints)
	}
}

func TestGradingRequestParts(t *testing.T) {
	a := &db.Assignment{Course: &db.Course{}, Problems: []db.Problem{
		{ID: "1", Statement: "One.", ShortStatement: "Site text"},
		{ID: "2(a)", Statement: "Setup A."},
		{ID: "2(b)", Statement: "Then B."},
		{ID: "2(c)", Statement: "Then C."},
		{ID: "12(a)", Statement: "Lone part."},
	}}
	tests := []struct {
		problem int
		earlier string // the <earlier_parts> contents, "" if there's no such section
		rules   bool
	}{
		{0, "", false},
		{1, "", true},
		{2, "2(a) Setup A.", true},
		{3, "2(a) Setup A.\n\n2(b) Then B.", true},
		{4, "", false},
	}
	for _, tc := range tests {
		p := a.Problems[tc.problem]
		req := NewGradingRequest("", a, p, "SOURCE", "ANSWER")
		user := req.Messages[0].Text
		_, rest, _ := strings.Cut(user, "<earlier_parts>")
		got, _, _ := strings.Cut(rest, "</earlier_parts>")
		if strings.TrimSpace(got) != tc.earlier {
			t.Errorf("%s: earlier parts = %q, want %q", p.ID, got, tc.earlier)
		}
		if got := strings.Contains(user, partRules); got != tc.rules {
			t.Errorf("%s: part rules included = %v, want %v", p.ID, got, tc.rules)
		}
		if !strings.Contains(user, "<statement>\n"+p.Statement+"\n</statement>") {
			t.Errorf("%s: statement missing:\n%s", p.ID, user)
		}
		if strings.Contains(user, "Site text") {
			t.Errorf("%s: the grader got the short text:\n%s", p.ID, user)
		}
	}
}

func TestDefaultPrompt(t *testing.T) {
	p := db.Problem{ID: "1", Statement: "One."}
	for _, tc := range []struct{ coursePrompt, defaultPrompt, want string }{
		{"Course.", "Default.", "Course."},
		{"", "Default.", "Default."},
		{"", "", "You are a strict but fair grader"},
	} {
		a := &db.Assignment{Course: &db.Course{GraderPrompt: tc.coursePrompt}, Problems: []db.Problem{p}}
		if req := NewGradingRequest(tc.defaultPrompt, a, p, "SOURCE", "ANSWER"); !strings.HasPrefix(req.System, tc.want) {
			t.Errorf("with course prompt %q and default prompt %q, the system prompt is %q", tc.coursePrompt, tc.defaultPrompt, req.System)
		}
	}
}
