package mux

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"math/rand/v2"
	"sync"
	"testing"
	"time"

	"noone/internal/comm/envelope"
	"noone/internal/comm/ntlv"
)

func TestMuxSessionStateMachineRandomInterleaving(t *testing.T) {
	seeds := []uint64{1, 2, 3, 7, 13, 29, 42, 99}

	for _, seed := range seeds {
		t.Run(fmt.Sprintf("seed=%d", seed), func(t *testing.T) {
			runMuxStateMachineSeed(t, seed)
		})
	}
}

func runMuxStateMachineSeed(t *testing.T, seed uint64) {
	t.Helper()
	rng := rand.New(rand.NewPCG(seed, seed^0x9e3779b97f4a7c15))
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	const smInitialWindow = 256 * 1024
	client, server := newTestPair(t, func(cfg *Config) {
		cfg.InitialWindow = smInitialWindow
	}, func(cfg *Config) {
		cfg.InitialWindow = smInitialWindow
		cfg.UnaryHandler = func(_ context.Context, req map[string]any) (map[string]any, uint8, error) {
			seq, _ := ntlv.GetInt64(req, "seq")
			return map[string]any{"status": "ok", "seq": seq}, 0, nil
		}
	})

	acceptCtx, cancelAccept := context.WithCancel(ctx)
	var serverWG sync.WaitGroup
	serverWG.Go(func() {
		for {
			st, err := server.AcceptStream(acceptCtx)
			if err != nil {
				return
			}
			serverWG.Go(func() {
				defer func() { _ = st.Close() }()
				mode, _ := ntlv.GetString(st.Args(), "mode")
				switch mode {
				case "server_reset":
					var head [16]byte
					_, _ = st.Read(head[:])
					_ = st.Reset("test_reset", "server-injected-reset")
				case "echo":
					data, err := io.ReadAll(st)
					if err != nil {
						return
					}
					sum := sha256.Sum256(data)
					_, _ = st.Write([]byte(hex.EncodeToString(sum[:])))
					_ = st.CloseWrite()
				default:
					_, _ = io.Copy(io.Discard, st)
				}
			})
		}
	})

	const numStreams = 8
	var opsWG sync.WaitGroup
	errCh := make(chan error, numStreams*2+8)

	for i := range numStreams {
		roll := rng.IntN(10)
		var payloadSize int
		switch {
		case roll == 0:
			// Crosses the 256 KiB window credit boundary to exercise StreamWindow refills under concurrency.
			payloadSize = smInitialWindow + 32*1024 + rng.IntN(16*1024)
		case roll < 4:
			payloadSize = 8*1024 + rng.IntN(16*1024)
		default:
			payloadSize = rng.IntN(2048)
		}

		payload := make([]byte, payloadSize)
		for j := range payload {
			payload[j] = byte((seed + uint64(i)*31 + uint64(j)*17) & 0xff)
		}
		chunkSize := 128 + rng.IntN(8192)
		action := rng.IntN(10) // 0..6 echo, 7 client reset mid-flight, 8 server reset, 9 discard

		opsWG.Go(func() {
			var mode string
			switch action {
			case 8:
				mode = "server_reset"
			case 9:
				mode = "discard"
			default:
				mode = "echo"
			}

			st, err := client.OpenStream(ctx, "sm.op", map[string]any{"mode": mode, "idx": i})
			if err != nil {
				if client.IsClosed() {
					return
				}
				errCh <- fmt.Errorf("stream %d OpenStream: %w", i, err)
				return
			}
			defer func() { _ = st.Close() }()

			if action == 7 {
				if len(payload) > 0 {
					n := min(len(payload), 64)
					_, _ = st.Write(payload[:n])
				}
				_ = st.Reset("test_reset", "client-injected-reset")
				return
			}

			for off := 0; off < len(payload); off += chunkSize {
				end := min(off+chunkSize, len(payload))
				if _, err := st.Write(payload[off:end]); err != nil {
					if mode == "server_reset" || client.IsClosed() {
						return
					}
					errCh <- fmt.Errorf("stream %d Write: %w", i, err)
					return
				}
			}
			if err := st.CloseWrite(); err != nil {
				if mode == "server_reset" || client.IsClosed() {
					return
				}
				errCh <- fmt.Errorf("stream %d CloseWrite: %w", i, err)
				return
			}

			resp, err := io.ReadAll(st)
			if mode == "server_reset" {
				return
			}
			if err != nil {
				if client.IsClosed() {
					return
				}
				errCh <- fmt.Errorf("stream %d ReadAll: %w", i, err)
				return
			}
			if mode == "echo" {
				want := sha256.Sum256(payload)
				wantHex := hex.EncodeToString(want[:])
				if !bytes.Equal(resp, []byte(wantHex)) {
					errCh <- fmt.Errorf("stream %d digest mismatch: got %q want %q", i, string(resp), wantHex)
				}
			}
		})
	}

	// Interleave unary RPCs and keepalives alongside active stream traffic.
	for k := range 4 {
		opsWG.Go(func() {
			if k%2 == 0 {
				_ = client.SendKeepalive(ctx)
				return
			}
			reqBytes, err := ntlv.EncodeMap(map[string]any{"seq": int64(k)})
			if err != nil {
				errCh <- err
				return
			}
			_, respBytes, err := client.ExchangeUnary(ctx, envelope.ModeUnaryRPC, 0, reqBytes)
			if err != nil {
				if client.IsClosed() {
					return
				}
				errCh <- fmt.Errorf("unary %d failed: %w", k, err)
				return
			}
			respMap, err := ntlv.DecodeMap(respBytes)
			if err != nil {
				errCh <- fmt.Errorf("unary %d decode: %w", k, err)
				return
			}
			if gotSeq, _ := ntlv.GetInt64(respMap, "seq"); gotSeq != int64(k) {
				errCh <- fmt.Errorf("unary %d seq mismatch: got %d", k, gotSeq)
			}
		})
	}

	// On selected seeds, abruptly close the client session mid-flight to verify deadlock-free teardown.
	abruptClose := seed%3 == 0
	if abruptClose {
		time.Sleep(time.Duration(5+rng.IntN(20)) * time.Millisecond)
		_ = client.Close()
	}

	opsWG.Wait()
	close(errCh)

	if !abruptClose {
		for err := range errCh {
			t.Errorf("seed=%d invariant violation: %v", seed, err)
		}
		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			if client.ActiveStreams() == 0 && server.ActiveStreams() == 0 {
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
		if got := client.ActiveStreams(); got != 0 {
			t.Errorf("seed=%d client leaked %d active streams", seed, got)
		}
		if got := server.ActiveStreams(); got != 0 {
			t.Errorf("seed=%d server leaked %d active streams", seed, got)
		}
	}

	cancelAccept()
	_ = client.Close()
	_ = server.Close()
	client.Wait()
	server.Wait()
	serverWG.Wait()

	if !client.IsClosed() || !server.IsClosed() {
		t.Errorf("seed=%d expected both sessions closed after teardown", seed)
	}
	if client.ActiveStreams() != 0 || server.ActiveStreams() != 0 {
		t.Errorf("seed=%d active streams after close: client=%d server=%d", seed, client.ActiveStreams(), server.ActiveStreams())
	}
}

func TestDispatchStreamOpenAfterCloseDoesNotLeakStreamOrBudget(t *testing.T) {
	client, server := newTestPair(t, nil, nil)
	_ = client.Close()
	_ = server.Close()
	client.Wait()
	server.Wait()

	payload, err := EncodeGenericOpen("sm.op", map[string]any{"mode": "echo"})
	if err != nil {
		t.Fatalf("EncodeGenericOpen: %v", err)
	}
	if err := server.dispatchStreamOpen(envelope.SessionHeader{
		Mode:     envelope.ModeStreamOpen,
		StreamID: 1,
	}, payload); err != nil {
		t.Fatalf("dispatchStreamOpen on closed session returned error: %v", err)
	}

	if got := server.ActiveStreams(); got != 0 {
		t.Fatalf("server.ActiveStreams() = %d, want 0", got)
	}
	server.recvBudgetMu.Lock()
	used := server.recvBudgetUsed
	server.recvBudgetMu.Unlock()
	if used != 0 {
		t.Fatalf("server.recvBudgetUsed = %d, want 0", used)
	}

	if _, err := client.OpenStream(context.Background(), "sm.op", nil); err == nil {
		t.Fatal("client.OpenStream on closed session succeeded, want error")
	}
	if got := client.ActiveStreams(); got != 0 {
		t.Fatalf("client.ActiveStreams() = %d, want 0", got)
	}
	client.recvBudgetMu.Lock()
	clientUsed := client.recvBudgetUsed
	client.recvBudgetMu.Unlock()
	if clientUsed != 0 {
		t.Fatalf("client.recvBudgetUsed = %d, want 0", clientUsed)
	}
}
