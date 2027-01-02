package envelope

import (
	"sync"
	"sync/atomic"
)

const (
	CarrierPrefixSize   = 8
	SessionHeaderSize   = 9
	SessionMinFrameSize = SessionHeaderSize + TagSize                     // 25
	SessionSlabOverhead = CarrierPrefixSize + SessionHeaderSize + TagSize // 33

	SlabSmallPayload  = 4 * 1024
	SlabMediumPayload = 16 * 1024
	SlabLargePayload  = 64 * 1024
)

var (
	smallSlabPool = sync.Pool{
		New: func() any {
			return &Slab{Buf: make([]byte, SlabSmallPayload+SessionSlabOverhead), tier: 1}
		},
	}
	mediumSlabPool = sync.Pool{
		New: func() any {
			return &Slab{Buf: make([]byte, SlabMediumPayload+SessionSlabOverhead), tier: 2}
		},
	}
	largeSlabPool = sync.Pool{
		New: func() any {
			return &Slab{Buf: make([]byte, SlabLargePayload+SessionSlabOverhead), tier: 3}
		},
	}
)

// Slab is a reference-counted contiguous buffer laid out as:
// [CarrierPrefix(8B)][SessionHeader(9B)][Payload(cap)][Tag(16B)].
type Slab struct {
	Buf  []byte
	refs atomic.Int32
	tier uint8
}

func AcquireSlab(payloadCap int) *Slab {
	if payloadCap < 0 {
		payloadCap = 0
	}
	var s *Slab
	switch {
	case payloadCap <= SlabSmallPayload:
		if pooled, ok := smallSlabPool.Get().(*Slab); ok && pooled != nil {
			s = pooled
		} else {
			s = &Slab{Buf: make([]byte, SlabSmallPayload+SessionSlabOverhead), tier: 1}
		}
	case payloadCap <= SlabMediumPayload:
		if pooled, ok := mediumSlabPool.Get().(*Slab); ok && pooled != nil {
			s = pooled
		} else {
			s = &Slab{Buf: make([]byte, SlabMediumPayload+SessionSlabOverhead), tier: 2}
		}
	case payloadCap <= SlabLargePayload:
		if pooled, ok := largeSlabPool.Get().(*Slab); ok && pooled != nil {
			s = pooled
		} else {
			s = &Slab{Buf: make([]byte, SlabLargePayload+SessionSlabOverhead), tier: 3}
		}
	default:
		s = &Slab{Buf: make([]byte, payloadCap+SessionSlabOverhead), tier: 0}
	}
	s.refs.Store(1)
	return s
}

func (s *Slab) Retain() {
	if s != nil {
		s.refs.Add(1)
	}
}

func (s *Slab) PayloadCap() int {
	if s == nil || len(s.Buf) <= SessionSlabOverhead {
		return 0
	}
	return len(s.Buf) - SessionSlabOverhead
}

func (s *Slab) PayloadSlice(n int) []byte {
	start := CarrierPrefixSize + SessionHeaderSize
	return s.Buf[start : start+n]
}

func (s *Slab) FrameSlice(payloadLen int) []byte {
	return s.Buf[CarrierPrefixSize : CarrierPrefixSize+SessionHeaderSize+payloadLen+TagSize]
}

func (s *Slab) PrefixedFrameSlice(prefixLen, payloadLen int) []byte {
	return s.Buf[CarrierPrefixSize-prefixLen : CarrierPrefixSize+SessionHeaderSize+payloadLen+TagSize]
}

func (s *Slab) Release() {
	if s == nil {
		return
	}
	if s.refs.Add(-1) != 0 {
		return
	}
	switch s.tier {
	case 1:
		smallSlabPool.Put(s)
	case 2:
		mediumSlabPool.Put(s)
	case 3:
		largeSlabPool.Put(s)
	}
}
