package assignmenttypst

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jo3-l/lonemark/internal/db"
	"github.com/jo3-l/lonemark/internal/typst"
)

// CreateIfCompiles adds an assignment to d if it's valid and all its Typst
// compiles. The assignment's text may refer to the files in figures.
func CreateIfCompiles(ctx context.Context, d *db.DB, r *typst.Renderer, a *db.Assignment, figures map[string][]byte, now time.Time) error {
	if err := compileError(ctx, r, a, figures); err != nil {
		return err
	}
	return d.CreateAssignment(a, figures, now)
}

// UpdateIfCompiles changes an assignment in d with edit, if the result is valid
// and all its Typst compiles. edit is called twice, and must make the same
// changes both times; see db.UpdateAssignment.
func UpdateIfCompiles(ctx context.Context, d *db.DB, r *typst.Renderer, assignmentKey string, edit func(a *db.Assignment, figures map[string][]byte) error, now time.Time) error {
	// Compile an edited copy first: db.UpdateAssignment locks the database while
	// it applies the edit, and compiling takes a while.
	edited, err := d.Assignment(assignmentKey)
	if err != nil {
		return err
	}
	if edited == nil {
		return fmt.Errorf("there is no assignment %q", assignmentKey)
	}
	figures, err := d.AssignmentFiles(assignmentKey)
	if err != nil {
		return err
	}
	if err := edit(edited, figures); err != nil {
		return err
	}
	if err := compileError(ctx, r, edited, figures); err != nil {
		return err
	}
	return d.UpdateAssignment(assignmentKey, edit, now)
}

// compileError returns an error if any of an assignment's Typst doesn't compile.
func compileError(ctx context.Context, r *typst.Renderer, a *db.Assignment, figures map[string][]byte) error {
	if errs := CheckCompiles(ctx, r, a, figures); len(errs) > 0 {
		return errors.New(strings.Join(errs, "\n"))
	}
	return nil
}
