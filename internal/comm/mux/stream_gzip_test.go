package mux

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"io"
	"sync"
	"testing"
	"time"

	"noone/internal/comm/envelope"
)

func compressBytesForMuxTest(t *testing.T, plain []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw, err := gzip.NewWriterLevel(&buf, gzip.BestSpeed)
	if err != nil {
		t.Fatalf("gzip.NewWriterLevel: %v", err)
	}
	if len(plain) > 0 {
		if _, err := zw.Write(plain); err != nil {
			t.Fatalf("gzip write: %v", err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("gzip close: %v", err)
	}
	return buf.Bytes()
}

func TestMuxStreamGzipSlabRoundTrip(t *testing.T) {
	client, server := newTestPair(t, nil, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	// Negotiate NNEP/5.0 with stream gzip enabled.
	if _, err := client.ExchangeMuxHello(ctx, MuxHello{
		MuxVersion: MuxVersion,
		Flags:      MuxHelloFlagStreamGzip | MuxHelloFlagCoalescedFrames,
	}); err != nil {
		t.Fatalf("ExchangeMuxHello: %v", err)
	}

	payload := bytes.Repeat([]byte(`{"event":"stream","ok":true,"items":[1,2,3,4,5,6,7,8]}`+"\n"), 4096) // ~224 KiB

	var wg sync.WaitGroup
	var received []byte
	var recvErr error
	wg.Go(func() {
		sStream, err := server.AcceptStream(ctx)
		if err != nil {
			recvErr = err
			return
		}
		received, recvErr = io.ReadAll(sStream)
		_ = sStream.Close()
	})

	cStream, err := client.OpenStream(ctx, "gzip.roundtrip", nil)
	if err != nil {
		t.Fatalf("OpenStream: %v", err)
	}
	if _, err := cStream.Write(payload); err != nil {
		t.Fatalf("Write: %v", err)
	}
	if err := cStream.CloseWrite(); err != nil {
		t.Fatalf("CloseWrite: %v", err)
	}
	wg.Wait()
	if recvErr != nil {
		t.Fatalf("server read: %v", recvErr)
	}
	if !bytes.Equal(received, payload) {
		t.Fatalf("payload mismatch: got %d bytes, want %d bytes", len(received), len(payload))
	}
}

func TestMuxDispatchGzipWindowViolationAndMalformed(t *testing.T) {
	const smallWindow = 16 * 1024
	client, server := newTestPair(t, func(cfg *Config) {
		cfg.InitialWindow = smallWindow
		cfg.MaxWindow = smallWindow
	}, func(cfg *Config) {
		cfg.InitialWindow = smallWindow
		cfg.MaxWindow = smallWindow
	})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// Case 1: Decompressed gzip payload exceeds receive window -> ResetCodeWindowViolation.
	t.Run("window_violation", func(t *testing.T) {
		var sStream *Stream
		var acceptErr error
		done := make(chan struct{})
		go func() {
			defer close(done)
			sStream, acceptErr = server.AcceptStream(ctx)
		}()

		cStream, err := client.OpenStream(ctx, "gzip.bomb", nil)
		if err != nil {
			t.Fatalf("OpenStream: %v", err)
		}
		<-done
		if acceptErr != nil {
			t.Fatalf("AcceptStream: %v", acceptErr)
		}

		// Compress a payload larger than smallWindow (16 KiB) so it fits in a single compressed frame
		// but exceeds remainingRecvWindowCap() on inflation.
		oversized := bytes.Repeat([]byte("A"), smallWindow+1024)
		comp := compressBytesForMuxTest(t, oversized)

		if err := client.writeEncodedFrame(envelope.ModeStreamData, envelope.SessFlagGzip, cStream.id, comp, nil, false); err != nil {
			t.Fatalf("writeEncodedFrame: %v", err)
		}

		buf := make([]byte, 64)
		_, readErr := sStream.Read(buf)
		if !errors.Is(readErr, ErrWindowViolation) {
			t.Fatalf("server Read err = %v, want ErrWindowViolation", readErr)
		}

		// Client should receive stream reset with ResetCodeWindowViolation.
		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			_, err := cStream.Read(buf)
			if err != nil {
				if resetErr, ok := errors.AsType[*StreamResetError](err); !ok || resetErr.CodeUint16 != ResetCodeWindowViolation {
					t.Fatalf("client Read err = %v, want StreamResetError(WindowViolation)", err)
				}
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatal("timed out waiting for client stream reset")
	})

	// Case 2: Malformed gzip payload -> ResetCodeProtocolError.
	t.Run("malformed_gzip", func(t *testing.T) {
		var sStream *Stream
		var acceptErr error
		done := make(chan struct{})
		go func() {
			defer close(done)
			sStream, acceptErr = server.AcceptStream(ctx)
		}()

		cStream, err := client.OpenStream(ctx, "gzip.bad", nil)
		if err != nil {
			t.Fatalf("OpenStream: %v", err)
		}
		<-done
		if acceptErr != nil {
			t.Fatalf("AcceptStream: %v", acceptErr)
		}
		defer sStream.Close()

		if err := client.writeEncodedFrame(envelope.ModeStreamData, envelope.SessFlagGzip, cStream.id, []byte("not-valid-gzip-bytes"), nil, false); err != nil {
			t.Fatalf("writeEncodedFrame: %v", err)
		}

		buf := make([]byte, 64)
		_, err = cStream.Read(buf)
		if resetErr, ok := errors.AsType[*StreamResetError](err); !ok || resetErr.CodeUint16 != ResetCodeProtocolError {
			t.Fatalf("client Read err = %v, want StreamResetError(ProtocolError)", err)
		}
	})

	// Case 3: Empty gzip payload with FIN cleanly signals EOF.
	t.Run("empty_gzip_fin", func(t *testing.T) {
		var sStream *Stream
		var acceptErr error
		done := make(chan struct{})
		go func() {
			defer close(done)
			sStream, acceptErr = server.AcceptStream(ctx)
		}()

		cStream, err := client.OpenStream(ctx, "gzip.empty", nil)
		if err != nil {
			t.Fatalf("OpenStream: %v", err)
		}
		<-done
		if acceptErr != nil {
			t.Fatalf("AcceptStream: %v", acceptErr)
		}
		defer sStream.Close()
		defer cStream.Close()

		emptyComp := compressBytesForMuxTest(t, nil)
		if err := client.writeEncodedFrame(envelope.ModeStreamData, envelope.SessFlagGzip|envelope.SessFlagFIN, cStream.id, emptyComp, nil, false); err != nil {
			t.Fatalf("writeEncodedFrame: %v", err)
		}

		got, err := io.ReadAll(sStream)
		if err != nil {
			t.Fatalf("server ReadAll: %v", err)
		}
		if len(got) != 0 {
			t.Fatalf("server ReadAll len = %d, want 0", len(got))
		}
	})
}
