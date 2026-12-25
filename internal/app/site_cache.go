package app

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"strings"
	"time"
	"unicode/utf8"

	"noone/internal/dotnetcontainer"
	"noone/internal/fsmanager"
	"noone/internal/httprepeater"
	"noone/internal/javacontainer"
	"noone/internal/portscan"
	"noone/internal/procnet"
	"noone/internal/store"
)

const maxInlineFileWriteCacheBytes = 2 << 20

type SitePluginsCacheResponse struct {
	Snapshot *store.PluginSnapshotCacheEntry  `json:"snapshot"`
	History  []store.PluginActionHistoryEntry `json:"history"`
}

func (s *Service) GetSiteCacheSummary(ctx context.Context, siteID string) (*store.SiteCacheSummary, error) {
	if _, err := s.store.GetSite(ctx, siteID); err != nil {
		return nil, err
	}
	return s.store.GetSiteCacheSummary(ctx, siteID)
}

func (s *Service) ListCachedFSDirs(ctx context.Context, siteID string, limit int) ([]store.CachedFSDirEntry, error) {
	if _, err := s.store.GetSite(ctx, siteID); err != nil {
		return nil, err
	}
	return s.store.ListFSDirCache(ctx, siteID, limit)
}

func (s *Service) ListCachedFSFiles(ctx context.Context, siteID string, limit int) ([]store.CachedFSFileEntry, error) {
	if _, err := s.store.GetSite(ctx, siteID); err != nil {
		return nil, err
	}
	return s.store.ListFSFileCacheSummary(ctx, siteID, limit)
}

func (s *Service) ListCachedFSFileReads(ctx context.Context, siteID, remotePath string) ([]store.CachedFSFileEntry, error) {
	if _, err := s.store.GetSite(ctx, siteID); err != nil {
		return nil, err
	}
	return s.store.ListFSFileCacheByPath(ctx, siteID, remotePath)
}

func (s *Service) ClearSiteFSCache(ctx context.Context, siteID string) error {
	if _, err := s.store.GetSite(ctx, siteID); err != nil {
		return err
	}
	return s.store.ClearSiteFSCache(ctx, siteID)
}

func (s *Service) ListPortScanHistory(ctx context.Context, siteID string, limit int) ([]store.PortScanHistoryEntry, error) {
	if _, err := s.store.GetSite(ctx, siteID); err != nil {
		return nil, err
	}
	return s.store.ListPortScanHistory(ctx, siteID, limit)
}

func (s *Service) ListProcNetHistory(ctx context.Context, siteID string, limit int) ([]store.ProcNetHistoryEntry, error) {
	return s.QueryProcNetHistory(ctx, siteID, store.ProcNetHistoryQuery{
		Limit:        limit,
		ResponseMode: store.ProcNetHistoryResponseAll,
	})
}

func (s *Service) QueryProcNetHistory(ctx context.Context, siteID string, q store.ProcNetHistoryQuery) ([]store.ProcNetHistoryEntry, error) {
	if _, err := s.store.GetSite(ctx, siteID); err != nil {
		return nil, err
	}
	return s.store.QueryProcNetHistory(ctx, siteID, q)
}

func (s *Service) DeleteProcNetHistory(ctx context.Context, siteID, entryID string) error {
	if _, err := s.store.GetSite(ctx, siteID); err != nil {
		return err
	}
	return s.store.DeleteProcNetHistory(ctx, siteID, entryID)
}

func (s *Service) ListJavaContainerHistory(ctx context.Context, siteID string, limit int) ([]store.JavaContainerHistoryEntry, error) {
	return s.QueryJavaContainerHistory(ctx, siteID, store.JavaContainerHistoryQuery{
		Limit:        limit,
		ResponseMode: store.JavaContainerHistoryResponseAll,
	})
}

func (s *Service) QueryJavaContainerHistory(ctx context.Context, siteID string, q store.JavaContainerHistoryQuery) ([]store.JavaContainerHistoryEntry, error) {
	if _, err := s.store.GetSite(ctx, siteID); err != nil {
		return nil, err
	}
	return s.store.QueryJavaContainerHistory(ctx, siteID, q)
}

func (s *Service) ListDotNetContainerHistory(ctx context.Context, siteID string, limit int) ([]store.DotNetContainerHistoryEntry, error) {
	return s.QueryDotNetContainerHistory(ctx, siteID, store.DotNetContainerHistoryQuery{
		Limit:        limit,
		ResponseMode: store.DotNetContainerHistoryResponseAll,
	})
}

func (s *Service) QueryDotNetContainerHistory(ctx context.Context, siteID string, q store.DotNetContainerHistoryQuery) ([]store.DotNetContainerHistoryEntry, error) {
	if _, err := s.store.GetSite(ctx, siteID); err != nil {
		return nil, err
	}
	return s.store.QueryDotNetContainerHistory(ctx, siteID, q)
}

func (s *Service) GetSitePluginsCache(ctx context.Context, siteID string, limit int) (*SitePluginsCacheResponse, error) {
	return s.QuerySitePluginsCache(ctx, siteID, store.PluginActionHistoryQuery{
		Limit:        limit,
		ResponseMode: store.PluginHistoryResponseAll,
	})
}

func (s *Service) QuerySitePluginsCache(ctx context.Context, siteID string, q store.PluginActionHistoryQuery) (*SitePluginsCacheResponse, error) {
	if _, err := s.store.GetSite(ctx, siteID); err != nil {
		return nil, err
	}
	snap, err := s.store.GetPluginSnapshotCache(ctx, siteID)
	if err != nil {
		return nil, err
	}
	history, err := s.store.QueryPluginActionHistory(ctx, siteID, q)
	if err != nil {
		return nil, err
	}
	return &SitePluginsCacheResponse{
		Snapshot: snap,
		History:  history,
	}, nil
}

// ==================== Automatic Action Cache Recorders ====================

func (s *Service) recordFSDirCache(siteID string, resp *fsmanager.ListResponse) {
	if siteID == "" || resp == nil || strings.TrimSpace(resp.ResolvedPath) == "" {
		return
	}
	raw, err := json.Marshal(resp)
	if err != nil {
		log.Printf("recordFSDirCache: marshal listing for site %s: %v", siteID, err)
		return
	}
	err = s.store.UpsertFSDirCache(context.Background(), store.CachedFSDirEntry{
		SiteID:       siteID,
		ResolvedPath: resp.ResolvedPath,
		CachedAt:     time.Now().UTC().Format(time.RFC3339Nano),
		Listing:      raw,
	}, store.DefaultFSDirCacheLimit)
	if err != nil {
		log.Printf("recordFSDirCache: persist listing for site %s: %v", siteID, err)
	}
}

func (s *Service) recordFSFileCache(siteID string, req fsmanager.ReadRequest, resp *fsmanager.ReadResponse) {
	if siteID == "" || resp == nil || strings.TrimSpace(resp.ResolvedPath) == "" {
		return
	}
	raw, err := json.Marshal(resp)
	if err != nil {
		log.Printf("recordFSFileCache: marshal file read for site %s: %v", siteID, err)
		return
	}
	mode := strings.ToLower(strings.TrimSpace(req.Mode))
	if mode == "" {
		mode = "bytes"
	}
	startLine := req.StartLine
	if mode == "lines" && startLine <= 0 {
		startLine = int(resp.Offset)
	}
	if startLine <= 0 {
		startLine = 1
	}
	offset := resp.Offset
	if mode == "lines" {
		offset = 0
	}
	err = s.store.UpsertFSFileCache(context.Background(), store.CachedFSFileEntry{
		ID:           newID("fsf"),
		SiteID:       siteID,
		ResolvedPath: resp.ResolvedPath,
		Mode:         mode,
		Offset:       offset,
		StartLine:    startLine,
		ChunkLimit:   req.Limit,
		FileSize:     resp.FileSize,
		IsBinary:     resp.IsBinary,
		CachedAt:     time.Now().UTC().Format(time.RFC3339Nano),
		Response:     raw,
	}, store.DefaultFSFileCacheLimit)
	if err != nil {
		log.Printf("recordFSFileCache: persist file read for site %s: %v", siteID, err)
	}
}

func (s *Service) recordFSFileWriteCache(siteID string, req fsmanager.WriteRequest, resp *fsmanager.WriteResponse) {
	if siteID == "" || resp == nil || strings.TrimSpace(resp.ResolvedPath) == "" {
		return
	}
	if len(req.Content) > maxInlineFileWriteCacheBytes || !utf8.Valid(req.Content) {
		return
	}
	synthetic := &fsmanager.ReadResponse{
		ResolvedPath: resp.ResolvedPath,
		FileSize:     resp.BytesWritten,
		Offset:       0,
		NextOffset:   int64(len(req.Content)),
		BytesRead:    len(req.Content),
		EOF:          true,
		IsBinary:     false,
		Encoding:     "utf-8",
		ContentText:  string(req.Content),
	}
	s.recordFSFileCache(siteID, fsmanager.ReadRequest{
		Path:      resp.ResolvedPath,
		Mode:      "bytes",
		Offset:    0,
		StartLine: 1,
		Limit:     0,
	}, synthetic)
}

type portScanHistoryMeta struct {
	TargetCIDR string
	TaskID     string
}

func (s *Service) appendPortScanHistoryEntry(entry store.PortScanHistoryEntry) *store.PortScanHistoryEntry {
	if entry.SiteID == "" {
		return nil
	}
	if strings.TrimSpace(entry.ID) == "" {
		entry.ID = newID("pscan")
	}
	if strings.TrimSpace(entry.CreatedAt) == "" {
		entry.CreatedAt = time.Now().UTC().Format(time.RFC3339Nano)
	}
	appended, err := s.store.AppendPortScanHistory(context.Background(), entry, store.DefaultPortScanHistoryLimit)
	if err != nil {
		log.Printf("recordPortScanHistory: persist history for site %s: %v", entry.SiteID, err)
		return nil
	}
	return appended
}

func (s *Service) recordPortScanHistoryWithMeta(siteID string, req portscan.ScanRequest, normIP string, normTimeout, normConc int, resp *portscan.ScanResponse, scanErr error, meta portScanHistoryMeta) *store.PortScanHistoryEntry {
	if siteID == "" {
		return nil
	}
	targetIP := strings.TrimSpace(normIP)
	if targetIP == "" {
		targetIP = strings.TrimSpace(req.IP)
	}
	entry := store.PortScanHistoryEntry{
		ID:            newID("pscan"),
		SiteID:        siteID,
		CreatedAt:     time.Now().UTC().Format(time.RFC3339Nano),
		TargetIP:      targetIP,
		TargetCIDR:    strings.TrimSpace(meta.TargetCIDR),
		TaskID:        strings.TrimSpace(meta.TaskID),
		PortsExpr:     strings.TrimSpace(req.PortsExpr),
		IncludeCommon: req.IncludeCommonRiskPorts,
		TimeoutMS:     normTimeout,
		Concurrency:   normConc,
		Enhanced:      req.GrabBanners || req.Fingerprint || len(req.UDPProbePorts) > 0,
	}
	if resp != nil {
		entry.TargetIP = resp.IP
		entry.OpenCount = resp.Summary.OpenCount
		entry.CheckedCount = resp.Summary.CheckedCount
		entry.DurationMS = resp.DurationMS
		entry.Enhanced = resp.Enhanced
		entry.BannerCount = resp.Summary.BannerCount
		entry.FingerprintCount = resp.Summary.FingerprintCount
		entry.UDPProbeCount = resp.Summary.UDPProbeCount
		entry.UDPRespondedCount = resp.Summary.UDPRespondedCount
		raw, err := json.Marshal(resp)
		if err != nil {
			log.Printf("recordPortScanHistory: marshal response for site %s: %v", siteID, err)
			return nil
		}
		entry.Response = raw
	} else if scanErr != nil {
		entry.ErrorMessage = scanErr.Error()
	}
	return s.appendPortScanHistoryEntry(entry)
}

func (s *Service) recordPortScanHistory(siteID string, req portscan.ScanRequest, normIP string, normTimeout, normConc int, resp *portscan.ScanResponse, scanErr error) {
	s.recordPortScanHistoryWithMeta(siteID, req, normIP, normTimeout, normConc, resp, scanErr, portScanHistoryMeta{})
}

func (s *Service) recordProcNetHistory(siteID, mode string, resp *procnet.SnapshotResponse, collectErr error) {
	if siteID == "" {
		return
	}
	entry := store.ProcNetHistoryEntry{
		ID:        newID("pnet"),
		SiteID:    siteID,
		CreatedAt: time.Now().UTC().Format(time.RFC3339Nano),
		Mode:      mode,
	}
	if resp != nil {
		merged := *resp
		if merged.Mode == "" {
			merged.Mode = mode
		}
		if merged.Mode == procnet.ModeProc || merged.Mode == procnet.ModeNet {
			if prev, err := s.store.GetLatestSuccessfulProcNetHistory(context.Background(), siteID); err == nil && prev != nil && len(prev.Response) > 0 {
				var prevResp procnet.SnapshotResponse
				if json.Unmarshal(prev.Response, &prevResp) == nil {
					if merged.Mode == procnet.ModeProc && len(merged.Ports) == 0 && len(prevResp.Ports) > 0 {
						merged.Ports = prevResp.Ports
					}
					if merged.Mode == procnet.ModeNet && len(merged.Processes) == 0 && len(prevResp.Processes) > 0 {
						merged.Processes = prevResp.Processes
					}
					recomputeProcNetSummary(&merged)
				}
			}
		}
		entry.Mode = merged.Mode
		entry.OSName = merged.OS
		entry.Backend = merged.Backend
		entry.ProcessCount = merged.Summary.ProcessCount
		entry.PortCount = merged.Summary.PortCount
		entry.ListeningCount = merged.Summary.ListeningCount
		entry.EstablishedCount = merged.Summary.EstablishedCount
		entry.DurationMS = merged.DurationMS
		raw, err := json.Marshal(&merged)
		if err != nil {
			log.Printf("recordProcNetHistory: marshal response for site %s: %v", siteID, err)
			return
		}
		entry.Response = raw
	} else if collectErr != nil {
		entry.ErrorMessage = collectErr.Error()
	}
	if _, err := s.store.AppendProcNetHistory(context.Background(), entry, store.DefaultProcNetHistoryLimit); err != nil {
		log.Printf("recordProcNetHistory: persist history for site %s: %v", siteID, err)
	}
}

func (s *Service) recordJavaContainerHistory(siteID, action, targetSummary string, resp *javacontainer.SnapshotResponse, opErr error) {
	if siteID == "" {
		return
	}
	entry := store.JavaContainerHistoryEntry{
		ID:            newID("jcnt"),
		SiteID:        siteID,
		CreatedAt:     time.Now().UTC().Format(time.RFC3339Nano),
		Action:        action,
		TargetSummary: targetSummary,
	}
	if resp != nil {
		entry.ContainerType = resp.ContainerType
		entry.ServerInfo = resp.ServerInfo
		entry.TotalCount = resp.Summary.TotalCount
		entry.ServletCount = resp.Summary.ServletCount
		entry.FilterCount = resp.Summary.FilterCount
		entry.ListenerCount = resp.Summary.ListenerCount
		entry.ValveCount = resp.Summary.ValveCount
		entry.SuspiciousCount = resp.Summary.SuspiciousCount
		entry.DurationMS = resp.DurationMS
		raw, err := json.Marshal(resp)
		if err != nil {
			log.Printf("recordJavaContainerHistory: marshal response for site %s: %v", siteID, err)
			return
		}
		entry.Response = raw
	} else if opErr != nil {
		entry.ErrorMessage = opErr.Error()
	}
	if _, err := s.store.AppendJavaContainerHistory(context.Background(), entry, store.DefaultJavaContainerHistoryLimit); err != nil {
		log.Printf("recordJavaContainerHistory: persist history for site %s: %v", siteID, err)
	}
}

func (s *Service) recordDotNetContainerHistory(siteID, action, targetSummary string, resp *dotnetcontainer.SnapshotResponse, opErr error) {
	if siteID == "" {
		return
	}
	if _, err := s.store.GetSite(context.Background(), siteID); err != nil {
		return
	}
	entry := store.DotNetContainerHistoryEntry{
		ID:            newID("dcnt"),
		SiteID:        siteID,
		CreatedAt:     time.Now().UTC().Format(time.RFC3339Nano),
		Action:        action,
		TargetSummary: targetSummary,
	}
	if resp != nil {
		entry.ContainerType = resp.ContainerType
		entry.ServerInfo = resp.ServerInfo
		entry.TotalCount = resp.Summary.TotalCount
		entry.HTTPModuleCount = resp.Summary.HTTPModuleCount
		entry.HTTPHandlerCount = resp.Summary.HTTPHandlerCount
		entry.HTTPHandlerFactoryCount = resp.Summary.HTTPHandlerFactoryCount
		entry.MVCRouteCount = resp.Summary.MVCRouteCount
		entry.MVCControllerCount = resp.Summary.MVCControllerCount
		entry.MVCActionCount = resp.Summary.MVCActionCount
		entry.MVCFilterCount = resp.Summary.MVCFilterCount
		entry.VirtualPathProviderCount = resp.Summary.VirtualPathProviderCount
		entry.MiddlewareCount = resp.Summary.MiddlewareCount
		entry.EndpointCount = resp.Summary.EndpointCount
		entry.StartupFilterCount = resp.Summary.StartupFilterCount
		entry.SuspiciousCount = resp.Summary.SuspiciousCount
		entry.DurationMS = resp.DurationMS
		raw, err := json.Marshal(resp)
		if err != nil {
			log.Printf("recordDotNetContainerHistory: marshal response for site %s: %v", siteID, err)
			return
		}
		entry.Response = raw
	} else if opErr != nil {
		entry.ErrorMessage = opErr.Error()
	}
	if _, err := s.store.AppendDotNetContainerHistory(context.Background(), entry, store.DefaultDotNetContainerHistoryLimit); err != nil {
		log.Printf("recordDotNetContainerHistory: persist history for site %s: %v", siteID, err)
	}
}

func recomputeProcNetSummary(snap *procnet.SnapshotResponse) {
	if snap == nil {
		return
	}
	procByPID := make(map[int]string, len(snap.Processes))
	for _, p := range snap.Processes {
		procByPID[p.PID] = p.Name
	}
	portCountByPID := make(map[int]int)
	correlated := make(map[int]struct{})
	listening := 0
	established := 0
	for i := range snap.Ports {
		switch strings.ToUpper(strings.TrimSpace(snap.Ports[i].State)) {
		case "LISTEN", "LISTENING":
			listening++
		case "ESTABLISHED", "ESTAB":
			established++
		}
		if pid := snap.Ports[i].PID; pid > 0 {
			portCountByPID[pid]++
			if name, ok := procByPID[pid]; ok {
				correlated[pid] = struct{}{}
				if snap.Ports[i].Process == "" {
					snap.Ports[i].Process = name
				}
			}
		}
	}
	for i := range snap.Processes {
		snap.Processes[i].PortCount = portCountByPID[snap.Processes[i].PID]
	}
	snap.Summary = procnet.SnapshotSummary{
		ProcessCount:       len(snap.Processes),
		PortCount:          len(snap.Ports),
		ListeningCount:     listening,
		EstablishedCount:   established,
		CorrelatedPIDCount: len(correlated),
	}
}

func (s *Service) recordMCPHTTPRepeaterHistory(siteID string, req httprepeater.SendRequest, norm *httprepeater.NormalizedRequest, resp *httprepeater.SendResponse, sendErr error) {
	if siteID == "" {
		return
	}
	method := strings.ToUpper(strings.TrimSpace(req.Method))
	targetURL := strings.TrimSpace(req.URL)
	if norm != nil {
		method = norm.Method
		targetURL = norm.URL
	}
	if method == "" {
		method = "GET"
	}
	if targetURL == "" {
		return
	}
	insecureTLS := true
	if req.InsecureTLS != nil {
		insecureTLS = *req.InsecureTLS
	}
	draftPayload := map[string]any{
		"method":           method,
		"url":              targetURL,
		"query_params":     req.QueryParams,
		"headers":          req.Headers,
		"body_type":        req.BodyType,
		"body_text":        req.BodyText,
		"urlencoded":       req.URLEncoded,
		"form_data":        req.FormData,
		"auth":             req.Auth,
		"timeout_ms":       req.TimeoutMS,
		"follow_redirects": req.FollowRedirects,
		"insecure_tls":     insecureTLS,
		"max_body_bytes":   req.MaxBodyBytes,
	}
	draftRaw, err := json.Marshal(draftPayload)
	if err != nil {
		return
	}
	entry := store.HTTPRepeaterHistoryEntry{
		ID:        newID("hrep"),
		SiteID:    siteID,
		CreatedAt: time.Now().UTC().Format(time.RFC3339Nano),
		Method:    method,
		URL:       targetURL,
		Draft:     draftRaw,
	}
	if resp != nil {
		sc := resp.StatusCode
		dur := resp.DurationMS
		bs := resp.BodySize
		entry.URL = resp.URL
		entry.StatusCode = &sc
		entry.StatusText = resp.StatusText
		entry.DurationMS = &dur
		entry.BodySize = &bs
		if rawResp, rErr := json.Marshal(resp); rErr == nil {
			entry.Response = rawResp
		}
	} else if sendErr != nil {
		entry.ErrorCode = errorCodeOf(sendErr)
		entry.ErrorMessage = sendErr.Error()
	}
	if _, err := s.store.AppendHTTPRepeaterHistory(context.Background(), entry, store.DefaultHTTPRepeaterHistoryLimit); err != nil {
		log.Printf("recordMCPHTTPRepeaterHistory: persist history for site %s: %v", siteID, err)
	}
}

func (s *Service) recordPluginSnapshotCache(siteID string, resp *SitePluginsResponse) {
	if siteID == "" || resp == nil {
		return
	}
	raw, err := json.Marshal(resp)
	if err != nil {
		log.Printf("recordPluginSnapshotCache: marshal snapshot for site %s: %v", siteID, err)
		return
	}
	if err := s.store.UpsertPluginSnapshotCache(context.Background(), store.PluginSnapshotCacheEntry{
		SiteID:   siteID,
		CachedAt: time.Now().UTC().Format(time.RFC3339Nano),
		Snapshot: raw,
	}); err != nil {
		log.Printf("recordPluginSnapshotCache: persist snapshot for site %s: %v", siteID, err)
	}
}

func (s *Service) recordPluginActionHistory(siteID, action, pluginID, pluginVer string, durationMS int64, reqPayload, respPayload any, actionErr error) {
	if siteID == "" {
		return
	}
	entry := store.PluginActionHistoryEntry{
		ID:         newID("plgh"),
		SiteID:     siteID,
		CreatedAt:  time.Now().UTC().Format(time.RFC3339Nano),
		Action:     action,
		PluginID:   pluginID,
		PluginVer:  pluginVer,
		DurationMS: durationMS,
	}
	if reqPayload != nil {
		if raw, err := json.Marshal(reqPayload); err == nil {
			entry.Request = raw
		}
	}
	if respPayload != nil {
		if raw, err := json.Marshal(respPayload); err == nil {
			entry.Response = raw
		}
	}
	if actionErr != nil {
		entry.ErrorMessage = actionErr.Error()
	}
	if _, err := s.store.AppendPluginActionHistory(context.Background(), entry, store.DefaultPluginHistoryLimit); err != nil {
		log.Printf("recordPluginActionHistory: persist action for site %s: %v", siteID, err)
	}
}

// persistFileTransferSnapshot saves a transfer task record into SQLite for offline replay across restarts.
func (s *Service) persistFileTransferSnapshot(task FileTransferTask) {
	if s == nil || s.store == nil || task.ID == "" || task.SiteID == "" {
		return
	}
	raw, err := json.Marshal(task)
	if err != nil {
		log.Printf("persistFileTransferSnapshot: marshal task %s: %v", task.ID, err)
		return
	}
	if err := s.store.UpsertFileTransfer(context.Background(), store.FileTransferRecord{
		ID:        task.ID,
		SiteID:    task.SiteID,
		CreatedAt: task.CreatedAt,
		UpdatedAt: task.UpdatedAt,
		Task:      raw,
	}, store.DefaultFileTransferLimit); err != nil {
		log.Printf("persistFileTransferSnapshot: persist task %s: %v", task.ID, err)
	}
}

func validateOptionalJSONField(raw json.RawMessage, fieldName string) error {
	if len(raw) == 0 {
		return nil
	}
	if !json.Valid(raw) {
		return fmt.Errorf("%w: %s must be valid JSON", ErrInvalidInput, fieldName)
	}
	return nil
}
