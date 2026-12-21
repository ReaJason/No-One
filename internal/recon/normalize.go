package recon

import (
	"encoding/hex"
	"fmt"
	"strconv"
	"strings"
)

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

func normalizeRecordType(raw string) (string, error) {
	recordType := strings.ToUpper(strings.TrimSpace(raw))
	if recordType == "" {
		return "A", nil
	}
	if !allowedRecordTypes[recordType] {
		return "", &Error{Code: "invalid_record_type", Message: fmt.Sprintf("unsupported DNS record type %q", raw)}
	}
	return recordType, nil
}

func validateDNSName(raw string) (string, error) {
	name := strings.TrimSpace(raw)
	name = strings.TrimSuffix(name, ".")
	if name == "" {
		return "", &Error{Code: "invalid_name", Message: "DNS name is required"}
	}
	if len(name) > 253 {
		return "", &Error{Code: "invalid_name", Message: "DNS name exceeds 253 characters"}
	}
	for _, r := range name {
		if r <= 0x20 || r == 0x7f || r == '/' || r == '\\' || r == '?' || r == '#' || r == '@' || r == ':' {
			return "", &Error{Code: "invalid_name", Message: "DNS name contains invalid characters"}
		}
	}
	for label := range strings.SplitSeq(name, ".") {
		if label == "" || len(label) > 63 {
			return "", &Error{Code: "invalid_name", Message: "DNS name contains an empty or oversized label"}
		}
	}
	return name, nil
}

func validateQueryServer(raw string) (string, error) {
	server := strings.TrimSpace(raw)
	if server == "" {
		return "", nil
	}
	trimmed := strings.Trim(server, "[]")
	if trimmed == "" || len(trimmed) > 253 || strings.ContainsAny(trimmed, " \t\r\n/\\?#@") {
		return "", &Error{Code: "invalid_server", Message: "DNS server address is invalid"}
	}
	return trimmed, nil
}

func validateHost(raw string) (string, error) {
	host := strings.TrimSpace(raw)
	if host == "" {
		return "", &Error{Code: "invalid_host", Message: "host is required"}
	}
	if len(host) > 253 {
		return "", &Error{Code: "invalid_host", Message: "host exceeds maximum length"}
	}
	if strings.ContainsAny(host, " \t\r\n/\\?#@") {
		return "", &Error{Code: "invalid_host", Message: "host contains invalid characters"}
	}
	if strings.HasPrefix(host, "[") && strings.HasSuffix(host, "]") {
		host = host[1 : len(host)-1]
	}
	return host, nil
}

func validatePort(port int) error {
	if port < 1 || port > 65535 {
		return &Error{Code: "invalid_port", Message: fmt.Sprintf("port %d out of range [1, 65535]", port)}
	}
	return nil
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

func NormalizeDNSQuery(req DNSQueryRequest) (NormalizedDNSQuery, error) {
	name, err := validateDNSName(req.Name)
	if err != nil {
		return NormalizedDNSQuery{}, err
	}
	recordType, err := normalizeRecordType(req.RecordType)
	if err != nil {
		return NormalizedDNSQuery{}, err
	}
	server, err := validateQueryServer(req.Server)
	if err != nil {
		return NormalizedDNSQuery{}, err
	}
	port := req.ServerPort
	if port == 0 {
		port = DefaultDNSServerPort
	}
	if err := validatePort(port); err != nil {
		return NormalizedDNSQuery{}, err
	}
	timeout := req.TimeoutMS
	if timeout == 0 {
		timeout = DefaultDNSTimeoutMS
	}
	timeout = clampInt(timeout, MinDNSTimeoutMS, MaxDNSTimeoutMS)
	return NormalizedDNSQuery{Name: name, RecordType: recordType, Server: server, ServerPort: port, TimeoutMS: timeout}, nil
}

func NormalizeDNSBulk(req DNSBulkRequest) (NormalizedDNSBulk, error) {
	recordType, err := normalizeRecordType(req.RecordType)
	if err != nil {
		return NormalizedDNSBulk{}, err
	}
	server, err := validateQueryServer(req.Server)
	if err != nil {
		return NormalizedDNSBulk{}, err
	}
	port := req.ServerPort
	if port == 0 {
		port = DefaultDNSServerPort
	}
	if err := validatePort(port); err != nil {
		return NormalizedDNSBulk{}, err
	}
	timeout := req.TimeoutMS
	if timeout == 0 {
		timeout = DefaultDNSTimeoutMS
	}
	timeout = clampInt(timeout, MinDNSTimeoutMS, MaxDNSTimeoutMS)
	conc := req.Concurrency
	if conc == 0 {
		conc = DefaultBulkConcurrency
	}
	conc = clampInt(conc, 1, MaxBulkConcurrency)
	if len(req.Names) == 0 {
		return NormalizedDNSBulk{}, &Error{Code: "invalid_names", Message: "at least one DNS name is required"}
	}
	if len(req.Names) > MaxDNSBulkNames {
		return NormalizedDNSBulk{}, &Error{Code: "too_many_names", Message: fmt.Sprintf("names exceed maximum (%d)", MaxDNSBulkNames)}
	}
	seen := make(map[string]bool, len(req.Names))
	names := make([]string, 0, len(req.Names))
	for _, raw := range req.Names {
		for _, candidate := range SplitNames(raw) {
			name, nameErr := validateDNSName(candidate)
			if nameErr != nil {
				return NormalizedDNSBulk{}, nameErr
			}
			key := strings.ToLower(name)
			if seen[key] {
				continue
			}
			seen[key] = true
			names = append(names, name)
			if len(names) > MaxDNSBulkNames {
				return NormalizedDNSBulk{}, &Error{Code: "too_many_names", Message: fmt.Sprintf("names exceed maximum (%d)", MaxDNSBulkNames)}
			}
		}
	}
	if len(names) == 0 {
		return NormalizedDNSBulk{}, &Error{Code: "invalid_names", Message: "at least one DNS name is required"}
	}
	return NormalizedDNSBulk{
		Names: names, RecordType: recordType, Server: server, ServerPort: port,
		TimeoutMS: timeout, Concurrency: conc,
	}, nil
}

func NormalizeUDPProbe(req UDPProbeRequest) (NormalizedUDPProbe, error) {
	host, err := validateHost(req.Host)
	if err != nil {
		return NormalizedUDPProbe{}, err
	}
	if err := validatePort(req.Port); err != nil {
		return NormalizedUDPProbe{}, err
	}
	payloadHex := stripHexWhitespace(req.PayloadHex)
	payloadText := req.PayloadText
	if payloadHex != "" && payloadText != "" {
		return NormalizedUDPProbe{}, &Error{Code: "invalid_payload", Message: "payload_hex and payload_text are mutually exclusive"}
	}
	var payload []byte
	if payloadHex != "" {
		decoded, decodeErr := hex.DecodeString(payloadHex)
		if decodeErr != nil {
			return NormalizedUDPProbe{}, &Error{Code: "invalid_payload", Message: "payload_hex must be valid hexadecimal"}
		}
		payload = decoded
		payloadHex = hex.EncodeToString(payload)
	} else if payloadText != "" {
		payload = []byte(payloadText)
		payloadHex = hex.EncodeToString(payload)
	}
	if len(payload) > MaxUDPPayloadBytes {
		return NormalizedUDPProbe{}, &Error{Code: "invalid_payload", Message: fmt.Sprintf("payload exceeds maximum (%d bytes)", MaxUDPPayloadBytes)}
	}
	timeout := req.TimeoutMS
	if timeout == 0 {
		timeout = DefaultUDPTimeoutMS
	}
	timeout = clampInt(timeout, MinUDPTimeoutMS, MaxUDPTimeoutMS)
	maxBytes := req.MaxBytes
	if maxBytes == 0 {
		maxBytes = DefaultUDPMaxBytes
	}
	maxBytes = clampInt(maxBytes, MinUDPMaxBytes, MaxUDPMaxBytes)
	return NormalizedUDPProbe{Host: host, Port: req.Port, Payload: payload, PayloadHex: payloadHex, TimeoutMS: timeout, MaxBytes: maxBytes}, nil
}

func normalizeProbe(req HostPortRequest, defaultPort, defaultTimeout int) (NormalizedProbe, error) {
	host, err := validateHost(req.Host)
	if err != nil {
		return NormalizedProbe{}, err
	}
	port := req.Port
	if port == 0 {
		port = defaultPort
	}
	if err := validatePort(port); err != nil {
		return NormalizedProbe{}, err
	}
	timeout := req.TimeoutMS
	if timeout == 0 {
		timeout = defaultTimeout
	}
	timeout = clampInt(timeout, MinProbeTimeout, MaxProbeTimeout)
	return NormalizedProbe{Host: host, Port: port, TimeoutMS: timeout}, nil
}

func NormalizeSMBProbe(req HostPortRequest) (NormalizedProbe, error) {
	return normalizeProbe(req, DefaultSMBPort, DefaultSMBTimeout)
}

func NormalizeNetBIOSProbe(req HostPortRequest) (NormalizedProbe, error) {
	return normalizeProbe(req, DefaultNetBIOSPort, DefaultNetBIOSTimeout)
}

func NormalizeOXIDProbe(req HostPortRequest) (NormalizedProbe, error) {
	return normalizeProbe(req, DefaultOXIDPort, DefaultOXIDTimeout)
}

func NormalizeMS17Probe(req HostPortRequest) (NormalizedProbe, error) {
	return normalizeProbe(req, DefaultMS17Port, DefaultMS17Timeout)
}

func ParsePortArg(raw string, fallback int) (int, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return fallback, nil
	}
	value, err := strconv.Atoi(trimmed)
	if err != nil {
		return 0, &Error{Code: "invalid_port", Message: "port must be an integer"}
	}
	if err := validatePort(value); err != nil {
		return 0, err
	}
	return value, nil
}
