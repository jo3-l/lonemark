package main

import (
	"io"
	"log"
	"net"
	"net/http"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/jo3-l/lonemark/internal/config"
	"github.com/jo3-l/lonemark/internal/db"
	"github.com/jo3-l/lonemark/internal/llmgrader"
	"github.com/jo3-l/lonemark/internal/notify"
)

func TestStoppingWaitsForRequests(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	started, finish := make(chan struct{}), make(chan struct{})
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(started)
		<-finish
		io.WriteString(w, "saved")
	})
	dbPath := filepath.Join(t.TempDir(), "lonemark.db") // nothing to grade
	if _, err := db.CreateSQLiteDB(dbPath); err != nil {
		t.Fatal(err)
	}
	d, err := db.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	logger := log.New(io.Discard, "", 0)
	grader := llmgrader.NewWorker(d, &config.Config{}, logger, io.Discard)
	notifier := notify.NewResultsNotifier(d, config.NotifyConfig{}, logger)

	stopped := make(chan error, 1)
	go func() { stopped <- runUntilSignal(ln, handler, grader, notifier) }()
	body := make(chan string, 1)
	go func() {
		resp, err := http.Get("http://" + ln.Addr().String())
		if err != nil {
			body <- err.Error()
			return
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		body <- string(b)
	}()

	<-started
	if err := syscall.Kill(syscall.Getpid(), syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-stopped:
		t.Errorf("stopped during a request: %v", err)
		close(finish)
		return
	case <-time.After(200 * time.Millisecond):
	}
	close(finish)
	if got := <-body; got != "saved" {
		t.Errorf("response = %q", got)
	}
	if err := <-stopped; err != nil {
		t.Errorf("runUntilSignal = %v", err)
	}
}
