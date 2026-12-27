package portscan

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
)

type RiskPortSpec struct {
	Port      int    `json:"port"`
	Service   string `json:"service"`
	Category  string `json:"category"`
	RiskLevel string `json:"risk_level"` // critical | high | medium
}

type RiskPortPreset struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	RiskLevel   string `json:"risk_level"` // critical | high | medium
	Ports       []int  `json:"ports"`
	Builtin     bool   `json:"builtin"`
	SortOrder   int    `json:"sort_order"`
	CreatedAt   string `json:"created_at,omitempty"`
	UpdatedAt   string `json:"updated_at,omitempty"`
}

var commonRiskPorts = []RiskPortSpec{
	{Port: 21, Service: "FTP", Category: "file_sharing", RiskLevel: "high"},
	{Port: 22, Service: "SSH", Category: "remote_access", RiskLevel: "medium"},
	{Port: 23, Service: "Telnet", Category: "remote_access", RiskLevel: "critical"},
	{Port: 25, Service: "SMTP", Category: "directory", RiskLevel: "medium"},
	{Port: 111, Service: "RPCbind", Category: "file_sharing", RiskLevel: "high"},
	{Port: 135, Service: "MSRPC", Category: "file_sharing", RiskLevel: "high"},
	{Port: 139, Service: "NetBIOS", Category: "file_sharing", RiskLevel: "high"},
	{Port: 389, Service: "LDAP", Category: "directory", RiskLevel: "high"},
	{Port: 445, Service: "SMB", Category: "file_sharing", RiskLevel: "critical"},
	{Port: 873, Service: "Rsync", Category: "file_sharing", RiskLevel: "high"},
	{Port: 1099, Service: "Java RMI", Category: "middleware", RiskLevel: "critical"},
	{Port: 1433, Service: "MSSQL", Category: "database", RiskLevel: "critical"},
	{Port: 1521, Service: "Oracle", Category: "database", RiskLevel: "high"},
	{Port: 2049, Service: "NFS", Category: "file_sharing", RiskLevel: "high"},
	{Port: 2181, Service: "ZooKeeper", Category: "middleware", RiskLevel: "high"},
	{Port: 2375, Service: "Docker API", Category: "container", RiskLevel: "critical"},
	{Port: 2379, Service: "etcd", Category: "container", RiskLevel: "critical"},
	{Port: 3306, Service: "MySQL", Category: "database", RiskLevel: "high"},
	{Port: 3389, Service: "RDP", Category: "remote_access", RiskLevel: "critical"},
	{Port: 5432, Service: "PostgreSQL", Category: "database", RiskLevel: "high"},
	{Port: 5672, Service: "RabbitMQ", Category: "middleware", RiskLevel: "medium"},
	{Port: 5900, Service: "VNC", Category: "remote_access", RiskLevel: "high"},
	{Port: 5984, Service: "CouchDB", Category: "database", RiskLevel: "high"},
	{Port: 5985, Service: "WinRM HTTP", Category: "remote_access", RiskLevel: "high"},
	{Port: 5986, Service: "WinRM HTTPS", Category: "remote_access", RiskLevel: "medium"},
	{Port: 6379, Service: "Redis", Category: "database", RiskLevel: "critical"},
	{Port: 6443, Service: "Kubernetes API", Category: "container", RiskLevel: "high"},
	{Port: 7001, Service: "WebLogic", Category: "middleware", RiskLevel: "high"},
	{Port: 8080, Service: "HTTP-Alt", Category: "web", RiskLevel: "medium"},
	{Port: 8888, Service: "Jupyter/HTTP-Alt", Category: "web", RiskLevel: "medium"},
	{Port: 9000, Service: "FastCGI/MinIO", Category: "middleware", RiskLevel: "high"},
	{Port: 9092, Service: "Kafka", Category: "middleware", RiskLevel: "high"},
	{Port: 9200, Service: "Elasticsearch", Category: "database", RiskLevel: "critical"},
	{Port: 10250, Service: "Kubelet", Category: "container", RiskLevel: "critical"},
	{Port: 11211, Service: "Memcached", Category: "database", RiskLevel: "critical"},
	{Port: 15672, Service: "RabbitMQ Mgmt", Category: "middleware", RiskLevel: "high"},
	{Port: 27017, Service: "MongoDB", Category: "database", RiskLevel: "critical"},
	{Port: 50000, Service: "Jenkins/SAP", Category: "middleware", RiskLevel: "high"},
}

var defaultRiskPortPresets = []RiskPortPreset{
	{
		ID:          "database",
		Name:        "Database & Cache",
		Description: "MSSQL, Oracle, MySQL, PostgreSQL, CouchDB, Redis, Elasticsearch, Memcached, MongoDB",
		RiskLevel:   "critical",
		Ports:       []int{1433, 1521, 3306, 5432, 5984, 6379, 9200, 11211, 27017},
		Builtin:     true,
		SortOrder:   10,
	},
	{
		ID:          "remote_access",
		Name:        "Remote Access",
		Description: "SSH, Telnet, RDP, VNC, WinRM HTTP/HTTPS",
		RiskLevel:   "high",
		Ports:       []int{22, 23, 3389, 5900, 5985, 5986},
		Builtin:     true,
		SortOrder:   20,
	},
	{
		ID:          "container_middleware",
		Name:        "Container & Middleware",
		Description: "Java RMI, ZooKeeper, Docker API, etcd, RabbitMQ, Kubernetes, WebLogic, FastCGI/MinIO, Kafka, Kubelet, Jenkins",
		RiskLevel:   "critical",
		Ports:       []int{1099, 2181, 2375, 2379, 5672, 6443, 7001, 9000, 9092, 10250, 15672, 50000},
		Builtin:     true,
		SortOrder:   30,
	},
	{
		ID:          "file_sharing",
		Name:        "File Sharing & RPC",
		Description: "FTP, RPCbind, MSRPC, NetBIOS, SMB, Rsync, NFS",
		RiskLevel:   "high",
		Ports:       []int{21, 111, 135, 139, 445, 873, 2049},
		Builtin:     true,
		SortOrder:   40,
	},
	{
		ID:          "web_directory",
		Name:        "Web & Directory",
		Description: "SMTP, LDAP, HTTP-Alt, Jupyter/HTTP-Alt",
		RiskLevel:   "medium",
		Ports:       []int{25, 389, 8080, 8888},
		Builtin:     true,
		SortOrder:   50,
	},
}

var commonRiskPortByNumber = func() map[int]RiskPortSpec {
	m := make(map[int]RiskPortSpec, len(commonRiskPorts))
	for _, spec := range commonRiskPorts {
		m[spec.Port] = spec
	}
	return m
}()

func CommonRiskPorts() []RiskPortSpec {
	out := make([]RiskPortSpec, len(commonRiskPorts))
	copy(out, commonRiskPorts)
	return out
}

func DefaultRiskPortNumbers() []int {
	out := make([]int, len(commonRiskPorts))
	for i, spec := range commonRiskPorts {
		out[i] = spec.Port
	}
	return out
}

func DefaultRiskPortPresets() []RiskPortPreset {
	out := make([]RiskPortPreset, len(defaultRiskPortPresets))
	for i, preset := range defaultRiskPortPresets {
		preset.Ports = append([]int(nil), preset.Ports...)
		out[i] = preset
	}
	return out
}

func LookupRiskPort(port int) (RiskPortSpec, bool) {
	spec, ok := commonRiskPortByNumber[port]
	return spec, ok
}

func NormalizeRiskLevel(raw string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "critical":
		return "critical", nil
	case "high":
		return "high", nil
	case "medium":
		return "medium", nil
	default:
		return "", &Error{Code: "invalid_risk_level", Message: fmt.Sprintf("invalid risk_level %q (expected critical, high, or medium)", raw)}
	}
}

func EffectiveCatalogFromPresets(presets []RiskPortPreset) []RiskPortSpec {
	byPort := make(map[int]RiskPortSpec, len(commonRiskPorts))
	for _, preset := range presets {
		level := preset.RiskLevel
		if level != "critical" && level != "high" && level != "medium" {
			level = "medium"
		}
		for _, port := range preset.Ports {
			if port < 1 || port > 65535 {
				continue
			}
			var candidate RiskPortSpec
			if builtin, ok := commonRiskPortByNumber[port]; ok {
				candidate = builtin
			} else {
				service := strings.TrimSpace(preset.Name)
				if service == "" {
					service = "Custom"
				}
				candidate = RiskPortSpec{
					Port:      port,
					Service:   service,
					Category:  preset.ID,
					RiskLevel: level,
				}
			}
			existing, exists := byPort[port]
			if !exists || riskRank(candidate.RiskLevel) < riskRank(existing.RiskLevel) {
				byPort[port] = candidate
			}
		}
	}
	out := make([]RiskPortSpec, 0, len(byPort))
	for _, spec := range byPort {
		out = append(out, spec)
	}
	slices.SortFunc(out, func(a, b RiskPortSpec) int {
		return cmp.Compare(a.Port, b.Port)
	})
	return out
}

func riskRank(level string) int {
	switch level {
	case "critical":
		return 0
	case "high":
		return 1
	case "medium":
		return 2
	default:
		return 3
	}
}
