package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
)

// historyTableSpec describes an allowlisted history table using compile-time
// package-private identifiers so SQL table names, timestamp columns, and status
// predicates are never derived from caller-supplied input.
type historyTableSpec struct {
	table                  string
	orderColumn            string
	siteScoped             bool
	statusFilterClause     string
	responseErrEntryPrefix string
}

var (
	historySpecCmdExec = historyTableSpec{
		table:       "cmd_exec_history",
		orderColumn: "created_at",
		siteScoped:  true,
	}
	historySpecDatabaseQuery = historyTableSpec{
		table:       "database_query_history",
		orderColumn: "executed_at",
		siteScoped:  true,
	}
	historySpecDotNetContainer = historyTableSpec{
		table:       "site_dotnet_container_history",
		orderColumn: "created_at",
		siteScoped:  true,
	}
	historySpecGenerator = historyTableSpec{
		table:       "generator_history",
		orderColumn: "created_at",
		siteScoped:  false,
	}
	historySpecHTTPDownloadTasks = historyTableSpec{
		table:              "site_http_download_tasks",
		orderColumn:        "created_at",
		siteScoped:         true,
		statusFilterClause: "status IN ('completed','failed','canceled')",
	}
	historySpecHTTPRepeater = historyTableSpec{
		table:                  "http_repeater_history",
		orderColumn:            "created_at",
		siteScoped:             true,
		responseErrEntryPrefix: "entry ",
	}
	historySpecLinuxAudit = historyTableSpec{
		table:       "linux_priv_audit_history",
		orderColumn: "created_at",
		siteScoped:  true,
	}
	historySpecPortScanCIDRTasks = historyTableSpec{
		table:              "site_port_scan_cidr_tasks",
		orderColumn:        "created_at",
		siteScoped:         true,
		statusFilterClause: "status NOT IN (?, ?)",
	}
	historySpecFSFileCache = historyTableSpec{
		table:       "site_fs_file_cache",
		orderColumn: "cached_at",
		siteScoped:  true,
	}
	historySpecFileTransfers = historyTableSpec{
		table:       "site_file_transfers",
		orderColumn: "created_at",
		siteScoped:  true,
	}
	historySpecPortScan = historyTableSpec{
		table:       "site_port_scan_history",
		orderColumn: "created_at",
		siteScoped:  true,
	}
	historySpecProcNet = historyTableSpec{
		table:       "site_proc_net_history",
		orderColumn: "created_at",
		siteScoped:  true,
	}
	historySpecPluginAction = historyTableSpec{
		table:       "site_plugin_history",
		orderColumn: "created_at",
		siteScoped:  true,
	}
	historySpecJavaContainer = historyTableSpec{
		table:       "site_java_container_history",
		orderColumn: "created_at",
		siteScoped:  true,
	}
	historySpecJavaExec = historyTableSpec{
		table:       "site_java_exec_history",
		orderColumn: "created_at",
		siteScoped:  true,
	}
	historySpecDotNetExec = historyTableSpec{
		table:       "site_dotnet_exec_history",
		orderColumn: "created_at",
		siteScoped:  true,
	}
	historySpecJavaInspector = historyTableSpec{
		table:       "site_java_inspector_history",
		orderColumn: "created_at",
		siteScoped:  true,
	}
)

func (s *Store) withTx(ctx context.Context, fn func(tx *sql.Tx) error) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if err := fn(tx); err != nil {
		return err
	}
	return tx.Commit()
}

func pruneSiteHistoryTx(ctx context.Context, tx *sql.Tx, spec historyTableSpec, siteID string, maxPerSite int) error {
	if !spec.siteScoped || spec.table == "" || spec.orderColumn == "" {
		return fmt.Errorf("store: invalid site-scoped history table spec %q", spec.table)
	}
	// #nosec G201 -- table and orderColumn come from compile-time package-private historyTableSpec values.
	query := `DELETE FROM ` + spec.table + `
		 WHERE site_id = ?
		   AND id NOT IN (
		       SELECT id FROM ` + spec.table + `
		       WHERE site_id = ?
		       ORDER BY ` + spec.orderColumn + ` DESC, id DESC
		       LIMIT ?
		   )`
	_, err := tx.ExecContext(ctx, query, siteID, siteID, maxPerSite)
	return err
}

func pruneSiteHistoryWithStatusTx(
	ctx context.Context,
	tx *sql.Tx,
	spec historyTableSpec,
	siteID string,
	maxPerSite int,
	statusArgs ...any,
) error {
	if !spec.siteScoped || spec.table == "" || spec.orderColumn == "" || spec.statusFilterClause == "" {
		return fmt.Errorf("store: invalid status-filtered history table spec %q", spec.table)
	}
	// #nosec G201 -- table, orderColumn, and statusFilterClause come from compile-time package-private historyTableSpec values.
	query := `DELETE FROM ` + spec.table + `
		 WHERE site_id = ?
		   AND ` + spec.statusFilterClause + `
		   AND id NOT IN (
		       SELECT id FROM ` + spec.table + `
		       WHERE site_id = ?
		         AND ` + spec.statusFilterClause + `
		       ORDER BY ` + spec.orderColumn + ` DESC, id DESC
		       LIMIT ?
		   )`
	args := make([]any, 0, 3+2*len(statusArgs))
	args = append(args, siteID)
	args = append(args, statusArgs...)
	args = append(args, siteID)
	args = append(args, statusArgs...)
	args = append(args, maxPerSite)
	_, err := tx.ExecContext(ctx, query, args...)
	return err
}

func pruneGlobalHistoryTx(ctx context.Context, tx *sql.Tx, spec historyTableSpec, maxEntries int) error {
	if spec.siteScoped || spec.table == "" || spec.orderColumn == "" {
		return fmt.Errorf("store: invalid global history table spec %q", spec.table)
	}
	// #nosec G201 -- table and orderColumn come from compile-time package-private historyTableSpec values.
	query := `DELETE FROM ` + spec.table + `
		 WHERE id NOT IN (
		     SELECT id FROM ` + spec.table + `
		     ORDER BY ` + spec.orderColumn + ` DESC, id DESC
		     LIMIT ?
		 )`
	_, err := tx.ExecContext(ctx, query, maxEntries)
	return err
}

func (s *Store) getHistoryResponseJSON(
	ctx context.Context,
	spec historyTableSpec,
	siteID, entryID string,
) (json.RawMessage, error) {
	if !spec.siteScoped || spec.table == "" {
		return nil, fmt.Errorf("store: invalid history response table spec %q", spec.table)
	}
	var responseJSON string
	// #nosec G201 -- table comes from compile-time package-private historyTableSpec values.
	err := s.reader().QueryRowContext(ctx,
		`SELECT response_json
		 FROM `+spec.table+`
		 WHERE site_id = ? AND id = ?
		 LIMIT 1`,
		siteID, entryID,
	).Scan(&responseJSON)
	if err != nil {
		return nil, err
	}
	if responseJSON == "" {
		return nil, nil
	}
	if !json.Valid([]byte(responseJSON)) {
		return nil, fmt.Errorf("invalid %s response_json for %s%s", spec.table, spec.responseErrEntryPrefix, entryID)
	}
	return json.RawMessage(responseJSON), nil
}

type historyQueryConfig[T any] struct {
	entryID         string
	limit           int
	responseMode    string
	allowLatestPair bool
	modeLabel       string
	getByID         func(ctx context.Context, entryID string) ([]T, error)
	listAll         func(ctx context.Context, limit int) ([]T, error)
	listMetas       func(ctx context.Context, limit int) ([]T, error)
	hasResponse     func(item *T) bool
	entryIDOf       func(item *T) string
	loadResponse    func(ctx context.Context, entryID string) (json.RawMessage, error)
	setResponse     func(item *T, raw json.RawMessage)
}

func queryHistoryByResponseMode[T any](ctx context.Context, cfg historyQueryConfig[T]) ([]T, error) {
	if entryID := strings.TrimSpace(cfg.entryID); entryID != "" {
		return cfg.getByID(ctx, entryID)
	}
	switch cfg.responseMode {
	case "", "all":
		return cfg.listAll(ctx, cfg.limit)
	case "none":
		return cfg.listMetas(ctx, cfg.limit)
	case "latest", "latest_pair":
		if cfg.responseMode == "latest_pair" && !cfg.allowLatestPair {
			return nil, fmt.Errorf("unsupported %s response mode %q", cfg.modeLabel, cfg.responseMode)
		}
		entries, err := cfg.listMetas(ctx, cfg.limit)
		if err != nil {
			return nil, err
		}
		want := 1
		if cfg.responseMode == "latest_pair" {
			want = 2
		}
		loaded := 0
		for i := range entries {
			if !cfg.hasResponse(&entries[i]) {
				continue
			}
			raw, err := cfg.loadResponse(ctx, cfg.entryIDOf(&entries[i]))
			if err != nil {
				return nil, err
			}
			cfg.setResponse(&entries[i], raw)
			loaded++
			if loaded >= want {
				break
			}
		}
		return entries, nil
	default:
		return nil, fmt.Errorf("unsupported %s response mode %q", cfg.modeLabel, cfg.responseMode)
	}
}
