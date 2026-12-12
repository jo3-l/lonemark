package main

import (
	"context"
	"fmt"
	"path/filepath"

	"github.com/jo3-l/lonemark/internal/db"
	"github.com/jo3-l/lonemark/internal/llmgrader"
	"github.com/jo3-l/lonemark/internal/web"
)

// errorList collects the messages of errors to print.
type errorList []string

// add adds err (if it isn't nil), or each of the errors that it joins.
func (e *errorList) add(err error) {
	if joined, ok := err.(interface{ Unwrap() []error }); ok {
		for _, err := range joined.Unwrap() {
			*e = append(*e, err.Error())
		}
	} else if err != nil {
		*e = append(*e, err.Error())
	}
}

// check validates the content and compiles every statement and template,
// printing errors an author (or agent) can act on.
func check(home string) error {
	cfg, err := loadConfig(home)
	if err != nil {
		return err
	}
	c, err := db.LoadContent(filepath.Join(home, "content"))
	if c == nil {
		return err
	}
	var errs errorList
	errs.add(err)
	if _, err := llmgrader.NewClient(cfg.Grader); err != nil {
		fmt.Println("warning:", err)
	}
	renderer, err := newRenderer(cfg, filepath.Join(home, "cache"))
	if err != nil {
		errs.add(err)
	} else {
		for _, a := range c.AllAssignments() {
			errs = append(errs, web.CheckTypstCompiles(context.Background(), renderer, a)...)
		}
	}

	for _, e := range errs {
		fmt.Println("error:", e)
	}
	if len(errs) > 0 {
		fmt.Printf("%d error(s)\n", len(errs))
		return errReported
	}
	fmt.Printf("ok: %d course(s), %d assignment(s)\n", len(c.Courses), len(c.AllAssignments()))
	return nil
}
