package mcpserver

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/jo3-l/lonemark/internal/assignmenttypst"
	"github.com/jo3-l/lonemark/internal/db"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

var testNow = time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)

// args are the arguments of a tool call, encoded as JSON.
type args = map[string]any

// testAgent is a client connected to a server with an empty database.
type testAgent struct {
	t       *testing.T
	session *mcp.ClientSession
	db      *db.DB
}

func newTestAgent(t *testing.T) *testAgent {
	t.Helper()
	if _, err := exec.LookPath("typst"); err != nil {
		t.Skip("typst not installed")
	}
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "lonemark.db")
	if _, err := db.CreateSQLiteDB(dbPath); err != nil {
		t.Fatal(err)
	}
	d, err := db.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	renderer, err := assignmenttypst.NewRenderer("typst", filepath.Join(dir, "cache"), "")
	if err != nil {
		t.Fatal(err)
	}

	server := newServer(&tools{dbPath, renderer, func() time.Time { return testNow }})
	serverEnd, clientEnd := mcp.NewInMemoryTransports()
	if _, err := server.Connect(t.Context(), serverEnd, nil); err != nil {
		t.Fatal(err)
	}
	client := mcp.NewClient(&mcp.Implementation{Name: "test"}, nil)
	session, err := client.Connect(context.Background(), clientEnd, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { session.Close() })
	return &testAgent{t, session, d}
}

// call returns the text of a tool's result, and whether the call failed.
func (agent *testAgent) call(tool string, a args) (text string, failed bool) {
	agent.t.Helper()
	res, err := agent.session.CallTool(agent.t.Context(), &mcp.CallToolParams{Name: tool, Arguments: a})
	if err != nil {
		agent.t.Fatalf("%s: %v", tool, err)
	}
	return res.Content[0].(*mcp.TextContent).Text, res.IsError
}

func (agent *testAgent) mustCall(tool string, a args) string {
	agent.t.Helper()
	text, failed := agent.call(tool, a)
	if failed {
		agent.t.Fatalf("%s failed: %s", tool, text)
	}
	return text
}

// mustFail checks that a call fails with an error that mentions want.
func (agent *testAgent) mustFail(want, tool string, a args) {
	agent.t.Helper()
	if text, failed := agent.call(tool, a); !failed || !strings.Contains(text, want) {
		agent.t.Errorf("%s: failed = %v with %q; want an error with %q", tool, failed, text, want)
	}
}

// createTestAssignment creates the course c and its assignment a.
func (agent *testAgent) createTestAssignment() {
	agent.t.Helper()
	agent.mustCall("save_course", args{"id": "c", "name": "Course", "code": "C 1"})
	agent.mustCall("create_assignment", args{
		"course": "c", "id": "a", "title": "Homework", "due": "2026-12-20T23:59:00-05:00", "number": "3",
		"problems": []args{
			{"id": "1", "points": 10, "statement": `Draw #image("tree.svg", alt: "A tree").`},
			{"id": "2", "points": 2.5, "statement": "Show that $n\\/2 < n$.", "grading_notes": "Needs $n > 0$.", "bonus": true},
		},
		"figures": []args{{"name": "tree.svg", "svg": testSVG}},
	})
}

const testSVG = `<svg xmlns="http://www.w3.org/2000/svg" width="10" height="10"/>`

func TestCreateAndGet(t *testing.T) {
	t.Parallel()
	agent := newTestAgent(t)
	agent.createTestAssignment()

	var got assignmentDetails
	if err := json.Unmarshal([]byte(agent.mustCall("get_assignment", args{"assignment": "c/a"})), &got); err != nil {
		t.Fatal(err)
	}
	due := time.Date(2026, 12, 21, 4, 59, 0, 0, time.UTC)
	if !got.Due.Equal(due) {
		t.Errorf("due %v, want %v", got.Due, due)
	}
	got.Due = time.Time{}
	want := assignmentDetails{
		assignmentInfo: assignmentInfo{Assignment: "c/a", Title: "Homework"}, Number: "3", Figures: []string{"tree.svg"},
		Problems: []problemDetails{
			{ID: "1", Points: 10, Statement: `Draw #image("tree.svg", alt: "A tree").`},
			{ID: "2", Points: 2.5, Statement: "Show that $n\\/2 < n$.", GradingNotes: "Needs $n > 0$.", Bonus: true},
		},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("assignment = %+v\nwant %+v", got, want)
	}
	if a, err := agent.db.Assignment("c/a"); err != nil || a.Num != int64(3) {
		t.Errorf("number = %#v, %v; want the integer 3", a.Num, err)
	}

	var list courseList
	if err := json.Unmarshal([]byte(agent.mustCall("list_courses", args{})), &list); err != nil {
		t.Fatal(err)
	}
	if len(list.Courses) != 2 || list.Courses[0].Code != "C 1" || len(list.Courses[0].Assignments) != 1 || list.Courses[0].Assignments[0].Assignment != "c/a" ||
		list.Courses[1].ID != db.AdhocID {
		t.Errorf("courses = %+v", list)
	}
}

// An update changes only what it's given.
func TestUpdate(t *testing.T) {
	t.Parallel()
	agent := newTestAgent(t)
	agent.createTestAssignment()
	want, err := agent.db.Assignment("c/a")
	if err != nil {
		t.Fatal(err)
	}

	agent.mustCall("update_assignment", args{"assignment": "c/a", "due": "2026-12-25T12:00:00Z"})
	want.Due = time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	agent.expectAssignment("after moving the due date", want)

	imagePath := filepath.Join(t.TempDir(), "drawing.SVG")
	if err := os.WriteFile(imagePath, []byte(testSVG), 0o600); err != nil {
		t.Fatal(err)
	}
	agent.mustCall("update_assignment", args{
		"assignment": "c/a", "number": "",
		"problems": []args{
			{"id": "2", "bonus": false},
			{"id": "3", "points": 5, "statement": `See #image("new.svg", alt: "New").`},
		},
		"remove_problems": []string{"1"}, "problem_order": []string{"3", "2"},
		"figures": []args{{"name": "new.svg", "path": imagePath}}, "remove_figures": []string{"tree.svg"},
	})
	want.Num = nil
	second := want.Problems[1]
	second.Bonus = false
	want.Problems = []db.Problem{{ID: "3", Points: 5, Statement: `See #image("new.svg", alt: "New").`}, second}
	agent.expectAssignment("after changing the problems", want)
	files, err := agent.db.AssignmentFiles("c/a")
	if err != nil || len(files) != 1 || string(files["new.svg"]) != testSVG {
		t.Errorf("figures = %q, %v", files, err)
	}

	agent.mustCall("save_course", args{"id": "c", "grader_prompt": "Be strict."})
	course, err := agent.db.Course("c")
	if wantCourse := (&db.Course{ID: "c", Name: "Course", Code: "C 1", GraderPrompt: "Be strict."}); err != nil || !reflect.DeepEqual(course, wantCourse) {
		t.Errorf("course = %+v, %v; want %+v", course, err, wantCourse)
	}
}

func (agent *testAgent) expectAssignment(when string, want *db.Assignment) {
	agent.t.Helper()
	if got, err := agent.db.Assignment("c/a"); err != nil || !reflect.DeepEqual(got, want) {
		agent.t.Errorf("%s: assignment = %+v, %v\nwant %+v", when, got, err, want)
	}
}

// Calls that fail explain why, and save nothing.
func TestFailedCalls(t *testing.T) {
	t.Parallel()
	agent := newTestAgent(t)
	agent.createTestAssignment()
	before, err := agent.db.Assignment("c/a")
	if err != nil {
		t.Fatal(err)
	}
	textPath := filepath.Join(t.TempDir(), "secret.txt")
	if err := os.WriteFile(textPath, []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}

	update := func(change args) args {
		change["assignment"], change["title"] = "c/a", "Changed"
		return change
	}
	withFigure := func(f args) args { return update(args{"figures": []args{f}}) }
	agent.mustFail("problem 2 does not compile", "update_assignment", update(args{"problems": []args{{"id": "2", "statement": "$undefinedname$"}}}))
	agent.mustFail("problem 1 does not compile", "update_assignment", update(args{"remove_figures": []string{"tree.svg"}}))
	agent.mustFail("statement is required", "update_assignment", update(args{"problems": []args{{"id": "9", "points": 5}}}))
	agent.mustFail("every problem once", "update_assignment", update(args{"problem_order": []string{"1"}}))
	agent.mustFail("no problem \"9\"", "update_assignment", update(args{"remove_problems": []string{"9"}}))
	agent.mustFail("in the past", "update_assignment", update(args{"due": "2020-01-01T00:00:00Z"}))
	agent.mustFail("must be relative", "update_assignment", withFigure(args{"name": "../x.svg", "svg": testSVG}))
	agent.mustFail("must be of an image", "update_assignment", withFigure(args{"name": "x.png", "path": textPath}))
	agent.mustFail("must be absolute", "update_assignment", withFigure(args{"name": "x.png", "path": "x.png"}))
	agent.mustFail("either svg or path", "update_assignment", withFigure(args{"name": "x.svg"}))
	agent.expectAssignment("after failed updates", before)

	agent.mustFail("no assignment", "get_assignment", args{"assignment": "c/none"})
	agent.mustFail("no course", "create_assignment", args{"course": "none", "id": "a", "title": "A", "due": "2026-12-20T00:00:00Z",
		"problems": []args{{"id": "1", "points": 1, "statement": "Prove it."}}})
	agent.mustFail("name is required", "save_course", args{"id": "new"})
}

func TestInstructionsFitCodex(t *testing.T) {
	if len(instructions) > 512 {
		t.Errorf("the instructions have %d characters; Codex keeps 512", len(instructions))
	}
}
