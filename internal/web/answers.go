package web

import (
	"context"
	"fmt"
	"html/template"
	"slices"
	"sort"

	"github.com/jo3-l/lonemark/internal/assignmenttypst"
	"github.com/jo3-l/lonemark/internal/db"
	"github.com/jo3-l/lonemark/internal/typst"
)

// renderProblems renders every problem card: statement (or its short version), the
// submitted answer if there is one, and once grades are returned, highlights and
// feedback. figures are the assignment's.
func (s *Server) renderProblems(ctx context.Context, p progress, figures map[string][]byte) []problemView {
	problems := p.Assignment.Problems
	statements := s.renderStatements(ctx, p.Assignment, figures)
	answers := make([]answerView, len(problems))
	if p.Submission != nil {
		answers = s.renderSubmission(ctx, p, figures)
	}

	views := make([]problemView, len(problems))
	for i, problem := range problems {
		view := problemView{
			ID:           problem.ID,
			Anchor:       anchorID(problem.ID),
			Points:       formatPoints(problem.Points),
			Bonus:        problem.Bonus,
			ScoreClass:   "tbd",
			Statement:    template.HTML(statements[i].HTML),
			StatementErr: statements[i].Err,
			Answer:       answers[i],
		}
		if p.Missed {
			view.Earned, view.ScoreClass = "0", scoreClass(0, problem)
		} else if result := p.result(problem.ID); result != nil {
			counted := p.countedPoints(problem, result)
			view.Earned, view.ScoreClass = formatPoints(counted), scoreClass(counted, problem)
			view.ScoreNote = p.scoreNote(problem, result)
		}
		views[i] = view
	}
	return views
}

func (p progress) scoreNote(problem db.Problem, result *db.ProblemResult) string {
	if p.countedPoints(problem, result) == result.EarnedPoints {
		return ""
	}
	limit := "the original score"
	if p.originalResult(problem.ID).EarnedPoints < db.ResubmissionCap*problem.Points {
		limit = formatPercent(db.ResubmissionCap, 1)
	}
	return fmt.Sprintf("Resubmission graded %s/%s, capped at %s.", formatPoints(result.EarnedPoints), formatPoints(problem.Points), limit)
}

// scoreClass is the style of the score box for a problem whose score is known.
func scoreClass(earned float64, problem db.Problem) string {
	switch {
	case earned == 0 && problem.Bonus:
		return ""
	case earned == 0:
		return "zero"
	case earned < problem.Points:
		return "part"
	default:
		return "full"
	}
}

func (s *Server) renderStatements(ctx context.Context, a *db.Assignment, figures map[string][]byte) []typst.RenderedPart {
	var parts []string
	for _, p := range a.Problems {
		parts = append(parts, p.SiteStatement())
	}
	return assignmenttypst.RenderSnippets(ctx, s.typst, parts, figures)
}

// renderSubmission renders the submitted answer to each problem, with
// highlights and feedback once grades are returned. figures are the
// assignment's, which answers may use.
func (s *Server) renderSubmission(ctx context.Context, p progress, figures map[string][]byte) []answerView {
	a := p.Assignment
	views := make([]answerView, len(a.Problems))
	content, err := s.db.SubmissionContent(p.Submission.ID)
	if err != nil {
		for i := range views {
			views[i].Err = "Could not read the submission: " + err.Error()
		}
		return views
	}

	var jobs []answerJob
	for i, problem := range a.Problems {
		if source := content.Answers.ByProblem[problem.ID]; source != "" {
			jobs = append(jobs, newAnswerJob(i, source, p.result(problem.ID)))
		}
	}
	rendered := s.renderAnswers(ctx, content.Answers.Preamble, mergeFiles(figures, content.Files), jobs)
	for k, job := range jobs {
		view := answerView{Source: job.source, HTML: template.HTML(rendered[k].html)}
		if rendered[k].err != nil {
			view.Err = rendered[k].err.Error()
		}
		if job.result != nil {
			view.Feedback = s.renderFeedback(ctx, job, rendered[k].highlighted)
		}
		views[job.problemIndex] = view
	}
	return views
}

// answerJob is one non-empty answer to render.
type answerJob struct {
	problemIndex int // into the assignment's problems
	source       string
	result       *db.ProblemResult // nil until grades are returned

	highlights       []assignmenttypst.Highlight // for the comments whose quotes can be highlighted, numbered from 1
	highlightNumbers []int                       // for each comment, the number of its highlight, or 0 if it has none
}

func newAnswerJob(problemIndex int, source string, result *db.ProblemResult) answerJob {
	job := answerJob{problemIndex: problemIndex, source: source, result: result}
	if result == nil {
		return job
	}
	var candidates []assignmenttypst.Highlight
	for i, c := range result.FeedbackComments {
		candidates = append(candidates, assignmenttypst.Highlight{N: i, Quote: c.Quote})
	}
	_, highlightable := assignmenttypst.ApplyHighlights(source, candidates)
	job.highlightNumbers = make([]int, len(candidates))
	for k, i := range highlightable {
		job.highlights = append(job.highlights, assignmenttypst.Highlight{N: k + 1, Quote: candidates[i].Quote})
		job.highlightNumbers[i] = k + 1
	}
	return job
}

// renderedAnswer is the rendering of an answerJob.
type renderedAnswer struct {
	html        string
	highlighted []int // numbers of the highlights in html
	err         error
}

// renderAnswers renders the answers with highlights.
func (s *Server) renderAnswers(ctx context.Context, preamble string, files map[string][]byte, jobs []answerJob) []renderedAnswer {
	rendered := make([]renderedAnswer, len(jobs))
	sources := make([]string, len(jobs))
	for k, job := range jobs {
		sources[k], rendered[k].highlighted = assignmenttypst.ApplyHighlights(job.source, job.highlights)
	}

	// Usually every highlight works, and this one compile is enough.
	parts := s.typst.RenderHTMLParts(ctx, preamble, sources, files)
	for k, job := range jobs {
		ok := parts[k].Err == "" && slices.Equal(assignmenttypst.IntactHighlights(parts[k].HTML), rendered[k].highlighted)

		if ok {
			rendered[k].html = parts[k].HTML
		} else {
			html, highlighted, err := assignmenttypst.RenderWorkingHighlights(ctx, s.typst, preamble, job.source, job.highlights, files)
			rendered[k] = renderedAnswer{html, highlighted, err}
		}
	}
	return rendered
}

// renderFeedback renders the summary and comments on a graded answer, in which
// the highlights numbered in highlighted are visible. Text that doesn't
// compile is shown plain.
func (s *Server) renderFeedback(ctx context.Context, job answerJob, highlighted []int) *feedbackView {
	texts := []string{job.result.FeedbackSummary}
	for _, c := range job.result.FeedbackComments {
		texts = append(texts, c.Comment)
	}
	html := make([]template.HTML, len(texts))
	for i, part := range assignmenttypst.RenderSnippets(ctx, s.typst, texts, nil) {
		html[i] = template.HTML(part.HTML)
		if part.Err != "" {
			html[i] = template.HTML("<p>" + template.HTMLEscapeString(texts[i]) + "</p>")
		}
	}

	summary, commentHTML := html[0], html[1:]
	var comments []commentView
	for i, c := range job.result.FeedbackComments {
		view := commentView{HTML: commentHTML[i], Serious: c.Serious}
		if c.Deduction > 0 {
			view.Ded = formatPoints(c.Deduction)
		}
		if n := job.highlightNumbers[i]; slices.Contains(highlighted, n) {
			view.N = n
		}
		comments = append(comments, view)
	}
	// Anchored comments in highlight order, then unanchored ones.
	sort.SliceStable(comments, func(i, j int) bool {
		ci, cj := comments[i], comments[j]
		if (ci.N == 0) != (cj.N == 0) {
			return ci.N != 0
		}
		return ci.N < cj.N
	})
	return &feedbackView{Summary: summary, Comments: comments}
}
