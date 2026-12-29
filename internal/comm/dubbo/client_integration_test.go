package dubbo

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	hessian2 "github.com/apache/dubbo-go-hessian2"
)

func serveDubboTCP(
	t *testing.T,
	handle func(net.Conn) error,
) string {
	address, _ := serveCountingDubboTCP(t, handle)
	return address
}

func serveCountingDubboTCP(
	t *testing.T,
	handle func(net.Conn) error,
) (string, *atomic.Int32) {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen for Dubbo test server: %v", err)
	}
	serverErrors := make(chan error, 64)
	acceptDone := make(chan struct{})
	var accepted atomic.Int32
	var connectionGroup sync.WaitGroup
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
			accepted.Add(1)
			connectionGroup.Go(func() {
				defer conn.Close()
				for {
					handleErr := handle(conn)
					if handleErr == nil {
						continue
					}
					if errors.Is(handleErr, io.EOF) ||
						errors.Is(handleErr, net.ErrClosed) {
						return
					}
					serverErrors <- handleErr
					return
				}
			})
		}
	}()
	t.Cleanup(func() {
		_ = listener.Close()
		<-acceptDone
		connectionGroup.Wait()
		close(serverErrors)
		for serverErr := range serverErrors {
			t.Errorf("Dubbo test server: %v", serverErr)
		}
	})
	return listener.Addr().String(), &accepted
}

func writeTestDubboFrame(writer io.Writer, frame []byte) error {
	return writeAll(writer, frame)
}

func testDubboResponseFrame(requestID uint64, status byte, body []byte) []byte {
	frame := make([]byte, HeaderLength+len(body))
	frame[0] = magicHigh
	frame[1] = magicLow
	frame[2] = serialHess2
	frame[3] = status
	binary.BigEndian.PutUint64(frame[4:12], requestID)
	binary.BigEndian.PutUint32(frame[12:16], uint32(len(body)))
	copy(frame[HeaderLength:], body)
	return frame
}

func testNewDubboClient(t *testing.T, timeout time.Duration, maxBody int) *Client {
	t.Helper()
	dialer := &net.Dialer{}
	client, err := NewClient(ClientConfig{
		DialContext:  dialer.DialContext,
		Timeout:      timeout,
		MaxBodyBytes: maxBody,
		IdleTimeout:  time.Second,
	})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	t.Cleanup(func() { _ = client.Close() })
	return client
}

func TestClientCallOverRealTCPRequestResponseHeartbeatAndResponseFilter(t *testing.T) {
	const heartbeatID = uint64(0x51a7)
	address := serveDubboTCP(t, func(conn net.Conn) error {
		flags, status, requestID, body, err := readFrame(conn, DefaultMaxBody)
		if err != nil {
			return err
		}
		if flags&(flagRequest|flagTwoWay) != flagRequest|flagTwoWay || status != 0 || requestID == 0 {
			return errors.New("unexpected request frame header")
		}
		if flags&serialMask != serialHess2 {
			return errors.New("request did not use Hessian2 serialization")
		}
		request, err := DecodeRequestBody(body)
		if err != nil {
			return err
		}
		if request.Service != "com.example.EchoService" ||
			request.Version != "1.0.0" ||
			request.Method != "echo" ||
			request.ParameterDesc != "Ljava/lang/String;" ||
			len(request.Arguments) != 1 ||
			request.Arguments[0] != "hello" ||
			request.Attachments["trace"] != "abc" {
			return errors.New("decoded request fields do not match")
		}

		wrongBody, err := EncodeResponseBody("wrong-response", nil)
		if err != nil {
			return err
		}
		if err := writeTestDubboFrame(conn, testDubboResponseFrame(requestID+1, responseOK, wrongBody)); err != nil {
			return err
		}
		heartbeat := make([]byte, HeaderLength)
		heartbeat[0] = magicHigh
		heartbeat[1] = magicLow
		heartbeat[2] = flagRequest | flagTwoWay | flagEvent | serialHess2
		binary.BigEndian.PutUint64(heartbeat[4:12], heartbeatID)
		if err := writeTestDubboFrame(conn, heartbeat); err != nil {
			return err
		}
		heartbeatFlags, heartbeatStatus, heartbeatResponseID, heartbeatBody, err := readFrame(conn, DefaultMaxBody)
		if err != nil {
			return err
		}
		if heartbeatFlags != flagEvent|serialHess2 ||
			heartbeatFlags&flagRequest != 0 ||
			heartbeatStatus != responseOK ||
			heartbeatResponseID != heartbeatID ||
			len(heartbeatBody) != 1 ||
			heartbeatBody[0] != hessianNull {
			return errors.New("unexpected heartbeat response")
		}
		if decoded, decodeErr := hessian2.NewDecoder(heartbeatBody).Decode(); decodeErr != nil || decoded != nil {
			return errors.New("heartbeat response body did not decode to Hessian2 null")
		}

		responseBody, err := EncodeResponseBody("pong:hello", map[string]string{"server": "dubbo"})
		if err != nil {
			return err
		}
		return writeTestDubboFrame(conn, testDubboResponseFrame(requestID, responseOK, responseBody))
	})

	client := testNewDubboClient(t, 2*time.Second, DefaultMaxBody)
	response, err := client.Call(context.Background(), address, Request{
		Service:       "com.example.EchoService",
		Version:       "1.0.0",
		Method:        "echo",
		ParameterDesc: "Ljava/lang/String;",
		Arguments:     []any{"hello"},
		Attachments:   map[string]any{"trace": "abc"},
	})
	if err != nil {
		t.Fatalf("Call: %v", err)
	}
	if response.Status != responseOK || response.Value != "pong:hello" {
		t.Fatalf("response = %+v", response)
	}
	if got := response.Attachments["server"]; got != "dubbo" {
		t.Fatalf("response attachment server = %v, want dubbo", got)
	}
}

func TestClientCallBridgeRemoteErrorsMalformedValueAndStatusErrors(t *testing.T) {
	address := serveDubboTCP(t, func(conn net.Conn) error {
		_, _, requestID, body, err := readFrame(conn, DefaultMaxBody)
		if err != nil {
			return err
		}
		request, err := DecodeRequestBody(body)
		if err != nil {
			return err
		}
		switch request.Method {
		case "bridge":
			if request.Service != "java.util.concurrent.Callable" ||
				request.Attachments["group"] != "site-group" ||
				request.Attachments["trace"] != "bridge-trace" {
				return errors.New("bridge request metadata mismatch")
			}
			responseBody, encodeErr := EncodeResponseBody([]byte("bridge-ok"), map[string]string{"tag": "value"})
			if encodeErr != nil {
				return encodeErr
			}
			return writeTestDubboFrame(conn, testDubboResponseFrame(requestID, responseOK, responseBody))
		case "status":
			encoder := hessian2.NewEncoder()
			if encodeErr := encoder.Encode("service not found"); encodeErr != nil {
				return encodeErr
			}
			return writeTestDubboFrame(conn, testDubboResponseFrame(requestID, 80, encoder.Buffer()))
		case "exception":
			encoder := hessian2.NewEncoder()
			if encodeErr := encoder.Encode(int32(resultError)); encodeErr != nil {
				return encodeErr
			}
			if encodeErr := encoder.Encode("remote boom"); encodeErr != nil {
				return encodeErr
			}
			return writeTestDubboFrame(conn, testDubboResponseFrame(requestID, responseOK, encoder.Buffer()))
		case "string":
			responseBody, encodeErr := EncodeResponseBody("not-byte-array", nil)
			if encodeErr != nil {
				return encodeErr
			}
			return writeTestDubboFrame(conn, testDubboResponseFrame(requestID, responseOK, responseBody))
		default:
			return errors.New("unexpected request method")
		}
	})

	client := testNewDubboClient(t, 2*time.Second, DefaultMaxBody)
	bridgeResult, err := client.CallBridge(context.Background(), address, "site-group", Request{
		Service:     "java.util.concurrent.Callable",
		Method:      "bridge",
		Attachments: map[string]any{"trace": "bridge-trace"},
	})
	if err != nil || string(bridgeResult) != "bridge-ok" {
		t.Fatalf("CallBridge result = %q, err = %v", bridgeResult, err)
	}

	_, err = client.Call(context.Background(), address, Request{Service: "svc", Method: "status"})
	if remoteErr, ok := errors.AsType[*RemoteError](err); !ok || remoteErr.Status != 80 || remoteErr.Message != "service not found" {
		t.Fatalf("status error = %#v, want RemoteError status 80", err)
	}

	_, err = client.Call(context.Background(), address, Request{Service: "svc", Method: "exception"})
	if remoteErr, ok := errors.AsType[*RemoteError](err); !ok || remoteErr.Status != responseOK || remoteErr.Message != "remote boom" {
		t.Fatalf("remote exception error = %#v, want exception message", err)
	}

	_, err = client.CallBridge(context.Background(), address, "", Request{Service: "svc", Method: "string"})
	if protocolErr, ok := errors.AsType[*ProtocolError](err); !ok || !strings.Contains(protocolErr.Message, "want byte[]") {
		t.Fatalf("non-byte bridge result error = %T %v", err, err)
	}
}

func TestClientRejectsOversizedAndMalformedResponsesOverRealTCP(t *testing.T) {
	address := serveDubboTCP(t, func(conn net.Conn) error {
		_, _, _, body, err := readFrame(conn, DefaultMaxBody)
		if err != nil {
			return err
		}
		request, err := DecodeRequestBody(body)
		if err != nil {
			return err
		}
		switch request.Method {
		case "oversized":
			header := make([]byte, HeaderLength)
			header[0] = magicHigh
			header[1] = magicLow
			header[2] = serialHess2
			header[3] = responseOK
			binary.BigEndian.PutUint32(header[12:16], 65)
			return writeTestDubboFrame(conn, header)
		case "malformed":
			header := make([]byte, HeaderLength)
			header[0] = 0x12
			header[1] = 0x34
			return writeTestDubboFrame(conn, header)
		default:
			return errors.New("unexpected request method")
		}
	})

	client := testNewDubboClient(t, 2*time.Second, 64)
	_, err := client.Call(context.Background(), address, Request{Service: "svc", Method: "oversized"})
	if protocolErr, ok := errors.AsType[*ProtocolError](err); !ok || !strings.Contains(protocolErr.Message, "exceeds limit") {
		t.Fatalf("oversized response error = %T %v", err, err)
	}
	_, err = client.Call(context.Background(), address, Request{Service: "svc", Method: "malformed"})
	if protocolErr, ok := errors.AsType[*ProtocolError](err); !ok || !strings.Contains(protocolErr.Message, "invalid magic") {
		t.Fatalf("malformed response error = %T %v", err, err)
	}
}

func TestClientHonorsDeadlineAndCancellation(t *testing.T) {
	address := serveDubboTCP(t, func(conn net.Conn) error {
		if _, _, _, _, err := readFrame(conn, DefaultMaxBody); err != nil {
			return err
		}
		_, err := io.Copy(io.Discard, conn)
		if err != nil && !errors.Is(err, net.ErrClosed) {
			return err
		}
		return nil
	})

	client := testNewDubboClient(t, 5*time.Second, DefaultMaxBody)
	deadlineCtx, cancelDeadline := context.WithTimeout(context.Background(), 80*time.Millisecond)
	defer cancelDeadline()
	_, err := client.Call(deadlineCtx, address, Request{Service: "svc", Method: "stall"})
	if !errors.Is(err, context.DeadlineExceeded) && !strings.Contains(err.Error(), "timeout") {
		t.Fatalf("deadline error = %T %v", err, err)
	}

	cancelCtx, cancel := context.WithCancel(context.Background())
	result := make(chan error, 1)
	go func() {
		_, callErr := client.Call(cancelCtx, address, Request{Service: "svc", Method: "stall"})
		result <- callErr
	}()
	time.Sleep(40 * time.Millisecond)
	cancel()
	select {
	case err = <-result:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("cancellation error = %T %v", err, err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("canceled Dubbo call did not return")
	}
}

func TestClientReusesConnectionForConcurrentOutOfOrderRequests(t *testing.T) {
	type pendingRequest struct {
		requestID uint64
		method    string
	}
	var requests []pendingRequest
	address, accepted := serveCountingDubboTCP(t, func(conn net.Conn) error {
		_, _, requestID, body, err := readFrame(conn, DefaultMaxBody)
		if err != nil {
			return err
		}
		request, err := DecodeRequestBody(body)
		if err != nil {
			return err
		}
		requests = append(requests, pendingRequest{requestID: requestID, method: request.Method})
		if len(requests) < 3 {
			return nil
		}
		for _, item := range slices.Backward(requests) {
			responseBody, encodeErr := EncodeResponseBody(item.method, nil)
			if encodeErr != nil {
				return encodeErr
			}
			if writeErr := writeTestDubboFrame(
				conn,
				testDubboResponseFrame(item.requestID, responseOK, responseBody),
			); writeErr != nil {
				return writeErr
			}
		}
		requests = requests[:0]
		return nil
	})

	client := testNewDubboClient(t, 2*time.Second, DefaultMaxBody)
	methods := []string{"first", "second", "third"}
	results := make(chan string, len(methods))
	errorsHandled := make(chan error, len(methods))
	var callGroup sync.WaitGroup
	for _, method := range methods {
		callGroup.Go(func() {
			response, err := client.Call(context.Background(), address, Request{
				Service: "svc",
				Method:  method,
			})
			if err != nil {
				errorsHandled <- err
				return
			}
			value, ok := response.Value.(string)
			if !ok {
				errorsHandled <- errors.New("response value is not a string")
				return
			}
			results <- value
		})
	}
	callGroup.Wait()
	close(results)
	close(errorsHandled)
	for err := range errorsHandled {
		t.Fatalf("parallel call: %v", err)
	}
	observed := make(map[string]bool)
	for value := range results {
		observed[value] = true
	}
	for _, method := range methods {
		if !observed[method] {
			t.Fatalf("missing response for %q; observed %v", method, observed)
		}
	}
	if got := accepted.Load(); got != 1 {
		t.Fatalf("accepted connections = %d, want 1", got)
	}
}

func TestClientTimeoutDoesNotCloseSharedConnection(t *testing.T) {
	var writeMu sync.Mutex
	writeFrame := func(conn net.Conn, frame []byte) error {
		writeMu.Lock()
		defer writeMu.Unlock()
		return writeTestDubboFrame(conn, frame)
	}
	address, accepted := serveCountingDubboTCP(t, func(conn net.Conn) error {
		_, _, requestID, body, err := readFrame(conn, DefaultMaxBody)
		if err != nil {
			return err
		}
		request, err := DecodeRequestBody(body)
		if err != nil {
			return err
		}
		if request.Method == "slow" {
			time.AfterFunc(150*time.Millisecond, func() {
				responseBody, encodeErr := EncodeResponseBody("late", nil)
				if encodeErr == nil {
					_ = writeFrame(
						conn,
						testDubboResponseFrame(requestID, responseOK, responseBody),
					)
				}
			})
			return nil
		}
		responseBody, encodeErr := EncodeResponseBody("fast:"+request.Method, nil)
		if encodeErr != nil {
			return encodeErr
		}
		return writeFrame(
			conn,
			testDubboResponseFrame(requestID, responseOK, responseBody),
		)
	})

	client := testNewDubboClient(t, 2*time.Second, DefaultMaxBody)
	slowCtx, cancelSlow := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancelSlow()
	slowErr := make(chan error, 1)
	go func() {
		_, err := client.Call(slowCtx, address, Request{
			Service: "svc",
			Method:  "slow",
		})
		slowErr <- err
	}()

	response, err := client.Call(context.Background(), address, Request{
		Service: "svc",
		Method:  "fast",
	})
	if err != nil || response.Value != "fast:fast" {
		t.Fatalf("fast call response = %#v, err = %v", response, err)
	}
	if err = <-slowErr; !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("slow call error = %v, want deadline exceeded", err)
	}
	response, err = client.Call(context.Background(), address, Request{
		Service: "svc",
		Method:  "after-timeout",
	})
	if err != nil || response.Value != "fast:after-timeout" {
		t.Fatalf("post-timeout call response = %#v, err = %v", response, err)
	}
	if got := accepted.Load(); got != 1 {
		t.Fatalf("accepted connections = %d, want 1", got)
	}
}

func TestClientReconnectsAfterServerDisconnectAndRetiresIdleConnection(t *testing.T) {
	var connectionNumber atomic.Int32
	idleClosed := make(chan struct{}, 1)
	address, accepted := serveCountingDubboTCP(t, func(conn net.Conn) error {
		_, _, requestID, _, err := readFrame(conn, DefaultMaxBody)
		if err != nil {
			return err
		}
		current := connectionNumber.Add(1)
		if current == 1 {
			return io.EOF
		}
		responseBody, encodeErr := EncodeResponseBody("reconnected", nil)
		if encodeErr != nil {
			return encodeErr
		}
		if writeErr := writeTestDubboFrame(
			conn,
			testDubboResponseFrame(requestID, responseOK, responseBody),
		); writeErr != nil {
			return writeErr
		}
		_, _, _, _, readErr := readFrame(conn, DefaultMaxBody)
		if errors.Is(readErr, io.EOF) {
			idleClosed <- struct{}{}
		}
		return readErr
	})

	dialer := &net.Dialer{}
	client, err := NewClient(ClientConfig{
		DialContext:  dialer.DialContext,
		Timeout:      2 * time.Second,
		MaxBodyBytes: DefaultMaxBody,
		IdleTimeout:  80 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	t.Cleanup(func() { _ = client.Close() })

	_, err = client.Call(context.Background(), address, Request{Service: "svc", Method: "drop"})
	if err == nil {
		t.Fatal("call after server disconnect returned nil error")
	}
	response, err := client.Call(context.Background(), address, Request{
		Service: "svc",
		Method:  "after-disconnect",
	})
	if err != nil || response.Value != "reconnected" {
		t.Fatalf("reconnected call response = %#v, err = %v", response, err)
	}
	if got := accepted.Load(); got != 2 {
		t.Fatalf("accepted connections = %d, want 2", got)
	}
	select {
	case <-idleClosed:
	case <-time.After(2 * time.Second):
		t.Fatal("idle Dubbo connection was not closed")
	}
}

func TestEncodeRequestFrameEnforcesBodyLimit(t *testing.T) {
	_, err := EncodeRequestFrame(1, Request{
		Service:   "svc",
		Method:    "large",
		Arguments: []any{strings.Repeat("x", DefaultMaxBody)},
	})
	if !errors.Is(err, ErrRequestBodyTooLarge) {
		t.Fatalf("EncodeRequestFrame error = %v, want ErrRequestBodyTooLarge", err)
	}
}

func TestReadFrameRejectsNonPositiveBodyLimit(t *testing.T) {
	frame := testDubboResponseFrame(1, StatusOK, nil)
	_, _, _, _, err := readFrame(bytes.NewReader(frame), 0)
	if _, ok := errors.AsType[*ProtocolError](err); !ok {
		t.Fatalf("readFrame error = %v, want ProtocolError", err)
	}
}

func TestClientConcurrentCloseIdleConnectionsAndCall(t *testing.T) {
	address := serveDubboTCP(t, func(conn net.Conn) error {
		_, _, requestID, body, err := readFrame(conn, DefaultMaxBody)
		if err != nil {
			return err
		}
		request, err := DecodeRequestBody(body)
		if err != nil {
			return err
		}
		responseBody, encodeErr := EncodeResponseBody("ok:"+request.Method, nil)
		if encodeErr != nil {
			return encodeErr
		}
		return writeTestDubboFrame(conn, testDubboResponseFrame(requestID, responseOK, responseBody))
	})

	client := testNewDubboClient(t, 5*time.Second, DefaultMaxBody)
	stopCloser := make(chan struct{})
	var closerWG sync.WaitGroup
	closerWG.Go(func() {
		for {
			select {
			case <-stopCloser:
				return
			default:
				client.CloseIdleConnections()
				time.Sleep(time.Millisecond)
			}
		}
	})

	const workers = 6
	const iterations = 50
	errs := make(chan error, workers*iterations)
	var wg sync.WaitGroup
	for worker := range workers {
		wg.Go(func() {
			for i := range iterations {
				method := strings.Repeat("m", 1) + string(rune('a'+worker)) + string(rune('0'+i%10))
				resp, err := client.Call(context.Background(), address, Request{
					Service: "svc",
					Method:  method,
				})
				if err != nil {
					errs <- err
					return
				}
				if resp.Value != "ok:"+method {
					errs <- errors.New("unexpected response value")
					return
				}
			}
		})
	}
	wg.Wait()
	close(stopCloser)
	closerWG.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent Call with CloseIdleConnections failed: %v", err)
	}
}

func TestClientAutoRedialsAfterServerClosesIdleConnection(t *testing.T) {
	var connCount atomic.Int32
	firstConnClosed := make(chan struct{}, 1)
	address, accepted := serveCountingDubboTCP(t, func(conn net.Conn) error {
		_, _, requestID, body, err := readFrame(conn, DefaultMaxBody)
		if err != nil {
			return err
		}
		request, err := DecodeRequestBody(body)
		if err != nil {
			return err
		}
		responseBody, encodeErr := EncodeResponseBody("reply:"+request.Method, nil)
		if encodeErr != nil {
			return encodeErr
		}
		if writeErr := writeTestDubboFrame(conn, testDubboResponseFrame(requestID, responseOK, responseBody)); writeErr != nil {
			return writeErr
		}
		if connCount.Add(1) == 1 {
			_ = conn.Close()
			firstConnClosed <- struct{}{}
			return io.EOF
		}
		return nil
	})

	client := testNewDubboClient(t, 2*time.Second, DefaultMaxBody)
	resp, err := client.Call(context.Background(), address, Request{Service: "svc", Method: "first"})
	if err != nil || resp.Value != "reply:first" {
		t.Fatalf("first Call = %#v, err = %v", resp, err)
	}
	<-firstConnClosed

	resp, err = client.Call(context.Background(), address, Request{Service: "svc", Method: "second"})
	if err != nil || resp.Value != "reply:second" {
		t.Fatalf("second Call after server closed idle conn = %#v, err = %v", resp, err)
	}
	if got := accepted.Load(); got != 2 {
		t.Fatalf("accepted connections = %d, want 2", got)
	}

	client.mu.Lock()
	pooled := client.connections[address]
	client.mu.Unlock()
	if pooled == nil {
		t.Fatal("expected pooled connection after second call")
	}
	_ = pooled.conn.Close()

	resp, err = client.Call(context.Background(), address, Request{Service: "svc", Method: "third"})
	if err != nil || resp.Value != "reply:third" {
		t.Fatalf("third Call after broken pooled socket = %#v, err = %v", resp, err)
	}
	if got := accepted.Load(); got != 3 {
		t.Fatalf("accepted connections = %d, want 3", got)
	}
}

func TestClientTransparentlyRedialsWhenPooledConnectionClosesBeforeResponse(t *testing.T) {
	var dropped atomic.Int32
	address, accepted := serveCountingDubboTCP(t, func(conn net.Conn) error {
		_, _, requestID, body, err := readFrame(conn, DefaultMaxBody)
		if err != nil {
			return err
		}
		request, err := DecodeRequestBody(body)
		if err != nil {
			return err
		}
		if request.Method == "second" && dropped.CompareAndSwap(0, 1) {
			return io.EOF
		}
		responseBody, encodeErr := EncodeResponseBody("reply:"+request.Method, nil)
		if encodeErr != nil {
			return encodeErr
		}
		return writeTestDubboFrame(conn, testDubboResponseFrame(requestID, responseOK, responseBody))
	})

	client := testNewDubboClient(t, 2*time.Second, DefaultMaxBody)
	resp, err := client.Call(context.Background(), address, Request{Service: "svc", Method: "first"})
	if err != nil || resp.Value != "reply:first" {
		t.Fatalf("first Call = %#v, err = %v", resp, err)
	}
	resp, err = client.Call(context.Background(), address, Request{Service: "svc", Method: "second"})
	if err != nil || resp.Value != "reply:second" {
		t.Fatalf("redialed Call = %#v, err = %v", resp, err)
	}
	if got := dropped.Load(); got != 1 {
		t.Fatalf("dropped pooled requests = %d, want 1", got)
	}
	if got := accepted.Load(); got != 2 {
		t.Fatalf("accepted connections = %d, want 2", got)
	}
}

func TestClientFastJSON2HeartbeatAndErrorFrameDecoding(t *testing.T) {
	const (
		serialFastJSON2 byte   = 23
		heartbeatID     uint64 = 0x77b1
	)
	address := serveDubboTCP(t, func(conn net.Conn) error {
		_, _, requestID, body, err := readFrame(conn, DefaultMaxBody)
		if err != nil {
			return err
		}
		request, err := DecodeRequestBody(body)
		if err != nil {
			return err
		}
		if request.Method == "not_found" {
			hb := make([]byte, HeaderLength)
			hb[0] = magicHigh
			hb[1] = magicLow
			hb[2] = flagRequest | flagTwoWay | flagEvent | serialFastJSON2
			binary.BigEndian.PutUint64(hb[4:12], heartbeatID)
			if writeErr := writeTestDubboFrame(conn, hb); writeErr != nil {
				return writeErr
			}
			hbFlags, hbStatus, hbRespID, hbBody, readErr := readFrame(conn, DefaultMaxBody)
			if readErr != nil {
				return readErr
			}
			if hbFlags != flagEvent|serialHess2 ||
				hbStatus != responseOK ||
				hbRespID != heartbeatID ||
				len(hbBody) != 1 ||
				hbBody[0] != hessianNull {
				return errors.New("fastjson2 heartbeat reply was not self-consistent hessian2 null")
			}
			rawErr := append([]byte{0x00, 0x00, 0x00, 0x32, 0x79, 0x30}, []byte("Service not found: java.util.concurrent.Callable")...)
			frame := make([]byte, HeaderLength+len(rawErr))
			frame[0] = magicHigh
			frame[1] = magicLow
			frame[2] = serialFastJSON2
			frame[3] = StatusBadRequest
			binary.BigEndian.PutUint64(frame[4:12], requestID)
			binary.BigEndian.PutUint32(frame[12:16], uint32(len(rawErr)))
			copy(frame[HeaderLength:], rawErr)
			return writeTestDubboFrame(conn, frame)
		}
		return errors.New("unexpected method")
	})

	client := testNewDubboClient(t, 2*time.Second, DefaultMaxBody)
	_, err := client.Call(context.Background(), address, Request{
		Service: "java.util.concurrent.Callable",
		Method:  "not_found",
	})
	remoteErr, ok := errors.AsType[*RemoteError](err)
	if !ok {
		t.Fatalf("Call error = %T %v, want *RemoteError", err, err)
	}
	if remoteErr.Status != StatusBadRequest || !strings.Contains(remoteErr.Message, "Service not found") {
		t.Fatalf("RemoteError = status:%d message:%q, want status 40 with Service not found", remoteErr.Status, remoteErr.Message)
	}

	for _, tc := range []struct {
		name string
		body []byte
		want string
	}{
		{name: "json_quoted", body: []byte(`"Not found exported service: java.util.concurrent.Callable"`), want: "Not found exported service"},
		{name: "jsonb_payload_limit", body: append([]byte{0x7a, 0x10}, []byte("ExceedPayloadLimitException: Data length too large: 9000000")...), want: "ExceedPayloadLimitException"},
	} {
		_, decErr := DecodeResponseWithFlags(serialFastJSON2, StatusBadRequest, tc.body)
		if rErr, ok := errors.AsType[*RemoteError](decErr); !ok || !strings.Contains(rErr.Message, tc.want) {
			t.Fatalf("%s: DecodeResponseWithFlags err = %#v, want substring %q", tc.name, decErr, tc.want)
		}
	}
}

func TestClientCallEnforcesMaxBodyBytes(t *testing.T) {
	client := testNewDubboClient(t, 2*time.Second, 64)
	_, err := client.Call(context.Background(), "127.0.0.1:1", Request{
		Service:   "svc",
		Method:    "oversized",
		Arguments: []any{strings.Repeat("a", 128)},
	})
	if _, ok := errors.AsType[*ProtocolError](err); !ok || !errors.Is(err, ErrRequestBodyTooLarge) {
		t.Fatalf("Call error = %T %v, want ProtocolError wrapping ErrRequestBodyTooLarge", err, err)
	}
}

func TestClientSingleflightDialIsolatesShortTimeoutCaller(t *testing.T) {
	serve := func(t *testing.T) (string, *atomic.Int32) {
		t.Helper()
		return serveCountingDubboTCP(t, func(conn net.Conn) error {
			_, _, requestID, body, err := readFrame(conn, DefaultMaxBody)
			if err != nil {
				return err
			}
			request, err := DecodeRequestBody(body)
			if err != nil {
				return err
			}
			responseBody, encodeErr := EncodeResponseBody("ok:"+request.Method, nil)
			if encodeErr != nil {
				return encodeErr
			}
			return writeTestDubboFrame(conn, testDubboResponseFrame(requestID, responseOK, responseBody))
		})
	}

	t.Run("timeout", func(t *testing.T) {
		address, accepted := serve(t)
		dialStarted := make(chan struct{}, 1)
		var dialCount atomic.Int32
		baseDialer := &net.Dialer{}
		client, err := NewClient(ClientConfig{
			DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
				dialCount.Add(1)
				select {
				case dialStarted <- struct{}{}:
				default:
				}
				select {
				case <-time.After(150 * time.Millisecond):
				case <-ctx.Done():
					return nil, ctx.Err()
				}
				return baseDialer.DialContext(ctx, network, addr)
			},
			Timeout:      2 * time.Second,
			MaxBodyBytes: DefaultMaxBody,
			IdleTimeout:  time.Second,
		})
		if err != nil {
			t.Fatalf("NewClient: %v", err)
		}
		t.Cleanup(func() { _ = client.Close() })

		shortCtx, cancelShort := context.WithTimeout(context.Background(), 40*time.Millisecond)
		defer cancelShort()
		shortErrCh := make(chan error, 1)
		go func() {
			_, callErr := client.Call(shortCtx, address, Request{Service: "svc", Method: "short"})
			shortErrCh <- callErr
		}()

		<-dialStarted
		longResp, longErr := client.Call(context.Background(), address, Request{Service: "svc", Method: "long"})
		if longErr != nil || longResp.Value != "ok:long" {
			t.Fatalf("long Call = %#v, err = %v", longResp, longErr)
		}
		if shortErr := <-shortErrCh; !errors.Is(shortErr, context.DeadlineExceeded) {
			t.Fatalf("short Call error = %v, want context.DeadlineExceeded", shortErr)
		}
		if got := dialCount.Load(); got != 1 {
			t.Fatalf("dialCount = %d, want 1", got)
		}
		if got := accepted.Load(); got != 1 {
			t.Fatalf("accepted = %d, want 1", got)
		}
	})

	t.Run("explicit_cancel_and_context_values", func(t *testing.T) {
		type dialContextKey struct{}
		const dialContextValue = "caller-one"

		address, accepted := serve(t)
		dialStarted := make(chan struct{}, 1)
		dialContextValues := make(chan any, 8)
		var dialCount atomic.Int32
		var dialAborted atomic.Int32
		baseDialer := &net.Dialer{}
		client, err := NewClient(ClientConfig{
			DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
				dialCount.Add(1)
				dialContextValues <- ctx.Value(dialContextKey{})
				select {
				case dialStarted <- struct{}{}:
				default:
				}
				select {
				case <-time.After(40 * time.Millisecond):
				case <-ctx.Done():
					dialAborted.Add(1)
					return nil, ctx.Err()
				}
				return baseDialer.DialContext(ctx, network, addr)
			},
			Timeout:      2 * time.Second,
			MaxBodyBytes: DefaultMaxBody,
			IdleTimeout:  time.Second,
		})
		if err != nil {
			t.Fatalf("NewClient: %v", err)
		}
		t.Cleanup(func() { _ = client.Close() })

		cancelCtx, cancel := context.WithCancel(
			context.WithValue(context.Background(), dialContextKey{}, dialContextValue),
		)
		defer cancel()
		canceledErrCh := make(chan error, 1)
		go func() {
			_, callErr := client.Call(cancelCtx, address, Request{Service: "svc", Method: "canceled"})
			canceledErrCh <- callErr
		}()
		<-dialStarted

		type callResult struct {
			response Response
			err      error
		}
		winnerCh := make(chan callResult, 1)
		go func() {
			response, callErr := client.Call(context.Background(), address, Request{Service: "svc", Method: "winner"})
			winnerCh <- callResult{response: response, err: callErr}
		}()
		time.Sleep(5 * time.Millisecond)
		cancel()

		if canceledErr := <-canceledErrCh; !errors.Is(canceledErr, context.Canceled) {
			t.Fatalf("canceled Call error = %v, want context.Canceled", canceledErr)
		}
		winner := <-winnerCh
		if winner.err != nil || winner.response.Value != "ok:winner" {
			t.Fatalf("winner Call = %#v, err = %v", winner.response, winner.err)
		}
		if len(dialContextValues) != 1 {
			t.Fatalf("observed dial context values = %d, want 1", len(dialContextValues))
		}
		if got := <-dialContextValues; got != dialContextValue {
			t.Fatalf("dial context value = %v, want %q", got, dialContextValue)
		}
		if got := dialAborted.Load(); got != 0 {
			t.Fatalf("dial aborted count = %d, want 0", got)
		}
		if got := dialCount.Load(); got != 1 {
			t.Fatalf("dialCount = %d, want 1", got)
		}
		if got := accepted.Load(); got != 1 {
			t.Fatalf("accepted = %d, want 1", got)
		}
	})
}

func TestClientWriteCancellationInterruptsBlockedWriteAndEvictsConnection(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	t.Cleanup(func() { _ = listener.Close() })

	accepted := make(chan net.Conn, 1)
	go func() {
		conn, acceptErr := listener.Accept()
		if acceptErr != nil {
			return
		}
		if tcpConn, ok := conn.(*net.TCPConn); ok {
			_ = tcpConn.SetReadBuffer(4096)
		}
		accepted <- conn
	}()

	rawClientConn, err := net.Dial("tcp", listener.Addr().String())
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	if tcpConn, ok := rawClientConn.(*net.TCPConn); ok {
		_ = tcpConn.SetWriteBuffer(4096)
	}
	serverConn := <-accepted
	t.Cleanup(func() { _ = serverConn.Close() })

	client := testNewDubboClient(t, 5*time.Second, DefaultMaxBody)
	conn := &clientConnection{
		client:       client,
		address:      listener.Addr().String(),
		conn:         rawClientConn,
		pending:      make(map[uint64]chan responseFrame),
		readFinished: make(chan struct{}),
		idleTimeout:  time.Second,
	}
	client.mu.Lock()
	client.connections[conn.address] = conn
	client.mu.Unlock()

	cancelCtx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(80*time.Millisecond, cancel)

	largeFrame := bytes.Repeat([]byte{0x41}, 4*1024*1024)
	start := time.Now()
	writeErr := conn.write(cancelCtx, largeFrame)
	elapsed := time.Since(start)
	if writeErr == nil {
		t.Fatal("expected blocked write to fail on context cancellation")
	}
	if elapsed > 2*time.Second {
		t.Fatalf("blocked write took %v after cancellation, want prompt interruption", elapsed)
	}
	if !conn.closed.Load() {
		t.Fatal("expected connection to be closed and evicted after write error")
	}
	client.mu.Lock()
	_, stillPooled := client.connections[conn.address]
	client.mu.Unlock()
	if stillPooled {
		t.Fatal("expected failed connection to be removed from client pool")
	}
}

func TestClientConnectionTryCloseIdleContract(t *testing.T) {
	address := serveDubboTCP(t, func(conn net.Conn) error {
		_, _, requestID, _, err := readFrame(conn, DefaultMaxBody)
		if err != nil {
			return err
		}
		body, encodeErr := EncodeResponseBody("ok", nil)
		if encodeErr != nil {
			return encodeErr
		}
		return writeTestDubboFrame(conn, testDubboResponseFrame(requestID, responseOK, body))
	})

	client := testNewDubboClient(t, 2*time.Second, DefaultMaxBody)
	if _, err := client.Call(context.Background(), address, Request{Service: "svc", Method: "warmup"}); err != nil {
		t.Fatalf("warmup Call: %v", err)
	}
	client.mu.Lock()
	conn := client.connections[address]
	client.mu.Unlock()
	if conn == nil {
		t.Fatal("expected pooled connection")
	}

	if _, err := conn.register(42); err != nil {
		t.Fatalf("register: %v", err)
	}
	if conn.tryMarkIdleClosing() {
		t.Fatal("tryMarkIdleClosing returned true while pending request was registered")
	}
	conn.remove(42)

	if !conn.tryMarkIdleClosing() {
		t.Fatal("tryMarkIdleClosing returned false for idle connection")
	}
	if !conn.closed.Load() {
		t.Fatal("tryMarkIdleClosing did not mark connection closed")
	}
	client.mu.Lock()
	stillPooled := client.connections[address] == conn
	client.mu.Unlock()
	if !stillPooled {
		t.Fatal("tryMarkIdleClosing removed connection before close")
	}
	conn.close(errors.New("idle"))
	select {
	case <-conn.readFinished:
	case <-time.After(2 * time.Second):
		t.Fatal("connection.close did not close the socket after tryMarkIdleClosing")
	}
	client.mu.Lock()
	_, stillPooled = client.connections[address]
	client.mu.Unlock()
	if stillPooled {
		t.Fatal("connection.close did not remove closed connection from pool")
	}
	if conn.tryMarkIdleClosing() {
		t.Fatal("tryMarkIdleClosing returned true for already closed connection")
	}
}
