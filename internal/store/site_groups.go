package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
)

func listSiteGroups(ctx context.Context, q sqlQuerier) ([]SiteGroup, error) {
	rows, err := q.QueryContext(ctx,
		`SELECT id, name, parent_id, sort_order, is_default, created_at
		 FROM site_groups
		 ORDER BY is_default DESC, sort_order ASC, LOWER(name) ASC, created_at ASC, id ASC`,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []SiteGroup{}
	for rows.Next() {
		g, err := scanSiteGroup(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *g)
	}
	return out, rows.Err()
}

func getSiteGroup(ctx context.Context, q sqlQuerier, id string) (*SiteGroup, error) {
	row := q.QueryRowContext(ctx,
		`SELECT id, name, parent_id, sort_order, is_default, created_at
		 FROM site_groups WHERE id = ?`, id,
	)
	return scanSiteGroup(row)
}

func (s *Store) ListSiteGroups(ctx context.Context) ([]SiteGroup, error) {
	return listSiteGroups(ctx, s.reader())
}

func (s *Store) GetSiteGroup(ctx context.Context, id string) (*SiteGroup, error) {
	return getSiteGroup(ctx, s.reader(), id)
}

type SiteGroupTx struct {
	tx *sql.Tx
}

func (t *SiteGroupTx) List(ctx context.Context) ([]SiteGroup, error) {
	return listSiteGroups(ctx, t.tx)
}

func (t *SiteGroupTx) Get(ctx context.Context, id string) (*SiteGroup, error) {
	return getSiteGroup(ctx, t.tx, id)
}

func (t *SiteGroupTx) Create(ctx context.Context, g SiteGroup) error {
	_, err := t.tx.ExecContext(ctx,
		`INSERT INTO site_groups (id, name, parent_id, sort_order, is_default, created_at)
		 VALUES (?, ?, ?, ?, ?, ?)`,
		g.ID, g.Name, g.ParentID, g.SortOrder, boolToInt(g.IsDefault), g.CreatedAt,
	)
	return err
}

func (t *SiteGroupTx) Update(ctx context.Context, g SiteGroup) error {
	res, err := t.tx.ExecContext(ctx,
		`UPDATE site_groups SET name = ?, parent_id = ?, sort_order = ?
		 WHERE id = ? AND is_default = 0`,
		g.Name, g.ParentID, g.SortOrder, g.ID,
	)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) WithSiteGroupTx(ctx context.Context, fn func(tx *SiteGroupTx) error) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if err := fn(&SiteGroupTx{tx: tx}); err != nil {
		return err
	}
	return tx.Commit()
}

// DeleteSiteGroupCascade atomically deletes a non-default group and all descendant subgroups,
// moving all sites in that subtree back to the Default group so no sites are lost.
func (s *Store) DeleteSiteGroupCascade(ctx context.Context, id string) ([]string, int64, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, 0, err
	}
	defer func() { _ = tx.Rollback() }()

	var isDef int
	err = tx.QueryRowContext(ctx, `SELECT is_default FROM site_groups WHERE id = ?`, id).Scan(&isDef)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, 0, ErrNotFound
	}
	if err != nil {
		return nil, 0, err
	}
	if isDef != 0 || id == DefaultGroupID {
		return nil, 0, errors.New("cannot delete default group")
	}

	rows, err := tx.QueryContext(ctx, `
		WITH RECURSIVE subtree(id) AS (
			SELECT id FROM site_groups WHERE id = ?
			UNION ALL
			SELECT g.id FROM site_groups g JOIN subtree s ON g.parent_id = s.id
		)
		SELECT id FROM subtree
	`, id)
	if err != nil {
		return nil, 0, err
	}
	defer func() { _ = rows.Close() }()
	deletedIDs := []string{}
	for rows.Next() {
		var gid string
		if err := rows.Scan(&gid); err != nil {
			return nil, 0, err
		}
		deletedIDs = append(deletedIDs, gid)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	if err := rows.Close(); err != nil {
		return nil, 0, err
	}

	moveRes, err := tx.ExecContext(ctx, `
		WITH RECURSIVE subtree(id) AS (
			SELECT id FROM site_groups WHERE id = ?
			UNION ALL
			SELECT g.id FROM site_groups g JOIN subtree s ON g.parent_id = s.id
		)
		UPDATE sites SET group_id = ? WHERE group_id IN (SELECT id FROM subtree)
	`, id, DefaultGroupID)
	if err != nil {
		return nil, 0, err
	}
	movedSites, _ := moveRes.RowsAffected()

	if _, err := tx.ExecContext(ctx, `DELETE FROM site_groups WHERE id = ?`, id); err != nil {
		return nil, 0, err
	}
	if err := tx.Commit(); err != nil {
		return nil, 0, err
	}
	return deletedIDs, movedSites, nil
}

func (s *Store) GetAllGroupSiteCounts(ctx context.Context) (map[string]int, error) {
	rows, err := s.reader().QueryContext(ctx, `SELECT group_id, COUNT(*) FROM sites GROUP BY group_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[string]int)
	for rows.Next() {
		var gid string
		var cnt int
		if err := rows.Scan(&gid, &cnt); err != nil {
			return nil, err
		}
		out[gid] = cnt
	}
	return out, rows.Err()
}

func scanSiteGroup(sc rowScanner) (*SiteGroup, error) {
	var g SiteGroup
	var parent sql.NullString
	var isDef int
	err := sc.Scan(&g.ID, &g.Name, &parent, &g.SortOrder, &isDef, &g.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if parent.Valid && strings.TrimSpace(parent.String) != "" {
		v := parent.String
		g.ParentID = &v
	}
	g.IsDefault = isDef != 0
	return &g, nil
}

// ==================== Sites ====================
