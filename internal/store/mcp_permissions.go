package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

func (s *Store) GetMCPConfig(ctx context.Context) (*MCPConfig, error) {
	row := s.reader().QueryRowContext(ctx,
		`SELECT token, token_hash, status, created_at, rotated_at, last_used_at FROM mcp_config WHERE id = 1`)
	var cfg MCPConfig
	var rotated, lastUsed sql.NullString
	err := row.Scan(&cfg.Token, &cfg.TokenHash, &cfg.Status, &cfg.CreatedAt, &rotated, &lastUsed)
	if errors.Is(err, sql.ErrNoRows) {
		return &MCPConfig{
			Configured: false,
			Status:     "disabled",
		}, nil
	}
	if err != nil {
		return nil, err
	}
	cfg.Configured = strings.TrimSpace(cfg.Token) != "" || strings.TrimSpace(cfg.TokenHash) != ""
	if rotated.Valid {
		v := rotated.String
		cfg.RotatedAt = &v
	}
	if lastUsed.Valid {
		v := lastUsed.String
		cfg.LastUsedAt = &v
	}
	return &cfg, nil
}

func (s *Store) UpsertMCPConfig(ctx context.Context, cfg MCPConfig) error {
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO mcp_config (id, token, token_hash, status, created_at, rotated_at, last_used_at)
		 VALUES (1, ?, ?, ?, ?, ?, ?)
		 ON CONFLICT(id) DO UPDATE SET
		   token = excluded.token,
		   token_hash = excluded.token_hash,
		   status = excluded.status,
		   rotated_at = excluded.rotated_at`,
		cfg.Token, cfg.TokenHash, cfg.Status, cfg.CreatedAt, cfg.RotatedAt, cfg.LastUsedAt,
	)
	return err
}

func (s *Store) SetMCPConfigStatus(ctx context.Context, status string) error {
	res, err := s.db.ExecContext(ctx,
		`UPDATE mcp_config SET status = ? WHERE id = 1 AND (token <> '' OR token_hash <> '')`, status)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) TouchMCPConfigLastUsed(ctx context.Context) error {
	now := time.Now().UTC().Format(time.RFC3339Nano)
	_, err := s.db.ExecContext(ctx, `UPDATE mcp_config SET last_used_at = ? WHERE id = 1`, now)
	return err
}

func (s *Store) GetMCPSitePermission(ctx context.Context, siteID string) (*MCPSitePermission, error) {
	row := s.reader().QueryRowContext(ctx,
		`SELECT site_id, scopes_json, allowed_roots_json, expires_at, updated_at
		 FROM mcp_site_permissions WHERE site_id = ?`, siteID)
	return scanMCPSitePermission(row)
}

func (s *Store) ListMCPSitePermissions(ctx context.Context) ([]MCPSitePermission, error) {
	rows, err := s.reader().QueryContext(ctx,
		`SELECT site_id, scopes_json, allowed_roots_json, expires_at, updated_at
		 FROM mcp_site_permissions ORDER BY site_id ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []MCPSitePermission{}
	for rows.Next() {
		p, err := scanMCPSitePermission(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *p)
	}
	return out, rows.Err()
}

func (s *Store) UpsertMCPSitePermission(ctx context.Context, perm MCPSitePermission) error {
	scopesJSON, _ := json.Marshal(nonNilStrings(perm.Scopes))
	rootsJSON, _ := json.Marshal(nonNilStrings(perm.AllowedRoots))
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO mcp_site_permissions (site_id, scopes_json, allowed_roots_json, expires_at, updated_at)
		 VALUES (?, ?, ?, ?, ?)
		 ON CONFLICT(site_id) DO UPDATE SET
		   scopes_json = excluded.scopes_json,
		   allowed_roots_json = excluded.allowed_roots_json,
		   expires_at = excluded.expires_at,
		   updated_at = excluded.updated_at`,
		perm.SiteID, string(scopesJSON), string(rootsJSON), perm.ExpiresAt, perm.UpdatedAt,
	)
	return err
}

func (s *Store) DeleteMCPSitePermission(ctx context.Context, siteID string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM mcp_site_permissions WHERE site_id = ?`, siteID)
	return err
}

func scanMCPSitePermission(sc rowScanner) (*MCPSitePermission, error) {
	var p MCPSitePermission
	var scopesJSON, rootsJSON string
	var exp sql.NullString
	err := sc.Scan(&p.SiteID, &scopesJSON, &rootsJSON, &exp, &p.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal([]byte(scopesJSON), &p.Scopes); err != nil {
		return nil, fmt.Errorf("invalid mcp_site_permissions scopes_json for site %s: %w", p.SiteID, err)
	}
	if p.Scopes == nil {
		return nil, fmt.Errorf("invalid mcp_site_permissions scopes_json for site %s: expected JSON array", p.SiteID)
	}
	if err := json.Unmarshal([]byte(rootsJSON), &p.AllowedRoots); err != nil {
		return nil, fmt.Errorf("invalid mcp_site_permissions allowed_roots_json for site %s: %w", p.SiteID, err)
	}
	if p.AllowedRoots == nil {
		return nil, fmt.Errorf("invalid mcp_site_permissions allowed_roots_json for site %s: expected JSON array", p.SiteID)
	}
	if exp.Valid {
		v := exp.String
		p.ExpiresAt = &v
	}
	return &p, nil
}

// ==================== Activity Log ====================
