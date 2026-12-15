package envelope

import (
	"errors"
	"sync"
)

const ReplayRingSlots = 256

var (
	ErrReplayDetected    = errors.New("envelope: replay nonce detected")
	ErrStreamSeqMismatch = errors.New("envelope: stream frame sequence mismatch")
	ErrEpochSaltMismatch = errors.New("envelope: stream epoch salt mismatch")
)

type ReplayCache struct {
	mu    sync.Mutex
	ring  [ReplayRingSlots][NonceSize]byte
	seen  map[[NonceSize]byte]struct{}
	next  int
	count int
}

func NewReplayCache() *ReplayCache {
	return &ReplayCache{
		seen: make(map[[NonceSize]byte]struct{}, ReplayRingSlots),
	}
}

func (c *ReplayCache) CheckAndRecord(nonce [NonceSize]byte) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	if _, dup := c.seen[nonce]; dup {
		return ErrReplayDetected
	}
	if c.count == ReplayRingSlots {
		delete(c.seen, c.ring[c.next])
	} else {
		c.count++
	}
	c.ring[c.next] = nonce
	c.seen[nonce] = struct{}{}
	c.next = (c.next + 1) % ReplayRingSlots
	return nil
}

// StreamSeqGuard tracks strictly monotonic frame sequence numbers and connection epoch salt
// for persistent stream sessions (StreamID > 0).
type StreamSeqGuard struct {
	mu          sync.Mutex
	sendSalt    [4]byte
	sendSeq     uint64
	recvSaltSet bool
	recvSalt    [4]byte
	recvSeq     uint64
}

func NewStreamSeqGuard(sendSalt [4]byte) *StreamSeqGuard {
	return &StreamSeqGuard{sendSalt: sendSalt}
}

func (g *StreamSeqGuard) NextSendNonce() [NonceSize]byte {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.sendSeq++
	return MakeStreamNonce(g.sendSalt, g.sendSeq)
}

func (g *StreamSeqGuard) Accept(epochSalt [4]byte, seq uint64) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if !g.recvSaltSet {
		g.recvSalt = epochSalt
		g.recvSaltSet = true
	} else if g.recvSalt != epochSalt {
		return ErrEpochSaltMismatch
	}
	if seq != g.recvSeq+1 {
		return ErrStreamSeqMismatch
	}
	g.recvSeq = seq
	return nil
}
