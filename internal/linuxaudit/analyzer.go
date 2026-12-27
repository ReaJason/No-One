package linuxaudit

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"sort"
	"strings"

	"noone/internal/comm/ntlv"
)

const maxDecompressedAuditBytes = 32 * 1024 * 1024

func severityRank(sev string) int {
	switch sev {
	case RiskCritical:
		return 5
	case RiskHigh:
		return 4
	case RiskMedium:
		return 3
	case RiskLow:
		return 2
	default:
		return 1
	}
}

func severityWeight(sev string) int {
	switch sev {
	case RiskCritical:
		return 30
	case RiskHigh:
		return 18
	case RiskMedium:
		return 8
	case RiskLow:
		return 3
	default:
		return 0
	}
}

func AnalyzePayload(rawJSON []byte, fallbackDurationMS int64) (*AuditReport, error) {
	if len(bytes.TrimSpace(rawJSON)) == 0 {
		return nil, &Error{Code: "decode_failed", Message: "empty linux.priv_audit JSON payload"}
	}
	var raw RawPluginPayload
	if err := json.Unmarshal(rawJSON, &raw); err != nil {
		return nil, &Error{Code: "decode_failed", Message: "invalid linux.priv_audit JSON: " + err.Error()}
	}

	dur := raw.ElapsedMS
	if dur <= 0 {
		dur = fallbackDurationMS
	}
	action := strings.TrimSpace(raw.Action)
	if action == "" {
		action = ActionAll
	}

	report := &AuditReport{
		PluginID:   PluginID,
		PluginVer:  PluginVer,
		Action:     action,
		Checks:     raw.Checks,
		DurationMS: dur,
		RawJSON:    string(rawJSON),
		Warnings:   raw.Warnings,
		Findings:   []Finding{},
	}

	var allFindings []Finding
	capsAnalysis, capFindings := AnalyzeCapabilities(raw.Capabilities)
	report.Capabilities = capsAnalysis
	allFindings = append(allFindings, capFindings...)

	mountsAnalysis, mountFindings := AnalyzeMounts(raw.Mounts, capsAnalysis)
	report.Mounts = mountsAnalysis
	allFindings = append(allFindings, mountFindings...)

	suidAnalysis, suidFindings := AnalyzeSuidSudo(raw.SuidSudo)
	report.SuidSudo = suidAnalysis
	allFindings = append(allFindings, suidFindings...)

	k8sAnalysis, k8sFindings := AnalyzeK8sRBAC(raw.K8sRBAC)
	report.K8sRBAC = k8sAnalysis
	allFindings = append(allFindings, k8sFindings...)

	imdsAnalysis, imdsFindings := AnalyzeCloudIMDS(raw.CloudIMDS)
	report.CloudIMDS = imdsAnalysis
	allFindings = append(allFindings, imdsFindings...)

	sort.SliceStable(allFindings, func(i, j int) bool {
		ri, rj := severityRank(allFindings[i].Severity), severityRank(allFindings[j].Severity)
		if ri != rj {
			return ri > rj
		}
		if allFindings[i].Category != allFindings[j].Category {
			return allFindings[i].Category < allFindings[j].Category
		}
		return allFindings[i].ID < allFindings[j].ID
	})
	report.Findings = allFindings

	summary := AuditSummary{
		OverallRisk:  RiskInfo,
		FindingCount: len(allFindings),
	}
	vectorSet := make(map[string]struct{})
	for _, f := range allFindings {
		summary.RiskScore += severityWeight(f.Severity)
		switch f.Severity {
		case RiskCritical:
			summary.CriticalCount++
		case RiskHigh:
			summary.HighCount++
		case RiskMedium:
			summary.MediumCount++
		case RiskLow:
			summary.LowCount++
		default:
			summary.InfoCount++
		}
		if f.Vector != "" {
			vectorSet[f.Vector] = struct{}{}
		}
	}
	if summary.RiskScore > 100 {
		summary.RiskScore = 100
	}
	switch {
	case summary.CriticalCount > 0:
		summary.OverallRisk = RiskCritical
	case summary.HighCount > 0:
		summary.OverallRisk = RiskHigh
	case summary.MediumCount > 0:
		summary.OverallRisk = RiskMedium
	case summary.LowCount > 0:
		summary.OverallRisk = RiskLow
	default:
		summary.OverallRisk = RiskInfo
	}

	if capsAnalysis != nil {
		summary.HighRiskCaps = append([]string(nil), capsAnalysis.HighRiskCaps...)
		summary.IsContainer = capsAnalysis.IsContainer
		summary.ContainerRuntime = capsAnalysis.ContainerRuntime
	}
	if k8sAnalysis != nil && k8sAnalysis.Detected {
		summary.K8sDetected = true
	}
	for _, im := range imdsAnalysis {
		if im.Reachable && im.Provider != "" && im.Provider != "none" && !slices.Contains(summary.IMDSProviders, im.Provider) {
			summary.IMDSProviders = append(summary.IMDSProviders, im.Provider)
		}
	}
	for v := range vectorSet {
		summary.EscapeVectors = append(summary.EscapeVectors, v)
	}
	sort.Strings(summary.EscapeVectors)

	report.Summary = summary
	return report, nil
}

func DecodeResponseData(data map[string]any, fallbackDurationMS int64) (*AuditReport, error) {
	if ntlv.ScalarString(data["ok"]) != "1" {
		code := strings.TrimSpace(ntlv.ScalarString(data["error_code"]))
		if code == "" {
			code = "linux_audit_failed"
		}
		msg := strings.TrimSpace(ntlv.ScalarString(data["error_message"]))
		if msg == "" {
			msg = strings.TrimSpace(ntlv.ScalarString(data["error"]))
		}
		return nil, &Error{Code: code, Message: msg}
	}

	rawField := data["data"]
	if rawField == nil {
		rawField = data["d"]
	}
	var rawBytes []byte
	switch x := rawField.(type) {
	case []byte:
		rawBytes = x
	case string:
		rawBytes = []byte(x)
	default:
		return nil, &Error{Code: "decode_failed", Message: fmt.Sprintf("invalid linux.priv_audit payload field type %T", rawField)}
	}

	zFlag := strings.TrimSpace(ntlv.ScalarString(data["z"]))
	switch zFlag {
	case "", "0":
	case "g":
		gr, err := gzip.NewReader(bytes.NewReader(rawBytes))
		if err != nil {
			return nil, &Error{Code: "decode_failed", Message: "invalid gzip stream: " + err.Error()}
		}
		unpacked, err := io.ReadAll(io.LimitReader(gr, maxDecompressedAuditBytes+1))
		_ = gr.Close()
		if err != nil {
			return nil, &Error{Code: "decode_failed", Message: "gzip read failed: " + err.Error()}
		}
		if len(unpacked) > maxDecompressedAuditBytes {
			return nil, &Error{Code: "payload_too_large", Message: "decompressed linux.priv_audit payload exceeds 32 MiB limit"}
		}
		rawBytes = unpacked
	default:
		return nil, &Error{Code: "decode_failed", Message: fmt.Sprintf("unsupported compression flag %q", zFlag)}
	}

	return AnalyzePayload(rawBytes, fallbackDurationMS)
}
