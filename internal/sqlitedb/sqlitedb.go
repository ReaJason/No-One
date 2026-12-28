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
	"net/url"
	"os"
	"slices"
	"strings"
	"sync"

	"modernc.org/libc"
	sqlite "modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

type readObserver struct {
	id       uint64
	dsnMatch string
	onRead   func(table, column string)
}

var (
	readObserverOnce sync.Once
	readObserverMu   sync.RWMutex
	readObserverNext uint64
	readObservers    []readObserver
)

func matchesReadObserverDSN(dsn, dsnMatch string) bool {
	if dsnMatch == "" || strings.Contains(dsn, dsnMatch) {
		return true
	}
	normMatch := strings.ReplaceAll(dsnMatch, "\\", "/")
	normDSN := strings.ReplaceAll(dsn, "\\", "/")
	if strings.Contains(normDSN, normMatch) {
		return true
	}
	baseDSN, _, _ := strings.Cut(normDSN, "?")
	if unescaped, err := url.PathUnescape(baseDSN); err == nil {
		if strings.Contains(strings.ReplaceAll(unescaped, "\\", "/"), normMatch) {
			return true
		}
	}
	return false
}

// RegisterReadObserver registers an observer invoked whenever a SQLite
// connection whose DSN contains dsnMatch authorizes a column read on
// table.column. Calling the returned cleanup function unregisters the observer.
func RegisterReadObserver(dsnMatch string, onRead func(table, column string)) func() {
	readObserverOnce.Do(func() {
		sqlite.RegisterConnectionHook(func(driverConn sqlite.ExecQuerierContext, dsn string) error {
			readObserverMu.RLock()
			hasMatch := false
			for _, obs := range readObservers {
				if matchesReadObserverDSN(dsn, obs.dsnMatch) {
					hasMatch = true
					break
				}
			}
			readObserverMu.RUnlock()
			if !hasMatch {
				return nil
			}
			reg, ok := driverConn.(sqlite.AuthorizerRegisterer)
			if !ok {
				return nil
			}
			return reg.RegisterAuthorizer(func(action sqlite.AuthorizerActionCode, arg1, arg2, _, _ string) sqlite.AuthorizerReturnCode {
				if action == sqlite.AuthRead {
					readObserverMu.RLock()
					for _, obs := range readObservers {
						if matchesReadObserverDSN(dsn, obs.dsnMatch) {
							obs.onRead(arg1, arg2)
						}
					}
					readObserverMu.RUnlock()
				}
				return sqlite.AuthorizerOK
			})
		})
	})

	readObserverMu.Lock()
	readObserverNext++
	id := readObserverNext
	readObservers = append(readObservers, readObserver{
		id:       id,
		dsnMatch: dsnMatch,
		onRead:   onRead,
	})
	readObserverMu.Unlock()

	return func() {
		readObserverMu.Lock()
		for i, obs := range readObservers {
			if obs.id == id {
				readObservers = slices.Delete(readObservers, i, i+1)
				break
			}
		}
		readObserverMu.Unlock()
	}
}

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
	se, ok := errors.AsType[*sqlite.Error](err)
	if !ok {
		return false
	}
	code := se.Code()
	return code == sqlite3.SQLITE_CONSTRAINT_UNIQUE || code == sqlite3.SQLITE_CONSTRAINT_PRIMARYKEY
}
