package sessiontest

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"

	"noone/internal/comm/carrier"
	"noone/internal/comm/envelope"
	"noone/internal/comm/handshake"
	"noone/internal/comm/mux"
	"noone/internal/comm/ntlv"
	"noone/internal/comm/session"
	"noone/internal/comm/traffic"
	"noone/internal/comm/tunnel"
)

type Handler func(ctx context.Context, request map[string]any) map[string]any
type StreamHandler func(ctx context.Context, st *mux.Stream)

type ServerOptions struct {
	PSK              []byte
	SupportedSuites  []envelope.CipherSuite
	EnableWebSocket  bool
	EnableGRPC       bool
	EnableHTTPDuplex bool
	EnableTunnel     bool
	EnableTLS        bool
	RuntimeTier      uint8
	RuntimeLanguage  string
	RuntimeVersion   string
	RuntimeOS        string
	RuntimeArch      string
	RuntimePathSep   string
	BootInstanceID   string
	StreamStaged     bool
	Handler          Handler
	StreamHandler    StreamHandler
	TrafficProfile   *traffic.TrafficProfile
	ForcePolicyEpoch *uint16 // optional override for testing PolicyEpoch mismatch resync
}

type FullServer struct {
	HTTPServer *httptest.Server
	Manager    *session.Manager
	Session    session.EndpointSession
	Keys       envelope.DerivedKeys
	SiteBaseID [envelope.SiteBaseIDSize]byte
	EndpointID [envelope.EndpointIDSize]byte

	mu            sync.Mutex
	policy        *tunnel.CompiledPolicy
	forcedEpoch   *uint16
	streamStaged  bool
	bootID        string
	policySyncCnt atomic.Int32
	duplexUpCnt   atomic.Int32
	wsConnCnt     atomic.Int32
	grpcConnCnt   atomic.Int32
}

func (fs *FullServer) PolicySyncCount() int32 { return fs.policySyncCnt.Load() }
func (fs *FullServer) DuplexUpCount() int32   { return fs.duplexUpCnt.Load() }
func (fs *FullServer) WSConnCount() int32     { return fs.wsConnCnt.Load() }
func (fs *FullServer) GRPCConnCount() int32   { return fs.grpcConnCnt.Load() }

func (fs *FullServer) SetBootInstanceID(id string) {
	fs.mu.Lock()
	fs.bootID = id
	fs.streamStaged = false
	fs.mu.Unlock()
}

func (fs *FullServer) SetStreamStaged(staged bool) {
	fs.mu.Lock()
	fs.streamStaged = staged
	fs.mu.Unlock()
}

func (fs *FullServer) SetForcedPolicyEpoch(ep *uint16) {
	fs.mu.Lock()
	fs.forcedEpoch = ep
	fs.mu.Unlock()
}

// NewServer creates a real NNEP/4.0 loopback test server compatible with existing callers.
func NewServer(t testing.TB, psk []byte, handler Handler) (*httptest.Server, session.EndpointSession) {
	t.Helper()
	fs := NewFullServer(t, ServerOptions{
		PSK:              psk,
		EnableWebSocket:  true,
		EnableHTTPDuplex: true,
		EnableTunnel:     true,
		StreamStaged:     true,
		Handler:          handler,
	})
	return fs.HTTPServer, fs.Session
}

func NewFullServer(t testing.TB, opts ServerOptions) *FullServer {
	t.Helper()
	psk := opts.PSK
	if len(psk) == 0 {
		psk = make([]byte, envelope.KeySize)
		_, _ = rand.Read(psk)
	}
	baseID, err := envelope.DefaultSiteBaseID(psk)
	if err != nil {
		t.Fatal(err)
	}
	keys, err := envelope.DeriveKeys(psk, baseID)
	if err != nil {
		t.Fatal(err)
	}
	endpointID := envelope.MakeEndpointID(baseID, [envelope.WorkerSubIDSize]byte{0, 0, 0, 1})
	suites := opts.SupportedSuites
	if len(suites) == 0 {
		suites = []envelope.CipherSuite{
			envelope.SuiteAES128GCM,
			envelope.SuiteAES128CTRHMACSHA256,
			envelope.SuiteChaCha20Poly1305,
			envelope.SuiteChaCha20HMACSHA256,
		}
	}
	tier := opts.RuntimeTier
	if tier == 0 {
		tier = handshake.RuntimeTierNode16
	}
	bootID := opts.BootInstanceID
	if bootID == "" {
		bootID = "sessiontest-boot-1"
	}
	runtimeLanguage := opts.RuntimeLanguage
	if runtimeLanguage == "" {
		runtimeLanguage = "nodejs"
	}
	runtimeVersion := opts.RuntimeVersion
	if runtimeVersion == "" {
		runtimeVersion = "20.0.0"
	}

	fs := &FullServer{
		Keys:         keys,
		SiteBaseID:   baseID,
		EndpointID:   endpointID,
		policy:       tunnel.DefaultAllowAllPolicy(0),
		forcedEpoch:  opts.ForcePolicyEpoch,
		streamStaged: opts.StreamStaged,
		bootID:       bootID,
	}

	replay := envelope.NewReplayCache()
	var channels sync.Map // hex(16B token) -> *duplexChannel

	var suiteBytes []byte
	for _, s := range suites {
		suiteBytes = append(suiteBytes, byte(s))
	}

	buildCaps := func() *handshake.EndpointCapabilities {
		fs.mu.Lock()
		staged := fs.streamStaged
		bid := fs.bootID
		fs.mu.Unlock()
		return &handshake.EndpointCapabilities{
			Status:         "ok",
			BootInstanceID: bid,
			Runtime: handshake.RuntimeInfo{
				Language:    runtimeLanguage,
				Version:     runtimeVersion,
				OS:          opts.RuntimeOS,
				Arch:        opts.RuntimeArch,
				PathSep:     opts.RuntimePathSep,
				WorkerModel: "resident",
			},
			Capabilities: handshake.Capabilities{
				MemoryResident:   true,
				LocalCacheStore:  handshake.CacheVMContext,
				WebSocketUpgrade: opts.EnableWebSocket,
				HTTP2Trailers:    opts.EnableGRPC,
				ChunkedStreaming: opts.EnableHTTPDuplex,
				StreamStaged:     staged,
				HostTrack:        "nodejs_http",
				RuntimeTier:      tier,
				TunnelSupported:  opts.EnableTunnel,
				GzipSupported:    !strings.EqualFold(runtimeLanguage, "asp"),
				CipherSuites:     suiteBytes,
			},
		}
	}

	applyPolicy := func(rawPolicy []byte) (uint16, error) {
		cp, pErr := tunnel.DecodeBinaryPolicy(rawPolicy)
		if pErr != nil {
			return 0, pErr
		}
		fs.mu.Lock()
		fs.policy = cp
		fs.forcedEpoch = nil
		fs.mu.Unlock()
		fs.policySyncCnt.Add(1)
		return cp.Epoch, nil
	}

	buildLocalHello := func(coalesceWS bool) mux.MuxHello {
		localHello := mux.DefaultControllerMuxHello()
		localHello.RuntimeTier = tier
		if !opts.EnableTunnel {
			localHello.Flags &^= mux.MuxHelloFlagTunnelProxySupported
		}
		if coalesceWS {
			localHello.Flags |= mux.MuxHelloFlagCoalescedFrames
		}
		return localHello
	}

	handleUnaryMap := func(ctx context.Context, reqMap map[string]any) map[string]any {
		op, _ := ntlv.GetString(reqMap, "op")
		switch op {
		case "handshake":
			if ver, ok := ntlv.GetInt32(reqMap, "ver"); !ok || ver != envelope.ProtocolVer {
				return map[string]any{"status": "error", "error_code": "version_mismatch", "error": "unsupported protocol version"}
			}
			m, err := handshake.EncodeResponseMap(buildCaps())
			if err != nil {
				return map[string]any{"status": "error", "error": err.Error()}
			}
			return m
		case "transport_stage":
			fs.mu.Lock()
			fs.streamStaged = true
			bid := fs.bootID
			fs.mu.Unlock()
			caps := buildCaps()
			return map[string]any{
				"status":           "ok",
				"stream_staged":    true,
				"boot_instance_id": bid,
				"capabilities": map[string]any{
					"memory_resident":   true,
					"stream_staged":     true,
					"host_track":        caps.Capabilities.HostTrack,
					"websocket_upgrade": caps.Capabilities.WebSocketUpgrade,
					"http2_trailers":    caps.Capabilities.HTTP2Trailers,
					"chunked_streaming": caps.Capabilities.ChunkedStreaming,
				},
			}
		case "transport_unstage":
			fs.mu.Lock()
			fs.streamStaged = false
			bid := fs.bootID
			fs.mu.Unlock()
			return map[string]any{
				"status":           "ok",
				"stream_staged":    false,
				"boot_instance_id": bid,
			}
		default:
			if opts.Handler != nil {
				return opts.Handler(ctx, reqMap)
			}
			return map[string]any{"status": "ok"}
		}
	}

	serveMux := func(ctx context.Context, tr mux.FrameTransport, codec *envelope.SessionCodec, peerHello *mux.MuxHello, hasInlinePolicy bool, inlineEpoch uint16, coalesceWS bool) {
		localHello := buildLocalHello(coalesceWS)
		ms, err := mux.NewSession(tr, mux.Config{
			Role:       mux.RoleServer,
			Codec:      codec,
			LocalHello: &localHello,
			UnaryHandler: func(uctx context.Context, req map[string]any) (map[string]any, uint8, error) {
				return handleUnaryMap(uctx, req), 0, nil
			},
			PolicySyncHandler: func(_ context.Context, rawPolicy []byte) (uint16, error) {
				return applyPolicy(rawPolicy)
			},
		})
		if err != nil {
			return
		}
		if peerHello != nil {
			ms.ApplyInlineMuxHello(localHello, *peerHello)
		}
		if hasInlinePolicy {
			ms.SetAppliedPolicyEpoch(inlineEpoch)
		}
		defer func() {
			_ = ms.Close()
			ms.Wait()
		}()

		for {
			st, aErr := ms.AcceptStream(ctx)
			if aErr != nil {
				return
			}
			switch {
			case st.IsTunnel():
				go fs.handleTunnelStream(ctx, ms, st, opts.EnableTunnel)
			case opts.StreamHandler != nil:
				go opts.StreamHandler(ctx, st)
			default:
				go func(stream *mux.Stream) {
					_, _ = io.Copy(stream, stream)
					_ = stream.CloseWrite()
				}(st)
			}
		}
	}

	negotiateSession := func(openWire []byte, coalesceWS bool) (respWire []byte, codec *envelope.SessionCodec, peerHello *mux.MuxHello, hasPolicy bool, policyEpoch uint16, err error) {
		hdr, plain, err := envelope.UnpackFrame(keys, openWire, envelope.UnpackOptions{
			ExpectResponse:     false,
			NowUnix:            uint32(time.Now().Unix()),
			SkipTimestampCheck: true,
		})
		if err != nil {
			return nil, nil, nil, false, 0, err
		}
		req, err := handshake.DecodeSessionOpenRequest(plain)
		if err != nil {
			return nil, nil, nil, false, 0, err
		}
		suite, ok := handshake.NegotiateCipherSuite(req.Suites, suites)
		if !ok {
			return nil, nil, nil, false, 0, errors.New("no mutually supported cipher suite")
		}
		var respHelloBytes []byte
		if len(req.MuxHello) > 0 {
			decoded, hErr := mux.DecodeMuxHello(req.MuxHello)
			if hErr != nil {
				return nil, nil, nil, false, 0, hErr
			}
			peerHello = &decoded
			localHello := buildLocalHello(coalesceWS)
			respHelloBytes = localHello.Encode()
		}
		if len(req.PolicyPayload) > 0 {
			ep, pErr := applyPolicy(req.PolicyPayload)
			if pErr != nil {
				return nil, nil, nil, false, 0, pErr
			}
			hasPolicy = true
			policyEpoch = ep
		}
		var serverSalt [envelope.SessionSaltSize]byte
		_, _ = rand.Read(serverSalt[:])
		sessKeys, err := envelope.DeriveSessionKeys(keys.PRK, suite, req.ClientSalt, serverSalt)
		if err != nil {
			return nil, nil, nil, false, 0, err
		}
		codec, err = envelope.NewSessionCodec(sessKeys, false)
		if err != nil {
			return nil, nil, nil, false, 0, err
		}
		respPlain, err := handshake.EncodeSessionOpenResponse(handshake.SessionOpenResponse{
			Suite:          suite,
			ServerSalt:     serverSalt,
			MuxHello:       respHelloBytes,
			PolicyEpoch:    policyEpoch,
			HasPolicyEpoch: hasPolicy,
		})
		if err != nil {
			return nil, nil, nil, false, 0, err
		}
		nonce, _ := envelope.MakeStatelessNonce(uint32(time.Now().Unix()))
		respWire, err = envelope.PackFrame(keys, envelope.Header{
			Mode:        envelope.ModeHandshake,
			Flags:       envelope.FlagResponse,
			CipherSuite: hdr.CipherSuite,
			EndpointID:  endpointID,
			Nonce:       nonce,
			TraceID:     hdr.TraceID,
		}, respPlain)
		return respWire, codec, peerHello, hasPolicy, policyEpoch, err
	}

	httpHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// 1. WebSocket upgrade
		if strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
			if !opts.EnableWebSocket {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			conn, err := websocket.Accept(w, r, nil)
			if err != nil {
				return
			}
			fs.wsConnCnt.Add(1)
			tr := carrier.NewWebSocketFrameTransport(conn, "server closed")
			defer tr.Close()

			openWire, err := tr.ReadFrame(r.Context())
			if err != nil {
				return
			}
			// Check if this is a persistent session_open or unary WS frame
			hdr, plain, uErr := envelope.UnpackFrame(keys, openWire, envelope.UnpackOptions{
				ExpectResponse:     false,
				NowUnix:            uint32(time.Now().Unix()),
				SkipTimestampCheck: true,
			})
			if uErr != nil {
				return
			}
			if hdr.Mode == envelope.ModeHandshake {
				if req, sErr := handshake.DecodeSessionOpenRequest(plain); sErr == nil {
					_ = req
					respWire, codec, peerHello, hasPolicy, policyEpoch, nErr := negotiateSession(openWire, true)
					if nErr != nil {
						return
					}
					if err := tr.WriteFrame(r.Context(), respWire); err != nil {
						return
					}
					serveMux(r.Context(), tr, codec, peerHello, hasPolicy, policyEpoch, true)
					return
				}
			}
			if (hdr.Flags&envelope.FlagGzip) != 0 && len(plain) > 0 {
				var gErr error
				plain, gErr = envelope.DecompressGzipLimited(plain, envelope.MaxFramePayloadBytes)
				if gErr != nil {
					return
				}
			}
			// Stateless unary over WS
			var respPlain []byte
			respFlags := envelope.FlagResponse
			if hdr.Mode == envelope.ModeHandshake {
				respPlain, _ = handshake.EncodeResponse(buildCaps())
			} else {
				reqMap, _ := ntlv.DecodeMap(plain)
				respPlain, _ = ntlv.EncodeMap(handleUnaryMap(r.Context(), reqMap))
				if comp, ok := envelope.TryCompressGzipAdaptive(respPlain); ok {
					respPlain = comp
					respFlags |= envelope.FlagGzip
				}
			}
			nonce, _ := envelope.MakeStatelessNonce(uint32(time.Now().Unix()))
			respWire, _ := envelope.PackFrame(keys, envelope.Header{
				Mode: hdr.Mode, Flags: respFlags, CipherSuite: hdr.CipherSuite,
				EndpointID: endpointID, Nonce: nonce, TraceID: hdr.TraceID,
			}, respPlain)
			_ = tr.WriteFrame(r.Context(), respWire)
			return
		}

		// 2. gRPC HTTP/2 stream
		if strings.HasPrefix(strings.ToLower(r.Header.Get("Content-Type")), carrier.ContentTypeGRPC) {
			if !opts.EnableGRPC {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			fs.grpcConnCnt.Add(1)
			flusher, ok := w.(http.Flusher)
			if !ok {
				w.WriteHeader(http.StatusInternalServerError)
				return
			}
			w.Header().Set("Content-Type", carrier.ContentTypeGRPC)
			w.WriteHeader(http.StatusOK)
			flusher.Flush()

			flag, openWire, err := carrier.ReadLPMFrame(r.Body, envelope.MinFrameSize+envelope.MaxFramePayloadBytes)
			if err != nil || flag != carrier.LPMFlagData {
				return
			}
			respWire, codec, peerHello, hasPolicy, policyEpoch, err := negotiateSession(openWire, false)
			if err != nil {
				return
			}
			if err := carrier.WriteLPMFrame(w, carrier.LPMFlagData, respWire); err != nil {
				return
			}
			flusher.Flush()

			tr := &serverGRPCTransport{r: r.Body, w: w, flusher: flusher}
			serveMux(r.Context(), tr, codec, peerHello, hasPolicy, policyEpoch, false)
			return
		}

		// 3. Body read for Binary HTTPDuplex uplink / duplex_open / Unary HTTP
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}

		// 3a. Opaque binary HTTPDuplex uplink: [52B opaque uplink header][25B+ opaque session frames...]
		if chID, batchSeq, _, upErr := envelope.UnpackDuplexUplinkHeader(keys, raw); upErr == nil {
			fs.duplexUpCnt.Add(1)
			channelHex := hex.EncodeToString(chID[:])
			val, ok := channels.Load(channelHex)
			if !ok {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			ch, ok := val.(*duplexChannel)
			if !ok {
				w.WriteHeader(http.StatusInternalServerError)
				return
			}
			if batchSeq == ^uint64(0) {
				ch.close()
				channels.Delete(channelHex)
				w.WriteHeader(http.StatusNoContent)
				return
			}
			if err := ch.pushUplinkBatch(batchSeq, raw[envelope.DuplexUplinkHeaderSize:]); err != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			w.WriteHeader(http.StatusNoContent)
			return
		}

		// 3b. Opaque stateless 76B+ NNEP/5.0 frame (UnaryRPC, Handshake, or duplex_open)
		header, plain, err := envelope.UnpackFrame(keys, raw, envelope.UnpackOptions{
			ExpectResponse: false,
			NowUnix:        uint32(time.Now().Unix()),
			ReplayCache:    replay,
		})
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if (header.Flags&envelope.FlagGzip) != 0 && (header.Flags&envelope.FlagBootstrap) == 0 && len(plain) > 0 {
			plain, err = envelope.DecompressGzipLimited(plain, envelope.MaxFramePayloadBytes)
			if err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
		}

		// duplex_open
		if header.Mode == envelope.ModeUnaryRPC && (header.Flags&envelope.FlagDuplex) != 0 {
			if !opts.EnableHTTPDuplex {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			reqMap, decErr := ntlv.DecodeMap(plain)
			if decErr != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			op, _ := ntlv.GetString(reqMap, "op")
			if op != "duplex_open" {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			channelHex, _ := ntlv.GetString(reqMap, "channel")
			rawSuites, _ := ntlv.GetBytes(reqMap, "suites")
			clientSaltBytes, _ := ntlv.GetBytes(reqMap, "client_salt")
			rawBinary, _ := ntlv.GetBool(reqMap, "raw_binary")
			if len(channelHex) != 32 || len(clientSaltBytes) != envelope.SessionSaltSize || len(rawSuites) == 0 {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			clientSuites := make([]envelope.CipherSuite, len(rawSuites))
			for i, b := range rawSuites {
				clientSuites[i] = envelope.CipherSuite(b)
			}
			suite, ok := handshake.NegotiateCipherSuite(clientSuites, suites)
			if !ok {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			var (
				peerHello      *mux.MuxHello
				respHelloBytes []byte
				hasPolicy      bool
				policyEpoch    uint16
			)
			if mh, hasMH := ntlv.GetBytes(reqMap, "mux_hello"); hasMH && len(mh) > 0 {
				decoded, hErr := mux.DecodeMuxHello(mh)
				if hErr != nil {
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				peerHello = &decoded
				localHello := buildLocalHello(false)
				respHelloBytes = localHello.Encode()
			}
			if polBytes, hasPol := ntlv.GetBytes(reqMap, "policy"); hasPol && len(polBytes) > 0 {
				ep, pErr := applyPolicy(polBytes)
				if pErr != nil {
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				hasPolicy = true
				policyEpoch = ep
			}

			var clientSalt, serverSalt [envelope.SessionSaltSize]byte
			copy(clientSalt[:], clientSaltBytes)
			_, _ = rand.Read(serverSalt[:])

			sessKeys, err := envelope.DeriveSessionKeys(keys.PRK, suite, clientSalt, serverSalt)
			if err != nil {
				w.WriteHeader(http.StatusInternalServerError)
				return
			}
			codec, err := envelope.NewSessionCodec(sessKeys, false)
			if err != nil {
				w.WriteHeader(http.StatusInternalServerError)
				return
			}
			respPlain, _ := handshake.EncodeSessionOpenResponse(handshake.SessionOpenResponse{
				Suite:          suite,
				ServerSalt:     serverSalt,
				MuxHello:       respHelloBytes,
				PolicyEpoch:    policyEpoch,
				HasPolicyEpoch: hasPolicy,
			})
			nonce, _ := envelope.MakeStatelessNonce(uint32(time.Now().Unix()))
			hsRespWire, _ := envelope.PackFrame(keys, envelope.Header{
				Mode:        envelope.ModeHandshake,
				Flags:       envelope.FlagResponse,
				CipherSuite: header.CipherSuite,
				EndpointID:  endpointID,
				Nonce:       nonce,
				TraceID:     header.TraceID,
			}, respPlain)

			flusher, ok := w.(http.Flusher)
			if !ok {
				w.WriteHeader(http.StatusInternalServerError)
				return
			}
			ch := newDuplexChannel(w, flusher, rawBinary, codec)
			channels.Store(channelHex, ch)
			defer func() {
				ch.close()
				channels.Delete(channelHex)
			}()

			if rawBinary {
				mask := envelope.DeriveDuplexInitLenMask(keys.PRK, clientSalt)
				var lenHdr [4]byte
				binary.BigEndian.PutUint32(lenHdr[:], uint32(len(hsRespWire)))
				for i := range 4 {
					lenHdr[i] ^= mask[i]
				}
				w.Header().Set("Content-Type", "application/octet-stream")
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write(lenHdr[:])
				_, _ = w.Write(hsRespWire)
				flusher.Flush()
			} else {
				w.Header().Set("Content-Type", "text/event-stream")
				w.WriteHeader(http.StatusOK)
				_, _ = fmt.Fprintf(w, "data: %s\n\n", base64.RawURLEncoding.EncodeToString(hsRespWire))
				flusher.Flush()
			}

			serveMux(r.Context(), ch, codec, peerHello, hasPolicy, policyEpoch, false)
			return
		}

		var responsePlain []byte
		respFlags := envelope.FlagResponse
		if header.Mode == envelope.ModeHandshake {
			responsePlain, err = handshake.EncodeResponse(buildCaps())
		} else {
			var request map[string]any
			request, err = ntlv.DecodeMap(plain)
			if err == nil {
				responsePlain, err = ntlv.EncodeMap(handleUnaryMap(r.Context(), request))
				if err == nil {
					if comp, ok := envelope.TryCompressGzipAdaptive(responsePlain); ok {
						responsePlain = comp
						respFlags |= envelope.FlagGzip
					}
				}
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
			Mode:        header.Mode,
			Flags:       respFlags,
			CipherSuite: header.CipherSuite,
			EndpointID:  endpointID,
			Nonce:       nonce,
			TraceID:     header.TraceID,
		}, responsePlain)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		if err := writeHTTPFrameResponse(w, opts.TrafficProfile, wire); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
		}
	})

	var srv *httptest.Server
	if opts.EnableTLS || opts.EnableGRPC {
		srv = httptest.NewUnstartedServer(httpHandler)
		srv.EnableHTTP2 = true
		srv.StartTLS()
	} else {
		srv = httptest.NewServer(httpHandler)
	}
	t.Cleanup(srv.Close)

	manager := session.NewManager()
	t.Cleanup(manager.Close)
	sess, err := manager.RegisterSite(session.SiteSpec{
		SiteID:          "sessiontest",
		SiteBaseID:      baseID,
		PSK:             psk,
		Endpoint:        srv.URL,
		TLSVerify:       false,
		PreferredSuites: suites,
		Timeout:         5 * time.Second,
		TrafficProfile:  opts.TrafficProfile,
	})
	if err != nil {
		t.Fatal(err)
	}
	fs.HTTPServer = srv
	fs.Manager = manager
	fs.Session = sess
	return fs
}

func writeHTTPFrameResponse(w http.ResponseWriter, profile *traffic.TrafficProfile, wire []byte) error {
	if profile == nil {
		w.Header().Set("Content-Type", "application/octet-stream")
		_, err := w.Write(wire)
		return err
	}
	p := profile.Normalized()
	response := p.Response
	encoded, err := traffic.EncodePayload(wire, response.Encoding)
	if err != nil {
		return err
	}
	var body []byte
	switch response.Carrier.Type {
	case traffic.CarrierRawBody:
		body = encoded
	case traffic.CarrierHeader:
		if response.ContentType != "" {
			w.Header().Set("Content-Type", response.ContentType)
		}
		for name, value := range response.Headers {
			w.Header().Set(name, value)
		}
		w.Header().Set(response.Carrier.FieldName, string(encoded))
	case traffic.CarrierCookie:
		if response.ContentType != "" {
			w.Header().Set("Content-Type", response.ContentType)
		}
		for name, value := range response.Headers {
			w.Header().Set(name, value)
		}
		http.SetCookie(w, &http.Cookie{Name: response.Carrier.FieldName, Value: string(encoded)})
	default:
		return fmt.Errorf("unsupported response carrier %q", response.Carrier.Type)
	}
	if response.ContentType != "" && response.Carrier.Type == traffic.CarrierRawBody {
		w.Header().Set("Content-Type", response.ContentType)
	}
	for name, value := range response.Headers {
		if response.Carrier.Type == traffic.CarrierRawBody {
			w.Header().Set(name, value)
		}
	}
	status := response.StatusCode
	if status == 0 {
		status = http.StatusOK
	}
	w.WriteHeader(status)
	if len(body) > 0 {
		_, err = w.Write(body)
	}
	return err
}

func (fs *FullServer) handleTunnelStream(ctx context.Context, ms *mux.Session, st *mux.Stream, enabled bool) {
	if !enabled {
		_ = st.AbortLocal(mux.ResetCodeUnsupported, "tunnel proxy not enabled")
		return
	}
	req := st.TunnelOpen()
	if req == nil {
		_ = st.AbortLocal(mux.ResetCodeProtocolError, "missing tunnel open metadata")
		return
	}

	fs.mu.Lock()
	pol := fs.policy
	forcedEp := fs.forcedEpoch
	fs.mu.Unlock()

	currentEpoch := pol.Epoch
	if forcedEp != nil {
		currentEpoch = *forcedEp
	}
	if req.PolicyEpoch != currentEpoch {
		_ = st.AbortLocal(mux.ResetCodePolicyEpochMismatch, fmt.Sprintf("policy epoch mismatch: got %d, endpoint has %d", req.PolicyEpoch, currentEpoch))
		return
	}

	timeout := time.Duration(req.ConnectTimeoutMs) * time.Millisecond
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	dialCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	ips, err := resolveTargetIPs(dialCtx, req.Host, req.Family)
	if err != nil || len(ips) == 0 {
		msg := "dns lookup failed"
		if err != nil {
			msg = err.Error()
		}
		_ = st.AbortLocal(mux.ResetCodeDNSFailed, msg)
		return
	}

	var allowedIPs []netip.Addr
	for _, ip := range ips {
		if pol.CheckHostIPPort(req.Host, ip, req.Port) == nil {
			allowedIPs = append(allowedIPs, ip)
		}
	}
	if len(allowedIPs) == 0 {
		_ = st.AbortLocal(mux.ResetCodeDenied, fmt.Sprintf("target %s:%d denied by policy", req.Host, req.Port))
		return
	}

	var targetConn net.Conn
	var lastErr error
	dialer := &net.Dialer{}
	for _, ip := range allowedIPs {
		addr := net.JoinHostPort(ip.String(), strconv.Itoa(int(req.Port)))
		c, dErr := dialer.DialContext(dialCtx, "tcp", addr)
		if dErr == nil {
			targetConn = c
			break
		}
		lastErr = dErr
	}
	if targetConn == nil {
		code := mux.ResetCodeConnectFailed
		if errors.Is(lastErr, context.DeadlineExceeded) {
			code = mux.ResetCodeConnectTimeout
		} else if lastErr != nil && strings.Contains(strings.ToLower(lastErr.Error()), "refused") {
			code = mux.ResetCodeConnectRefused
		}
		msg := "connect failed"
		if lastErr != nil {
			msg = lastErr.Error()
		}
		_ = st.AbortLocal(code, msg)
		return
	}
	defer targetConn.Close()

	if err := ms.SendTunnelOpenAck(st.ID()); err != nil {
		return
	}

	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		buf := make([]byte, 64*1024)
		_, _ = io.CopyBuffer(targetConn, st, buf)
		if tc, ok := targetConn.(*net.TCPConn); ok {
			_ = tc.CloseWrite()
		}
	}()
	go func() {
		defer wg.Done()
		buf := make([]byte, 64*1024)
		_, _ = io.CopyBuffer(st, targetConn, buf)
		_ = st.CloseWrite()
	}()
	wg.Wait()
	_ = st.Close()
}

func resolveTargetIPs(ctx context.Context, host string, family uint8) ([]netip.Addr, error) {
	if addr, err := netip.ParseAddr(host); err == nil {
		if family == mux.FamilyIPv4 && !addr.Is4() && !addr.Is4In6() {
			return nil, errors.New("address family mismatch: want IPv4")
		}
		if family == mux.FamilyIPv6 && !addr.Is6() {
			return nil, errors.New("address family mismatch: want IPv6")
		}
		return []netip.Addr{addr}, nil
	}
	netType := "ip"
	switch family {
	case mux.FamilyIPv4:
		netType = "ip4"
	case mux.FamilyIPv6:
		netType = "ip6"
	}
	resolved, err := net.DefaultResolver.LookupNetIP(ctx, netType, host)
	if err != nil {
		return nil, err
	}
	return resolved, nil
}

type serverGRPCTransport struct {
	r       io.Reader
	w       io.Writer
	flusher http.Flusher
	writeMu sync.Mutex
}

func (t *serverGRPCTransport) ReadFrame(ctx context.Context) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	flag, payload, err := carrier.ReadLPMFrame(t.r, envelope.MinFrameSize+envelope.MaxFramePayloadBytes)
	if err != nil {
		return nil, err
	}
	if flag != carrier.LPMFlagData {
		return nil, io.EOF
	}
	return payload, nil
}

func (t *serverGRPCTransport) WriteFrame(ctx context.Context, wire []byte) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	t.writeMu.Lock()
	defer t.writeMu.Unlock()
	if err := carrier.WriteLPMFrame(t.w, carrier.LPMFlagData, wire); err != nil {
		return err
	}
	t.flusher.Flush()
	return nil
}

func (t *serverGRPCTransport) Close() error { return nil }

// duplexChannel implements the server side of NNEP/5.0 opaque binary pipelined HTTPDuplex
// with a 24-slot BatchSeq reorder window and sequential header unmasking.
type duplexChannel struct {
	w          io.Writer
	flusher    http.Flusher
	rawBinary  bool
	codec      *envelope.SessionCodec
	writeMu    sync.Mutex
	inCh       chan []byte
	pending    []byte
	done       chan struct{}
	closeOnce  sync.Once
	reorderMu  sync.Mutex
	nextSeq    uint64
	reorderBuf map[uint64][]byte
}

func newDuplexChannel(w io.Writer, flusher http.Flusher, rawBinary bool, codec *envelope.SessionCodec) *duplexChannel {
	return &duplexChannel{
		w:          w,
		flusher:    flusher,
		rawBinary:  rawBinary,
		codec:      codec,
		inCh:       make(chan []byte, 512),
		done:       make(chan struct{}),
		reorderBuf: make(map[uint64][]byte),
	}
}

func (c *duplexChannel) pushUplinkBatch(batchSeq uint64, rawFrames []byte) error {
	if len(rawFrames) > 0 && len(rawFrames) < envelope.SessionMinFrameSize {
		return errors.New("truncated 25B session frame in duplex uplink")
	}
	c.reorderMu.Lock()
	defer c.reorderMu.Unlock()

	if batchSeq < c.nextSeq {
		return nil
	}
	if batchSeq >= c.nextSeq+24 {
		return errors.New("duplex reorder window overflow")
	}
	if _, dup := c.reorderBuf[batchSeq]; dup {
		return nil
	}
	c.reorderBuf[batchSeq] = append([]byte(nil), rawFrames...)

	for {
		ready, ok := c.reorderBuf[c.nextSeq]
		if !ok {
			break
		}
		delete(c.reorderBuf, c.nextSeq)
		c.nextSeq++
		if len(ready) == 0 {
			continue
		}
		select {
		case c.inCh <- ready:
		case <-c.done:
			return nil
		}
	}
	return nil
}

func (c *duplexChannel) ReadFrame(ctx context.Context) ([]byte, error) {
	for {
		if len(c.pending) >= envelope.SessionHeaderSize {
			hdr, err := c.codec.PeekRecvHeader(c.pending[:envelope.SessionHeaderSize])
			if err != nil {
				return nil, err
			}
			frameLen := envelope.SessionMinFrameSize + int(hdr.PayloadLen)
			if hdr.PayloadLen > envelope.MaxFramePayloadBytes {
				return nil, envelope.ErrPayloadTooLarge
			}
			if len(c.pending) >= frameLen {
				frame := append([]byte(nil), c.pending[:frameLen]...)
				c.pending = c.pending[frameLen:]
				return frame, nil
			}
		}
		select {
		case batch := <-c.inCh:
			c.pending = append(c.pending, batch...)
		case <-c.done:
			return nil, io.EOF
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}

func (c *duplexChannel) WriteFrame(ctx context.Context, wire []byte) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	select {
	case <-c.done:
		return io.ErrClosedPipe
	default:
	}
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	select {
	case <-c.done:
		return io.ErrClosedPipe
	default:
	}
	if c.rawBinary {
		if _, err := c.w.Write(wire); err != nil {
			return err
		}
	} else {
		var buf bytes.Buffer
		buf.WriteString("data: ")
		buf.WriteString(base64.RawURLEncoding.EncodeToString(wire))
		buf.WriteString("\n\n")
		if _, err := c.w.Write(buf.Bytes()); err != nil {
			return err
		}
	}
	c.flusher.Flush()
	return nil
}

func (c *duplexChannel) Close() error {
	c.close()
	return nil
}

func (c *duplexChannel) close() {
	c.closeOnce.Do(func() {
		close(c.done)
	})
}
