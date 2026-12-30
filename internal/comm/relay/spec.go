package relay

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"
)

const (
	Version = 1

	ConcurrencySerial      = "serial"
	ConcurrencyIndependent = "independent"

	StepHTTPRequest = "http_request"
	StepExtract     = "extract"
	StepTransform   = "transform"
	StepSetVar      = "set_var"
	StepSetRequest  = "set_request"

	ScopeVars    = "vars"
	ScopeSession = "session"

	ExtractFromLastBody       = "last.body"
	ExtractFromLastHeader     = "last.header"
	ExtractFromLastCookie     = "last.cookie"
	ExtractFromResponseBody   = "response.body"
	ExtractFromResponseHeader = "response.header"
	ExtractFromResponseCookie = "response.cookie"
	ExtractFromCookieJar      = "cookie_jar"
	ExtractFromVar            = "var"

	ExtractRaw      = "raw"
	ExtractRegex    = "regex"
	ExtractJSONPath = "json_path"
	ExtractHTMLAttr = "html_attr"
	ExtractHTMLMeta = "html_meta"
	ExtractCookie   = "cookie"
	ExtractHeader   = "header"

	CondOpEmpty    = "empty"
	CondOpNotEmpty = "not_empty"
	CondOpEq       = "eq"
	CondOpNeq      = "neq"
	CondOpContains = "contains"
	CondOpStatusEq = "status_eq"
	CondOpStatusIn = "status_in"

	TransformTrim            = "trim"
	TransformLower           = "lower"
	TransformUpper           = "upper"
	TransformURLDecode       = "url_decode"
	TransformURLEncode       = "url_encode"
	TransformHTMLUnescape    = "html_unescape"
	TransformBase64Encode    = "base64_encode"
	TransformBase64Decode    = "base64_decode"
	TransformBase64URLEncode = "base64url_encode"
	TransformBase64URLDecode = "base64url_decode"
	TransformHexEncode       = "hex_encode"
	TransformHexDecode       = "hex_decode"
	TransformMD5Hex          = "md5_hex"
	TransformSHA1Hex         = "sha1_hex"
	TransformSHA256Hex       = "sha256_hex"
	TransformHMACSHA256Hex   = "hmac_sha256_hex"
	TransformHMACSHA256B64   = "hmac_sha256_base64"
	TransformReplace         = "replace"
	TransformRegexReplace    = "regex_replace"
	TransformSlice           = "slice"

	ErrCodeInvalidPipeline  = "relay_invalid_pipeline"
	ErrCodeStepFailed       = "relay_step_failed"
	ErrCodeExtractNotFound  = "relay_extract_not_found"
	ErrCodeHTTPFailed       = "relay_http_failed"
	ErrCodeRedirectBlocked  = "relay_redirect_blocked"
	ErrCodeResponseTooLarge = "relay_response_too_large"
	ErrCodeRetryExhausted   = "relay_retry_exhausted"

	MaxPreRequestSteps    = 32
	MaxPostResponseSteps  = 32
	MaxInputs             = 32
	MaxRetriesLimit       = 5
	MaxRedirectsLimit     = 5
	MaxStepResponseBytes  = 2 << 20
	DefaultStepTimeoutMS  = 10000
	MaxStepTimeoutMS      = 60000
	DefaultRetryBackoffMS = 50
	MaxRetryBackoffMS     = 5000
)

type RelayError struct {
	Code       string
	Phase      string
	StepID     string
	HTTPStatus int
	Message    string
	Err        error
}

func (e *RelayError) Error() string {
	if e == nil {
		return ""
	}
	var parts []string
	if e.Code != "" {
		parts = append(parts, e.Code)
	}
	if e.Phase != "" || e.StepID != "" {
		parts = append(parts, strings.Trim(e.Phase+"/"+e.StepID, "/"))
	}
	if e.HTTPStatus > 0 {
		parts = append(parts, fmt.Sprintf("HTTP %d", e.HTTPStatus))
	}
	prefix := strings.Join(parts, " ")
	if prefix == "" {
		return e.Message
	}
	if e.Message == "" && e.Err != nil {
		return fmt.Sprintf("relay %s: %v", prefix, e.Err)
	}
	return fmt.Sprintf("relay %s: %s", prefix, e.Message)
}

func (e *RelayError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Err
}

func (e *RelayError) ErrorCode() string {
	if e == nil {
		return ""
	}
	return strings.TrimSpace(e.Code)
}

type InputFieldSpec struct {
	Key          string `json:"key"`
	Label        string `json:"label"`
	Description  string `json:"description,omitempty"`
	DefaultValue string `json:"default_value,omitempty"`
	Required     bool   `json:"required,omitempty"`
	Placeholder  string `json:"placeholder,omitempty"`
}

type RetryPolicySpec struct {
	OnStatus       []int    `json:"on_status,omitempty"`
	OnBodyContains []string `json:"on_body_contains,omitempty"`
	MaxRetries     int      `json:"max_retries,omitempty"`
	BackoffMS      int      `json:"backoff_ms,omitempty"`
}

type StepCondition struct {
	Var    string   `json:"var,omitempty"`
	Op     string   `json:"op"`
	Value  string   `json:"value,omitempty"`
	Values []string `json:"values,omitempty"`
}

type TransformOpSpec struct {
	Op      string `json:"op"`
	Key     string `json:"key,omitempty"`
	Old     string `json:"old,omitempty"`
	New     string `json:"new,omitempty"`
	Pattern string `json:"pattern,omitempty"`
	Start   int    `json:"start,omitempty"`
	End     int    `json:"end,omitempty"`
	HasEnd  bool   `json:"has_end,omitempty"`
}

type VarAssignmentSpec struct {
	Scope string `json:"scope,omitempty"`
	Name  string `json:"name"`
	Value string `json:"value"`
}

type HTTPRequestStepSpec struct {
	Method             string            `json:"method,omitempty"`
	Path               string            `json:"path"`
	Headers            map[string]string `json:"headers,omitempty"`
	Query              map[string]string `json:"query,omitempty"`
	Body               string            `json:"body,omitempty"`
	ContentType        string            `json:"content_type,omitempty"`
	ExpectStatus       []int             `json:"expect_status,omitempty"`
	InheritSiteHeaders *bool             `json:"inherit_site_headers,omitempty"`
	TimeoutMS          int               `json:"timeout_ms,omitempty"`
	MaxRedirects       int               `json:"max_redirects,omitempty"`
}

type ExtractStepSpec struct {
	From         string `json:"from"`
	Name         string `json:"name,omitempty"`
	Mode         string `json:"mode"`
	Pattern      string `json:"pattern,omitempty"`
	Group        int    `json:"group,omitempty"`
	Selector     string `json:"selector,omitempty"`
	Attr         string `json:"attr,omitempty"`
	Path         string `json:"path,omitempty"`
	SaveTo       string `json:"save_to"`
	Scope        string `json:"scope,omitempty"`
	Optional     bool   `json:"optional,omitempty"`
	DefaultValue string `json:"default_value,omitempty"`
}

type TransformStepSpec struct {
	Input  string            `json:"input"`
	Ops    []TransformOpSpec `json:"ops"`
	SaveTo string            `json:"save_to"`
	Scope  string            `json:"scope,omitempty"`
}

type SetVarStepSpec struct {
	Assignments []VarAssignmentSpec `json:"assignments"`
}

type SetRequestStepSpec struct {
	Headers      map[string]string `json:"headers,omitempty"`
	Query        map[string]string `json:"query,omitempty"`
	Cookies      map[string]string `json:"cookies,omitempty"`
	FormFields   map[string]string `json:"form_fields,omitempty"`
	Placeholders map[string]string `json:"placeholders,omitempty"`
}

type StepSpec struct {
	ID          string               `json:"id"`
	Name        string               `json:"name,omitempty"`
	Type        string               `json:"type"`
	When        *StepCondition       `json:"when,omitempty"`
	HTTPRequest *HTTPRequestStepSpec `json:"http_request,omitempty"`
	Extract     *ExtractStepSpec     `json:"extract,omitempty"`
	Transform   *TransformStepSpec   `json:"transform,omitempty"`
	SetVar      *SetVarStepSpec      `json:"set_var,omitempty"`
	SetRequest  *SetRequestStepSpec  `json:"set_request,omitempty"`
}

type PipelineSpec struct {
	ID           string           `json:"id"`
	Name         string           `json:"name"`
	Description  string           `json:"description,omitempty"`
	Version      int              `json:"version"`
	IsBuiltin    bool             `json:"is_builtin"`
	SpecHash     string           `json:"spec_hash,omitempty"`
	Concurrency  string           `json:"concurrency"`
	Inputs       []InputFieldSpec `json:"inputs,omitempty"`
	PreRequest   []StepSpec       `json:"pre_request,omitempty"`
	PostResponse []StepSpec       `json:"post_response,omitempty"`
	RetryPolicy  *RetryPolicySpec `json:"retry_policy,omitempty"`
	CreatedAt    string           `json:"created_at,omitempty"`
	UpdatedAt    string           `json:"updated_at,omitempty"`
	SiteCount    int              `json:"site_count,omitempty"`
}

type RequestMutation struct {
	Headers      map[string]string `json:"headers,omitempty"`
	Query        map[string]string `json:"query,omitempty"`
	Cookies      map[string]string `json:"cookies,omitempty"`
	FormFields   map[string]string `json:"form_fields,omitempty"`
	Placeholders map[string]string `json:"placeholders,omitempty"`
}

func (m RequestMutation) Empty() bool {
	return len(m.Headers) == 0 &&
		len(m.Query) == 0 &&
		len(m.Cookies) == 0 &&
		len(m.FormFields) == 0 &&
		len(m.Placeholders) == 0
}

type RequestContext struct {
	TargetURL   string
	Method      string
	SiteHeaders map[string]string
	SiteQuery   map[string]string
	Body        []byte
	Attempt     int
}

type ResponseContext struct {
	TargetURL  string
	StatusCode int
	Headers    http.Header
	Cookies    []*http.Cookie
	Body       []byte
}

type StepTrace struct {
	Phase      string            `json:"phase"`
	StepID     string            `json:"step_id"`
	StepName   string            `json:"step_name,omitempty"`
	StepType   string            `json:"step_type"`
	Skipped    bool              `json:"skipped,omitempty"`
	DurationMS int64             `json:"duration_ms"`
	HTTPMethod string            `json:"http_method,omitempty"`
	HTTPURL    string            `json:"http_url,omitempty"`
	HTTPStatus int               `json:"http_status,omitempty"`
	Outputs    map[string]string `json:"outputs,omitempty"`
	Error      string            `json:"error,omitempty"`
}

type TestRunRequest struct {
	Spec         PipelineSpec
	Endpoint     string
	RelayVars    map[string]string
	SiteHeaders  map[string]string
	SiteQuery    map[string]string
	SampleMethod string
	SampleBody   []byte
	Client       *http.Client
	CookieJar    http.CookieJar
	Timeout      time.Duration
}

type TestRunResult struct {
	OK          bool              `json:"ok"`
	Error       string            `json:"error,omitempty"`
	DurationMS  int64             `json:"duration_ms"`
	Steps       []StepTrace       `json:"steps"`
	Mutation    RequestMutation   `json:"mutation"`
	SessionVars map[string]string `json:"session_vars,omitempty"`
	Vars        map[string]string `json:"vars,omitempty"`
}

type RuntimeOptions struct {
	Spec        PipelineSpec
	RelayVars   map[string]string
	Client      *http.Client
	CookieJar   http.CookieJar
	SiteHeaders map[string]string
	SiteQuery   map[string]string
	Timeout     time.Duration
	Now         func() time.Time
}

type ExecutionState struct {
	Vars          map[string]string
	DeferredSteps []StepSpec
}

type Lease struct {
	release func()
}

func (l *Lease) Release() {
	if l == nil || l.release == nil {
		return
	}
	fn := l.release
	l.release = nil
	fn()
}

type PreparedRequest struct {
	Mutation RequestMutation
	State    *ExecutionState
}

type RuntimeRunner interface {
	Spec() PipelineSpec
	IsSerial() bool
	Acquire(ctx context.Context) (*Lease, error)
	BeforeRequest(ctx context.Context, reqCtx RequestContext) (PreparedRequest, error)
	FinalizeRequest(ctx context.Context, reqCtx RequestContext, prepared PreparedRequest) (RequestMutation, error)
	AfterResponse(ctx context.Context, respCtx ResponseContext) error
	ShouldRetry(attempt int, statusCode int, body []byte) (bool, time.Duration)
	ResetSession()
}
