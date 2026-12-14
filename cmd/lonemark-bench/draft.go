package main

import (
	"encoding/json/v2"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/jo3-l/lonemark/internal/assignmenttypst"
	"github.com/jo3-l/lonemark/internal/db"
)

// draftAssignment tries to extract the problems from the past submission at typPath, and
// writes them to a TOML assignment file beside it. The points are left for the user to
// fill in.
func draftAssignment(typPath string) error {
	basePath, isTypst := strings.CutSuffix(typPath, ".typ")
	if !isTypst {
		return fmt.Errorf("%s isn't a .typ file", typPath)
	}
	b, err := os.ReadFile(typPath)
	if err != nil {
		return err
	}
	problems, err := draftProblems(strings.ReplaceAll(string(b), "\r\n", "\n"))
	if err != nil {
		return fmt.Errorf("%s: %w", typPath, err)
	}
	draft, err := formatDraft(filepath.Base(typPath), problems)
	if err != nil {
		return err
	}

	tomlPath := basePath + ".toml"
	f, err := os.OpenFile(tomlPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	_, err = f.WriteString(draft)
	if err := errors.Join(err, f.Close()); err != nil {
		return err
	}

	fmt.Printf("Wrote %s with %d problems. Check the statements and fill in the points.\n", tomlPath, len(problems))
	var withSetup []string
	for _, p := range problems {
		if p.setup != "" {
			withSetup = append(withSetup, p.id)
		}
	}
	if len(withSetup) > 0 {
		fmt.Println("These statements start with text from before the problem, which may not belong there:", strings.Join(withSetup, ", "))
	}
	return nil
}

// draftedProblem is a problem found in a submission.
type draftedProblem struct {
	id        string
	setup     string // text before the problem that seems to introduce it, or ""
	statement string
}

var problemRegexp = regexp.MustCompile(`#problem\[([^\]]+)\]`)

// draftProblems finds the problems in a submission. Past submissions don't all follow
// lonemark's template, so it guesses that text between problems introduces the next one.
func draftProblems(source string) ([]draftedProblem, error) {
	markers := problemRegexp.FindAllStringSubmatchIndex(source, -1)
	if len(markers) == 0 {
		return nil, errors.New("no #problem[...]")
	}

	var problems []draftedProblem
	assignment := &db.Assignment{}
	setup := setupIn(source[:markers[0][0]])
	for i, marker := range markers {
		id := source[marker[2]:marker[3]]
		end := len(source)
		if i+1 < len(markers) {
			end = markers[i+1][0]
		}
		beforeSolution, solution, found := strings.Cut(source[marker[1]:end], "#solution[")
		if !found {
			return nil, fmt.Errorf("problem %s has no #solution[...]", id)
		}
		statement, err := statementIn(beforeSolution)
		if err != nil {
			return nil, fmt.Errorf("problem %s: %w", id, err)
		}
		problems = append(problems, draftedProblem{id, setup, statement})
		assignment.Problems = append(assignment.Problems, db.Problem{ID: id})
		setup = setupIn(textAfterSolution(solution))
	}

	// Check that the answers can be found when the assignment is graded.
	_, err := assignmenttypst.CutAnswers(assignment, source)
	return problems, err
}

// statementIn returns the problem's statement from "[statement]", without its
// indentation.
func statementIn(text string) (string, error) {
	text = strings.TrimSpace(text)
	if len(text) < 2 || text[0] != '[' || text[len(text)-1] != ']' {
		return "", fmt.Errorf("expected only a [statement] before its #solution, but found:\n%s", text)
	}
	lines := strings.Split(strings.Trim(text[1:len(text)-1], "\n"), "\n")
	for i, line := range lines {
		lines[i] = strings.TrimPrefix(line, "  ")
	}
	return strings.TrimSpace(strings.Join(lines, "\n")), nil
}

// textAfterSolution returns what follows the last line that is just "]", which is
// assumed to end the solution. It returns "" if there is no such line.
func textAfterSolution(text string) string {
	const closingLine = "\n]\n"
	i := strings.LastIndex(text, closingLine)
	if i < 0 {
		return ""
	}
	return text[i+len(closingLine):]
}

var (
	pagebreakOrCommentRegexp = regexp.MustCompile(`(?m)^(#pagebreak\(.*\)|//.*)$`)
	blankLinesRegexp         = regexp.MustCompile(`\n\s*\n`)
	codeParagraphRegexp      = regexp.MustCompile(`^#(import|set|show|let)\b`)
)

// setupIn returns text without page breaks, comments, and paragraphs that start with
// an import or a setting.
func setupIn(text string) string {
	text = strings.TrimSpace(pagebreakOrCommentRegexp.ReplaceAllString(text, ""))
	var kept []string
	for _, paragraph := range blankLinesRegexp.Split(text, -1) {
		if !codeParagraphRegexp.MatchString(paragraph) {
			kept = append(kept, paragraph)
		}
	}
	return strings.TrimSpace(strings.Join(kept, "\n\n"))
}

// formatDraft returns the assignment file for problems from the submission typName.
func formatDraft(typName string, problems []draftedProblem) (string, error) {
	var b strings.Builder
	fmt.Fprintf(&b, `# The problems of %s. "points" is what each was out of. "accept = [min, max]" is
# the marks that are reasonable for the answer; the LLM doesn't see it.
`, typName)
	for _, p := range problems {
		id, err := json.Marshal(p.id) // JSON strings are also valid in TOML.
		if err != nil {
			return "", err
		}
		statement := p.statement
		if p.setup != "" {
			statement = p.setup + "\n\n" + statement
		}
		quoted := "'''\n" + statement + "\n'''"
		if strings.Contains(statement, "'''") { // e.g. a third derivative
			jsonStatement, err := json.Marshal(statement)
			if err != nil {
				return "", err
			}
			quoted = string(jsonStatement)
		}
		fmt.Fprintf(&b, "\n[[problem]]\nid = %s\npoints = 0\nstatement = %s\n", id, quoted)
	}
	return b.String(), nil
}
