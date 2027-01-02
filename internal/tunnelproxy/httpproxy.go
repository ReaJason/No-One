package tunnelproxy

import (
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"noone/internal/comm/mux"
	"noone/internal/comm/tunnel"
)

const proxyAuthRealmHeader = `Basic realm="noone-tunnel-proxy"`

type singleConnListener struct {
	addr     net.Addr
	ch       chan net.Conn
	closed   chan struct{}
	mu       sync.Mutex
	isClosed bool
}

func newSingleConnListener(addr net.Addr) *singleConnListener {
	return &singleConnListener{
		addr:   addr,
		ch:     make(chan net.Conn, singleConnQueueCapacity),
		closed: make(chan struct{}),
	}
}

func (l *singleConnListener) Accept() (net.Conn, error) {
	select {
	case c := <-l.ch:
		return c, nil
	case <-l.closed:
		return nil, net.ErrClosed
	}
}

func (l *singleConnListener) enqueue(c net.Conn) bool {
	l.mu.Lock()
	if l.isClosed {
		l.mu.Unlock()
		return false
	}
	select {
	case l.ch <- c:
		l.mu.Unlock()
		return true
	default:
		l.mu.Unlock()
		return false
	}
}

func (l *singleConnListener) Close() error {
	l.mu.Lock()
	if l.isClosed {
		l.mu.Unlock()
		return nil
	}
	l.isClosed = true
	close(l.closed)
	for {
		select {
		case c := <-l.ch:
			_ = c.Close()
		default:
			l.mu.Unlock()
			return nil
		}
	}
}

func (l *singleConnListener) Addr() net.Addr {
	return l.addr
}

func parseProxyBasicAuth(auth string) (username, password string, ok bool) {
	const prefix = "Basic "
	if len(auth) < len(prefix) || !strings.EqualFold(auth[:len(prefix)], prefix) {
		return "", "", false
	}
	encoded := strings.TrimSpace(auth[len(prefix):])
	if encoded == "" {
		return "", "", false
	}
	decoded, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return "", "", false
	}
	username, password, ok = strings.Cut(string(decoded), ":")
	if !ok {
		return "", "", false
	}
	return username, password, true
}

func (p *proxyInstance) handleHTTP(w http.ResponseWriter, r *http.Request) {
	if !p.trackGoroutine() {
		writePlainError(w, http.StatusServiceUnavailable, "proxy is stopping")
		return
	}
	defer p.wg.Done()

	cfg := p.config()
	if cfg.ProxyUsername != "" || cfg.ProxyPassword != "" {
		gotUser, gotPass, ok := parseProxyBasicAuth(r.Header.Get("Proxy-Authorization"))
		if !ok || !constantTimeCredentialsMatch([]byte(gotUser), []byte(gotPass), cfg.ProxyUsername, cfg.ProxyPassword) {
			p.failedDials.Add(1)
			p.recordError("http proxy authentication required")
			w.Header().Set("Proxy-Authenticate", proxyAuthRealmHeader)
			writePlainError(w, http.StatusProxyAuthRequired, "proxy authentication required")
			return
		}
	}

	if r.Method == http.MethodConnect {
		p.handleHTTPConnect(w, r)
		return
	}
	p.handleHTTPForward(w, r)
}

func (p *proxyInstance) handleHTTPConnect(w http.ResponseWriter, r *http.Request) {
	authority := r.Host
	if authority == "" {
		authority = r.URL.Host
	}
	host, port, family, err := parseConnectAuthority(authority)
	if err != nil {
		p.failedDials.Add(1)
		p.recordError(err.Error())
		writePlainError(w, http.StatusBadRequest, err.Error())
		return
	}

	rt := p.currentRuntime()
	if rt == nil {
		writePlainError(w, http.StatusServiceUnavailable, "proxy runtime unavailable")
		return
	}

	upstream, err := rt.dialTunnel(r.Context(), host, port, family)
	if err != nil {
		writePlainError(w, tunnel.HTTPStatusCode(err), err.Error())
		return
	}
	defer upstream.Close()

	hj, ok := w.(http.Hijacker)
	if !ok {
		writePlainError(w, http.StatusInternalServerError, "http hijacking not supported")
		return
	}
	clientConn, rw, err := hj.Hijack()
	if err != nil {
		p.recordError(fmt.Sprintf("http connect hijack failed: %v", err))
		return
	}
	defer clientConn.Close()

	_ = clientConn.SetDeadline(time.Time{})

	if _, err := io.WriteString(clientConn, "HTTP/1.1 200 Connection Established\r\n\r\n"); err != nil {
		p.recordError(fmt.Sprintf("http connect 200 write failed: %v", err))
		return
	}

	if buffered := rw.Reader.Buffered(); buffered > 0 {
		pre := make([]byte, buffered)
		if _, err := io.ReadFull(rw.Reader, pre); err != nil {
			p.recordError(fmt.Sprintf("http connect drain buffered bytes: %v", err))
			return
		}
		if _, err := upstream.Write(pre); err != nil {
			p.recordError(fmt.Sprintf("http connect forward buffered bytes: %v", err))
			return
		}
	}

	relayBidirectional(clientConn, upstream)
}

func (p *proxyInstance) handleHTTPForward(w http.ResponseWriter, r *http.Request) {
	scheme := strings.ToLower(strings.TrimSpace(r.URL.Scheme))
	if scheme != "http" && scheme != "ws" {
		errMsg := fmt.Sprintf("unsupported proxy request scheme %q: expected http:// absolute URI", r.URL.Scheme)
		p.failedDials.Add(1)
		p.recordError(errMsg)
		writePlainError(w, http.StatusBadRequest, errMsg)
		return
	}
	if strings.TrimSpace(r.URL.Host) == "" {
		errMsg := "missing target host in absolute URI"
		p.failedDials.Add(1)
		p.recordError(errMsg)
		writePlainError(w, http.StatusBadRequest, errMsg)
		return
	}
	if err := validateHTTPTargetHost(r.URL.Host); err != nil {
		p.failedDials.Add(1)
		p.recordError(err.Error())
		writePlainError(w, http.StatusBadRequest, err.Error())
		return
	}

	rt := p.currentRuntime()
	if rt == nil {
		writePlainError(w, http.StatusServiceUnavailable, "proxy runtime unavailable")
		return
	}

	upgradeProto := strings.TrimSpace(r.Header.Get("Upgrade"))
	isUpgrade := upgradeProto != "" && hasConnectionToken(r.Header, "upgrade")

	outReq := r.Clone(r.Context())
	outReq.RequestURI = ""
	outReq.URL.Scheme = "http"
	if outReq.Host == "" {
		outReq.Host = outReq.URL.Host
	}
	stripHopByHopHeaders(outReq.Header, isUpgrade)
	if isUpgrade {
		outReq.Header.Set("Connection", "Upgrade")
		outReq.Header.Set("Upgrade", upgradeProto)
	}

	// Call RoundTrip directly so redirects are never followed (equivalent to http.ErrUseLastResponse)
	// and 101 Switching Protocols responses return a writable resp.Body.
	resp, err := rt.transport.RoundTrip(outReq)
	if err != nil {
		p.recordError(err.Error())
		writePlainError(w, tunnel.HTTPStatusCode(err), err.Error())
		return
	}
	defer resp.Body.Close()

	if isUpgrade && resp.StatusCode == http.StatusSwitchingProtocols {
		p.handleHTTPUpgrade(w, resp)
		return
	}

	copyResponseHeaders(w.Header(), resp.Header)
	w.WriteHeader(resp.StatusCode)

	flusher, _ := w.(http.Flusher)
	bufPtr, ok := relayBufPool.Get().(*[]byte)
	if !ok {
		b := make([]byte, 32*1024)
		bufPtr = &b
	}
	defer relayBufPool.Put(bufPtr)
	buf := *bufPtr

	for {
		n, rErr := resp.Body.Read(buf)
		if n > 0 {
			if _, wErr := w.Write(buf[:n]); wErr != nil {
				return
			}
			if flusher != nil {
				flusher.Flush()
			}
		}
		if rErr != nil {
			if !errors.Is(rErr, io.EOF) {
				p.recordError(rErr.Error())
			}
			return
		}
	}
}

func (p *proxyInstance) handleHTTPUpgrade(w http.ResponseWriter, resp *http.Response) {
	upRW, ok := resp.Body.(io.ReadWriteCloser)
	if !ok {
		errMsg := "upstream 101 response body does not implement io.ReadWriteCloser"
		p.recordError(errMsg)
		writePlainError(w, http.StatusBadGateway, errMsg)
		return
	}

	hj, ok := w.(http.Hijacker)
	if !ok {
		writePlainError(w, http.StatusInternalServerError, "http hijacking not supported")
		return
	}
	clientConn, rw, err := hj.Hijack()
	if err != nil {
		p.recordError(fmt.Sprintf("http 101 upgrade hijack failed: %v", err))
		return
	}
	defer clientConn.Close()

	_ = clientConn.SetDeadline(time.Time{})

	var hdrBuf bytes.Buffer
	statusText := http.StatusText(resp.StatusCode)
	if statusText == "" {
		statusText = "Switching Protocols"
	}
	fmt.Fprintf(&hdrBuf, "HTTP/1.1 %d %s\r\n", resp.StatusCode, statusText)
	for k, vals := range resp.Header {
		if isProxyOnlyHeader(k) {
			continue
		}
		for _, v := range vals {
			fmt.Fprintf(&hdrBuf, "%s: %s\r\n", k, v)
		}
	}
	hdrBuf.WriteString("\r\n")

	if _, err := clientConn.Write(hdrBuf.Bytes()); err != nil {
		p.recordError(fmt.Sprintf("http 101 upgrade write headers failed: %v", err))
		return
	}

	if buffered := rw.Reader.Buffered(); buffered > 0 {
		pre := make([]byte, buffered)
		if _, err := io.ReadFull(rw.Reader, pre); err != nil {
			p.recordError(fmt.Sprintf("http 101 upgrade drain buffered bytes: %v", err))
			return
		}
		if _, err := upRW.Write(pre); err != nil {
			p.recordError(fmt.Sprintf("http 101 upgrade forward buffered bytes: %v", err))
			return
		}
	}

	relayBidirectional(clientConn, upRW)
}

func parseConnectAuthority(authority string) (host string, port uint16, family uint8, err error) {
	h, portStr, splitErr := net.SplitHostPort(authority)
	if splitErr != nil {
		return "", 0, 0, fmt.Errorf("invalid CONNECT authority %q: %w", authority, splitErr)
	}
	if vErr := mux.ValidateTunnelHost(h); vErr != nil {
		return "", 0, 0, fmt.Errorf("invalid CONNECT host %q: %w", h, vErr)
	}
	portNum, convErr := strconv.Atoi(portStr)
	if convErr != nil || portNum < 1 || portNum > 65535 {
		return "", 0, 0, fmt.Errorf("invalid CONNECT port %q", portStr)
	}
	family = mux.FamilyAny
	if ip := net.ParseIP(h); ip != nil {
		if ip.To4() != nil {
			family = mux.FamilyIPv4
		} else {
			family = mux.FamilyIPv6
		}
	}
	return h, uint16(portNum), family, nil
}

func validateHTTPTargetHost(hostPort string) error {
	host := hostPort
	if strings.Contains(hostPort, ":") {
		if h, pStr, err := net.SplitHostPort(hostPort); err == nil {
			pNum, convErr := strconv.Atoi(pStr)
			if convErr != nil || pNum < 1 || pNum > 65535 {
				return fmt.Errorf("invalid target port %q", pStr)
			}
			host = h
		} else if strings.HasPrefix(hostPort, "[") && strings.HasSuffix(hostPort, "]") {
			host = hostPort[1 : len(hostPort)-1]
		}
	}
	return mux.ValidateTunnelHost(host)
}

func writePlainError(w http.ResponseWriter, status int, msg string) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(status)
	_, _ = io.WriteString(w, msg+"\n")
}

var hopByHopHeaders = []string{
	"Connection",
	"Keep-Alive",
	"Proxy-Authenticate",
	"Proxy-Authorization",
	"Proxy-Connection",
	"Te",
	"Trailer",
	"Transfer-Encoding",
	"Upgrade",
}

func hasConnectionToken(h http.Header, token string) bool {
	for _, v := range h.Values("Connection") {
		for part := range strings.SplitSeq(v, ",") {
			if strings.EqualFold(strings.TrimSpace(part), token) {
				return true
			}
		}
	}
	return false
}

func stripHopByHopHeaders(h http.Header, preserveUpgrade bool) {
	for _, v := range h.Values("Connection") {
		for field := range strings.SplitSeq(v, ",") {
			name := strings.TrimSpace(field)
			if name == "" {
				continue
			}
			if preserveUpgrade && strings.EqualFold(name, "Upgrade") {
				continue
			}
			h.Del(name)
		}
	}
	for _, k := range hopByHopHeaders {
		if preserveUpgrade && (k == "Connection" || k == "Upgrade") {
			continue
		}
		h.Del(k)
	}
	for k := range h {
		if strings.EqualFold(k, "Proxy-Authorization") ||
			strings.EqualFold(k, "Proxy-Authenticate") ||
			strings.EqualFold(k, "Proxy-Connection") {
			delete(h, k)
		}
	}
}

func copyResponseHeaders(dst, src http.Header) {
	connTokens := make(map[string]struct{})
	for _, v := range src.Values("Connection") {
		for field := range strings.SplitSeq(v, ",") {
			name := strings.TrimSpace(field)
			if name != "" {
				connTokens[http.CanonicalHeaderKey(name)] = struct{}{}
			}
		}
	}
	hopSet := make(map[string]struct{}, len(hopByHopHeaders))
	for _, k := range hopByHopHeaders {
		hopSet[http.CanonicalHeaderKey(k)] = struct{}{}
	}
	for k, vals := range src {
		ck := http.CanonicalHeaderKey(k)
		if _, isHop := hopSet[ck]; isHop {
			continue
		}
		if _, isConn := connTokens[ck]; isConn {
			continue
		}
		for _, v := range vals {
			dst.Add(k, v)
		}
	}
}

func isProxyOnlyHeader(k string) bool {
	switch http.CanonicalHeaderKey(k) {
	case "Proxy-Connection", "Proxy-Authenticate", "Proxy-Authorization":
		return true
	default:
		return false
	}
}
