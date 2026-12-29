package carrier

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"maps"
	"net/http"
	"net/url"
	"strings"
	"time"

	"noone/internal/comm/netdial"
	"noone/internal/comm/relay"
	"noone/internal/comm/traffic"
)

func newProfileHTTPRequest(ctx context.Context, endpoint string, profile traffic.TrafficProfile, customHeaders, customQuery map[string]string, wire []byte, now time.Time) (*http.Request, error) {
	return newProfileHTTPRequestWithCookies(ctx, endpoint, profile, customHeaders, customQuery, nil, wire, now)
}

func newProfileHTTPRequestWithCookies(ctx context.Context, endpoint string, profile traffic.TrafficProfile, customHeaders, customQuery map[string]string, sticky *netdial.StickyCookieStore, wire []byte, now time.Time) (*http.Request, error) {
	return newProfileHTTPRequestWithDynamic(ctx, endpoint, profile, customHeaders, customQuery, sticky, wire, now, relay.RequestMutation{}, nil)
}

func newProfileHTTPRequestWithDynamic(
	ctx context.Context,
	endpoint string,
	profile traffic.TrafficProfile,
	customHeaders, customQuery map[string]string,
	sticky *netdial.StickyCookieStore,
	wire []byte,
	now time.Time,
	mutation relay.RequestMutation,
	finalizeFn func(ctx context.Context, reqCtx relay.RequestContext) (relay.RequestMutation, error),
) (*http.Request, error) {
	var encoded traffic.FrameRequest
	var err error
	if len(mutation.Placeholders) > 0 || finalizeFn != nil {
		placeholders := mutation.Placeholders
		if placeholders == nil {
			placeholders = map[string]string{}
		}
		encoded, err = (traffic.HTTPFrameCodec{Profile: profile}).EncodeRequestWithDynamic(wire, now, placeholders)
	} else {
		encoded, err = (traffic.HTTPFrameCodec{Profile: profile}).EncodeRequest(wire, now)
	}
	if err != nil {
		return nil, &TransportError{Code: ErrCodeProtocolError, Message: err.Error(), Err: err}
	}
	if !traffic.IsBodyCarrier(profile.Request.Carrier.Type) {
		value := encoded.Headers[http.CanonicalHeaderKey(strings.TrimSpace(profile.Request.Carrier.FieldName))]
		if profile.Request.Carrier.Type == traffic.CarrierCookie {
			value = encoded.Cookies[profile.Request.Carrier.FieldName]
		}
		if profile.Request.Carrier.Type == traffic.CarrierQuery {
			value = encoded.Query[profile.Request.Carrier.FieldName]
		}
		if len(value) > traffic.MaxNonBodyCarrierBytes {
			return nil, &TransportError{Code: ErrCodePayloadTooLarge, Message: "encoded frame exceeds non-body carrier limit"}
		}
	}
	if len(mutation.FormFields) > 0 {
		isFormCT := strings.Contains(strings.ToLower(encoded.ContentType), "application/x-www-form-urlencoded")
		if isFormCT || profile.Request.Carrier.Type == traffic.CarrierFormField || len(encoded.Body) == 0 {
			oldSum := sha256.Sum256(encoded.Body)
			oldHash := hex.EncodeToString(oldSum[:])

			vals := url.Values{}
			if len(encoded.Body) > 0 {
				if parsed, parseErr := url.ParseQuery(string(encoded.Body)); parseErr == nil {
					vals = parsed
				}
			}
			for k, v := range mutation.FormFields {
				if strings.TrimSpace(k) != "" {
					vals.Set(k, v)
				}
			}
			encoded.Body = []byte(vals.Encode())
			if encoded.ContentType == "" {
				encoded.ContentType = "application/x-www-form-urlencoded"
			}

			newSum := sha256.Sum256(encoded.Body)
			newHash := hex.EncodeToString(newSum[:])
			if newHash != oldHash {
				for rawKey, rawVal := range profile.Request.Headers {
					if !strings.Contains(rawVal, "{{body_sha256}}") {
						continue
					}
					canonKey := http.CanonicalHeaderKey(strings.TrimSpace(rawKey))
					if cur, ok := encoded.Headers[canonKey]; ok {
						encoded.Headers[canonKey] = strings.ReplaceAll(cur, oldHash, newHash)
					}
				}
			}
		}
	}

	u, err := parseHTTPEndpointURL(endpoint)
	if err != nil {
		return nil, err
	}
	query := u.Query()
	for key, value := range customQuery {
		query.Set(key, value)
	}
	for key, value := range encoded.Query {
		query.Set(key, value)
	}
	for key, value := range mutation.Query {
		if strings.TrimSpace(key) != "" {
			query.Set(key, value)
		}
	}
	noise, err := profile.Request.Random.Generate()
	if err != nil {
		return nil, &TransportError{Code: ErrCodeProtocolError, Message: err.Error(), Err: err}
	}
	for key, value := range noise.Query {
		if !query.Has(key) {
			query.Set(key, value)
		}
	}
	u.RawQuery = query.Encode()

	if finalizeFn != nil {
		finalized, fErr := finalizeFn(ctx, relay.RequestContext{
			TargetURL:   u.String(),
			Method:      encoded.Method,
			SiteHeaders: customHeaders,
			SiteQuery:   customQuery,
			Body:        encoded.Body,
		})
		if fErr != nil {
			return nil, fErr
		}
		mutation = finalized
		if len(mutation.Query) > 0 {
			for key, value := range mutation.Query {
				if strings.TrimSpace(key) != "" {
					query.Set(key, value)
				}
			}
			u.RawQuery = query.Encode()
		}
	}

	var body io.Reader
	if len(encoded.Body) > 0 {
		body = bytes.NewReader(encoded.Body)
	}
	req, err := http.NewRequestWithContext(ctx, encoded.Method, u.String(), body)
	if err != nil {
		return nil, &TransportError{Code: ErrCodeInvalidEndpoint, Message: err.Error(), Err: err}
	}
	siteCookie := ""
	for key, value := range customHeaders {
		if strings.EqualFold(key, "Cookie") {
			siteCookie = value
			continue
		}
		req.Header.Set(key, value)
	}
	for key, value := range encoded.Headers {
		req.Header.Set(key, value)
	}
	if encoded.ContentType != "" {
		req.Header.Set("Content-Type", encoded.ContentType)
	}
	req.Header.Set("Accept-Encoding", "identity")
	for key, value := range noise.Headers {
		if _, exists := req.Header[http.CanonicalHeaderKey(key)]; !exists {
			req.Header.Set(key, value)
		}
	}
	mutationCookieHeader := ""
	for key, value := range mutation.Headers {
		if strings.TrimSpace(key) == "" {
			continue
		}
		if strings.EqualFold(key, "Cookie") {
			mutationCookieHeader = value
			continue
		}
		req.Header.Set(key, value)
	}

	cookies := encoded.Cookies
	if len(noise.Cookies) > 0 || len(mutation.Cookies) > 0 {
		cookies = make(map[string]string, len(encoded.Cookies)+len(noise.Cookies)+len(mutation.Cookies))
		maps.Copy(cookies, encoded.Cookies)
		for key, value := range noise.Cookies {
			if _, exists := cookies[key]; !exists {
				cookies[key] = value
			}
		}
		for key, value := range mutation.Cookies {
			if strings.TrimSpace(key) != "" {
				cookies[key] = value
			}
		}
	}
	var stickyCookies map[string]string
	if sticky != nil {
		stickyCookies = sticky.CookiesForRequest(u)
	}
	combinedSiteCookie := siteCookie
	if mutationCookieHeader != "" {
		if combinedSiteCookie != "" {
			combinedSiteCookie = combinedSiteCookie + "; " + mutationCookieHeader
		} else {
			combinedSiteCookie = mutationCookieHeader
		}
	}
	if cookie := mergeCookieHeaderWithSticky(stickyCookies, combinedSiteCookie, cookies); cookie != "" {
		req.Header.Set("Cookie", cookie)
	}
	return req, nil
}
