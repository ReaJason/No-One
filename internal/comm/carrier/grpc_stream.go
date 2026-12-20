package carrier

import (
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
	"noone/internal/comm/mux"
	"noone/internal/comm/tlsfp"
)

const (
	LPMFlagData    byte = 0x00
	LPMFlagTrailer byte = 0x80
)

// WriteLPMFrame writes a 5-byte gRPC / gRPC-Web Length-Prefixed Message frame.
func WriteLPMFrame(w io.Writer, flag byte, payload []byte) error {
	var hdr [5]byte
	hdr[0] = flag
	binary.BigEndian.PutUint32(hdr[1:5], uint32(len(payload)))
	if _, err := w.Write(hdr[:]); err != nil {
		return err
	}
	if len(payload) > 0 {
		if _, err := w.Write(payload); err != nil {
			return err
		}
	}
	return nil
}

// ReadLPMFrame reads one 5-byte gRPC / gRPC-Web Length-Prefixed Message frame.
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
	cfg     EndpointConfig
	routes  *EndpointRouteSelector
	grpcWeb bool
}

func NewGRPCStreamCarrier(cfg EndpointConfig, grpcWeb bool) (*GRPCStreamCarrier, error) {
	if _, err := parseHTTPEndpointURL(cfg.Endpoint); err != nil {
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
	return &GRPCStreamCarrier{cfg: cfg, routes: routes, grpcWeb: grpcWeb}, nil
}

func (c *GRPCStreamCarrier) Mode() handshake.TransportMode {
	return handshake.TransportGRPC
}

func (c *GRPCStreamCarrier) Dial(ctx context.Context) (mux.FrameTransport, error) {
	u, err := parseHTTPEndpointURL(c.routes.Pick(ctx))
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
	if c.grpcWeb {
		hdrs.Set("Content-Type", ContentTypeGRPCWeb)
		hdrs.Set("Accept", ContentTypeGRPCWeb)
	} else {
		hdrs.Set("Content-Type", ContentTypeGRPC)
		hdrs.Set("TE", "trailers")
	}
	u.RawQuery = q.Encode()

	built, err := buildBuiltHTTPClient(c.cfg, true, 0)
	if err != nil {
		return nil, err
	}
	tlsfp.EnsureRequestUserAgent(hdrs, built.UAFamily)
	client := built.Client

	pr, pw := io.Pipe()
	reqCtx, cancel := context.WithCancel(context.Background())
	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, u.String(), pr)
	if err != nil {
		cancel()
		_ = pw.Close()
		client.CloseIdleConnections()
		return nil, err
	}
	req.Header = hdrs

	// Start the bidirectional HTTP/2 request; wait for response headers under dial ctx.
	type dialRes struct {
		resp *http.Response
		err  error
	}
	resCh := make(chan dialRes)
	go func() {
		resp, doErr := client.Do(req)
		select {
		case resCh <- dialRes{resp: resp, err: doErr}:
		case <-reqCtx.Done():
			if resp != nil && resp.Body != nil {
				_ = resp.Body.Close()
			}
		}
	}()

	select {
	case res := <-resCh:
		if res.err != nil {
			cancel()
			_ = pw.Close()
			client.CloseIdleConnections()
			return nil, classifyNetError(res.err)
		}
		if res.resp.StatusCode != http.StatusOK {
			cancel()
			_ = pw.Close()
			_ = res.resp.Body.Close()
			client.CloseIdleConnections()
			return nil, &TransportError{
				Code:       ErrCodeUpgradeRejected,
				HTTPStatus: res.resp.StatusCode,
				Message:    fmt.Sprintf("grpc stream rejected with HTTP %d", res.resp.StatusCode),
			}
		}
		if !c.grpcWeb && res.resp.ProtoMajor < 2 {
			cancel()
			_ = pw.Close()
			_ = res.resp.Body.Close()
			client.CloseIdleConnections()
			return nil, &TransportError{
				Code:       ErrCodeUpgradeRejected,
				HTTPStatus: res.resp.StatusCode,
				Message:    "native grpc stream requires HTTP/2",
			}
		}
		return &grpcFrameTransport{
			client:  client,
			resp:    res.resp,
			pw:      pw,
			cancel:  cancel,
			grpcWeb: c.grpcWeb,
		}, nil
	case <-ctx.Done():
		cancel()
		_ = pw.Close()
		client.CloseIdleConnections()
		return nil, classifyNetError(ctx.Err())
	}
}

type grpcFrameTransport struct {
	client    *http.Client
	resp      *http.Response
	pw        *io.PipeWriter
	cancel    context.CancelFunc
	grpcWeb   bool
	writeMu   sync.Mutex
	closeOnce sync.Once
}

func (t *grpcFrameTransport) ReadFrame(ctx context.Context) ([]byte, error) {
	maxLen := envelope.MinFrameSize + envelope.MaxFramePayloadBytes
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	flag, payload, err := ReadLPMFrame(t.resp.Body, maxLen)
	if err != nil {
		if errors.Is(err, io.EOF) && !t.grpcWeb {
			if st := strings.TrimSpace(t.resp.Trailer.Get("grpc-status")); st != "" && st != "0" {
				return nil, &TransportError{Code: ErrCodeProtocolError, Message: fmt.Sprintf("grpc-status %s", st)}
			}
		}
		return nil, err
	}
	if (flag & LPMFlagTrailer) != 0 {
		// gRPC-Web end-of-stream trailer frame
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
		if t.client != nil {
			t.client.CloseIdleConnections()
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
