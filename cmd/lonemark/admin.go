package main

import (
	"fmt"
	"path/filepath"

	"github.com/jo3-l/lonemark/internal/db"
)

// migrate upgrades the database's schema.
func migrate(home string) error {
	unlock, err := createLockFile(filepath.Join(home, "lock"))
	if err != nil {
		return err
	}
	defer unlock()
	dbPath := filepath.Join(home, "lonemark.db")
	m, err := db.Migrate(dbPath)
	if err != nil {
		return err
	}
	if m.From == m.To {
		fmt.Printf("%s is up to date (schema version %d)\n", dbPath, m.To)
		return nil
	}
	fmt.Printf("backed up to %s\n", m.Backup)
	fmt.Printf("upgraded %s from schema version %d to %d\n", dbPath, m.From, m.To)
	return nil
}

// regrade discards an assignment's grading. The server grades it again when
// it next starts; it has to be stopped for this, as it may be grading.
func regrade(home string, assignmentKey string) error {
	unlock, err := createLockFile(filepath.Join(home, "lock"))
	if err != nil {
		return err
	}
	defer unlock()
	d, err := db.Open(filepath.Join(home, "content"), filepath.Join(home, "lonemark.db"))
	if err != nil {
		return err
	}
	defer d.Close()
	ok, err := d.DeleteGradingState(assignmentKey)
	if err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("no grading is recorded for %q (assignments are named like cs341/a3)", assignmentKey)
	}
	fmt.Printf("discarded the grading of %s; it will be graded again when lonemark next starts\n", assignmentKey)
	return nil
}

// retryGrading lets grading resume on the problems of an assignment that it gave
// up on. The server will try grading them against on the next restart.
func retryGrading(home string, assignmentKey string) error {
	unlock, err := createLockFile(filepath.Join(home, "lock"))
	if err != nil {
		return err
	}
	defer unlock()
	d, err := db.Open(filepath.Join(home, "content"), filepath.Join(home, "lonemark.db"))
	if err != nil {
		return err
	}
	defer d.Close()
	n, err := d.ForceResumeGrading(assignmentKey)
	if err != nil {
		return err
	}
	if n == 0 {
		return fmt.Errorf("grading hasn't given up on any problem of %q (assignments are named like cs341/a3)", assignmentKey)
	}
	fmt.Printf("%d problem(s) of %s will be retried when lonemark next starts\n", n, assignmentKey)
	return nil
}
