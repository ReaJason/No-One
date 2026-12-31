package carrier

import (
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

	suite := primaryCipherSuite(c.ws.cfg.PreferredSuites)
	if hdr, _, hdrErr := envelope.UnpackFrame(c.cfg.Keys, wire, envelope.UnpackOptions{
		ExpectResponse:     false,
		SkipTimestampCheck: true,
	}); hdrErr == nil && envelope.ValidCipherSuite(hdr.CipherSuite) {
		suite = hdr.CipherSuite
	}
	tr, err := c.ws.dialRawWithSuite(opCtx, suite)
	if err != nil {
		if te, ok := errors.AsType[*TransportError](err); ok && te.Code == ErrCodeUpgradeRejected && c.httpFallback != nil {
			return c.httpFallback.Exchange(ctx, wire)
		}
		return nil, err
	}
	defer tr.Close()

	return exchangeWithBootstrap(opCtx, c.cfg, traffic.DefaultTrafficProfile(), wire, func(stageCtx context.Context, frame []byte) ([]byte, error) {
		return c.exchangeOnTransport(stageCtx, tr, frame)
	})
}

func (c *UnaryWebSocketCarrier) exchangeOnTransport(ctx context.Context, tr mux.FrameTransport, wire []byte) ([]byte, error) {
	if err := tr.WriteFrame(ctx, wire); err != nil {
		return nil, classifyNetError(err)
	}
	reqHdr, _, reqHdrErr := envelope.UnpackFrame(c.cfg.Keys, wire, envelope.UnpackOptions{
		ExpectResponse:     false,
		SkipTimestampCheck: true,
	})
	var zeroTrace [envelope.TraceIDSize]byte
	for range 2 {
		respWire, err := tr.ReadFrame(ctx)
		if err != nil {
			return nil, classifyNetError(err)
		}
		respHdr, _, err := envelope.UnpackFrame(c.cfg.Keys, respWire, envelope.UnpackOptions{
			ExpectResponse:     true,
			SkipTimestampCheck: true,
		})
		if err != nil {
			return nil, &TransportError{Code: ErrCodeProtocolError, Message: "endpoint did not return an authenticated NNEP/5.0 frame", Err: err}
		}
		if reqHdrErr == nil && reqHdr.TraceID != zeroTrace &&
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
