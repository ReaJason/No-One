package relay

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

func (p PipelineSpec) Normalized() PipelineSpec {
	out := p
	out.ID = strings.TrimSpace(out.ID)
	out.Name = strings.TrimSpace(out.Name)
	out.Description = strings.TrimSpace(out.Description)
	if out.Version <= 0 {
		out.Version = Version
	}
	out.Concurrency = strings.TrimSpace(out.Concurrency)
	if out.Concurrency == "" {
		out.Concurrency = ConcurrencySerial
	}
	if len(p.Inputs) > 0 {
		out.Inputs = make([]InputFieldSpec, len(p.Inputs))
		for i, field := range p.Inputs {
			field.Key = strings.TrimSpace(field.Key)
			field.Label = strings.TrimSpace(field.Label)
			field.Description = strings.TrimSpace(field.Description)
			field.Placeholder = strings.TrimSpace(field.Placeholder)
			out.Inputs[i] = field
		}
	} else {
		out.Inputs = nil
	}
	out.PreRequest = normalizeSteps(p.PreRequest)
	out.PostResponse = normalizeSteps(p.PostResponse)
	if p.RetryPolicy != nil {
		rp := *p.RetryPolicy
		if len(rp.OnStatus) > 0 {
			rp.OnStatus = append([]int(nil), rp.OnStatus...)
		} else {
			rp.OnStatus = nil
		}
		if len(rp.OnBodyContains) > 0 {
			rp.OnBodyContains = append([]string(nil), rp.OnBodyContains...)
		} else {
			rp.OnBodyContains = nil
		}
		out.RetryPolicy = &rp
	}
	return out
}

func normalizeSteps(steps []StepSpec) []StepSpec {
	if len(steps) == 0 {
		return nil
	}
	out := make([]StepSpec, len(steps))
	for i, s := range steps {
		s.ID = strings.TrimSpace(s.ID)
		s.Name = strings.TrimSpace(s.Name)
		s.Type = strings.TrimSpace(s.Type)
		if s.When != nil {
			w := *s.When
			w.Var = strings.TrimSpace(w.Var)
			w.Op = strings.TrimSpace(w.Op)
			if len(w.Values) > 0 {
				w.Values = append([]string(nil), w.Values...)
			} else {
				w.Values = nil
			}
			s.When = &w
		}
		if s.HTTPRequest != nil {
			h := *s.HTTPRequest
			h.Method = strings.TrimSpace(h.Method)
			if h.Method == "" {
				h.Method = "GET"
			} else if !strings.Contains(h.Method, "{{") {
				h.Method = strings.ToUpper(h.Method)
			}
			h.Path = strings.TrimSpace(h.Path)
			h.ContentType = strings.TrimSpace(h.ContentType)
			if len(h.Headers) > 0 {
				h.Headers = maps.Clone(h.Headers)
			} else {
				h.Headers = nil
			}
			if len(h.Query) > 0 {
				h.Query = maps.Clone(h.Query)
			} else {
				h.Query = nil
			}
			if len(h.ExpectStatus) > 0 {
				h.ExpectStatus = append([]int(nil), h.ExpectStatus...)
			} else {
				h.ExpectStatus = nil
			}
			if h.InheritSiteHeaders != nil {
				v := *h.InheritSiteHeaders
				h.InheritSiteHeaders = &v
			}
			s.HTTPRequest = &h
		}
		if s.Extract != nil {
			e := *s.Extract
			e.From = strings.TrimSpace(e.From)
			e.Name = strings.TrimSpace(e.Name)
			e.Mode = strings.TrimSpace(e.Mode)
			e.Selector = strings.TrimSpace(e.Selector)
			e.Attr = strings.TrimSpace(e.Attr)
			e.Path = strings.TrimSpace(e.Path)
			e.SaveTo = strings.TrimSpace(e.SaveTo)
			e.Scope = strings.TrimSpace(e.Scope)
			if e.Scope == "" {
				e.Scope = ScopeVars
			}
			s.Extract = &e
		}
		if s.Transform != nil {
			t := *s.Transform
			t.SaveTo = strings.TrimSpace(t.SaveTo)
			t.Scope = strings.TrimSpace(t.Scope)
			if t.Scope == "" {
				t.Scope = ScopeVars
			}
			if len(t.Ops) > 0 {
				t.Ops = append([]TransformOpSpec(nil), t.Ops...)
				for j := range t.Ops {
					t.Ops[j].Op = strings.TrimSpace(t.Ops[j].Op)
				}
			} else {
				t.Ops = nil
			}
			s.Transform = &t
		}
		if s.SetVar != nil {
			sv := *s.SetVar
			if len(sv.Assignments) > 0 {
				sv.Assignments = append([]VarAssignmentSpec(nil), sv.Assignments...)
				for j := range sv.Assignments {
					sv.Assignments[j].Name = strings.TrimSpace(sv.Assignments[j].Name)
					sv.Assignments[j].Scope = strings.TrimSpace(sv.Assignments[j].Scope)
					if sv.Assignments[j].Scope == "" {
						sv.Assignments[j].Scope = ScopeVars
					}
				}
			} else {
				sv.Assignments = nil
			}
			s.SetVar = &sv
		}
		if s.SetRequest != nil {
			sr := *s.SetRequest
			if len(sr.Headers) > 0 {
				sr.Headers = maps.Clone(sr.Headers)
			} else {
				sr.Headers = nil
			}
			if len(sr.Query) > 0 {
				sr.Query = maps.Clone(sr.Query)
			} else {
				sr.Query = nil
			}
			if len(sr.Cookies) > 0 {
				sr.Cookies = maps.Clone(sr.Cookies)
			} else {
				sr.Cookies = nil
			}
			if len(sr.FormFields) > 0 {
				sr.FormFields = maps.Clone(sr.FormFields)
			} else {
				sr.FormFields = nil
			}
			if len(sr.Placeholders) > 0 {
				sr.Placeholders = maps.Clone(sr.Placeholders)
			} else {
				sr.Placeholders = nil
			}
			s.SetRequest = &sr
		}
		out[i] = s
	}
	return out
}

func (p PipelineSpec) Validate() error {
	norm := p.Normalized()
	if norm.ID == "" {
		return invalidErr("", "", "pipeline id is required")
	}
	if norm.Name == "" {
		return invalidErr("", "", "pipeline name is required")
	}
	if norm.Version != Version {
		return invalidErr("", "", fmt.Sprintf("unsupported pipeline version %d", norm.Version))
	}
	if norm.Concurrency != ConcurrencySerial && norm.Concurrency != ConcurrencyIndependent {
		return invalidErr("", "", fmt.Sprintf("unsupported concurrency %q", norm.Concurrency))
	}
	if len(norm.Inputs) > MaxInputs {
		return invalidErr("", "", fmt.Sprintf("at most %d inputs are allowed", MaxInputs))
	}
	seenInputs := make(map[string]struct{}, len(norm.Inputs))
	for _, field := range norm.Inputs {
		if field.Key == "" {
			return invalidErr("", "", "input key is required")
		}
		if !isValidIdentifier(field.Key) {
			return invalidErr("", "", fmt.Sprintf("invalid input key %q", field.Key))
		}
		if _, dup := seenInputs[field.Key]; dup {
			return invalidErr("", "", fmt.Sprintf("duplicate input key %q", field.Key))
		}
		seenInputs[field.Key] = struct{}{}
	}
	if len(norm.PreRequest) > MaxPreRequestSteps {
		return invalidErr("pre_request", "", fmt.Sprintf("at most %d pre_request steps are allowed", MaxPreRequestSteps))
	}
	if len(norm.PostResponse) > MaxPostResponseSteps {
		return invalidErr("post_response", "", fmt.Sprintf("at most %d post_response steps are allowed", MaxPostResponseSteps))
	}
	if err := validatePhaseSteps("pre_request", norm.PreRequest); err != nil {
		return err
	}
	if err := validatePhaseSteps("post_response", norm.PostResponse); err != nil {
		return err
	}
	if norm.RetryPolicy != nil {
		if err := validateRetryPolicy(norm.RetryPolicy); err != nil {
			return err
		}
	}
	return nil
}

func validatePhaseSteps(phase string, steps []StepSpec) error {
	seenIDs := make(map[string]struct{}, len(steps))
	for _, step := range steps {
		if step.ID == "" {
			return invalidErr(phase, "", "step id is required")
		}
		if _, dup := seenIDs[step.ID]; dup {
			return invalidErr(phase, step.ID, fmt.Sprintf("duplicate step id %q in %s", step.ID, phase))
		}
		seenIDs[step.ID] = struct{}{}
		if step.When != nil {
			if err := validateCondition(phase, step.ID, step.When); err != nil {
				return err
			}
		}
		switch step.Type {
		case StepHTTPRequest:
			if err := validateHTTPRequestStep(phase, step.ID, step.HTTPRequest); err != nil {
				return err
			}
		case StepExtract:
			if err := validateExtractStep(phase, step.ID, step.Extract); err != nil {
				return err
			}
		case StepTransform:
			if err := validateTransformStep(phase, step.ID, step.Transform); err != nil {
				return err
			}
		case StepSetVar:
			if err := validateSetVarStep(phase, step.ID, step.SetVar); err != nil {
				return err
			}
		case StepSetRequest:
			if phase == "post_response" {
				return invalidErr(phase, step.ID, "set_request step is not allowed in post_response")
			}
			if err := validateSetRequestStep(phase, step.ID, step.SetRequest); err != nil {
				return err
			}
		default:
			return invalidErr(phase, step.ID, fmt.Sprintf("unsupported step type %q", step.Type))
		}
	}
	return nil
}

func validateCondition(phase, stepID string, cond *StepCondition) error {
	switch cond.Op {
	case CondOpEmpty, CondOpNotEmpty, CondOpEq, CondOpNeq, CondOpContains:
		if cond.Var == "" {
			return invalidErr(phase, stepID, fmt.Sprintf("condition %q requires var", cond.Op))
		}
	case CondOpStatusEq:
		if strings.TrimSpace(cond.Value) == "" {
			return invalidErr(phase, stepID, "condition status_eq requires value")
		}
		if !strings.Contains(cond.Value, "{{") {
			code, err := strconv.Atoi(strings.TrimSpace(cond.Value))
			if err != nil || code < 100 || code > 599 {
				return invalidErr(phase, stepID, fmt.Sprintf("invalid status_eq value %q", cond.Value))
			}
		}
	case CondOpStatusIn:
		if len(cond.Values) == 0 && strings.TrimSpace(cond.Value) == "" {
			return invalidErr(phase, stepID, "condition status_in requires values")
		}
		for _, v := range cond.Values {
			if strings.Contains(v, "{{") {
				continue
			}
			code, err := strconv.Atoi(strings.TrimSpace(v))
			if err != nil || code < 100 || code > 599 {
				return invalidErr(phase, stepID, fmt.Sprintf("invalid status_in value %q", v))
			}
		}
	default:
		return invalidErr(phase, stepID, fmt.Sprintf("unsupported condition operator %q", cond.Op))
	}
	return nil
}

func validateHTTPRequestStep(phase, stepID string, spec *HTTPRequestStepSpec) error {
	if spec == nil {
		return invalidErr(phase, stepID, "http_request spec is required")
	}
	if spec.Path == "" {
		return invalidErr(phase, stepID, "http_request path is required")
	}
	if err := validateHTTPPathOrURL(spec.Path); err != nil {
		return invalidErr(phase, stepID, err.Error())
	}
	if !strings.Contains(spec.Method, "{{") {
		switch spec.Method {
		case http.MethodGet, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete, http.MethodHead, http.MethodOptions:
		default:
			return invalidErr(phase, stepID, fmt.Sprintf("unsupported HTTP method %q", spec.Method))
		}
	}
	if spec.MaxRedirects < 0 || spec.MaxRedirects > MaxRedirectsLimit {
		return invalidErr(phase, stepID, fmt.Sprintf("max_redirects must be between 0 and %d", MaxRedirectsLimit))
	}
	if spec.TimeoutMS < 0 || spec.TimeoutMS > MaxStepTimeoutMS {
		return invalidErr(phase, stepID, fmt.Sprintf("timeout_ms must be between 0 and %d", MaxStepTimeoutMS))
	}
	for _, code := range spec.ExpectStatus {
		if code < 100 || code > 599 {
			return invalidErr(phase, stepID, fmt.Sprintf("invalid expect_status %d", code))
		}
	}
	for k, v := range spec.Headers {
		if strings.ContainsAny(k, "\r\n") || strings.ContainsAny(v, "\r\n") {
			return invalidErr(phase, stepID, fmt.Sprintf("invalid CRLF in header %q", k))
		}
	}
	return nil
}

func validateHTTPPathOrURL(raw string) error {
	if strings.ContainsAny(raw, "\r\n") {
		return fmt.Errorf("http_request path must not contain CR/LF")
	}
	if strings.HasPrefix(raw, "{{") {
		return nil
	}
	if strings.HasPrefix(raw, "//") {
		return fmt.Errorf("protocol-relative URL %q is not allowed", raw)
	}
	// Strip template expressions before checking scheme so paths like /api/{{inputs.id}} parse cleanly.
	sanitized := stripTemplates(raw)
	u, err := url.Parse(sanitized)
	if err != nil {
		return fmt.Errorf("invalid http_request path %q: %w", raw, err)
	}
	if u.Scheme != "" {
		scheme := strings.ToLower(u.Scheme)
		if scheme != "http" && scheme != "https" {
			return fmt.Errorf("unsupported URL scheme %q in http_request path", u.Scheme)
		}
		if strings.TrimSpace(u.Host) == "" {
			return fmt.Errorf("absolute URL %q must include a host", raw)
		}
	}
	return nil
}

func validateExtractStep(phase, stepID string, spec *ExtractStepSpec) error {
	if spec == nil {
		return invalidErr(phase, stepID, "extract spec is required")
	}
	switch spec.From {
	case ExtractFromLastBody, ExtractFromLastHeader, ExtractFromLastCookie,
		ExtractFromResponseBody, ExtractFromResponseHeader, ExtractFromResponseCookie,
		ExtractFromCookieJar, ExtractFromVar:
	default:
		return invalidErr(phase, stepID, fmt.Sprintf("unsupported extract source %q", spec.From))
	}
	if spec.From == ExtractFromVar && spec.Name == "" {
		return invalidErr(phase, stepID, "extract from var requires name")
	}
	if (spec.From == ExtractFromLastHeader || spec.From == ExtractFromResponseHeader ||
		spec.From == ExtractFromLastCookie || spec.From == ExtractFromResponseCookie ||
		spec.From == ExtractFromCookieJar) && spec.Name == "" {
		return invalidErr(phase, stepID, fmt.Sprintf("extract from %s requires name", spec.From))
	}
	switch spec.Mode {
	case ExtractRaw:
	case ExtractRegex:
		if spec.Pattern == "" {
			return invalidErr(phase, stepID, "regex extract requires pattern")
		}
		if spec.Group < 0 {
			return invalidErr(phase, stepID, "regex extract group cannot be negative")
		}
		if !strings.Contains(spec.Pattern, "{{") {
			if _, err := regexp.Compile(spec.Pattern); err != nil {
				return invalidErr(phase, stepID, fmt.Sprintf("invalid extract regex %q: %v", spec.Pattern, err))
			}
		}
	case ExtractJSONPath:
		if spec.Path == "" {
			return invalidErr(phase, stepID, "json_path extract requires path")
		}
	case ExtractHTMLAttr:
		if spec.Selector == "" && spec.Name == "" {
			return invalidErr(phase, stepID, "html_attr extract requires selector or name")
		}
	case ExtractHTMLMeta:
		if spec.Name == "" && spec.Selector == "" {
			return invalidErr(phase, stepID, "html_meta extract requires name or selector")
		}
	case ExtractCookie:
		if spec.Name == "" {
			return invalidErr(phase, stepID, "cookie extract requires name")
		}
	case ExtractHeader:
		if spec.Name == "" {
			return invalidErr(phase, stepID, "header extract requires name")
		}
	default:
		return invalidErr(phase, stepID, fmt.Sprintf("unsupported extract mode %q", spec.Mode))
	}
	if spec.SaveTo == "" {
		return invalidErr(phase, stepID, "extract save_to is required")
	}
	if !isValidScope(spec.Scope) {
		return invalidErr(phase, stepID, fmt.Sprintf("unsupported scope %q", spec.Scope))
	}
	return nil
}

func validateTransformStep(phase, stepID string, spec *TransformStepSpec) error {
	if spec == nil {
		return invalidErr(phase, stepID, "transform spec is required")
	}
	if spec.SaveTo == "" {
		return invalidErr(phase, stepID, "transform save_to is required")
	}
	if !isValidScope(spec.Scope) {
		return invalidErr(phase, stepID, fmt.Sprintf("unsupported scope %q", spec.Scope))
	}
	if len(spec.Ops) == 0 {
		return invalidErr(phase, stepID, "transform requires at least one op")
	}
	for _, op := range spec.Ops {
		switch op.Op {
		case TransformTrim, TransformLower, TransformUpper,
			TransformURLDecode, TransformURLEncode, TransformHTMLUnescape,
			TransformBase64Encode, TransformBase64Decode,
			TransformBase64URLEncode, TransformBase64URLDecode,
			TransformHexEncode, TransformHexDecode,
			TransformMD5Hex, TransformSHA1Hex, TransformSHA256Hex,
			TransformSlice:
		case TransformHMACSHA256Hex, TransformHMACSHA256B64:
			if op.Key == "" {
				return invalidErr(phase, stepID, fmt.Sprintf("transform op %q requires key", op.Op))
			}
		case TransformReplace:
			if op.Old == "" {
				return invalidErr(phase, stepID, "transform op replace requires old")
			}
		case TransformRegexReplace:
			if op.Pattern == "" {
				return invalidErr(phase, stepID, "transform op regex_replace requires pattern")
			}
			if !strings.Contains(op.Pattern, "{{") {
				if _, err := regexp.Compile(op.Pattern); err != nil {
					return invalidErr(phase, stepID, fmt.Sprintf("invalid transform regex %q: %v", op.Pattern, err))
				}
			}
		default:
			return invalidErr(phase, stepID, fmt.Sprintf("unsupported transform op %q", op.Op))
		}
	}
	return nil
}

func validateSetVarStep(phase, stepID string, spec *SetVarStepSpec) error {
	if spec == nil || len(spec.Assignments) == 0 {
		return invalidErr(phase, stepID, "set_var requires at least one assignment")
	}
	for _, a := range spec.Assignments {
		if a.Name == "" {
			return invalidErr(phase, stepID, "set_var assignment name is required")
		}
		if !isValidScope(a.Scope) {
			return invalidErr(phase, stepID, fmt.Sprintf("unsupported scope %q", a.Scope))
		}
	}
	return nil
}

func validateSetRequestStep(phase, stepID string, spec *SetRequestStepSpec) error {
	if spec == nil {
		return invalidErr(phase, stepID, "set_request spec is required")
	}
	if len(spec.Headers) == 0 && len(spec.Query) == 0 && len(spec.Cookies) == 0 &&
		len(spec.FormFields) == 0 && len(spec.Placeholders) == 0 {
		return invalidErr(phase, stepID, "set_request must modify at least one request field")
	}
	for k, v := range spec.Headers {
		if strings.ContainsAny(k, "\r\n") || strings.ContainsAny(v, "\r\n") {
			return invalidErr(phase, stepID, fmt.Sprintf("invalid CRLF in set_request header %q", k))
		}
	}
	return nil
}

func validateRetryPolicy(rp *RetryPolicySpec) error {
	if rp.MaxRetries < 0 || rp.MaxRetries > MaxRetriesLimit {
		return invalidErr("retry_policy", "", fmt.Sprintf("max_retries must be between 0 and %d", MaxRetriesLimit))
	}
	if rp.BackoffMS < 0 || rp.BackoffMS > MaxRetryBackoffMS {
		return invalidErr("retry_policy", "", fmt.Sprintf("backoff_ms must be between 0 and %d", MaxRetryBackoffMS))
	}
	for _, code := range rp.OnStatus {
		if code < 100 || code > 599 {
			return invalidErr("retry_policy", "", fmt.Sprintf("invalid retry status code %d", code))
		}
	}
	return nil
}

func invalidErr(phase, stepID, msg string) *RelayError {
	return &RelayError{
		Code:    ErrCodeInvalidPipeline,
		Phase:   phase,
		StepID:  stepID,
		Message: msg,
	}
}

func isValidScope(scope string) bool {
	return scope == ScopeVars || scope == ScopeSession
}

func isValidIdentifier(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_' || c == '-' || c == '.' {
			continue
		}
		return false
	}
	return true
}

func stripTemplates(s string) string {
	var b strings.Builder
	for offset := 0; offset < len(s); {
		rel := strings.Index(s[offset:], "{{")
		if rel < 0 {
			b.WriteString(s[offset:])
			break
		}
		start := offset + rel
		b.WriteString(s[offset:start])
		endRel := strings.Index(s[start+2:], "}}")
		if endRel < 0 {
			b.WriteString(s[start:])
			break
		}
		b.WriteString("x")
		offset = start + 2 + endRel + 2
	}
	return b.String()
}

func (p PipelineSpec) SpecHashValue() string {
	norm := p.Normalized()
	canonical := struct {
		Version      int              `json:"version"`
		Concurrency  string           `json:"concurrency"`
		Inputs       []InputFieldSpec `json:"inputs,omitempty"`
		PreRequest   []StepSpec       `json:"pre_request,omitempty"`
		PostResponse []StepSpec       `json:"post_response,omitempty"`
		RetryPolicy  *RetryPolicySpec `json:"retry_policy,omitempty"`
	}{
		Version:      norm.Version,
		Concurrency:  norm.Concurrency,
		Inputs:       norm.Inputs,
		PreRequest:   norm.PreRequest,
		PostResponse: norm.PostResponse,
		RetryPolicy:  norm.RetryPolicy,
	}
	raw, _ := json.Marshal(canonical)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func (p PipelineSpec) WithHash() PipelineSpec {
	norm := p.Normalized()
	norm.SpecHash = norm.SpecHashValue()
	return norm
}

func ValidateRelayVars(spec PipelineSpec, vars map[string]string) (map[string]string, error) {
	resolved := make(map[string]string, len(spec.Inputs)+len(vars))
	for _, field := range spec.Inputs {
		key := strings.TrimSpace(field.Key)
		if key == "" {
			continue
		}
		val, ok := vars[key]
		if !ok || strings.TrimSpace(val) == "" {
			val = field.DefaultValue
		}
		if field.Required && strings.TrimSpace(val) == "" {
			return nil, &RelayError{Code: ErrCodeInvalidPipeline, Message: fmt.Sprintf("missing required relay input %q", key)}
		}
		if val != "" {
			resolved[key] = val
		}
	}
	for k, v := range vars {
		trimmed := strings.TrimSpace(k)
		if trimmed == "" {
			continue
		}
		if _, exists := resolved[trimmed]; !exists {
			resolved[trimmed] = v
		}
	}
	return resolved, nil
}
