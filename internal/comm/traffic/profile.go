package traffic

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"maps"
	"math/big"
	"mime"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"noone/internal/comm/tlsfp"
)

const (
	CarrierRawBody        = "raw_body"
	CarrierTemplate       = "template"
	CarrierFormField      = "form_field"
	CarrierMultipartField = "multipart_field"
	CarrierHeader         = "header"
	CarrierCookie         = "cookie"
	CarrierQuery          = "query"
)

const (
	MaxWireFrameBytes           = 5 * 1024 * 1024
	MaxNonBodyCarrierBytes      = 4 * 1024
	maxNonBodyResponseBodyBytes = 1 * 1024 * 1024
	maxEncodedBodyHardLimit     = 12 * 1024 * 1024
	MaxChunkDelayMS             = 5000
)

const (
	EncodingRaw       = "raw"
	EncodingBase64    = "base64"
	EncodingBase64URL = "base64url"
	EncodingHex       = "hex"
)

const (
	ProtocolHTTP  = "http"
	ProtocolWS    = "ws"
	ProtocolDubbo = "dubbo"
)

type TrafficProfile struct {
	ID             string       `json:"id"`
	Name           string       `json:"name"`
	Description    string       `json:"description,omitempty"`
	Protocol       string       `json:"protocol,omitempty"`
	Password       string       `json:"password,omitempty"`
	PSKHex         string       `json:"psk_hex,omitempty"`
	TLSFingerprint string       `json:"tls_fingerprint,omitempty"`
	TLSJA3         string       `json:"tls_ja3,omitempty"`
	Builtin        bool         `json:"builtin"`
	Hash           string       `json:"hash"`
	Request        RequestSpec  `json:"request"`
	Response       ResponseSpec `json:"response"`
}

// GenerateProfilePassword returns a readable random connection password for a profile.
func GenerateProfilePassword() (string, error) {
	var buf [12]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return "", fmt.Errorf("traffic profile: generate password: %w", err)
	}
	return "noone-" + hex.EncodeToString(buf[:]), nil
}

// DerivePSKFromPassword deterministically maps a plaintext profile password (or a
// raw 64-character hex key) to a 32-byte NNEP/4.0 pre-shared key and lowercase hex.
func DerivePSKFromPassword(password string) ([]byte, string, error) {
	trimmed := strings.TrimSpace(password)
	if trimmed == "" {
		return nil, "", errors.New("traffic profile: connection password is required")
	}
	for _, r := range trimmed {
		if r < 0x20 || r == 0x7f {
			return nil, "", errors.New("traffic profile: connection password must not contain control characters")
		}
	}
	if len(trimmed) == 64 {
		if decoded, err := hex.DecodeString(trimmed); err == nil && len(decoded) == 32 {
			return decoded, strings.ToLower(trimmed), nil
		}
	}
	sum := sha256.Sum256([]byte("noone/profile-psk/v1:" + trimmed))
	return append([]byte(nil), sum[:]...), hex.EncodeToString(sum[:]), nil
}

// ResolvePSK returns the 32-byte NNEP/4.0 PSK and lowercase hex bound to this profile.
func (p TrafficProfile) ResolvePSK() ([]byte, string, error) {
	if strings.TrimSpace(p.Password) != "" {
		return DerivePSKFromPassword(p.Password)
	}
	trimmedHex := strings.TrimSpace(p.PSKHex)
	if trimmedHex == "" {
		return nil, "", errors.New("traffic profile: missing connection password")
	}
	if len(trimmedHex) != 64 {
		return nil, "", errors.New("traffic profile: psk_hex must be 64 hexadecimal characters")
	}
	decoded, err := hex.DecodeString(trimmedHex)
	if err != nil || len(decoded) != 32 {
		return nil, "", errors.New("traffic profile: psk_hex must be 64 hexadecimal characters")
	}
	return decoded, strings.ToLower(trimmedHex), nil
}

// WithCredentials populates both Password and PSKHex deterministically.
func (p TrafficProfile) WithCredentials(defaultPassword string) (TrafficProfile, error) {
	switch {
	case strings.TrimSpace(p.Password) != "":
		trimmed := strings.TrimSpace(p.Password)
		_, hexKey, err := DerivePSKFromPassword(trimmed)
		if err != nil {
			return TrafficProfile{}, err
		}
		p.Password = trimmed
		p.PSKHex = hexKey
	case strings.TrimSpace(p.PSKHex) != "":
		trimmedHex := strings.TrimSpace(p.PSKHex)
		if len(trimmedHex) != 64 {
			return TrafficProfile{}, errors.New("traffic profile: psk_hex must be 64 hexadecimal characters")
		}
		decoded, err := hex.DecodeString(trimmedHex)
		if err != nil || len(decoded) != 32 {
			return TrafficProfile{}, errors.New("traffic profile: psk_hex must be 64 hexadecimal characters")
		}
		p.PSKHex = strings.ToLower(hex.EncodeToString(decoded))
		p.Password = p.PSKHex
	default:
		pw := strings.TrimSpace(defaultPassword)
		if pw == "" {
			var err error
			pw, err = GenerateProfilePassword()
			if err != nil {
				return TrafficProfile{}, err
			}
		}
		_, hexKey, err := DerivePSKFromPassword(pw)
		if err != nil {
			return TrafficProfile{}, err
		}
		p.Password = pw
		p.PSKHex = hexKey
	}
	return p, nil
}

func (p TrafficProfile) EffectiveProtocol() string {
	switch strings.ToLower(strings.TrimSpace(p.Protocol)) {
	case ProtocolWS:
		return ProtocolWS
	case ProtocolDubbo:
		return ProtocolDubbo
	default:
		return ProtocolHTTP
	}
}

type MatchRule struct {
	Location string `json:"location"`
	Name     string `json:"name"`
	Op       string `json:"op"`
	Value    string `json:"value,omitempty"`
}

type RequestSpec struct {
	Method          string             `json:"method"`
	ContentType     string             `json:"content_type,omitempty"`
	Match           []MatchRule        `json:"match,omitempty"`
	Carrier         CarrierSpec        `json:"carrier"`
	Encoding        string             `json:"encoding"`
	Headers         map[string]string  `json:"headers,omitempty"`
	QueryParams     map[string]string  `json:"query_params,omitempty"`
	Cookies         map[string]string  `json:"cookies,omitempty"`
	Random          *RandomTrafficSpec `json:"random,omitempty"`
	ChunkDelayMinMS int                `json:"chunk_delay_min_ms,omitempty"`
	ChunkDelayMaxMS int                `json:"chunk_delay_max_ms,omitempty"`
}

type ResponseSpec struct {
	StatusCode          int               `json:"status_code"`
	ContentType         string            `json:"content_type"`
	Headers             map[string]string `json:"headers,omitempty"`
	Carrier             CarrierSpec       `json:"carrier"`
	Encoding            string            `json:"encoding"`
	FallbackStatus      int               `json:"fallback_status,omitempty"`
	FallbackContentType string            `json:"fallback_content_type,omitempty"`
	FallbackBody        string            `json:"fallback_body,omitempty"`
}

type CarrierSpec struct {
	Type            string            `json:"type"`
	Template        string            `json:"template,omitempty"`
	LeftAnchor      string            `json:"left_anchor,omitempty"`
	RightAnchor     string            `json:"right_anchor,omitempty"`
	FieldName       string            `json:"field_name,omitempty"`
	FileName        string            `json:"file_name,omitempty"`
	PartContentType string            `json:"part_content_type,omitempty"`
	ExtraFields     map[string]string `json:"extra_fields,omitempty"`
}

type FrameRequest struct {
	Method      string
	ContentType string
	Headers     map[string]string
	Query       map[string]string
	Cookies     map[string]string
	Body        []byte
}

type FrameResponse struct {
	StatusCode int
	Headers    http.Header
	Body       []byte
	Cookies    []*http.Cookie
}

type HTTPFrameCodec struct {
	Profile TrafficProfile
}

func DefaultTrafficProfile() TrafficProfile {
	profile := TrafficProfile{
		ID: "nnep-http-raw-v1", Name: "NNEP HTTP raw body", Builtin: true,
		Request: RequestSpec{
			Method:      http.MethodPost,
			ContentType: "application/octet-stream",
			Headers:     map[string]string{"X-Request-Id": "{{uuid}}", "X-Trace-Nonce": "{{rand_hex:12-24}}"},
			Carrier:     CarrierSpec{Type: CarrierRawBody},
			Encoding:    EncodingRaw,
		},
		Response: ResponseSpec{StatusCode: http.StatusOK, ContentType: "application/octet-stream", Carrier: CarrierSpec{Type: CarrierRawBody}, Encoding: EncodingRaw},
	}
	withHash, err := profile.WithHash()
	if err == nil {
		return withHash
	}
	return profile
}

func DefaultDubboTrafficProfile() TrafficProfile {
	profile := TrafficProfile{
		ID:          "nnep-dubbo-tcp-v1",
		Name:        "Dubbo TCP Bridge",
		Description: "Native Dubbo TCP bridge for Dubbo Exporter, Dubbo Service, and Dubbo Filter components.",
		Protocol:    ProtocolDubbo,
		Builtin:     true,
		Request: RequestSpec{
			Method:      http.MethodPost,
			ContentType: "application/octet-stream",
			Match:       []MatchRule{{Location: "header", Name: "X-Dubbo-Channel", Op: "exact", Value: "nnep"}},
			Headers:     map[string]string{"X-Dubbo-Channel": "nnep", "X-Request-Id": "{{uuid}}", "X-Trace-Nonce": "{{rand_hex:12-24}}"},
			Carrier:     CarrierSpec{Type: CarrierRawBody},
			Encoding:    EncodingRaw,
		},
		Response: ResponseSpec{
			StatusCode:  http.StatusOK,
			ContentType: "application/octet-stream",
			Carrier:     CarrierSpec{Type: CarrierRawBody},
			Encoding:    EncodingRaw,
		},
	}
	withHash, err := profile.WithHash()
	if err == nil {
		return withHash
	}
	return profile
}

func (p TrafficProfile) Normalized() TrafficProfile {
	if proto := strings.ToLower(strings.TrimSpace(p.Protocol)); proto != "" {
		p.Protocol = proto
	}
	p.Password = strings.TrimSpace(p.Password)
	p.PSKHex = strings.ToLower(strings.TrimSpace(p.PSKHex))
	p.TLSFingerprint = strings.ToLower(strings.TrimSpace(p.TLSFingerprint))
	p.TLSJA3 = strings.TrimSpace(p.TLSJA3)
	if p.TLSFingerprint == "" && p.TLSJA3 != "" {
		p.TLSFingerprint = tlsfp.PresetCustomJA3
	} else if p.TLSFingerprint != "" && p.TLSFingerprint != tlsfp.PresetCustomJA3 {
		p.TLSJA3 = ""
	}
	if p.Password != "" {
		if _, hexKey, err := DerivePSKFromPassword(p.Password); err == nil {
			p.PSKHex = hexKey
		}
	} else if len(p.PSKHex) == 64 {
		if _, hexKey, err := DerivePSKFromPassword(p.PSKHex); err == nil {
			p.Password = hexKey
			p.PSKHex = hexKey
		}
	}
	if strings.TrimSpace(p.Request.Method) == "" {
		p.Request.Method = http.MethodPost
	}
	p.Request.Method = strings.ToUpper(strings.TrimSpace(p.Request.Method))
	if p.Request.Carrier.Type == "" {
		p.Request.Carrier.Type = CarrierRawBody
	}
	if p.Request.Encoding == "" {
		p.Request.Encoding = EncodingRaw
	}
	if p.Response.StatusCode == 0 {
		p.Response.StatusCode = http.StatusOK
	}
	if p.Response.Carrier.Type == "" {
		p.Response.Carrier.Type = CarrierRawBody
	}
	if p.Response.Encoding == "" {
		p.Response.Encoding = EncodingRaw
	}
	if p.Response.FallbackStatus == 0 {
		p.Response.FallbackStatus = http.StatusOK
	}
	if p.Response.FallbackContentType == "" {
		p.Response.FallbackContentType = p.Response.ContentType
		if p.Response.FallbackContentType == "" {
			p.Response.FallbackContentType = "application/json"
		}
	}
	if p.Response.FallbackBody == "" {
		p.Response.FallbackBody = `{"status":"ok"}`
	}
	p.Request.Headers = normalizeHeaderMap(p.Request.Headers)
	p.Request.QueryParams = normalizeStringMap(p.Request.QueryParams)
	p.Request.Cookies = normalizeStringMap(p.Request.Cookies)
	p.Request.Carrier.ExtraFields = normalizeStringMap(p.Request.Carrier.ExtraFields)
	if p.Request.Random != nil {
		if !p.Request.Random.Enabled {
			p.Request.Random = nil
		} else {
			random := *p.Request.Random
			random.NormalizedForProtocol(p.EffectiveProtocol())
			p.Request.Random = &random
		}
	}
	if len(p.Request.Match) == 0 {
		p.Request.Match = nil
	}
	p.Response.Headers = normalizeHeaderMap(p.Response.Headers)
	p.Response.Carrier.ExtraFields = normalizeStringMap(p.Response.Carrier.ExtraFields)
	if p.Request.Carrier.Type == CarrierTemplate {
		p.Request.Carrier = normalizeTemplateCarrier(p.Request.Carrier)
	}
	if p.Response.Carrier.Type == CarrierTemplate {
		p.Response.Carrier = normalizeTemplateCarrier(p.Response.Carrier)
	}
	return p
}

func (p TrafficProfile) Validate() error {
	p = p.Normalized()
	if strings.TrimSpace(p.Hash) != "" {
		if err := p.VerifyHash(); err != nil {
			return err
		}
	}
	if p.Protocol != "" && p.Protocol != ProtocolHTTP && p.Protocol != ProtocolWS && p.Protocol != ProtocolDubbo {
		return fmt.Errorf("traffic profile: unsupported protocol %q", p.Protocol)
	}
	if _, _, _, err := tlsfp.ValidateConfig(p.TLSFingerprint, p.TLSJA3); err != nil {
		return fmt.Errorf("traffic profile: %w", err)
	}
	if p.Password != "" {
		if _, _, err := DerivePSKFromPassword(p.Password); err != nil {
			return err
		}
	} else if p.PSKHex != "" {
		if len(p.PSKHex) != 64 {
			return errors.New("traffic profile: psk_hex must be 64 hexadecimal characters")
		}
		if decoded, err := hex.DecodeString(p.PSKHex); err != nil || len(decoded) != 32 {
			return errors.New("traffic profile: psk_hex must be 64 hexadecimal characters")
		}
	}
	if p.Request.Method != http.MethodGet && p.Request.Method != http.MethodPost && p.Request.Method != http.MethodPut && p.Request.Method != http.MethodPatch {
		return fmt.Errorf("traffic profile: unsupported request method %q", p.Request.Method)
	}
	if err := validateEncoding(p.Request.Encoding); err != nil {
		return fmt.Errorf("traffic profile request: %w", err)
	}
	if err := validateEncoding(p.Response.Encoding); err != nil {
		return fmt.Errorf("traffic profile response: %w", err)
	}
	if err := validateCarrier(p.Request.Carrier, true); err != nil {
		return fmt.Errorf("traffic profile request: %w", err)
	}
	if err := validateCarrier(p.Response.Carrier, false); err != nil {
		return fmt.Errorf("traffic profile response: %w", err)
	}
	if p.Request.Method == http.MethodGet && IsBodyCarrier(p.Request.Carrier.Type) {
		return errors.New("traffic profile request: GET cannot carry a request body")
	}
	if p.EffectiveProtocol() == ProtocolWS {
		if p.Request.Method != http.MethodPost {
			return errors.New("traffic profile ws: bootstrap request method must be POST")
		}
		if p.Request.Carrier.Type != CarrierRawBody && p.Request.Carrier.Type != CarrierTemplate {
			return fmt.Errorf("traffic profile ws: unsupported request carrier %q", p.Request.Carrier.Type)
		}
		if p.Response.Carrier.Type != CarrierRawBody && p.Response.Carrier.Type != CarrierTemplate {
			return fmt.Errorf("traffic profile ws: unsupported response carrier %q", p.Response.Carrier.Type)
		}
		for _, rule := range p.Request.Match {
			if strings.EqualFold(strings.TrimSpace(rule.Location), "content_type") {
				return errors.New("traffic profile ws: content_type match rule is incompatible with WebSocket upgrade")
			}
		}
	}
	if p.EffectiveProtocol() == ProtocolDubbo {
		for _, rule := range p.Request.Match {
			if !strings.EqualFold(strings.TrimSpace(rule.Location), "header") {
				return fmt.Errorf("traffic profile dubbo: match location %q is not supported", rule.Location)
			}
		}
	}
	if err := validateCarrierEncoding(p.Request.Carrier.Type, p.Request.Encoding, true); err != nil {
		return fmt.Errorf("traffic profile request: %w", err)
	}
	if err := validateCarrierEncoding(p.Response.Carrier.Type, p.Response.Encoding, false); err != nil {
		return fmt.Errorf("traffic profile response: %w", err)
	}
	if p.Response.StatusCode < 100 || p.Response.StatusCode > 599 {
		return fmt.Errorf("traffic profile: invalid response status code %d", p.Response.StatusCode)
	}
	if p.Response.FallbackStatus < 100 || p.Response.FallbackStatus > 599 {
		return fmt.Errorf("traffic profile: invalid fallback status code %d", p.Response.FallbackStatus)
	}
	for _, rule := range p.Request.Match {
		if err := validateMatchRule(rule); err != nil {
			return fmt.Errorf("traffic profile request match: %w", err)
		}
	}
	if err := p.Request.Random.Validate(); err != nil {
		return fmt.Errorf("traffic profile request random: %w", err)
	}
	if err := validateChunkDelay(p.Request.ChunkDelayMinMS, p.Request.ChunkDelayMaxMS); err != nil {
		return fmt.Errorf("traffic profile request: %w", err)
	}
	if err := validateRequestPlaceholders(p.Request); err != nil {
		return fmt.Errorf("traffic profile request: %w", err)
	}
	if err := validateResponsePlaceholders(p.Response); err != nil {
		return fmt.Errorf("traffic profile response: %w", err)
	}
	if err := validateTemplateSelfCheck(p.Request.Carrier, true); err != nil {
		return fmt.Errorf("traffic profile request: %w", err)
	}
	if p.Request.Carrier.Type == CarrierTemplate && isJSONContentType(p.Request.ContentType) {
		sample := expandTemplate(strings.Replace(p.Request.Carrier.Template, "{{payload}}", "AA", 1), time.Unix(1700000000, 0))
		if !json.Valid([]byte(sample)) {
			return errors.New("traffic profile request: template is not valid JSON")
		}
	}
	if err := validateTemplateSelfCheck(p.Response.Carrier, false); err != nil {
		return fmt.Errorf("traffic profile response: %w", err)
	}
	if p.Response.Carrier.Type == CarrierTemplate && isJSONContentType(p.Response.ContentType) {
		sample := strings.Replace(p.Response.Carrier.Template, "{{payload}}", "AA", 1)
		if !json.Valid([]byte(sample)) {
			return errors.New("traffic profile response: template is not valid JSON")
		}
	}
	if isJSONContentType(p.Response.FallbackContentType) && p.Response.FallbackBody != "" {
		if !json.Valid([]byte(p.Response.FallbackBody)) {
			return errors.New("traffic profile response: fallback_body is not valid JSON")
		}
	}
	if err := validateHeaderMap(p.Request.Headers, true); err != nil {
		return fmt.Errorf("traffic profile request headers: %w", err)
	}
	if err := validateHeaderMap(p.Response.Headers, false); err != nil {
		return fmt.Errorf("traffic profile response headers: %w", err)
	}
	if err := validateProfileSelfMatch(p); err != nil {
		return err
	}
	return nil
}

func (p TrafficProfile) WithHash() (TrafficProfile, error) {
	p = p.Normalized()
	p.Hash = ""
	if err := p.Validate(); err != nil {
		return TrafficProfile{}, err
	}
	hash, err := p.ContractHash()
	if err != nil {
		return TrafficProfile{}, err
	}
	p.Hash = hash
	return p, nil
}

func (p TrafficProfile) ContractHash() (string, error) {
	p = p.Normalized()
	p.Hash = ""
	if err := validateProfileWithoutHash(p); err != nil {
		return "", err
	}
	reqForHash := p.Request
	reqForHash.Random = nil
	reqForHash.ChunkDelayMinMS = 0
	reqForHash.ChunkDelayMaxMS = 0
	canonical, err := json.Marshal(struct {
		Request  RequestSpec  `json:"request"`
		Response ResponseSpec `json:"response"`
	}{Request: reqForHash, Response: p.Response})
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(canonical)
	return hex.EncodeToString(sum[:]), nil
}

func ContractHash(p TrafficProfile) (string, error) { return p.ContractHash() }

func (p TrafficProfile) VerifyHash() error {
	if strings.TrimSpace(p.Hash) == "" {
		return nil
	}
	h := p.Hash
	p.Hash = ""
	withHash, err := p.WithHash()
	if err != nil {
		return err
	}
	if !strings.EqualFold(h, withHash.Hash) {
		return errors.New("traffic profile: hash mismatch")
	}
	return nil
}

func validateProfileWithoutHash(p TrafficProfile) error {
	p.Hash = ""
	return p.Validate()
}

func (c HTTPFrameCodec) EncodeRequest(wire []byte, now time.Time) (FrameRequest, error) {
	return c.EncodeRequestWithDynamic(wire, now, nil)
}

func (c HTTPFrameCodec) EncodeRequestWithDynamic(wire []byte, now time.Time, relayPlaceholders map[string]string) (FrameRequest, error) {
	p := c.Profile.Normalized()
	if err := p.Validate(); err != nil {
		return FrameRequest{}, err
	}
	encoded, err := EncodePayload(wire, p.Request.Encoding)
	if err != nil {
		return FrameRequest{}, err
	}
	return encodeCarrierWithDynamic(p.Request, encoded, now, relayPlaceholders)
}

func (c HTTPFrameCodec) DecodeResponse(resp FrameResponse) ([]byte, error) {
	p := c.Profile.Normalized()
	if err := p.Validate(); err != nil {
		return nil, err
	}
	if resp.StatusCode != p.Response.StatusCode {
		return nil, fmt.Errorf("traffic profile: expected HTTP %d, got %d", p.Response.StatusCode, resp.StatusCode)
	}
	if p.Response.ContentType != "" && !contentTypeMatches(resp.Headers.Get("Content-Type"), p.Response.ContentType) {
		return nil, fmt.Errorf("traffic profile: expected content type %q, got %q", p.Response.ContentType, resp.Headers.Get("Content-Type"))
	}
	for name, expected := range p.Response.Headers {
		if resp.Headers.Get(name) != expected {
			return nil, fmt.Errorf("traffic profile: expected response header %q=%q", name, expected)
		}
	}
	carrier, err := extractCarrier(p.Response.Carrier, resp)
	if err != nil {
		return nil, err
	}
	return DecodePayload(carrier, p.Response.Encoding)
}

func (c HTTPFrameCodec) DecodeResponseBody(body []byte) ([]byte, error) {
	p := c.Profile.Normalized()
	if err := p.Validate(); err != nil {
		return nil, err
	}
	var carrier []byte
	var err error
	switch p.Response.Carrier.Type {
	case CarrierRawBody:
		carrier = body
	case CarrierTemplate:
		carrier, err = extractAnchored(body, p.Response.Carrier.LeftAnchor, p.Response.Carrier.RightAnchor)
		if err != nil {
			return nil, err
		}
	default:
		return nil, fmt.Errorf("unsupported body response carrier %q", p.Response.Carrier.Type)
	}
	return DecodePayload(carrier, p.Response.Encoding)
}

func (c HTTPFrameCodec) MatchRequest(req *http.Request) bool {
	profile := c.Profile.Normalized()
	if !strings.EqualFold(req.Method, profile.Request.Method) {
		return false
	}
	if profile.Request.ContentType != "" && !contentTypeMatches(req.Header.Get("Content-Type"), profile.Request.ContentType) {
		return false
	}
	for _, rule := range profile.Request.Match {
		switch strings.ToLower(rule.Location) {
		case "header":
			values := req.Header.Values(rule.Name)
			matched := false
			for _, actual := range values {
				if matchValue(actual, rule.Op, rule.Value) {
					matched = true
					break
				}
			}
			if !matched {
				return false
			}
		case "query":
			values := req.URL.Query()[rule.Name]
			matched := false
			for _, actual := range values {
				if matchValue(actual, rule.Op, rule.Value) {
					matched = true
					break
				}
			}
			if !matched {
				return false
			}
		case "cookie":
			matched := false
			for _, cookie := range req.Cookies() {
				if cookie.Name == rule.Name && matchValue(cookie.Value, rule.Op, rule.Value) {
					matched = true
					break
				}
			}
			if !matched {
				return false
			}
		case "content_type":
			if !matchValue(req.Header.Get("Content-Type"), rule.Op, rule.Value) {
				return false
			}
		case "path":
			actual := ""
			if req.URL != nil {
				actual = req.URL.Path
			}
			if !matchValue(actual, rule.Op, rule.Value) {
				return false
			}
		default:
			return false
		}
	}
	return true
}

func IsHeaderTokenChar(c byte) bool {
	if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') {
		return true
	}
	switch c {
	case '!', '#', '$', '%', '&', '\'', '*', '+', '-', '.', '^', '_', '`', '|', '~':
		return true
	default:
		return false
	}
}

func IsBodyCarrier(carrier string) bool {
	switch carrier {
	case CarrierRawBody, CarrierTemplate, CarrierFormField, CarrierMultipartField:
		return true
	default:
		return false
	}
}

func validateEncoding(encoding string) error {
	switch strings.ToLower(strings.TrimSpace(encoding)) {
	case EncodingRaw, EncodingBase64, EncodingBase64URL, EncodingHex:
		return nil
	default:
		return fmt.Errorf("unsupported encoding %q", encoding)
	}
}

func validateCarrier(c CarrierSpec, isRequest bool) error {
	switch c.Type {
	case CarrierRawBody:
		return nil
	case CarrierTemplate:
		if strings.Count(c.Template, "{{payload}}") != 1 {
			return errors.New("template must contain exactly one {{payload}}")
		}
		if strings.Contains(c.LeftAnchor, "{{") || strings.Contains(c.RightAnchor, "{{") {
			return errors.New("template anchors cannot contain dynamic placeholders")
		}
		return nil
	case CarrierFormField, CarrierMultipartField, CarrierHeader, CarrierCookie, CarrierQuery:
		return validateCarrierFieldName(c, isRequest)
	default:
		return fmt.Errorf("unsupported carrier type %q", c.Type)
	}
}

func validateCarrierFieldName(c CarrierSpec, isRequest bool) error {
	field := strings.TrimSpace(c.FieldName)
	if field == "" {
		return fmt.Errorf("carrier %q requires field_name", c.Type)
	}
	if strings.ContainsAny(c.FieldName, "\r\n") {
		return fmt.Errorf("carrier %q field_name contains invalid characters", c.Type)
	}
	switch c.Type {
	case CarrierHeader:
		return validateCarrierHeaderName(c.FieldName, field, isRequest)
	case CarrierCookie:
		if strings.ContainsAny(field, ";= \t") {
			return fmt.Errorf("carrier cookie field_name %q contains invalid characters", c.FieldName)
		}
	case CarrierMultipartField:
		if strings.ContainsAny(c.FileName, "\r\n") || strings.ContainsAny(c.PartContentType, "\r\n") {
			return errors.New("multipart carrier metadata contains invalid characters")
		}
	}
	return nil
}

func validateCarrierHeaderName(raw, field string, isRequest bool) error {
	for i := 0; i < len(field); i++ {
		if !IsHeaderTokenChar(field[i]) {
			return fmt.Errorf("carrier header field_name %q contains invalid characters", raw)
		}
	}
	switch strings.ToLower(field) {
	case "content-length", "transfer-encoding", "content-type":
		return fmt.Errorf("carrier header %q is reserved by framing", raw)
	case "cookie":
		if isRequest {
			return fmt.Errorf("carrier header %q is reserved by request cookies", raw)
		}
	case "set-cookie":
		if !isRequest {
			return fmt.Errorf("carrier header %q is reserved by response cookies", raw)
		}
	}
	return nil
}

func validateCarrierEncoding(carrier, encoding string, request bool) error {
	carrier = strings.ToLower(strings.TrimSpace(carrier))
	encoding = strings.ToLower(strings.TrimSpace(encoding))
	allowed := map[string]bool{EncodingRaw: true, EncodingBase64: true, EncodingBase64URL: true, EncodingHex: true}
	switch carrier {
	case CarrierRawBody, CarrierMultipartField:
	case CarrierTemplate:
		delete(allowed, EncodingRaw)
	case CarrierFormField, CarrierHeader, CarrierCookie, CarrierQuery:
		delete(allowed, EncodingRaw)
		delete(allowed, EncodingBase64)
	}
	if !request && carrier != CarrierRawBody && carrier != CarrierTemplate && carrier != CarrierHeader && carrier != CarrierCookie {
		return fmt.Errorf("carrier %q is not supported for responses", carrier)
	}
	if !allowed[encoding] {
		return fmt.Errorf("encoding %q is not valid for carrier %q", encoding, carrier)
	}
	return nil
}

func normalizeTemplateCarrier(c CarrierSpec) CarrierSpec {
	if c.LeftAnchor != "" || c.RightAnchor != "" || strings.Count(c.Template, "{{payload}}") != 1 {
		return c
	}
	left, right, ok := strings.Cut(c.Template, "{{payload}}")
	if !ok {
		return c
	}
	if marker := strings.LastIndex(left, "}}"); marker >= 0 {
		left = left[marker+2:]
	}
	if marker := strings.Index(right, "{{"); marker >= 0 {
		right = right[:marker]
	}
	if left != "" || right != "" {
		c.LeftAnchor = left
		c.RightAnchor = right
	}
	return c
}

func validateTemplateSelfCheck(c CarrierSpec, allowDynamic bool) error {
	if c.Type != CarrierTemplate {
		return nil
	}
	if strings.Count(c.Template, "{{payload}}") != 1 {
		return errors.New("template must contain exactly one {{payload}}")
	}
	sentinel := "__NOONE_TRAFFIC_SENTINEL__"
	rendered := strings.Replace(c.Template, "{{payload}}", sentinel, 1)
	if allowDynamic {
		rendered = expandTemplate(rendered, time.Unix(1700000000, 0))
	}
	got, err := extractAnchored([]byte(rendered), c.LeftAnchor, c.RightAnchor)
	if err != nil {
		return fmt.Errorf("template anchors do not extract payload: %w", err)
	}
	if string(got) != sentinel {
		return errors.New("template anchors do not round-trip payload")
	}
	return nil
}

func validateProfileSelfMatch(p TrafficProfile) error {
	if len(p.Request.Match) == 0 {
		return nil
	}
	if p.EffectiveProtocol() == ProtocolDubbo {
		headers, err := buildDubboRequestHeaders(
			p,
			[]byte("traffic-profile-self-check"),
			time.Unix(1700000000, 0),
			nil,
		)
		if err != nil {
			return fmt.Errorf("traffic profile request self-check: %w", err)
		}
		for _, rule := range p.Request.Match {
			if !matchValue(findHeaderValueFold(headers, rule.Name), rule.Op, rule.Value) {
				return errors.New("traffic profile request self-check: encoded request does not satisfy its match rules")
			}
		}
		return nil
	}
	payload, err := EncodePayload([]byte("traffic-profile-self-check"), p.Request.Encoding)
	if err != nil {
		return fmt.Errorf("traffic profile request self-check: %w", err)
	}
	frame, err := encodeCarrier(p.Request, payload, time.Unix(1700000000, 0))
	if err != nil {
		return fmt.Errorf("traffic profile request self-check: %w", err)
	}
	req, err := http.NewRequest(frame.Method, "http://profile.invalid/", bytes.NewReader(frame.Body))
	if err != nil {
		return fmt.Errorf("traffic profile request self-check: %w", err)
	}
	if frame.ContentType != "" {
		req.Header.Set("Content-Type", frame.ContentType)
	}
	for name, value := range frame.Headers {
		req.Header.Set(name, value)
	}
	for name, value := range frame.Query {
		query := req.URL.Query()
		query.Set(name, value)
		req.URL.RawQuery = query.Encode()
	}
	for name, value := range frame.Cookies {
		req.AddCookie(&http.Cookie{Name: name, Value: value})
	}
	withoutPath := p
	withoutPath.Request.Match = make([]MatchRule, 0, len(p.Request.Match))
	for _, rule := range p.Request.Match {
		if strings.EqualFold(rule.Location, "path") {
			continue
		}
		withoutPath.Request.Match = append(withoutPath.Request.Match, rule)
	}
	if !(HTTPFrameCodec{Profile: withoutPath}).MatchRequest(req) {
		return errors.New("traffic profile request self-check: encoded request does not satisfy its match rules")
	}
	return nil
}

func validateMatchRule(rule MatchRule) error {
	switch strings.ToLower(strings.TrimSpace(rule.Location)) {
	case "header", "query", "cookie":
		if strings.TrimSpace(rule.Name) == "" {
			return errors.New("name is required")
		}
	case "content_type", "path":
		if strings.TrimSpace(rule.Name) != "" && strings.ContainsAny(rule.Name, "\r\n") {
			return errors.New("name contains invalid characters")
		}
	default:
		return fmt.Errorf("unsupported location %q", rule.Location)
	}
	switch strings.ToLower(strings.TrimSpace(rule.Op)) {
	case "exact", "prefix", "contains", "exists":
	default:
		return fmt.Errorf("unsupported operation %q", rule.Op)
	}
	if strings.EqualFold(rule.Op, "exists") && strings.TrimSpace(rule.Value) != "" {
		return errors.New("exists operation does not accept a value")
	}
	return nil
}

func validateHeaderMap(headers map[string]string, isRequest bool) error {
	for key, value := range headers {
		trimmed := strings.TrimSpace(key)
		if trimmed == "" || strings.ContainsAny(key, "\r\n") || strings.ContainsAny(value, "\r\n") {
			return fmt.Errorf("invalid header %q", key)
		}
		lower := strings.ToLower(trimmed)
		if strings.HasPrefix(lower, "x-nnep-") {
			return fmt.Errorf("header %q is reserved by NNEP protocol", key)
		}
		switch lower {
		case "content-length", "transfer-encoding", "content-type":
			return fmt.Errorf("header %q is reserved by framing", key)
		case "set-cookie":
			if !isRequest {
				return fmt.Errorf("header %q is reserved by response cookie carrier", key)
			}
		}
	}
	return nil
}

func normalizeHeaderMap(headers map[string]string) map[string]string {
	if len(headers) == 0 {
		return nil
	}
	out := make(map[string]string, len(headers))
	for key, value := range headers {
		trimmed := strings.TrimSpace(key)
		if trimmed == "" {
			out[key] = value
			continue
		}
		out[http.CanonicalHeaderKey(trimmed)] = value
	}
	return out
}

func normalizeStringMap(values map[string]string) map[string]string {
	if len(values) == 0 {
		return nil
	}
	return cloneMap(values)
}

func isJSONContentType(ct string) bool {
	if strings.TrimSpace(ct) == "" {
		return false
	}
	media, _, err := mime.ParseMediaType(ct)
	if err != nil {
		return strings.HasPrefix(strings.ToLower(strings.TrimSpace(ct)), "application/json")
	}
	return strings.EqualFold(media, "application/json") || strings.HasSuffix(strings.ToLower(media), "+json")
}

func validateRequestPlaceholders(spec RequestSpec) error {
	if err := validatePlaceholders(spec.ContentType, false, false, true); err != nil {
		return fmt.Errorf("content_type: %w", err)
	}
	if spec.Carrier.Type == CarrierTemplate {
		if err := validatePlaceholders(spec.Carrier.Template, true, false, true); err != nil {
			return fmt.Errorf("template: %w", err)
		}
	}
	for k, v := range spec.Headers {
		if err := validatePlaceholders(v, false, true, true); err != nil {
			return fmt.Errorf("header %q: %w", k, err)
		}
	}
	for k, v := range spec.QueryParams {
		if err := validatePlaceholders(v, false, false, true); err != nil {
			return fmt.Errorf("query_params %q: %w", k, err)
		}
	}
	for k, v := range spec.Cookies {
		if err := validatePlaceholders(v, false, false, true); err != nil {
			return fmt.Errorf("cookies %q: %w", k, err)
		}
	}
	for k, v := range spec.Carrier.ExtraFields {
		if err := validatePlaceholders(v, false, false, true); err != nil {
			return fmt.Errorf("extra_fields %q: %w", k, err)
		}
	}
	return nil
}

func validateResponsePlaceholders(spec ResponseSpec) error {
	if err := validatePlaceholders(spec.ContentType, false, false, false); err != nil {
		return fmt.Errorf("content_type: %w", err)
	}
	if err := validatePlaceholders(spec.FallbackContentType, false, false, false); err != nil {
		return fmt.Errorf("fallback_content_type: %w", err)
	}
	if err := validatePlaceholders(spec.FallbackBody, false, false, false); err != nil {
		return fmt.Errorf("fallback_body: %w", err)
	}
	for k, v := range spec.Headers {
		if err := validatePlaceholders(v, false, false, false); err != nil {
			return fmt.Errorf("header %q: %w", k, err)
		}
	}
	if spec.Carrier.Type == CarrierTemplate {
		if err := validatePlaceholders(spec.Carrier.Template, true, false, false); err != nil {
			return fmt.Errorf("template: %w", err)
		}
	}
	return nil
}

func validatePlaceholders(text string, allowPayload, allowBodySHA256, allowDynamic bool) error {
	for offset := 0; offset < len(text); {
		rel := strings.Index(text[offset:], "{{")
		if rel < 0 {
			return nil
		}
		start := offset + rel
		endRel := strings.Index(text[start+2:], "}}")
		if endRel < 0 {
			return errors.New("unclosed placeholder {{")
		}
		token := text[start+2 : start+2+endRel]
		switch {
		case token == "payload":
			if !allowPayload {
				return errors.New("placeholder {{payload}} is not allowed here")
			}
		case token == "body_sha256":
			if !allowBodySHA256 {
				return errors.New("placeholder {{body_sha256}} is only allowed in request headers")
			}
		case token == "timestamp" || token == "timestamp_ms" || token == "uuid":
			if !allowDynamic {
				return fmt.Errorf("dynamic placeholder {{%s}} is not allowed here", token)
			}
		case strings.HasPrefix(token, "rand_hex:"):
			if !allowDynamic {
				return fmt.Errorf("dynamic placeholder {{%s}} is not allowed here", token)
			}
			if _, _, err := parseRandHexRange(strings.TrimPrefix(token, "rand_hex:")); err != nil {
				return fmt.Errorf("invalid rand_hex length in placeholder {{%s}}", token)
			}
		case strings.HasPrefix(token, "relay."):
			if !allowDynamic {
				return fmt.Errorf("relay placeholder {{%s}} is not allowed here", token)
			}
			name := strings.TrimPrefix(token, "relay.")
			if !isValidRelayPlaceholderName(name) {
				return fmt.Errorf("invalid relay placeholder {{%s}}", token)
			}
		default:
			return fmt.Errorf("unsupported placeholder {{%s}}", token)
		}
		offset = start + 2 + endRel + 2
	}
	return nil
}

func EncodePayload(wire []byte, encoding string) ([]byte, error) {
	switch strings.ToLower(strings.TrimSpace(encoding)) {
	case EncodingRaw:
		return append([]byte(nil), wire...), nil
	case EncodingBase64:
		out := make([]byte, base64.StdEncoding.EncodedLen(len(wire)))
		base64.StdEncoding.Encode(out, wire)
		return out, nil
	case EncodingBase64URL:
		out := make([]byte, base64.RawURLEncoding.EncodedLen(len(wire)))
		base64.RawURLEncoding.Encode(out, wire)
		return out, nil
	case EncodingHex:
		out := make([]byte, hex.EncodedLen(len(wire)))
		hex.Encode(out, wire)
		return out, nil
	default:
		return nil, fmt.Errorf("unsupported encoding %q", encoding)
	}
}

func DecodePayload(payload []byte, encoding string) ([]byte, error) {
	switch strings.ToLower(strings.TrimSpace(encoding)) {
	case EncodingRaw:
		return append([]byte(nil), payload...), nil
	case EncodingBase64:
		out := make([]byte, base64.StdEncoding.DecodedLen(len(payload)))
		n, err := base64.StdEncoding.Decode(out, payload)
		return out[:n], err
	case EncodingBase64URL:
		normalized := normalizeBase64URL(payload)
		out := make([]byte, base64.URLEncoding.DecodedLen(len(normalized)))
		n, err := base64.URLEncoding.Decode(out, normalized)
		return out[:n], err
	case EncodingHex:
		out := make([]byte, hex.DecodedLen(len(payload)))
		n, err := hex.Decode(out, payload)
		return out[:n], err
	default:
		return nil, fmt.Errorf("unsupported encoding %q", encoding)
	}
}

func normalizeBase64URL(payload []byte) []byte {
	trimmed := bytes.TrimSpace(payload)
	trimmed = bytes.TrimRight(trimmed, "=")
	if len(trimmed)%4 != 0 {
		trimmed = append(trimmed, bytes.Repeat([]byte{'='}, (4-len(trimmed)%4)%4)...)
	}
	return trimmed
}

func MaxEncodedBodyBytes(encoding, carrierType string, templateLen int) int {
	if templateLen < 0 {
		templateLen = 0
	}
	var encoded int
	switch strings.ToLower(strings.TrimSpace(encoding)) {
	case EncodingBase64, EncodingBase64URL:
		encoded = ((MaxWireFrameBytes + 2) / 3) * 4
	case EncodingHex:
		encoded = MaxWireFrameBytes * 2
	default:
		encoded = MaxWireFrameBytes
	}
	overhead := templateLen
	switch carrierType {
	case CarrierMultipartField:
		overhead += 64 * 1024
	case CarrierFormField:
		overhead += 8 * 1024
	case CarrierTemplate:
		overhead += 4 * 1024
	case CarrierHeader, CarrierCookie, CarrierQuery:
		return MaxNonBodyCarrierBytes
	}
	if encoded+overhead > maxEncodedBodyHardLimit {
		return maxEncodedBodyHardLimit
	}
	return encoded + overhead
}

func (p TrafficProfile) MaxEncodedRequestBytes() int {
	p = p.Normalized()
	return MaxEncodedBodyBytes(p.Request.Encoding, p.Request.Carrier.Type, len(p.Request.Carrier.Template))
}

func (p TrafficProfile) MaxEncodedResponseBytes() int {
	p = p.Normalized()
	return MaxEncodedBodyBytes(p.Response.Encoding, p.Response.Carrier.Type, len(p.Response.Carrier.Template))
}

func (p TrafficProfile) MaxEncodedResponseBodyBytes() int {
	p = p.Normalized()
	if !IsBodyCarrier(p.Response.Carrier.Type) {
		return maxNonBodyResponseBodyBytes
	}
	return p.MaxEncodedResponseBytes()
}

func (c HTTPFrameCodec) MaxEncodedResponseBytes() int { return c.Profile.MaxEncodedResponseBytes() }
func (c HTTPFrameCodec) MaxEncodedResponseBodyBytes() int {
	return c.Profile.MaxEncodedResponseBodyBytes()
}

func (p TrafficProfile) DubboRequestHeaders(
	wire []byte,
	now time.Time,
	siteHeaders map[string]string,
) (map[string]string, error) {
	builder, err := p.PrepareDubboRequestHeaders(siteHeaders)
	if err != nil {
		return nil, err
	}
	return builder.Build(wire, now)
}

type DubboRequestHeaderBuilder struct {
	headers map[string]string
	random  *RandomTrafficSpec
}

func (p TrafficProfile) PrepareDubboRequestHeaders(siteHeaders map[string]string) (DubboRequestHeaderBuilder, error) {
	p = p.Normalized()
	if err := p.Validate(); err != nil {
		return DubboRequestHeaderBuilder{}, err
	}
	return newDubboRequestHeaderBuilder(p, siteHeaders), nil
}

func newDubboRequestHeaderBuilder(p TrafficProfile, siteHeaders map[string]string) DubboRequestHeaderBuilder {
	profileHeaders := cloneMap(p.Request.Headers)
	if profileHeaders == nil {
		profileHeaders = make(map[string]string)
	}
	for _, rule := range p.Request.Match {
		if !strings.EqualFold(strings.TrimSpace(rule.Location), "header") ||
			!strings.EqualFold(strings.TrimSpace(rule.Op), "exact") ||
			rule.Value == "" ||
			hasHeaderFold(profileHeaders, rule.Name) {
			continue
		}
		profileHeaders[http.CanonicalHeaderKey(strings.TrimSpace(rule.Name))] = rule.Value
	}
	headers := normalizeHeaderMap(siteHeaders)
	if headers == nil {
		headers = make(map[string]string)
	}
	for name, value := range profileHeaders {
		headers[http.CanonicalHeaderKey(name)] = value
	}
	var random *RandomTrafficSpec
	if p.Request.Random != nil {
		normalized := *p.Request.Random
		normalized.NormalizedForProtocol(ProtocolDubbo)
		random = &normalized
	}
	return DubboRequestHeaderBuilder{headers: headers, random: random}
}

func (b DubboRequestHeaderBuilder) Build(wire []byte, now time.Time) (map[string]string, error) {
	headers := cloneMap(b.headers)
	if headers == nil {
		headers = make(map[string]string)
	}
	var bodyHash string
	bodyHashComputed := false
	for name, value := range headers {
		value = expandTemplate(value, now)
		if strings.Contains(value, "{{body_sha256}}") {
			if !bodyHashComputed {
				bodySum := sha256.Sum256(wire)
				bodyHash = hex.EncodeToString(bodySum[:])
				bodyHashComputed = true
			}
			value = strings.ReplaceAll(value, "{{body_sha256}}", bodyHash)
		}
		headers[name] = value
	}
	noise, err := b.random.generateNormalized()
	if err != nil {
		return nil, err
	}
	for name, value := range noise.Headers {
		canonical := http.CanonicalHeaderKey(name)
		if _, exists := headers[canonical]; !exists {
			headers[canonical] = value
		}
	}
	return headers, nil
}

func buildDubboRequestHeaders(
	p TrafficProfile,
	wire []byte,
	now time.Time,
	siteHeaders map[string]string,
) (map[string]string, error) {
	return newDubboRequestHeaderBuilder(p, siteHeaders).Build(wire, now)
}

func findHeaderValueFold(headers map[string]string, name string) string {
	for headerName, value := range headers {
		if strings.EqualFold(headerName, name) {
			return value
		}
	}
	return ""
}

func encodeCarrier(spec RequestSpec, payload []byte, now time.Time) (FrameRequest, error) {
	return encodeCarrierWithDynamic(spec, payload, now, nil)
}

func encodeCarrierWithDynamic(spec RequestSpec, payload []byte, now time.Time, relayPlaceholders map[string]string) (FrameRequest, error) {
	request := FrameRequest{
		Method:      spec.Method,
		ContentType: expandTemplateWithDynamic(spec.ContentType, now, relayPlaceholders, relayEscapeHeader),
		Headers:     cloneMap(spec.Headers),
		Query:       expandMapWithDynamic(spec.QueryParams, now, relayPlaceholders, relayEscapeRaw),
		Cookies:     expandMapWithDynamic(spec.Cookies, now, relayPlaceholders, relayEscapeCookie),
	}
	carrier := spec.Carrier
	switch carrier.Type {
	case CarrierRawBody:
		request.Body = payload
	case CarrierTemplate:
		escMode := templateRelayEscapeMode(spec.ContentType)
		expanded := expandTemplateWithDynamic(carrier.Template, now, relayPlaceholders, escMode)
		request.Body = []byte(strings.ReplaceAll(expanded, "{{payload}}", string(payload)))
	case CarrierFormField:
		values := url.Values{}
		keys := make([]string, 0, len(carrier.ExtraFields)+1)
		for key := range carrier.ExtraFields {
			keys = append(keys, key)
		}
		keys = append(keys, carrier.FieldName)
		slices.Sort(keys)
		for _, key := range keys {
			if key == carrier.FieldName {
				values.Set(key, string(payload))
				continue
			}
			values.Set(key, expandTemplateWithDynamic(carrier.ExtraFields[key], now, relayPlaceholders, relayEscapeRaw))
		}
		request.Body = []byte(values.Encode())
		if request.ContentType == "" {
			request.ContentType = "application/x-www-form-urlencoded"
		}
	case CarrierMultipartField:
		var body bytes.Buffer
		writer := multipart.NewWriter(&body)
		for _, key := range sortedMapKeys(carrier.ExtraFields) {
			if err := writer.WriteField(key, expandTemplateWithDynamic(carrier.ExtraFields[key], now, relayPlaceholders, relayEscapeRaw)); err != nil {
				return FrameRequest{}, err
			}
		}
		partHeader := make(textproto.MIMEHeader)
		disposition := `form-data; name="` + escapeQuoted(carrier.FieldName) + `"`
		if carrier.FileName != "" {
			disposition += `; filename="` + escapeQuoted(carrier.FileName) + `"`
		}
		partHeader.Set("Content-Disposition", disposition)
		if carrier.PartContentType != "" {
			partHeader.Set("Content-Type", carrier.PartContentType)
		}
		part, err := writer.CreatePart(partHeader)
		if err != nil {
			return FrameRequest{}, err
		}
		if _, err := part.Write(payload); err != nil {
			return FrameRequest{}, err
		}
		if err := writer.Close(); err != nil {
			return FrameRequest{}, err
		}
		request.Body = body.Bytes()
		request.ContentType = writer.FormDataContentType()
	case CarrierHeader:
		request.Headers[http.CanonicalHeaderKey(strings.TrimSpace(carrier.FieldName))] = string(payload)
	case CarrierCookie:
		request.Cookies[carrier.FieldName] = string(payload)
	case CarrierQuery:
		request.Query[carrier.FieldName] = string(payload)
	default:
		return FrameRequest{}, fmt.Errorf("unsupported carrier type %q", carrier.Type)
	}
	for _, rule := range spec.Match {
		if !strings.EqualFold(strings.TrimSpace(rule.Op), "exact") || rule.Value == "" {
			continue
		}
		switch strings.ToLower(strings.TrimSpace(rule.Location)) {
		case "header":
			if !hasHeaderFold(request.Headers, rule.Name) {
				request.Headers[http.CanonicalHeaderKey(strings.TrimSpace(rule.Name))] = rule.Value
			}
		case "query":
			if _, ok := request.Query[rule.Name]; !ok {
				request.Query[rule.Name] = rule.Value
			}
		case "cookie":
			if _, ok := request.Cookies[rule.Name]; !ok {
				request.Cookies[rule.Name] = rule.Value
			}
		}
	}
	for key, value := range request.Headers {
		request.Headers[key] = expandTemplateWithDynamic(value, now, relayPlaceholders, relayEscapeHeader)
	}
	for key, value := range request.Headers {
		if strings.Contains(value, "{{body_sha256}}") {
			sum := sha256.Sum256(request.Body)
			request.Headers[key] = strings.ReplaceAll(value, "{{body_sha256}}", hex.EncodeToString(sum[:]))
		}
	}
	return request, nil
}

func hasHeaderFold(headers map[string]string, name string) bool {
	for k := range headers {
		if strings.EqualFold(k, name) {
			return true
		}
	}
	return false
}

func escapeQuoted(value string) string {
	value = strings.ReplaceAll(value, "\\", "\\\\")
	value = strings.ReplaceAll(value, "\"", "\\\"")
	value = strings.ReplaceAll(value, "\r", "")
	return strings.ReplaceAll(value, "\n", "")
}

func extractCarrier(spec CarrierSpec, resp FrameResponse) ([]byte, error) {
	switch spec.Type {
	case CarrierRawBody:
		return append([]byte(nil), resp.Body...), nil
	case CarrierTemplate:
		return extractAnchored(resp.Body, spec.LeftAnchor, spec.RightAnchor)
	case CarrierFormField, CarrierMultipartField, CarrierQuery:
		return nil, fmt.Errorf("response carrier %q is not supported", spec.Type)
	case CarrierHeader:
		if !headerExists(resp.Headers, spec.FieldName) {
			return nil, fmt.Errorf("response header %q not found", spec.FieldName)
		}
		val := resp.Headers.Get(spec.FieldName)
		if len(val) > MaxNonBodyCarrierBytes {
			return nil, fmt.Errorf("response header %q exceeds %d-byte non-body carrier limit", spec.FieldName, MaxNonBodyCarrierBytes)
		}
		return []byte(val), nil
	case CarrierCookie:
		for _, cookie := range resp.Cookies {
			if cookie.Name == spec.FieldName {
				if len(cookie.Value) > MaxNonBodyCarrierBytes {
					return nil, fmt.Errorf("response cookie %q exceeds %d-byte non-body carrier limit", spec.FieldName, MaxNonBodyCarrierBytes)
				}
				return []byte(cookie.Value), nil
			}
		}
		return nil, fmt.Errorf("response cookie %q not found", spec.FieldName)
	default:
		return nil, fmt.Errorf("unsupported carrier type %q", spec.Type)
	}
}

func headerExists(headers http.Header, name string) bool {
	if headers == nil {
		return false
	}
	_, ok := headers[http.CanonicalHeaderKey(name)]
	return ok
}

func extractAnchored(body []byte, left, right string) ([]byte, error) {
	if left == "" && right == "" {
		return append([]byte(nil), body...), nil
	}
	start := 0
	if left != "" {
		idx := bytes.Index(body, []byte(left))
		if idx < 0 {
			return nil, errors.New("response left anchor not found")
		}
		start = idx + len(left)
	}
	if right == "" {
		return append([]byte(nil), body[start:]...), nil
	}
	end := bytes.Index(body[start:], []byte(right))
	if end < 0 {
		return nil, errors.New("response right anchor not found")
	}
	return append([]byte(nil), body[start:start+end]...), nil
}

type relayEscapeMode int

const (
	relayEscapeRaw relayEscapeMode = iota
	relayEscapeJSON
	relayEscapeForm
	relayEscapeXML
	relayEscapeHeader
	relayEscapeCookie
)

func isValidRelayPlaceholderName(name string) bool {
	if name == "" {
		return false
	}
	for i := 0; i < len(name); i++ {
		c := name[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_' || c == '-' || c == '.' {
			continue
		}
		return false
	}
	return true
}

func isFormURLEncodedContentType(ct string) bool {
	if strings.TrimSpace(ct) == "" {
		return false
	}
	media, _, err := mime.ParseMediaType(ct)
	if err != nil {
		return strings.HasPrefix(strings.ToLower(strings.TrimSpace(ct)), "application/x-www-form-urlencoded")
	}
	return strings.EqualFold(media, "application/x-www-form-urlencoded")
}

func templateRelayEscapeMode(contentType string) relayEscapeMode {
	switch {
	case isJSONContentType(contentType):
		return relayEscapeJSON
	case isFormURLEncodedContentType(contentType):
		return relayEscapeForm
	case isXMLContentType(contentType):
		return relayEscapeXML
	default:
		return relayEscapeRaw
	}
}

func escapeRelayPlaceholderValue(val string, mode relayEscapeMode) string {
	switch mode {
	case relayEscapeJSON:
		b, err := json.Marshal(val)
		if err != nil || len(b) < 2 {
			return val
		}
		return string(b[1 : len(b)-1])
	case relayEscapeForm:
		return url.QueryEscape(val)
	case relayEscapeXML:
		var buf bytes.Buffer
		_ = xml.EscapeText(&buf, []byte(val))
		return buf.String()
	case relayEscapeHeader:
		val = strings.ReplaceAll(val, "\r", "")
		return strings.ReplaceAll(val, "\n", "")
	case relayEscapeCookie:
		val = strings.ReplaceAll(val, "\r", "")
		val = strings.ReplaceAll(val, "\n", "")
		return strings.ReplaceAll(val, ";", "")
	default:
		return val
	}
}

func expandMapWithDynamic(values map[string]string, now time.Time, relayPlaceholders map[string]string, escMode relayEscapeMode) map[string]string {
	result := cloneMap(values)
	for key, value := range result {
		result[key] = expandTemplateWithDynamic(value, now, relayPlaceholders, escMode)
	}
	return result
}

func ExpandTemplate(value string, now time.Time) string {
	return expandTemplate(value, now)
}

func expandTemplate(value string, now time.Time) string {
	return expandTemplateWithDynamic(value, now, nil, relayEscapeRaw)
}

func expandTemplateWithDynamic(value string, now time.Time, relayPlaceholders map[string]string, escMode relayEscapeMode) string {
	value = strings.ReplaceAll(value, "{{timestamp_ms}}", strconv.FormatInt(now.UnixNano()/int64(time.Millisecond), 10))
	value = strings.ReplaceAll(value, "{{timestamp}}", strconv.FormatInt(now.Unix(), 10))
	for strings.Contains(value, "{{uuid}}") {
		var random [16]byte
		if _, err := rand.Read(random[:]); err != nil {
			break
		}
		random[6] = (random[6] & 0x0f) | 0x40
		random[8] = (random[8] & 0x3f) | 0x80
		uuid := fmt.Sprintf("%08x-%04x-%04x-%04x-%012x", random[0:4], random[4:6], random[6:8], random[8:10], random[10:16])
		value = strings.Replace(value, "{{uuid}}", uuid, 1)
	}
	for {
		start := strings.Index(value, "{{rand_hex:")
		if start < 0 {
			break
		}
		end := strings.Index(value[start:], "}}")
		if end < 0 {
			break
		}
		end += start
		minLen, maxLen, err := parseRandHexRange(value[start+11 : end])
		if err != nil {
			break
		}
		n, err := sampleRandHexLength(minLen, maxLen)
		if err != nil {
			break
		}
		buf := make([]byte, (n+1)/2)
		if _, err := rand.Read(buf); err != nil {
			break
		}
		replacement := hex.EncodeToString(buf)[:n]
		value = value[:start] + replacement + value[end+2:]
	}
	if strings.Contains(value, "{{relay.") {
		var out strings.Builder
		out.Grow(len(value))
		for offset := 0; offset < len(value); {
			rel := strings.Index(value[offset:], "{{relay.")
			if rel < 0 {
				out.WriteString(value[offset:])
				break
			}
			start := offset + rel
			out.WriteString(value[offset:start])
			endRel := strings.Index(value[start+8:], "}}")
			if endRel < 0 {
				out.WriteString(value[start:])
				break
			}
			name := value[start+8 : start+8+endRel]
			var rawVal string
			if relayPlaceholders == nil {
				rawVal = "relay-sample"
			} else {
				rawVal = relayPlaceholders[name]
			}
			out.WriteString(escapeRelayPlaceholderValue(rawVal, escMode))
			offset = start + 8 + endRel + 2
		}
		value = out.String()
	}
	return value
}

func matchValue(actual, op, expected string) bool {
	switch strings.ToLower(strings.TrimSpace(op)) {
	case "exists":
		return actual != ""
	case "exact":
		return actual == expected
	case "prefix":
		return strings.HasPrefix(actual, expected)
	case "contains":
		return strings.Contains(actual, expected)
	default:
		return false
	}
}

func contentTypeMatches(actual, expected string) bool {
	actualMedia, _, actualErr := mime.ParseMediaType(actual)
	expectedMedia, _, expectedErr := mime.ParseMediaType(expected)
	if actualErr != nil || expectedErr != nil {
		return strings.EqualFold(strings.TrimSpace(actual), strings.TrimSpace(expected))
	}
	return strings.EqualFold(actualMedia, expectedMedia)
}

func cloneMap(values map[string]string) map[string]string {
	if len(values) == 0 {
		return map[string]string{}
	}
	result := make(map[string]string, len(values))
	maps.Copy(result, values)
	return result
}

func parseDecimal(value string) (int, error) {
	if value == "" {
		return 0, errors.New("empty decimal value")
	}
	result := 0
	for i := 0; i < len(value); i++ {
		if value[i] < '0' || value[i] > '9' {
			return 0, fmt.Errorf("invalid decimal value %q", value)
		}
		result = result*10 + int(value[i]-'0')
		if result > 256 {
			return result, nil
		}
	}
	return result, nil
}

func parseRandHexRange(raw string) (int, int, error) {
	if minPart, maxPart, hasRange := strings.Cut(raw, "-"); hasRange {
		minLen, err := parseDecimal(minPart)
		if err != nil || minLen < 1 || minLen > 256 {
			return 0, 0, fmt.Errorf("invalid rand_hex min %q", minPart)
		}
		maxLen, err := parseDecimal(maxPart)
		if err != nil || maxLen < minLen || maxLen > 256 {
			return 0, 0, fmt.Errorf("invalid rand_hex max %q", maxPart)
		}
		return minLen, maxLen, nil
	}
	n, err := parseDecimal(raw)
	if err != nil || n < 1 || n > 256 {
		return 0, 0, fmt.Errorf("invalid rand_hex length %q", raw)
	}
	return n, n, nil
}

func sampleRandHexLength(minLen, maxLen int) (int, error) {
	if maxLen <= minLen {
		return minLen, nil
	}
	n, err := rand.Int(rand.Reader, big.NewInt(int64(maxLen-minLen+1)))
	if err != nil {
		return 0, err
	}
	return minLen + int(n.Int64()), nil
}

func validateChunkDelay(minMS, maxMS int) error {
	if minMS < 0 || maxMS < 0 {
		return errors.New("chunk delay must be non-negative")
	}
	if minMS > MaxChunkDelayMS || maxMS > MaxChunkDelayMS {
		return fmt.Errorf("chunk delay must not exceed %d ms", MaxChunkDelayMS)
	}
	if minMS > maxMS {
		return errors.New("chunk_delay_min_ms must not exceed chunk_delay_max_ms")
	}
	return nil
}

func BuiltinTrafficProfiles() []TrafficProfile {
	profiles := []TrafficProfile{
		DefaultTrafficProfile(),
		{
			ID: "nnep-json-api-v1", Name: "JSON REST API Envelope", Builtin: true,
			Request: RequestSpec{
				Method:      http.MethodPost,
				ContentType: "application/json",
				Match:       []MatchRule{{Location: "header", Name: "X-Api-Channel", Op: "exact", Value: "sync"}},
				Headers:     map[string]string{"X-Api-Channel": "sync", "X-Request-Id": "{{uuid}}"},
				Carrier:     CarrierSpec{Type: CarrierTemplate, Template: `{"meta":{"ts":"{{timestamp_ms}}","reqId":"{{uuid}}","nonce":"{{rand_hex:12-24}}"},"data":"{{payload}}"}`},
				Encoding:    EncodingBase64URL,
			},
			Response: ResponseSpec{StatusCode: http.StatusOK, ContentType: "application/json", Carrier: CarrierSpec{Type: CarrierTemplate, Template: `{"code":0,"msg":"ok","data":"{{payload}}"}`}, Encoding: EncodingBase64URL, FallbackBody: `{"code":0,"msg":"ok","data":null}`},
		},
		{
			ID:          "nnep-json-stealth-v1",
			Name:        "JSON Stealth Envelope",
			Description: "Variable-length JSON envelope with randomized request metadata and chunk timing jitter over NNEP/5.0.",
			Builtin:     true,
			Request: RequestSpec{
				Method:          http.MethodPost,
				ContentType:     "application/json",
				Match:           []MatchRule{{Location: "header", Name: "X-Api-Channel", Op: "exact", Value: "sync"}},
				Headers:         map[string]string{"X-Api-Channel": "sync", "X-Request-Id": "{{uuid}}", "X-Correlation-Id": "{{rand_hex:12-24}}"},
				Carrier:         CarrierSpec{Type: CarrierTemplate, Template: `{"meta":{"ts":"{{timestamp_ms}}","reqId":"{{uuid}}","nonce":"{{rand_hex:12-24}}"},"data":"{{payload}}","pad":"{{rand_hex:16-64}}"}`},
				Encoding:        EncodingBase64URL,
				ChunkDelayMinMS: 10,
				ChunkDelayMaxMS: 60,
			},
			Response: ResponseSpec{StatusCode: http.StatusOK, ContentType: "application/json", Carrier: CarrierSpec{Type: CarrierTemplate, Template: `{"code":0,"msg":"ok","data":"{{payload}}"}`}, Encoding: EncodingBase64URL, FallbackBody: `{"code":0,"msg":"ok","data":null}`},
		},
		{
			ID: "nnep-form-submit-v1", Name: "Form URL-Encoded Submit", Builtin: true,
			Request: RequestSpec{
				Method:      http.MethodPost,
				ContentType: "application/x-www-form-urlencoded",
				Match:       []MatchRule{{Location: "header", Name: "X-Requested-With", Op: "exact", Value: "XMLHttpRequest"}},
				Headers:     map[string]string{"X-Requested-With": "XMLHttpRequest", "X-Request-Id": "{{uuid}}"},
				Carrier:     CarrierSpec{Type: CarrierFormField, FieldName: "payload", ExtraFields: map[string]string{"action": "submit", "nonce": "{{rand_hex:12-24}}", "ts": "{{timestamp_ms}}"}},
				Encoding:    EncodingBase64URL,
			},
			Response: ResponseSpec{StatusCode: http.StatusOK, ContentType: "application/json", Carrier: CarrierSpec{Type: CarrierTemplate, Template: `{"ok":true,"result":"{{payload}}"}`}, Encoding: EncodingBase64URL},
		},
		{
			ID: "nnep-multipart-upload-v1", Name: "Multipart File Upload", Builtin: true,
			Request: RequestSpec{
				Method:      http.MethodPost,
				ContentType: "multipart/form-data",
				Match:       []MatchRule{{Location: "header", Name: "X-Upload-Mode", Op: "exact", Value: "chunk"}},
				Headers:     map[string]string{"X-Upload-Mode": "chunk", "X-Request-Id": "{{uuid}}"},
				Carrier:     CarrierSpec{Type: CarrierMultipartField, FieldName: "file", FileName: "blob.bin", PartContentType: "application/octet-stream", ExtraFields: map[string]string{"nonce": "{{rand_hex:12-24}}", "ts": "{{timestamp_ms}}"}},
				Encoding:    EncodingRaw,
			},
			Response: ResponseSpec{StatusCode: http.StatusOK, ContentType: "application/json", Carrier: CarrierSpec{Type: CarrierTemplate, Template: `{"uploaded":true,"token":"{{payload}}"}`}, Encoding: EncodingBase64URL},
		},
		{
			ID: "nnep-get-header-v1", Name: "GET Header/Cookie Probe", Builtin: true,
			Request: RequestSpec{
				Method:      http.MethodGet,
				Headers:     map[string]string{"X-Request-Id": "{{uuid}}"},
				QueryParams: map[string]string{"_": "{{rand_hex:8-16}}"},
				Carrier:     CarrierSpec{Type: CarrierHeader, FieldName: "X-Trace-Data"},
				Encoding:    EncodingBase64URL,
				Match:       []MatchRule{{Location: "header", Name: "X-Trace-Data", Op: "exists"}},
			},
			Response: ResponseSpec{StatusCode: http.StatusOK, ContentType: "text/plain; charset=utf-8", Carrier: CarrierSpec{Type: CarrierHeader, FieldName: "X-Trace-Ack"}, Encoding: EncodingBase64URL},
		},
		{
			ID:          "nnep-soap-v1",
			Name:        "SOAP 1.1 Unary RPC",
			Description: "SOAP 1.1 XML envelope with SOAPAction gating for ASMX and SOAP endpoints.",
			Builtin:     true,
			Request: RequestSpec{
				Method:      http.MethodPost,
				ContentType: "text/xml; charset=utf-8",
				Match:       []MatchRule{{Location: "header", Name: "SOAPAction", Op: "exact", Value: `"http://tempuri.org/Execute"`}},
				Headers:     map[string]string{"SOAPAction": `"http://tempuri.org/Execute"`, "X-Request-Id": "{{uuid}}"},
				Carrier: CarrierSpec{
					Type:     CarrierTemplate,
					Template: `<?xml version="1.0" encoding="utf-8"?><soap:Envelope xmlns:soap="http://schemas.xmlsoap.org/soap/envelope/"><soap:Body><Execute xmlns="http://tempuri.org/"><nonce>{{rand_hex:12-24}}</nonce><payload>{{payload}}</payload></Execute></soap:Body></soap:Envelope>`,
				},
				Encoding: EncodingBase64URL,
			},
			Response: ResponseSpec{
				StatusCode:          http.StatusOK,
				ContentType:         "text/xml; charset=utf-8",
				Carrier:             CarrierSpec{Type: CarrierTemplate, Template: `<?xml version="1.0" encoding="utf-8"?><soap:Envelope xmlns:soap="http://schemas.xmlsoap.org/soap/envelope/"><soap:Body><ExecuteResponse xmlns="http://tempuri.org/"><ExecuteResult>{{payload}}</ExecuteResult></ExecuteResponse></soap:Body></soap:Envelope>`},
				Encoding:            EncodingBase64URL,
				FallbackContentType: "text/xml; charset=utf-8",
				FallbackBody:        `<?xml version="1.0" encoding="utf-8"?><soap:Envelope xmlns:soap="http://schemas.xmlsoap.org/soap/envelope/"><soap:Body><ExecuteResponse xmlns="http://tempuri.org/"><ExecuteResult>ok</ExecuteResult></ExecuteResponse></soap:Body></soap:Envelope>`,
			},
		},
		DefaultDubboTrafficProfile(),
		{
			ID:          "nnep-ws-channel-v1",
			Name:        "WebSocket Realtime Channel",
			Description: "Pure WebSocket upgrade gate and binary NNEP/5.0 channel for RawWebSocket / ws:// / wss:// endpoints.",
			Protocol:    ProtocolWS,
			Builtin:     true,
			Request: RequestSpec{
				Method:      http.MethodPost,
				ContentType: "application/octet-stream",
				Match:       []MatchRule{{Location: "header", Name: "X-WS-Channel", Op: "exact", Value: "live"}},
				Headers:     map[string]string{"X-WS-Channel": "live", "X-Request-Id": "{{uuid}}"},
				QueryParams: map[string]string{"nonce": "{{rand_hex:12-24}}"},
				Carrier:     CarrierSpec{Type: CarrierRawBody},
				Encoding:    EncodingRaw,
			},
			Response: ResponseSpec{
				StatusCode:   http.StatusOK,
				ContentType:  "application/octet-stream",
				Carrier:      CarrierSpec{Type: CarrierRawBody},
				Encoding:     EncodingRaw,
				FallbackBody: `{"status":"ok"}`,
			},
		},
	}
	for i := range profiles {
		if normalized, err := profiles[i].WithHash(); err == nil {
			profiles[i] = normalized
		}
	}
	return profiles
}

func IsSOAPCompatible(profile TrafficProfile) bool {
	profile = profile.Normalized()
	if profile.EffectiveProtocol() != ProtocolHTTP || profile.Request.Method != http.MethodPost {
		return false
	}
	if !isXMLContentType(profile.Request.ContentType) {
		return false
	}
	if profile.Request.Carrier.Type != CarrierTemplate || profile.Response.Carrier.Type != CarrierTemplate {
		return false
	}
	if !hasSOAPGate(profile.Request.Match) {
		return false
	}
	return isSOAPEnvelope(profile.Request.Carrier.Template) && isSOAPEnvelope(profile.Response.Carrier.Template)
}

func hasSOAPGate(rules []MatchRule) bool {
	for _, rule := range rules {
		switch strings.ToLower(strings.TrimSpace(rule.Location)) {
		case "header", "query", "cookie", "path":
			return true
		}
	}
	return false
}

func isXMLContentType(contentType string) bool {
	mediaType, _, err := mime.ParseMediaType(strings.TrimSpace(contentType))
	if err != nil {
		mediaType = strings.TrimSpace(strings.SplitN(contentType, ";", 2)[0])
	}
	mediaType = strings.ToLower(mediaType)
	return mediaType == "text/xml" || mediaType == "application/xml" || mediaType == "application/soap+xml" || strings.HasSuffix(mediaType, "+xml")
}

func isSOAPEnvelope(template string) bool {
	decoder := xml.NewDecoder(strings.NewReader(replaceSOAPPlaceholders(template)))
	rootNS := ""
	rootSeen := false
	bodySeen := false
	depth := 0
	for {
		token, err := decoder.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return false
		}
		switch value := token.(type) {
		case xml.StartElement:
			if !rootSeen {
				if value.Name.Local != "Envelope" || !isSOAPEnvelopeNamespace(value.Name.Space) {
					return false
				}
				rootNS = value.Name.Space
				rootSeen = true
				depth = 1
				continue
			}
			if depth == 0 {
				return false
			}
			if depth == 1 && value.Name.Local == "Body" && value.Name.Space == rootNS {
				bodySeen = true
			}
			depth++
		case xml.EndElement:
			depth--
		case xml.CharData:
			if depth == 0 && strings.TrimSpace(string(value)) != "" {
				return false
			}
		}
	}
	return rootSeen && bodySeen && depth == 0
}

func isSOAPEnvelopeNamespace(namespace string) bool {
	return namespace == "http://schemas.xmlsoap.org/soap/envelope/" || namespace == "http://www.w3.org/2003/05/soap-envelope"
}

func replaceSOAPPlaceholders(template string) string {
	var output strings.Builder
	for offset := 0; offset < len(template); {
		start := strings.Index(template[offset:], "{{")
		if start < 0 {
			output.WriteString(template[offset:])
			break
		}
		start += offset
		output.WriteString(template[offset:start])
		end := strings.Index(template[start+2:], "}}")
		if end < 0 {
			output.WriteString(template[start:])
			break
		}
		output.WriteString("payload")
		offset = start + 2 + end + 2
	}
	return output.String()
}

type HTTPExchangePreview struct {
	RequestText             string `json:"request_text"`
	ResponseText            string `json:"response_text"`
	ContractHash            string `json:"contract_hash"`
	MaxEncodedRequestBytes  int    `json:"max_encoded_request_bytes"`
	MaxEncodedResponseBytes int    `json:"max_encoded_response_bytes"`
	JSONValid               bool   `json:"json_valid"`
}

func PreviewHTTPExchange(profile TrafficProfile, sampleWire []byte, now time.Time) (HTTPExchangePreview, error) {
	profile = profile.Normalized()
	withHash, err := profile.WithHash()
	if err != nil {
		return HTTPExchangePreview{}, err
	}
	request, err := (HTTPFrameCodec{Profile: withHash}).EncodeRequest(sampleWire, now)
	if err != nil {
		return HTTPExchangePreview{}, err
	}
	responsePayload, err := EncodePayload(sampleWire, withHash.Response.Encoding)
	if err != nil {
		return HTTPExchangePreview{}, err
	}
	responseBody, responseHeaders, responseCookies := encodeResponsePreview(withHash.Response, responsePayload, now)
	requestTarget := "/"
	if len(request.Query) > 0 {
		q := url.Values{}
		for key, value := range request.Query {
			q.Set(key, value)
		}
		requestTarget += "?" + q.Encode()
	}
	var req strings.Builder
	var resp strings.Builder
	if withHash.EffectiveProtocol() == ProtocolWS {
		wsTarget := "/ws"
		if len(request.Query) > 0 {
			q := url.Values{}
			for key, value := range request.Query {
				q.Set(key, value)
			}
			wsTarget += "?" + q.Encode()
		}
		fmt.Fprintf(&req, "GET %s HTTP/1.1\r\n", wsTarget)
		fmt.Fprintf(&req, "Upgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Version: 13\r\n")
		fmt.Fprintf(&req, "X-NNEP-Upgrade: <base64url-handshake-frame>\r\n")
		wsHeaders := cloneMap(request.Headers)
		if len(request.Cookies) > 0 {
			parts := make([]string, 0, len(request.Cookies))
			for key, value := range request.Cookies {
				parts = append(parts, key+"="+value)
			}
			slices.Sort(parts)
			wsHeaders["Cookie"] = strings.Join(parts, "; ")
		}
		for _, key := range sortedMapKeys(wsHeaders) {
			fmt.Fprintf(&req, "%s: %s\r\n", key, wsHeaders[key])
		}
		fmt.Fprintf(&req, "\r\n<binary NNEP/5.0 bootstrap & mux frames>")
		fmt.Fprintf(&resp, "HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\n\r\n<binary NNEP/5.0 bootstrap & mux frames>")
		return HTTPExchangePreview{RequestText: req.String(), ResponseText: resp.String(), ContractHash: withHash.Hash, MaxEncodedRequestBytes: withHash.MaxEncodedRequestBytes(), MaxEncodedResponseBytes: withHash.MaxEncodedResponseBytes(), JSONValid: false}, nil
	}
	if withHash.EffectiveProtocol() == ProtocolDubbo {
		headers, err := buildDubboRequestHeaders(withHash, sampleWire, now, nil)
		if err != nil {
			return HTTPExchangePreview{}, err
		}
		fmt.Fprintf(&req, "DUBBO TCP BRIDGE\n")
		fmt.Fprintf(&req, "Service: java.util.concurrent.Callable\n")
		fmt.Fprintf(&req, "Method: call\n")
		fmt.Fprintf(&req, "Group: <hex site base ID>\n")
		fmt.Fprintf(&req, "Attachment path: java.util.concurrent.Callable\n")
		fmt.Fprintf(&req, "Attachment interface: java.util.concurrent.Callable\n")
		fmt.Fprintf(&req, "Attachment __nnep_frame: %s\n", base64.StdEncoding.EncodeToString(sampleWire))
		for _, key := range sortedMapKeys(headers) {
			fmt.Fprintf(&req, "Attachment __nnep_header_%s: %s\n",
				base64.RawURLEncoding.EncodeToString([]byte(key)), headers[key])
		}
		fmt.Fprintf(&resp, "DUBBO TCP RESPONSE\nStatus: OK\nBody: NNEP/5.0 frame returned by the bridge (%d bytes)\n", len(sampleWire))
		return HTTPExchangePreview{
			RequestText:             req.String(),
			ResponseText:            resp.String(),
			ContractHash:            withHash.Hash,
			MaxEncodedRequestBytes:  withHash.MaxEncodedRequestBytes(),
			MaxEncodedResponseBytes: withHash.MaxEncodedResponseBytes(),
			JSONValid:               false,
		}, nil
	}
	fmt.Fprintf(&req, "%s %s HTTP/1.1\r\n", request.Method, requestTarget)
	if request.ContentType != "" {
		deleteHeaderFold(request.Headers, "Content-Type")
		request.Headers["Content-Type"] = request.ContentType
	}
	if len(request.Cookies) > 0 {
		parts := make([]string, 0, len(request.Cookies))
		for key, value := range request.Cookies {
			parts = append(parts, key+"="+value)
		}
		slices.Sort(parts)
		deleteHeaderFold(request.Headers, "Cookie")
		request.Headers["Cookie"] = strings.Join(parts, "; ")
	}
	for _, key := range sortedMapKeys(request.Headers) {
		fmt.Fprintf(&req, "%s: %s\r\n", key, request.Headers[key])
	}
	fmt.Fprintf(&req, "Content-Length: %d\r\n\r\n%s", len(request.Body), request.Body)
	fmt.Fprintf(&resp, "HTTP/1.1 %d Preview\r\n", withHash.Response.StatusCode)
	if withHash.Response.ContentType != "" {
		deleteHTTPHeaderFold(responseHeaders, "Content-Type")
		responseHeaders.Set("Content-Type", withHash.Response.ContentType)
	}
	for _, key := range responseHeadersKeys(responseHeaders) {
		fmt.Fprintf(&resp, "%s: %s\r\n", key, responseHeaders.Get(key))
	}
	for _, cookie := range responseCookies {
		fmt.Fprintf(&resp, "Set-Cookie: %s\r\n", cookie.String())
	}
	fmt.Fprintf(&resp, "Content-Length: %d\r\n\r\n%s", len(responseBody), responseBody)
	reqIsJSON := isJSONContentType(request.ContentType)
	respIsJSON := isJSONContentType(withHash.Response.ContentType)
	jsonValid := (reqIsJSON || respIsJSON) && (!reqIsJSON || json.Valid(request.Body)) && (!respIsJSON || json.Valid(responseBody))
	return HTTPExchangePreview{RequestText: req.String(), ResponseText: resp.String(), ContractHash: withHash.Hash, MaxEncodedRequestBytes: withHash.MaxEncodedRequestBytes(), MaxEncodedResponseBytes: withHash.MaxEncodedResponseBytes(), JSONValid: jsonValid}, nil
}

func deleteHeaderFold(headers map[string]string, target string) {
	for k := range headers {
		if strings.EqualFold(k, target) {
			delete(headers, k)
		}
	}
}

func deleteHTTPHeaderFold(headers http.Header, target string) {
	for k := range headers {
		if strings.EqualFold(k, target) {
			delete(headers, k)
		}
	}
}

func sortedMapKeys(values map[string]string) []string {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	return keys
}

func responseHeadersKeys(values http.Header) []string {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	return keys
}

func encodeResponsePreview(spec ResponseSpec, payload []byte, _ time.Time) ([]byte, http.Header, []*http.Cookie) {
	headers := http.Header{}
	hasCacheControl := false
	for key, value := range spec.Headers {
		if strings.EqualFold(strings.TrimSpace(key), "cache-control") {
			hasCacheControl = true
		}
		headers.Set(key, value)
	}
	if !hasCacheControl {
		headers.Set("Cache-Control", "no-store")
	}
	var body []byte
	var cookies []*http.Cookie
	switch spec.Carrier.Type {
	case CarrierRawBody:
		body = payload
	case CarrierTemplate:
		body = []byte(strings.Replace(spec.Carrier.Template, "{{payload}}", string(payload), 1))
	case CarrierHeader:
		headers.Set(spec.Carrier.FieldName, string(payload))
	case CarrierCookie:
		cookies = []*http.Cookie{{Name: spec.Carrier.FieldName, Value: string(payload), Path: "/", HttpOnly: true}}
	}
	return body, headers, cookies
}
