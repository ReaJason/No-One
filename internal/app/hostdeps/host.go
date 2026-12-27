package hostdeps

import (
	"context"
	"time"

	"noone/internal/comm/envelope"
	"noone/internal/comm/session"
	"noone/internal/store"
)

// CoreHost exposes narrow control-plane primitives shared across domain subpackages.
type CoreHost interface {
	Store() *store.Store
	Sessions() *session.Manager
	DownloadsDir() string
	PingTimeout() time.Duration
	FileTimeout() time.Duration
	ErrorCodeOf(err error) string
	ErrorResultDetails(err error) map[string]any
}

// ActivityHost exposes activity logging and MCP auth scope resolution.
type ActivityHost interface {
	BuildActivityAuthScope(ctx context.Context, actor Actor, siteID, requiredScope string, effectiveRoots []string) *store.ActivityAuthScope
	LogActivity(ctx context.Context, actor Actor, action, siteID, targetPath, decision, resultCode string)
	LogActivityWithDetails(ctx context.Context, actor Actor, action, siteID, targetPath, decision, resultCode string, details *store.ActivityDetails)
	EffectiveSitePluginPermission(ctx context.Context, siteID string) (scopes, roots []string, expiresAt *string, expired bool)
}

// SessionHost exposes remote plugin client and site session acquisition.
type SessionHost interface {
	ResolveActiveSiteAndKeys(ctx context.Context, siteID string) (*ResolvedSiteContext, error)
	AcquireSiteSession(resolved *ResolvedSiteContext, timeout time.Duration) (session.EndpointSession, error)
	NewRemotePluginClient(ctx context.Context, siteID string, timeout time.Duration) (*RemotePluginCall, error)
	ResolveBuiltinPluginArtifact(ctx context.Context, site *store.Site, keys envelope.DerivedKeys, pc session.EndpointSession, pluginID string) (payload []byte, entry, pluginVer, variantID string, err error)
	SiteConnectionPreferences(ctx context.Context, siteID string) store.SiteConnectionPreferences
	UploadPayloadSplitBytes(ctx context.Context, siteID string) int
	ActiveTransportForSite(siteID string) string
}
