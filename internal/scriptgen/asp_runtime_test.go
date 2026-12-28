package scriptgen

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"maps"
	"net/http"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"

	"noone/internal/assets"
	"noone/internal/builder/hooks"
	"noone/internal/comm/bootstrap"
	"noone/internal/comm/envelope"
	"noone/internal/comm/ntlv"
	"noone/internal/comm/traffic"
)

type aspVMResult struct {
	Status              string              `json:"status"`
	ContentType         string              `json:"content_type"`
	Headers             map[string][]string `json:"headers"`
	BodyB64             string              `json:"body_b64"`
	ApplicationAccesses int                 `json:"application_accesses"`
	ApplicationWrites   int                 `json:"application_writes"`
	LeakedGlobals       []string            `json:"leaked_globals"`
}

func runClassicASPVMSession(t *testing.T, node, script, pskHex, method, contentType string, body []byte, headers, query, cookies, application map[string]string, allowApplication bool) aspVMResult {
	t.Helper()
	return runClassicASPVMSessionOptions(t, node, script, pskHex, method, contentType, body, headers, query, cookies, application, allowApplication, false)
}

func runClassicASPVMSessionOptions(t *testing.T, node, script, pskHex, method, contentType string, body []byte, headers, query, cookies, application map[string]string, allowApplication, allowFSO bool) aspVMResult {
	t.Helper()
	input := map[string]any{"script": script, "psk": pskHex, "method": method, "content_type": contentType, "body_b64": base64.StdEncoding.EncodeToString(body), "headers": headers, "query": query, "cookies": cookies, "application": application, "allow_application": allowApplication, "allow_fso": allowFSO}
	payload, err := json.Marshal(input)
	if err != nil {
		t.Fatal(err)
	}
	javascript := `const fs = require('fs');
const vm = require('vm');
const input = JSON.parse(fs.readFileSync(0, 'utf8'));
const requestBody = Array.from(Buffer.from(input.body_b64 || '', 'base64'));
const responseHeaders = {};
const bodyChunks = [];
const variables = {
  REQUEST_METHOD: input.method || 'GET',
  CONTENT_TYPE: input.content_type || '',
  QUERY_STRING: Object.keys(input.query || {}).map(k => encodeURIComponent(k) + '=' + encodeURIComponent(input.query[k])).join('&'),
  HTTP_COOKIE: Object.keys(input.cookies || {}).map(k => k + '=' + input.cookies[k]).join('; ')
};
for (const key of Object.keys(input.headers || {})) variables['HTTP_' + key.toUpperCase().replace(/-/g, '_')] = input.headers[key];
const storage = input.application || {};
let applicationAccesses = 0, applicationWrites = 0;
const application = function(key) {
  applicationAccesses++;
  return Object.prototype.hasOwnProperty.call(storage, key) ? storage[key] : '';
};
application.Contents = new Proxy({ Remove(key) { applicationAccesses++; applicationWrites++; delete storage[key]; } }, {
  get(target, key) { applicationAccesses++; return key in target ? target[key] : storage[key]; },
  set(target, key, value) { applicationAccesses++; applicationWrites++; storage[key] = value; return true; }
});
application.Lock = function() { applicationAccesses++; };
application.Unlock = function() { applicationAccesses++; };
let server = null;
if (input.allow_fso) {
  const files = new Map();
  const normalize = value => String(value);
  const fso = {
    GetSpecialFolder: () => 'C:\\Temp',
    FileExists: key => files.has(normalize(key)),
    GetFile: key => {
      const entry = files.get(normalize(key));
      if (!entry) throw new Error('missing file');
      return { DateLastModified: new Date(entry.mtime) };
    },
    DeleteFile: key => { files.delete(normalize(key)); },
    MoveFile: (from, to) => {
      const entry = files.get(normalize(from));
      if (!entry) throw new Error('missing file');
      files.delete(normalize(from));
      files.set(normalize(to), entry);
    }
  };
  const createStream = () => {
    let buffer = '';
    return {
      Type: 0, Charset: '', Position: 0, Open() {}, Close() {},
      WriteText(value) { buffer = String(value); },
      ReadText() { return buffer; },
      LoadFromFile(key) {
        const entry = files.get(normalize(key));
        if (!entry) throw new Error('missing file');
        buffer = entry.data;
      },
      Read() { return Array.from(Buffer.from(buffer, 'latin1')); },
      SaveToFile(key) { files.set(normalize(key), { data: buffer, mtime: Date.now() }); }
    };
  };
  server = {
    CreateObject(name) {
      if (name === 'Scripting.FileSystemObject') return fso;
      if (name === 'ADODB.Stream') return createStream();
      throw new Error('unsupported object ' + name);
    }
  };
}
const sandbox = {
  Request: {
    TotalBytes: requestBody.length,
    BinaryRead: () => requestBody,
    ServerVariables: key => variables[key] || ''
  },
  Response: {
    Status: '', ContentType: '', Clear() { bodyChunks.length = 0; },
    AddHeader(key, value) { if (!responseHeaders[key]) responseHeaders[key] = []; responseHeaders[key].push(String(value)); },
    BinaryWrite(value) { bodyChunks.push(Buffer.from(value)); },
    Write(value) { bodyChunks.push(Buffer.from(String(value), 'utf8')); }
  }
};
if (input.allow_application) sandbox.Application = application;
if (server) sandbox.Server = server;
vm.createContext(sandbox);
const source = input.script.replace(/^<%@[^%]+%><%/, '').replace(/%>\s*$/, '');
vm.runInContext(source, sandbox);
const leakedGlobals = Object.getOwnPropertyNames(sandbox).filter(key => key !== 'NNEP_NOW_OVERRIDE' && /^(NN_|nn)/.test(key));
process.stdout.write(JSON.stringify({ application: storage, application_accesses: applicationAccesses, application_writes: applicationWrites, leaked_globals: leakedGlobals, status: sandbox.Response.Status, content_type: sandbox.Response.ContentType, headers: responseHeaders, body_b64: Buffer.concat(bodyChunks).toString('base64') }));`
	command := exec.CommandContext(context.Background(), node, "-e", javascript)
	command.Stdin = bytes.NewReader(payload)
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("ASP VM execution failed: %v (%s)", err, strings.TrimSpace(string(output)))
	}
	var decoded struct {
		aspVMResult
		Application map[string]string `json:"application"`
	}
	if err := json.Unmarshal(output, &decoded); err != nil {
		t.Fatal(err)
	}
	for key := range application {
		delete(application, key)
	}
	maps.Copy(application, decoded.Application)
	return decoded.aspVMResult
}

func parseASPStatusCode(t *testing.T, status string) int {
	t.Helper()
	parts := strings.Fields(strings.TrimSpace(status))
	if len(parts) == 0 {
		t.Fatalf("empty ASP Response.Status")
	}
	code, err := strconv.Atoi(parts[0])
	if err != nil {
		t.Fatal(err)
	}
	return code
}

func aspVMExchange(t *testing.T, node, script, pskHex string, profile traffic.TrafficProfile, wire []byte, application map[string]string, allowApplication bool) []byte {
	t.Helper()
	frame, _ := aspVMExchangeOptions(t, node, script, pskHex, profile, wire, application, allowApplication, false)
	return frame
}

func aspVMExchangeOptions(t *testing.T, node, script, pskHex string, profile traffic.TrafficProfile, wire []byte, application map[string]string, allowApplication, allowFSO bool) ([]byte, aspVMResult) {
	t.Helper()
	codec := traffic.HTTPFrameCodec{Profile: profile}
	encoded, err := codec.EncodeRequest(wire, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	result := runClassicASPVMSessionOptions(t, node, script, pskHex, encoded.Method, encoded.ContentType, encoded.Body, encoded.Headers, encoded.Query, encoded.Cookies, application, allowApplication, allowFSO)
	frame, err := decodeClassicASPResponse(t, profile, result)
	if err != nil {
		t.Fatal(err)
	}
	return frame, result
}

func decodeClassicASPResponse(t *testing.T, profile traffic.TrafficProfile, result aspVMResult) ([]byte, error) {
	t.Helper()
	codec := traffic.HTTPFrameCodec{Profile: profile}
	body, _ := base64.StdEncoding.DecodeString(result.BodyB64)
	header := make(http.Header)
	for key, values := range result.Headers {
		for _, value := range values {
			header.Add(key, value)
		}
	}
	if result.ContentType != "" {
		header.Set("Content-Type", result.ContentType)
	}
	frame, err := codec.DecodeResponse(traffic.FrameResponse{StatusCode: parseASPStatusCode(t, result.Status), Headers: header, Body: body, Cookies: (&http.Response{Header: header}).Cookies()})
	if err != nil {
		return nil, err
	}
	return frame, nil
}

func aspRequest(t *testing.T, keys envelope.DerivedKeys, flags byte, plain []byte) []byte {
	t.Helper()
	nonce, err := envelope.MakeStatelessNonce(uint32(time.Now().Unix()))
	if err != nil {
		t.Fatal(err)
	}
	trace, err := envelope.NewTraceID()
	if err != nil {
		t.Fatal(err)
	}
	wire, err := envelope.PackFrame(keys, envelope.Header{Mode: envelope.ModeUnaryRPC, Flags: flags, CipherSuite: envelope.SuiteChaCha20HMACSHA256, EndpointID: envelope.MakeEndpointID(keys.SiteBaseID, [4]byte{}), Nonce: nonce, TraceID: trace}, plain)
	if err != nil {
		t.Fatal(err)
	}
	return wire
}

func aspCoreSource(t *testing.T) []byte {
	t.Helper()
	artifact, err := assets.ConnectorArtifact("asp")
	if err != nil {
		t.Fatal(err)
	}
	source := string(artifact)
	index := strings.Index(source, "// BEGIN HTTP ADAPTER")
	if index >= 0 {
		source = source[:index]
	}
	source = strings.TrimSpace(source)
	source = strings.TrimPrefix(source, `<%@ Language="JScript" %>`)
	source = strings.TrimSpace(source)
	source = strings.TrimPrefix(source, "<%")
	return []byte(strings.TrimSpace(source))
}

func classicASPStateValue(application map[string]string, suffix string) (string, bool) {
	for key, value := range application {
		if strings.HasSuffix(key, suffix) {
			return value, true
		}
	}
	return "", false
}

func classicASPStateKeyCount(application map[string]string, suffix string) int {
	count := 0
	for key := range application {
		if strings.HasSuffix(key, suffix) {
			count++
		}
	}
	return count
}

func stageClassicASPBundle(t *testing.T, node, script, pskHex string, keys envelope.DerivedKeys, profile traffic.TrafficProfile, bundle bootstrap.ConnectorBundle, application map[string]string, maxChunkBytes uint32, transferID []byte) {
	t.Helper()
	chunkSize := bootstrap.ComputeMaxChunkPayload(profile, maxChunkBytes, len(bundle.Meta))
	if chunkSize <= 0 {
		t.Fatalf("ASP chunk capacity = %d", chunkSize)
	}
	total := (len(bundle.Payload) + chunkSize - 1) / chunkSize
	for index := range total {
		end := min((index+1)*chunkSize, len(bundle.Payload))
		stage := make([]byte, 56)
		copy(stage, "NNBS\x04")
		stage[5] = 1
		if bundle.Compressed {
			stage[6] = 1
		}
		copy(stage[8:16], transferID)
		binary.BigEndian.PutUint16(stage[16:18], uint16(index))
		binary.BigEndian.PutUint16(stage[18:20], uint16(total))
		binary.BigEndian.PutUint32(stage[20:24], uint32(len(bundle.Payload)))
		copy(stage[24:56], bundle.RawSHA256[:])
		stage = append(stage, bundle.Payload[index*chunkSize:end]...)
		ackWire := aspVMExchange(t, node, script, pskHex, profile, aspRequest(t, keys, envelope.FlagBootstrap, stage), application, true)
		_, ack, err := envelope.UnpackFrame(keys, ackWire, envelope.UnpackOptions{ExpectResponse: true, NowUnix: uint32(time.Now().Unix())})
		if err != nil {
			t.Fatalf("ASP stage chunk %d/%d unpack: %v", index+1, total, err)
		}
		if index+1 < total {
			want := append([]byte("NNBS\x04\x00"), byte((index+1)>>8), byte(index+1))
			if !bytes.Equal(ack, want) {
				t.Fatalf("ASP intermediate stage ack=%x want=%x", ack, want)
			}
		} else if !bytes.Equal(ack, []byte("NNBS\x04\x01\x00\x00")) {
			t.Fatalf("ASP final stage ack=%q", ack)
		}
	}
}

func TestClassicASPTrafficProfilesInNodeVM(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is unavailable")
	}
	const pskHex = "00112233445566778899aabbccddeeff00112233445566778899aabbccddeeff"
	_, keys := runtimeTestIdentity(t, pskHex)
	siteBaseIDHex := hex.EncodeToString(keys.SiteBaseID[:])
	for _, profile := range traffic.BuiltinTrafficProfiles() {
		t.Run(profile.ID, func(t *testing.T) {
			generated := hooks.GenerateASPWithTrafficProfile(pskHex, siteBaseIDHex, profile)
			if len(generated.Content) > 24576 || strings.Contains(generated.Content, "NoOneConnector.prototype._dispatch") {
				t.Fatalf("ASP generated size=%d or connector core present", len(generated.Content))
			}
			plain, _ := ntlv.EncodeMap(map[string]any{"op": "ping"})
			application := map[string]string{}
			challengeWire := aspVMExchange(t, node, generated.Content, pskHex, profile, aspRequest(t, keys, 0, plain), application, true)
			_, challengePlain, err := envelope.UnpackFrame(keys, challengeWire, envelope.UnpackOptions{ExpectResponse: true, NowUnix: uint32(time.Now().Unix())})
			if err != nil {
				t.Fatal(err)
			}
			challenge, ok := bootstrap.ParseChallenge(challengePlain)
			if !ok || challenge.StubCaps != bootstrap.CapPersistMemory {
				t.Fatalf("ASP challenge=%x caps=%d", challengePlain, challenge.StubCaps)
			}
			bundle, err := bootstrap.PrepareConnectorBundleForChallenge(bootstrap.Challenge{
				RuntimeCode: bootstrap.RuntimeASP,
				StubCaps:    challenge.StubCaps,
			})
			if err != nil {
				t.Fatal(err)
			}
			if bundle.Compressed || !bytes.Equal(bundle.Raw, aspCoreSource(t)) {
				t.Fatal("test ASP source differs from control-plane source")
			}
			chunkSize := bootstrap.ComputeMaxChunkPayload(profile, challenge.MaxChunkBytes, len(bundle.Meta))
			total := (len(bundle.Payload) + chunkSize - 1) / chunkSize
			transferID := []byte("asp-test")
			for index := range total {
				end := min((index+1)*chunkSize, len(bundle.Payload))
				stage := make([]byte, 56)
				copy(stage, "NNBS\x04")
				stage[5] = 1
				if bundle.Compressed {
					stage[6] = 1
				}
				copy(stage[8:16], transferID)
				binary.BigEndian.PutUint16(stage[16:18], uint16(index))
				binary.BigEndian.PutUint16(stage[18:20], uint16(total))
				binary.BigEndian.PutUint32(stage[20:24], uint32(len(bundle.Payload)))
				copy(stage[24:56], bundle.RawSHA256[:])
				stage = append(stage, bundle.Payload[index*chunkSize:end]...)
				ackWire := aspVMExchange(t, node, generated.Content, pskHex, profile, aspRequest(t, keys, envelope.FlagBootstrap, stage), application, true)
				_, ack, err := envelope.UnpackFrame(keys, ackWire, envelope.UnpackOptions{ExpectResponse: true, NowUnix: uint32(time.Now().Unix())})
				if err != nil {
					t.Fatal(err)
				}
				if index+1 < total {
					if !bytes.Equal(ack, append([]byte("NNBS\x04\x00"), byte((index+1)>>8), byte(index+1))) {
						t.Fatalf("ASP intermediate stage ack=%x", ack)
					}
				} else if !bytes.Equal(ack, []byte("NNBS\x04\x01\x00\x00")) {
					t.Fatalf("ASP final stage ack=%q", ack)
				}
			}
			businessWire := aspVMExchange(t, node, generated.Content, pskHex, profile, aspRequest(t, keys, 0, plain), application, true)
			_, responsePlain, err := envelope.UnpackFrame(keys, businessWire, envelope.UnpackOptions{ExpectResponse: true, NowUnix: uint32(time.Now().Unix())})
			if err != nil {
				t.Fatal(err)
			}
			values, _ := ntlv.DecodeMap(responsePlain)
			pong, _ := ntlv.GetString(values, "pong")
			if pong != "1" {
				t.Fatalf("ASP pong=%q", pong)
			}
			if len(profile.Request.Match) > 0 {
				encoded, _ := (traffic.HTTPFrameCodec{Profile: profile}).EncodeRequest(aspRequest(t, keys, 0, plain), time.Now())
				result := runClassicASPVMSession(t, node, generated.Content, pskHex, encoded.Method, encoded.ContentType, encoded.Body, nil, nil, nil, application, true)
				if string(mustBase64(t, result.BodyB64)) != profile.Response.FallbackBody {
					t.Fatal("ASP unauthorized request did not fall back")
				}
			}
		})
	}
}

func TestClassicASPInlineAndReplay(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is unavailable")
	}
	const pskHex = "00112233445566778899aabbccddeeff00112233445566778899aabbccddeeff"
	_, keys := runtimeTestIdentity(t, pskHex)
	profile := traffic.DefaultTrafficProfile()
	generated := hooks.GenerateASPWithTrafficProfile(pskHex, hex.EncodeToString(keys.SiteBaseID[:]), profile)
	plain, _ := ntlv.EncodeMap(map[string]any{"op": "ping"})
	bundle, err := bootstrap.PrepareConnectorBundleForChallenge(bootstrap.Challenge{
		RuntimeCode: bootstrap.RuntimeASP,
	})
	if err != nil {
		t.Fatal(err)
	}
	inner := aspRequest(t, keys, 0, plain)
	stage := make([]byte, 60)
	copy(stage, "NNBS\x04")
	stage[5] = 2
	binary.BigEndian.PutUint16(stage[18:20], 1)
	binary.BigEndian.PutUint32(stage[20:24], uint32(len(bundle.Payload)))
	copy(stage[24:56], bundle.RawSHA256[:])
	binary.BigEndian.PutUint32(stage[56:60], uint32(len(bundle.Payload)))
	stage = append(stage, bundle.Payload...)
	stage = append(stage, inner...)
	wire := aspRequest(t, keys, envelope.FlagBootstrap, stage)
	response := aspVMExchange(t, node, generated.Content, pskHex, profile, wire, map[string]string{}, false)
	_, responsePlain, err := envelope.UnpackFrame(keys, response, envelope.UnpackOptions{ExpectResponse: true, NowUnix: uint32(time.Now().Unix())})
	if err != nil {
		t.Fatal(err)
	}
	values, _ := ntlv.DecodeMap(responsePlain)
	pong, _ := ntlv.GetString(values, "pong")
	if pong != "1" {
		t.Fatalf("inline pong=%q plain=%q", pong, responsePlain)
	}
	application := map[string]string{}
	stage = stage[:60+len(bundle.Payload)]
	stage[5] = 1
	persistentWire := aspRequest(t, keys, envelope.FlagBootstrap, stage)
	ack := aspVMExchange(t, node, generated.Content, pskHex, profile, persistentWire, application, true)
	_, _, err = envelope.UnpackFrame(keys, ack, envelope.UnpackOptions{ExpectResponse: true, NowUnix: uint32(time.Now().Unix())})
	if err != nil {
		t.Fatal(err)
	}
	fallback := aspVMExchange(t, node, generated.Content, pskHex, profile, persistentWire, application, true)
	if !bytes.Equal(fallback, []byte(profile.Response.FallbackBody)) {
		t.Fatalf("ASP replay did not fall back: %q", fallback)
	}
}

func TestClassicASPBootstrapNonceDerivationAndNoDuplicateReplayWrite(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is unavailable")
	}
	const pskHex = "00112233445566778899aabbccddeeff00112233445566778899aabbccddeeff"
	_, keys := runtimeTestIdentity(t, pskHex)
	profile := traffic.DefaultTrafficProfile()
	generated := hooks.GenerateASPWithTrafficProfile(pskHex, hex.EncodeToString(keys.SiteBaseID[:]), profile)

	// Freeze Date.prototype.getTime and Math.random inside the script to prove response nonce derivation
	// depends on HMAC-SHA256(E2CMacKey, ReqNonce || millis || BE32(counter)).
	const fixedMillis = "1700000000123"
	const fixedNow = uint32(1700000000)
	patchedScript := strings.Replace(generated.Content, `<%@ Language="JScript" %><%`, `<%@ Language="JScript" %><%
var NNEP_NOW_OVERRIDE = 1700000000;
Date.prototype.getTime = function () { return 1700000000123; };
Math.random = function () { return 0.5; };
`, 1)

	plain, _ := ntlv.EncodeMap(map[string]any{"op": "ping"})
	makeReq := func(tail byte) ([]byte, [envelope.NonceSize]byte) {
		var nonce [envelope.NonceSize]byte
		binary.BigEndian.PutUint32(nonce[0:4], fixedNow)
		for i := 4; i < envelope.NonceSize; i++ {
			nonce[i] = tail + byte(i)
		}
		traceID, _ := envelope.NewTraceID()
		wire, packErr := envelope.PackFrame(keys, envelope.Header{
			Mode:        envelope.ModeUnaryRPC,
			CipherSuite: envelope.SuiteChaCha20HMACSHA256,
			EndpointID:  envelope.MakeEndpointID(keys.SiteBaseID, [envelope.WorkerSubIDSize]byte{}),
			Nonce:       nonce,
			TraceID:     traceID,
		}, plain)
		if packErr != nil {
			t.Fatal(packErr)
		}
		return wire, nonce
	}

	reqWire, reqNonce := makeReq(0x10)
	respWire := aspVMExchange(t, node, patchedScript, pskHex, profile, reqWire, map[string]string{}, false)
	respHdr, _, err := envelope.UnpackFrame(keys, respWire, envelope.UnpackOptions{ExpectResponse: true, NowUnix: fixedNow})
	if err != nil {
		t.Fatalf("unpack challenge response: %v", err)
	}
	// procBoot calls randBytes once (respCtr=1), then respNonce increments respCtr=2.
	var ctr [4]byte
	binary.BigEndian.PutUint32(ctr[:], 2)
	mac := hmac.New(sha256.New, keys.E2CMacKey[:])
	mac.Write(reqNonce[:])
	mac.Write([]byte(fixedMillis))
	mac.Write(ctr[:])
	wantRand := mac.Sum(nil)[:8]
	if !bytes.Equal(respHdr.Nonce[4:12], wantRand) {
		t.Fatalf("ASP bootstrap response nonce rand = %x, want HMAC-derived %x", respHdr.Nonce[4:12], wantRand)
	}

	// Stage connector into Application, then verify staged business frames do not mutate bootstrap replay slots.
	application := map[string]string{}
	bundle, err := bootstrap.PrepareConnectorBundleForChallenge(bootstrap.Challenge{
		RuntimeCode: bootstrap.RuntimeASP,
		StubCaps:    bootstrap.CapPersistMemory,
	})
	if err != nil {
		t.Fatal(err)
	}
	stage := make([]byte, 56)
	copy(stage, "NNBS\x04")
	stage[5] = 1
	binary.BigEndian.PutUint16(stage[18:20], 1)
	binary.BigEndian.PutUint32(stage[20:24], uint32(len(bundle.Payload)))
	copy(stage[24:56], bundle.RawSHA256[:])
	stage = append(stage, bundle.Payload...)
	ackWire := aspVMExchange(t, node, generated.Content, pskHex, profile, aspRequest(t, keys, envelope.FlagBootstrap, stage), application, true)
	if _, _, err := envelope.UnpackFrame(keys, ackWire, envelope.UnpackOptions{ExpectResponse: true, NowUnix: uint32(time.Now().Unix())}); err != nil {
		t.Fatalf("stage ack unpack: %v", err)
	}

	if classicASPStateKeyCount(application, "_replay") != 1 {
		t.Fatalf("ASP Application fallback replay key count = %d, want 1", classicASPStateKeyCount(application, "_replay"))
	}
	for key := range application {
		if strings.Contains(key, "nonce_") || strings.Contains(key, "nn_probe_") {
			t.Fatalf("ASP Application state retained legacy key %q", key)
		}
	}
	stateBefore := map[string]string{}
	for k, v := range application {
		if strings.HasSuffix(k, "_replay") || strings.HasSuffix(k, "_source") || strings.HasSuffix(k, "_boot") {
			stateBefore[k] = v
		}
	}
	if len(stateBefore) < 3 {
		t.Fatalf("ASP staged state keys = %v", stateBefore)
	}
	for i := range 2 {
		bizWire := aspVMExchange(t, node, generated.Content, pskHex, profile, aspRequest(t, keys, 0, plain), application, true)
		_, bizPlain, err := envelope.UnpackFrame(keys, bizWire, envelope.UnpackOptions{ExpectResponse: true, NowUnix: uint32(time.Now().Unix())})
		if err != nil {
			t.Fatalf("business call %d unpack: %v", i, err)
		}
		values, _ := ntlv.DecodeMap(bizPlain)
		if pong, _ := ntlv.GetString(values, "pong"); pong != "1" {
			t.Fatalf("business call %d pong = %q", i, pong)
		}
	}
	stateAfter := map[string]string{}
	for k, v := range application {
		if strings.HasSuffix(k, "_replay") || strings.HasSuffix(k, "_source") || strings.HasSuffix(k, "_boot") {
			stateAfter[k] = v
		}
	}
	if !maps.Equal(stateBefore, stateAfter) {
		t.Fatalf("staged business frames mutated bootstrap state: before=%v after=%v", stateBefore, stateAfter)
	}
}

func TestClassicASPApplicationFallbackUsesSingleReplayKey(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is unavailable")
	}
	const pskHex = "00112233445566778899aabbccddeeff00112233445566778899aabbccddeeff"
	_, keys := runtimeTestIdentity(t, pskHex)
	profile := traffic.DefaultTrafficProfile()
	generated := hooks.GenerateASPWithTrafficProfile(pskHex, hex.EncodeToString(keys.SiteBaseID[:]), profile)
	application := map[string]string{}
	plain, _ := ntlv.EncodeMap(map[string]any{"op": "ping"})

	for attempt := range 2 {
		_, result := aspVMExchangeOptions(t, node, generated.Content, pskHex, profile, aspRequest(t, keys, 0, plain), application, true, false)
		if len(result.LeakedGlobals) != 0 {
			t.Fatalf("Classic ASP leaked globals: %v", result.LeakedGlobals)
		}
		if classicASPStateKeyCount(application, "_replay") != 1 {
			t.Fatalf("attempt %d replay key count = %d, want 1", attempt, classicASPStateKeyCount(application, "_replay"))
		}
		for key := range application {
			if strings.Contains(key, "nonce_") || strings.Contains(key, "nonce_next") || strings.Contains(key, "nn_probe_") {
				t.Fatalf("attempt %d retained legacy Application key %q", attempt, key)
			}
		}
	}
}

func TestClassicASPFSOFirstStorageAndZeroApplicationAccess(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is unavailable")
	}
	const pskHex = "00112233445566778899aabbccddeeff00112233445566778899aabbccddeeff"
	_, keys := runtimeTestIdentity(t, pskHex)
	profile := traffic.DefaultTrafficProfile()
	generated := hooks.GenerateASPWithTrafficProfile(pskHex, hex.EncodeToString(keys.SiteBaseID[:]), profile)
	application := map[string]string{}
	plain, _ := ntlv.EncodeMap(map[string]any{"op": "ping"})

	wire, result := aspVMExchangeOptions(t, node, generated.Content, pskHex, profile, aspRequest(t, keys, 0, plain), application, true, true)
	if result.ApplicationAccesses != 0 || result.ApplicationWrites != 0 {
		t.Fatalf("FSO storage accessed Application: accesses=%d writes=%d", result.ApplicationAccesses, result.ApplicationWrites)
	}
	if len(application) != 0 {
		t.Fatalf("FSO storage mutated Application state: %v", application)
	}
	if len(result.LeakedGlobals) != 0 {
		t.Fatalf("Classic ASP leaked globals: %v", result.LeakedGlobals)
	}
	_, challengePlain, err := envelope.UnpackFrame(keys, wire, envelope.UnpackOptions{ExpectResponse: true, NowUnix: uint32(time.Now().Unix())})
	if err != nil {
		t.Fatal(err)
	}
	challenge, ok := bootstrap.ParseChallenge(challengePlain)
	if !ok || challenge.StubCaps != bootstrap.CapPersistEncryptedTemp {
		t.Fatalf("FSO challenge caps=%d ok=%t", challenge.StubCaps, ok)
	}
}

func TestClassicASPDigestAwareHotReplacement(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is unavailable")
	}
	const pskHex = "00112233445566778899aabbccddeeff00112233445566778899aabbccddeeff"
	_, keys := runtimeTestIdentity(t, pskHex)
	profile := traffic.DefaultTrafficProfile()
	generated := hooks.GenerateASPWithTrafficProfile(pskHex, hex.EncodeToString(keys.SiteBaseID[:]), profile)
	application := map[string]string{}
	plain, _ := ntlv.EncodeMap(map[string]any{"op": "ping"})

	challengeWire := aspVMExchange(t, node, generated.Content, pskHex, profile, aspRequest(t, keys, 0, plain), application, true)
	_, challengePlain, err := envelope.UnpackFrame(keys, challengeWire, envelope.UnpackOptions{ExpectResponse: true, NowUnix: uint32(time.Now().Unix())})
	if err != nil {
		t.Fatal(err)
	}
	challenge, ok := bootstrap.ParseChallenge(challengePlain)
	if !ok {
		t.Fatal("invalid Classic ASP challenge")
	}
	bundleA, err := bootstrap.PrepareConnectorBundleForChallenge(bootstrap.Challenge{
		RuntimeCode: bootstrap.RuntimeASP,
		StubCaps:    challenge.StubCaps,
	})
	if err != nil {
		t.Fatal(err)
	}
	stageClassicASPBundle(t, node, generated.Content, pskHex, keys, profile, bundleA, application, challenge.MaxChunkBytes, []byte("asphotA1"))
	sourceA, sourceOK := classicASPStateValue(application, "_source")
	bootA, bootOK := classicASPStateValue(application, "_boot")
	if !sourceOK || !bootOK {
		t.Fatal("Classic ASP stage did not persist source and boot")
	}
	assertPong := func(want string) {
		t.Helper()
		wire := aspVMExchange(t, node, generated.Content, pskHex, profile, aspRequest(t, keys, 0, plain), application, true)
		_, responsePlain, unpackErr := envelope.UnpackFrame(keys, wire, envelope.UnpackOptions{ExpectResponse: true, NowUnix: uint32(time.Now().Unix())})
		if unpackErr != nil {
			t.Fatal(unpackErr)
		}
		values, _ := ntlv.DecodeMap(responsePlain)
		pong, _ := ntlv.GetString(values, "pong")
		if pong != want {
			t.Fatalf("Classic ASP pong=%q want=%q", pong, want)
		}
	}
	assertPong("1")

	shortCircuit := make([]byte, 57)
	copy(shortCircuit, "NNBS\x04")
	shortCircuit[5] = 1
	copy(shortCircuit[8:16], "asphotA2")
	binary.BigEndian.PutUint16(shortCircuit[18:20], 1)
	binary.BigEndian.PutUint32(shortCircuit[20:24], uint32(len(bundleA.Payload)))
	copy(shortCircuit[24:56], bundleA.RawSHA256[:])
	shortCircuit[56] = 0x41
	ackWire := aspVMExchange(t, node, generated.Content, pskHex, profile, aspRequest(t, keys, envelope.FlagBootstrap, shortCircuit), application, true)
	_, ack, err := envelope.UnpackFrame(keys, ackWire, envelope.UnpackOptions{ExpectResponse: true, NowUnix: uint32(time.Now().Unix())})
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(ack, []byte("NNBS\x04\x01\x00\x00")) {
		t.Fatalf("Classic ASP same-digest stage ack=%q", ack)
	}
	if sourceAfterSame, _ := classicASPStateValue(application, "_source"); sourceAfterSame != sourceA {
		t.Fatal("Classic ASP same-digest stage rewrote source")
	}
	if bootAfterSame, _ := classicASPStateValue(application, "_boot"); bootAfterSame != bootA {
		t.Fatal("Classic ASP same-digest stage rewrote boot")
	}

	bundleB := bundleA
	bundleB.Raw = append([]byte(nil), bundleA.Raw...)
	oldPong := []byte(`nnepPut(p, "pong", "1");`)
	newPong := []byte(`nnepPut(p, "pong", "2");`)
	bundleB.Raw = bytes.Replace(bundleB.Raw, oldPong, newPong, 1)
	if bytes.Equal(bundleB.Raw, bundleA.Raw) {
		t.Fatal("Classic ASP replacement connector source was not modified")
	}
	bundleB.Payload = bundleB.Raw
	bundleB.RawSHA256 = sha256.Sum256(bundleB.Raw)
	stageClassicASPBundle(t, node, generated.Content, pskHex, keys, profile, bundleB, application, challenge.MaxChunkBytes, []byte("asphotB2"))
	sourceB, _ := classicASPStateValue(application, "_source")
	bootB, _ := classicASPStateValue(application, "_boot")
	if sourceB == sourceA || bootB == bootA {
		t.Fatal("Classic ASP digest replacement did not overwrite source and rotate boot")
	}
	assertPong("2")
}

func mustBase64(t *testing.T, encoded string) []byte {
	t.Helper()
	decoded, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		t.Fatal(err)
	}
	return decoded
}
