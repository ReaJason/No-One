package carrier

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"

	"noone/internal/comm/envelope"
	"noone/internal/comm/handshake"
	"noone/internal/comm/mux"
	"noone/internal/comm/netdial"
	"noone/internal/comm/relay"
	"noone/internal/comm/tlsfp"
)

const (
	wsMaxReadMessageBytes  = 4 * 1024 * 1024
	wsCoalesceMaxBytes     = 256 * 1024
	wsCoalesceBulkMinBytes = 32 * 1024
	wsCoalesceWaitWindow   = 200 * time.Microsecond
	wsWriteQueueDepth      = 256
)

type WebSocketCarrier struct {
	cfg           EndpointConfig
	routes        *EndpointRouteSelector
	stack         *netdial.EndpointStack
	ownsStack     bool
	customHeaders map[string]string
	customQuery   map[string]string
	relayRuntime  *relay.Runtime
}

func NewWebSocketCarrier(cfg EndpointConfig) (*WebSocketCarrier, error) {
	if _, err := parseWebSocketEndpointURL(cfg.Endpoint); err != nil {
		return nil, err
	}
	headers, err := ValidateCustomHeaders(cfg.CustomHeaders)
	if err != nil {
		return nil, err
	}
	query, err := ValidateCustomQueryParams(cfg.CustomQueryParams)
	if err != nil {
		return nil, err
	}
	routes, err := NewEndpointRouteSelector(cfg.Endpoint, cfg.OperationURLs, cfg.UploadURLs, cfg.RouteStrategy)
	if err != nil {
		return nil, err
	}
	stack, owned, err := resolveEndpointStack(cfg)
	if err != nil {
		return nil, err
	}
	relayRuntime, err := buildRelayRuntime(cfg, stack, headers, query, false)
	if err != nil {
		if owned {
			stack.Close()
		}
		return nil, err
	}
	return &WebSocketCarrier{
		cfg:           cfg,
		routes:        routes,
		stack:         stack,
		ownsStack:     owned,
		customHeaders: headers,
		customQuery:   query,
		relayRuntime:  relayRuntime,
	}, nil
}

func (c *WebSocketCarrier) Mode() handshake.TransportMode {
	return handshake.TransportWebSocket
}

func (c *WebSocketCarrier) MaxFrameBytes() int {
	return envelope.MaxFramePayloadBytes
}

func (c *WebSocketCarrier) dialRaw(ctx context.Context) (mux.FrameTransport, error) {
	return c.dialRawWithSuite(ctx, primaryCipherSuite(c.cfg.PreferredSuites))
}

const maxLBWebSocketDialAttempts = 6

func (c *WebSocketCarrier) isLoadBalancerDialMiss(statusCode int) bool {
	if statusCode == http.StatusOK || statusCode == http.StatusNotFound {
		return true
	}
	if c.cfg.TrafficProfile != nil {
		fb := c.cfg.TrafficProfile.Normalized().Response.FallbackStatus
		if fb > 0 && statusCode == fb && fb != http.StatusBadRequest && fb != http.StatusForbidden && fb != http.StatusUnauthorized {
			return true
		}
	}
	return false
}

func (c *WebSocketCarrier) dialRawWithSuite(ctx context.Context, suite envelope.CipherSuite) (mux.FrameTransport, error) {
	if !envelope.ValidCipherSuite(suite) {
		suite = primaryCipherSuite(c.cfg.PreferredSuites)
	}
	client := c.stack.HTTPClient(false)

	var lastErr error
	for attempt := range maxLBWebSocketDialAttempts {
		rawTarget := c.routes.Pick(ctx)
		u, err := parseWebSocketEndpointURL(rawTarget)
		if err != nil {
			return nil, err
		}
		relayTarget := httpURLForRelayTarget(rawTarget)

		conn, statusCode, dialErr := c.dialWebSocketAttempt(ctx, client, u, relayTarget, suite)
		if dialErr == nil {
			var onClose func()
			if c.ownsStack {
				onClose = c.stack.CloseIdleConnections
			}
			return newWebSocketFrameTransport(conn, "session closed", onClose), nil
		}
		if _, isRelayErr := errors.AsType[*relay.RelayError](dialErr); isRelayErr {
			return nil, dialErr
		}
		if statusCode != 0 && statusCode != http.StatusSwitchingProtocols {
			lastErr = &TransportError{
				Code:       ErrCodeUpgradeRejected,
				HTTPStatus: statusCode,
				Message:    fmt.Sprintf("websocket upgrade rejected with HTTP %d", statusCode),
				Err:        dialErr,
			}
			if ctx.Err() == nil && c.isLoadBalancerDialMiss(statusCode) && attempt+1 < maxLBWebSocketDialAttempts {
				continue
			}
			return nil, lastErr
		}
		return nil, classifyNetError(dialErr)
	}
	return nil, lastErr
}

func (c *WebSocketCarrier) dialWebSocketAttempt(
	ctx context.Context,
	client *http.Client,
	baseURL *url.URL,
	relayTarget string,
	suite envelope.CipherSuite,
) (*websocket.Conn, int, error) {
	if c.relayRuntime == nil {
		u := *baseURL
		authVal, err := buildUpgradeAuthValue(c.cfg.Keys, c.cfg.EndpointID, suite, time.Now())
		if err != nil {
			return nil, 0, err
		}
		q := u.Query()
		hdrs := http.Header{}
		applyProfileGateHeadersAndQuery(hdrs, q, c.cfg)
		applyStickyCookiesToHeader(hdrs, &u, c.stack)
		hdrs.Set(UpgradeAuthHeader, authVal)
		u.RawQuery = q.Encode()
		tlsfp.EnsureRequestUserAgent(hdrs, c.stack.UAFamily())
		conn, resp, err := websocket.Dial(ctx, u.String(), &websocket.DialOptions{
			HTTPClient: client,
			HTTPHeader: hdrs,
		})
		statusCode := 0
		if resp != nil {
			statusCode = resp.StatusCode
			if c.stack != nil && c.stack.StickyCookies() != nil {
				c.stack.StickyCookies().ObserveResponse(&u, resp)
			}
			if resp.Body != nil {
				_ = resp.Body.Close()
			}
		}
		return conn, statusCode, err
	}

	for relayAttempt := 0; ; relayAttempt++ {
		lease, err := c.relayRuntime.Acquire(ctx)
		if err != nil {
			return nil, 0, err
		}
		conn, statusCode, dialErr, afterErr := c.dialWebSocketOnceWithRelay(ctx, client, baseURL, relayTarget, suite, relayAttempt)
		lease.Release()
		if dialErr == nil && afterErr == nil {
			return conn, statusCode, nil
		}
		if dialErr == nil && conn != nil {
			_ = conn.CloseNow()
		}
		if statusCode != 0 && statusCode != http.StatusSwitchingProtocols {
			if retry, backoff := c.relayRuntime.ShouldRetry(relayAttempt, statusCode, nil); retry {
				c.relayRuntime.ResetSession()
				if sErr := sleepWithContext(ctx, backoff); sErr != nil {
					return nil, statusCode, sErr
				}
				continue
			}
		}
		if dialErr != nil {
			return nil, statusCode, dialErr
		}
		return nil, statusCode, afterErr
	}
}

func (c *WebSocketCarrier) dialWebSocketOnceWithRelay(
	ctx context.Context,
	client *http.Client,
	baseURL *url.URL,
	relayTarget string,
	suite envelope.CipherSuite,
	relayAttempt int,
) (*websocket.Conn, int, error, error) {
	reqCtx := relay.RequestContext{
		TargetURL:   relayTarget,
		Method:      http.MethodGet,
		SiteHeaders: c.customHeaders,
		SiteQuery:   c.customQuery,
		Attempt:     relayAttempt,
	}
	prepared, err := c.relayRuntime.BeforeRequest(ctx, reqCtx)
	if err != nil {
		return nil, 0, err, nil
	}
	mutation, err := c.relayRuntime.FinalizeRequest(ctx, reqCtx, prepared)
	if err != nil {
		return nil, 0, err, nil
	}
	authVal, err := buildUpgradeAuthValue(c.cfg.Keys, c.cfg.EndpointID, suite, time.Now())
	if err != nil {
		return nil, 0, err, nil
	}
	u := *baseURL
	q := u.Query()
	hdrs := http.Header{}
	applyProfileGateHeadersAndQuery(hdrs, q, c.cfg)
	applyStickyCookiesToHeader(hdrs, &u, c.stack)
	applyRelayMutationToHeadersAndQuery(hdrs, q, mutation)
	hdrs.Set(UpgradeAuthHeader, authVal)
	u.RawQuery = q.Encode()
	tlsfp.EnsureRequestUserAgent(hdrs, c.stack.UAFamily())

	conn, resp, err := websocket.Dial(ctx, u.String(), &websocket.DialOptions{
		HTTPClient: client,
		HTTPHeader: hdrs,
	})
	statusCode := 0
	var afterErr error
	if resp != nil {
		statusCode = resp.StatusCode
		if c.stack != nil && c.stack.StickyCookies() != nil {
			c.stack.StickyCookies().ObserveResponse(&u, resp)
		}
		afterErr = c.relayRuntime.AfterResponse(ctx, relay.ResponseContext{
			TargetURL:  relayTarget,
			StatusCode: resp.StatusCode,
			Headers:    resp.Header,
			Cookies:    resp.Cookies(),
		})
		if resp.Body != nil {
			_ = resp.Body.Close()
		}
	}
	return conn, statusCode, err, afterErr
}

func (c *WebSocketCarrier) Dial(ctx context.Context) (*DialedStream, error) {
	tr, err := c.dialRaw(ctx)
	if err != nil {
		return nil, err
	}

	now := time.Now()
	openWire, clientSalt, traceID, err := buildSessionOpenFrame(c.cfg.Keys, c.cfg.EndpointID, c.cfg.PreferredSuites, c.cfg.LocalMuxHello, c.cfg.PolicyPayload, now)
	if err != nil {
		_ = tr.Close()
		return nil, err
	}
	if err := tr.WriteFrame(ctx, openWire); err != nil {
		_ = tr.Close()
		return nil, classifyNetError(err)
	}

	respWire, err := tr.ReadFrame(ctx)
	if err != nil {
		_ = tr.Close()
		return nil, classifyNetError(err)
	}
	res, err := completeSessionOpenResponse(c.cfg.Keys, respWire, clientSalt, traceID, c.cfg.PreferredSuites, time.Now())
	if err != nil {
		_ = tr.Close()
		return nil, err
	}

	if binder, ok := tr.(mux.SessionCodecBinder); ok {
		binder.BindSessionCodec(res.codec)
	}
	return &DialedStream{
		Transport:      tr,
		Codec:          res.codec,
		Suite:          res.suite,
		EndpointID:     res.endpointID,
		PeerMuxHello:   res.peerHello,
		PolicyEpoch:    res.policyEpoch,
		HasPolicyEpoch: res.hasPolicyEpoch,
	}, nil
}

// NewWebSocketFrameTransport wraps a coder/websocket connection as a mux.FrameTransport
// supporting multi-frame coalescing and zero-copy Slab reads/writes in NNEP/5.0.
func NewWebSocketFrameTransport(conn *websocket.Conn, closeReason string) mux.FrameTransport {
	return newWebSocketFrameTransport(conn, closeReason, nil)
}

func newWebSocketFrameTransport(conn *websocket.Conn, closeReason string, onClose func()) mux.FrameTransport {
	_ = closeReason
	conn.SetReadLimit(wsMaxReadMessageBytes)
	return &wsFrameTransport{
		conn:    conn,
		onClose: onClose,
		writeCh: make(chan wsWriteItem, wsWriteQueueDepth),
		doneCh:  make(chan struct{}),
	}
}

type wsWriteItem struct {
	slab  *envelope.Slab
	wire  []byte
	errCh chan error
}

func (item *wsWriteItem) notify(err error) {
	if item.errCh != nil {
		item.errCh <- err
	}
}

type wsFrameTransport struct {
	conn    *websocket.Conn
	onClose func()

	codec     atomic.Pointer[envelope.SessionCodec]
	curReader io.Reader
	coalesce  atomic.Bool

	readCancelMu   sync.Mutex
	readCtxDone    <-chan struct{}
	readCancelStop func() bool
	readClosed     bool

	writerOnce sync.Once
	writeCh    chan wsWriteItem
	doneCh     chan struct{}
	closeOnce  sync.Once
	wg         sync.WaitGroup
}

func (t *wsFrameTransport) BindSessionCodec(codec *envelope.SessionCodec) {
	t.codec.Store(codec)
}

func (t *wsFrameTransport) SetCoalesceFrames(enabled bool) {
	t.coalesce.Store(enabled)
}

func (t *wsFrameTransport) ReadFrame(ctx context.Context) ([]byte, error) {
	if t.curReader != nil {
		slab, wire, err := t.ReadFrameSlab(ctx)
		if err != nil {
			return nil, err
		}
		cp := append([]byte(nil), wire...)
		slab.Release()
		return cp, nil
	}
	msgType, data, err := t.conn.Read(ctx)
	if err != nil {
		return nil, err
	}
	if msgType != websocket.MessageBinary {
		return nil, &TransportError{Code: ErrCodeProtocolError, Message: "expected binary websocket frame"}
	}
	return data, nil
}

func (t *wsFrameTransport) bindReadCancel(ctx context.Context) error {
	done := ctx.Done()
	t.readCancelMu.Lock()
	defer t.readCancelMu.Unlock()
	if t.readClosed {
		return io.ErrClosedPipe
	}
	if t.readCtxDone == done {
		return nil
	}
	if t.readCancelStop != nil {
		t.readCancelStop()
		t.readCancelStop = nil
	}
	t.readCtxDone = done
	if done != nil {
		t.readCancelStop = context.AfterFunc(ctx, func() {
			_ = t.conn.CloseNow()
		})
	}
	return nil
}

func (t *wsFrameTransport) clearReadCancel() {
	t.readCancelMu.Lock()
	stop := t.readCancelStop
	t.readCancelStop = nil
	t.readCtxDone = nil
	t.readCancelMu.Unlock()
	if stop != nil {
		stop()
	}
}

func (t *wsFrameTransport) ReadFrameSlab(ctx context.Context) (*envelope.Slab, []byte, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	_, hasDeadline := ctx.Deadline()
	if hasDeadline {
		t.clearReadCancel()
	} else if err := t.bindReadCancel(ctx); err != nil {
		return nil, nil, err
	}
	var hdrBuf [envelope.SessionHeaderSize]byte
	for {
		if t.curReader == nil {
			if err := ctx.Err(); err != nil {
				return nil, nil, err
			}
			readCtx := context.Background()
			if hasDeadline {
				readCtx = ctx
			}
			msgType, r, err := t.conn.Reader(readCtx)
			if err != nil {
				if ctxErr := ctx.Err(); ctxErr != nil {
					return nil, nil, ctxErr
				}
				return nil, nil, err
			}
			if msgType != websocket.MessageBinary {
				return nil, nil, &TransportError{Code: ErrCodeProtocolError, Message: "expected binary websocket frame"}
			}
			t.curReader = r
		}
		n, err := io.ReadFull(t.curReader, hdrBuf[:])
		if errors.Is(err, io.EOF) && n == 0 {
			t.curReader = nil
			continue
		}
		if err != nil {
			t.curReader = nil
			if ctxErr := ctx.Err(); ctxErr != nil {
				return nil, nil, ctxErr
			}
			return nil, nil, err
		}
		codec := t.codec.Load()
		if codec == nil {
			t.curReader = nil
			return nil, nil, &TransportError{Code: ErrCodeProtocolError, Message: "websocket session codec not bound"}
		}
		hdr, err := codec.PeekRecvHeader(hdrBuf[:])
		if err != nil {
			t.curReader = nil
			return nil, nil, err
		}
		if hdr.PayloadLen > envelope.MaxFramePayloadBytes {
			t.curReader = nil
			return nil, nil, &TransportError{Code: ErrCodeProtocolError, Message: "websocket session frame exceeds 1 MiB"}
		}
		slab := envelope.AcquireSlab(int(hdr.PayloadLen))
		frame := slab.FrameSlice(int(hdr.PayloadLen))
		copy(frame[:envelope.SessionHeaderSize], hdrBuf[:])
		if _, err := io.ReadFull(t.curReader, frame[envelope.SessionHeaderSize:]); err != nil {
			slab.Release()
			t.curReader = nil
			if ctxErr := ctx.Err(); ctxErr != nil {
				return nil, nil, ctxErr
			}
			return nil, nil, err
		}
		return slab, frame, nil
	}
}

func (t *wsFrameTransport) startWriter() {
	t.writerOnce.Do(func() {
		t.wg.Go(t.writeLoop)
	})
}

func (t *wsFrameTransport) EnqueueSlabFrame(ctx context.Context, slab *envelope.Slab, wire []byte, _ byte, needAck bool) (<-chan error, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	select {
	case <-t.doneCh:
		return nil, io.ErrClosedPipe
	default:
	}
	t.startWriter()
	if slab != nil {
		slab.Retain()
	} else {
		wire = append([]byte(nil), wire...)
	}
	var errCh chan error
	if needAck {
		errCh = make(chan error, 1)
	}
	item := wsWriteItem{slab: slab, wire: wire, errCh: errCh}
	select {
	case <-t.doneCh:
		if slab != nil {
			slab.Release()
		}
		return nil, io.ErrClosedPipe
	case <-ctx.Done():
		if slab != nil {
			slab.Release()
		}
		return nil, ctx.Err()
	case t.writeCh <- item:
		return item.errCh, nil
	}
}

func (t *wsFrameTransport) EnqueueFrame(ctx context.Context, wire []byte) (<-chan error, error) {
	return t.EnqueueSlabFrame(ctx, nil, wire, 0, true)
}

func (t *wsFrameTransport) WriteFrame(ctx context.Context, wire []byte) error {
	// Before async writer starts (e.g., initial session_open or unary WS), write directly.
	select {
	case <-t.doneCh:
		return io.ErrClosedPipe
	default:
	}
	errCh, err := t.EnqueueFrame(ctx, wire)
	if err != nil {
		return err
	}
	select {
	case wErr := <-errCh:
		return wErr
	case <-t.doneCh:
		return io.ErrClosedPipe
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (t *wsFrameTransport) writeLoop() {
	defer t.drainPending(io.ErrClosedPipe)

	var (
		pending     *wsWriteItem
		coalesceBuf []byte
		batch       = make([]wsWriteItem, 0, 16)
		coalesceTmr *time.Timer
	)
	stopCoalesceTmr := func() {
		if coalesceTmr != nil && !coalesceTmr.Stop() {
			select {
			case <-coalesceTmr.C:
			default:
			}
		}
	}
	defer func() {
		if coalesceTmr != nil {
			coalesceTmr.Stop()
		}
	}()
	for {
		batch = batch[:0]
		var first wsWriteItem
		if pending != nil {
			first = *pending
			pending = nil
		} else {
			select {
			case first = <-t.writeCh:
			case <-t.doneCh:
				return
			}
		}
		batch = append(batch, first)
		total := len(first.wire)

		canCoalesce := t.coalesce.Load()
	drain:
		for {
			select {
			case next := <-t.writeCh:
				if canCoalesce && total+len(next.wire) > wsCoalesceMaxBytes {
					cp := next
					pending = &cp
					break drain
				}
				batch = append(batch, next)
				total += len(next.wire)
				if !canCoalesce && len(batch) >= 16 {
					break drain
				}
			default:
				break drain
			}
		}

		if canCoalesce && pending == nil && len(batch) == 1 && len(first.wire) >= wsCoalesceBulkMinBytes && total < wsCoalesceMaxBytes {
			if coalesceTmr == nil {
				coalesceTmr = time.NewTimer(wsCoalesceWaitWindow)
			} else {
				stopCoalesceTmr()
				coalesceTmr.Reset(wsCoalesceWaitWindow)
			}
		coalesceWait:
			for total < wsCoalesceMaxBytes {
				select {
				case next := <-t.writeCh:
					if total+len(next.wire) > wsCoalesceMaxBytes {
						cp := next
						pending = &cp
						break coalesceWait
					}
					batch = append(batch, next)
					total += len(next.wire)
				case <-coalesceTmr.C:
					break coalesceWait
				case <-t.doneCh:
					for i := range batch {
						if batch[i].slab != nil {
							batch[i].slab.Release()
						}
						batch[i].notify(io.ErrClosedPipe)
					}
					return
				}
			}
			stopCoalesceTmr()
		}

		if canCoalesce && len(batch) > 1 {
			if cap(coalesceBuf) < total {
				coalesceBuf = make([]byte, max(total, wsCoalesceMaxBytes))
			}
			buf := coalesceBuf[:total]
			off := 0
			for i := range batch {
				off += copy(buf[off:], batch[i].wire)
			}
			wErr := t.conn.Write(context.Background(), websocket.MessageBinary, buf)
			for i := range batch {
				if batch[i].slab != nil {
					batch[i].slab.Release()
					batch[i].slab = nil
				}
				batch[i].notify(wErr)
			}
			if wErr != nil {
				if pending != nil {
					if pending.slab != nil {
						pending.slab.Release()
					}
					pending.notify(wErr)
				}
				return
			}
			continue
		}

		var wErr error
		for i := range batch {
			if wErr == nil {
				wErr = t.conn.Write(context.Background(), websocket.MessageBinary, batch[i].wire)
			}
			if batch[i].slab != nil {
				batch[i].slab.Release()
				batch[i].slab = nil
			}
			batch[i].notify(wErr)
		}
		if wErr != nil {
			if pending != nil {
				if pending.slab != nil {
					pending.slab.Release()
				}
				pending.notify(wErr)
			}
			return
		}
	}
}

func (t *wsFrameTransport) drainPending(err error) {
	for {
		select {
		case item := <-t.writeCh:
			if item.slab != nil {
				item.slab.Release()
			}
			item.notify(err)
		default:
			return
		}
	}
}

func (t *wsFrameTransport) Close() error {
	var err error
	t.closeOnce.Do(func() {
		close(t.doneCh)
		t.readCancelMu.Lock()
		t.readClosed = true
		stop := t.readCancelStop
		t.readCancelStop = nil
		t.readCtxDone = nil
		t.readCancelMu.Unlock()
		if stop != nil {
			stop()
		}
		err = t.conn.CloseNow()
		t.wg.Wait()
		t.drainPending(io.ErrClosedPipe)
		if t.onClose != nil {
			t.onClose()
		}
	})
	return err
}
