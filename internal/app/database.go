package app

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"net/url"
	"os"
	"regexp"
	"strings"
	"sync"
	"time"

	"noone/internal/assets"
	"noone/internal/comm/envelope"
	"noone/internal/comm/handshake"
	"noone/internal/comm/ntlv"
	"noone/internal/comm/session"
	"noone/internal/dbmanager"
	"noone/internal/fsmanager"
	"noone/internal/javaexec"
	"noone/internal/store"
)

type dbMemJarSyncKey struct {
	svc     *Service
	siteID  string
	keyHash string
}

type dbMemJarSyncState struct {
	bootID string
	shas   map[string]struct{}
}

var (
	dbMemJarSyncMu    sync.Mutex
	dbMemJarSyncCache = make(map[dbMemJarSyncKey]*dbMemJarSyncState)
)

func clearDBMemJarSync(svc *Service, siteID string) {
	if svc == nil || strings.TrimSpace(siteID) == "" {
		return
	}
	dbMemJarSyncMu.Lock()
	for k := range dbMemJarSyncCache {
		if k.svc == svc && k.siteID == siteID {
			delete(dbMemJarSyncCache, k)
		}
	}
	dbMemJarSyncMu.Unlock()
}

func extractDriverJarIDRef(raw string) (jarID string, explicit, ok bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", false, false
	}
	if len(trimmed) >= 4 && strings.EqualFold(trimmed[:4], "jar:") {
		id := strings.TrimSpace(trimmed[4:])
		if id == "" {
			return "", true, false
		}
		return id, true, true
	}
	if strings.HasPrefix(trimmed, "jar_") &&
		!strings.ContainsAny(trimmed, `/\`) &&
		!strings.HasSuffix(strings.ToLower(trimmed), ".jar") {
		return trimmed, false, true
	}
	return "", false, false
}

type SavedQueryInput struct {
	ConnectionID string `json:"connection_id,omitempty"`
	Name         string `json:"name"`
	SQLText      string `json:"sql_text"`
}

type DatabaseExportArtifact struct {
	Path        string
	FileName    string
	SizeBytes   int64
	ContentType string
}

func dbErrorResultDetails(err error) map[string]any {
	if err == nil {
		return nil
	}
	out := map[string]any{
		"error_code":    errorCodeOf(err),
		"error_message": err.Error(),
	}
	if dbErr, ok := errors.AsType[*dbmanager.Error](err); ok {
		out["error_message"] = dbErr.Message
		if dbErr.SQLState != "" {
			out["sql_state"] = dbErr.SQLState
		}
		if dbErr.VendorCode != "" {
			out["vendor_code"] = dbErr.VendorCode
		}
		if dbErr.FailedIndex != nil {
			out["failed_index"] = *dbErr.FailedIndex
		}
	}
	return out
}

func (s *Service) cleanupSiteDatabase(ctx context.Context, siteID string) {
	clearDBMemJarSync(s, siteID)
	if s.dbMgr == nil || strings.TrimSpace(siteID) == "" {
		return
	}
	dropped := s.dbMgr.CleanupSite(siteID)
	s.bestEffortCloseRemoteDBSessions(ctx, siteID, dropped)
}

func (s *Service) cleanupSiteDatabaseLocal(siteID string) {
	clearDBMemJarSync(s, siteID)
	if s.dbMgr == nil || strings.TrimSpace(siteID) == "" {
		return
	}
	_ = s.dbMgr.CleanupSite(siteID)
}

func (s *Service) closeRemoteSiteDatabaseSessions(ctx context.Context, siteID string) {
	clearDBMemJarSync(s, siteID)
	if s.dbMgr == nil || strings.TrimSpace(siteID) == "" {
		return
	}
	dropped := s.dbMgr.CleanupSite(siteID)
	s.bestEffortCloseRemoteDBSessions(ctx, siteID, dropped)
}

func (s *Service) bestEffortCloseRemoteDBSessionsMultiSite(ctx context.Context, dropped []dbmanager.ActiveSession) {
	if len(dropped) == 0 {
		return
	}
	bySite := make(map[string][]dbmanager.ActiveSession)
	for _, d := range dropped {
		if d.Mode == "stateful" && d.RemoteSID != "" && d.SiteID != "" {
			bySite[d.SiteID] = append(bySite[d.SiteID], d)
		}
	}
	if len(bySite) == 0 {
		return
	}
	closeCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	for siteID, list := range bySite {
		s.bestEffortCloseRemoteDBSessions(closeCtx, siteID, list)
	}
}

// CloseSiteDatabaseSessions closes all active database sessions for a site (e.g. when a site desktop window closes).
func (s *Service) CloseSiteDatabaseSessions(ctx context.Context, siteID string) {
	if s.dbMgr == nil || strings.TrimSpace(siteID) == "" {
		return
	}
	dropped := s.dbMgr.CleanupSite(siteID)
	s.bestEffortCloseRemoteDBSessions(ctx, siteID, dropped)
}

func (s *Service) bestEffortCloseRemoteDBSessions(ctx context.Context, siteID string, dropped []dbmanager.ActiveSession) {
	if len(dropped) == 0 {
		return
	}
	hasRemote := false
	for _, d := range dropped {
		if d.Mode == "stateful" && d.RemoteSID != "" {
			hasRemote = true
			break
		}
	}
	if !hasRemote {
		return
	}
	closeCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	call, err := s.newRemotePluginClient(closeCtx, siteID, 3*time.Second)
	if err != nil {
		return
	}
	defer call.cancel()
	payload, entry, pluginVer, _, err := s.resolveBuiltinPluginArtifact(call.ctx, call.site, call.keys, call.sess, dbmanager.PluginID)
	if err != nil {
		return
	}
	forceUnary := !isNativeWebSocketSite(call.site.Endpoint, call.site.Capabilities)
	for _, d := range dropped {
		if d.Mode != "stateful" || d.RemoteSID == "" {
			continue
		}
		_, _ = call.sess.InvokePlugin(call.ctx, session.PluginExecRequest{
			PluginID:   dbmanager.PluginID,
			PluginVer:  pluginVer,
			Payload:    payload,
			Entry:      entry,
			Args:       dbmanager.BuildPluginArgs(dbmanager.ActionParams{Action: "close", SID: d.RemoteSID, TimeoutMS: 3000}),
			TimeoutMS:  3000,
			ForceUnary: forceUnary,
		})
	}
}

func (s *Service) buildDBSiteContext(ctx context.Context, siteID string, timeout time.Duration) (*dbmanager.SiteContext, func(), error) {
	return s.buildDBPluginSiteContext(ctx, siteID, dbmanager.PluginID, timeout)
}

func (s *Service) buildDBInspectorSiteContext(ctx context.Context, siteID string, timeout time.Duration) (*dbmanager.SiteContext, func(), error) {
	return s.buildDBPluginSiteContext(ctx, siteID, dbmanager.InspectorPluginID, timeout)
}

func (s *Service) buildDBPluginSiteContext(ctx context.Context, siteID, pluginID string, timeout time.Duration) (*dbmanager.SiteContext, func(), error) {
	if timeout <= 0 {
		timeout = s.fileTimeout
	}
	call, err := s.newRemotePluginClient(ctx, siteID, timeout)
	if err != nil {
		return nil, func() {}, err
	}
	payload, entry, pluginVer, variantID, err := s.resolveBuiltinPluginArtifact(call.ctx, call.site, call.keys, call.sess, pluginID)
	if err != nil {
		call.cancel()
		if errors.Is(err, assets.ErrUnsupportedRuntime) {
			return nil, func() {}, dbmanager.NewError(dbmanager.CodeEngineUnsupported, fmt.Sprintf("%s plugin is not available for runtime %q", pluginID, call.site.Runtime))
		}
		return nil, func() {}, err
	}

	activeTr := s.ActiveTransportForSite(call.site.ID)
	streamUpgraded := activeTr != "" && activeTr != string(handshake.TransportUnaryHTTP)
	nativeWS := isNativeWebSocketSite(call.site.Endpoint, call.site.Capabilities)
	tp := call.site.TrafficProfile

	siteCtx := &dbmanager.SiteContext{
		SiteID:          call.site.ID,
		Runtime:         call.site.Runtime,
		VariantID:       variantID,
		PluginVer:       pluginVer,
		NativeWebSocket: nativeWS,
		StreamUpgraded:  streamUpgraded,
		TrafficProfile:  tp,
		Invoke: func(invCtx context.Context, args map[string]any, opts dbmanager.InvokeOptions) (*dbmanager.InvokeResponse, error) {
			if pluginID == dbmanager.PluginID && strings.EqualFold(call.site.Runtime, "java") {
				return s.invokeJavaDBManagerWithMemJars(invCtx, call.site, call.keys, call.sess, pluginID, pluginVer, payload, entry, args, opts)
			}
			resp, invErr := call.sess.InvokePlugin(invCtx, session.PluginExecRequest{
				PluginID:   pluginID,
				PluginVer:  pluginVer,
				Payload:    payload,
				Entry:      entry,
				Args:       args,
				TimeoutMS:  opts.TimeoutMS,
				ForceUnary: opts.ForceUnary,
			})
			if invErr != nil {
				return nil, invErr
			}
			if !resp.OK {
				code := strings.TrimSpace(resp.ErrorCode)
				if code == "" {
					code = dbmanager.CodeExecFailed
				}
				return nil, dbmanager.ClassifyError(code, resp.ErrorMessage, "", "")
			}
			return &dbmanager.InvokeResponse{
				Data:           resp.Data,
				EndpointID:     resp.EndpointID,
				BootInstanceID: resp.BootInstanceID,
				DurationMS:     resp.DurationMS,
			}, nil
		},
	}
	return siteCtx, call.cancel, nil
}

type resolvedDBMemJar struct {
	jarID string
	label string
	sha   string
	bytes []byte
}

func (s *Service) lookupCachedJarForDB(siteID, jarID string) (diskPath string, rawBytes []byte, sha string, found bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	cur := s.pluginClients[siteID]
	if cur == nil {
		return "", nil, "", false
	}
	dp := cur.loadedJarDiskPath[jarID]
	sh := strings.ToLower(strings.TrimSpace(cur.loadedJarSHA[jarID]))
	if dp != "" && dp != memoryJarSentinelPath {
		return dp, nil, sh, true
	}
	if b := cur.loadedJarBytes[jarID]; len(b) > 0 {
		copied := append([]byte(nil), b...)
		if sh == "" {
			sh = javaexec.SHA256Hex(copied)
		}
		return "", copied, sh, true
	}
	return "", nil, sh, false
}

func (s *Service) resolveJavaDriverJarHandle(
	ctx context.Context,
	site *store.Site,
	keys envelope.DerivedKeys,
	sess session.EndpointSession,
	jarID string,
	explicit bool,
) (diskPath string, rawBytes []byte, sha string, matched bool, err error) {
	if dp, rb, sh, ok := s.lookupCachedJarForDB(site.ID, jarID); ok {
		return dp, rb, sh, true, nil
	}
	hostSHA, herr := s.lookupParentJarSHAFromHost(ctx, site, keys, sess, jarID, nil)
	if herr != nil {
		if explicit {
			return "", nil, "", false, dbmanager.NewError(dbmanager.CodeDriverLoadFailed, "mounted JAR handle not found: "+jarID)
		}
		return "", nil, "", false, nil
	}
	if dp, rb, sh, ok := s.lookupCachedJarForDB(site.ID, jarID); ok {
		return dp, rb, firstNonEmpty(sh, hostSHA), true, nil
	}
	rb, sh2, ferr := s.fetchOrLookupLoadedJarForCompile(ctx, site, keys, sess, jarID, nil)
	if ferr != nil {
		return "", nil, "", false, dbmanager.NewError(dbmanager.CodeDriverLoadFailed, "failed to resolve memory JAR "+jarID+": "+ferr.Error())
	}
	if len(rb) == 0 {
		return "", nil, "", false, dbmanager.NewError(dbmanager.CodeDriverLoadFailed, "memory JAR handle has empty bytes: "+jarID)
	}
	finalSHA := strings.ToLower(strings.TrimSpace(firstNonEmpty(sh2, hostSHA, javaexec.SHA256Hex(rb))))
	return "", rb, finalSHA, true, nil
}

func extractArgLibStrings(raw any) ([]string, bool) {
	switch v := raw.(type) {
	case []any:
		out := make([]string, 0, len(v))
		for _, item := range v {
			if str := strings.TrimSpace(ntlv.ScalarString(item)); str != "" {
				out = append(out, str)
			}
		}
		return out, true
	case []string:
		out := make([]string, 0, len(v))
		for _, item := range v {
			if str := strings.TrimSpace(item); str != "" {
				out = append(out, str)
			}
		}
		return out, true
	case string:
		if trimmed := strings.TrimSpace(v); trimmed != "" {
			return []string{trimmed}, true
		}
		return nil, true
	default:
		return nil, false
	}
}

func (s *Service) invokeJavaDBManagerWithMemJars(
	ctx context.Context,
	site *store.Site,
	keys envelope.DerivedKeys,
	sess session.EndpointSession,
	pluginID, pluginVer string,
	payload []byte,
	entry string,
	args map[string]any,
	opts dbmanager.InvokeOptions,
) (*dbmanager.InvokeResponse, error) {
	topLibs, hasTopLibs := extractArgLibStrings(args["libs"])
	connMap, hasConnMap := args["c"].(map[string]any)
	var connLibs []string
	var hasConnLibs bool
	if hasConnMap {
		connLibs, hasConnLibs = extractArgLibStrings(connMap["libs"])
	}

	needInspect := false
	for _, lib := range topLibs {
		if _, _, ok := extractDriverJarIDRef(lib); ok {
			needInspect = true
			break
		}
	}
	if !needInspect {
		for _, lib := range connLibs {
			if _, _, ok := extractDriverJarIDRef(lib); ok {
				needInspect = true
				break
			}
		}
	}

	callOnce := func(execArgs map[string]any) (*session.PluginExecResponse, error) {
		return sess.InvokePlugin(ctx, session.PluginExecRequest{
			PluginID:   pluginID,
			PluginVer:  pluginVer,
			Payload:    payload,
			Entry:      entry,
			Args:       execArgs,
			TimeoutMS:  opts.TimeoutMS,
			ForceUnary: opts.ForceUnary,
		})
	}

	toInvokeResponse := func(resp *session.PluginExecResponse) (*dbmanager.InvokeResponse, error) {
		if !resp.OK {
			code := strings.TrimSpace(resp.ErrorCode)
			if code == "" {
				code = dbmanager.CodeExecFailed
			}
			return nil, dbmanager.ClassifyError(code, resp.ErrorMessage, "", "")
		}
		return &dbmanager.InvokeResponse{
			Data:           resp.Data,
			EndpointID:     resp.EndpointID,
			BootInstanceID: resp.BootInstanceID,
			DurationMS:     resp.DurationMS,
		}, nil
	}

	if !needInspect {
		resp, err := callOnce(args)
		if err != nil {
			return nil, err
		}
		return toInvokeResponse(resp)
	}

	memBySHA := make(map[string]resolvedDBMemJar)
	memOrder := make([]string, 0, 4)
	rewriteLibs := func(src []string) ([]any, bool, error) {
		out := make([]any, 0, len(src))
		changed := false
		for _, item := range src {
			jarID, explicit, isRef := extractDriverJarIDRef(item)
			if !isRef {
				out = append(out, item)
				continue
			}
			dp, rb, sha, matched, rerr := s.resolveJavaDriverJarHandle(ctx, site, keys, sess, jarID, explicit)
			if rerr != nil {
				return nil, false, rerr
			}
			if !matched {
				out = append(out, item)
				continue
			}
			changed = true
			if dp != "" {
				out = append(out, dp)
				continue
			}
			if _, exists := memBySHA[sha]; !exists {
				memBySHA[sha] = resolvedDBMemJar{
					jarID: jarID,
					label: "jar:" + jarID,
					sha:   sha,
					bytes: rb,
				}
				memOrder = append(memOrder, sha)
			}
		}
		return out, changed, nil
	}

	var newTopLibs []any
	var topChanged bool
	var err error
	if hasTopLibs {
		newTopLibs, topChanged, err = rewriteLibs(topLibs)
		if err != nil {
			return nil, err
		}
	}
	var newConnLibs []any
	var connChanged bool
	if hasConnLibs {
		newConnLibs, connChanged, err = rewriteLibs(connLibs)
		if err != nil {
			return nil, err
		}
	}

	if !topChanged && !connChanged {
		resp, err := callOnce(args)
		if err != nil {
			return nil, err
		}
		return toInvokeResponse(resp)
	}

	kh := hex.EncodeToString(keys.Magic[:])
	syncKey := dbMemJarSyncKey{svc: s, siteID: site.ID, keyHash: kh}

	buildAttemptArgs := func(forceUploadAll bool) (map[string]any, []string, bool) {
		clonedArgs := make(map[string]any, len(args)+4)
		maps.Copy(clonedArgs, args)

		var clonedConn map[string]any
		if hasConnMap {
			clonedConn = make(map[string]any, len(connMap)+4)
			maps.Copy(clonedConn, connMap)
			if hasConnLibs {
				if len(newConnLibs) > 0 {
					clonedConn["libs"] = newConnLibs
				} else {
					delete(clonedConn, "libs")
				}
			}
			clonedArgs["c"] = clonedConn
		}
		if hasTopLibs {
			if len(newTopLibs) > 0 {
				clonedArgs["libs"] = newTopLibs
			} else {
				delete(clonedArgs, "libs")
			}
		}

		if len(memOrder) == 0 {
			return clonedArgs, nil, false
		}

		var syncedSet map[string]struct{}
		if !forceUploadAll {
			dbMemJarSyncMu.Lock()
			if st := dbMemJarSyncCache[syncKey]; st != nil && len(st.shas) > 0 {
				syncedSet = make(map[string]struct{}, len(st.shas))
				maps.Copy(syncedSet, st.shas)
			}
			dbMemJarSyncMu.Unlock()
		}

		memJarsMap := make(map[string]any)
		memJarSHAs := make([]any, 0, len(memOrder))
		memJarLabels := make(map[string]any, len(memOrder))
		uploadedSHAs := make([]string, 0, len(memOrder))
		usedSHARefs := false
		for _, sha := range memOrder {
			mj := memBySHA[sha]
			memJarLabels[sha] = mj.label
			if syncedSet != nil {
				if _, ok := syncedSet[sha]; ok {
					memJarSHAs = append(memJarSHAs, sha)
					usedSHARefs = true
					continue
				}
			}
			memJarsMap[mj.label] = mj.bytes
			uploadedSHAs = append(uploadedSHAs, sha)
		}

		attach := func(dst map[string]any) {
			if len(memJarsMap) > 0 {
				dst["mem_jars"] = memJarsMap
			} else {
				delete(dst, "mem_jars")
			}
			if len(memJarSHAs) > 0 {
				dst["mem_jar_shas"] = memJarSHAs
			} else {
				delete(dst, "mem_jar_shas")
			}
			if len(memJarLabels) > 0 {
				dst["mem_jar_labels"] = memJarLabels
			}
		}
		if clonedConn != nil {
			attach(clonedConn)
		}
		act := strings.ToLower(strings.TrimSpace(ntlv.ScalarString(clonedArgs["a"])))
		if clonedConn == nil || act == "drivers" {
			attach(clonedArgs)
		}
		return clonedArgs, uploadedSHAs, usedSHARefs
	}

	attemptArgs, uploadedSHAs, usedSHARefs := buildAttemptArgs(false)
	resp, err := callOnce(attemptArgs)
	if err != nil {
		return nil, err
	}
	if resp.OK && usedSHARefs &&
		ntlv.ScalarString(resp.Data["ok"]) == "0" &&
		ntlv.ScalarString(resp.Data["error_code"]) == "mem_jar_cache_miss" {
		dbMemJarSyncMu.Lock()
		delete(dbMemJarSyncCache, syncKey)
		dbMemJarSyncMu.Unlock()

		attemptArgs, uploadedSHAs, _ = buildAttemptArgs(true)
		resp, err = callOnce(attemptArgs)
		if err != nil {
			return nil, err
		}
	}

	if resp.OK && len(memOrder) > 0 && ntlv.ScalarString(resp.Data["error_code"]) != "mem_jar_cache_miss" {
		dbMemJarSyncMu.Lock()
		st := dbMemJarSyncCache[syncKey]
		if st == nil || (resp.BootInstanceID != "" && st.bootID != "" && st.bootID != resp.BootInstanceID) {
			st = &dbMemJarSyncState{
				bootID: resp.BootInstanceID,
				shas:   make(map[string]struct{}),
			}
			dbMemJarSyncCache[syncKey] = st
		} else if st.bootID == "" && resp.BootInstanceID != "" {
			st.bootID = resp.BootInstanceID
		}
		for _, sha := range uploadedSHAs {
			st.shas[sha] = struct{}{}
		}
		dbMemJarSyncMu.Unlock()
	}
	return toInvokeResponse(resp)
}

// buildPersistentDBSiteContext builds a SiteContext that acquires a fresh per-call session on each invocation,
// suitable for long-running background export goroutines whose lifetime exceeds the HTTP request.
func (s *Service) buildPersistentDBSiteContext(ctx context.Context, siteID string) (*dbmanager.SiteContext, error) {
	site, err := s.store.GetSite(ctx, siteID)
	if err != nil {
		return nil, err
	}
	if site.ArchivedAt != nil {
		return nil, ErrSiteArchived
	}
	activeTr := s.ActiveTransportForSite(site.ID)
	streamUpgraded := activeTr != "" && activeTr != string(handshake.TransportUnaryHTTP)
	nativeWS := isNativeWebSocketSite(site.Endpoint, site.Capabilities)
	return &dbmanager.SiteContext{
		SiteID:          site.ID,
		Runtime:         site.Runtime,
		PluginVer:       dbmanager.PluginVer,
		NativeWebSocket: nativeWS,
		StreamUpgraded:  streamUpgraded,
		TrafficProfile:  site.TrafficProfile,
		Invoke: func(invCtx context.Context, args map[string]any, opts dbmanager.InvokeOptions) (*dbmanager.InvokeResponse, error) {
			t := max(s.fileTimeout, time.Duration(opts.TimeoutMS)*time.Millisecond+5*time.Second)
			sc, cleanup, err := s.buildDBSiteContext(invCtx, siteID, t)
			if err != nil {
				return nil, err
			}
			defer cleanup()
			return sc.Invoke(invCtx, args, opts)
		},
	}, nil
}

func (s *Service) checkSiteDBConnectionAllowedRoots(siteID, runtime string, conn *dbmanager.Connection, allowedRoots []string) error {
	if len(allowedRoots) == 0 || conn == nil {
		return nil
	}
	if conn.Java != nil && len(conn.Java.DriverLibs) > 0 {
		hasJarRef := false
		for _, lib := range conn.Java.DriverLibs {
			if _, _, ok := extractDriverJarIDRef(lib); ok {
				hasJarRef = true
				break
			}
		}
		if hasJarRef {
			cloned := *conn
			javaCopy := *conn.Java
			resolvedLibs := make([]string, 0, len(conn.Java.DriverLibs))
			for _, lib := range conn.Java.DriverLibs {
				jarID, _, isRef := extractDriverJarIDRef(lib)
				if !isRef {
					resolvedLibs = append(resolvedLibs, lib)
					continue
				}
				dp, rb, _, found := s.lookupCachedJarForDB(siteID, jarID)
				switch {
				case found && dp != "":
					resolvedLibs = append(resolvedLibs, dp)
				case found && len(rb) > 0:
					resolvedLibs = append(resolvedLibs, ":memory:")
				default:
					resolvedLibs = append(resolvedLibs, lib)
				}
			}
			javaCopy.DriverLibs = resolvedLibs
			cloned.Java = &javaCopy
			return checkDBConnectionAllowedRoots(runtime, &cloned, allowedRoots)
		}
	}
	return checkDBConnectionAllowedRoots(runtime, conn, allowedRoots)
}

// checkDBConnectionAllowedRoots enforces MCP allowed_roots against all local file paths
// across all database engines (SQLite, Generic/Embedded JDBC H2/HSQLDB/Derby, connection-string
// file attributes like AttachDbFilename/DBQ, TLS certificate/keystore paths, and driver/CLI paths).
func checkDBConnectionAllowedRoots(runtime string, conn *dbmanager.Connection, allowedRoots []string) error {
	if len(allowedRoots) == 0 || conn == nil {
		return nil
	}
	checkPath := func(p, label string) error {
		trimmed := strings.TrimSpace(p)
		if trimmed == "" || strings.EqualFold(trimmed, ":memory:") {
			return nil
		}
		if err := fsmanager.CheckAllowedRoots(trimmed, allowedRoots); err != nil {
			return dbmanager.NewError(dbmanager.CodePathOutsideAllowedRoots, fmt.Sprintf("%s %q is outside site allowed_roots", label, trimmed))
		}
		return nil
	}
	checkTLSFileProp := func(rawVal, label string) error {
		trimmed := strings.TrimSpace(rawVal)
		if trimmed == "" {
			return nil
		}
		if strings.HasPrefix(strings.ToLower(trimmed), "file:") {
			paths, ok := extractSQLiteTargetValue(trimmed)
			if !ok {
				return dbmanager.NewError(dbmanager.CodePathOutsideAllowedRoots, fmt.Sprintf("%s %q cannot be reliably resolved inside allowed_roots", label, trimmed))
			}
			for _, p := range paths {
				if err := checkPath(p, label); err != nil {
					return err
				}
			}
			return nil
		}
		return checkPath(trimmed, label)
	}
	checkProps := func(props map[string]string, prefix string) error {
		for k, v := range props {
			if isFilePathTLSProperty(k) {
				if err := checkTLSFileProp(v, prefix+"."+k); err != nil {
					return err
				}
			}
		}
		return nil
	}
	checkOverride := func(raw, label string, strictSQLite, isGeneric bool) error {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" {
			return nil
		}
		// 1. SQLite URLs / overrides.
		if strictSQLite || looksLikeSQLiteOverride(trimmed) {
			paths, ok := extractSQLitePathsFromOverride(trimmed)
			if !ok {
				return dbmanager.NewError(
					dbmanager.CodePathOutsideAllowedRoots,
					fmt.Sprintf("%s cannot be reliably resolved to a SQLite file path while allowed_roots is configured", label),
				)
			}
			for _, p := range paths {
				if err := checkPath(p, label); err != nil {
					return err
				}
			}
		}
		// 2. Embedded / Generic JDBC file-backed URLs (H2, HSQLDB, Derby, file:, etc.).
		if paths, handled, ok := extractEmbeddedOrFileURLPaths(trimmed, isGeneric); handled {
			if !ok {
				return dbmanager.NewError(
					dbmanager.CodePathOutsideAllowedRoots,
					fmt.Sprintf("%s cannot be reliably resolved to a local file path while allowed_roots is configured", label),
				)
			}
			for _, p := range paths {
				if err := checkPath(p, label); err != nil {
					return err
				}
			}
		}
		// 3. Query-string TLS file properties in URLs (e.g. ?sslrootcert=/etc/ca.pem).
		if _, rawQuery, hasQuery := strings.Cut(trimmed, "?"); hasQuery {
			if q, err := url.ParseQuery(rawQuery); err == nil {
				for k, vals := range q {
					if isFilePathTLSProperty(k) {
						for _, v := range vals {
							if err := checkTLSFileProp(v, label+"?"+k); err != nil {
								return err
							}
						}
					}
				}
			}
		}
		// 4. Connection-string file attributes across ALL engines (AttachDbFilename, DBQ, Initial File Name, path-like Data Source/Database, TLS props).
		if strings.Contains(trimmed, "=") {
			if err := checkConnStringFileAttributes(trimmed, label, checkPath, checkTLSFileProp); err != nil {
				return err
			}
		}
		return nil
	}

	isSQLite := conn.Engine == dbmanager.EngineSQLite
	isGeneric := conn.Engine == dbmanager.EngineGeneric

	if conn.Path != "" {
		if err := checkPath(conn.Path, "connection path"); err != nil {
			return err
		}
	}
	if isSQLite {
		if err := checkPath(conn.Database, "sqlite database"); err != nil {
			return err
		}
	} else if looksLikeLocalFilePath(conn.Database) {
		if err := checkPath(conn.Database, "connection database"); err != nil {
			return err
		}
	}
	if err := checkTLSFileProp(conn.CACertPath, "ca_cert_path"); err != nil {
		return err
	}
	if err := checkProps(conn.Properties, "properties"); err != nil {
		return err
	}

	if err := checkOverride(conn.URLOverride, "url_override", isSQLite, isGeneric); err != nil {
		return err
	}
	if err := checkOverride(conn.ConnectionStringOverride, "connection_string_override", isSQLite, isGeneric); err != nil {
		return err
	}
	if conn.ASP != nil {
		if err := checkOverride(conn.ASP.ConnectionStringOverride, "asp.connection_string_override", isSQLite, isGeneric); err != nil {
			return err
		}
	}
	if conn.PHP != nil {
		if err := checkOverride(conn.PHP.ODBCDSN, "php.odbc_dsn", isSQLite, isGeneric); err != nil {
			return err
		}
	}
	if strings.TrimSpace(runtime) != "" {
		if spec, err := dbmanager.BuildConnectionSpec(runtime, conn.ConnectionConfig); err == nil && spec != nil {
			if isSQLite {
				if err := checkPath(spec.Database, "sqlite spec.database"); err != nil {
					return err
				}
			}
			if err := checkProps(spec.Props, "spec.props"); err != nil {
				return err
			}
			if err := checkOverride(spec.URL, "spec.url", isSQLite, isGeneric); err != nil {
				return err
			}
			if err := checkOverride(spec.DSN, "spec.dsn", isSQLite, isGeneric); err != nil {
				return err
			}
			if err := checkOverride(spec.ConnStr, "spec.connstr", isSQLite, isGeneric); err != nil {
				return err
			}
		}
	}

	if conn.Java != nil {
		if conn.Java.PoolLocator != nil && strings.TrimSpace(conn.Java.PoolLocator.JDBCURL) != "" {
			poolJDBCURL := strings.TrimSpace(conn.Java.PoolLocator.JDBCURL)
			if err := checkOverride(poolJDBCURL, "java.pool_locator.jdbc_url", isSQLite || looksLikeSQLiteOverride(poolJDBCURL), true); err != nil {
				return err
			}
		}
		for _, lib := range conn.Java.DriverLibs {
			if err := checkPath(lib, "java driver_lib"); err != nil {
				return err
			}
		}
	}
	if conn.DotNet != nil {
		for _, lib := range conn.DotNet.ProviderPaths {
			if err := checkPath(lib, "dotnet provider_path"); err != nil {
				return err
			}
		}
	}
	if conn.NodeJS != nil && strings.TrimSpace(conn.NodeJS.CLIPath) != "" {
		if err := checkPath(conn.NodeJS.CLIPath, "nodejs cli_path"); err != nil {
			return err
		}
	}
	return nil
}

func isFilePathTLSProperty(key string) bool {
	switch strings.ToLower(strings.TrimSpace(key)) {
	case "sslrootcert", "sslcert", "sslkey", "sslca", "ssl_ca", "ssl_cert", "ssl_key",
		"ca_cert_path", "trustcertificatekeystoreurl", "clientcertificatekeystoreurl",
		"keystore", "truststore", "cli_path":
		return true
	default:
		return false
	}
}

func looksLikeLocalFilePath(val string) bool {
	v := strings.TrimSpace(val)
	if v == "" {
		return false
	}
	lower := strings.ToLower(v)
	if strings.HasPrefix(lower, "file:") || strings.HasPrefix(v, "/") || strings.HasPrefix(v, `\`) ||
		strings.HasPrefix(v, "./") || strings.HasPrefix(v, "../") || strings.HasPrefix(v, `.\`) ||
		strings.HasPrefix(v, `..\`) || strings.HasPrefix(v, "~") {
		return true
	}
	if len(v) >= 3 && ((v[0] >= 'A' && v[0] <= 'Z') || (v[0] >= 'a' && v[0] <= 'z')) && v[1] == ':' && (v[2] == '\\' || v[2] == '/') {
		return true
	}
	for _, ext := range []string{".sqlite", ".sqlite3", ".db", ".s3db", ".mdf", ".ldf", ".mdb", ".accdb", ".mv.db", ".h2.db", ".script", ".fdb", ".duckdb"} {
		if strings.HasSuffix(lower, ext) {
			return true
		}
	}
	return false
}

func extractEmbeddedOrFileURLPaths(raw string, isGeneric bool) (paths []string, handled, ok bool) {
	trimmed := strings.TrimSpace(raw)
	lower := strings.ToLower(trimmed)

	// Direct file: URI (e.g. file:/etc/secret.db or file:./dev.db)
	if strings.HasPrefix(lower, "file:") {
		p, valid := extractSQLiteTargetValue(trimmed)
		return p, true, valid
	}

	// H2: jdbc:h2:...
	if strings.HasPrefix(lower, "jdbc:h2:") {
		sub := strings.TrimSpace(trimmed[len("jdbc:h2:"):])
		mainPart, _, _ := strings.Cut(sub, ";")
		mainPart = strings.TrimSpace(mainPart)
		lowerMain := strings.ToLower(mainPart)
		switch {
		case strings.HasPrefix(lowerMain, "mem:"):
			return nil, true, true
		case strings.HasPrefix(lowerMain, "tcp://") || strings.HasPrefix(lowerMain, "ssl://"):
			return nil, true, true
		case strings.HasPrefix(lowerMain, "file:"):
			p := strings.TrimSpace(mainPart[len("file:"):])
			if p == "" || strings.HasPrefix(p, "~") {
				return nil, true, false
			}
			return []string{p}, true, true
		case strings.HasPrefix(lowerMain, "nio:") || strings.HasPrefix(lowerMain, "zip:") ||
			strings.HasPrefix(lowerMain, "split:") || strings.HasPrefix(lowerMain, "async:") ||
			strings.HasPrefix(lowerMain, "retry:"):
			_, rest, _ := strings.Cut(mainPart, ":")
			rest = strings.TrimSpace(rest)
			if rest == "" || strings.HasPrefix(rest, "~") {
				return nil, true, false
			}
			// Strip optional nested file: prefix (e.g. nio:file:/path)
			if strings.HasPrefix(strings.ToLower(rest), "file:") {
				rest = strings.TrimSpace(rest[len("file:"):])
			}
			if rest == "" || strings.HasPrefix(rest, "~") {
				return nil, true, false
			}
			return []string{rest}, true, true
		default:
			if mainPart == "" || strings.HasPrefix(mainPart, "~") {
				return nil, true, false
			}
			return []string{mainPart}, true, true
		}
	}

	// HSQLDB: jdbc:hsqldb:...
	if strings.HasPrefix(lower, "jdbc:hsqldb:") {
		sub := strings.TrimSpace(trimmed[len("jdbc:hsqldb:"):])
		mainPart, _, _ := strings.Cut(sub, ";")
		mainPart = strings.TrimSpace(mainPart)
		lowerMain := strings.ToLower(mainPart)
		switch {
		case strings.HasPrefix(lowerMain, "mem:"):
			return nil, true, true
		case strings.HasPrefix(lowerMain, "hsql://") || strings.HasPrefix(lowerMain, "hsqls://") ||
			strings.HasPrefix(lowerMain, "http://") || strings.HasPrefix(lowerMain, "https://"):
			return nil, true, true
		case strings.HasPrefix(lowerMain, "file:"):
			p := strings.TrimSpace(mainPart[len("file:"):])
			if p == "" || strings.HasPrefix(p, "~") {
				return nil, true, false
			}
			return []string{p}, true, true
		default:
			// Unparseable or resource-based HSQLDB target (e.g. res:) -> reject when allowed_roots active.
			return nil, true, false
		}
	}

	// Apache Derby: jdbc:derby:...
	if strings.HasPrefix(lower, "jdbc:derby:") {
		sub := strings.TrimSpace(trimmed[len("jdbc:derby:"):])
		mainPart, _, _ := strings.Cut(sub, ";")
		mainPart = strings.TrimSpace(mainPart)
		lowerMain := strings.ToLower(mainPart)
		switch {
		case strings.HasPrefix(lowerMain, "memory:") || strings.EqualFold(lowerMain, ":memory:"):
			return nil, true, true
		case strings.HasPrefix(lowerMain, "//"):
			return nil, true, true
		case strings.HasPrefix(lowerMain, "directory:"):
			p := strings.TrimSpace(mainPart[len("directory:"):])
			if p == "" || strings.HasPrefix(p, "~") {
				return nil, true, false
			}
			return []string{p}, true, true
		case strings.HasPrefix(lowerMain, "jar:") || strings.HasPrefix(lowerMain, "classpath:"):
			return nil, true, false
		default:
			if mainPart == "" || strings.HasPrefix(mainPart, "~") {
				return nil, true, false
			}
			return []string{mainPart}, true, true
		}
	}

	// Any other file-like generic JDBC URL (e.g. jdbc:duckdb:/path, jdbc:ucanaccess://..., jdbc:*:file:...)
	if isGeneric && strings.HasPrefix(lower, "jdbc:") {
		rest := trimmed[len("jdbc:"):]
		if subproto, afterSub, hasColon := strings.Cut(rest, ":"); hasColon {
			lowerSub := strings.ToLower(strings.TrimSpace(subproto))
			lowerAfter := strings.ToLower(strings.TrimSpace(afterSub))
			isSingleSlashPath := strings.HasPrefix(lowerAfter, "/") && !strings.HasPrefix(lowerAfter, "//")
			isTripleSlashPath := strings.HasPrefix(lowerAfter, "///")
			isFileSubproto := lowerSub == "ucanaccess" || lowerSub == "duckdb" || lowerSub == "csv" || lowerSub == "dbf" || lowerSub == "xls"
			if strings.HasPrefix(lowerAfter, "file:") || strings.HasPrefix(lowerAfter, "directory:") ||
				isSingleSlashPath || isTripleSlashPath ||
				strings.HasPrefix(lowerAfter, "./") || strings.HasPrefix(lowerAfter, "../") ||
				strings.Contains(lowerAfter, "file:") ||
				(isFileSubproto && !strings.HasPrefix(lowerAfter, "mem:") && !strings.HasPrefix(lowerAfter, ":memory:")) {
				return nil, true, false
			}
		}
	}
	return nil, false, true
}

var (
	jdbcRunscriptFromRe = regexp.MustCompile(`(?i)\bRUNSCRIPT\b[^;]*?\bFROM\s+(?:'([^']*)'|"([^"]*)"|([^\s;'"]+))`)
	jdbcScriptToRe      = regexp.MustCompile(`(?i)\bSCRIPT\b[^;]*?\bTO\s+(?:'([^']*)'|"([^"]*)"|([^\s;'"]+))`)
	jdbcBackupToRe      = regexp.MustCompile(`(?i)\bBACKUP\b[^;]*?\bTO\s+(?:'([^']*)'|"([^"]*)"|([^\s;'"]+))`)
	jdbcFileFuncRe      = regexp.MustCompile(`(?i)\b(?:CSVREAD|CSVWRITE|FILE_READ|FILE_WRITE)\s*\(\s*(?:'([^']*)'|"([^"]*)"|([^\s,)'"]+))`)
	jdbcRunscriptKwRe   = regexp.MustCompile(`(?i)\bRUNSCRIPT\b|\b(?:CSVREAD|CSVWRITE|FILE_READ|FILE_WRITE)\s*\(`)
)

func checkJDBCSemicolonScriptTargets(
	scan string,
	label string,
	checkPath func(string, string) error,
) error {
	if strings.TrimSpace(scan) == "" {
		return nil
	}
	checkTarget := func(target, attrLabel string) error {
		t := strings.TrimSpace(target)
		if t == "" {
			return dbmanager.NewError(dbmanager.CodePathOutsideAllowedRoots, fmt.Sprintf("%s.%s cannot be resolved inside allowed_roots", label, attrLabel))
		}
		if strings.HasPrefix(strings.ToLower(t), "file:") {
			extracted, ok := extractSQLiteTargetValue(t)
			if !ok {
				return dbmanager.NewError(dbmanager.CodePathOutsideAllowedRoots, fmt.Sprintf("%s.%s cannot be resolved inside allowed_roots", label, attrLabel))
			}
			for _, p := range extracted {
				if err := checkPath(p, label+"."+attrLabel); err != nil {
					return err
				}
			}
			return nil
		}
		return checkPath(t, label+"."+attrLabel)
	}
	firstGroup := func(m []string) string {
		for i := 1; i < len(m); i++ {
			if m[i] != "" {
				return m[i]
			}
		}
		return ""
	}
	matchedCount := 0
	for _, m := range jdbcRunscriptFromRe.FindAllStringSubmatch(scan, -1) {
		matchedCount++
		if err := checkTarget(firstGroup(m), "init.runscript"); err != nil {
			return err
		}
	}
	for _, m := range jdbcScriptToRe.FindAllStringSubmatch(scan, -1) {
		matchedCount++
		if err := checkTarget(firstGroup(m), "init.script"); err != nil {
			return err
		}
	}
	for _, m := range jdbcBackupToRe.FindAllStringSubmatch(scan, -1) {
		matchedCount++
		if err := checkTarget(firstGroup(m), "init.backup"); err != nil {
			return err
		}
	}
	for _, m := range jdbcFileFuncRe.FindAllStringSubmatch(scan, -1) {
		matchedCount++
		if err := checkTarget(firstGroup(m), "init.file_func"); err != nil {
			return err
		}
	}
	if matchedCount == 0 && jdbcRunscriptKwRe.MatchString(scan) {
		return dbmanager.NewError(dbmanager.CodePathOutsideAllowedRoots, fmt.Sprintf("%s.init contains unresolved file-access clause under allowed_roots", label))
	}
	return nil
}

func isASCIIDigitsOnly(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func checkConnStringFileAttributes(
	raw string,
	label string,
	checkPath func(string, string) error,
	checkTLSFileProp func(string, string) error,
) error {
	// Skip URL prefix before first ';' for JDBC URLs like jdbc:sqlserver://host;attachDbFilename=...
	scan := raw
	isJDBC := strings.HasPrefix(strings.ToLower(strings.TrimSpace(raw)), "jdbc:")
	if isJDBC {
		_, afterSemi, ok := strings.Cut(raw, ";")
		if !ok {
			return nil
		}
		scan = afterSemi
		if err := checkJDBCSemicolonScriptTargets(scan, label, checkPath); err != nil {
			return err
		}
	}
	pairs := parseConnStringPairs(scan)
	for _, kv := range pairs {
		key := strings.ToLower(strings.Join(strings.Fields(kv[0]), " "))
		val := strings.TrimSpace(kv[1])
		if val == "" {
			continue
		}
		if isFilePathTLSProperty(key) {
			if err := checkTLSFileProp(val, label+"."+key); err != nil {
				return err
			}
			continue
		}
		switch key {
		case "attachdbfilename", "initial file name", "dbq", "filename", "uri",
			"script", "createfrom", "restorefrom", "rollforwardrecoveryfrom", "backup", "trace_file", "log_file":
			if strings.HasPrefix(strings.ToLower(val), "file:") {
				extracted, ok := extractSQLiteTargetValue(val)
				if !ok {
					return dbmanager.NewError(dbmanager.CodePathOutsideAllowedRoots, fmt.Sprintf("%s.%s cannot be resolved inside allowed_roots", label, key))
				}
				for _, p := range extracted {
					if err := checkPath(p, label+"."+key); err != nil {
						return err
					}
				}
			} else if err := checkPath(val, label+"."+key); err != nil {
				return err
			}
		case "trace_level_file":
			if !isASCIIDigitsOnly(val) {
				if err := checkPath(val, label+"."+key); err != nil {
					return err
				}
			}
		case "data source", "datasource", "database", "dbname":
			if looksLikeLocalFilePath(val) {
				if strings.HasPrefix(strings.ToLower(val), "file:") {
					extracted, ok := extractSQLiteTargetValue(val)
					if !ok {
						return dbmanager.NewError(dbmanager.CodePathOutsideAllowedRoots, fmt.Sprintf("%s.%s cannot be resolved inside allowed_roots", label, key))
					}
					for _, p := range extracted {
						if err := checkPath(p, label+"."+key); err != nil {
							return err
						}
					}
				} else if err := checkPath(val, label+"."+key); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func looksLikeSQLiteOverride(raw string) bool {
	lower := strings.ToLower(strings.TrimSpace(raw))
	return strings.HasPrefix(lower, "jdbc:sqlite:") ||
		strings.HasPrefix(lower, "sqlite:") ||
		strings.HasPrefix(lower, "sqlite3:") ||
		strings.Contains(lower, "sqlite")
}

func extractSQLitePathsFromOverride(raw string) ([]string, bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil, true
	}
	lower := strings.ToLower(trimmed)

	// JDBC SQLite URL: jdbc:sqlite:...
	if strings.HasPrefix(lower, "jdbc:sqlite:") {
		rest := strings.TrimSpace(trimmed[len("jdbc:sqlite:"):])
		return extractSQLiteTargetValue(rest)
	}
	// PHP PDO / URI style: sqlite:... or sqlite3:...
	if strings.HasPrefix(lower, "sqlite:") {
		rest := strings.TrimSpace(trimmed[len("sqlite:"):])
		return extractSQLiteTargetValue(rest)
	}
	if strings.HasPrefix(lower, "sqlite3:") {
		rest := strings.TrimSpace(trimmed[len("sqlite3:"):])
		return extractSQLiteTargetValue(rest)
	}
	// ODBC prefix: odbc:Driver=...;Database=... (named DSNs like odbc:MyDSN cannot be resolved -> reject)
	if strings.HasPrefix(lower, "odbc:") {
		trimmed = strings.TrimSpace(trimmed[len("odbc:"):])
		if !strings.Contains(trimmed, "=") {
			return nil, false
		}
	}
	// File URI directly: file:/path/to.db?mode=ro
	if strings.HasPrefix(lower, "file:") {
		return extractSQLiteTargetValue(trimmed)
	}

	// Semicolon-delimited connection string (.NET / ASP / ODBC).
	if strings.Contains(trimmed, "=") {
		pairs := parseConnStringPairs(trimmed)
		var paths []string
		foundKey := false
		for _, kv := range pairs {
			key := strings.ToLower(strings.Join(strings.Fields(kv[0]), " "))
			switch key {
			case "data source", "datasource", "database", "dbq", "uri", "filename", "attachdbfilename":
				foundKey = true
				extracted, ok := extractSQLiteTargetValue(kv[1])
				if !ok {
					return nil, false
				}
				paths = append(paths, extracted...)
			}
		}
		if !foundKey {
			return nil, false
		}
		return paths, true
	}

	return nil, false
}

func extractSQLiteTargetValue(raw string) ([]string, bool) {
	val := strings.TrimSpace(raw)
	if len(val) >= 2 && ((val[0] == '"' && val[len(val)-1] == '"') || (val[0] == '\'' && val[len(val)-1] == '\'')) {
		val = strings.TrimSpace(val[1 : len(val)-1])
	}
	if val == "" {
		return nil, false
	}
	lower := strings.ToLower(val)
	if lower == ":memory:" {
		return nil, true
	}
	// jdbc:sqlite::resource:... cannot be safely mapped to an allowed_roots file path.
	if strings.HasPrefix(lower, ":resource:") {
		return nil, false
	}
	if strings.HasPrefix(lower, "file:") {
		u, err := url.Parse(val)
		if err != nil {
			return nil, false
		}
		if u.Host != "" && !strings.EqualFold(u.Host, "localhost") {
			return nil, false
		}
		// Reject query param mode=memory? No, mode=memory is in-memory only when path is empty/:memory:,
		// otherwise a file path may still be opened or shared. Always check the path if non-empty.
		target := u.Path
		if target == "" {
			target = u.Opaque
		}
		target = strings.TrimSpace(target)
		if strings.EqualFold(target, ":memory:") {
			return nil, true
		}
		if target == "" {
			if strings.EqualFold(u.Query().Get("mode"), "memory") {
				return nil, true
			}
			return nil, false
		}
		// Normalize file:///C:/foo.db -> C:/foo.db
		if len(target) >= 3 && target[0] == '/' && ((target[1] >= 'A' && target[1] <= 'Z') || (target[1] >= 'a' && target[1] <= 'z')) && target[2] == ':' {
			target = target[1:]
		}
		return []string{target}, true
	}
	if qIdx := strings.IndexByte(val, '?'); qIdx >= 0 {
		val = strings.TrimSpace(val[:qIdx])
	}
	if strings.EqualFold(val, ":memory:") {
		return nil, true
	}
	if val == "" {
		return nil, false
	}
	return []string{val}, true
}

func parseConnStringPairs(raw string) [][2]string {
	var out [][2]string
	n := len(raw)
	for i := 0; i < n; {
		for i < n && (raw[i] == ';' || raw[i] == ' ' || raw[i] == '\t') {
			i++
		}
		if i >= n {
			break
		}
		eqIdx := -1
		for j := i; j < n; j++ {
			if raw[j] == ';' {
				break
			}
			if raw[j] == '=' {
				eqIdx = j
				break
			}
		}
		if eqIdx < 0 {
			for i < n && raw[i] != ';' {
				i++
			}
			continue
		}
		key := strings.TrimSpace(raw[i:eqIdx])
		vStart := eqIdx + 1
		for vStart < n && (raw[vStart] == ' ' || raw[vStart] == '\t') {
			vStart++
		}
		var val string
		if vStart < n && (raw[vStart] == '"' || raw[vStart] == '\'' || raw[vStart] == '{') {
			openCh := raw[vStart]
			closeCh := openCh
			if openCh == '{' {
				closeCh = '}'
			}
			j := vStart + 1
			var b strings.Builder
			for j < n {
				if raw[j] == closeCh {
					if closeCh != '}' && j+1 < n && raw[j+1] == closeCh {
						b.WriteByte(closeCh)
						j += 2
						continue
					}
					j++
					break
				}
				b.WriteByte(raw[j])
				j++
			}
			val = b.String()
			for j < n && raw[j] != ';' {
				j++
			}
			i = j
		} else {
			j := vStart
			for j < n && raw[j] != ';' {
				j++
			}
			val = strings.TrimSpace(raw[vStart:j])
			i = j
		}
		if key != "" {
			out = append(out, [2]string{key, val})
		}
	}
	return out
}

// ==================== Connection CRUD ====================

func (s *Service) ListDatabaseConnections(ctx context.Context, siteID string) ([]dbmanager.Connection, error) {
	if _, err := s.store.GetSite(ctx, siteID); err != nil {
		return nil, err
	}
	return s.dbMgr.ListConnections(ctx, siteID)
}

func (s *Service) MCPListDatabaseConnections(ctx context.Context, actor Actor, siteID string) ([]dbmanager.Connection, error) {
	conns, err := s.ListDatabaseConnections(ctx, siteID)
	if err != nil {
		s.logActivityWithDetails(ctx, actor, "database.connections.list", siteID, "", "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary: "Failed to list database connections",
			Result:  dbErrorResultDetails(err),
		})
		return nil, err
	}
	s.logActivityWithDetails(ctx, actor, "database.connections.list", siteID, "", "allow", "ok", &store.ActivityDetails{
		Summary: "Listed database connections",
		Result:  map[string]any{"count": len(conns)},
	})
	return conns, nil
}

func (s *Service) GetDatabaseConnection(ctx context.Context, siteID, connID string) (*dbmanager.Connection, error) {
	if _, err := s.store.GetSite(ctx, siteID); err != nil {
		return nil, err
	}
	return s.dbMgr.GetConnection(ctx, siteID, connID)
}

func (s *Service) CreateDatabaseConnection(ctx context.Context, actor Actor, siteID string, cfg dbmanager.ConnectionConfig) (*dbmanager.Connection, error) {
	if _, err := s.store.GetSite(ctx, siteID); err != nil {
		s.logActivity(ctx, actor, "database.connection.create", siteID, cfg.Name, "deny", errorCodeOf(err))
		return nil, err
	}
	conn, err := s.dbMgr.CreateConnection(ctx, siteID, cfg)
	if err != nil {
		s.logActivityWithDetails(ctx, actor, "database.connection.create", siteID, cfg.Name, "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary: "Failed to create database connection",
			Params:  map[string]any{"name": cfg.Name, "engine": cfg.Engine},
			Result:  dbErrorResultDetails(err),
		})
		return nil, err
	}
	s.logActivityWithDetails(ctx, actor, "database.connection.create", siteID, conn.ID, "allow", "ok", &store.ActivityDetails{
		Summary: "Created database connection",
		Params:  map[string]any{"connection_id": conn.ID, "name": conn.Name, "engine": conn.Engine},
	})
	return conn, nil
}

func (s *Service) UpdateDatabaseConnection(ctx context.Context, actor Actor, siteID, connID string, cfg dbmanager.ConnectionConfig) (*dbmanager.Connection, error) {
	if _, err := s.store.GetSite(ctx, siteID); err != nil {
		s.logActivity(ctx, actor, "database.connection.update", siteID, connID, "deny", errorCodeOf(err))
		return nil, err
	}
	conn, dropped, err := s.dbMgr.UpdateConnectionWithDropped(ctx, siteID, connID, cfg)
	if err != nil {
		s.logActivityWithDetails(ctx, actor, "database.connection.update", siteID, connID, "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary: "Failed to update database connection",
			Params:  map[string]any{"connection_id": connID, "name": cfg.Name, "engine": cfg.Engine},
			Result:  dbErrorResultDetails(err),
		})
		return nil, err
	}
	s.bestEffortCloseRemoteDBSessions(ctx, siteID, dropped)
	s.logActivityWithDetails(ctx, actor, "database.connection.update", siteID, conn.ID, "allow", "ok", &store.ActivityDetails{
		Summary: "Updated database connection",
		Params:  map[string]any{"connection_id": conn.ID, "name": conn.Name, "engine": conn.Engine},
	})
	return conn, nil
}

func (s *Service) DeleteDatabaseConnection(ctx context.Context, actor Actor, siteID, connID string) error {
	if _, err := s.store.GetSite(ctx, siteID); err != nil {
		s.logActivity(ctx, actor, "database.connection.delete", siteID, connID, "deny", errorCodeOf(err))
		return err
	}
	dropped := s.dbMgr.CloseConnectionSessions(siteID, connID)
	s.bestEffortCloseRemoteDBSessions(ctx, siteID, dropped)
	if err := s.dbMgr.DeleteConnection(ctx, siteID, connID); err != nil {
		s.logActivityWithDetails(ctx, actor, "database.connection.delete", siteID, connID, "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary: "Failed to delete database connection",
			Result:  dbErrorResultDetails(err),
		})
		return err
	}
	s.logActivityWithDetails(ctx, actor, "database.connection.delete", siteID, connID, "allow", "ok", &store.ActivityDetails{
		Summary: "Deleted database connection",
		Params:  map[string]any{"connection_id": connID},
	})
	return nil
}

// ==================== Remote Database Operations ====================

func (s *Service) TestDatabaseConnection(ctx context.Context, actor Actor, siteID, connID string) (*dbmanager.SessionResult, error) {
	conn, err := s.GetDatabaseConnection(ctx, siteID, connID)
	if err != nil {
		s.logActivityWithDetails(ctx, actor, "database.test", siteID, connID, "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary: "Database connection test failed",
			Result:  dbErrorResultDetails(err),
		})
		return nil, err
	}
	siteCtx, cleanup, err := s.buildDBSiteContext(ctx, siteID, max(s.fileTimeout, time.Duration(conn.ConnectTimeoutMS)*time.Millisecond+5*time.Second))
	if err != nil {
		s.logActivityWithDetails(ctx, actor, "database.test", siteID, connID, "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary: "Database connection test failed",
			Result:  dbErrorResultDetails(err),
		})
		return nil, err
	}
	defer cleanup()

	res, err := s.dbMgr.TestConnection(ctx, siteCtx, conn)
	if err != nil {
		s.logActivityWithDetails(ctx, actor, "database.test", siteID, connID, "allow", errorCodeOf(err), &store.ActivityDetails{
			Summary: "Database connection test returned error",
			Params:  map[string]any{"connection_id": connID, "engine": conn.Engine},
			Result:  dbErrorResultDetails(err),
		})
		return nil, err
	}
	s.logActivityWithDetails(ctx, actor, "database.test", siteID, connID, "allow", "ok", &store.ActivityDetails{
		Summary: "Database connection test succeeded",
		Params:  map[string]any{"connection_id": connID, "engine": conn.Engine},
		Result:  map[string]any{"mode": res.Mode, "latency_ms": res.LatencyMS, "flavor": res.Flavor},
	})
	return res, nil
}

func (s *Service) OpenDatabaseSession(ctx context.Context, actor Actor, siteID, connID string, readOnly bool, opts ...dbmanager.OpenSessionOptions) (*dbmanager.SessionResult, error) {
	conn, err := s.GetDatabaseConnection(ctx, siteID, connID)
	if err != nil {
		s.logActivityWithDetails(ctx, actor, "database.open", siteID, connID, "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary: "Database open failed",
			Result:  dbErrorResultDetails(err),
		})
		return nil, err
	}
	siteCtx, cleanup, err := s.buildDBSiteContext(ctx, siteID, max(s.fileTimeout, time.Duration(conn.ConnectTimeoutMS)*time.Millisecond+5*time.Second))
	if err != nil {
		s.logActivityWithDetails(ctx, actor, "database.open", siteID, connID, "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary: "Database open failed",
			Result:  dbErrorResultDetails(err),
		})
		return nil, err
	}
	defer cleanup()

	res, err := s.dbMgr.OpenSession(ctx, siteCtx, conn, readOnly, opts...)
	if err != nil {
		s.logActivityWithDetails(ctx, actor, "database.open", siteID, connID, "allow", errorCodeOf(err), &store.ActivityDetails{
			Summary: "Database session open returned error",
			Params:  map[string]any{"connection_id": connID, "engine": conn.Engine, "read_only": readOnly},
			Result:  dbErrorResultDetails(err),
		})
		return nil, err
	}
	s.logActivityWithDetails(ctx, actor, "database.open", siteID, connID, "allow", "ok", &store.ActivityDetails{
		Summary: "Opened database session",
		Params:  map[string]any{"connection_id": connID, "engine": conn.Engine, "read_only": readOnly},
		Result:  map[string]any{"mode": res.Mode, "session_id": res.SessionID, "flavor": res.Flavor},
	})
	return res, nil
}

func (s *Service) CloseDatabaseSession(ctx context.Context, actor Actor, siteID, connID, sessionID string) error {
	if _, err := s.store.GetSite(ctx, siteID); err != nil {
		s.logActivity(ctx, actor, "database.close", siteID, connID, "deny", errorCodeOf(err))
		return err
	}
	if strings.TrimSpace(sessionID) != "" {
		siteCtx, cleanup, err := s.buildDBSiteContext(ctx, siteID, 5*time.Second)
		if err != nil {
			s.dbMgr.DropLocalSession(siteID, connID, sessionID)
			s.logActivityWithDetails(ctx, actor, "database.close", siteID, connID, "allow", errorCodeOf(err), &store.ActivityDetails{
				Summary: "Failed to close remote database session; dropped local state",
				Params:  map[string]any{"connection_id": connID, "session_id": sessionID},
				Result:  dbErrorResultDetails(err),
			})
			return err
		}
		defer cleanup()
		if closeErr := s.dbMgr.CloseSessionForConnection(ctx, siteCtx, siteID, connID, sessionID); closeErr != nil {
			s.logActivityWithDetails(ctx, actor, "database.close", siteID, connID, "allow", errorCodeOf(closeErr), &store.ActivityDetails{
				Summary: "Close remote database session returned error",
				Params:  map[string]any{"connection_id": connID, "session_id": sessionID},
				Result:  dbErrorResultDetails(closeErr),
			})
			return closeErr
		}
	}
	s.logActivityWithDetails(ctx, actor, "database.close", siteID, connID, "allow", "ok", &store.ActivityDetails{
		Summary: "Closed database session",
		Params:  map[string]any{"connection_id": connID, "session_id": sessionID},
	})
	return nil
}

func (s *Service) LoadDatabaseCatalog(ctx context.Context, actor Actor, siteID, connID string, req dbmanager.CatalogRequest) (*dbmanager.CatalogResult, error) {
	return s.loadDatabaseCatalogInternal(ctx, actor, siteID, connID, req, nil, "database.catalog")
}

func (s *Service) MCPInspectDatabase(ctx context.Context, actor Actor, siteID, connID string, req dbmanager.CatalogRequest, allowedRoots []string) (*dbmanager.CatalogResult, error) {
	return s.loadDatabaseCatalogInternal(ctx, actor, siteID, connID, req, allowedRoots, "database.inspect")
}

func (s *Service) loadDatabaseCatalogInternal(ctx context.Context, actor Actor, siteID, connID string, req dbmanager.CatalogRequest, allowedRoots []string, auditAction string) (*dbmanager.CatalogResult, error) {
	site, err := s.store.GetSite(ctx, siteID)
	if err != nil {
		s.logActivityWithDetails(ctx, actor, auditAction, siteID, connID, "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary: "Database catalog load failed",
			Result:  dbErrorResultDetails(err),
		})
		return nil, err
	}
	conn, err := s.dbMgr.GetConnection(ctx, siteID, connID)
	if err != nil {
		s.logActivityWithDetails(ctx, actor, auditAction, siteID, connID, "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary: "Database catalog load failed",
			Result:  dbErrorResultDetails(err),
		})
		return nil, err
	}
	if err := s.checkSiteDBConnectionAllowedRoots(siteID, site.Runtime, conn, allowedRoots); err != nil {
		s.logActivityWithDetails(ctx, actor, auditAction, siteID, connID, "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary: "Database connection path outside allowed_roots",
			Result:  dbErrorResultDetails(err),
		})
		return nil, err
	}
	siteCtx, cleanup, err := s.buildDBSiteContext(ctx, siteID, s.fileTimeout)
	if err != nil {
		s.logActivityWithDetails(ctx, actor, auditAction, siteID, connID, "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary: "Database catalog load failed",
			Result:  dbErrorResultDetails(err),
		})
		return nil, err
	}
	defer cleanup()
	if len(allowedRoots) > 0 {
		siteCtx.AllowedRoots = append([]string(nil), allowedRoots...)
	}

	res, err := s.dbMgr.LoadCatalog(ctx, siteCtx, conn, req)
	if err != nil {
		s.logActivityWithDetails(ctx, actor, auditAction, siteID, connID, "allow", errorCodeOf(err), &store.ActivityDetails{
			Summary: "Database catalog load returned error",
			Params:  map[string]any{"connection_id": connID, "action": req.Action, "schema": req.Schema, "table": req.Table},
			Result:  dbErrorResultDetails(err),
		})
		return nil, err
	}
	s.logActivityWithDetails(ctx, actor, auditAction, siteID, connID, "allow", "ok", &store.ActivityDetails{
		Summary: "Loaded database catalog",
		Params:  map[string]any{"connection_id": connID, "action": req.Action, "schema": req.Schema, "table": req.Table},
		Result:  map[string]any{"source": res.Source, "cached": res.Cached},
	})
	return res, nil
}

func (s *Service) ListDatabaseEngines(runtime string) []dbmanager.EngineSpec {
	return dbmanager.AllEnginesForRuntime(runtime)
}

func (s *Service) ListSiteDatabaseEngines(ctx context.Context, siteID string) ([]dbmanager.EngineSpec, error) {
	site, err := s.store.GetSite(ctx, siteID)
	if err != nil {
		return nil, err
	}
	return dbmanager.AllEnginesForRuntime(site.Runtime), nil
}

func (s *Service) QueryDatabase(ctx context.Context, actor Actor, siteID, connID string, req dbmanager.QueryRequest) (*dbmanager.QueryResult, error) {
	return s.queryDatabaseInternal(ctx, actor, siteID, connID, req, nil, false)
}

func (s *Service) MCPQueryDatabase(ctx context.Context, actor Actor, siteID, connID string, req dbmanager.QueryRequest, allowedRoots []string) (*dbmanager.QueryResult, error) {
	req.ReadOnly = true
	return s.queryDatabaseInternal(ctx, actor, siteID, connID, req, allowedRoots, true)
}

func (s *Service) queryDatabaseInternal(ctx context.Context, actor Actor, siteID, connID string, req dbmanager.QueryRequest, allowedRoots []string, enforceReadOnly bool) (*dbmanager.QueryResult, error) {
	site, err := s.store.GetSite(ctx, siteID)
	if err != nil {
		s.logActivityWithDetails(ctx, actor, "database.query", siteID, connID, "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary: "Database query failed",
			Params:  map[string]any{"connection_id": connID, "sql": req.SQL},
			Result:  dbErrorResultDetails(err),
		})
		return nil, err
	}
	conn, err := s.dbMgr.GetConnection(ctx, siteID, connID)
	if err != nil {
		s.logActivityWithDetails(ctx, actor, "database.query", siteID, connID, "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary: "Database query failed",
			Params:  map[string]any{"connection_id": connID, "sql": req.SQL},
			Result:  dbErrorResultDetails(err),
		})
		return nil, err
	}
	if err := s.checkSiteDBConnectionAllowedRoots(siteID, site.Runtime, conn, allowedRoots); err != nil {
		s.logActivityWithDetails(ctx, actor, "database.query", siteID, connID, "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary: "Database connection path outside allowed_roots",
			Result:  dbErrorResultDetails(err),
		})
		return nil, err
	}
	family := s.dbMgr.ResolveConnectionFamily(conn, req.SessionID)
	if len(allowedRoots) > 0 && strings.TrimSpace(req.SQL) != "" {
		if err := dbmanager.CheckSQLFileAccessAllowedRoots(family, req.SQL, nil, allowedRoots); err != nil {
			s.logActivityWithDetails(ctx, actor, "database.query", siteID, connID, "deny", errorCodeOf(err), &store.ActivityDetails{
				Summary: "Database query file target outside allowed_roots",
				Params:  map[string]any{"connection_id": connID, "sql": req.SQL},
				Result:  dbErrorResultDetails(err),
			})
			return nil, err
		}
	}

	var roClass dbmanager.ReadOnlyClassification
	auditAction := "database.query"
	auditHighRisk := false
	if strings.TrimSpace(req.SQL) != "" {
		roClass = dbmanager.ClassifyReadOnly(family, req.SQL)
		if !roClass.Allowed {
			auditAction = "database.exec"
			auditHighRisk = true
		}
	}
	if (enforceReadOnly || req.ReadOnly || conn.ReadOnly) && strings.TrimSpace(req.SQL) != "" {
		if !roClass.Allowed {
			roErr := dbmanager.NewError(dbmanager.CodeReadOnlyViolation, "read-only query rejected: "+roClass.Reason)
			s.logActivityWithDetails(ctx, actor, auditAction, siteID, connID, "deny", roErr.Code, &store.ActivityDetails{
				Summary:  "Read-only SQL classifier rejected statement",
				Params:   map[string]any{"connection_id": connID, "sql": req.SQL},
				Result:   dbErrorResultDetails(roErr),
				HighRisk: auditHighRisk,
			})
			return nil, roErr
		}
	}

	timeout := max(s.fileTimeout, time.Duration(req.TimeoutMS)*time.Millisecond+5*time.Second)
	siteCtx, cleanup, err := s.buildDBSiteContext(ctx, siteID, timeout)
	if err != nil {
		s.logActivityWithDetails(ctx, actor, "database.query", siteID, connID, "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary: "Database query failed",
			Params:  map[string]any{"connection_id": connID, "sql": req.SQL},
			Result:  dbErrorResultDetails(err),
		})
		return nil, err
	}
	defer cleanup()
	if len(allowedRoots) > 0 {
		siteCtx.AllowedRoots = append([]string(nil), allowedRoots...)
	}

	var autoOpenedSessionID string
	defer func() {
		if autoOpenedSessionID != "" {
			closeCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			_ = s.dbMgr.CloseSession(closeCtx, siteCtx, autoOpenedSessionID)
			cancel()
		}
	}()

	// MCP db_query enforces a real read-only session (or rejects function calls when unsupported)
	// and never falls through if opening or validating that session fails.
	if enforceReadOnly {
		if strings.TrimSpace(req.SessionID) == "" && strings.TrimSpace(req.CursorID) == "" {
			opened, openErr := s.dbMgr.OpenSession(ctx, siteCtx, conn, true, dbmanager.OpenSessionOptions{
				Database: req.Database,
				Schema:   req.Schema,
			})
			if openErr != nil {
				s.logActivityWithDetails(ctx, actor, "database.query", siteID, connID, "allow", errorCodeOf(openErr), &store.ActivityDetails{
					Summary: "MCP read-only session open failed",
					Params:  map[string]any{"connection_id": connID, "sql": req.SQL},
					Result:  dbErrorResultDetails(openErr),
				})
				return nil, openErr
			}
			if opened.SessionID != "" {
				autoOpenedSessionID = opened.SessionID
				req.SessionID = opened.SessionID
			}
			if !opened.Capabilities.ReadOnlySession && roClass.HasFunctionCalls {
				roErr := dbmanager.NewError(dbmanager.CodeReadOnlyViolation, "target backend lacks read_only_session enforcement; queries with function calls require db_execute")
				s.logActivityWithDetails(ctx, actor, "database.query", siteID, connID, "deny", roErr.Code, &store.ActivityDetails{
					Summary: "MCP read-only fallback rejected function call",
					Params:  map[string]any{"connection_id": connID, "sql": req.SQL},
					Result:  dbErrorResultDetails(roErr),
				})
				return nil, roErr
			}
		} else if strings.TrimSpace(req.SessionID) != "" {
			sess, inspectErr := s.dbMgr.InspectSessionForReadOnly(siteID, conn.ID, conn.ConfigHash(), req.SessionID)
			if inspectErr != nil {
				s.logActivityWithDetails(ctx, actor, "database.query", siteID, connID, "deny", errorCodeOf(inspectErr), &store.ActivityDetails{
					Summary: "MCP read-only session validation failed",
					Params:  map[string]any{"connection_id": connID, "session_id": req.SessionID},
					Result:  dbErrorResultDetails(inspectErr),
				})
				return nil, inspectErr
			}
			if sess.Mode == "stateful" {
				if !sess.ReadOnly && !sess.TxReadOnly {
					roErr := dbmanager.NewError(dbmanager.CodeReadOnlyViolation, "MCP db_query requires a read-only session; omit session_id or open a read-only session")
					s.logActivityWithDetails(ctx, actor, "database.query", siteID, connID, "deny", roErr.Code, &store.ActivityDetails{
						Summary: "MCP db_query rejected non-read-only session",
						Params:  map[string]any{"connection_id": connID, "session_id": req.SessionID},
						Result:  dbErrorResultDetails(roErr),
					})
					return nil, roErr
				}
				if !sess.Capabilities.ReadOnlySession && roClass.HasFunctionCalls {
					roErr := dbmanager.NewError(dbmanager.CodeReadOnlyViolation, "target backend lacks read_only_session enforcement; queries with function calls require db_execute")
					s.logActivityWithDetails(ctx, actor, "database.query", siteID, connID, "deny", roErr.Code, &store.ActivityDetails{
						Summary: "MCP read-only fallback rejected function call on reused session",
						Params:  map[string]any{"connection_id": connID, "session_id": req.SessionID, "sql": req.SQL},
						Result:  dbErrorResultDetails(roErr),
					})
					return nil, roErr
				}
			}
		}
	}

	res, err := s.dbMgr.Query(ctx, siteCtx, conn, req)
	if err != nil {
		s.logActivityWithDetails(ctx, actor, auditAction, siteID, connID, "allow", errorCodeOf(err), &store.ActivityDetails{
			Summary:  "Database query returned error",
			Params:   map[string]any{"connection_id": connID, "sql": req.SQL},
			Result:   dbErrorResultDetails(err),
			HighRisk: auditHighRisk,
		})
		return nil, err
	}
	if autoOpenedSessionID != "" {
		if res.CursorID != "" && res.HasMore {
			// Keep ephemeral session alive until cursor drains or closes.
			s.dbMgr.MarkSessionEphemeral(autoOpenedSessionID)
			autoOpenedSessionID = ""
		} else {
			res.SessionID = ""
		}
	}
	auditSummary := "Executed database query"
	if auditHighRisk {
		auditSummary = "Executed database write statement via query endpoint"
	}
	s.logActivityWithDetails(ctx, actor, auditAction, siteID, connID, "allow", "ok", &store.ActivityDetails{
		Summary:  auditSummary,
		Params:   map[string]any{"connection_id": connID, "sql": req.SQL},
		Result:   map[string]any{"row_count": res.RowCount, "affected_rows": res.AffectedRows, "elapsed_ms": res.ElapsedMS, "has_more": res.HasMore},
		HighRisk: auditHighRisk,
	})
	return res, nil
}

func (s *Service) ExecuteDatabase(ctx context.Context, actor Actor, siteID, connID string, req dbmanager.ExecuteRequest) (*dbmanager.QueryResult, error) {
	return s.executeDatabaseInternal(ctx, actor, siteID, connID, req, nil)
}

func (s *Service) MCPExecuteDatabase(ctx context.Context, actor Actor, siteID, connID string, req dbmanager.ExecuteRequest, allowedRoots []string) (*dbmanager.QueryResult, error) {
	return s.executeDatabaseInternal(ctx, actor, siteID, connID, req, allowedRoots)
}

func (s *Service) executeDatabaseInternal(ctx context.Context, actor Actor, siteID, connID string, req dbmanager.ExecuteRequest, allowedRoots []string) (*dbmanager.QueryResult, error) {
	site, err := s.store.GetSite(ctx, siteID)
	if err != nil {
		s.logActivityWithDetails(ctx, actor, "database.exec", siteID, connID, "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary:  "Database execute failed",
			Params:   map[string]any{"connection_id": connID, "sql": req.SQL, "atomic": req.Atomic},
			Result:   dbErrorResultDetails(err),
			HighRisk: true,
		})
		return nil, err
	}
	conn, err := s.dbMgr.GetConnection(ctx, siteID, connID)
	if err != nil {
		s.logActivityWithDetails(ctx, actor, "database.exec", siteID, connID, "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary:  "Database execute failed",
			Params:   map[string]any{"connection_id": connID, "sql": req.SQL, "atomic": req.Atomic},
			Result:   dbErrorResultDetails(err),
			HighRisk: true,
		})
		return nil, err
	}
	if err := s.checkSiteDBConnectionAllowedRoots(siteID, site.Runtime, conn, allowedRoots); err != nil {
		s.logActivityWithDetails(ctx, actor, "database.exec", siteID, connID, "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary:  "Database connection path outside allowed_roots",
			Result:   dbErrorResultDetails(err),
			HighRisk: true,
		})
		return nil, err
	}
	family := s.dbMgr.ResolveConnectionFamily(conn, req.SessionID)
	if len(allowedRoots) > 0 && (strings.TrimSpace(req.SQL) != "" || len(req.Statements) > 0) {
		if err := dbmanager.CheckSQLFileAccessAllowedRoots(family, req.SQL, req.Statements, allowedRoots); err != nil {
			s.logActivityWithDetails(ctx, actor, "database.exec", siteID, connID, "deny", errorCodeOf(err), &store.ActivityDetails{
				Summary:  "Database execute file target outside allowed_roots",
				Params:   map[string]any{"connection_id": connID, "sql": req.SQL, "atomic": req.Atomic},
				Result:   dbErrorResultDetails(err),
				HighRisk: true,
			})
			return nil, err
		}
	}
	if conn.ReadOnly {
		stmts := req.Statements
		if len(stmts) == 0 && strings.TrimSpace(req.SQL) != "" {
			parsed, splitErr := dbmanager.SplitStatements(family, req.SQL)
			if splitErr != nil {
				s.logActivityWithDetails(ctx, actor, "database.exec", siteID, connID, "deny", errorCodeOf(splitErr), &store.ActivityDetails{
					Summary:  "Read-only database execute statement split failed",
					Params:   map[string]any{"connection_id": connID, "sql": req.SQL, "atomic": req.Atomic},
					Result:   dbErrorResultDetails(splitErr),
					HighRisk: true,
				})
				return nil, splitErr
			}
			for _, p := range parsed {
				stmts = append(stmts, p.Text)
			}
		}
		for idx, st := range stmts {
			roClass := dbmanager.ClassifyReadOnly(family, st)
			if !roClass.Allowed {
				roErr := dbmanager.NewError(dbmanager.CodeReadOnlyViolation, fmt.Sprintf("read-only connection rejected statement %d: %s", idx+1, roClass.Reason))
				s.logActivityWithDetails(ctx, actor, "database.exec", siteID, connID, "deny", roErr.Code, &store.ActivityDetails{
					Summary:  "Read-only SQL classifier rejected execute statement",
					Params:   map[string]any{"connection_id": connID, "sql": req.SQL, "atomic": req.Atomic},
					Result:   dbErrorResultDetails(roErr),
					HighRisk: true,
				})
				return nil, roErr
			}
		}
	}
	timeout := max(s.fileTimeout, time.Duration(req.TimeoutMS)*time.Millisecond+5*time.Second)
	siteCtx, cleanup, err := s.buildDBSiteContext(ctx, siteID, timeout)
	if err != nil {
		s.logActivityWithDetails(ctx, actor, "database.exec", siteID, connID, "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary:  "Database execute failed",
			Params:   map[string]any{"connection_id": connID, "sql": req.SQL, "atomic": req.Atomic},
			Result:   dbErrorResultDetails(err),
			HighRisk: true,
		})
		return nil, err
	}
	defer cleanup()
	if len(allowedRoots) > 0 {
		siteCtx.AllowedRoots = append([]string(nil), allowedRoots...)
	}

	res, err := s.dbMgr.Execute(ctx, siteCtx, conn, req)
	if err != nil {
		s.logActivityWithDetails(ctx, actor, "database.exec", siteID, connID, "allow", errorCodeOf(err), &store.ActivityDetails{
			Summary:  "Database execute returned error",
			Params:   map[string]any{"connection_id": connID, "sql": req.SQL, "atomic": req.Atomic},
			Result:   dbErrorResultDetails(err),
			HighRisk: true,
		})
		return nil, err
	}
	s.logActivityWithDetails(ctx, actor, "database.exec", siteID, connID, "allow", "ok", &store.ActivityDetails{
		Summary:  "Executed database statements",
		Params:   map[string]any{"connection_id": connID, "sql": req.SQL, "atomic": req.Atomic},
		Result:   map[string]any{"affected_rows": res.AffectedRows, "row_count": res.RowCount, "elapsed_ms": res.ElapsedMS},
		HighRisk: true,
	})
	return res, nil
}

func (s *Service) FetchDatabaseCursor(ctx context.Context, actor Actor, siteID, connID string, req dbmanager.FetchRequest) (*dbmanager.QueryResult, error) {
	conn, err := s.GetDatabaseConnection(ctx, siteID, connID)
	if err != nil {
		s.logActivityWithDetails(ctx, actor, "database.fetch", siteID, connID, "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary: "Database cursor fetch failed",
			Result:  dbErrorResultDetails(err),
		})
		return nil, err
	}
	siteCtx, cleanup, err := s.buildDBSiteContext(ctx, siteID, s.fileTimeout)
	if err != nil {
		s.logActivityWithDetails(ctx, actor, "database.fetch", siteID, connID, "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary: "Database cursor fetch failed",
			Result:  dbErrorResultDetails(err),
		})
		return nil, err
	}
	defer cleanup()

	res, err := s.dbMgr.FetchCursor(ctx, siteCtx, conn, req)
	if err != nil {
		s.logActivityWithDetails(ctx, actor, "database.fetch", siteID, connID, "allow", errorCodeOf(err), &store.ActivityDetails{
			Summary: "Database cursor fetch returned error",
			Params:  map[string]any{"connection_id": connID, "cursor_id": req.CursorID},
			Result:  dbErrorResultDetails(err),
		})
		return nil, err
	}
	s.logActivityWithDetails(ctx, actor, "database.fetch", siteID, connID, "allow", "ok", &store.ActivityDetails{
		Summary: "Fetched database cursor page",
		Params:  map[string]any{"connection_id": connID, "cursor_id": req.CursorID},
		Result:  map[string]any{"row_count": res.RowCount, "has_more": res.HasMore},
	})
	return res, nil
}

func (s *Service) CloseDatabaseCursor(ctx context.Context, siteID, connID, sessionID, cursorID string) error {
	conn, err := s.GetDatabaseConnection(ctx, siteID, connID)
	if err != nil {
		return err
	}
	if siteCtx, cleanup, err := s.buildDBSiteContext(ctx, siteID, 5*time.Second); err == nil {
		defer cleanup()
		return s.dbMgr.CloseCursor(ctx, siteCtx, conn, sessionID, cursorID)
	}
	return nil
}

func (s *Service) CancelDatabaseQuery(ctx context.Context, actor Actor, siteID, connID, sessionID string) (bool, error) {
	conn, err := s.GetDatabaseConnection(ctx, siteID, connID)
	if err != nil {
		s.logActivityWithDetails(ctx, actor, "database.cancel", siteID, connID, "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary: "Database cancel failed",
			Result:  dbErrorResultDetails(err),
		})
		return false, err
	}
	siteCtx, cleanup, err := s.buildDBSiteContext(ctx, siteID, 10*time.Second)
	if err != nil {
		s.logActivityWithDetails(ctx, actor, "database.cancel", siteID, connID, "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary: "Database cancel failed",
			Result:  dbErrorResultDetails(err),
		})
		return false, err
	}
	defer cleanup()

	ok, err := s.dbMgr.CancelQuery(ctx, siteCtx, conn, sessionID)
	if err != nil {
		s.logActivityWithDetails(ctx, actor, "database.cancel", siteID, connID, "allow", errorCodeOf(err), &store.ActivityDetails{
			Summary: "Database cancel returned error",
			Params:  map[string]any{"connection_id": connID, "session_id": sessionID},
			Result:  dbErrorResultDetails(err),
		})
		return false, err
	}
	s.logActivityWithDetails(ctx, actor, "database.cancel", siteID, connID, "allow", "ok", &store.ActivityDetails{
		Summary: "Cancelled database query",
		Params:  map[string]any{"connection_id": connID, "session_id": sessionID},
	})
	return ok, nil
}

func (s *Service) MutateDatabaseRows(ctx context.Context, actor Actor, siteID, connID string, req dbmanager.MutateRequest) (*dbmanager.MutateResult, error) {
	conn, err := s.GetDatabaseConnection(ctx, siteID, connID)
	if err != nil {
		s.logActivityWithDetails(ctx, actor, "database.mutate", siteID, connID, "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary:  "Database row mutation failed",
			Result:   dbErrorResultDetails(err),
			HighRisk: true,
		})
		return nil, err
	}
	if req.PreviewSQL {
		site, sErr := s.store.GetSite(ctx, siteID)
		if sErr != nil {
			return nil, sErr
		}
		res, mErr := s.dbMgr.MutateRows(ctx, &dbmanager.SiteContext{SiteID: site.ID, Runtime: site.Runtime}, conn, req)
		s.logActivityWithDetails(ctx, actor, "database.mutate", siteID, connID, "allow", errorCodeOf(mErr), &store.ActivityDetails{
			Summary: "Previewed structured row mutation SQL",
			Params:  map[string]any{"connection_id": connID, "table": req.Table, "op_count": len(req.Operations), "preview_sql": true},
		})
		return res, mErr
	}
	if conn.ReadOnly {
		roErr := dbmanager.NewError(dbmanager.CodeReadOnlyViolation, "read-only connection does not permit row mutations")
		s.logActivityWithDetails(ctx, actor, "database.mutate", siteID, connID, "deny", roErr.Code, &store.ActivityDetails{
			Summary:  "Read-only connection rejected structured row mutation",
			Params:   map[string]any{"connection_id": connID, "table": req.Table, "op_count": len(req.Operations)},
			Result:   dbErrorResultDetails(roErr),
			HighRisk: true,
		})
		return nil, roErr
	}
	siteCtx, cleanup, err := s.buildDBSiteContext(ctx, siteID, s.fileTimeout)
	if err != nil {
		s.logActivityWithDetails(ctx, actor, "database.mutate", siteID, connID, "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary:  "Database row mutation failed",
			Result:   dbErrorResultDetails(err),
			HighRisk: true,
		})
		return nil, err
	}
	defer cleanup()

	res, err := s.dbMgr.MutateRows(ctx, siteCtx, conn, req)
	if err != nil {
		s.logActivityWithDetails(ctx, actor, "database.mutate", siteID, connID, "allow", errorCodeOf(err), &store.ActivityDetails{
			Summary:  "Database row mutation returned error",
			Params:   map[string]any{"connection_id": connID, "table": req.Table, "op_count": len(req.Operations)},
			Result:   dbErrorResultDetails(err),
			HighRisk: true,
		})
		return res, err
	}
	s.logActivityWithDetails(ctx, actor, "database.mutate", siteID, connID, "allow", "ok", &store.ActivityDetails{
		Summary:  "Committed structured row mutations",
		Params:   map[string]any{"connection_id": connID, "table": req.Table, "op_count": len(req.Operations)},
		Result:   map[string]any{"affected_rows": res.AffectedRows, "applied": res.Applied},
		HighRisk: true,
	})
	return res, nil
}

func (s *Service) DatabaseTransaction(ctx context.Context, actor Actor, siteID, connID string, req dbmanager.TransactionRequest) (*dbmanager.SessionState, error) {
	conn, err := s.GetDatabaseConnection(ctx, siteID, connID)
	if err != nil {
		s.logActivityWithDetails(ctx, actor, "database.transaction", siteID, connID, "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary:  "Database transaction failed",
			Result:   dbErrorResultDetails(err),
			HighRisk: true,
		})
		return nil, err
	}
	siteCtx, cleanup, err := s.buildDBSiteContext(ctx, siteID, s.fileTimeout)
	if err != nil {
		s.logActivityWithDetails(ctx, actor, "database.transaction", siteID, connID, "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary:  "Database transaction failed",
			Result:   dbErrorResultDetails(err),
			HighRisk: true,
		})
		return nil, err
	}
	defer cleanup()

	st, err := s.dbMgr.Transaction(ctx, siteCtx, conn, req)
	if err != nil {
		s.logActivityWithDetails(ctx, actor, "database.transaction", siteID, connID, "allow", errorCodeOf(err), &store.ActivityDetails{
			Summary:  "Database transaction returned error",
			Params:   map[string]any{"connection_id": connID, "session_id": req.SessionID, "op": req.Op},
			Result:   dbErrorResultDetails(err),
			HighRisk: true,
		})
		return nil, err
	}
	s.logActivityWithDetails(ctx, actor, "database.transaction", siteID, connID, "allow", "ok", &store.ActivityDetails{
		Summary:  "Executed database transaction control",
		Params:   map[string]any{"connection_id": connID, "session_id": req.SessionID, "op": req.Op},
		Result:   map[string]any{"transaction": st.Transaction},
		HighRisk: true,
	})
	return st, nil
}

func (s *Service) InspectDatabaseDrivers(ctx context.Context, actor Actor, siteID, engine string, libs []string) (*dbmanager.InspectionResult, error) {
	siteCtx, cleanup, err := s.buildDBSiteContext(ctx, siteID, s.fileTimeout)
	if err != nil {
		s.logActivityWithDetails(ctx, actor, "database.drivers.inspect", siteID, engine, "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary: "Database driver inspection failed",
			Result:  dbErrorResultDetails(err),
		})
		return nil, err
	}
	defer cleanup()

	res, err := s.dbMgr.InspectDrivers(ctx, siteCtx, engine, libs)
	if err != nil {
		s.logActivityWithDetails(ctx, actor, "database.drivers.inspect", siteID, engine, "allow", errorCodeOf(err), &store.ActivityDetails{
			Summary: "Database driver inspection returned error",
			Params:  map[string]any{"engine": engine, "libs": libs},
			Result:  dbErrorResultDetails(err),
		})
		return nil, err
	}
	s.logActivityWithDetails(ctx, actor, "database.drivers.inspect", siteID, engine, "allow", "ok", &store.ActivityDetails{
		Summary: "Inspected target database drivers",
		Params:  map[string]any{"engine": engine, "libs": libs},
	})
	return res, nil
}

func (s *Service) InspectSiteDatabases(ctx context.Context, actor Actor, siteID string, req dbmanager.SiteInspectionRequest) (*dbmanager.SiteInspectionResult, error) {
	return s.inspectSiteDatabasesInternal(ctx, actor, siteID, req, nil)
}

func (s *Service) MCPInspectSiteDatabases(ctx context.Context, actor Actor, siteID string, allowedRoots []string) (*dbmanager.SiteInspectionResult, error) {
	req := dbmanager.SiteInspectionRequest{}
	if len(allowedRoots) > 0 {
		req.Roots = append([]string(nil), allowedRoots...)
	}
	return s.inspectSiteDatabasesInternal(ctx, actor, siteID, req, allowedRoots)
}

func (s *Service) inspectSiteDatabasesInternal(
	ctx context.Context,
	actor Actor,
	siteID string,
	req dbmanager.SiteInspectionRequest,
	allowedRoots []string,
) (*dbmanager.SiteInspectionResult, error) {
	if len(allowedRoots) > 0 {
		req.Roots = append([]string(nil), allowedRoots...)
	}
	siteCtx, cleanup, err := s.buildDBInspectorSiteContext(ctx, siteID, max(s.fileTimeout, 30*time.Second))
	if err != nil {
		s.logActivityWithDetails(ctx, actor, "database.site_inspect", siteID, "", "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary: "Site database discovery failed",
			Params:  map[string]any{"roots": req.Roots, "max_files": req.MaxFiles},
			Result:  dbErrorResultDetails(err),
		})
		return nil, err
	}
	defer cleanup()

	existingConns, err := s.dbMgr.ListConnections(ctx, siteID)
	if err != nil {
		s.logActivityWithDetails(ctx, actor, "database.site_inspect", siteID, "", "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary: "Site database discovery failed while loading existing connections",
			Result:  dbErrorResultDetails(err),
		})
		return nil, err
	}

	res, err := s.dbMgr.InspectSite(ctx, siteCtx, req, existingConns)
	if err != nil {
		s.logActivityWithDetails(ctx, actor, "database.site_inspect", siteID, "", "allow", errorCodeOf(err), &store.ActivityDetails{
			Summary: "Site database discovery returned error",
			Params:  map[string]any{"roots": req.Roots, "max_files": req.MaxFiles},
			Result:  dbErrorResultDetails(err),
		})
		return nil, err
	}
	if len(allowedRoots) > 0 {
		filterSiteInspectionByAllowedRoots(siteCtx.Runtime, res, allowedRoots)
	}
	s.logActivityWithDetails(ctx, actor, "database.site_inspect", siteID, "", "allow", "ok", &store.ActivityDetails{
		Summary: "Discovered site database configurations and drivers",
		Params:  map[string]any{"roots": req.Roots, "max_files": req.MaxFiles},
		Result: map[string]any{
			"candidates": len(res.Candidates),
			"drivers":    len(res.AvailableDrivers),
			"elapsed_ms": res.ElapsedMS,
		},
	})
	return res, nil
}

func filterSiteInspectionByAllowedRoots(runtime string, res *dbmanager.SiteInspectionResult, allowedRoots []string) {
	if res == nil || len(allowedRoots) == 0 {
		return
	}
	isPathAllowed := func(p string) bool {
		trimmed := strings.TrimSpace(p)
		if trimmed == "" || strings.EqualFold(trimmed, ":memory:") {
			return true
		}
		return fsmanager.CheckAllowedRoots(trimmed, allowedRoots) == nil
	}
	filterPaths := func(paths []string) []string {
		if len(paths) == 0 {
			return nil
		}
		out := make([]string, 0, len(paths))
		for _, p := range paths {
			if isPathAllowed(p) {
				out = append(out, p)
			}
		}
		return out
	}

	filteredDrivers := make([]dbmanager.DiscoveredDriverInfo, 0, len(res.AvailableDrivers))
	for _, drv := range res.AvailableDrivers {
		if drv.JarPath != "" && !isPathAllowed(drv.JarPath) {
			drv.JarPath = ""
		}
		filteredDrivers = append(filteredDrivers, drv)
	}
	res.AvailableDrivers = filteredDrivers

	filteredCandidates := make([]dbmanager.DiscoveredDatabaseCandidate, 0, len(res.Candidates))
	for _, cand := range res.Candidates {
		cand.DriverLibs = filterPaths(cand.DriverLibs)
		if cand.SuggestedConfig.Java != nil {
			cand.SuggestedConfig.Java.DriverLibs = filterPaths(cand.SuggestedConfig.Java.DriverLibs)
		}
		if cand.SuggestedConfig.DotNet != nil {
			cand.SuggestedConfig.DotNet.ProviderPaths = filterPaths(cand.SuggestedConfig.DotNet.ProviderPaths)
		}
		if cand.SuggestedConfig.NodeJS != nil && cand.SuggestedConfig.NodeJS.CLIPath != "" && !isPathAllowed(cand.SuggestedConfig.NodeJS.CLIPath) {
			cand.SuggestedConfig.NodeJS.CLIPath = ""
		}
		if cand.Path != "" && !isPathAllowed(cand.Path) {
			continue
		}
		if cand.SuggestedConfig.Path != "" && !isPathAllowed(cand.SuggestedConfig.Path) {
			continue
		}
		if cand.SourceType == "local_db_file" && cand.SourceDetail != "" && !isPathAllowed(cand.SourceDetail) {
			continue
		}
		if cand.URL != "" {
			if parsed := dbmanager.ParseConnectionURL(cand.URL); parsed.Path != "" && !isPathAllowed(parsed.Path) {
				continue
			}
		}
		if cand.PoolLocator != nil && cand.PoolLocator.JDBCURL != "" {
			if parsed := dbmanager.ParseConnectionURL(cand.PoolLocator.JDBCURL); parsed.Path != "" && !isPathAllowed(parsed.Path) {
				continue
			}
		}
		if err := checkDBConnectionAllowedRoots(runtime, &dbmanager.Connection{ConnectionConfig: cand.SuggestedConfig}, allowedRoots); err != nil {
			continue
		}
		filteredCandidates = append(filteredCandidates, cand)
	}
	res.Candidates = filteredCandidates
}

// ==================== History & Saved Queries ====================

func (s *Service) ListDatabaseHistory(ctx context.Context, siteID string, filter store.DatabaseQueryHistoryFilter) ([]store.DatabaseQueryHistoryEntry, error) {
	if _, err := s.store.GetSite(ctx, siteID); err != nil {
		return nil, err
	}
	return s.dbMgr.ListHistory(ctx, siteID, filter)
}

func (s *Service) DeleteDatabaseHistoryEntry(ctx context.Context, siteID, entryID string) error {
	if _, err := s.store.GetSite(ctx, siteID); err != nil {
		return err
	}
	return s.dbMgr.DeleteHistoryEntry(ctx, siteID, entryID)
}

func (s *Service) ClearDatabaseHistory(ctx context.Context, actor Actor, siteID string) (int64, error) {
	if _, err := s.store.GetSite(ctx, siteID); err != nil {
		s.logActivity(ctx, actor, "database.history.clear", siteID, "", "deny", errorCodeOf(err))
		return 0, err
	}
	removed, err := s.dbMgr.ClearHistory(ctx, siteID)
	if err != nil {
		s.logActivity(ctx, actor, "database.history.clear", siteID, "", "allow", errorCodeOf(err))
		return 0, err
	}
	s.logActivityWithDetails(ctx, actor, "database.history.clear", siteID, "", "allow", "ok", &store.ActivityDetails{
		Summary: "Cleared database query history",
		Result:  map[string]any{"removed_count": removed},
	})
	return removed, nil
}

func (s *Service) ListDatabaseSavedQueries(ctx context.Context, siteID string) ([]store.DatabaseSavedQuery, error) {
	if _, err := s.store.GetSite(ctx, siteID); err != nil {
		return nil, err
	}
	return s.store.ListDatabaseSavedQueries(ctx, siteID)
}

func (s *Service) CreateDatabaseSavedQuery(ctx context.Context, actor Actor, siteID string, in SavedQueryInput) (*store.DatabaseSavedQuery, error) {
	if _, err := s.store.GetSite(ctx, siteID); err != nil {
		s.logActivity(ctx, actor, "database.saved_query.create", siteID, in.Name, "deny", errorCodeOf(err))
		return nil, err
	}
	name := strings.TrimSpace(in.Name)
	if name == "" {
		err := dbmanager.NewError(dbmanager.CodeInvalidArgument, "saved query name is required")
		s.logActivity(ctx, actor, "database.saved_query.create", siteID, "", "deny", errorCodeOf(err))
		return nil, err
	}
	if len(in.SQLText) > dbmanager.MaxBatchSQLBytes {
		err := dbmanager.NewError(dbmanager.CodeInvalidArgument, "sql_text exceeds size limit")
		s.logActivity(ctx, actor, "database.saved_query.create", siteID, name, "deny", errorCodeOf(err))
		return nil, err
	}
	q, err := s.store.CreateDatabaseSavedQuery(ctx, store.DatabaseSavedQuery{
		ID:           newID("dbsq"),
		SiteID:       siteID,
		ConnectionID: strings.TrimSpace(in.ConnectionID),
		Name:         name,
		SQLText:      in.SQLText,
	})
	if err != nil {
		s.logActivity(ctx, actor, "database.saved_query.create", siteID, name, "deny", errorCodeOf(err))
		return nil, err
	}
	s.logActivityWithDetails(ctx, actor, "database.saved_query.create", siteID, q.ID, "allow", "ok", &store.ActivityDetails{
		Summary: "Saved database query",
		Params:  map[string]any{"query_id": q.ID, "name": q.Name},
	})
	return q, nil
}

func (s *Service) UpdateDatabaseSavedQuery(ctx context.Context, actor Actor, siteID, queryID string, in SavedQueryInput) (*store.DatabaseSavedQuery, error) {
	if _, err := s.store.GetSite(ctx, siteID); err != nil {
		s.logActivity(ctx, actor, "database.saved_query.update", siteID, queryID, "deny", errorCodeOf(err))
		return nil, err
	}
	name := strings.TrimSpace(in.Name)
	if name == "" {
		err := dbmanager.NewError(dbmanager.CodeInvalidArgument, "saved query name is required")
		s.logActivity(ctx, actor, "database.saved_query.update", siteID, queryID, "deny", errorCodeOf(err))
		return nil, err
	}
	if len(in.SQLText) > dbmanager.MaxBatchSQLBytes {
		err := dbmanager.NewError(dbmanager.CodeInvalidArgument, "sql_text exceeds size limit")
		s.logActivity(ctx, actor, "database.saved_query.update", siteID, queryID, "deny", errorCodeOf(err))
		return nil, err
	}
	q, err := s.store.UpdateDatabaseSavedQuery(ctx, store.DatabaseSavedQuery{
		ID:           queryID,
		SiteID:       siteID,
		ConnectionID: strings.TrimSpace(in.ConnectionID),
		Name:         name,
		SQLText:      in.SQLText,
	})
	if err != nil {
		s.logActivity(ctx, actor, "database.saved_query.update", siteID, queryID, "deny", errorCodeOf(err))
		return nil, err
	}
	s.logActivityWithDetails(ctx, actor, "database.saved_query.update", siteID, q.ID, "allow", "ok", &store.ActivityDetails{
		Summary: "Updated saved database query",
		Params:  map[string]any{"query_id": q.ID, "name": q.Name},
	})
	return q, nil
}

func (s *Service) DeleteDatabaseSavedQuery(ctx context.Context, actor Actor, siteID, queryID string) error {
	if _, err := s.store.GetSite(ctx, siteID); err != nil {
		s.logActivity(ctx, actor, "database.saved_query.delete", siteID, queryID, "deny", errorCodeOf(err))
		return err
	}
	if err := s.store.DeleteDatabaseSavedQuery(ctx, siteID, queryID); err != nil {
		s.logActivity(ctx, actor, "database.saved_query.delete", siteID, queryID, "deny", errorCodeOf(err))
		return err
	}
	s.logActivityWithDetails(ctx, actor, "database.saved_query.delete", siteID, queryID, "allow", "ok", &store.ActivityDetails{
		Summary: "Deleted saved database query",
		Params:  map[string]any{"query_id": queryID},
	})
	return nil
}

// ==================== Background Exports ====================

func (s *Service) StartDatabaseExport(ctx context.Context, actor Actor, siteID string, req dbmanager.StartExportRequest) (*dbmanager.ExportJob, error) {
	conn, err := s.GetDatabaseConnection(ctx, siteID, req.ConnectionID)
	if err != nil {
		s.logActivityWithDetails(ctx, actor, "database.export.start", siteID, req.ConnectionID, "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary: "Database export start failed",
			Result:  dbErrorResultDetails(err),
		})
		return nil, err
	}
	siteCtx, err := s.buildPersistentDBSiteContext(ctx, siteID)
	if err != nil {
		s.logActivityWithDetails(ctx, actor, "database.export.start", siteID, req.ConnectionID, "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary: "Database export start failed",
			Result:  dbErrorResultDetails(err),
		})
		return nil, err
	}
	job, err := s.dbMgr.StartExport(ctx, siteCtx, conn, req)
	if err != nil {
		s.logActivityWithDetails(ctx, actor, "database.export.start", siteID, req.ConnectionID, "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary: "Database export start failed",
			Params:  map[string]any{"connection_id": req.ConnectionID, "format": req.Format},
			Result:  dbErrorResultDetails(err),
		})
		return nil, err
	}
	s.logActivityWithDetails(ctx, actor, "database.export.start", siteID, job.ID, "allow", "ok", &store.ActivityDetails{
		Summary: "Started database export job",
		Params:  map[string]any{"job_id": job.ID, "connection_id": conn.ID, "format": job.Format},
	})
	return job, nil
}

func (s *Service) ListDatabaseExports(ctx context.Context, siteID string) ([]dbmanager.ExportJob, error) {
	if _, err := s.store.GetSite(ctx, siteID); err != nil {
		return nil, err
	}
	return s.dbMgr.ListExports(ctx, siteID)
}

func (s *Service) GetDatabaseExport(ctx context.Context, siteID, jobID string) (*dbmanager.ExportJob, error) {
	if _, err := s.store.GetSite(ctx, siteID); err != nil {
		return nil, err
	}
	return s.dbMgr.GetExport(ctx, siteID, jobID)
}

func (s *Service) CancelDatabaseExport(ctx context.Context, actor Actor, siteID, jobID string) (*dbmanager.ExportJob, error) {
	if _, err := s.store.GetSite(ctx, siteID); err != nil {
		s.logActivity(ctx, actor, "database.export.cancel", siteID, jobID, "deny", errorCodeOf(err))
		return nil, err
	}
	job, err := s.dbMgr.CancelExport(ctx, siteID, jobID)
	if err != nil {
		s.logActivity(ctx, actor, "database.export.cancel", siteID, jobID, "deny", errorCodeOf(err))
		return nil, err
	}
	s.logActivityWithDetails(ctx, actor, "database.export.cancel", siteID, jobID, "allow", "ok", &store.ActivityDetails{
		Summary: "Cancelled database export job",
		Params:  map[string]any{"job_id": jobID},
	})
	return job, nil
}

func (s *Service) DeleteDatabaseExport(ctx context.Context, actor Actor, siteID, jobID string) error {
	if _, err := s.store.GetSite(ctx, siteID); err != nil {
		s.logActivity(ctx, actor, "database.export.delete", siteID, jobID, "deny", errorCodeOf(err))
		return err
	}
	if err := s.dbMgr.DeleteExport(ctx, siteID, jobID); err != nil {
		s.logActivity(ctx, actor, "database.export.delete", siteID, jobID, "deny", errorCodeOf(err))
		return err
	}
	s.logActivityWithDetails(ctx, actor, "database.export.delete", siteID, jobID, "allow", "ok", &store.ActivityDetails{
		Summary: "Deleted database export job",
		Params:  map[string]any{"job_id": jobID},
	})
	return nil
}

func (s *Service) GetDatabaseExportArtifact(ctx context.Context, actor Actor, siteID, jobID string, recordAudit bool) (*DatabaseExportArtifact, error) {
	job, err := s.GetDatabaseExport(ctx, siteID, jobID)
	if err != nil {
		if recordAudit {
			s.logActivity(ctx, actor, "database.export.download", siteID, jobID, "deny", errorCodeOf(err))
		}
		return nil, err
	}
	if job.Status != "succeeded" {
		err := dbmanager.NewError(dbmanager.CodeInvalidArgument, fmt.Sprintf("export job %s is not ready for download (status: %s)", job.ID, job.Status))
		if recordAudit {
			s.logActivity(ctx, actor, "database.export.download", siteID, jobID, "deny", errorCodeOf(err))
		}
		return nil, err
	}
	if strings.TrimSpace(job.ArtifactPath) == "" {
		err := store.ErrNotFound
		if recordAudit {
			s.logActivity(ctx, actor, "database.export.download", siteID, jobID, "deny", errorCodeOf(err))
		}
		return nil, err
	}
	st, err := os.Stat(job.ArtifactPath)
	if err != nil {
		if recordAudit {
			s.logActivity(ctx, actor, "database.export.download", siteID, jobID, "deny", errorCodeOf(err))
		}
		return nil, err
	}
	contentType := "application/octet-stream"
	switch job.Format {
	case "csv":
		contentType = "text/csv; charset=utf-8"
	case "json":
		contentType = "application/json; charset=utf-8"
	case "jsonl":
		contentType = "application/x-ndjson; charset=utf-8"
	case "sql", "ddl":
		contentType = "application/sql; charset=utf-8"
	}
	if recordAudit {
		s.logActivityWithDetails(ctx, actor, "database.export.download", siteID, jobID, "allow", "ok", &store.ActivityDetails{
			Summary: "Downloaded database export artifact",
			Params:  map[string]any{"job_id": jobID, "file_name": job.FileName, "size_bytes": st.Size()},
		})
	}
	return &DatabaseExportArtifact{
		Path:        job.ArtifactPath,
		FileName:    job.FileName,
		SizeBytes:   st.Size(),
		ContentType: contentType,
	}, nil
}
