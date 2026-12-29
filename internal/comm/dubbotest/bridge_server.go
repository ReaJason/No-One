package dubbotest

import (
	"context"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"noone/internal/comm/dubbo"
	"noone/internal/comm/envelope"
	"noone/internal/comm/handshake"
	"noone/internal/comm/ntlv"
)

const (
	bridgeService = "java.util.concurrent.Callable"
	bridgeMethod  = "call"
	framePrefix   = "__nnep_frame"
)

type Handler func(context.Context, map[string]any) map[string]any

type BridgeServer struct {
	listener    net.Listener
	endpoint    string
	keys        envelope.DerivedKeys
	siteBaseID  [envelope.SiteBaseIDSize]byte
	endpointID  [envelope.EndpointIDSize]byte
	handler     Handler
	replay      *envelope.ReplayCache
	handshakes  atomic.Int64
	requests    atomic.Int64
	serverErrs  chan error
	acceptDone  chan struct{}
	connections sync.WaitGroup
	connsMu     sync.Mutex
	conns       map[net.Conn]struct{}
	closeOnce   sync.Once
}

func NewBridgeServer(t testing.TB, psk []byte, handler Handler) *BridgeServer {
	t.Helper()
	if len(psk) != envelope.KeySize {
		t.Fatalf("dubbotest: PSK length = %d, want %d", len(psk), envelope.KeySize)
	}
	siteBaseID, err := envelope.DefaultSiteBaseID(psk)
	if err != nil {
		t.Fatalf("dubbotest: derive site base ID: %v", err)
	}
	keys, err := envelope.DeriveKeys(psk, siteBaseID)
	if err != nil {
		t.Fatalf("dubbotest: derive keys: %v", err)
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("dubbotest: listen: %v", err)
	}
	if handler == nil {
		handler = defaultHandler
	}
	server := &BridgeServer{
		listener:   listener,
		endpoint:   "dubbo://" + listener.Addr().String(),
		keys:       keys,
		siteBaseID: siteBaseID,
		endpointID: envelope.MakeEndpointID(siteBaseID, [envelope.WorkerSubIDSize]byte{0, 0, 0, 9}),
		handler:    handler,
		replay:     envelope.NewReplayCache(),
		serverErrs: make(chan error, 32),
		acceptDone: make(chan struct{}),
		conns:      make(map[net.Conn]struct{}),
	}
	go server.acceptLoop()
	t.Cleanup(func() { server.close(t) })
	return server
}

func (s *BridgeServer) Endpoint() string {
	return s.endpoint
}

func (s *BridgeServer) HandshakeCount() int64 {
	return s.handshakes.Load()
}

func (s *BridgeServer) RequestCount() int64 {
	return s.requests.Load()
}

func (s *BridgeServer) acceptLoop() {
	defer close(s.acceptDone)
	for {
		conn, err := s.listener.Accept()
		if err != nil {
			if !errors.Is(err, net.ErrClosed) {
				s.reportError(err)
			}
			return
		}
		s.trackConn(conn)
		s.connections.Go(func() {
			s.serveConnection(conn)
		})
	}
}

func (s *BridgeServer) serveConnection(conn net.Conn) {
	defer func() {
		s.untrackConn(conn)
		_ = conn.Close()
	}()
	for {
		_ = conn.SetDeadline(time.Now().Add(15 * time.Second))
		requestID, requestBody, err := readRequestFrame(conn)
		if err != nil {
			if !isExpectedConnClose(err) {
				s.reportError(err)
			}
			return
		}
		s.requests.Add(1)
		responseWire, err := s.handleRequest(conn, requestBody)
		if err != nil {
			s.reportError(err)
			return
		}
		responseBody, err := dubbo.EncodeResponseBody(responseWire, nil)
		if err != nil {
			s.reportError(fmt.Errorf("encode Dubbo response: %w", err))
			return
		}
		if err := writeResponseFrame(conn, requestID, responseBody); err != nil {
			s.reportError(fmt.Errorf("write Dubbo response: %w", err))
			return
		}
	}
}

func (s *BridgeServer) trackConn(conn net.Conn) {
	s.connsMu.Lock()
	s.conns[conn] = struct{}{}
	s.connsMu.Unlock()
}

func (s *BridgeServer) untrackConn(conn net.Conn) {
	s.connsMu.Lock()
	delete(s.conns, conn)
	s.connsMu.Unlock()
}

func isExpectedConnClose(err error) bool {
	if errors.Is(err, io.EOF) || errors.Is(err, net.ErrClosed) {
		return true
	}
	netErr, ok := errors.AsType[net.Error](err)
	return ok && netErr.Timeout()
}

func (s *BridgeServer) handleRequest(_ net.Conn, body []byte) ([]byte, error) {
	request, err := dubbo.DecodeRequestBody(body)
	if err != nil {
		return nil, fmt.Errorf("decode Dubbo request: %w", err)
	}
	if request.Service != bridgeService || request.Method != bridgeMethod {
		return nil, fmt.Errorf("bridge call = %s#%s", request.Service, request.Method)
	}
	if request.Attachments["path"] != bridgeService ||
		request.Attachments["interface"] != bridgeService ||
		request.Attachments["version"] != "" {
		return nil, fmt.Errorf("bridge attachments = %#v", request.Attachments)
	}
	if request.Attachments["group"] != hex.EncodeToString(s.siteBaseID[:]) {
		return nil, fmt.Errorf("bridge group = %q", request.Attachments["group"])
	}
	frame, ok := request.Attachments[framePrefix].([]byte)
	if !ok {
		return nil, errors.New("bridge frame attachment is missing or not binary")
	}
	header, plain, err := envelope.UnpackFrame(s.keys, frame, envelope.UnpackOptions{
		ExpectResponse: false,
		NowUnix:        uint32(time.Now().Unix()),
		ReplayCache:    s.replay,
	})
	if err != nil {
		return nil, fmt.Errorf("unpack bridge frame: %w", err)
	}
	if header.Flags&envelope.FlagGzip != 0 && len(plain) > 0 {
		plain, err = envelope.DecompressGzipLimited(plain, envelope.MaxFramePayloadBytes)
		if err != nil {
			return nil, fmt.Errorf("decompress bridge frame: %w", err)
		}
	}
	responseFlags := envelope.FlagResponse
	switch header.Mode {
	case envelope.ModeHandshake:
		s.handshakes.Add(1)
		if _, err := handshake.DecodeRequest(plain); err != nil {
			return nil, fmt.Errorf("decode handshake request: %w", err)
		}
		plain, err = handshake.EncodeResponse(&handshake.EndpointCapabilities{
			Status:         "ok",
			BootInstanceID: "dubbotest-boot-1",
			Runtime: handshake.RuntimeInfo{
				Language:    "java",
				Version:     "17.0.17",
				WorkerModel: "resident",
			},
			Capabilities: handshake.Capabilities{
				HostTrack: "java_raw_http",
			},
			Limits: handshake.Limits{
				MaxPayloadBytes:  262144,
				MaxCacheBytes:    2097152,
				MaxCachedPlugins: 16,
			},
		})
		if err != nil {
			return nil, fmt.Errorf("encode handshake response: %w", err)
		}
	case envelope.ModeUnaryRPC:
		requestMap, decodeErr := ntlv.DecodeMap(plain)
		if decodeErr != nil {
			return nil, fmt.Errorf("decode NNEP request: %w", decodeErr)
		}
		responseMap := s.handler(context.Background(), requestMap)
		plain, err = ntlv.EncodeMap(responseMap)
		if err != nil {
			return nil, fmt.Errorf("encode NNEP response: %w", err)
		}
		if status, _ := ntlv.GetString(responseMap, "status"); status == "error" {
			responseFlags |= envelope.FlagError
		}
	default:
		return nil, fmt.Errorf("unsupported NNEP mode %d", header.Mode)
	}
	nonce, err := envelope.MakeStatelessNonce(uint32(time.Now().Unix()))
	if err != nil {
		return nil, fmt.Errorf("create response nonce: %w", err)
	}
	responseWire, err := envelope.PackFrame(s.keys, envelope.Header{
		Mode:        header.Mode,
		Flags:       responseFlags,
		CipherSuite: header.CipherSuite,
		EndpointID:  s.endpointID,
		Nonce:       nonce,
		TraceID:     header.TraceID,
	}, plain)
	if err != nil {
		return nil, fmt.Errorf("pack bridge response: %w", err)
	}
	return responseWire, nil
}

func (s *BridgeServer) reportError(err error) {
	select {
	case s.serverErrs <- err:
	default:
	}
}

func (s *BridgeServer) close(t testing.TB) {
	t.Helper()
	s.closeOnce.Do(func() {
		_ = s.listener.Close()
		<-s.acceptDone
		s.closeConnections()
		s.connections.Wait()
		close(s.serverErrs)
		for err := range s.serverErrs {
			t.Errorf("Dubbo test bridge: %v", err)
		}
	})
}

func (s *BridgeServer) closeConnections() {
	s.connsMu.Lock()
	conns := make([]net.Conn, 0, len(s.conns))
	for conn := range s.conns {
		conns = append(conns, conn)
	}
	s.connsMu.Unlock()
	for _, conn := range conns {
		_ = conn.Close()
	}
}

func defaultHandler(_ context.Context, request map[string]any) map[string]any {
	op, _ := ntlv.GetString(request, "op")
	switch op {
	case "api.call":
		method, _ := ntlv.GetString(request, "method")
		return map[string]any{
			"status":           "ok",
			"boot_instance_id": "dubbotest-boot-1",
			"data":             map[string]any{"method": method},
		}
	case "plugin_exec":
		return map[string]any{
			"status":           "ok",
			"boot_instance_id": "dubbotest-boot-1",
			"runtime":          "java/17.0.17",
			"plugin_id":        "diag.sys_info",
			"plugin_ver":       "2.0.0",
			"data":             map[string]any{},
		}
	default:
		return map[string]any{
			"status":           "ok",
			"boot_instance_id": "dubbotest-boot-1",
		}
	}
}

func readRequestFrame(conn net.Conn) (uint64, []byte, error) {
	var header [dubbo.HeaderLength]byte
	if _, err := io.ReadFull(conn, header[:]); err != nil {
		return 0, nil, err
	}
	if header[0] != 0xda || header[1] != 0xbb {
		return 0, nil, errors.New("invalid Dubbo request magic")
	}
	requestID := binary.BigEndian.Uint64(header[4:12])
	bodyLength := binary.BigEndian.Uint32(header[12:16])
	if bodyLength > dubbo.DefaultMaxBody {
		return 0, nil, fmt.Errorf("dubbo request body length %d exceeds limit", bodyLength)
	}
	body := make([]byte, int(bodyLength))
	if _, err := io.ReadFull(conn, body); err != nil {
		return 0, nil, err
	}
	return requestID, body, nil
}

func writeResponseFrame(conn net.Conn, requestID uint64, body []byte) error {
	frame := make([]byte, dubbo.HeaderLength+len(body))
	frame[0] = 0xda
	frame[1] = 0xbb
	frame[2] = 2
	frame[3] = 20
	binary.BigEndian.PutUint64(frame[4:12], requestID)
	binary.BigEndian.PutUint32(frame[12:16], uint32(len(body)))
	copy(frame[dubbo.HeaderLength:], body)
	for len(frame) > 0 {
		written, err := conn.Write(frame)
		if err != nil {
			return err
		}
		frame = frame[written:]
	}
	return nil
}
