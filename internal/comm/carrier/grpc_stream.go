package carrier

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"noone/internal/comm/envelope"
	"noone/internal/comm/handshake"
	"noone/internal/comm/netdial"
	"noone/internal/comm/relay"
	"noone/internal/comm/tlsfp"
)

const (
	LPMFlagData         byte = 0x00
	LPMFlagTrailer      byte = 0x80
	grpcReadBufferBytes      = 64 * 1024
)

func WriteLPMFrame(w io.Writer, flag byte, payload []byte) error {
	combined := encodeLPMFrame(flag, payload)
	_, err := w.Write(combined)
	return err
}

func encodeLPMFrame(flag byte, payload []byte) []byte {
	out := make([]byte, 5+len(payload))
	out[0] = flag
	binary.BigEndian.PutUint32(out[1:5], uint32(len(payload)))
	copy(out[5:], payload)
	return out
}

func ReadLPMFrame(r io.Reader, maxLen int) (byte, []byte, error) {
	var hdr [5]byte
	if _, err := io.ReadFull(r, hdr[:]); err != nil {
		return 0, nil, err
	}
	flag := hdr[0]
	length := int(binary.BigEndian.Uint32(hdr[1:5]))
	if length < 0 || length > maxLen {
		return 0, nil, &TransportError{Code: ErrCodeProtocolError, Message: fmt.Sprintf("grpc LPM frame length %d exceeds limit %d", length, maxLen)}
	}
	payload := make([]byte, length)
	if length > 0 {
		if _, err := io.ReadFull(r, payload); err != nil {
			return 0, nil, err
		}
	}
	return flag, payload, nil
}

// GRPCStreamCarrier implements native HTTP/2 bidirectional 5B LPM streaming (application/grpc+nnep)
// as well as gRPC-Web trailer-framed streaming (application/grpc-web+nnep).
type GRPCStreamCarrier struct {
	cfg           EndpointConfig
	routes        *EndpointRouteSelector
	stack         *netdial.EndpointStack
	ownsStack     bool
	grpcWeb       bool
	customHeaders map[string]string
	customQuery   map[string]string
	relayRuntime  *relay.Runtime
}

func NewGRPCStreamCarrier(cfg EndpointConfig, grpcWeb bool) (*GRPCStreamCarrier, error) {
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
	routes, err := NewEndpointRouteSelector(cfg.Endpoint, cfg.OperationURLs, cfg.UploadURLs, cfg.RouteStrategy)
	if err != nil {
		return nil, err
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
	return &GRPCStreamCarrier{
		cfg:           cfg,
		routes:        routes,
		stack:         stack,
		ownsStack:     owned,
		grpcWeb:       grpcWeb,
		customHeaders: headers,
		customQuery:   query,
		relayRuntime:  relayRuntime,
	}, nil
}

func (c *GRPCStreamCarrier) Mode() handshake.TransportMode {
	return handshake.TransportGRPC
}

func (c *GRPCStreamCarrier) MaxFrameBytes() int {
	return envelope.MaxFramePayloadBytes
}

func (c *GRPCStreamCarrier) Dial(ctx context.Context) (*DialedStream, error) {
	rawTarget := c.routes.Pick(ctx)
	baseURL, err := parseHTTPEndpointURL(rawTarget)
	if err != nil {
		return nil, err
	}
	now := time.Now()
	authVal, err := buildUpgradeAuthValue(c.cfg.Keys, c.cfg.EndpointID, primaryCipherSuite(c.cfg.PreferredSuites), now)
	if err != nil {
		return nil, err
	}
	openWire, clientSalt, traceID, err := buildSessionOpenFrame(c.cfg.Keys, c.cfg.EndpointID, c.cfg.PreferredSuites, c.cfg.LocalMuxHello, c.cfg.PolicyPayload, now)
	if err != nil {
		return nil, err
	}
	openLPM := encodeLPMFrame(LPMFlagData, openWire)
	client := c.stack.HTTPClient(true)

	var (
		resp   *http.Response
		pw     *io.PipeWriter
		cancel context.CancelFunc
	)
	for relayAttempt := 0; ; relayAttempt++ {
		var lease *relay.Lease
		var mutation relay.RequestMutation
		if c.relayRuntime != nil {
			lease, err = c.relayRuntime.Acquire(ctx)
			if err != nil {
				return nil, classifyNetError(err)
			}
			rctx := relay.RequestContext{
				TargetURL:   rawTarget,
				Method:      http.MethodPost,
				SiteHeaders: c.customHeaders,
				SiteQuery:   c.customQuery,
				Attempt:     relayAttempt,
			}
			prepared, bErr := c.relayRuntime.BeforeRequest(ctx, rctx)
			if bErr != nil {
				lease.Release()
				return nil, bErr
			}
			rctx.Body = openLPM
			mutation, bErr = c.relayRuntime.FinalizeRequest(ctx, rctx, prepared)
			if bErr != nil {
				lease.Release()
				return nil, bErr
			}
		}

		u := *baseURL
		q := u.Query()
		hdrs := http.Header{}
		applyProfileGateHeadersAndQuery(hdrs, q, c.cfg)
		applyStickyCookiesToHeader(hdrs, &u, c.stack)
		applyRelayMutationToHeadersAndQuery(hdrs, q, mutation)
		hdrs.Set(UpgradeAuthHeader, authVal)
		if c.grpcWeb {
			hdrs.Set("Content-Type", ContentTypeGRPCWeb)
			hdrs.Set("Accept", ContentTypeGRPCWeb)
		} else {
			hdrs.Set("Content-Type", ContentTypeGRPC)
			hdrs.Set("TE", "trailers")
		}
		u.RawQuery = q.Encode()

		tlsfp.EnsureRequestUserAgent(hdrs, c.stack.UAFamily())

		var pr *io.PipeReader
		pr, pw = io.Pipe()
		bodyReader := io.MultiReader(bytes.NewReader(openLPM), pr)
		var reqCtx context.Context
		reqCtx, cancel = context.WithCancel(context.Background())
		req, reqErr := http.NewRequestWithContext(reqCtx, http.MethodPost, u.String(), bodyReader)
		if reqErr != nil {
			cancel()
			_ = pw.Close()
			lease.Release()
			return nil, reqErr
		}
		req.Header = hdrs

		type dialRes struct {
			resp *http.Response
			err  error
		}
		resCh := make(chan dialRes)
		go func() {
			r, doErr := client.Do(req)
			select {
			case resCh <- dialRes{resp: r, err: doErr}:
			case <-reqCtx.Done():
				if r != nil && r.Body != nil {
					_ = r.Body.Close()
				}
			}
		}()

		select {
		case res := <-resCh:
			if res.err != nil {
				cancel()
				_ = pw.Close()
				lease.Release()
				return nil, classifyNetError(res.err)
			}
			resp = res.resp
		case <-ctx.Done():
			cancel()
			_ = pw.Close()
			lease.Release()
			return nil, classifyNetError(ctx.Err())
		}

		if c.stack != nil && c.stack.StickyCookies() != nil {
			c.stack.StickyCookies().ObserveResponse(req.URL, resp)
		}
		var afterErr error
		if c.relayRuntime != nil {
			afterErr = c.relayRuntime.AfterResponse(ctx, relay.ResponseContext{
				TargetURL:  rawTarget,
				StatusCode: resp.StatusCode,
				Headers:    resp.Header,
				Cookies:    resp.Cookies(),
			})
		}
		// Release serial lease immediately after response headers so streaming reads never deadlock.
		lease.Release()

		if resp.StatusCode != http.StatusOK {
			_ = resp.Body.Close()
			cancel()
			_ = pw.Close()
			if c.relayRuntime != nil {
				if retry, backoff := c.relayRuntime.ShouldRetry(relayAttempt, resp.StatusCode, nil); retry {
					c.relayRuntime.ResetSession()
					if sErr := sleepWithContext(ctx, backoff); sErr != nil {
						return nil, classifyNetError(sErr)
					}
					continue
				}
			}
			return nil, &TransportError{
				Code:       ErrCodeUpgradeRejected,
				HTTPStatus: resp.StatusCode,
				Message:    fmt.Sprintf("grpc stream rejected with HTTP %d", resp.StatusCode),
			}
		}
		if afterErr != nil {
			_ = resp.Body.Close()
			cancel()
			_ = pw.Close()
			return nil, afterErr
		}
		break
	}
	if !c.grpcWeb && resp.ProtoMajor < 2 {
		cancel()
		_ = pw.Close()
		_ = resp.Body.Close()
		return nil, &TransportError{
			Code:       ErrCodeUpgradeRejected,
			HTTPStatus: resp.StatusCode,
			Message:    "native grpc stream requires HTTP/2",
		}
	}

	var onClose func()
	if c.ownsStack {
		onClose = c.stack.CloseIdleConnections
	}
	tr := &grpcFrameTransport{
		resp:    resp,
		reader:  bufio.NewReaderSize(resp.Body, grpcReadBufferBytes),
		pw:      pw,
		cancel:  cancel,
		grpcWeb: c.grpcWeb,
		onClose: onClose,
	}

	stopWatch := context.AfterFunc(ctx, func() {
		_ = tr.Close()
	})
	respWire, err := tr.ReadFrame(ctx)
	stopWatch()
	if err != nil {
		_ = tr.Close()
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, classifyNetError(ctxErr)
		}
		return nil, classifyNetError(err)
	}
	res, err := completeSessionOpenResponse(c.cfg.Keys, respWire, clientSalt, traceID, c.cfg.PreferredSuites, time.Now())
	if err != nil {
		_ = tr.Close()
		return nil, err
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

type grpcFrameTransport struct {
	resp      *http.Response
	reader    *bufio.Reader
	pw        *io.PipeWriter
	cancel    context.CancelFunc
	grpcWeb   bool
	onClose   func()
	writeMu   sync.Mutex
	closeOnce sync.Once
}

func (t *grpcFrameTransport) ReadFrame(ctx context.Context) ([]byte, error) {
	maxLen := envelope.MinFrameSize + envelope.MaxFramePayloadBytes
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	flag, payload, err := ReadLPMFrame(t.reader, maxLen)
	if err != nil {
		if errors.Is(err, io.EOF) && !t.grpcWeb {
			if st := strings.TrimSpace(t.resp.Trailer.Get("grpc-status")); st != "" && st != "0" {
				return nil, &TransportError{Code: ErrCodeProtocolError, Message: fmt.Sprintf("grpc-status %s", st)}
			}
		}
		return nil, err
	}
	if (flag & LPMFlagTrailer) != 0 {
		if err := checkGRPCWebTrailers(payload); err != nil {
			return nil, err
		}
		return nil, io.EOF
	}
	if flag != LPMFlagData {
		return nil, &TransportError{Code: ErrCodeProtocolError, Message: fmt.Sprintf("unsupported grpc LPM flag 0x%02x", flag)}
	}
	return payload, nil
}

func (t *grpcFrameTransport) ReadFrameSlab(ctx context.Context) (*envelope.Slab, []byte, error) {
	maxLen := envelope.SessionMinFrameSize + envelope.MaxFramePayloadBytes
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	var hdr [5]byte
	if _, err := io.ReadFull(t.reader, hdr[:]); err != nil {
		if errors.Is(err, io.EOF) && !t.grpcWeb {
			if st := strings.TrimSpace(t.resp.Trailer.Get("grpc-status")); st != "" && st != "0" {
				return nil, nil, &TransportError{Code: ErrCodeProtocolError, Message: fmt.Sprintf("grpc-status %s", st)}
			}
		}
		return nil, nil, err
	}
	flag := hdr[0]
	length := int(binary.BigEndian.Uint32(hdr[1:5]))
	if length < 0 || length > maxLen {
		return nil, nil, &TransportError{Code: ErrCodeProtocolError, Message: fmt.Sprintf("grpc LPM frame length %d exceeds limit %d", length, maxLen)}
	}
	if (flag & LPMFlagTrailer) != 0 {
		payload := make([]byte, length)
		if length > 0 {
			if _, err := io.ReadFull(t.reader, payload); err != nil {
				return nil, nil, err
			}
		}
		if err := checkGRPCWebTrailers(payload); err != nil {
			return nil, nil, err
		}
		return nil, nil, io.EOF
	}
	if flag != LPMFlagData {
		return nil, nil, &TransportError{Code: ErrCodeProtocolError, Message: fmt.Sprintf("unsupported grpc LPM flag 0x%02x", flag)}
	}
	if length < envelope.SessionMinFrameSize {
		return nil, nil, envelope.ErrTruncatedSessionFrame
	}
	payloadLen := length - envelope.SessionMinFrameSize
	slab := envelope.AcquireSlab(payloadLen)
	frame := slab.FrameSlice(payloadLen)
	if _, err := io.ReadFull(t.reader, frame); err != nil {
		slab.Release()
		return nil, nil, err
	}
	return slab, frame, nil
}

func (t *grpcFrameTransport) WriteFrame(ctx context.Context, wire []byte) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	t.writeMu.Lock()
	defer t.writeMu.Unlock()
	return WriteLPMFrame(t.pw, LPMFlagData, wire)
}

func (t *grpcFrameTransport) Close() error {
	t.closeOnce.Do(func() {
		_ = t.pw.Close()
		_ = t.resp.Body.Close()
		t.cancel()
		if t.onClose != nil {
			t.onClose()
		}
	})
	return nil
}

func checkGRPCWebTrailers(raw []byte) error {
	for line := range bytes.SplitSeq(raw, []byte("\n")) {
		trimmed := strings.TrimSpace(string(line))
		if trimmed == "" {
			continue
		}
		parts := strings.SplitN(trimmed, ":", 2)
		if len(parts) != 2 {
			continue
		}
		if strings.EqualFold(strings.TrimSpace(parts[0]), "grpc-status") {
			code := strings.TrimSpace(parts[1])
			if code != "" && code != "0" {
				return &TransportError{Code: ErrCodeProtocolError, Message: fmt.Sprintf("grpc-web status %s", code)}
			}
		}
	}
	return nil
}
