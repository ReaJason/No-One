package mux

import (
	"context"
	"encoding/binary"
	"time"

	"noone/internal/comm/envelope"
)

func (s *Session) tryReserveRecvBudget(bytes int) bool {
	if bytes <= 0 {
		return true
	}
	s.recvBudgetMu.Lock()
	defer s.recvBudgetMu.Unlock()
	if s.recvBudgetUsed+bytes > s.recvBudgetCap {
		return false
	}
	s.recvBudgetUsed += bytes
	return true
}

func (s *Session) releaseRecvBudget(bytes int) {
	if bytes <= 0 {
		return
	}
	s.recvBudgetMu.Lock()
	s.recvBudgetUsed -= bytes
	if s.recvBudgetUsed < 0 {
		s.recvBudgetUsed = 0
	}
	s.recvBudgetMu.Unlock()
}

func (s *Session) availableSendBudget() int {
	rem := s.sendBudgetCap - s.sendBudgetUsed.Load()
	if rem < 0 {
		return 0
	}
	return int(rem)
}

func (s *Session) tryReserveSendBudget(bytes int) bool {
	if bytes <= 0 {
		return true
	}
	b := int64(bytes)
	for {
		cur := s.sendBudgetUsed.Load()
		if cur+b > s.sendBudgetCap {
			return false
		}
		if s.sendBudgetUsed.CompareAndSwap(cur, cur+b) {
			return true
		}
	}
}

func (s *Session) releaseSendBudget(bytes int) {
	if bytes <= 0 {
		return
	}
	b := int64(bytes)
	for {
		cur := s.sendBudgetUsed.Load()
		next := max(cur-b, 0)
		if s.sendBudgetUsed.CompareAndSwap(cur, next) {
			break
		}
	}
	if s.sendBudgetWaiters.Load() > 0 {
		signalChan(s.budgetNotify)
	}
}

func (s *Session) armIdleTimerLocked() {
	if s.cfg.IdleTimeout <= 0 || len(s.streams) > 0 || len(s.pendingUnary) > 0 {
		return
	}
	if s.idleTimer != nil {
		s.idleTimer.Stop()
	}
	s.idleTimer = time.AfterFunc(s.cfg.IdleTimeout, func() {
		s.mu.RLock()
		empty := len(s.streams) == 0 && len(s.pendingUnary) == 0
		s.mu.RUnlock()
		if empty {
			_ = s.closeWithErr(ErrSessionClosed)
		}
	})
}

func (s *Session) stopIdleTimerLocked() {
	if s.idleTimer != nil {
		s.idleTimer.Stop()
		s.idleTimer = nil
	}
}

func (s *Session) enqueueControl(cf controlFrame) error {
	if s.IsClosed() {
		return s.sessionErr()
	}
	s.schedMu.Lock()
	if s.IsClosed() {
		s.schedMu.Unlock()
		return s.sessionErr()
	}
	if cf.highPrio {
		s.highCtrlQueue = append(s.highCtrlQueue, cf)
	} else {
		s.ctrlQueue = append(s.ctrlQueue, cf)
	}
	s.schedMu.Unlock()
	signalChan(s.schedNotify)
	return nil
}

func (s *Session) enqueueControlWait(ctx context.Context, cf controlFrame) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	cf.done = make(chan error, 1)
	if err := s.enqueueControl(cf); err != nil {
		return err
	}
	select {
	case err := <-cf.done:
		return err
	case <-s.closedCh:
		return s.sessionErr()
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (s *Session) scheduleWindowUpdate(st *Stream) {
	if s.IsClosed() {
		return
	}
	s.schedMu.Lock()
	if !s.IsClosed() {
		s.winStreams[st.id] = st
	}
	s.schedMu.Unlock()
	signalChan(s.schedNotify)
}

func (s *Session) enqueueStreamData(st *Stream) {
	if s.IsClosed() {
		return
	}
	s.schedMu.Lock()
	if !s.IsClosed() && !st.inSendRing {
		st.inSendRing = true
		s.dataRing = append(s.dataRing, st)
	}
	s.schedMu.Unlock()
	signalChan(s.schedNotify)
}

// sendPump is the single goroutine that seals 25B NNEP/5.0 frames in strict monotonic seq order
// using a two-level fair scheduler (control intents > round-robin data chunks with 2ms/512KiB cap).
func (s *Session) sendPump() {
	defer s.wg.Done()
	for {
		if !s.pumpOnce() {
			select {
			case <-s.schedNotify:
			case <-s.closedCh:
				return
			}
		}
		if s.IsClosed() {
			return
		}
	}
}

func (s *Session) pumpOnce() bool {
	didWork := false
	// Level 1a: high-priority control queue
	for {
		s.schedMu.Lock()
		if len(s.highCtrlQueue) == 0 {
			s.schedMu.Unlock()
			break
		}
		cf := s.highCtrlQueue[0]
		s.highCtrlQueue[0] = controlFrame{}
		s.highCtrlQueue = s.highCtrlQueue[1:]
		if len(s.highCtrlQueue) == 0 {
			s.highCtrlQueue = nil
		}
		s.schedMu.Unlock()

		didWork = true
		err := s.writeEncodedFrame(cf.mode, cf.flags, cf.streamID, cf.payload, nil, cf.waitAck)
		if cf.done != nil {
			cf.done <- err
		}
		if err != nil {
			_ = s.closeWithErr(err)
			return false
		}
	}

	// Level 1b: coalesced WINDOW updates
	s.schedMu.Lock()
	var winList []*Stream
	if len(s.winStreams) > 0 {
		winList = make([]*Stream, 0, len(s.winStreams))
		for id, st := range s.winStreams {
			winList = append(winList, st)
			delete(s.winStreams, id)
		}
	}
	s.schedMu.Unlock()
	for _, st := range winList {
		credit := st.takePendingWinCredit()
		if credit == 0 {
			continue
		}
		didWork = true
		var buf [4]byte
		binary.BigEndian.PutUint32(buf[:], credit)
		if err := s.writeEncodedFrame(envelope.ModeStreamWindow, 0, st.id, buf[:], nil, false); err != nil {
			_ = s.closeWithErr(err)
			return false
		}
	}

	// Level 1c: normal control queue
	for {
		s.schedMu.Lock()
		if len(s.ctrlQueue) == 0 {
			s.schedMu.Unlock()
			break
		}
		cf := s.ctrlQueue[0]
		s.ctrlQueue[0] = controlFrame{}
		s.ctrlQueue = s.ctrlQueue[1:]
		if len(s.ctrlQueue) == 0 {
			s.ctrlQueue = nil
		}
		s.schedMu.Unlock()

		didWork = true
		err := s.writeEncodedFrame(cf.mode, cf.flags, cf.streamID, cf.payload, nil, cf.waitAck)
		if cf.done != nil {
			cf.done <- err
		}
		if err != nil {
			_ = s.closeWithErr(err)
			return false
		}
	}

	// Level 2: round-robin data streams bounded by 2ms time slice and 512KiB batch cap
	start := time.Now()
	batchBytes := 0
	gzipEnabled := s.streamGzipEnabled()
	for batchBytes < pumpBatchMaxBytes && time.Since(start) < pumpBatchMaxDuration {
		s.schedMu.Lock()
		if len(s.highCtrlQueue) > 0 || len(s.winStreams) > 0 {
			s.schedMu.Unlock()
			return true
		}
		if len(s.dataRing) == 0 {
			s.schedMu.Unlock()
			break
		}
		st := s.dataRing[0]
		s.dataRing[0] = nil
		s.dataRing = s.dataRing[1:]
		st.inSendRing = false
		if len(s.dataRing) == 0 {
			s.dataRing = nil
		}
		s.schedMu.Unlock()

		chunk, sendFIN, hasMore := st.popNextSendChunk()
		if chunk.slab != nil {
			didWork = true
			batchBytes += chunk.n
			var err error
			sentCompressed := false
			if gzipEnabled && st.shouldTryCompress(chunk.n) {
				raw := chunk.slab.PayloadSlice(chunk.n)
				if compSlab, compLen, ok := envelope.TryCompressGzipAdaptiveSlab(raw); ok {
					st.onCompressResult(true)
					compChunk := sendChunk{slab: compSlab, n: compLen}
					err = s.writeEncodedFrame(envelope.ModeStreamData, envelope.SessFlagGzip, st.id, nil, &compChunk, false)
					compSlab.Release()
					sentCompressed = true
				} else {
					st.onCompressResult(false)
				}
			}
			if !sentCompressed {
				err = s.writeEncodedFrame(envelope.ModeStreamData, 0, st.id, nil, &chunk, false)
			}
			chunk.slab.Release()
			s.releaseSendBudget(chunk.n)
			signalChan(st.sendNotify)
			if err != nil {
				_ = s.closeWithErr(err)
				return false
			}
		} else if sendFIN {
			didWork = true
			err := s.writeEncodedFrame(envelope.ModeStreamClose, envelope.SessFlagFIN, st.id, nil, nil, false)
			if err != nil {
				_ = s.closeWithErr(err)
				return false
			}
			st.afterFINSent()
		}

		if hasMore {
			s.enqueueStreamData(st)
		}
	}

	return didWork
}

func (s *Session) writeEncodedFrame(mode, flags uint8, streamID uint32, payload []byte, slabChunk *sendChunk, waitAck bool) error {
	if s.cfg.CheckRevoked != nil && s.cfg.CheckRevoked() {
		return ErrSessionRevoked
	}
	if s.IsClosed() {
		return s.sessionErr()
	}
	if s.cfg.Role == RoleServer {
		flags |= envelope.SessFlagResponse
	}

	var (
		activeSlab *envelope.Slab
		ownSlab    bool
		payloadLen int
	)
	if slabChunk != nil && slabChunk.slab != nil {
		activeSlab = slabChunk.slab
		payloadLen = slabChunk.n
	} else {
		payloadLen = len(payload)
		if payloadLen <= envelope.MaxFramePayloadBytes {
			activeSlab = envelope.AcquireSlab(payloadLen)
			ownSlab = true
			if payloadLen > 0 {
				copy(activeSlab.PayloadSlice(payloadLen), payload)
			}
		}
	}
	if ownSlab {
		defer activeSlab.Release()
	}

	var (
		wire []byte
		err  error
	)
	if activeSlab != nil {
		wire, err = s.codec.SealInPlace(activeSlab, mode, flags, streamID, payloadLen)
	} else {
		wire, err = s.codec.SealFrame(mode, flags, streamID, payload)
	}
	if err != nil {
		return err
	}

	s.lastActivity.Store(s.cfg.NowFunc().UnixNano())
	if s.codec.NeedsReconnect() && s.cfg.OnReconnectNeeded != nil && s.reconnectSig.CompareAndSwap(false, true) {
		go s.cfg.OnReconnectNeeded()
	}

	plainMeta := ((mode & 0x0f) << 4) | (flags & 0x0f)
	if activeSlab != nil {
		if qst, ok := s.transport.(QueuedSlabTransport); ok {
			doneCh, enqErr := qst.EnqueueSlabFrame(s.ctx, activeSlab, wire, plainMeta, waitAck)
			if enqErr != nil {
				return enqErr
			}
			if !waitAck {
				return nil
			}
			select {
			case err := <-doneCh:
				return err
			case <-s.closedCh:
				return s.sessionErr()
			}
		}
	}

	if qt, ok := s.transport.(QueuedFrameTransport); ok {
		doneCh, enqErr := qt.EnqueueFrame(s.ctx, wire)
		if enqErr != nil {
			return enqErr
		}
		if !waitAck {
			return nil
		}
		select {
		case err := <-doneCh:
			return err
		case <-s.closedCh:
			return s.sessionErr()
		}
	}
	return s.transport.WriteFrame(s.ctx, wire)
}
