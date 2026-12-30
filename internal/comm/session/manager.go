package session

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"reflect"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"noone/internal/assets"
	"noone/internal/comm/carrier"
	"noone/internal/comm/envelope"
	"noone/internal/comm/handshake"
	"noone/internal/comm/mux"
	"noone/internal/comm/netdial"
	"noone/internal/comm/ntlv"
	"noone/internal/comm/relay"
	"noone/internal/comm/tlsfp"
	"noone/internal/comm/traffic"
)

const (
	DefaultProxyCooldownTTL = 10 * time.Minute
	DefaultAsyncIdleTimeout = 5 * time.Minute
)

// StreamExtensionResolver selects the mux & bridge bundle for (hostTrack, runtimeTier).
var StreamExtensionResolver = assets.StreamExtensionForEndpoint

// EnsureStreamOptions configures unified stream session establishment for both
// manual transport upgrade and tunnel proxy hops.
type EnsureStreamOptions struct {
	PreferredMode  handshake.TransportMode
	AllowAutoStage bool
	RecordCooldown bool
	RequireTunnel  bool
	LocalHello     *mux.MuxHello
	PolicyPayload  []byte
}

type EndpointSession interface {
	EndpointID() [envelope.EndpointIDSize]byte
	Capabilities(ctx context.Context) (*handshake.EndpointCapabilities, error)
	Handshake(ctx context.Context) (*handshake.EndpointCapabilities, error)
	CallAPI(ctx context.Context, method string, args map[string]any) (map[string]any, error)
	InvokePlugin(ctx context.Context, req PluginExecRequest) (*PluginExecResponse, error)
	PluginLoad(ctx context.Context, req PluginLoadRequest) (*PluginLoadResponse, error)
	PluginList(ctx context.Context) (*PluginListResponse, error)
	PluginUnload(ctx context.Context, pluginID string) (*PluginUnloadResponse, error)
	PluginPin(ctx context.Context, pluginID string, pinned bool) (*PluginPinResponse, error)
	BlobBegin(ctx context.Context, req BlobBeginRequest) (*BlobBeginResponse, error)
	BlobAppend(ctx context.Context, req BlobAppendRequest) (*BlobAppendResponse, error)
	BlobAbort(ctx context.Context, blobID string) (*BlobAbortResponse, error)
	UploadBlob(ctx context.Context, data []byte, sha256Sum []byte, ttlMS int) (string, error)
	OpenStream(ctx context.Context, target string, args map[string]any) (*mux.Stream, error)
	EnsureStreamSession(ctx context.Context, opts EnsureStreamOptions) (*mux.Session, handshake.TransportMode, error)
	UpgradeTransport(ctx context.Context, preferred handshake.TransportMode) (handshake.TransportMode, error)
	DowngradeTransport(ctx context.Context) error
	ActiveTransport() handshake.TransportMode
	ActiveCipherSuite() envelope.CipherSuite
	MuxSession() *mux.Session
	CloseIdleConnections()
	Revoke()
}

type SiteSpec struct {
	SiteID            string
	SiteBaseID        [envelope.SiteBaseIDSize]byte
	PSK               []byte
	Endpoint          string
	OperationURLs     []string
	UploadURLs        []string
	RouteStrategy     string
	RouteKey          string
	ProxyURL          string
	DialContext       netdial.DialFunc
	PoolOptions       netdial.PoolOptions
	TLSVerify         bool
	CACertPEM         string
	TLSFingerprint    string
	TLSJA3            string
	CustomHeaders     map[string]string
	CustomQueryParams map[string]string
	TrafficProfile    *traffic.TrafficProfile
	RelayPipeline     *relay.PipelineSpec
	RelayVars         map[string]string
	Timeout           time.Duration
	Runtime           string
	RuntimeFlags      uint32
	PreferredSuites   []envelope.CipherSuite
	DuplexConcurrency int
	Revoked           bool
}

type Manager struct {
	mu               sync.Mutex
	sites            map[string]*endpointSession
	byBaseID         map[[envelope.SiteBaseIDSize]byte]map[string]struct{}
	revoked          map[string]bool
	proxyCooldownTTL time.Duration
	nowFunc          func() time.Time
}

func NewManager() *Manager {
	return &Manager{
		sites:            make(map[string]*endpointSession),
		byBaseID:         make(map[[envelope.SiteBaseIDSize]byte]map[string]struct{}),
		revoked:          make(map[string]bool),
		proxyCooldownTTL: DefaultProxyCooldownTTL,
		nowFunc:          time.Now,
	}
}

func (m *Manager) bindBaseIDLocked(baseID [envelope.SiteBaseIDSize]byte, siteID string) {
	set := m.byBaseID[baseID]
	if set == nil {
		set = make(map[string]struct{}, 1)
		m.byBaseID[baseID] = set
	}
	set[siteID] = struct{}{}
}

func (m *Manager) unbindBaseIDLocked(baseID [envelope.SiteBaseIDSize]byte, siteID string) {
	set := m.byBaseID[baseID]
	if set == nil {
		return
	}
	delete(set, siteID)
	if len(set) == 0 {
		delete(m.byBaseID, baseID)
	}
}

func (m *Manager) RegisterSite(spec SiteSpec) (EndpointSession, error) {
	keys, err := envelope.DeriveKeys(spec.PSK, spec.SiteBaseID)
	if err != nil {
		return nil, err
	}
	epID := envelope.MakeEndpointID(spec.SiteBaseID, [envelope.WorkerSubIDSize]byte{})
	siteID := spec.SiteID

	preferredSuites := spec.PreferredSuites
	if len(preferredSuites) == 0 {
		preferredSuites = envelope.PreferredSuitesForRuntime(spec.Runtime, spec.RuntimeFlags)
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	if prev, exists := m.sites[spec.SiteID]; exists && prev.matches(spec, keys) && !prev.stackClosed.Load() {
		prev.mu.Lock()
		prev.cfg.Timeout = spec.Timeout
		prev.mu.Unlock()
		if spec.Revoked {
			m.revoked[spec.SiteID] = true
			prev.closeStackAndMux()
		} else {
			delete(m.revoked, spec.SiteID)
		}
		return prev, nil
	}

	var stack *netdial.EndpointStack
	if spec.Endpoint != "" {
		var profFP, profJA3 string
		if spec.TrafficProfile != nil {
			profFP = spec.TrafficProfile.TLSFingerprint
			profJA3 = spec.TrafficProfile.TLSJA3
		}
		rawFP, rawJA3 := tlsfp.ResolveEffectiveConfig(spec.TLSFingerprint, spec.TLSJA3, profFP, profJA3)
		normFP, normJA3, _, verr := tlsfp.ValidateConfig(rawFP, rawJA3)
		if verr != nil {
			return nil, &carrier.TransportError{Code: carrier.ErrCodeInvalidTLSFP, Message: verr.Error(), Err: verr}
		}
		stack, err = netdial.NewEndpointStack(netdial.StackConfig{
			RouteKey:       spec.RouteKey,
			ProxyURL:       spec.ProxyURL,
			DialContext:    spec.DialContext,
			TLSVerify:      spec.TLSVerify,
			CACertPEM:      spec.CACertPEM,
			TLSFingerprint: normFP,
			TLSJA3:         normJA3,
			Pool:           spec.PoolOptions,
		})
		if err != nil {
			switch {
			case errors.Is(err, tlsfp.ErrInvalidCACert):
				return nil, &carrier.TransportError{Code: carrier.ErrCodeInvalidTLSCA, Message: err.Error(), Err: err}
			case errors.Is(err, tlsfp.ErrInvalidProxy), errors.Is(err, netdial.ErrProxyConflict):
				return nil, &carrier.TransportError{Code: carrier.ErrCodeInvalidProxy, Message: err.Error(), Err: err}
			default:
				return nil, &carrier.TransportError{Code: carrier.ErrCodeInvalidTLSFP, Message: err.Error(), Err: err}
			}
		}
	}

	var relayPipeline *relay.PipelineSpec
	if spec.RelayPipeline != nil {
		norm := spec.RelayPipeline.WithHash()
		relayPipeline = &norm
	}
	var relayVars map[string]string
	if len(spec.RelayVars) > 0 {
		relayVars = maps.Clone(spec.RelayVars)
	}

	var registeredSess *endpointSession
	cfg := carrier.EndpointConfig{
		Endpoint:          spec.Endpoint,
		OperationURLs:     spec.OperationURLs,
		UploadURLs:        spec.UploadURLs,
		RouteStrategy:     spec.RouteStrategy,
		ProxyURL:          spec.ProxyURL,
		DialContext:       spec.DialContext,
		Stack:             stack,
		TLSVerify:         spec.TLSVerify,
		CACertPEM:         spec.CACertPEM,
		TLSFingerprint:    spec.TLSFingerprint,
		TLSJA3:            spec.TLSJA3,
		CustomHeaders:     spec.CustomHeaders,
		CustomQueryParams: spec.CustomQueryParams,
		TrafficProfile:    spec.TrafficProfile,
		RelayPipeline:     relayPipeline,
		RelayVars:         relayVars,
		Timeout:           spec.Timeout,
		Keys:              keys,
		EndpointID:        epID,
		PreferredSuites:   preferredSuites,
		DuplexConcurrency: spec.DuplexConcurrency,
		OnBootstrap: func(bootEP [envelope.EndpointIDSize]byte, stubBootID [8]byte) {
			m.handleSiteBootstrapFor(siteID, registeredSess, bootEP, stubBootID)
		},
	}

	var unary carrier.UnaryCarrier
	if spec.Endpoint != "" {
		switch {
		case carrier.IsDubboEndpoint(spec.Endpoint):
			unary, err = carrier.NewUnaryDubboCarrier(cfg)
		case carrier.IsWebSocketEndpoint(spec.Endpoint):
			unary, err = carrier.NewUnaryWebSocketCarrier(cfg)
		default:
			unary, err = carrier.NewUnaryHTTPCarrier(cfg)
		}
		if err != nil {
			if stack != nil {
				stack.Close()
			}
			return nil, err
		}
	}

	if prev, exists := m.sites[spec.SiteID]; exists {
		prev.close()
		m.unbindBaseIDLocked(prev.keys.SiteBaseID, spec.SiteID)
	}

	sess := &endpointSession{
		mgr:             m,
		siteID:          spec.SiteID,
		routeKey:        spec.RouteKey,
		hasCustomDial:   spec.DialContext != nil,
		keys:            keys,
		cfg:             cfg,
		stack:           stack,
		unary:           unary,
		dubboOnly:       carrier.IsDubboEndpoint(spec.Endpoint),
		endpointID:      epID,
		replay:          envelope.NewReplayCache(),
		instances:       NewInstanceCache(MaxTrackedInstancesPerSite),
		activeMode:      handshake.TransportUnaryHTTP,
		activeSuite:     0,
		preferredSuites: preferredSuites,
	}
	registeredSess = sess
	m.sites[spec.SiteID] = sess
	m.bindBaseIDLocked(spec.SiteBaseID, spec.SiteID)
	if spec.Revoked {
		m.revoked[spec.SiteID] = true
	} else {
		delete(m.revoked, spec.SiteID)
	}
	return sess, nil
}

func isDistinctKnownWorker(current, observed [envelope.EndpointIDSize]byte) bool {
	var zeroSub [envelope.WorkerSubIDSize]byte
	if bytes.Equal(current[envelope.SiteBaseIDSize:], zeroSub[:]) || bytes.Equal(observed[envelope.SiteBaseIDSize:], zeroSub[:]) {
		return false
	}
	return current != observed
}

func resetSessionOnBootstrap(sess *endpointSession, epID [envelope.EndpointIDSize]byte, stubBootID [8]byte, now time.Time) {
	if sess == nil {
		return
	}
	sess.instances.ResetBootstrap(epID, stubBootID, now)
	sess.mu.Lock()
	if sess.muxSess != nil && !sess.muxSess.IsClosed() && isDistinctKnownWorker(sess.endpointID, epID) {
		sess.mu.Unlock()
		return
	}
	sess.resetEpoch++
	sess.caps = nil
	sess.endpointID = epID
	sess.activeMode = handshake.TransportUnaryHTTP
	sess.activeSuite = 0
	sess.manualUpgraded = false
	sess.preferredStreamMode = ""
	muxSession := sess.muxSess
	sess.muxSess = nil
	sess.mu.Unlock()
	if muxSession != nil {
		_ = muxSession.Close()
	}
}

func (m *Manager) handleSiteBootstrapFor(siteID string, target *endpointSession, epID [envelope.EndpointIDSize]byte, stubBootID [8]byte) {
	m.mu.Lock()
	sess := m.sites[siteID]
	m.mu.Unlock()
	if target != nil && sess != target {
		return
	}
	resetSessionOnBootstrap(sess, epID, stubBootID, m.nowFunc())
}

func (m *Manager) handleBootstrap(epID [envelope.EndpointIDSize]byte, stubBootID [8]byte) {
	var siteBaseID [envelope.SiteBaseIDSize]byte
	copy(siteBaseID[:], epID[:envelope.SiteBaseIDSize])
	m.mu.Lock()
	ids := m.byBaseID[siteBaseID]
	sessions := make([]*endpointSession, 0, len(ids))
	for id := range ids {
		if sess := m.sites[id]; sess != nil {
			sessions = append(sessions, sess)
		}
	}
	m.mu.Unlock()
	now := m.nowFunc()
	for _, sess := range sessions {
		resetSessionOnBootstrap(sess, epID, stubBootID, now)
	}
}

func (m *Manager) Close() {
	m.mu.Lock()
	sessions := make([]*endpointSession, 0, len(m.sites))
	for _, sess := range m.sites {
		sessions = append(sessions, sess)
	}
	clear(m.sites)
	clear(m.byBaseID)
	m.revoked = make(map[string]bool)
	m.mu.Unlock()
	for _, sess := range sessions {
		sess.close()
	}
}

func (m *Manager) RemoveSite(siteID string) {
	m.mu.Lock()
	sess := m.sites[siteID]
	delete(m.sites, siteID)
	if sess != nil {
		m.unbindBaseIDLocked(sess.keys.SiteBaseID, siteID)
	}
	delete(m.revoked, siteID)
	m.mu.Unlock()
	if sess != nil {
		sess.close()
	}
}

func (m *Manager) GetSession(siteID string) (EndpointSession, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, ok := m.sites[siteID]
	return s, ok
}

// RevokeSite immediately marks siteID revoked in memory and tears down both active MuxSession
// and the site's EndpointStack (releasing all idle and active connections).
func (m *Manager) RevokeSite(siteID string) {
	m.mu.Lock()
	m.revoked[siteID] = true
	s := m.sites[siteID]
	m.mu.Unlock()

	if s != nil {
		s.closeStackAndMux()
	}
}

func (m *Manager) IsRevoked(siteID string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.revoked[siteID]
}

type endpointSession struct {
	mgr             *Manager
	siteID          string
	routeKey        string
	hasCustomDial   bool
	keys            envelope.DerivedKeys
	cfg             carrier.EndpointConfig
	stack           *netdial.EndpointStack
	unary           carrier.UnaryCarrier
	dubboOnly       bool
	replay          *envelope.ReplayCache
	instances       *InstanceCache
	preferredSuites []envelope.CipherSuite

	mu                  sync.Mutex
	upgradeMu           sync.Mutex
	stackClosed         atomic.Bool
	resetEpoch          uint64
	endpointID          [envelope.EndpointIDSize]byte
	caps                *handshake.EndpointCapabilities
	cooldowns           handshake.LinkCooldowns
	muxSess             *mux.Session
	activeMode          handshake.TransportMode
	activeSuite         envelope.CipherSuite
	manualUpgraded      bool
	preferredStreamMode handshake.TransportMode
}

func (s *endpointSession) matches(spec SiteSpec, keys envelope.DerivedKeys) bool {
	return s.siteID == spec.SiteID && s.keys.SiteBaseID == spec.SiteBaseID &&
		hmac.Equal(s.cfg.Keys.PRK[:], keys.PRK[:]) &&
		s.routeKey == spec.RouteKey &&
		s.hasCustomDial == (spec.DialContext != nil) &&
		s.cfg.Endpoint == spec.Endpoint && s.cfg.ProxyURL == spec.ProxyURL &&
		reflect.DeepEqual(s.cfg.OperationURLs, spec.OperationURLs) &&
		reflect.DeepEqual(s.cfg.UploadURLs, spec.UploadURLs) &&
		s.cfg.RouteStrategy == spec.RouteStrategy &&
		s.cfg.TLSVerify == spec.TLSVerify && s.cfg.CACertPEM == spec.CACertPEM &&
		s.cfg.TLSFingerprint == spec.TLSFingerprint && s.cfg.TLSJA3 == spec.TLSJA3 &&
		reflect.DeepEqual(s.cfg.CustomHeaders, spec.CustomHeaders) &&
		reflect.DeepEqual(s.cfg.CustomQueryParams, spec.CustomQueryParams) &&
		reflect.DeepEqual(s.cfg.TrafficProfile, spec.TrafficProfile) &&
		relayPipelineMatches(s.cfg.RelayPipeline, spec.RelayPipeline) &&
		maps.Equal(s.cfg.RelayVars, spec.RelayVars)
}

func relayPipelineMatches(a, b *relay.PipelineSpec) bool {
	if a == nil && b == nil {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return a.Normalized().ID == b.Normalized().ID && a.SpecHashValue() == b.SpecHashValue()
}

func (s *endpointSession) isRevoked() bool {
	return s.mgr.IsRevoked(s.siteID)
}

func (s *endpointSession) EndpointID() [envelope.EndpointIDSize]byte {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.endpointID
}

func (s *endpointSession) ActiveTransport() handshake.TransportMode {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.muxSess != nil && !s.muxSess.IsClosed() {
		return s.activeMode
	}
	return handshake.TransportUnaryHTTP
}

func (s *endpointSession) ActiveCipherSuite() envelope.CipherSuite {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.muxSess != nil && !s.muxSess.IsClosed() {
		return s.muxSess.CipherSuite()
	}
	if envelope.ValidCipherSuite(s.activeSuite) {
		return s.activeSuite
	}
	if len(s.preferredSuites) > 0 && envelope.ValidCipherSuite(s.preferredSuites[0]) {
		return s.preferredSuites[0]
	}
	return envelope.DefaultCipherSuite
}

func (s *endpointSession) MuxSession() *mux.Session {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.muxSess != nil && !s.muxSess.IsClosed() {
		return s.muxSess
	}
	return nil
}

func (s *endpointSession) CloseIdleConnections() {
	if s.stack != nil {
		s.stack.CloseIdleConnections()
	}
	if s.unary != nil {
		s.unary.CloseIdleConnections()
	}
}

func (s *endpointSession) Revoke() {
	s.mgr.RevokeSite(s.siteID)
}

func (s *endpointSession) closeMux() {
	s.mu.Lock()
	ms := s.muxSess
	s.muxSess = nil
	s.activeMode = handshake.TransportUnaryHTTP
	s.mu.Unlock()
	if ms != nil {
		_ = ms.Close()
	}
}

func (s *endpointSession) closeStackAndMux() {
	s.stackClosed.Store(true)
	s.closeMux()
	if s.stack != nil {
		s.stack.Close()
	}
}

func (s *endpointSession) closeMuxIf(target *mux.Session) {
	if target == nil {
		return
	}
	s.mu.Lock()
	if s.muxSess == target {
		s.muxSess = nil
		s.activeMode = handshake.TransportUnaryHTTP
	}
	s.mu.Unlock()
	_ = target.Close()
}

func (s *endpointSession) close() {
	s.closeStackAndMux()
	if s.unary != nil {
		s.unary.CloseIdleConnections()
	}
}

func (s *endpointSession) CachedCapabilities() *handshake.EndpointCapabilities {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.caps.Clone()
}

func (s *endpointSession) Capabilities(ctx context.Context) (*handshake.EndpointCapabilities, error) {
	if s.isRevoked() {
		return nil, &SessionError{Code: ErrCodeSiteRevoked, Message: "site has been revoked"}
	}
	s.mu.Lock()
	cached := s.caps.Clone()
	s.mu.Unlock()
	if cached != nil {
		return cached, nil
	}
	return s.Handshake(ctx)
}

func (s *endpointSession) observeEndpoint(epID [envelope.EndpointIDSize]byte, bootID string, now time.Time) {
	restarted := s.instances.Observe(epID, bootID, now)
	var closeActiveMux bool
	s.mu.Lock()
	hasLiveMux := s.muxSess != nil && !s.muxSess.IsClosed()
	sameWorker := s.endpointID == epID
	if sameWorker && s.caps != nil && bootID != "" && s.caps.BootInstanceID != "" && s.caps.BootInstanceID != bootID {
		restarted = true
	}
	if hasLiveMux {
		if sameWorker && restarted {
			s.manualUpgraded = false
			s.preferredStreamMode = ""
			if s.caps != nil {
				if bootID != "" {
					s.caps.BootInstanceID = bootID
				}
				s.caps.Capabilities.HostID = ""
				s.caps.Capabilities.StreamStaged = false
			}
			closeActiveMux = true
		}
	} else {
		s.endpointID = epID
		if restarted {
			s.manualUpgraded = false
			s.preferredStreamMode = ""
			if s.caps != nil {
				if bootID != "" {
					s.caps.BootInstanceID = bootID
				}
				s.caps.Capabilities.HostID = ""
				s.caps.Capabilities.StreamStaged = false
			}
		} else if s.caps != nil {
			if bootID != "" {
				s.caps.BootInstanceID = bootID
			}
			s.caps.Capabilities.StreamStaged = s.instances.IsStreamStaged(epID)
		}
	}
	s.mu.Unlock()
	if closeActiveMux {
		s.closeMux()
	}
}

func (s *endpointSession) supportsStatelessGzip() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.caps != nil && s.caps.Capabilities.GzipSupported
}

func (s *endpointSession) recordHandshakeCapabilities(epID [envelope.EndpointIDSize]byte, suite envelope.CipherSuite, completedEpoch uint64, ec *handshake.EndpointCapabilities) *handshake.EndpointCapabilities {
	now := s.mgr.nowFunc()
	s.observeEndpoint(epID, ec.BootInstanceID, now)
	s.instances.SetStreamStaged(epID, ec.Capabilities.StreamStaged, now)
	if s.instances.BootInstanceID(epID) == ec.BootInstanceID {
		for _, cp := range ec.CachedPlugins {
			if idx := lastIndexByte(cp, '@'); idx > 0 && idx < len(cp)-1 {
				s.instances.ObserveRemotePlugin(epID, cp[:idx], cp[idx+1:], now)
			}
		}
	}

	s.mu.Lock()
	if s.resetEpoch == completedEpoch {
		s.endpointID = epID
		if envelope.ValidCipherSuite(suite) {
			s.activeSuite = suite
		}
		s.caps = ec.Clone()
		s.preferredSuites = selectNegotiatedSuites(s.preferredSuites, ec.Capabilities.CipherSuites, suite)
		s.cfg.PreferredSuites = append([]envelope.CipherSuite(nil), s.preferredSuites...)
	}
	snap := ec.Clone()
	s.mu.Unlock()
	return snap
}

func (s *endpointSession) Handshake(ctx context.Context) (*handshake.EndpointCapabilities, error) {
	if s.isRevoked() {
		return nil, &SessionError{Code: ErrCodeSiteRevoked, Message: "site has been revoked"}
	}

	s.mu.Lock()
	activeMux := s.muxSess
	epID := s.endpointID
	startEpoch := s.resetEpoch
	s.mu.Unlock()

	// Fast path: probe over active NNEP/4.0 mux StreamID=0 in 1 RTT without opening a new TCP/WS connection.
	if activeMux != nil && !activeMux.IsClosed() {
		muxReq, encErr := ntlv.EncodeMap(map[string]any{
			"op":  "handshake",
			"ver": int32(envelope.ProtocolVer),
		})
		if encErr == nil {
			_, respPlain, muxErr := activeMux.ExchangeUnary(ctx, envelope.ModeUnaryRPC, 0, muxReq)
			if muxErr == nil {
				if ec, decErr := handshake.DecodeResponse(respPlain); decErr == nil && ec.Runtime.Language != "" {
					return s.recordHandshakeCapabilities(epID, activeMux.CipherSuite(), startEpoch, ec), nil
				}
			} else {
				if s.isRevoked() || errors.Is(muxErr, mux.ErrSessionRevoked) {
					return nil, &SessionError{Code: ErrCodeSiteRevoked, Message: "site has been revoked"}
				}
				if ctx.Err() != nil {
					return nil, normalizeTransportError(ctx.Err())
				}
				s.closeMuxIf(activeMux)
				if s.unary == nil {
					return nil, normalizeTransportError(muxErr)
				}
			}
		}
	}

	reqBytes, err := handshake.EncodeRequest()
	if err != nil {
		return nil, err
	}
	respHdr, respPlain, err := s.exchangeRaw(ctx, envelope.ModeHandshake, 0, reqBytes)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	completedEpoch := s.resetEpoch
	s.mu.Unlock()
	ec, err := handshake.DecodeResponse(respPlain)
	if err != nil {
		return nil, err
	}
	return s.recordHandshakeCapabilities(respHdr.EndpointID, respHdr.CipherSuite, completedEpoch, ec), nil
}

func (s *endpointSession) OpenStream(ctx context.Context, target string, args map[string]any) (*mux.Stream, error) {
	if s.isRevoked() {
		return nil, &SessionError{Code: ErrCodeSiteRevoked, Message: "site has been revoked"}
	}
	if s.dubboOnly {
		return nil, dubboStreamUnsupportedError()
	}

	s.mu.Lock()
	existing := s.muxSess
	manual := s.manualUpgraded
	preferred := s.preferredStreamMode
	epID := s.endpointID
	s.mu.Unlock()
	if existing != nil && !existing.IsClosed() {
		return existing.OpenStream(ctx, target, args)
	}
	if !manual {
		return nil, &SessionError{
			Code:    ErrCodeStreamNotUpgraded,
			Message: "stream transport not upgraded; using unary HTTP or manual upgrade required",
		}
	}
	caps, err := s.Capabilities(ctx)
	if err != nil {
		return nil, err
	}
	if !caps.Capabilities.StreamStaged || !s.instances.IsStreamStaged(epID) {
		return nil, &SessionError{
			Code:    ErrCodeStreamNotUpgraded,
			Message: "endpoint instance stream extension is not staged; manual upgrade required",
		}
	}
	muxSess, _, err := s.EnsureStreamSession(ctx, EnsureStreamOptions{
		PreferredMode:  preferred,
		AllowAutoStage: false,
		RecordCooldown: true,
	})
	if err != nil {
		return nil, err
	}
	return muxSess.OpenStream(ctx, target, args)
}

// EnsureStreamSession unifies manual transport upgrade and tunnel hop session preparation.
// It performs singleflight idempotent staging, persistent NNEP/4.0 carrier dial, MUX_HELLO
// negotiation, optional POLICY_SYNC push, and automatic re-staging on BootInstanceID change.
func (s *endpointSession) EnsureStreamSession(ctx context.Context, opts EnsureStreamOptions) (*mux.Session, handshake.TransportMode, error) {
	if s.isRevoked() {
		return nil, handshake.TransportUnaryHTTP, &SessionError{Code: ErrCodeSiteRevoked, Message: "site has been revoked"}
	}
	if s.dubboOnly {
		return nil, handshake.TransportUnaryHTTP, dubboStreamUnsupportedError()
	}
	if err := validatePreferredStreamMode(opts.PreferredMode); err != nil {
		return nil, handshake.TransportUnaryHTTP, err
	}

	// Fast path: reuse an open, policy-synced mux session without contending on upgradeMu.
	s.mu.Lock()
	existing := s.muxSess
	existingMode := s.activeMode
	s.mu.Unlock()
	if existing != nil && !existing.IsClosed() && (opts.PreferredMode == "" || opts.PreferredMode == "auto" || opts.PreferredMode == existingMode) {
		if opts.RequireTunnel {
			if hello, ok := existing.NegotiatedHello(); ok && !hello.TunnelSupported() {
				return nil, handshake.TransportUnaryHTTP, &SessionError{
					Code:    ErrCodeTunnelUnsupported,
					Message: "endpoint mux engine does not support tunnel proxy streams",
				}
			}
		}
		if len(opts.PolicyPayload) < 2 || existing.AppliedPolicyEpoch() == binary.BigEndian.Uint16(opts.PolicyPayload[:2]) {
			return existing, existingMode, nil
		}
	}

	s.upgradeMu.Lock()
	defer s.upgradeMu.Unlock()

	if s.isRevoked() {
		return nil, handshake.TransportUnaryHTTP, &SessionError{Code: ErrCodeSiteRevoked, Message: "site has been revoked"}
	}

	s.mu.Lock()
	existing = s.muxSess
	existingMode = s.activeMode
	s.mu.Unlock()
	if existing != nil && !existing.IsClosed() && (opts.PreferredMode == "" || opts.PreferredMode == "auto" || opts.PreferredMode == existingMode) {
		if opts.RequireTunnel {
			if hello, ok := existing.NegotiatedHello(); ok && !hello.TunnelSupported() {
				return nil, handshake.TransportUnaryHTTP, &SessionError{
					Code:    ErrCodeTunnelUnsupported,
					Message: "endpoint mux engine does not support tunnel proxy streams",
				}
			}
		}
		if len(opts.PolicyPayload) >= 2 {
			wantEpoch := binary.BigEndian.Uint16(opts.PolicyPayload[:2])
			if existing.AppliedPolicyEpoch() != wantEpoch {
				if _, err := existing.SendPolicySync(ctx, opts.PolicyPayload); err != nil {
					return nil, handshake.TransportUnaryHTTP, err
				}
			}
		}
		return existing, existingMode, nil
	}

	caps, err := s.Capabilities(ctx)
	if err != nil {
		return nil, handshake.TransportUnaryHTTP, err
	}
	if caps == nil || !caps.Capabilities.MemoryResident {
		return nil, handshake.TransportUnaryHTTP, &SessionError{
			Code:    ErrCodeStreamUnsupported,
			Message: "endpoint is stateless and does not support persistent streams",
		}
	}
	if len(handshake.EffectiveStreamTransports(caps.Capabilities, nil, s.mgr.nowFunc())) == 0 {
		return nil, handshake.TransportUnaryHTTP, &SessionError{
			Code:    ErrCodeStreamUnsupported,
			Message: "endpoint has no stream transport capability",
		}
	}

	s.mu.Lock()
	epID := s.endpointID
	s.mu.Unlock()

	alreadyStaged := caps.Capabilities.StreamStaged && s.instances.IsStreamStaged(epID)
	if !alreadyStaged {
		if !opts.AllowAutoStage {
			return nil, handshake.TransportUnaryHTTP, &SessionError{
				Code:    ErrCodeProxyHopNotStaged,
				Message: "endpoint stream extension is not staged",
			}
		}
		caps, err = s.stageStreamExtensionLocked(ctx, caps)
		if err != nil {
			return nil, handshake.TransportUnaryHTTP, err
		}
	}

	muxSess, mode, err := s.dialMuxSessionLocked(ctx, caps, opts)
	if err != nil && alreadyStaged && opts.AllowAutoStage && s.unary != nil && ctx.Err() == nil && hasLocalStreamBundle(caps.Capabilities.HostTrack, caps.Capabilities.RuntimeTier) {
		if refreshedCaps, refreshErr := s.refreshStreamExtensionLocked(ctx, caps); refreshErr == nil {
			s.mu.Lock()
			s.cooldowns = handshake.LinkCooldowns{}
			s.mu.Unlock()
			caps = refreshedCaps
			muxSess, mode, err = s.dialMuxSessionLocked(ctx, caps, opts)
		}
	}
	if err != nil {
		return nil, handshake.TransportUnaryHTTP, err
	}
	if muxSess.IsClosed() {
		s.closeMuxIf(muxSess)
		return nil, handshake.TransportUnaryHTTP, &SessionError{
			Code:    ErrCodeStreamUnsupported,
			Message: "stream session closed immediately after upgrade",
		}
	}

	s.mu.Lock()
	if opts.RecordCooldown {
		s.manualUpgraded = true
		s.preferredStreamMode = opts.PreferredMode
	}
	s.mu.Unlock()
	return muxSess, mode, nil
}

func (s *endpointSession) dialMuxSessionLocked(ctx context.Context, caps *handshake.EndpointCapabilities, opts EnsureStreamOptions) (*mux.Session, handshake.TransportMode, error) {
	now := s.mgr.nowFunc()
	s.mu.Lock()
	candidates := handshake.EffectiveStreamTransports(caps.Capabilities, &s.cooldowns, now)
	if opts.PreferredMode != "" && opts.PreferredMode != "auto" {
		candidates = nil
		if streamCapabilityAvailable(caps.Capabilities, opts.PreferredMode) && !s.cooldowns.IsBlocked(opts.PreferredMode, now) {
			candidates = []handshake.TransportMode{opts.PreferredMode}
		}
	}
	epID := s.endpointID
	s.mu.Unlock()

	if len(candidates) == 0 {
		return nil, handshake.TransportUnaryHTTP, &SessionError{
			Code:    ErrCodeStreamUnsupported,
			Message: "no stream carrier currently available",
		}
	}

	localHello := mux.DefaultControllerMuxHello()
	if opts.LocalHello != nil {
		localHello = *opts.LocalHello
	}

	var lastErr error
	var capacityRejected bool
	attemptTimeout := s.streamAttemptTimeout()
	for _, mode := range candidates {
		modeHello := localHello
		if mode == handshake.TransportWebSocket && opts.LocalHello == nil {
			modeHello.Flags |= mux.MuxHelloFlagCoalescedFrames
		}
		sc, err := s.buildStreamCarrier(mode, epID, caps, modeHello.Encode(), opts.PolicyPayload)
		if err != nil {
			lastErr = err
			continue
		}
		if opts.RequireTunnel && sc.MaxFrameBytes() <= carrier.MinTunnelCarrierFrameBytes {
			capacityRejected = true
			lastErr = &SessionError{
				Code:    carrier.ErrCodeCarrierCapacityTooSmall,
				Message: fmt.Sprintf("stream carrier %s max frame %d bytes is insufficient for tunnel proxy", mode, sc.MaxFrameBytes()),
			}
			continue
		}

		dialCtx, cancelDial := context.WithTimeout(ctx, attemptTimeout)
		dialed, dialErr := sc.Dial(dialCtx)
		cancelDial()
		if dialErr != nil {
			lastErr = dialErr
			if opts.RecordCooldown && ctx.Err() == nil {
				s.mu.Lock()
				s.cooldowns.Block(mode, s.mgr.nowFunc().Add(s.mgr.proxyCooldownTTL))
				s.mu.Unlock()
			}
			continue
		}

		idleTimeout := mux.DefaultIdleTimeout
		if mode != handshake.TransportHTTPDuplex {
			idleTimeout = DefaultAsyncIdleTimeout
		}

		muxSess, err := mux.NewSession(dialed.Transport, mux.Config{
			Role:              mux.RoleClient,
			Codec:             dialed.Codec,
			LocalHello:        &modeHello,
			CarrierMaxFrame:   sc.MaxFrameBytes(),
			IdleTimeout:       idleTimeout,
			KeepaliveInterval: mux.DefaultKeepaliveInterval,
			CheckRevoked: func() bool {
				return s.isRevoked()
			},
		})
		if err != nil {
			_ = dialed.Transport.Close()
			lastErr = err
			continue
		}

		var effHello mux.MuxHello
		if dialed.PeerMuxHello != nil {
			effHello = muxSess.ApplyInlineMuxHello(modeHello, *dialed.PeerMuxHello)
		} else {
			helloCtx, cancelHello := context.WithTimeout(ctx, attemptTimeout)
			var helloErr error
			effHello, helloErr = muxSess.ExchangeMuxHello(helloCtx, modeHello)
			cancelHello()
			if helloErr != nil {
				_ = muxSess.Close()
				lastErr = helloErr
				if opts.RecordCooldown && ctx.Err() == nil {
					s.mu.Lock()
					s.cooldowns.Block(mode, s.mgr.nowFunc().Add(s.mgr.proxyCooldownTTL))
					s.mu.Unlock()
				}
				continue
			}
		}

		if opts.RequireTunnel && !effHello.TunnelSupported() {
			_ = muxSess.Close()
			return nil, handshake.TransportUnaryHTTP, &SessionError{
				Code:    ErrCodeTunnelUnsupported,
				Message: "endpoint mux engine does not support tunnel proxy streams",
			}
		}

		if len(opts.PolicyPayload) > 0 {
			if dialed.HasPolicyEpoch {
				muxSess.SetAppliedPolicyEpoch(dialed.PolicyEpoch)
			} else if _, pErr := muxSess.SendPolicySync(ctx, opts.PolicyPayload); pErr != nil {
				_ = muxSess.Close()
				return nil, handshake.TransportUnaryHTTP, pErr
			}
		}

		var toClose *mux.Session
		var zeroEP [envelope.EndpointIDSize]byte
		var zeroSub [envelope.WorkerSubIDSize]byte
		s.mu.Lock()
		toClose = s.muxSess
		s.muxSess = muxSess
		s.activeMode = mode
		s.activeSuite = dialed.Suite
		if dialed.EndpointID != zeroEP {
			if dialed.EndpointID != s.endpointID {
				s.endpointID = dialed.EndpointID
				if s.caps != nil {
					s.caps.BootInstanceID = s.instances.BootInstanceID(dialed.EndpointID)
					s.caps.Capabilities.StreamStaged = true
				}
			} else if bytes.Equal(dialed.EndpointID[envelope.SiteBaseIDSize:], zeroSub[:]) && s.caps != nil {
				s.caps.BootInstanceID = ""
			}
		}
		s.mu.Unlock()
		if toClose != nil && toClose != muxSess {
			_ = toClose.Close()
		}
		return muxSess, mode, nil
	}

	if capacityRejected {
		return nil, handshake.TransportUnaryHTTP, lastErr
	}
	return nil, handshake.TransportUnaryHTTP, &SessionError{
		Code:    ErrCodeStreamUnsupported,
		Message: fmt.Sprintf("all stream carriers failed: %v", lastErr),
		Err:     lastErr,
	}
}

func (s *endpointSession) streamAttemptTimeout() time.Duration {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cfg.Timeout <= 0 {
		return carrier.DefaultTimeout
	}
	return s.cfg.Timeout
}

func (s *endpointSession) UpgradeTransport(ctx context.Context, preferred handshake.TransportMode) (handshake.TransportMode, error) {
	_, mode, err := s.EnsureStreamSession(ctx, EnsureStreamOptions{
		PreferredMode:  preferred,
		AllowAutoStage: true,
		RecordCooldown: true,
	})
	return mode, err
}

func hasLocalStreamBundle(hostTrack string, runtimeTier uint8) bool {
	_, err := StreamExtensionResolver(hostTrack, runtimeTier)
	return err == nil
}

func (s *endpointSession) stageStreamExtensionLocked(ctx context.Context, caps *handshake.EndpointCapabilities) (*handshake.EndpointCapabilities, error) {
	if s.dubboOnly {
		return nil, dubboStreamUnsupportedError()
	}
	if s.unary == nil {
		return nil, &SessionError{Code: ErrCodeStreamUnsupported, Message: "transport staging requires a unary HTTP carrier"}
	}
	bundle, err := StreamExtensionResolver(caps.Capabilities.HostTrack, caps.Capabilities.RuntimeTier)
	if err != nil {
		return nil, &SessionError{Code: ErrCodeStreamUnsupported, Message: err.Error(), Err: err}
	}
	args := map[string]any{
		"op":          "transport_stage",
		"mux_payload": bundle.MuxPayload,
		"mux_sha256":  sha256Sum(bundle.MuxPayload),
	}
	if bundle.MuxClass != "" {
		args["mux_class"] = bundle.MuxClass
	}
	if len(bundle.BridgePayload) > 0 {
		args["bridge_payload"] = bundle.BridgePayload
		args["bridge_sha256"] = sha256Sum(bundle.BridgePayload)
		args["bridge_class"] = bundle.BridgeClass
	}
	respHdr, response, err := s.transportRPC(ctx, args)
	if err != nil {
		return nil, err
	}
	staged, _ := ntlv.GetBool(response, "stream_staged")
	if !staged {
		return nil, &SessionError{Code: ErrCodeStreamUnsupported, Message: "endpoint did not activate its stream extension"}
	}
	now := s.mgr.nowFunc()
	bootID, _ := ntlv.GetString(response, "boot_instance_id")
	s.observeEndpoint(respHdr.EndpointID, bootID, now)
	s.instances.SetStreamStaged(respHdr.EndpointID, true, now)
	s.mu.Lock()
	s.endpointID = respHdr.EndpointID
	if s.caps == nil {
		s.caps = caps.Clone()
	}
	if s.caps == nil {
		s.caps = &handshake.EndpointCapabilities{}
	}
	s.caps.Capabilities.StreamStaged = true
	if rawCaps, ok := ntlv.GetMap(response, "capabilities"); ok {
		s.caps.Capabilities.WebSocketUpgrade, _ = ntlv.GetBool(rawCaps, "websocket_upgrade")
		s.caps.Capabilities.HTTP2Trailers, _ = ntlv.GetBool(rawCaps, "http2_trailers")
		s.caps.Capabilities.ChunkedStreaming, _ = ntlv.GetBool(rawCaps, "chunked_streaming")
		s.caps.Capabilities.HostTrack, _ = ntlv.GetString(rawCaps, "host_track")
	}
	updated := s.caps.Clone()
	s.mu.Unlock()
	return updated, nil
}

func (s *endpointSession) refreshStreamExtensionLocked(ctx context.Context, caps *handshake.EndpointCapabilities) (*handshake.EndpointCapabilities, error) {
	if s.dubboOnly {
		return nil, dubboStreamUnsupportedError()
	}
	s.closeMux()
	respHdr, response, err := s.transportRPC(ctx, map[string]any{"op": "transport_unstage"})
	if err != nil {
		return nil, err
	}
	staged, _ := ntlv.GetBool(response, "stream_staged")
	if staged {
		return nil, &SessionError{Code: ErrCodeStreamUnsupported, Message: "endpoint stream extension is still staged"}
	}
	now := s.mgr.nowFunc()
	s.mu.Lock()
	epID := s.endpointID
	if s.caps != nil {
		s.caps.Capabilities.StreamStaged = false
	}
	s.mu.Unlock()
	s.instances.SetStreamStaged(epID, false, now)
	s.instances.SetStreamStaged(respHdr.EndpointID, false, now)
	return s.stageStreamExtensionLocked(ctx, caps)
}

func (s *endpointSession) DowngradeTransport(ctx context.Context) error {
	if s.isRevoked() {
		return &SessionError{Code: ErrCodeSiteRevoked, Message: "site has been revoked"}
	}
	if s.dubboOnly {
		return dubboStreamUnsupportedError()
	}
	s.upgradeMu.Lock()
	defer s.upgradeMu.Unlock()
	s.mu.Lock()
	s.manualUpgraded = false
	s.preferredStreamMode = ""
	epID := s.endpointID
	s.mu.Unlock()
	s.closeMux()
	if s.unary == nil {
		return nil
	}
	respHdr, response, err := s.transportRPC(ctx, map[string]any{"op": "transport_unstage"})
	if err != nil {
		return err
	}
	staged, _ := ntlv.GetBool(response, "stream_staged")
	if staged {
		return &SessionError{Code: ErrCodeStreamUnsupported, Message: "endpoint stream extension is still staged"}
	}
	now := s.mgr.nowFunc()
	s.instances.SetStreamStaged(epID, false, now)
	s.instances.SetStreamStaged(respHdr.EndpointID, false, now)
	s.mu.Lock()
	if s.caps != nil {
		s.caps.Capabilities.StreamStaged = false
	}
	s.mu.Unlock()
	return nil
}

func dubboStreamUnsupportedError() *SessionError {
	return &SessionError{
		Code:    ErrCodeStreamUnsupported,
		Message: "Dubbo connections support unary requests only",
	}
}

func (s *endpointSession) transportRPC(ctx context.Context, args map[string]any) (envelope.Header, map[string]any, error) {
	respHdr, response, err := s.exchangeTransportRPC(ctx, args)
	if err != nil {
		return envelope.Header{}, nil, err
	}
	status, _ := ntlv.GetString(response, "status")
	if status == "error" {
		code, _ := ntlv.GetString(response, "error_code")
		if code == "" {
			code = ErrCodeStreamUnsupported
		}
		message, _ := ntlv.GetString(response, "error_detail")
		return envelope.Header{}, nil, &SessionError{Code: code, Message: message}
	}
	return respHdr, response, nil
}

func sha256Sum(payload []byte) []byte {
	digest := sha256.Sum256(payload)
	return digest[:]
}

func streamCapabilityAvailable(caps handshake.Capabilities, mode handshake.TransportMode) bool {
	switch mode {
	case handshake.TransportWebSocket:
		return caps.WebSocketUpgrade
	case handshake.TransportGRPC:
		return caps.HTTP2Trailers
	case handshake.TransportHTTPDuplex:
		return caps.ChunkedStreaming
	default:
		return false
	}
}

func validatePreferredStreamMode(mode handshake.TransportMode) error {
	if mode == "" || mode == "auto" || streamCapabilityAvailable(handshake.Capabilities{
		WebSocketUpgrade: true,
		HTTP2Trailers:    true,
		ChunkedStreaming: true,
	}, mode) {
		return nil
	}
	return &SessionError{Code: ErrCodeStreamUnsupported, Message: fmt.Sprintf("unsupported preferred stream transport %q", mode)}
}

func (s *endpointSession) buildStreamCarrier(mode handshake.TransportMode, epID [envelope.EndpointIDSize]byte, caps *handshake.EndpointCapabilities, localMuxHello, policyPayload []byte) (carrier.StreamCarrier, error) {
	s.mu.Lock()
	cfg := s.cfg
	cfg.PreferredSuites = append([]envelope.CipherSuite(nil), s.cfg.PreferredSuites...)
	activeSuite := s.activeSuite
	s.mu.Unlock()
	cfg.EndpointID = epID
	cfg.Stack = s.stack
	cfg.LocalMuxHello = localMuxHello
	cfg.PolicyPayload = policyPayload
	cfg.PreferredSuites = prioritizeCipherSuite(cfg.PreferredSuites, activeSuite)
	if caps != nil && len(caps.Capabilities.CipherSuites) > 0 {
		suites := make([]envelope.CipherSuite, 0, len(caps.Capabilities.CipherSuites))
		for _, b := range caps.Capabilities.CipherSuites {
			if envelope.ValidCipherSuite(envelope.CipherSuite(b)) {
				suites = append(suites, envelope.CipherSuite(b))
			}
		}
		if len(suites) > 0 {
			cfg.PreferredSuites = prioritizeCipherSuite(suites, activeSuite)
		}
	}
	switch mode {
	case handshake.TransportWebSocket:
		return carrier.NewWebSocketCarrier(cfg)
	case handshake.TransportGRPC:
		return carrier.NewGRPCStreamCarrier(cfg, false)
	case handshake.TransportHTTPDuplex:
		return carrier.NewHTTPDuplexCarrier(cfg)
	default:
		return nil, fmt.Errorf("session: unsupported stream transport %q", mode)
	}
}

func prioritizeCipherSuite(suites []envelope.CipherSuite, primary envelope.CipherSuite) []envelope.CipherSuite {
	if !envelope.ValidCipherSuite(primary) {
		return suites
	}
	if !slices.Contains(suites, primary) {
		return suites
	}
	ordered := make([]envelope.CipherSuite, 0, len(suites)+1)
	ordered = append(ordered, primary)
	for _, suite := range suites {
		if envelope.ValidCipherSuite(suite) && suite != primary {
			ordered = append(ordered, suite)
		}
	}
	return ordered
}

func selectNegotiatedSuites(current []envelope.CipherSuite, server []uint8, active envelope.CipherSuite) []envelope.CipherSuite {
	serverSuites := make([]envelope.CipherSuite, 0, len(server))
	for _, raw := range server {
		suite := envelope.CipherSuite(raw)
		if envelope.ValidCipherSuite(suite) && !slices.Contains(serverSuites, suite) {
			serverSuites = append(serverSuites, suite)
		}
	}
	if len(serverSuites) == 0 {
		return prioritizeCipherSuite(current, active)
	}
	ordered := make([]envelope.CipherSuite, 0, len(serverSuites))
	for _, suite := range current {
		if slices.Contains(serverSuites, suite) && !slices.Contains(ordered, suite) {
			ordered = append(ordered, suite)
		}
	}
	for _, suite := range serverSuites {
		if !slices.Contains(ordered, suite) {
			ordered = append(ordered, suite)
		}
	}
	return prioritizeCipherSuite(ordered, active)
}

func (s *endpointSession) unaryRPC(ctx context.Context, payloadMap map[string]any) (envelope.Header, map[string]any, error) {
	return s.unaryRPCWithCarrier(ctx, 0, payloadMap, false)
}

func (s *endpointSession) unaryRPCWithCarrier(ctx context.Context, flags uint8, payloadMap map[string]any, unaryOnly bool) (envelope.Header, map[string]any, error) {
	reqBytes, err := ntlv.EncodeMap(payloadMap)
	if err != nil {
		return envelope.Header{}, nil, err
	}
	respHdr, respPlain, err := s.exchangeRawWithCarrier(ctx, envelope.ModeUnaryRPC, flags, reqBytes, unaryOnly)
	if err != nil {
		return envelope.Header{}, nil, err
	}
	respMap, err := ntlv.DecodeMap(respPlain)
	if err != nil {
		return envelope.Header{}, nil, err
	}
	return respHdr, respMap, nil
}

func (s *endpointSession) exchangeTransportRPC(ctx context.Context, args map[string]any) (envelope.Header, map[string]any, error) {
	return s.unaryRPCWithCarrier(ctx, 0, args, true)
}

func (s *endpointSession) exchangeRaw(ctx context.Context, mode, flags uint8, plaintext []byte) (envelope.Header, []byte, error) {
	return s.exchangeRawWithCarrier(ctx, mode, flags, plaintext, false)
}

func (s *endpointSession) exchangeRawWithCarrier(ctx context.Context, mode, flags uint8, plaintext []byte, unaryOnly bool) (envelope.Header, []byte, error) {
	if s.isRevoked() {
		return envelope.Header{}, nil, &SessionError{Code: ErrCodeSiteRevoked, Message: "site has been revoked"}
	}

	s.mu.Lock()
	activeMux := s.muxSess
	epID := s.endpointID
	suite := s.activeSuite
	preferredSuites := append([]envelope.CipherSuite(nil), s.preferredSuites...)
	s.mu.Unlock()
	suiteLocked := envelope.ValidCipherSuite(suite)
	candidates := []envelope.CipherSuite{suite}
	if !suiteLocked && mode == envelope.ModeHandshake {
		candidates = nil
		seen := make(map[envelope.CipherSuite]bool, 4)
		for _, candidate := range preferredSuites {
			if envelope.ValidCipherSuite(candidate) && !seen[candidate] {
				seen[candidate] = true
				candidates = append(candidates, candidate)
			}
		}
		if len(candidates) == 0 {
			candidates = []envelope.CipherSuite{
				envelope.SuiteAES128GCM,
				envelope.SuiteAES128CTRHMACSHA256,
				envelope.SuiteChaCha20HMACSHA256,
			}
		}
		suite = candidates[0]
	} else if !suiteLocked {
		if len(preferredSuites) > 0 && envelope.ValidCipherSuite(preferredSuites[0]) {
			suite = preferredSuites[0]
		} else {
			suite = envelope.DefaultCipherSuite
		}
		candidates = []envelope.CipherSuite{suite}
	}

	// StreamID=0 UnaryRPC over persistent NNEP/4.0 mux session (fall back to unary when
	// payload exceeds a small-frame carrier such as GET HTTPDuplex so plugin staging works).
	muxFits := activeMux != nil && (activeMux.CarrierMaxFrame() <= 0 || len(plaintext)+64 <= activeMux.CarrierMaxFrame())
	if activeMux != nil && !activeMux.IsClosed() && !unaryOnly && mode == envelope.ModeUnaryRPC && muxFits {
		var sessFlags uint8
		if flags&envelope.FlagGzip != 0 {
			sessFlags |= envelope.SessFlagGzip
		}
		if flags&envelope.FlagError != 0 {
			sessFlags |= envelope.SessFlagError
		}
		sessHdr, respPlain, err := activeMux.ExchangeUnary(ctx, envelope.ModeUnaryRPC, sessFlags, plaintext)
		if err == nil {
			mappedFlags := envelope.FlagResponse
			if sessHdr.Flags&envelope.SessFlagError != 0 {
				mappedFlags |= envelope.FlagError
			}
			if sessHdr.Flags&envelope.SessFlagGzip != 0 {
				mappedFlags |= envelope.FlagGzip
			}
			return envelope.Header{
				Version:     envelope.ProtocolVer,
				Mode:        sessHdr.Mode,
				Flags:       mappedFlags,
				CipherSuite: activeMux.CipherSuite(),
				EndpointID:  epID,
			}, respPlain, nil
		}
		if s.isRevoked() || errors.Is(err, mux.ErrSessionRevoked) {
			return envelope.Header{}, nil, &SessionError{Code: ErrCodeSiteRevoked, Message: "site has been revoked"}
		}
		if ctx.Err() != nil {
			return envelope.Header{}, nil, normalizeTransportError(ctx.Err())
		}
		s.closeMuxIf(activeMux)
		if s.unary == nil {
			return envelope.Header{}, nil, normalizeTransportError(err)
		}
	}

	if s.unary == nil {
		return envelope.Header{}, nil, errors.New("session: unary carrier not configured")
	}

	sendFlags := flags
	sendPlain := plaintext
	if mode == envelope.ModeUnaryRPC && (sendFlags&(envelope.FlagBootstrap|envelope.FlagGzip)) == 0 && len(sendPlain) >= envelope.MinGzipBytes && s.supportsStatelessGzip() {
		if comp, ok := envelope.TryCompressGzipAdaptive(sendPlain); ok {
			sendPlain = comp
			sendFlags |= envelope.FlagGzip
		}
	}

	nowUnix := uint32(s.mgr.nowFunc().Unix())
	var (
		respWire []byte
		traceID  [envelope.TraceIDSize]byte
		err      error
	)
	for idx, candidate := range candidates {
		nonce, nErr := envelope.MakeStatelessNonce(nowUnix)
		if nErr != nil {
			return envelope.Header{}, nil, nErr
		}
		traceID, err = envelope.NewTraceID()
		if err != nil {
			return envelope.Header{}, nil, err
		}
		reqWire, pErr := envelope.PackFrame(s.keys, envelope.Header{
			Mode:        mode,
			Flags:       sendFlags,
			CipherSuite: candidate,
			EndpointID:  epID,
			Nonce:       nonce,
			TraceID:     traceID,
		}, sendPlain)
		if pErr != nil {
			return envelope.Header{}, nil, pErr
		}
		respWire, err = s.unary.Exchange(ctx, reqWire)
		if err == nil {
			suite = candidate
			break
		}
		if suiteLocked || idx+1 >= len(candidates) || ctx.Err() != nil {
			return envelope.Header{}, nil, normalizeTransportError(err)
		}
		if !isSuiteProbeRetryable(err) {
			return envelope.Header{}, nil, normalizeTransportError(err)
		}
	}
	if err != nil {
		return envelope.Header{}, nil, normalizeTransportError(err)
	}

	respHdr, respPlain, err := envelope.UnpackFrame(s.keys, respWire, envelope.UnpackOptions{
		ExpectResponse: true,
		NowUnix:        uint32(s.mgr.nowFunc().Unix()),
		ReplayCache:    s.replay,
	})
	if err != nil {
		return envelope.Header{}, nil, err
	}
	if respHdr.TraceID != traceID {
		return envelope.Header{}, nil, errors.New("session: response trace_id mismatch")
	}
	if (respHdr.Flags&envelope.FlagGzip) != 0 && (respHdr.Flags&envelope.FlagBootstrap) == 0 && len(respPlain) > 0 {
		decomp, gErr := envelope.DecompressGzipLimited(respPlain, envelope.MaxFramePayloadBytes)
		if gErr != nil {
			return envelope.Header{}, nil, gErr
		}
		respPlain = decomp
	}
	if !suiteLocked {
		confirmed := suite
		if envelope.ValidCipherSuite(respHdr.CipherSuite) {
			confirmed = respHdr.CipherSuite
		}
		s.mu.Lock()
		if !envelope.ValidCipherSuite(s.activeSuite) {
			s.activeSuite = confirmed
		}
		s.mu.Unlock()
	}
	return respHdr, respPlain, nil
}

func isSuiteProbeRetryable(err error) bool {
	if err == nil {
		return false
	}
	if trErr, ok := errors.AsType[*carrier.TransportError](err); ok {
		switch trErr.Code {
		case carrier.ErrCodeProtocolError, carrier.ErrCodeHTTPStatus:
			if trErr.HTTPStatus == 0 || trErr.HTTPStatus == http.StatusOK || trErr.HTTPStatus == http.StatusAccepted {
				return true
			}
			// Tiered connectors and standalone stubs (e.g. PHP < 7.1 returning decoy 404)
			// reject frames of an unsupported cipher suite before authentication, so
			// these HTTP statuses must continue suite probing.
			return trErr.HTTPStatus == http.StatusBadRequest ||
				trErr.HTTPStatus == http.StatusUnauthorized ||
				trErr.HTTPStatus == http.StatusForbidden ||
				trErr.HTTPStatus == http.StatusNotFound
		default:
			return false
		}
	}
	return false
}

func lastIndexByte(s string, b byte) int {
	for i := len(s) - 1; i >= 0; i-- {
		if s[i] == b {
			return i
		}
	}
	return -1
}
