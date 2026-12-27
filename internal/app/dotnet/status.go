package dotnet

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"

	"noone/internal/app/hostdeps"
	"noone/internal/assets"
	"noone/internal/comm/handshake"
	"noone/internal/diag"
	"noone/internal/store"
)

func (s *Service) GetDotNetExecStatus(ctx context.Context, actor hostdeps.Actor, siteID string) (*DotNetExecStatusData, error) {
	return s.GetDotNetExecStatusWithOptions(ctx, actor, siteID, true)
}

func (s *Service) ProbeDotNetExecLiveStatus(ctx context.Context, actor hostdeps.Actor, siteID string, includeSnapshot bool) (*DotNetExecStatusData, error) {
	if _, err := s.EnsureSite(ctx, siteID); err != nil {
		return nil, err
	}
	var (
		liveWarnings []string
		compData     map[string]any
	)
	if _, err := s.InspectDotNetAssembly(ctx, actor, siteID, DotNetAssemblyInspectInput{Action: "list_handles"}); err != nil {
		liveWarnings = append(liveWarnings, "live assembly probe failed: "+err.Error())
	}
	if _, err := s.host.InspectDotNetBundleList(ctx, actor, siteID); err != nil {
		liveWarnings = append(liveWarnings, "live bundle probe failed: "+err.Error())
	}
	if _, err := s.host.InspectDotNetInteropStatus(ctx, actor, siteID); err != nil {
		liveWarnings = append(liveWarnings, "live interop probe failed: "+err.Error())
	}
	if compEnv, err := s.ManageDotNetCompiler(ctx, actor, siteID, DotNetCompilerManageInput{Action: "status"}); err != nil {
		liveWarnings = append(liveWarnings, "live compiler probe failed: "+err.Error())
	} else if compEnv != nil {
		compData, _ = compEnv.Data.(map[string]any)
	}

	out, err := s.GetDotNetExecStatusWithOptions(ctx, actor, siteID, includeSnapshot)
	if err != nil {
		return nil, err
	}
	out.LiveProbed = true
	if compData != nil {
		if ver := NTLVString(compData, "compiler_version"); ver != "" {
			out.Compiler.CompilerVersion = ver
		}
		if cnt := NTLVAnyInt(compData["assembly_count"]); cnt > 0 {
			out.Compiler.AssemblyCount = cnt
		}
		if loaded := NTLVAnyInt64(compData["loaded_bytes"]); loaded > 0 {
			out.Compiler.LoadedBytes = loaded
		}
	}
	if len(liveWarnings) > 0 {
		out.Warnings = append(out.Warnings, liveWarnings...)
	}
	return out, nil
}

func (s *Service) GetDotNetExecStatusWithOptions(ctx context.Context, _ hostdeps.Actor, siteID string, includeSnapshot bool) (*DotNetExecStatusData, error) {
	site, err := s.EnsureSite(ctx, siteID)
	if err != nil {
		return nil, err
	}

	rtCopy, bundleCount, pinned := s.snapshotRuntime(siteID)
	s.fillRuntimeCapsFallback(site, &rtCopy)

	out := &DotNetExecStatusData{
		SiteID:               site.ID,
		Runtime:              site.Runtime,
		RuntimeTier:          hostdeps.FirstNonEmpty(rtCopy.runtimeTier, site.Runtime),
		HostTrack:            rtCopy.hostTrack,
		HostID:               rtCopy.hostID,
		ActiveAssemblies:     rtCopy.activeAssemblies,
		ActiveBundles:        bundleCount,
		ActiveInteropHandles: rtCopy.activeInteropHndls,
		ActiveInteropLeases:  rtCopy.activeInteropLease,
		PinnedPlugins:        pinned,
		ConnectorPrimitives: DotNetExecConnectorPrimitives{
			HostCtx:   rtCopy.hostCtx,
			BlobStage: rtCopy.blobStage,
			PluginPin: rtCopy.pluginPin,
		},
	}

	if !includeSnapshot {
		out.SnapshotOmitted = true
	} else {
		s.enrichStatusFromSnapshot(ctx, site, out)
	}

	isModern := applyDotNetCompilerStatus(out, rtCopy)
	if out.OSName != "" && out.OSArch != "" {
		if _, platID, _, herr := assets.ResolveNativeHelperBinary(out.OSName, out.OSArch, ""); herr == nil {
			out.HelperAvailable = true
			out.HelperPlatformID = platID
		}
	}
	out.Warnings = buildDotNetStatusWarnings(out, rtCopy, isModern)
	return out, nil
}

func (s *Service) fillRuntimeCapsFallback(site *store.Site, rtCopy *siteRuntime) {
	if !rtCopy.hostCtxKnown {
		if sess, ok := s.host.Sessions().GetSession(site.ID); ok && sess != nil {
			if cc, ok := sess.(interface {
				CachedCapabilities() *handshake.EndpointCapabilities
			}); ok {
				if liveCaps := cc.CachedCapabilities(); liveCaps != nil {
					applyDotNetCapsToRuntimeCopy(rtCopy, liveCaps)
				}
			}
		}
	}
	if !rtCopy.hostCtxKnown && site.Capabilities != nil {
		applyDotNetCapsToRuntimeCopy(rtCopy, site.Capabilities)
	}
}

func (s *Service) enrichStatusFromSnapshot(ctx context.Context, site *store.Site, out *DotNetExecStatusData) {
	snapRecord, serr := s.host.Store().GetLatestSnapshot(ctx, site.ID)
	if serr != nil || snapRecord == nil || strings.TrimSpace(snapRecord.BodyJSON) == "" {
		return
	}
	out.SnapshotObservedAt = snapRecord.ReceivedAt
	var snap diag.SysInfoSnapshot
	if jerr := json.Unmarshal([]byte(snapRecord.BodyJSON), &snap); jerr != nil {
		return
	}
	out.RuntimeVersion = hostdeps.FirstNonEmpty(snap.Runtime.LanguageVersion, snap.Runtime.Framework)
	var dn *diag.DotNetDetails
	if snap.Runtime.Details != nil {
		dn = snap.Runtime.Details.DotNet
	}
	if out.RuntimeVersion == "" && dn != nil {
		if dn.FrameworkDesc != nil {
			out.RuntimeVersion = *dn.FrameworkDesc
		}
		if out.RuntimeVersion == "" {
			out.RuntimeVersion = dn.CLRVersion
		}
	}
	if out.RuntimeTier == "" || out.RuntimeTier == site.Runtime {
		if (dn != nil && dn.IsCore) || strings.Contains(strings.ToLower(out.RuntimeVersion), ".net 8") || strings.HasPrefix(strings.TrimSpace(out.RuntimeVersion), "8.") {
			out.RuntimeTier = "net8"
		} else if strings.TrimSpace(out.RuntimeVersion) != "" {
			out.RuntimeTier = "net35"
		}
	}
	if snap.Host.OSName != nil && *snap.Host.OSName != "" {
		out.OSName = *snap.Host.OSName
	} else {
		out.OSName = snap.Host.OSFamily
	}
	pathSep := ""
	if snap.Filesystem != nil {
		pathSep = snap.Filesystem.PathSeparator
	}
	out.OSFamily = assets.NormalizeOSFamily(hostdeps.FirstNonEmpty(snap.Host.OSFamily, out.OSName), pathSep)
	out.OSArch = snap.Host.Arch
	if snap.Runtime.Bitness != nil {
		out.Bits = strconv.Itoa(*snap.Runtime.Bitness)
	}
	if snap.Host.LibcFamily != nil {
		out.LibcFamily = *snap.Host.LibcFamily
	}
	if snap.SecurityContext != nil && snap.SecurityContext.FullyTrusted != nil {
		ft := *snap.SecurityContext.FullyTrusted
		out.FullyTrusted = &ft
	}
	applyDotNetSnapshotDetails(out, dn)
	applyDotNetStagingMount(out, &snap)
}

func applyDotNetSnapshotDetails(out *DotNetExecStatusData, dn *diag.DotNetDetails) {
	if dn == nil {
		return
	}
	if dn.DynamicCodeSupported != nil {
		v := *dn.DynamicCodeSupported
		out.DynamicCodeSupported = &v
	}
	if dn.DynamicCodeCompiled != nil {
		v := *dn.DynamicCodeCompiled
		out.DynamicCodeCompiled = &v
	}
	if dn.CodeDomAvailable != nil {
		v := *dn.CodeDomAvailable
		out.CodeDomAvailable = &v
	}
	if dn.ShadowCopyEnabled != nil {
		v := *dn.ShadowCopyEnabled
		out.ShadowCopyEnabled = &v
	}
}

func applyDotNetStagingMount(out *DotNetExecStatusData, snap *diag.SysInfoSnapshot) {
	if snap.Filesystem != nil && snap.Filesystem.TempDir != nil && *snap.Filesystem.TempDir != "" {
		out.StagingDir = *snap.Filesystem.TempDir
		cleanStagingDir := cleanMountMatchPath(out.StagingDir)
		bestLen := -1
		for _, m := range snap.Filesystem.Mounts {
			if m.NoExec == nil || strings.TrimSpace(m.Path) == "" {
				continue
			}
			cleanMount := cleanMountMatchPath(m.Path)
			if cleanMount == "" {
				continue
			}
			matched := (cleanMount == "/" && strings.HasPrefix(cleanStagingDir, "/")) ||
				cleanStagingDir == cleanMount ||
				strings.HasPrefix(cleanStagingDir, cleanMount+"/")
			if matched && len(cleanMount) > bestLen {
				bestLen = len(cleanMount)
				if *m.NoExec {
					out.StagingNoExec = "true"
				} else {
					out.StagingNoExec = "false"
				}
			}
		}
	} else if snap.Env != nil && snap.Env["TMPDIR"] != "" {
		out.StagingDir = snap.Env["TMPDIR"]
	}
}

func applyDotNetCompilerStatus(out *DotNetExecStatusData, rtCopy siteRuntime) bool {
	packAvail, packPath, packSHA, _, _ := inspectLocalRoslynPack("")
	isModern := strings.HasPrefix(strings.ToLower(out.RuntimeTier), "net8") ||
		strings.Contains(strings.ToLower(out.RuntimeVersion), ".net 8") ||
		strings.Contains(strings.ToLower(out.RuntimeVersion), ".net core") ||
		strings.HasPrefix(strings.TrimSpace(out.RuntimeVersion), "8.")
	if isModern {
		out.Compiler = DotNetExecCompilerStatus{
			Available:     rtCopy.roslynInstalled || packAvail,
			Engine:        "roslyn",
			Installed:     rtCopy.roslynInstalled,
			PackAvailable: packAvail,
			PackPath:      packPath,
			PackSHA256:    packSHA,
		}
		if !rtCopy.roslynInstalled && !packAvail {
			out.Compiler.Reason = "Roslyn pack not found locally; set NOONE_DOTNET_ROSLYN_PACK or place roslyn-net8.zip under ~/.noone/assets/dotnet-code-exec/roslyn-net8/"
		}
		return true
	}
	codedomAvail := true
	if out.CodeDomAvailable != nil {
		codedomAvail = *out.CodeDomAvailable
	}
	out.Compiler = DotNetExecCompilerStatus{
		Available:     codedomAvail,
		Engine:        "codedom",
		Installed:     codedomAvail,
		PackAvailable: packAvail,
		PackPath:      packPath,
		PackSHA256:    packSHA,
	}
	if !codedomAvail {
		out.Compiler.Reason = "CodeDom compiler is unavailable on this .NET Framework target"
	}
	return false
}

func buildDotNetStatusWarnings(out *DotNetExecStatusData, rtCopy siteRuntime, isModern bool) []string {
	var warnings []string
	if rtCopy.hostCtxKnown && !rtCopy.hostCtx {
		warnings = append(warnings, "Legacy connector detected (host_ctx=false); blob_stage, bundle parents, and Roslyn pack install require connector upgrade.")
	}
	if out.DynamicCodeSupported != nil && !*out.DynamicCodeSupported {
		warnings = append(warnings, "Target reports RuntimeFeature.IsDynamicCodeSupported=false; DynamicMethod EmitCalli and dynamic compilation may fail.")
	}
	if out.CodeDomAvailable != nil && !*out.CodeDomAvailable && !isModern {
		warnings = append(warnings, "CodeDom provider unavailable on target.")
	}
	if strings.EqualFold(out.StagingNoExec, "1") || strings.EqualFold(out.StagingNoExec, "true") {
		warnings = append(warnings, "Staging mount reports noexec.")
	}
	return warnings
}
