package dotnetcontainer

import (
	"fmt"
	"slices"
	"sort"
	"strings"
)

func AnalyzeAndSummarize(raw *SnapshotResponse) *SnapshotResponse {
	if raw == nil {
		return &SnapshotResponse{Contexts: []ContextInfo{}, Components: []ComponentEntry{}}
	}
	if raw.Contexts == nil {
		raw.Contexts = []ContextInfo{}
	}
	if raw.Components == nil {
		raw.Components = []ComponentEntry{}
	}
	if raw.ContainerType == "" {
		raw.ContainerType = ContainerUnknown
	}
	sortContexts(raw.Contexts)
	sortComponents(raw.Components)
	deduplicateIDs(raw.Components)

	sum := Summary{
		ContextCount: len(raw.Contexts),
		CountsByType: make(map[string]int),
	}
	for i := range raw.Components {
		comp := &raw.Components[i]
		pathValid := normalizeComponent(comp)
		comp.AnomalyReasons = detectAnomalies(*comp)
		if !pathValid {
			comp.AnomalyReasons = append(comp.AnomalyReasons, "invalid_application_path")
		}
		comp.AnomalyReasons = uniqueStrings(comp.AnomalyReasons)
		comp.Suspicious = len(comp.AnomalyReasons) > 0
		sum.TotalCount++
		sum.CountsByType[comp.Type]++
		incrementTypeCount(&sum, comp.Type)
		if comp.Suspicious {
			sum.SuspiciousCount++
		}
	}
	raw.Summary = sum
	return raw
}

func normalizeComponent(comp *ComponentEntry) bool {
	comp.Type = normalizeToken(comp.Type)
	appPath, err := NormalizeApplicationPath(comp.ApplicationPath)
	pathValid := err == nil
	if !pathValid {
		appPath = "/"
	}
	comp.ApplicationPath = appPath
	if comp.Scope == "" {
		comp.Scope = "application"
	}
	if comp.ID == "" {
		comp.ID = fmt.Sprintf("%s:%s:%s:%s:%s:%s:%d", comp.Type, comp.Scope, comp.ApplicationPath, comp.Name, comp.ClassName, comp.RoutePattern, comp.Order)
	}
	if comp.URLPattern == "" && comp.RoutePattern != "" {
		comp.URLPattern = comp.RoutePattern
	}
	if comp.RoutePattern == "" && comp.URLPattern != "" {
		comp.RoutePattern = comp.URLPattern
	}
	if comp.HTTPMethods == nil {
		comp.HTTPMethods = []string{}
	}
	if comp.RemovalMode == "" {
		comp.RemovalMode = defaultRemovalMode(*comp)
	}
	return pathValid
}

func defaultRemovalMode(comp ComponentEntry) string {
	switch comp.Type {
	case componentMVCController, componentMVCAction, componentStartupFilter:
		return RemovalReadonly
	case componentHTTPModule, componentHTTPHandler, componentHTTPHandlerFactory, componentMVCRoute, componentMVCFilter, componentVirtualPath, componentEndpoint:
		if comp.Declared && !comp.RuntimeRegistered {
			return RemovalReadonly
		}
		return RemovalRemove
	case componentMiddleware:
		if comp.Declared && !comp.RuntimeRegistered {
			return RemovalReadonly
		}
		return RemovalDisable
	default:
		return RemovalReadonly
	}
}

func detectAnomalies(comp ComponentEntry) []string {
	reasons := make([]string, 0, 6)
	unloadedDeclared := comp.Declared && !comp.RuntimeRegistered && !comp.IsDynamic && !comp.AssemblyOnDisk && strings.TrimSpace(comp.AssemblyPath) == ""
	if !comp.AssemblyOnDisk && !unloadedDeclared {
		reasons = append(reasons, "no_assembly_on_disk")
	}
	if strings.TrimSpace(comp.AssemblyPath) == "" && !unloadedDeclared &&
		(comp.AssemblyOnDisk || strings.TrimSpace(comp.AssemblyName) != "") {
		reasons = append(reasons, "missing_code_source")
	}
	if comp.IsDynamic {
		reasons = append(reasons, "dynamic_assembly")
	}
	if !comp.Declared {
		switch comp.Type {
		case componentHTTPModule:
			reasons = append(reasons, "undeclared_runtime_module")
		case componentHTTPHandler, componentHTTPHandlerFactory:
			reasons = append(reasons, "undeclared_runtime_handler")
		case componentMiddleware:
			reasons = append(reasons, "undeclared_runtime_middleware")
		case componentEndpoint:
			reasons = append(reasons, "undeclared_runtime_endpoint")
		}
	}
	if hasWildcardPattern(comp.RoutePattern) || hasWildcardPattern(comp.URLPattern) {
		reasons = append(reasons, "wildcard_route")
	}
	if comp.ActiveEndpoint {
		reasons = append(reasons, "active_connector_component")
	}
	return uniqueStrings(reasons)
}

func hasWildcardPattern(pattern string) bool {
	p := strings.TrimSpace(pattern)
	if p == "" {
		return false
	}
	if p == "*" || p == "/*" || p == "/**" || p == "/{*path}" || strings.Contains(p, "{*") {
		return true
	}
	return strings.HasSuffix(p, "/*") || strings.HasSuffix(p, "/**")
}

func incrementTypeCount(sum *Summary, compType string) {
	switch compType {
	case componentHTTPModule:
		sum.HTTPModuleCount++
	case componentHTTPHandler:
		sum.HTTPHandlerCount++
	case componentHTTPHandlerFactory:
		sum.HTTPHandlerFactoryCount++
	case componentMVCRoute:
		sum.MVCRouteCount++
	case componentMVCController:
		sum.MVCControllerCount++
	case componentMVCAction:
		sum.MVCActionCount++
	case componentMVCFilter:
		sum.MVCFilterCount++
	case componentVirtualPath:
		sum.VirtualPathProviderCount++
	case componentMiddleware:
		sum.MiddlewareCount++
	case componentEndpoint:
		sum.EndpointCount++
	case componentStartupFilter:
		sum.StartupFilterCount++
	}
}

func sortContexts(contexts []ContextInfo) {
	sort.Slice(contexts, func(i, j int) bool {
		return contexts[i].ApplicationPath < contexts[j].ApplicationPath
	})
}

func sortComponents(components []ComponentEntry) {
	sort.Slice(components, func(i, j int) bool {
		a, b := components[i], components[j]
		if a.ApplicationPath != b.ApplicationPath {
			return a.ApplicationPath < b.ApplicationPath
		}
		if rankA, rankB := typeSortRank(a.Type), typeSortRank(b.Type); rankA != rankB {
			return rankA < rankB
		}
		if a.Order != b.Order {
			return a.Order < b.Order
		}
		if a.Name != b.Name {
			return a.Name < b.Name
		}
		return a.ClassName < b.ClassName
	})
}

func typeSortRank(compType string) int {
	order := []string{
		componentHTTPModule,
		componentHTTPHandler,
		componentHTTPHandlerFactory,
		componentVirtualPath,
		componentMiddleware,
		componentEndpoint,
		componentMVCRoute,
		componentMVCFilter,
		componentMVCController,
		componentMVCAction,
		componentStartupFilter,
	}
	index := slices.Index(order, compType)
	if index < 0 {
		return len(order)
	}
	return index
}

func deduplicateIDs(components []ComponentEntry) {
	seen := make(map[string]int, len(components))
	for i := range components {
		id := components[i].ID
		if count := seen[id]; count > 0 {
			components[i].ID = fmt.Sprintf("%s#%d", id, count)
		}
		seen[id]++
	}
}

func MergeSnapshots(primary *SnapshotResponse, extras ...*SnapshotResponse) *SnapshotResponse {
	out := &SnapshotResponse{
		Contexts:   []ContextInfo{},
		Components: []ComponentEntry{},
	}
	contextIndex := map[string]int{}
	componentIndex := map[string]int{}
	appendOne := func(snap *SnapshotResponse, isPrimary bool) {
		if snap == nil {
			return
		}
		if (isPrimary || out.ContainerType == "" || out.ContainerType == ContainerUnknown) && snap.ContainerType != "" {
			out.ContainerType = snap.ContainerType
		}
		if (isPrimary || out.ServerInfo == "") && snap.ServerInfo != "" {
			out.ServerInfo = snap.ServerInfo
		}
		out.DurationMS += snap.DurationMS
		out.Removed = out.Removed || snap.Removed
		for _, ctx := range snap.Contexts {
			ctx.ApplicationPath, _ = NormalizeApplicationPath(ctx.ApplicationPath)
			if index, ok := contextIndex[ctx.ApplicationPath]; ok {
				mergeContext(&out.Contexts[index], ctx)
				continue
			}
			contextIndex[ctx.ApplicationPath] = len(out.Contexts)
			out.Contexts = append(out.Contexts, ctx)
		}
		for _, comp := range snap.Components {
			key := componentMergeKey(comp)
			if index, ok := componentIndex[key]; ok {
				mergeComponent(&out.Components[index], comp)
				continue
			}
			componentIndex[key] = len(out.Components)
			out.Components = append(out.Components, comp)
		}
	}
	appendOne(primary, true)
	for _, extra := range extras {
		appendOne(extra, false)
	}
	return AnalyzeAndSummarize(out)
}

func FilterSnapshot(snapshot *SnapshotResponse, applicationPath, requestedContainerType string) *SnapshotResponse {
	if snapshot == nil {
		return AnalyzeAndSummarize(nil)
	}
	out := *snapshot
	out.Contexts = make([]ContextInfo, 0, len(snapshot.Contexts))
	out.Components = make([]ComponentEntry, 0, len(snapshot.Components))
	requestedContainer := normalizeToken(requestedContainerType)
	actualContainer := normalizeToken(snapshot.ContainerType)
	if requestedContainer != "" && requestedContainer != actualContainer {
		return AnalyzeAndSummarize(&out)
	}
	normalizedPath, err := NormalizeApplicationPath(applicationPath)
	if err != nil {
		return AnalyzeAndSummarize(&out)
	}
	for _, contextInfo := range snapshot.Contexts {
		contextPath, pathErr := NormalizeApplicationPath(contextInfo.ApplicationPath)
		if pathErr != nil || contextPath != normalizedPath {
			continue
		}
		contextInfo.ApplicationPath = contextPath
		out.Contexts = append(out.Contexts, contextInfo)
	}
	for _, component := range snapshot.Components {
		componentPath, pathErr := NormalizeApplicationPath(component.ApplicationPath)
		if pathErr != nil || componentPath != normalizedPath {
			continue
		}
		component.ApplicationPath = componentPath
		out.Components = append(out.Components, component)
	}
	return AnalyzeAndSummarize(&out)
}

func mergeContext(dst *ContextInfo, src ContextInfo) {
	if dst.State == "" {
		dst.State = src.State
	}
	if dst.DisplayName == "" {
		dst.DisplayName = src.DisplayName
	}
	if dst.Framework == "" {
		dst.Framework = src.Framework
	}
	if dst.Version == "" {
		dst.Version = src.Version
	}
	if dst.AppDomain == "" {
		dst.AppDomain = src.AppDomain
	}
	if len(src.Attributes) > 0 {
		if dst.Attributes == nil {
			dst.Attributes = make(map[string]string, len(src.Attributes))
		}
		for key, value := range src.Attributes {
			if _, exists := dst.Attributes[key]; !exists || dst.Attributes[key] == "" {
				dst.Attributes[key] = value
			}
		}
	}
}

func componentMergeKey(comp ComponentEntry) string {
	return fmt.Sprintf("%s|%s|%s|%s|%s|%s|%d", comp.Type, comp.Scope, comp.ApplicationPath, comp.Name, comp.ClassName, comp.RoutePattern, comp.Order)
}

func mergeComponent(dst *ComponentEntry, src ComponentEntry) {
	if dst.AssemblyName == "" {
		dst.AssemblyName = src.AssemblyName
	}
	if dst.AssemblyPath == "" {
		dst.AssemblyPath = src.AssemblyPath
	}
	hadDisk := dst.AssemblyOnDisk
	dst.AssemblyOnDisk = dst.AssemblyOnDisk || src.AssemblyOnDisk
	dst.Declared = dst.Declared || src.Declared
	dst.RuntimeRegistered = dst.RuntimeRegistered || src.RuntimeRegistered
	if !hadDisk && src.AssemblyOnDisk && !src.IsDynamic {
		dst.IsDynamic = false
	} else {
		dst.IsDynamic = dst.IsDynamic || src.IsDynamic
	}
	dst.ActiveEndpoint = dst.ActiveEndpoint || src.ActiveEndpoint
	if dst.URLPattern == "" {
		dst.URLPattern = src.URLPattern
	}
	if dst.RoutePattern == "" {
		dst.RoutePattern = src.RoutePattern
	}
	for _, method := range src.HTTPMethods {
		if !slices.Contains(dst.HTTPMethods, method) {
			dst.HTTPMethods = append(dst.HTTPMethods, method)
		}
	}
	if dst.Name == "" {
		dst.Name = src.Name
	}
	if dst.ClassName == "" {
		dst.ClassName = src.ClassName
	}
	if dst.Scope == "" {
		dst.Scope = src.Scope
	}
	if dst.ApplicationPath == "" {
		dst.ApplicationPath = src.ApplicationPath
	}
	if dst.RemovalMode == "" || dst.RemovalMode == RemovalReadonly {
		if src.RemovalMode != "" && (src.RemovalMode != RemovalReadonly || dst.RemovalMode == "") {
			dst.RemovalMode = src.RemovalMode
		}
	}
}

func uniqueStrings(in []string) []string {
	out := make([]string, 0, len(in))
	for _, item := range in {
		item = strings.TrimSpace(item)
		if item != "" && !slices.Contains(out, item) {
			out = append(out, item)
		}
	}
	return out
}
