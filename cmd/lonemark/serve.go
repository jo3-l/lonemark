package main

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/jo3-l/lonemark/internal/config"
	"github.com/jo3-l/lonemark/internal/db"
	"github.com/jo3-l/lonemark/internal/llmgrader"
	"github.com/jo3-l/lonemark/internal/web"
)

// serve sets up the home folder if needed, and runs the web server and the
// grading worker until interrupted.
func serve(home, addr string, logger *log.Logger) error {
	logger.Printf("home folder: %s", home)
	_, err := os.Stat(home)
	if errors.Is(err, fs.ErrNotExist) {
		// Private: it holds an API key and the student's work.
		err = os.MkdirAll(home, 0o700)
		if err != nil {
			return err
		}
		logCreated(logger, home)
	}

	// 1. Lock the home folder. Grading costs money, so nothing may start it
	// twice: claim the folder before touching what's in it.
	unlock, err := createLockFile(filepath.Join(home, "lock"))
	if err != nil {
		return err
	}
	defer unlock()

	// 2. Load the configuration, content and database, creating what's missing.
	err = setupHomeFolder(home, logger)
	if err != nil {
		return err
	}
	cfg, err := loadConfig(home)
	if err != nil {
		return err
	}
	d, err := db.Open(filepath.Join(home, "content"), filepath.Join(home, "lonemark.db"))
	if err != nil {
		return err
	}
	defer d.Close()
	err = checkContent(d, home, logger)
	if err != nil {
		return err
	}

	// 3. Set up the Typst renderer and the LLM grading worker.
	renderer, err := newRenderer(cfg, filepath.Join(home, "cache"))
	if err != nil {
		return err
	}
	logger.Printf("using %s", renderer.Version())
	_, err = llmgrader.NewClient(cfg.Grader)
	if err != nil {
		logger.Printf("submissions will wait ungraded: %v; fix %s and restart", err, filepath.Join(home, "lonemark.toml"))
	}
	llmCallLog, err := openLLMLog(filepath.Join(home, "logs", "llm.jsonl"))
	if err != nil {
		return err
	}
	defer llmCallLog.Close()

	grader := llmgrader.NewWorker(d, cfg, logger, llmCallLog)
	d.OnContentChange(func(err error) {
		if err != nil {
			logger.Printf("content: %v", err)
		}
		grader.Kick()
	})

	// 4. Start the web server, and the worker in the background.
	site := web.NewServer(d, renderer, logger)
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	logger.Printf("serving http://%s", ln.Addr())
	return runUntilSignal(ln, site.Handler(), grader)
}

// setupHomeFolder creates whatever is missing in the home folder: the
// settings, the content skeleton and the database.
func setupHomeFolder(home string, logger *log.Logger) error {
	configPath := filepath.Join(home, "lonemark.toml")
	ok, err := config.Create(configPath)
	if err != nil {
		return err
	}
	if ok {
		logCreated(logger, configPath)
	}

	created, err := db.CreateContentDir(filepath.Join(home, "content"), llmgrader.DefaultPrompt)
	logCreated(logger, created...)
	if err != nil {
		return err
	}

	dbPath := filepath.Join(home, "lonemark.db")
	ok, err = db.CreateSQLiteDB(dbPath)
	if err != nil {
		return err
	}
	if ok {
		logCreated(logger, dbPath)
	}
	return nil
}

// openLLMLog opens the log of LLM calls at path for appending, creating it and
// its folder if needed.
func openLLMLog(path string) (*os.File, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	return os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o600)
}

func logCreated(logger *log.Logger, paths ...string) {
	for _, path := range paths {
		logger.Printf("created %s", path)
	}
}

// checkContent loads the content and logs what's wrong with it. It returns an
// error only if there's nothing to serve.
func checkContent(d *db.DB, home string, logger *log.Logger) error {
	c, err := d.Content()
	if c == nil {
		return fmt.Errorf("could not load %s: %w", filepath.Join(home, "content"), err)
	}
	if err != nil {
		logger.Printf("content: %v", err)
	}
	return warnMissing(d, c, logger)
}

// shutdownTimeout is how long requests may take to finish once the process is
// told to stop.
const shutdownTimeout = 10 * time.Second

// runUntilSignal serves handler on ln and runs the grader, until the process
// is told to stop or the server fails. When it returns, the grader has stopped
// and requests have finished, or were cut off after shutdownTimeout.
func runUntilSignal(ln net.Listener, handler http.Handler, grader *llmgrader.Worker) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	graderDone := make(chan struct{})
	go func() {
		defer close(graderDone)
		grader.Run(ctx)
	}()

	server := &http.Server{Handler: handler}
	shutdownDone := make(chan error, 1)
	go func() {
		<-ctx.Done()
		timeout, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
		defer cancel()
		err := server.Shutdown(timeout)
		if err != nil {
			server.Close()
			err = fmt.Errorf("cut off unfinished requests: %w", err)
		}
		shutdownDone <- err
	}()

	// Serve returns as soon as shutdown starts, so wait for what's unfinished.
	err := server.Serve(ln)
	stop()
	<-graderDone
	shutdownErr := <-shutdownDone
	if errors.Is(err, http.ErrServerClosed) {
		return shutdownErr
	}
	return err
}

// warnMissing points out recorded work whose assignment isn't in the
// content, e.g. because its folder was renamed.
func warnMissing(d *db.DB, c *db.Content, logger *log.Logger) error {
	keys, err := d.RecordedAssignments()
	if err != nil {
		return err
	}
	found := map[string]bool{}
	for _, a := range c.AllAssignments() {
		found[a.Key()] = true
	}
	for _, key := range keys {
		if !found[key] {
			logger.Printf("warning: there is recorded work for %s, but no valid assignment with that name", key)
		}
	}
	return nil
}
