package mux

import (
	"bufio"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"sync"
	"testing"
	"time"

	"noone/internal/comm/envelope"
)

func readFramedUDPFromStream(r *bufio.Reader) (UDPDatagram, error) {
	atyp, err := r.ReadByte()
	if err != nil {
		return UDPDatagram{}, err
	}
	var addr []byte
	switch atyp {
	case UDPAddrIPv4:
		addr = make([]byte, 4)
		if _, err := io.ReadFull(r, addr); err != nil {
			return UDPDatagram{}, err
		}
	case UDPAddrIPv6:
		addr = make([]byte, 16)
		if _, err := io.ReadFull(r, addr); err != nil {
			return UDPDatagram{}, err
		}
	case UDPAddrDomain:
		dlen, err := r.ReadByte()
		if err != nil {
			return UDPDatagram{}, err
		}
		if dlen == 0 {
			return UDPDatagram{}, errors.New("empty UDP domain")
		}
		addr = make([]byte, int(dlen))
		if _, err := io.ReadFull(r, addr); err != nil {
			return UDPDatagram{}, err
		}
	default:
		return UDPDatagram{}, errors.New("invalid UDP atyp")
	}
	var tail [4]byte
	if _, err := io.ReadFull(r, tail[:]); err != nil {
		return UDPDatagram{}, err
	}
	port := binary.BigEndian.Uint16(tail[0:2])
	dlen := int(binary.BigEndian.Uint16(tail[2:4]))
	payload := make([]byte, dlen)
	if dlen > 0 {
		if _, err := io.ReadFull(r, payload); err != nil {
			return UDPDatagram{}, err
		}
	}
	return UDPDatagram{Atyp: atyp, Addr: addr, Port: port, Payload: payload}, nil
}

func TestMuxReverseBindAcceptAndClose(t *testing.T) {
	client, server := newTestPair(t,
		func(c *Config) {
			c.UnaryHandler = func(_ context.Context, _ map[string]any) (map[string]any, uint8, error) {
				return map[string]any{"status": "ok"}, 0, nil
			}
		},
		func(c *Config) {
			c.UnaryHandler = func(_ context.Context, req map[string]any) (map[string]any, uint8, error) {
				op, _ := req["op"].(string)
				switch op {
				case "bind_open":
					return map[string]any{
						"status":     "ok",
						"op":         "bind_ack",
						"bind_id":    req["bind_id"],
						"ok":         true,
						"bound_host": "127.0.0.1",
						"bound_port": 4444,
					}, 0, nil
				case "bind_close":
					return map[string]any{
						"status":  "ok",
						"op":      "bind_ack",
						"bind_id": req["bind_id"],
						"ok":      true,
						"closed":  true,
					}, 0, nil
				default:
					return map[string]any{"status": "ok"}, 0, nil
				}
			}
		},
	)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	acceptedCh := make(chan *Stream, 1)
	client.RegisterReverseBindHandler(7, func(st *Stream) {
		acceptedCh <- st
	})

	ack, err := client.BindOpen(ctx, BindOpenRequest{
		BindID:     7,
		BindHost:   "127.0.0.1",
		BindPort:   0,
		TargetHost: "127.0.0.1",
		TargetPort: 8080,
	})
	if err != nil {
		t.Fatalf("BindOpen: %v", err)
	}
	if !ack.OK || ack.BoundPort != 4444 {
		t.Fatalf("unexpected bind ack: %+v", ack)
	}

	sStream, err := server.OpenReverseAcceptStream(ctx, ReverseAcceptInfo{
		BindID:   7,
		Atyp:     UDPAddrIPv4,
		PeerAddr: net.IPv4(127, 0, 0, 99).To4(),
		PeerPort: 51234,
	})
	if err != nil {
		t.Fatalf("OpenReverseAcceptStream: %v", err)
	}
	if sStream.ID()%2 != 0 {
		t.Fatalf("expected server reverse accept stream ID to be even, got %d", sStream.ID())
	}

	var cStream *Stream
	select {
	case cStream = <-acceptedCh:
	case <-ctx.Done():
		t.Fatalf("timed out waiting for reverse accept handler")
	}
	revInfo := cStream.ReverseAccept()
	if revInfo == nil || revInfo.BindID != 7 {
		t.Fatalf("expected bind_id 7, got %+v", revInfo)
	}

	if _, err := sStream.Write([]byte("hello-reverse")); err != nil {
		t.Fatalf("server write: %v", err)
	}
	_ = sStream.CloseWrite()
	got, err := io.ReadAll(cStream)
	if err != nil {
		t.Fatalf("client read: %v", err)
	}
	if string(got) != "hello-reverse" {
		t.Fatalf("got %q, want %q", string(got), "hello-reverse")
	}
	_ = cStream.Close()

	if err := client.BindClose(ctx, 7); err != nil {
		t.Fatalf("BindClose: %v", err)
	}
}

func TestMuxUDPTunnelLoopbackEcho(t *testing.T) {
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
			_, _ = echoPC.WriteTo(append([]byte("udp:"), buf[:n]...), ra)
		}
	}()

	client, server := newTestPair(t, nil, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	var wg sync.WaitGroup
	wg.Go(func() {
		st, err := server.AcceptStream(ctx)
		if err != nil {
			return
		}
		if st.TargetType() != StreamTargetUDPTunnel {
			_ = st.AbortLocal(ResetCodeProtocolError, "expected UDP tunnel")
			return
		}
		pc, err := net.ListenPacket("udp4", "127.0.0.1:0")
		if err != nil {
			_ = st.AbortLocal(ResetCodeIOFailed, err.Error())
			return
		}
		defer pc.Close()
		_ = server.SendTunnelOpenAck(st.ID())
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
				pkt, err := EncodeUDPDatagram(UDPDatagram{
					Atyp: UDPAddrIPv4, Addr: ua.IP.To4(), Port: uint16(ua.Port), Payload: buf[:n],
				})
				if err == nil {
					_, _ = st.Write(pkt)
				}
			}
		}()
		br := bufio.NewReaderSize(st, 64*1024)
		for {
			dgram, err := readFramedUDPFromStream(br)
			if err != nil {
				return
			}
			dst := &net.UDPAddr{IP: net.IP(dgram.Addr), Port: int(dgram.Port)}
			_, _ = pc.WriteTo(dgram.Payload, dst)
		}
	})

	uStream, err := client.OpenUDPTunnelStream(ctx, UDPOpenRequest{
		Version: TunnelOpenVersion,
		Family:  FamilyIPv4,
	})
	if err != nil {
		t.Fatalf("OpenUDPTunnelStream: %v", err)
	}
	if err := uStream.WaitConnected(ctx); err != nil {
		t.Fatalf("WaitConnected: %v", err)
	}

	wire, err := EncodeUDPDatagram(UDPDatagram{
		Atyp:    UDPAddrIPv4,
		Addr:    echoAddr.IP.To4(),
		Port:    uint16(echoAddr.Port),
		Payload: []byte("ping-udp"),
	})
	if err != nil {
		t.Fatalf("EncodeUDPDatagram: %v", err)
	}
	if _, err := uStream.Write(wire); err != nil {
		t.Fatalf("Write UDP datagram: %v", err)
	}
	respDgram, err := readFramedUDPFromStream(bufio.NewReaderSize(uStream, 64*1024))
	if err != nil {
		t.Fatalf("readFramedUDPFromStream: %v", err)
	}
	if string(respDgram.Payload) != "udp:ping-udp" {
		t.Fatalf("unexpected UDP payload %q", string(respDgram.Payload))
	}
	_ = uStream.Close()
	wg.Wait()
}

func (s *Stream) PTYOpen() *PtyOpenRequest { return s.ptyOpen }

func TestMuxPTYStreamSubframes(t *testing.T) {
	client, server := newTestPair(t, nil, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	var wg sync.WaitGroup
	wg.Go(func() {
		st, err := server.AcceptStream(ctx)
		if err != nil {
			return
		}
		if st.TargetType() != StreamTargetPTY {
			_ = st.AbortLocal(ResetCodeProtocolError, "expected PTY stream")
			return
		}
		req := st.PTYOpen()
		if req == nil || req.Cols != 120 || req.Rows != 40 || req.Shell != "/bin/sh" {
			_ = st.AbortLocal(ResetCodeInvalidArgument, "bad PTY open")
			return
		}
		// Ready
		_, _ = st.Write([]byte{PtySubReady})
		_, _ = st.Write([]byte(`{"pty_mode":"pty","cols":120}`))
		// Read Input frame and echo Output + Exit
		buf := make([]byte, 64)
		n, err := st.Read(buf)
		if err == nil && n > 1 && buf[0] == PtySubInput {
			out := append([]byte{PtySubOutput}, buf[1:n]...)
			_, _ = st.Write(out)
		}
		var exit [5]byte
		exit[0] = PtySubExit
		binary.BigEndian.PutUint32(exit[1:5], 0)
		_, _ = st.Write(exit[:])
		_ = st.CloseWrite()
	})

	pStream, err := client.OpenPTYStream(ctx, PtyOpenRequest{
		Cols:              120,
		Rows:              40,
		Shell:             "/bin/sh",
		Cwd:               "/tmp",
		Env:               map[string]string{"FOO": "bar"},
		Term:              "xterm-256color",
		AllowPipeFallback: true,
	})
	if err != nil {
		t.Fatalf("OpenPTYStream: %v", err)
	}
	if _, err := pStream.Write(append([]byte{PtySubInput}, []byte("id\n")...)); err != nil {
		t.Fatalf("Write PtySubInput: %v", err)
	}
	got, err := io.ReadAll(pStream)
	if err != nil {
		t.Fatalf("ReadAll pStream: %v", err)
	}
	if len(got) < 10 || got[0] != PtySubReady {
		t.Fatalf("unexpected PTY output stream %x", got)
	}
	wg.Wait()
}

func TestMuxRejectsEvenClientStreamID(t *testing.T) {
	psk := make([]byte, envelope.KeySize)
	for i := range psk {
		psk[i] = byte(0x31 + i)
	}
	var base [envelope.SiteBaseIDSize]byte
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

	ct, st := NewPipeTransports()
	server, err := NewSession(st, Config{Role: RoleServer, Codec: sCodec})
	if err != nil {
		t.Fatalf("NewSession server: %v", err)
	}
	defer func() {
		_ = ct.Close()
		_ = server.Close()
		server.Wait()
	}()

	openPay, err := EncodeGenericOpen("echo", nil)
	if err != nil {
		t.Fatalf("EncodeGenericOpen: %v", err)
	}
	badWire, err := cCodec.SealFrame(envelope.ModeStreamOpen, 0, 2, openPay)
	if err != nil {
		t.Fatalf("SealFrame: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := ct.WriteFrame(ctx, badWire); err != nil {
		t.Fatalf("WriteFrame: %v", err)
	}
	respWire, err := ct.ReadFrame(ctx)
	if err != nil {
		t.Fatalf("ReadFrame: %v", err)
	}
	hdr, plain, err := cCodec.OpenInPlace(respWire)
	if err != nil {
		t.Fatalf("OpenInPlace: %v", err)
	}
	if hdr.Mode != envelope.ModeStreamReset || hdr.StreamID != 2 {
		t.Fatalf("expected ModeStreamReset for stream 2, got mode=%d sid=%d", hdr.Mode, hdr.StreamID)
	}
	code, _, decErr := DecodeReset(plain)
	if decErr != nil || code != ResetCodeProtocolError {
		t.Fatalf("expected ResetCodeProtocolError, got code=%d err=%v", code, decErr)
	}
}
