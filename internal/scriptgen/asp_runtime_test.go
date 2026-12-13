package scriptgen

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"

	"noone/internal/assets"
	"noone/internal/nnep"
)

type aspVMResult struct {
	Status      string              `json:"status"`
	ContentType string              `json:"content_type"`
	Headers     map[string][]string `json:"headers"`
	BodyB64     string              `json:"body_b64"`
}

func runClassicASPVM(t *testing.T, node, script, pskHex, method, contentType string, body []byte, headers, query, cookies map[string]string) aspVMResult {
	t.Helper()
	input := map[string]any{
		"script":       script,
		"psk":          pskHex,
		"method":       method,
		"content_type": contentType,
		"body_b64":     base64.StdEncoding.EncodeToString(body),
		"headers":      headers,
		"query":        query,
		"cookies":      cookies,
	}
	payload, err := json.Marshal(input)
	if err != nil {
		t.Fatal(err)
	}
	js := `const fs = require('fs');
const vm = require('vm');
const x = JSON.parse(fs.readFileSync(0, 'utf8'));
const reqBody = Array.from(Buffer.from(x.body_b64 || '', 'base64'));
const respHeaders = {};
const bodyChunks = [];
const vars = {
  REQUEST_METHOD: x.method || 'GET',
  CONTENT_TYPE: x.content_type || '',
  QUERY_STRING: Object.keys(x.query || {}).map(k => encodeURIComponent(k) + '=' + encodeURIComponent(x.query[k])).join('&'),
  HTTP_COOKIE: Object.keys(x.cookies || {}).map(k => k + '=' + x.cookies[k]).join('; ')
};
for (const k of Object.keys(x.headers || {})) {
  vars['HTTP_' + k.toUpperCase().replace(/-/g, '_')] = x.headers[k];
}
const sb = {
  Application: k => (k === 'NOONE_PSK_HEX' ? x.psk : ''),
  Request: {
    TotalBytes: reqBody.length,
    BinaryRead: () => reqBody,
    ServerVariables: k => vars[k] || ''
  },
  Response: {
    Status: '',
    ContentType: '',
    Clear() { bodyChunks.length = 0; },
    AddHeader(k, v) {
      if (!respHeaders[k]) respHeaders[k] = [];
      respHeaders[k].push(String(v));
    },
    BinaryWrite(b) {
      if (Array.isArray(b)) bodyChunks.push(Buffer.from(b));
      else if (Buffer.isBuffer(b)) bodyChunks.push(b);
    },
    Write(s) {
      if (s !== undefined && s !== null) bodyChunks.push(Buffer.from(String(s), 'utf8'));
    }
  }
};
vm.createContext(sb);
const src = x.script.replace(/^<%@[^%]+%><%/, '').replace(/%>\s*$/, '');
vm.runInContext(src, sb);
if (typeof sb.NoOneConnector !== 'function') process.exit(4);
process.stdout.write(JSON.stringify({
  status: sb.Response.Status,
  content_type: sb.Response.ContentType,
  headers: respHeaders,
  body_b64: Buffer.concat(bodyChunks).toString('base64')
}));`
	cmd := exec.CommandContext(context.Background(), node, "-e", js)
	cmd.Stdin = bytes.NewReader(payload)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("ASP VM execution failed: %v (%s)", err, strings.TrimSpace(string(out)))
	}
	var res aspVMResult
	if err := json.Unmarshal(out, &res); err != nil {
		t.Fatalf("decode ASP VM JSON output: %v (raw=%q)", err, string(out))
	}
	return res
}

func parseASPStatusCode(t *testing.T, status string) int {
	t.Helper()
	parts := strings.Fields(strings.TrimSpace(status))
	if len(parts) == 0 {
		t.Fatalf("empty ASP Response.Status")
	}
	code, err := strconv.Atoi(parts[0])
	if err != nil {
		t.Fatalf("invalid ASP Response.Status %q: %v", status, err)
	}
	return code
}

func TestClassicASPTrafficProfilesInNodeVM(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is unavailable")
	}
	const pskHex = "00112233445566778899aabbccddeeff00112233445566778899aabbccddeeff"
	psk, _ := hex.DecodeString(pskHex)
	keys, err := nnep.DeriveKeys(psk)
	if err != nil {
		t.Fatal(err)
	}
	connector, err := assets.ConnectorArtifact("asp")
	if err != nil {
		t.Fatal(err)
	}
	for _, profile := range nnep.BuiltinTrafficProfiles() {
		profile := profile
		t.Run(profile.ID, func(t *testing.T) {
			gen := generateASPWithTrafficProfile(pskHex, connector, profile)
			if !strings.Contains(gen.Content, "// BEGIN HTTP ADAPTER") || !strings.Contains(gen.Content, "500 Internal Server Error") {
				t.Fatal("generated Classic ASP adapter is missing traffic guard or carrier limit handling")
			}
			now := time.Now()
			frame, err := nnep.PackFrame(keys, false, map[string][]byte{"op": []byte("ping")}, uint32(now.Unix()), nil)
			if err != nil {
				t.Fatal(err)
			}
			codec := nnep.HTTPFrameCodec{Profile: profile}
			encoded, err := codec.EncodeRequest(frame, now)
			if err != nil {
				t.Fatal(err)
			}

			res := runClassicASPVM(t, node, gen.Content, pskHex, encoded.Method, encoded.ContentType, encoded.Body, encoded.Headers, encoded.Query, encoded.Cookies)
			wantStatus := profile.Response.StatusCode
			if wantStatus == 0 {
				wantStatus = http.StatusOK
			}
			if gotStatus := parseASPStatusCode(t, res.Status); gotStatus != wantStatus {
				t.Fatalf("status = %d (%q), want %d", gotStatus, res.Status, wantStatus)
			}
			rawBody, err := base64.StdEncoding.DecodeString(res.BodyB64)
			if err != nil {
				t.Fatalf("decode body_b64: %v", err)
			}
			hdr := make(http.Header)
			for k, vals := range res.Headers {
				for _, v := range vals {
					hdr.Add(k, v)
				}
			}
			if res.ContentType != "" {
				hdr.Set("Content-Type", res.ContentType)
			}
			cookies := (&http.Response{Header: hdr}).Cookies()
			respFrame, err := codec.DecodeResponse(nnep.FrameResponse{
				StatusCode: wantStatus,
				Headers:    hdr,
				Body:       rawBody,
				Cookies:    cookies,
			})
			if err != nil {
				t.Fatalf("DecodeResponse(%s): %v", profile.ID, err)
			}
			_, unpacked, err := nnep.UnpackFrame(keys, true, respFrame, uint32(now.Unix()))
			if err != nil {
				t.Fatalf("UnpackFrame(%s): %v", profile.ID, err)
			}
			if string(unpacked["pong"]) != "1" {
				t.Fatalf("pong = %q, want \"1\" (payload=%v)", string(unpacked["pong"]), unpacked)
			}

			// Verify unmatched gate returns fallback response instead of NNEP frame
			if len(profile.Request.Match) > 0 {
				fbRes := runClassicASPVM(t, node, gen.Content, pskHex, encoded.Method, encoded.ContentType, encoded.Body, nil, nil, nil)
				wantFBStatus := profile.Response.FallbackStatus
				if wantFBStatus == 0 {
					wantFBStatus = http.StatusOK
				}
				if gotFBStatus := parseASPStatusCode(t, fbRes.Status); gotFBStatus != wantFBStatus {
					t.Fatalf("fallback status = %d (%q), want %d", gotFBStatus, fbRes.Status, wantFBStatus)
				}
				fbBody, err := base64.StdEncoding.DecodeString(fbRes.BodyB64)
				if err != nil {
					t.Fatalf("decode fallback body_b64: %v", err)
				}
				if string(fbBody) != profile.Response.FallbackBody {
					t.Fatalf("fallback body = %q, want %q", string(fbBody), profile.Response.FallbackBody)
				}
			}
		})
	}
	// A single-sided anchor remains valid after generation.
	profile := nnep.DefaultTrafficProfile()
	profile.Request.Carrier = nnep.CarrierSpec{Type: nnep.CarrierTemplate, Template: "prefix-{{payload}}", LeftAnchor: "prefix-"}
	profile.Request.Encoding = nnep.EncodingBase64URL
	profile, err = profile.WithHash()
	if err != nil {
		t.Fatal(err)
	}
	gen := generateASPWithTrafficProfile(pskHex, connector, profile)
	if !strings.Contains(gen.Content, `var NN_REQ_LEFT = "prefix-"`) {
		t.Fatal("single-sided left anchor was not preserved")
	}
}
