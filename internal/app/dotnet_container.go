package app

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"noone/internal/assets"
	"noone/internal/comm/envelope"
	"noone/internal/comm/session"
	"noone/internal/dotnetcontainer"
	"noone/internal/store"
)

type dotNetContainerProbe struct {
	containerType string
	layers        []string
}

func newDotNetCachedPluginClient(keyHash, endpoint string) *cachedPluginClient {
	return &cachedPluginClient{
		keyHash:        keyHash,
		ep:             endpoint,
		javaPayloads:   make(map[string]cachedPluginPayload),
		dotnetPayloads: make(map[string]cachedPluginPayload),
	}
}

func (s *Service) resolveDotNetContainerPayload(site *store.Site, keys envelope.DerivedKeys, pluginID, variantID string) ([]byte, string, error) {
	resolved, err := assets.ResolvePluginVariantByID(pluginID, "dotnet", variantID)
	if err != nil {
		return nil, "", err
	}
	keyHash := hex.EncodeToString(keys.Magic[:])

	s.mu.Lock()
	if cur := s.pluginClients[site.ID]; cur != nil && cur.keyHash == keyHash && cur.ep == site.Endpoint {
		if cached, ok := cur.dotnetPayloads[pluginID]; ok && cached.variantID == variantID && len(cached.payload) > 0 {
			payload := append([]byte(nil), cached.payload...)
			s.mu.Unlock()
			return payload, resolved.Spec.Entry, nil
		}
	}
	s.mu.Unlock()

	s.mu.Lock()
	cur := s.pluginClients[site.ID]
	if cur == nil || cur.keyHash != keyHash || cur.ep != site.Endpoint {
		cur = newDotNetCachedPluginClient(keyHash, site.Endpoint)
		s.pluginClients[site.ID] = cur
	}
	if cur.dotnetPayloads == nil {
		cur.dotnetPayloads = make(map[string]cachedPluginPayload)
	}
	if existing, ok := cur.dotnetPayloads[pluginID]; ok && existing.variantID == variantID && len(existing.payload) > 0 {
		payload := append([]byte(nil), existing.payload...)
		s.mu.Unlock()
		return payload, resolved.Spec.Entry, nil
	}
	cur.dotnetPayloads[pluginID] = cachedPluginPayload{
		variantID: variantID,
		payload:   append([]byte(nil), resolved.Payload...),
	}
	s.mu.Unlock()
	return append([]byte(nil), resolved.Payload...), resolved.Spec.Entry, nil
}

func (s *Service) cachedDotNetContainerProbe(site *store.Site, keys envelope.DerivedKeys, requestedContainer string) (dotNetContainerProbe, bool) {
	if site == nil || site.ID == "" {
		return dotNetContainerProbe{}, false
	}
	keyHash := hex.EncodeToString(keys.Magic[:])
	s.mu.Lock()
	defer s.mu.Unlock()
	cur := s.pluginClients[site.ID]
	if cur == nil || cur.keyHash != keyHash || cur.ep != site.Endpoint {
		return dotNetContainerProbe{}, false
	}
	if cur.probedDotNetContainer == "" || len(cur.probedDotNetLayers) == 0 {
		return dotNetContainerProbe{}, false
	}
	if requestedContainer != "" && requestedContainer != cur.probedDotNetContainer {
		return dotNetContainerProbe{}, false
	}
	return dotNetContainerProbe{
		containerType: cur.probedDotNetContainer,
		layers:        append([]string(nil), cur.probedDotNetLayers...),
	}, true
}

func (s *Service) clearDotNetContainerProbe(siteID string) {
	if siteID == "" {
		return
	}
	s.mu.Lock()
	if cur := s.pluginClients[siteID]; cur != nil {
		cur.probedDotNetContainer = ""
		cur.probedDotNetLayers = nil
	}
	s.mu.Unlock()
}

func (s *Service) resolveDotNetContainerProbe(ctx context.Context, site *store.Site, keys envelope.DerivedKeys, pc session.EndpointSession, requestedContainer string) (dotNetContainerProbe, bool, error) {
	if cached, ok := s.cachedDotNetContainerProbe(site, keys, requestedContainer); ok {
		return cached, true, nil
	}
	probed, err := s.probeDotNetContainer(ctx, site, keys, pc)
	if err != nil {
		return dotNetContainerProbe{}, false, err
	}
	return probed, false, nil
}

func isDotNetContainerBusinessError(err error) bool {
	var containerErr *dotnetcontainer.Error
	if !errors.As(err, &containerErr) {
		return false
	}
	switch containerErr.Code {
	case "immutable_component", "protected_component", "active_connector_component", "component_not_found", "remove_failed", "invalid_input", "invalid_type", "invalid_scope":
		return true
	default:
		return false
	}
}

func (s *Service) probeDotNetContainer(ctx context.Context, site *store.Site, keys envelope.DerivedKeys, pc session.EndpointSession) (dotNetContainerProbe, error) {
	target, err := s.resolveSiteTargetProfile(ctx, site, pc)
	if err != nil {
		return dotNetContainerProbe{}, err
	}
	resolvedProbe, err := assets.ResolvePluginArtifact(dotnetcontainer.InternalProbePluginID, target)
	if err != nil {
		if errors.Is(err, assets.ErrUnsupportedRuntime) {
			return dotNetContainerProbe{}, &dotnetcontainer.Error{
				Code:    "unsupported_runtime",
				Message: fmt.Sprintf("dotnet.container plugin is not available for runtime %q", site.Runtime),
			}
		}
		return dotNetContainerProbe{}, err
	}
	payload, entry, err := s.resolveDotNetContainerPayload(site, keys, dotnetcontainer.InternalProbePluginID, resolvedProbe.Spec.VariantID)
	if err != nil {
		return dotNetContainerProbe{}, err
	}
	client := dotnetcontainer.NewLayerClient(pc, dotnetcontainer.InternalProbePluginID, payload, entry, false)
	probed, err := client.Probe(ctx)
	if err != nil {
		return dotNetContainerProbe{}, err
	}
	containerType, err := dotnetcontainer.NormalizeContainerType(probed.ContainerType, false)
	if err != nil {
		return dotNetContainerProbe{}, err
	}
	if containerType == dotnetcontainer.ContainerUnknown {
		return dotNetContainerProbe{}, &dotnetcontainer.Error{
			Code:    "container_not_detected",
			Message: "No active IIS ASP.NET or ASP.NET Core container detected",
		}
	}
	layers, err := normalizeDotNetProbeLayers(probed.Layers, containerType)
	if err != nil {
		return dotNetContainerProbe{}, err
	}
	if len(layers) == 0 {
		return dotNetContainerProbe{}, &dotnetcontainer.Error{
			Code:    "container_not_detected",
			Message: "The detected .NET container did not report an inspectable layer",
		}
	}

	keyHash := hex.EncodeToString(keys.Magic[:])
	s.mu.Lock()
	cur := s.pluginClients[site.ID]
	if cur == nil || cur.keyHash != keyHash || cur.ep != site.Endpoint {
		cur = newDotNetCachedPluginClient(keyHash, site.Endpoint)
		s.pluginClients[site.ID] = cur
	}
	cur.probedDotNetContainer = containerType
	cur.probedDotNetLayers = append([]string(nil), layers...)
	s.mu.Unlock()
	return dotNetContainerProbe{containerType: containerType, layers: layers}, nil
}

func normalizeDotNetProbeLayers(rawLayers []string, containerType string) ([]string, error) {
	layers := make([]string, 0, len(rawLayers))
	for _, raw := range rawLayers {
		pluginID := dotnetcontainer.InternalPluginForLayer(raw)
		if pluginID == "" {
			return nil, &dotnetcontainer.Error{
				Code:    "container_error",
				Message: fmt.Sprintf("probe returned unsupported layer %q", raw),
			}
		}
		layer := strings.TrimPrefix(pluginID, dotnetcontainer.PluginID+".")
		if layer == "aspnet_framework" && containerType != dotnetcontainer.ContainerIIS {
			return nil, &dotnetcontainer.Error{
				Code:    "container_error",
				Message: fmt.Sprintf("probe returned aspnet_framework layer for container %q", containerType),
			}
		}
		if layer == "aspnet_core" && containerType != dotnetcontainer.ContainerAspNetCore {
			return nil, &dotnetcontainer.Error{
				Code:    "container_error",
				Message: fmt.Sprintf("probe returned aspnet_core layer for container %q", containerType),
			}
		}
		if !slices.Contains(layers, layer) {
			layers = append(layers, layer)
		}
	}
	return layers, nil
}

func (s *Service) inspectDotNetContainerLayerSnapshots(ctx context.Context, site *store.Site, keys envelope.DerivedKeys, pc session.EndpointSession, probed dotNetContainerProbe, req dotnetcontainer.InspectRequest) (map[string]*dotnetcontainer.SnapshotResponse, error) {
	target, err := s.resolveSiteTargetProfile(ctx, site, pc)
	if err != nil {
		return nil, err
	}
	snapshots := make(map[string]*dotnetcontainer.SnapshotResponse, len(probed.layers))
	layerRequest := dotnetcontainer.InspectRequest{ApplicationPath: req.ApplicationPath}
	for _, layer := range probed.layers {
		pluginID := dotnetcontainer.InternalPluginForLayer(layer)
		if pluginID == "" {
			return nil, &dotnetcontainer.Error{
				Code:    "container_error",
				Message: fmt.Sprintf("unsupported .NET container layer %q", layer),
			}
		}
		resolvedLayer, rerr := assets.ResolvePluginArtifact(pluginID, target)
		if rerr != nil {
			return nil, rerr
		}
		payload, entry, err := s.resolveDotNetContainerPayload(site, keys, pluginID, resolvedLayer.Spec.VariantID)
		if err != nil {
			return nil, err
		}
		client := dotnetcontainer.NewLayerClient(pc, pluginID, payload, entry, true)
		snapshot, err := client.Inspect(ctx, layerRequest)
		if err != nil {
			return nil, err
		}
		actualContainer, containerErr := dotnetcontainer.NormalizeContainerType(snapshot.ContainerType, true)
		if containerErr != nil || (actualContainer != "" && actualContainer != probed.containerType) {
			return nil, &dotnetcontainer.Error{
				Code:    "container_changed",
				Message: fmt.Sprintf(".NET container layer %q reported container %q (expected %q)", layer, snapshot.ContainerType, probed.containerType),
			}
		}
		snapshots[pluginID] = snapshot
	}
	return snapshots, nil
}

func mergeDotNetContainerLayerSnapshots(
	probed dotNetContainerProbe,
	snapshots map[string]*dotnetcontainer.SnapshotResponse,
	req dotnetcontainer.InspectRequest,
) (*dotnetcontainer.SnapshotResponse, error) {
	ordered := make([]*dotnetcontainer.SnapshotResponse, 0, len(probed.layers))
	for _, layer := range probed.layers {
		pluginID := dotnetcontainer.InternalPluginForLayer(layer)
		snapshot := snapshots[pluginID]
		if snapshot == nil {
			return nil, &dotnetcontainer.Error{
				Code:    "container_error",
				Message: fmt.Sprintf("missing snapshot for .NET container layer %q", layer),
			}
		}
		ordered = append(ordered, snapshot)
	}
	if len(ordered) == 0 {
		return nil, &dotnetcontainer.Error{
			Code:    "container_not_detected",
			Message: "No inspectable .NET container layer is available",
		}
	}
	merged := dotnetcontainer.MergeSnapshots(ordered[0], ordered[1:]...)
	merged.ContainerType = probed.containerType
	return dotnetcontainer.FilterSnapshot(merged, req.ApplicationPath, req.ContainerType), nil
}

func (s *Service) inspectDotNetContainerAllLayers(ctx context.Context, site *store.Site, keys envelope.DerivedKeys, pc session.EndpointSession, probed dotNetContainerProbe, req dotnetcontainer.InspectRequest) (*dotnetcontainer.SnapshotResponse, error) {
	snapshots, err := s.inspectDotNetContainerLayerSnapshots(ctx, site, keys, pc, probed, req)
	if err != nil {
		return nil, err
	}
	return mergeDotNetContainerLayerSnapshots(probed, snapshots, req)
}

func dotNetContainerActivityResult(resp *dotnetcontainer.SnapshotResponse) map[string]any {
	return map[string]any{
		"container_type":              resp.ContainerType,
		"server_info":                 resp.ServerInfo,
		"context_count":               resp.Summary.ContextCount,
		"total_count":                 resp.Summary.TotalCount,
		"http_module_count":           resp.Summary.HTTPModuleCount,
		"http_handler_count":          resp.Summary.HTTPHandlerCount,
		"http_handler_factory_count":  resp.Summary.HTTPHandlerFactoryCount,
		"mvc_route_count":             resp.Summary.MVCRouteCount,
		"mvc_controller_count":        resp.Summary.MVCControllerCount,
		"mvc_action_count":            resp.Summary.MVCActionCount,
		"mvc_filter_count":            resp.Summary.MVCFilterCount,
		"virtual_path_provider_count": resp.Summary.VirtualPathProviderCount,
		"middleware_count":            resp.Summary.MiddlewareCount,
		"endpoint_count":              resp.Summary.EndpointCount,
		"startup_filter_count":        resp.Summary.StartupFilterCount,
		"suspicious_count":            resp.Summary.SuspiciousCount,
		"duration_ms":                 resp.DurationMS,
	}
}

func (s *Service) logDotNetContainerActivity(ctx context.Context, actor Actor, action, siteID, targetPath, decision string, err error, summary string, params map[string]any, authScope *store.ActivityAuthScope) {
	s.logActivityWithDetails(ctx, actor, action, siteID, targetPath, decision, errorCodeOf(err), &store.ActivityDetails{
		Summary:   summary,
		Params:    params,
		AuthScope: authScope,
		Result:    errorResultDetails(err),
	})
}

func (s *Service) guardDotNetContainerRuntime(
	ctx context.Context,
	actor Actor,
	siteID, action, targetPath string,
	params map[string]any,
	authScope *store.ActivityAuthScope,
) error {
	siteRecord, err := s.store.GetSite(ctx, siteID)
	if err != nil {
		return err
	}
	if strings.EqualFold(siteRecord.Runtime, "dotnet") {
		return nil
	}
	runtimeErr := &dotnetcontainer.Error{
		Code:    "unsupported_runtime",
		Message: fmt.Sprintf("dotnet.container is only available for dotnet sites (got %q)", siteRecord.Runtime),
	}
	historyAction := "list"
	if action == "dotnet.container.remove" {
		historyAction = "remove"
	}
	s.recordDotNetContainerHistory(siteRecord.ID, historyAction, targetPath, nil, runtimeErr)
	s.logDotNetContainerActivity(
		ctx,
		actor,
		action,
		siteRecord.ID,
		targetPath,
		"deny",
		runtimeErr,
		".NET container operation rejected for non-.NET runtime",
		params,
		authScope,
	)
	return runtimeErr
}

func dotNetContainerInspectParams(req dotnetcontainer.InspectRequest) map[string]any {
	params := map[string]any{
		"action":           "list",
		"application_path": req.ApplicationPath,
	}
	if req.ContainerType != "" {
		params["container_type"] = req.ContainerType
	}
	return params
}

func (s *Service) InspectDotNetContainer(ctx context.Context, actor Actor, siteID string, req dotnetcontainer.InspectRequest) (*dotnetcontainer.SnapshotResponse, error) {
	authScope := s.buildActivityAuthScope(ctx, actor, siteID, ScopeContainerRead, nil)
	norm, normErr := dotnetcontainer.NormalizeInspectRequest(req)
	targetPath := strings.TrimSpace(req.ApplicationPath)
	if normErr == nil {
		targetPath = norm.ApplicationPath
	}
	if normErr != nil {
		s.recordDotNetContainerHistory(siteID, "list", targetPath, nil, normErr)
		s.logDotNetContainerActivity(ctx, actor, "dotnet.container.list", siteID, targetPath, "deny", normErr, ".NET container inspection rejected due to invalid input", map[string]any{"action": "list", "application_path": targetPath}, authScope)
		return nil, normErr
	}
	params := dotNetContainerInspectParams(norm)
	if guardErr := s.guardDotNetContainerRuntime(
		ctx,
		actor,
		siteID,
		"dotnet.container.list",
		norm.ApplicationPath,
		params,
		authScope,
	); guardErr != nil {
		return nil, guardErr
	}

	call, err := s.newRemotePluginClient(ctx, siteID, max(s.fileTimeout, 45*time.Second))
	if err != nil {
		s.recordDotNetContainerHistory(siteID, "list", norm.ApplicationPath, nil, err)
		s.logDotNetContainerActivity(ctx, actor, "dotnet.container.list", siteID, norm.ApplicationPath, "allow", err, ".NET container inspection failed to prepare site session", params, authScope)
		return nil, err
	}
	defer call.cancel()
	reqCtx, site, keys, pc := call.ctx, call.site, call.keys, call.sess

	if !strings.EqualFold(site.Runtime, "dotnet") {
		runtimeErr := &dotnetcontainer.Error{
			Code:    "unsupported_runtime",
			Message: fmt.Sprintf("dotnet.container is only available for dotnet sites (got %q)", site.Runtime),
		}
		s.recordDotNetContainerHistory(site.ID, "list", norm.ApplicationPath, nil, runtimeErr)
		s.logDotNetContainerActivity(ctx, actor, "dotnet.container.list", site.ID, norm.ApplicationPath, "deny", runtimeErr, ".NET container inspection rejected for non-.NET runtime", params, authScope)
		return nil, runtimeErr
	}

	probed, fromCache, err := s.resolveDotNetContainerProbe(reqCtx, site, keys, pc, norm.ContainerType)
	if err != nil {
		s.recordDotNetContainerHistory(site.ID, "list", norm.ApplicationPath, nil, err)
		s.logDotNetContainerActivity(ctx, actor, "dotnet.container.list", site.ID, norm.ApplicationPath, "allow", err, ".NET container inspection probe failed", params, authScope)
		return nil, err
	}
	resp, err := s.inspectDotNetContainerAllLayers(reqCtx, site, keys, pc, probed, norm)
	if err != nil {
		s.clearDotNetContainerProbe(site.ID)
		if fromCache {
			probed, err = s.probeDotNetContainer(reqCtx, site, keys, pc)
			if err != nil {
				s.recordDotNetContainerHistory(site.ID, "list", norm.ApplicationPath, nil, err)
				s.logDotNetContainerActivity(ctx, actor, "dotnet.container.list", site.ID, norm.ApplicationPath, "allow", err, ".NET container inspection probe failed", params, authScope)
				return nil, err
			}
			resp, err = s.inspectDotNetContainerAllLayers(reqCtx, site, keys, pc, probed, norm)
			if err != nil {
				s.clearDotNetContainerProbe(site.ID)
			}
		}
	}
	if err != nil {
		s.recordDotNetContainerHistory(site.ID, "list", norm.ApplicationPath, nil, err)
		s.logDotNetContainerActivity(ctx, actor, "dotnet.container.list", site.ID, norm.ApplicationPath, "allow", err, ".NET container inspection failed", params, authScope)
		return nil, err
	}
	s.recordDotNetContainerHistory(site.ID, "list", norm.ApplicationPath, resp, nil)
	s.logActivityWithDetails(ctx, actor, "dotnet.container.list", site.ID, norm.ApplicationPath, "allow", "ok", &store.ActivityDetails{
		Summary:   fmt.Sprintf("Inspected %s: %d total components (%d suspicious)", resp.ContainerType, resp.Summary.TotalCount, resp.Summary.SuspiciousCount),
		Params:    params,
		AuthScope: authScope,
		Result:    dotNetContainerActivityResult(resp),
	})
	return resp, nil
}

func dotNetRemoveTargetLabel(req, norm dotnetcontainer.RemoveRequest) string {
	value := norm
	if value.Type == "" {
		value = req
	}
	label := strings.TrimSpace(value.Type) + ":" + strings.TrimSpace(value.ApplicationPath)
	switch {
	case value.Name != "":
		label += ":" + value.Name
	case value.ClassName != "":
		label += ":" + value.ClassName
	case value.RoutePattern != "":
		label += ":" + value.RoutePattern
	case value.URLPattern != "":
		label += ":" + value.URLPattern
	}
	return label
}

func dotNetContainerRemoveParams(req dotnetcontainer.RemoveRequest) map[string]any {
	return map[string]any{
		"action":           "remove",
		"type":             req.Type,
		"application_path": req.ApplicationPath,
		"scope":            req.Scope,
		"name":             req.Name,
		"class_name":       req.ClassName,
		"url_pattern":      req.URLPattern,
		"route_pattern":    req.RoutePattern,
		"force":            req.Force,
	}
}

func dotNetComponentMatchesLocator(component dotnetcontainer.ComponentEntry, req dotnetcontainer.RemoveRequest) bool {
	if component.Type != req.Type || component.ApplicationPath != req.ApplicationPath {
		return false
	}
	if req.Scope != "" && component.Scope != req.Scope {
		return false
	}
	if req.Name != "" {
		name := strings.TrimSpace(req.Name)
		if !strings.EqualFold(component.Name, name) &&
			!strings.EqualFold(component.ClassName, name) &&
			!strings.Contains(strings.ToLower(component.ClassName), strings.ToLower(name)) {
			return false
		}
	}
	if req.ClassName != "" {
		classNeedle := strings.ToLower(strings.TrimSpace(req.ClassName))
		if !strings.Contains(strings.ToLower(component.ClassName), classNeedle) {
			return false
		}
	}
	if req.URLPattern != "" && !strings.EqualFold(component.URLPattern, strings.TrimSpace(req.URLPattern)) {
		return false
	}
	if req.RoutePattern != "" && !strings.EqualFold(
		dotnetcontainer.NormalizeRouteLocator(component.RoutePattern),
		dotnetcontainer.NormalizeRouteLocator(req.RoutePattern),
	) {
		return false
	}
	return true
}

func findDotNetComponent(components []dotnetcontainer.ComponentEntry, req dotnetcontainer.RemoveRequest) (dotnetcontainer.ComponentEntry, bool) {
	for _, component := range components {
		if dotNetComponentMatchesLocator(component, req) {
			return component, true
		}
	}
	return dotnetcontainer.ComponentEntry{}, false
}

func dotNetContainerLayerAvailable(layers []string, pluginID string) bool {
	expected := strings.TrimPrefix(pluginID, dotnetcontainer.PluginID+".")
	return slices.Contains(layers, expected)
}

func (s *Service) RemoveDotNetComponent(ctx context.Context, actor Actor, siteID string, req dotnetcontainer.RemoveRequest) (*dotnetcontainer.SnapshotResponse, error) {
	authScope := s.buildActivityAuthScope(ctx, actor, siteID, ScopeContainerManage, nil)
	norm, normErr := dotnetcontainer.NormalizeRemoveRequest(req)
	targetLabel := dotNetRemoveTargetLabel(req, norm)
	params := dotNetContainerRemoveParams(norm)
	if normErr != nil {
		params = dotNetContainerRemoveParams(req)
		s.recordDotNetContainerHistory(siteID, "remove", targetLabel, nil, normErr)
		s.logDotNetContainerActivity(ctx, actor, "dotnet.container.remove", siteID, targetLabel, "deny", normErr, ".NET container component removal rejected due to invalid input", params, authScope)
		return nil, normErr
	}

	if guardErr := s.guardDotNetContainerRuntime(
		ctx,
		actor,
		siteID,
		"dotnet.container.remove",
		targetLabel,
		params,
		authScope,
	); guardErr != nil {
		return nil, guardErr
	}

	call, err := s.newRemotePluginClient(ctx, siteID, max(s.fileTimeout, 45*time.Second))
	if err != nil {
		s.recordDotNetContainerHistory(siteID, "remove", targetLabel, nil, err)
		s.logDotNetContainerActivity(ctx, actor, "dotnet.container.remove", siteID, targetLabel, "allow", err, ".NET container component removal failed to prepare site session", params, authScope)
		return nil, err
	}
	defer call.cancel()
	reqCtx, site, keys, pc := call.ctx, call.site, call.keys, call.sess

	if !strings.EqualFold(site.Runtime, "dotnet") {
		runtimeErr := &dotnetcontainer.Error{
			Code:    "unsupported_runtime",
			Message: fmt.Sprintf("dotnet.container is only available for dotnet sites (got %q)", site.Runtime),
		}
		s.recordDotNetContainerHistory(site.ID, "remove", targetLabel, nil, runtimeErr)
		s.logDotNetContainerActivity(ctx, actor, "dotnet.container.remove", site.ID, targetLabel, "deny", runtimeErr, ".NET container component removal rejected for non-.NET runtime", params, authScope)
		return nil, runtimeErr
	}

	probed, fromCache, err := s.resolveDotNetContainerProbe(reqCtx, site, keys, pc, "")
	if err != nil {
		s.recordDotNetContainerHistory(site.ID, "remove", targetLabel, nil, err)
		s.logDotNetContainerActivity(ctx, actor, "dotnet.container.remove", site.ID, targetLabel, "allow", err, ".NET container component removal probe failed", params, authScope)
		return nil, err
	}

	inspectRequest := dotnetcontainer.InspectRequest{
		ApplicationPath: norm.ApplicationPath,
	}
	_, owningPluginID := dotnetcontainer.OwningPluginForComponentType(norm.Type, probed.containerType)
	var layerSnapshots map[string]*dotnetcontainer.SnapshotResponse
	if fromCache {
		needReprobe := dotnetcontainer.ValidateComponentForContainer(norm.Type, probed.containerType) != nil ||
			owningPluginID == "" ||
			!dotNetContainerLayerAvailable(probed.layers, owningPluginID)
		if !needReprobe {
			layerSnapshots, err = s.inspectDotNetContainerLayerSnapshots(reqCtx, site, keys, pc, probed, inspectRequest)
			needReprobe = err != nil
		}
		if needReprobe {
			s.clearDotNetContainerProbe(site.ID)
			probed, err = s.probeDotNetContainer(reqCtx, site, keys, pc)
			if err != nil {
				s.recordDotNetContainerHistory(site.ID, "remove", targetLabel, nil, err)
				s.logDotNetContainerActivity(ctx, actor, "dotnet.container.remove", site.ID, targetLabel, "allow", err, ".NET container component removal probe failed", params, authScope)
				return nil, err
			}
			_, owningPluginID = dotnetcontainer.OwningPluginForComponentType(norm.Type, probed.containerType)
			layerSnapshots = nil
		}
	}

	if err := dotnetcontainer.ValidateComponentForContainer(norm.Type, probed.containerType); err != nil {
		s.recordDotNetContainerHistory(site.ID, "remove", targetLabel, nil, err)
		s.logDotNetContainerActivity(ctx, actor, "dotnet.container.remove", site.ID, targetLabel, "allow", err, ".NET container component type is not supported by the detected host", params, authScope)
		return nil, err
	}
	if layerSnapshots == nil {
		layerSnapshots, err = s.inspectDotNetContainerLayerSnapshots(reqCtx, site, keys, pc, probed, inspectRequest)
		if err != nil {
			s.clearDotNetContainerProbe(site.ID)
			s.recordDotNetContainerHistory(site.ID, "remove", targetLabel, nil, err)
			s.logDotNetContainerActivity(ctx, actor, "dotnet.container.remove", site.ID, targetLabel, "allow", err, ".NET container component removal failed to inspect current components", params, authScope)
			return nil, err
		}
	}
	current, err := mergeDotNetContainerLayerSnapshots(probed, layerSnapshots, inspectRequest)
	if err != nil {
		s.recordDotNetContainerHistory(site.ID, "remove", targetLabel, nil, err)
		s.logDotNetContainerActivity(ctx, actor, "dotnet.container.remove", site.ID, targetLabel, "allow", err, ".NET container component removal failed to aggregate current components", params, authScope)
		return nil, err
	}
	if _, found := findDotNetComponent(current.Components, norm); !found {
		notFoundErr := &dotnetcontainer.Error{
			Code:          "component_not_found",
			Message:       fmt.Sprintf("No live %s component matched the supplied locator", norm.Type),
			RollbackGuide: dotnetcontainer.DefaultRollbackGuide,
		}
		s.recordDotNetContainerHistory(site.ID, "remove", targetLabel, nil, notFoundErr)
		s.logDotNetContainerActivity(ctx, actor, "dotnet.container.remove", site.ID, targetLabel, "allow", notFoundErr, ".NET container component removal did not find the target component", params, authScope)
		return nil, notFoundErr
	}

	if owningPluginID == "" {
		ownershipErr := &dotnetcontainer.Error{
			Code:          "unsupported_operation",
			Message:       fmt.Sprintf("No plugin layer owns component type %q", norm.Type),
			RollbackGuide: dotnetcontainer.DefaultRollbackGuide,
		}
		s.recordDotNetContainerHistory(site.ID, "remove", targetLabel, nil, ownershipErr)
		s.logDotNetContainerActivity(ctx, actor, "dotnet.container.remove", site.ID, targetLabel, "allow", ownershipErr, ".NET container component removal found no owning layer", params, authScope)
		return nil, ownershipErr
	}
	if !dotNetContainerLayerAvailable(probed.layers, owningPluginID) {
		layerErr := &dotnetcontainer.Error{
			Code:          "unsupported_operation",
			Message:       fmt.Sprintf("Required layer %q is not active in the detected host", owningPluginID),
			RollbackGuide: dotnetcontainer.DefaultRollbackGuide,
		}
		s.recordDotNetContainerHistory(site.ID, "remove", targetLabel, nil, layerErr)
		s.logDotNetContainerActivity(ctx, actor, "dotnet.container.remove", site.ID, targetLabel, "allow", layerErr, ".NET container component removal layer is unavailable", params, authScope)
		return nil, layerErr
	}

	target, err := s.resolveSiteTargetProfile(reqCtx, site, pc)
	if err != nil {
		s.recordDotNetContainerHistory(site.ID, "remove", targetLabel, nil, err)
		s.logDotNetContainerActivity(ctx, actor, "dotnet.container.remove", site.ID, targetLabel, "allow", err, ".NET container component removal failed to resolve target profile", params, authScope)
		return nil, err
	}
	resolvedLayer, err := assets.ResolvePluginArtifact(owningPluginID, target)
	if err != nil {
		s.recordDotNetContainerHistory(site.ID, "remove", targetLabel, nil, err)
		s.logDotNetContainerActivity(ctx, actor, "dotnet.container.remove", site.ID, targetLabel, "allow", err, ".NET container component removal failed to resolve the owning layer artifact", params, authScope)
		return nil, err
	}
	payload, entry, err := s.resolveDotNetContainerPayload(site, keys, owningPluginID, resolvedLayer.Spec.VariantID)
	if err != nil {
		s.recordDotNetContainerHistory(site.ID, "remove", targetLabel, nil, err)
		s.logDotNetContainerActivity(ctx, actor, "dotnet.container.remove", site.ID, targetLabel, "allow", err, ".NET container component removal failed to resolve the owning layer artifact", params, authScope)
		return nil, err
	}
	client := dotnetcontainer.NewLayerClient(pc, owningPluginID, payload, entry, true)
	removedResp, err := client.Remove(reqCtx, norm)
	if err != nil {
		if !isDotNetContainerBusinessError(err) {
			s.clearDotNetContainerProbe(site.ID)
		}
		s.recordDotNetContainerHistory(site.ID, "remove", targetLabel, nil, err)
		s.logDotNetContainerActivity(ctx, actor, "dotnet.container.remove", site.ID, targetLabel, "allow", err, ".NET container component removal failed", params, authScope)
		return nil, err
	}

	layerSnapshots[owningPluginID] = removedResp
	merged, mergeErr := mergeDotNetContainerLayerSnapshots(probed, layerSnapshots, inspectRequest)
	if mergeErr != nil {
		reaggregateErr := &dotnetcontainer.Error{
			Code:          "reaggregate_failed",
			Message:       fmt.Sprintf("The %s component was changed, but the refreshed container snapshot could not be built: %v", norm.Type, mergeErr),
			RollbackGuide: dotnetcontainer.DefaultRollbackGuide,
		}
		s.recordDotNetContainerHistory(site.ID, "remove", targetLabel, nil, reaggregateErr)
		s.logDotNetContainerActivity(ctx, actor, "dotnet.container.remove", site.ID, targetLabel, "allow", reaggregateErr, ".NET container component changed but snapshot refresh failed", params, authScope)
		return nil, reaggregateErr
	}
	resp := merged
	resp.Removed = removedResp.Removed
	s.recordDotNetContainerHistory(site.ID, "remove", targetLabel, resp, nil)
	result := dotNetContainerActivityResult(resp)
	result["removed"] = resp.Removed
	s.logActivityWithDetails(ctx, actor, "dotnet.container.remove", site.ID, targetLabel, "allow", "ok", &store.ActivityDetails{
		Summary:   fmt.Sprintf("Removed %s component %s from %s", norm.Type, targetLabel, site.Name),
		Params:    params,
		AuthScope: authScope,
		Result:    result,
	})
	return resp, nil
}
