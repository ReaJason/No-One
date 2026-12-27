package store

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// ==================== File Manager Dir & File Cache ====================

func (s *Store) UpsertFSDirCache(ctx context.Context, entry CachedFSDirEntry, maxPerSite int) error {
	if strings.TrimSpace(entry.SiteID) == "" {
		return fmt.Errorf("fs dir cache site_id is required")
	}
	if strings.TrimSpace(entry.ResolvedPath) == "" {
		return fmt.Errorf("fs dir cache resolved_path is required")
	}
	if !json.Valid(entry.Listing) {
		return fmt.Errorf("fs dir cache listing must be valid JSON")
	}
	pathKey := NormalizeRemotePathKey(entry.ResolvedPath)
	if pathKey == "" {
		return fmt.Errorf("fs dir cache path_key is required")
	}
	if maxPerSite <= 0 || maxPerSite > MaxFSDirCacheLimit {
		maxPerSite = DefaultFSDirCacheLimit
	}
	if strings.TrimSpace(entry.CachedAt) == "" {
		entry.CachedAt = time.Now().UTC().Format(time.RFC3339Nano)
	}
	entry.CachedAt = normalizeSQLiteTimestamp(entry.CachedAt)

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.ExecContext(ctx,
		`INSERT INTO site_fs_dir_cache (site_id, path_key, resolved_path, cached_at, listing_json)
		 VALUES (?, ?, ?, ?, ?)
		 ON CONFLICT(site_id, path_key) DO UPDATE SET
		     resolved_path = excluded.resolved_path,
		     cached_at = excluded.cached_at,
		     listing_json = excluded.listing_json`,
		entry.SiteID, pathKey, entry.ResolvedPath, entry.CachedAt, string(entry.Listing),
	); err != nil {
		return err
	}

	if _, err := tx.ExecContext(ctx,
		`DELETE FROM site_fs_dir_cache
		 WHERE site_id = ?
		   AND path_key NOT IN (
		       SELECT path_key FROM site_fs_dir_cache
		       WHERE site_id = ?
		       ORDER BY cached_at DESC, path_key ASC
		       LIMIT ?
		   )`,
		entry.SiteID, entry.SiteID, maxPerSite,
	); err != nil {
		return err
	}

	return tx.Commit()
}

func (s *Store) ListFSDirCache(ctx context.Context, siteID string, limit int) ([]CachedFSDirEntry, error) {
	if limit <= 0 || limit > MaxFSDirCacheLimit {
		limit = DefaultFSDirCacheLimit
	}
	rows, err := s.reader().QueryContext(ctx,
		`SELECT site_id, path_key, resolved_path, cached_at, listing_json
		 FROM site_fs_dir_cache
		 WHERE site_id = ?
		 ORDER BY cached_at DESC, path_key ASC
		 LIMIT ?`,
		siteID, limit,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []CachedFSDirEntry{}
	for rows.Next() {
		var (
			item        CachedFSDirEntry
			listingJSON string
		)
		if err := rows.Scan(&item.SiteID, &item.PathKey, &item.ResolvedPath, &item.CachedAt, &listingJSON); err != nil {
			return nil, err
		}
		if !json.Valid([]byte(listingJSON)) {
			return nil, fmt.Errorf("invalid site_fs_dir_cache listing_json for %s", item.PathKey)
		}
		item.Listing = json.RawMessage(listingJSON)
		out = append(out, item)
	}
	return out, rows.Err()
}

func (s *Store) UpsertFSFileCache(ctx context.Context, entry CachedFSFileEntry, maxPerSite int) error {
	if strings.TrimSpace(entry.ID) == "" {
		return fmt.Errorf("fs file cache id is required")
	}
	if strings.TrimSpace(entry.SiteID) == "" {
		return fmt.Errorf("fs file cache site_id is required")
	}
	if strings.TrimSpace(entry.ResolvedPath) == "" {
		return fmt.Errorf("fs file cache resolved_path is required")
	}
	if !json.Valid(entry.Response) {
		return fmt.Errorf("fs file cache response must be valid JSON")
	}
	pathKey := NormalizeRemotePathKey(entry.ResolvedPath)
	if pathKey == "" {
		return fmt.Errorf("fs file cache path_key is required")
	}
	if strings.TrimSpace(entry.Mode) == "" {
		entry.Mode = "bytes"
	}
	if maxPerSite <= 0 || maxPerSite > MaxFSFileCacheLimit {
		maxPerSite = DefaultFSFileCacheLimit
	}
	if strings.TrimSpace(entry.CachedAt) == "" {
		entry.CachedAt = time.Now().UTC().Format(time.RFC3339Nano)
	}
	entry.CachedAt = normalizeSQLiteTimestamp(entry.CachedAt)
	isBin := 0
	if entry.IsBinary {
		isBin = 1
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.ExecContext(ctx,
		`INSERT INTO site_fs_file_cache
		 (id, site_id, path_key, resolved_path, mode, offset, start_line, chunk_limit, file_size, is_binary, cached_at, response_json)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		 ON CONFLICT(site_id, path_key, mode, offset, start_line, chunk_limit) DO UPDATE SET
		     resolved_path = excluded.resolved_path,
		     file_size = excluded.file_size,
		     is_binary = excluded.is_binary,
		     cached_at = excluded.cached_at,
		     response_json = excluded.response_json`,
		entry.ID, entry.SiteID, pathKey, entry.ResolvedPath, entry.Mode,
		entry.Offset, entry.StartLine, entry.ChunkLimit, entry.FileSize, isBin,
		entry.CachedAt, string(entry.Response),
	); err != nil {
		return err
	}

	if _, err := tx.ExecContext(ctx,
		`DELETE FROM site_fs_file_cache
		 WHERE site_id = ?
		   AND id NOT IN (
		       SELECT id FROM site_fs_file_cache
		       WHERE site_id = ?
		       ORDER BY cached_at DESC, id DESC
		       LIMIT ?
		   )`,
		entry.SiteID, entry.SiteID, maxPerSite,
	); err != nil {
		return err
	}

	return tx.Commit()
}

// ListFSFileCacheSummary returns one latest metadata row per cached file path (omitting response body).
func (s *Store) ListFSFileCacheSummary(ctx context.Context, siteID string, limit int) ([]CachedFSFileEntry, error) {
	if limit <= 0 || limit > MaxFSFileCacheLimit {
		limit = DefaultFSFileCacheLimit
	}
	rows, err := s.reader().QueryContext(ctx,
		`SELECT f.id, f.site_id, f.path_key, f.resolved_path, f.mode, f.offset, f.start_line, f.chunk_limit, f.file_size, f.is_binary, f.cached_at
		 FROM site_fs_file_cache f
		 INNER JOIN (
		     SELECT path_key, MAX(cached_at) AS max_cached_at
		     FROM site_fs_file_cache
		     WHERE site_id = ?
		     GROUP BY path_key
		 ) latest
		   ON f.site_id = ? AND f.path_key = latest.path_key AND f.cached_at = latest.max_cached_at
		 GROUP BY f.path_key
		 ORDER BY f.cached_at DESC, f.path_key ASC
		 LIMIT ?`,
		siteID, siteID, limit,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []CachedFSFileEntry{}
	for rows.Next() {
		var (
			item  CachedFSFileEntry
			isBin int
		)
		if err := rows.Scan(
			&item.ID, &item.SiteID, &item.PathKey, &item.ResolvedPath, &item.Mode,
			&item.Offset, &item.StartLine, &item.ChunkLimit, &item.FileSize, &isBin, &item.CachedAt,
		); err != nil {
			return nil, err
		}
		item.IsBinary = isBin != 0
		out = append(out, item)
	}
	return out, rows.Err()
}

// ListFSFileCacheByPath returns all cached chunks for a file path, newest first.
func (s *Store) ListFSFileCacheByPath(ctx context.Context, siteID, remotePath string) ([]CachedFSFileEntry, error) {
	pathKey := NormalizeRemotePathKey(remotePath)
	if pathKey == "" {
		return []CachedFSFileEntry{}, nil
	}
	rows, err := s.reader().QueryContext(ctx,
		`SELECT id, site_id, path_key, resolved_path, mode, offset, start_line, chunk_limit, file_size, is_binary, cached_at, response_json
		 FROM site_fs_file_cache
		 WHERE site_id = ? AND path_key = ?
		 ORDER BY cached_at DESC, id DESC`,
		siteID, pathKey,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []CachedFSFileEntry{}
	for rows.Next() {
		var (
			item     CachedFSFileEntry
			isBin    int
			respJSON string
		)
		if err := rows.Scan(
			&item.ID, &item.SiteID, &item.PathKey, &item.ResolvedPath, &item.Mode,
			&item.Offset, &item.StartLine, &item.ChunkLimit, &item.FileSize, &isBin, &item.CachedAt, &respJSON,
		); err != nil {
			return nil, err
		}
		if !json.Valid([]byte(respJSON)) {
			return nil, fmt.Errorf("invalid site_fs_file_cache response_json for %s", item.ID)
		}
		item.IsBinary = isBin != 0
		item.Response = json.RawMessage(respJSON)
		out = append(out, item)
	}
	return out, rows.Err()
}

func (s *Store) ClearSiteFSCache(ctx context.Context, siteID string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `DELETE FROM site_fs_dir_cache WHERE site_id = ?`, siteID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM site_fs_file_cache WHERE site_id = ?`, siteID); err != nil {
		return err
	}
	return tx.Commit()
}

// ==================== File Transfers Persistence ====================

func (s *Store) UpsertFileTransfer(ctx context.Context, rec FileTransferRecord, maxPerSite int) error {
	if strings.TrimSpace(rec.ID) == "" || strings.TrimSpace(rec.SiteID) == "" {
		return fmt.Errorf("file transfer id and site_id are required")
	}
	if !json.Valid(rec.Task) {
		return fmt.Errorf("file transfer task must be valid JSON")
	}
	if maxPerSite <= 0 {
		maxPerSite = DefaultFileTransferLimit
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	if strings.TrimSpace(rec.CreatedAt) == "" {
		rec.CreatedAt = now
	}
	if strings.TrimSpace(rec.UpdatedAt) == "" {
		rec.UpdatedAt = now
	}
	rec.CreatedAt = normalizeSQLiteTimestamp(rec.CreatedAt)
	rec.UpdatedAt = normalizeSQLiteTimestamp(rec.UpdatedAt)

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.ExecContext(ctx,
		`INSERT INTO site_file_transfers (id, site_id, created_at, updated_at, task_json)
		 VALUES (?, ?, ?, ?, ?)
		 ON CONFLICT(id) DO UPDATE SET
		     updated_at = excluded.updated_at,
		     task_json = excluded.task_json`,
		rec.ID, rec.SiteID, rec.CreatedAt, rec.UpdatedAt, string(rec.Task),
	); err != nil {
		return err
	}

	if _, err := tx.ExecContext(ctx,
		`DELETE FROM site_file_transfers
		 WHERE site_id = ?
		   AND id NOT IN (
		       SELECT id FROM site_file_transfers
		       WHERE site_id = ?
		       ORDER BY created_at DESC, id DESC
		       LIMIT ?
		   )`,
		rec.SiteID, rec.SiteID, maxPerSite,
	); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) ListAllFileTransfers(ctx context.Context) ([]FileTransferRecord, error) {
	rows, err := s.reader().QueryContext(ctx,
		`SELECT id, site_id, created_at, updated_at, task_json
		 FROM site_file_transfers
		 ORDER BY created_at ASC, id ASC`,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []FileTransferRecord{}
	for rows.Next() {
		var (
			rec      FileTransferRecord
			taskJSON string
		)
		if err := rows.Scan(&rec.ID, &rec.SiteID, &rec.CreatedAt, &rec.UpdatedAt, &taskJSON); err != nil {
			return nil, err
		}
		if !json.Valid([]byte(taskJSON)) {
			return nil, fmt.Errorf("invalid site_file_transfers task_json for %s", rec.ID)
		}
		rec.Task = json.RawMessage(taskJSON)
		out = append(out, rec)
	}
	return out, rows.Err()
}

func (s *Store) DeleteFileTransfer(ctx context.Context, siteID, taskID string) error {
	_, err := s.db.ExecContext(ctx,
		`DELETE FROM site_file_transfers WHERE site_id = ? AND id = ?`,
		siteID, taskID,
	)
	return err
}

func (s *Store) DeleteFileTransfersByIDs(ctx context.Context, siteID string, ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	for _, id := range ids {
		if _, err := tx.ExecContext(ctx,
			`DELETE FROM site_file_transfers WHERE site_id = ? AND id = ?`,
			siteID, id,
		); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// ==================== Port Scan History ====================
