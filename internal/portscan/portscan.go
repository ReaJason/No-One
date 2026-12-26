package portscan

import (
	"context"
	"encoding/binary"
	"fmt"
	"net"
	"sort"
	"strconv"
	"strings"

	"noone/internal/comm/ntlv"
	"noone/internal/comm/session"
)

const (
	PluginID           = "net.port_scan"
	PluginVer          = "1.0.0"
	DefaultIP          = "127.0.0.1"
	DefaultTimeoutMS   = 800
	MinTimeoutMS       = 100
	MaxTimeoutMS       = 5000
	DefaultConcurrency = 64
	MaxConcurrency     = 128
	DefaultDeadlineMS  = 15000
	MaxDeadlineMS      = 25000
	MaxPorts           = 1024
)

type Error struct {
	Code    string `json:"error_code"`
	Message string `json:"error_message"`
}

func (e *Error) Error() string {
	if e.Message != "" {
		return e.Code + ": " + e.Message
	}
	return e.Code
}

func (e *Error) ErrorCode() string {
	if e == nil {
		return ""
	}
	return strings.TrimSpace(e.Code)
}

type ScanRequest struct {
	IP                     string `json:"ip"`
	Ports                  []int  `json:"ports,omitempty"`
	PortsExpr              string `json:"ports_expr,omitempty"`
	IncludeCommonRiskPorts bool   `json:"include_common_risk_ports,omitempty"`
	TimeoutMS              int    `json:"timeout_ms,omitempty"`
	Concurrency            int    `json:"concurrency,omitempty"`
	GrabBanners            bool   `json:"grab_banners,omitempty"`
	Fingerprint            bool   `json:"fingerprint,omitempty"`
	BannerTimeoutMS        int    `json:"banner_timeout_ms,omitempty"`
	BannerMaxBytes         int    `json:"banner_max_bytes,omitempty"`
	UDPProbePorts          []int  `json:"udp_probe_ports,omitempty"`
	UDPPayloadHex          string `json:"udp_payload_hex,omitempty"`
	UDPPayloadText         string `json:"udp_payload_text,omitempty"`
	UDPTimeoutMS           int    `json:"udp_timeout_ms,omitempty"`
	UDPMaxBytes            int    `json:"udp_max_bytes,omitempty"`
	EnhancedBudgetMS       int    `json:"enhanced_budget_ms,omitempty"`
}

type PortFinding struct {
	Port       int    `json:"port"`
	Service    string `json:"service"`
	Category   string `json:"category"`
	RiskLevel  string `json:"risk_level"` // critical | high | medium | info
	CommonRisk bool   `json:"common_risk"`
}

type ScanSummary struct {
	TotalRequested    int `json:"total_requested"`
	CheckedCount      int `json:"checked_count"`
	OpenCount         int `json:"open_count"`
	CriticalCount     int `json:"critical_count"`
	HighCount         int `json:"high_count"`
	MediumCount       int `json:"medium_count"`
	InfoCount         int `json:"info_count"`
	BannerCount       int `json:"banner_count,omitempty"`
	FingerprintCount  int `json:"fingerprint_count,omitempty"`
	UDPProbeCount     int `json:"udp_probe_count,omitempty"`
	UDPRespondedCount int `json:"udp_responded_count,omitempty"`
}

type ScanResponse struct {
	IP                string               `json:"ip"`
	OpenPorts         []int                `json:"open_ports"`
	Findings          []PortFinding        `json:"findings"`
	Summary           ScanSummary          `json:"summary"`
	Backend           string               `json:"backend"`
	DurationMS        int64                `json:"duration_ms"`
	Truncated         bool                 `json:"truncated,omitempty"`
	Enhanced          bool                 `json:"enhanced,omitempty"`
	Banners           []BannerCapture      `json:"banners,omitempty"`
	Fingerprints      []ServiceFingerprint `json:"fingerprints,omitempty"`
	UDPProbes         []UDPProbeResult     `json:"udp_probes,omitempty"`
	RespondedUDPPorts []int                `json:"responded_udp_ports,omitempty"`
}

type NormalizedScan struct {
	IP               string
	Ports            []int
	TimeoutMS        int
	Concurrency      int
	DeadlineMS       int
	Enhanced         bool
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

func ValidateTargetIP(raw string) (string, error) {
	ip := strings.TrimSpace(raw)
	if ip == "" {
		return "", &Error{Code: "invalid_ip", Message: "target ip is required"}
	}
	if len(ip) > 253 {
		return "", &Error{Code: "invalid_ip", Message: "target ip exceeds maximum length"}
	}
	if strings.ContainsAny(ip, " \t\r\n/\\?#@") {
		return "", &Error{Code: "invalid_ip", Message: "target ip contains invalid characters"}
	}
	unbracketed := ip
	if strings.HasPrefix(ip, "[") && strings.HasSuffix(ip, "]") {
		unbracketed = ip[1 : len(ip)-1]
	}
	if parsed := net.ParseIP(unbracketed); parsed != nil {
		return parsed.String(), nil
	}
	if strings.Contains(ip, ":") {
		return "", &Error{Code: "invalid_ip", Message: "invalid IPv6 address or unexpected port suffix"}
	}
	for label := range strings.SplitSeq(ip, ".") {
		if label == "" || len(label) > 63 || strings.HasPrefix(label, "-") || strings.HasSuffix(label, "-") {
			return "", &Error{Code: "invalid_ip", Message: "invalid target host or IP address"}
		}
		for i := 0; i < len(label); i++ {
			ch := label[i]
			valid := (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') || (ch >= '0' && ch <= '9') || ch == '-'
			if !valid {
				return "", &Error{Code: "invalid_ip", Message: "invalid target host or IP address"}
			}
		}
	}
	return ip, nil
}

func ParsePortsExpr(expr string) ([]int, error) {
	trimmed := strings.TrimSpace(expr)
	if trimmed == "" {
		return nil, nil
	}
	fields := strings.FieldsFunc(trimmed, func(r rune) bool {
		return r == ',' || r == ';' || r == ' ' || r == '\t' || r == '\r' || r == '\n'
	})
	var out []int
	for _, tok := range fields {
		if startStr, endStr, hasDash := strings.Cut(tok, "-"); hasDash {
			start, err1 := strconv.Atoi(strings.TrimSpace(startStr))
			end, err2 := strconv.Atoi(strings.TrimSpace(endStr))
			if err1 != nil || err2 != nil || start < 1 || end > 65535 || start > end {
				return nil, &Error{Code: "invalid_ports", Message: fmt.Sprintf("invalid port range %q", tok)}
			}
			if len(out)+(end-start+1) > MaxPorts {
				return nil, &Error{Code: "invalid_ports", Message: fmt.Sprintf("port count exceeds maximum (%d)", MaxPorts)}
			}
			for p := start; p <= end; p++ {
				out = append(out, p)
			}
			continue
		}
		p, err := strconv.Atoi(tok)
		if err != nil || p < 1 || p > 65535 {
			return nil, &Error{Code: "invalid_ports", Message: fmt.Sprintf("invalid port %q", tok)}
		}
		out = append(out, p)
		if len(out) > MaxPorts {
			return nil, &Error{Code: "invalid_ports", Message: fmt.Sprintf("port count exceeds maximum (%d)", MaxPorts)}
		}
	}
	return out, nil
}

func NormalizeRequest(req ScanRequest) (NormalizedScan, error) {
	return NormalizeRequestWithCatalog(req, commonRiskPorts)
}

func NormalizeRequestWithCatalog(req ScanRequest, catalog []RiskPortSpec) (NormalizedScan, error) {
	ip, err := ValidateTargetIP(req.IP)
	if err != nil {
		return NormalizedScan{}, err
	}
	seen := make(map[int]struct{}, len(req.Ports)+len(catalog))
	addPort := func(p int) error {
		if p < 1 || p > 65535 {
			return &Error{Code: "invalid_ports", Message: fmt.Sprintf("port %d out of range [1, 65535]", p)}
		}
		seen[p] = struct{}{}
		if len(seen) > MaxPorts {
			return &Error{Code: "invalid_ports", Message: fmt.Sprintf("port count exceeds maximum (%d)", MaxPorts)}
		}
		return nil
	}
	if req.IncludeCommonRiskPorts {
		for _, spec := range catalog {
			if err := addPort(spec.Port); err != nil {
				return NormalizedScan{}, err
			}
		}
	}
	for _, p := range req.Ports {
		if err := addPort(p); err != nil {
			return NormalizedScan{}, err
		}
	}
	exprPorts, err := ParsePortsExpr(req.PortsExpr)
	if err != nil {
		return NormalizedScan{}, err
	}
	for _, p := range exprPorts {
		if err := addPort(p); err != nil {
			return NormalizedScan{}, err
		}
	}
	if len(seen) == 0 {
		return NormalizedScan{}, &Error{Code: "invalid_ports", Message: "at least one target port is required"}
	}
	ports := make([]int, 0, len(seen))
	for p := range seen {
		ports = append(ports, p)
	}
	sort.Ints(ports)

	timeoutMS := req.TimeoutMS
	if timeoutMS <= 0 {
		timeoutMS = DefaultTimeoutMS
	}
	if timeoutMS < MinTimeoutMS {
		timeoutMS = MinTimeoutMS
	}
	if timeoutMS > MaxTimeoutMS {
		timeoutMS = MaxTimeoutMS
	}

	conc := req.Concurrency
	if conc <= 0 {
		conc = DefaultConcurrency
	}
	if conc > MaxConcurrency {
		conc = MaxConcurrency
	}
	if conc > len(ports) {
		conc = len(ports)
	}

	batches := (len(ports) + conc - 1) / conc
	estDeadline := batches*timeoutMS + 2500
	deadlineMS := min(max(DefaultDeadlineMS, estDeadline), MaxDeadlineMS)

	enhanced, err := normalizeEnhancement(req)
	if err != nil {
		return NormalizedScan{}, err
	}
	return NormalizedScan{
		IP:               ip,
		Ports:            ports,
		TimeoutMS:        timeoutMS,
		Concurrency:      conc,
		DeadlineMS:       deadlineMS,
		Enhanced:         enhanced.Enabled,
		GrabBanners:      enhanced.GrabBanners,
		Fingerprint:      enhanced.Fingerprint,
		BannerTimeoutMS:  enhanced.BannerTimeoutMS,
		BannerMaxBytes:   enhanced.BannerMaxBytes,
		UDPProbePorts:    enhanced.UDPProbePorts,
		UDPPayloadHex:    enhanced.UDPPayloadHex,
		UDPPayload:       enhanced.UDPPayload,
		UDPTimeoutMS:     enhanced.UDPTimeoutMS,
		UDPMaxBytes:      enhanced.UDPMaxBytes,
		EnhancedBudgetMS: enhanced.EnhancedBudgetMS,
	}, nil
}

func PackPorts(ports []int) []byte {
	out := make([]byte, len(ports)*2)
	for i, p := range ports {
		binary.BigEndian.PutUint16(out[i*2:i*2+2], uint16(p))
	}
	return out
}

func UnpackPortsStrict(raw []byte) ([]int, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	if len(raw)%2 != 0 {
		return nil, fmt.Errorf("open ports payload has odd length %d", len(raw))
	}
	count := len(raw) / 2
	seen := make(map[int]struct{}, count)
	out := make([]int, 0, count)
	for i := range count {
		p := int(binary.BigEndian.Uint16(raw[i*2 : i*2+2]))
		if p < 1 || p > 65535 {
			return nil, fmt.Errorf("open ports payload contains invalid port %d", p)
		}
		if _, ok := seen[p]; !ok {
			seen[p] = struct{}{}
			out = append(out, p)
		}
	}
	sort.Ints(out)
	return out, nil
}

func UnpackPorts(raw []byte) []int {
	if len(raw) < 2 {
		return nil
	}
	count := len(raw) / 2
	seen := make(map[int]struct{}, count)
	out := make([]int, 0, count)
	for i := range count {
		p := int(binary.BigEndian.Uint16(raw[i*2 : i*2+2]))
		if p >= 1 && p <= 65535 {
			if _, ok := seen[p]; !ok {
				seen[p] = struct{}{}
				out = append(out, p)
			}
		}
	}
	sort.Ints(out)
	return out
}

func BuildResponse(ip string, requested, openPorts []int, checked int, backend string, durationMS int64) *ScanResponse {
	return BuildResponseWithCatalog(ip, requested, openPorts, checked, backend, durationMS, commonRiskPorts)
}

func BuildResponseWithCatalog(ip string, requested, openPorts []int, checked int, backend string, durationMS int64, catalog []RiskPortSpec) *ScanResponse {
	catalogByPort := make(map[int]RiskPortSpec, len(catalog))
	for _, spec := range catalog {
		catalogByPort[spec.Port] = spec
	}
	requestedSet := make(map[int]struct{}, len(requested))
	for _, p := range requested {
		requestedSet[p] = struct{}{}
	}
	filteredOpen := make([]int, 0, len(openPorts))
	seen := make(map[int]struct{}, len(openPorts))
	for _, p := range openPorts {
		if _, ok := requestedSet[p]; !ok {
			continue
		}
		if _, dup := seen[p]; dup {
			continue
		}
		seen[p] = struct{}{}
		filteredOpen = append(filteredOpen, p)
	}
	sort.Ints(filteredOpen)

	summary := ScanSummary{
		TotalRequested: len(requested),
		CheckedCount:   checked,
		OpenCount:      len(filteredOpen),
	}
	findings := make([]PortFinding, 0, len(filteredOpen))
	for _, p := range filteredOpen {
		spec, ok := catalogByPort[p]
		if !ok {
			spec, ok = LookupRiskPort(p)
		}
		if ok {
			findings = append(findings, PortFinding{
				Port:       p,
				Service:    spec.Service,
				Category:   spec.Category,
				RiskLevel:  spec.RiskLevel,
				CommonRisk: true,
			})
			switch spec.RiskLevel {
			case "critical":
				summary.CriticalCount++
			case "high":
				summary.HighCount++
			case "medium":
				summary.MediumCount++
			default:
				summary.InfoCount++
			}
		} else {
			findings = append(findings, PortFinding{
				Port:       p,
				Service:    "Unknown",
				Category:   "custom",
				RiskLevel:  "info",
				CommonRisk: false,
			})
			summary.InfoCount++
		}
	}
	sort.Slice(findings, func(i, j int) bool {
		ri, rj := riskRank(findings[i].RiskLevel), riskRank(findings[j].RiskLevel)
		if ri != rj {
			return ri < rj
		}
		return findings[i].Port < findings[j].Port
	})

	if summary.CheckedCount <= 0 && len(filteredOpen) > 0 {
		summary.CheckedCount = len(filteredOpen)
	}
	return &ScanResponse{
		IP:         ip,
		OpenPorts:  filteredOpen,
		Findings:   findings,
		Summary:    summary,
		Backend:    backend,
		DurationMS: durationMS,
		Truncated:  checked > 0 && checked < len(requested),
	}
}

type Client struct {
	pc      session.EndpointSession
	payload []byte
	sha256  []byte
	entry   string
}

func NewClient(pc session.EndpointSession, payload []byte, entry string) *Client {
	return &Client{
		pc:      pc,
		payload: payload,
		sha256:  session.ComputePluginSHA256(payload),
		entry:   entry,
	}
}

func (c *Client) ScanContext(ctx context.Context, req ScanRequest) (*ScanResponse, error) {
	return c.ScanWithCatalogContext(ctx, req, commonRiskPorts)
}

func (c *Client) ScanWithCatalogContext(ctx context.Context, req ScanRequest, catalog []RiskPortSpec) (*ScanResponse, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	norm, err := NormalizeRequestWithCatalog(req, catalog)
	if err != nil {
		return nil, err
	}
	args := map[string]any{
		"ip": norm.IP,
		"p":  PackPorts(norm.Ports),
		"t":  int32(norm.TimeoutMS),
		"c":  int32(norm.Concurrency),
		"d":  int32(norm.DeadlineMS),
	}
	pluginTimeout := min(uint32(norm.DeadlineMS+4000), session.MaxTimeoutMS)
	if norm.Enhanced {
		budget := norm.EnhancedBudgetMS
		if norm.DeadlineMS+budget > 26000 {
			budget = max(MinEnhancedBudgetMS, 26000-norm.DeadlineMS)
		}
		args["eh"] = int32(budget)
		if norm.GrabBanners {
			args["gb"] = "1"
			args["bt"] = int32(norm.BannerTimeoutMS)
			args["bb"] = int32(norm.BannerMaxBytes)
		}
		if norm.Fingerprint {
			args["fp"] = "1"
		}
		if len(norm.UDPProbePorts) > 0 {
			args["ud"] = "1"
			args["up"] = PackPorts(norm.UDPProbePorts)
			args["uh"] = norm.UDPPayloadHex
			args["ut"] = int32(norm.UDPTimeoutMS)
			args["um"] = int32(norm.UDPMaxBytes)
		}
		pluginTimeout = min(uint32(norm.DeadlineMS+budget+2000), session.MaxTimeoutMS)
	}

	resp, err := c.pc.InvokePlugin(ctx, session.PluginExecRequest{
		PluginID:  PluginID,
		PluginVer: PluginVer,
		Payload:   c.payload,
		SHA256:    c.sha256,
		Entry:     c.entry,
		Args:      args,
		TimeoutMS: pluginTimeout,
	})
	if err != nil {
		return nil, err
	}
	if !resp.OK {
		return nil, &Error{Code: resp.ErrorCode, Message: resp.ErrorMessage}
	}
	if ntlv.ScalarString(resp.Data["ok"]) != "1" {
		code := ntlv.ScalarString(resp.Data["error_code"])
		if code == "" {
			code = "scan_failed"
		}
		return nil, &Error{Code: code, Message: ntlv.ScalarString(resp.Data["error_message"])}
	}

	openPorts, checked, dur, err := decodeScanResponseData(resp.Data, resp.DurationMS)
	if err != nil {
		return nil, &Error{Code: "decode_failed", Message: err.Error()}
	}
	backend := ntlv.ScalarString(resp.Data["b"])

	result := BuildResponseWithCatalog(norm.IP, norm.Ports, openPorts, checked, backend, dur, catalog)
	if norm.Enhanced {
		if err := applyEnhancedResponseData(result, resp.Data, norm); err != nil {
			return nil, &Error{Code: "decode_failed", Message: err.Error()}
		}
	}
	return result, nil
}

func decodeScanResponseData(data map[string]any, fallbackDurMS int64) ([]int, int, int64, error) {
	var rawOpen []byte
	switch v := data["o"].(type) {
	case nil:
	case []byte:
		rawOpen = v
	case string:
		rawOpen = []byte(v)
	default:
		return nil, 0, 0, fmt.Errorf("invalid open ports field type %T", v)
	}
	openPorts, err := UnpackPortsStrict(rawOpen)
	if err != nil {
		return nil, 0, 0, err
	}
	checkedRaw := strings.TrimSpace(ntlv.ScalarString(data["n"]))
	checked, err := strconv.Atoi(checkedRaw)
	if checkedRaw == "" || err != nil || checked < 0 {
		return nil, 0, 0, fmt.Errorf("invalid checked port count %q", checkedRaw)
	}
	dur := fallbackDurMS
	if durRaw := strings.TrimSpace(ntlv.ScalarString(data["ms"])); durRaw != "" {
		parsedDur, parseErr := strconv.ParseInt(durRaw, 10, 64)
		if parseErr != nil || parsedDur < 0 {
			return nil, 0, 0, fmt.Errorf("invalid duration %q", durRaw)
		}
		if parsedDur > 0 {
			dur = parsedDur
		}
	}
	return openPorts, checked, dur, nil
}
