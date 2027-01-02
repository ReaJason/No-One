package tunnelproxy

import (
	"bufio"
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"net/netip"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"noone/internal/comm/mux"
	"noone/internal/comm/tunnel"
	"noone/internal/store"
)

const (
	socks5Version = 0x05

	socks5MethodNoAuth       = 0x00
	socks5MethodUserPass     = 0x02
	socks5MethodNoAcceptable = 0xFF

	socks5UserPassVersion = 0x01
	socks5UserPassSuccess = 0x00
	socks5UserPassFailure = 0x01

	socks5CmdConnect      = 0x01
	socks5CmdBind         = 0x02
	socks5CmdUDPAssociate = 0x03

	socks5AtypIPv4   = 0x01
	socks5AtypDomain = 0x03
	socks5AtypIPv6   = 0x04

	socks5RepSucceeded          = 0x00
	socks5RepGeneralFailure     = 0x01
	socks5RepCmdNotSupported    = 0x07
	socks5RepAddrTypeNotSupport = 0x08

	maxUDPPacketBytes = 65535
)

func (p *proxyInstance) handleSOCKS5(conn net.Conn, br *bufio.Reader) {
	_ = conn.SetDeadline(time.Now().Add(socks5HandshakeTimeout))

	// 1. Method negotiation: VER(1) + NMETHODS(1) + METHODS(NMETHODS)
	var methodHdr [2]byte
	if _, err := io.ReadFull(br, methodHdr[:]); err != nil {
		p.failedDials.Add(1)
		p.recordError(fmt.Sprintf("socks5 method header read failed: %v", err))
		return
	}
	if methodHdr[0] != socks5Version {
		p.failedDials.Add(1)
		p.recordError(fmt.Sprintf("socks5 invalid negotiation version 0x%02x", methodHdr[0]))
		return
	}

	methods := make([]byte, int(methodHdr[1]))
	if len(methods) > 0 {
		if _, err := io.ReadFull(br, methods); err != nil {
			p.failedDials.Add(1)
			p.recordError(fmt.Sprintf("socks5 methods read failed: %v", err))
			return
		}
	}

	cfg := p.config()
	if cfg.ProxyUsername != "" || cfg.ProxyPassword != "" {
		if !slices.Contains(methods, socks5MethodUserPass) {
			_, _ = conn.Write([]byte{socks5Version, socks5MethodNoAcceptable})
			p.failedDials.Add(1)
			p.recordError("socks5 client did not offer Username/Password auth (0x02)")
			return
		}
		if _, err := conn.Write([]byte{socks5Version, socks5MethodUserPass}); err != nil {
			p.failedDials.Add(1)
			p.recordError(fmt.Sprintf("socks5 method reply write failed: %v", err))
			return
		}
		if !p.authenticateSOCKS5UserPass(conn, br, cfg.ProxyUsername, cfg.ProxyPassword) {
			return
		}
	} else {
		if !slices.Contains(methods, socks5MethodNoAuth) {
			_, _ = conn.Write([]byte{socks5Version, socks5MethodNoAcceptable})
			p.failedDials.Add(1)
			p.recordError("socks5 client did not offer No-Auth (0x00)")
			return
		}
		if _, err := conn.Write([]byte{socks5Version, socks5MethodNoAuth}); err != nil {
			p.failedDials.Add(1)
			p.recordError(fmt.Sprintf("socks5 method reply write failed: %v", err))
			return
		}
	}

	// 2. Request header: VER(1) + CMD(1) + RSV(1) + ATYP(1)
	var reqHdr [4]byte
	if _, err := io.ReadFull(br, reqHdr[:]); err != nil {
		p.failedDials.Add(1)
		p.recordError(fmt.Sprintf("socks5 request header read failed: %v", err))
		return
	}
	if reqHdr[0] != socks5Version || reqHdr[2] != 0x00 {
		_ = writeSOCKS5Reply(conn, socks5RepGeneralFailure)
		p.failedDials.Add(1)
		p.recordError(fmt.Sprintf("socks5 invalid request header ver=0x%02x rsv=0x%02x", reqHdr[0], reqHdr[2]))
		return
	}

	cmd := reqHdr[1]
	switch cmd {
	case socks5CmdConnect:
		host, port, family, rep, err := parseSOCKS5Target(br, reqHdr[3])
		if err != nil {
			_ = writeSOCKS5Reply(conn, rep)
			p.failedDials.Add(1)
			p.recordError(err.Error())
			return
		}
		_ = conn.SetDeadline(time.Time{})

		rt := p.currentRuntime()
		if rt == nil {
			_ = writeSOCKS5Reply(conn, socks5RepGeneralFailure)
			return
		}

		upstream, err := rt.dialTunnel(context.Background(), host, port, family)
		if err != nil {
			_ = writeSOCKS5Reply(conn, tunnel.SOCKS5ReplyCode(err))
			return
		}
		defer upstream.Close()

		if err := writeSOCKS5Reply(conn, socks5RepSucceeded); err != nil {
			p.recordError(fmt.Sprintf("socks5 success reply write failed: %v", err))
			return
		}

		var clientStream io.ReadWriteCloser = conn
		if br.Buffered() > 0 {
			clientStream = &bufferedConn{Conn: conn, r: br}
		}
		relayBidirectional(clientStream, upstream)

	case socks5CmdBind:
		host, port, _, rep, err := parseSOCKS5TargetAllowZeroPort(br, reqHdr[3])
		if err != nil {
			_ = writeSOCKS5Reply(conn, rep)
			p.failedDials.Add(1)
			p.recordError(err.Error())
			return
		}
		_ = conn.SetDeadline(time.Time{})
		rt := p.currentRuntime()
		if rt == nil {
			_ = writeSOCKS5Reply(conn, socks5RepGeneralFailure)
			return
		}
		p.handleSOCKS5Bind(conn, br, rt, host, port)

	case socks5CmdUDPAssociate:
		host, port, family, rep, err := parseSOCKS5TargetAllowZeroPort(br, reqHdr[3])
		if err != nil {
			_ = writeSOCKS5Reply(conn, rep)
			p.failedDials.Add(1)
			p.recordError(err.Error())
			return
		}
		_ = conn.SetDeadline(time.Time{})
		rt := p.currentRuntime()
		if rt == nil {
			_ = writeSOCKS5Reply(conn, socks5RepGeneralFailure)
			return
		}
		p.handleSOCKS5UDPAssociate(conn, br, rt, host, port, family)

	default:
		_ = writeSOCKS5Reply(conn, socks5RepCmdNotSupported)
		p.failedDials.Add(1)
		p.recordError(fmt.Sprintf("socks5 unsupported command 0x%02x", cmd))
	}
}

func (p *proxyInstance) authenticateSOCKS5UserPass(conn net.Conn, br *bufio.Reader, wantUser, wantPass string) bool {
	var authHdr [2]byte
	if _, err := io.ReadFull(br, authHdr[:]); err != nil {
		p.failedDials.Add(1)
		p.recordError(fmt.Sprintf("socks5 auth header read failed: %v", err))
		return false
	}
	if authHdr[0] != socks5UserPassVersion {
		_, _ = conn.Write([]byte{socks5UserPassVersion, socks5UserPassFailure})
		p.failedDials.Add(1)
		p.recordError(fmt.Sprintf("socks5 invalid auth subnegotiation version 0x%02x", authHdr[0]))
		return false
	}
	ulen := int(authHdr[1])
	uname := make([]byte, ulen)
	if ulen > 0 {
		if _, err := io.ReadFull(br, uname); err != nil {
			p.failedDials.Add(1)
			p.recordError(fmt.Sprintf("socks5 auth username read failed: %v", err))
			return false
		}
	}
	var plenBuf [1]byte
	if _, err := io.ReadFull(br, plenBuf[:]); err != nil {
		p.failedDials.Add(1)
		p.recordError(fmt.Sprintf("socks5 auth password length read failed: %v", err))
		return false
	}
	plen := int(plenBuf[0])
	passwd := make([]byte, plen)
	if plen > 0 {
		if _, err := io.ReadFull(br, passwd); err != nil {
			p.failedDials.Add(1)
			p.recordError(fmt.Sprintf("socks5 auth password read failed: %v", err))
			return false
		}
	}
	if !constantTimeCredentialsMatch(uname, passwd, wantUser, wantPass) {
		_, _ = conn.Write([]byte{socks5UserPassVersion, socks5UserPassFailure})
		p.failedDials.Add(1)
		p.recordError("socks5 username/password authentication failed")
		return false
	}
	if _, err := conn.Write([]byte{socks5UserPassVersion, socks5UserPassSuccess}); err != nil {
		p.failedDials.Add(1)
		p.recordError(fmt.Sprintf("socks5 auth reply write failed: %v", err))
		return false
	}
	return true
}

func (p *proxyInstance) handleSOCKS5UDPAssociate(conn net.Conn, br *bufio.Reader, rt *proxyRuntime, dstHost string, dstPort uint16, family uint8) {
	listenHost := p.config().ListenHost
	if err := ValidateListenHostWithAllowlist(listenHost, p.allowedListenHosts()); err != nil {
		_ = writeSOCKS5Reply(conn, socks5RepGeneralFailure)
		p.failedDials.Add(1)
		p.recordError(err.Error())
		return
	}

	udpNetwork := "udp4"
	if ip := net.ParseIP(listenHost); ip != nil && ip.To4() == nil {
		udpNetwork = "udp6"
	}
	var lc net.ListenConfig
	udpConn, err := lc.ListenPacket(rt.ctx, udpNetwork, net.JoinHostPort(listenHost, "0"))
	if err != nil {
		_ = writeSOCKS5Reply(conn, socks5RepGeneralFailure)
		p.failedDials.Add(1)
		p.recordError(fmt.Sprintf("socks5 udp listen failed: %v", err))
		return
	}
	defer udpConn.Close()

	udpUpstream, err := rt.dialUDPTunnel(context.Background(), family)
	if err != nil {
		_ = writeSOCKS5Reply(conn, tunnel.SOCKS5ReplyCode(err))
		return
	}
	defer udpUpstream.Close()

	udpAddr, ok := udpConn.LocalAddr().(*net.UDPAddr)
	if !ok {
		_ = writeSOCKS5Reply(conn, socks5RepGeneralFailure)
		return
	}
	if err := writeSOCKS5ReplyAddr(conn, socks5RepSucceeded, udpAddr.IP, uint16(udpAddr.Port)); err != nil {
		p.recordError(fmt.Sprintf("socks5 udp reply write failed: %v", err))
		return
	}

	var expectedClientIP net.IP
	if parsed := net.ParseIP(dstHost); parsed != nil && !parsed.IsUnspecified() {
		expectedClientIP = parsed
	}
	var clientAddrMu sync.Mutex
	var clientUDPAddr *net.UDPAddr
	if expectedClientIP != nil && dstPort > 0 {
		clientUDPAddr = &net.UDPAddr{IP: expectedClientIP, Port: int(dstPort)}
	}

	doneCh := make(chan struct{})
	var closeDone sync.Once
	stopAll := func() {
		closeDone.Do(func() {
			close(doneCh)
			_ = udpConn.Close()
			_ = udpUpstream.Close()
		})
	}
	defer stopAll()

	// Watch TCP control connection: RFC 1928 requires UDP association to terminate when TCP closes.
	var wg sync.WaitGroup
	wg.Add(3)
	go func() {
		defer wg.Done()
		_, _ = io.Copy(io.Discard, br)
		stopAll()
	}()

	loopbackOnlyUDP := store.IsLoopbackTunnelListenHost(listenHost)
	var tcpPeerIP net.IP
	if tcpRemote, ok := conn.RemoteAddr().(*net.TCPAddr); ok && tcpRemote.IP != nil {
		tcpPeerIP = tcpRemote.IP
	}

	// Local/bridge UDP -> Mux UDP stream
	go func() {
		defer wg.Done()
		buf := make([]byte, maxUDPPacketBytes)
		for {
			n, srcAddr, rErr := udpConn.ReadFrom(buf)
			if rErr != nil {
				stopAll()
				return
			}
			srcUDP, ok := srcAddr.(*net.UDPAddr)
			if !ok {
				continue
			}
			if loopbackOnlyUDP {
				if !srcUDP.IP.IsLoopback() {
					continue
				}
			} else if !srcUDP.IP.IsLoopback() && (tcpPeerIP == nil || !srcUDP.IP.Equal(tcpPeerIP)) {
				continue
			}
			if expectedClientIP != nil && !srcUDP.IP.Equal(expectedClientIP) {
				continue
			}
			if dstPort > 0 && srcUDP.Port != int(dstPort) {
				continue
			}
			clientAddrMu.Lock()
			locked := clientUDPAddr
			if locked != nil && (!locked.IP.Equal(srcUDP.IP) || locked.Port != srcUDP.Port) {
				clientAddrMu.Unlock()
				continue
			}
			clientAddrMu.Unlock()

			atyp, targetAddr, targetPort, payload, pErr := parseSOCKS5UDPPacket(buf[:n])
			if pErr != nil {
				p.recordError(pErr.Error())
				continue
			}

			clientAddrMu.Lock()
			if clientUDPAddr == nil {
				clientUDPAddr = &net.UDPAddr{
					IP:   append(net.IP(nil), srcUDP.IP...),
					Port: srcUDP.Port,
					Zone: srcUDP.Zone,
				}
			} else if !clientUDPAddr.IP.Equal(srcUDP.IP) || clientUDPAddr.Port != srcUDP.Port {
				clientAddrMu.Unlock()
				continue
			}
			clientAddrMu.Unlock()
			if sErr := udpUpstream.SendDatagram(atyp, targetAddr, targetPort, payload); sErr != nil {
				p.recordError(fmt.Sprintf("socks5 udp send failed: %v", sErr))
				stopAll()
				return
			}
			p.bytesOut.Add(int64(len(payload)))
		}
	}()

	// Mux UDP stream -> Local loopback UDP
	go func() {
		defer wg.Done()
		for {
			dgram, rErr := udpUpstream.ReceiveDatagram()
			if rErr != nil {
				stopAll()
				return
			}
			clientAddrMu.Lock()
			dst := clientUDPAddr
			clientAddrMu.Unlock()
			if dst == nil {
				continue
			}
			pkt, eErr := encodeSOCKS5UDPPacket(dgram)
			if eErr != nil {
				continue
			}
			if _, wErr := udpConn.WriteTo(pkt, dst); wErr != nil {
				stopAll()
				return
			}
			p.bytesIn.Add(int64(len(dgram.Payload)))
		}
	}()

	select {
	case <-doneCh:
	case <-rt.ctx.Done():
		stopAll()
	}
	_ = conn.Close()
	wg.Wait()
}

func (p *proxyInstance) handleSOCKS5Bind(conn net.Conn, br *bufio.Reader, rt *proxyRuntime, bindHost string, bindPort uint16) {
	if bindHost == "" {
		bindHost = "0.0.0.0"
	}
	acceptCh := make(chan *mux.Stream, 1)
	ack, muxSess, bindID, err := rt.openReverseBind(context.Background(), bindHost, bindPort, true, func(st *mux.Stream) {
		select {
		case acceptCh <- st:
		default:
			_ = st.Close()
		}
	})
	if err != nil {
		_ = writeSOCKS5Reply(conn, tunnel.SOCKS5ReplyCode(err))
		return
	}

	boundIP := net.ParseIP(ack.BoundHost)
	if boundIP == nil {
		boundIP = net.IPv4zero
	}
	if err := writeSOCKS5ReplyAddr(conn, socks5RepSucceeded, boundIP, ack.BoundPort); err != nil {
		rt.closeReverseBind(muxSess, bindID)
		p.recordError(fmt.Sprintf("socks5 bind first reply write failed: %v", err))
		return
	}

	var stopPeek atomic.Bool
	stopCh := make(chan struct{})
	tcpClosed := make(chan struct{})
	peekDone := make(chan struct{})
	go func() {
		defer close(peekDone)
		if stopPeek.Load() {
			return
		}
		_, pErr := br.Peek(1)
		if stopPeek.Load() {
			return
		}
		if pErr != nil {
			close(tcpClosed)
			return
		}
		<-stopCh
	}()

	waitDur := rt.idleTimeout
	if waitDur <= 0 {
		waitDur = 90 * time.Second
	}
	waitTimer := time.NewTimer(waitDur)
	defer waitTimer.Stop()

	drainPendingAccept := func() {
		select {
		case stale := <-acceptCh:
			if stale != nil {
				_ = stale.Close()
			}
		default:
		}
	}

	var accepted *mux.Stream
	select {
	case accepted = <-acceptCh:
		stopPeek.Store(true)
		close(stopCh)
		_ = conn.SetReadDeadline(time.Now())
		<-peekDone
		_ = conn.SetReadDeadline(time.Time{})
	case <-waitTimer.C:
		stopPeek.Store(true)
		close(stopCh)
		_ = conn.SetReadDeadline(time.Now())
		<-peekDone
		_ = conn.SetReadDeadline(time.Time{})
		rt.closeReverseBind(muxSess, bindID)
		drainPendingAccept()
		_ = writeSOCKS5Reply(conn, socks5RepGeneralFailure)
		p.recordError(fmt.Sprintf("socks5 bind accept timed out after %s", waitDur))
		return
	case <-tcpClosed:
		stopPeek.Store(true)
		close(stopCh)
		<-peekDone
		rt.closeReverseBind(muxSess, bindID)
		drainPendingAccept()
		return
	case <-rt.ctx.Done():
		stopPeek.Store(true)
		close(stopCh)
		_ = conn.SetReadDeadline(time.Now())
		<-peekDone
		rt.closeReverseBind(muxSess, bindID)
		drainPendingAccept()
		return
	}
	if accepted == nil {
		rt.closeReverseBind(muxSess, bindID)
		_ = writeSOCKS5Reply(conn, socks5RepGeneralFailure)
		return
	}
	muxSess.UnregisterReverseBindHandler(bindID)
	rt.releasePendingBindSlot()

	peerIP := net.IPv4zero
	var peerPort uint16
	if info := accepted.ReverseAccept(); info != nil {
		if len(info.PeerAddr) == 4 || len(info.PeerAddr) == 16 {
			peerIP = net.IP(info.PeerAddr)
		}
		peerPort = info.PeerPort
	}
	wrapped := rt.wrapReverseAcceptedStream(accepted)
	if wrapped == nil {
		_ = accepted.Close()
		_ = writeSOCKS5Reply(conn, socks5RepGeneralFailure)
		return
	}
	defer wrapped.Close()

	if err := writeSOCKS5ReplyAddr(conn, socks5RepSucceeded, peerIP, peerPort); err != nil {
		p.recordError(fmt.Sprintf("socks5 bind second reply write failed: %v", err))
		return
	}

	var clientStream io.ReadWriteCloser = conn
	if br.Buffered() > 0 {
		clientStream = &bufferedConn{Conn: conn, r: br}
	}
	relayBidirectional(clientStream, wrapped)
}

func parseSOCKS5UDPPacket(pkt []byte) (atyp uint8, addr []byte, port uint16, payload []byte, err error) {
	if len(pkt) < 10 {
		return 0, nil, 0, nil, fmt.Errorf("socks5 udp packet too short (%d bytes)", len(pkt))
	}
	if pkt[0] != 0x00 || pkt[1] != 0x00 {
		return 0, nil, 0, nil, fmt.Errorf("socks5 udp invalid RSV bytes 0x%02x%02x", pkt[0], pkt[1])
	}
	if pkt[2] != 0x00 {
		return 0, nil, 0, nil, fmt.Errorf("socks5 udp fragmented packet (FRAG=0x%02x) rejected", pkt[2])
	}
	atyp = pkt[3]
	off := 4
	switch atyp {
	case socks5AtypIPv4:
		if len(pkt) < off+4+2 {
			return 0, nil, 0, nil, fmt.Errorf("socks5 udp truncated IPv4 address")
		}
		addr = append([]byte(nil), pkt[off:off+4]...)
		off += 4
	case socks5AtypDomain:
		dlen := int(pkt[off])
		off++
		if dlen == 0 || len(pkt) < off+dlen+2 {
			return 0, nil, 0, nil, fmt.Errorf("socks5 udp invalid domain length")
		}
		domain := string(pkt[off : off+dlen])
		if vErr := mux.ValidateTunnelHost(domain); vErr != nil {
			return 0, nil, 0, nil, fmt.Errorf("socks5 udp invalid domain %q: %w", domain, vErr)
		}
		addr = append([]byte(nil), pkt[off:off+dlen]...)
		off += dlen
	case socks5AtypIPv6:
		if len(pkt) < off+16+2 {
			return 0, nil, 0, nil, fmt.Errorf("socks5 udp truncated IPv6 address")
		}
		addr = append([]byte(nil), pkt[off:off+16]...)
		off += 16
	default:
		return 0, nil, 0, nil, fmt.Errorf("socks5 udp unsupported atyp 0x%02x", atyp)
	}
	port = binary.BigEndian.Uint16(pkt[off : off+2])
	if port == 0 {
		return 0, nil, 0, nil, fmt.Errorf("socks5 udp target port 0 is invalid")
	}
	off += 2
	payload = pkt[off:]
	return atyp, addr, port, payload, nil
}

func encodeSOCKS5UDPPacket(d mux.UDPDatagram) ([]byte, error) {
	switch d.Atyp {
	case mux.UDPAddrIPv4:
		if len(d.Addr) != 4 {
			return nil, fmt.Errorf("invalid IPv4 addr len %d", len(d.Addr))
		}
		out := make([]byte, 4+4+2+len(d.Payload))
		out[3] = socks5AtypIPv4
		copy(out[4:8], d.Addr)
		binary.BigEndian.PutUint16(out[8:10], d.Port)
		copy(out[10:], d.Payload)
		return out, nil
	case mux.UDPAddrIPv6:
		if len(d.Addr) != 16 {
			return nil, fmt.Errorf("invalid IPv6 addr len %d", len(d.Addr))
		}
		out := make([]byte, 4+16+2+len(d.Payload))
		out[3] = socks5AtypIPv6
		copy(out[4:20], d.Addr)
		binary.BigEndian.PutUint16(out[20:22], d.Port)
		copy(out[22:], d.Payload)
		return out, nil
	case mux.UDPAddrDomain:
		if len(d.Addr) == 0 || len(d.Addr) > 255 {
			return nil, fmt.Errorf("invalid domain len %d", len(d.Addr))
		}
		out := make([]byte, 4+1+len(d.Addr)+2+len(d.Payload))
		out[3] = socks5AtypDomain
		out[4] = byte(len(d.Addr))
		off := 5 + copy(out[5:], d.Addr)
		binary.BigEndian.PutUint16(out[off:off+2], d.Port)
		copy(out[off+2:], d.Payload)
		return out, nil
	default:
		return nil, fmt.Errorf("unsupported UDP atyp 0x%02x", d.Atyp)
	}
}

func parseSOCKS5Target(br *bufio.Reader, atyp byte) (host string, port uint16, family uint8, rep byte, err error) {
	host, port, family, rep, err = parseSOCKS5TargetAllowZeroPort(br, atyp)
	if err != nil {
		return "", 0, 0, rep, err
	}
	if port == 0 {
		return "", 0, 0, socks5RepAddrTypeNotSupport, fmt.Errorf("socks5 invalid target port 0 for host %q", host)
	}
	return host, port, family, socks5RepSucceeded, nil
}

func parseSOCKS5TargetAllowZeroPort(br *bufio.Reader, atyp byte) (host string, port uint16, family uint8, rep byte, err error) {
	switch atyp {
	case socks5AtypIPv4:
		var buf [6]byte
		if _, err = io.ReadFull(br, buf[:]); err != nil {
			return "", 0, 0, socks5RepGeneralFailure, fmt.Errorf("socks5 read IPv4 target: %w", err)
		}
		host = net.IP(buf[0:4]).String()
		port = binary.BigEndian.Uint16(buf[4:6])
		family = mux.FamilyIPv4

	case socks5AtypDomain:
		var lenBuf [1]byte
		if _, err = io.ReadFull(br, lenBuf[:]); err != nil {
			return "", 0, 0, socks5RepGeneralFailure, fmt.Errorf("socks5 read domain length: %w", err)
		}
		dlen := int(lenBuf[0])
		if dlen == 0 {
			return "", 0, 0, socks5RepAddrTypeNotSupport, fmt.Errorf("socks5 empty domain name")
		}
		buf := make([]byte, dlen+2)
		if _, err = io.ReadFull(br, buf); err != nil {
			return "", 0, 0, socks5RepGeneralFailure, fmt.Errorf("socks5 read domain target: %w", err)
		}
		host = string(buf[:dlen])
		if vErr := mux.ValidateTunnelHost(host); vErr != nil {
			return "", 0, 0, socks5RepAddrTypeNotSupport, fmt.Errorf("socks5 invalid domain %q: %w", host, vErr)
		}
		port = binary.BigEndian.Uint16(buf[dlen : dlen+2])
		family = mux.FamilyAny

	case socks5AtypIPv6:
		var buf [18]byte
		if _, err = io.ReadFull(br, buf[:]); err != nil {
			return "", 0, 0, socks5RepGeneralFailure, fmt.Errorf("socks5 read IPv6 target: %w", err)
		}
		var v6 [16]byte
		copy(v6[:], buf[0:16])
		host = netip.AddrFrom16(v6).String()
		port = binary.BigEndian.Uint16(buf[16:18])
		family = mux.FamilyIPv6

	default:
		return "", 0, 0, socks5RepAddrTypeNotSupport, fmt.Errorf("socks5 unsupported address type 0x%02x", atyp)
	}

	return host, port, family, socks5RepSucceeded, nil
}

func writeSOCKS5Reply(w io.Writer, rep byte) error {
	reply := [10]byte{socks5Version, rep, 0x00, socks5AtypIPv4, 0, 0, 0, 0, 0, 0}
	_, err := w.Write(reply[:])
	return err
}

func writeSOCKS5ReplyAddr(w io.Writer, rep byte, ip net.IP, port uint16) error {
	if v4 := ip.To4(); v4 != nil {
		var reply [10]byte
		reply[0] = socks5Version
		reply[1] = rep
		reply[2] = 0x00
		reply[3] = socks5AtypIPv4
		copy(reply[4:8], v4)
		binary.BigEndian.PutUint16(reply[8:10], port)
		_, err := w.Write(reply[:])
		return err
	}
	v6 := ip.To16()
	if v6 == nil {
		return writeSOCKS5Reply(w, rep)
	}
	var reply [22]byte
	reply[0] = socks5Version
	reply[1] = rep
	reply[2] = 0x00
	reply[3] = socks5AtypIPv6
	copy(reply[4:20], v6)
	binary.BigEndian.PutUint16(reply[20:22], port)
	_, err := w.Write(reply[:])
	return err
}
