package mux

import (
	"context"
	"encoding/binary"

	"noone/internal/comm/envelope"
)

func (s *Session) ExchangeMuxHello(ctx context.Context, local MuxHello) (MuxHello, error) {
	if s.cfg.CheckRevoked != nil && s.cfg.CheckRevoked() {
		_ = s.closeWithErr(ErrSessionRevoked)
		return MuxHello{}, ErrSessionRevoked
	}
	if s.IsClosed() {
		return MuxHello{}, s.sessionErr()
	}

	respCh := make(chan muxHelloResponse, 1)
	s.mu.Lock()
	if s.IsClosed() {
		s.mu.Unlock()
		return MuxHello{}, s.sessionErr()
	}
	s.pendingHello = respCh
	s.stopIdleTimerLocked()
	s.mu.Unlock()

	defer func() {
		s.mu.Lock()
		if s.pendingHello == respCh {
			s.pendingHello = nil
		}
		if len(s.streams) == 0 && len(s.pendingUnary) == 0 && !s.IsClosed() {
			s.armIdleTimerLocked()
		}
		s.mu.Unlock()
	}()

	if err := s.enqueueControlWait(ctx, controlFrame{
		mode:     envelope.ModeMuxHello,
		streamID: 0,
		payload:  local.Encode(),
		highPrio: true,
	}); err != nil {
		return MuxHello{}, err
	}

	select {
	case resp := <-respCh:
		if resp.err != nil {
			return MuxHello{}, resp.err
		}
		eff := ReconcileMuxHello(local, resp.hello, s.cfg.CarrierMaxFrame)
		s.applyNegotiatedHello(eff)
		return eff, nil
	case <-s.closedCh:
		return MuxHello{}, s.sessionErr()
	case <-ctx.Done():
		return MuxHello{}, ctx.Err()
	}
}

func (s *Session) applyNegotiatedHello(eff MuxHello) {
	if ct, ok := s.transport.(CoalescingFrameTransport); ok {
		ct.SetCoalesceFrames((eff.Flags & MuxHelloFlagCoalescedFrames) != 0)
	}
	s.mu.Lock()
	s.negotiatedHello = eff
	s.helloNegotiated = true
	if eff.MaxTotalStreams > 0 {
		s.maxTotalStreams = int(eff.MaxTotalStreams)
	}
	if eff.ReservedAdminStreams > 0 {
		s.reservedAdmin = int(eff.ReservedAdminStreams)
	}
	if eff.MaxTunnelStreams > 0 {
		s.maxTunnelStreams = int(eff.MaxTunnelStreams)
	}
	if eff.InitialWindowBytes > 0 {
		s.initialWindow = int(eff.InitialWindowBytes)
	}
	if eff.MaxWindowBytes > 0 {
		s.maxWindow = int(eff.MaxWindowBytes)
	}
	if eff.MaxChunkBytes > 0 {
		s.effectiveChunk = int(eff.MaxChunkBytes)
	}
	s.mu.Unlock()
}

// SendPolicySync sends a binary POLICY_SYNC frame on StreamID=0 and waits for the 2B AppliedPolicyEpoch ACK.
func (s *Session) SendPolicySync(ctx context.Context, binaryPolicy []byte) (uint16, error) {
	if s.cfg.CheckRevoked != nil && s.cfg.CheckRevoked() {
		_ = s.closeWithErr(ErrSessionRevoked)
		return 0, ErrSessionRevoked
	}
	if s.IsClosed() {
		return 0, s.sessionErr()
	}

	respCh := make(chan policySyncResponse, 1)
	s.mu.Lock()
	if s.IsClosed() {
		s.mu.Unlock()
		return 0, s.sessionErr()
	}
	s.pendingPolicy = respCh
	s.stopIdleTimerLocked()
	s.mu.Unlock()

	defer func() {
		s.mu.Lock()
		if s.pendingPolicy == respCh {
			s.pendingPolicy = nil
		}
		if len(s.streams) == 0 && len(s.pendingUnary) == 0 && !s.IsClosed() {
			s.armIdleTimerLocked()
		}
		s.mu.Unlock()
	}()

	if err := s.enqueueControlWait(ctx, controlFrame{
		mode:     envelope.ModePolicySync,
		streamID: 0,
		payload:  append([]byte(nil), binaryPolicy...),
		highPrio: true,
	}); err != nil {
		return 0, err
	}

	select {
	case resp := <-respCh:
		if resp.err != nil {
			return 0, resp.err
		}
		s.mu.Lock()
		s.appliedPolicyEp = resp.epoch
		s.mu.Unlock()
		return resp.epoch, nil
	case <-s.closedCh:
		return 0, s.sessionErr()
	case <-ctx.Done():
		return 0, ctx.Err()
	}
}

// SendTunnelOpenAck emits an empty high-priority ModeStreamOpen|SessFlagResponse control frame
// confirming target TCP connection establishment without consuming stream data window bytes.

func (s *Session) SendKeepalive(ctx context.Context) error {
	return s.enqueueControlWait(ctx, controlFrame{
		mode:     envelope.ModeKeepalive,
		streamID: 0,
		highPrio: true,
		waitAck:  true,
	})
}

// ExchangeUnary sends a StreamID=0 ModeUnaryRPC frame carrying [4B ReqID BE][plaintext]
// and returns the correlated response header and payload.
func (s *Session) ExchangeUnary(ctx context.Context, mode, flags uint8, plaintext []byte) (envelope.SessionHeader, []byte, error) {
	if s.cfg.CheckRevoked != nil && s.cfg.CheckRevoked() {
		_ = s.closeWithErr(ErrSessionRevoked)
		return envelope.SessionHeader{}, nil, ErrSessionRevoked
	}
	if s.IsClosed() {
		return envelope.SessionHeader{}, nil, s.sessionErr()
	}

	reqID := s.nextReqID.Add(1)
	respCh := make(chan unaryResponse, 1)

	s.mu.Lock()
	if s.IsClosed() {
		s.mu.Unlock()
		return envelope.SessionHeader{}, nil, s.sessionErr()
	}
	s.pendingUnary[reqID] = respCh
	s.stopIdleTimerLocked()
	s.mu.Unlock()

	defer func() {
		s.mu.Lock()
		delete(s.pendingUnary, reqID)
		if len(s.streams) == 0 && len(s.pendingUnary) == 0 && !s.IsClosed() {
			s.armIdleTimerLocked()
		}
		s.mu.Unlock()
	}()

	framed := make([]byte, 4+len(plaintext))
	binary.BigEndian.PutUint32(framed[:4], reqID)
	copy(framed[4:], plaintext)

	sendFlags := flags & 0x0f
	if (sendFlags&envelope.SessFlagGzip) == 0 && s.streamGzipEnabled() && len(framed) >= envelope.MinGzipBytes {
		if comp, ok := envelope.TryCompressGzipAdaptive(framed); ok {
			framed = comp
			sendFlags |= envelope.SessFlagGzip
		}
	}

	if err := s.enqueueControlWait(ctx, controlFrame{
		mode:     mode,
		flags:    sendFlags,
		streamID: 0,
		payload:  framed,
		highPrio: true,
	}); err != nil {
		return envelope.SessionHeader{}, nil, err
	}

	select {
	case resp := <-respCh:
		return resp.hdr, resp.plain, resp.err
	case <-s.closedCh:
		return envelope.SessionHeader{}, nil, s.sessionErr()
	case <-ctx.Done():
		return envelope.SessionHeader{}, nil, ctx.Err()
	}
}
