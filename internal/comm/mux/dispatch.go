package mux

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"

	"noone/internal/comm/envelope"
	"noone/internal/comm/ntlv"
)

func (s *Session) readLoop() {
	defer s.wg.Done()
	slabTr, hasSlabTr := s.transport.(SlabFrameTransport)
	for {
		var (
			slab *envelope.Slab
			wire []byte
			err  error
		)
		if hasSlabTr {
			slab, wire, err = slabTr.ReadFrameSlab(s.ctx)
		} else {
			wire, err = s.transport.ReadFrame(s.ctx)
		}
		if err != nil {
			if slab != nil {
				slab.Release()
			}
			if errors.Is(err, io.EOF) {
				err = io.ErrUnexpectedEOF
			}
			_ = s.closeWithErr(err)
			return
		}
		if s.cfg.CheckRevoked != nil && s.cfg.CheckRevoked() {
			if slab != nil {
				slab.Release()
			}
			_ = s.closeWithErr(ErrSessionRevoked)
			return
		}

		hdr, plain, err := s.codec.OpenInPlace(wire)
		if err != nil {
			if slab != nil {
				slab.Release()
			}
			_ = s.closeWithErr(err)
			return
		}
		s.lastActivity.Store(s.cfg.NowFunc().UnixNano())
		if s.codec.NeedsReconnect() && s.cfg.OnReconnectNeeded != nil && s.reconnectSig.CompareAndSwap(false, true) {
			go s.cfg.OnReconnectNeeded()
		}

		if err := s.dispatchFrame(hdr, plain, slab); err != nil {
			_ = s.closeWithErr(err)
			return
		}
	}
}

func (s *Session) sendStreamReset(streamID uint32, code uint16, msg string) {
	_ = s.enqueueControl(controlFrame{
		mode:     envelope.ModeStreamReset,
		flags:    envelope.SessFlagError,
		streamID: streamID,
		payload:  EncodeReset(code, msg),
		highPrio: true,
	})
}

func (s *Session) dispatchFrame(hdr envelope.SessionHeader, plain []byte, slab *envelope.Slab) error {
	defer func() {
		if slab != nil {
			slab.Release()
		}
	}()

	if hdr.StreamID == 0 {
		return s.dispatchControlFrame(hdr, plain)
	}

	switch hdr.Mode {
	case envelope.ModeStreamOpen:
		return s.dispatchStreamOpen(hdr, plain)
	case envelope.ModeStreamData:
		consumed := s.dispatchStreamData(hdr, plain, slab)
		if consumed {
			slab = nil
		}
		return nil
	case envelope.ModeStreamWindow:
		return s.dispatchStreamWindow(hdr, plain)
	case envelope.ModeStreamClose:
		if st := s.getStream(hdr.StreamID); st != nil {
			st.handleRemoteClose()
		}
		return nil
	case envelope.ModeStreamReset:
		s.dispatchStreamReset(hdr, plain)
		return nil
	default:
		return nil
	}
}

func (s *Session) dispatchControlFrame(hdr envelope.SessionHeader, plain []byte) error {
	switch hdr.Mode {
	case envelope.ModeKeepalive:
		return nil
	case envelope.ModeMuxHello:
		return s.dispatchMuxHello(plain)
	case envelope.ModePolicySync:
		return s.dispatchPolicySync(plain)
	case envelope.ModeUnaryRPC:
		return s.dispatchUnaryRPC(hdr, plain)
	default:
		return nil
	}
}

func (s *Session) dispatchMuxHello(plain []byte) error {
	peerHello, err := DecodeMuxHello(plain)
	if err != nil {
		return err
	}
	if s.cfg.Role == RoleClient {
		s.mu.Lock()
		ch := s.pendingHello
		s.pendingHello = nil
		s.mu.Unlock()
		if ch != nil {
			ch <- muxHelloResponse{hello: peerHello}
		}
		return nil
	}
	local := DefaultControllerMuxHello()
	if s.cfg.LocalHello != nil {
		local = *s.cfg.LocalHello
	}
	if _, ok := s.transport.(CoalescingFrameTransport); ok && s.cfg.LocalHello == nil {
		local.Flags |= MuxHelloFlagCoalescedFrames
	}
	if s.cfg.MuxHelloHandler != nil {
		var hErr error
		local, hErr = s.cfg.MuxHelloHandler(s.ctx, peerHello)
		if hErr != nil {
			return hErr
		}
	}
	eff := ReconcileMuxHello(local, peerHello, s.cfg.CarrierMaxFrame)
	s.applyNegotiatedHello(eff)
	return s.enqueueControl(controlFrame{
		mode:     envelope.ModeMuxHello,
		flags:    envelope.SessFlagResponse,
		streamID: 0,
		payload:  local.Encode(),
		highPrio: true,
	})
}

func (s *Session) dispatchPolicySync(plain []byte) error {
	if s.cfg.Role == RoleClient {
		if len(plain) < 2 {
			return errors.New("mux: truncated POLICY_SYNC ACK")
		}
		epoch := binary.BigEndian.Uint16(plain[0:2])
		s.mu.Lock()
		ch := s.pendingPolicy
		s.pendingPolicy = nil
		s.mu.Unlock()
		if ch != nil {
			ch <- policySyncResponse{epoch: epoch}
		}
		return nil
	}
	var appliedEpoch uint16
	if len(plain) >= 2 {
		appliedEpoch = binary.BigEndian.Uint16(plain[0:2])
	}
	if s.cfg.PolicySyncHandler != nil {
		var err error
		appliedEpoch, err = s.cfg.PolicySyncHandler(s.ctx, append([]byte(nil), plain...))
		if err != nil {
			return err
		}
	}
	s.mu.Lock()
	s.appliedPolicyEp = appliedEpoch
	s.mu.Unlock()
	var ack [2]byte
	binary.BigEndian.PutUint16(ack[:], appliedEpoch)
	return s.enqueueControl(controlFrame{
		mode:     envelope.ModePolicySync,
		flags:    envelope.SessFlagResponse,
		streamID: 0,
		payload:  ack[:],
		highPrio: true,
	})
}

func (s *Session) dispatchUnaryRPC(hdr envelope.SessionHeader, plain []byte) error {
	if (hdr.Flags & envelope.SessFlagGzip) != 0 {
		decomp, err := envelope.DecompressGzipLimited(plain, envelope.MaxFramePayloadBytes+4)
		if err != nil {
			return fmt.Errorf("mux: decompress StreamID=0 UnaryRPC: %w", err)
		}
		plain = decomp
		hdr.Flags &^= envelope.SessFlagGzip
	}
	if len(plain) < 4 {
		return errors.New("mux: truncated StreamID=0 UnaryRPC frame")
	}
	reqID := binary.BigEndian.Uint32(plain[:4])
	body := append([]byte(nil), plain[4:]...)
	if s.cfg.Role == RoleClient {
		s.mu.Lock()
		respCh, ok := s.pendingUnary[reqID]
		if ok {
			delete(s.pendingUnary, reqID)
		}
		s.mu.Unlock()
		if ok {
			respCh <- unaryResponse{hdr: hdr, plain: body}
		}
		return nil
	}
	if s.cfg.UnaryHandler == nil {
		return nil
	}
	reqMap, err := ntlv.DecodeMap(body)
	if err != nil {
		return err
	}
	s.wg.Go(func() {
		respMap, respFlags, hErr := s.cfg.UnaryHandler(s.ctx, reqMap)
		if hErr != nil {
			respMap = map[string]any{"status": "error", "error": hErr.Error()}
			respFlags |= envelope.SessFlagError
		}
		respBytes, encErr := ntlv.EncodeMap(respMap)
		if encErr != nil {
			return
		}
		framed := make([]byte, 4+len(respBytes))
		binary.BigEndian.PutUint32(framed[:4], reqID)
		copy(framed[4:], respBytes)
		sendFlags := respFlags & 0x0f
		if (sendFlags&envelope.SessFlagGzip) == 0 && s.streamGzipEnabled() && len(framed) >= envelope.MinGzipBytes {
			if comp, ok := envelope.TryCompressGzipAdaptive(framed); ok {
				framed = comp
				sendFlags |= envelope.SessFlagGzip
			}
		}
		_ = s.enqueueControl(controlFrame{
			mode:     envelope.ModeUnaryRPC,
			flags:    sendFlags,
			streamID: 0,
			payload:  framed,
			highPrio: true,
		})
	})
	return nil
}

type decodedStreamOpen struct {
	targetType uint8
	target     string
	args       map[string]any
	tunnelReq  *TunnelOpenRequest
	ptyReq     *PtyOpenRequest
	udpReq     *UDPOpenRequest
	revAccept  *ReverseAcceptInfo
}

func decodeStreamOpenPayload(plain []byte) (decodedStreamOpen, uint16, error) {
	out := decodedStreamOpen{targetType: plain[0]}
	switch out.targetType {
	case StreamTargetGeneric:
		target, args, err := DecodeGenericOpen(plain)
		if err != nil {
			return out, ResetCodeProtocolError, err
		}
		out.target = target
		out.args = args
	case StreamTargetTunnel:
		parsed, err := DecodeTunnelOpen(plain)
		if err != nil {
			return out, ResetCodeInvalidArgument, err
		}
		out.tunnelReq = &parsed
	case StreamTargetPTY:
		parsed, err := DecodePtyOpen(plain)
		if err != nil {
			return out, ResetCodeInvalidArgument, err
		}
		out.ptyReq = &parsed
	case StreamTargetUDPTunnel:
		parsed, err := DecodeUDPOpen(plain)
		if err != nil {
			return out, ResetCodeInvalidArgument, err
		}
		out.udpReq = &parsed
	case StreamTargetReverseAccept:
		parsed, err := DecodeReverseAccept(plain)
		if err != nil {
			return out, ResetCodeInvalidArgument, err
		}
		out.revAccept = &parsed
	default:
		return out, ResetCodeProtocolError, fmt.Errorf("unsupported OPEN target type 0x%02x", out.targetType)
	}
	return out, 0, nil
}

func (s *Session) dispatchStreamOpen(hdr envelope.SessionHeader, plain []byte) error {
	// 0-byte ModeStreamOpen|SessFlagResponse is a TunnelOpenAck on an existing stream.
	if len(plain) == 0 && (hdr.Flags&envelope.SessFlagResponse) != 0 {
		if st := s.getStream(hdr.StreamID); st != nil {
			st.markConnected()
		}
		return nil
	}
	if len(plain) < 2 {
		s.sendStreamReset(hdr.StreamID, ResetCodeProtocolError, "truncated OPEN payload")
		return nil
	}
	open, resetCode, err := decodeStreamOpenPayload(plain)
	if err != nil {
		s.sendStreamReset(hdr.StreamID, resetCode, err.Error())
		return nil
	}

	wantOdd := s.cfg.Role == RoleServer
	if hdr.StreamID == 0 || (hdr.StreamID%2 == 1) != wantOdd {
		s.sendStreamReset(hdr.StreamID, ResetCodeProtocolError, fmt.Sprintf("invalid peer stream id parity %d", hdr.StreamID))
		return nil
	}

	isTunnelSlot := open.targetType == StreamTargetTunnel || open.targetType == StreamTargetUDPTunnel || open.targetType == StreamTargetReverseAccept
	s.mu.Lock()
	if s.IsClosed() {
		s.mu.Unlock()
		return nil
	}
	if _, exists := s.streams[hdr.StreamID]; exists {
		s.mu.Unlock()
		return errors.New("mux: duplicate stream id")
	}
	if len(s.streams) >= s.maxTotalStreams {
		s.mu.Unlock()
		s.sendStreamReset(hdr.StreamID, ResetCodeStreamLimit, "concurrent stream limit exceeded")
		return nil
	}
	if isTunnelSlot {
		maxTunnel := min(s.maxTunnelStreams, s.maxTotalStreams-s.reservedAdmin)
		if s.activeTunnelCnt >= maxTunnel {
			s.mu.Unlock()
			s.sendStreamReset(hdr.StreamID, ResetCodeStreamLimit, "tunnel stream limit exceeded")
			return nil
		}
	}
	initWin := s.initialWindow
	maxWin := s.maxWindow
	if !s.tryReserveRecvBudget(initWin) {
		s.mu.Unlock()
		s.sendStreamReset(hdr.StreamID, ResetCodeBusy, "session receive buffer budget exhausted")
		return nil
	}
	st := newStream(s, hdr.StreamID, open.targetType, open.target, open.args, open.tunnelReq, initWin, maxWin)
	st.ptyOpen = open.ptyReq
	st.udpOpen = open.udpReq
	st.reverseAccept = open.revAccept
	if open.revAccept != nil {
		st.markConnected()
	}
	s.streams[hdr.StreamID] = st
	if isTunnelSlot {
		s.activeTunnelCnt++
	}
	var revHandler func(*Stream)
	if open.revAccept != nil {
		revHandler = s.bindHandlers[open.revAccept.BindID]
		if revHandler == nil {
			revHandler = s.reverseHandler
		}
	}
	s.stopIdleTimerLocked()
	s.mu.Unlock()

	if revHandler != nil {
		if s.IsClosed() {
			st.failSession(s.sessionErr())
			st.cleanupAndRemove()
			return nil
		}
		s.wg.Go(func() { revHandler(st) })
		return nil
	}

	select {
	case s.acceptCh <- st:
	case <-s.closedCh:
		st.failSession(s.sessionErr())
		st.cleanupAndRemove()
	}
	return nil
}

func (s *Session) dispatchStreamData(hdr envelope.SessionHeader, plain []byte, slab *envelope.Slab) bool {
	st := s.getStream(hdr.StreamID)
	if st == nil {
		return false
	}
	fin := (hdr.Flags & envelope.SessFlagFIN) != 0
	if (hdr.Flags&envelope.SessFlagGzip) != 0 && len(plain) > 0 {
		s.dispatchGzipStreamData(hdr.StreamID, st, plain, fin)
		return false
	}

	var (
		err      error
		consumed bool
	)
	if slab != nil && len(plain) > 0 {
		consumed = true
		err = st.pushDataSlab(slab, plain, fin)
	} else {
		err = st.pushData(plain, fin)
	}
	if err != nil {
		s.sendStreamReset(hdr.StreamID, ResetCodeWindowViolation, err.Error())
	}
	return consumed
}

func (s *Session) dispatchGzipStreamData(streamID uint32, st *Stream, plain []byte, fin bool) {
	limit := min(st.remainingRecvWindowCap(), envelope.MaxFramePayloadBytes)
	if limit <= 0 {
		st.abortWindowViolation()
		s.sendStreamReset(streamID, ResetCodeWindowViolation, ErrWindowViolation.Error())
		return
	}
	decompSlab, decomp, err := envelope.DecompressGzipSlabLimited(plain, limit)
	if err != nil {
		code := ResetCodeProtocolError
		if errors.Is(err, envelope.ErrGzipDecompressLimit) {
			code = ResetCodeWindowViolation
			st.abortWindowViolation()
		}
		s.sendStreamReset(streamID, code, err.Error())
		return
	}
	if err := st.pushDataSlab(decompSlab, decomp, fin); err != nil {
		s.sendStreamReset(streamID, ResetCodeWindowViolation, err.Error())
	}
}

func (s *Session) dispatchStreamWindow(hdr envelope.SessionHeader, plain []byte) error {
	if len(plain) != 4 {
		return errors.New("mux: invalid stream window payload length")
	}
	st := s.getStream(hdr.StreamID)
	if st == nil {
		return nil
	}
	if err := st.addSendWindow(binary.BigEndian.Uint32(plain)); err != nil {
		_ = st.AbortLocal(ResetCodeWindowViolation, err.Error())
	}
	return nil
}

func (s *Session) dispatchStreamReset(hdr envelope.SessionHeader, plain []byte) {
	st := s.getStream(hdr.StreamID)
	if st == nil {
		return
	}
	codeU16, msg, decErr := DecodeReset(plain)
	if decErr != nil {
		st.handleRemoteReset(&StreamResetError{
			CodeUint16: ResetCodeProtocolError,
			Code:       ResetCodeName(ResetCodeProtocolError),
			Message:    decErr.Error(),
		})
		return
	}
	st.handleRemoteReset(&StreamResetError{
		CodeUint16: codeU16,
		Code:       ResetCodeName(codeU16),
		Message:    msg,
	})
}
