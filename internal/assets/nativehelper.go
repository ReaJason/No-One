package assets

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"

	"noone/internal/update"
)

const (
	PluginIDDotNetNativeLoader = "dotnet.native_loader"
	PluginIDDotNetNativeHelper = "dotnet.native_loader.helper"

	DotNetNativeHelperDistPath       = "dist/codeexec/DotNetNativeHelperPlugin.dll"
	DotNetNativeHelperModernDistPath = "dist/codeexec/DotNetNativeHelperPlugin_net8.dll"

	NativeHelperSumsDistPath     = "dist/native_helper/SHA256SUMS"
	NativeHelperManifestDistPath = "dist/native_helper/manifest.json"
	NativeHelperSigDistPath      = "dist/native_helper/SHA256SUMS.sig"
	NativeHelperSignatureVersion = "native-helper-v1"
)

type nativeHelperManifest struct {
	SchemaVersion int                         `json:"schema_version"`
	Helpers       []nativeHelperManifestEntry `json:"helpers"`
}

type nativeHelperManifestEntry struct {
	PlatformID string `json:"platform_id"`
	OS         string `json:"os"`
	Arch       string `json:"arch"`
	Bits       int    `json:"bits"`
	Filename   string `json:"filename"`
	Size       int    `json:"size"`
	SHA256     string `json:"sha256"`
}

type NativeHelperVerifyInput struct {
	PlatformID    string
	Filename      string
	Binary        []byte
	SumsRaw       []byte
	ManifestRaw   []byte
	SigRaw        []byte
	HasSig        bool
	RequireSigned bool
	PublicKeyB64  string
}

func SelectDotNetNativeHelperVariant(target TargetProfile) (distPath, variantID string) {
	if target.IsDotNetCore && target.MajorVersion >= 8 {
		return DotNetNativeHelperModernDistPath, "net8-universal"
	}
	return DotNetNativeHelperDistPath, "net35-universal"
}

func ValidateDotNetNativeHelperPayload(distPath string, payload []byte) ([]byte, error) {
	if len(payload) < 2 || payload[0] != 'M' || payload[1] != 'Z' {
		return nil, fmt.Errorf("embedded dotnet native helper plugin %s is not a valid PE assembly", distPath)
	}
	if len(payload) > JavaCodeExecMaxClassBytes {
		return nil, fmt.Errorf("embedded dotnet native helper plugin %s is %d bytes, exceeds %d bytes", distPath, len(payload), JavaCodeExecMaxClassBytes)
	}
	return append([]byte(nil), payload...), nil
}

func ResolveDotNetNativeHelperPlugin(target TargetProfile) ([]byte, string, error) {
	distPath, variantID := SelectDotNetNativeHelperVariant(target)
	payload, err := readCached(distPath)
	if err != nil {
		return nil, "", fmt.Errorf("read embedded dotnet native helper plugin %s: %w", distPath, err)
	}
	validated, err := ValidateDotNetNativeHelperPayload(distPath, payload)
	if err != nil {
		return nil, "", err
	}
	return validated, variantID, nil
}

func normalizeTargetOSArch(osName, osArch string) (normOS, normArch string) {
	osLower := strings.ToLower(strings.TrimSpace(osName))
	switch {
	case strings.Contains(osLower, "mac"), strings.Contains(osLower, "darwin"), strings.Contains(osLower, "os x"):
		normOS = "darwin"
	case strings.Contains(osLower, "win"):
		normOS = "windows"
	case strings.Contains(osLower, "linux"):
		normOS = "linux"
	default:
		normOS = osLower
	}
	archLower := strings.ToLower(strings.TrimSpace(osArch))
	switch archLower {
	case "amd64", "x86_64", "x64":
		normArch = "x86_64"
	case "aarch64", "arm64":
		normArch = "aarch64"
	case "386", "x86", "i386", "i486", "i586", "i686":
		normArch = "x86"
	default:
		normArch = archLower
	}
	return normOS, normArch
}

func HasEmbeddedNativeHelperSignature() bool {
	_, err := distFS.ReadFile(NativeHelperSigDistPath)
	return err == nil
}

func verifyNativeHelperMagic(platformID string, raw []byte) error {
	switch {
	case strings.HasPrefix(platformID, "linux-"):
		if len(raw) < 4 || raw[0] != 0x7f || raw[1] != 'E' || raw[2] != 'L' || raw[3] != 'F' {
			return fmt.Errorf("native helper %s does not start with ELF magic", platformID)
		}
		return nil
	case strings.HasPrefix(platformID, "darwin-"):
		if len(raw) < 4 {
			return fmt.Errorf("native helper %s is truncated (%d bytes)", platformID, len(raw))
		}
		le := binary.LittleEndian.Uint32(raw[0:4])
		be := binary.BigEndian.Uint32(raw[0:4])
		if le != 0xfeedfacf && be != 0xfeedfacf {
			return fmt.Errorf("native helper %s does not start with Mach-O 64 magic", platformID)
		}
		return nil
	case strings.HasPrefix(platformID, "windows-"):
		if len(raw) < 2 || raw[0] != 'M' || raw[1] != 'Z' {
			return fmt.Errorf("native helper %s does not start with PE MZ magic", platformID)
		}
		return nil
	default:
		return fmt.Errorf("unsupported native helper platform_id %q", platformID)
	}
}

func VerifyNativeHelperArtifact(in NativeHelperVerifyInput) (string, error) {
	sumsMap, err := update.ParseChecksums(string(in.SumsRaw))
	if err != nil {
		return "", fmt.Errorf("parse native helper checksums: %w", err)
	}
	if in.RequireSigned && !in.HasSig {
		return "", fmt.Errorf("native helper signature %s required by NOONE_REQUIRE_SIGNED_HELPER=1, but missing", NativeHelperSigDistPath)
	}
	if in.HasSig {
		signedSums, err := update.VerifySignedChecksums(NativeHelperSignatureVersion, string(in.SumsRaw), string(in.SigRaw), in.PublicKeyB64)
		if err != nil {
			return "", fmt.Errorf("verify native helper signature: %w", err)
		}
		signedDigest, ok := signedSums[in.Filename]
		if !ok {
			return "", fmt.Errorf("signed native helper checksums missing %s", in.Filename)
		}
		sumsMap = signedSums
		_ = signedDigest
	}

	expected, ok := sumsMap[in.Filename]
	if !ok || len(expected) != 64 {
		return "", fmt.Errorf("native helper %s missing from %s", in.Filename, NativeHelperSumsDistPath)
	}

	var manifest nativeHelperManifest
	if err := json.Unmarshal(in.ManifestRaw, &manifest); err != nil {
		return "", fmt.Errorf("parse native helper manifest %s: %w", NativeHelperManifestDistPath, err)
	}
	if manifest.SchemaVersion != 1 {
		return "", fmt.Errorf("unsupported native helper manifest schema_version %d", manifest.SchemaVersion)
	}

	var matched *nativeHelperManifestEntry
	for i := range manifest.Helpers {
		entry := &manifest.Helpers[i]
		if entry.PlatformID != in.PlatformID {
			continue
		}
		if matched != nil {
			return "", fmt.Errorf("duplicate native helper manifest entry for platform_id %q", in.PlatformID)
		}
		matched = entry
	}
	if matched == nil {
		return "", fmt.Errorf("native helper platform_id %q missing from %s", in.PlatformID, NativeHelperManifestDistPath)
	}
	if matched.Filename != in.Filename {
		return "", fmt.Errorf("native helper %s manifest filename = %q, want %q", in.PlatformID, matched.Filename, in.Filename)
	}
	if matched.Size <= 0 || len(in.Binary) != matched.Size {
		return "", fmt.Errorf("native helper %s size = %d, manifest wants %d", in.Filename, len(in.Binary), matched.Size)
	}
	manifestDigest := strings.ToLower(strings.TrimSpace(matched.SHA256))
	if manifestDigest != expected {
		return "", fmt.Errorf("native helper %s manifest sha256 %s disagrees with SHA256SUMS %s", in.Filename, manifestDigest, expected)
	}

	if err := verifyNativeHelperMagic(in.PlatformID, in.Binary); err != nil {
		return "", err
	}

	sum := sha256.Sum256(in.Binary)
	actual := hex.EncodeToString(sum[:])
	if actual != expected {
		return "", fmt.Errorf("native helper %s sha256 mismatch: got %s want %s", in.Filename, actual, expected)
	}
	return actual, nil
}

func ResolveNativeHelperBinary(osName, osArch, peArch string) (binBytes []byte, platformID, sha256Hex string, err error) {
	normOS, normArch := normalizeTargetOSArch(osName, osArch)
	if normOS == "windows" && strings.TrimSpace(peArch) != "" {
		_, peNorm := normalizeTargetOSArch(osName, peArch)
		if peNorm == "x86" || peNorm == "x86_64" {
			normArch = peNorm
		}
	}
	var filename string
	switch normOS + "/" + normArch {
	case "linux/x86_64":
		platformID = "linux-x86_64"
		filename = "noone-native-helper-linux-x86_64"
	case "linux/aarch64":
		platformID = "linux-aarch64"
		filename = "noone-native-helper-linux-aarch64"
	case "darwin/aarch64":
		platformID = "darwin-arm64"
		filename = "noone-native-helper-darwin-arm64"
	case "darwin/x86_64":
		platformID = "darwin-x86_64"
		filename = "noone-native-helper-darwin-x86_64"
	case "windows/x86_64":
		platformID = "windows-x86_64"
		filename = "noone-native-helper-windows-x86_64.exe"
	case "windows/x86":
		platformID = "windows-x86"
		filename = "noone-native-helper-windows-x86.exe"
	default:
		return nil, "", "", fmt.Errorf("no isolated native helper available for %s/%s", osName, osArch)
	}

	sumsRaw, err := readCached(NativeHelperSumsDistPath)
	if err != nil {
		return nil, "", "", fmt.Errorf("read native helper checksum manifest %s: %w", NativeHelperSumsDistPath, err)
	}
	manifestRaw, err := readCached(NativeHelperManifestDistPath)
	if err != nil {
		return nil, "", "", fmt.Errorf("read native helper metadata manifest %s: %w", NativeHelperManifestDistPath, err)
	}
	distPath := "dist/native_helper/" + filename
	raw, err := readCached(distPath)
	if err != nil {
		return nil, "", "", fmt.Errorf("read embedded native helper %s: %w", distPath, err)
	}

	sigRaw, sigErr := distFS.ReadFile(NativeHelperSigDistPath)
	hasSig := sigErr == nil
	if sigErr != nil && !errors.Is(sigErr, fs.ErrNotExist) {
		return nil, "", "", fmt.Errorf("read native helper signature %s: %w", NativeHelperSigDistPath, sigErr)
	}
	requireSigned := strings.TrimSpace(os.Getenv("NOONE_REQUIRE_SIGNED_HELPER")) == "1"

	actual, err := VerifyNativeHelperArtifact(NativeHelperVerifyInput{
		PlatformID:    platformID,
		Filename:      filename,
		Binary:        raw,
		SumsRaw:       sumsRaw,
		ManifestRaw:   manifestRaw,
		SigRaw:        sigRaw,
		HasSig:        hasSig,
		RequireSigned: requireSigned,
		PublicKeyB64:  update.EffectivePublicKey(),
	})
	if err != nil {
		return nil, "", "", err
	}
	return append([]byte(nil), raw...), platformID, actual, nil
}
