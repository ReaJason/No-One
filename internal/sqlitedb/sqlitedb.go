// Package sqlitedb is the single entry point for SQLite in NoOne.
//
// modernc.org/sqlite runs on modernc.org/libc, whose getenv implementation
// terminates the entire process (os.Exit(1)) when os.Environ contains a
// malformed entry without '=' (for example, injected by macOS launchers or
// enterprise DLP libraries). Sanitizing libc's environment copy in init before
// any database is opened prevents silent desktop startup crashes.
package sqlitedb

import (
	"errors"
	"os"
	"strings"

	"modernc.org/libc"
	sqlite "modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

func init() {
	libc.SetEnviron(nil, WellFormedEnviron(os.Environ()))
}

// WellFormedEnviron filters out malformed environment entries that lack '='.
// Entries with a leading '=' (such as Windows drive-letter variables like
// "=C:=C:\\...") still contain '=' and are preserved.
func WellFormedEnviron(env []string) []string {
	out := make([]string, 0, len(env))
	for _, entry := range env {
		if strings.IndexByte(entry, '=') >= 0 {
			out = append(out, entry)
		}
	}
	return out
}

// IsUniqueConstraint reports whether err is a SQLite UNIQUE or PRIMARY KEY
// constraint violation.
func IsUniqueConstraint(err error) bool {
	var se *sqlite.Error
	if !errors.As(err, &se) {
		return false
	}
	code := se.Code()
	return code == sqlite3.SQLITE_CONSTRAINT_UNIQUE || code == sqlite3.SQLITE_CONSTRAINT_PRIMARYKEY
}
