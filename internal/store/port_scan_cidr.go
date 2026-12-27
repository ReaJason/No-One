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

const (
	PortScanCIDRStatusQueued      = "queued"
	PortScanCIDRStatusRunning     = "running"
	PortScanCIDRStatusCompleted   = "completed"
	PortScanCIDRStatusFailed      = "failed"
	PortScanCIDRStatusCancelled   = "cancelled"
	PortScanCIDRStatusInterrupted = "interrupted"
)

type PortScanCIDRTask struct {
	ID             string          `json:"id"`
	SiteID         string          `json:"site_id"`
	CreatedAt      string          `json:"created_at"`
	UpdatedAt      string          `json:"updated_at"`
	FinishedAt     string          `json:"finished_at,omitempty"`
	Status         string          `json:"status"`
	CIDR           string          `json:"cidr"`
	Network        string          `json:"network,omitempty"`
	HostCount      int             `json:"host_count"`
	CompletedHosts int             `json:"completed_hosts"`
	TotalPorts     int             `json:"total_ports"`
	CheckedPorts   int             `json:"checked_ports"`
	OpenHostCount  int             `json:"open_host_count"`
	OpenPortCount  int             `json:"open_port_count"`
	Request        json.RawMessage `json:"request,omitempty"`
	Results        json.RawMessage `json:"results,omitempty"`
	ErrorMessage   string          `json:"error_message,omitempty"`
	HistoryEntryID string          `json:"history_entry_id,omitempty"`
}

func validatePortScanCIDRTaskMeta(task PortScanCIDRTask) error {
	if strings.TrimSpace(task.ID) == "" || strings.TrimSpace(task.SiteID) == "" {
		return fmt.Errorf("port scan cidr task id and site_id are required")
	}
	if strings.TrimSpace(task.CIDR) == "" {
		return fmt.Errorf("port scan cidr task cidr is required")
	}
	return nil
}

func validatePortScanCIDRTask(task PortScanCIDRTask) error {
	if err := validatePortScanCIDRTaskMeta(task); err != nil {
		return err
	}
	if len(task.Request) > 0 && !json.Valid(task.Request) {
		return fmt.Errorf("port scan cidr task request must be valid JSON")
	}
	if len(task.Results) > 0 && !json.Valid(task.Results) {
		return fmt.Errorf("port scan cidr task results must be valid JSON")
	}
	return nil
}

func (s *Store) CreatePortScanCIDRTask(ctx context.Context, task PortScanCIDRTask, maxPerSite int) (*PortScanCIDRTask, error) {
	if err := validatePortScanCIDRTask(task); err != nil {
		return nil, err
	}
	if maxPerSite <= 0 || maxPerSite > MaxPortScanCIDRTaskLimit {
		maxPerSite = DefaultPortScanCIDRTaskLimit
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	if strings.TrimSpace(task.CreatedAt) == "" {
		task.CreatedAt = now
	}
	if strings.TrimSpace(task.UpdatedAt) == "" {
		task.UpdatedAt = task.CreatedAt
	}
	task.CreatedAt = normalizeSQLiteTimestamp(task.CreatedAt)
	task.UpdatedAt = normalizeSQLiteTimestamp(task.UpdatedAt)
	if strings.TrimSpace(task.Status) == "" {
		task.Status = PortScanCIDRStatusQueued
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO site_port_scan_cidr_tasks
		 (id, site_id, created_at, updated_at, finished_at, status, cidr, network,
		  host_count, completed_hosts, total_ports, checked_port_count, open_host_count,
		  open_port_count, request_json, results_json, error_message, history_entry_id)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		task.ID, task.SiteID, task.CreatedAt, task.UpdatedAt, task.FinishedAt, task.Status,
		task.CIDR, task.Network, task.HostCount, task.CompletedHosts, task.TotalPorts,
		task.CheckedPorts, task.OpenHostCount, task.OpenPortCount,
		string(task.Request), string(task.Results), task.ErrorMessage, task.HistoryEntryID,
	); err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx,
		`DELETE FROM site_port_scan_cidr_tasks
		 WHERE site_id = ?
		   AND status NOT IN (?, ?)
		   AND id NOT IN (
		       SELECT id FROM site_port_scan_cidr_tasks
		       WHERE site_id = ?
		         AND status NOT IN (?, ?)
		       ORDER BY created_at DESC, id DESC
		       LIMIT ?
		   )`,
		task.SiteID, PortScanCIDRStatusQueued, PortScanCIDRStatusRunning,
		task.SiteID, PortScanCIDRStatusQueued, PortScanCIDRStatusRunning, maxPerSite,
	); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return &task, nil
}

type sqlExecer interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}

func preparePortScanCIDRTaskUpdate(task PortScanCIDRTask, validateJSON bool) (PortScanCIDRTask, error) {
	if validateJSON {
		if err := validatePortScanCIDRTask(task); err != nil {
			return task, err
		}
	} else {
		if err := validatePortScanCIDRTaskMeta(task); err != nil {
			return task, err
		}
	}
	if strings.TrimSpace(task.UpdatedAt) == "" {
		task.UpdatedAt = time.Now().UTC().Format(time.RFC3339Nano)
	}
	task.UpdatedAt = normalizeSQLiteTimestamp(task.UpdatedAt)
	return task, nil
}

func updatePortScanCIDRTask(ctx context.Context, execer sqlExecer, task PortScanCIDRTask) error {
	res, err := execer.ExecContext(ctx,
		`UPDATE site_port_scan_cidr_tasks
		 SET updated_at = ?, finished_at = ?, status = ?, network = ?,
		     host_count = ?, completed_hosts = ?, total_ports = ?, checked_port_count = ?,
		     open_host_count = ?, open_port_count = ?, results_json = ?, error_message = ?,
		     history_entry_id = ?
		 WHERE site_id = ? AND id = ?`,
		task.UpdatedAt, task.FinishedAt, task.Status, task.Network,
		task.HostCount, task.CompletedHosts, task.TotalPorts, task.CheckedPorts,
		task.OpenHostCount, task.OpenPortCount, string(task.Results), task.ErrorMessage,
		task.HistoryEntryID, task.SiteID, task.ID,
	)
	if err != nil {
		return err
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if affected == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) UpdatePortScanCIDRTask(ctx context.Context, task PortScanCIDRTask) error {
	prepared, err := preparePortScanCIDRTaskUpdate(task, true)
	if err != nil {
		return err
	}
	return updatePortScanCIDRTask(ctx, s.db, prepared)
}

// UpdatePortScanCIDRTaskProgress updates an in-flight CIDR task whose Results
// payload was just produced by json.Marshal, skipping redundant json.Valid scans.
func (s *Store) UpdatePortScanCIDRTaskProgress(ctx context.Context, task PortScanCIDRTask) error {
	prepared, err := preparePortScanCIDRTaskUpdate(task, false)
	if err != nil {
		return err
	}
	return updatePortScanCIDRTask(ctx, s.db, prepared)
}

func (s *Store) UpdatePortScanCIDRTaskWithActivity(ctx context.Context, task PortScanCIDRTask, act ActivityEntry) error {
	prepared, err := preparePortScanCIDRTaskUpdate(task, true)
	if err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if err := updatePortScanCIDRTask(ctx, tx, prepared); err != nil {
		return err
	}
	if err := appendActivityTx(ctx, tx, act); err != nil {
		return err
	}
	return tx.Commit()
}

func scanPortScanCIDRTask(scanner interface{ Scan(...any) error }) (PortScanCIDRTask, error) {
	var (
		task    PortScanCIDRTask
		reqJSON string
		resJSON string
	)
	if err := scanner.Scan(
		&task.ID, &task.SiteID, &task.CreatedAt, &task.UpdatedAt, &task.FinishedAt,
		&task.Status, &task.CIDR, &task.Network, &task.HostCount, &task.CompletedHosts,
		&task.TotalPorts, &task.CheckedPorts, &task.OpenHostCount, &task.OpenPortCount,
		&reqJSON, &resJSON, &task.ErrorMessage, &task.HistoryEntryID,
	); err != nil {
		return PortScanCIDRTask{}, err
	}
	if reqJSON != "" {
		if !json.Valid([]byte(reqJSON)) {
			return PortScanCIDRTask{}, fmt.Errorf("invalid site_port_scan_cidr_tasks request_json for %s", task.ID)
		}
		task.Request = json.RawMessage(reqJSON)
	}
	if resJSON != "" {
		if !json.Valid([]byte(resJSON)) {
			return PortScanCIDRTask{}, fmt.Errorf("invalid site_port_scan_cidr_tasks results_json for %s", task.ID)
		}
		task.Results = json.RawMessage(resJSON)
	}
	return task, nil
}

func scanPortScanCIDRTaskSummary(scanner interface{ Scan(...any) error }) (PortScanCIDRTask, error) {
	var (
		task    PortScanCIDRTask
		reqJSON string
	)
	if err := scanner.Scan(
		&task.ID, &task.SiteID, &task.CreatedAt, &task.UpdatedAt, &task.FinishedAt,
		&task.Status, &task.CIDR, &task.Network, &task.HostCount, &task.CompletedHosts,
		&task.TotalPorts, &task.CheckedPorts, &task.OpenHostCount, &task.OpenPortCount,
		&reqJSON, &task.ErrorMessage, &task.HistoryEntryID,
	); err != nil {
		return PortScanCIDRTask{}, err
	}
	if reqJSON != "" {
		if !json.Valid([]byte(reqJSON)) {
			return PortScanCIDRTask{}, fmt.Errorf("invalid site_port_scan_cidr_tasks request_json for %s", task.ID)
		}
		task.Request = json.RawMessage(reqJSON)
	}
	return task, nil
}

const portScanCIDRTaskSelectColumns = `id, site_id, created_at, updated_at, finished_at, status,
	cidr, network, host_count, completed_hosts, total_ports, checked_port_count,
	open_host_count, open_port_count, request_json, results_json, error_message, history_entry_id`

const portScanCIDRTaskSummarySelectColumns = `id, site_id, created_at, updated_at, finished_at, status,
	cidr, network, host_count, completed_hosts, total_ports, checked_port_count,
	open_host_count, open_port_count, request_json, error_message, history_entry_id`

func (s *Store) GetPortScanCIDRTask(ctx context.Context, siteID, taskID string) (*PortScanCIDRTask, error) {
	row := s.reader().QueryRowContext(ctx,
		`SELECT `+portScanCIDRTaskSelectColumns+`
		 FROM site_port_scan_cidr_tasks
		 WHERE site_id = ? AND id = ?`,
		siteID, taskID,
	)
	task, err := scanPortScanCIDRTask(row)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	return &task, nil
}

func (s *Store) ListPortScanCIDRTask(ctx context.Context, siteID string, limit int) ([]PortScanCIDRTask, error) {
	if limit <= 0 || limit > MaxPortScanCIDRTaskLimit {
		limit = DefaultPortScanCIDRTaskLimit
	}
	rows, err := s.reader().QueryContext(ctx,
		`SELECT `+portScanCIDRTaskSummarySelectColumns+`
		 FROM site_port_scan_cidr_tasks
		 WHERE site_id = ?
		 ORDER BY created_at DESC, id DESC
		 LIMIT ?`,
		siteID, limit,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []PortScanCIDRTask{}
	for rows.Next() {
		task, scanErr := scanPortScanCIDRTaskSummary(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		out = append(out, task)
	}
	return out, rows.Err()
}

func (s *Store) RecoverInterruptedPortScanCIDRTaskRecords(ctx context.Context) ([]PortScanCIDRTask, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	recovered := []PortScanCIDRTask{}
	queryErr := func() error {
		rows, err := tx.QueryContext(ctx,
			`SELECT `+portScanCIDRTaskSelectColumns+`
			 FROM site_port_scan_cidr_tasks
			 WHERE status IN (?, ?)
			 ORDER BY created_at ASC, id ASC`,
			PortScanCIDRStatusQueued, PortScanCIDRStatusRunning,
		)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			task, scanErr := scanPortScanCIDRTask(rows)
			if scanErr != nil {
				return scanErr
			}
			recovered = append(recovered, task)
		}
		return rows.Err()
	}()
	if queryErr != nil {
		return nil, queryErr
	}
	now := normalizeSQLiteTimestamp(time.Now().UTC().Format(time.RFC3339Nano))
	for i := range recovered {
		if strings.TrimSpace(recovered[i].ErrorMessage) == "" {
			recovered[i].ErrorMessage = "interrupted by service restart"
		}
		recovered[i].Status = PortScanCIDRStatusInterrupted
		recovered[i].UpdatedAt = now
		recovered[i].FinishedAt = now
		if _, err := tx.ExecContext(ctx,
			`UPDATE site_port_scan_cidr_tasks
			 SET status = ?, updated_at = ?, finished_at = ?, error_message = ?
			 WHERE site_id = ? AND id = ?`,
			recovered[i].Status, recovered[i].UpdatedAt, recovered[i].FinishedAt, recovered[i].ErrorMessage,
			recovered[i].SiteID, recovered[i].ID,
		); err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return recovered, nil
}

func (s *Store) RecoverInterruptedPortScanCIDRTask(ctx context.Context) (int64, error) {
	recovered, err := s.RecoverInterruptedPortScanCIDRTaskRecords(ctx)
	if err != nil {
		return 0, err
	}
	return int64(len(recovered)), nil
}

func (s *Store) ListPortScanCIDRTasksNeedingHistory(ctx context.Context) ([]PortScanCIDRTask, error) {
	rows, err := s.reader().QueryContext(ctx,
		`SELECT `+portScanCIDRTaskSelectColumns+`
		 FROM site_port_scan_cidr_tasks
		 WHERE TRIM(history_entry_id) = ''
		   AND status NOT IN (?, ?)
		 ORDER BY created_at ASC, id ASC`,
		PortScanCIDRStatusQueued, PortScanCIDRStatusRunning,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []PortScanCIDRTask{}
	for rows.Next() {
		task, scanErr := scanPortScanCIDRTask(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		out = append(out, task)
	}
	return out, rows.Err()
}
