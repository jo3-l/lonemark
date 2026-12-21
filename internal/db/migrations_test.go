package db

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMigrate(t *testing.T) {
	path := filepath.Join(t.TempDir(), "lonemark.db")
	if _, err := CreateSQLiteDB(path); err != nil {
		t.Fatal(err)
	}
	conn, err := openSQLite(path, true)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if _, err := conn.Exec(`INSERT INTO assignments VALUES ('c/a', 'adhoc', 'A', '', '2026-12-01T12:00:00.000Z', NULL, '', '');
		INSERT INTO submissions VALUES (1, 'c/a', '2026-12-01T12:00:00.000Z', 'src', '', '{}', 0)`); err != nil {
		t.Fatal(err)
	}
	if m, err := migrate(path, migrations, t0); err != nil || m.From != m.To || m.Backup != "" {
		t.Fatalf("up to date: %+v, %v", m, err)
	}

	// A failed upgrade changes nothing, and leaves the backup.
	v := len(migrations)
	bad := append(migrations[:v:v], "CREATE TABLE extra (x); nonsense")
	if _, err := migrate(path, bad, t0); err == nil {
		t.Fatal("expected an error")
	}
	if have, _ := schemaVersion(conn); have != v {
		t.Fatalf("version %d after a failed upgrade, want %d", have, v)
	}

	next := append(migrations[:v:v], "CREATE TABLE extra (x)")
	m, err := migrate(path, next, t0.Add(1e9))
	if err != nil || m.From != v || m.To != v+1 {
		t.Fatalf("got %+v, %v", m, err)
	}
	var verr *VersionError
	if _, err := Open(path); !errors.As(err, &verr) || !strings.Contains(err.Error(), "newer lonemark") {
		t.Errorf("opening a newer database: %v", err)
	}
	if _, err := Migrate(path); !errors.As(err, &verr) {
		t.Errorf("migrating a newer database: %v", err)
	}

	// The backup is a working database of the old version.
	d, err := Open(m.Backup)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	latest, err := d.LatestSubmission("c/a")
	if err != nil || latest == nil {
		t.Errorf("backup has the latest submission %v, %v", latest, err)
	}
}

func TestOutdated(t *testing.T) {
	path := filepath.Join(t.TempDir(), "lonemark.db")
	if err := os.WriteFile(path, nil, 0o600); err != nil { // version 0
		t.Fatal(err)
	}
	if _, err := Open(path); err == nil || !strings.Contains(err.Error(), "lonemark migrate") {
		t.Errorf("opening an outdated database: %v", err)
	}
	if _, err := Migrate(path); err != nil {
		t.Fatal(err)
	}
	d, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	d.Close()
}
