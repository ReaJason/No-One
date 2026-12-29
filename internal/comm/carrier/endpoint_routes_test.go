package carrier

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"noone/internal/comm/traffic"
)

func TestEndpointRouteSelectorPoolsAndStrategies(t *testing.T) {
	selector, err := NewEndpointRouteSelector("https://primary.test/a.jsp",
		[]string{"https://op1.test/a.jsp", "https://op2.test/a.jsp"},
		[]string{"https://up1.test/a.jsp", "https://up2.test/a.jsp"},
		RouteStrategyRoundRobin,
	)
	if err != nil {
		t.Fatalf("NewEndpointRouteSelector: %v", err)
	}
	opCtx := WithRequestClass(context.Background(), RequestClassOperation)
	uploadCtx := WithRequestClass(context.Background(), RequestClassUpload)
	if got := selector.Pick(opCtx); got != "https://op1.test/a.jsp" {
		t.Fatalf("first operation pick = %q", got)
	}
	if got := selector.Pick(opCtx); got != "https://op2.test/a.jsp" {
		t.Fatalf("second operation pick = %q", got)
	}
	if got := selector.Pick(uploadCtx); got != "https://up1.test/a.jsp" {
		t.Fatalf("first upload pick = %q", got)
	}
	if got := selector.Pick(uploadCtx); got != "https://up2.test/a.jsp" {
		t.Fatalf("second upload pick = %q", got)
	}
	if !selector.HasClassifiedUpload() {
		t.Fatal("expected classified upload pool")
	}
	pool := selector.Pool(uploadCtx)
	if len(pool) != 2 || pool[0] != "https://up1.test/a.jsp" {
		t.Fatalf("upload pool = %v", pool)
	}

	fallback, err := NewEndpointRouteSelector("https://primary.test/a.jsp", nil, nil, "")
	if err != nil {
		t.Fatalf("fallback selector: %v", err)
	}
	for range 5 {
		if got := fallback.Pick(uploadCtx); got != "https://primary.test/a.jsp" {
			t.Fatalf("fallback pick = %q", got)
		}
	}
	if fallback.HasClassifiedUpload() {
		t.Fatal("fallback selector must not report a distinct upload pool")
	}
	randomSelector, err := NewEndpointRouteSelector("",
		[]string{"https://op1.test/a.jsp", "https://op2.test/a.jsp"}, nil, RouteStrategyRandom)
	if err != nil {
		t.Fatalf("random selector: %v", err)
	}
	seen := map[string]int{}
	for range 64 {
		seen[randomSelector.Pick(opCtx)]++
	}
	if seen["https://op1.test/a.jsp"] == 0 || seen["https://op2.test/a.jsp"] == 0 {
		t.Fatalf("random strategy never selected one pool member: %v", seen)
	}
	if _, err := NewEndpointRouteSelector("", nil, nil, ""); err == nil {
		t.Fatal("expected error without any endpoint")
	}
	if RequestClassFromContext(context.Background()) != RequestClassOperation {
		t.Fatal("default request class must be operation")
	}
}

func TestUnaryHTTPCarrierRoutesUploadsToUploadPool(t *testing.T) {
	var op1Hits, op2Hits, uploadHits atomic.Int64
	handler := func(counter *atomic.Int64) http.HandlerFunc {
		return func(w http.ResponseWriter, _ *http.Request) {
			counter.Add(1)
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte("not an nnep response"))
		}
	}
	op1 := httptest.NewServer(handler(&op1Hits))
	defer op1.Close()
	op2 := httptest.NewServer(handler(&op2Hits))
	defer op2.Close()
	upload := httptest.NewServer(handler(&uploadHits))
	defer upload.Close()

	profile := traffic.DefaultTrafficProfile()
	keys, epID := testCarrierKeys(t)
	cfg := EndpointConfig{
		Endpoint:       op1.URL + "/a.jsp",
		OperationURLs:  []string{op1.URL + "/a.jsp", op2.URL + "/a.jsp"},
		UploadURLs:     []string{upload.URL + "/u.jsp"},
		RouteStrategy:  RouteStrategyRoundRobin,
		TrafficProfile: &profile,
		Keys:           keys,
		EndpointID:     epID,
	}
	carrier, err := NewUnaryHTTPCarrier(cfg)
	if err != nil {
		t.Fatalf("NewUnaryHTTPCarrier: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	for range 4 {
		_, _ = carrier.exchangeOnce(ctx, []byte("wire"))
	}
	if op1Hits.Load() != 2 || op2Hits.Load() != 2 {
		t.Fatalf("operation pool hit counts op1=%d op2=%d, want 2/2", op1Hits.Load(), op2Hits.Load())
	}
	if uploadHits.Load() != 0 {
		t.Fatalf("operation requests hit upload pool %d times", uploadHits.Load())
	}
	uploadCtx := WithRequestClass(ctx, RequestClassUpload)
	for range 3 {
		_, _ = carrier.exchangeOnce(uploadCtx, []byte("wire"))
	}
	if uploadHits.Load() != 3 {
		t.Fatalf("upload pool hits = %d, want 3", uploadHits.Load())
	}
	if op1Hits.Load()+op2Hits.Load() != 4 {
		t.Fatal("upload-class requests must not hit the operation pool")
	}
}

func TestEndpointRouteSelectorAffinityPinning(t *testing.T) {
	selector, err := NewEndpointRouteSelector("https://primary.test/a.jsp",
		[]string{"https://op1.test/a.jsp"},
		[]string{"https://up1.test/a.jsp", "https://up2.test/a.jsp", "https://up3.test/a.jsp"},
		RouteStrategyRoundRobin,
	)
	if err != nil {
		t.Fatalf("NewEndpointRouteSelector: %v", err)
	}
	uploadCtx := WithRequestClass(context.Background(), RequestClassUpload)
	pinnedA := WithRouteAffinityKey(uploadCtx, "upload-session-alpha")
	first := selector.Pick(pinnedA)
	for range 12 {
		if got := selector.Pick(pinnedA); got != first {
			t.Fatalf("pinned affinity pick drifted: got %q, want %q", got, first)
		}
	}

	seen := map[string]bool{}
	for i := range 32 {
		key := "upload-session-" + string(rune('a'+i%26)) + "-" + string(rune('0'+i%10))
		seen[selector.Pick(WithRouteAffinityKey(uploadCtx, key))] = true
	}
	if len(seen) < 2 {
		t.Fatalf("distinct affinity keys should distribute across pool, got %v", seen)
	}
}
