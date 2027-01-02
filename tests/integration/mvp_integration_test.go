package integration_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"noone/internal/app"
	"noone/internal/cmdexec"
	"noone/internal/comm/carrier"
	"noone/internal/comm/envelope"
	"noone/internal/comm/handshake"
	"noone/internal/comm/session"
	"noone/internal/diag"
	"noone/internal/fsmanager"
	"noone/internal/httprepeater"
	"noone/internal/mcpserver"
	"noone/internal/scriptgen"
	_ "noone/internal/sqlitedb"
	"noone/internal/store"
	"noone/internal/webapi"
)

func atomicWriteFile(t *testing.T, dst string, data []byte) {
	t.Helper()
	tmp := dst + ".tmp." + fmt.Sprintf("%d", time.Now().UnixNano())
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		t.Fatalf("write tmp %s: %v", tmp, err)
	}
	if err := os.Rename(tmp, dst); err != nil {
		_ = os.Remove(tmp)
		t.Fatalf("rename %s -> %s: %v", tmp, dst, err)
	}
}

func deployScriptToLab(t *testing.T, root string, gen *scriptgen.GeneratedScript) {
	t.Helper()
	runtimeDir := filepath.Join(root, "tests", "lab", "runtime")
	switch gen.Runtime {
	case "php":
		atomicWriteFile(t, filepath.Join(runtimeDir, "php", "web", "noone.php"), []byte(gen.Content))
	case "java":
		filename := "noone.jsp"
		if strings.TrimSpace(gen.Filename) != "" {
			filename = filepath.Base(gen.Filename)
		}
		atomicWriteFile(t, filepath.Join(runtimeDir, "java", "web", filename), []byte(gen.Content))
	case "nodejs":
		dst := filepath.Join(runtimeDir, "node", "deploy", "noone-middleware.js")
		atomicWriteFile(t, dst, []byte(gen.Content))
		now := time.Now().Add(time.Second)
		_ = os.Chtimes(dst, now, now)
	case "dotnet":
		csPath := filepath.Join(runtimeDir, "dotnet", "deploy", "NoOneMiddleware.cs")
		if err := os.WriteFile(csPath, []byte(gen.Content), 0o644); err != nil {
			t.Fatalf("write dotnet middleware cs: %v", err)
		}
		tmpOut := t.TempDir()
		var cmd *exec.Cmd
		if _, err := exec.LookPath("dotnet"); err == nil {
			proj := filepath.Join(root, "tests", "lab", "hosts", "dotnet-middleware", "NoOneMiddleware.csproj")
			cmd = exec.Command("dotnet", "build", proj, "-c", "Release",
				"-p:MiddlewareSource="+csPath,
				"-o", tmpOut, "--nologo", "-v", "quiet")
		} else {
			cmd = exec.Command("docker", "run", "--rm",
				"-v", "noone-dotnet-nuget-cache:/root/.nuget/packages",
				"-v", root+":/repo",
				"-v", csPath+":/tmp/NoOneMiddleware.cs:ro",
				"-v", tmpOut+":/out",
				"-w", "/repo",
				"mcr.microsoft.com/dotnet/sdk:8.0-alpine",
				"dotnet", "build", "/repo/tests/lab/hosts/dotnet-middleware/NoOneMiddleware.csproj",
				"-c", "Release", "-p:MiddlewareSource=/tmp/NoOneMiddleware.cs",
				"-o", "/out", "--nologo", "-v", "quiet")
		}
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("compile generated NoOneMiddleware.cs failed: %v\n%s", err, string(out))
		}
		builtDll := filepath.Join(tmpOut, "NoOneMiddleware.dll")
		dllBytes, err := os.ReadFile(builtDll)
		if err != nil {
			t.Fatalf("read built NoOneMiddleware.dll: %v", err)
		}
		dstDll := filepath.Join(runtimeDir, "dotnet", "deploy", "NoOneMiddleware.dll")
		tmpDll := dstDll + ".tmp"
		if err := os.WriteFile(tmpDll, dllBytes, 0o644); err != nil {
			t.Fatalf("write tmp dotnet dll: %v", err)
		}
		if err := os.Rename(tmpDll, dstDll); err != nil {
			t.Fatalf("atomic swap dotnet dll: %v", err)
		}
		// Advance mtime so the host watcher detects rapid back-to-back rotations.
		now := time.Now().Add(time.Second)
		_ = os.Chtimes(dstDll, now, now)
	default:
		t.Fatalf("unsupported runtime: %s", gen.Runtime)
	}
}

func readFileStr(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatalf("read %s: %v", p, err)
	}
	return string(b)
}

func requireLabMode() bool {
	return envBool("NOONE_REQUIRE_LAB")
}

func checkLabReachable(t *testing.T) {
	t.Helper()
	cli := &http.Client{Timeout: 2 * time.Second}
	resp, err := cli.Get("http://127.0.0.1:28081/")
	if err != nil {
		if requireLabMode() {
			t.Fatalf("Docker lab not running while NOONE_REQUIRE_LAB=1 (run ./scripts/deploy-lab.sh --up-only first): %v", err)
		}
		t.Skipf("Docker lab not running (run ./scripts/deploy-lab.sh --up-only first): %v", err)
	}
	_ = resp.Body.Close()
}

func openTestService(t *testing.T, wsDir string, pingT, collectT, fileT time.Duration) *app.Service {
	t.Helper()
	svc, err := app.Open(app.Options{
		WorkspaceDir:   wsDir,
		PingTimeout:    pingT,
		CollectTimeout: collectT,
		FileTimeout:    fileT,
	})
	if err != nil {
		t.Fatalf("open app service: %v", err)
	}
	return svc
}

type mvpSuiteContext struct {
	ctx            context.Context
	root           string
	wsDir          string
	svc            *app.Service
	caCertPEM      string
	otherCACertPEM string

	siteP    *store.Site
	siteJ    *store.Site
	siteD    *store.Site
	siteN    *store.Site
	allSites []*store.Site

	epP   string
	genP1 *scriptgen.GeneratedScript
	genN1 *scriptgen.GeneratedScript

	mcpSrv       *mcpserver.Server
	platformKey2 *app.IssuedMCPKey
}

func TestFullMVPLifecycle(t *testing.T) {
	checkLabReachable(t)
	root := repoRoot(t)

	seedCmd := exec.Command(filepath.Join(root, "tests", "scripts", "seed-sandbox.sh"))
	if out, err := seedCmd.CombinedOutput(); err != nil {
		t.Fatalf("seed-sandbox failed: %v\n%s", err, string(out))
	}

	wsDir := t.TempDir()
	s := &mvpSuiteContext{
		ctx:            context.Background(),
		root:           root,
		wsDir:          wsDir,
		svc:            openTestService(t, wsDir, 10*time.Second, 30*time.Second, 30*time.Second),
		caCertPEM:      readFileStr(t, filepath.Join(root, "tests", "lab", "certs", "generated", "ca.crt")),
		otherCACertPEM: readFileStr(t, filepath.Join(root, "tests", "lab", "certs", "generated", "other-ca.crt")),
		epP:            "http://127.0.0.1:28081/noone.php",
	}
	defer func() {
		if s.svc != nil {
			_ = s.svc.Close()
		}
	}()

	runMVPGroupA(t, s)
	runMVPGroupB(t, s)
	runMVPGroupC(t, s)
	runMVPGroupD(t, s)
}

func runMVPGroupA(t *testing.T, s *mvpSuiteContext) {
	t.Helper()
	ctx := s.ctx
	svc := s.svc

	var err error
	s.siteP, err = svc.CreateSite(ctx, app.CreateSiteInput{Name: "Site-P-PHP", Runtime: "php"})
	if err != nil {
		t.Fatalf("A01 create P: %v", err)
	}
	s.siteJ, err = svc.CreateSite(ctx, app.CreateSiteInput{Name: "Site-J-Java", Runtime: "java"})
	if err != nil {
		t.Fatalf("A01 create J: %v", err)
	}
	s.siteD, err = svc.CreateSite(ctx, app.CreateSiteInput{Name: "Site-D-DotNet", Runtime: "dotnet"})
	if err != nil {
		t.Fatalf("A01 create D: %v", err)
	}
	s.siteN, err = svc.CreateSite(ctx, app.CreateSiteInput{Name: "Site-N-Node", Runtime: "nodejs"})
	if err != nil {
		t.Fatalf("A01 create N: %v", err)
	}
	s.allSites = []*store.Site{s.siteP, s.siteJ, s.siteD, s.siteN}

	if err := svc.Close(); err != nil {
		t.Fatalf("close svc: %v", err)
	}
	s.svc = openTestService(t, s.wsDir, 10*time.Second, 30*time.Second, 30*time.Second)
	svc = s.svc

	sitesAfterRestart, err := svc.ListSites(ctx, true)
	if err != nil || len(sitesAfterRestart) != 4 {
		t.Fatalf("A01 expected 4 sites after restart, got %d (err=%v)", len(sitesAfterRestart), err)
	}
	for _, st := range sitesAfterRestart {
		if st.LastConnectedAt != nil {
			t.Fatalf("A01 site %s should have nil last_connected_at before deploy", st.Name)
		}
		if len(st.PSKHex) != 64 {
			t.Fatalf("A01 site %s missing persisted psk_hex", st.Name)
		}
	}

	businessURLs := []string{
		"http://127.0.0.1:28081/",
		"http://127.0.0.1:28082/",
		"https://127.0.0.1:28442/",
		"http://127.0.0.1:28084/",
		"http://127.0.0.1:28085/",
		"https://127.0.0.1:28445/",
	}
	for _, u := range businessURLs {
		assertHTTPBusinessOK(t, u)
	}

	s.genP1, err = svc.GenerateScriptWithRequest(ctx, app.AdminActor(), s.siteP.ID, app.GenerateScriptRequest{})
	if err != nil {
		t.Fatalf("A02 gen P: %v", err)
	}
	genJ1, err := svc.GenerateScriptWithRequest(ctx, app.AdminActor(), s.siteJ.ID, app.GenerateScriptRequest{})
	if err != nil {
		t.Fatalf("A02 gen J: %v", err)
	}
	genD1, err := svc.GenerateScriptWithRequest(ctx, app.AdminActor(), s.siteD.ID, app.GenerateScriptRequest{Profile: "aspnet-core"})
	if err != nil {
		t.Fatalf("A02 gen D: %v", err)
	}
	s.genN1, err = svc.GenerateScriptWithRequest(ctx, app.AdminActor(), s.siteN.ID, app.GenerateScriptRequest{})
	if err != nil {
		t.Fatalf("A02 gen N: %v", err)
	}
	for _, g := range []*scriptgen.GeneratedScript{s.genP1, genJ1, genD1, s.genN1} {
		if g.DeployGuide == "" || g.RollbackGuide == "" || g.SHA256 == "" {
			t.Fatalf("A02 generated script %s missing guide/sha256", g.Filename)
		}
		if strings.Contains(g.Content, "NOONE_PSK_HEX") && g.Runtime != "nodejs" {
			t.Fatalf("A02 script %s should inline PSK, not read env var", g.Filename)
		}
		deployScriptToLab(t, s.root, g)
	}
	for _, u := range businessURLs {
		assertHTTPBusinessOK(t, u)
	}

	epJ := "https://127.0.0.1:28443/noone.jsp"
	epD := "https://127.0.0.1:28445/"
	epN := "http://127.0.0.1:28084/"
	tlsFalse := false
	tlsTrue := true

	if _, err := svc.UpdateSite(ctx, s.siteP.ID, app.UpdateSiteInput{Endpoint: &s.epP}); err != nil {
		t.Fatalf("update P endpoint: %v", err)
	}
	if _, err := svc.UpdateSite(ctx, s.siteJ.ID, app.UpdateSiteInput{Endpoint: &epJ, TLSVerify: &tlsFalse}); err != nil {
		t.Fatalf("update J endpoint: %v", err)
	}
	if _, err := svc.UpdateSite(ctx, s.siteD.ID, app.UpdateSiteInput{Endpoint: &epD, TLSVerify: &tlsTrue, CACertPEM: &s.caCertPEM}); err != nil {
		t.Fatalf("update D endpoint: %v", err)
	}
	if _, err := svc.UpdateSite(ctx, s.siteN.ID, app.UpdateSiteInput{Endpoint: &epN}); err != nil {
		t.Fatalf("update N endpoint: %v", err)
	}

	for _, st := range s.allSites {
		res, err := svc.ConnectSite(ctx, app.AdminActor(), st.ID)
		if err != nil {
			t.Fatalf("A03 connect %s failed: %v", st.Name, err)
		}
		if !res.AutoCollected || res.InitialSnapshot == nil {
			t.Fatalf("A03 connect %s expected auto-collected initial snapshot, got collected=%v err=%s", st.Name, res.AutoCollected, res.AutoCollectErr)
		}
		if res.InitialSnapshot.SummaryText == "" || len(res.InitialSnapshot.SummaryText) > 2048 {
			t.Fatalf("A03 %s summary length %d out of (0,2048]", st.Name, len(res.InitialSnapshot.SummaryText))
		}
		if !strings.Contains(res.InitialSnapshot.SummaryText, res.InitialSnapshot.RunID) {
			t.Fatalf("A03 %s summary missing run_id", st.Name)
		}
		t.Logf("A03 connected %s (runtime=%s) auto_snapshot=%s summary_bytes=%d",
			st.Name, res.RuntimeReported, res.InitialSnapshot.RunID, len(res.InitialSnapshot.SummaryText))
	}

	t.Run("A03_BufferingProxyHTTPDuplex", func(t *testing.T) {
		nodeSite, err := svc.GetSite(ctx, s.siteN.ID)
		if err != nil {
			t.Fatalf("get Node site: %v", err)
		}
		nodePSK, err := hex.DecodeString(nodeSite.PSKHex)
		if err != nil || len(nodePSK) != 32 {
			t.Fatalf("decode Node PSK: %v", err)
		}
		baseIDRaw, err := hex.DecodeString(s.genN1.SiteBaseIDHex)
		if err != nil || len(baseIDRaw) != envelope.SiteBaseIDSize {
			t.Fatalf("decode Node site base ID: %v", err)
		}
		var baseID [envelope.SiteBaseIDSize]byte
		copy(baseID[:], baseIDRaw)
		manager := session.NewManager()
		defer manager.Close()
		endpoint, err := manager.RegisterSite(session.SiteSpec{
			SiteID: "lab-buffered-proxy", SiteBaseID: baseID, PSK: nodePSK,
			Endpoint: "http://127.0.0.1:28090/", Timeout: 10 * time.Second,
		})
		if err != nil {
			t.Fatalf("register buffering proxy endpoint: %v", err)
		}
		streamCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		if _, err := endpoint.UpgradeTransport(streamCtx, "auto"); err != nil {
			t.Fatalf("upgrade transport through buffering proxy: %v", err)
		}
		echo, err := endpoint.OpenStream(streamCtx, "echo", map[string]any{})
		if err != nil {
			t.Fatalf("open echo through buffering proxy: %v", err)
		}
		defer func() { _ = echo.Close() }()
		payload := bytes.Repeat([]byte{0x5a}, 300*1024)
		if _, err := echo.Write(payload); err != nil {
			t.Fatalf("write echo through buffering proxy: %v", err)
		}
		if err := echo.CloseWrite(); err != nil {
			t.Fatalf("close echo upload through buffering proxy: %v", err)
		}
		received, err := io.ReadAll(echo)
		if err != nil {
			t.Fatalf("read echo through buffering proxy: %v", err)
		}
		if !bytes.Equal(received, payload) {
			t.Fatalf("buffering proxy echo mismatch: got %d bytes, want %d", len(received), len(payload))
		}
		if got := endpoint.ActiveTransport(); got != handshake.TransportHTTPDuplex {
			t.Fatalf("buffering proxy active transport = %q, want %q", got, handshake.TransportHTTPDuplex)
		}
	})

	t.Run("A03_JavaJSPXEndpoint", func(t *testing.T) {
		jspxEndpoint := "https://127.0.0.1:28443/noone.jspx"
		jspxSite, err := svc.CreateSite(ctx, app.CreateSiteInput{
			Name:      "Lab-Java-JSPX",
			Runtime:   "java",
			Endpoint:  jspxEndpoint,
			TLSVerify: false,
		})
		if err != nil {
			t.Fatalf("create Java JSPX site: %v", err)
		}
		t.Cleanup(func() {
			_ = svc.DeleteSite(ctx, jspxSite.ID)
			_ = os.Remove(filepath.Join(s.root, "tests", "lab", "runtime", "java", "web", "noone.jspx"))
		})
		genJSPX, err := svc.GenerateScriptWithRequest(ctx, app.AdminActor(), jspxSite.ID, app.GenerateScriptRequest{Profile: "jspx"})
		if err != nil {
			t.Fatalf("generate Java JSPX script: %v", err)
		}
		if genJSPX.Filename != "noone.jspx" || genJSPX.Profile != "jspx" {
			t.Fatalf("generated JSPX metadata = %s/%s, want jspx/noone.jspx", genJSPX.Profile, genJSPX.Filename)
		}
		deployScriptToLab(t, s.root, genJSPX)

		fallbackClient := &http.Client{
			Timeout:   10 * time.Second,
			Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}},
		}
		fbResp, err := fallbackClient.Get(jspxEndpoint)
		if err != nil {
			t.Fatalf("GET deployed noone.jspx fallback: %v", err)
		}
		fbBody, err := io.ReadAll(fbResp.Body)
		_ = fbResp.Body.Close()
		if err != nil {
			t.Fatalf("read noone.jspx fallback body: %v", err)
		}
		if fbResp.StatusCode != http.StatusOK || string(fbBody) != `{"status":"ok"}` {
			t.Fatalf("noone.jspx fallback = (%d, %q), want (200, %q)", fbResp.StatusCode, string(fbBody), `{"status":"ok"}`)
		}

		connRes, err := svc.ConnectSite(ctx, app.AdminActor(), jspxSite.ID)
		if err != nil {
			t.Fatalf("connect Java JSPX site: %v", err)
		}
		if !connRes.AutoCollected || connRes.InitialSnapshot == nil {
			t.Fatalf("Java JSPX expected auto-collected snapshot, got collected=%v err=%s", connRes.AutoCollected, connRes.AutoCollectErr)
		}
		upgraded, err := svc.UpgradeSiteTransport(ctx, app.AdminActor(), jspxSite.ID, "http_duplex")
		if err != nil {
			t.Fatalf("upgrade Java JSPX transport to http_duplex: %v", err)
		}
		if upgraded.ActiveTransport != string(handshake.TransportHTTPDuplex) {
			t.Fatalf("Java JSPX active transport = %q, want %q", upgraded.ActiveTransport, handshake.TransportHTTPDuplex)
		}
		downgraded, err := svc.DowngradeSiteTransport(ctx, app.AdminActor(), jspxSite.ID)
		if err != nil {
			t.Fatalf("downgrade Java JSPX transport: %v", err)
		}
		if downgraded.ActiveTransport != string(handshake.TransportUnaryHTTP) {
			t.Fatalf("Java JSPX downgraded transport = %q, want %q", downgraded.ActiveTransport, handshake.TransportUnaryHTTP)
		}
	})

	t.Run("A03_WrongPSK", func(t *testing.T) {
		pSite, err := svc.GetSite(ctx, s.siteP.ID)
		if err != nil {
			t.Fatal(err)
		}
		badPSK := strings.Repeat("ff", 32)
		if strings.EqualFold(pSite.PSKHex, badPSK) {
			badPSK = strings.Repeat("ee", 32)
		}
		wrongSite, err := svc.CreateSite(ctx, app.CreateSiteInput{
			Name:     "Wrong-PSK",
			Runtime:  "php",
			Endpoint: s.epP,
			PSKHex:   badPSK,
		})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := svc.ConnectSite(ctx, app.AdminActor(), wrongSite.ID); err == nil {
			t.Fatalf("expected wrong PSK connect to fail")
		}
		snaps, _ := svc.ListSnapshots(ctx, wrongSite.ID, 10)
		if len(snaps) != 0 {
			t.Fatalf("wrong PSK should not create snapshots, got %d", len(snaps))
		}
	})

	t.Run("A04_FailureModesAndTLS", func(t *testing.T) {
		bizEp := "http://127.0.0.1:28089/business-only"
		sBiz, _ := svc.CreateSite(ctx, app.CreateSiteInput{Name: "BizOnly", Runtime: "php", Endpoint: bizEp})
		_, err := svc.CheckConnection(ctx, app.AdminActor(), sBiz.ID)
		if te, ok := errors.AsType[*carrier.TransportError](err); !ok || te.Code != carrier.TransportErrUnauthenticated {
			t.Fatalf("expected unauthenticated_response for plain HTTP 200, got %v", err)
		}

		epJCA := "https://127.0.0.1:28442/noone.jsp"
		sBadCA, _ := svc.CreateSite(ctx, app.CreateSiteInput{
			Name: "J-BadCA", Runtime: "java", Endpoint: epJCA, TLSVerify: true, CACertPEM: s.otherCACertPEM,
		})
		jSite, _ := svc.GetSite(ctx, s.siteJ.ID)
		_ = svc.SetSitePSKHex(ctx, sBadCA.ID, jSite.PSKHex)
		_, err = svc.CheckConnection(ctx, app.AdminActor(), sBadCA.ID)
		if te, ok := errors.AsType[*carrier.TransportError](err); !ok || te.Code != carrier.TransportErrTLSVerifyFailed {
			t.Fatalf("expected tls_verify_failed with mismatched CA, got %v", err)
		}
		_, _ = svc.UpdateSite(ctx, sBadCA.ID, app.UpdateSiteInput{CACertPEM: &s.caCertPEM})
		if _, err := svc.CheckConnection(ctx, app.AdminActor(), sBadCA.ID); err != nil {
			t.Fatalf("expected matching custom CA to succeed, got %v", err)
		}

		var targetHits atomic.Int32
		targetSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			targetHits.Add(1)
			w.WriteHeader(http.StatusOK)
		}))
		defer targetSrv.Close()
		redirSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, targetSrv.URL, http.StatusFound)
		}))
		defer redirSrv.Close()
		sRedir, _ := svc.CreateSite(ctx, app.CreateSiteInput{Name: "Redir", Runtime: "php", Endpoint: redirSrv.URL})
		_, err = svc.CheckConnection(ctx, app.AdminActor(), sRedir.ID)
		if te, ok := errors.AsType[*carrier.TransportError](err); !ok || te.Code != carrier.TransportErrRedirectBlocked {
			t.Fatalf("expected redirect_blocked, got %v", err)
		}
		if targetHits.Load() != 0 {
			t.Fatalf("redirect target should receive 0 requests, got %d", targetHits.Load())
		}

		slowSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			select {
			case <-r.Context().Done():
			case <-time.After(3 * time.Second):
			}
		}))
		defer slowSrv.Close()
		fastWS := t.TempDir()
		fastSvc := openTestService(t, fastWS, 400*time.Millisecond, 500*time.Millisecond, 500*time.Millisecond)
		defer func() { _ = fastSvc.Close() }()
		sSlow, _ := fastSvc.CreateSite(ctx, app.CreateSiteInput{Name: "Slow", Runtime: "php", Endpoint: slowSrv.URL})
		_, _, err = fastSvc.CollectSnapshot(ctx, app.AdminActor(), sSlow.ID, "")
		if te, ok := errors.AsType[*carrier.TransportError](err); !ok || te.Code != carrier.TransportErrTimeout {
			t.Fatalf("expected timeout error, got %v", err)
		}
		runs, _ := fastSvc.ListRuns(ctx, sSlow.ID, 5)
		if len(runs) == 0 || runs[0].Status != "failed" || runs[0].ErrorCode != "timeout" {
			t.Fatalf("expected run failed(timeout), got %+v", runs)
		}

		var missHits atomic.Int32
		missSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			missHits.Add(1)
			w.WriteHeader(http.StatusOK)
		}))
		defer missSrv.Close()
		sMiss, _ := svc.CreateSite(ctx, app.CreateSiteInput{Name: "MissingCred", Runtime: "php", Endpoint: missSrv.URL})
		_ = svc.DeleteSiteCredential(ctx, sMiss.ID)
		_, err = svc.CheckConnection(ctx, app.AdminActor(), sMiss.ID)
		if !errors.Is(err, app.ErrCredentialMissing) {
			t.Fatalf("expected ErrCredentialMissing, got %v", err)
		}
		if missHits.Load() != 0 {
			t.Fatalf("missing credential should send 0 requests, got %d", missHits.Load())
		}
	})

	t.Run("A05_ReexportAndKeyRotation", func(t *testing.T) {
		genP2, err := svc.GenerateScriptWithRequest(ctx, app.AdminActor(), s.siteP.ID, app.GenerateScriptRequest{})
		if err != nil {
			t.Fatal(err)
		}
		if genP2.SHA256 != s.genP1.SHA256 {
			t.Fatalf("re-export should reuse existing PSK and produce identical script")
		}
		if _, err := svc.CheckConnection(ctx, app.AdminActor(), s.siteP.ID); err != nil {
			t.Fatalf("existing deployment should still connect after re-export: %v", err)
		}
		genPRot, err := svc.RotateSiteKeyWithAllOptions(ctx, s.siteP.ID, "", "", nil, nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		if genPRot.SHA256 == s.genP1.SHA256 {
			t.Fatalf("rotated script must differ from old script")
		}
		if _, err := svc.CheckConnection(ctx, app.AdminActor(), s.siteP.ID); err == nil {
			t.Fatalf("connecting before redeploying rotated script must fail")
		}
		deployScriptToLab(t, s.root, genPRot)
		if _, err := svc.CheckConnection(ctx, app.AdminActor(), s.siteP.ID); err != nil {
			t.Fatalf("connecting after redeploying rotated script failed: %v", err)
		}
		if _, err := svc.CheckConnection(ctx, app.AdminActor(), s.siteJ.ID); err != nil {
			t.Fatalf("other site J should be unaffected by P rotation: %v", err)
		}
	})

	t.Run("A06_FourRuntimeSnapshotsAndManualRefresh", func(t *testing.T) {
		for _, st := range s.allSites {
			snap, _, err := svc.CollectSnapshot(ctx, app.AdminActor(), st.ID, "")
			if err != nil {
				t.Fatalf("manual refresh %s failed: %v", st.Name, err)
			}
			snaps, err := svc.ListSnapshots(ctx, st.ID, 10)
			if err != nil || len(snaps) < 2 {
				t.Fatalf("expected >= 2 snapshots for %s (auto + manual), got %d", st.Name, len(snaps))
			}
			body := mustDecodeSysInfoSnapshot(t, snap.BodyJSON)
			if body.Runtime.Language != st.Runtime {
				t.Fatalf("%s expected runtime %s, got %s", st.Name, st.Runtime, body.Runtime.Language)
			}
			if st.Runtime == "php" {
				if body.Memory == nil || body.Memory.Model != diag.MemoryModelRequestScoped {
					t.Fatalf("PHP expected request_scoped memory model, got %+v", body.Memory)
				}
			} else {
				if body.Memory == nil || body.Memory.Model != diag.MemoryModelProcessHeap {
					t.Fatalf("%s expected process_heap memory model, got %+v", st.Name, body.Memory)
				}
			}
			if len(body.Env) < 3 {
				t.Fatalf("%s expected full environment variables collected, got %d (%+v)", st.Name, len(body.Env), body.Env)
			}
			if body.Env["SERVICE_NAME"] == "" || !strings.HasPrefix(body.Env["TEST_SECRET_CANARY"], "lab-secret-must-not-leak-") {
				t.Fatalf("%s expected non-allowlisted env vars SERVICE_NAME and TEST_SECRET_CANARY, got %+v", st.Name, body.Env)
			}
			if len(snap.SummaryText) > 2048 {
				t.Fatalf("%s summary exceeds 2048 bytes: %d", st.Name, len(snap.SummaryText))
			}
		}
	})

	t.Run("A07_OfflineHistoryPreserved", func(t *testing.T) {
		beforeSnaps, _ := svc.ListSnapshots(ctx, s.siteP.ID, 10)
		latestID := beforeSnaps[0].RunID
		runsBefore, _ := svc.ListRuns(ctx, s.siteP.ID, 20)
		deadEp := "http://127.0.0.1:1/unreachable"
		_, _ = svc.UpdateSite(ctx, s.siteP.ID, app.UpdateSiteInput{Endpoint: &deadEp})
		_, _ = svc.ConfirmCredentialBinding(ctx, s.siteP.ID)
		if _, _, err := svc.CollectSnapshot(ctx, app.AdminActor(), s.siteP.ID, ""); err == nil {
			t.Fatalf("expected unreachable collection to fail")
		}
		afterSnaps, _ := svc.ListSnapshots(ctx, s.siteP.ID, 10)
		if afterSnaps[0].RunID != latestID {
			t.Fatalf("failed collection must not overwrite latest succeeded snapshot")
		}
		runsAfter, _ := svc.ListRuns(ctx, s.siteP.ID, 20)
		if len(runsAfter) != len(runsBefore)+1 || runsAfter[0].Status != "failed" {
			t.Fatalf("expected new failed run recorded, got %+v", runsAfter[0])
		}
		_, _ = svc.UpdateSite(ctx, s.siteP.ID, app.UpdateSiteInput{Endpoint: &s.epP})
		_, _ = svc.ConfirmCredentialBinding(ctx, s.siteP.ID)
		if _, _, err := svc.CollectSnapshot(ctx, app.AdminActor(), s.siteP.ID, ""); err != nil {
			t.Fatalf("recovery collect on P failed: %v", err)
		}
	})

	t.Run("A08_ConcurrencyDedupAndCrashRecovery", func(t *testing.T) {
		barrier := make(chan struct{})
		entered := make(chan struct{}, 2)
		var hits atomic.Int32
		barrierSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			hits.Add(1)
			select {
			case entered <- struct{}{}:
			default:
			}
			<-barrier
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("plain"))
		}))
		defer barrierSrv.Close()

		cWS := t.TempDir()
		cSvc := openTestService(t, cWS, 5*time.Second, 5*time.Second, 5*time.Second)
		s1, _ := cSvc.CreateSite(ctx, app.CreateSiteInput{Name: "Barrier1", Runtime: "php", Endpoint: barrierSrv.URL})

		var wg sync.WaitGroup
		wg.Go(func() {
			_, _, _ = cSvc.CollectSnapshot(ctx, app.AdminActor(), s1.ID, "")
		})
		<-entered

		_, _, err := cSvc.CollectSnapshot(ctx, app.AdminActor(), s1.ID, "")
		if !errors.Is(err, store.ErrAlreadyRunning) {
			t.Fatalf("expected ErrAlreadyRunning on concurrent collect, got %v", err)
		}
		if hits.Load() != 1 {
			t.Fatalf("expected exactly 1 upstream hit during concurrent dedup, got %d", hits.Load())
		}
		close(barrier)
		wg.Wait()

		_, _, err = cSvc.Store().StartCollectionRun(ctx, store.CollectionRun{
			ID:        "run_crashed_sim",
			SiteID:    s1.ID,
			StartedAt: time.Now().UTC().Format(time.RFC3339Nano),
		})
		if err != nil {
			t.Fatalf("seed crashed run: %v", err)
		}
		_ = cSvc.Close()

		cSvc2 := openTestService(t, cWS, 5*time.Second, 5*time.Second, 5*time.Second)
		defer func() { _ = cSvc2.Close() }()
		run, err := cSvc2.Store().GetRun(ctx, "run_crashed_sim")
		if err != nil || run.Status != "interrupted" {
			t.Fatalf("expected crashed run recovered as interrupted, got %+v (err=%v)", run, err)
		}
	})

	t.Run("A09_EndpointChangeAndArchive", func(t *testing.T) {
		var newAddrHits atomic.Int32
		newSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			newAddrHits.Add(1)
			w.WriteHeader(http.StatusOK)
		}))
		defer newSrv.Close()

		newEp := newSrv.URL
		sCopy, _ := svc.CreateSite(ctx, app.CreateSiteInput{Name: "ArchTest", Runtime: "php", Endpoint: s.epP})
		pSite, _ := svc.GetSite(ctx, s.siteP.ID)
		_ = svc.SetSitePSKHex(ctx, sCopy.ID, pSite.PSKHex)
		if _, err := svc.ConnectSite(ctx, app.AdminActor(), sCopy.ID); err != nil {
			t.Fatalf("connect ArchTest: %v", err)
		}

		updated, err := svc.UpdateSite(ctx, sCopy.ID, app.UpdateSiteInput{Endpoint: &newEp})
		if err != nil || updated.CredentialBound {
			t.Fatalf("endpoint change must set CredentialBound=false")
		}
		if _, err := svc.CheckConnection(ctx, app.AdminActor(), sCopy.ID); !errors.Is(err, app.ErrCredentialUnbound) {
			t.Fatalf("expected ErrCredentialUnbound after endpoint change, got %v", err)
		}
		if newAddrHits.Load() != 0 {
			t.Fatalf("old PSK must not be sent to new endpoint before reconfirm, hits=%d", newAddrHits.Load())
		}

		_, _ = svc.UpdateSite(ctx, sCopy.ID, app.UpdateSiteInput{Endpoint: &s.epP})
		_, _ = svc.ConfirmCredentialBinding(ctx, sCopy.ID)
		if _, err := svc.ArchiveSite(ctx, sCopy.ID); err != nil {
			t.Fatal(err)
		}
		snaps, err := svc.ListSnapshots(ctx, sCopy.ID, 10)
		if err != nil || len(snaps) == 0 {
			t.Fatalf("archived site history must remain readable")
		}
		if _, err := svc.CheckConnection(ctx, app.AdminActor(), sCopy.ID); !errors.Is(err, app.ErrSiteArchived) {
			t.Fatalf("archived site check_connection must fail with ErrSiteArchived, got %v", err)
		}
		if _, err := svc.FileList(ctx, app.AdminActor(), sCopy.ID, fsmanager.ListRequest{Path: "/sandbox"}); !errors.Is(err, app.ErrSiteArchived) {
			t.Fatalf("archived site file_list must fail with ErrSiteArchived, got %v", err)
		}
	})
}

func runMVPGroupB(t *testing.T, s *mvpSuiteContext) {
	t.Helper()
	ctx := s.ctx
	svc := s.svc

	uploadPayload := make([]byte, 1650*1024)
	if _, err := rand.Read(uploadPayload); err != nil {
		t.Fatal(err)
	}
	uploadSum := sha256.Sum256(uploadPayload)
	uploadShaHex := hex.EncodeToString(uploadSum[:])

	for _, st := range s.allSites {
		t.Run("GroupB_"+st.Runtime, func(t *testing.T) {
			t.Run("B01_FileList", func(t *testing.T) {
				seenNames := map[string]bool{}
				totalListed := 0
				for page := 1; page <= 6; page++ {
					lr, err := svc.FileList(ctx, app.AdminActor(), st.ID, fsmanager.ListRequest{
						Path: "/sandbox/many", Page: page, PageSize: 50, Sort: "name", Order: "asc",
					})
					if err != nil {
						t.Fatalf("B01 list page %d: %v", page, err)
					}
					if lr.Total != 260 {
						t.Fatalf("B01 expected total=260, got %d", lr.Total)
					}
					for _, e := range lr.Entries {
						if seenNames[e.Name] {
							t.Fatalf("B01 duplicate entry %s on page %d", e.Name, page)
						}
						seenNames[e.Name] = true
					}
					totalListed += len(lr.Entries)
					if page < 6 && !lr.HasMore {
						t.Fatalf("B01 expected has_more=true on page %d", page)
					}
					if page == 6 && lr.HasMore {
						t.Fatalf("B01 expected has_more=false on page 6")
					}
				}
				if totalListed != 260 {
					t.Fatalf("B01 expected 260 unique entries across pages, got %d", totalListed)
				}

				lrDesc, err := svc.FileList(ctx, app.AdminActor(), st.ID, fsmanager.ListRequest{
					Path: "/sandbox/many", Page: 1, PageSize: 10, Sort: "size", Order: "desc",
				})
				if err != nil {
					t.Fatalf("B01 sort desc: %v", err)
				}
				if lrDesc.Entries[0].Size < lrDesc.Entries[len(lrDesc.Entries)-1].Size {
					t.Fatalf("B01 size desc sort broken: first=%d last=%d", lrDesc.Entries[0].Size, lrDesc.Entries[len(lrDesc.Entries)-1].Size)
				}

				_, err = svc.FileList(ctx, app.AdminActor(), st.ID, fsmanager.ListRequest{Path: "/sandbox/no_such_dir_xyz"})
				if !isFSErrorCode(err, "path_not_found") {
					t.Fatalf("B01 expected path_not_found, got %v", err)
				}
			})

			t.Run("B02_FileRead", func(t *testing.T) {
				smallR, err := svc.FileRead(ctx, app.AdminActor(), st.ID, fsmanager.ReadRequest{Path: "/sandbox/hello.txt", Mode: "bytes"})
				if err != nil || smallR.IsBinary || !strings.Contains(smallR.ContentText, "Hello from NoOne lab") {
					t.Fatalf("B02 small read failed: %+v err=%v", smallR, err)
				}

				hostLogBytes, err := os.ReadFile(filepath.Join(s.root, "tests", "lab", "runtime", mapLangDir(st.Runtime), "sandbox", "large.log"))
				if err != nil {
					t.Fatalf("read host large.log: %v", err)
				}
				wantLogSha := sha256.Sum256(hostLogBytes)
				hLog := sha256.New()
				var off int64
				pages := 0
				for {
					r, err := svc.FileRead(ctx, app.AdminActor(), st.ID, fsmanager.ReadRequest{
						Path: "/sandbox/large.log", Mode: "bytes", Offset: off, Limit: 262144,
					})
					if err != nil {
						t.Fatalf("B02 byte page offset=%d: %v", off, err)
					}
					if r.IsBinary {
						t.Fatalf("B02 large.log misdetected as binary")
					}
					hLog.Write(r.Content)
					off = r.NextOffset
					pages++
					if r.EOF {
						break
					}
				}
				if pages < 4 {
					t.Fatalf("B02 expected >= 4 pages for >1 MiB log, got %d", pages)
				}
				if hex.EncodeToString(hLog.Sum(nil)) != hex.EncodeToString(wantLogSha[:]) {
					t.Fatalf("B02 paginated byte read SHA-256 mismatch!")
				}

				var lines450 strings.Builder
				for i := 1; i <= 450; i++ {
					fmt.Fprintf(&lines450, "row-%03d\n", i)
				}
				if _, err := svc.FileWrite(ctx, app.AdminActor(), st.ID, fsmanager.WriteRequest{
					Path: "/sandbox/lines450.txt", Content: []byte(lines450.String()), Overwrite: true,
				}); err != nil {
					t.Fatalf("B02 seed lines450.txt: %v", err)
				}
				var reassembledLines strings.Builder
				startL := 1
				linePages := 0
				for {
					lr, err := svc.FileRead(ctx, app.AdminActor(), st.ID, fsmanager.ReadRequest{
						Path: "/sandbox/lines450.txt", Mode: "lines", StartLine: startL, Limit: 200,
					})
					if err != nil {
						t.Fatalf("B02 lines page start=%d: %v", startL, err)
					}
					reassembledLines.Write(lr.Content)
					linePages++
					if lr.EOF {
						break
					}
					if int(lr.NextOffset) <= startL {
						t.Fatalf("B02 line pagination stuck at %d", startL)
					}
					startL = int(lr.NextOffset)
				}
				if linePages != 3 || reassembledLines.String() != lines450.String() {
					t.Fatalf("B02 expected 3 line pages totaling 450 lines, got pages=%d len=%d want=%d",
						linePages, reassembledLines.Len(), lines450.Len())
				}
				_, _ = svc.FileDelete(ctx, app.AdminActor(), st.ID, fsmanager.DeleteRequest{Path: "/sandbox/lines450.txt"})

				binR, err := svc.FileRead(ctx, app.AdminActor(), st.ID, fsmanager.ReadRequest{Path: "/sandbox/sample.png", Mode: "bytes"})
				if err != nil || !binR.IsBinary || binR.Encoding != "binary" {
					t.Fatalf("B02 sample.png must be detected as binary, got isBin=%v enc=%s err=%v", binR.IsBinary, binR.Encoding, err)
				}
			})

			t.Run("B03_FileWrite", func(t *testing.T) {
				wr, err := svc.FileWrite(ctx, app.AdminActor(), st.ID, fsmanager.WriteRequest{
					Path: "/sandbox/written.txt", Content: []byte("v1-content"), Overwrite: true,
				})
				if err != nil || wr.BytesWritten != 10 {
					t.Fatalf("B03 write failed: %+v err=%v", wr, err)
				}
				_, err = svc.FileWrite(ctx, app.AdminActor(), st.ID, fsmanager.WriteRequest{
					Path: "/sandbox/written.txt", Content: []byte("v2"), Overwrite: false,
				})
				if !isFSErrorCode(err, "already_exists") {
					t.Fatalf("B03 expected already_exists with overwrite=0, got %v", err)
				}
				_, err = svc.FileWrite(ctx, app.AdminActor(), st.ID, fsmanager.WriteRequest{
					Path: "/sandbox/deep_missing/a/b.txt", Content: []byte("hi"), CreateParents: false, Overwrite: true,
				})
				if !isFSErrorCode(err, "path_not_found") {
					t.Fatalf("B03 expected path_not_found with create_parents=0, got %v", err)
				}
				if _, err := svc.FileWrite(ctx, app.AdminActor(), st.ID, fsmanager.WriteRequest{
					Path: "/sandbox/deep_created/a/b.txt", Content: []byte("deep-ok"), CreateParents: true, Overwrite: true,
				}); err != nil {
					t.Fatalf("B03 write with create_parents=1 failed: %v", err)
				}
				_, err = svc.FileWrite(ctx, app.AdminActor(), st.ID, fsmanager.WriteRequest{
					Path: "/sandbox/readonly_dir/denied.txt", Content: []byte("nope"), Overwrite: true,
				})
				if !isFSErrorCode(err, "permission_denied") {
					t.Fatalf("B03 expected permission_denied on readonly_dir, got %v", err)
				}
			})

			t.Run("B04_ChunkedUpload", func(t *testing.T) {
				upRes, err := svc.FileUploadReader(ctx, app.AdminActor(), st.ID, "/sandbox/uploaded.bin",
					bytes.NewReader(uploadPayload), int64(len(uploadPayload)), true, 256*1024, nil)
				if err != nil {
					t.Fatalf("B04 chunked upload failed: %v", err)
				}
				if upRes.Chunks < 6 || upRes.SHA256 != uploadShaHex || upRes.ReceivedBytes != int64(len(uploadPayload)) {
					t.Fatalf("B04 upload verification mismatch: %+v wantSha=%s", upRes, uploadShaHex)
				}
				failReader := &failingReader{data: bytes.Repeat([]byte{0xAA}, 600*1024), failAt: 300 * 1024}
				if _, err := svc.FileUploadReader(ctx, app.AdminActor(), st.ID, "/sandbox/uploaded.bin",
					failReader, 600*1024, false, 256*1024, nil); err == nil {
					t.Fatalf("B04 expected interrupted upload to fail")
				}
				hostUploaded, err := os.ReadFile(filepath.Join(s.root, "tests", "lab", "runtime", mapLangDir(st.Runtime), "sandbox", "uploaded.bin"))
				if err != nil {
					t.Fatalf("B04 read host uploaded.bin: %v", err)
				}
				actualHostSha := sha256.Sum256(hostUploaded)
				if hex.EncodeToString(actualHostSha[:]) != uploadShaHex {
					t.Fatalf("B04 interrupted upload corrupted existing target file!")
				}
			})

			t.Run("B05_ChunkedDownload", func(t *testing.T) {
				dlDest := filepath.Join(t.TempDir(), "downloaded.bin")
				dlRes, err := svc.FileDownloadToFile(ctx, app.AdminActor(), st.ID, "/sandbox/large.bin", dlDest, 256*1024, nil, false)
				if err != nil {
					t.Fatalf("B05 chunked download failed: %v", err)
				}
				if dlRes.Chunks < 6 {
					t.Fatalf("B05 expected >= 6 download chunks, got %d", dlRes.Chunks)
				}
				hostLargeBin, _ := os.ReadFile(filepath.Join(s.root, "tests", "lab", "runtime", mapLangDir(st.Runtime), "sandbox", "large.bin"))
				wantBinSha := sha256.Sum256(hostLargeBin)
				dlBytes, _ := os.ReadFile(dlDest)
				gotBinSha := sha256.Sum256(dlBytes)
				if hex.EncodeToString(gotBinSha[:]) != hex.EncodeToString(wantBinSha[:]) || dlRes.SHA256 != hex.EncodeToString(wantBinSha[:]) {
					t.Fatalf("B05 downloaded file SHA-256 mismatch!")
				}
				_, err = svc.FileDownloadToFile(ctx, app.AdminActor(), st.ID, "/sandbox/subdir", filepath.Join(t.TempDir(), "x"), 256*1024, nil, false)
				if !isFSErrorCode(err, "not_a_file") {
					t.Fatalf("B05 download dir expected not_a_file, got %v", err)
				}
				_, err = svc.FileDownloadToFile(ctx, app.AdminActor(), st.ID, "/sandbox/missing_xyz.bin", filepath.Join(t.TempDir(), "x"), 256*1024, nil, false)
				if !isFSErrorCode(err, "path_not_found") {
					t.Fatalf("B05 download missing expected path_not_found, got %v", err)
				}
			})

			t.Run("B06_FileDelete", func(t *testing.T) {
				if _, err := svc.FileDelete(ctx, app.AdminActor(), st.ID, fsmanager.DeleteRequest{Path: "/sandbox/link_to_hello"}); err != nil {
					t.Fatalf("B06 delete symlink failed: %v", err)
				}
				if _, err := svc.FileRead(ctx, app.AdminActor(), st.ID, fsmanager.ReadRequest{Path: "/sandbox/hello.txt", Mode: "bytes"}); err != nil {
					t.Fatalf("B06 SECURITY BUG: deleting symlink deleted its target /sandbox/hello.txt: %v", err)
				}
				if _, err := svc.FileDelete(ctx, app.AdminActor(), st.ID, fsmanager.DeleteRequest{Path: "/sandbox/written.txt"}); err != nil {
					t.Fatalf("B06 delete file: %v", err)
				}
				_, err := svc.FileDelete(ctx, app.AdminActor(), st.ID, fsmanager.DeleteRequest{Path: "/sandbox/deep_created", Recursive: false})
				if !isFSErrorCode(err, "dir_not_empty") {
					t.Fatalf("B06 non-recursive delete non-empty dir expected dir_not_empty, got %v", err)
				}
				delRec, err := svc.FileDelete(ctx, app.AdminActor(), st.ID, fsmanager.DeleteRequest{Path: "/sandbox/deep_created", Recursive: true})
				if err != nil || delRec.DeletedCount < 3 {
					t.Fatalf("B06 recursive delete failed: %+v err=%v", delRec, err)
				}
				_, err = svc.FileDelete(ctx, app.AdminActor(), st.ID, fsmanager.DeleteRequest{Path: "/", Recursive: true})
				if !isFSErrorCode(err, "permission_denied") {
					t.Fatalf("B06 delete root `/` must be denied, got %v", err)
				}
			})

			t.Run("B07_MkdirAndRename", func(t *testing.T) {
				mkRes, err := svc.FileMkdir(ctx, app.AdminActor(), st.ID, fsmanager.MkdirRequest{
					Path: "/sandbox/mk_test/nested", CreateParents: true,
				})
				if err != nil || !strings.HasSuffix(mkRes.ResolvedPath, "/sandbox/mk_test/nested") {
					t.Fatalf("B07 mkdir failed: %+v err=%v", mkRes, err)
				}
				_, err = svc.FileMkdir(ctx, app.AdminActor(), st.ID, fsmanager.MkdirRequest{
					Path: "/sandbox/mk_test/nested", CreateParents: true,
				})
				if !isFSErrorCode(err, "already_exists") {
					t.Fatalf("B07 duplicate mkdir expected already_exists, got %v", err)
				}
				if _, err := svc.FileWrite(ctx, app.AdminActor(), st.ID, fsmanager.WriteRequest{
					Path: "/sandbox/rename_src.txt", Content: []byte("moved-ok"), Overwrite: true,
				}); err != nil {
					t.Fatalf("B07 write rename_src: %v", err)
				}
				rnRes, err := svc.FileRename(ctx, app.AdminActor(), st.ID, fsmanager.RenameRequest{
					Path: "/sandbox/rename_src.txt", NewPath: "/sandbox/mk_test/nested/rename_dst.txt", Overwrite: false,
				})
				if err != nil || !strings.HasSuffix(rnRes.ResolvedPath, "/sandbox/mk_test/nested/rename_dst.txt") {
					t.Fatalf("B07 rename file failed: %+v err=%v", rnRes, err)
				}
				_, err = svc.FileRename(ctx, app.AdminActor(), st.ID, fsmanager.RenameRequest{
					Path: "/sandbox/mk_test", NewPath: "/sandbox/mk_test/sub_self",
				})
				if err == nil {
					t.Fatalf("B07 moving directory into itself must fail")
				}
				if _, err := svc.FileRename(ctx, app.AdminActor(), st.ID, fsmanager.RenameRequest{
					Path: "/sandbox/mk_test", NewPath: "/sandbox/mk_renamed",
				}); err != nil {
					t.Fatalf("B07 rename dir failed: %v", err)
				}
				movedRead, err := svc.FileRead(ctx, app.AdminActor(), st.ID, fsmanager.ReadRequest{
					Path: "/sandbox/mk_renamed/nested/rename_dst.txt", Mode: "bytes",
				})
				if err != nil || string(movedRead.Content) != "moved-ok" {
					t.Fatalf("B07 read moved file failed: %q err=%v", string(movedRead.Content), err)
				}
				_, _ = svc.FileDelete(ctx, app.AdminActor(), st.ID, fsmanager.DeleteRequest{Path: "/sandbox/mk_renamed", Recursive: true})
			})

			t.Run("B08_CmdExec", func(t *testing.T) {
				cmdRes, err := svc.ExecCommand(ctx, app.AdminActor(), st.ID, cmdexec.ExecRequest{
					Cmd:       "echo noone-cmd-ok && pwd",
					Cwd:       "/sandbox",
					TimeoutMS: 5000,
				})
				if err != nil {
					t.Fatalf("B08 ExecCommand failed: %v", err)
				}
				if cmdRes.ExitCode != 0 || !strings.Contains(cmdRes.Stdout, "noone-cmd-ok") || !strings.Contains(cmdRes.Stdout, "/sandbox") {
					t.Fatalf("B08 unexpected ExecCommand result: %+v", cmdRes)
				}
				failCmd, err := svc.ExecCommand(ctx, app.AdminActor(), st.ID, cmdexec.ExecRequest{
					Cmd:       "sh -c 'exit 7'",
					Cwd:       "/sandbox",
					TimeoutMS: 5000,
				})
				if err != nil {
					t.Fatalf("B08 non-zero ExecCommand returned transport error: %v", err)
				}
				if failCmd.ExitCode != 7 {
					t.Fatalf("B08 expected exit_code=7, got %+v", failCmd)
				}
			})

			t.Run("B09_HTTPRepeater", func(t *testing.T) {
				repGET, err := svc.SendHTTPRequest(ctx, app.AdminActor(), st.ID, httprepeater.SendRequest{
					Method: "GET",
					URL:    "http://lab-nginx:8089/business-only",
					QueryParams: []httprepeater.KeyValue{
						{Key: "from", Value: st.Runtime, Enabled: true},
						{Key: "skip", Value: "1", Enabled: false},
					},
					Headers: []httprepeater.KeyValue{
						{Key: "X-NoOne-Lab", Value: st.Runtime, Enabled: true},
					},
					Auth: httprepeater.AuthConfig{
						Type:  "bearer",
						Token: "lab-token",
					},
					TimeoutMS:    5000,
					InsecureTLS:  new(false),
					MaxBodyBytes: httprepeater.DefaultMaxBodyBytes,
				})
				if err != nil {
					t.Fatalf("B09 SendHTTPRequest(HTTP) failed: %v", err)
				}
				if repGET.StatusCode != http.StatusOK || !strings.Contains(repGET.BodyText, `"business_ok":true`) {
					t.Fatalf("B09 unexpected HTTP repeater response: status=%d body=%q", repGET.StatusCode, repGET.BodyText)
				}

				repRedir, err := svc.SendHTTPRequest(ctx, app.AdminActor(), st.ID, httprepeater.SendRequest{
					Method:          "GET",
					URL:             "http://lab-nginx:8089/redirect",
					FollowRedirects: false,
					TimeoutMS:       5000,
					InsecureTLS:     new(false),
					MaxBodyBytes:    httprepeater.DefaultMaxBodyBytes,
				})
				if err != nil {
					t.Fatalf("B09 SendHTTPRequest(redirect no-follow) failed: %v", err)
				}
				if repRedir.StatusCode != http.StatusFound {
					t.Fatalf("B09 expected 302 without following redirect, got %d", repRedir.StatusCode)
				}

				repHTTPS, err := svc.SendHTTPRequest(ctx, app.AdminActor(), st.ID, httprepeater.SendRequest{
					Method:       "GET",
					URL:          "https://lab-nginx:8443/",
					InsecureTLS:  new(true),
					TimeoutMS:    5000,
					MaxBodyBytes: httprepeater.DefaultMaxBodyBytes,
				})
				if err != nil {
					t.Fatalf("B09 SendHTTPRequest(HTTPS insecure_tls=true) failed: %v", err)
				}
				if repHTTPS.StatusCode != http.StatusOK || !strings.Contains(repHTTPS.BodyText, `"business_ok":true`) {
					t.Fatalf("B09 unexpected HTTPS repeater response: status=%d body=%q", repHTTPS.StatusCode, repHTTPS.BodyText)
				}
			})
		})
	}
}

func runMVPGroupC(t *testing.T, s *mvpSuiteContext) {
	t.Helper()
	ctx := s.ctx
	svc := s.svc

	s.mcpSrv = mcpserver.New(svc)
	stMCP, err := s.mcpSrv.Start("127.0.0.1:0")
	if err != nil {
		t.Fatalf("start mcp server: %v", err)
	}
	defer func() { _ = s.mcpSrv.Stop(context.Background()) }()

	platformKey1, err := svc.RotateMCPKey(ctx)
	if err != nil {
		t.Fatalf("issue platform mcp key: %v", err)
	}

	if _, err := svc.SetMCPSitePermission(ctx, s.siteP.ID, app.MCPSitePermissionInput{
		Scopes:       []string{app.ScopeDiagRead, app.ScopeFileRead, app.ScopeFileWrite},
		AllowedRoots: []string{"/sandbox"},
	}); err != nil {
		t.Fatalf("authorize P: %v", err)
	}
	if _, err := svc.SetMCPSitePermission(ctx, s.siteJ.ID, app.MCPSitePermissionInput{
		Scopes: []string{app.ScopeFileRead},
	}); err != nil {
		t.Fatalf("authorize J: %v", err)
	}

	t.Run("C02_MCPOnboardingWorkflowAndDefaultDeny", func(t *testing.T) {
		sess := connectTestMCP(t, stMCP.URL, platformKey1.Token)

		toolsRes, err := sess.ListTools(ctx, &mcp.ListToolsParams{})
		if err != nil {
			t.Fatalf("list platform MCP tools: %v", err)
		}
		toolNames := make(map[string]bool, len(toolsRes.Tools))
		for _, tool := range toolsRes.Tools {
			toolNames[tool.Name] = true
		}
		for _, name := range []string{"list_sites", "list_traffic_profiles", "preview_traffic_profile", "check_connection", "download_script"} {
			if !toolNames[name] {
				t.Fatalf("required platform MCP tool %q is missing", name)
			}
		}

		createText, createErr := callTestMCPTool(t, ctx, sess, "create_site", map[string]any{
			"name":    "MCP-Onboarded-PHP",
			"runtime": "php",
		})
		if createErr {
			t.Fatalf("MCP create_site failed: %s", createText)
		}
		var created struct {
			Site struct {
				ID string `json:"id"`
			} `json:"site"`
		}
		if err := json.Unmarshal([]byte(createText), &created); err != nil || created.Site.ID == "" {
			t.Fatalf("decode MCP create_site: %v text=%s", err, createText)
		}
		mcpSiteID := created.Site.ID

		dlText, dlErr := callTestMCPTool(t, ctx, sess, "download_script", map[string]any{"site_id": mcpSiteID})
		if dlErr {
			t.Fatalf("MCP download_script failed: %s", dlText)
		}
		var dl struct {
			LocalPath string `json:"local_path"`
			Filename  string `json:"filename"`
			Runtime   string `json:"runtime"`
		}
		if err := json.Unmarshal([]byte(dlText), &dl); err != nil || dl.LocalPath == "" {
			t.Fatalf("decode MCP download_script: %v text=%s", err, dlText)
		}
		scriptBytes, err := os.ReadFile(dl.LocalPath)
		if err != nil {
			t.Fatalf("read MCP downloaded script at %s: %v", dl.LocalPath, err)
		}
		mcpPHPPath := filepath.Join(s.root, "tests", "lab", "runtime", "php", "web", "noone-mcp.php")
		atomicWriteFile(t, mcpPHPPath, scriptBytes)
		defer func() { _ = os.Remove(mcpPHPPath) }()

		updText, updErr := callTestMCPTool(t, ctx, sess, "update_site", map[string]any{
			"site_id":  mcpSiteID,
			"endpoint": "http://127.0.0.1:28081/noone-mcp.php",
		})
		if updErr {
			t.Fatalf("MCP update_site failed: %s", updText)
		}

		connText, connErr := callTestMCPTool(t, ctx, sess, "connect_site", map[string]any{"site_id": mcpSiteID})
		if connErr {
			t.Fatalf("MCP connect_site failed: %s", connText)
		}
		if !strings.Contains(connText, `"ok":true`) || !strings.Contains(connText, `"auto_collected":false`) || !strings.Contains(connText, `"auto_collect_error":"authorization_required"`) {
			t.Fatalf("expected connect_site without diag:read to verify connectivity without auto-collecting diagnostics: %s", connText)
		}

		for _, tc := range []struct {
			tool string
			args map[string]any
		}{
			{"collect_snapshot", map[string]any{"site_id": mcpSiteID}},
			{"file_list", map[string]any{"site_id": mcpSiteID, "path": "/sandbox"}},
			{"file_read", map[string]any{"site_id": mcpSiteID, "path": "/sandbox/hello.txt"}},
			{"file_write", map[string]any{"site_id": mcpSiteID, "path": "/sandbox/hello.txt", "content": "x"}},
			{"file_delete", map[string]any{"site_id": mcpSiteID, "path": "/sandbox/hello.txt"}},
		} {
			deniedText, deniedErr := callTestMCPTool(t, ctx, sess, tc.tool, tc.args)
			if !deniedErr || !strings.Contains(deniedText, "authorization_required") {
				t.Fatalf("new site %s must deny %s with authorization_required, got text=%s", mcpSiteID, tc.tool, deniedText)
			}
		}

		if _, err := svc.SetMCPSitePermission(ctx, mcpSiteID, app.MCPSitePermissionInput{
			Scopes: []string{app.ScopeDiagRead},
		}); err != nil {
			t.Fatalf("grant diag:read on %s: %v", mcpSiteID, err)
		}
		connAuthText, connAuthErr := callTestMCPTool(t, ctx, sess, "connect_site", map[string]any{"site_id": mcpSiteID})
		if connAuthErr {
			t.Fatalf("MCP connect_site with diag:read failed: %s", connAuthText)
		}
		if !strings.Contains(connAuthText, `"auto_collected":true`) {
			t.Fatalf("expected connect_site with diag:read to auto-collect initial snapshot: %s", connAuthText)
		}

		snapText, snapErr := callTestMCPTool(t, ctx, sess, "get_snapshot", map[string]any{"site_id": mcpSiteID, "format": "summary"})
		if snapErr || !strings.Contains(snapText, "run_id=") {
			t.Fatalf("MCP get_snapshot failed: %s", snapText)
		}
	})

	t.Run("C03_CollectIdempotencyAndPerSiteAuth", func(t *testing.T) {
		sess := connectTestMCP(t, stMCP.URL, platformKey1.Token)

		chkText, chkErr := callTestMCPTool(t, ctx, sess, "check_connection", map[string]any{"site_id": s.siteP.ID})
		if chkErr {
			t.Fatalf("check_connection(P) failed: %s", chkText)
		}

		snapsBefore, _ := svc.ListSnapshots(ctx, s.siteP.ID, 50)
		idemKey := "idem-c03-test-1"
		c1Text, c1Err := callTestMCPTool(t, ctx, sess, "collect_snapshot", map[string]any{"site_id": s.siteP.ID, "idempotency_key": idemKey})
		if c1Err {
			t.Fatalf("collect_snapshot(1) failed: %s", c1Text)
		}
		c2Text, c2Err := callTestMCPTool(t, ctx, sess, "collect_snapshot", map[string]any{"site_id": s.siteP.ID, "idempotency_key": idemKey})
		if c2Err {
			t.Fatalf("collect_snapshot(2) failed: %s", c2Text)
		}
		var r1, r2 struct {
			RunID string `json:"run_id"`
		}
		if err := json.Unmarshal([]byte(c1Text), &r1); err != nil {
			t.Fatalf("decode c1 json: %v", err)
		}
		if err := json.Unmarshal([]byte(c2Text), &r2); err != nil {
			t.Fatalf("decode c2 json: %v", err)
		}
		if r1.RunID == "" || r1.RunID != r2.RunID {
			t.Fatalf("idempotent collect_snapshot must reuse non-empty run_id: first=%q second=%q", r1.RunID, r2.RunID)
		}
		snapsAfter, _ := svc.ListSnapshots(ctx, s.siteP.ID, 50)
		if len(snapsAfter) != len(snapsBefore)+1 {
			t.Fatalf("idempotent collect_snapshot must create exactly 1 snapshot, before=%d after=%d", len(snapsBefore), len(snapsAfter))
		}

		jReadText, jReadErr := callTestMCPTool(t, ctx, sess, "file_read", map[string]any{"site_id": s.siteJ.ID, "path": "/sandbox/hello.txt"})
		if jReadErr {
			t.Fatalf("Site J file_read should succeed: %s", jReadText)
		}
		for _, tc := range []struct {
			tool string
			args map[string]any
		}{
			{"file_write", map[string]any{"site_id": s.siteJ.ID, "path": "/sandbox/x.txt", "content": "x"}},
			{"file_delete", map[string]any{"site_id": s.siteJ.ID, "path": "/sandbox/x.txt"}},
		} {
			resText, resErr := callTestMCPTool(t, ctx, sess, tc.tool, tc.args)
			if !resErr || !strings.Contains(resText, "authorization_required") {
				t.Fatalf("Site J must reject %s with authorization_required: %s", tc.tool, resText)
			}
		}

		dListText, dListErr := callTestMCPTool(t, ctx, sess, "file_list", map[string]any{"site_id": s.siteD.ID, "path": "/sandbox"})
		if !dListErr || !strings.Contains(dListText, "authorization_required") {
			t.Fatalf("Site D must deny file_list with authorization_required: %s", dListText)
		}
	})

	t.Run("C04_FileBoundariesAndScopeRevocation", func(t *testing.T) {
		sess := connectTestMCP(t, stMCP.URL, platformKey1.Token)

		wText, wErr := callTestMCPTool(t, ctx, sess, "file_write", map[string]any{
			"site_id": s.siteP.ID, "path": "/sandbox/mcp_written.txt", "content": "mcp-hello",
		})
		if wErr {
			t.Fatalf("P file_write inside /sandbox failed: %s", wText)
		}
		upText, upErr := callTestMCPTool(t, ctx, sess, "file_upload", map[string]any{
			"site_id": s.siteP.ID, "path": "/sandbox/mcp_uploaded.bin",
			"content_base64": base64.StdEncoding.EncodeToString([]byte("binary-payload-123")),
		})
		if upErr {
			t.Fatalf("P file_upload inside /sandbox failed: %s", upText)
		}
		dlText, dlErr := callTestMCPTool(t, ctx, sess, "file_download", map[string]any{
			"site_id": s.siteP.ID, "path": "/sandbox/mcp_uploaded.bin", "save_as": "mcp_ok.bin",
		})
		if dlErr {
			t.Fatalf("P file_download to workspace failed: %s", dlText)
		}

		for _, badPath := range []string{"/sandbox/../etc/passwd", "/etc/passwd", "/sandbox/escape_link", "/sandbox/dangling_escape_link"} {
			rText, rErr := callTestMCPTool(t, ctx, sess, "file_read", map[string]any{"site_id": s.siteP.ID, "path": badPath})
			if !rErr {
				t.Fatalf("expected path escape %q to be denied, got res=%s", badPath, rText)
			}
			if strings.Contains(rText, "OUTSIDE_SECRET") {
				t.Fatalf("SECURITY VIOLATION: symlink/path escape leaked outside secret!")
			}
		}
		wDanglingText, wDanglingErr := callTestMCPTool(t, ctx, sess, "file_write", map[string]any{
			"site_id": s.siteP.ID, "path": "/sandbox/dangling_escape_link", "content": "escape-attempt",
		})
		if !wDanglingErr {
			t.Fatalf("dangling symlink write must be denied, got res=%s", wDanglingText)
		}

		if _, err := svc.SetMCPSitePermission(ctx, s.siteJ.ID, app.MCPSitePermissionInput{
			Scopes:       []string{app.ScopeFileRead, app.ScopeFileWrite},
			AllowedRoots: []string{"/sandbox"},
		}); err != nil {
			t.Fatal(err)
		}
		crossUpText, crossUpErr := callTestMCPTool(t, ctx, sess, "file_upload", map[string]any{
			"site_id": s.siteJ.ID, "path": "/sandbox/stolen.bin", "local_path": "mcp_ok.bin",
		})
		if !crossUpErr {
			t.Fatalf("cross-site local_path upload must fail (isolated per-site downloads), got res=%s", crossUpText)
		}

		for _, badSaveAs := range []string{"../../escaped.bin", "/tmp/noone-escaped-bad.bin"} {
			rText, rErr := callTestMCPTool(t, ctx, sess, "file_download", map[string]any{
				"site_id": s.siteP.ID, "path": "/sandbox/mcp_uploaded.bin", "save_as": badSaveAs,
			})
			if !rErr {
				t.Fatalf("expected local download escape %q to be denied, got res=%s", badSaveAs, rText)
			}
		}

		dText, dErr := callTestMCPTool(t, ctx, sess, "file_delete", map[string]any{"site_id": s.siteP.ID, "path": "/sandbox/mcp_written.txt"})
		if dErr {
			t.Fatalf("P file_delete inside /sandbox failed: %s", dText)
		}

		if _, err := svc.SetMCPSitePermission(ctx, s.siteP.ID, app.MCPSitePermissionInput{
			Scopes:       []string{app.ScopeFileRead},
			AllowedRoots: []string{"/sandbox"},
		}); err != nil {
			t.Fatal(err)
		}
		wDeniedText, wDeniedErr := callTestMCPTool(t, ctx, sess, "file_write", map[string]any{
			"site_id": s.siteP.ID, "path": "/sandbox/after_revoke.txt", "content": "nope",
		})
		if !wDeniedErr || !strings.Contains(wDeniedText, "authorization_required") {
			t.Fatalf("expected file_write to be denied immediately after scope removal: %s", wDeniedText)
		}
		rStillText, rStillErr := callTestMCPTool(t, ctx, sess, "file_read", map[string]any{"site_id": s.siteP.ID, "path": "/sandbox/hello.txt"})
		if rStillErr {
			t.Fatalf("file_read should still work after removing file:write: %s", rStillText)
		}
	})

	t.Run("C05_KeyRotationDisableAndValidation", func(t *testing.T) {
		badExp := "not-a-timestamp"
		if _, err := svc.SetMCPSitePermission(ctx, s.siteP.ID, app.MCPSitePermissionInput{
			Scopes:    []string{app.ScopeFileRead},
			ExpiresAt: &badExp,
		}); !errors.Is(err, app.ErrInvalidInput) {
			t.Fatalf("malformed expires_at must be rejected, got %v", err)
		}
		if _, err := svc.CreateSite(ctx, app.CreateSiteInput{Name: "BadURL", Runtime: "php", Endpoint: "http://user:pass@127.0.0.1:28081/noone.php"}); !errors.Is(err, app.ErrInvalidInput) {
			t.Fatalf("endpoint with embedded credentials must be rejected, got %v", err)
		}

		var err error
		s.platformKey2, err = svc.RotateMCPKey(ctx)
		if err != nil {
			t.Fatal(err)
		}
		req, _ := http.NewRequestWithContext(ctx, http.MethodPost, stMCP.URL, strings.NewReader(`{"jsonrpc":"2.0","id":9,"method":"tools/list","params":{}}`))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/event-stream")
		req.Header.Set("Authorization", "Bearer "+platformKey1.Token)
		resp, err := (&http.Client{Timeout: 5 * time.Second}).Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("old rotated platform key expected HTTP 401, got %d", resp.StatusCode)
		}

		sessNew := connectTestMCP(t, stMCP.URL, s.platformKey2.Token)
		if _, err := sessNew.ListTools(ctx, &mcp.ListToolsParams{}); err != nil {
			t.Fatalf("new rotated platform key should succeed: %v", err)
		}
	})

	if err := s.mcpSrv.Stop(ctx); err != nil {
		t.Fatalf("stop mcp server: %v", err)
	}
	if s.mcpSrv.Status().Running {
		t.Fatalf("expected MCP server stopped")
	}
}

func runMVPGroupD(t *testing.T, s *mvpSuiteContext) {
	t.Helper()
	ctx := s.ctx
	svc := s.svc

	t.Run("D01_VacuumIntoExportAndZeroLeak", func(t *testing.T) {
		exportPath := filepath.Join(t.TempDir(), "noone-exported.db")
		outPath, err := svc.ExportDatabase(ctx, exportPath)
		if err != nil {
			t.Fatalf("ExportDatabase failed: %v", err)
		}
		edb, err := sql.Open("sqlite", outPath)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = edb.Close() }()

		var integrity string
		if err := edb.QueryRow("PRAGMA integrity_check").Scan(&integrity); err != nil || integrity != "ok" {
			t.Fatalf("integrity_check failed: %s (%v)", integrity, err)
		}
		rows, err := edb.Query("PRAGMA foreign_key_check")
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = rows.Close() }()
		if rows.Next() {
			t.Fatalf("foreign_key_check reported violations")
		}
		if err := rows.Err(); err != nil {
			t.Fatalf("foreign_key_check rows err: %v", err)
		}
		_ = rows.Close()

		var uv int
		if err := edb.QueryRow("PRAGMA user_version").Scan(&uv); err != nil || uv != store.SchemaVersion {
			t.Fatalf("user_version expected %d, got %d (%v)", store.SchemaVersion, uv, err)
		}

		exportedBytes, err := os.ReadFile(outPath)
		if err != nil {
			t.Fatal(err)
		}
		if bytes.Contains(exportedBytes, []byte("OUTSIDE_SECRET_DO_NOT_EXPOSE")) {
			t.Fatalf("D01 SECURITY VIOLATION: out-of-sandbox sentinel leaked in exported SQLite DB!")
		}
		if s.platformKey2 != nil && !bytes.Contains(exportedBytes, []byte(s.platformKey2.Token)) {
			t.Fatalf("D01 expected active MCP token preserved in exported SQLite DB")
		}

		apiSrv := webapi.NewWithToken(svc, s.mcpSrv, nil, "", "test-desktop-token-123")
		handler := apiSrv.Handler()

		reqBadHost := httptest.NewRequest(http.MethodGet, "http://evil.example.com/api/sites", http.NoBody)
		reqBadHost.Host = "evil.example.com"
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, reqBadHost)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("non-loopback Host expected 403, got %d", rec.Code)
		}

		reqBadOrigin := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:18760/api/sites", strings.NewReader(`{"name":"x","runtime":"php"}`))
		reqBadOrigin.Header.Set("Origin", "https://evil.example.com")
		reqBadOrigin.Header.Set("X-NoOne-Token", "test-desktop-token-123")
		rec = httptest.NewRecorder()
		handler.ServeHTTP(rec, reqBadOrigin)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("cross-origin Origin expected 403, got %d", rec.Code)
		}

		reqNoToken := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:18760/api/sites", strings.NewReader(`{"name":"x","runtime":"php"}`))
		rec = httptest.NewRecorder()
		handler.ServeHTTP(rec, reqNoToken)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("missing X-NoOne-Token expected 401, got %d", rec.Code)
		}

		if _, err := svc.ExportDatabase(ctx, svc.DBPath()); err == nil {
			t.Fatalf("ExportDatabase onto live noone.db must be rejected")
		}
		if _, err := svc.ListSites(ctx, true); err != nil {
			t.Fatalf("live database corrupted after rejected export: %v", err)
		}
	})

	t.Run("D02_RollbackAndOfflineReadable", func(t *testing.T) {
		rbCmd := exec.Command(filepath.Join(s.root, "tests", "scripts", "rollback-lab.sh"))
		if out, err := rbCmd.CombinedOutput(); err != nil {
			t.Fatalf("rollback-lab.sh failed: %v\n%s", err, string(out))
		}
		// Allow Tomcat's 4s JSP modificationTestInterval before asserting disconnect.
		for _, st := range s.allSites {
			var lastErr error
			_ = pollUntil(ctx, 500*time.Millisecond, 6*time.Second, func() (bool, error) {
				_, lastErr = svc.CheckConnection(ctx, app.AdminActor(), st.ID)
				return lastErr != nil, nil
			})
			if lastErr == nil {
				t.Fatalf("D02 expected connection to fail after script removal on %s", st.Name)
			}
			snaps, err := svc.ListSnapshots(ctx, st.ID, 10)
			if err != nil || len(snaps) < 2 {
				t.Fatalf("D02 offline history must remain readable after rollback on %s", st.Name)
			}
		}
	})
}

type failingReader struct {
	data   []byte
	pos    int
	failAt int
}

func (f *failingReader) Read(p []byte) (int, error) {
	if f.pos >= f.failAt {
		return 0, errors.New("simulated network disconnect mid-upload")
	}
	remain := f.failAt - f.pos
	if len(p) > remain {
		p = p[:remain]
	}
	n := copy(p, f.data[f.pos:])
	f.pos += n
	return n, nil
}

func mapLangDir(rt string) string {
	if rt == "nodejs" {
		return "node"
	}
	return rt
}
