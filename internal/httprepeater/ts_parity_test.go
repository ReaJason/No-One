package httprepeater

import (
	"bufio"
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"net/url"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

type tsRepeaterBatchItem struct {
	Raw           string `json:"raw"`
	DefaultScheme string `json:"defaultScheme"`
}

type tsRepeaterKeyValue struct {
	Key     string `json:"key"`
	Value   string `json:"value"`
	Enabled bool   `json:"enabled"`
}

type tsRepeaterFormDataItem struct {
	Key           string `json:"key"`
	Type          string `json:"type"`
	Value         string `json:"value"`
	FileName      string `json:"file_name"`
	ContentType   string `json:"content_type"`
	ContentBase64 string `json:"content_base64"`
	Enabled       bool   `json:"enabled"`
}

type tsRepeaterAuthConfig struct {
	Type     string `json:"type"`
	Username string `json:"username"`
	Password string `json:"password"`
	Token    string `json:"token"`
	Key      string `json:"key"`
	Value    string `json:"value"`
	In       string `json:"in"`
}

type tsRepeaterDraft struct {
	Method          string                   `json:"method"`
	URL             string                   `json:"url"`
	QueryParams     []tsRepeaterKeyValue     `json:"queryParams"`
	Headers         []tsRepeaterKeyValue     `json:"headers"`
	BodyType        string                   `json:"bodyType"`
	BodyText        string                   `json:"bodyText"`
	FormData        []tsRepeaterFormDataItem `json:"formData"`
	URLEncoded      []tsRepeaterKeyValue     `json:"urlencoded"`
	Auth            tsRepeaterAuthConfig     `json:"auth"`
	TimeoutMS       int                      `json:"timeoutMs"`
	FollowRedirects bool                     `json:"followRedirects"`
	InsecureTLS     bool                     `json:"insecureTls"`
}

type tsRepeaterBatchResp struct {
	Error   string           `json:"error,omitempty"`
	Draft   *tsRepeaterDraft `json:"draft,omitempty"`
	Preview string           `json:"preview,omitempty"`
}

type rawHTTPTestCase struct {
	name            string
	raw             string
	defaultScheme   string
	wantMethod      string
	wantScheme      string
	wantHost        string
	wantPath        string
	wantQuery       url.Values
	wantBasicUser   string
	wantBasicPass   string
	wantBearer      string
	wantRawAuth     string
	wantProxyAuth   string
	wantCookie      string
	wantCustomHdrs  map[string]string
	wantBody        string
	wantURLEncoded  url.Values
	wantMultipartKV map[string]string
}

func runTSRepeaterParserBatch(t *testing.T, tsModulePath string, batch []tsRepeaterBatchItem) []tsRepeaterBatchResp {
	t.Helper()
	nodeBin, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node binary not available in PATH")
	}

	absModule, err := filepath.Abs(tsModulePath)
	if err != nil {
		t.Fatalf("filepath.Abs(%s): %v", tsModulePath, err)
	}

	script := `
import readline from 'node:readline';
import { pathToFileURL } from 'node:url';

const mod = await import(pathToFileURL(process.argv[1]).href);
const rl = readline.createInterface({ input: process.stdin, crlfDelay: Infinity });

for await (const line of rl) {
  const trimmed = line.trim();
  if (!trimmed) continue;
  const req = JSON.parse(trimmed);
  const parsed = mod.parseBurpRawRequest(req.raw, req.defaultScheme || 'http');
  const out = {
    error: parsed.error || '',
    draft: parsed.draft || null,
    preview: parsed.draft ? mod.buildClientRawRequestPreview(parsed.draft) : '',
  };
  process.stdout.write(JSON.stringify(out) + '\n');
}
`
	cmd := exec.Command(nodeBin, "--no-warnings", "--experimental-strip-types", "--input-type=module", "-e", script, absModule)
	stdinPipe, err := cmd.StdinPipe()
	if err != nil {
		t.Fatalf("node StdinPipe: %v", err)
	}
	stdoutPipe, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatalf("node StdoutPipe: %v", err)
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		t.Fatalf("node Start: %v", err)
	}
	defer func() {
		_ = stdinPipe.Close()
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
		_ = cmd.Wait()
	}()

	encodedLines := make([][]byte, len(batch))
	for i, item := range batch {
		encoded, mErr := json.Marshal(item)
		if mErr != nil {
			t.Fatalf("marshal item %d: %v", i, mErr)
		}
		encodedLines[i] = append(encoded, '\n')
	}

	// Write stdin concurrently while draining stdout to prevent Win32 4 KiB pipe buffer deadlocks.
	writeErrCh := make(chan error, 1)
	go func() {
		writer := bufio.NewWriterSize(stdinPipe, 64*1024)
		for i, line := range encodedLines {
			if _, wErr := writer.Write(line); wErr != nil {
				_ = stdinPipe.Close()
				writeErrCh <- fmt.Errorf("write item %d: %w", i, wErr)
				return
			}
		}
		if fErr := writer.Flush(); fErr != nil {
			_ = stdinPipe.Close()
			writeErrCh <- fmt.Errorf("flush stdin: %w", fErr)
			return
		}
		_ = stdinPipe.Close()
		writeErrCh <- nil
	}()

	reader := bufio.NewReaderSize(stdoutPipe, 256*1024)
	results := make([]tsRepeaterBatchResp, 0, len(batch))
	for i := range batch {
		line, rErr := reader.ReadBytes('\n')
		if rErr != nil && len(line) == 0 {
			if strings.Contains(stderr.String(), "experimental-strip-types") {
				t.Skipf("node version does not support --experimental-strip-types: %s", stderr.String())
			}
			t.Fatalf("read response %d: %v (stderr=%s)", i, rErr, stderr.String())
		}
		var resp tsRepeaterBatchResp
		if uErr := json.Unmarshal(bytes.TrimSpace(line), &resp); uErr != nil {
			t.Fatalf("unmarshal response %d (%s): %v", i, string(line), uErr)
		}
		results = append(results, resp)
	}
	if wErr := <-writeErrCh; wErr != nil {
		t.Fatalf("%v (stderr=%s)", wErr, stderr.String())
	}
	return results
}

func TestTSGoHTTPRepeaterCodecDifferential(t *testing.T) {
	tsModulePath := filepath.Join("..", "..", "frontend", "src", "lib", "httpRepeaterParsers.ts")
	cases := generateRawHTTPCases(60)

	batch := make([]tsRepeaterBatchItem, len(cases))
	for i, tc := range cases {
		batch[i] = tsRepeaterBatchItem{
			Raw:           tc.raw,
			DefaultScheme: tc.defaultScheme,
		}
	}

	tsResponses := runTSRepeaterParserBatch(t, tsModulePath, batch)
	if len(tsResponses) != len(cases) {
		t.Fatalf("TS response count = %d, want %d", len(tsResponses), len(cases))
	}

	for i, tc := range cases {
		resp := tsResponses[i]
		if resp.Error != "" || resp.Draft == nil {
			t.Fatalf("case %d (%s) TS parseBurpRawRequest failed: err=%q", i, tc.name, resp.Error)
		}
		d := resp.Draft

		sendReq := draftToGoSendRequest(d)
		norm, err := NormalizeRequest(sendReq)
		if err != nil {
			t.Fatalf("case %d (%s) Go NormalizeRequest failed: %v", i, tc.name, err)
		}

		// 1. Method parity.
		if d.Method != tc.wantMethod || norm.Method != tc.wantMethod {
			t.Fatalf("case %d (%s) method mismatch: ts=%q go=%q want=%q", i, tc.name, d.Method, norm.Method, tc.wantMethod)
		}

		// 2. Scheme, Host, Path, and decoded Query parameter parity.
		if norm.ParsedURL.Scheme != tc.wantScheme || norm.ParsedURL.Host != tc.wantHost || norm.ParsedURL.Path != tc.wantPath {
			t.Fatalf("case %d (%s) URL target mismatch: got %s://%s%s, want %s://%s%s",
				i, tc.name,
				norm.ParsedURL.Scheme, norm.ParsedURL.Host, norm.ParsedURL.Path,
				tc.wantScheme, tc.wantHost, tc.wantPath,
			)
		}
		gotQuery, qErr := url.ParseQuery(norm.ParsedURL.RawQuery)
		if qErr != nil {
			t.Fatalf("case %d (%s) ParseQuery(%q): %v", i, tc.name, norm.ParsedURL.RawQuery, qErr)
		}
		if len(gotQuery) != len(tc.wantQuery) {
			t.Fatalf("case %d (%s) query key count mismatch: go=%v want=%v", i, tc.name, gotQuery, tc.wantQuery)
		}
		for k, wantVals := range tc.wantQuery {
			gotVals := gotQuery[k]
			if len(gotVals) != len(wantVals) {
				t.Fatalf("case %d (%s) query[%q] len mismatch: go=%v want=%v", i, tc.name, k, gotVals, wantVals)
			}
			for j := range wantVals {
				if gotVals[j] != wantVals[j] {
					t.Fatalf("case %d (%s) query[%q][%d] mismatch: go=%q want=%q", i, tc.name, k, j, gotVals[j], wantVals[j])
				}
			}
		}

		// 3. Plaintext credential & custom header conservation across TS Draft, TS Preview, and Go NormalizedRequest.
		if tc.wantBasicUser != "" || tc.wantBasicPass != "" {
			if d.Auth.Type != "basic" || d.Auth.Username != tc.wantBasicUser || d.Auth.Password != tc.wantBasicPass {
				t.Fatalf("case %d (%s) TS Basic auth mismatch: got %+v, want %q:%q", i, tc.name, d.Auth, tc.wantBasicUser, tc.wantBasicPass)
			}
			gotAuth := firstHeaderValue(norm.Headers, "Authorization")
			rawCreds, decErr := base64.StdEncoding.DecodeString(strings.TrimPrefix(gotAuth, "Basic "))
			if decErr != nil || string(rawCreds) != tc.wantBasicUser+":"+tc.wantBasicPass {
				t.Fatalf("case %d (%s) Go Basic auth credential loss: header=%q decoded=%q err=%v", i, tc.name, gotAuth, string(rawCreds), decErr)
			}
			if !strings.Contains(resp.Preview, "Authorization: "+gotAuth) || !strings.Contains(norm.RawRequest, "Authorization: "+gotAuth) {
				t.Fatalf("case %d (%s) Basic Authorization missing from TS preview or Go RawRequest", i, tc.name)
			}
		}
		if tc.wantBearer != "" {
			if d.Auth.Type != "bearer" || d.Auth.Token != tc.wantBearer {
				t.Fatalf("case %d (%s) TS Bearer token mismatch: got %+v, want %q", i, tc.name, d.Auth, tc.wantBearer)
			}
			wantHdr := "Bearer " + tc.wantBearer
			if got := firstHeaderValue(norm.Headers, "Authorization"); got != wantHdr {
				t.Fatalf("case %d (%s) Go Bearer header = %q, want %q", i, tc.name, got, wantHdr)
			}
			if !strings.Contains(resp.Preview, "Authorization: "+wantHdr) || !strings.Contains(norm.RawRequest, "Authorization: "+wantHdr) {
				t.Fatalf("case %d (%s) Bearer token altered between TS preview and Go RawRequest", i, tc.name)
			}
		}
		if tc.wantRawAuth != "" {
			if got := firstHeaderValue(norm.Headers, "Authorization"); got != tc.wantRawAuth {
				t.Fatalf("case %d (%s) custom Authorization = %q, want %q", i, tc.name, got, tc.wantRawAuth)
			}
		}
		if tc.wantProxyAuth != "" {
			if got := firstHeaderValue(norm.Headers, "Proxy-Authorization"); got != tc.wantProxyAuth {
				t.Fatalf("case %d (%s) Proxy-Authorization = %q, want %q", i, tc.name, got, tc.wantProxyAuth)
			}
			if !strings.Contains(resp.Preview, "Proxy-Authorization: "+tc.wantProxyAuth) || !strings.Contains(norm.RawRequest, "Proxy-Authorization: "+tc.wantProxyAuth) {
				t.Fatalf("case %d (%s) Proxy-Authorization missing from TS preview or Go RawRequest", i, tc.name)
			}
		}
		if tc.wantCookie != "" {
			if got := firstHeaderValue(norm.Headers, "Cookie"); got != tc.wantCookie {
				t.Fatalf("case %d (%s) Cookie = %q, want %q", i, tc.name, got, tc.wantCookie)
			}
			if !strings.Contains(resp.Preview, "Cookie: "+tc.wantCookie) || !strings.Contains(norm.RawRequest, "Cookie: "+tc.wantCookie) {
				t.Fatalf("case %d (%s) Cookie missing from TS preview or Go RawRequest", i, tc.name)
			}
		}
		for hk, hv := range tc.wantCustomHdrs {
			if got := firstHeaderValue(norm.Headers, hk); got != hv {
				t.Fatalf("case %d (%s) header %s = %q, want %q", i, tc.name, hk, got, hv)
			}
			if !strings.Contains(resp.Preview, hk+": "+hv) {
				t.Fatalf("case %d (%s) TS preview missing header %s: %s", i, tc.name, hk, hv)
			}
		}

		// 4. Body parity across JSON, XML, raw, urlencoded, and multipart form-data.
		switch {
		case tc.wantURLEncoded != nil:
			parsedForm, fErr := url.ParseQuery(string(norm.Body))
			if fErr != nil {
				t.Fatalf("case %d (%s) ParseQuery(body): %v", i, tc.name, fErr)
			}
			for fk, fv := range tc.wantURLEncoded {
				if parsedForm.Get(fk) != fv[0] {
					t.Fatalf("case %d (%s) urlencoded[%q] = %q, want %q", i, tc.name, fk, parsedForm.Get(fk), fv[0])
				}
			}
		case tc.wantMultipartKV != nil:
			for fk, fv := range tc.wantMultipartKV {
				if !bytes.Contains(norm.Body, []byte(fv)) {
					t.Fatalf("case %d (%s) multipart field %q value %q missing from Go body", i, tc.name, fk, fv)
				}
			}
		case string(norm.Body) != tc.wantBody:
			t.Fatalf("case %d (%s) body mismatch:\ngo  =%q\nwant=%q", i, tc.name, string(norm.Body), tc.wantBody)
		}
	}
}

func draftToGoSendRequest(d *tsRepeaterDraft) SendRequest {
	qps := make([]KeyValue, len(d.QueryParams))
	for i, p := range d.QueryParams {
		qps[i] = KeyValue(p)
	}
	hdrs := make([]KeyValue, len(d.Headers))
	for i, h := range d.Headers {
		hdrs[i] = KeyValue(h)
	}
	urlenc := make([]KeyValue, len(d.URLEncoded))
	for i, u := range d.URLEncoded {
		urlenc[i] = KeyValue(u)
	}
	fd := make([]FormDataItem, len(d.FormData))
	for i, f := range d.FormData {
		fd[i] = FormDataItem(f)
	}
	insecure := d.InsecureTLS
	return SendRequest{
		Method:          d.Method,
		URL:             d.URL,
		QueryParams:     qps,
		Headers:         hdrs,
		BodyType:        d.BodyType,
		BodyText:        d.BodyText,
		FormData:        fd,
		URLEncoded:      urlenc,
		Auth:            AuthConfig(d.Auth),
		TimeoutMS:       d.TimeoutMS,
		FollowRedirects: d.FollowRedirects,
		InsecureTLS:     &insecure,
		MaxBodyBytes:    DefaultMaxBodyBytes,
	}
}

func generateRawHTTPCases(count int) []rawHTTPTestCase {
	rng := rand.New(rand.NewPCG(0x485454505f5453, 0x474f5f5041524954))
	methods := []string{"GET", "POST", "PUT", "DELETE", "PATCH", "HEAD", "OPTIONS"}
	hosts := []struct {
		host   string
		scheme string
	}{
		{"127.0.0.1:8080", "http"},
		{"api.lab.internal:443", "https"},
		{"localhost:3000", "http"},
		{"10.20.30.40:9443", "https"},
	}
	basicUsers := []string{"admin", "svc_blue", "ops.lead", "researcher_01"}
	basicPasswords := []string{
		"p@ss:w0rd:with:colons!#$%",
		"S3cr3t^&*()_+-=[]{}|;,.<>?/~",
		"中文密码_Plaintext_2027!",
		"tok==/+$998877665544332211",
	}
	bearerTokens := []string{
		"eyJhbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9.eyJzdWIiOiJibHVlLXRlYW0ifQ.sig_123-abc_XYZ",
		"nnep_mcp_live_0123456789abcdef!@#$%^&*()",
		"pat_ghp_PlaintextTokenWithSymbols+=/~._-",
	}

	cases := make([]rawHTTPTestCase, 0, count)
	for i := range count {
		method := methods[i%len(methods)]
		hSpec := hosts[i%len(hosts)]
		defaultScheme := hSpec.scheme
		if hSpec.host == "api.lab.internal:443" {
			defaultScheme = "http" // :443 auto-promotes to https in parseBurpRawRequest
		}

		path := fmt.Sprintf("/v1/items/%d/inspect", i)
		qVals := url.Values{}
		qParts := make([]string, 0, 3)
		if i%4 != 0 {
			v1 := fmt.Sprintf("tok_%d!@$", i)
			v2 := fmt.Sprintf("k:v/中文/%d", rng.IntN(1000))
			qVals.Set("filter", v1)
			qVals.Set("cursor", v2)
			qParts = append(qParts, "filter="+url.QueryEscape(v1), "cursor="+url.QueryEscape(v2))
		}
		target := path
		if len(qParts) > 0 {
			target += "?" + strings.Join(qParts, "&")
		}

		tc := rawHTTPTestCase{
			name:           fmt.Sprintf("req_%02d_%s", i, method),
			defaultScheme:  defaultScheme,
			wantMethod:     method,
			wantScheme:     hSpec.scheme,
			wantHost:       hSpec.host,
			wantPath:       path,
			wantQuery:      qVals,
			wantCustomHdrs: make(map[string]string),
		}

		var lines []string
		if i%9 == 0 {
			lines = append(lines, fmt.Sprintf("%s %s://%s%s HTTP/1.1", method, hSpec.scheme, hSpec.host, target))
		} else {
			lines = append(lines, fmt.Sprintf("%s %s HTTP/1.1", method, target), "Host: "+hSpec.host)
		}

		switch i % 4 {
		case 0:
			u := basicUsers[i%len(basicUsers)]
			p := basicPasswords[i%len(basicPasswords)]
			tc.wantBasicUser = u
			tc.wantBasicPass = p
			b64 := base64.StdEncoding.EncodeToString([]byte(u + ":" + p))
			lines = append(lines, "Authorization: Basic "+b64)
		case 1:
			tok := bearerTokens[i%len(bearerTokens)]
			tc.wantBearer = tok
			lines = append(lines, "Authorization: Bearer "+tok)
		case 2:
			rawAuth := fmt.Sprintf("Digest username=\"admin_%d\", nonce=\"plain_nonce_%x\", response=\"abcdef\"", i, i*37)
			tc.wantRawAuth = rawAuth
			lines = append(lines, "Authorization: "+rawAuth)
		}

		proxyCreds := base64.StdEncoding.EncodeToString(fmt.Appendf(nil, "proxy_%d:prx_p@ss:%d!", i, i*13))
		tc.wantProxyAuth = "Basic " + proxyCreds
		lines = append(lines, "Proxy-Authorization: "+tc.wantProxyAuth)

		tc.wantCookie = fmt.Sprintf("SID=plain_sess_%d_%x; csrf_token=raw_csrf_%d!#$", i, rng.Uint32(), i)
		lines = append(lines, "Cookie: "+tc.wantCookie)

		apiKeyVal := fmt.Sprintf("sk-live-plaintext-%02d-%x", i, rng.Uint64())
		tc.wantCustomHdrs["X-API-Key"] = apiKeyVal
		lines = append(lines, "X-API-Key: "+apiKeyVal)

		var body string
		if method == "POST" || method == "PUT" || method == "PATCH" {
			switch i % 5 {
			case 0:
				lines = append(lines, "Content-Type: application/json")
				body = fmt.Sprintf(`{"id":%d,"__proto__":"safe","password":%q}`, i, basicPasswords[i%len(basicPasswords)])
				tc.wantBody = body
			case 1:
				lines = append(lines, "Content-Type: application/x-www-form-urlencoded")
				uv := url.Values{}
				uv.Set("client_secret", fmt.Sprintf("sec_%d:!@#$%%^&*()", i))
				uv.Set("grant_type", "client_credentials")
				body = uv.Encode()
				tc.wantURLEncoded = uv
			case 2:
				lines = append(lines, "Content-Type: application/xml")
				body = fmt.Sprintf(`<auth><token>plain_xml_secret_%d</token></auth>`, i)
				tc.wantBody = body
			case 3:
				boundary := fmt.Sprintf("----LabBoundary%02d", i)
				lines = append(lines, "Content-Type: multipart/form-data; boundary="+boundary)
				secVal := fmt.Sprintf("mp_secret_val_%d_!@#", i)
				body = fmt.Sprintf("--%s\r\nContent-Disposition: form-data; name=\"api_secret\"\r\n\r\n%s\r\n--%s--", boundary, secVal, boundary)
				tc.wantMultipartKV = map[string]string{"api_secret": secVal}
			default:
				lines = append(lines, "Content-Type: text/plain; charset=utf-8")
				body = fmt.Sprintf("raw-credential-payload-%d:ps=%s", i, bearerTokens[i%len(bearerTokens)])
				tc.wantBody = body
			}
		}

		lineSep := "\r\n"
		if i%6 == 0 {
			lineSep = "\n"
		}
		tc.raw = strings.Join(lines, lineSep) + lineSep + lineSep + body
		cases = append(cases, tc)
	}
	return cases
}
