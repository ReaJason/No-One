package mux

import (
	"context"
	"errors"

	"noone/internal/comm/envelope"
	"noone/internal/comm/ntlv"
)

// SendTunnelOpenAck emits an empty high-priority ModeStreamOpen|SessFlagResponse control frame
// confirming target TCP connection establishment without consuming stream data window bytes.
func (s *Session) SendTunnelOpenAck(streamID uint32) error {
	return s.enqueueControl(controlFrame{
		mode:     envelope.ModeStreamOpen,
		flags:    envelope.SessFlagResponse,
		streamID: streamID,
		highPrio: true,
	})
}

func (s *Session) OpenStream(ctx context.Context, target string, args map[string]any) (*Stream, error) {
	payload, err := EncodeGenericOpen(target, args)
	if err != nil {
		return nil, err
	}
	return s.openStreamInternal(ctx, StreamTargetGeneric, target, args, nil, payload)
}

func (s *Session) OpenTunnelStream(ctx context.Context, req TunnelOpenRequest) (*Stream, error) {
	payload, err := EncodeTunnelOpen(req)
	if err != nil {
		return nil, err
	}
	reqCopy := req
	return s.openStreamInternal(ctx, StreamTargetTunnel, "", nil, &reqCopy, payload)
}

func (s *Session) OpenPTYStream(ctx context.Context, req PtyOpenRequest) (*Stream, error) {
	payload, err := EncodePtyOpen(req)
	if err != nil {
		return nil, err
	}
	st, err := s.openStreamInternal(ctx, StreamTargetPTY, "cmd.pty", nil, nil, payload)
	if err != nil {
		return nil, err
	}
	reqCopy := req
	st.mu.Lock()
	st.ptyOpen = &reqCopy
	st.mu.Unlock()
	return st, nil
}

func (s *Session) OpenUDPTunnelStream(ctx context.Context, req UDPOpenRequest) (*Stream, error) {
	payload, err := EncodeUDPOpen(req)
	if err != nil {
		return nil, err
	}
	st, err := s.openStreamInternal(ctx, StreamTargetUDPTunnel, "", nil, nil, payload)
	if err != nil {
		return nil, err
	}
	reqCopy := req
	st.mu.Lock()
	st.udpOpen = &reqCopy
	st.mu.Unlock()
	return st, nil
}

func (s *Session) OpenReverseAcceptStream(ctx context.Context, info ReverseAcceptInfo) (*Stream, error) {
	payload, err := EncodeReverseAccept(info)
	if err != nil {
		return nil, err
	}
	st, err := s.openStreamInternal(ctx, StreamTargetReverseAccept, "", nil, nil, payload)
	if err != nil {
		return nil, err
	}
	infoCopy := info
	st.mu.Lock()
	st.reverseAccept = &infoCopy
	st.mu.Unlock()
	return st, nil
}

func (s *Session) RegisterReverseBindHandler(bindID uint32, fn func(*Stream)) {
	if s == nil || bindID == 0 || fn == nil {
		return
	}
	s.mu.Lock()
	if s.bindHandlers == nil {
		s.bindHandlers = make(map[uint32]func(*Stream))
	}
	s.bindHandlers[bindID] = fn
	s.mu.Unlock()
}

func (s *Session) UnregisterReverseBindHandler(bindID uint32) {
	if s == nil || bindID == 0 {
		return
	}
	s.mu.Lock()
	delete(s.bindHandlers, bindID)
	s.mu.Unlock()
}

func (s *Session) BindOpen(ctx context.Context, req BindOpenRequest) (BindAckResponse, error) {
	if req.BindID == 0 {
		return BindAckResponse{}, errors.New("mux: bind_id must be non-zero")
	}
	if req.BindHost == "" {
		req.BindHost = "0.0.0.0"
	}
	if err := ValidateTunnelHost(req.BindHost); err != nil {
		return BindAckResponse{}, err
	}
	body, err := ntlv.EncodeMap(map[string]any{
		"op":            "bind_open",
		"bind_id":       int64(req.BindID),
		"bind_host":     req.BindHost,
		"bind_port":     int32(req.BindPort),
		"target_host":   req.TargetHost,
		"target_port":   int32(req.TargetPort),
		"single_accept": req.SingleAccept,
	})
	if err != nil {
		return BindAckResponse{}, err
	}
	_, respPlain, err := s.ExchangeUnary(ctx, envelope.ModeUnaryRPC, 0, body)
	if err != nil {
		return BindAckResponse{}, err
	}
	respMap, err := ntlv.DecodeMap(respPlain)
	if err != nil {
		return BindAckResponse{}, err
	}
	ack := BindAckResponse{
		BindID: req.BindID,
	}
	if v, ok := ntlv.GetInt64(respMap, "bind_id"); ok && v > 0 {
		ack.BindID = uint32(v)
	}
	if v, ok := ntlv.GetBool(respMap, "ok"); ok {
		ack.OK = v
	} else {
		op, _ := ntlv.GetString(respMap, "op")
		st, _ := ntlv.GetString(respMap, "status")
		if st == "ok" && op == "bind_ack" {
			ack.OK = true
		}
	}
	ack.BoundHost, _ = ntlv.GetString(respMap, "bound_host")
	if v, ok := ntlv.GetInt64(respMap, "bound_port"); ok && v >= 0 && v <= 65535 {
		ack.BoundPort = uint16(v)
	}
	ack.ErrorCode, _ = ntlv.GetString(respMap, "error_code")
	ack.ErrorMessage, _ = ntlv.GetString(respMap, "error_message")
	if ack.ErrorMessage == "" {
		ack.ErrorMessage, _ = ntlv.GetString(respMap, "error_detail")
	}
	if !ack.OK && ack.ErrorMessage == "" {
		ack.ErrorMessage = ack.ErrorCode
	}
	return ack, nil
}

func (s *Session) BindClose(ctx context.Context, bindID uint32) error {
	if bindID == 0 {
		return errors.New("mux: bind_id must be non-zero")
	}
	body, err := ntlv.EncodeMap(map[string]any{
		"op":      "bind_close",
		"bind_id": int64(bindID),
	})
	if err != nil {
		return err
	}
	_, _, err = s.ExchangeUnary(ctx, envelope.ModeUnaryRPC, 0, body)
	return err
}

func (s *Session) openStreamInternal(ctx context.Context, targetType uint8, target string, args map[string]any, tunnelReq *TunnelOpenRequest, payload []byte) (*Stream, error) {
	if s.cfg.CheckRevoked != nil && s.cfg.CheckRevoked() {
		_ = s.closeWithErr(ErrSessionRevoked)
		return nil, ErrSessionRevoked
	}
	if s.IsClosed() {
		return nil, s.sessionErr()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	s.mu.Lock()
	if s.IsClosed() {
		s.mu.Unlock()
		return nil, s.sessionErr()
	}
	if len(s.streams) >= s.maxTotalStreams {
		s.mu.Unlock()
		return nil, ErrMaxStreams
	}
	isTunnelSlot := targetType == StreamTargetTunnel || targetType == StreamTargetUDPTunnel || targetType == StreamTargetReverseAccept
	if isTunnelSlot {
		maxTunnel := min(s.maxTunnelStreams, s.maxTotalStreams-s.reservedAdmin)
		if s.activeTunnelCnt >= maxTunnel {
			s.mu.Unlock()
			return nil, ErrMaxStreams
		}
	}
	initWin := s.initialWindow
	maxWin := s.maxWindow
	if !s.tryReserveRecvBudget(initWin) {
		s.mu.Unlock()
		return nil, ErrBusy
	}
	id := s.nextStreamID
	s.nextStreamID += 2
	st := newStream(s, id, targetType, target, args, tunnelReq, initWin, maxWin)
	s.streams[id] = st
	if isTunnelSlot {
		s.activeTunnelCnt++
	}
	s.stopIdleTimerLocked()
	s.mu.Unlock()

	if err := s.enqueueControlWait(ctx, controlFrame{
		mode:     envelope.ModeStreamOpen,
		streamID: id,
		payload:  payload,
		highPrio: true,
	}); err != nil {
		st.cleanupAndRemove()
		return nil, err
	}
	return st, nil
}

func (s *Session) AcceptStream(ctx context.Context) (*Stream, error) {
	select {
	case st := <-s.acceptCh:
		return st, nil
	case <-s.closedCh:
		return nil, s.sessionErr()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (s *Session) removeStream(id uint32, isTunnel bool) {
	s.mu.Lock()
	if _, existed := s.streams[id]; existed {
		delete(s.streams, id)
		if isTunnel && s.activeTunnelCnt > 0 {
			s.activeTunnelCnt--
		}
	}
	if len(s.streams) == 0 && len(s.pendingUnary) == 0 && !s.IsClosed() {
		s.armIdleTimerLocked()
	}
	s.mu.Unlock()
}
