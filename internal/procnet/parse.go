package procnet

import (
	"bytes"
	"compress/gzip"
	"encoding/csv"
	"encoding/hex"
	"fmt"
	"io"
	"net"
	"path"
	"strconv"
	"strings"
)

const maxDecompressedBytes = 4 * 1024 * 1024

func decodePayloadBytes(raw []byte, compressed bool) (string, error) {
	if len(raw) == 0 {
		return "", nil
	}
	if !compressed {
		return string(raw), nil
	}
	zr, err := gzip.NewReader(bytes.NewReader(raw))
	if err != nil {
		return "", fmt.Errorf("decompress procnet payload: %w", err)
	}
	defer func() { _ = zr.Close() }()
	limited := io.LimitReader(zr, maxDecompressedBytes+1)
	out, err := io.ReadAll(limited)
	if err != nil {
		return "", fmt.Errorf("read decompressed procnet payload: %w", err)
	}
	if len(out) > maxDecompressedBytes {
		return "", fmt.Errorf("decompressed procnet payload exceeds %d bytes", maxDecompressedBytes)
	}
	return string(out), nil
}

func parseUIDMap(raw string) map[string]string {
	out := make(map[string]string)
	for line := range strings.SplitSeq(raw, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		uid, user, ok := strings.Cut(line, "\t")
		if ok && uid != "" && user != "" {
			out[uid] = user
		}
	}
	return out
}

func IsValidProcessFormat(format string) bool {
	switch format {
	case "lp", "wt", "wm", "wp", "ps":
		return true
	default:
		return false
	}
}

func ParseProcesses(format, raw, uidRaw string) []ProcessEntry {
	switch format {
	case "lp":
		return parseLinuxProcTSV(raw, parseUIDMap(uidRaw))
	case "wt":
		return parseWindowsTasklistCSV(raw)
	case "wm":
		return parseWindowsWMITSV(raw)
	case "wp":
		return parseWindowsProcTSV(raw)
	case "ps":
		return parseUnixPS(raw)
	default:
		return nil
	}
}

func parseLinuxProcTSV(raw string, uidMap map[string]string) []ProcessEntry {
	var out []ProcessEntry
	for line := range strings.SplitSeq(raw, "\n") {
		if line == "" {
			continue
		}
		cols := strings.Split(line, "\t")
		if len(cols) < 5 {
			continue
		}
		pid, err := strconv.Atoi(strings.TrimSpace(cols[0]))
		if err != nil || pid <= 0 {
			continue
		}
		ppid, _ := strconv.Atoi(strings.TrimSpace(cols[1]))
		uid := strings.TrimSpace(cols[2])
		user := uid
		if mapped, ok := uidMap[uid]; ok {
			user = mapped
		}
		state := strings.TrimSpace(cols[3])
		name := strings.TrimSpace(cols[4])
		cmd := ""
		if len(cols) >= 6 {
			cmd = strings.TrimSpace(cols[5])
		}
		if name == "" && cmd != "" {
			name = basenameFromCmd(cmd)
		}
		out = append(out, ProcessEntry{
			PID:     pid,
			PPID:    ppid,
			Name:    name,
			User:    user,
			State:   state,
			Command: cmd,
		})
	}
	return out
}

func parseWindowsTasklistCSV(raw string) []ProcessEntry {
	reader := csv.NewReader(strings.NewReader(raw))
	reader.FieldsPerRecord = -1
	reader.LazyQuotes = true
	var out []ProcessEntry
	for {
		rec, err := reader.Read()
		if err != nil {
			break
		}
		if len(rec) < 2 {
			continue
		}
		pid, err := strconv.Atoi(strings.TrimSpace(rec[1]))
		if err != nil || pid < 0 {
			continue
		}
		name := strings.TrimSpace(rec[0])
		out = append(out, ProcessEntry{
			PID:  pid,
			Name: name,
		})
	}
	return out
}

func parseWindowsWMITSV(raw string) []ProcessEntry {
	var out []ProcessEntry
	for line := range strings.SplitSeq(raw, "\n") {
		if line == "" {
			continue
		}
		cols := strings.Split(line, "\t")
		if len(cols) < 3 {
			continue
		}
		pid, err := strconv.Atoi(strings.TrimSpace(cols[0]))
		if err != nil || pid < 0 {
			continue
		}
		ppid, _ := strconv.Atoi(strings.TrimSpace(cols[1]))
		name := strings.TrimSpace(cols[2])
		cmd := ""
		if len(cols) >= 4 {
			cmd = strings.TrimSpace(cols[3])
		}
		out = append(out, ProcessEntry{
			PID:     pid,
			PPID:    ppid,
			Name:    name,
			Command: cmd,
		})
	}
	return out
}

func parseWindowsProcTSV(raw string) []ProcessEntry {
	var out []ProcessEntry
	for line := range strings.SplitSeq(raw, "\n") {
		if line == "" {
			continue
		}
		cols := strings.Split(line, "\t")
		if len(cols) < 4 {
			continue
		}
		pid, err := strconv.Atoi(strings.TrimSpace(cols[0]))
		if err != nil || pid < 0 {
			continue
		}
		ppid, _ := strconv.Atoi(strings.TrimSpace(cols[1]))
		user := strings.TrimSpace(cols[2])
		name := strings.TrimSpace(cols[3])
		cmd := ""
		if len(cols) >= 5 {
			cmd = strings.TrimSpace(cols[4])
		}
		out = append(out, ProcessEntry{
			PID:     pid,
			PPID:    ppid,
			Name:    name,
			User:    user,
			Command: cmd,
		})
	}
	return out
}

func parseUnixPS(raw string) []ProcessEntry {
	var out []ProcessEntry
	for line := range strings.SplitSeq(raw, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		fields := splitNWhitespace(trimmed, 4)
		if len(fields) < 4 {
			continue
		}
		pid, err := strconv.Atoi(fields[0])
		if err != nil || pid <= 0 {
			continue
		}
		ppid, _ := strconv.Atoi(fields[1])
		user := fields[2]
		cmd := strings.TrimSpace(fields[3])
		out = append(out, ProcessEntry{
			PID:     pid,
			PPID:    ppid,
			Name:    basenameFromCmd(cmd),
			User:    user,
			Command: cmd,
		})
	}
	return out
}

func IsValidPortFormat(format string) bool {
	switch format {
	case "ln", "wn", "lf":
		return true
	default:
		return false
	}
}

func ParsePorts(format, raw string) []PortEntry {
	switch format {
	case "ln":
		return parseLinuxProcNetTSV(raw)
	case "wn":
		return parseWindowsNetstat(raw)
	case "lf":
		return parseUnixLsofF(raw)
	default:
		return nil
	}
}

func parseLinuxProcNetTSV(raw string) []PortEntry {
	var out []PortEntry
	for line := range strings.SplitSeq(raw, "\n") {
		if line == "" {
			continue
		}
		cols := strings.Split(line, "\t")
		if len(cols) < 5 {
			continue
		}
		protoTag := strings.TrimSpace(cols[0])
		proto := normalizeLinuxProto(protoTag)
		if proto == "" {
			continue
		}
		isV6 := proto == "tcp6" || proto == "udp6"
		isUDP := proto == "udp" || proto == "udp6"

		localAddr, localPort, ok := decodeProcHexEndpoint(cols[1], isV6)
		if !ok {
			continue
		}
		remoteAddr, remotePort, _ := decodeProcHexEndpoint(cols[2], isV6)
		state := mapLinuxSocketState(strings.TrimSpace(cols[3]), isUDP)
		pid, _ := strconv.Atoi(strings.TrimSpace(cols[4]))
		if pid < 0 {
			pid = 0
		}
		if remotePort == 0 && (remoteAddr == "0.0.0.0" || remoteAddr == "::") {
			remoteAddr = ""
		}
		out = append(out, PortEntry{
			Protocol:   proto,
			LocalAddr:  localAddr,
			LocalPort:  localPort,
			RemoteAddr: remoteAddr,
			RemotePort: remotePort,
			State:      state,
			PID:        pid,
		})
	}
	return out
}

func parseWindowsNetstat(raw string) []PortEntry {
	var out []PortEntry
	for line := range strings.SplitSeq(raw, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		cols := strings.Fields(trimmed)
		if len(cols) < 4 {
			continue
		}
		pUpper := strings.ToUpper(cols[0])
		if pUpper != "TCP" && pUpper != "UDP" {
			continue
		}
		localAddr, localPort, localV6 := splitHostPortLoose(cols[1])
		remoteAddr, remotePort, _ := splitHostPortLoose(cols[2])
		proto := strings.ToLower(pUpper)
		if localV6 {
			proto += "6"
		}
		state := "UNCONN"
		var pidStr string
		if pUpper == "TCP" && len(cols) >= 5 {
			state = normalizeState(cols[3])
			pidStr = cols[4]
		} else {
			pidStr = cols[len(cols)-1]
		}
		pid, _ := strconv.Atoi(pidStr)
		if pid < 0 {
			pid = 0
		}
		if remoteAddr == "*" || (remotePort == 0 && (remoteAddr == "0.0.0.0" || remoteAddr == "::")) {
			remoteAddr = ""
			remotePort = 0
		}
		out = append(out, PortEntry{
			Protocol:   proto,
			LocalAddr:  localAddr,
			LocalPort:  localPort,
			RemoteAddr: remoteAddr,
			RemotePort: remotePort,
			State:      state,
			PID:        pid,
		})
	}
	return out
}

func parseUnixLsofF(raw string) []PortEntry {
	var out []PortEntry
	var curPID int
	var curProto, curName, curState string
	hasPending := false

	flush := func() {
		if !hasPending || curName == "" {
			hasPending = false
			curProto, curName, curState = "", "", ""
			return
		}
		localSpec := curName
		remoteSpec := ""
		if lhs, rhs, ok := strings.Cut(curName, "->"); ok {
			localSpec = lhs
			remoteSpec = rhs
		}
		localAddr, localPort, localV6 := splitHostPortLoose(localSpec)
		remoteAddr, remotePort, _ := splitHostPortLoose(remoteSpec)
		baseProto := strings.ToLower(strings.TrimSpace(curProto))
		if baseProto != "tcp" && baseProto != "udp" {
			baseProto = "tcp"
		}
		proto := baseProto
		if localV6 {
			proto += "6"
		}
		state := normalizeState(curState)
		if state == "" {
			switch {
			case baseProto == "udp":
				state = "UNCONN"
			case remoteSpec != "":
				state = "ESTABLISHED"
			default:
				state = "LISTEN"
			}
		}
		if localPort > 0 || remotePort > 0 {
			out = append(out, PortEntry{
				Protocol:   proto,
				LocalAddr:  localAddr,
				LocalPort:  localPort,
				RemoteAddr: remoteAddr,
				RemotePort: remotePort,
				State:      state,
				PID:        curPID,
			})
		}
		hasPending = false
		curProto, curName, curState = "", "", ""
	}

	for line := range strings.SplitSeq(raw, "\n") {
		if line == "" {
			continue
		}
		tag := line[0]
		val := line[1:]
		switch tag {
		case 'p':
			flush()
			curPID, _ = strconv.Atoi(strings.TrimSpace(val))
		case 'f':
			flush()
		case 'P':
			if hasPending && curName != "" {
				flush()
			}
			curProto = val
		case 'n':
			if hasPending && curName != "" {
				flush()
			}
			curName = strings.TrimSpace(val)
			hasPending = true
		case 'T':
			if st, ok := strings.CutPrefix(val, "ST="); ok {
				curState = st
			}
		}
	}
	flush()
	return out
}

func normalizeLinuxProto(tag string) string {
	switch tag {
	case "t", "tcp":
		return "tcp"
	case "t6", "tcp6":
		return "tcp6"
	case "u", "udp":
		return "udp"
	case "u6", "udp6":
		return "udp6"
	default:
		return ""
	}
}

func decodeProcHexEndpoint(raw string, isV6 bool) (string, int, bool) {
	ipHex, portHex, ok := strings.Cut(strings.TrimSpace(raw), ":")
	if !ok {
		return "", 0, false
	}
	p64, err := strconv.ParseUint(portHex, 16, 16)
	if err != nil {
		return "", 0, false
	}
	port := int(p64)
	b, err := hex.DecodeString(ipHex)
	if err != nil {
		return "", 0, false
	}
	if !isV6 && len(b) == 4 {
		ip := net.IPv4(b[3], b[2], b[1], b[0])
		return ip.String(), port, true
	}
	if isV6 && len(b) == 16 {
		ip := make(net.IP, 16)
		for word := 0; word < 16; word += 4 {
			ip[word] = b[word+3]
			ip[word+1] = b[word+2]
			ip[word+2] = b[word+1]
			ip[word+3] = b[word]
		}
		return ip.String(), port, true
	}
	return "", 0, false
}

func mapLinuxSocketState(hexState string, isUDP bool) string {
	v, err := strconv.ParseUint(strings.TrimSpace(hexState), 16, 8)
	if err != nil {
		return "UNKNOWN"
	}
	switch v {
	case 0x01:
		return "ESTABLISHED"
	case 0x02:
		return "SYN_SENT"
	case 0x03:
		return "SYN_RECV"
	case 0x04:
		return "FIN_WAIT1"
	case 0x05:
		return "FIN_WAIT2"
	case 0x06:
		return "TIME_WAIT"
	case 0x07:
		if isUDP {
			return "UNCONN"
		}
		return "CLOSE"
	case 0x08:
		return "CLOSE_WAIT"
	case 0x09:
		return "LAST_ACK"
	case 0x0A:
		return "LISTEN"
	case 0x0B:
		return "CLOSING"
	default:
		return fmt.Sprintf("0x%02X", v)
	}
}

func normalizeState(raw string) string {
	s := strings.ToUpper(strings.TrimSpace(raw))
	switch s {
	case "LISTENING":
		return "LISTEN"
	case "CLOSED":
		return "CLOSE"
	default:
		return s
	}
}

func splitHostPortLoose(spec string) (string, int, bool) {
	s := strings.TrimSpace(spec)
	if s == "" || s == "*:*" {
		return "*", 0, false
	}
	hostRaw, portRaw, ok := strings.CutLast(s, ":")
	if !ok {
		return s, 0, strings.Contains(s, ":")
	}
	host := strings.TrimSpace(hostRaw)
	portStr := strings.TrimSpace(portRaw)
	isV6 := false
	if strings.HasPrefix(host, "[") && strings.HasSuffix(host, "]") {
		host = host[1 : len(host)-1]
		isV6 = true
	} else if strings.Contains(host, ":") {
		isV6 = true
	}
	if host == "*" {
		if isV6 {
			host = "::"
		} else {
			host = "0.0.0.0"
		}
	}
	port, _ := strconv.Atoi(portStr)
	return host, port, isV6
}

func splitNWhitespace(s string, n int) []string {
	out := make([]string, 0, n)
	i := 0
	for len(out) < n-1 && i < len(s) {
		for i < len(s) && (s[i] == ' ' || s[i] == '\t') {
			i++
		}
		if i >= len(s) {
			break
		}
		start := i
		for i < len(s) && s[i] != ' ' && s[i] != '\t' {
			i++
		}
		out = append(out, s[start:i])
	}
	for i < len(s) && (s[i] == ' ' || s[i] == '\t') {
		i++
	}
	if i < len(s) {
		out = append(out, s[i:])
	}
	return out
}

func basenameFromCmd(cmd string) string {
	trimmed := strings.TrimSpace(cmd)
	if trimmed == "" {
		return ""
	}
	first := trimmed
	if idx := strings.IndexAny(trimmed, " \t"); idx > 0 {
		first = trimmed[:idx]
	}
	first = strings.ReplaceAll(first, "\\", "/")
	base := path.Base(first)
	if base == "." || base == "/" {
		return first
	}
	return base
}
