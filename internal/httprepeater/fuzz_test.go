package httprepeater

import (
	"bytes"
	"compress/gzip"
	"encoding/base64"
	"strings"
	"testing"
)

func FuzzHTTPRepeaterNormalizeAndDecode(f *testing.F) {
	f.Add(
		"POST",
		"http://127.0.0.1:8080/api/v1/login?env=lab",
		"Bearer eyJhbGciOiJIUzI1NiJ9.super_secret_token!@#",
		"Basic cHJveHlfdXNlcjpwcm94eV9wQHNzOnNwbGl0",
		"SID=plain_cookie_123; csrf=tok_456$%^",
		"admin_user",
		"p@ss:w0rd!#$%^&*()/中文",
		`{"secret":"verbatim-value"}`,
		"Content-Type: application/json\r\nSet-Cookie: session=raw_token_xyz; HttpOnly\r\nWWW-Authenticate: Bearer realm=\"lab\"\r\n",
		[]byte(`{"ok":true,"token":"plaintext_resp_tok"}`),
		uint8(0),
	)
	f.Add(
		"GET",
		"https://example.internal:8443/debug",
		"CustomScheme raw-credential-token==/+$",
		"Bearer proxy_secret_999",
		"auth_tok=00112233445566778899aabbccddeeff",
		"svc:account",
		"",
		"",
		"Content-Type: application/octet-stream\r\n",
		[]byte{0x00, 0x01, 0xfe, 0xff},
		uint8(1),
	)
	f.Add(
		"PUT",
		"http://[::1]:9000/upload",
		"",
		"",
		"",
		"u",
		"p",
		"<xml><cred>plain</cred></xml>",
		"MalformedHeaderLineWithoutColon",
		[]byte("plain text response"),
		uint8(2),
	)

	bodyTypes := []string{"none", "json", "xml", "raw", "urlencoded", "form_data"}
	authTypes := []string{"none", "basic", "bearer", "api_key"}

	f.Fuzz(func(
		t *testing.T,
		method, rawURL, authVal, proxyAuthVal, cookieVal, user, pass, bodyText, respHdrRaw string,
		respBody []byte,
		mode uint8,
	) {
		insecure := mode&1 == 0
		authMode := authTypes[int(mode)%len(authTypes)]
		bodyType := bodyTypes[int(mode>>2)%len(bodyTypes)]

		var authCfg AuthConfig
		switch authMode {
		case "none":
			authCfg = AuthConfig{Type: "none"}
		case "basic":
			authCfg = AuthConfig{Type: "basic", Username: user, Password: pass, In: "header"}
		case "bearer":
			authCfg = AuthConfig{Type: "bearer", Token: authVal, In: "header"}
		case "api_key":
			inLoc := "header"
			if mode&2 != 0 {
				inLoc = "query"
			}
			authCfg = AuthConfig{Type: "api_key", Key: "X-API-Secret", Value: authVal, In: inLoc}
		}

		req := SendRequest{
			Method: method,
			URL:    rawURL,
			Headers: []KeyValue{
				{Key: "Authorization", Value: authVal, Enabled: authVal != ""},
				{Key: "Proxy-Authorization", Value: proxyAuthVal, Enabled: proxyAuthVal != ""},
				{Key: "Cookie", Value: cookieVal, Enabled: cookieVal != ""},
			},
			BodyType:   bodyType,
			BodyText:   bodyText,
			URLEncoded: []KeyValue{{Key: "secret_field", Value: bodyText, Enabled: true}},
			FormData: []FormDataItem{{
				Key:     "secret_part",
				Type:    "text",
				Value:   bodyText,
				Enabled: true,
			}},
			Auth:            authCfg,
			TimeoutMS:       DefaultTimeoutMS,
			FollowRedirects: mode&16 != 0,
			InsecureTLS:     &insecure,
			MaxBodyBytes:    DefaultMaxBodyBytes,
		}

		norm, err := NormalizeRequest(req)
		if err == nil {
			assertPlaintextCredentialConservation(t, req, norm)
		}

		// Also exercise a guaranteed-valid request envelope carrying sanitized single-line fuzz credentials
		// so every fuzz iteration tests verbatim plaintext credential conservation on Authorization / Proxy-Authorization / Cookie.
		cleanAuth := stripCRLF(authVal)
		cleanProxy := stripCRLF(proxyAuthVal)
		cleanCookie := stripCRLF(cookieVal)
		guaranteedReq := SendRequest{
			Method: "POST",
			URL:    "http://127.0.0.1:8080/fuzz",
			Headers: []KeyValue{
				{Key: "Authorization", Value: cleanAuth, Enabled: cleanAuth != ""},
				{Key: "Proxy-Authorization", Value: cleanProxy, Enabled: cleanProxy != ""},
				{Key: "Cookie", Value: cleanCookie, Enabled: cleanCookie != ""},
			},
			BodyType:     "raw",
			BodyText:     bodyText,
			Auth:         authCfg,
			TimeoutMS:    DefaultTimeoutMS,
			InsecureTLS:  &insecure,
			MaxBodyBytes: DefaultMaxBodyBytes,
		}
		switch authCfg.Type {
		case "bearer":
			guaranteedReq.Auth.Token = cleanAuth
		case "api_key":
			guaranteedReq.Auth.Value = cleanAuth
		}
		validNorm, vErr := NormalizeRequest(guaranteedReq)
		if vErr != nil {
			t.Fatalf("guaranteed valid NormalizeRequest failed: %v", vErr)
		}
		assertPlaintextCredentialConservation(t, guaranteedReq, validNorm)

		// Exercise DecodeResponse panic-freedom and response header verbatim conservation.
		wireBody := respBody
		zFlag := ""
		if mode&32 != 0 && len(respBody) <= 8192 {
			var gzBuf bytes.Buffer
			zw := gzip.NewWriter(&gzBuf)
			_, _ = zw.Write(respBody)
			_ = zw.Close()
			wireBody = gzBuf.Bytes()
			zFlag = "g"
		}
		data := map[string]any{
			"ok": "1",
			"sc": "200",
			"st": "OK",
			"pv": "HTTP/1.1",
			"rh": respHdrRaw,
			"rb": wireBody,
			"z":  zFlag,
		}
		if resp, decErr := DecodeResponse(validNorm, data, 15); decErr == nil {
			for _, h := range resp.Headers {
				if strings.EqualFold(h.Key, "Set-Cookie") || strings.EqualFold(h.Key, "WWW-Authenticate") {
					wantLine := h.Key + ": " + h.Value
					if !strings.Contains(resp.RawResponse, wantLine) {
						t.Fatalf("response credential header %q missing or altered in RawResponse:\n%s", wantLine, resp.RawResponse)
					}
				}
			}
		}
	})
}

func stripCRLF(s string) string {
	s = strings.ReplaceAll(s, "\r", "")
	s = strings.ReplaceAll(s, "\n", "")
	return strings.TrimSpace(s)
}

func assertPlaintextCredentialConservation(t *testing.T, req SendRequest, norm NormalizedRequest) {
	t.Helper()

	if wantProxy := strings.TrimSpace(firstEnabledKV(req.Headers, "Proxy-Authorization")); wantProxy != "" {
		gotProxy := firstHeaderValue(norm.Headers, "Proxy-Authorization")
		if gotProxy != wantProxy {
			t.Fatalf("Proxy-Authorization mutated/redacted: got %q want %q", gotProxy, wantProxy)
		}
		wantLine := "Proxy-Authorization: " + wantProxy + "\r\n"
		if !strings.Contains(norm.HeaderWire, wantLine) || !strings.Contains(norm.RawRequest, wantLine) {
			t.Fatalf("Proxy-Authorization line %q not preserved verbatim in wire/raw preview", wantLine)
		}
	}

	if wantCookie := strings.TrimSpace(firstEnabledKV(req.Headers, "Cookie")); wantCookie != "" {
		gotCookie := firstHeaderValue(norm.Headers, "Cookie")
		if gotCookie != wantCookie {
			t.Fatalf("Cookie mutated/redacted: got %q want %q", gotCookie, wantCookie)
		}
		wantLine := "Cookie: " + wantCookie + "\r\n"
		if !strings.Contains(norm.HeaderWire, wantLine) || !strings.Contains(norm.RawRequest, wantLine) {
			t.Fatalf("Cookie line %q not preserved verbatim in wire/raw preview", wantLine)
		}
	}

	switch strings.ToLower(strings.TrimSpace(req.Auth.Type)) {
	case "", "none":
		if wantAuth := strings.TrimSpace(firstEnabledKV(req.Headers, "Authorization")); wantAuth != "" {
			gotAuth := firstHeaderValue(norm.Headers, "Authorization")
			if gotAuth != wantAuth {
				t.Fatalf("Authorization mutated/redacted: got %q want %q", gotAuth, wantAuth)
			}
			wantLine := "Authorization: " + wantAuth + "\r\n"
			if !strings.Contains(norm.HeaderWire, wantLine) || !strings.Contains(norm.RawRequest, wantLine) {
				t.Fatalf("Authorization line %q not preserved verbatim in wire/raw preview", wantLine)
			}
		}
	case "basic":
		gotAuth := firstHeaderValue(norm.Headers, "Authorization")
		if !strings.HasPrefix(gotAuth, "Basic ") {
			t.Fatalf("expected Basic Authorization header, got %q", gotAuth)
		}
		decoded, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(gotAuth, "Basic "))
		if err != nil {
			t.Fatalf("Basic Authorization base64 decode failed: %v", err)
		}
		wantCreds := req.Auth.Username + ":" + req.Auth.Password
		if string(decoded) != wantCreds {
			t.Fatalf("Basic credentials mutated: got %q want %q", string(decoded), wantCreds)
		}
		wantLine := "Authorization: " + gotAuth + "\r\n"
		if !strings.Contains(norm.HeaderWire, wantLine) || !strings.Contains(norm.RawRequest, wantLine) {
			t.Fatalf("Basic Authorization line %q not preserved verbatim", wantLine)
		}
	case "bearer":
		if tok := strings.TrimSpace(req.Auth.Token); tok != "" {
			wantAuth := "Bearer " + tok
			gotAuth := firstHeaderValue(norm.Headers, "Authorization")
			if gotAuth != wantAuth {
				t.Fatalf("Bearer token mutated: got %q want %q", gotAuth, wantAuth)
			}
			wantLine := "Authorization: " + wantAuth + "\r\n"
			if !strings.Contains(norm.HeaderWire, wantLine) || !strings.Contains(norm.RawRequest, wantLine) {
				t.Fatalf("Bearer Authorization line %q not preserved verbatim", wantLine)
			}
		}
	case "api_key":
		inWhere := strings.ToLower(strings.TrimSpace(req.Auth.In))
		ak := strings.TrimSpace(req.Auth.Key)
		av := strings.TrimSpace(req.Auth.Value)
		if ak != "" && (inWhere == "" || inWhere == "header") {
			if got := firstHeaderValue(norm.Headers, ak); got != av {
				t.Fatalf("API key header %q mutated: got %q want %q", ak, got, av)
			}
		} else if ak != "" && inWhere == "query" {
			if got := norm.ParsedURL.Query().Get(ak); got != req.Auth.Value {
				t.Fatalf("API key query %q mutated: got %q want %q", ak, got, req.Auth.Value)
			}
		}
	}
}

func firstEnabledKV(items []KeyValue, key string) string {
	for _, it := range items {
		if it.Enabled && strings.EqualFold(strings.TrimSpace(it.Key), key) {
			return it.Value
		}
	}
	return ""
}
