// Package graderbench grades past homework answers with an LLM, to compare the
// effect of different models and prompts.
package graderbench

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/BurntSushi/toml"

	"github.com/jo3-l/lonemark/internal/assignmenttypst"
	"github.com/jo3-l/lonemark/internal/config"
	"github.com/jo3-l/lonemark/internal/db"
	"github.com/jo3-l/lonemark/internal/llmgrader"
)

// Model is an LLM model configuration.
type Model struct {
	Name   string              `toml:"-"` // the file name, without .toml
	Grader config.GraderConfig `toml:"grader"`
	Prices USDPerMillionTokens `toml:"usd_per_million_tokens"`
}

// USDPerMillionTokens has the prices of a model's tokens. Use costUSD to apply them.
//
// TODO: use a decimal type instead of float64 for prices and costs in this package.
type USDPerMillionTokens struct {
	Input      float64 `toml:"input"`
	CacheWrite float64 `toml:"cache_write"`
	CacheRead  float64 `toml:"cache_read"`
	Output     float64 `toml:"output"`
}

func (p USDPerMillionTokens) costUSD(u llmgrader.Usage) float64 {
	return (float64(u.InputTokens)*p.Input + float64(u.CacheWriteTokens)*p.CacheWrite +
		float64(u.CacheReadTokens)*p.CacheRead + float64(u.OutputTokens)*p.Output) / 1e6
}

// LoadModel reads a model file.
func LoadModel(path string) (*Model, error) {
	m := &Model{Name: strings.TrimSuffix(filepath.Base(path), ".toml")}
	if err := decodeTOML(path, m); err != nil {
		return nil, err
	}
	switch {
	case m.Grader.MaxTokensPerCall < 1:
		return nil, fmt.Errorf("%s: [grader] max_tokens_per_call must be at least 1", path)
	case strings.TrimSpace(m.Grader.DefaultPrompt) == "":
		return nil, fmt.Errorf("%s: [grader] default_prompt is missing", path)
	}
	return m, nil
}

// Problem is an answered problem of a past assignment.
type Problem struct {
	Label      string // "pmath348-a8 3(b)"
	problem    db.Problem
	answer     string
	accept     *MarkRange // nil if the file doesn't say
	assignment *pastAssignment
}

// MarkRange specifies the marks that are reasonable for an answer, inclusive.
type MarkRange struct {
	Min float64 `json:"min"`
	Max float64 `json:"max"`
}

type pastAssignment struct {
	*db.Assignment
	submissionSource string
}

// ID is the problem's ID in its assignment, e.g. "3(b)".
func (p *Problem) ID() string { return p.problem.ID }

func (p *Problem) gradingRequest(prompt string) llmgrader.Request {
	return llmgrader.NewGradingRequest(prompt, p.assignment.Assignment, p.problem, p.assignment.submissionSource, p.answer)
}

// LoadCorpus reads every assignment in dir.
func LoadCorpus(dir string) ([]*Problem, error) {
	paths, err := filepath.Glob(filepath.Join(dir, "*.toml"))
	if err != nil {
		return nil, err
	}
	var all []*Problem
	for _, path := range paths {
		problems, err := LoadAssignment(path)
		if err != nil {
			return nil, err
		}
		all = append(all, problems...)
	}
	return all, nil
}

// LoadAssignment reads the assignment file at path, and the submission next to it,
// which has the same name but ends in .typ. It leaves out unanswered problems, as
// lonemark gives them 0 without asking the LLM.
func LoadAssignment(path string) ([]*Problem, error) {
	file, err := readAssignmentFile(path)
	if err != nil {
		return nil, err
	}
	assignment := &pastAssignment{Assignment: &db.Assignment{Course: &db.Course{}, GradingNotes: file.GradingNotes}}
	for _, e := range file.Problems {
		assignment.Problems = append(assignment.Problems, db.Problem{ID: e.ID, Points: e.Points, Statement: e.Statement})
	}

	basePath := strings.TrimSuffix(path, ".toml")
	source, err := os.ReadFile(basePath + ".typ")
	if err != nil {
		return nil, err
	}
	assignment.submissionSource = strings.ReplaceAll(string(source), "\r\n", "\n")
	answers, err := assignmenttypst.CutAnswers(assignment.Assignment, assignment.submissionSource)
	if err != nil {
		return nil, fmt.Errorf("%s.typ: %w", basePath, err)
	}

	var answered []*Problem
	for i, p := range assignment.Problems {
		answer := answers.ByProblem[p.ID]
		if answer == "" {
			continue
		}
		answered = append(answered, &Problem{
			Label:   filepath.Base(basePath) + " " + p.ID,
			problem: p, answer: answer, accept: file.Problems[i].markRange(), assignment: assignment,
		})
	}
	return answered, nil
}

type assignmentFile struct {
	GradingNotes string         `toml:"grading_notes"` // for the LLM, on every problem
	Problems     []problemEntry `toml:"problem"`
}

// problemEntry is one of the problems in an assignment file.
type problemEntry struct {
	ID        string    `toml:"id"`
	Points    float64   `toml:"points"`
	Accept    []float64 `toml:"accept"` // [min, max], or nil
	Statement string    `toml:"statement"`
}

// readAssignmentFile reads and validates an assignment file.
func readAssignmentFile(path string) (*assignmentFile, error) {
	file := &assignmentFile{}
	if err := decodeTOML(path, file); err != nil {
		return nil, err
	}
	if len(file.Problems) == 0 {
		return nil, fmt.Errorf("%s: no problems", path)
	}
	var errs []error
	for _, e := range file.Problems {
		if err := e.validate(); err != nil {
			errs = append(errs, fmt.Errorf("%s: problem %q: %w", path, e.ID, err))
		}
	}
	return file, errors.Join(errs...)
}

func (e problemEntry) validate() error {
	if e.ID == "" || e.Statement == "" || e.Points <= 0 {
		return errors.New("needs an id, a statement and points")
	}
	a := e.Accept
	if a != nil && (len(a) != 2 || a[0] < 0 || a[0] > a[1] || a[1] > e.Points) {
		return fmt.Errorf("accept must be [min, max], between 0 and %g", e.Points)
	}
	return nil
}

// markRange returns the accepted marks of a valid entry, or nil if it has none.
func (e problemEntry) markRange() *MarkRange {
	if e.Accept == nil {
		return nil
	}
	return &MarkRange{Min: e.Accept[0], Max: e.Accept[1]}
}

// decodeTOML reads the file at path into v. Unknown keys are errors.
//
// TODO: package config has a similar function. Maybe bring back internal/tomlx, with
// a DecodeFileStrict that both can use.
func decodeTOML(path string, v any) error {
	meta, err := toml.DecodeFile(path, v)
	if err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	if unknown := meta.Undecoded(); len(unknown) > 0 {
		return fmt.Errorf("%s: unknown keys: %v", path, unknown)
	}
	return nil
}
