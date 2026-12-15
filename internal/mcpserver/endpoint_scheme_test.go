package mcpserver_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"noone/internal/mcpserver"
)

func TestMCPSiteSupportsWSAndWSSEndpointsAndRedaction(t *testing.T) {
	ctx := context.Background()
	svc := openTestApp(t)
	issued, err := svc.RotateMCPKey(ctx)
	if err != nil {
		t.Fatalf("RotateMCPKey: %v", err)
	}

	mcpSrv := mcpserver.New(svc)
	st, err := mcpSrv.Start("127.0.0.1:0")
	if err != nil {
		t.Fatalf("start mcp server: %v", err)
	}
	defer func() { _ = mcpSrv.Stop(ctx) }()

	sess := connectMCP(t, st.URL, issued.Token)

	assertToolErrorContains(t, ctx, sess, "create_site", map[string]any{
		"name":     "WS-Cred",
		"runtime":  "java",
		"endpoint": "ws://user:pass@127.0.0.1:8080/ws",
	}, "credentials")
	assertToolErrorContains(t, ctx, sess, "create_site", map[string]any{
		"name":     "WSS-Query",
		"runtime":  "java",
		"endpoint": "wss://127.0.0.1:8443/ws?token=secret",
	}, "query")

	wsText := callToolOK(t, ctx, sess, "create_site", map[string]any{
		"name":     "RawWS-Site",
		"runtime":  "java",
		"endpoint": "WS://127.0.0.1:8080/ws#secretfrag",
	})
	var wsCreated struct {
		Site struct {
			ID       string `json:"id"`
			Endpoint string `json:"endpoint"`
		} `json:"site"`
	}
	if err := json.Unmarshal([]byte(wsText), &wsCreated); err != nil {
		t.Fatalf("decode ws create_site: %v (%s)", err, wsText)
	}
	if wsCreated.Site.Endpoint != "ws://127.0.0.1:8080/ws" {
		t.Fatalf("ws endpoint = %q, want %q", wsCreated.Site.Endpoint, "ws://127.0.0.1:8080/ws")
	}
	if strings.Contains(wsText, "secretfrag") {
		t.Fatalf("fragment leaked in create_site response: %s", wsText)
	}

	wssText := callToolOK(t, ctx, sess, "update_site", map[string]any{
		"site_id":    wsCreated.Site.ID,
		"endpoint":   "WSS://127.0.0.1:8443/ws#anotherfrag",
		"tls_verify": true,
	})
	var wssUpdated struct {
		Site struct {
			Endpoint string `json:"endpoint"`
		} `json:"site"`
	}
	if err := json.Unmarshal([]byte(wssText), &wssUpdated); err != nil {
		t.Fatalf("decode wss update_site: %v (%s)", err, wssText)
	}
	if wssUpdated.Site.Endpoint != "wss://127.0.0.1:8443/ws" {
		t.Fatalf("wss endpoint = %q, want %q", wssUpdated.Site.Endpoint, "wss://127.0.0.1:8443/ws")
	}
	if strings.Contains(wssText, "anotherfrag") {
		t.Fatalf("fragment leaked in update_site response: %s", wssText)
	}
}
