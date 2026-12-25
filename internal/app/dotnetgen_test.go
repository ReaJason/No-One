package app

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"runtime"
	"strings"
	"testing"

	"noone/internal/comm/traffic"
	"noone/internal/dotnetgen"
	"noone/internal/scriptgen"
	"noone/internal/store"
)

func advancedDotNetOptions(targetVersion string) *scriptgen.DotNetOptions {
	return &scriptgen.DotNetOptions{
		Mode:          dotnetgen.ModeAdvanced,
		Container:     dotnetgen.ContainerASPNETCore,
		Component:     dotnetgen.ComponentMiddleware,
		TargetVersion: targetVersion,
		RoutePattern:  "/api/dotnet-advanced",
		HTTPMethods:   []string{"POST"},
		Namespace:     "Lab.Web",
		ClassName:     "LabMiddleware",
		AssemblyName:  "Lab.Web.Connector",
	}
}

func advancedDotNetTrafficProfile(t *testing.T, pskHex string) traffic.TrafficProfile {
	t.Helper()
	profile := traffic.DefaultTrafficProfile()
	profile.ID = "dotnet-advanced-profile"
	profile.Name = "DotNet advanced traffic profile"
	profile.Password = ""
	profile.PSKHex = pskHex
	profile.Request.Match = []traffic.MatchRule{{
		Location: "header",
		Name:     "X-DotNet-Gate",
		Op:       "exact",
		Value:    "dotnet-open",
	}}
	withHash, err := profile.WithHash()
	if err != nil {
		t.Fatalf("TrafficProfile.WithHash: %v", err)
	}
	return withHash
}

func assertAdvancedArtifactHashes(t *testing.T, artifacts []scriptgen.ScriptArtifact) {
	t.Helper()
	if len(artifacts) != 6 {
		t.Fatalf("advanced .NET artifacts = %d, want 6", len(artifacts))
	}
	seen := make(map[string]bool, len(artifacts))
	for _, artifact := range artifacts {
		if seen[artifact.Filename] {
			t.Fatalf("duplicate artifact filename %q", artifact.Filename)
		}
		seen[artifact.Filename] = true
		sum := sha256.Sum256([]byte(artifact.Content))
		if got := hex.EncodeToString(sum[:]); got != artifact.SHA256 {
			t.Errorf("artifact %s sha256 = %s, want %s", artifact.Filename, artifact.SHA256, got)
		}
		if artifact.ContentType == "" || artifact.Encoding != "utf8" || artifact.Content == "" {
			t.Errorf("artifact %s is missing contract metadata: %+v", artifact.Filename, artifact)
		}
	}
}

func advancedArtifactContent(t *testing.T, artifacts []scriptgen.ScriptArtifact, filename string) string {
	t.Helper()
	for _, artifact := range artifacts {
		if artifact.Filename == filename {
			return artifact.Content
		}
	}
	t.Fatalf("advanced artifact %q is missing", filename)
	return ""
}

func TestDotNetGenCatalogPreviewAndVersionFallback(t *testing.T) {
	ctx := context.Background()
	svc := openAppForJavaGenTest(t)

	catalog := svc.DotNetGenCatalog()
	if len(catalog.Containers) != 2 || len(catalog.Templates) != 11 {
		t.Fatalf("catalog = %+v", catalog)
	}

	pskHex := strings.Repeat("11", 32)
	profile := advancedDotNetTrafficProfile(t, pskHex)
	preview, err := svc.PreviewScriptWithAllOptions(
		ctx,
		"dotnet",
		"",
		"",
		nil,
		advancedDotNetOptions("net8"),
		&profile,
	)
	if err != nil {
		t.Fatalf("PreviewScriptWithAllOptions: %v", err)
	}
	if preview.DraftID == "" || preview.PSKHex != pskHex || preview.Script == nil {
		t.Fatalf("preview metadata = %+v", preview)
	}
	script := preview.Script
	assertAdvancedArtifactHashes(t, script.Artifacts)
	if script.Profile != "aspnet_core/middleware" || script.TargetTier != "net8_modern" || script.PreferredCipherSuite != 1 {
		t.Fatalf("script metadata = %+v", script)
	}
	if script.TrafficProfileHash != profile.Hash || script.TrafficProfileID != profile.ID {
		t.Fatalf("traffic metadata = id %q hash %q, want id %q hash %q", script.TrafficProfileID, script.TrafficProfileHash, profile.ID, profile.Hash)
	}
	if script.SiteBaseIDHex == "" || script.ConnectorSHA256 == "" {
		t.Fatalf("missing identity metadata: base=%q connector=%q", script.SiteBaseIDHex, script.ConnectorSHA256)
	}
	runtimeSource := advancedArtifactContent(t, script.Artifacts, "ConnectorRuntime.cs")
	if !strings.Contains(runtimeSource, "X-DotNet-Gate") || !strings.Contains(runtimeSource, "dotnet-open") {
		t.Fatalf("generated runtime is missing traffic gate: %s", runtimeSource)
	}

	fallback, err := svc.PreviewScriptWithAllOptions(
		ctx,
		"dotnet",
		"",
		"",
		nil,
		advancedDotNetOptions("net35"),
		&profile,
	)
	if err != nil {
		t.Fatalf("PreviewScriptWithAllOptions(net35): %v", err)
	}
	if fallback.Script.TargetTier != "net35_baseline" || fallback.Script.PreferredCipherSuite != 2 {
		t.Fatalf("fallback metadata = %+v", fallback.Script)
	}
	if len(fallback.Script.Artifacts) != 6 || !strings.Contains(fallback.Script.Artifacts[2].Content, "<TargetFramework>net8.0</TargetFramework>") {
		t.Fatalf("fallback changed the ASP.NET Core host target: %+v", fallback.Script.Artifacts)
	}
}

func TestDotNetGenGenerateRotateAndDownload(t *testing.T) {
	ctx := context.Background()
	svc := openAppForJavaGenTest(t)
	initialPSK := strings.Repeat("22", 32)
	site, err := svc.CreateSite(ctx, CreateSiteInput{
		Name:    "DotNet Advanced Site",
		Runtime: "dotnet",
		PSKHex:  initialPSK,
	})
	if err != nil {
		t.Fatalf("CreateSite: %v", err)
	}

	profile := advancedDotNetTrafficProfile(t, initialPSK)
	generated, err := svc.GenerateScriptWithAllOptions(
		ctx,
		AdminActor(),
		site.ID,
		"dotnet",
		"",
		nil,
		advancedDotNetOptions("net8"),
		&profile,
	)
	if err != nil {
		t.Fatalf("GenerateScriptWithAllOptions: %v", err)
	}
	assertAdvancedArtifactHashes(t, generated.Artifacts)
	if generated.TrafficProfileHash != profile.Hash || generated.TrafficProfileID != profile.ID {
		t.Fatalf("generated traffic metadata = id %q hash %q", generated.TrafficProfileID, generated.TrafficProfileHash)
	}
	if generated.SHA256 != generated.Artifacts[0].SHA256 || generated.Content != generated.Artifacts[0].Content {
		t.Fatalf("primary artifact metadata is inconsistent")
	}
	stored, err := svc.GetSite(ctx, site.ID)
	if err != nil {
		t.Fatalf("GetSite: %v", err)
	}
	if stored.PendingTrafficHash != profile.Hash {
		t.Fatalf("pending traffic hash = %q, want %q", stored.PendingTrafficHash, profile.Hash)
	}

	rotated, err := svc.RotateSiteKeyWithAllOptions(
		ctx,
		site.ID,
		"dotnet",
		"",
		nil,
		advancedDotNetOptions("net8"),
		&profile,
	)
	if err != nil {
		t.Fatalf("RotateSiteKeyWithAllOptions: %v", err)
	}
	assertAdvancedArtifactHashes(t, rotated.Artifacts)
	stored, err = svc.GetSite(ctx, site.ID)
	if err != nil {
		t.Fatalf("GetSite after rotate: %v", err)
	}
	if stored.PSKHex == initialPSK || stored.PSKHex == "" {
		t.Fatalf("site PSK was not rotated")
	}
	rotatedRuntime := advancedArtifactContent(t, rotated.Artifacts, "ConnectorRuntime.cs")
	if !strings.Contains(strings.ToLower(rotatedRuntime), strings.ToLower(stored.PSKHex)) {
		t.Fatalf("rotated runtime does not contain the new site PSK")
	}

	rotatedProfile := advancedDotNetTrafficProfile(t, stored.PSKHex)
	perFile, err := svc.DownloadScriptToWorkspaceWithAllOptions(
		ctx,
		AdminActor(),
		site.ID,
		"advanced/files/runtime.cs",
		"",
		nil,
		advancedDotNetOptions("net8"),
		&rotatedProfile,
	)
	if err != nil {
		t.Fatalf("DownloadScriptToWorkspaceWithAllOptions(files): %v", err)
	}
	assertDownloadedArtifacts(t, perFile)
	if perFile.LocalPath != perFile.Artifacts[0].LocalPath || perFile.Script.TrafficProfileHash != rotatedProfile.Hash {
		t.Fatalf("per-file download metadata = %+v", perFile)
	}

	zipped, err := svc.DownloadScriptToWorkspaceWithAllOptions(
		ctx,
		AdminActor(),
		site.ID,
		"advanced/bundle.zip",
		"",
		nil,
		advancedDotNetOptions("net8"),
		&rotatedProfile,
	)
	if err != nil {
		t.Fatalf("DownloadScriptToWorkspaceWithAllOptions(zip): %v", err)
	}
	if !strings.HasSuffix(strings.ToLower(zipped.LocalPath), ".zip") || len(zipped.Artifacts) != 6 {
		t.Fatalf("zip download metadata = %+v", zipped)
	}
	archive, err := zip.OpenReader(zipped.LocalPath)
	if err != nil {
		t.Fatalf("zip.OpenReader: %v", err)
	}
	defer archive.Close()
	if len(archive.File) != 6 {
		t.Fatalf("zip entries = %d, want 6", len(archive.File))
	}
	byName := make(map[string][]byte, len(archive.File))
	for _, entry := range archive.File {
		reader, err := entry.Open()
		if err != nil {
			t.Fatalf("open zip entry %s: %v", entry.Name, err)
		}
		data, readErr := io.ReadAll(reader)
		_ = reader.Close()
		if readErr != nil {
			t.Fatalf("read zip entry %s: %v", entry.Name, readErr)
		}
		byName[entry.Name] = data
	}
	for _, artifact := range zipped.Artifacts {
		sum := sha256.Sum256(byName[artifact.Filename])
		if hex.EncodeToString(sum[:]) != artifact.SHA256 {
			t.Errorf("zip artifact %s sha256 changed", artifact.Filename)
		}
	}
}

func assertDownloadedArtifacts(t *testing.T, downloaded *DownloadedScript) {
	t.Helper()
	if downloaded == nil || len(downloaded.Artifacts) != 6 {
		t.Fatalf("downloaded artifacts = %+v, want 6", downloaded)
	}
	for _, artifact := range downloaded.Artifacts {
		raw, err := os.ReadFile(artifact.LocalPath)
		if err != nil {
			t.Fatalf("read downloaded artifact %s: %v", artifact.Filename, err)
		}
		sum := sha256.Sum256(raw)
		if got := hex.EncodeToString(sum[:]); got != artifact.SHA256 {
			t.Errorf("downloaded artifact %s sha256 = %s, want %s", artifact.Filename, artifact.SHA256, got)
		}
		if len(raw) != artifact.SizeBytes {
			t.Errorf("downloaded artifact %s size = %d, want %d", artifact.Filename, artifact.SizeBytes, len(raw))
		}
		info, err := os.Stat(artifact.LocalPath)
		if err != nil {
			t.Fatalf("stat downloaded artifact %s: %v", artifact.Filename, err)
		}
		if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
			t.Errorf("downloaded artifact %s mode = %o, want 600", artifact.Filename, info.Mode().Perm())
		}
	}
}

func TestAppendGeneratorHistoryDotNetGenValidationAndPlaintext(t *testing.T) {
	ctx := context.Background()
	svc := openAppForJavaGenTest(t)

	optionsJSON, err := json.Marshal(advancedDotNetOptions("net8"))
	if err != nil {
		t.Fatal(err)
	}
	scriptJSON := json.RawMessage(`{"runtime":"dotnet","content":"plaintext-psk-value","nested":{"value":"visible"}}`)
	entry := store.GeneratorHistoryEntry{
		Runtime:            "dotnet",
		Mode:               "dotnetgen",
		ProfileID:          "aspnet_core/middleware",
		TrafficProfileID:   "dotnet-advanced-profile",
		TrafficProfileName: "DotNet advanced traffic profile",
		TrafficProfileHash: "profile-hash",
		Filename:           "GeneratedComponent.cs",
		SHA256:             strings.Repeat("ab", 32),
		ByteSize:           128,
		DotNetOptions:      optionsJSON,
		Script:             scriptJSON,
	}
	appended, err := svc.AppendGeneratorHistory(ctx, entry)
	if err != nil {
		t.Fatalf("AppendGeneratorHistory: %v", err)
	}
	if appended.ID == "" || appended.CreatedAt == "" || appended.Mode != "dotnetgen" {
		t.Fatalf("appended entry = %+v", appended)
	}
	history, err := svc.ListGeneratorHistory(ctx, 10)
	if err != nil {
		t.Fatalf("ListGeneratorHistory: %v", err)
	}
	if len(history) != 1 || !strings.Contains(string(history[0].Script), "plaintext-psk-value") || !strings.Contains(string(history[0].Script), `"visible"`) {
		t.Fatalf("history did not preserve plaintext script: %+v", history)
	}
	if string(history[0].DotNetOptions) != string(optionsJSON) {
		t.Fatalf("dotnet_options changed: got %s want %s", history[0].DotNetOptions, optionsJSON)
	}

	invalidCases := []struct {
		name    string
		runtime string
		options json.RawMessage
		script  json.RawMessage
	}{
		{
			name:    "dotnetgen requires dotnet runtime",
			runtime: "java",
			options: optionsJSON,
			script:  scriptJSON,
		},
		{
			name:    "invalid advanced options",
			runtime: "dotnet",
			options: json.RawMessage(`{"mode":"advanced","container":"aspnet_core"}`),
			script:  scriptJSON,
		},
		{
			name:    "invalid script json",
			runtime: "dotnet",
			options: optionsJSON,
			script:  json.RawMessage(`{"content":`),
		},
	}
	for _, tc := range invalidCases {
		t.Run(tc.name, func(t *testing.T) {
			invalid := entry
			invalid.ID = ""
			invalid.Runtime = tc.runtime
			invalid.DotNetOptions = tc.options
			invalid.Script = tc.script
			_, appendErr := svc.AppendGeneratorHistory(ctx, invalid)
			if !errors.Is(appendErr, ErrInvalidInput) {
				t.Fatalf("AppendGeneratorHistory error = %v, want ErrInvalidInput", appendErr)
			}
		})
	}
}
