package tlsfp

import (
	"crypto/md5"
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"
	"strings"

	utls "github.com/refraction-networking/utls"
)

// JA3Template is a built-in mainstream browser 5-field JA3 definition.
type JA3Template struct {
	ID       string `json:"id"`
	Label    string `json:"label"`
	JA3      string `json:"ja3"`
	MD5Hash  string `json:"md5"`
	UAFamily string `json:"ua_family,omitempty"`
}

var builtinJA3Templates = []JA3Template{
	{
		ID:       "chrome_133",
		Label:    "Chrome 133",
		JA3:      "771,4865-4866-4867-49195-49199-49196-49200-52393-52392-49171-49172-156-157-47-53,0-23-65281-10-11-35-16-5-13-18-51-45-43-27-17613,4588-29-23-24,0",
		UAFamily: "chrome",
	},
	{
		ID:       "firefox_133",
		Label:    "Firefox 133",
		JA3:      "771,4865-4867-4866-49195-49199-52393-52392-49196-49200-49162-49161-49171-49172-156-157-47-53,0-23-65281-10-11-35-16-5-34-51-43-13-45-28,29-23-24-25,0",
		UAFamily: "firefox",
	},
	{
		ID:       "safari_18",
		Label:    "Safari 18",
		JA3:      "771,4865-4866-4867-49196-49195-52393-49200-49199-52392-49162-49161-49172-49171-157-156-53-47,0-23-65281-10-11-16-5-13-18-51-45-43-27,29-23-24-25,0",
		UAFamily: "safari",
	},
	{
		ID:       "edge_131",
		Label:    "Edge 131",
		JA3:      "771,4865-4866-4867-49195-49199-49196-49200-52393-52392-49171-49172-156-157-47-53,0-23-65281-10-11-35-16-5-13-18-51-45-43-27-17513,29-23-24,0",
		UAFamily: "edge",
	},
	{
		ID:       "okhttp_android",
		Label:    "Android OkHttp",
		JA3:      "771,4865-4866-4867-49195-49196-52393-49199-49200-52392-49171-49172-156-157-47-53,0-23-65281-10-11-35-16-5-13-51-45-43,29-23-24,0",
		UAFamily: "android",
	},
}

func init() {
	for i := range builtinJA3Templates {
		sum := md5.Sum([]byte(builtinJA3Templates[i].JA3))
		builtinJA3Templates[i].MD5Hash = hex.EncodeToString(sum[:])
	}
}

func BuiltinJA3Templates() []JA3Template {
	out := make([]JA3Template, len(builtinJA3Templates))
	copy(out, builtinJA3Templates)
	return out
}

// ParsedJA3 holds a parsed 5-field JA3 fingerprint specification.
type ParsedJA3 struct {
	Raw          string
	Canonical    string
	MD5Hex       string
	TLSVersion   uint16
	Ciphers      []uint16
	Extensions   []uint16
	Curves       []uint16
	PointFormats []uint8
}

// IsGREASEUint16 reports whether v is a TLS GREASE value (RFC 8701).
func IsGREASEUint16(v uint16) bool {
	return (v&0x0f0f) == 0x0a0a && (v>>8) == (v&0xff)
}

func is32Hex(s string) bool {
	if len(s) != 32 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		isDigit := c >= '0' && c <= '9'
		isLowerHex := c >= 'a' && c <= 'f'
		isUpperHex := c >= 'A' && c <= 'F'
		if !isDigit && !isLowerHex && !isUpperHex {
			return false
		}
	}
	return true
}

func uaFamilyForCanonicalJA3(canonical, md5Hex string) string {
	for _, tpl := range builtinJA3Templates {
		if tpl.JA3 == canonical || strings.EqualFold(tpl.MD5Hash, md5Hex) {
			if tpl.UAFamily != "" {
				return tpl.UAFamily
			}
		}
	}
	return ""
}

// ParseJA3 parses a 5-field JA3 full string:
// TLSVersion,Ciphers,Extensions,EllipticCurves,EllipticCurvePointFormats.
// If a known built-in 32-char MD5 hash is passed, it is expanded to its full JA3 string.
func ParseJA3(raw string) (*ParsedJA3, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil, errors.New("ja3 string cannot be empty")
	}
	if !strings.Contains(trimmed, ",") && is32Hex(trimmed) {
		lower := strings.ToLower(trimmed)
		for _, tpl := range builtinJA3Templates {
			if tpl.MD5Hash == lower {
				trimmed = tpl.JA3
				break
			}
		}
		if !strings.Contains(trimmed, ",") {
			return nil, errors.New("ja3 md5 hash alone cannot reconstruct a TLS ClientHello; provide the 5-field JA3 full string (TLSVersion,Ciphers,Extensions,EllipticCurves,EllipticCurvePointFormats)")
		}
	}

	parts := strings.Split(trimmed, ",")
	if len(parts) != 5 {
		return nil, fmt.Errorf("invalid JA3 format: expected 5 comma-separated fields, got %d", len(parts))
	}

	ver, err := parseUint16Field(parts[0], "TLS version")
	if err != nil {
		return nil, err
	}
	if ver < 769 || ver > 772 {
		return nil, fmt.Errorf("invalid JA3 TLS version %d (expected 769-772)", ver)
	}

	ciphers, err := parseUint16List(parts[1], "ciphers")
	if err != nil {
		return nil, err
	}
	if len(ciphers) == 0 {
		return nil, errors.New("invalid JA3: at least one cipher suite is required")
	}

	extensions, err := parseUint16List(parts[2], "extensions")
	if err != nil {
		return nil, err
	}
	greaseExtCount := 0
	for _, extID := range extensions {
		if IsGREASEUint16(extID) {
			greaseExtCount++
		}
	}
	if greaseExtCount > 2 {
		return nil, fmt.Errorf("invalid JA3: at most 2 GREASE extensions are supported (got %d)", greaseExtCount)
	}

	curves, err := parseUint16List(parts[3], "elliptic curves")
	if err != nil {
		return nil, err
	}

	pointFormatsRaw, err := parseUint16List(parts[4], "point formats")
	if err != nil {
		return nil, err
	}
	points := make([]uint8, 0, len(pointFormatsRaw))
	for _, pf := range pointFormatsRaw {
		if pf > 255 {
			return nil, fmt.Errorf("invalid JA3 point format %d (expected 0-255)", pf)
		}
		points = append(points, uint8(pf))
	}

	// Build canonical un-GREASEd JA3 string per Salesforce JA3 specification.
	canonical := fmt.Sprintf("%d,%s,%s,%s,%s",
		ver,
		formatFilteredUint16(ciphers),
		formatFilteredUint16(extensions),
		formatFilteredUint16(curves),
		formatUint8List(points),
	)
	sum := md5.Sum([]byte(canonical))

	return &ParsedJA3{
		Raw:          trimmed,
		Canonical:    canonical,
		MD5Hex:       hex.EncodeToString(sum[:]),
		TLSVersion:   ver,
		Ciphers:      ciphers,
		Extensions:   extensions,
		Curves:       curves,
		PointFormats: points,
	}, nil
}

func parseUint16Field(raw, label string) (uint16, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return 0, fmt.Errorf("invalid JA3 %s: empty value", label)
	}
	v, err := strconv.ParseUint(s, 10, 16)
	if err != nil {
		return 0, fmt.Errorf("invalid JA3 %s %q: %w", label, s, err)
	}
	return uint16(v), nil
}

func parseUint16List(raw, label string) ([]uint16, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return nil, nil
	}
	tokens := strings.Split(s, "-")
	out := make([]uint16, 0, len(tokens))
	for _, tok := range tokens {
		v, err := parseUint16Field(tok, label)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, nil
}

func formatFilteredUint16(vals []uint16) string {
	parts := make([]string, 0, len(vals))
	for _, v := range vals {
		if IsGREASEUint16(v) {
			continue
		}
		parts = append(parts, strconv.FormatUint(uint64(v), 10))
	}
	return strings.Join(parts, "-")
}

func formatUint8List(vals []uint8) string {
	parts := make([]string, 0, len(vals))
	for _, v := range vals {
		parts = append(parts, strconv.FormatUint(uint64(v), 10))
	}
	return strings.Join(parts, "-")
}

func defaultSigAlgs() []utls.SignatureScheme {
	return []utls.SignatureScheme{
		utls.ECDSAWithP256AndSHA256,
		utls.PSSWithSHA256,
		utls.PKCS1WithSHA256,
		utls.ECDSAWithP384AndSHA384,
		utls.PSSWithSHA384,
		utls.PKCS1WithSHA384,
		utls.PSSWithSHA512,
		utls.PKCS1WithSHA512,
	}
}

func buildKeyShares(curves []utls.CurveID) []utls.KeyShare {
	var shares []utls.KeyShare
	hasGREASE := false
	hasMLKEM := false
	addedECDHE := 0
	for _, c := range curves {
		if IsGREASEUint16(uint16(c)) || c == utls.CurveID(utls.GREASE_PLACEHOLDER) {
			if !hasGREASE {
				shares = append(shares, utls.KeyShare{Group: utls.CurveID(utls.GREASE_PLACEHOLDER), Data: []byte{0}})
				hasGREASE = true
			}
			continue
		}
		if c == utls.X25519MLKEM768 {
			if !hasMLKEM {
				shares = append(shares, utls.KeyShare{Group: utls.X25519MLKEM768})
				hasMLKEM = true
			}
			continue
		}
		switch c {
		case utls.X25519, utls.CurveP256, utls.CurveP384:
			if addedECDHE < 2 {
				shares = append(shares, utls.KeyShare{Group: c})
				addedECDHE++
			}
		}
	}
	if !hasMLKEM && addedECDHE == 0 {
		shares = append(shares, utls.KeyShare{Group: utls.X25519})
	}
	return shares
}

func supportedVersions(minVer uint16, hasTLS13, includeGREASE bool) []uint16 {
	var versions []uint16
	if includeGREASE {
		versions = append(versions, utls.GREASE_PLACEHOLDER)
	}
	if hasTLS13 {
		versions = append(versions, utls.VersionTLS13)
	}
	versions = append(versions, utls.VersionTLS12)
	if minVer <= utls.VersionTLS11 {
		versions = append(versions, utls.VersionTLS11)
	}
	if minVer <= utls.VersionTLS10 {
		versions = append(versions, utls.VersionTLS10)
	}
	return versions
}

// BuildClientHelloSpec constructs a fresh uTLS ClientHelloSpec from parsed.
// Call this per TLS dial because uTLS ApplyPreset mutates extension structs in place.
func BuildClientHelloSpec(parsed *ParsedJA3, allowH2 bool) (utls.ClientHelloSpec, error) {
	if parsed == nil {
		return utls.ClientHelloSpec{}, errors.New("parsed JA3 specification is required")
	}

	ciphers := make([]uint16, len(parsed.Ciphers))
	hasTLS13 := parsed.TLSVersion >= 772
	for i, c := range parsed.Ciphers {
		if IsGREASEUint16(c) {
			ciphers[i] = utls.GREASE_PLACEHOLDER
			continue
		}
		ciphers[i] = c
		if c == utls.TLS_AES_128_GCM_SHA256 || c == utls.TLS_AES_256_GCM_SHA384 || c == utls.TLS_CHACHA20_POLY1305_SHA256 {
			hasTLS13 = true
		}
	}

	curves := make([]utls.CurveID, 0, len(parsed.Curves))
	curvesHasGREASE := false
	for _, c := range parsed.Curves {
		if IsGREASEUint16(c) {
			curves = append(curves, utls.CurveID(utls.GREASE_PLACEHOLDER))
			curvesHasGREASE = true
			continue
		}
		curves = append(curves, utls.CurveID(c))
	}
	if len(curves) == 0 {
		curves = []utls.CurveID{utls.X25519, utls.CurveP256, utls.CurveP384}
	}

	points := append([]uint8(nil), parsed.PointFormats...)
	if len(points) == 0 {
		points = []uint8{0x00}
	}

	alpn := []string{"http/1.1"}
	if allowH2 {
		alpn = []string{"h2", "http/1.1"}
	}

	exts := make([]utls.TLSExtension, 0, len(parsed.Extensions))
	for _, extID := range parsed.Extensions {
		if IsGREASEUint16(extID) {
			exts = append(exts, &utls.UtlsGREASEExtension{})
			continue
		}
		switch extID {
		case 0:
			exts = append(exts, &utls.SNIExtension{})
		case 5:
			exts = append(exts, &utls.StatusRequestExtension{})
		case 10:
			exts = append(exts, &utls.SupportedCurvesExtension{Curves: append([]utls.CurveID(nil), curves...)})
		case 11:
			exts = append(exts, &utls.SupportedPointsExtension{SupportedPoints: append([]uint8(nil), points...)})
		case 13:
			exts = append(exts, &utls.SignatureAlgorithmsExtension{SupportedSignatureAlgorithms: defaultSigAlgs()})
		case 16:
			exts = append(exts, &utls.ALPNExtension{AlpnProtocols: append([]string(nil), alpn...)})
		case 17:
			exts = append(exts, &utls.StatusRequestV2Extension{})
		case 18:
			exts = append(exts, &utls.SCTExtension{})
		case 21:
			exts = append(exts, &utls.UtlsPaddingExtension{GetPaddingLen: utls.BoringPaddingStyle})
		case 23:
			exts = append(exts, &utls.ExtendedMasterSecretExtension{})
		case 24:
			exts = append(exts, &utls.FakeTokenBindingExtension{})
		case 27:
			exts = append(exts, &utls.UtlsCompressCertExtension{Algorithms: []utls.CertCompressionAlgo{utls.CertCompressionBrotli}})
		case 28:
			exts = append(exts, &utls.FakeRecordSizeLimitExtension{Limit: 0x4001})
		case 34:
			exts = append(exts, &utls.FakeDelegatedCredentialsExtension{
				SupportedSignatureAlgorithms: []utls.SignatureScheme{
					utls.ECDSAWithP256AndSHA256,
					utls.ECDSAWithP384AndSHA384,
					utls.ECDSAWithP521AndSHA512,
					utls.ECDSAWithSHA1,
				},
			})
		case 35:
			exts = append(exts, &utls.SessionTicketExtension{})
		case 41:
			exts = append(exts, &utls.UtlsPreSharedKeyExtension{})
		case 43:
			minSupVer := uint16(utls.VersionTLS12)
			if parsed.TLSVersion < 771 {
				minSupVer = parsed.TLSVersion
			}
			exts = append(exts, &utls.SupportedVersionsExtension{Versions: supportedVersions(minSupVer, hasTLS13, curvesHasGREASE)})
		case 45:
			exts = append(exts, &utls.PSKKeyExchangeModesExtension{Modes: []uint8{utls.PskModeDHE}})
		case 50:
			exts = append(exts, &utls.SignatureAlgorithmsCertExtension{SupportedSignatureAlgorithms: defaultSigAlgs()})
		case 51:
			exts = append(exts, &utls.KeyShareExtension{KeyShares: buildKeyShares(curves)})
		case 13172:
			exts = append(exts, &utls.NPNExtension{})
		case 17513:
			if allowH2 {
				exts = append(exts, &utls.ApplicationSettingsExtension{SupportedProtocols: []string{"h2"}})
			}
		case 17613:
			if allowH2 {
				exts = append(exts, &utls.ApplicationSettingsExtensionNew{SupportedProtocols: []string{"h2"}})
			}
		case 30031:
			exts = append(exts, &utls.FakeChannelIDExtension{OldExtensionID: true})
		case 30032:
			exts = append(exts, &utls.FakeChannelIDExtension{OldExtensionID: false})
		case 65037:
			exts = append(exts, utls.BoringGREASEECH())
		case 65281:
			exts = append(exts, &utls.RenegotiationInfoExtension{Renegotiation: utls.RenegotiateOnceAsClient})
		default:
			exts = append(exts, &utls.GenericExtension{Id: extID, Data: []byte{}})
		}
	}

	minVer := uint16(utls.VersionTLS12)
	if parsed.TLSVersion < 771 {
		minVer = parsed.TLSVersion
	}
	maxVer := uint16(utls.VersionTLS12)
	if hasTLS13 {
		maxVer = utls.VersionTLS13
	}

	return utls.ClientHelloSpec{
		TLSVersMin:         minVer,
		TLSVersMax:         maxVer,
		CipherSuites:       ciphers,
		CompressionMethods: []byte{0x00},
		Extensions:         exts,
	}, nil
}
