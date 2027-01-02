package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

const defaultPrimaryControlScopesJSON = `["site:read","site:connect","site:manage","site:share","traffic:read","tunnel:manage","mcp:token_issue"]`

func (s *Store) migrateMCPTokensTable() error {
	stmts := []string{
		`CREATE TABLE IF NOT EXISTS mcp_tokens (
			id TEXT PRIMARY KEY,
			name TEXT NOT NULL,
			parent_token_id TEXT DEFAULT NULL REFERENCES mcp_tokens(id) ON DELETE CASCADE,
			is_primary INTEGER NOT NULL DEFAULT 0,
			token TEXT NOT NULL DEFAULT '',
			token_hash TEXT NOT NULL DEFAULT '',
			status TEXT NOT NULL DEFAULT 'active' CHECK(status IN ('active','disabled')),
			grant_mode TEXT NOT NULL DEFAULT 'site_policy' CHECK(grant_mode IN ('site_policy','token_direct')),
			site_scope TEXT NOT NULL DEFAULT 'all' CHECK(site_scope IN ('all','groups','sites')),
			allowed_group_ids_json TEXT NOT NULL DEFAULT '[]',
			allowed_site_ids_json TEXT NOT NULL DEFAULT '[]',
			control_scopes_json TEXT NOT NULL DEFAULT '[]',
			plugin_scopes_json TEXT NOT NULL DEFAULT '[]',
			allowed_roots_json TEXT NOT NULL DEFAULT '[]',
			default_group_id TEXT NOT NULL DEFAULT '',
			auto_bind_created_sites INTEGER NOT NULL DEFAULT 0,
			expires_at TEXT,
			created_at TEXT NOT NULL DEFAULT '',
			rotated_at TEXT,
			last_used_at TEXT
		);`,
		`CREATE UNIQUE INDEX IF NOT EXISTS idx_mcp_tokens_hash ON mcp_tokens(token_hash) WHERE token_hash <> '';`,
		`CREATE INDEX IF NOT EXISTS idx_mcp_tokens_parent ON mcp_tokens(parent_token_id);`,
	}
	if err := s.execMigrationStatements("migrateMCPTokensTable", stmts); err != nil {
		return err
	}

	var token, tokenHash, status, createdAt string
	var rotatedAt, lastUsedAt sql.NullString
	err := s.db.QueryRow(
		`SELECT token, token_hash, status, created_at, rotated_at, last_used_at FROM mcp_config WHERE id = 1`,
	).Scan(&token, &tokenHash, &status, &createdAt, &rotatedAt, &lastUsedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read legacy mcp_config for migration: %w", err)
	}
	if strings.TrimSpace(token) == "" && strings.TrimSpace(tokenHash) == "" {
		return nil
	}

	var primaryCount int
	if err := s.db.QueryRow(`SELECT COUNT(1) FROM mcp_tokens WHERE is_primary = 1 OR id = ?`, PrimaryMCPTokenID).Scan(&primaryCount); err != nil {
		return fmt.Errorf("check primary mcp_tokens row: %w", err)
	}
	if primaryCount > 0 {
		return nil
	}

	if status != MCPTokenStatusActive && status != MCPTokenStatusDisabled {
		status = MCPTokenStatusActive
	}
	if strings.TrimSpace(createdAt) == "" {
		createdAt = time.Now().UTC().Format(time.RFC3339Nano)
	}
	_, err = s.db.Exec(
		`INSERT INTO mcp_tokens (
			id, name, parent_token_id, is_primary, token, token_hash, status,
			grant_mode, site_scope, allowed_group_ids_json, allowed_site_ids_json,
			control_scopes_json, plugin_scopes_json, allowed_roots_json,
			default_group_id, auto_bind_created_sites, expires_at,
			created_at, rotated_at, last_used_at
		) VALUES (?, ?, NULL, 1, ?, ?, ?, ?, ?, '[]', '[]', ?, '[]', '[]', '', 0, NULL, ?, ?, ?)`,
		PrimaryMCPTokenID,
		PrimaryMCPTokenName,
		token,
		tokenHash,
		status,
		MCPGrantModeSitePolicy,
		MCPSiteScopeAll,
		defaultPrimaryControlScopesJSON,
		createdAt,
		rotatedAt,
		lastUsedAt,
	)
	if err != nil {
		return fmt.Errorf("backfill primary mcp_tokens row from mcp_config: %w", err)
	}
	return nil
}

func upsertPrimaryMCPTokenTx(ctx context.Context, tx *sql.Tx, cfg MCPConfig) error {
	status := cfg.Status
	if status != MCPTokenStatusActive && status != MCPTokenStatusDisabled {
		status = MCPTokenStatusActive
	}
	createdAt := strings.TrimSpace(cfg.CreatedAt)
	if createdAt == "" {
		createdAt = time.Now().UTC().Format(time.RFC3339Nano)
	}
	_, err := tx.ExecContext(ctx,
		`INSERT INTO mcp_tokens (
			id, name, parent_token_id, is_primary, token, token_hash, status,
			grant_mode, site_scope, allowed_group_ids_json, allowed_site_ids_json,
			control_scopes_json, plugin_scopes_json, allowed_roots_json,
			default_group_id, auto_bind_created_sites, expires_at,
			created_at, rotated_at, last_used_at
		) VALUES (?, ?, NULL, 1, ?, ?, ?, ?, ?, '[]', '[]', ?, '[]', '[]', '', 0, NULL, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET
			is_primary = 1,
			token = excluded.token,
			token_hash = excluded.token_hash,
			status = excluded.status,
			rotated_at = excluded.rotated_at`,
		PrimaryMCPTokenID,
		PrimaryMCPTokenName,
		cfg.Token,
		cfg.TokenHash,
		status,
		MCPGrantModeSitePolicy,
		MCPSiteScopeAll,
		defaultPrimaryControlScopesJSON,
		createdAt,
		cfg.RotatedAt,
		cfg.LastUsedAt,
	)
	return err
}

func syncMCPConfigFromPrimaryTx(ctx context.Context, tx *sql.Tx, tok MCPToken) error {
	if !tok.IsPrimary && tok.ID != PrimaryMCPTokenID {
		return nil
	}
	_, err := tx.ExecContext(ctx,
		`INSERT INTO mcp_config (id, token, token_hash, status, created_at, rotated_at, last_used_at)
		 VALUES (1, ?, ?, ?, ?, ?, ?)
		 ON CONFLICT(id) DO UPDATE SET
		   token = excluded.token,
		   token_hash = excluded.token_hash,
		   status = excluded.status,
		   rotated_at = excluded.rotated_at,
		   last_used_at = COALESCE(excluded.last_used_at, mcp_config.last_used_at)`,
		tok.Token, tok.TokenHash, tok.Status, tok.CreatedAt, tok.RotatedAt, tok.LastUsedAt,
	)
	return err
}

const mcpTokenSelectColumns = `
	id, name, parent_token_id, is_primary, token, token_hash, status,
	grant_mode, site_scope, allowed_group_ids_json, allowed_site_ids_json,
	control_scopes_json, plugin_scopes_json, allowed_roots_json,
	default_group_id, auto_bind_created_sites, expires_at,
	created_at, rotated_at, last_used_at`

func (s *Store) getPrimaryMCPTokenWith(ctx context.Context, q sqlQuerier) (*MCPToken, error) {
	row := q.QueryRowContext(ctx,
		`SELECT `+mcpTokenSelectColumns+`
		 FROM mcp_tokens WHERE is_primary = 1 OR id = ?
		 ORDER BY is_primary DESC LIMIT 1`,
		PrimaryMCPTokenID,
	)
	return scanMCPToken(row)
}

func (s *Store) ListMCPTokens(ctx context.Context) ([]MCPToken, error) {
	rows, err := s.reader().QueryContext(ctx,
		`SELECT `+mcpTokenSelectColumns+`
		 FROM mcp_tokens
		 ORDER BY is_primary DESC, created_at ASC, id ASC`,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []MCPToken{}
	for rows.Next() {
		tok, scanErr := scanMCPToken(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		out = append(out, *tok)
	}
	return out, rows.Err()
}

func (s *Store) ListMCPSubTokens(ctx context.Context, parentID string) ([]MCPToken, error) {
	rows, err := s.reader().QueryContext(ctx,
		`SELECT `+mcpTokenSelectColumns+`
		 FROM mcp_tokens
		 WHERE parent_token_id = ?
		 ORDER BY created_at ASC, id ASC`,
		strings.TrimSpace(parentID),
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []MCPToken{}
	for rows.Next() {
		tok, scanErr := scanMCPToken(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		out = append(out, *tok)
	}
	return out, rows.Err()
}

func (s *Store) GetMCPToken(ctx context.Context, id string) (*MCPToken, error) {
	row := s.reader().QueryRowContext(ctx,
		`SELECT `+mcpTokenSelectColumns+` FROM mcp_tokens WHERE id = ?`,
		strings.TrimSpace(id),
	)
	return scanMCPToken(row)
}

func (s *Store) GetMCPTokenByHash(ctx context.Context, tokenHash string) (*MCPToken, error) {
	trimmed := strings.TrimSpace(tokenHash)
	if trimmed == "" {
		return nil, ErrNotFound
	}
	row := s.reader().QueryRowContext(ctx,
		`SELECT `+mcpTokenSelectColumns+` FROM mcp_tokens WHERE token_hash = ?`,
		trimmed,
	)
	return scanMCPToken(row)
}

func (s *Store) CreateMCPToken(ctx context.Context, tok MCPToken) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	var parentID any
	if tok.ParentTokenID != nil && strings.TrimSpace(*tok.ParentTokenID) != "" {
		parentID = strings.TrimSpace(*tok.ParentTokenID)
	}
	groupIDsJSON, _ := json.Marshal(nonNilStrings(tok.AllowedGroupIDs))
	siteIDsJSON, _ := json.Marshal(nonNilStrings(tok.AllowedSiteIDs))
	controlScopesJSON, _ := json.Marshal(nonNilStrings(tok.ControlScopes))
	pluginScopesJSON, _ := json.Marshal(nonNilStrings(tok.PluginScopes))
	rootsJSON, _ := json.Marshal(nonNilStrings(tok.AllowedRoots))

	_, err = tx.ExecContext(ctx,
		`INSERT INTO mcp_tokens (
			id, name, parent_token_id, is_primary, token, token_hash, status,
			grant_mode, site_scope, allowed_group_ids_json, allowed_site_ids_json,
			control_scopes_json, plugin_scopes_json, allowed_roots_json,
			default_group_id, auto_bind_created_sites, expires_at,
			created_at, rotated_at, last_used_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		tok.ID,
		tok.Name,
		parentID,
		boolToInt(tok.IsPrimary),
		tok.Token,
		tok.TokenHash,
		tok.Status,
		tok.GrantMode,
		tok.SiteScope,
		string(groupIDsJSON),
		string(siteIDsJSON),
		string(controlScopesJSON),
		string(pluginScopesJSON),
		string(rootsJSON),
		strings.TrimSpace(tok.DefaultGroupID),
		boolToInt(tok.AutoBindCreatedSites),
		tok.ExpiresAt,
		tok.CreatedAt,
		tok.RotatedAt,
		tok.LastUsedAt,
	)
	if err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "unique constraint") {
			return fmt.Errorf("%w: %w", ErrConflict, err)
		}
		return err
	}
	if err := syncMCPConfigFromPrimaryTx(ctx, tx, tok); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) UpdateMCPToken(ctx context.Context, tok MCPToken) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	groupIDsJSON, _ := json.Marshal(nonNilStrings(tok.AllowedGroupIDs))
	siteIDsJSON, _ := json.Marshal(nonNilStrings(tok.AllowedSiteIDs))
	controlScopesJSON, _ := json.Marshal(nonNilStrings(tok.ControlScopes))
	pluginScopesJSON, _ := json.Marshal(nonNilStrings(tok.PluginScopes))
	rootsJSON, _ := json.Marshal(nonNilStrings(tok.AllowedRoots))

	res, err := tx.ExecContext(ctx,
		`UPDATE mcp_tokens SET
			name = ?,
			status = ?,
			grant_mode = ?,
			site_scope = ?,
			allowed_group_ids_json = ?,
			allowed_site_ids_json = ?,
			control_scopes_json = ?,
			plugin_scopes_json = ?,
			allowed_roots_json = ?,
			default_group_id = ?,
			auto_bind_created_sites = ?,
			expires_at = ?
		 WHERE id = ?`,
		tok.Name,
		tok.Status,
		tok.GrantMode,
		tok.SiteScope,
		string(groupIDsJSON),
		string(siteIDsJSON),
		string(controlScopesJSON),
		string(pluginScopesJSON),
		string(rootsJSON),
		strings.TrimSpace(tok.DefaultGroupID),
		boolToInt(tok.AutoBindCreatedSites),
		tok.ExpiresAt,
		tok.ID,
	)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	if tok.IsPrimary || tok.ID == PrimaryMCPTokenID {
		if _, err := tx.ExecContext(ctx, `UPDATE mcp_config SET status = ? WHERE id = 1`, tok.Status); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) RotateMCPTokenSecret(ctx context.Context, id, newToken, newTokenHash, rotatedAt string) (*MCPToken, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	existing, err := scanMCPToken(tx.QueryRowContext(ctx,
		`SELECT `+mcpTokenSelectColumns+` FROM mcp_tokens WHERE id = ?`,
		strings.TrimSpace(id),
	))
	if err != nil {
		return nil, err
	}

	if _, err := tx.ExecContext(ctx,
		`UPDATE mcp_tokens SET token = ?, token_hash = ?, rotated_at = ? WHERE id = ?`,
		newToken, newTokenHash, rotatedAt, existing.ID,
	); err != nil {
		return nil, err
	}

	existing.Token = newToken
	existing.TokenHash = newTokenHash
	existing.RotatedAt = &rotatedAt
	if err := syncMCPConfigFromPrimaryTx(ctx, tx, *existing); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return s.GetMCPToken(ctx, existing.ID)
}

func (s *Store) SetMCPTokenStatus(ctx context.Context, id, status string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	existing, err := scanMCPToken(tx.QueryRowContext(ctx,
		`SELECT `+mcpTokenSelectColumns+` FROM mcp_tokens WHERE id = ?`,
		strings.TrimSpace(id),
	))
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE mcp_tokens SET status = ? WHERE id = ?`, status, existing.ID); err != nil {
		return err
	}
	if existing.IsPrimary || existing.ID == PrimaryMCPTokenID {
		if _, err := tx.ExecContext(ctx, `UPDATE mcp_config SET status = ? WHERE id = 1`, status); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) AppendMCPTokenAllowedSite(ctx context.Context, tokenID, siteID string) error {
	siteID = strings.TrimSpace(siteID)
	if siteID == "" {
		return nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	var raw string
	err = tx.QueryRowContext(ctx,
		`SELECT allowed_site_ids_json FROM mcp_tokens WHERE id = ?`,
		strings.TrimSpace(tokenID),
	).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}

	var ids []string
	if strings.TrimSpace(raw) != "" {
		if err := json.Unmarshal([]byte(raw), &ids); err != nil {
			return fmt.Errorf("invalid mcp_tokens allowed_site_ids_json for %s: %w", tokenID, err)
		}
	}
	if !slices.Contains(ids, siteID) {
		ids = append(ids, siteID)
		encoded, _ := json.Marshal(nonNilStrings(ids))
		if _, err := tx.ExecContext(ctx,
			`UPDATE mcp_tokens SET allowed_site_ids_json = ? WHERE id = ?`,
			string(encoded), strings.TrimSpace(tokenID),
		); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) TouchMCPTokenLastUsed(ctx context.Context, id string) error {
	trimmed := strings.TrimSpace(id)
	if trimmed == "" {
		return nil
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	res, err := s.db.ExecContext(ctx, `UPDATE mcp_tokens SET last_used_at = ? WHERE id = ?`, now, trimmed)
	if err != nil {
		return err
	}
	if trimmed == PrimaryMCPTokenID {
		_, _ = s.db.ExecContext(ctx, `UPDATE mcp_config SET last_used_at = ? WHERE id = 1`, now)
		return nil
	}
	if n, _ := res.RowsAffected(); n > 0 {
		var isPrimary int
		if err := s.reader().QueryRowContext(ctx, `SELECT is_primary FROM mcp_tokens WHERE id = ?`, trimmed).Scan(&isPrimary); err == nil && isPrimary == 1 {
			_, _ = s.db.ExecContext(ctx, `UPDATE mcp_config SET last_used_at = ? WHERE id = 1`, now)
		}
	}
	return nil
}

func (s *Store) DeleteMCPToken(ctx context.Context, id string) error {
	trimmed := strings.TrimSpace(id)
	if trimmed == "" {
		return ErrNotFound
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	var isPrimary int
	err = tx.QueryRowContext(ctx, `SELECT is_primary FROM mcp_tokens WHERE id = ?`, trimmed).Scan(&isPrimary)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM mcp_tokens WHERE parent_token_id = ?`, trimmed); err != nil {
		return err
	}
	res, err := tx.ExecContext(ctx, `DELETE FROM mcp_tokens WHERE id = ?`, trimmed)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	if isPrimary == 1 || trimmed == PrimaryMCPTokenID {
		if _, err := tx.ExecContext(ctx, `DELETE FROM mcp_config WHERE id = 1`); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func scanMCPToken(sc rowScanner) (*MCPToken, error) {
	var tok MCPToken
	var parentID, expiresAt, rotatedAt, lastUsedAt sql.NullString
	var isPrimary, autoBind int
	var groupIDsJSON, siteIDsJSON, controlScopesJSON, pluginScopesJSON, rootsJSON string

	err := sc.Scan(
		&tok.ID,
		&tok.Name,
		&parentID,
		&isPrimary,
		&tok.Token,
		&tok.TokenHash,
		&tok.Status,
		&tok.GrantMode,
		&tok.SiteScope,
		&groupIDsJSON,
		&siteIDsJSON,
		&controlScopesJSON,
		&pluginScopesJSON,
		&rootsJSON,
		&tok.DefaultGroupID,
		&autoBind,
		&expiresAt,
		&tok.CreatedAt,
		&rotatedAt,
		&lastUsedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	tok.IsPrimary = isPrimary != 0
	tok.AutoBindCreatedSites = autoBind != 0
	if parentID.Valid && strings.TrimSpace(parentID.String) != "" {
		v := strings.TrimSpace(parentID.String)
		tok.ParentTokenID = &v
	}
	if expiresAt.Valid && strings.TrimSpace(expiresAt.String) != "" {
		v := strings.TrimSpace(expiresAt.String)
		tok.ExpiresAt = &v
	}
	if rotatedAt.Valid && strings.TrimSpace(rotatedAt.String) != "" {
		v := strings.TrimSpace(rotatedAt.String)
		tok.RotatedAt = &v
	}
	if lastUsedAt.Valid && strings.TrimSpace(lastUsedAt.String) != "" {
		v := strings.TrimSpace(lastUsedAt.String)
		tok.LastUsedAt = &v
	}

	decodeArr := func(raw, col string) ([]string, error) {
		var out []string
		if err := json.Unmarshal([]byte(raw), &out); err != nil {
			return nil, fmt.Errorf("invalid mcp_tokens %s for token %s: %w", col, tok.ID, err)
		}
		if out == nil {
			return nil, fmt.Errorf("invalid mcp_tokens %s for token %s: expected JSON array", col, tok.ID)
		}
		return out, nil
	}
	if tok.AllowedGroupIDs, err = decodeArr(groupIDsJSON, "allowed_group_ids_json"); err != nil {
		return nil, err
	}
	if tok.AllowedSiteIDs, err = decodeArr(siteIDsJSON, "allowed_site_ids_json"); err != nil {
		return nil, err
	}
	if tok.ControlScopes, err = decodeArr(controlScopesJSON, "control_scopes_json"); err != nil {
		return nil, err
	}
	if tok.PluginScopes, err = decodeArr(pluginScopesJSON, "plugin_scopes_json"); err != nil {
		return nil, err
	}
	if tok.AllowedRoots, err = decodeArr(rootsJSON, "allowed_roots_json"); err != nil {
		return nil, err
	}
	return &tok, nil
}
