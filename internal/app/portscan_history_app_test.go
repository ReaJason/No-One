package app

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"noone/internal/portscan"
	"noone/internal/store"
)

func TestAppPortScanHistoryFiltersRetrievalAndExports(t *testing.T) {
	ctx := context.Background()
	svc := openPSAppService(t)
	site := createPSAppSite(t, svc, "nodejs", nil)

	enhancedResponse := portscan.ScanResponse{
		IP:        "10.0.0.2",
		OpenPorts: []int{443},
		Findings: []portscan.PortFinding{{
			Port: 443, Service: "HTTPS", Category: "web", RiskLevel: "medium", CommonRisk: true,
		}},
		Summary: portscan.ScanSummary{
			TotalRequested: 1, CheckedCount: 1, OpenCount: 1, MediumCount: 1,
			BannerCount: 1, FingerprintCount: 1, UDPProbeCount: 1, UDPRespondedCount: 1,
		},
		Backend:    "net",
		DurationMS: 8,
		Enhanced:   true,
		Banners: []portscan.BannerCapture{{
			Port: 443, Banner: "<b>SSH & banner</b>", RawHex: "3c623e53534820262062616e6e65723c2f623e",
			BytesRead: 18, DurationMS: 1,
		}},
		Fingerprints: []portscan.ServiceFingerprint{{
			Port: 443, Service: "https", Product: "nginx", Version: "1.25", Confidence: "high",
			Evidence: []string{"banner", "<script>alert(1)</script>"},
		}},
		UDPProbes: []portscan.UDPProbeResult{{
			Host: "10.0.0.2", Port: 53, Status: "responded", SentHex: "00010000", SentBytes: 4,
			ResponseHex: "010203", ResponseBase64: "AQID", ResponseBytes: 3,
			ResponseText: `</pre><script>alert("udp")</script>`, Source: "udp", Service: "dns", DurationMS: 7,
		}},
		RespondedUDPPorts: []int{53},
	}
	enhancedRaw, err := json.Marshal(enhancedResponse)
	if err != nil {
		t.Fatalf("marshal enhanced response: %v", err)
	}
	cidrHostResponse := portscan.ScanResponse{
		IP:        "10.0.0.1",
		OpenPorts: []int{22},
		Summary: portscan.ScanSummary{
			TotalRequested: 2, CheckedCount: 2, OpenCount: 1, BannerCount: 1, FingerprintCount: 1,
		},
		Backend:    "net",
		DurationMS: 9,
		Enhanced:   true,
		Banners: []portscan.BannerCapture{{
			Port: 22, Banner: "<img src=x onerror=alert(1)>", RawHex: "3232",
			BytesRead: 29, DurationMS: 2,
		}},
		Fingerprints: []portscan.ServiceFingerprint{{
			Port: 22, Service: "ssh", Product: "OpenSSH", Version: "9.6", Confidence: "high", Evidence: []string{"banner"},
		}},
	}
	cidrReport := PortScanCIDRReport{
		TaskID: "task-1", CIDR: "10.0.0.0/30", Network: "10.0.0.0/30", HostCount: 2,
		CompletedHosts: 2, FailedHosts: 1, OpenHostCount: 1, OpenPortCount: 1,
		CheckedPorts: 3, DurationMS: 25, Enhanced: true, BannerCount: 1, FingerprintCount: 1,
		Results: []PortScanCIDRHostResult{
			{
				Host: "10.0.0.1", Status: "ok", OpenPorts: []int{22}, OpenCount: 1, CheckedCount: 2,
				Backend: "net", DurationMS: 9, Enhanced: true, BannerCount: 1, FingerprintCount: 1,
				Response: &cidrHostResponse,
			},
			{
				Host: "10.0.0.2", Status: "error", CheckedCount: 1, DurationMS: 16,
				ErrorCode: "host_unreachable", ErrorMessage: "dead <script>alert(2)</script>",
			},
		},
	}
	cidrRaw, err := json.Marshal(cidrReport)
	if err != nil {
		t.Fatalf("marshal CIDR report: %v", err)
	}
	seeds := []store.PortScanHistoryEntry{
		{
			ID: "e-basic", SiteID: site.ID, CreatedAt: "2026-02-01T00:00:00Z", TargetIP: "10.0.0.1",
			PortsExpr: "22,80", OpenCount: 1, CheckedCount: 2, DurationMS: 5,
			Response: json.RawMessage(`{"ip":"10.0.0.1","open_ports":[22],"backend":"net","duration_ms":5,"summary":{"total_requested":2,"checked_count":2,"open_count":1}}`),
		},
		{
			ID: "e-enhanced", SiteID: site.ID, CreatedAt: "2026-02-02T00:00:00Z", TargetIP: "10.0.0.2",
			PortsExpr: "443", OpenCount: 1, CheckedCount: 1, DurationMS: 8, Enhanced: true,
			BannerCount: 1, FingerprintCount: 1, UDPProbeCount: 1, UDPRespondedCount: 1, Response: enhancedRaw,
		},
		{
			ID: "e-cidr", SiteID: site.ID, CreatedAt: "2026-02-03T00:00:00Z", TargetIP: "10.0.0.0/30",
			TargetCIDR: "10.0.0.0/30", TaskID: "task-1", PortsExpr: "22-23", IncludeCommon: true,
			OpenCount: 2, CheckedCount: 4, DurationMS: 25, Enhanced: true, BannerCount: 1, FingerprintCount: 1,
			Response: cidrRaw,
		},
		{
			ID: "e-error", SiteID: site.ID, CreatedAt: "2026-02-04T00:00:00Z", TargetIP: "10.0.0.9",
			PortsExpr: "80", CheckedCount: 1, ErrorMessage: "timeout <tag>",
		},
	}
	for _, seed := range seeds {
		if _, err := svc.store.AppendPortScanHistory(ctx, seed, 100); err != nil {
			t.Fatalf("seed history %s: %v", seed.ID, err)
		}
	}

	all, err := svc.ListPortScanHistoryFiltered(ctx, site.ID, store.PortScanHistoryFilter{Limit: 10})
	if err != nil || len(all) != 4 {
		t.Fatalf("ListPortScanHistoryFiltered all len=%d err=%v", len(all), err)
	}
	wantOrder := []string{"e-error", "e-cidr", "e-enhanced", "e-basic"}
	for i, id := range wantOrder {
		if all[i].ID != id {
			t.Fatalf("all[%d]=%s, want %s", i, all[i].ID, id)
		}
	}
	filterCases := []struct {
		name   string
		filter store.PortScanHistoryFilter
		want   []string
	}{
		{name: "success", filter: store.PortScanHistoryFilter{Status: "success"}, want: []string{"e-cidr", "e-enhanced", "e-basic"}},
		{name: "error", filter: store.PortScanHistoryFilter{Status: "error"}, want: []string{"e-error"}},
		{name: "cidr", filter: store.PortScanHistoryFilter{Mode: "cidr"}, want: []string{"e-cidr"}},
		{name: "single", filter: store.PortScanHistoryFilter{Mode: "single"}, want: []string{"e-error", "e-enhanced", "e-basic"}},
		{name: "enhanced", filter: store.PortScanHistoryFilter{Mode: "enhanced"}, want: []string{"e-cidr", "e-enhanced"}},
		{name: "basic", filter: store.PortScanHistoryFilter{Mode: "basic"}, want: []string{"e-error", "e-basic"}},
		{name: "query target", filter: store.PortScanHistoryFilter{Query: "10.0.0.1"}, want: []string{"e-basic"}},
		{name: "query id", filter: store.PortScanHistoryFilter{Query: "e-basic"}, want: []string{"e-basic"}},
		{name: "query task id", filter: store.PortScanHistoryFilter{Query: "task-1"}, want: []string{"e-cidr"}},
		{name: "query ports", filter: store.PortScanHistoryFilter{Query: "22-23"}, want: []string{"e-cidr"}},
		{name: "query error", filter: store.PortScanHistoryFilter{Query: "timeout"}, want: []string{"e-error"}},
		{name: "task id", filter: store.PortScanHistoryFilter{TaskID: "task-1"}, want: []string{"e-cidr"}},
		{name: "from to", filter: store.PortScanHistoryFilter{From: "2026-02-03T00:00:00Z", To: "2026-02-04T00:00:00Z"}, want: []string{"e-error", "e-cidr"}},
		{name: "from to offset", filter: store.PortScanHistoryFilter{From: "2026-02-03T08:00:00+08:00", To: "2026-02-04T08:00:00+08:00"}, want: []string{"e-error", "e-cidr"}},
		{name: "page", filter: store.PortScanHistoryFilter{Limit: 1, Offset: 1}, want: []string{"e-cidr"}},
		{name: "combined", filter: store.PortScanHistoryFilter{Status: "success", Mode: "enhanced", Query: "443"}, want: []string{"e-enhanced"}},
	}
	for _, tc := range filterCases {
		t.Run(tc.name, func(t *testing.T) {
			got, listErr := svc.ListPortScanHistoryFiltered(ctx, site.ID, tc.filter)
			if listErr != nil {
				t.Fatalf("list: %v", listErr)
			}
			if len(got) != len(tc.want) {
				t.Fatalf("got %d entries (%+v), want %v", len(got), got, tc.want)
			}
			for i := range tc.want {
				if got[i].ID != tc.want[i] {
					t.Fatalf("got[%d]=%s, want %s", i, got[i].ID, tc.want[i])
				}
			}
		})
	}
	if _, err := svc.ListPortScanHistoryFiltered(ctx, "missing-site", store.PortScanHistoryFilter{}); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("missing site list err=%v", err)
	}
	entry, err := svc.GetPortScanHistory(ctx, site.ID, " e-cidr ")
	if err != nil || entry.ID != "e-cidr" || entry.TaskID != "task-1" || string(entry.Response) != string(cidrRaw) {
		t.Fatalf("GetPortScanHistory e-cidr = %+v err=%v", entry, err)
	}
	if _, err := svc.GetPortScanHistory(ctx, site.ID, "missing"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("missing history err=%v", err)
	}

	defaultExport, err := svc.ExportPortScanHistory(ctx, site.ID, store.PortScanHistoryFilter{}, "")
	if err != nil {
		t.Fatalf("ExportPortScanHistory default: %v", err)
	}
	if defaultExport.Format != "json" || defaultExport.ContentType != "application/json; charset=utf-8" ||
		defaultExport.Count != 4 || !strings.HasPrefix(defaultExport.Filename, "portscan-history-"+site.ID+"-") ||
		!strings.HasSuffix(defaultExport.Filename, ".json") {
		t.Fatalf("unexpected default export metadata: %+v", defaultExport)
	}
	var document struct {
		SiteID     string         `json:"site_id"`
		ExportedAt string         `json:"exported_at"`
		Count      int            `json:"count"`
		Filter     map[string]any `json:"filter"`
		Entries    []struct {
			ID string `json:"id"`
		} `json:"entries"`
	}
	if err := json.Unmarshal(defaultExport.Body, &document); err != nil {
		t.Fatalf("decode json export: %v", err)
	}
	if document.SiteID != site.ID || document.ExportedAt == "" || document.Count != 4 || len(document.Entries) != 4 ||
		document.Entries[0].ID != "e-error" || psAppNumber(t, document.Filter, "limit") != float64(store.MaxPortScanHistoryLimit) ||
		psAppNumber(t, document.Filter, "offset") != 0 {
		t.Fatalf("unexpected json export document: %+v", document)
	}

	clampedExport, err := svc.ExportPortScanHistory(ctx, site.ID, store.PortScanHistoryFilter{
		Limit: 999, Offset: -4, Status: "success", Query: "10.0.0",
	}, "JSON")
	if err != nil {
		t.Fatalf("Export clamped json: %v", err)
	}
	if clampedExport.Count != 3 || clampedExport.Format != "json" {
		t.Fatalf("unexpected clamped export: %+v", clampedExport)
	}
	if err := json.Unmarshal(clampedExport.Body, &document); err != nil {
		t.Fatalf("decode clamped export: %v", err)
	}
	if psAppNumber(t, document.Filter, "limit") != float64(store.MaxPortScanHistoryLimit) ||
		psAppNumber(t, document.Filter, "offset") != 0 || document.Filter["status"] != "success" ||
		document.Filter["query"] != "10.0.0" || len(document.Entries) != 3 {
		t.Fatalf("unexpected clamped filter document: %+v", document)
	}

	limitedExport, err := svc.ExportPortScanHistory(ctx, site.ID, store.PortScanHistoryFilter{Limit: 1, Offset: 1}, "json")
	if err != nil {
		t.Fatalf("Export limited json: %v", err)
	}
	if err := json.Unmarshal(limitedExport.Body, &document); err != nil || limitedExport.Count != 1 ||
		len(document.Entries) != 1 || document.Entries[0].ID != "e-cidr" {
		t.Fatalf("unexpected limited export count=%d doc=%+v err=%v", limitedExport.Count, document, err)
	}

	csvExport, err := svc.ExportPortScanHistory(ctx, site.ID, store.PortScanHistoryFilter{}, " CSV ")
	if err != nil {
		t.Fatalf("Export CSV: %v", err)
	}
	if csvExport.Format != "csv" || csvExport.ContentType != "text/csv; charset=utf-8" || csvExport.Count != 4 ||
		!strings.HasSuffix(csvExport.Filename, ".csv") {
		t.Fatalf("unexpected csv export metadata: %+v", csvExport)
	}
	reader := csv.NewReader(bytes.NewReader(csvExport.Body))
	records, err := reader.ReadAll()
	if err != nil {
		t.Fatalf("parse csv export: %v", err)
	}
	if len(records) != 5 || len(records[0]) != 21 || len(portScanHistoryCSVHeader) != 21 {
		t.Fatalf("unexpected csv shape rows=%d cols=%d", len(records), len(records[0]))
	}
	for i, header := range portScanHistoryCSVHeader {
		if records[0][i] != header {
			t.Fatalf("csv header[%d]=%q, want %q", i, records[0][i], header)
		}
	}
	csvRows := map[string][]string{}
	for _, row := range records[1:] {
		if len(row) != 21 {
			t.Fatalf("csv row %q has %d columns, want 21", row[0], len(row))
		}
		csvRows[row[0]] = row
	}
	enhancedRow := csvRows["e-enhanced"]
	if len(enhancedRow) < 21 || enhancedRow[3] != "10.0.0.2" || enhancedRow[6] != "success" || enhancedRow[7] != "443" ||
		enhancedRow[14] != "true" || enhancedRow[15] != "1" || enhancedRow[16] != "1" ||
		enhancedRow[17] != "1" || enhancedRow[18] != "1" || !json.Valid([]byte(enhancedRow[20])) {
		t.Fatalf("unexpected enhanced csv row: %#v", enhancedRow)
	}
	errorRow := csvRows["e-error"]
	if len(errorRow) < 21 || errorRow[6] != "error" || errorRow[19] != "timeout <tag>" || errorRow[14] != "false" {
		t.Fatalf("unexpected error csv row: %#v", errorRow)
	}
	cidrRow := csvRows["e-cidr"]
	if len(cidrRow) < 21 || cidrRow[4] != "10.0.0.0/30" || cidrRow[5] != "task-1" || cidrRow[8] != "true" || cidrRow[6] != "success" {
		t.Fatalf("unexpected cidr csv row: %#v", cidrRow)
	}

	htmlExport, err := svc.ExportPortScanHistory(ctx, site.ID, store.PortScanHistoryFilter{}, "html")
	if err != nil {
		t.Fatalf("Export HTML: %v", err)
	}
	if htmlExport.Format != "html" || htmlExport.ContentType != "text/html; charset=utf-8" ||
		htmlExport.Count != 4 || !strings.HasSuffix(htmlExport.Filename, ".html") {
		t.Fatalf("unexpected html export metadata: %+v", htmlExport)
	}
	htmlBody := string(htmlExport.Body)
	if !strings.HasPrefix(htmlBody, "<!DOCTYPE html>") || !strings.Contains(htmlBody, "Port Scan History Report") ||
		!strings.Contains(htmlBody, "Entries: 4") {
		t.Fatalf("unexpected html header: %q", htmlBody[:min(len(htmlBody), 200)])
	}
	for _, id := range []string{"e-basic", "e-enhanced", "e-cidr", "e-error"} {
		if !strings.Contains(htmlBody, `id="`+id+`"`) {
			t.Fatalf("html export missing section for %s", id)
		}
	}
	if strings.Contains(htmlBody, "<script>") || strings.Contains(htmlBody, "<img src=x") {
		t.Fatalf("html export contains unescaped script or img tags")
	}
	for _, escaped := range []string{
		"&lt;script&gt;alert(1)&lt;/script&gt;",
		"&lt;img src=x onerror=alert(1)&gt;",
		"&lt;/pre&gt;&lt;script&gt;alert(&#34;udp&#34;)&lt;/script&gt;",
		"timeout &lt;tag&gt;",
		"dead &lt;script&gt;alert(2)&lt;/script&gt;",
		"&lt;b&gt;SSH &amp; banner&lt;/b&gt;",
	} {
		if !strings.Contains(htmlBody, escaped) {
			t.Fatalf("html export missing escaped content %q", escaped)
		}
	}
	if strings.Count(htmlBody, "Raw response JSON") != 3 {
		t.Fatalf("raw response details count = %d, want 3", strings.Count(htmlBody, "Raw response JSON"))
	}
	if strings.Count(htmlBody, "<h4>TCP Banners</h4>") != 2 {
		t.Fatalf("banner table count = %d, want 2", strings.Count(htmlBody, "<h4>TCP Banners</h4>"))
	}
	if strings.Count(htmlBody, "<h4>UDP Probes</h4>") != 1 {
		t.Fatalf("udp table count = %d, want 1", strings.Count(htmlBody, "<h4>UDP Probes</h4>"))
	}
	extractSection := func(start, end string) string {
		t.Helper()
		startIdx := strings.Index(htmlBody, start)
		if startIdx < 0 {
			t.Fatalf("html export missing section start %q", start)
		}
		rest := htmlBody[startIdx+len(start):]
		endIdx := strings.Index(rest, end)
		if endIdx < 0 {
			t.Fatalf("html export missing section end %q after %q", end, start)
		}
		return rest[:endIdx]
	}
	udpSection := extractSection("<h4>UDP Probes</h4>", "</tbody></table>")
	if strings.Count(udpSection, "<tr><td>") != 1 || strings.Count(udpSection, "<td") != 13 {
		t.Fatalf("udp row structure mismatch: rows=%d cells=%d section=%s",
			strings.Count(udpSection, "<tr><td>"), strings.Count(udpSection, "<td"), udpSection)
	}
	bannerSection := extractSection("<h4>TCP Banners</h4>", "</tbody></table>")
	if strings.Count(bannerSection, "<tr><td>") != 1 || strings.Count(bannerSection, "<td") != 6 {
		t.Fatalf("banner row structure mismatch: rows=%d cells=%d",
			strings.Count(bannerSection, "<tr><td>"), strings.Count(bannerSection, "<td"))
	}
	fingerprintSection := extractSection("<h4>Service Fingerprints</h4>", "</tbody></table>")
	if strings.Count(fingerprintSection, "<tr><td>") != 1 || strings.Count(fingerprintSection, "<td") != 6 {
		t.Fatalf("fingerprint row structure mismatch: rows=%d cells=%d",
			strings.Count(fingerprintSection, "<tr><td>"), strings.Count(fingerprintSection, "<td"))
	}
	hostResultsSection := extractSection("<h3>Host Results</h3>", "</tbody></table>")
	if strings.Count(hostResultsSection, "<tr><td>") != 2 || strings.Count(hostResultsSection, "<td") != 22 {
		t.Fatalf("host results structure mismatch: rows=%d cells=%d",
			strings.Count(hostResultsSection, "<tr><td>"), strings.Count(hostResultsSection, "<td"))
	}
	cidrSummarySection := extractSection("<h3>CIDR Summary</h3>", "</tbody></table>")
	if strings.Count(cidrSummarySection, "<tr><th>open_port_count</th>") != 1 {
		t.Fatalf("cidr summary open_port_count row count = %d, want 1",
			strings.Count(cidrSummarySection, "<tr><th>open_port_count</th>"))
	}
	if !strings.Contains(htmlBody, "<h3>Host 10.0.0.1</h3>") || strings.Contains(htmlBody, "<h3>Host 10.0.0.2</h3>") {
		t.Fatalf("html export per-host response sections mismatch")
	}
	filteredHTML, err := svc.ExportPortScanHistory(ctx, site.ID, store.PortScanHistoryFilter{Status: "error"}, "html")
	if err != nil || filteredHTML.Count != 1 || !strings.Contains(string(filteredHTML.Body), "Entries: 1") ||
		strings.Contains(string(filteredHTML.Body), `id="e-enhanced"`) {
		t.Fatalf("filtered html export mismatch count=%d err=%v", filteredHTML.Count, err)
	}
	if _, err := svc.ExportPortScanHistory(ctx, site.ID, store.PortScanHistoryFilter{}, "xml"); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("invalid export format err=%v, want ErrInvalidInput", err)
	}
	if _, err := svc.ExportPortScanHistory(ctx, "missing-site", store.PortScanHistoryFilter{}, "json"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("missing site export err=%v", err)
	}

	singleJSON, err := svc.ExportPortScanHistoryEntry(ctx, site.ID, " e-enhanced ", "")
	if err != nil {
		t.Fatalf("ExportPortScanHistoryEntry json: %v", err)
	}
	if singleJSON.Format != "json" || singleJSON.ContentType != "application/json; charset=utf-8" || singleJSON.Count != 1 ||
		!strings.Contains(singleJSON.Filename, "portscan-report-e-enhanced-") || !strings.HasSuffix(singleJSON.Filename, ".json") {
		t.Fatalf("unexpected single json metadata: %+v", singleJSON)
	}
	var singleEntry store.PortScanHistoryEntry
	if err := json.Unmarshal(singleJSON.Body, &singleEntry); err != nil || singleEntry.ID != "e-enhanced" ||
		singleEntry.TargetIP != "10.0.0.2" || !singleEntry.Enhanced || singleEntry.BannerCount != 1 {
		t.Fatalf("unexpected single json entry: %+v err=%v", singleEntry, err)
	}
	singleCSV, err := svc.ExportPortScanHistoryEntry(ctx, site.ID, "e-enhanced", "csv")
	if err != nil {
		t.Fatalf("ExportPortScanHistoryEntry csv: %v", err)
	}
	singleRecords, err := csv.NewReader(bytes.NewReader(singleCSV.Body)).ReadAll()
	if err != nil || singleCSV.Count != 1 || len(singleRecords) != 2 || singleRecords[1][0] != "e-enhanced" ||
		!strings.HasSuffix(singleCSV.Filename, ".csv") {
		t.Fatalf("unexpected single csv export: rows=%v meta=%+v err=%v", singleRecords, singleCSV, err)
	}
	singleHTML, err := svc.ExportPortScanHistoryEntry(ctx, site.ID, "e-enhanced", "html")
	if err != nil {
		t.Fatalf("ExportPortScanHistoryEntry html: %v", err)
	}
	singleHTMLBody := string(singleHTML.Body)
	if singleHTML.Count != 1 || !strings.Contains(singleHTMLBody, "Entries: 1") ||
		!strings.Contains(singleHTMLBody, `id="e-enhanced"`) || strings.Contains(singleHTMLBody, "<script>") ||
		!strings.Contains(singleHTMLBody, "&lt;/pre&gt;&lt;script&gt;alert(&#34;udp&#34;)&lt;/script&gt;") ||
		!strings.Contains(singleHTMLBody, "&lt;b&gt;SSH &amp; banner&lt;/b&gt;") ||
		!strings.HasSuffix(singleHTML.Filename, ".html") {
		t.Fatalf("unexpected single html export metadata=%+v body=%q", singleHTML, singleHTMLBody[:min(len(singleHTMLBody), 300)])
	}
	if _, err := svc.ExportPortScanHistoryEntry(ctx, site.ID, "e-enhanced", "xml"); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("single invalid format err=%v, want ErrInvalidInput", err)
	}
	if _, err := svc.ExportPortScanHistoryEntry(ctx, site.ID, "missing", "json"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("single missing entry err=%v", err)
	}
	if _, err := svc.ExportPortScanHistoryEntry(ctx, "missing-site", "e-enhanced", "json"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("single missing site err=%v", err)
	}
}

func TestAppPortScanHistoryExportEmptyAndHTMLOnlyPlain(t *testing.T) {
	ctx := context.Background()
	svc := openPSAppService(t)
	site := createPSAppSite(t, svc, "nodejs", nil)

	emptyJSON, err := svc.ExportPortScanHistory(ctx, site.ID, store.PortScanHistoryFilter{}, "json")
	if err != nil {
		t.Fatalf("empty json export: %v", err)
	}
	var doc struct {
		Count   int               `json:"count"`
		Entries []json.RawMessage `json:"entries"`
	}
	if err := json.Unmarshal(emptyJSON.Body, &doc); err != nil || emptyJSON.Count != 0 || doc.Count != 0 || len(doc.Entries) != 0 {
		t.Fatalf("unexpected empty json export count=%d doc=%+v err=%v", emptyJSON.Count, doc, err)
	}
	emptyCSV, err := svc.ExportPortScanHistory(ctx, site.ID, store.PortScanHistoryFilter{}, "csv")
	if err != nil {
		t.Fatalf("empty csv export: %v", err)
	}
	rows, err := csv.NewReader(bytes.NewReader(emptyCSV.Body)).ReadAll()
	if err != nil || len(rows) != 1 || len(rows[0]) != 21 || emptyCSV.Count != 0 {
		t.Fatalf("unexpected empty csv rows=%v count=%d err=%v", rows, emptyCSV.Count, err)
	}
	emptyHTML, err := svc.ExportPortScanHistory(ctx, site.ID, store.PortScanHistoryFilter{}, "html")
	if err != nil {
		t.Fatalf("empty html export: %v", err)
	}
	if emptyHTML.Count != 0 || !strings.Contains(string(emptyHTML.Body), "Entries: 0") ||
		!strings.Contains(string(emptyHTML.Body), "Report Details") {
		t.Fatalf("unexpected empty html export: %s", string(emptyHTML.Body))
	}
}
