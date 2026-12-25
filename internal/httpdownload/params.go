package httpdownload

import (
	"encoding/hex"
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"
	"unicode"
)

type HeaderEntry struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

type Params struct {
	Action             string
	TaskID             string
	URL                string
	DestPath           string
	Overwrite          bool
	CreateParents      bool
	Headers            string
	HeaderEntries      []HeaderEntry
	FollowRedirects    bool
	MaxRedirects       int
	ConnectTimeoutMS   int
	ReadTimeoutMS      int
	VerifyTLS          bool
	ProxyURL           string
	ProxyUsername      string
	ProxyPassword      string
	MaxBytes           int64
	ExpectedSHA256     string
	Resume             bool
	Restart            bool
	ResumeETag         string
	ResumeLastModified string
	ExpectedTotalBytes int64
	SliceBytes         int64
	SliceMS            int
	AllowedRoots       []string
}

func DefaultParams() Params {
	return Params{
		Action:           ActionStart,
		FollowRedirects:  true,
		MaxRedirects:     DefaultMaxRedirects,
		ConnectTimeoutMS: DefaultConnectMS,
		ReadTimeoutMS:    DefaultReadMS,
		VerifyTLS:        true,
		SliceBytes:       DefaultSliceBytes,
		SliceMS:          DefaultSliceMS,
	}
}

func ParseArgs(raw map[string]string, pathOS string) (Params, error) {
	params := DefaultParams()
	params.Action = firstNonEmpty(strings.ToLower(strings.TrimSpace(raw["action"])), ActionStart)
	params.TaskID = strings.TrimSpace(raw["task_id"])
	params.URL = raw["url"]
	params.DestPath = raw["dest_path"]
	params.ProxyURL = raw["proxy_url"]
	params.ProxyUsername = raw["proxy_username"]
	params.ProxyPassword = raw["proxy_password"]
	params.Headers = raw["headers"]
	params.ExpectedSHA256 = strings.ToLower(strings.TrimSpace(raw["expected_sha256"]))
	params.ResumeETag = raw["resume_etag"]
	params.ResumeLastModified = raw["resume_last_modified"]

	var err error
	if params.Overwrite, err = parseBoolArg(raw, "overwrite", false); err != nil {
		return Params{}, err
	}
	if params.CreateParents, err = parseBoolArg(raw, "create_parents", false); err != nil {
		return Params{}, err
	}
	if params.FollowRedirects, err = parseBoolArg(raw, "follow_redirects", true); err != nil {
		return Params{}, err
	}
	if params.VerifyTLS, err = parseBoolArg(raw, "verify_tls", true); err != nil {
		return Params{}, err
	}
	if params.Resume, err = parseBoolArg(raw, "resume", false); err != nil {
		return Params{}, err
	}
	if params.Restart, err = parseBoolArg(raw, "restart", false); err != nil {
		return Params{}, err
	}
	if params.MaxRedirects, err = parseIntArg(raw, "max_redirects", DefaultMaxRedirects, 0, MaxRedirects); err != nil {
		return Params{}, err
	}
	if params.ConnectTimeoutMS, err = parseIntArg(raw, "connect_timeout_ms", DefaultConnectMS, MinTimeoutMS, MaxTimeoutMS); err != nil {
		return Params{}, err
	}
	if params.ReadTimeoutMS, err = parseIntArg(raw, "read_timeout_ms", DefaultReadMS, MinTimeoutMS, MaxTimeoutMS); err != nil {
		return Params{}, err
	}
	if params.MaxBytes, err = parseInt64Arg(raw, "max_bytes", 0, 0, MaxSafeInteger); err != nil {
		return Params{}, err
	}
	if params.ExpectedTotalBytes, err = parseInt64Arg(raw, "expected_total_bytes", 0, 0, MaxSafeInteger); err != nil {
		return Params{}, err
	}
	if params.SliceBytes, err = parseInt64Arg(raw, "slice_bytes", DefaultSliceBytes, 1, 64*1024*1024); err != nil {
		return Params{}, err
	}
	if params.SliceMS, err = parseIntArg(raw, "slice_ms", DefaultSliceMS, 1, MaxTimeoutMS); err != nil {
		return Params{}, err
	}

	isWindows := PathOSIsWindows(pathOS)
	params.AllowedRoots, err = ParseAllowedRootsForOS(raw["allowed_roots"], isWindows)
	if err != nil {
		return Params{}, err
	}
	validated, err := ValidateForOS(params, isWindows)
	if err != nil {
		return Params{}, err
	}
	return validated, nil
}

func ValidateForOS(params Params, isWindows bool) (Params, error) {
	switch params.Action {
	case ActionStart, ActionProbe, ActionStatus, ActionCancel, ActionList:
	default:
		return Params{}, Errorf(CodeInvalidArgument, "unsupported action %q", params.Action)
	}
	if params.TaskID != "" && !ValidTaskID(params.TaskID) {
		return Params{}, NewError(CodeInvalidArgument, "task_id must match [A-Za-z0-9_-]{1,64}")
	}
	switch params.Action {
	case ActionStart:
		if params.TaskID != "" {
			if err := ValidateTaskID(params.TaskID); err != nil {
				return Params{}, err
			}
		}
	case ActionStatus, ActionCancel:
		if params.TaskID == "" {
			return Params{}, NewError(CodeInvalidArgument, "task_id is required")
		}
		if err := ValidateDestPathForOS(params.DestPath, isWindows); err != nil {
			return Params{}, err
		}
	}

	if params.Action == ActionStart || params.Action == ActionProbe {
		if err := ValidateURL(params.URL); err != nil {
			return Params{}, err
		}
		entries, err := ValidateHeaders(params.Headers)
		if err != nil {
			return Params{}, err
		}
		params.HeaderEntries = entries
		if err := ValidateProxy(params.ProxyURL, params.ProxyUsername, params.ProxyPassword); err != nil {
			return Params{}, err
		}
		if err := ValidateAllowedRootsForOS(params.AllowedRoots, isWindows); err != nil {
			return Params{}, err
		}
	}
	if params.Action == ActionStart {
		if err := ValidateDestPathForOS(params.DestPath, isWindows); err != nil {
			return Params{}, err
		}
		if err := ValidateDestAllowedRootsForOS(params.DestPath, params.AllowedRoots, isWindows); err != nil {
			return Params{}, err
		}
		if err := ValidateSHA256(params.ExpectedSHA256); err != nil {
			return Params{}, err
		}
		if params.MaxBytes < 0 || params.MaxBytes > MaxSafeInteger {
			return Params{}, NewError(CodeInvalidArgument, "max_bytes must be between 0 and 2^53-1")
		}
		if params.SliceBytes <= 0 || params.SliceBytes > 64*1024*1024 || params.SliceMS <= 0 || params.SliceMS > MaxTimeoutMS {
			return Params{}, NewError(CodeInvalidArgument, "invalid slice configuration")
		}
		if params.Resume && params.Restart {
			return Params{}, NewError(CodeInvalidArgument, "resume and restart cannot both be enabled")
		}
	}
	return params, nil
}

func Validate(params Params, pathOS string) (Params, error) {
	return ValidateForOS(params, PathOSIsWindows(pathOS))
}

func ValidateTaskID(taskID string) error {
	if !ValidTaskID(taskID) {
		return NewError(CodeInvalidArgument, "task_id must match [A-Za-z0-9_-]{1,64}")
	}
	return nil
}

func ValidateURL(raw string) error {
	if raw == "" {
		return NewError(CodeInvalidArgument, "url is required")
	}
	if len(raw) > MaxURLBytes {
		return NewError(CodeInvalidArgument, "url exceeds 8192 bytes")
	}
	for _, ch := range raw {
		if unicode.IsControl(ch) || unicode.IsSpace(ch) {
			return NewError(CodeInvalidArgument, "url contains control characters or whitespace")
		}
	}
	parsed, err := url.Parse(raw)
	if err != nil {
		return Errorf(CodeInvalidArgument, "invalid URL: %v", err)
	}
	scheme := strings.ToLower(parsed.Scheme)
	if scheme != "http" && scheme != "https" {
		return Errorf(CodeInvalidArgument, "unsupported URL scheme %q", parsed.Scheme)
	}
	if parsed.Host == "" || parsed.Hostname() == "" {
		return NewError(CodeInvalidArgument, "URL host is required")
	}
	if parsed.User != nil {
		return NewError(CodeInvalidArgument, "URL userinfo is not supported")
	}
	if parsed.Opaque != "" {
		return NewError(CodeInvalidArgument, "opaque URL is not supported")
	}
	if parsed.Port() != "" {
		port, parseErr := strconv.Atoi(parsed.Port())
		if parseErr != nil || port < 1 || port > 65535 {
			return NewError(CodeInvalidArgument, "URL port must be between 1 and 65535")
		}
	}
	return nil
}

var reservedHeaderNames = map[string]bool{
	"host":                true,
	"range":               true,
	"if-range":            true,
	"accept-encoding":     true,
	"proxy-authorization": true,
	"proxy-connection":    true,
	"connection":          true,
	"content-length":      true,
	"transfer-encoding":   true,
	"expect":              true,
	"te":                  true,
	"upgrade":             true,
}

func ValidateHeaders(raw string) ([]HeaderEntry, error) {
	if raw == "" {
		return nil, nil
	}
	if len(raw) > MaxHeaderBytes {
		return nil, NewError(CodeInvalidArgument, "headers exceed 64 KiB")
	}
	normalized := strings.ReplaceAll(raw, "\r\n", "\n")
	if strings.ContainsRune(normalized, '\r') {
		return nil, NewError(CodeInvalidArgument, "headers contain a bare carriage return")
	}
	lines := strings.Split(normalized, "\n")
	entries := make([]HeaderEntry, 0, len(lines))
	for _, line := range lines {
		if line == "" {
			continue
		}
		if len(entries) >= MaxHeaderLines {
			return nil, NewError(CodeInvalidArgument, "headers exceed 128 lines")
		}
		colon := strings.IndexByte(line, ':')
		if colon <= 0 {
			return nil, Errorf(CodeInvalidArgument, "invalid header line %q", line)
		}
		name := strings.TrimSpace(line[:colon])
		value := strings.TrimSpace(line[colon+1:])
		if !validHeaderName(name) {
			return nil, Errorf(CodeInvalidArgument, "invalid header name %q", name)
		}
		if reservedHeaderNames[strings.ToLower(name)] {
			return nil, Errorf(CodeInvalidArgument, "header %q is reserved", name)
		}
		if containsHeaderControl(value) {
			return nil, Errorf(CodeInvalidArgument, "header %q contains control characters", name)
		}
		entries = append(entries, HeaderEntry{Name: name, Value: value})
	}
	return entries, nil
}

func validHeaderName(name string) bool {
	if name == "" {
		return false
	}
	const separators = "()<>@,;:\\\"/[]?={} \t"
	for _, ch := range name {
		if ch < 0x21 || ch > 0x7e || strings.ContainsRune(separators, ch) {
			return false
		}
	}
	return true
}

func containsHeaderControl(value string) bool {
	for _, ch := range value {
		if ch == '\t' {
			continue
		}
		if unicode.IsControl(ch) {
			return true
		}
	}
	return false
}

func ValidateProxy(rawURL, username, password string) error {
	if rawURL == "" {
		return nil
	}
	if len(rawURL) > MaxURLBytes {
		return NewError(CodeInvalidArgument, "proxy_url exceeds 8192 bytes")
	}
	for _, ch := range rawURL {
		if unicode.IsControl(ch) || unicode.IsSpace(ch) {
			return NewError(CodeInvalidArgument, "proxy_url contains control characters or whitespace")
		}
	}
	parsed, err := url.Parse(rawURL)
	if err != nil {
		return Errorf(CodeInvalidArgument, "invalid proxy_url: %v", err)
	}
	if !strings.EqualFold(parsed.Scheme, "http") {
		return NewError(CodeInvalidArgument, "proxy_url must use http://")
	}
	if parsed.Hostname() == "" {
		return NewError(CodeInvalidArgument, "proxy_url host is required")
	}
	if parsed.User != nil {
		return NewError(CodeInvalidArgument, "proxy_url userinfo is not supported; use proxy_username and proxy_password")
	}
	if parsed.Path != "" && parsed.Path != "/" {
		return NewError(CodeInvalidArgument, "proxy_url must not contain a path")
	}
	if parsed.RawQuery != "" || parsed.Fragment != "" {
		return NewError(CodeInvalidArgument, "proxy_url must not contain query or fragment")
	}
	port := parsed.Port()
	if port == "" {
		return NewError(CodeInvalidArgument, "proxy_url requires an explicit port")
	}
	portNum, err := strconv.Atoi(port)
	if err != nil || portNum < 1 || portNum > 65535 {
		return NewError(CodeInvalidArgument, "proxy_url port must be between 1 and 65535")
	}
	if strings.ContainsAny(username, "\r\n") || strings.ContainsAny(password, "\r\n") {
		return NewError(CodeInvalidArgument, "proxy credentials contain CR or LF")
	}
	return nil
}

func ValidateSHA256(raw string) error {
	if raw == "" {
		return nil
	}
	if len(raw) != 64 {
		return NewError(CodeInvalidArgument, "expected_sha256 must contain 64 hexadecimal characters")
	}
	if _, err := hex.DecodeString(raw); err != nil {
		return NewError(CodeInvalidArgument, "expected_sha256 must contain 64 hexadecimal characters")
	}
	return nil
}

func parseBoolArg(raw map[string]string, key string, def bool) (bool, error) {
	value, ok := raw[key]
	if !ok || strings.TrimSpace(value) == "" {
		return def, nil
	}
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "1", "true":
		return true, nil
	case "0", "false":
		return false, nil
	default:
		return false, Errorf(CodeInvalidArgument, "%s must be a boolean", key)
	}
}

func parseIntArg(raw map[string]string, key string, def, minValue, maxValue int) (int, error) {
	value := strings.TrimSpace(raw[key])
	if value == "" {
		return def, nil
	}
	number, err := strconv.Atoi(value)
	if err != nil || number < minValue || number > maxValue {
		return 0, Errorf(CodeInvalidArgument, "%s must be an integer between %d and %d", key, minValue, maxValue)
	}
	return number, nil
}

func parseInt64Arg(raw map[string]string, key string, def, minValue, maxValue int64) (int64, error) {
	value := strings.TrimSpace(raw[key])
	if value == "" {
		return def, nil
	}
	number, err := strconv.ParseInt(value, 10, 64)
	if err != nil || number < minValue || number > maxValue {
		return 0, Errorf(CodeInvalidArgument, "%s must be an integer between %d and %d", key, minValue, maxValue)
	}
	return number, nil
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return strings.TrimSpace(value)
		}
	}
	return ""
}

func (p Params) HeaderMap() map[string]string {
	out := make(map[string]string, len(p.HeaderEntries))
	for _, entry := range p.HeaderEntries {
		out[entry.Name] = entry.Value
	}
	return out
}

func ValidateDestAllowedRootsForOS(destPath string, roots []string, isWindows bool) error {
	if len(roots) == 0 {
		return nil
	}
	if !PathWithinAnyRoot(destPath, roots, isWindows) {
		return Errorf(CodePathOutsideRoots, "destination path %q is outside allowed_roots", destPath)
	}
	return nil
}

func ParseAllowedRoots(raw, pathOS string) ([]string, error) {
	return ParseAllowedRootsForOS(raw, PathOSIsWindows(pathOS))
}

func ParseAllowedRootsForOS(raw string, isWindows bool) ([]string, error) {
	raw = strings.ReplaceAll(raw, "\r\n", "\n")
	if strings.ContainsRune(raw, '\r') {
		return nil, NewError(CodeInvalidArgument, "allowed_roots contains a bare carriage return")
	}
	out := []string{}
	for line := range strings.SplitSeq(raw, "\n") {
		root := strings.TrimSpace(line)
		if root == "" {
			continue
		}
		if len(root) > MaxPathBytes {
			return nil, NewError(CodeInvalidArgument, "allowed_roots path exceeds 4096 bytes")
		}
		if _, ok := normalizeComparablePath(root, isWindows); !ok {
			return nil, Errorf(CodeInvalidArgument, "allowed root %q is not a valid absolute path", root)
		}
		out = append(out, root)
	}
	return out, nil
}

func ValidateAllowedRoots(roots []string, pathOS string) error {
	return ValidateAllowedRootsForOS(roots, PathOSIsWindows(pathOS))
}

func ValidateAllowedRootsForOS(roots []string, isWindows bool) error {
	for _, root := range roots {
		if len(root) > MaxPathBytes {
			return Errorf(CodeInvalidArgument, "allowed root %q exceeds 4096 bytes", root)
		}
		if _, ok := normalizeComparablePath(root, isWindows); !ok {
			return Errorf(CodeInvalidArgument, "allowed root %q is invalid", root)
		}
	}
	return nil
}

func HeaderLines(entries []HeaderEntry) string {
	var builder strings.Builder
	for i, entry := range entries {
		if i > 0 {
			builder.WriteByte('\n')
		}
		builder.WriteString(entry.Name)
		builder.WriteString(": ")
		builder.WriteString(entry.Value)
	}
	return builder.String()
}

func NormalizeSHA256(raw string) string {
	return strings.ToLower(strings.TrimSpace(raw))
}

func NormalizeProxyURL(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", nil
	}
	parsed, err := url.Parse(raw)
	if err != nil {
		return "", err
	}
	host := parsed.Hostname()
	port := parsed.Port()
	if host == "" || port == "" {
		return "", fmt.Errorf("proxy host and port are required")
	}
	return "http://" + net.JoinHostPort(host, port), nil
}

func (p Params) Clone() Params {
	out := p
	out.HeaderEntries = append([]HeaderEntry(nil), p.HeaderEntries...)
	out.AllowedRoots = append([]string(nil), p.AllowedRoots...)
	return out
}

func (p Params) ToArgs() map[string]string {
	return map[string]string{
		"action":               p.Action,
		"task_id":              p.TaskID,
		"url":                  p.URL,
		"dest_path":            p.DestPath,
		"overwrite":            BoolArg(p.Overwrite),
		"create_parents":       BoolArg(p.CreateParents),
		"headers":              HeaderLines(p.HeaderEntries),
		"follow_redirects":     BoolArg(p.FollowRedirects),
		"max_redirects":        strconv.Itoa(p.MaxRedirects),
		"connect_timeout_ms":   strconv.Itoa(p.ConnectTimeoutMS),
		"read_timeout_ms":      strconv.Itoa(p.ReadTimeoutMS),
		"verify_tls":           BoolArg(p.VerifyTLS),
		"proxy_url":            p.ProxyURL,
		"proxy_username":       p.ProxyUsername,
		"proxy_password":       p.ProxyPassword,
		"max_bytes":            strconv.FormatInt(p.MaxBytes, 10),
		"expected_sha256":      p.ExpectedSHA256,
		"resume":               BoolArg(p.Resume),
		"restart":              BoolArg(p.Restart),
		"resume_etag":          p.ResumeETag,
		"resume_last_modified": p.ResumeLastModified,
		"expected_total_bytes": strconv.FormatInt(p.ExpectedTotalBytes, 10),
		"slice_bytes":          strconv.FormatInt(p.SliceBytes, 10),
		"slice_ms":             strconv.Itoa(p.SliceMS),
		"allowed_roots":        strings.Join(p.AllowedRoots, "\n"),
	}
}

func BoolArg(value bool) string {
	if value {
		return "1"
	}
	return "0"
}
