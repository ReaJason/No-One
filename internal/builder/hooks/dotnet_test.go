package hooks

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/net/http2"

	"noone/internal/assets"
	"noone/internal/comm/carrier"
	"noone/internal/comm/envelope"
	"noone/internal/comm/mux"
	"noone/internal/comm/ntlv"
	"noone/internal/comm/traffic"
)

type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) Bytes() []byte {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]byte(nil), b.buf.Bytes()...)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

type dotnetWireCapture struct {
	mu        sync.Mutex
	profile   traffic.TrafficProfile
	keys      envelope.DerivedKeys
	requests  [][]byte
	responses [][]byte
	streams   []*syncBuffer
	headers   []http.Header
}

func dotnetProfileForTest(t *testing.T) traffic.TrafficProfile {
	t.Helper()
	for _, profile := range traffic.BuiltinTrafficProfiles() {
		if profile.ID == "nnep-json-api-v1" {
			return profile
		}
	}
	t.Fatal("JSON traffic profile not found")
	return traffic.TrafficProfile{}
}

func startDotNetWireCapture(t *testing.T, target string, profile traffic.TrafficProfile, keys envelope.DerivedKeys) (string, *dotnetWireCapture) {
	t.Helper()
	capture := &dotnetWireCapture{profile: profile, keys: keys}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var connections sync.WaitGroup
	var sockets sync.Map
	go func() {
		for {
			client, acceptErr := listener.Accept()
			if acceptErr != nil {
				return
			}
			connections.Add(1)
			sockets.Store(client, struct{}{})
			go func() {
				defer connections.Done()
				defer sockets.Delete(client)
				defer client.Close()
				upstreamAddress, parseErr := url.Parse(target)
				if parseErr != nil {
					return
				}
				upstream, dialErr := net.DialTimeout("tcp", upstreamAddress.Host, 5*time.Second)
				if dialErr != nil {
					return
				}
				sockets.Store(upstream, struct{}{})
				defer sockets.Delete(upstream)
				defer upstream.Close()
				reader := bufio.NewReader(client)
				request, readErr := http.ReadRequest(reader)
				if readErr != nil {
					return
				}
				requestBody, readErr := io.ReadAll(request.Body)
				_ = request.Body.Close()
				if readErr != nil {
					return
				}
				var head bytes.Buffer
				_, _ = fmt.Fprintf(&head, "%s %s HTTP/%d.%d\r\n", request.Method, request.URL.RequestURI(), request.ProtoMajor, request.ProtoMinor)
				_ = request.Header.Write(&head)
				_, _ = fmt.Fprintf(&head, "Content-Length: %d\r\n\r\n", len(requestBody))
				rawRequest := append(head.Bytes(), requestBody...)
				request.Host = upstreamAddress.Host
				request.URL.Scheme = upstreamAddress.Scheme
				request.URL.Host = upstreamAddress.Host
				request.RequestURI = ""
				request.Body = io.NopCloser(bytes.NewReader(requestBody))
				request.ContentLength = int64(len(requestBody))
				request.Close = true
				if writeErr := request.Write(upstream); writeErr != nil {
					return
				}
				capture.mu.Lock()
				capture.requests = append(capture.requests, rawRequest)
				capture.mu.Unlock()
				responseReader := bufio.NewReader(upstream)
				response, readErr := http.ReadResponse(responseReader, request)
				if readErr != nil {
					t.Logf("wire capture read response: %v; forwarded request=%q", readErr, head.String())
					return
				}
				responseBody := &syncBuffer{}
				response.Close = true
				response.Header.Set("Connection", "close")
				if strings.HasPrefix(response.Header.Get("Content-Type"), "text/event-stream") {
					capture.mu.Lock()
					capture.streams = append(capture.streams, responseBody)
					capture.headers = append(capture.headers, response.Header.Clone())
					capture.mu.Unlock()
					response.Body = &dotnetTeeReadCloser{reader: response.Body, writer: responseBody}
					if writeErr := response.Write(client); writeErr != nil {
						return
					}
					_ = response.Body.Close()
					return
				}
				body, readErr := io.ReadAll(response.Body)
				_ = response.Body.Close()
				if readErr != nil {
					t.Logf("wire capture read response body: %v", readErr)
					return
				}
				if response.StatusCode != http.StatusOK {
					t.Logf("wire capture response status=%d headers=%v body=%q request=%q", response.StatusCode, response.Header, body, head.String())
				}
				capture.mu.Lock()
				capture.responses = append(capture.responses, body)
				capture.mu.Unlock()
				response.Body = io.NopCloser(bytes.NewReader(body))
				response.ContentLength = int64(len(body))
				if writeErr := response.Write(client); writeErr != nil {
					return
				}
			}()
		}
	}()
	t.Cleanup(func() {
		_ = listener.Close()
		sockets.Range(func(key, _ any) bool {
			_ = key.(net.Conn).Close()
			return true
		})
		connections.Wait()
	})
	return "http://" + listener.Addr().String(), capture
}

type dotnetTeeReadCloser struct {
	reader io.ReadCloser
	writer io.Writer
}

func (r *dotnetTeeReadCloser) Read(p []byte) (int, error) {
	count, err := r.reader.Read(p)
	if count > 0 {
		_, _ = r.writer.Write(p[:count])
	}
	return count, err
}

func (r *dotnetTeeReadCloser) Close() error { return r.reader.Close() }

func assertDotNetDuplexWire(t *testing.T, capture *dotnetWireCapture) {
	t.Helper()
	capture.mu.Lock()
	defer capture.mu.Unlock()
	if len(capture.requests) < 2 {
		t.Fatalf("captured %d requests, want downlink and uplink", len(capture.requests))
	}
	for _, raw := range capture.requests {
		request, err := http.ReadRequest(bufio.NewReader(bytes.NewReader(raw)))
		if err != nil {
			t.Fatal(err)
		}
		for name := range request.Header {
			if strings.HasPrefix(strings.ToLower(name), "x-nnep-") {
				t.Errorf("request contains reserved header %s", name)
			}
		}
		body, err := io.ReadAll(request.Body)
		_ = request.Body.Close()
		if err != nil || !json.Valid(body) {
			t.Fatalf("request is not a JSON TrafficProfile body: %q err=%v", body, err)
		}
		if request.Header.Get("Content-Type") != "application/json" {
			t.Errorf("request Content-Type = %q", request.Header.Get("Content-Type"))
		}
	}
	if len(capture.streams) == 0 {
		t.Fatal("SSE response was not captured")
	}
	stream := capture.streams[0].String()
	for _, header := range capture.headers {
		for name := range header {
			if strings.HasPrefix(strings.ToLower(name), "x-nnep-") {
				t.Errorf("downlink contains reserved response header %s", name)
			}
		}
	}
	if !strings.Contains(stream, `data: {"code":0,"msg":"ok","data":"`) {
		t.Errorf("SSE response does not use configured JSON template: %q", stream)
	}
	if len(capture.responses) == 0 {
		t.Fatal("uplink JSON acknowledgement was not captured")
	}
	ackWire, err := (traffic.HTTPFrameCodec{Profile: capture.profile}).DecodeResponse(traffic.FrameResponse{StatusCode: capture.profile.Response.StatusCode, Headers: http.Header{"Content-Type": {capture.profile.Response.ContentType}}, Body: capture.responses[0]})
	if err != nil {
		t.Fatalf("uplink acknowledgement is not profile encoded: %v", err)
	}
	header, plain, err := envelope.UnpackFrame(capture.keys, ackWire, envelope.UnpackOptions{ExpectResponse: true, NowUnix: uint32(time.Now().Unix())})
	if err != nil || header.Flags != envelope.FlagResponse|envelope.FlagDuplex {
		t.Fatalf("uplink acknowledgement header = %+v err=%v", header, err)
	}
	status, err := ntlv.DecodeMap(plain)
	if err != nil {
		t.Fatal(err)
	}
	if value, _ := ntlv.GetString(status, "status"); value != "ok" {
		t.Errorf("uplink acknowledgement = %v", status)
	}
}

type dotnetMuxHost struct {
	baseURL string
	grpcURL string
	stderr  *syncBuffer
}

func TestDotNetGeneratedBootstrapSourceContract(t *testing.T) {
	soapProfile := hookBuiltinTrafficProfileForTest(t, "nnep-soap-v1")
	rawProfile := traffic.DefaultTrafficProfile()
	generators := []struct {
		profile string
		build   func() *BuildResult
	}{
		{"aspnet-core", func() *BuildResult {
			return GenerateDotNetWithTrafficProfile(strings.Repeat("19", 32), "size-contract", strings.Repeat("01", 12), rawProfile)
		}},
		{"iis-ashx", func() *BuildResult {
			return GenerateDotNetAshxWithTrafficProfile(strings.Repeat("19", 32), "size-contract", strings.Repeat("01", 12), rawProfile)
		}},
		{"iis-aspx", func() *BuildResult {
			return GenerateDotNetAspxWithTrafficProfile(strings.Repeat("19", 32), "size-contract", strings.Repeat("01", 12), rawProfile)
		}},
		{"iis-asmx", func() *BuildResult {
			return GenerateDotNetAsmxWithTrafficProfile(strings.Repeat("19", 32), "size-contract", strings.Repeat("01", 12), soapProfile)
		}},
	}
	for _, generator := range generators {
		t.Run(generator.profile, func(t *testing.T) {
			generated := generator.build()
			t.Logf("generated .NET %s first packet bytes=%d", generator.profile, len(generated.Content))
			if len(generated.Content) > 24576 {
				t.Fatalf("generated first packet bytes=%d, limit=24576", len(generated.Content))
			}
			for _, forbidden := range []string{"ConnectorB64", "class NoOneConnector", "GetConnector()", "private static void ChaCha20QuarterRound(int[] s"} {
				if strings.Contains(generated.Content, forbidden) {
					t.Errorf("generated first packet contains %q", forbidden)
				}
			}
			for _, required := range []string{"StageHead = 56", "RawMax = 262144", "ActiveMax = 4", "PartMax = 64", "Seen = new byte[256][]", "GZipStream", "new byte[24]", "operation = plain[5]", "length = ReadBE(payload, 0)", "businessLength = payload.Length - 4 - length", "businessLength > 72 + 1048576"} {
				if !strings.Contains(generated.Content, required) {
					t.Errorf("generated first packet missing %q", required)
				}
			}
			if generator.profile == "aspnet-core" {
				for _, required := range []string{"RuntimeFlags = 7", "isCollectible:true", "new StreamHost.HostHook()"} {
					if !strings.Contains(generated.Content, required) {
						t.Errorf("ASP.NET Core first packet missing %q", required)
					}
				}
			} else if generator.profile == "iis-ashx" {
				for _, required := range []string{"RuntimeFlags = 4", "Assembly.Load(raw)", "new HostHook()", "\"init\",active"} {
					if !strings.Contains(generated.Content, required) {
						t.Errorf("ASHX first packet missing %q", required)
					}
				}
			} else {
				for _, forbidden := range []string{"HostHook", "StreamHost", "HandleDuplex", "X-NNEP-Upgrade", "X-NNEP-Duplex", "application/grpc+nnep"} {
					if strings.Contains(generated.Content, forbidden) {
						t.Errorf("%s first packet contains stream feature %q", generator.profile, forbidden)
					}
				}
				if generator.profile == "iis-aspx" {
					for _, required := range []string{"RuntimeFlags = 8", "Page_Load"} {
						if !strings.Contains(generated.Content, required) {
							t.Errorf("ASPX first packet missing %q", required)
						}
					}
				}
				if generator.profile == "iis-asmx" {
					for _, required := range []string{"RuntimeFlags = 16", "[WebService", "SoapExtension", "SoapExtensionAttribute", "ProcessCurrentRequest", "CfgReqMethod", "SOAPAction", "http://tempuri.org/Execute", "<Execute xmlns"} {
						if !strings.Contains(generated.Content, required) {
							t.Errorf("ASMX first packet missing %q", required)
						}
					}
				}
			}
		})
	}
}

func dotNetTestConnectorArtifact() ([]byte, error) {
	if path := os.Getenv("NOONE_DOTNET_CORE_DLL"); path != "" {
		return os.ReadFile(path)
	}
	return assets.ConnectorArtifact("dotnet")
}

func dotNetTestStage(t *testing.T, ctx context.Context, cfg carrier.EndpointConfig, hostTrack string) {
	t.Helper()
	muxPath := os.Getenv("NOONE_DOTNET_MUX_DLL")
	bridgePath := os.Getenv("NOONE_DOTNET_BRIDGE_DLL")
	bundle := &assets.StreamExtensionBundle{MuxClass: "NoOneMuxEngine"}
	var err error
	if muxPath == "" {
		bundle, err = assets.StreamExtensionForTrack(hostTrack)
		if err != nil {
			t.Fatal(err)
		}
	} else {
		bundle.MuxPayload, err = os.ReadFile(muxPath)
		if err != nil {
			t.Fatal(err)
		}
	}
	if bridgePath != "" {
		bundle.BridgePayload, err = os.ReadFile(bridgePath)
		if err != nil {
			t.Fatal(err)
		}
		bundle.BridgeClass = "NoOneDotNetCoreStreamBridge"
		if hostTrack == "dotnet_ashx" {
			bundle.BridgeClass = "NoOneAshxStreamBridge"
		}
	}
	muxDigest := sha256.Sum256(bundle.MuxPayload)
	args := map[string]any{
		"op": "transport_stage", "mux_payload": bundle.MuxPayload, "mux_sha256": muxDigest[:],
		"mux_class": bundle.MuxClass,
	}
	if len(bundle.BridgePayload) > 0 {
		bridgeDigest := sha256.Sum256(bundle.BridgePayload)
		args["bridge_payload"] = bundle.BridgePayload
		args["bridge_sha256"] = bridgeDigest[:]
		args["bridge_class"] = bundle.BridgeClass
	}
	dotNetTestUnaryRPC(t, ctx, cfg, envelope.ModeUnaryRPC, args)
}

func dotNetTestUnaryCall(t *testing.T, ctx context.Context, cfg carrier.EndpointConfig, mode uint8, args map[string]any) map[string]any {
	t.Helper()
	unary, err := carrier.NewUnaryHTTPCarrier(cfg)
	if err != nil {
		t.Fatal(err)
	}
	plain, err := ntlv.EncodeMap(args)
	if err != nil {
		t.Fatal(err)
	}
	nonce, err := envelope.MakeStatelessNonce(uint32(time.Now().Unix()))
	if err != nil {
		t.Fatal(err)
	}
	traceID, err := envelope.NewTraceID()
	if err != nil {
		t.Fatal(err)
	}
	wire, err := envelope.PackFrame(cfg.Keys, envelope.Header{Mode: mode, EndpointID: cfg.EndpointID, Nonce: nonce, TraceID: traceID}, plain)
	if err != nil {
		t.Fatal(err)
	}
	response, err := unary.Exchange(ctx, wire)
	if err != nil {
		t.Fatal(err)
	}
	_, plain, err = envelope.UnpackFrame(cfg.Keys, response, envelope.UnpackOptions{ExpectResponse: true, NowUnix: uint32(time.Now().Unix())})
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := ntlv.DecodeMap(plain)
	if err != nil {
		t.Fatal(err)
	}
	return decoded
}

func dotNetTestUnaryRPC(t *testing.T, ctx context.Context, cfg carrier.EndpointConfig, mode uint8, args map[string]any) map[string]any {
	t.Helper()
	decoded := dotNetTestUnaryCall(t, ctx, cfg, mode, args)
	if status, _ := ntlv.GetString(decoded, "status"); status != "ok" {
		t.Fatalf("Unary RPC failed: %v", decoded)
	}
	return decoded
}

type dotnetGRPCTransport struct {
	response *http.Response
	body     *io.PipeWriter
	cancel   context.CancelFunc
	writeMu  sync.Mutex
}

func (t *dotnetGRPCTransport) ReadFrame(ctx context.Context) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	flag, payload, err := carrier.ReadLPMFrame(t.response.Body, envelope.MinFrameSize+envelope.MaxFramePayloadBytes)
	if err != nil {
		return nil, err
	}
	if flag != carrier.LPMFlagData {
		return nil, fmt.Errorf("unexpected gRPC LPM flag %d", flag)
	}
	return payload, nil
}

func (t *dotnetGRPCTransport) WriteFrame(ctx context.Context, wire []byte) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	t.writeMu.Lock()
	defer t.writeMu.Unlock()
	return carrier.WriteLPMFrame(t.body, carrier.LPMFlagData, wire)
}

func (t *dotnetGRPCTransport) Close() error {
	_ = t.body.Close()
	if t.response != nil {
		_ = t.response.Body.Close()
	}
	t.cancel()
	return nil
}

func dialDotNetGRPC(ctx context.Context, cfg carrier.EndpointConfig) (mux.FrameTransport, error) {
	client := &http.Client{Transport: &http2.Transport{
		AllowHTTP: true,
		DialTLSContext: func(ctx context.Context, network, address string, _ *tls.Config) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, network, address)
		},
	}}
	requestCtx, cancel := context.WithCancel(ctx)
	reader, writer := io.Pipe()
	req, err := http.NewRequestWithContext(requestCtx, http.MethodPost, cfg.Endpoint, reader)
	if err != nil {
		cancel()
		return nil, err
	}
	nonce, err := envelope.MakeStatelessNonce(uint32(time.Now().Unix()))
	if err != nil {
		cancel()
		return nil, err
	}
	traceID, err := envelope.NewTraceID()
	if err != nil {
		cancel()
		return nil, err
	}
	plain, err := ntlv.EncodeMap(map[string]any{"ver": 2})
	if err != nil {
		cancel()
		return nil, err
	}
	wire, err := envelope.PackFrame(cfg.Keys, envelope.Header{
		Mode: envelope.ModeHandshake, EndpointID: cfg.EndpointID, Nonce: nonce, TraceID: traceID,
	}, plain)
	if err != nil {
		cancel()
		return nil, err
	}
	req.Header.Set("Content-Type", carrier.ContentTypeGRPC)
	req.Header.Set("TE", "trailers")
	req.Header.Set(carrier.UpgradeAuthHeader, base64.RawURLEncoding.EncodeToString(wire))
	type dialResult struct {
		response *http.Response
		err      error
	}
	resultCh := make(chan dialResult, 1)
	go func() {
		response, requestErr := client.Do(req)
		resultCh <- dialResult{response: response, err: requestErr}
	}()
	select {
	case result := <-resultCh:
		if result.err != nil {
			cancel()
			return nil, result.err
		}
		if result.response.StatusCode != http.StatusOK || result.response.ProtoMajor != 2 {
			cancel()
			_ = result.response.Body.Close()
			return nil, fmt.Errorf("gRPC status=%d protocol=%s", result.response.StatusCode, result.response.Proto)
		}
		return &dotnetGRPCTransport{response: result.response, body: writer, cancel: cancel}, nil
	case <-ctx.Done():
		cancel()
		return nil, ctx.Err()
	}
}

func TestDotNetGeneratedHostMuxIntegration(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping dotnet integration test in -short mode")
	}
	dotnetBin, err := exec.LookPath("dotnet")
	if err != nil {
		t.Skip("dotnet not installed")
	}
	psk := bytes.Repeat([]byte{0x19}, envelope.KeySize)
	siteBaseID, err := envelope.DefaultSiteBaseID(psk)
	if err != nil {
		t.Fatal(err)
	}
	keys, err := envelope.DeriveKeys(psk, siteBaseID)
	if err != nil {
		t.Fatal(err)
	}
	tp := traffic.DefaultTrafficProfile()
	jsonProfile := dotnetProfileForTest(t)
	generated := GenerateDotNetWithTrafficProfile(
		hex.EncodeToString(psk),
		"integration",
		hex.EncodeToString(siteBaseID[:]),
		tp,
	)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	host := startDotNetMuxHost(t, ctx, dotnetBin, generated.Content)
	jsonGenerated := GenerateDotNetWithTrafficProfile(
		hex.EncodeToString(psk), "integration", hex.EncodeToString(siteBaseID[:]), jsonProfile,
	)
	jsonHost := startDotNetMuxHost(t, ctx, dotnetBin, jsonGenerated.Content)

	unary, err := carrier.NewUnaryHTTPCarrier(carrier.EndpointConfig{
		Endpoint:       host.baseURL,
		TLSVerify:      true,
		TrafficProfile: &tp,
		Timeout:        10 * time.Second,
		Keys:           keys,
		EndpointID:     envelope.MakeEndpointID(siteBaseID, [envelope.WorkerSubIDSize]byte{}),
	})
	if err != nil {
		t.Fatal(err)
	}
	nonce, err := envelope.MakeStatelessNonce(uint32(time.Now().Unix()))
	if err != nil {
		t.Fatal(err)
	}
	traceID, err := envelope.NewTraceID()
	if err != nil {
		t.Fatal(err)
	}
	handshakePayload, err := ntlv.EncodeMap(map[string]any{"ver": 2})
	if err != nil {
		t.Fatal(err)
	}
	handshake, err := envelope.PackFrame(keys, envelope.Header{
		Mode:       envelope.ModeHandshake,
		EndpointID: envelope.MakeEndpointID(siteBaseID, [envelope.WorkerSubIDSize]byte{}),
		Nonce:      nonce,
		TraceID:    traceID,
	}, handshakePayload)
	if err != nil {
		t.Fatal(err)
	}
	response, err := unary.Exchange(ctx, handshake)
	if err != nil {
		var transportError *carrier.TransportError
		if errors.As(err, &transportError) && transportError.Err != nil {
			err = transportError.Err
		}
		t.Fatalf("Unary handshake failed: %v (stderr=%s)", err, host.stderr)
	}
	if _, _, err := envelope.UnpackFrame(keys, response, envelope.UnpackOptions{
		ExpectResponse: true,
		NowUnix:        uint32(time.Now().Unix()),
	}); err != nil {
		t.Fatalf("Unary handshake response: %v", err)
	}

	cfg := carrier.EndpointConfig{
		Endpoint: host.baseURL, TLSVerify: true, TrafficProfile: &tp, Timeout: 10 * time.Second,
		Keys: keys, EndpointID: envelope.MakeEndpointID(siteBaseID, [envelope.WorkerSubIDSize]byte{}),
	}
	initial := dotNetTestUnaryRPC(t, ctx, cfg, envelope.ModeHandshake, map[string]any{"ver": 2})
	caps, ok := ntlv.GetMap(initial, "capabilities")
	if !ok {
		t.Fatalf("missing initial capabilities: %v", initial)
	}
	if staged, _ := ntlv.GetBool(caps, "stream_staged"); staged {
		t.Fatalf("initial stream_staged = true")
	}
	if track, _ := ntlv.GetString(caps, "host_track"); track != "dotnet_aspnetcore" {
		t.Fatalf("host_track = %q", track)
	}
	dotNetTestStage(t, ctx, cfg, "dotnet_aspnetcore")
	jsonCfg := cfg
	jsonCfg.Endpoint = jsonHost.baseURL
	jsonCfg.TrafficProfile = &jsonProfile
	dotNetTestStage(t, ctx, jsonCfg, "dotnet_aspnetcore")

	for _, tc := range []struct {
		name string
		dial func(carrier.EndpointConfig) (mux.FrameTransport, error)
	}{
		{
			name: "websocket",
			dial: func(cfg carrier.EndpointConfig) (mux.FrameTransport, error) {
				c, err := carrier.NewWebSocketCarrier(cfg)
				if err != nil {
					return nil, err
				}
				return c.Dial(ctx)
			},
		},
		{
			name: "http_duplex",
			dial: func(cfg carrier.EndpointConfig) (mux.FrameTransport, error) {
				c, err := carrier.NewHTTPDuplexCarrier(cfg)
				if err != nil {
					return nil, err
				}
				return c.Dial(ctx)
			},
		},
		{
			name: "grpc",
			dial: func(cfg carrier.EndpointConfig) (mux.FrameTransport, error) {
				return dialDotNetGRPC(ctx, cfg)
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := carrier.EndpointConfig{
				Endpoint:       host.baseURL,
				TLSVerify:      true,
				TrafficProfile: &tp,
				Timeout:        10 * time.Second,
				Keys:           keys,
				EndpointID:     envelope.MakeEndpointID(siteBaseID, [envelope.WorkerSubIDSize]byte{}),
			}
			var capture *dotnetWireCapture
			if tc.name == "http_duplex" {
				cfg = jsonCfg
				profile := jsonProfile
				proxyEndpoint, wireCapture := startDotNetWireCapture(t, cfg.Endpoint, profile, cfg.Keys)
				cfg.Endpoint = proxyEndpoint
				capture = wireCapture
			}
			if tc.name == "grpc" {
				cfg.Endpoint = host.grpcURL
			}
			transport, err := tc.dial(cfg)
			if err != nil {
				t.Fatalf("dial failed: %v (stderr=%s)", err, host.stderr)
			}
			sess, err := mux.NewSession(transport, mux.Config{
				Role:       mux.RoleClient,
				Keys:       keys,
				EndpointID: cfg.EndpointID,
			})
			if err != nil {
				_ = transport.Close()
				t.Fatal(err)
			}
			defer sess.Close()
			stream, err := sess.OpenStream(ctx, "echo", map[string]any{})
			if err != nil {
				t.Fatalf("open stream failed: %v (stderr=%s)", err, host.stderr)
			}
			payload := bytes.Repeat([]byte("dotnet-generated-mux-"), 8192)
			if _, err := stream.Write(payload); err != nil {
				t.Fatalf("write stream failed: %v (stderr=%s)", err, host.stderr)
			}
			if err := stream.CloseWrite(); err != nil {
				t.Fatalf("close stream failed: %v (stderr=%s)", err, host.stderr)
			}
			got, err := io.ReadAll(stream)
			if err != nil {
				t.Fatalf("read stream failed: %v (stderr=%s)", err, host.stderr)
			}
			if !bytes.Equal(got, payload) {
				t.Fatalf("echo length = %d, want %d", len(got), len(payload))
			}
			if err := sess.Close(); err != nil {
				t.Fatal(err)
			}
			if capture != nil {
				assertDotNetDuplexWire(t, capture)
			}
		})
	}

	invalidRecordClient := &http.Client{Transport: &http2.Transport{
		AllowHTTP: true,
		DialTLSContext: func(ctx context.Context, network, address string, _ *tls.Config) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, network, address)
		},
	}}
	for _, invalidRecord := range [][]byte{{0, 0, 0, 0, 1}, {0, 0}} {
		invalidRecordReq, err := http.NewRequestWithContext(ctx, http.MethodPost, host.grpcURL, bytes.NewReader(invalidRecord))
		if err != nil {
			t.Fatal(err)
		}
		invalidNonce, err := envelope.MakeStatelessNonce(uint32(time.Now().Unix()))
		if err != nil {
			t.Fatal(err)
		}
		invalidUpgradeHandshake, err := envelope.PackFrame(keys, envelope.Header{
			Mode:       envelope.ModeHandshake,
			EndpointID: envelope.MakeEndpointID(siteBaseID, [envelope.WorkerSubIDSize]byte{}),
			Nonce:      invalidNonce,
			TraceID:    traceID,
		}, handshakePayload)
		if err != nil {
			t.Fatal(err)
		}
		invalidRecordReq.Header.Set("Content-Type", carrier.ContentTypeGRPC)
		invalidRecordReq.Header.Set("TE", "trailers")
		invalidRecordReq.Header.Set(carrier.UpgradeAuthHeader, base64.RawURLEncoding.EncodeToString(invalidUpgradeHandshake))
		invalidRecordResp, err := invalidRecordClient.Do(invalidRecordReq)
		if err != nil {
			t.Fatalf("invalid gRPC record %x failed at HTTP/2 transport: %v (stderr=%s)", invalidRecord, err, host.stderr)
		}
		invalidRecordBody, err := io.ReadAll(invalidRecordResp.Body)
		_ = invalidRecordResp.Body.Close()
		if err != nil {
			t.Fatalf("read invalid gRPC record %x response: %v (stderr=%s)", invalidRecord, err, host.stderr)
		}
		if invalidRecordResp.StatusCode != http.StatusOK || invalidRecordResp.ProtoMajor != 2 || len(invalidRecordBody) != 0 {
			t.Fatalf("invalid gRPC record %x response: status=%d protocol=%s body=%x", invalidRecord, invalidRecordResp.StatusCode, invalidRecordResp.Proto, invalidRecordBody)
		}
		if status := invalidRecordResp.Trailer.Get("grpc-status"); status != "3" {
			t.Fatalf("invalid gRPC record %x grpc-status = %q, want 3 (stderr=%s)", invalidRecord, status, host.stderr)
		}
	}
	if bytes.Contains(host.stderr.Bytes(), []byte("InvalidOperationException")) {
		t.Fatalf("invalid gRPC record mutated a started response: %s", host.stderr)
	}

	unknownPlain, err := ntlv.EncodeMap(map[string]any{"op": "duplex_up", "channel": "00000000000000000000000000000000", "frames": []any{}})
	if err != nil {
		t.Fatal(err)
	}
	unknownNonce, err := envelope.MakeStatelessNonce(uint32(time.Now().Unix()))
	if err != nil {
		t.Fatal(err)
	}
	unknownWire, err := envelope.PackFrame(keys, envelope.Header{
		Mode: envelope.ModeUnaryRPC, Flags: envelope.FlagDuplex, EndpointID: jsonCfg.EndpointID, Nonce: unknownNonce, TraceID: traceID,
	}, unknownPlain)
	if err != nil {
		t.Fatal(err)
	}
	unknownRequest, err := (traffic.HTTPFrameCodec{Profile: jsonProfile}).EncodeRequest(unknownWire, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	unknownUplink, err := http.NewRequestWithContext(ctx, unknownRequest.Method, jsonHost.baseURL, bytes.NewReader(unknownRequest.Body))
	if err != nil {
		t.Fatal(err)
	}
	for name, value := range jsonProfile.Request.Headers {
		unknownUplink.Header.Set(name, value)
	}
	for name, value := range unknownRequest.Headers {
		unknownUplink.Header.Set(name, value)
	}
	if unknownRequest.ContentType != "" {
		unknownUplink.Header.Set("Content-Type", unknownRequest.ContentType)
	}
	for name, value := range unknownRequest.Cookies {
		unknownUplink.AddCookie(&http.Cookie{Name: name, Value: value})
	}
	if len(unknownRequest.Query) > 0 {
		query := unknownUplink.URL.Query()
		for name, value := range unknownRequest.Query {
			query.Set(name, value)
		}
		unknownUplink.URL.RawQuery = query.Encode()
	}
	uplinkResp, err := http.DefaultClient.Do(unknownUplink)
	if err != nil {
		t.Fatal(err)
	}
	uplinkBody, err := io.ReadAll(uplinkResp.Body)
	_ = uplinkResp.Body.Close()
	if err != nil {
		t.Fatal(err)
	}
	if uplinkResp.StatusCode != http.StatusForbidden || uplinkResp.Header.Get("X-Downstream") != "" {
		t.Fatalf("unknown in-band uplink must return 403 without reaching downstream: status=%d headers=%v body=%q", uplinkResp.StatusCode, uplinkResp.Header, uplinkBody)
	}
	if len(uplinkBody) >= 72 && uplinkBody[3] == envelope.FlagResponse|envelope.FlagDuplex {
		t.Fatal("unknown in-band uplink returned an encrypted acknowledgement")
	}
}

func TestDotNetGeneratedIisAshxPreservesHTTPDuplex(t *testing.T) {
	generated := GenerateDotNetAshxWithTrafficProfile(
		strings.Repeat("19", envelope.KeySize),
		"integration",
		strings.Repeat("00", envelope.SiteBaseIDSize),
		traffic.DefaultTrafficProfile(),
	)
	if !strings.Contains(generated.Content, "Invoke(active, wire)") {
		t.Fatal("IIS Unary invocation changed")
	}
	for _, action := range []string{`"mux_open"`, `"mux_feed"`, `"mux_close"`, `"X-NNEP-Duplex"`, `(wire[2] & 15) != 1`} {
		if strings.Contains(generated.Content, action) {
			t.Fatalf("IIS generated host contains inline stream feature %s", action)
		}
	}
	for _, action := range []string{`"transport_stage"`, `"transport_unstage"`} {
		if strings.Contains(generated.Content, action) {
			t.Fatalf("IIS host duplicates transport lifecycle %s", action)
		}
	}
	if !strings.Contains(generated.Content, `"handle_duplex"`) || !strings.Contains(generated.Content, "install_ashx_bridge") {
		t.Fatal("IIS generated host omits dynamic duplex bridge mounting slot")
	}
}

func TestDotNetGeneratedIisAshxHTTPDuplexRuntime(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping generated ASHX integration test in -short mode")
	}
	dotnetBin, err := exec.LookPath("dotnet")
	if err != nil {
		t.Skip("dotnet not installed")
	}
	generated := GenerateDotNetAshxWithTrafficProfile(strings.Repeat("00", envelope.KeySize), "integration", strings.Repeat("01", envelope.SiteBaseIDSize), traffic.DefaultTrafficProfile())
	tmpDir := t.TempDir()
	lineEnd := strings.IndexByte(generated.Content, '\n')
	if lineEnd < 0 {
		t.Fatal("generated ASHX has no directive line")
	}
	files := map[string]string{
		"GeneratedAshx.cs": generated.Content[lineEnd+1:],
		"Harness.csproj": `<Project Sdk="Microsoft.NET.Sdk">
<PropertyGroup><OutputType>Exe</OutputType><TargetFramework>net8.0</TargetFramework><ImplicitUsings>disable</ImplicitUsings><Nullable>disable</Nullable><EnableDefaultCompileItems>false</EnableDefaultCompileItems></PropertyGroup>
<ItemGroup><Compile Include="GeneratedAshx.cs" /><Compile Include="HttpAbstractions.cs" /><Compile Include="GeneratedAshxHarness.cs" /><Compile Include="TestWire.cs" /></ItemGroup>
</Project>`,
	}
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(tmpDir, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"HttpAbstractions.cs", "GeneratedAshxHarness.cs", "TestWire.cs"} {
		content, err := os.ReadFile(filepath.Join("..", "..", "..", "tests", "interop", "dotnet", "test", name))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(tmpDir, name), content, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	muxDLL, err := os.ReadFile(filepath.Join("..", "..", "..", "internal", "assets", "dist", "mux", "NoOneMuxEngine.dll"))
	if path := os.Getenv("NOONE_DOTNET_MUX_DLL"); path != "" {
		muxDLL, err = os.ReadFile(path)
	}
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	if output, err := exec.CommandContext(ctx, dotnetBin, "build", "--nologo", filepath.Join(tmpDir, "Harness.csproj")).CombinedOutput(); err != nil {
		t.Fatalf("generated ASHX build failed: %v\n%s", err, output)
	}
	muxPath := filepath.Join(tmpDir, "NoOneMuxEngine.dll")
	if err := os.WriteFile(muxPath, muxDLL, 0o600); err != nil {
		t.Fatal(err)
	}
	connectorPath := filepath.Join(tmpDir, "NoOneConnector.dll")
	connectorDLL, err := assets.ConnectorArtifact("dotnet")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(connectorPath, connectorDLL, 0o600); err != nil {
		t.Fatal(err)
	}
	run := exec.CommandContext(ctx, dotnetBin, filepath.Join(tmpDir, "bin", "Debug", "net8.0", "Harness.dll"), muxPath, connectorPath)
	run.Dir = tmpDir
	run.Env = append(os.Environ(), "NOONE_TEST_CONNECTOR_PATH="+connectorPath)
	if output, err := run.CombinedOutput(); err != nil {
		t.Fatalf("generated ASHX harness failed: %v\n%s", err, output)
	}
}

func startDotNetMuxHost(t *testing.T, ctx context.Context, dotnetBin, source string) *dotnetMuxHost {
	t.Helper()
	tmpDir := t.TempDir()
	project := `<Project Sdk="Microsoft.NET.Sdk.Web">
  <PropertyGroup>
    <TargetFramework>net8.0</TargetFramework>
    <ImplicitUsings>disable</ImplicitUsings>
    <Nullable>disable</Nullable>
  </PropertyGroup>
</Project>
`
	program := `using System;
using System.Linq;
using System.Net;
using Microsoft.AspNetCore.Builder;
using Microsoft.AspNetCore.Hosting;
using Microsoft.AspNetCore.Hosting.Server;
using Microsoft.AspNetCore.Hosting.Server.Features;
using Microsoft.AspNetCore.Http;
using Microsoft.AspNetCore.Server.Kestrel.Core;
using Microsoft.Extensions.DependencyInjection;
using Microsoft.Extensions.Hosting;
using Microsoft.Extensions.Logging;
using NoOne.Management;

var builder = WebApplication.CreateBuilder(args);
builder.Logging.ClearProviders();
builder.Logging.AddConsole(options => options.LogToStandardErrorThreshold = LogLevel.Trace);
builder.WebHost.ConfigureKestrel(options =>
{
    options.Listen(IPAddress.Loopback, 0, endpoint => endpoint.Protocols = HttpProtocols.Http1);
    options.Listen(IPAddress.Loopback, 0, endpoint => endpoint.Protocols = HttpProtocols.Http2);
});
var app = builder.Build();
app.UseWebSockets();
app.UseNoOneManagement();
app.Run(async context =>
{
    context.Response.Headers["X-Downstream"] = "reached";
    await context.Response.WriteAsync("business");
});
await app.StartAsync();
var server = app.Services.GetRequiredService<IServer>();
var addresses = server.Features.Get<IServerAddressesFeature>().Addresses.ToArray();
Console.WriteLine("READY:" + addresses[0]);
Console.WriteLine("GRPC:" + addresses[1]);
Console.Out.Flush();
await app.WaitForShutdownAsync();
`
	for name, content := range map[string]string{
		"Harness.csproj":     project,
		"Program.cs":         program,
		"NoOneMiddleware.cs": source,
	} {
		if err := os.WriteFile(filepath.Join(tmpDir, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	build := exec.CommandContext(ctx, dotnetBin, "build", "--nologo", filepath.Join(tmpDir, "Harness.csproj"))
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("dotnet build failed: %v\n%s", err, output)
	}
	cmd := exec.CommandContext(ctx, dotnetBin, filepath.Join(tmpDir, "bin", "Debug", "net8.0", "Harness.dll"))
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	host := &dotnetMuxHost{stderr: &syncBuffer{}}
	cmd.Stderr = host.stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	var waitOnce sync.Once
	stop := func() {
		waitOnce.Do(func() {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		})
	}
	t.Cleanup(stop)
	reader := bufio.NewReader(stdout)
	line, err := reader.ReadString('\n')
	if err != nil || !strings.HasPrefix(line, "READY:") {
		t.Fatalf("dotnet host did not become ready: line=%q err=%v stderr=%s", line, err, host.stderr)
	}
	host.baseURL = strings.TrimSpace(strings.TrimPrefix(line, "READY:"))
	grpcLine, err := reader.ReadString('\n')
	if err != nil || !strings.HasPrefix(grpcLine, "GRPC:") {
		t.Fatalf("dotnet gRPC endpoint did not become ready: line=%q err=%v stderr=%s", grpcLine, err, host.stderr)
	}
	host.grpcURL = strings.TrimSpace(strings.TrimPrefix(grpcLine, "GRPC:"))
	return host
}
