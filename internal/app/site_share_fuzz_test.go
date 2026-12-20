package app_test

import (
	"strings"
	"testing"

	"noone/internal/app"
	"noone/internal/comm/traffic"
)

func FuzzDecodeAndValidateSiteShareLink(f *testing.F) {
	validProfile, err := traffic.DefaultTrafficProfile().WithCredentials("noone-fuzz-seed-password")
	if err == nil {
		if withHash, hErr := validProfile.WithHash(); hErr == nil {
			if link, encErr := app.EncodeSiteShareLink(app.SiteSharePayload{
				Version:        app.SiteShareFormatVersion,
				Name:           "FuzzSeedSite",
				Runtime:        "php",
				Endpoint:       "https://example.internal/index.php",
				PSKHex:         withHash.PSKHex,
				TrafficProfile: withHash,
			}); encErr == nil {
				f.Add(link)
				f.Add("Chat prefix " + link + "!")
			}
		}
	}
	f.Add("")
	f.Add("noone://site/v1/")
	f.Add("noone://site/v2/eJwBAAD__w==")
	f.Add("noone://site/v1/not-valid-zlib-stream")
	f.Add("https://example.com/not-a-share-link")

	f.Fuzz(func(t *testing.T, raw string) {
		extracted := app.ExtractSiteShareLinks(raw, nil)
		for _, candidate := range extracted {
			payload, errCode, err := app.DecodeAndValidateSiteShareLink(candidate)
			if err != nil {
				if strings.TrimSpace(errCode) == "" {
					t.Fatalf("DecodeAndValidateSiteShareLink returned error %v with empty errorCode", err)
				}
				continue
			}
			if payload == nil {
				t.Fatal("DecodeAndValidateSiteShareLink returned nil payload without error")
			}
			reencoded, encErr := app.EncodeSiteShareLink(*payload)
			if encErr != nil {
				t.Fatalf("EncodeSiteShareLink failed on validated payload: %v", encErr)
			}
			roundTrip, _, rtErr := app.DecodeAndValidateSiteShareLink(reencoded)
			if rtErr != nil {
				t.Fatalf("round-trip DecodeAndValidateSiteShareLink failed: %v", rtErr)
			}
			if roundTrip.Endpoint != payload.Endpoint || roundTrip.PSKHex != payload.PSKHex || roundTrip.Runtime != payload.Runtime {
				t.Fatalf("round-trip mismatch: got %+v, want %+v", roundTrip, payload)
			}
		}
	})
}
