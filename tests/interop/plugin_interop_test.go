//go:build interop

package interop

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"noone/internal/nnep"
)

// PluginStepFrame is a single deterministic NNEP request frame in a cross-language plugin test plan.
type PluginStepFrame struct {
	Name    string `json:"name"`
	WireHex string `json:"wire_hex"`
}

// PluginInteropFixture contains all request frames for one target runtime.
type PluginInteropFixture struct {
	RuntimeFamily  string            `json:"runtime_family"`
	PSKHex         string            `json:"psk_hex"`
	TimestampUnix  uint32            `json:"timestamp_unix"`
	Steps          []PluginStepFrame `json:"steps"`
	EphemeralSteps []PluginStepFrame `json:"ephemeral_steps,omitempty"`
}

// PluginInteropOutput records the wire responses produced by a target runtime.
type PluginInteropOutput struct {
	RuntimeName         string            `json:"runtime_name"`
	Responses           map[string]string `json:"responses"`
	EphemeralResponses  map[string]string `json:"ephemeral_responses,omitempty"`
	DeltaHandshakeHex   string            `json:"delta_handshake_hex,omitempty"`
	DegradedDiagRespHex string            `json:"degraded_diag_resp_hex,omitempty"`
}

const (
	testSecretEnvKey = "TEST_DB_SECRET"
	testSecretEnvVal = "super-secret-password-999"
)

func buildRuntimePluginFixture(t *testing.T, family string, kvV1, kvV2, faultThrow, faultBadAbi, diagPayload, timeoutPayload []byte, includeEphemeral bool) PluginInteropFixture {
	t.Helper()
	_, keys, err := nnep.BuildDeterministicFixture()
	if err != nil {
		t.Fatalf("BuildDeterministicFixture: %v", err)
	}
	psk := make([]byte, nnep.KeySize)
	for i := 0; i < nnep.KeySize; i++ {
		psk[i] = byte(0x40 + i)
	}
	now := uint32(1796800000)

	var stepIdx byte = 1
	pack := func(name string, kv map[string][]byte) PluginStepFrame {
		var nonce [nnep.NonceSize]byte
		nonce[0] = byte(now >> 24)
		nonce[1] = byte(now >> 16)
		nonce[2] = byte(now >> 8)
		nonce[3] = byte(now)
		for i := 4; i < nnep.NonceSize; i++ {
			nonce[i] = stepIdx + byte(i)
		}
		stepIdx++
		wire, err := nnep.PackFrame(keys, false, kv, now, &nonce)
		if err != nil {
			t.Fatalf("PackFrame(%s/%s): %v", family, name, err)
		}
		return PluginStepFrame{Name: name, WireHex: hex.EncodeToString(wire)}
	}

	echoMsg := append([]byte("无名 P0 插件测试 "), 0x00, 0x01, 0xfe, 0xff)
	echoArgs := map[string][]byte{"msg": echoMsg}
	mustExec := func(r nnep.PluginExecRequest) map[string][]byte {
		kv, err := nnep.EncodePluginExecKV(r)
		if err != nil {
			t.Fatalf("EncodePluginExecKV: %v", err)
		}
		return kv
	}

	badSha := append([]byte(nil), nnep.ComputePluginSHA256(kvV1)...)
	badSha[0] ^= 0xff

	steps := []PluginStepFrame{
		pack("stageless_echo", mustExec(nnep.PluginExecRequest{PluginID: "test.kv_echo", PluginVer: "1.0", Payload: kvV1, Cache: false, Args: echoArgs})),
		pack("list_after_stageless", nnep.EncodePluginListKV()),
		pack("load_v1", nnep.EncodePluginLoadKV(nnep.PluginLoadRequest{PluginID: "test.kv_echo", PluginVer: "1.0", Payload: kvV1})),
		pack("load_v1_idempotent", nnep.EncodePluginLoadKV(nnep.PluginLoadRequest{PluginID: "test.kv_echo", PluginVer: "1.0", Payload: kvV1})),
		pack("exec_v1_first", mustExec(nnep.PluginExecRequest{PluginID: "test.kv_echo", PluginVer: "1.0", Args: echoArgs})),
		pack("exec_v1_second", mustExec(nnep.PluginExecRequest{PluginID: "test.kv_echo", PluginVer: "1.0", Args: echoArgs})),
		pack("exec_ver_mismatch", mustExec(nnep.PluginExecRequest{PluginID: "test.kv_echo", PluginVer: "9.9", Args: echoArgs})),
		pack("hot_reload_v2", nnep.EncodePluginLoadKV(nnep.PluginLoadRequest{PluginID: "test.kv_echo", PluginVer: "2.0", Payload: kvV2})),
		pack("exec_v2", mustExec(nnep.PluginExecRequest{PluginID: "test.kv_echo", PluginVer: "2.0", Args: echoArgs})),
		pack("list_after_v2", nnep.EncodePluginListKV()),
		pack("unload_v2", nnep.EncodePluginUnloadKV("test.kv_echo")),
		pack("exec_after_unload", mustExec(nnep.PluginExecRequest{PluginID: "test.kv_echo"})),
		pack("fault_digest_mismatch", nnep.EncodePluginLoadKV(nnep.PluginLoadRequest{PluginID: "test.bad_sha", PluginVer: "1.0", Payload: kvV1, SHA256: badSha})),
		pack("fault_invalid_id", nnep.EncodePluginLoadKV(nnep.PluginLoadRequest{PluginID: "../bad", PluginVer: "1.0", Payload: kvV1})),
		pack("fault_throw", mustExec(nnep.PluginExecRequest{PluginID: "fault.throw", PluginVer: "1.0", Payload: faultThrow, Cache: false})),
		pack("fault_bad_abi", mustExec(nnep.PluginExecRequest{PluginID: "fault.bad_abi", PluginVer: "1.0", Payload: faultBadAbi, Cache: false})),
		pack("ping_after_fault", map[string][]byte{"op": []byte("ping")}),
		pack("diag_load_exec_basic", mustExec(nnep.PluginExecRequest{
			PluginID:  nnep.DiagPluginID,
			PluginVer: nnep.DiagPluginVersion,
			Payload:   diagPayload,
			Cache:     true,
			Args:      nnep.EncodeProbeArgsKV(nnep.ProbeArgs{Scope: nnep.ProbeScopeBasic}),
		})),
		pack("diag_exec_handshake", mustExec(nnep.PluginExecRequest{
			PluginID:  nnep.DiagPluginID,
			PluginVer: nnep.DiagPluginVersion,
			Args:      nnep.EncodeProbeArgsKV(nnep.ProbeArgs{Scope: nnep.ProbeScopeHandshake}),
		})),
		pack("diag_exec_full", mustExec(nnep.PluginExecRequest{
			PluginID:  nnep.DiagPluginID,
			PluginVer: nnep.DiagPluginVersion,
			Args:      nnep.EncodeProbeArgsKV(nnep.ProbeArgs{Scope: nnep.ProbeScopeFull}),
		})),
		pack("diag_exec_custom", mustExec(nnep.PluginExecRequest{
			PluginID:  nnep.DiagPluginID,
			PluginVer: nnep.DiagPluginVersion,
			Args:      nnep.EncodeProbeArgsKV(nnep.ProbeArgs{Scope: nnep.ProbeScopeCustom, Sections: []string{"memory", "process"}}),
		})),
		pack("unload_all", nnep.EncodePluginUnloadKV("*")),
	}

	// Verify strict LRU eviction at MAX_CACHED_PLUGINS (16) + 1 across all Staging-capable runtimes
	for i := 0; i < nnep.DefaultMaxCachedPlugin+1; i++ {
		pid := fmt.Sprintf("lru.p%02d", i)
		steps = append(steps, pack(fmt.Sprintf("lru_load_%02d", i), nnep.EncodePluginLoadKV(nnep.PluginLoadRequest{
			PluginID:  pid,
			PluginVer: "1.0",
			Payload:   kvV1,
		})))
	}
	steps = append(steps,
		pack("lru_list_after_17", nnep.EncodePluginListKV()),
		pack("lru_evicted_miss", mustExec(nnep.PluginExecRequest{PluginID: "lru.p00"})),
		pack("lru_cleanup", nnep.EncodePluginUnloadKV("*")),
	)

	if len(timeoutPayload) > 0 {
		steps = append(steps, pack("fault_timeout", mustExec(nnep.PluginExecRequest{
			PluginID:  "fault.timeout",
			PluginVer: "1.0",
			Payload:   timeoutPayload,
			Cache:     false,
			TimeoutMS: 80,
		})))
	}

	var ephSteps []PluginStepFrame
	if includeEphemeral {
		ephSteps = []PluginStepFrame{
			pack("eph_list", nnep.EncodePluginListKV()),
			pack("eph_load_rejected", nnep.EncodePluginLoadKV(nnep.PluginLoadRequest{PluginID: "test.kv_echo", PluginVer: "1.0", Payload: kvV1})),
			pack("eph_stageless_diag", mustExec(nnep.PluginExecRequest{
				PluginID:  nnep.DiagPluginID,
				PluginVer: nnep.DiagPluginVersion,
				Payload:   diagPayload,
				Cache:     false,
				Args:      nnep.EncodeProbeArgsKV(nnep.ProbeArgs{Scope: nnep.ProbeScopeBasic}),
			})),
		}
	}

	return PluginInteropFixture{
		RuntimeFamily:  family,
		PSKHex:         hex.EncodeToString(psk),
		TimestampUnix:  now,
		Steps:          steps,
		EphemeralSteps: ephSteps,
	}
}

func TestGeneratePluginFixtures(t *testing.T) {
	distPlugins := filepath.Join(repoRoot(), "internal", "assets", "dist", "plugins")
	testPlugins := filepath.Join(interopWorkDir(), "test-plugins")
	outDir := testdataDir()
	if err := os.MkdirAll(outDir, 0755); err != nil {
		t.Fatalf("mkdir testdata: %v", err)
	}
	mustRead := func(dir, name string) []byte {
		b, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatalf("read %s/%s: %v", dir, name, err)
		}
		return b
	}

	// Java fixtures
	javaFix := buildRuntimePluginFixture(t, "java",
		mustRead(testPlugins, "KvEchoV1.class"), mustRead(testPlugins, "KvEchoV2.class"),
		mustRead(testPlugins, "FaultThrowPlugin.class"), mustRead(testPlugins, "FaultBadAbiPlugin.class"),
		mustRead(distPlugins, "DiagSysInfoPlugin.class"), nil, false,
	)
	if err := nnep.WriteJSONFile(filepath.Join(outDir, "plugin_fixture_java.json"), javaFix); err != nil {
		t.Fatalf("write java fixture: %v", err)
	}

	// .NET fixtures
	dotnetFix := buildRuntimePluginFixture(t, "dotnet",
		mustRead(testPlugins, "KvEchoV1.dll"), mustRead(testPlugins, "KvEchoV2.dll"),
		mustRead(testPlugins, "FaultThrow.dll"), mustRead(testPlugins, "FaultBadAbi.dll"),
		mustRead(distPlugins, "DiagSysInfoPlugin.dll"), nil, false,
	)
	if err := nnep.WriteJSONFile(filepath.Join(outDir, "plugin_fixture_dotnet.json"), dotnetFix); err != nil {
		t.Fatalf("write dotnet fixture: %v", err)
	}

	// PHP fixtures (inline PHP 5.3-compatible closure test plugins + real diag_sys_info.php)
	phpV1 := []byte(`<?php $n = 0; return function ($a, $args) use (&$n) { if ($a === 'close') { $n = 0; return null; } $n++; $o = array('ver' => '1.0', 'invocations' => (string)$n); if (isset($args['msg'])) $o['echo_msg'] = $args['msg']; return $o; };`)
	phpV2 := []byte(`<?php $n = 0; return function ($a, $args) use (&$n) { if ($a === 'close') { $n = 0; return null; } $n++; $o = array('ver' => '2.0', 'invocations' => (string)$n); if (isset($args['msg'])) $o['echo_msg'] = $args['msg']; return $o; };`)
	phpThrow := []byte(`<?php return function ($a, $args) { if ($a === 'exec') throw new RuntimeException('simulated php crash'); return array(); };`)
	phpBadAbi := []byte(`<?php return function ($a, $args) { return 'not-an-array'; };`)
	phpFix := buildRuntimePluginFixture(t, "php", phpV1, phpV2, phpThrow, phpBadAbi, mustRead(distPlugins, "diag_sys_info.php"), nil, true)
	if err := nnep.WriteJSONFile(filepath.Join(outDir, "plugin_fixture_php.json"), phpFix); err != nil {
		t.Fatalf("write php fixture: %v", err)
	}

	// Node.js fixtures
	nodeV1 := []byte(`let n = 0; module.exports = { exec(a) { n++; const o = { ver: '1.0', invocations: String(n) }; if (a.msg) o.echo_msg = a.msg; return o; }, close() { n = 0; } };`)
	nodeV2 := []byte(`let n = 0; module.exports = { exec(a) { n++; const o = { ver: '2.0', invocations: String(n) }; if (a.msg) o.echo_msg = a.msg; return o; }, close() { n = 0; } };`)
	nodeThrow := []byte(`module.exports = function () { throw new Error('simulated node crash'); };`)
	nodeBadAbi := []byte(`module.exports = function () { return Promise.resolve({ ok: '1' }); };`)
	nodeTimeout := []byte(`module.exports = function () { while (true) {} };`)
	nodeFix := buildRuntimePluginFixture(t, "node", nodeV1, nodeV2, nodeThrow, nodeBadAbi, mustRead(distPlugins, "diag_sys_info.js"), nodeTimeout, false)
	if err := nnep.WriteJSONFile(filepath.Join(outDir, "plugin_fixture_node.json"), nodeFix); err != nil {
		t.Fatalf("write node fixture: %v", err)
	}

	// Classic ASP ES3 fixtures
	aspV1 := []byte(`if (action === "close") { return true; } if (action !== "exec") { return false; } if (typeof this._c !== "number") this._c = 0; this._c++; ctx.put("ver", "1.0"); ctx.put("invocations", "" + this._c); var m = ctx.get("msg"); if (m !== null) ctx.put("echo_msg", m); return true;`)
	aspV2 := []byte(`if (action === "close") { return true; } if (action !== "exec") { return false; } if (typeof this._c2 !== "number") this._c2 = 0; this._c2++; ctx.put("ver", "2.0"); ctx.put("invocations", "" + this._c2); var m = ctx.get("msg"); if (m !== null) ctx.put("echo_msg", m); return true;`)
	aspThrow := []byte(`if (action === "exec") { throw new Error("simulated asp crash"); } return true;`)
	aspBadAbi := []byte(`return false;`)
	aspFix := buildRuntimePluginFixture(t, "asp", aspV1, aspV2, aspThrow, aspBadAbi, mustRead(distPlugins, "diag_sys_info.asp.js"), nil, true)
	if err := nnep.WriteJSONFile(filepath.Join(outDir, "plugin_fixture_asp.json"), aspFix); err != nil {
		t.Fatalf("write asp fixture: %v", err)
	}
}

func verifyPluginOutput(t *testing.T, path, wantLang, wantCacheMode string, expectTimeout, expectEphemeral bool) {
	t.Helper()
	raw, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		if strictInteropMode() {
			t.Fatalf("required plugin interop output file %s not generated (NOONE_STRICT_INTEROP=1)", path)
		}
		t.Skipf("plugin output file %s not generated yet", path)
		return
	}
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	var out PluginInteropOutput
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("unmarshal %s: %v", path, err)
	}

	fix, keys, err := nnep.BuildDeterministicFixture()
	if err != nil {
		t.Fatalf("BuildDeterministicFixture: %v", err)
	}
	now := fix.TimestampUnix

	unpack := func(m map[string]string, step string) map[string][]byte {
		h, ok := m[step]
		if !ok || h == "" {
			t.Fatalf("[%s] missing response for step %q", out.RuntimeName, step)
		}
		wire, err := hex.DecodeString(h)
		if err != nil {
			t.Fatalf("[%s] hex decode %s: %v", out.RuntimeName, step, err)
		}
		_, kv, err := nnep.UnpackFrame(keys, true, wire, now)
		if err != nil {
			t.Fatalf("[%s] UnpackFrame %s: %v", out.RuntimeName, step, err)
		}
		return kv
	}

	wantEchoMsg := append([]byte("无名 P0 插件测试 "), 0x00, 0x01, 0xfe, 0xff)

	// 1. Stageless execution + empty cache verification
	rStageless, err := nnep.DecodePluginExecKV(unpack(out.Responses, "stageless_echo"))
	if err != nil {
		t.Fatalf("[%s] stageless_echo: %v", out.RuntimeName, err)
	}
	if rStageless.CacheHit || string(rStageless.Result["ver"]) != "1.0" || !bytes.Equal(rStageless.Result["echo_msg"], wantEchoMsg) {
		t.Fatalf("[%s] stageless_echo mismatch: %+v", out.RuntimeName, rStageless)
	}
	l0, err := nnep.DecodePluginListKV(unpack(out.Responses, "list_after_stageless"))
	if err != nil || l0.CacheCount != 0 || l0.CacheMode != wantCacheMode {
		t.Fatalf("[%s] list_after_stageless mismatch: %+v err=%v", out.RuntimeName, l0, err)
	}

	// 2. Staging load + idempotent reload + stateful 2x exec + version mismatch
	ld1, err := nnep.DecodePluginLoadKV(unpack(out.Responses, "load_v1"))
	if err != nil || ld1.AlreadyLoaded {
		t.Fatalf("[%s] load_v1: %+v err=%v", out.RuntimeName, ld1, err)
	}
	ld1Again, err := nnep.DecodePluginLoadKV(unpack(out.Responses, "load_v1_idempotent"))
	if err != nil || !ld1Again.AlreadyLoaded {
		t.Fatalf("[%s] load_v1_idempotent expected already_loaded=true: %+v err=%v", out.RuntimeName, ld1Again, err)
	}
	ex1, err := nnep.DecodePluginExecKV(unpack(out.Responses, "exec_v1_first"))
	if err != nil || !ex1.CacheHit || string(ex1.Result["ver"]) != "1.0" || string(ex1.Result["invocations"]) != "1" || !bytes.Equal(ex1.Result["echo_msg"], wantEchoMsg) {
		t.Fatalf("[%s] exec_v1_first mismatch: %+v err=%v", out.RuntimeName, ex1, err)
	}
	ex2, err := nnep.DecodePluginExecKV(unpack(out.Responses, "exec_v1_second"))
	if err != nil || !ex2.CacheHit || string(ex2.Result["invocations"]) != "2" {
		t.Fatalf("[%s] exec_v1_second expected invocations=2: %+v err=%v", out.RuntimeName, ex2, err)
	}
	assertPluginErr(t, out.RuntimeName, "exec_ver_mismatch", unpack(out.Responses, "exec_ver_mismatch"), nnep.ErrCodePluginVersionMismatch)

	// 3. Hot-reload v1 -> v2 (same class/plugin name) + list + unload + miss
	ld2, err := nnep.DecodePluginLoadKV(unpack(out.Responses, "hot_reload_v2"))
	if err != nil || ld2.AlreadyLoaded || ld2.PluginVer != "2.0" {
		t.Fatalf("[%s] hot_reload_v2: %+v err=%v", out.RuntimeName, ld2, err)
	}
	exV2, err := nnep.DecodePluginExecKV(unpack(out.Responses, "exec_v2"))
	if err != nil || !exV2.CacheHit || string(exV2.Result["ver"]) != "2.0" || string(exV2.Result["invocations"]) != "1" {
		t.Fatalf("[%s] exec_v2 mismatch: %+v err=%v", out.RuntimeName, exV2, err)
	}
	l2, err := nnep.DecodePluginListKV(unpack(out.Responses, "list_after_v2"))
	if err != nil || l2.CacheCount != 1 || len(l2.Plugins) != 1 || l2.Plugins[0].PluginVer != "2.0" || l2.Plugins[0].Hits != 1 {
		t.Fatalf("[%s] list_after_v2 mismatch: %+v err=%v", out.RuntimeName, l2, err)
	}
	un, err := nnep.DecodePluginUnloadKV(unpack(out.Responses, "unload_v2"))
	if err != nil || un.Unloaded != 1 {
		t.Fatalf("[%s] unload_v2 mismatch: %+v err=%v", out.RuntimeName, un, err)
	}
	assertPluginErr(t, out.RuntimeName, "exec_after_unload", unpack(out.Responses, "exec_after_unload"), nnep.ErrCodePluginNotFound)

	// 4. Security & fault isolation checks
	assertPluginErr(t, out.RuntimeName, "fault_digest_mismatch", unpack(out.Responses, "fault_digest_mismatch"), nnep.ErrCodeDigestMismatch)
	assertPluginErr(t, out.RuntimeName, "fault_invalid_id", unpack(out.Responses, "fault_invalid_id"), nnep.ErrCodeInvalidPluginID)
	assertPluginErr(t, out.RuntimeName, "fault_throw", unpack(out.Responses, "fault_throw"), nnep.ErrCodeExecFailed)
	assertPluginErr(t, out.RuntimeName, "fault_bad_abi", unpack(out.Responses, "fault_bad_abi"), nnep.ErrCodeABIMismatch)
	pingKV := unpack(out.Responses, "ping_after_fault")
	if string(pingKV["status"]) != "ok" || string(pingKV["pong"]) != "1" {
		t.Fatalf("[%s] connector did not survive plugin fault: %v", out.RuntimeName, pingKV)
	}
	if expectTimeout {
		assertPluginErr(t, out.RuntimeName, "fault_timeout", unpack(out.Responses, "fault_timeout"), nnep.ErrCodeExecTimeout)
	}

	// 5. Real diag.sys_info v1.0 execution (1-RTT basic -> cached handshake -> cached full -> cached custom)
	dBasicExec, err := nnep.DecodePluginExecKV(unpack(out.Responses, "diag_load_exec_basic"))
	if err != nil || dBasicExec.CacheHit {
		t.Fatalf("[%s] diag_load_exec_basic: %+v err=%v", out.RuntimeName, dBasicExec, err)
	}
	dBasic, err := nnep.ParseAndValidateSysInfo(dBasicExec.Result, nnep.ParseDiagOptions{Scope: nnep.ProbeScopeBasic, DurationMS: dBasicExec.DurationMS})
	if err != nil {
		t.Fatalf("[%s] invalid basic snapshot: %v", out.RuntimeName, err)
	}
	snapBasic := dBasic.Snapshot
	if snapBasic.Runtime.Language != wantLang {
		t.Fatalf("[%s] runtime.language=%q want %q", out.RuntimeName, snapBasic.Runtime.Language, wantLang)
	}
	// Verify cross-language canonical capabilities_hash matches Go ComputeCapabilitiesHash
	wantCapHash := nnep.ComputeCapabilitiesHash(snapBasic.Capabilities)
	if snapBasic.Capabilities.CapabilitiesHash != wantCapHash {
		t.Fatalf("[%s] capabilities_hash parity mismatch: plugin=%s go=%s caps=%+v",
			out.RuntimeName, snapBasic.Capabilities.CapabilitiesHash, wantCapHash, snapBasic.Capabilities)
	}
	if snapBasic.Env["APP_ENV"] != "lab-isolated" || snapBasic.Env[testSecretEnvKey] != testSecretEnvVal {
		t.Fatalf("[%s] expected full diagnostic environment including %s, got env=%+v", out.RuntimeName, testSecretEnvKey, snapBasic.Env)
	}
	if wantLang == "java" {
		if snapBasic.Properties["java.version"] == "" || snapBasic.Properties["os.name"] == "" {
			t.Fatalf("[%s] expected Java system properties in basic snapshot, got properties=%+v", out.RuntimeName, snapBasic.Properties)
		}
	}

	// Verify downstream projections (EndpointContext, LLMCompactView <= 2048B, LegacySnapshot)
	epCtx := nnep.BuildEndpointContext(snapBasic)
	if epCtx.Language != wantLang || epCtx.CapabilitiesHash != wantCapHash || epCtx.PathSeparator == "" {
		t.Fatalf("[%s] invalid EndpointContext projection: %+v", out.RuntimeName, epCtx)
	}
	compact, err := nnep.BuildLLMCompactView(snapBasic, 2048)
	if err != nil || len(compact) == 0 || len(compact) > 2048 {
		t.Fatalf("[%s] invalid LLMCompactView: len=%d err=%v", out.RuntimeName, len(compact), err)
	}
	legacy := nnep.ToLegacySnapshot(snapBasic)
	if legacy.Runtime != wantLang || legacy.Major < 1 {
		t.Fatalf("[%s] invalid LegacySnapshot: %+v", out.RuntimeName, legacy)
	}

	// Handshake scope
	dHsExec, err := nnep.DecodePluginExecKV(unpack(out.Responses, "diag_exec_handshake"))
	if err != nil || !dHsExec.CacheHit {
		t.Fatalf("[%s] diag_exec_handshake: %+v err=%v", out.RuntimeName, dHsExec, err)
	}
	dHs, err := nnep.ParseAndValidateSysInfo(dHsExec.Result, nnep.ParseDiagOptions{Scope: nnep.ProbeScopeHandshake, DurationMS: dHsExec.DurationMS})
	if err != nil || dHs.Snapshot.Meta.ProbeScope != nnep.ProbeScopeHandshake || dHs.Snapshot.Memory != nil || dHs.CapabilitiesHash != wantCapHash || len(dHs.Snapshot.Properties) != 0 {
		t.Fatalf("[%s] handshake scope check failed: err=%v snap=%+v", out.RuntimeName, err, dHs)
	}

	// Full scope
	dFullExec, err := nnep.DecodePluginExecKV(unpack(out.Responses, "diag_exec_full"))
	if err != nil || !dFullExec.CacheHit {
		t.Fatalf("[%s] diag_exec_full: %+v err=%v", out.RuntimeName, dFullExec, err)
	}
	dFull, err := nnep.ParseAndValidateSysInfo(dFullExec.Result, nnep.ParseDiagOptions{Scope: nnep.ProbeScopeFull, DurationMS: dFullExec.DurationMS})
	if err != nil || dFull.Snapshot.Meta.ProbeScope != nnep.ProbeScopeFull {
		t.Fatalf("[%s] diag_exec_full invalid: err=%v", out.RuntimeName, err)
	}
	if wantLang == "java" && dFull.Snapshot.Properties["java.version"] == "" {
		t.Fatalf("[%s] expected Java system properties in full snapshot, got properties=%+v", out.RuntimeName, dFull.Snapshot.Properties)
	}

	// Custom scope (memory, process only)
	dCustExec, err := nnep.DecodePluginExecKV(unpack(out.Responses, "diag_exec_custom"))
	if err != nil || !dCustExec.CacheHit {
		t.Fatalf("[%s] diag_exec_custom: %+v err=%v", out.RuntimeName, dCustExec, err)
	}
	dCust, err := nnep.ParseAndValidateSysInfo(dCustExec.Result, nnep.ParseDiagOptions{Scope: nnep.ProbeScopeCustom, DurationMS: dCustExec.DurationMS})
	if err != nil || dCust.Snapshot.Memory == nil || dCust.Snapshot.Process == nil || len(dCust.Snapshot.Env) != 0 || len(dCust.Snapshot.Properties) != 0 {
		t.Fatalf("[%s] diag_exec_custom scope filtering failed: err=%v", out.RuntimeName, err)
	}

	// Unload all
	unAll, err := nnep.DecodePluginUnloadKV(unpack(out.Responses, "unload_all"))
	if err != nil || unAll.Unloaded != 1 {
		t.Fatalf("[%s] unload_all expected 1, got %+v err=%v", out.RuntimeName, unAll, err)
	}

	// 6. Verify strict LRU eviction at MAX_CACHED_PLUGINS (16) + 1
	ld17, err := nnep.DecodePluginLoadKV(unpack(out.Responses, "lru_load_16"))
	if err != nil || len(ld17.Evicted) != 1 || ld17.Evicted[0] != "lru.p00" {
		t.Fatalf("[%s] lru_load_16 expected eviction of lru.p00, got %+v err=%v", out.RuntimeName, ld17, err)
	}
	lLru, err := nnep.DecodePluginListKV(unpack(out.Responses, "lru_list_after_17"))
	if err != nil || lLru.CacheCount != nnep.DefaultMaxCachedPlugin {
		t.Fatalf("[%s] lru_list_after_17 expected cache_count=%d, got %+v err=%v", out.RuntimeName, nnep.DefaultMaxCachedPlugin, lLru, err)
	}
	assertPluginErr(t, out.RuntimeName, "lru_evicted_miss", unpack(out.Responses, "lru_evicted_miss"), nnep.ErrCodePluginNotFound)
	unLru, err := nnep.DecodePluginUnloadKV(unpack(out.Responses, "lru_cleanup"))
	if err != nil || unLru.Unloaded != nnep.DefaultMaxCachedPlugin {
		t.Fatalf("[%s] lru_cleanup expected %d, got %+v err=%v", out.RuntimeName, nnep.DefaultMaxCachedPlugin, unLru, err)
	}

	// Optional ephemeral mode verification (PHP-FPM without APCu / IIS Classic ASP)
	if expectEphemeral {
		el, err := nnep.DecodePluginListKV(unpack(out.EphemeralResponses, "eph_list"))
		if err != nil || el.CacheMode != nnep.CacheModeEphemeral {
			t.Fatalf("[%s] eph_list expected cache_mode=ephemeral: %+v err=%v", out.RuntimeName, el, err)
		}
		assertPluginErr(t, out.RuntimeName, "eph_load_rejected", unpack(out.EphemeralResponses, "eph_load_rejected"), nnep.ErrCodeCacheUnsupported)
		ed, err := nnep.DecodePluginExecKV(unpack(out.EphemeralResponses, "eph_stageless_diag"))
		if err != nil || ed.CacheHit {
			t.Fatalf("[%s] eph_stageless_diag failed: %+v err=%v", out.RuntimeName, ed, err)
		}
		if _, err := nnep.ParseAndValidateSysInfo(ed.Result); err != nil {
			t.Fatalf("[%s] eph_stageless_diag schema invalid: %v", out.RuntimeName, err)
		}
	}

	// Optional degraded mode verification (Classic ASP with COM disabled)
	if out.DegradedDiagRespHex != "" {
		w, _ := hex.DecodeString(out.DegradedDiagRespHex)
		_, dkv, err := nnep.UnpackFrame(keys, true, w, now)
		if err != nil {
			t.Fatalf("[%s] unpack degraded diag: %v", out.RuntimeName, err)
		}
		dex, err := nnep.DecodePluginExecKV(dkv)
		if err != nil {
			t.Fatalf("[%s] decode degraded diag: %v", out.RuntimeName, err)
		}
		dDeg, err := nnep.ParseAndValidateSysInfo(dex.Result)
		if err != nil || len(dDeg.Snapshot.Meta.ProbeWarnings) == 0 {
			t.Fatalf("[%s] expected graceful degraded diag with warnings, got err=%v", out.RuntimeName, err)
		}
	}

	t.Logf("[%s] Verified P0 plugin lifecycle + diag.sys_info v1.0 (lang=%s/%d, os=%s/%s, capHash=%s, compact=%dB, env_count=%d)",
		out.RuntimeName, snapBasic.Runtime.Language, snapBasic.Runtime.Major,
		snapBasic.Host.OSFamily, snapBasic.Host.Arch, wantCapHash, len(compact), len(snapBasic.Env))
}

func assertPluginErr(t *testing.T, rt, step string, kv map[string][]byte, wantCode string) {
	t.Helper()
	if string(kv["status"]) != "error" || string(kv["error"]) != wantCode {
		t.Fatalf("[%s] step %s expected error=%q, got status=%q error=%q detail=%q",
			rt, step, wantCode, string(kv["status"]), string(kv["error"]), string(kv["error_detail"]))
	}
}

func TestVerifyPluginJava8Interop(t *testing.T) {
	verifyPluginOutput(t, filepath.Join(testdataDir(), "plugin_out_java8.json"), "java", nnep.CacheModeCollectibleLoader, false, false)
}

func TestVerifyPluginJavaModernInterop(t *testing.T) {
	verifyPluginOutput(t, filepath.Join(testdataDir(), "plugin_out_java_modern.json"), "java", nnep.CacheModeCollectibleLoader, false, false)
}

func TestVerifyPluginDotNetInterop(t *testing.T) {
	verifyPluginOutput(t, filepath.Join(testdataDir(), "plugin_out_dotnet.json"), "dotnet", nnep.CacheModeCollectibleALC, false, false)
}

func TestVerifyPluginPHPInterop(t *testing.T) {
	verifyPluginOutput(t, filepath.Join(testdataDir(), "plugin_out_php.json"), "php", nnep.CacheModeProcessMem, false, true)
}

func TestVerifyPluginNodeInterop(t *testing.T) {
	verifyPluginOutput(t, filepath.Join(testdataDir(), "plugin_out_node.json"), "nodejs", nnep.CacheModeVMContext, true, false)
}

func TestVerifyPluginASPInterop(t *testing.T) {
	verifyPluginOutput(t, filepath.Join(testdataDir(), "plugin_out_asp.json"), "asp", nnep.CacheModeProcessMem, false, true)
}

// TestLivePluginClientDeltaHandshake runs Go's adaptive PluginClient end-to-end against a real
// Node.js NoOneConnector process to verify cold 1-RTT load-and-exec, warm Staging hit,
// and Go-computed capabilities_hash parity.
func TestLivePluginClientDeltaHandshake(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		if strictInteropMode() {
			t.Fatalf("node not available (NOONE_STRICT_INTEROP=1): %v", err)
		}
		t.Skip("node not available")
	}
	diagPayload, err := os.ReadFile(filepath.Join(repoRoot(), "internal", "assets", "dist", "plugins", "diag_sys_info.js"))
	if err != nil {
		if strictInteropMode() {
			t.Fatalf("internal/assets/dist/plugins/diag_sys_info.js not built yet (NOONE_STRICT_INTEROP=1): %v", err)
		}
		t.Skipf("internal/assets/dist/plugins/diag_sys_info.js not built yet: %v", err)
	}
	fix, keys, err := nnep.BuildDeterministicFixture()
	if err != nil {
		t.Fatalf("BuildDeterministicFixture: %v", err)
	}
	now := fix.TimestampUnix

	bridgeJS := `
const readline = require('readline');
const { NoOneConnector } = require('./internal/assets/dist/NoOneConnector.js');
const conn = new NoOneConnector(Buffer.from(process.env.NNEP_PSK, 'hex'));
const nowUnix = Number(process.env.NNEP_NOW);
const rl = readline.createInterface({ input: process.stdin });
rl.on('line', (line) => {
  const resp = conn.handleInboundFrame(Buffer.from(line.trim(), 'hex'), nowUnix);
  process.stdout.write((resp ? resp.toString('hex') : '') + '\n');
});
`
	cmd := exec.Command("node", "-e", bridgeJS)
	cmd.Dir = repoRoot()
	cmd.Env = append(os.Environ(),
		"NNEP_PSK="+fix.PSKHex,
		fmt.Sprintf("NNEP_NOW=%d", now),
		"APP_ENV=lab-isolated",
		testSecretEnvKey+"="+testSecretEnvVal,
	)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatalf("stdin pipe: %v", err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatalf("stdout pipe: %v", err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatalf("start node bridge: %v", err)
	}
	defer func() {
		_ = stdin.Close()
		_ = cmd.Wait()
	}()

	bufOut := make([]byte, 0, 65536)
	readLine := func() (string, error) {
		bufOut = bufOut[:0]
		b := make([]byte, 1)
		for {
			n, err := stdout.Read(b)
			if n > 0 {
				if b[0] == '\n' {
					return string(bufOut), nil
				}
				bufOut = append(bufOut, b[0])
			}
			if err != nil {
				return "", err
			}
		}
	}

	client := nnep.NewPluginClient(keys, nnep.FrameTransportFunc(func(reqWire []byte) ([]byte, error) {
		if _, err := stdin.Write([]byte(hex.EncodeToString(reqWire) + "\n")); err != nil {
			return nil, err
		}
		line, err := readLine()
		if err != nil {
			return nil, err
		}
		return hex.DecodeString(strings.TrimSpace(line))
	}))

	// 1. Cold InvokePlugin -> 1-RTT load-and-exec (basic)
	r1, err := client.InvokePlugin(nnep.PluginExecRequest{
		PluginID:  nnep.DiagPluginID,
		PluginVer: nnep.DiagPluginVersion,
		Payload:   diagPayload,
		Args:      nnep.EncodeProbeArgsKV(nnep.ProbeArgs{Scope: nnep.ProbeScopeBasic}),
	}, now)
	if err != nil || r1.CacheHit {
		t.Fatalf("cold diag invoke failed: r1=%+v err=%v", r1, err)
	}
	d1, err := nnep.ParseAndValidateSysInfo(r1.Result, nnep.ParseDiagOptions{Scope: nnep.ProbeScopeBasic, DurationMS: r1.DurationMS})
	if err != nil {
		t.Fatalf("ParseAndValidateSysInfo(cold): %v", err)
	}

	// 2. Warm InvokePlugin -> zero-payload Staging hit (handshake) + Go-side capabilities_hash parity check
	r2, err := client.InvokePlugin(nnep.PluginExecRequest{
		PluginID:  nnep.DiagPluginID,
		PluginVer: nnep.DiagPluginVersion,
		Payload:   diagPayload,
		Args:      nnep.EncodeProbeArgsKV(nnep.ProbeArgs{Scope: nnep.ProbeScopeHandshake}),
	}, now)
	if err != nil || !r2.CacheHit {
		t.Fatalf("warm handshake failed: r2=%+v err=%v", r2, err)
	}
	d2, err := nnep.ParseAndValidateSysInfo(r2.Result, nnep.ParseDiagOptions{Scope: nnep.ProbeScopeHandshake, DurationMS: r2.DurationMS})
	if err != nil || d2.CapabilitiesHash != d1.CapabilitiesHash {
		t.Fatalf("expected deterministic Go-computed capabilities_hash match, got d1=%s d2=%s err=%v", d1.CapabilitiesHash, d2.CapabilitiesHash, err)
	}
	t.Logf("Verified live PluginClient 1-RTT stage -> warm handshake hit (rawHandshake=%dB, capHash=%s)", len(r2.Result["data"]), d2.CapabilitiesHash)
}
