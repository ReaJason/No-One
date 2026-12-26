package assets_test

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"strings"
	"testing"

	"noone/internal/assets"
	"noone/internal/update"
)

func TestResolveNativeHelperBinaryAllPlatforms(t *testing.T) {
	cases := []struct {
		name         string
		osName       string
		osArch       string
		peArch       string
		wantPlatform string
		wantMagic    string
	}{
		{name: "linux_x86_64", osName: "Linux", osArch: "amd64", wantPlatform: "linux-x86_64", wantMagic: "elf"},
		{name: "linux_aarch64", osName: "Linux", osArch: "aarch64", wantPlatform: "linux-aarch64", wantMagic: "elf"},
		{name: "darwin_arm64", osName: "Mac OS X", osArch: "aarch64", wantPlatform: "darwin-arm64", wantMagic: "macho64"},
		{name: "darwin_x86_64", osName: "Mac OS X", osArch: "x86_64", wantPlatform: "darwin-x86_64", wantMagic: "macho64"},
		{name: "windows_x86_64", osName: "Windows Server 2022", osArch: "amd64", wantPlatform: "windows-x86_64", wantMagic: "pe"},
		{name: "windows_x86", osName: "Windows 10", osArch: "x86", wantPlatform: "windows-x86", wantMagic: "pe"},
		{name: "windows_386", osName: "Windows 10", osArch: "386", wantPlatform: "windows-x86", wantMagic: "pe"},
		{name: "windows_pe_override_x86", osName: "Windows 11", osArch: "amd64", peArch: "i386", wantPlatform: "windows-x86", wantMagic: "pe"},
		{name: "windows_pe_override_386", osName: "Windows 11", osArch: "amd64", peArch: "386", wantPlatform: "windows-x86", wantMagic: "pe"},
		{name: "windows_pe_override_x64", osName: "Windows 11", osArch: "x86", peArch: "x64", wantPlatform: "windows-x86_64", wantMagic: "pe"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			raw, platformID, digest, err := assets.ResolveNativeHelperBinary(tc.osName, tc.osArch, tc.peArch)
			if err != nil {
				t.Fatalf("ResolveNativeHelperBinary(%q, %q, %q): %v", tc.osName, tc.osArch, tc.peArch, err)
			}
			if platformID != tc.wantPlatform {
				t.Fatalf("platformID = %q, want %q", platformID, tc.wantPlatform)
			}
			if len(raw) == 0 {
				t.Fatal("returned empty binary")
			}
			sum := sha256.Sum256(raw)
			if got := hex.EncodeToString(sum[:]); got != digest {
				t.Fatalf("digest = %s, actual sha256 = %s", digest, got)
			}
			switch tc.wantMagic {
			case "elf":
				if len(raw) < 4 || string(raw[:4]) != "\x7fELF" {
					t.Fatalf("expected ELF header magic, got %x", raw[:min(4, len(raw))])
				}
			case "macho64":
				if len(raw) < 4 || (binary.LittleEndian.Uint32(raw[:4]) != 0xfeedfacf && binary.BigEndian.Uint32(raw[:4]) != 0xfeedfacf) {
					t.Fatalf("expected Mach-O 64 magic, got %x", raw[:min(4, len(raw))])
				}
			case "pe":
				if len(raw) < 2 || string(raw[:2]) != "MZ" {
					t.Fatalf("expected PE MZ magic, got %x", raw[:min(2, len(raw))])
				}
			}

			origFirstByte := raw[0]
			raw[0] ^= 0xff
			reloaded, _, _, err := assets.ResolveNativeHelperBinary(tc.osName, tc.osArch, tc.peArch)
			if err != nil {
				t.Fatalf("reload after caller mutation: %v", err)
			}
			if reloaded[0] != origFirstByte {
				t.Fatal("caller mutation corrupted cached native helper slice")
			}
		})
	}

	if _, _, _, err := assets.ResolveNativeHelperBinary("FreeBSD", "amd64", ""); err == nil {
		t.Fatal("expected unsupported platform error for FreeBSD/amd64")
	}
}

func TestResolveCodeExecLayersAndSlimJNAJars(t *testing.T) {
	for _, layerID := range []string{
		assets.PluginIDJavaCodeExecHost,
		assets.PluginIDJavaCodeExecSnippetRunner,
		assets.PluginIDJavaCodeExecJarHost,
		assets.PluginIDJavaCodeExecJnaAdapter,
		assets.PluginIDJavaCodeExecFfmAdapter,
		assets.PluginIDNativeLoaderHelper,
	} {
		payload, err := assets.ResolveCodeExecLayer(layerID)
		if err != nil {
			t.Fatalf("ResolveCodeExecLayer(%q): %v", layerID, err)
		}
		if len(payload) < 8 || binary.BigEndian.Uint32(payload[:4]) != 0xCAFEBABE || binary.BigEndian.Uint16(payload[6:8]) != 49 {
			t.Fatalf("layer %s is not a valid Java 1.5 classfile", layerID)
		}
	}
	if _, err := assets.ResolveCodeExecLayer("unknown.layer"); err == nil {
		t.Fatal("expected error for unknown layer")
	}

	for _, jnaTarget := range [][2]string{
		{"Linux", "x86_64"},
		{"Linux", "aarch64"},
		{"Linux", "i686"},
		{"Mac OS X", "arm64"},
		{"Mac OS X", "x86_64"},
		{"Windows 11", "amd64"},
		{"Windows 10", "x86"},
		{"Windows 11", "aarch64"},
	} {
		jarBytes, platID, digest, err := assets.ResolveSlimJNAJar(jnaTarget[0], jnaTarget[1])
		if err != nil {
			t.Fatalf("ResolveSlimJNAJar(%v): %v", jnaTarget, err)
		}
		if len(jarBytes) < 4 || string(jarBytes[:2]) != "PK" || platID == "" || len(digest) != 64 {
			t.Fatalf("unexpected slim JNA artifact for %v: plat=%q len=%d digest=%q", jnaTarget, platID, len(jarBytes), digest)
		}
	}
}

func TestResolveNativeHelperBinarySignedRequirementEnv(t *testing.T) {
	t.Setenv("NOONE_REQUIRE_SIGNED_HELPER", "1")
	if !assets.HasEmbeddedNativeHelperSignature() {
		_, _, _, err := assets.ResolveNativeHelperBinary("Linux", "amd64", "")
		if err == nil || !strings.Contains(err.Error(), "NOONE_REQUIRE_SIGNED_HELPER=1") {
			t.Fatalf("expected missing-signature rejection when NOONE_REQUIRE_SIGNED_HELPER=1, got %v", err)
		}
		return
	}

	if _, _, _, err := assets.ResolveNativeHelperBinary("Linux", "amd64", ""); err != nil {
		t.Fatalf("embedded signature should verify with default public key: %v", err)
	}
	otherPub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("GenerateKey: %v", err)
	}
	t.Setenv("NOONE_UPDATE_PUBLIC_KEY", base64.StdEncoding.EncodeToString(otherPub))
	if _, _, _, err := assets.ResolveNativeHelperBinary("Linux", "amd64", ""); !errors.Is(err, update.ErrSignatureVerification) {
		t.Fatalf("expected ErrSignatureVerification with mismatched public key, got %v", err)
	}
}

type helperFixture struct {
	platformID  string
	filename    string
	binary      []byte
	digest      string
	sumsRaw     []byte
	manifestRaw []byte
}

func buildHelperFixture(t *testing.T, platformID, filename string, payload []byte) helperFixture {
	t.Helper()
	sum := sha256.Sum256(payload)
	digest := hex.EncodeToString(sum[:])
	sumsRaw := []byte(fmt.Sprintf("%s  %s\n", digest, filename))
	manifestObj := map[string]any{
		"schema_version": 1,
		"helpers": []map[string]any{
			{
				"platform_id": platformID,
				"os":          strings.Split(platformID, "-")[0],
				"arch":        strings.Split(platformID, "-")[1],
				"bits":        64,
				"filename":    filename,
				"size":        len(payload),
				"sha256":      digest,
			},
		},
	}
	manifestRaw, err := json.Marshal(manifestObj)
	if err != nil {
		t.Fatalf("marshal manifest: %v", err)
	}
	return helperFixture{
		platformID:  platformID,
		filename:    filename,
		binary:      append([]byte(nil), payload...),
		digest:      digest,
		sumsRaw:     sumsRaw,
		manifestRaw: manifestRaw,
	}
}

func TestVerifyNativeHelperArtifactHeadersAndManifestChecks(t *testing.T) {
	t.Run("valid_magic_across_os_families", func(t *testing.T) {
		cases := []struct {
			platformID string
			filename   string
			binary     []byte
		}{
			{"linux-x86_64", "noone-native-helper-linux-x86_64", []byte("\x7fELF\x02\x01\x01\x00payload")},
			{"darwin-arm64", "noone-native-helper-darwin-arm64", []byte("\xcf\xfa\xed\xfe\x0c\x00\x00\x01payload")},
			{"darwin-x86_64", "noone-native-helper-darwin-x86_64", []byte("\xfe\xed\xfa\xcf\x01\x00\x00\x07payload")},
			{"windows-x86_64", "noone-native-helper-windows-x86_64.exe", []byte("MZ\x90\x00payload")},
		}
		for _, tc := range cases {
			fx := buildHelperFixture(t, tc.platformID, tc.filename, tc.binary)
			got, err := assets.VerifyNativeHelperArtifact(assets.NativeHelperVerifyInput{
				PlatformID:  fx.platformID,
				Filename:    fx.filename,
				Binary:      fx.binary,
				SumsRaw:     fx.sumsRaw,
				ManifestRaw: fx.manifestRaw,
			})
			if err != nil {
				t.Fatalf("%s failed verification: %v", tc.platformID, err)
			}
			if got != fx.digest {
				t.Fatalf("%s digest = %s, want %s", tc.platformID, got, fx.digest)
			}
		}
	})

	t.Run("rejects_bad_executable_magic_even_when_hashes_match", func(t *testing.T) {
		for _, tc := range []struct {
			platformID string
			filename   string
			badBytes   []byte
		}{
			{"linux-x86_64", "noone-native-helper-linux-x86_64", []byte("MZnot-an-elf")},
			{"darwin-arm64", "noone-native-helper-darwin-arm64", []byte("\x7fELFnot-macho")},
			{"windows-x86", "noone-native-helper-windows-x86.exe", []byte("\x7fELFnot-pe")},
		} {
			fx := buildHelperFixture(t, tc.platformID, tc.filename, tc.badBytes)
			_, err := assets.VerifyNativeHelperArtifact(assets.NativeHelperVerifyInput{
				PlatformID:  fx.platformID,
				Filename:    fx.filename,
				Binary:      fx.binary,
				SumsRaw:     fx.sumsRaw,
				ManifestRaw: fx.manifestRaw,
			})
			if err == nil || !strings.Contains(err.Error(), "magic") {
				t.Fatalf("%s expected magic rejection, got %v", tc.platformID, err)
			}
		}
	})

	t.Run("rejects_manifest_and_checksum_inconsistencies", func(t *testing.T) {
		base := buildHelperFixture(t, "linux-x86_64", "noone-native-helper-linux-x86_64", []byte("\x7fELF\x02\x01\x01\x00consistent"))

		// 1. Missing filename in SHA256SUMS
		if _, err := assets.VerifyNativeHelperArtifact(assets.NativeHelperVerifyInput{
			PlatformID:  base.platformID,
			Filename:    base.filename,
			Binary:      base.binary,
			SumsRaw:     []byte(strings.Repeat("a", 64) + "  other-helper\n"),
			ManifestRaw: base.manifestRaw,
		}); err == nil {
			t.Fatal("expected rejection when filename missing from SHA256SUMS")
		}

		// 2. Unsupported schema_version
		badSchema, _ := json.Marshal(map[string]any{"schema_version": 2, "helpers": []any{}})
		if _, err := assets.VerifyNativeHelperArtifact(assets.NativeHelperVerifyInput{
			PlatformID:  base.platformID,
			Filename:    base.filename,
			Binary:      base.binary,
			SumsRaw:     base.sumsRaw,
			ManifestRaw: badSchema,
		}); err == nil || !strings.Contains(err.Error(), "schema_version") {
			t.Fatalf("expected schema_version error, got %v", err)
		}

		// 3. Missing platform_id in manifest.json
		if _, err := assets.VerifyNativeHelperArtifact(assets.NativeHelperVerifyInput{
			PlatformID:  "linux-aarch64",
			Filename:    base.filename,
			Binary:      base.binary,
			SumsRaw:     base.sumsRaw,
			ManifestRaw: base.manifestRaw,
		}); err == nil || !strings.Contains(err.Error(), "missing") {
			t.Fatalf("expected missing platform_id error, got %v", err)
		}

		// 4. Manifest filename mismatch
		badFilenameManifest, _ := json.Marshal(map[string]any{
			"schema_version": 1,
			"helpers": []map[string]any{{
				"platform_id": base.platformID,
				"filename":    "wrong-name",
				"size":        len(base.binary),
				"sha256":      base.digest,
			}},
		})
		if _, err := assets.VerifyNativeHelperArtifact(assets.NativeHelperVerifyInput{
			PlatformID:  base.platformID,
			Filename:    base.filename,
			Binary:      base.binary,
			SumsRaw:     base.sumsRaw,
			ManifestRaw: badFilenameManifest,
		}); err == nil || !strings.Contains(err.Error(), "filename") {
			t.Fatalf("expected filename mismatch error, got %v", err)
		}

		// 5. Manifest size mismatch
		badSizeManifest, _ := json.Marshal(map[string]any{
			"schema_version": 1,
			"helpers": []map[string]any{{
				"platform_id": base.platformID,
				"filename":    base.filename,
				"size":        len(base.binary) + 8,
				"sha256":      base.digest,
			}},
		})
		if _, err := assets.VerifyNativeHelperArtifact(assets.NativeHelperVerifyInput{
			PlatformID:  base.platformID,
			Filename:    base.filename,
			Binary:      base.binary,
			SumsRaw:     base.sumsRaw,
			ManifestRaw: badSizeManifest,
		}); err == nil || !strings.Contains(err.Error(), "size") {
			t.Fatalf("expected size mismatch error, got %v", err)
		}

		// 6. Manifest sha256 disagrees with SHA256SUMS
		badDigestManifest, _ := json.Marshal(map[string]any{
			"schema_version": 1,
			"helpers": []map[string]any{{
				"platform_id": base.platformID,
				"filename":    base.filename,
				"size":        len(base.binary),
				"sha256":      strings.Repeat("f", 64),
			}},
		})
		if _, err := assets.VerifyNativeHelperArtifact(assets.NativeHelperVerifyInput{
			PlatformID:  base.platformID,
			Filename:    base.filename,
			Binary:      base.binary,
			SumsRaw:     base.sumsRaw,
			ManifestRaw: badDigestManifest,
		}); err == nil || !strings.Contains(err.Error(), "disagrees") {
			t.Fatalf("expected manifest/sums digest disagreement error, got %v", err)
		}

		// 7. Binary bytes tampered relative to matching manifest & sums
		tamperedBin := append([]byte(nil), base.binary...)
		tamperedBin[len(tamperedBin)-1] ^= 0x01
		if _, err := assets.VerifyNativeHelperArtifact(assets.NativeHelperVerifyInput{
			PlatformID:  base.platformID,
			Filename:    base.filename,
			Binary:      tamperedBin,
			SumsRaw:     base.sumsRaw,
			ManifestRaw: base.manifestRaw,
		}); err == nil || !strings.Contains(err.Error(), "sha256 mismatch") {
			t.Fatalf("expected binary sha256 mismatch error, got %v", err)
		}
	})
}

func TestVerifyNativeHelperArtifactRealEd25519Signatures(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("GenerateKey: %v", err)
	}
	pubB64 := base64.StdEncoding.EncodeToString(pub)
	t.Setenv("NOONE_UPDATE_PUBLIC_KEY", pubB64)

	fx := buildHelperFixture(t, "darwin-arm64", "noone-native-helper-darwin-arm64", []byte("\xcf\xfa\xed\xfe\x0c\x00\x00\x01signed-macho"))
	msg := update.SignedSumsMessage(assets.NativeHelperSignatureVersion, string(fx.sumsRaw))
	sig := ed25519.Sign(priv, msg)
	sigRaw := []byte(base64.StdEncoding.EncodeToString(sig) + "\n")

	// 1. Missing signature when RequireSigned=true is rejected.
	if _, err := assets.VerifyNativeHelperArtifact(assets.NativeHelperVerifyInput{
		PlatformID:    fx.platformID,
		Filename:      fx.filename,
		Binary:        fx.binary,
		SumsRaw:       fx.sumsRaw,
		ManifestRaw:   fx.manifestRaw,
		HasSig:        false,
		RequireSigned: true,
		PublicKeyB64:  update.EffectivePublicKey(),
	}); err == nil || !strings.Contains(err.Error(), "NOONE_REQUIRE_SIGNED_HELPER=1") {
		t.Fatalf("expected missing signature error, got %v", err)
	}

	// 2. Valid Ed25519 signature passes both with RequireSigned=true and RequireSigned=false.
	for _, reqSigned := range []bool{false, true} {
		got, err := assets.VerifyNativeHelperArtifact(assets.NativeHelperVerifyInput{
			PlatformID:    fx.platformID,
			Filename:      fx.filename,
			Binary:        fx.binary,
			SumsRaw:       fx.sumsRaw,
			ManifestRaw:   fx.manifestRaw,
			SigRaw:        sigRaw,
			HasSig:        true,
			RequireSigned: reqSigned,
			PublicKeyB64:  update.EffectivePublicKey(),
		})
		if err != nil {
			t.Fatalf("valid Ed25519 signature rejected (requireSigned=%v): %v", reqSigned, err)
		}
		if got != fx.digest {
			t.Fatalf("digest = %s, want %s", got, fx.digest)
		}
	}

	// 3. Tampered signature bytes are rejected even when RequireSigned=false (because HasSig=true).
	badSigBytes := append([]byte(nil), sig...)
	badSigBytes[0] ^= 0x80
	badSigRaw := []byte(base64.StdEncoding.EncodeToString(badSigBytes) + "\n")
	if _, err := assets.VerifyNativeHelperArtifact(assets.NativeHelperVerifyInput{
		PlatformID:    fx.platformID,
		Filename:      fx.filename,
		Binary:        fx.binary,
		SumsRaw:       fx.sumsRaw,
		ManifestRaw:   fx.manifestRaw,
		SigRaw:        badSigRaw,
		HasSig:        true,
		RequireSigned: false,
		PublicKeyB64:  update.EffectivePublicKey(),
	}); !errors.Is(err, update.ErrSignatureVerification) {
		t.Fatalf("expected ErrSignatureVerification on tampered signature, got %v", err)
	}

	// 4. Tampered SHA256SUMS digest after signing is rejected by Ed25519 verification.
	fxTampered := buildHelperFixture(t, "darwin-arm64", "noone-native-helper-darwin-arm64", []byte("\xcf\xfa\xed\xfe\x0c\x00\x00\x01evil-macho"))
	if _, err := assets.VerifyNativeHelperArtifact(assets.NativeHelperVerifyInput{
		PlatformID:    fxTampered.platformID,
		Filename:      fxTampered.filename,
		Binary:        fxTampered.binary,
		SumsRaw:       fxTampered.sumsRaw,
		ManifestRaw:   fxTampered.manifestRaw,
		SigRaw:        sigRaw,
		HasSig:        true,
		RequireSigned: true,
		PublicKeyB64:  update.EffectivePublicKey(),
	}); !errors.Is(err, update.ErrSignatureVerification) {
		t.Fatalf("expected ErrSignatureVerification on tampered SHA256SUMS, got %v", err)
	}

	// 5. Signature created for a different version domain (e.g. release v1.0.0) is rejected.
	wrongDomainSig := ed25519.Sign(priv, update.SignedSumsMessage("1.0.0", string(fx.sumsRaw)))
	if _, err := assets.VerifyNativeHelperArtifact(assets.NativeHelperVerifyInput{
		PlatformID:    fx.platformID,
		Filename:      fx.filename,
		Binary:        fx.binary,
		SumsRaw:       fx.sumsRaw,
		ManifestRaw:   fx.manifestRaw,
		SigRaw:        []byte(base64.StdEncoding.EncodeToString(wrongDomainSig)),
		HasSig:        true,
		RequireSigned: true,
		PublicKeyB64:  update.EffectivePublicKey(),
	}); !errors.Is(err, update.ErrSignatureVerification) {
		t.Fatalf("expected ErrSignatureVerification on wrong version domain signature, got %v", err)
	}

	// 6. Wrong Ed25519 public key rejects valid signature.
	otherPub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("GenerateKey(other): %v", err)
	}
	t.Setenv("NOONE_UPDATE_PUBLIC_KEY", base64.StdEncoding.EncodeToString(otherPub))
	if _, err := assets.VerifyNativeHelperArtifact(assets.NativeHelperVerifyInput{
		PlatformID:    fx.platformID,
		Filename:      fx.filename,
		Binary:        fx.binary,
		SumsRaw:       fx.sumsRaw,
		ManifestRaw:   fx.manifestRaw,
		SigRaw:        sigRaw,
		HasSig:        true,
		RequireSigned: true,
		PublicKeyB64:  update.EffectivePublicKey(),
	}); !errors.Is(err, update.ErrSignatureVerification) {
		t.Fatalf("expected ErrSignatureVerification with wrong public key, got %v", err)
	}
}

func TestSelectAndValidateDotNetNativeHelperPlugin(t *testing.T) {
	cases := []struct {
		name        string
		target      assets.TargetProfile
		wantPath    string
		wantVariant string
	}{
		{
			name:        "net35_framework_windows",
			target:      assets.BuildTargetProfile("dotnet", "Windows 4.0.30319.42000", `\`, "4.0.30319.42000", "appdomain_mem"),
			wantPath:    assets.DotNetNativeHelperDistPath,
			wantVariant: "net35-universal",
		},
		{
			name:        "mono_linux",
			target:      assets.BuildTargetProfile("dotnet", "Linux 6.8.0", "/", "Mono 6.14.1", "appdomain_mem"),
			wantPath:    assets.DotNetNativeHelperDistPath,
			wantVariant: "net35-universal",
		},
		{
			name:        "net6_core_falls_back_to_net35",
			target:      assets.BuildTargetProfile("dotnet", "Linux 6.8.0", "/", "6.0.32", "collectible_alc"),
			wantPath:    assets.DotNetNativeHelperDistPath,
			wantVariant: "net35-universal",
		},
		{
			name:        "net8_core_selects_net8",
			target:      assets.BuildTargetProfile("dotnet", "Darwin 24.0.0", "/", "8.0.10", "collectible_alc"),
			wantPath:    assets.DotNetNativeHelperModernDistPath,
			wantVariant: "net8-universal",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gotPath, gotVariant := assets.SelectDotNetNativeHelperVariant(tc.target)
			if gotPath != tc.wantPath || gotVariant != tc.wantVariant {
				t.Fatalf("SelectDotNetNativeHelperVariant = (%q, %q), want (%q, %q)", gotPath, gotVariant, tc.wantPath, tc.wantVariant)
			}
			payload, variant, err := assets.ResolveDotNetNativeHelperPlugin(tc.target)
			if err != nil {
				if errors.Is(err, fs.ErrNotExist) {
					return
				}
				t.Fatalf("ResolveDotNetNativeHelperPlugin: %v", err)
			}
			if variant != tc.wantVariant {
				t.Fatalf("variant = %q, want %q", variant, tc.wantVariant)
			}
			if len(payload) < 2 || string(payload[:2]) != "MZ" || len(payload) > assets.JavaCodeExecMaxClassBytes {
				t.Fatalf("unexpected resolved payload len=%d", len(payload))
			}
		})
	}

	if _, err := assets.ValidateDotNetNativeHelperPayload("test.dll", []byte("ELF")); err == nil {
		t.Fatal("expected non-MZ payload rejection")
	}
	oversized := make([]byte, assets.JavaCodeExecMaxClassBytes+1)
	oversized[0], oversized[1] = 'M', 'Z'
	if _, err := assets.ValidateDotNetNativeHelperPayload("test.dll", oversized); err == nil {
		t.Fatal("expected oversized payload rejection")
	}
	valid, err := assets.ValidateDotNetNativeHelperPayload("test.dll", []byte("MZ\x90\x00"))
	if err != nil || len(valid) != 4 {
		t.Fatalf("ValidateDotNetNativeHelperPayload valid failed: %v", err)
	}
}
