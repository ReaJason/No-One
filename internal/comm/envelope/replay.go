package envelope

import (
	"errors"
	"sync"
)

const ReplayRingSlots = 256

var ErrReplayDetected = errors.New("envelope: replay nonce detected")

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
