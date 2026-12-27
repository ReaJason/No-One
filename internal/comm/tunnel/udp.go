package tunnel

import (
	"bufio"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"noone/internal/comm/mux"
)

type UDPConn struct {
	mgr       *Manager
	stream    *mux.Stream
	hopSiteID string
	policy    *CompiledPolicy
	br        *bufio.Reader
	readMu    sync.Mutex
	writeMu   sync.Mutex
	bytesIn   *atomic.Int64
	bytesOut  *atomic.Int64
	onClose   func()
	closeOnce sync.Once
}

func (m *Manager) DialUDP(ctx context.Context, hopSiteID string, family uint8, idleTimeout time.Duration) (*UDPConn, error) {
	settings := m.Settings()
	m.globalTotal.Add(1)

	var hs *hopState
	fail := func(err error) (*UDPConn, error) {
		m.globalFailed.Add(1)
		if hs != nil {
			hs.failedDials.Add(1)
		}
		return nil, err
	}

	if family != mux.FamilyAny && family != mux.FamilyIPv4 && family != mux.FamilyIPv6 {
		return fail(&Error{Code: CodeInvalidArgument, WireCode: mux.ResetCodeInvalidArgument, Message: fmt.Sprintf("invalid UDP family %d", family)})
	}
	if m.provider == nil {
		return fail(&Error{Code: CodeProxySiteNotFound, Message: "topology provider not configured"})
	}
	hop, ok := m.provider.ResolveHop(hopSiteID)
	if !ok || hop == nil {
		return fail(&Error{Code: CodeProxySiteNotFound, Message: fmt.Sprintf("proxy site %q not found", hopSiteID)})
	}
	hs = m.getOrCreateHop(hopSiteID)
	hs.totalDials.Add(1)
	if hop.CycleDetected || hasCycle(hop.RouteChain) {
		return fail(&Error{Code: CodeProxyChainCycle, Message: "proxy route chain contains a cycle"})
	}
	if !hop.Available {
		return fail(&Error{Code: CodeProxySiteUnavailable, Message: fmt.Sprintf("proxy site %q is unavailable", hopSiteID)})
	}
	rtLower := strings.ToLower(strings.TrimSpace(hop.Runtime))
	if rtLower == "php" || rtLower == "asp" {
		return fail(&Error{Code: CodeProxySiteUnsupported, Message: fmt.Sprintf("runtime %q cannot act as a tunnel proxy hop", hop.Runtime)})
	}
	if len(hop.RouteChain) > settings.MaxHopDepth {
		return fail(&Error{Code: CodeProxyChainTooDeep, Message: fmt.Sprintf("proxy chain depth %d exceeds max_hop_depth %d", len(hop.RouteChain), settings.MaxHopDepth)})
	}

	policy := hop.CompiledPolicy
	if policy == nil {
		policy = DefaultAllowAllPolicy(0)
	}
	maxHopStreams := hop.MaxStreams
	if maxHopStreams <= 0 {
		maxHopStreams = mux.DefaultMaxTunnelStreams
	}
	if !tryAcquireAtomicSlot(&m.globalActive, int64(settings.GlobalMaxStreams)) {
		return fail(&Error{Code: CodeStreamLimit, WireCode: mux.ResetCodeStreamLimit, Message: "global tunnel stream limit reached"})
	}
	if !tryAcquireAtomicSlot(&hs.activeStreams, int64(maxHopStreams)) {
		m.globalActive.Add(-1)
		return fail(&Error{Code: CodeStreamLimit, WireCode: mux.ResetCodeStreamLimit, Message: "per-hop tunnel stream limit reached"})
	}
	released := false
	releaseSlots := func() {
		if !released {
			released = true
			hs.activeStreams.Add(-1)
			m.globalActive.Add(-1)
		}
	}

	connectTimeout := time.Duration(settings.DefaultConnectTimeoutMs) * time.Millisecond
	if idleTimeout <= 0 {
		idleTimeout = time.Duration(settings.DefaultIdleTimeoutMs) * time.Millisecond
	}

	dialCtx, cancel := context.WithTimeout(ctx, connectTimeout)
	defer cancel()

	muxSess, carrierMode, err := m.ensureHopMuxSession(dialCtx, hs, hop, policy, settings.AutoUpgradeSiteProxy, false, connectTimeout)
	if err != nil {
		releaseSlots()
		return fail(ErrorFromMuxReset(err))
	}
	hs.cipherSuite.Store(uint32(muxSess.CipherSuite()))
	hs.carrierMode.Store(carrierMode)

	if hello, ok := muxSess.NegotiatedHello(); ok && !hello.UDPTunnelSupported() {
		releaseSlots()
		return fail(&Error{Code: CodeUnsupported, WireCode: mux.ResetCodeUnsupported, Message: "remote endpoint does not support UDP tunnel"})
	}

	st, err := muxSess.OpenUDPTunnelStream(dialCtx, mux.UDPOpenRequest{
		Version:       mux.TunnelOpenVersion,
		Family:        family,
		IdleTimeoutMs: uint32(idleTimeout / time.Millisecond),
	})
	if err != nil {
		releaseSlots()
		return fail(ErrorFromMuxReset(err))
	}
	if err := st.WaitConnected(dialCtx); err != nil {
		_ = st.AbortLocal(mux.ResetCodeConnectFailed, err.Error())
		releaseSlots()
		return fail(ErrorFromMuxReset(err))
	}

	released = true
	uc := &UDPConn{
		mgr:       m,
		stream:    st,
		hopSiteID: hop.SiteID,
		policy:    policy,
		br:        bufio.NewReaderSize(st, 64*1024),
		bytesIn:   &hs.bytesIn,
		bytesOut:  &hs.bytesOut,
	}
	uc.onClose = func() {
		hs.mu.Lock()
		delete(hs.udpConns, uc)
		hs.mu.Unlock()
		hs.activeStreams.Add(-1)
		m.globalActive.Add(-1)
	}
	hs.mu.Lock()
	hs.udpConns[uc] = struct{}{}
	hs.mu.Unlock()
	return uc, nil
}

func (c *UDPConn) SendDatagram(atyp uint8, addr []byte, port uint16, payload []byte) error {
	var host string
	switch atyp {
	case mux.UDPAddrIPv4, mux.UDPAddrIPv6:
		host = net.IP(addr).String()
	case mux.UDPAddrDomain:
		host = string(addr)
	default:
		return &Error{Code: CodeInvalidArgument, Message: fmt.Sprintf("unsupported UDP atyp 0x%02x", atyp)}
	}
	policy := c.policy
	if c.mgr != nil && c.mgr.provider != nil && c.hopSiteID != "" {
		if hop, ok := c.mgr.provider.ResolveHop(c.hopSiteID); ok && hop != nil && hop.CompiledPolicy != nil {
			policy = hop.CompiledPolicy
		}
	}
	if policy != nil {
		if err := policy.CheckHostPort(host, port); err != nil {
			return err
		}
	}
	wire, err := mux.EncodeUDPDatagram(mux.UDPDatagram{
		Atyp:    atyp,
		Addr:    addr,
		Port:    port,
		Payload: payload,
	})
	if err != nil {
		return err
	}
	c.writeMu.Lock()
	_, err = c.stream.Write(wire)
	c.writeMu.Unlock()
	if err != nil {
		return ErrorFromMuxReset(err)
	}
	if c.bytesOut != nil && len(payload) > 0 {
		c.bytesOut.Add(int64(len(payload)))
	}
	return nil
}

func (c *UDPConn) ReceiveDatagram() (mux.UDPDatagram, error) {
	c.readMu.Lock()
	defer c.readMu.Unlock()

	atyp, err := c.br.ReadByte()
	if err != nil {
		if errors.Is(err, io.EOF) {
			return mux.UDPDatagram{}, io.EOF
		}
		return mux.UDPDatagram{}, ErrorFromMuxReset(err)
	}
	var addr []byte
	switch atyp {
	case mux.UDPAddrIPv4:
		addr = make([]byte, 4)
		if _, err := io.ReadFull(c.br, addr); err != nil {
			return mux.UDPDatagram{}, err
		}
	case mux.UDPAddrIPv6:
		addr = make([]byte, 16)
		if _, err := io.ReadFull(c.br, addr); err != nil {
			return mux.UDPDatagram{}, err
		}
	case mux.UDPAddrDomain:
		dlen, err := c.br.ReadByte()
		if err != nil {
			return mux.UDPDatagram{}, err
		}
		if dlen == 0 {
			return mux.UDPDatagram{}, &Error{Code: CodeProtocolError, Message: "empty UDP domain"}
		}
		addr = make([]byte, int(dlen))
		if _, err := io.ReadFull(c.br, addr); err != nil {
			return mux.UDPDatagram{}, err
		}
	default:
		return mux.UDPDatagram{}, &Error{Code: CodeProtocolError, Message: fmt.Sprintf("unsupported UDP atyp 0x%02x", atyp)}
	}

	var tail [4]byte
	if _, err := io.ReadFull(c.br, tail[:]); err != nil {
		return mux.UDPDatagram{}, err
	}
	port := binary.BigEndian.Uint16(tail[0:2])
	dlen := int(binary.BigEndian.Uint16(tail[2:4]))
	payload := make([]byte, dlen)
	if dlen > 0 {
		if _, err := io.ReadFull(c.br, payload); err != nil {
			return mux.UDPDatagram{}, err
		}
	}
	if c.bytesIn != nil && len(payload) > 0 {
		c.bytesIn.Add(int64(len(payload)))
	}
	return mux.UDPDatagram{
		Atyp:    atyp,
		Addr:    addr,
		Port:    port,
		Payload: payload,
	}, nil
}

func (c *UDPConn) Close() error {
	var err error
	c.closeOnce.Do(func() {
		err = c.stream.Close()
		if c.onClose != nil {
			c.onClose()
		}
	})
	return err
}
