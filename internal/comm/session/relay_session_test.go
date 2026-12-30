package session

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"noone/internal/comm/envelope"
	"noone/internal/comm/handshake"
	"noone/internal/comm/relay"
)

func TestManagerRelayPipelineWiringAndRebuildOnChange(t *testing.T) {
	psk := make([]byte, envelope.KeySize)
	for i := range psk {
		psk[i] = byte(0x50 + i)
	}
	var baseID [envelope.SiteBaseIDSize]byte
	for i := range baseID {
		baseID[i] = byte(0xa0 + i)
	}
	keys, err := envelope.DeriveKeys(psk, baseID)
	if err != nil {
		t.Fatalf("DeriveKeys: %v", err)
	}
	epID := envelope.MakeEndpointID(baseID, [envelope.WorkerSubIDSize]byte{0, 0, 0, 1})

	var requiredHeader atomic.Value
	requiredHeader.Store("X-Relay-V1")

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/token" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"token":"sess-tok-1"}`))
			return
		}
		wantHdr, _ := requiredHeader.Load().(string)
		if r.Header.Get(wantHdr) != "sess-tok-1" {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		raw, _ := io.ReadAll(r.Body)
		hdr, _, err := envelope.UnpackFrame(keys, raw, envelope.UnpackOptions{
			NowUnix:            uint32(time.Now().Unix()),
			SkipTimestampCheck: true,
		})
		if err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		respPlain, err := handshake.EncodeResponse(&handshake.EndpointCapabilities{
			Runtime: handshake.RuntimeInfo{Language: "go", Version: "1.27"},
			Capabilities: handshake.Capabilities{
				MemoryResident: true,
				CipherSuites:   []uint8{uint8(envelope.DefaultCipherSuite)},
			},
		})
		if err != nil {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		nonce, _ := envelope.MakeStatelessNonce(uint32(time.Now().Unix()))
		respWire, err := envelope.PackFrame(keys, envelope.Header{
			Mode:        envelope.ModeHandshake,
			Flags:       envelope.FlagResponse,
			CipherSuite: hdr.CipherSuite,
			EndpointID:  epID,
			Nonce:       nonce,
			TraceID:     hdr.TraceID,
		}, respPlain)
		if err != nil {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/octet-stream")
		_, _ = w.Write(respWire)
	}))
	defer srv.Close()

	var jsonPipe relay.PipelineSpec
	for _, p := range relay.BuiltinPipelines() {
		if p.ID == "relay-json-token-v1" {
			jsonPipe = p
			break
		}
	}

	mgr := NewManager()
	defer mgr.Close()

	spec := SiteSpec{
		SiteID:        "site-relay-1",
		SiteBaseID:    baseID,
		PSK:           psk,
		Endpoint:      srv.URL + "/op",
		RelayPipeline: &jsonPipe,
		RelayVars: map[string]string{
			"token_path":    "/token",
			"json_path":     "token",
			"target_header": "X-Relay-V1",
		},
	}

	sess1, err := mgr.RegisterSite(spec)
	if err != nil {
		t.Fatalf("RegisterSite 1: %v", err)
	}
	caps, err := sess1.Handshake(context.Background())
	if err != nil {
		t.Fatalf("Handshake 1: %v", err)
	}
	if caps.Runtime.Language != "go" {
		t.Fatalf("unexpected runtime: %+v", caps.Runtime)
	}

	// Re-registering with identical RelayPipeline & RelayVars reuses the session instance.
	sess2, err := mgr.RegisterSite(spec)
	if err != nil {
		t.Fatalf("RegisterSite 2: %v", err)
	}
	if sess2 != sess1 {
		t.Fatalf("expected identical RelayPipeline + RelayVars to reuse EndpointSession")
	}

	// Updating RelayVars must rebuild the EndpointSession so the new header takes effect.
	requiredHeader.Store("X-Relay-V2")
	specV2 := spec
	specV2.RelayVars = map[string]string{
		"token_path":    "/token",
		"json_path":     "token",
		"target_header": "X-Relay-V2",
	}
	sess3, err := mgr.RegisterSite(specV2)
	if err != nil {
		t.Fatalf("RegisterSite 3: %v", err)
	}
	if sess3 == sess1 {
		t.Fatalf("expected updated RelayVars to rebuild EndpointSession")
	}
	if _, err := sess3.Handshake(context.Background()); err != nil {
		t.Fatalf("Handshake after RelayVars update: %v", err)
	}

	// Removing RelayPipeline must also rebuild the EndpointSession.
	specNoRelay := specV2
	specNoRelay.RelayPipeline = nil
	specNoRelay.RelayVars = nil
	sess4, err := mgr.RegisterSite(specNoRelay)
	if err != nil {
		t.Fatalf("RegisterSite 4: %v", err)
	}
	if sess4 == sess3 {
		t.Fatalf("expected removing RelayPipeline to rebuild EndpointSession")
	}
}
