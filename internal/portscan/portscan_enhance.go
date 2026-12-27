package portscan

import (
	"cmp"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"noone/internal/comm/ntlv"
)

const (
	DefaultBannerTimeoutMS  = 1200
	MinBannerTimeoutMS      = 100
	MaxBannerTimeoutMS      = 5000
	DefaultBannerMaxBytes   = 2048
	MinBannerMaxBytes       = 64
	MaxBannerMaxBytes       = 8192
	DefaultUDPTimeoutMS     = 1500
	MinUDPTimeoutMS         = 100
	MaxUDPTimeoutMS         = 10000
	DefaultUDPMaxBytes      = 4096
	MinUDPMaxBytes          = 64
	MaxUDPMaxBytes          = 65536
	MaxUDPProbePorts        = 256
	MaxUDPPayloadBytes      = 8192
	DefaultEnhancedBudgetMS = 6000
	MinEnhancedBudgetMS     = 300
	MaxEnhancedBudgetMS     = 15000
)

type BannerCapture struct {
	Port         int    `json:"port"`
	Banner       string `json:"banner"`
	RawHex       string `json:"raw_hex,omitempty"`
	BytesRead    int    `json:"bytes_read"`
	DurationMS   int64  `json:"duration_ms"`
	ErrorCode    string `json:"error_code,omitempty"`
	ErrorMessage string `json:"error_message,omitempty"`
}

type ServiceFingerprint struct {
	Port       int      `json:"port"`
	Service    string   `json:"service"`
	Product    string   `json:"product,omitempty"`
	Version    string   `json:"version,omitempty"`
	Confidence string   `json:"confidence"`
	Evidence   []string `json:"evidence,omitempty"`
}

type UDPProbeResult struct {
	Host           string `json:"host,omitempty"`
	Port           int    `json:"port"`
	Status         string `json:"status"`
	SentHex        string `json:"sent_hex,omitempty"`
	SentBytes      int    `json:"sent_bytes"`
	ResponseHex    string `json:"response_hex,omitempty"`
	ResponseBase64 string `json:"response_base64,omitempty"`
	ResponseText   string `json:"response_text,omitempty"`
	ResponseBytes  int    `json:"response_bytes"`
	Source         string `json:"source,omitempty"`
	Service        string `json:"service,omitempty"`
	DurationMS     int64  `json:"duration_ms"`
	ErrorCode      string `json:"error_code,omitempty"`
	ErrorMessage   string `json:"error_message,omitempty"`
}

type normalizedEnhancement struct {
	Enabled          bool
	GrabBanners      bool
	Fingerprint      bool
	BannerTimeoutMS  int
	BannerMaxBytes   int
	UDPProbePorts    []int
	UDPPayloadHex    string
	UDPPayload       []byte
	UDPTimeoutMS     int
	UDPMaxBytes      int
	EnhancedBudgetMS int
}

func clampInt(value, low, high int) int {
	if value < low {
		return low
	}
	if value > high {
		return high
	}
	return value
}

func stripHexWhitespace(raw string) string {
	var b strings.Builder
	b.Grow(len(raw))
	for _, r := range raw {
		switch r {
		case ' ', '\t', '\n', '\r', '\f', '\v':
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

func normalizeEnhancement(req ScanRequest) (normalizedEnhancement, error) {
	out := normalizedEnhancement{
		GrabBanners:      req.GrabBanners,
		Fingerprint:      req.Fingerprint,
		BannerTimeoutMS:  clampInt(req.BannerTimeoutMS, MinBannerTimeoutMS, MaxBannerTimeoutMS),
		BannerMaxBytes:   clampInt(req.BannerMaxBytes, MinBannerMaxBytes, MaxBannerMaxBytes),
		UDPTimeoutMS:     clampInt(req.UDPTimeoutMS, MinUDPTimeoutMS, MaxUDPTimeoutMS),
		UDPMaxBytes:      clampInt(req.UDPMaxBytes, MinUDPMaxBytes, MaxUDPMaxBytes),
		EnhancedBudgetMS: clampInt(req.EnhancedBudgetMS, MinEnhancedBudgetMS, MaxEnhancedBudgetMS),
	}
	if req.BannerTimeoutMS == 0 {
		out.BannerTimeoutMS = DefaultBannerTimeoutMS
	}
	if req.BannerMaxBytes == 0 {
		out.BannerMaxBytes = DefaultBannerMaxBytes
	}
	if req.UDPTimeoutMS == 0 {
		out.UDPTimeoutMS = DefaultUDPTimeoutMS
	}
	if req.UDPMaxBytes == 0 {
		out.UDPMaxBytes = DefaultUDPMaxBytes
	}
	if req.EnhancedBudgetMS == 0 {
		out.EnhancedBudgetMS = DefaultEnhancedBudgetMS
	}
	if len(req.UDPProbePorts) > 0 {
		seen := make(map[int]bool, len(req.UDPProbePorts))
		ports := make([]int, 0, len(req.UDPProbePorts))
		for _, port := range req.UDPProbePorts {
			if port < 1 || port > 65535 {
				return normalizedEnhancement{}, &Error{Code: "invalid_udp_ports", Message: fmt.Sprintf("udp port %d out of range [1, 65535]", port)}
			}
			if seen[port] {
				continue
			}
			seen[port] = true
			ports = append(ports, port)
			if len(ports) > MaxUDPProbePorts {
				return normalizedEnhancement{}, &Error{Code: "too_many_udp_ports", Message: fmt.Sprintf("udp probe port count exceeds maximum (%d)", MaxUDPProbePorts)}
			}
		}
		slices.Sort(ports)
		out.UDPProbePorts = ports
	}
	cleanedHex := stripHexWhitespace(req.UDPPayloadHex)
	hasHex := cleanedHex != ""
	hasText := req.UDPPayloadText != ""
	if (hasHex || hasText) && len(out.UDPProbePorts) == 0 {
		return normalizedEnhancement{}, &Error{Code: "udp_payload_requires_ports", Message: "udp_probe_ports is required when a UDP payload is provided"}
	}
	if hasHex && hasText {
		return normalizedEnhancement{}, &Error{Code: "invalid_udp_payload", Message: "udp_payload_hex and udp_payload_text are mutually exclusive"}
	}
	if hasHex {
		decoded, err := hex.DecodeString(cleanedHex)
		if err != nil {
			return normalizedEnhancement{}, &Error{Code: "invalid_udp_payload", Message: "udp_payload_hex must be valid hexadecimal"}
		}
		out.UDPPayload = decoded
		out.UDPPayloadHex = hex.EncodeToString(decoded)
	} else if hasText {
		out.UDPPayload = []byte(req.UDPPayloadText)
		out.UDPPayloadHex = hex.EncodeToString(out.UDPPayload)
	}
	if len(out.UDPPayload) > MaxUDPPayloadBytes {
		return normalizedEnhancement{}, &Error{Code: "udp_payload_too_large", Message: fmt.Sprintf("UDP payload exceeds maximum (%d bytes)", MaxUDPPayloadBytes)}
	}
	out.Enabled = out.GrabBanners || out.Fingerprint || len(out.UDPProbePorts) > 0
	return out, nil
}

func decodeJSONArrayField(data map[string]any, key string, dst any) error {
	raw := strings.TrimSpace(ntlv.ScalarString(data[key]))
	if raw == "" {
		return nil
	}
	if !json.Valid([]byte(raw)) {
		return fmt.Errorf("invalid %s JSON payload", key)
	}
	if err := json.Unmarshal([]byte(raw), dst); err != nil {
		return fmt.Errorf("decode %s payload: %w", key, err)
	}
	return nil
}

func applyEnhancedResponseData(result *ScanResponse, data map[string]any, norm NormalizedScan) error {
	if result == nil {
		return fmt.Errorf("nil scan response")
	}
	result.Enhanced = true
	requestedOpen := make(map[int]bool, len(result.OpenPorts))
	for _, port := range result.OpenPorts {
		requestedOpen[port] = true
	}
	var banners []BannerCapture
	if norm.GrabBanners {
		if err := decodeJSONArrayField(data, "bn", &banners); err != nil {
			return err
		}
		filtered := make([]BannerCapture, 0, len(banners))
		for _, banner := range banners {
			if requestedOpen[banner.Port] {
				filtered = append(filtered, banner)
			}
		}
		slices.SortStableFunc(filtered, func(a, b BannerCapture) int { return cmp.Compare(a.Port, b.Port) })
		result.Banners = filtered
		result.Summary.BannerCount = len(filtered)
	}
	var fingerprints []ServiceFingerprint
	if norm.Fingerprint {
		if err := decodeJSONArrayField(data, "fp", &fingerprints); err != nil {
			return err
		}
		filtered := make([]ServiceFingerprint, 0, len(fingerprints))
		for _, fp := range fingerprints {
			if requestedOpen[fp.Port] {
				filtered = append(filtered, fp)
			}
		}
		slices.SortStableFunc(filtered, func(a, b ServiceFingerprint) int { return cmp.Compare(a.Port, b.Port) })
		result.Fingerprints = filtered
		result.Summary.FingerprintCount = len(filtered)
	}
	if len(norm.UDPProbePorts) > 0 {
		requestedUDP := make(map[int]bool, len(norm.UDPProbePorts))
		for _, port := range norm.UDPProbePorts {
			requestedUDP[port] = true
		}
		var udpResults []UDPProbeResult
		if err := decodeJSONArrayField(data, "ur", &udpResults); err != nil {
			return err
		}
		filtered := make([]UDPProbeResult, 0, len(udpResults))
		for _, item := range udpResults {
			if !requestedUDP[item.Port] {
				continue
			}
			if item.Host == "" {
				item.Host = norm.IP
			}
			filtered = append(filtered, item)
		}
		slices.SortStableFunc(filtered, func(a, b UDPProbeResult) int { return cmp.Compare(a.Port, b.Port) })
		result.UDPProbes = filtered
		result.Summary.UDPProbeCount = len(filtered)
		responded := make([]int, 0, len(norm.UDPProbePorts))
		for _, item := range filtered {
			if item.Status == "responded" {
				responded = append(responded, item.Port)
			}
		}
		result.RespondedUDPPorts = responded
		result.Summary.UDPRespondedCount = len(responded)
	}
	return nil
}
