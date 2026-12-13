package mcpserver

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jo3-l/lonemark/internal/db"
	"github.com/jo3-l/lonemark/internal/typsthtml"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type getAssignmentArgs struct {
	Assignment string `json:"assignment" jsonschema:"e.g. cs341/a3"`
}

type assignmentDetails struct {
	assignmentInfo
	ShortTitle   string           `json:"short_title,omitempty"`
	Number       string           `json:"number,omitempty"`
	Code         string           `json:"code,omitempty"`
	GradingNotes string           `json:"grading_notes,omitempty"`
	Problems     []problemDetails `json:"problems"`
	Figures      []string         `json:"figures" jsonschema:"the names that statements refer to the figures by"`
}

// problemDetails is a whole problem, as create_assignment takes it and
// get_assignment returns it.
type problemDetails struct {
	ID             string  `json:"id" jsonschema:"e.g. 1, or 2(a) for a part; letters, digits and . - ( ) only"`
	Points         float64 `json:"points" jsonschema:"whole or half points; by default 10 for a problem without parts and 5 for each part"`
	Bonus          bool    `json:"bonus,omitempty" jsonschema:"whether the points are extra, outside the assignment's total"`
	Statement      string  `json:"statement" jsonschema:"Typst markup"`
	ShortStatement string  `json:"short_statement,omitempty" jsonschema:"Typst markup that the site shows instead of the statement, e.g. its title"`
	GradingNotes   string  `json:"grading_notes,omitempty" jsonschema:"for the grader only"`
}

func (t *tools) getAssignment(_ context.Context, _ *mcp.CallToolRequest, args getAssignmentArgs) (*mcp.CallToolResult, *assignmentDetails, error) {
	d, err := db.Open(t.dbPath)
	if err != nil {
		return nil, nil, err
	}
	defer d.Close()
	a, err := lookupAssignment(d, args.Assignment)
	if err != nil {
		return nil, nil, err
	}
	figures, err := d.AssignmentFiles(a.Key())
	if err != nil {
		return nil, nil, err
	}
	info, err := t.assignmentInfo(d, a)
	if err != nil {
		return nil, nil, err
	}
	details := &assignmentDetails{assignmentInfo: info, ShortTitle: a.ShortTitle, Code: a.Code, GradingNotes: a.GradingNotes,
		Figures: slices.AppendSeq([]string{}, maps.Keys(figures))}
	slices.Sort(details.Figures)
	if a.Num != nil {
		details.Number = fmt.Sprint(a.Num)
	}
	for _, p := range a.Problems {
		details.Problems = append(details.Problems, problemDetails(p))
	}
	return nil, details, nil
}

type createAssignmentArgs struct {
	Course       string           `json:"course" jsonschema:"the id of an existing course, or adhoc for an assignment that isn't in a course"`
	ID           string           `json:"id" jsonschema:"e.g. a3; lowercase letters, digits, - and _"`
	Title        string           `json:"title" jsonschema:"e.g. Assignment 3"`
	ShortTitle   string           `json:"short_title,omitempty" jsonschema:"for lists, e.g. A3"`
	Due          time.Time        `json:"due" jsonschema:"with a UTC offset, e.g. 2026-12-20T23:59:00-05:00"`
	Number       string           `json:"number,omitempty" jsonschema:"shown in the template's header, e.g. 3"`
	Code         string           `json:"code,omitempty" jsonschema:"replaces the course's code in the template's header"`
	GradingNotes string           `json:"grading_notes,omitempty" jsonschema:"for the grader only, about every problem"`
	Problems     []problemDetails `json:"problems"`
	Figures      []figure         `json:"figures,omitempty"`
}

func (t *tools) createAssignment(ctx context.Context, _ *mcp.CallToolRequest, args createAssignmentArgs) (*mcp.CallToolResult, any, error) {
	figures, err := readFigures(args.Figures)
	if err != nil {
		return nil, nil, err
	}
	d, err := db.Open(t.dbPath)
	if err != nil {
		return nil, nil, err
	}
	defer d.Close()
	course, err := d.Course(args.Course)
	if err != nil {
		return nil, nil, err
	}
	if course == nil {
		return nil, nil, fmt.Errorf("there is no course %q; create it with save_course first", args.Course)
	}
	a := &db.Assignment{ID: args.ID, Course: course, Title: args.Title, ShortTitle: args.ShortTitle, Due: args.Due,
		Num: parseNumber(args.Number), Code: args.Code, GradingNotes: args.GradingNotes}
	for _, p := range args.Problems {
		a.Problems = append(a.Problems, db.Problem(p))
	}
	if err := t.checkCompiles(ctx, a, figures); err != nil {
		return nil, nil, err
	}
	if err := d.CreateAssignment(a, figures, t.now()); err != nil {
		return nil, nil, err
	}
	return textResult(fmt.Sprintf("Created %s, with %d problem(s), due %s.", a.Key(), len(a.Problems), a.Due.Local().Format(time.RFC1123))), nil, nil
}

type updateAssignmentArgs struct {
	Assignment     string          `json:"assignment" jsonschema:"e.g. cs341/a3"`
	Title          *string         `json:"title,omitempty"`
	ShortTitle     *string         `json:"short_title,omitempty"`
	Due            *time.Time      `json:"due,omitempty" jsonschema:"with a UTC offset, e.g. 2026-12-20T23:59:00-05:00; can't change once grading has started"`
	Number         *string         `json:"number,omitempty"`
	Code           *string         `json:"code,omitempty"`
	GradingNotes   *string         `json:"grading_notes,omitempty"`
	Problems       []problemUpdate `json:"problems,omitempty" jsonschema:"problems to change or add; the others stay as they are"`
	RemoveProblems []string        `json:"remove_problems,omitempty" jsonschema:"ids of problems to remove"`
	ProblemOrder   []string        `json:"problem_order,omitempty" jsonschema:"the ids of all the problems in their new order; otherwise new problems go last"`
	Figures        []figure        `json:"figures,omitempty" jsonschema:"figures to add or replace"`
	RemoveFigures  []string        `json:"remove_figures,omitempty" jsonschema:"names of figures to remove"`
}

type problemUpdate struct {
	ID             string   `json:"id" jsonschema:"the problem to change; if there is none with this id, it's added, and needs points and a statement"`
	Points         *float64 `json:"points,omitempty"`
	Bonus          *bool    `json:"bonus,omitempty"`
	Statement      *string  `json:"statement,omitempty"`
	ShortStatement *string  `json:"short_statement,omitempty"`
	GradingNotes   *string  `json:"grading_notes,omitempty"`
}

func (t *tools) updateAssignment(ctx context.Context, _ *mcp.CallToolRequest, args updateAssignmentArgs) (*mcp.CallToolResult, any, error) {
	newFigures, err := readFigures(args.Figures)
	if err != nil {
		return nil, nil, err
	}
	edit := func(a *db.Assignment, figures map[string][]byte) error { return args.apply(a, figures, newFigures) }

	d, err := db.Open(t.dbPath)
	if err != nil {
		return nil, nil, err
	}
	defer d.Close()
	// Compile an edited copy first: UpdateAssignment locks the database while it
	// applies the edit, and compiling takes a while.
	edited, err := lookupAssignment(d, args.Assignment)
	if err != nil {
		return nil, nil, err
	}
	editedFigures, err := d.AssignmentFiles(args.Assignment)
	if err != nil {
		return nil, nil, err
	}
	if err := edit(edited, editedFigures); err != nil {
		return nil, nil, err
	}
	if err := t.checkCompiles(ctx, edited, editedFigures); err != nil {
		return nil, nil, err
	}
	if err := d.UpdateAssignment(args.Assignment, edit, t.now()); err != nil {
		return nil, nil, err
	}
	return textResult("Updated " + args.Assignment + "."), nil, nil
}

// apply makes the changes to a and its figures. newFigures has the contents of
// args.Figures.
func (args *updateAssignmentArgs) apply(a *db.Assignment, figures, newFigures map[string][]byte) error {
	setIfGiven(&a.Title, args.Title)
	setIfGiven(&a.ShortTitle, args.ShortTitle)
	setIfGiven(&a.Due, args.Due)
	setIfGiven(&a.Code, args.Code)
	setIfGiven(&a.GradingNotes, args.GradingNotes)
	if args.Number != nil {
		a.Num = parseNumber(*args.Number)
	}

	for _, id := range args.RemoveProblems {
		i := problemIndex(a.Problems, id)
		if i < 0 {
			return fmt.Errorf("there is no problem %q to remove", id)
		}
		a.Problems = slices.Delete(a.Problems, i, i+1)
	}
	for _, update := range args.Problems {
		i := problemIndex(a.Problems, update.ID)
		if i < 0 {
			i = len(a.Problems)
			a.Problems = append(a.Problems, db.Problem{ID: update.ID})
		}
		p := &a.Problems[i]
		setIfGiven(&p.Points, update.Points)
		setIfGiven(&p.Bonus, update.Bonus)
		setIfGiven(&p.Statement, update.Statement)
		setIfGiven(&p.ShortStatement, update.ShortStatement)
		setIfGiven(&p.GradingNotes, update.GradingNotes)
	}
	if args.ProblemOrder != nil {
		var ordered []db.Problem
		for _, id := range args.ProblemOrder {
			if i := problemIndex(a.Problems, id); i >= 0 {
				ordered = append(ordered, a.Problems[i])
			}
		}
		if len(ordered) != len(a.Problems) || len(ordered) != len(args.ProblemOrder) {
			return errors.New("problem_order must have the id of every problem once")
		}
		a.Problems = ordered
	}

	for _, name := range args.RemoveFigures {
		if _, ok := figures[name]; !ok {
			return fmt.Errorf("there is no figure %q to remove", name)
		}
		delete(figures, name)
	}
	maps.Copy(figures, newFigures)
	return nil
}

func problemIndex(problems []db.Problem, id string) int {
	return slices.IndexFunc(problems, func(p db.Problem) bool { return p.ID == id })
}

// parseNumber returns an assignment number as it's stored: an integer if it is
// one, or nil if it's empty.
func parseNumber(s string) any {
	if s == "" {
		return nil
	}
	if n, err := strconv.ParseInt(s, 10, 64); err == nil {
		return n
	}
	return s
}

// figure is an image that statements use. Either SVG or Path is set.
type figure struct {
	Name string `json:"name" jsonschema:"what statements call it, e.g. heap.svg for #image(\"heap.svg\", alt: \"...\"); the grader only sees the alt text"`
	SVG  string `json:"svg,omitempty" jsonschema:"the SVG source; give either this or path"`
	Path string `json:"path,omitempty" jsonschema:"absolute path of an image file on the user's computer; give either this or svg"`
}

const maxFigureBytes = 10 << 20 // 10 MB

// readFigures returns the contents of figures by name.
func readFigures(figures []figure) (map[string][]byte, error) {
	contents := map[string][]byte{}
	for _, f := range figures {
		content, err := f.read()
		if err != nil {
			return nil, fmt.Errorf("figure %q: %w", f.Name, err)
		}
		contents[f.Name] = content
	}
	return contents, nil
}

func (f *figure) read() ([]byte, error) {
	if !typsthtml.IsImageName(f.Name) {
		return nil, errors.New("the name must end in an image extension, e.g. .svg or .png")
	}
	switch {
	case (f.SVG == "") == (f.Path == ""):
		return nil, errors.New("give either svg or path")
	case f.SVG != "":
		if !strings.EqualFold(filepath.Ext(f.Name), ".svg") {
			return nil, errors.New("the name of an SVG must end in .svg")
		}
		return []byte(f.SVG), nil
	case !filepath.IsAbs(f.Path):
		return nil, errors.New("the path must be absolute")
	case !typsthtml.IsImageName(f.Path):
		return nil, errors.New("the path must be of an image")
	}
	info, err := os.Stat(f.Path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > maxFigureBytes {
		return nil, fmt.Errorf("it must be a file of at most %d MB", maxFigureBytes>>20)
	}
	return os.ReadFile(f.Path)
}
