package relay

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

type lastHTTPResponse struct {
	StatusCode int
	Headers    http.Header
	Cookies    []*http.Cookie
	Body       []byte
}

type Runtime struct {
	spec        PipelineSpec
	inputs      map[string]string
	client      *http.Client
	jar         http.CookieJar
	siteHeaders map[string]string
	siteQuery   map[string]string
	timeout     time.Duration
	now         func() time.Time
	sem         chan struct{}

	mu          sync.RWMutex
	sessionVars map[string]string
	pendingLast map[*ExecutionState]*lastHTTPResponse
}

func NewRuntime(opts RuntimeOptions) (*Runtime, error) {
	spec := opts.Spec.WithHash()
	if err := spec.Validate(); err != nil {
		return nil, err
	}
	inputs, err := ValidateRelayVars(spec, opts.RelayVars)
	if err != nil {
		return nil, err
	}
	client := opts.Client
	if client == nil {
		client = &http.Client{}
	}
	jar := opts.CookieJar
	if jar == nil {
		jar, _ = cookiejar.New(nil)
	}
	nowFn := opts.Now
	if nowFn == nil {
		nowFn = time.Now
	}
	var sem chan struct{}
	if spec.Concurrency == ConcurrencySerial {
		sem = make(chan struct{}, 1)
	}
	return &Runtime{
		spec:        spec,
		inputs:      inputs,
		client:      client,
		jar:         jar,
		siteHeaders: maps.Clone(opts.SiteHeaders),
		siteQuery:   maps.Clone(opts.SiteQuery),
		timeout:     opts.Timeout,
		now:         nowFn,
		sem:         sem,
		sessionVars: make(map[string]string),
		pendingLast: make(map[*ExecutionState]*lastHTTPResponse),
	}, nil
}

func (r *Runtime) Spec() PipelineSpec {
	if r == nil {
		return PipelineSpec{}
	}
	return r.spec
}

func (r *Runtime) IsSerial() bool {
	return r != nil && r.spec.Concurrency == ConcurrencySerial
}

func (r *Runtime) Acquire(ctx context.Context) (*Lease, error) {
	if r == nil || !r.IsSerial() || r.sem == nil {
		return &Lease{}, nil
	}
	select {
	case r.sem <- struct{}{}:
		var once sync.Once
		return &Lease{
			release: func() {
				once.Do(func() {
					<-r.sem
				})
			},
		}, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (r *Runtime) ResetSession() {
	if r == nil {
		return
	}
	r.mu.Lock()
	clear(r.sessionVars)
	r.mu.Unlock()
}

func (r *Runtime) sessionSnapshot() map[string]string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if len(r.sessionVars) == 0 {
		return nil
	}
	return maps.Clone(r.sessionVars)
}

func (r *Runtime) getSessionVar(key string) (string, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	v, ok := r.sessionVars[key]
	return v, ok
}

func (r *Runtime) setSessionVar(key, value string) {
	r.mu.Lock()
	r.sessionVars[key] = value
	r.mu.Unlock()
}

func (r *Runtime) BeforeRequest(ctx context.Context, reqCtx RequestContext) (PreparedRequest, error) {
	prepared, _, err := r.beforeRequestInternal(ctx, reqCtx, false)
	return prepared, err
}

func (r *Runtime) FinalizeRequest(ctx context.Context, reqCtx RequestContext, prepared PreparedRequest) (RequestMutation, error) {
	mut, _, err := r.finalizeRequestInternal(ctx, reqCtx, prepared, false)
	return mut, err
}

func (r *Runtime) AfterResponse(ctx context.Context, respCtx ResponseContext) error {
	if r == nil {
		return nil
	}
	if r.jar != nil && respCtx.TargetURL != "" && len(respCtx.Cookies) > 0 {
		if u, err := url.Parse(respCtx.TargetURL); err == nil {
			r.jar.SetCookies(u, respCtx.Cookies)
		}
	}
	if len(r.spec.PostResponse) == 0 {
		return nil
	}
	ec := &execContext{
		runtime:  r,
		phase:    "post_response",
		reqCtx:   RequestContext{TargetURL: respCtx.TargetURL},
		mainResp: &respCtx,
		vars:     make(map[string]string),
	}
	_, err := ec.runSteps(ctx, r.spec.PostResponse, nil, false, false)
	return err
}

func (r *Runtime) ShouldRetry(attempt, statusCode int, body []byte) (bool, time.Duration) {
	if r == nil || r.spec.RetryPolicy == nil {
		return false, 0
	}
	rp := r.spec.RetryPolicy
	if rp.MaxRetries <= 0 || attempt >= rp.MaxRetries {
		return false, 0
	}
	matched := slices.Contains(rp.OnStatus, statusCode)
	if !matched && len(rp.OnBodyContains) > 0 && len(body) > 0 {
		bodyStr := string(body)
		for _, needle := range rp.OnBodyContains {
			if needle != "" && strings.Contains(bodyStr, needle) {
				matched = true
				break
			}
		}
	}
	if !matched {
		return false, 0
	}
	backoffMS := rp.BackoffMS
	if backoffMS <= 0 {
		backoffMS = DefaultRetryBackoffMS
	}
	return true, time.Duration(backoffMS) * time.Millisecond
}

func (r *Runtime) beforeRequestInternal(ctx context.Context, reqCtx RequestContext, collectTrace bool) (PreparedRequest, []StepTrace, error) {
	if r == nil || len(r.spec.PreRequest) == 0 {
		return PreparedRequest{State: &ExecutionState{Vars: make(map[string]string)}}, nil, nil
	}
	ec := &execContext{
		runtime:      r,
		phase:        "pre_request",
		reqCtx:       reqCtx,
		vars:         make(map[string]string),
		collectTrace: collectTrace,
	}
	var mutation RequestMutation
	deferred, err := ec.runSteps(ctx, r.spec.PreRequest, &mutation, len(reqCtx.Body) == 0, collectTrace)
	state := &ExecutionState{
		Vars:          ec.vars,
		DeferredSteps: deferred,
	}
	if err == nil && len(deferred) > 0 && ec.lastResp != nil {
		r.mu.Lock()
		r.pendingLast[state] = ec.lastResp
		r.mu.Unlock()
	}
	return PreparedRequest{Mutation: mutation, State: state}, ec.traces, err
}

func (r *Runtime) finalizeRequestInternal(ctx context.Context, reqCtx RequestContext, prepared PreparedRequest, collectTrace bool) (RequestMutation, []StepTrace, error) {
	mutation := cloneMutation(prepared.Mutation)
	if r == nil || prepared.State == nil || len(prepared.State.DeferredSteps) == 0 {
		return mutation, nil, nil
	}
	var lastResp *lastHTTPResponse
	r.mu.Lock()
	if lr, ok := r.pendingLast[prepared.State]; ok {
		lastResp = lr
		delete(r.pendingLast, prepared.State)
	}
	r.mu.Unlock()

	vars := prepared.State.Vars
	if vars == nil {
		vars = make(map[string]string)
	}
	ec := &execContext{
		runtime:      r,
		phase:        "pre_request",
		reqCtx:       reqCtx,
		vars:         vars,
		lastResp:     lastResp,
		collectTrace: collectTrace,
	}
	_, err := ec.runSteps(ctx, prepared.State.DeferredSteps, &mutation, false, collectTrace)
	return mutation, ec.traces, err
}

func TestRun(ctx context.Context, req TestRunRequest) TestRunResult {
	start := time.Now()
	rt, err := NewRuntime(RuntimeOptions{
		Spec:        req.Spec,
		RelayVars:   req.RelayVars,
		Client:      req.Client,
		CookieJar:   req.CookieJar,
		SiteHeaders: req.SiteHeaders,
		SiteQuery:   req.SiteQuery,
		Timeout:     req.Timeout,
	})
	if err != nil {
		return TestRunResult{
			OK:         false,
			Error:      err.Error(),
			DurationMS: time.Since(start).Milliseconds(),
			Steps:      []StepTrace{},
		}
	}
	method := strings.TrimSpace(req.SampleMethod)
	if method == "" {
		method = http.MethodPost
	}
	reqCtx := RequestContext{
		TargetURL:   req.Endpoint,
		Method:      strings.ToUpper(method),
		SiteHeaders: req.SiteHeaders,
		SiteQuery:   req.SiteQuery,
	}
	prepared, traces1, err := rt.beforeRequestInternal(ctx, reqCtx, true)
	if err != nil {
		return TestRunResult{
			OK:          false,
			Error:       err.Error(),
			DurationMS:  time.Since(start).Milliseconds(),
			Steps:       nonNilTraces(traces1),
			Mutation:    prepared.Mutation,
			SessionVars: rt.sessionSnapshot(),
			Vars:        nonEmptyMap(prepared.State),
		}
	}
	reqCtx.Body = req.SampleBody
	finalMut, traces2, err := rt.finalizeRequestInternal(ctx, reqCtx, prepared, true)
	allTraces := make([]StepTrace, 0, len(traces1)+len(traces2))
	allTraces = append(allTraces, traces1...)
	allTraces = append(allTraces, traces2...)
	res := TestRunResult{
		OK:          err == nil,
		DurationMS:  time.Since(start).Milliseconds(),
		Steps:       nonNilTraces(allTraces),
		Mutation:    finalMut,
		SessionVars: rt.sessionSnapshot(),
		Vars:        nonEmptyMap(prepared.State),
	}
	if err != nil {
		res.Error = err.Error()
	}
	return res
}

func nonNilTraces(traces []StepTrace) []StepTrace {
	if traces == nil {
		return []StepTrace{}
	}
	return traces
}

func nonEmptyMap(state *ExecutionState) map[string]string {
	if state == nil || len(state.Vars) == 0 {
		return nil
	}
	return maps.Clone(state.Vars)
}

type execContext struct {
	runtime      *Runtime
	phase        string
	reqCtx       RequestContext
	mainResp     *ResponseContext
	lastResp     *lastHTTPResponse
	vars         map[string]string
	collectTrace bool
	traces       []StepTrace
	parsedTarget *url.URL
	targetParsed bool
	bodyHash     string
	bodyHashed   bool
}

func (ec *execContext) targetURL() *url.URL {
	if !ec.targetParsed {
		ec.targetParsed = true
		if raw := strings.TrimSpace(ec.reqCtx.TargetURL); raw != "" {
			if u, err := url.Parse(raw); err == nil {
				ec.parsedTarget = u
			}
		}
	}
	return ec.parsedTarget
}

func (ec *execContext) bodySHA256() string {
	if !ec.bodyHashed {
		sum := sha256.Sum256(ec.reqCtx.Body)
		ec.bodyHash = hex.EncodeToString(sum[:])
		ec.bodyHashed = true
	}
	return ec.bodyHash
}

func (ec *execContext) runSteps(
	ctx context.Context,
	steps []StepSpec,
	mutation *RequestMutation,
	allowDefer bool,
	collectTrace bool,
) ([]StepSpec, error) {
	for i, step := range steps {
		if allowDefer && stepNeedsRequestBody(step) {
			return append([]StepSpec(nil), steps[i:]...), nil
		}
		stepStart := time.Now()
		trace := StepTrace{
			Phase:    ec.phase,
			StepID:   step.ID,
			StepName: step.Name,
			StepType: step.Type,
		}
		if step.When != nil && !ec.evalCondition(step.When) {
			if collectTrace {
				trace.Skipped = true
				trace.DurationMS = time.Since(stepStart).Milliseconds()
				ec.traces = append(ec.traces, trace)
			}
			continue
		}
		err := ec.runSingleStep(ctx, step, mutation, &trace)
		if collectTrace {
			trace.DurationMS = time.Since(stepStart).Milliseconds()
			if err != nil {
				trace.Error = err.Error()
			}
			ec.traces = append(ec.traces, trace)
		}
		if err != nil {
			return nil, err
		}
	}
	return nil, nil
}

func (ec *execContext) runSingleStep(ctx context.Context, step StepSpec, mutation *RequestMutation, trace *StepTrace) error {
	switch step.Type {
	case StepHTTPRequest:
		return ec.runHTTPRequestStep(ctx, step.ID, step.HTTPRequest, trace)
	case StepExtract:
		return ec.runExtractStep(step.ID, step.Extract, trace)
	case StepTransform:
		return ec.runTransformStep(step.ID, step.Transform, trace)
	case StepSetVar:
		return ec.runSetVarStep(step.SetVar, trace)
	case StepSetRequest:
		if mutation != nil {
			ec.runSetRequestStep(step.SetRequest, mutation, trace)
		}
		return nil
	default:
		return &RelayError{Code: ErrCodeStepFailed, Phase: ec.phase, StepID: step.ID, Message: fmt.Sprintf("unsupported step type %q", step.Type)}
	}
}

func (ec *execContext) runHTTPRequestStep(ctx context.Context, stepID string, spec *HTTPRequestStepSpec, trace *StepTrace) error {
	method := strings.ToUpper(strings.TrimSpace(ec.eval(spec.Method)))
	if method == "" {
		method = http.MethodGet
	}
	rawPath := strings.TrimSpace(ec.eval(spec.Path))
	if rawPath == "" {
		return &RelayError{Code: ErrCodeHTTPFailed, Phase: ec.phase, StepID: stepID, Message: "http_request resolved path is empty"}
	}
	hopURL, err := resolveStepURL(ec.targetURL(), rawPath)
	if err != nil {
		return &RelayError{Code: ErrCodeHTTPFailed, Phase: ec.phase, StepID: stepID, Message: err.Error(), Err: err}
	}
	if len(spec.Query) > 0 {
		q := hopURL.Query()
		for k, v := range spec.Query {
			rk := ec.eval(k)
			if rk != "" {
				q.Set(rk, ec.eval(v))
			}
		}
		hopURL.RawQuery = q.Encode()
	}

	bodyBytes := []byte(ec.eval(spec.Body))
	baseHeaders := http.Header{}
	inherit := spec.InheritSiteHeaders == nil || *spec.InheritSiteHeaders
	var explicitCookie string
	if inherit {
		for k, v := range ec.runtime.siteHeaders {
			if strings.EqualFold(k, "Cookie") {
				explicitCookie = v
				continue
			}
			if !isHopManagedHeader(k) {
				baseHeaders.Set(k, v)
			}
		}
		for k, v := range ec.reqCtx.SiteHeaders {
			if strings.EqualFold(k, "Cookie") {
				explicitCookie = v
				continue
			}
			if !isHopManagedHeader(k) {
				baseHeaders.Set(k, v)
			}
		}
	}
	for k, v := range spec.Headers {
		rk := strings.TrimSpace(ec.eval(k))
		if rk == "" {
			continue
		}
		rv := ec.eval(v)
		if strings.EqualFold(rk, "Cookie") {
			explicitCookie = rv
			continue
		}
		baseHeaders.Set(rk, rv)
	}
	if spec.ContentType != "" {
		baseHeaders.Set("Content-Type", ec.eval(spec.ContentType))
	}
	// Explicitly set Accept-Encoding so http.Transport never silently decompresses
	// and bypasses our 2 MiB pre- and post-decompression response limits.
	if baseHeaders.Get("Accept-Encoding") == "" {
		baseHeaders.Set("Accept-Encoding", "gzip")
	}

	timeout := ec.stepTimeout(spec.TimeoutMS)
	stepCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	// Shallow copy client so we never mutate shared http.Client and always enforce same-origin redirects manually.
	stepClient := *ec.runtime.client
	stepClient.Jar = nil
	stepClient.Timeout = 0
	stepClient.CheckRedirect = func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}

	maxRedirects := spec.MaxRedirects
	if maxRedirects <= 0 {
		maxRedirects = MaxRedirectsLimit
	}

	curMethod := method
	curURL := hopURL
	curBody := bodyBytes
	var resp *http.Response

	for hop := 0; ; hop++ {
		var bodyReader io.Reader
		if len(curBody) > 0 {
			bodyReader = bytes.NewReader(curBody)
		}
		req, err := http.NewRequestWithContext(stepCtx, curMethod, curURL.String(), bodyReader)
		if err != nil {
			return &RelayError{Code: ErrCodeHTTPFailed, Phase: ec.phase, StepID: stepID, Message: err.Error(), Err: err}
		}
		req.Header = baseHeaders.Clone()
		if len(curBody) == 0 {
			req.Header.Del("Content-Type")
		}
		if cookieHeader := ec.composeCookieHeader(curURL, explicitCookie); cookieHeader != "" {
			req.Header.Set("Cookie", cookieHeader)
		}

		resp, err = stepClient.Do(req)
		if err != nil {
			return &RelayError{Code: ErrCodeHTTPFailed, Phase: ec.phase, StepID: stepID, Message: err.Error(), Err: err}
		}
		if ec.runtime.jar != nil {
			if cookies := resp.Cookies(); len(cookies) > 0 {
				ec.runtime.jar.SetCookies(curURL, cookies)
			}
		}

		if isRedirectStatus(resp.StatusCode) {
			loc := strings.TrimSpace(resp.Header.Get("Location"))
			if loc != "" {
				_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
				_ = resp.Body.Close()

				if hop >= maxRedirects {
					return &RelayError{
						Code:       ErrCodeRedirectBlocked,
						Phase:      ec.phase,
						StepID:     stepID,
						HTTPStatus: resp.StatusCode,
						Message:    fmt.Sprintf("exceeded max redirects (%d)", maxRedirects),
					}
				}
				nextURL, parseErr := curURL.Parse(loc)
				if parseErr != nil {
					return &RelayError{
						Code:       ErrCodeRedirectBlocked,
						Phase:      ec.phase,
						StepID:     stepID,
						HTTPStatus: resp.StatusCode,
						Message:    fmt.Sprintf("invalid redirect location %q: %v", loc, parseErr),
						Err:        parseErr,
					}
				}
				if !sameOrigin(curURL, nextURL) {
					return &RelayError{
						Code:       ErrCodeRedirectBlocked,
						Phase:      ec.phase,
						StepID:     stepID,
						HTTPStatus: resp.StatusCode,
						Message:    fmt.Sprintf("redirect from %s to %s violates same-origin policy", curURL.String(), nextURL.String()),
					}
				}
				if (resp.StatusCode == http.StatusMovedPermanently || resp.StatusCode == http.StatusFound || resp.StatusCode == http.StatusSeeOther) &&
					curMethod != http.MethodGet && curMethod != http.MethodHead {
					curMethod = http.MethodGet
					curBody = nil
				}
				curURL = nextURL
				continue
			}
		}
		break
	}
	defer resp.Body.Close()

	trace.HTTPMethod = curMethod
	trace.HTTPURL = curURL.String()
	trace.HTTPStatus = resp.StatusCode

	rawBody, err := io.ReadAll(io.LimitReader(resp.Body, MaxStepResponseBytes+1))
	if err != nil {
		return &RelayError{
			Code:       ErrCodeHTTPFailed,
			Phase:      ec.phase,
			StepID:     stepID,
			HTTPStatus: resp.StatusCode,
			Message:    err.Error(),
			Err:        err,
		}
	}
	if len(rawBody) > MaxStepResponseBytes {
		return &RelayError{
			Code:       ErrCodeResponseTooLarge,
			Phase:      ec.phase,
			StepID:     stepID,
			HTTPStatus: resp.StatusCode,
			Message:    fmt.Sprintf("step response exceeds %d-byte limit", MaxStepResponseBytes),
		}
	}

	body := rawBody
	if strings.EqualFold(strings.TrimSpace(resp.Header.Get("Content-Encoding")), "gzip") {
		gz, gzErr := gzip.NewReader(bytes.NewReader(rawBody))
		if gzErr != nil {
			return &RelayError{
				Code:       ErrCodeHTTPFailed,
				Phase:      ec.phase,
				StepID:     stepID,
				HTTPStatus: resp.StatusCode,
				Message:    fmt.Sprintf("invalid gzip response: %v", gzErr),
				Err:        gzErr,
			}
		}
		decomp, dErr := io.ReadAll(io.LimitReader(gz, MaxStepResponseBytes+1))
		_ = gz.Close()
		if dErr != nil {
			return &RelayError{
				Code:       ErrCodeHTTPFailed,
				Phase:      ec.phase,
				StepID:     stepID,
				HTTPStatus: resp.StatusCode,
				Message:    fmt.Sprintf("invalid gzip response: %v", dErr),
				Err:        dErr,
			}
		}
		if len(decomp) > MaxStepResponseBytes {
			return &RelayError{
				Code:       ErrCodeResponseTooLarge,
				Phase:      ec.phase,
				StepID:     stepID,
				HTTPStatus: resp.StatusCode,
				Message:    fmt.Sprintf("decompressed step response exceeds %d-byte limit", MaxStepResponseBytes),
			}
		}
		body = decomp
	}

	ec.lastResp = &lastHTTPResponse{
		StatusCode: resp.StatusCode,
		Headers:    resp.Header.Clone(),
		Cookies:    resp.Cookies(),
		Body:       body,
	}

	var statusOK bool
	if len(spec.ExpectStatus) > 0 {
		statusOK = slices.Contains(spec.ExpectStatus, resp.StatusCode)
	} else {
		statusOK = resp.StatusCode >= 200 && resp.StatusCode < 300
	}
	if !statusOK {
		return &RelayError{
			Code:       ErrCodeHTTPFailed,
			Phase:      ec.phase,
			StepID:     stepID,
			HTTPStatus: resp.StatusCode,
			Message:    fmt.Sprintf("unexpected HTTP status %d", resp.StatusCode),
		}
	}
	return nil
}

func (ec *execContext) runExtractStep(stepID string, spec *ExtractStepSpec, trace *StepTrace) error {
	src := ec.resolveExtractSource(spec)
	val, err := executeExtract(ec.phase, stepID, spec, src, ec.eval)
	if err != nil {
		return err
	}
	saveKey := ec.eval(spec.SaveTo)
	ec.saveScopedVar(spec.Scope, saveKey, val)
	if ec.collectTrace {
		addTraceOutput(trace, spec.Scope+"."+saveKey, val)
	}
	return nil
}

func (ec *execContext) resolveExtractSource(spec *ExtractStepSpec) extractSourceData {
	switch spec.From {
	case ExtractFromLastBody:
		if ec.lastResp == nil {
			return extractSourceData{}
		}
		return extractSourceData{text: string(ec.lastResp.Body), found: true}
	case ExtractFromLastHeader:
		if ec.lastResp == nil {
			return extractSourceData{}
		}
		name := ec.eval(spec.Name)
		val, ok := lookupHeaderCI(ec.lastResp.Headers, name)
		return extractSourceData{text: val, headers: ec.lastResp.Headers, found: ok}
	case ExtractFromLastCookie:
		if ec.lastResp == nil {
			return extractSourceData{}
		}
		name := ec.eval(spec.Name)
		val, ok := lookupCookieExact(ec.lastResp.Cookies, name)
		return extractSourceData{text: val, cookies: ec.lastResp.Cookies, found: ok}
	case ExtractFromResponseBody:
		if ec.mainResp == nil {
			return extractSourceData{}
		}
		return extractSourceData{text: string(ec.mainResp.Body), found: true}
	case ExtractFromResponseHeader:
		if ec.mainResp == nil {
			return extractSourceData{}
		}
		name := ec.eval(spec.Name)
		val, ok := lookupHeaderCI(ec.mainResp.Headers, name)
		return extractSourceData{text: val, headers: ec.mainResp.Headers, found: ok}
	case ExtractFromResponseCookie:
		if ec.mainResp == nil {
			return extractSourceData{}
		}
		name := ec.eval(spec.Name)
		val, ok := lookupCookieExact(ec.mainResp.Cookies, name)
		return extractSourceData{text: val, cookies: ec.mainResp.Cookies, found: ok}
	case ExtractFromCookieJar:
		u := ec.targetURL()
		if ec.runtime.jar == nil || u == nil {
			return extractSourceData{}
		}
		cookies := ec.runtime.jar.Cookies(u)
		name := ec.eval(spec.Name)
		val, ok := lookupCookieExact(cookies, name)
		return extractSourceData{text: val, cookies: cookies, found: ok}
	case ExtractFromVar:
		name := ec.eval(spec.Name)
		val, ok := ec.lookupPath(name)
		return extractSourceData{text: val, found: ok}
	default:
		return extractSourceData{}
	}
}

func (ec *execContext) runTransformStep(stepID string, spec *TransformStepSpec, trace *StepTrace) error {
	input := ec.eval(spec.Input)
	out, err := applyTransformOps(input, spec.Ops, ec.eval)
	if err != nil {
		return &RelayError{
			Code:    ErrCodeStepFailed,
			Phase:   ec.phase,
			StepID:  stepID,
			Message: err.Error(),
			Err:     err,
		}
	}
	saveKey := ec.eval(spec.SaveTo)
	ec.saveScopedVar(spec.Scope, saveKey, out)
	if ec.collectTrace {
		addTraceOutput(trace, spec.Scope+"."+saveKey, out)
	}
	return nil
}

func (ec *execContext) runSetVarStep(spec *SetVarStepSpec, trace *StepTrace) error {
	for _, a := range spec.Assignments {
		name := ec.eval(a.Name)
		if name == "" {
			continue
		}
		val := ec.eval(a.Value)
		ec.saveScopedVar(a.Scope, name, val)
		if ec.collectTrace {
			addTraceOutput(trace, a.Scope+"."+name, val)
		}
	}
	return nil
}

func (ec *execContext) runSetRequestStep(spec *SetRequestStepSpec, mutation *RequestMutation, trace *StepTrace) {
	for k, v := range spec.Headers {
		rk := strings.TrimSpace(ec.eval(k))
		if rk == "" {
			continue
		}
		rv := ec.eval(v)
		if mutation.Headers == nil {
			mutation.Headers = make(map[string]string)
		}
		mutation.Headers[rk] = rv
		if ec.collectTrace {
			addTraceOutput(trace, "header."+rk, rv)
		}
	}
	for k, v := range spec.Query {
		rk := strings.TrimSpace(ec.eval(k))
		if rk == "" {
			continue
		}
		rv := ec.eval(v)
		if mutation.Query == nil {
			mutation.Query = make(map[string]string)
		}
		mutation.Query[rk] = rv
		if ec.collectTrace {
			addTraceOutput(trace, "query."+rk, rv)
		}
	}
	for k, v := range spec.Cookies {
		rk := strings.TrimSpace(ec.eval(k))
		if rk == "" {
			continue
		}
		rv := ec.eval(v)
		if mutation.Cookies == nil {
			mutation.Cookies = make(map[string]string)
		}
		mutation.Cookies[rk] = rv
		if ec.collectTrace {
			addTraceOutput(trace, "cookie."+rk, rv)
		}
	}
	for k, v := range spec.FormFields {
		rk := strings.TrimSpace(ec.eval(k))
		if rk == "" {
			continue
		}
		rv := ec.eval(v)
		if mutation.FormFields == nil {
			mutation.FormFields = make(map[string]string)
		}
		mutation.FormFields[rk] = rv
		if ec.collectTrace {
			addTraceOutput(trace, "form."+rk, rv)
		}
	}
	for k, v := range spec.Placeholders {
		rk := strings.TrimSpace(ec.eval(k))
		if rk == "" {
			continue
		}
		rv := ec.eval(v)
		if mutation.Placeholders == nil {
			mutation.Placeholders = make(map[string]string)
		}
		mutation.Placeholders[rk] = rv
		if ec.collectTrace {
			addTraceOutput(trace, "placeholder."+rk, rv)
		}
	}
}

func (ec *execContext) saveScopedVar(scope, name, value string) {
	if name == "" {
		return
	}
	if scope == ScopeSession {
		ec.runtime.setSessionVar(name, value)
		return
	}
	ec.vars[name] = value
}

func (ec *execContext) evalCondition(cond *StepCondition) bool {
	if cond == nil {
		return true
	}
	switch cond.Op {
	case CondOpEmpty:
		return strings.TrimSpace(ec.evalConditionVar(cond.Var)) == ""
	case CondOpNotEmpty:
		return strings.TrimSpace(ec.evalConditionVar(cond.Var)) != ""
	case CondOpEq:
		return ec.evalConditionVar(cond.Var) == ec.eval(cond.Value)
	case CondOpNeq:
		return ec.evalConditionVar(cond.Var) != ec.eval(cond.Value)
	case CondOpContains:
		return strings.Contains(ec.evalConditionVar(cond.Var), ec.eval(cond.Value))
	case CondOpStatusEq:
		status := ec.currentStatus(cond.Var)
		return status == strings.TrimSpace(ec.eval(cond.Value))
	case CondOpStatusIn:
		status := ec.currentStatus(cond.Var)
		if len(cond.Values) > 0 {
			for _, v := range cond.Values {
				if status == strings.TrimSpace(ec.eval(v)) {
					return true
				}
			}
			return false
		}
		for part := range strings.SplitSeq(ec.eval(cond.Value), ",") {
			if status == strings.TrimSpace(part) {
				return true
			}
		}
		return false
	default:
		return false
	}
}

func (ec *execContext) evalConditionVar(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	if strings.HasPrefix(trimmed, "{{") && strings.HasSuffix(trimmed, "}}") && strings.Count(trimmed, "{{") == 1 {
		return ec.eval(trimmed)
	}
	resolvedKey := ec.eval(trimmed)
	val, _ := ec.lookupPath(resolvedKey)
	return val
}

func (ec *execContext) currentStatus(varExpr string) string {
	if strings.TrimSpace(varExpr) != "" {
		return strings.TrimSpace(ec.evalConditionVar(varExpr))
	}
	if ec.phase == "post_response" && ec.mainResp != nil {
		return strconv.Itoa(ec.mainResp.StatusCode)
	}
	if ec.lastResp != nil {
		return strconv.Itoa(ec.lastResp.StatusCode)
	}
	if ec.mainResp != nil {
		return strconv.Itoa(ec.mainResp.StatusCode)
	}
	return ""
}

func (ec *execContext) eval(tmpl string) string {
	if !strings.Contains(tmpl, "{{") {
		return tmpl
	}
	var out strings.Builder
	out.Grow(len(tmpl))
	for offset := 0; offset < len(tmpl); {
		rel := strings.Index(tmpl[offset:], "{{")
		if rel < 0 {
			out.WriteString(tmpl[offset:])
			break
		}
		start := offset + rel
		out.WriteString(tmpl[offset:start])
		endRel := strings.Index(tmpl[start+2:], "}}")
		if endRel < 0 {
			out.WriteString(tmpl[start:])
			break
		}
		expr := strings.TrimSpace(tmpl[start+2 : start+2+endRel])
		val, _ := ec.lookupPath(expr)
		out.WriteString(val)
		offset = start + 2 + endRel + 2
	}
	return out.String()
}

func (ec *execContext) lookupPath(expr string) (string, bool) {
	switch {
	case strings.HasPrefix(expr, "inputs."):
		k := strings.TrimPrefix(expr, "inputs.")
		v, ok := ec.runtime.inputs[k]
		return v, ok
	case strings.HasPrefix(expr, "vars."):
		k := strings.TrimPrefix(expr, "vars.")
		v, ok := ec.vars[k]
		return v, ok
	case strings.HasPrefix(expr, "session."):
		k := strings.TrimPrefix(expr, "session.")
		return ec.runtime.getSessionVar(k)
	case expr == "body_sha256" || expr == "req.body_sha256":
		return ec.bodySHA256(), true
	case expr == "req.body":
		return string(ec.reqCtx.Body), true
	case expr == "req.method":
		return ec.reqCtx.Method, true
	case expr == "req.url":
		return ec.reqCtx.TargetURL, true
	case expr == "req.path":
		if u := ec.targetURL(); u != nil {
			if u.Path == "" {
				return "/", true
			}
			return u.Path, true
		}
		return "/", true
	case expr == "req.host":
		if u := ec.targetURL(); u != nil {
			return u.Host, true
		}
		return "", false
	case expr == "req.scheme":
		if u := ec.targetURL(); u != nil {
			return u.Scheme, true
		}
		return "", false
	case expr == "req.origin":
		if u := ec.targetURL(); u != nil && u.Scheme != "" && u.Host != "" {
			return u.Scheme + "://" + u.Host, true
		}
		return "", false
	case expr == "now.unix":
		return strconv.FormatInt(ec.runtime.now().Unix(), 10), true
	case expr == "now.unix_ms":
		return strconv.FormatInt(ec.runtime.now().UnixMilli(), 10), true
	case expr == "now.rfc3339":
		return ec.runtime.now().UTC().Format(time.RFC3339), true
	case expr == "rand.hex16":
		return randomHex(8), true
	case expr == "rand.hex32":
		return randomHex(16), true
	case strings.HasPrefix(expr, "cookie."):
		name := strings.TrimPrefix(expr, "cookie.")
		if u := ec.targetURL(); u != nil && ec.runtime.jar != nil {
			return lookupCookieExact(ec.runtime.jar.Cookies(u), name)
		}
		return "", false
	case strings.HasPrefix(expr, "header."):
		name := strings.TrimPrefix(expr, "header.")
		for k, v := range ec.reqCtx.SiteHeaders {
			if strings.EqualFold(k, name) {
				return v, true
			}
		}
		for k, v := range ec.runtime.siteHeaders {
			if strings.EqualFold(k, name) {
				return v, true
			}
		}
		return "", false
	case expr == "last.status":
		if ec.lastResp == nil {
			return "", false
		}
		return strconv.Itoa(ec.lastResp.StatusCode), true
	case expr == "last.body":
		if ec.lastResp == nil {
			return "", false
		}
		return string(ec.lastResp.Body), true
	case strings.HasPrefix(expr, "last.header."):
		if ec.lastResp == nil {
			return "", false
		}
		return lookupHeaderCI(ec.lastResp.Headers, strings.TrimPrefix(expr, "last.header."))
	case strings.HasPrefix(expr, "last.cookie."):
		if ec.lastResp == nil {
			return "", false
		}
		return lookupCookieExact(ec.lastResp.Cookies, strings.TrimPrefix(expr, "last.cookie."))
	case expr == "response.status":
		if ec.mainResp == nil {
			return "", false
		}
		return strconv.Itoa(ec.mainResp.StatusCode), true
	case expr == "response.body":
		if ec.mainResp == nil {
			return "", false
		}
		return string(ec.mainResp.Body), true
	case strings.HasPrefix(expr, "response.header."):
		if ec.mainResp == nil {
			return "", false
		}
		return lookupHeaderCI(ec.mainResp.Headers, strings.TrimPrefix(expr, "response.header."))
	case strings.HasPrefix(expr, "response.cookie."):
		if ec.mainResp == nil {
			return "", false
		}
		return lookupCookieExact(ec.mainResp.Cookies, strings.TrimPrefix(expr, "response.cookie."))
	default:
		if v, ok := ec.vars[expr]; ok {
			return v, true
		}
		if v, ok := ec.runtime.getSessionVar(expr); ok {
			return v, true
		}
		if v, ok := ec.runtime.inputs[expr]; ok {
			return v, true
		}
		return "", false
	}
}

func (ec *execContext) stepTimeout(timeoutMS int) time.Duration {
	if timeoutMS > 0 {
		return time.Duration(timeoutMS) * time.Millisecond
	}
	if ec.runtime.timeout > 0 {
		return ec.runtime.timeout
	}
	return time.Duration(DefaultStepTimeoutMS) * time.Millisecond
}

func (ec *execContext) composeCookieHeader(u *url.URL, explicit string) string {
	var ordered []string
	vals := make(map[string]string)
	if ec.runtime.jar != nil && u != nil {
		for _, c := range ec.runtime.jar.Cookies(u) {
			if c == nil || c.Name == "" {
				continue
			}
			if _, exists := vals[c.Name]; !exists {
				ordered = append(ordered, c.Name)
			}
			vals[c.Name] = c.Value
		}
	}
	if explicit != "" {
		for pair := range strings.SplitSeq(explicit, ";") {
			pair = strings.TrimSpace(pair)
			idx := strings.IndexByte(pair, '=')
			if idx <= 0 {
				continue
			}
			k := strings.TrimSpace(pair[:idx])
			v := strings.TrimSpace(pair[idx+1:])
			if _, exists := vals[k]; !exists {
				ordered = append(ordered, k)
			}
			vals[k] = v
		}
	}
	if len(ordered) == 0 {
		return ""
	}
	parts := make([]string, 0, len(ordered))
	for _, k := range ordered {
		parts = append(parts, k+"="+vals[k])
	}
	return strings.Join(parts, "; ")
}

func resolveStepURL(base *url.URL, rawPath string) (*url.URL, error) {
	if strings.HasPrefix(rawPath, "//") {
		return nil, fmt.Errorf("protocol-relative URL %q is not allowed", rawPath)
	}
	ref, err := url.Parse(rawPath)
	if err != nil {
		return nil, fmt.Errorf("invalid URL %q: %w", rawPath, err)
	}
	var resolved *url.URL
	if ref.IsAbs() {
		resolved = ref
	} else {
		if base == nil {
			return nil, fmt.Errorf("relative path %q requires target endpoint URL", rawPath)
		}
		resolved = base.ResolveReference(ref)
	}
	scheme := strings.ToLower(resolved.Scheme)
	if scheme != "http" && scheme != "https" {
		return nil, fmt.Errorf("unsupported URL scheme %q", resolved.Scheme)
	}
	if strings.TrimSpace(resolved.Host) == "" {
		return nil, fmt.Errorf("resolved URL %q has empty host", resolved.String())
	}
	resolved.Scheme = scheme
	return resolved, nil
}

func sameOrigin(a, b *url.URL) bool {
	if a == nil || b == nil {
		return false
	}
	sa := strings.ToLower(a.Scheme)
	sb := strings.ToLower(b.Scheme)
	if sa != sb {
		return false
	}
	if sa != "http" && sa != "https" {
		return false
	}
	ha, pa := canonicalHostPort(sa, a.Host)
	hb, pb := canonicalHostPort(sb, b.Host)
	return strings.EqualFold(ha, hb) && pa == pb
}

func canonicalHostPort(scheme, hostport string) (string, string) {
	host, port, err := net.SplitHostPort(hostport)
	if err != nil {
		host = strings.Trim(hostport, "[]")
		port = ""
	}
	if port == "" {
		if scheme == "https" {
			port = "443"
		} else {
			port = "80"
		}
	}
	return host, port
}

func isRedirectStatus(code int) bool {
	switch code {
	case http.StatusMovedPermanently, http.StatusFound, http.StatusSeeOther, http.StatusTemporaryRedirect, http.StatusPermanentRedirect:
		return true
	default:
		return false
	}
}

func isHopManagedHeader(name string) bool {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "content-length", "transfer-encoding", "host", "connection":
		return true
	default:
		return false
	}
}

func randomHex(nBytes int) string {
	buf := make([]byte, nBytes)
	_, _ = rand.Read(buf)
	return hex.EncodeToString(buf)
}

func addTraceOutput(trace *StepTrace, key, value string) {
	if trace == nil || key == "" {
		return
	}
	if trace.Outputs == nil {
		trace.Outputs = make(map[string]string)
	}
	trace.Outputs[key] = value
}

func cloneMutation(m RequestMutation) RequestMutation {
	return RequestMutation{
		Headers:      maps.Clone(m.Headers),
		Query:        maps.Clone(m.Query),
		Cookies:      maps.Clone(m.Cookies),
		FormFields:   maps.Clone(m.FormFields),
		Placeholders: maps.Clone(m.Placeholders),
	}
}

func stepNeedsRequestBody(step StepSpec) bool {
	check := func(s string) bool {
		return strings.Contains(s, "{{body_sha256}}") ||
			strings.Contains(s, "{{req.body_sha256}}") ||
			strings.Contains(s, "{{req.body}}")
	}
	checkMap := func(m map[string]string) bool {
		for k, v := range m {
			if check(k) || check(v) {
				return true
			}
		}
		return false
	}
	if step.When != nil {
		if check(step.When.Var) || check(step.When.Value) || slices.ContainsFunc(step.When.Values, check) {
			return true
		}
	}
	if step.HTTPRequest != nil {
		h := step.HTTPRequest
		if check(h.Method) || check(h.Path) || check(h.Body) || check(h.ContentType) || checkMap(h.Headers) || checkMap(h.Query) {
			return true
		}
	}
	if step.Extract != nil {
		e := step.Extract
		if check(e.Name) || check(e.Pattern) || check(e.Selector) || check(e.Attr) || check(e.Path) || check(e.DefaultValue) {
			return true
		}
	}
	if step.Transform != nil {
		t := step.Transform
		if check(t.Input) {
			return true
		}
		for _, op := range t.Ops {
			if check(op.Key) || check(op.Old) || check(op.New) || check(op.Pattern) {
				return true
			}
		}
	}
	if step.SetVar != nil {
		for _, a := range step.SetVar.Assignments {
			if check(a.Name) || check(a.Value) {
				return true
			}
		}
	}
	if step.SetRequest != nil {
		sr := step.SetRequest
		if checkMap(sr.Headers) || checkMap(sr.Query) || checkMap(sr.Cookies) || checkMap(sr.FormFields) || checkMap(sr.Placeholders) {
			return true
		}
	}
	return false
}
