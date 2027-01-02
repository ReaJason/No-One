package update

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func buildTarGzBytes(t *testing.T, files map[string][]byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	gzw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gzw)
	for name, data := range files {
		hdr := &tar.Header{
			Name: name,
			Mode: 0o755,
			Size: int64(len(data)),
		}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write(data); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gzw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func buildZipBytes(t *testing.T, files map[string][]byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, data := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(data); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestSignedFeedCheckAndVariantSelection(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	pubB64 := base64.StdEncoding.EncodeToString(pub)

	previewVersion := "2026.12.0-beta.2"
	assetStandard := "noone-2026.12.0-beta.2-arm64.dmg"
	assetNoJRE := "noone-2026.12.0-beta.2-arm64-no-jre.dmg"
	stdBytes := buildZipBytes(t, map[string][]byte{"NoOne.app/Contents/MacOS/NoOne": []byte("new-std")})
	noJREBytes := buildZipBytes(t, map[string][]byte{"NoOne.app/Contents/MacOS/NoOne": []byte("new-no-jre")})

	shaHex := func(b []byte) string {
		s := sha256.Sum256(b)
		return hex.EncodeToString(s[:])
	}
	sums := shaHex(stdBytes) + "  " + assetStandard + "\n" + shaHex(noJREBytes) + "  " + assetNoJRE + "\n"
	sig := base64.StdEncoding.EncodeToString(ed25519.Sign(priv, SignedSumsMessage(previewVersion, sums)))

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/channels/preview.json":
			_ = json.NewEncoder(w).Encode(ChannelManifest{
				Channel:    ChannelPreview,
				Version:    previewVersion,
				Tag:        "v" + previewVersion,
				Prerelease: true,
				URL:        "https://github.com/ReaJason/No-One/releases/tag/v" + previewVersion,
			})
		case "/channels/stable.json":
			http.NotFound(w, r)
		case "/releases/v" + previewVersion + ".json":
			_ = json.NewEncoder(w).Encode(githubRelease{
				TagName:    "v" + previewVersion,
				Body:       "Preview release notes",
				Prerelease: true,
				HTMLURL:    "https://github.com/ReaJason/No-One/releases/tag/v" + previewVersion,
			})
		case "/download/v" + previewVersion + "/SHA256SUMS.txt":
			_, _ = w.Write([]byte(sums))
		case "/download/v" + previewVersion + "/SHA256SUMS.txt.sig":
			_, _ = w.Write([]byte(sig + "\n"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	// Preview channel with bundled JRE picks standard asset and verifies Ed25519 signature.
	res, err := Check(context.Background(), CheckOptions{
		CurrentVersion: "0.1.1-alpha.1",
		Channel:        ChannelPreview,
		FeedOverride:   srv.URL,
		PublicKey:      pubB64,
		Target: InstallTarget{
			OS:         "darwin",
			Arch:       "arm64",
			Surface:    SurfaceMacOSApp,
			BundledJRE: true,
		},
	})
	if err != nil {
		t.Fatalf("Check preview bundled JRE failed: %v", err)
	}
	if !res.UpdateAvailable || !res.Signed || !res.SignatureChecked || res.AssetName != assetStandard || res.Notes != "Preview release notes" {
		t.Fatalf("unexpected CheckResult: %+v", res)
	}

	// Without bundled JRE picks -no-jre asset.
	resNoJRE, err := Check(context.Background(), CheckOptions{
		CurrentVersion: "2026.12.0-beta.1",
		Channel:        ChannelPreview,
		FeedOverride:   srv.URL,
		PublicKey:      pubB64,
		Target: InstallTarget{
			OS:         "darwin",
			Arch:       "arm64",
			Surface:    SurfaceMacOSApp,
			BundledJRE: false,
		},
	})
	if err != nil {
		t.Fatalf("Check preview no-jre failed: %v", err)
	}
	if resNoJRE.AssetName != assetNoJRE || resNoJRE.AssetSHA256 != shaHex(noJREBytes) {
		t.Fatalf("expected no-jre asset %q, got %+v", assetNoJRE, resNoJRE)
	}

	// Wrong public key must be rejected with ErrSignatureVerification.
	otherPub, _, _ := ed25519.GenerateKey(rand.Reader)
	_, err = Check(context.Background(), CheckOptions{
		CurrentVersion: "2026.12.0-beta.1",
		Channel:        ChannelPreview,
		FeedOverride:   srv.URL,
		PublicKey:      base64.StdEncoding.EncodeToString(otherPub),
		Target: InstallTarget{
			OS:      "darwin",
			Arch:    "arm64",
			Surface: SurfaceMacOSApp,
		},
	})
	if !errors.Is(err, ErrSignatureVerification) {
		t.Fatalf("expected ErrSignatureVerification with wrong public key, got %v", err)
	}

	// Stable channel with no formal releases returns NoRelease=true.
	resStable, err := Check(context.Background(), CheckOptions{
		CurrentVersion: "2026.12.0-beta.1",
		Channel:        ChannelStable,
		FeedOverride:   srv.URL,
		PublicKey:      pubB64,
		Target: InstallTarget{
			OS:      "darwin",
			Arch:    "arm64",
			Surface: SurfaceMacOSApp,
		},
	})
	if err != nil || !resStable.NoRelease {
		t.Fatalf("expected NoRelease on empty stable channel, got res=%+v err=%v", resStable, err)
	}

	assetCases := []struct {
		target InstallTarget
		want   string
	}{
		{InstallTarget{OS: "darwin", Arch: "arm64", Surface: SurfaceMacOSApp, BundledJRE: true}, "noone-2026.12.0-beta.2-arm64.dmg"},
		{InstallTarget{OS: "darwin", Arch: "arm64", Surface: SurfaceMacOSApp, BundledJRE: false}, "noone-2026.12.0-beta.2-arm64-no-jre.dmg"},
		{InstallTarget{OS: "darwin", Arch: "amd64", Surface: SurfaceMacOSApp, BundledJRE: true}, "noone-2026.12.0-beta.2-amd64.dmg"},
		{InstallTarget{OS: "darwin", Arch: "amd64", Surface: SurfaceStandalone, BundledJRE: false}, "noone-2026.12.0-beta.2-amd64-no-jre.dmg"},
		{InstallTarget{OS: "windows", Arch: "amd64", Surface: SurfaceWindowsDesktop, BundledJRE: true}, "noone-2026.12.0-beta.2-windows-amd64.zip"},
		{InstallTarget{OS: "windows", Arch: "amd64", Surface: SurfaceWindowsDesktop, BundledJRE: false}, "noone-2026.12.0-beta.2-windows-amd64-no-jre.zip"},
		{InstallTarget{OS: "windows", Arch: "amd64", Surface: SurfaceStandalone, BundledJRE: true}, "noone-2026.12.0-beta.2-windows-amd64.zip"},
		{InstallTarget{OS: "linux", Arch: "amd64", Surface: SurfaceStandalone, BundledJRE: true}, "noone-2026.12.0-beta.2-linux-amd64.tar.gz"},
		{InstallTarget{OS: "linux", Arch: "arm64", Surface: SurfaceStandalone, BundledJRE: false}, "noone-2026.12.0-beta.2-linux-arm64-no-jre.tar.gz"},
	}
	for _, tc := range assetCases {
		if got := tc.target.ExpectedAssetName(previewVersion); got != tc.want {
			t.Fatalf("ExpectedAssetName(%+v) = %q, want %q", tc.target, got, tc.want)
		}
	}
}

func TestStandaloneArchiveInstallAndCleanup(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("tar.gz standalone swap test runs on unix")
	}
	installDir := t.TempDir()
	oldExe := filepath.Join(installDir, "noone")
	if err := os.WriteFile(oldExe, []byte("old-binary"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(installDir, "javagen"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(installDir, "javagen", "javagen-cli.jar"), []byte("old-jar"), 0o644); err != nil {
		t.Fatal(err)
	}

	ver := "2026.12.0-beta.3"
	assetName := "noone-" + ver + "-linux-amd64-no-jre.tar.gz"
	archiveBytes := buildTarGzBytes(t, map[string][]byte{
		"noone-" + ver + "-linux-amd64-no-jre/noone":                   []byte("new-binary-v3"),
		"noone-" + ver + "-linux-amd64-no-jre/javagen/javagen-cli.jar": []byte("new-jar-v3"),
	})
	sum := sha256.Sum256(archiveBytes)
	archiveSHA := hex.EncodeToString(sum[:])

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, assetName) {
			_, _ = w.Write(archiveBytes)
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()

	target := detectInstallTargetFor("linux", "amd64", oldExe, false, "2026.12.0-beta.2")
	if !target.CanSelfUpdate || target.BundledJRE {
		t.Fatalf("unexpected detected target: %+v", target)
	}
	res, err := Install(context.Background(), InstallOptions{
		CheckResult: &CheckResult{
			LatestVersion: ver,
			AssetName:     assetName,
			AssetURL:      srv.URL + "/" + assetName,
			AssetSHA256:   archiveSHA,
		},
		Target:   target,
		Relaunch: false,
	})
	if err != nil {
		t.Fatalf("Install standalone archive failed: %v", err)
	}
	if res.InstalledVersion != ver || !res.RestartRequired {
		t.Fatalf("unexpected InstallResult: %+v", res)
	}
	gotBin, err := os.ReadFile(oldExe)
	if err != nil || string(gotBin) != "new-binary-v3" {
		t.Fatalf("installed binary = %q err=%v, want new-binary-v3", string(gotBin), err)
	}
	gotJar, err := os.ReadFile(filepath.Join(installDir, "javagen", "javagen-cli.jar"))
	if err != nil || string(gotJar) != "new-jar-v3" {
		t.Fatalf("installed jar = %q err=%v, want new-jar-v3", string(gotJar), err)
	}
}

func TestVerifyMacOSTeamUpgrade(t *testing.T) {
	if err := VerifyMacOSTeamUpgrade("", ""); err != nil {
		t.Fatalf("ad-hoc -> ad-hoc must be allowed: %v", err)
	}
	if err := VerifyMacOSTeamUpgrade("not set", "TEAM123456"); err != nil {
		t.Fatalf("ad-hoc -> Developer ID must be allowed: %v", err)
	}
	if err := VerifyMacOSTeamUpgrade("TEAM123456", "TEAM123456"); err != nil {
		t.Fatalf("same Developer ID must be allowed: %v", err)
	}
	if err := VerifyMacOSTeamUpgrade("TEAM123456", ""); err == nil {
		t.Fatalf("Developer ID -> ad-hoc downgrade must be rejected")
	}
	if err := VerifyMacOSTeamUpgrade("TEAM123456", "OTHER99999"); err == nil {
		t.Fatalf("Developer ID -> different team must be rejected")
	}
}

func TestDetectPackageManagers(t *testing.T) {
	hb := detectInstallTargetFor("darwin", "arm64", "/opt/homebrew/Cellar/noone/2026.12.0/bin/noone", false, "2026.12.0")
	if hb.CanSelfUpdate || hb.ManagedBy != "homebrew" {
		t.Fatalf("expected homebrew detection, got %+v", hb)
	}
	sc := detectInstallTargetFor("windows", "amd64", `C:\Users\dev\scoop\apps\noone\current\NoOne.exe`, true, "2026.12.0")
	if sc.CanSelfUpdate || sc.ManagedBy != "scoop" {
		t.Fatalf("expected scoop detection, got %+v", sc)
	}
	nx := detectInstallTargetFor("linux", "amd64", "/nix/store/abc-noone/bin/noone", false, "2026.12.0")
	if nx.CanSelfUpdate || nx.ManagedBy != "nix" {
		t.Fatalf("expected nix detection, got %+v", nx)
	}
	macStandalone := detectInstallTargetFor("darwin", "arm64", filepath.Join(t.TempDir(), "noone"), false, "2026.12.0")
	if macStandalone.CanSelfUpdate || macStandalone.SelfUpdateDisabledReason != "dev_build" {
		t.Fatalf("expected standalone macOS binary self-update disabled, got %+v", macStandalone)
	}
}

func createTestDMG(t *testing.T, srcDir, dmgPath string) {
	t.Helper()
	var lastOut string
	var lastErr error
	for attempt := range 5 {
		_ = os.Remove(dmgPath)
		out, err := exec.Command(
			"hdiutil", "create",
			"-volname", "NoOne",
			"-fs", "APFS",
			"-srcfolder", srcDir,
			"-ov",
			"-format", "UDZO",
			dmgPath,
		).CombinedOutput()
		if err == nil {
			return
		}
		lastOut = strings.TrimSpace(string(out))
		lastErr = err
		if attempt == 4 || !isTransientHdiutilError(lastOut) {
			break
		}
		time.Sleep(time.Duration(2<<attempt) * time.Second)
	}
	t.Fatalf("hdiutil create failed: %s (%v)", lastOut, lastErr)
}

func TestMacOSDMGInstall(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping external runtime/OS tool test in short mode")
	}
	if runtime.GOOS != "darwin" {
		t.Skip("DMG extraction test requires macOS hdiutil")
	}

	srcDir := t.TempDir()
	newAppMacOS := filepath.Join(srcDir, "NoOne.app", "Contents", "MacOS")
	if err := os.MkdirAll(newAppMacOS, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(newAppMacOS, "NoOne"), []byte("new-dmg-binary"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcDir, "NoOne.app", "Contents", "Info.plist"), []byte("<plist></plist>"), 0o644); err != nil {
		t.Fatal(err)
	}

	ver := "2026.12.0-beta.4"
	assetName := "noone-" + ver + "-" + runtime.GOARCH + "-no-jre.dmg"
	dmgPath := filepath.Join(t.TempDir(), assetName)
	createTestDMG(t, srcDir, dmgPath)
	dmgBytes, err := os.ReadFile(dmgPath)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(dmgBytes)
	dmgSHA := hex.EncodeToString(sum[:])

	appsDir := t.TempDir()
	targetApp := filepath.Join(appsDir, "NoOne.app")
	oldExe := filepath.Join(targetApp, "Contents", "MacOS", "NoOne")
	if err := os.MkdirAll(filepath.Dir(oldExe), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(oldExe, []byte("old-app-binary"), 0o755); err != nil {
		t.Fatal(err)
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, assetName) {
			_, _ = w.Write(dmgBytes)
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()

	target := detectInstallTargetFor("darwin", runtime.GOARCH, oldExe, true, "2026.12.0-beta.3")
	if target.Surface != SurfaceMacOSApp || !target.CanSelfUpdate || target.BundledJRE {
		t.Fatalf("unexpected macOS app target: %+v", target)
	}

	sleepCmd := exec.Command("sleep", "0.2")
	if err := sleepCmd.Start(); err != nil {
		t.Fatal(err)
	}
	sleepDone := make(chan struct{})
	go func() {
		_ = sleepCmd.Wait()
		close(sleepDone)
	}()
	defer func() { <-sleepDone }()

	res, err := Install(context.Background(), InstallOptions{
		CheckResult: &CheckResult{
			LatestVersion: ver,
			AssetName:     assetName,
			AssetURL:      srv.URL + "/" + assetName,
			AssetSHA256:   dmgSHA,
		},
		Target:             target,
		Relaunch:           false,
		AppPID:             sleepCmd.Process.Pid,
		SkipCodeSignVerify: true,
	})
	if err != nil {
		t.Fatalf("Install macOS DMG failed: %v", err)
	}
	if !res.StagedAfterExit || res.InstalledVersion != ver {
		t.Fatalf("unexpected InstallResult: %+v", res)
	}

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		got, rErr := os.ReadFile(oldExe)
		if rErr == nil && string(got) == "new-dmg-binary" {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	got, rErr := os.ReadFile(oldExe)
	t.Fatalf("timed out waiting for macOS DMG swap: content=%q err=%v", string(got), rErr)
}

func TestManagerChannelSwitchInvalidationAndConcurrentCheckCoalescing(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	pubB64 := base64.StdEncoding.EncodeToString(pub)

	previewVersion := "2099.11.0-rc.1"
	sums := strings.Repeat("a", 64) + "  noone-" + previewVersion + "-arm64.dmg\n" +
		strings.Repeat("b", 64) + "  noone-" + previewVersion + "-arm64-no-jre.dmg\n" +
		strings.Repeat("c", 64) + "  noone-" + previewVersion + "-amd64.dmg\n" +
		strings.Repeat("d", 64) + "  noone-" + previewVersion + "-amd64-no-jre.dmg\n" +
		strings.Repeat("e", 64) + "  noone-" + previewVersion + "-linux-amd64.tar.gz\n" +
		strings.Repeat("f", 64) + "  noone-" + previewVersion + "-linux-amd64-no-jre.tar.gz\n" +
		strings.Repeat("1", 64) + "  noone-" + previewVersion + "-linux-arm64.tar.gz\n" +
		strings.Repeat("2", 64) + "  noone-" + previewVersion + "-linux-arm64-no-jre.tar.gz\n" +
		strings.Repeat("3", 64) + "  noone-" + previewVersion + "-windows-amd64.zip\n" +
		strings.Repeat("4", 64) + "  noone-" + previewVersion + "-windows-amd64-no-jre.zip\n"
	sig := base64.StdEncoding.EncodeToString(ed25519.Sign(priv, SignedSumsMessage(previewVersion, sums)))

	var manifestHits atomic.Int32
	gateEntered := make(chan struct{})
	gateRelease := make(chan struct{})
	var gateOnce sync.Once

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/channels/preview.json":
			manifestHits.Add(1)
			gateOnce.Do(func() {
				close(gateEntered)
				<-gateRelease
			})
			_ = json.NewEncoder(w).Encode(ChannelManifest{
				Channel:    ChannelPreview,
				Version:    previewVersion,
				Tag:        "v" + previewVersion,
				Prerelease: true,
				URL:        "https://github.com/ReaJason/No-One/releases/tag/v" + previewVersion,
			})
		case "/releases/v" + previewVersion + ".json":
			_ = json.NewEncoder(w).Encode(githubRelease{
				TagName:    "v" + previewVersion,
				Body:       "Preview notes",
				Prerelease: true,
				HTMLURL:    "https://github.com/ReaJason/No-One/releases/tag/v" + previewVersion,
			})
		case "/download/v" + previewVersion + "/SHA256SUMS.txt":
			_, _ = w.Write([]byte(sums))
		case "/download/v" + previewVersion + "/SHA256SUMS.txt.sig":
			_, _ = w.Write([]byte(sig + "\n"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	t.Setenv("NOONE_UPDATE_FEED", srv.URL)
	t.Setenv("NOONE_UPDATE_PUBLIC_KEY", pubB64)

	mgr := NewManager(filepath.Join(t.TempDir(), "noone"), false)

	var (
		resAuto   *CheckResult
		errAuto   error
		resManual *CheckResult
		errManual error
		wg        sync.WaitGroup
	)
	wg.Add(2)
	go func() {
		defer wg.Done()
		resAuto, errAuto = mgr.CheckWithManual(context.Background(), ChannelPreview, false)
	}()
	<-gateEntered
	go func() {
		defer wg.Done()
		resManual, errManual = mgr.CheckWithManual(context.Background(), ChannelPreview, true)
	}()
	time.Sleep(40 * time.Millisecond)
	close(gateRelease)
	wg.Wait()

	if errAuto != nil || errManual != nil {
		t.Fatalf("coalesced checks failed: errAuto=%v errManual=%v", errAuto, errManual)
	}
	if resAuto == nil || resManual == nil || resManual.LatestVersion != previewVersion {
		t.Fatalf("expected coalesced CheckResult for %s, got auto=%+v manual=%+v", previewVersion, resAuto, resManual)
	}
	if gotHits := manifestHits.Load(); gotHits != 1 {
		t.Fatalf("manifest hits = %d, want 1 (concurrent identical checks must coalesce)", gotHits)
	}

	previewSnap := mgr.Snapshot(ChannelPreview, true)
	if !previewSnap.AutoCheck || previewSnap.LastCheck == nil || !previewSnap.LastCheck.UpdateAvailable || previewSnap.Progress.Phase != "available" {
		t.Fatalf("unexpected preview snapshot: %+v", previewSnap)
	}
	if !previewSnap.Progress.Manual {
		t.Fatalf("expected coalesced manual check to mark progress.Manual=true")
	}

	// Snapshot on a different channel must never leak preview LastCheck/available phase.
	stableSnapBeforeReset := mgr.Snapshot(ChannelStable, false)
	if stableSnapBeforeReset.AutoCheck || stableSnapBeforeReset.LastCheck != nil || stableSnapBeforeReset.Progress.Phase != "idle" {
		t.Fatalf("stable snapshot leaked preview check: %+v", stableSnapBeforeReset)
	}

	// OnSettingsChanged invalidates stale channel state cleanly.
	mgr.OnSettingsChanged(ChannelStable)
	previewSnapAfterReset := mgr.Snapshot(ChannelPreview, true)
	if previewSnapAfterReset.LastCheck != nil || previewSnapAfterReset.Progress.Phase != "idle" {
		t.Fatalf("expected OnSettingsChanged(stable) to clear stale preview state, got %+v", previewSnapAfterReset)
	}
}

type tarTestEntry struct {
	name     string
	typeflag byte
	linkname string
	data     []byte
}

func buildCustomTarGzBytes(t *testing.T, entries []tarTestEntry) []byte {
	t.Helper()
	var buf bytes.Buffer
	gzw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gzw)
	for _, entry := range entries {
		typeflag := entry.typeflag
		if typeflag == 0 {
			typeflag = tar.TypeReg
		}
		mode := int64(0o644)
		switch typeflag {
		case tar.TypeDir:
			mode = 0o755
		case tar.TypeSymlink:
			mode = 0o777
		}
		hdr := &tar.Header{
			Name:     entry.name,
			Typeflag: typeflag,
			Linkname: entry.linkname,
			Mode:     mode,
			Size:     int64(len(entry.data)),
		}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatal(err)
		}
		if typeflag == tar.TypeReg && len(entry.data) > 0 {
			if _, err := tw.Write(entry.data); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gzw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

type zipTestEntry struct {
	name string
	mode os.FileMode
	data []byte
}

func buildCustomZipBytes(t *testing.T, entries []zipTestEntry) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, entry := range entries {
		hdr := &zip.FileHeader{
			Name:   entry.name,
			Method: zip.Deflate,
		}
		mode := entry.mode
		if mode == 0 {
			mode = 0o644
		}
		hdr.SetMode(mode)
		w, err := zw.CreateHeader(hdr)
		if err != nil {
			t.Fatal(err)
		}
		if len(entry.data) > 0 {
			if _, err := w.Write(entry.data); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestInstallRejectsSymlinkEscapeArchives(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink extraction test requires unix symlink privileges")
	}

	outsideDir := t.TempDir()
	cases := []struct {
		name      string
		assetName string
		build     func(t *testing.T) []byte
		canary    string
	}{
		{
			name:      "tar.gz absolute symlink escape",
			assetName: "update.tar.gz",
			canary:    "canary-targz-abs.txt",
			build: func(t *testing.T) []byte {
				return buildCustomTarGzBytes(t, []tarTestEntry{
					{name: "escape", typeflag: tar.TypeSymlink, linkname: outsideDir},
					{name: "escape/canary-targz-abs.txt", typeflag: tar.TypeReg, data: []byte("inert-marker")},
				})
			},
		},
		{
			name:      "zip absolute symlink escape",
			assetName: "update.zip",
			canary:    "canary-zip-abs.txt",
			build: func(t *testing.T) []byte {
				return buildCustomZipBytes(t, []zipTestEntry{
					{name: "escape", mode: os.ModeSymlink | 0o777, data: []byte(outsideDir)},
					{name: "escape/canary-zip-abs.txt", mode: 0o644, data: []byte("inert-marker")},
				})
			},
		},
		{
			name:      "tar.gz relative symlink escape",
			assetName: "update-rel.tar.gz",
			canary:    "canary-targz-rel.txt",
			build: func(t *testing.T) []byte {
				return buildCustomTarGzBytes(t, []tarTestEntry{
					{name: "sub/escape", typeflag: tar.TypeSymlink, linkname: "../../outside"},
					{name: "sub/escape/canary-targz-rel.txt", typeflag: tar.TypeReg, data: []byte("inert-marker")},
				})
			},
		},
		{
			name:      "zip relative symlink escape",
			assetName: "update-rel.zip",
			canary:    "canary-zip-rel.txt",
			build: func(t *testing.T) []byte {
				return buildCustomZipBytes(t, []zipTestEntry{
					{name: "sub/escape", mode: os.ModeSymlink | 0o777, data: []byte("../../outside")},
					{name: "sub/escape/canary-zip-rel.txt", mode: 0o644, data: []byte("inert-marker")},
				})
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			installDir := t.TempDir()
			archiveBytes := tc.build(t)
			sum := sha256.Sum256(archiveBytes)
			archiveSHA := hex.EncodeToString(sum[:])

			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if strings.HasSuffix(r.URL.Path, tc.assetName) {
					_, _ = w.Write(archiveBytes)
					return
				}
				http.NotFound(w, r)
			}))
			defer srv.Close()

			_, err := Install(context.Background(), InstallOptions{
				CheckResult: &CheckResult{
					LatestVersion: "0.2.0",
					AssetName:     tc.assetName,
					AssetURL:      srv.URL + "/" + tc.assetName,
					AssetSHA256:   archiveSHA,
				},
				Target: InstallTarget{
					OS:         "linux",
					Arch:       "amd64",
					Surface:    SurfaceStandalone,
					TargetPath: installDir,
				},
			})
			if err == nil {
				t.Fatalf("expected Install to reject symlink escape archive %s", tc.assetName)
			}
			if _, readErr := os.ReadFile(filepath.Join(outsideDir, tc.canary)); !errors.Is(readErr, os.ErrNotExist) {
				t.Fatalf("expected outside canary %s to be absent, got err=%v", tc.canary, readErr)
			}
		})
	}
}

func TestArchiveExtractionChainedSymlinkEscapeRejected(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink extraction test requires unix symlink privileges")
	}

	tarPath := filepath.Join(t.TempDir(), "chained.tar.gz")
	tarBytes := buildCustomTarGzBytes(t, []tarTestEntry{
		{name: "a", typeflag: tar.TypeDir},
		{name: "a/b", typeflag: tar.TypeSymlink, linkname: ".."},
		{name: "a/b/c", typeflag: tar.TypeSymlink, linkname: "../../outside"},
	})
	if err := os.WriteFile(tarPath, tarBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := extractTarGz(tarPath, t.TempDir()); err == nil {
		t.Fatalf("expected chained symlink escape in tar.gz to be rejected")
	}

	zipPath := filepath.Join(t.TempDir(), "chained.zip")
	zipBytes := buildCustomZipBytes(t, []zipTestEntry{
		{name: "a/", mode: os.ModeDir | 0o755},
		{name: "a/b", mode: os.ModeSymlink | 0o777, data: []byte("..")},
		{name: "a/b/c", mode: os.ModeSymlink | 0o777, data: []byte("../../outside")},
	})
	if err := os.WriteFile(zipPath, zipBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := extractZip(zipPath, t.TempDir()); err == nil {
		t.Fatalf("expected chained symlink escape in zip to be rejected")
	}
}

func TestArchiveExtractionAllowsValidRelativeSymlinks(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink extraction test requires unix symlink privileges")
	}

	tarPath := filepath.Join(t.TempDir(), "valid-jre.tar.gz")
	tarBytes := buildCustomTarGzBytes(t, []tarTestEntry{
		{name: "jre/lib/libfoo.so.1.2", typeflag: tar.TypeReg, data: []byte("elf-payload")},
		{name: "jre/lib/libfoo.so.1", typeflag: tar.TypeSymlink, linkname: "libfoo.so.1.2"},
		{name: "jre/lib/libfoo.so", typeflag: tar.TypeSymlink, linkname: "libfoo.so.1"},
		{name: "jre/bin/java-alias", typeflag: tar.TypeSymlink, linkname: "../lib/libfoo.so"},
	})
	if err := os.WriteFile(tarPath, tarBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	tarDest := t.TempDir()
	if err := extractTarGz(tarPath, tarDest); err != nil {
		t.Fatalf("extractTarGz valid relative symlinks failed: %v", err)
	}
	for _, rel := range []string{"jre/lib/libfoo.so.1", "jre/lib/libfoo.so", "jre/bin/java-alias"} {
		got, err := os.ReadFile(filepath.Join(tarDest, rel))
		if err != nil || string(got) != "elf-payload" {
			t.Fatalf("tar symlink %s content = %q err=%v, want elf-payload", rel, string(got), err)
		}
	}

	zipPath := filepath.Join(t.TempDir(), "valid-jre.zip")
	zipBytes := buildCustomZipBytes(t, []zipTestEntry{
		{name: "jre/lib/libfoo.so.1.2", mode: 0o644, data: []byte("zip-elf-payload")},
		{name: "jre/lib/libfoo.so.1", mode: os.ModeSymlink | 0o777, data: []byte("libfoo.so.1.2")},
		{name: "jre/lib/libfoo.so", mode: os.ModeSymlink | 0o777, data: []byte("libfoo.so.1")},
		{name: "jre/bin/java-alias", mode: os.ModeSymlink | 0o777, data: []byte("../lib/libfoo.so")},
	})
	if err := os.WriteFile(zipPath, zipBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	zipDest := t.TempDir()
	if err := extractZip(zipPath, zipDest); err != nil {
		t.Fatalf("extractZip valid relative symlinks failed: %v", err)
	}
	for _, rel := range []string{"jre/lib/libfoo.so.1", "jre/lib/libfoo.so", "jre/bin/java-alias"} {
		got, err := os.ReadFile(filepath.Join(zipDest, rel))
		if err != nil || string(got) != "zip-elf-payload" {
			t.Fatalf("zip symlink %s content = %q err=%v, want zip-elf-payload", rel, string(got), err)
		}
	}
}

func TestExtractZipNormalizesBackslashes(t *testing.T) {
	validZipPath := filepath.Join(t.TempDir(), "win-paths.zip")
	validZipBytes := buildCustomZipBytes(t, []zipTestEntry{
		{name: `sub\dir\hello.txt`, mode: 0o644, data: []byte("hello-win")},
	})
	if err := os.WriteFile(validZipPath, validZipBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	dest := t.TempDir()
	if err := extractZip(validZipPath, dest); err != nil {
		t.Fatalf("extractZip with backslash path failed: %v", err)
	}
	got, err := os.ReadFile(filepath.Join(dest, "sub", "dir", "hello.txt"))
	if err != nil || string(got) != "hello-win" {
		t.Fatalf("extracted backslash file = %q err=%v, want hello-win", string(got), err)
	}

	escapeZipPath := filepath.Join(t.TempDir(), "win-escape.zip")
	escapeZipBytes := buildCustomZipBytes(t, []zipTestEntry{
		{name: `..\escape.txt`, mode: 0o644, data: []byte("nope")},
	})
	if err := os.WriteFile(escapeZipPath, escapeZipBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := extractZip(escapeZipPath, t.TempDir()); err == nil {
		t.Fatalf("expected backslash parent traversal in zip to be rejected")
	}
}

func TestExtractTarGzRejectsHardLinksAndSpecialNodes(t *testing.T) {
	cases := []struct {
		name  string
		entry tarTestEntry
	}{
		{name: "hard link", entry: tarTestEntry{name: "hardlink", typeflag: tar.TypeLink, linkname: "target.txt"}},
		{name: "char device", entry: tarTestEntry{name: "chardev", typeflag: tar.TypeChar}},
		{name: "block device", entry: tarTestEntry{name: "blockdev", typeflag: tar.TypeBlock}},
		{name: "fifo", entry: tarTestEntry{name: "pipe", typeflag: tar.TypeFifo}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tarPath := filepath.Join(t.TempDir(), "unsafe.tar.gz")
			if err := os.WriteFile(tarPath, buildCustomTarGzBytes(t, []tarTestEntry{tc.entry}), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := extractTarGz(tarPath, t.TempDir()); err == nil {
				t.Fatalf("expected tar.gz with %s to be rejected", tc.name)
			}
		})
	}
}

func TestArchiveExtractionTargetSideChainedSymlinkEscapeRejected(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink extraction test requires unix symlink privileges")
	}

	tarCases := []struct {
		name    string
		entries []tarTestEntry
	}{
		{
			name: "tar.gz forward order a/b -> .. then a/escape -> b/..",
			entries: []tarTestEntry{
				{name: "a", typeflag: tar.TypeDir},
				{name: "a/b", typeflag: tar.TypeSymlink, linkname: ".."},
				{name: "a/escape", typeflag: tar.TypeSymlink, linkname: "b/.."},
			},
		},
		{
			name: "tar.gz reverse order a/escape -> b/.. then a/b -> ..",
			entries: []tarTestEntry{
				{name: "a", typeflag: tar.TypeDir},
				{name: "a/escape", typeflag: tar.TypeSymlink, linkname: "b/.."},
				{name: "a/b", typeflag: tar.TypeSymlink, linkname: ".."},
			},
		},
		{
			name: "tar.gz dangling chained escape a/b -> .. then a/escape -> b/../outside",
			entries: []tarTestEntry{
				{name: "a", typeflag: tar.TypeDir},
				{name: "a/b", typeflag: tar.TypeSymlink, linkname: ".."},
				{name: "a/escape", typeflag: tar.TypeSymlink, linkname: "b/../outside"},
			},
		},
		{
			name: "tar.gz self symlink cycle",
			entries: []tarTestEntry{
				{name: "a/loop", typeflag: tar.TypeSymlink, linkname: "loop"},
			},
		},
		{
			name: "tar.gz mutual symlink cycle",
			entries: []tarTestEntry{
				{name: "a/x", typeflag: tar.TypeSymlink, linkname: "y"},
				{name: "a/y", typeflag: tar.TypeSymlink, linkname: "x"},
			},
		},
	}
	for _, tc := range tarCases {
		t.Run(tc.name, func(t *testing.T) {
			tarPath := filepath.Join(t.TempDir(), "escape.tar.gz")
			if err := os.WriteFile(tarPath, buildCustomTarGzBytes(t, tc.entries), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := extractTarGz(tarPath, t.TempDir()); err == nil {
				t.Fatalf("expected %s to be rejected", tc.name)
			}
		})
	}

	zipCases := []struct {
		name    string
		entries []zipTestEntry
	}{
		{
			name: "zip forward order a/b -> .. then a/escape -> b/..",
			entries: []zipTestEntry{
				{name: "a/", mode: os.ModeDir | 0o755},
				{name: "a/b", mode: os.ModeSymlink | 0o777, data: []byte("..")},
				{name: "a/escape", mode: os.ModeSymlink | 0o777, data: []byte("b/..")},
			},
		},
		{
			name: "zip reverse order a/escape -> b/.. then a/b -> ..",
			entries: []zipTestEntry{
				{name: "a/", mode: os.ModeDir | 0o755},
				{name: "a/escape", mode: os.ModeSymlink | 0o777, data: []byte("b/..")},
				{name: "a/b", mode: os.ModeSymlink | 0o777, data: []byte("..")},
			},
		},
		{
			name: "zip mutual symlink cycle",
			entries: []zipTestEntry{
				{name: "a/x", mode: os.ModeSymlink | 0o777, data: []byte("y")},
				{name: "a/y", mode: os.ModeSymlink | 0o777, data: []byte("x")},
			},
		},
	}
	for _, tc := range zipCases {
		t.Run(tc.name, func(t *testing.T) {
			zipPath := filepath.Join(t.TempDir(), "escape.zip")
			if err := os.WriteFile(zipPath, buildCustomZipBytes(t, tc.entries), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := extractZip(zipPath, t.TempDir()); err == nil {
				t.Fatalf("expected %s to be rejected", tc.name)
			}
		})
	}
}

func TestArchiveExtractionSymlinkAliasOverwriteEscapeRejected(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink extraction test requires unix symlink privileges")
	}

	tarCases := []struct {
		name    string
		entries []tarTestEntry
	}{
		{
			name: "tar.gz alias overwritten with symlink",
			entries: []tarTestEntry{
				{name: "a", typeflag: tar.TypeDir},
				{name: "a/p", typeflag: tar.TypeSymlink, linkname: ".."},
				{name: "a/p/evil", typeflag: tar.TypeSymlink, linkname: "a/q/.."},
				{name: "a/p", typeflag: tar.TypeSymlink, linkname: "."},
				{name: "a/q", typeflag: tar.TypeSymlink, linkname: ".."},
			},
		},
		{
			name: "tar.gz alias overwritten with regular file",
			entries: []tarTestEntry{
				{name: "a", typeflag: tar.TypeDir},
				{name: "a/p", typeflag: tar.TypeSymlink, linkname: ".."},
				{name: "a/p/evil", typeflag: tar.TypeSymlink, linkname: "a/q/.."},
				{name: "a/p", typeflag: tar.TypeReg, data: []byte("shadow")},
				{name: "a/q", typeflag: tar.TypeSymlink, linkname: ".."},
			},
		},
	}
	for _, tc := range tarCases {
		t.Run(tc.name, func(t *testing.T) {
			tarPath := filepath.Join(t.TempDir(), "alias-escape.tar.gz")
			if err := os.WriteFile(tarPath, buildCustomTarGzBytes(t, tc.entries), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := extractTarGz(tarPath, t.TempDir()); err == nil {
				t.Fatalf("expected %s to be rejected", tc.name)
			}
		})
	}

	zipCases := []struct {
		name    string
		entries []zipTestEntry
	}{
		{
			name: "zip alias overwritten with symlink",
			entries: []zipTestEntry{
				{name: "a/", mode: os.ModeDir | 0o755},
				{name: "a/p", mode: os.ModeSymlink | 0o777, data: []byte("..")},
				{name: "a/p/evil", mode: os.ModeSymlink | 0o777, data: []byte("a/q/..")},
				{name: "a/p", mode: os.ModeSymlink | 0o777, data: []byte(".")},
				{name: "a/q", mode: os.ModeSymlink | 0o777, data: []byte("..")},
			},
		},
		{
			name: "zip alias overwritten with regular file",
			entries: []zipTestEntry{
				{name: "a/", mode: os.ModeDir | 0o755},
				{name: "a/p", mode: os.ModeSymlink | 0o777, data: []byte("..")},
				{name: "a/p/evil", mode: os.ModeSymlink | 0o777, data: []byte("a/q/..")},
				{name: "a/p", mode: 0o644, data: []byte("shadow")},
				{name: "a/q", mode: os.ModeSymlink | 0o777, data: []byte("..")},
			},
		},
	}
	for _, tc := range zipCases {
		t.Run(tc.name, func(t *testing.T) {
			zipPath := filepath.Join(t.TempDir(), "alias-escape.zip")
			if err := os.WriteFile(zipPath, buildCustomZipBytes(t, tc.entries), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := extractZip(zipPath, t.TempDir()); err == nil {
				t.Fatalf("expected %s to be rejected", tc.name)
			}
		})
	}
}

func TestArchiveExtractionRejectsOversizedSymlinkTarget(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink extraction test requires unix symlink privileges")
	}

	oversizedTarget := strings.Repeat("a", maxSymlinkTargetBytes+1)

	tarPath := filepath.Join(t.TempDir(), "long-link.tar.gz")
	tarBytes := buildCustomTarGzBytes(t, []tarTestEntry{
		{name: "longlink", typeflag: tar.TypeSymlink, linkname: oversizedTarget},
	})
	if err := os.WriteFile(tarPath, tarBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := extractTarGz(tarPath, t.TempDir()); err == nil {
		t.Fatalf("expected oversized symlink target in tar.gz to be rejected")
	}

	zipPath := filepath.Join(t.TempDir(), "long-link.zip")
	zipBytes := buildCustomZipBytes(t, []zipTestEntry{
		{name: "longlink", mode: os.ModeSymlink | 0o777, data: []byte(oversizedTarget)},
	})
	if err := os.WriteFile(zipPath, zipBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := extractZip(zipPath, t.TempDir()); err == nil {
		t.Fatalf("expected oversized symlink target in zip to be rejected")
	}
}

func TestArchiveExtractionEnforcesSizeAndEntryCaps(t *testing.T) {
	payload := bytes.Repeat([]byte("A"), 600)

	tarMultiPath := filepath.Join(t.TempDir(), "multi.tar.gz")
	if err := os.WriteFile(tarMultiPath, buildTarGzBytes(t, map[string][]byte{
		"a.bin": payload,
		"b.bin": payload,
	}), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := extractTarGzWithLimits(tarMultiPath, t.TempDir(), 1000, 100); err == nil {
		t.Fatalf("expected extractTarGzWithLimits to reject archive exceeding byte cap")
	}
	if err := extractTarGzWithLimits(tarMultiPath, t.TempDir(), 10000, 1); err == nil {
		t.Fatalf("expected extractTarGzWithLimits to reject archive exceeding entry cap")
	}

	zipMultiPath := filepath.Join(t.TempDir(), "multi.zip")
	if err := os.WriteFile(zipMultiPath, buildZipBytes(t, map[string][]byte{
		"a.bin": payload,
		"b.bin": payload,
	}), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := extractZipWithLimits(zipMultiPath, t.TempDir(), 1000, 100); err == nil {
		t.Fatalf("expected extractZipWithLimits to reject archive exceeding byte cap")
	}
	if err := extractZipWithLimits(zipMultiPath, t.TempDir(), 10000, 1); err == nil {
		t.Fatalf("expected extractZipWithLimits to reject archive exceeding entry cap")
	}
}

func TestSanitizeHTTPURL(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		want string
	}{
		{name: "https url", raw: "https://github.com/ReaJason/No-One/releases/tag/v1.0.0", want: "https://github.com/ReaJason/No-One/releases/tag/v1.0.0"},
		{name: "http url with whitespace", raw: "  http://127.0.0.1:8080/releases/v1.0.0  ", want: "http://127.0.0.1:8080/releases/v1.0.0"},
		{name: "uppercase scheme", raw: "HTTPS://example.com/release", want: "HTTPS://example.com/release"},
		{name: "ipv6 host", raw: "http://[::1]:8080/release", want: "http://[::1]:8080/release"},
		{name: "file scheme", raw: "file:///tmp/inert-release-marker", want: ""},
		{name: "javascript scheme", raw: "javascript:alert(1)", want: ""},
		{name: "custom scheme", raw: "noone-custom://open/release", want: ""},
		{name: "data scheme", raw: "data:text/html,<script>alert(1)</script>", want: ""},
		{name: "scheme relative", raw: "//example.com/release", want: ""},
		{name: "empty host", raw: "https:///path-only", want: ""},
		{name: "port without host", raw: "https://:443/path", want: ""},
		{name: "empty string", raw: "   ", want: ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := sanitizeHTTPURL(tc.raw); got != tc.want {
				t.Fatalf("sanitizeHTTPURL(%q) = %q, want %q", tc.raw, got, tc.want)
			}
		})
	}
}

func TestCheckRejectsNonHTTPReleaseAndNoteURLs(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	pubB64 := base64.StdEncoding.EncodeToString(pub)

	ver := "2027.2.0"
	asset := "noone-" + ver + "-linux-amd64.tar.gz"
	sumBytes := sha256.Sum256([]byte("payload"))
	sums := hex.EncodeToString(sumBytes[:]) + "  " + asset + "\n"
	sig := base64.StdEncoding.EncodeToString(ed25519.Sign(priv, SignedSumsMessage(ver, sums)))

	cases := []struct {
		name           string
		manifestURL    string
		relMetaHTMLURL string
		noteURL        string
		wantReleaseURL string
		wantNoteURL    string
	}{
		{
			name:           "file scheme in manifest and notes stripped",
			manifestURL:    "file:///tmp/inert-release-marker",
			relMetaHTMLURL: "file:///etc/passwd",
			noteURL:        "file:///tmp/note-marker",
			wantReleaseURL: "",
			wantNoteURL:    "",
		},
		{
			name:           "javascript scheme stripped",
			manifestURL:    "javascript:alert(1)",
			relMetaHTMLURL: "",
			noteURL:        "javascript:void(0)",
			wantReleaseURL: "",
			wantNoteURL:    "",
		},
		{
			name:           "custom scheme stripped",
			manifestURL:    "custom-app://open?x=1",
			relMetaHTMLURL: "smb://attacker/share",
			noteURL:        "vscode://file/tmp/a",
			wantReleaseURL: "",
			wantNoteURL:    "",
		},
		{
			name:           "valid https manifest url preserved even when relMeta html_url is invalid",
			manifestURL:    "https://github.com/ReaJason/No-One/releases/tag/v" + ver,
			relMetaHTMLURL: "file:///tmp/override-attempt",
			noteURL:        "https://github.com/ReaJason/No-One/releases/tag/v" + ver,
			wantReleaseURL: "https://github.com/ReaJason/No-One/releases/tag/v" + ver,
			wantNoteURL:    "https://github.com/ReaJason/No-One/releases/tag/v" + ver,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/channels/stable.json":
					_ = json.NewEncoder(w).Encode(ChannelManifest{
						Channel: ChannelStable,
						Version: ver,
						Tag:     "v" + ver,
						URL:     tc.manifestURL,
					})
				case "/channels/notes-stable.json":
					_ = json.NewEncoder(w).Encode(ChannelNotesFeed{
						Channel: ChannelStable,
						Releases: []ReleaseNoteEntry{
							{
								Version: ver,
								Tag:     "v" + ver,
								URL:     tc.noteURL,
								Notes:   "### Fixes\n- Validate release URL schemes.",
							},
						},
					})
				case "/releases/v" + ver + ".json":
					_ = json.NewEncoder(w).Encode(githubRelease{
						TagName: "v" + ver,
						Body:    "### Fixes\n- Validate release URL schemes.",
						HTMLURL: tc.relMetaHTMLURL,
					})
				case "/download/v" + ver + "/SHA256SUMS.txt":
					_, _ = w.Write([]byte(sums))
				case "/download/v" + ver + "/SHA256SUMS.txt.sig":
					_, _ = w.Write([]byte(sig + "\n"))
				default:
					http.NotFound(w, r)
				}
			}))
			defer srv.Close()

			res, err := Check(context.Background(), CheckOptions{
				CurrentVersion: "2026.12.0",
				Channel:        ChannelStable,
				FeedOverride:   srv.URL,
				PublicKey:      pubB64,
				Target: InstallTarget{
					OS:         "linux",
					Arch:       "amd64",
					Surface:    SurfaceStandalone,
					BundledJRE: true,
				},
			})
			if err != nil {
				t.Fatalf("Check failed: %v", err)
			}
			if !res.Signed || !res.SignatureChecked || res.AssetName != asset || res.AssetSHA256 == "" {
				t.Fatalf("expected signed asset metadata to remain intact, got %+v", res)
			}
			if res.ReleaseURL != tc.wantReleaseURL {
				t.Fatalf("ReleaseURL = %q, want %q", res.ReleaseURL, tc.wantReleaseURL)
			}
			if len(res.ChangelogEntries) != 1 || res.ChangelogEntries[0].URL != tc.wantNoteURL {
				t.Fatalf("ChangelogEntries = %+v, want single entry with URL %q", res.ChangelogEntries, tc.wantNoteURL)
			}
		})
	}
}

func TestReleaseEntriesFromGitHubListSanitizesHTMLURL(t *testing.T) {
	entries := releaseEntriesFromGitHubList([]githubRelease{
		{TagName: "v2027.1.0", HTMLURL: "https://github.com/ReaJason/No-One/releases/tag/v2027.1.0", Body: "ok"},
		{TagName: "v2027.1.1", HTMLURL: "file:///tmp/evil", Body: "bad file"},
		{TagName: "v2027.1.2", HTMLURL: "javascript:alert(1)", Body: "bad js"},
		{TagName: "v2027.1.3", HTMLURL: "custom://open", Body: "bad custom"},
	})
	if len(entries) != 4 {
		t.Fatalf("expected 4 entries, got %d", len(entries))
	}
	if entries[0].URL != "https://github.com/ReaJason/No-One/releases/tag/v2027.1.0" {
		t.Fatalf("entries[0].URL = %q, want valid https URL", entries[0].URL)
	}
	for i := 1; i < len(entries); i++ {
		if entries[i].URL != "" {
			t.Fatalf("entries[%d].URL = %q, want empty string", i, entries[i].URL)
		}
	}
}
