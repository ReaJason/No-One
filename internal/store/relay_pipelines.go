package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"noone/internal/comm/relay"
	"noone/internal/sqlitedb"
)

func marshalRelayPipelineSpecJSON(p relay.PipelineSpec) (string, error) {
	stored := p.WithHash()
	stored.SiteCount = 0
	raw, err := json.Marshal(stored)
	if err != nil {
		return "", fmt.Errorf("marshal relay pipeline %q: %w", stored.ID, err)
	}
	return string(raw), nil
}

func decodeRelayPipelineRow(
	id, name, description string,
	version, isBuiltin int,
	specHash, specJSON, createdAt, updatedAt string,
	siteCount int,
) relay.PipelineSpec {
	var p relay.PipelineSpec
	if trimmed := strings.TrimSpace(specJSON); trimmed != "" {
		_ = json.Unmarshal([]byte(trimmed), &p)
	}
	p.ID = id
	p.Name = name
	p.Description = description
	p.Version = version
	p.IsBuiltin = isBuiltin != 0
	p.SpecHash = specHash
	p.CreatedAt = createdAt
	p.UpdatedAt = updatedAt
	p.SiteCount = siteCount
	return p.Normalized()
}

func scanRelayPipeline(sc rowScanner) (*relay.PipelineSpec, error) {
	var (
		id, name, description string
		version, isBuiltin    int
		specHash, specJSON    string
		createdAt, updatedAt  string
		siteCount             int
	)
	err := sc.Scan(
		&id, &name, &description, &version, &isBuiltin,
		&specHash, &specJSON, &createdAt, &updatedAt, &siteCount,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	p := decodeRelayPipelineRow(id, name, description, version, isBuiltin, specHash, specJSON, createdAt, updatedAt, siteCount)
	return &p, nil
}

func (s *Store) SeedBuiltinRelayPipelines(ctx context.Context, pipelines []relay.PipelineSpec) error {
	if len(pipelines) == 0 {
		return nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	now := time.Now().UTC().Format(time.RFC3339Nano)
	for _, raw := range pipelines {
		p := raw.WithHash()
		p.IsBuiltin = true
		if err := p.Validate(); err != nil {
			return err
		}

		var existingCreatedAt string
		err := tx.QueryRowContext(ctx, `SELECT created_at FROM relay_pipelines WHERE id = ?`, p.ID).Scan(&existingCreatedAt)
		switch {
		case err == nil:
			p.CreatedAt = existingCreatedAt
			p.UpdatedAt = now
			specJSON, merr := marshalRelayPipelineSpecJSON(p)
			if merr != nil {
				return merr
			}
			if _, updErr := tx.ExecContext(ctx,
				`UPDATE relay_pipelines
				 SET name = ?, description = ?, version = ?, is_builtin = 1, spec_hash = ?, spec_json = ?, updated_at = ?
				 WHERE id = ?`,
				p.Name, p.Description, p.Version, p.SpecHash, specJSON, p.UpdatedAt, p.ID,
			); updErr != nil {
				return updErr
			}
		case errors.Is(err, sql.ErrNoRows):
			if strings.TrimSpace(p.CreatedAt) == "" {
				p.CreatedAt = now
			}
			p.UpdatedAt = now
			specJSON, merr := marshalRelayPipelineSpecJSON(p)
			if merr != nil {
				return merr
			}
			if _, insErr := tx.ExecContext(ctx,
				`INSERT INTO relay_pipelines (id, name, description, version, is_builtin, spec_hash, spec_json, created_at, updated_at)
				 VALUES (?, ?, ?, ?, 1, ?, ?, ?, ?)`,
				p.ID, p.Name, p.Description, p.Version, p.SpecHash, specJSON, p.CreatedAt, p.UpdatedAt,
			); insErr != nil {
				return insErr
			}
		default:
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) ListRelayPipelines(ctx context.Context) ([]relay.PipelineSpec, error) {
	rows, err := s.reader().QueryContext(ctx,
		`SELECT rp.id, rp.name, rp.description, rp.version, rp.is_builtin, rp.spec_hash, rp.spec_json, rp.created_at, rp.updated_at,
		        (SELECT COUNT(1) FROM sites s WHERE s.relay_pipeline_id = rp.id) AS site_count
		 FROM relay_pipelines rp
		 ORDER BY rp.is_builtin DESC, LOWER(rp.name) ASC, rp.id ASC`,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []relay.PipelineSpec{}
	for rows.Next() {
		p, scanErr := scanRelayPipeline(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		out = append(out, *p)
	}
	return out, rows.Err()
}

func (s *Store) GetRelayPipeline(ctx context.Context, id string) (*relay.PipelineSpec, error) {
	row := s.reader().QueryRowContext(ctx,
		`SELECT rp.id, rp.name, rp.description, rp.version, rp.is_builtin, rp.spec_hash, rp.spec_json, rp.created_at, rp.updated_at,
		        (SELECT COUNT(1) FROM sites s WHERE s.relay_pipeline_id = rp.id) AS site_count
		 FROM relay_pipelines rp
		 WHERE rp.id = ?`,
		strings.TrimSpace(id),
	)
	return scanRelayPipeline(row)
}

func (s *Store) FindRelayPipelineByHash(ctx context.Context, specHash string) (*relay.PipelineSpec, error) {
	trimmed := strings.ToLower(strings.TrimSpace(specHash))
	if trimmed == "" {
		return nil, ErrNotFound
	}
	row := s.reader().QueryRowContext(ctx,
		`SELECT rp.id, rp.name, rp.description, rp.version, rp.is_builtin, rp.spec_hash, rp.spec_json, rp.created_at, rp.updated_at,
		        (SELECT COUNT(1) FROM sites s WHERE s.relay_pipeline_id = rp.id) AS site_count
		 FROM relay_pipelines rp
		 WHERE LOWER(rp.spec_hash) = ?
		 ORDER BY rp.is_builtin DESC, rp.created_at ASC, rp.id ASC
		 LIMIT 1`,
		trimmed,
	)
	return scanRelayPipeline(row)
}

func (s *Store) CreateRelayPipeline(ctx context.Context, p relay.PipelineSpec) (*relay.PipelineSpec, error) {
	norm := p.WithHash()
	if err := norm.Validate(); err != nil {
		return nil, err
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	if strings.TrimSpace(norm.CreatedAt) == "" {
		norm.CreatedAt = now
	}
	if strings.TrimSpace(norm.UpdatedAt) == "" {
		norm.UpdatedAt = norm.CreatedAt
	}
	norm.SiteCount = 0
	specJSON, err := marshalRelayPipelineSpecJSON(norm)
	if err != nil {
		return nil, err
	}
	_, err = s.db.ExecContext(ctx,
		`INSERT INTO relay_pipelines (id, name, description, version, is_builtin, spec_hash, spec_json, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		norm.ID, norm.Name, norm.Description, norm.Version, boolToInt(norm.IsBuiltin), norm.SpecHash, specJSON, norm.CreatedAt, norm.UpdatedAt,
	)
	if err != nil {
		if sqlitedb.IsUniqueConstraint(err) {
			return nil, fmt.Errorf("%w: %w", ErrConflict, err)
		}
		return nil, err
	}
	return &norm, nil
}

func (s *Store) UpdateRelayPipeline(ctx context.Context, p relay.PipelineSpec) (*relay.PipelineSpec, error) {
	norm := p.WithHash()
	norm.IsBuiltin = false
	if err := norm.Validate(); err != nil {
		return nil, err
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	var (
		isBuiltin int
		createdAt string
	)
	if err := tx.QueryRowContext(ctx, `SELECT is_builtin, created_at FROM relay_pipelines WHERE id = ?`, norm.ID).Scan(&isBuiltin, &createdAt); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	if isBuiltin != 0 {
		return nil, ErrBuiltinRelayPipeline
	}

	norm.CreatedAt = createdAt
	norm.UpdatedAt = time.Now().UTC().Format(time.RFC3339Nano)
	specJSON, err := marshalRelayPipelineSpecJSON(norm)
	if err != nil {
		return nil, err
	}
	res, err := tx.ExecContext(ctx,
		`UPDATE relay_pipelines
		 SET name = ?, description = ?, version = ?, spec_hash = ?, spec_json = ?, updated_at = ?
		 WHERE id = ? AND is_builtin = 0`,
		norm.Name, norm.Description, norm.Version, norm.SpecHash, specJSON, norm.UpdatedAt, norm.ID,
	)
	if err != nil {
		if sqlitedb.IsUniqueConstraint(err) {
			return nil, fmt.Errorf("%w: %w", ErrConflict, err)
		}
		return nil, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil, ErrNotFound
	}
	var siteCount int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(1) FROM sites WHERE relay_pipeline_id = ?`, norm.ID).Scan(&siteCount); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	norm.SiteCount = siteCount
	return &norm, nil
}

func (s *Store) DeleteRelayPipeline(ctx context.Context, id string) error {
	trimmed := strings.TrimSpace(id)
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	var isBuiltin int
	if err := tx.QueryRowContext(ctx, `SELECT is_builtin FROM relay_pipelines WHERE id = ?`, trimmed).Scan(&isBuiltin); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		return err
	}
	if isBuiltin != 0 {
		return ErrBuiltinRelayPipeline
	}

	var count int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(1) FROM sites WHERE relay_pipeline_id = ?`, trimmed).Scan(&count); err != nil {
		return err
	}
	if count > 0 {
		return fmt.Errorf("%w: %s is referenced by %d site(s)", ErrRelayPipelineInUse, trimmed, count)
	}

	res, err := tx.ExecContext(ctx, `DELETE FROM relay_pipelines WHERE id = ? AND is_builtin = 0`, trimmed)
	if err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "foreign key") {
			return fmt.Errorf("%w: %w", ErrRelayPipelineInUse, err)
		}
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return tx.Commit()
}

func (s *Store) ListSiteIDsByRelayPipeline(ctx context.Context, pipelineID string) ([]string, error) {
	rows, err := s.reader().QueryContext(ctx,
		`SELECT id FROM sites WHERE relay_pipeline_id = ? ORDER BY created_at ASC, id ASC`,
		strings.TrimSpace(pipelineID),
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	ids := []string{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}
