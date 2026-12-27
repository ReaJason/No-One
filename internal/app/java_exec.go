package app

import (
	"context"

	"noone/internal/app/hostdeps"
	appjava "noone/internal/app/java"
	"noone/internal/comm/envelope"
	"noone/internal/comm/session"
	"noone/internal/store"
)

type JavaExecEnvelope = appjava.JavaExecEnvelope
type JavaExecProbeData = appjava.JavaExecProbeData
type JavaBytecodeRunInput = appjava.JavaBytecodeRunInput
type JavaBytecodeRunData = appjava.JavaBytecodeRunData
type JavaSnippetDiagnosticInfo = appjava.JavaSnippetDiagnosticInfo
type JavaSnippetClassMeta = appjava.JavaSnippetClassMeta
type JavaSnippetCompileInput = appjava.JavaSnippetCompileInput
type JavaSnippetCompileData = appjava.JavaSnippetCompileData
type JavaSnippetRunInput = appjava.JavaSnippetRunInput
type JavaSnippetRunData = appjava.JavaSnippetRunData

func (s *Service) requireJavaSite(ctx context.Context, siteID string) (*store.Site, error) {
	return s.javaExec.RequireJavaSite(ctx, siteID)
}

func (s *Service) GetJavaExecArtifact(ctx context.Context, siteID, artifactID, className string) (filename, contentType string, data []byte, err error) {
	return s.javaExec.GetJavaExecArtifact(ctx, siteID, artifactID, className)
}

func (s *Service) lookupJavaExecArtifact(siteID, artifactID string) (*appjava.CachedArtifact, bool) {
	return s.javaExec.LookupArtifact(siteID, artifactID)
}

func (s *Service) cleanupSiteJavaExecArtifacts(siteID string) {
	if s.javaExec != nil {
		s.javaExec.CleanupSiteArtifacts(siteID)
	}
}

func (s *Service) persistJavaExecHistory(siteID string, env *JavaExecEnvelope, reqObj any) {
	s.javaExec.PersistJavaExecHistory(siteID, env, reqObj)
}

func (s *Service) recordMirroredBytecodeExecHistory(siteID string, actor Actor, pluginVer, runID string, args map[string]string, out *ExecSitePluginResponse, opErr error) {
	var mirrored *appjava.MirroredBytecodeResult
	if out != nil {
		mirrored = &appjava.MirroredBytecodeResult{
			Result:     out.Result,
			CacheHit:   out.CacheHit,
			DurationMS: out.DurationMS,
			Logs:       out.Logs,
		}
	}
	s.javaExec.RecordMirroredBytecodeExecHistory(siteID, actor, pluginVer, runID, args, mirrored, opErr)
}

func (s *Service) ListJavaExecHistory(ctx context.Context, siteID string, q store.JavaExecHistoryQuery) ([]store.JavaExecHistoryEntry, error) {
	return s.javaExec.ListJavaExecHistory(ctx, siteID, q)
}

func (s *Service) ProbeJavaCodeExec(ctx context.Context, actor Actor, siteID, stagingPath string) (*JavaExecEnvelope, error) {
	return s.javaExec.ProbeJavaCodeExec(ctx, actor, siteID, stagingPath)
}

func (s *Service) RunJavaBytecode(ctx context.Context, actor Actor, siteID string, in JavaBytecodeRunInput) (*JavaExecEnvelope, error) {
	return s.javaExec.RunJavaBytecode(ctx, actor, siteID, in)
}

func (s *Service) CompileJavaSnippet(ctx context.Context, actor Actor, siteID string, in JavaSnippetCompileInput) (*JavaExecEnvelope, error) {
	return s.javaExec.CompileJavaSnippet(ctx, actor, siteID, in)
}

func (s *Service) RunJavaSnippet(ctx context.Context, actor Actor, siteID string, in JavaSnippetRunInput) (*JavaExecEnvelope, error) {
	return s.javaExec.RunJavaSnippet(ctx, actor, siteID, in)
}

func ntlvStringMap(raw map[string]any) map[string]string {
	return appjava.NTLVStringMap(raw)
}

func boolFlag(b bool) string {
	return appjava.BoolFlag(b)
}

func firstNonEmpty(vals ...string) string {
	return hostdeps.FirstNonEmpty(vals...)
}

func (s *Service) uploadChunkedBytecode(
	ctx context.Context,
	pc session.EndpointSession,
	pluginVer string,
	payload []byte,
	entry string,
	forceInline bool,
	classBytes []byte,
	timeoutMS uint32,
) (string, error) {
	return s.javaExec.UploadChunkedBytecode(ctx, pc, pluginVer, payload, entry, forceInline, classBytes, timeoutMS)
}

func (s *Service) abortChunkedBytecode(
	ctx context.Context,
	pc session.EndpointSession,
	pluginVer string,
	payload []byte,
	entry string,
	forceInline bool,
	uploadID string,
) {
	s.javaExec.AbortChunkedBytecode(ctx, pc, pluginVer, payload, entry, forceInline, uploadID)
}

func (s *Service) uploadChunkedBytecodeHostLayer(
	ctx context.Context,
	site *store.Site,
	keys envelope.DerivedKeys,
	pc session.EndpointSession,
	pluginVer string,
	classBytes []byte,
	timeoutMS uint32,
) (string, error) {
	return s.javaExec.UploadChunkedBytecodeHostLayer(ctx, site, keys, pc, pluginVer, classBytes, timeoutMS)
}

func (s *Service) abortChunkedBytecodeHostLayer(
	ctx context.Context,
	site *store.Site,
	keys envelope.DerivedKeys,
	pc session.EndpointSession,
	pluginVer string,
	uploadID string,
) {
	s.javaExec.AbortChunkedBytecodeHostLayer(ctx, site, keys, pc, pluginVer, uploadID)
}
