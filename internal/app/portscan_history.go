package app

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"html"
	"strconv"
	"strings"
	"time"

	"noone/internal/portscan"
	"noone/internal/store"
)

type PortScanHistoryExport struct {
	Format      string
	Filename    string
	ContentType string
	Body        []byte
	Count       int
}

func (s *Service) ListPortScanHistoryFiltered(ctx context.Context, siteID string, filter store.PortScanHistoryFilter) ([]store.PortScanHistoryEntry, error) {
	if _, err := s.store.GetSite(ctx, siteID); err != nil {
		return nil, err
	}
	return s.store.ListPortScanHistoryFiltered(ctx, siteID, filter)
}

func (s *Service) GetPortScanHistory(ctx context.Context, siteID, entryID string) (*store.PortScanHistoryEntry, error) {
	if _, err := s.store.GetSite(ctx, siteID); err != nil {
		return nil, err
	}
	return s.store.GetPortScanHistory(ctx, siteID, strings.TrimSpace(entryID))
}

func normalizePortScanExportFormat(raw string) (string, error) {
	format := strings.ToLower(strings.TrimSpace(raw))
	switch format {
	case "", "json":
		return "json", nil
	case "csv":
		return "csv", nil
	case "html":
		return "html", nil
	default:
		return "", fmt.Errorf("%w: unsupported export format %q", ErrInvalidInput, raw)
	}
}

func portScanExportContentType(format string) string {
	switch format {
	case "csv":
		return "text/csv; charset=utf-8"
	case "html":
		return "text/html; charset=utf-8"
	default:
		return "application/json; charset=utf-8"
	}
}

func sanitizeExportFilenamePart(raw string) string {
	trimmed := strings.TrimSpace(raw)
	var b strings.Builder
	for _, r := range trimmed {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_', r == '.':
			b.WriteRune(r)
		default:
			b.WriteByte('_')
		}
		if b.Len() >= 64 {
			break
		}
	}
	out := strings.Trim(b.String(), "._")
	if out == "" {
		return "report"
	}
	return out
}

var portScanHistoryCSVHeader = []string{
	"id", "site_id", "created_at", "target_ip", "target_cidr", "task_id", "status",
	"ports_expr", "include_common", "timeout_ms", "concurrency", "open_count",
	"checked_count", "duration_ms", "enhanced", "banner_count", "fingerprint_count",
	"udp_probe_count", "udp_responded_count", "error_message", "response_json",
}

func renderPortScanHistoryCSV(entries []store.PortScanHistoryEntry) ([]byte, error) {
	var buf bytes.Buffer
	writer := csv.NewWriter(&buf)
	if err := writer.Write(portScanHistoryCSVHeader); err != nil {
		return nil, err
	}
	for _, entry := range entries {
		status := "success"
		if strings.TrimSpace(entry.ErrorMessage) != "" {
			status = "error"
		}
		row := []string{
			entry.ID,
			entry.SiteID,
			entry.CreatedAt,
			entry.TargetIP,
			entry.TargetCIDR,
			entry.TaskID,
			status,
			entry.PortsExpr,
			strconv.FormatBool(entry.IncludeCommon),
			strconv.Itoa(entry.TimeoutMS),
			strconv.Itoa(entry.Concurrency),
			strconv.Itoa(entry.OpenCount),
			strconv.Itoa(entry.CheckedCount),
			strconv.FormatInt(entry.DurationMS, 10),
			strconv.FormatBool(entry.Enhanced),
			strconv.Itoa(entry.BannerCount),
			strconv.Itoa(entry.FingerprintCount),
			strconv.Itoa(entry.UDPProbeCount),
			strconv.Itoa(entry.UDPRespondedCount),
			entry.ErrorMessage,
			string(entry.Response),
		}
		if err := writer.Write(row); err != nil {
			return nil, err
		}
	}
	writer.Flush()
	if err := writer.Error(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func escapedHTMLText(raw string) string {
	return html.EscapeString(raw)
}

func prettyJSONText(raw []byte) string {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return ""
	}
	var buf bytes.Buffer
	if err := json.Indent(&buf, trimmed, "", "  "); err != nil {
		return string(raw)
	}
	return buf.String()
}

func writeHTMLSummaryRow(b *strings.Builder, label, value string) {
	b.WriteString("<tr><th>")
	b.WriteString(escapedHTMLText(label))
	b.WriteString("</th><td>")
	b.WriteString(escapedHTMLText(value))
	b.WriteString("</td></tr>")
}

func renderScanResponseHTML(b *strings.Builder, resp *portscan.ScanResponse) {
	if resp == nil {
		return
	}
	b.WriteString("<h3>Scan Response</h3><table><tbody>")
	writeHTMLSummaryRow(b, "ip", resp.IP)
	writeHTMLSummaryRow(b, "backend", resp.Backend)
	writeHTMLSummaryRow(b, "duration_ms", strconv.FormatInt(resp.DurationMS, 10))
	writeHTMLSummaryRow(b, "truncated", strconv.FormatBool(resp.Truncated))
	writeHTMLSummaryRow(b, "enhanced", strconv.FormatBool(resp.Enhanced))
	writeHTMLSummaryRow(b, "open_count", strconv.Itoa(resp.Summary.OpenCount))
	writeHTMLSummaryRow(b, "checked_count", strconv.Itoa(resp.Summary.CheckedCount))
	writeHTMLSummaryRow(b, "banner_count", strconv.Itoa(resp.Summary.BannerCount))
	writeHTMLSummaryRow(b, "fingerprint_count", strconv.Itoa(resp.Summary.FingerprintCount))
	writeHTMLSummaryRow(b, "udp_probe_count", strconv.Itoa(resp.Summary.UDPProbeCount))
	writeHTMLSummaryRow(b, "udp_responded_count", strconv.Itoa(resp.Summary.UDPRespondedCount))
	b.WriteString("</tbody></table>")
	if len(resp.OpenPorts) > 0 {
		parts := make([]string, 0, len(resp.OpenPorts))
		for _, port := range resp.OpenPorts {
			parts = append(parts, strconv.Itoa(port))
		}
		b.WriteString("<p>Open ports: ")
		b.WriteString(escapedHTMLText(strings.Join(parts, ", ")))
		b.WriteString("</p>")
	}
	if len(resp.Findings) > 0 {
		b.WriteString("<h4>Port Findings</h4><table><thead><tr><th>Port</th><th>Service</th><th>Category</th><th>Risk</th><th>Common risk</th></tr></thead><tbody>")
		for _, finding := range resp.Findings {
			b.WriteString("<tr><td>")
			b.WriteString(strconv.Itoa(finding.Port))
			b.WriteString("</td><td>")
			b.WriteString(escapedHTMLText(finding.Service))
			b.WriteString("</td><td>")
			b.WriteString(escapedHTMLText(finding.Category))
			b.WriteString("</td><td>")
			b.WriteString(escapedHTMLText(finding.RiskLevel))
			b.WriteString("</td><td>")
			b.WriteString(strconv.FormatBool(finding.CommonRisk))
			b.WriteString("</td></tr>")
		}
		b.WriteString("</tbody></table>")
	}
	if len(resp.Banners) > 0 {
		b.WriteString("<h4>TCP Banners</h4><table><thead><tr><th>Port</th><th>Bytes</th><th>Duration ms</th><th>Error</th><th>Banner</th><th>Raw hex</th></tr></thead><tbody>")
		for _, banner := range resp.Banners {
			errText := strings.TrimSpace(banner.ErrorCode + " " + banner.ErrorMessage)
			b.WriteString("<tr><td>")
			b.WriteString(strconv.Itoa(banner.Port))
			b.WriteString("</td><td>")
			b.WriteString(strconv.Itoa(banner.BytesRead))
			b.WriteString("</td><td>")
			b.WriteString(strconv.FormatInt(banner.DurationMS, 10))
			b.WriteString("</td><td>")
			b.WriteString(escapedHTMLText(errText))
			b.WriteString("</td><td><pre>")
			b.WriteString(escapedHTMLText(banner.Banner))
			b.WriteString("</pre></td><td><pre>")
			b.WriteString(escapedHTMLText(banner.RawHex))
			b.WriteString("</pre></td></tr>")
		}
		b.WriteString("</tbody></table>")
	}
	if len(resp.Fingerprints) > 0 {
		b.WriteString("<h4>Service Fingerprints</h4><table><thead><tr><th>Port</th><th>Service</th><th>Product</th><th>Version</th><th>Confidence</th><th>Evidence</th></tr></thead><tbody>")
		for _, fp := range resp.Fingerprints {
			b.WriteString("<tr><td>")
			b.WriteString(strconv.Itoa(fp.Port))
			b.WriteString("</td><td>")
			b.WriteString(escapedHTMLText(fp.Service))
			b.WriteString("</td><td>")
			b.WriteString(escapedHTMLText(fp.Product))
			b.WriteString("</td><td>")
			b.WriteString(escapedHTMLText(fp.Version))
			b.WriteString("</td><td>")
			b.WriteString(escapedHTMLText(fp.Confidence))
			b.WriteString("</td><td>")
			b.WriteString(escapedHTMLText(strings.Join(fp.Evidence, "; ")))
			b.WriteString("</td></tr>")
		}
		b.WriteString("</tbody></table>")
	}
	if len(resp.UDPProbes) > 0 {
		b.WriteString("<h4>UDP Probes</h4><table><thead><tr><th>Host</th><th>Port</th><th>Status</th><th>Source</th><th>Service</th><th>Sent bytes</th><th>Sent hex</th><th>Response bytes</th><th>Response hex</th><th>Response base64</th><th>Response text</th><th>Duration ms</th><th>Error</th></tr></thead><tbody>")
		for _, probe := range resp.UDPProbes {
			errText := strings.TrimSpace(probe.ErrorCode + " " + probe.ErrorMessage)
			b.WriteString("<tr><td>")
			b.WriteString(escapedHTMLText(probe.Host))
			b.WriteString("</td><td>")
			b.WriteString(strconv.Itoa(probe.Port))
			b.WriteString("</td><td>")
			b.WriteString(escapedHTMLText(probe.Status))
			b.WriteString("</td><td>")
			b.WriteString(escapedHTMLText(probe.Source))
			b.WriteString("</td><td>")
			b.WriteString(escapedHTMLText(probe.Service))
			b.WriteString("</td><td>")
			b.WriteString(strconv.Itoa(probe.SentBytes))
			b.WriteString("</td><td><pre>")
			b.WriteString(escapedHTMLText(probe.SentHex))
			b.WriteString("</pre></td><td>")
			b.WriteString(strconv.Itoa(probe.ResponseBytes))
			b.WriteString("</td><td><pre>")
			b.WriteString(escapedHTMLText(probe.ResponseHex))
			b.WriteString("</pre></td><td><pre>")
			b.WriteString(escapedHTMLText(probe.ResponseBase64))
			b.WriteString("</pre></td><td><pre>")
			b.WriteString(escapedHTMLText(probe.ResponseText))
			b.WriteString("</pre></td><td>")
			b.WriteString(strconv.FormatInt(probe.DurationMS, 10))
			b.WriteString("</td><td>")
			b.WriteString(escapedHTMLText(errText))
			b.WriteString("</td></tr>")
		}
		b.WriteString("</tbody></table>")
	}
}

func renderPortScanHistoryEntryHTML(b *strings.Builder, entry store.PortScanHistoryEntry) {
	b.WriteString("<section class=\"scan-report\" id=\"")
	b.WriteString(escapedHTMLText(entry.ID))
	b.WriteString("\"><h2>Scan ")
	b.WriteString(escapedHTMLText(entry.ID))
	b.WriteString("</h2><table><tbody>")
	writeHTMLSummaryRow(b, "created_at", entry.CreatedAt)
	writeHTMLSummaryRow(b, "target_ip", entry.TargetIP)
	if entry.TargetCIDR != "" {
		writeHTMLSummaryRow(b, "target_cidr", entry.TargetCIDR)
	}
	if entry.TaskID != "" {
		writeHTMLSummaryRow(b, "task_id", entry.TaskID)
	}
	writeHTMLSummaryRow(b, "ports_expr", entry.PortsExpr)
	writeHTMLSummaryRow(b, "include_common", strconv.FormatBool(entry.IncludeCommon))
	writeHTMLSummaryRow(b, "timeout_ms", strconv.Itoa(entry.TimeoutMS))
	writeHTMLSummaryRow(b, "concurrency", strconv.Itoa(entry.Concurrency))
	writeHTMLSummaryRow(b, "open_count", strconv.Itoa(entry.OpenCount))
	writeHTMLSummaryRow(b, "checked_count", strconv.Itoa(entry.CheckedCount))
	writeHTMLSummaryRow(b, "duration_ms", strconv.FormatInt(entry.DurationMS, 10))
	writeHTMLSummaryRow(b, "enhanced", strconv.FormatBool(entry.Enhanced))
	writeHTMLSummaryRow(b, "banner_count", strconv.Itoa(entry.BannerCount))
	writeHTMLSummaryRow(b, "fingerprint_count", strconv.Itoa(entry.FingerprintCount))
	writeHTMLSummaryRow(b, "udp_probe_count", strconv.Itoa(entry.UDPProbeCount))
	writeHTMLSummaryRow(b, "udp_responded_count", strconv.Itoa(entry.UDPRespondedCount))
	if entry.ErrorMessage != "" {
		writeHTMLSummaryRow(b, "error_message", entry.ErrorMessage)
	}
	b.WriteString("</tbody></table>")
	rawResponse := bytes.TrimSpace(entry.Response)
	if entry.TargetCIDR != "" || entry.TaskID != "" {
		var report PortScanCIDRReport
		if len(rawResponse) > 0 && json.Unmarshal(rawResponse, &report) == nil {
			b.WriteString("<h3>CIDR Summary</h3><table><tbody>")
			writeHTMLSummaryRow(b, "network", report.Network)
			writeHTMLSummaryRow(b, "host_count", strconv.Itoa(report.HostCount))
			writeHTMLSummaryRow(b, "completed_hosts", strconv.Itoa(report.CompletedHosts))
			writeHTMLSummaryRow(b, "failed_hosts", strconv.Itoa(report.FailedHosts))
			writeHTMLSummaryRow(b, "open_host_count", strconv.Itoa(report.OpenHostCount))
			writeHTMLSummaryRow(b, "open_port_count", strconv.Itoa(report.OpenPortCount))
			writeHTMLSummaryRow(b, "checked_ports", strconv.Itoa(report.CheckedPorts))
			writeHTMLSummaryRow(b, "duration_ms", strconv.FormatInt(report.DurationMS, 10))
			writeHTMLSummaryRow(b, "banner_count", strconv.Itoa(report.BannerCount))
			writeHTMLSummaryRow(b, "fingerprint_count", strconv.Itoa(report.FingerprintCount))
			writeHTMLSummaryRow(b, "udp_probe_count", strconv.Itoa(report.UDPProbeCount))
			writeHTMLSummaryRow(b, "udp_responded_count", strconv.Itoa(report.UDPRespondedCount))
			b.WriteString("</tbody></table><h3>Host Results</h3><table><thead><tr><th>Host</th><th>Status</th><th>Open ports</th><th>Open count</th><th>Checked</th><th>Duration ms</th><th>Banners</th><th>Fingerprints</th><th>UDP probes</th><th>UDP responded</th><th>Error</th></tr></thead><tbody>")
			for _, hostResult := range report.Results {
				openParts := make([]string, 0, len(hostResult.OpenPorts))
				for _, port := range hostResult.OpenPorts {
					openParts = append(openParts, strconv.Itoa(port))
				}
				errText := strings.TrimSpace(hostResult.ErrorCode + " " + hostResult.ErrorMessage)
				b.WriteString("<tr><td>")
				b.WriteString(escapedHTMLText(hostResult.Host))
				b.WriteString("</td><td>")
				b.WriteString(escapedHTMLText(hostResult.Status))
				b.WriteString("</td><td>")
				b.WriteString(escapedHTMLText(strings.Join(openParts, ", ")))
				b.WriteString("</td><td>")
				b.WriteString(strconv.Itoa(hostResult.OpenCount))
				b.WriteString("</td><td>")
				b.WriteString(strconv.Itoa(hostResult.CheckedCount))
				b.WriteString("</td><td>")
				b.WriteString(strconv.FormatInt(hostResult.DurationMS, 10))
				b.WriteString("</td><td>")
				b.WriteString(strconv.Itoa(hostResult.BannerCount))
				b.WriteString("</td><td>")
				b.WriteString(strconv.Itoa(hostResult.FingerprintCount))
				b.WriteString("</td><td>")
				b.WriteString(strconv.Itoa(hostResult.UDPProbeCount))
				b.WriteString("</td><td>")
				b.WriteString(strconv.Itoa(hostResult.UDPRespondedCount))
				b.WriteString("</td><td>")
				b.WriteString(escapedHTMLText(errText))
				b.WriteString("</td></tr>")
			}
			b.WriteString("</tbody></table>")
			for _, hostResult := range report.Results {
				if hostResult.Response == nil {
					continue
				}
				b.WriteString("<h3>Host ")
				b.WriteString(escapedHTMLText(hostResult.Host))
				b.WriteString("</h3>")
				renderScanResponseHTML(b, hostResult.Response)
			}
		}
	} else if len(rawResponse) > 0 {
		var resp portscan.ScanResponse
		if json.Unmarshal(rawResponse, &resp) == nil {
			renderScanResponseHTML(b, &resp)
		}
	}
	if len(rawResponse) > 0 {
		b.WriteString("<details><summary>Raw response JSON</summary><pre>")
		b.WriteString(escapedHTMLText(prettyJSONText(rawResponse)))
		b.WriteString("</pre></details>")
	}
	b.WriteString("</section>")
}

func renderPortScanHistoryHTML(entries []store.PortScanHistoryEntry) []byte {
	var b strings.Builder
	b.WriteString("<!DOCTYPE html><html lang=\"en\"><head><meta charset=\"utf-8\"><title>Port Scan History Report</title><style>body{font-family:system-ui,sans-serif;margin:24px;line-height:1.45;color:#111}table{border-collapse:collapse;margin:12px 0;width:100%}th,td{border:1px solid #bbb;padding:6px 8px;text-align:left;vertical-align:top;word-break:break-word}pre{white-space:pre-wrap;word-break:break-word;margin:4px 0}section{margin:24px 0;padding-top:12px;border-top:2px solid #333}</style></head><body>")
	b.WriteString("<h1>Port Scan History Report</h1><p>Generated: ")
	b.WriteString(escapedHTMLText(time.Now().UTC().Format(time.RFC3339)))
	b.WriteString(" | Entries: ")
	b.WriteString(strconv.Itoa(len(entries)))
	b.WriteString("</p>")
	b.WriteString("<table><thead><tr><th>ID</th><th>Created</th><th>Target</th><th>CIDR</th><th>Task</th><th>Status</th><th>Open</th><th>Checked</th><th>Duration ms</th><th>Enhanced</th><th>Banners</th><th>Fingerprints</th><th>UDP probes</th><th>UDP responded</th></tr></thead><tbody>")
	for _, entry := range entries {
		status := "success"
		if strings.TrimSpace(entry.ErrorMessage) != "" {
			status = "error"
		}
		b.WriteString("<tr><td>")
		b.WriteString(escapedHTMLText(entry.ID))
		b.WriteString("</td><td>")
		b.WriteString(escapedHTMLText(entry.CreatedAt))
		b.WriteString("</td><td>")
		b.WriteString(escapedHTMLText(entry.TargetIP))
		b.WriteString("</td><td>")
		b.WriteString(escapedHTMLText(entry.TargetCIDR))
		b.WriteString("</td><td>")
		b.WriteString(escapedHTMLText(entry.TaskID))
		b.WriteString("</td><td>")
		b.WriteString(escapedHTMLText(status))
		b.WriteString("</td><td>")
		b.WriteString(strconv.Itoa(entry.OpenCount))
		b.WriteString("</td><td>")
		b.WriteString(strconv.Itoa(entry.CheckedCount))
		b.WriteString("</td><td>")
		b.WriteString(strconv.FormatInt(entry.DurationMS, 10))
		b.WriteString("</td><td>")
		b.WriteString(strconv.FormatBool(entry.Enhanced))
		b.WriteString("</td><td>")
		b.WriteString(strconv.Itoa(entry.BannerCount))
		b.WriteString("</td><td>")
		b.WriteString(strconv.Itoa(entry.FingerprintCount))
		b.WriteString("</td><td>")
		b.WriteString(strconv.Itoa(entry.UDPProbeCount))
		b.WriteString("</td><td>")
		b.WriteString(strconv.Itoa(entry.UDPRespondedCount))
		b.WriteString("</td></tr>")
	}
	b.WriteString("</tbody></table><h2>Report Details</h2>")
	for _, entry := range entries {
		renderPortScanHistoryEntryHTML(&b, entry)
	}
	b.WriteString("</body></html>")
	return []byte(b.String())
}

func portScanHistoryFilterMap(filter store.PortScanHistoryFilter) map[string]any {
	return map[string]any{
		"limit":   filter.Limit,
		"offset":  filter.Offset,
		"query":   filter.Query,
		"status":  filter.Status,
		"mode":    filter.Mode,
		"task_id": filter.TaskID,
		"from":    filter.From,
		"to":      filter.To,
	}
}

func (s *Service) ExportPortScanHistory(ctx context.Context, siteID string, filter store.PortScanHistoryFilter, rawFormat string) (*PortScanHistoryExport, error) {
	format, err := normalizePortScanExportFormat(rawFormat)
	if err != nil {
		return nil, err
	}
	if _, err := s.store.GetSite(ctx, siteID); err != nil {
		return nil, err
	}
	if filter.Limit <= 0 || filter.Limit > store.MaxPortScanHistoryLimit {
		filter.Limit = store.MaxPortScanHistoryLimit
	}
	if filter.Offset < 0 {
		filter.Offset = 0
	}
	entries, err := s.store.ListPortScanHistoryFiltered(ctx, siteID, filter)
	if err != nil {
		return nil, err
	}
	var body []byte
	switch format {
	case "csv":
		body, err = renderPortScanHistoryCSV(entries)
	case "html":
		body = renderPortScanHistoryHTML(entries)
	default:
		document := map[string]any{
			"site_id":     siteID,
			"exported_at": time.Now().UTC().Format(time.RFC3339Nano),
			"count":       len(entries),
			"filter":      portScanHistoryFilterMap(filter),
			"entries":     entries,
		}
		body, err = json.MarshalIndent(document, "", "  ")
	}
	if err != nil {
		return nil, err
	}
	filename := fmt.Sprintf("portscan-history-%s-%s.%s", sanitizeExportFilenamePart(siteID), time.Now().UTC().Format("20060102T150405Z"), format)
	return &PortScanHistoryExport{
		Format:      format,
		Filename:    filename,
		ContentType: portScanExportContentType(format),
		Body:        body,
		Count:       len(entries),
	}, nil
}

func (s *Service) ExportPortScanHistoryEntry(ctx context.Context, siteID, entryID, rawFormat string) (*PortScanHistoryExport, error) {
	format, err := normalizePortScanExportFormat(rawFormat)
	if err != nil {
		return nil, err
	}
	if _, err := s.store.GetSite(ctx, siteID); err != nil {
		return nil, err
	}
	entry, err := s.store.GetPortScanHistory(ctx, siteID, strings.TrimSpace(entryID))
	if err != nil {
		return nil, err
	}
	var body []byte
	switch format {
	case "csv":
		body, err = renderPortScanHistoryCSV([]store.PortScanHistoryEntry{*entry})
	case "html":
		body = renderPortScanHistoryHTML([]store.PortScanHistoryEntry{*entry})
	default:
		body, err = json.MarshalIndent(entry, "", "  ")
	}
	if err != nil {
		return nil, err
	}
	filename := fmt.Sprintf("portscan-report-%s-%s.%s", sanitizeExportFilenamePart(entry.ID), time.Now().UTC().Format("20060102T150405Z"), format)
	return &PortScanHistoryExport{
		Format:      format,
		Filename:    filename,
		ContentType: portScanExportContentType(format),
		Body:        body,
		Count:       1,
	}, nil
}
