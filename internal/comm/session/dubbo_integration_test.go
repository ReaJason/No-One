package session

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"testing"
	"time"

	"noone/internal/comm/carrier"
	"noone/internal/comm/dubbo"
	"noone/internal/comm/dubbotest"
	"noone/internal/comm/envelope"
	"noone/internal/comm/handshake"
)

func TestDubboSessionHandshakeCallAPIAndStreamRejectionOverRealTCP(t *testing.T) {
	psk := bytes.Repeat([]byte{0x61}, envelope.KeySize)
	server := dubbotest.NewBridgeServer(t, psk, nil)
	manager := NewManager()
	t.Cleanup(manager.Close)

	session, err := manager.RegisterSite(SiteSpec{
		SiteID:     "dubbo-session",
		SiteBaseID: mustDefaultSiteBaseID(t, psk),
		PSK:        psk,
		Endpoint:   server.Endpoint(),
		Timeout:    3 * time.Second,
	})
	if err != nil {
		t.Fatalf("RegisterSite: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	capabilities, err := session.Handshake(ctx)
	if err != nil {
		t.Fatalf("Handshake: %v", err)
	}
	if capabilities.Runtime.Language != "java" {
		t.Fatalf("handshake runtime = %q, want java", capabilities.Runtime.Language)
	}
	for range 2 {
		cached, cachedErr := session.Capabilities(ctx)
		if cachedErr != nil || cached == nil || cached.Runtime.Language != "java" {
			t.Fatalf("Capabilities cache = %+v, %v", cached, cachedErr)
		}
	}
	if got := server.HandshakeCount(); got != 1 {
		t.Fatalf("handshake TCP requests = %d, want 1", got)
	}

	result, err := session.CallAPI(ctx, "sys.env_probe", map[string]any{"name": "PATH"})
	if err != nil {
		t.Fatalf("CallAPI: %v", err)
	}
	if result["method"] != "sys.env_probe" {
		t.Fatalf("CallAPI result = %#v", result)
	}
	if got := server.RequestCount(); got != 2 {
		t.Fatalf("bridge TCP requests = %d, want handshake plus API call", got)
	}

	_, err = session.OpenStream(ctx, "log.tail", nil)
	assertStreamUnsupported(t, err)

	_, _, err = session.EnsureStreamSession(ctx, EnsureStreamOptions{
		PreferredMode: handshake.TransportWebSocket,
	})
	assertStreamUnsupported(t, err)

	_, err = session.UpgradeTransport(ctx, handshake.TransportWebSocket)
	assertStreamUnsupported(t, err)

	err = session.DowngradeTransport(ctx)
	assertStreamUnsupported(t, err)
}

func TestDubboSessionRoutesOperationPoolAcrossRealTCPEndpoints(t *testing.T) {
	psk := bytes.Repeat([]byte{0x62}, envelope.KeySize)
	first := dubbotest.NewBridgeServer(t, psk, nil)
	second := dubbotest.NewBridgeServer(t, psk, nil)
	manager := NewManager()
	t.Cleanup(manager.Close)

	session, err := manager.RegisterSite(SiteSpec{
		SiteID:        "dubbo-routes",
		SiteBaseID:    mustDefaultSiteBaseID(t, psk),
		PSK:           psk,
		Endpoint:      first.Endpoint(),
		OperationURLs: []string{first.Endpoint(), second.Endpoint()},
		RouteStrategy: carrier.RouteStrategyRoundRobin,
		Timeout:       3 * time.Second,
	})
	if err != nil {
		t.Fatalf("RegisterSite: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := session.Handshake(ctx); err != nil {
		t.Fatalf("Handshake: %v", err)
	}
	firstBefore := first.RequestCount()
	secondBefore := second.RequestCount()
	for i := range 2 {
		result, callErr := session.CallAPI(ctx, "sys.env_probe", nil)
		if callErr != nil || result["method"] != "sys.env_probe" {
			t.Fatalf("CallAPI(%d) = %#v, %v", i, result, callErr)
		}
	}
	if first.RequestCount() <= firstBefore || second.RequestCount() <= secondBefore {
		t.Fatalf("operation route requests first=%d/%d second=%d/%d",
			firstBefore, first.RequestCount(), secondBefore, second.RequestCount())
	}
}

func mustDefaultSiteBaseID(t *testing.T, psk []byte) [envelope.SiteBaseIDSize]byte {
	t.Helper()
	baseID, err := envelope.DefaultSiteBaseID(psk)
	if err != nil {
		t.Fatalf("DefaultSiteBaseID: %v", err)
	}
	return baseID
}

func TestDubboSessionCipherSuiteFallbackOnNullBridgeResponse(t *testing.T) {
	psk := bytes.Repeat([]byte{0x64}, envelope.KeySize)
	siteBaseID := mustDefaultSiteBaseID(t, psk)
	keys, err := envelope.DeriveKeys(psk, siteBaseID)
	if err != nil {
		t.Fatalf("DeriveKeys: %v", err)
	}
	endpointID := envelope.MakeEndpointID(siteBaseID, [envelope.WorkerSubIDSize]byte{0, 0, 0, 7})

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	t.Cleanup(func() { _ = listener.Close() })

	go func() {
		for {
			conn, acceptErr := listener.Accept()
			if acceptErr != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				var header [dubbo.HeaderLength]byte
				if _, readErr := io.ReadFull(c, header[:]); readErr != nil {
					return
				}
				requestID := binary.BigEndian.Uint64(header[4:12])
				bodyLen := binary.BigEndian.Uint32(header[12:16])
				body := make([]byte, int(bodyLen))
				if _, readErr := io.ReadFull(c, body); readErr != nil {
					return
				}
				req, decErr := dubbo.DecodeRequestBody(body)
				if decErr != nil {
					return
				}
				wire, ok := req.Attachments["__nnep_frame"].([]byte)
				if !ok {
					return
				}
				reqHdr, reqPlain, unpackErr := envelope.UnpackFrame(keys, wire, envelope.UnpackOptions{
					ExpectResponse: false,
					NowUnix:        uint32(time.Now().Unix()),
				})
				if unpackErr != nil {
					return
				}
				var respValue any
				if reqHdr.CipherSuite == envelope.SuiteChaCha20Poly1305 {
					if _, hsErr := handshake.DecodeRequest(reqPlain); hsErr != nil {
						return
					}
					respPlain, encErr := handshake.EncodeResponse(&handshake.EndpointCapabilities{
						Status:         "ok",
						BootInstanceID: "dubbo-fallback-1",
						Runtime:        handshake.RuntimeInfo{Language: "java", Version: "17"},
					})
					if encErr != nil {
						return
					}
					nonce, nErr := envelope.MakeStatelessNonce(uint32(time.Now().Unix()))
					if nErr != nil {
						return
					}
					respWire, packErr := envelope.PackFrame(keys, envelope.Header{
						Mode:        reqHdr.Mode,
						Flags:       envelope.FlagResponse,
						CipherSuite: reqHdr.CipherSuite,
						EndpointID:  endpointID,
						Nonce:       nonce,
						TraceID:     reqHdr.TraceID,
					}, respPlain)
					if packErr != nil {
						return
					}
					respValue = respWire
				}
				respBody, encBodyErr := dubbo.EncodeResponseBody(respValue, nil)
				if encBodyErr != nil {
					return
				}
				frame := make([]byte, dubbo.HeaderLength+len(respBody))
				frame[0] = 0xda
				frame[1] = 0xbb
				frame[2] = 2
				frame[3] = dubbo.StatusOK
				binary.BigEndian.PutUint64(frame[4:12], requestID)
				binary.BigEndian.PutUint32(frame[12:16], uint32(len(respBody)))
				copy(frame[dubbo.HeaderLength:], respBody)
				_, _ = c.Write(frame)
			}(conn)
		}
	}()

	manager := NewManager()
	t.Cleanup(manager.Close)
	sess, err := manager.RegisterSite(SiteSpec{
		SiteID:          "dubbo-suite-fallback",
		SiteBaseID:      siteBaseID,
		PSK:             psk,
		Endpoint:        "dubbo://" + listener.Addr().String(),
		PreferredSuites: []envelope.CipherSuite{envelope.SuiteAES128GCM, envelope.SuiteChaCha20Poly1305},
		Timeout:         3 * time.Second,
	})
	if err != nil {
		t.Fatalf("RegisterSite: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	caps, err := sess.Handshake(ctx)
	if err != nil {
		t.Fatalf("Handshake with cipher suite fallback: %v", err)
	}
	if caps.BootInstanceID != "dubbo-fallback-1" {
		t.Fatalf("BootInstanceID = %q, want dubbo-fallback-1", caps.BootInstanceID)
	}
}

func assertStreamUnsupported(t *testing.T, err error) {
	t.Helper()
	se, ok := errors.AsType[*SessionError](err)
	if !ok || se.Code != ErrCodeStreamUnsupported {
		t.Fatalf("stream error = %T %v, want %s", err, err, ErrCodeStreamUnsupported)
	}
}
