package carrier

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"io"
	"math"
	"mime"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"noone/internal/comm/envelope"
	"noone/internal/comm/handshake"
	"noone/internal/comm/netdial"
	"noone/internal/comm/ntlv"
	"noone/internal/comm/traffic"
)

const (
	duplexBatchMaxBytes             = 800 * 1024
	duplexNonBodyBatchMax           = 2048
	duplexMaxSSEEventBytes          = 8 * 1024 * 1024
	duplexReadBufferBytes           = 64 * 1024
	duplexReusableBufMax            = 512 * 1024
	duplexDefaultConcurrency        = 2
	duplexMaxConcurrency            = 4
	duplexChannelTokenSize          = 16
	duplexUplinkHeaderSize          = duplexChannelTokenSize + 8 // 16B ChannelToken + 8B BatchSeq BE
	duplexCloseBatchSeq      uint64 = math.MaxUint64
)

// HTTPDuplexCarrier implements NNEP/3.0 zero-double-encryption binary pipelined HTTPDuplex.
type HTTPDuplexCarrier struct {
	cfg           EndpointConfig
	routes        *EndpointRouteSelector
	stack         *netdial.EndpointStack
	ownsStack     bool
	profile       traffic.TrafficProfile
	customHeaders map[string]string
	customQuery   map[string]string
	concurrency   int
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
	stack, owned, err := resolveEndpointStack(cfg)
	if err != nil {
		return nil, err
	}
	conc := cfg.DuplexConcurrency
	if conc <= 0 {
		conc = duplexDefaultConcurrency
	}
	if conc > duplexMaxConcurrency {
		conc = duplexMaxConcurrency
	}
	return &HTTPDuplexCarrier{
		cfg:           cfg,
		routes:        routes,
		stack:         stack,
		ownsStack:     owned,
		profile:       profile,
		customHeaders: headers,
		customQuery:   query,
		concurrency:   conc,
	}, nil
}

func (c *HTTPDuplexCarrier) Mode() handshake.TransportMode {
	return handshake.TransportHTTPDuplex
}

func (c *HTTPDuplexCarrier) MaxFrameBytes() int {
	if !traffic.IsBodyCarrier(c.profile.Request.Carrier.Type) {
		return duplexNonBodyBatchMax
	}
	return envelope.MaxFramePayloadBytes
}

func makeChannelToken(magic [envelope.MagicSize]byte) ([duplexChannelTokenSize]byte, error) {
	var token [duplexChannelTokenSize]byte
	token[0] = magic[0]
	token[1] = magic[1]
	token[2] = 0x3F
	token[3] = 0x40
	if _, err := rand.Read(token[4:]); err != nil {
		return token, err
	}
	return token, nil
}

func (c *HTTPDuplexCarrier) Dial(ctx context.Context) (*DialedStream, error) {
	token, err := makeChannelToken(c.cfg.Keys.Magic)
	if err != nil {
		return nil, err
	}
	channelHex := hex.EncodeToString(token[:])

	var clientSalt [envelope.SessionSaltSize]byte
	if _, err := rand.Read(clientSalt[:]); err != nil {
		return nil, err
	}
	traceID, err := envelope.NewTraceID()
	if err != nil {
		return nil, err
	}
	effSuites := effectivePreferredSuites(c.cfg.PreferredSuites)
	suiteBytes := make([]byte, len(effSuites))
	for i, s := range effSuites {
		suiteBytes[i] = byte(s)
	}
	rawBinary := c.profile.Response.Carrier.Type == traffic.CarrierRawBody && c.profile.Response.Encoding == traffic.EncodingRaw

	plain, err := ntlv.EncodeMap(map[string]any{
		"op":          "duplex_open",
		"channel":     channelHex,
		"suites":      suiteBytes,
		"client_salt": clientSalt[:],
		"raw_binary":  rawBinary,
	})
	if err != nil {
		return nil, err
	}
	nonce, err := envelope.MakeStatelessNonce(uint32(time.Now().Unix()))
	if err != nil {
		return nil, err
	}
	openWire, err := envelope.PackFrame(c.cfg.Keys, envelope.Header{
		Mode:        envelope.ModeUnaryRPC,
		Flags:       envelope.FlagDuplex,
		CipherSuite: effSuites[0],
		EndpointID:  c.cfg.EndpointID,
		Nonce:       nonce,
		TraceID:     traceID,
	}, plain)
	if err != nil {
		return nil, err
	}

	downCtx, downCancel := context.WithCancel(context.Background())
	req, err := newProfileHTTPRequest(downCtx, c.routes.Pick(downCtx), c.profile, c.customHeaders, c.customQuery, openWire, time.Now())
	if err != nil {
		downCancel()
		return nil, err
	}
	downClient := c.stack.HTTPClient(false)
	upClient := c.stack.HTTPClient(true)
	upTimeout := c.cfg.Timeout
	if upTimeout <= 0 {
		upTimeout = DefaultTimeout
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

	if resp.StatusCode != c.profile.Response.StatusCode && resp.StatusCode != http.StatusOK {
		_ = resp.Body.Close()
		downCancel()
		return nil, &TransportError{Code: ErrCodeUpgradeRejected, HTTPStatus: resp.StatusCode, Message: fmt.Sprintf("http duplex downlink rejected with HTTP %d", resp.StatusCode)}
	}
	if resp.ContentLength >= 0 {
		_ = resp.Body.Close()
		downCancel()
		return nil, &TransportError{Code: ErrCodeUpgradeRejected, HTTPStatus: resp.StatusCode, Message: fmt.Sprintf("http duplex downlink was buffered to completion (Content-Length: %d)", resp.ContentLength)}
	}

	mediaType, _, mediaErr := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	isBinaryStream := mediaErr == nil && strings.EqualFold(mediaType, "application/octet-stream")
	isSSEStream := mediaErr == nil && strings.EqualFold(mediaType, "text/event-stream")
	if !isBinaryStream && !isSSEStream {
		_ = resp.Body.Close()
		downCancel()
		return nil, &TransportError{Code: ErrCodeUpgradeRejected, HTTPStatus: resp.StatusCode, Message: fmt.Sprintf("http duplex downlink returned unsupported Content-Type %q", resp.Header.Get("Content-Type"))}
	}

	reader := bufio.NewReaderSize(resp.Body, duplexReadBufferBytes)

	var onClose func()
	if c.ownsStack {
		onClose = c.stack.CloseIdleConnections
	}
	upCtx, upCancel := context.WithCancel(context.Background())
	transport := &httpDuplexTransport{
		cfg:            c.cfg,
		routes:         c.routes,
		profile:        c.profile,
		customHeaders:  c.customHeaders,
		customQuery:    c.customQuery,
		channelToken:   token,
		channelID:      channelHex,
		binaryDownlink: isBinaryStream,
		resp:           resp,
		reader:         reader,
		upClient:       upClient,
		upTimeout:      upTimeout,
		concurrency:    c.concurrency,
		downCancel:     downCancel,
		upCtx:          upCtx,
		upCancel:       upCancel,
		onClose:        onClose,
		upCh:           make(chan uplinkItem, 256),
		doneCh:         make(chan struct{}),
	}

	// Read the initial 64B+ stateless ModeHandshake|FlagResponse frame with caller ctx cancellation.
	stopWatch := context.AfterFunc(ctx, func() {
		_ = resp.Body.Close()
		downCancel()
	})
	var firstFrame []byte
	if isBinaryStream {
		firstFrame, err = readRawStatelessFrame(reader)
	} else {
		firstFrame, err = transport.readSSEFrame()
	}
	stopWatch()
	if err != nil {
		_ = resp.Body.Close()
		downCancel()
		upCancel()
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, classifyNetError(ctxErr)
		}
		return nil, classifyNetError(err)
	}

	codec, suite, err := completeSessionOpenResponse(c.cfg.Keys, firstFrame, clientSalt, traceID, c.cfg.PreferredSuites, time.Now())
	if err != nil {
		_ = resp.Body.Close()
		downCancel()
		upCancel()
		return nil, err
	}

	transport.wg.Add(1)
	go transport.uplinkLoop()

	return &DialedStream{
		Transport: transport,
		Codec:     codec,
		Suite:     suite,
	}, nil
}

func readRawStatelessFrame(r *bufio.Reader) ([]byte, error) {
	var hdrBuf [envelope.HeaderSize]byte
	if _, err := io.ReadFull(r, hdrBuf[:]); err != nil {
		return nil, err
	}
	hdr, err := envelope.DecodeHeader(hdrBuf[:])
	if err != nil {
		return nil, err
	}
	if hdr.PayloadLen > envelope.MaxFramePayloadBytes {
		return nil, &TransportError{Code: ErrCodeProtocolError, Message: "http duplex handshake payload exceeds 1 MiB"}
	}
	frame := make([]byte, envelope.MinFrameSize+int(hdr.PayloadLen))
	copy(frame[:envelope.HeaderSize], hdrBuf[:])
	if _, err := io.ReadFull(r, frame[envelope.HeaderSize:]); err != nil {
		return nil, err
	}
	return frame, nil
}

func readRawSessionFrame(r *bufio.Reader) ([]byte, error) {
	var hdrBuf [envelope.SessionHeaderSize]byte
	if _, err := io.ReadFull(r, hdrBuf[:]); err != nil {
		return nil, err
	}
	hdr, err := envelope.DecodeSessionHeader(hdrBuf[:])
	if err != nil {
		return nil, err
	}
	if hdr.PayloadLen > envelope.MaxFramePayloadBytes {
		return nil, &TransportError{Code: ErrCodeProtocolError, Message: "http duplex session frame exceeds 1 MiB"}
	}
	frame := make([]byte, envelope.SessionMinFrameSize+int(hdr.PayloadLen))
	copy(frame[:envelope.SessionHeaderSize], hdrBuf[:])
	if _, err := io.ReadFull(r, frame[envelope.SessionHeaderSize:]); err != nil {
		return nil, err
	}
	return frame, nil
}

type uplinkItem struct {
	ctx   context.Context
	wire  []byte
	errCh chan error
}

type httpDuplexTransport struct {
	cfg            EndpointConfig
	routes         *EndpointRouteSelector
	profile        traffic.TrafficProfile
	customHeaders  map[string]string
	customQuery    map[string]string
	channelToken   [duplexChannelTokenSize]byte
	channelID      string
	binaryDownlink bool
	resp           *http.Response
	reader         *bufio.Reader
	lineBuf        bytes.Buffer
	eventBuf       bytes.Buffer
	upClient       *http.Client
	upTimeout      time.Duration
	concurrency    int
	downCancel     context.CancelFunc
	upCtx          context.Context
	upCancel       context.CancelFunc
	onClose        func()
	upCh           chan uplinkItem
	pending        *uplinkItem
	nextBatchSeq   atomic.Uint64
	doneCh         chan struct{}
	closeOnce      sync.Once
	wg             sync.WaitGroup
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

func (t *httpDuplexTransport) readSSEFrame() ([]byte, error) {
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

func (t *httpDuplexTransport) ReadFrame(ctx context.Context) ([]byte, error) {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
	}
	if t.binaryDownlink {
		return readRawSessionFrame(t.reader)
	}
	return t.readSSEFrame()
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
	sem := make(chan struct{}, t.concurrency)
	var inflight sync.WaitGroup
	defer inflight.Wait()

	for {
		var batch []uplinkItem
		totalBytes := duplexUplinkHeaderSize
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
			if len(batch) > 0 && totalBytes+len(item.wire) > t.batchLimit() {
				t.pending = &item
				break collect
			}
			batch = append(batch, item)
			totalBytes += len(item.wire)
		}
		if len(batch) == 0 {
			continue
		}

		// Acquire pipeline concurrency slot before assigning BatchSeq so in-flight
		// batches stay well inside the endpoint's capacity-8 reorder window.
		select {
		case sem <- struct{}{}:
		case <-t.doneCh:
			for _, item := range batch {
				item.errCh <- io.ErrClosedPipe
			}
			return
		}

		batchSeq := t.nextBatchSeq.Add(1) - 1
		if batchSeq >= duplexCloseBatchSeq-1 {
			<-sem
			for _, item := range batch {
				item.errCh <- io.ErrClosedPipe
			}
			go func() { _ = t.Close() }()
			return
		}
		batchCopy := batch
		inflight.Add(1)
		go func() {
			defer func() {
				<-sem
				inflight.Done()
			}()
			err := t.postBinaryBatch(batchSeq, batchCopy)
			for _, item := range batchCopy {
				item.errCh <- err
			}
			if err != nil {
				go func() { _ = t.Close() }()
			}
		}()
	}
}

func (t *httpDuplexTransport) pickEndpoint(ctx context.Context) string {
	if t.routes != nil {
		return t.routes.Pick(ctx)
	}
	return t.cfg.Endpoint
}

func (t *httpDuplexTransport) postBinaryBatch(batchSeq uint64, batch []uplinkItem) error {
	totalLen := duplexUplinkHeaderSize
	for _, item := range batch {
		totalLen += len(item.wire)
	}
	payload := make([]byte, totalLen)
	copy(payload[:duplexChannelTokenSize], t.channelToken[:])
	binary.BigEndian.PutUint64(payload[duplexChannelTokenSize:duplexUplinkHeaderSize], batchSeq)
	off := duplexUplinkHeaderSize
	for _, item := range batch {
		off += copy(payload[off:], item.wire)
	}

	reqCtx, cancelReq := context.WithTimeout(t.upCtx, t.upTimeout)
	defer cancelReq()
	req, err := newProfileHTTPRequest(reqCtx, t.pickEndpoint(reqCtx), t.profile, t.customHeaders, t.customQuery, payload, time.Now())
	if err != nil {
		return err
	}
	resp, err := t.upClient.Do(req)
	if err != nil {
		return classifyNetError(err)
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	_ = resp.Body.Close()

	if resp.StatusCode != t.profile.Response.StatusCode && resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusNoContent {
		return &TransportError{
			Code:       ErrCodeHTTPStatus,
			HTTPStatus: resp.StatusCode,
			Message:    fmt.Sprintf("HTTPDuplex binary uplink rejected with HTTP %d", resp.StatusCode),
		}
	}
	return nil
}

func (t *httpDuplexTransport) sendCloseMarker() {
	if t.upClient == nil {
		return
	}
	var marker [duplexUplinkHeaderSize]byte
	copy(marker[:duplexChannelTokenSize], t.channelToken[:])
	binary.BigEndian.PutUint64(marker[duplexChannelTokenSize:duplexUplinkHeaderSize], duplexCloseBatchSeq)

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	req, err := newProfileHTTPRequest(ctx, t.pickEndpoint(ctx), t.profile, t.customHeaders, t.customQuery, marker[:], time.Now())
	if err != nil {
		return
	}
	resp, err := t.upClient.Do(req)
	if err == nil && resp != nil {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1024))
		_ = resp.Body.Close()
	}
}

func (t *httpDuplexTransport) Close() error {
	t.closeOnce.Do(func() {
		close(t.doneCh)
		if t.upCancel != nil {
			t.upCancel()
		}
		go t.sendCloseMarker()
		if t.downCancel != nil {
			t.downCancel()
		}
		if t.resp != nil && t.resp.Body != nil {
			_ = t.resp.Body.Close()
		}
	})
	t.wg.Wait()
	if t.onClose != nil {
		t.onClose()
	}
	return nil
}
