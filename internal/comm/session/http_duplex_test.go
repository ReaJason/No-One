package session

import (
	"io"
	"net/http"
	"sync"
	"time"

	"noone/internal/comm/envelope"
	"noone/internal/comm/mux"
	"noone/internal/comm/ntlv"
	"noone/internal/comm/traffic"
)

type testDuplexControl struct {
	header  envelope.Header
	op      string
	channel string
	frames  []any
}

type testDuplexTransportFunc func(*http.Request, mux.FrameTransport)

func decodeTestDuplexControl(r *http.Request, keys envelope.DerivedKeys) ([]byte, testDuplexControl, bool) {
	profile := traffic.DefaultTrafficProfile()
	wire, err := io.ReadAll(io.LimitReader(r.Body, int64(profile.MaxEncodedRequestBytes())+1))
	if err != nil || len(wire) > profile.MaxEncodedRequestBytes() {
		return wire, testDuplexControl{}, false
	}
	header, plain, err := envelope.UnpackFrame(keys, wire, envelope.UnpackOptions{
		NowUnix: uint32(time.Now().Unix()),
	})
	if err != nil || header.Mode != envelope.ModeUnaryRPC || header.StreamID != 0 || header.Flags != envelope.FlagDuplex {
		return wire, testDuplexControl{}, false
	}
	control, err := ntlv.DecodeMap(plain)
	if err != nil {
		return wire, testDuplexControl{}, false
	}
	op, ok := ntlv.GetString(control, "op")
	if !ok || op != "duplex_down" && op != "duplex_up" {
		return wire, testDuplexControl{}, false
	}
	channel, ok := ntlv.GetString(control, "channel")
	if !ok || channel == "" {
		return wire, testDuplexControl{}, false
	}
	decoded := testDuplexControl{header: header, op: op, channel: channel}
	if op == "duplex_down" {
		return wire, decoded, true
	}
	decoded.frames, ok = control["frames"].([]any)
	return wire, decoded, ok && len(decoded.frames) > 0
}

func handleTestHTTPDuplex(
	w http.ResponseWriter,
	r *http.Request,
	channels *sync.Map,
	keys envelope.DerivedKeys,
	endpointID [envelope.EndpointIDSize]byte,
	control testDuplexControl,
	serve testDuplexTransportFunc,
) bool {
	if control.op == "duplex_down" {
		upCh := make(chan []byte, 256)
		channels.Store(control.channel, upCh)
		defer channels.Delete(control.channel)
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-store, no-transform")
		w.Header().Set("X-Accel-Buffering", "no")
		w.WriteHeader(http.StatusOK)
		flusher, _ := w.(http.Flusher)
		if flusher != nil {
			flusher.Flush()
		}
		transport := &testDuplexSrv{upCh: upCh, w: w, flusher: flusher, done: make(chan struct{})}
		defer close(transport.done)
		serve(r, transport)
		return true
	}

	value, ok := channels.Load(control.channel)
	if !ok {
		w.WriteHeader(http.StatusNotFound)
		return true
	}
	upCh, ok := value.(chan []byte)
	if !ok {
		w.WriteHeader(http.StatusInternalServerError)
		return true
	}
	for _, value := range control.frames {
		frame, ok := value.([]byte)
		if !ok {
			w.WriteHeader(http.StatusBadRequest)
			return true
		}
		select {
		case upCh <- frame:
		case <-r.Context().Done():
			return true
		}
	}
	plain, err := ntlv.EncodeMap(map[string]any{"status": "ok"})
	if err != nil {
		w.WriteHeader(http.StatusInternalServerError)
		return true
	}
	nonce, err := envelope.MakeStatelessNonce(uint32(time.Now().Unix()))
	if err != nil {
		w.WriteHeader(http.StatusInternalServerError)
		return true
	}
	ack, err := envelope.PackFrame(keys, envelope.Header{
		Mode:       envelope.ModeUnaryRPC,
		Flags:      envelope.FlagResponse | envelope.FlagDuplex,
		EndpointID: endpointID,
		Nonce:      nonce,
		TraceID:    control.header.TraceID,
	}, plain)
	if err != nil {
		w.WriteHeader(http.StatusInternalServerError)
		return true
	}
	profile := traffic.DefaultTrafficProfile()
	w.Header().Set("Content-Type", profile.Response.ContentType)
	w.WriteHeader(profile.Response.StatusCode)
	_, _ = w.Write(ack)
	return true
}
