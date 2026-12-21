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
