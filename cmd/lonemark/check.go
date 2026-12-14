package main

import (
	"context"
	"fmt"
	"path/filepath"

	"github.com/jo3-l/lonemark/internal/assignmenttypst"
	"github.com/jo3-l/lonemark/internal/db"
	"github.com/jo3-l/lonemark/internal/llmgrader"
)

// check compiles every statement and template in the database, printing errors
// an author (or agent) can act on.
func check(home string) error {
	cfg, err := loadConfig(home)
	if err != nil {
		return err
	}
	if _, err := llmgrader.NewClient(cfg.Grader); err != nil {
		fmt.Println("warning:", err)
	}
	d, err := db.Open(filepath.Join(home, "lonemark.db"))
	if err != nil {
		return err
	}
	defer d.Close()
	courses, err := d.Courses(db.IncludeAdhocIfNonempty)
	if err != nil {
		return err
	}
	assignments, err := d.AllAssignments()
	if err != nil {
		return err
	}
	renderer, err := assignmenttypst.NewRenderer(cfg.Typst, filepath.Join(home, "cache"), cfg.TypstCommon)
	if err != nil {
		return err
	}

	var errs []string
	for _, a := range assignments {
		figures, err := d.AssignmentFiles(a.Key())
		if err != nil {
			return err
		}
		errs = append(errs, assignmenttypst.CheckCompiles(context.Background(), renderer, a, figures)...)
	}
	for _, e := range errs {
		fmt.Println("error:", e)
	}
	if len(errs) > 0 {
		fmt.Printf("%d error(s)\n", len(errs))
		return errReported
	}
	fmt.Printf("ok: %d course(s), %d assignment(s)\n", len(courses), len(assignments))
	return nil
}
