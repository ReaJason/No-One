export type LinuxAuditAction =
  | 'all'
  | 'capabilities'
  | 'mounts'
  | 'suid_sudo'
  | 'k8s_rbac'
  | 'cloud_imds';

export interface LinuxAuditRequest {
  action?: LinuxAuditAction;
  checks?: LinuxAuditAction[];
  timeout_ms?: number;
  probe_k8s_api?: boolean;
  probe_imds?: boolean;
  imds_url?: string;
  k8s_api_url?: string;
}

export interface LinuxAuditFinding {
  id: string;
  category: string;
  severity: string;
  title: string;
  description: string;
  evidence?: string;
  vector?: string;
  target?: string;
  details?: Record<string, unknown>;
}

export interface LinuxAuditSummary {
  overall_risk: string;
  risk_score: number;
  finding_count: number;
  critical_count: number;
  high_count: number;
  medium_count: number;
  low_count: number;
  info_count: number;
  high_risk_caps?: string[];
  escape_vectors?: string[];
  container_runtime?: string;
  is_container: boolean;
  k8s_detected: boolean;
  imds_providers?: string[];
}

export interface LinuxAuditCapabilitiesAnalysis {
  status_raw?: string;
  uid?: number;
  euid?: number;
  suid?: number;
  fsuid?: number;
  gid?: number;
  egid?: number;
  groups?: number[];
  cap_inh_hex?: string;
  cap_prm_hex?: string;
  cap_eff_hex?: string;
  cap_bnd_hex?: string;
  cap_amb_hex?: string;
  cap_inh?: string[];
  cap_prm?: string[];
  cap_eff?: string[];
  cap_bnd?: string[];
  cap_amb?: string[];
  high_risk_caps?: string[];
  no_new_privs?: number;
  seccomp?: number;
  seccomp_filters?: number;
  is_container: boolean;
  container_runtime?: string;
  lsm_current?: string;
  cgroup1?: string;
  cgroup_self?: string;
}

export interface LinuxAuditMountEntry {
  mount_id?: number;
  parent_id?: number;
  major_minor?: string;
  root: string;
  mount_point: string;
  mount_options?: string;
  optional_fields?: string;
  fs_type: string;
  mount_source?: string;
  super_options?: string;
  writable: boolean;
  sensitive: boolean;
  reason?: string;
}

export interface LinuxAuditSocketCheck {
  path: string;
  exists: boolean;
  readable: boolean;
  writable: boolean;
  kind: string;
}

export interface LinuxAuditMountsAnalysis {
  mountinfo_raw?: string;
  entries?: LinuxAuditMountEntry[];
  sensitive_mounts?: LinuxAuditMountEntry[];
  sockets?: LinuxAuditSocketCheck[];
  dev_node_count?: number;
  privileged_container: boolean;
}

export interface LinuxAuditSUIDBinary {
  path: string;
  mode_octal?: string;
  kind: string;
  size?: number;
  owner?: string;
  gtfobin: boolean;
}

export interface LinuxAuditSudoRule {
  source: string;
  raw_line: string;
  nopasswd: boolean;
  all_commands: boolean;
  env_keep?: string[];
}

export interface LinuxAuditContentFile {
  path: string;
  content: string;
}

export interface LinuxAuditSuidSudoAnalysis {
  suid_files?: LinuxAuditSUIDBinary[];
  sgid_files?: LinuxAuditSUIDBinary[];
  gtfobins?: LinuxAuditSUIDBinary[];
  sudoers_raw?: string;
  sudoers_d?: LinuxAuditContentFile[];
  risky_sudo_rules?: LinuxAuditSudoRule[];
  passwd_shells?: string[];
  crontab_raw?: string;
  cron_d?: LinuxAuditContentFile[];
  ld_so_preload?: string;
}

export interface LinuxAuditK8sResourceRule {
  verbs?: string[];
  api_groups?: string[];
  resources?: string[];
  resource_names?: string[];
  non_resource_urls?: string[];
  high_risk: boolean;
  reason?: string;
}

export interface LinuxAuditK8sAccessCheck {
  resource: string;
  subresource?: string;
  verb: string;
  group?: string;
  namespace?: string;
  allowed: boolean;
  reason?: string;
  response_json?: string;
}

export interface LinuxAuditK8sRBACAnalysis {
  detected: boolean;
  api_host?: string;
  api_port?: string;
  namespace?: string;
  token?: string;
  ca_crt?: string;
  api_reachable: boolean;
  cluster_version?: string;
  rules?: LinuxAuditK8sResourceRule[];
  access_checks?: LinuxAuditK8sAccessCheck[];
  high_risk_allowed?: LinuxAuditK8sAccessCheck[];
  self_subject_rules_review?: string;
  error?: string;
}

export interface LinuxAuditIMDSAnalysis {
  probed: boolean;
  provider: string;
  version?: string;
  reachable: boolean;
  imdsv2_token?: string;
  instance_id?: string;
  iam_role?: string;
  access_key_id?: string;
  secret_access_key?: string;
  session_token?: string;
  expiration?: string;
  credentials_json?: string;
  user_data?: string;
  metadata_raw?: Record<string, string>;
  error?: string;
}

export interface LinuxAuditReport {
  id?: string;
  site_id?: string;
  created_at?: string;
  plugin_id: string;
  plugin_ver: string;
  action: string;
  checks?: string[];
  duration_ms: number;
  summary: LinuxAuditSummary;
  capabilities?: LinuxAuditCapabilitiesAnalysis;
  mounts?: LinuxAuditMountsAnalysis;
  suid_sudo?: LinuxAuditSuidSudoAnalysis;
  k8s_rbac?: LinuxAuditK8sRBACAnalysis;
  cloud_imds?: LinuxAuditIMDSAnalysis[];
  findings: LinuxAuditFinding[];
  raw_json?: string;
  warnings?: string[];
}

export interface LinuxAuditHistoryEntry {
  id: string;
  site_id: string;
  action: string;
  created_at: string;
  duration_ms: number;
  summary?: LinuxAuditSummary;
  findings?: LinuxAuditFinding[];
  report?: LinuxAuditReport;
  raw_json?: string;
}
