package app

import (
	"context"

	appdotnet "noone/internal/app/dotnet"
	"noone/internal/comm/envelope"
	"noone/internal/comm/handshake"
	"noone/internal/comm/session"
	"noone/internal/store"
)

type DotNetExecEnvelope = appdotnet.DotNetExecEnvelope
type DotNetExecConnectorPrimitives = appdotnet.DotNetExecConnectorPrimitives
type DotNetExecCompilerStatus = appdotnet.DotNetExecCompilerStatus
type DotNetExecStatusData = appdotnet.DotNetExecStatusData
type DotNetAssemblyInspectInput = appdotnet.DotNetAssemblyInspectInput
type DotNetAssemblyInvokeInput = appdotnet.DotNetAssemblyInvokeInput
type DotNetSnippetCompileInput = appdotnet.DotNetSnippetCompileInput
type DotNetSnippetRunInput = appdotnet.DotNetSnippetRunInput
type DotNetSnippetDiagnostic = appdotnet.DotNetSnippetDiagnostic
type DotNetSnippetCompileData = appdotnet.DotNetSnippetCompileData
type DotNetSnippetRunData = appdotnet.DotNetSnippetRunData
type DotNetCompilerManageInput = appdotnet.DotNetCompilerManageInput
type DotNetExecArtifactDownload = appdotnet.DotNetExecArtifactDownload

type dotNetExecCachedArtifact = appdotnet.CachedArtifact

func dotNetExecActorSource(actor Actor, mcpName string) string {
	return appdotnet.DotNetExecActorSource(actor, mcpName)
}

func activityDecisionForExecCode(errCode string) string {
	return appdotnet.ActivityDecisionForExecCode(errCode)
}

func normalizeNTLVByteMap(raw map[string]any) map[string]any {
	return appdotnet.NormalizeNTLVByteMap(raw)
}

func applyDotNetAllowedRootsArg(args map[string]any, allowedRoots []string) {
	appdotnet.ApplyDotNetAllowedRootsArg(args, allowedRoots)
}

func blobChunkCount(sizeBytes int) int {
	return appdotnet.BlobChunkCount(sizeBytes)
}

func ntlvAnyString(v any) string { return appdotnet.NTLVAnyString(v) }
func ntlvAnyBool(v any) bool     { return appdotnet.NTLVAnyBool(v) }
func ntlvAnyInt(v any) int       { return appdotnet.NTLVAnyInt(v) }
func ntlvAnyInt64(v any) int64   { return appdotnet.NTLVAnyInt64(v) }
func ntlvString(m map[string]any, k string) string {
	return appdotnet.NTLVString(m, k)
}
func ntlvMapSlice(v any) []map[string]any { return appdotnet.NTLVMapSlice(v) }

func (s *Service) hasActiveMCPScope(ctx context.Context, siteID, scope string) bool {
	return s.dotNetExec.HasActiveMCPScope(ctx, siteID, scope)
}

func (s *Service) logDotNetExecDeny(ctx context.Context, actor Actor, actName, siteID, target string, authScope *store.ActivityAuthScope, summary string, err error) {
	s.dotNetExec.LogDeny(ctx, actor, actName, siteID, target, authScope, summary, err)
}

func (s *Service) ensureDotNetSite(ctx context.Context, siteID string) (*store.Site, error) {
	return s.dotNetExec.EnsureSite(ctx, siteID)
}

func (s *Service) resetDotNetSiteRuntimeOnHostOrBootChange(siteID, hostID, bootInstanceID string) {
	s.dotNetExec.ResetSiteRuntimeOnHostOrBootChange(siteID, hostID, bootInstanceID)
}

func (s *Service) observeDotNetSiteCaps(siteID string, caps *handshake.EndpointCapabilities) {
	s.dotNetExec.ObserveSiteCaps(siteID, caps)
}

func (s *Service) cleanupSiteDotNetExecState(siteID string) {
	s.dotNetExec.CleanupSite(siteID)
}

func (s *Service) unpinDotNetExecPluginBeforeUnload(ctx context.Context, pc session.EndpointSession, pid string) {
	s.dotNetExec.UnpinPluginBeforeUnload(ctx, pc, pid)
}

func (s *Service) resetDotNetExecStateOnUnload(siteID, pid string) {
	s.dotNetExec.ResetStateOnUnload(siteID, pid)
}

func (s *Service) setDotNetPluginPinned(ctx context.Context, siteID string, pc session.EndpointSession, caps *handshake.EndpointCapabilities, pluginID string, pinned bool) {
	s.dotNetExec.SetPluginPinned(ctx, siteID, pc, caps, pluginID, pinned)
}

func (s *Service) invokeDotNetExecPlugin(
	ctx context.Context,
	site *store.Site,
	keys envelope.DerivedKeys,
	pc session.EndpointSession,
	pluginID string,
	args map[string]any,
	timeoutMS uint32,
) (*session.PluginExecResponse, *handshake.EndpointCapabilities, error) {
	return s.dotNetExec.InvokePlugin(ctx, site, keys, pc, pluginID, args, timeoutMS)
}

func (s *Service) stageOptionalDotNetNativeBlob(
	ctx context.Context,
	pc session.EndpointSession,
	trace *pluginRunTrace,
	args map[string]any,
	inlineKey, blobIDKey string,
	data []byte,
) error {
	var rawTrace *PluginRunTraceAlias
	if trace != nil {
		rawTrace = trace.PluginRunTrace
	}
	return s.dotNetExec.StageOptionalNativeBlob(ctx, pc, rawTrace, args, inlineKey, blobIDKey, data)
}

func (s *Service) persistDotNetNativeHistory(ctx context.Context, siteID string, env *DotNetNativeEnvelope, reqSummary map[string]any) {
	if env == nil {
		return
	}
	generic := &DotNetExecEnvelope{
		Panel:         env.Panel,
		Action:        env.Action,
		Source:        env.Source,
		PluginID:      env.PluginID,
		LayerID:       env.LayerID,
		PluginVer:     env.PluginVer,
		RunID:         env.RunID,
		HostID:        env.HostID,
		Status:        env.Status,
		TargetSummary: env.TargetSummary,
		CacheHit:      env.CacheHit,
		DurationMS:    env.DurationMS,
		Truncated:     env.Truncated,
		ErrorCode:     env.ErrorCode,
		ErrorMessage:  env.ErrorMessage,
		Data:          env.Data,
		Logs:          env.Logs,
	}
	s.dotNetExec.PersistExecHistory(ctx, siteID, generic, reqSummary)
	env.EntryID = generic.EntryID
}

func (s *Service) persistDotNetExecHistory(ctx context.Context, siteID string, env *DotNetExecEnvelope, reqSummary any) {
	s.dotNetExec.PersistExecHistory(ctx, siteID, env, reqSummary)
}

func (s *Service) lookupDotNetExecArtifact(siteID, artifactID string) (*dotNetExecCachedArtifact, error) {
	return s.dotNetExec.LookupArtifact(siteID, artifactID)
}

func (s *Service) GetDotNetExecArtifact(ctx context.Context, actor Actor, siteID, artifactID string) (*DotNetExecArtifactDownload, error) {
	return s.dotNetExec.GetDotNetExecArtifact(ctx, actor, siteID, artifactID)
}

func (s *Service) ListDotNetExecHistory(ctx context.Context, actor Actor, siteID string, q store.DotNetExecHistoryQuery) ([]store.DotNetExecHistoryEntry, error) {
	return s.dotNetExec.ListDotNetExecHistory(ctx, actor, siteID, q)
}

func (s *Service) GetDotNetExecStatus(ctx context.Context, actor Actor, siteID string) (*DotNetExecStatusData, error) {
	return s.dotNetExec.GetDotNetExecStatus(ctx, actor, siteID)
}

func (s *Service) ProbeDotNetExecLiveStatus(ctx context.Context, actor Actor, siteID string, includeSnapshot bool) (*DotNetExecStatusData, error) {
	return s.dotNetExec.ProbeDotNetExecLiveStatus(ctx, actor, siteID, includeSnapshot)
}

func (s *Service) GetDotNetExecStatusWithOptions(ctx context.Context, actor Actor, siteID string, includeSnapshot bool) (*DotNetExecStatusData, error) {
	return s.dotNetExec.GetDotNetExecStatusWithOptions(ctx, actor, siteID, includeSnapshot)
}

func (s *Service) InspectDotNetAssembly(ctx context.Context, actor Actor, siteID string, in DotNetAssemblyInspectInput) (*DotNetExecEnvelope, error) {
	return s.dotNetExec.InspectDotNetAssembly(ctx, actor, siteID, in)
}

func (s *Service) InvokeDotNetAssembly(ctx context.Context, actor Actor, siteID string, in DotNetAssemblyInvokeInput) (*DotNetExecEnvelope, error) {
	return s.dotNetExec.InvokeDotNetAssembly(ctx, actor, siteID, in)
}

func (s *Service) CompileDotNetSnippet(ctx context.Context, actor Actor, siteID string, in DotNetSnippetCompileInput) (*DotNetExecEnvelope, error) {
	return s.dotNetExec.CompileDotNetSnippet(ctx, actor, siteID, in)
}

func (s *Service) RunDotNetSnippet(ctx context.Context, actor Actor, siteID string, in DotNetSnippetRunInput) (*DotNetExecEnvelope, error) {
	return s.dotNetExec.RunDotNetSnippet(ctx, actor, siteID, in)
}

func (s *Service) ManageDotNetCompiler(ctx context.Context, actor Actor, siteID string, in DotNetCompilerManageInput) (*DotNetExecEnvelope, error) {
	return s.dotNetExec.ManageDotNetCompiler(ctx, actor, siteID, in)
}
