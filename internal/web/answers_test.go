package web

import (
	"context"
	"reflect"
	"strings"
	"testing"

	"github.com/jo3-l/lonemark/internal/db"
)

// A highlight that compiles but doesn't show up properly is dropped, without
// affecting the others.
func TestRenderAnswersDropsBrokenHighlights(t *testing.T) {
	site := newTestSite(t)
	answerWithQuotes := func(source string, quotes ...string) answerJob {
		result := &db.ProblemResult{}
		for _, quote := range quotes {
			result.FeedbackComments = append(result.FeedbackComments, db.Comment{Quote: quote})
		}
		return newAnswerJob(0, source, result)
	}
	preamble := "#import \"typst-common/assignment-template.typ\": *\n#show: assignment"
	rendered := site.renderAnswers(context.Background(), preamble, nil, []answerJob{
		answerWithQuotes("Run `sort(a)` first.", "sort", "first."),
		answerWithQuotes("By induction.", "induction"),
	})
	for i, want := range [][]int{{2}, {1}} {
		got := rendered[i]
		if got.err != nil || !reflect.DeepEqual(got.highlighted, want) || strings.Contains(got.html, "lm-mark") {
			t.Errorf("answer %d: got %+v, want highlights %v", i, got, want)
		}
	}
}
