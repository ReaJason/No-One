package app

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	appdb "noone/internal/app/db"
	appdotnet "noone/internal/app/dotnet"
	appfiles "noone/internal/app/files"
	"noone/internal/app/hostdeps"
	appjava "noone/internal/app/java"
	apptransfers "noone/internal/app/transfers"
	"noone/internal/assets"
	"noone/internal/comm/carrier"
	"noone/internal/comm/envelope"
	"noone/internal/comm/handshake"
	"noone/internal/comm/netdial"
	"noone/internal/comm/relay"
	"noone/internal/comm/session"
	"noone/internal/comm/traffic"
	"noone/internal/comm/tunnel"
	"noone/internal/dbmanager"
	"noone/internal/diag"
	"noone/internal/fsmanager"
	"noone/internal/javagen"
	"noone/internal/privilege"
	"noone/internal/store"
	"noone/internal/tunnelproxy"
	"noone/internal/update"
)

const (
	PlatformMCPClientID = hostdeps.PlatformMCPClientID

	ScopeSiteRead      = hostdeps.ScopeSiteRead
	ScopeSiteConnect   = hostdeps.ScopeSiteConnect
	ScopeSiteManage    = hostdeps.ScopeSiteManage
	ScopeSiteShare     = hostdeps.ScopeSiteShare
	ScopeTrafficRead   = hostdeps.ScopeTrafficRead
	ScopeTunnelManage  = hostdeps.ScopeTunnelManage
	ScopeMCPTokenIssue = hostdeps.ScopeMCPTokenIssue

	ScopeDiagRead            = hostdeps.ScopeDiagRead
	ScopePortScan            = hostdeps.ScopePortScan
	ScopeProcNet             = hostdeps.ScopeProcNet
	ScopeHTTPRepeater        = hostdeps.ScopeHTTPRepeater
	ScopeContainerRead       = hostdeps.ScopeContainerRead
	ScopeContainerManage     = hostdeps.ScopeContainerManage
	ScopeCodeExecRead        = hostdeps.ScopeCodeExecRead
	ScopeCodeExecManage      = hostdeps.ScopeCodeExecManage
	ScopeNativeExecute       = hostdeps.ScopeNativeExecute
	ScopeJavaInspectorRead   = hostdeps.ScopeJavaInspectorRead
	ScopeJavaInspectorManage = hostdeps.ScopeJavaInspectorManage
	ScopeFileRead            = hostdeps.ScopeFileRead
	ScopeFileWrite           = hostdeps.ScopeFileWrite
	ScopeCmdExec             = hostdeps.ScopeCmdExec
	ScopePluginManage        = hostdeps.ScopePluginManage
	ScopePrivRead            = hostdeps.ScopePrivRead
	ScopePrivManage          = hostdeps.ScopePrivManage
	ScopeDBRead              = hostdeps.ScopeDBRead
	ScopeDBWrite             = hostdeps.ScopeDBWrite
)

func AllMCPPluginScopes() []string {
	return []string{
		ScopeDiagRead,
		ScopePortScan,
		ScopeProcNet,
		ScopeHTTPRepeater,
		ScopeContainerRead,
		ScopeContainerManage,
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

func AllMCPControlScopes() []string {
	return []string{
		ScopeSiteRead,
		ScopeSiteConnect,
		ScopeSiteManage,
		ScopeSiteShare,
		ScopeTrafficRead,
		ScopeTunnelManage,
		ScopeMCPTokenIssue,
	}
}

func IsMCPPluginScope(scope string) bool {
	return slices.Contains(AllMCPPluginScopes(), scope)
}

func IsMCPControlScope(scope string) bool {
	return slices.Contains(AllMCPControlScopes(), scope)
}

func IsHighRiskMCPControlScope(scope string) bool {
	switch scope {
	case ScopeSiteManage, ScopeSiteShare, ScopeTunnelManage, ScopeMCPTokenIssue:
		return true
	default:
		return false
	}
}

func IsHighRiskMCPScope(scope string) bool {
	switch scope {
	case ScopeFileWrite, ScopeCmdExec, ScopeHTTPRepeater, ScopeContainerManage, ScopeCodeExecManage, ScopeNativeExecute, ScopeJavaInspectorManage, ScopePluginManage, ScopePrivManage, ScopeDBWrite:
		return true
	default:
		return false
	}
}

var (
	ErrSiteArchived        = hostdeps.ErrSiteArchived
	ErrCredentialMissing   = hostdeps.ErrCredentialMissing
	ErrCredentialUnbound   = hostdeps.ErrCredentialUnbound
	ErrAccessDenied        = hostdeps.ErrAccessDenied
	ErrPluginNotAuthorized = hostdeps.ErrPluginNotAuthorized
	ErrPluginAuthExpired   = hostdeps.ErrPluginAuthExpired
	ErrMCPKeyNotConfigured = hostdeps.ErrMCPKeyNotConfigured
	ErrInvalidInput        = hostdeps.ErrInvalidInput
	ErrWorkspaceLocked     = hostdeps.ErrWorkspaceLocked
)

type Actor = hostdeps.Actor

func AdminActor() Actor {
	return hostdeps.AdminActor()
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

type serviceConfig struct {
	workspaceDir   string
	downloadsDir   string
	store          *store.Store
	lockFile       *os.File
	pingTimeout    time.Duration
	collectTimeout time.Duration
	fileTimeout    time.Duration
}

type draftPSKState struct {
	draftPSKs     map[string]draftPSKEntry
	draftPSKSeq   uint64
	draftProbes   map[string]draftProbeEntry
	draftProbeSeq uint64
}

type tunnelTopologyState struct {
	topology        atomic.Pointer[TopologySnapshot]
	topologyWriteMu sync.Mutex
	policySyncMu    sync.Mutex
	policyEpochSeq  atomic.Uint32
	tunnels         *tunnel.Manager
	tunnelProxies   *tunnelproxy.Manager
	reverseTunnels  *tunnelproxy.ReverseManager
	evictUnsubs     map[string]siteEvictSub
}

type cidrScanState struct {
	cidrMu              sync.Mutex
	cidrTasks           map[string]*portScanCIDRTaskRuntime
	cidrClosed          bool
	cidrWG              sync.WaitGroup
	cidrFinalMu         sync.Mutex
	cidrHostConcurrency int
	cidrFlushInterval   time.Duration
	cidrFlushBatch      int
}

type Service struct {
	serviceConfig

	mu            sync.Mutex
	rotateMu      sync.Mutex
	pluginClients map[string]*cachedPluginClient
	sessions      *session.Manager
	draftPSKState
	transfers     *apptransfers.Manager
	filesSvc      *appfiles.Service
	dotNetExec    *appdotnet.Service
	javaExec      *appjava.Service
	dbSvc         *appdb.Service
	httpDownloads *httpDownloadManager
	onSiteChange  func(siteID string)
	privileges    *privilege.Manager
	dbMgr         *dbmanager.Manager
	updater       *update.Manager

	tunnelTopologyState
	cidrScanState

	ptyMu       sync.Mutex
	ptySessions map[string]*ptySessionRuntime

	protectedPortsMu       sync.RWMutex
	protectedPorts         map[int]int
	protectedPortProviders map[string]func() []int

	tokenCleanupMu    sync.RWMutex
	tokenCleanupHooks []func(ctx context.Context, tokenID string)
}

func (s *Service) RegisterTokenCleanupHook(fn func(ctx context.Context, tokenID string)) {
	if s == nil || fn == nil {
		return
	}
	s.tokenCleanupMu.Lock()
	s.tokenCleanupHooks = append(s.tokenCleanupHooks, fn)
	s.tokenCleanupMu.Unlock()
}

func (s *Service) runTokenCleanupHooks(ctx context.Context, tokenID string) {
	if s == nil || strings.TrimSpace(tokenID) == "" {
		return
	}
	s.tokenCleanupMu.RLock()
	hooks := slices.Clone(s.tokenCleanupHooks)
	s.tokenCleanupMu.RUnlock()
	for _, fn := range hooks {
		fn(ctx, tokenID)
	}
}

func (s *Service) RegisterProtectedControlPlanePort(port int) {
	if s == nil || port < 1 || port > 65535 {
		return
	}
	s.protectedPortsMu.Lock()
	if s.protectedPorts == nil {
		s.protectedPorts = make(map[int]int)
	}
	s.protectedPorts[port]++
	s.protectedPortsMu.Unlock()
}

func (s *Service) UnregisterProtectedControlPlanePort(port int) {
	if s == nil || port < 1 || port > 65535 {
		return
	}
	s.protectedPortsMu.Lock()
	if s.protectedPorts != nil {
		if n := s.protectedPorts[port]; n <= 1 {
			delete(s.protectedPorts, port)
		} else {
			s.protectedPorts[port] = n - 1
		}
	}
	s.protectedPortsMu.Unlock()
}

func (s *Service) SetProtectedControlPlanePortProvider(name string, provider func() []int) {
	if s == nil || strings.TrimSpace(name) == "" {
		return
	}
	s.protectedPortsMu.Lock()
	if provider == nil {
		delete(s.protectedPortProviders, name)
	} else {
		if s.protectedPortProviders == nil {
			s.protectedPortProviders = make(map[string]func() []int)
		}
		s.protectedPortProviders[name] = provider
	}
	s.protectedPortsMu.Unlock()
}

func (s *Service) isProtectedControlPlanePort(port int) bool {
	if s == nil || port < 1 || port > 65535 {
		return false
	}
	s.protectedPortsMu.RLock()
	if s.protectedPorts[port] > 0 {
		s.protectedPortsMu.RUnlock()
		return true
	}
	providers := make([]func() []int, 0, len(s.protectedPortProviders))
	for _, fn := range s.protectedPortProviders {
		providers = append(providers, fn)
	}
	s.protectedPortsMu.RUnlock()
	for _, fn := range providers {
		if slices.Contains(fn(), port) {
			return true
		}
	}
	return false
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
	if s.draftPSKs == nil {
		s.draftPSKs = make(map[string]draftPSKEntry)
	}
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
	draftProbeTTL        = 10 * time.Minute
	maxActiveDraftProbes = 128
)

type draftProbeEntry struct {
	fingerprint         string
	capabilities        *handshake.EndpointCapabilities
	probedAt            string
	deployedTrafficHash string
	expiresAt           time.Time
	seq                 uint64
}

func (s *Service) pruneExpiredDraftProbesLocked(now time.Time) {
	for tok, entry := range s.draftProbes {
		if now.After(entry.expiresAt) {
			delete(s.draftProbes, tok)
		}
	}
}

func computeDraftProbeFingerprint(
	runtime, endpoint, pskHex, trafficProfileHash, proxyNormalized, proxySiteID string,
	tlsVerify bool, trimmedCACertPEM, normTLSFP, normTLSJA3 string,
	customHeaders, customQueryParams map[string]string,
	relayPipelineID, relaySpecHash string,
	relayVars map[string]string,
) string {
	h := sha256.New()
	writeField := func(k, v string) {
		_, _ = fmt.Fprintf(h, "%s=%d:%s\n", k, len(v), v)
	}
	writeField("runtime", strings.ToLower(strings.TrimSpace(runtime)))
	writeField("endpoint", strings.TrimSpace(endpoint))
	writeField("psk_hex", strings.ToLower(strings.TrimSpace(pskHex)))
	writeField("traffic_profile_hash", strings.ToLower(strings.TrimSpace(trafficProfileHash)))
	writeField("proxy_url", strings.TrimSpace(proxyNormalized))
	writeField("proxy_site_id", strings.TrimSpace(proxySiteID))
	if tlsVerify {
		writeField("tls_verify", "1")
	} else {
		writeField("tls_verify", "0")
	}
	writeField("ca_cert_pem", strings.TrimSpace(trimmedCACertPEM))
	writeField("tls_fingerprint", strings.TrimSpace(normTLSFP))
	writeField("tls_ja3", strings.TrimSpace(normTLSJA3))

	headerKeys := make([]string, 0, len(customHeaders))
	for k := range customHeaders {
		headerKeys = append(headerKeys, k)
	}
	slices.Sort(headerKeys)
	for _, k := range headerKeys {
		writeField("hdr:"+k, customHeaders[k])
	}

	queryKeys := make([]string, 0, len(customQueryParams))
	for k := range customQueryParams {
		queryKeys = append(queryKeys, k)
	}
	slices.Sort(queryKeys)
	for _, k := range queryKeys {
		writeField("qry:"+k, customQueryParams[k])
	}

	writeField("relay_pipeline_id", strings.TrimSpace(relayPipelineID))
	writeField("relay_pipeline_hash", strings.TrimSpace(relaySpecHash))
	relayVarKeys := make([]string, 0, len(relayVars))
	for k := range relayVars {
		relayVarKeys = append(relayVarKeys, k)
	}
	slices.Sort(relayVarKeys)
	for _, k := range relayVarKeys {
		writeField("relay_var:"+k, relayVars[k])
	}
	return hex.EncodeToString(h.Sum(nil))
}

func (s *Service) storeDraftProbe(fingerprint string, caps *handshake.EndpointCapabilities, probedAt, deployedTrafficHash string) string {
	buf := make([]byte, 16)
	_, _ = rand.Read(buf)
	token := hex.EncodeToString(buf)
	now := time.Now()
	clonedCaps := caps.Clone()
	if clonedCaps != nil && strings.TrimSpace(clonedCaps.Status) == "" {
		clonedCaps.Status = "ok"
	}

	s.mu.Lock()
	if s.draftProbes == nil {
		s.draftProbes = make(map[string]draftProbeEntry)
	}
	s.pruneExpiredDraftProbesLocked(now)
	if len(s.draftProbes) >= maxActiveDraftProbes {
		var oldestTok string
		var oldestExp time.Time
		var oldestSeq uint64
		for tok, entry := range s.draftProbes {
			if oldestTok == "" || entry.expiresAt.Before(oldestExp) || (entry.expiresAt.Equal(oldestExp) && entry.seq < oldestSeq) {
				oldestTok = tok
				oldestExp = entry.expiresAt
				oldestSeq = entry.seq
			}
		}
		if oldestTok != "" {
			delete(s.draftProbes, oldestTok)
		}
	}
	s.draftProbeSeq++
	s.draftProbes[token] = draftProbeEntry{
		fingerprint:         fingerprint,
		capabilities:        clonedCaps,
		probedAt:            probedAt,
		deployedTrafficHash: deployedTrafficHash,
		expiresAt:           now.Add(draftProbeTTL),
		seq:                 s.draftProbeSeq,
	}
	s.mu.Unlock()
	return token
}

func (s *Service) consumeDraftProbe(token, expectedFingerprint string) (draftProbeEntry, bool) {
	tok := strings.TrimSpace(token)
	if tok == "" {
		return draftProbeEntry{}, false
	}
	now := time.Now()
	s.mu.Lock()
	s.pruneExpiredDraftProbesLocked(now)
	entry, ok := s.draftProbes[tok]
	if ok {
		delete(s.draftProbes, tok)
	}
	s.mu.Unlock()
	if !ok || entry.fingerprint != expectedFingerprint {
		return draftProbeEntry{}, false
	}
	entry.capabilities = entry.capabilities.Clone()
	return entry, true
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
		hasRPC := snap.Runtime.Details != nil && snap.Runtime.Details.JVM != nil &&
			(snap.Runtime.Details.JVM.DubboDetected || snap.Runtime.Details.JVM.GrpcDetected)
		if hasRPC && seed.javaContainer != "rpc" {
			addLayer("rpc")
		}
		if seed.javaContainer != "" || len(seed.javaLayers) > 0 {
			addLayer("agent")
		}
	}
	return seed, nil
}

func (s *Service) siteConnectionPreferences(ctx context.Context, siteID string) store.SiteConnectionPreferences {
	prefs, err := s.store.GetSiteWorkspacePreferences(ctx, siteID)
	if err != nil || prefs == nil || prefs.Connection == nil {
		return store.SiteConnectionPreferences{}
	}
	return *prefs.Connection
}

// uploadPayloadSplitBytes returns the configured upload chunk size ceiling, or 0 when
// uploads follow the transfer settings.
func (s *Service) uploadPayloadSplitBytes(ctx context.Context, siteID string) int {
	return s.siteConnectionPreferences(ctx, siteID).PayloadSplitBytes
}

func (s *Service) SiteTransferPreferences(ctx context.Context, siteID string) *store.SiteTransferPreferences {
	prefs, err := s.store.GetSiteWorkspacePreferences(ctx, siteID)
	if err != nil || prefs == nil || prefs.Files == nil || prefs.Files.Transfer == nil {
		return nil
	}
	return prefs.Files.Transfer
}

func (s *Service) ApplySiteTransferPreferencesToOptions(ctx context.Context, siteID string, opts *fsmanager.TransferOptions) {
	if opts == nil {
		return
	}
	tr := s.SiteTransferPreferences(ctx, siteID)
	if tr == nil || (tr.Enabled != nil && !*tr.Enabled) {
		return
	}
	if tr.ChunkSizeKiB != nil && *tr.ChunkSizeKiB > 0 {
		opts.ChunkSize = *tr.ChunkSizeKiB * 1024
	}
	if tr.RandomChunkSize != nil {
		opts.RandomChunkSize = *tr.RandomChunkSize
	}
	if tr.MinChunkSizeKiB != nil && *tr.MinChunkSizeKiB > 0 {
		opts.MinChunkSizeBytes = *tr.MinChunkSizeKiB * 1024
	}
	if tr.MaxChunkSizeKiB != nil && *tr.MaxChunkSizeKiB > 0 {
		opts.MaxChunkSizeBytes = *tr.MaxChunkSizeKiB * 1024
	}
	if tr.DelayEnabled != nil {
		opts.DelayEnabled = *tr.DelayEnabled
	}
	if tr.MinDelayMS != nil {
		opts.MinDelayMS = *tr.MinDelayMS
	}
	if tr.MaxDelayMS != nil {
		opts.MaxDelayMS = *tr.MaxDelayMS
	}
	if tr.TransportMode != nil {
		opts.TransportMode = fsmanager.TransportMode(*tr.TransportMode)
	}
	if tr.MaxRateKiBps != nil {
		opts.MaxRateKiBps = *tr.MaxRateKiBps
	}
	if tr.ChecksumAlgorithm != nil {
		opts.ChecksumAlgorithm = fsmanager.ChecksumAlgorithm(*tr.ChecksumAlgorithm)
	}
	if tr.VerifyPerChunk != nil {
		opts.VerifyPerChunk = *tr.VerifyPerChunk
	}
	if tr.SeparateHashThresholdMiB != nil && *tr.SeparateHashThresholdMiB > 0 {
		opts.SeparateHashThresholdBytes = int64(*tr.SeparateHashThresholdMiB) << 20
	}
	if tr.ChunkMaxRetries != nil {
		opts.ChunkMaxRetries = *tr.ChunkMaxRetries
	}
	if tr.ChunkTimeoutSec != nil && *tr.ChunkTimeoutSec > 0 {
		opts.ChunkTimeoutMS = *tr.ChunkTimeoutSec * 1000
	}
	if tr.RetryBackoffBaseMS != nil && *tr.RetryBackoffBaseMS > 0 {
		opts.ChunkRetryBackoff = time.Duration(*tr.RetryBackoffBaseMS) * time.Millisecond
	}
	if tr.RetryBackoffMaxMS != nil && *tr.RetryBackoffMaxMS > 0 {
		opts.ChunkRetryMaxBackoff = time.Duration(*tr.RetryBackoffMaxMS) * time.Millisecond
	}
	if tr.RetryBackoffJitter != nil {
		v := *tr.RetryBackoffJitter
		opts.ChunkRetryJitter = &v
	}
	if tr.AdaptiveChunkDowngrade != nil {
		v := *tr.AdaptiveChunkDowngrade
		opts.AdaptiveChunkDowngrade = &v
	}
	if tr.PinUploadEndpoint != nil {
		v := *tr.PinUploadEndpoint
		opts.PinUploadEndpoint = &v
	}
	if tr.NodeAffinityRetries != nil {
		v := *tr.NodeAffinityRetries
		opts.NodeAffinityRetries = &v
	}
	if tr.RemoteStagingMode != nil {
		opts.RemoteStagingMode = fsmanager.RemoteStagingMode(*tr.RemoteStagingMode)
	}
	if tr.RemoteTempDir != nil {
		opts.RemoteTempDir = strings.TrimSpace(*tr.RemoteTempDir)
	}
	if tr.DirectTransferThresholdKiB != nil {
		opts.DirectTransferThresholdBytes = *tr.DirectTransferThresholdKiB * 1024
	}
	if tr.PreserveMtime != nil {
		opts.PreserveMtime = *tr.PreserveMtime
	}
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
		RelayPipeline:     resolved.RelayPipeline,
		RelayVars:         resolved.RelayVars,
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
		pluginClients: make(map[string]*cachedPluginClient),
		sessions:      session.NewManager(),
	}
	svc.workspaceDir = opts.WorkspaceDir
	svc.downloadsDir = downloadsDir
	svc.store = st
	svc.lockFile = lf
	svc.pingTimeout = pingT
	svc.collectTimeout = collectT
	svc.fileTimeout = fileT
	svc.draftPSKs = make(map[string]draftPSKEntry)
	svc.evictUnsubs = make(map[string]siteEvictSub)
	svc.ptySessions = make(map[string]*ptySessionRuntime)
	svc.cidrTasks = make(map[string]*portScanCIDRTaskRuntime)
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
	svc.RegisterTokenCleanupHook(func(ctx context.Context, tokenID string) {
		_, _ = svc.CleanupTunnelProxiesForOwnerToken(ctx, tokenID)
	})
	svc.reverseTunnels = tunnelproxy.NewReverseManager(tunnelMgr, svc.isProtectedControlPlanePort)
	hostAdapter := &serviceHostAdapter{svc: svc}
	svc.privileges = privilege.NewManager(&privilegeBackend{svc: svc}, st)
	svc.transfers = apptransfers.NewManager(hostAdapter, opts.WorkspaceDir)
	if siteConcurrencies, err := st.ListAllSiteTransferConcurrency(context.Background()); err == nil {
		for siteID, limit := range siteConcurrencies {
			svc.transfers.SetSiteMaxConcurrency(siteID, limit)
		}
	}
	svc.filesSvc = appfiles.NewService(hostAdapter)
	svc.dotNetExec = appdotnet.New(hostAdapter)
	svc.javaExec = appjava.New(hostAdapter)
	svc.httpDownloads = newHTTPDownloadManager(svc)
	svc.dbMgr = dbmanager.NewManager(st, opts.WorkspaceDir)
	svc.dbSvc = appdb.New(hostAdapter, svc.javaExec)
	if err := svc.syncBuiltinTrafficProfiles(context.Background()); err != nil {
		_ = svc.Close()
		return nil, fmt.Errorf("sync builtin traffic profiles: %w", err)
	}
	if err := svc.store.SeedBuiltinRelayPipelines(context.Background(), relay.BuiltinPipelines()); err != nil {
		_ = svc.Close()
		return nil, fmt.Errorf("seed builtin relay pipelines: %w", err)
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
	svc.autoStartReverseTunnels(context.Background())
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
		s.transfers.Close()
	}
	if s.httpDownloads != nil {
		s.httpDownloads.close()
	}
	s.closeAllPTYSessions()
	if s.reverseTunnels != nil {
		_ = s.reverseTunnels.Close()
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
	if s.javaExec != nil {
		s.javaExec.Close()
	}
	if s.dbSvc != nil {
		s.dbSvc.Close()
	}
	if s.dotNetExec != nil {
		s.dotNetExec.Close()
	}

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
		s.closeSitePTYSessions(siteID)
		if s.reverseTunnels != nil {
			s.reverseTunnels.InvalidateSite(siteID)
		}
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

type resolvedSiteContext = hostdeps.ResolvedSiteContext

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
		RelayPipeline:     site.RelayPipeline,
		RelayVars:         site.RelayVars,
	}, nil
}

// CheckConnection performs an authenticated ping with 10s hard timeout without triggering auto-collect.
func runtimeLabel(capabilities *handshake.EndpointCapabilities) string {
	if capabilities == nil {
		return ""
	}
	return strings.TrimSpace(capabilities.Runtime.Language + " " + capabilities.Runtime.Version)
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

// resolveCodeExecLayerOverride is an optional test hook for overriding code-exec layer payloads.
var resolveCodeExecLayerOverride func(layerID string) ([]byte, error)

// SetCodeExecLayerOverrideForTest overrides code-exec layer payload resolution during tests
// and returns a restore callback.
func SetCodeExecLayerOverrideForTest(fn func(layerID string) ([]byte, error)) func() {
	prev := resolveCodeExecLayerOverride
	resolveCodeExecLayerOverride = fn
	return func() {
		resolveCodeExecLayerOverride = prev
	}
}
