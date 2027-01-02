package hostdeps

import (
	"context"
	"errors"
	"sync"
	"time"

	"noone/internal/comm/envelope"
	"noone/internal/comm/relay"
	"noone/internal/comm/session"
	"noone/internal/comm/traffic"
	"noone/internal/store"
)

const (
	PlatformMCPClientID = "platform"

	ScopeSiteRead      = "site:read"
	ScopeSiteConnect   = "site:connect"
	ScopeSiteManage    = "site:manage"
	ScopeSiteShare     = "site:share"
	ScopeTrafficRead   = "traffic:read"
	ScopeTunnelManage  = "tunnel:manage"
	ScopeMCPTokenIssue = "mcp:token_issue"

	ScopeDiagRead            = "diag:read"
	ScopePortScan            = "port:scan"
	ScopeProcNet             = "proc:read"
	ScopeHTTPRepeater        = "http:send"
	ScopeContainerRead       = "container:read"
	ScopeContainerManage     = "container:manage"
	ScopeCodeExecRead        = "codeexec:read"
	ScopeCodeExecManage      = "codeexec:manage"
	ScopeNativeExecute       = "native:execute"
	ScopeJavaInspectorRead   = "inspector:read"
	ScopeJavaInspectorManage = "inspector:manage"
	ScopeFileRead            = "file:read"
	ScopeFileWrite           = "file:write"
	ScopeCmdExec             = "cmd:exec"
	ScopePluginManage        = "plugin:manage"
	ScopePrivRead            = "priv:read"
	ScopePrivManage          = "priv:manage"
	ScopeDBRead              = "db:read"
	ScopeDBWrite             = "db:write"
)

var (
	ErrSiteArchived        = errors.New("site is archived")
	ErrSiteRevoked         = errors.New("site is revoked")
	ErrCredentialMissing   = errors.New("site credential missing")
	ErrCredentialUnbound   = errors.New("site credential must be reconfirmed after endpoint change")
	ErrAccessDenied        = errors.New("site not found or access denied")
	ErrPluginNotAuthorized = errors.New("plugin operation requires explicit site authorization")
	ErrPluginAuthExpired   = errors.New("site plugin authorization has expired")
	ErrMCPKeyNotConfigured = errors.New("platform mcp key is not configured")
	ErrInvalidInput        = errors.New("invalid input")
	ErrWorkspaceLocked     = errors.New("workspace already locked by another instance")
)

type Actor struct {
	Type      string
	ClientID  string
	RequestID string
}

func AdminActor() Actor {
	return Actor{Type: "admin", RequestID: NewID("req")}
}

type ResolvedSiteContext struct {
	Site              *store.Site
	Keys              envelope.DerivedKeys
	PSK               []byte
	FullProxy         string
	CustomHeaders     map[string]string
	CustomQueryParams map[string]string
	TrafficProfile    *traffic.TrafficProfile
	RelayPipeline     *relay.PipelineSpec
	RelayVars         map[string]string
}

type RemotePluginCall struct {
	Ctx    context.Context
	Site   *store.Site
	Keys   envelope.DerivedKeys
	Sess   session.EndpointSession
	Cancel context.CancelFunc
}

const (
	MaxPendingJarUploadsPerSite = 4
	PendingJarUploadTTL         = 10 * time.Minute
)

type PendingJarUploadSession struct {
	Mu          sync.Mutex
	Buf         []byte
	TotalBytes  int
	ExpectedSHA string
	CreatedAt   time.Time
	ExpiresAt   time.Time
	Closed      bool
}

type LoadedJarMeta struct {
	SHA256       string
	DiskPath     string
	ParentJarIDs []string
}
