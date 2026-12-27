package linuxaudit

import (
	"fmt"
	"path"
	"regexp"
	"strings"
)

var gtfoBins = map[string]bool{
	"aria2c": true, "ash": true, "awk": true, "base32": true, "base64": true,
	"bash": true, "busybox": true, "capsh": true, "cat": true, "chmod": true,
	"chown": true, "chroot": true, "cp": true, "csh": true, "curl": true,
	"cut": true, "dash": true, "date": true, "dd": true, "diff": true,
	"dmsetup": true, "doas": true, "docker": true, "ed": true, "emacs": true,
	"env": true, "expect": true, "file": true, "find": true, "flock": true,
	"fmt": true, "fold": true, "ftp": true, "gawk": true, "gdb": true,
	"gimp": true, "git": true, "grep": true, "gtester": true, "hd": true,
	"head": true, "hexdump": true, "highlight": true, "iconv": true, "install": true,
	"ionice": true, "ip": true, "jq": true, "jrunscript": true, "ksh": true,
	"ld.so": true, "ldconfig": true, "less": true, "logsave": true, "look": true,
	"ltrace": true, "lua": true, "make": true, "mawk": true, "more": true,
	"mount": true, "mv": true, "nano": true, "nawk": true, "nc": true,
	"ncat": true, "nice": true, "nl": true, "nmap": true, "node": true,
	"nohup": true, "od": true, "openssl": true, "openvpn": true, "perl": true,
	"pg": true, "php": true, "pkexec": true, "pr": true, "python": true,
	"python2": true, "python3": true, "readelf": true, "restic": true, "rev": true,
	"rlwrap": true, "rsync": true, "ruby": true, "run-parts": true, "rvim": true,
	"screen": true, "sed": true, "setarch": true, "sh": true, "shuf": true,
	"socat": true, "sort": true, "sqlite3": true, "ss": true, "ssh": true,
	"start-stop-daemon": true, "stdbuf": true, "strace": true, "strings": true,
	"su": true, "sudo": true, "sysctl": true, "systemctl": true, "tac": true,
	"tail": true, "tar": true, "taskset": true, "tclsh": true, "tcpdump": true,
	"tee": true, "tftp": true, "time": true, "timeout": true, "tmux": true,
	"ul": true, "umount": true, "unexpand": true, "uniq": true, "unshare": true,
	"unzip": true, "vi": true, "vim": true, "watch": true, "wget": true,
	"xargs": true, "xxd": true, "xz": true, "zip": true, "zsh": true,
}

var reEnvKeepPreload = regexp.MustCompile(`(?i)env_keep\s*\+?=.*(LD_PRELOAD|LD_LIBRARY_PATH)`)

func isASCIIDigit(b byte) bool {
	return b >= '0' && b <= '9'
}

func hasVersionedSuffix(rest string) bool {
	if rest == "" {
		return true
	}
	if isASCIIDigit(rest[0]) {
		return true
	}
	return len(rest) >= 2 && (rest[0] == '.' || rest[0] == '-') && isASCIIDigit(rest[1])
}

func IsGTFOBin(binaryPath string) bool {
	base := strings.ToLower(path.Base(strings.TrimSpace(binaryPath)))
	if gtfoBins[base] {
		return true
	}
	for _, prefix := range []string{"python", "perl", "ruby", "php", "lua", "node"} {
		rest, ok := strings.CutPrefix(base, prefix)
		if !ok {
			continue
		}
		if hasVersionedSuffix(rest) {
			return true
		}
	}
	return false
}

func stripUnquotedSudoersComment(line string) string {
	var quote byte
	escaped := false
	for i := 0; i < len(line); i++ {
		c := line[i]
		if escaped {
			escaped = false
			continue
		}
		if c == '\\' {
			escaped = true
			continue
		}
		if quote != 0 {
			if c == quote {
				quote = 0
			}
			continue
		}
		if c == '"' || c == '\'' {
			quote = c
			continue
		}
		if c == '#' {
			return strings.TrimSpace(line[:i])
		}
	}
	return strings.TrimSpace(line)
}

func isSudoersAliasLine(upper string) bool {
	for _, prefix := range []string{"USER_ALIAS", "RUNAS_ALIAS", "HOST_ALIAS", "CMND_ALIAS"} {
		rest, ok := strings.CutPrefix(upper, prefix)
		if !ok || rest == "" {
			continue
		}
		if rest[0] == ' ' || rest[0] == '\t' {
			return true
		}
	}
	return false
}

func parsePasswdUsers(raw string) []string {
	var users []string
	for line := range strings.SplitSeq(raw, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		parts := strings.Split(trimmed, ":")
		if len(parts) < 7 {
			continue
		}
		shell := strings.TrimSpace(parts[6])
		if shell == "" || strings.HasSuffix(shell, "/nologin") || strings.HasSuffix(shell, "/false") || shell == "/bin/sync" {
			continue
		}
		users = append(users, fmt.Sprintf("%s (uid=%s, shell=%s)", parts[0], parts[2], shell))
	}
	return users
}

func AnalyzeSuidSudo(raw *RawSuidSudoPayload) (*SuidSudoAnalysis, []Finding) {
	if raw == nil {
		return nil, nil
	}
	res := &SuidSudoAnalysis{
		SudoersRaw:   raw.SudoersRaw,
		SudoersD:     raw.SudoersD,
		PasswdShells: append([]string(nil), raw.PasswdShells...),
		CrontabRaw:   raw.CrontabRaw,
		CronD:        raw.CronD,
		LdSoPreload:  strings.TrimSpace(raw.LdSoPreload),
	}
	if len(res.PasswdShells) == 0 && strings.TrimSpace(raw.PasswdRaw) != "" {
		res.PasswdShells = parsePasswdUsers(raw.PasswdRaw)
	}

	var findings []Finding
	processEntries := func(entries []RawSUIDEntry, defaultKind string) []SUIDBinary {
		out := make([]SUIDBinary, 0, len(entries))
		for _, e := range entries {
			kind := defaultKind
			if e.SGID && !e.SUID {
				kind = "sgid"
			} else if e.SUID {
				kind = "suid"
			}
			gtfo := IsGTFOBin(e.Path)
			bin := SUIDBinary{
				Path:      e.Path,
				ModeOctal: e.Mode,
				Kind:      kind,
				Size:      e.Size,
				Owner:     e.Owner,
				GTFOBin:   gtfo,
			}
			out = append(out, bin)
			if gtfo {
				res.GTFOBins = append(res.GTFOBins, bin)
				sev := RiskHigh
				if kind == "suid" {
					base := strings.ToLower(path.Base(e.Path))
					switch base {
					case "pkexec", "sudo", "su", "docker", "gdb", "nmap", "find", "vim", "bash", "sh", "python", "python3", "perl":
						sev = RiskCritical
					}
				}
				findings = append(findings, Finding{
					ID:          "suid.gtfobin." + strings.ToLower(path.Base(e.Path)),
					Category:    ActionSuidSudo,
					Severity:    sev,
					Title:       fmt.Sprintf("Exploitable %s GTFOBin binary: %s", strings.ToUpper(kind), e.Path),
					Description: fmt.Sprintf("%s binary %s (%s) matches known GTFOBins privilege escalation vector.", strings.ToUpper(kind), e.Path, e.Mode),
					Evidence:    fmt.Sprintf("%s (%s)", e.Path, e.Mode),
					Vector:      kind + "_gtfobin:" + path.Base(e.Path),
					Target:      e.Path,
				})
			}
		}
		return out
	}

	res.SUIDFiles = processEntries(raw.SUIDFiles, "suid")
	res.SGIDFiles = processEntries(raw.SGIDFiles, "sgid")

	inspectSudoers := func(srcPath, content string) {
		for line := range strings.SplitSeq(content, "\n") {
			trimmed := stripUnquotedSudoersComment(line)
			if trimmed == "" {
				continue
			}
			upper := strings.ToUpper(trimmed)
			if isSudoersAliasLine(upper) {
				continue
			}
			noPasswd := strings.Contains(upper, "NOPASSWD") || strings.Contains(upper, "!AUTHENTICATE")
			allCmd := strings.Contains(upper, "(ALL") && strings.Contains(upper, "ALL")
			var envKeep []string
			if reEnvKeepPreload.MatchString(trimmed) {
				if strings.Contains(upper, "LD_PRELOAD") {
					envKeep = append(envKeep, "LD_PRELOAD")
				}
				if strings.Contains(upper, "LD_LIBRARY_PATH") {
					envKeep = append(envKeep, "LD_LIBRARY_PATH")
				}
			}
			if noPasswd || (allCmd && !strings.HasPrefix(upper, "ROOT ") && !strings.HasPrefix(upper, "ROOT\t") && !strings.HasPrefix(upper, "%ADMIN") && !strings.HasPrefix(upper, "%SUDO") && !strings.HasPrefix(upper, "%WHEEL")) || len(envKeep) > 0 {
				rule := SudoRule{
					Source:      srcPath,
					RawLine:     trimmed,
					NoPasswd:    noPasswd,
					AllCommands: allCmd,
					EnvKeep:     envKeep,
				}
				res.RiskySudoRules = append(res.RiskySudoRules, rule)
				sev := RiskMedium
				if noPasswd && allCmd {
					sev = RiskCritical
				} else if noPasswd || len(envKeep) > 0 {
					sev = RiskHigh
				}
				findings = append(findings, Finding{
					ID:          "sudo.rule",
					Category:    ActionSuidSudo,
					Severity:    sev,
					Title:       "Risky sudoers rule in " + srcPath,
					Description: "Sudoers configuration grants passwordless or dangerous environment-preserving execution.",
					Evidence:    trimmed,
					Vector:      "sudoers_rule",
					Target:      srcPath,
				})
			}
		}
	}

	if strings.TrimSpace(raw.SudoersRaw) != "" {
		inspectSudoers("/etc/sudoers", raw.SudoersRaw)
	}
	for _, f := range raw.SudoersD {
		if strings.TrimSpace(f.Content) != "" {
			inspectSudoers(f.Path, f.Content)
		}
	}

	if res.LdSoPreload != "" {
		findings = append(findings, Finding{
			ID:          "suid.ld_so_preload",
			Category:    ActionSuidSudo,
			Severity:    RiskHigh,
			Title:       "Non-empty /etc/ld.so.preload detected",
			Description: "/etc/ld.so.preload enforces preloaded shared libraries across dynamic binaries.",
			Evidence:    res.LdSoPreload,
			Vector:      "ld_so_preload",
			Target:      "/etc/ld.so.preload",
		})
	}

	return res, findings
}
