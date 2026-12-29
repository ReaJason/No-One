package linuxaudit

import (
	"fmt"
	"math/big"
	"slices"
	"strconv"
	"strings"
)

// Linux capability bit indices from <linux/capability.h> (0..40).
var capabilityNames = []string{
	0:  "CAP_CHOWN",
	1:  "CAP_DAC_OVERRIDE",
	2:  "CAP_DAC_READ_SEARCH",
	3:  "CAP_FOWNER",
	4:  "CAP_FSETID",
	5:  "CAP_KILL",
	6:  "CAP_SETGID",
	7:  "CAP_SETUID",
	8:  "CAP_SETPCAP",
	9:  "CAP_LINUX_IMMUTABLE",
	10: "CAP_NET_BIND_SERVICE",
	11: "CAP_NET_BROADCAST",
	12: "CAP_NET_ADMIN",
	13: "CAP_NET_RAW",
	14: "CAP_IPC_LOCK",
	15: "CAP_IPC_OWNER",
	16: "CAP_SYS_MODULE",
	17: "CAP_SYS_RAWIO",
	18: "CAP_SYS_CHROOT",
	19: "CAP_SYS_PTRACE",
	20: "CAP_SYS_PACCT",
	21: "CAP_SYS_ADMIN",
	22: "CAP_SYS_BOOT",
	23: "CAP_SYS_NICE",
	24: "CAP_SYS_RESOURCE",
	25: "CAP_SYS_TIME",
	26: "CAP_SYS_TTY_CONFIG",
	27: "CAP_MKNOD",
	28: "CAP_LEASE",
	29: "CAP_AUDIT_WRITE",
	30: "CAP_AUDIT_CONTROL",
	31: "CAP_SETFCAP",
	32: "CAP_MAC_OVERRIDE",
	33: "CAP_MAC_ADMIN",
	34: "CAP_SYSLOG",
	35: "CAP_WAKE_ALARM",
	36: "CAP_BLOCK_SUSPEND",
	37: "CAP_AUDIT_READ",
	38: "CAP_PERFMON",
	39: "CAP_BPF",
	40: "CAP_CHECKPOINT_RESTORE",
}

type capRiskSpec struct {
	severity string
	reason   string
}

var highRiskCapSpecs = map[string]capRiskSpec{
	"CAP_SYS_ADMIN":       {severity: RiskCritical, reason: "Allows mount, namespace manipulation, cgroup release_agent, and broad host/container escape primitives"},
	"CAP_SYS_MODULE":      {severity: RiskCritical, reason: "Allows loading arbitrary kernel modules directly into the host kernel"},
	"CAP_SYS_PTRACE":      {severity: RiskCritical, reason: "Allows ptrace attachment and process memory injection across processes (host PID namespace escape)"},
	"CAP_DAC_READ_SEARCH": {severity: RiskCritical, reason: "Bypasses file/directory read permission checks and enables open_by_handle_at container escape"},
	"CAP_SYS_RAWIO":       {severity: RiskCritical, reason: "Permits raw I/O port and /dev/mem or /dev/kmem access"},
	"CAP_BPF":             {severity: RiskCritical, reason: "Allows privileged eBPF program loading and kernel/user memory inspection"},
	"CAP_DAC_OVERRIDE":    {severity: RiskHigh, reason: "Bypasses file read/write/execute DAC permission checks"},
	"CAP_NET_ADMIN":       {severity: RiskHigh, reason: "Allows interface/routing/iptables manipulation and packet sniffing"},
	"CAP_NET_RAW":         {severity: RiskHigh, reason: "Allows raw sockets and ARP/ICMP spoofing"},
	"CAP_SETUID":          {severity: RiskHigh, reason: "Allows arbitrary UID transitions"},
	"CAP_SETGID":          {severity: RiskHigh, reason: "Allows arbitrary GID transitions"},
	"CAP_SYS_CHROOT":      {severity: RiskHigh, reason: "Allows chroot(2) calls which may assist chroot escape"},
	"CAP_PERFMON":         {severity: RiskHigh, reason: "Allows privileged performance monitoring and kernel symbol profiling"},
	"CAP_SETPCAP":         {severity: RiskHigh, reason: "Allows modifying inheritable/ambient capability sets"},
	"CAP_MAC_OVERRIDE":    {severity: RiskHigh, reason: "Overrides Mandatory Access Control (Smack/AppArmor)"},
	"CAP_MAC_ADMIN":       {severity: RiskHigh, reason: "Modifies Mandatory Access Control policies"},
	"CAP_MKNOD":           {severity: RiskHigh, reason: "Allows creating device special files"},
}

func IsHighRiskCapability(capName string) (severity, reason string, ok bool) {
	spec, found := highRiskCapSpecs[strings.ToUpper(strings.TrimSpace(capName))]
	if !found {
		return "", "", false
	}
	return spec.severity, spec.reason, true
}

const maxCapabilityMaskHexDigits = 64

// DecodeCapabilityMask decodes a Linux /proc/<pid>/status Cap* hex bitmask (e.g. "000001ffffffffff")
// into ordered Linux capability names.
func DecodeCapabilityMask(hexStr string) ([]string, error) {
	clean := strings.TrimSpace(hexStr)
	if clean == "" {
		return nil, nil
	}
	if strings.HasPrefix(clean, "0x") || strings.HasPrefix(clean, "0X") {
		clean = clean[2:]
		if clean == "" {
			return nil, fmt.Errorf("linuxaudit: invalid capability hex mask %q", hexStr)
		}
	}
	if len(clean) > maxCapabilityMaskHexDigits {
		return nil, fmt.Errorf("linuxaudit: capability hex mask %q exceeds maximum %d hex digits", hexStr, maxCapabilityMaskHexDigits)
	}
	for i := 0; i < len(clean); i++ {
		c := clean[i]
		isHex := (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')
		if !isHex {
			return nil, fmt.Errorf("linuxaudit: invalid capability hex mask %q", hexStr)
		}
	}
	val, ok := new(big.Int).SetString(clean, 16)
	if !ok {
		return nil, fmt.Errorf("linuxaudit: invalid capability hex mask %q", hexStr)
	}
	if val.Sign() == 0 {
		return []string{}, nil
	}
	bitLen := val.BitLen()
	out := make([]string, 0, bitLen)
	for bit := range bitLen {
		if val.Bit(bit) == 0 {
			continue
		}
		if bit < len(capabilityNames) {
			out = append(out, capabilityNames[bit])
		} else {
			out = append(out, fmt.Sprintf("CAP_UNKNOWN_%d", bit))
		}
	}
	return out, nil
}

type parsedProcStatus struct {
	uid, euid, suid, fsuid *int
	gid, egid              *int
	groups                 []int
	capInh                 string
	capPrm                 string
	capEff                 string
	capBnd                 string
	capAmb                 string
	noNewPrivs             *int
	seccomp                *int
	seccompFilters         *int
}

func parseProcStatusText(raw string) parsedProcStatus {
	var ps parsedProcStatus
	for line := range strings.SplitSeq(raw, "\n") {
		key, val, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		key = strings.TrimSpace(key)
		fields := strings.Fields(strings.TrimSpace(val))
		if len(fields) == 0 {
			continue
		}
		switch key {
		case "Uid":
			if v, err := strconv.Atoi(fields[0]); err == nil {
				ps.uid = &v
			}
			if len(fields) >= 2 {
				if v, err := strconv.Atoi(fields[1]); err == nil {
					ps.euid = &v
				}
			}
			if len(fields) >= 3 {
				if v, err := strconv.Atoi(fields[2]); err == nil {
					ps.suid = &v
				}
			}
			if len(fields) >= 4 {
				if v, err := strconv.Atoi(fields[3]); err == nil {
					ps.fsuid = &v
				}
			}
		case "Gid":
			if v, err := strconv.Atoi(fields[0]); err == nil {
				ps.gid = &v
			}
			if len(fields) >= 2 {
				if v, err := strconv.Atoi(fields[1]); err == nil {
					ps.egid = &v
				}
			}
		case "Groups":
			for _, f := range fields {
				if g, err := strconv.Atoi(f); err == nil {
					ps.groups = append(ps.groups, g)
				}
			}
		case "CapInh":
			ps.capInh = fields[0]
		case "CapPrm":
			ps.capPrm = fields[0]
		case "CapEff":
			ps.capEff = fields[0]
		case "CapBnd":
			ps.capBnd = fields[0]
		case "CapAmb":
			ps.capAmb = fields[0]
		case "NoNewPrivs":
			if v, err := strconv.Atoi(fields[0]); err == nil {
				ps.noNewPrivs = &v
			}
		case "Seccomp":
			if v, err := strconv.Atoi(fields[0]); err == nil {
				ps.seccomp = &v
			}
		case "Seccomp_filters":
			if v, err := strconv.Atoi(fields[0]); err == nil {
				ps.seccompFilters = &v
			}
		}
	}
	return ps
}

func detectContainerFromRaw(raw *RawCapabilitiesPayload) (bool, string) {
	if raw == nil {
		return false, "none"
	}
	combined := strings.ToLower(raw.Cgroup1 + "\n" + raw.CgroupSelf)
	switch {
	case strings.Contains(combined, "kubepods"):
		return true, "kubernetes"
	case strings.Contains(combined, "docker"):
		return true, "docker"
	case strings.Contains(combined, "containerd"):
		return true, "containerd"
	case strings.Contains(combined, "crio"):
		return true, "crio"
	case strings.Contains(combined, "podman") || strings.Contains(combined, "libpod") || raw.ContainerEnv:
		return true, "podman"
	case raw.DockerEnv:
		return true, "docker"
	case strings.Contains(combined, "lxc"):
		return true, "lxc"
	default:
		return false, "none"
	}
}

func AnalyzeCapabilities(raw *RawCapabilitiesPayload) (*CapabilitiesAnalysis, []Finding) {
	if raw == nil {
		return nil, nil
	}
	ps := parseProcStatusText(raw.StatusRaw)
	res := &CapabilitiesAnalysis{
		StatusRaw:      raw.StatusRaw,
		UID:            ps.uid,
		EUID:           ps.euid,
		SUID:           ps.suid,
		FSUID:          ps.fsuid,
		GID:            ps.gid,
		EGID:           ps.egid,
		Groups:         ps.groups,
		CapInhHex:      firstNonEmpty(raw.CapInh, ps.capInh),
		CapPrmHex:      firstNonEmpty(raw.CapPrm, ps.capPrm),
		CapEffHex:      firstNonEmpty(raw.CapEff, ps.capEff),
		CapBndHex:      firstNonEmpty(raw.CapBnd, ps.capBnd),
		CapAmbHex:      firstNonEmpty(raw.CapAmb, ps.capAmb),
		NoNewPrivs:     raw.NoNewPrivs,
		Seccomp:        raw.Seccomp,
		SeccompFilters: raw.SeccompFilters,
		LSMCurrent:     strings.TrimSpace(raw.LSMCurrent),
		Cgroup1:        raw.Cgroup1,
		CgroupSelf:     raw.CgroupSelf,
	}
	if res.UID == nil && raw.UID != nil {
		res.UID = raw.UID
	}
	if res.GID == nil && raw.GID != nil {
		res.GID = raw.GID
	}
	if len(res.Groups) == 0 && strings.TrimSpace(raw.Groups) != "" {
		for f := range strings.FieldsSeq(raw.Groups) {
			if g, err := strconv.Atoi(f); err == nil {
				res.Groups = append(res.Groups, g)
			}
		}
	}
	if res.NoNewPrivs == nil {
		res.NoNewPrivs = ps.noNewPrivs
	}
	if res.Seccomp == nil {
		res.Seccomp = ps.seccomp
	}
	if res.SeccompFilters == nil {
		res.SeccompFilters = ps.seccompFilters
	}

	res.IsContainer, res.ContainerRuntime = detectContainerFromRaw(raw)

	var findings []Finding
	decodeField := func(hexMask string) []string {
		if hexMask == "" {
			return nil
		}
		caps, err := DecodeCapabilityMask(hexMask)
		if err != nil {
			findings = append(findings, Finding{
				ID:          "cap.decode_error",
				Category:    ActionCapabilities,
				Severity:    RiskInfo,
				Title:       "Failed to decode capability hex mask",
				Description: err.Error(),
				Evidence:    hexMask,
			})
			return nil
		}
		return caps
	}

	res.CapInh = decodeField(res.CapInhHex)
	res.CapPrm = decodeField(res.CapPrmHex)
	res.CapEff = decodeField(res.CapEffHex)
	res.CapBnd = decodeField(res.CapBndHex)
	res.CapAmb = decodeField(res.CapAmbHex)

	highRiskSet := make(map[string]struct{})
	seenCapFinding := make(map[string]bool)
	inspectCapSet := func(setName string, caps []string) {
		for _, capName := range caps {
			sev, reason, ok := IsHighRiskCapability(capName)
			if !ok {
				continue
			}
			highRiskSet[capName] = struct{}{}
			if seenCapFinding[capName] {
				continue
			}
			seenCapFinding[capName] = true
			if setName == "CapPrm" && sev == RiskCritical {
				// Permitted-only capability can be activated via capset unless already in CapEff.
				sev = RiskHigh
			}
			findings = append(findings, Finding{
				ID:          "cap." + strings.ToLower(capName),
				Category:    ActionCapabilities,
				Severity:    sev,
				Title:       fmt.Sprintf("Dangerous Linux capability %s (%s)", capName, setName),
				Description: reason,
				Evidence:    fmt.Sprintf("%s=%s", setName, capName),
				Vector:      "linux_capability:" + strings.ToLower(capName),
			})
		}
	}
	inspectCapSet("CapEff", res.CapEff)
	inspectCapSet("CapPrm", res.CapPrm)

	for capName := range highRiskSet {
		res.HighRiskCaps = append(res.HighRiskCaps, capName)
	}
	slices.Sort(res.HighRiskCaps)

	if (res.UID != nil && *res.UID == 0) || (res.EUID != nil && *res.EUID == 0) {
		sev := RiskHigh
		title := "Process running as UID/EUID 0 (root)"
		if res.IsContainer {
			sev = RiskMedium
			title = "Container process running as UID/EUID 0 (root)"
		}
		findings = append(findings, Finding{
			ID:          "cap.root_uid",
			Category:    ActionCapabilities,
			Severity:    sev,
			Title:       title,
			Description: "The target process runs with root UID privileges.",
			Evidence:    fmt.Sprintf("uid=%v euid=%v", ptrIntVal(res.UID), ptrIntVal(res.EUID)),
			Vector:      "root_process",
		})
	}
	if res.IsContainer && len(res.CapEff) >= 35 {
		findings = append(findings, Finding{
			ID:          "cap.full_capability_set",
			Category:    ActionCapabilities,
			Severity:    RiskCritical,
			Title:       "Container has near-full effective capability set",
			Description: fmt.Sprintf("CapEff grants %d capabilities (%s), indicating --privileged or broad capability elevation.", len(res.CapEff), res.CapEffHex),
			Evidence:    "CapEff=" + res.CapEffHex,
			Vector:      "privileged_container_caps",
		})
	}
	if res.IsContainer && res.Seccomp != nil && *res.Seccomp == 0 {
		findings = append(findings, Finding{
			ID:          "cap.seccomp_disabled",
			Category:    ActionCapabilities,
			Severity:    RiskMedium,
			Title:       "Seccomp syscall filtering is disabled in container",
			Description: "Seccomp=0 exposes all kernel syscalls allowed by process capabilities.",
			Evidence:    "Seccomp: 0",
		})
	}
	if res.LSMCurrent == "unconfined" {
		findings = append(findings, Finding{
			ID:          "cap.lsm_unconfined",
			Category:    ActionCapabilities,
			Severity:    RiskLow,
			Title:       "Process is unconfined by AppArmor/SELinux",
			Description: "/proc/self/attr/current reports 'unconfined'.",
			Evidence:    "unconfined",
		})
	}
	return res, findings
}

func ptrIntVal(p *int) string {
	if p == nil {
		return "unknown"
	}
	return strconv.Itoa(*p)
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if trimmed := strings.TrimSpace(v); trimmed != "" {
			return trimmed
		}
	}
	return ""
}
