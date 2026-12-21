package mux

import (
	"errors"
	"fmt"
	"io"
	"sync"
	"time"

	"noone/internal/comm/envelope"
)

const (
	DefaultReceiveWindow  = DefaultMaxWindow
	MaxReceiveWindow      = MaxAllowedWindow
	WindowUpdateThreshold = 64 * 1024
	MaxStreamDataChunk    = DefaultMaxChunkBytes
	DrainingCloseTimeout  = 5 * time.Second
)

var (
	ErrStreamClosed     = errors.New("mux: stream closed")
	ErrStreamReset      = errors.New("mux: stream reset by peer")
	ErrWindowViolation  = errors.New("mux: peer exceeded receive window")
	ErrDeadlineExceeded = errors.New("mux: i/o timeout")
)

type StreamState uint8

const (
	StateConnecting StreamState = iota
	StateOpen
	StateHalfClosedLocal
	StateHalfClosedRemote
	StateDrainingClose
	StateClosed
)

type StreamResetError struct {
	CodeUint16 uint16
	Code       string
	Message    string
}

func (e *StreamResetError) Error() string {
	code := e.Code
	if code == "" && e.CodeUint16 != 0 {
		code = ResetCodeName(e.CodeUint16)
	}
	if e.Message == "" {
		return fmt.Sprintf("mux: stream reset (%s)", code)
	}
	return fmt.Sprintf("mux: stream reset (%s): %s", code, e.Message)
}

func (e *StreamResetError) Unwrap() error {
	return ErrStreamReset
}

type recvChunk struct {
	data []byte
	off  int
	slab *envelope.Slab
}

type sendChunk struct {
	slab *envelope.Slab
	n    int
}

type Stream struct {
	id         uint32
	targetType uint8
	target     string
	args       map[string]any
	tunnelOpen *TunnelOpenRequest
	sess       *Session

	mu                  sync.Mutex
	state               StreamState
	remoteClosed        bool
	discardInbound      bool
	recvChunks          []recvChunk
	recvQueued          int
	recvWindow          int
	maxWindow           int
	reservedBudget      int
	consumedUnacked     int
	consumedSinceExpand int
	peakQueued          int
	windowThreshold     int
	pendingWinCredit    uint32

	sendWin        int
	sendQueue      []sendChunk
	sendQueued     int
	sendFINPending bool
	sendFINSent    bool
	inSendRing     bool
	drainTimer     *time.Timer

	resetErr      error
	readDeadline  time.Time
	writeDeadline time.Time

	recvNotify chan struct{}
	sendNotify chan struct{}
}

func newStream(sess *Session, id uint32, targetType uint8, target string, args map[string]any, tunnelOpen *TunnelOpenRequest, initialWindow, maxWindow int) *Stream {
	if initialWindow <= 0 {
		initialWindow = DefaultInitialWindow
	}
	if maxWindow < initialWindow {
		maxWindow = initialWindow
	}
	if maxWindow > MaxAllowedWindow {
		maxWindow = MaxAllowedWindow
	}
	threshold := max(WindowUpdateThreshold, initialWindow/4)
	if initialWindow < WindowUpdateThreshold {
		threshold = max(initialWindow/4, 1)
	}
	return &Stream{
		id:              id,
		targetType:      targetType,
		target:          target,
		args:            args,
		tunnelOpen:      tunnelOpen,
		sess:            sess,
		state:           StateOpen,
		recvWindow:      initialWindow,
		maxWindow:       maxWindow,
		reservedBudget:  initialWindow,
		windowThreshold: threshold,
		sendWin:         initialWindow,
		recvNotify:      make(chan struct{}, 1),
		sendNotify:      make(chan struct{}, 1),
	}
}

func (s *Stream) ID() uint32                     { return s.id }
func (s *Stream) TargetType() uint8              { return s.targetType }
func (s *Stream) Target() string                 { return s.target }
func (s *Stream) Args() map[string]any           { return s.args }
func (s *Stream) TunnelOpen() *TunnelOpenRequest { return s.tunnelOpen }
func (s *Stream) IsTunnel() bool                 { return s.targetType == StreamTargetTunnel }

func (s *Stream) State() StreamState {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.state
}

func (s *Stream) SetDeadline(t time.Time) error {
	s.mu.Lock()
	s.readDeadline = t
	s.writeDeadline = t
	s.mu.Unlock()
	signalChan(s.recvNotify)
	signalChan(s.sendNotify)
	return nil
}

func (s *Stream) SetReadDeadline(t time.Time) error {
	s.mu.Lock()
	s.readDeadline = t
	s.mu.Unlock()
	signalChan(s.recvNotify)
	return nil
}

func (s *Stream) SetWriteDeadline(t time.Time) error {
	s.mu.Lock()
	s.writeDeadline = t
	s.mu.Unlock()
	signalChan(s.sendNotify)
	return nil
}

func (s *Stream) ExpandReceiveWindow(targetBytes int) {
	if targetBytes <= 0 {
		return
	}
	if targetBytes > MaxAllowedWindow {
		targetBytes = MaxAllowedWindow
	}
	s.mu.Lock()
	if s.discardInbound || (s.state != StateOpen && s.state != StateHalfClosedLocal) || targetBytes <= s.recvWindow {
		s.mu.Unlock()
		return
	}
	if targetBytes > s.maxWindow {
		s.maxWindow = targetBytes
	}
	delta := targetBytes - s.recvWindow
	if !s.sess.tryReserveRecvBudget(delta) {
		s.mu.Unlock()
		return
	}
	s.recvWindow += delta
	s.reservedBudget += delta
	s.windowThreshold = max(WindowUpdateThreshold, s.recvWindow/4)
	s.pendingWinCredit += uint32(delta)
	s.mu.Unlock()
	s.sess.scheduleWindowUpdate(s)
}

func (s *Stream) takePendingWinCredit() uint32 {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.discardInbound || (s.state != StateOpen && s.state != StateHalfClosedLocal) {
		s.pendingWinCredit = 0
		return 0
	}
	credit := s.pendingWinCredit
	s.pendingWinCredit = 0
	return credit
}

func (s *Stream) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	for {
		s.mu.Lock()
		if s.discardInbound {
			err := s.resetErr
			s.mu.Unlock()
			if err != nil {
				return 0, err
			}
			return 0, ErrStreamClosed
		}
		if len(s.recvChunks) > 0 {
			n := s.readFromChunksLocked(p)
			notifyWin := false
			if !s.discardInbound && (s.state == StateOpen || s.state == StateHalfClosedLocal) {
				s.consumedUnacked += n
				s.consumedSinceExpand += n
				if s.maybeAdaptiveExpandLocked() {
					notifyWin = true
				}
				if s.consumedUnacked >= s.windowThreshold {
					s.pendingWinCredit += uint32(s.consumedUnacked)
					s.consumedUnacked = 0
					notifyWin = true
				}
			}
			s.mu.Unlock()
			if notifyWin {
				s.sess.scheduleWindowUpdate(s)
			}
			return n, nil
		}
		if s.resetErr != nil {
			err := s.resetErr
			s.mu.Unlock()
			return 0, err
		}
		if s.remoteClosed || s.state == StateHalfClosedRemote || s.state == StateClosed || s.state == StateDrainingClose {
			s.mu.Unlock()
			return 0, io.EOF
		}
		deadline := s.readDeadline
		s.mu.Unlock()

		if err := waitWithDeadline(s.recvNotify, s.sess.closedCh, deadline); err != nil {
			return 0, err
		}
	}
}

func (s *Stream) readFromChunksLocked(p []byte) int {
	total := 0
	for total < len(p) && len(s.recvChunks) > 0 {
		head := &s.recvChunks[0]
		avail := len(head.data) - head.off
		copied := copy(p[total:], head.data[head.off:])
		total += copied
		head.off += copied
		s.recvQueued -= copied
		if copied == avail {
			if head.slab != nil {
				head.slab.Release()
			}
			s.recvChunks[0] = recvChunk{}
			s.recvChunks = s.recvChunks[1:]
		}
	}
	if len(s.recvChunks) == 0 {
		s.recvChunks = nil
	}
	return total
}

func (s *Stream) maybeAdaptiveExpandLocked() bool {
	if s.recvWindow >= s.maxWindow {
		return false
	}
	if s.consumedSinceExpand < s.recvWindow/2 || s.peakQueued < (s.recvWindow*3)/4 {
		return false
	}
	nextWin := min(s.recvWindow*2, s.maxWindow)
	delta := nextWin - s.recvWindow
	if delta <= 0 || !s.sess.tryReserveRecvBudget(delta) {
		return false
	}
	s.recvWindow = nextWin
	s.reservedBudget += delta
	s.windowThreshold = max(WindowUpdateThreshold, s.recvWindow/4)
	s.consumedSinceExpand = 0
	s.peakQueued = s.recvQueued
	s.pendingWinCredit += uint32(delta)
	return true
}

func (s *Stream) Write(p []byte) (int, error) {
	written := 0
	maxChunk := s.sess.effectiveMaxChunk()
	for written < len(p) {
		s.mu.Lock()
		if s.resetErr != nil {
			err := s.resetErr
			s.mu.Unlock()
			return written, err
		}
		if s.state == StateHalfClosedLocal || s.state == StateDrainingClose || s.state == StateClosed {
			s.mu.Unlock()
			return written, ErrStreamClosed
		}
		streamSpace := DefaultStreamSendBufLimit - s.sendQueued
		sessSpace := s.sess.availableSendBudget()
		avail := min(s.sendWin, streamSpace, sessSpace)
		deadline := s.writeDeadline
		if avail <= 0 {
			s.mu.Unlock()
			if err := waitWithDeadline(s.sendNotify, s.sess.closedCh, deadline); err != nil {
				return written, err
			}
			continue
		}
		chunkSize := min(len(p)-written, avail, maxChunk)
		if !s.sess.tryReserveSendBudget(chunkSize) {
			s.mu.Unlock()
			if err := waitWithDeadline(s.sendNotify, s.sess.closedCh, deadline); err != nil {
				return written, err
			}
			continue
		}

		slab := envelope.AcquireSlab(chunkSize)
		copy(slab.PayloadSlice(chunkSize), p[written:written+chunkSize])
		s.sendWin -= chunkSize
		s.sendQueued += chunkSize
		s.sendQueue = append(s.sendQueue, sendChunk{slab: slab, n: chunkSize})
		s.mu.Unlock()

		s.sess.enqueueStreamData(s)
		written += chunkSize
	}
	return written, nil
}

// CloseWrite appends FIN to the stream's outbound queue so all queued DATA is flushed before CLOSE|FIN.
func (s *Stream) CloseWrite() error {
	s.mu.Lock()
	if s.state == StateHalfClosedLocal || s.state == StateDrainingClose || s.state == StateClosed {
		s.mu.Unlock()
		return nil
	}
	if s.remoteClosed && len(s.sendQueue) == 0 && s.sendFINSent {
		s.state = StateClosed
		s.mu.Unlock()
		s.finishStream(false)
		return nil
	}
	s.state = StateHalfClosedLocal
	s.sendFINPending = true
	s.mu.Unlock()

	signalChan(s.sendNotify)
	s.sess.enqueueStreamData(s)
	return nil
}

// CloseRead stops reading inbound data on this stream and drops queued inbound buffers.
func (s *Stream) CloseRead() error {
	s.mu.Lock()
	if s.discardInbound {
		s.mu.Unlock()
		return nil
	}
	s.discardInbound = true
	s.dropRecvChunksLocked()
	s.pendingWinCredit = 0
	s.mu.Unlock()
	signalChan(s.recvNotify)
	return nil
}

// Close performs a graceful full close with 5s draining-close protection so buffered outbound DATA
// is flushed before FIN rather than being preempted by a high-priority RESET.
func (s *Stream) Close() error {
	s.mu.Lock()
	if s.state == StateClosed {
		s.mu.Unlock()
		return nil
	}
	s.discardInbound = true
	s.dropRecvChunksLocked()
	s.pendingWinCredit = 0

	if s.remoteClosed && len(s.sendQueue) == 0 && s.sendFINSent {
		s.state = StateClosed
		s.mu.Unlock()
		signalChan(s.recvNotify)
		signalChan(s.sendNotify)
		s.finishStream(true)
		return nil
	}

	alreadyDraining := s.state == StateDrainingClose
	s.state = StateDrainingClose
	if !s.sendFINSent {
		s.sendFINPending = true
	}
	if !alreadyDraining && s.drainTimer == nil {
		s.drainTimer = time.AfterFunc(DrainingCloseTimeout, func() {
			_ = s.AbortLocal(ResetCodeClosed, "draining close timeout")
		})
	}
	s.mu.Unlock()

	signalChan(s.recvNotify)
	signalChan(s.sendNotify)
	s.sess.enqueueStreamData(s)
	return nil
}

// AbortLocal immediately drops local queues, transitions to closed, and sends high-priority binary RESET.
func (s *Stream) AbortLocal(code uint16, message string) error {
	s.mu.Lock()
	if s.state == StateClosed {
		s.mu.Unlock()
		return nil
	}
	s.state = StateClosed
	s.discardInbound = true
	if s.resetErr == nil {
		s.resetErr = &StreamResetError{CodeUint16: code, Code: ResetCodeName(code), Message: message}
	}
	s.stopDrainTimerLocked()
	if s.discardInbound {
		s.dropRecvChunksLocked()
	}
	droppedSend := s.dropSendQueueLocked()
	budget := s.reservedBudget
	s.reservedBudget = 0
	s.mu.Unlock()

	if droppedSend > 0 {
		s.sess.releaseSendBudget(droppedSend)
	}
	if budget > 0 {
		s.sess.releaseRecvBudget(budget)
	}
	signalChan(s.recvNotify)
	signalChan(s.sendNotify)
	s.sess.removeStream(s.id, s.IsTunnel())
	return s.sess.enqueueControl(controlFrame{
		mode:     envelope.ModeStreamReset,
		flags:    envelope.SessFlagError,
		streamID: s.id,
		payload:  EncodeReset(code, message),
		highPrio: true,
	})
}

// Reset is a convenience wrapper around AbortLocal accepting string reset codes.
func (s *Stream) Reset(code, message string) error {
	return s.AbortLocal(ResetCodeFromString(code), message)
}

func (s *Stream) popNextSendChunk() (chunk sendChunk, sendFIN, hasMore bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.state == StateClosed {
		return sendChunk{}, false, false
	}
	if len(s.sendQueue) > 0 {
		chunk = s.sendQueue[0]
		s.sendQueue[0] = sendChunk{}
		s.sendQueue = s.sendQueue[1:]
		s.sendQueued -= chunk.n
		if len(s.sendQueue) == 0 {
			s.sendQueue = nil
		}
		hasMore = len(s.sendQueue) > 0 || (s.sendFINPending && !s.sendFINSent)
		return chunk, false, hasMore
	}
	if s.sendFINPending && !s.sendFINSent {
		s.sendFINPending = false
		s.sendFINSent = true
		return sendChunk{}, true, false
	}
	return sendChunk{}, false, false
}

func (s *Stream) afterFINSent() {
	s.mu.Lock()
	shouldFinish := false
	dropRecv := false
	if s.state == StateDrainingClose {
		s.state = StateClosed
		s.stopDrainTimerLocked()
		shouldFinish = true
		dropRecv = true
	} else if s.remoteClosed {
		s.state = StateClosed
		s.stopDrainTimerLocked()
		shouldFinish = true
		dropRecv = s.discardInbound
	}
	s.mu.Unlock()
	if shouldFinish {
		s.finishStream(dropRecv)
	}
}

func (s *Stream) pushData(data []byte, fin bool) error {
	s.mu.Lock()
	if s.state == StateClosed || s.remoteClosed {
		s.mu.Unlock()
		return nil
	}
	if s.discardInbound {
		remove := false
		if fin {
			s.remoteClosed = true
			if s.sendFINSent {
				s.state = StateClosed
				s.stopDrainTimerLocked()
				remove = true
			}
		}
		s.mu.Unlock()
		if remove {
			s.finishStream(true)
		}
		return nil
	}
	if len(data) > 0 {
		if s.recvQueued+len(data) > s.recvWindow {
			s.state = StateClosed
			s.resetErr = ErrWindowViolation
			s.stopDrainTimerLocked()
			s.dropRecvChunksLocked()
			droppedSend := s.dropSendQueueLocked()
			budget := s.reservedBudget
			s.reservedBudget = 0
			s.mu.Unlock()
			if droppedSend > 0 {
				s.sess.releaseSendBudget(droppedSend)
			}
			if budget > 0 {
				s.sess.releaseRecvBudget(budget)
			}
			signalChan(s.recvNotify)
			signalChan(s.sendNotify)
			s.sess.removeStream(s.id, s.IsTunnel())
			return ErrWindowViolation
		}
		slab := envelope.AcquireSlab(len(data))
		dst := slab.PayloadSlice(len(data))
		copy(dst, data)
		s.recvChunks = append(s.recvChunks, recvChunk{data: dst, slab: slab})
		s.recvQueued += len(data)
		if s.recvQueued > s.peakQueued {
			s.peakQueued = s.recvQueued
		}
	}
	remove := false
	if fin {
		s.remoteClosed = true
		if (s.state == StateHalfClosedLocal || s.state == StateDrainingClose) && s.sendFINSent && len(s.sendQueue) == 0 {
			s.state = StateClosed
			s.stopDrainTimerLocked()
			remove = true
		} else if s.state != StateDrainingClose {
			s.state = StateHalfClosedRemote
		}
	}
	s.mu.Unlock()

	signalChan(s.recvNotify)
	if remove {
		s.finishStream(false)
	}
	return nil
}

func (s *Stream) handleRemoteClose() {
	s.mu.Lock()
	if s.state == StateClosed || s.remoteClosed {
		s.mu.Unlock()
		return
	}
	s.remoteClosed = true
	remove := false
	dropRecv := s.discardInbound
	if (s.state == StateHalfClosedLocal || s.state == StateDrainingClose) && s.sendFINSent && len(s.sendQueue) == 0 {
		s.state = StateClosed
		s.stopDrainTimerLocked()
		remove = true
	} else if s.state != StateDrainingClose {
		s.state = StateHalfClosedRemote
	}
	s.mu.Unlock()

	signalChan(s.recvNotify)
	if remove {
		s.finishStream(dropRecv)
	}
}

func (s *Stream) handleRemoteReset(err error) {
	s.mu.Lock()
	if s.state == StateClosed {
		s.mu.Unlock()
		return
	}
	s.state = StateClosed
	s.discardInbound = true
	s.resetErr = err
	s.stopDrainTimerLocked()
	s.dropRecvChunksLocked()
	droppedSend := s.dropSendQueueLocked()
	budget := s.reservedBudget
	s.reservedBudget = 0
	s.mu.Unlock()

	if droppedSend > 0 {
		s.sess.releaseSendBudget(droppedSend)
	}
	if budget > 0 {
		s.sess.releaseRecvBudget(budget)
	}
	signalChan(s.recvNotify)
	signalChan(s.sendNotify)
	s.sess.removeStream(s.id, s.IsTunnel())
}

const maxSendWindowLimit int64 = 16 * 1024 * 1024

func (s *Stream) addSendWindow(increment uint32) error {
	if increment == 0 {
		return nil
	}
	s.mu.Lock()
	nextWin := int64(s.sendWin) + int64(increment)
	if nextWin < 0 || nextWin > maxSendWindowLimit {
		s.mu.Unlock()
		return fmt.Errorf("mux: send window overflow (%d + %d > %d)", s.sendWin, increment, maxSendWindowLimit)
	}
	s.sendWin = int(nextWin)
	s.mu.Unlock()
	signalChan(s.sendNotify)
	return nil
}

func (s *Stream) failSession(err error) {
	if err == nil || errors.Is(err, io.EOF) {
		err = ErrSessionClosed
	}
	s.mu.Lock()
	if s.state == StateClosed {
		s.mu.Unlock()
		return
	}
	s.state = StateClosed
	if s.resetErr == nil {
		s.resetErr = err
	}
	s.stopDrainTimerLocked()
	if s.discardInbound {
		s.dropRecvChunksLocked()
	}
	droppedSend := s.dropSendQueueLocked()
	budget := s.reservedBudget
	s.reservedBudget = 0
	s.mu.Unlock()
	if droppedSend > 0 {
		s.sess.releaseSendBudget(droppedSend)
	}
	if budget > 0 {
		s.sess.releaseRecvBudget(budget)
	}
	signalChan(s.recvNotify)
	signalChan(s.sendNotify)
}

func (s *Stream) cleanupAndRemove() {
	s.finishStream(true)
}

func (s *Stream) finishStream(dropRecv bool) {
	s.mu.Lock()
	s.stopDrainTimerLocked()
	if dropRecv {
		s.dropRecvChunksLocked()
	}
	droppedSend := s.dropSendQueueLocked()
	budget := s.reservedBudget
	s.reservedBudget = 0
	s.mu.Unlock()
	if droppedSend > 0 {
		s.sess.releaseSendBudget(droppedSend)
	}
	if budget > 0 {
		s.sess.releaseRecvBudget(budget)
	}
	s.sess.removeStream(s.id, s.IsTunnel())
}

func (s *Stream) dropRecvChunksLocked() {
	for i := range s.recvChunks {
		if s.recvChunks[i].slab != nil {
			s.recvChunks[i].slab.Release()
		}
	}
	s.recvChunks = nil
	s.recvQueued = 0
}

func (s *Stream) dropSendQueueLocked() int {
	total := 0
	for i := range s.sendQueue {
		total += s.sendQueue[i].n
		if s.sendQueue[i].slab != nil {
			s.sendQueue[i].slab.Release()
		}
	}
	s.sendQueue = nil
	s.sendQueued = 0
	return total
}

func (s *Stream) stopDrainTimerLocked() {
	if s.drainTimer != nil {
		s.drainTimer.Stop()
		s.drainTimer = nil
	}
}

func signalChan(ch chan struct{}) {
	select {
	case ch <- struct{}{}:
	default:
	}
}

func waitWithDeadline(notify, closedCh <-chan struct{}, deadline time.Time) error {
	if deadline.IsZero() {
		select {
		case <-notify:
			return nil
		case <-closedCh:
			return ErrSessionClosed
		}
	}
	rem := time.Until(deadline)
	if rem <= 0 {
		return ErrDeadlineExceeded
	}
	timer := time.NewTimer(rem)
	defer timer.Stop()
	select {
	case <-notify:
		return nil
	case <-closedCh:
		return ErrSessionClosed
	case <-timer.C:
		return ErrDeadlineExceeded
	}
}
