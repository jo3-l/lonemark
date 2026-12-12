package web

import (
	"context"
	"fmt"
	"html/template"
	"slices"
	"sort"
	"sync"

	"github.com/jo3-l/lonemark/internal/db"
)

// renderProblems renders every problem card: statement (or its short version), the
// submitted answer if there is one, and once returned, highlights and feedback.
func (s *Server) renderProblems(ctx context.Context, p progress) []problemView {
	a := p.Assignment
	pvs := make([]problemView, len(a.Problems))
	for i, pr := range a.Problems {
		pvs[i] = problemView{ID: pr.ID, Anchor: anchorID(pr.ID), Points: formatPoints(pr.Points), Bonus: pr.Bonus}
		if p.Missed {
			pvs[i].Earned, pvs[i].Lost = "0", true
		}
	}
	var wg sync.WaitGroup
	wg.Go(func() { s.renderStatements(ctx, a, pvs) })
	if p.Submission != nil {
		wg.Go(func() { s.renderSubmission(ctx, p, pvs) })
	}
	wg.Wait()
	return pvs
}

func (s *Server) renderStatements(ctx context.Context, a *db.Assignment, pvs []problemView) {
	var parts []string
	for _, p := range a.Problems {
		parts = append(parts, p.SiteStatement())
	}
	for i, out := range s.typst.RenderHTMLParts(ctx, htmlHeader, parts, a.Files) {
		pvs[i].Statement, pvs[i].StatementErr = template.HTML(out.HTML), out.Err
	}
}

// answerJob is one non-empty answer to render.
type answerJob struct {
	problem      int // index into the assignment's problems
	answer       string
	result       *db.ProblemResult // nil until returned
	annotations  []annotation      // comments that can be anchored, numbered 1..k in order
	annotationOf map[int]int       // comment index -> annotation number
	anchored     []int             // annotation numbers that made it into the rendered answer
}

// newAnswerJob numbers the comments whose quotes can be highlighted.
func newAnswerJob(problem int, answer string, result *db.ProblemResult) *answerJob {
	job := &answerJob{problem: problem, answer: answer, result: result, annotationOf: map[int]int{}}
	if result == nil {
		return job
	}
	var candidates []annotation
	for i, c := range result.FeedbackComments {
		candidates = append(candidates, annotation{N: i, Quote: c.Quote})
	}
	_, anchorable := applyAnnotations(answer, candidates)
	for k, i := range anchorable {
		job.annotationOf[i] = k + 1
		job.annotations = append(job.annotations, annotation{N: k + 1, Quote: result.FeedbackComments[i].Quote})
	}
	return job
}

// renderSubmission fills in the answers, highlights and feedback.
func (s *Server) renderSubmission(ctx context.Context, p progress, pvs []problemView) {
	a := p.Assignment
	up, err := s.db.SubmissionContent(p.Submission.ID)
	if err != nil {
		for i := range pvs {
			pvs[i].Answered, pvs[i].AnswerErr = true, "Could not read the submission: "+err.Error()
		}
		return
	}

	var jobs []*answerJob
	for i, prob := range a.Problems {
		ans := up.Answers.ByProblem[prob.ID]
		pvs[i].Answered, pvs[i].AnswerSrc = ans != "", ans
		var result *db.ProblemResult
		if p.Grading != nil {
			if ps := p.Grading.Problem(prob.ID); ps != nil && ps.Result != nil {
				result = ps.Result
				pvs[i].Earned, pvs[i].Lost = formatPoints(result.EarnedPoints), result.EarnedPoints < prob.Points
			}
		}
		if ans != "" {
			jobs = append(jobs, newAnswerJob(i, ans, result))
		}
	}
	s.renderAnswers(ctx, useHTMLHeader(up.Answers.Preamble), mergeFiles(a.Files, up.Files), jobs, pvs)
	if p.Grading != nil {
		s.renderFeedback(ctx, jobs, pvs)
	}
}

// renderAnswers renders the answers (with highlights) together; an answer
// that fails is rendered alone, dropping highlights until it compiles.
func (s *Server) renderAnswers(ctx context.Context, preamble string, files map[string][]byte, jobs []*answerJob, pvs []problemView) {
	sources := make([]string, len(jobs))
	for k, job := range jobs {
		sources[k], job.anchored = applyAnnotations(job.answer, job.annotations)
	}
	outs := s.typst.RenderHTMLParts(ctx, preamble, sources, files)
	var wg sync.WaitGroup
	for k, job := range jobs {
		pv := &pvs[job.problem]
		if outs[k].Err == "" {
			pv.Answer = template.HTML(outs[k].HTML)
			continue
		}
		wg.Go(func() {
			html, anchored, err := renderAnnotated(ctx, s.typst, preamble, job.answer, job.annotations, files)
			if err != nil {
				pv.AnswerErr = err.Error()
			}
			pv.Answer, job.anchored = template.HTML(html), anchored
		})
	}
	wg.Wait()
}

// renderFeedback renders the summaries and comments (Typst markup) and
// fills in the feedback panels. Text that doesn't compile is shown plain.
func (s *Server) renderFeedback(ctx context.Context, jobs []*answerJob, pvs []problemView) {
	var texts []string
	for _, job := range jobs {
		if job.result == nil {
			continue
		}
		texts = append(texts, job.result.FeedbackSummary)
		for _, c := range job.result.FeedbackComments {
			texts = append(texts, c.Comment)
		}
	}
	outs := s.typst.RenderHTMLParts(ctx, htmlHeader, texts, nil)
	next := 0
	html := func() template.HTML {
		out, text := outs[next], texts[next]
		next++
		if out.Err != "" {
			return template.HTML("<p>" + template.HTMLEscapeString(text) + "</p>")
		}
		return template.HTML(out.HTML)
	}

	for _, job := range jobs {
		if job.result == nil {
			continue
		}
		pv := &pvs[job.problem]
		pv.Feedback, pv.Summary = true, html()
		for i, c := range job.result.FeedbackComments {
			cv := commentView{HTML: html(), Serious: c.Serious, Num: "·"}
			if c.Deduction > 0 {
				cv.Ded = formatPoints(c.Deduction)
			}
			if n := job.annotationOf[i]; n > 0 && slices.Contains(job.anchored, n) {
				cv.N, cv.Num = n, fmt.Sprint(n)
			}
			pv.Comments = append(pv.Comments, cv)
		}
		// Anchored comments in annotation order, then unanchored ones.
		sort.SliceStable(pv.Comments, func(i, j int) bool {
			ci, cj := pv.Comments[i], pv.Comments[j]
			if (ci.N == 0) != (cj.N == 0) {
				return ci.N != 0
			}
			return ci.N < cj.N
		})
	}
}
