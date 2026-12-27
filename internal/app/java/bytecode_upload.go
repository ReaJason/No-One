package java

import (
	"context"
	"strconv"
	"strings"

	"noone/internal/app/hostdeps"
	"noone/internal/assets"
	"noone/internal/comm/envelope"
	"noone/internal/comm/session"
	"noone/internal/javaexec"
	"noone/internal/store"
)

func (s *Service) UploadChunkedBytecode(
	ctx context.Context,
	pc session.EndpointSession,
	pluginVer string,
	payload []byte,
	entry string,
	forceInline bool,
	classBytes []byte,
	timeoutMS uint32,
) (string, error) {
	sha := javaexec.SHA256Hex(classBytes)
	beginResp, err := pc.InvokePlugin(ctx, session.PluginExecRequest{
		PluginID:    assets.PluginIDBytecodeLoader,
		PluginVer:   pluginVer,
		Payload:     payload,
		ForceInline: forceInline,
		Entry:       entry,
		Args: map[string]any{
			"action":      []byte("assemble_begin"),
			"total_bytes": []byte(strconv.Itoa(len(classBytes))),
			"sha256":      []byte(sha),
		},
		TimeoutMS: timeoutMS,
	})
	if err != nil {
		return "", err
	}
	beginMap := NTLVStringMap(beginResp.Data)
	if !beginResp.OK || beginMap["ok"] == "0" {
		return "", &javaexec.Error{
			Code:    hostdeps.FirstNonEmpty(beginResp.ErrorCode, beginMap["error_code"], "internal_error"),
			Message: hostdeps.FirstNonEmpty(beginResp.ErrorMessage, beginMap["error_message"], "assemble_begin failed"),
		}
	}
	uploadID := strings.TrimSpace(beginMap["upload_id"])
	if uploadID == "" {
		return "", &javaexec.Error{Code: "internal_error", Message: "assemble_begin did not return upload_id"}
	}
	for off := 0; off < len(classBytes); off += javaexec.BytecodeChunkBytes {
		end := min(off+javaexec.BytecodeChunkBytes, len(classBytes))
		chunkResp, cerr := pc.InvokePlugin(ctx, session.PluginExecRequest{
			PluginID:    assets.PluginIDBytecodeLoader,
			PluginVer:   pluginVer,
			Payload:     payload,
			ForceInline: forceInline,
			Entry:       entry,
			Args: map[string]any{
				"action":    []byte("assemble_append"),
				"upload_id": []byte(uploadID),
				"chunk":     classBytes[off:end],
			},
			TimeoutMS: timeoutMS,
		})
		if cerr != nil {
			s.AbortChunkedBytecode(ctx, pc, pluginVer, payload, entry, forceInline, uploadID)
			return "", cerr
		}
		chunkMap := NTLVStringMap(chunkResp.Data)
		if !chunkResp.OK || chunkMap["ok"] == "0" {
			s.AbortChunkedBytecode(ctx, pc, pluginVer, payload, entry, forceInline, uploadID)
			return "", &javaexec.Error{
				Code:    hostdeps.FirstNonEmpty(chunkResp.ErrorCode, chunkMap["error_code"], "internal_error"),
				Message: hostdeps.FirstNonEmpty(chunkResp.ErrorMessage, chunkMap["error_message"], "assemble_append failed"),
			}
		}
	}
	return uploadID, nil
}

func (s *Service) AbortChunkedBytecode(
	ctx context.Context,
	pc session.EndpointSession,
	pluginVer string,
	payload []byte,
	entry string,
	forceInline bool,
	uploadID string,
) {
	if uploadID == "" {
		return
	}
	_, _ = pc.InvokePlugin(ctx, session.PluginExecRequest{
		PluginID:    assets.PluginIDBytecodeLoader,
		PluginVer:   pluginVer,
		Payload:     payload,
		ForceInline: forceInline,
		Entry:       entry,
		Args: map[string]any{
			"action":    []byte("assemble_abort"),
			"upload_id": []byte(uploadID),
		},
		TimeoutMS: 5000,
	})
}

func (s *Service) UploadChunkedBytecodeHostLayer(
	ctx context.Context,
	site *store.Site,
	keys envelope.DerivedKeys,
	pc session.EndpointSession,
	pluginVer string,
	classBytes []byte,
	timeoutMS uint32,
) (string, error) {
	sha := javaexec.SHA256Hex(classBytes)
	beginResp, err := s.InvokeJavaExecHostLayer(ctx, site, keys, pc, assets.PluginIDBytecodeLoader, pluginVer, map[string]any{
		"action":      []byte("assemble_begin"),
		"total_bytes": []byte(strconv.Itoa(len(classBytes))),
		"sha256":      []byte(sha),
	}, timeoutMS)
	if err != nil {
		return "", err
	}
	beginMap := NTLVStringMap(beginResp.Data)
	if !beginResp.OK || beginMap["ok"] == "0" {
		return "", &javaexec.Error{
			Code:    hostdeps.FirstNonEmpty(beginResp.ErrorCode, beginMap["error_code"], "internal_error"),
			Message: hostdeps.FirstNonEmpty(beginResp.ErrorMessage, beginMap["error_message"], "assemble_begin failed"),
		}
	}
	uploadID := strings.TrimSpace(beginMap["upload_id"])
	if uploadID == "" {
		return "", &javaexec.Error{Code: "internal_error", Message: "assemble_begin did not return upload_id"}
	}
	for off := 0; off < len(classBytes); off += javaexec.BytecodeChunkBytes {
		end := min(off+javaexec.BytecodeChunkBytes, len(classBytes))
		chunkResp, cerr := s.InvokeJavaExecHostLayer(ctx, site, keys, pc, assets.PluginIDBytecodeLoader, pluginVer, map[string]any{
			"action":    []byte("assemble_append"),
			"upload_id": []byte(uploadID),
			"chunk":     classBytes[off:end],
		}, timeoutMS)
		if cerr != nil {
			s.AbortChunkedBytecodeHostLayer(ctx, site, keys, pc, pluginVer, uploadID)
			return "", cerr
		}
		chunkMap := NTLVStringMap(chunkResp.Data)
		if !chunkResp.OK || chunkMap["ok"] == "0" {
			s.AbortChunkedBytecodeHostLayer(ctx, site, keys, pc, pluginVer, uploadID)
			return "", &javaexec.Error{
				Code:    hostdeps.FirstNonEmpty(chunkResp.ErrorCode, chunkMap["error_code"], "internal_error"),
				Message: hostdeps.FirstNonEmpty(chunkResp.ErrorMessage, chunkMap["error_message"], "assemble_append failed"),
			}
		}
	}
	return uploadID, nil
}

func (s *Service) AbortChunkedBytecodeHostLayer(
	ctx context.Context,
	site *store.Site,
	keys envelope.DerivedKeys,
	pc session.EndpointSession,
	pluginVer string,
	uploadID string,
) {
	if uploadID == "" {
		return
	}
	_, _ = s.InvokeJavaExecHostLayer(ctx, site, keys, pc, assets.PluginIDBytecodeLoader, pluginVer, map[string]any{
		"action":    []byte("assemble_abort"),
		"upload_id": []byte(uploadID),
	}, 5000)
}
