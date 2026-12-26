package procnet

import (
	"context"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"noone/internal/comm/ntlv"
	"noone/internal/comm/session"
)

const (
	PluginID         = "sys.proc_net"
	PluginVer        = "1.0.0"
	ModeAll          = "all"
	ModeProc         = "proc"
	ModeNet          = "net"
	DefaultTimeoutMS = 8000
	MinTimeoutMS     = 1000
	MaxTimeoutMS     = 20000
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

type SnapshotRequest struct {
	Mode      string `json:"mode,omitempty"` // all | proc | net
	TimeoutMS int    `json:"timeout_ms,omitempty"`
}

type ProcessEntry struct {
	PID       int    `json:"pid"`
	PPID      int    `json:"ppid"`
	Name      string `json:"name"`
	User      string `json:"user,omitempty"`
	State     string `json:"state,omitempty"`
	Command   string `json:"command,omitempty"`
	PortCount int    `json:"port_count"`
}

type PortEntry struct {
	ID         string `json:"id"`
	Protocol   string `json:"protocol"` // tcp | tcp6 | udp | udp6
	LocalAddr  string `json:"local_addr"`
	LocalPort  int    `json:"local_port"`
	RemoteAddr string `json:"remote_addr,omitempty"`
	RemotePort int    `json:"remote_port,omitempty"`
	State      string `json:"state"`
	PID        int    `json:"pid"`
	Process    string `json:"process,omitempty"`
}

type SnapshotSummary struct {
	ProcessCount       int `json:"process_count"`
	PortCount          int `json:"port_count"`
	ListeningCount     int `json:"listening_count"`
	EstablishedCount   int `json:"established_count"`
	CorrelatedPIDCount int `json:"correlated_pid_count"`
}

type SnapshotResponse struct {
	OS         string          `json:"os"`
	Mode       string          `json:"mode"`
	Backend    string          `json:"backend"`
	DurationMS int64           `json:"duration_ms"`
	Truncated  bool            `json:"truncated,omitempty"`
	Warnings   []string        `json:"warnings,omitempty"`
	Processes  []ProcessEntry  `json:"processes"`
	Ports      []PortEntry     `json:"ports"`
	Summary    SnapshotSummary `json:"summary"`
}

func NormalizeRequest(req SnapshotRequest) (mode string, timeoutMS int, err error) {
	mode = strings.ToLower(strings.TrimSpace(req.Mode))
	switch mode {
	case "", ModeAll:
		mode = ModeAll
	case ModeProc, ModeNet:
	default:
		return "", 0, &Error{Code: "invalid_mode", Message: fmt.Sprintf("unsupported mode %q (want all, proc, or net)", req.Mode)}
	}

	timeoutMS = req.TimeoutMS
	if timeoutMS <= 0 {
		timeoutMS = DefaultTimeoutMS
	}
	if timeoutMS < MinTimeoutMS {
		timeoutMS = MinTimeoutMS
	}
	if timeoutMS > MaxTimeoutMS {
		timeoutMS = MaxTimeoutMS
	}
	return mode, timeoutMS, nil
}

func CorrelateAndSummarize(osTag, mode, backend string, durationMS int64, truncated bool, warnings []string, processes []ProcessEntry, ports []PortEntry) *SnapshotResponse {
	if processes == nil {
		processes = []ProcessEntry{}
	}
	if ports == nil {
		ports = []PortEntry{}
	}

	pidToName := make(map[int]string, len(processes))
	for i := range processes {
		processes[i].PortCount = 0
		if processes[i].PID > 0 && processes[i].Name != "" {
			pidToName[processes[i].PID] = processes[i].Name
		}
	}

	portCountByPID := make(map[int]int)
	correlatedPIDs := make(map[int]struct{})
	var listeningCount, establishedCount int

	for i := range ports {
		switch ports[i].State {
		case "LISTEN":
			listeningCount++
		case "ESTABLISHED":
			establishedCount++
		}
		if ports[i].PID > 0 {
			portCountByPID[ports[i].PID]++
			if name, ok := pidToName[ports[i].PID]; ok {
				ports[i].Process = name
				correlatedPIDs[ports[i].PID] = struct{}{}
			}
		}
	}

	for i := range processes {
		if cnt := portCountByPID[processes[i].PID]; cnt > 0 {
			processes[i].PortCount = cnt
		}
	}

	sort.Slice(processes, func(i, j int) bool {
		if processes[i].PID != processes[j].PID {
			return processes[i].PID < processes[j].PID
		}
		return processes[i].Name < processes[j].Name
	})

	sort.Slice(ports, func(i, j int) bool {
		si, sj := stateRank(ports[i].State), stateRank(ports[j].State)
		if si != sj {
			return si < sj
		}
		if ports[i].LocalPort != ports[j].LocalPort {
			return ports[i].LocalPort < ports[j].LocalPort
		}
		if ports[i].Protocol != ports[j].Protocol {
			return ports[i].Protocol < ports[j].Protocol
		}
		if ports[i].PID != ports[j].PID {
			return ports[i].PID < ports[j].PID
		}
		return ports[i].RemotePort < ports[j].RemotePort
	})

	for i := range ports {
		ports[i].ID = fmt.Sprintf("%s-%s-%d-%s-%d-%d-%d",
			ports[i].Protocol, ports[i].LocalAddr, ports[i].LocalPort,
			ports[i].RemoteAddr, ports[i].RemotePort, ports[i].PID, i)
	}

	return &SnapshotResponse{
		OS:         osTag,
		Mode:       mode,
		Backend:    backend,
		DurationMS: durationMS,
		Truncated:  truncated,
		Warnings:   warnings,
		Processes:  processes,
		Ports:      ports,
		Summary: SnapshotSummary{
			ProcessCount:       len(processes),
			PortCount:          len(ports),
			ListeningCount:     listeningCount,
			EstablishedCount:   establishedCount,
			CorrelatedPIDCount: len(correlatedPIDs),
		},
	}
}

func stateRank(state string) int {
	switch state {
	case "LISTEN":
		return 0
	case "UNCONN":
		return 1
	case "ESTABLISHED":
		return 2
	case "SYN_RECV", "SYN_SENT":
		return 3
	case "CLOSE_WAIT", "FIN_WAIT1", "FIN_WAIT2":
		return 4
	case "TIME_WAIT":
		return 5
	default:
		return 6
	}
}

type Client struct {
	pc      session.EndpointSession
	payload []byte
	sha256  []byte
	entry   string
}

func NewClient(pc session.EndpointSession, payload []byte, entry string) *Client {
	return &Client{
		pc:      pc,
		payload: payload,
		sha256:  session.ComputePluginSHA256(payload),
		entry:   entry,
	}
}

func (c *Client) CollectContext(ctx context.Context, req SnapshotRequest) (*SnapshotResponse, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	mode, timeoutMS, err := NormalizeRequest(req)
	if err != nil {
		return nil, err
	}

	args := map[string]any{
		"m": mode,
		"t": int32(timeoutMS),
	}
	pluginTimeout := min(uint32(timeoutMS+4000), session.MaxTimeoutMS)

	resp, err := c.pc.InvokePlugin(ctx, session.PluginExecRequest{
		PluginID:  PluginID,
		PluginVer: PluginVer,
		Payload:   c.payload,
		SHA256:    c.sha256,
		Entry:     c.entry,
		Args:      args,
		TimeoutMS: pluginTimeout,
	})
	if err != nil {
		return nil, err
	}
	if !resp.OK {
		return nil, &Error{Code: resp.ErrorCode, Message: resp.ErrorMessage}
	}
	if ntlv.ScalarString(resp.Data["ok"]) != "1" {
		code := ntlv.ScalarString(resp.Data["error_code"])
		if code == "" {
			code = "collect_failed"
		}
		return nil, &Error{Code: code, Message: ntlv.ScalarString(resp.Data["error_message"])}
	}

	decoded, err := decodeCollectResponseData(resp.Data, resp.DurationMS)
	if err != nil {
		return nil, &Error{Code: "decode_failed", Message: err.Error()}
	}
	processes := ParseProcesses(decoded.pf, decoded.procRaw, decoded.uidRaw)
	ports := ParsePorts(decoded.nf, decoded.netRaw)

	var warnings []string
	if pw := strings.TrimSpace(ntlv.ScalarString(resp.Data["pw"])); pw != "" {
		warnings = append(warnings, "proc: "+pw)
	}
	if nw := strings.TrimSpace(ntlv.ScalarString(resp.Data["nw"])); nw != "" {
		warnings = append(warnings, "net: "+nw)
	}

	osTag := ntlv.ScalarString(resp.Data["os"])
	backend := ntlv.ScalarString(resp.Data["b"])
	truncated := ntlv.ScalarString(resp.Data["tr"]) == "1"

	return CorrelateAndSummarize(osTag, mode, backend, decoded.durMS, truncated, warnings, processes, ports), nil
}

type decodedCollectPayload struct {
	pf      string
	nf      string
	procRaw string
	netRaw  string
	uidRaw  string
	durMS   int64
}

func decodeCollectResponseData(data map[string]any, fallbackDurMS int64) (decodedCollectPayload, error) {
	zFlag := strings.TrimSpace(ntlv.ScalarString(data["z"]))
	if zFlag != "" && zFlag != "0" && zFlag != "g" {
		return decodedCollectPayload{}, fmt.Errorf("unsupported compression flag %q", zFlag)
	}
	compressed := zFlag == "g"

	rawProcBytes, err := extractBytesStrict(data["p"], "p")
	if err != nil {
		return decodedCollectPayload{}, err
	}
	rawNetBytes, err := extractBytesStrict(data["n"], "n")
	if err != nil {
		return decodedCollectPayload{}, err
	}
	procRaw, err := decodePayloadBytes(rawProcBytes, compressed)
	if err != nil {
		return decodedCollectPayload{}, err
	}
	netRaw, err := decodePayloadBytes(rawNetBytes, compressed)
	if err != nil {
		return decodedCollectPayload{}, err
	}

	pf := strings.TrimSpace(ntlv.ScalarString(data["pf"]))
	nf := strings.TrimSpace(ntlv.ScalarString(data["nf"]))
	if err := validatePayloadFormat(pf, len(procRaw), IsValidProcessFormat, "process"); err != nil {
		return decodedCollectPayload{}, err
	}
	if err := validatePayloadFormat(nf, len(netRaw), IsValidPortFormat, "port"); err != nil {
		return decodedCollectPayload{}, err
	}

	dur := fallbackDurMS
	if durRaw := strings.TrimSpace(ntlv.ScalarString(data["ms"])); durRaw != "" {
		parsedDur, parseErr := strconv.ParseInt(durRaw, 10, 64)
		if parseErr != nil || parsedDur < 0 {
			return decodedCollectPayload{}, fmt.Errorf("invalid duration %q", durRaw)
		}
		if parsedDur > 0 {
			dur = parsedDur
		}
	}

	return decodedCollectPayload{
		pf:      pf,
		nf:      nf,
		procRaw: procRaw,
		netRaw:  netRaw,
		uidRaw:  ntlv.ScalarString(data["u"]),
		durMS:   dur,
	}, nil
}

func validatePayloadFormat(format string, payloadLen int, valid func(string) bool, kind string) error {
	if format != "" && !valid(format) {
		return fmt.Errorf("unknown %s payload format %q", kind, format)
	}
	if format == "" && payloadLen > 0 {
		return fmt.Errorf("missing %s payload format", kind)
	}
	return nil
}

func extractBytesStrict(v any, field string) ([]byte, error) {
	switch x := v.(type) {
	case nil:
		return nil, nil
	case []byte:
		return x, nil
	case string:
		return []byte(x), nil
	default:
		return nil, fmt.Errorf("invalid payload field %q type %T", field, v)
	}
}
