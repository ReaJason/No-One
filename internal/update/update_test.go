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
	"path/filepath"
	"runtime"
	"strings"
	"testing"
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

	previewVersion := "0.1.0-beta.2"
	assetStandard := "noone-0.1.0-beta.2-darwin-arm64.zip"
	assetNoJRE := "noone-0.1.0-beta.2-darwin-arm64-no-jre.zip"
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
		CurrentVersion: "0.1.0-beta.1",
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
		CurrentVersion: "0.1.0-beta.1",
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
		CurrentVersion: "0.1.0-beta.1",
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
		CurrentVersion: "0.1.0-beta.1",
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

	ver := "0.1.0-beta.3"
	assetName := "noone-" + ver + "-" + runtime.GOOS + "-" + runtime.GOARCH + "-no-jre.tar.gz"
	archiveBytes := buildTarGzBytes(t, map[string][]byte{
		"noone-" + ver + "-" + runtime.GOOS + "-" + runtime.GOARCH + "-no-jre/noone":                   []byte("new-binary-v3"),
		"noone-" + ver + "-" + runtime.GOOS + "-" + runtime.GOARCH + "-no-jre/javagen/javagen-cli.jar": []byte("new-jar-v3"),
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

	target := detectInstallTargetFor(runtime.GOOS, runtime.GOARCH, oldExe, false, "0.1.0-beta.2")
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
	hb := detectInstallTargetFor("darwin", "arm64", "/opt/homebrew/Cellar/noone/0.1.0/bin/noone", false, "0.1.0")
	if hb.CanSelfUpdate || hb.ManagedBy != "homebrew" {
		t.Fatalf("expected homebrew detection, got %+v", hb)
	}
	sc := detectInstallTargetFor("windows", "amd64", `C:\Users\dev\scoop\apps\noone\current\NoOne.exe`, true, "0.1.0")
	if sc.CanSelfUpdate || sc.ManagedBy != "scoop" {
		t.Fatalf("expected scoop detection, got %+v", sc)
	}
	nx := detectInstallTargetFor("linux", "amd64", "/nix/store/abc-noone/bin/noone", false, "0.1.0")
	if nx.CanSelfUpdate || nx.ManagedBy != "nix" {
		t.Fatalf("expected nix detection, got %+v", nx)
	}
}
