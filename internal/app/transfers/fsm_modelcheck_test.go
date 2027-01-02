package transfers

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"noone/internal/app/hostdeps"
	"noone/internal/comm/envelope"
	"noone/internal/comm/ntlv"
	"noone/internal/comm/session"
	"noone/internal/comm/sessiontest"
	"noone/internal/fsmanager"
	"noone/internal/store"
)

// ==================== Formal BFS Finite-State Model ====================

type fsmStatus uint8

const (
	fsmNone fsmStatus = iota
	fsmQueued
	fsmRunning
	fsmCompleted
	fsmFailedTransient
	fsmFailedFatal
	fsmInterrupted
	fsmCanceled
)

func (s fsmStatus) isTerminal() bool {
	switch s {
	case fsmCompleted, fsmFailedTransient, fsmFailedFatal, fsmInterrupted, fsmCanceled:
		return true
	default:
		return false
	}
}

type fsmState struct {
	status           fsmStatus
	direction        TransferDirection
	persistOnRestart bool
	hasCheckpoint    bool
	hasStagedUpload  bool
	siteArchived     bool
}

type fsmAction uint8

const (
	actStartUpload fsmAction = iota
	actStartDownload
	actDispatch
	actChunkProgress
	actComplete
	actFailTransient
	actFailFatal
	actCancel
	actAppRestart
	actRetryResume
	actRetryRestart
	actArchiveSite
	actUnarchiveSite
	actDelete
	actClearFinished
)

var allFSMActions = []fsmAction{
	actStartUpload,
	actStartDownload,
	actDispatch,
	actChunkProgress,
	actComplete,
	actFailTransient,
	actFailFatal,
	actCancel,
	actAppRestart,
	actRetryResume,
	actRetryRestart,
	actArchiveSite,
	actUnarchiveSite,
	actDelete,
	actClearFinished,
}

func stepFSM(st fsmState, act fsmAction) (fsmState, bool) {
	next := st
	switch act {
	case actStartUpload:
		if st.status != fsmNone || st.siteArchived {
			return st, false
		}
		return fsmState{
			status:           fsmQueued,
			direction:        TransferDirectionUpload,
			persistOnRestart: st.persistOnRestart,
			hasCheckpoint:    false,
			hasStagedUpload:  true,
			siteArchived:     false,
		}, true
	case actStartDownload:
		if st.status != fsmNone || st.siteArchived {
			return st, false
		}
		return fsmState{
			status:           fsmQueued,
			direction:        TransferDirectionDownload,
			persistOnRestart: st.persistOnRestart,
			hasCheckpoint:    false,
			hasStagedUpload:  false,
			siteArchived:     false,
		}, true
	case actDispatch:
		if st.status != fsmQueued {
			return st, false
		}
		next.status = fsmRunning
		return next, true
	case actChunkProgress:
		if st.status != fsmRunning {
			return st, false
		}
		next.hasCheckpoint = true
		return next, true
	case actComplete:
		if st.status != fsmRunning {
			return st, false
		}
		next.status = fsmCompleted
		next.hasCheckpoint = false
		next.hasStagedUpload = false
		return next, true
	case actFailTransient:
		if st.status != fsmRunning {
			return st, false
		}
		next.status = fsmFailedTransient
		return next, true
	case actFailFatal:
		if st.status != fsmRunning {
			return st, false
		}
		next.status = fsmFailedFatal
		next.hasCheckpoint = false
		return next, true
	case actCancel:
		if st.status == fsmNone {
			return st, false
		}
		if st.status.isTerminal() {
			return next, true
		}
		next.status = fsmCanceled
		next.hasCheckpoint = false
		return next, true
	case actAppRestart:
		if st.status == fsmNone {
			return next, true
		}
		switch st.status {
		case fsmQueued, fsmRunning:
			if st.persistOnRestart {
				next.status = fsmInterrupted
			} else {
				next.status = fsmCanceled
				next.hasCheckpoint = false
				next.hasStagedUpload = false
			}
		case fsmFailedTransient, fsmInterrupted:
			if !st.persistOnRestart {
				next.hasCheckpoint = false
				next.hasStagedUpload = false
			}
		default:
			if !st.persistOnRestart {
				next.hasCheckpoint = false
				next.hasStagedUpload = false
			}
		}
		return next, true
	case actRetryResume, actRetryRestart:
		if !st.status.isTerminal() || st.siteArchived {
			return st, false
		}
		if st.direction == TransferDirectionUpload && !st.hasStagedUpload {
			return st, false
		}
		if act == actRetryRestart {
			next.hasCheckpoint = false
		}
		next.status = fsmQueued
		return next, true
	case actArchiveSite:
		if st.siteArchived {
			return st, false
		}
		next.siteArchived = true
		if st.status == fsmQueued || st.status == fsmRunning {
			next.status = fsmCanceled
			next.hasCheckpoint = false
			next.hasStagedUpload = false
		}
		return next, true
	case actUnarchiveSite:
		if !st.siteArchived {
			return st, false
		}
		next.siteArchived = false
		return next, true
	case actDelete, actClearFinished:
		if !st.status.isTerminal() {
			return st, false
		}
		return fsmState{
			status:           fsmNone,
			persistOnRestart: st.persistOnRestart,
			siteArchived:     st.siteArchived,
		}, true
	default:
		return st, false
	}
}

func checkFSMTransitionInvariant(prev, next fsmState, act fsmAction) error {
	// 1. Monotonic valid status transitions:
	//    queued/running -> completed/failed/canceled/interrupted;
	//    terminal states never regress to running directly, and only transition to queued on explicit Retry.
	if prev.status.isTerminal() && next.status == fsmRunning {
		return fmt.Errorf("illegal terminal->running jump via action %d: %+v -> %+v", act, prev, next)
	}
	if prev.status.isTerminal() && next.status == fsmQueued && act != actRetryResume && act != actRetryRestart {
		return fmt.Errorf("illegal terminal->queued jump without Retry via action %d: %+v -> %+v", act, prev, next)
	}
	if (prev.status == fsmQueued || prev.status == fsmRunning) && next.status == fsmNone {
		return fmt.Errorf("active task vanished without reaching terminal state via action %d: %+v -> %+v", act, prev, next)
	}
	// 2. Part/checkpoint hygiene invariant:
	//    No checkpoint/.part may survive in None, Completed, Canceled, or FailedFatal.
	switch next.status {
	case fsmNone, fsmCompleted, fsmCanceled, fsmFailedFatal:
		if next.hasCheckpoint {
			return fmt.Errorf("orphaned checkpoint/.part in status %d after action %d: %+v", next.status, act, next)
		}
	}
	if next.status == fsmNone && next.hasStagedUpload {
		return fmt.Errorf("orphaned staged upload file in None after action %d: %+v", act, next)
	}
	if next.status == fsmCompleted && next.direction == TransferDirectionUpload && next.hasStagedUpload {
		return fmt.Errorf("orphaned staged upload file after upload completion: %+v", next)
	}
	// 3. Archived-site gating: cannot enter Queued while archived.
	if next.siteArchived && (next.status == fsmQueued || next.status == fsmRunning) {
		return fmt.Errorf("active transfer permitted while site archived after action %d: %+v", act, next)
	}
	return nil
}

func TestTransferLifecycleExhaustiveBFSModelCheck(t *testing.T) {
	initialStates := []fsmState{
		{status: fsmNone, persistOnRestart: false, siteArchived: false},
		{status: fsmNone, persistOnRestart: true, siteArchived: false},
	}
	visited := make(map[fsmState]int)
	queue := make([]fsmState, 0, 256)
	for _, initSt := range initialStates {
		visited[initSt] = 0
		queue = append(queue, initSt)
	}

	transitionsChecked := 0
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		curDepth := visited[cur]

		// Verify summary counter conservation on every reachable state.
		var total, active, queued, running, completed, failed, canceled, interrupted int
		if cur.status != fsmNone {
			total = 1
			switch cur.status {
			case fsmQueued:
				queued = 1
				active = 1
			case fsmRunning:
				running = 1
				active = 1
			case fsmCompleted:
				completed = 1
			case fsmFailedTransient, fsmFailedFatal:
				failed = 1
			case fsmInterrupted:
				interrupted = 1
			case fsmCanceled:
				canceled = 1
			}
		}
		if total != queued+running+completed+failed+canceled+interrupted || active != queued+running {
			t.Fatalf("summary conservation violated at %+v", cur)
		}

		for _, act := range allFSMActions {
			next, ok := stepFSM(cur, act)
			if !ok {
				continue
			}
			transitionsChecked++
			if err := checkFSMTransitionInvariant(cur, next, act); err != nil {
				t.Fatalf("FSM invariant failed: %v", err)
			}
			if _, seen := visited[next]; !seen {
				visited[next] = curDepth + 1
				queue = append(queue, next)
			}
		}
	}

	if len(visited) < 40 || transitionsChecked < 250 {
		t.Fatalf("unexpectedly small reachable state graph: states=%d transitions=%d", len(visited), transitionsChecked)
	}

	// Execute critical BFS transition scenarios against real transfers.Manager + real SQLite + real sessiontest server.
	t.Run("RealExecution_PersistRestartResumeAndHygiene", func(t *testing.T) {
		runRealPersistRestartAndResumeScenario(t)
	})
	t.Run("RealExecution_FatalVsTransientCancelArchiveAndPruning", func(t *testing.T) {
		runRealFatalCancelArchiveAndPruningScenario(t)
	})
}

// ==================== Real Transfer Test Harness (Zero Mocks) ====================

type realRemoteFS struct {
	mu              sync.Mutex
	files           map[string][]byte
	uploads         map[string][]byte
	transientFailAt map[string]int
	fatalFailPaths  map[string]string
	gateAfterOffset map[string]int
	gateEntered     map[string]chan struct{}
	gateRelease     map[string]chan struct{}
	aborts          int
}

func newRealRemoteFS() *realRemoteFS {
	return &realRemoteFS{
		files:           make(map[string][]byte),
		uploads:         make(map[string][]byte),
		transientFailAt: make(map[string]int),
		fatalFailPaths:  make(map[string]string),
		gateAfterOffset: make(map[string]int),
		gateEntered:     make(map[string]chan struct{}),
		gateRelease:     make(map[string]chan struct{}),
	}
}

func (r *realRemoteFS) setFile(remotePath string, data []byte) {
	r.mu.Lock()
	r.files[remotePath] = append([]byte(nil), data...)
	r.mu.Unlock()
}

func (r *realRemoteFS) getFile(remotePath string) ([]byte, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	b, ok := r.files[remotePath]
	return append([]byte(nil), b...), ok
}

func (r *realRemoteFS) hasFile(remotePath string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	_, ok := r.files[remotePath]
	return ok
}

func (r *realRemoteFS) installGate(key string, minOffset int) (entered <-chan struct{}, release func()) {
	ent := make(chan struct{})
	rel := make(chan struct{})
	var once sync.Once
	r.mu.Lock()
	r.gateAfterOffset[key] = minOffset
	r.gateEntered[key] = ent
	r.gateRelease[key] = rel
	r.mu.Unlock()
	return ent, func() {
		once.Do(func() { close(rel) })
	}
}

func (r *realRemoteFS) waitGateIfArmed(ctx context.Context, key string, offset int) bool {
	r.mu.Lock()
	minOff, armed := r.gateAfterOffset[key]
	if !armed || offset < minOff {
		r.mu.Unlock()
		return true
	}
	delete(r.gateAfterOffset, key)
	ent := r.gateEntered[key]
	rel := r.gateRelease[key]
	r.mu.Unlock()

	close(ent)
	select {
	case <-rel:
		return true
	case <-ctx.Done():
		return false
	}
}

func (r *realRemoteFS) handler(ctx context.Context, request map[string]any) map[string]any {
	if ntlv.ScalarString(request["plugin_id"]) != fsmanager.PluginID {
		return map[string]any{"status": "error", "error_code": "unexpected_plugin"}
	}
	rawArgs, ok := request["args"].(map[string]any)
	if !ok {
		return map[string]any{"status": "error", "error_code": "invalid_args"}
	}
	action := ntlv.ScalarString(rawArgs["action"])
	target := ntlv.ScalarString(rawArgs["path"])

	wrapData := func(data map[string]any) map[string]any {
		return map[string]any{
			"status":      "ok",
			"runtime":     "nodejs",
			"plugin_id":   fsmanager.PluginID,
			"plugin_ver":  fsmanager.PluginVer,
			"duration_ms": int64(1),
			"data":        data,
		}
	}

	switch action {
	case "stat":
		r.mu.Lock()
		data, exists := r.files[target]
		r.mu.Unlock()
		if !exists {
			return wrapData(map[string]any{"ok": "1", "exists": "0", "resolved_path": target})
		}
		return wrapData(map[string]any{
			"ok": "1", "exists": "1", "type": "file",
			"resolved_path": target, "size": strconv.Itoa(len(data)), "mtime": "1700001000",
		})

	case "write":
		var content []byte
		switch c := rawArgs["content"].(type) {
		case []byte:
			content = c
		case string:
			content = []byte(c)
		}
		r.mu.Lock()
		if code, fatal := r.fatalFailPaths["ul:"+target]; fatal {
			r.mu.Unlock()
			return wrapData(map[string]any{"ok": "0", "error_code": code, "error_message": "injected fatal error"})
		}
		r.files[target] = append([]byte(nil), content...)
		r.mu.Unlock()
		return wrapData(map[string]any{
			"ok": "1", "resolved_path": target, "bytes_written": strconv.Itoa(len(content)),
		})

	case "hash":
		r.mu.Lock()
		data, exists := r.files[target]
		r.mu.Unlock()
		if !exists {
			return wrapData(map[string]any{"ok": "0", "error_code": "path_not_found", "error_message": "not found"})
		}
		sum := sha256.Sum256(data)
		return wrapData(map[string]any{
			"ok":            "1",
			"resolved_path": target,
			"file_size":     strconv.Itoa(len(data)),
			"mtime":         "1700001000",
			"sha256":        hex.EncodeToString(sum[:]),
		})

	case "upload":
		uid := ntlv.ScalarString(rawArgs["upload_id"])
		if ntlv.ScalarString(rawArgs["abort"]) == "1" {
			r.mu.Lock()
			delete(r.uploads, uid)
			r.aborts++
			r.mu.Unlock()
			return wrapData(map[string]any{"ok": "1", "aborted": "1"})
		}
		if ntlv.ScalarString(rawArgs["probe"]) == "1" {
			r.mu.Lock()
			buf, exists := r.uploads[uid]
			r.mu.Unlock()
			if !exists {
				return wrapData(map[string]any{"ok": "1", "exists": "0", "received_bytes": "0"})
			}
			return wrapData(map[string]any{"ok": "1", "exists": "1", "received_bytes": strconv.Itoa(len(buf))})
		}

		off, _ := strconv.Atoi(ntlv.ScalarString(rawArgs["offset"]))
		if !r.waitGateIfArmed(ctx, "ul:"+target, off) {
			return nil
		}

		r.mu.Lock()
		defer r.mu.Unlock()
		if code, fatal := r.fatalFailPaths["ul:"+target]; fatal {
			return wrapData(map[string]any{"ok": "0", "error_code": code, "error_message": "injected fatal upload failure"})
		}
		if failOff, transient := r.transientFailAt["ul:"+target]; transient && off >= failOff {
			delete(r.transientFailAt, "ul:"+target)
			return wrapData(map[string]any{"ok": "0", "error_code": "io_error", "error_message": "injected transient upload error"})
		}

		var chunk []byte
		switch c := rawArgs["chunk"].(type) {
		case []byte:
			chunk = c
		case string:
			chunk = []byte(c)
		}
		if off == 0 {
			r.uploads[uid] = append([]byte(nil), chunk...)
		} else {
			cur, exists := r.uploads[uid]
			if !exists {
				return wrapData(map[string]any{"ok": "0", "error_code": "invalid_range", "error_message": "upload session not found"})
			}
			if len(cur) != off {
				return wrapData(map[string]any{
					"ok":            "0",
					"error_code":    "invalid_range",
					"error_message": fmt.Sprintf("expected offset %d, got %d", len(cur), off),
				})
			}
			r.uploads[uid] = append(cur, chunk...)
		}
		if ntlv.ScalarString(rawArgs["is_last"]) != "1" {
			return wrapData(map[string]any{
				"ok":             "1",
				"resolved_path":  target,
				"received_bytes": strconv.Itoa(len(r.uploads[uid])),
			})
		}
		finalBytes := append([]byte(nil), r.uploads[uid]...)
		delete(r.uploads, uid)
		sum := sha256.Sum256(finalBytes)
		shaHex := hex.EncodeToString(sum[:])
		if want := ntlv.ScalarString(rawArgs["expected_sha256"]); want != "" && !strings.EqualFold(want, shaHex) {
			return wrapData(map[string]any{"ok": "0", "error_code": "checksum_mismatch", "error_message": "sha256 mismatch"})
		}
		r.files[target] = finalBytes
		return wrapData(map[string]any{
			"ok":            "1",
			"resolved_path": target,
			"sha256":        shaHex,
		})

	case "download":
		off, _ := strconv.Atoi(ntlv.ScalarString(rawArgs["offset"]))
		cs, _ := strconv.Atoi(ntlv.ScalarString(rawArgs["chunk_size"]))
		if cs <= 0 {
			cs = 8192
		}
		if !r.waitGateIfArmed(ctx, "dl:"+target, off) {
			return nil
		}
		r.mu.Lock()
		defer r.mu.Unlock()
		if code, fatal := r.fatalFailPaths["dl:"+target]; fatal {
			return wrapData(map[string]any{"ok": "0", "error_code": code, "error_message": "injected fatal download failure"})
		}
		if failOff, transient := r.transientFailAt["dl:"+target]; transient && off >= failOff {
			delete(r.transientFailAt, "dl:"+target)
			return wrapData(map[string]any{"ok": "0", "error_code": "io_error", "error_message": "injected transient download error"})
		}
		data, exists := r.files[target]
		if !exists {
			return wrapData(map[string]any{"ok": "0", "error_code": "path_not_found", "error_message": "remote file not found"})
		}
		end := min(off+cs, len(data))
		eof := "0"
		if end >= len(data) {
			eof = "1"
		}
		sum := sha256.Sum256(data)
		return wrapData(map[string]any{
			"ok":            "1",
			"resolved_path": target,
			"file_size":     strconv.Itoa(len(data)),
			"mtime":         "1700001000",
			"chunk":         append([]byte(nil), data[off:end]...),
			"eof":           eof,
			"sha256":        hex.EncodeToString(sum[:]),
		})

	default:
		return wrapData(map[string]any{"ok": "0", "error_code": "invalid_action", "error_message": action})
	}
}

type realTransferHost struct {
	st           *store.Store
	sessions     *session.Manager
	downloadsDir string
	remoteFS     *realRemoteFS
}

func newRealTransferEnv(t *testing.T) (wsDir string, host *realTransferHost, siteID string) {
	t.Helper()
	wsDir = t.TempDir()
	st, err := store.Open(filepath.Join(wsDir, "noone.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	sessMgr := session.NewManager()
	t.Cleanup(sessMgr.Close)

	remote := newRealRemoteFS()
	psk := bytes.Repeat([]byte{0x42}, envelope.KeySize)
	pskHex := hex.EncodeToString(psk)
	srv := sessiontest.NewFullServer(t, sessiontest.ServerOptions{
		PSK:              psk,
		EnableWebSocket:  false,
		EnableHTTPDuplex: false,
		Handler:          remote.handler,
	})

	site := store.Site{
		ID:              "site_xfer_fsm",
		GroupID:         store.DefaultGroupID,
		Name:            "FSM Transfer Site",
		Runtime:         "nodejs",
		Endpoint:        srv.HTTPServer.URL,
		PSKHex:          pskHex,
		CredentialRef:   "noone:site:site_xfer_fsm",
		CredentialBound: true,
		CreatedAt:       hostdeps.NowRFC3339(),
	}
	if err := st.CreateSite(context.Background(), site); err != nil {
		t.Fatalf("CreateSite: %v", err)
	}

	dlDir := filepath.Join(wsDir, "downloads")
	if err := os.MkdirAll(dlDir, 0o700); err != nil {
		t.Fatalf("mkdir downloads: %v", err)
	}
	host = &realTransferHost{
		st:           st,
		sessions:     sessMgr,
		downloadsDir: dlDir,
		remoteFS:     remote,
	}
	return wsDir, host, site.ID
}

func (h *realTransferHost) Store() *store.Store        { return h.st }
func (h *realTransferHost) Sessions() *session.Manager { return h.sessions }
func (h *realTransferHost) DownloadsDir() string       { return h.downloadsDir }
func (h *realTransferHost) PingTimeout() time.Duration { return 2 * time.Second }
func (h *realTransferHost) FileTimeout() time.Duration { return 5 * time.Second }

func (h *realTransferHost) ErrorCodeOf(err error) string {
	if err == nil {
		return "ok"
	}
	if errors.Is(err, context.Canceled) {
		return "canceled"
	}
	if errors.Is(err, hostdeps.ErrSiteArchived) {
		return "site_archived"
	}
	if errors.Is(err, hostdeps.ErrInvalidInput) {
		return "invalid_input"
	}
	if errors.Is(err, store.ErrNotFound) {
		return "not_found"
	}
	if errors.Is(err, store.ErrConflict) {
		return "conflict"
	}
	if fsErr, ok := errors.AsType[*fsmanager.Error](err); ok && fsErr.Code != "" {
		return fsErr.Code
	}
	return "error"
}

func (h *realTransferHost) ErrorResultDetails(err error) map[string]any {
	if err == nil {
		return nil
	}
	return map[string]any{
		"error_code":    h.ErrorCodeOf(err),
		"error_message": err.Error(),
	}
}

func (h *realTransferHost) BuildActivityAuthScope(_ context.Context, _ hostdeps.Actor, _, requiredScope string, effectiveRoots []string) *store.ActivityAuthScope {
	return &store.ActivityAuthScope{
		RequiredScope: requiredScope,
		AllowedRoots:  append([]string(nil), effectiveRoots...),
	}
}

func (h *realTransferHost) LogActivity(ctx context.Context, actor hostdeps.Actor, action, siteID, targetPath, decision, resultCode string) {
	h.LogActivityWithDetails(ctx, actor, action, siteID, targetPath, decision, resultCode, nil)
}

func (h *realTransferHost) LogActivityWithDetails(ctx context.Context, actor hostdeps.Actor, action, siteID, targetPath, decision, resultCode string, details *store.ActivityDetails) {
	actType := actor.Type
	if actType != "mcp" {
		actType = "admin"
	}
	_ = h.st.AppendActivity(hostdeps.DetachedContext(ctx), store.ActivityEntry{
		ID:           hostdeps.NewID("act"),
		CreatedAt:    hostdeps.NowRFC3339(),
		ActorType:    actType,
		ClientID:     actor.ClientID,
		RequestID:    hostdeps.EnsureReqID(actor.RequestID),
		Action:       action,
		TargetSiteID: siteID,
		TargetPath:   targetPath,
		Decision:     decision,
		ResultCode:   resultCode,
		Details:      details,
	})
}

func (h *realTransferHost) EffectiveSitePluginPermission(_ context.Context, _ string) ([]string, []string, *string, bool) {
	return nil, nil, nil, false
}

func (h *realTransferHost) NewFSClient(ctx context.Context, siteID string) (*store.Site, *fsmanager.Client, context.CancelFunc, error) {
	site, err := h.st.GetSite(ctx, siteID)
	if err != nil {
		return nil, nil, nil, err
	}
	if site.ArchivedAt != nil {
		return site, nil, nil, hostdeps.ErrSiteArchived
	}
	psk, err := hex.DecodeString(site.PSKHex)
	if err != nil {
		return site, nil, nil, err
	}
	baseID, err := envelope.DefaultSiteBaseID(psk)
	if err != nil {
		return site, nil, nil, err
	}
	sess, err := h.sessions.RegisterSite(session.SiteSpec{
		SiteID:     site.ID,
		SiteBaseID: baseID,
		PSK:        psk,
		Endpoint:   site.Endpoint,
		Timeout:    5 * time.Second,
	})
	if err != nil {
		return site, nil, nil, err
	}
	cli := fsmanager.NewClientWithTimeout(sess, []byte("fsm-fsmanager"), "main", 5*time.Second)
	return site, cli, func() {}, nil
}

func (h *realTransferHost) FilePathExistsWithRoots(_ context.Context, _, remotePath string, allowedRoots []string) (bool, error) {
	if err := fsmanager.CheckAllowedRoots(remotePath, allowedRoots); err != nil {
		return false, err
	}
	return h.remoteFS.hasFile(remotePath), nil
}

func (h *realTransferHost) UploadPayloadSplitBytes(_ context.Context, _ string) int { return 0 }
func (h *realTransferHost) HasUploadURLPool(_ context.Context, _ string) bool       { return false }

func (h *realTransferHost) PersistFileTransferSnapshot(task FileTransferTask) {
	raw, err := json.Marshal(task)
	if err != nil {
		return
	}
	_ = h.st.UpsertFileTransfer(context.Background(), store.FileTransferRecord{
		ID:        task.ID,
		SiteID:    task.SiteID,
		CreatedAt: task.CreatedAt,
		UpdatedAt: task.UpdatedAt,
		Task:      raw,
	}, 500)
}

func (h *realTransferHost) DecisionForFileErr(err error) string {
	if fe, ok := errors.AsType[*fsmanager.Error](err); ok && fe.Code == "permission_denied" {
		return "deny"
	}
	return "allow"
}

func makePayloadBytes(seed uint64, size int) ([]byte, string) {
	buf := make([]byte, size)
	rng := rand.New(rand.NewPCG(seed, seed^0x9e3779b97f4a7c15))
	for i := range buf {
		buf[i] = byte(rng.UintN(256))
	}
	sum := sha256.Sum256(buf)
	return buf, hex.EncodeToString(sum[:])
}

func waitManagerTaskTerminal(t *testing.T, mgr *Manager, siteID, taskID string) *FileTransferTask {
	t.Helper()
	deadline := time.Now().Add(6 * time.Second)
	for {
		task, err := mgr.GetFileTransfer(context.Background(), siteID, taskID)
		if err != nil {
			t.Fatalf("GetFileTransfer(%s): %v", taskID, err)
		}
		if IsTerminalTransferStatus(task.Status) {
			return task
		}
		if time.Now().After(deadline) {
			t.Fatalf("transfer %s stuck in non-terminal status %s", taskID, task.Status)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func assertSummaryConservation(t *testing.T, mgr *Manager, siteID string) *FileTransferListResponse {
	t.Helper()
	resp, err := mgr.ListFileTransfers(context.Background(), siteID, "", "")
	if err != nil {
		t.Fatalf("ListFileTransfers: %v", err)
	}
	var q, r, c, fNonInt, cxl, interrupted int
	for _, item := range resp.Transfers {
		switch item.Status {
		case TransferStatusQueued:
			q++
		case TransferStatusRunning:
			r++
		case TransferStatusCompleted:
			c++
		case TransferStatusFailed:
			if item.ErrorCode == "interrupted" {
				interrupted++
			} else {
				fNonInt++
			}
		case TransferStatusCanceled:
			cxl++
		default:
			t.Fatalf("unknown transfer status %q", item.Status)
		}
	}
	s := resp.Summary
	if s.Total != len(resp.Transfers) ||
		s.Queued != q || s.Running != r || s.Completed != c ||
		s.Failed != fNonInt+interrupted || s.Canceled != cxl ||
		s.Active != s.Queued+s.Running ||
		s.Total != s.Queued+s.Running+s.Completed+fNonInt+s.Canceled+interrupted {
		t.Fatalf("summary conservation failed: summary=%+v counts=(q=%d r=%d c=%d f=%d int=%d cxl=%d)",
			s, q, r, c, fNonInt, interrupted, cxl)
	}
	return resp
}

func findDiskPartAndStagedFiles(wsDir string) (partFiles, stagedFiles []string) {
	dlDir := filepath.Join(wsDir, "downloads")
	stageDir := filepath.Join(wsDir, ".staging", "transfers")
	_ = filepath.WalkDir(dlDir, func(path string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() && strings.HasSuffix(d.Name(), ".part") {
			partFiles = append(partFiles, filepath.Clean(path))
		}
		return nil
	})
	_ = filepath.WalkDir(stageDir, func(path string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			clean := filepath.Clean(path)
			if strings.HasSuffix(d.Name(), ".part") {
				partFiles = append(partFiles, clean)
			} else {
				stagedFiles = append(stagedFiles, clean)
			}
		}
		return nil
	})
	slices.Sort(partFiles)
	slices.Sort(stagedFiles)
	return partFiles, stagedFiles
}

func runRealPersistRestartAndResumeScenario(t *testing.T) {
	ctx := context.Background()
	wsDir, host, siteID := newRealTransferEnv(t)
	mgr := NewManager(host, wsDir)

	// Seed 4-chunk remote download file (32 KiB at 8 KiB chunks) and 4-chunk upload file.
	dlBytes, dlSHA := makePayloadBytes(9001, 32*1024)
	upBytes, upSHA := makePayloadBytes(9002, 32*1024)
	host.remoteFS.setFile("/sandbox/persist_dl.bin", dlBytes)
	host.remoteFS.setFile("/sandbox/ephemeral_dl.bin", dlBytes)

	dlGateEntered, releaseDLGate := host.remoteFS.installGate("dl:/sandbox/persist_dl.bin", 8*1024)
	ephGateEntered, releaseEphGate := host.remoteFS.installGate("dl:/sandbox/ephemeral_dl.bin", 8*1024)

	zero := 0
	persistDL, err := mgr.StartFileDownloadTransfer(ctx, hostdeps.AdminActor(), siteID, StartDownloadTransferInput{
		RemotePath:           "/sandbox/persist_dl.bin",
		Destination:          TransferDestWorkspace,
		SaveAs:               "persist_dl.bin",
		ChunkSize:            8 * 1024,
		ChunkMaxRetries:      &zero,
		PersistPartOnRestart: true,
		ChecksumAlgorithm:    fsmanager.ChecksumSHA256,
	})
	if err != nil {
		t.Fatalf("StartFileDownloadTransfer(persist): %v", err)
	}
	ephDL, err := mgr.StartFileDownloadTransfer(ctx, hostdeps.AdminActor(), siteID, StartDownloadTransferInput{
		RemotePath:           "/sandbox/ephemeral_dl.bin",
		Destination:          TransferDestWorkspace,
		SaveAs:               "ephemeral_dl.bin",
		ChunkSize:            8 * 1024,
		ChunkMaxRetries:      &zero,
		PersistPartOnRestart: false,
		ChecksumAlgorithm:    fsmanager.ChecksumSHA256,
	})
	if err != nil {
		t.Fatalf("StartFileDownloadTransfer(ephemeral): %v", err)
	}

	<-dlGateEntered
	<-ephGateEntered

	// Close simulates application shutdown while both downloads have 1 chunk committed to .part.
	mgr.Close()
	releaseDLGate()
	releaseEphGate()

	partFiles, _ := findDiskPartAndStagedFiles(wsDir)
	if len(partFiles) != 1 || !strings.Contains(partFiles[0], persistDL.ID) {
		t.Fatalf("expected exactly 1 preserved .part file for PersistPartOnRestart=true task %s, found %v", persistDL.ID, partFiles)
	}

	// Reload new Manager from SQLite store and verify interrupted state + resumability.
	mgr2 := NewManager(host, wsDir)
	defer mgr2.Close()
	assertSummaryConservation(t, mgr2, siteID)

	restoredPersist, err := mgr2.GetFileTransfer(ctx, siteID, persistDL.ID)
	if err != nil {
		t.Fatalf("GetFileTransfer(restoredPersist): %v", err)
	}
	if restoredPersist.Status != TransferStatusFailed || restoredPersist.ErrorCode != "interrupted" ||
		!restoredPersist.Resumable || restoredPersist.ResumeOffset != 8*1024 {
		t.Fatalf("unexpected restored persist task: %+v", restoredPersist)
	}
	restoredEph, err := mgr2.GetFileTransfer(ctx, siteID, ephDL.ID)
	if err != nil {
		t.Fatalf("GetFileTransfer(restoredEph): %v", err)
	}
	if restoredEph.Resumable || restoredEph.ResumeOffset != 0 {
		t.Fatalf("ephemeral task should not retain checkpoint across restart: %+v", restoredEph)
	}

	// Resume persisted download and verify byte-exact SHA-256 + .part cleanup.
	if _, err := mgr2.RetryFileTransfer(ctx, hostdeps.AdminActor(), siteID, persistDL.ID, RetryTransferInput{Restart: false}); err != nil {
		t.Fatalf("RetryFileTransfer(resume persisted download): %v", err)
	}
	doneDL := waitManagerTaskTerminal(t, mgr2, siteID, persistDL.ID)
	if doneDL.Status != TransferStatusCompleted || doneDL.SHA256 != dlSHA || !doneDL.ChecksumVerified {
		t.Fatalf("resumed download failed integrity check: %+v", doneDL)
	}
	art, err := mgr2.GetFileTransferArtifact(ctx, siteID, persistDL.ID)
	if err != nil {
		t.Fatalf("GetFileTransferArtifact: %v", err)
	}
	gotDisk, err := os.ReadFile(art.Path)
	if err != nil || !bytes.Equal(gotDisk, dlBytes) {
		t.Fatalf("downloaded file bytes mismatch (err=%v len=%d)", err, len(gotDisk))
	}

	// Also verify upload transient failure -> Retry(Restart:true) vs Retry(Restart:false).
	stageDir, err := mgr2.EnsureStagingDir()
	if err != nil {
		t.Fatalf("EnsureStagingDir: %v", err)
	}
	stagedUp := filepath.Join(stageDir, "up-persist.bin")
	if err := os.WriteFile(stagedUp, upBytes, 0o600); err != nil {
		t.Fatalf("write staged upload: %v", err)
	}
	host.remoteFS.mu.Lock()
	host.remoteFS.transientFailAt["ul:/sandbox/up_resume.bin"] = 16 * 1024
	host.remoteFS.mu.Unlock()

	upTask, err := mgr2.StartFileUploadTransfer(ctx, hostdeps.AdminActor(), siteID, StartUploadTransferInput{
		RemotePath:        "/sandbox/up_resume.bin",
		StagedFilePath:    stagedUp,
		TotalBytes:        int64(len(upBytes)),
		Overwrite:         true,
		ChunkSize:         8 * 1024,
		ChunkMaxRetries:   &zero,
		ChecksumAlgorithm: fsmanager.ChecksumSHA256,
	})
	if err != nil {
		t.Fatalf("StartFileUploadTransfer: %v", err)
	}
	failedUp := waitManagerTaskTerminal(t, mgr2, siteID, upTask.ID)
	if failedUp.Status != TransferStatusFailed || !failedUp.Resumable || failedUp.ResumeOffset != 16*1024 {
		t.Fatalf("expected resumable failed upload at 16 KiB, got %+v", failedUp)
	}
	if _, err := mgr2.RetryFileTransfer(ctx, hostdeps.AdminActor(), siteID, upTask.ID, RetryTransferInput{Restart: false}); err != nil {
		t.Fatalf("RetryFileTransfer(upload resume): %v", err)
	}
	doneUp := waitManagerTaskTerminal(t, mgr2, siteID, upTask.ID)
	if doneUp.Status != TransferStatusCompleted || doneUp.SHA256 != upSHA {
		t.Fatalf("resumed upload did not complete with expected SHA256: %+v", doneUp)
	}
	remoteUpBytes, ok := host.remoteFS.getFile("/sandbox/up_resume.bin")
	if !ok || !bytes.Equal(remoteUpBytes, upBytes) {
		t.Fatalf("remote uploaded payload mismatch")
	}

	if _, err := mgr2.ClearFinishedFileTransfers(ctx, siteID); err != nil {
		t.Fatalf("ClearFinishedFileTransfers: %v", err)
	}
	assertSummaryConservation(t, mgr2, siteID)
	partsAfter, stagedAfter := findDiskPartAndStagedFiles(wsDir)
	if len(partsAfter) != 0 || len(stagedAfter) != 0 {
		t.Fatalf("orphaned files after ClearFinished: parts=%v staged=%v", partsAfter, stagedAfter)
	}
}

func runRealFatalCancelArchiveAndPruningScenario(t *testing.T) {
	ctx := context.Background()
	wsDir, host, siteID := newRealTransferEnv(t)
	mgr := NewManager(host, wsDir)
	defer mgr.Close()
	mgr.maxFinishedPerSite = 4

	dlBytes, dlSHA := makePayloadBytes(9003, 24*1024)
	host.remoteFS.setFile("/sandbox/fatal.bin", dlBytes)
	host.remoteFS.setFile("/sandbox/ok.bin", dlBytes)
	host.remoteFS.mu.Lock()
	host.remoteFS.fatalFailPaths["dl:/sandbox/fatal.bin"] = "permission_denied"
	host.remoteFS.mu.Unlock()

	zero := 0
	// 1. Fatal error (permission_denied) must NOT preserve a resumable .part file.
	fatalDL, err := mgr.StartFileDownloadTransfer(ctx, hostdeps.AdminActor(), siteID, StartDownloadTransferInput{
		RemotePath:        "/sandbox/fatal.bin",
		Destination:       TransferDestBrowser,
		ChunkSize:         8 * 1024,
		ChunkMaxRetries:   &zero,
		ChecksumAlgorithm: fsmanager.ChecksumSHA256,
	})
	if err != nil {
		t.Fatalf("StartFileDownloadTransfer(fatal): %v", err)
	}
	doneFatal := waitManagerTaskTerminal(t, mgr, siteID, fatalDL.ID)
	if doneFatal.Status != TransferStatusFailed || doneFatal.Resumable || doneFatal.ErrorCode != "permission_denied" {
		t.Fatalf("expected non-resumable permission_denied failure, got %+v", doneFatal)
	}
	if err := mgr.DeleteFileTransfer(ctx, siteID, fatalDL.ID); err != nil {
		t.Fatalf("DeleteFileTransfer: %v", err)
	}

	// 2. Archived-site gating rejects Start and Retry, and CancelSite aborts active work.
	gateEnt, releaseGate := host.remoteFS.installGate("dl:/sandbox/ok.bin", 8*1024)
	runningDL, err := mgr.StartFileDownloadTransfer(ctx, hostdeps.AdminActor(), siteID, StartDownloadTransferInput{
		RemotePath:        "/sandbox/ok.bin",
		Destination:       TransferDestWorkspace,
		SaveAs:            "archive_cancel.bin",
		ChunkSize:         8 * 1024,
		ChunkMaxRetries:   &zero,
		ChecksumAlgorithm: fsmanager.ChecksumSHA256,
	})
	if err != nil {
		t.Fatalf("StartFileDownloadTransfer(running): %v", err)
	}
	<-gateEnt
	archivedAt := hostdeps.NowRFC3339()
	if err := host.st.SetSiteArchivedAt(ctx, siteID, &archivedAt); err != nil {
		t.Fatalf("SetSiteArchivedAt: %v", err)
	}
	mgr.CancelSite(siteID, "site archived")
	releaseGate()
	canceledTask := waitManagerTaskTerminal(t, mgr, siteID, runningDL.ID)
	if canceledTask.Status != TransferStatusCanceled {
		t.Fatalf("expected canceled status on site archive, got %+v", canceledTask)
	}
	if _, err := mgr.StartFileDownloadTransfer(ctx, hostdeps.AdminActor(), siteID, StartDownloadTransferInput{
		RemotePath:        "/sandbox/ok.bin",
		Destination:       TransferDestWorkspace,
		ChunkSize:         8 * 1024,
		ChecksumAlgorithm: fsmanager.ChecksumSHA256,
	}); !errors.Is(err, hostdeps.ErrSiteArchived) {
		t.Fatalf("Start on archived site err=%v, want ErrSiteArchived", err)
	}
	if _, err := mgr.RetryFileTransfer(ctx, hostdeps.AdminActor(), siteID, runningDL.ID, RetryTransferInput{Restart: true}); !errors.Is(err, hostdeps.ErrSiteArchived) {
		t.Fatalf("Retry on archived site err=%v, want ErrSiteArchived", err)
	}
	if err := host.st.SetSiteArchivedAt(ctx, siteID, nil); err != nil {
		t.Fatalf("Unarchive site: %v", err)
	}

	// Retry with Restart:true after unarchiving completes cleanly.
	if _, err := mgr.RetryFileTransfer(ctx, hostdeps.AdminActor(), siteID, runningDL.ID, RetryTransferInput{Restart: true}); err != nil {
		t.Fatalf("RetryFileTransfer after unarchive: %v", err)
	}
	recompleted := waitManagerTaskTerminal(t, mgr, siteID, runningDL.ID)
	if recompleted.Status != TransferStatusCompleted || recompleted.SHA256 != dlSHA {
		t.Fatalf("retry after unarchive failed: %+v", recompleted)
	}

	// 3. Finished-task pruning keeps at most maxFinishedPerSite (4) terminal entries and cleans browser artifacts.
	for i := range 6 {
		tk, err := mgr.StartFileDownloadTransfer(ctx, hostdeps.AdminActor(), siteID, StartDownloadTransferInput{
			RemotePath:        "/sandbox/ok.bin",
			Destination:       TransferDestBrowser,
			SaveAs:            fmt.Sprintf("prune_%d.bin", i),
			ChunkSize:         8 * 1024,
			ChunkMaxRetries:   &zero,
			ChecksumAlgorithm: fsmanager.ChecksumSHA256,
		})
		if err != nil {
			t.Fatalf("StartFileDownloadTransfer(prune %d): %v", i, err)
		}
		done := waitManagerTaskTerminal(t, mgr, siteID, tk.ID)
		if done.Status != TransferStatusCompleted || done.SHA256 != dlSHA {
			t.Fatalf("prune download %d failed: %+v", i, done)
		}
	}
	listed := assertSummaryConservation(t, mgr, siteID)
	if listed.Summary.Total != 4 || listed.Summary.Completed != 4 {
		t.Fatalf("expected finished-task pruning to cap terminal tasks at 4, got %+v", listed.Summary)
	}
	if _, err := mgr.ClearFinishedFileTransfers(ctx, siteID); err != nil {
		t.Fatalf("ClearFinishedFileTransfers: %v", err)
	}
	partsAfter, stagedAfter := findDiskPartAndStagedFiles(wsDir)
	if len(partsAfter) != 0 || len(stagedAfter) != 0 {
		t.Fatalf("orphaned files after pruning + ClearFinished: parts=%v staged=%v", partsAfter, stagedAfter)
	}
}

// ==================== Randomized Stateful Execution Harness ====================

func TestTransferManagerRandomizedStatefulProperty(t *testing.T) {
	seeds := []uint64{17, 41, 89}
	for _, seed := range seeds {
		t.Run(fmt.Sprintf("seed=%d", seed), func(t *testing.T) {
			runRandomizedTransferSequence(t, seed)
		})
	}
}

func isValidObservedStatusStep(prevStatus TransferStatus, prevErrCode string, curStatus TransferStatus, curErrCode string, retried, restarted bool) bool {
	if prevStatus == "" || prevStatus == curStatus && prevErrCode == curErrCode {
		return true
	}
	switch prevStatus {
	case TransferStatusQueued:
		return curStatus == TransferStatusRunning || curStatus == TransferStatusCompleted ||
			curStatus == TransferStatusFailed || curStatus == TransferStatusCanceled
	case TransferStatusRunning:
		return curStatus == TransferStatusCompleted || curStatus == TransferStatusFailed ||
			curStatus == TransferStatusCanceled
	case TransferStatusCompleted, TransferStatusFailed, TransferStatusCanceled:
		if retried {
			return true
		}
		if restarted && curStatus == TransferStatusFailed && curErrCode == "interrupted" {
			return true
		}
		return false
	default:
		return false
	}
}

func runRandomizedTransferSequence(t *testing.T, seed uint64) {
	t.Helper()
	ctx := context.Background()
	rng := rand.New(rand.NewPCG(seed, seed^0xa5a5a5a55a5a5a5a))
	wsDir, host, siteID := newRealTransferEnv(t)
	mgr := NewManager(host, wsDir)
	mgr.maxFinishedPerSite = 8
	defer func() {
		if mgr != nil {
			mgr.Close()
		}
	}()

	type tracked struct {
		id         string
		direction  TransferDirection
		remotePath string
		wantBytes  []byte
		wantSHA    string
		lastStatus TransferStatus
		lastErr    string
	}
	var trackedTasks []*tracked
	byID := map[string]*tracked{}

	// Seed 4 deterministic remote files for downloads.
	remoteFiles := make([]string, 4)
	remotePayloads := make(map[string][]byte, 4)
	remoteSHAs := make(map[string]string, 4)
	for i := range 4 {
		rp := fmt.Sprintf("/sandbox/rand_dl_%d.bin", i)
		data, sha := makePayloadBytes(seed*100+uint64(i), (2+i)*8*1024)
		host.remoteFS.setFile(rp, data)
		remoteFiles[i] = rp
		remotePayloads[rp] = data
		remoteSHAs[rp] = sha
	}

	siteArchived := false
	zero := 0
	steps := 28
	if testing.Short() {
		steps = 18
	}

	observeAndCheck := func(retriedID string, didRestart bool) {
		resp := assertSummaryConservation(t, mgr, siteID)
		for i := range resp.Transfers {
			item := resp.Transfers[i]
			tr, ok := byID[item.ID]
			if !ok {
				continue
			}
			if !isValidObservedStatusStep(tr.lastStatus, tr.lastErr, item.Status, item.ErrorCode, tr.id == retriedID, didRestart) {
				t.Fatalf("invalid status transition on %s: %s(%s) -> %s(%s)",
					item.ID, tr.lastStatus, tr.lastErr, item.Status, item.ErrorCode)
			}
			tr.lastStatus = item.Status
			tr.lastErr = item.ErrorCode

			if item.Status == TransferStatusCompleted {
				if item.SHA256 != tr.wantSHA || !item.ChecksumVerified {
					t.Fatalf("completed task %s SHA256=%s verified=%v, want %s", item.ID, item.SHA256, item.ChecksumVerified, tr.wantSHA)
				}
				switch {
				case tr.direction == TransferDirectionUpload:
					got, ok := host.remoteFS.getFile(tr.remotePath)
					if !ok || !bytes.Equal(got, tr.wantBytes) {
						t.Fatalf("completed upload %s remote bytes mismatch", item.ID)
					}
				case item.Destination == TransferDestWorkspace || item.ArtifactAvailable:
					art, err := mgr.GetFileTransferArtifact(ctx, siteID, item.ID)
					if err != nil {
						t.Fatalf("GetFileTransferArtifact(%s): %v", item.ID, err)
					}
					got, err := os.ReadFile(art.Path)
					if err != nil || !bytes.Equal(got, tr.wantBytes) {
						t.Fatalf("completed download %s artifact bytes mismatch: err=%v", item.ID, err)
					}
				default:
					if _, err := mgr.GetFileTransferArtifact(ctx, siteID, item.ID); !errors.Is(err, store.ErrNotFound) {
						t.Fatalf("expected ErrNotFound for post-restart browser download artifact %s, got %v", item.ID, err)
					}
				}
			}
		}
	}

	for step := range steps {
		op := rng.IntN(9)
		retriedID := ""
		didRestart := false

		switch op {
		case 0, 1: // Start upload
			upPath := fmt.Sprintf("/sandbox/rand_up_%d_%d.bin", seed, step)
			data, sha := makePayloadBytes(seed*1000+uint64(step), (2+rng.IntN(3))*8*1024)
			stageDir, err := mgr.EnsureStagingDir()
			if err != nil {
				t.Fatalf("EnsureStagingDir: %v", err)
			}
			staged := filepath.Join(stageDir, fmt.Sprintf("up-%d.bin", step))
			if err := os.WriteFile(staged, data, 0o600); err != nil {
				t.Fatalf("write staged upload: %v", err)
			}
			switch rng.IntN(4) {
			case 1:
				host.remoteFS.mu.Lock()
				host.remoteFS.transientFailAt["ul:"+upPath] = 8 * 1024
				host.remoteFS.mu.Unlock()
			case 2:
				host.remoteFS.mu.Lock()
				host.remoteFS.fatalFailPaths["ul:"+upPath] = "permission_denied"
				host.remoteFS.mu.Unlock()
			}
			persist := rng.IntN(2) == 0
			tk, err := mgr.StartFileUploadTransfer(ctx, hostdeps.AdminActor(), siteID, StartUploadTransferInput{
				RemotePath:           upPath,
				StagedFilePath:       staged,
				TotalBytes:           int64(len(data)),
				Overwrite:            true,
				ChunkSize:            8 * 1024,
				ChunkMaxRetries:      &zero,
				PersistPartOnRestart: persist,
				ChecksumAlgorithm:    fsmanager.ChecksumSHA256,
			})
			switch {
			case siteArchived:
				if !errors.Is(err, hostdeps.ErrSiteArchived) {
					t.Fatalf("expected ErrSiteArchived on StartUpload, got %v", err)
				}
			case err != nil:
				t.Fatalf("StartFileUploadTransfer: %v", err)
			default:
				tr := &tracked{
					id: tk.ID, direction: TransferDirectionUpload, remotePath: upPath,
					wantBytes: data, wantSHA: sha, lastStatus: tk.Status, lastErr: tk.ErrorCode,
				}
				trackedTasks = append(trackedTasks, tr)
				byID[tk.ID] = tr
			}

		case 2, 3: // Start download
			rp := remoteFiles[rng.IntN(len(remoteFiles))]
			dest := TransferDestWorkspace
			if rng.IntN(2) == 0 {
				dest = TransferDestBrowser
			}
			if rng.IntN(3) == 0 {
				host.remoteFS.mu.Lock()
				host.remoteFS.transientFailAt["dl:"+rp] = 8 * 1024
				host.remoteFS.mu.Unlock()
			}
			tk, err := mgr.StartFileDownloadTransfer(ctx, hostdeps.AdminActor(), siteID, StartDownloadTransferInput{
				RemotePath:           rp,
				Destination:          dest,
				SaveAs:               fmt.Sprintf("dl_%d_%d.bin", seed, step),
				ChunkSize:            8 * 1024,
				ChunkMaxRetries:      &zero,
				PersistPartOnRestart: rng.IntN(2) == 0,
				ChecksumAlgorithm:    fsmanager.ChecksumSHA256,
			})
			switch {
			case siteArchived:
				if !errors.Is(err, hostdeps.ErrSiteArchived) {
					t.Fatalf("expected ErrSiteArchived on StartDownload, got %v", err)
				}
			case err != nil:
				t.Fatalf("StartFileDownloadTransfer: %v", err)
			default:
				tr := &tracked{
					id: tk.ID, direction: TransferDirectionDownload, remotePath: rp,
					wantBytes: remotePayloads[rp], wantSHA: remoteSHAs[rp],
					lastStatus: tk.Status, lastErr: tk.ErrorCode,
				}
				trackedTasks = append(trackedTasks, tr)
				byID[tk.ID] = tr
			}

		case 4: // Cancel a tracked task
			if len(trackedTasks) > 0 {
				target := trackedTasks[rng.IntN(len(trackedTasks))]
				_, _ = mgr.CancelFileTransfer(ctx, hostdeps.AdminActor(), siteID, target.id)
			}

		case 5: // Retry a terminal task (resume or restart)
			if len(trackedTasks) > 0 {
				target := trackedTasks[rng.IntN(len(trackedTasks))]
				cur, err := mgr.GetFileTransfer(ctx, siteID, target.id)
				if err == nil && IsTerminalTransferStatus(cur.Status) {
					host.remoteFS.mu.Lock()
					delete(host.remoteFS.fatalFailPaths, "ul:"+target.remotePath)
					delete(host.remoteFS.fatalFailPaths, "dl:"+target.remotePath)
					host.remoteFS.mu.Unlock()
					restart := rng.IntN(2) == 0
					_, retryErr := mgr.RetryFileTransfer(ctx, hostdeps.AdminActor(), siteID, target.id, RetryTransferInput{
						Restart: restart,
					})
					if siteArchived {
						if !errors.Is(retryErr, hostdeps.ErrSiteArchived) {
							t.Fatalf("expected ErrSiteArchived on Retry, got %v", retryErr)
						}
					} else if retryErr == nil {
						retriedID = target.id
					}
				}
			}

		case 6: // Toggle site archive state
			if !siteArchived {
				ts := hostdeps.NowRFC3339()
				if err := host.st.SetSiteArchivedAt(ctx, siteID, &ts); err != nil {
					t.Fatalf("SetSiteArchivedAt: %v", err)
				}
				mgr.CancelSite(siteID, "archived")
				siteArchived = true
			} else {
				if err := host.st.SetSiteArchivedAt(ctx, siteID, nil); err != nil {
					t.Fatalf("Unarchive: %v", err)
				}
				siteArchived = false
			}

		case 7: // Delete or ClearFinished
			if rng.IntN(2) == 0 && len(trackedTasks) > 0 {
				target := trackedTasks[rng.IntN(len(trackedTasks))]
				if cur, err := mgr.GetFileTransfer(ctx, siteID, target.id); err == nil && IsTerminalTransferStatus(cur.Status) {
					_ = mgr.DeleteFileTransfer(ctx, siteID, target.id)
				}
			} else {
				_, _ = mgr.ClearFinishedFileTransfers(ctx, siteID)
			}

		case 8: // Application restart (Close + reload NewManager from SQLite)
			mgr.Close()
			mgr = NewManager(host, wsDir)
			mgr.maxFinishedPerSite = 8
			didRestart = true
		}

		time.Sleep(4 * time.Millisecond)
		observeAndCheck(retriedID, didRestart)
	}

	// Ensure unarchived, drain all remaining active tasks to terminal state, clear finished, and verify zero orphans.
	if siteArchived {
		_ = host.st.SetSiteArchivedAt(ctx, siteID, nil)
	}
	listed := assertSummaryConservation(t, mgr, siteID)
	for _, item := range listed.Transfers {
		if !IsTerminalTransferStatus(item.Status) {
			waitManagerTaskTerminal(t, mgr, siteID, item.ID)
		}
	}
	observeAndCheck("", false)

	if _, err := mgr.ClearFinishedFileTransfers(ctx, siteID); err != nil {
		t.Fatalf("final ClearFinishedFileTransfers: %v", err)
	}
	finalList := assertSummaryConservation(t, mgr, siteID)
	if finalList.Summary.Total != 0 {
		t.Fatalf("expected 0 transfers after draining + ClearFinished, got %+v", finalList.Summary)
	}
	partsAfter, stagedAfter := findDiskPartAndStagedFiles(wsDir)
	if len(partsAfter) != 0 || len(stagedAfter) != 0 {
		t.Fatalf("orphaned files at end of seed %d: parts=%v staged=%v", seed, partsAfter, stagedAfter)
	}
}
