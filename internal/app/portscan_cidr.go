package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"noone/internal/opsec"
	"noone/internal/portscan"
	"noone/internal/store"
)

type PortScanCIDRRequest struct {
	CIDR                   string `json:"cidr"`
	Ports                  []int  `json:"ports,omitempty"`
	PortsExpr              string `json:"ports_expr,omitempty"`
	IncludeCommonRiskPorts bool   `json:"include_common_risk_ports,omitempty"`
	TimeoutMS              int    `json:"timeout_ms,omitempty"`
	Concurrency            int    `json:"concurrency,omitempty"`
	GrabBanners            bool   `json:"grab_banners,omitempty"`
	Fingerprint            bool   `json:"fingerprint,omitempty"`
	BannerTimeoutMS        int    `json:"banner_timeout_ms,omitempty"`
	BannerMaxBytes         int    `json:"banner_max_bytes,omitempty"`
	UDPProbePorts          []int  `json:"udp_probe_ports,omitempty"`
	UDPPayloadHex          string `json:"udp_payload_hex,omitempty"`
	UDPPayloadText         string `json:"udp_payload_text,omitempty"`
	UDPTimeoutMS           int    `json:"udp_timeout_ms,omitempty"`
	UDPMaxBytes            int    `json:"udp_max_bytes,omitempty"`
	EnhancedBudgetMS       int    `json:"enhanced_budget_ms,omitempty"`
}

func (r PortScanCIDRRequest) toScanRequest(ip string) portscan.ScanRequest {
	return portscan.ScanRequest{
		IP:                     ip,
		Ports:                  append([]int(nil), r.Ports...),
		PortsExpr:              r.PortsExpr,
		IncludeCommonRiskPorts: r.IncludeCommonRiskPorts,
		TimeoutMS:              r.TimeoutMS,
		Concurrency:            r.Concurrency,
		GrabBanners:            r.GrabBanners,
		Fingerprint:            r.Fingerprint,
		BannerTimeoutMS:        r.BannerTimeoutMS,
		BannerMaxBytes:         r.BannerMaxBytes,
		UDPProbePorts:          append([]int(nil), r.UDPProbePorts...),
		UDPPayloadHex:          r.UDPPayloadHex,
		UDPPayloadText:         r.UDPPayloadText,
		UDPTimeoutMS:           r.UDPTimeoutMS,
		UDPMaxBytes:            r.UDPMaxBytes,
		EnhancedBudgetMS:       r.EnhancedBudgetMS,
	}
}

type PortScanCIDRHostResult struct {
	Host              string                 `json:"host"`
	Status            string                 `json:"status"`
	OpenPorts         []int                  `json:"open_ports,omitempty"`
	OpenCount         int                    `json:"open_count"`
	CheckedCount      int                    `json:"checked_count"`
	Backend           string                 `json:"backend,omitempty"`
	DurationMS        int64                  `json:"duration_ms"`
	Enhanced          bool                   `json:"enhanced,omitempty"`
	BannerCount       int                    `json:"banner_count,omitempty"`
	FingerprintCount  int                    `json:"fingerprint_count,omitempty"`
	UDPProbeCount     int                    `json:"udp_probe_count,omitempty"`
	UDPRespondedCount int                    `json:"udp_responded_count,omitempty"`
	ErrorCode         string                 `json:"error_code,omitempty"`
	ErrorMessage      string                 `json:"error_message,omitempty"`
	Response          *portscan.ScanResponse `json:"response,omitempty"`
}

type PortScanCIDRReport struct {
	TaskID            string                   `json:"task_id"`
	CIDR              string                   `json:"cidr"`
	Network           string                   `json:"network"`
	HostCount         int                      `json:"host_count"`
	CompletedHosts    int                      `json:"completed_hosts"`
	FailedHosts       int                      `json:"failed_hosts"`
	OpenHostCount     int                      `json:"open_host_count"`
	OpenPortCount     int                      `json:"open_port_count"`
	CheckedPorts      int                      `json:"checked_ports"`
	DurationMS        int64                    `json:"duration_ms"`
	Enhanced          bool                     `json:"enhanced"`
	BannerCount       int                      `json:"banner_count"`
	FingerprintCount  int                      `json:"fingerprint_count"`
	UDPProbeCount     int                      `json:"udp_probe_count"`
	UDPRespondedCount int                      `json:"udp_responded_count"`
	Results           []PortScanCIDRHostResult `json:"results"`
}

type portScanCIDRTaskRuntime struct {
	ctx            context.Context
	cancel         context.CancelFunc
	done           chan struct{}
	siteID         string
	actor          Actor
	template       PortScanCIDRRequest
	hosts          []string
	catalog        []portscan.RiskPortSpec
	closeRequested atomic.Bool
}

func (s *Service) closePortScanCIDRTasks(timeout time.Duration) {
	s.cidrMu.Lock()
	s.cidrClosed = true
	for _, rt := range s.cidrTasks {
		rt.closeRequested.Store(true)
		rt.cancel()
	}
	s.cidrMu.Unlock()
	waitDone := make(chan struct{})
	go func() {
		s.cidrWG.Wait()
		close(waitDone)
	}()
	select {
	case <-waitDone:
	case <-time.After(timeout):
		log.Printf("closePortScanCIDRTasks: timed out waiting for workers after %s", timeout)
	}
}

func (s *Service) StartPortScanCIDRTask(ctx context.Context, actor Actor, siteID string, req PortScanCIDRRequest) (*store.PortScanCIDRTask, error) {
	rawCIDR := strings.TrimSpace(req.CIDR)
	params := map[string]any{
		"cidr":                      rawCIDR,
		"include_common_risk_ports": req.IncludeCommonRiskPorts,
		"timeout_ms":                req.TimeoutMS,
		"concurrency":               req.Concurrency,
		"grab_banners":              req.GrabBanners,
		"fingerprint":               req.Fingerprint,
		"udp_probe_ports":           req.UDPProbePorts,
	}
	authScope := s.buildActivityAuthScope(ctx, actor, siteID, ScopePortScan, nil)
	fail := func(decision, summary string, err error) (*store.PortScanCIDRTask, error) {
		s.logActivityWithDetails(ctx, actor, opsec.OperationPortScan, siteID, rawCIDR, decision, errorCodeOf(err), &store.ActivityDetails{
			Summary:    summary,
			Params:     params,
			TargetPath: rawCIDR,
			AuthScope:  authScope,
			Result:     errorResultDetails(err),
		})
		return nil, err
	}
	if _, err := s.store.GetSite(ctx, siteID); err != nil {
		return fail("deny", "Risk port CIDR scan denied or failed", err)
	}
	catalog, _, err := s.EffectiveRiskPortCatalog(ctx)
	if err != nil {
		return fail("allow", "Risk port CIDR scan failed to load risk port catalog", err)
	}
	network, hosts, err := portscan.ExpandCIDR(rawCIDR)
	if err != nil {
		return fail("deny", "Risk port CIDR scan rejected due to invalid CIDR", err)
	}
	if len(req.Ports) == 0 && strings.TrimSpace(req.PortsExpr) == "" && !req.IncludeCommonRiskPorts {
		req.IncludeCommonRiskPorts = true
	}
	firstReq := req.toScanRequest(hosts[0])
	norm, err := portscan.NormalizeRequestWithCatalog(firstReq, catalog)
	if err != nil {
		return fail("deny", "Risk port CIDR scan rejected due to invalid scan options", err)
	}
	canonical := PortScanCIDRRequest{
		CIDR:                   rawCIDR,
		Ports:                  append([]int(nil), norm.Ports...),
		PortsExpr:              strings.TrimSpace(req.PortsExpr),
		IncludeCommonRiskPorts: req.IncludeCommonRiskPorts,
		TimeoutMS:              norm.TimeoutMS,
		Concurrency:            norm.Concurrency,
		GrabBanners:            norm.GrabBanners,
		Fingerprint:            norm.Fingerprint,
		BannerTimeoutMS:        norm.BannerTimeoutMS,
		BannerMaxBytes:         norm.BannerMaxBytes,
		UDPProbePorts:          append([]int(nil), norm.UDPProbePorts...),
		UDPPayloadHex:          norm.UDPPayloadHex,
		UDPTimeoutMS:           norm.UDPTimeoutMS,
		UDPMaxBytes:            norm.UDPMaxBytes,
		EnhancedBudgetMS:       norm.EnhancedBudgetMS,
	}
	requestRaw, err := json.Marshal(canonical)
	if err != nil {
		return fail("allow", "Risk port CIDR scan failed to encode request", err)
	}
	params["network"] = network
	params["host_count"] = len(hosts)
	params["port_count"] = len(norm.Ports)
	params["timeout_ms"] = norm.TimeoutMS
	params["concurrency"] = norm.Concurrency
	params["enhanced"] = norm.Enhanced

	now := time.Now().UTC().Format(time.RFC3339Nano)
	task := store.PortScanCIDRTask{
		ID:         newID("pscidr"),
		SiteID:     siteID,
		CreatedAt:  now,
		UpdatedAt:  now,
		Status:     store.PortScanCIDRStatusQueued,
		CIDR:       rawCIDR,
		Network:    network,
		HostCount:  len(hosts),
		TotalPorts: len(norm.Ports),
		Request:    requestRaw,
		Results:    json.RawMessage("[]"),
	}
	created, err := s.store.CreatePortScanCIDRTask(ctx, task, store.DefaultPortScanCIDRTaskLimit)
	if err != nil {
		return fail("allow", "Risk port CIDR scan failed to create task", err)
	}
	taskCtx, cancel := context.WithCancel(context.Background())
	rt := &portScanCIDRTaskRuntime{
		ctx:      taskCtx,
		cancel:   cancel,
		done:     make(chan struct{}),
		siteID:   siteID,
		actor:    actor,
		template: canonical,
		hosts:    hosts,
		catalog:  catalog,
	}
	s.cidrMu.Lock()
	closed := s.cidrClosed
	if !closed {
		if s.cidrTasks == nil {
			s.cidrTasks = make(map[string]*portScanCIDRTaskRuntime)
		}
		s.cidrTasks[created.ID] = rt
		s.cidrWG.Add(1)
	}
	s.cidrMu.Unlock()
	if closed {
		cancel()
		close(rt.done)
		finalized, _, finalizeErr := s.finalizePortScanCIDRTaskRecorded(*created, canonical, len(hosts), []PortScanCIDRHostResult{}, store.PortScanCIDRStatusInterrupted, "interrupted by service shutdown", 0, actor)
		if finalizeErr != nil {
			log.Printf("StartPortScanCIDRTask: finalize interrupted task %s: %v", created.ID, finalizeErr)
		}
		return &finalized, nil
	}
	go s.runPortScanCIDRTask(rt, *created)
	s.logActivityWithDetails(ctx, actor, opsec.OperationPortScan, siteID, rawCIDR, "allow", "ok", &store.ActivityDetails{
		Summary:    fmt.Sprintf("Queued CIDR port scan task %s (%d hosts, %d ports)", created.ID, created.HostCount, created.TotalPorts),
		Params:     params,
		TargetPath: rawCIDR,
		AuthScope:  authScope,
		Result: map[string]any{
			"task_id":     created.ID,
			"status":      created.Status,
			"cidr":        created.CIDR,
			"network":     created.Network,
			"host_count":  created.HostCount,
			"total_ports": created.TotalPorts,
			"task":        created,
		},
	})
	return created, nil
}

func (s *Service) ListPortScanCIDRTasks(ctx context.Context, siteID string, limit int) ([]store.PortScanCIDRTask, error) {
	if _, err := s.store.GetSite(ctx, siteID); err != nil {
		return nil, err
	}
	return s.store.ListPortScanCIDRTask(ctx, siteID, limit)
}

func (s *Service) GetPortScanCIDRTask(ctx context.Context, siteID, taskID string) (*store.PortScanCIDRTask, error) {
	if _, err := s.store.GetSite(ctx, siteID); err != nil {
		return nil, err
	}
	return s.store.GetPortScanCIDRTask(ctx, siteID, taskID)
}

func (s *Service) CancelPortScanCIDRTask(ctx context.Context, actor Actor, siteID, taskID string) (*store.PortScanCIDRTask, error) {
	taskID = strings.TrimSpace(taskID)
	authScope := s.buildActivityAuthScope(ctx, actor, siteID, ScopePortScan, nil)
	params := map[string]any{"task_id": taskID}
	fail := func(decision, summary string, err error) (*store.PortScanCIDRTask, error) {
		s.logActivityWithDetails(ctx, actor, opsec.OperationPortScan, siteID, taskID, decision, errorCodeOf(err), &store.ActivityDetails{
			Summary:    summary,
			Params:     params,
			TargetPath: taskID,
			AuthScope:  authScope,
			Result:     errorResultDetails(err),
		})
		return nil, err
	}
	if _, err := s.store.GetSite(ctx, siteID); err != nil {
		return fail("deny", "CIDR port scan cancellation denied or failed", err)
	}
	task, err := s.store.GetPortScanCIDRTask(ctx, siteID, taskID)
	if err != nil {
		return fail("deny", "CIDR port scan task not found", err)
	}
	switch task.Status {
	case store.PortScanCIDRStatusCompleted, store.PortScanCIDRStatusFailed, store.PortScanCIDRStatusCancelled, store.PortScanCIDRStatusInterrupted:
		s.logActivityWithDetails(ctx, actor, opsec.OperationPortScan, siteID, task.CIDR, "allow", "ok", &store.ActivityDetails{
			Summary:    fmt.Sprintf("CIDR port scan task %s already %s", task.ID, task.Status),
			Params:     params,
			TargetPath: task.CIDR,
			AuthScope:  authScope,
			Result:     map[string]any{"task_id": task.ID, "status": task.Status},
		})
		return task, nil
	}
	s.cidrMu.Lock()
	rt := s.cidrTasks[task.ID]
	s.cidrMu.Unlock()
	if rt != nil && rt.siteID == siteID {
		rt.cancel()
		select {
		case <-rt.done:
		case <-time.After(5 * time.Second):
		}
		if latest, getErr := s.store.GetPortScanCIDRTask(context.Background(), siteID, task.ID); getErr == nil {
			task = latest
		}
	} else {
		template, results := decodePortScanCIDRTaskState(*task)
		hostCount := task.HostCount
		if hostCount <= 0 {
			hostCount = len(expandCIDRHostsForRecovery(task.CIDR))
		}
		elapsed := portScanCIDRStoredDuration(results)
		var finalizeErr error
		taskValue, _, finalizeErr := s.finalizePortScanCIDRTaskRecorded(*task, template, hostCount, results, store.PortScanCIDRStatusCancelled, "cancelled by request", elapsed, actor)
		if finalizeErr != nil {
			return fail("allow", "CIDR port scan cancellation failed", finalizeErr)
		}
		task = &taskValue
	}
	s.logActivityWithDetails(ctx, actor, opsec.OperationPortScan, siteID, task.CIDR, "allow", "ok", &store.ActivityDetails{
		Summary:    fmt.Sprintf("Requested cancellation for CIDR port scan task %s (status=%s)", task.ID, task.Status),
		Params:     params,
		TargetPath: task.CIDR,
		AuthScope:  authScope,
		Result: map[string]any{
			"task_id":          task.ID,
			"status":           task.Status,
			"history_entry_id": task.HistoryEntryID,
		},
	})
	return task, nil
}

const (
	defaultPortScanCIDRHostConcurrency = 6
	defaultPortScanCIDRFlushInterval   = time.Second
	defaultPortScanCIDRFlushBatch      = 16
)

func (s *Service) effectiveCIDRHostConcurrency(hostCount int) int {
	if hostCount <= 0 {
		return 0
	}
	workers := s.cidrHostConcurrency
	if workers <= 0 {
		workers = defaultPortScanCIDRHostConcurrency
	}
	if workers > hostCount {
		workers = hostCount
	}
	return workers
}

func (s *Service) effectiveCIDRFlushInterval() time.Duration {
	if s.cidrFlushInterval > 0 {
		return s.cidrFlushInterval
	}
	return defaultPortScanCIDRFlushInterval
}

func (s *Service) effectiveCIDRFlushBatch() int {
	if s.cidrFlushBatch > 0 {
		return s.cidrFlushBatch
	}
	return defaultPortScanCIDRFlushBatch
}

type indexedCIDRHostResult struct {
	index  int
	result PortScanCIDRHostResult
}

func buildPortScanCIDRHostResult(host string, resp *portscan.ScanResponse, scanErr error) PortScanCIDRHostResult {
	hostResult := PortScanCIDRHostResult{Host: host, Status: "ok"}
	if scanErr != nil {
		hostResult.Status = "error"
		hostResult.ErrorCode = errorCodeOf(scanErr)
		hostResult.ErrorMessage = scanErr.Error()
		return hostResult
	}
	if resp != nil {
		if resp.IP != "" {
			hostResult.Host = resp.IP
		}
		hostResult.OpenPorts = append([]int(nil), resp.OpenPorts...)
		hostResult.OpenCount = resp.Summary.OpenCount
		hostResult.CheckedCount = resp.Summary.CheckedCount
		hostResult.Backend = resp.Backend
		hostResult.DurationMS = resp.DurationMS
		hostResult.Enhanced = resp.Enhanced
		hostResult.BannerCount = resp.Summary.BannerCount
		hostResult.FingerprintCount = resp.Summary.FingerprintCount
		hostResult.UDPProbeCount = resp.Summary.UDPProbeCount
		hostResult.UDPRespondedCount = resp.Summary.UDPRespondedCount
		hostResult.Response = resp
	}
	return hostResult
}

func compactCIDRHostResults(slots []PortScanCIDRHostResult, completed []bool, count int) []PortScanCIDRHostResult {
	out := make([]PortScanCIDRHostResult, 0, count)
	for i := range slots {
		if completed[i] {
			out = append(out, slots[i])
		}
	}
	return out
}

func (s *Service) runPortScanCIDRTask(rt *portScanCIDRTaskRuntime, task store.PortScanCIDRTask) {
	defer s.cidrWG.Done()
	defer func() {
		s.cidrMu.Lock()
		if s.cidrTasks[task.ID] == rt {
			delete(s.cidrTasks, task.ID)
		}
		s.cidrMu.Unlock()
		close(rt.done)
		rt.cancel()
	}()
	started := time.Now()
	nowStart := started.UTC().Format(time.RFC3339Nano)
	task.Status = store.PortScanCIDRStatusRunning
	task.UpdatedAt = nowStart
	task.Results = json.RawMessage("[]")
	if err := s.store.UpdatePortScanCIDRTaskProgress(context.Background(), task); err != nil {
		log.Printf("runPortScanCIDRTask: mark running task %s: %v", task.ID, err)
		if errors.Is(err, store.ErrNotFound) {
			return
		}
	}

	hostCount := len(rt.hosts)
	slots := make([]PortScanCIDRHostResult, hostCount)
	completed := make([]bool, hostCount)
	completedHosts := 0
	taskDeleted := false

	if hostCount > 0 {
		workerCount := s.effectiveCIDRHostConcurrency(hostCount)
		flushInterval := s.effectiveCIDRFlushInterval()
		flushBatch := s.effectiveCIDRFlushBatch()

		doneCh := make(chan indexedCIDRHostResult, workerCount)
		var nextIdx atomic.Int64
		var workerWG sync.WaitGroup
		workerWG.Add(workerCount)
		for range workerCount {
			go func() {
				defer workerWG.Done()
				for {
					if rt.ctx.Err() != nil {
						return
					}
					idx := int(nextIdx.Add(1) - 1)
					if idx >= hostCount {
						return
					}
					host := rt.hosts[idx]
					hostReq := rt.template.toScanRequest(host)
					resp, scanErr := s.scanHost(rt.ctx, rt.actor, task.SiteID, hostReq, rt.catalog, map[string]any{}, nil, false, false)
					if scanErr != nil && rt.ctx.Err() != nil {
						return
					}
					doneCh <- indexedCIDRHostResult{
						index:  idx,
						result: buildPortScanCIDRHostResult(host, resp, scanErr),
					}
				}
			}()
		}
		go func() {
			workerWG.Wait()
			close(doneCh)
		}()

		var ticker *time.Ticker
		var tickerCh <-chan time.Time
		if flushInterval > 0 {
			ticker = time.NewTicker(flushInterval)
			defer ticker.Stop()
			tickerCh = ticker.C
		}

		dirtyCount := 0
		flushProgress := func() {
			if dirtyCount == 0 || taskDeleted {
				return
			}
			compact := compactCIDRHostResults(slots, completed, completedHosts)
			resultsRaw, marshalErr := json.Marshal(compact)
			if marshalErr == nil {
				task.Results = resultsRaw
			}
			task.UpdatedAt = time.Now().UTC().Format(time.RFC3339Nano)
			if updateErr := s.store.UpdatePortScanCIDRTaskProgress(context.Background(), task); updateErr != nil {
				log.Printf("runPortScanCIDRTask: update progress task %s: %v", task.ID, updateErr)
				if errors.Is(updateErr, store.ErrNotFound) {
					taskDeleted = true
					rt.cancel()
				}
			}
			dirtyCount = 0
		}

		for {
			select {
			case item, ok := <-doneCh:
				if !ok {
					goto workersDone
				}
				slots[item.index] = item.result
				completed[item.index] = true
				completedHosts++
				task.CompletedHosts = completedHosts
				task.CheckedPorts += item.result.CheckedCount
				if item.result.OpenCount > 0 {
					task.OpenHostCount++
				}
				task.OpenPortCount += item.result.OpenCount
				dirtyCount++
				if flushBatch > 0 && dirtyCount >= flushBatch && !taskDeleted {
					flushProgress()
					if ticker != nil {
						ticker.Reset(flushInterval)
					}
				}
			case <-tickerCh:
				if dirtyCount > 0 && !taskDeleted {
					flushProgress()
				}
			}
		}
	}

workersDone:
	if taskDeleted {
		return
	}
	results := compactCIDRHostResults(slots, completed, completedHosts)
	_, firstErrorMessage := firstCIDRHostError(results)
	status := store.PortScanCIDRStatusCompleted
	errorMessage := ""
	switch {
	case rt.closeRequested.Load():
		status = store.PortScanCIDRStatusInterrupted
		errorMessage = "interrupted by service shutdown"
	case rt.ctx.Err() != nil:
		status = store.PortScanCIDRStatusCancelled
		errorMessage = "cancelled by request"
	case len(rt.hosts) > 0 && len(results) == len(rt.hosts) && len(results) > 0 && countFailedCIDRHostResults(results) == len(results):
		status = store.PortScanCIDRStatusFailed
		errorMessage = firstErrorMessage
		if errorMessage == "" {
			errorMessage = "all hosts failed"
		}
	}
	elapsed := time.Since(started)
	_, _, finalizeErr := s.finalizePortScanCIDRTaskRecorded(task, rt.template, len(rt.hosts), results, status, errorMessage, elapsed, rt.actor)
	if finalizeErr != nil {
		log.Printf("runPortScanCIDRTask: finalize task %s: %v", task.ID, finalizeErr)
	}
}

func firstCIDRHostError(results []PortScanCIDRHostResult) (string, string) {
	for _, item := range results {
		if item.Status != "ok" {
			return item.ErrorCode, item.ErrorMessage
		}
	}
	return "", ""
}

func (s *Service) buildPortScanCIDRFinalizedActivity(actor Actor, task store.PortScanCIDRTask, report PortScanCIDRReport, firstErrorCode string, elapsed time.Duration) store.ActivityEntry {
	resultCode := "ok"
	if task.Status != store.PortScanCIDRStatusCompleted {
		resultCode = task.Status
	}
	if firstErrorCode == "" && task.Status == store.PortScanCIDRStatusFailed {
		firstErrorCode = "scan_failed"
	}
	return s.buildActivityEntry(actor, opsec.OperationPortScan, task.SiteID, task.CIDR, "allow", resultCode, &store.ActivityDetails{
		Summary: fmt.Sprintf("CIDR port scan task %s %s (%d/%d hosts, %d open ports)", task.ID, task.Status, report.CompletedHosts, report.HostCount, report.OpenPortCount),
		Params: map[string]any{
			"task_id":       task.ID,
			"cidr":          task.CIDR,
			"network":       task.Network,
			"host_count":    task.HostCount,
			"total_ports":   task.TotalPorts,
			"enhanced":      report.Enhanced,
			"error_message": task.ErrorMessage,
		},
		TargetPath: task.CIDR,
		Result: map[string]any{
			"task_id":             task.ID,
			"status":              task.Status,
			"cidr":                task.CIDR,
			"network":             task.Network,
			"host_count":          task.HostCount,
			"completed_hosts":     report.CompletedHosts,
			"failed_hosts":        report.FailedHosts,
			"open_host_count":     report.OpenHostCount,
			"open_port_count":     report.OpenPortCount,
			"checked_ports":       report.CheckedPorts,
			"duration_ms":         elapsed.Milliseconds(),
			"history_entry_id":    task.HistoryEntryID,
			"banner_count":        report.BannerCount,
			"fingerprint_count":   report.FingerprintCount,
			"udp_probe_count":     report.UDPProbeCount,
			"udp_responded_count": report.UDPRespondedCount,
			"error_code":          firstErrorCode,
			"error_message":       task.ErrorMessage,
		},
	})
}

func decodePortScanCIDRTaskState(task store.PortScanCIDRTask) (PortScanCIDRRequest, []PortScanCIDRHostResult) {
	template := PortScanCIDRRequest{CIDR: task.CIDR}
	if len(task.Request) > 0 {
		var decoded PortScanCIDRRequest
		if err := json.Unmarshal(task.Request, &decoded); err != nil {
			log.Printf("decodePortScanCIDRTaskState: request for task %s: %v", task.ID, err)
		} else {
			template = decoded
			template.CIDR = task.CIDR
		}
	}
	results := []PortScanCIDRHostResult{}
	if len(task.Results) > 0 {
		var decoded []PortScanCIDRHostResult
		if err := json.Unmarshal(task.Results, &decoded); err != nil {
			log.Printf("decodePortScanCIDRTaskState: results for task %s: %v", task.ID, err)
		} else if decoded != nil {
			results = decoded
		}
	}
	return template, results
}

func expandCIDRHostsForRecovery(cidr string) []string {
	_, hosts, err := portscan.ExpandCIDR(cidr)
	if err != nil {
		return nil
	}
	return hosts
}

func portScanCIDRStoredDuration(results []PortScanCIDRHostResult) time.Duration {
	var totalMS int64
	for _, item := range results {
		if item.DurationMS > 0 {
			totalMS += item.DurationMS
		}
	}
	return time.Duration(totalMS) * time.Millisecond
}

func (s *Service) lookupPortScanCIDRHistory(task store.PortScanCIDRTask) *store.PortScanHistoryEntry {
	if strings.TrimSpace(task.HistoryEntryID) != "" {
		if entry, err := s.store.GetPortScanHistory(context.Background(), task.SiteID, task.HistoryEntryID); err == nil {
			return entry
		} else if !errors.Is(err, store.ErrNotFound) {
			log.Printf("lookupPortScanCIDRHistory: get entry %s: %v", task.HistoryEntryID, err)
		}
	}
	entry, err := s.store.GetPortScanHistoryByTaskID(context.Background(), task.SiteID, task.ID)
	if err == nil {
		return entry
	}
	if !errors.Is(err, store.ErrNotFound) {
		log.Printf("lookupPortScanCIDRHistory: find task %s history: %v", task.ID, err)
	}
	return nil
}

func isPortScanCIDRTerminalStatus(status string) bool {
	switch status {
	case store.PortScanCIDRStatusCompleted, store.PortScanCIDRStatusFailed, store.PortScanCIDRStatusCancelled, store.PortScanCIDRStatusInterrupted:
		return true
	default:
		return false
	}
}

func (s *Service) finalizePortScanCIDRTask(task store.PortScanCIDRTask, template PortScanCIDRRequest, hostCount int, results []PortScanCIDRHostResult, status, errorMessage string, elapsed time.Duration) (store.PortScanCIDRTask, PortScanCIDRReport, error) {
	return s.finalizePortScanCIDRTaskInternal(task, template, hostCount, results, status, errorMessage, elapsed, nil)
}

func (s *Service) finalizePortScanCIDRTaskRecorded(task store.PortScanCIDRTask, template PortScanCIDRRequest, hostCount int, results []PortScanCIDRHostResult, status, errorMessage string, elapsed time.Duration, actor Actor) (store.PortScanCIDRTask, PortScanCIDRReport, error) {
	return s.finalizePortScanCIDRTaskInternal(task, template, hostCount, results, status, errorMessage, elapsed, &actor)
}

func (s *Service) finalizePortScanCIDRTaskInternal(task store.PortScanCIDRTask, template PortScanCIDRRequest, hostCount int, results []PortScanCIDRHostResult, status, errorMessage string, elapsed time.Duration, activityActor *Actor) (store.PortScanCIDRTask, PortScanCIDRReport, error) {
	s.cidrFinalMu.Lock()
	defer s.cidrFinalMu.Unlock()

	if latest, getErr := s.store.GetPortScanCIDRTask(context.Background(), task.SiteID, task.ID); getErr == nil && isPortScanCIDRTerminalStatus(latest.Status) {
		task = *latest
		template, results = decodePortScanCIDRTaskState(task)
		hostCount = task.HostCount
		if hostCount <= 0 {
			hostCount = len(expandCIDRHostsForRecovery(task.CIDR))
		}
		if len(results) > hostCount {
			hostCount = len(results)
		}
		status = task.Status
		errorMessage = task.ErrorMessage
		elapsed = portScanCIDRStoredDuration(results)
	}
	if hostCount < task.HostCount {
		hostCount = task.HostCount
	}
	if results == nil {
		results = []PortScanCIDRHostResult{}
	}
	finishedAt := strings.TrimSpace(task.FinishedAt)
	if finishedAt == "" {
		finishedAt = time.Now().UTC().Format(time.RFC3339Nano)
	}
	report := buildPortScanCIDRReport(task, template, hostCount, results, elapsed)
	reportRaw, err := json.Marshal(report)
	if err != nil {
		reportRaw = json.RawMessage("{}")
	}
	targetIP := strings.TrimSpace(task.Network)
	if targetIP == "" {
		targetIP = task.CIDR
	}
	existing := s.lookupPortScanCIDRHistory(task)
	if existing == nil {
		historyEntry := store.PortScanHistoryEntry{
			ID:                newID("pscan"),
			SiteID:            task.SiteID,
			CreatedAt:         finishedAt,
			TargetIP:          targetIP,
			TargetCIDR:        task.CIDR,
			TaskID:            task.ID,
			PortsExpr:         template.PortsExpr,
			IncludeCommon:     template.IncludeCommonRiskPorts,
			TimeoutMS:         template.TimeoutMS,
			Concurrency:       template.Concurrency,
			OpenCount:         report.OpenPortCount,
			CheckedCount:      report.CheckedPorts,
			DurationMS:        report.DurationMS,
			Enhanced:          report.Enhanced,
			BannerCount:       report.BannerCount,
			FingerprintCount:  report.FingerprintCount,
			UDPProbeCount:     report.UDPProbeCount,
			UDPRespondedCount: report.UDPRespondedCount,
			ErrorMessage:      errorMessage,
			Response:          reportRaw,
		}
		if appended := s.appendPortScanHistoryEntry(historyEntry); appended != nil {
			existing = appended
		}
	}
	if existing != nil {
		task.HistoryEntryID = existing.ID
		var storedReport PortScanCIDRReport
		if len(existing.Response) > 0 && json.Unmarshal(existing.Response, &storedReport) == nil && storedReport.TaskID != "" {
			report = storedReport
		}
	}
	resultsRaw, err := json.Marshal(results)
	if err != nil {
		resultsRaw = json.RawMessage("[]")
	}
	task.Status = status
	task.ErrorMessage = errorMessage
	task.CheckedPorts = report.CheckedPorts
	task.OpenHostCount = report.OpenHostCount
	task.OpenPortCount = report.OpenPortCount
	task.CompletedHosts = len(results)
	task.Results = resultsRaw
	task.FinishedAt = finishedAt
	task.UpdatedAt = finishedAt
	var updateErr error
	if activityActor != nil {
		firstErrorCode, _ := firstCIDRHostError(results)
		act := s.buildPortScanCIDRFinalizedActivity(*activityActor, task, report, firstErrorCode, elapsed)
		updateErr = s.store.UpdatePortScanCIDRTaskWithActivity(context.Background(), task, act)
	} else {
		updateErr = s.store.UpdatePortScanCIDRTask(context.Background(), task)
	}
	return task, report, updateErr
}

func (s *Service) finalizeRecoveredPortScanCIDRTask(task store.PortScanCIDRTask) {
	template, results := decodePortScanCIDRTaskState(task)
	hostCount := task.HostCount
	if hostCount <= 0 {
		hostCount = len(expandCIDRHostsForRecovery(task.CIDR))
	}
	status := task.Status
	switch status {
	case store.PortScanCIDRStatusCompleted, store.PortScanCIDRStatusFailed, store.PortScanCIDRStatusCancelled, store.PortScanCIDRStatusInterrupted:
	default:
		status = store.PortScanCIDRStatusInterrupted
	}
	errorMessage := task.ErrorMessage
	if errorMessage == "" && status == store.PortScanCIDRStatusInterrupted {
		errorMessage = "interrupted by service restart"
	}
	elapsed := portScanCIDRStoredDuration(results)
	_, _, err := s.finalizePortScanCIDRTaskRecorded(task, template, hostCount, results, status, errorMessage, elapsed, Actor{Type: "admin", RequestID: newID("req")})
	if err != nil {
		log.Printf("finalizeRecoveredPortScanCIDRTask: task %s: %v", task.ID, err)
	}
}

func (s *Service) recoverPortScanCIDRTaskHistories(ctx context.Context, recovered []store.PortScanCIDRTask) {
	for _, task := range recovered {
		s.finalizeRecoveredPortScanCIDRTask(task)
	}
	pending, err := s.store.ListPortScanCIDRTasksNeedingHistory(ctx)
	if err != nil {
		log.Printf("recoverPortScanCIDRTaskHistories: list pending tasks: %v", err)
		return
	}
	for _, task := range pending {
		s.finalizeRecoveredPortScanCIDRTask(task)
	}
}

func countFailedCIDRHostResults(results []PortScanCIDRHostResult) int {
	failed := 0
	for _, item := range results {
		if item.Status != "ok" {
			failed++
		}
	}
	return failed
}

func buildPortScanCIDRReport(task store.PortScanCIDRTask, template PortScanCIDRRequest, hostCount int, results []PortScanCIDRHostResult, elapsed time.Duration) PortScanCIDRReport {
	report := PortScanCIDRReport{
		TaskID:         task.ID,
		CIDR:           task.CIDR,
		Network:        task.Network,
		HostCount:      hostCount,
		CompletedHosts: len(results),
		FailedHosts:    countFailedCIDRHostResults(results),
		DurationMS:     elapsed.Milliseconds(),
		Enhanced:       template.GrabBanners || template.Fingerprint || len(template.UDPProbePorts) > 0,
		Results:        results,
	}
	for _, item := range results {
		report.CheckedPorts += item.CheckedCount
		report.OpenPortCount += item.OpenCount
		if item.OpenCount > 0 {
			report.OpenHostCount++
		}
		report.BannerCount += item.BannerCount
		report.FingerprintCount += item.FingerprintCount
		report.UDPProbeCount += item.UDPProbeCount
		report.UDPRespondedCount += item.UDPRespondedCount
		if item.Enhanced {
			report.Enhanced = true
		}
	}
	return report
}
