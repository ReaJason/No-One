package app

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"io"
	"mime"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"noone/internal/comm/envelope"
	"noone/internal/comm/handshake"
	"noone/internal/comm/mux"
	"noone/internal/comm/ntlv"
	"noone/internal/comm/traffic"
	"noone/internal/fsmanager"
)

func decodeJSONProfileRequest(body []byte, profile traffic.TrafficProfile) ([]byte, error) {
	payload := body
	if profile.Request.Carrier.Type == traffic.CarrierTemplate {
		start := bytes.Index(body, []byte(profile.Request.Carrier.LeftAnchor))
		if start < 0 {
			return nil, io.ErrUnexpectedEOF
		}
		start += len(profile.Request.Carrier.LeftAnchor)
		end := bytes.Index(body[start:], []byte(profile.Request.Carrier.RightAnchor))
		if end < 0 {
			return nil, io.ErrUnexpectedEOF
		}
		payload = body[start : start+end]
	}
	return traffic.DecodePayload(payload, profile.Request.Encoding)
}

func encodeJSONProfileResponse(profile traffic.TrafficProfile, wire []byte) ([]byte, error) {
	encoded, err := traffic.EncodePayload(wire, profile.Response.Encoding)
	if err != nil {
		return nil, err
	}
	if profile.Response.Carrier.Type == traffic.CarrierTemplate {
		return []byte(profile.Response.Carrier.LeftAnchor + string(encoded) + profile.Response.Carrier.RightAnchor), nil
	}
	return encoded, nil
}

type proxyIntegrationDuplexTransport struct {
	upCh      chan []byte
	w         http.ResponseWriter
	flusher   http.Flusher
	profile   traffic.TrafficProfile
	done      chan struct{}
	closeOnce sync.Once
	writeMu   sync.Mutex
	closed    atomic.Bool

	reorderMu  sync.Mutex
	nextSeq    uint64
	reorderBuf map[uint64][][]byte
}

func newProxyIntegrationDuplexTransport(w http.ResponseWriter, flusher http.Flusher, profile traffic.TrafficProfile) *proxyIntegrationDuplexTransport {
	return &proxyIntegrationDuplexTransport{
		upCh:       make(chan []byte, 512),
		w:          w,
		flusher:    flusher,
		profile:    profile,
		done:       make(chan struct{}),
		reorderBuf: make(map[uint64][][]byte),
	}
}

func (t *proxyIntegrationDuplexTransport) pushBatch(batchSeq uint64, rawFrames []byte) error {
	var frames [][]byte
	off := 0
	for off < len(rawFrames) {
		if len(rawFrames)-off < envelope.SessionMinFrameSize {
			return errors.New("truncated 25B session frame")
		}
		shdr, sErr := envelope.DecodeSessionHeader(rawFrames[off:])
		if sErr != nil {
			return sErr
		}
		fLen := envelope.SessionMinFrameSize + int(shdr.PayloadLen)
		if off+fLen > len(rawFrames) {
			return errors.New("frame exceeds uplink batch")
		}
		frames = append(frames, append([]byte(nil), rawFrames[off:off+fLen]...))
		off += fLen
	}
	t.reorderMu.Lock()
	defer t.reorderMu.Unlock()
	if batchSeq < t.nextSeq {
		return nil
	}
	if batchSeq >= t.nextSeq+24 {
		return errors.New("reorder overflow")
	}
	t.reorderBuf[batchSeq] = frames
	for {
		ready, ok := t.reorderBuf[t.nextSeq]
		if !ok {
			break
		}
		delete(t.reorderBuf, t.nextSeq)
		t.nextSeq++
		for _, f := range ready {
			select {
			case t.upCh <- f:
			case <-t.done:
				return nil
			}
		}
	}
	return nil
}

func (t *proxyIntegrationDuplexTransport) ReadFrame(ctx context.Context) ([]byte, error) {
	select {
	case wire, ok := <-t.upCh:
		if !ok {
			return nil, io.EOF
		}
		return wire, nil
	case <-t.done:
		return nil, io.EOF
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (t *proxyIntegrationDuplexTransport) WriteFrame(ctx context.Context, wire []byte) error {
	if t.closed.Load() {
		return io.ErrClosedPipe
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	t.writeMu.Lock()
	defer t.writeMu.Unlock()
	if t.closed.Load() {
		return io.ErrClosedPipe
	}
	var payload string
	if t.profile.Response.Carrier.Type == traffic.CarrierTemplate ||
		(t.profile.Response.Carrier.Type == traffic.CarrierRawBody && t.profile.Response.Encoding != traffic.EncodingRaw) {
		encoded, err := encodeJSONProfileResponse(t.profile, wire)
		if err != nil {
			return err
		}
		payload = string(encoded)
	} else {
		payload = base64.RawURLEncoding.EncodeToString(wire)
	}
	for line := range strings.SplitSeq(payload, "\n") {
		if _, err := io.WriteString(t.w, "data: "+strings.TrimSuffix(line, "\r")+"\n"); err != nil {
			return err
		}
	}
	if _, err := io.WriteString(t.w, "\n"); err != nil {
		return err
	}
	if t.flusher != nil {
		t.flusher.Flush()
	}
	return nil
}

func (t *proxyIntegrationDuplexTransport) Close() error {
	t.closed.Store(true)
	t.closeOnce.Do(func() { close(t.done) })
	return nil
}

// newBurpLikeForwardProxy builds a real HTTP forward proxy that passes standard Unary HTTP responses
// at full speed while optionally throttling text/event-stream (SSE) responses at 4096 B / 200ms
// (~20 KiB/s), matching the Burp Suite Proxy SSE forwarding cadence observed in production.
func newBurpLikeForwardProxy(t *testing.T, throttleSSE *atomic.Bool) *httptest.Server {
	t.Helper()
	upstreamClient := &http.Client{
		Transport: &http.Transport{
			DisableCompression: true,
		},
	}
	t.Cleanup(upstreamClient.CloseIdleConnections)

	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		targetURL := r.RequestURI
		if !strings.HasPrefix(targetURL, "http://") && !strings.HasPrefix(targetURL, "https://") {
			targetURL = "http://" + r.Host + r.URL.RequestURI()
		}
		outReq, err := http.NewRequestWithContext(r.Context(), r.Method, targetURL, bytes.NewReader(body))
		if err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		for k, vals := range r.Header {
			if strings.EqualFold(k, "Proxy-Connection") {
				continue
			}
			for _, v := range vals {
				outReq.Header.Add(k, v)
			}
		}
		resp, err := upstreamClient.Do(outReq)
		if err != nil {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		defer resp.Body.Close()

		for k, vals := range resp.Header {
			for _, v := range vals {
				w.Header().Add(k, v)
			}
		}
		w.WriteHeader(resp.StatusCode)
		flusher, _ := w.(http.Flusher)
		if flusher != nil {
			flusher.Flush()
		}

		mediaType, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type"))
		if throttleSSE.Load() && strings.EqualFold(mediaType, "text/event-stream") {
			buf := make([]byte, 4096)
			for {
				n, readErr := resp.Body.Read(buf)
				if n > 0 {
					if _, writeErr := w.Write(buf[:n]); writeErr != nil {
						return
					}
					if flusher != nil {
						flusher.Flush()
					}
					select {
					case <-time.After(200 * time.Millisecond):
					case <-r.Context().Done():
						return
					}
				}
				if readErr != nil {
					return
				}
			}
		}

		if strings.EqualFold(mediaType, "text/event-stream") {
			buf := make([]byte, 32*1024)
			for {
				n, readErr := resp.Body.Read(buf)
				if n > 0 {
					if _, writeErr := w.Write(buf[:n]); writeErr != nil {
						return
					}
					if flusher != nil {
						flusher.Flush()
					}
				}
				if readErr != nil {
					return
				}
			}
		}
		_, _ = io.Copy(w, resp.Body)
	}))
}

func TestAsyncDownloadThroughBurpLikeSSEThrottlingProxyAfterStreamUpgrade(t *testing.T) {
	ws := t.TempDir()
	svc, err := Open(Options{WorkspaceDir: ws})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}

	ctx := context.Background()
	actor := AdminActor()

	var jsonProfile traffic.TrafficProfile
	foundProfile := false
	for _, p := range traffic.BuiltinTrafficProfiles() {
		if p.ID == "nnep-json-api-v1" {
			jsonProfile = p.Normalized()
			foundProfile = true
			break
		}
	}
	if !foundProfile {
		t.Fatal("builtin profile nnep-json-api-v1 not found")
	}

	site, err := svc.CreateSite(ctx, CreateSiteInput{
		Name:           "pwd-proxy-integration",
		Runtime:        "java",
		TrafficProfile: &jsonProfile,
	})
	if err != nil {
		t.Fatalf("CreateSite: %v", err)
	}
	psk, err := decodeSitePSK(site)
	if err != nil {
		t.Fatalf("get psk: %v", err)
	}
	var siteBaseID [envelope.SiteBaseIDSize]byte
	if site.SiteBaseIDHex != "" {
		rawBaseID, err := hex.DecodeString(site.SiteBaseIDHex)
		if err != nil || len(rawBaseID) != envelope.SiteBaseIDSize {
			t.Fatalf("invalid SiteBaseIDHex %q: err=%v", site.SiteBaseIDHex, err)
		}
		copy(siteBaseID[:], rawBaseID)
	} else {
		siteBaseID, err = envelope.DefaultSiteBaseID(psk)
		if err != nil {
			t.Fatalf("DefaultSiteBaseID: %v", err)
		}
	}
	keys, err := envelope.DeriveKeys(psk, siteBaseID)
	if err != nil {
		t.Fatalf("DeriveKeys: %v", err)
	}
	epID := envelope.MakeEndpointID(siteBaseID, [envelope.WorkerSubIDSize]byte{0, 0, 0, 21})

	smallData := []byte("noone-small-sse-fixture-hostname\n")
	smallSum := sha256.Sum256(smallData)
	smallSHA := hex.EncodeToString(smallSum[:])

	// 1.5 MiB high-entropy .war archive payload (> 1 MiB threshold, already compressed like a real ZIP/WAR)
	// to trigger Burp SSE throttle detection and ForceUnary fallback.
	largeData := make([]byte, 32768*48)
	_, _ = rand.Read(largeData)
	largeSum := sha256.Sum256(largeData)
	largeSHA := hex.EncodeToString(largeSum[:])

	type remoteFixture struct {
		data  []byte
		sha   string
		mtime int64
	}
	fixtures := map[string]remoteFixture{
		"/etc/hostname": {data: smallData, sha: smallSHA, mtime: 1700001000},
		"/usr/local/tomcat/./webapps/app-fixture.war": {data: largeData, sha: largeSHA, mtime: 1700002000},
	}

	var (
		directUnaryDownloads atomic.Int32
		muxUnaryDownloads    atomic.Int32
		streamDownloads      atomic.Int32
		channels             sync.Map
	)

	handleUnary := func(req map[string]any, viaMux bool) map[string]any {
		op, _ := ntlv.GetString(req, "op")
		switch op {
		case "":
			return map[string]any{
				"status":           "ok",
				"boot_instance_id": "boot-burp-int-1",
				"runtime": map[string]any{
					"language":     "java",
					"version":      "1.8.0_342",
					"container":    "Apache Tomcat",
					"os":           "Linux",
					"arch":         "amd64",
					"worker_model": "resident",
				},
				"capabilities": map[string]any{
					"memory_resident":   true,
					"chunked_streaming": true,
					"stream_staged":     true,
					"host_track":        "java_servlet",
				},
				"limits":         map[string]any{"max_payload_bytes": int32(262144)},
				"cached_plugins": []any{"fs.manager@1.3.0"},
				"builtin_apis":   []any{"fs.stat_read", "log.tail"},
			}
		case "transport_stage":
			return map[string]any{
				"status":           "ok",
				"boot_instance_id": "boot-burp-int-1",
				"stream_staged":    true,
			}
		case "transport_unstage":
			return map[string]any{
				"status":           "ok",
				"boot_instance_id": "boot-burp-int-1",
				"stream_staged":    false,
			}
		case "api.call":
			method, _ := ntlv.GetString(req, "method")
			if method == "fs.stat_read" {
				args, _ := ntlv.GetMap(req, "args")
				target := ntlv.ScalarString(args["path"])
				fx, exists := fixtures[target]
				if !exists {
					return map[string]any{"status": "error", "error_code": "path_not_found", "error": "not found"}
				}
				return map[string]any{
					"status":           "ok",
					"boot_instance_id": "boot-burp-int-1",
					"data": map[string]any{
						"ok":            "1",
						"resolved_path": target,
						"type":          "file",
						"file_size":     int64(len(fx.data)),
						"mtime":         fx.mtime,
						"sha256":        fx.sha,
					},
				}
			}
		case "plugin_exec":
			args, _ := ntlv.GetMap(req, "args")
			action := ntlv.ScalarString(args["action"])
			target := ntlv.ScalarString(args["path"])
			fx, exists := fixtures[target]
			if !exists {
				return map[string]any{
					"status":           "ok",
					"boot_instance_id": "boot-burp-int-1",
					"runtime":          "java",
					"plugin_id":        fsmanager.PluginID,
					"plugin_ver":       fsmanager.PluginVer,
					"data":             map[string]any{"ok": "0", "error_code": "path_not_found", "error_message": "not found"},
				}
			}
			switch action {
			case "hash":
				return map[string]any{
					"status":           "ok",
					"boot_instance_id": "boot-burp-int-1",
					"runtime":          "java",
					"plugin_id":        fsmanager.PluginID,
					"plugin_ver":       fsmanager.PluginVer,
					"cache_hit":        true,
					"data": map[string]any{
						"ok":            "1",
						"resolved_path": target,
						"file_size":     strconv.Itoa(len(fx.data)),
						"mtime":         strconv.FormatInt(fx.mtime, 10),
						"checksum_algo": "sha256",
						"checksum":      fx.sha,
						"sha256":        fx.sha,
					},
				}
			case "download":
				if viaMux {
					muxUnaryDownloads.Add(1)
				} else {
					directUnaryDownloads.Add(1)
				}
				off, _ := strconv.Atoi(ntlv.ScalarString(args["offset"]))
				cs, _ := strconv.Atoi(ntlv.ScalarString(args["chunk_size"]))
				if cs <= 0 {
					cs = fsmanager.DefaultChunkSize
				}
				end := min(off+cs, len(fx.data))
				eof := "0"
				if end >= len(fx.data) {
					eof = "1"
				}
				data := map[string]any{
					"ok":            "1",
					"resolved_path": target,
					"file_size":     strconv.Itoa(len(fx.data)),
					"mtime":         strconv.FormatInt(fx.mtime, 10),
					"offset":        strconv.Itoa(off),
					"next_offset":   strconv.Itoa(end),
					"eof":           eof,
					"chunk":         fx.data[off:end],
				}
				if eof == "1" {
					data["sha256"] = fx.sha
				}
				return map[string]any{
					"status":           "ok",
					"boot_instance_id": "boot-burp-int-1",
					"runtime":          "java",
					"plugin_id":        fsmanager.PluginID,
					"plugin_ver":       fsmanager.PluginVer,
					"cache_hit":        true,
					"data":             data,
				}
			}
		}
		return map[string]any{"status": "error", "error_code": "unknown_op"}
	}

	writeProfileFrame := func(w http.ResponseWriter, wire []byte) {
		body, err := encodeJSONProfileResponse(jsonProfile, wire)
		if err != nil {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		if jsonProfile.Response.ContentType != "" {
			w.Header().Set("Content-Type", jsonProfile.Response.ContentType)
		}
		for k, v := range jsonProfile.Response.Headers {
			w.Header().Set(k, v)
		}
		w.WriteHeader(jsonProfile.Response.StatusCode)
		_, _ = w.Write(body)
	}

	targetSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rawBody, err := io.ReadAll(r.Body)
		if err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		reqWire, err := decodeJSONProfileRequest(rawBody, jsonProfile)
		if err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		// Binary pipelined HTTPDuplex uplink: [16B ChannelToken][8B BatchSeq BE][25B frames...]
		if len(reqWire) >= 24 && reqWire[0] == keys.Magic[0] && reqWire[1] == keys.Magic[1] && reqWire[2] == 0x3F && reqWire[3] == 0x40 {
			channelID := hex.EncodeToString(reqWire[:16])
			batchSeq := binary.BigEndian.Uint64(reqWire[16:24])
			val, ok := channels.Load(channelID)
			if !ok {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			srvTr, ok := val.(*proxyIntegrationDuplexTransport)
			if !ok {
				w.WriteHeader(http.StatusInternalServerError)
				return
			}
			if batchSeq == ^uint64(0) {
				_ = srvTr.Close()
				channels.Delete(channelID)
				w.WriteHeader(jsonProfile.Response.StatusCode)
				return
			}
			if pErr := srvTr.pushBatch(batchSeq, reqWire[24:]); pErr != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			w.WriteHeader(jsonProfile.Response.StatusCode)
			return
		}
		hdr, plain, err := envelope.UnpackFrame(keys, reqWire, envelope.UnpackOptions{NowUnix: uint32(time.Now().Unix())})
		if err != nil {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		reqMap, err := ntlv.DecodeMap(plain)
		if err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if hdr.Mode == envelope.ModeUnaryRPC && hdr.Flags == envelope.FlagDuplex {
			op, _ := ntlv.GetString(reqMap, "op")
			channelID, _ := ntlv.GetString(reqMap, "channel")
			if op == "duplex_open" {
				rawSuites, _ := ntlv.GetBytes(reqMap, "suites")
				saltBytes, _ := ntlv.GetBytes(reqMap, "client_salt")
				if len(rawSuites) == 0 || len(saltBytes) != envelope.SessionSaltSize {
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				suites := make([]envelope.CipherSuite, len(rawSuites))
				for i, b := range rawSuites {
					suites[i] = envelope.CipherSuite(b)
				}
				suite, ok := handshake.NegotiateCipherSuite(suites, []envelope.CipherSuite{
					envelope.SuiteAES128GCM,
					envelope.SuiteAES128CTRHMACSHA256,
					envelope.SuiteChaCha20Poly1305,
					envelope.SuiteChaCha20HMACSHA256,
				})
				if !ok {
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				var clientSalt, serverSalt [envelope.SessionSaltSize]byte
				copy(clientSalt[:], saltBytes)
				_, _ = rand.Read(serverSalt[:])
				sessKeys, keyErr := envelope.DeriveSessionKeys(keys.PRK, suite, clientSalt, serverSalt)
				if keyErr != nil {
					w.WriteHeader(http.StatusInternalServerError)
					return
				}
				codec, codecErr := envelope.NewSessionCodec(sessKeys, false)
				if codecErr != nil {
					w.WriteHeader(http.StatusInternalServerError)
					return
				}
				hsPlain, hsErr := handshake.EncodeSessionOpenResponse(handshake.SessionOpenResponse{
					Suite:      suite,
					ServerSalt: serverSalt,
				})
				if hsErr != nil {
					w.WriteHeader(http.StatusInternalServerError)
					return
				}
				hsNonce, _ := envelope.MakeStatelessNonce(uint32(time.Now().Unix()))
				hsWire, packErr := envelope.PackFrame(keys, envelope.Header{
					Mode:        envelope.ModeHandshake,
					Flags:       envelope.FlagResponse,
					CipherSuite: hdr.CipherSuite,
					EndpointID:  epID,
					Nonce:       hsNonce,
					TraceID:     hdr.TraceID,
				}, hsPlain)
				if packErr != nil {
					w.WriteHeader(http.StatusInternalServerError)
					return
				}

				flusher, _ := w.(http.Flusher)
				srvTr := newProxyIntegrationDuplexTransport(w, flusher, jsonProfile)
				channels.Store(channelID, srvTr)
				defer func() {
					_ = srvTr.Close()
					channels.Delete(channelID)
				}()

				w.Header().Set("Content-Type", "text/event-stream")
				w.Header().Set("Cache-Control", "no-store, no-transform")
				w.Header().Set("X-Accel-Buffering", "no")
				w.WriteHeader(jsonProfile.Response.StatusCode)
				if err := srvTr.WriteFrame(r.Context(), hsWire); err != nil {
					return
				}
				ms, sessErr := mux.NewSession(srvTr, mux.Config{
					Role:  mux.RoleServer,
					Codec: codec,
					UnaryHandler: func(_ context.Context, req map[string]any) (map[string]any, uint8, error) {
						return handleUnary(req, true), 0, nil
					},
				})
				if sessErr != nil {
					return
				}
				go func() {
					for {
						st, acceptErr := ms.AcceptStream(r.Context())
						if acceptErr != nil {
							return
						}
						go func(s *mux.Stream) {
							streamDownloads.Add(1)
							target := ntlv.ScalarString(s.Args()["path"])
							fx, exists := fixtures[target]
							if !exists {
								_ = s.Reset("path_not_found", "not found")
								return
							}
							_, _ = s.Write(fx.data)
							_ = s.Close()
						}(st)
					}
				}()
				select {
				case <-r.Context().Done():
				case <-srvTr.done:
				}
				_ = srvTr.Close()
				_ = ms.Close()
				ms.Wait()
				return
			}
		}

		respPlain, _ := ntlv.EncodeMap(handleUnary(reqMap, false))
		nonce, _ := envelope.MakeStatelessNonce(uint32(time.Now().Unix()))
		respWire, _ := envelope.PackFrame(keys, envelope.Header{
			Mode:        hdr.Mode,
			Flags:       envelope.FlagResponse,
			CipherSuite: hdr.CipherSuite,
			EndpointID:  epID,
			Nonce:       nonce,
			TraceID:     hdr.TraceID,
		}, respPlain)
		writeProfileFrame(w, respWire)
	}))
	t.Cleanup(func() {
		targetSrv.CloseClientConnections()
		targetSrv.Close()
	})

	var throttleSSE atomic.Bool
	throttleSSE.Store(true)
	proxySrv := newBurpLikeForwardProxy(t, &throttleSSE)
	t.Cleanup(func() {
		proxySrv.CloseClientConnections()
		proxySrv.Close()
	})
	t.Cleanup(func() { _ = svc.Close() })

	endpointURL := targetSrv.URL + "/cloudrasp-vulns/index/hello"
	proxyURL := proxySrv.URL
	if _, err := svc.UpdateSite(ctx, site.ID, UpdateSiteInput{
		Endpoint: &endpointURL,
		ProxyURL: &proxyURL,
	}); err != nil {
		t.Fatalf("UpdateSite: %v", err)
	}

	up, err := svc.UpgradeSiteTransport(ctx, actor, site.ID, "")
	if err != nil {
		t.Fatalf("UpgradeSiteTransport through proxy: %v", err)
	}
	if up.ActiveTransport != string(handshake.TransportHTTPDuplex) {
		t.Fatalf("expected active transport http_duplex, got %q", up.ActiveTransport)
	}

	waitCompleted := func(taskID string, timeout time.Duration) *FileTransferTask {
		t.Helper()
		deadline := time.Now().Add(timeout)
		for time.Now().Before(deadline) {
			cur, err := svc.GetFileTransfer(ctx, site.ID, taskID)
			if err != nil {
				t.Fatalf("GetFileTransfer(%s): %v", taskID, err)
			}
			if cur.Status == TransferStatusCompleted {
				return cur
			}
			if cur.Status == TransferStatusFailed || cur.Status == TransferStatusCanceled {
				t.Fatalf("transfer %s failed: status=%s code=%q msg=%q", taskID, cur.Status, cur.ErrorCode, cur.ErrorMessage)
			}
			time.Sleep(25 * time.Millisecond)
		}
		cur, _ := svc.GetFileTransfer(ctx, site.ID, taskID)
		t.Fatalf("timed out waiting for transfer %s: %+v", taskID, cur)
		return nil
	}

	// 1. Small file through Burp-throttled SSE proxy completes directly over http_duplex without unary fallback.
	smallTask, err := svc.StartFileDownloadTransfer(ctx, actor, site.ID, StartDownloadTransferInput{
		RemotePath:        "/etc/hostname",
		Destination:       TransferDestWorkspace,
		ChunkSize:         fsmanager.MaxChunkSize,
		ChecksumAlgorithm: fsmanager.ChecksumSHA256,
	})
	if err != nil {
		t.Fatalf("StartFileDownloadTransfer(small): %v", err)
	}
	smallDone := waitCompleted(smallTask.ID, 5*time.Second)
	gotSmall, err := os.ReadFile(smallDone.LocalPath)
	if err != nil || !bytes.Equal(gotSmall, smallData) {
		t.Fatalf("small downloaded file mismatch: err=%v len=%d", err, len(gotSmall))
	}
	if directUnaryDownloads.Load() != 0 || muxUnaryDownloads.Load() != 0 {
		t.Fatalf("small file should stay on http_duplex stream, got directUnary=%d muxUnary=%d", directUnaryDownloads.Load(), muxUnaryDownloads.Load())
	}

	// 2. Large (>1 MiB) file through Burp-throttled SSE proxy (4096 B / 200ms) automatically detects
	// SSE throttling and completes via direct Unary HTTP (ForceUnary) while preserving http_duplex transport.
	largeTask, err := svc.StartFileDownloadTransfer(ctx, actor, site.ID, StartDownloadTransferInput{
		RemotePath:        "/usr/local/tomcat/./webapps/app-fixture.war",
		Destination:       TransferDestWorkspace,
		SaveAs:            "throttled-fallback.war",
		ChunkSize:         fsmanager.MaxChunkSize,
		ChecksumAlgorithm: fsmanager.ChecksumSHA256,
	})
	if err != nil {
		t.Fatalf("StartFileDownloadTransfer(large throttled): %v", err)
	}
	largeDone := waitCompleted(largeTask.ID, 15*time.Second)
	gotLarge, err := os.ReadFile(largeDone.LocalPath)
	if err != nil || !bytes.Equal(gotLarge, largeData) {
		t.Fatalf("large throttled downloaded file mismatch: err=%v len=%d", err, len(gotLarge))
	}
	if !largeDone.ChecksumVerified || largeDone.Checksum != largeSHA {
		t.Fatalf("large throttled checksum mismatch: verified=%v sum=%s", largeDone.ChecksumVerified, largeDone.Checksum)
	}
	if directUnaryDownloads.Load() == 0 {
		t.Fatal("expected direct unary HTTP fallback calls when SSE proxy throttled")
	}
	if muxUnaryDownloads.Load() != 0 {
		t.Fatalf("unary fallback must bypass throttled http_duplex mux session, got %d mux unary calls", muxUnaryDownloads.Load())
	}

	// 3. With SSE throttling disabled, large file stays 100% on http_duplex stream without unary fallback.
	throttleSSE.Store(false)
	// Wait briefly for any already-throttled residual SSE frame from case 2 to finish draining or re-upgrade cleanly.
	if _, err := svc.DowngradeSiteTransport(ctx, actor, site.ID); err != nil {
		t.Fatalf("DowngradeSiteTransport: %v", err)
	}
	if _, err := svc.UpgradeSiteTransport(ctx, actor, site.ID, ""); err != nil {
		t.Fatalf("re-UpgradeSiteTransport: %v", err)
	}
	directBefore := directUnaryDownloads.Load()
	streamBefore := streamDownloads.Load()
	fastTask, err := svc.StartFileDownloadTransfer(ctx, actor, site.ID, StartDownloadTransferInput{
		RemotePath:        "/usr/local/tomcat/./webapps/app-fixture.war",
		Destination:       TransferDestWorkspace,
		SaveAs:            "fast-stream.war",
		ChunkSize:         fsmanager.MaxChunkSize,
		ChecksumAlgorithm: fsmanager.ChecksumSHA256,
	})
	if err != nil {
		t.Fatalf("StartFileDownloadTransfer(large unthrottled): %v", err)
	}
	fastDone := waitCompleted(fastTask.ID, 10*time.Second)
	gotFast, err := os.ReadFile(fastDone.LocalPath)
	if err != nil || !bytes.Equal(gotFast, largeData) {
		t.Fatalf("large unthrottled downloaded file mismatch: err=%v len=%d", err, len(gotFast))
	}
	if directUnaryDownloads.Load() != directBefore {
		t.Fatalf("unthrottled http_duplex download should not fall back to unary, got %d unary calls", directUnaryDownloads.Load()-directBefore)
	}
	if streamDownloads.Load() <= streamBefore {
		t.Fatal("expected unthrottled large download to run over fs.download stream")
	}
}
