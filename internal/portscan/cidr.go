package portscan

import (
	"encoding/binary"
	"fmt"
	"math/big"
	"net"
	"strings"
)

const MaxCIDRHosts = 256

func ExpandCIDR(raw string) (string, []string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || !strings.Contains(trimmed, "/") {
		return "", nil, &Error{Code: "invalid_cidr", Message: "CIDR must include a prefix length"}
	}
	ip, network, err := net.ParseCIDR(trimmed)
	if err != nil {
		return "", nil, &Error{Code: "invalid_cidr", Message: "invalid CIDR notation"}
	}
	if strings.Contains(trimmed, "::") || ip.To4() == nil {
		return expandCIDRIPv6(network)
	}
	ones, bits := network.Mask.Size()
	if bits != 32 || ones < 0 {
		return "", nil, &Error{Code: "invalid_cidr", Message: "invalid IPv4 CIDR mask"}
	}
	total := uint64(1) << uint(32-ones)
	hostCount := total
	if ones <= 30 {
		hostCount = total - 2
	}
	if hostCount > MaxCIDRHosts {
		return "", nil, &Error{Code: "cidr_too_large", Message: fmt.Sprintf("CIDR expands to %d hosts; maximum is %d", hostCount, MaxCIDRHosts)}
	}
	base := binary.BigEndian.Uint32(network.IP.To4())
	start := base
	end := base + uint32(total) - 1
	if ones <= 30 {
		start++
		end--
	}
	hosts := make([]string, 0, hostCount)
	for value := uint64(start); value <= uint64(end); value++ {
		var buf [4]byte
		binary.BigEndian.PutUint32(buf[:], uint32(value))
		hosts = append(hosts, net.IP(buf[:]).String())
	}
	return network.String(), hosts, nil
}

func expandCIDRIPv6(network *net.IPNet) (string, []string, error) {
	ones, bits := network.Mask.Size()
	if bits != 128 || ones < 0 {
		return "", nil, &Error{Code: "invalid_cidr", Message: "invalid IPv6 CIDR mask"}
	}
	hostBits := bits - ones
	if hostBits > 9 {
		return "", nil, &Error{Code: "cidr_too_large", Message: fmt.Sprintf("IPv6 CIDR exceeds maximum of %d hosts", MaxCIDRHosts)}
	}
	total := 1 << uint(hostBits)
	if total > MaxCIDRHosts {
		return "", nil, &Error{Code: "cidr_too_large", Message: fmt.Sprintf("CIDR expands to %d hosts; maximum is %d", total, MaxCIDRHosts)}
	}
	base := new(big.Int).SetBytes(network.IP.To16())
	hosts := make([]string, 0, total)
	for offset := range total {
		value := new(big.Int).Add(base, big.NewInt(int64(offset)))
		buf := value.FillBytes(make([]byte, 16))
		hosts = append(hosts, net.IP(buf).String())
	}
	return network.String(), hosts, nil
}
