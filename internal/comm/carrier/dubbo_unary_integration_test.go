package carrier

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"noone/internal/comm/bootstrap"
	"noone/internal/comm/dubbo"
	"noone/internal/comm/envelope"
	"noone/internal/comm/traffic"
)

const (
	dubboTestHeaderLength = 16
	dubboTestMagicHigh    = 0xda
	dubboTestMagicLow     = 0xbb
	dubboTestSerialHess2  = 2
	dubboTestResponseOK   = 20
)

func startDubboCarrierTestServer(
	t *testing.T,
	handler func(dubbo.Request) ([]byte, error),
) string {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen Dubbo test server: %v", err)
	}
	serverErrors := make(chan error, 16)
	acceptDone := make(chan struct{})
	var connectionGroup sync.WaitGroup
	var connectionsMu sync.Mutex
	connections := make(map[net.Conn]struct{})
	go func() {
		defer close(acceptDone)
		for {
			conn, acceptErr := listener.Accept()
			if acceptErr != nil {
				if !errors.Is(acceptErr, net.ErrClosed) {
					serverErrors <- acceptErr
				}
				return
			}
			connectionsMu.Lock()
			connections[conn] = struct{}{}
			connectionsMu.Unlock()
			connectionGroup.Go(func() {
				defer conn.Close()
				defer func() {
					connectionsMu.Lock()
					delete(connections, conn)
					connectionsMu.Unlock()
				}()
				_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
				for {
					requestID, req, serveErr := readDubboCarrierTestRequest(conn)
					if serveErr != nil {
						if !errors.Is(serveErr, io.EOF) && !errors.Is(serveErr, net.ErrClosed) {
							serverErrors <- serveErr
						}
						return
					}
					result, handleErr := handler(req)
					if handleErr != nil {
						serverErrors <- handleErr
						return
					}
					body, encodeErr := dubbo.EncodeResponseBody(result, nil)
					if encodeErr != nil {
						serverErrors <- encodeErr
						return
					}
					if writeErr := writeDubboCarrierTestResponse(conn, requestID, body); writeErr != nil &&
						!errors.Is(writeErr, net.ErrClosed) {
						serverErrors <- writeErr
						return
					}
				}
			})
		}
	}()
	t.Cleanup(func() {
		_ = listener.Close()
		<-acceptDone
		connectionsMu.Lock()
		for conn := range connections {
			_ = conn.Close()
		}
		connectionsMu.Unlock()
		connectionGroup.Wait()
		close(serverErrors)
		for serverErr := range serverErrors {
			t.Errorf("Dubbo test server: %v", serverErr)
		}
	})
	return listener.Addr().String()
}

func readDubboCarrierTestRequest(conn net.Conn) (uint64, dubbo.Request, error) {
	var header [dubboTestHeaderLength]byte
	if _, err := io.ReadFull(conn, header[:]); err != nil {
		return 0, dubbo.Request{}, err
	}
	if header[0] != dubboTestMagicHigh || header[1] != dubboTestMagicLow {
		return 0, dubbo.Request{}, errors.New("invalid Dubbo request magic")
	}
	requestID := binary.BigEndian.Uint64(header[4:12])
	bodyLength := binary.BigEndian.Uint32(header[12:16])
	if bodyLength > dubbo.DefaultMaxBody {
		return 0, dubbo.Request{}, fmt.Errorf("Dubbo request body length %d exceeds limit", bodyLength)
	}
	body := make([]byte, int(bodyLength))
	if _, err := io.ReadFull(conn, body); err != nil {
		return 0, dubbo.Request{}, err
	}
	request, err := dubbo.DecodeRequestBody(body)
	if err != nil {
		return 0, dubbo.Request{}, err
	}
	return requestID, request, nil
}

func writeDubboCarrierTestResponse(conn net.Conn, requestID uint64, body []byte) error {
	frame := make([]byte, dubboTestHeaderLength+len(body))
	frame[0] = dubboTestMagicHigh
	frame[1] = dubboTestMagicLow
	frame[2] = dubboTestSerialHess2
	frame[3] = dubboTestResponseOK
	binary.BigEndian.PutUint64(frame[4:12], requestID)
	binary.BigEndian.PutUint32(frame[12:16], uint32(len(body)))
	copy(frame[dubboTestHeaderLength:], body)
	for len(frame) > 0 {
		written, err := conn.Write(frame)
		if err != nil {
			return err
		}
		frame = frame[written:]
	}
	return nil
}

func packDubboCarrierRequest(t *testing.T, keys envelope.DerivedKeys, plain []byte) []byte {
	t.Helper()
	now := uint32(time.Now().Unix())
	nonce, err := envelope.MakeStatelessNonce(now)
	if err != nil {
		t.Fatalf("MakeStatelessNonce: %v", err)
	}
	traceID, err := envelope.NewTraceID()
	if err != nil {
		t.Fatalf("NewTraceID: %v", err)
	}
	wire, err := envelope.PackFrame(keys, envelope.Header{
		Mode:        envelope.ModeUnaryRPC,
		Flags:       0,
		CipherSuite: envelope.SuiteAES128GCM,
		EndpointID:  envelope.MakeEndpointID(keys.SiteBaseID, [envelope.WorkerSubIDSize]byte{0, 0, 0, 9}),
		Nonce:       nonce,
		TraceID:     traceID,
	}, plain)
	if err != nil {
		t.Fatalf("PackFrame: %v", err)
	}
	return wire
}

func packDubboCarrierResponse(t *testing.T, keys envelope.DerivedKeys, plain []byte) []byte {
	t.Helper()
	now := uint32(time.Now().Unix())
	nonce, err := envelope.MakeStatelessNonce(now)
	if err != nil {
		t.Fatalf("MakeStatelessNonce: %v", err)
	}
	traceID, err := envelope.NewTraceID()
	if err != nil {
		t.Fatalf("NewTraceID: %v", err)
	}
	wire, err := envelope.PackFrame(keys, envelope.Header{
		Mode:        envelope.ModeUnaryRPC,
		Flags:       envelope.FlagResponse,
		CipherSuite: envelope.SuiteAES128GCM,
		EndpointID:  envelope.MakeEndpointID(keys.SiteBaseID, [envelope.WorkerSubIDSize]byte{0, 0, 0, 9}),
		Nonce:       nonce,
		TraceID:     traceID,
	}, plain)
	if err != nil {
		t.Fatalf("PackFrame: %v", err)
	}
	return wire
}

func unpackDubboCarrierResponsePlain(t *testing.T, keys envelope.DerivedKeys, wire []byte) string {
	t.Helper()
	_, plain, err := envelope.UnpackFrame(keys, wire, envelope.UnpackOptions{
		ExpectResponse: true,
		NowUnix:        uint32(time.Now().Unix()),
	})
	if err != nil {
		t.Fatalf("UnpackFrame: %v", err)
	}
	return string(plain)
}

func TestUnaryDubboCarrierExchangeUsesRealTCPBridgeAndMappedHeaders(t *testing.T) {
	keys, endpointID := testCarrierKeys(t)
	requestWire := packDubboCarrierRequest(t, keys, []byte("request-plain"))
	bodySum := sha256.Sum256(requestWire)
	bodyHash := hex.EncodeToString(bodySum[:])
	expectedHeaders := map[string]string{
		http.CanonicalHeaderKey("X-Site-Token"):    "site-" + bodyHash,
		http.CanonicalHeaderKey("X-Profile-Token"): "profile-" + bodyHash,
	}

	address := startDubboCarrierTestServer(t, func(req dubbo.Request) ([]byte, error) {
		if req.Service != dubboBridgeService || req.Method != dubboBridgeMethod {
			return nil, fmt.Errorf("bridge service/method = %s#%s", req.Service, req.Method)
		}
		if req.Attachments["path"] != dubboBridgeService ||
			req.Attachments["interface"] != dubboBridgeService ||
			req.Attachments["version"] != "" {
			return nil, fmt.Errorf("bridge path attachments = %#v", req.Attachments)
		}
		if req.Attachments["group"] != hex.EncodeToString(keys.SiteBaseID[:]) {
			return nil, fmt.Errorf("bridge group = %q", req.Attachments["group"])
		}
		frameBytes, ok := req.Attachments[dubboFrameAttachment].([]byte)
		if !ok {
			return nil, fmt.Errorf("bridge frame attachment type = %T", req.Attachments[dubboFrameAttachment])
		}
		if !bytes.Equal(frameBytes, requestWire) {
			return nil, errors.New("bridge frame attachment mismatch")
		}
		for name, want := range expectedHeaders {
			key := dubboHeaderAttachmentPre + base64.RawURLEncoding.EncodeToString([]byte(name))
			if got := req.Attachments[key]; got != want {
				return nil, fmt.Errorf("attachment %s = %q, want %q", key, got, want)
			}
		}
		return packDubboCarrierResponse(t, keys, []byte("dubbo-bridge-response")), nil
	})

	profile := traffic.DefaultTrafficProfile()
	profile.Hash = ""
	profile.Request.Headers = make(map[string]string)
	profile.Request.Headers["X-Profile-Token"] = "profile-{{body_sha256}}"
	carrier, err := NewUnaryDubboCarrier(EndpointConfig{
		Endpoint:       "dubbo://" + address,
		CustomHeaders:  map[string]string{"X-Site-Token": "site-{{body_sha256}}"},
		TrafficProfile: &profile,
		Keys:           keys,
		EndpointID:     endpointID,
		Timeout:        3 * time.Second,
	})
	if err != nil {
		t.Fatalf("NewUnaryDubboCarrier: %v", err)
	}
	response, err := carrier.Exchange(context.Background(), requestWire)
	if err != nil {
		t.Fatalf("Exchange: %v", err)
	}
	if got := unpackDubboCarrierResponsePlain(t, keys, response); got != "dubbo-bridge-response" {
		t.Fatalf("Exchange response = %q", got)
	}
}

func TestUnaryDubboCarrierRoutesOperationAndUploadPoolsOverRealTCP(t *testing.T) {
	var operationOneHits atomic.Int64
	var operationTwoHits atomic.Int64
	var uploadHits atomic.Int64
	keys, endpointID := testCarrierKeys(t)
	serve := func(counter *atomic.Int64, label string) string {
		return startDubboCarrierTestServer(t, func(req dubbo.Request) ([]byte, error) {
			counter.Add(1)
			return packDubboCarrierResponse(t, keys, []byte(label)), nil
		})
	}
	operationOne := serve(&operationOneHits, "operation-one")
	operationTwo := serve(&operationTwoHits, "operation-two")
	upload := serve(&uploadHits, "upload")

	carrier, err := NewUnaryDubboCarrier(EndpointConfig{
		Endpoint:      "dubbo://" + operationOne,
		OperationURLs: []string{"dubbo://" + operationOne, "dubbo://" + operationTwo},
		UploadURLs:    []string{"dubbo://" + upload},
		RouteStrategy: RouteStrategyRoundRobin,
		Keys:          keys,
		EndpointID:    endpointID,
		Timeout:       3 * time.Second,
	})
	if err != nil {
		t.Fatalf("NewUnaryDubboCarrier: %v", err)
	}
	requestWire := packDubboCarrierRequest(t, keys, []byte("routing"))
	for _, want := range []string{"operation-one", "operation-two"} {
		response, exchangeErr := carrier.Exchange(context.Background(), requestWire)
		if exchangeErr != nil {
			t.Fatalf("operation Exchange error: %v", exchangeErr)
		}
		if got := unpackDubboCarrierResponsePlain(t, keys, response); got != want {
			t.Fatalf("operation Exchange = %q, want %s", got, want)
		}
	}
	uploadResponse, err := carrier.Exchange(WithRequestClass(context.Background(), RequestClassUpload), requestWire)
	if err != nil {
		t.Fatalf("upload Exchange error: %v", err)
	}
	if got := unpackDubboCarrierResponsePlain(t, keys, uploadResponse); got != "upload" {
		t.Fatalf("upload Exchange = %q, want upload", got)
	}
	if operationOneHits.Load() != 1 || operationTwoHits.Load() != 1 || uploadHits.Load() != 1 {
		t.Fatalf("route hits = %d/%d/%d, want 1/1/1",
			operationOneHits.Load(), operationTwoHits.Load(), uploadHits.Load())
	}
}

func TestUnaryDubboCarrierRejectsEmptyOrUnauthenticatedBridgeResponsesAndClassifiesStatuses(t *testing.T) {
	keys, endpointID := testCarrierKeys(t)
	requestWire := packDubboCarrierRequest(t, keys, []byte("empty-response"))

	emptyAddr := startDubboCarrierTestServer(t, func(req dubbo.Request) ([]byte, error) {
		return nil, nil
	})
	emptyCarrier, err := NewUnaryDubboCarrier(EndpointConfig{
		Endpoint:   "dubbo://" + emptyAddr,
		Keys:       keys,
		EndpointID: endpointID,
		Timeout:    3 * time.Second,
	})
	if err != nil {
		t.Fatalf("NewUnaryDubboCarrier(empty): %v", err)
	}
	_, err = emptyCarrier.Exchange(context.Background(), requestWire)
	if te, ok := errors.AsType[*TransportError](err); !ok || te.Code != ErrCodeProtocolError {
		t.Fatalf("empty bridge response error = %#v, want protocol_error", err)
	}
	if code, _ := NormalizeErrorCode(err); code != TransportErrUnauthenticated {
		t.Fatalf("NormalizeErrorCode(empty) = %q, want %q", code, TransportErrUnauthenticated)
	}

	shortAddr := startDubboCarrierTestServer(t, func(req dubbo.Request) ([]byte, error) {
		return []byte("not-a-frame"), nil
	})
	shortCarrier, err := NewUnaryDubboCarrier(EndpointConfig{
		Endpoint:   "dubbo://" + shortAddr,
		Keys:       keys,
		EndpointID: endpointID,
		Timeout:    3 * time.Second,
	})
	if err != nil {
		t.Fatalf("NewUnaryDubboCarrier(short): %v", err)
	}
	_, err = shortCarrier.Exchange(context.Background(), requestWire)
	if te, ok := errors.AsType[*TransportError](err); !ok || te.Code != ErrCodeProtocolError {
		t.Fatalf("short bridge response error = %#v, want protocol_error", err)
	}

	if classified := classifyDubboExchangeError(&dubbo.RemoteError{Status: dubbo.StatusServerTimeout, Message: "timeout"}); func() bool {
		te, ok := errors.AsType[*TransportError](classified)
		return !ok || te.Code != ErrCodeTimeout
	}() {
		t.Fatalf("StatusServerTimeout classified = %#v, want timeout", classified)
	}
	if classified := classifyDubboExchangeError(&dubbo.RemoteError{Status: dubbo.StatusServiceNotFound, Message: "Not found exported service"}); func() bool {
		te, ok := errors.AsType[*TransportError](classified)
		return !ok || te.Code != TransportErrScriptNotDeployed
	}() {
		t.Fatalf("StatusServiceNotFound classified = %#v, want script_not_deployed", classified)
	}
	if classified := classifyDubboExchangeError(&dubbo.RemoteError{Status: dubbo.StatusBadRequest, Message: "ExceedPayloadLimitException: Data length too large"}); func() bool {
		te, ok := errors.AsType[*TransportError](classified)
		return !ok || te.Code != ErrCodePayloadTooLarge
	}() {
		t.Fatalf("ExceedPayloadLimitException classified = %#v, want payload_exceeds_carrier_limit", classified)
	}
	if classified := classifyDubboExchangeError(&dubbo.RemoteError{Status: dubbo.StatusBadResponse, Message: "Data length too large"}); func() bool {
		te, ok := errors.AsType[*TransportError](classified)
		return !ok || te.Code != ErrCodeResponseTooLarge
	}() {
		t.Fatalf("StatusBadResponse payload limit classified = %#v, want response_too_large", classified)
	}

	badProfile := traffic.DefaultTrafficProfile()
	badProfile.Protocol = traffic.ProtocolWS
	badProfile.Hash = ""
	if _, err := NewUnaryDubboCarrier(EndpointConfig{
		Endpoint:       "dubbo://127.0.0.1:20880",
		TrafficProfile: &badProfile,
		Keys:           keys,
		EndpointID:     endpointID,
	}); err == nil {
		t.Fatal("NewUnaryDubboCarrier accepted ws traffic profile")
	}

	queryMatchProfile := traffic.DefaultTrafficProfile()
	queryMatchProfile.Hash = ""
	queryMatchProfile.Request.Match = []traffic.MatchRule{{Location: "query", Name: "k", Op: "exact", Value: "v"}}
	queryMatchProfile.Request.QueryParams = map[string]string{"k": "v"}
	if _, err := NewUnaryDubboCarrier(EndpointConfig{
		Endpoint:       "dubbo://127.0.0.1:20880",
		TrafficProfile: &queryMatchProfile,
		Keys:           keys,
		EndpointID:     endpointID,
	}); err == nil {
		t.Fatal("NewUnaryDubboCarrier accepted non-header query match rule")
	}
}

func TestUnaryDubboCarrierBootstrapsConnectorOverRealTCPAndRetriesBusinessFrame(t *testing.T) {
	keys, endpointID := testCarrierKeys(t)
	requestWire := packDubboCarrierRequest(t, keys, []byte("bootstrap-business-request"))
	var stagedChunks atomic.Int64
	var staged atomic.Bool
	var challengeSent atomic.Bool
	var bootstrapNotifications atomic.Int64
	var stubBootID [8]byte
	for i := range stubBootID {
		stubBootID[i] = byte(0x60 + i)
	}

	address := startDubboCarrierTestServer(t, func(req dubbo.Request) ([]byte, error) {
		frameWire, ok := req.Attachments[dubboFrameAttachment].([]byte)
		if !ok {
			return nil, fmt.Errorf("bridge frame attachment type = %T", req.Attachments[dubboFrameAttachment])
		}
		nowUnix := uint32(time.Now().Unix())
		requestHeader, plain, err := envelope.UnpackFrame(keys, frameWire, envelope.UnpackOptions{
			ExpectResponse: false,
			NowUnix:        nowUnix,
		})
		if err != nil {
			return nil, fmt.Errorf("unpack bridge NNEP frame: %w", err)
		}
		if requestHeader.Flags&envelope.FlagBootstrap != 0 {
			if len(plain) < bootstrap.StageHeadSize ||
				string(plain[:5]) != bootstrap.BootstrapMagic ||
				plain[5] != bootstrap.OpStageChunk {
				return nil, errors.New("bootstrap request did not contain a stage chunk")
			}
			stagedChunks.Add(1)
			index := int(binary.BigEndian.Uint16(plain[16:18]))
			total := int(binary.BigEndian.Uint16(plain[18:20]))
			var ack []byte
			if index == total-1 {
				staged.Store(true)
				ack = []byte{bootstrap.BootstrapMagic[0], bootstrap.BootstrapMagic[1], bootstrap.BootstrapMagic[2],
					bootstrap.BootstrapMagic[3], bootstrap.BootstrapMagic[4], 1, 0, 0}
			} else {
				ack = make([]byte, 8)
				copy(ack[:5], bootstrap.BootstrapMagic)
				binary.BigEndian.PutUint16(ack[6:8], uint16(index+1))
			}
			nonce, nonceErr := envelope.MakeStatelessNonce(nowUnix)
			if nonceErr != nil {
				return nil, nonceErr
			}
			responseHeader := requestHeader
			responseHeader.Flags = bootstrap.FlagStageAck
			responseHeader.Nonce = nonce
			responseWire, packErr := envelope.PackFrame(keys, responseHeader, ack)
			if packErr != nil {
				return nil, packErr
			}
			return responseWire, nil
		}
		if !staged.Load() {
			if challengeSent.Swap(true) {
				return nil, errors.New("business retry arrived before connector stage completed")
			}
			challenge := make([]byte, bootstrap.ChallengeSize)
			copy(challenge[:5], bootstrap.BootstrapMagic)
			challenge[5] = bootstrap.RuntimeJava
			challenge[6] = bootstrap.CapPersistMemory | bootstrap.CapGzipAccepted
			binary.BigEndian.PutUint32(challenge[8:12], envelope.RuntimeFlagJDK8Plus)
			binary.BigEndian.PutUint32(challenge[12:16], bootstrap.MaxRawBytes)
			copy(challenge[16:24], stubBootID[:])
			nonce, nonceErr := envelope.MakeStatelessNonce(nowUnix)
			if nonceErr != nil {
				return nil, nonceErr
			}
			responseHeader := requestHeader
			responseHeader.Flags = bootstrap.FlagChallenge
			responseHeader.Nonce = nonce
			responseWire, packErr := envelope.PackFrame(keys, responseHeader, challenge)
			if packErr != nil {
				return nil, packErr
			}
			return responseWire, nil
		}
		if !challengeSent.Load() {
			return nil, errors.New("business frame bypassed bootstrap challenge")
		}
		nonce, err := envelope.MakeStatelessNonce(nowUnix)
		if err != nil {
			return nil, err
		}
		responseHeader := requestHeader
		responseHeader.Flags = envelope.FlagResponse
		responseHeader.Nonce = nonce
		responseWire, err := envelope.PackFrame(keys, responseHeader, []byte("bootstrap-business-response"))
		return responseWire, err
	})

	carrier, err := NewUnaryDubboCarrier(EndpointConfig{
		Endpoint:   "dubbo://" + address,
		Keys:       keys,
		EndpointID: endpointID,
		Timeout:    10 * time.Second,
		OnBootstrap: func(_ [envelope.EndpointIDSize]byte, gotBootID [8]byte) {
			if gotBootID != stubBootID {
				t.Errorf("OnBootstrap stub boot ID = %x, want %x", gotBootID, stubBootID)
			}
			bootstrapNotifications.Add(1)
		},
	})
	if err != nil {
		t.Fatalf("NewUnaryDubboCarrier: %v", err)
	}
	response, err := carrier.Exchange(context.Background(), requestWire)
	if err != nil {
		t.Fatalf("bootstrap Exchange: %v", err)
	}
	responseHeader, responsePlain, err := envelope.UnpackFrame(keys, response, envelope.UnpackOptions{
		ExpectResponse: true,
		NowUnix:        uint32(time.Now().Unix()),
	})
	if err != nil {
		t.Fatalf("UnpackFrame bootstrap response: %v", err)
	}
	if responseHeader.Flags != envelope.FlagResponse || string(responsePlain) != "bootstrap-business-response" {
		t.Fatalf("bootstrap response = flags %#x plain %q", responseHeader.Flags, responsePlain)
	}
	if stagedChunks.Load() == 0 || !staged.Load() || bootstrapNotifications.Load() != 1 {
		t.Fatalf("bootstrap progress = chunks:%d staged:%v notifications:%d",
			stagedChunks.Load(), staged.Load(), bootstrapNotifications.Load())
	}
}

func TestUnaryDubboEndpointValidationAndSchemeIsolation(t *testing.T) {
	for _, valid := range []string{
		"dubbo://127.0.0.1:20880",
		"DUBBO://localhost:20880/",
		"dubbo://[::1]:20880",
	} {
		parsed, err := parseDubboEndpointURL(valid)
		if err != nil || parsed.Scheme != "dubbo" {
			t.Fatalf("parseDubboEndpointURL(%q) = %v, %v", valid, parsed, err)
		}
	}
	for _, invalid := range []string{
		"http://127.0.0.1:20880",
		"dubbo://:20880",
		"dubbo://127.0.0.1",
		"dubbo://127.0.0.1:0",
		"dubbo://127.0.0.1:65536",
		"dubbo://user:pw@127.0.0.1:20880",
		"dubbo://127.0.0.1:20880/service",
		"dubbo://127.0.0.1:20880?group=a",
		"dubbo://127.0.0.1:20880#fragment",
	} {
		if _, err := parseDubboEndpointURL(invalid); err == nil {
			t.Fatalf("parseDubboEndpointURL(%q) accepted invalid endpoint", invalid)
		}
	}
	if _, err := parseHTTPEndpointURL("dubbo://127.0.0.1:20880"); err == nil {
		t.Fatal("HTTP parser accepted dubbo endpoint")
	}
	if _, err := parseWebSocketEndpointURL("dubbo://127.0.0.1:20880"); err == nil {
		t.Fatal("WebSocket parser accepted dubbo endpoint")
	}
	keys, endpointID := testCarrierKeys(t)
	if _, err := NewUnaryDubboCarrier(EndpointConfig{
		Endpoint:      "dubbo://127.0.0.1:20880",
		OperationURLs: []string{"http://127.0.0.1:8080"},
		Keys:          keys,
		EndpointID:    endpointID,
	}); err == nil {
		t.Fatal("Dubbo carrier accepted a mixed-scheme operation pool")
	}
	if _, err := NewUnaryDubboCarrier(EndpointConfig{
		Endpoint:          "dubbo://127.0.0.1:20880",
		CustomQueryParams: map[string]string{"group": "test"},
		Keys:              keys,
		EndpointID:        endpointID,
	}); err == nil {
		t.Fatal("Dubbo carrier accepted custom query parameters")
	}
	selector, err := NewEndpointRouteSelector(
		"dubbo://127.0.0.1:20880",
		[]string{"dubbo://127.0.0.1:20881", "dubbo://127.0.0.1:20882"},
		[]string{"dubbo://127.0.0.1:20883"},
		RouteStrategyRoundRobin,
	)
	if err != nil {
		t.Fatalf("NewEndpointRouteSelector: %v", err)
	}
	if got := selector.Pick(context.Background()); got != "dubbo://127.0.0.1:20881" ||
		!strings.HasPrefix(selector.Pick(WithRequestClass(context.Background(), RequestClassUpload)), "dubbo://") {
		t.Fatalf("Dubbo selector returned unexpected routes")
	}
}

func TestUnaryDubboCarrierClassifiesNetworkTimeoutAndProtocolFailures(t *testing.T) {
	keys, endpointID := testCarrierKeys(t)
	requestWire := packDubboCarrierRequest(t, keys, []byte("errors"))
	closedListener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	closedAddress := closedListener.Addr().String()
	_ = closedListener.Close()
	networkCarrier, err := NewUnaryDubboCarrier(EndpointConfig{
		Endpoint:   "dubbo://" + closedAddress,
		Keys:       keys,
		EndpointID: endpointID,
		Timeout:    500 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("NewUnaryDubboCarrier(network): %v", err)
	}
	_, err = networkCarrier.Exchange(context.Background(), requestWire)
	if transportErr, ok := errors.AsType[*TransportError](err); !ok || transportErr.Code != ErrCodeNetworkError {
		t.Fatalf("network error = %#v, want network_error", err)
	}

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen timeout server: %v", err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	go func() {
		conn, acceptErr := listener.Accept()
		if acceptErr != nil {
			return
		}
		defer conn.Close()
		_, _, _ = readDubboCarrierTestRequest(conn)
		_, _ = io.Copy(io.Discard, conn)
	}()
	timeoutCarrier, err := NewUnaryDubboCarrier(EndpointConfig{
		Endpoint:   "dubbo://" + listener.Addr().String(),
		Keys:       keys,
		EndpointID: endpointID,
		Timeout:    100 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("NewUnaryDubboCarrier(timeout): %v", err)
	}
	_, err = timeoutCarrier.Exchange(context.Background(), requestWire)
	if transportErr, ok := errors.AsType[*TransportError](err); !ok || transportErr.Code != ErrCodeTimeout {
		t.Fatalf("timeout error = %#v, want timeout", err)
	}

	malformedListener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen malformed server: %v", err)
	}
	t.Cleanup(func() { _ = malformedListener.Close() })
	go func() {
		conn, acceptErr := malformedListener.Accept()
		if acceptErr != nil {
			return
		}
		defer conn.Close()
		_, _, _ = readDubboCarrierTestRequest(conn)
		_, _ = conn.Write(make([]byte, 16))
	}()
	protocolCarrier, err := NewUnaryDubboCarrier(EndpointConfig{
		Endpoint:   "dubbo://" + malformedListener.Addr().String(),
		Keys:       keys,
		EndpointID: endpointID,
		Timeout:    2 * time.Second,
	})
	if err != nil {
		t.Fatalf("NewUnaryDubboCarrier(protocol): %v", err)
	}
	_, err = protocolCarrier.Exchange(context.Background(), requestWire)
	if transportErr, ok := errors.AsType[*TransportError](err); !ok || transportErr.Code != ErrCodeProtocolError {
		t.Fatalf("protocol error = %#v, want protocol_error", err)
	}
}

func TestUnaryDubboCarrierClassifiesFastJSON2HeartbeatAndBadRequestErrors(t *testing.T) {
	const (
		serialFastJSON2 byte   = 23
		flagRequest     byte   = 0x80
		flagTwoWay      byte   = 0x40
		flagEvent       byte   = 0x20
		heartbeatID     uint64 = 0x91c3
	)
	keys, endpointID := testCarrierKeys(t)
	requestWire := packDubboCarrierRequest(t, keys, []byte("fastjson2-errors"))

	serveFastJSON2Error := func(t *testing.T, status byte, errBody []byte, sendHeartbeat bool) string {
		t.Helper()
		listener, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatalf("listen: %v", err)
		}
		serverErrs := make(chan error, 8)
		var wg sync.WaitGroup
		wg.Go(func() {
			for {
				conn, acceptErr := listener.Accept()
				if acceptErr != nil {
					return
				}
				wg.Go(func() {
					defer conn.Close()
					_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
					for {
						requestID, _, readErr := readDubboCarrierTestRequest(conn)
						if readErr != nil {
							return
						}
						if sendHeartbeat {
							hb := make([]byte, dubboTestHeaderLength)
							hb[0] = dubboTestMagicHigh
							hb[1] = dubboTestMagicLow
							hb[2] = flagRequest | flagTwoWay | flagEvent | serialFastJSON2
							binary.BigEndian.PutUint64(hb[4:12], heartbeatID)
							if _, writeErr := conn.Write(hb); writeErr != nil {
								serverErrs <- writeErr
								return
							}
							var hbResp [dubboTestHeaderLength + 1]byte
							if _, readHBErr := io.ReadFull(conn, hbResp[:]); readHBErr != nil {
								serverErrs <- readHBErr
								return
							}
							if hbResp[2] != flagEvent|dubboTestSerialHess2 || hbResp[dubboTestHeaderLength] != 'N' {
								serverErrs <- fmt.Errorf("unexpected heartbeat reply header=%#x body=%#x", hbResp[2], hbResp[dubboTestHeaderLength])
								return
							}
						}
						frame := make([]byte, dubboTestHeaderLength+len(errBody))
						frame[0] = dubboTestMagicHigh
						frame[1] = dubboTestMagicLow
						frame[2] = serialFastJSON2
						frame[3] = status
						binary.BigEndian.PutUint64(frame[4:12], requestID)
						binary.BigEndian.PutUint32(frame[12:16], uint32(len(errBody)))
						copy(frame[dubboTestHeaderLength:], errBody)
						if _, writeErr := conn.Write(frame); writeErr != nil {
							serverErrs <- writeErr
							return
						}
					}
				})
			}
		})
		t.Cleanup(func() {
			_ = listener.Close()
			wg.Wait()
			close(serverErrs)
			for sErr := range serverErrs {
				t.Errorf("fastjson2 test server: %v", sErr)
			}
		})
		return listener.Addr().String()
	}

	notFoundAddr := serveFastJSON2Error(t, dubbo.StatusBadRequest,
		append([]byte{0x00, 0x00, 0x00, 0x32, 0x79, 0x30}, []byte("Service not found: java.util.concurrent.Callable")...), true)
	notFoundCarrier, err := NewUnaryDubboCarrier(EndpointConfig{
		Endpoint:   "dubbo://" + notFoundAddr,
		Keys:       keys,
		EndpointID: endpointID,
		Timeout:    2 * time.Second,
	})
	if err != nil {
		t.Fatalf("NewUnaryDubboCarrier: %v", err)
	}
	t.Cleanup(notFoundCarrier.Close)
	_, err = notFoundCarrier.Exchange(context.Background(), requestWire)
	if te, ok := errors.AsType[*TransportError](err); !ok || te.Code != TransportErrScriptNotDeployed {
		t.Fatalf("fastjson2 StatusBadRequest(40) Service not found = %#v, want %s", err, TransportErrScriptNotDeployed)
	}

	tooLargeAddr := serveFastJSON2Error(t, dubbo.StatusBadRequest,
		append([]byte{0x7a, 0x10}, []byte("ExceedPayloadLimitException: Data length too large")...), false)
	tooLargeCarrier, err := NewUnaryDubboCarrier(EndpointConfig{
		Endpoint:   "dubbo://" + tooLargeAddr,
		Keys:       keys,
		EndpointID: endpointID,
		Timeout:    2 * time.Second,
	})
	if err != nil {
		t.Fatalf("NewUnaryDubboCarrier(tooLarge): %v", err)
	}
	t.Cleanup(tooLargeCarrier.Close)
	_, err = tooLargeCarrier.Exchange(context.Background(), requestWire)
	if te, ok := errors.AsType[*TransportError](err); !ok || te.Code != ErrCodePayloadTooLarge {
		t.Fatalf("fastjson2 ExceedPayloadLimitException = %#v, want %s", err, ErrCodePayloadTooLarge)
	}
}
