package sessiontest

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"noone/internal/comm/envelope"
	"noone/internal/comm/handshake"
	"noone/internal/comm/ntlv"
	"noone/internal/comm/session"
)

type Handler func(ctx context.Context, request map[string]any) map[string]any

func NewServer(t *testing.T, psk []byte, handler Handler) (*httptest.Server, session.EndpointSession) {
	t.Helper()
	baseID, err := envelope.DefaultSiteBaseID(psk)
	if err != nil {
		t.Fatal(err)
	}
	keys, err := envelope.DeriveKeys(psk, baseID)
	if err != nil {
		t.Fatal(err)
	}
	endpointID := envelope.MakeEndpointID(baseID, [envelope.WorkerSubIDSize]byte{0, 0, 0, 1})
	replay := envelope.NewReplayCache()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		header, plain, err := envelope.UnpackFrame(keys, raw, envelope.UnpackOptions{NowUnix: uint32(time.Now().Unix()), ReplayCache: replay})
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		var responsePlain []byte
		if header.Mode == envelope.ModeHandshake {
			responsePlain, err = handshake.EncodeResponse(&handshake.EndpointCapabilities{
				Status:         "ok",
				BootInstanceID: "sessiontest",
				Runtime:        handshake.RuntimeInfo{Language: "nodejs", Version: "test", WorkerModel: "resident"},
				Capabilities:   handshake.Capabilities{MemoryResident: true, LocalCacheStore: handshake.CacheVMContext},
			})
		} else {
			var request map[string]any
			request, err = ntlv.DecodeMap(plain)
			if err == nil {
				responsePlain, err = ntlv.EncodeMap(handler(r.Context(), request))
			}
		}
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		nonce, err := envelope.MakeStatelessNonce(uint32(time.Now().Unix()))
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		wire, err := envelope.PackFrame(keys, envelope.Header{
			Mode: header.Mode, Flags: envelope.FlagResponse, EndpointID: endpointID,
			Nonce: nonce, TraceID: header.TraceID,
		}, responsePlain)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/octet-stream")
		_, _ = w.Write(wire)
	}))
	t.Cleanup(server.Close)
	manager := session.NewManager()
	sess, err := manager.RegisterSite(session.SiteSpec{SiteID: "sessiontest", SiteBaseID: baseID, PSK: psk, Endpoint: server.URL, Timeout: 5 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	return server, sess
}
