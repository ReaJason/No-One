export type TrafficCarrierType =
  | 'raw_body'
  | 'template'
  | 'form_field'
  | 'multipart_field'
  | 'header'
  | 'cookie'
  | 'query';

export type TrafficEncoding = 'raw' | 'base64' | 'base64url' | 'hex';

export type TrafficMatchLocation = 'header' | 'query' | 'cookie' | 'content_type' | 'path';

export type TrafficMatchOp = 'exact' | 'prefix' | 'contains' | 'exists';

export interface TrafficMatchRule {
  location: TrafficMatchLocation;
  name: string;
  op: TrafficMatchOp;
  value?: string;
}

export interface TrafficCarrier {
  type: TrafficCarrierType;
  template?: string;
  left_anchor?: string;
  right_anchor?: string;
  field_name?: string;
  file_name?: string;
  part_content_type?: string;
  extra_fields?: Record<string, string>;
}

export interface TrafficRandomSpec {
  enabled: boolean;
  query_params?: number;
  headers?: number;
  cookies?: number;
  name_length?: number;
  value_length?: number;
  alphabet?: string;
}

export interface TrafficRequestSpec {
  method: 'POST' | 'PUT' | 'PATCH' | 'GET';
  content_type?: string;
  match?: TrafficMatchRule[];
  carrier: TrafficCarrier;
  encoding: TrafficEncoding;
  headers?: Record<string, string>;
  query_params?: Record<string, string>;
  cookies?: Record<string, string>;
  random?: TrafficRandomSpec;
  chunk_delay_min_ms?: number;
  chunk_delay_max_ms?: number;
}

export interface TrafficResponseSpec {
  status_code: number;
  content_type: string;
  headers?: Record<string, string>;
  carrier: TrafficCarrier;
  encoding: TrafficEncoding;
  fallback_status?: number;
  fallback_content_type?: string;
  fallback_body?: string;
}

export type TrafficProfileProtocol = 'http' | 'ws' | 'dubbo';

export interface TrafficProfile {
  id: string;
  name: string;
  description?: string;
  protocol?: TrafficProfileProtocol;
  password?: string;
  psk_hex?: string;
  tls_fingerprint?: string;
  tls_ja3?: string;
  builtin: boolean;
  hash: string;
  request: TrafficRequestSpec;
  response: TrafficResponseSpec;
}

export interface TrafficProfilePreview {
  request_text: string;
  response_text: string;
  contract_hash: string;
  max_encoded_request_bytes: number;
  max_encoded_response_bytes: number;
  json_valid: boolean;
}
