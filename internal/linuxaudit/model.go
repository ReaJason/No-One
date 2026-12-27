package linuxaudit

import (
	"encoding/json"
	"strings"
)

const (
	PluginID         = "linux.priv_audit"
	PluginVer        = "1.0.0"
	DefaultTimeoutMS = 8000
	MaxTimeoutMS     = 25000

	ActionAll          = "all"
	ActionCapabilities = "capabilities"
	ActionMounts       = "mounts"
	ActionSuidSudo     = "suid_sudo"
	ActionK8sRBAC      = "k8s_rbac"
	ActionCloudIMDS    = "cloud_imds"

	RiskCritical = "critical"
	RiskHigh     = "high"
	RiskMedium   = "medium"
	RiskLow      = "low"
	RiskInfo     = "info"
)

type Error struct {
	Code    string `json:"error_code"`
	Message string `json:"error_message"`
}

func (e *Error) Error() string {
	if e.Message != "" {
		return e.Code + ": " + e.Message
	}
	return e.Code
}

func (e *Error) ErrorCode() string {
	if e == nil {
		return ""
	}
	return strings.TrimSpace(e.Code)
}

type AuditRequest struct {
	Action      string   `json:"action,omitempty"`
	Checks      []string `json:"checks,omitempty"`
	TimeoutMS   int      `json:"timeout_ms,omitempty"`
	ProbeK8sAPI *bool    `json:"probe_k8s_api,omitempty"`
	ProbeIMDS   *bool    `json:"probe_imds,omitempty"`
	IMDSURL     string   `json:"imds_url,omitempty"`
	K8sAPIURL   string   `json:"k8s_api_url,omitempty"`
}

type Finding struct {
	ID          string         `json:"id"`
	Category    string         `json:"category"`
	Severity    string         `json:"severity"`
	Title       string         `json:"title"`
	Description string         `json:"description"`
	Evidence    string         `json:"evidence,omitempty"`
	Vector      string         `json:"vector,omitempty"`
	Target      string         `json:"target,omitempty"`
	Details     map[string]any `json:"details,omitempty"`
}

type RawCapabilitiesPayload struct {
	StatusRaw      string `json:"status_raw,omitempty"`
	UID            *int   `json:"uid,omitempty"`
	GID            *int   `json:"gid,omitempty"`
	Groups         string `json:"groups,omitempty"`
	CapInh         string `json:"cap_inh,omitempty"`
	CapPrm         string `json:"cap_prm,omitempty"`
	CapEff         string `json:"cap_eff,omitempty"`
	CapBnd         string `json:"cap_bnd,omitempty"`
	CapAmb         string `json:"cap_amb,omitempty"`
	NoNewPrivs     *int   `json:"no_new_privs,omitempty"`
	Seccomp        *int   `json:"seccomp,omitempty"`
	SeccompFilters *int   `json:"seccomp_filters,omitempty"`
	DockerEnv      bool   `json:"dockerenv,omitempty"`
	ContainerEnv   bool   `json:"containerenv,omitempty"`
	Cgroup1        string `json:"cgroup1,omitempty"`
	CgroupSelf     string `json:"cgroup_self,omitempty"`
	LSMCurrent     string `json:"lsm_current,omitempty"`
}

type RawMountEntry struct {
	MountPoint string `json:"mount_point,omitempty"`
	Root       string `json:"root,omitempty"`
	FSType     string `json:"fs_type,omitempty"`
	Options    string `json:"options,omitempty"`
	Source     string `json:"source,omitempty"`
	Reason     string `json:"reason,omitempty"`
}

type RawSocketCheck struct {
	Path     string `json:"path"`
	Exists   bool   `json:"exists"`
	Readable bool   `json:"readable"`
	Writable bool   `json:"writable"`
	Kind     string `json:"kind,omitempty"`
}

type RawMountsPayload struct {
	MountInfoRaw               string           `json:"mountinfo_raw,omitempty"`
	SensitiveMounts            []RawMountEntry  `json:"sensitive_mounts,omitempty"`
	Sockets                    []RawSocketCheck `json:"sockets,omitempty"`
	DevNodeCount               int              `json:"dev_node_count,omitempty"`
	CgroupReleaseAgentWritable bool             `json:"cgroup_release_agent_writable,omitempty"`
}

type RawSUIDEntry struct {
	Path  string `json:"path"`
	Mode  string `json:"mode,omitempty"`
	SUID  bool   `json:"suid,omitempty"`
	SGID  bool   `json:"sgid,omitempty"`
	Size  int64  `json:"size,omitempty"`
	Owner string `json:"owner,omitempty"`
}

type RawContentFile struct {
	Path    string `json:"path"`
	Content string `json:"content"`
}

type RawSuidSudoPayload struct {
	SUIDFiles    []RawSUIDEntry   `json:"suid_files,omitempty"`
	SGIDFiles    []RawSUIDEntry   `json:"sgid_files,omitempty"`
	SudoersRaw   string           `json:"sudoers_raw,omitempty"`
	SudoersD     []RawContentFile `json:"sudoers_d,omitempty"`
	PasswdShells []string         `json:"passwd_shells,omitempty"`
	PasswdRaw    string           `json:"passwd_raw,omitempty"`
	CrontabRaw   string           `json:"crontab_raw,omitempty"`
	CronD        []RawContentFile `json:"cron_d,omitempty"`
	LdSoPreload  string           `json:"ld_so_preload,omitempty"`
}

type RawK8sAccessCheck struct {
	Resource     string `json:"resource"`
	Subresource  string `json:"subresource,omitempty"`
	Verb         string `json:"verb"`
	Group        string `json:"group,omitempty"`
	Namespace    string `json:"namespace,omitempty"`
	Allowed      bool   `json:"allowed"`
	Reason       string `json:"reason,omitempty"`
	ResponseJSON string `json:"response_json,omitempty"`
}

type RawK8sRBACPayload struct {
	Detected               bool                `json:"detected"`
	APIHost                string              `json:"api_host,omitempty"`
	APIPort                string              `json:"api_port,omitempty"`
	Namespace              string              `json:"namespace,omitempty"`
	Token                  string              `json:"token,omitempty"`
	CACrt                  string              `json:"ca_crt,omitempty"`
	APIReachable           bool                `json:"api_reachable,omitempty"`
	VersionJSON            string              `json:"version_json,omitempty"`
	SelfSubjectRulesReview string              `json:"self_subject_rules_review,omitempty"`
	AccessChecks           []RawK8sAccessCheck `json:"access_checks,omitempty"`
	Error                  string              `json:"error,omitempty"`
}

type RawCloudIMDSPayload struct {
	Probed          bool              `json:"probed"`
	Provider        string            `json:"provider,omitempty"`
	Version         string            `json:"version,omitempty"`
	Reachable       bool              `json:"reachable,omitempty"`
	IMDSv2Token     string            `json:"imdsv2_token,omitempty"`
	InstanceID      string            `json:"instance_id,omitempty"`
	IAMRole         string            `json:"iam_role,omitempty"`
	CredentialsJSON string            `json:"credentials_json,omitempty"`
	AccessKeyID     string            `json:"access_key_id,omitempty"`
	SecretAccessKey string            `json:"secret_access_key,omitempty"`
	SessionToken    string            `json:"session_token,omitempty"`
	Expiration      string            `json:"expiration,omitempty"`
	UserData        string            `json:"user_data,omitempty"`
	MetadataRaw     map[string]string `json:"metadata_raw,omitempty"`
	Error           string            `json:"error,omitempty"`
}

type RawPluginPayload struct {
	Action       string                  `json:"action,omitempty"`
	Checks       []string                `json:"checks,omitempty"`
	ElapsedMS    int64                   `json:"elapsed_ms,omitempty"`
	Warnings     []string                `json:"warnings,omitempty"`
	Capabilities *RawCapabilitiesPayload `json:"capabilities,omitempty"`
	Mounts       *RawMountsPayload       `json:"mounts,omitempty"`
	SuidSudo     *RawSuidSudoPayload     `json:"suid_sudo,omitempty"`
	K8sRBAC      *RawK8sRBACPayload      `json:"k8s_rbac,omitempty"`
	CloudIMDS    json.RawMessage         `json:"cloud_imds,omitempty"`
}

type CapabilitiesAnalysis struct {
	StatusRaw        string   `json:"status_raw,omitempty"`
	UID              *int     `json:"uid,omitempty"`
	EUID             *int     `json:"euid,omitempty"`
	SUID             *int     `json:"suid,omitempty"`
	FSUID            *int     `json:"fsuid,omitempty"`
	GID              *int     `json:"gid,omitempty"`
	EGID             *int     `json:"egid,omitempty"`
	Groups           []int    `json:"groups,omitempty"`
	CapInhHex        string   `json:"cap_inh_hex,omitempty"`
	CapPrmHex        string   `json:"cap_prm_hex,omitempty"`
	CapEffHex        string   `json:"cap_eff_hex,omitempty"`
	CapBndHex        string   `json:"cap_bnd_hex,omitempty"`
	CapAmbHex        string   `json:"cap_amb_hex,omitempty"`
	CapInh           []string `json:"cap_inh,omitempty"`
	CapPrm           []string `json:"cap_prm,omitempty"`
	CapEff           []string `json:"cap_eff,omitempty"`
	CapBnd           []string `json:"cap_bnd,omitempty"`
	CapAmb           []string `json:"cap_amb,omitempty"`
	HighRiskCaps     []string `json:"high_risk_caps,omitempty"`
	NoNewPrivs       *int     `json:"no_new_privs,omitempty"`
	Seccomp          *int     `json:"seccomp,omitempty"`
	SeccompFilters   *int     `json:"seccomp_filters,omitempty"`
	IsContainer      bool     `json:"is_container"`
	ContainerRuntime string   `json:"container_runtime,omitempty"`
	LSMCurrent       string   `json:"lsm_current,omitempty"`
	Cgroup1          string   `json:"cgroup1,omitempty"`
	CgroupSelf       string   `json:"cgroup_self,omitempty"`
}

type MountEntry struct {
	MountID        int    `json:"mount_id,omitempty"`
	ParentID       int    `json:"parent_id,omitempty"`
	MajorMinor     string `json:"major_minor,omitempty"`
	Root           string `json:"root"`
	MountPoint     string `json:"mount_point"`
	MountOptions   string `json:"mount_options,omitempty"`
	OptionalFields string `json:"optional_fields,omitempty"`
	FSType         string `json:"fs_type"`
	MountSource    string `json:"mount_source,omitempty"`
	SuperOptions   string `json:"super_options,omitempty"`
	Writable       bool   `json:"writable"`
	Sensitive      bool   `json:"sensitive"`
	Reason         string `json:"reason,omitempty"`
}

type SocketCheck struct {
	Path     string `json:"path"`
	Exists   bool   `json:"exists"`
	Readable bool   `json:"readable"`
	Writable bool   `json:"writable"`
	Kind     string `json:"kind"`
}

type MountsAnalysis struct {
	MountInfoRaw        string        `json:"mountinfo_raw,omitempty"`
	Entries             []MountEntry  `json:"entries,omitempty"`
	SensitiveMounts     []MountEntry  `json:"sensitive_mounts,omitempty"`
	Sockets             []SocketCheck `json:"sockets,omitempty"`
	DevNodeCount        int           `json:"dev_node_count,omitempty"`
	PrivilegedContainer bool          `json:"privileged_container"`
}

type SUIDBinary struct {
	Path      string `json:"path"`
	ModeOctal string `json:"mode_octal,omitempty"`
	Kind      string `json:"kind"` // suid | sgid
	Size      int64  `json:"size,omitempty"`
	Owner     string `json:"owner,omitempty"`
	GTFOBin   bool   `json:"gtfobin"`
}

type SudoRule struct {
	Source      string   `json:"source"`
	RawLine     string   `json:"raw_line"`
	NoPasswd    bool     `json:"nopasswd"`
	AllCommands bool     `json:"all_commands"`
	EnvKeep     []string `json:"env_keep,omitempty"`
}

type SuidSudoAnalysis struct {
	SUIDFiles      []SUIDBinary     `json:"suid_files,omitempty"`
	SGIDFiles      []SUIDBinary     `json:"sgid_files,omitempty"`
	GTFOBins       []SUIDBinary     `json:"gtfobins,omitempty"`
	SudoersRaw     string           `json:"sudoers_raw,omitempty"`
	SudoersD       []RawContentFile `json:"sudoers_d,omitempty"`
	RiskySudoRules []SudoRule       `json:"risky_sudo_rules,omitempty"`
	PasswdShells   []string         `json:"passwd_shells,omitempty"`
	CrontabRaw     string           `json:"crontab_raw,omitempty"`
	CronD          []RawContentFile `json:"cron_d,omitempty"`
	LdSoPreload    string           `json:"ld_so_preload,omitempty"`
}

type K8sResourceRule struct {
	Verbs           []string `json:"verbs,omitempty"`
	APIGroups       []string `json:"api_groups,omitempty"`
	Resources       []string `json:"resources,omitempty"`
	ResourceNames   []string `json:"resource_names,omitempty"`
	NonResourceURLs []string `json:"non_resource_urls,omitempty"`
	HighRisk        bool     `json:"high_risk"`
	Reason          string   `json:"reason,omitempty"`
}

type K8sRBACAnalysis struct {
	Detected               bool                `json:"detected"`
	APIHost                string              `json:"api_host,omitempty"`
	APIPort                string              `json:"api_port,omitempty"`
	Namespace              string              `json:"namespace,omitempty"`
	Token                  string              `json:"token,omitempty"`
	CACrt                  string              `json:"ca_crt,omitempty"`
	APIReachable           bool                `json:"api_reachable"`
	ClusterVersion         string              `json:"cluster_version,omitempty"`
	Rules                  []K8sResourceRule   `json:"rules,omitempty"`
	AccessChecks           []RawK8sAccessCheck `json:"access_checks,omitempty"`
	HighRiskAllowed        []RawK8sAccessCheck `json:"high_risk_allowed,omitempty"`
	SelfSubjectRulesReview string              `json:"self_subject_rules_review,omitempty"`
	Error                  string              `json:"error,omitempty"`
}

type IMDSAnalysis struct {
	Probed          bool              `json:"probed"`
	Provider        string            `json:"provider"`
	Version         string            `json:"version,omitempty"`
	Reachable       bool              `json:"reachable"`
	IMDSv2Token     string            `json:"imdsv2_token,omitempty"`
	InstanceID      string            `json:"instance_id,omitempty"`
	IAMRole         string            `json:"iam_role,omitempty"`
	AccessKeyID     string            `json:"access_key_id,omitempty"`
	SecretAccessKey string            `json:"secret_access_key,omitempty"`
	SessionToken    string            `json:"session_token,omitempty"`
	Expiration      string            `json:"expiration,omitempty"`
	CredentialsJSON string            `json:"credentials_json,omitempty"`
	UserData        string            `json:"user_data,omitempty"`
	MetadataRaw     map[string]string `json:"metadata_raw,omitempty"`
	Error           string            `json:"error,omitempty"`
}

type AuditSummary struct {
	OverallRisk      string   `json:"overall_risk"`
	RiskScore        int      `json:"risk_score"`
	FindingCount     int      `json:"finding_count"`
	CriticalCount    int      `json:"critical_count"`
	HighCount        int      `json:"high_count"`
	MediumCount      int      `json:"medium_count"`
	LowCount         int      `json:"low_count"`
	InfoCount        int      `json:"info_count"`
	HighRiskCaps     []string `json:"high_risk_caps,omitempty"`
	EscapeVectors    []string `json:"escape_vectors,omitempty"`
	ContainerRuntime string   `json:"container_runtime,omitempty"`
	IsContainer      bool     `json:"is_container"`
	K8sDetected      bool     `json:"k8s_detected"`
	IMDSProviders    []string `json:"imds_providers,omitempty"`
}

type AuditReport struct {
	PluginID     string                `json:"plugin_id"`
	PluginVer    string                `json:"plugin_ver"`
	Action       string                `json:"action"`
	Checks       []string              `json:"checks,omitempty"`
	DurationMS   int64                 `json:"duration_ms"`
	Summary      AuditSummary          `json:"summary"`
	Capabilities *CapabilitiesAnalysis `json:"capabilities,omitempty"`
	Mounts       *MountsAnalysis       `json:"mounts,omitempty"`
	SuidSudo     *SuidSudoAnalysis     `json:"suid_sudo,omitempty"`
	K8sRBAC      *K8sRBACAnalysis      `json:"k8s_rbac,omitempty"`
	CloudIMDS    []IMDSAnalysis        `json:"cloud_imds,omitempty"`
	Findings     []Finding             `json:"findings"`
	RawJSON      string                `json:"raw_json,omitempty"`
	Warnings     []string              `json:"warnings,omitempty"`
}

func validCheckName(raw string) bool {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case ActionCapabilities, ActionMounts, ActionSuidSudo, ActionK8sRBAC, ActionCloudIMDS:
		return true
	default:
		return false
	}
}
