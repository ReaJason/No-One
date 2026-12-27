package sqlitedb

import (
	"database/sql"
	"path/filepath"
	"reflect"
	"sync/atomic"
	"testing"
)

func TestWellFormedEnviron(t *testing.T) {
	in := []string{
		"PATH=/usr/bin:/bin",
		"MALFORMED_ENTRY_WITHOUT_EQUALS",
		"",
		"EMPTY_VAL=",
		"=C:=C:\\Users\\test",
		"A=B=C",
		"ANOTHER_BAD_ONE",
	}
	want := []string{
		"PATH=/usr/bin:/bin",
		"EMPTY_VAL=",
		"=C:=C:\\Users\\test",
		"A=B=C",
	}
	got := WellFormedEnviron(in)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("WellFormedEnviron() = %#v, want %#v", got, want)
	}
}

func TestOpenAndUniqueConstraint(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "test.db")
	db, err := sql.Open("sqlite", "file:"+dbPath)
	if err != nil {
		t.Fatalf("sql.Open: %v", err)
	}
	defer db.Close()

	if _, err := db.Exec(`CREATE TABLE items (id TEXT PRIMARY KEY, name TEXT UNIQUE)`); err != nil {
		t.Fatalf("create table: %v", err)
	}
	if _, err := db.Exec(`INSERT INTO items (id, name) VALUES ('1', 'alpha')`); err != nil {
		t.Fatalf("first insert: %v", err)
	}

	_, err = db.Exec(`INSERT INTO items (id, name) VALUES ('1', 'beta')`)
	if err == nil || !IsUniqueConstraint(err) {
		t.Fatalf("expected primary key violation to match IsUniqueConstraint, got err=%v", err)
	}

	_, err = db.Exec(`INSERT INTO items (id, name) VALUES ('2', 'alpha')`)
	if err == nil || !IsUniqueConstraint(err) {
		t.Fatalf("expected unique violation to match IsUniqueConstraint, got err=%v", err)
	}
}

func TestRegisterReadObserver(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "observer.db")
	var reads atomic.Int64
	cleanup := RegisterReadObserver(dbPath, func(table, column string) {
		if table == "prefs" && column == "payload" {
			reads.Add(1)
		}
	})
	defer cleanup()

	db, err := sql.Open("sqlite", "file:"+dbPath)
	if err != nil {
		t.Fatalf("sql.Open: %v", err)
	}
	defer db.Close()

	if _, err := db.Exec(`CREATE TABLE prefs (id TEXT PRIMARY KEY, payload TEXT)`); err != nil {
		t.Fatalf("create table: %v", err)
	}
	if _, err := db.Exec(`INSERT INTO prefs (id, payload) VALUES ('1', '{}')`); err != nil {
		t.Fatalf("insert: %v", err)
	}

	var payload string
	if err := db.QueryRow(`SELECT payload FROM prefs WHERE id = '1'`).Scan(&payload); err != nil {
		t.Fatalf("query: %v", err)
	}
	if got := reads.Load(); got != 1 {
		t.Fatalf("observed reads = %d, want 1", got)
	}

	cleanup()
	if err := db.QueryRow(`SELECT payload FROM prefs WHERE id = '1'`).Scan(&payload); err != nil {
		t.Fatalf("query after cleanup: %v", err)
	}
	if got := reads.Load(); got != 1 {
		t.Fatalf("observed reads after cleanup = %d, want 1", got)
	}
}

func TestMatchesReadObserverDSNWindowsFileURI(t *testing.T) {
	dsn := "file:C:/Users/runner%20admin/AppData/Local/Temp/ws01/noone.db?_pragma=foreign_keys(1)&_pragma=query_only(1)"
	if !matchesReadObserverDSN(dsn, `C:\Users\runner admin\AppData\Local\Temp\ws01`) {
		t.Fatalf("expected Windows backslash path with space to match file URI DSN %q", dsn)
	}
	if !matchesReadObserverDSN(dsn, `C:\Users\runner%20admin\AppData\Local\Temp\ws01`) {
		t.Fatalf("expected Windows backslash path to match file URI DSN %q", dsn)
	}
	if matchesReadObserverDSN(dsn, `C:\Users\different\AppData\Local\Temp\ws01`) {
		t.Fatalf("unexpected match for unrelated Windows path against %q", dsn)
	}
}
