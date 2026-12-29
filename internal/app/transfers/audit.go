package transfers

import (
	"context"

	"noone/internal/app/hostdeps"
	"noone/internal/store"
)

func (m *Manager) logCompletionAudit(ctx context.Context, actor hostdeps.Actor, siteID string, task FileTransferTask, runErr error, allowedRoots []string) {
	reqPath := hostdeps.SanitizePath(task.RemotePath)
	params := map[string]any{
		"transfer_id":         task.ID,
		"requested_path":      reqPath,
		"chunk_size":          task.ChunkSize,
		"random_chunk_size":   task.RandomChunkSize,
		"delay_enabled":       task.DelayEnabled,
		"transport_mode":      string(task.TransportMode),
		"max_rate_kibps":      task.MaxRateKiBps,
		"chunk_max_retries":   task.ChunkMaxRetries,
		"checksum_algorithm":  string(task.ChecksumAlgorithm),
		"verify_checksum":     task.VerifyChecksum,
		"verify_per_chunk":    task.VerifyPerChunk,
		"remote_staging_mode": string(task.RemoteStagingMode),
		"conflict_policy":     string(task.ConflictPolicy),
		"preserve_mtime":      task.PreserveMtime,
		"destination":         string(task.Destination),
		"async":               true,
	}
	if task.Direction == TransferDirectionUpload {
		authScope := m.host.BuildActivityAuthScope(ctx, actor, siteID, hostdeps.ScopeFileWrite, allowedRoots)
		params["create_parents"] = task.CreateParents
		params["overwrite"] = task.Overwrite
		if task.Status == TransferStatusCompleted {
			resolved := hostdeps.SanitizePath(task.ResolvedRemotePath)
			m.host.LogActivityWithDetails(ctx, actor, "file.upload", siteID, resolved, "allow", "ok", &store.ActivityDetails{
				Summary:    "Completed async file upload",
				Params:     params,
				TargetPath: resolved,
				AuthScope:  authScope,
				Result: map[string]any{
					"resolved_path":      resolved,
					"received_bytes":     task.TotalBytes,
					"chunks":             task.CompletedChunks,
					"checksum_algorithm": string(task.ChecksumAlgorithm),
					"checksum":           task.Checksum,
					"checksum_verified":  task.ChecksumVerified,
					"sha256":             task.SHA256,
					"md5":                task.MD5,
				},
				HighRisk: true,
			})
			return
		}
		decision := "allow"
		if runErr != nil {
			decision = m.host.DecisionForFileErr(runErr)
		}
		m.host.LogActivityWithDetails(ctx, actor, "file.upload", siteID, reqPath, decision, task.ErrorCode, &store.ActivityDetails{
			Summary:    "Async file upload did not complete",
			Params:     params,
			TargetPath: reqPath,
			AuthScope:  authScope,
			Result: map[string]any{
				"status":        string(task.Status),
				"error_code":    task.ErrorCode,
				"error_message": task.ErrorMessage,
			},
			HighRisk: true,
		})
		return
	}

	authScope := m.host.BuildActivityAuthScope(ctx, actor, siteID, hostdeps.ScopeFileRead, allowedRoots)
	if task.Status == TransferStatusCompleted {
		resolved := hostdeps.SanitizePath(task.ResolvedRemotePath)
		m.host.LogActivityWithDetails(ctx, actor, "file.download", siteID, resolved, "allow", "ok", &store.ActivityDetails{
			Summary:    "Completed async file download",
			Params:     params,
			TargetPath: resolved,
			AuthScope:  authScope,
			Result: map[string]any{
				"resolved_path":      resolved,
				"file_size":          task.TotalBytes,
				"chunks":             task.CompletedChunks,
				"checksum_algorithm": string(task.ChecksumAlgorithm),
				"checksum":           task.Checksum,
				"checksum_verified":  task.ChecksumVerified,
				"sha256":             task.SHA256,
				"md5":                task.MD5,
			},
		})
		return
	}
	decision := "allow"
	if runErr != nil {
		decision = m.host.DecisionForFileErr(runErr)
	}
	m.host.LogActivityWithDetails(ctx, actor, "file.download", siteID, reqPath, decision, task.ErrorCode, &store.ActivityDetails{
		Summary:    "Async file download did not complete",
		Params:     params,
		TargetPath: reqPath,
		AuthScope:  authScope,
		Result: map[string]any{
			"status":        string(task.Status),
			"error_code":    task.ErrorCode,
			"error_message": task.ErrorMessage,
		},
	})
}
