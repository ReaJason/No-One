package envelope

import "sync"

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

// Slab is a single contiguous buffer laid out as:
// [CarrierPrefix(8B)][SessionHeader(9B)][Payload(cap)][Tag(16B)].
type Slab struct {
	Buf  []byte
	tier uint8
}

func AcquireSlab(payloadCap int) *Slab {
	if payloadCap < 0 {
		payloadCap = 0
	}
	switch {
	case payloadCap <= SlabSmallPayload:
		return smallSlabPool.Get().(*Slab)
	case payloadCap <= SlabMediumPayload:
		return mediumSlabPool.Get().(*Slab)
	case payloadCap <= SlabLargePayload:
		return largeSlabPool.Get().(*Slab)
	default:
		return &Slab{Buf: make([]byte, payloadCap+SessionSlabOverhead), tier: 0}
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
	switch s.tier {
	case 1:
		smallSlabPool.Put(s)
	case 2:
		mediumSlabPool.Put(s)
	case 3:
		largeSlabPool.Put(s)
	}
}
