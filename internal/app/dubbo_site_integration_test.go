package app

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"testing"

	"noone/internal/comm/dubbotest"
	"noone/internal/comm/envelope"
	"noone/internal/comm/handshake"
	"noone/internal/comm/session"
	"noone/internal/comm/traffic"
	"noone/internal/comm/tunnel"
)

func TestDubboEndpointValidation(t *testing.T) {
	valid := map[string]string{
		"dubbo://127.0.0.1:20880":    "dubbo://127.0.0.1:20880",
		"dubbo://127.0.0.1:20880/":   "dubbo://127.0.0.1:20880",
		"dubbo://[::1]:20880":        "dubbo://[::1]:20880",
		"DUBBO://example.local:2889": "dubbo://example.local:2889",
	}
	for raw, want := range valid {
		normalized, err := validateEndpointURL(raw)
		if err != nil {
			t.Fatalf("validateEndpointURL(%q): %v", raw, err)
		}
		if normalized != want {
			t.Fatalf("validateEndpointURL(%q) = %q, want %q", raw, normalized, want)
		}
	}

	invalid := []string{
		"dubbo://",
		"dubbo://:20880",
		"dubbo://127.0.0.1",
		"dubbo://127.0.0.1:0",
		"dubbo://127.0.0.1:65536",
		"dubbo://127.0.0.1:20880/service",
		"dubbo://127.0.0.1:20880?group=a",
		"dubbo://127.0.0.1:20880#fragment",
		"dubbo://user:pass@127.0.0.1:20880",
	}
	for _, raw := range invalid {
		if _, err := validateEndpointURL(raw); !errors.Is(err, ErrInvalidInput) {
			t.Fatalf("validateEndpointURL(%q) error = %v, want ErrInvalidInput", raw, err)
		}
	}
}

func TestDubboSiteConnectsOverRealTCPAndRejectsStreamTransports(t *testing.T) {
	svc := newTestService(t)
	psk := bytes.Repeat([]byte{0x63}, envelope.KeySize)
	server := dubbotest.NewBridgeServer(t, psk, nil)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)

	site, err := svc.CreateSite(ctx, CreateSiteInput{
		Name:     "Dubbo TCP",
		Runtime:  "java",
		Endpoint: server.Endpoint(),
		PSKHex:   hex.EncodeToString(psk),
	})
	if err != nil {
		t.Fatalf("CreateSite: %v", err)
	}
	if site.Endpoint != server.Endpoint() {
		t.Fatalf("stored endpoint = %q, want %q", site.Endpoint, server.Endpoint())
	}
	if site.TrafficProfileID != "nnep-dubbo-tcp-v1" {
		t.Fatalf("default dubbo traffic profile id = %q, want nnep-dubbo-tcp-v1", site.TrafficProfileID)
	}
	result, err := svc.ConnectSite(ctx, AdminActor(), site.ID)
	if err != nil {
		t.Fatalf("ConnectSite: %v", err)
	}
	if result == nil || result.Site == nil || result.Site.ID != site.ID {
		t.Fatalf("ConnectSite result = %+v", result)
	}
	stored, err := svc.store.GetSite(ctx, site.ID)
	if err != nil {
		t.Fatalf("GetSite: %v", err)
	}
	if stored.LastConnectedAt == nil {
		t.Fatal("ConnectSite did not record the successful Dubbo connection")
	}
	if server.HandshakeCount() == 0 {
		t.Fatal("ConnectSite did not send a handshake through the Dubbo bridge")
	}

	if _, err := svc.UpgradeSiteTransport(ctx, AdminActor(), site.ID, "auto"); !isDubboStreamUnsupported(err) {
		t.Fatalf("UpgradeSiteTransport error = %v, want stream_unsupported", err)
	}
	if _, err := svc.DowngradeSiteTransport(ctx, AdminActor(), site.ID); !isDubboStreamUnsupported(err) {
		t.Fatalf("DowngradeSiteTransport error = %v, want stream_unsupported", err)
	}

	siteWithStreamCapabilities := *stored
	siteWithStreamCapabilities.Endpoint = "dubbo://127.0.0.1:20880"
	siteWithStreamCapabilities.Capabilities = &handshake.EndpointCapabilities{
		Capabilities: handshake.Capabilities{
			MemoryResident:   true,
			WebSocketUpgrade: true,
			HTTP2Trailers:    true,
			ChunkedStreaming: true,
		},
	}
	if candidates := CandidateTransportsForSite(&siteWithStreamCapabilities); len(candidates) != 0 {
		t.Fatalf("Dubbo candidate transports = %v, want empty", candidates)
	}
}

func TestDubboSiteProtocolContractAndTunnelHopRejection(t *testing.T) {
	svc := newTestService(t)
	ctx := context.Background()

	if _, err := svc.CreateSite(ctx, CreateSiteInput{
		Name:     "Dubbo Non-Java",
		Runtime:  "php",
		Endpoint: "dubbo://127.0.0.1:20880",
	}); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("non-java dubbo site error = %v, want ErrInvalidInput", err)
	}

	if _, err := svc.CreateSite(ctx, CreateSiteInput{
		Name:              "Dubbo With Query",
		Runtime:           "java",
		Endpoint:          "dubbo://127.0.0.1:20880",
		CustomQueryParams: map[string]string{"group": "prod"},
	}); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("dubbo site with query params error = %v, want ErrInvalidInput", err)
	}

	wsProfile := traffic.DefaultTrafficProfile()
	wsProfile.Protocol = traffic.ProtocolWS
	wsProfile.Hash = ""
	if _, err := svc.CreateSite(ctx, CreateSiteInput{
		Name:           "Dubbo With WS Profile",
		Runtime:        "java",
		Endpoint:       "dubbo://127.0.0.1:20880",
		TrafficProfile: &wsProfile,
	}); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("dubbo site with ws profile error = %v, want ErrInvalidInput", err)
	}

	dubboProfile := traffic.DefaultDubboTrafficProfile()
	if _, err := svc.CreateSite(ctx, CreateSiteInput{
		Name:           "HTTP With Dubbo Profile",
		Runtime:        "java",
		Endpoint:       "http://127.0.0.1:8080/noone",
		TrafficProfile: &dubboProfile,
	}); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("http site with dubbo profile error = %v, want ErrInvalidInput", err)
	}

	dubboSite, err := svc.CreateSite(ctx, CreateSiteInput{
		Name:     "Dubbo Hop Candidate",
		Runtime:  "java",
		Endpoint: "dubbo://127.0.0.1:20880",
	})
	if err != nil {
		t.Fatalf("CreateSite(dubbo): %v", err)
	}

	if _, err := svc.CreateSite(ctx, CreateSiteInput{
		Name:        "Downstream Over Dubbo Hop",
		Runtime:     "java",
		Endpoint:    "http://127.0.0.1:8080/target",
		ProxyMode:   "site_proxy",
		ProxySiteID: dubboSite.ID,
	}); !isTunnelErrorCode(err, tunnel.CodeProxySiteUnsupported) {
		t.Fatalf("CreateSite with dubbo proxy_site_id error = %v, want %s", err, tunnel.CodeProxySiteUnsupported)
	}

	if _, err := svc.CreateTunnelProxy(ctx, AdminActor(), TunnelProxyInput{
		Name:         "Dubbo Outlet",
		OutletSiteID: dubboSite.ID,
		ListenHost:   "127.0.0.1",
		ListenPort:   0,
	}); !isTunnelErrorCode(err, tunnel.CodeProxySiteUnsupported) {
		t.Fatalf("CreateTunnelProxy with dubbo outlet error = %v, want %s", err, tunnel.CodeProxySiteUnsupported)
	}

	if _, err := svc.CreateReverseTunnel(ctx, AdminActor(), ReverseTunnelInput{
		Name:            "Dubbo Reverse",
		SiteID:          dubboSite.ID,
		RemoteBindHost:  "127.0.0.1",
		RemoteBindPort:  19090,
		LocalTargetHost: "127.0.0.1",
		LocalTargetPort: 8080,
	}); !isTunnelErrorCode(err, tunnel.CodeProxySiteUnsupported) {
		t.Fatalf("CreateReverseTunnel with dubbo site error = %v, want %s", err, tunnel.CodeProxySiteUnsupported)
	}

	// Empty endpoint with non-Java runtime and Dubbo traffic profile must be rejected.
	if _, err := svc.CreateSite(ctx, CreateSiteInput{
		Name:             "Empty URL PHP With Dubbo Profile",
		Runtime:          "php",
		Endpoint:         "",
		TrafficProfileID: "nnep-dubbo-tcp-v1",
	}); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("empty endpoint php site with nnep-dubbo-tcp-v1 error = %v, want ErrInvalidInput", err)
	}

	// Empty endpoint with Java runtime and Dubbo traffic profile remains allowed before deployment.
	if _, err := svc.CreateSite(ctx, CreateSiteInput{
		Name:             "Empty URL Java With Dubbo Profile",
		Runtime:          "java",
		Endpoint:         "",
		TrafficProfileID: "nnep-dubbo-tcp-v1",
	}); err != nil {
		t.Fatalf("empty endpoint java site with nnep-dubbo-tcp-v1 failed: %v", err)
	}

	// WebSocket and HTTP profile protocol contract interlock.
	if _, err := svc.CreateSite(ctx, CreateSiteInput{
		Name:             "WS With HTTP Profile",
		Runtime:          "java",
		Endpoint:         "ws://127.0.0.1:8080/ws",
		TrafficProfileID: "nnep-http-raw-v1",
	}); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("ws endpoint with http profile error = %v, want ErrInvalidInput", err)
	}
	if _, err := svc.CreateSite(ctx, CreateSiteInput{
		Name:             "HTTP With WS Profile",
		Runtime:          "java",
		Endpoint:         "http://127.0.0.1:8080/noone",
		TrafficProfileID: "nnep-ws-channel-v1",
	}); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("http endpoint with ws profile error = %v, want ErrInvalidInput", err)
	}
	if _, err := svc.CreateSite(ctx, CreateSiteInput{
		Name:             "WS With WS Profile",
		Runtime:          "java",
		Endpoint:         "ws://127.0.0.1:8080/ws",
		TrafficProfileID: "nnep-ws-channel-v1",
	}); err != nil {
		t.Fatalf("ws endpoint with ws profile failed: %v", err)
	}
}

func TestValidateProxySiteTargetChecksMultiHopAncestors(t *testing.T) {
	svc := newTestService(t)
	snap := &TopologySnapshot{
		MaxHopDepth: 4,
		Nodes: map[string]*SiteProxyTopologyNode{
			"hop-direct": {
				SiteID:      "hop-direct",
				Runtime:     "java",
				Endpoint:    "http://127.0.0.1:8081/noone",
				ProxySiteID: "anc-dubbo",
				Available:   true,
			},
			"anc-dubbo": {
				SiteID:    "anc-dubbo",
				Runtime:   "java",
				Endpoint:  "dubbo://127.0.0.1:20880",
				Available: false,
			},
			"hop-via-php": {
				SiteID:      "hop-via-php",
				Runtime:     "java",
				Endpoint:    "http://127.0.0.1:8082/noone",
				ProxySiteID: "anc-php",
				Available:   true,
			},
			"anc-php": {
				SiteID:    "anc-php",
				Runtime:   "php",
				Endpoint:  "http://127.0.0.1:8083/noone.php",
				Available: true,
			},
			"hop-via-unavail": {
				SiteID:      "hop-via-unavail",
				Runtime:     "java",
				Endpoint:    "http://127.0.0.1:8084/noone",
				ProxySiteID: "anc-unavail",
				Available:   true,
			},
			"anc-unavail": {
				SiteID:    "anc-unavail",
				Runtime:   "java",
				Endpoint:  "http://127.0.0.1:8085/noone",
				Available: false,
			},
		},
	}

	if err := svc.validateProxySiteTarget(snap, "leaf", "hop-direct"); !isTunnelErrorCode(err, tunnel.CodeProxySiteUnsupported) {
		t.Fatalf("multi-hop dubbo ancestor error = %v, want %s", err, tunnel.CodeProxySiteUnsupported)
	}
	if err := svc.validateProxySiteTarget(snap, "leaf", "hop-via-php"); !isTunnelErrorCode(err, tunnel.CodeProxySiteUnsupported) {
		t.Fatalf("multi-hop php ancestor error = %v, want %s", err, tunnel.CodeProxySiteUnsupported)
	}
	if err := svc.validateProxySiteTarget(snap, "leaf", "hop-via-unavail"); !isTunnelErrorCode(err, tunnel.CodeProxySiteUnavailable) {
		t.Fatalf("multi-hop unavailable ancestor error = %v, want %s", err, tunnel.CodeProxySiteUnavailable)
	}
}

func isTunnelErrorCode(err error, code string) bool {
	te, ok := errors.AsType[*tunnel.Error](err)
	return ok && te.Code == code
}

func isDubboStreamUnsupported(err error) bool {
	se, ok := errors.AsType[*session.SessionError](err)
	return ok && se.Code == session.ErrCodeStreamUnsupported
}
