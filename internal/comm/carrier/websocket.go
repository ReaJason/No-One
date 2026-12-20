package carrier

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"github.com/coder/websocket"

	"noone/internal/comm/envelope"
	"noone/internal/comm/handshake"
	"noone/internal/comm/mux"
	"noone/internal/comm/tlsfp"
)

type WebSocketCarrier struct {
	cfg    EndpointConfig
	routes *EndpointRouteSelector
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
	return &WebSocketCarrier{cfg: cfg, routes: routes}, nil
}

func (c *WebSocketCarrier) Mode() handshake.TransportMode {
	return handshake.TransportWebSocket
}

func (c *WebSocketCarrier) Dial(ctx context.Context) (mux.FrameTransport, error) {
	u, err := parseWebSocketEndpointURL(c.routes.Pick(ctx))
	if err != nil {
		return nil, err
	}

	authVal, err := buildUpgradeAuthValue(c.cfg.Keys, c.cfg.EndpointID, time.Now())
	if err != nil {
		return nil, err
	}

	q := u.Query()
	hdrs := http.Header{}
	applyProfileGateHeadersAndQuery(hdrs, q, c.cfg)
	hdrs.Set(UpgradeAuthHeader, authVal)
	u.RawQuery = q.Encode()

	// WebSocket Upgrade requires HTTP/1.1 connection; pass timeout=0 so long-lived stream does not hit client.Timeout.
	built, err := buildBuiltHTTPClient(c.cfg, false, 0)
	if err != nil {
		return nil, err
	}
	tlsfp.EnsureRequestUserAgent(hdrs, built.UAFamily)
	client := built.Client

	conn, resp, err := websocket.Dial(ctx, u.String(), &websocket.DialOptions{
		HTTPClient: client,
		HTTPHeader: hdrs,
	})
	if resp != nil && resp.Body != nil {
		_ = resp.Body.Close()
	}
	if err != nil {
		client.CloseIdleConnections()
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

	return NewWebSocketFrameTransport(conn, "session closed"), nil
}

// NewWebSocketFrameTransport wraps a coder/websocket connection as a mux.FrameTransport
// enforcing the NNEP/2.0 maximum binary frame size limit.
func NewWebSocketFrameTransport(conn *websocket.Conn, closeReason string) mux.FrameTransport {
	if closeReason == "" {
		closeReason = "session closed"
	}
	conn.SetReadLimit(int64(envelope.MinFrameSize + envelope.MaxFramePayloadBytes))
	return &wsFrameTransport{conn: conn, closeReason: closeReason}
}

type wsFrameTransport struct {
	conn        *websocket.Conn
	closeReason string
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
	return t.conn.Close(websocket.StatusNormalClosure, t.closeReason)
}
