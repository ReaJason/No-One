export const RELAY_PIPELINE_VERSION = 1;

export type RelayConcurrency = 'serial' | 'independent';

export type RelayStepType = 'http_request' | 'extract' | 'transform' | 'set_var' | 'set_request';

export type RelayVarScope = 'vars' | 'session';

export type RelayExtractFrom =
  | 'last.body'
  | 'last.header'
  | 'last.cookie'
  | 'response.body'
  | 'response.header'
  | 'response.cookie'
  | 'cookie_jar'
  | 'var';

export type RelayExtractMode =
  | 'raw'
  | 'regex'
  | 'json_path'
  | 'html_attr'
  | 'html_meta'
  | 'cookie'
  | 'header';

export type RelayConditionOp =
  | 'empty'
  | 'not_empty'
  | 'eq'
  | 'neq'
  | 'contains'
  | 'status_eq'
  | 'status_in';

export type RelayTransformOpName =
  | 'trim'
  | 'lower'
  | 'upper'
  | 'url_decode'
  | 'url_encode'
  | 'html_unescape'
  | 'base64_encode'
  | 'base64_decode'
  | 'base64url_encode'
  | 'base64url_decode'
  | 'hex_encode'
  | 'hex_decode'
  | 'md5_hex'
  | 'sha1_hex'
  | 'sha256_hex'
  | 'hmac_sha256_hex'
  | 'hmac_sha256_base64'
  | 'replace'
  | 'regex_replace'
  | 'slice';

export interface RelayInputFieldSpec {
  key: string;
  label: string;
  description?: string;
  default_value?: string;
  required?: boolean;
  placeholder?: string;
}

export interface RelayRetryPolicySpec {
  on_status?: number[];
  on_body_contains?: string[];
  max_retries?: number;
  backoff_ms?: number;
}

export interface RelayStepCondition {
  var?: string;
  op: RelayConditionOp;
  value?: string;
  values?: string[];
}

export interface RelayTransformOpSpec {
  op: RelayTransformOpName;
  key?: string;
  old?: string;
  new?: string;
  pattern?: string;
  start?: number;
  end?: number;
  has_end?: boolean;
}

export interface RelayVarAssignmentSpec {
  scope?: RelayVarScope;
  name: string;
  value: string;
}

export interface RelayHTTPRequestStepSpec {
  method?: string;
  path: string;
  headers?: Record<string, string>;
  query?: Record<string, string>;
  body?: string;
  content_type?: string;
  expect_status?: number[];
  inherit_site_headers?: boolean;
  timeout_ms?: number;
  max_redirects?: number;
}

export interface RelayExtractStepSpec {
  from: RelayExtractFrom;
  name?: string;
  mode: RelayExtractMode;
  pattern?: string;
  group?: number;
  selector?: string;
  attr?: string;
  path?: string;
  save_to: string;
  scope?: RelayVarScope;
  optional?: boolean;
  default_value?: string;
}

export interface RelayTransformStepSpec {
  input: string;
  ops: RelayTransformOpSpec[];
  save_to: string;
  scope?: RelayVarScope;
}

export interface RelaySetVarStepSpec {
  assignments: RelayVarAssignmentSpec[];
}

export interface RelaySetRequestStepSpec {
  headers?: Record<string, string>;
  query?: Record<string, string>;
  cookies?: Record<string, string>;
  form_fields?: Record<string, string>;
  placeholders?: Record<string, string>;
}

export interface RelayStepSpec {
  id: string;
  name?: string;
  type: RelayStepType;
  when?: RelayStepCondition;
  http_request?: RelayHTTPRequestStepSpec;
  extract?: RelayExtractStepSpec;
  transform?: RelayTransformStepSpec;
  set_var?: RelaySetVarStepSpec;
  set_request?: RelaySetRequestStepSpec;
}

export interface RelayPipelineSpec {
  id: string;
  name: string;
  description?: string;
  version: number;
  is_builtin: boolean;
  spec_hash?: string;
  concurrency: RelayConcurrency;
  inputs?: RelayInputFieldSpec[];
  pre_request?: RelayStepSpec[];
  post_response?: RelayStepSpec[];
  retry_policy?: RelayRetryPolicySpec;
  created_at?: string;
  updated_at?: string;
  site_count?: number;
}

export interface RelayRequestMutation {
  headers?: Record<string, string>;
  query?: Record<string, string>;
  cookies?: Record<string, string>;
  form_fields?: Record<string, string>;
  placeholders?: Record<string, string>;
}

export interface RelayStepTrace {
  phase: string;
  step_id: string;
  step_name?: string;
  step_type: string;
  skipped?: boolean;
  duration_ms: number;
  http_method?: string;
  http_url?: string;
  http_status?: number;
  outputs?: Record<string, string>;
  error?: string;
}

export interface RelayTestRunPayload {
  pipeline?: RelayPipelineSpec;
  pipeline_id?: string;
  endpoint?: string;
  site_id?: string;
  proxy_url?: string;
  proxy_site_id?: string;
  tls_verify?: boolean;
  ca_cert_pem?: string;
  tls_fingerprint?: string;
  tls_ja3?: string;
  custom_headers?: Record<string, string>;
  custom_query_params?: Record<string, string>;
  relay_vars?: Record<string, string>;
  sample_method?: string;
  sample_body?: string;
}

export interface RelayTestRunResult {
  ok: boolean;
  error?: string;
  duration_ms: number;
  steps: RelayStepTrace[];
  mutation: RelayRequestMutation;
  session_vars?: Record<string, string>;
  vars?: Record<string, string>;
}
