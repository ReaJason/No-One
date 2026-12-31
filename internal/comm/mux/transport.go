package mux

import (
	"context"
	"io"
	"sync"

	"noone/internal/comm/envelope"
)

// FrameTransport delivers complete encrypted NNEP/5.0 wire frames.
type FrameTransport interface {
	ReadFrame(ctx context.Context) ([]byte, error)
	WriteFrame(ctx context.Context, wire []byte) error
	Close() error
}

// SessionCodecBinder is optionally implemented by transports that need the active
// SessionCodec to unmask 9-byte opaque session headers while reading streams or
// coalesced multi-frame packets.
type SessionCodecBinder interface {
	BindSessionCodec(codec *envelope.SessionCodec)
}

// SlabFrameTransport is optionally implemented by transports that read inbound
// session frames directly into a pooled envelope.Slab with zero extra copying.
type SlabFrameTransport interface {
	ReadFrameSlab(ctx context.Context) (*envelope.Slab, []byte, error)
}

// QueuedFrameTransport is optionally implemented by pipelined transports (such as binary HTTPDuplex and WebSocket).
type QueuedFrameTransport interface {
	EnqueueFrame(ctx context.Context, wire []byte) (<-chan error, error)
}

// QueuedSlabTransport is optionally implemented by pipelined transports that retain
// outbound envelope.Slab buffers until network write completion without copying wire bytes.
// plainMeta carries the unmasked (mode<<4)|(flags&0x0f) byte for uplink coalescing decisions.
type QueuedSlabTransport interface {
	EnqueueSlabFrame(ctx context.Context, slab *envelope.Slab, wire []byte, plainMeta byte, needAck bool) (<-chan error, error)
}

// CoalescingFrameTransport is optionally implemented by transports (such as WebSocket)
// that can pack multiple NNEP/5.0 session frames into a single carrier message once negotiated.
type CoalescingFrameTransport interface {
	SetCoalesceFrames(enabled bool)
}

type UnaryHandler func(ctx context.Context, req map[string]any) (map[string]any, uint8, error)
type MuxHelloHandler func(ctx context.Context, peer MuxHello) (MuxHello, error)
type PolicySyncHandler func(ctx context.Context, rawPolicy []byte) (uint16, error)

// NewPipeTransports returns a connected pair of in-memory FrameTransports.
func NewPipeTransports() (FrameTransport, FrameTransport) {
	a2b := make(chan []byte, 64)
	b2a := make(chan []byte, 64)
	done := make(chan struct{})
	var closeOnce sync.Once
	closeBoth := func() error {
		closeOnce.Do(func() { close(done) })
		return nil
	}
	return &pipeTransport{in: b2a, out: a2b, done: done, closeFn: closeBoth},
		&pipeTransport{in: a2b, out: b2a, done: done, closeFn: closeBoth}
}

type pipeTransport struct {
	in      chan []byte
	out     chan []byte
	done    chan struct{}
	closeFn func() error
}

func (p *pipeTransport) ReadFrame(ctx context.Context) ([]byte, error) {
	select {
	case b := <-p.in:
		return b, nil
	case <-p.done:
		return nil, io.EOF
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (p *pipeTransport) WriteFrame(ctx context.Context, wire []byte) error {
	cp := append([]byte(nil), wire...)
	select {
	case p.out <- cp:
		return nil
	case <-p.done:
		return io.ErrClosedPipe
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (p *pipeTransport) Close() error {
	return p.closeFn()
}
