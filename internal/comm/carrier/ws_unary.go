package carrier

import (
	"bytes"
	"context"
	"errors"
	"time"

	"noone/internal/comm/envelope"
	"noone/internal/comm/mux"
	"noone/internal/comm/traffic"
)

type UnaryWebSocketCarrier struct {
	cfg          EndpointConfig
	ws           *WebSocketCarrier
	httpFallback *UnaryHTTPCarrier
	timeout      time.Duration
}

func NewUnaryWebSocketCarrier(cfg EndpointConfig) (*UnaryWebSocketCarrier, error) {
	ws, err := NewWebSocketCarrier(cfg)
	if err != nil {
		return nil, err
	}
	httpFallback, err := NewUnaryHTTPCarrier(cfg)
	if err != nil {
		return nil, err
	}
	timeout := cfg.Timeout
	if timeout <= 0 {
		timeout = DefaultTimeout
	}
	return &UnaryWebSocketCarrier{
		cfg:          cfg,
		ws:           ws,
		httpFallback: httpFallback,
		timeout:      timeout,
	}, nil
}

func (c *UnaryWebSocketCarrier) CloseIdleConnections() {
	if c.httpFallback != nil {
		c.httpFallback.CloseIdleConnections()
	}
}

func (c *UnaryWebSocketCarrier) Exchange(ctx context.Context, wire []byte) ([]byte, error) {
	opCtx := ctx
	var cancel context.CancelFunc
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		opCtx, cancel = context.WithTimeout(ctx, c.timeout)
		defer cancel()
	}

	tr, err := c.ws.Dial(opCtx)
	if err != nil {
		var te *TransportError
		if errors.As(err, &te) && te.Code == ErrCodeUpgradeRejected && c.httpFallback != nil {
			return c.httpFallback.Exchange(ctx, wire)
		}
		return nil, err
	}
	defer tr.Close()

	// WebSocket binary frames carry raw NNEP envelopes without HTTP body/header framing limits.
	return exchangeWithBootstrap(opCtx, c.cfg, traffic.DefaultTrafficProfile(), wire, func(stageCtx context.Context, frame []byte) ([]byte, error) {
		return c.exchangeOnTransport(stageCtx, tr, frame)
	})
}

func (c *UnaryWebSocketCarrier) exchangeOnTransport(ctx context.Context, tr mux.FrameTransport, wire []byte) ([]byte, error) {
	if err := tr.WriteFrame(ctx, wire); err != nil {
		return nil, classifyNetError(err)
	}
	reqHdr, reqHdrErr := envelope.DecodeHeader(wire)
	var zeroTrace [envelope.TraceIDSize]byte
	for attempt := 0; attempt < 2; attempt++ {
		respWire, err := tr.ReadFrame(ctx)
		if err != nil {
			return nil, classifyNetError(err)
		}
		if len(respWire) < envelope.MinFrameSize || !bytes.Equal(respWire[:envelope.MagicSize], c.cfg.Keys.Magic[:]) {
			return nil, &TransportError{Code: ErrCodeProtocolError, Message: "endpoint did not return an authenticated NNEP/2.0 frame"}
		}
		respHdr, err := envelope.DecodeHeader(respWire)
		// Warm mux-enabled endpoints proactively emit a zero-trace handshake frame on mux_open; skip it to read our reply.
		if err == nil && reqHdrErr == nil && reqHdr.TraceID != zeroTrace &&
			respHdr.Mode == envelope.ModeHandshake &&
			respHdr.Flags&envelope.FlagResponse != 0 &&
			respHdr.Flags&envelope.FlagBootstrap == 0 &&
			respHdr.TraceID == zeroTrace {
			continue
		}
		return respWire, nil
	}
	return nil, &TransportError{Code: ErrCodeProtocolError, Message: "endpoint did not return a matching response frame"}
}
