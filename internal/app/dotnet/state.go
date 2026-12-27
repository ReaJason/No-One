package dotnet

import (
	"context"
	"slices"
	"strings"
	"time"

	"noone/internal/app/hostdeps"
	"noone/internal/comm/handshake"
	"noone/internal/comm/session"
	"noone/internal/dotnetexec"
	"noone/internal/store"
)

type siteRuntime struct {
	hostID             string
	bootInstanceID     string
	runtimeTier        string
	hostTrack          string
	hostCtxKnown       bool
	hostCtx            bool
	blobStage          bool
	pluginPin          bool
	roslynInstalled    bool
	pinnedPlugins      map[string]bool
	loadedBundles      map[string]bool
	activeAssemblies   int
	activeInteropHndls int
	activeInteropLease int
}

func (s *Service) getOrCreateRuntimeLocked(siteID string) *siteRuntime {
	if s.runtimes == nil {
		s.runtimes = make(map[string]*siteRuntime)
	}
	rt := s.runtimes[siteID]
	if rt == nil {
		rt = &siteRuntime{
			pinnedPlugins: make(map[string]bool),
			loadedBundles: make(map[string]bool),
		}
		s.runtimes[siteID] = rt
	}
	return rt
}

func (s *Service) resetRuntimeStateLocked(siteID string, rt *siteRuntime) {
	rt.roslynInstalled = false
	rt.pinnedPlugins = make(map[string]bool)
	rt.loadedBundles = make(map[string]bool)
	rt.activeAssemblies = 0
	rt.activeInteropHndls = 0
	rt.activeInteropLease = 0
	if s.artifacts != nil {
		delete(s.artifacts, siteID)
	}
}

func (s *Service) ResetSiteRuntimeOnHostOrBootChange(siteID, hostID, bootInstanceID string) {
	hostID = strings.TrimSpace(hostID)
	bootInstanceID = strings.TrimSpace(bootInstanceID)
	if hostID == "" && bootInstanceID == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	rt := s.getOrCreateRuntimeLocked(siteID)
	hostChanged := hostID != "" && rt.hostID != "" && rt.hostID != hostID
	bootChanged := bootInstanceID != "" && rt.bootInstanceID != "" && rt.bootInstanceID != bootInstanceID
	if hostChanged || bootChanged {
		s.resetRuntimeStateLocked(siteID, rt)
		if bootChanged && hostID == "" {
			rt.hostID = ""
		}
	}
	if hostID != "" {
		rt.hostID = hostID
	}
	if bootInstanceID != "" {
		rt.bootInstanceID = bootInstanceID
	}
}

func dotNetRuntimeTierName(tier uint8) string {
	switch tier {
	case handshake.RuntimeTierNet35:
		return "net35"
	case handshake.RuntimeTierNet45:
		return "net45"
	case handshake.RuntimeTierNet8:
		return "net8"
	default:
		return ""
	}
}

func applyDotNetCapsToRuntimeCopy(rtCopy *siteRuntime, caps *handshake.EndpointCapabilities) {
	if rtCopy == nil || caps == nil {
		return
	}
	if rtCopy.hostID == "" && caps.Capabilities.HostID != "" {
		rtCopy.hostID = caps.Capabilities.HostID
	}
	if rtCopy.bootInstanceID == "" && caps.BootInstanceID != "" {
		rtCopy.bootInstanceID = caps.BootInstanceID
	}
	if rtCopy.runtimeTier == "" {
		if tierName := dotNetRuntimeTierName(caps.Capabilities.RuntimeTier); tierName != "" {
			rtCopy.runtimeTier = tierName
		}
	}
	if rtCopy.hostTrack == "" && caps.Capabilities.HostTrack != "" {
		rtCopy.hostTrack = caps.Capabilities.HostTrack
	}
	rtCopy.hostCtxKnown = true
	rtCopy.hostCtx = caps.Capabilities.HostCtx
	rtCopy.blobStage = caps.Capabilities.BlobStage
	rtCopy.pluginPin = caps.Capabilities.PluginPin
}

func (s *Service) DefaultCompilerEngine(siteID string, caps *handshake.EndpointCapabilities) string {
	if caps != nil && dotNetRuntimeTierName(caps.Capabilities.RuntimeTier) == "net8" {
		return "roslyn"
	}
	s.mu.Lock()
	var tier string
	if rt := s.runtimes[siteID]; rt != nil {
		tier = rt.runtimeTier
	}
	s.mu.Unlock()
	if strings.EqualFold(tier, "net8") {
		return "roslyn"
	}
	return "codedom"
}

func (s *Service) ObserveSiteCaps(siteID string, caps *handshake.EndpointCapabilities) {
	if caps == nil {
		return
	}
	s.ResetSiteRuntimeOnHostOrBootChange(siteID, caps.Capabilities.HostID, caps.BootInstanceID)
	s.mu.Lock()
	defer s.mu.Unlock()
	rt := s.getOrCreateRuntimeLocked(siteID)
	if caps.Capabilities.HostID != "" {
		rt.hostID = caps.Capabilities.HostID
	}
	if caps.BootInstanceID != "" {
		rt.bootInstanceID = caps.BootInstanceID
	}
	if tierName := dotNetRuntimeTierName(caps.Capabilities.RuntimeTier); tierName != "" {
		rt.runtimeTier = tierName
	}
	if caps.Capabilities.HostTrack != "" {
		rt.hostTrack = caps.Capabilities.HostTrack
	}
	rt.hostCtxKnown = true
	rt.hostCtx = caps.Capabilities.HostCtx
	rt.blobStage = caps.Capabilities.BlobStage
	rt.pluginPin = caps.Capabilities.PluginPin
}

func (s *Service) CleanupSite(siteID string) {
	s.mu.Lock()
	if s.runtimes != nil {
		delete(s.runtimes, siteID)
	}
	if s.artifacts != nil {
		delete(s.artifacts, siteID)
	}
	s.mu.Unlock()
}

func (s *Service) UnpinPluginBeforeUnload(ctx context.Context, pc session.EndpointSession, pid string) {
	if pc == nil {
		return
	}
	caps, err := pc.Capabilities(ctx)
	if err != nil || caps == nil || !caps.Capabilities.PluginPin {
		return
	}
	targets := []string{pid}
	if pid == "*" {
		targets = []string{
			dotnetexec.AssemblyPluginID,
			dotnetexec.SnippetPluginID,
			dotnetexec.InteropPluginID,
			dotnetexec.BundlePluginID,
		}
	}
	for _, target := range targets {
		switch target {
		case dotnetexec.AssemblyPluginID, dotnetexec.SnippetPluginID, dotnetexec.InteropPluginID, dotnetexec.BundlePluginID:
			_, _ = pc.PluginPin(ctx, target, false)
		}
	}
}

func (s *Service) ResetStateOnUnload(siteID, pid string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if pid == "*" {
		if s.runtimes != nil {
			if rt := s.runtimes[siteID]; rt != nil {
				rt.roslynInstalled = false
				rt.pinnedPlugins = make(map[string]bool)
				rt.loadedBundles = make(map[string]bool)
				rt.activeAssemblies = 0
				rt.activeInteropHndls = 0
				rt.activeInteropLease = 0
			}
		}
		if s.artifacts != nil {
			delete(s.artifacts, siteID)
		}
		return
	}
	rt := s.runtimes[siteID]
	if rt == nil {
		return
	}
	delete(rt.pinnedPlugins, pid)
	switch pid {
	case dotnetexec.AssemblyPluginID:
		rt.activeAssemblies = 0
	case dotnetexec.SnippetPluginID:
		rt.roslynInstalled = false
		if s.artifacts != nil {
			delete(s.artifacts, siteID)
		}
	case dotnetexec.InteropPluginID:
		rt.activeInteropHndls = 0
		rt.activeInteropLease = 0
	case dotnetexec.BundlePluginID:
		rt.loadedBundles = make(map[string]bool)
	}
}

func (s *Service) SetPluginPinned(ctx context.Context, siteID string, pc session.EndpointSession, caps *handshake.EndpointCapabilities, pluginID string, pinned bool) {
	s.mu.Lock()
	rt := s.getOrCreateRuntimeLocked(siteID)
	prev := rt.pinnedPlugins[pluginID]
	if pinned {
		rt.pinnedPlugins[pluginID] = true
	} else {
		delete(rt.pinnedPlugins, pluginID)
	}
	s.mu.Unlock()

	if pc != nil && caps != nil && caps.Capabilities.PluginPin && prev != pinned {
		_, _ = pc.PluginPin(ctx, pluginID, pinned)
	}
}

func (s *Service) RecordLoadedBundle(siteID, bundleID string) {
	s.mu.Lock()
	rt := s.getOrCreateRuntimeLocked(siteID)
	rt.loadedBundles[bundleID] = true
	s.mu.Unlock()
}

func (s *Service) SyncLoadedBundles(siteID string, bundleIDs []string) bool {
	s.mu.Lock()
	rt := s.getOrCreateRuntimeLocked(siteID)
	rt.loadedBundles = make(map[string]bool, len(bundleIDs))
	for _, bid := range bundleIDs {
		if bid != "" {
			rt.loadedBundles[bid] = true
		}
	}
	hasBundles := len(rt.loadedBundles) > 0
	s.mu.Unlock()
	return hasBundles
}

func (s *Service) RemoveLoadedBundle(siteID, bundleID string) int {
	s.mu.Lock()
	rt := s.getOrCreateRuntimeLocked(siteID)
	if bundleID == "*" {
		rt.loadedBundles = make(map[string]bool)
	} else {
		delete(rt.loadedBundles, bundleID)
	}
	rem := len(rt.loadedBundles)
	s.mu.Unlock()
	return rem
}

func (s *Service) UpdateInteropRuntime(siteID, action string, ok bool, hasExplicitCounts bool, handles, leases int) (pinWanted, changed bool) {
	s.mu.Lock()
	rt := s.getOrCreateRuntimeLocked(siteID)
	switch action {
	case "cleanup":
		if ok {
			rt.activeInteropHndls = 0
			rt.activeInteropLease = 0
		}
	case "load_library", "alloc", "alloc_string":
		if rt.activeInteropHndls == 0 && ok {
			rt.activeInteropHndls = 1
		}
	}
	if hasExplicitCounts {
		rt.activeInteropHndls = handles
		rt.activeInteropLease = leases
	}
	pinWanted = rt.activeInteropHndls > 0 || rt.activeInteropLease > 0
	prev := rt.pinnedPlugins[dotnetexec.InteropPluginID]
	if pinWanted {
		rt.pinnedPlugins[dotnetexec.InteropPluginID] = true
	} else {
		delete(rt.pinnedPlugins, dotnetexec.InteropPluginID)
	}
	s.mu.Unlock()
	return pinWanted, prev != pinWanted
}

func (s *Service) CacheArtifact(siteID, asmName, primaryType string, raw []byte) *CachedArtifact {
	now := time.Now().UTC()
	sha := dotnetexec.SHA256Hex(raw)
	art := &CachedArtifact{
		ID:           randomDotNetToken("dna_"),
		SiteID:       siteID,
		CreatedAt:    now,
		ExpiresAt:    now.Add(dotNetExecArtifactTTL),
		AssemblyName: hostdeps.FirstNonEmpty(asmName, "snippet-assembly"),
		PrimaryType:  primaryType,
		SHA256:       sha,
		Bytes:        append([]byte(nil), raw...),
	}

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
	for id, item := range bucket {
		if item == nil || !item.ExpiresAt.After(now) {
			delete(bucket, id)
		}
	}
	for len(bucket) >= maxDotNetExecArtifactsPerSite {
		var oldestID string
		var oldestTime time.Time
		for id, item := range bucket {
			if oldestID == "" || item.CreatedAt.Before(oldestTime) {
				oldestID = id
				oldestTime = item.CreatedAt
			}
		}
		if oldestID == "" {
			break
		}
		delete(bucket, oldestID)
	}
	bucket[art.ID] = art
	return art
}

func (s *Service) LookupArtifact(siteID, artifactID string) (*CachedArtifact, error) {
	id := strings.TrimSpace(artifactID)
	if id == "" {
		return nil, dotnetexec.NewError("invalid_input", "artifact_id is required")
	}
	now := time.Now().UTC()
	s.mu.Lock()
	defer s.mu.Unlock()
	bucket := s.artifacts[siteID]
	if bucket == nil {
		return nil, dotnetexec.NewError("artifact_not_found", "compiled .NET artifact not found or expired")
	}
	art := bucket[id]
	if art == nil || art.SiteID != siteID || !art.ExpiresAt.After(now) {
		delete(bucket, id)
		return nil, dotnetexec.NewError("artifact_not_found", "compiled .NET artifact not found or expired")
	}
	cp := *art
	cp.Bytes = append([]byte(nil), art.Bytes...)
	return &cp, nil
}

func (s *Service) GetDotNetExecArtifact(ctx context.Context, _ hostdeps.Actor, siteID, artifactID string) (*DotNetExecArtifactDownload, error) {
	if _, err := s.EnsureSite(ctx, siteID); err != nil {
		return nil, err
	}
	art, err := s.LookupArtifact(siteID, artifactID)
	if err != nil {
		return nil, err
	}
	return &DotNetExecArtifactDownload{
		ArtifactID: art.ID,
		Filename:   dotnetexec.SanitizeArtifactFilename(art.AssemblyName),
		SHA256:     art.SHA256,
		Bytes:      art.Bytes,
	}, nil
}

func (s *Service) ListDotNetExecHistory(ctx context.Context, _ hostdeps.Actor, siteID string, q store.DotNetExecHistoryQuery) ([]store.DotNetExecHistoryEntry, error) {
	if _, err := s.EnsureSite(ctx, siteID); err != nil {
		return nil, err
	}
	return s.host.Store().ListDotNetExecHistory(ctx, siteID, q)
}

func (s *Service) snapshotRuntime(siteID string) (siteRuntime, int, []string) {
	s.mu.Lock()
	rt := s.getOrCreateRuntimeLocked(siteID)
	rtCopy := siteRuntime{
		hostID:             rt.hostID,
		bootInstanceID:     rt.bootInstanceID,
		runtimeTier:        rt.runtimeTier,
		hostTrack:          rt.hostTrack,
		hostCtxKnown:       rt.hostCtxKnown,
		hostCtx:            rt.hostCtx,
		blobStage:          rt.blobStage,
		pluginPin:          rt.pluginPin,
		roslynInstalled:    rt.roslynInstalled,
		activeAssemblies:   rt.activeAssemblies,
		activeInteropHndls: rt.activeInteropHndls,
		activeInteropLease: rt.activeInteropLease,
	}
	bundleCount := len(rt.loadedBundles)
	pinned := make([]string, 0, len(rt.pinnedPlugins))
	for pid, ok := range rt.pinnedPlugins {
		if ok {
			pinned = append(pinned, pid)
		}
	}
	s.mu.Unlock()
	slices.Sort(pinned)
	return rtCopy, bundleCount, pinned
}
