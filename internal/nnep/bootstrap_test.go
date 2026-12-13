package nnep

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"testing"
)

var errBootstrapPassThrough = errors.New("nnep: non-NNEP pass-through HTTP response")

func TestBootstrapPackUnpackAndTamper(t *testing.T) {
	keys, err := DeriveKeys(bytes.Repeat([]byte{0x42}, 32))
	if err != nil {
		t.Fatalf("DeriveKeys: %v", err)
	}
	otherKeys, _ := DeriveKeys(bytes.Repeat([]byte{0x99}, 32))
	now := uint32(1700000000)

	inner, err := PackFrame(keys, false, map[string][]byte{"op": []byte("ping")}, now, nil)
	if err != nil {
		t.Fatalf("PackFrame: %v", err)
	}
	connBytes := []byte("mock-connector-v1-bytes-0123456789abcdef")

	reqWire, err := PackBootstrapRequest(keys, BootstrapRequest{
		Mode:           BootModeStage,
		ConnectorBytes: connBytes,
		InnerFrame:     inner,
	}, now, nil)
	if err != nil {
		t.Fatalf("PackBootstrapRequest: %v", err)
	}
	if reqWire[2] != 0x12 {
		t.Fatalf("verFlags=0x%02x want 0x12", reqWire[2])
	}

	// Normal UnpackFrame must reject bootstrap frames cleanly
	if _, _, err := UnpackFrame(keys, false, reqWire, now); !errors.Is(err, ErrUnexpectedBootstrap) {
		t.Fatalf("expected ErrUnexpectedBootstrap from UnpackFrame, got %v", err)
	}

	// Valid unpack
	_, decoded, err := UnpackBootstrapRequest(keys, reqWire, now)
	if err != nil {
		t.Fatalf("UnpackBootstrapRequest: %v", err)
	}
	if decoded.Mode != BootModeStage || !bytes.Equal(decoded.ConnectorBytes, connBytes) || !bytes.Equal(decoded.InnerFrame, inner) {
		t.Fatalf("decoded request mismatch: %+v", decoded)
	}

	// Tampered ciphertext
	tampered := append([]byte(nil), reqWire...)
	tampered[HeaderSize+2] ^= 0xff
	if _, _, err := UnpackBootstrapRequest(keys, tampered, now); !errors.Is(err, ErrAuthFailed) {
		t.Fatalf("expected ErrAuthFailed on tampered bootstrap request, got %v", err)
	}

	// Wrong key
	if _, _, err := UnpackBootstrapRequest(otherKeys, reqWire, now); !errors.Is(err, ErrMagicMismatch) {
		t.Fatalf("expected ErrMagicMismatch on wrong key, got %v", err)
	}

	// Expired timestamp
	if _, _, err := UnpackBootstrapRequest(keys, reqWire, now+600); !errors.Is(err, ErrTimestampSkew) {
		t.Fatalf("expected ErrTimestampSkew, got %v", err)
	}

	// Response round-trip
	sum := sha256.Sum256(connBytes)
	respWire, err := PackBootstrapResponse(keys, BootstrapResponse{
		Status:          BootStatusOK,
		CapsFlags:       BootCapResident | BootCapLoaded,
		ConnectorSHA256: sum,
		InnerResp:       []byte("inner-resp"),
		Detail:          "ok",
	}, now, nil)
	if err != nil {
		t.Fatalf("PackBootstrapResponse: %v", err)
	}
	if !IsBootstrapResponse(&keys, respWire) {
		t.Fatal("IsBootstrapResponse returned false for 0x13 response")
	}
	_, decResp, err := UnpackBootstrapResponse(keys, respWire, now)
	if err != nil {
		t.Fatalf("UnpackBootstrapResponse: %v", err)
	}
	if decResp.Status != BootStatusOK || !decResp.Resident() || !decResp.Loaded() ||
		decResp.ConnectorSHA256 != sum || string(decResp.InnerResp) != "inner-resp" || decResp.Detail != "ok" {
		t.Fatalf("decoded response mismatch: %+v", decResp)
	}
}

func TestBootstrapTransportResidentAndUpgradeAndRollback(t *testing.T) {
	keys, _ := DeriveKeys(bytes.Repeat([]byte{0x11}, 32))
	now := uint32(1700001000)

	// Simulated resident stub in memory
	var activeConn []byte
	var activeSum [32]byte
	runStub := func(reqWire []byte) ([]byte, error) {
		if len(reqWire) < MinFrameSize || reqWire[0] != keys.Magic[0] || reqWire[1] != keys.Magic[1] {
			return nil, errBootstrapPassThrough
		}
		switch reqWire[2] {
		case 0x10:
			if activeConn == nil {
				// Verify 0x10 auth before replying connector_required
				if _, _, err := UnpackFrame(keys, false, reqWire, now); err != nil {
					return nil, errBootstrapPassThrough
				}
				return PackBootstrapResponse(keys, BootstrapResponse{
					Status:    BootStatusConnectorRequired,
					CapsFlags: BootCapResident,
				}, now, nil)
			}
			_, kv, err := UnpackFrame(keys, false, reqWire, now)
			if err != nil {
				return nil, errBootstrapPassThrough
			}
			if string(kv["op"]) != "ping" {
				return nil, errors.New("unexpected op")
			}
			pong := "1"
			if bytes.Contains(activeConn, []byte("v2")) {
				pong = "2"
			}
			return PackFrame(keys, true, map[string][]byte{"status": []byte("ok"), "pong": []byte(pong)}, now, nil)

		case 0x12:
			_, breq, err := UnpackBootstrapRequest(keys, reqWire, now)
			if err != nil {
				return nil, errBootstrapPassThrough
			}
			caps := BootCapResident
			if activeConn != nil {
				caps |= BootCapLoaded
			}
			if breq.Mode == BootModeStatus {
				return PackBootstrapResponse(keys, BootstrapResponse{
					Status:          BootStatusOK,
					CapsFlags:       caps,
					ConnectorSHA256: activeSum,
				}, now, nil)
			}
			if bytes.Contains(breq.ConnectorBytes, []byte("BAD")) {
				return PackBootstrapResponse(keys, BootstrapResponse{
					Status:          BootStatusLoadError,
					CapsFlags:       caps,
					ConnectorSHA256: activeSum,
					Detail:          "simulated load failure",
				}, now, nil)
			}
			activeConn = append([]byte(nil), breq.ConnectorBytes...)
			activeSum = sha256.Sum256(activeConn)
			var innerResp []byte
			if len(breq.InnerFrame) > 0 {
				_, _, err := UnpackFrame(keys, false, breq.InnerFrame, now)
				if err != nil {
					return nil, err
				}
				pong := "1"
				if bytes.Contains(activeConn, []byte("v2")) {
					pong = "2"
				}
				innerResp, _ = PackFrame(keys, true, map[string][]byte{"status": []byte("ok"), "pong": []byte(pong)}, now, nil)
			}
			return PackBootstrapResponse(keys, BootstrapResponse{
				Status:          BootStatusOK,
				CapsFlags:       BootCapResident | BootCapLoaded,
				ConnectorSHA256: activeSum,
				InnerResp:       innerResp,
			}, now, nil)
		}
		return nil, errBootstrapPassThrough
	}

	v1 := []byte("connector-v1")
	v2 := []byte("connector-v2")
	bad := []byte("BAD-connector")

	bt := NewBootstrapTransport(FrameTransportFunc(runStub), keys, v1)
	bt.NowUnix = func() uint32 { return now }

	// 1. Cold status query
	st, err := bt.QueryStubStatus()
	if err != nil || st.Loaded() || !st.Resident() {
		t.Fatalf("cold QueryStubStatus: st=%+v err=%v", st, err)
	}

	// 2. First ping triggers auto-delivery (1-RTT stage+exec)
	pingWire, _ := PackFrame(keys, false, map[string][]byte{"op": []byte("ping")}, now, nil)
	resp1, err := bt.RoundTrip(pingWire)
	if err != nil {
		t.Fatalf("cold RoundTrip: %v", err)
	}
	_, kv1, err := UnpackFrame(keys, true, resp1, now)
	if err != nil || string(kv1["pong"]) != "1" {
		t.Fatalf("expected pong=1, got %v err=%v", kv1, err)
	}

	// 3. Second ping goes directly (no re-delivery)
	resp2, err := bt.RoundTrip(pingWire)
	if err != nil {
		t.Fatalf("warm RoundTrip: %v", err)
	}
	_, kv2, _ := UnpackFrame(keys, true, resp2, now)
	if string(kv2["pong"]) != "1" {
		t.Fatalf("expected warm pong=1, got %v", kv2)
	}
	stats := bt.Stats()
	if stats.Deliveries != 1 || stats.DirectCalls != 1 {
		t.Fatalf("expected Deliveries=1 DirectCalls=1, got %+v", stats)
	}

	// 4. Bad connector upgrade fails atomically and preserves v1
	if _, err := bt.DeployConnector(bad); err == nil {
		t.Fatal("expected DeployConnector(bad) to fail")
	}
	respAfterBad, err := bt.RoundTrip(pingWire)
	if err != nil {
		t.Fatalf("RoundTrip after bad upgrade: %v", err)
	}
	_, kvAfterBad, _ := UnpackFrame(keys, true, respAfterBad, now)
	if string(kvAfterBad["pong"]) != "1" {
		t.Fatalf("expected v1 preserved after bad upgrade, got %v", kvAfterBad)
	}

	// 5. Real v2 hot-upgrade
	upResp, err := bt.DeployConnector(v2)
	if err != nil {
		t.Fatalf("DeployConnector(v2): %v", err)
	}
	v2Sum := sha256.Sum256(v2)
	if upResp.ConnectorSHA256Hex() != hex.EncodeToString(v2Sum[:]) {
		t.Fatalf("unexpected v2 sha256: %s", upResp.ConnectorSHA256Hex())
	}
	respV2, err := bt.RoundTrip(pingWire)
	if err != nil {
		t.Fatalf("RoundTrip after v2 upgrade: %v", err)
	}
	_, kvV2, _ := UnpackFrame(keys, true, respV2, now)
	if string(kvV2["pong"]) != "2" {
		t.Fatalf("expected pong=2 after v2 hot-upgrade, got %v", kvV2)
	}

	// 6. EnsureConnector: idempotent when already matching v2, upgrades when a new server instance carries v1
	upgraded, _, err := bt.EnsureConnector()
	if err != nil || upgraded {
		t.Fatalf("expected EnsureConnector on already-matching v2 to be no-op, upgraded=%v err=%v", upgraded, err)
	}
	btFreshV1 := NewBootstrapTransport(FrameTransportFunc(runStub), keys, v1)
	btFreshV1.NowUnix = func() uint32 { return now }
	upgraded, _, err = btFreshV1.EnsureConnector()
	if err != nil || !upgraded {
		t.Fatalf("expected EnsureConnector on mismatched hash to deploy, upgraded=%v err=%v", upgraded, err)
	}
	respBackV1, err := btFreshV1.RoundTrip(pingWire)
	if err != nil {
		t.Fatalf("RoundTrip after EnsureConnector reconcile: %v", err)
	}
	_, kvBackV1, _ := UnpackFrame(keys, true, respBackV1, now)
	if string(kvBackV1["pong"]) != "1" {
		t.Fatalf("expected pong=1 after EnsureConnector reconcile to v1, got %v", kvBackV1)
	}
}

func TestBootstrapTransportEphemeral1RTT(t *testing.T) {
	keys, _ := DeriveKeys(bytes.Repeat([]byte{0x22}, 32))
	now := uint32(1700002000)

	var reqCount int
	ephemeralStub := func(reqWire []byte) ([]byte, error) {
		reqCount++
		switch reqWire[2] {
		case 0x10:
			return PackBootstrapResponse(keys, BootstrapResponse{
				Status:    BootStatusConnectorRequired,
				CapsFlags: 0, // NOT resident (ephemeral)
			}, now, nil)
		case 0x12:
			_, breq, err := UnpackBootstrapRequest(keys, reqWire, now)
			if err != nil {
				return nil, err
			}
			sum := sha256.Sum256(breq.ConnectorBytes)
			var innerResp []byte
			if len(breq.InnerFrame) > 0 {
				innerResp, _ = PackFrame(keys, true, map[string][]byte{"status": []byte("ok"), "pong": []byte("1")}, now, nil)
			}
			return PackBootstrapResponse(keys, BootstrapResponse{
				Status:          BootStatusOK,
				CapsFlags:       0, // ephemeral
				ConnectorSHA256: sum,
				InnerResp:       innerResp,
			}, now, nil)
		}
		return nil, errBootstrapPassThrough
	}

	bt := NewBootstrapTransport(FrameTransportFunc(ephemeralStub), keys, []byte("php-v1"))
	bt.NowUnix = func() uint32 { return now }
	pingWire, _ := PackFrame(keys, false, map[string][]byte{"op": []byte("ping")}, now, nil)

	// Call 1: discovers ephemeral (1 probe + 1 inline = 2 requests)
	if _, err := bt.RoundTrip(pingWire); err != nil {
		t.Fatalf("ephemeral call 1: %v", err)
	}
	if !bt.Stats().Ephemeral || reqCount != 2 {
		t.Fatalf("expected ephemeral=true reqCount=2, got ephemeral=%v reqCount=%d", bt.Stats().Ephemeral, reqCount)
	}

	// Call 2: goes straight to 1-RTT inline (reqCount increases by only 1!)
	if _, err := bt.RoundTrip(pingWire); err != nil {
		t.Fatalf("ephemeral call 2: %v", err)
	}
	if reqCount != 3 {
		t.Fatalf("expected 1-RTT inline on call 2 (reqCount=3), got %d", reqCount)
	}
}
