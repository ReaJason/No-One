package netfixture

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"sync"
	"time"
)

const (
	HostLoopback = "127.0.0.1"

	HTTPBanner   = "HTTP/1.1 200 OK\r\nServer: nginx/1.25.0\r\nContent-Type: text/html\r\nContent-Length: 0\r\nConnection: close\r\n\r\n"
	SSHBanner    = "SSH-2.0-OpenSSH_9.6p1 Ubuntu-3ubuntu13\r\n"
	RedisBanner  = "+PONG\r\nredis_version:7.2.4\r\n"
	MySQLVersion = "8.0.36-fixture"

	SMB2ServerGUID = "00112233-4455-6677-8899-aabbccddeeff"
	SMB2Dialect    = "SMB 3.0.2"
	SMB2DialectID  = 0x0302
	SMB2Security   = "SPNEGO-FIXTURE"

	NetBIOSName      = "RECON-FIXTURE"
	NetBIOSWorkgroup = "WORKGROUP"
	NetBIOSMAC       = "02:11:22:33:44:55"

	OXIDEndpoint = "fixture-oxid"

	DNSAlphaIPv4 = "10.20.30.40"
	DNSBetaIPv4  = "10.20.30.41"
	DNSAAAA      = "2001:db8::42"
	DNSCNAME     = "alias.recon.test"
	DNSNS        = "ns1.recon.test"
	DNSPTR       = "host.recon.test"
	DNSMXHost    = "mail.recon.test"
	DNSSubject   = "service.recon.test"
	DNSTXT       = "v=spf1 include:recon.test -all"
	DNSCAATag    = "issue"
	DNSCAAValue  = "letsencrypt.org"
	DNSSOA       = "ns1.recon.test admin.recon.test 2026122101 3600 600 86400 300"
)

type Config struct {
	Host             string `json:"host"`
	HTTPBannerPort   int    `json:"http_banner_port"`
	SSHBannerPort    int    `json:"ssh_banner_port"`
	MySQLBannerPort  int    `json:"mysql_banner_port"`
	RedisBannerPort  int    `json:"redis_banner_port"`
	SMBPort          int    `json:"smb_port"`
	SMB1Port         int    `json:"smb1_port"`
	MS17VulnPort     int    `json:"ms17_vuln_port"`
	MS17PatchedPort  int    `json:"ms17_patched_port"`
	OXIDPort         int    `json:"oxid_port"`
	DNSPort          int    `json:"dns_port"`
	NetBIOSPort      int    `json:"netbios_port"`
	UDPEchoPort      int    `json:"udp_echo_port"`
	UDPSilentPort    int    `json:"udp_silent_port"`
	ClosedTCPPort    int    `json:"closed_tcp_port"`
	HTTPBanner       string `json:"http_banner"`
	SSHBanner        string `json:"ssh_banner"`
	MySQLVersion     string `json:"mysql_version"`
	RedisBanner      string `json:"redis_banner"`
	DNSAlphaName     string `json:"dns_alpha_name"`
	DNSBetaName      string `json:"dns_beta_name"`
	DNSMissingName   string `json:"dns_missing_name"`
	DNSFailName      string `json:"dns_fail_name"`
	DNSTruncatedName string `json:"dns_truncated_name"`
	DNSAlphaIPv4     string `json:"dns_alpha_ipv4"`
	DNSBetaIPv4      string `json:"dns_beta_ipv4"`
	DNSAAAA          string `json:"dns_aaaa"`
	DNSCNAME         string `json:"dns_cname"`
	DNSNS            string `json:"dns_ns"`
	DNSPTR           string `json:"dns_ptr"`
	DNSMXHost        string `json:"dns_mx_host"`
	DNSSubject       string `json:"dns_subject"`
	DNSTXT           string `json:"dns_txt"`
	DNSCAATag        string `json:"dns_caa_tag"`
	DNSCAAValue      string `json:"dns_caa_value"`
	DNSSOA           string `json:"dns_soa"`
	SMB2ServerGUID   string `json:"smb2_server_guid"`
	SMB2Dialect      string `json:"smb2_dialect"`
	SMB2Security     string `json:"smb2_security"`
	NetBIOSName      string `json:"netbios_name"`
	NetBIOSWorkgroup string `json:"netbios_workgroup"`
	NetBIOSMAC       string `json:"netbios_mac"`
	OXIDEndpoint     string `json:"oxid_endpoint"`
}

const (
	DNSAlphaName     = "alpha.recon.test"
	DNSBetaName      = "beta.recon.test"
	DNSMissingName   = "missing.recon.test"
	DNSFailName      = "fail.recon.test"
	DNSTruncatedName = "truncated.recon.test"
)

type Fixture struct {
	Config Config
	close  []func() error
	mu     sync.Mutex
	closed bool
}

func (f *Fixture) Close() {
	f.mu.Lock()
	if f.closed {
		f.mu.Unlock()
		return
	}
	f.closed = true
	closers := append([]func() error(nil), f.close...)
	f.close = nil
	f.mu.Unlock()
	for _, closer := range closers {
		_ = closer()
	}
}

func Start(host string) (*Fixture, error) {
	if strings.TrimSpace(host) == "" {
		host = HostLoopback
	}
	f := &Fixture{Config: Config{
		Host:             host,
		HTTPBanner:       HTTPBanner,
		SSHBanner:        SSHBanner,
		MySQLVersion:     MySQLVersion,
		RedisBanner:      RedisBanner,
		DNSAlphaName:     DNSAlphaName,
		DNSBetaName:      DNSBetaName,
		DNSMissingName:   DNSMissingName,
		DNSFailName:      DNSFailName,
		DNSTruncatedName: DNSTruncatedName,
		DNSAlphaIPv4:     DNSAlphaIPv4,
		DNSBetaIPv4:      DNSBetaIPv4,
		DNSAAAA:          DNSAAAA,
		DNSCNAME:         DNSCNAME,
		DNSNS:            DNSNS,
		DNSPTR:           DNSPTR,
		DNSMXHost:        DNSMXHost,
		DNSSubject:       DNSSubject,
		DNSTXT:           DNSTXT,
		DNSCAATag:        DNSCAATag,
		DNSCAAValue:      DNSCAAValue,
		DNSSOA:           DNSSOA,
		SMB2ServerGUID:   SMB2ServerGUID,
		SMB2Dialect:      SMB2Dialect,
		SMB2Security:     SMB2Security,
		NetBIOSName:      NetBIOSName,
		NetBIOSWorkgroup: NetBIOSWorkgroup,
		NetBIOSMAC:       NetBIOSMAC,
		OXIDEndpoint:     OXIDEndpoint,
	}}
	fail := func(err error) (*Fixture, error) {
		f.Close()
		return nil, err
	}
	tcpService := func(handler func(net.Conn)) (int, error) {
		ln, err := net.Listen("tcp4", net.JoinHostPort(host, "0"))
		if err != nil {
			return 0, err
		}
		f.close = append(f.close, ln.Close)
		go acceptTCP(ln, handler)
		addr, ok := ln.Addr().(*net.TCPAddr)
		if !ok {
			return 0, fmt.Errorf("unexpected tcp listener address %T", ln.Addr())
		}
		return addr.Port, nil
	}
	udpService := func(handler func(*net.UDPConn, []byte, *net.UDPAddr)) (int, error) {
		pc, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.ParseIP(host), Port: 0})
		if err != nil {
			return 0, err
		}
		f.close = append(f.close, pc.Close)
		go serveUDP(pc, handler)
		addr, ok := pc.LocalAddr().(*net.UDPAddr)
		if !ok {
			return 0, fmt.Errorf("unexpected udp listener address %T", pc.LocalAddr())
		}
		return addr.Port, nil
	}
	var err error
	if f.Config.HTTPBannerPort, err = tcpService(writeOnceService([]byte(HTTPBanner))); err != nil {
		return fail(fmt.Errorf("start http banner: %w", err))
	}
	if f.Config.SSHBannerPort, err = tcpService(writeOnceService([]byte(SSHBanner))); err != nil {
		return fail(fmt.Errorf("start ssh banner: %w", err))
	}
	if f.Config.MySQLBannerPort, err = tcpService(writeOnceService(mysqlGreeting())); err != nil {
		return fail(fmt.Errorf("start mysql banner: %w", err))
	}
	if f.Config.RedisBannerPort, err = tcpService(writeOnceService([]byte(RedisBanner))); err != nil {
		return fail(fmt.Errorf("start redis banner: %w", err))
	}
	if f.Config.SMBPort, err = tcpService(handleSMBProbeConn); err != nil {
		return fail(fmt.Errorf("start smb: %w", err))
	}
	if f.Config.SMB1Port, err = tcpService(handleSMB1ProbeConn); err != nil {
		return fail(fmt.Errorf("start smb1: %w", err))
	}
	if f.Config.MS17VulnPort, err = tcpService(func(c net.Conn) { handleMS17Conn(c, 0xc0000205) }); err != nil {
		return fail(fmt.Errorf("start ms17 vulnerable: %w", err))
	}
	if f.Config.MS17PatchedPort, err = tcpService(func(c net.Conn) { handleMS17Conn(c, 0xc0000022) }); err != nil {
		return fail(fmt.Errorf("start ms17 patched: %w", err))
	}
	if f.Config.OXIDPort, err = tcpService(handleOXIDConn); err != nil {
		return fail(fmt.Errorf("start oxid: %w", err))
	}
	if f.Config.NetBIOSPort, err = udpService(handleNetBIOSDatagram); err != nil {
		return fail(fmt.Errorf("start netbios: %w", err))
	}
	if f.Config.UDPEchoPort, err = udpService(func(pc *net.UDPConn, data []byte, peer *net.UDPAddr) {
		_, _ = pc.WriteToUDP(append([]byte("echo:"), data...), peer)
	}); err != nil {
		return fail(fmt.Errorf("start udp echo: %w", err))
	}
	if f.Config.UDPSilentPort, err = udpService(func(*net.UDPConn, []byte, *net.UDPAddr) {}); err != nil {
		return fail(fmt.Errorf("start udp silent: %w", err))
	}
	dnsPort, dnsTCP, dnsUDP, err := listenTCPAndUDP(host)
	if err != nil {
		return fail(fmt.Errorf("start dns: %w", err))
	}
	f.Config.DNSPort = dnsPort
	f.close = append(f.close, dnsTCP.Close, dnsUDP.Close)
	go acceptTCP(dnsTCP, handleDNSTCPConn)
	go serveUDP(dnsUDP, handleDNSDatagram)
	closedPort, err := reserveClosedTCPPort(host)
	if err != nil {
		return fail(fmt.Errorf("reserve closed tcp port: %w", err))
	}
	f.Config.ClosedTCPPort = closedPort
	return f, nil
}

func reserveClosedTCPPort(host string) (int, error) {
	ln, err := net.Listen("tcp4", net.JoinHostPort(host, "0"))
	if err != nil {
		return 0, err
	}
	addr, ok := ln.Addr().(*net.TCPAddr)
	if !ok {
		_ = ln.Close()
		return 0, fmt.Errorf("unexpected tcp listener address %T", ln.Addr())
	}
	port := addr.Port
	if err := ln.Close(); err != nil {
		return 0, err
	}
	return port, nil
}

func acceptTCP(ln net.Listener, handler func(net.Conn)) {
	for {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		go func(c net.Conn) {
			defer c.Close()
			_ = c.SetDeadline(time.Now().Add(8 * time.Second))
			handler(c)
		}(conn)
	}
}

func serveUDP(pc *net.UDPConn, handler func(*net.UDPConn, []byte, *net.UDPAddr)) {
	buf := make([]byte, 65535)
	for {
		n, peer, err := pc.ReadFromUDP(buf)
		if err != nil {
			return
		}
		data := append([]byte(nil), buf[:n]...)
		go handler(pc, data, peer)
	}
}

func listenTCPAndUDP(host string) (int, *net.TCPListener, *net.UDPConn, error) {
	ip := net.ParseIP(host)
	var lastErr error
	for range 32 {
		ln, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: ip, Port: 0})
		if err != nil {
			return 0, nil, nil, err
		}
		addr, ok := ln.Addr().(*net.TCPAddr)
		if !ok {
			_ = ln.Close()
			return 0, nil, nil, fmt.Errorf("unexpected tcp listener address %T", ln.Addr())
		}
		port := addr.Port
		pc, err := net.ListenUDP("udp4", &net.UDPAddr{IP: ip, Port: port})
		if err == nil {
			return port, ln, pc, nil
		}
		lastErr = err
		_ = ln.Close()
	}
	return 0, nil, nil, lastErr
}

func writeOnceService(payload []byte) func(net.Conn) {
	return func(c net.Conn) {
		_ = c.SetWriteDeadline(time.Now().Add(time.Second))
		_, _ = c.Write(payload)
	}
}

func mysqlGreeting() []byte {
	payload := []byte{0x0a}
	payload = append(payload, []byte(MySQLVersion)...)
	payload = append(payload, 0)
	payload = binary.LittleEndian.AppendUint32(payload, 42)
	payload = append(payload, []byte("abcdefgh")...)
	payload = append(payload, 0)
	payload = binary.LittleEndian.AppendUint16(payload, 0xf7ff)
	payload = append(payload, 0x21)
	payload = binary.LittleEndian.AppendUint16(payload, 0x0002)
	payload = binary.LittleEndian.AppendUint16(payload, 0x81ff)
	payload = append(payload, 21)
	payload = append(payload, make([]byte, 10)...)
	payload = append(payload, []byte("mysql_native_password")...)
	payload = append(payload, 0, 0)
	packet := make([]byte, 4, 4+len(payload))
	packet[0] = byte(len(payload))
	packet[1] = byte(len(payload) >> 8)
	packet[2] = byte(len(payload) >> 16)
	packet[3] = 0
	return append(packet, payload...)
}

func readFull(r io.Reader, size int) ([]byte, error) {
	buf := make([]byte, size)
	_, err := io.ReadFull(r, buf)
	return buf, err
}

func readNetBIOSFrame(r io.Reader) ([]byte, error) {
	for {
		header, err := readFull(r, 4)
		if err != nil {
			return nil, err
		}
		length := int(header[1])<<16 | int(header[2])<<8 | int(header[3])
		if length <= 0 || length > 16*1024*1024 {
			return nil, errors.New("invalid netbios frame length")
		}
		payload, err := readFull(r, length)
		if err != nil {
			return nil, err
		}
		if header[0] == 0x85 {
			continue
		}
		if header[0] != 0x00 {
			return nil, fmt.Errorf("unexpected netbios frame type %d", header[0])
		}
		return payload, nil
	}
}

func writeNetBIOSFrame(w io.Writer, payload []byte) error {
	frame := make([]byte, 4+len(payload))
	frame[0] = 0
	frame[1] = byte(len(payload) >> 16)
	frame[2] = byte(len(payload) >> 8)
	frame[3] = byte(len(payload))
	copy(frame[4:], payload)
	_, err := w.Write(frame)
	return err
}

func smb1Header(command byte, status uint32, tid, uid, mid uint16) []byte {
	header := make([]byte, 32)
	copy(header, []byte{0xff, 'S', 'M', 'B'})
	header[4] = command
	header[5] = byte(status)
	header[6] = byte(status >> 8)
	header[7] = byte(status >> 16)
	header[8] = byte(status >> 24)
	header[9] = 0x18
	header[10] = 0x53
	header[11] = 0xc8
	binary.LittleEndian.PutUint16(header[24:], tid)
	binary.LittleEndian.PutUint16(header[28:], uid)
	binary.LittleEndian.PutUint16(header[30:], mid)
	return header
}

func smb1NegotiateResponse() []byte {
	header := smb1Header(0x72, 0, 0, 0, 0)
	params := make([]byte, 34)
	binary.LittleEndian.PutUint16(params[0:], 0)
	binary.LittleEndian.PutUint16(params[2:], 0x0001)
	binary.LittleEndian.PutUint16(params[4:], 50)
	binary.LittleEndian.PutUint16(params[6:], 0xffff)
	binary.LittleEndian.PutUint32(params[8:], 4356)
	binary.LittleEndian.PutUint32(params[12:], 0x00000004)
	binary.LittleEndian.PutUint32(params[16:], 0x00000000)
	binary.LittleEndian.PutUint32(params[18:], 0x00000004)
	copy(params[22:], filetimeBytes(1700000000))
	params[32] = 8
	challenge := []byte{1, 2, 3, 4, 5, 6, 7, 8}
	payload := make([]byte, 0, len(header)+1+len(params)+2+len(challenge))
	payload = append(payload, header...)
	payload = append(payload, 17)
	payload = append(payload, params...)
	payload = append(payload, 0, 0)
	payload = append(payload, challenge...)
	return payload
}

func filetimeBytes(unix int64) []byte {
	value := uint64(unix+11644473600) * 10000000
	out := make([]byte, 8)
	binary.LittleEndian.PutUint64(out, value)
	return out
}

func uuidBytes(text string) []byte {
	raw := make([]byte, 0, 16)
	clean := strings.ReplaceAll(text, "-", "")
	for i := 0; i+1 < len(clean); i += 2 {
		var b byte
		_, _ = fmt.Sscanf(clean[i:i+2], "%02x", &b)
		raw = append(raw, b)
	}
	if len(raw) != 16 {
		return make([]byte, 16)
	}
	out := make([]byte, 16)
	copy(out, raw)
	out[0], out[1], out[2], out[3] = raw[3], raw[2], raw[1], raw[0]
	out[4], out[5] = raw[5], raw[4]
	out[6], out[7] = raw[7], raw[6]
	copy(out[8:], raw[8:16])
	return out
}

func smb2NegotiateResponse() []byte {
	header := make([]byte, 64)
	copy(header, []byte{0xfe, 'S', 'M', 'B'})
	binary.LittleEndian.PutUint16(header[4:], 64)
	binary.LittleEndian.PutUint16(header[14:], 1)
	body := make([]byte, 64)
	binary.LittleEndian.PutUint16(body[0:], 65)
	binary.LittleEndian.PutUint16(body[2:], 1)
	binary.LittleEndian.PutUint16(body[4:], SMB2DialectID)
	guid := uuidBytes(SMB2ServerGUID)
	binary.LittleEndian.PutUint32(body[8:], binary.LittleEndian.Uint32(guid[0:4]))
	copy(body[8:24], guid)
	binary.LittleEndian.PutUint32(body[24:], 0x0000007f)
	binary.LittleEndian.PutUint32(body[28:], 1048576)
	binary.LittleEndian.PutUint32(body[32:], 1048576)
	binary.LittleEndian.PutUint32(body[36:], 1048576)
	copy(body[40:48], filetimeBytes(1700000000))
	copy(body[48:56], filetimeBytes(1699990000))
	security := []byte(SMB2Security)
	binary.LittleEndian.PutUint16(body[56:], uint16(64+64))
	binary.LittleEndian.PutUint16(body[58:], uint16(len(security)))
	payload := make([]byte, 0, len(header)+len(body)+len(security))
	payload = append(payload, header...)
	payload = append(payload, body...)
	payload = append(payload, security...)
	return payload
}

func handleSMBProbeConn(c net.Conn) {
	frame, err := readNetBIOSFrame(c)
	if err != nil {
		return
	}
	if len(frame) >= 4 && string(frame[:4]) == "\xfeSMB" {
		_ = writeNetBIOSFrame(c, smb2NegotiateResponse())
		return
	}
	if len(frame) >= 4 && string(frame[:4]) == "\xffSMB" {
		_ = writeNetBIOSFrame(c, smb1NegotiateResponse())
	}
}

func handleSMB1ProbeConn(c net.Conn) {
	frame, err := readNetBIOSFrame(c)
	if err != nil {
		return
	}
	if len(frame) >= 4 && string(frame[:4]) == "\xffSMB" {
		_ = writeNetBIOSFrame(c, smb1NegotiateResponse())
		return
	}
	_ = writeNetBIOSFrame(c, []byte("not-smb"))
}

func ntlmType2() []byte {
	blob := make([]byte, 64)
	copy(blob, "NTLMSSP\x00")
	binary.LittleEndian.PutUint32(blob[8:], 2)
	binary.LittleEndian.PutUint32(blob[12:], 0x00008208)
	binary.LittleEndian.PutUint32(blob[16:], 0x0100)
	copy(blob[60:], []byte{0x35, 0x82, 0x08, 0x82})
	return blob
}

func sessionSetupResponse(status uint32, uid uint16, blob []byte) []byte {
	header := smb1Header(0x73, status, 0, uid, 1)
	params := make([]byte, 8)
	binary.LittleEndian.PutUint16(params[6:], uint16(len(blob)))
	payload := make([]byte, 0, len(header)+1+len(params)+2+len(blob))
	payload = append(payload, header...)
	payload = append(payload, 4)
	payload = append(payload, params...)
	payload = append(payload, byte(len(blob)), byte(len(blob)>>8))
	payload = append(payload, blob...)
	return payload
}

func treeConnectResponse(uid, tid uint16) []byte {
	header := smb1Header(0x75, 0, tid, uid, 3)
	payload := make([]byte, 0, len(header)+10)
	payload = append(payload, header...)
	payload = append(payload, 3, 0xff, 0, 0, 0, 0, 0, 0, 0, 0)
	return payload
}

func simpleSMB1Response(command byte, status uint32, tid, uid, mid uint16) []byte {
	header := smb1Header(command, status, tid, uid, mid)
	payload := make([]byte, 0, len(header)+3)
	payload = append(payload, header...)
	payload = append(payload, 0, 0, 0)
	return payload
}

func handleMS17Conn(c net.Conn, peekStatus uint32) {
	negotiate, err := readNetBIOSFrame(c)
	if err != nil || len(negotiate) < 32 || string(negotiate[:4]) != "\xffSMB" {
		return
	}
	if err := writeNetBIOSFrame(c, smb1NegotiateResponse()); err != nil {
		return
	}
	sessionSetup1, err := readNetBIOSFrame(c)
	if err != nil || len(sessionSetup1) < 32 || string(sessionSetup1[:4]) != "\xffSMB" || sessionSetup1[4] != 0x73 {
		return
	}
	const uid = 0x1000
	if err := writeNetBIOSFrame(c, sessionSetupResponse(0xc0000016, uid, ntlmType2())); err != nil {
		return
	}
	sessionSetup2, err := readNetBIOSFrame(c)
	if err != nil || len(sessionSetup2) < 32 || string(sessionSetup2[:4]) != "\xffSMB" || sessionSetup2[4] != 0x73 {
		return
	}
	if err := writeNetBIOSFrame(c, sessionSetupResponse(0, uid, nil)); err != nil {
		return
	}
	treeConnect, err := readNetBIOSFrame(c)
	if err != nil || len(treeConnect) < 32 || string(treeConnect[:4]) != "\xffSMB" || treeConnect[4] != 0x75 {
		return
	}
	const tid = 0x2000
	if err := writeNetBIOSFrame(c, treeConnectResponse(uid, tid)); err != nil {
		return
	}
	peek, err := readNetBIOSFrame(c)
	if err != nil || len(peek) < 32 || string(peek[:4]) != "\xffSMB" || peek[4] != 0x25 {
		return
	}
	_ = writeNetBIOSFrame(c, simpleSMB1Response(0x25, peekStatus, tid, uid, 4))
}

func handleOXIDConn(c net.Conn) {
	header, err := readFull(c, 16)
	if err != nil {
		return
	}
	fragLen := int(binary.LittleEndian.Uint16(header[8:10]))
	if fragLen < 16 || fragLen > 65535 {
		return
	}
	if fragLen > 16 {
		if _, err := readFull(c, fragLen-16); err != nil {
			return
		}
	}
	ndr := uuidBytes("8a885d04-1ceb-11c9-9fe8-08002b104860")
	secAddr := []byte(OXIDEndpoint)
	body := make([]byte, 0, 64)
	body = binary.LittleEndian.AppendUint16(body, 5840)
	body = binary.LittleEndian.AppendUint16(body, 5840)
	body = binary.LittleEndian.AppendUint32(body, 0x12345678)
	body = binary.LittleEndian.AppendUint16(body, uint16(len(secAddr)))
	body = append(body, secAddr...)
	for len(body)%4 != 0 {
		body = append(body, 0)
	}
	body = binary.LittleEndian.AppendUint16(body, 0)
	body = binary.LittleEndian.AppendUint16(body, 0)
	body = append(body, ndr...)
	total := 16 + len(body)
	ack := make([]byte, 16)
	ack[0] = 5
	ack[2] = 0x0c
	ack[3] = 0x03
	ack[4] = 0x10
	binary.LittleEndian.PutUint16(ack[8:], uint16(total))
	binary.LittleEndian.PutUint32(ack[12:], 1)
	if _, err := c.Write(append(ack, body...)); err != nil {
		return
	}
	reqHeader, err := readFull(c, 16)
	if err != nil {
		return
	}
	aliveLen := int(binary.LittleEndian.Uint16(reqHeader[8:10]))
	if aliveLen < 16 || aliveLen > 65535 {
		return
	}
	if aliveLen > 16 {
		if _, err := readFull(c, aliveLen-16); err != nil {
			return
		}
	}
	resp := make([]byte, 24)
	resp[0] = 5
	resp[2] = 0x02
	resp[3] = 0x03
	resp[4] = 0x10
	binary.LittleEndian.PutUint16(resp[8:], 24)
	copy(resp[12:16], reqHeader[12:16])
	_, _ = c.Write(resp)
}

func handleNetBIOSDatagram(pc *net.UDPConn, query []byte, peer *net.UDPAddr) {
	if len(query) < 12 {
		return
	}
	qd := int(binary.BigEndian.Uint16(query[4:6]))
	offset := 12
	for range qd {
		_, next, err := decodeDNSName(query, offset)
		if err != nil || next+4 > len(query) {
			return
		}
		offset = next + 4
	}
	question := query[12:offset]
	rdlen := 1 + 2*18 + 6 + 6*4
	rdata := make([]byte, 0, rdlen)
	rdata = append(rdata, 2)
	rdata = append(rdata, encodeNetBIOSName(NetBIOSName, 0x00, 0x0400)...)
	rdata = append(rdata, encodeNetBIOSName(NetBIOSWorkgroup, 0x00, 0x8400)...)
	rdata = append(rdata, 0x02, 0x11, 0x22, 0x33, 0x44, 0x55)
	for i := range 6 {
		rdata = binary.BigEndian.AppendUint32(rdata, uint32(i*100))
	}
	flags := uint16(0x8400)
	tid := query[0:2]
	resp := make([]byte, 12)
	copy(resp[0:2], tid)
	binary.BigEndian.PutUint16(resp[2:], flags)
	binary.BigEndian.PutUint16(resp[4:], 1)
	binary.BigEndian.PutUint16(resp[6:], 1)
	resp = append(resp, question...)
	resp = append(resp, 0xc0, 0x0c)
	resp = binary.BigEndian.AppendUint16(resp, 0x0021)
	resp = binary.BigEndian.AppendUint16(resp, 1)
	resp = binary.BigEndian.AppendUint32(resp, 300)
	resp = binary.BigEndian.AppendUint16(resp, uint16(len(rdata)))
	resp = append(resp, rdata...)
	_, _ = pc.WriteToUDP(resp, peer)
}

func encodeNetBIOSName(name string, suffix byte, flags uint16) []byte {
	upper := strings.ToUpper(name)
	out := make([]byte, 18)
	for i := range 15 {
		if i < len(upper) {
			out[i] = upper[i]
		} else {
			out[i] = ' '
		}
	}
	out[15] = suffix
	binary.BigEndian.PutUint16(out[16:], flags)
	return out
}

func handleDNSTCPConn(c net.Conn) {
	header, err := readFull(c, 2)
	if err != nil {
		return
	}
	size := int(binary.BigEndian.Uint16(header))
	if size <= 0 || size > 65535 {
		return
	}
	query, err := readFull(c, size)
	if err != nil {
		return
	}
	response := buildDNSResponse(query, true)
	if len(response) == 0 {
		return
	}
	frame := make([]byte, 2+len(response))
	binary.BigEndian.PutUint16(frame[:2], uint16(len(response)))
	copy(frame[2:], response)
	_, _ = c.Write(frame)
}

func handleDNSDatagram(pc *net.UDPConn, query []byte, peer *net.UDPAddr) {
	response := buildDNSResponse(query, false)
	if len(response) == 0 {
		return
	}
	_, _ = pc.WriteToUDP(response, peer)
}

func decodeDNSName(buf []byte, offset int) (string, int, error) {
	labels := make([]string, 0, 4)
	pos := offset
	for {
		if pos >= len(buf) {
			return "", 0, io.ErrUnexpectedEOF
		}
		length := int(buf[pos])
		if length == 0 {
			pos++
			break
		}
		if length&0xc0 != 0 || pos+1+length > len(buf) {
			return "", 0, errors.New("invalid dns label")
		}
		labels = append(labels, string(buf[pos+1:pos+1+length]))
		pos += 1 + length
	}
	return strings.Join(labels, "."), pos, nil
}

func encodeDNSName(name string) []byte {
	out := make([]byte, 0, len(name)+2)
	for label := range strings.SplitSeq(strings.TrimSuffix(name, "."), ".") {
		if label == "" {
			continue
		}
		out = append(out, byte(len(label)))
		out = append(out, []byte(label)...)
	}
	return append(out, 0)
}

type dnsRecord struct {
	name  string
	rtype uint16
	ttl   uint32
	rdata []byte
}

func buildDNSResponse(query []byte, tcp bool) []byte {
	if len(query) < 12 {
		return nil
	}
	qd := int(binary.BigEndian.Uint16(query[4:6]))
	if qd != 1 {
		return nil
	}
	name, next, err := decodeDNSName(query, 12)
	if err != nil || next+4 > len(query) {
		return nil
	}
	qtype := binary.BigEndian.Uint16(query[next : next+2])
	qclass := binary.BigEndian.Uint16(query[next+2 : next+4])
	question := query[12 : next+4]
	lowerName := strings.ToLower(name)
	truncated := lowerName == DNSTruncatedName && !tcp
	rcode := 0
	records := []dnsRecord{}
	answerFromQuestion := true
	_ = qclass
	switch lowerName {
	case DNSMissingName:
		rcode = 3
	case DNSFailName:
		rcode = 2
	case DNSTruncatedName:
		if tcp {
			records = append(records, dnsRecord{name: name, rtype: 1, ttl: 120, rdata: []byte{10, 20, 30, 41}})
		}
	case DNSAlphaName, DNSBetaName:
		ip := net.ParseIP(DNSAlphaIPv4).To4()
		if lowerName == DNSBetaName {
			ip = net.ParseIP(DNSBetaIPv4).To4()
		}
		switch qtype {
		case 1:
			records = append(records, dnsRecord{name: name, rtype: 1, ttl: 3600, rdata: ip})
		case 28:
			records = append(records, dnsRecord{name: name, rtype: 28, ttl: 3600, rdata: net.ParseIP(DNSAAAA).To16()})
		case 5:
			records = append(records, dnsRecord{name: name, rtype: 5, ttl: 300, rdata: encodeDNSName(DNSCNAME)})
		case 2:
			records = append(records, dnsRecord{name: name, rtype: 2, ttl: 3600, rdata: encodeDNSName(DNSNS)})
		case 12:
			records = append(records, dnsRecord{name: name, rtype: 12, ttl: 300, rdata: encodeDNSName(DNSPTR)})
		case 15:
			rdata := binary.BigEndian.AppendUint16(nil, 10)
			rdata = append(rdata, encodeDNSName(DNSMXHost)...)
			records = append(records, dnsRecord{name: name, rtype: 15, ttl: 600, rdata: rdata})
		case 16:
			text := []byte(DNSTXT)
			rdata := append([]byte{byte(len(text))}, text...)
			records = append(records, dnsRecord{name: name, rtype: 16, ttl: 120, rdata: rdata})
		case 6:
			rdata := append([]byte{}, encodeDNSName(DNSNS)...)
			rdata = append(rdata, encodeDNSName("admin.recon.test")...)
			for _, number := range []uint32{2026122101, 3600, 600, 86400, 300} {
				rdata = binary.BigEndian.AppendUint32(rdata, number)
			}
			records = append(records, dnsRecord{name: name, rtype: 6, ttl: 3600, rdata: rdata})
		case 33:
			rdata := binary.BigEndian.AppendUint16(nil, 10)
			rdata = binary.BigEndian.AppendUint16(rdata, 20)
			rdata = binary.BigEndian.AppendUint16(rdata, 443)
			rdata = append(rdata, encodeDNSName(DNSSubject)...)
			records = append(records, dnsRecord{name: name, rtype: 33, ttl: 300, rdata: rdata})
		case 257:
			rdata := []byte{0, byte(len(DNSCAATag))}
			rdata = append(rdata, []byte(DNSCAATag)...)
			rdata = append(rdata, []byte(DNSCAAValue)...)
			records = append(records, dnsRecord{name: name, rtype: 257, ttl: 300, rdata: rdata})
		case 255:
			records = append(records,
				dnsRecord{name: name, rtype: 1, ttl: 3600, rdata: ip},
				dnsRecord{name: name, rtype: 28, ttl: 3600, rdata: net.ParseIP(DNSAAAA).To16()},
			)
			mxData := binary.BigEndian.AppendUint16(nil, 10)
			mxData = append(mxData, encodeDNSName(DNSMXHost)...)
			records = append(records, dnsRecord{name: name, rtype: 15, ttl: 600, rdata: mxData})
			txtData := []byte(DNSTXT)
			records = append(records, dnsRecord{name: name, rtype: 16, ttl: 120, rdata: append([]byte{byte(len(txtData))}, txtData...)})
		default:
			records = append(records, dnsRecord{name: name, rtype: 1, ttl: 60, rdata: ip})
		}
	default:
		records = append(records, dnsRecord{name: name, rtype: 1, ttl: 60, rdata: []byte{127, 0, 0, 1}})
	}
	_ = answerFromQuestion
	flags := uint16(0x8180) | uint16(rcode)
	if truncated {
		flags |= 0x0200
		records = nil
	}
	response := make([]byte, 12)
	copy(response[0:2], query[0:2])
	binary.BigEndian.PutUint16(response[2:], flags)
	binary.BigEndian.PutUint16(response[4:], 1)
	binary.BigEndian.PutUint16(response[6:], uint16(len(records)))
	response = append(response, question...)
	for _, rec := range records {
		nameBytes := encodeDNSName(rec.name)
		response = append(response, nameBytes...)
		response = binary.BigEndian.AppendUint16(response, rec.rtype)
		response = binary.BigEndian.AppendUint16(response, 1)
		response = binary.BigEndian.AppendUint32(response, rec.ttl)
		response = binary.BigEndian.AppendUint16(response, uint16(len(rec.rdata)))
		response = append(response, rec.rdata...)
	}
	return response
}
