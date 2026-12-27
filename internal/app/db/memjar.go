package db

import (
	"context"
	"encoding/hex"
	"maps"
	"strings"

	"noone/internal/app/hostdeps"
	"noone/internal/comm/envelope"
	"noone/internal/comm/ntlv"
	"noone/internal/comm/session"
	"noone/internal/dbmanager"
	"noone/internal/javaexec"
	"noone/internal/store"
)

type resolvedDBMemJar struct {
	jarID string
	label string
	sha   string
	bytes []byte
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

func (s *Service) resolveJavaDriverJarHandle(
	ctx context.Context,
	site *store.Site,
	keys envelope.DerivedKeys,
	sess session.EndpointSession,
	jarID string,
	explicit bool,
) (diskPath string, rawBytes []byte, sha string, matched bool, err error) {
	if dp, rb, sh, ok := s.jars.LookupCachedJarForDB(site.ID, jarID); ok {
		return dp, rb, sh, true, nil
	}
	hostSHA, herr := s.jars.LookupParentJarSHAFromHost(ctx, site, keys, sess, jarID, nil)
	if herr != nil {
		if explicit {
			return "", nil, "", false, dbmanager.NewError(dbmanager.CodeDriverLoadFailed, "mounted JAR handle not found: "+jarID)
		}
		return "", nil, "", false, nil
	}
	if dp, rb, sh, ok := s.jars.LookupCachedJarForDB(site.ID, jarID); ok {
		return dp, rb, hostdeps.FirstNonEmpty(sh, hostSHA), true, nil
	}
	rb, sh2, ferr := s.jars.FetchOrLookupLoadedJarForCompile(ctx, site, keys, sess, jarID, nil)
	if ferr != nil {
		return "", nil, "", false, dbmanager.NewError(dbmanager.CodeDriverLoadFailed, "failed to resolve memory JAR "+jarID+": "+ferr.Error())
	}
	if len(rb) == 0 {
		return "", nil, "", false, dbmanager.NewError(dbmanager.CodeDriverLoadFailed, "memory JAR handle has empty bytes: "+jarID)
	}
	finalSHA := strings.ToLower(strings.TrimSpace(hostdeps.FirstNonEmpty(sh2, hostSHA, javaexec.SHA256Hex(rb))))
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

func hasDriverJarRefs(lists ...[]string) bool {
	for _, list := range lists {
		for _, lib := range list {
			if _, _, ok := extractDriverJarIDRef(lib); ok {
				return true
			}
		}
	}
	return false
}

func toDBInvokeResponse(resp *session.PluginExecResponse) (*dbmanager.InvokeResponse, error) {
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

func (s *Service) rewriteMemJarLibs(
	ctx context.Context,
	site *store.Site,
	keys envelope.DerivedKeys,
	sess session.EndpointSession,
	src []string,
	memBySHA map[string]resolvedDBMemJar,
	memOrder *[]string,
) ([]any, bool, error) {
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
			*memOrder = append(*memOrder, sha)
		}
	}
	return out, changed, nil
}

type memJarRewriteContext struct {
	args        map[string]any
	connMap     map[string]any
	hasConnMap  bool
	hasTopLibs  bool
	hasConnLibs bool
	newTopLibs  []any
	newConnLibs []any
	memBySHA    map[string]resolvedDBMemJar
	memOrder    []string
	syncKey     dbMemJarSyncKey
}

func (s *Service) buildMemJarAttemptArgs(rc *memJarRewriteContext, forceUploadAll bool) (map[string]any, []string, bool) {
	clonedArgs := make(map[string]any, len(rc.args)+4)
	maps.Copy(clonedArgs, rc.args)

	var clonedConn map[string]any
	if rc.hasConnMap {
		clonedConn = make(map[string]any, len(rc.connMap)+4)
		maps.Copy(clonedConn, rc.connMap)
		if rc.hasConnLibs {
			if len(rc.newConnLibs) > 0 {
				clonedConn["libs"] = rc.newConnLibs
			} else {
				delete(clonedConn, "libs")
			}
		}
		clonedArgs["c"] = clonedConn
	}
	if rc.hasTopLibs {
		if len(rc.newTopLibs) > 0 {
			clonedArgs["libs"] = rc.newTopLibs
		} else {
			delete(clonedArgs, "libs")
		}
	}
	if len(rc.memOrder) == 0 {
		return clonedArgs, nil, false
	}

	var syncedSet map[string]struct{}
	if !forceUploadAll {
		s.memJarMu.Lock()
		if st := s.memJarSync[rc.syncKey]; st != nil && len(st.shas) > 0 {
			syncedSet = make(map[string]struct{}, len(st.shas))
			maps.Copy(syncedSet, st.shas)
		}
		s.memJarMu.Unlock()
	}

	memJarsMap := make(map[string]any)
	memJarSHAs := make([]any, 0, len(rc.memOrder))
	memJarLabels := make(map[string]any, len(rc.memOrder))
	uploadedSHAs := make([]string, 0, len(rc.memOrder))
	usedSHARefs := false
	for _, sha := range rc.memOrder {
		mj := rc.memBySHA[sha]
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

func (s *Service) recordSyncedMemJars(syncKey dbMemJarSyncKey, bootInstanceID string, uploadedSHAs []string) {
	s.memJarMu.Lock()
	defer s.memJarMu.Unlock()
	st := s.memJarSync[syncKey]
	if st == nil || (bootInstanceID != "" && st.bootID != "" && st.bootID != bootInstanceID) {
		st = &dbMemJarSyncState{
			bootID: bootInstanceID,
			shas:   make(map[string]struct{}),
		}
		s.memJarSync[syncKey] = st
	} else if st.bootID == "" && bootInstanceID != "" {
		st.bootID = bootInstanceID
	}
	for _, sha := range uploadedSHAs {
		st.shas[sha] = struct{}{}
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

	if !hasDriverJarRefs(topLibs, connLibs) {
		resp, err := callOnce(args)
		if err != nil {
			return nil, err
		}
		return toDBInvokeResponse(resp)
	}

	memBySHA := make(map[string]resolvedDBMemJar)
	memOrder := make([]string, 0, 4)
	var newTopLibs, newConnLibs []any
	var topChanged, connChanged bool
	var err error
	if hasTopLibs {
		newTopLibs, topChanged, err = s.rewriteMemJarLibs(ctx, site, keys, sess, topLibs, memBySHA, &memOrder)
		if err != nil {
			return nil, err
		}
	}
	if hasConnLibs {
		newConnLibs, connChanged, err = s.rewriteMemJarLibs(ctx, site, keys, sess, connLibs, memBySHA, &memOrder)
		if err != nil {
			return nil, err
		}
	}
	if !topChanged && !connChanged {
		resp, err := callOnce(args)
		if err != nil {
			return nil, err
		}
		return toDBInvokeResponse(resp)
	}

	syncKey := dbMemJarSyncKey{siteID: site.ID, keyHash: hex.EncodeToString(keys.Magic[:])}
	rc := &memJarRewriteContext{
		args: args, connMap: connMap, hasConnMap: hasConnMap,
		hasTopLibs: hasTopLibs, hasConnLibs: hasConnLibs,
		newTopLibs: newTopLibs, newConnLibs: newConnLibs,
		memBySHA: memBySHA, memOrder: memOrder, syncKey: syncKey,
	}

	attemptArgs, uploadedSHAs, usedSHARefs := s.buildMemJarAttemptArgs(rc, false)
	resp, err := callOnce(attemptArgs)
	if err != nil {
		return nil, err
	}
	if resp.OK && usedSHARefs &&
		ntlv.ScalarString(resp.Data["ok"]) == "0" &&
		ntlv.ScalarString(resp.Data["error_code"]) == "mem_jar_cache_miss" {
		s.memJarMu.Lock()
		delete(s.memJarSync, syncKey)
		s.memJarMu.Unlock()

		attemptArgs, uploadedSHAs, _ = s.buildMemJarAttemptArgs(rc, true)
		resp, err = callOnce(attemptArgs)
		if err != nil {
			return nil, err
		}
	}
	if resp.OK && len(memOrder) > 0 && ntlv.ScalarString(resp.Data["error_code"]) != "mem_jar_cache_miss" {
		s.recordSyncedMemJars(syncKey, resp.BootInstanceID, uploadedSHAs)
	}
	return toDBInvokeResponse(resp)
}
