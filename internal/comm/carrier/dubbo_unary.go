package carrier

import (
	"context"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"slices"
	"strings"
	"time"

	"noone/internal/comm/dubbo"
	"noone/internal/comm/envelope"
	"noone/internal/comm/netdial"
	"noone/internal/comm/traffic"
)

const (
	dubboBridgeService       = "java.util.concurrent.Callable"
	dubboBridgeMethod        = "call"
	dubboFrameAttachment     = "__nnep_frame"
	dubboHeaderAttachmentPre = "__nnep_header_"
	dubboConnectionIdleTime  = time.Minute
)

type UnaryDubboCarrier struct {
	cfg           EndpointConfig
	routes        *EndpointRouteSelector
	stack         *netdial.EndpointStack
	ownsStack     bool
	timeout       time.Duration
	profile       traffic.TrafficProfile
	headerBuilder traffic.DubboRequestHeaderBuilder
	client        *dubbo.Client
}

func NewUnaryDubboCarrier(cfg EndpointConfig) (*UnaryDubboCarrier, error) {
	if _, err := parseDubboEndpointURL(cfg.Endpoint); err != nil {
		return nil, err
	}
	if err := validateDubboRouteURLs("operation", cfg.OperationURLs); err != nil {
		return nil, err
	}
	if err := validateDubboRouteURLs("upload", cfg.UploadURLs); err != nil {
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
	if len(query) > 0 {
		return nil, &TransportError{
			Code:    ErrCodeInvalidQuery,
			Message: "Dubbo carrier does not support custom query parameters",
		}
	}
	logicalProfile := traffic.DefaultDubboTrafficProfile()
	if cfg.TrafficProfile != nil {
		if strings.TrimSpace(cfg.TrafficProfile.Protocol) != "" && cfg.TrafficProfile.EffectiveProtocol() != traffic.ProtocolDubbo {
			return nil, &TransportError{
				Code:    ErrCodeProtocolError,
				Message: fmt.Sprintf("traffic profile protocol %q is incompatible with dubbo carrier", cfg.TrafficProfile.Protocol),
			}
		}
		logicalProfile = cfg.TrafficProfile.Normalized()
		if err := logicalProfile.Validate(); err != nil {
			return nil, &TransportError{Code: ErrCodeProtocolError, Message: err.Error(), Err: err}
		}
		dubboCheck := logicalProfile
		dubboCheck.Protocol = traffic.ProtocolDubbo
		dubboCheck.Hash = ""
		if err := dubboCheck.Validate(); err != nil {
			return nil, &TransportError{Code: ErrCodeProtocolError, Message: err.Error(), Err: err}
		}
	}
	headerBuilder, err := logicalProfile.PrepareDubboRequestHeaders(headers)
	if err != nil {
		return nil, &TransportError{Code: ErrCodeProtocolError, Message: err.Error(), Err: err}
	}
	routes, err := NewEndpointRouteSelector(
		cfg.Endpoint,
		cfg.OperationURLs,
		cfg.UploadURLs,
		cfg.RouteStrategy,
	)
	if err != nil {
		return nil, err
	}
	timeout := cfg.Timeout
	if timeout <= 0 {
		timeout = DefaultTimeout
	}
	stack, owned, err := resolveEndpointStack(cfg)
	if err != nil {
		return nil, err
	}
	client, err := dubbo.NewClient(dubbo.ClientConfig{
		DialContext:  stack.DialContext,
		Timeout:      timeout,
		MaxBodyBytes: dubbo.DefaultMaxBody,
		IdleTimeout:  dubboConnectionIdleTime,
	})
	if err != nil {
		if owned {
			stack.Close()
		}
		return nil, &TransportError{Code: ErrCodeInvalidEndpoint, Message: err.Error(), Err: err}
	}
	return &UnaryDubboCarrier{
		cfg:           cfg,
		routes:        routes,
		stack:         stack,
		ownsStack:     owned,
		timeout:       timeout,
		profile:       logicalProfile,
		headerBuilder: headerBuilder,
		client:        client,
	}, nil
}

func validateDubboRouteURLs(pool string, urls []string) error {
	for _, raw := range urls {
		if strings.TrimSpace(raw) == "" {
			continue
		}
		if _, err := parseDubboEndpointURL(raw); err != nil {
			return &TransportError{
				Code:    ErrCodeInvalidEndpoint,
				Message: pool + " route URL is invalid",
				Err:     err,
			}
		}
	}
	return nil
}

func (c *UnaryDubboCarrier) CloseIdleConnections() {
	if c.client != nil {
		c.client.CloseIdleConnections()
	}
	if c.stack != nil {
		c.stack.CloseIdleConnections()
	}
}

func (c *UnaryDubboCarrier) Close() {
	if c.client != nil {
		_ = c.client.Close()
	}
	if c.ownsStack {
		c.stack.Close()
	}
}

func (c *UnaryDubboCarrier) Exchange(ctx context.Context, wire []byte) ([]byte, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	opCtx := ctx
	var cancel context.CancelFunc
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		opCtx, cancel = context.WithTimeout(ctx, c.timeout)
		defer cancel()
	}
	return exchangeWithBootstrap(opCtx, c.cfg, c.profile, wire, c.exchangeWithLBRetry)
}

func (c *UnaryDubboCarrier) exchangeWithLBRetry(ctx context.Context, wire []byte) ([]byte, error) {
	var lastErr error
	for attempt := range maxLBUnaryAttempts {
		respWire, err := c.exchangeOnce(ctx, wire)
		if err == nil {
			return respWire, nil
		}
		lastErr = err
		if ctx.Err() != nil || !isDubboLoadBalancerSiblingMiss(err) || attempt+1 >= maxLBUnaryAttempts {
			return nil, err
		}
		c.CloseIdleConnections()
	}
	return nil, lastErr
}

func isDubboLoadBalancerSiblingMiss(err error) bool {
	te, ok := errors.AsType[*TransportError](err)
	if !ok {
		return false
	}
	if te.Code == TransportErrScriptNotDeployed {
		return true
	}
	if te.Code == ErrCodeProtocolError {
		if _, isProtoErr := errors.AsType[*dubbo.ProtocolError](te.Err); isProtoErr {
			return false
		}
		return true
	}
	return false
}

func (c *UnaryDubboCarrier) exchangeOnce(ctx context.Context, wire []byte) ([]byte, error) {
	endpointURL, err := parseDubboEndpointURL(c.routes.Pick(ctx))
	if err != nil {
		return nil, err
	}
	address := net.JoinHostPort(endpointURL.Hostname(), endpointURL.Port())
	headers, err := c.headerBuilder.Build(wire, time.Now())
	if err != nil {
		return nil, &TransportError{Code: ErrCodeProtocolError, Message: err.Error(), Err: err}
	}
	attachments := make(map[string]any, len(headers)+5)
	attachments[dubboFrameAttachment] = wire
	attachments["path"] = dubboBridgeService
	attachments["interface"] = dubboBridgeService
	attachments["version"] = ""
	names := make([]string, 0, len(headers))
	for name := range headers {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		key := dubboHeaderAttachmentPre + base64.RawURLEncoding.EncodeToString([]byte(name))
		attachments[key] = headers[name]
	}
	group := hex.EncodeToString(c.cfg.Keys.SiteBaseID[:])
	response, err := c.client.CallBridge(ctx, address, group, dubbo.Request{
		Service:       dubboBridgeService,
		Method:        dubboBridgeMethod,
		ParameterDesc: "",
		Attachments:   attachments,
	})
	if err != nil {
		return nil, classifyDubboExchangeError(err)
	}
	if len(response) < envelope.MinFrameSize {
		return nil, &TransportError{
			Code:    ErrCodeProtocolError,
			Message: "endpoint did not return an authenticated NNEP/5.0 frame",
		}
	}
	if _, _, err := envelope.UnpackFrame(c.cfg.Keys, response, envelope.UnpackOptions{
		ExpectResponse:     true,
		SkipTimestampCheck: true,
	}); err != nil {
		return nil, &TransportError{
			Code:    ErrCodeProtocolError,
			Message: "endpoint did not return an authenticated NNEP/5.0 frame",
			Err:     err,
		}
	}
	return response, nil
}

func classifyDubboExchangeError(err error) error {
	if err == nil {
		return nil
	}
	if _, ok := errors.AsType[*TransportError](err); ok {
		return err
	}
	if errors.Is(err, dubbo.ErrRequestBodyTooLarge) {
		return &TransportError{Code: ErrCodePayloadTooLarge, Message: err.Error(), Err: err}
	}
	if protocolError, ok := errors.AsType[*dubbo.ProtocolError](err); ok {
		return &TransportError{Code: ErrCodeProtocolError, Message: protocolError.Error(), Err: err}
	}
	if remoteError, ok := errors.AsType[*dubbo.RemoteError](err); ok {
		switch remoteError.Status {
		case dubbo.StatusClientTimeout, dubbo.StatusServerTimeout:
			return &TransportError{Code: ErrCodeTimeout, Message: remoteError.Error(), Err: err}
		case dubbo.StatusServiceNotFound:
			return &TransportError{Code: TransportErrScriptNotDeployed, Message: remoteError.Error(), Err: err}
		}
		msg := remoteError.Message
		if strings.Contains(msg, "ExceedPayloadLimitException") || strings.Contains(msg, "Data length too large") {
			code := ErrCodePayloadTooLarge
			if remoteError.Status == dubbo.StatusBadResponse {
				code = ErrCodeResponseTooLarge
			}
			return &TransportError{Code: code, Message: remoteError.Error(), Err: err}
		}
		if strings.Contains(msg, "Not found exported service") || strings.Contains(msg, "Service not found") {
			return &TransportError{Code: TransportErrScriptNotDeployed, Message: remoteError.Error(), Err: err}
		}
		return &TransportError{Code: ErrCodeProtocolError, Message: remoteError.Error(), Err: err}
	}
	return classifyNetError(err)
}
