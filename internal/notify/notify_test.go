package notify

import (
	"context"
	"errors"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/jo3-l/lonemark/internal/db"
)

var (
	due      = time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	returnAt = due.Add(24 * time.Hour)
)

// fakeChannel records the messages it sends, or fails.
type fakeChannel struct {
	name string
	sent []string
	fail bool
}

func (c *fakeChannel) Name() string { return c.name }

func (c *fakeChannel) Send(ctx context.Context, title, message string) error {
	if c.fail {
		return errors.New("offline")
	}
	c.sent = append(c.sent, title+": "+message)
	return nil
}

// notifierTest is a notifier with fake channels "a" and "b", and a database
// with one assignment, cs341/a3.
type notifierTest struct {
	*ResultsNotifier
	t    *testing.T
	a, b *fakeChannel
	now  time.Time
}

func newNotifierTest(t *testing.T) *notifierTest {
	dbPath := filepath.Join(t.TempDir(), "lonemark.db")
	if _, err := db.CreateSQLiteDB(dbPath); err != nil {
		t.Fatal(err)
	}
	d, err := db.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	co := &db.Course{ID: "cs341", Name: "Algorithms", Code: "CS 341"}
	if err := d.SaveCourse(co); err != nil {
		t.Fatal(err)
	}
	a := &db.Assignment{ID: "a3", Course: co, Title: "Assignment 3", ShortTitle: "A3", Due: due,
		Problems: []db.Problem{{ID: "1", Points: 5, Statement: "Prove it."}}}
	if err := d.CreateAssignment(a, nil, due.Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}

	nt := &notifierTest{t: t, a: &fakeChannel{name: "a"}, b: &fakeChannel{name: "b"}, now: returnAt}
	nt.ResultsNotifier = &ResultsNotifier{db: d, log: log.New(io.Discard, "", 0),
		channels: []notifChannel{nt.a, nt.b}}
	nt.Now = func() time.Time { return nt.now }
	return nt
}

// grade grades the assignment, with its results returned at returnAt. If
// submitted, it grades a submission; otherwise there's none.
func (nt *notifierTest) grade(submitted bool) {
	nt.t.Helper()
	nt.startGrading(submitted)
	nt.finishGrading()
}

func (nt *notifierTest) startGrading(submitted bool) {
	nt.t.Helper()
	st := &db.AssignmentGradingState{GradingStartedAt: due, ScheduledReturnAt: returnAt,
		Problems: []*db.ProblemGradingState{{ProblemID: "1"}}}
	if submitted {
		sub, err := nt.db.SaveSubmission("cs341/a3", &db.SubmissionContent{}, due.Add(-time.Hour))
		if err != nil {
			nt.t.Fatal(err)
		}
		st.GradedSubmission = &sub
	}
	if err := nt.db.StartGrading("cs341/a3", st); err != nil {
		nt.t.Fatal(err)
	}
}

func (nt *notifierTest) finishGrading() {
	nt.t.Helper()
	if err := nt.db.SaveProblemResult("cs341/a3", "1", &db.ProblemResult{EarnedPoints: 4}); err != nil {
		nt.t.Fatal(err)
	}
}

func (nt *notifierTest) run() { nt.NotifyReturned(context.Background()) }

// wantSent checks how many notifications each channel has sent.
func (nt *notifierTest) wantSent(a, b int) {
	nt.t.Helper()
	if len(nt.a.sent) != a || len(nt.b.sent) != b {
		nt.t.Fatalf("sent %q and %q; want %d and %d notifications", nt.a.sent, nt.b.sent, a, b)
	}
}

// wantDone checks which channels have handled the results.
func (nt *notifierTest) wantDone(want ...string) {
	nt.t.Helper()
	got, err := nt.db.NotifiedChannels("cs341/a3")
	slices.Sort(got)
	if err != nil || !slices.Equal(got, want) {
		nt.t.Fatalf("NotifiedChannels = %v, %v; want %v", got, err, want)
	}
}

func TestNotifiesOncePerChannel(t *testing.T) {
	nt := newNotifierTest(t)
	nt.run()
	nt.grade(true)
	nt.now = returnAt.Add(-time.Minute)
	nt.run()
	nt.wantSent(0, 0)

	nt.now = returnAt
	nt.run()
	nt.wantSent(1, 1)
	if want := "lonemark: Results are back for CS 341 A3."; nt.a.sent[0] != want {
		t.Errorf("sent %q, want %q", nt.a.sent[0], want)
	}
	nt.run()
	nt.wantSent(1, 1)
	nt.wantDone("a", "b")

	// Regrading announces the new results.
	if _, err := nt.db.DeleteGradingState("cs341/a3"); err != nil {
		t.Fatal(err)
	}
	nt.grade(true)
	nt.run()
	nt.wantSent(2, 2)
}

func TestRetriesOnlyFailedChannel(t *testing.T) {
	nt := newNotifierTest(t)
	nt.grade(true)
	nt.b.fail = true
	nt.run()
	nt.wantSent(1, 0)
	nt.wantDone("a")

	nt.b.fail = false
	nt.now = nt.now.Add(time.Minute)
	nt.run()
	nt.wantSent(1, 1)
	nt.wantDone("a", "b")
}

func TestNotifiesIncompleteGradingOnceComplete(t *testing.T) {
	nt := newNotifierTest(t)
	nt.startGrading(true)
	nt.run()
	nt.wantSent(0, 0)
	nt.finishGrading()
	nt.run()
	nt.wantSent(1, 1)
}

func TestHandledWithoutSending(t *testing.T) {
	for name, setup := range map[string]func(nt *notifierTest){
		"late": func(nt *notifierTest) {
			nt.grade(true)
			nt.now = returnAt.Add(maxLateness + time.Minute)
		},
		"missed": func(nt *notifierTest) { nt.grade(false) },
	} {
		t.Run(name, func(t *testing.T) {
			nt := newNotifierTest(t)
			setup(nt)
			nt.run()
			nt.wantSent(0, 0)
			nt.wantDone("a", "b")
		})
	}
}

func TestReturnedMessage(t *testing.T) {
	for _, tc := range []struct {
		course     db.Course
		title      string
		shortTitle string
		want       string
	}{
		{db.Course{ID: "cs341", Name: "Algorithms", Code: "CS 341"}, "Assignment 3", "A3", "Results are back for CS 341 A3."},
		{db.Course{ID: "real", Name: "Real Analysis"}, "Assignment 3", "", "Results are back for Real Analysis Assignment 3."},
		{db.Course{ID: db.AdhocID, Name: "Ad hoc"}, "Measure warmup", "", "Results are back for Measure warmup."},
	} {
		a := &db.Assignment{Course: &tc.course, Title: tc.title, ShortTitle: tc.shortTitle}
		if got := returnedMessage(a); got != tc.want {
			t.Errorf("returnedMessage = %q, want %q", got, tc.want)
		}
	}
}

func TestNtfySender(t *testing.T) {
	var got *http.Request
	var body string
	status := http.StatusOK
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		got, body = r, string(b)
		w.WriteHeader(status)
	}))
	defer server.Close()

	ntfy := newNtfyChannel(server.URL+"/", "lonemark-secret")
	if err := ntfy.Send(context.Background(), "lonemark", "Results are back."); err != nil {
		t.Fatal(err)
	}
	if got.Method != http.MethodPost || got.URL.Path != "/lonemark-secret" || got.Header.Get("Title") != "lonemark" || body != "Results are back." {
		t.Errorf("sent %s %s, title %q, body %q", got.Method, got.URL.Path, got.Header.Get("Title"), body)
	}

	status = http.StatusTooManyRequests
	if err := ntfy.Send(context.Background(), "lonemark", "Results are back."); err == nil {
		t.Error("no error for a 429 response")
	}
}

func TestChannelTurnedOnLater(t *testing.T) {
	nt := newNotifierTest(t)
	nt.grade(true)
	channels := nt.channels
	nt.channels = nil
	nt.run()
	nt.wantDone()

	// Results returned within maxLateness are still announced.
	nt.channels = channels
	nt.now = returnAt.Add(time.Hour)
	nt.run()
	nt.wantSent(1, 1)
}
