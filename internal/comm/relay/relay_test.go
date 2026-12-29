package relay

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/hmac"
	"crypto/md5"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func builtinByID(t *testing.T, id string) PipelineSpec {
	t.Helper()
	for _, p := range BuiltinPipelines() {
		if p.ID == id {
			return p
		}
	}
	t.Fatalf("builtin pipeline %q not found", id)
	return PipelineSpec{}
}

func TestBuiltinPipelinesValidateAndHash(t *testing.T) {
	builtins := BuiltinPipelines()
	if len(builtins) != 5 {
		t.Fatalf("expected 5 builtin pipelines, got %d", len(builtins))
	}
	seenIDs := make(map[string]struct{}, len(builtins))
	for _, p := range builtins {
		if err := p.Validate(); err != nil {
			t.Fatalf("builtin %q failed Validate: %v", p.ID, err)
		}
		if p.SpecHash == "" || p.SpecHash != p.SpecHashValue() {
			t.Fatalf("builtin %q has mismatched SpecHash", p.ID)
		}
		if _, dup := seenIDs[p.ID]; dup {
			t.Fatalf("duplicate builtin id %q", p.ID)
		}
		seenIDs[p.ID] = struct{}{}
	}
}

func TestValidatePipelineConstraints(t *testing.T) {
	validBase := func() PipelineSpec {
		return PipelineSpec{
			ID:          "custom-v1",
			Name:        "Custom",
			Version:     Version,
			Concurrency: ConcurrencySerial,
			PreRequest: []StepSpec{
				{
					ID:   "s1",
					Type: StepSetVar,
					SetVar: &SetVarStepSpec{
						Assignments: []VarAssignmentSpec{{Name: "a", Value: "1"}},
					},
				},
			},
		}
	}

	if err := validBase().Validate(); err != nil {
		t.Fatalf("expected valid base pipeline, got %v", err)
	}

	cases := []struct {
		name   string
		mutate func(*PipelineSpec)
	}{
		{
			name:   "missing id",
			mutate: func(p *PipelineSpec) { p.ID = "" },
		},
		{
			name:   "missing name",
			mutate: func(p *PipelineSpec) { p.Name = "" },
		},
		{
			name:   "bad concurrency",
			mutate: func(p *PipelineSpec) { p.Concurrency = "parallel" },
		},
		{
			name: "too many inputs",
			mutate: func(p *PipelineSpec) {
				for i := range MaxInputs + 1 {
					p.Inputs = append(p.Inputs, InputFieldSpec{Key: fmt.Sprintf("k%d", i), Label: "L"})
				}
			},
		},
		{
			name: "duplicate step id in pre_request",
			mutate: func(p *PipelineSpec) {
				p.PreRequest = append(p.PreRequest, p.PreRequest[0])
			},
		},
		{
			name: "too many pre_request steps",
			mutate: func(p *PipelineSpec) {
				p.PreRequest = nil
				for i := range MaxPreRequestSteps + 1 {
					p.PreRequest = append(p.PreRequest, StepSpec{
						ID:   fmt.Sprintf("s%d", i),
						Type: StepSetVar,
						SetVar: &SetVarStepSpec{
							Assignments: []VarAssignmentSpec{{Name: "k", Value: "v"}},
						},
					})
				}
			},
		},
		{
			name: "too many post_response steps",
			mutate: func(p *PipelineSpec) {
				for i := range MaxPostResponseSteps + 1 {
					p.PostResponse = append(p.PostResponse, StepSpec{
						ID:   fmt.Sprintf("p%d", i),
						Type: StepSetVar,
						SetVar: &SetVarStepSpec{
							Assignments: []VarAssignmentSpec{{Name: "k", Value: "v"}},
						},
					})
				}
			},
		},
		{
			name: "set_request disallowed in post_response",
			mutate: func(p *PipelineSpec) {
				p.PostResponse = []StepSpec{{
					ID:         "bad",
					Type:       StepSetRequest,
					SetRequest: &SetRequestStepSpec{Headers: map[string]string{"X-A": "1"}},
				}}
			},
		},
		{
			name: "invalid step type",
			mutate: func(p *PipelineSpec) {
				p.PreRequest[0].Type = "exec_shell"
			},
		},
		{
			name: "invalid condition op",
			mutate: func(p *PipelineSpec) {
				p.PreRequest[0].When = &StepCondition{Var: "vars.a", Op: "regex_match"}
			},
		},
		{
			name: "invalid extract regex",
			mutate: func(p *PipelineSpec) {
				p.PreRequest = []StepSpec{{
					ID:   "ex",
					Type: StepExtract,
					Extract: &ExtractStepSpec{
						From:    ExtractFromLastBody,
						Mode:    ExtractRegex,
						Pattern: "([unclosed",
						SaveTo:  "tok",
					},
				}}
			},
		},
		{
			name: "invalid transform op",
			mutate: func(p *PipelineSpec) {
				p.PreRequest = []StepSpec{{
					ID:   "tr",
					Type: StepTransform,
					Transform: &TransformStepSpec{
						Input:  "abc",
						Ops:    []TransformOpSpec{{Op: "rot13"}},
						SaveTo: "out",
					},
				}}
			},
		},
		{
			name: "invalid transform regex_replace",
			mutate: func(p *PipelineSpec) {
				p.PreRequest = []StepSpec{{
					ID:   "tr",
					Type: StepTransform,
					Transform: &TransformStepSpec{
						Input:  "abc",
						Ops:    []TransformOpSpec{{Op: TransformRegexReplace, Pattern: "[bad", New: "x"}},
						SaveTo: "out",
					},
				}}
			},
		},
		{
			name: "invalid http_request scheme",
			mutate: func(p *PipelineSpec) {
				p.PreRequest = []StepSpec{{
					ID:   "req",
					Type: StepHTTPRequest,
					HTTPRequest: &HTTPRequestStepSpec{
						Path: "file:///etc/passwd",
					},
				}}
			},
		},
		{
			name: "http_request max redirects exceeded",
			mutate: func(p *PipelineSpec) {
				p.PreRequest = []StepSpec{{
					ID:   "req",
					Type: StepHTTPRequest,
					HTTPRequest: &HTTPRequestStepSpec{
						Path:         "/csrf",
						MaxRedirects: MaxRedirectsLimit + 1,
					},
				}}
			},
		},
		{
			name: "http_request timeout exceeded",
			mutate: func(p *PipelineSpec) {
				p.PreRequest = []StepSpec{{
					ID:   "req",
					Type: StepHTTPRequest,
					HTTPRequest: &HTTPRequestStepSpec{
						Path:      "/csrf",
						TimeoutMS: MaxStepTimeoutMS + 1,
					},
				}}
			},
		},
		{
			name: "retry policy max retries exceeded",
			mutate: func(p *PipelineSpec) {
				p.RetryPolicy = &RetryPolicySpec{MaxRetries: MaxRetriesLimit + 1}
			},
		},
		{
			name: "retry policy backoff exceeded",
			mutate: func(p *PipelineSpec) {
				p.RetryPolicy = &RetryPolicySpec{MaxRetries: 1, BackoffMS: MaxRetryBackoffMS + 1}
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := validBase()
			tc.mutate(&p)
			err := p.Validate()
			if err == nil {
				t.Fatalf("expected validation error for %s", tc.name)
			}
			var rErr *RelayError
			if !errors.As(err, &rErr) || rErr.ErrorCode() != ErrCodeInvalidPipeline {
				t.Fatalf("expected RelayError(%s), got %T: %v", ErrCodeInvalidPipeline, err, err)
			}
		})
	}
}

func TestAll20TransformOps(t *testing.T) {
	eval := func(s string) string {
		s = strings.ReplaceAll(s, "{{inputs.key}}", "secret-key")
		s = strings.ReplaceAll(s, "{{inputs.old}}", "foo")
		s = strings.ReplaceAll(s, "{{inputs.new}}", "bar")
		return s
	}

	md5Want := md5.Sum([]byte("hello"))
	sha1Want := sha1.Sum([]byte("hello"))
	sha256Want := sha256.Sum256([]byte("hello"))
	mac := hmac.New(sha256.New, []byte("secret-key"))
	mac.Write([]byte("msg"))
	hmacRaw := mac.Sum(nil)

	tests := []struct {
		name  string
		input string
		op    TransformOpSpec
		want  string
	}{
		{"trim", "  hi \t\n", TransformOpSpec{Op: TransformTrim}, "hi"},
		{"lower", "AbC", TransformOpSpec{Op: TransformLower}, "abc"},
		{"upper", "AbC", TransformOpSpec{Op: TransformUpper}, "ABC"},
		{"url_decode", "a%20b%2Bc", TransformOpSpec{Op: TransformURLDecode}, "a b+c"},
		{"url_encode", "a b+c", TransformOpSpec{Op: TransformURLEncode}, "a+b%2Bc"},
		{"html_unescape", "a&amp;b&lt;c&quot;", TransformOpSpec{Op: TransformHTMLUnescape}, `a&b<c"`},
		{"base64_encode", "hello?", TransformOpSpec{Op: TransformBase64Encode}, base64.StdEncoding.EncodeToString([]byte("hello?"))},
		{"base64_decode", base64.StdEncoding.EncodeToString([]byte("hello?")), TransformOpSpec{Op: TransformBase64Decode}, "hello?"},
		{"base64url_encode", "hello?>", TransformOpSpec{Op: TransformBase64URLEncode}, base64.RawURLEncoding.EncodeToString([]byte("hello?>"))},
		{"base64url_decode", base64.RawURLEncoding.EncodeToString([]byte("hello?>")), TransformOpSpec{Op: TransformBase64URLDecode}, "hello?>"},
		{"hex_encode", "hi!", TransformOpSpec{Op: TransformHexEncode}, hex.EncodeToString([]byte("hi!"))},
		{"hex_decode", "686921", TransformOpSpec{Op: TransformHexDecode}, "hi!"},
		{"md5_hex", "hello", TransformOpSpec{Op: TransformMD5Hex}, hex.EncodeToString(md5Want[:])},
		{"sha1_hex", "hello", TransformOpSpec{Op: TransformSHA1Hex}, hex.EncodeToString(sha1Want[:])},
		{"sha256_hex", "hello", TransformOpSpec{Op: TransformSHA256Hex}, hex.EncodeToString(sha256Want[:])},
		{"hmac_sha256_hex", "msg", TransformOpSpec{Op: TransformHMACSHA256Hex, Key: "{{inputs.key}}"}, hex.EncodeToString(hmacRaw)},
		{"hmac_sha256_base64", "msg", TransformOpSpec{Op: TransformHMACSHA256B64, Key: "{{inputs.key}}"}, base64.StdEncoding.EncodeToString(hmacRaw)},
		{"replace", "foo-1-foo", TransformOpSpec{Op: TransformReplace, Old: "{{inputs.old}}", New: "{{inputs.new}}"}, "bar-1-bar"},
		{"regex_replace", "tok=123&x=456", TransformOpSpec{Op: TransformRegexReplace, Pattern: `\d+`, New: "{{inputs.new}}"}, "tok=bar&x=bar"},
		{"slice_bounds", "abcdef", TransformOpSpec{Op: TransformSlice, Start: 1, End: 4, HasEnd: true}, "bcd"},
		{"slice_open_end", "abcdef", TransformOpSpec{Op: TransformSlice, Start: 2}, "cdef"},
		{"slice_clamp_overflow", "abc", TransformOpSpec{Op: TransformSlice, Start: -10, End: 99, HasEnd: true}, "abc"},
		{"slice_negative_end", "abcdef", TransformOpSpec{Op: TransformSlice, Start: 1, End: -1, HasEnd: true}, "bcde"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := applyTransformOps(tc.input, []TransformOpSpec{tc.op}, eval)
			if err != nil {
				t.Fatalf("applyTransformOps(%s): %v", tc.name, err)
			}
			if got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestExtractModesAndSources(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/html":
			http.SetCookie(w, &http.Cookie{Name: "XSRF-TOKEN", Value: "jar-cookie-123", Path: "/"})
			w.Header().Set("X-Custom-Token", "hdr-val-99")
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte(`<html><head><meta name="csrf-meta" content="meta-tok-77"></head><body><form><input type="hidden" id="tok-id" name="_token" value="form&amp;tok"></form></body></html>`))
		case "/json":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"data":{"items":[{"csrf":"arr-csrf-1","num":42}]}}`))
		}
	}))
	defer srv.Close()

	spec := PipelineSpec{
		ID:          "extract-all",
		Name:        "Extract All",
		Concurrency: ConcurrencyIndependent,
		PreRequest: []StepSpec{
			{ID: "get_html", Type: StepHTTPRequest, HTTPRequest: &HTTPRequestStepSpec{Path: "/html"}},
			{ID: "ex_html_attr", Type: StepExtract, Extract: &ExtractStepSpec{From: ExtractFromLastBody, Mode: ExtractHTMLAttr, Selector: `input[name="_token"]`, Attr: "value", SaveTo: "form_tok"}},
			{ID: "ex_html_id", Type: StepExtract, Extract: &ExtractStepSpec{From: ExtractFromLastBody, Mode: ExtractHTMLAttr, Selector: `#tok-id`, SaveTo: "id_tok"}},
			{ID: "ex_meta", Type: StepExtract, Extract: &ExtractStepSpec{From: ExtractFromLastBody, Mode: ExtractHTMLMeta, Name: "csrf-meta", SaveTo: "meta_tok"}},
			{ID: "ex_regex", Type: StepExtract, Extract: &ExtractStepSpec{From: ExtractFromLastBody, Mode: ExtractRegex, Pattern: `content="([^"]+)"`, SaveTo: "re_tok"}},
			{ID: "ex_hdr", Type: StepExtract, Extract: &ExtractStepSpec{From: ExtractFromLastHeader, Name: "x-custom-token", Mode: ExtractHeader, SaveTo: "hdr_tok"}},
			{ID: "ex_last_cookie", Type: StepExtract, Extract: &ExtractStepSpec{From: ExtractFromLastCookie, Name: "XSRF-TOKEN", Mode: ExtractCookie, SaveTo: "last_ck"}},
			{ID: "ex_jar", Type: StepExtract, Extract: &ExtractStepSpec{From: ExtractFromCookieJar, Name: "XSRF-TOKEN", Mode: ExtractCookie, SaveTo: "jar_ck"}},
			{ID: "ex_opt_missing", Type: StepExtract, Extract: &ExtractStepSpec{From: ExtractFromLastHeader, Name: "X-Missing", Mode: ExtractHeader, SaveTo: "opt_tok", Optional: true, DefaultValue: "fallback"}},
			{ID: "get_json", Type: StepHTTPRequest, HTTPRequest: &HTTPRequestStepSpec{Path: "/json"}},
			{ID: "ex_json_str", Type: StepExtract, Extract: &ExtractStepSpec{From: ExtractFromLastBody, Mode: ExtractJSONPath, Path: "$.data.items[0].csrf", SaveTo: "json_tok"}},
			{ID: "ex_json_num", Type: StepExtract, Extract: &ExtractStepSpec{From: ExtractFromLastBody, Mode: ExtractJSONPath, Path: "data.items[0].num", SaveTo: "json_num"}},
			{ID: "ex_var", Type: StepExtract, Extract: &ExtractStepSpec{From: ExtractFromVar, Name: "vars.json_tok", Mode: ExtractRegex, Pattern: `arr-([a-z]+)-\d+`, SaveTo: "var_sub"}},
			{
				ID:   "set_req",
				Type: StepSetRequest,
				SetRequest: &SetRequestStepSpec{
					Headers: map[string]string{
						"X-Form": "{{vars.form_tok}}",
						"X-ID":   "{{vars.id_tok}}",
						"X-Meta": "{{vars.meta_tok}}",
						"X-Re":   "{{vars.re_tok}}",
						"X-Hdr":  "{{vars.hdr_tok}}",
						"X-Ck":   "{{vars.last_ck}}",
						"X-Jar":  "{{vars.jar_ck}}",
						"X-Opt":  "{{vars.opt_tok}}",
						"X-JSON": "{{vars.json_tok}}:{{vars.json_num}}",
						"X-Var":  "{{vars.var_sub}}",
					},
				},
			},
		},
	}

	res := TestRun(context.Background(), TestRunRequest{
		Spec:     spec,
		Endpoint: srv.URL + "/api",
		Client:   srv.Client(),
	})
	if !res.OK {
		t.Fatalf("TestRun failed: %s", res.Error)
	}
	wantHeaders := map[string]string{
		"X-Form": "form&tok",
		"X-ID":   "form&tok",
		"X-Meta": "meta-tok-77",
		"X-Re":   "meta-tok-77",
		"X-Hdr":  "hdr-val-99",
		"X-Ck":   "jar-cookie-123",
		"X-Jar":  "jar-cookie-123",
		"X-Opt":  "fallback",
		"X-JSON": "arr-csrf-1:42",
		"X-Var":  "csrf",
	}
	for k, want := range wantHeaders {
		if got := res.Mutation.Headers[k]; got != want {
			t.Errorf("header %s = %q, want %q", k, got, want)
		}
	}

	// Non-optional missing extraction returns ErrCodeExtractNotFound.
	missingSpec := PipelineSpec{
		ID:          "missing-extract",
		Name:        "Missing",
		Concurrency: ConcurrencyIndependent,
		PreRequest: []StepSpec{
			{ID: "get_html", Type: StepHTTPRequest, HTTPRequest: &HTTPRequestStepSpec{Path: "/html"}},
			{ID: "ex_fail", Type: StepExtract, Extract: &ExtractStepSpec{From: ExtractFromLastHeader, Name: "X-Not-There", Mode: ExtractHeader, SaveTo: "tok"}},
		},
	}
	rt, err := NewRuntime(RuntimeOptions{Spec: missingSpec, Client: srv.Client()})
	if err != nil {
		t.Fatalf("NewRuntime: %v", err)
	}
	_, err = rt.BeforeRequest(context.Background(), RequestContext{TargetURL: srv.URL + "/api", Method: "POST"})
	var rErr *RelayError
	if !errors.As(err, &rErr) || rErr.Code != ErrCodeExtractNotFound {
		t.Fatalf("expected ErrCodeExtractNotFound, got %v", err)
	}
}

func TestHTTPRequestRedirectsGzipLimitAndHeaders(t *testing.T) {
	otherSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("cross-origin-secret"))
	}))
	defer otherSrv.Close()

	mainSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/redir-ok":
			http.SetCookie(w, &http.Cookie{Name: "hop1", Value: "v1", Path: "/"})
			http.Redirect(w, r, "/redir-final", http.StatusFound)
		case "/redir-final":
			c, err := r.Cookie("hop1")
			if err != nil || c.Value != "v1" {
				w.WriteHeader(http.StatusForbidden)
				return
			}
			w.Header().Set("Content-Encoding", "gzip")
			gz := gzip.NewWriter(w)
			_, _ = gz.Write([]byte(`{"token":"gz-tok-42","site_hdr":"` + r.Header.Get("X-Site-Base") + `"}`))
			_ = gz.Close()
		case "/redir-cross":
			http.Redirect(w, r, otherSrv.URL+"/steal", http.StatusFound)
		case "/redir-loop":
			http.Redirect(w, r, "/redir-loop", http.StatusFound)
		case "/too-large":
			_, _ = w.Write(bytes.Repeat([]byte("A"), MaxStepResponseBytes+64))
		}
	}))
	defer mainSrv.Close()

	// 1. Same-origin redirect + cookie propagation + gzip decode + inherited site header.
	okSpec := PipelineSpec{
		ID:          "redir-gz",
		Name:        "Redir Gzip",
		Concurrency: ConcurrencyIndependent,
		PreRequest: []StepSpec{
			{ID: "fetch", Type: StepHTTPRequest, HTTPRequest: &HTTPRequestStepSpec{Path: "/redir-ok"}},
			{ID: "tok", Type: StepExtract, Extract: &ExtractStepSpec{From: ExtractFromLastBody, Mode: ExtractJSONPath, Path: "token", SaveTo: "tok"}},
			{ID: "hdr", Type: StepExtract, Extract: &ExtractStepSpec{From: ExtractFromLastBody, Mode: ExtractJSONPath, Path: "site_hdr", SaveTo: "sh"}},
			{ID: "apply", Type: StepSetRequest, SetRequest: &SetRequestStepSpec{Headers: map[string]string{"X-Tok": "{{vars.tok}}", "X-SH": "{{vars.sh}}"}}},
		},
	}
	res := TestRun(context.Background(), TestRunRequest{
		Spec:        okSpec,
		Endpoint:    mainSrv.URL + "/ep",
		Client:      mainSrv.Client(),
		SiteHeaders: map[string]string{"X-Site-Base": "inherited-ok"},
	})
	if !res.OK {
		t.Fatalf("same-origin redirect + gzip failed: %s", res.Error)
	}
	if res.Mutation.Headers["X-Tok"] != "gz-tok-42" || res.Mutation.Headers["X-SH"] != "inherited-ok" {
		t.Fatalf("unexpected mutation: %+v", res.Mutation)
	}

	// 2. Cross-origin redirect blocked.
	crossSpec := PipelineSpec{
		ID:          "cross-redir",
		Name:        "Cross",
		Concurrency: ConcurrencyIndependent,
		PreRequest:  []StepSpec{{ID: "f", Type: StepHTTPRequest, HTTPRequest: &HTTPRequestStepSpec{Path: "/redir-cross"}}},
	}
	rt, _ := NewRuntime(RuntimeOptions{Spec: crossSpec, Client: mainSrv.Client()})
	_, err := rt.BeforeRequest(context.Background(), RequestContext{TargetURL: mainSrv.URL + "/ep"})
	var rErr *RelayError
	if !errors.As(err, &rErr) || rErr.Code != ErrCodeRedirectBlocked {
		t.Fatalf("expected ErrCodeRedirectBlocked for cross-origin, got %v", err)
	}

	// 3. HTTPS -> HTTP downgrade redirect blocked.
	tlsSrv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://"+r.Host+"/plain", http.StatusFound)
	}))
	defer tlsSrv.Close()
	downgradeSpec := PipelineSpec{
		ID:          "downgrade",
		Name:        "Downgrade",
		Concurrency: ConcurrencyIndependent,
		PreRequest:  []StepSpec{{ID: "f", Type: StepHTTPRequest, HTTPRequest: &HTTPRequestStepSpec{Path: "/start"}}},
	}
	rtTLS, _ := NewRuntime(RuntimeOptions{Spec: downgradeSpec, Client: tlsSrv.Client()})
	_, err = rtTLS.BeforeRequest(context.Background(), RequestContext{TargetURL: tlsSrv.URL + "/ep"})
	if !errors.As(err, &rErr) || rErr.Code != ErrCodeRedirectBlocked {
		t.Fatalf("expected ErrCodeRedirectBlocked for https->http downgrade, got %v", err)
	}

	// 4. Max redirects exceeded.
	loopSpec := PipelineSpec{
		ID:          "loop",
		Name:        "Loop",
		Concurrency: ConcurrencyIndependent,
		PreRequest:  []StepSpec{{ID: "f", Type: StepHTTPRequest, HTTPRequest: &HTTPRequestStepSpec{Path: "/redir-loop", MaxRedirects: 2}}},
	}
	rtLoop, _ := NewRuntime(RuntimeOptions{Spec: loopSpec, Client: mainSrv.Client()})
	_, err = rtLoop.BeforeRequest(context.Background(), RequestContext{TargetURL: mainSrv.URL + "/ep"})
	if !errors.As(err, &rErr) || rErr.Code != ErrCodeRedirectBlocked {
		t.Fatalf("expected ErrCodeRedirectBlocked for loop, got %v", err)
	}

	// 5. > 2 MiB response rejected with ErrCodeResponseTooLarge.
	bigSpec := PipelineSpec{
		ID:          "big",
		Name:        "Big",
		Concurrency: ConcurrencyIndependent,
		PreRequest:  []StepSpec{{ID: "f", Type: StepHTTPRequest, HTTPRequest: &HTTPRequestStepSpec{Path: "/too-large"}}},
	}
	rtBig, _ := NewRuntime(RuntimeOptions{Spec: bigSpec, Client: mainSrv.Client()})
	_, err = rtBig.BeforeRequest(context.Background(), RequestContext{TargetURL: mainSrv.URL + "/ep"})
	if !errors.As(err, &rErr) || rErr.Code != ErrCodeResponseTooLarge {
		t.Fatalf("expected ErrCodeResponseTooLarge, got %v", err)
	}
}

func TestHTTPRequestGzipRawLimitAndGzipBomb(t *testing.T) {
	// Pre-build a tiny gzip bomb (~3 KiB compressed -> 3 MiB zeros decompressed).
	var bombBuf bytes.Buffer
	gzBomb := gzip.NewWriter(&bombBuf)
	_, _ = gzBomb.Write(make([]byte, MaxStepResponseBytes+(1<<20)))
	_ = gzBomb.Close()
	if bombBuf.Len() >= 64*1024 {
		t.Fatalf("expected compact gzip bomb, got %d bytes", bombBuf.Len())
	}

	var sawAcceptEncoding atomic.Value
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sawAcceptEncoding.Store(r.Header.Get("Accept-Encoding"))
		switch r.URL.Path {
		case "/gzip-bomb":
			w.Header().Set("Content-Encoding", "gzip")
			_, _ = w.Write(bombBuf.Bytes())
		case "/raw-gzip-too-large":
			w.Header().Set("Content-Encoding", "gzip")
			// Raw compressed bytes themselves exceed 2 MiB (not even valid complete gzip when truncated).
			_, _ = w.Write(bytes.Repeat([]byte{0x1f, 0x8b, 0x08, 0x00}, (MaxStepResponseBytes/4)+64))
		}
	}))
	defer srv.Close()

	// 1. Small compressed gzip bomb rejected with ErrCodeResponseTooLarge.
	bombSpec := PipelineSpec{
		ID:          "gzip-bomb",
		Name:        "Gzip Bomb",
		Concurrency: ConcurrencyIndependent,
		PreRequest:  []StepSpec{{ID: "f", Type: StepHTTPRequest, HTTPRequest: &HTTPRequestStepSpec{Path: "/gzip-bomb"}}},
	}
	rtBomb, err := NewRuntime(RuntimeOptions{Spec: bombSpec, Client: srv.Client()})
	if err != nil {
		t.Fatalf("NewRuntime(bomb): %v", err)
	}
	_, err = rtBomb.BeforeRequest(context.Background(), RequestContext{TargetURL: srv.URL + "/ep"})
	var rErr *RelayError
	if !errors.As(err, &rErr) || rErr.Code != ErrCodeResponseTooLarge {
		t.Fatalf("expected ErrCodeResponseTooLarge for gzip bomb, got %v", err)
	}
	if ae, _ := sawAcceptEncoding.Load().(string); ae != "gzip" {
		t.Fatalf("expected explicit Accept-Encoding: gzip, got %q", ae)
	}

	// 2. Raw compressed body > 2 MiB rejected with ErrCodeResponseTooLarge (not ErrCodeHTTPFailed).
	rawBigSpec := PipelineSpec{
		ID:          "raw-gzip-big",
		Name:        "Raw Gzip Big",
		Concurrency: ConcurrencyIndependent,
		PreRequest:  []StepSpec{{ID: "f", Type: StepHTTPRequest, HTTPRequest: &HTTPRequestStepSpec{Path: "/raw-gzip-too-large"}}},
	}
	rtRawBig, err := NewRuntime(RuntimeOptions{Spec: rawBigSpec, Client: srv.Client()})
	if err != nil {
		t.Fatalf("NewRuntime(rawBig): %v", err)
	}
	_, err = rtRawBig.BeforeRequest(context.Background(), RequestContext{TargetURL: srv.URL + "/ep"})
	if !errors.As(err, &rErr) || rErr.Code != ErrCodeResponseTooLarge {
		t.Fatalf("expected ErrCodeResponseTooLarge for >2MiB raw compressed body, got %v", err)
	}
}

func TestBuiltinPipelinesEndToEnd(t *testing.T) {
	var bootstrapCalls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/login":
			_, _ = w.Write([]byte(`<form><input type="hidden" name="csrf_token" value="html-tok-1"></form>`))
		case "/api/csrf":
			if r.Method != http.MethodPost {
				w.WriteHeader(http.StatusMethodNotAllowed)
				return
			}
			_, _ = w.Write([]byte(`{"nested":{"tok":"json-tok-2"}}`))
		case "/cookie-init":
			bootstrapCalls.Add(1)
			http.SetCookie(w, &http.Cookie{Name: "XSRF-TOKEN", Value: "ck-tok-3", Path: "/"})
			w.WriteHeader(http.StatusOK)
		case "/api/bootstrap":
			w.Header().Set("X-CSRF-Token", "roll-1")
			w.WriteHeader(http.StatusOK)
		}
	}))
	defer srv.Close()

	// 1. HTML form token builtin.
	htmlRes := TestRun(context.Background(), TestRunRequest{
		Spec:     builtinByID(t, "relay-html-form-token-v1"),
		Endpoint: srv.URL + "/submit",
		Client:   srv.Client(),
	})
	if !htmlRes.OK || htmlRes.Mutation.Headers["X-CSRF-Token"] != "html-tok-1" || htmlRes.Mutation.Placeholders["csrf_token"] != "html-tok-1" {
		t.Fatalf("html builtin failed: %+v", htmlRes)
	}

	// 2. JSON token builtin.
	jsonRes := TestRun(context.Background(), TestRunRequest{
		Spec:     builtinByID(t, "relay-json-token-v1"),
		Endpoint: srv.URL + "/submit",
		Client:   srv.Client(),
		RelayVars: map[string]string{
			"http_method": "POST",
			"json_path":   "nested.tok",
		},
	})
	if !jsonRes.OK || jsonRes.Mutation.Headers["X-CSRF-Token"] != "json-tok-2" || jsonRes.Mutation.Placeholders["token"] != "json-tok-2" {
		t.Fatalf("json builtin failed: %+v", jsonRes)
	}

	// 3. Cookie header sync builtin (fetches bootstrap once, then skips on second call).
	jar, _ := cookiejar.New(nil)
	ckRT, err := NewRuntime(RuntimeOptions{
		Spec:      builtinByID(t, "relay-cookie-header-sync-v1"),
		RelayVars: map[string]string{"bootstrap_path": "/cookie-init"},
		Client:    srv.Client(),
		CookieJar: jar,
	})
	if err != nil {
		t.Fatalf("cookie runtime: %v", err)
	}
	for range 2 {
		prep, err := ckRT.BeforeRequest(context.Background(), RequestContext{TargetURL: srv.URL + "/ep", Method: "POST"})
		if err != nil {
			t.Fatalf("cookie BeforeRequest: %v", err)
		}
		if prep.Mutation.Headers["X-XSRF-TOKEN"] != "ck-tok-3" {
			t.Fatalf("got X-XSRF-TOKEN=%q, want ck-tok-3", prep.Mutation.Headers["X-XSRF-TOKEN"])
		}
	}
	if got := bootstrapCalls.Load(); got != 1 {
		t.Fatalf("expected 1 cookie bootstrap call, got %d", got)
	}

	// 4. Rolling response token builtin.
	rollRT, err := NewRuntime(RuntimeOptions{
		Spec:   builtinByID(t, "relay-rolling-token-v1"),
		Client: srv.Client(),
	})
	if err != nil {
		t.Fatalf("rolling runtime: %v", err)
	}
	prep1, err := rollRT.BeforeRequest(context.Background(), RequestContext{TargetURL: srv.URL + "/ep", Method: "POST"})
	if err != nil || prep1.Mutation.Headers["X-CSRF-Token"] != "roll-1" {
		t.Fatalf("rolling call 1 failed: %+v, err=%v", prep1, err)
	}
	respHdrs := http.Header{}
	respHdrs.Set("X-Next-Token", "roll-2")
	if err := rollRT.AfterResponse(context.Background(), ResponseContext{TargetURL: srv.URL + "/ep", StatusCode: 200, Headers: respHdrs}); err != nil {
		t.Fatalf("rolling AfterResponse: %v", err)
	}
	prep2, err := rollRT.BeforeRequest(context.Background(), RequestContext{TargetURL: srv.URL + "/ep", Method: "POST"})
	if err != nil || prep2.Mutation.Headers["X-CSRF-Token"] != "roll-2" {
		t.Fatalf("rolling call 2 failed: %+v, err=%v", prep2, err)
	}
	// ResetSession clears rolling token so bootstrap re-runs.
	rollRT.ResetSession()
	prep3, err := rollRT.BeforeRequest(context.Background(), RequestContext{TargetURL: srv.URL + "/ep", Method: "POST"})
	if err != nil || prep3.Mutation.Headers["X-CSRF-Token"] != "roll-1" {
		t.Fatalf("rolling call 3 after reset failed: %+v, err=%v", prep3, err)
	}

	// 5. HMAC request sign builtin (two-phase deferred body_sha256).
	fixedNow := time.Unix(1700000123, 0)
	hmacRT, err := NewRuntime(RuntimeOptions{
		Spec:      builtinByID(t, "relay-hmac-request-sign-v1"),
		RelayVars: map[string]string{"secret": "top-secret"},
		Now:       func() time.Time { return fixedNow },
	})
	if err != nil {
		t.Fatalf("hmac runtime: %v", err)
	}
	prepH, err := hmacRT.BeforeRequest(context.Background(), RequestContext{
		TargetURL: "https://example.test/api/v1/op",
		Method:    "POST",
	})
	if err != nil {
		t.Fatalf("hmac BeforeRequest: %v", err)
	}
	if len(prepH.State.DeferredSteps) != 2 {
		t.Fatalf("expected 2 deferred steps, got %d", len(prepH.State.DeferredSteps))
	}
	sampleBody := []byte(`{"hello":"world"}`)
	finalMut, err := hmacRT.FinalizeRequest(context.Background(), RequestContext{
		TargetURL: "https://example.test/api/v1/op",
		Method:    "POST",
		Body:      sampleBody,
	}, prepH)
	if err != nil {
		t.Fatalf("hmac FinalizeRequest: %v", err)
	}
	bodySum := sha256.Sum256(sampleBody)
	expectedMsg := fmt.Sprintf("%d\nPOST\n/api/v1/op\n%s", fixedNow.Unix(), hex.EncodeToString(bodySum[:]))
	mac := hmac.New(sha256.New, []byte("top-secret"))
	mac.Write([]byte(expectedMsg))
	wantSig := hex.EncodeToString(mac.Sum(nil))
	if finalMut.Headers["X-Timestamp"] != "1700000123" || finalMut.Headers["X-Signature"] != wantSig {
		t.Fatalf("hmac mismatch: got ts=%q sig=%q, want sig=%q", finalMut.Headers["X-Timestamp"], finalMut.Headers["X-Signature"], wantSig)
	}
}

func TestConcurrencyLeaseSerialAndCancel(t *testing.T) {
	rt, err := NewRuntime(RuntimeOptions{
		Spec: PipelineSpec{
			ID:          "serial-lease",
			Name:        "Serial",
			Concurrency: ConcurrencySerial,
		},
	})
	if err != nil {
		t.Fatalf("NewRuntime: %v", err)
	}
	lease1, err := rt.Acquire(context.Background())
	if err != nil {
		t.Fatalf("Acquire 1: %v", err)
	}
	cancelCtx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	if _, err := rt.Acquire(cancelCtx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected DeadlineExceeded while serial lease held, got %v", err)
	}

	var wg sync.WaitGroup
	acquired2 := make(chan struct{})
	wg.Go(func() {
		l2, aErr := rt.Acquire(context.Background())
		if aErr != nil {
			t.Errorf("Acquire 2 failed: %v", aErr)
			return
		}
		close(acquired2)
		l2.Release()
	})
	lease1.Release()
	// Idempotent second release must not panic or corrupt semaphore.
	lease1.Release()
	<-acquired2
	wg.Wait()
}

func TestShouldRetryPolicy(t *testing.T) {
	rt, err := NewRuntime(RuntimeOptions{
		Spec: PipelineSpec{
			ID:          "retry-test",
			Name:        "Retry",
			Concurrency: ConcurrencyIndependent,
			RetryPolicy: &RetryPolicySpec{
				OnStatus:       []int{403, 419},
				OnBodyContains: []string{"CSRF mismatch"},
				MaxRetries:     2,
				BackoffMS:      75,
			},
		},
	})
	if err != nil {
		t.Fatalf("NewRuntime: %v", err)
	}
	if ok, d := rt.ShouldRetry(0, 419, nil); !ok || d != 75*time.Millisecond {
		t.Fatalf("expected retry on 419 (75ms), got ok=%v d=%v", ok, d)
	}
	if ok, d := rt.ShouldRetry(1, 200, []byte("error: CSRF mismatch!")); !ok || d != 75*time.Millisecond {
		t.Fatalf("expected retry on body substring, got ok=%v d=%v", ok, d)
	}
	if ok, _ := rt.ShouldRetry(2, 403, nil); ok {
		t.Fatalf("expected retry exhausted at attempt=2")
	}
	if ok, _ := rt.ShouldRetry(0, 500, []byte("internal error")); ok {
		t.Fatalf("expected no retry on unmatched 500")
	}
}

func TestTemplateExpressionsAndConditions(t *testing.T) {
	u, _ := url.Parse("https://demo.example:8443/app/run")
	jar, _ := cookiejar.New(nil)
	jar.SetCookies(u, []*http.Cookie{{Name: "sid", Value: "sess-abc"}})

	fixedNow := time.Date(2026, 5, 1, 12, 30, 0, 0, time.UTC)
	spec := PipelineSpec{
		ID:          "cond-tmpl",
		Name:        "Cond Tmpl",
		Concurrency: ConcurrencyIndependent,
		Inputs:      []InputFieldSpec{{Key: "env", Label: "Env", DefaultValue: "prod"}},
		PreRequest: []StepSpec{
			{
				ID:   "skipped_eq",
				Type: StepSetVar,
				When: &StepCondition{Var: "inputs.env", Op: CondOpEq, Value: "dev"},
				SetVar: &SetVarStepSpec{
					Assignments: []VarAssignmentSpec{{Name: "flag", Value: "dev"}},
				},
			},
			{
				ID:   "run_neq",
				Type: StepSetVar,
				When: &StepCondition{Var: "inputs.env", Op: CondOpNeq, Value: "dev"},
				SetVar: &SetVarStepSpec{
					Assignments: []VarAssignmentSpec{
						{Name: "origin", Value: "{{req.origin}}"},
						{Name: "scheme", Value: "{{req.scheme}}"},
						{Name: "host", Value: "{{req.host}}"},
						{Name: "path", Value: "{{req.path}}"},
						{Name: "ck", Value: "{{cookie.sid}}"},
						{Name: "hdr", Value: "{{header.x-custom}}"},
						{Name: "r16", Value: "{{rand.hex16}}"},
						{Name: "r32", Value: "{{rand.hex32}}"},
						{Name: "ts", Value: "{{now.rfc3339}}"},
					},
				},
			},
			{
				ID:   "run_contains",
				Type: StepSetRequest,
				When: &StepCondition{Var: "vars.origin", Op: CondOpContains, Value: "demo.example"},
				SetRequest: &SetRequestStepSpec{
					Headers: map[string]string{
						"X-Origin": "{{vars.origin}}",
						"X-Info":   "{{vars.scheme}}|{{vars.host}}|{{vars.path}}|{{vars.ck}}|{{vars.hdr}}",
						"X-TS":     "{{vars.ts}}",
					},
				},
			},
		},
	}

	rt, err := NewRuntime(RuntimeOptions{
		Spec:        spec,
		CookieJar:   jar,
		SiteHeaders: map[string]string{"X-Custom": "hdr-val"},
		Now:         func() time.Time { return fixedNow },
	})
	if err != nil {
		t.Fatalf("NewRuntime: %v", err)
	}
	prep, traces, err := rt.beforeRequestInternal(context.Background(), RequestContext{
		TargetURL: u.String(),
		Method:    "POST",
	}, true)
	if err != nil {
		t.Fatalf("beforeRequestInternal: %v", err)
	}
	if len(traces) != 3 || !traces[0].Skipped || traces[1].Skipped || traces[2].Skipped {
		t.Fatalf("unexpected step traces: %+v", traces)
	}
	if prep.Mutation.Headers["X-Origin"] != "https://demo.example:8443" {
		t.Fatalf("unexpected X-Origin: %q", prep.Mutation.Headers["X-Origin"])
	}
	if prep.Mutation.Headers["X-Info"] != "https|demo.example:8443|/app/run|sess-abc|hdr-val" {
		t.Fatalf("unexpected X-Info: %q", prep.Mutation.Headers["X-Info"])
	}
	if prep.Mutation.Headers["X-TS"] != fixedNow.Format(time.RFC3339) {
		t.Fatalf("unexpected X-TS: %q", prep.Mutation.Headers["X-TS"])
	}
	if len(prep.State.Vars["r16"]) != 16 || len(prep.State.Vars["r32"]) != 32 {
		t.Fatalf("unexpected rand hex lengths: %d, %d", len(prep.State.Vars["r16"]), len(prep.State.Vars["r32"]))
	}
}
