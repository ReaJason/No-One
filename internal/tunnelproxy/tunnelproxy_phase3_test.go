package tunnelproxy_test

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"noone/internal/comm/envelope"
	"noone/internal/comm/handshake"
	"noone/internal/comm/mux"
	"noone/internal/comm/session"
	"noone/internal/comm/tunnel"
	"noone/internal/tunnelproxy"
)

type localMuxEndpointSession struct {
	epID   [envelope.EndpointIDSize]byte
	client *mux.Session
	server *mux.Session

	bindMu sync.Mutex
	binds  map[uint32]net.Listener
}

func newLocalMuxEndpointSession(t *testing.T) *localMuxEndpointSession {
	t.Helper()
	psk := bytes.Repeat([]byte{0x44}, envelope.KeySize)
	var base [envelope.SiteBaseIDSize]byte
	copy(base[:], bytes.Repeat([]byte{0x77}, envelope.SiteBaseIDSize))
	keys, err := envelope.DeriveKeys(psk, base)
	if err != nil {
		t.Fatalf("DeriveKeys: %v", err)
	}
	var cSalt, sSalt [envelope.SessionSaltSize]byte
	sk, err := envelope.DeriveSessionKeys(keys.PRK, envelope.SuiteAES128GCM, cSalt, sSalt)
	if err != nil {
		t.Fatalf("DeriveSessionKeys: %v", err)
	}
	cCodec, err := envelope.NewSessionCodec(sk, true)
	if err != nil {
		t.Fatalf("NewSessionCodec client: %v", err)
	}
	sCodec, err := envelope.NewSessionCodec(sk, false)
	if err != nil {
		t.Fatalf("NewSessionCodec server: %v", err)
	}

	ct, st := mux.NewPipeTransports()
	ep := &localMuxEndpointSession{
		epID:  envelope.MakeEndpointID(base, [envelope.WorkerSubIDSize]byte{1}),
		binds: make(map[uint32]net.Listener),
	}

	client, err := mux.NewSession(ct, mux.Config{
		Role:  mux.RoleClient,
		Codec: cCodec,
	})
	if err != nil {
		t.Fatalf("mux.NewSession client: %v", err)
	}
	server, err := mux.NewSession(st, mux.Config{
		Role:         mux.RoleServer,
		Codec:        sCodec,
		UnaryHandler: ep.handleStream0RPC,
	})
	if err != nil {
		t.Fatalf("mux.NewSession server: %v", err)
	}
	ep.client = client
	ep.server = server
	go ep.acceptLoop()

	t.Cleanup(func() {
		ep.closeAllBinds()
		_ = client.Close()
		_ = server.Close()
		client.Wait()
		server.Wait()
	})
	return ep
}

func (e *localMuxEndpointSession) closeAllBinds() {
	e.bindMu.Lock()
	for id, ln := range e.binds {
		_ = ln.Close()
		delete(e.binds, id)
	}
	e.bindMu.Unlock()
}

func (e *localMuxEndpointSession) handleStream0RPC(_ context.Context, req map[string]any) (map[string]any, uint8, error) {
	op, _ := req["op"].(string)
	switch op {
	case "bind_open":
		var bindID uint32
		switch v := req["bind_id"].(type) {
		case int64:
			bindID = uint32(v)
		case uint64:
			bindID = uint32(v)
		case int32:
			bindID = uint32(v)
		}
		bindHost, _ := req["bind_host"].(string)
		if bindHost == "" {
			bindHost = "127.0.0.1"
		}
		var bindPort int
		switch v := req["bind_port"].(type) {
		case int64:
			bindPort = int(v)
		case uint64:
			bindPort = int(v)
		case int32:
			bindPort = int(v)
		}
		singleAccept, _ := req["single_accept"].(bool)

		ln, err := net.Listen("tcp", net.JoinHostPort(bindHost, strconv.Itoa(bindPort)))
		if err != nil {
			return map[string]any{ //nolint:nilerr // simulated bind error frame
				"status":        "error",
				"op":            "bind_ack",
				"bind_id":       int64(bindID),
				"ok":            false,
				"bound_port":    0,
				"error_message": err.Error(),
			}, envelope.SessFlagError, nil
		}
		tcpAddr, ok := ln.Addr().(*net.TCPAddr)
		if !ok {
			_ = ln.Close()
			return map[string]any{"status": "error"}, envelope.SessFlagError, nil
		}
		boundPort := tcpAddr.Port
		e.bindMu.Lock()
		if old := e.binds[bindID]; old != nil {
			_ = old.Close()
		}
		e.binds[bindID] = ln
		e.bindMu.Unlock()

		go e.serveReverseListener(bindID, ln, singleAccept)

		return map[string]any{
			"status":     "ok",
			"op":         "bind_ack",
			"bind_id":    int64(bindID),
			"ok":         true,
			"bound_host": bindHost,
			"bound_port": boundPort,
		}, 0, nil

	case "bind_close":
		var bindID uint32
		switch v := req["bind_id"].(type) {
		case int64:
			bindID = uint32(v)
		case uint64:
			bindID = uint32(v)
		case int32:
			bindID = uint32(v)
		}
		e.bindMu.Lock()
		ln := e.binds[bindID]
		delete(e.binds, bindID)
		e.bindMu.Unlock()
		if ln != nil {
			_ = ln.Close()
		}
		return map[string]any{
			"status":  "ok",
			"op":      "bind_ack",
			"bind_id": int64(bindID),
			"ok":      true,
			"closed":  true,
		}, 0, nil
	}
	return map[string]any{"status": "ok"}, 0, nil
}

func (e *localMuxEndpointSession) serveReverseListener(bindID uint32, ln net.Listener, singleAccept bool) {
	for {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		ra, ok := conn.RemoteAddr().(*net.TCPAddr)
		if !ok {
			_ = conn.Close()
			continue
		}
		ip := ra.IP.To4()
		atyp := mux.UDPAddrIPv4
		if ip == nil {
			ip = ra.IP.To16()
			atyp = mux.UDPAddrIPv6
		}
		st, err := e.server.OpenReverseAcceptStream(context.Background(), mux.ReverseAcceptInfo{
			BindID:   bindID,
			Atyp:     atyp,
			PeerAddr: ip,
			PeerPort: uint16(ra.Port),
		})
		if err != nil {
			_ = conn.Close()
			continue
		}
		go func(c net.Conn, s *mux.Stream) {
			defer c.Close()
			defer s.Close()
			var wg sync.WaitGroup
			wg.Add(2)
			go func() {
				defer wg.Done()
				_, _ = io.Copy(s, c)
				_ = s.CloseWrite()
			}()
			go func() {
				defer wg.Done()
				_, _ = io.Copy(c, s)
				if tc, ok := c.(*net.TCPConn); ok {
					_ = tc.CloseWrite()
				}
			}()
			wg.Wait()
		}(conn, st)

		if singleAccept {
			e.bindMu.Lock()
			if e.binds[bindID] == ln {
				delete(e.binds, bindID)
			}
			e.bindMu.Unlock()
			_ = ln.Close()
			return
		}
	}
}

func readFramedUDP(br *bufio.Reader) (mux.UDPDatagram, error) {
	atyp, err := br.ReadByte()
	if err != nil {
		return mux.UDPDatagram{}, err
	}
	var addr []byte
	switch atyp {
	case mux.UDPAddrIPv4:
		addr = make([]byte, 4)
		if _, err := io.ReadFull(br, addr); err != nil {
			return mux.UDPDatagram{}, err
		}
	case mux.UDPAddrIPv6:
		addr = make([]byte, 16)
		if _, err := io.ReadFull(br, addr); err != nil {
			return mux.UDPDatagram{}, err
		}
	case mux.UDPAddrDomain:
		dlen, err := br.ReadByte()
		if err != nil {
			return mux.UDPDatagram{}, err
		}
		addr = make([]byte, int(dlen))
		if _, err := io.ReadFull(br, addr); err != nil {
			return mux.UDPDatagram{}, err
		}
	default:
		return mux.UDPDatagram{}, errors.New("invalid UDP atyp")
	}
	var tail [4]byte
	if _, err := io.ReadFull(br, tail[:]); err != nil {
		return mux.UDPDatagram{}, err
	}
	port := binary.BigEndian.Uint16(tail[0:2])
	dlen := int(binary.BigEndian.Uint16(tail[2:4]))
	payload := make([]byte, dlen)
	if dlen > 0 {
		if _, err := io.ReadFull(br, payload); err != nil {
			return mux.UDPDatagram{}, err
		}
	}
	return mux.UDPDatagram{Atyp: atyp, Addr: addr, Port: port, Payload: payload}, nil
}

func (e *localMuxEndpointSession) acceptLoop() {
	for {
		st, err := e.server.AcceptStream(context.Background())
		if err != nil {
			return
		}
		go func(s *mux.Stream) {
			switch s.TargetType() {
			case mux.StreamTargetUDPTunnel:
				pc, err := net.ListenPacket("udp4", "127.0.0.1:0")
				if err != nil {
					_ = s.AbortLocal(mux.ResetCodeIOFailed, err.Error())
					return
				}
				defer pc.Close()
				_ = e.server.SendTunnelOpenAck(s.ID())
				go func() {
					buf := make([]byte, 65535)
					for {
						n, ra, err := pc.ReadFrom(buf)
						if err != nil {
							return
						}
						ua, ok := ra.(*net.UDPAddr)
						if !ok {
							continue
						}
						pkt, err := mux.EncodeUDPDatagram(mux.UDPDatagram{
							Atyp: mux.UDPAddrIPv4, Addr: ua.IP.To4(), Port: uint16(ua.Port), Payload: buf[:n],
						})
						if err == nil {
							_, _ = s.Write(pkt)
						}
					}
				}()
				br := bufio.NewReaderSize(s, 64*1024)
				for {
					dg, err := readFramedUDP(br)
					if err != nil {
						return
					}
					var ip net.IP
					if dg.Atyp == mux.UDPAddrDomain {
						ips, err := net.LookupIP(string(dg.Addr))
						if err == nil && len(ips) > 0 {
							ip = ips[0]
						}
					} else {
						ip = net.IP(dg.Addr)
					}
					if ip != nil {
						_, _ = pc.WriteTo(dg.Payload, &net.UDPAddr{IP: ip, Port: int(dg.Port)})
					}
				}

			case mux.StreamTargetTunnel:
				req := s.TunnelOpen()
				if req == nil {
					_ = s.AbortLocal(mux.ResetCodeProtocolError, "missing tunnel open")
					return
				}
				conn, err := net.DialTimeout("tcp", net.JoinHostPort(req.Host, strconv.Itoa(int(req.Port))), 3*time.Second)
				if err != nil {
					_ = s.AbortLocal(mux.ResetCodeConnectFailed, err.Error())
					return
				}
				defer conn.Close()
				_ = e.server.SendTunnelOpenAck(s.ID())
				var wg sync.WaitGroup
				wg.Add(2)
				go func() {
					defer wg.Done()
					_, _ = io.Copy(conn, s)
					if tc, ok := conn.(*net.TCPConn); ok {
						_ = tc.CloseWrite()
					}
				}()
				go func() {
					defer wg.Done()
					_, _ = io.Copy(s, conn)
					_ = s.CloseWrite()
				}()
				wg.Wait()
			}
		}(st)
	}
}

func (e *localMuxEndpointSession) EndpointID() [envelope.EndpointIDSize]byte { return e.epID }
func (e *localMuxEndpointSession) Capabilities(context.Context) (*handshake.EndpointCapabilities, error) {
	return nil, errors.New("unused")
}
func (e *localMuxEndpointSession) Handshake(context.Context) (*handshake.EndpointCapabilities, error) {
	return nil, errors.New("unused")
}
func (e *localMuxEndpointSession) CallAPI(context.Context, string, map[string]any) (map[string]any, error) {
	return nil, errors.New("unused")
}
func (e *localMuxEndpointSession) InvokePlugin(context.Context, session.PluginExecRequest) (*session.PluginExecResponse, error) {
	return nil, errors.New("unused")
}
func (e *localMuxEndpointSession) PluginLoad(context.Context, session.PluginLoadRequest) (*session.PluginLoadResponse, error) {
	return nil, errors.New("unused")
}
func (e *localMuxEndpointSession) PluginList(context.Context) (*session.PluginListResponse, error) {
	return nil, errors.New("unused")
}
func (e *localMuxEndpointSession) PluginUnload(context.Context, string) (*session.PluginUnloadResponse, error) {
	return nil, errors.New("unused")
}
func (e *localMuxEndpointSession) PluginPin(context.Context, string, bool) (*session.PluginPinResponse, error) {
	return nil, errors.New("unused")
}
func (e *localMuxEndpointSession) BlobBegin(context.Context, session.BlobBeginRequest) (*session.BlobBeginResponse, error) {
	return nil, errors.New("unused")
}
func (e *localMuxEndpointSession) BlobAppend(context.Context, session.BlobAppendRequest) (*session.BlobAppendResponse, error) {
	return nil, errors.New("unused")
}
func (e *localMuxEndpointSession) BlobAbort(context.Context, string) (*session.BlobAbortResponse, error) {
	return nil, errors.New("unused")
}
func (e *localMuxEndpointSession) UploadBlob(context.Context, []byte, []byte, int) (string, error) {
	return "", errors.New("unused")
}
func (e *localMuxEndpointSession) OpenStream(ctx context.Context, target string, args map[string]any) (*mux.Stream, error) {
	return e.client.OpenStream(ctx, target, args)
}
func (e *localMuxEndpointSession) EnsureStreamSession(context.Context, session.EnsureStreamOptions) (*mux.Session, handshake.TransportMode, error) {
	return e.client, handshake.TransportHTTPDuplex, nil
}
func (e *localMuxEndpointSession) UpgradeTransport(context.Context, handshake.TransportMode) (handshake.TransportMode, error) {
	return handshake.TransportHTTPDuplex, nil
}
func (e *localMuxEndpointSession) DowngradeTransport(context.Context) error { return nil }
func (e *localMuxEndpointSession) ActiveTransport() handshake.TransportMode {
	return handshake.TransportHTTPDuplex
}
func (e *localMuxEndpointSession) ActiveCipherSuite() envelope.CipherSuite {
	return envelope.SuiteAES128GCM
}
func (e *localMuxEndpointSession) MuxSession() *mux.Session { return e.client }
func (e *localMuxEndpointSession) CloseIdleConnections()    {}
func (e *localMuxEndpointSession) Revoke()                  {}

func setupLocalMuxTunnelProxy(t *testing.T, siteID string) (*localMuxEndpointSession, *tunnel.Manager, *tunnelproxy.Manager) {
	t.Helper()
	ep := newLocalMuxEndpointSession(t)
	topo := newStaticTopology()
	topo.Set(&tunnel.HopDescriptor{
		SiteID:         siteID,
		Runtime:        "java",
		Available:      true,
		RouteKey:       "rk-" + siteID,
		RouteChain:     []string{siteID},
		CompiledPolicy: tunnel.DefaultAllowAllPolicy(1),
		MaxStreams:     64,
	}, ep)
	tm, err := tunnel.NewManager(topo, tunnel.DefaultTunnelSettings())
	if err != nil {
		t.Fatalf("tunnel.NewManager: %v", err)
	}
	pm := tunnelproxy.NewManager(tm)
	t.Cleanup(func() {
		_ = pm.Close()
		tm.Close()
	})
	return ep, tm, pm
}

func socks5ReadReply(t *testing.T, conn net.Conn) (rep byte, addr net.IP, port uint16) {
	t.Helper()
	var hdr [4]byte
	if _, err := io.ReadFull(conn, hdr[:]); err != nil {
		t.Fatalf("read socks5 reply header: %v", err)
	}
	if hdr[0] != 0x05 {
		t.Fatalf("unexpected SOCKS5 ver %d", hdr[0])
	}
	rep = hdr[1]
	switch hdr[3] {
	case 0x01:
		var ip4 [4]byte
		if _, err := io.ReadFull(conn, ip4[:]); err != nil {
			t.Fatalf("read ip4: %v", err)
		}
		addr = net.IP(ip4[:])
	case 0x04:
		var ip6 [16]byte
		if _, err := io.ReadFull(conn, ip6[:]); err != nil {
			t.Fatalf("read ip6: %v", err)
		}
		addr = net.IP(ip6[:])
	case 0x03:
		var l [1]byte
		if _, err := io.ReadFull(conn, l[:]); err != nil {
			t.Fatalf("read domain len: %v", err)
		}
		dom := make([]byte, l[0])
		if _, err := io.ReadFull(conn, dom); err != nil {
			t.Fatalf("read domain: %v", err)
		}
	}
	var p [2]byte
	if _, err := io.ReadFull(conn, p[:]); err != nil {
		t.Fatalf("read port: %v", err)
	}
	port = binary.BigEndian.Uint16(p[:])
	return rep, addr, port
}

func TestSOCKS5UDPAssociateRealLoopbackEchoAndFragDrop(t *testing.T) {
	_, _, pm := setupLocalMuxTunnelProxy(t, "site-udp")
	ctx := context.Background()

	st, err := pm.Start(ctx, defaultProxyConfig("socks-udp", "site-udp", "127.0.0.1", 0))
	if err != nil {
		t.Fatalf("pm.Start: %v", err)
	}

	echoPC, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("ListenPacket echo: %v", err)
	}
	defer func() { _ = echoPC.Close() }()
	echoAddr, ok := echoPC.LocalAddr().(*net.UDPAddr)
	if !ok {
		t.Fatalf("unexpected LocalAddr type %T", echoPC.LocalAddr())
	}
	var echoRecvCount atomic.Int32
	go func() {
		buf := make([]byte, 2048)
		for {
			n, ra, err := echoPC.ReadFrom(buf)
			if err != nil {
				return
			}
			echoRecvCount.Add(1)
			_, _ = echoPC.WriteTo(append([]byte("echo:"), buf[:n]...), ra)
		}
	}()

	ctrlConn, err := net.DialTimeout("tcp", st.ListenAddr, 3*time.Second)
	if err != nil {
		t.Fatalf("dial socks5: %v", err)
	}
	defer ctrlConn.Close()
	_ = ctrlConn.SetDeadline(time.Now().Add(5 * time.Second))

	_, _ = ctrlConn.Write([]byte{0x05, 0x01, 0x00})
	var auth [2]byte
	if _, err := io.ReadFull(ctrlConn, auth[:]); err != nil || auth[1] != 0x00 {
		t.Fatalf("socks5 auth failed: %v %x", err, auth)
	}

	_, _ = ctrlConn.Write([]byte{0x05, 0x03, 0x00, 0x01, 0, 0, 0, 0, 0, 0})
	rep, bndIP, bndPort := socks5ReadReply(t, ctrlConn)
	if rep != 0x00 {
		t.Fatalf("UDP ASSOCIATE failed rep=0x%02x", rep)
	}
	if !bndIP.IsLoopback() {
		t.Fatalf("UDP relay must bind strictly to loopback, got %v", bndIP)
	}
	if bndPort == 0 {
		t.Fatalf("expected non-zero UDP relay port")
	}

	clientUDP, err := net.DialUDP("udp", nil, &net.UDPAddr{IP: bndIP, Port: int(bndPort)})
	if err != nil {
		t.Fatalf("DialUDP relay: %v", err)
	}
	defer clientUDP.Close()
	_ = clientUDP.SetDeadline(time.Now().Add(3 * time.Second))

	buildSocksUDP := func(frag byte, payload []byte) []byte {
		pkt := make([]byte, 10+len(payload))
		pkt[2] = frag
		pkt[3] = 0x01
		copy(pkt[4:8], echoAddr.IP.To4())
		binary.BigEndian.PutUint16(pkt[8:10], uint16(echoAddr.Port))
		copy(pkt[10:], payload)
		return pkt
	}

	if _, err := clientUDP.Write(buildSocksUDP(1, []byte("should-drop"))); err != nil {
		t.Fatalf("write frag packet: %v", err)
	}
	time.Sleep(40 * time.Millisecond)
	if echoRecvCount.Load() != 0 {
		t.Fatalf("fragmented UDP packet (FRAG!=0) should have been dropped")
	}

	if _, err := clientUDP.Write(buildSocksUDP(0, []byte("hello-socks-udp"))); err != nil {
		t.Fatalf("write valid udp packet: %v", err)
	}
	buf := make([]byte, 2048)
	n, err := clientUDP.Read(buf)
	if err != nil {
		t.Fatalf("read udp reply: %v", err)
	}
	if n <= 10 || buf[0] != 0 || buf[1] != 0 || buf[2] != 0 || buf[3] != 0x01 {
		t.Fatalf("invalid SOCKS5 UDP reply header: %x", buf[:n])
	}
	if got := string(buf[10:n]); got != "echo:hello-socks-udp" {
		t.Fatalf("unexpected UDP echo payload %q", got)
	}
}

func TestSOCKS5BindTwoReplyAndBidirectionalRelay(t *testing.T) {
	_, _, pm := setupLocalMuxTunnelProxy(t, "site-bind")
	ctx := context.Background()

	st, err := pm.Start(ctx, defaultProxyConfig("socks-bind", "site-bind", "127.0.0.1", 0))
	if err != nil {
		t.Fatalf("pm.Start: %v", err)
	}

	ctrlConn, err := net.DialTimeout("tcp", st.ListenAddr, 3*time.Second)
	if err != nil {
		t.Fatalf("dial socks5: %v", err)
	}
	defer ctrlConn.Close()
	_ = ctrlConn.SetDeadline(time.Now().Add(5 * time.Second))

	_, _ = ctrlConn.Write([]byte{0x05, 0x01, 0x00})
	var auth [2]byte
	if _, err := io.ReadFull(ctrlConn, auth[:]); err != nil || auth[1] != 0x00 {
		t.Fatalf("socks5 auth failed: %v %x", err, auth)
	}

	_, _ = ctrlConn.Write([]byte{0x05, 0x02, 0x00, 0x01, 127, 0, 0, 1, 0, 0})
	rep1, bndIP1, bndPort1 := socks5ReadReply(t, ctrlConn)
	if rep1 != 0x00 || bndPort1 == 0 {
		t.Fatalf("first BIND reply failed: rep=%d ip=%v port=%d", rep1, bndIP1, bndPort1)
	}

	peerConn, err := net.DialTimeout("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(int(bndPort1))), 3*time.Second)
	if err != nil {
		t.Fatalf("peer dial bound port: %v", err)
	}
	defer peerConn.Close()
	_ = peerConn.SetDeadline(time.Now().Add(5 * time.Second))

	rep2, peerIP2, peerPort2 := socks5ReadReply(t, ctrlConn)
	if rep2 != 0x00 || peerIP2 == nil || peerPort2 == 0 {
		t.Fatalf("second BIND reply failed: rep=%d ip=%v port=%d", rep2, peerIP2, peerPort2)
	}

	if _, err := peerConn.Write([]byte("peer->socks")); err != nil {
		t.Fatalf("peer write: %v", err)
	}
	var b1 [11]byte
	if _, err := io.ReadFull(ctrlConn, b1[:]); err != nil || string(b1[:]) != "peer->socks" {
		t.Fatalf("ctrl read mismatch: %q %v", string(b1[:]), err)
	}
	if _, err := ctrlConn.Write([]byte("socks->peer")); err != nil {
		t.Fatalf("ctrl write: %v", err)
	}
	var b2 [11]byte
	if _, err := io.ReadFull(peerConn, b2[:]); err != nil || string(b2[:]) != "socks->peer" {
		t.Fatalf("peer read mismatch: %q %v", string(b2[:]), err)
	}
}

func TestReverseManagerPersistentForwardAndStop(t *testing.T) {
	_, tm, _ := setupLocalMuxTunnelProxy(t, "site-rev")
	rm := tunnelproxy.NewReverseManager(tm, nil)
	defer rm.Close()

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen local target: %v", err)
	}
	defer func() { _ = ln.Close() }()
	lnAddr, ok := ln.Addr().(*net.TCPAddr)
	if !ok {
		t.Fatalf("unexpected target Addr type %T", ln.Addr())
	}
	targetPort := lnAddr.Port
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func(conn net.Conn) {
				defer conn.Close()
				_, _ = io.Copy(conn, conn)
			}(c)
		}
	}()

	ctx := context.Background()
	st, err := rm.Start(ctx, tunnelproxy.ReverseTunnelConfig{
		ID:              "rev-echo",
		SiteID:          "site-rev",
		Name:            "echo",
		RemoteBindHost:  "127.0.0.1",
		RemoteBindPort:  0,
		LocalTargetHost: "127.0.0.1",
		LocalTargetPort: targetPort,
		Enabled:         true,
	})
	if err != nil {
		t.Fatalf("rm.Start: %v", err)
	}
	if !st.Running || st.BoundPort <= 0 {
		t.Fatalf("unexpected reverse status: %+v", st)
	}

	remoteAddr := fmt.Sprintf("127.0.0.1:%d", st.BoundPort)
	var wg sync.WaitGroup
	for i := range 3 {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			c, err := net.DialTimeout("tcp", remoteAddr, 3*time.Second)
			if err != nil {
				t.Errorf("dial %s: %v", remoteAddr, err)
				return
			}
			defer c.Close()
			_ = c.SetDeadline(time.Now().Add(3 * time.Second))
			msg := fmt.Sprintf("rev-msg-%d", idx)
			if _, err := c.Write([]byte(msg)); err != nil {
				t.Errorf("write: %v", err)
				return
			}
			if tc, ok := c.(*net.TCPConn); ok {
				_ = tc.CloseWrite()
			}
			got, err := io.ReadAll(c)
			if err != nil || string(got) != msg {
				t.Errorf("read %q (err=%v), want %q", string(got), err, msg)
			}
		}(i)
	}
	wg.Wait()

	cur, ok := rm.Status("rev-echo")
	if !ok || !cur.Running || cur.TotalConns < 3 || cur.BytesIn == 0 || cur.BytesOut == 0 {
		t.Fatalf("unexpected status after traffic: ok=%v %+v", ok, cur)
	}

	if err := rm.Stop("rev-echo"); err != nil {
		t.Fatalf("rm.Stop: %v", err)
	}
	if _, ok := rm.Status("rev-echo"); ok {
		t.Fatalf("expected status absent after Stop")
	}
	if c, err := net.DialTimeout("tcp", remoteAddr, 300*time.Millisecond); err == nil {
		_ = c.Close()
		t.Fatalf("expected remote bind listener to be closed after Stop")
	}
}

func TestSOCKS5BindClientEarlyCloseBeforeAccept(t *testing.T) {
	_, _, pm := setupLocalMuxTunnelProxy(t, "site-bind-early")
	ctx := context.Background()

	st, err := pm.Start(ctx, defaultProxyConfig("socks-bind-early", "site-bind-early", "127.0.0.1", 0))
	if err != nil {
		t.Fatalf("pm.Start: %v", err)
	}

	ctrlConn, err := net.DialTimeout("tcp", st.ListenAddr, 3*time.Second)
	if err != nil {
		t.Fatalf("dial socks5: %v", err)
	}
	_ = ctrlConn.SetDeadline(time.Now().Add(5 * time.Second))

	_, _ = ctrlConn.Write([]byte{0x05, 0x01, 0x00})
	var auth [2]byte
	if _, err := io.ReadFull(ctrlConn, auth[:]); err != nil || auth[1] != 0x00 {
		t.Fatalf("socks5 auth failed: %v %x", err, auth)
	}

	_, _ = ctrlConn.Write([]byte{0x05, 0x02, 0x00, 0x01, 127, 0, 0, 1, 0, 0})
	rep1, _, bndPort1 := socks5ReadReply(t, ctrlConn)
	if rep1 != 0x00 || bndPort1 == 0 {
		t.Fatalf("first BIND reply failed: rep=%d port=%d", rep1, bndPort1)
	}
	// Close control socket before any peer connects; remote bind must close cleanly with zero races.
	_ = ctrlConn.Close()
	remoteAddr := fmt.Sprintf("127.0.0.1:%d", bndPort1)
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		c, dErr := net.DialTimeout("tcp", remoteAddr, 100*time.Millisecond)
		if dErr != nil {
			return
		}
		_ = c.Close()
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatalf("expected remote bind %s to close after control TCP closed", remoteAddr)
}

func TestReverseManagerRestartsAfterSessionClosed(t *testing.T) {
	ep1 := newLocalMuxEndpointSession(t)
	topo := newStaticTopology()
	topo.Set(&tunnel.HopDescriptor{
		SiteID:         "site-rev-restart",
		Runtime:        "java",
		Available:      true,
		RouteKey:       "rk-restart",
		RouteChain:     []string{"site-rev-restart"},
		CompiledPolicy: tunnel.DefaultAllowAllPolicy(1),
		MaxStreams:     64,
	}, ep1)

	tm, err := tunnel.NewManager(topo, tunnel.DefaultTunnelSettings())
	if err != nil {
		t.Fatalf("tunnel.NewManager: %v", err)
	}
	defer tm.Close()

	rm := tunnelproxy.NewReverseManager(tm, nil)
	defer rm.Close()

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen local target: %v", err)
	}
	defer func() { _ = ln.Close() }()
	lnAddr, ok := ln.Addr().(*net.TCPAddr)
	if !ok {
		t.Fatalf("unexpected target Addr type %T", ln.Addr())
	}
	targetPort := lnAddr.Port
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func(conn net.Conn) {
				defer conn.Close()
				_, _ = io.Copy(conn, conn)
			}(c)
		}
	}()

	cfg := tunnelproxy.ReverseTunnelConfig{
		ID:              "rev-recover",
		SiteID:          "site-rev-restart",
		Name:            "recover",
		RemoteBindHost:  "127.0.0.1",
		RemoteBindPort:  0,
		LocalTargetHost: "127.0.0.1",
		LocalTargetPort: targetPort,
		Enabled:         true,
	}
	ctx := context.Background()
	st1, err := rm.Start(ctx, cfg)
	if err != nil || !st1.Running {
		t.Fatalf("initial rm.Start failed: st=%+v err=%v", st1, err)
	}

	// Simulate endpoint disconnect: close mux session and bind new EndpointSession on topology.
	_ = ep1.client.Close()
	_ = ep1.server.Close()
	ep1.client.Wait()
	ep1.server.Wait()

	ep2 := newLocalMuxEndpointSession(t)
	topo.Set(&tunnel.HopDescriptor{
		SiteID:         "site-rev-restart",
		Runtime:        "java",
		Available:      true,
		RouteKey:       "rk-restart",
		RouteChain:     []string{"site-rev-restart"},
		CompiledPolicy: tunnel.DefaultAllowAllPolicy(1),
		MaxStreams:     64,
	}, ep2)

	st2, err := rm.Start(ctx, cfg)
	if err != nil || !st2.Running || st2.BoundPort <= 0 {
		t.Fatalf("recovery rm.Start failed: st=%+v err=%v", st2, err)
	}

	c, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", st2.BoundPort), 3*time.Second)
	if err != nil {
		t.Fatalf("dial recovered reverse bind: %v", err)
	}
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(3 * time.Second))
	if _, err := c.Write([]byte("recovered")); err != nil {
		t.Fatalf("write: %v", err)
	}
	if tc, ok := c.(*net.TCPConn); ok {
		_ = tc.CloseWrite()
	}
	got, err := io.ReadAll(c)
	if err != nil || string(got) != "recovered" {
		t.Fatalf("recovered echo mismatch: %q (err=%v)", string(got), err)
	}
}

func TestSOCKS5UDPAssociateStreamSlotNoLeak(t *testing.T) {
	_, _, pm := setupLocalMuxTunnelProxy(t, "site-udp-slot")
	ctx := context.Background()

	cfg := defaultProxyConfig("socks-udp-slot", "site-udp-slot", "127.0.0.1", 0)
	cfg.MaxConcurrentStreams = 2
	st, err := pm.Start(ctx, cfg)
	if err != nil {
		t.Fatalf("pm.Start: %v", err)
	}

	echoPC, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("ListenPacket echo: %v", err)
	}
	defer func() { _ = echoPC.Close() }()
	echoAddr, ok := echoPC.LocalAddr().(*net.UDPAddr)
	if !ok {
		t.Fatalf("unexpected LocalAddr type %T", echoPC.LocalAddr())
	}
	go func() {
		buf := make([]byte, 2048)
		for {
			n, ra, err := echoPC.ReadFrom(buf)
			if err != nil {
				return
			}
			_, _ = echoPC.WriteTo(append([]byte("ok:"), buf[:n]...), ra)
		}
	}()

	for i := range 4 {
		ctrlConn, err := net.DialTimeout("tcp", st.ListenAddr, 3*time.Second)
		if err != nil {
			t.Fatalf("round %d dial socks5: %v", i, err)
		}
		_ = ctrlConn.SetDeadline(time.Now().Add(5 * time.Second))
		_, _ = ctrlConn.Write([]byte{0x05, 0x01, 0x00})
		var auth [2]byte
		if _, err := io.ReadFull(ctrlConn, auth[:]); err != nil || auth[1] != 0x00 {
			_ = ctrlConn.Close()
			t.Fatalf("round %d auth failed: %v %x", i, err, auth)
		}
		_, _ = ctrlConn.Write([]byte{0x05, 0x03, 0x00, 0x01, 0, 0, 0, 0, 0, 0})
		rep, bndIP, bndPort := socks5ReadReply(t, ctrlConn)
		if rep != 0x00 || bndPort == 0 {
			_ = ctrlConn.Close()
			t.Fatalf("round %d UDP ASSOCIATE rejected: rep=0x%02x port=%d", i, rep, bndPort)
		}

		clientUDP, err := net.DialUDP("udp", nil, &net.UDPAddr{IP: bndIP, Port: int(bndPort)})
		if err != nil {
			_ = ctrlConn.Close()
			t.Fatalf("round %d DialUDP: %v", i, err)
		}
		_ = clientUDP.SetDeadline(time.Now().Add(3 * time.Second))
		payload := fmt.Appendf(nil, "slot-%d", i)
		pkt := make([]byte, 10+len(payload))
		pkt[3] = 0x01
		copy(pkt[4:8], echoAddr.IP.To4())
		binary.BigEndian.PutUint16(pkt[8:10], uint16(echoAddr.Port))
		copy(pkt[10:], payload)
		if _, err := clientUDP.Write(pkt); err != nil {
			_ = clientUDP.Close()
			_ = ctrlConn.Close()
			t.Fatalf("round %d write udp: %v", i, err)
		}
		buf := make([]byte, 2048)
		n, err := clientUDP.Read(buf)
		_ = clientUDP.Close()
		_ = ctrlConn.Close()
		if err != nil || n <= 10 || string(buf[10:n]) != fmt.Sprintf("ok:slot-%d", i) {
			t.Fatalf("round %d udp echo mismatch: n=%d err=%v", i, n, err)
		}

		waitUntil(t, 2*time.Second, fmt.Sprintf("round %d activeStreams==0", i), func() bool {
			cur, ok := pm.Status("socks-udp-slot")
			return ok && cur.ActiveStreams == 0
		})
	}
}

func TestValidateReverseTunnelConfigLocalTargetHost(t *testing.T) {
	base := tunnelproxy.ReverseTunnelConfig{
		ID:              "rev-1",
		SiteID:          "site-1",
		Name:            "test",
		RemoteBindHost:  "127.0.0.1",
		RemoteBindPort:  18080,
		LocalTargetHost: "127.0.0.1",
		LocalTargetPort: 8080,
	}
	for _, valid := range []string{"127.0.0.1", "localhost", "::1", "internal.service.local"} {
		cfg := base
		cfg.LocalTargetHost = valid
		if err := tunnelproxy.ValidateReverseTunnelConfig(cfg); err != nil {
			t.Errorf("ValidateReverseTunnelConfig(%q) unexpected error: %v", valid, err)
		}
	}
	for _, invalid := range []string{"", "   ", "127.0.0.1/path", "user@127.0.0.1", "[::1]", "127.0.0.1%eth0", "host\r\nname", "bad host"} {
		cfg := base
		cfg.LocalTargetHost = invalid
		if err := tunnelproxy.ValidateReverseTunnelConfig(cfg); err == nil {
			t.Errorf("ValidateReverseTunnelConfig(%q) succeeded, want error", invalid)
		}
	}
}

func TestSOCKS5UDPAssociateDstPortAndFirstClientLock(t *testing.T) {
	_, _, pm := setupLocalMuxTunnelProxy(t, "site-udp-lock")
	ctx := context.Background()

	st, err := pm.Start(ctx, defaultProxyConfig("socks-udp-lock", "site-udp-lock", "127.0.0.1", 0))
	if err != nil {
		t.Fatalf("pm.Start: %v", err)
	}

	echoPC, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("ListenPacket echo: %v", err)
	}
	defer func() { _ = echoPC.Close() }()
	echoAddr, ok := echoPC.LocalAddr().(*net.UDPAddr)
	if !ok {
		t.Fatalf("unexpected echo local addr type %T", echoPC.LocalAddr())
	}
	var echoCount atomic.Int32
	go func() {
		buf := make([]byte, 2048)
		for {
			n, ra, err := echoPC.ReadFrom(buf)
			if err != nil {
				return
			}
			echoCount.Add(1)
			_, _ = echoPC.WriteTo(append([]byte("ok:"), buf[:n]...), ra)
		}
	}()

	buildPkt := func(payload string) []byte {
		p := []byte(payload)
		pkt := make([]byte, 10+len(p))
		pkt[3] = 0x01
		copy(pkt[4:8], echoAddr.IP.To4())
		binary.BigEndian.PutUint16(pkt[8:10], uint16(echoAddr.Port))
		copy(pkt[10:], p)
		return pkt
	}

	t.Run("enforces_dstPort_when_dstIP_unspecified", func(t *testing.T) {
		echoCount.Store(0)
		allowedClient, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 0})
		if err != nil {
			t.Fatalf("ListenUDP allowedClient: %v", err)
		}
		defer allowedClient.Close()
		allowedAddr, ok := allowedClient.LocalAddr().(*net.UDPAddr)
		if !ok {
			t.Fatalf("unexpected allowedClient local addr type %T", allowedClient.LocalAddr())
		}
		allowedPort := uint16(allowedAddr.Port)

		ctrlConn, err := net.DialTimeout("tcp", st.ListenAddr, 3*time.Second)
		if err != nil {
			t.Fatalf("dial socks5: %v", err)
		}
		defer ctrlConn.Close()
		_ = ctrlConn.SetDeadline(time.Now().Add(5 * time.Second))
		_, _ = ctrlConn.Write([]byte{0x05, 0x01, 0x00})
		var auth [2]byte
		if _, err := io.ReadFull(ctrlConn, auth[:]); err != nil || auth[1] != 0x00 {
			t.Fatalf("auth failed: %v %x", err, auth)
		}
		req := []byte{0x05, 0x03, 0x00, 0x01, 0, 0, 0, 0, byte(allowedPort >> 8), byte(allowedPort)}
		_, _ = ctrlConn.Write(req)
		rep, bndIP, bndPort := socks5ReadReply(t, ctrlConn)
		if rep != 0x00 || bndPort == 0 {
			t.Fatalf("UDP ASSOCIATE failed: rep=%d port=%d", rep, bndPort)
		}
		relayAddr := &net.UDPAddr{IP: bndIP, Port: int(bndPort)}

		// Different source port must be dropped even though DST.ADDR was 0.0.0.0.
		otherClient, err := net.DialUDP("udp4", nil, relayAddr)
		if err != nil {
			t.Fatalf("DialUDP otherClient: %v", err)
		}
		defer otherClient.Close()
		_, _ = otherClient.Write(buildPkt("wrong-port"))
		time.Sleep(50 * time.Millisecond)
		if echoCount.Load() != 0 {
			t.Fatalf("expected datagram from wrong port to be dropped, echoCount=%d", echoCount.Load())
		}

		// Declared port must succeed.
		_ = allowedClient.SetDeadline(time.Now().Add(3 * time.Second))
		if _, err := allowedClient.WriteToUDP(buildPkt("right-port"), relayAddr); err != nil {
			t.Fatalf("allowedClient write: %v", err)
		}
		buf := make([]byte, 2048)
		n, _, err := allowedClient.ReadFromUDP(buf)
		if err != nil || n <= 10 || string(buf[10:n]) != "ok:right-port" {
			t.Fatalf("allowedClient read mismatch: n=%d err=%v", n, err)
		}
	})

	t.Run("locks_to_first_loopback_client", func(t *testing.T) {
		echoCount.Store(0)
		ctrlConn, err := net.DialTimeout("tcp", st.ListenAddr, 3*time.Second)
		if err != nil {
			t.Fatalf("dial socks5: %v", err)
		}
		defer ctrlConn.Close()
		_ = ctrlConn.SetDeadline(time.Now().Add(5 * time.Second))
		_, _ = ctrlConn.Write([]byte{0x05, 0x01, 0x00})
		var auth [2]byte
		if _, err := io.ReadFull(ctrlConn, auth[:]); err != nil || auth[1] != 0x00 {
			t.Fatalf("auth failed: %v %x", err, auth)
		}
		_, _ = ctrlConn.Write([]byte{0x05, 0x03, 0x00, 0x01, 0, 0, 0, 0, 0, 0})
		rep, bndIP, bndPort := socks5ReadReply(t, ctrlConn)
		if rep != 0x00 || bndPort == 0 {
			t.Fatalf("UDP ASSOCIATE failed: rep=%d port=%d", rep, bndPort)
		}
		relayAddr := &net.UDPAddr{IP: bndIP, Port: int(bndPort)}

		firstClient, err := net.DialUDP("udp4", nil, relayAddr)
		if err != nil {
			t.Fatalf("DialUDP firstClient: %v", err)
		}
		defer firstClient.Close()
		_ = firstClient.SetDeadline(time.Now().Add(3 * time.Second))
		if _, err := firstClient.Write(buildPkt("first")); err != nil {
			t.Fatalf("firstClient write: %v", err)
		}
		buf := make([]byte, 2048)
		n, err := firstClient.Read(buf)
		if err != nil || n <= 10 || string(buf[10:n]) != "ok:first" {
			t.Fatalf("firstClient read mismatch: n=%d err=%v", n, err)
		}

		// Second loopback client from a different port must be dropped.
		secondClient, err := net.DialUDP("udp4", nil, relayAddr)
		if err != nil {
			t.Fatalf("DialUDP secondClient: %v", err)
		}
		defer secondClient.Close()
		_, _ = secondClient.Write(buildPkt("hijack"))
		time.Sleep(50 * time.Millisecond)
		if echoCount.Load() != 1 {
			t.Fatalf("expected second client datagram to be dropped, echoCount=%d", echoCount.Load())
		}
	})
}

func TestSOCKS5BindAcceptTimeout(t *testing.T) {
	_, _, pm := setupLocalMuxTunnelProxy(t, "site-bind-timeout")
	ctx := context.Background()

	cfg := defaultProxyConfig("socks-bind-timeout", "site-bind-timeout", "127.0.0.1", 0)
	cfg.IdleTimeoutMS = 200
	st, err := pm.Start(ctx, cfg)
	if err != nil {
		t.Fatalf("pm.Start: %v", err)
	}

	ctrlConn, err := net.DialTimeout("tcp", st.ListenAddr, 3*time.Second)
	if err != nil {
		t.Fatalf("dial socks5: %v", err)
	}
	defer ctrlConn.Close()
	_ = ctrlConn.SetDeadline(time.Now().Add(3 * time.Second))

	_, _ = ctrlConn.Write([]byte{0x05, 0x01, 0x00})
	var auth [2]byte
	if _, err := io.ReadFull(ctrlConn, auth[:]); err != nil || auth[1] != 0x00 {
		t.Fatalf("socks5 auth failed: %v %x", err, auth)
	}

	_, _ = ctrlConn.Write([]byte{0x05, 0x02, 0x00, 0x01, 127, 0, 0, 1, 0, 0})
	rep1, _, bndPort1 := socks5ReadReply(t, ctrlConn)
	if rep1 != 0x00 || bndPort1 == 0 {
		t.Fatalf("first BIND reply failed: rep=%d port=%d", rep1, bndPort1)
	}

	rep2, _, _ := socks5ReadReply(t, ctrlConn)
	if rep2 == 0x00 {
		t.Fatalf("expected second BIND reply to fail on timeout, got rep=0x00")
	}

	remoteAddr := fmt.Sprintf("127.0.0.1:%d", bndPort1)
	waitUntil(t, 2*time.Second, "remote bind closed after timeout", func() bool {
		c, dErr := net.DialTimeout("tcp", remoteAddr, 100*time.Millisecond)
		if dErr != nil {
			return true
		}
		_ = c.Close()
		return false
	})
}

func TestUDPConnDynamicPolicyAndHopInvalidation(t *testing.T) {
	ep := newLocalMuxEndpointSession(t)
	topo := newStaticTopology()
	allowAll := tunnel.DefaultAllowAllPolicy(1)
	topo.Set(&tunnel.HopDescriptor{
		SiteID:         "site-udp-life",
		Runtime:        "java",
		Available:      true,
		RouteKey:       "rk-udp-life",
		RouteChain:     []string{"site-udp-life"},
		CompiledPolicy: allowAll,
		MaxStreams:     16,
	}, ep)

	tm, err := tunnel.NewManager(topo, tunnel.DefaultTunnelSettings())
	if err != nil {
		t.Fatalf("tunnel.NewManager: %v", err)
	}
	defer tm.Close()

	ctx := context.Background()
	uc, err := tm.DialUDP(ctx, "site-udp-life", mux.FamilyIPv4, 10*time.Second)
	if err != nil {
		t.Fatalf("DialUDP: %v", err)
	}
	defer uc.Close()

	if err := uc.SendDatagram(mux.UDPAddrIPv4, net.IPv4(127, 0, 0, 1).To4(), 5353, []byte("ping")); err != nil {
		t.Fatalf("SendDatagram under allow-all failed: %v", err)
	}

	// Dynamically tighten hop policy to deny all targets; existing UDPConn must enforce immediately.
	denyAll, err := tunnel.CompilePolicy(tunnel.SitePolicy{
		SiteID:      "site-udp-life",
		PolicyEpoch: 2,
		Mode:        tunnel.PolicyModeAllowlist,
	})
	if err != nil {
		t.Fatalf("CompilePolicy: %v", err)
	}
	topo.Set(&tunnel.HopDescriptor{
		SiteID:         "site-udp-life",
		Runtime:        "java",
		Available:      true,
		RouteKey:       "rk-udp-life",
		RouteChain:     []string{"site-udp-life"},
		CompiledPolicy: denyAll,
		MaxStreams:     16,
	}, ep)

	sendErr := uc.SendDatagram(mux.UDPAddrIPv4, net.IPv4(127, 0, 0, 1).To4(), 5353, []byte("blocked"))
	if tErr, ok := errors.AsType[*tunnel.Error](sendErr); !ok || tErr.Code != tunnel.CodeDenied {
		t.Fatalf("SendDatagram after policy tighten err=%v, want tunnel.Error(%q)", sendErr, tunnel.CodeDenied)
	}

	// Invalidating hop must close all active UDPConns and release stream slots.
	tm.InvalidateHop("site-udp-life")
	if _, rErr := uc.ReceiveDatagram(); rErr == nil {
		t.Fatalf("expected ReceiveDatagram error after InvalidateHop")
	}
	if snap := tm.MetricsSnapshot(); snap.GlobalActiveStreams != 0 {
		t.Fatalf("GlobalActiveStreams after InvalidateHop = %d, want 0", snap.GlobalActiveStreams)
	}
}

func TestReverseManagerDialControlBlocksProtectedControlPlanePort(t *testing.T) {
	_, tm, _ := setupLocalMuxTunnelProxy(t, "site-rev-ctrl")

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen local target: %v", err)
	}
	defer func() { _ = ln.Close() }()
	lnAddr, ok := ln.Addr().(*net.TCPAddr)
	if !ok {
		t.Fatalf("unexpected target Addr type %T", ln.Addr())
	}
	targetPort := lnAddr.Port

	var accepted atomic.Int32
	go func() {
		for {
			c, acceptErr := ln.Accept()
			if acceptErr != nil {
				return
			}
			accepted.Add(1)
			go func(conn net.Conn) {
				defer conn.Close()
				_, _ = io.Copy(conn, conn)
			}(c)
		}
	}()

	var protectPort atomic.Bool
	protectPort.Store(true)
	rm := tunnelproxy.NewReverseManager(tm, func(port int) bool {
		return protectPort.Load() && port == targetPort
	})
	defer rm.Close()

	ctx := context.Background()
	for _, host := range []string{"127.0.0.1", "localhost", "0.0.0.0"} {
		ruleID := "rev-ctrl-" + host
		st, startErr := rm.Start(ctx, tunnelproxy.ReverseTunnelConfig{
			ID:              ruleID,
			SiteID:          "site-rev-ctrl",
			Name:            "ctrl-" + host,
			RemoteBindHost:  "127.0.0.1",
			RemoteBindPort:  0,
			LocalTargetHost: host,
			LocalTargetPort: targetPort,
			Enabled:         true,
		})
		if startErr != nil {
			t.Fatalf("rm.Start(%s): %v", host, startErr)
		}

		remoteAddr := fmt.Sprintf("127.0.0.1:%d", st.BoundPort)
		c, dialErr := net.DialTimeout("tcp", remoteAddr, 3*time.Second)
		if dialErr != nil {
			t.Fatalf("dial remote bind for %s: %v", host, dialErr)
		}
		_ = c.SetDeadline(time.Now().Add(3 * time.Second))
		_, _ = c.Write([]byte("ping"))
		if tc, ok := c.(*net.TCPConn); ok {
			_ = tc.CloseWrite()
		}
		got, _ := io.ReadAll(c)
		_ = c.Close()
		if len(got) != 0 {
			t.Fatalf("expected no echoed bytes when %s:%d is protected, got %q", host, targetPort, string(got))
		}

		deadline := time.Now().Add(2 * time.Second)
		var lastErr string
		for time.Now().Before(deadline) {
			if cur, ok := rm.Status(ruleID); ok && cur.LastError != "" {
				lastErr = cur.LastError
				break
			}
			time.Sleep(20 * time.Millisecond)
		}
		if !strings.Contains(lastErr, "control-plane port") {
			t.Fatalf("host %s: expected LastError mentioning control-plane port, got %q", host, lastErr)
		}
		if err := rm.Stop(ruleID); err != nil {
			t.Fatalf("rm.Stop(%s): %v", ruleID, err)
		}
	}

	if got := accepted.Load(); got != 0 {
		t.Fatalf("protected local listener accepted %d connections, want 0", got)
	}

	// Once the port is no longer protected, reverse forwarding to 127.0.0.1 must succeed.
	protectPort.Store(false)
	st, err := rm.Start(ctx, tunnelproxy.ReverseTunnelConfig{
		ID:              "rev-ctrl-allowed",
		SiteID:          "site-rev-ctrl",
		Name:            "ctrl-allowed",
		RemoteBindHost:  "127.0.0.1",
		RemoteBindPort:  0,
		LocalTargetHost: "127.0.0.1",
		LocalTargetPort: targetPort,
		Enabled:         true,
	})
	if err != nil {
		t.Fatalf("rm.Start allowed: %v", err)
	}
	c, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", st.BoundPort), 3*time.Second)
	if err != nil {
		t.Fatalf("dial allowed remote bind: %v", err)
	}
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(3 * time.Second))
	if _, err := c.Write([]byte("allowed-ping")); err != nil {
		t.Fatalf("write allowed: %v", err)
	}
	if tc, ok := c.(*net.TCPConn); ok {
		_ = tc.CloseWrite()
	}
	got, err := io.ReadAll(c)
	if err != nil || string(got) != "allowed-ping" {
		t.Fatalf("allowed echo read %q (err=%v), want %q", string(got), err, "allowed-ping")
	}
	if accepted.Load() == 0 {
		t.Fatalf("expected unprotected local listener to accept connection")
	}
}
