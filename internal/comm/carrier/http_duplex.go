package carrier

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"math"
	"mime"
	"net"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"noone/internal/comm/envelope"
	"noone/internal/comm/handshake"
	"noone/internal/comm/netdial"
	"noone/internal/comm/ntlv"
	"noone/internal/comm/relay"
	"noone/internal/comm/traffic"
)

const (
	duplexBatchMaxBytes                    = 1024 * 1024
	duplexBase64BatchMaxBytes              = 720 * 1024
	duplexHexBatchMaxBytes                 = 384 * 1024
	duplexNonBodyBatchMax                  = 2048
	duplexMaxSSEEventBytes                 = 8 * 1024 * 1024
	duplexReadBufferBytes                  = 64 * 1024
	duplexReusableBufMax                   = 512 * 1024
	duplexDefaultConcurrency               = 14
	duplexNonBodyDefaultConcurrency        = 4
	duplexMaxConcurrency                   = 16
	duplexSeqWindowCap                     = 18
	duplexLBSeqWindowCap                   = 2
	duplexCoalesceIdleWindow               = 1 * time.Millisecond
	duplexCoalesceMaxWindow                = 4 * time.Millisecond
	duplexBulkFrameMinBytes                = 4096 + envelope.SessionMinFrameSize
	duplexChannelTokenSize                 = envelope.DuplexChannelIDSize
	duplexUplinkHeaderSize                 = envelope.DuplexUplinkHeaderSize // 52B opaque uplink header
	duplexCloseBatchSeq             uint64 = math.MaxUint64
	duplexDefaultGraceTimeout              = 30 * time.Second
	maxLBDuplexDialAttempts                = 6
	maxLBDuplexUplinkAttempts              = 12
	minLBDuplexUplinkBurst                 = 6
	maxLBDuplexUplinkBurst                 = 8
)

// HTTPDuplexCarrier implements NNEP/5.0 opaque binary pipelined HTTPDuplex.
type HTTPDuplexCarrier struct {
	cfg           EndpointConfig
	routes        *EndpointRouteSelector
	stack         *netdial.EndpointStack
	ownsStack     bool
	profile       traffic.TrafficProfile
	customHeaders map[string]string
	customQuery   map[string]string
	concurrency   int
	relayRuntime  *relay.Runtime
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
		if traffic.IsBodyCarrier(profile.Request.Carrier.Type) {
			conc = duplexDefaultConcurrency
		} else {
			conc = duplexNonBodyDefaultConcurrency
		}
	}
	if conc > duplexMaxConcurrency {
		conc = duplexMaxConcurrency
	}
	relayRuntime, err := buildRelayRuntime(cfg, stack, headers, query, true)
	if err != nil {
		if owned {
			stack.Close()
		}
		return nil, err
	}
	if relayRuntime != nil && relayRuntime.IsSerial() {
		conc = 1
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
		relayRuntime:  relayRuntime,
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

func makeChannelToken() ([duplexChannelTokenSize]byte, error) {
	var token [duplexChannelTokenSize]byte
	if _, err := rand.Read(token[:]); err != nil {
		return token, err
	}
	return token, nil
}

func (c *HTTPDuplexCarrier) Dial(ctx context.Context) (*DialedStream, error) {
	var lastErr error
	for attempt := range maxLBDuplexDialAttempts {
		stream, retryable, err := c.dialOnce(ctx)
		if err == nil {
			return stream, nil
		}
		lastErr = err
		if !retryable || ctx.Err() != nil || attempt+1 >= maxLBDuplexDialAttempts {
			return nil, err
		}
		if c.stack != nil && c.stack.StickyCookies() != nil {
			c.stack.StickyCookies().Reset()
		}
	}
	return nil, lastErr
}

func (c *HTTPDuplexCarrier) effectiveGraceTimeout() time.Duration {
	if c.cfg.DuplexGraceTimeout < 0 {
		return 0
	}
	if c.cfg.DuplexGraceTimeout > 0 {
		return c.cfg.DuplexGraceTimeout
	}
	return duplexDefaultGraceTimeout
}

func (c *HTTPDuplexCarrier) dialOnce(ctx context.Context) (*DialedStream, bool, error) {
	token, err := makeChannelToken()
	if err != nil {
		return nil, false, err
	}
	channelHex := hex.EncodeToString(token[:])

	var clientSalt [envelope.SessionSaltSize]byte
	if _, err := rand.Read(clientSalt[:]); err != nil {
		return nil, false, err
	}
	traceID, err := envelope.NewTraceID()
	if err != nil {
		return nil, false, err
	}
	effSuites := effectivePreferredSuites(c.cfg.PreferredSuites)
	suiteBytes := make([]byte, len(effSuites))
	for i, s := range effSuites {
		suiteBytes[i] = byte(s)
	}
	rawBinary := c.profile.Response.Carrier.Type == traffic.CarrierRawBody && c.profile.Response.Encoding == traffic.EncodingRaw
	graceTimeout := c.effectiveGraceTimeout()

	openMap := map[string]any{
		"op":          "duplex_open",
		"channel":     channelHex,
		"suites":      suiteBytes,
		"client_salt": clientSalt[:],
		"raw_binary":  rawBinary,
	}
	if graceTimeout > 0 {
		openMap["grace_ms"] = graceTimeout.Milliseconds()
	} else if c.cfg.DuplexGraceTimeout < 0 {
		openMap["grace_ms"] = int64(0)
	}
	if len(c.cfg.LocalMuxHello) > 0 {
		openMap["mux_hello"] = append([]byte(nil), c.cfg.LocalMuxHello...)
	}
	if len(c.cfg.PolicyPayload) > 0 {
		openMap["policy"] = append([]byte(nil), c.cfg.PolicyPayload...)
	}
	plain, err := ntlv.EncodeMap(openMap)
	if err != nil {
		return nil, false, err
	}
	nonce, err := envelope.MakeStatelessNonce(uint32(time.Now().Unix()))
	if err != nil {
		return nil, false, err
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
		return nil, false, err
	}

	var sticky *netdial.StickyCookieStore
	if c.stack != nil {
		sticky = c.stack.StickyCookies()
	}
	downClient := c.stack.HTTPClient(false)
	upClient := c.stack.HTTPClient(true)
	upTimeout := c.cfg.Timeout
	if upTimeout <= 0 {
		upTimeout = DefaultTimeout
	}
	dialTimeout := min(upTimeout, DefaultTimeout)
	targetURL := c.routes.Pick(ctx)

	resp, downCancel, retryable, err := openDuplexDownlink(
		ctx,
		nil,
		downClient,
		targetURL,
		c.profile,
		c.customHeaders,
		c.customQuery,
		sticky,
		c.relayRuntime,
		openWire,
		dialTimeout,
		"http duplex downlink",
	)
	if err != nil {
		return nil, retryable, err
	}

	mediaType, _, mediaErr := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	isBinaryStream := mediaErr == nil && strings.EqualFold(mediaType, "application/octet-stream")
	isSSEStream := mediaErr == nil && strings.EqualFold(mediaType, "text/event-stream")
	if !isBinaryStream && !isSSEStream {
		_ = resp.Body.Close()
		downCancel()
		return nil, true, &TransportError{Code: ErrCodeUpgradeRejected, HTTPStatus: resp.StatusCode, Message: fmt.Sprintf("http duplex downlink returned unsupported Content-Type %q", resp.Header.Get("Content-Type"))}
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
		stack:          c.stack,
		profile:        c.profile,
		customHeaders:  c.customHeaders,
		customQuery:    c.customQuery,
		relayRuntime:   c.relayRuntime,
		channelToken:   token,
		channelID:      channelHex,
		binaryDownlink: isBinaryStream,
		resp:           resp,
		reader:         reader,
		downClient:     downClient,
		upClient:       upClient,
		upTimeout:      upTimeout,
		graceTimeout:   graceTimeout,
		concurrency:    c.concurrency,
		downCancel:     downCancel,
		upCtx:          upCtx,
		upCancel:       upCancel,
		onClose:        onClose,
		upCh:           make(chan uplinkItem, 256),
		ackedSeqs:      make(map[uint64]struct{}),
		seqWake:        make(chan struct{}, 1),
		doneCh:         make(chan struct{}),
	}

	// Read the initial 76B+ opaque stateless ModeHandshake|FlagResponse frame with caller ctx cancellation.
	stopWatch := context.AfterFunc(ctx, func() {
		_ = resp.Body.Close()
		downCancel()
	})
	var firstFrame []byte
	if isBinaryStream {
		firstFrame, err = readRawStatelessFrame(reader, c.cfg.Keys.PRK, clientSalt)
	} else {
		firstFrame, err = transport.readSSEFrame()
	}
	stopWatch()
	if err != nil {
		_ = resp.Body.Close()
		downCancel()
		upCancel()
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, false, classifyNetError(ctxErr)
		}
		return nil, false, classifyNetError(err)
	}

	res, err := completeSessionOpenResponse(c.cfg.Keys, firstFrame, clientSalt, traceID, c.cfg.PreferredSuites, time.Now())
	if err != nil {
		_ = resp.Body.Close()
		downCancel()
		upCancel()
		return nil, false, err
	}
	transport.suite = res.suite
	transport.codec.Store(res.codec)

	transport.wg.Go(transport.uplinkLoop)

	return &DialedStream{
		Transport:      transport,
		Codec:          res.codec,
		Suite:          res.suite,
		EndpointID:     res.endpointID,
		PeerMuxHello:   res.peerHello,
		PolicyEpoch:    res.policyEpoch,
		HasPolicyEpoch: res.hasPolicyEpoch,
	}, false, nil
}

func readRawStatelessFrame(r *bufio.Reader, prk [envelope.KeySize]byte, clientSalt [envelope.SessionSaltSize]byte) ([]byte, error) {
	var lenBuf [4]byte
	if _, err := io.ReadFull(r, lenBuf[:]); err != nil {
		return nil, err
	}
	mask := envelope.DeriveDuplexInitLenMask(prk, clientSalt)
	for i := range 4 {
		lenBuf[i] ^= mask[i]
	}
	frameLen := binary.BigEndian.Uint32(lenBuf[:])
	if frameLen < envelope.MinFrameSize || frameLen > envelope.MaxWireFrameSize {
		return nil, &TransportError{Code: ErrCodeProtocolError, Message: "http duplex handshake frame length out of bounds"}
	}
	frame := make([]byte, frameLen)
	if _, err := io.ReadFull(r, frame); err != nil {
		return nil, err
	}
	return frame, nil
}

func readRawSessionFrameSlab(r *bufio.Reader, codec *envelope.SessionCodec) (*envelope.Slab, []byte, error) {
	if codec == nil {
		return nil, nil, &TransportError{Code: ErrCodeProtocolError, Message: "http duplex session codec not bound"}
	}
	var hdrBuf [envelope.SessionHeaderSize]byte
	if _, err := io.ReadFull(r, hdrBuf[:]); err != nil {
		return nil, nil, err
	}
	hdr, err := codec.PeekRecvHeader(hdrBuf[:])
	if err != nil {
		return nil, nil, err
	}
	if hdr.PayloadLen > envelope.MaxFramePayloadBytes {
		return nil, nil, &TransportError{Code: ErrCodeProtocolError, Message: "http duplex session frame exceeds 1 MiB"}
	}
	slab := envelope.AcquireSlab(int(hdr.PayloadLen))
	frame := slab.FrameSlice(int(hdr.PayloadLen))
	copy(frame[:envelope.SessionHeaderSize], hdrBuf[:])
	if _, err := io.ReadFull(r, frame[envelope.SessionHeaderSize:]); err != nil {
		slab.Release()
		return nil, nil, err
	}
	return slab, frame, nil
}

func readRawSessionFrame(r *bufio.Reader, codec *envelope.SessionCodec) ([]byte, error) {
	slab, frame, err := readRawSessionFrameSlab(r, codec)
	if err != nil {
		return nil, err
	}
	cp := append([]byte(nil), frame...)
	slab.Release()
	return cp, nil
}

type uplinkItem struct {
	ctx       context.Context
	slab      *envelope.Slab
	wire      []byte
	plainMeta byte
	errCh     chan error
}

func (u *uplinkItem) releaseSlab() {
	if u.slab != nil {
		u.slab.Release()
		u.slab = nil
	}
}

func (u *uplinkItem) notify(err error) {
	if u.errCh != nil {
		u.errCh <- err
	}
}

type httpDuplexTransport struct {
	cfg            EndpointConfig
	routes         *EndpointRouteSelector
	stack          *netdial.EndpointStack
	profile        traffic.TrafficProfile
	customHeaders  map[string]string
	customQuery    map[string]string
	relayRuntime   *relay.Runtime
	channelToken   [duplexChannelTokenSize]byte
	channelID      string
	suite          envelope.CipherSuite
	codec          atomic.Pointer[envelope.SessionCodec]
	binaryDownlink bool
	respMu         sync.Mutex
	resp           *http.Response
	reader         *bufio.Reader
	lineBuf        bytes.Buffer
	eventBuf       bytes.Buffer
	downClient     *http.Client
	upClient       *http.Client
	upTimeout      time.Duration
	graceTimeout   time.Duration
	downFramesRead atomic.Uint64
	concurrency    int
	downCancel     context.CancelFunc
	upCtx          context.Context
	upCancel       context.CancelFunc
	onClose        func()
	upCh           chan uplinkItem
	pending        *uplinkItem
	seqMu          sync.Mutex
	nextSeq        uint64
	minUnackedSeq  uint64
	ackedSeqs      map[uint64]struct{}
	seqWake        chan struct{}
	lbMode         atomic.Bool
	lbBurstMu      sync.Mutex
	doneCh         chan struct{}
	closeOnce      sync.Once
	wg             sync.WaitGroup
}

func (t *httpDuplexTransport) stickyCookies() *netdial.StickyCookieStore {
	if t == nil || t.stack == nil {
		return nil
	}
	return t.stack.StickyCookies()
}

func (t *httpDuplexTransport) BindSessionCodec(codec *envelope.SessionCodec) {
	t.codec.Store(codec)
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
	for {
		if ctx != nil {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
		}
		select {
		case <-t.doneCh:
			return nil, io.ErrClosedPipe
		default:
		}
		var (
			wire []byte
			err  error
		)
		if t.binaryDownlink {
			wire, err = readRawSessionFrame(t.reader, t.codec.Load())
		} else {
			wire, err = t.readSSEFrame()
		}
		if err == nil {
			t.downFramesRead.Add(1)
			return wire, nil
		}
		if !t.shouldRebind(ctx, err) {
			return nil, err
		}
		if rErr := t.rebindDownlink(ctx); rErr != nil {
			return nil, err
		}
	}
}

func (t *httpDuplexTransport) ReadFrameSlab(ctx context.Context) (*envelope.Slab, []byte, error) {
	for {
		if ctx != nil {
			if err := ctx.Err(); err != nil {
				return nil, nil, err
			}
		}
		select {
		case <-t.doneCh:
			return nil, nil, io.ErrClosedPipe
		default:
		}
		var (
			slab *envelope.Slab
			wire []byte
			err  error
		)
		if t.binaryDownlink {
			slab, wire, err = readRawSessionFrameSlab(t.reader, t.codec.Load())
		} else {
			wire, err = t.readSSEFrame()
		}
		if err == nil {
			t.downFramesRead.Add(1)
			return slab, wire, nil
		}
		if !t.shouldRebind(ctx, err) {
			return nil, nil, err
		}
		if rErr := t.rebindDownlink(ctx); rErr != nil {
			return nil, nil, err
		}
	}
}

func (t *httpDuplexTransport) shouldRebind(ctx context.Context, err error) bool {
	if err == nil || t.graceTimeout <= 0 || t.downClient == nil {
		return false
	}
	if ctx != nil && ctx.Err() != nil {
		return false
	}
	select {
	case <-t.doneCh:
		return false
	default:
	}
	if te, ok := errors.AsType[*TransportError](err); ok && te.Code == ErrCodeProtocolError {
		return false
	}
	return true
}

func (t *httpDuplexTransport) rebindDownlink(ctx context.Context) error {
	deadline := time.Now().Add(t.graceTimeout)
	backoffs := []time.Duration{
		100 * time.Millisecond,
		300 * time.Millisecond,
		1000 * time.Millisecond,
		2000 * time.Millisecond,
		3000 * time.Millisecond,
	}
	sticky := t.stickyCookies()
	rejectedAttempts := 0
	var lastErr error

	for attempt := 0; ; attempt++ {
		if ctx != nil && ctx.Err() != nil {
			return ctx.Err()
		}
		select {
		case <-t.doneCh:
			return io.ErrClosedPipe
		default:
		}

		err := t.rebindOnce(ctx, sticky)
		if err == nil {
			return nil
		}
		lastErr = err
		if te, ok := errors.AsType[*TransportError](err); ok {
			if te.HTTPStatus == http.StatusBadRequest || te.HTTPStatus == http.StatusGone || te.HTTPStatus == http.StatusNotImplemented {
				return err
			}
			if te.HTTPStatus == http.StatusNotFound || te.HTTPStatus == http.StatusForbidden {
				rejectedAttempts++
				if rejectedAttempts >= 3 {
					return err
				}
				if sticky != nil {
					sticky.Reset()
				}
			}
		}
		rem := time.Until(deadline)
		if rem <= 0 {
			return lastErr
		}
		idx := min(attempt, len(backoffs)-1)
		waitDur := min(backoffs[idx], rem)
		timer := time.NewTimer(waitDur)
		select {
		case <-timer.C:
		case <-t.doneCh:
			timer.Stop()
			return io.ErrClosedPipe
		case <-t.upCtx.Done():
			timer.Stop()
			return io.ErrClosedPipe
		}
		if ctx != nil && ctx.Err() != nil {
			return ctx.Err()
		}
	}
}

func (t *httpDuplexTransport) rebindOnce(ctx context.Context, sticky *netdial.StickyCookieStore) error {
	traceID, err := envelope.NewTraceID()
	if err != nil {
		return err
	}
	nonce, err := envelope.MakeStatelessNonce(uint32(time.Now().Unix()))
	if err != nil {
		return err
	}
	rebindMap := map[string]any{
		"op":      "duplex_rebind",
		"channel": t.channelID,
		"ack_seq": int64(t.downFramesRead.Load()),
	}
	plain, err := ntlv.EncodeMap(rebindMap)
	if err != nil {
		return err
	}
	rebindWire, err := envelope.PackFrame(t.cfg.Keys, envelope.Header{
		Mode:        envelope.ModeUnaryRPC,
		Flags:       envelope.FlagDuplex,
		CipherSuite: primaryCipherSuite(t.cfg.PreferredSuites),
		EndpointID:  t.cfg.EndpointID,
		Nonce:       nonce,
		TraceID:     traceID,
	}, plain)
	if err != nil {
		return err
	}

	dialTimeout := min(t.upTimeout, DefaultTimeout)
	if dialTimeout <= 0 {
		dialTimeout = DefaultTimeout
	}
	targetURL := t.pickEndpoint(ctx)
	resp, downCancel, _, err := openDuplexDownlink(
		ctx,
		t.doneCh,
		t.downClient,
		targetURL,
		t.profile,
		t.customHeaders,
		t.customQuery,
		sticky,
		t.relayRuntime,
		rebindWire,
		dialTimeout,
		"http duplex rebind",
	)
	if err != nil {
		return err
	}
	mediaType, _, mediaErr := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	isBinaryStream := mediaErr == nil && strings.EqualFold(mediaType, "application/octet-stream")
	isSSEStream := mediaErr == nil && strings.EqualFold(mediaType, "text/event-stream")
	if !isBinaryStream && !isSSEStream {
		_ = resp.Body.Close()
		downCancel()
		return &TransportError{
			Code:       ErrCodeUpgradeRejected,
			HTTPStatus: resp.StatusCode,
			Message:    fmt.Sprintf("http duplex rebind returned unsupported Content-Type %q", resp.Header.Get("Content-Type")),
		}
	}

	t.respMu.Lock()
	select {
	case <-t.doneCh:
		t.respMu.Unlock()
		_ = resp.Body.Close()
		downCancel()
		return io.ErrClosedPipe
	default:
	}
	oldResp := t.resp
	oldCancel := t.downCancel
	t.resp = resp
	t.downCancel = downCancel
	t.binaryDownlink = isBinaryStream
	t.reader = bufio.NewReaderSize(resp.Body, duplexReadBufferBytes)
	t.lineBuf.Reset()
	t.eventBuf.Reset()
	t.respMu.Unlock()

	if oldCancel != nil {
		oldCancel()
	}
	if oldResp != nil && oldResp.Body != nil {
		_ = oldResp.Body.Close()
	}
	return nil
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

func (t *httpDuplexTransport) EnqueueSlabFrame(ctx context.Context, slab *envelope.Slab, wire []byte, plainMeta byte, needAck bool) (<-chan error, error) {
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
	if slab != nil {
		slab.Retain()
	} else {
		wire = append([]byte(nil), wire...)
	}
	var errCh chan error
	if needAck {
		errCh = make(chan error, 1)
	}
	item := uplinkItem{ctx: ctx, slab: slab, wire: wire, plainMeta: plainMeta, errCh: errCh}
	select {
	case <-t.doneCh:
		item.releaseSlab()
		return nil, io.ErrClosedPipe
	case <-ctx.Done():
		item.releaseSlab()
		return nil, ctx.Err()
	case t.upCh <- item:
		return item.errCh, nil
	}
}

func (t *httpDuplexTransport) EnqueueFrame(ctx context.Context, wire []byte) (<-chan error, error) {
	return t.EnqueueSlabFrame(ctx, nil, wire, 0, true)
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
	if !traffic.IsBodyCarrier(t.profile.Request.Carrier.Type) {
		return duplexNonBodyBatchMax
	}
	if t.profile.Request.Carrier.Type == traffic.CarrierRawBody && t.profile.Request.Encoding == traffic.EncodingRaw {
		return duplexBatchMaxBytes
	}
	if t.profile.Request.Encoding == traffic.EncodingHex {
		return duplexHexBatchMaxBytes
	}
	return duplexBase64BatchMaxBytes
}

func classifyUplinkFrame(plainMeta byte, wireLen int) (isWindow, isBulkData bool) {
	if wireLen == 0 {
		return false, false
	}
	mode := (plainMeta >> 4) & 0x0f
	flags := plainMeta & 0x0f
	if mode == envelope.ModeStreamWindow {
		return true, false
	}
	if mode == envelope.ModeStreamData {
		return false, (flags&envelope.SessFlagGzip) != 0 || wireLen >= duplexBulkFrameMinBytes
	}
	return false, false
}

func (t *httpDuplexTransport) drainQueuedFailure(err error) {
	if t.pending != nil {
		t.pending.releaseSlab()
		t.pending.notify(err)
		t.pending = nil
	}
	for {
		select {
		case item := <-t.upCh:
			item.releaseSlab()
			item.notify(err)
		default:
			return
		}
	}
}

func (t *httpDuplexTransport) effectiveSeqWindowCap() uint64 {
	if t.lbMode.Load() {
		return duplexLBSeqWindowCap
	}
	return duplexSeqWindowCap
}

func (t *httpDuplexTransport) acquireBatchSeq() (uint64, bool) {
	for {
		winCap := t.effectiveSeqWindowCap()
		t.seqMu.Lock()
		if t.nextSeq >= duplexCloseBatchSeq-1 {
			t.seqMu.Unlock()
			return 0, false
		}
		if t.nextSeq-t.minUnackedSeq < winCap {
			seq := t.nextSeq
			t.nextSeq++
			t.seqMu.Unlock()
			return seq, true
		}
		t.seqMu.Unlock()

		select {
		case <-t.seqWake:
		case <-t.doneCh:
			return 0, false
		}
	}
}

func (t *httpDuplexTransport) releaseBatchSeq(seq uint64) {
	t.seqMu.Lock()
	t.ackedSeqs[seq] = struct{}{}
	advanced := false
	for {
		if _, ok := t.ackedSeqs[t.minUnackedSeq]; !ok {
			break
		}
		delete(t.ackedSeqs, t.minUnackedSeq)
		t.minUnackedSeq++
		advanced = true
	}
	t.seqMu.Unlock()
	if advanced {
		select {
		case t.seqWake <- struct{}{}:
		default:
		}
	}
}

func (t *httpDuplexTransport) uplinkLoop() {
	defer t.drainQueuedFailure(io.ErrClosedPipe)

	sem := make(chan struct{}, t.concurrency)
	var inflight sync.WaitGroup
	defer inflight.Wait()

	var microTimer *time.Timer
	stopMicroTimer := func() {
		if microTimer != nil && !microTimer.Stop() {
			select {
			case <-microTimer.C:
			default:
			}
		}
	}
	defer func() {
		if microTimer != nil {
			microTimer.Stop()
		}
	}()

	for {
		// 1. Wait for at least one frame to be queued.
		var first uplinkItem
		if t.pending != nil {
			first = *t.pending
			t.pending = nil
		} else {
			select {
			case first = <-t.upCh:
			case <-t.doneCh:
				return
			}
		}
		if first.ctx != nil && first.ctx.Err() != nil {
			first.releaseSlab()
			first.notify(first.ctx.Err())
			continue
		}

		// 2. Acquire pipeline concurrency slot and sequence window BEFORE draining t.upCh so
		// frames accumulate naturally in t.upCh while concurrent HTTP POST slots or the server
		// reorder window are full across network RTT.
		select {
		case sem <- struct{}{}:
		case <-t.doneCh:
			first.releaseSlab()
			first.notify(io.ErrClosedPipe)
			return
		}
		batchSeq, ok := t.acquireBatchSeq()
		if !ok {
			<-sem
			first.releaseSlab()
			first.notify(io.ErrClosedPipe)
			select {
			case <-t.doneCh:
			default:
				go func() { _ = t.Close() }()
			}
			return
		}

		limit := t.batchLimit()
		batch := make([]uplinkItem, 0, 16)
		batch = append(batch, first)
		totalBytes := duplexUplinkHeaderSize + len(first.wire)
		allWindows, hasBulkData := classifyUplinkFrame(first.plainMeta, len(first.wire))

	drainImmediate:
		for {
			select {
			case item := <-t.upCh:
				if item.ctx != nil && item.ctx.Err() != nil {
					item.releaseSlab()
					item.notify(item.ctx.Err())
					continue
				}
				if totalBytes+len(item.wire) > limit {
					t.pending = &item
					break drainImmediate
				}
				isWin, isBulk := classifyUplinkFrame(item.plainMeta, len(item.wire))
				allWindows = allWindows && isWin
				hasBulkData = hasBulkData || isBulk
				batch = append(batch, item)
				totalBytes += len(item.wire)
			default:
				break drainImmediate
			}
		}

		// 3. Sliding idle micro-batching bounded by a hard fill deadline:
		// - Pure WINDOW batches and bulk DATA (including gzip-compressed chunks) coalesce up to limit
		//   while frames arrive within the 1ms idle window (capped at 4ms total).
		// - Uncompressed small interactive/control frames flush with zero coalescing delay.
		wantCoalesce := t.pending == nil && totalBytes+envelope.SessionMinFrameSize <= limit &&
			(allWindows || hasBulkData)
		if wantCoalesce {
			deadline := time.Now().Add(duplexCoalesceMaxWindow)
		coalesceWait:
			for totalBytes+envelope.SessionMinFrameSize <= limit {
				rem := time.Until(deadline)
				if rem <= 0 {
					break coalesceWait
				}
				waitDur := min(duplexCoalesceIdleWindow, rem)
				if microTimer == nil {
					microTimer = time.NewTimer(waitDur)
				} else {
					stopMicroTimer()
					microTimer.Reset(waitDur)
				}
				select {
				case item := <-t.upCh:
					if item.ctx != nil && item.ctx.Err() != nil {
						item.releaseSlab()
						item.notify(item.ctx.Err())
						continue
					}
					if totalBytes+len(item.wire) > limit {
						t.pending = &item
						break coalesceWait
					}
					isWin, isBulk := classifyUplinkFrame(item.plainMeta, len(item.wire))
					allWindows = allWindows && isWin
					hasBulkData = hasBulkData || isBulk
					batch = append(batch, item)
					totalBytes += len(item.wire)
					if !allWindows && !hasBulkData {
						break coalesceWait
					}
				case <-microTimer.C:
					break coalesceWait
				case <-t.doneCh:
					t.releaseBatchSeq(batchSeq)
					<-sem
					for i := range batch {
						batch[i].releaseSlab()
						batch[i].notify(io.ErrClosedPipe)
					}
					return
				}
			}
			stopMicroTimer()
		}

		framesLen := totalBytes - duplexUplinkHeaderSize
		upHdr, hdrErr := envelope.PackDuplexUplinkHeader(t.cfg.Keys, t.suite, t.channelToken, batchSeq, framesLen)
		if hdrErr != nil {
			t.releaseBatchSeq(batchSeq)
			<-sem
			for i := range batch {
				batch[i].releaseSlab()
				batch[i].notify(hdrErr)
			}
			go func() { _ = t.Close() }()
			return
		}
		payload := make([]byte, totalBytes)
		copy(payload[:duplexUplinkHeaderSize], upHdr[:])
		off := duplexUplinkHeaderSize
		for i := range batch {
			off += copy(payload[off:], batch[i].wire)
			batch[i].releaseSlab()
		}

		batchCopy := batch
		inflight.Add(1)
		go func(seq uint64, body []byte) {
			defer func() {
				t.releaseBatchSeq(seq)
				<-sem
				inflight.Done()
			}()
			err := t.postEncodedBatch(body)
			for i := range batchCopy {
				batchCopy[i].notify(err)
			}
			if err != nil {
				go func() { _ = t.Close() }()
			}
		}(batchSeq, payload)
	}
}

func (t *httpDuplexTransport) pickEndpoint(ctx context.Context) string {
	if t.routes != nil {
		return t.routes.Pick(ctx)
	}
	return t.cfg.Endpoint
}

func (t *httpDuplexTransport) postEncodedBatch(payload []byte) error {
	first := t.postEncodedBatchAttempt(t.upCtx, payload)
	if first.err == nil {
		return nil
	}
	if !first.retryable || t.upCtx.Err() != nil {
		return first.err
	}
	if sticky := t.stickyCookies(); sticky != nil {
		sticky.Reset()
	}
	t.lbMode.Store(true)
	lastErr := first.err
	for attempt := 1; attempt < maxLBDuplexUplinkAttempts; attempt++ {
		var (
			retryable bool
			err       error
		)
		if t.relayRuntime != nil {
			res := t.postEncodedBatchAttempt(t.upCtx, payload)
			retryable = res.retryable
			err = res.err
		} else {
			burstN := minLBDuplexUplinkBurst
			if attempt >= 3 {
				burstN = maxLBDuplexUplinkBurst
			}
			t.lbBurstMu.Lock()
			retryable, err = t.postEncodedBatchBurst(payload, burstN)
			t.lbBurstMu.Unlock()
		}
		if err == nil {
			return nil
		}
		lastErr = err
		if !retryable || t.upCtx.Err() != nil {
			return lastErr
		}
		if attempt >= 2 {
			backoff := min(time.Duration(attempt)*2*time.Millisecond, 12*time.Millisecond)
			timer := time.NewTimer(backoff)
			select {
			case <-timer.C:
			case <-t.upCtx.Done():
				timer.Stop()
				return lastErr
			}
		}
	}
	return lastErr
}

type duplexUplinkAttempt struct {
	err       error
	retryable bool
}

func isTransientUplinkConnError(err error) bool {
	return errors.Is(err, io.EOF) ||
		errors.Is(err, io.ErrUnexpectedEOF) ||
		errors.Is(err, net.ErrClosed) ||
		errors.Is(err, syscall.EPIPE) ||
		errors.Is(err, syscall.ECONNRESET)
}

func (t *httpDuplexTransport) executePreparedAttempt(req *http.Request) duplexUplinkAttempt {
	resp, err := t.upClient.Do(req)
	if err != nil {
		retryable := t.upCtx.Err() == nil && req.Context().Err() == nil && isTransientUplinkConnError(err)
		return duplexUplinkAttempt{err: classifyNetError(err), retryable: retryable}
	}
	if sticky := t.stickyCookies(); sticky != nil {
		sticky.ObserveResponse(req.URL, resp)
	}
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	_ = resp.Body.Close()

	validStatus := resp.StatusCode == t.profile.Response.StatusCode || resp.StatusCode == http.StatusOK || resp.StatusCode == http.StatusNoContent
	if validStatus && len(body) == 0 {
		return duplexUplinkAttempt{}
	}
	isSiblingMiss := resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusForbidden ||
		((validStatus || resp.StatusCode == t.profile.Response.FallbackStatus) && len(body) > 0)
	msg := fmt.Sprintf("HTTPDuplex binary uplink rejected with HTTP %d", resp.StatusCode)
	if len(body) > 0 {
		msg = fmt.Sprintf("HTTPDuplex binary uplink returned unexpected non-empty body (%d bytes, HTTP %d)", len(body), resp.StatusCode)
	}
	return duplexUplinkAttempt{
		err: &TransportError{
			Code:       ErrCodeHTTPStatus,
			HTTPStatus: resp.StatusCode,
			Message:    msg,
		},
		retryable: isSiblingMiss,
	}
}

func (t *httpDuplexTransport) postEncodedBatchAttempt(ctx context.Context, payload []byte) duplexUplinkAttempt {
	reqCtx, cancelReq := context.WithTimeout(ctx, t.upTimeout)
	defer cancelReq()
	targetURL := t.pickEndpoint(reqCtx)
	if t.relayRuntime == nil {
		req, err := newProfileHTTPRequestWithCookies(reqCtx, targetURL, t.profile, t.customHeaders, t.customQuery, t.stickyCookies(), payload, time.Now())
		if err != nil {
			return duplexUplinkAttempt{err: err}
		}
		return t.executePreparedAttempt(req)
	}

	for attempt := 0; ; attempt++ {
		lease, err := t.relayRuntime.Acquire(reqCtx)
		if err != nil {
			return duplexUplinkAttempt{err: classifyNetError(err)}
		}
		res := t.executePreparedAttemptWithRelay(reqCtx, targetURL, payload, attempt)
		lease.Release()
		if res.attempt.err == nil && res.afterErr == nil {
			return res.attempt
		}
		if res.statusCode > 0 {
			if retry, backoff := t.relayRuntime.ShouldRetry(attempt, res.statusCode, res.body); retry {
				t.relayRuntime.ResetSession()
				if sErr := sleepWithContext(reqCtx, backoff); sErr != nil {
					return duplexUplinkAttempt{err: classifyNetError(sErr)}
				}
				continue
			}
		}
		if res.attempt.err != nil {
			return res.attempt
		}
		return duplexUplinkAttempt{err: res.afterErr}
	}
}

type relayUplinkResult struct {
	attempt    duplexUplinkAttempt
	statusCode int
	body       []byte
	afterErr   error
}

func (t *httpDuplexTransport) executePreparedAttemptWithRelay(
	ctx context.Context,
	targetURL string,
	payload []byte,
	attempt int,
) relayUplinkResult {
	prepared, err := t.relayRuntime.BeforeRequest(ctx, relay.RequestContext{
		TargetURL:   targetURL,
		Method:      t.profile.Request.Method,
		SiteHeaders: t.customHeaders,
		SiteQuery:   t.customQuery,
		Attempt:     attempt,
	})
	if err != nil {
		return relayUplinkResult{attempt: duplexUplinkAttempt{err: err}}
	}
	req, err := newProfileHTTPRequestWithDynamic(
		ctx,
		targetURL,
		t.profile,
		t.customHeaders,
		t.customQuery,
		t.stickyCookies(),
		payload,
		time.Now(),
		prepared.Mutation,
		func(fctx context.Context, rctx relay.RequestContext) (relay.RequestMutation, error) {
			rctx.Attempt = attempt
			return t.relayRuntime.FinalizeRequest(fctx, rctx, prepared)
		},
	)
	if err != nil {
		return relayUplinkResult{attempt: duplexUplinkAttempt{err: err}}
	}
	resp, err := t.upClient.Do(req)
	if err != nil {
		retryable := t.upCtx.Err() == nil && req.Context().Err() == nil && isTransientUplinkConnError(err)
		return relayUplinkResult{attempt: duplexUplinkAttempt{err: classifyNetError(err), retryable: retryable}}
	}
	if sticky := t.stickyCookies(); sticky != nil {
		sticky.ObserveResponse(req.URL, resp)
	}
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	_ = resp.Body.Close()

	afterErr := t.relayRuntime.AfterResponse(ctx, relay.ResponseContext{
		TargetURL:  targetURL,
		StatusCode: resp.StatusCode,
		Headers:    resp.Header,
		Cookies:    resp.Cookies(),
		Body:       body,
	})

	validStatus := resp.StatusCode == t.profile.Response.StatusCode || resp.StatusCode == http.StatusOK || resp.StatusCode == http.StatusNoContent
	if validStatus && len(body) == 0 {
		return relayUplinkResult{statusCode: resp.StatusCode, body: body, afterErr: afterErr}
	}
	isSiblingMiss := resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusForbidden ||
		((validStatus || resp.StatusCode == t.profile.Response.FallbackStatus) && len(body) > 0)
	msg := fmt.Sprintf("HTTPDuplex binary uplink rejected with HTTP %d", resp.StatusCode)
	if len(body) > 0 {
		msg = fmt.Sprintf("HTTPDuplex binary uplink returned unexpected non-empty body (%d bytes, HTTP %d)", len(body), resp.StatusCode)
	}
	return relayUplinkResult{
		attempt: duplexUplinkAttempt{
			err: &TransportError{
				Code:       ErrCodeHTTPStatus,
				HTTPStatus: resp.StatusCode,
				Message:    msg,
			},
			retryable: isSiblingMiss,
		},
		statusCode: resp.StatusCode,
		body:       body,
		afterErr:   afterErr,
	}
}

func openDuplexDownlink(
	ctx context.Context,
	doneCh <-chan struct{},
	downClient *http.Client,
	targetURL string,
	profile traffic.TrafficProfile,
	customHeaders, customQuery map[string]string,
	sticky *netdial.StickyCookieStore,
	relayRuntime *relay.Runtime,
	wire []byte,
	dialTimeout time.Duration,
	label string,
) (*http.Response, context.CancelFunc, bool, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	for attempt := 0; ; attempt++ {
		var lease *relay.Lease
		var prepared relay.PreparedRequest
		if relayRuntime != nil {
			var err error
			lease, err = relayRuntime.Acquire(ctx)
			if err != nil {
				return nil, nil, false, classifyNetError(err)
			}
			prepared, err = relayRuntime.BeforeRequest(ctx, relay.RequestContext{
				TargetURL:   targetURL,
				Method:      profile.Request.Method,
				SiteHeaders: customHeaders,
				SiteQuery:   customQuery,
				Attempt:     attempt,
			})
			if err != nil {
				lease.Release()
				return nil, nil, false, err
			}
		}

		downCtx, downCancel := context.WithCancel(context.Background())
		var (
			req *http.Request
			err error
		)
		if relayRuntime != nil {
			req, err = newProfileHTTPRequestWithDynamic(
				downCtx,
				targetURL,
				profile,
				customHeaders,
				customQuery,
				sticky,
				wire,
				time.Now(),
				prepared.Mutation,
				func(fctx context.Context, rctx relay.RequestContext) (relay.RequestMutation, error) {
					rctx.Attempt = attempt
					return relayRuntime.FinalizeRequest(fctx, rctx, prepared)
				},
			)
		} else {
			req, err = newProfileHTTPRequestWithCookies(downCtx, targetURL, profile, customHeaders, customQuery, sticky, wire, time.Now())
		}
		if err != nil {
			downCancel()
			lease.Release()
			return nil, nil, false, err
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

		timer := time.NewTimer(dialTimeout)
		var resp *http.Response
		var waitErr error
		select {
		case result := <-resultCh:
			timer.Stop()
			if result.err != nil {
				waitErr = classifyNetError(result.err)
			} else {
				resp = result.resp
			}
		case <-timer.C:
			waitErr = &TransportError{Code: ErrCodeTimeout, Message: label + " timed out waiting for streaming response headers"}
		case <-doneCh:
			timer.Stop()
			waitErr = io.ErrClosedPipe
		case <-ctx.Done():
			timer.Stop()
			waitErr = classifyNetError(ctx.Err())
		}
		if waitErr != nil {
			downCancel()
			lease.Release()
			return nil, nil, false, waitErr
		}

		if sticky != nil {
			sticky.ObserveResponse(req.URL, resp)
		}
		var afterErr error
		if relayRuntime != nil {
			afterErr = relayRuntime.AfterResponse(ctx, relay.ResponseContext{
				TargetURL:  targetURL,
				StatusCode: resp.StatusCode,
				Headers:    resp.Header,
				Cookies:    resp.Cookies(),
			})
		}
		// Immediately release serial lease upon response headers before any streaming body reads.
		lease.Release()

		if resp.StatusCode != profile.Response.StatusCode && resp.StatusCode != http.StatusOK {
			_ = resp.Body.Close()
			downCancel()
			if relayRuntime != nil {
				if retry, backoff := relayRuntime.ShouldRetry(attempt, resp.StatusCode, nil); retry {
					relayRuntime.ResetSession()
					if sErr := sleepWithContext(ctx, backoff); sErr != nil {
						return nil, nil, false, classifyNetError(sErr)
					}
					continue
				}
			}
			retryable := resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusForbidden || resp.StatusCode == profile.Response.FallbackStatus
			return nil, nil, retryable, &TransportError{Code: ErrCodeUpgradeRejected, HTTPStatus: resp.StatusCode, Message: fmt.Sprintf("%s rejected with HTTP %d", label, resp.StatusCode)}
		}
		if afterErr != nil {
			_ = resp.Body.Close()
			downCancel()
			return nil, nil, false, afterErr
		}
		if resp.ContentLength >= 0 {
			_ = resp.Body.Close()
			downCancel()
			return nil, nil, true, &TransportError{Code: ErrCodeUpgradeRejected, HTTPStatus: resp.StatusCode, Message: fmt.Sprintf("%s was buffered to completion (Content-Length: %d)", label, resp.ContentLength)}
		}
		return resp, downCancel, false, nil
	}
}

func (t *httpDuplexTransport) postEncodedBatchBurst(payload []byte, burstN int) (bool, error) {
	burstCtx, cancel := context.WithCancel(t.upCtx)
	defer cancel()
	results := make(chan duplexUplinkAttempt, burstN)
	startCh := make(chan struct{})
	var readyWG sync.WaitGroup
	readyWG.Add(burstN)
	var wg sync.WaitGroup
	for range burstN {
		wg.Go(func() {
			reqCtx, cancelReq := context.WithTimeout(burstCtx, t.upTimeout)
			defer cancelReq()
			req, err := newProfileHTTPRequestWithCookies(reqCtx, t.pickEndpoint(reqCtx), t.profile, t.customHeaders, t.customQuery, t.stickyCookies(), payload, time.Now())
			readyWG.Done()
			if err != nil {
				results <- duplexUplinkAttempt{err: err}
				return
			}
			select {
			case <-startCh:
			case <-burstCtx.Done():
				results <- duplexUplinkAttempt{err: classifyNetError(burstCtx.Err())}
				return
			}
			results <- t.executePreparedAttempt(req)
		})
	}
	go func() {
		readyWG.Wait()
		close(startCh)
	}()
	go func() {
		wg.Wait()
		close(results)
	}()

	var (
		success           bool
		firstNonRetryable error
		lastRetryable     error
	)
	for result := range results {
		if result.err == nil {
			if !success {
				success = true
				cancel()
			}
			continue
		}
		if success {
			continue
		}
		if !result.retryable {
			if firstNonRetryable == nil {
				firstNonRetryable = result.err
			}
			continue
		}
		lastRetryable = result.err
	}
	if success {
		return false, nil
	}
	if lastRetryable != nil {
		return true, lastRetryable
	}
	if firstNonRetryable != nil {
		return false, firstNonRetryable
	}
	return true, lastRetryable
}

func (t *httpDuplexTransport) sendCloseMarker() {
	if t.upClient == nil {
		return
	}
	suite := t.suite
	if !envelope.ValidCipherSuite(suite) {
		suite = primaryCipherSuite(t.cfg.PreferredSuites)
	}
	marker, err := envelope.PackDuplexUplinkHeader(t.cfg.Keys, suite, t.channelToken, duplexCloseBatchSeq, 0)
	if err != nil {
		return
	}

	closeTimeout := time.Second
	if t.upTimeout > 0 && t.upTimeout < closeTimeout {
		closeTimeout = t.upTimeout
	}
	ctx, cancel := context.WithTimeout(context.Background(), closeTimeout)
	defer cancel()
	targetURL := t.pickEndpoint(ctx)
	var req *http.Request
	if t.relayRuntime != nil {
		lease, lErr := t.relayRuntime.Acquire(ctx)
		if lErr != nil {
			return
		}
		defer lease.Release()
		prepared, bErr := t.relayRuntime.BeforeRequest(ctx, relay.RequestContext{
			TargetURL:   targetURL,
			Method:      t.profile.Request.Method,
			SiteHeaders: t.customHeaders,
			SiteQuery:   t.customQuery,
		})
		if bErr != nil {
			return
		}
		req, err = newProfileHTTPRequestWithDynamic(ctx, targetURL, t.profile, t.customHeaders, t.customQuery, t.stickyCookies(), marker[:], time.Now(), prepared.Mutation, func(fctx context.Context, rctx relay.RequestContext) (relay.RequestMutation, error) {
			return t.relayRuntime.FinalizeRequest(fctx, rctx, prepared)
		})
	} else {
		req, err = newProfileHTTPRequestWithCookies(ctx, targetURL, t.profile, t.customHeaders, t.customQuery, t.stickyCookies(), marker[:], time.Now())
	}
	if err != nil {
		return
	}
	resp, err := t.upClient.Do(req)
	if err == nil && resp != nil {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1024))
		_ = resp.Body.Close()
		if t.relayRuntime != nil {
			_ = t.relayRuntime.AfterResponse(ctx, relay.ResponseContext{
				TargetURL:  targetURL,
				StatusCode: resp.StatusCode,
				Headers:    resp.Header,
				Cookies:    resp.Cookies(),
			})
		}
	}
}

func (t *httpDuplexTransport) Close() error {
	t.closeOnce.Do(func() {
		close(t.doneCh)
		if t.upCancel != nil {
			t.upCancel()
		}
		t.wg.Go(t.sendCloseMarker)
		t.respMu.Lock()
		downCancel := t.downCancel
		resp := t.resp
		t.downCancel = nil
		t.resp = nil
		t.respMu.Unlock()
		if downCancel != nil {
			downCancel()
		}
		if resp != nil && resp.Body != nil {
			_ = resp.Body.Close()
		}
	})
	t.wg.Wait()
	if t.onClose != nil {
		t.onClose()
	}
	return nil
}
