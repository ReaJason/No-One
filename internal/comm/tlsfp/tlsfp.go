package tlsfp

import (
	"crypto/rand"
	"fmt"
	"math/big"
	"strings"

	utls "github.com/refraction-networking/utls"
)

const (
	PresetInherit       = ""
	PresetRandomBrowser = "random"
	PresetChrome        = "chrome"
	PresetChrome120     = "chrome_120"
	PresetEdge          = "edge"
	PresetFirefox       = "firefox"
	PresetSafari        = "safari"
	PresetIOS           = "ios"
	PresetAndroid       = "android"
	PresetRandomizedTLS = "randomized"
	PresetCustomJA3     = "custom"
)

// PresetDescriptor describes a supported browser TLS / JA3 fingerprint mode.
type PresetDescriptor struct {
	ID       string `json:"id"`
	Label    string `json:"label"`
	UAFamily string `json:"ua_family"`
}

var presetDescriptors = []PresetDescriptor{
	{ID: PresetRandomBrowser, Label: "Random Browser (uTLS)", UAFamily: "random"},
	{ID: PresetChrome, Label: "Chrome 133", UAFamily: "chrome"},
	{ID: PresetChrome120, Label: "Chrome 120", UAFamily: "chrome"},
	{ID: PresetEdge, Label: "Microsoft Edge", UAFamily: "edge"},
	{ID: PresetFirefox, Label: "Mozilla Firefox 120", UAFamily: "firefox"},
	{ID: PresetSafari, Label: "Apple Safari 16", UAFamily: "safari"},
	{ID: PresetIOS, Label: "iOS Safari 14", UAFamily: "ios"},
	{ID: PresetAndroid, Label: "Android 11 OkHttp", UAFamily: "android"},
	{ID: PresetRandomizedTLS, Label: "Randomized TLS Extensions", UAFamily: "random"},
	{ID: PresetCustomJA3, Label: "Custom JA3", UAFamily: "random"},
}

var randomBrowserPool = []string{
	PresetChrome,
	PresetEdge,
	PresetFirefox,
	PresetSafari,
}

func SupportedPresets() []PresetDescriptor {
	out := make([]PresetDescriptor, len(presetDescriptors))
	copy(out, presetDescriptors)
	return out
}

func normalizePresetToken(raw string) string {
	v := strings.ToLower(strings.TrimSpace(raw))
	switch v {
	case "", "auto", "inherit":
		return PresetInherit
	case "chrome_133", "chrome133":
		return PresetChrome
	case "chrome120":
		return PresetChrome120
	case "ff", "firefox_120":
		return PresetFirefox
	case "safari_16", "safari16":
		return PresetSafari
	case "edge_85", "edge85":
		return PresetEdge
	case "ja3", "custom_ja3":
		return PresetCustomJA3
	default:
		return v
	}
}

func isKnownPreset(norm string) bool {
	for _, p := range presetDescriptors {
		if p.ID == norm {
			return true
		}
	}
	return false
}

// ResolveEffectiveConfig merges site-level and profile-level TLS fingerprint / JA3 settings.
// If neither specifies a fingerprint or JA3 string, it defaults to PresetRandomBrowser (never Go stdlib TLS).
func ResolveEffectiveConfig(siteFP, siteJA3, profileFP, profileJA3 string) (preset, ja3 string) {
	sfp := normalizePresetToken(siteFP)
	sja3 := strings.TrimSpace(siteJA3)
	if sfp == PresetInherit && sja3 != "" {
		sfp = PresetCustomJA3
	}
	if sfp != PresetInherit {
		if sfp == PresetCustomJA3 {
			return PresetCustomJA3, sja3
		}
		return sfp, ""
	}

	pfp := normalizePresetToken(profileFP)
	pja3 := strings.TrimSpace(profileJA3)
	if pfp == PresetInherit && pja3 != "" {
		pfp = PresetCustomJA3
	}
	if pfp != PresetInherit {
		if pfp == PresetCustomJA3 {
			return PresetCustomJA3, pja3
		}
		return pfp, ""
	}

	return PresetRandomBrowser, ""
}

// ValidateConfig validates and normalizes a TLS fingerprint preset and optional JA3 string.
// It returns the normalized preset, canonical JA3 string (only when preset == custom), and
// the computed JA3 MD5 hex digest (only when preset == custom).
func ValidateConfig(fp, ja3 string) (normFP, normJA3, ja3Hash string, err error) {
	normFP = normalizePresetToken(fp)
	rawJA3 := strings.TrimSpace(ja3)

	if normFP == PresetInherit {
		if rawJA3 == "" {
			return PresetInherit, "", "", nil
		}
		normFP = PresetCustomJA3
	}

	if !isKnownPreset(normFP) {
		return "", "", "", fmt.Errorf("unsupported tls_fingerprint %q", strings.TrimSpace(fp))
	}

	if normFP != PresetCustomJA3 {
		return normFP, "", "", nil
	}

	if rawJA3 == "" {
		return "", "", "", fmt.Errorf("tls_ja3 is required when tls_fingerprint is %q", PresetCustomJA3)
	}
	parsed, err := ParseJA3(rawJA3)
	if err != nil {
		return "", "", "", err
	}
	return PresetCustomJA3, parsed.Canonical, parsed.MD5Hex, nil
}

// PickRandomBrowserPreset picks one mainstream desktop browser preset uniformly using crypto/rand.
func PickRandomBrowserPreset() string {
	idx := 0
	if n, err := rand.Int(rand.Reader, big.NewInt(int64(len(randomBrowserPool)))); err == nil {
		idx = int(n.Int64())
	}
	return randomBrowserPool[idx]
}

// UAFamilyForPreset returns the matching browser User-Agent family for a resolved preset.
func UAFamilyForPreset(preset string) string {
	switch normalizePresetToken(preset) {
	case PresetChrome, PresetChrome120:
		return "chrome"
	case PresetEdge:
		return "edge"
	case PresetFirefox:
		return "firefox"
	case PresetSafari:
		return "safari"
	case PresetIOS:
		return "ios"
	case PresetAndroid:
		return "android"
	default:
		return "random"
	}
}

// UAFamilyForConfig returns a concrete browser User-Agent family synchronized with the resolved preset or JA3 template.
func UAFamilyForConfig(preset string, parsedJA3 *ParsedJA3) string {
	if normalizePresetToken(preset) == PresetCustomJA3 && parsedJA3 != nil {
		if fam := uaFamilyForCanonicalJA3(parsedJA3.Canonical, parsedJA3.MD5Hex); fam != "" {
			return fam
		}
	}
	fam := UAFamilyForPreset(preset)
	if fam == "random" {
		return UAFamilyForPreset(PickRandomBrowserPreset())
	}
	return fam
}

func clientHelloIDForPreset(preset string) (utls.ClientHelloID, bool) {
	switch preset {
	case PresetChrome:
		return utls.HelloChrome_133, true
	case PresetChrome120:
		return utls.HelloChrome_120, true
	case PresetEdge:
		return utls.HelloEdge_85, true
	case PresetFirefox:
		return utls.HelloFirefox_120, true
	case PresetSafari:
		return utls.HelloSafari_16_0, true
	case PresetIOS:
		return utls.HelloIOS_14, true
	case PresetAndroid:
		return utls.HelloAndroid_11_OkHttp, true
	default:
		return utls.ClientHelloID{}, false
	}
}
