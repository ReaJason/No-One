package recon

import (
	"encoding/json"
	"fmt"
	"strings"
)

const (
	PluginID  = "net.recon"
	PluginVer = "1.0.0"

	ActionDNSBulk   = "dns_bulk"
	ActionDNSQuery  = "dns_query"
	ActionTCPProbe  = "tcp_probe"
	ActionICMPProbe = "icmp_probe"
	ActionUDPProbe  = "udp_probe"
	ActionSMBProbe  = "smb_probe"
	ActionNetBIOS   = "netbios_probe"
	ActionOXIDProbe = "oxid_probe"
	ActionMS17Probe = "ms17_probe"

	DefaultDNSServerPort   = 53
	DefaultDNSTimeoutMS    = 3000
	MinDNSTimeoutMS        = 100
	MaxDNSTimeoutMS        = 10000
	MaxDNSBulkNames        = 256
	DefaultBulkConcurrency = 8
	MaxBulkConcurrency     = 32
	ResolverModeDNS        = "dns"
	ResolverModeSystem     = "system"

	DefaultTCPTimeoutMS = 3000
	MinTCPTimeoutMS     = 100
	MaxTCPTimeoutMS     = 15000
	DefaultTCPMaxBytes  = 8192
	MinTCPMaxBytes      = 64
	MaxTCPMaxBytes      = 65536
	MaxTCPPayloadBytes  = 1048576

	DefaultICMPTimeoutMS = 3000
	MinICMPTimeoutMS     = 100
	MaxICMPTimeoutMS     = 15000

	DefaultSMBPort        = 445
	DefaultSMBTimeout     = 3000
	DefaultNetBIOSPort    = 137
	DefaultNetBIOSTimeout = 2500
	DefaultOXIDPort       = 135
	DefaultOXIDTimeout    = 3000
	DefaultMS17Port       = 445
	DefaultMS17Timeout    = 4000
	MinProbeTimeout       = 200
	MaxProbeTimeout       = 15000

	DefaultUDPTimeoutMS = 1500
	MinUDPTimeoutMS     = 100
	MaxUDPTimeoutMS     = 10000
	MaxUDPPayloadBytes  = 8192
	DefaultUDPMaxBytes  = 4096
	MinUDPMaxBytes      = 64
	MaxUDPMaxBytes      = 65536
)

var allowedRecordTypes = map[string]bool{
	"A": true, "AAAA": true, "CNAME": true, "MX": true, "TXT": true,
	"NS": true, "PTR": true, "SRV": true, "CAA": true, "SOA": true, "ANY": true,
}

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

type StringList []string

func (s *StringList) UnmarshalJSON(raw []byte) error {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		*s = nil
		return nil
	}
	if strings.HasPrefix(trimmed, "[") {
		var items []string
		if err := json.Unmarshal(raw, &items); err != nil {
			return err
		}
		*s = items
		return nil
	}
	var single string
	if err := json.Unmarshal(raw, &single); err != nil {
		return fmt.Errorf("names must be a string or string array")
	}
	*s = SplitNames(single)
	return nil
}

func (s StringList) MarshalJSON() ([]byte, error) {
	return json.Marshal([]string(s))
}

func SplitNames(raw string) StringList {
	fields := strings.FieldsFunc(raw, func(r rune) bool {
		return r == ',' || r == ';' || r == ' ' || r == '\t' || r == '\r' || r == '\n'
	})
	out := make(StringList, 0, len(fields))
	for _, field := range fields {
		if value := strings.TrimSpace(field); value != "" {
			out = append(out, value)
		}
	}
	return out
}

type DNSQueryRequest struct {
	Name         string `json:"name"`
	RecordType   string `json:"record_type,omitempty"`
	ResolverMode string `json:"resolver_mode,omitempty"`
	Server       string `json:"server,omitempty"`
	ServerPort   int    `json:"server_port,omitempty"`
	TimeoutMS    int    `json:"timeout_ms,omitempty"`
}

type NormalizedDNSQuery struct {
	Name         string
	RecordType   string
	ResolverMode string
	Server       string
	ServerPort   int
	TimeoutMS    int
}

type DNSBulkRequest struct {
	Names        StringList `json:"names"`
	RecordType   string     `json:"record_type,omitempty"`
	ResolverMode string     `json:"resolver_mode,omitempty"`
	Server       string     `json:"server,omitempty"`
	ServerPort   int        `json:"server_port,omitempty"`
	TimeoutMS    int        `json:"timeout_ms,omitempty"`
	Concurrency  int        `json:"concurrency,omitempty"`
}

type NormalizedDNSBulk struct {
	Names        []string
	RecordType   string
	ResolverMode string
	Server       string
	ServerPort   int
	TimeoutMS    int
	Concurrency  int
}

type UDPProbeRequest struct {
	Host           string `json:"host"`
	Port           int    `json:"port"`
	PayloadHex     string `json:"payload_hex,omitempty"`
	PayloadText    string `json:"payload_text,omitempty"`
	ExpectResponse *bool  `json:"expect_response,omitempty"`
	TimeoutMS      int    `json:"timeout_ms,omitempty"`
	MaxBytes       int    `json:"max_bytes,omitempty"`
}

type NormalizedUDPProbe struct {
	Host           string
	Port           int
	Payload        []byte
	PayloadHex     string
	ExpectResponse bool
	TimeoutMS      int
	MaxBytes       int
}

type TCPProbeRequest struct {
	Host         string `json:"host"`
	Port         int    `json:"port"`
	PayloadHex   string `json:"payload_hex,omitempty"`
	PayloadText  string `json:"payload_text,omitempty"`
	ReadResponse *bool  `json:"read_response,omitempty"`
	TimeoutMS    int    `json:"timeout_ms,omitempty"`
	MaxBytes     int    `json:"max_bytes,omitempty"`
}

type NormalizedTCPProbe struct {
	Host         string
	Port         int
	Payload      []byte
	PayloadHex   string
	ReadResponse bool
	TimeoutMS    int
	MaxBytes     int
}

type ICMPProbeRequest struct {
	Host      string `json:"host"`
	TimeoutMS int    `json:"timeout_ms,omitempty"`
}

type NormalizedICMPProbe struct {
	Host      string
	TimeoutMS int
}

type HostPortRequest struct {
	Host      string `json:"host"`
	Port      int    `json:"port,omitempty"`
	TimeoutMS int    `json:"timeout_ms,omitempty"`
}

type NormalizedProbe struct {
	Host      string
	Port      int
	TimeoutMS int
}

type DNSRecord struct {
	Name   string `json:"name"`
	Type   string `json:"type"`
	Class  string `json:"class,omitempty"`
	TTL    uint32 `json:"ttl"`
	Data   string `json:"data"`
	RawHex string `json:"raw_hex,omitempty"`
}

type DNSQueryResult struct {
	Action         string      `json:"action"`
	Backend        string      `json:"backend,omitempty"`
	Query          string      `json:"query"`
	RecordType     string      `json:"record_type"`
	ResolverMode   string      `json:"resolver_mode,omitempty"`
	Method         string      `json:"method,omitempty"`
	Server         string      `json:"server"`
	ServerPort     int         `json:"server_port"`
	Status         string      `json:"status"`
	RCode          int         `json:"rcode"`
	RCodeName      string      `json:"rcode_name"`
	Answers        []DNSRecord `json:"answers"`
	Addresses      []string    `json:"addresses,omitempty"`
	AddressCount   int         `json:"address_count,omitempty"`
	Authorities    []DNSRecord `json:"authorities"`
	Additionals    []DNSRecord `json:"additionals"`
	Truncated      bool        `json:"truncated"`
	DurationMS     int64       `json:"duration_ms"`
	RawResponseHex string      `json:"raw_response_hex,omitempty"`
	ErrorCode      string      `json:"error_code,omitempty"`
	ErrorMessage   string      `json:"error_message,omitempty"`
}

type DNSBulkItem struct {
	Name         string      `json:"name"`
	Status       string      `json:"status"`
	RCode        int         `json:"rcode,omitempty"`
	RCodeName    string      `json:"rcode_name,omitempty"`
	Answers      []DNSRecord `json:"answers,omitempty"`
	Addresses    []string    `json:"addresses,omitempty"`
	AddressCount int         `json:"address_count,omitempty"`
	ErrorCode    string      `json:"error_code,omitempty"`
	ErrorMessage string      `json:"error_message,omitempty"`
	DurationMS   int64       `json:"duration_ms,omitempty"`
}

type DNSBulkResult struct {
	Action       string        `json:"action"`
	Backend      string        `json:"backend,omitempty"`
	RecordType   string        `json:"record_type"`
	ResolverMode string        `json:"resolver_mode,omitempty"`
	Method       string        `json:"method,omitempty"`
	Server       string        `json:"server"`
	ServerPort   int           `json:"server_port"`
	Total        int           `json:"total"`
	Resolved     int           `json:"resolved"`
	Failed       int           `json:"failed"`
	DurationMS   int64         `json:"duration_ms"`
	Results      []DNSBulkItem `json:"results"`
}

type UDPProbeResult struct {
	Action           string `json:"action,omitempty"`
	Backend          string `json:"backend,omitempty"`
	Host             string `json:"host,omitempty"`
	Port             int    `json:"port"`
	Status           string `json:"status"`
	ExpectResponse   bool   `json:"expect_response"`
	ResponseReceived bool   `json:"response_received"`
	SentHex          string `json:"sent_hex,omitempty"`
	SentBytes        int    `json:"sent_bytes"`
	ResponseHex      string `json:"response_hex,omitempty"`
	ResponseBase64   string `json:"response_base64,omitempty"`
	ResponseText     string `json:"response_text,omitempty"`
	ResponseBytes    int    `json:"response_bytes"`
	Source           string `json:"source,omitempty"`
	Service          string `json:"service,omitempty"`
	DurationMS       int64  `json:"duration_ms"`
	ErrorCode        string `json:"error_code,omitempty"`
	ErrorMessage     string `json:"error_message,omitempty"`
}

type TCPProbeResult struct {
	Action            string `json:"action,omitempty"`
	Backend           string `json:"backend,omitempty"`
	Host              string `json:"host,omitempty"`
	Port              int    `json:"port"`
	Status            string `json:"status"`
	Reachable         bool   `json:"reachable"`
	Connected         bool   `json:"connected"`
	LatencyMS         int64  `json:"latency_ms"`
	LocalAddress      string `json:"local_address,omitempty"`
	SentHex           string `json:"sent_hex,omitempty"`
	SentBytes         int    `json:"sent_bytes"`
	ReadResponse      bool   `json:"read_response"`
	ResponseHex       string `json:"response_hex,omitempty"`
	ResponseBase64    string `json:"response_base64,omitempty"`
	ResponseText      string `json:"response_text,omitempty"`
	ResponseBytes     int    `json:"response_bytes"`
	ResponseTruncated bool   `json:"response_truncated"`
	DurationMS        int64  `json:"duration_ms"`
	ErrorCode         string `json:"error_code,omitempty"`
	ErrorMessage      string `json:"error_message,omitempty"`
}

type ICMPProbeResult struct {
	Action          string `json:"action,omitempty"`
	Backend         string `json:"backend,omitempty"`
	Host            string `json:"host,omitempty"`
	Status          string `json:"status"`
	Reachable       bool   `json:"reachable"`
	Method          string `json:"method,omitempty"`
	Output          string `json:"output,omitempty"`
	OutputTruncated bool   `json:"output_truncated"`
	ExitCode        *int   `json:"exit_code,omitempty"`
	LatencyMS       int64  `json:"latency_ms"`
	DurationMS      int64  `json:"duration_ms"`
	ErrorCode       string `json:"error_code,omitempty"`
	ErrorMessage    string `json:"error_message,omitempty"`
}

type SMBProbeResult struct {
	Action          string   `json:"action"`
	Backend         string   `json:"backend,omitempty"`
	Host            string   `json:"host"`
	Port            int      `json:"port"`
	Status          string   `json:"status"`
	SMBVersion      string   `json:"smb_version,omitempty"`
	Dialect         string   `json:"dialect,omitempty"`
	DialectID       uint16   `json:"dialect_id,omitempty"`
	SMBStatus       uint32   `json:"smb_status,omitempty"`
	SMBStatusHex    string   `json:"smb_status_hex,omitempty"`
	SigningEnabled  bool     `json:"signing_enabled"`
	SigningRequired bool     `json:"signing_required"`
	ServerGUID      string   `json:"server_guid,omitempty"`
	Capabilities    uint32   `json:"capabilities,omitempty"`
	MaxTransactSize uint32   `json:"max_transact_size,omitempty"`
	MaxReadSize     uint32   `json:"max_read_size,omitempty"`
	MaxWriteSize    uint32   `json:"max_write_size,omitempty"`
	ServerTime      string   `json:"server_time,omitempty"`
	SecurityBlobHex string   `json:"security_blob_hex,omitempty"`
	RequestHex      string   `json:"request_hex,omitempty"`
	ResponseHex     string   `json:"response_hex,omitempty"`
	Evidence        []string `json:"evidence,omitempty"`
	DurationMS      int64    `json:"duration_ms"`
	ErrorCode       string   `json:"error_code,omitempty"`
	ErrorMessage    string   `json:"error_message,omitempty"`
}

type NetBIOSName struct {
	Name   string `json:"name"`
	Suffix int    `json:"suffix"`
	Flags  uint16 `json:"flags"`
	Group  bool   `json:"group"`
}

type NetBIOSProbeResult struct {
	Action        string        `json:"action"`
	Backend       string        `json:"backend,omitempty"`
	Host          string        `json:"host"`
	Port          int           `json:"port"`
	Status        string        `json:"status"`
	TransactionID uint16        `json:"transaction_id,omitempty"`
	Flags         uint16        `json:"flags,omitempty"`
	NameCount     int           `json:"name_count"`
	NetBIOSName   string        `json:"netbios_name,omitempty"`
	Workgroup     string        `json:"workgroup,omitempty"`
	Names         []NetBIOSName `json:"names,omitempty"`
	MACAddress    string        `json:"mac_address,omitempty"`
	Statistics    []uint32      `json:"statistics,omitempty"`
	SourceIP      string        `json:"source_ip,omitempty"`
	RequestHex    string        `json:"request_hex,omitempty"`
	ResponseHex   string        `json:"response_hex,omitempty"`
	Evidence      []string      `json:"evidence,omitempty"`
	DurationMS    int64         `json:"duration_ms"`
	ErrorCode     string        `json:"error_code,omitempty"`
	ErrorMessage  string        `json:"error_message,omitempty"`
}

type OXIDBinding struct {
	Protocol       string `json:"protocol,omitempty"`
	NetworkAddress string `json:"network_address,omitempty"`
	Port           int    `json:"port,omitempty"`
	Annotation     string `json:"annotation,omitempty"`
	RawTower       string `json:"raw_tower,omitempty"`
}

type OXIDProbeResult struct {
	Action           string        `json:"action"`
	Backend          string        `json:"backend,omitempty"`
	Host             string        `json:"host"`
	Port             int           `json:"port"`
	Status           string        `json:"status"`
	Endpoint         string        `json:"endpoint,omitempty"`
	InterfaceUUID    string        `json:"interface_uuid,omitempty"`
	InterfaceVersion uint16        `json:"interface_version"`
	BindingAckResult uint16        `json:"binding_ack_result"`
	BindingAckReason string        `json:"binding_ack_reason,omitempty"`
	ServerAlive      bool          `json:"server_alive"`
	Bindings         []OXIDBinding `json:"bindings,omitempty"`
	SecurityBindings []string      `json:"security_bindings,omitempty"`
	RequestHex       string        `json:"request_hex,omitempty"`
	ResponseHex      string        `json:"response_hex,omitempty"`
	Evidence         []string      `json:"evidence,omitempty"`
	DurationMS       int64         `json:"duration_ms"`
	ErrorCode        string        `json:"error_code,omitempty"`
	ErrorMessage     string        `json:"error_message,omitempty"`
}

type MS17Frame struct {
	Step        string `json:"step"`
	RequestHex  string `json:"request_hex,omitempty"`
	ResponseHex string `json:"response_hex,omitempty"`
	Status      uint32 `json:"status"`
	StatusHex   string `json:"status_hex,omitempty"`
	Detail      string `json:"detail,omitempty"`
}

type MS17ProbeResult struct {
	Action         string      `json:"action"`
	Backend        string      `json:"backend,omitempty"`
	Host           string      `json:"host"`
	Port           int         `json:"port"`
	Status         string      `json:"status"`
	Vulnerable     bool        `json:"vulnerable"`
	AccessDenied   bool        `json:"access_denied"`
	NTStatus       uint32      `json:"nt_status"`
	NTStatusHex    string      `json:"nt_status_hex,omitempty"`
	NTStatusName   string      `json:"nt_status_name,omitempty"`
	Smb1Negotiated bool        `json:"smb1_negotiated"`
	SessionSetup   bool        `json:"session_setup"`
	TreeConnect    bool        `json:"tree_connect"`
	PipeProbeSent  bool        `json:"pipe_probe_sent"`
	Frames         []MS17Frame `json:"frames,omitempty"`
	RequestHex     string      `json:"request_hex,omitempty"`
	ResponseHex    string      `json:"response_hex,omitempty"`
	Evidence       []string    `json:"evidence,omitempty"`
	DurationMS     int64       `json:"duration_ms"`
	ErrorCode      string      `json:"error_code,omitempty"`
	ErrorMessage   string      `json:"error_message,omitempty"`
}
