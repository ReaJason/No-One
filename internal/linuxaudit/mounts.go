package linuxaudit

import (
	"fmt"
	"path"
	"strconv"
	"strings"
)

func unescapeMountField(s string) string {
	if !strings.ContainsRune(s, '\\') {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+3 < len(s) {
			oct := s[i+1 : i+4]
			if v, err := strconv.ParseUint(oct, 8, 8); err == nil {
				b.WriteByte(byte(v))
				i += 3
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

func mountOptionsHasRW(opts string) bool {
	for tok := range strings.SplitSeq(opts, ",") {
		if strings.TrimSpace(tok) == "rw" {
			return true
		}
	}
	return false
}

// ParseMountInfo parses Linux /proc/<pid>/mountinfo lines according to proc(5).
func ParseMountInfo(raw string) []MountEntry {
	var entries []MountEntry
	for line := range strings.SplitSeq(raw, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		fields := strings.Fields(trimmed)
		sepIdx := -1
		for i, f := range fields {
			if f == "-" {
				sepIdx = i
				break
			}
		}
		if sepIdx < 6 || sepIdx+3 >= len(fields) {
			continue
		}
		mountID, _ := strconv.Atoi(fields[0])
		parentID, _ := strconv.Atoi(fields[1])
		optFields := ""
		if sepIdx > 6 {
			optFields = strings.Join(fields[6:sepIdx], " ")
		}
		mountOpts := fields[5]
		superOpts := strings.Join(fields[sepIdx+3:], " ")
		entry := MountEntry{
			MountID:        mountID,
			ParentID:       parentID,
			MajorMinor:     fields[2],
			Root:           unescapeMountField(fields[3]),
			MountPoint:     unescapeMountField(fields[4]),
			MountOptions:   mountOpts,
			OptionalFields: optFields,
			FSType:         fields[sepIdx+1],
			MountSource:    unescapeMountField(fields[sepIdx+2]),
			SuperOptions:   superOpts,
			Writable:       mountOptionsHasRW(mountOpts),
		}
		evaluateMountSensitivity(&entry)
		entries = append(entries, entry)
	}
	return entries
}

func evaluateMountSensitivity(m *MountEntry) {
	if m == nil {
		return
	}
	mp := path.Clean(m.MountPoint)
	src := m.MountSource
	fs := strings.ToLower(m.FSType)

	switch {
	case strings.Contains(mp, "docker.sock") || strings.Contains(mp, "containerd.sock") ||
		strings.Contains(mp, "crio.sock") || strings.Contains(mp, "podman.sock") ||
		strings.Contains(mp, "cri-dockerd.sock") ||
		strings.Contains(m.Root, "docker.sock") || strings.Contains(m.Root, "containerd.sock"):
		m.Sensitive = true
		m.Reason = "container_runtime_socket_mount"
	case (fs == "cgroup" || fs == "cgroup2" || strings.HasPrefix(mp, "/sys/fs/cgroup")) && m.Writable:
		m.Sensitive = true
		m.Reason = "writable_cgroup_mount"
	case strings.HasPrefix(mp, "/proc/sys") && m.Writable && mp != "/proc/sys/net":
		m.Sensitive = true
		m.Reason = "writable_proc_sys"
	case fs == "debugfs" || fs == "tracefs":
		m.Sensitive = true
		m.Reason = "kernel_" + fs + "_mount"
	case isBlockDeviceSource(src) && mp != "/" && !strings.HasPrefix(mp, "/etc/") && m.Writable:
		m.Sensitive = true
		m.Reason = "writable_host_block_device"
	case (strings.HasPrefix(mp, "/dev/sd") || strings.HasPrefix(mp, "/dev/nvme") || strings.HasPrefix(mp, "/dev/vd") || strings.HasPrefix(mp, "/dev/xvd")) && m.Writable:
		m.Sensitive = true
		m.Reason = "writable_raw_disk_device"
	case mp == "/etc/shadow" || mp == "/etc/sudoers" || strings.HasPrefix(mp, "/host") || strings.HasPrefix(mp, "/var/log/host"):
		m.Sensitive = true
		m.Reason = "sensitive_host_path_mount"
	case m.Root != "" && m.Root != "/" && !isPseudoFS(fs) &&
		(strings.HasPrefix(m.Root, "/var/run") || strings.HasPrefix(m.Root, "/run/") || strings.HasPrefix(m.Root, "/root") || strings.HasPrefix(m.Root, "/etc/kubernetes")):
		m.Sensitive = true
		m.Reason = "host_path_bind_mount"
	}
}

func isBlockDeviceSource(src string) bool {
	return strings.HasPrefix(src, "/dev/sd") ||
		strings.HasPrefix(src, "/dev/nvme") ||
		strings.HasPrefix(src, "/dev/vd") ||
		strings.HasPrefix(src, "/dev/xvd") ||
		strings.HasPrefix(src, "/dev/hd")
}

func isPseudoFS(fs string) bool {
	switch fs {
	case "proc", "sysfs", "tmpfs", "devtmpfs", "devpts", "cgroup", "cgroup2", "mqueue", "hugetlbfs", "overlay":
		return true
	default:
		return false
	}
}

func inferSocketKind(sockPath, rawKind string) string {
	if k := strings.TrimSpace(rawKind); k != "" {
		return k
	}
	lower := strings.ToLower(sockPath)
	switch {
	case strings.Contains(lower, "cri-dockerd"):
		return "cri-dockerd"
	case strings.Contains(lower, "docker"):
		return "docker"
	case strings.Contains(lower, "containerd"):
		return "containerd"
	case strings.Contains(lower, "crio"):
		return "crio"
	case strings.Contains(lower, "podman"):
		return "podman"
	default:
		return "container_socket"
	}
}

func AnalyzeMounts(raw *RawMountsPayload, caps *CapabilitiesAnalysis) (*MountsAnalysis, []Finding) {
	if raw == nil {
		return nil, nil
	}
	res := &MountsAnalysis{
		MountInfoRaw: raw.MountInfoRaw,
		DevNodeCount: raw.DevNodeCount,
	}
	if raw.MountInfoRaw != "" {
		res.Entries = ParseMountInfo(raw.MountInfoRaw)
	}

	seenSensitive := make(map[string]bool)
	for _, entry := range res.Entries {
		if entry.Sensitive {
			key := entry.MountPoint + "|" + entry.Reason
			if !seenSensitive[key] {
				seenSensitive[key] = true
				res.SensitiveMounts = append(res.SensitiveMounts, entry)
			}
		}
	}
	for _, sm := range raw.SensitiveMounts {
		entry := MountEntry{
			Root:         sm.Root,
			MountPoint:   sm.MountPoint,
			MountOptions: sm.Options,
			FSType:       sm.FSType,
			MountSource:  sm.Source,
			Writable:     mountOptionsHasRW(sm.Options),
			Sensitive:    true,
			Reason:       firstNonEmpty(sm.Reason, "plugin_reported_sensitive_mount"),
		}
		if entry.Reason == "plugin_reported_sensitive_mount" {
			evaluateMountSensitivity(&entry)
			if entry.Reason == "" {
				entry.Reason = "plugin_reported_sensitive_mount"
			}
		}
		key := entry.MountPoint + "|" + entry.Reason
		if !seenSensitive[key] {
			seenSensitive[key] = true
			res.SensitiveMounts = append(res.SensitiveMounts, entry)
		}
	}

	var findings []Finding
	for _, sm := range res.SensitiveMounts {
		sev := RiskHigh
		title := fmt.Sprintf("Sensitive mount detected at %s (%s)", sm.MountPoint, sm.Reason)
		desc := fmt.Sprintf("Mount point %s (fs=%s, root=%s, src=%s, rw=%t) matched escape rule %s.",
			sm.MountPoint, sm.FSType, sm.Root, sm.MountSource, sm.Writable, sm.Reason)
		switch sm.Reason {
		case "container_runtime_socket_mount", "writable_raw_disk_device", "writable_proc_sys":
			sev = RiskCritical
		case "writable_cgroup_mount":
			if raw.CgroupReleaseAgentWritable || (caps != nil && hasCap(caps.CapEff, "CAP_SYS_ADMIN")) {
				sev = RiskCritical
			} else {
				sev = RiskMedium
			}
		}
		findings = append(findings, Finding{
			ID:          "mount." + sm.Reason,
			Category:    ActionMounts,
			Severity:    sev,
			Title:       title,
			Description: desc,
			Evidence:    fmt.Sprintf("%s -> %s (%s)", sm.MountSource, sm.MountPoint, sm.MountOptions),
			Vector:      "mount_escape:" + sm.Reason,
			Target:      sm.MountPoint,
		})
	}

	if raw.CgroupReleaseAgentWritable {
		findings = append(findings, Finding{
			ID:          "mount.cgroup_release_agent_writable",
			Category:    ActionMounts,
			Severity:    RiskCritical,
			Title:       "Writable cgroup release_agent detected",
			Description: "Cgroup v1 release_agent escape vector is writable from this container.",
			Vector:      "mount_escape:cgroup_release_agent",
		})
	}

	for _, s := range raw.Sockets {
		kind := inferSocketKind(s.Path, s.Kind)
		sc := SocketCheck{
			Path:     s.Path,
			Exists:   s.Exists,
			Readable: s.Readable,
			Writable: s.Writable,
			Kind:     kind,
		}
		res.Sockets = append(res.Sockets, sc)
		if !sc.Exists {
			continue
		}
		sev := RiskMedium
		title := fmt.Sprintf("Container runtime socket present: %s", sc.Path)
		if sc.Writable {
			sev = RiskCritical
			title = fmt.Sprintf("Writable container runtime socket: %s", sc.Path)
		} else if sc.Readable {
			sev = RiskHigh
			title = fmt.Sprintf("Readable container runtime socket: %s", sc.Path)
		}
		findings = append(findings, Finding{
			ID:          "mount.socket." + kind,
			Category:    ActionMounts,
			Severity:    sev,
			Title:       title,
			Description: fmt.Sprintf("Socket %s (%s) exists (readable=%t, writable=%t), enabling host container control.", sc.Path, kind, sc.Readable, sc.Writable),
			Evidence:    sc.Path,
			Vector:      "container_socket:" + kind,
			Target:      sc.Path,
		})
	}

	isContainer := caps != nil && caps.IsContainer
	hasFullCaps := caps != nil && len(caps.CapEff) >= 35
	if isContainer && (raw.DevNodeCount >= 60 || (hasFullCaps && raw.DevNodeCount >= 30)) {
		res.PrivilegedContainer = true
		findings = append(findings, Finding{
			ID:          "mount.privileged_container",
			Category:    ActionMounts,
			Severity:    RiskCritical,
			Title:       "Privileged container device exposure detected",
			Description: fmt.Sprintf("/dev contains %d device nodes alongside container cgroups, indicating privileged device access.", raw.DevNodeCount),
			Evidence:    fmt.Sprintf("dev_node_count=%d", raw.DevNodeCount),
			Vector:      "privileged_container_devices",
		})
	}

	return res, findings
}

func hasCap(caps []string, want string) bool {
	for _, c := range caps {
		if strings.EqualFold(c, want) {
			return true
		}
	}
	return false
}
