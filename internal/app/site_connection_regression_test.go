package app

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"noone/internal/comm/envelope"
	"noone/internal/comm/sessiontest"
	"noone/internal/javagen"
)

func newTestService(t *testing.T) *Service {
	t.Helper()
	ws := t.TempDir()
	svc, err := Open(Options{WorkspaceDir: ws, SkipLock: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = svc.Close() })
	return svc
}

func TestRotateJavaFailurePreservesCredential(t *testing.T) {
	svc := newTestService(t)
	ctx := context.Background()
	site, err := svc.CreateSite(ctx, CreateSiteInput{Name: "java", Runtime: "java"})
	if err != nil {
		t.Fatal(err)
	}
	before := site.PSKHex
	if err := svc.store.SetSiteCredentialBound(ctx, site.ID, false); err != nil {
		t.Fatal(err)
	}
	_, err = svc.RotateSiteKeyWithAllOptions(ctx, site.ID, "", "", &javagen.JavaOptions{Container: "invalid"}, nil, nil)
	if !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("expected invalid input, got %v", err)
	}
	unchangedSite, err := svc.store.GetSite(ctx, site.ID)
	if err != nil {
		t.Fatal(err)
	}
	if unchangedSite.PSKHex != before {
		t.Fatal("failed generation replaced the site credential")
	}
	if unchangedSite.CredentialBound {
		t.Fatal("failed generation changed credential binding")
	}
}

func TestCheckConnectionRefreshesHandshakeAndDetectsOfflineEndpoint(t *testing.T) {
	svc := newTestService(t)
	psk := bytes.Repeat([]byte{0x29}, 32)
	var requests atomic.Int32
	ts, _ := sessiontest.NewServer(t, psk, func(_ context.Context, request map[string]any) map[string]any {
		return map[string]any{"status": "ok"}
	})
	serverConfig := ts.Config
	originalHandler := serverConfig.Handler
	serverConfig.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		originalHandler.ServeHTTP(w, r)
	})

	site, err := svc.CreateSite(context.Background(), CreateSiteInput{
		Name: "fresh-handshake", Runtime: "nodejs", Endpoint: ts.URL, PSKHex: hex.EncodeToString(psk),
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.CheckConnection(context.Background(), AdminActor(), site.ID); err != nil {
		t.Fatalf("initial connection: %v", err)
	}
	if _, err := svc.CheckConnection(context.Background(), AdminActor(), site.ID); err != nil {
		t.Fatalf("repeated connection: %v", err)
	}
	if got := requests.Load(); got != 2 {
		t.Fatalf("connection checks sent %d handshake requests, want 2", got)
	}
	ts.Close()
	if _, err := svc.CheckConnection(context.Background(), AdminActor(), site.ID); err == nil {
		t.Fatal("cached capabilities hid the offline endpoint")
	}
}

func TestQueryParamsArePersistedInSQLite(t *testing.T) {
	svc := newTestService(t)
	ctx := context.Background()
	params := map[string]string{"z": "1", "a": "2"}
	site, err := svc.CreateSite(ctx, CreateSiteInput{Name: "query", Runtime: "php", CustomQueryParams: params})
	if err != nil {
		t.Fatal(err)
	}
	stored, err := svc.store.GetSite(ctx, site.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(stored.CustomQueryParamNames) != 2 || stored.CustomQueryParamNames[0] != "a" || stored.CustomQueryParamNames[1] != "z" {
		t.Fatalf("unexpected query names: %v", stored.CustomQueryParamNames)
	}
	if stored.CustomQueryParams["a"] != "2" || stored.CustomQueryParams["z"] != "1" {
		t.Fatalf("unexpected query params: %v", stored.CustomQueryParams)
	}
	if err := svc.store.UpdateSiteConfig(ctx, *stored); err != nil {
		t.Fatal(err)
	}
}

func TestRuntimesMatch(t *testing.T) {
	cases := []struct {
		expected string
		reported string
		want     bool
	}{
		{"java", "java 1.8.0_342", true},
		{"java", "java 17.0.10", true},
		{"php", "php 8.3.6", true},
		{"nodejs", "node v22.1.0", true},
		{"dotnet", "dotnet 8.0.0", true},
		{"asp", "JScript 5.8", true},
		{"asp", "Classic-ASP-JScript", true},
		{"java", "1.8.0_342", true},
		{"java", "21.0.2", true},
		{"php", "8.3.6", true},
		{"php", "7.4.33-1ubuntu1", true},
		{"nodejs", "1.8.0_342", false},
		{"dotnet", "8.3.6", false},
		{"asp", "1.8.0_342", false},
		{"java", "php 8.3.6", false},
		{"php", "java 1.8.0_342", false},
		{"nodejs", "php 8.3.6", false},
	}
	for _, tc := range cases {
		if got := runtimesMatch(tc.expected, tc.reported); got != tc.want {
			t.Errorf("runtimesMatch(%q, %q) = %v, want %v", tc.expected, tc.reported, got, tc.want)
		}
	}
}

func TestTieredJavaConnectorConnectionAndDraftProbeFallBackToGCMSuite(t *testing.T) {
	svc := newTestService(t)
	ctx := context.Background()
	psk := bytes.Repeat([]byte{0x2b}, envelope.KeySize)
	fs := sessiontest.NewFullServer(t, sessiontest.ServerOptions{
		PSK:              psk,
		SupportedSuites:  []envelope.CipherSuite{envelope.SuiteAES128GCM},
		RuntimeLanguage:  "java",
		RuntimeVersion:   "1.8.0_342",
		EnableHTTPDuplex: true,
		StreamStaged:     true,
		Handler: func(_ context.Context, _ map[string]any) map[string]any {
			return map[string]any{"status": "ok"}
		},
	})
	var rejected atomic.Int32
	origHandler := fs.HTTPServer.Config.Handler
	fs.HTTPServer.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, readErr := io.ReadAll(r.Body)
		r.Body = io.NopCloser(bytes.NewReader(raw))
		if readErr == nil && (len(raw) < 2 || raw[2] != 0x3F) {
			if hdr, decodeErr := envelope.DecodeHeader(raw); decodeErr == nil && hdr.CipherSuite != envelope.SuiteAES128GCM {
				rejected.Add(1)
				w.WriteHeader(http.StatusForbidden)
				return
			}
		}
		origHandler.ServeHTTP(w, r)
	})

	site, err := svc.CreateSite(ctx, CreateSiteInput{
		Name:     "tiered-java8",
		Runtime:  "java",
		Endpoint: fs.HTTPServer.URL,
		PSKHex:   hex.EncodeToString(psk),
	})
	if err != nil {
		t.Fatal(err)
	}
	runtimeReported, err := svc.CheckConnection(ctx, AdminActor(), site.ID)
	if err != nil {
		t.Fatalf("CheckConnection: %v", err)
	}
	if !strings.Contains(runtimeReported, "java 1.8.0_342") {
		t.Fatalf("runtimeReported = %q, want java 1.8.0_342", runtimeReported)
	}
	afterCheck := rejected.Load()
	if afterCheck == 0 {
		t.Fatal("CheckConnection did not probe the rejected CTR-HMAC suite before GCM")
	}
	if _, err := svc.UpgradeSiteTransport(ctx, AdminActor(), site.ID, "http_duplex"); err != nil {
		t.Fatalf("UpgradeSiteTransport after suite fallback: %v", err)
	}
	if _, err := svc.DowngradeSiteTransport(ctx, AdminActor(), site.ID); err != nil {
		t.Fatalf("DowngradeSiteTransport: %v", err)
	}
	draft, err := svc.TestDraftConnection(ctx, DraftConnectionInput{
		Runtime:  "java",
		Endpoint: fs.HTTPServer.URL,
		PSKHex:   hex.EncodeToString(psk),
	})
	if err != nil {
		t.Fatalf("TestDraftConnection: %v", err)
	}
	if !draft.OK || !draft.RuntimeMatch || !strings.Contains(draft.RuntimeReported, "java 1.8.0_342") {
		t.Fatalf("unexpected draft result: %+v", draft)
	}
	if rejected.Load() <= afterCheck {
		t.Fatal("TestDraftConnection did not probe the rejected CTR-HMAC suite before GCM")
	}
}
