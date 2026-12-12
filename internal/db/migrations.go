package db

import (
	"database/sql"
	"embed"
	"fmt"
	"io/fs"
	"os"
	"time"
)

//go:embed migrations/*.sql
var migrationFS embed.FS

// migrations are the schema changes in order. A database's version, kept in
// its user_version, is how many it has had. Never edit one that has been
// released; add another.
var migrations = readMigrations()

func readMigrations() []string {
	entries, err := fs.ReadDir(migrationFS, "migrations") // sorted by name
	if err != nil {
		panic(err)
	}
	var out []string
	for _, e := range entries {
		b, err := migrationFS.ReadFile("migrations/" + e.Name())
		if err != nil {
			panic(err)
		}
		out = append(out, string(b))
	}
	return out
}

// VersionError is returned for a database whose schema version isn't the one
// this build needs.
type VersionError struct {
	Path       string
	Have, Want int
}

func (e *VersionError) Error() string {
	msg := fmt.Sprintf("%s has schema version %d; this lonemark needs version %d.\n", e.Path, e.Have, e.Want)
	if e.Have > e.Want {
		return msg + "It was last used with a newer lonemark. Upgrade lonemark to open it."
	}
	return msg + `Run "lonemark migrate" to back it up and upgrade it.`
}

// Migration is what Migrate did.
type Migration struct {
	From, To int
	Backup   string // path of the copy made before upgrading; "" if it was up to date
}

// Migrate upgrades the database at path to the current schema, after backing
// it up next to the original. Nothing else may be using it.
func Migrate(path string) (Migration, error) { return migrate(path, migrations, time.Now()) }

func migrate(path string, migrations []string, now time.Time) (Migration, error) {
	conn, err := openSQLite(path, false)
	if err != nil {
		return Migration{}, err
	}
	defer conn.Close()
	have, err := schemaVersion(conn)
	if err != nil {
		return Migration{}, fmt.Errorf("%s: %w", path, err)
	}
	m := Migration{From: have, To: len(migrations)}
	switch {
	case have > len(migrations):
		return m, &VersionError{path, have, len(migrations)}
	case have == len(migrations):
		return m, nil
	}
	m.Backup = fmt.Sprintf("%s.v%d-%s.bak", path, have, now.UTC().Format("20060102T150405Z"))
	if _, err := conn.Exec("VACUUM INTO ?", m.Backup); err != nil {
		return m, fmt.Errorf("backing up %s: %w", path, err)
	}
	if err := os.Chmod(m.Backup, 0o600); err != nil {
		return m, err
	}
	if err := applyMigrations(conn, have, migrations); err != nil {
		return m, fmt.Errorf("upgrading %s (the backup is %s): %w", path, m.Backup, err)
	}
	return m, nil
}

// applyMigrations runs the migrations after version have, each in its own
// transaction.
func applyMigrations(conn *sql.DB, have int, migrations []string) error {
	for v := have + 1; v <= len(migrations); v++ {
		err := inTx(conn, func(tx *sql.Tx) error {
			if _, err := tx.Exec(migrations[v-1]); err != nil {
				return err
			}
			// Foreign keys are off while migrating, so check them now.
			var broken int
			if err := tx.QueryRow("SELECT count(*) FROM pragma_foreign_key_check").Scan(&broken); err != nil {
				return err
			}
			if broken > 0 {
				return fmt.Errorf("%d broken reference(s)", broken)
			}
			_, err := tx.Exec(fmt.Sprintf("PRAGMA user_version = %d", v))
			return err
		})
		if err != nil {
			return fmt.Errorf("migration %d: %w", v, err)
		}
	}
	return nil
}

func schemaVersion(conn *sql.DB) (v int, err error) {
	err = conn.QueryRow("PRAGMA user_version").Scan(&v)
	return v, err
}
