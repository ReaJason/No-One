package app

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"math/big"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"noone/internal/comm/traffic"
	"noone/internal/store"
)

func generateCanaryCACertPEM(t *testing.T, commentCanary string) string {
	t.Helper()
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("ecdsa.GenerateKey: %v", err)
	}
	tmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(20270102),
		Subject:               pkix.Name{CommonName: "NoOne Canary CA"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(24 * time.Hour),
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature,
		BasicConstraintsValid: true,
		IsCA:                  true,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &priv.PublicKey, priv)
	if err != nil {
		t.Fatalf("x509.CreateCertificate: %v", err)
	}
	pemBytes := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	return strings.TrimSpace("# Canary-CA: " + commentCanary + "\n" + string(pemBytes))
}

func TestPlaintextCanaryConservation(t *testing.T) {
	ctx := context.Background()
	svc := OpenTestServiceForCanary(t)

	// Distinct special-character plaintext canaries covering ':', '\'', '"', '$', '@', '%', '\t',
	// multi-script Unicode, '[REDACTED]'-like literal user text, and '••••' literal user text.
	const (
		pskHexCanary     = "deadbeef0123456789abcdefdeadbeef0123456789abcdef0011223344556677"
		profilePass      = "tp:p'w\"$1@2%3-密钥-[REDACTED]-••••-prof"
		proxyCanary      = "socks5://canary_ops:p%3As%27w$rd%25key@127.0.0.1:1080"
		headerKey        = "X-Canary-Secret"
		headerCanary     = "Bearer hdr:k'1\"2$3@4%5\t明文-[REDACTED]-••••-end"
		cookieGateCanary = "gate_k:1'2$3@4%25_[REDACTED]_••••_明文"
		queryKey         = "canary_token"
		queryCanary      = "qry:v'1\"2$3@4%5\t参数-[REDACTED]-••••-end"
		caCommentCanary  = "ca:c'1\"2$3@4%5\t证书-[REDACTED]-••••-pem"
		activityCanary   = "act:a'1\"2$3@4%5\t审计-[REDACTED]-••••-log"
		customMCPCanary  = "noone_custom:m'1\"2$3@4%5\t令牌-[REDACTED]-••••-tok"
	)

	caPEMCanary := generateCanaryCACertPEM(t, caCommentCanary)

	// 1. Custom TrafficProfile with special-character password & custom header/gate carrying canaries.
	tpSpec := traffic.DefaultTrafficProfile()
	tpSpec.Hash = ""
	tpSpec.ID = "canary-profile-v1"
	tpSpec.Name = "Canary Profile '$\"@%"
	tpSpec.Password = profilePass
	tpSpec.Request.Headers = map[string]string{
		"X-Profile-Canary": cookieGateCanary,
	}
	createdTP, err := svc.CreateTrafficProfile(ctx, tpSpec)
	if err != nil {
		t.Fatalf("CreateTrafficProfile: %v", err)
	}
	if createdTP.Password != profilePass {
		t.Fatalf("TrafficProfile.Password = %q, want %q", createdTP.Password, profilePass)
	}

	// 2. Site creation with explicit PSKHex, proxy credentials, custom headers, custom query params, and CA PEM.
	site, err := svc.CreateSite(ctx, CreateSiteInput{
		Name:              "Canary Site 明文 [REDACTED] ••••",
		Runtime:           "php",
		Endpoint:          "https://127.0.0.1:19443/canary.php",
		ProxyMode:         store.SiteProxyModeExternalProxy,
		ProxyURL:          proxyCanary,
		TLSVerify:         true,
		CACertPEM:         caPEMCanary,
		CustomHeaders:     map[string]string{headerKey: headerCanary},
		CustomQueryParams: map[string]string{queryKey: queryCanary},
		TrafficProfileID:  createdTP.ID,
		PSKHex:            pskHexCanary,
	})
	if err != nil {
		t.Fatalf("CreateSite: %v", err)
	}

	gotSite, err := svc.GetSite(ctx, site.ID)
	if err != nil {
		t.Fatalf("GetSite: %v", err)
	}
	assertSiteCanaries(t, "GetSite", gotSite, pskHexCanary, proxyCanary, caPEMCanary, headerKey, headerCanary, queryKey, queryCanary)

	// 3. MCP Token conservation (both generated RotateMCPKey token and special-character UpsertMCPConfig token).
	issuedMCP, err := svc.RotateMCPKey(ctx)
	if err != nil {
		t.Fatalf("RotateMCPKey: %v", err)
	}
	if issuedMCP.Token == "" || issuedMCP.Key.Token != issuedMCP.Token {
		t.Fatalf("RotateMCPKey token mismatch: issued=%q key.Token=%q", issuedMCP.Token, issuedMCP.Key.Token)
	}
	if authCfg, err := svc.AuthenticateMCPToken(ctx, issuedMCP.Token); err != nil || authCfg.Token != issuedMCP.Token {
		t.Fatalf("AuthenticateMCPToken(rotated): cfg=%+v err=%v", authCfg, err)
	}
	if err := svc.store.UpsertMCPConfig(ctx, store.MCPConfig{
		Configured: true,
		Token:      customMCPCanary,
		TokenHash:  sha256Hex(customMCPCanary),
		Status:     "active",
		CreatedAt:  nowRFC3339(),
	}); err != nil {
		t.Fatalf("UpsertMCPConfig(custom): %v", err)
	}
	if authCustom, err := svc.AuthenticateMCPToken(ctx, customMCPCanary); err != nil || authCustom.Token != customMCPCanary {
		t.Fatalf("AuthenticateMCPToken(custom canary): cfg=%+v err=%v", authCustom, err)
	}

	// 4. scriptgen output & workspace script download conservation.
	dlScript, err := svc.DownloadScriptToWorkspaceWithAllOptions(ctx, AdminActor(), site.ID, "canary_site.php", "standalone", nil, nil, nil)
	if err != nil {
		t.Fatalf("DownloadScriptToWorkspaceWithAllOptions: %v", err)
	}
	diskScript, err := os.ReadFile(dlScript.LocalPath)
	if err != nil {
		t.Fatalf("read downloaded script: %v", err)
	}
	if dlScript.Script == nil || dlScript.Script.Content != string(diskScript) || len(diskScript) == 0 {
		t.Fatalf("downloaded script content mismatch (len=%d)", len(diskScript))
	}
	if dlScript.Script.TrafficProfile == nil || dlScript.Script.TrafficProfile.Request.Headers["X-Profile-Canary"] != cookieGateCanary {
		t.Fatalf("script TrafficProfile lost canary header: %+v", dlScript.Script.TrafficProfile)
	}
	if strings.Contains(dlScript.Script.Content, "<SITE_PSK_REDACTED>") {
		t.Fatal("generated script unexpectedly contained redaction placeholder")
	}

	// 5. EncodeSiteShareLink -> DecodeAndValidateSiteShareLink & workspace-to-workspace ImportSiteShareLinks.
	shareItems, err := svc.BuildSiteShareLinks(ctx, CreateSiteShareLinksInput{
		SiteIDs:      []string{site.ID},
		IncludeProxy: true,
	})
	if err != nil || len(shareItems) != 1 {
		t.Fatalf("BuildSiteShareLinks: items=%+v err=%v", shareItems, err)
	}
	decodedPayload, errCode, err := DecodeAndValidateSiteShareLink(shareItems[0].ShareLink)
	if err != nil || errCode != "" {
		t.Fatalf("DecodeAndValidateSiteShareLink: code=%q err=%v", errCode, err)
	}
	if decodedPayload.PSKHex != pskHexCanary ||
		decodedPayload.ProxyURL != proxyCanary ||
		decodedPayload.CACertPEM != caPEMCanary ||
		decodedPayload.CustomHeaders[headerKey] != headerCanary ||
		decodedPayload.CustomQueryParams[queryKey] != queryCanary ||
		decodedPayload.TrafficProfile.Request.Headers["X-Profile-Canary"] != cookieGateCanary {
		t.Fatalf("decoded share link lost canary fields: %+v", decodedPayload)
	}

	peerSvc := OpenTestServiceForCanary(t)
	importRes, err := peerSvc.ImportSiteShareLinks(ctx, ImportSiteShareInput{
		Links:          []string{shareItems[0].ShareLink},
		ConflictPolicy: ShareConflictCreate,
		ProxyMode:      ShareProxyKeep,
	})
	if err != nil || len(importRes.Created) != 1 {
		t.Fatalf("ImportSiteShareLinks: res=%+v err=%v", importRes, err)
	}
	importedSite, err := peerSvc.GetSite(ctx, importRes.Created[0].ID)
	if err != nil {
		t.Fatalf("peerSvc.GetSite: %v", err)
	}
	assertSiteCanaries(t, "ImportedShareSite", importedSite, pskHexCanary, proxyCanary, caPEMCanary, headerKey, headerCanary, queryKey, queryCanary)

	// 6. activity_log & causal_audit_events verbatim conservation.
	svc.logActivityWithDetails(ctx, AdminActor(), "canary.audit", site.ID, activityCanary, "allow", "ok", &store.ActivityDetails{
		Summary:    activityCanary,
		TargetPath: activityCanary,
		Params: map[string]any{
			"header": headerCanary,
			"query":  queryCanary,
			"proxy":  proxyCanary,
		},
		Result: map[string]any{
			"mcp_token": customMCPCanary,
			"psk_hex":   pskHexCanary,
		},
	})
	acts, err := svc.ListActivityFiltered(ctx, store.ActivityFilter{SiteID: site.ID, Action: "canary.audit", Limit: 10})
	if err != nil || len(acts) != 1 || acts[0].Details == nil {
		t.Fatalf("ListActivityFiltered(canary.audit): acts=%+v err=%v", acts, err)
	}
	if acts[0].TargetPath != activityCanary ||
		acts[0].Details.Summary != activityCanary ||
		acts[0].Details.Params["header"] != headerCanary ||
		acts[0].Details.Params["query"] != queryCanary ||
		acts[0].Details.Params["proxy"] != proxyCanary ||
		acts[0].Details.Result["mcp_token"] != customMCPCanary ||
		acts[0].Details.Result["psk_hex"] != pskHexCanary {
		raw, _ := json.Marshal(acts[0])
		t.Fatalf("activity_log mutated canary details: %s", string(raw))
	}

	// 7. ExportDatabase (VACUUM INTO) byte-for-byte relational conservation.
	exportDest := filepath.Join(t.TempDir(), "canary-export.db")
	exportedPath, err := svc.ExportDatabase(ctx, exportDest)
	if err != nil {
		t.Fatalf("ExportDatabase: %v", err)
	}
	exportedStore, err := store.Open(exportedPath)
	if err != nil {
		t.Fatalf("store.Open(exported): %v", err)
	}
	defer func() { _ = exportedStore.Close() }()

	expSite, err := exportedStore.GetSite(ctx, site.ID)
	if err != nil {
		t.Fatalf("exportedStore.GetSite: %v", err)
	}
	assertSiteCanaries(t, "ExportedDatabaseSite", expSite, pskHexCanary, proxyCanary, caPEMCanary, headerKey, headerCanary, queryKey, queryCanary)

	expTP, err := exportedStore.GetTrafficProfile(ctx, createdTP.ID)
	if err != nil || expTP.Password != profilePass {
		t.Fatalf("exportedStore.GetTrafficProfile: tp=%+v err=%v", expTP, err)
	}
	expMCP, err := exportedStore.GetMCPConfig(ctx)
	if err != nil || expMCP.Token != customMCPCanary {
		t.Fatalf("exportedStore.GetMCPConfig: mcp=%+v err=%v", expMCP, err)
	}
	expActs, err := exportedStore.ListActivityFiltered(ctx, store.ActivityFilter{SiteID: site.ID, Action: "canary.audit", Limit: 10})
	if err != nil || len(expActs) != 1 || expActs[0].Details == nil || expActs[0].Details.Params["header"] != headerCanary {
		t.Fatalf("exportedStore.ListActivityFiltered: acts=%+v err=%v", expActs, err)
	}
}

func OpenTestServiceForCanary(t *testing.T) *Service {
	t.Helper()
	svc, err := Open(Options{WorkspaceDir: t.TempDir()})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = svc.Close() })
	return svc
}

func assertSiteCanaries(
	t *testing.T,
	label string,
	site *store.Site,
	wantPSK, wantProxy, wantCAPEM, headerKey, wantHeader, queryKey, wantQuery string,
) {
	t.Helper()
	if site.PSKHex != wantPSK {
		t.Fatalf("%s PSKHex = %q, want %q", label, site.PSKHex, wantPSK)
	}
	if site.ProxyURL != wantProxy {
		t.Fatalf("%s ProxyURL = %q, want %q", label, site.ProxyURL, wantProxy)
	}
	if parsedProxy, err := url.Parse(site.ProxyURL); err != nil {
		t.Fatalf("%s url.Parse(ProxyURL): %v", label, err)
	} else if pw, ok := parsedProxy.User.Password(); !ok || pw != "p:s'w$rd%key" {
		t.Fatalf("%s decoded proxy password = %q (ok=%v), want %q", label, pw, ok, "p:s'w$rd%key")
	}
	if site.CACertPEM != wantCAPEM {
		t.Fatalf("%s CACertPEM = %q, want %q", label, site.CACertPEM, wantCAPEM)
	}
	if got := site.CustomHeaders[headerKey]; got != wantHeader {
		t.Fatalf("%s CustomHeaders[%q] = %q, want %q", label, headerKey, got, wantHeader)
	}
	if got := site.CustomQueryParams[queryKey]; got != wantQuery {
		t.Fatalf("%s CustomQueryParams[%q] = %q, want %q", label, queryKey, got, wantQuery)
	}
}
