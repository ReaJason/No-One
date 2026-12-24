package integration_test

import (
	"context"
	"strings"
	"testing"

	"noone/internal/app"
	"noone/internal/assets"
	"noone/internal/recon"
)

func assertMatrixReconAllActions(t *testing.T, ctx context.Context, env *testEnv, actor app.Actor, siteID string) {
	t.Helper()
	loaded, err := env.svc.LoadSitePlugin(ctx, actor, siteID, app.LoadSitePluginInput{BuiltinID: assets.PluginIDRecon})
	if err != nil {
		if !strings.Contains(err.Error(), "cache_unsupported") {
			t.Fatalf("LoadSitePlugin(%s): %v", assets.PluginIDRecon, err)
		}
	} else if loaded.PluginID != recon.PluginID || loaded.PluginVer != recon.PluginVer {
		t.Fatalf("LoadSitePlugin(%s) = %+v", assets.PluginIDRecon, loaded)
	}

	invalidResp, err := env.svc.ExecBuiltinPlugin(ctx, actor, siteID, assets.PluginIDRecon, map[string]string{"a": "bogus_action"}, 15000)
	if err != nil || invalidResp == nil {
		t.Fatalf("ExecBuiltinPlugin(net.recon invalid action): resp=%+v err=%v", invalidResp, err)
	}
	if invalidResp.Result["ok"] != "0" || invalidResp.Result["error_code"] != "invalid_action" {
		t.Fatalf("net.recon invalid action result = %+v, want ok=0 error_code=invalid_action", invalidResp.Result)
	}

	closedHost := "127.0.0.1"
	closedPort := 1

	dnsQuery, err := env.svc.ReconDNSQuery(ctx, actor, siteID, recon.DNSQueryRequest{
		Name:       "matrix-recon.invalid",
		RecordType: "A",
		Server:     closedHost,
		ServerPort: closedPort,
		TimeoutMS:  200,
	})
	if err != nil {
		t.Fatalf("ReconDNSQuery: %v", err)
	}
	if dnsQuery.Action != recon.ActionDNSQuery || dnsQuery.RecordType != "A" || strings.TrimSpace(dnsQuery.Status) == "" {
		t.Fatalf("ReconDNSQuery result header unexpected: %+v", dnsQuery)
	}

	dnsBulk, err := env.svc.ReconDNSBulk(ctx, actor, siteID, recon.DNSBulkRequest{
		Names:       recon.StringList{"matrix-recon-1.invalid", "matrix-recon-2.invalid"},
		RecordType:  "A",
		Server:      closedHost,
		ServerPort:  closedPort,
		TimeoutMS:   200,
		Concurrency: 2,
	})
	if err != nil {
		t.Fatalf("ReconDNSBulk: %v", err)
	}
	if dnsBulk.Action != recon.ActionDNSBulk || dnsBulk.Total != 2 || len(dnsBulk.Results) != 2 {
		t.Fatalf("ReconDNSBulk result unexpected: %+v", dnsBulk)
	}

	udpProbe, err := env.svc.ReconUDPProbe(ctx, actor, siteID, recon.UDPProbeRequest{
		Host:       closedHost,
		Port:       closedPort,
		PayloadHex: "00ff",
		TimeoutMS:  200,
		MaxBytes:   256,
	})
	if err != nil {
		t.Fatalf("ReconUDPProbe: %v", err)
	}
	if udpProbe.Action != recon.ActionUDPProbe || strings.TrimSpace(udpProbe.Status) == "" || udpProbe.SentBytes != 2 {
		t.Fatalf("ReconUDPProbe result unexpected: %+v", udpProbe)
	}

	hostReq := recon.HostPortRequest{Host: closedHost, Port: closedPort, TimeoutMS: 200}

	smbProbe, err := env.svc.ReconSMBProbe(ctx, actor, siteID, hostReq)
	if err != nil {
		t.Fatalf("ReconSMBProbe: %v", err)
	}
	if smbProbe.Action != recon.ActionSMBProbe || strings.TrimSpace(smbProbe.Status) == "" {
		t.Fatalf("ReconSMBProbe result unexpected: %+v", smbProbe)
	}

	netbiosProbe, err := env.svc.ReconNetBIOSProbe(ctx, actor, siteID, hostReq)
	if err != nil {
		t.Fatalf("ReconNetBIOSProbe: %v", err)
	}
	if netbiosProbe.Action != recon.ActionNetBIOS || strings.TrimSpace(netbiosProbe.Status) == "" {
		t.Fatalf("ReconNetBIOSProbe result unexpected: %+v", netbiosProbe)
	}

	oxidProbe, err := env.svc.ReconOXIDProbe(ctx, actor, siteID, hostReq)
	if err != nil {
		t.Fatalf("ReconOXIDProbe: %v", err)
	}
	if oxidProbe.Action != recon.ActionOXIDProbe || strings.TrimSpace(oxidProbe.Status) == "" {
		t.Fatalf("ReconOXIDProbe result unexpected: %+v", oxidProbe)
	}

	ms17Probe, err := env.svc.ReconMS17Probe(ctx, actor, siteID, hostReq)
	if err != nil {
		t.Fatalf("ReconMS17Probe: %v", err)
	}
	if ms17Probe.Action != recon.ActionMS17Probe || strings.TrimSpace(ms17Probe.Status) == "" {
		t.Fatalf("ReconMS17Probe result unexpected: %+v", ms17Probe)
	}
}
