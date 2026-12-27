package java

import (
	"context"
	"fmt"
	"strings"
	"time"

	"noone/internal/app/hostdeps"
	"noone/internal/comm/envelope"
	"noone/internal/comm/session"
	"noone/internal/javaexec"
	"noone/internal/store"
)

func (s *Service) LoadJavaJAR(ctx context.Context, actor hostdeps.Actor, siteID string, in JavaJARLoadInput) (*JavaExecEnvelope, error) {
	action := resolveJARLoadAction(in)
	source, actName := "java_exec", "java.code_exec.jar_load"
	if actor.Type == "mcp" {
		source, actName = "load_java_jar", "mcp.load_java_jar"
	}
	authScope := s.h.BuildActivityAuthScope(ctx, actor, siteID, hostdeps.ScopeCodeExecManage, nil)
	if _, err := s.RequireJavaSite(ctx, siteID); err != nil {
		s.h.LogActivityWithDetails(ctx, actor, actName, siteID, in.Path, "deny", s.h.ErrorCodeOf(err), &store.ActivityDetails{
			Summary:   "JAR load rejected",
			Params:    map[string]any{"action": action, "path": in.Path},
			AuthScope: authScope,
			Result:    s.h.ErrorResultDetails(err),
			HighRisk:  true,
		})
		return nil, err
	}
	trace := hostdeps.NewPluginRunTrace()
	timeoutMS := clampJARLoadTimeout(in.TimeoutMS)

	call, err := s.h.NewRemotePluginClient(ctx, siteID, max(s.h.FileTimeout(), time.Duration(timeoutMS)*time.Millisecond+10*time.Second))
	if err != nil {
		s.h.LogActivityWithDetails(ctx, actor, actName, siteID, in.Path, "deny", s.h.ErrorCodeOf(err), &store.ActivityDetails{
			Summary: "JAR load denied", Params: map[string]any{"action": action, "path": in.Path},
			AuthScope: authScope, Result: s.h.ErrorResultDetails(err), HighRisk: true,
		})
		return nil, err
	}
	defer call.Cancel()
	reqCtx, site, keys, pc := call.Ctx, call.Site, call.Keys, call.Sess
	allowedRoots := hostdeps.AllowedRootsFromScope(authScope)

	if action == "assemble_begin" || action == "assemble_append" || action == "assemble_abort" {
		audit := jarUploadAuditContext{
			actor:     actor,
			actName:   actName,
			siteID:    site.ID,
			action:    action,
			source:    source,
			reqMeta:   map[string]any{"action": action, "upload_id": strings.TrimSpace(in.UploadID), "total_bytes": in.TotalBytes},
			authScope: authScope,
			trace:     trace,
		}
		return s.handleJARAssembleAction(ctx, reqCtx, site, keys, pc, audit, in, timeoutMS)
	}

	return s.executeJARLoadMount(ctx, reqCtx, actor, actName, source, site, keys, pc, authScope, allowedRoots, trace, action, in, timeoutMS)
}

func resolveJARLoadAction(in JavaJARLoadInput) string {
	action := strings.ToLower(strings.TrimSpace(in.Action))
	if action != "" {
		return action
	}
	switch {
	case strings.TrimSpace(in.Path) != "":
		return "load_disk"
	case strings.TrimSpace(in.UploadID) != "" && strings.TrimSpace(in.ChunkB64) != "":
		return "assemble_append"
	default:
		return "load_memory"
	}
}

func clampJARLoadTimeout(timeoutMS uint32) uint32 {
	if timeoutMS == 0 {
		return 30000
	}
	if timeoutMS > javaexec.MaxExecTimeoutMS {
		return javaexec.MaxExecTimeoutMS
	}
	return timeoutMS
}

func (s *Service) validateJARLoadParent(
	ctx, reqCtx context.Context,
	actor hostdeps.Actor,
	actName, action string,
	site *store.Site,
	keys envelope.DerivedKeys,
	pc session.EndpointSession,
	authScope *store.ActivityAuthScope,
	allowedRoots []string,
	parent javaexec.ParentSpec,
) error {
	if len(allowedRoots) == 0 || (parent.Kind != "jar" && parent.Kind != "jars") {
		return nil
	}
	for _, jid := range parent.EffectiveJarIDs() {
		if cerr := s.CheckCachedDiskJarAllowedRoots(site.ID, jid, allowedRoots); cerr != nil {
			s.h.LogActivityWithDetails(ctx, actor, actName, site.ID, jid, "deny", "path_not_allowed", &store.ActivityDetails{
				Summary:    "JAR load parent JAR denied outside allowed_roots",
				TargetPath: jid,
				Params:     map[string]any{"action": action, "parent": parent},
				AuthScope:  authScope,
				Result:     s.h.ErrorResultDetails(cerr),
				HighRisk:   true,
			})
			return cerr
		}
		if !s.IsKnownAllowedJarHandle(site.ID, jid, allowedRoots) {
			if _, herr := s.LookupParentJarSHAFromHost(reqCtx, site, keys, pc, jid, allowedRoots); herr != nil {
				code := s.h.ErrorCodeOf(herr)
				s.h.LogActivityWithDetails(ctx, actor, actName, site.ID, jid, DecisionForJavaExecCode(code), code, &store.ActivityDetails{
					Summary:    "JAR load parent JAR check failed",
					TargetPath: jid,
					Params:     map[string]any{"action": action, "parent": parent},
					AuthScope:  authScope,
					Result:     s.h.ErrorResultDetails(herr),
					HighRisk:   true,
				})
				return herr
			}
		}
	}
	return nil
}

type jarLoadPrepared struct {
	layerArgs           map[string]any
	memRaw              []byte
	autoChunkedUploadID string
	reqSummary          map[string]any
	targetSummary       string
}

func (s *Service) prepareJARLoadMount(
	ctx, reqCtx context.Context,
	actor hostdeps.Actor,
	actName, action string,
	site *store.Site,
	keys envelope.DerivedKeys,
	pc session.EndpointSession,
	authScope *store.ActivityAuthScope,
	allowedRoots []string,
	trace *hostdeps.PluginRunTrace,
	parent javaexec.ParentSpec,
	in JavaJARLoadInput,
	timeoutMS uint32,
) (*jarLoadPrepared, error) {
	layerArgs := map[string]any{"parent_kind": []byte(parent.Kind)}
	ApplyAllowedRootsArg(layerArgs, allowedRoots)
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

	prep := &jarLoadPrepared{layerArgs: layerArgs}
	switch action {
	case "load_disk":
		p := strings.TrimSpace(in.Path)
		if p == "" {
			return nil, &javaexec.Error{Code: "invalid_argument", Message: "path is required for load_disk"}
		}
		if len(allowedRoots) > 0 {
			if cerr := javaexec.CheckAllowedRoots(p, allowedRoots); cerr != nil {
				s.h.LogActivityWithDetails(ctx, actor, actName, site.ID, p, "deny", "path_not_allowed", &store.ActivityDetails{
					Summary:    "JAR load path denied outside allowed_roots",
					TargetPath: p,
					Params:     map[string]any{"action": "load_disk", "path": p, "parent": parent},
					AuthScope:  authScope,
					Result:     s.h.ErrorResultDetails(cerr),
					HighRisk:   true,
				})
				return nil, cerr
			}
		}
		layerArgs["action"] = []byte("load_disk")
		layerArgs["path"] = []byte(p)
		prep.targetSummary = p
		prep.reqSummary = map[string]any{"action": "load_disk", "path": p, "parent": parent}
		trace.Add("prepare", "info", "Loading JAR from target disk path", prep.reqSummary)
	case "load_memory", "assemble_commit":
		if err := s.prepareJARLoadMemory(ctx, reqCtx, actor, actName, action, site, keys, pc, authScope, trace, parent, in, timeoutMS, prep); err != nil {
			return nil, err
		}
	default:
		return nil, &javaexec.Error{Code: "invalid_argument", Message: fmt.Sprintf("unsupported jar load action %q", action)}
	}
	return prep, nil
}

func (s *Service) prepareJARLoadMemory(
	ctx, reqCtx context.Context,
	actor hostdeps.Actor,
	actName, action string,
	site *store.Site,
	keys envelope.DerivedKeys,
	pc session.EndpointSession,
	authScope *store.ActivityAuthScope,
	trace *hostdeps.PluginRunTrace,
	parent javaexec.ParentSpec,
	in JavaJARLoadInput,
	timeoutMS uint32,
	prep *jarLoadPrepared,
) error {
	prep.layerArgs["action"] = []byte("load_memory")
	switch {
	case strings.TrimSpace(in.UploadID) != "":
		prep.layerArgs["upload_id"] = []byte(strings.TrimSpace(in.UploadID))
		prep.targetSummary = hostdeps.FirstNonEmpty(in.Label, in.UploadID)
		prep.reqSummary = map[string]any{"action": action, "upload_id": in.UploadID, "parent": parent}
	case strings.TrimSpace(in.ArtifactID) != "":
		raw, label, aerr := s.buildInMemoryJARFromArtifact(site.ID, strings.TrimSpace(in.ArtifactID))
		if aerr != nil {
			return aerr
		}
		prep.memRaw = raw
		if strings.TrimSpace(in.Label) == "" {
			prep.layerArgs["label"] = []byte(label)
		}
		prep.targetSummary = hostdeps.FirstNonEmpty(in.Label, label)
		prep.reqSummary = map[string]any{"action": "load_memory", "artifact_id": in.ArtifactID, "size_bytes": len(raw), "parent": parent}
	default:
		raw, _, derr := javaexec.DecodeClassBytes(in.JarBytesB64, "", javaexec.MaxJARMemoryBytes)
		if derr != nil {
			return derr
		}
		prep.memRaw = raw
		prep.targetSummary = hostdeps.FirstNonEmpty(in.Label, "memory.jar")
		prep.reqSummary = map[string]any{"action": "load_memory", "size_bytes": len(raw), "parent": parent}
	}
	if len(prep.memRaw) > 0 {
		if len(prep.memRaw) > javaexec.MaxJARInlineBytes {
			uid, uerr := s.UploadChunkedToHost(reqCtx, site, keys, pc, "jar", prep.memRaw, timeoutMS)
			if uerr != nil {
				s.h.LogActivityWithDetails(ctx, actor, actName, site.ID, prep.targetSummary, "allow", s.h.ErrorCodeOf(uerr), &store.ActivityDetails{
					Summary:   "JAR chunked upload failed",
					Params:    prep.reqSummary,
					AuthScope: authScope,
					Result:    s.h.ErrorResultDetails(uerr),
					HighRisk:  true,
				})
				return uerr
			}
			prep.autoChunkedUploadID = uid
			prep.layerArgs["upload_id"] = []byte(uid)
			trace.Add("artifact", "info", "Chunked memory JAR uploaded to host", map[string]any{"upload_id": uid, "size_bytes": len(prep.memRaw)})
		} else {
			prep.layerArgs["jar_bytes"] = prep.memRaw
		}
	}
	trace.Add("dispatch", "info", "Mounting in-memory JAR handle", prep.reqSummary)
	return nil
}

func (s *Service) executeJARLoadMount(
	ctx, reqCtx context.Context,
	actor hostdeps.Actor,
	actName, source string,
	site *store.Site,
	keys envelope.DerivedKeys,
	pc session.EndpointSession,
	authScope *store.ActivityAuthScope,
	allowedRoots []string,
	trace *hostdeps.PluginRunTrace,
	action string,
	in JavaJARLoadInput,
	timeoutMS uint32,
) (*JavaExecEnvelope, error) {
	parent, err := javaexec.NormalizeJARParentSpec(in.Parent)
	if err != nil {
		return nil, err
	}
	if err := s.validateJARLoadParent(ctx, reqCtx, actor, actName, action, site, keys, pc, authScope, allowedRoots, parent); err != nil {
		return nil, err
	}
	started := time.Now()
	prep, err := s.prepareJARLoadMount(ctx, reqCtx, actor, actName, action, site, keys, pc, authScope, allowedRoots, trace, parent, in, timeoutMS)
	if err != nil {
		return nil, err
	}

	var pendingUploadRaw []byte
	if (action == "load_memory" || action == "assemble_commit") && strings.TrimSpace(in.UploadID) != "" {
		pendingUploadRaw = s.takePendingJarUploadBytes(site.ID, in.UploadID)
	}

	resp, err := s.InvokeJavaExecHostLayer(reqCtx, site, keys, pc, javaexec.JARHostLayerID, javaexec.JARPluginVer, prep.layerArgs, timeoutMS)
	if err != nil {
		s.h.LogActivityWithDetails(ctx, actor, actName, site.ID, prep.targetSummary, "allow", s.h.ErrorCodeOf(err), &store.ActivityDetails{
			Summary:   "JAR load RPC failed",
			Params:    prep.reqSummary,
			AuthScope: authScope,
			Result:    s.h.ErrorResultDetails(err),
			HighRisk:  true,
		})
		return nil, err
	}
	return s.finalizeJARLoadMount(ctx, actor, actName, source, site, keys, authScope, trace, action, in, parent, prep, pendingUploadRaw, resp, time.Since(started).Milliseconds())
}

func (s *Service) finalizeJARLoadMount(
	ctx context.Context,
	actor hostdeps.Actor,
	actName, source string,
	site *store.Site,
	keys envelope.DerivedKeys,
	authScope *store.ActivityAuthScope,
	trace *hostdeps.PluginRunTrace,
	action string,
	in JavaJARLoadInput,
	parent javaexec.ParentSpec,
	prep *jarLoadPrepared,
	pendingUploadRaw []byte,
	resp *session.PluginExecResponse,
	durMS int64,
) (*JavaExecEnvelope, error) {
	m := NTLVStringMap(resp.Data)
	if prep.autoChunkedUploadID != "" {
		if resp.Data == nil {
			resp.Data = make(map[string]any)
		}
		resp.Data["chunked_upload"] = true
		if _, ok := resp.Data["upload_id"]; !ok {
			resp.Data["upload_id"] = prep.autoChunkedUploadID
		}
	}
	targetSummary := prep.targetSummary
	status := "ok"
	errCode, errMsg := "", ""
	if !resp.OK || m["ok"] == "0" {
		status = "error"
		errCode = hostdeps.FirstNonEmpty(resp.ErrorCode, m["error_code"], "jar_load_failed")
		errMsg = hostdeps.FirstNonEmpty(resp.ErrorMessage, m["error_message"])
		if errCode == "path_not_allowed" {
			pErr := &javaexec.Error{Code: "path_not_allowed", Message: hostdeps.FirstNonEmpty(errMsg, "path outside allowed_roots")}
			s.h.LogActivityWithDetails(ctx, actor, actName, site.ID, targetSummary, "deny", "path_not_allowed", &store.ActivityDetails{
				Summary:    "JAR load denied outside allowed_roots",
				TargetPath: targetSummary,
				Params:     prep.reqSummary,
				AuthScope:  authScope,
				Result:     s.h.ErrorResultDetails(pErr),
				HighRisk:   true,
			})
			return nil, pErr
		}
		trace.Add("response", "error", "JAR load failed", map[string]any{"error_code": errCode, "error_message": errMsg})
	} else {
		remoteSHA := strings.ToLower(strings.TrimSpace(m["sha256"]))
		loadedParents := javaexec.SplitJarIDRefs(m["parent_jar_id"], parent.EffectiveJarIDs())
		switch {
		case len(prep.memRaw) > 0:
			s.RememberLoadedJarBytesWithSource(site, keys, m["jar_id"], prep.memRaw, remoteSHA, memoryJarSentinelPath, loadedParents)
		case len(pendingUploadRaw) > 0 && remoteSHA != "" && javaexec.SHA256Hex(pendingUploadRaw) == remoteSHA:
			s.RememberLoadedJarBytesWithSource(site, keys, m["jar_id"], pendingUploadRaw, remoteSHA, memoryJarSentinelPath, loadedParents)
		case action == "load_memory" || action == "assemble_commit":
			s.RememberLoadedJarMeta(site, keys, m["jar_id"], remoteSHA, memoryJarSentinelPath, loadedParents)
		case action == "load_disk":
			s.RememberLoadedJarMeta(site, keys, m["jar_id"], remoteSHA, hostdeps.FirstNonEmpty(strings.TrimSpace(m["path"]), strings.TrimSpace(in.Path)), loadedParents)
		}
		targetSummary = hostdeps.FirstNonEmpty(m["jar_id"], targetSummary)
		trace.Add("response", "success", "JAR handle mounted on host", map[string]any{"jar_id": m["jar_id"], "class_count": m["class_count"], "multi_release": m["multi_release"]})
	}

	env := &JavaExecEnvelope{
		Panel:         javaexec.PanelJAR,
		Action:        action,
		Source:        source,
		PluginID:      javaexec.JARPluginID,
		LayerID:       javaexec.JARHostLayerID,
		PluginVer:     javaexec.JARPluginVer,
		RunID:         trace.RunID,
		HostID:        m["host_id"],
		Status:        status,
		TargetSummary: targetSummary,
		CacheHit:      m["layer_cache_hit"] == "1",
		DurationMS:    durMS,
		ErrorCode:     errCode,
		ErrorMessage:  errMsg,
		Data:          resp.Data,
		Logs:          trace.Logs(),
	}
	s.PersistJavaExecHistory(site.ID, env, prep.reqSummary)
	s.h.LogActivityWithDetails(ctx, actor, actName, site.ID, targetSummary, DecisionForJavaExecCode(errCode), hostdeps.FirstNonEmpty(errCode, "ok"), &store.ActivityDetails{
		Summary:   "Loaded JAR " + targetSummary,
		Params:    prep.reqSummary,
		AuthScope: authScope,
		Result:    map[string]any{"status": status, "jar_id": m["jar_id"], "error_code": errCode},
		HighRisk:  true,
	})
	return env, nil
}
