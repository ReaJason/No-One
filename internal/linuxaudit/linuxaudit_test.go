package linuxaudit

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"noone/internal/comm/ntlv"
	"noone/internal/comm/sessiontest"
)

func TestDecodeCapabilityMaskExactBits(t *testing.T) {
	zero, err := DecodeCapabilityMask("0000000000000000")
	if err != nil || len(zero) != 0 {
		t.Fatalf("DecodeCapabilityMask(0) = (%v, %v), want empty", zero, err)
	}

	// bit 21 = CAP_SYS_ADMIN (0x200000), bit 39 = CAP_BPF (0x80 << 32), bit 40 = CAP_CHECKPOINT_RESTORE (0x100 << 32)
	// 0x0000018000200000
	caps, err := DecodeCapabilityMask("0000018000200000")
	if err != nil {
		t.Fatalf("DecodeCapabilityMask: %v", err)
	}
	want := []string{"CAP_SYS_ADMIN", "CAP_BPF", "CAP_CHECKPOINT_RESTORE"}
	if !slices.Equal(caps, want) {
		t.Fatalf("decoded caps = %v, want %v", caps, want)
	}

	// Full Linux 5.9+ 41-cap mask: bits 0..40 = 0x000001ffffffffff
	full, err := DecodeCapabilityMask("000001ffffffffff")
	if err != nil {
		t.Fatalf("DecodeCapabilityMask(full): %v", err)
	}
	if len(full) != 41 || full[0] != "CAP_CHOWN" || full[40] != "CAP_CHECKPOINT_RESTORE" {
		t.Fatalf("full cap set mismatch: len=%d first=%q last=%q", len(full), full[0], full[len(full)-1])
	}

	if _, err := DecodeCapabilityMask("not-hex"); err == nil {
		t.Fatal("expected error for invalid hex mask")
	}
	for _, bad := range []string{"0x", "0X", "-1", "+1", "-0x1", "+0x1", "00_01", strings.Repeat("f", maxCapabilityMaskHexDigits+1)} {
		if _, err := DecodeCapabilityMask(bad); err == nil {
			t.Errorf("DecodeCapabilityMask(%q) expected error", bad)
		}
	}
	if got, err := DecodeCapabilityMask("0x0000000000200000"); err != nil || !slices.Equal(got, []string{"CAP_SYS_ADMIN"}) {
		t.Fatalf("DecodeCapabilityMask(0x...200000) = (%v, %v), want [CAP_SYS_ADMIN]", got, err)
	}
}

func TestAnalyzeProcStatusMountsSudoK8sIMDSNoRedaction(t *testing.T) {
	statusSample := `Name:	java
Umask:	0022
State:	S (sleeping)
Pid:	1
PPid:	0
Uid:	0	0	0	0
Gid:	0	0	0	0
Groups:	0 10 999
CapInh:	0000000000000000
CapPrm:	000001ffffffffff
CapEff:	000001ffffffffff
CapBnd:	000001ffffffffff
CapAmb:	0000000000000000
NoNewPrivs:	0
Seccomp:	0
Seccomp_filters:	0
`
	mountInfoSample := `101 88 0:45 / / rw,relatime - overlay overlay rw,lowerdir=/var/lib/docker/overlay2/l,upperdir=/var/lib/docker/overlay2/u
102 101 0:46 / /proc rw,nosuid,nodev,noexec,relatime - proc proc rw
103 101 0:47 / /sys/fs/cgroup rw,relatime - cgroup2 cgroup2 rw
104 101 0:48 /var/run/docker.sock /var/run/docker.sock rw,relatime - tmpfs tmpfs rw
105 101 8:1 /var/log/app\040dir /app/logs rw,relatime - ext4 /dev/sda1 rw
`
	saToken := "eyJhbGciOiJSUzI1NiIsImtpZCI6ImtleS0xIn0.eyJpc3MiOiJrdWJlcm5ldGVzL3NlcnZpY2VhY2NvdW50In0.RAW_SIG_FULL"
	caCert := "-----BEGIN CERTIFICATE-----\nMIIBIjANBgkqhkiG9w0BAQEFAAOCAQ8A\n-----END CERTIFICATE-----"
	sudoersContent := "deploy ALL=(ALL:ALL) NOPASSWD: ALL\nDefaults env_keep += \"LD_PRELOAD\"\n"
	awsCreds := `{"Code":"Success","Type":"AWS-HMAC","AccessKeyId":"ASIAIOSFODNN7EXAMPLE","SecretAccessKey":"wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY","Token":"IQoJb3JpZ2luX2VjEJ//////////wEaCXVzLWVhc3QtMQ==","Expiration":"2026-12-27T01:00:00Z"}`
	userData := "#!/bin/bash\nexport DB_PASS='SuperSecretPlaintext123!'\n"
	rulesReview := `{"status":{"resourceRules":[{"verbs":["get","list","create"],"apiGroups":[""],"resources":["pods/exec","secrets"]},{"verbs":["get"],"apiGroups":[""],"resources":["configmaps"]}]}}`

	rawPayload := map[string]any{
		"action":     "all",
		"elapsed_ms": 145,
		"capabilities": map[string]any{
			"status_raw":  statusSample,
			"dockerenv":   true,
			"cgroup_self": "0::/kubepods/burstable/pod123/cid456",
			"lsm_current": "unconfined",
		},
		"mounts": map[string]any{
			"mountinfo_raw":                 mountInfoSample,
			"dev_node_count":                75,
			"cgroup_release_agent_writable": true,
			"sockets": []map[string]any{
				{"path": "/var/run/docker.sock", "exists": true, "readable": true, "writable": true},
			},
		},
		"suid_sudo": map[string]any{
			"suid_files": []map[string]any{
				{"path": "/usr/bin/find", "mode": "4755", "suid": true, "size": 212000},
				{"path": "/usr/bin/ping", "mode": "4755", "suid": true, "size": 72000},
			},
			"sudoers_raw":   sudoersContent,
			"passwd_raw":    "root:x:0:0:root:/root:/bin/bash\nnobody:x:65534:65534:nobody:/nonexistent:/usr/sbin/nologin\n",
			"ld_so_preload": "/tmp/hook.so",
		},
		"k8s_rbac": map[string]any{
			"detected":                  true,
			"api_host":                  "10.96.0.1",
			"api_port":                  "443",
			"namespace":                 "prod-java",
			"token":                     saToken,
			"ca_crt":                    caCert,
			"api_reachable":             true,
			"version_json":              `{"gitVersion":"v1.31.2"}`,
			"self_subject_rules_review": rulesReview,
			"access_checks": []map[string]any{
				{"resource": "pods", "subresource": "exec", "verb": "create", "namespace": "prod-java", "allowed": true, "reason": "RBAC: allowed"},
			},
		},
		"cloud_imds": map[string]any{
			"probed":           true,
			"provider":         "aws",
			"version":          "v2",
			"reachable":        true,
			"imdsv2_token":     "AQAEAB_IMDSV2_PLAIN_TOKEN",
			"instance_id":      "i-0123456789abcdef0",
			"iam_role":         "eks-node-admin",
			"credentials_json": awsCreds,
			"user_data":        userData,
		},
	}
	rawJSON, err := json.Marshal(rawPayload)
	if err != nil {
		t.Fatal(err)
	}

	report, err := AnalyzePayload(rawJSON, 100)
	if err != nil {
		t.Fatalf("AnalyzePayload: %v", err)
	}
	if report.Summary.OverallRisk != RiskCritical || report.Summary.RiskScore != 100 {
		t.Fatalf("unexpected summary risk: %+v", report.Summary)
	}
	if !report.Capabilities.IsContainer || report.Capabilities.ContainerRuntime != "kubernetes" {
		t.Fatalf("container detection = (%v, %q), want (true, kubernetes)", report.Capabilities.IsContainer, report.Capabilities.ContainerRuntime)
	}
	if !slices.Contains(report.Capabilities.HighRiskCaps, "CAP_SYS_ADMIN") || !slices.Contains(report.Capabilities.HighRiskCaps, "CAP_BPF") {
		t.Fatalf("missing high risk caps in %v", report.Capabilities.HighRiskCaps)
	}
	if !report.Mounts.PrivilegedContainer || len(report.Mounts.SensitiveMounts) < 2 {
		t.Fatalf("mounts analysis mismatch: %+v", report.Mounts)
	}
	if report.Mounts.Entries[4].MountSource != "/dev/sda1" || report.Mounts.Entries[4].MountPoint != "/app/logs" {
		t.Fatalf("mountinfo unescape/parse mismatch: %+v", report.Mounts.Entries[4])
	}
	if len(report.SuidSudo.GTFOBins) != 1 || report.SuidSudo.GTFOBins[0].Path != "/usr/bin/find" {
		t.Fatalf("expected /usr/bin/find as GTFOBin, got %+v", report.SuidSudo.GTFOBins)
	}
	if len(report.SuidSudo.RiskySudoRules) != 2 {
		t.Fatalf("expected 2 risky sudo rules, got %+v", report.SuidSudo.RiskySudoRules)
	}
	if report.K8sRBAC.ClusterVersion != "v1.31.2" || len(report.K8sRBAC.HighRiskAllowed) != 1 {
		t.Fatalf("k8s rbac analysis mismatch: %+v", report.K8sRBAC)
	}

	// Full-Visibility / No-Redaction invariants: every sensitive value must remain completely verbatim.
	if report.K8sRBAC.Token != saToken || report.K8sRBAC.CACrt != caCert {
		t.Fatalf("K8s token/CA cert was modified or redacted")
	}
	if report.SuidSudo.SudoersRaw != sudoersContent {
		t.Fatalf("sudoers content was modified or redacted")
	}
	if len(report.CloudIMDS) != 1 {
		t.Fatalf("expected 1 IMDS entry, got %d", len(report.CloudIMDS))
	}
	imds := report.CloudIMDS[0]
	if imds.AccessKeyID != "ASIAIOSFODNN7EXAMPLE" ||
		imds.SecretAccessKey != "wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY" ||
		imds.SessionToken != "IQoJb3JpZ2luX2VjEJ//////////wEaCXVzLWVhc3QtMQ==" ||
		imds.IMDSv2Token != "AQAEAB_IMDSV2_PLAIN_TOKEN" ||
		imds.UserData != userData {
		t.Fatalf("IMDS credentials/user-data were modified or redacted: %+v", imds)
	}
	if !strings.Contains(report.RawJSON, "SuperSecretPlaintext123!") || !strings.Contains(report.RawJSON, saToken) {
		t.Fatalf("RawJSON dropped plaintext secrets")
	}
}

func TestAuditClientNNEPIntegrationAndGzip(t *testing.T) {
	rawReportJSON := `{"action":"capabilities","elapsed_ms":12,"capabilities":{"status_raw":"CapEff:\t0000000000200000\nUid:\t1000\t1000\t1000\t1000\n","dockerenv":false}}`

	t.Run("plain_data_over_nnep", func(t *testing.T) {
		var capturedArgs map[string]any
		_, sess := sessiontest.NewServer(t, bytes.Repeat([]byte{0x51}, 32), func(_ context.Context, req map[string]any) map[string]any {
			capturedArgs, _ = req["args"].(map[string]any)
			return map[string]any{
				"status":      "ok",
				"runtime":     "java",
				"duration_ms": int64(25),
				"data": map[string]any{
					"ok":   "1",
					"data": []byte(rawReportJSON),
				},
			}
		})
		cli := NewClient(sess, []byte("linux-priv-audit-class"), "LinuxPrivAuditPlugin")
		probeFalse := false
		report, err := cli.Audit(context.Background(), AuditRequest{
			Action:      "capabilities",
			Checks:      []string{"capabilities"},
			TimeoutMS:   5000,
			ProbeK8sAPI: &probeFalse,
		})
		if err != nil {
			t.Fatalf("Client.Audit: %v", err)
		}
		if ntlv.ScalarString(capturedArgs["action"]) != "capabilities" || ntlv.ScalarString(capturedArgs["probe_k8s_api"]) != "0" {
			t.Fatalf("unexpected forwarded args: %+v", capturedArgs)
		}
		if report.Summary.OverallRisk != RiskCritical || !slices.Contains(report.Capabilities.HighRiskCaps, "CAP_SYS_ADMIN") {
			t.Fatalf("unexpected report: %+v", report.Summary)
		}
	})

	t.Run("gzip_compressed_d_payload", func(t *testing.T) {
		var buf bytes.Buffer
		gw := gzip.NewWriter(&buf)
		_, _ = gw.Write([]byte(rawReportJSON))
		_ = gw.Close()
		report, err := DecodeResponseData(map[string]any{
			"ok": "1",
			"z":  "g",
			"d":  buf.Bytes(),
		}, 33)
		if err != nil {
			t.Fatalf("DecodeResponseData(gzip): %v", err)
		}
		if report.DurationMS != 12 || len(report.Capabilities.CapEff) != 1 || report.Capabilities.CapEff[0] != "CAP_SYS_ADMIN" {
			t.Fatalf("unexpected gzip decoded report: %+v", report)
		}
	})

	if _, err := NormalizeAuditRequest(AuditRequest{Action: "bad"}); err == nil {
		t.Fatal("expected invalid_action error")
	} else {
		if ae, ok := errors.AsType[*Error](err); !ok || ae.Code != "invalid_action" {
			t.Fatalf("got %v, want invalid_action", err)
		}
	}
}

func TestDecodeResponseDataOversizedGzipReturnsPayloadTooLarge(t *testing.T) {
	var buf bytes.Buffer
	gw, err := gzip.NewWriterLevel(&buf, gzip.BestSpeed)
	if err != nil {
		t.Fatalf("gzip.NewWriterLevel: %v", err)
	}
	chunk := bytes.Repeat([]byte{'a'}, 64*1024)
	remaining := maxDecompressedAuditBytes + 1
	for remaining > 0 {
		n := min(remaining, len(chunk))
		if _, err := gw.Write(chunk[:n]); err != nil {
			t.Fatalf("gzip write: %v", err)
		}
		remaining -= n
	}
	if err := gw.Close(); err != nil {
		t.Fatalf("gzip close: %v", err)
	}

	_, err = DecodeResponseData(map[string]any{
		"ok": "1",
		"z":  "g",
		"d":  buf.Bytes(),
	}, 10)
	if err == nil {
		t.Fatal("expected payload_too_large error for >32 MiB gzip payload")
	}
	if ae, ok := errors.AsType[*Error](err); !ok || ae.Code != "payload_too_large" {
		t.Fatalf("got error %v, want *Error with Code=payload_too_large", err)
	}
}

func TestIsGTFOBinVersionedInterpreterMatching(t *testing.T) {
	trueCases := []string{
		"/usr/bin/python3",
		"/usr/bin/python3.11",
		"/usr/bin/python3.12",
		"/usr/bin/php8.2",
		"/usr/bin/lua5.4",
		"/usr/bin/perl5.36",
		"/usr/bin/node20",
		"/usr/bin/node-20",
		"/usr/bin/lua.5",
	}
	for _, p := range trueCases {
		if !IsGTFOBin(p) {
			t.Errorf("IsGTFOBin(%q) = false, want true", p)
		}
	}

	falseCases := []string{
		"/usr/bin/node_exporter",
		"/usr/bin/nodetool",
		"/usr/bin/luac",
		"/usr/bin/phpize",
		"/usr/bin/rubyfmt",
		"/usr/bin/node-exporter",
		"/usr/bin/php.ini",
	}
	for _, p := range falseCases {
		if IsGTFOBin(p) {
			t.Errorf("IsGTFOBin(%q) = true, want false", p)
		}
	}
}

func TestAnalyzeSuidSudoCommentsAliasesAndNoAuthenticate(t *testing.T) {
	sudoers := strings.Join([]string{
		"# Full comment with NOPASSWD: ALL",
		"root ALL=(ALL:ALL) ALL # NOPASSWD: ALL",
		"alice ALL=(root) /usr/bin/id # NOPASSWD: ALL",
		"Defaults authenticate # !authenticate",
		"Cmnd_Alias NOPASSWD_CMDS = /usr/bin/systemctl restart app",
		"cmnd_alias\tALL_OPS = (ALL) ALL",
		"User_Alias NOPASSWD_USERS = alice",
		"Runas_Alias NOPASSWD_RUNAS = root",
		"Host_Alias NOPASSWD_HOSTS = ALL",
		"Defaults !authenticate # allow passwordless sudo",
		`Defaults env_keep += "LD_PRELOAD#keep" # trailing comment`,
	}, "\n")

	res, findings := AnalyzeSuidSudo(&RawSuidSudoPayload{
		SudoersRaw: sudoers,
	})
	if res == nil {
		t.Fatal("AnalyzeSuidSudo returned nil")
	}
	if len(res.RiskySudoRules) != 2 {
		t.Fatalf("expected 2 risky sudo rules, got %d: %+v", len(res.RiskySudoRules), res.RiskySudoRules)
	}
	first := res.RiskySudoRules[0]
	if !first.NoPasswd || first.RawLine != "Defaults !authenticate" {
		t.Fatalf("unexpected first rule: %+v", first)
	}
	second := res.RiskySudoRules[1]
	if !slices.Equal(second.EnvKeep, []string{"LD_PRELOAD"}) || second.RawLine != `Defaults env_keep += "LD_PRELOAD#keep"` {
		t.Fatalf("unexpected second rule: %+v", second)
	}
	if len(findings) != 2 || findings[0].Severity != RiskHigh || findings[1].Severity != RiskHigh {
		t.Fatalf("unexpected findings: %+v", findings)
	}
}
