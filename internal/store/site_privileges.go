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

type SitePrivilege struct {
	SiteID           string `json:"site_id"`
	Status           string `json:"status"`
	Identity         string `json:"identity"`
	Scope            string `json:"scope"`
	Technique        string `json:"technique"`
	ChainID          string `json:"chain_id"`
	ExecutorKind     string `json:"executor_kind"`
	BootInstanceID   string `json:"boot_instance_id"`
	CapabilityID     string `json:"capability_id"`
	IdleExpiresAt    int64  `json:"idle_expires_at"`
	LastErrorCode    string `json:"last_error_code,omitempty"`
	LastErrorMessage string `json:"last_error_message,omitempty"`
	UpdatedAt        string `json:"updated_at"`
}

type SitePrivilegePreferences struct {
	SiteID          string   `json:"site_id"`
	CommandIdentity string   `json:"command_identity"`
	SelectedChains  []string `json:"selected_chains"`
	AllowFileDrop   bool     `json:"allow_file_drop"`
	UpdatedAt       string   `json:"updated_at"`
}

func (s *Store) GetSitePrivilege(ctx context.Context, siteID string) (*SitePrivilege, error) {
	row := s.reader().QueryRowContext(ctx,
		`SELECT site_id, status, identity, scope, technique, executor_kind, boot_instance_id,
		        capability_id, idle_expires_at, last_error_code, last_error_message, chain_id, updated_at
		 FROM site_privileges WHERE site_id = ?`, siteID)
	var item SitePrivilege
	if err := row.Scan(
		&item.SiteID, &item.Status, &item.Identity, &item.Scope, &item.Technique,
		&item.ExecutorKind, &item.BootInstanceID, &item.CapabilityID, &item.IdleExpiresAt,
		&item.LastErrorCode, &item.LastErrorMessage, &item.ChainID, &item.UpdatedAt,
	); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	return &item, nil
}

func (s *Store) UpsertSitePrivilege(ctx context.Context, item SitePrivilege) (*SitePrivilege, error) {
	if strings.TrimSpace(item.SiteID) == "" {
		return nil, fmt.Errorf("site privilege site_id is required")
	}
	if strings.TrimSpace(item.UpdatedAt) == "" {
		item.UpdatedAt = time.Now().UTC().Format(time.RFC3339Nano)
	}
	item.UpdatedAt = normalizeSQLiteTimestamp(item.UpdatedAt)
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO site_privileges
		 (site_id, status, identity, scope, technique, executor_kind, boot_instance_id,
		  capability_id, idle_expires_at, last_error_code, last_error_message, chain_id, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		 ON CONFLICT(site_id) DO UPDATE SET
		  status = excluded.status,
		  identity = excluded.identity,
		  scope = excluded.scope,
		  technique = excluded.technique,
		  executor_kind = excluded.executor_kind,
		  boot_instance_id = excluded.boot_instance_id,
		  capability_id = excluded.capability_id,
		  idle_expires_at = excluded.idle_expires_at,
		  last_error_code = excluded.last_error_code,
		  last_error_message = excluded.last_error_message,
		  chain_id = excluded.chain_id,
		  updated_at = excluded.updated_at`,
		item.SiteID, item.Status, item.Identity, item.Scope, item.Technique,
		item.ExecutorKind, item.BootInstanceID, item.CapabilityID, item.IdleExpiresAt,
		item.LastErrorCode, item.LastErrorMessage, item.ChainID, item.UpdatedAt,
	)
	if err != nil {
		return nil, err
	}
	return &item, nil
}

func (s *Store) DeleteSitePrivilege(ctx context.Context, siteID string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM site_privileges WHERE site_id = ?`, siteID)
	return err
}

func (s *Store) ListSitePrivileges(ctx context.Context) ([]SitePrivilege, error) {
	rows, err := s.reader().QueryContext(ctx,
		`SELECT site_id, status, identity, scope, technique, executor_kind, boot_instance_id,
		        capability_id, idle_expires_at, last_error_code, last_error_message, chain_id, updated_at
		 FROM site_privileges ORDER BY site_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []SitePrivilege{}
	for rows.Next() {
		var item SitePrivilege
		if err := rows.Scan(
			&item.SiteID, &item.Status, &item.Identity, &item.Scope, &item.Technique,
			&item.ExecutorKind, &item.BootInstanceID, &item.CapabilityID, &item.IdleExpiresAt,
			&item.LastErrorCode, &item.LastErrorMessage, &item.ChainID, &item.UpdatedAt,
		); err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return items, nil
}

func (s *Store) GetSitePrivilegePreferences(ctx context.Context, siteID string) (*SitePrivilegePreferences, error) {
	row := s.reader().QueryRowContext(ctx,
		`SELECT site_id, command_identity, selected_chains_json, allow_file_drop, updated_at
		 FROM site_privilege_preferences WHERE site_id = ?`, siteID)
	var item SitePrivilegePreferences
	var chainsJSON string
	var allowFileDrop int
	if err := row.Scan(
		&item.SiteID, &item.CommandIdentity, &chainsJSON, &allowFileDrop, &item.UpdatedAt,
	); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	if err := json.Unmarshal([]byte(chainsJSON), &item.SelectedChains); err != nil {
		return nil, fmt.Errorf("decode site privilege selected chains for %s: %w", siteID, err)
	}
	if item.SelectedChains == nil {
		item.SelectedChains = []string{}
	}
	item.AllowFileDrop = allowFileDrop != 0
	return &item, nil
}

func (s *Store) UpsertSitePrivilegePreferences(ctx context.Context, item SitePrivilegePreferences) (*SitePrivilegePreferences, error) {
	if strings.TrimSpace(item.SiteID) == "" {
		return nil, fmt.Errorf("site privilege preferences site_id is required")
	}
	if item.SelectedChains == nil {
		item.SelectedChains = []string{}
	}
	chainsJSON, err := json.Marshal(item.SelectedChains)
	if err != nil {
		return nil, fmt.Errorf("encode site privilege selected chains: %w", err)
	}
	if strings.TrimSpace(item.UpdatedAt) == "" {
		item.UpdatedAt = time.Now().UTC().Format(time.RFC3339Nano)
	}
	item.UpdatedAt = normalizeSQLiteTimestamp(item.UpdatedAt)
	allowFileDrop := 0
	if item.AllowFileDrop {
		allowFileDrop = 1
	}
	_, err = s.db.ExecContext(ctx,
		`INSERT INTO site_privilege_preferences
		 (site_id, command_identity, selected_chains_json, allow_file_drop, updated_at)
		 VALUES (?, ?, ?, ?, ?)
		 ON CONFLICT(site_id) DO UPDATE SET
		  command_identity = excluded.command_identity,
		  selected_chains_json = excluded.selected_chains_json,
		  allow_file_drop = excluded.allow_file_drop,
		  updated_at = excluded.updated_at`,
		item.SiteID, item.CommandIdentity, string(chainsJSON), allowFileDrop, item.UpdatedAt,
	)
	if err != nil {
		return nil, err
	}
	return &item, nil
}
