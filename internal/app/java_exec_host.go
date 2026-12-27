package app

import (
	"context"

	"noone/internal/app/hostdeps"
	appjava "noone/internal/app/java"
	"noone/internal/comm/envelope"
	"noone/internal/comm/session"
	"noone/internal/store"
)

const memoryJarSentinelPath = appjava.MemoryJarSentinelPath

func allowedRootsFromScope(scope *store.ActivityAuthScope) []string {
	return hostdeps.AllowedRootsFromScope(scope)
}

type JavaJARLoadInput = appjava.JavaJARLoadInput
type JavaJARInspectInput = appjava.JavaJARInspectInput
type JavaJARInvokeInput = appjava.JavaJARInvokeInput
type JavaJARUnloadInput = appjava.JavaJARUnloadInput
type JavaJNARuntimeInput = appjava.JavaJNARuntimeInput
type JavaJNAArgSpec = appjava.JavaJNAArgSpec
type JavaJNAOutParam = appjava.JavaJNAOutParam
type JavaJNACallOnceData = appjava.JavaJNACallOnceData
type JavaJNANativeInput = appjava.JavaJNANativeInput
type JavaNativeProbeInput = appjava.JavaNativeProbeInput
type JavaNativeShellcodeInput = appjava.JavaNativeShellcodeInput
type JavaNativePEInput = appjava.JavaNativePEInput
type JavaNativeBOFInput = appjava.JavaNativeBOFInput

func (s *Service) resolveCodeExecLayerPayload(site *store.Site, keys envelope.DerivedKeys, layerID string) ([]byte, error) {
	return s.javaExec.ResolveCodeExecLayerPayload(site, keys, layerID)
}

func (s *Service) invokeJavaExecHost(
	ctx context.Context,
	site *store.Site,
	keys envelope.DerivedKeys,
	pc session.EndpointSession,
	args map[string]any,
	timeoutMS uint32,
) (*session.PluginExecResponse, error) {
	return s.javaExec.InvokeJavaExecHost(ctx, site, keys, pc, args, timeoutMS)
}

func (s *Service) invokeJavaExecHostLayer(
	ctx context.Context,
	site *store.Site,
	keys envelope.DerivedKeys,
	pc session.EndpointSession,
	layerID string,
	layerVer string,
	layerArgs map[string]any,
	timeoutMS uint32,
) (*session.PluginExecResponse, error) {
	return s.javaExec.InvokeJavaExecHostLayer(ctx, site, keys, pc, layerID, layerVer, layerArgs, timeoutMS)
}

func (s *Service) notifyJavaExecConsumerUnloaded(ctx context.Context, site *store.Site, keys envelope.DerivedKeys, pc session.EndpointSession, consumerID string) {
	s.javaExec.NotifyConsumerUnloaded(ctx, site, keys, pc, consumerID)
}

func (s *Service) lookupLoadedJarSHA(siteID, jarID string) string {
	return (&serviceHostAdapter{svc: s}).LookupLoadedJarSHA(siteID, jarID)
}

func (s *Service) lookupLoadedJarBytes(siteID, jarID string) ([]byte, string) {
	return (&serviceHostAdapter{svc: s}).LookupLoadedJarBytes(siteID, jarID)
}

func (s *Service) checkCachedDiskJarAllowedRoots(siteID, jarID string, allowedRoots []string) error {
	return s.javaExec.CheckCachedDiskJarAllowedRoots(siteID, jarID, allowedRoots)
}

func (s *Service) isKnownAllowedJarHandle(siteID, jarID string, allowedRoots []string) bool {
	return s.javaExec.IsKnownAllowedJarHandle(siteID, jarID, allowedRoots)
}

func (s *Service) lookupParentJarSHAFromHost(
	ctx context.Context,
	site *store.Site,
	keys envelope.DerivedKeys,
	pc session.EndpointSession,
	jarID string,
	allowedRoots []string,
) (string, error) {
	return s.javaExec.LookupParentJarSHAFromHost(ctx, site, keys, pc, jarID, allowedRoots)
}

func (s *Service) fetchOrLookupLoadedJarForCompile(
	ctx context.Context,
	site *store.Site,
	keys envelope.DerivedKeys,
	pc session.EndpointSession,
	jarID string,
	allowedRoots []string,
) ([]byte, string, error) {
	return s.javaExec.FetchOrLookupLoadedJarForCompile(ctx, site, keys, pc, jarID, allowedRoots)
}

func (s *Service) LoadJavaJAR(ctx context.Context, actor Actor, siteID string, in JavaJARLoadInput) (*JavaExecEnvelope, error) {
	return s.javaExec.LoadJavaJAR(ctx, actor, siteID, in)
}

func (s *Service) InspectJavaJAR(ctx context.Context, actor Actor, siteID string, in JavaJARInspectInput) (*JavaExecEnvelope, error) {
	return s.javaExec.InspectJavaJAR(ctx, actor, siteID, in)
}

func (s *Service) InvokeJavaJAR(ctx context.Context, actor Actor, siteID string, in JavaJARInvokeInput) (*JavaExecEnvelope, error) {
	return s.javaExec.InvokeJavaJAR(ctx, actor, siteID, in)
}

func (s *Service) UnloadJavaJAR(ctx context.Context, actor Actor, siteID string, in JavaJARUnloadInput) (*JavaExecEnvelope, error) {
	return s.javaExec.UnloadJavaJAR(ctx, actor, siteID, in)
}

func (s *Service) ManageJavaJNATool(ctx context.Context, actor Actor, siteID string, in JavaJNARuntimeInput) (*JavaExecEnvelope, error) {
	return s.javaExec.ManageJavaJNATool(ctx, actor, siteID, in)
}

func (s *Service) InvokeJavaJNANative(ctx context.Context, actor Actor, siteID string, in JavaJNANativeInput) (*JavaExecEnvelope, error) {
	return s.javaExec.InvokeJavaJNANative(ctx, actor, siteID, in)
}

func (s *Service) ProbeNativeLoader(ctx context.Context, actor Actor, siteID string, in JavaNativeProbeInput) (*JavaExecEnvelope, error) {
	return s.javaExec.ProbeNativeLoader(ctx, actor, siteID, in)
}

func (s *Service) ExecuteNativeShellcode(ctx context.Context, actor Actor, siteID string, in JavaNativeShellcodeInput) (*JavaExecEnvelope, error) {
	return s.javaExec.ExecuteNativeShellcode(ctx, actor, siteID, in)
}

func (s *Service) ExecuteNativePE(ctx context.Context, actor Actor, siteID string, in JavaNativePEInput) (*JavaExecEnvelope, error) {
	return s.javaExec.ExecuteNativePE(ctx, actor, siteID, in)
}

func (s *Service) ExecuteNativeBOF(ctx context.Context, actor Actor, siteID string, in JavaNativeBOFInput) (*JavaExecEnvelope, error) {
	return s.javaExec.ExecuteNativeBOF(ctx, actor, siteID, in)
}

func decisionForJavaExecCode(errCode string) string {
	return appjava.DecisionForJavaExecCode(errCode)
}

func applyAllowedRootsArg(args map[string]any, allowedRoots []string) {
	appjava.ApplyAllowedRootsArg(args, allowedRoots)
}

func actorSource(actor Actor, mcpName string) string {
	return appjava.ActorSource(actor, mcpName)
}

func (s *Service) uploadChunkedToHost(
	ctx context.Context,
	site *store.Site,
	keys envelope.DerivedKeys,
	pc session.EndpointSession,
	kind string,
	data []byte,
	timeoutMS uint32,
) (string, error) {
	return s.javaExec.UploadChunkedToHost(ctx, site, keys, pc, kind, data, timeoutMS)
}

func (s *Service) abortHostUpload(ctx context.Context, site *store.Site, keys envelope.DerivedKeys, pc session.EndpointSession, uploadID string) {
	s.javaExec.AbortHostUpload(ctx, site, keys, pc, uploadID)
}

func (s *Service) ensureCachedPluginClientLocked(site *store.Site, keyHash string) *cachedPluginClient {
	return (&serviceHostAdapter{svc: s}).ensurePluginClientLocked(site, keyHash)
}

func toNTLVMap(in map[string]any) map[string]any {
	return appjava.ToNTLVMap(in)
}
