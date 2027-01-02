package relay

import (
	"encoding/json"
	"net/http"
	"reflect"
	"testing"
)

func FuzzRelayPipelineValidateAndExtract(f *testing.F) {
	validPipeline := PipelineSpec{
		ID:          "csrf-login-flow",
		Name:        "CSRF Token Pre-Flight",
		Version:     Version,
		Concurrency: ConcurrencySerial,
		Inputs: []InputFieldSpec{
			{Key: "api_user", Label: "API User", DefaultValue: "researcher"},
		},
		PreRequest: []StepSpec{
			{
				ID:   "fetch_csrf",
				Type: StepHTTPRequest,
				HTTPRequest: &HTTPRequestStepSpec{
					Method: "GET",
					Path:   "/login",
				},
			},
			{
				ID:   "extract_csrf",
				Type: StepExtract,
				Extract: &ExtractStepSpec{
					From:     ExtractFromLastBody,
					Mode:     ExtractHTMLAttr,
					Selector: "input[name=_csrf]",
					Attr:     "value",
					SaveTo:   "csrf_tok",
				},
			},
			{
				ID:   "encode_csrf",
				Type: StepTransform,
				Transform: &TransformStepSpec{
					Input: "{{vars.csrf_tok}}",
					Ops: []TransformOpSpec{
						{Op: TransformTrim},
						{Op: TransformBase64URLEncode},
					},
					SaveTo: "csrf_b64",
				},
			},
			{
				ID:   "inject_hdr",
				Type: StepSetRequest,
				SetRequest: &SetRequestStepSpec{
					Headers: map[string]string{"X-CSRF-Token": "{{vars.csrf_b64}}"},
				},
			},
		},
	}
	seedSpecBytes, err := json.Marshal(validPipeline)
	if err != nil {
		f.Fatalf("marshal seed pipeline: %v", err)
	}

	f.Add(
		seedSpecBytes,
		`<html><head><meta name="csrf-token" content="tok_plain_123"></head><body><form><input name="_csrf" value="plain_secret_token!@#"></form></body></html>`,
		`input[name=_csrf]`,
		`value`,
		uint8(0),
	)
	f.Add(
		[]byte(`{"id":"p2","name":"json","version":1,"concurrency":"independent"}`),
		`{"auth":{"token":"eyJhbGciOiJIUzI1NiJ9.secret","items":["zero","one"]}}`,
		`$.auth.items[1]`,
		`token`,
		uint8(4),
	)
	f.Add(
		[]byte(`{"id":"","version":99,"pre_request":[{"id":"s1","type":"unknown"}]}`),
		`unclosed [ json and <div attr="unterminated`,
		`([a-z]+`,
		`hmac-secret-key`,
		uint8(9),
	)

	allTransformOps := []string{
		TransformTrim,
		TransformLower,
		TransformUpper,
		TransformURLDecode,
		TransformURLEncode,
		TransformHTMLUnescape,
		TransformBase64Encode,
		TransformBase64Decode,
		TransformBase64URLEncode,
		TransformBase64URLDecode,
		TransformHexEncode,
		TransformHexDecode,
		TransformMD5Hex,
		TransformSHA1Hex,
		TransformSHA256Hex,
		TransformHMACSHA256Hex,
		TransformHMACSHA256B64,
		TransformReplace,
		TransformRegexReplace,
		TransformSlice,
	}

	allExtractModes := []string{
		ExtractRaw,
		ExtractHeader,
		ExtractCookie,
		ExtractRegex,
		ExtractJSONPath,
		ExtractHTMLAttr,
		ExtractHTMLMeta,
	}

	identityEval := func(s string) string { return s }

	f.Fuzz(func(t *testing.T, specJSON []byte, payload, expr, key string, modeSel uint8) {
		// 1. PipelineSpec JSON unmarshal, normalization idempotence, hash stability, and Validate() panic-freedom.
		var spec PipelineSpec
		if json.Unmarshal(specJSON, &spec) == nil {
			n1 := spec.Normalized()
			n2 := n1.Normalized()
			if !reflect.DeepEqual(n1, n2) {
				t.Fatalf("PipelineSpec.Normalized() is not idempotent")
			}
			h1 := spec.WithHash()
			h2 := n1.WithHash()
			if h1.SpecHash == "" || h1.SpecHash != h2.SpecHash {
				t.Fatalf("PipelineSpec.WithHash() unstable across normalization: %q vs %q", h1.SpecHash, h2.SpecHash)
			}
			_ = spec.Validate()
		}

		// 2. Transform codec round-trip invariants and arbitrary transform op panic-freedom.
		reversiblePairs := [][2]string{
			{TransformBase64Encode, TransformBase64Decode},
			{TransformBase64URLEncode, TransformBase64URLDecode},
			{TransformHexEncode, TransformHexDecode},
			{TransformURLEncode, TransformURLDecode},
		}
		pair := reversiblePairs[int(modeSel)%len(reversiblePairs)]
		got, err := applyTransformOps(payload, []TransformOpSpec{
			{Op: pair[0]},
			{Op: pair[1]},
		}, identityEval)
		if err != nil {
			t.Fatalf("reversible transform %s -> %s failed: %v", pair[0], pair[1], err)
		}
		if got != payload {
			t.Fatalf("reversible transform %s -> %s mismatch: got %q want %q", pair[0], pair[1], got, payload)
		}

		opName := allTransformOps[int(modeSel)%len(allTransformOps)]
		_, _ = applyTransformOps(payload, []TransformOpSpec{{
			Op:      opName,
			Key:     key,
			Old:     key,
			New:     expr,
			Pattern: expr,
			Start:   int(int8(modeSel)),
			End:     int(int8(modeSel >> 1)),
			HasEnd:  modeSel&1 == 1,
		}}, identityEval)

		// 3. Untrusted payload extraction panic-freedom across HTML, JSONPath, Regex, Headers, and Cookies.
		hdrs := http.Header{}
		if key != "" {
			hdrs.Set(key, payload)
		}
		var cookies []*http.Cookie
		if key != "" {
			cookies = append(cookies, &http.Cookie{Name: key, Value: payload})
		}
		src := extractSourceData{
			text:    payload,
			headers: hdrs,
			cookies: cookies,
			found:   true,
		}
		extMode := allExtractModes[int(modeSel)%len(allExtractModes)]
		extSpec := &ExtractStepSpec{
			From:         ExtractFromLastBody,
			Name:         key,
			Mode:         extMode,
			Pattern:      expr,
			Group:        int(modeSel % 4),
			Selector:     expr,
			Attr:         key,
			Path:         expr,
			SaveTo:       "out_var",
			Optional:     modeSel&2 != 0,
			DefaultValue: "fallback",
		}
		_, _ = executeExtract("pre_request", "fuzz_step", extSpec, src, identityEval)
	})
}
