package session

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"noone/internal/comm/envelope"
	"noone/internal/comm/handshake"
	"noone/internal/comm/ntlv"
)

func TestSessionManagerStateMachineConcurrentBootstrapAndRevoke(t *testing.T) {
	psk := make([]byte, envelope.KeySize)
	for i := range psk {
		psk[i] = byte(0x41 + i)
	}
	var base [envelope.SiteBaseIDSize]byte
	for i := range base {
		base[i] = byte(0x90 + i)
	}
	keys, err := envelope.DeriveKeys(psk, base)
	if err != nil {
		t.Fatalf("DeriveKeys: %v", err)
	}
	epID := envelope.MakeEndpointID(base, [envelope.WorkerSubIDSize]byte{0, 0, 0, 2})

	var failRequests atomic.Bool
	var bootEpoch atomic.Int32
	bootEpoch.Store(1)
	var stageCount atomic.Int32
	var stagedPlugins sync.Map

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if failRequests.Load() {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		raw := make([]byte, r.ContentLength)
		if _, err := r.Body.Read(raw); err != nil && len(raw) == 0 {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		hdr, plain, err := envelope.UnpackFrame(keys, raw, envelope.UnpackOptions{
			ExpectResponse: false,
			NowUnix:        uint32(time.Now().Unix()),
		})
		if err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		reqMap, err := ntlv.DecodeMap(plain)
		if err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}

		bootStr := "boot-v1"
		if bootEpoch.Load() > 1 {
			bootStr = "boot-v2"
		}

		var respMap map[string]any
		var extraFlags uint8
		if hdr.Mode == envelope.ModeHandshake {
			rawCaps, _ := handshake.EncodeResponse(&handshake.EndpointCapabilities{
				Status:         "ok",
				BootInstanceID: bootStr,
				Runtime:        handshake.RuntimeInfo{Language: "nodejs", WorkerModel: "resident"},
				Capabilities: handshake.Capabilities{
					MemoryResident:  true,
					LocalCacheStore: handshake.CacheVMContext,
				},
				BuiltinAPIs: []string{"sys.ping"},
			})
			respMap, _ = ntlv.DecodeMap(rawCaps)
		} else {
			op, _ := ntlv.GetString(reqMap, "op")
			switch op {
			case "plugin_exec":
				pid, _ := ntlv.GetString(reqMap, "plugin_id")
				payload, hasPayload := ntlv.GetBytes(reqMap, "payload")
				if hasPayload && len(payload) > 0 {
					stageCount.Add(1)
					stagedPlugins.Store(pid, bootStr)
				}
				val, ok := stagedPlugins.Load(pid)
				if !ok || val != bootStr {
					respMap = map[string]any{
						"status":           "error",
						"error_code":       ErrCodePluginNotStaged,
						"boot_instance_id": bootStr,
					}
					extraFlags = envelope.FlagError
				} else {
					respMap = map[string]any{
						"status":           "ok",
						"boot_instance_id": bootStr,
						"data":             map[string]any{"ok": true},
					}
				}
			default:
				respMap = map[string]any{
					"status":           "ok",
					"boot_instance_id": bootStr,
					"data":             map[string]any{"pong": true},
				}
			}
		}

		respPlain, _ := ntlv.EncodeMap(respMap)
		respNonce, _ := envelope.MakeStatelessNonce(uint32(time.Now().Unix()))
		respWire, _ := envelope.PackFrame(keys, envelope.Header{
			Mode:       hdr.Mode,
			Flags:      envelope.FlagResponse | extraFlags,
			EndpointID: epID,
			Nonce:      respNonce,
			TraceID:    hdr.TraceID,
		}, respPlain)
		w.Header().Set("Content-Type", "application/octet-stream")
		_, _ = w.Write(respWire)
	}))
	defer srv.Close()

	mgr := NewManager()
	t.Cleanup(mgr.Close)

	spec := SiteSpec{
		SiteID:     "sm-site",
		SiteBaseID: base,
		PSK:        psk,
		Endpoint:   srv.URL,
	}
	sess, err := mgr.RegisterSite(spec)
	if err != nil {
		t.Fatalf("RegisterSite: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	// Phase 1: transient outage fails cleanly without poisoning session state for subsequent recovery.
	failRequests.Store(true)
	if _, err := sess.Handshake(ctx); err == nil {
		t.Fatal("expected Handshake to fail during outage")
	}
	failRequests.Store(false)

	// Phase 2: concurrent callers trigger cold handshake and plugin staging simultaneously.
	const workers = 12
	var wg sync.WaitGroup
	errCh := make(chan error, workers*2)
	for range workers {
		wg.Go(func() {
			if _, err := sess.Capabilities(ctx); err != nil {
				errCh <- err
				return
			}
			res, err := sess.InvokePlugin(ctx, PluginExecRequest{
				PluginID:  "diag.sys_info",
				PluginVer: "2.0.0",
				Payload:   []byte("plugin-bytes"),
			})
			if err != nil || !res.OK {
				errCh <- errors.New("concurrent InvokePlugin failed")
			}
		})
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatalf("Phase 2 invariant failed: %v", err)
	}
	if stageCount.Load() == 0 {
		t.Fatal("expected plugin to be staged at least once")
	}

	// Phase 3: simulate worker restart under concurrent traffic; callers recover via automatic re-stage.
	bootEpoch.Store(2)
	var phase3WG sync.WaitGroup
	errCh3 := make(chan error, workers)
	for range workers {
		phase3WG.Go(func() {
			res, err := sess.InvokePlugin(ctx, PluginExecRequest{
				PluginID:  "diag.sys_info",
				PluginVer: "2.0.0",
				Payload:   []byte("plugin-bytes"),
			})
			if err != nil || !res.OK {
				errCh3 <- errors.New("post-restart InvokePlugin failed")
			}
		})
	}
	phase3WG.Wait()
	close(errCh3)
	for err := range errCh3 {
		t.Fatalf("Phase 3 invariant failed: %v", err)
	}

	// Phase 4: concurrent RevokeSite races with in-flight calls; post-revoke calls must always fail closed.
	var phase4WG sync.WaitGroup
	for i := range workers {
		phase4WG.Go(func() {
			if i == workers/2 {
				mgr.RevokeSite(spec.SiteID)
				return
			}
			_, _ = sess.CallAPI(ctx, "sys.ping", nil)
		})
	}
	phase4WG.Wait()

	if !mgr.IsRevoked(spec.SiteID) {
		t.Fatal("expected site marked revoked")
	}
	if _, err := sess.CallAPI(ctx, "sys.ping", nil); err == nil {
		t.Fatal("expected post-revoke CallAPI to fail")
	}
	if _, err := sess.Handshake(ctx); err == nil {
		t.Fatal("expected post-revoke Handshake to fail")
	}
}
