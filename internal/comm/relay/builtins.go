package relay

func BuiltinPipelines() []PipelineSpec {
	return []PipelineSpec{
		(PipelineSpec{
			ID:          "relay-html-form-token-v1",
			Name:        "HTML Form Token Fetch",
			Description: "Fetches an HTML page before each request, extracts a form input token, and injects it into a request header and/or traffic profile placeholder.",
			Version:     Version,
			IsBuiltin:   true,
			Concurrency: ConcurrencySerial,
			Inputs: []InputFieldSpec{
				{
					Key:          "token_path",
					Label:        "Token Page Path",
					Description:  "Relative path or same-origin URL returning the HTML page with the form input.",
					DefaultValue: "/login",
					Required:     true,
					Placeholder:  "/login",
				},
				{
					Key:          "input_name",
					Label:        "Form Input Name",
					Description:  "Name attribute of the HTML input carrying the anti-CSRF token.",
					DefaultValue: "csrf_token",
					Required:     true,
					Placeholder:  "csrf_token",
				},
				{
					Key:          "target_header",
					Label:        "Target Header",
					Description:  "Optional HTTP header name to receive the extracted token.",
					DefaultValue: "X-CSRF-Token",
					Required:     false,
					Placeholder:  "X-CSRF-Token",
				},
				{
					Key:          "placeholder_key",
					Label:        "Placeholder Key",
					Description:  "Optional {{relay.<key>}} placeholder name to receive the extracted token.",
					DefaultValue: "csrf_token",
					Required:     false,
					Placeholder:  "csrf_token",
				},
			},
			PreRequest: []StepSpec{
				{
					ID:   "fetch_form_page",
					Name: "Fetch HTML Form Page",
					Type: StepHTTPRequest,
					HTTPRequest: &HTTPRequestStepSpec{
						Method: "GET",
						Path:   "{{inputs.token_path}}",
					},
				},
				{
					ID:   "extract_form_token",
					Name: "Extract Form Input Value",
					Type: StepExtract,
					Extract: &ExtractStepSpec{
						From:     ExtractFromLastBody,
						Mode:     ExtractHTMLAttr,
						Selector: "input[name={{inputs.input_name}}]",
						Attr:     "value",
						SaveTo:   "token",
						Scope:    ScopeVars,
					},
				},
				{
					ID:   "inject_header",
					Name: "Inject Token Header",
					Type: StepSetRequest,
					When: &StepCondition{
						Var: "inputs.target_header",
						Op:  CondOpNotEmpty,
					},
					SetRequest: &SetRequestStepSpec{
						Headers: map[string]string{
							"{{inputs.target_header}}": "{{vars.token}}",
						},
					},
				},
				{
					ID:   "inject_placeholder",
					Name: "Inject Token Placeholder",
					Type: StepSetRequest,
					When: &StepCondition{
						Var: "inputs.placeholder_key",
						Op:  CondOpNotEmpty,
					},
					SetRequest: &SetRequestStepSpec{
						Placeholders: map[string]string{
							"{{inputs.placeholder_key}}": "{{vars.token}}",
						},
					},
				},
			},
			RetryPolicy: &RetryPolicySpec{
				OnStatus:   []int{403, 419},
				MaxRetries: 2,
				BackoffMS:  DefaultRetryBackoffMS,
			},
		}).WithHash(),

		(PipelineSpec{
			ID:          "relay-json-token-v1",
			Name:        "JSON API Token Fetch",
			Description: "Calls a JSON token endpoint before each request and injects the extracted token into a header and/or traffic profile placeholder.",
			Version:     Version,
			IsBuiltin:   true,
			Concurrency: ConcurrencySerial,
			Inputs: []InputFieldSpec{
				{
					Key:          "token_path",
					Label:        "Token Endpoint Path",
					Description:  "Relative path or URL returning the JSON token payload.",
					DefaultValue: "/api/csrf",
					Required:     true,
					Placeholder:  "/api/csrf",
				},
				{
					Key:          "http_method",
					Label:        "HTTP Method",
					Description:  "HTTP method used to request the token endpoint.",
					DefaultValue: "GET",
					Required:     true,
					Placeholder:  "GET",
				},
				{
					Key:          "json_path",
					Label:        "JSON Path",
					Description:  "Dot/bracket JSON path to the token field (e.g. data.token).",
					DefaultValue: "token",
					Required:     true,
					Placeholder:  "data.token",
				},
				{
					Key:          "target_header",
					Label:        "Target Header",
					Description:  "Optional HTTP header name to receive the extracted token.",
					DefaultValue: "X-CSRF-Token",
					Required:     false,
					Placeholder:  "X-CSRF-Token",
				},
				{
					Key:          "placeholder_key",
					Label:        "Placeholder Key",
					Description:  "Optional {{relay.<key>}} placeholder name to receive the extracted token.",
					DefaultValue: "token",
					Required:     false,
					Placeholder:  "token",
				},
			},
			PreRequest: []StepSpec{
				{
					ID:   "fetch_json_token",
					Name: "Fetch JSON Token",
					Type: StepHTTPRequest,
					HTTPRequest: &HTTPRequestStepSpec{
						Method: "{{inputs.http_method}}",
						Path:   "{{inputs.token_path}}",
					},
				},
				{
					ID:   "extract_json_token",
					Name: "Extract JSON Token",
					Type: StepExtract,
					Extract: &ExtractStepSpec{
						From:   ExtractFromLastBody,
						Mode:   ExtractJSONPath,
						Path:   "{{inputs.json_path}}",
						SaveTo: "token",
						Scope:  ScopeVars,
					},
				},
				{
					ID:   "inject_header",
					Name: "Inject Token Header",
					Type: StepSetRequest,
					When: &StepCondition{
						Var: "inputs.target_header",
						Op:  CondOpNotEmpty,
					},
					SetRequest: &SetRequestStepSpec{
						Headers: map[string]string{
							"{{inputs.target_header}}": "{{vars.token}}",
						},
					},
				},
				{
					ID:   "inject_placeholder",
					Name: "Inject Token Placeholder",
					Type: StepSetRequest,
					When: &StepCondition{
						Var: "inputs.placeholder_key",
						Op:  CondOpNotEmpty,
					},
					SetRequest: &SetRequestStepSpec{
						Placeholders: map[string]string{
							"{{inputs.placeholder_key}}": "{{vars.token}}",
						},
					},
				},
			},
			RetryPolicy: &RetryPolicySpec{
				OnStatus:   []int{401, 403, 419},
				MaxRetries: 2,
				BackoffMS:  DefaultRetryBackoffMS,
			},
		}).WithHash(),

		(PipelineSpec{
			ID:          "relay-cookie-header-sync-v1",
			Name:        "Cookie-to-Header Sync",
			Description: "Bootstraps a cookie if missing and synchronizes its value from the cookie jar into a request header (Double-Submit Cookie pattern).",
			Version:     Version,
			IsBuiltin:   true,
			Concurrency: ConcurrencyIndependent,
			Inputs: []InputFieldSpec{
				{
					Key:          "bootstrap_path",
					Label:        "Bootstrap Path",
					Description:  "Path requested via GET when the cookie is not yet present in the cookie jar.",
					DefaultValue: "/",
					Required:     true,
					Placeholder:  "/",
				},
				{
					Key:          "cookie_name",
					Label:        "Cookie Name",
					Description:  "Cookie name to read from the cookie jar.",
					DefaultValue: "XSRF-TOKEN",
					Required:     true,
					Placeholder:  "XSRF-TOKEN",
				},
				{
					Key:          "target_header",
					Label:        "Target Header",
					Description:  "Request header name to populate with the cookie value.",
					DefaultValue: "X-XSRF-TOKEN",
					Required:     true,
					Placeholder:  "X-XSRF-TOKEN",
				},
			},
			PreRequest: []StepSpec{
				{
					ID:   "bootstrap_cookie",
					Name: "Bootstrap Cookie",
					Type: StepHTTPRequest,
					When: &StepCondition{
						Var: "cookie.{{inputs.cookie_name}}",
						Op:  CondOpEmpty,
					},
					HTTPRequest: &HTTPRequestStepSpec{
						Method: "GET",
						Path:   "{{inputs.bootstrap_path}}",
					},
				},
				{
					ID:   "extract_cookie",
					Name: "Read Cookie From Jar",
					Type: StepExtract,
					Extract: &ExtractStepSpec{
						From:   ExtractFromCookieJar,
						Name:   "{{inputs.cookie_name}}",
						Mode:   ExtractCookie,
						SaveTo: "cookie_val",
						Scope:  ScopeVars,
					},
				},
				{
					ID:   "sync_header",
					Name: "Sync Cookie To Header",
					Type: StepSetRequest,
					SetRequest: &SetRequestStepSpec{
						Headers: map[string]string{
							"{{inputs.target_header}}": "{{vars.cookie_val}}",
						},
					},
				},
			},
			RetryPolicy: &RetryPolicySpec{
				OnStatus:   []int{403},
				MaxRetries: 1,
				BackoffMS:  DefaultRetryBackoffMS,
			},
		}).WithHash(),

		(PipelineSpec{
			ID:          "relay-rolling-token-v1",
			Name:        "Rolling Response Token",
			Description: "Bootstraps an initial token into session state and rotates it from each response header.",
			Version:     Version,
			IsBuiltin:   true,
			Concurrency: ConcurrencySerial,
			Inputs: []InputFieldSpec{
				{
					Key:          "bootstrap_path",
					Label:        "Bootstrap Path",
					Description:  "Path requested via GET when no rolling token is cached in session state.",
					DefaultValue: "/api/bootstrap",
					Required:     true,
					Placeholder:  "/api/bootstrap",
				},
				{
					Key:          "bootstrap_header",
					Label:        "Bootstrap Response Header",
					Description:  "Response header returned by the bootstrap request containing the initial token.",
					DefaultValue: "X-CSRF-Token",
					Required:     true,
					Placeholder:  "X-CSRF-Token",
				},
				{
					Key:          "response_header",
					Label:        "Rotation Response Header",
					Description:  "Response header carrying the rotated token on subsequent responses.",
					DefaultValue: "X-Next-Token",
					Required:     true,
					Placeholder:  "X-Next-Token",
				},
				{
					Key:          "target_header",
					Label:        "Target Request Header",
					Description:  "Request header carrying the active rolling token.",
					DefaultValue: "X-CSRF-Token",
					Required:     true,
					Placeholder:  "X-CSRF-Token",
				},
			},
			PreRequest: []StepSpec{
				{
					ID:   "bootstrap_fetch",
					Name: "Bootstrap Initial Token",
					Type: StepHTTPRequest,
					When: &StepCondition{
						Var: "session.token",
						Op:  CondOpEmpty,
					},
					HTTPRequest: &HTTPRequestStepSpec{
						Method: "GET",
						Path:   "{{inputs.bootstrap_path}}",
					},
				},
				{
					ID:   "extract_bootstrap_token",
					Name: "Extract Bootstrap Token",
					Type: StepExtract,
					When: &StepCondition{
						Var: "session.token",
						Op:  CondOpEmpty,
					},
					Extract: &ExtractStepSpec{
						From:   ExtractFromLastHeader,
						Name:   "{{inputs.bootstrap_header}}",
						Mode:   ExtractHeader,
						SaveTo: "token",
						Scope:  ScopeSession,
					},
				},
				{
					ID:   "inject_rolling_header",
					Name: "Inject Rolling Token Header",
					Type: StepSetRequest,
					SetRequest: &SetRequestStepSpec{
						Headers: map[string]string{
							"{{inputs.target_header}}": "{{session.token}}",
						},
					},
				},
			},
			PostResponse: []StepSpec{
				{
					ID:   "rotate_token",
					Name: "Rotate Token From Response Header",
					Type: StepExtract,
					Extract: &ExtractStepSpec{
						From:         ExtractFromResponseHeader,
						Name:         "{{inputs.response_header}}",
						Mode:         ExtractHeader,
						SaveTo:       "token",
						Scope:        ScopeSession,
						Optional:     true,
						DefaultValue: "{{session.token}}",
					},
				},
			},
			RetryPolicy: &RetryPolicySpec{
				OnStatus:   []int{403, 419},
				MaxRetries: 2,
				BackoffMS:  DefaultRetryBackoffMS,
			},
		}).WithHash(),

		(PipelineSpec{
			ID:          "relay-hmac-request-sign-v1",
			Name:        "HMAC Request Signing",
			Description: "Computes an HMAC-SHA256 request signature over timestamp, method, path, and final body SHA-256 hash.",
			Version:     Version,
			IsBuiltin:   true,
			Concurrency: ConcurrencyIndependent,
			Inputs: []InputFieldSpec{
				{
					Key:         "secret",
					Label:       "HMAC Secret",
					Description: "Shared secret key used to compute HMAC-SHA256 signatures.",
					Required:    true,
					Placeholder: "signing-secret",
				},
				{
					Key:          "sig_header",
					Label:        "Signature Header",
					Description:  "Request header name carrying the hex HMAC-SHA256 signature.",
					DefaultValue: "X-Signature",
					Required:     true,
					Placeholder:  "X-Signature",
				},
				{
					Key:          "ts_header",
					Label:        "Timestamp Header",
					Description:  "Request header name carrying the Unix timestamp.",
					DefaultValue: "X-Timestamp",
					Required:     true,
					Placeholder:  "X-Timestamp",
				},
			},
			PreRequest: []StepSpec{
				{
					ID:   "set_timestamp",
					Name: "Record Request Timestamp",
					Type: StepSetVar,
					SetVar: &SetVarStepSpec{
						Assignments: []VarAssignmentSpec{
							{
								Scope: ScopeVars,
								Name:  "ts",
								Value: "{{now.unix}}",
							},
						},
					},
				},
				{
					ID:   "compute_hmac",
					Name: "Compute HMAC-SHA256 Signature",
					Type: StepTransform,
					Transform: &TransformStepSpec{
						Input: "{{vars.ts}}\n{{req.method}}\n{{req.path}}\n{{body_sha256}}",
						Ops: []TransformOpSpec{
							{
								Op:  TransformHMACSHA256Hex,
								Key: "{{inputs.secret}}",
							},
						},
						SaveTo: "sig",
						Scope:  ScopeVars,
					},
				},
				{
					ID:   "inject_signature_headers",
					Name: "Inject Signature Headers",
					Type: StepSetRequest,
					SetRequest: &SetRequestStepSpec{
						Headers: map[string]string{
							"{{inputs.ts_header}}":  "{{vars.ts}}",
							"{{inputs.sig_header}}": "{{vars.sig}}",
						},
					},
				},
			},
		}).WithHash(),
	}
}
