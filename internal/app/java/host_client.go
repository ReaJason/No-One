package java

import (
	"context"
	"encoding/hex"
	"fmt"
	"strconv"
	"strings"

	"noone/internal/app/hostdeps"
	"noone/internal/assets"
	"noone/internal/comm/envelope"
	"noone/internal/comm/ntlv"
	"noone/internal/comm/session"
	"noone/internal/javaclass"
	"noone/internal/javaexec"
	"noone/internal/javainspector"
	"noone/internal/store"
)

func (s *Service) ResolveCodeExecLayerPayload(site *store.Site, keys envelope.DerivedKeys, layerID string) ([]byte, error) {
	kh := hex.EncodeToString(keys.Magic[:])
	if cached, ok := s.h.GetCachedJavaPayload(site.ID, site.Endpoint, kh, layerID, "java5-universal"); ok {
		return cached, nil
	}

	var raw []byte
	var err error
	if hostRaw, ok, hostErr := s.h.ResolveCodeExecLayerOverride(layerID); ok {
		raw, err = hostRaw, hostErr
	} else if resolveCodeExecLayerOverride != nil {
		raw, err = resolveCodeExecLayerOverride(layerID)
	}
	if len(raw) == 0 && err == nil {
		raw, err = assets.ResolveCodeExecLayer(layerID)
	}
	if err != nil {
		return nil, err
	}
	renamed, _, err := javaclass.RandomizeClassName(raw, "Plugin")
	if err != nil {
		return nil, fmt.Errorf("randomize code exec layer %s: %w", layerID, err)
	}
	s.h.SetCachedJavaPayload(site, kh, layerID, "java5-universal", renamed)
	return renamed, nil
}

func (s *Service) InvokeJavaExecHost(
	ctx context.Context,
	site *store.Site,
	keys envelope.DerivedKeys,
	pc session.EndpointSession,
	args map[string]any,
	timeoutMS uint32,
) (*session.PluginExecResponse, error) {
	hostPayload, err := s.ResolveCodeExecLayerPayload(site, keys, assets.PluginIDJavaCodeExecHost)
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
	kh := hex.EncodeToString(keys.Magic[:])
	if hid := strings.TrimSpace(ntlv.ScalarString(resp.Data["host_id"])); hid != "" {
		if s.h.UpdateCodeExecHostID(site, kh, hid) {
			s.ClearPendingJarUploads(site.ID)
		}
	}
	if resp.OK && strings.EqualFold(strings.TrimSpace(ntlv.ScalarString(args["action"])), "probe") {
		probeMap := NTLVStringMap(resp.Data)
		if probeMap["ok"] != "0" {
			s.h.EnsureSitePluginCache(site, kh)
			s.rememberSiteProbedJakarta(site.ID, probeMap)
		}
	}
	return resp, nil
}

func (s *Service) InvokeJavaExecHostLayer(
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
		layerPayload, _, _, _, err = s.h.ResolveBuiltinPluginArtifact(ctx, site, keys, pc, assets.PluginIDBytecodeLoader)
	case layerID == assets.PluginIDMemoryDump:
		layerPayload, _, _, _, err = s.h.ResolveBuiltinPluginArtifact(ctx, site, keys, pc, assets.PluginIDMemoryDump)
	case javainspector.IsInternalPluginID(layerID):
		layerPayload, _, err = s.h.ResolveJavaInspectorLayerPayload(site, keys, layerID)
	default:
		layerPayload, err = s.ResolveCodeExecLayerPayload(site, keys, layerID)
	}
	if err != nil {
		return nil, err
	}
	layerSHA := javaexec.SHA256Hex(layerPayload)
	layerSHABytes, _ := hex.DecodeString(layerSHA)

	kh := hex.EncodeToString(keys.Magic[:])
	alreadyStaged := s.h.IsHostLayerStaged(site.ID, site.Endpoint, kh, layerID, layerSHA)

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
	resp, err := s.InvokeJavaExecHost(ctx, site, keys, pc, callArgs, timeoutMS)
	if err != nil {
		return nil, err
	}
	if ntlv.ScalarString(resp.Data["error_code"]) == "layer_not_staged" && alreadyStaged {
		callArgs["layer_payload"] = layerPayload
		callArgs["layer_sha256"] = layerSHABytes
		resp, err = s.InvokeJavaExecHost(ctx, site, keys, pc, callArgs, timeoutMS)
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
		s.h.RecordHostLayerStaged(site, kh, layerID, layerSHA)
	}
	return resp, nil
}

func (s *Service) NotifyConsumerUnloaded(ctx context.Context, site *store.Site, keys envelope.DerivedKeys, pc session.EndpointSession, consumerID string) {
	if site == nil || consumerID == "" || consumerID == "*" {
		return
	}
	_, _ = s.InvokeJavaExecHost(ctx, site, keys, pc, map[string]any{
		"action":     []byte("tools_bridge"),
		"sub_action": []byte("consumer_unloaded"),
		"sub_args": map[string]any{
			"consumer_id": []byte(consumerID),
		},
	}, 5000)
}

func (s *Service) UploadChunkedToHost(
	ctx context.Context,
	site *store.Site,
	keys envelope.DerivedKeys,
	pc session.EndpointSession,
	purpose string,
	data []byte,
	timeoutMS uint32,
) (string, error) {
	sha := javaexec.SHA256Hex(data)
	beginResp, err := s.InvokeJavaExecHost(ctx, site, keys, pc, map[string]any{
		"action":      []byte("assemble_begin"),
		"purpose":     []byte(purpose),
		"total_bytes": []byte(strconv.Itoa(len(data))),
		"sha256":      []byte(sha),
	}, max(timeoutMS, 15000))
	if err != nil {
		return "", err
	}
	bm := NTLVStringMap(beginResp.Data)
	if !beginResp.OK || bm["ok"] == "0" {
		return "", &javaexec.Error{Code: hostdeps.FirstNonEmpty(bm["error_code"], "upload_failed"), Message: hostdeps.FirstNonEmpty(bm["error_message"], "assemble_begin failed")}
	}
	uploadID := bm["upload_id"]
	if uploadID == "" {
		return "", &javaexec.Error{Code: "upload_failed", Message: "missing upload_id from host assemble_begin"}
	}
	for off := 0; off < len(data); off += javaexec.JARChunkBytes {
		end := min(off+javaexec.JARChunkBytes, len(data))
		chunkResp, cerr := s.InvokeJavaExecHost(ctx, site, keys, pc, map[string]any{
			"action":    []byte("assemble_append"),
			"upload_id": []byte(uploadID),
			"chunk":     data[off:end],
		}, max(timeoutMS, 15000))
		if cerr != nil {
			s.AbortHostUpload(ctx, site, keys, pc, uploadID)
			return "", cerr
		}
		cm := NTLVStringMap(chunkResp.Data)
		if !chunkResp.OK || cm["ok"] == "0" {
			s.AbortHostUpload(ctx, site, keys, pc, uploadID)
			return "", &javaexec.Error{Code: hostdeps.FirstNonEmpty(cm["error_code"], "upload_failed"), Message: hostdeps.FirstNonEmpty(cm["error_message"], "assemble_append failed")}
		}
	}
	return uploadID, nil
}

func (s *Service) AbortHostUpload(ctx context.Context, site *store.Site, keys envelope.DerivedKeys, pc session.EndpointSession, uploadID string) {
	if uploadID == "" {
		return
	}
	_, _ = s.InvokeJavaExecHost(ctx, site, keys, pc, map[string]any{
		"action":    []byte("assemble_abort"),
		"upload_id": []byte(uploadID),
	}, 5000)
}

func (s *Service) ProbeTargetPlatformForCodeExec(ctx context.Context, site *store.Site, keys envelope.DerivedKeys, pc session.EndpointSession, stagingPath string, allowedRoots []string) (map[string]string, error) {
	args := map[string]any{"action": []byte("probe")}
	if strings.TrimSpace(stagingPath) != "" {
		args["staging_path"] = []byte(strings.TrimSpace(stagingPath))
	}
	ApplyAllowedRootsArg(args, allowedRoots)
	resp, err := s.InvokeJavaExecHost(ctx, site, keys, pc, args, 10000)
	if err != nil {
		return nil, err
	}
	m := NTLVStringMap(resp.Data)
	if !resp.OK || m["ok"] == "0" {
		errCode := hostdeps.FirstNonEmpty(resp.ErrorCode, m["error_code"], "probe_failed")
		errMsg := hostdeps.FirstNonEmpty(resp.ErrorMessage, m["error_message"], "target probe failed")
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
