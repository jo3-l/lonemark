package llmgrader

import (
	"cmp"
	_ "embed"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"math"
	"slices"
	"strings"

	"github.com/jo3-l/lonemark/internal/db"
)

// builtInPrompt is the grader prompt if neither the course nor the config file has one.
//
//go:embed default-prompt.txt
var builtInPrompt string

// outputFormat is appended to every grader system prompt.
const outputFormat = `## Output format

Reply with only a JSON object, no other text:

{"summary": "...", "comments": [{"quote": "...", "comment": "...", "deduction": 1.5, "serious": false}]}

- summary: one or two sentences on the answer as a whole.
- comments: the specific issues, in the order they occur in the answer.
  - quote: a short passage (a phrase or one sentence) copied exactly, character for character, from the student's answer source, which the comment is about. Prefer quoting prose, or whole formulas including their $ signs; never cut a formula in half. Quote enough that the text appears only once in the answer. Use "" for a comment about something missing or about the answer as a whole.
  - comment: what is wrong or missing, and why. Be concise and specific.
  - deduction: the points this issue costs, in half points (0, 0.5, 1, ...). Use 0 for a remark that costs nothing. The problem's score is its points minus the sum of all deductions, so every lost point must be a deduction on some comment, and a perfect answer has no deductions.
  - serious: true only for a fundamental flaw: a false claim the argument depends on, circular reasoning, or proving the wrong statement.
- Write summary and comments as Typst markup, not Markdown or LaTeX: math in $...$ with Typst math syntax (e.g. $O(n log n)$, $x_i^2$, $sum_(i=1)^n a_i$, $epsilon > 0$), _emphasis_, *bold*. Don't use [ ] brackets or # outside math.`

// partRules is added to the request for a part of a multi-part problem.
const partRules = `## Parts of one problem

The answer is to one part of a multi-part problem, and each part is graded separately.

- The answer may use the setup and the results stated in earlier parts, even if the student's answers to those parts are wrong, incomplete or missing. Don't deduct here for a mistake made in an earlier part, or for correct reasoning from a wrong result found there: it's accounted for there.
- It may not assume the result of a later part, unless the student proves that result without relying on this one.
- If the answer refers to work in another part (e.g. "see part (a)"), find that work in the submission and grade it as if it were written here. Use "" as the quote for comments on it.`

// splitID splits a problem id into its problem and part: "2(a)" is "2" and
// "(a)". The part is "" if the problem has no parts.
func splitID(id string) (problem, part string) {
	if i := strings.Index(id, "("); i > 0 {
		return id[:i], id[i:]
	}
	return id, ""
}

// otherParts returns the parts of p's problem that come before p, and
// whether p has any other parts at all.
func otherParts(a *db.Assignment, p db.Problem) (earlier []db.Problem, multi bool) {
	problem, part := splitID(p.ID)
	if part == "" {
		return nil, false
	}
	before := true
	for _, q := range a.Problems {
		if q.ID == p.ID {
			before = false
			continue
		}
		if qp, qpart := splitID(q.ID); qp == problem && qpart != "" {
			multi = true
			if before {
				earlier = append(earlier, q)
			}
		}
	}
	return earlier, multi
}

// NewGradingRequest returns the request to grade answer, which is the answer to p
// in submissionSource.
//
// The system prompt is the course's grader prompt (or else defaultPrompt, or else
// the built-in prompt) and the assignment's notes. The user message has the whole
// submission, and the problem's notes, statement and answer. A part of a multi-part
// problem also gets the statements of the earlier parts, which hold any shared setup.
//
// System and Context must not depend on p, or prompt caching stops working.
func NewGradingRequest(defaultPrompt string, a *db.Assignment, p db.Problem, submissionSource, answer string) Request {
	var sys strings.Builder
	sys.WriteString(strings.TrimSpace(cmp.Or(a.Course.GraderPrompt, defaultPrompt, builtInPrompt)) + "\n\n")
	if n := strings.TrimSpace(a.GradingNotes); n != "" {
		sys.WriteString("## Notes for this assignment\n\n" + n + "\n\n")
	}
	sys.WriteString(outputFormat)

	context := fmt.Sprintf(`Here is the student's complete submission (Typst source), for context. Other problems are graded separately; you may use them to resolve references.

<submission>
%s
</submission>

`, submissionSource)

	var user strings.Builder
	fmt.Fprintf(&user, "Grade problem %s (%g points). Grade only the answer to this problem.\n\n", p.ID, p.Points)
	if n := strings.TrimSpace(p.GradingNotes); n != "" {
		user.WriteString("## Notes for this problem\n\n" + n + "\n\n")
	}
	earlier, multi := otherParts(a, p)
	if multi {
		user.WriteString(partRules + "\n\n")
	}
	if len(earlier) > 0 {
		user.WriteString("The earlier parts of this problem, for their setup and results:\n\n<earlier_parts>\n")
		for _, q := range earlier {
			fmt.Fprintf(&user, "%s %s\n\n", q.ID, strings.TrimSpace(q.Statement))
		}
		user.WriteString("</earlier_parts>\n\n")
	}

	fmt.Fprintf(&user, `<statement>
%s
</statement>

<answer>
%s
</answer>`, strings.TrimSpace(p.Statement), answer)

	return Request{System: sys.String(), Context: context, Messages: []Message{{"user", user.String()}}}
}

// Feedback is the JSON the grader returns for one problem.
type Feedback struct {
	Summary  string       `json:"summary"`
	Comments []db.Comment `json:"comments"`
}

// ParseFeedback reads the feedback in a model's reply and validates it. The reply
// may have other text around the JSON object.
func ParseFeedback(reply string) (*Feedback, error) {
	start, end := strings.Index(reply, "{"), strings.LastIndex(reply, "}")
	if start < 0 || end < start {
		return nil, fmt.Errorf("no JSON object found")
	}
	dec := jsontext.NewDecoder(strings.NewReader(reply[start : end+1]))
	var fb Feedback
	err := json.UnmarshalDecode(dec, &fb, json.RejectUnknownMembers(true))
	if err != nil {
		return nil, fmt.Errorf("JSON: %v", err)
	}
	if strings.TrimSpace(fb.Summary) == "" {
		return nil, fmt.Errorf("summary is empty")
	}
	for i, c := range fb.Comments {
		if strings.TrimSpace(c.Comment) == "" {
			return nil, fmt.Errorf("comment %d is empty", i+1)
		}
		if c.Deduction < 0 {
			return nil, fmt.Errorf("comment %d: deduction must be >= 0", i+1)
		}
	}
	return &fb, nil
}

// ToResult returns the outcome for a problem worth maxPoints: deductions are
// rounded to half points, and the score is maxPoints minus the deductions, or 0
// if they exceed it.
func (fb *Feedback) ToResult(maxPoints float64) *db.ProblemResult {
	comments := slices.Clone(fb.Comments)
	var total float64
	for i := range comments {
		c := &comments[i]
		c.Deduction = math.Round(c.Deduction*2) / 2
		total += c.Deduction
	}
	return &db.ProblemResult{
		EarnedPoints:     max(0, maxPoints-total),
		FeedbackSummary:  fb.Summary,
		FeedbackComments: comments,
	}
}
