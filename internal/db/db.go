// Package db is lonemark's data store, which is split across
//   - a content directory containing courses and assignments, which may be
//     edited by hand, and
//   - a SQLite database recording submissions, grading states, and results.
//
// Nothing else reads or writes either. The entity types are in model.go.
//
// The content directory is loaded as a whole, validated, and reloaded when it
// changes (content.go):
//
//	grader.md
//	courses/<course>/course.toml, grader.md (optional)
//	courses/<course>/<assignment>/assignment.toml (+ figures)
//	adhoc/<assignment>/assignment.toml (+ figures)
//
// The SQLite database (submissions.go, grading.go) has its schema in
// migrations/ (applied by migrations.go). Its records refer to an assignment
// by its key, and to a problem by its id, so those have to stay the same.
package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"sync"
	"time"

	_ "modernc.org/sqlite"
)

type DB struct {
	contentDir      string
	conn            *sql.DB
	onContentChange func(error)

	mu                 sync.Mutex // guards the fields below
	content            *Content
	contentErr         error  // what was wrong with the content directory at its latest load
	contentFingerprint string // of the content directory at its latest load
}

// Open returns the database made of the content in contentDir and the SQLite
// file at path, which must exist (see CreateSQLiteDB). It returns a *VersionError if
// the file's schema version isn't the current one. Content isn't read until
// it's used.
func Open(contentDir, path string) (*DB, error) {
	conn, err := openSQLite(path, true)
	if err != nil {
		return nil, err
	}
	have, err := schemaVersion(conn)
	if err == nil && have != len(migrations) {
		err = &VersionError{path, have, len(migrations)}
	} else if err != nil {
		err = fmt.Errorf("%s: %w", path, err)
	}
	if err != nil {
		conn.Close()
		return nil, err
	}
	return &DB{contentDir: contentDir, conn: conn}, nil
}

func (d *DB) Close() error { return d.conn.Close() }

// CreateSQLiteDB makes a new SQLite database at path, unless there's already a
// file there. It reports whether it did.
func CreateSQLiteDB(path string) (bool, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL, 0o600)
	if errors.Is(err, fs.ErrExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	f.Close()
	conn, err := openSQLite(path, false)
	if err != nil {
		return false, err
	}
	defer conn.Close()
	if err := applyMigrations(conn, 0, migrations); err != nil {
		return false, fmt.Errorf("creating %s: %w", path, err)
	}
	return true, nil
}

// openSQLite opens the existing file at path. Foreign keys are enforced
// except while migrating: rebuilding a table would cascade its deletion.
func openSQLite(path string, foreignKeys bool) (*sql.DB, error) {
	if _, err := os.Stat(path); err != nil {
		return nil, err
	}
	path, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	fk := 0
	if foreignKeys {
		fk = 1
	}
	q := url.Values{
		"mode":    {"rw"}, // don't create it
		"_txlock": {"immediate"},
		"_pragma": {"busy_timeout(5000)", "journal_mode(WAL)", fmt.Sprintf("foreign_keys(%d)", fk)},
	}
	u := url.URL{Scheme: "file", Path: path, RawQuery: q.Encode()}
	return sql.Open("sqlite", u.String())
}

// inTx runs f in a transaction, which is rolled back if f fails.
func inTx(conn *sql.DB, f func(*sql.Tx) error) error {
	tx, err := conn.BeginTx(context.Background(), nil)
	if err != nil {
		return err
	}
	if err := f(tx); err != nil {
		return errors.Join(err, tx.Rollback())
	}
	return tx.Commit()
}

// timeFormat is how times are stored: UTC, to the millisecond. Its width is
// fixed, so that they sort by time.
const timeFormat = "2006-01-02T15:04:05.000Z"

func formatTime(t time.Time) string { return t.UTC().Format(timeFormat) }

func parseTime(s string) (time.Time, error) { return time.Parse(timeFormat, s) }
