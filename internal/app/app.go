package app

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"maps"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"noone/internal/assets"
	"noone/internal/cmdexec"
	"noone/internal/comm/carrier"
	"noone/internal/comm/envelope"
	"noone/internal/comm/handshake"
	"noone/internal/comm/netdial"
	"noone/internal/comm/ntlv"
	"noone/internal/comm/session"
	"noone/internal/comm/tlsfp"
	"noone/internal/comm/traffic"
	"noone/internal/comm/tunnel"
	"noone/internal/dbmanager"
	"noone/internal/desktopscreenshot"
	"noone/internal/diag"
	"noone/internal/dotnetcontainer"
	"noone/internal/fsmanager"
	"noone/internal/httpdownload"
	"noone/internal/httprepeater"
	"noone/internal/javaclass"
	"noone/internal/javacontainer"
	"noone/internal/javaexec"
	"noone/internal/javagen"
	"noone/internal/javainspector"
	"noone/internal/portscan"
	"noone/internal/privilege"
	"noone/internal/procnet"
	"noone/internal/recon"
	"noone/internal/scriptgen"
	"noone/internal/store"
	"noone/internal/tunnelproxy"
	"noone/internal/update"
)

const (
	PlatformMCPClientID = "platform"

	ScopeDiagRead            = "diag:read"
	ScopePortScan            = "port:scan"
	ScopeProcNet             = "proc:read"
	ScopeHTTPRepeater        = "http:send"
	ScopeContainerRead       = "container:read"
	ScopeContainerManage     = "container:manage"
	ScopeJavaContainerRead   = ScopeContainerRead
	ScopeJavaContainerWrite  = ScopeContainerManage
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

func AllMCPPluginScopes() []string {
	return []string{
		ScopeDiagRead,
		ScopePortScan,
		ScopeProcNet,
		ScopeHTTPRepeater,
		ScopeJavaContainerRead,
		ScopeJavaContainerWrite,
		ScopeCodeExecRead,
		ScopeCodeExecManage,
		ScopeNativeExecute,
		ScopeJavaInspectorRead,
		ScopeJavaInspectorManage,
		ScopeFileRead,
		ScopeFileWrite,
		ScopeCmdExec,
		ScopePluginManage,
		ScopePrivRead,
		ScopePrivManage,
		ScopeDBRead,
		ScopeDBWrite,
	}
}

func IsHighRiskMCPScope(scope string) bool {
	switch scope {
	case ScopeFileWrite, ScopeCmdExec, ScopeHTTPRepeater, ScopeJavaContainerWrite, ScopeCodeExecManage, ScopeNativeExecute, ScopeJavaInspectorManage, ScopePluginManage, ScopePrivManage, ScopeDBWrite:
		return true
	default:
		return false
	}
}

var (
	ErrSiteArchived        = errors.New("site is archived")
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
	Type      string // "admin" | "mcp"
	ClientID  string
	RequestID string
}

func AdminActor() Actor {
	return Actor{Type: "admin", RequestID: newID("req")}
}

type Options struct {
	WorkspaceDir   string
	PingTimeout    time.Duration
	CollectTimeout time.Duration
	FileTimeout    time.Duration
	SkipLock       bool
}

func generatePSK() ([]byte, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return nil, fmt.Errorf("generate site psk: %w", err)
	}
	return b, nil
}

func decodeSitePSK(site *store.Site) ([]byte, error) {
	if site == nil || strings.TrimSpace(site.PSKHex) == "" {
		return nil, ErrCredentialMissing
	}
	psk, err := hex.DecodeString(strings.TrimSpace(site.PSKHex))
	if err != nil || len(psk) != 32 {
		return nil, ErrCredentialMissing
	}
	return psk, nil
}

func proxyURLHasAuth(raw string) bool {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return false
	}
	u, err := url.Parse(trimmed)
	return err == nil && u.User != nil
}

type Service struct {
	workspaceDir   string
	downloadsDir   string
	store          *store.Store
	lockFile       *os.File
	pingTimeout    time.Duration
	collectTimeout time.Duration
	fileTimeout    time.Duration

	mu            sync.Mutex
	rotateMu      sync.Mutex
	pluginClients map[string]*cachedPluginClient
	sessions      *session.Manager
	draftPSKs     map[string]draftPSKEntry
	draftPSKSeq   uint64
	transfers     *transferManager
	httpDownloads *httpDownloadManager
	onSiteChange  func(siteID string)
	privileges    *privilege.Manager
	dbMgr         *dbmanager.Manager
	updater       *update.Manager

	topology        atomic.Pointer[TopologySnapshot]
	topologyWriteMu sync.Mutex
	policySyncMu    sync.Mutex
	policyEpochSeq  atomic.Uint32
	tunnels         *tunnel.Manager
	tunnelProxies   *tunnelproxy.Manager
	evictUnsubs     map[string]siteEvictSub

	cidrMu      sync.Mutex
	cidrTasks   map[string]*portScanCIDRTaskRuntime
	cidrClosed  bool
	cidrWG      sync.WaitGroup
	cidrFinalMu sync.Mutex

	javaExecMu        sync.Mutex
	javaExecArtifacts map[string]map[string]*javaExecCachedArtifact
}

func (s *Service) SetSiteChangeListener(fn func(siteID string)) {
	s.mu.Lock()
	s.onSiteChange = fn
	s.mu.Unlock()
}

func (s *Service) notifySiteChanged(siteID string) {
	s.mu.Lock()
	fn := s.onSiteChange
	s.mu.Unlock()
	if fn != nil {
		fn(siteID)
	}
}

const (
	draftPSKTTL        = 2 * time.Hour
	maxActiveDraftPSKs = 256
)

type draftPSKEntry struct {
	psk       []byte
	expiresAt time.Time
	seq       uint64
}

func (s *Service) pruneExpiredDraftPSKsLocked(now time.Time) {
	for id, entry := range s.draftPSKs {
		if now.After(entry.expiresAt) {
			delete(s.draftPSKs, id)
		}
	}
}

func (s *Service) createDraftPSK() (string, []byte, error) {
	psk, err := generatePSK()
	if err != nil {
		return "", nil, err
	}
	draftID := s.createDraftPSKFromBytes(psk)
	return draftID, psk, nil
}

func (s *Service) createDraftPSKFromBytes(psk []byte) string {
	draftID := newID("draft")
	now := time.Now()
	stored := append([]byte(nil), psk...)

	s.mu.Lock()
	s.pruneExpiredDraftPSKsLocked(now)
	if len(s.draftPSKs) >= maxActiveDraftPSKs {
		var oldestID string
		var oldestExp time.Time
		var oldestSeq uint64
		for id, entry := range s.draftPSKs {
			if oldestID == "" || entry.expiresAt.Before(oldestExp) || (entry.expiresAt.Equal(oldestExp) && entry.seq < oldestSeq) {
				oldestID = id
				oldestExp = entry.expiresAt
				oldestSeq = entry.seq
			}
		}
		if oldestID != "" {
			delete(s.draftPSKs, oldestID)
		}
	}
	s.draftPSKSeq++
	s.draftPSKs[draftID] = draftPSKEntry{
		psk:       stored,
		expiresAt: now.Add(draftPSKTTL),
		seq:       s.draftPSKSeq,
	}
	s.mu.Unlock()
	return draftID
}

func (s *Service) resolveDraftPSK(draftID string) ([]byte, error) {
	id := strings.TrimSpace(draftID)
	if id == "" {
		return nil, fmt.Errorf("%w: draft_id is required", ErrInvalidInput)
	}
	now := time.Now()
	s.mu.Lock()
	s.pruneExpiredDraftPSKsLocked(now)
	entry, ok := s.draftPSKs[id]
	var out []byte
	if ok {
		s.draftPSKSeq++
		entry.expiresAt = now.Add(draftPSKTTL)
		entry.seq = s.draftPSKSeq
		s.draftPSKs[id] = entry
		out = append([]byte(nil), entry.psk...)
	}
	s.mu.Unlock()
	if !ok {
		return nil, fmt.Errorf("%w: invalid or expired draft_id", ErrInvalidInput)
	}
	return out, nil
}

func (s *Service) deleteDraftPSK(draftID string) {
	id := strings.TrimSpace(draftID)
	if id == "" {
		return
	}
	s.mu.Lock()
	delete(s.draftPSKs, id)
	s.mu.Unlock()
}

const (
	maxPendingJarUploadsPerSite = 4
	pendingJarUploadTTL         = 10 * time.Minute
)

type pendingJarUploadSession struct {
	mu          sync.Mutex
	buf         []byte
	totalBytes  int
	expectedSHA string
	createdAt   time.Time
	expiresAt   time.Time
	closed      bool
}

type cachedPluginPayload struct {
	variantID string
	payload   []byte
}

type loadedJarMeta struct {
	sha256       string
	diskPath     string
	parentJarIDs []string
}

type cachedPluginClient struct {
	keyHash               string
	ep                    string
	javaPayloads          map[string]cachedPluginPayload
	probedJavaContainer   string
	probedJavaLayers      []string
	probedJakarta         *bool
	dotnetPayloads        map[string]cachedPluginPayload
	probedDotNetContainer string
	probedDotNetLayers    []string
	codeExecHostID        string
	stagedHostLayers      map[string]string
	loadedJarBytes        map[string][]byte
	loadedJarSHA          map[string]string
	loadedJarDiskPath     map[string]string
	loadedJarMeta         map[string]*loadedJarMeta
	pendingJarUploads     map[string]*pendingJarUploadSession
}

const ArchivePackPluginVer = "1.1.0"

func BuiltinPluginVersion(pluginID string) (string, error) {
	return builtinPluginVersion(pluginID)
}

func isKnownBuiltinPlugin(pluginID string) bool {
	_, err := builtinPluginVersion(pluginID)
	return err == nil
}

func builtinPluginVersion(pluginID string) (string, error) {
	switch pluginID {
	case diag.DiagPluginID:
		return diag.DiagPluginVersion, nil
	case fsmanager.PluginID:
		return fsmanager.PluginVer, nil
	case cmdexec.PluginID:
		return cmdexec.PluginVer, nil
	case portscan.PluginID:
		return portscan.PluginVer, nil
	case recon.PluginID:
		return recon.PluginVer, nil
	case procnet.PluginID:
		return procnet.PluginVer, nil
	case httprepeater.PluginID:
		return httprepeater.PluginVer, nil
	case httpdownload.PluginID:
		return httpdownload.PluginVer, nil
	case javacontainer.PluginID:
		return javacontainer.PluginVer, nil
	case dotnetcontainer.PluginID,
		dotnetcontainer.InternalProbePluginID,
		dotnetcontainer.InternalAspNetFrameworkID,
		dotnetcontainer.InternalMVCID,
		dotnetcontainer.InternalAspNetCoreID:
		return dotnetcontainer.PluginVer, nil
	case assets.PluginIDDotNetConfigAudit:
		return "1.0.0", nil
	case javainspector.PluginID:
		return javainspector.PluginVer, nil
	case assets.PluginIDArchivePack:
		return ArchivePackPluginVer, nil
	case assets.PluginIDDesktopScreenshot:
		return desktopscreenshot.PluginVer, nil
	case assets.PluginIDBytecodeLoader:
		return javaexec.BytecodePluginVer, nil
	case assets.PluginIDMemoryDump:
		return javainspector.MemoryDumpPluginVer, nil
	case assets.PluginIDShiroKey:
		return "1.0.0", nil
	case privilege.PluginID:
		return privilege.PluginVer, nil
	case dbmanager.PluginID:
		return dbmanager.PluginVer, nil
	case dbmanager.InspectorPluginID:
		return dbmanager.InspectorPluginVer, nil
	default:
		return "", fmt.Errorf("%w: unknown builtin plugin %q", ErrInvalidInput, pluginID)
	}
}

func desktopScreenshotTargetSupportError(runtime string, target assets.TargetProfile) error {
	runtimeName := strings.ToLower(strings.TrimSpace(runtime))
	switch runtimeName {
	case "java":
		return nil
	case "dotnet":
		if target.OSFamily != assets.OSWindows {
			return desktopscreenshot.NewUnsupportedPlatform(runtime, target.OSFamily)
		}
		return nil
	default:
		return desktopscreenshot.NewUnsupportedRuntime(runtime)
	}
}

func desktopScreenshotDescriptorUnsupportedReason(runtime string, target assets.TargetProfile) string {
	switch strings.ToLower(strings.TrimSpace(runtime)) {
	case "java":
		return ""
	case "dotnet":
		switch target.OSFamily {
		case assets.OSWindows:
			return ""
		case "":
			return desktopscreenshot.ReasonTargetOSUnknown
		default:
			return desktopscreenshot.CodeUnsupportedPlatform
		}
	default:
		return desktopscreenshot.CodeUnsupportedRuntime
	}
}

func (s *Service) preflightDesktopScreenshotExec(ctx context.Context, siteID, pluginID string) error {
	if pluginID != assets.PluginIDDesktopScreenshot {
		return nil
	}
	site, err := s.store.GetSite(ctx, siteID)
	if err != nil {
		return err
	}
	runtimeName := strings.ToLower(strings.TrimSpace(site.Runtime))
	if runtimeName != "java" && runtimeName != "dotnet" {
		return desktopscreenshot.NewUnsupportedRuntime(site.Runtime)
	}
	target, err := s.resolveSiteTargetProfile(ctx, site, nil)
	if err != nil {
		return err
	}
	if err := desktopScreenshotTargetSupportError(site.Runtime, target); err != nil {
		return err
	}
	if _, err := assets.ResolvePluginArtifact(pluginID, target); err != nil {
		if errors.Is(err, assets.ErrUnsupportedRuntime) {
			if targetErr := desktopScreenshotTargetSupportError(site.Runtime, target); targetErr != nil {
				return targetErr
			}
			if runtimeName == "dotnet" {
				return desktopscreenshot.NewUnsupportedPlatform(site.Runtime, target.OSFamily)
			}
			return desktopscreenshot.NewUnsupportedRuntime(site.Runtime)
		}
		return err
	}
	return nil
}

func effectiveSiteTrafficProfile(site *store.Site) traffic.TrafficProfile {
	if site != nil && site.TrafficProfile != nil {
		return site.TrafficProfile.Normalized()
	}
	return traffic.DefaultTrafficProfile()
}

func isNonBodyResponseCarrier(profile traffic.TrafficProfile) bool {
	switch profile.Response.Carrier.Type {
	case traffic.CarrierHeader, traffic.CarrierCookie:
		return true
	default:
		return false
	}
}

func (s *Service) resolveSiteTargetProfile(ctx context.Context, site *store.Site, sess session.EndpointSession) (assets.TargetProfile, error) {
	if site == nil {
		return assets.TargetProfile{}, nil
	}
	caps := site.Capabilities
	if sess != nil {
		if liveCaps, err := sess.Capabilities(ctx); err == nil && liveCaps != nil {
			caps = liveCaps
			if site.Capabilities == nil && site.ID != "" {
				_ = s.store.UpdateSiteCapabilities(context.Background(), site.ID, liveCaps)
			}
		}
	}

	var osName, pathSep, version, localCache, javaContainer string
	var javaLayers []string
	if caps != nil {
		osName = caps.Runtime.OS
		pathSep = caps.Runtime.PathSep
		version = caps.Runtime.Version
		localCache = caps.Capabilities.LocalCacheStore
		if norm := assets.NormalizeJavaContainerID(caps.Runtime.Container); norm != "" && norm != "spring_mvc" {
			javaContainer = norm
		}
	}

	// Enrich with latest diagnostic snapshot when handshake OS is generic (e.g. .NET "Unix x.y"), version is missing, or runtime is Java (container variant & framework layers).
	isJava := strings.EqualFold(site.Runtime, "java")
	if site.ID != "" && ctx.Err() == nil && (isJava || needsOSFallback(osName) || version == "") {
		enriched, err := s.enrichTargetFromLatestSnapshot(ctx, site.ID, snapshotTargetSeed{
			osName:        osName,
			pathSep:       pathSep,
			version:       version,
			javaContainer: javaContainer,
		})
		if err != nil {
			return assets.TargetProfile{}, err
		}
		osName = enriched.osName
		pathSep = enriched.pathSep
		version = enriched.version
		javaContainer = enriched.javaContainer
		javaLayers = enriched.javaLayers
	}
	if isJava && javaContainer == "" && site.ID != "" {
		s.mu.Lock()
		if cur := s.pluginClients[site.ID]; cur != nil && cur.ep == site.Endpoint && cur.probedJavaContainer != "" {
			javaContainer = cur.probedJavaContainer
			if len(javaLayers) == 0 && len(cur.probedJavaLayers) > 0 {
				javaLayers = append([]string(nil), cur.probedJavaLayers...)
			}
		}
		s.mu.Unlock()
	}

	profile := assets.BuildTargetProfile(site.Runtime, osName, pathSep, version, localCache)
	profile.JavaContainer = javaContainer
	profile.JavaLayers = javaLayers
	return profile, nil
}

func needsOSFallback(osName string) bool {
	trimmed := strings.TrimSpace(osName)
	return trimmed == "" || strings.HasPrefix(strings.ToLower(trimmed), "unix")
}

type snapshotTargetSeed struct {
	osName        string
	pathSep       string
	version       string
	javaContainer string
	javaLayers    []string
}

func (s *Service) enrichTargetFromLatestSnapshot(ctx context.Context, siteID string, seed snapshotTargetSeed) (snapshotTargetSeed, error) {
	snapRecord, err := s.store.GetLatestSnapshot(ctx, siteID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return seed, nil
		}
		return seed, fmt.Errorf("load latest diagnostic snapshot for site %s: %w", siteID, err)
	}
	if snapRecord == nil || snapRecord.BodyJSON == "" {
		return seed, nil
	}
	var snap diag.SysInfoSnapshot
	if uerr := json.Unmarshal([]byte(snapRecord.BodyJSON), &snap); uerr != nil {
		// Corrupted snapshot metadata remains observable without blocking site operations or re-collection.
		log.Printf("resolveSiteTargetProfile: ignore corrupt diagnostic snapshot %s for site %s: %v", snapRecord.RunID, siteID, uerr)
		return seed, nil
	}
	if needsOSFallback(seed.osName) {
		if snap.Host.OSName != nil && strings.TrimSpace(*snap.Host.OSName) != "" {
			seed.osName = *snap.Host.OSName
		} else if strings.TrimSpace(snap.Host.OSFamily) != "" {
			seed.osName = snap.Host.OSFamily
		}
	}
	if seed.pathSep == "" && snap.Filesystem != nil {
		seed.pathSep = snap.Filesystem.PathSeparator
	}
	if seed.version == "" && snap.Runtime.LanguageVersion != "" {
		seed.version = snap.Runtime.LanguageVersion
	}
	addLayer := func(l string) {
		if !slices.Contains(seed.javaLayers, l) {
			seed.javaLayers = append(seed.javaLayers, l)
		}
	}
	if strings.EqualFold(snap.Runtime.Language, "java") {
		if snap.Runtime.Details != nil && snap.Runtime.Details.JVM != nil && snap.Runtime.Details.JVM.ContainerVariant != nil {
			if cv := assets.NormalizeJavaContainerID(*snap.Runtime.Details.JVM.ContainerVariant); cv != "" {
				seed.javaContainer = cv
			}
		}
		if seed.javaContainer == "" && snap.Runtime.Container != nil {
			if cv := assets.NormalizeJavaContainerID(*snap.Runtime.Container); cv != "" {
				if cv == "netty" && strings.EqualFold(snap.Runtime.Framework, "spring-webflux") {
					seed.javaContainer = "spring_webflux"
				} else {
					seed.javaContainer = cv
				}
			}
		}
		if seed.javaContainer == "" && strings.EqualFold(snap.Runtime.Framework, "spring-webflux") {
			seed.javaContainer = "spring_webflux"
		}
		if strings.EqualFold(snap.Runtime.Framework, "spring-mvc") && seed.javaContainer != "spring_mvc" {
			addLayer("spring_mvc")
		}
		if snap.Extensions != nil {
			for _, fw := range snap.Extensions.WebFrameworks {
				if strings.EqualFold(fw, "spring-mvc") && seed.javaContainer != "spring_mvc" {
					addLayer("spring_mvc")
				}
			}
		}
		hasNetty := (snap.Runtime.Details != nil && snap.Runtime.Details.JVM != nil && (snap.Runtime.Details.JVM.NettyDetected || snap.Runtime.Details.JVM.WebFluxDetected)) ||
			strings.EqualFold(snap.Runtime.Framework, "spring-webflux")
		if hasNetty && seed.javaContainer != "netty" {
			addLayer("netty")
		}
		if seed.javaContainer != "" || len(seed.javaLayers) > 0 {
			addLayer("agent")
		}
	}
	return seed, nil
}

func (s *Service) resolveBuiltinPluginArtifact(ctx context.Context, site *store.Site, keys envelope.DerivedKeys, sess session.EndpointSession, pluginID string) (payload []byte, entry, pluginVer, variantID string, err error) {
	pluginVer, err = builtinPluginVersion(pluginID)
	if err != nil {
		return nil, "", "", "", err
	}
	var resolved assets.ResolvedPluginArtifact
	if pluginID == diag.DiagPluginID {
		// diag.sys_info always uses the minimum-version universal baseline; skip extra capability probe and snapshot lookup.
		resolved, err = assets.ResolveBaselinePluginArtifact(pluginID, site.Runtime)
	} else {
		var target assets.TargetProfile
		target, err = s.resolveSiteTargetProfile(ctx, site, sess)
		if err != nil {
			return nil, "", "", "", err
		}
		resolved, err = assets.ResolvePluginArtifact(pluginID, target)
	}
	if err != nil {
		return nil, "", "", "", err
	}
	payload = resolved.Payload
	entry = resolved.Spec.Entry
	variantID = resolved.Spec.VariantID

	if !strings.EqualFold(site.Runtime, "java") {
		return payload, entry, pluginVer, variantID, nil
	}

	kh := hex.EncodeToString(keys.Magic[:])
	s.mu.Lock()
	if cur := s.pluginClients[site.ID]; cur != nil && cur.keyHash == kh && cur.ep == site.Endpoint {
		if cached, ok := cur.javaPayloads[pluginID]; ok && cached.variantID == variantID && len(cached.payload) > 0 {
			out := append([]byte(nil), cached.payload...)
			s.mu.Unlock()
			return out, entry, pluginVer, variantID, nil
		}
	}
	s.mu.Unlock()

	renamed, _, err := javaclass.RandomizeClassName(payload, "Plugin")
	if err != nil {
		return nil, "", "", "", fmt.Errorf("randomize java plugin class for %s (%s): %w", pluginID, variantID, err)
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
	if existing, ok := cur.javaPayloads[pluginID]; ok && existing.variantID == variantID && len(existing.payload) > 0 {
		out := append([]byte(nil), existing.payload...)
		s.mu.Unlock()
		return out, entry, pluginVer, variantID, nil
	}
	cur.javaPayloads[pluginID] = cachedPluginPayload{
		variantID: variantID,
		payload:   append([]byte(nil), renamed...),
	}
	s.mu.Unlock()
	return renamed, entry, pluginVer, variantID, nil
}

func (s *Service) resolveJavaContainerVariantPayload(site *store.Site, keys envelope.DerivedKeys, cacheSlotID, variantID string) ([]byte, string, error) {
	resolved, err := assets.ResolvePluginVariantByID(assets.PluginIDJavaContainer, "java", variantID)
	if err != nil {
		return nil, "", err
	}
	kh := hex.EncodeToString(keys.Magic[:])
	s.mu.Lock()
	if cur := s.pluginClients[site.ID]; cur != nil && cur.keyHash == kh && cur.ep == site.Endpoint {
		if cached, ok := cur.javaPayloads[cacheSlotID]; ok && cached.variantID == variantID && len(cached.payload) > 0 {
			out := append([]byte(nil), cached.payload...)
			s.mu.Unlock()
			return out, resolved.Spec.Entry, nil
		}
	}
	s.mu.Unlock()

	renamed, _, err := javaclass.RandomizeClassName(resolved.Payload, "Plugin")
	if err != nil {
		return nil, "", fmt.Errorf("randomize java container variant %s: %w", variantID, err)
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
		return out, resolved.Spec.Entry, nil
	}
	cur.javaPayloads[cacheSlotID] = cachedPluginPayload{
		variantID: variantID,
		payload:   append([]byte(nil), renamed...),
	}
	s.mu.Unlock()
	return renamed, resolved.Spec.Entry, nil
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
	ctxFilter := strings.TrimSpace(req.ContextPath)
	for _, layer := range target.JavaLayers {
		var variantID, slotID string
		switch layer {
		case "spring_mvc":
			variantID, slotID = "java5-spring-mvc", javacontainer.InternalSpringMVCID
		case "netty":
			if ctxFilter != "" {
				continue
			}
			variantID, slotID = "java5-netty", javacontainer.InternalNettyID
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
		if layerSnap, lerr := layerCli.Inspect(ctx, req); lerr == nil && layerSnap != nil && len(layerSnap.Components) > 0 {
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

// siteConnectionPreferences loads classified endpoint routing for a site.
// Missing preferences and read failures fall back to the primary Endpoint.
func (s *Service) siteConnectionPreferences(ctx context.Context, siteID string) store.SiteConnectionPreferences {
	prefs, err := s.store.GetSiteWorkspacePreferences(ctx, siteID)
	if err != nil || prefs == nil || prefs.Connection == nil {
		return store.SiteConnectionPreferences{}
	}
	return *prefs.Connection
}

// uploadPayloadSplitBytes returns the configured upload chunk size, or 0 when
// uploads follow the transfer settings.
func (s *Service) uploadPayloadSplitBytes(ctx context.Context, siteID string) int {
	return s.siteConnectionPreferences(ctx, siteID).PayloadSplitBytes
}

func (s *Service) acquireSiteSession(resolved *resolvedSiteContext, timeout time.Duration) (session.EndpointSession, error) {
	site := resolved.Site
	connPrefs := s.siteConnectionPreferences(context.Background(), site.ID)

	var (
		routeKey     string
		runtimeFlags = runtimeFlagsFromSite(*site)
		dialContext  netdial.DialFunc
		poolOpts     = netdial.DirectPoolOptions()
		proxyURL     = resolved.FullProxy
		proxySiteID  = strings.TrimSpace(site.ProxySiteID)
	)
	if snap := s.topology.Load(); snap != nil {
		if node := snap.Nodes[site.ID]; node != nil {
			routeKey = node.RouteKey
			if node.RuntimeFlags != 0 {
				runtimeFlags = node.RuntimeFlags
			}
		}
		if proxySiteID != "" {
			var expectedHopRouteKey string
			if hopNode := snap.Nodes[proxySiteID]; hopNode != nil {
				expectedHopRouteKey = hopNode.RouteKey
			}
			if s.tunnels != nil {
				dialContext = s.tunnels.SiteNetDialer(proxySiteID, expectedHopRouteKey, nil, true)
			}
			poolOpts = netdial.SiteProxyPoolOptions()
			proxyURL = ""
		}
	} else if proxySiteID != "" {
		if s.tunnels != nil {
			dialContext = s.tunnels.SiteNetDialer(proxySiteID, "", nil, true)
		}
		poolOpts = netdial.SiteProxyPoolOptions()
		proxyURL = ""
	}

	sess, err := s.sessions.RegisterSite(session.SiteSpec{
		SiteID:            site.ID,
		SiteBaseID:        resolved.Keys.SiteBaseID,
		PSK:               resolved.PSK,
		Endpoint:          site.Endpoint,
		OperationURLs:     connPrefs.OperationURLs,
		UploadURLs:        connPrefs.UploadURLs,
		RouteStrategy:     connPrefs.Strategy,
		RouteKey:          routeKey,
		ProxyURL:          proxyURL,
		DialContext:       dialContext,
		PoolOptions:       poolOpts,
		TLSVerify:         site.TLSVerify,
		CACertPEM:         strings.TrimSpace(site.CACertPEM),
		TLSFingerprint:    site.TLSFingerprint,
		TLSJA3:            site.TLSJA3,
		CustomHeaders:     resolved.CustomHeaders,
		CustomQueryParams: resolved.CustomQueryParams,
		TrafficProfile:    resolved.TrafficProfile,
		Timeout:           timeout,
		Runtime:           site.Runtime,
		RuntimeFlags:      runtimeFlags,
		Revoked:           site.ArchivedAt != nil || strings.EqualFold(site.LifecycleStatus, "revoked"),
	})
	if err != nil {
		return nil, err
	}
	if proxySiteID != "" {
		s.registerSiteEvictIdle(site.ID, proxySiteID, routeKey, sess)
	} else {
		s.unregisterSiteEvictIdle(site.ID)
	}
	return sess, nil
}

func Open(opts Options) (*Service, error) {
	if opts.WorkspaceDir == "" {
		return nil, errors.New("workspace dir is required")
	}
	if err := os.MkdirAll(opts.WorkspaceDir, 0o700); err != nil {
		return nil, err
	}
	downloadsDir := filepath.Join(opts.WorkspaceDir, "downloads")
	if err := os.MkdirAll(downloadsDir, 0o700); err != nil {
		return nil, err
	}

	var lf *os.File
	if !opts.SkipLock {
		lockPath := filepath.Join(opts.WorkspaceDir, "noone.lock")
		f, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o600)
		if err != nil {
			return nil, fmt.Errorf("open lock file: %w", err)
		}
		if err := acquireFileLock(f); err != nil {
			_ = f.Close()
			return nil, fmt.Errorf("%w: %w", ErrWorkspaceLocked, err)
		}
		lf = f
	}

	dbPath := filepath.Join(opts.WorkspaceDir, "noone.db")
	st, err := store.Open(dbPath)
	if err != nil {
		if lf != nil {
			releaseFileLock(lf)
		}
		return nil, err
	}

	if _, err := st.RecoverInterruptedRuns(context.Background()); err != nil {
		_ = st.Close()
		if lf != nil {
			releaseFileLock(lf)
		}
		return nil, fmt.Errorf("recover interrupted runs: %w", err)
	}
	if _, err := st.RecoverInterruptedDatabaseExportJobs(context.Background()); err != nil {
		_ = st.Close()
		if lf != nil {
			releaseFileLock(lf)
		}
		return nil, fmt.Errorf("recover interrupted database export jobs: %w", err)
	}
	recoveredCIDRTasks, err := st.RecoverInterruptedPortScanCIDRTaskRecords(context.Background())
	if err != nil {
		_ = st.Close()
		if lf != nil {
			releaseFileLock(lf)
		}
		return nil, fmt.Errorf("recover interrupted port scan CIDR tasks: %w", err)
	}

	pingT := opts.PingTimeout
	if pingT <= 0 {
		pingT = 10 * time.Second
	}
	collectT := opts.CollectTimeout
	if collectT <= 0 {
		collectT = 30 * time.Second
	}
	fileT := opts.FileTimeout
	if fileT <= 0 {
		fileT = 30 * time.Second
	}

	svc := &Service{
		workspaceDir:      opts.WorkspaceDir,
		downloadsDir:      downloadsDir,
		store:             st,
		lockFile:          lf,
		pingTimeout:       pingT,
		collectTimeout:    collectT,
		fileTimeout:       fileT,
		pluginClients:     make(map[string]*cachedPluginClient),
		sessions:          session.NewManager(),
		draftPSKs:         make(map[string]draftPSKEntry),
		evictUnsubs:       make(map[string]siteEvictSub),
		cidrTasks:         make(map[string]*portScanCIDRTaskRuntime),
		javaExecArtifacts: make(map[string]map[string]*javaExecCachedArtifact),
	}
	tunnelSettings, err := st.GetTunnelSettings(context.Background())
	if err != nil || tunnelSettings == nil {
		def := store.DefaultTunnelSettings()
		tunnelSettings = &def
	}
	tunnelMgr, err := tunnel.NewManager(svc, storeToTunnelSettings(*tunnelSettings))
	if err != nil {
		_ = svc.Close()
		return nil, fmt.Errorf("init tunnel manager: %w", err)
	}
	tunnelMgr.OnHopAutoStaged = func(siteID string, mode handshake.TransportMode) {
		bgCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if sess, ok := svc.sessions.GetSession(siteID); ok && sess != nil {
			if caps, capsErr := sess.Capabilities(bgCtx); capsErr == nil && caps != nil {
				_ = svc.store.UpdateSiteCapabilities(bgCtx, siteID, caps)
			}
			now := nowRFC3339()
			if st, getErr := svc.store.GetSite(bgCtx, siteID); getErr == nil && st != nil {
				_ = svc.store.RecordSiteConnectionResult(bgCtx, siteID, st.Endpoint, &now, "")
			}
		}
		svc.notifySiteChanged(siteID)
	}
	svc.tunnels = tunnelMgr
	svc.tunnelProxies = tunnelproxy.NewManager(tunnelMgr)
	svc.privileges = privilege.NewManager(&privilegeBackend{svc: svc}, st)
	svc.transfers = newTransferManager(svc, opts.WorkspaceDir)
	svc.httpDownloads = newHTTPDownloadManager(svc)
	svc.dbMgr = dbmanager.NewManager(st, opts.WorkspaceDir)
	if err := svc.syncBuiltinTrafficProfiles(context.Background()); err != nil {
		_ = svc.Close()
		return nil, fmt.Errorf("sync builtin traffic profiles: %w", err)
	}
	if err := svc.ensureBuiltinJavaScriptedPlugins(context.Background()); err != nil {
		_ = svc.Close()
		return nil, fmt.Errorf("seed builtin java scripted plugins: %w", err)
	}
	svc.topologyWriteMu.Lock()
	_ = svc.rebuildTopologySnapshotLocked(context.Background(), nil)
	svc.topologyWriteMu.Unlock()
	if savedJavaPath, err := st.GetJavaGenJavaPath(context.Background()); err == nil {
		javagen.DefaultRunner().SetConfiguredJavaPath(savedJavaPath)
	}
	svc.initUpdateManager()
	svc.autoStartTunnelProxies(context.Background())
	svc.recoverPortScanCIDRTaskHistories(context.Background(), recoveredCIDRTasks)
	return svc, nil
}

func (s *Service) syncBuiltinTrafficProfiles(ctx context.Context) error {
	now := nowRFC3339()
	for _, profile := range traffic.BuiltinTrafficProfiles() {
		if existing, err := s.store.GetTrafficProfile(ctx, profile.ID); err == nil && existing != nil {
			if strings.TrimSpace(existing.Password) != "" {
				profile.Password = strings.TrimSpace(existing.Password)
			}
			if strings.TrimSpace(existing.PSKHex) != "" {
				profile.PSKHex = strings.TrimSpace(existing.PSKHex)
			}
		}
		withCreds, err := profile.WithCredentials("")
		if err != nil {
			return err
		}
		withHash, err := withCreds.WithHash()
		if err != nil {
			return err
		}
		raw, err := json.Marshal(withHash)
		if err != nil {
			return err
		}
		record := store.TrafficProfileRecord{
			ID: withHash.ID, Name: withHash.Name, Description: withHash.Description, Builtin: true,
			Password: withHash.Password, PSKHex: withHash.PSKHex,
			SpecJSON: string(raw), ContractHash: withHash.Hash, CreatedAt: now, UpdatedAt: now,
		}
		if err := s.store.UpsertBuiltinTrafficProfile(ctx, record); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) resolveTrafficProfile(ctx context.Context, id string) (*traffic.TrafficProfile, error) {
	record, err := s.store.GetTrafficProfile(ctx, strings.TrimSpace(id))
	if err != nil {
		return nil, err
	}
	var profile traffic.TrafficProfile
	if err := json.Unmarshal([]byte(record.SpecJSON), &profile); err != nil {
		return nil, fmt.Errorf("invalid traffic profile %q: %w", id, err)
	}
	profile.ID = record.ID
	profile.Name = record.Name
	profile.Description = record.Description
	profile.Builtin = record.Builtin
	profile.Hash = record.ContractHash
	if strings.TrimSpace(record.Password) != "" {
		profile.Password = record.Password
	}
	if strings.TrimSpace(record.PSKHex) != "" {
		profile.PSKHex = record.PSKHex
	}
	normalized := profile.Normalized()
	return &normalized, nil
}

func (s *Service) Close() error {
	s.closePortScanCIDRTasks(10 * time.Second)
	if s.privileges != nil {
		s.privileges.CleanupAll(context.Background())
	}
	if s.dbMgr != nil {
		dropped := s.dbMgr.CloseWithSessions()
		s.bestEffortCloseRemoteDBSessionsMultiSite(context.Background(), dropped)
	}
	if s.transfers != nil {
		s.transfers.close()
	}
	if s.httpDownloads != nil {
		s.httpDownloads.close()
	}
	if s.tunnelProxies != nil {
		_ = s.tunnelProxies.Close()
	}
	s.clearAllEvictIdle()
	if s.tunnels != nil {
		s.tunnels.Close()
	}
	if s.sessions != nil {
		s.sessions.Close()
	}
	s.mu.Lock()
	clear(s.pluginClients)
	s.mu.Unlock()
	s.javaExecMu.Lock()
	clear(s.javaExecArtifacts)
	s.javaExecMu.Unlock()

	var err error
	if s.store != nil {
		err = s.store.Close()
	}
	if s.lockFile != nil {
		releaseFileLock(s.lockFile)
		s.lockFile = nil
	}
	return err
}

func (s *Service) invalidateSiteCache(siteID string, closeTransport bool) {
	if closeTransport {
		s.unregisterSiteEvictIdle(siteID)
		s.sessions.RevokeSite(siteID)
	}
}

// GetSiteCustomHeaders loads a site's custom HTTP headers from SQLite.
func (s *Service) GetSiteCustomHeaders(ctx context.Context, siteID string) (map[string]string, error) {
	site, err := s.store.GetSite(ctx, siteID)
	if err != nil {
		return nil, err
	}
	if len(site.CustomHeaders) == 0 {
		return nil, nil
	}
	return site.CustomHeaders, nil
}

// GetSiteCustomQueryParams loads a site's custom URL query parameters from SQLite.
func (s *Service) GetSiteCustomQueryParams(ctx context.Context, siteID string) (map[string]string, error) {
	site, err := s.store.GetSite(ctx, siteID)
	if err != nil {
		return nil, err
	}
	if len(site.CustomQueryParams) == 0 {
		return nil, nil
	}
	return site.CustomQueryParams, nil
}

// GetSiteTrafficProfile loads the site's versioned HTTP traffic contract from SQLite.
func (s *Service) GetSiteTrafficProfile(ctx context.Context, siteID string) (*traffic.TrafficProfile, error) {
	site, err := s.store.GetSite(ctx, siteID)
	if err != nil {
		return nil, err
	}
	if site.TrafficProfile != nil {
		profile := site.TrafficProfile.Normalized()
		return &profile, nil
	}
	defaultProfile := traffic.DefaultTrafficProfile()
	return &defaultProfile, nil
}

// JavaGenStatus returns whether the javagen CLI runtime is available.
func (s *Service) JavaGenStatus(ctx context.Context) javagen.Status {
	return javagen.DefaultRunner().StatusWithCatalogs(ctx)
}

func (s *Service) UpdateJavaGenConfig(ctx context.Context, actor Actor, javaPath string) (javagen.Status, error) {
	trimmed := strings.TrimSpace(javaPath)
	var resolvedBin, javaVer string
	var javaMajor int
	if trimmed != "" {
		var err error
		resolvedBin, javaVer, javaMajor, err = javagen.ValidateJavaPath(ctx, trimmed)
		if err != nil {
			s.logActivityWithDetails(ctx, actor, "settings.javagen.update", "", trimmed, "deny", "invalid_input", &store.ActivityDetails{
				Params: map[string]any{"java_path": trimmed},
				Result: map[string]any{"error_message": err.Error()},
			})
			return javagen.Status{}, fmt.Errorf("%w: %w", ErrInvalidInput, err)
		}
	}
	if err := s.store.SetJavaGenJavaPath(ctx, trimmed); err != nil {
		s.logActivity(ctx, actor, "settings.javagen.update", "", trimmed, "deny", errorCodeOf(err))
		return javagen.Status{}, err
	}
	javagen.DefaultRunner().SetConfiguredJavaPath(trimmed)
	s.logActivityWithDetails(ctx, actor, "settings.javagen.update", "", trimmed, "allow", "ok", &store.ActivityDetails{
		Params: map[string]any{
			"java_path":    trimmed,
			"resolved_bin": resolvedBin,
			"java_version": javaVer,
			"java_major":   javaMajor,
		},
	})
	return s.JavaGenStatus(ctx), nil
}

func (s *Service) WorkspaceDir() string { return s.workspaceDir }
func (s *Service) DownloadsDir() string { return s.downloadsDir }
func (s *Service) DBPath() string       { return s.store.DBPath() }
func (s *Service) Store() *store.Store  { return s.store }

func (s *Service) UserVersion() (int, error) { return s.store.UserVersion() }

// ==================== Sites ====================

type CreateSiteInput struct {
	GroupID           string                  `json:"group_id,omitempty"`
	Name              string                  `json:"name"`
	Runtime           string                  `json:"runtime"`
	Endpoint          string                  `json:"endpoint"`
	ProxyMode         string                  `json:"proxy_mode,omitempty"`
	ProxyURL          string                  `json:"proxy_url"`
	ProxySiteID       string                  `json:"proxy_site_id,omitempty"`
	TLSVerify         bool                    `json:"tls_verify"`
	CACertPEM         string                  `json:"ca_cert_pem"`
	TLSFingerprint    string                  `json:"tls_fingerprint,omitempty"`
	TLSJA3            string                  `json:"tls_ja3,omitempty"`
	CustomHeaders     map[string]string       `json:"custom_headers,omitempty"`
	CustomQueryParams map[string]string       `json:"custom_query_params,omitempty"`
	TrafficProfile    *traffic.TrafficProfile `json:"traffic_profile,omitempty"`
	TrafficProfileID  string                  `json:"traffic_profile_id,omitempty"`
	DraftID           string                  `json:"draft_id,omitempty"`
	PSKHex            string                  `json:"psk_hex,omitempty"`
}

func validateEndpointURL(raw string) (string, error) {
	ep := strings.TrimSpace(raw)
	if ep == "" {
		return "", nil
	}
	u, err := url.Parse(ep)
	if err != nil {
		return "", fmt.Errorf("%w: endpoint must be a valid http://, https://, ws://, or wss:// URL", ErrInvalidInput)
	}
	scheme := strings.ToLower(u.Scheme)
	switch scheme {
	case "http", "https", "ws", "wss":
	default:
		return "", fmt.Errorf("%w: endpoint must be a valid http://, https://, ws://, or wss:// URL", ErrInvalidInput)
	}
	if strings.TrimSpace(u.Host) == "" || strings.TrimSpace(u.Hostname()) == "" {
		return "", fmt.Errorf("%w: endpoint must be a valid http://, https://, ws://, or wss:// URL", ErrInvalidInput)
	}
	if u.User != nil {
		return "", fmt.Errorf("%w: endpoint URL must not embed credentials", ErrInvalidInput)
	}
	if u.RawQuery != "" {
		return "", fmt.Errorf("%w: endpoint URL must not include query parameters", ErrInvalidInput)
	}
	u.Scheme = scheme
	return u.String(), nil
}

func (s *Service) CreateSite(ctx context.Context, in CreateSiteInput) (*store.Site, error) {
	return s.CreateSiteAs(ctx, AdminActor(), in)
}

func (s *Service) CreateSiteAs(ctx context.Context, actor Actor, in CreateSiteInput) (*store.Site, error) {
	name := strings.TrimSpace(in.Name)
	if name == "" {
		return nil, fmt.Errorf("%w: name is required", ErrInvalidInput)
	}
	switch in.Runtime {
	case "java", "php", "dotnet", "nodejs", "asp":
	default:
		return nil, fmt.Errorf("%w: unsupported runtime %q", ErrInvalidInput, in.Runtime)
	}
	ep, err := validateEndpointURL(in.Endpoint)
	if err != nil {
		return nil, err
	}
	groupID, err := s.resolveSiteGroupID(ctx, in.GroupID)
	if err != nil {
		return nil, err
	}
	proxyNormalized, proxySiteID, err := resolveSiteProxyInputs(in.ProxyMode, in.ProxyURL, in.ProxySiteID)
	if err != nil {
		return nil, err
	}
	proxyHasAuth := proxyURLHasAuth(proxyNormalized)
	validHeaders, err := carrier.ValidateCustomHeaders(in.CustomHeaders)
	if err != nil {
		return nil, err
	}
	validQueryParams, err := carrier.ValidateCustomQueryParams(in.CustomQueryParams)
	if err != nil {
		return nil, err
	}
	if in.TrafficProfile != nil {
		if strings.TrimSpace(in.TrafficProfile.Password) == "" && strings.TrimSpace(in.TrafficProfile.PSKHex) == "" && strings.TrimSpace(in.TrafficProfileID) != "" {
			if stored, loadErr := s.resolveTrafficProfile(ctx, in.TrafficProfileID); loadErr == nil && stored != nil {
				in.TrafficProfile.Password = stored.Password
				in.TrafficProfile.PSKHex = stored.PSKHex
			}
		}
		if err := in.TrafficProfile.Validate(); err != nil {
			return nil, fmt.Errorf("%w: %w", ErrInvalidInput, err)
		}
		if strings.TrimSpace(in.TrafficProfile.ID) == "" {
			in.TrafficProfile.ID = newID("traffic")
		}
		profile, profileErr := in.TrafficProfile.WithHash()
		if profileErr != nil {
			return nil, fmt.Errorf("%w: invalid traffic profile: %w", ErrInvalidInput, profileErr)
		}
		in.TrafficProfile = &profile
	}
	if in.TrafficProfile == nil {
		profileID := strings.TrimSpace(in.TrafficProfileID)
		if profileID == "" {
			profileID = "nnep-http-raw-v1"
		}
		profile, profileErr := s.resolveTrafficProfile(ctx, profileID)
		if profileErr != nil {
			return nil, profileErr
		}
		in.TrafficProfile = profile
	}
	headerNames := carrier.SortedHeaderNames(validHeaders)
	id := newID("site")
	credRef := "noone:site:" + id
	var psk []byte
	draftID := strings.TrimSpace(in.DraftID)
	switch {
	case strings.TrimSpace(in.PSKHex) != "":
		decoded, decodeErr := hex.DecodeString(strings.TrimSpace(in.PSKHex))
		if decodeErr != nil || len(decoded) != 32 {
			return nil, fmt.Errorf("%w: psk_hex must be 64 hexadecimal characters", ErrInvalidInput)
		}
		psk = decoded
	case draftID != "":
		resolved, resErr := s.resolveDraftPSK(draftID)
		if resErr != nil {
			return nil, resErr
		}
		psk = resolved
	case in.TrafficProfile != nil:
		if strings.TrimSpace(in.TrafficProfile.Password) != "" || strings.TrimSpace(in.TrafficProfile.PSKHex) != "" {
			resolved, _, resErr := in.TrafficProfile.ResolvePSK()
			if resErr != nil {
				return nil, fmt.Errorf("%w: %w", ErrInvalidInput, resErr)
			}
			psk = resolved
		} else {
			var genErr error
			psk, genErr = generatePSK()
			if genErr != nil {
				return nil, genErr
			}
		}
	default:
		var genErr error
		psk, genErr = generatePSK()
		if genErr != nil {
			return nil, genErr
		}
	}
	normTLSFP, normTLSJA3, _, tlsErr := tlsfp.ValidateConfig(in.TLSFingerprint, in.TLSJA3)
	if tlsErr != nil {
		return nil, fmt.Errorf("%w: %w", ErrInvalidInput, tlsErr)
	}
	site := store.Site{
		ID:                    id,
		GroupID:               groupID,
		Name:                  name,
		Runtime:               in.Runtime,
		Endpoint:              ep,
		ProxyURL:              proxyNormalized,
		ProxyHasAuth:          proxyHasAuth,
		ProxySiteID:           proxySiteID,
		TLSVerify:             in.TLSVerify,
		CACertPEM:             strings.TrimSpace(in.CACertPEM),
		TLSFingerprint:        normTLSFP,
		TLSJA3:                normTLSJA3,
		CustomHeaders:         validHeaders,
		CustomHeaderNames:     headerNames,
		CustomQueryParams:     validQueryParams,
		CustomQueryParamNames: carrier.SortedQueryParamNames(validQueryParams),
		PSKHex:                hex.EncodeToString(psk),
		CredentialRef:         credRef,
		CredentialBound:       true,
		CreatedAt:             nowRFC3339(),
		TrafficProfileID:      "nnep-http-raw-v1",
	}
	if in.TrafficProfile != nil {
		site.TrafficProfile = in.TrafficProfile
		site.TrafficProfileID = in.TrafficProfile.ID
		site.TrafficProfileHash = in.TrafficProfile.Hash
	}
	s.topologyWriteMu.Lock()
	if proxySiteID != "" {
		if err := s.validateProxySiteTarget(s.topology.Load(), "", proxySiteID); err != nil {
			s.topologyWriteMu.Unlock()
			return nil, err
		}
	}
	if err := s.store.CreateSite(ctx, site); err != nil {
		s.topologyWriteMu.Unlock()
		return nil, err
	}
	_ = s.rebuildTopologySnapshotLocked(ctx, nil)
	s.topologyWriteMu.Unlock()
	if draftID != "" {
		s.deleteDraftPSK(draftID)
	}
	s.logActivity(ctx, actor, "site.create", site.ID, "", "allow", "ok")
	s.notifySiteChanged(site.ID)
	return &site, nil
}

type UpdateSiteInput struct {
	GroupID           *string                 `json:"group_id,omitempty"`
	Name              *string                 `json:"name,omitempty"`
	Runtime           *string                 `json:"runtime,omitempty"`
	Endpoint          *string                 `json:"endpoint,omitempty"`
	ProxyMode         *string                 `json:"proxy_mode,omitempty"`
	ProxyURL          *string                 `json:"proxy_url,omitempty"`
	ProxySiteID       *string                 `json:"proxy_site_id,omitempty"`
	TLSVerify         *bool                   `json:"tls_verify,omitempty"`
	CACertPEM         *string                 `json:"ca_cert_pem,omitempty"`
	TLSFingerprint    *string                 `json:"tls_fingerprint,omitempty"`
	TLSJA3            *string                 `json:"tls_ja3,omitempty"`
	CustomHeaders     *map[string]string      `json:"custom_headers,omitempty"`
	CustomQueryParams *map[string]string      `json:"custom_query_params,omitempty"`
	TrafficProfile    *traffic.TrafficProfile `json:"traffic_profile,omitempty"`
	TrafficProfileID  *string                 `json:"traffic_profile_id,omitempty"`
}

func (s *Service) UpdateSite(ctx context.Context, id string, in UpdateSiteInput) (*store.Site, error) {
	return s.UpdateSiteAs(ctx, AdminActor(), id, in)
}

func (s *Service) UpdateSiteAs(ctx context.Context, actor Actor, id string, in UpdateSiteInput) (*store.Site, error) {
	s.topologyWriteMu.Lock()
	site, err := s.store.GetSite(ctx, id)
	if err != nil {
		s.topologyWriteMu.Unlock()
		return nil, err
	}
	originalSite := *site
	if actor.Type == "mcp" && site.ArchivedAt != nil {
		s.topologyWriteMu.Unlock()
		s.logActivity(ctx, actor, "site.update", site.ID, "", "deny", "site_archived")
		return nil, ErrSiteArchived
	}
	if in.Name != nil && strings.TrimSpace(*in.Name) != "" {
		site.Name = strings.TrimSpace(*in.Name)
	}
	if in.GroupID != nil {
		gid, err := s.resolveSiteGroupID(ctx, *in.GroupID)
		if err != nil {
			s.topologyWriteMu.Unlock()
			return nil, err
		}
		site.GroupID = gid
	}
	if in.Runtime != nil {
		rt := strings.TrimSpace(*in.Runtime)
		switch rt {
		case "java", "php", "dotnet", "nodejs", "asp":
			site.Runtime = rt
		default:
			s.topologyWriteMu.Unlock()
			return nil, fmt.Errorf("%w: unsupported runtime %q", ErrInvalidInput, rt)
		}
		if site.Runtime != originalSite.Runtime && !isTunnelCapableRuntime(site.Runtime) {
			if refErr := s.checkSiteInUseAsProxyLocked(ctx, site.ID); refErr != nil {
				s.topologyWriteMu.Unlock()
				return nil, refErr
			}
		}
	}
	if in.Endpoint != nil {
		newEP, err := validateEndpointURL(*in.Endpoint)
		if err != nil {
			s.topologyWriteMu.Unlock()
			return nil, err
		}
		if site.Endpoint != "" && newEP != site.Endpoint {
			// Endpoint changed: require explicit credential rebinding before sending PSK to new address!
			site.CredentialBound = false
		}
		site.Endpoint = newEP
	}
	if in.ProxyMode != nil || in.ProxyURL != nil || in.ProxySiteID != nil {
		nextURL, nextSiteID, proxyErr := resolveSiteProxyUpdate(originalSite, in.ProxyMode, in.ProxyURL, in.ProxySiteID)
		if proxyErr != nil {
			s.topologyWriteMu.Unlock()
			return nil, proxyErr
		}
		if nextSiteID != "" {
			if valErr := s.validateProxySiteTarget(s.topology.Load(), site.ID, nextSiteID); valErr != nil {
				s.topologyWriteMu.Unlock()
				return nil, valErr
			}
		}
		site.ProxyURL = nextURL
		site.ProxyHasAuth = proxyURLHasAuth(nextURL)
		site.ProxySiteID = nextSiteID
	}
	if in.TLSVerify != nil {
		site.TLSVerify = *in.TLSVerify
	}
	if in.CACertPEM != nil {
		site.CACertPEM = strings.TrimSpace(*in.CACertPEM)
	}
	if in.TLSFingerprint != nil || in.TLSJA3 != nil {
		nextFP := site.TLSFingerprint
		nextJA3 := site.TLSJA3
		if in.TLSFingerprint != nil {
			nextFP = *in.TLSFingerprint
		}
		if in.TLSJA3 != nil {
			nextJA3 = *in.TLSJA3
		}
		normFP, normJA3, _, tlsErr := tlsfp.ValidateConfig(nextFP, nextJA3)
		if tlsErr != nil {
			s.topologyWriteMu.Unlock()
			return nil, fmt.Errorf("%w: %w", ErrInvalidInput, tlsErr)
		}
		site.TLSFingerprint = normFP
		site.TLSJA3 = normJA3
	}
	if in.CustomHeaders != nil {
		validHeaders, err := carrier.ValidateCustomHeaders(*in.CustomHeaders)
		if err != nil {
			s.topologyWriteMu.Unlock()
			return nil, err
		}
		site.CustomHeaders = validHeaders
		site.CustomHeaderNames = carrier.SortedHeaderNames(validHeaders)
	}
	if in.CustomQueryParams != nil {
		validQueryParams, err := carrier.ValidateCustomQueryParams(*in.CustomQueryParams)
		if err != nil {
			s.topologyWriteMu.Unlock()
			return nil, err
		}
		site.CustomQueryParams = validQueryParams
		site.CustomQueryParamNames = carrier.SortedQueryParamNames(validQueryParams)
	}
	var nextSitePSKHex string
	if in.TrafficProfile != nil {
		targetProfileID := strings.TrimSpace(originalSite.TrafficProfileID)
		if in.TrafficProfileID != nil && strings.TrimSpace(*in.TrafficProfileID) != "" {
			targetProfileID = strings.TrimSpace(*in.TrafficProfileID)
		} else if strings.TrimSpace(in.TrafficProfile.ID) != "" {
			targetProfileID = strings.TrimSpace(in.TrafficProfile.ID)
		}
		switchingProfile := targetProfileID != "" && targetProfileID != strings.TrimSpace(originalSite.TrafficProfileID)
		if strings.TrimSpace(in.TrafficProfile.Password) == "" && strings.TrimSpace(in.TrafficProfile.PSKHex) == "" {
			if switchingProfile {
				if stored, loadErr := s.resolveTrafficProfile(ctx, targetProfileID); loadErr == nil && stored != nil {
					in.TrafficProfile.Password = stored.Password
					in.TrafficProfile.PSKHex = stored.PSKHex
				}
			} else if strings.TrimSpace(originalSite.PSKHex) != "" {
				// Preserve legacy or site-rotated PSK when editing inline traffic settings without changing profile binding.
				origPSK := strings.ToLower(strings.TrimSpace(originalSite.PSKHex))
				if stored, loadErr := s.resolveTrafficProfile(ctx, targetProfileID); loadErr == nil && stored != nil && strings.EqualFold(stored.PSKHex, origPSK) {
					in.TrafficProfile.Password = stored.Password
					in.TrafficProfile.PSKHex = stored.PSKHex
				} else {
					in.TrafficProfile.Password = origPSK
					in.TrafficProfile.PSKHex = origPSK
				}
			}
		}
		if err := in.TrafficProfile.Validate(); err != nil {
			s.topologyWriteMu.Unlock()
			return nil, fmt.Errorf("%w: %w", ErrInvalidInput, err)
		}
		if strings.TrimSpace(in.TrafficProfile.ID) == "" {
			in.TrafficProfile.ID = site.ID + "-traffic"
		}
		profile, profileErr := in.TrafficProfile.WithHash()
		if profileErr != nil {
			s.topologyWriteMu.Unlock()
			return nil, fmt.Errorf("%w: %w", ErrInvalidInput, profileErr)
		}
		site.TrafficProfile = &profile
		site.TrafficProfileID = profile.ID
		site.TrafficProfileHash = profile.Hash
		if strings.TrimSpace(profile.Password) != "" || strings.TrimSpace(profile.PSKHex) != "" {
			_, hexKey, pskErr := profile.ResolvePSK()
			if pskErr != nil {
				s.topologyWriteMu.Unlock()
				return nil, fmt.Errorf("%w: %w", ErrInvalidInput, pskErr)
			}
			nextSitePSKHex = hexKey
		}
	}
	if in.TrafficProfile == nil && in.TrafficProfileID != nil {
		profile, profileErr := s.resolveTrafficProfile(ctx, *in.TrafficProfileID)
		if profileErr != nil {
			s.topologyWriteMu.Unlock()
			return nil, profileErr
		}
		site.TrafficProfile = profile
		site.TrafficProfileID = profile.ID
		site.TrafficProfileHash = profile.Hash
		if _, hexKey, pskErr := profile.ResolvePSK(); pskErr == nil {
			nextSitePSKHex = hexKey
		}
	}
	if err := s.store.UpdateSiteConfig(ctx, *site); err != nil {
		s.topologyWriteMu.Unlock()
		return nil, err
	}
	if nextSitePSKHex != "" && nextSitePSKHex != strings.ToLower(strings.TrimSpace(site.PSKHex)) {
		if err := s.store.UpdateSitePSKHex(ctx, site.ID, nextSitePSKHex); err != nil {
			s.topologyWriteMu.Unlock()
			return nil, err
		}
		s.mu.Lock()
		delete(s.pluginClients, site.ID)
		s.mu.Unlock()
	}
	affected := s.rebuildTopologySnapshotLocked(ctx, nil)
	s.topologyWriteMu.Unlock()

	if sitePrivilegeConfigChanged(originalSite, *site) {
		s.cleanupSitePrivilege(ctx, site.ID, "site_config_changed")
	}
	s.invalidateSiteCache(site.ID, true)
	s.invalidateAffectedTopologyBranches(ctx, affected)
	s.logActivity(ctx, actor, "site.update", site.ID, "", "allow", "ok")
	s.notifySiteChanged(site.ID)
	return s.store.GetSite(ctx, site.ID)
}

func (s *Service) ConfirmCredentialBinding(ctx context.Context, siteID string) (*store.Site, error) {
	s.topologyWriteMu.Lock()
	site, err := s.store.GetSite(ctx, siteID)
	if err != nil {
		s.topologyWriteMu.Unlock()
		return nil, err
	}
	if _, err := decodeSitePSK(site); err != nil {
		s.topologyWriteMu.Unlock()
		return nil, ErrCredentialMissing
	}
	if err := s.store.SetSiteCredentialBound(ctx, site.ID, true); err != nil {
		s.topologyWriteMu.Unlock()
		return nil, err
	}
	affected := s.rebuildTopologySnapshotLocked(ctx, nil)
	s.topologyWriteMu.Unlock()

	s.invalidateSiteCache(site.ID, false)
	s.invalidateAffectedTopologyBranches(ctx, affected)
	s.logActivity(ctx, AdminActor(), "site.bind_credential", site.ID, "", "allow", "ok")
	s.notifySiteChanged(site.ID)
	return s.store.GetSite(ctx, site.ID)
}

func (s *Service) DeleteSiteCredential(ctx context.Context, siteID string) error {
	site, err := s.store.GetSite(ctx, siteID)
	if err != nil {
		return err
	}
	s.cleanupSitePrivilege(ctx, site.ID, "site_credential_deleted")

	s.topologyWriteMu.Lock()
	if err := s.store.UpdateSitePSKHex(ctx, site.ID, ""); err != nil {
		s.topologyWriteMu.Unlock()
		return err
	}
	affected := s.rebuildTopologySnapshotLocked(ctx, nil)
	s.topologyWriteMu.Unlock()

	s.invalidateSiteCache(site.ID, false)
	s.invalidateAffectedTopologyBranches(ctx, affected)
	return nil
}

func (s *Service) SetSitePSKHex(ctx context.Context, siteID, pskHex string) error {
	site, err := s.store.GetSite(ctx, siteID)
	if err != nil {
		return err
	}
	psk, err := hex.DecodeString(strings.TrimSpace(pskHex))
	if err != nil || len(psk) != 32 {
		return fmt.Errorf("%w: psk_hex must be 64 hexadecimal characters", ErrInvalidInput)
	}
	s.cleanupSitePrivilege(ctx, site.ID, "site_key_changed")

	s.topologyWriteMu.Lock()
	if err := s.store.UpdateSitePSKHex(ctx, siteID, hex.EncodeToString(psk)); err != nil {
		s.topologyWriteMu.Unlock()
		return err
	}
	if err := s.store.SetSiteCredentialBound(ctx, siteID, true); err != nil {
		s.topologyWriteMu.Unlock()
		return err
	}
	affected := s.rebuildTopologySnapshotLocked(ctx, nil)
	s.topologyWriteMu.Unlock()

	s.mu.Lock()
	delete(s.pluginClients, siteID)
	s.mu.Unlock()
	s.invalidateSiteCache(siteID, true)
	s.invalidateAffectedTopologyBranches(ctx, affected)
	return nil
}

func (s *Service) ArchiveSite(ctx context.Context, siteID string) (*store.Site, error) {
	site, err := s.store.GetSite(ctx, siteID)
	if err != nil {
		return nil, err
	}
	s.cleanupSitePrivilege(ctx, site.ID, "site_archived")
	s.cleanupSiteDatabase(ctx, site.ID)
	now := nowRFC3339()

	s.topologyWriteMu.Lock()
	if err := s.store.SetSiteArchivedAt(ctx, site.ID, &now); err != nil {
		s.topologyWriteMu.Unlock()
		return nil, err
	}
	affected := s.rebuildTopologySnapshotLocked(ctx, nil)
	s.topologyWriteMu.Unlock()

	s.invalidateSiteCache(site.ID, true)
	s.invalidateAffectedTopologyBranches(ctx, affected)
	if s.transfers != nil {
		s.transfers.cancelSite(site.ID, "transfer canceled because site was archived")
	}
	s.logActivity(ctx, AdminActor(), "site.archive", site.ID, "", "allow", "ok")
	s.notifySiteChanged(site.ID)
	return s.store.GetSite(ctx, site.ID)
}

func (s *Service) UnarchiveSite(ctx context.Context, siteID string) (*store.Site, error) {
	site, err := s.store.GetSite(ctx, siteID)
	if err != nil {
		return nil, err
	}
	s.topologyWriteMu.Lock()
	if err := s.store.SetSiteArchivedAt(ctx, site.ID, nil); err != nil {
		s.topologyWriteMu.Unlock()
		return nil, err
	}
	affected := s.rebuildTopologySnapshotLocked(ctx, nil)
	s.topologyWriteMu.Unlock()

	s.invalidateAffectedTopologyBranches(ctx, affected)
	s.logActivity(ctx, AdminActor(), "site.unarchive", site.ID, "", "allow", "ok")
	s.notifySiteChanged(site.ID)
	return s.store.GetSite(ctx, site.ID)
}

// DeleteSite permanently removes a site, its cascaded SQLite history/permissions,
// its stored PSK & proxy credentials, cached plugin state/transports, and downloaded script staging files.
func (s *Service) DeleteSite(ctx context.Context, siteID string) error {
	site, err := s.store.GetSite(ctx, siteID)
	if err != nil {
		return err
	}
	s.topologyWriteMu.Lock()
	if refErr := s.checkSiteInUseAsProxyLocked(ctx, site.ID); refErr != nil {
		s.topologyWriteMu.Unlock()
		return refErr
	}
	if err := s.store.DeleteSite(ctx, site.ID); err != nil {
		s.topologyWriteMu.Unlock()
		return err
	}
	affected := s.rebuildTopologySnapshotLocked(ctx, nil)
	s.topologyWriteMu.Unlock()

	s.cleanupSitePrivilege(ctx, site.ID, "site_deleted")
	s.cleanupSiteDatabase(ctx, site.ID)
	s.cleanupSiteJavaExecArtifacts(site.ID)

	if site.ID != "" {
		_ = os.RemoveAll(filepath.Join(s.workspaceDir, "exports", "database", site.ID))
	}

	s.unregisterSiteEvictIdle(site.ID)
	s.mu.Lock()
	delete(s.pluginClients, site.ID)
	s.mu.Unlock()
	s.sessions.RemoveSite(site.ID)
	if s.tunnels != nil {
		s.tunnels.RemoveHop(site.ID)
	}
	s.invalidateAffectedTopologyBranches(ctx, affected)

	if s.transfers != nil {
		s.transfers.pruneSite(site.ID)
	}
	if site.ID != "" {
		_ = os.RemoveAll(filepath.Join(s.downloadsDir, "scripts", site.ID))
	}

	s.logActivityWithDetails(ctx, AdminActor(), "site.delete", site.ID, "", "allow", "ok", &store.ActivityDetails{
		Summary: "Permanently deleted site and associated credentials",
		Params: map[string]any{
			"site_name": site.Name,
			"runtime":   site.Runtime,
		},
		Result: map[string]any{
			"deleted": true,
		},
		HighRisk: true,
	})
	s.notifySiteChanged(site.ID)
	return nil
}

func (s *Service) GetSite(ctx context.Context, siteID string) (*store.Site, error) {
	return s.store.GetSite(ctx, siteID)
}

func (s *Service) ListSites(ctx context.Context, includeArchived bool) ([]store.Site, error) {
	return s.store.ListSites(ctx, includeArchived)
}

type PreviewScriptResult struct {
	DraftID                   string                     `json:"draft_id"`
	Script                    *scriptgen.GeneratedScript `json:"script"`
	PSKHex                    string                     `json:"-"`
	MatchedSiteID             string                     `json:"matched_site_id,omitempty"`
	MatchedSiteName           string                     `json:"matched_site_name,omitempty"`
	MatchedTrafficProfileID   string                     `json:"matched_traffic_profile_id,omitempty"`
	MatchedTrafficProfileHash string                     `json:"matched_traffic_profile_hash,omitempty"`
}

func (s *Service) PreviewScriptWithProfile(runtime, profile, draftID string) (*PreviewScriptResult, error) {
	return s.PreviewScriptWithOptions(context.Background(), runtime, profile, draftID, nil)
}

func (s *Service) PreviewScriptWithOptions(ctx context.Context, runtime, profile, draftID string, javaOpts *javagen.JavaOptions) (*PreviewScriptResult, error) {
	var tp *traffic.TrafficProfile
	if javaOpts != nil {
		tp = javaOpts.TrafficProfile
	}
	return s.PreviewScriptWithTrafficProfile(ctx, runtime, profile, draftID, javaOpts, tp)
}

func (s *Service) PreviewScriptWithTrafficProfile(ctx context.Context, runtime, profile, draftID string, javaOpts *javagen.JavaOptions, trafficProfile *traffic.TrafficProfile) (*PreviewScriptResult, error) {
	return s.PreviewScriptWithAllOptions(ctx, runtime, profile, draftID, javaOpts, nil, trafficProfile)
}

func (s *Service) PreviewScriptWithAllOptions(ctx context.Context, runtime, profile, draftID string, javaOpts *javagen.JavaOptions, dotnetOpts *scriptgen.DotNetOptions, trafficProfile *traffic.TrafficProfile) (*PreviewScriptResult, error) {
	rt := strings.TrimSpace(runtime)
	switch rt {
	case "java", "php", "dotnet", "nodejs", "asp":
	default:
		return nil, fmt.Errorf("%w: unsupported runtime %q", ErrInvalidInput, rt)
	}
	resolvedDraftID := strings.TrimSpace(draftID)
	var (
		psk []byte
		err error
	)
	switch {
	case resolvedDraftID != "":
		psk, err = s.resolveDraftPSK(resolvedDraftID)
		if err != nil {
			return nil, err
		}
	case trafficProfile != nil:
		if strings.TrimSpace(trafficProfile.Password) != "" || strings.TrimSpace(trafficProfile.PSKHex) != "" {
			resolved, _, pskErr := trafficProfile.ResolvePSK()
			if pskErr != nil {
				return nil, fmt.Errorf("%w: %w", ErrInvalidInput, pskErr)
			}
			psk = resolved
			resolvedDraftID = s.createDraftPSKFromBytes(psk)
		} else {
			resolvedDraftID, psk, err = s.createDraftPSK()
			if err != nil {
				return nil, err
			}
		}
	default:
		resolvedDraftID, psk, err = s.createDraftPSK()
		if err != nil {
			return nil, err
		}
	}
	hexStr := hex.EncodeToString(psk)
	var gen *scriptgen.GeneratedScript
	switch {
	case rt == "java" && javaOpts != nil:
		options := *javaOpts
		if trafficProfile != nil {
			options.TrafficProfile = trafficProfile
		} else if options.TrafficProfile == nil {
			defaultProfile := traffic.DefaultTrafficProfile()
			options.TrafficProfile = &defaultProfile
		}
		gen, err = scriptgen.GenerateWithOptions(ctx, rt, profile, hexStr, &options)
	case dotnetOpts != nil:
		gen, err = scriptgen.GenerateWithDotNetOptions(rt, profile, hexStr, dotnetOpts, trafficProfile)
	case trafficProfile != nil:
		gen, err = scriptgen.GenerateWithTrafficProfile(rt, profile, hexStr, trafficProfile)
	default:
		gen, err = scriptgen.GenerateWithProfile(rt, profile, hexStr)
	}
	if err != nil {
		return nil, wrapScriptGenError(err)
	}
	return &PreviewScriptResult{
		DraftID: resolvedDraftID,
		Script:  gen,
		PSKHex:  hexStr,
	}, nil
}

func wrapScriptGenError(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, scriptgen.ErrInvalidInput) || errors.Is(err, javagen.ErrInvalidInput) {
		return fmt.Errorf("%w: %w", ErrInvalidInput, err)
	}
	return err
}

type DraftConnectionInput struct {
	Runtime           string                  `json:"runtime"`
	Endpoint          string                  `json:"endpoint"`
	ProxyMode         string                  `json:"proxy_mode,omitempty"`
	ProxyURL          string                  `json:"proxy_url"`
	ProxySiteID       string                  `json:"proxy_site_id,omitempty"`
	AllowHopUpgrade   bool                    `json:"allow_hop_upgrade,omitempty"`
	TLSVerify         bool                    `json:"tls_verify"`
	CACertPEM         string                  `json:"ca_cert_pem"`
	TLSFingerprint    string                  `json:"tls_fingerprint,omitempty"`
	TLSJA3            string                  `json:"tls_ja3,omitempty"`
	CustomHeaders     map[string]string       `json:"custom_headers,omitempty"`
	CustomQueryParams map[string]string       `json:"custom_query_params,omitempty"`
	TrafficProfile    *traffic.TrafficProfile `json:"traffic_profile,omitempty"`
	TrafficProfileID  string                  `json:"traffic_profile_id,omitempty"`
	DraftID           string                  `json:"draft_id"`
	PSKHex            string                  `json:"psk_hex,omitempty"`
}

type DraftConnectionResult struct {
	OK              bool   `json:"ok"`
	RuntimeReported string `json:"runtime_reported"`
	RTTMS           int64  `json:"rtt_ms"`
	RuntimeMatch    bool   `json:"runtime_match"`
}

func isBareVersionString(s string) bool {
	if s == "" || s[0] < '0' || s[0] > '9' {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c >= '0' && c <= '9') || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c == '.' || c == '_' || c == '-' || c == '+' {
			continue
		}
		return false
	}
	return true
}

func runtimesMatch(expected, reported string) bool {
	norm := func(v string) string {
		s := strings.ToLower(strings.TrimSpace(v))
		switch {
		case strings.HasPrefix(s, "node"):
			return "nodejs"
		case strings.HasPrefix(s, "dotnet") || strings.HasPrefix(s, ".net") || strings.HasPrefix(s, "csharp"):
			return "dotnet"
		case strings.HasPrefix(s, "php"):
			return "php"
		case strings.HasPrefix(s, "java") || strings.HasPrefix(s, "jsp"):
			return "java"
		case strings.HasPrefix(s, "asp") || strings.Contains(s, "jscript"):
			return "asp"
		default:
			return s
		}
	}
	e := norm(expected)
	r := norm(reported)
	if e == "" || r == "" || e == r {
		return true
	}
	// Legacy Java and PHP connectors reported bare version strings without a runtime prefix.
	return (e == "java" || e == "php") && isBareVersionString(r)
}

// TestDraftConnection probes a not-yet-saved site configuration using an ephemeral transport and PSK.
func (s *Service) TestDraftConnection(ctx context.Context, in DraftConnectionInput) (*DraftConnectionResult, error) {
	if in.TrafficProfile == nil && strings.TrimSpace(in.TrafficProfileID) != "" {
		profile, err := s.resolveTrafficProfile(ctx, in.TrafficProfileID)
		if err != nil {
			return nil, err
		}
		in.TrafficProfile = profile
	}
	ep, err := validateEndpointURL(in.Endpoint)
	if err != nil {
		return nil, err
	}
	if ep == "" {
		return nil, &carrier.TransportError{Code: carrier.TransportErrInvalidEndpoint, Message: "endpoint URL is required"}
	}
	var pskRaw []byte
	switch {
	case strings.TrimSpace(in.PSKHex) != "":
		pskRaw, err = hex.DecodeString(strings.TrimSpace(in.PSKHex))
		if err != nil || len(pskRaw) != 32 {
			return nil, fmt.Errorf("%w: psk_hex must be 64 hexadecimal characters", ErrInvalidInput)
		}
	case strings.TrimSpace(in.DraftID) != "":
		pskRaw, err = s.resolveDraftPSK(in.DraftID)
		if err != nil {
			return nil, err
		}
	case in.TrafficProfile != nil:
		pskRaw, _, err = in.TrafficProfile.ResolvePSK()
		if err != nil {
			return nil, fmt.Errorf("%w: %w", ErrInvalidInput, err)
		}
	default:
		return nil, fmt.Errorf("%w: traffic_profile_id or draft_id is required", ErrInvalidInput)
	}
	fullProxy, proxySiteID, err := resolveSiteProxyInputs(in.ProxyMode, in.ProxyURL, in.ProxySiteID)
	if err != nil {
		return nil, err
	}

	var (
		dialContext     netdial.DialFunc
		poolOpts        = netdial.DirectPoolOptions()
		routeKey        string
		upgradedHopIDs  []string
		hopChainForWait []string
	)
	if proxySiteID != "" {
		snap := s.topology.Load()
		if err := s.validateProxySiteTarget(snap, "", proxySiteID); err != nil {
			return nil, err
		}
		hopNode := snap.Nodes[proxySiteID]
		hopChainForWait = slices.Clone(hopNode.RouteChain)
		var missingIDs []string
		var missingNames []string
		for _, hopID := range hopChainForWait {
			sess, ok := s.sessions.GetSession(hopID)
			if !ok || sess == nil || sess.MuxSession() == nil || sess.MuxSession().IsClosed() {
				missingIDs = append(missingIDs, hopID)
				name := hopID
				if n := snap.Nodes[hopID]; n != nil && strings.TrimSpace(n.SiteName) != "" {
					name = n.SiteName
				}
				missingNames = append(missingNames, name)
			}
		}
		if len(missingIDs) > 0 && !in.AllowHopUpgrade {
			return nil, &TunnelHopUpgradeRequiredError{
				SiteIDs:   missingIDs,
				SiteNames: missingNames,
			}
		}
		upgradedHopIDs = missingIDs
		allowAutoStage := in.AllowHopUpgrade
		if s.tunnels != nil {
			dialContext = s.tunnels.SiteNetDialer(proxySiteID, hopNode.RouteKey, &allowAutoStage, false)
		}
		poolOpts = netdial.SiteProxyPoolOptions()
		routeKey = "draft:" + hopNode.RouteKey
		fullProxy = ""
	}

	pctx, cancel := context.WithTimeout(ctx, s.pingTimeout)
	defer cancel()

	siteBaseID, err := envelope.DefaultSiteBaseID(pskRaw)
	if err != nil {
		return nil, err
	}
	mgr := session.NewManager()
	defer mgr.Close()
	normDraftFP, normDraftJA3, _, tlsErr := tlsfp.ValidateConfig(in.TLSFingerprint, in.TLSJA3)
	if tlsErr != nil {
		return nil, fmt.Errorf("%w: %w", ErrInvalidInput, tlsErr)
	}
	sess, err := mgr.RegisterSite(session.SiteSpec{
		SiteID:            "draft",
		SiteBaseID:        siteBaseID,
		PSK:               pskRaw,
		Endpoint:          ep,
		RouteKey:          routeKey,
		ProxyURL:          fullProxy,
		DialContext:       dialContext,
		PoolOptions:       poolOpts,
		TLSVerify:         in.TLSVerify,
		CACertPEM:         strings.TrimSpace(in.CACertPEM),
		TLSFingerprint:    normDraftFP,
		TLSJA3:            normDraftJA3,
		CustomHeaders:     in.CustomHeaders,
		CustomQueryParams: in.CustomQueryParams,
		TrafficProfile:    in.TrafficProfile,
		Timeout:           s.pingTimeout,
		Runtime:           in.Runtime,
	})
	if err != nil {
		return nil, err
	}

	start := time.Now()
	capabilities, err := sess.Capabilities(pctx)
	if in.AllowHopUpgrade && len(upgradedHopIDs) > 0 {
		for _, hopID := range upgradedHopIDs {
			if hopSess, ok := s.sessions.GetSession(hopID); ok && hopSess != nil && hopSess.MuxSession() != nil {
				s.logActivityWithDetails(ctx, AdminActor(), "site.transport.upgrade", hopID, "", "allow", "ok", &store.ActivityDetails{
					Summary: "Auto-upgraded proxy hop transport during draft connection test",
					Params:  map[string]any{"source": "test_draft", "transport": string(hopSess.ActiveTransport())},
				})
			}
		}
	}
	if err != nil {
		return nil, err
	}
	if isNativeWebSocketSite(ep, capabilities) &&
		capabilities != nil &&
		capabilities.Capabilities.MemoryResident &&
		capabilities.Capabilities.WebSocketUpgrade {
		if _, _, err := sess.EnsureStreamSession(pctx, session.EnsureStreamOptions{
			PreferredMode:  handshake.TransportWebSocket,
			AllowAutoStage: true,
			RecordCooldown: false,
		}); err != nil {
			return nil, err
		}
	}
	rtt := time.Since(start).Milliseconds()
	return &DraftConnectionResult{
		OK:              true,
		RuntimeReported: runtimeLabel(capabilities),
		RTTMS:           rtt,
		RuntimeMatch:    runtimesMatch(in.Runtime, capabilities.Runtime.Language),
	}, nil
}

// GenerateScript generates the inline-PSK management script for a site, reusing its current PSK by default.
func (s *Service) GenerateScript(ctx context.Context, siteID string) (*scriptgen.GeneratedScript, error) {
	return s.GenerateScriptWithProfile(ctx, AdminActor(), siteID, "")
}

func (s *Service) GenerateScriptAs(ctx context.Context, actor Actor, siteID string) (*scriptgen.GeneratedScript, error) {
	return s.GenerateScriptWithProfile(ctx, actor, siteID, "")
}

func (s *Service) GenerateScriptWithProfile(ctx context.Context, actor Actor, siteID, profile string) (*scriptgen.GeneratedScript, error) {
	return s.GenerateScriptWithOptions(ctx, actor, siteID, profile, nil)
}

func (s *Service) GenerateScriptWithOptions(ctx context.Context, actor Actor, siteID, profile string, javaOpts *javagen.JavaOptions) (*scriptgen.GeneratedScript, error) {
	return s.GenerateScriptWithTrafficProfile(ctx, actor, siteID, profile, javaOpts, nil)
}

func (s *Service) GenerateScriptWithTrafficProfile(ctx context.Context, actor Actor, siteID, profile string, javaOpts *javagen.JavaOptions, targetTrafficProfile *traffic.TrafficProfile) (*scriptgen.GeneratedScript, error) {
	return s.generateScriptWithRuntime(ctx, actor, siteID, profile, javaOpts, nil, targetTrafficProfile, "")
}

// GenerateScriptWithRuntime compiles with a requested runtime and persists that
// runtime only after generation has completed successfully.
func (s *Service) GenerateScriptWithRuntime(ctx context.Context, actor Actor, siteID, runtime, profile string, javaOpts *javagen.JavaOptions, targetTrafficProfile *traffic.TrafficProfile) (*scriptgen.GeneratedScript, error) {
	return s.generateScriptWithRuntime(ctx, actor, siteID, profile, javaOpts, nil, targetTrafficProfile, runtime)
}

func (s *Service) GenerateScriptWithAllOptions(ctx context.Context, actor Actor, siteID, runtime, profile string, javaOpts *javagen.JavaOptions, dotnetOpts *scriptgen.DotNetOptions, targetTrafficProfile *traffic.TrafficProfile) (*scriptgen.GeneratedScript, error) {
	return s.generateScriptWithRuntime(ctx, actor, siteID, profile, javaOpts, dotnetOpts, targetTrafficProfile, runtime)
}

func (s *Service) generateScriptWithRuntime(ctx context.Context, actor Actor, siteID, profile string, javaOpts *javagen.JavaOptions, dotnetOpts *scriptgen.DotNetOptions, targetTrafficProfile *traffic.TrafficProfile, runtimeOverride string) (*scriptgen.GeneratedScript, error) {
	site, err := s.store.GetSite(ctx, siteID)
	if err != nil {
		return nil, err
	}
	if actor.Type == "mcp" && site.ArchivedAt != nil {
		s.logActivity(ctx, actor, "site.generate_script", site.ID, "", "deny", "site_archived")
		return nil, ErrSiteArchived
	}
	trafficProfile, profileErr := s.resolveSiteScriptTrafficProfile(ctx, site.ID, targetTrafficProfile)
	if profileErr != nil {
		return nil, profileErr
	}
	var psk []byte
	if targetTrafficProfile != nil {
		if resolved, _, pskErr := trafficProfile.ResolvePSK(); pskErr == nil {
			psk = resolved
		}
	}
	if len(psk) == 0 {
		psk, err = decodeSitePSK(site)
		if err != nil {
			return nil, ErrCredentialMissing
		}
	}
	runtime := site.Runtime
	if strings.TrimSpace(runtimeOverride) != "" {
		runtime = strings.ToLower(strings.TrimSpace(runtimeOverride))
		switch runtime {
		case "java", "php", "dotnet", "nodejs", "asp":
		default:
			return nil, fmt.Errorf("%w: unsupported runtime %q", ErrInvalidInput, runtimeOverride)
		}
		if runtime != site.Runtime && !isTunnelCapableRuntime(runtime) {
			s.topologyWriteMu.Lock()
			refErr := s.checkSiteInUseAsProxyLocked(ctx, site.ID)
			s.topologyWriteMu.Unlock()
			if refErr != nil {
				return nil, refErr
			}
		}
	}
	var gen *scriptgen.GeneratedScript
	if runtime == "java" && javaOpts != nil {
		options := *javaOpts
		options.TrafficProfile = trafficProfile
		gen, err = scriptgen.GenerateWithOptions(ctx, runtime, profile, hex.EncodeToString(psk), &options)
		if err == nil {
			s.preserveExistingUserAgentPatch(site.ID, &options, gen)
		}
	} else {
		gen, err = scriptgen.GenerateWithDotNetOptions(runtime, profile, hex.EncodeToString(psk), dotnetOpts, trafficProfile)
	}
	if err != nil {
		return nil, wrapScriptGenError(err)
	}
	if runtimeOverride != "" && runtime != site.Runtime {
		if _, err := s.UpdateSiteAs(ctx, actor, site.ID, UpdateSiteInput{Runtime: &runtime}); err != nil {
			return nil, err
		}
	}
	gen.TrafficProfile = trafficProfile
	gen.TrafficProfileID = trafficProfile.ID
	gen.TrafficProfileHash = trafficProfile.Hash
	if trafficProfile.Hash != "" {
		if err := s.store.UpdateSitePendingTrafficHash(ctx, site.ID, trafficProfile.Hash); err != nil {
			return nil, err
		}
	}
	s.logActivity(ctx, actor, "site.generate_script", site.ID, "", "allow", "ok")
	return gen, nil
}

func (s *Service) ConfirmDeployment(ctx context.Context, actor Actor, siteID, hash string) (*store.Site, error) {
	site, err := s.store.GetSite(ctx, siteID)
	if err != nil {
		return nil, err
	}
	if actor.Type == "mcp" && site.ArchivedAt != nil {
		s.logActivity(ctx, actor, "site.deployment.confirm", siteID, "", "deny", "site_archived")
		return nil, ErrSiteArchived
	}
	hash = strings.TrimSpace(hash)
	if hash == "" {
		s.logActivity(ctx, actor, "site.deployment.confirm", siteID, "", "deny", "traffic_profile_hash_required")
		return nil, fmt.Errorf("%w: traffic profile hash is required", ErrInvalidInput)
	}
	if err := s.store.ConfirmSiteDeployment(ctx, siteID, hash); err != nil {
		if errors.Is(err, store.ErrConflict) {
			s.logActivity(ctx, actor, "site.deployment.confirm", siteID, "", "deny", "deployment_hash_mismatch")
			return nil, fmt.Errorf("%w: deployment hash does not match pending or active profile", ErrInvalidInput)
		}
		return nil, err
	}
	s.invalidateSiteCache(siteID, false)
	s.logActivityWithDetails(ctx, actor, "site.deployment.confirm", siteID, "", "allow", "ok", &store.ActivityDetails{
		Summary: "Confirmed deployment of traffic profile",
		Params:  map[string]any{"traffic_profile_hash": hash},
		Result:  map[string]any{"deployed_traffic_hash": hash},
	})
	return s.store.GetSite(ctx, site.ID)
}

func (s *Service) preserveExistingUserAgentPatch(siteID string, javaOpts *javagen.JavaOptions, gen *scriptgen.GeneratedScript) {
	if javaOpts == nil || javaOpts.TrafficMatch == nil || gen == nil || gen.ConnectionPatch == nil || len(gen.ConnectionPatch.SuggestedHeaders) == 0 {
		return
	}
	if javaOpts.TrafficProfile != nil && len(javaOpts.TrafficProfile.Request.Match) > 0 {
		return
	}
	if !strings.EqualFold(strings.TrimSpace(javaOpts.TrafficMatch.Mode), "header") {
		return
	}
	if !strings.EqualFold(strings.TrimSpace(javaOpts.TrafficMatch.Name), "User-Agent") {
		return
	}
	existingHeaders, err := s.GetSiteCustomHeaders(context.Background(), siteID)
	if err != nil || len(existingHeaders) == 0 {
		return
	}
	var existingUA string
	for k, v := range existingHeaders {
		if strings.EqualFold(strings.TrimSpace(k), "User-Agent") {
			existingUA = strings.TrimSpace(v)
			break
		}
	}
	if !scriptgen.PreservesExistingUserAgentForGate(existingUA, javaOpts.TrafficMatch.Value) {
		return
	}
	for k := range gen.ConnectionPatch.SuggestedHeaders {
		if strings.EqualFold(strings.TrimSpace(k), "User-Agent") {
			gen.ConnectionPatch.SuggestedHeaders[k] = existingUA
			return
		}
	}
}

func (s *Service) resolveSiteScriptTrafficProfile(ctx context.Context, siteID string, override *traffic.TrafficProfile) (*traffic.TrafficProfile, error) {
	if override != nil {
		withHash, err := override.WithHash()
		if err != nil {
			return nil, fmt.Errorf("%w: %w", ErrInvalidInput, err)
		}
		return &withHash, nil
	}
	return s.GetSiteTrafficProfile(ctx, siteID)
}

type DownloadedArtifact struct {
	Filename    string `json:"filename"`
	ContentType string `json:"content_type"`
	Encoding    string `json:"encoding"`
	Content     string `json:"content"`
	LocalPath   string `json:"local_path"`
	SizeBytes   int    `json:"size_bytes"`
	SHA256      string `json:"sha256"`
}

type DownloadedScript struct {
	SiteID    string                     `json:"site_id"`
	LocalPath string                     `json:"local_path"`
	SizeBytes int                        `json:"size_bytes"`
	Artifacts []DownloadedArtifact       `json:"artifacts,omitempty"`
	Script    *scriptgen.GeneratedScript `json:"script"`
}

// DownloadScriptToWorkspaceWithOptions generates the site's script or Java CLI artifact(s) and writes them atomically (0600).
func (s *Service) DownloadScriptToWorkspaceWithOptions(ctx context.Context, actor Actor, siteID, saveAs, profile string, javaOpts *javagen.JavaOptions) (*DownloadedScript, error) {
	return s.DownloadScriptToWorkspaceWithTrafficProfile(ctx, actor, siteID, saveAs, profile, javaOpts, nil)
}

// DownloadScriptToWorkspaceWithTrafficProfile generates the site's script for an optional target traffic profile without mutating the site's active traffic profile.
func (s *Service) DownloadScriptToWorkspaceWithTrafficProfile(ctx context.Context, actor Actor, siteID, saveAs, profile string, javaOpts *javagen.JavaOptions, targetTrafficProfile *traffic.TrafficProfile) (*DownloadedScript, error) {
	return s.DownloadScriptToWorkspaceWithAllOptions(ctx, actor, siteID, saveAs, profile, javaOpts, nil, targetTrafficProfile)
}

func (s *Service) DownloadScriptToWorkspaceWithAllOptions(ctx context.Context, actor Actor, siteID, saveAs, profile string, javaOpts *javagen.JavaOptions, dotnetOpts *scriptgen.DotNetOptions, targetTrafficProfile *traffic.TrafficProfile) (*DownloadedScript, error) {
	gen, err := s.GenerateScriptWithAllOptions(ctx, actor, siteID, "", profile, javaOpts, dotnetOpts, targetTrafficProfile)
	if err != nil {
		return nil, err
	}
	scriptsDir := filepath.Join(s.downloadsDir, "scripts")
	if err := os.MkdirAll(scriptsDir, 0o700); err != nil {
		return nil, err
	}
	dl, auditPath, err := writeGeneratedArtifactsToWorkspace(scriptsDir, siteID, saveAs, gen)
	if err != nil {
		if auditPath != "" {
			s.logActivity(ctx, actor, "site.download_script", siteID, sanitizePath(auditPath), "deny", errorCodeOf(err))
		}
		return nil, err
	}
	s.logActivity(ctx, actor, "site.download_script", siteID, sanitizePath(auditPath), "allow", "ok")
	return dl, nil
}

type decodedArtifact struct {
	meta     scriptgen.ScriptArtifact
	filename string
	data     []byte
}

func decodeArtifactBytes(art scriptgen.ScriptArtifact) ([]byte, error) {
	enc := strings.ToLower(strings.TrimSpace(art.Encoding))
	switch enc {
	case "", "utf8":
		return []byte(art.Content), nil
	case "base64":
		decoded, err := base64.StdEncoding.DecodeString(art.Content)
		if err != nil {
			return nil, fmt.Errorf("%w: decode base64 artifact %q: %w", javagen.ErrIntegrity, art.Filename, err)
		}
		return decoded, nil
	default:
		return nil, fmt.Errorf("%w: unsupported artifact encoding %q for %q", javagen.ErrIntegrity, art.Encoding, art.Filename)
	}
}

func sanitizeArtifactFilename(name string) (string, error) {
	trimmed := strings.TrimSpace(name)
	if trimmed == "" || trimmed == "." || trimmed == ".." || filepath.Base(trimmed) != trimmed || strings.ContainsAny(trimmed, `/\`) {
		return "", fmt.Errorf("%w: invalid artifact filename %q", javagen.ErrIntegrity, name)
	}
	return trimmed, nil
}

func writeFileAtomic(dest string, data []byte) error {
	const perm = 0o600
	dir := filepath.Dir(dest)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(dest)+".tmp-*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	cleanup := func() {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
	}
	if _, err := tmp.Write(data); err != nil {
		cleanup()
		return err
	}
	if err := tmp.Sync(); err != nil {
		cleanup()
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	if err := os.Chmod(tmpPath, perm); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	if err := os.Rename(tmpPath, dest); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	return nil
}

func bundleArtifactsZip(items []decodedArtifact) ([]byte, error) {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, item := range items {
		w, err := zw.Create(item.filename)
		if err != nil {
			_ = zw.Close()
			return nil, err
		}
		if _, err := w.Write(item.data); err != nil {
			_ = zw.Close()
			return nil, err
		}
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func writeGeneratedArtifactsToWorkspace(scriptsDir, siteID, saveAs string, gen *scriptgen.GeneratedScript) (*DownloadedScript, string, error) {
	relPath := strings.TrimSpace(saveAs)
	if relPath == "" {
		relPath = filepath.Join(siteID, gen.Filename)
	}
	if filepath.IsAbs(relPath) {
		return nil, relPath, &fsmanager.Error{Code: "permission_denied", Message: "save_as must be a relative path inside workspace downloads/scripts directory"}
	}
	safeDest, err := fsmanager.EnsureWithinLocalDir(scriptsDir, relPath)
	if err != nil {
		return nil, relPath, err
	}

	if len(gen.Artifacts) == 0 {
		contentBytes := []byte(gen.Content)
		if err := writeFileAtomic(safeDest, contentBytes); err != nil {
			return nil, "", err
		}
		return &DownloadedScript{
			SiteID:    siteID,
			LocalPath: safeDest,
			SizeBytes: len(contentBytes),
			Script:    gen,
		}, relPath, nil
	}

	decoded := make([]decodedArtifact, 0, len(gen.Artifacts))
	seenNames := make(map[string]struct{}, len(gen.Artifacts))
	for _, art := range gen.Artifacts {
		cleanName, err := sanitizeArtifactFilename(art.Filename)
		if err != nil {
			return nil, "", err
		}
		if _, dup := seenNames[cleanName]; dup {
			return nil, "", fmt.Errorf("%w: duplicate artifact filename %q", javagen.ErrIntegrity, cleanName)
		}
		seenNames[cleanName] = struct{}{}
		raw, err := decodeArtifactBytes(art)
		if err != nil {
			return nil, "", err
		}
		decoded = append(decoded, decodedArtifact{
			meta:     art,
			filename: cleanName,
			data:     raw,
		})
	}

	if len(decoded) == 1 {
		item := decoded[0]
		if err := writeFileAtomic(safeDest, item.data); err != nil {
			return nil, "", err
		}
		return &DownloadedScript{
			SiteID:    siteID,
			LocalPath: safeDest,
			SizeBytes: len(item.data),
			Artifacts: []DownloadedArtifact{{
				Filename:    item.filename,
				ContentType: item.meta.ContentType,
				Encoding:    item.meta.Encoding,
				Content:     item.meta.Content,
				LocalPath:   safeDest,
				SizeBytes:   len(item.data),
				SHA256:      item.meta.SHA256,
			}},
			Script: gen,
		}, relPath, nil
	}

	if strings.HasSuffix(strings.ToLower(relPath), ".zip") {
		zipBytes, err := bundleArtifactsZip(decoded)
		if err != nil {
			return nil, "", err
		}
		if err := writeFileAtomic(safeDest, zipBytes); err != nil {
			return nil, "", err
		}
		entries := make([]DownloadedArtifact, len(decoded))
		for i, item := range decoded {
			entries[i] = DownloadedArtifact{
				Filename:    item.filename,
				ContentType: item.meta.ContentType,
				Encoding:    item.meta.Encoding,
				Content:     item.meta.Content,
				LocalPath:   safeDest,
				SizeBytes:   len(item.data),
				SHA256:      item.meta.SHA256,
			}
		}
		return &DownloadedScript{
			SiteID:    siteID,
			LocalPath: safeDest,
			SizeBytes: len(zipBytes),
			Artifacts: entries,
			Script:    gen,
		}, relPath, nil
	}

	baseRelDir := siteID
	if strings.TrimSpace(saveAs) != "" {
		baseRelDir = filepath.Dir(relPath)
	}
	destPaths := make([]string, len(decoded))
	usedPaths := make(map[string]struct{}, len(decoded))
	for i, item := range decoded {
		var dest string
		if i == 0 && strings.TrimSpace(saveAs) != "" {
			dest = safeDest
		} else {
			itemRel := filepath.Join(baseRelDir, item.filename)
			resolved, err := fsmanager.EnsureWithinLocalDir(scriptsDir, itemRel)
			if err != nil {
				return nil, itemRel, err
			}
			dest = resolved
		}
		if _, dup := usedPaths[dest]; dup {
			return nil, "", fmt.Errorf("%w: artifact destination collision for %q", ErrInvalidInput, item.filename)
		}
		usedPaths[dest] = struct{}{}
		destPaths[i] = dest
	}

	written := make([]DownloadedArtifact, len(decoded))
	for i, item := range decoded {
		if err := writeFileAtomic(destPaths[i], item.data); err != nil {
			return nil, "", err
		}
		written[i] = DownloadedArtifact{
			Filename:    item.filename,
			ContentType: item.meta.ContentType,
			Encoding:    item.meta.Encoding,
			Content:     item.meta.Content,
			LocalPath:   destPaths[i],
			SizeBytes:   len(item.data),
			SHA256:      item.meta.SHA256,
		}
	}
	return &DownloadedScript{
		SiteID:    siteID,
		LocalPath: written[0].LocalPath,
		SizeBytes: written[0].SizeBytes,
		Artifacts: written,
		Script:    gen,
	}, relPath, nil
}

// RotateSiteKey generates a new 32-byte PSK, persists it in the secret store, and returns the updated script.
func (s *Service) RotateSiteKey(ctx context.Context, siteID string) (*scriptgen.GeneratedScript, error) {
	return s.RotateSiteKeyWithProfile(ctx, siteID, "")
}

func (s *Service) RotateSiteKeyWithProfile(ctx context.Context, siteID, profile string) (*scriptgen.GeneratedScript, error) {
	return s.RotateSiteKeyWithOptions(ctx, siteID, profile, nil)
}

func (s *Service) RotateSiteKeyWithOptions(ctx context.Context, siteID, profile string, javaOpts *javagen.JavaOptions) (*scriptgen.GeneratedScript, error) {
	return s.RotateSiteKeyWithTrafficProfile(ctx, siteID, profile, javaOpts, nil)
}

func (s *Service) RotateSiteKeyWithTrafficProfile(ctx context.Context, siteID, profile string, javaOpts *javagen.JavaOptions, targetTrafficProfile *traffic.TrafficProfile) (*scriptgen.GeneratedScript, error) {
	return s.rotateSiteKeyWithRuntime(ctx, siteID, "", profile, javaOpts, nil, targetTrafficProfile)
}

func (s *Service) RotateSiteKeyWithRuntime(ctx context.Context, siteID, runtime, profile string, javaOpts *javagen.JavaOptions, targetTrafficProfile *traffic.TrafficProfile) (*scriptgen.GeneratedScript, error) {
	return s.rotateSiteKeyWithRuntime(ctx, siteID, runtime, profile, javaOpts, nil, targetTrafficProfile)
}

func (s *Service) RotateSiteKeyWithAllOptions(ctx context.Context, siteID, runtime, profile string, javaOpts *javagen.JavaOptions, dotnetOpts *scriptgen.DotNetOptions, targetTrafficProfile *traffic.TrafficProfile) (*scriptgen.GeneratedScript, error) {
	return s.rotateSiteKeyWithRuntime(ctx, siteID, runtime, profile, javaOpts, dotnetOpts, targetTrafficProfile)
}

func (s *Service) rotateSiteKeyWithRuntime(ctx context.Context, siteID, runtimeOverride, profile string, javaOpts *javagen.JavaOptions, dotnetOpts *scriptgen.DotNetOptions, targetTrafficProfile *traffic.TrafficProfile) (*scriptgen.GeneratedScript, error) {
	s.rotateMu.Lock()
	defer s.rotateMu.Unlock()
	site, err := s.store.GetSite(ctx, siteID)
	if err != nil {
		return nil, err
	}
	oldPSK, err := decodeSitePSK(site)
	if err != nil {
		return nil, ErrCredentialMissing
	}
	oldPSKHex := hex.EncodeToString(oldPSK)
	psk, err := generatePSK()
	if err != nil {
		return nil, err
	}
	newPSKHex := hex.EncodeToString(psk)
	trafficProfile, profileErr := s.resolveSiteScriptTrafficProfile(ctx, site.ID, targetTrafficProfile)
	if profileErr != nil {
		return nil, profileErr
	}
	runtime := site.Runtime
	if strings.TrimSpace(runtimeOverride) != "" {
		runtime = strings.ToLower(strings.TrimSpace(runtimeOverride))
		switch runtime {
		case "java", "php", "dotnet", "nodejs", "asp":
		default:
			return nil, fmt.Errorf("%w: unsupported runtime %q", ErrInvalidInput, runtimeOverride)
		}
		if runtime != site.Runtime && !isTunnelCapableRuntime(runtime) {
			s.topologyWriteMu.Lock()
			refErr := s.checkSiteInUseAsProxyLocked(ctx, site.ID)
			s.topologyWriteMu.Unlock()
			if refErr != nil {
				return nil, refErr
			}
		}
	}
	var gen *scriptgen.GeneratedScript
	if runtime == "java" && javaOpts != nil {
		options := *javaOpts
		options.TrafficProfile = trafficProfile
		gen, err = scriptgen.GenerateWithOptions(ctx, runtime, profile, newPSKHex, &options)
		if err == nil {
			s.preserveExistingUserAgentPatch(site.ID, &options, gen)
		}
	} else {
		gen, err = scriptgen.GenerateWithDotNetOptions(runtime, profile, newPSKHex, dotnetOpts, trafficProfile)
	}
	if err != nil {
		return nil, wrapScriptGenError(err)
	}
	s.cleanupSitePrivilege(ctx, site.ID, "site_key_rotated")
	s.cleanupSiteDatabase(ctx, site.ID)

	s.topologyWriteMu.Lock()
	if err := s.store.UpdateSitePSKHex(ctx, site.ID, newPSKHex); err != nil {
		s.topologyWriteMu.Unlock()
		return nil, err
	}
	rollback := func(cause error, boundChanged, runtimeChanged, pendingChanged bool) error {
		rollbackCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		var rollbackErrs []error
		if err := s.store.UpdateSitePSKHex(rollbackCtx, site.ID, oldPSKHex); err != nil {
			rollbackErrs = append(rollbackErrs, fmt.Errorf("restore site credential: %w", err))
		}
		if pendingChanged {
			if err := s.store.UpdateSitePendingTrafficHash(rollbackCtx, site.ID, site.PendingTrafficHash); err != nil {
				rollbackErrs = append(rollbackErrs, fmt.Errorf("restore pending traffic hash: %w", err))
			}
		}
		if runtimeChanged {
			if err := s.store.UpdateSiteRuntime(rollbackCtx, site.ID, site.Runtime); err != nil {
				rollbackErrs = append(rollbackErrs, fmt.Errorf("restore site runtime: %w", err))
			}
		}
		if boundChanged {
			if err := s.store.SetSiteCredentialBound(rollbackCtx, site.ID, site.CredentialBound); err != nil {
				rollbackErrs = append(rollbackErrs, fmt.Errorf("restore credential binding: %w", err))
			}
		}
		_ = s.rebuildTopologySnapshotLocked(rollbackCtx, nil)
		s.topologyWriteMu.Unlock()
		s.invalidateSiteCache(site.ID, false)
		if len(rollbackErrs) == 0 {
			return cause
		}
		return errors.Join(append([]error{cause}, rollbackErrs...)...)
	}
	if err := s.store.SetSiteCredentialBound(ctx, site.ID, true); err != nil {
		return nil, rollback(err, true, false, false)
	}
	if runtimeOverride != "" && runtime != site.Runtime {
		if err := s.store.UpdateSiteRuntime(ctx, site.ID, runtime); err != nil {
			return nil, rollback(err, true, true, false)
		}
	}
	gen.TrafficProfile = trafficProfile
	gen.TrafficProfileID = trafficProfile.ID
	gen.TrafficProfileHash = trafficProfile.Hash
	if err := s.store.UpdateSitePendingTrafficHash(ctx, site.ID, trafficProfile.Hash); err != nil {
		return nil, rollback(err, true, runtimeOverride != "" && runtime != site.Runtime, true)
	}
	affected := s.rebuildTopologySnapshotLocked(ctx, nil)
	s.topologyWriteMu.Unlock()

	s.mu.Lock()
	delete(s.pluginClients, site.ID)
	s.mu.Unlock()
	s.invalidateSiteCache(site.ID, true)
	s.invalidateAffectedTopologyBranches(ctx, affected)
	s.logActivityWithDetails(ctx, AdminActor(), "site.rotate_key", site.ID, "", "allow", "ok", &store.ActivityDetails{
		Summary: "Rotated site PSK and regenerated connector script",
		Params: map[string]any{
			"runtime":            runtime,
			"profile":            profile,
			"traffic_profile_id": trafficProfile.ID,
			"credential_ref":     site.CredentialRef,
		},
		AuthScope: &store.ActivityAuthScope{
			RequiredScope: "admin:key_rotate",
		},
		Result: map[string]any{
			"script_filename":      gen.Filename,
			"traffic_profile_id":   gen.TrafficProfileID,
			"traffic_profile_hash": gen.TrafficProfileHash,
			"credential_bound":     true,
		},
		HighRisk: true,
	})
	s.notifySiteChanged(site.ID)
	return gen, nil
}

// ==================== Connection & Diagnostics ====================

type ConnectResult struct {
	Site            *store.Site     `json:"site"`
	RuntimeReported string          `json:"runtime_reported"`
	RTTMS           int64           `json:"rtt_ms"`
	AutoCollected   bool            `json:"auto_collected"`
	InitialSnapshot *store.Snapshot `json:"initial_snapshot,omitempty"`
	AutoCollectErr  string          `json:"auto_collect_error,omitempty"`
}

type resolvedSiteContext struct {
	Site              *store.Site
	Keys              envelope.DerivedKeys
	PSK               []byte
	FullProxy         string
	CustomHeaders     map[string]string
	CustomQueryParams map[string]string
	TrafficProfile    *traffic.TrafficProfile
}

func (s *Service) resolveActiveSiteAndKeys(ctx context.Context, siteID string) (*resolvedSiteContext, error) {
	site, err := s.store.GetSite(ctx, siteID)
	if err != nil {
		return nil, err
	}
	if site.ArchivedAt != nil {
		return nil, ErrSiteArchived
	}
	if site.LifecycleStatus == "revoked" {
		return nil, ErrSiteRevoked
	}
	if !site.CredentialBound {
		return nil, ErrCredentialUnbound
	}
	if strings.TrimSpace(site.Endpoint) == "" {
		return nil, &carrier.TransportError{Code: carrier.TransportErrInvalidEndpoint, Message: "site endpoint not configured"}
	}

	psk, err := decodeSitePSK(site)
	if err != nil {
		return nil, ErrCredentialMissing
	}
	siteBaseID, err := resolveSiteBaseID(psk, site.SiteBaseIDHex)
	if err != nil {
		return nil, err
	}
	keys, err := envelope.DeriveKeys(psk, siteBaseID)
	if err != nil {
		return nil, err
	}
	return &resolvedSiteContext{
		Site:              site,
		Keys:              keys,
		PSK:               append([]byte(nil), psk...),
		FullProxy:         site.ProxyURL,
		CustomHeaders:     site.CustomHeaders,
		CustomQueryParams: site.CustomQueryParams,
		TrafficProfile:    site.TrafficProfile,
	}, nil
}

// CheckConnection performs an authenticated ping with 10s hard timeout without triggering auto-collect.
func runtimeLabel(capabilities *handshake.EndpointCapabilities) string {
	if capabilities == nil {
		return ""
	}
	return strings.TrimSpace(capabilities.Runtime.Language + " " + capabilities.Runtime.Version)
}

func (s *Service) recordPrecheckConnectionError(siteID string, err error) {
	if errors.Is(err, store.ErrNotFound) || errors.Is(err, ErrSiteArchived) || errors.Is(err, ErrCredentialUnbound) {
		return
	}
	site, gerr := s.store.GetSite(context.Background(), siteID)
	if gerr != nil || site == nil || site.ArchivedAt != nil {
		return
	}
	// Preserve pending_deploy for never-connected sites that still have no endpoint configured.
	if strings.TrimSpace(site.Endpoint) == "" && site.LastConnectedAt == nil {
		return
	}
	code := errorCodeOf(err)
	if rerr := s.store.RecordSiteConnectionResult(context.Background(), site.ID, site.Endpoint, nil, code); rerr == nil {
		s.notifySiteChanged(site.ID)
	}
}

func (s *Service) CheckConnection(ctx context.Context, actor Actor, siteID string) (string, error) {
	return s.CheckConnectionWithOptions(ctx, actor, siteID, false)
}

func (s *Service) CheckConnectionWithOptions(ctx context.Context, actor Actor, siteID string, allowHopUpgrade bool) (string, error) {
	resolved, err := s.resolveActiveSiteAndKeys(ctx, siteID)
	if err != nil {
		s.recordPrecheckConnectionError(siteID, err)
		s.logActivity(ctx, actor, "site.check_connection", siteID, "", "deny", errorCodeOf(err))
		return "", err
	}
	if proxySiteID := strings.TrimSpace(resolved.Site.ProxySiteID); proxySiteID != "" {
		snap := s.topology.Load()
		var autoUpgrade bool
		if s.tunnels != nil {
			autoUpgrade = s.tunnels.Settings().AutoUpgradeSiteProxy
		}
		if snap != nil {
			if hopNode := snap.Nodes[proxySiteID]; hopNode != nil {
				var missingIDs []string
				var missingNames []string
				for _, hopID := range hopNode.RouteChain {
					hopSess, ok := s.sessions.GetSession(hopID)
					if !ok || hopSess == nil || hopSess.MuxSession() == nil || hopSess.MuxSession().IsClosed() {
						missingIDs = append(missingIDs, hopID)
						name := hopID
						if n := snap.Nodes[hopID]; n != nil && strings.TrimSpace(n.SiteName) != "" {
							name = n.SiteName
						}
						missingNames = append(missingNames, name)
					}
				}
				if len(missingIDs) > 0 && !autoUpgrade {
					if !allowHopUpgrade {
						upgradeErr := &TunnelHopUpgradeRequiredError{
							SiteIDs:   missingIDs,
							SiteNames: missingNames,
						}
						s.logActivity(ctx, actor, "site.check_connection", resolved.Site.ID, "", "deny", errorCodeOf(upgradeErr))
						return "", upgradeErr
					}
					// Upgrade missing hops from outermost upstream inward before checking the target site.
					for _, hopID := range slices.Backward(missingIDs) {
						if _, upErr := s.UpgradeSiteTransport(ctx, actor, hopID, "auto"); upErr != nil {
							s.logActivity(ctx, actor, "site.check_connection", resolved.Site.ID, "", "allow", errorCodeOf(upErr))
							return "", upErr
						}
					}
				}
			}
		}
	}
	pctx, cancel := context.WithTimeout(ctx, s.pingTimeout)
	defer cancel()
	sess, err := s.acquireSiteSession(resolved, s.pingTimeout)
	if err != nil {
		code := errorCodeOf(err)
		_ = s.store.RecordSiteConnectionResult(context.Background(), resolved.Site.ID, resolved.Site.Endpoint, nil, code)
		s.notifySiteChanged(resolved.Site.ID)
		s.logActivity(ctx, actor, "site.check_connection", resolved.Site.ID, "", "allow", code)
		return "", err
	}
	capabilities, err := sess.Handshake(pctx)
	if err != nil {
		if errors.Is(ctx.Err(), context.Canceled) {
			return "", ctx.Err()
		}
		code := errorCodeOf(err)
		_ = s.store.RecordSiteConnectionResult(context.Background(), resolved.Site.ID, resolved.Site.Endpoint, nil, code)
		s.notifySiteChanged(resolved.Site.ID)
		s.logActivity(ctx, actor, "site.check_connection", resolved.Site.ID, "", "allow", code)
		return "", err
	}
	if isNativeWebSocketSite(resolved.Site.Endpoint, capabilities) {
		if capabilities != nil &&
			capabilities.Capabilities.MemoryResident &&
			capabilities.Capabilities.WebSocketUpgrade &&
			sess.ActiveTransport() != handshake.TransportWebSocket {
			if _, err := sess.UpgradeTransport(pctx, handshake.TransportWebSocket); err != nil {
				if errors.Is(ctx.Err(), context.Canceled) {
					return "", ctx.Err()
				}
				code := errorCodeOf(err)
				_ = s.store.RecordSiteConnectionResult(context.Background(), resolved.Site.ID, resolved.Site.Endpoint, nil, code)
				s.notifySiteChanged(resolved.Site.ID)
				s.logActivity(ctx, actor, "site.check_connection", resolved.Site.ID, "", "allow", code)
				return "", err
			}
			if refreshed, capsErr := sess.Capabilities(pctx); capsErr == nil && refreshed != nil {
				capabilities = refreshed
			}
		}
	} else if preferred := strings.TrimSpace(resolved.Site.PreferredStreamMode); preferred != "" &&
		capabilities != nil &&
		capabilities.Capabilities.MemoryResident &&
		len(handshake.EffectiveStreamTransports(capabilities.Capabilities, nil, time.Now())) > 0 {
		if _, upErr := sess.UpgradeTransport(pctx, handshake.TransportMode(preferred)); upErr != nil {
			if errors.Is(ctx.Err(), context.Canceled) {
				return "", ctx.Err()
			}
			// Fall back to unary HTTP on stream dial failure so the online site stays reachable.
		} else if refreshed, capsErr := sess.Capabilities(pctx); capsErr == nil && refreshed != nil {
			capabilities = refreshed
		}
	}
	now := nowRFC3339()
	_ = s.store.RecordSiteConnectionResult(context.Background(), resolved.Site.ID, resolved.Site.Endpoint, &now, "")
	if capabilities != nil {
		_ = s.store.UpdateSiteCapabilities(context.Background(), resolved.Site.ID, capabilities)
	}
	s.notifySiteChanged(resolved.Site.ID)
	s.logActivity(ctx, actor, "site.check_connection", resolved.Site.ID, "", "allow", "ok")
	return runtimeLabel(capabilities), nil
}

// ConnectSite performs ping and, on first successful connection (no prior snapshot), automatically runs diag.sys_info.
func (s *Service) ConnectSite(ctx context.Context, actor Actor, siteID string) (*ConnectResult, error) {
	ReportProgress(ctx, 0, 2, "checking site connectivity")
	start := time.Now()
	rt, err := s.CheckConnection(ctx, actor, siteID)
	if err != nil {
		return nil, err
	}
	rtt := time.Since(start).Milliseconds()
	site, err := s.store.GetSite(ctx, siteID)
	if err != nil {
		return nil, err
	}
	res := &ConnectResult{
		Site:            site,
		RuntimeReported: rt,
		RTTMS:           rtt,
	}
	// Check if site already has a snapshot; if not, auto-collect initial diagnostic snapshot!
	if _, err := s.store.GetLatestSnapshot(ctx, siteID); errors.Is(err, store.ErrNotFound) {
		ReportProgress(ctx, 1, 2, "connected; collecting initial diagnostic snapshot")
		collectCtx := WithProgress(ctx, func(p, total float64, msg string) {
			if total > 0 {
				ReportProgress(ctx, 1+(p/total), 2, msg)
			}
		})
		snap, _, cerr := s.CollectSnapshot(collectCtx, actor, siteID, "")
		if cerr != nil {
			res.AutoCollectErr = errorCodeOf(cerr)
		} else {
			res.AutoCollected = true
			res.InitialSnapshot = snap
		}
	} else {
		ReportProgress(ctx, 2, 2, "connected")
	}
	return res, nil
}

// CollectSnapshot runs diag.sys_info v1.0.0 with per-site single concurrency, idempotency, and hard 30s timeout.
func (s *Service) CollectSnapshot(ctx context.Context, actor Actor, siteID, idempotencyKey string) (*store.Snapshot, *store.CollectionRun, error) {
	resolved, err := s.resolveActiveSiteAndKeys(ctx, siteID)
	if err != nil {
		s.recordPrecheckConnectionError(siteID, err)
		s.logActivity(ctx, actor, "diag.collect", siteID, "", "deny", errorCodeOf(err))
		return nil, nil, err
	}

	site := resolved.Site
	paramsHash := sha256Hex(site.ID + "|" + site.Endpoint + "|full")
	run := store.CollectionRun{
		ID:             newID("run"),
		SiteID:         site.ID,
		ClientID:       actor.ClientID,
		IdempotencyKey: strings.TrimSpace(idempotencyKey),
		ParamsHash:     paramsHash,
		StartedAt:      nowRFC3339(),
	}
	startedRun, reused, err := s.store.StartCollectionRun(ctx, run)
	if err != nil {
		if errors.Is(err, store.ErrAlreadyRunning) {
			if running, gerr := s.store.GetRunningRunForSite(ctx, site.ID); gerr == nil {
				s.logActivity(ctx, actor, "diag.collect", site.ID, "", "deny", "already_running")
				return nil, running, store.ErrAlreadyRunning
			}
		}
		s.logActivity(ctx, actor, "diag.collect", site.ID, "", "deny", errorCodeOf(err))
		return nil, nil, err
	}
	if reused {
		if startedRun.Status == "succeeded" {
			snap, gerr := s.store.GetSnapshot(ctx, startedRun.ID)
			if gerr == nil {
				return snap, startedRun, nil
			}
		}
		return nil, startedRun, nil
	}

	ReportProgress(ctx, 0, 3, "starting diagnostic snapshot collection")

	cctx, cancel := context.WithTimeout(ctx, s.collectTimeout)
	defer cancel()

	if err := cctx.Err(); err != nil {
		s.failRun(ctx, actor, startedRun.ID, site.ID, err)
		return nil, startedRun, err
	}

	sess, err := s.acquireSiteSession(resolved, s.collectTimeout)
	if err != nil {
		s.failRun(ctx, actor, startedRun.ID, site.ID, err)
		return nil, startedRun, err
	}

	payload, entry, _, _, err := s.resolveBuiltinPluginArtifact(cctx, site, resolved.Keys, sess, diag.DiagPluginID)
	if err != nil {
		s.failRun(ctx, actor, startedRun.ID, site.ID, err)
		return nil, startedRun, err
	}

	ReportProgress(ctx, 1, 3, "invoking diag.sys_info plugin on target")

	execResp, err := sess.InvokePlugin(cctx, session.PluginExecRequest{
		PluginID:  "diag.sys_info",
		PluginVer: "1.0.0",
		Payload:   payload,
		Entry:     entry,
		Args: map[string]any{
			"scope": "full",
		},
		TimeoutMS: uint32(minInt64(s.collectTimeout.Milliseconds(), 30000)),
	})
	if err != nil {
		s.failRun(ctx, actor, startedRun.ID, site.ID, err)
		return nil, startedRun, err
	}

	ReportProgress(ctx, 2, 3, "normalizing and persisting snapshot")

	if !execResp.OK {
		err = &session.SessionError{Code: execResp.ErrorCode, Message: execResp.ErrorMessage}
		s.failRun(ctx, actor, startedRun.ID, site.ID, err)
		return nil, startedRun, err
	}
	result, err := ntlv.LegacyResult(execResp.Data)
	if err != nil {
		s.failRun(ctx, actor, startedRun.ID, site.ID, err)
		return nil, startedRun, err
	}
	diagRes, err := diag.ParseAndValidateSysInfo(result, diag.ParseDiagOptions{
		Now:        time.Now().UTC(),
		Scope:      diag.ProbeScopeFull,
		DurationMS: execResp.DurationMS,
	})
	if err != nil {
		s.failRun(ctx, actor, startedRun.ID, site.ID, err)
		return nil, startedRun, err
	}
	norm := diagRes.Snapshot

	receivedAt := nowRFC3339()
	summary := buildCompactSummary(startedRun.ID, receivedAt, norm)
	bodyBytes, err := json.Marshal(norm)
	if err != nil {
		s.failRun(ctx, actor, startedRun.ID, site.ID, err)
		return nil, startedRun, err
	}

	observedAt := receivedAt
	if norm.Meta.ObservedAt != nil {
		observedAt = norm.Meta.ObservedAt.UTC().Format(time.RFC3339Nano)
	}
	snap := store.Snapshot{
		RunID:            startedRun.ID,
		SiteID:           site.ID,
		ObservedAt:       observedAt,
		ReceivedAt:       receivedAt,
		SchemaVersion:    norm.SchemaVersion,
		CollectorVersion: "1.0.0",
		Runtime:          norm.Runtime.Language,
		SummaryText:      summary,
		BodyJSON:         string(bodyBytes),
	}
	act := store.ActivityEntry{
		ID:           newID("act"),
		CreatedAt:    receivedAt,
		ActorType:    actor.Type,
		ClientID:     actor.ClientID,
		RequestID:    ensureReqID(actor.RequestID),
		Action:       "diag.collect",
		TargetSiteID: site.ID,
		Decision:     "allow",
		ResultCode:   "ok",
	}
	commitCtx, commitCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer commitCancel()
	if err := s.store.CompleteCollectionRun(commitCtx, snap, act); err != nil {
		s.failRun(context.Background(), actor, startedRun.ID, site.ID, err)
		return nil, startedRun, err
	}
	s.notifySiteChanged(site.ID)
	startedRun.Status = "succeeded"
	startedRun.FinishedAt = &receivedAt
	ReportProgress(ctx, 3, 3, "diagnostic snapshot completed")
	return &snap, startedRun, nil
}

func (s *Service) failRun(ctx context.Context, actor Actor, runID, siteID string, cause error) {
	code := errorCodeOf(cause)
	detail := cause.Error()
	if len(detail) > 400 {
		detail = detail[:400]
	}
	act := store.ActivityEntry{
		ID:           newID("act"),
		CreatedAt:    nowRFC3339(),
		ActorType:    actor.Type,
		ClientID:     actor.ClientID,
		RequestID:    ensureReqID(actor.RequestID),
		Action:       "diag.collect",
		TargetSiteID: siteID,
		Decision:     "allow",
		ResultCode:   code,
	}
	// Use detached context so DB update succeeds even when caller ctx timed out
	_ = s.store.FailCollectionRun(detachedContext(ctx), runID, siteID, code, detail, act)
	s.notifySiteChanged(siteID)
}

func buildCompactSummary(runID, collectedAt string, snap *diag.SysInfoSnapshot) string {
	header := fmt.Sprintf("run_id=%s collected_at=%s\n", runID, collectedAt)
	if snap == nil {
		return header
	}
	budget := max(2048-len(header), 256)
	compact, err := diag.BuildLLMCompactView(snap, budget)
	if err != nil {
		return header
	}
	out := header + string(compact)
	if len(out) > 2048 {
		out = out[:2045] + "..."
	}
	return out
}

func (s *Service) ListSnapshots(ctx context.Context, siteID string, limit int) ([]store.Snapshot, error) {
	return s.store.ListSnapshots(ctx, siteID, limit)
}

func (s *Service) ListSnapshotMetas(ctx context.Context, siteID string, limit int) ([]store.Snapshot, error) {
	return s.store.ListSnapshotMetas(ctx, siteID, limit)
}

func (s *Service) GetAllSiteSnapshotStats(ctx context.Context) (map[string]store.SiteSnapshotStat, error) {
	return s.store.GetAllSiteSnapshotStats(ctx)
}

func (s *Service) GetAllSiteLatestRuns(ctx context.Context) (map[string]store.CollectionRun, error) {
	return s.store.GetAllSiteLatestRuns(ctx)
}

func (s *Service) GetSnapshot(ctx context.Context, siteID, runID string) (*store.Snapshot, error) {
	if strings.TrimSpace(runID) == "" {
		return s.store.GetLatestSnapshot(ctx, siteID)
	}
	snap, err := s.store.GetSnapshot(ctx, runID)
	if err != nil {
		return nil, err
	}
	if siteID != "" && snap.SiteID != siteID {
		return nil, store.ErrNotFound
	}
	return snap, nil
}

func (s *Service) ListRuns(ctx context.Context, siteID string, limit int) ([]store.CollectionRun, error) {
	return s.store.ListRuns(ctx, siteID, limit)
}

// ==================== File Manager ====================

func (s *Service) newFSClient(ctx context.Context, siteID string) (*store.Site, *fsmanager.Client, context.CancelFunc, error) {
	resolved, err := s.resolveActiveSiteAndKeys(ctx, siteID)
	if err != nil {
		return nil, nil, nil, err
	}
	// Bind per-request timeout on transport/chunk rather than clamping an entire multi-chunk transfer to one timeout.
	sess, err := s.acquireSiteSession(resolved, s.fileTimeout)
	if err != nil {
		return nil, nil, nil, err
	}
	site := resolved.Site
	if _, err := assets.ResolveBaselinePluginArtifact(fsmanager.PluginID, site.Runtime); err != nil {
		return nil, nil, nil, err
	}
	keys := resolved.Keys
	resolver := func(callCtx context.Context) ([]byte, string, error) {
		payload, entry, _, _, rerr := s.resolveBuiltinPluginArtifact(callCtx, site, keys, sess, fsmanager.PluginID)
		return payload, entry, rerr
	}
	cleanup := func() {}
	return site, fsmanager.NewLazyClientWithTimeout(sess, resolver, s.fileTimeout), cleanup, nil
}

func decisionForFileErr(err error) string {
	var fe *fsmanager.Error
	if errors.As(err, &fe) && (fe.Code == "permission_denied" || fe.Code == "unsafe_archive_entry") {
		return "deny"
	}
	return "allow"
}

func (s *Service) FileList(ctx context.Context, actor Actor, siteID string, req fsmanager.ListRequest) (*fsmanager.ListResponse, error) {
	reqPath := sanitizePath(req.Path)
	authScope := s.buildActivityAuthScope(ctx, actor, siteID, ScopeFileRead, req.AllowedRoots)
	params := map[string]any{
		"requested_path": reqPath,
		"page":           req.Page,
		"page_size":      req.PageSize,
	}
	if req.Sort != "" {
		params["sort"] = req.Sort
	}
	if req.Order != "" {
		params["order"] = req.Order
	}
	site, cli, cancel, err := s.newFSClient(ctx, siteID)
	if err != nil {
		s.logActivityWithDetails(ctx, actor, "file.list", siteID, reqPath, "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary:    "Failed to list directory",
			Params:     params,
			TargetPath: reqPath,
			AuthScope:  authScope,
			Result:     errorResultDetails(err),
		})
		return nil, err
	}
	defer cancel()
	resp, err := cli.ListContext(ctx, req)
	if err != nil {
		s.logActivityWithDetails(ctx, actor, "file.list", site.ID, reqPath, decisionForFileErr(err), errorCodeOf(err), &store.ActivityDetails{
			Summary:    "Failed to list directory",
			Params:     params,
			TargetPath: reqPath,
			AuthScope:  authScope,
			Result:     errorResultDetails(err),
		})
		return nil, err
	}
	resolved := sanitizePath(resp.ResolvedPath)
	s.recordFSDirCache(site.ID, resp)
	s.logActivityWithDetails(ctx, actor, "file.list", site.ID, resolved, "allow", "ok", &store.ActivityDetails{
		Summary:    "Listed directory entries",
		Params:     params,
		TargetPath: resolved,
		AuthScope:  authScope,
		Result: map[string]any{
			"resolved_path": resolved,
			"entry_count":   len(resp.Entries),
			"total":         resp.Total,
			"has_more":      resp.HasMore,
		},
	})
	return resp, nil
}

func (s *Service) FileRead(ctx context.Context, actor Actor, siteID string, req fsmanager.ReadRequest) (*fsmanager.ReadResponse, error) {
	reqPath := sanitizePath(req.Path)
	authScope := s.buildActivityAuthScope(ctx, actor, siteID, ScopeFileRead, req.AllowedRoots)
	params := map[string]any{
		"requested_path": reqPath,
		"mode":           req.Mode,
		"offset":         req.Offset,
		"start_line":     req.StartLine,
		"limit":          req.Limit,
	}
	site, cli, cancel, err := s.newFSClient(ctx, siteID)
	if err != nil {
		s.logActivityWithDetails(ctx, actor, "file.read", siteID, reqPath, "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary:    "Failed to read file",
			Params:     params,
			TargetPath: reqPath,
			AuthScope:  authScope,
			Result:     errorResultDetails(err),
		})
		return nil, err
	}
	defer cancel()
	resp, err := cli.ReadContext(ctx, req)
	if err != nil {
		s.logActivityWithDetails(ctx, actor, "file.read", site.ID, reqPath, decisionForFileErr(err), errorCodeOf(err), &store.ActivityDetails{
			Summary:    "Failed to read file",
			Params:     params,
			TargetPath: reqPath,
			AuthScope:  authScope,
			Result:     errorResultDetails(err),
		})
		return nil, err
	}
	resolved := sanitizePath(resp.ResolvedPath)
	s.recordFSFileCache(site.ID, req, resp)
	s.logActivityWithDetails(ctx, actor, "file.read", site.ID, resolved, "allow", "ok", &store.ActivityDetails{
		Summary:    "Read remote file",
		Params:     params,
		TargetPath: resolved,
		AuthScope:  authScope,
		Result: map[string]any{
			"resolved_path": resolved,
			"file_size":     resp.FileSize,
			"bytes_read":    resp.BytesRead,
			"is_binary":     resp.IsBinary,
			"eof":           resp.EOF,
		},
	})
	return resp, nil
}

func (s *Service) FileWrite(ctx context.Context, actor Actor, siteID string, req fsmanager.WriteRequest) (*fsmanager.WriteResponse, error) {
	reqPath := sanitizePath(req.Path)
	authScope := s.buildActivityAuthScope(ctx, actor, siteID, ScopeFileWrite, req.AllowedRoots)
	params := map[string]any{
		"requested_path": reqPath,
		"content_bytes":  len(req.Content),
		"content_sha256": sha256Prefix(req.Content, 16),
		"create_parents": req.CreateParents,
		"overwrite":      req.Overwrite,
	}
	site, cli, cancel, err := s.newFSClient(ctx, siteID)
	if err != nil {
		s.logActivityWithDetails(ctx, actor, "file.write", siteID, reqPath, "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary:    "Denied or failed file write",
			Params:     params,
			TargetPath: reqPath,
			AuthScope:  authScope,
			Result:     errorResultDetails(err),
			HighRisk:   true,
		})
		return nil, err
	}
	defer cancel()
	resp, err := cli.WriteContext(ctx, req)
	if err != nil {
		s.logActivityWithDetails(ctx, actor, "file.write", site.ID, reqPath, decisionForFileErr(err), errorCodeOf(err), &store.ActivityDetails{
			Summary:    "File write failed",
			Params:     params,
			TargetPath: reqPath,
			AuthScope:  authScope,
			Result:     errorResultDetails(err),
			HighRisk:   true,
		})
		return nil, err
	}
	resolved := sanitizePath(resp.ResolvedPath)
	s.recordFSFileWriteCache(site.ID, req, resp)
	s.logActivityWithDetails(ctx, actor, "file.write", site.ID, resolved, "allow", "ok", &store.ActivityDetails{
		Summary:    "Wrote remote file",
		Params:     params,
		TargetPath: resolved,
		AuthScope:  authScope,
		Result: map[string]any{
			"resolved_path": resolved,
			"bytes_written": resp.BytesWritten,
			"mtime":         resp.Mtime,
		},
		HighRisk: true,
	})
	return resp, nil
}

func (s *Service) FilePathExists(ctx context.Context, siteID, remotePath string) (bool, error) {
	return s.FilePathExistsWithRoots(ctx, siteID, remotePath, nil)
}

func (s *Service) FilePathExistsWithRoots(ctx context.Context, siteID, remotePath string, allowedRoots []string) (bool, error) {
	_, cli, cancel, err := s.newFSClient(ctx, siteID)
	if err != nil {
		return false, err
	}
	defer cancel()
	_, err = cli.ReadContext(ctx, fsmanager.ReadRequest{
		Path:         remotePath,
		Mode:         "bytes",
		Offset:       0,
		Limit:        1,
		AllowedRoots: allowedRoots,
	})
	if err == nil {
		return true, nil
	}
	if fsErr, ok := errors.AsType[*fsmanager.Error](err); ok {
		switch fsErr.Code {
		case "path_not_found":
			return false, nil
		case "not_a_file":
			return true, nil
		case "permission_denied":
			// Target exists on disk when the plugin specifically reports unreadable file rather than root denial.
			msg := strings.ToLower(fsErr.Message)
			if strings.Contains(msg, "not readable") || strings.Contains(msg, "cannot open file") {
				return true, nil
			}
		}
	}
	return false, err
}

func (s *Service) FileUploadReader(ctx context.Context, actor Actor, siteID, remotePath string, r io.Reader, totalSize int64, createParents bool, chunkSize int, allowedRoots []string) (*fsmanager.UploadResponse, error) {
	if chunkSize <= 0 {
		chunkSize = fsmanager.DefaultChunkSize
	}
	return s.FileUploadReaderWithOptions(ctx, actor, siteID, remotePath, r, totalSize, createParents, fsmanager.TransferOptions{
		ChunkSize:         chunkSize,
		ChunkMaxRetries:   fsmanager.DefaultChunkMaxRetries,
		ChunkRetryBackoff: fsmanager.DefaultChunkRetryBackoff,
		ChecksumAlgorithm: fsmanager.ChecksumSHA256,
	}, allowedRoots)
}

func (s *Service) FileUploadReaderWithOptions(ctx context.Context, actor Actor, siteID, remotePath string, r io.Reader, totalSize int64, createParents bool, opts fsmanager.TransferOptions, allowedRoots []string) (*fsmanager.UploadResponse, error) {
	reqPath := sanitizePath(remotePath)
	connPrefs := s.siteConnectionPreferences(ctx, siteID)
	if connPrefs.PayloadSplitBytes > 0 {
		opts.ChunkSize = connPrefs.PayloadSplitBytes
		opts.ForceUnary = true
	} else if len(connPrefs.UploadURLs) > 0 {
		opts.ForceUnary = true
	}
	authScope := s.buildActivityAuthScope(ctx, actor, siteID, ScopeFileWrite, allowedRoots)
	params := map[string]any{
		"requested_path":     reqPath,
		"source":             "stream",
		"size_bytes":         totalSize,
		"create_parents":     createParents,
		"overwrite":          opts.Overwrite == nil || *opts.Overwrite,
		"chunk_size":         opts.ChunkSize,
		"checksum_algorithm": string(opts.ChecksumAlgorithm),
		"verify_checksum":    opts.ChecksumAlgorithm != fsmanager.ChecksumNone,
	}
	if err := fsmanager.ValidateTransferOptions(opts); err != nil {
		invErr := fmt.Errorf("%w: %s", ErrInvalidInput, err.Error())
		s.logActivityWithDetails(ctx, actor, "file.upload", siteID, reqPath, "deny", errorCodeOf(invErr), &store.ActivityDetails{
			Summary:    "File upload denied or failed",
			Params:     params,
			TargetPath: reqPath,
			AuthScope:  authScope,
			Result:     errorResultDetails(invErr),
			HighRisk:   true,
		})
		return nil, invErr
	}
	site, cli, cancel, err := s.newFSClient(ctx, siteID)
	if err != nil {
		s.logActivityWithDetails(ctx, actor, "file.upload", siteID, reqPath, "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary:    "File upload denied or failed",
			Params:     params,
			TargetPath: reqPath,
			AuthScope:  authScope,
			Result:     errorResultDetails(err),
			HighRisk:   true,
		})
		return nil, err
	}
	defer cancel()
	if err := validateTransferCarrierForSite(site, TransferDirectionUpload, opts.ChunkSize); err != nil {
		s.logActivityWithDetails(ctx, actor, "file.upload", site.ID, reqPath, "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary:    "File upload exceeds traffic carrier limit",
			Params:     params,
			TargetPath: reqPath,
			AuthScope:  authScope,
			Result:     errorResultDetails(err),
			HighRisk:   true,
		})
		return nil, err
	}
	if opts.ChunkRetryBackoff <= 0 {
		opts.ChunkRetryBackoff = fsmanager.DefaultChunkRetryBackoff
	}
	resp, err := cli.UploadReaderWithOptionsContext(ctx, remotePath, r, totalSize, createParents, opts, allowedRoots, func(p fsmanager.TransferProgress) {
		ReportProgress(ctx, float64(p.TransferredBytes), float64(p.TotalBytes), fmt.Sprintf("uploaded %d/%d bytes", p.TransferredBytes, p.TotalBytes))
	})
	if err != nil {
		s.logActivityWithDetails(ctx, actor, "file.upload", site.ID, reqPath, decisionForFileErr(err), errorCodeOf(err), &store.ActivityDetails{
			Summary:    "File upload failed",
			Params:     params,
			TargetPath: reqPath,
			AuthScope:  authScope,
			Result:     errorResultDetails(err),
			HighRisk:   true,
		})
		return nil, err
	}
	resolved := sanitizePath(resp.ResolvedPath)
	s.logActivityWithDetails(ctx, actor, "file.upload", site.ID, resolved, "allow", "ok", &store.ActivityDetails{
		Summary:    "Uploaded file to remote site",
		Params:     params,
		TargetPath: resolved,
		AuthScope:  authScope,
		Result: map[string]any{
			"resolved_path":      resolved,
			"received_bytes":     resp.ReceivedBytes,
			"sha256":             resp.SHA256,
			"md5":                resp.MD5,
			"checksum_algorithm": string(resp.ChecksumAlgorithm),
			"checksum":           resp.Checksum,
			"checksum_verified":  resp.ChecksumVerified,
			"chunks":             resp.Chunks,
		},
		HighRisk: true,
	})
	return resp, nil
}

func (s *Service) FileUploadLocal(ctx context.Context, actor Actor, siteID, remotePath, localPath string, createParents bool, chunkSize int, allowedRoots []string) (*fsmanager.UploadResponse, error) {
	if chunkSize <= 0 {
		chunkSize = fsmanager.DefaultChunkSize
	}
	return s.FileUploadLocalWithOptions(ctx, actor, siteID, remotePath, localPath, createParents, fsmanager.TransferOptions{
		ChunkSize:         chunkSize,
		ChunkMaxRetries:   fsmanager.DefaultChunkMaxRetries,
		ChunkRetryBackoff: fsmanager.DefaultChunkRetryBackoff,
		ChecksumAlgorithm: fsmanager.ChecksumSHA256,
	}, allowedRoots)
}

func (s *Service) FileUploadLocalWithOptions(ctx context.Context, actor Actor, siteID, remotePath, localPath string, createParents bool, opts fsmanager.TransferOptions, allowedRoots []string) (*fsmanager.UploadResponse, error) {
	reqPath := sanitizePath(remotePath)
	connPrefs := s.siteConnectionPreferences(ctx, siteID)
	if connPrefs.PayloadSplitBytes > 0 {
		opts.ChunkSize = connPrefs.PayloadSplitBytes
		opts.ForceUnary = true
	} else if len(connPrefs.UploadURLs) > 0 {
		opts.ForceUnary = true
	}
	authScope := s.buildActivityAuthScope(ctx, actor, siteID, ScopeFileWrite, allowedRoots)
	params := map[string]any{
		"requested_path":     reqPath,
		"source":             "local_file",
		"local_file_name":    filepath.Base(localPath),
		"create_parents":     createParents,
		"overwrite":          opts.Overwrite == nil || *opts.Overwrite,
		"chunk_size":         opts.ChunkSize,
		"checksum_algorithm": string(opts.ChecksumAlgorithm),
		"verify_checksum":    opts.ChecksumAlgorithm != fsmanager.ChecksumNone,
	}
	if err := fsmanager.ValidateTransferOptions(opts); err != nil {
		invErr := fmt.Errorf("%w: %s", ErrInvalidInput, err.Error())
		s.logActivityWithDetails(ctx, actor, "file.upload", siteID, reqPath, "deny", errorCodeOf(invErr), &store.ActivityDetails{
			Summary:    "Local file upload denied or failed",
			Params:     params,
			TargetPath: reqPath,
			AuthScope:  authScope,
			Result:     errorResultDetails(invErr),
			HighRisk:   true,
		})
		return nil, invErr
	}
	site, cli, cancel, err := s.newFSClient(ctx, siteID)
	if err != nil {
		s.logActivityWithDetails(ctx, actor, "file.upload", siteID, reqPath, "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary:    "Local file upload denied or failed",
			Params:     params,
			TargetPath: reqPath,
			AuthScope:  authScope,
			Result:     errorResultDetails(err),
			HighRisk:   true,
		})
		return nil, err
	}
	defer cancel()
	if err := validateTransferCarrierForSite(site, TransferDirectionUpload, opts.ChunkSize); err != nil {
		s.logActivityWithDetails(ctx, actor, "file.upload", site.ID, reqPath, "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary:    "Local file upload exceeds traffic carrier limit",
			Params:     params,
			TargetPath: reqPath,
			AuthScope:  authScope,
			Result:     errorResultDetails(err),
			HighRisk:   true,
		})
		return nil, err
	}
	if opts.ChunkRetryBackoff <= 0 {
		opts.ChunkRetryBackoff = fsmanager.DefaultChunkRetryBackoff
	}
	resp, err := cli.UploadFileWithOptionsContext(ctx, remotePath, localPath, createParents, opts, allowedRoots, func(p fsmanager.TransferProgress) {
		ReportProgress(ctx, float64(p.TransferredBytes), float64(p.TotalBytes), fmt.Sprintf("uploaded %d/%d bytes", p.TransferredBytes, p.TotalBytes))
	})
	if err != nil {
		s.logActivityWithDetails(ctx, actor, "file.upload", site.ID, reqPath, decisionForFileErr(err), errorCodeOf(err), &store.ActivityDetails{
			Summary:    "Local file upload failed",
			Params:     params,
			TargetPath: reqPath,
			AuthScope:  authScope,
			Result:     errorResultDetails(err),
			HighRisk:   true,
		})
		return nil, err
	}
	resolved := sanitizePath(resp.ResolvedPath)
	s.logActivityWithDetails(ctx, actor, "file.upload", site.ID, resolved, "allow", "ok", &store.ActivityDetails{
		Summary:    "Uploaded local file to remote site",
		Params:     params,
		TargetPath: resolved,
		AuthScope:  authScope,
		Result: map[string]any{
			"resolved_path":      resolved,
			"received_bytes":     resp.ReceivedBytes,
			"sha256":             resp.SHA256,
			"md5":                resp.MD5,
			"checksum_algorithm": string(resp.ChecksumAlgorithm),
			"checksum":           resp.Checksum,
			"checksum_verified":  resp.ChecksumVerified,
			"chunks":             resp.Chunks,
		},
		HighRisk: true,
	})
	return resp, nil
}

func (s *Service) FileDownloadToDir(ctx context.Context, actor Actor, siteID, remotePath, baseDir, localDest string, chunkSize int, allowedRoots []string) (*fsmanager.DownloadResponse, error) {
	if err := os.MkdirAll(baseDir, 0o700); err != nil {
		return nil, err
	}
	safeDest, err := fsmanager.EnsureWithinLocalDir(baseDir, localDest)
	if err != nil {
		reqPath := sanitizePath(remotePath)
		s.logActivityWithDetails(ctx, actor, "file.download", siteID, reqPath, "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary:    "Download destination rejected",
			Params:     map[string]any{"requested_path": reqPath, "local_dest": filepath.Base(localDest)},
			TargetPath: reqPath,
			AuthScope:  s.buildActivityAuthScope(ctx, actor, siteID, ScopeFileRead, allowedRoots),
			Result:     errorResultDetails(err),
		})
		return nil, err
	}
	return s.FileDownloadToFile(ctx, actor, siteID, remotePath, safeDest, chunkSize, allowedRoots, false)
}

func (s *Service) FileDownloadToFile(ctx context.Context, actor Actor, siteID, remotePath, localDest string, chunkSize int, allowedRoots []string, enforceWorkspaceDownloads bool) (*fsmanager.DownloadResponse, error) {
	if chunkSize <= 0 {
		chunkSize = fsmanager.DefaultChunkSize
	}
	return s.FileDownloadToFileWithOptions(ctx, actor, siteID, remotePath, localDest, fsmanager.TransferOptions{
		ChunkSize:         chunkSize,
		ChunkMaxRetries:   fsmanager.DefaultChunkMaxRetries,
		ChunkRetryBackoff: fsmanager.DefaultChunkRetryBackoff,
		ChecksumAlgorithm: fsmanager.ChecksumSHA256,
	}, allowedRoots, enforceWorkspaceDownloads)
}

func (s *Service) FileDownloadToFileWithOptions(ctx context.Context, actor Actor, siteID, remotePath, localDest string, opts fsmanager.TransferOptions, allowedRoots []string, enforceWorkspaceDownloads bool) (*fsmanager.DownloadResponse, error) {
	reqPath := sanitizePath(remotePath)
	authScope := s.buildActivityAuthScope(ctx, actor, siteID, ScopeFileRead, allowedRoots)
	params := map[string]any{
		"requested_path":     reqPath,
		"chunk_size":         opts.ChunkSize,
		"checksum_algorithm": string(opts.ChecksumAlgorithm),
		"verify_checksum":    opts.ChecksumAlgorithm != fsmanager.ChecksumNone,
	}
	if err := fsmanager.ValidateTransferOptions(opts); err != nil {
		invErr := fmt.Errorf("%w: %s", ErrInvalidInput, err.Error())
		s.logActivityWithDetails(ctx, actor, "file.download", siteID, reqPath, "deny", errorCodeOf(invErr), &store.ActivityDetails{
			Summary:    "File download denied or failed",
			Params:     params,
			TargetPath: reqPath,
			AuthScope:  authScope,
			Result:     errorResultDetails(invErr),
		})
		return nil, invErr
	}
	dest := localDest
	if enforceWorkspaceDownloads {
		safeDest, err := fsmanager.EnsureWithinLocalDir(s.downloadsDir, localDest)
		if err != nil {
			s.logActivityWithDetails(ctx, actor, "file.download", siteID, reqPath, "deny", errorCodeOf(err), &store.ActivityDetails{
				Summary:    "Download destination rejected",
				Params:     params,
				TargetPath: reqPath,
				AuthScope:  authScope,
				Result:     errorResultDetails(err),
			})
			return nil, err
		}
		dest = safeDest
	}
	site, cli, cancel, err := s.newFSClient(ctx, siteID)
	if err != nil {
		s.logActivityWithDetails(ctx, actor, "file.download", siteID, reqPath, "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary:    "File download denied or failed",
			Params:     params,
			TargetPath: reqPath,
			AuthScope:  authScope,
			Result:     errorResultDetails(err),
		})
		return nil, err
	}
	defer cancel()
	if err := validateTransferCarrierForSite(site, TransferDirectionDownload, opts.ChunkSize); err != nil {
		s.logActivityWithDetails(ctx, actor, "file.download", site.ID, reqPath, "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary:    "File download exceeds traffic carrier limit",
			Params:     params,
			TargetPath: reqPath,
			AuthScope:  authScope,
			Result:     errorResultDetails(err),
		})
		return nil, err
	}
	if opts.ChunkRetryBackoff <= 0 {
		opts.ChunkRetryBackoff = fsmanager.DefaultChunkRetryBackoff
	}
	resp, err := cli.DownloadToFileWithOptionsContext(ctx, remotePath, dest, opts, allowedRoots, func(p fsmanager.TransferProgress) {
		ReportProgress(ctx, float64(p.TransferredBytes), float64(p.TotalBytes), fmt.Sprintf("downloaded %d/%d bytes", p.TransferredBytes, p.TotalBytes))
	})
	if err != nil {
		s.logActivityWithDetails(ctx, actor, "file.download", site.ID, reqPath, decisionForFileErr(err), errorCodeOf(err), &store.ActivityDetails{
			Summary:    "File download failed",
			Params:     params,
			TargetPath: reqPath,
			AuthScope:  authScope,
			Result:     errorResultDetails(err),
		})
		return nil, err
	}
	resolved := sanitizePath(resp.ResolvedPath)
	s.logActivityWithDetails(ctx, actor, "file.download", site.ID, resolved, "allow", "ok", &store.ActivityDetails{
		Summary:    "Downloaded remote file",
		Params:     params,
		TargetPath: resolved,
		AuthScope:  authScope,
		Result: map[string]any{
			"resolved_path":      resolved,
			"file_size":          resp.FileSize,
			"sha256":             resp.SHA256,
			"md5":                resp.MD5,
			"checksum_algorithm": string(resp.ChecksumAlgorithm),
			"checksum":           resp.Checksum,
			"checksum_verified":  resp.ChecksumVerified,
			"chunks":             resp.Chunks,
		},
	})
	return resp, nil
}

func (s *Service) FileDelete(ctx context.Context, actor Actor, siteID string, req fsmanager.DeleteRequest) (*fsmanager.DeleteResponse, error) {
	reqPath := sanitizePath(req.Path)
	authScope := s.buildActivityAuthScope(ctx, actor, siteID, ScopeFileWrite, req.AllowedRoots)
	params := map[string]any{
		"requested_path": reqPath,
		"recursive":      req.Recursive,
	}
	site, cli, cancel, err := s.newFSClient(ctx, siteID)
	if err != nil {
		s.logActivityWithDetails(ctx, actor, "file.delete", siteID, reqPath, "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary:    "File delete denied or failed",
			Params:     params,
			TargetPath: reqPath,
			AuthScope:  authScope,
			Result:     errorResultDetails(err),
			HighRisk:   true,
		})
		return nil, err
	}
	defer cancel()
	resp, err := cli.DeleteContext(ctx, req)
	if err != nil {
		s.logActivityWithDetails(ctx, actor, "file.delete", site.ID, reqPath, decisionForFileErr(err), errorCodeOf(err), &store.ActivityDetails{
			Summary:    "File delete failed",
			Params:     params,
			TargetPath: reqPath,
			AuthScope:  authScope,
			Result:     errorResultDetails(err),
			HighRisk:   true,
		})
		return nil, err
	}
	resolved := sanitizePath(resp.ResolvedPath)
	s.logActivityWithDetails(ctx, actor, "file.delete", site.ID, resolved, "allow", "ok", &store.ActivityDetails{
		Summary:    "Deleted remote path",
		Params:     params,
		TargetPath: resolved,
		AuthScope:  authScope,
		Result: map[string]any{
			"resolved_path": resolved,
			"deleted_count": resp.DeletedCount,
		},
		HighRisk: true,
	})
	return resp, nil
}

func (s *Service) FileMkdir(ctx context.Context, actor Actor, siteID string, req fsmanager.MkdirRequest) (*fsmanager.MkdirResponse, error) {
	reqPath := sanitizePath(req.Path)
	authScope := s.buildActivityAuthScope(ctx, actor, siteID, ScopeFileWrite, req.AllowedRoots)
	params := map[string]any{
		"requested_path": reqPath,
		"create_parents": req.CreateParents,
	}
	site, cli, cancel, err := s.newFSClient(ctx, siteID)
	if err != nil {
		s.logActivityWithDetails(ctx, actor, "file.mkdir", siteID, reqPath, "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary:    "Directory creation denied or failed",
			Params:     params,
			TargetPath: reqPath,
			AuthScope:  authScope,
			Result:     errorResultDetails(err),
			HighRisk:   true,
		})
		return nil, err
	}
	defer cancel()
	resp, err := cli.MkdirContext(ctx, req)
	if err != nil {
		s.logActivityWithDetails(ctx, actor, "file.mkdir", site.ID, reqPath, decisionForFileErr(err), errorCodeOf(err), &store.ActivityDetails{
			Summary:    "Directory creation failed",
			Params:     params,
			TargetPath: reqPath,
			AuthScope:  authScope,
			Result:     errorResultDetails(err),
			HighRisk:   true,
		})
		return nil, err
	}
	resolved := sanitizePath(resp.ResolvedPath)
	s.logActivityWithDetails(ctx, actor, "file.mkdir", site.ID, resolved, "allow", "ok", &store.ActivityDetails{
		Summary:    "Created remote directory",
		Params:     params,
		TargetPath: resolved,
		AuthScope:  authScope,
		Result: map[string]any{
			"resolved_path": resolved,
		},
		HighRisk: true,
	})
	return resp, nil
}

func (s *Service) FileRename(ctx context.Context, actor Actor, siteID string, req fsmanager.RenameRequest) (*fsmanager.RenameResponse, error) {
	reqPath := sanitizePath(req.Path)
	newPath := sanitizePath(req.NewPath)
	authScope := s.buildActivityAuthScope(ctx, actor, siteID, ScopeFileWrite, req.AllowedRoots)
	params := map[string]any{
		"requested_path": reqPath,
		"new_path":       newPath,
		"overwrite":      req.Overwrite,
	}
	site, cli, cancel, err := s.newFSClient(ctx, siteID)
	if err != nil {
		s.logActivityWithDetails(ctx, actor, "file.rename", siteID, reqPath, "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary:    "File rename denied or failed",
			Params:     params,
			TargetPath: reqPath,
			AuthScope:  authScope,
			Result:     errorResultDetails(err),
			HighRisk:   true,
		})
		return nil, err
	}
	defer cancel()
	resp, err := cli.RenameContext(ctx, req)
	if err != nil {
		s.logActivityWithDetails(ctx, actor, "file.rename", site.ID, reqPath, decisionForFileErr(err), errorCodeOf(err), &store.ActivityDetails{
			Summary:    "File rename failed",
			Params:     params,
			TargetPath: reqPath,
			AuthScope:  authScope,
			Result:     errorResultDetails(err),
			HighRisk:   true,
		})
		return nil, err
	}
	resolved := sanitizePath(resp.ResolvedPath)
	s.logActivityWithDetails(ctx, actor, "file.rename", site.ID, resolved, "allow", "ok", &store.ActivityDetails{
		Summary:    "Renamed remote path",
		Params:     params,
		TargetPath: resolved,
		AuthScope:  authScope,
		Result: map[string]any{
			"resolved_path": resolved,
			"new_path":      newPath,
		},
		HighRisk: true,
	})
	return resp, nil
}

func (s *Service) FileCopy(ctx context.Context, actor Actor, siteID string, req fsmanager.CopyRequest) (*fsmanager.CopyResponse, error) {
	reqPath := sanitizePath(req.Path)
	newPath := sanitizePath(req.NewPath)
	recursive := true
	if req.Recursive != nil {
		recursive = *req.Recursive
	}
	authScope := s.buildActivityAuthScope(ctx, actor, siteID, ScopeFileWrite, req.AllowedRoots)
	params := map[string]any{
		"requested_path": reqPath,
		"new_path":       newPath,
		"overwrite":      req.Overwrite,
		"recursive":      recursive,
		"create_parents": req.CreateParents,
	}
	if reqPath == "" || newPath == "" {
		err := fmt.Errorf("%w: path and new_path are required", ErrInvalidInput)
		s.logActivityWithDetails(ctx, actor, "file.copy", siteID, reqPath, "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary:    "File copy rejected due to missing source or destination path",
			Params:     params,
			TargetPath: reqPath,
			AuthScope:  authScope,
			Result:     errorResultDetails(err),
			HighRisk:   true,
		})
		return nil, err
	}
	site, cli, cancel, err := s.newFSClient(ctx, siteID)
	if err != nil {
		s.logActivityWithDetails(ctx, actor, "file.copy", siteID, reqPath, "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary:    "File copy denied or failed",
			Params:     params,
			TargetPath: reqPath,
			AuthScope:  authScope,
			Result:     errorResultDetails(err),
			HighRisk:   true,
		})
		return nil, err
	}
	defer cancel()
	req.Path = reqPath
	req.NewPath = newPath
	resp, err := cli.CopyContext(ctx, req)
	if err != nil {
		s.logActivityWithDetails(ctx, actor, "file.copy", site.ID, reqPath, decisionForFileErr(err), errorCodeOf(err), &store.ActivityDetails{
			Summary:    "File copy failed",
			Params:     params,
			TargetPath: reqPath,
			AuthScope:  authScope,
			Result:     errorResultDetails(err),
			HighRisk:   true,
		})
		return nil, err
	}
	resolved := sanitizePath(resp.ResolvedPath)
	s.logActivityWithDetails(ctx, actor, "file.copy", site.ID, resolved, "allow", "ok", &store.ActivityDetails{
		Summary:    "Copied remote path",
		Params:     params,
		TargetPath: resolved,
		AuthScope:  authScope,
		Result: map[string]any{
			"resolved_path": resolved,
			"new_path":      newPath,
			"copied_files":  resp.CopiedFiles,
			"copied_dirs":   resp.CopiedDirs,
			"bytes_copied":  resp.BytesCopied,
		},
		HighRisk: true,
	})
	return resp, nil
}

func (s *Service) FileSetAttributes(ctx context.Context, actor Actor, siteID string, req fsmanager.SetAttributesRequest) (*fsmanager.SetAttributesResponse, error) {
	reqPath := sanitizePath(req.Path)
	req.Path = reqPath
	if err := fsmanager.ValidateSetAttributesRequest(req); err != nil {
		return nil, err
	}
	authScope := s.buildActivityAuthScope(ctx, actor, siteID, ScopeFileWrite, req.AllowedRoots)
	params := map[string]any{"requested_path": reqPath}
	if req.Mode != nil {
		params["mode"] = *req.Mode
	}
	if req.Mtime != nil {
		params["mtime"] = *req.Mtime
	}
	if req.Atime != nil {
		params["atime"] = *req.Atime
	}
	site, cli, cancel, err := s.newFSClient(ctx, siteID)
	if err != nil {
		s.logActivityWithDetails(ctx, actor, "file.setattr", siteID, reqPath, "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary:    "File attribute edit denied or failed",
			Params:     params,
			TargetPath: reqPath,
			AuthScope:  authScope,
			Result:     errorResultDetails(err),
			HighRisk:   true,
		})
		return nil, err
	}
	defer cancel()
	resp, err := cli.SetAttributesContext(ctx, req)
	if err != nil {
		s.logActivityWithDetails(ctx, actor, "file.setattr", site.ID, reqPath, decisionForFileErr(err), errorCodeOf(err), &store.ActivityDetails{
			Summary:    "File attribute edit failed",
			Params:     params,
			TargetPath: reqPath,
			AuthScope:  authScope,
			Result:     errorResultDetails(err),
			HighRisk:   true,
		})
		return nil, err
	}
	resolved := sanitizePath(resp.ResolvedPath)
	s.logActivityWithDetails(ctx, actor, "file.setattr", site.ID, resolved, "allow", "ok", &store.ActivityDetails{
		Summary:    "Edited remote file attributes",
		Params:     params,
		TargetPath: resolved,
		AuthScope:  authScope,
		Result: map[string]any{
			"resolved_path": resolved,
			"mode":          resp.Mode,
			"mtime":         resp.Mtime,
			"atime":         resp.Atime,
		},
		HighRisk: true,
	})
	return resp, nil
}

type FileArchiveRequest struct {
	Paths        []string `json:"paths"`
	Output       string   `json:"output"`
	Format       string   `json:"format,omitempty"`
	Level        *int     `json:"level,omitempty"`
	Password     string   `json:"password,omitempty"`
	Overwrite    bool     `json:"overwrite,omitempty"`
	IncludeRoot  *bool    `json:"include_root,omitempty"`
	AllowedRoots []string `json:"-"`
}

type FileArchiveResponse struct {
	Archive     string   `json:"archive"`
	Format      string   `json:"format"`
	Files       int      `json:"files"`
	Directories int      `json:"directories"`
	Skipped     int      `json:"skipped"`
	Size        int64    `json:"size"`
	SHA256      string   `json:"sha256"`
	DurationMS  int64    `json:"duration_ms"`
	Encrypted   bool     `json:"encrypted,omitempty"`
	Warnings    []string `json:"warnings,omitempty"`
}

func (s *Service) FilePackArchive(ctx context.Context, actor Actor, siteID string, req FileArchiveRequest) (*FileArchiveResponse, error) {
	cleanPaths := make([]string, 0, len(req.Paths))
	for _, p := range req.Paths {
		if cleaned := sanitizePath(p); cleaned != "" {
			cleanPaths = append(cleanPaths, cleaned)
		}
	}
	output := sanitizePath(req.Output)
	format := strings.ToLower(strings.TrimSpace(req.Format))
	if format == "" {
		format = "zip"
	}
	level := 6
	if req.Level != nil {
		level = *req.Level
	}
	includeRoot := true
	if req.IncludeRoot != nil {
		includeRoot = *req.IncludeRoot
	}
	authScope := s.buildActivityAuthScope(ctx, actor, siteID, ScopeFileWrite, req.AllowedRoots)
	params := map[string]any{
		"paths":        cleanPaths,
		"path_count":   len(cleanPaths),
		"output":       output,
		"format":       format,
		"level":        level,
		"overwrite":    req.Overwrite,
		"include_root": includeRoot,
	}
	if req.Password != "" {
		params["password"] = req.Password
		params["encrypted"] = true
	} else {
		params["encrypted"] = false
	}
	if len(cleanPaths) == 0 {
		err := fmt.Errorf("%w: paths is required", ErrInvalidInput)
		s.logActivityWithDetails(ctx, actor, "file.archive", siteID, output, "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary:    "Archive creation rejected due to missing input paths",
			Params:     params,
			TargetPath: output,
			AuthScope:  authScope,
			Result:     errorResultDetails(err),
			HighRisk:   true,
		})
		return nil, err
	}
	if output == "" {
		err := fmt.Errorf("%w: output is required", ErrInvalidInput)
		s.logActivityWithDetails(ctx, actor, "file.archive", siteID, "", "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary:   "Archive creation rejected due to missing output path",
			Params:    params,
			AuthScope: authScope,
			Result:    errorResultDetails(err),
			HighRisk:  true,
		})
		return nil, err
	}
	if format != "zip" {
		err := fmt.Errorf("%w: unsupported archive format %q (supported: zip)", ErrInvalidInput, format)
		s.logActivityWithDetails(ctx, actor, "file.archive", siteID, output, "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary:    "Archive creation rejected due to unsupported format",
			Params:     params,
			TargetPath: output,
			AuthScope:  authScope,
			Result:     errorResultDetails(err),
			HighRisk:   true,
		})
		return nil, err
	}
	if level < 0 || level > 9 {
		err := fmt.Errorf("%w: compression level must be between 0 and 9", ErrInvalidInput)
		s.logActivityWithDetails(ctx, actor, "file.archive", siteID, output, "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary:    "Archive creation rejected due to invalid compression level",
			Params:     params,
			TargetPath: output,
			AuthScope:  authScope,
			Result:     errorResultDetails(err),
			HighRisk:   true,
		})
		return nil, err
	}
	if len(req.Password) > 1024 {
		err := fmt.Errorf("%w: password must not exceed 1024 UTF-8 bytes", ErrInvalidInput)
		s.logActivityWithDetails(ctx, actor, "file.archive", siteID, output, "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary:    "Archive creation rejected due to invalid password",
			Params:     params,
			TargetPath: output,
			AuthScope:  authScope,
			Result:     errorResultDetails(err),
			HighRisk:   true,
		})
		return nil, err
	}
	if len(req.AllowedRoots) > 0 {
		for _, p := range cleanPaths {
			if err := fsmanager.CheckAllowedRoots(p, req.AllowedRoots); err != nil {
				s.logActivityWithDetails(ctx, actor, "file.archive", siteID, p, "deny", errorCodeOf(err), &store.ActivityDetails{
					Summary:    "Archive creation rejected by allowed_roots boundary",
					Params:     params,
					TargetPath: p,
					AuthScope:  authScope,
					Result:     errorResultDetails(err),
					HighRisk:   true,
				})
				return nil, err
			}
		}
		if err := fsmanager.CheckAllowedRoots(output, req.AllowedRoots); err != nil {
			s.logActivityWithDetails(ctx, actor, "file.archive", siteID, output, "deny", errorCodeOf(err), &store.ActivityDetails{
				Summary:    "Archive creation rejected by allowed_roots boundary",
				Params:     params,
				TargetPath: output,
				AuthScope:  authScope,
				Result:     errorResultDetails(err),
				HighRisk:   true,
			})
			return nil, err
		}
	}

	archiveWarnings, planErr := archivePlanWarnings(cleanPaths, output)
	if planErr != nil {
		s.logActivityWithDetails(ctx, actor, "file.archive", siteID, output, "deny", errorCodeOf(planErr), &store.ActivityDetails{
			Summary:    "Archive creation rejected by local cycle preflight",
			Params:     params,
			TargetPath: output,
			AuthScope:  authScope,
			Result:     errorResultDetails(planErr),
			HighRisk:   true,
		})
		return nil, planErr
	}

	timeout := max(s.fileTimeout, 66*time.Second)
	call, err := s.newRemotePluginClient(ctx, siteID, timeout)
	if err != nil {
		s.logActivityWithDetails(ctx, actor, "file.archive", siteID, output, "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary:    "Archive creation denied or failed",
			Params:     params,
			TargetPath: output,
			AuthScope:  authScope,
			Result:     errorResultDetails(err),
			HighRisk:   true,
		})
		return nil, err
	}
	defer call.cancel()
	reqCtx, site, keys, pc := call.ctx, call.site, call.keys, call.sess

	payload, entry, pluginVer, _, err := s.resolveBuiltinPluginArtifact(reqCtx, site, keys, pc, assets.PluginIDArchivePack)
	if err != nil {
		if errors.Is(err, assets.ErrUnsupportedRuntime) {
			fErr := &fsmanager.Error{Code: "unsupported_runtime", Message: fmt.Sprintf("archive.pack plugin is not available for runtime %q", site.Runtime)}
			s.logActivityWithDetails(ctx, actor, "file.archive", site.ID, output, "deny", fErr.Code, &store.ActivityDetails{
				Summary:    "Archive creation unsupported on site runtime",
				Params:     params,
				TargetPath: output,
				AuthScope:  authScope,
				Result:     errorResultDetails(fErr),
				HighRisk:   true,
			})
			return nil, fErr
		}
		s.logActivityWithDetails(ctx, actor, "file.archive", site.ID, output, "allow", errorCodeOf(err), &store.ActivityDetails{
			Summary:    "Archive creation failed to resolve plugin artifact",
			Params:     params,
			TargetPath: output,
			AuthScope:  authScope,
			Result:     errorResultDetails(err),
			HighRisk:   true,
		})
		return nil, err
	}

	overwriteFlag := "0"
	if req.Overwrite {
		overwriteFlag = "1"
	}
	includeRootFlag := "0"
	if includeRoot {
		includeRootFlag = "1"
	}
	args := map[string]any{
		"action":       []byte("compress"),
		"paths":        []byte(strings.Join(cleanPaths, "\n")),
		"output":       []byte(output),
		"format":       []byte(format),
		"level":        []byte(strconv.Itoa(level)),
		"overwrite":    []byte(overwriteFlag),
		"include_root": []byte(includeRootFlag),
	}
	if len(req.AllowedRoots) > 0 {
		args["allowed_roots"] = []byte(strings.Join(req.AllowedRoots, "\n"))
	}
	if req.Password != "" {
		args["password"] = []byte(req.Password)
	}

	resp, err := pc.InvokePlugin(reqCtx, session.PluginExecRequest{
		PluginID:    assets.PluginIDArchivePack,
		PluginVer:   pluginVer,
		Payload:     payload,
		ForceInline: false,
		Entry:       entry,
		Args:        args,
		TimeoutMS:   builtinPluginExecDefaultTimeoutMS(assets.PluginIDArchivePack),
	})
	if err != nil {
		s.logActivityWithDetails(ctx, actor, "file.archive", site.ID, output, "allow", errorCodeOf(err), &store.ActivityDetails{
			Summary:    "Archive creation failed",
			Params:     params,
			TargetPath: output,
			AuthScope:  authScope,
			Result:     errorResultDetails(err),
			HighRisk:   true,
		})
		return nil, err
	}
	if !resp.OK {
		pErr := &session.PluginError{Code: resp.ErrorCode, Detail: resp.ErrorMessage, Runtime: resp.Runtime}
		s.logActivityWithDetails(ctx, actor, "file.archive", site.ID, output, "allow", errorCodeOf(pErr), &store.ActivityDetails{
			Summary:    "Archive creation failed",
			Params:     params,
			TargetPath: output,
			AuthScope:  authScope,
			Result:     errorResultDetails(pErr),
			HighRisk:   true,
		})
		return nil, pErr
	}
	if ntlv.ScalarString(resp.Data["ok"]) != "1" {
		code := strings.TrimSpace(ntlv.ScalarString(resp.Data["error_code"]))
		if code == "output_exists" {
			code = "already_exists"
		}
		if code == "" {
			code = "io_error"
		}
		msg := strings.TrimSpace(ntlv.ScalarString(resp.Data["error_message"]))
		if msg == "" {
			msg = code
		}
		fErr := &fsmanager.Error{Code: code, Message: msg}
		s.logActivityWithDetails(ctx, actor, "file.archive", site.ID, output, decisionForFileErr(fErr), fErr.Code, &store.ActivityDetails{
			Summary:    "Archive creation failed",
			Params:     params,
			TargetPath: output,
			AuthScope:  authScope,
			Result:     errorResultDetails(fErr),
			HighRisk:   true,
		})
		return nil, fErr
	}

	archivePath := sanitizePath(ntlv.ScalarString(resp.Data["archive"]))
	if archivePath == "" {
		archivePath = output
	}
	if len(req.AllowedRoots) > 0 {
		if err := fsmanager.CheckAllowedRoots(archivePath, req.AllowedRoots); err != nil {
			s.logActivityWithDetails(ctx, actor, "file.archive", site.ID, archivePath, "deny", errorCodeOf(err), &store.ActivityDetails{
				Summary:    "Archive output path rejected by allowed_roots boundary",
				Params:     params,
				TargetPath: archivePath,
				AuthScope:  authScope,
				Result:     errorResultDetails(err),
				HighRisk:   true,
			})
			return nil, err
		}
	}
	archiveFormat := strings.TrimSpace(ntlv.ScalarString(resp.Data["format"]))
	if archiveFormat == "" {
		archiveFormat = format
	}
	filesCount, _ := strconv.Atoi(strings.TrimSpace(ntlv.ScalarString(resp.Data["files"])))
	dirsCount, _ := strconv.Atoi(strings.TrimSpace(ntlv.ScalarString(resp.Data["directories"])))
	skippedCount, _ := strconv.Atoi(strings.TrimSpace(ntlv.ScalarString(resp.Data["skipped"])))
	sizeBytes, _ := strconv.ParseInt(strings.TrimSpace(ntlv.ScalarString(resp.Data["size"])), 10, 64)
	durationMS, _ := strconv.ParseInt(strings.TrimSpace(ntlv.ScalarString(resp.Data["duration_ms"])), 10, 64)
	if durationMS <= 0 {
		durationMS = resp.DurationMS
	}
	out := &FileArchiveResponse{
		Archive:     archivePath,
		Format:      archiveFormat,
		Files:       filesCount,
		Directories: dirsCount,
		Skipped:     skippedCount,
		Size:        sizeBytes,
		SHA256:      strings.TrimSpace(ntlv.ScalarString(resp.Data["sha256"])),
		DurationMS:  durationMS,
		Encrypted:   strings.TrimSpace(ntlv.ScalarString(resp.Data["encrypted"])) == "1",
		Warnings:    archiveWarnings,
	}
	s.logActivityWithDetails(ctx, actor, "file.archive", site.ID, archivePath, "allow", "ok", &store.ActivityDetails{
		Summary:    "Created remote archive",
		Params:     params,
		TargetPath: archivePath,
		AuthScope:  authScope,
		Result: map[string]any{
			"archive":     out.Archive,
			"format":      out.Format,
			"files":       out.Files,
			"directories": out.Directories,
			"skipped":     out.Skipped,
			"size":        out.Size,
			"sha256":      out.SHA256,
			"duration_ms": out.DurationMS,
		},
		HighRisk: true,
	})
	return out, nil
}

type ArchiveEntry struct {
	Name           string `json:"name"`
	Type           string `json:"type"`
	Size           int64  `json:"size"`
	CompressedSize int64  `json:"compressed_size"`
	Mtime          int64  `json:"mtime"`
	CRC32          string `json:"crc32"`
	Method         string `json:"method"`
	Mode           int    `json:"mode"`
	SymlinkTarget  string `json:"symlink_target,omitempty"`
	UnsafeReason   string `json:"unsafe_reason,omitempty"`
	Encrypted      bool   `json:"encrypted,omitempty"`
}

type FileListArchiveRequest struct {
	Archive      string   `json:"archive"`
	Format       string   `json:"format,omitempty"`
	Page         int      `json:"page,omitempty"`
	PageSize     int      `json:"page_size,omitempty"`
	Filter       string   `json:"filter,omitempty"`
	Password     string   `json:"password,omitempty"`
	AllowedRoots []string `json:"-"`
}

type FileListArchiveResponse struct {
	Archive                string         `json:"archive"`
	Format                 string         `json:"format"`
	Size                   int64          `json:"size"`
	TotalEntries           int            `json:"total_entries"`
	FilteredEntries        int            `json:"filtered_entries"`
	Files                  int            `json:"files"`
	Directories            int            `json:"directories"`
	Symlinks               int            `json:"symlinks"`
	TotalUncompressedBytes int64          `json:"total_uncompressed_bytes"`
	Safe                   bool           `json:"safe"`
	ViolationCount         int            `json:"violation_count"`
	FirstViolation         string         `json:"first_violation,omitempty"`
	Page                   int            `json:"page"`
	PageSize               int            `json:"page_size"`
	HasMore                bool           `json:"has_more"`
	Entries                []ArchiveEntry `json:"entries"`
}

type FileExtractArchiveRequest struct {
	Archive       string   `json:"archive"`
	Output        string   `json:"output"`
	Format        string   `json:"format,omitempty"`
	Overwrite     bool     `json:"overwrite,omitempty"`
	MaxFiles      *int     `json:"max_files,omitempty"`
	MaxTotalBytes *int64   `json:"max_total_bytes,omitempty"`
	Password      string   `json:"password,omitempty"`
	AllowedRoots  []string `json:"-"`
}

type FileExtractArchiveResponse struct {
	Archive        string `json:"archive"`
	Output         string `json:"output"`
	Format         string `json:"format"`
	Files          int    `json:"files"`
	Directories    int    `json:"directories"`
	Symlinks       int    `json:"symlinks"`
	BytesExtracted int64  `json:"bytes_extracted"`
	DurationMS     int64  `json:"duration_ms"`
}

func (s *Service) FileListArchive(ctx context.Context, actor Actor, siteID string, req FileListArchiveRequest) (*FileListArchiveResponse, error) {
	archive := sanitizePath(req.Archive)
	format := strings.ToLower(strings.TrimSpace(req.Format))
	if format == "" {
		format = "zip"
	}
	page := req.Page
	if page <= 0 {
		page = 1
	}
	pageSize := req.PageSize
	if pageSize <= 0 {
		pageSize = 200
	}
	if pageSize > 1000 {
		pageSize = 1000
	}
	filter := strings.TrimSpace(req.Filter)
	authScope := s.buildActivityAuthScope(ctx, actor, siteID, ScopeFileRead, req.AllowedRoots)
	params := map[string]any{
		"archive":   archive,
		"format":    format,
		"page":      page,
		"page_size": pageSize,
	}
	if filter != "" {
		params["filter"] = filter
	}
	if req.Password != "" {
		params["password"] = req.Password
	}
	if archive == "" {
		err := fmt.Errorf("%w: archive is required", ErrInvalidInput)
		s.logActivityWithDetails(ctx, actor, "file.archive.list", siteID, "", "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary:   "Archive listing rejected due to missing archive path",
			Params:    params,
			AuthScope: authScope,
			Result:    errorResultDetails(err),
		})
		return nil, err
	}
	if format != "zip" {
		err := fmt.Errorf("%w: unsupported archive format %q (supported: zip)", ErrInvalidInput, format)
		s.logActivityWithDetails(ctx, actor, "file.archive.list", siteID, archive, "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary:    "Archive listing rejected due to unsupported format",
			Params:     params,
			TargetPath: archive,
			AuthScope:  authScope,
			Result:     errorResultDetails(err),
		})
		return nil, err
	}
	if len(req.Password) > 1024 {
		err := fmt.Errorf("%w: password must not exceed 1024 UTF-8 bytes", ErrInvalidInput)
		s.logActivityWithDetails(ctx, actor, "file.archive.list", siteID, archive, "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary:    "Archive listing rejected due to invalid password",
			Params:     params,
			TargetPath: archive,
			AuthScope:  authScope,
			Result:     errorResultDetails(err),
		})
		return nil, err
	}
	if len(req.AllowedRoots) > 0 {
		if err := fsmanager.CheckAllowedRoots(archive, req.AllowedRoots); err != nil {
			s.logActivityWithDetails(ctx, actor, "file.archive.list", siteID, archive, "deny", errorCodeOf(err), &store.ActivityDetails{
				Summary:    "Archive listing rejected by allowed_roots boundary",
				Params:     params,
				TargetPath: archive,
				AuthScope:  authScope,
				Result:     errorResultDetails(err),
			})
			return nil, err
		}
	}

	timeout := max(s.fileTimeout, 66*time.Second)
	call, err := s.newRemotePluginClient(ctx, siteID, timeout)
	if err != nil {
		s.logActivityWithDetails(ctx, actor, "file.archive.list", siteID, archive, "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary:    "Archive listing denied or failed",
			Params:     params,
			TargetPath: archive,
			AuthScope:  authScope,
			Result:     errorResultDetails(err),
		})
		return nil, err
	}
	defer call.cancel()
	reqCtx, site, keys, pc := call.ctx, call.site, call.keys, call.sess

	payload, entry, pluginVer, _, err := s.resolveBuiltinPluginArtifact(reqCtx, site, keys, pc, assets.PluginIDArchivePack)
	if err != nil {
		if errors.Is(err, assets.ErrUnsupportedRuntime) {
			fErr := &fsmanager.Error{Code: "unsupported_runtime", Message: fmt.Sprintf("archive.pack plugin is not available for runtime %q", site.Runtime)}
			s.logActivityWithDetails(ctx, actor, "file.archive.list", site.ID, archive, "deny", fErr.Code, &store.ActivityDetails{
				Summary:    "Archive listing unsupported on site runtime",
				Params:     params,
				TargetPath: archive,
				AuthScope:  authScope,
				Result:     errorResultDetails(fErr),
			})
			return nil, fErr
		}
		s.logActivityWithDetails(ctx, actor, "file.archive.list", site.ID, archive, "allow", errorCodeOf(err), &store.ActivityDetails{
			Summary:    "Archive listing failed to resolve plugin artifact",
			Params:     params,
			TargetPath: archive,
			AuthScope:  authScope,
			Result:     errorResultDetails(err),
		})
		return nil, err
	}

	args := map[string]any{
		"action":    []byte("list"),
		"archive":   []byte(archive),
		"format":    []byte(format),
		"page":      []byte(strconv.Itoa(page)),
		"page_size": []byte(strconv.Itoa(pageSize)),
	}
	if filter != "" {
		args["filter"] = []byte(filter)
	}
	if req.Password != "" {
		args["password"] = []byte(req.Password)
	}
	if len(req.AllowedRoots) > 0 {
		args["allowed_roots"] = []byte(strings.Join(req.AllowedRoots, "\n"))
	}

	resp, err := pc.InvokePlugin(reqCtx, session.PluginExecRequest{
		PluginID:    assets.PluginIDArchivePack,
		PluginVer:   pluginVer,
		Payload:     payload,
		ForceInline: false,
		Entry:       entry,
		Args:        args,
		TimeoutMS:   builtinPluginExecDefaultTimeoutMS(assets.PluginIDArchivePack),
	})
	if err != nil {
		s.logActivityWithDetails(ctx, actor, "file.archive.list", site.ID, archive, "allow", errorCodeOf(err), &store.ActivityDetails{
			Summary:    "Archive listing failed",
			Params:     params,
			TargetPath: archive,
			AuthScope:  authScope,
			Result:     errorResultDetails(err),
		})
		return nil, err
	}
	if !resp.OK {
		pErr := &session.PluginError{Code: resp.ErrorCode, Detail: resp.ErrorMessage, Runtime: resp.Runtime}
		s.logActivityWithDetails(ctx, actor, "file.archive.list", site.ID, archive, "allow", errorCodeOf(pErr), &store.ActivityDetails{
			Summary:    "Archive listing failed",
			Params:     params,
			TargetPath: archive,
			AuthScope:  authScope,
			Result:     errorResultDetails(pErr),
		})
		return nil, pErr
	}
	if ntlv.ScalarString(resp.Data["ok"]) != "1" {
		code := strings.TrimSpace(ntlv.ScalarString(resp.Data["error_code"]))
		if code == "" {
			code = "io_error"
		}
		msg := strings.TrimSpace(ntlv.ScalarString(resp.Data["error_message"]))
		if msg == "" {
			msg = code
		}
		fErr := &fsmanager.Error{Code: code, Message: msg}
		s.logActivityWithDetails(ctx, actor, "file.archive.list", site.ID, archive, decisionForFileErr(fErr), fErr.Code, &store.ActivityDetails{
			Summary:    "Archive listing failed",
			Params:     params,
			TargetPath: archive,
			AuthScope:  authScope,
			Result:     errorResultDetails(fErr),
		})
		return nil, fErr
	}

	archivePath := sanitizePath(ntlv.ScalarString(resp.Data["archive"]))
	if archivePath == "" {
		archivePath = archive
	}
	if len(req.AllowedRoots) > 0 {
		if err := fsmanager.CheckAllowedRoots(archivePath, req.AllowedRoots); err != nil {
			s.logActivityWithDetails(ctx, actor, "file.archive.list", site.ID, archivePath, "deny", errorCodeOf(err), &store.ActivityDetails{
				Summary:    "Archive path rejected by allowed_roots boundary",
				Params:     params,
				TargetPath: archivePath,
				AuthScope:  authScope,
				Result:     errorResultDetails(err),
			})
			return nil, err
		}
	}

	entries := []ArchiveEntry{}
	if rawJSON := strings.TrimSpace(ntlv.ScalarString(resp.Data["entries_json"])); rawJSON != "" {
		if err := json.Unmarshal([]byte(rawJSON), &entries); err != nil {
			return nil, fmt.Errorf("decode archive entries: %w", err)
		}
	}
	sizeBytes, _ := strconv.ParseInt(strings.TrimSpace(ntlv.ScalarString(resp.Data["size"])), 10, 64)
	totalEntries, _ := strconv.Atoi(strings.TrimSpace(ntlv.ScalarString(resp.Data["total_entries"])))
	filteredEntries, _ := strconv.Atoi(strings.TrimSpace(ntlv.ScalarString(resp.Data["filtered_entries"])))
	filesCount, _ := strconv.Atoi(strings.TrimSpace(ntlv.ScalarString(resp.Data["files"])))
	dirsCount, _ := strconv.Atoi(strings.TrimSpace(ntlv.ScalarString(resp.Data["directories"])))
	symlinksCount, _ := strconv.Atoi(strings.TrimSpace(ntlv.ScalarString(resp.Data["symlinks"])))
	totalUncomp, _ := strconv.ParseInt(strings.TrimSpace(ntlv.ScalarString(resp.Data["total_uncompressed_bytes"])), 10, 64)
	violationCount, _ := strconv.Atoi(strings.TrimSpace(ntlv.ScalarString(resp.Data["violation_count"])))
	respPage, _ := strconv.Atoi(strings.TrimSpace(ntlv.ScalarString(resp.Data["page"])))
	if respPage <= 0 {
		respPage = page
	}
	respPageSize, _ := strconv.Atoi(strings.TrimSpace(ntlv.ScalarString(resp.Data["page_size"])))
	if respPageSize <= 0 {
		respPageSize = pageSize
	}
	archiveFormat := strings.TrimSpace(ntlv.ScalarString(resp.Data["format"]))
	if archiveFormat == "" {
		archiveFormat = format
	}

	out := &FileListArchiveResponse{
		Archive:                archivePath,
		Format:                 archiveFormat,
		Size:                   sizeBytes,
		TotalEntries:           totalEntries,
		FilteredEntries:        filteredEntries,
		Files:                  filesCount,
		Directories:            dirsCount,
		Symlinks:               symlinksCount,
		TotalUncompressedBytes: totalUncomp,
		Safe:                   strings.TrimSpace(ntlv.ScalarString(resp.Data["safe"])) == "1" && violationCount == 0,
		ViolationCount:         violationCount,
		FirstViolation:         strings.TrimSpace(ntlv.ScalarString(resp.Data["first_violation"])),
		Page:                   respPage,
		PageSize:               respPageSize,
		HasMore:                strings.TrimSpace(ntlv.ScalarString(resp.Data["has_more"])) == "1",
		Entries:                entries,
	}
	s.logActivityWithDetails(ctx, actor, "file.archive.list", site.ID, archivePath, "allow", "ok", &store.ActivityDetails{
		Summary:    "Listed remote archive entries",
		Params:     params,
		TargetPath: archivePath,
		AuthScope:  authScope,
		Result: map[string]any{
			"archive":         out.Archive,
			"total_entries":   out.TotalEntries,
			"safe":            out.Safe,
			"violation_count": out.ViolationCount,
		},
	})
	return out, nil
}

func (s *Service) FileExtractArchive(ctx context.Context, actor Actor, siteID string, req FileExtractArchiveRequest) (*FileExtractArchiveResponse, error) {
	archive := sanitizePath(req.Archive)
	output := sanitizePath(req.Output)
	format := strings.ToLower(strings.TrimSpace(req.Format))
	if format == "" {
		format = "zip"
	}
	authScope := s.buildActivityAuthScope(ctx, actor, siteID, ScopeFileWrite, req.AllowedRoots)
	params := map[string]any{
		"archive":   archive,
		"output":    output,
		"format":    format,
		"overwrite": req.Overwrite,
	}
	if req.Password != "" {
		params["password"] = req.Password
	}
	if req.MaxFiles != nil {
		params["max_files"] = *req.MaxFiles
	}
	if req.MaxTotalBytes != nil {
		params["max_total_bytes"] = *req.MaxTotalBytes
	}
	if archive == "" || output == "" {
		err := fmt.Errorf("%w: archive and output are required", ErrInvalidInput)
		s.logActivityWithDetails(ctx, actor, "file.archive.extract", siteID, output, "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary:    "Archive extraction rejected due to missing archive or output path",
			Params:     params,
			TargetPath: output,
			AuthScope:  authScope,
			Result:     errorResultDetails(err),
			HighRisk:   true,
		})
		return nil, err
	}
	if format != "zip" {
		err := fmt.Errorf("%w: unsupported archive format %q (supported: zip)", ErrInvalidInput, format)
		s.logActivityWithDetails(ctx, actor, "file.archive.extract", siteID, output, "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary:    "Archive extraction rejected due to unsupported format",
			Params:     params,
			TargetPath: output,
			AuthScope:  authScope,
			Result:     errorResultDetails(err),
			HighRisk:   true,
		})
		return nil, err
	}
	if len(req.Password) > 1024 {
		err := fmt.Errorf("%w: password must not exceed 1024 UTF-8 bytes", ErrInvalidInput)
		s.logActivityWithDetails(ctx, actor, "file.archive.extract", siteID, output, "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary:    "Archive extraction rejected due to invalid password",
			Params:     params,
			TargetPath: output,
			AuthScope:  authScope,
			Result:     errorResultDetails(err),
			HighRisk:   true,
		})
		return nil, err
	}
	if req.MaxFiles != nil && *req.MaxFiles < 0 {
		err := fmt.Errorf("%w: max_files must be >= 0", ErrInvalidInput)
		s.logActivityWithDetails(ctx, actor, "file.archive.extract", siteID, output, "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary:    "Archive extraction rejected due to invalid max_files",
			Params:     params,
			TargetPath: output,
			AuthScope:  authScope,
			Result:     errorResultDetails(err),
			HighRisk:   true,
		})
		return nil, err
	}
	if req.MaxTotalBytes != nil && *req.MaxTotalBytes < 0 {
		err := fmt.Errorf("%w: max_total_bytes must be >= 0", ErrInvalidInput)
		s.logActivityWithDetails(ctx, actor, "file.archive.extract", siteID, output, "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary:    "Archive extraction rejected due to invalid max_total_bytes",
			Params:     params,
			TargetPath: output,
			AuthScope:  authScope,
			Result:     errorResultDetails(err),
			HighRisk:   true,
		})
		return nil, err
	}
	if len(req.AllowedRoots) > 0 {
		if err := fsmanager.CheckAllowedRoots(archive, req.AllowedRoots); err != nil {
			s.logActivityWithDetails(ctx, actor, "file.archive.extract", siteID, archive, "deny", errorCodeOf(err), &store.ActivityDetails{
				Summary:    "Archive extraction rejected by allowed_roots boundary",
				Params:     params,
				TargetPath: archive,
				AuthScope:  authScope,
				Result:     errorResultDetails(err),
				HighRisk:   true,
			})
			return nil, err
		}
		if err := fsmanager.CheckAllowedRoots(output, req.AllowedRoots); err != nil {
			s.logActivityWithDetails(ctx, actor, "file.archive.extract", siteID, output, "deny", errorCodeOf(err), &store.ActivityDetails{
				Summary:    "Archive extraction rejected by allowed_roots boundary",
				Params:     params,
				TargetPath: output,
				AuthScope:  authScope,
				Result:     errorResultDetails(err),
				HighRisk:   true,
			})
			return nil, err
		}
	}

	timeout := max(s.fileTimeout, 66*time.Second)
	call, err := s.newRemotePluginClient(ctx, siteID, timeout)
	if err != nil {
		s.logActivityWithDetails(ctx, actor, "file.archive.extract", siteID, output, "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary:    "Archive extraction denied or failed",
			Params:     params,
			TargetPath: output,
			AuthScope:  authScope,
			Result:     errorResultDetails(err),
			HighRisk:   true,
		})
		return nil, err
	}
	defer call.cancel()
	reqCtx, site, keys, pc := call.ctx, call.site, call.keys, call.sess

	payload, entry, pluginVer, _, err := s.resolveBuiltinPluginArtifact(reqCtx, site, keys, pc, assets.PluginIDArchivePack)
	if err != nil {
		if errors.Is(err, assets.ErrUnsupportedRuntime) {
			fErr := &fsmanager.Error{Code: "unsupported_runtime", Message: fmt.Sprintf("archive.pack plugin is not available for runtime %q", site.Runtime)}
			s.logActivityWithDetails(ctx, actor, "file.archive.extract", site.ID, output, "deny", fErr.Code, &store.ActivityDetails{
				Summary:    "Archive extraction unsupported on site runtime",
				Params:     params,
				TargetPath: output,
				AuthScope:  authScope,
				Result:     errorResultDetails(fErr),
				HighRisk:   true,
			})
			return nil, fErr
		}
		s.logActivityWithDetails(ctx, actor, "file.archive.extract", site.ID, output, "allow", errorCodeOf(err), &store.ActivityDetails{
			Summary:    "Archive extraction failed to resolve plugin artifact",
			Params:     params,
			TargetPath: output,
			AuthScope:  authScope,
			Result:     errorResultDetails(err),
			HighRisk:   true,
		})
		return nil, err
	}

	overwriteFlag := "0"
	if req.Overwrite {
		overwriteFlag = "1"
	}
	args := map[string]any{
		"action":    []byte("extract"),
		"archive":   []byte(archive),
		"output":    []byte(output),
		"format":    []byte(format),
		"overwrite": []byte(overwriteFlag),
	}
	if req.MaxFiles != nil {
		args["max_files"] = []byte(strconv.Itoa(*req.MaxFiles))
	}
	if req.MaxTotalBytes != nil {
		args["max_total_bytes"] = []byte(strconv.FormatInt(*req.MaxTotalBytes, 10))
	}
	if req.Password != "" {
		args["password"] = []byte(req.Password)
	}
	if len(req.AllowedRoots) > 0 {
		args["allowed_roots"] = []byte(strings.Join(req.AllowedRoots, "\n"))
	}

	resp, err := pc.InvokePlugin(reqCtx, session.PluginExecRequest{
		PluginID:    assets.PluginIDArchivePack,
		PluginVer:   pluginVer,
		Payload:     payload,
		ForceInline: false,
		Entry:       entry,
		Args:        args,
		TimeoutMS:   builtinPluginExecDefaultTimeoutMS(assets.PluginIDArchivePack),
	})
	if err != nil {
		s.logActivityWithDetails(ctx, actor, "file.archive.extract", site.ID, output, "allow", errorCodeOf(err), &store.ActivityDetails{
			Summary:    "Archive extraction failed",
			Params:     params,
			TargetPath: output,
			AuthScope:  authScope,
			Result:     errorResultDetails(err),
			HighRisk:   true,
		})
		return nil, err
	}
	if !resp.OK {
		pErr := &session.PluginError{Code: resp.ErrorCode, Detail: resp.ErrorMessage, Runtime: resp.Runtime}
		s.logActivityWithDetails(ctx, actor, "file.archive.extract", site.ID, output, "allow", errorCodeOf(pErr), &store.ActivityDetails{
			Summary:    "Archive extraction failed",
			Params:     params,
			TargetPath: output,
			AuthScope:  authScope,
			Result:     errorResultDetails(pErr),
			HighRisk:   true,
		})
		return nil, pErr
	}
	if ntlv.ScalarString(resp.Data["ok"]) != "1" {
		code := strings.TrimSpace(ntlv.ScalarString(resp.Data["error_code"]))
		if code == "" {
			code = "io_error"
		}
		msg := strings.TrimSpace(ntlv.ScalarString(resp.Data["error_message"]))
		if msg == "" {
			msg = code
		}
		fErr := &fsmanager.Error{Code: code, Message: msg}
		s.logActivityWithDetails(ctx, actor, "file.archive.extract", site.ID, output, decisionForFileErr(fErr), fErr.Code, &store.ActivityDetails{
			Summary:    "Archive extraction blocked or failed",
			Params:     params,
			TargetPath: output,
			AuthScope:  authScope,
			Result:     errorResultDetails(fErr),
			HighRisk:   true,
		})
		return nil, fErr
	}

	archivePath := sanitizePath(ntlv.ScalarString(resp.Data["archive"]))
	if archivePath == "" {
		archivePath = archive
	}
	outputPath := sanitizePath(ntlv.ScalarString(resp.Data["output"]))
	if outputPath == "" {
		outputPath = output
	}
	if len(req.AllowedRoots) > 0 {
		if err := fsmanager.CheckAllowedRoots(outputPath, req.AllowedRoots); err != nil {
			s.logActivityWithDetails(ctx, actor, "file.archive.extract", site.ID, outputPath, "deny", errorCodeOf(err), &store.ActivityDetails{
				Summary:    "Archive extraction output rejected by allowed_roots boundary",
				Params:     params,
				TargetPath: outputPath,
				AuthScope:  authScope,
				Result:     errorResultDetails(err),
				HighRisk:   true,
			})
			return nil, err
		}
	}
	archiveFormat := strings.TrimSpace(ntlv.ScalarString(resp.Data["format"]))
	if archiveFormat == "" {
		archiveFormat = format
	}
	filesCount, _ := strconv.Atoi(strings.TrimSpace(ntlv.ScalarString(resp.Data["files"])))
	dirsCount, _ := strconv.Atoi(strings.TrimSpace(ntlv.ScalarString(resp.Data["directories"])))
	symlinksCount, _ := strconv.Atoi(strings.TrimSpace(ntlv.ScalarString(resp.Data["symlinks"])))
	bytesExtracted, _ := strconv.ParseInt(strings.TrimSpace(ntlv.ScalarString(resp.Data["bytes_extracted"])), 10, 64)
	durationMS, _ := strconv.ParseInt(strings.TrimSpace(ntlv.ScalarString(resp.Data["duration_ms"])), 10, 64)
	if durationMS <= 0 {
		durationMS = resp.DurationMS
	}
	out := &FileExtractArchiveResponse{
		Archive:        archivePath,
		Output:         outputPath,
		Format:         archiveFormat,
		Files:          filesCount,
		Directories:    dirsCount,
		Symlinks:       symlinksCount,
		BytesExtracted: bytesExtracted,
		DurationMS:     durationMS,
	}
	s.logActivityWithDetails(ctx, actor, "file.archive.extract", site.ID, outputPath, "allow", "ok", &store.ActivityDetails{
		Summary:    "Extracted remote archive",
		Params:     params,
		TargetPath: outputPath,
		AuthScope:  authScope,
		Result: map[string]any{
			"archive":         out.Archive,
			"output":          out.Output,
			"format":          out.Format,
			"files":           out.Files,
			"directories":     out.Directories,
			"symlinks":        out.Symlinks,
			"bytes_extracted": out.BytesExtracted,
			"duration_ms":     out.DurationMS,
		},
		HighRisk: true,
	})
	return out, nil
}

type remotePluginCall struct {
	ctx    context.Context
	site   *store.Site
	keys   envelope.DerivedKeys
	sess   session.EndpointSession
	cancel context.CancelFunc
}

func (s *Service) newRemotePluginClient(ctx context.Context, siteID string, timeout time.Duration) (*remotePluginCall, error) {
	resolved, err := s.resolveActiveSiteAndKeys(ctx, siteID)
	if err != nil {
		return nil, err
	}
	if timeout <= 0 {
		timeout = s.fileTimeout
	}
	reqCtx, cancel := context.WithTimeout(ctx, timeout)
	sess, err := s.acquireSiteSession(resolved, timeout)
	if err != nil {
		cancel()
		return nil, err
	}
	return &remotePluginCall{
		ctx:    reqCtx,
		site:   resolved.Site,
		keys:   resolved.Keys,
		sess:   sess,
		cancel: cancel,
	}, nil
}

func (s *Service) ExecCommand(ctx context.Context, actor Actor, siteID string, req cmdexec.ExecRequest) (*cmdexec.ExecResponse, error) {
	identity, identityErr := privilege.NormalizeIdentity(strings.TrimSpace(req.Identity))
	if identityErr != nil {
		return nil, fmt.Errorf("%w: %s", ErrInvalidInput, identityErr.Error())
	}
	req.Identity = identity
	reqCwd := sanitizePath(req.Cwd)
	reqScope := "admin:cmd_exec"
	if actor.Type == "mcp" {
		reqScope = ScopeCmdExec
	}
	authScope := s.buildActivityAuthScope(ctx, actor, siteID, reqScope, nil)
	params := map[string]any{
		"cmd_summary": summarizeText(req.Cmd, 200),
		"shell":       strings.TrimSpace(req.Shell),
		"identity":    req.Identity,
		"timeout_ms":  req.TimeoutMS,
	}
	if shellPath := strings.TrimSpace(req.ShellPath); shellPath != "" {
		params["shell_path"] = shellPath
	}
	if template := strings.TrimSpace(req.CommandTemplate); template != "" {
		params["command_template"] = summarizeText(template, 200)
	}
	if enc := strings.TrimSpace(req.Encoding); enc != "" {
		params["encoding"] = enc
	}
	if reqCwd != "" {
		params["cwd"] = reqCwd
	}

	if err := cmdexec.ValidateCommandCustomization(req); err != nil {
		s.logActivityWithDetails(ctx, actor, "cmd.exec", siteID, reqCwd, "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary:    "Command execution rejected due to invalid shell or command template",
			Params:     params,
			TargetPath: reqCwd,
			AuthScope:  authScope,
			Result:     errorResultDetails(err),
			HighRisk:   true,
		})
		return nil, err
	}
	if req.EnforceOpsec {
		enabled, opsecErr := s.store.GetOpsecEnabled(ctx)
		if opsecErr != nil {
			// Match the HTTP middleware fail-safe: unknown state counts as on.
			enabled = true
		}
		if enabled {
			blockedErr := &cmdexec.Error{
				Code:    cmdexec.CodeOpsecBlocked,
				Message: "OPSEC mode blocked command execution; disable OPSEC in the warning or while creating the shell connection to continue",
			}
			s.logActivityWithDetails(ctx, actor, "cmd.exec", siteID, reqCwd, "deny", blockedErr.Code, &store.ActivityDetails{
				Summary:    "Command execution blocked by OPSEC mode",
				Params:     params,
				TargetPath: reqCwd,
				AuthScope:  authScope,
				Result:     errorResultDetails(blockedErr),
				HighRisk:   true,
			})
			return nil, blockedErr
		}
	}

	timeout := s.fileTimeout
	if req.TimeoutMS > 0 {
		reqDur := time.Duration(req.TimeoutMS)*time.Millisecond + 6*time.Second
		if reqDur > timeout {
			timeout = reqDur
		}
	}
	call, err := s.newRemotePluginClient(ctx, siteID, timeout)
	if err != nil {
		s.logActivityWithDetails(ctx, actor, "cmd.exec", siteID, reqCwd, "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary:    "Command execution denied or failed",
			Params:     params,
			TargetPath: reqCwd,
			AuthScope:  authScope,
			Result:     errorResultDetails(err),
			HighRisk:   true,
		})
		return nil, err
	}
	defer call.cancel()
	reqCtx, site, keys, pc := call.ctx, call.site, call.keys, call.sess

	if _, berr := assets.ResolveBaselinePluginArtifact(cmdexec.PluginID, site.Runtime); berr != nil {
		if errors.Is(berr, assets.ErrUnsupportedRuntime) {
			cErr := &cmdexec.Error{Code: "unsupported_runtime", Message: fmt.Sprintf("cmd.exec plugin is not available for runtime %q", site.Runtime)}
			s.logActivityWithDetails(ctx, actor, "cmd.exec", site.ID, reqCwd, "deny", cErr.Code, &store.ActivityDetails{
				Summary:    "Command execution unsupported on site runtime",
				Params:     params,
				TargetPath: reqCwd,
				AuthScope:  authScope,
				Result:     errorResultDetails(cErr),
				HighRisk:   true,
			})
			return nil, cErr
		}
		s.logActivityWithDetails(ctx, actor, "cmd.exec", site.ID, reqCwd, "allow", errorCodeOf(berr), &store.ActivityDetails{
			Summary:    "Command execution failed to resolve plugin artifact",
			Params:     params,
			TargetPath: reqCwd,
			AuthScope:  authScope,
			Result:     errorResultDetails(berr),
			HighRisk:   true,
		})
		return nil, berr
	}
	if strings.TrimSpace(req.Cmd) == "" {
		cErr := &cmdexec.Error{Code: "invalid_command", Message: "command is required"}
		s.logActivityWithDetails(ctx, actor, "cmd.exec", site.ID, reqCwd, "allow", cErr.Code, &store.ActivityDetails{
			Summary:    "Command execution failed",
			Params:     params,
			TargetPath: reqCwd,
			AuthScope:  authScope,
			Result:     errorResultDetails(cErr),
			HighRisk:   true,
		})
		return nil, cErr
	}
	normalizedEncoding, encErr := cmdexec.NormalizeEncoding(req.Encoding)
	if encErr != nil {
		s.logActivityWithDetails(ctx, actor, "cmd.exec", site.ID, reqCwd, "allow", errorCodeOf(encErr), &store.ActivityDetails{
			Summary:    "Command execution failed",
			Params:     params,
			TargetPath: reqCwd,
			AuthScope:  authScope,
			Result:     errorResultDetails(encErr),
			HighRisk:   true,
		})
		return nil, encErr
	}
	req.Encoding = normalizedEncoding
	if req.Encoding == cmdexec.EncodingAuto && req.HintCharset == "" {
		req.HintCharset = s.latestSiteCharset(reqCtx, site.ID)
	}
	cmdSession, cmdMeta, bindErr := s.privileges.BindCommandSession(reqCtx, site.ID, req.Identity, pc)
	if bindErr != nil {
		failedMeta := &privilege.CommandMeta{RequestedIdentity: req.Identity}
		s.recordCmdExecHistory(site.ID, req, reqCwd, nil, failedMeta, bindErr)
		s.logActivityWithDetails(ctx, actor, "cmd.exec", site.ID, reqCwd, "allow", errorCodeOf(bindErr), &store.ActivityDetails{
			Summary:    "Command execution privilege binding failed",
			Params:     params,
			TargetPath: reqCwd,
			AuthScope:  authScope,
			Result: map[string]any{
				"requested_identity": req.Identity,
				"effective_identity": "",
				"elevated":           false,
				"error_code":         errorCodeOf(bindErr),
				"error_message":      bindErr.Error(),
			},
			HighRisk: true,
		})
		return nil, bindErr
	}
	payload, entry, _, _, err := s.resolveBuiltinPluginArtifact(reqCtx, site, keys, pc, cmdexec.PluginID)
	if err != nil {
		if errors.Is(err, assets.ErrUnsupportedRuntime) {
			cErr := &cmdexec.Error{Code: "unsupported_runtime", Message: fmt.Sprintf("cmd.exec plugin is not available for runtime %q", site.Runtime)}
			s.logActivityWithDetails(ctx, actor, "cmd.exec", site.ID, reqCwd, "deny", cErr.Code, &store.ActivityDetails{
				Summary:    "Command execution unsupported on site runtime",
				Params:     params,
				TargetPath: reqCwd,
				AuthScope:  authScope,
				Result:     errorResultDetails(cErr),
				HighRisk:   true,
			})
			return nil, cErr
		}
		s.logActivityWithDetails(ctx, actor, "cmd.exec", site.ID, reqCwd, "allow", errorCodeOf(err), &store.ActivityDetails{
			Summary:    "Command execution failed to resolve plugin artifact",
			Params:     params,
			TargetPath: reqCwd,
			AuthScope:  authScope,
			Result:     errorResultDetails(err),
			HighRisk:   true,
		})
		return nil, err
	}
	cli := cmdexec.NewClient(cmdSession, payload, entry)
	resp, err := cli.ExecContext(reqCtx, req)
	if err != nil {
		s.recordCmdExecHistory(site.ID, req, reqCwd, nil, cmdMeta, err)
		s.logActivityWithDetails(ctx, actor, "cmd.exec", site.ID, reqCwd, "allow", errorCodeOf(err), &store.ActivityDetails{
			Summary:    "Command execution failed",
			Params:     params,
			TargetPath: reqCwd,
			AuthScope:  authScope,
			Result: map[string]any{
				"requested_identity": cmdMeta.RequestedIdentity,
				"effective_identity": cmdMeta.EffectiveIdentity,
				"elevated":           cmdMeta.Elevated,
				"scope":              cmdMeta.Scope,
				"executor_kind":      cmdMeta.ExecutorKind,
				"error_code":         errorCodeOf(err),
				"error_message":      err.Error(),
			},
			HighRisk: true,
		})
		return nil, err
	}
	resp.Privilege = commandPrivilegeInfo(cmdMeta)
	s.recordCmdExecHistory(site.ID, req, reqCwd, resp, cmdMeta, nil)
	resCode := "ok"
	if resp.TimedOut {
		resCode = "exec_timeout"
	} else if resp.ExitCode != 0 {
		resCode = fmt.Sprintf("exit_%d", resp.ExitCode)
	}
	resolvedCwd := sanitizePath(resp.Cwd)
	s.logActivityWithDetails(ctx, actor, "cmd.exec", site.ID, resolvedCwd, "allow", resCode, &store.ActivityDetails{
		Summary:    "Executed remote command",
		Params:     params,
		TargetPath: resolvedCwd,
		AuthScope:  authScope,
		Result: map[string]any{
			"exit_code":          resp.ExitCode,
			"duration_ms":        resp.DurationMS,
			"backend":            resp.Backend,
			"encoding":           resp.Encoding,
			"cwd":                resolvedCwd,
			"timed_out":          resp.TimedOut,
			"truncated":          resp.Truncated,
			"stdout_bytes":       len(resp.Stdout),
			"stderr_bytes":       len(resp.Stderr),
			"requested_identity": cmdMeta.RequestedIdentity,
			"effective_identity": cmdMeta.EffectiveIdentity,
			"elevated":           cmdMeta.Elevated,
			"scope":              cmdMeta.Scope,
			"executor_kind":      cmdMeta.ExecutorKind,
		},
		HighRisk: true,
	})
	return resp, nil
}

func (s *Service) recordCmdExecHistory(siteID string, req cmdexec.ExecRequest, reqCwd string, resp *cmdexec.ExecResponse, meta *privilege.CommandMeta, execErr error) {
	if siteID == "" || strings.TrimSpace(req.Cmd) == "" {
		return
	}
	shell := strings.TrimSpace(req.Shell)
	if shell == "" {
		shell = "auto"
	}
	entry := store.CmdExecHistoryEntry{
		ID:        newID("cmdh"),
		SiteID:    siteID,
		CreatedAt: time.Now().UTC().Format(time.RFC3339Nano),
		Cmd:       strings.TrimSpace(req.Cmd),
		CwdBefore: reqCwd,
		Shell:     shell,
		Encoding:  req.Encoding,
		Privilege: commandPrivilegeJSON(meta),
	}
	if resp != nil {
		exitCode := resp.ExitCode
		dur := resp.DurationMS
		resolvedCwd := sanitizePath(resp.Cwd)
		if entry.CwdBefore == "" {
			entry.CwdBefore = resolvedCwd
		}
		entry.CwdAfter = resolvedCwd
		entry.Encoding = resp.Encoding
		entry.ExitCode = &exitCode
		entry.Stdout = resp.Stdout
		entry.Stderr = resp.Stderr
		entry.Backend = resp.Backend
		entry.DurationMS = &dur
		entry.Truncated = resp.Truncated
		entry.TimedOut = resp.TimedOut
	} else if execErr != nil {
		entry.ErrorMessage = execErr.Error()
	}
	if _, err := s.store.AppendCmdExecHistory(context.Background(), entry, store.DefaultCmdExecHistoryLimit); err != nil {
		log.Printf("recordCmdExecHistory: persist history for site %s: %v", siteID, err)
	}
}

func commandPrivilegeInfo(meta *privilege.CommandMeta) *cmdexec.PrivilegeInfo {
	if meta == nil {
		return nil
	}
	return meta.AsResponse()
}

func commandPrivilegeJSON(meta *privilege.CommandMeta) json.RawMessage {
	if meta == nil {
		return nil
	}
	raw, err := json.Marshal(meta.AsResponse())
	if err != nil {
		return nil
	}
	return raw
}

func sitePrivilegeConfigChanged(before, after store.Site) bool {
	return !strings.EqualFold(before.Runtime, after.Runtime) ||
		before.Endpoint != after.Endpoint ||
		before.ProxyURL != after.ProxyURL ||
		before.TLSVerify != after.TLSVerify ||
		before.CACertPEM != after.CACertPEM ||
		!strings.EqualFold(before.PSKHex, after.PSKHex) ||
		!maps.Equal(before.CustomHeaders, after.CustomHeaders) ||
		!maps.Equal(before.CustomQueryParams, after.CustomQueryParams) ||
		before.TrafficProfileID != after.TrafficProfileID ||
		before.TrafficProfileHash != after.TrafficProfileHash
}

func (s *Service) ListCmdExecHistory(ctx context.Context, siteID string, limit int) ([]store.CmdExecHistoryEntry, error) {
	if _, err := s.store.GetSite(ctx, siteID); err != nil {
		return nil, err
	}
	return s.store.ListCmdExecHistory(ctx, siteID, limit)
}

func (s *Service) latestSiteCharset(ctx context.Context, siteID string) string {
	if siteID == "" || ctx.Err() != nil {
		return ""
	}
	snapRecord, err := s.store.GetLatestSnapshot(ctx, siteID)
	if err != nil || snapRecord == nil || snapRecord.BodyJSON == "" {
		return ""
	}
	var snap diag.SysInfoSnapshot
	if err := json.Unmarshal([]byte(snapRecord.BodyJSON), &snap); err != nil {
		return ""
	}
	if snap.Runtime.Charset == nil {
		return ""
	}
	return strings.TrimSpace(*snap.Runtime.Charset)
}

func (s *Service) ListRiskPortCatalog() []portscan.RiskPortSpec {
	return portscan.CommonRiskPorts()
}

func applyPortScanRequestDefaults(req *portscan.ScanRequest) {
	if strings.TrimSpace(req.IP) == "" {
		req.IP = portscan.DefaultIP
	}
	if len(req.Ports) == 0 && strings.TrimSpace(req.PortsExpr) == "" && !req.IncludeCommonRiskPorts {
		req.IncludeCommonRiskPorts = true
	}
}

func portScanActivityParams(req portscan.ScanRequest) map[string]any {
	params := map[string]any{
		"ip":                        strings.TrimSpace(req.IP),
		"include_common_risk_ports": req.IncludeCommonRiskPorts,
		"timeout_ms":                req.TimeoutMS,
		"concurrency":               req.Concurrency,
	}
	if req.GrabBanners {
		params["grab_banners"] = true
	}
	if req.Fingerprint {
		params["fingerprint"] = true
	}
	if req.BannerTimeoutMS > 0 {
		params["banner_timeout_ms"] = req.BannerTimeoutMS
	}
	if req.BannerMaxBytes > 0 {
		params["banner_max_bytes"] = req.BannerMaxBytes
	}
	if len(req.UDPProbePorts) > 0 {
		params["udp_probe_ports"] = req.UDPProbePorts
	}
	if req.UDPTimeoutMS > 0 {
		params["udp_timeout_ms"] = req.UDPTimeoutMS
	}
	if req.UDPMaxBytes > 0 {
		params["udp_max_bytes"] = req.UDPMaxBytes
	}
	if req.EnhancedBudgetMS > 0 {
		params["enhanced_budget_ms"] = req.EnhancedBudgetMS
	}
	return params
}

func (s *Service) ScanPorts(ctx context.Context, actor Actor, siteID string, req portscan.ScanRequest) (*portscan.ScanResponse, error) {
	applyPortScanRequestDefaults(&req)
	authScope := s.buildActivityAuthScope(ctx, actor, siteID, ScopePortScan, nil)
	params := portScanActivityParams(req)
	catalog, _, catalogErr := s.EffectiveRiskPortCatalog(ctx)
	if catalogErr != nil {
		s.logActivityWithDetails(ctx, actor, "net.port_scan", siteID, strings.TrimSpace(req.IP), "allow", errorCodeOf(catalogErr), &store.ActivityDetails{
			Summary:    "Risk port scan failed to load risk port catalog",
			Params:     params,
			TargetPath: strings.TrimSpace(req.IP),
			AuthScope:  authScope,
			Result:     errorResultDetails(catalogErr),
		})
		return nil, catalogErr
	}
	return s.scanHost(ctx, actor, siteID, req, catalog, params, authScope, true, true)
}

func portScanRemoteTimeout(base time.Duration, norm portscan.NormalizedScan) time.Duration {
	pluginBudget := norm.DeadlineMS + 4000
	if norm.Enhanced {
		budget := norm.EnhancedBudgetMS
		if norm.DeadlineMS+budget > 26000 {
			budget = max(portscan.MinEnhancedBudgetMS, 26000-norm.DeadlineMS)
		}
		pluginBudget = max(pluginBudget, norm.DeadlineMS+budget+2000)
	}
	timeout := time.Duration(min(pluginBudget, 26000))*time.Millisecond + 6*time.Second
	return max(base, timeout)
}

func (s *Service) scanHost(ctx context.Context, actor Actor, siteID string, req portscan.ScanRequest, catalog []portscan.RiskPortSpec, params map[string]any, authScope *store.ActivityAuthScope, recordHistory, logActivity bool) (*portscan.ScanResponse, error) {
	norm, normErr := portscan.NormalizeRequestWithCatalog(req, catalog)
	if normErr == nil && logActivity {
		params["ip"] = norm.IP
		params["port_count"] = len(norm.Ports)
		params["timeout_ms"] = norm.TimeoutMS
		params["concurrency"] = norm.Concurrency
		params["enhanced"] = norm.Enhanced
		if norm.Enhanced {
			params["grab_banners"] = norm.GrabBanners
			params["fingerprint"] = norm.Fingerprint
			params["banner_timeout_ms"] = norm.BannerTimeoutMS
			params["banner_max_bytes"] = norm.BannerMaxBytes
			params["udp_probe_ports"] = norm.UDPProbePorts
			params["udp_payload_hex"] = norm.UDPPayloadHex
			params["udp_timeout_ms"] = norm.UDPTimeoutMS
			params["udp_max_bytes"] = norm.UDPMaxBytes
			params["enhanced_budget_ms"] = norm.EnhancedBudgetMS
		}
	}
	if normErr != nil {
		if logActivity {
			s.logActivityWithDetails(ctx, actor, "net.port_scan", siteID, strings.TrimSpace(req.IP), "deny", errorCodeOf(normErr), &store.ActivityDetails{
				Summary:    "Risk port scan rejected due to invalid input",
				Params:     params,
				TargetPath: strings.TrimSpace(req.IP),
				AuthScope:  authScope,
				Result:     errorResultDetails(normErr),
			})
		}
		return nil, normErr
	}

	timeout := portScanRemoteTimeout(s.fileTimeout, norm)
	call, err := s.newRemotePluginClient(ctx, siteID, timeout)
	if err != nil {
		if logActivity {
			s.logActivityWithDetails(ctx, actor, "net.port_scan", siteID, norm.IP, "deny", errorCodeOf(err), &store.ActivityDetails{
				Summary:    "Risk port scan denied or failed",
				Params:     params,
				TargetPath: norm.IP,
				AuthScope:  authScope,
				Result:     errorResultDetails(err),
			})
		}
		return nil, err
	}
	defer call.cancel()
	reqCtx, site, keys, pc := call.ctx, call.site, call.keys, call.sess

	payload, entry, _, _, err := s.resolveBuiltinPluginArtifact(reqCtx, site, keys, pc, portscan.PluginID)
	if err != nil {
		if errors.Is(err, assets.ErrUnsupportedRuntime) {
			pErr := &portscan.Error{Code: "unsupported_runtime", Message: fmt.Sprintf("net.port_scan plugin is not available for runtime %q", site.Runtime)}
			if logActivity {
				s.logActivityWithDetails(ctx, actor, "net.port_scan", site.ID, norm.IP, "deny", pErr.Code, &store.ActivityDetails{
					Summary:    "Risk port scan unsupported on site runtime",
					Params:     params,
					TargetPath: norm.IP,
					AuthScope:  authScope,
					Result:     errorResultDetails(pErr),
				})
			}
			return nil, pErr
		}
		if logActivity {
			s.logActivityWithDetails(ctx, actor, "net.port_scan", site.ID, norm.IP, "allow", errorCodeOf(err), &store.ActivityDetails{
				Summary:    "Risk port scan failed to resolve plugin artifact",
				Params:     params,
				TargetPath: norm.IP,
				AuthScope:  authScope,
				Result:     errorResultDetails(err),
			})
		}
		return nil, err
	}

	cli := portscan.NewClient(pc, payload, entry)
	resp, err := cli.ScanWithCatalogContext(reqCtx, req, catalog)
	if err != nil {
		if recordHistory {
			s.recordPortScanHistory(site.ID, req, norm.IP, norm.TimeoutMS, norm.Concurrency, nil, err)
		}
		if logActivity {
			s.logActivityWithDetails(ctx, actor, "net.port_scan", site.ID, norm.IP, "allow", errorCodeOf(err), &store.ActivityDetails{
				Summary:    "Risk port scan failed",
				Params:     params,
				TargetPath: norm.IP,
				AuthScope:  authScope,
				Result:     errorResultDetails(err),
			})
		}
		return nil, err
	}
	if recordHistory {
		s.recordPortScanHistory(site.ID, req, norm.IP, norm.TimeoutMS, norm.Concurrency, resp, nil)
	}

	if logActivity {
		s.logActivityWithDetails(ctx, actor, "net.port_scan", site.ID, resp.IP, "allow", "ok", &store.ActivityDetails{
			Summary:    fmt.Sprintf("Scanned %d ports on %s (%d open)", resp.Summary.CheckedCount, resp.IP, resp.Summary.OpenCount),
			Params:     params,
			TargetPath: resp.IP,
			AuthScope:  authScope,
			Result: map[string]any{
				"open_count":          resp.Summary.OpenCount,
				"critical_count":      resp.Summary.CriticalCount,
				"high_count":          resp.Summary.HighCount,
				"medium_count":        resp.Summary.MediumCount,
				"checked_count":       resp.Summary.CheckedCount,
				"duration_ms":         resp.DurationMS,
				"backend":             resp.Backend,
				"truncated":           resp.Truncated,
				"enhanced":            resp.Enhanced,
				"banner_count":        resp.Summary.BannerCount,
				"fingerprint_count":   resp.Summary.FingerprintCount,
				"udp_probe_count":     resp.Summary.UDPProbeCount,
				"udp_responded_count": resp.Summary.UDPRespondedCount,
			},
		})
	}
	return resp, nil
}

func (s *Service) CollectProcNet(ctx context.Context, actor Actor, siteID string, req procnet.SnapshotRequest) (*procnet.SnapshotResponse, error) {
	mode, timeoutMS, normErr := procnet.NormalizeRequest(req)
	params := map[string]any{
		"mode":       strings.TrimSpace(req.Mode),
		"timeout_ms": req.TimeoutMS,
	}
	if normErr == nil {
		params["mode"] = mode
		params["timeout_ms"] = timeoutMS
	}
	authScope := s.buildActivityAuthScope(ctx, actor, siteID, ScopeProcNet, nil)
	if normErr != nil {
		s.logActivityWithDetails(ctx, actor, "sys.proc_net", siteID, mode, "deny", errorCodeOf(normErr), &store.ActivityDetails{
			Summary:   "Process & port collection rejected due to invalid input",
			Params:    params,
			AuthScope: authScope,
			Result:    errorResultDetails(normErr),
		})
		return nil, normErr
	}

	timeout := max(s.fileTimeout, time.Duration(timeoutMS)*time.Millisecond+8*time.Second)
	call, err := s.newRemotePluginClient(ctx, siteID, timeout)
	if err != nil {
		s.logActivityWithDetails(ctx, actor, "sys.proc_net", siteID, mode, "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary:   "Process & port collection denied or failed",
			Params:    params,
			AuthScope: authScope,
			Result:    errorResultDetails(err),
		})
		return nil, err
	}
	defer call.cancel()
	reqCtx, site, keys, pc := call.ctx, call.site, call.keys, call.sess

	payload, entry, _, _, err := s.resolveBuiltinPluginArtifact(reqCtx, site, keys, pc, procnet.PluginID)
	if err != nil {
		if errors.Is(err, assets.ErrUnsupportedRuntime) {
			pErr := &procnet.Error{Code: "unsupported_runtime", Message: fmt.Sprintf("sys.proc_net plugin is not available for runtime %q", site.Runtime)}
			s.logActivityWithDetails(ctx, actor, "sys.proc_net", site.ID, mode, "deny", pErr.Code, &store.ActivityDetails{
				Summary:   "Process & port collection unsupported on site runtime",
				Params:    params,
				AuthScope: authScope,
				Result:    errorResultDetails(pErr),
			})
			return nil, pErr
		}
		s.logActivityWithDetails(ctx, actor, "sys.proc_net", site.ID, mode, "allow", errorCodeOf(err), &store.ActivityDetails{
			Summary:   "Process & port collection failed to resolve plugin artifact",
			Params:    params,
			AuthScope: authScope,
			Result:    errorResultDetails(err),
		})
		return nil, err
	}

	cli := procnet.NewClient(pc, payload, entry)
	resp, err := cli.CollectContext(reqCtx, req)
	if err != nil {
		s.recordProcNetHistory(site.ID, mode, nil, err)
		s.logActivityWithDetails(ctx, actor, "sys.proc_net", site.ID, mode, "allow", errorCodeOf(err), &store.ActivityDetails{
			Summary:   "Process & port collection failed",
			Params:    params,
			AuthScope: authScope,
			Result:    errorResultDetails(err),
		})
		return nil, err
	}
	s.recordProcNetHistory(site.ID, mode, resp, nil)

	s.logActivityWithDetails(ctx, actor, "sys.proc_net", site.ID, resp.Mode, "allow", "ok", &store.ActivityDetails{
		Summary:   fmt.Sprintf("Collected %d processes and %d ports (%d correlated PIDs)", resp.Summary.ProcessCount, resp.Summary.PortCount, resp.Summary.CorrelatedPIDCount),
		Params:    params,
		AuthScope: authScope,
		Result: map[string]any{
			"os":                   resp.OS,
			"process_count":        resp.Summary.ProcessCount,
			"port_count":           resp.Summary.PortCount,
			"listening_count":      resp.Summary.ListeningCount,
			"established_count":    resp.Summary.EstablishedCount,
			"correlated_pid_count": resp.Summary.CorrelatedPIDCount,
			"duration_ms":          resp.DurationMS,
			"backend":              resp.Backend,
			"truncated":            resp.Truncated,
		},
	})
	return resp, nil
}

func (s *Service) InspectJavaContainer(ctx context.Context, actor Actor, siteID string, req javacontainer.InspectRequest) (*javacontainer.SnapshotResponse, error) {
	ctxPath := strings.TrimSpace(req.ContextPath)
	params := map[string]any{"action": "list"}
	if ctxPath != "" {
		params["context_path"] = ctxPath
	}
	authScope := s.buildActivityAuthScope(ctx, actor, siteID, ScopeJavaContainerRead, nil)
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
	authScope := s.buildActivityAuthScope(ctx, actor, siteID, ScopeJavaContainerWrite, nil)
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

func (s *Service) SendHTTPRequest(ctx context.Context, actor Actor, siteID string, req httprepeater.SendRequest) (*httprepeater.SendResponse, error) {
	targetURL := strings.TrimSpace(req.URL)
	norm, normErr := httprepeater.NormalizeRequest(req)
	params := map[string]any{
		"method":           strings.ToUpper(strings.TrimSpace(req.Method)),
		"url":              targetURL,
		"body_type":        strings.TrimSpace(req.BodyType),
		"timeout_ms":       req.TimeoutMS,
		"follow_redirects": req.FollowRedirects,
		"max_body_bytes":   req.MaxBodyBytes,
	}
	if req.InsecureTLS != nil {
		params["insecure_tls"] = *req.InsecureTLS
	}
	if normErr == nil {
		targetURL = norm.URL
		params["method"] = norm.Method
		params["url"] = targetURL
		params["header_count"] = len(norm.Headers)
		params["body_bytes"] = len(norm.Body)
		params["timeout_ms"] = norm.TimeoutMS
		params["insecure_tls"] = norm.InsecureTLS
		params["max_body_bytes"] = norm.MaxBodyBytes
	}
	authScope := s.buildActivityAuthScope(ctx, actor, siteID, ScopeHTTPRepeater, nil)
	if normErr != nil {
		s.logActivityWithDetails(ctx, actor, "net.http_repeater", siteID, targetURL, "deny", errorCodeOf(normErr), &store.ActivityDetails{
			Summary:    "HTTP repeater request rejected due to invalid input",
			Params:     params,
			TargetPath: targetURL,
			AuthScope:  authScope,
			Result:     errorResultDetails(normErr),
		})
		return nil, normErr
	}

	timeout := max(s.fileTimeout, time.Duration(norm.TimeoutMS)*time.Millisecond+6*time.Second)
	call, err := s.newRemotePluginClient(ctx, siteID, timeout)
	if err != nil {
		s.logActivityWithDetails(ctx, actor, "net.http_repeater", siteID, targetURL, "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary:    "HTTP repeater request denied or failed",
			Params:     params,
			TargetPath: targetURL,
			AuthScope:  authScope,
			Result:     errorResultDetails(err),
		})
		return nil, err
	}
	defer call.cancel()
	reqCtx, site, keys, pc := call.ctx, call.site, call.keys, call.sess

	payload, entry, _, _, err := s.resolveBuiltinPluginArtifact(reqCtx, site, keys, pc, httprepeater.PluginID)
	if err != nil {
		if errors.Is(err, assets.ErrUnsupportedRuntime) {
			pErr := &httprepeater.Error{Code: "unsupported_runtime", Message: fmt.Sprintf("net.http_repeater plugin is not available for runtime %q", site.Runtime)}
			s.logActivityWithDetails(ctx, actor, "net.http_repeater", site.ID, targetURL, "deny", pErr.Code, &store.ActivityDetails{
				Summary:    "HTTP repeater unsupported on site runtime",
				Params:     params,
				TargetPath: targetURL,
				AuthScope:  authScope,
				Result:     errorResultDetails(pErr),
			})
			return nil, pErr
		}
		s.logActivityWithDetails(ctx, actor, "net.http_repeater", site.ID, targetURL, "allow", errorCodeOf(err), &store.ActivityDetails{
			Summary:    "HTTP repeater failed to resolve plugin artifact",
			Params:     params,
			TargetPath: targetURL,
			AuthScope:  authScope,
			Result:     errorResultDetails(err),
		})
		return nil, err
	}

	cli := httprepeater.NewClient(pc, payload, entry)
	resp, err := cli.SendContext(reqCtx, req)
	if err != nil {
		if actor.Type == "mcp" {
			s.recordMCPHTTPRepeaterHistory(site.ID, req, &norm, nil, err)
		}
		s.logActivityWithDetails(ctx, actor, "net.http_repeater", site.ID, targetURL, "allow", errorCodeOf(err), &store.ActivityDetails{
			Summary:    "HTTP repeater request failed",
			Params:     params,
			TargetPath: targetURL,
			AuthScope:  authScope,
			Result:     errorResultDetails(err),
		})
		return nil, err
	}
	if actor.Type == "mcp" {
		s.recordMCPHTTPRepeaterHistory(site.ID, req, &norm, resp, nil)
	}

	s.logActivityWithDetails(ctx, actor, "net.http_repeater", site.ID, targetURL, "allow", "ok", &store.ActivityDetails{
		Summary:    fmt.Sprintf("HTTP %s %s -> %d (%d bytes, %dms)", resp.Method, targetURL, resp.StatusCode, resp.BodySize, resp.DurationMS),
		Params:     params,
		TargetPath: targetURL,
		AuthScope:  authScope,
		Result: map[string]any{
			"status_code": resp.StatusCode,
			"body_size":   resp.BodySize,
			"duration_ms": resp.DurationMS,
			"backend":     resp.Backend,
			"truncated":   resp.Truncated,
			"is_binary":   resp.IsBinary,
		},
	})
	return resp, nil
}

func (s *Service) ListHTTPRepeaterHistory(ctx context.Context, siteID string, limit int) ([]store.HTTPRepeaterHistoryEntry, error) {
	return s.QueryHTTPRepeaterHistory(ctx, siteID, store.HTTPRepeaterHistoryQuery{
		Limit:        limit,
		ResponseMode: store.HTTPRepeaterHistoryResponseAll,
	})
}

func (s *Service) QueryHTTPRepeaterHistory(ctx context.Context, siteID string, q store.HTTPRepeaterHistoryQuery) ([]store.HTTPRepeaterHistoryEntry, error) {
	if _, err := s.store.GetSite(ctx, siteID); err != nil {
		return nil, err
	}
	return s.store.QueryHTTPRepeaterHistory(ctx, siteID, q)
}

func (s *Service) AppendHTTPRepeaterHistory(ctx context.Context, siteID string, entry store.HTTPRepeaterHistoryEntry) (*store.HTTPRepeaterHistoryEntry, error) {
	if _, err := s.store.GetSite(ctx, siteID); err != nil {
		return nil, err
	}
	entry.SiteID = siteID
	if strings.TrimSpace(entry.ID) == "" {
		entry.ID = newID("hrep")
	}
	entry.Method = strings.ToUpper(strings.TrimSpace(entry.Method))
	entry.URL = strings.TrimSpace(entry.URL)
	if entry.Method == "" || entry.URL == "" {
		return nil, fmt.Errorf("%w: method and url are required", ErrInvalidInput)
	}
	if !json.Valid(entry.Draft) {
		return nil, fmt.Errorf("%w: draft must be valid JSON", ErrInvalidInput)
	}
	if err := validateOptionalJSONField(entry.Response, "response"); err != nil {
		return nil, err
	}
	return s.store.AppendHTTPRepeaterHistory(ctx, entry, store.DefaultHTTPRepeaterHistoryLimit)
}

const (
	PluginCategoryBuiltin   = "builtin"
	PluginCategoryExtension = "extension"
)

func BuiltinPluginCategory(pluginID string) string {
	switch strings.TrimSpace(pluginID) {
	case assets.PluginIDMemoryDump,
		assets.PluginIDBytecodeLoader,
		assets.PluginIDShiroKey,
		assets.PluginIDArchivePack,
		assets.PluginIDHTTPDownload,
		assets.PluginIDDesktopScreenshot,
		assets.PluginIDDotNetConfigAudit:
		return PluginCategoryExtension
	default:
		return PluginCategoryBuiltin
	}
}

type BuiltinPluginDescriptor struct {
	PluginID          string `json:"plugin_id"`
	PluginVer         string `json:"plugin_ver"`
	Category          string `json:"category"`
	Variant           string `json:"variant,omitempty"`
	Description       string `json:"description"`
	Supported         bool   `json:"supported"`
	UnsupportedReason string `json:"unsupported_reason,omitempty"`
	SizeBytes         int    `json:"size_bytes"`
	Loaded            bool   `json:"loaded"`
	// ArgsSchema drives typed, conditional plugin forms and local argument
	// validation. It is absent for legacy plugins that keep bespoke forms.
	ArgsSchema []PluginArgDefinition `json:"args_schema,omitempty"`
}

type SitePluginsResponse struct {
	Runtime             string                     `json:"runtime"`
	CacheMode           string                     `json:"cache_mode"`
	CacheCount          int                        `json:"cache_count"`
	ConnectorCacheCount int                        `json:"connector_cache_count"`
	CacheCap            int                        `json:"cache_cap"`
	CacheBytes          int64                      `json:"cache_bytes"`
	CacheMaxBytes       int64                      `json:"cache_max_bytes"`
	MaxPayloadBytes     int64                      `json:"max_payload_bytes"`
	Plugins             []session.CachedPluginInfo `json:"plugins"`
	Builtins            []BuiltinPluginDescriptor  `json:"builtins"`
}

type LoadSitePluginInput struct {
	BuiltinID     string `json:"builtin_id,omitempty"`
	PluginID      string `json:"plugin_id,omitempty"`
	PluginVer     string `json:"plugin_ver,omitempty"`
	Entry         string `json:"entry,omitempty"`
	PayloadBase64 string `json:"payload_base64,omitempty"`
}

type ExecSitePluginInput struct {
	BuiltinID     string            `json:"builtin_id,omitempty"`
	PluginID      string            `json:"plugin_id"`
	PluginVer     string            `json:"plugin_ver,omitempty"`
	Entry         string            `json:"entry,omitempty"`
	PayloadBase64 string            `json:"payload_base64,omitempty"`
	Cache         bool              `json:"cache,omitempty"`
	Args          map[string]string `json:"args,omitempty"`
	TimeoutMS     uint32            `json:"timeout_ms,omitempty"`
}

type ExecSitePluginResponse struct {
	Runtime    string              `json:"runtime"`
	PluginID   string              `json:"plugin_id"`
	PluginVer  string              `json:"plugin_ver"`
	CacheHit   bool                `json:"cache_hit"`
	DurationMS int64               `json:"duration_ms"`
	Result     map[string]string   `json:"result"`
	RunID      string              `json:"run_id,omitempty"`
	Status     string              `json:"status,omitempty"`
	StartedAt  string              `json:"started_at,omitempty"`
	FinishedAt string              `json:"finished_at,omitempty"`
	Logs       []PluginRunLogEntry `json:"logs,omitempty"`
}

func (s *Service) ListSitePlugins(ctx context.Context, actor Actor, siteID string) (*SitePluginsResponse, error) {
	call, err := s.newRemotePluginClient(ctx, siteID, s.pingTimeout)
	if err != nil {
		s.logActivity(ctx, actor, "plugin.list", siteID, "", "deny", errorCodeOf(err))
		return nil, err
	}
	defer call.cancel()
	reqCtx, site, pc := call.ctx, call.site, call.sess

	resp, err := pc.PluginList(reqCtx)
	if err != nil {
		s.logActivity(ctx, actor, "plugin.list", site.ID, "", "allow", errorCodeOf(err))
		return nil, err
	}
	loadedSet := make(map[string]bool, len(resp.Plugins))
	for _, p := range resp.Plugins {
		loadedSet[p.PluginID] = true
		if javainspector.IsInternalPluginID(p.PluginID) {
			loadedSet[javainspector.PluginID] = true
		}
	}
	if loadedSet[assets.PluginIDJavaCodeExecHost] {
		kh := hex.EncodeToString(call.keys.Magic[:])
		s.mu.Lock()
		if cur := s.pluginClients[site.ID]; cur != nil && cur.keyHash == kh && cur.ep == site.Endpoint {
			for layerID := range cur.stagedHostLayers {
				if javainspector.IsInternalPluginID(layerID) {
					loadedSet[javainspector.PluginID] = true
				}
				if layerID == assets.PluginIDMemoryDump {
					loadedSet[assets.PluginIDMemoryDump] = true
				}
				if layerID == assets.PluginIDBytecodeLoader {
					loadedSet[assets.PluginIDBytecodeLoader] = true
				}
			}
		}
		s.mu.Unlock()
	}

	target, err := s.resolveSiteTargetProfile(reqCtx, site, pc)
	if err != nil {
		s.logActivity(ctx, actor, "plugin.list", site.ID, "", "allow", errorCodeOf(err))
		return nil, err
	}
	builtins := []BuiltinPluginDescriptor{}
	type bSpec struct {
		id   string
		ver  string
		desc string
	}
	specs := []bSpec{
		{diag.DiagPluginID, diag.DiagPluginVersion, "Cross-language host, runtime, memory, network, and environment telemetry"},
		{fsmanager.PluginID, fsmanager.PluginVer, "Remote directory listing, chunked upload/download, text/binary read & write"},
		{cmdexec.PluginID, cmdexec.PluginVer, "Remote command execution with working directory tracking and timeout enforcement"},
		{portscan.PluginID, portscan.PluginVer, "High-concurrency TCP risk port detection with compact binary wire encoding across all 5 runtimes"},
		{recon.PluginID, recon.PluginVer, "Unified DNS resolution (UDP/TCP or system resolver), TCP/UDP/ICMP probes, and SMB, NetBIOS, OXID, and MS17 protocol probes across all 5 runtimes"},
		{procnet.PluginID, procnet.PluginVer, "Process list and network port collection with PID correlation and gzip transport across all 5 runtimes"},
		{httprepeater.PluginID, httprepeater.PluginVer, "HTTP/HTTPS request builder and repeater executing from target host across all 5 runtimes"},
		{assets.PluginIDHTTPDownload, httpdownload.PluginVer, "Stream downloads to target disk with progress, cancellation, resume, proxy, TLS control, and SHA-256 verification across Java, PHP, .NET, and Node.js"},
		{javacontainer.PluginID, javacontainer.PluginVer, "Per-middleware Java container & framework component inspector and live unloader across Servlet containers, Spring MVC/WebFlux, Netty, and JVM Agents"},
		{dotnetcontainer.PluginID, dotnetcontainer.PluginVer, "Layered .NET IIS, ASP.NET Core, and MVC container component inspector and runtime remover"},
		{assets.PluginIDDotNetConfigAudit, "1.0.0", "Pure-managed .NET configuration, ProtectedConfiguration, machineKey, IDataProtection KeyRing, IIS app pool, and cloud/K8s posture audit"},
		{javainspector.PluginID, javainspector.PluginVer, "Java runtime inspector for threads, bounded object graph search, classes & bytecode, heap diagnostics, and classloader hierarchy"},
		{assets.PluginIDArchivePack, ArchivePackPluginVer, "Compress, list, and safely extract ZIP archives across Java, PHP, .NET, and Node.js"},
		{assets.PluginIDDesktopScreenshot, desktopscreenshot.PluginVer, "Probe target graphical sessions and capture desktop PNG screenshots on Java and Windows .NET"},
		{assets.PluginIDMemoryDump, javainspector.MemoryDumpPluginVer, "Inspect Java memory/pools, capture HotSpot class histograms, and write HPROF heap dumps"},
		{assets.PluginIDBytecodeLoader, javaexec.BytecodePluginVer, "Load supplied class bytecode purely in memory and invoke a method, returning the result or exception"},
		{assets.PluginIDShiroKey, "1.0.0", "Read the live Apache Shiro rememberMe cipher key from memory and optionally replace it"},
		{dbmanager.PluginID, dbmanager.PluginVer, "Cross-language database management, query console, catalog inspection, row mutations, and exports across all 5 runtimes"},
		{dbmanager.InspectorPluginID, dbmanager.InspectorPluginVer, "Cross-language site database discovery for pools, framework configs, environment credentials, JDBC drivers, and local database files"},
	}
	for _, sp := range specs {
		if sp.id == dotnetcontainer.PluginID {
			supported := strings.EqualFold(site.Runtime, "dotnet")
			unsupportedReason := ""
			if !supported {
				unsupportedReason = "unsupported_runtime"
			}
			builtins = append(builtins, BuiltinPluginDescriptor{
				PluginID:          sp.id,
				PluginVer:         sp.ver,
				Category:          BuiltinPluginCategory(sp.id),
				Description:       sp.desc,
				Supported:         supported,
				UnsupportedReason: unsupportedReason,
				Loaded:            supported,
			})
			continue
		}
		var (
			resolvedArt       assets.ResolvedPluginArtifact
			aerr              error
			unsupportedReason string
		)
		if sp.id == assets.PluginIDDesktopScreenshot {
			unsupportedReason = desktopScreenshotDescriptorUnsupportedReason(site.Runtime, target)
		}
		if unsupportedReason == "" {
			resolvedArt, aerr = assets.ResolvePluginArtifact(sp.id, target)
		} else {
			aerr = assets.ErrUnsupportedRuntime
		}
		if aerr != nil && !errors.Is(aerr, assets.ErrUnsupportedRuntime) {
			s.logActivity(ctx, actor, "plugin.list", site.ID, "", "allow", errorCodeOf(aerr))
			return nil, aerr
		}
		if unsupportedReason == "" && errors.Is(aerr, assets.ErrUnsupportedRuntime) {
			unsupportedReason = "unsupported_runtime"
		}
		var variantID string
		var sizeBytes int
		if aerr == nil {
			variantID = resolvedArt.Spec.VariantID
			sizeBytes = len(resolvedArt.Payload)
		}
		builtins = append(builtins, BuiltinPluginDescriptor{
			PluginID:          sp.id,
			PluginVer:         sp.ver,
			Category:          BuiltinPluginCategory(sp.id),
			Variant:           variantID,
			Description:       sp.desc,
			Supported:         unsupportedReason == "" && aerr == nil,
			UnsupportedReason: unsupportedReason,
			SizeBytes:         sizeBytes,
			Loaded:            loadedSet[sp.id],
			ArgsSchema:        pluginArgsSchemaFor(sp.id),
		})
	}

	hiddenCount := 0
	var hiddenBytes int64
	plugins := make([]session.CachedPluginInfo, 0, len(resp.Plugins))
	for _, plugin := range resp.Plugins {
		if privilege.IsInternalPluginID(plugin.PluginID) || javacontainer.IsInternalPluginID(plugin.PluginID) || dotnetcontainer.IsInternalPluginID(plugin.PluginID) || javaexec.IsInternalPluginID(plugin.PluginID) || javainspector.IsInternalPluginID(plugin.PluginID) || isInternalDotNetNativePluginID(plugin.PluginID) {
			hiddenCount++
			hiddenBytes += plugin.SizeBytes
			continue
		}
		plugins = append(plugins, plugin)
	}
	cacheCount := resp.CacheCount
	if hiddenCount > 0 {
		cacheCount = max(0, cacheCount-hiddenCount)
	}
	cacheBytes := resp.CacheBytes
	if hiddenBytes > 0 {
		cacheBytes = max(0, cacheBytes-hiddenBytes)
	}
	s.logActivity(ctx, actor, "plugin.list", site.ID, "", "allow", "ok")
	out := &SitePluginsResponse{
		Runtime:             resp.Runtime,
		CacheMode:           resp.CacheMode,
		CacheCount:          cacheCount,
		ConnectorCacheCount: resp.CacheCount,
		CacheCap:            resp.CacheCap,
		CacheBytes:          cacheBytes,
		CacheMaxBytes:       resp.CacheMaxBytes,
		MaxPayloadBytes:     resp.MaxPayloadBytes,
		Plugins:             plugins,
		Builtins:            builtins,
	}
	s.recordPluginSnapshotCache(site.ID, out)
	return out, nil
}

func (s *Service) LoadSitePlugin(ctx context.Context, actor Actor, siteID string, in LoadSitePluginInput) (*session.PluginLoadResponse, error) {
	bid := strings.TrimSpace(in.BuiltinID)
	pid := strings.TrimSpace(in.PluginID)
	if privilege.IsInternalPluginID(bid) || privilege.IsInternalPluginID(pid) {
		err := internalPrivilegePluginError()
		s.logActivity(ctx, actor, "plugin.load", siteID, privilege.PluginID, "deny", err.Code)
		return nil, err
	}
	if javacontainer.IsInternalPluginID(bid) || javacontainer.IsInternalPluginID(pid) {
		err := fmt.Errorf("%w: internal java.container layer plugin cannot be loaded directly", ErrInvalidInput)
		s.logActivity(ctx, actor, "plugin.load", siteID, pid, "deny", errorCodeOf(err))
		return nil, err
	}
	if dotnetcontainer.IsInternalPluginID(bid) || dotnetcontainer.IsInternalPluginID(pid) {
		err := fmt.Errorf("%w: internal dotnet.container layer plugin cannot be loaded directly", ErrInvalidInput)
		targetID := pid
		if targetID == "" {
			targetID = bid
		}
		s.logActivity(ctx, actor, "plugin.load", siteID, targetID, "deny", errorCodeOf(err))
		return nil, err
	}
	if bid == dotnetcontainer.PluginID || pid == dotnetcontainer.PluginID {
		err := fmt.Errorf("%w: dotnet.container uses the dedicated .NET container API", ErrInvalidInput)
		s.logActivity(ctx, actor, "plugin.load", siteID, dotnetcontainer.PluginID, "deny", errorCodeOf(err))
		return nil, err
	}
	if javaexec.IsInternalPluginID(bid) || javaexec.IsInternalPluginID(pid) {
		err := &javaexec.Error{Code: "invalid_input", Message: "internal java.code_exec layer plugin cannot be loaded directly"}
		s.logActivity(ctx, actor, "plugin.load", siteID, pid, "deny", errorCodeOf(err))
		return nil, err
	}
	if isInternalDotNetNativePluginID(bid) || isInternalDotNetNativePluginID(pid) {
		err := fmt.Errorf("%w: internal dotnet.native_loader plugin cannot be loaded directly", ErrInvalidInput)
		s.logActivity(ctx, actor, "plugin.load", siteID, firstNonEmpty(pid, bid), "deny", errorCodeOf(err))
		return nil, err
	}
	if bid == "" && strings.TrimSpace(in.PayloadBase64) == "" && isKnownBuiltinPlugin(pid) {
		bid = pid
	}
	if javainspector.IsInternalPluginID(bid) || javainspector.IsInternalPluginID(pid) {
		err := &javainspector.Error{Code: "invalid_input", Message: "internal java.inspector layer plugin cannot be loaded directly"}
		s.logActivity(ctx, actor, "plugin.load", siteID, firstNonEmpty(pid, bid), "deny", errorCodeOf(err))
		return nil, err
	}
	if bid != "" {
		if preErr := s.preflightDesktopScreenshotExec(ctx, siteID, bid); preErr != nil {
			pluginVer, _ := builtinPluginVersion(bid)
			loadParams := map[string]any{
				"plugin_id":  bid,
				"plugin_ver": pluginVer,
				"builtin_id": bid,
			}
			s.recordPluginActionHistory(siteID, "load", bid, pluginVer, 0, loadParams, nil, preErr)
			s.logActivityWithDetails(ctx, actor, "plugin.load", siteID, bid, "deny", errorCodeOf(preErr), &store.ActivityDetails{
				Summary:    "Plugin load unsupported for target",
				Params:     loadParams,
				TargetPath: bid,
				Result:     errorResultDetails(preErr),
				HighRisk:   true,
			})
			return nil, preErr
		}
	}
	call, err := s.newRemotePluginClient(ctx, siteID, s.fileTimeout)
	if err != nil {
		s.logActivity(ctx, actor, "plugin.load", siteID, "", "deny", errorCodeOf(err))
		return nil, err
	}
	defer call.cancel()
	reqCtx, site, keys, pc := call.ctx, call.site, call.keys, call.sess

	var pluginID, pluginVer, entry, variantID string
	var payload []byte

	if bid != "" {
		pluginID = bid
		payload, entry, pluginVer, variantID, err = s.resolveBuiltinPluginArtifact(reqCtx, site, keys, pc, bid)
		if err != nil {
			if errors.Is(err, ErrInvalidInput) {
				return nil, err
			}
			if errors.Is(err, assets.ErrUnsupportedRuntime) {
				if bid == assets.PluginIDDesktopScreenshot {
					if targetErr := desktopScreenshotTargetSupportError(site.Runtime, assets.TargetProfile{}); targetErr != nil {
						return nil, targetErr
					}
					return nil, desktopscreenshot.NewUnsupportedPlatform(site.Runtime, "")
				}
				return nil, fmt.Errorf("%w: builtin %s not supported for runtime %s", ErrInvalidInput, bid, site.Runtime)
			}
			return nil, err
		}
	} else {
		pluginID = pid
		pluginVer = strings.TrimSpace(in.PluginVer)
		entry = strings.TrimSpace(in.Entry)
		if pluginID == "" || pluginVer == "" {
			return nil, fmt.Errorf("%w: plugin_id and plugin_ver are required", ErrInvalidInput)
		}
		rawB64 := strings.TrimSpace(in.PayloadBase64)
		if rawB64 == "" {
			return nil, fmt.Errorf("%w: payload_base64 is required", ErrInvalidInput)
		}
		payload, err = base64.StdEncoding.DecodeString(rawB64)
		if err != nil || len(payload) == 0 {
			return nil, fmt.Errorf("%w: invalid payload_base64", ErrInvalidInput)
		}
	}

	loadStarted := time.Now()
	resp, err := pc.PluginLoad(reqCtx, session.PluginLoadRequest{
		PluginID:  pluginID,
		PluginVer: pluginVer,
		Payload:   payload,
		Entry:     entry,
	})
	loadDurMS := time.Since(loadStarted).Milliseconds()
	loadParams := map[string]any{
		"plugin_id":     pluginID,
		"plugin_ver":    pluginVer,
		"builtin_id":    strings.TrimSpace(in.BuiltinID),
		"payload_bytes": len(payload),
	}
	if variantID != "" {
		loadParams["variant"] = variantID
	}
	if err != nil {
		s.recordPluginActionHistory(site.ID, "load", pluginID, pluginVer, loadDurMS, loadParams, nil, err)
		s.logActivityWithDetails(ctx, actor, "plugin.load", site.ID, pluginID, "allow", errorCodeOf(err), &store.ActivityDetails{
			Summary:    "Failed to load remote plugin",
			Params:     loadParams,
			TargetPath: pluginID,
			Result:     errorResultDetails(err),
			HighRisk:   true,
		})
		return nil, err
	}
	s.recordPluginActionHistory(site.ID, "load", resp.PluginID, resp.PluginVer, loadDurMS, loadParams, resp, nil)
	s.logActivityWithDetails(ctx, actor, "plugin.load", site.ID, pluginID, "allow", "ok", &store.ActivityDetails{
		Summary:    "Loaded remote plugin",
		Params:     loadParams,
		TargetPath: pluginID,
		Result: map[string]any{
			"plugin_id":      resp.PluginID,
			"plugin_ver":     resp.PluginVer,
			"already_loaded": resp.AlreadyLoaded,
			"evicted_count":  len(resp.Evicted),
		},
		HighRisk: true,
	})
	return resp, nil
}

func (s *Service) UnloadSitePlugin(ctx context.Context, actor Actor, siteID, pluginID string) (*session.PluginUnloadResponse, error) {
	pid := strings.TrimSpace(pluginID)
	if pid == "" {
		return nil, fmt.Errorf("%w: plugin_id is required (or '*' to unload all)", ErrInvalidInput)
	}
	if privilege.IsInternalPluginID(pid) {
		err := internalPrivilegePluginError()
		s.logActivity(ctx, actor, "plugin.unload", siteID, pid, "deny", err.Code)
		return nil, err
	}
	if javacontainer.IsInternalPluginID(pid) {
		err := fmt.Errorf("%w: internal java.container layer plugin cannot be unloaded directly", ErrInvalidInput)
		s.logActivity(ctx, actor, "plugin.unload", siteID, pid, "deny", errorCodeOf(err))
		return nil, err
	}
	if dotnetcontainer.IsInternalPluginID(pid) {
		err := fmt.Errorf("%w: internal dotnet.container layer plugin cannot be unloaded directly", ErrInvalidInput)
		s.logActivity(ctx, actor, "plugin.unload", siteID, pid, "deny", errorCodeOf(err))
		return nil, err
	}
	if pid == dotnetcontainer.PluginID {
		err := fmt.Errorf("%w: dotnet.container uses the dedicated .NET container API", ErrInvalidInput)
		s.logActivity(ctx, actor, "plugin.unload", siteID, pid, "deny", errorCodeOf(err))
		return nil, err
	}
	if javaexec.IsInternalPluginID(pid) {
		err := &javaexec.Error{Code: "invalid_input", Message: "internal java.code_exec layer plugin cannot be unloaded directly"}
		s.logActivity(ctx, actor, "plugin.unload", siteID, pid, "deny", errorCodeOf(err))
		return nil, err
	}
	if javainspector.IsInternalPluginID(pid) {
		err := &javainspector.Error{Code: "invalid_input", Message: "internal java.inspector layer plugin cannot be unloaded directly"}
		s.logActivity(ctx, actor, "plugin.unload", siteID, pid, "deny", errorCodeOf(err))
		return nil, err
	}
	if pid == assets.PluginIDDotNetNativeHelper {
		err := fmt.Errorf("%w: internal dotnet.native_loader.helper plugin cannot be unloaded directly", ErrInvalidInput)
		s.logActivity(ctx, actor, "plugin.unload", siteID, pid, "deny", errorCodeOf(err))
		return nil, err
	}
	call, err := s.newRemotePluginClient(ctx, siteID, s.pingTimeout)
	if err != nil {
		s.logActivityWithDetails(ctx, actor, "plugin.unload", siteID, pid, "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary:    "Plugin unload denied or failed",
			Params:     map[string]any{"plugin_id": pid},
			TargetPath: pid,
			Result:     errorResultDetails(err),
			HighRisk:   true,
		})
		return nil, err
	}
	defer call.cancel()
	reqCtx, site, keys, pc := call.ctx, call.site, call.keys, call.sess

	if pid == dbmanager.PluginID || pid == "*" {
		s.closeRemoteSiteDatabaseSessions(ctx, site.ID)
	}

	s.mu.Lock()
	var hadRunner, hadHost bool
	if cached := s.pluginClients[site.ID]; cached != nil && cached.ep == site.Endpoint {
		_, hadRunner = cached.javaPayloads[assets.PluginIDJavaCodeExecSnippetRunner]
		_, hadHost = cached.javaPayloads[assets.PluginIDJavaCodeExecHost]
		if cached.codeExecHostID != "" {
			hadHost = true
		}
	}
	s.mu.Unlock()

	unloadStarted := time.Now()
	resp, err := pc.PluginUnload(reqCtx, pid)
	unloadDurMS := time.Since(unloadStarted).Milliseconds()
	if err == nil {
		if pid == dbmanager.PluginID || pid == "*" {
			s.cleanupSiteDatabaseLocal(site.ID)
		}
		if pid == javacontainer.PluginID {
			for _, auxID := range javacontainer.AllInternalPluginIDs {
				_, _ = pc.PluginUnload(reqCtx, auxID)
			}
		}
		if pid == "*" {
			for _, auxID := range dotnetcontainer.AllInternalPluginIDs {
				_, _ = pc.PluginUnload(reqCtx, auxID)
			}
			_, _ = pc.PluginUnload(reqCtx, assets.PluginIDDotNetNativeHelper)
			for _, auxID := range javainspector.AllInternalPluginIDs {
				_, _ = pc.PluginUnload(reqCtx, auxID)
			}
			s.cleanupSiteJavaExecArtifacts(site.ID)
		}
		switch pid {
		case javainspector.PluginID:
			for _, auxID := range javainspector.AllInternalPluginIDs {
				if auxResp, aerr := pc.PluginUnload(reqCtx, auxID); aerr == nil && auxResp != nil {
					resp.Unloaded += auxResp.Unloaded
				}
			}
			resp.Unloaded += s.unloadJavaExecHostLayersAndReclaimIfEmpty(reqCtx, site, keys, pc, hadHost, javainspector.AllInternalPluginIDs)
			s.mu.Lock()
			if cached := s.pluginClients[site.ID]; cached != nil {
				delete(cached.javaPayloads, javainspector.PluginID)
			}
			s.mu.Unlock()
		case assets.PluginIDMemoryDump:
			resp.Unloaded += s.unloadJavaExecHostLayersAndReclaimIfEmpty(reqCtx, site, keys, pc, hadHost, []string{assets.PluginIDMemoryDump})
		case javaexec.SnippetPluginID:
			if hadRunner {
				_, _ = pc.PluginUnload(reqCtx, assets.PluginIDJavaCodeExecSnippetRunner)
			}
			if hadHost {
				_, _ = s.invokeJavaExecHost(reqCtx, site, keys, pc, map[string]any{
					"action":   []byte("layer_unload"),
					"layer_id": []byte(javaexec.RunnerLayerID),
				}, 10000)
			}
			s.cleanupSiteJavaExecArtifacts(site.ID)
		case javaexec.JARPluginID:
			if hadHost {
				_, _ = s.invokeJavaExecHost(reqCtx, site, keys, pc, map[string]any{
					"action":   []byte("layer_unload"),
					"layer_id": []byte(javaexec.JARHostLayerID),
					"force":    []byte("1"),
				}, 10000)
			}
		case javaexec.JNAPluginID:
			if hadHost {
				_, _ = s.invokeJavaExecHost(reqCtx, site, keys, pc, map[string]any{
					"action":   []byte("layer_unload"),
					"layer_id": []byte(javaexec.JNAAdapterLayerID),
					"force":    []byte("1"),
				}, 15000)
			}
		case javaexec.NativeLoaderPluginID:
			if hadHost {
				_, _ = s.invokeJavaExecHost(reqCtx, site, keys, pc, map[string]any{
					"action":   []byte("layer_unload"),
					"layer_id": []byte(javaexec.NativeHelperID),
					"force":    []byte("1"),
				}, 15000)
			}
		case assets.PluginIDBytecodeLoader:
			resp.Unloaded += s.unloadJavaExecHostLayersAndReclaimIfEmpty(reqCtx, site, keys, pc, hadHost, []string{assets.PluginIDBytecodeLoader})
		case assets.PluginIDDotNetNativeLoader:
			if auxResp, aerr := pc.PluginUnload(reqCtx, assets.PluginIDDotNetNativeHelper); aerr == nil && auxResp != nil {
				resp.Unloaded += auxResp.Unloaded
			}
		default:
			if pid != "*" && strings.EqualFold(site.Runtime, "java") && hadHost {
				s.notifyJavaExecConsumerUnloaded(reqCtx, site, keys, pc, pid)
			}
		}
		s.mu.Lock()
		if cached := s.pluginClients[site.ID]; cached != nil {
			switch pid {
			case "*":
				clear(cached.javaPayloads)
				cached.probedJavaContainer = ""
				cached.probedJavaLayers = nil
				clear(cached.dotnetPayloads)
				cached.probedDotNetContainer = ""
				cached.probedDotNetLayers = nil
				cached.codeExecHostID = ""
				clear(cached.stagedHostLayers)
				clear(cached.loadedJarBytes)
				clear(cached.loadedJarSHA)
				clear(cached.loadedJarDiskPath)
				clear(cached.loadedJarMeta)
				closeAndClearPendingJarUploadsLocked(cached)
			case javaexec.SnippetPluginID:
				delete(cached.javaPayloads, pid)
				delete(cached.javaPayloads, assets.PluginIDJavaCodeExecSnippetRunner)
				delete(cached.stagedHostLayers, javaexec.RunnerLayerID)
			case javaexec.JARPluginID:
				delete(cached.javaPayloads, pid)
				delete(cached.javaPayloads, javaexec.JARHostLayerID)
				delete(cached.stagedHostLayers, javaexec.JARHostLayerID)
				clear(cached.loadedJarBytes)
				clear(cached.loadedJarSHA)
				clear(cached.loadedJarDiskPath)
				clear(cached.loadedJarMeta)
				closeAndClearPendingJarUploadsLocked(cached)
			case javaexec.JNAPluginID:
				delete(cached.javaPayloads, pid)
				delete(cached.javaPayloads, javaexec.JNAAdapterLayerID)
				delete(cached.stagedHostLayers, javaexec.JNAAdapterLayerID)
			case javaexec.NativeLoaderPluginID:
				delete(cached.javaPayloads, pid)
				delete(cached.javaPayloads, javaexec.NativeHelperID)
				delete(cached.stagedHostLayers, javaexec.NativeHelperID)
			case assets.PluginIDDotNetNativeLoader:
				delete(cached.dotnetPayloads, assets.PluginIDDotNetNativeLoader)
				delete(cached.dotnetPayloads, assets.PluginIDDotNetNativeHelper)
			case assets.PluginIDBytecodeLoader, javainspector.PluginID, assets.PluginIDMemoryDump:
				// Handled above with conditional empty-host reclamation.
			default:
				delete(cached.javaPayloads, pid)
				if pid == javacontainer.PluginID {
					for _, auxID := range javacontainer.AllInternalPluginIDs {
						delete(cached.javaPayloads, auxID)
					}
				}
			}
		}
		s.mu.Unlock()
	}
	if err != nil {
		s.recordPluginActionHistory(site.ID, "unload", pid, "", unloadDurMS, map[string]any{"plugin_id": pid}, nil, err)
		s.logActivityWithDetails(ctx, actor, "plugin.unload", site.ID, pid, "allow", errorCodeOf(err), &store.ActivityDetails{
			Summary:    "Plugin unload failed",
			Params:     map[string]any{"plugin_id": pid},
			TargetPath: pid,
			Result:     errorResultDetails(err),
			HighRisk:   true,
		})
		return nil, err
	}
	s.recordPluginActionHistory(site.ID, "unload", pid, "", unloadDurMS, map[string]any{"plugin_id": pid}, resp, nil)
	s.logActivityWithDetails(ctx, actor, "plugin.unload", site.ID, pid, "allow", "ok", &store.ActivityDetails{
		Summary:    "Unloaded remote plugin",
		Params:     map[string]any{"plugin_id": pid},
		TargetPath: pid,
		Result: map[string]any{
			"unloaded_count": resp.Unloaded,
		},
		HighRisk: true,
	})
	return resp, nil
}

func (s *Service) unloadJavaExecHostLayersAndReclaimIfEmpty(
	reqCtx context.Context,
	site *store.Site,
	keys envelope.DerivedKeys,
	pc session.EndpointSession,
	hadHost bool,
	layerIDs []string,
) int {
	unloadedCount := 0
	var hostEmptyReported bool
	if hadHost {
		for _, lid := range layerIDs {
			luResp, luErr := s.invokeJavaExecHost(reqCtx, site, keys, pc, map[string]any{
				"action":   []byte("layer_unload"),
				"layer_id": []byte(lid),
			}, 10000)
			if luErr == nil && luResp != nil && luResp.OK {
				luMap := ntlvStringMap(luResp.Data)
				if luMap["unloaded"] == "1" {
					unloadedCount++
				}
				hostEmptyReported = luMap["ok"] == "1" &&
					luMap["remaining_layers"] == "0" &&
					luMap["active_jars"] == "0" &&
					luMap["active_uploads"] == "0" &&
					luMap["active_tools"] == "0" &&
					(luMap["active_object_handles"] == "" || luMap["active_object_handles"] == "0")
			} else {
				hostEmptyReported = false
			}
		}
	}
	var unloadEmptyHost bool
	s.mu.Lock()
	if cached := s.pluginClients[site.ID]; cached != nil {
		for _, lid := range layerIDs {
			delete(cached.javaPayloads, lid)
			delete(cached.stagedHostLayers, lid)
		}
		if hostEmptyReported {
			prunePendingJarUploadsLocked(cached, time.Now())
			unloadEmptyHost = len(cached.stagedHostLayers) == 0 &&
				len(cached.loadedJarBytes) == 0 &&
				len(cached.loadedJarSHA) == 0 &&
				len(cached.pendingJarUploads) == 0
		}
	} else if hostEmptyReported {
		unloadEmptyHost = true
	}
	s.mu.Unlock()

	if unloadEmptyHost {
		_, _ = pc.PluginUnload(reqCtx, assets.PluginIDJavaCodeExecHost)
		s.mu.Lock()
		if cached := s.pluginClients[site.ID]; cached != nil {
			delete(cached.javaPayloads, assets.PluginIDJavaCodeExecHost)
			cached.codeExecHostID = ""
			clear(cached.stagedHostLayers)
			clear(cached.loadedJarBytes)
			clear(cached.loadedJarSHA)
			clear(cached.loadedJarDiskPath)
			clear(cached.loadedJarMeta)
			closeAndClearPendingJarUploadsLocked(cached)
		}
		s.mu.Unlock()
	}
	return unloadedCount
}

func execBytecodeParentKind(args map[string]string) string {
	pk := strings.ToLower(strings.TrimSpace(args["parent_kind"]))
	if pk != "" {
		return pk
	}
	rawParent := strings.TrimSpace(args["parent"])
	if rawParent == "" {
		return ""
	}
	if strings.HasPrefix(rawParent, "{") {
		var parsed javaexec.ParentSpec
		if json.Unmarshal([]byte(rawParent), &parsed) == nil {
			return strings.ToLower(strings.TrimSpace(parsed.Kind))
		}
		return ""
	}
	return strings.ToLower(rawParent)
}

func execBytecodeParentJarIDs(args map[string]string) []string {
	var list []string
	if v := strings.TrimSpace(args["parent_jar_ids"]); v != "" {
		list = append(list, v)
	}
	if rawParent := strings.TrimSpace(args["parent"]); strings.HasPrefix(rawParent, "{") {
		var parsed javaexec.ParentSpec
		if json.Unmarshal([]byte(rawParent), &parsed) == nil {
			list = append(list, parsed.EffectiveJarIDs()...)
		}
	}
	return javaexec.SplitJarIDRefs(args["parent_jar_id"], list)
}

func (s *Service) ExecSitePlugin(ctx context.Context, actor Actor, siteID string, in ExecSitePluginInput) (*ExecSitePluginResponse, error) {
	bid := strings.TrimSpace(in.BuiltinID)
	pid := strings.TrimSpace(in.PluginID)
	if bid != "" {
		if privilege.IsInternalPluginID(bid) {
			err := internalPrivilegePluginError()
			s.logActivity(ctx, actor, "plugin.exec", siteID, bid, "deny", err.Code)
			return nil, err
		}
		if javacontainer.IsInternalPluginID(bid) {
			err := fmt.Errorf("%w: internal java.container layer plugin cannot be executed directly", ErrInvalidInput)
			s.logActivity(ctx, actor, "plugin.exec", siteID, bid, "deny", errorCodeOf(err))
			return nil, err
		}
		if dotnetcontainer.IsInternalPluginID(bid) || bid == dotnetcontainer.PluginID {
			err := fmt.Errorf("%w: dotnet.container plugins cannot be executed through the generic plugin API", ErrInvalidInput)
			s.logActivity(ctx, actor, "plugin.exec", siteID, bid, "deny", errorCodeOf(err))
			return nil, err
		}
		if javaexec.IsInternalPluginID(bid) {
			err := &javaexec.Error{Code: "invalid_input", Message: "internal java.code_exec layer plugin cannot be executed directly"}
			s.logActivity(ctx, actor, "plugin.exec", siteID, bid, "deny", errorCodeOf(err))
			return nil, err
		}
		if javainspector.IsInternalPluginID(bid) {
			err := &javainspector.Error{Code: "invalid_input", Message: "internal java.inspector layer plugin cannot be executed directly"}
			s.logActivity(ctx, actor, "plugin.exec", siteID, bid, "deny", errorCodeOf(err))
			return nil, err
		}
		if isInternalDotNetNativePluginID(bid) {
			err := fmt.Errorf("%w: internal dotnet.native_loader plugin cannot be executed directly", ErrInvalidInput)
			s.logActivity(ctx, actor, "plugin.exec", siteID, bid, "deny", errorCodeOf(err))
			return nil, err
		}
		if pid == "" {
			pid = bid
		} else if pid != bid {
			return nil, fmt.Errorf("%w: plugin_id %q must match builtin_id %q", ErrInvalidInput, pid, bid)
		}
	}
	if pid == "" {
		return nil, fmt.Errorf("%w: plugin_id is required", ErrInvalidInput)
	}
	if privilege.IsInternalPluginID(pid) {
		err := internalPrivilegePluginError()
		s.logActivity(ctx, actor, "plugin.exec", siteID, pid, "deny", err.Code)
		return nil, err
	}
	if javacontainer.IsInternalPluginID(pid) {
		err := fmt.Errorf("%w: internal java.container layer plugin cannot be executed directly", ErrInvalidInput)
		s.logActivity(ctx, actor, "plugin.exec", siteID, pid, "deny", errorCodeOf(err))
		return nil, err
	}
	if dotnetcontainer.IsInternalPluginID(pid) || pid == dotnetcontainer.PluginID {
		err := fmt.Errorf("%w: dotnet.container plugins cannot be executed through the generic plugin API", ErrInvalidInput)
		s.logActivity(ctx, actor, "plugin.exec", siteID, pid, "deny", errorCodeOf(err))
		return nil, err
	}
	if javaexec.IsInternalPluginID(pid) {
		err := &javaexec.Error{Code: "invalid_input", Message: "internal java.code_exec layer plugin cannot be executed directly"}
		s.logActivity(ctx, actor, "plugin.exec", siteID, pid, "deny", errorCodeOf(err))
		return nil, err
	}
	if javainspector.IsInternalPluginID(pid) {
		err := &javainspector.Error{Code: "invalid_input", Message: "internal java.inspector layer plugin cannot be executed directly"}
		s.logActivity(ctx, actor, "plugin.exec", siteID, pid, "deny", errorCodeOf(err))
		return nil, err
	}
	if isInternalDotNetNativePluginID(pid) {
		err := fmt.Errorf("%w: internal dotnet.native_loader plugin cannot be executed directly", ErrInvalidInput)
		s.logActivity(ctx, actor, "plugin.exec", siteID, pid, "deny", errorCodeOf(err))
		return nil, err
	}
	if pid == javainspector.PluginID {
		act := strings.ToLower(strings.TrimSpace(in.Args["action"]))
		if act != "" && act != "probe" {
			err := &javainspector.Error{Code: "invalid_input", Message: "generic plugins/exec on java.inspector only allows read-only action 'probe'"}
			s.logActivity(ctx, actor, "plugin.exec", siteID, pid, "deny", errorCodeOf(err))
			return nil, err
		}
	}
	var payload []byte
	rawPayload := strings.TrimSpace(in.PayloadBase64)
	if bid == "" {
		if rawPayload != "" {
			var err error
			payload, err = base64.StdEncoding.DecodeString(rawPayload)
			if err != nil {
				return nil, fmt.Errorf("%w: invalid payload_base64", ErrInvalidInput)
			}
		} else if isKnownBuiltinPlugin(pid) {
			bid = pid
		}
	}
	hasInlinePayload := len(payload) > 0
	effectiveCache := bid != "" || in.Cache || !hasInlinePayload
	pluginVer := strings.TrimSpace(in.PluginVer)
	entry := strings.TrimSpace(in.Entry)
	forceInline := hasInlinePayload && !in.Cache
	timeoutMS := in.TimeoutMS
	if timeoutMS == 0 && (pid == assets.PluginIDBytecodeLoader || pid == assets.PluginIDMemoryDump) {
		if rawTO := strings.TrimSpace(in.Args["timeout_ms"]); rawTO != "" {
			if parsed, perr := strconv.ParseUint(rawTO, 10, 32); perr == nil && parsed > 0 {
				timeoutMS = uint32(parsed)
			}
		}
	}
	if timeoutMS == 0 && (bid != "" || pid == assets.PluginIDBytecodeLoader) {
		timeoutMS = builtinPluginExecDefaultTimeoutMS(pid)
	}
	if timeoutMS == 0 {
		timeoutMS = 10000
	}
	if pid == assets.PluginIDBytecodeLoader && timeoutMS < 100 {
		timeoutMS = 100
	}
	if timeoutMS > maxPluginExecTimeoutMS(pid) {
		timeoutMS = maxPluginExecTimeoutMS(pid)
	}
	trace := newPluginRunTrace()
	trace.add("prepare", "info", "Preparing plugin invocation", map[string]any{
		"plugin_id":     pid,
		"plugin_ver":    pluginVer,
		"arg_keys":      sortedMapKeys(in.Args),
		"payload_bytes": len(payload),
		"timeout_ms":    timeoutMS,
	})
	normalizedArgs, normErr := normalizePluginArgs(pid, in.Args)
	if normErr != nil {
		trace.add("error", "error", "Plugin arguments rejected", map[string]any{
			"error_code":    errorCodeOf(normErr),
			"error_message": normErr.Error(),
		})
		denyParams := map[string]any{
			"plugin_id":     pid,
			"plugin_ver":    pluginVer,
			"arg_keys":      sortedMapKeys(in.Args),
			"payload_bytes": len(payload),
			"cache":         effectiveCache,
			"timeout_ms":    timeoutMS,
			"arg_error":     normErr.Error(),
		}
		if bid != "" {
			denyParams["builtin_id"] = bid
		}
		s.recordPluginActionHistory(siteID, "exec", pid, pluginVer, 0, map[string]any{
			"plugin_id":  pid,
			"plugin_ver": pluginVer,
			"args":       in.Args,
			"run_id":     trace.runID,
			"run_log":    trace.logs(),
		}, nil, normErr)
		s.logActivityWithDetails(ctx, actor, "plugin.exec", siteID, pid, "deny", errorCodeOf(normErr), &store.ActivityDetails{
			Summary:    "Plugin argument validation failed",
			Params:     denyParams,
			TargetPath: pid,
			Result:     errorResultDetails(normErr),
			HighRisk:   true,
		})
		return nil, normErr
	}
	in.Args = normalizedArgs
	recordRejectedExec := func(targetPath, summary string, authScope *store.ActivityAuthScope, extraParams map[string]any, rejErr error) {
		params := map[string]any{
			"builtin_id": bid,
			"plugin_id":  pid,
			"plugin_ver": pluginVer,
			"arg_keys":   sortedMapKeys(in.Args),
			"run_id":     trace.runID,
		}
		maps.Copy(params, extraParams)
		s.recordPluginActionHistory(siteID, "exec", pid, pluginVer, 0, map[string]any{
			"plugin_id":  pid,
			"plugin_ver": pluginVer,
			"builtin_id": bid,
			"args":       in.Args,
			"cache":      effectiveCache,
			"timeout_ms": timeoutMS,
			"run_id":     trace.runID,
			"run_log":    trace.logs(),
		}, nil, rejErr)
		s.logActivityWithDetails(ctx, actor, "plugin.exec", siteID, targetPath, "deny", errorCodeOf(rejErr), &store.ActivityDetails{
			Summary:    summary,
			Params:     params,
			TargetPath: targetPath,
			AuthScope:  authScope,
			Result:     errorResultDetails(rejErr),
			HighRisk:   true,
		})
	}
	if bid != "" {
		if preErr := s.preflightDesktopScreenshotExec(ctx, siteID, bid); preErr != nil {
			trace.add("error", "error", "Plugin execution rejected before target dispatch", map[string]any{
				"builtin_id":    bid,
				"error_code":    errorCodeOf(preErr),
				"error_message": preErr.Error(),
			})
			recordRejectedExec(pid, "Plugin execution unsupported for target", nil, nil, preErr)
			return nil, preErr
		}
	}
	if bid == assets.PluginIDDesktopScreenshot {
		allowedRoots := desktopscreenshot.ParseAllowedRoots(in.Args["allowed_roots"])
		if pathErr := desktopscreenshot.ValidateCaptureAllowedRoots(in.Args["action"], in.Args["output_path"], allowedRoots); pathErr != nil {
			trace.add("error", "error", "Desktop screenshot path rejected before target dispatch", map[string]any{
				"builtin_id":    bid,
				"error_code":    errorCodeOf(pathErr),
				"reason_code":   desktopscreenshot.ReasonCodeOf(pathErr),
				"error_message": pathErr.Error(),
			})
			outputPath := strings.TrimSpace(in.Args["output_path"])
			recordRejectedExec(
				outputPath,
				"Desktop screenshot path rejected by allowed_roots boundary",
				s.buildActivityAuthScope(ctx, actor, siteID, ScopePluginManage, allowedRoots),
				map[string]any{
					"output_path":   outputPath,
					"reason_code":   desktopscreenshot.ReasonCodeOf(pathErr),
					"error_message": pathErr.Error(),
				},
				pathErr,
			)
			return nil, pathErr
		}
	}
	if pid == assets.PluginIDDotNetConfigAudit {
		configPath := strings.TrimSpace(in.Args["config_path"])
		if configPath != "" && strings.TrimSpace(in.Args["allowed_roots"]) != "" {
			allowedRoots := parseCommaNewlineAllowedRoots(in.Args["allowed_roots"])
			if len(allowedRoots) > 0 {
				if pathErr := fsmanager.CheckAllowedRoots(configPath, allowedRoots); pathErr != nil {
					trace.add("error", "error", ".NET config audit config_path rejected before target dispatch", map[string]any{
						"builtin_id":    bid,
						"config_path":   configPath,
						"error_code":    errorCodeOf(pathErr),
						"error_message": pathErr.Error(),
					})
					recordRejectedExec(
						configPath,
						".NET config audit config_path rejected by allowed_roots boundary",
						s.buildActivityAuthScope(ctx, actor, siteID, ScopePluginManage, allowedRoots),
						map[string]any{
							"config_path":   configPath,
							"error_message": pathErr.Error(),
						},
						pathErr,
					)
					return nil, pathErr
				}
			}
		}
	}
	execParams := map[string]any{
		"plugin_id":     pid,
		"plugin_ver":    pluginVer,
		"arg_keys":      sortedMapKeys(in.Args),
		"payload_bytes": len(payload),
		"cache":         effectiveCache,
		"timeout_ms":    timeoutMS,
		"run_id":        trace.runID,
	}
	if bid != "" {
		execParams["builtin_id"] = bid
	}
	timeout := max(s.fileTimeout, time.Duration(timeoutMS)*time.Millisecond+8*time.Second)
	call, err := s.newRemotePluginClient(ctx, siteID, timeout)
	if err != nil {
		trace.add("error", "error", "Failed to initialize remote plugin client", map[string]any{
			"error_code":    errorCodeOf(err),
			"error_message": err.Error(),
		})
		s.recordPluginActionHistory(siteID, "exec", pid, pluginVer, 0, map[string]any{
			"plugin_id":  pid,
			"plugin_ver": pluginVer,
			"args":       in.Args,
			"cache":      effectiveCache,
			"timeout_ms": timeoutMS,
			"run_id":     trace.runID,
			"run_log":    trace.logs(),
		}, nil, err)
		s.logActivityWithDetails(ctx, actor, "plugin.exec", siteID, pid, "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary:    "Plugin execution denied or failed",
			Params:     execParams,
			TargetPath: pid,
			Result:     errorResultDetails(err),
			HighRisk:   true,
		})
		return nil, err
	}
	defer call.cancel()
	reqCtx, site, keys, pc := call.ctx, call.site, call.keys, call.sess

	if bid != "" {
		var variantID string
		payload, entry, pluginVer, variantID, err = s.resolveBuiltinPluginArtifact(reqCtx, site, keys, pc, bid)
		if err != nil {
			if errors.Is(err, assets.ErrUnsupportedRuntime) {
				if bid == assets.PluginIDDesktopScreenshot {
					if targetErr := desktopScreenshotTargetSupportError(site.Runtime, assets.TargetProfile{}); targetErr != nil {
						err = targetErr
					} else {
						err = desktopscreenshot.NewUnsupportedPlatform(site.Runtime, "")
					}
				} else {
					err = fmt.Errorf("%w: builtin %s not supported for runtime %s", ErrInvalidInput, bid, site.Runtime)
				}
			}
			trace.add("error", "error", "Failed to resolve builtin plugin artifact", map[string]any{
				"builtin_id":    bid,
				"runtime":       site.Runtime,
				"error_code":    errorCodeOf(err),
				"error_message": err.Error(),
			})
			s.recordPluginActionHistory(site.ID, "exec", pid, pluginVer, 0, map[string]any{
				"plugin_id":  pid,
				"plugin_ver": pluginVer,
				"builtin_id": bid,
				"args":       in.Args,
				"cache":      effectiveCache,
				"timeout_ms": timeoutMS,
				"run_id":     trace.runID,
				"run_log":    trace.logs(),
			}, nil, err)
			s.logActivityWithDetails(ctx, actor, "plugin.exec", site.ID, pid, "allow", errorCodeOf(err), &store.ActivityDetails{
				Summary:    "Plugin execution failed to resolve builtin artifact",
				Params:     execParams,
				TargetPath: pid,
				Result:     errorResultDetails(err),
				HighRisk:   true,
			})
			return nil, err
		}
		execParams["plugin_ver"] = pluginVer
		execParams["payload_bytes"] = len(payload)
		if variantID != "" {
			execParams["variant"] = variantID
		}
		effectiveCache = true
		forceInline = false
		if bid == javainspector.PluginID {
			effectiveCache = false
			forceInline = true
		}
		trace.add("artifact", "info", "Plugin artifact ready", map[string]any{
			"plugin_id":     pid,
			"plugin_ver":    pluginVer,
			"variant":       variantID,
			"payload_bytes": len(payload),
			"builtin_id":    bid,
		})
	}

	nonBodyInlineForced := false
	if bid == assets.PluginIDDesktopScreenshot &&
		strings.EqualFold(strings.TrimSpace(in.Args["action"]), "capture") &&
		isNonBodyResponseCarrier(effectiveSiteTrafficProfile(site)) {
		in.Args = maps.Clone(in.Args)
		in.Args["inline"] = "0"
		nonBodyInlineForced = true
		trace.add("carrier", "info", "Non-body response carrier forces inline capture off", map[string]any{
			"response_carrier": effectiveSiteTrafficProfile(site).Response.Carrier.Type,
			"inline":           "0",
		})
	}

	args := make(map[string]any, len(in.Args))
	for k, v := range in.Args {
		if strings.TrimSpace(k) != "" {
			args[k] = []byte(v)
		}
	}

	execReqRecord := map[string]any{
		"plugin_id":  pid,
		"plugin_ver": pluginVer,
		"args":       in.Args,
		"cache":      effectiveCache,
		"timeout_ms": timeoutMS,
		"run_id":     trace.runID,
	}
	if bid != "" {
		execReqRecord["builtin_id"] = bid
	}
	trace.add("dispatch", "info", "Sending plugin_exec request to target", map[string]any{
		"plugin_id":  pid,
		"plugin_ver": pluginVer,
		"runtime":    site.Runtime,
		"timeout_ms": timeoutMS,
		"cache":      effectiveCache,
		"arguments":  in.Args,
	})
	var stagedUploadID string
	stagedOnHost := false
	bytecodeParentKind := ""
	if pid == assets.PluginIDBytecodeLoader {
		bytecodeParentKind = execBytecodeParentKind(in.Args)
	}
	parentNeedsHost := pid == assets.PluginIDBytecodeLoader && (bytecodeParentKind == "jar" || bytecodeParentKind == "jars" || bytecodeParentKind == "loader")
	kh := hex.EncodeToString(keys.Magic[:])
	s.mu.Lock()
	curClient := s.pluginClients[site.ID]
	hostResident := curClient != nil && curClient.keyHash == kh && curClient.ep == site.Endpoint && curClient.codeExecHostID != ""
	s.mu.Unlock()
	bytecodeOnHost := parentNeedsHost || (bid == assets.PluginIDBytecodeLoader && !hasInlinePayload && strings.EqualFold(site.Runtime, "java") && hostResident)
	memDumpOnHost := bid == assets.PluginIDMemoryDump && !hasInlinePayload && strings.EqualFold(site.Runtime, "java")
	rpcTimeoutMS := timeoutMS
	var bytecodeAuthScope *store.ActivityAuthScope
	if pid == assets.PluginIDBytecodeLoader {
		rpcTimeoutMS = timeoutMS + 4000
		bytecodeAuthScope = s.buildActivityAuthScope(ctx, actor, site.ID, ScopePluginManage, nil)
		allowedRoots := allowedRootsFromScope(bytecodeAuthScope)
		if len(allowedRoots) > 0 {
			args["allowed_roots"] = []byte(strings.Join(allowedRoots, "\n"))
		}
		actionVal := strings.ToLower(strings.TrimSpace(in.Args["action"]))
		if actionVal == "" || actionVal == "exec" || actionVal == "invoke" || actionVal == "run" {
			args["timeout_ms"] = []byte(strconv.FormatUint(uint64(timeoutMS), 10))
			jarIDs := execBytecodeParentJarIDs(in.Args)
			if bytecodeParentKind == "jar" || bytecodeParentKind == "jars" || (bytecodeParentKind == "" && len(jarIDs) > 0 && len(allowedRoots) > 0) {
				if args["parent_kind"] == nil && bytecodeParentKind != "" {
					args["parent_kind"] = []byte(bytecodeParentKind)
				}
				if len(jarIDs) > 0 {
					args["parent_jar_id"] = []byte(strings.Join(jarIDs, ","))
					shas := make([]string, len(jarIDs))
					hasSHA := false
					for i, jid := range jarIDs {
						if len(allowedRoots) > 0 {
							if cerr := s.checkCachedDiskJarAllowedRoots(site.ID, jid, allowedRoots); cerr != nil {
								trace.add("error", "error", "Bytecode parent JAR outside allowed_roots", map[string]any{
									"jar_id":        jid,
									"error_code":    errorCodeOf(cerr),
									"error_message": cerr.Error(),
								})
								recordRejectedExec(jid, "Java bytecode parent JAR outside allowed_roots", bytecodeAuthScope, map[string]any{"parent_jar_id": jid}, cerr)
								s.recordMirroredBytecodeExecHistory(site.ID, actor, pluginVer, trace.runID, in.Args, nil, cerr)
								return nil, cerr
							}
						}
						expectedSHA := s.lookupLoadedJarSHA(site.ID, jid)
						if len(allowedRoots) > 0 && (expectedSHA == "" || !s.isKnownAllowedJarHandle(site.ID, jid, allowedRoots)) {
							hostSHA, herr := s.lookupParentJarSHAFromHost(reqCtx, site, keys, pc, jid, allowedRoots)
							if herr != nil {
								code := errorCodeOf(herr)
								trace.add("error", "error", "Bytecode parent JAR validation failed", map[string]any{
									"jar_id":        jid,
									"error_code":    code,
									"error_message": herr.Error(),
								})
								if code == "path_not_allowed" {
									recordRejectedExec(jid, "Java bytecode parent JAR outside allowed_roots", bytecodeAuthScope, map[string]any{"parent_jar_id": jid}, herr)
								} else {
									execReqRecord["run_log"] = trace.logs()
									s.recordPluginActionHistory(site.ID, "exec", pid, pluginVer, 0, execReqRecord, nil, herr)
									s.logActivityWithDetails(ctx, actor, "plugin.exec", site.ID, jid, "allow", code, &store.ActivityDetails{
										Summary:    "Java bytecode parent JAR validation failed",
										Params:     execParams,
										TargetPath: jid,
										AuthScope:  bytecodeAuthScope,
										Result:     errorResultDetails(herr),
										HighRisk:   true,
									})
								}
								s.recordMirroredBytecodeExecHistory(site.ID, actor, pluginVer, trace.runID, in.Args, nil, herr)
								return nil, herr
							}
							if hostSHA != "" {
								expectedSHA = hostSHA
							}
						}
						if expectedSHA != "" {
							shas[i] = expectedSHA
							hasSHA = true
						}
					}
					if args["expected_parent_jar_sha256"] == nil && hasSHA {
						args["expected_parent_jar_sha256"] = []byte(strings.Join(shas, ","))
					}
				}
			}
			rawB64 := strings.TrimSpace(in.Args["class_bytes_b64"])
			rawHex := strings.TrimSpace(in.Args["class_bytes_hex"])
			if rawB64 != "" || rawHex != "" {
				if decoded, _, decErr := javaexec.DecodeClassBytes(rawB64, rawHex, javaexec.MaxBytecodeTotalBytes); decErr == nil && len(decoded) > javaexec.MaxBytecodeInlineBytes {
					var uid string
					var upErr error
					if bytecodeOnHost {
						uid, upErr = s.uploadChunkedBytecodeHostLayer(reqCtx, site, keys, pc, pluginVer, decoded, timeoutMS)
					} else {
						uid, upErr = s.uploadChunkedBytecode(reqCtx, pc, pluginVer, payload, entry, forceInline, decoded, timeoutMS)
					}
					if upErr != nil {
						trace.add("error", "error", "Chunked bytecode upload failed", map[string]any{
							"error_code":    errorCodeOf(upErr),
							"error_message": upErr.Error(),
						})
						execReqRecord["run_log"] = trace.logs()
						s.recordPluginActionHistory(site.ID, "exec", pid, pluginVer, 0, execReqRecord, nil, upErr)
						s.recordMirroredBytecodeExecHistory(site.ID, actor, pluginVer, trace.runID, in.Args, nil, upErr)
						s.logActivityWithDetails(ctx, actor, "plugin.exec", site.ID, pid, "allow", errorCodeOf(upErr), &store.ActivityDetails{
							Summary:    "Plugin execution failed during chunked bytecode upload",
							Params:     execParams,
							TargetPath: pid,
							Result:     errorResultDetails(upErr),
							HighRisk:   true,
						})
						return nil, upErr
					}
					stagedUploadID = uid
					stagedOnHost = bytecodeOnHost
					delete(args, "class_bytes_b64")
					delete(args, "class_bytes_hex")
					args["upload_id"] = []byte(uid)
					trace.add("artifact", "info", "Staged large bytecode via chunked assembly", map[string]any{
						"upload_id":   uid,
						"total_bytes": len(decoded),
						"chunk_bytes": javaexec.BytecodeChunkBytes,
					})
				}
			}
		}
	}
	execStarted := time.Now()
	var resp *session.PluginExecResponse
	switch {
	case bytecodeOnHost:
		resp, err = s.invokeJavaExecHostLayer(reqCtx, site, keys, pc, assets.PluginIDBytecodeLoader, pluginVer, args, rpcTimeoutMS)
	case memDumpOnHost:
		resp, err = s.invokeJavaExecHostLayer(reqCtx, site, keys, pc, assets.PluginIDMemoryDump, pluginVer, args, rpcTimeoutMS)
	default:
		resp, err = pc.InvokePlugin(reqCtx, session.PluginExecRequest{
			PluginID:    pid,
			PluginVer:   pluginVer,
			Payload:     payload,
			ForceInline: forceInline,
			Entry:       entry,
			Args:        args,
			TimeoutMS:   rpcTimeoutMS,
		})
	}
	execWallMS := time.Since(execStarted).Milliseconds()
	if err != nil {
		if stagedUploadID != "" {
			if stagedOnHost {
				s.abortChunkedBytecodeHostLayer(reqCtx, site, keys, pc, pluginVer, stagedUploadID)
			} else {
				s.abortChunkedBytecode(reqCtx, pc, pluginVer, payload, entry, forceInline, stagedUploadID)
			}
		}
		trace.add("response", "error", "Target request failed", map[string]any{
			"error_code":    errorCodeOf(err),
			"error_message": err.Error(),
			"duration_ms":   execWallMS,
		})
		trace.add("error", "error", "Plugin execution failed", map[string]any{
			"error_code":    errorCodeOf(err),
			"error_message": err.Error(),
		})
		execReqRecord["run_log"] = trace.logs()
		s.recordPluginActionHistory(site.ID, "exec", pid, pluginVer, execWallMS, execReqRecord, nil, err)
		if pid == assets.PluginIDBytecodeLoader {
			s.recordMirroredBytecodeExecHistory(site.ID, actor, pluginVer, trace.runID, in.Args, nil, err)
		}
		s.logActivityWithDetails(ctx, actor, "plugin.exec", site.ID, pid, "allow", errorCodeOf(err), &store.ActivityDetails{
			Summary:    "Plugin execution failed",
			Params:     execParams,
			TargetPath: pid,
			Result:     errorResultDetails(err),
			HighRisk:   true,
		})
		return nil, err
	}

	if !resp.OK {
		err = &session.PluginError{Code: resp.ErrorCode, Detail: resp.ErrorMessage, Runtime: resp.Runtime}
		trace.add("response", "error", "Target returned a plugin error", map[string]any{
			"runtime":       resp.Runtime,
			"error_code":    resp.ErrorCode,
			"error_message": resp.ErrorMessage,
			"duration_ms":   resp.DurationMS,
			"cache_hit":     resp.CacheHit,
		})
		trace.add("error", "error", "Plugin execution failed", map[string]any{
			"error_code":    resp.ErrorCode,
			"error_message": resp.ErrorMessage,
		})
		execReqRecord["run_log"] = trace.logs()
		s.recordPluginActionHistory(site.ID, "exec", pid, pluginVer, resp.DurationMS, execReqRecord, nil, err)
		if pid == assets.PluginIDBytecodeLoader {
			s.recordMirroredBytecodeExecHistory(site.ID, actor, pluginVer, trace.runID, in.Args, nil, err)
		}
		s.logActivityWithDetails(ctx, actor, "plugin.exec", site.ID, pid, "allow", errorCodeOf(err), &store.ActivityDetails{Summary: "Plugin execution failed", Params: execParams, TargetPath: pid, Result: errorResultDetails(err), HighRisk: true})
		return nil, err
	}
	outMap := make(map[string]string, len(resp.Data))
	gzipDecompressed := false
	if strings.TrimSpace(ntlv.ScalarString(resp.Data["z"])) == "g" {
		if rawD, ok := resp.Data["d"].([]byte); ok && len(rawD) > 0 {
			if unpacked, derr := javainspector.DecompressGzipJSON(rawD); derr == nil {
				outMap["d"] = string(unpacked)
				outMap["z"] = "raw"
				gzipDecompressed = true
			}
		}
	}
	for key, value := range resp.Data {
		if gzipDecompressed && (key == "d" || key == "z") {
			continue
		}
		outMap[key] = ntlv.ScalarString(value)
		switch value.(type) {
		case map[string]any, []any:
			raw, marshalErr := json.Marshal(value)
			if marshalErr != nil {
				return nil, marshalErr
			}
			outMap[key] = string(raw)
		}
	}
	if nonBodyInlineForced && outMap["ok"] == "1" {
		outMap["inline_included"] = "0"
		outMap["inline_skipped_reason"] = "non_body_response_carrier"
		delete(outMap, "image_base64")
	}
	if pid == assets.PluginIDBytecodeLoader && outMap["ok"] == "0" && outMap["error_code"] == "path_not_allowed" {
		pErr := &javaexec.Error{
			Code:    "path_not_allowed",
			Message: firstNonEmpty(outMap["error_message"], "path outside allowed_roots"),
		}
		trace.add("response", "error", "Bytecode execution denied outside allowed_roots", map[string]any{
			"error_code":    "path_not_allowed",
			"error_message": pErr.Message,
		})
		recordRejectedExec(pid, "Java bytecode execution denied outside allowed_roots", bytecodeAuthScope, nil, pErr)
		s.recordMirroredBytecodeExecHistory(site.ID, actor, pluginVer, trace.runID, in.Args, nil, pErr)
		return nil, pErr
	}
	effectivePluginID := resp.PluginID
	effectivePluginVer := resp.PluginVer
	effectiveCacheHit := resp.CacheHit
	if bytecodeOnHost || memDumpOnHost {
		effectivePluginID = pid
		if pluginVer != "" {
			effectivePluginVer = pluginVer
		}
		effectiveCacheHit = strings.TrimSpace(ntlv.ScalarString(resp.Data["layer_cache_hit"])) == "1" || resp.CacheHit
	}
	responseLog := map[string]any{
		"runtime":     resp.Runtime,
		"cache_hit":   effectiveCacheHit,
		"duration_ms": resp.DurationMS,
		"result_keys": sortedMapKeys(outMap),
	}
	if bid == assets.PluginIDDesktopScreenshot && outMap["image_base64"] != "" {
		// Avoid duplicating large inline PNG Base64 inside logs; the verbatim image_base64 remains in Result.
		logResult := make(map[string]string, len(outMap)-1)
		for k, v := range outMap {
			if k == "image_base64" {
				continue
			}
			logResult[k] = v
		}
		responseLog["result"] = logResult
	} else {
		responseLog["result"] = outMap
	}
	trace.add("response", "success", "Received response from target", responseLog)
	trace.add("complete", "success", "Plugin invocation completed", map[string]any{
		"duration_ms": resp.DurationMS,
	})
	execOut := &ExecSitePluginResponse{
		Runtime:    resp.Runtime,
		PluginID:   effectivePluginID,
		PluginVer:  effectivePluginVer,
		CacheHit:   effectiveCacheHit,
		DurationMS: resp.DurationMS,
		Result:     outMap,
		RunID:      trace.runID,
		Status:     "success",
		StartedAt:  trace.startedAtText(),
		FinishedAt: trace.finishedAtText(),
		Logs:       trace.logs(),
	}
	s.recordPluginActionHistory(site.ID, "exec", effectivePluginID, effectivePluginVer, resp.DurationMS, execReqRecord, execOut, nil)
	if pid == assets.PluginIDBytecodeLoader {
		s.recordMirroredBytecodeExecHistory(site.ID, actor, effectivePluginVer, trace.runID, in.Args, execOut, nil)
	}
	s.logActivityWithDetails(ctx, actor, "plugin.exec", site.ID, pid, "allow", "ok", &store.ActivityDetails{
		Summary:    "Executed remote plugin",
		Params:     execParams,
		TargetPath: pid,
		Result: map[string]any{
			"plugin_id":   effectivePluginID,
			"plugin_ver":  effectivePluginVer,
			"cache_hit":   effectiveCacheHit,
			"duration_ms": resp.DurationMS,
			"result_keys": sortedMapKeys(outMap),
		},
		HighRisk: true,
	})
	return execOut, nil
}

// maxAdvancedPluginExecTimeoutMS raises the generic plugin execution ceiling so
// long-running toolkit actions such as a Java heap dump can be requested. Each
// legacy plugin still applies its own smaller validation limits.
const maxAdvancedPluginExecTimeoutMS uint32 = 180000

func maxPluginExecTimeoutMS(pluginID string) uint32 {
	if pluginID == assets.PluginIDMemoryDump {
		return javainspector.MaxHeapDumpTimeoutMS
	}
	return maxAdvancedPluginExecTimeoutMS
}

// builtinPluginExecDefaultTimeoutMS returns a generous per-plugin timeout for
// toolkit calls that may legitimately take longer than the generic 10s default.
func builtinPluginExecDefaultTimeoutMS(pluginID string) uint32 {
	switch pluginID {
	case assets.PluginIDHTTPDownload:
		return 30000
	case assets.PluginIDArchivePack:
		return 60000
	case assets.PluginIDDesktopScreenshot:
		return 60000
	case assets.PluginIDMemoryDump:
		return 180000
	case assets.PluginIDBytecodeLoader:
		return 30000
	case assets.PluginIDShiroKey:
		return 15000
	case assets.PluginIDDotNetConfigAudit:
		return 30000
	case recon.PluginID:
		return 30000
	default:
		return 0
	}
}

// ExecBuiltinPlugin stages a builtin plugin if needed and executes it with
// caller-supplied plugin arguments. It is the shared control-plane entry used
// by the advanced target toolkit MCP tool.
func (s *Service) ExecBuiltinPlugin(ctx context.Context, actor Actor, siteID, pluginID string, args map[string]string, timeoutMS uint32) (*ExecSitePluginResponse, error) {
	pid := strings.TrimSpace(pluginID)
	if pid == "" {
		return nil, fmt.Errorf("%w: plugin_id is required", ErrInvalidInput)
	}
	ver, err := builtinPluginVersion(pid)
	if err != nil {
		return nil, err
	}
	skipStandaloneLoad := pid == assets.PluginIDMemoryDump
	if pid == assets.PluginIDBytecodeLoader {
		pk := execBytecodeParentKind(args)
		if pk == "jar" || pk == "jars" || pk == "loader" {
			skipStandaloneLoad = true
		} else {
			s.mu.Lock()
			if cur := s.pluginClients[siteID]; cur != nil && cur.codeExecHostID != "" {
				skipStandaloneLoad = true
			}
			s.mu.Unlock()
		}
	}
	if !skipStandaloneLoad {
		if _, err := s.LoadSitePlugin(ctx, actor, siteID, LoadSitePluginInput{BuiltinID: pid}); err != nil {
			if se, ok := errors.AsType[*session.SessionError](err); !ok || se.Code != session.ErrCodeCacheUnsupported {
				return nil, err
			}
		}
	}
	if timeoutMS == 0 {
		timeoutMS = builtinPluginExecDefaultTimeoutMS(pid)
	}
	return s.ExecSitePlugin(ctx, actor, siteID, ExecSitePluginInput{
		BuiltinID: pid,
		PluginID:  pid,
		PluginVer: ver,
		Cache:     true,
		Args:      args,
		TimeoutMS: timeoutMS,
	})
}

// ==================== Platform MCP Key & Site Plugin Authorization ====================

type IssuedMCPKey struct {
	Key   store.MCPConfig `json:"key"`
	Token string          `json:"token"`
}

type MCPSitePermissionInput struct {
	Scopes         []string `json:"scopes"`
	AllowedRoots   []string `json:"allowed_roots"`
	ExpiresAt      *string  `json:"expires_at,omitempty"`
	ClearExpiresAt bool     `json:"clear_expires_at,omitempty"`
}

func normalizeExpiresAt(raw *string) (*string, error) {
	if raw == nil {
		return nil, nil
	}
	s := strings.TrimSpace(*raw)
	if s == "" {
		return nil, nil
	}
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return nil, fmt.Errorf("%w: expires_at must be valid RFC3339 timestamp", ErrInvalidInput)
	}
	norm := t.UTC().Format(time.RFC3339)
	return &norm, nil
}

func (s *Service) GetMCPConfig(ctx context.Context) (*store.MCPConfig, error) {
	return s.store.GetMCPConfig(ctx)
}

// RotateMCPKey generates the single platform MCP Bearer token (or rotates it if already configured).
// The plaintext token is returned once and only its SHA-256 hash is persisted in SQLite.
func (s *Service) RotateMCPKey(ctx context.Context) (*IssuedMCPKey, error) {
	cur, err := s.store.GetMCPConfig(ctx)
	if err != nil {
		return nil, err
	}
	token := "noone_" + randomHex(32)
	now := nowRFC3339()
	action := "mcp_key.generate"
	cfg := store.MCPConfig{
		Configured: true,
		Token:      token,
		TokenHash:  sha256Hex(token),
		Status:     "active",
		CreatedAt:  now,
	}
	if cur.Configured {
		action = "mcp_key.rotate"
		cfg.CreatedAt = cur.CreatedAt
		cfg.RotatedAt = &now
		cfg.LastUsedAt = cur.LastUsedAt
	}
	if err := s.store.UpsertMCPConfig(ctx, cfg); err != nil {
		return nil, err
	}
	updated, err := s.store.GetMCPConfig(ctx)
	if err != nil {
		return nil, err
	}
	hashPrefix := cfg.TokenHash
	if len(hashPrefix) > 12 {
		hashPrefix = hashPrefix[:12]
	}
	s.logActivityWithDetails(ctx, AdminActor(), action, "", "", "allow", "ok", &store.ActivityDetails{
		Summary: "Issued platform MCP Bearer token",
		Params: map[string]any{
			"previous_configured": cur.Configured,
			"status":              cfg.Status,
		},
		AuthScope: &store.ActivityAuthScope{
			RequiredScope: "admin:mcp_key",
		},
		Result: map[string]any{
			"token_hash_prefix": hashPrefix,
			"status":            updated.Status,
		},
		HighRisk: true,
	})
	return &IssuedMCPKey{Key: *updated, Token: token}, nil
}

func (s *Service) SetMCPKeyStatus(ctx context.Context, status string) (*store.MCPConfig, error) {
	if status != "active" && status != "disabled" {
		return nil, fmt.Errorf("%w: invalid mcp key status %q", ErrInvalidInput, status)
	}
	if err := s.store.SetMCPConfigStatus(ctx, status); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil, ErrMCPKeyNotConfigured
		}
		return nil, err
	}
	cfg, err := s.store.GetMCPConfig(ctx)
	if err != nil {
		return nil, err
	}
	action := "mcp_key.enable"
	if status == "disabled" {
		action = "mcp_key.disable"
	}
	s.logActivityWithDetails(ctx, AdminActor(), action, "", "", "allow", "ok", &store.ActivityDetails{
		Summary: "Updated platform MCP key status",
		Params: map[string]any{
			"target_status": status,
		},
		AuthScope: &store.ActivityAuthScope{
			RequiredScope: "admin:mcp_key",
		},
		Result: map[string]any{
			"status": cfg.Status,
		},
		HighRisk: true,
	})
	return cfg, nil
}

func (s *Service) AuthenticateMCPToken(ctx context.Context, token string) (*store.MCPConfig, error) {
	token = strings.TrimSpace(token)
	if token == "" {
		return nil, errors.New("missing bearer token")
	}
	cfg, err := s.store.GetMCPConfig(ctx)
	if err != nil {
		return nil, errors.New("failed to verify bearer token")
	}
	if !cfg.Configured || (cfg.Token == "" && cfg.TokenHash == "") {
		return nil, errors.New("platform mcp key not configured")
	}
	if cfg.Status != "active" {
		return nil, errors.New("platform mcp key is disabled")
	}
	var matched bool
	if cfg.Token != "" {
		matched = subtle.ConstantTimeCompare([]byte(token), []byte(cfg.Token)) == 1
	} else {
		gotHash := sha256Hex(token)
		matched = subtle.ConstantTimeCompare([]byte(gotHash), []byte(cfg.TokenHash)) == 1
	}
	if !matched {
		return nil, errors.New("invalid bearer token")
	}
	_ = s.store.TouchMCPConfigLastUsed(ctx)
	return cfg, nil
}

func (s *Service) ListMCPSitePermissions(ctx context.Context) ([]store.MCPSitePermission, error) {
	return s.store.ListMCPSitePermissions(ctx)
}

func (s *Service) SetMCPSitePermission(ctx context.Context, siteID string, in MCPSitePermissionInput) (*store.MCPSitePermission, error) {
	if _, err := s.store.GetSite(ctx, siteID); err != nil {
		return nil, err
	}
	scopes := validatePluginScopes(in.Scopes)
	roots := normalizeAllowedRoots(in.AllowedRoots)

	var exp *string
	if !in.ClearExpiresAt {
		if in.ExpiresAt != nil {
			var err error
			exp, err = normalizeExpiresAt(in.ExpiresAt)
			if err != nil {
				return nil, err
			}
		} else if existing, err := s.store.GetMCPSitePermission(ctx, siteID); err == nil {
			exp = existing.ExpiresAt
		}
	}

	if len(scopes) == 0 && len(roots) == 0 && exp == nil {
		if err := s.store.DeleteMCPSitePermission(ctx, siteID); err != nil {
			return nil, err
		}
		s.logActivityWithDetails(ctx, AdminActor(), "mcp_site_perm.revoke", siteID, "", "allow", "ok", &store.ActivityDetails{
			Summary: "Cleared MCP plugin permissions for site",
			Params: map[string]any{
				"clear_expires_at": in.ClearExpiresAt,
			},
			AuthScope: &store.ActivityAuthScope{
				RequiredScope: "admin:mcp_perm",
				Scopes:        []string{},
				AllowedRoots:  []string{},
			},
			Result: map[string]any{
				"revoked": true,
			},
			HighRisk: true,
		})
		return &store.MCPSitePermission{
			SiteID:       siteID,
			Scopes:       []string{},
			AllowedRoots: []string{},
		}, nil
	}

	perm := store.MCPSitePermission{
		SiteID:       siteID,
		Scopes:       scopes,
		AllowedRoots: roots,
		ExpiresAt:    exp,
		UpdatedAt:    nowRFC3339(),
	}
	if err := s.store.UpsertMCPSitePermission(ctx, perm); err != nil {
		return nil, err
	}
	permScope := &store.ActivityAuthScope{
		RequiredScope: "admin:mcp_perm",
		Scopes:        scopes,
		AllowedRoots:  roots,
	}
	if exp != nil {
		permScope.ExpiresAt = *exp
	}
	s.logActivityWithDetails(ctx, AdminActor(), "mcp_site_perm.update", siteID, "", "allow", "ok", &store.ActivityDetails{
		Summary: "Updated MCP site plugin authorization",
		Params: map[string]any{
			"scopes":           scopes,
			"allowed_roots":    roots,
			"clear_expires_at": in.ClearExpiresAt,
		},
		AuthScope: permScope,
		Result: map[string]any{
			"updated": true,
		},
		HighRisk: true,
	})
	return &perm, nil
}

func (s *Service) RevokeMCPSitePermission(ctx context.Context, siteID string) error {
	if _, err := s.store.GetSite(ctx, siteID); err != nil {
		return err
	}
	if err := s.store.DeleteMCPSitePermission(ctx, siteID); err != nil {
		return err
	}
	s.logActivityWithDetails(ctx, AdminActor(), "mcp_site_perm.revoke", siteID, "", "allow", "ok", &store.ActivityDetails{
		Summary: "Revoked MCP site plugin authorization",
		AuthScope: &store.ActivityAuthScope{
			RequiredScope: "admin:mcp_perm",
			Scopes:        []string{},
			AllowedRoots:  []string{},
		},
		Result: map[string]any{
			"revoked": true,
		},
		HighRisk: true,
	})
	return nil
}

// IsMCPSitePermissionExpired reports whether a site's plugin permission has expired (or has a malformed expiry).
func IsMCPSitePermissionExpired(perm *store.MCPSitePermission, now time.Time) bool {
	if perm == nil || perm.ExpiresAt == nil || strings.TrimSpace(*perm.ExpiresAt) == "" {
		return false
	}
	exp, err := time.Parse(time.RFC3339, strings.TrimSpace(*perm.ExpiresAt))
	if err != nil {
		// Fail closed on malformed expiry timestamp
		return true
	}
	return now.UTC().After(exp)
}

// AuthorizeMCPPlugin checks whether the target site has an active, non-expired grant for requiredScope
// and returns the site's configured allowed_roots.
func (s *Service) AuthorizeMCPPlugin(ctx context.Context, siteID, requiredScope string) ([]string, error) {
	site, err := s.store.GetSite(ctx, siteID)
	if err != nil {
		return nil, ErrAccessDenied
	}
	if site.ArchivedAt != nil {
		return nil, ErrSiteArchived
	}
	if site.LifecycleStatus == "revoked" {
		return nil, ErrSiteRevoked
	}
	perm, err := s.store.GetMCPSitePermission(ctx, siteID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil, ErrPluginNotAuthorized
		}
		return nil, err
	}
	if IsMCPSitePermissionExpired(perm, time.Now().UTC()) {
		return nil, ErrPluginAuthExpired
	}
	if slices.Contains(perm.Scopes, requiredScope) {
		if proxySiteID := strings.TrimSpace(site.ProxySiteID); proxySiteID != "" {
			if chainErr := s.VerifyMCPProxyChainPermission(ctx, proxySiteID); chainErr != nil {
				return nil, chainErr
			}
		}
		return perm.AllowedRoots, nil
	}
	return nil, ErrPluginNotAuthorized
}

// EffectiveSitePluginPermission returns active scopes & roots for a site (empty if ungranted or expired).
func (s *Service) EffectiveSitePluginPermission(ctx context.Context, siteID string) (scopes, roots []string, expiresAt *string, expired bool) {
	perm, err := s.store.GetMCPSitePermission(ctx, siteID)
	if err != nil || perm == nil {
		return []string{}, []string{}, nil, false
	}
	if IsMCPSitePermissionExpired(perm, time.Now().UTC()) {
		return []string{}, []string{}, perm.ExpiresAt, true
	}
	return perm.Scopes, perm.AllowedRoots, perm.ExpiresAt, false
}

// ==================== Local Data & Activity ====================

func (s *Service) ExportDatabase(ctx context.Context, destPath string) (string, error) {
	if strings.TrimSpace(destPath) == "" {
		destPath = filepath.Join(s.workspaceDir, "exports", fmt.Sprintf("noone-export-%s.db", time.Now().UTC().Format("20060102-150405")))
	}
	cleanDest := sanitizePath(destPath)
	if err := s.store.VacuumInto(ctx, destPath); err != nil {
		s.logActivityWithDetails(ctx, AdminActor(), "workspace.export_db", "", cleanDest, "allow", "error", &store.ActivityDetails{
			Summary:    "Failed to export SQLite workspace snapshot",
			Params:     map[string]any{"dest_path": cleanDest},
			TargetPath: cleanDest,
			Result:     errorResultDetails(err),
		})
		return "", err
	}
	res := map[string]any{"path": cleanDest}
	if st, err := os.Stat(destPath); err == nil {
		res["size_bytes"] = st.Size()
	}
	s.logActivityWithDetails(ctx, AdminActor(), "workspace.export_db", "", cleanDest, "allow", "ok", &store.ActivityDetails{
		Summary:    "Exported SQLite workspace snapshot via VACUUM INTO",
		Params:     map[string]any{"dest_path": cleanDest},
		TargetPath: cleanDest,
		Result:     res,
	})
	return destPath, nil
}

func (s *Service) ListActivityFiltered(ctx context.Context, f store.ActivityFilter) ([]store.ActivityEntry, error) {
	return s.store.ListActivityFiltered(ctx, f)
}

func (s *Service) CountActivityFiltered(ctx context.Context, f store.ActivityFilter) (int, error) {
	return s.store.CountActivityFiltered(ctx, f)
}

func (s *Service) GetSiteSnapshotStat(ctx context.Context, siteID string) (store.SiteSnapshotStat, error) {
	return s.store.GetSiteSnapshotStat(ctx, siteID)
}

func (s *Service) LogMCPDenied(ctx context.Context, clientID, reqID, action, siteID, path, code string) {
	s.logActivity(ctx, Actor{Type: "mcp", ClientID: clientID, RequestID: ensureReqID(reqID)}, action, siteID, sanitizePath(path), "deny", code)
}

func (s *Service) LogActivity(ctx context.Context, actor Actor, action, siteID, resultCode string) {
	s.logActivity(ctx, actor, action, siteID, "", "allow", resultCode)
}

func detachedContext(ctx context.Context) context.Context {
	if ctx == nil {
		return context.Background()
	}
	return context.WithoutCancel(ctx)
}

func (s *Service) logActivity(ctx context.Context, actor Actor, action, siteID, targetPath, decision, resultCode string) {
	actType := actor.Type
	if actType != "mcp" {
		actType = "admin"
	}
	_ = s.store.AppendActivity(detachedContext(ctx), store.ActivityEntry{
		ID:           newID("act"),
		CreatedAt:    nowRFC3339(),
		ActorType:    actType,
		ClientID:     actor.ClientID,
		RequestID:    ensureReqID(actor.RequestID),
		Action:       action,
		TargetSiteID: siteID,
		TargetPath:   targetPath,
		Decision:     decision,
		ResultCode:   resultCode,
	})
}

// ==================== Helpers ====================

func validatePluginScopes(in []string) []string {
	valid := make(map[string]bool, len(AllMCPPluginScopes()))
	for _, s := range AllMCPPluginScopes() {
		valid[s] = true
	}
	seen := map[string]bool{}
	out := []string{}
	for _, s := range in {
		if valid[s] && !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}

func normalizeAllowedRoots(in []string) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, r := range in {
		r = strings.TrimSpace(r)
		if r != "" && !seen[r] {
			seen[r] = true
			out = append(out, r)
		}
	}
	return out
}

func errorCodeOf(err error) string {
	if err == nil {
		return "ok"
	}
	if errors.Is(err, context.Canceled) {
		return "canceled"
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "timeout"
	}
	if te, ok := errors.AsType[*carrier.TransportError](err); ok {
		if code := strings.TrimSpace(te.Code); code != "" {
			return code
		}
		return "error"
	}
	if fe, ok := errors.AsType[*fsmanager.Error](err); ok {
		if code := strings.TrimSpace(fe.Code); code != "" {
			return code
		}
		return "error"
	}
	if de, ok := errors.AsType[*desktopscreenshot.Error](err); ok {
		if code := strings.TrimSpace(de.Code); code != "" {
			return code
		}
		return "error"
	}
	if ce, ok := errors.AsType[*cmdexec.Error](err); ok {
		if code := strings.TrimSpace(ce.Code); code != "" {
			return code
		}
		return "error"
	}
	if pe, ok := errors.AsType[*portscan.Error](err); ok {
		if code := strings.TrimSpace(pe.Code); code != "" {
			return code
		}
		return "error"
	}
	if re, ok := errors.AsType[*recon.Error](err); ok {
		if code := strings.TrimSpace(re.Code); code != "" {
			return code
		}
		return "error"
	}
	if pne, ok := errors.AsType[*procnet.Error](err); ok {
		if code := strings.TrimSpace(pne.Code); code != "" {
			return code
		}
		return "error"
	}
	if hre, ok := errors.AsType[*httprepeater.Error](err); ok {
		if code := strings.TrimSpace(hre.Code); code != "" {
			return code
		}
		return "error"
	}
	if jce, ok := errors.AsType[*javacontainer.Error](err); ok {
		if code := strings.TrimSpace(jce.Code); code != "" {
			return code
		}
		return "error"
	}
	if dce, ok := errors.AsType[*dotnetcontainer.Error](err); ok {
		if code := strings.TrimSpace(dce.Code); code != "" {
			return code
		}
		return "error"
	}
	if jee, ok := errors.AsType[*javaexec.Error](err); ok {
		if code := strings.TrimSpace(jee.Code); code != "" {
			return code
		}
		return "error"
	}
	if jie, ok := errors.AsType[*javainspector.Error](err); ok {
		if code := strings.TrimSpace(jie.Code); code != "" {
			return code
		}
		return "error"
	}
	if se, ok := errors.AsType[*session.SessionError](err); ok {
		if code := strings.TrimSpace(se.Code); code != "" {
			return code
		}
		return "error"
	}
	if pe, ok := errors.AsType[*session.PluginError](err); ok {
		if code := strings.TrimSpace(pe.Code); code != "" {
			return code
		}
		return "error"
	}
	if pe, ok := errors.AsType[*privilege.Error](err); ok {
		if code := strings.TrimSpace(pe.Code); code != "" {
			return code
		}
		return "error"
	}
	if dbe, ok := errors.AsType[*dbmanager.Error](err); ok {
		if code := strings.TrimSpace(dbe.Code); code != "" {
			return code
		}
		return "error"
	}
	if te, ok := errors.AsType[*tunnel.Error](err); ok {
		if code := strings.TrimSpace(te.Code); code != "" {
			return code
		}
		return "tunnel_error"
	}
	if _, ok := errors.AsType[*TunnelHopUpgradeRequiredError](err); ok {
		return "tunnel_hop_upgrade_required"
	}
	if _, ok := errors.AsType[*store.SiteInUseAsProxyError](err); ok {
		return "site_in_use_as_proxy"
	}
	switch {
	case errors.Is(err, store.ErrProxyConflict):
		return tunnel.CodeProxyConflict
	case errors.Is(err, tunnelproxy.ErrListenConflict):
		return "tunnel_proxy_listen_conflict"
	case errors.Is(err, tunnelproxy.ErrInvalidListenHost), errors.Is(err, tunnelproxy.ErrInvalidConfig):
		return "invalid_input"
	case errors.Is(err, ErrSiteArchived):
		return "site_archived"
	case errors.Is(err, ErrSiteRevoked):
		return "site_revoked"
	case errors.Is(err, ErrCredentialMissing):
		return "credential_missing"
	case errors.Is(err, ErrCredentialUnbound):
		return "credential_unbound"
	case errors.Is(err, ErrAccessDenied):
		return "access_denied"
	case errors.Is(err, ErrPluginNotAuthorized):
		return "authorization_required"
	case errors.Is(err, ErrPluginAuthExpired):
		return "authorization_expired"
	case errors.Is(err, ErrMCPKeyNotConfigured):
		return "mcp_key_not_configured"
	case errors.Is(err, ErrInvalidInput):
		return "invalid_input"
	case errors.Is(err, javagen.ErrUnavailable):
		return "javagen_unavailable"
	case errors.Is(err, javagen.ErrTimeout):
		return "javagen_timeout"
	case errors.Is(err, javagen.ErrIntegrity):
		return "javagen_integrity"
	case errors.Is(err, store.ErrAlreadyRunning):
		return "already_running"
	case errors.Is(err, store.ErrIdempotencyClash):
		return "idempotency_conflict"
	case errors.Is(err, store.ErrNotFound):
		return "not_found"
	case errors.Is(err, store.ErrTrafficProfileInUse):
		return "traffic_profile_in_use"
	case errors.Is(err, store.ErrConflict):
		return "conflict"
	default:
		return "error"
	}
}

func sanitizePath(p string) string {
	p = strings.TrimSpace(p)
	if len(p) > 256 {
		return p[:256]
	}
	return p
}

func newID(prefix string) string {
	return prefix + "_" + randomHex(8)
}

func ensureReqID(id string) string {
	if strings.TrimSpace(id) != "" {
		return id
	}
	return newID("req")
}

func randomHex(nBytes int) string {
	b := make([]byte, nBytes)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func sha256Hex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

func nowRFC3339() string {
	return time.Now().UTC().Format(time.RFC3339Nano)
}

func minInt64(a, b int64) int64 {
	if a < b {
		return a
	}
	return b
}

// SetCodeExecLayerOverrideForTest overrides code-exec layer payload resolution during tests
// and returns a restore callback.
func SetCodeExecLayerOverrideForTest(fn func(layerID string) ([]byte, error)) func() {
	prev := resolveCodeExecLayerOverride
	resolveCodeExecLayerOverride = fn
	return func() {
		resolveCodeExecLayerOverride = prev
	}
}
