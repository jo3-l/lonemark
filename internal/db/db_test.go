package db

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// openTest returns an empty database in a temporary directory.
func openTest(t *testing.T) *DB {
	t.Helper()
	path := filepath.Join(t.TempDir(), "lonemark.db")
	if created, err := CreateSQLiteDB(path); err != nil || !created {
		t.Fatalf("Create = %v, %v", created, err)
	}
	d, err := Open(t.TempDir(), path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	return d
}

var t0 = time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)

func TestCreateKeepsExisting(t *testing.T) {
	path := filepath.Join(t.TempDir(), "it's 100% #1?.db") // needs escaping in a URI
	if created, err := CreateSQLiteDB(path); !created || err != nil {
		t.Fatalf("Create = %v, %v", created, err)
	}
	if created, err := CreateSQLiteDB(path); created || err != nil {
		t.Fatalf("second Create = %v, %v", created, err)
	}
	d, err := Open("", path)
	if err != nil {
		t.Fatal(err)
	}
	d.Close()

	missing := filepath.Join(t.TempDir(), "x.db")
	if _, err := Open("", missing); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("opening a missing database: %v", err)
	}
	if _, err := os.Stat(missing); err == nil {
		t.Error("Open created the database")
	}
}
