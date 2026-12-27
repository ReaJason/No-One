export type CommandIdentity = 'original' | 'elevated';

export type PrivilegeStatus = 'unsupported' | 'none' | 'elevating' | 'elevated' | 'expired';

export interface PrivilegeChainCandidate {
  chain_id: string;
  technique: string;
  risk_class: string;
  priority: number;
  min_build: number;
  max_build: number;
  supported_builds?: number[];
  runtime_build_discovery?: boolean;
  eligible: boolean;
  reason?: string;
}

export interface PrivilegeChainAttempt {
  chain_id: string;
  technique: string;
  risk_class: string;
  status: string;
  error_code?: string;
  error_message?: string;
  duration_ms: number;
}

export interface PrivilegePreferences {
  command_identity: CommandIdentity;
  selected_chains: string[];
  allow_file_drop: boolean;
  updated_at?: string;
}

export interface PrivilegePreferencesUpdate {
  command_identity?: CommandIdentity;
  selected_chains?: string[];
  allow_file_drop?: boolean;
}

export interface PrivilegeView {
  site_id?: string;
  status: PrivilegeStatus;
  identity?: string;
  scope?: string;
  technique?: string;
  chain_id?: string;
  executor_kind?: string;
  capability_id?: string;
  idle_expires_at?: number;
  boot_instance_id?: string;
  last_error_code?: string;
  last_error_message?: string;
  updated_at?: string;
  windows_build?: number;
  candidates: PrivilegeChainCandidate[];
  preferences?: PrivilegePreferences;
}

export interface PrivilegeElevateRequest {
  allow_file_drop?: boolean;
  chains?: string[];
}

export interface PrivilegeElevateResponse extends PrivilegeView {
  attempts: PrivilegeChainAttempt[];
  error_code?: string;
}

export interface CommandPrivilege {
  requested_identity: CommandIdentity;
  effective_identity: CommandIdentity | '';
  identity_label?: string;
  elevated: boolean;
  scope?: string;
  executor_kind?: string;
}
