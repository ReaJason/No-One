package carrier

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"strings"
	"time"

	"noone/internal/comm/traffic"
)

func newProfileHTTPRequest(ctx context.Context, endpoint string, profile traffic.TrafficProfile, customHeaders, customQuery map[string]string, wire []byte, now time.Time) (*http.Request, error) {
	encoded, err := (traffic.HTTPFrameCodec{Profile: profile}).EncodeRequest(wire, now)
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
	u.RawQuery = query.Encode()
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
	if cookie := mergeCookieHeader(siteCookie, encoded.Cookies); cookie != "" {
		req.Header.Set("Cookie", cookie)
	}
	return req, nil
}
