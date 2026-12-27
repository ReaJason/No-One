package store

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"
)

type Store struct {
	db     *sql.DB
	readDB *sql.DB
	dbPath string
}

func (s *Store) reader() *sql.DB {
	if s.readDB != nil {
		return s.readDB
	}
	return s.db
}

func isMemoryDBPath(dbPath string) bool {
	trimmed := strings.TrimSpace(dbPath)
	return trimmed == ":memory:" || strings.HasPrefix(trimmed, "file::memory:")
}

func sqliteFileURI(dbPath, rawQuery string) string {
	u := url.URL{
		Scheme:   "file",
		OmitHost: true,
		Path:     filepath.ToSlash(dbPath),
		RawQuery: rawQuery,
	}
	return u.String()
}

func Open(dbPath string) (*Store, error) {
	inMemory := isMemoryDBPath(dbPath)
	if !inMemory {
		if err := os.MkdirAll(filepath.Dir(dbPath), 0o700); err != nil {
			return nil, fmt.Errorf("create db dir: %w", err)
		}
		if err := rejectNewerSchemaVersion(dbPath); err != nil {
			return nil, err
		}
	}
	dsn := sqliteFileURI(dbPath, "_pragma=foreign_keys(1)&_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)")
	if inMemory {
		dsn = "file::memory:?_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)"
	}
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open sqlite: %w", err)
	}
	db.SetMaxOpenConns(1)

	s := &Store{db: db, dbPath: dbPath}
	var backupPath string
	if !inMemory {
		var backupErr error
		backupPath, backupErr = s.prepareMigrationBackup()
		if backupErr != nil {
			_ = db.Close()
			return nil, backupErr
		}
	}
	if err := s.migrate(); err != nil {
		_ = db.Close()
		if backupPath != "" {
			if restoreErr := restoreDatabaseBackup(dbPath, backupPath); restoreErr != nil {
				return nil, errors.Join(err, fmt.Errorf("restore migration backup %s: %w", backupPath, restoreErr))
			}
		}
		return nil, err
	}
	if backupPath != "" {
		// Retain only the newest verified migration backup so repeated upgrades do not accumulate database copies.
		_, _ = s.PruneMigrationBackups(1)
	}
	if inMemory {
		s.readDB = db
	} else {
		roDSN := sqliteFileURI(dbPath, "mode=ro&_pragma=query_only(1)&_pragma=busy_timeout(5000)")
		readDB, err := sql.Open("sqlite", roDSN)
		if err != nil {
			_ = db.Close()
			return nil, fmt.Errorf("open sqlite reader pool: %w", err)
		}
		maxReadConns := max(4, runtime.NumCPU())
		readDB.SetMaxOpenConns(maxReadConns)
		readDB.SetMaxIdleConns(maxReadConns)
		if err := readDB.Ping(); err != nil {
			_ = readDB.Close()
			_ = db.Close()
			return nil, fmt.Errorf("ping sqlite reader pool: %w", err)
		}
		s.readDB = readDB
	}
	return s, nil
}

func rejectNewerSchemaVersion(dbPath string) error {
	info, err := os.Stat(dbPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	if info.Size() == 0 {
		return nil
	}
	roDSN := sqliteFileURI(dbPath, "mode=ro&_pragma=query_only(1)&_pragma=busy_timeout(5000)")
	db, err := sql.Open("sqlite", roDSN)
	if err != nil {
		return fmt.Errorf("inspect database schema version: %w", err)
	}
	defer db.Close()
	var version int
	if err := db.QueryRow(`PRAGMA user_version`).Scan(&version); err != nil {
		return fmt.Errorf("read database schema version: %w", err)
	}
	if version > SchemaVersion {
		return fmt.Errorf("%w: database version %d exceeds supported version %d", ErrUnsupportedSchemaVersion, version, SchemaVersion)
	}
	return nil
}

func verifySQLiteIntegrityReadOnly(dbPath string) error {
	roDSN := sqliteFileURI(dbPath, "mode=ro&_pragma=query_only(1)&_pragma=busy_timeout(5000)")
	db, err := sql.Open("sqlite", roDSN)
	if err != nil {
		return err
	}
	defer db.Close()
	var integrity string
	if err := db.QueryRow(`PRAGMA integrity_check`).Scan(&integrity); err != nil {
		return err
	}
	if !strings.EqualFold(integrity, "ok") {
		return fmt.Errorf("integrity_check=%s", integrity)
	}
	return nil
}

func (s *Store) prepareMigrationBackup() (string, error) {
	if _, err := os.Stat(s.dbPath); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", nil
		}
		return "", err
	}
	var version int
	if err := s.db.QueryRow(`PRAGMA user_version`).Scan(&version); err != nil {
		return "", err
	}
	if version > SchemaVersion {
		return "", fmt.Errorf("%w: database version %d exceeds supported version %d", ErrUnsupportedSchemaVersion, version, SchemaVersion)
	}
	if version == 0 || version == SchemaVersion {
		return "", nil
	}
	if _, err := s.db.Exec(`PRAGMA wal_checkpoint(TRUNCATE)`); err != nil {
		return "", fmt.Errorf("checkpoint database before migration backup: %w", err)
	}
	backupPath := fmt.Sprintf("%s.schema%d.%d.bak", s.dbPath, SchemaVersion, time.Now().UnixNano())
	if _, err := s.db.Exec(`VACUUM INTO ?`, backupPath); err != nil {
		return "", fmt.Errorf("create migration backup: %w", err)
	}
	if err := os.Chmod(backupPath, 0o600); err != nil {
		_ = os.Remove(backupPath)
		return "", fmt.Errorf("restrict migration backup permissions: %w", err)
	}
	if err := verifySQLiteIntegrityReadOnly(backupPath); err != nil {
		return "", fmt.Errorf("validate migration backup: %w", err)
	}
	return backupPath, nil
}

// PruneMigrationBackups deletes older schema migration backup files for this database, keeping the newest keepLatest files.
func (s *Store) PruneMigrationBackups(keepLatest int) (int, error) {
	if isMemoryDBPath(s.dbPath) {
		return 0, nil
	}
	if keepLatest < 0 {
		keepLatest = 0
	}
	matches, err := filepath.Glob(s.dbPath + ".schema*.bak")
	if err != nil {
		return 0, err
	}
	if len(matches) <= keepLatest {
		return 0, nil
	}
	type backupItem struct {
		path    string
		modTime time.Time
	}
	items := make([]backupItem, 0, len(matches))
	for _, p := range matches {
		var mt time.Time
		if info, serr := os.Stat(p); serr == nil {
			mt = info.ModTime()
		}
		items = append(items, backupItem{path: p, modTime: mt})
	}
	slices.SortFunc(items, func(a, b backupItem) int {
		return cmp.Or(b.modTime.Compare(a.modTime), cmp.Compare(b.path, a.path))
	})
	removed := 0
	for _, item := range items[keepLatest:] {
		if err := os.Remove(item.path); err == nil || errors.Is(err, os.ErrNotExist) {
			removed++
		}
	}
	return removed, nil
}

func restoreDatabaseBackup(dbPath, backupPath string) error {
	if err := verifySQLiteIntegrityReadOnly(backupPath); err != nil {
		return fmt.Errorf("verify backup before restore: %w", err)
	}
	src, err := os.Open(backupPath)
	if err != nil {
		return fmt.Errorf("open backup: %w", err)
	}
	defer src.Close()

	tmp, err := os.CreateTemp(filepath.Dir(dbPath), ".noone-restore-*.tmp")
	if err != nil {
		return fmt.Errorf("create restore temp file: %w", err)
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("chmod restore temp file: %w", err)
	}
	if _, err := io.Copy(tmp, src); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("copy backup to temp file: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("sync restore temp file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close restore temp file: %w", err)
	}
	if err := verifySQLiteIntegrityReadOnly(tmpPath); err != nil {
		return fmt.Errorf("verify restored temp copy: %w", err)
	}
	if err := os.Rename(tmpPath, dbPath); err != nil {
		return fmt.Errorf("replace database with backup: %w", err)
	}
	cleanup = false
	for _, suffix := range []string{"-wal", "-shm"} {
		if err := os.Remove(dbPath + suffix); err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("remove stale sidecar %s: %w", suffix, err)
		}
	}
	return nil
}

func (s *Store) Close() error {
	if s == nil {
		return nil
	}
	var errs []error
	if s.readDB != nil && s.readDB != s.db {
		if err := s.readDB.Close(); err != nil {
			errs = append(errs, err)
		}
	}
	if s.db != nil {
		if err := s.db.Close(); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

func (s *Store) DBPath() string { return s.dbPath }

func (s *Store) UserVersion() (int, error) {
	var v int
	if err := s.reader().QueryRow(`PRAGMA user_version`).Scan(&v); err != nil {
		return 0, err
	}
	return v, nil
}

func (s *Store) RecoverInterruptedRuns(ctx context.Context) (int64, error) {
	now := time.Now().UTC().Format(time.RFC3339Nano)
	res, err := s.db.ExecContext(ctx,
		`UPDATE collection_runs SET status = 'interrupted', finished_at = ?, error_code = 'interrupted', error_detail = 'process restarted before completion' WHERE status = 'running'`,
		now,
	)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// VacuumInto exports a consistent snapshot of the database using SQLite VACUUM INTO
// via a private sibling temp file so an existing destination is never destroyed on failure.
func (s *Store) VacuumInto(ctx context.Context, destPath string) error {
	absDest, err := filepath.Abs(destPath)
	if err != nil {
		return err
	}
	absDB, _ := filepath.Abs(s.dbPath)
	dbDir := filepath.Dir(absDB)
	// Reject aliasing live DB, WAL/SHM journals, lock file, or keyring directory
	protected := []string{
		absDB,
		absDB + "-wal",
		absDB + "-shm",
		filepath.Join(dbDir, "noone.lock"),
	}
	for _, p := range protected {
		if absDest == p {
			return fmt.Errorf("refusing to export onto protected workspace file %s", filepath.Base(p))
		}
	}
	keyringDir := filepath.Join(dbDir, "keyring")
	if absDest == keyringDir || strings.HasPrefix(absDest, keyringDir+string(filepath.Separator)) {
		return errors.New("refusing to export inside workspace keyring directory")
	}

	if err := os.MkdirAll(filepath.Dir(absDest), 0o700); err != nil {
		return err
	}
	tmpFile, err := os.CreateTemp(filepath.Dir(absDest), "."+filepath.Base(absDest)+".export-*.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmpFile.Name()
	_ = tmpFile.Close()
	_ = os.Remove(tmpPath)
	var vacuumErr error
	if isMemoryDBPath(s.dbPath) {
		_, vacuumErr = s.db.ExecContext(ctx, `VACUUM INTO ?`, tmpPath)
	} else {
		// Open a dedicated read-only connection without query_only(1) so VACUUM INTO can write
		// to the destination temp file while reading the source WAL database without blocking Store.db writers.
		exportDSN := sqliteFileURI(s.dbPath, "mode=ro&_pragma=busy_timeout(5000)")
		exportDB, openErr := sql.Open("sqlite", exportDSN)
		if openErr != nil {
			_ = os.Remove(tmpPath)
			return fmt.Errorf("open sqlite export connection: %w", openErr)
		}
		exportDB.SetMaxOpenConns(1)
		_, vacuumErr = exportDB.ExecContext(ctx, `VACUUM INTO ?`, tmpPath)
		_ = exportDB.Close()
	}
	if vacuumErr != nil {
		_ = os.Remove(tmpPath)
		return vacuumErr
	}
	_ = os.Chmod(tmpPath, 0o600)
	if err := os.Rename(tmpPath, absDest); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	return nil
}

// ==================== Site Groups ====================
