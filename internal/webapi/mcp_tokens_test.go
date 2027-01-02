package webapi_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"noone/internal/app"
	"noone/internal/store"
)

func TestMCPTokensWebAPICRUDAndSessionAuthBoundary(t *testing.T) {
	ctx := context.Background()
	srv, svc, sessionToken := newTestServer(t)
	h := srv.Handler()

	sendSession := func(method, path string, payload any) *httptest.ResponseRecorder {
		t.Helper()
		var body []byte
		if payload != nil {
			var err error
			body, err = json.Marshal(payload)
			if err != nil {
				t.Fatalf("marshal payload: %v", err)
			}
		}
		req := httptest.NewRequest(method, "http://127.0.0.1:18760"+path, bytes.NewReader(body))
		req.Header.Set("X-NoOne-Token", sessionToken)
		if payload != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	site, err := svc.CreateSite(ctx, app.CreateSiteInput{
		Name:     "WebAPI-Token-Site",
		Runtime:  "php",
		Endpoint: "http://127.0.0.1:18080/index.php",
	})
	if err != nil {
		t.Fatalf("CreateSite: %v", err)
	}

	// 1. Rotate primary key via legacy /api/mcp/key/rotate and verify it appears in GET /api/mcp/tokens
	rotPrimary := sendSession(http.MethodPost, "/api/mcp/key/rotate", nil)
	if rotPrimary.Code != http.StatusOK {
		t.Fatalf("POST /api/mcp/key/rotate = %d: %s", rotPrimary.Code, rotPrimary.Body.String())
	}

	// 2. Create named orchestrator token via POST /api/mcp/tokens
	createRec := sendSession(http.MethodPost, "/api/mcp/tokens", map[string]any{
		"name":                    "Claude Orchestrator",
		"grant_mode":              "token_direct",
		"site_scope":              "sites",
		"allowed_site_ids":        []string{site.ID},
		"control_scopes":          []string{"site:connect", "mcp:token_issue"},
		"plugin_scopes":           []string{"cmd:exec", "file:read"},
		"allowed_roots":           []string{"/var/www"},
		"auto_bind_created_sites": true,
	})
	if createRec.Code != http.StatusCreated {
		t.Fatalf("POST /api/mcp/tokens = %d: %s", createRec.Code, createRec.Body.String())
	}
	var createResp struct {
		Token store.MCPToken `json:"token"`
	}
	if err := json.Unmarshal(createRec.Body.Bytes(), &createResp); err != nil {
		t.Fatalf("decode create response: %v", err)
	}
	if !strings.HasPrefix(createResp.Token.Token, "noone_") || createResp.Token.GrantMode != "token_direct" {
		t.Fatalf("unexpected created token: %+v", createResp.Token)
	}

	// 3. WebAPI MUST NOT accept MCP Bearer tokens without desktop session token
	bearerReq := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:18760/api/mcp/tokens", http.NoBody)
	bearerReq.Header.Set("Authorization", "Bearer "+createResp.Token.Token)
	bearerRec := httptest.NewRecorder()
	h.ServeHTTP(bearerRec, bearerReq)
	if bearerRec.Code != http.StatusUnauthorized {
		t.Fatalf("GET /api/mcp/tokens with only Bearer token returned %d, want 401", bearerRec.Code)
	}

	// 4. GET /api/mcp/tokens returns full plaintext tokens
	listRec := sendSession(http.MethodGet, "/api/mcp/tokens", nil)
	if listRec.Code != http.StatusOK {
		t.Fatalf("GET /api/mcp/tokens = %d: %s", listRec.Code, listRec.Body.String())
	}
	var listResp struct {
		Tokens []store.MCPToken `json:"tokens"`
	}
	if err := json.Unmarshal(listRec.Body.Bytes(), &listResp); err != nil {
		t.Fatalf("decode list response: %v", err)
	}
	if len(listResp.Tokens) != 2 || !listResp.Tokens[0].IsPrimary || listResp.Tokens[1].Token != createResp.Token.Token {
		t.Fatalf("unexpected listed tokens: %+v", listResp.Tokens)
	}

	// 5. PATCH /api/mcp/tokens/{tokenId} updates fields & status
	patchRec := sendSession(http.MethodPatch, "/api/mcp/tokens/"+createResp.Token.ID, map[string]any{
		"name":   "Claude Orchestrator v2",
		"status": "disabled",
	})
	if patchRec.Code != http.StatusOK {
		t.Fatalf("PATCH /api/mcp/tokens = %d: %s", patchRec.Code, patchRec.Body.String())
	}
	var patchResp struct {
		Token store.MCPToken `json:"token"`
	}
	_ = json.Unmarshal(patchRec.Body.Bytes(), &patchResp)
	if patchResp.Token.Name != "Claude Orchestrator v2" || patchResp.Token.Status != "disabled" {
		t.Fatalf("unexpected patched token: %+v", patchResp.Token)
	}

	// 6. POST /api/mcp/tokens/{tokenId}/rotate rotates secret in plaintext
	rotateRec := sendSession(http.MethodPost, "/api/mcp/tokens/"+createResp.Token.ID+"/rotate", nil)
	if rotateRec.Code != http.StatusOK {
		t.Fatalf("POST /api/mcp/tokens/{id}/rotate = %d: %s", rotateRec.Code, rotateRec.Body.String())
	}
	var rotateResp struct {
		Token store.MCPToken `json:"token"`
	}
	_ = json.Unmarshal(rotateRec.Body.Bytes(), &rotateResp)
	if rotateResp.Token.Token == "" || rotateResp.Token.Token == createResp.Token.Token {
		t.Fatalf("expected rotated secret, got %q (prev=%q)", rotateResp.Token.Token, createResp.Token.Token)
	}

	// 7. Primary desktop key cannot be deleted via DELETE /api/mcp/tokens/platform
	delPrimaryRec := sendSession(http.MethodDelete, "/api/mcp/tokens/platform", nil)
	if delPrimaryRec.Code != http.StatusBadRequest {
		t.Fatalf("DELETE /api/mcp/tokens/platform = %d, want 400: %s", delPrimaryRec.Code, delPrimaryRec.Body.String())
	}

	// 8. DELETE /api/mcp/tokens/{tokenId} revokes named token
	delRec := sendSession(http.MethodDelete, "/api/mcp/tokens/"+createResp.Token.ID, nil)
	if delRec.Code != http.StatusOK {
		t.Fatalf("DELETE /api/mcp/tokens/{id} = %d: %s", delRec.Code, delRec.Body.String())
	}
}
