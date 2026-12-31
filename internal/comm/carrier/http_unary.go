package carrier

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"time"

	"noone/internal/comm/bootstrap"
	"noone/internal/comm/envelope"
	"noone/internal/comm/netdial"
	"noone/internal/comm/relay"
	"noone/internal/comm/traffic"
)

const maxLBUnaryAttempts = 6

type UnaryHTTPCarrier struct {
	cfg           EndpointConfig
	routes        *EndpointRouteSelector
	stack         *netdial.EndpointStack
	ownsStack     bool
	timeout       time.Duration
	profile       traffic.TrafficProfile
	customHeaders map[string]string
	customQuery   map[string]string
	relayRuntime  *relay.Runtime
}

func NewUnaryHTTPCarrier(cfg EndpointConfig) (*UnaryHTTPCarrier, error) {
	if _, err := parseHTTPEndpointURL(cfg.Endpoint); err != nil {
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
	profile := traffic.DefaultTrafficProfile()
	if cfg.TrafficProfile != nil {
		profile = cfg.TrafficProfile.Normalized()
		if err := profile.Validate(); err != nil {
			return nil, &TransportError{Code: ErrCodeProtocolError, Message: err.Error(), Err: err}
		}
	}
	routes, err := NewEndpointRouteSelector(cfg.Endpoint, cfg.OperationURLs, cfg.UploadURLs, cfg.RouteStrategy)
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
	relayRuntime, err := buildRelayRuntime(cfg, stack, headers, query, true)
	if err != nil {
		if owned {
			stack.Close()
		}
		return nil, err
	}
	return &UnaryHTTPCarrier{
		cfg:           cfg,
		routes:        routes,
		stack:         stack,
		ownsStack:     owned,
		timeout:       timeout,
		profile:       profile,
		customHeaders: headers,
		customQuery:   query,
		relayRuntime:  relayRuntime,
	}, nil
}

func (c *UnaryHTTPCarrier) CloseIdleConnections() {
	if c.stack != nil {
		c.stack.CloseIdleConnections()
	}
}

func (c *UnaryHTTPCarrier) Exchange(ctx context.Context, wire []byte) ([]byte, error) {
	opCtx := ctx
	var cancel context.CancelFunc
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		opCtx, cancel = context.WithTimeout(ctx, c.timeout)
		defer cancel()
	}
	if bootstrap.NeedsChunkedFrame(c.profile, c.cfg.Keys, wire) {
		respWire, err := bootstrap.ExchangeChunkedFrame(opCtx, bootstrap.ChunkedFrameRequest{
			Exchange:   c.exchangeWithLBRetry,
			Keys:       c.cfg.Keys,
			EndpointID: c.cfg.EndpointID,
			Profile:    c.profile,
			Wire:       wire,
			Now:        time.Now,
			OnBootstrap: func(epID [envelope.EndpointIDSize]byte, stubBootID [8]byte) {
				notifyBootstrap(c.cfg.OnBootstrap, c.cfg.EndpointID, epID, stubBootID)
			},
		})
		if err != nil {
			if _, ok := errors.AsType[*TransportError](err); ok {
				return nil, err
			}
			return nil, &TransportError{Code: ErrCodeProtocolError, Message: "chunked frame exchange failed", Err: err}
		}
		return respWire, nil
	}
	return exchangeWithBootstrap(opCtx, c.cfg, c.profile, wire, c.exchangeWithLBRetry)
}

func (c *UnaryHTTPCarrier) exchangeWithLBRetry(ctx context.Context, wire []byte) ([]byte, error) {
	var lastErr error
	for attempt := range maxLBUnaryAttempts {
		respWire, err := c.exchangeOnce(ctx, wire)
		if err == nil {
			return respWire, nil
		}
		lastErr = err
		if ctx.Err() != nil || !c.isLoadBalancerSiblingMiss(err) || attempt+1 >= maxLBUnaryAttempts {
			return nil, err
		}
		if c.stack != nil && c.stack.StickyCookies() != nil {
			c.stack.StickyCookies().Reset()
		}
		c.CloseIdleConnections()
	}
	return nil, lastErr
}

func (c *UnaryHTTPCarrier) isLoadBalancerSiblingMiss(err error) bool {
	te, ok := errors.AsType[*TransportError](err)
	if !ok {
		return false
	}
	if te.HTTPStatus == http.StatusNotFound || te.HTTPStatus == http.StatusMethodNotAllowed {
		return true
	}
	if te.Code == ErrCodeProtocolError && (te.HTTPStatus == c.profile.Response.StatusCode || te.HTTPStatus == c.profile.Response.FallbackStatus) {
		return true
	}
	return false
}

func isBootstrapChallenge(keys envelope.DerivedKeys, wire, respWire []byte) (envelope.Header, bool) {
	reqHdr, _, reqErr := envelope.UnpackFrame(keys, wire, envelope.UnpackOptions{
		ExpectResponse:     false,
		SkipTimestampCheck: true,
	})
	respHdr, _, respErr := envelope.UnpackFrame(keys, respWire, envelope.UnpackOptions{
		ExpectResponse:     true,
		SkipTimestampCheck: true,
	})
	if reqErr != nil || respErr != nil || reqHdr.Flags&envelope.FlagBootstrap != 0 || respHdr.Flags != bootstrap.FlagChallenge || respHdr.TraceID != reqHdr.TraceID {
		return envelope.Header{}, false
	}
	return respHdr, true
}

func exchangeWithBootstrap(ctx context.Context, cfg EndpointConfig, profile traffic.TrafficProfile, wire []byte, exchange bootstrap.ExchangeFunc) ([]byte, error) {
	respWire, err := exchange(ctx, wire)
	if err != nil {
		return nil, err
	}
	respHdr, ok := isBootstrapChallenge(cfg.Keys, wire, respWire)
	if !ok {
		return maybePullResponseFrame(ctx, cfg.Keys, profile, wire, respWire, exchange)
	}
	challenge, unpackedReqHdr, originalPlain, err := parseBootstrapChallenge(cfg.Keys, wire, respWire)
	if err != nil {
		return nil, &TransportError{Code: ErrCodeProtocolError, Message: "invalid connector bootstrap challenge", Err: err}
	}
	targetEndpointID := unpackedReqHdr.EndpointID
	staged, err := bootstrap.StageOrInline(ctx, bootstrap.StageRequest{
		Exchange:       exchange,
		Keys:           cfg.Keys,
		EndpointID:     targetEndpointID,
		Profile:        profile,
		Challenge:      challenge,
		OriginalPlain:  originalPlain,
		OriginalHeader: unpackedReqHdr,
		Now:            time.Now,
	})
	if err != nil {
		return nil, &TransportError{Code: ErrCodeProtocolError, Message: "connector bootstrap failed", Err: err}
	}
	notifyBootstrap(cfg.OnBootstrap, targetEndpointID, respHdr.EndpointID, challenge.StubBootID)
	return maybePullResponseFrame(ctx, cfg.Keys, profile, wire, staged, exchange)
}

func maybePullResponseFrame(ctx context.Context, keys envelope.DerivedKeys, profile traffic.TrafficProfile, reqWire, respWire []byte, exchange bootstrap.ExchangeFunc) ([]byte, error) {
	if !hasFrameFlag(keys, respWire, bootstrap.FlagStageAck) {
		return respWire, nil
	}
	reqHdr, ok := decodeFrameHeader(keys, reqWire, false)
	if !ok {
		return respWire, nil
	}
	full, err := bootstrap.MaybePullChunkedResponseWithProfile(ctx, keys, reqHdr, profile, respWire, exchange, time.Now)
	if err != nil {
		if _, ok := errors.AsType[*TransportError](err); ok {
			return nil, err
		}
		return nil, &TransportError{Code: ErrCodeProtocolError, Message: "chunked response pull failed", Err: err}
	}
	return full, nil
}

func decodeFrameHeader(keys envelope.DerivedKeys, wire []byte, expectResponse bool) (envelope.Header, bool) {
	hdr, _, err := envelope.UnpackFrame(keys, wire, envelope.UnpackOptions{
		ExpectResponse:     expectResponse,
		SkipTimestampCheck: true,
	})
	return hdr, err == nil
}

func hasFrameFlag(keys envelope.DerivedKeys, wire []byte, flag byte) bool {
	hdr, ok := decodeFrameHeader(keys, wire, true)
	return ok && hdr.Flags == flag
}

func parseBootstrapChallenge(keys envelope.DerivedKeys, reqWire, respWire []byte) (bootstrap.Challenge, envelope.Header, []byte, error) {
	nowUnix := uint32(time.Now().Unix())
	reqHdr, originalPlain, err := envelope.UnpackFrame(keys, reqWire, envelope.UnpackOptions{ExpectResponse: false, NowUnix: nowUnix})
	if err != nil {
		return bootstrap.Challenge{}, envelope.Header{}, nil, err
	}
	respHdr, plain, err := envelope.UnpackFrame(keys, respWire, envelope.UnpackOptions{ExpectResponse: true, NowUnix: nowUnix})
	if err != nil {
		return bootstrap.Challenge{}, envelope.Header{}, nil, err
	}
	if respHdr.TraceID != reqHdr.TraceID || respHdr.Flags != bootstrap.FlagChallenge || respHdr.Mode != reqHdr.Mode {
		return bootstrap.Challenge{}, envelope.Header{}, nil, fmt.Errorf("bootstrap response header mismatch")
	}
	challenge, ok := bootstrap.ParseChallenge(plain)
	if !ok {
		return bootstrap.Challenge{}, envelope.Header{}, nil, bootstrap.ErrInvalidChallenge
	}
	return challenge, reqHdr, originalPlain, nil
}

func notifyBootstrap(onBootstrap func([envelope.EndpointIDSize]byte, [8]byte), targetEndpointID, respEndpointID [envelope.EndpointIDSize]byte, stubBootID [8]byte) {
	if onBootstrap == nil {
		return
	}
	resetID := respEndpointID
	var zeroSub [envelope.WorkerSubIDSize]byte
	if bytes.Equal(resetID[envelope.SiteBaseIDSize:], zeroSub[:]) && !bytes.Equal(targetEndpointID[envelope.SiteBaseIDSize:], zeroSub[:]) {
		resetID = targetEndpointID
	}
	onBootstrap(resetID, stubBootID)
}

func (c *UnaryHTTPCarrier) exchangeOnce(ctx context.Context, wire []byte) ([]byte, error) {
	targetURL := c.routes.Pick(ctx)
	if c.relayRuntime == nil {
		return c.exchangeOnceAttempt(ctx, targetURL, wire, 0, nil)
	}
	lease, err := c.relayRuntime.Acquire(ctx)
	if err != nil {
		return nil, classifyNetError(err)
	}
	defer lease.Release()

	for attempt := 0; ; attempt++ {
		prepared, err := c.relayRuntime.BeforeRequest(ctx, relay.RequestContext{
			TargetURL:   targetURL,
			Method:      c.profile.Request.Method,
			SiteHeaders: c.customHeaders,
			SiteQuery:   c.customQuery,
			Attempt:     attempt,
		})
		if err != nil {
			return nil, err
		}
		wireResp, statusCode, respBody, afterErr, err := c.exchangeOnceWithRelay(ctx, targetURL, wire, attempt, prepared)
		if err == nil && afterErr == nil {
			return wireResp, nil
		}
		if statusCode > 0 {
			if retry, backoff := c.relayRuntime.ShouldRetry(attempt, statusCode, respBody); retry {
				c.relayRuntime.ResetSession()
				if sErr := sleepWithContext(ctx, backoff); sErr != nil {
					return nil, classifyNetError(sErr)
				}
				continue
			}
		}
		if err != nil {
			return nil, err
		}
		return nil, afterErr
	}
}

func (c *UnaryHTTPCarrier) exchangeOnceAttempt(ctx context.Context, targetURL string, wire []byte, _ int, _ *relay.PreparedRequest) ([]byte, error) {
	codec := traffic.HTTPFrameCodec{Profile: c.profile}
	var sticky *netdial.StickyCookieStore
	if c.stack != nil {
		sticky = c.stack.StickyCookies()
	}
	req, err := newProfileHTTPRequestWithCookies(ctx, targetURL, c.profile, c.customHeaders, c.customQuery, sticky, wire, time.Now())
	if err != nil {
		return nil, err
	}

	resp, err := c.stack.HTTPClient(true).Do(req)
	if err != nil {
		return nil, classifyNetError(err)
	}
	defer resp.Body.Close()
	if sticky != nil {
		sticky.ObserveResponse(req.URL, resp)
	}
	if resp.StatusCode >= 300 && resp.StatusCode < 400 {
		return nil, &TransportError{Code: ErrCodeRedirectBlocked, HTTPStatus: resp.StatusCode, Message: "endpoint redirects are not allowed"}
	}

	limited, err := c.readUnaryResponseBody(codec, resp)
	if err != nil {
		return nil, err
	}
	return c.decodeUnaryResponse(codec, resp, limited)
}

func (c *UnaryHTTPCarrier) exchangeOnceWithRelay(
	ctx context.Context,
	targetURL string,
	wire []byte,
	attempt int,
	prepared relay.PreparedRequest,
) ([]byte, int, []byte, error, error) {
	codec := traffic.HTTPFrameCodec{Profile: c.profile}
	var sticky *netdial.StickyCookieStore
	if c.stack != nil {
		sticky = c.stack.StickyCookies()
	}
	req, err := newProfileHTTPRequestWithDynamic(
		ctx,
		targetURL,
		c.profile,
		c.customHeaders,
		c.customQuery,
		sticky,
		wire,
		time.Now(),
		prepared.Mutation,
		func(fctx context.Context, rctx relay.RequestContext) (relay.RequestMutation, error) {
			rctx.Attempt = attempt
			return c.relayRuntime.FinalizeRequest(fctx, rctx, prepared)
		},
	)
	if err != nil {
		return nil, 0, nil, nil, err
	}

	resp, err := c.stack.HTTPClient(true).Do(req)
	if err != nil {
		return nil, 0, nil, nil, classifyNetError(err)
	}
	defer resp.Body.Close()
	if sticky != nil {
		sticky.ObserveResponse(req.URL, resp)
	}
	if resp.StatusCode >= 300 && resp.StatusCode < 400 {
		afterErr := c.relayRuntime.AfterResponse(ctx, relay.ResponseContext{
			TargetURL:  targetURL,
			StatusCode: resp.StatusCode,
			Headers:    resp.Header,
			Cookies:    resp.Cookies(),
		})
		return nil, resp.StatusCode, nil, afterErr, &TransportError{Code: ErrCodeRedirectBlocked, HTTPStatus: resp.StatusCode, Message: "endpoint redirects are not allowed"}
	}

	limited, readErr := c.readUnaryResponseBody(codec, resp)
	if readErr != nil {
		return nil, resp.StatusCode, nil, nil, readErr
	}
	afterErr := c.relayRuntime.AfterResponse(ctx, relay.ResponseContext{
		TargetURL:  targetURL,
		StatusCode: resp.StatusCode,
		Headers:    resp.Header,
		Cookies:    resp.Cookies(),
		Body:       limited,
	})
	wireResp, decErr := c.decodeUnaryResponse(codec, resp, limited)
	return wireResp, resp.StatusCode, limited, afterErr, decErr
}

func (c *UnaryHTTPCarrier) readUnaryResponseBody(codec traffic.HTTPFrameCodec, resp *http.Response) ([]byte, error) {
	maxBody := codec.MaxEncodedResponseBodyBytes()
	var bodyStream io.Reader = resp.Body
	if strings.EqualFold(strings.TrimSpace(resp.Header.Get("Content-Encoding")), "gzip") {
		gz, gzErr := gzip.NewReader(io.LimitReader(resp.Body, int64(maxBody)+1))
		if gzErr != nil {
			return nil, &TransportError{Code: ErrCodeProtocolError, HTTPStatus: resp.StatusCode, Message: "invalid gzip response", Err: gzErr}
		}
		defer gz.Close()
		bodyStream = gz
	}

	limited, err := io.ReadAll(io.LimitReader(bodyStream, int64(maxBody)+1))
	if err != nil {
		return nil, classifyNetError(err)
	}
	if len(limited) > maxBody {
		return nil, &TransportError{Code: ErrCodeResponseTooLarge, HTTPStatus: resp.StatusCode, Message: "response exceeds configured carrier limit"}
	}
	return limited, nil
}

func (c *UnaryHTTPCarrier) decodeUnaryResponse(codec traffic.HTTPFrameCodec, resp *http.Response, limited []byte) ([]byte, error) {
	wireResp, err := codec.DecodeResponse(traffic.FrameResponse{
		StatusCode: resp.StatusCode,
		Headers:    resp.Header,
		Body:       limited,
		Cookies:    resp.Cookies(),
	})
	if err != nil {
		code := ErrCodeProtocolError
		if resp.StatusCode != c.profile.Response.StatusCode {
			code = ErrCodeHTTPStatus
			if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
				return nil, &TransportError{Code: ErrCodeProtocolError, HTTPStatus: resp.StatusCode, Message: "endpoint rejected authentication", Err: err}
			}
		}
		return nil, &TransportError{Code: code, HTTPStatus: resp.StatusCode, Message: err.Error(), Err: err}
	}
	if len(wireResp) < envelope.MinFrameSize {
		return nil, &TransportError{Code: ErrCodeProtocolError, HTTPStatus: resp.StatusCode, Message: "endpoint did not return an authenticated NNEP/5.0 frame"}
	}
	if _, _, err := envelope.UnpackFrame(c.cfg.Keys, wireResp, envelope.UnpackOptions{
		ExpectResponse:     true,
		SkipTimestampCheck: true,
	}); err != nil {
		return nil, &TransportError{Code: ErrCodeProtocolError, HTTPStatus: resp.StatusCode, Message: "endpoint did not return an authenticated NNEP/5.0 frame", Err: err}
	}
	return wireResp, nil
}

func mergeCookieHeaderWithSticky(stickyCookies map[string]string, siteRaw string, profileCookies map[string]string) string {
	if len(stickyCookies) == 0 && siteRaw == "" && len(profileCookies) == 0 {
		return ""
	}
	ordered := make([]string, 0)
	vals := make(map[string]string)
	if len(stickyCookies) > 0 {
		keys := make([]string, 0, len(stickyCookies))
		for k := range stickyCookies {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		for _, k := range keys {
			ordered = append(ordered, k)
			vals[k] = stickyCookies[k]
		}
	}
	if siteRaw != "" {
		for pair := range strings.SplitSeq(siteRaw, ";") {
			pair = strings.TrimSpace(pair)
			if pair == "" {
				continue
			}
			idx := strings.IndexByte(pair, '=')
			if idx <= 0 {
				continue
			}
			k := strings.TrimSpace(pair[:idx])
			v := strings.TrimSpace(pair[idx+1:])
			if _, exists := vals[k]; !exists {
				ordered = append(ordered, k)
			}
			vals[k] = v
		}
	}
	if len(profileCookies) > 0 {
		keys := make([]string, 0, len(profileCookies))
		for k := range profileCookies {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		for _, k := range keys {
			if _, exists := vals[k]; !exists {
				ordered = append(ordered, k)
			}
			vals[k] = profileCookies[k]
		}
	}
	parts := make([]string, 0, len(ordered))
	for _, k := range ordered {
		parts = append(parts, k+"="+vals[k])
	}
	return strings.Join(parts, "; ")
}
