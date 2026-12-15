package mux

import (
	"errors"
	"fmt"
	"io"
	"sync"
	"time"

	"noone/internal/comm/envelope"
	"noone/internal/comm/ntlv"
)

const (
	DefaultInitialWindow  = 256 * 1024
	DefaultReceiveWindow  = 2 * 1024 * 1024
	MaxReceiveWindow      = 16 * 1024 * 1024
	WindowUpdateThreshold = 64 * 1024
	MaxStreamDataChunk    = 256 * 1024
)

var (
	ErrStreamClosed     = errors.New("mux: stream closed")
	ErrStreamReset      = errors.New("mux: stream reset by peer")
	ErrWindowViolation  = errors.New("mux: peer exceeded receive window")
	ErrDeadlineExceeded = errors.New("mux: i/o timeout")
)

type StreamState uint8

const (
	StateIdle StreamState = iota
	StateOpen
	StateHalfClosedLocal
	StateHalfClosedRemote
	StateClosed
)

type StreamResetError struct {
	Code    string
	Message string
}

func (e *StreamResetError) Error() string {
	if e.Message == "" {
		return fmt.Sprintf("mux: stream reset (%s)", e.Code)
	}
	return fmt.Sprintf("mux: stream reset (%s): %s", e.Code, e.Message)
}

func (e *StreamResetError) Unwrap() error {
	return ErrStreamReset
}

// ringBuffer is a fixed-capacity byte ring buffer protected by its owning Stream's mutex.
type ringBuffer struct {
	buf  []byte
	head int
	size int
}

func newRingBuffer(capacity int) ringBuffer {
	return ringBuffer{buf: make([]byte, capacity)}
}

func (r *ringBuffer) cap() int  { return len(r.buf) }
func (r *ringBuffer) len() int  { return r.size }
func (r *ringBuffer) free() int { return len(r.buf) - r.size }

func (r *ringBuffer) write(p []byte) error {
	if len(p) > r.free() {
		return ErrWindowViolation
	}
	tail := (r.head + r.size) % len(r.buf)
	first := len(r.buf) - tail
	if first > len(p) {
		first = len(p)
	}
	copy(r.buf[tail:tail+first], p[:first])
	if len(p) > first {
		copy(r.buf[0:len(p)-first], p[first:])
	}
	r.size += len(p)
	return nil
}

func (r *ringBuffer) read(p []byte) int {
	if r.size == 0 || len(p) == 0 {
		return 0
	}
	n := r.size
	if n > len(p) {
		n = len(p)
	}
	first := len(r.buf) - r.head
	if first > n {
		first = n
	}
	copy(p[:first], r.buf[r.head:r.head+first])
	if n > first {
		copy(p[first:n], r.buf[0:n-first])
	}
	r.head = (r.head + n) % len(r.buf)
	r.size -= n
	return n
}

func (r *ringBuffer) grow(newCap int) {
	if newCap <= len(r.buf) {
		return
	}
	next := make([]byte, newCap)
	if r.size > 0 {
		first := len(r.buf) - r.head
		if first > r.size {
			first = r.size
		}
		copy(next[:first], r.buf[r.head:r.head+first])
		if r.size > first {
			copy(next[first:r.size], r.buf[:r.size-first])
		}
	}
	r.buf = next
	r.head = 0
}

type Stream struct {
	id      uint32
	target  string
	args    map[string]any
	traceID [envelope.TraceIDSize]byte
	sess    *Session

	mu               sync.Mutex
	state            StreamState
	sendWin          int
	recvBuf          ringBuffer
	consumedUnacked  int
	windowThreshold  int
	pendingWinCredit uint32
	resetErr         error
	readDeadline     time.Time
	writeDeadline    time.Time

	recvNotify chan struct{}
	sendNotify chan struct{}
}

func newStream(sess *Session, id uint32, target string, args map[string]any, traceID [envelope.TraceIDSize]byte, initialWindow int) *Stream {
	threshold := WindowUpdateThreshold
	if initialWindow > 0 && initialWindow/4 < threshold {
		threshold = initialWindow / 4
		if threshold < 1 {
			threshold = 1
		}
	}
	return &Stream{
		id:              id,
		target:          target,
		args:            args,
		traceID:         traceID,
		sess:            sess,
		state:           StateOpen,
		sendWin:         initialWindow,
		recvBuf:         newRingBuffer(initialWindow),
		windowThreshold: threshold,
		recvNotify:      make(chan struct{}, 1),
		sendNotify:      make(chan struct{}, 1),
	}
}

func (s *Stream) ID() uint32                          { return s.id }
func (s *Stream) Target() string                      { return s.target }
func (s *Stream) Args() map[string]any                { return s.args }
func (s *Stream) TraceID() [envelope.TraceIDSize]byte { return s.traceID }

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

// ExpandReceiveWindow grows the local receive buffer and asynchronously grants the delta via ModeStreamWindow.
func (s *Stream) ExpandReceiveWindow(targetBytes int) {
	if targetBytes <= 0 {
		return
	}
	if targetBytes > MaxReceiveWindow {
		targetBytes = MaxReceiveWindow
	}
	s.mu.Lock()
	if (s.state != StateOpen && s.state != StateHalfClosedLocal) || targetBytes <= s.recvBuf.cap() {
		s.mu.Unlock()
		return
	}
	delta := targetBytes - s.recvBuf.cap()
	s.recvBuf.grow(targetBytes)
	if th := targetBytes / 4; th > s.windowThreshold {
		s.windowThreshold = th
	}
	s.pendingWinCredit += uint32(delta)
	s.mu.Unlock()
	s.sess.notifyWindowUpdate()
}

func (s *Stream) takePendingWinCredit() uint32 {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.state != StateOpen && s.state != StateHalfClosedLocal {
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
		if s.recvBuf.len() > 0 {
			n := s.recvBuf.read(p)
			notifyWin := false
			if s.state == StateOpen || s.state == StateHalfClosedLocal {
				s.consumedUnacked += n
				if s.consumedUnacked >= s.windowThreshold {
					s.pendingWinCredit += uint32(s.consumedUnacked)
					s.consumedUnacked = 0
					notifyWin = true
				}
			}
			s.mu.Unlock()
			if notifyWin {
				s.sess.notifyWindowUpdate()
			}
			return n, nil
		}

		if s.resetErr != nil {
			err := s.resetErr
			s.mu.Unlock()
			return 0, err
		}
		if s.state == StateHalfClosedRemote || s.state == StateClosed {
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

func (s *Stream) Write(p []byte) (int, error) {
	written := 0
	for written < len(p) {
		s.mu.Lock()
		if s.resetErr != nil {
			err := s.resetErr
			s.mu.Unlock()
			return written, err
		}
		if s.state == StateHalfClosedLocal || s.state == StateClosed {
			s.mu.Unlock()
			return written, ErrStreamClosed
		}
		avail := s.sendWin
		deadline := s.writeDeadline
		if avail <= 0 {
			s.mu.Unlock()
			if err := waitWithDeadline(s.sendNotify, s.sess.closedCh, deadline); err != nil {
				return written, err
			}
			continue
		}
		chunkSize := len(p) - written
		if chunkSize > avail {
			chunkSize = avail
		}
		if chunkSize > MaxStreamDataChunk {
			chunkSize = MaxStreamDataChunk
		}
		s.sendWin -= chunkSize
		s.mu.Unlock()

		chunk := p[written : written+chunkSize]
		if err := s.sess.sendFrame(envelope.ModeStreamData, 0, s.id, s.traceID, chunk); err != nil {
			return written, err
		}
		written += chunkSize
	}
	return written, nil
}

// CloseWrite sends a graceful FIN (ModeStreamClose) and moves to HalfClosedLocal or Closed.
func (s *Stream) CloseWrite() error {
	s.mu.Lock()
	if s.state == StateHalfClosedLocal || s.state == StateClosed {
		s.mu.Unlock()
		return nil
	}
	remove := false
	if s.state == StateHalfClosedRemote {
		s.state = StateClosed
		remove = true
	} else {
		s.state = StateHalfClosedLocal
	}
	s.mu.Unlock()

	signalChan(s.sendNotify)
	err := s.sess.sendFrame(envelope.ModeStreamClose, envelope.FlagFIN, s.id, s.traceID, nil)
	if remove {
		s.sess.removeStream(s.id)
	}
	return err
}

func (s *Stream) Close() error {
	return s.CloseWrite()
}

// Reset abruptly terminates the stream and notifies the peer via ModeStreamReset.
func (s *Stream) Reset(code, message string) error {
	s.mu.Lock()
	if s.state == StateClosed {
		s.mu.Unlock()
		return nil
	}
	s.state = StateClosed
	if s.resetErr == nil {
		s.resetErr = &StreamResetError{Code: code, Message: message}
	}
	s.mu.Unlock()

	signalChan(s.recvNotify)
	signalChan(s.sendNotify)
	s.sess.removeStream(s.id)

	payload, err := ntlv.EncodeMap(map[string]any{
		"code":    code,
		"message": message,
	})
	if err != nil {
		return err
	}
	return s.sess.sendFrame(envelope.ModeStreamReset, envelope.FlagError, s.id, s.traceID, payload)
}

func (s *Stream) pushData(data []byte, fin bool) error {
	s.mu.Lock()
	if s.state == StateClosed || s.state == StateHalfClosedRemote {
		s.mu.Unlock()
		return nil
	}
	if len(data) > 0 {
		if err := s.recvBuf.write(data); err != nil {
			s.state = StateClosed
			s.resetErr = err
			s.mu.Unlock()
			signalChan(s.recvNotify)
			signalChan(s.sendNotify)
			s.sess.removeStream(s.id)
			return err
		}
	}
	remove := false
	if fin {
		if s.state == StateHalfClosedLocal {
			s.state = StateClosed
			remove = true
		} else {
			s.state = StateHalfClosedRemote
		}
	}
	s.mu.Unlock()

	signalChan(s.recvNotify)
	if remove {
		s.sess.removeStream(s.id)
	}
	return nil
}

func (s *Stream) handleRemoteClose() {
	s.mu.Lock()
	if s.state == StateClosed || s.state == StateHalfClosedRemote {
		s.mu.Unlock()
		return
	}
	remove := false
	if s.state == StateHalfClosedLocal {
		s.state = StateClosed
		remove = true
	} else {
		s.state = StateHalfClosedRemote
	}
	s.mu.Unlock()

	signalChan(s.recvNotify)
	if remove {
		s.sess.removeStream(s.id)
	}
}

func (s *Stream) handleRemoteReset(err error) {
	s.mu.Lock()
	if s.state == StateClosed {
		s.mu.Unlock()
		return
	}
	s.state = StateClosed
	s.resetErr = err
	s.mu.Unlock()

	signalChan(s.recvNotify)
	signalChan(s.sendNotify)
	s.sess.removeStream(s.id)
}

func (s *Stream) addSendWindow(increment uint32) {
	if increment == 0 {
		return
	}
	s.mu.Lock()
	s.sendWin += int(increment)
	s.mu.Unlock()
	signalChan(s.sendNotify)
}

func (s *Stream) failSession(err error) {
	s.mu.Lock()
	if s.state == StateClosed {
		s.mu.Unlock()
		return
	}
	s.state = StateClosed
	if s.resetErr == nil {
		s.resetErr = err
	}
	s.mu.Unlock()
	signalChan(s.recvNotify)
	signalChan(s.sendNotify)
}

func signalChan(ch chan struct{}) {
	select {
	case ch <- struct{}{}:
	default:
	}
}

func waitWithDeadline(notify <-chan struct{}, closedCh <-chan struct{}, deadline time.Time) error {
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
