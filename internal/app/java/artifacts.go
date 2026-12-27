package java

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"log"
	"strings"
	"time"

	"noone/internal/app/hostdeps"
	"noone/internal/assets"
	"noone/internal/javaexec"
	"noone/internal/javagen"
	"noone/internal/store"
)

func (s *Service) CleanupSiteArtifacts(siteID string) {
	if siteID == "" {
		return
	}
	s.mu.Lock()
	delete(s.artifacts, siteID)
	s.mu.Unlock()
}

func (s *Service) CacheArtifact(siteID, primaryClass string, targetRelease int, classes []javagen.SnippetCompiledClass) string {
	now := time.Now()
	artID := hostdeps.NewID("jeart")
	copied := make([]javagen.SnippetCompiledClass, len(classes))
	copy(copied, classes)

	s.mu.Lock()
	defer s.mu.Unlock()

	if s.artifacts == nil {
		s.artifacts = make(map[string]map[string]*CachedArtifact)
	}
	bucket := s.artifacts[siteID]
	if bucket == nil {
		bucket = make(map[string]*CachedArtifact)
		s.artifacts[siteID] = bucket
	}
	for id, entry := range bucket {
		if now.After(entry.ExpiresAt) {
			delete(bucket, id)
		}
	}
	for len(bucket) >= maxJavaExecArtifactsPerSite {
		var oldestID string
		var oldestTime time.Time
		for id, entry := range bucket {
			if oldestID == "" || entry.CreatedAt.Before(oldestTime) {
				oldestID = id
				oldestTime = entry.CreatedAt
			}
		}
		if oldestID == "" {
			break
		}
		delete(bucket, oldestID)
	}
	bucket[artID] = &CachedArtifact{
		ID:               artID,
		SiteID:           siteID,
		CreatedAt:        now,
		ExpiresAt:        now.Add(javaExecArtifactTTL),
		PrimaryClassName: primaryClass,
		TargetRelease:    targetRelease,
		Classes:          copied,
	}
	return artID
}

func (s *Service) LookupArtifact(siteID, artifactID string) (*CachedArtifact, bool) {
	now := time.Now()
	s.mu.Lock()
	defer s.mu.Unlock()

	bucket := s.artifacts[siteID]
	if bucket == nil {
		return nil, false
	}
	entry, ok := bucket[artifactID]
	if !ok || entry == nil {
		return nil, false
	}
	if now.After(entry.ExpiresAt) {
		delete(bucket, artifactID)
		return nil, false
	}
	return entry, true
}

func (s *Service) RequireJavaSite(ctx context.Context, siteID string) (*store.Site, error) {
	site, err := s.h.Store().GetSite(ctx, siteID)
	if err != nil {
		return nil, err
	}
	if !strings.EqualFold(site.Runtime, "java") {
		return nil, &javaexec.Error{
			Code:    "unsupported_runtime",
			Message: fmt.Sprintf("java_exec is only available for java sites (got %q)", site.Runtime),
		}
	}
	return site, nil
}

func (s *Service) GetJavaExecArtifact(ctx context.Context, siteID, artifactID, className string) (filename, contentType string, data []byte, err error) {
	if _, err := s.RequireJavaSite(ctx, siteID); err != nil {
		return "", "", nil, err
	}
	artID := strings.TrimSpace(artifactID)
	if artID == "" {
		return "", "", nil, &javaexec.Error{Code: "invalid_input", Message: "artifact_id is required"}
	}
	art, ok := s.LookupArtifact(siteID, artID)
	if !ok {
		return "", "", nil, &javaexec.Error{Code: "not_found", Message: "compiled artifact not found or expired"}
	}

	wantClass := strings.TrimSpace(className)
	if wantClass != "" || len(art.Classes) == 1 {
		return extractSingleArtifactClass(art, artID, wantClass)
	}
	raw, label, err := packArtifactAsJAR(art)
	if err != nil {
		return "", "", nil, err
	}
	return label, "application/java-archive", raw, nil
}

func extractSingleArtifactClass(art *CachedArtifact, artID, wantClass string) (string, string, []byte, error) {
	var chosen *javagen.SnippetCompiledClass
	if wantClass != "" {
		for i := range art.Classes {
			if art.Classes[i].ClassName == wantClass || art.Classes[i].SimpleName == wantClass {
				chosen = &art.Classes[i]
				break
			}
		}
		if chosen == nil {
			return "", "", nil, &javaexec.Error{Code: "not_found", Message: fmt.Sprintf("class %q not found in artifact %s", wantClass, artID)}
		}
	} else {
		chosen = &art.Classes[0]
	}
	raw, decErr := base64.StdEncoding.DecodeString(chosen.ClassBytesB64)
	if decErr != nil {
		return "", "", nil, fmt.Errorf("decode cached class %s: %w", chosen.ClassName, decErr)
	}
	safeName := chosen.SimpleName
	if safeName == "" {
		safeName = "Snippet"
	}
	return safeName + ".class", "application/java-vm", raw, nil
}

func packArtifactAsJAR(art *CachedArtifact) ([]byte, string, error) {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	manifest := "Manifest-Version: 1.0\r\nCreated-By: 17.0 (Eclipse Compiler)\r\n"
	if art.PrimaryClassName != "" {
		manifest += "Main-Class: " + art.PrimaryClassName + "\r\n"
	}
	mw, err := zw.Create("META-INF/MANIFEST.MF")
	if err != nil {
		return nil, "", err
	}
	if _, err := mw.Write([]byte(manifest)); err != nil {
		return nil, "", err
	}
	for _, cls := range art.Classes {
		raw, err := base64.StdEncoding.DecodeString(cls.ClassBytesB64)
		if err != nil {
			return nil, "", fmt.Errorf("decode cached class %s: %w", cls.ClassName, err)
		}
		entry := strings.ReplaceAll(cls.ClassName, ".", "/") + ".class"
		cw, err := zw.Create(entry)
		if err != nil {
			return nil, "", err
		}
		if _, err := cw.Write(raw); err != nil {
			return nil, "", err
		}
	}
	if err := zw.Close(); err != nil {
		return nil, "", err
	}
	label := art.PrimaryClassName
	if idx := strings.LastIndexByte(label, '.'); idx >= 0 {
		label = label[idx+1:]
	}
	if label == "" {
		label = "snippet"
	}
	return buf.Bytes(), label + ".jar", nil
}

func (s *Service) buildInMemoryJARFromArtifact(siteID, artifactID string) ([]byte, string, error) {
	art, ok := s.LookupArtifact(siteID, artifactID)
	if !ok {
		return nil, "", &javaexec.Error{Code: "not_found", Message: "compiled artifact not found or expired: " + artifactID}
	}
	return packArtifactAsJAR(art)
}

// MirroredBytecodeResult carries the subset of plugin execution fields needed to mirror bytecode history.
type MirroredBytecodeResult struct {
	Result     map[string]string
	CacheHit   bool
	DurationMS int64
	Logs       []hostdeps.PluginRunLogEntry
}

func (s *Service) PersistJavaExecHistory(siteID string, env *JavaExecEnvelope, reqObj any) {
	if siteID == "" || env == nil {
		return
	}
	var reqRaw json.RawMessage
	if reqObj != nil {
		if b, err := json.Marshal(reqObj); err == nil {
			reqRaw = b
		}
	}
	id := hostdeps.NewID("jex")
	env.EntryID = id
	respRaw, err := json.Marshal(env)
	if err != nil {
		env.EntryID = ""
		log.Printf("persistJavaExecHistory: marshal response for site %s: %v", siteID, err)
		return
	}
	entry := store.JavaExecHistoryEntry{
		ID:            id,
		SiteID:        siteID,
		CreatedAt:     hostdeps.NowRFC3339(),
		Panel:         env.Panel,
		Action:        env.Action,
		Source:        env.Source,
		PluginID:      env.PluginID,
		LayerID:       env.LayerID,
		PluginVer:     env.PluginVer,
		RunID:         env.RunID,
		HostID:        env.HostID,
		Status:        env.Status,
		TargetSummary: env.TargetSummary,
		CacheHit:      env.CacheHit,
		DurationMS:    env.DurationMS,
		Truncated:     env.Truncated,
		ErrorCode:     env.ErrorCode,
		ErrorMessage:  env.ErrorMessage,
		Request:       reqRaw,
		Response:      respRaw,
	}
	saved, err := s.h.Store().AppendJavaExecHistory(context.Background(), entry, store.DefaultJavaExecHistoryLimit)
	if err != nil {
		env.EntryID = ""
		log.Printf("persistJavaExecHistory: append history for site %s: %v", siteID, err)
		return
	}
	if saved != nil && saved.ID != "" {
		env.EntryID = saved.ID
	}
}

func (s *Service) RecordMirroredBytecodeExecHistory(siteID string, actor hostdeps.Actor, pluginVer, runID string, args map[string]string, out *MirroredBytecodeResult, opErr error) {
	if siteID == "" {
		return
	}
	source := "plugins"
	if actor.Type == "mcp" {
		source = "run_target_toolkit"
	}
	className := strings.TrimSpace(args["class_name"])
	method := strings.TrimSpace(args["method"])
	if out != nil {
		if m := strings.TrimSpace(out.Result["method"]); m != "" {
			method = m
		}
	}
	if method == "" {
		method = "auto"
	}
	summary := method
	if className != "" {
		summary = className + "#" + method
	}
	env := &JavaExecEnvelope{
		Panel:         javaexec.PanelBytecode,
		Action:        "exec",
		Source:        source,
		PluginID:      assets.PluginIDBytecodeLoader,
		PluginVer:     pluginVer,
		RunID:         runID,
		Status:        "ok",
		TargetSummary: summary,
	}
	if out != nil {
		env.CacheHit = out.CacheHit
		env.DurationMS = out.DurationMS
		env.Logs = out.Logs
		env.Truncated = out.Result["truncated"] == "1" || out.Result["stack_truncated"] == "1"
		data := map[string]any{}
		for k, v := range out.Result {
			data[k] = v
		}
		env.Data = data
		if cn := strings.TrimSpace(out.Result["class_name"]); cn != "" && className == "" {
			env.TargetSummary = cn + "#" + method
		}
		if out.Result["ok"] == "0" {
			env.Status = "error"
			env.ErrorCode = hostdeps.FirstNonEmpty(out.Result["error_code"], "invocation_failed")
			env.ErrorMessage = out.Result["error_message"]
		}
	} else if opErr != nil {
		env.Status = "error"
		env.ErrorCode = s.h.ErrorCodeOf(opErr)
		env.ErrorMessage = opErr.Error()
	}
	reqSummary := map[string]any{
		"class_name": className,
		"method":     method,
		"args":       args["args"],
		"parent":     args["parent_kind"],
	}
	if args["class_bytes_b64"] != "" {
		reqSummary["class_bytes_b64_len"] = len(args["class_bytes_b64"])
	}
	if args["class_bytes_hex"] != "" {
		reqSummary["class_bytes_hex_len"] = len(args["class_bytes_hex"])
	}
	s.PersistJavaExecHistory(siteID, env, reqSummary)
}

func (s *Service) ListJavaExecHistory(ctx context.Context, siteID string, q store.JavaExecHistoryQuery) ([]store.JavaExecHistoryEntry, error) {
	if _, err := s.RequireJavaSite(ctx, siteID); err != nil {
		return nil, err
	}
	return s.h.Store().ListJavaExecHistory(ctx, siteID, q)
}
