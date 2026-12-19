package traffic

import (
	"bytes"
	"net/http"
	"testing"
	"time"
)

func FuzzTrafficPayloadCodec(f *testing.F) {
	f.Add([]byte("nnep2-wire-frame-payload"))
	f.Add([]byte{})
	f.Add([]byte{0x00, 0xff, 0x7f, 0x80, '\r', '\n', '+', '/', '='})

	encodings := []string{EncodingRaw, EncodingBase64, EncodingBase64URL, EncodingHex}
	f.Fuzz(func(t *testing.T, wire []byte) {
		for _, enc := range encodings {
			encoded, err := EncodePayload(wire, enc)
			if err != nil {
				t.Fatalf("EncodePayload(%s) failed: %v", enc, err)
			}
			decoded, err := DecodePayload(encoded, enc)
			if err != nil {
				t.Fatalf("DecodePayload(%s) failed: %v", enc, err)
			}
			if !bytes.Equal(decoded, wire) {
				t.Fatalf("codec %s round-trip mismatch", enc)
			}
			// Arbitrary bytes fed into DecodePayload must never panic.
			_, _ = DecodePayload(wire, enc)
		}
	})
}

func FuzzTrafficProfileEncodeDecode(f *testing.F) {
	f.Add(uint8(0), []byte("hello-traffic-profile"), []byte("arbitrary-body"))
	f.Add(uint8(3), []byte{0x00, 0x01, 0x02, 0xff}, []byte(`{"data":"bad!"}`))
	f.Add(uint8(5), []byte{}, []byte{})

	builtins := BuiltinTrafficProfiles()
	if len(builtins) == 0 {
		f.Fatal("BuiltinTrafficProfiles returned empty slice")
	}
	fixedNow := time.Unix(1_700_000_000, 0).UTC()

	f.Fuzz(func(t *testing.T, profileIdx uint8, wire, rawResp []byte) {
		profile := builtins[int(profileIdx)%len(builtins)]
		if profile.EffectiveProtocol() != ProtocolHTTP {
			return
		}
		if len(wire) > 2048 {
			wire = wire[:2048]
		}
		if len(rawResp) > 4096 {
			rawResp = rawResp[:4096]
		}

		hashed, err := profile.WithHash()
		if err != nil {
			t.Fatalf("builtin profile %s WithHash: %v", profile.ID, err)
		}
		if err := hashed.VerifyHash(); err != nil {
			t.Fatalf("builtin profile %s VerifyHash: %v", profile.ID, err)
		}
		rehashed, err := hashed.WithHash()
		if err != nil {
			t.Fatalf("builtin profile %s second WithHash: %v", profile.ID, err)
		}
		if rehashed.Hash != hashed.Hash {
			t.Fatalf("WithHash not idempotent for %s: %s != %s", profile.ID, rehashed.Hash, hashed.Hash)
		}

		codec := HTTPFrameCodec{Profile: hashed}

		// Arbitrary untrusted response bytes must never panic on decode.
		_, _ = codec.DecodeResponseBody(rawResp)
		_, _ = codec.DecodeResponse(FrameResponse{
			StatusCode: hashed.Response.StatusCode,
			Headers: http.Header{
				"Content-Type": {hashed.Response.ContentType},
				"X-Data":       {string(rawResp)},
			},
			Body: rawResp,
		})

		if len(wire) == 0 {
			return
		}
		if maxReq := hashed.MaxEncodedRequestBytes(); maxReq > 0 && len(wire) > maxReq {
			wire = wire[:maxReq]
		}
		req, err := codec.EncodeRequest(wire, fixedNow)
		if err != nil {
			t.Fatalf("profile %s EncodeRequest(len=%d): %v", profile.ID, len(wire), err)
		}
		if req.Method == "" {
			t.Fatalf("profile %s EncodeRequest returned empty method", profile.ID)
		}

		preview, err := PreviewHTTPExchange(hashed, wire, fixedNow)
		if err != nil {
			t.Fatalf("profile %s PreviewHTTPExchange: %v", profile.ID, err)
		}
		if preview.ResponseText == "" || preview.RequestText == "" {
			t.Fatalf("profile %s PreviewHTTPExchange returned empty text", profile.ID)
		}

		if maxResp := hashed.MaxEncodedResponseBytes(); maxResp > 0 && len(wire) > maxResp {
			wire = wire[:maxResp]
		}
		encodedPayload, err := EncodePayload(wire, hashed.Response.Encoding)
		if err != nil {
			t.Fatalf("profile %s response EncodePayload: %v", profile.ID, err)
		}
		respBody, respHeaders, respCookies := encodeResponsePreview(hashed.Response, encodedPayload, fixedNow)
		if hashed.Response.ContentType != "" && respHeaders.Get("Content-Type") == "" {
			respHeaders.Set("Content-Type", hashed.Response.ContentType)
		}
		decoded, err := codec.DecodeResponse(FrameResponse{
			StatusCode: hashed.Response.StatusCode,
			Headers:    respHeaders,
			Cookies:    respCookies,
			Body:       respBody,
		})
		if err != nil {
			t.Fatalf("profile %s DecodeResponse failed: %v", profile.ID, err)
		}
		if !bytes.Equal(decoded, wire) {
			t.Fatalf("profile %s response round-trip mismatch", profile.ID)
		}
	})
}
