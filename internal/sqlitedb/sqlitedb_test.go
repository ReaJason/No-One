package sqlitedb

import (
	"database/sql"
	"path/filepath"
	"reflect"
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
