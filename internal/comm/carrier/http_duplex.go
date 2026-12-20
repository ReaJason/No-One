package carrier

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"io"
	"mime"
	"net/http"
	"strings"
	"sync"
	"time"

	"noone/internal/comm/envelope"
	"noone/internal/comm/handshake"
	"noone/internal/comm/mux"
	"noone/internal/comm/ntlv"
	"noone/internal/comm/traffic"
)

const (
	// 800 KiB fits three full 256 KiB encrypted data frames plus control frames while staying
	// well under the 1 MiB outer NNEP plaintext frame limit.
	duplexBatchMaxBytes    = 800 * 1024
	duplexNonBodyBatchMax  = 2048
	duplexMaxSSEEventBytes = 8 * 1024 * 1024
	duplexReadBufferBytes  = 64 * 1024
	duplexReusableBufMax   = 512 * 1024
)

// HTTPDuplexCarrier uses authenticated in-band control frames and profile-shaped HTTP requests.
type HTTPDuplexCarrier struct {
	cfg           EndpointConfig
	routes        *EndpointRouteSelector
	profile       traffic.TrafficProfile
	customHeaders map[string]string
	customQuery   map[string]string
}

func NewHTTPDuplexCarrier(cfg EndpointConfig) (*HTTPDuplexCarrier, error) {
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
	return &HTTPDuplexCarrier{cfg: cfg, routes: routes, profile: profile, customHeaders: headers, customQuery: query}, nil
}

func (c *HTTPDuplexCarrier) Mode() handshake.TransportMode {
	return handshake.TransportHTTPDuplex
}

func (c *HTTPDuplexCarrier) controlFrame(op, channel string, frames []any, traceID [envelope.TraceIDSize]byte) ([]byte, error) {
	payload := map[string]any{"op": op, "channel": channel}
	if frames != nil {
		payload["frames"] = frames
	}
	plain, err := ntlv.EncodeMap(payload)
	if err != nil {
		return nil, err
	}
	nonce, err := envelope.MakeStatelessNonce(uint32(time.Now().Unix()))
	if err != nil {
		return nil, err
	}
	return envelope.PackFrame(c.cfg.Keys, envelope.Header{
		Mode: envelope.ModeUnaryRPC, Flags: envelope.FlagDuplex, EndpointID: c.cfg.EndpointID,
		Nonce: nonce, TraceID: traceID,
	}, plain)
}

func (c *HTTPDuplexCarrier) Dial(ctx context.Context) (mux.FrameTransport, error) {
	var channelBytes [16]byte
	if _, err := rand.Read(channelBytes[:]); err != nil {
		return nil, err
	}
	channelID := hex.EncodeToString(channelBytes[:])
	traceID, err := envelope.NewTraceID()
	if err != nil {
		return nil, err
	}
	wire, err := c.controlFrame("duplex_down", channelID, nil, traceID)
	if err != nil {
		return nil, err
	}
	downCtx, downCancel := context.WithCancel(context.Background())
	req, err := newProfileHTTPRequest(downCtx, c.routes.Pick(downCtx), c.profile, c.customHeaders, c.customQuery, wire, time.Now())
	if err != nil {
		downCancel()
		return nil, err
	}
	downClient, err := buildHTTPClient(c.cfg, false, 0)
	if err != nil {
		downCancel()
		return nil, err
	}
	upTimeout := c.cfg.Timeout
	if upTimeout <= 0 {
		upTimeout = DefaultTimeout
	}
	upClient, err := buildHTTPClient(c.cfg, true, upTimeout)
	if err != nil {
		downCancel()
		return nil, err
	}
	type dialResult struct {
		resp *http.Response
		err  error
	}
	resultCh := make(chan dialResult)
	go func() {
		resp, doErr := downClient.Do(req)
		select {
		case resultCh <- dialResult{resp: resp, err: doErr}:
		case <-downCtx.Done():
			if resp != nil && resp.Body != nil {
				_ = resp.Body.Close()
			}
		}
	}()
	dialTimeout := min(upTimeout, DefaultTimeout)
	timer := time.NewTimer(dialTimeout)
	defer timer.Stop()
	var resp *http.Response
	select {
	case result := <-resultCh:
		if result.err != nil {
			downCancel()
			return nil, classifyNetError(result.err)
		}
		resp = result.resp
	case <-timer.C:
		downCancel()
		return nil, &TransportError{Code: ErrCodeTimeout, Message: "http duplex downlink timed out waiting for streaming response headers"}
	case <-ctx.Done():
		downCancel()
		return nil, classifyNetError(ctx.Err())
	}
	if resp.StatusCode != c.profile.Response.StatusCode {
		_ = resp.Body.Close()
		downCancel()
		return nil, &TransportError{Code: ErrCodeUpgradeRejected, HTTPStatus: resp.StatusCode, Message: fmt.Sprintf("http duplex downlink rejected with HTTP %d", resp.StatusCode)}
	}
	mediaType, _, mediaErr := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if mediaErr != nil || !strings.EqualFold(mediaType, "text/event-stream") {
		_ = resp.Body.Close()
		downCancel()
		return nil, &TransportError{Code: ErrCodeUpgradeRejected, HTTPStatus: resp.StatusCode, Message: "http duplex downlink did not enter an SSE stream"}
	}
	if resp.ContentLength >= 0 {
		_ = resp.Body.Close()
		downCancel()
		return nil, &TransportError{Code: ErrCodeUpgradeRejected, HTTPStatus: resp.StatusCode, Message: fmt.Sprintf("http duplex downlink was buffered to completion (Content-Length: %d)", resp.ContentLength)}
	}
	upCtx, upCancel := context.WithCancel(context.Background())
	transport := &httpDuplexTransport{
		cfg: c.cfg, routes: c.routes, profile: c.profile, customHeaders: c.customHeaders, customQuery: c.customQuery,
		channelID: channelID, resp: resp, reader: bufio.NewReaderSize(resp.Body, duplexReadBufferBytes),
		downClient: downClient, upClient: upClient,
		downCancel: downCancel, upCtx: upCtx, upCancel: upCancel,
		upCh: make(chan uplinkItem, 128), doneCh: make(chan struct{}),
	}
	transport.wg.Add(1)
	go transport.uplinkLoop()
	return transport, nil
}

type uplinkItem struct {
	ctx   context.Context
	wire  []byte
	errCh chan error
}

type httpDuplexTransport struct {
	cfg           EndpointConfig
	routes        *EndpointRouteSelector
	profile       traffic.TrafficProfile
	customHeaders map[string]string
	customQuery   map[string]string
	channelID     string
	resp          *http.Response
	reader        *bufio.Reader
	lineBuf       bytes.Buffer
	eventBuf      bytes.Buffer
	downClient    *http.Client
	upClient      *http.Client
	downCancel    context.CancelFunc
	upCtx         context.Context
	upCancel      context.CancelFunc
	upCh          chan uplinkItem
	pending       *uplinkItem
	doneCh        chan struct{}
	closeOnce     sync.Once
	wg            sync.WaitGroup
}

func (t *httpDuplexTransport) ChannelID() string { return t.channelID }

var sseDataField = []byte("data")

func readSSEDataLine(reader *bufio.Reader, data *bytes.Buffer) (bool, error) {
	var line bytes.Buffer
	return readSSEDataLineInto(reader, &line, data)
}

func readSSEDataLineInto(reader *bufio.Reader, line, data *bytes.Buffer) (bool, error) {
	line.Reset()
	for {
		if reader.Buffered() == 0 {
			if _, err := reader.Peek(1); err != nil {
				return false, err
			}
		}
		chunk, _ := reader.Peek(reader.Buffered())
		lineEnd := bytes.IndexAny(chunk, "\r\n")
		if lineEnd < 0 {
			if data.Len()+line.Len()+len(chunk) > duplexMaxSSEEventBytes {
				return false, &TransportError{Code: ErrCodeProtocolError, Message: "http duplex SSE event exceeds encoded size limit"}
			}
			line.Write(chunk)
			_, _ = reader.Discard(len(chunk))
			continue
		}
		if data.Len()+line.Len()+lineEnd > duplexMaxSSEEventBytes {
			return false, &TransportError{Code: ErrCodeProtocolError, Message: "http duplex SSE event exceeds encoded size limit"}
		}
		line.Write(chunk[:lineEnd])
		_, _ = reader.Discard(lineEnd + 1)
		if chunk[lineEnd] == '\r' {
			if next, peekErr := reader.Peek(1); peekErr == nil && next[0] == '\n' {
				_, _ = reader.Discard(1)
			}
		}
		break
	}
	raw := line.Bytes()
	if len(raw) == 0 {
		return data.Len() > 0, nil
	}
	if raw[0] == ':' {
		return false, nil
	}
	field, value, found := bytes.Cut(raw, []byte{':'})
	if !found || !bytes.Equal(field, sseDataField) {
		return false, nil
	}
	if len(value) > 0 && value[0] == ' ' {
		value = value[1:]
	}
	if data.Len() > 0 {
		data.WriteByte('\n')
	}
	data.Write(value)
	return false, nil
}

func (t *httpDuplexTransport) ReadFrame(ctx context.Context) ([]byte, error) {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
	}
	t.eventBuf.Reset()
	for {
		complete, err := readSSEDataLineInto(t.reader, &t.lineBuf, &t.eventBuf)
		if err != nil {
			return nil, err
		}
		if !complete {
			continue
		}
		wire, decErr := t.decodeSSEFrame(t.eventBuf.Bytes())
		if t.lineBuf.Cap() > duplexReusableBufMax {
			t.lineBuf = bytes.Buffer{}
		}
		if t.eventBuf.Cap() > duplexReusableBufMax {
			t.eventBuf = bytes.Buffer{}
		}
		return wire, decErr
	}
}

func (t *httpDuplexTransport) decodeSSEFrame(data []byte) ([]byte, error) {
	if t.profile.Response.Carrier.Type == traffic.CarrierTemplate || (t.profile.Response.Carrier.Type == traffic.CarrierRawBody && t.profile.Response.Encoding != traffic.EncodingRaw) {
		wire, err := (traffic.HTTPFrameCodec{Profile: t.profile}).DecodeResponseBody(data)
		if err != nil {
			return nil, &TransportError{Code: ErrCodeProtocolError, Message: "invalid HTTPDuplex SSE payload", Err: err}
		}
		return wire, nil
	}
	dst := make([]byte, base64.RawURLEncoding.DecodedLen(len(data)))
	n, err := base64.RawURLEncoding.Decode(dst, data)
	if err != nil {
		return nil, &TransportError{Code: ErrCodeProtocolError, Message: "invalid HTTPDuplex SSE base64url payload", Err: err}
	}
	return dst[:n], nil
}

func (t *httpDuplexTransport) EnqueueFrame(ctx context.Context, wire []byte) (<-chan error, error) {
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
	item := uplinkItem{ctx: ctx, wire: append([]byte(nil), wire...), errCh: make(chan error, 1)}
	select {
	case <-t.doneCh:
		return nil, io.ErrClosedPipe
	case <-ctx.Done():
		return nil, ctx.Err()
	case t.upCh <- item:
		return item.errCh, nil
	}
}

func (t *httpDuplexTransport) WriteFrame(ctx context.Context, wire []byte) error {
	if ctx == nil {
		ctx = context.Background()
	}
	errCh, err := t.EnqueueFrame(ctx, wire)
	if err != nil {
		return err
	}
	select {
	case err := <-errCh:
		return err
	case <-t.doneCh:
		return io.ErrClosedPipe
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (t *httpDuplexTransport) batchLimit() int {
	if traffic.IsBodyCarrier(t.profile.Request.Carrier.Type) {
		return duplexBatchMaxBytes
	}
	return duplexNonBodyBatchMax
}

func (t *httpDuplexTransport) uplinkLoop() {
	defer t.wg.Done()
	for {
		var batch []uplinkItem
		var totalBytes int
	collect:
		for {
			var item uplinkItem
			switch {
			case t.pending != nil:
				item = *t.pending
				t.pending = nil
			case len(batch) == 0:
				select {
				case item = <-t.upCh:
				case <-t.doneCh:
					return
				}
			default:
				select {
				case item = <-t.upCh:
				default:
					break collect
				}
			}
			if item.ctx != nil && item.ctx.Err() != nil {
				item.errCh <- item.ctx.Err()
				continue
			}
			if len(batch) > 0 && totalBytes+len(item.wire)+5 > t.batchLimit() {
				t.pending = &item
				break collect
			}
			batch = append(batch, item)
			totalBytes += len(item.wire) + 5
		}
		if len(batch) == 0 {
			continue
		}
		err := t.postBatch(batch)
		for _, item := range batch {
			item.errCh <- err
		}
		if err != nil {
			t.failQueued(err)
			go func() { _ = t.Close() }()
			return
		}
	}
}

func (t *httpDuplexTransport) failQueued(err error) {
	if t.pending != nil {
		t.pending.errCh <- err
		t.pending = nil
	}
	for {
		select {
		case item := <-t.upCh:
			item.errCh <- err
		default:
			return
		}
	}
}

func (t *httpDuplexTransport) pickEndpoint(ctx context.Context) string {
	if t.routes != nil {
		return t.routes.Pick(ctx)
	}
	return t.cfg.Endpoint
}

func (t *httpDuplexTransport) uplinkContext() context.Context {
	if t.upCtx != nil {
		return t.upCtx
	}
	return context.Background()
}

func (t *httpDuplexTransport) batchRequestContext(batch []uplinkItem) (context.Context, context.CancelFunc) {
	base := t.uplinkContext()
	if len(batch) == 1 && batch[0].ctx != nil {
		reqCtx, cancel := context.WithCancel(base)
		stop := context.AfterFunc(batch[0].ctx, cancel)
		return reqCtx, func() {
			stop()
			cancel()
		}
	}
	return context.WithCancel(base)
}

func (t *httpDuplexTransport) postBatch(batch []uplinkItem) error {
	frames := make([]any, len(batch))
	for index, item := range batch {
		frames[index] = item.wire
	}
	traceID, err := envelope.NewTraceID()
	if err != nil {
		return err
	}
	plain, err := ntlv.EncodeMap(map[string]any{"op": "duplex_up", "channel": t.channelID, "frames": frames})
	if err != nil {
		return err
	}
	nonce, err := envelope.MakeStatelessNonce(uint32(time.Now().Unix()))
	if err != nil {
		return err
	}
	wire, err := envelope.PackFrame(t.cfg.Keys, envelope.Header{
		Mode: envelope.ModeUnaryRPC, Flags: envelope.FlagDuplex, EndpointID: t.cfg.EndpointID, Nonce: nonce, TraceID: traceID,
	}, plain)
	if err != nil {
		return err
	}
	reqCtx, cancelReq := t.batchRequestContext(batch)
	defer cancelReq()
	req, err := newProfileHTTPRequest(reqCtx, t.pickEndpoint(reqCtx), t.profile, t.customHeaders, t.customQuery, wire, time.Now())
	if err != nil {
		return err
	}
	resp, err := t.upClient.Do(req)
	if err != nil {
		return classifyNetError(err)
	}
	defer resp.Body.Close()
	var body io.Reader = resp.Body
	if strings.EqualFold(strings.TrimSpace(resp.Header.Get("Content-Encoding")), "gzip") {
		compressed, gzipErr := gzip.NewReader(io.LimitReader(resp.Body, int64(t.profile.MaxEncodedResponseBodyBytes())+1))
		if gzipErr != nil {
			return &TransportError{Code: ErrCodeProtocolError, Message: "invalid gzip response", Err: gzipErr}
		}
		defer compressed.Close()
		body = compressed
	}
	limited, err := io.ReadAll(io.LimitReader(body, int64(t.profile.MaxEncodedResponseBodyBytes())+1))
	if err != nil {
		return classifyNetError(err)
	}
	if len(limited) > t.profile.MaxEncodedResponseBodyBytes() {
		return &TransportError{Code: ErrCodeResponseTooLarge, HTTPStatus: resp.StatusCode, Message: "response exceeds configured carrier limit"}
	}
	ackWire, err := (traffic.HTTPFrameCodec{Profile: t.profile}).DecodeResponse(traffic.FrameResponse{
		StatusCode: resp.StatusCode, Headers: resp.Header, Body: limited, Cookies: resp.Cookies(),
	})
	if err != nil {
		code := ErrCodeProtocolError
		if resp.StatusCode != t.profile.Response.StatusCode {
			code = ErrCodeHTTPStatus
		}
		return &TransportError{Code: code, HTTPStatus: resp.StatusCode, Message: "invalid HTTPDuplex uplink response", Err: err}
	}
	header, plain, err := envelope.UnpackFrame(t.cfg.Keys, ackWire, envelope.UnpackOptions{ExpectResponse: true, NowUnix: uint32(time.Now().Unix())})
	if err != nil {
		return &TransportError{Code: ErrCodeProtocolError, HTTPStatus: resp.StatusCode, Message: "invalid HTTPDuplex acknowledgement", Err: err}
	}
	if header.Mode != envelope.ModeUnaryRPC || header.StreamID != 0 || header.Flags != envelope.FlagResponse|envelope.FlagDuplex || header.TraceID != traceID {
		return &TransportError{Code: ErrCodeProtocolError, HTTPStatus: resp.StatusCode, Message: "HTTPDuplex acknowledgement header mismatch"}
	}
	ack, err := ntlv.DecodeMap(plain)
	if err != nil {
		return &TransportError{Code: ErrCodeProtocolError, HTTPStatus: resp.StatusCode, Message: "invalid HTTPDuplex acknowledgement payload", Err: err}
	}
	status, ok := ntlv.GetString(ack, "status")
	if !ok || status != "ok" {
		return &TransportError{Code: ErrCodeProtocolError, HTTPStatus: resp.StatusCode, Message: "HTTPDuplex acknowledgement was not accepted"}
	}
	return nil
}

func (t *httpDuplexTransport) Close() error {
	t.closeOnce.Do(func() {
		close(t.doneCh)
		if t.upCancel != nil {
			t.upCancel()
		}
		if t.downCancel != nil {
			t.downCancel()
		}
		if t.resp != nil && t.resp.Body != nil {
			_ = t.resp.Body.Close()
		}
		if t.upClient != nil {
			t.upClient.CloseIdleConnections()
		}
		if t.downClient != nil {
			t.downClient.CloseIdleConnections()
		}
	})
	t.wg.Wait()
	return nil
}
