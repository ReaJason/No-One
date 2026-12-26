package tunnel

import (
	"encoding/binary"
	"fmt"
	"net/netip"
	"strconv"
	"strings"
)

const (
	PolicyModeAllowAll  = "allow_all"
	PolicyModeAllowlist = "allowlist"
	PolicyModeDenylist  = "denylist"

	PolicyFlagStrictIPAllowlist   uint8 = 0x01
	PolicyFlagStrictPortAllowlist uint8 = 0x02
	PolicyFlagHasScopedRules      uint8 = 0x04
	PolicyFlagAllowlistMode       uint8 = 0x08
)

type PolicyRule struct {
	Action string `json:"action"` // "allow" | "deny" (optional; defaults from SitePolicy.Mode)
	Type   string `json:"type"`   // "ip" | "cidr" | "domain" | "port"
	Value  string `json:"value"`
	Ports  string `json:"ports,omitempty"` // optional comma-separated ports/ranges bound conjunctively to this target rule
}

type CompiledRule struct {
	Action    string
	HasTarget bool
	V4        *IPv4Prefix
	V6        *IPv6Prefix
	Domain    *DomainRule
	Ports     []PortRange
}

type SitePolicy struct {
	SiteID               string
	PolicyEpoch          uint16
	Mode                 string
	Rules                []PolicyRule
	MaxConcurrentStreams int
	MaxStreamsPerClient  int
}

type IPv4Prefix struct {
	Addr      [4]byte
	PrefixLen uint8
}

type IPv6Prefix struct {
	Addr      [16]byte
	PrefixLen uint8
}

type PortRange struct {
	Start uint16
	End   uint16
}

type DomainRule struct {
	Suffix   string // lowercase without leading "*."
	Wildcard bool
}

// CompiledPolicy is an immutable precompiled policy snapshot with its exact
// NNEP/3.0 binary POLICY_SYNC wire payload.
type CompiledPolicy struct {
	Epoch         uint16
	Mode          string
	Flags         uint8
	AllowV4       []IPv4Prefix
	DenyV4        []IPv4Prefix
	AllowV6       []IPv6Prefix
	DenyV6        []IPv6Prefix
	AllowPorts    []PortRange
	DenyPorts     []PortRange
	AllowDomains  []DomainRule
	DenyDomains   []DomainRule
	ScopedRules   []CompiledRule
	BinaryPayload []byte
}

func DefaultAllowAllPolicy(epoch uint16) *CompiledPolicy {
	cp, _ := CompilePolicy(SitePolicy{
		PolicyEpoch: epoch,
		Mode:        PolicyModeAllowAll,
	})
	return cp
}

func CompilePolicy(p SitePolicy) (*CompiledPolicy, error) {
	mode := strings.ToLower(strings.TrimSpace(p.Mode))
	if mode == "" {
		mode = PolicyModeAllowAll
	}
	switch mode {
	case PolicyModeAllowAll, PolicyModeAllowlist, PolicyModeDenylist:
	default:
		return nil, &Error{Code: CodeInvalidArgument, Message: fmt.Sprintf("unsupported policy_mode %q", p.Mode)}
	}

	cp := &CompiledPolicy{
		Epoch: p.PolicyEpoch,
		Mode:  mode,
	}

	if mode == PolicyModeAllowAll && len(p.Rules) == 0 {
		cp.BinaryPayload = cp.EncodeBinary()
		return cp, nil
	}

	hasUnrestrictedAllowPort := false
	hasPortOnlyAllow := false
	hasTargetAllow := false
	hasRestrictedTargetAllow := false
	hasTargetPortPair := false
	hasDomainRule := false
	for _, rule := range p.Rules {
		action := strings.ToLower(strings.TrimSpace(rule.Action))
		if action == "" {
			if mode == PolicyModeAllowlist {
				action = "allow"
			} else {
				action = "deny"
			}
		}
		if action != "allow" && action != "deny" {
			return nil, &Error{Code: CodeInvalidArgument, Message: fmt.Sprintf("invalid rule action %q", rule.Action)}
		}
		ruleType := strings.ToLower(strings.TrimSpace(rule.Type))
		val := strings.TrimSpace(rule.Value)
		if val == "" {
			return nil, &Error{Code: CodeInvalidArgument, Message: "policy rule value cannot be empty"}
		}

		var scopedPorts []PortRange
		if rawPorts := strings.TrimSpace(rule.Ports); rawPorts != "" && ruleType != "port" {
			parsedPorts, err := parsePortList(rawPorts)
			if err != nil {
				return nil, err
			}
			scopedPorts = parsedPorts
		}

		switch ruleType {
		case "ip", "cidr":
			var pfx netip.Prefix
			if strings.Contains(val, "/") {
				parsed, err := netip.ParsePrefix(val)
				if err != nil {
					return nil, &Error{Code: CodeInvalidArgument, Message: fmt.Sprintf("invalid CIDR %q: %v", val, err), Err: err}
				}
				pfx = parsed.Masked()
			} else {
				addr, err := netip.ParseAddr(val)
				if err != nil {
					return nil, &Error{Code: CodeInvalidArgument, Message: fmt.Sprintf("invalid IP %q: %v", val, err), Err: err}
				}
				if addr.Is4In6() {
					addr = addr.Unmap()
				}
				pfx = netip.PrefixFrom(addr, addr.BitLen())
			}
			addr := pfx.Addr()
			cr := CompiledRule{Action: action, HasTarget: true, Ports: scopedPorts}
			if len(scopedPorts) > 0 {
				hasTargetPortPair = true
			}
			if addr.Is4() {
				entry := IPv4Prefix{Addr: addr.As4(), PrefixLen: uint8(pfx.Bits())}
				cr.V4 = &entry
				if action == "allow" {
					hasTargetAllow = true
					cp.AllowV4 = append(cp.AllowV4, entry)
					if len(scopedPorts) > 0 {
						cp.AllowPorts = append(cp.AllowPorts, scopedPorts...)
						hasRestrictedTargetAllow = true
					} else {
						hasUnrestrictedAllowPort = true
					}
				} else if len(scopedPorts) == 0 {
					cp.DenyV4 = append(cp.DenyV4, entry)
				}
			} else {
				entry := IPv6Prefix{Addr: addr.As16(), PrefixLen: uint8(pfx.Bits())}
				cr.V6 = &entry
				if action == "allow" {
					hasTargetAllow = true
					cp.AllowV6 = append(cp.AllowV6, entry)
					if len(scopedPorts) > 0 {
						cp.AllowPorts = append(cp.AllowPorts, scopedPorts...)
						hasRestrictedTargetAllow = true
					} else {
						hasUnrestrictedAllowPort = true
					}
				} else if len(scopedPorts) == 0 {
					cp.DenyV6 = append(cp.DenyV6, entry)
				}
			}
			cp.ScopedRules = append(cp.ScopedRules, cr)

		case "port":
			parsedPorts, err := parsePortList(val)
			if err != nil {
				return nil, err
			}
			for _, pr := range parsedPorts {
				if action == "allow" {
					cp.AllowPorts = append(cp.AllowPorts, pr)
					hasPortOnlyAllow = true
				} else {
					cp.DenyPorts = append(cp.DenyPorts, pr)
				}
			}
			cp.ScopedRules = append(cp.ScopedRules, CompiledRule{Action: action, HasTarget: false, Ports: parsedPorts})

		case "domain":
			dr, err := parseDomainRule(val)
			if err != nil {
				return nil, err
			}
			hasDomainRule = true
			if len(scopedPorts) > 0 {
				hasTargetPortPair = true
			}
			cr := CompiledRule{Action: action, HasTarget: true, Domain: &dr, Ports: scopedPorts}
			if action == "allow" {
				hasTargetAllow = true
				cp.AllowDomains = append(cp.AllowDomains, dr)
				if len(scopedPorts) > 0 {
					cp.AllowPorts = append(cp.AllowPorts, scopedPorts...)
					hasRestrictedTargetAllow = true
				} else {
					hasUnrestrictedAllowPort = true
				}
			} else if len(scopedPorts) == 0 {
				cp.DenyDomains = append(cp.DenyDomains, dr)
			}
			cp.ScopedRules = append(cp.ScopedRules, cr)

		default:
			return nil, &Error{Code: CodeInvalidArgument, Message: fmt.Sprintf("unsupported policy rule type %q", rule.Type)}
		}
	}

	if mode == PolicyModeAllowlist {
		if len(cp.AllowV4) > 0 || len(cp.AllowV6) > 0 || (!hasTargetAllow && !hasPortOnlyAllow) {
			cp.Flags |= PolicyFlagStrictIPAllowlist
		}
		if len(cp.AllowPorts) > 0 && (hasPortOnlyAllow || !hasUnrestrictedAllowPort) {
			cp.Flags |= PolicyFlagStrictPortAllowlist
		}
	}
	if hasTargetPortPair || hasDomainRule || (hasUnrestrictedAllowPort && hasRestrictedTargetAllow) {
		cp.Flags |= PolicyFlagHasScopedRules
		if mode == PolicyModeAllowlist {
			cp.Flags |= PolicyFlagAllowlistMode
		}
	} else {
		cp.ScopedRules = nil
	}

	cp.BinaryPayload = cp.EncodeBinary()
	return cp, nil
}

func parsePortList(raw string) ([]PortRange, error) {
	parts := strings.Split(raw, ",")
	out := make([]PortRange, 0, len(parts))
	for _, part := range parts {
		tok := strings.TrimSpace(part)
		if tok == "" {
			continue
		}
		pr, err := parsePortRange(tok)
		if err != nil {
			return nil, err
		}
		out = append(out, pr)
	}
	if len(out) == 0 {
		return nil, &Error{Code: CodeInvalidArgument, Message: fmt.Sprintf("invalid port list %q", raw)}
	}
	return out, nil
}

func parsePortRange(raw string) (PortRange, error) {
	if startStr, endStr, ok := strings.Cut(raw, "-"); ok {
		s, err1 := strconv.Atoi(strings.TrimSpace(startStr))
		e, err2 := strconv.Atoi(strings.TrimSpace(endStr))
		if err1 != nil || err2 != nil || s < 1 || e > 65535 || s > e {
			return PortRange{}, &Error{Code: CodeInvalidArgument, Message: fmt.Sprintf("invalid port range %q", raw)}
		}
		return PortRange{Start: uint16(s), End: uint16(e)}, nil
	}
	p, err := strconv.Atoi(raw)
	if err != nil || p < 1 || p > 65535 {
		return PortRange{}, &Error{Code: CodeInvalidArgument, Message: fmt.Sprintf("invalid port %q", raw)}
	}
	return PortRange{Start: uint16(p), End: uint16(p)}, nil
}

func parseDomainRule(raw string) (DomainRule, error) {
	lower := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(raw), "."))
	if lower == "" {
		return DomainRule{}, &Error{Code: CodeInvalidArgument, Message: "empty domain rule"}
	}
	if strings.HasPrefix(lower, "*.") {
		suffix := lower[2:]
		if !isEncodableDomain(suffix) || strings.Contains(suffix, "*") {
			return DomainRule{}, &Error{Code: CodeInvalidArgument, Message: fmt.Sprintf("invalid wildcard domain %q", raw)}
		}
		return DomainRule{Suffix: suffix, Wildcard: true}, nil
	}
	if strings.Contains(lower, "*") || !isEncodableDomain(lower) {
		return DomainRule{}, &Error{Code: CodeInvalidArgument, Message: fmt.Sprintf("invalid domain %q", raw)}
	}
	return DomainRule{Suffix: lower, Wildcard: false}, nil
}

func isEncodableDomain(s string) bool {
	if s == "" || len(s) > 253 {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] <= 0x20 || s[i] >= 0x7f {
			return false
		}
	}
	return true
}

// EncodeBinary serializes the POLICY_SYNC wire payload:
// [2B PolicyEpoch][2B AllowV4Cnt][5B*N][2B DenyV4Cnt][5B*N][2B AllowV6Cnt][17B*N]
// [2B DenyV6Cnt][17B*N][2B AllowPortCnt][4B*N][2B DenyPortCnt][4B*N][1B PolicyFlags].
func (cp *CompiledPolicy) EncodeBinary() []byte {
	size := 2 +
		2 + len(cp.AllowV4)*5 +
		2 + len(cp.DenyV4)*5 +
		2 + len(cp.AllowV6)*17 +
		2 + len(cp.DenyV6)*17 +
		2 + len(cp.AllowPorts)*4 +
		2 + len(cp.DenyPorts)*4 +
		1
	if (cp.Flags & PolicyFlagHasScopedRules) != 0 {
		size += 2
		for i := range cp.ScopedRules {
			size += scopedRuleEncodedSize(&cp.ScopedRules[i])
		}
	}
	buf := make([]byte, size)
	off := 0
	binary.BigEndian.PutUint16(buf[off:off+2], cp.Epoch)
	off += 2

	binary.BigEndian.PutUint16(buf[off:off+2], uint16(len(cp.AllowV4)))
	off += 2
	for _, p := range cp.AllowV4 {
		copy(buf[off:off+4], p.Addr[:])
		buf[off+4] = p.PrefixLen
		off += 5
	}

	binary.BigEndian.PutUint16(buf[off:off+2], uint16(len(cp.DenyV4)))
	off += 2
	for _, p := range cp.DenyV4 {
		copy(buf[off:off+4], p.Addr[:])
		buf[off+4] = p.PrefixLen
		off += 5
	}

	binary.BigEndian.PutUint16(buf[off:off+2], uint16(len(cp.AllowV6)))
	off += 2
	for _, p := range cp.AllowV6 {
		copy(buf[off:off+16], p.Addr[:])
		buf[off+16] = p.PrefixLen
		off += 17
	}

	binary.BigEndian.PutUint16(buf[off:off+2], uint16(len(cp.DenyV6)))
	off += 2
	for _, p := range cp.DenyV6 {
		copy(buf[off:off+16], p.Addr[:])
		buf[off+16] = p.PrefixLen
		off += 17
	}

	binary.BigEndian.PutUint16(buf[off:off+2], uint16(len(cp.AllowPorts)))
	off += 2
	for _, p := range cp.AllowPorts {
		binary.BigEndian.PutUint16(buf[off:off+2], p.Start)
		binary.BigEndian.PutUint16(buf[off+2:off+4], p.End)
		off += 4
	}

	binary.BigEndian.PutUint16(buf[off:off+2], uint16(len(cp.DenyPorts)))
	off += 2
	for _, p := range cp.DenyPorts {
		binary.BigEndian.PutUint16(buf[off:off+2], p.Start)
		binary.BigEndian.PutUint16(buf[off+2:off+4], p.End)
		off += 4
	}

	buf[off] = cp.Flags
	off++
	if (cp.Flags & PolicyFlagHasScopedRules) != 0 {
		binary.BigEndian.PutUint16(buf[off:off+2], uint16(len(cp.ScopedRules)))
		off += 2
		for i := range cp.ScopedRules {
			off = encodeScopedRule(buf, off, &cp.ScopedRules[i])
		}
	}
	return buf
}

func scopedRuleEncodedSize(r *CompiledRule) int {
	size := 1 + 2 + len(r.Ports)*4
	switch {
	case r.V4 != nil:
		size += 5
	case r.V6 != nil:
		size += 17
	case r.Domain != nil:
		size += 1 + len(r.Domain.Suffix)
	}
	return size
}

func encodeScopedRule(buf []byte, off int, r *CompiledRule) int {
	var hdr byte
	if r.Action == "allow" {
		hdr |= 0x01
	}
	switch {
	case r.V4 != nil:
		hdr |= 1 << 1
		buf[off] = hdr
		off++
		copy(buf[off:off+4], r.V4.Addr[:])
		off += 4
		buf[off] = r.V4.PrefixLen
		off++
	case r.V6 != nil:
		hdr |= 2 << 1
		buf[off] = hdr
		off++
		copy(buf[off:off+16], r.V6.Addr[:])
		off += 16
		buf[off] = r.V6.PrefixLen
		off++
	case r.Domain != nil:
		if r.Domain.Wildcard {
			hdr |= 4 << 1
		} else {
			hdr |= 3 << 1
		}
		buf[off] = hdr
		off++
		suffix := r.Domain.Suffix
		buf[off] = byte(len(suffix))
		off++
		copy(buf[off:], suffix)
		off += len(suffix)
	default:
		buf[off] = hdr
		off++
	}
	binary.BigEndian.PutUint16(buf[off:off+2], uint16(len(r.Ports)))
	off += 2
	for _, pr := range r.Ports {
		binary.BigEndian.PutUint16(buf[off:off+2], pr.Start)
		binary.BigEndian.PutUint16(buf[off+2:off+4], pr.End)
		off += 4
	}
	return off
}

func DecodeBinaryPolicy(raw []byte) (*CompiledPolicy, error) {
	if len(raw) < 15 {
		return nil, &Error{Code: CodeProtocolError, Message: "truncated POLICY_SYNC payload"}
	}
	off := 0
	cp := &CompiledPolicy{
		Epoch:         binary.BigEndian.Uint16(raw[off : off+2]),
		BinaryPayload: append([]byte(nil), raw...),
	}
	off += 2

	readV4 := func() ([]IPv4Prefix, error) {
		if off+2 > len(raw) {
			return nil, &Error{Code: CodeProtocolError, Message: "truncated IPv4 policy count"}
		}
		cnt := int(binary.BigEndian.Uint16(raw[off : off+2]))
		off += 2
		if off+cnt*5 > len(raw) {
			return nil, &Error{Code: CodeProtocolError, Message: "truncated IPv4 policy entries"}
		}
		out := make([]IPv4Prefix, cnt)
		for i := range cnt {
			copy(out[i].Addr[:], raw[off:off+4])
			out[i].PrefixLen = raw[off+4]
			off += 5
		}
		return out, nil
	}
	readV6 := func() ([]IPv6Prefix, error) {
		if off+2 > len(raw) {
			return nil, &Error{Code: CodeProtocolError, Message: "truncated IPv6 policy count"}
		}
		cnt := int(binary.BigEndian.Uint16(raw[off : off+2]))
		off += 2
		if off+cnt*17 > len(raw) {
			return nil, &Error{Code: CodeProtocolError, Message: "truncated IPv6 policy entries"}
		}
		out := make([]IPv6Prefix, cnt)
		for i := range cnt {
			copy(out[i].Addr[:], raw[off:off+16])
			out[i].PrefixLen = raw[off+16]
			off += 17
		}
		return out, nil
	}
	readPorts := func() ([]PortRange, error) {
		if off+2 > len(raw) {
			return nil, &Error{Code: CodeProtocolError, Message: "truncated port policy count"}
		}
		cnt := int(binary.BigEndian.Uint16(raw[off : off+2]))
		off += 2
		if off+cnt*4 > len(raw) {
			return nil, &Error{Code: CodeProtocolError, Message: "truncated port policy entries"}
		}
		out := make([]PortRange, cnt)
		for i := range cnt {
			out[i].Start = binary.BigEndian.Uint16(raw[off : off+2])
			out[i].End = binary.BigEndian.Uint16(raw[off+2 : off+4])
			off += 4
		}
		return out, nil
	}

	var err error
	if cp.AllowV4, err = readV4(); err != nil {
		return nil, err
	}
	if cp.DenyV4, err = readV4(); err != nil {
		return nil, err
	}
	if cp.AllowV6, err = readV6(); err != nil {
		return nil, err
	}
	if cp.DenyV6, err = readV6(); err != nil {
		return nil, err
	}
	if cp.AllowPorts, err = readPorts(); err != nil {
		return nil, err
	}
	if cp.DenyPorts, err = readPorts(); err != nil {
		return nil, err
	}
	if off+1 > len(raw) {
		return nil, &Error{Code: CodeProtocolError, Message: "POLICY_SYNC trailing bytes or missing flags"}
	}
	cp.Flags = raw[off]
	off++
	if (cp.Flags & PolicyFlagHasScopedRules) != 0 {
		if off+2 > len(raw) {
			return nil, &Error{Code: CodeProtocolError, Message: "truncated scoped policy rule count"}
		}
		cnt := int(binary.BigEndian.Uint16(raw[off : off+2]))
		off += 2
		cp.ScopedRules = make([]CompiledRule, 0, cnt)
		for range cnt {
			rule, next, err := decodeScopedRule(raw, off)
			if err != nil {
				return nil, err
			}
			cp.ScopedRules = append(cp.ScopedRules, rule)
			off = next
		}
		if (cp.Flags & PolicyFlagAllowlistMode) != 0 {
			cp.Mode = PolicyModeAllowlist
		}
	} else if (cp.Flags & (PolicyFlagStrictIPAllowlist | PolicyFlagStrictPortAllowlist)) != 0 {
		cp.Mode = PolicyModeAllowlist
	}
	if off != len(raw) {
		return nil, &Error{Code: CodeProtocolError, Message: "POLICY_SYNC trailing bytes"}
	}
	return cp, nil
}

func decodeScopedRule(raw []byte, off int) (CompiledRule, int, error) {
	if off+1 > len(raw) {
		return CompiledRule{}, off, &Error{Code: CodeProtocolError, Message: "truncated scoped policy rule header"}
	}
	hdr := raw[off]
	off++
	rule := CompiledRule{Action: "deny"}
	if (hdr & 0x01) != 0 {
		rule.Action = "allow"
	}
	switch (hdr >> 1) & 0x07 {
	case 0:
	case 1:
		if off+5 > len(raw) {
			return CompiledRule{}, off, &Error{Code: CodeProtocolError, Message: "truncated scoped IPv4 rule"}
		}
		pfx := &IPv4Prefix{PrefixLen: raw[off+4]}
		copy(pfx.Addr[:], raw[off:off+4])
		off += 5
		if pfx.PrefixLen > 32 {
			return CompiledRule{}, off, &Error{Code: CodeProtocolError, Message: "invalid scoped IPv4 prefix length"}
		}
		rule.HasTarget = true
		rule.V4 = pfx
	case 2:
		if off+17 > len(raw) {
			return CompiledRule{}, off, &Error{Code: CodeProtocolError, Message: "truncated scoped IPv6 rule"}
		}
		pfx := &IPv6Prefix{PrefixLen: raw[off+16]}
		copy(pfx.Addr[:], raw[off:off+16])
		off += 17
		if pfx.PrefixLen > 128 {
			return CompiledRule{}, off, &Error{Code: CodeProtocolError, Message: "invalid scoped IPv6 prefix length"}
		}
		rule.HasTarget = true
		rule.V6 = pfx
	case 3, 4:
		if off+1 > len(raw) {
			return CompiledRule{}, off, &Error{Code: CodeProtocolError, Message: "truncated scoped domain rule"}
		}
		suffixLen := int(raw[off])
		off++
		if suffixLen < 1 || suffixLen > 253 || off+suffixLen > len(raw) {
			return CompiledRule{}, off, &Error{Code: CodeProtocolError, Message: "invalid scoped domain rule length"}
		}
		suffixBytes := raw[off : off+suffixLen]
		for i := range suffixBytes {
			if suffixBytes[i] <= 0x20 || suffixBytes[i] >= 0x7f {
				return CompiledRule{}, off, &Error{Code: CodeProtocolError, Message: "invalid scoped domain rule bytes"}
			}
		}
		dr := &DomainRule{Suffix: strings.ToLower(string(suffixBytes)), Wildcard: ((hdr >> 1) & 0x07) == 4}
		off += suffixLen
		rule.HasTarget = true
		rule.Domain = dr
	default:
		return CompiledRule{}, off, &Error{Code: CodeProtocolError, Message: "invalid scoped policy target kind"}
	}
	if off+2 > len(raw) {
		return CompiledRule{}, off, &Error{Code: CodeProtocolError, Message: "truncated scoped policy port count"}
	}
	portCnt := int(binary.BigEndian.Uint16(raw[off : off+2]))
	off += 2
	if off+portCnt*4 > len(raw) {
		return CompiledRule{}, off, &Error{Code: CodeProtocolError, Message: "truncated scoped policy port ranges"}
	}
	if portCnt > 0 {
		rule.Ports = make([]PortRange, portCnt)
		for i := range portCnt {
			start := binary.BigEndian.Uint16(raw[off : off+2])
			end := binary.BigEndian.Uint16(raw[off+2 : off+4])
			off += 4
			if start > end {
				return CompiledRule{}, off, &Error{Code: CodeProtocolError, Message: "invalid scoped policy port range"}
			}
			rule.Ports[i] = PortRange{Start: start, End: end}
		}
	}
	return rule, off, nil
}

// CheckHostPort performs control-plane pre-check against port, domain, and (for IP literals) IP/CIDR rules.
func (cp *CompiledPolicy) CheckHostPort(host string, port uint16) error {
	if cp == nil {
		return nil
	}
	if len(cp.ScopedRules) > 0 || (cp.Flags&PolicyFlagHasScopedRules) != 0 {
		return cp.checkScopedHostPort(host, port)
	}
	if err := cp.checkPort(port); err != nil {
		return err
	}
	if addr, err := netip.ParseAddr(host); err == nil {
		return cp.CheckIPPort(addr, port)
	}
	lower := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(host), "."))
	for _, r := range cp.DenyDomains {
		if matchDomain(lower, r) {
			return &Error{Code: CodeDenied, Message: fmt.Sprintf("target domain %q denied by tunnel policy", host)}
		}
	}
	if cp.Mode == PolicyModeAllowlist {
		if len(cp.AllowDomains) == 0 && len(cp.AllowPorts) == 0 {
			return &Error{Code: CodeDenied, Message: fmt.Sprintf("target domain %q not in tunnel policy allowlist", host)}
		}
		if len(cp.AllowDomains) > 0 {
			matched := false
			for _, r := range cp.AllowDomains {
				if matchDomain(lower, r) {
					matched = true
					break
				}
			}
			if !matched {
				return &Error{Code: CodeDenied, Message: fmt.Sprintf("target domain %q not in tunnel policy allowlist", host)}
			}
		}
	}
	return nil
}

func (cp *CompiledPolicy) isAllowlistMode() bool {
	return cp.Mode == PolicyModeAllowlist || (cp.Flags&PolicyFlagAllowlistMode) != 0
}

func normalizePolicyHost(host string) string {
	trimmed := strings.TrimSpace(host)
	if trimmed == "" {
		return ""
	}
	if _, err := netip.ParseAddr(trimmed); err == nil {
		return ""
	}
	if strings.HasPrefix(trimmed, "[") && strings.HasSuffix(trimmed, "]") {
		if _, err := netip.ParseAddr(trimmed[1 : len(trimmed)-1]); err == nil {
			return ""
		}
	}
	trimmed = strings.TrimSuffix(trimmed, ".")
	var b strings.Builder
	b.Grow(len(trimmed))
	for i := 0; i < len(trimmed); i++ {
		c := trimmed[i]
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		b.WriteByte(c)
	}
	return b.String()
}

func (cp *CompiledPolicy) checkScopedHostPort(host string, port uint16) error {
	trimmed := strings.TrimSpace(host)
	addr, addrErr := netip.ParseAddr(trimmed)
	isIP := addrErr == nil
	lower := ""
	if !isIP {
		lower = normalizePolicyHost(trimmed)
	}

	// Deny-first with conjunctive (target AND port) evaluation per rule.
	for _, r := range cp.ScopedRules {
		if r.Action != "deny" {
			continue
		}
		if matchScopedRule(r, isIP, addr, lower, port) {
			return &Error{Code: CodeDenied, Message: fmt.Sprintf("target %s:%d denied by tunnel policy", host, port)}
		}
	}

	if !cp.isAllowlistMode() {
		return nil
	}

	hasTargetAllow := false
	hasPortOnlyAllow := false
	targetAllowMatched := false
	portOnlyAllowMatched := false
	for _, r := range cp.ScopedRules {
		if r.Action != "allow" {
			continue
		}
		if r.HasTarget {
			hasTargetAllow = true
			if matchScopedRule(r, isIP, addr, lower, port) {
				targetAllowMatched = true
			}
		} else {
			hasPortOnlyAllow = true
			if len(r.Ports) == 0 || matchPortRanges(port, r.Ports) {
				portOnlyAllowMatched = true
			}
		}
	}

	if hasTargetAllow {
		if !targetAllowMatched {
			return &Error{Code: CodeDenied, Message: fmt.Sprintf("target %s:%d not in tunnel policy allowlist", host, port)}
		}
		if hasPortOnlyAllow && !portOnlyAllowMatched {
			return &Error{Code: CodeDenied, Message: fmt.Sprintf("target port %d not in tunnel policy allowlist", port)}
		}
		return nil
	}
	if hasPortOnlyAllow {
		if !portOnlyAllowMatched {
			return &Error{Code: CodeDenied, Message: fmt.Sprintf("target port %d not in tunnel policy allowlist", port)}
		}
		return nil
	}
	return &Error{Code: CodeDenied, Message: fmt.Sprintf("target %s:%d not in tunnel policy allowlist", host, port)}
}

func matchScopedRule(r CompiledRule, isIP bool, addr netip.Addr, lowerHost string, port uint16) bool {
	if len(r.Ports) > 0 && !matchPortRanges(port, r.Ports) {
		return false
	}
	if !r.HasTarget {
		return true
	}
	if r.V4 != nil {
		if !isIP {
			return false
		}
		if addr.Is4() || addr.Is4In6() {
			return matchAnyV4(addr.Unmap().As4(), []IPv4Prefix{*r.V4})
		}
		return false
	}
	if r.V6 != nil {
		if !isIP {
			return false
		}
		if addr.Is4() {
			return matchAnyV6(addrToMappedV6(addr), []IPv6Prefix{*r.V6})
		}
		if addr.Is6() {
			return matchAnyV6(addr.As16(), []IPv6Prefix{*r.V6})
		}
		return false
	}
	if r.Domain != nil {
		return lowerHost != "" && matchDomain(lowerHost, *r.Domain)
	}
	return false
}

func addrToMappedV6(addr netip.Addr) [16]byte {
	var out [16]byte
	out[10] = 0xff
	out[11] = 0xff
	v4 := addr.Unmap().As4()
	copy(out[12:16], v4[:])
	return out
}

func matchPortRanges(port uint16, ranges []PortRange) bool {
	for _, r := range ranges {
		if port >= r.Start && port <= r.End {
			return true
		}
	}
	return false
}

// CheckHostIPPort performs endpoint-side deny-first matching combining the target
// hostname (when non-IP) with the resolved IP address and destination port.
// For IPv4-mapped IPv6 addresses (::ffff:0:0/96), BOTH IPv4 and IPv6 tables are checked.
func (cp *CompiledPolicy) CheckHostIPPort(host string, addr netip.Addr, port uint16) error {
	if cp == nil {
		return nil
	}
	lowerHost := normalizePolicyHost(host)
	if len(cp.ScopedRules) > 0 || (cp.Flags&PolicyFlagHasScopedRules) != 0 {
		return cp.checkScopedHostIPPort(host, lowerHost, addr, port)
	}
	for _, r := range cp.DenyPorts {
		if port >= r.Start && port <= r.End {
			return &Error{Code: CodeDenied, Message: fmt.Sprintf("target port %d denied by tunnel policy", port)}
		}
	}

	isMapped := addr.Is4In6()
	checkV4 := addr.Is4() || isMapped
	checkV6 := addr.Is6() || addr.Is4()

	var v4 [4]byte
	var v6 [16]byte
	if checkV4 {
		v4 = addr.Unmap().As4()
	}
	if addr.Is4() {
		v6 = addrToMappedV6(addr)
	} else if addr.Is6() {
		v6 = addr.As16()
	}

	// Deny-first across both IP tables and domain denylist.
	if checkV4 && matchAnyV4(v4, cp.DenyV4) {
		return &Error{Code: CodeDenied, Message: fmt.Sprintf("target IP %s denied by IPv4 policy", addr)}
	}
	if checkV6 && matchAnyV6(v6, cp.DenyV6) {
		return &Error{Code: CodeDenied, Message: fmt.Sprintf("target IP %s denied by IPv6 policy", addr)}
	}
	if lowerHost != "" {
		for _, r := range cp.DenyDomains {
			if matchDomain(lowerHost, r) {
				return &Error{Code: CodeDenied, Message: fmt.Sprintf("target domain %q denied by tunnel policy", host)}
			}
		}
	}

	strictPort := (cp.Flags & PolicyFlagStrictPortAllowlist) != 0
	if strictPort || len(cp.AllowPorts) > 0 {
		if !matchPortRanges(port, cp.AllowPorts) {
			return &Error{Code: CodeDenied, Message: fmt.Sprintf("target port %d not in tunnel policy allowlist", port)}
		}
	}

	strictIP := (cp.Flags & PolicyFlagStrictIPAllowlist) != 0
	hasIPAllow := len(cp.AllowV4) > 0 || len(cp.AllowV6) > 0
	hasDomainAllow := len(cp.AllowDomains) > 0
	if strictIP || hasIPAllow || hasDomainAllow {
		allowed := false
		if checkV4 && matchAnyV4(v4, cp.AllowV4) {
			allowed = true
		}
		if !allowed && checkV6 && matchAnyV6(v6, cp.AllowV6) {
			allowed = true
		}
		if !allowed && lowerHost != "" {
			for _, r := range cp.AllowDomains {
				if matchDomain(lowerHost, r) {
					allowed = true
					break
				}
			}
		}
		if !allowed {
			return &Error{Code: CodeDenied, Message: fmt.Sprintf("target IP %s not in tunnel policy allowlist", addr)}
		}
	}
	return nil
}

// CheckIPPort performs deny-first O(N) bitmask matching for an IP address and port.
// For IPv4-mapped IPv6 addresses (::ffff:0:0/96), BOTH IPv4 and IPv6 tables are checked.
func (cp *CompiledPolicy) CheckIPPort(addr netip.Addr, port uint16) error {
	return cp.CheckHostIPPort("", addr, port)
}

func (cp *CompiledPolicy) checkScopedHostIPPort(rawHost, lowerHost string, addr netip.Addr, port uint16) error {
	hasIP := addr.IsValid()
	targetDesc := addr.String()
	if trimmed := strings.TrimSpace(rawHost); trimmed != "" {
		targetDesc = trimmed
	}
	for _, r := range cp.ScopedRules {
		if r.Action != "deny" {
			continue
		}
		if matchScopedRule(r, hasIP, addr, lowerHost, port) {
			return &Error{Code: CodeDenied, Message: fmt.Sprintf("target %s:%d denied by tunnel policy", targetDesc, port)}
		}
	}

	if !cp.isAllowlistMode() {
		return nil
	}

	hasTargetAllow := false
	hasPortOnlyAllow := false
	targetAllowMatched := false
	portOnlyAllowMatched := false
	for _, r := range cp.ScopedRules {
		if r.Action != "allow" {
			continue
		}
		if r.HasTarget {
			hasTargetAllow = true
			if matchScopedRule(r, hasIP, addr, lowerHost, port) {
				targetAllowMatched = true
			}
			continue
		}
		hasPortOnlyAllow = true
		if len(r.Ports) == 0 || matchPortRanges(port, r.Ports) {
			portOnlyAllowMatched = true
		}
	}

	if hasTargetAllow && !targetAllowMatched {
		return &Error{Code: CodeDenied, Message: fmt.Sprintf("target %s:%d not in tunnel policy allowlist", targetDesc, port)}
	}
	if hasPortOnlyAllow && !portOnlyAllowMatched {
		return &Error{Code: CodeDenied, Message: fmt.Sprintf("target port %d not in tunnel policy allowlist", port)}
	}
	if hasTargetAllow || hasPortOnlyAllow {
		return nil
	}
	return &Error{Code: CodeDenied, Message: fmt.Sprintf("target %s:%d not in tunnel policy allowlist", targetDesc, port)}
}

func (cp *CompiledPolicy) checkPort(port uint16) error {
	for _, r := range cp.DenyPorts {
		if port >= r.Start && port <= r.End {
			return &Error{Code: CodeDenied, Message: fmt.Sprintf("target port %d denied by tunnel policy", port)}
		}
	}
	strictPort := (cp.Flags & PolicyFlagStrictPortAllowlist) != 0
	if strictPort || len(cp.AllowPorts) > 0 {
		for _, r := range cp.AllowPorts {
			if port >= r.Start && port <= r.End {
				return nil
			}
		}
		return &Error{Code: CodeDenied, Message: fmt.Sprintf("target port %d not in tunnel policy allowlist", port)}
	}
	return nil
}

func matchAnyV4(addr [4]byte, list []IPv4Prefix) bool {
	ip := binary.BigEndian.Uint32(addr[:])
	for _, p := range list {
		if p.PrefixLen == 0 {
			return true
		}
		if p.PrefixLen > 32 {
			continue
		}
		mask := ^uint32(0) << (32 - p.PrefixLen)
		netAddr := binary.BigEndian.Uint32(p.Addr[:])
		if (ip & mask) == (netAddr & mask) {
			return true
		}
	}
	return false
}

func matchAnyV6(addr [16]byte, list []IPv6Prefix) bool {
	hi := binary.BigEndian.Uint64(addr[0:8])
	lo := binary.BigEndian.Uint64(addr[8:16])
	for _, p := range list {
		if p.PrefixLen == 0 {
			return true
		}
		if p.PrefixLen > 128 {
			continue
		}
		pHi := binary.BigEndian.Uint64(p.Addr[0:8])
		pLo := binary.BigEndian.Uint64(p.Addr[8:16])
		if p.PrefixLen <= 64 {
			mask := ^uint64(0) << (64 - p.PrefixLen)
			if (hi & mask) == (pHi & mask) {
				return true
			}
			continue
		}
		if hi != pHi {
			continue
		}
		maskLo := ^uint64(0) << (128 - p.PrefixLen)
		if (lo & maskLo) == (pLo & maskLo) {
			return true
		}
	}
	return false
}

func matchDomain(host string, rule DomainRule) bool {
	if !rule.Wildcard {
		return host == rule.Suffix
	}
	return host == rule.Suffix || strings.HasSuffix(host, "."+rule.Suffix)
}
