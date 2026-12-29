package app

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	"noone/internal/assets"
	"noone/internal/comm/envelope"
	"noone/internal/comm/session"
	"noone/internal/javaclass"
	"noone/internal/javacontainer"
	"noone/internal/store"
)

func (s *Service) getOrRandomizeJavaPayload(site *store.Site, keys envelope.DerivedKeys, cacheSlotID, variantID string, rawPayload []byte) ([]byte, error) {
	kh := hex.EncodeToString(keys.Magic[:])
	s.mu.Lock()
	if cur := s.pluginClients[site.ID]; cur != nil && cur.keyHash == kh && cur.ep == site.Endpoint {
		if cached, ok := cur.javaPayloads[cacheSlotID]; ok && cached.variantID == variantID && len(cached.payload) > 0 {
			out := append([]byte(nil), cached.payload...)
			s.mu.Unlock()
			return out, nil
		}
	}
	s.mu.Unlock()

	renamed, _, err := javaclass.RandomizeClassName(rawPayload, "Plugin")
	if err != nil {
		return nil, fmt.Errorf("randomize java plugin class for %s (%s): %w", cacheSlotID, variantID, err)
	}

	s.mu.Lock()
	cur := s.pluginClients[site.ID]
	if cur == nil || cur.keyHash != kh || cur.ep != site.Endpoint {
		cur = &cachedPluginClient{
			keyHash:      kh,
			ep:           site.Endpoint,
			javaPayloads: make(map[string]cachedPluginPayload),
		}
		s.pluginClients[site.ID] = cur
	}
	if cur.javaPayloads == nil {
		cur.javaPayloads = make(map[string]cachedPluginPayload)
	}
	if existing, ok := cur.javaPayloads[cacheSlotID]; ok && existing.variantID == variantID && len(existing.payload) > 0 {
		out := append([]byte(nil), existing.payload...)
		s.mu.Unlock()
		return out, nil
	}
	cur.javaPayloads[cacheSlotID] = cachedPluginPayload{
		variantID: variantID,
		payload:   append([]byte(nil), renamed...),
	}
	s.mu.Unlock()
	return renamed, nil
}

func (s *Service) resolveJavaContainerVariantPayload(site *store.Site, keys envelope.DerivedKeys, cacheSlotID, variantID string) ([]byte, string, error) {
	resolved, err := assets.ResolvePluginVariantByID(assets.PluginIDJavaContainer, "java", variantID)
	if err != nil {
		return nil, "", err
	}
	payload, err := s.getOrRandomizeJavaPayload(site, keys, cacheSlotID, variantID, resolved.Payload)
	if err != nil {
		return nil, "", err
	}
	return payload, resolved.Spec.Entry, nil
}

func (s *Service) ensureJavaContainerProfile(ctx context.Context, site *store.Site, keys envelope.DerivedKeys, pc session.EndpointSession) (assets.TargetProfile, error) {
	target, err := s.resolveSiteTargetProfile(ctx, site, pc)
	if err != nil {
		return assets.TargetProfile{}, err
	}
	if target.JavaContainer != "" {
		return target, nil
	}
	probePayload, probeEntry, err := s.resolveJavaContainerVariantPayload(site, keys, javacontainer.InternalProbePluginID, "java5-universal")
	if err != nil {
		return assets.TargetProfile{}, err
	}
	probeCli := javacontainer.NewLayerClient(pc, javacontainer.InternalProbePluginID, probePayload, probeEntry, false)
	probed, err := probeCli.Probe(ctx)
	if err != nil {
		return assets.TargetProfile{}, err
	}
	normContainer := assets.NormalizeJavaContainerID(probed.ContainerType)
	var layers []string
	for _, rawLayer := range probed.Layers {
		if nl := assets.NormalizeJavaContainerID(rawLayer); nl != "" {
			layers = append(layers, nl)
		}
	}
	if normContainer == "" && len(layers) > 0 {
		normContainer = layers[0]
		layers = layers[1:]
	}
	if normContainer == "" {
		return assets.TargetProfile{}, &javacontainer.Error{
			Code:    "container_not_detected",
			Message: "No active Java web container or framework detected in target JVM",
		}
	}
	kh := hex.EncodeToString(keys.Magic[:])
	s.mu.Lock()
	if cur := s.pluginClients[site.ID]; cur != nil && cur.keyHash == kh && cur.ep == site.Endpoint {
		cur.probedJavaContainer = normContainer
		cur.probedJavaLayers = append([]string(nil), layers...)
	}
	s.mu.Unlock()
	target.JavaContainer = normContainer
	target.JavaLayers = layers
	return target, nil
}

func (s *Service) inspectJavaContainerAllLayers(ctx context.Context, site *store.Site, keys envelope.DerivedKeys, pc session.EndpointSession, target assets.TargetProfile, req javacontainer.InspectRequest) (*javacontainer.SnapshotResponse, error) {
	resolvedPrimary, err := assets.ResolvePluginArtifact(javacontainer.PluginID, target)
	if err != nil {
		return nil, err
	}
	primaryPayload, primaryEntry, err := s.resolveJavaContainerVariantPayload(site, keys, javacontainer.PluginID, resolvedPrimary.Spec.VariantID)
	if err != nil {
		return nil, err
	}
	primaryCli := javacontainer.NewClient(pc, primaryPayload, primaryEntry)
	primarySnap, err := primaryCli.Inspect(ctx, req)
	if err != nil {
		return nil, err
	}

	var extras []*javacontainer.SnapshotResponse
	ctxFilter := normalizeContainerContextFilter(req.ContextPath)
	for _, layer := range target.JavaLayers {
		var variantID, slotID string
		switch layer {
		case "tomcat_ext":
			variantID, slotID = "java5-tomcat-ext", javacontainer.InternalTomcatExtID
		case "jetty_ext":
			variantID, slotID = "java5-jetty-ext", javacontainer.InternalJettyExtID
		case "spring_mvc":
			variantID, slotID = "java5-spring-mvc", javacontainer.InternalSpringMVCID
		case "netty":
			if ctxFilter != "" {
				continue
			}
			variantID, slotID = "java5-netty", javacontainer.InternalNettyID
		case "rpc":
			if ctxFilter != "" {
				continue
			}
			variantID, slotID = "java5-rpc", javacontainer.InternalRpcID
		case "scheduler":
			if ctxFilter != "" {
				continue
			}
			variantID, slotID = "java5-scheduler", javacontainer.InternalSchedulerID
		case "agent":
			if ctxFilter != "" {
				continue
			}
			variantID, slotID = "java5-agent", javacontainer.InternalAgentID
		default:
			continue
		}
		if variantID == resolvedPrimary.Spec.VariantID {
			continue
		}
		layerPayload, layerEntry, lerr := s.resolveJavaContainerVariantPayload(site, keys, slotID, variantID)
		if lerr != nil {
			continue
		}
		layerCli := javacontainer.NewLayerClient(pc, slotID, layerPayload, layerEntry, true)
		layerSnap, lerr := layerCli.Inspect(ctx, req)
		if lerr == nil && layerSnap != nil && len(layerSnap.Components) > 0 {
			extras = append(extras, layerSnap)
		}
	}
	base := primarySnap
	if len(extras) > 0 {
		base = javacontainer.MergeSnapshots(primarySnap, extras...)
	}
	if ctxFilter == "" {
		base = s.MergeJavaContainerWithInstrumentTransformers(ctx, site, keys, pc, base)
	}
	return base, nil
}

func normalizeContainerContextFilter(raw string) string {
	if strings.TrimSpace(raw) == "/" {
		return ""
	}
	return strings.TrimSpace(raw)
}

// siteConnectionPreferences loads classified endpoint routing for a site.

func (s *Service) InspectJavaContainer(ctx context.Context, actor Actor, siteID string, req javacontainer.InspectRequest) (*javacontainer.SnapshotResponse, error) {
	ctxPath := strings.TrimSpace(req.ContextPath)
	params := map[string]any{"action": "list"}
	if ctxPath != "" {
		params["context_path"] = ctxPath
	}
	authScope := s.buildActivityAuthScope(ctx, actor, siteID, ScopeContainerRead, nil)
	call, err := s.newRemotePluginClient(ctx, siteID, max(s.fileTimeout, 18*time.Second))
	if err != nil {
		s.logActivityWithDetails(ctx, actor, "java.container.list", siteID, ctxPath, "allow", errorCodeOf(err), &store.ActivityDetails{
			Summary:   "Java container inspection failed to prepare site session",
			Params:    params,
			AuthScope: authScope,
			Result:    errorResultDetails(err),
		})
		return nil, err
	}
	defer call.cancel()
	reqCtx, site, keys, pc := call.ctx, call.site, call.keys, call.sess

	if site.Runtime != "java" {
		uErr := &javacontainer.Error{Code: "unsupported_runtime", Message: fmt.Sprintf("java.container plugin is only available for java sites (got %q)", site.Runtime)}
		s.logActivityWithDetails(ctx, actor, "java.container.list", site.ID, ctxPath, "deny", uErr.Code, &store.ActivityDetails{
			Summary:   "Java container inspection rejected for non-Java runtime",
			Params:    params,
			AuthScope: authScope,
			Result:    errorResultDetails(uErr),
		})
		return nil, uErr
	}

	target, err := s.ensureJavaContainerProfile(reqCtx, site, keys, pc)
	if err != nil {
		if errors.Is(err, assets.ErrUnsupportedRuntime) {
			err = &javacontainer.Error{Code: "unsupported_runtime", Message: fmt.Sprintf("java.container plugin is not available for runtime %q", site.Runtime)}
		}
		s.recordJavaContainerHistory(site.ID, "list", ctxPath, nil, err)
		s.logActivityWithDetails(ctx, actor, "java.container.list", site.ID, ctxPath, "allow", errorCodeOf(err), &store.ActivityDetails{
			Summary:   "Java container inspection failed",
			Params:    params,
			AuthScope: authScope,
			Result:    errorResultDetails(err),
		})
		return nil, err
	}

	resp, err := s.inspectJavaContainerAllLayers(reqCtx, site, keys, pc, target, req)
	if err != nil {
		s.recordJavaContainerHistory(site.ID, "list", ctxPath, nil, err)
		s.logActivityWithDetails(ctx, actor, "java.container.list", site.ID, ctxPath, "allow", errorCodeOf(err), &store.ActivityDetails{
			Summary:   "Java container inspection failed",
			Params:    params,
			AuthScope: authScope,
			Result:    errorResultDetails(err),
		})
		return nil, err
	}
	s.recordJavaContainerHistory(site.ID, "list", ctxPath, resp, nil)
	s.logActivityWithDetails(ctx, actor, "java.container.list", site.ID, ctxPath, "allow", "ok", &store.ActivityDetails{
		Summary:   fmt.Sprintf("Inspected %s: %d total components (%d suspicious)", resp.ContainerType, resp.Summary.TotalCount, resp.Summary.SuspiciousCount),
		Params:    params,
		AuthScope: authScope,
		Result: map[string]any{
			"container_type":   resp.ContainerType,
			"server_info":      resp.ServerInfo,
			"context_count":    resp.Summary.ContextCount,
			"total_count":      resp.Summary.TotalCount,
			"servlet_count":    resp.Summary.ServletCount,
			"filter_count":     resp.Summary.FilterCount,
			"listener_count":   resp.Summary.ListenerCount,
			"valve_count":      resp.Summary.ValveCount,
			"suspicious_count": resp.Summary.SuspiciousCount,
			"duration_ms":      resp.DurationMS,
		},
	})
	return resp, nil
}

func (s *Service) RemoveJavaComponent(ctx context.Context, actor Actor, siteID string, req javacontainer.RemoveRequest) (*javacontainer.SnapshotResponse, error) {
	norm, normErr := javacontainer.ValidateRemoveRequest(req)
	targetLabel := strings.TrimSpace(norm.Type) + ":" + strings.TrimSpace(norm.ContextPath)
	if norm.Name != "" {
		targetLabel += ":" + norm.Name
	} else if norm.ClassName != "" {
		targetLabel += ":" + norm.ClassName
	}
	params := map[string]any{
		"action":       "remove",
		"type":         norm.Type,
		"context_path": norm.ContextPath,
		"scope":        norm.Scope,
		"name":         norm.Name,
		"class_name":   norm.ClassName,
	}
	authScope := s.buildActivityAuthScope(ctx, actor, siteID, ScopeContainerManage, nil)
	if normErr != nil {
		s.logActivityWithDetails(ctx, actor, "java.container.remove", siteID, targetLabel, "deny", errorCodeOf(normErr), &store.ActivityDetails{
			Summary:   "Java container component removal rejected due to invalid input",
			Params:    params,
			AuthScope: authScope,
			Result:    errorResultDetails(normErr),
		})
		return nil, normErr
	}

	call, err := s.newRemotePluginClient(ctx, siteID, max(s.fileTimeout, 18*time.Second))
	if err != nil {
		s.logActivityWithDetails(ctx, actor, "java.container.remove", siteID, targetLabel, "allow", errorCodeOf(err), &store.ActivityDetails{
			Summary:   "Java container component removal failed to prepare site session",
			Params:    params,
			AuthScope: authScope,
			Result:    errorResultDetails(err),
		})
		return nil, err
	}
	defer call.cancel()
	reqCtx, site, keys, pc := call.ctx, call.site, call.keys, call.sess

	if site.Runtime != "java" {
		uErr := &javacontainer.Error{Code: "unsupported_runtime", Message: fmt.Sprintf("java.container plugin is only available for java sites (got %q)", site.Runtime)}
		s.logActivityWithDetails(ctx, actor, "java.container.remove", site.ID, targetLabel, "deny", uErr.Code, &store.ActivityDetails{
			Summary:   "Java container component removal rejected for non-Java runtime",
			Params:    params,
			AuthScope: authScope,
			Result:    errorResultDetails(uErr),
		})
		return nil, uErr
	}

	target, err := s.ensureJavaContainerProfile(reqCtx, site, keys, pc)
	if err != nil {
		if errors.Is(err, assets.ErrUnsupportedRuntime) {
			err = &javacontainer.Error{Code: "unsupported_runtime", Message: fmt.Sprintf("java.container plugin is not available for runtime %q", site.Runtime)}
		}
		s.recordJavaContainerHistory(site.ID, "remove", targetLabel, nil, err)
		s.logActivityWithDetails(ctx, actor, "java.container.remove", site.ID, targetLabel, "allow", errorCodeOf(err), &store.ActivityDetails{
			Summary:   "Java container component removal failed",
			Params:    params,
			AuthScope: authScope,
			Result:    errorResultDetails(err),
		})
		return nil, err
	}

	resolvedPrimary, err := assets.ResolvePluginArtifact(javacontainer.PluginID, target)
	if err != nil {
		s.logActivityWithDetails(ctx, actor, "java.container.remove", site.ID, targetLabel, "allow", errorCodeOf(err), &store.ActivityDetails{
			Summary:   "Java container component removal failed to resolve plugin artifact",
			Params:    params,
			AuthScope: authScope,
			Result:    errorResultDetails(err),
		})
		return nil, err
	}

	targetVariant, targetSlot := javacontainer.OwningVariantForComponentType(norm.Type)
	isAuxLayer := false
	if targetVariant == "" || targetVariant == resolvedPrimary.Spec.VariantID {
		targetVariant = resolvedPrimary.Spec.VariantID
		targetSlot = javacontainer.PluginID
	} else {
		isAuxLayer = true
	}

	var resp *javacontainer.SnapshotResponse
	handledViaInstrumentHost := false
	if norm.Type == "transformer" && s.HasActiveJavaExecHost(site.ID) {
		instResp, instErr := s.RemoveJavaInstrumentTransformer(reqCtx, site, keys, pc, norm)
		if instErr == nil {
			resp = instResp
			handledViaInstrumentHost = true
		} else {
			jcErr, isJCErr := errors.AsType[*javacontainer.Error](instErr)
			if !isJCErr || (jcErr.Code != "instrumentation_required" && jcErr.Code != "capability_unavailable" && jcErr.Code != "component_not_found") {
				s.recordJavaContainerHistory(site.ID, "remove", targetLabel, nil, instErr)
				s.logActivityWithDetails(ctx, actor, "java.container.remove", site.ID, targetLabel, "allow", errorCodeOf(instErr), &store.ActivityDetails{
					Summary:   "Java container component removal failed",
					Params:    params,
					AuthScope: authScope,
					Result:    errorResultDetails(instErr),
				})
				return nil, instErr
			}
		}
	}

	if !handledViaInstrumentHost {
		payload, entry, err := s.resolveJavaContainerVariantPayload(site, keys, targetSlot, targetVariant)
		if err != nil {
			s.logActivityWithDetails(ctx, actor, "java.container.remove", site.ID, targetLabel, "allow", errorCodeOf(err), &store.ActivityDetails{
				Summary:   "Java container component removal failed to resolve layer artifact",
				Params:    params,
				AuthScope: authScope,
				Result:    errorResultDetails(err),
			})
			return nil, err
		}

		cli := javacontainer.NewLayerClient(pc, targetSlot, payload, entry, isAuxLayer)
		resp, err = cli.Remove(reqCtx, norm)
		if err != nil {
			s.recordJavaContainerHistory(site.ID, "remove", targetLabel, nil, err)
			s.logActivityWithDetails(ctx, actor, "java.container.remove", site.ID, targetLabel, "allow", errorCodeOf(err), &store.ActivityDetails{
				Summary:   "Java container component removal failed",
				Params:    params,
				AuthScope: authScope,
				Result:    errorResultDetails(err),
			})
			return nil, err
		}
	}
	if isAuxLayer || len(target.JavaLayers) > 0 || handledViaInstrumentHost {
		if merged, merr := s.inspectJavaContainerAllLayers(reqCtx, site, keys, pc, target, javacontainer.InspectRequest{ContextPath: norm.FilterCtx}); merr == nil && merged != nil {
			merged.Removed = resp.Removed
			merged.DurationMS += resp.DurationMS
			resp = merged
		}
	}
	s.recordJavaContainerHistory(site.ID, "remove", targetLabel, resp, nil)
	s.logActivityWithDetails(ctx, actor, "java.container.remove", site.ID, targetLabel, "allow", "ok", &store.ActivityDetails{
		Summary:   fmt.Sprintf("Removed %s component %s from %s", norm.Type, targetLabel, site.Name),
		Params:    params,
		AuthScope: authScope,
		Result: map[string]any{
			"removed":          resp.Removed,
			"container_type":   resp.ContainerType,
			"total_count":      resp.Summary.TotalCount,
			"suspicious_count": resp.Summary.SuspiciousCount,
			"duration_ms":      resp.DurationMS,
		},
	})
	return resp, nil
}
