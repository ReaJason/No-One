package tunnel

import (
	"context"
	"fmt"
	"strings"
	"time"

	"noone/internal/comm/mux"
)

func (m *Manager) OpenReverseBind(
	ctx context.Context,
	hopSiteID string,
	req mux.BindOpenRequest,
	onAccept func(*mux.Stream),
) (mux.BindAckResponse, *mux.Session, uint32, error) {
	settings := m.Settings()
	if m.provider == nil {
		return mux.BindAckResponse{}, nil, 0, &Error{Code: CodeProxySiteNotFound, Message: "topology provider not configured"}
	}
	hop, ok := m.provider.ResolveHop(hopSiteID)
	if !ok || hop == nil {
		return mux.BindAckResponse{}, nil, 0, &Error{Code: CodeProxySiteNotFound, Message: fmt.Sprintf("proxy site %q not found", hopSiteID)}
	}
	if hop.CycleDetected || hasCycle(hop.RouteChain) {
		return mux.BindAckResponse{}, nil, 0, &Error{Code: CodeProxyChainCycle, Message: "proxy route chain contains a cycle"}
	}
	if !hop.Available {
		return mux.BindAckResponse{}, nil, 0, &Error{Code: CodeProxySiteUnavailable, Message: fmt.Sprintf("proxy site %q is unavailable", hopSiteID)}
	}
	rtLower := strings.ToLower(strings.TrimSpace(hop.Runtime))
	if rtLower == "php" || rtLower == "asp" {
		return mux.BindAckResponse{}, nil, 0, &Error{Code: CodeProxySiteUnsupported, Message: fmt.Sprintf("runtime %q cannot act as a tunnel proxy hop", hop.Runtime)}
	}
	if len(hop.RouteChain) > settings.MaxHopDepth {
		return mux.BindAckResponse{}, nil, 0, &Error{Code: CodeProxyChainTooDeep, Message: fmt.Sprintf("proxy chain depth %d exceeds max_hop_depth %d", len(hop.RouteChain), settings.MaxHopDepth)}
	}

	policy := hop.CompiledPolicy
	if policy == nil {
		policy = DefaultAllowAllPolicy(0)
	}
	connectTimeout := time.Duration(settings.DefaultConnectTimeoutMs) * time.Millisecond
	if connectTimeout <= 0 {
		connectTimeout = time.Duration(DefaultConnectTimeoutMs) * time.Millisecond
	}
	dialCtx, cancel := context.WithTimeout(ctx, connectTimeout)
	defer cancel()

	hs := m.getOrCreateHop(hop.SiteID)
	muxSess, _, err := m.ensureHopMuxSession(dialCtx, hs, hop, policy, settings.AutoUpgradeSiteProxy, false, connectTimeout)
	if err != nil {
		return mux.BindAckResponse{}, nil, 0, ErrorFromMuxReset(err)
	}
	if hello, hasHello := muxSess.NegotiatedHello(); hasHello && !hello.ReverseBindSupported() {
		return mux.BindAckResponse{}, nil, 0, &Error{
			Code:     CodeUnsupported,
			WireCode: mux.ResetCodeUnsupported,
			Message:  "remote endpoint does not support reverse bind",
		}
	}

	bindID := m.nextBindID.Add(1)
	if bindID == 0 {
		bindID = m.nextBindID.Add(1)
	}
	req.BindID = bindID
	if req.BindHost == "" {
		req.BindHost = "0.0.0.0"
	}

	if onAccept != nil {
		muxSess.RegisterReverseBindHandler(bindID, onAccept)
	}
	ack, err := muxSess.BindOpen(dialCtx, req)
	if err != nil {
		muxSess.UnregisterReverseBindHandler(bindID)
		return mux.BindAckResponse{}, nil, 0, ErrorFromMuxReset(err)
	}
	if !ack.OK {
		muxSess.UnregisterReverseBindHandler(bindID)
		msg := ack.ErrorMessage
		if msg == "" {
			msg = "remote reverse bind failed"
		}
		return ack, nil, 0, &Error{Code: CodeIOFailed, WireCode: mux.ResetCodeIOFailed, Message: msg}
	}
	return ack, muxSess, bindID, nil
}

func (m *Manager) CloseReverseBind(ctx context.Context, muxSess *mux.Session, bindID uint32) error {
	if muxSess == nil || bindID == 0 {
		return nil
	}
	muxSess.UnregisterReverseBindHandler(bindID)
	if muxSess.IsClosed() {
		return nil
	}
	closeCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	return muxSess.BindClose(closeCtx, bindID)
}
