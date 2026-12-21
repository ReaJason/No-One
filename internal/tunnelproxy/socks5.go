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
	"time"

	"noone/internal/comm/mux"
	"noone/internal/comm/tunnel"
)

const (
	socks5Version = 0x05

	socks5MethodNoAuth       = 0x00
	socks5MethodNoAcceptable = 0xFF

	socks5CmdConnect = 0x01

	socks5AtypIPv4   = 0x01
	socks5AtypDomain = 0x03
	socks5AtypIPv6   = 0x04

	socks5RepSucceeded          = 0x00
	socks5RepGeneralFailure     = 0x01
	socks5RepCmdNotSupported    = 0x07
	socks5RepAddrTypeNotSupport = 0x08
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
	if reqHdr[1] != socks5CmdConnect {
		_ = writeSOCKS5Reply(conn, socks5RepCmdNotSupported)
		p.failedDials.Add(1)
		p.recordError(fmt.Sprintf("socks5 unsupported command 0x%02x", reqHdr[1]))
		return
	}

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
}

func parseSOCKS5Target(br *bufio.Reader, atyp byte) (host string, port uint16, family uint8, rep byte, err error) {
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

	if port == 0 {
		return "", 0, 0, socks5RepAddrTypeNotSupport, fmt.Errorf("socks5 invalid target port 0 for host %q", host)
	}
	return host, port, family, socks5RepSucceeded, nil
}

func writeSOCKS5Reply(w io.Writer, rep byte) error {
	reply := [10]byte{socks5Version, rep, 0x00, socks5AtypIPv4, 0, 0, 0, 0, 0, 0}
	_, err := w.Write(reply[:])
	return err
}
