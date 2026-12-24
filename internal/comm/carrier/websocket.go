package carrier

import (
	"context"
	"fmt"
	"net/http"
	"sync"
	"time"

	"github.com/coder/websocket"

	"noone/internal/comm/envelope"
	"noone/internal/comm/handshake"
	"noone/internal/comm/mux"
	"noone/internal/comm/netdial"
	"noone/internal/comm/tlsfp"
)

type WebSocketCarrier struct {
	cfg       EndpointConfig
	routes    *EndpointRouteSelector
	stack     *netdial.EndpointStack
	ownsStack bool
}

func NewWebSocketCarrier(cfg EndpointConfig) (*WebSocketCarrier, error) {
	if _, err := parseWebSocketEndpointURL(cfg.Endpoint); err != nil {
		return nil, err
	}
	if _, err := ValidateCustomHeaders(cfg.CustomHeaders); err != nil {
		return nil, err
	}
	if _, err := ValidateCustomQueryParams(cfg.CustomQueryParams); err != nil {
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
	return &WebSocketCarrier{cfg: cfg, routes: routes, stack: stack, ownsStack: owned}, nil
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

func (c *WebSocketCarrier) dialRawWithSuite(ctx context.Context, suite envelope.CipherSuite) (mux.FrameTransport, error) {
	u, err := parseWebSocketEndpointURL(c.routes.Pick(ctx))
	if err != nil {
		return nil, err
	}

	if !envelope.ValidCipherSuite(suite) {
		suite = primaryCipherSuite(c.cfg.PreferredSuites)
	}
	authVal, err := buildUpgradeAuthValue(c.cfg.Keys, c.cfg.EndpointID, suite, time.Now())
	if err != nil {
		return nil, err
	}

	q := u.Query()
	hdrs := http.Header{}
	applyProfileGateHeadersAndQuery(hdrs, q, c.cfg)
	hdrs.Set(UpgradeAuthHeader, authVal)
	u.RawQuery = q.Encode()

	tlsfp.EnsureRequestUserAgent(hdrs, c.stack.UAFamily())
	client := c.stack.HTTPClient(false)

	conn, resp, err := websocket.Dial(ctx, u.String(), &websocket.DialOptions{
		HTTPClient: client,
		HTTPHeader: hdrs,
	})
	if resp != nil && resp.Body != nil {
		_ = resp.Body.Close()
	}
	if err != nil {
		if resp != nil && resp.StatusCode != http.StatusSwitchingProtocols {
			return nil, &TransportError{
				Code:       ErrCodeUpgradeRejected,
				HTTPStatus: resp.StatusCode,
				Message:    fmt.Sprintf("websocket upgrade rejected with HTTP %d", resp.StatusCode),
				Err:        err,
			}
		}
		return nil, classifyNetError(err)
	}

	var onClose func()
	if c.ownsStack {
		onClose = c.stack.CloseIdleConnections
	}
	return newWebSocketFrameTransport(conn, "session closed", onClose), nil
}

func (c *WebSocketCarrier) Dial(ctx context.Context) (*DialedStream, error) {
	tr, err := c.dialRaw(ctx)
	if err != nil {
		return nil, err
	}

	now := time.Now()
	openWire, clientSalt, traceID, err := buildSessionOpenFrame(c.cfg.Keys, c.cfg.EndpointID, c.cfg.PreferredSuites, now)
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
	codec, suite, err := completeSessionOpenResponse(c.cfg.Keys, respWire, clientSalt, traceID, c.cfg.PreferredSuites, time.Now())
	if err != nil {
		_ = tr.Close()
		return nil, err
	}

	return &DialedStream{
		Transport: tr,
		Codec:     codec,
		Suite:     suite,
	}, nil
}

// NewWebSocketFrameTransport wraps a coder/websocket connection as a mux.FrameTransport
// enforcing the NNEP/3.0 maximum binary frame size limit.
func NewWebSocketFrameTransport(conn *websocket.Conn, closeReason string) mux.FrameTransport {
	return newWebSocketFrameTransport(conn, closeReason, nil)
}

func newWebSocketFrameTransport(conn *websocket.Conn, closeReason string, onClose func()) mux.FrameTransport {
	if closeReason == "" {
		closeReason = "session closed"
	}
	conn.SetReadLimit(int64(envelope.MinFrameSize + envelope.MaxFramePayloadBytes))
	return &wsFrameTransport{conn: conn, closeReason: closeReason, onClose: onClose}
}

type wsFrameTransport struct {
	conn        *websocket.Conn
	closeReason string
	onClose     func()
	closeOnce   sync.Once
}

func (t *wsFrameTransport) ReadFrame(ctx context.Context) ([]byte, error) {
	msgType, data, err := t.conn.Read(ctx)
	if err != nil {
		return nil, err
	}
	if msgType != websocket.MessageBinary {
		return nil, &TransportError{Code: ErrCodeProtocolError, Message: "expected binary websocket frame"}
	}
	return data, nil
}

func (t *wsFrameTransport) WriteFrame(ctx context.Context, wire []byte) error {
	return t.conn.Write(ctx, websocket.MessageBinary, wire)
}

func (t *wsFrameTransport) Close() error {
	var err error
	t.closeOnce.Do(func() {
		err = t.conn.Close(websocket.StatusNormalClosure, t.closeReason)
		if t.onClose != nil {
			t.onClose()
		}
	})
	return err
}
