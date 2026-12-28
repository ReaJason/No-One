package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"path"
	"strings"
	"sync"
	"time"

	"noone/internal/assets"
	"noone/internal/comm/handshake"
	"noone/internal/comm/ntlv"
	"noone/internal/comm/session"
	"noone/internal/httpdownload"
	"noone/internal/store"
)

const (
	httpDownloadConcurrencyPerSite = 2
	httpDownloadRPCTimeout         = 30 * time.Second
)

type HTTPDownloadRetryInput struct {
	Restart      bool
	MaxBytes     *int64
	AllowedRoots []string
}

type httpDownloadRuntime struct {
	state            httpdownload.TaskState
	params           httpdownload.Params
	actor            Actor
	ctx              context.Context
	cancel           context.CancelFunc
	cancelCh         chan struct{}
	cancelOnce       sync.Once
	done             chan struct{}
	cancelRequested  bool
	remoteDispatched bool
	remoteCanceling  bool
	finalized        bool
	baseEvents       []httpdownload.Event
	lastPersist      time.Time
	persistMu        sync.Mutex
}

type httpDownloadManager struct {
	svc    *Service
	ctx    context.Context
	cancel context.CancelFunc

	mu          sync.Mutex
	closed      bool
	storeClosed bool
	tasks       map[string]*httpDownloadRuntime
	sems        map[string]chan struct{}
}

func newHTTPDownloadManager(svc *Service) *httpDownloadManager {
	ctx, cancel := context.WithCancel(context.Background())
	m := &httpDownloadManager{
		svc:    svc,
		ctx:    ctx,
		cancel: cancel,
		tasks:  make(map[string]*httpDownloadRuntime),
		sems:   make(map[string]chan struct{}),
	}
	m.recoverInterrupted()
	return m
}

func httpDownloadTaskKey(siteID, taskID string) string {
	return siteID + "\x00" + taskID
}

func (m *httpDownloadManager) semaphore(siteID string) chan struct{} {
	m.mu.Lock()
	defer m.mu.Unlock()
	sem := m.sems[siteID]
	if sem == nil {
		sem = make(chan struct{}, httpDownloadConcurrencyPerSite)
		m.sems[siteID] = sem
	}
	return sem
}

func (m *httpDownloadManager) recoverInterrupted() {
	if m.svc == nil || m.svc.store == nil {
		return
	}
	records, err := m.svc.store.ListAllHTTPDownloadTasks(context.Background())
	if err != nil {
		return
	}
	now := nowRFC3339()
	for _, rec := range records {
		var state httpdownload.TaskState
		if json.Unmarshal(rec.Task, &state) != nil || state.ID == "" || state.SiteID == "" {
			continue
		}
		if !httpdownload.IsActiveStatus(state.Status) {
			continue
		}
		state.Status = httpdownload.StatusFailed
		state.ErrorCode = httpdownload.CodeInterrupted
		state.ErrorMessage = "download interrupted by application restart"
		state.CanRetry = true
		state.SpeedBytesPerSec = 0
		state.FinishedAt = now
		state.UpdatedAt = now
		state.Events = append(state.Events, httpdownload.Event{
			Timestamp: now,
			Level:     "error",
			Kind:      "interrupt",
			Message:   state.ErrorMessage,
			Data:      map[string]string{"error_code": httpdownload.CodeInterrupted},
		})
		m.persist(state)
	}
}

func (m *httpDownloadManager) persist(state httpdownload.TaskState) {
	if m.svc == nil || m.svc.store == nil {
		return
	}
	m.mu.Lock()
	closed := m.storeClosed
	m.mu.Unlock()
	if closed {
		return
	}
	state.PopulateDerivedFields()
	raw, err := json.Marshal(state)
	if err != nil {
		return
	}
	rec := store.HTTPDownloadTaskRecord{
		ID: state.ID, SiteID: state.SiteID, Status: state.Status, DestPath: state.Request.DestPath,
		CreatedAt: state.CreatedAt, UpdatedAt: state.UpdatedAt, Task: raw,
	}
	_ = m.svc.store.UpsertHTTPDownloadTask(context.Background(), rec, store.DefaultHTTPDownloadTaskLimit)
}

func (s *Service) HTTPDownloadPathOS(ctx context.Context, siteID string) (string, error) {
	site, err := s.validateHTTPDownloadSite(ctx, siteID)
	if err != nil {
		return "", err
	}
	return s.httpDownloadPathOSForSite(ctx, site), nil
}

func (s *Service) httpDownloadPathOSForSite(ctx context.Context, site *store.Site) string {
	pathOS, _ := s.detectHTTPDownloadPathOS(ctx, site)
	return pathOS
}

func (s *Service) detectHTTPDownloadPathOS(ctx context.Context, site *store.Site) (string, bool) {
	if site == nil {
		return "linux", false
	}
	if rec, err := s.store.GetLatestSnapshot(ctx, site.ID); err == nil && rec != nil && strings.TrimSpace(rec.BodyJSON) != "" {
		var snap struct {
			Host struct {
				OSFamily string `json:"os_family"`
				OSName   string `json:"os_name"`
			} `json:"host"`
			Filesystem struct {
				PathSeparator string `json:"path_separator"`
			} `json:"filesystem"`
		}
		if json.Unmarshal([]byte(rec.BodyJSON), &snap) == nil {
			osName := snap.Host.OSName
			if strings.TrimSpace(osName) == "" {
				osName = snap.Host.OSFamily
			}
			if family := assets.NormalizeOSFamily(osName, snap.Filesystem.PathSeparator); family != "" {
				if family == assets.OSWindows {
					return "windows", true
				}
				return "linux", true
			}
		}
	}
	if site.Capabilities != nil {
		if family := assets.NormalizeOSFamily(site.Capabilities.Runtime.OS, site.Capabilities.Runtime.PathSep); family != "" {
			if family == assets.OSWindows {
				return "windows", true
			}
			return "linux", true
		}
	}
	return "linux", false
}

func httpDownloadModeForSite(site *store.Site) string {
	if site == nil || (!strings.EqualFold(site.Runtime, "java") &&
		!strings.EqualFold(site.Runtime, "dotnet") && !strings.EqualFold(site.Runtime, "nodejs")) {
		return httpdownload.ModeChunked
	}
	if site.Capabilities == nil {
		return httpdownload.ModeChunked
	}
	caps := site.Capabilities.Capabilities
	if caps.MemoryResident && caps.LocalCacheStore != handshake.CacheNone {
		return httpdownload.ModeBackground
	}
	return httpdownload.ModeChunked
}

func normalizeHTTPDownloadDest(destPath, pathOS string) string {
	value := strings.TrimSpace(destPath)
	isWindows := httpdownload.PathOSIsWindows(pathOS)
	if isWindows {
		value = strings.ReplaceAll(value, "\\", "/")
	}
	for strings.Contains(value, "//") && !strings.HasPrefix(value, "//") {
		value = strings.ReplaceAll(value, "//", "/")
	}
	cleaned := path.Clean(value)
	if isWindows {
		return strings.ToLower(cleaned)
	}
	return cleaned
}

func (m *httpDownloadManager) activeDestConflictLocked(siteID, dest, pathOS, excludeTaskID string) bool {
	want := normalizeHTTPDownloadDest(dest, pathOS)
	for _, rt := range m.tasks {
		if rt.state.SiteID != siteID || rt.state.ID == excludeTaskID || !httpdownload.IsActiveStatus(rt.state.Status) {
			continue
		}
		if normalizeHTTPDownloadDest(rt.state.Request.DestPath, pathOS) == want {
			return true
		}
	}
	return false
}

func (s *Service) validateHTTPDownloadSite(ctx context.Context, siteID string) (*store.Site, error) {
	site, err := s.store.GetSite(ctx, siteID)
	if err != nil {
		return nil, err
	}
	if site.ArchivedAt != nil {
		return nil, ErrSiteArchived
	}
	if !httpdownload.RuntimeSupported(site.Runtime) {
		return nil, httpdownload.Errorf(httpdownload.CodeUnsupportedRuntime, "net.http_download is not available for runtime %q", site.Runtime)
	}
	return site, nil
}

func parseHTTPDownloadArgs(raw map[string]string, action, pathOS string) (httpdownload.Params, error) {
	args := make(map[string]string, len(raw)+1)
	maps.Copy(args, raw)
	if strings.TrimSpace(action) != "" {
		args["action"] = action
	}
	params, err := httpdownload.ParseArgs(args, pathOS)
	if err != nil {
		return httpdownload.Params{}, err
	}
	return params, nil
}

func (s *Service) StartHTTPDownload(ctx context.Context, actor Actor, siteID string, raw map[string]string) (*httpdownload.TaskState, error) {
	site, err := s.validateHTTPDownloadSite(ctx, siteID)
	if err != nil {
		return nil, err
	}
	pathOS, knownOS := s.detectHTTPDownloadPathOS(ctx, site)
	if !knownOS && httpdownload.IsWindowsAbsolutePath(raw["dest_path"]) {
		pathOS = "windows"
	}
	params, err := parseHTTPDownloadArgs(raw, httpdownload.ActionStart, pathOS)
	if err != nil {
		return nil, err
	}
	taskID := params.TaskID
	if taskID == "" {
		taskID, err = httpdownload.GenerateTaskID()
		if err != nil {
			return nil, err
		}
	} else {
		if _, existingErr := s.store.GetHTTPDownloadTask(ctx, site.ID, taskID); existingErr == nil {
			return nil, httpdownload.Errorf(httpdownload.CodeAlreadyExists, "download task %q already exists", taskID)
		}
	}
	params.TaskID = taskID
	params.Action = httpdownload.ActionStart
	now := nowRFC3339()
	state := httpdownload.TaskState{
		ID: taskID, SiteID: site.ID, Status: httpdownload.StatusQueued, Mode: httpDownloadModeForSite(site),
		Request: params.Snapshot(), PartPath: httpdownload.PartPath(params.DestPath, taskID),
		TotalBytes: params.ExpectedTotalBytes, TotalBytesKnown: params.ExpectedTotalBytes > 0,
		CreatedAt: now, UpdatedAt: now,
	}
	state.PopulateDerivedFields()
	m := s.httpDownloads
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return nil, store.ErrNotFound
	}
	if existing := m.tasks[httpDownloadTaskKey(site.ID, taskID)]; existing != nil {
		active := httpdownload.IsActiveStatus(existing.state.Status) || !existing.finalized
		m.mu.Unlock()
		if active {
			return nil, httpdownload.Errorf(httpdownload.CodeTaskInProgress, "download task %q is already active", taskID)
		}
		return nil, httpdownload.Errorf(httpdownload.CodeAlreadyExists, "download task %q already exists", taskID)
	}
	if m.activeDestConflictLocked(site.ID, params.DestPath, pathOS, "") {
		m.mu.Unlock()
		return nil, httpdownload.NewError(httpdownload.CodeTaskInProgress, "another active download already targets this destination")
	}
	rt := &httpDownloadRuntime{
		state: state, params: params, actor: actor, cancelCh: make(chan struct{}), done: make(chan struct{}),
	}
	rt.ctx, rt.cancel = context.WithCancel(m.ctx)
	m.tasks[httpDownloadTaskKey(site.ID, taskID)] = rt
	m.mu.Unlock()
	m.persistRuntime(rt)
	m.enqueue(rt)
	s.logHTTPDownloadActivity(ctx, actor, site.ID, "net.http_download.start", params.DestPath, "allow", "queued", state, ScopeFileWrite)
	return &state, nil
}

func (s *Service) ProbeHTTPDownload(ctx context.Context, actor Actor, siteID string, raw map[string]string) (*httpdownload.ProbeResult, error) {
	site, err := s.validateHTTPDownloadSite(ctx, siteID)
	if err != nil {
		return nil, err
	}
	pathOS := s.httpDownloadPathOSForSite(ctx, site)
	params, err := parseHTTPDownloadArgs(raw, httpdownload.ActionProbe, pathOS)
	if err != nil {
		return nil, err
	}
	args := params.ToArgs()
	delete(args, "slice_bytes")
	delete(args, "slice_ms")
	args["action"] = httpdownload.ActionProbe
	probeAuditState := httpdownload.TaskState{Request: params.Snapshot()}
	resp, duration, err := s.invokeHTTPDownloadPlugin(ctx, site.ID, args, httpDownloadTimeoutForParams(params), nil)
	if err != nil {
		s.logHTTPDownloadActivity(ctx, actor, site.ID, "net.http_download.probe", params.URL, "deny", errorCodeOf(err), probeAuditState, ScopePluginManage)
		return nil, err
	}
	result, err := resp.Probe(params.URL, duration.Milliseconds())
	if err != nil {
		return nil, err
	}
	if !resp.OK {
		code := httpDownloadCode(resp.ErrorCode, httpdownload.CodeNetworkError)
		msg := resp.ErrorMessage
		location := ""
		for _, hdr := range result.ResponseHeaders {
			if strings.EqualFold(hdr.Name, "Location") && strings.TrimSpace(hdr.Value) != "" {
				location = strings.TrimSpace(hdr.Value)
				break
			}
		}
		if location != "" && !strings.Contains(msg, location) {
			if msg == "" {
				msg = "Location: " + location
			} else {
				msg = msg + "; Location: " + location
			}
		}
		probeAuditState.HTTPStatus = result.StatusCode
		probeAuditState.ErrorCode = code
		probeAuditState.ErrorMessage = msg
		s.logHTTPDownloadActivity(ctx, actor, site.ID, "net.http_download.probe", params.URL, "deny", code, probeAuditState, ScopePluginManage)
		return nil, &httpdownload.Error{
			Code:       code,
			Message:    msg,
			HTTPStatus: result.StatusCode,
			Location:   location,
			Headers:    result.ResponseHeaders,
		}
	}
	s.logHTTPDownloadActivity(ctx, actor, site.ID, "net.http_download.probe", params.URL, "allow", "ok", probeAuditState, ScopePluginManage)
	return &result, nil
}

func httpDownloadCode(code, fallback string) string {
	if strings.TrimSpace(code) != "" {
		return strings.TrimSpace(code)
	}
	return fallback
}

func (m *httpDownloadManager) enqueue(rt *httpDownloadRuntime) {
	go m.runTask(rt)
}

func (m *httpDownloadManager) runTask(rt *httpDownloadRuntime) {
	defer func() {
		rt.cancel()
		close(rt.done)
	}()
	sem := m.semaphore(m.taskSnapshot(rt).SiteID)
	select {
	case sem <- struct{}{}:
	case <-rt.cancelCh:
		m.handleCancellation(rt)
		return
	case <-m.ctx.Done():
		m.finishTask(rt, httpdownload.StatusFailed, httpdownload.CodeInterrupted, "download interrupted during shutdown", true)
		return
	}
	defer func() { <-sem }()

	if m.isCancelRequested(rt) {
		m.handleCancellation(rt)
		return
	}
	if m.ctx.Err() != nil {
		m.finishTask(rt, httpdownload.StatusFailed, httpdownload.CodeInterrupted, "download interrupted during shutdown", true)
		return
	}
	if !m.markRunning(rt) {
		if m.isCancelRequested(rt) {
			m.handleCancellation(rt)
			return
		}
		m.finishTask(rt, httpdownload.StatusFailed, httpdownload.CodeInterrupted, "download interrupted during shutdown", true)
		return
	}
	if m.taskSnapshot(rt).Mode == httpdownload.ModeBackground {
		m.runBackground(rt)
		return
	}
	m.runChunked(rt)
}

func (m *httpDownloadManager) isCancelRequested(rt *httpDownloadRuntime) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return rt.cancelRequested
}

func (m *httpDownloadManager) markRunning(rt *httpDownloadRuntime) bool {
	now := nowRFC3339()
	m.mu.Lock()
	if rt.finalized || rt.cancelRequested || rt.state.Status != httpdownload.StatusQueued {
		m.mu.Unlock()
		return false
	}
	rt.state.Status = httpdownload.StatusRunning
	if rt.state.StartedAt == "" {
		rt.state.StartedAt = now
	}
	rt.state.UpdatedAt = now
	m.mu.Unlock()
	m.persistRuntime(rt)
	return true
}

func (m *httpDownloadManager) markRemoteDispatched(rt *httpDownloadRuntime) {
	m.mu.Lock()
	rt.remoteDispatched = true
	m.mu.Unlock()
}

func (m *httpDownloadManager) wasRemoteDispatched(rt *httpDownloadRuntime) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return rt.remoteDispatched
}

func (m *httpDownloadManager) handleCancellation(rt *httpDownloadRuntime) {
	if m.ctx.Err() != nil {
		m.finishTask(rt, httpdownload.StatusFailed, httpdownload.CodeInterrupted, "download interrupted during shutdown", true)
		return
	}
	if m.wasRemoteDispatched(rt) && m.claimRemoteCancel(rt) {
		if completed, completedState := m.cancelRemoteTask(rt); completed {
			m.mu.Lock()
			if !rt.finalized {
				mergeHTTPDownloadState(&rt.state, completedState, rt.baseEvents)
				rt.cancelRequested = false
			}
			m.mu.Unlock()
			m.finishTaskSuccess(rt)
			return
		}
	}
	m.finishTask(rt, httpdownload.StatusCanceled, httpdownload.CodeCanceled, "download canceled", true)
}

func (m *httpDownloadManager) finishTask(rt *httpDownloadRuntime, status, code, message string, canRetry bool) {
	now := nowRFC3339()
	m.mu.Lock()
	if rt.finalized {
		m.mu.Unlock()
		return
	}
	rt.finalized = true
	finalState := rt.state
	finalState.Status = status
	finalState.ErrorCode = code
	finalState.ErrorMessage = message
	finalState.CanRetry = canRetry
	finalState.SpeedBytesPerSec = 0
	finalState.FinishedAt = now
	finalState.UpdatedAt = now
	finalState.Events = append([]httpdownload.Event(nil), rt.state.Events...)
	if code != "" && code != httpdownload.CodeCanceled {
		finalState.Events = append(finalState.Events, httpdownload.Event{
			Timestamp: now, Level: "error", Kind: "error", Message: message,
			Data: map[string]string{"error_code": code},
		})
	}
	m.mu.Unlock()

	rt.persistMu.Lock()
	m.persist(finalState)
	rt.persistMu.Unlock()

	m.mu.Lock()
	rt.state = finalState
	key := httpDownloadTaskKey(finalState.SiteID, finalState.ID)
	if m.tasks[key] == rt {
		delete(m.tasks, key)
	}
	m.mu.Unlock()

	m.logTerminalActivity(rt, code, finalState)
}

func (m *httpDownloadManager) logTerminalActivity(rt *httpDownloadRuntime, code string, state httpdownload.TaskState) {
	m.mu.Lock()
	closed := m.storeClosed
	m.mu.Unlock()
	if closed {
		return
	}
	m.svc.logHTTPDownloadActivity(context.Background(), rt.actor, state.SiteID, "net.http_download", state.Request.DestPath, "allow", code, state, ScopeFileWrite)
}

func (m *httpDownloadManager) mergePluginState(rt *httpDownloadRuntime, from httpdownload.TaskState) httpdownload.TaskState {
	m.mu.Lock()
	defer m.mu.Unlock()
	if rt.finalized {
		return rt.state
	}
	if rt.cancelRequested {
		from.Status = httpdownload.StatusCanceling
	}
	prevStatus := rt.state.Status
	mergeHTTPDownloadState(&rt.state, from, rt.baseEvents)
	if rt.state.Mode == httpdownload.ModeChunked {
		rt.baseEvents = append([]httpdownload.Event(nil), rt.state.Events...)
	}
	snap := rt.state
	if httpdownload.IsTerminalStatus(snap.Status) && httpdownload.IsActiveStatus(prevStatus) {
		rt.state.Status = prevStatus
	}
	return snap
}

func mergeHTTPDownloadEvents(base, current, incoming []httpdownload.Event) []httpdownload.Event {
	out := make([]httpdownload.Event, 0, len(base)+len(incoming))
	seen := make(map[string]struct{}, len(base)+len(current)+len(incoming))
	appendUnique := func(items []httpdownload.Event) {
		for _, item := range items {
			key := item.Timestamp + "\x00" + item.Kind + "\x00" + item.Message
			if _, ok := seen[key]; ok {
				continue
			}
			seen[key] = struct{}{}
			out = append(out, item)
		}
	}
	appendUnique(base)
	appendUnique(incoming)
	if len(out) > 200 {
		out = out[len(out)-200:]
	}
	return out
}

func mergeHTTPDownloadState(dst *httpdownload.TaskState, src httpdownload.TaskState, baseEvents []httpdownload.Event) {
	if src.Status != "" {
		dst.Status = src.Status
	}
	dst.BytesDownloaded = src.BytesDownloaded
	dst.TotalBytes = src.TotalBytes
	dst.TotalBytesKnown = src.TotalBytesKnown
	dst.NextOffset = src.NextOffset
	dst.SliceCompleted = src.SliceCompleted
	dst.CanRetry = src.CanRetry
	dst.ResumeInvalidated = src.ResumeInvalidated
	dst.HTTPStatus = src.HTTPStatus
	dst.FinalURL = src.FinalURL
	dst.ResponseHeaders = append([]httpdownload.HeaderEntry(nil), src.ResponseHeaders...)
	dst.Redirects = append([]httpdownload.RedirectHop(nil), src.Redirects...)
	dst.AcceptRanges = src.AcceptRanges
	dst.ETag = src.ETag
	dst.LastModified = src.LastModified
	dst.SHA256 = src.SHA256
	dst.ChecksumVerified = src.ChecksumVerified
	dst.ErrorCode = src.ErrorCode
	dst.ErrorMessage = src.ErrorMessage
	dst.Events = mergeHTTPDownloadEvents(baseEvents, dst.Events, src.Events)
	dst.SpeedBytesPerSec = src.SpeedBytesPerSec
	if src.PartPath != "" {
		dst.PartPath = src.PartPath
	}
	if src.StartedAt != "" {
		dst.StartedAt = src.StartedAt
	}
	if src.FinishedAt != "" {
		dst.FinishedAt = src.FinishedAt
	}
	if src.UpdatedAt != "" {
		dst.UpdatedAt = src.UpdatedAt
	}
}

func (m *httpDownloadManager) persistProgress(rt *httpDownloadRuntime, force bool) {
	now := time.Now()
	m.mu.Lock()
	if !force && now.Sub(rt.lastPersist) < 500*time.Millisecond {
		m.mu.Unlock()
		return
	}
	rt.lastPersist = now
	m.mu.Unlock()
	m.persistRuntime(rt)
}

func (m *httpDownloadManager) persistRuntime(rt *httpDownloadRuntime) {
	rt.persistMu.Lock()
	defer rt.persistMu.Unlock()
	m.mu.Lock()
	if rt.finalized {
		m.mu.Unlock()
		return
	}
	state := rt.state
	m.mu.Unlock()
	m.persist(state)
}

func (m *httpDownloadManager) baseControlArgs(rt *httpDownloadRuntime, action string) map[string]string {
	state := m.taskSnapshot(rt)
	args := map[string]string{
		"action":               action,
		"task_id":              state.ID,
		"dest_path":            state.Request.DestPath,
		"url":                  state.Request.URL,
		"headers":              httpdownload.HeaderLines(state.Request.Headers),
		"follow_redirects":     httpdownload.BoolArg(state.Request.FollowRedirects),
		"max_redirects":        fmt.Sprintf("%d", state.Request.MaxRedirects),
		"connect_timeout_ms":   fmt.Sprintf("%d", state.Request.ConnectTimeoutMS),
		"read_timeout_ms":      fmt.Sprintf("%d", state.Request.ReadTimeoutMS),
		"verify_tls":           httpdownload.BoolArg(state.Request.VerifyTLS),
		"proxy_url":            state.Request.ProxyURL,
		"proxy_username":       state.Request.ProxyUsername,
		"proxy_password":       state.Request.ProxyPassword,
		"allowed_roots":        strings.Join(state.Request.AllowedRoots, "\n"),
		"expected_total_bytes": fmt.Sprintf("%d", state.TotalBytes),
		"resume_etag":          state.ETag,
		"resume_last_modified": state.LastModified,
	}
	if state.Mode == httpdownload.ModeChunked {
		args["slice_bytes"] = fmt.Sprintf("%d", state.Request.SliceBytes)
		args["slice_ms"] = fmt.Sprintf("%d", state.Request.SliceMS)
	}
	return args
}

func (m *httpDownloadManager) taskSnapshot(rt *httpDownloadRuntime) httpdownload.TaskState {
	m.mu.Lock()
	defer m.mu.Unlock()
	return rt.state
}

func (m *httpDownloadManager) claimRemoteCancel(rt *httpDownloadRuntime) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if rt.remoteCanceling {
		return false
	}
	rt.remoteCanceling = true
	return true
}

func (m *httpDownloadManager) cancelRemoteTask(rt *httpDownloadRuntime) (bool, httpdownload.TaskState) {
	state := m.taskSnapshot(rt)
	args := m.baseControlArgs(rt, httpdownload.ActionCancel)
	var cacheOpt *bool
	if state.Mode == httpdownload.ModeBackground {
		cacheOpt = new(true)
	}
	resp, _, err := m.svc.invokeHTTPDownloadPlugin(m.ctx, state.SiteID, args, 5*time.Second, cacheOpt)
	if err != nil {
		if state.Mode == httpdownload.ModeBackground {
			chunkArgs := m.baseControlArgs(rt, httpdownload.ActionCancel)
			chunkArgs["slice_bytes"] = fmt.Sprintf("%d", max(state.Request.SliceBytes, httpdownload.DefaultSliceBytes))
			chunkArgs["slice_ms"] = fmt.Sprintf("%d", max(state.Request.SliceMS, httpdownload.DefaultSliceMS))
			_, _, _ = m.svc.invokeHTTPDownloadPlugin(m.ctx, state.SiteID, chunkArgs, 5*time.Second, new(false))
		}
		return false, httpdownload.TaskState{}
	}
	if !resp.OK && resp.ErrorCode == httpdownload.CodeTaskNotFound {
		if state.Mode == httpdownload.ModeBackground {
			chunkArgs := m.baseControlArgs(rt, httpdownload.ActionCancel)
			chunkArgs["slice_bytes"] = fmt.Sprintf("%d", max(state.Request.SliceBytes, httpdownload.DefaultSliceBytes))
			chunkArgs["slice_ms"] = fmt.Sprintf("%d", max(state.Request.SliceMS, httpdownload.DefaultSliceMS))
			_, _, _ = m.svc.invokeHTTPDownloadPlugin(m.ctx, state.SiteID, chunkArgs, 5*time.Second, new(false))
		}
		return false, httpdownload.TaskState{}
	}
	if resp.Status == httpdownload.StatusCompleted {
		if task, taskErr := resp.Task(); taskErr == nil {
			return true, task
		}
	}
	if resp.Status == httpdownload.StatusCanceled || resp.Status == httpdownload.StatusFailed {
		return false, httpdownload.TaskState{}
	}
	if state.Mode != httpdownload.ModeBackground {
		return false, httpdownload.TaskState{}
	}
	deadline := time.Now().Add(6 * time.Second)
	for time.Now().Before(deadline) {
		statusArgs := m.baseControlArgs(rt, httpdownload.ActionStatus)
		statusResp, _, statusErr := m.svc.invokeHTTPDownloadPlugin(m.ctx, state.SiteID, statusArgs, 5*time.Second, new(true))
		if statusErr != nil {
			return false, httpdownload.TaskState{}
		}
		if !statusResp.OK {
			if statusResp.ErrorCode == httpdownload.CodeTaskNotFound {
				chunkArgs := m.baseControlArgs(rt, httpdownload.ActionCancel)
				chunkArgs["slice_bytes"] = fmt.Sprintf("%d", max(state.Request.SliceBytes, httpdownload.DefaultSliceBytes))
				chunkArgs["slice_ms"] = fmt.Sprintf("%d", max(state.Request.SliceMS, httpdownload.DefaultSliceMS))
				_, _, _ = m.svc.invokeHTTPDownloadPlugin(m.ctx, state.SiteID, chunkArgs, 5*time.Second, new(false))
				return false, httpdownload.TaskState{}
			}
			return false, httpdownload.TaskState{}
		}
		if task, stateErr := statusResp.Task(); stateErr == nil && httpdownload.IsTerminalStatus(task.Status) {
			if task.Status == httpdownload.StatusCompleted {
				return true, task
			}
			return false, httpdownload.TaskState{}
		}
		select {
		case <-m.ctx.Done():
			return false, httpdownload.TaskState{}
		case <-time.After(150 * time.Millisecond):
		}
	}
	return false, httpdownload.TaskState{}
}

func (m *httpDownloadManager) runBackground(rt *httpDownloadRuntime) {
	stateSnap := m.taskSnapshot(rt)
	args := m.baseControlArgs(rt, httpdownload.ActionStart)
	args["resume"] = httpdownload.BoolArg(rt.params.Resume)
	args["restart"] = httpdownload.BoolArg(rt.params.Restart)
	args["max_bytes"] = fmt.Sprintf("%d", rt.params.MaxBytes)
	args["expected_sha256"] = rt.params.ExpectedSHA256
	args["overwrite"] = httpdownload.BoolArg(rt.params.Overwrite)
	args["create_parents"] = httpdownload.BoolArg(rt.params.CreateParents)
	args["expected_total_bytes"] = fmt.Sprintf("%d", rt.params.ExpectedTotalBytes)
	args["resume_etag"] = rt.params.ResumeETag
	args["resume_last_modified"] = rt.params.ResumeLastModified
	m.markRemoteDispatched(rt)
	resp, _, err := m.svc.invokeHTTPDownloadPlugin(rt.ctx, stateSnap.SiteID, args, httpDownloadTimeoutForParams(rt.params), new(true))
	if err != nil {
		m.handleRunError(rt, err.Error())
		return
	}
	if m.isCancelRequested(rt) {
		m.handleCancellation(rt)
		return
	}
	if !resp.OK {
		if m.isCancelRequested(rt) {
			m.handleCancellation(rt)
			return
		}
		m.handlePluginFailure(rt, resp)
		return
	}
	if task, taskErr := resp.Task(); taskErr == nil {
		state := m.mergePluginState(rt, task)
		if httpdownload.IsTerminalStatus(state.Status) {
			m.finishFromPluginTerminal(rt, state)
			return
		}
		m.persistProgress(rt, true)
	}
	m.pollBackground(rt)
}

func (m *httpDownloadManager) pollBackground(rt *httpDownloadRuntime) {
	interval := 500 * time.Millisecond
	polls := 0
	lastBytes := int64(-1)
	for {
		select {
		case <-rt.cancelCh:
			m.handleCancellation(rt)
			return
		case <-m.ctx.Done():
			m.finishTask(rt, httpdownload.StatusFailed, httpdownload.CodeInterrupted, "download interrupted during shutdown", true)
			return
		case <-time.After(interval):
		}
		args := m.baseControlArgs(rt, httpdownload.ActionStatus)
		resp, _, err := m.svc.invokeHTTPDownloadPlugin(rt.ctx, m.taskSnapshot(rt).SiteID, args, 10*time.Second, new(true))
		if err != nil {
			if m.ctx.Err() != nil {
				m.finishTask(rt, httpdownload.StatusFailed, httpdownload.CodeInterrupted, "download interrupted during shutdown", true)
				return
			}
			if m.isCancelRequested(rt) {
				m.handleCancellation(rt)
				return
			}
			m.handleRunError(rt, err.Error())
			return
		}
		if !resp.OK {
			if m.isCancelRequested(rt) {
				m.handleCancellation(rt)
				return
			}
			if resp.ErrorCode == httpdownload.CodeTaskNotFound {
				m.finishTask(rt, httpdownload.StatusFailed, httpdownload.CodeInterrupted, resp.ErrorMessage, true)
				return
			}
			m.handlePluginFailure(rt, resp)
			return
		}
		task, taskErr := resp.Task()
		if taskErr != nil {
			m.handleRunError(rt, taskErr.Error())
			return
		}
		if m.isCancelRequested(rt) {
			m.handleCancellation(rt)
			return
		}
		state := m.mergePluginState(rt, task)
		if httpdownload.IsTerminalStatus(state.Status) {
			m.finishFromPluginTerminal(rt, state)
			return
		}
		m.persistProgress(rt, false)
		polls++
		if state.BytesDownloaded != lastBytes {
			lastBytes = state.BytesDownloaded
			interval = 500 * time.Millisecond
		} else if polls%8 == 0 && interval < 5*time.Second {
			interval += 500 * time.Millisecond
		}
	}
}

func (m *httpDownloadManager) runChunked(rt *httpDownloadRuntime) {
	firstSlice := true
	lastOffset := int64(-1)
	stagnant := 0
	for {
		select {
		case <-rt.cancelCh:
			m.handleCancellation(rt)
			return
		case <-m.ctx.Done():
			m.finishTask(rt, httpdownload.StatusFailed, httpdownload.CodeInterrupted, "download interrupted during shutdown", true)
			return
		default:
		}
		stateSnap := m.taskSnapshot(rt)
		args := m.baseControlArgs(rt, httpdownload.ActionStart)
		args["slice_bytes"] = fmt.Sprintf("%d", rt.params.SliceBytes)
		args["slice_ms"] = fmt.Sprintf("%d", rt.params.SliceMS)
		args["max_bytes"] = fmt.Sprintf("%d", rt.params.MaxBytes)
		args["expected_sha256"] = rt.params.ExpectedSHA256
		args["overwrite"] = httpdownload.BoolArg(rt.params.Overwrite)
		args["create_parents"] = httpdownload.BoolArg(rt.params.CreateParents)
		if firstSlice {
			args["resume"] = httpdownload.BoolArg(rt.params.Resume)
			args["restart"] = httpdownload.BoolArg(rt.params.Restart)
			args["resume_etag"] = rt.params.ResumeETag
			args["resume_last_modified"] = rt.params.ResumeLastModified
			args["expected_total_bytes"] = fmt.Sprintf("%d", rt.params.ExpectedTotalBytes)
		} else {
			args["resume"] = "1"
			args["restart"] = "0"
			args["resume_etag"] = stateSnap.ETag
			args["resume_last_modified"] = stateSnap.LastModified
			args["expected_total_bytes"] = fmt.Sprintf("%d", stateSnap.TotalBytes)
		}
		m.markRemoteDispatched(rt)
		resp, _, err := m.svc.invokeHTTPDownloadPlugin(rt.ctx, stateSnap.SiteID, args, httpDownloadTimeoutForParams(rt.params), nil)
		if err != nil {
			if m.ctx.Err() != nil {
				m.finishTask(rt, httpdownload.StatusFailed, httpdownload.CodeInterrupted, "download interrupted during shutdown", true)
				return
			}
			if m.isCancelRequested(rt) {
				m.handleCancellation(rt)
				return
			}
			m.handleRunError(rt, err.Error())
			return
		}
		firstSlice = false
		if !resp.OK {
			if m.isCancelRequested(rt) {
				m.handleCancellation(rt)
				return
			}
			m.handlePluginFailure(rt, resp)
			return
		}
		task, taskErr := resp.Task()
		if taskErr != nil {
			m.handleRunError(rt, taskErr.Error())
			return
		}
		if m.isCancelRequested(rt) {
			m.handleCancellation(rt)
			return
		}
		state := m.mergePluginState(rt, task)
		if httpdownload.IsTerminalStatus(state.Status) {
			m.finishFromPluginTerminal(rt, state)
			return
		}
		m.persistProgress(rt, false)
		nextOffset := max(state.NextOffset, state.BytesDownloaded)
		if nextOffset <= lastOffset {
			stagnant++
		} else {
			stagnant = 0
		}
		lastOffset = nextOffset
		if stagnant >= 2 {
			m.finishTask(rt, httpdownload.StatusFailed, httpdownload.CodeIOError, "download slice made no forward progress", true)
			return
		}
	}
}

func (m *httpDownloadManager) finishFromPluginTerminal(rt *httpDownloadRuntime, state httpdownload.TaskState) {
	if m.isCancelRequested(rt) {
		m.handleCancellation(rt)
		return
	}
	if state.Status == httpdownload.StatusCompleted {
		m.finishTaskSuccess(rt)
		return
	}
	m.finishTask(rt, state.Status, state.ErrorCode, state.ErrorMessage, state.CanRetry)
}

func (m *httpDownloadManager) finishTaskSuccess(rt *httpDownloadRuntime) {
	now := nowRFC3339()
	m.mu.Lock()
	if rt.finalized {
		m.mu.Unlock()
		return
	}
	if rt.cancelRequested {
		m.mu.Unlock()
		m.handleCancellation(rt)
		return
	}
	rt.finalized = true
	finalState := rt.state
	finalState.Status = httpdownload.StatusCompleted
	finalState.ErrorCode = ""
	finalState.ErrorMessage = ""
	finalState.CanRetry = false
	finalState.SpeedBytesPerSec = 0
	finalState.FinishedAt = now
	finalState.UpdatedAt = now
	finalState.Events = append([]httpdownload.Event(nil), rt.state.Events...)
	m.mu.Unlock()

	rt.persistMu.Lock()
	m.persist(finalState)
	rt.persistMu.Unlock()

	m.mu.Lock()
	rt.state = finalState
	key := httpDownloadTaskKey(finalState.SiteID, finalState.ID)
	if m.tasks[key] == rt {
		delete(m.tasks, key)
	}
	m.mu.Unlock()

	m.logTerminalActivity(rt, "completed", finalState)
}

func (m *httpDownloadManager) handlePluginFailure(rt *httpDownloadRuntime, resp httpdownload.PluginResponse) {
	if task, err := resp.Task(); err == nil && task.ID != "" {
		state := m.mergePluginState(rt, task)
		if state.Status != "" && state.Status != httpdownload.StatusRunning && state.Status != httpdownload.StatusQueued {
			m.finishFromPluginTerminal(rt, state)
			return
		}
	}
	code := httpDownloadCode(resp.ErrorCode, httpdownload.CodeIOError)
	canRetry := resp.CanRetry || code == httpdownload.CodeCanceled || code == httpdownload.CodeInterrupted ||
		code == httpdownload.CodeResumeInvalidated || code == httpdownload.CodeMaxBytesExceeded ||
		code == httpdownload.CodeChecksumMismatch || code == httpdownload.CodeNetworkError ||
		code == httpdownload.CodeTimeout || code == httpdownload.CodeTLSFailed ||
		code == httpdownload.CodeProxyConnectFailed
	status := httpdownload.StatusFailed
	if code == httpdownload.CodeCanceled {
		status = httpdownload.StatusCanceled
	}
	m.finishTask(rt, status, code, resp.ErrorMessage, canRetry)
}

func (m *httpDownloadManager) handleRunError(rt *httpDownloadRuntime, message string) {
	if m.isCancelRequested(rt) {
		m.handleCancellation(rt)
		return
	}
	if m.ctx.Err() != nil {
		m.finishTask(rt, httpdownload.StatusFailed, httpdownload.CodeInterrupted, "download interrupted during shutdown", true)
		return
	}
	m.finishTask(rt, httpdownload.StatusFailed, httpdownload.CodeNetworkError, message, true)
}

func (s *Service) CancelHTTPDownload(ctx context.Context, actor Actor, siteID, taskID string) (*httpdownload.TaskState, error) {
	return s.CancelHTTPDownloadWithRoots(ctx, actor, siteID, taskID, nil)
}

func (s *Service) CancelHTTPDownloadWithRoots(ctx context.Context, actor Actor, siteID, taskID string, allowedRoots []string) (*httpdownload.TaskState, error) {
	site, err := s.validateHTTPDownloadSite(ctx, siteID)
	if err != nil {
		return nil, err
	}
	state, err := s.GetHTTPDownload(ctx, siteID, taskID)
	if err != nil {
		return nil, err
	}
	if httpdownload.IsTerminalStatus(state.Status) {
		s.logHTTPDownloadActivity(ctx, actor, siteID, "net.http_download.cancel", state.Request.DestPath, "deny", httpdownload.CodeInvalidArgument, *state, ScopeFileWrite)
		return nil, httpdownload.NewError(httpdownload.CodeInvalidArgument, "download task is not active")
	}
	pathOS := s.httpDownloadPathOSForSite(ctx, site)
	if len(allowedRoots) > 0 {
		isWindows := httpdownload.PathOSIsWindows(pathOS)
		if err := httpdownload.ValidateAllowedRootsForOS(allowedRoots, isWindows); err != nil {
			return nil, err
		}
		if err := httpdownload.ValidateDestAllowedRootsForOS(state.Request.DestPath, allowedRoots, isWindows); err != nil {
			return nil, err
		}
	}
	m := s.httpDownloads
	if m == nil {
		return nil, httpdownload.NewError(httpdownload.CodeInterrupted, "download manager is unavailable")
	}
	rt := m.runtimeFor(siteID, taskID)
	if rt == nil {
		m.finishTask(&httpDownloadRuntime{
			state: *state, actor: actor, cancelCh: make(chan struct{}), done: make(chan struct{}),
		}, httpdownload.StatusFailed, httpdownload.CodeInterrupted, "download task is no longer active on the target", true)
		updated, getErr := s.GetHTTPDownload(ctx, siteID, taskID)
		return updated, getErr
	}
	m.mu.Lock()
	if rt.finalized || httpdownload.IsTerminalStatus(rt.state.Status) {
		stateCopy := rt.state
		m.mu.Unlock()
		stateCopy.PopulateDerivedFields()
		return &stateCopy, nil
	}
	rt.cancelRequested = true
	if rt.state.Status != httpdownload.StatusCanceling {
		rt.state.Status = httpdownload.StatusCanceling
		rt.state.UpdatedAt = nowRFC3339()
	}
	rt.cancelOnce.Do(func() { close(rt.cancelCh) })
	stateCopy := rt.state
	m.mu.Unlock()
	rt.cancel()
	m.persistRuntime(rt)
	s.logHTTPDownloadActivity(ctx, actor, siteID, "net.http_download.cancel", stateCopy.Request.DestPath, "allow", "canceling", stateCopy, ScopeFileWrite)
	select {
	case <-rt.done:
	case <-ctx.Done():
	}
	finishCtx := context.WithoutCancel(ctx)
	return s.GetHTTPDownload(finishCtx, siteID, taskID)
}

func (m *httpDownloadManager) runtimeFor(siteID, taskID string) *httpDownloadRuntime {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.tasks[httpDownloadTaskKey(siteID, taskID)]
}

func paramsFromHTTPDownloadState(state httpdownload.TaskState) httpdownload.Params {
	req := state.Request
	params := httpdownload.DefaultParams()
	params.Action = httpdownload.ActionStart
	params.TaskID = state.ID
	params.URL = req.URL
	params.DestPath = req.DestPath
	params.Overwrite = req.Overwrite
	params.CreateParents = req.CreateParents
	params.HeaderEntries = append([]httpdownload.HeaderEntry(nil), req.Headers...)
	params.Headers = httpdownload.HeaderLines(req.Headers)
	params.FollowRedirects = req.FollowRedirects
	params.MaxRedirects = req.MaxRedirects
	params.ConnectTimeoutMS = req.ConnectTimeoutMS
	params.ReadTimeoutMS = req.ReadTimeoutMS
	params.VerifyTLS = req.VerifyTLS
	params.ProxyURL = req.ProxyURL
	params.ProxyUsername = req.ProxyUsername
	params.ProxyPassword = req.ProxyPassword
	params.MaxBytes = req.MaxBytes
	params.ExpectedSHA256 = req.ExpectedSHA256
	params.Resume = req.Resume
	params.Restart = req.Restart
	params.ResumeETag = req.ResumeETag
	params.ResumeLastModified = req.ResumeLastModified
	params.ExpectedTotalBytes = req.ExpectedTotalBytes
	params.SliceBytes = req.SliceBytes
	params.SliceMS = req.SliceMS
	params.AllowedRoots = append([]string(nil), req.AllowedRoots...)
	if params.SliceBytes <= 0 {
		params.SliceBytes = httpdownload.DefaultSliceBytes
	}
	if params.SliceMS <= 0 {
		params.SliceMS = httpdownload.DefaultSliceMS
	}
	return params
}

func (s *Service) RetryHTTPDownload(ctx context.Context, actor Actor, siteID, taskID string, in HTTPDownloadRetryInput) (*httpdownload.TaskState, error) {
	site, err := s.validateHTTPDownloadSite(ctx, siteID)
	if err != nil {
		return nil, err
	}
	state, err := s.GetHTTPDownload(ctx, siteID, taskID)
	if err != nil {
		return nil, err
	}
	if state.Status != httpdownload.StatusFailed && state.Status != httpdownload.StatusCanceled {
		s.logHTTPDownloadActivity(ctx, actor, siteID, "net.http_download.retry", state.Request.DestPath, "deny", httpdownload.CodeInvalidArgument, *state, ScopeFileWrite)
		return nil, httpdownload.NewError(httpdownload.CodeInvalidArgument, "only failed or canceled tasks can be retried")
	}
	if !in.Restart && (state.ResumeInvalidated || state.ErrorCode == httpdownload.CodeResumeInvalidated || state.ErrorCode == httpdownload.CodeChecksumMismatch) {
		s.logHTTPDownloadActivity(ctx, actor, siteID, "net.http_download.retry", state.Request.DestPath, "deny", httpdownload.CodeInvalidArgument, *state, ScopeFileWrite)
		return nil, httpdownload.Errorf(httpdownload.CodeInvalidArgument, "task requires restart=true after %s", httpDownloadCode(state.ErrorCode, httpdownload.CodeResumeInvalidated))
	}
	pathOS, knownOS := s.detectHTTPDownloadPathOS(ctx, site)
	if !knownOS && httpdownload.IsWindowsAbsolutePath(state.Request.DestPath) {
		pathOS = "windows"
	}
	params := paramsFromHTTPDownloadState(*state)
	if in.Restart {
		params.Restart = true
		params.Resume = false
		params.ResumeETag = ""
		params.ResumeLastModified = ""
		params.ExpectedTotalBytes = 0
	} else {
		params.Restart = false
		params.Resume = true
		if state.ETag != "" {
			params.ResumeETag = state.ETag
		}
		if state.LastModified != "" {
			params.ResumeLastModified = state.LastModified
		}
		if state.TotalBytesKnown && state.TotalBytes > 0 {
			params.ExpectedTotalBytes = state.TotalBytes
		}
	}
	if in.MaxBytes != nil {
		params.MaxBytes = *in.MaxBytes
	}
	if len(in.AllowedRoots) > 0 {
		if err := httpdownload.ValidateAllowedRootsForOS(in.AllowedRoots, httpdownload.PathOSIsWindows(pathOS)); err != nil {
			return nil, err
		}
		if err := httpdownload.ValidateDestAllowedRootsForOS(params.DestPath, in.AllowedRoots, httpdownload.PathOSIsWindows(pathOS)); err != nil {
			return nil, err
		}
		params.AllowedRoots = append([]string(nil), in.AllowedRoots...)
	}
	if _, err := httpdownload.ValidateForOS(params, httpdownload.PathOSIsWindows(pathOS)); err != nil {
		return nil, err
	}
	now := nowRFC3339()
	next := *state
	next.Events = append([]httpdownload.Event(nil), state.Events...)
	next.Status = httpdownload.StatusQueued
	next.Mode = httpDownloadModeForSite(site)
	next.Request = params.Snapshot()
	next.PartPath = httpdownload.PartPath(params.DestPath, taskID)
	next.BytesDownloaded = 0
	next.TotalBytes = params.ExpectedTotalBytes
	next.TotalBytesKnown = params.ExpectedTotalBytes > 0
	next.NextOffset = 0
	next.SliceCompleted = false
	next.CanRetry = false
	next.ResumeInvalidated = false
	next.SHA256 = ""
	next.ChecksumVerified = false
	next.ErrorCode = ""
	next.ErrorMessage = ""
	next.SpeedBytesPerSec = 0
	next.StartedAt = ""
	next.FinishedAt = ""
	next.UpdatedAt = now
	next.RetryCount++
	next.Events = append(next.Events, httpdownload.Event{
		Timestamp: now, Level: "info", Kind: "retry", Message: "Download retry scheduled",
		Data: map[string]string{"restart": httpdownload.BoolArg(params.Restart), "resume": httpdownload.BoolArg(params.Resume)},
	})
	next.PopulateDerivedFields()
	baseEvents := append([]httpdownload.Event(nil), next.Events...)
	m := s.httpDownloads
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return nil, store.ErrNotFound
	}
	if existing := m.tasks[httpDownloadTaskKey(site.ID, taskID)]; existing != nil && (!existing.finalized || httpdownload.IsActiveStatus(existing.state.Status)) {
		m.mu.Unlock()
		return nil, httpdownload.NewError(httpdownload.CodeTaskInProgress, "download task is already active")
	}
	if m.activeDestConflictLocked(site.ID, params.DestPath, pathOS, taskID) {
		m.mu.Unlock()
		return nil, httpdownload.NewError(httpdownload.CodeTaskInProgress, "another active download already targets this destination")
	}
	rt := &httpDownloadRuntime{
		state: next, params: params, actor: actor, baseEvents: baseEvents, cancelCh: make(chan struct{}), done: make(chan struct{}),
	}
	rt.ctx, rt.cancel = context.WithCancel(m.ctx)
	m.tasks[httpDownloadTaskKey(site.ID, taskID)] = rt
	m.mu.Unlock()
	m.persistRuntime(rt)
	m.enqueue(rt)
	s.logHTTPDownloadActivity(ctx, actor, site.ID, "net.http_download.retry", params.DestPath, "allow", "queued", next, ScopeFileWrite)
	return &next, nil
}

func (m *httpDownloadManager) close() {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return
	}
	m.closed = true
	var runtimes []*httpDownloadRuntime
	for _, rt := range m.tasks {
		if httpdownload.IsActiveStatus(rt.state.Status) {
			runtimes = append(runtimes, rt)
		}
	}
	m.mu.Unlock()
	m.cancel()
	deadline := time.Now().Add(3 * time.Second)
	for _, rt := range runtimes {
		remaining := time.Until(deadline)
		if remaining <= 0 {
			break
		}
		select {
		case <-rt.done:
		case <-time.After(remaining):
		}
	}
	for _, rt := range runtimes {
		if !httpdownload.IsActiveStatus(m.taskSnapshot(rt).Status) {
			continue
		}
		m.finishTask(rt, httpdownload.StatusFailed, httpdownload.CodeInterrupted, "download interrupted during shutdown", true)
	}
	m.mu.Lock()
	m.storeClosed = true
	m.mu.Unlock()
}

func (s *Service) ListHTTPDownloads(ctx context.Context, siteID, status string, limit, offset int) (*httpdownload.TaskListResponse, error) {
	if _, err := s.validateHTTPDownloadSite(ctx, siteID); err != nil {
		return nil, err
	}
	status = strings.ToLower(strings.TrimSpace(status))
	switch status {
	case "", httpdownload.StatusQueued, httpdownload.StatusRunning, httpdownload.StatusCompleted,
		httpdownload.StatusFailed, httpdownload.StatusCanceling, httpdownload.StatusCanceled:
	default:
		return nil, httpdownload.Errorf(httpdownload.CodeInvalidArgument, "unsupported status filter %q", status)
	}
	if limit <= 0 {
		limit = store.DefaultHTTPDownloadListLimit
	}
	if limit > store.MaxHTTPDownloadListLimit {
		limit = store.MaxHTTPDownloadListLimit
	}
	if offset < 0 {
		offset = 0
	}
	records, summary, err := s.store.ListAndSummarizeHTTPDownloadTasks(ctx, siteID, status, limit, offset)
	if err != nil {
		return nil, err
	}
	tasks := make([]httpdownload.TaskState, 0, len(records))
	for _, rec := range records {
		var state httpdownload.TaskState
		if json.Unmarshal(rec.Task, &state) == nil {
			state.PopulateDerivedFields()
			tasks = append(tasks, state)
		}
	}
	return &httpdownload.TaskListResponse{
		Tasks: tasks, Summary: httpdownload.TaskSummary{
			Total: summary.Total, Active: summary.Active, Queued: summary.Queued, Running: summary.Running,
			Completed: summary.Completed, Failed: summary.Failed, Canceled: summary.Canceled,
			Canceling: summary.Canceling, Interrupted: summary.Interrupted,
		},
		Total: summary.Total, Limit: limit, Offset: offset,
	}, nil
}

func (s *Service) GetHTTPDownload(ctx context.Context, siteID, taskID string) (*httpdownload.TaskState, error) {
	if _, err := s.validateHTTPDownloadSite(ctx, siteID); err != nil {
		return nil, err
	}
	if m := s.httpDownloads; m != nil {
		m.mu.Lock()
		rt := m.tasks[httpDownloadTaskKey(siteID, taskID)]
		if rt != nil {
			state := rt.state
			m.mu.Unlock()
			state.PopulateDerivedFields()
			return &state, nil
		}
		m.mu.Unlock()
	}
	rec, err := s.store.GetHTTPDownloadTask(ctx, siteID, taskID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil, httpdownload.NewError(httpdownload.CodeTaskNotFound, "download task not found")
		}
		return nil, err
	}
	var state httpdownload.TaskState
	if err := json.Unmarshal(rec.Task, &state); err != nil {
		return nil, err
	}
	state.PopulateDerivedFields()
	return &state, nil
}

func (s *Service) DeleteHTTPDownload(ctx context.Context, siteID, taskID string) error {
	state, err := s.GetHTTPDownload(ctx, siteID, taskID)
	if err != nil {
		return err
	}
	if httpdownload.IsActiveStatus(state.Status) {
		return httpdownload.NewError(httpdownload.CodeTaskInProgress, "cancel the task before deleting it")
	}
	if err := s.store.DeleteHTTPDownloadTask(ctx, siteID, taskID); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return httpdownload.NewError(httpdownload.CodeTaskNotFound, "download task not found")
		}
		return err
	}
	if m := s.httpDownloads; m != nil {
		m.mu.Lock()
		delete(m.tasks, httpDownloadTaskKey(siteID, taskID))
		m.mu.Unlock()
	}
	return nil
}

func (s *Service) ClearHTTPDownloads(ctx context.Context, siteID string) (int64, error) {
	if _, err := s.validateHTTPDownloadSite(ctx, siteID); err != nil {
		return 0, err
	}
	removed, err := s.store.ClearTerminalHTTPDownloadTasks(ctx, siteID)
	if err != nil {
		return 0, err
	}
	if m := s.httpDownloads; m != nil {
		m.mu.Lock()
		for key, rt := range m.tasks {
			if rt.state.SiteID == siteID && httpdownload.IsTerminalStatus(rt.state.Status) {
				delete(m.tasks, key)
			}
		}
		m.mu.Unlock()
	}
	return removed, nil
}

func httpDownloadTimeoutForParams(params httpdownload.Params) time.Duration {
	read := time.Duration(params.ReadTimeoutMS) * time.Millisecond
	connect := time.Duration(params.ConnectTimeoutMS) * time.Millisecond
	timeout := max(read+connect, httpDownloadRPCTimeout+5*time.Second)
	return min(timeout, 65*time.Second)
}

func (s *Service) invokeHTTPDownloadPlugin(ctx context.Context, siteID string, args map[string]string, timeout time.Duration, cache *bool) (httpdownload.PluginResponse, time.Duration, error) {
	if timeout <= 0 {
		timeout = 35 * time.Second
	}
	call, err := s.newRemotePluginClient(ctx, siteID, timeout)
	if err != nil {
		return httpdownload.PluginResponse{}, 0, err
	}
	defer call.cancel()
	payload, entry, pluginVer, _, err := s.resolveBuiltinPluginArtifact(call.ctx, call.site, call.keys, call.sess, httpdownload.PluginID)
	if err != nil {
		if errors.Is(err, assets.ErrUnsupportedRuntime) {
			return httpdownload.PluginResponse{}, 0, httpdownload.NewError(httpdownload.CodeUnsupportedRuntime, fmt.Sprintf("net.http_download is not available for runtime %q", call.site.Runtime))
		}
		return httpdownload.PluginResponse{}, 0, err
	}
	pluginArgs := make(map[string]any, len(args))
	for key, value := range args {
		pluginArgs[key] = []byte(value)
	}
	resp, err := call.sess.InvokePlugin(call.ctx, session.PluginExecRequest{
		PluginID: httpdownload.PluginID, PluginVer: pluginVer, Payload: payload, Entry: entry,
		Args: pluginArgs, TimeoutMS: uint32(timeout / time.Millisecond), Cache: cache,
	})
	if err != nil {
		code := httpdownload.CodeNetworkError
		if errors.Is(err, context.DeadlineExceeded) || ctx.Err() != nil {
			code = httpdownload.CodeTimeout
		}
		return httpdownload.PluginResponse{}, 0, httpdownload.NewError(code, err.Error())
	}
	raw := make(map[string]string, len(resp.Data))
	for key, value := range resp.Data {
		raw[key] = ntlv.ScalarString(value)
	}
	decoded, err := httpdownload.DecodePluginResponse(raw)
	if err != nil {
		return httpdownload.PluginResponse{}, 0, err
	}
	return decoded, time.Duration(resp.DurationMS) * time.Millisecond, nil
}

func (s *Service) logHTTPDownloadActivity(ctx context.Context, actor Actor, siteID, action, targetPath, decision, resultCode string, state httpdownload.TaskState, requiredScope string) {
	operation := strings.TrimPrefix(action, "net.http_download.")
	if operation == "" || operation == action {
		operation = action
	}
	if strings.TrimSpace(requiredScope) == "" {
		requiredScope = ScopeFileWrite
	}
	params := map[string]any{
		"operation": operation,
		"task_id":   state.ID, "status": state.Status, "mode": state.Mode,
		"url": state.Request.URL, "dest_path": state.Request.DestPath, "headers": state.Request.Headers,
		"proxy_url": state.Request.ProxyURL, "proxy_username": state.Request.ProxyUsername,
		"proxy_password":   state.Request.ProxyPassword,
		"bytes_downloaded": state.BytesDownloaded, "total_bytes": state.TotalBytes,
		"error_code": state.ErrorCode, "error_message": state.ErrorMessage,
	}
	authScope := s.buildActivityAuthScope(ctx, actor, siteID, requiredScope, state.Request.AllowedRoots)
	s.logActivityWithDetails(ctx, actor, "net.http_download", siteID, targetPath, decision, resultCode, &store.ActivityDetails{
		Summary: "HTTP download " + operation, Params: params, TargetPath: targetPath, AuthScope: authScope,
		Result: map[string]any{
			"task_id": state.ID, "status": state.Status, "bytes_downloaded": state.BytesDownloaded,
			"total_bytes": state.TotalBytes, "error_code": state.ErrorCode, "error_message": state.ErrorMessage,
		},
		HighRisk: true,
	})
}
