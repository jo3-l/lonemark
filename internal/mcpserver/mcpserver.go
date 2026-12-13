// Package mcpserver lets AI agents manage courses and assignments, with tools
// served over the Model Context Protocol.
package mcpserver

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jo3-l/lonemark/internal/db"
	"github.com/jo3-l/lonemark/internal/typsthtml"
	"github.com/jo3-l/lonemark/internal/web"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

//go:embed authoring-guide.md
var authoringGuide string

// instructions are shown to the agent when it connects. Codex only keeps the
// first 512 characters.
const instructions = `lonemark is a local site for self-assigned, proof-based homework. Use these tools to manage its courses and assignments. Call get_authoring_guide before writing or editing problems. The user is usually also the student: don't reveal grading notes, hints or solutions unless asked.`

// tools holds what the tools need. Each call opens the database itself, so that
// a long-running agent notices when the database has been migrated.
type tools struct {
	dbPath string
	typst  *typsthtml.Renderer
	now    func() time.Time
}

// New returns a server whose tools change the database at dbPath. It may be used
// while the site is running.
func New(dbPath string, typst *typsthtml.Renderer) *mcp.Server {
	return newServer(&tools{dbPath, typst, time.Now})
}

func newServer(t *tools) *mcp.Server {
	server := mcp.NewServer(&mcp.Implementation{Name: "lonemark", Version: "1"}, &mcp.ServerOptions{Instructions: instructions})
	isFalse := false
	readOnly := &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &isFalse}
	additive := &mcp.ToolAnnotations{DestructiveHint: &isFalse, OpenWorldHint: &isFalse}
	overwrites := &mcp.ToolAnnotations{OpenWorldHint: &isFalse}

	mcp.AddTool(server, &mcp.Tool{Name: "get_authoring_guide", Annotations: readOnly,
		Description: "Get the rules for writing assignments: Typst markup, figures, points, and converting a PDF. Read it before writing or editing problems."},
		t.getAuthoringGuide)
	mcp.AddTool(server, &mcp.Tool{Name: "list_courses", Annotations: readOnly,
		Description: "List the courses and their assignments."},
		t.listCourses)
	mcp.AddTool(server, &mcp.Tool{Name: "get_assignment", Annotations: readOnly,
		Description: "Get an assignment with all its problems. Grading notes may give away solutions, so don't repeat them to the user unless asked."},
		t.getAssignment)
	mcp.AddTool(server, &mcp.Tool{Name: "save_course", Annotations: overwrites,
		Description: "Create a course, or change the one with this id. Fields left out stay as they are."},
		t.saveCourse)
	mcp.AddTool(server, &mcp.Tool{Name: "create_assignment", Annotations: additive,
		Description: "Create an assignment. Nothing is saved if any of its Typst doesn't compile."},
		t.createAssignment)
	mcp.AddTool(server, &mcp.Tool{Name: "update_assignment", Annotations: overwrites,
		Description: "Change parts of an assignment. Whatever is left out stays as it is, so send only what changes. Nothing is saved if any of its Typst doesn't compile."},
		t.updateAssignment)
	return server
}

type noArgs struct{}

func (t *tools) getAuthoringGuide(context.Context, *mcp.CallToolRequest, noArgs) (*mcp.CallToolResult, any, error) {
	return textResult(authoringGuide), nil, nil
}

type courseList struct {
	Courses []courseInfo `json:"courses"`
}

type courseInfo struct {
	ID           string           `json:"id"`
	Name         string           `json:"name"`
	Code         string           `json:"code,omitempty"`
	GraderPrompt string           `json:"grader_prompt,omitempty" jsonschema:"left out if the course uses the default prompt"`
	Assignments  []assignmentInfo `json:"assignments"`
}

type assignmentInfo struct {
	Assignment string    `json:"assignment" jsonschema:"what other tools call the assignment, e.g. cs341/a3"`
	Title      string    `json:"title"`
	Due        time.Time `json:"due"`
	Closed     bool      `json:"closed" jsonschema:"whether the due date has passed"`
	Submitted  bool      `json:"submitted" jsonschema:"whether the student has submitted anything"`
}

func (t *tools) listCourses(context.Context, *mcp.CallToolRequest, noArgs) (*mcp.CallToolResult, courseList, error) {
	d, err := db.Open(t.dbPath)
	if err != nil {
		return nil, courseList{}, err
	}
	defer d.Close()
	courses, err := d.Courses()
	if err != nil {
		return nil, courseList{}, err
	}
	list := courseList{Courses: []courseInfo{}}
	for _, co := range courses {
		course := courseInfo{ID: co.ID, Name: co.Name, Code: co.Code, GraderPrompt: co.GraderPrompt, Assignments: []assignmentInfo{}}
		assignments, err := d.Assignments(co.ID)
		if err != nil {
			return nil, courseList{}, err
		}
		for _, a := range assignments {
			info, err := t.assignmentInfo(d, a)
			if err != nil {
				return nil, courseList{}, err
			}
			course.Assignments = append(course.Assignments, info)
		}
		list.Courses = append(list.Courses, course)
	}
	return nil, list, nil
}

func (t *tools) assignmentInfo(d *db.DB, a *db.Assignment) (assignmentInfo, error) {
	latest, err := d.LatestSubmission(a.Key())
	if err != nil {
		return assignmentInfo{}, err
	}
	return assignmentInfo{Assignment: a.Key(), Title: a.Title, Due: a.Due.Local(),
		Closed: !t.now().Before(a.Due), Submitted: latest != nil}, nil
}

type saveCourseArgs struct {
	ID           string  `json:"id" jsonschema:"e.g. cs341; lowercase letters, digits, - and _"`
	Name         *string `json:"name,omitempty" jsonschema:"required for a new course, e.g. CS 341: Algorithms"`
	Code         *string `json:"code,omitempty" jsonschema:"short code shown on the site and in templates, e.g. CS 341"`
	GraderPrompt *string `json:"grader_prompt,omitempty" jsonschema:"replaces the default prompt of the LLM that grades this course; empty to use the default"`
}

func (t *tools) saveCourse(_ context.Context, _ *mcp.CallToolRequest, args saveCourseArgs) (*mcp.CallToolResult, any, error) {
	d, err := db.Open(t.dbPath)
	if err != nil {
		return nil, nil, err
	}
	defer d.Close()
	course, err := d.Course(args.ID)
	if err != nil {
		return nil, nil, err
	}
	outcome := "Changed"
	if course == nil {
		outcome = "Created"
		course = &db.Course{ID: args.ID}
	}
	setIfGiven(&course.Name, args.Name)
	setIfGiven(&course.Code, args.Code)
	setIfGiven(&course.GraderPrompt, args.GraderPrompt)
	if err := d.SaveCourse(course); err != nil {
		return nil, nil, err
	}
	return textResult(outcome + " the course " + course.ID + "."), nil, nil
}

// checkCompiles returns an error if any of an assignment's Typst doesn't compile.
func (t *tools) checkCompiles(ctx context.Context, a *db.Assignment, figures map[string][]byte) error {
	if errs := web.CheckTypstCompiles(ctx, t.typst, a, figures); len(errs) > 0 {
		return errors.New("nothing was saved:\n" + strings.Join(errs, "\n"))
	}
	return nil
}

func lookupAssignment(d *db.DB, assignmentKey string) (*db.Assignment, error) {
	a, err := d.Assignment(assignmentKey)
	if err == nil && a == nil {
		err = fmt.Errorf("there is no assignment %q; list_courses lists them", assignmentKey)
	}
	return a, err
}

func setIfGiven[T any](field *T, value *T) {
	if value != nil {
		*field = *value
	}
}

func textResult(text string) *mcp.CallToolResult {
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: text}}}
}
