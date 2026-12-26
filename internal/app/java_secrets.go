package app

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode"

	"noone/internal/comm/ntlv"
	"noone/internal/javaexec"
	"noone/internal/store"
)

const (
	defaultJavaSecretsMaxItems = 500
	maxJavaSecretsMaxItems     = 2000
	defaultJavaRedisTimeoutMS  = 5000
	maxJavaRedisTimeoutMS      = 30000
)

var validJavaSecretCategories = map[string]bool{
	"env":           true,
	"config_center": true,
	"jwt":           true,
	"session":       true,
	"cloud_aksk":    true,
	"redis":         true,
}

type JavaSecretsScanInput struct {
	Categories []string `json:"categories,omitempty"`
	MaxItems   int      `json:"max_items,omitempty"`
	Filter     string   `json:"filter,omitempty"`
	TimeoutMS  uint32   `json:"timeout_ms,omitempty"`
}

type JavaSecretsScanData struct {
	OK                 bool                        `json:"ok"`
	TotalItems         int                         `json:"total_items"`
	MaxItems           int                         `json:"max_items"`
	Truncated          bool                        `json:"truncated"`
	Counts             map[string]int              `json:"counts"`
	Items              []map[string]any            `json:"items"`
	ByCategory         map[string][]map[string]any `json:"by_category"`
	RedisHandles       []map[string]any            `json:"redis_handles"`
	Warnings           []string                    `json:"warnings,omitempty"`
	DiscoveredContexts int                         `json:"discovered_contexts"`
	DiscoveredLoaders  int                         `json:"discovered_loaders"`
	DiscoveredBeans    int                         `json:"discovered_beans"`
}

type JavaRedisExecInput struct {
	RedisHandleID string   `json:"redis_handle_id,omitempty"`
	Host          string   `json:"host,omitempty"`
	Port          int      `json:"port,omitempty"`
	Username      string   `json:"username,omitempty"`
	Password      string   `json:"password,omitempty"`
	Database      int      `json:"database,omitempty"`
	SSL           bool     `json:"ssl,omitempty"`
	Command       string   `json:"command"`
	Args          []string `json:"args,omitempty"`
	TimeoutMS     uint32   `json:"timeout_ms,omitempty"`
}

type JavaRedisExecData struct {
	OK            bool     `json:"ok"`
	ReadOnly      bool     `json:"read_only"`
	ExecutionMode string   `json:"execution_mode,omitempty"`
	RedisHandleID string   `json:"redis_handle_id,omitempty"`
	Host          string   `json:"host,omitempty"`
	Port          int      `json:"port,omitempty"`
	Database      int      `json:"database"`
	Command       string   `json:"command"`
	Args          []string `json:"args,omitempty"`
	ReplyType     string   `json:"reply_type,omitempty"`
	Reply         any      `json:"reply,omitempty"`
	ReplyText     string   `json:"reply_text,omitempty"`
}

func normalizeSecretCategories(raw []string) ([]string, error) {
	if len(raw) == 0 {
		return []string{"env", "config_center", "jwt", "session", "cloud_aksk", "redis"}, nil
	}
	seen := make(map[string]bool, len(raw))
	out := make([]string, 0, len(raw))
	for _, item := range raw {
		for _, tok := range strings.FieldsFunc(item, func(r rune) bool {
			return r == ',' || unicode.IsSpace(r)
		}) {
			cat := strings.ToLower(strings.TrimSpace(tok))
			if cat == "" {
				continue
			}
			if !validJavaSecretCategories[cat] {
				return nil, &javaexec.Error{
					Code:    "invalid_argument",
					Message: fmt.Sprintf("unsupported secrets category %q (expected env, config_center, jwt, session, cloud_aksk, or redis)", cat),
				}
			}
			if !seen[cat] {
				seen[cat] = true
				out = append(out, cat)
			}
		}
	}
	if len(out) == 0 {
		return []string{"env", "config_center", "jwt", "session", "cloud_aksk", "redis"}, nil
	}
	return out, nil
}

// ParseJavaRedisCommand normalizes a Redis command string and optional explicit args.
// If args is empty and command contains whitespace, it splits shell-style tokens.
func ParseJavaRedisCommand(rawCommand string, rawArgs []string) (string, []string, error) {
	trimmed := strings.TrimSpace(rawCommand)
	if trimmed == "" {
		return "", nil, &javaexec.Error{Code: "invalid_argument", Message: "command is required"}
	}
	if len(rawArgs) > 0 {
		args := make([]string, len(rawArgs))
		copy(args, rawArgs)
		return strings.ToUpper(trimmed), args, nil
	}
	tokens, err := splitRedisCommandTokens(trimmed)
	if err != nil {
		return "", nil, err
	}
	if len(tokens) == 0 {
		return "", nil, &javaexec.Error{Code: "invalid_argument", Message: "command is required"}
	}
	return strings.ToUpper(tokens[0]), tokens[1:], nil
}

func splitRedisCommandTokens(line string) ([]string, error) {
	var tokens []string
	var cur strings.Builder
	inQuote := false
	var quoteChar rune
	hasToken := false
	runes := []rune(line)
	for i := 0; i < len(runes); i++ {
		r := runes[i]
		if inQuote {
			if r == '\\' && i+1 < len(runes) {
				i++
				cur.WriteRune(runes[i])
				continue
			}
			if r == quoteChar {
				inQuote = false
				continue
			}
			cur.WriteRune(r)
			continue
		}
		if r == '"' || r == '\'' {
			inQuote = true
			quoteChar = r
			hasToken = true
			continue
		}
		if unicode.IsSpace(r) {
			if hasToken {
				tokens = append(tokens, cur.String())
				cur.Reset()
				hasToken = false
			}
			continue
		}
		cur.WriteRune(r)
		hasToken = true
	}
	if inQuote {
		return nil, &javaexec.Error{Code: "invalid_argument", Message: "unterminated quote in redis command"}
	}
	if hasToken {
		tokens = append(tokens, cur.String())
	}
	return tokens, nil
}

// IsReadOnlyJavaRedisCommand checks the explicit read-only Redis command allowlist.
func IsReadOnlyJavaRedisCommand(cmd string, args []string) bool {
	upper := strings.ToUpper(strings.TrimSpace(cmd))
	switch upper {
	case "PING", "INFO", "DBSIZE", "TYPE", "TTL", "PTTL", "STRLEN",
		"EXISTS", "KEYS", "SCAN", "GET", "MGET", "HGET", "HGETALL",
		"HKEYS", "LRANGE", "LLEN", "SMEMBERS", "SCARD", "ZRANGE",
		"ZCARD", "OBJECT":
		return true
	case "CLIENT":
		return len(args) > 0 && strings.EqualFold(strings.TrimSpace(args[0]), "LIST")
	case "CONFIG":
		return len(args) > 0 && strings.EqualFold(strings.TrimSpace(args[0]), "GET")
	default:
		return false
	}
}

func (s *Service) HarvestJavaSecrets(ctx context.Context, actor Actor, siteID string, in JavaSecretsScanInput) (*JavaExecEnvelope, error) {
	actName := "java.code_exec.secrets.scan"
	if actor.Type == "mcp" {
		actName = "mcp.harvest_java_secrets"
	}
	authScope := s.buildActivityAuthScope(ctx, actor, siteID, ScopeCodeExecRead, nil)
	categories, err := normalizeSecretCategories(in.Categories)
	if err != nil {
		return nil, err
	}
	maxItems := in.MaxItems
	if maxItems <= 0 {
		maxItems = defaultJavaSecretsMaxItems
	}
	if maxItems > maxJavaSecretsMaxItems {
		maxItems = maxJavaSecretsMaxItems
	}
	timeoutMS := in.TimeoutMS
	if timeoutMS == 0 {
		timeoutMS = 25000
	}
	if timeoutMS > javaexec.MaxExecTimeoutMS {
		timeoutMS = javaexec.MaxExecTimeoutMS
	}
	filter := strings.TrimSpace(in.Filter)
	reqSummary := map[string]any{
		"action":     "scan",
		"categories": categories,
		"max_items":  maxItems,
		"filter":     filter,
	}

	if _, err := s.requireJavaSite(ctx, siteID); err != nil {
		s.logActivityWithDetails(ctx, actor, actName, siteID, "scan", "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary:   "Java memory secrets scan rejected",
			Params:    reqSummary,
			AuthScope: authScope,
			Result:    errorResultDetails(err),
		})
		return nil, err
	}

	trace := newPluginRunTrace()
	call, err := s.newRemotePluginClient(ctx, siteID, max(s.fileTimeout, time.Duration(timeoutMS)*time.Millisecond+10*time.Second))
	if err != nil {
		s.logActivityWithDetails(ctx, actor, actName, siteID, "scan", "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary:   "Java memory secrets scan denied",
			Params:    reqSummary,
			AuthScope: authScope,
			Result:    errorResultDetails(err),
		})
		return nil, err
	}
	defer call.cancel()

	layerArgs := map[string]any{
		"action":     []byte("scan"),
		"categories": []byte(strings.Join(categories, ",")),
		"max_items":  []byte(strconv.Itoa(maxItems)),
	}
	if filter != "" {
		layerArgs["filter"] = []byte(filter)
	}

	started := time.Now()
	resp, err := s.invokeJavaExecHostLayer(call.ctx, call.site, call.keys, call.sess, javaexec.SecretsLayerID, javaexec.SecretsPluginVer, layerArgs, timeoutMS)
	if err != nil {
		s.logActivityWithDetails(ctx, actor, actName, call.site.ID, "scan", "allow", errorCodeOf(err), &store.ActivityDetails{
			Summary:   "Java memory secrets scan RPC failed",
			Params:    reqSummary,
			AuthScope: authScope,
			Result:    errorResultDetails(err),
		})
		return nil, err
	}

	m := ntlvStringMap(resp.Data)
	status := "ok"
	errCode, errMsg := "", ""
	if !resp.OK || m["ok"] == "0" {
		status = "error"
		errCode = firstNonEmpty(resp.ErrorCode, m["error_code"], "secrets_scan_failed")
		errMsg = firstNonEmpty(resp.ErrorMessage, m["error_message"])
	}

	data := decodeJavaSecretsScanData(resp.Data, maxItems)
	env := &JavaExecEnvelope{
		Panel:         javaexec.PanelSecrets,
		Action:        "scan",
		Source:        actorSource(actor, "harvest_java_secrets"),
		PluginID:      javaexec.SecretsPluginID,
		LayerID:       javaexec.SecretsLayerID,
		PluginVer:     javaexec.SecretsPluginVer,
		RunID:         trace.runID,
		HostID:        m["host_id"],
		Status:        status,
		TargetSummary: strings.Join(categories, ","),
		CacheHit:      m["layer_cache_hit"] == "1",
		DurationMS:    time.Since(started).Milliseconds(),
		Truncated:     data.Truncated,
		ErrorCode:     errCode,
		ErrorMessage:  errMsg,
		Data:          data,
		Logs:          trace.logs(),
	}
	s.persistJavaExecHistory(call.site.ID, env, reqSummary)
	s.logActivityWithDetails(ctx, actor, actName, call.site.ID, env.TargetSummary, decisionForJavaExecCode(errCode), firstNonEmpty(errCode, "ok"), &store.ActivityDetails{
		Summary:   fmt.Sprintf("Scanned Java memory secrets (%d item(s))", data.TotalItems),
		Params:    reqSummary,
		AuthScope: authScope,
		Result:    map[string]any{"status": status, "total_items": data.TotalItems, "counts": data.Counts, "error_code": errCode},
	})
	return env, nil
}

func (s *Service) InspectJavaRedis(ctx context.Context, actor Actor, siteID string, in JavaRedisExecInput) (*JavaExecEnvelope, error) {
	return s.runJavaRedis(ctx, actor, siteID, in, true)
}

func (s *Service) ExecJavaRedis(ctx context.Context, actor Actor, siteID string, in JavaRedisExecInput) (*JavaExecEnvelope, error) {
	return s.runJavaRedis(ctx, actor, siteID, in, false)
}

func (s *Service) runJavaRedis(ctx context.Context, actor Actor, siteID string, in JavaRedisExecInput, readOnly bool) (*JavaExecEnvelope, error) {
	action := "redis_exec"
	actName := "java.code_exec.redis.exec"
	reqScope := ScopeCodeExecManage
	mcpTool := "exec_java_redis"
	if readOnly {
		action = "redis_read"
		actName = "java.code_exec.redis.read"
		reqScope = ScopeCodeExecRead
		mcpTool = "inspect_java_redis"
	}
	if actor.Type == "mcp" {
		actName = "mcp." + mcpTool
	}
	authScope := s.buildActivityAuthScope(ctx, actor, siteID, reqScope, nil)

	cmd, cmdArgs, err := ParseJavaRedisCommand(in.Command, in.Args)
	if err != nil {
		return nil, err
	}
	handleID := strings.TrimSpace(in.RedisHandleID)
	host := strings.TrimSpace(in.Host)
	port := in.Port
	if handleID == "" {
		if host == "" {
			host = "127.0.0.1"
		}
		if port == 0 {
			port = 6379
		}
		if port < 1 || port > 65535 {
			return nil, &javaexec.Error{Code: "invalid_argument", Message: fmt.Sprintf("invalid redis port %d", port)}
		}
	}
	database := max(in.Database, 0)
	timeoutMS := in.TimeoutMS
	if timeoutMS == 0 {
		timeoutMS = defaultJavaRedisTimeoutMS
	}
	if timeoutMS > maxJavaRedisTimeoutMS {
		timeoutMS = maxJavaRedisTimeoutMS
	}

	var targetSummary string
	if handleID != "" {
		targetSummary = cmd + " @" + handleID
	} else {
		targetSummary = fmt.Sprintf("%s @%s:%d/%d", cmd, host, port, database)
	}
	reqSummary := map[string]any{
		"action":          action,
		"read_only":       readOnly,
		"redis_handle_id": handleID,
		"host":            host,
		"port":            port,
		"username":        in.Username,
		"password":        in.Password,
		"database":        database,
		"ssl":             in.SSL,
		"command":         cmd,
		"args":            cmdArgs,
	}

	if readOnly && !IsReadOnlyJavaRedisCommand(cmd, cmdArgs) {
		rerr := &javaexec.Error{
			Code:    "read_only_violation",
			Message: fmt.Sprintf("Redis command %q is not permitted in read-only mode", cmd),
		}
		s.logActivityWithDetails(ctx, actor, actName, siteID, targetSummary, "deny", rerr.Code, &store.ActivityDetails{
			Summary:   "Read-only Redis inspection blocked write/admin command",
			Params:    reqSummary,
			AuthScope: authScope,
			Result:    errorResultDetails(rerr),
			HighRisk:  !readOnly,
		})
		return nil, rerr
	}

	if _, err := s.requireJavaSite(ctx, siteID); err != nil {
		s.logActivityWithDetails(ctx, actor, actName, siteID, targetSummary, "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary:   "Java Redis operation rejected",
			Params:    reqSummary,
			AuthScope: authScope,
			Result:    errorResultDetails(err),
			HighRisk:  !readOnly,
		})
		return nil, err
	}

	trace := newPluginRunTrace()
	call, err := s.newRemotePluginClient(ctx, siteID, max(s.fileTimeout, time.Duration(timeoutMS)*time.Millisecond+10*time.Second))
	if err != nil {
		s.logActivityWithDetails(ctx, actor, actName, siteID, targetSummary, "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary:   "Java Redis operation denied",
			Params:    reqSummary,
			AuthScope: authScope,
			Result:    errorResultDetails(err),
			HighRisk:  !readOnly,
		})
		return nil, err
	}
	defer call.cancel()

	layerArgs := map[string]any{
		"action":     []byte(action),
		"command":    []byte(cmd),
		"args":       cmdArgs,
		"database":   []byte(strconv.Itoa(database)),
		"timeout_ms": []byte(strconv.FormatUint(uint64(timeoutMS), 10)),
	}
	if readOnly {
		layerArgs["read_only"] = []byte("1")
	}
	if handleID != "" {
		layerArgs["redis_handle_id"] = []byte(handleID)
	} else {
		layerArgs["host"] = []byte(host)
		layerArgs["port"] = []byte(strconv.Itoa(port))
		if in.Username != "" {
			layerArgs["username"] = []byte(in.Username)
		}
		if in.Password != "" {
			layerArgs["password"] = []byte(in.Password)
		}
		if in.SSL {
			layerArgs["ssl"] = []byte("1")
		}
	}

	started := time.Now()
	resp, err := s.invokeJavaExecHostLayer(call.ctx, call.site, call.keys, call.sess, javaexec.SecretsLayerID, javaexec.SecretsPluginVer, layerArgs, timeoutMS+5000)
	if err != nil {
		s.logActivityWithDetails(ctx, actor, actName, call.site.ID, targetSummary, "allow", errorCodeOf(err), &store.ActivityDetails{
			Summary:   "Java Redis RPC failed",
			Params:    reqSummary,
			AuthScope: authScope,
			Result:    errorResultDetails(err),
			HighRisk:  !readOnly,
		})
		return nil, err
	}

	m := ntlvStringMap(resp.Data)
	status := "ok"
	errCode, errMsg := "", ""
	if !resp.OK || m["ok"] == "0" {
		status = "error"
		errCode = firstNonEmpty(resp.ErrorCode, m["error_code"], "redis_exec_failed")
		errMsg = firstNonEmpty(resp.ErrorMessage, m["error_message"])
	}

	resPort, _ := strconv.Atoi(m["port"])
	if resPort == 0 {
		resPort = port
	}
	resDB, _ := strconv.Atoi(m["database"])
	if m["database"] == "" {
		resDB = database
	}
	data := JavaRedisExecData{
		OK:            status == "ok",
		ReadOnly:      readOnly,
		ExecutionMode: m["execution_mode"],
		RedisHandleID: firstNonEmpty(m["redis_handle_id"], handleID),
		Host:          firstNonEmpty(m["host"], host),
		Port:          resPort,
		Database:      resDB,
		Command:       firstNonEmpty(m["command"], cmd),
		Args:          cmdArgs,
		ReplyType:     m["reply_type"],
		Reply:         normalizeNTLVValueForJSON(resp.Data["reply"]),
		ReplyText:     m["reply_text"],
	}

	env := &JavaExecEnvelope{
		Panel:         javaexec.PanelSecrets,
		Action:        action,
		Source:        actorSource(actor, mcpTool),
		PluginID:      javaexec.SecretsPluginID,
		LayerID:       javaexec.SecretsLayerID,
		PluginVer:     javaexec.SecretsPluginVer,
		RunID:         trace.runID,
		HostID:        m["host_id"],
		Status:        status,
		TargetSummary: targetSummary,
		CacheHit:      m["layer_cache_hit"] == "1",
		DurationMS:    time.Since(started).Milliseconds(),
		ErrorCode:     errCode,
		ErrorMessage:  errMsg,
		Data:          data,
		Logs:          trace.logs(),
	}
	s.persistJavaExecHistory(call.site.ID, env, reqSummary)
	s.logActivityWithDetails(ctx, actor, actName, call.site.ID, targetSummary, decisionForJavaExecCode(errCode), firstNonEmpty(errCode, "ok"), &store.ActivityDetails{
		Summary:   fmt.Sprintf("Executed Java Redis command %s (%s)", cmd, status),
		Params:    reqSummary,
		AuthScope: authScope,
		Result:    map[string]any{"status": status, "execution_mode": data.ExecutionMode, "reply_type": data.ReplyType, "error_code": errCode},
		HighRisk:  !readOnly,
	})
	return env, nil
}

func decodeJavaSecretsScanData(raw map[string]any, fallbackMaxItems int) JavaSecretsScanData {
	m := ntlvStringMap(raw)
	out := JavaSecretsScanData{
		OK:           m["ok"] != "0",
		MaxItems:     fallbackMaxItems,
		Truncated:    m["truncated"] == "1",
		Counts:       map[string]int{"env": 0, "config_center": 0, "jwt": 0, "session": 0, "cloud_aksk": 0, "redis": 0},
		Items:        []map[string]any{},
		ByCategory:   map[string][]map[string]any{},
		RedisHandles: []map[string]any{},
	}
	if n, err := strconv.Atoi(m["max_items"]); err == nil && n > 0 {
		out.MaxItems = n
	}
	if n, err := strconv.Atoi(m["discovered_contexts"]); err == nil {
		out.DiscoveredContexts = n
	}
	if n, err := strconv.Atoi(m["discovered_loaders"]); err == nil {
		out.DiscoveredLoaders = n
	}
	if n, err := strconv.Atoi(m["discovered_beans"]); err == nil {
		out.DiscoveredBeans = n
	}
	if rawItems, ok := ntlv.GetList(raw, "items"); ok {
		for _, elem := range rawItems {
			norm, ok := normalizeNTLVValueForJSON(elem).(map[string]any)
			if !ok {
				continue
			}
			out.Items = append(out.Items, norm)
			cat, _ := norm["category"].(string)
			if cat != "" {
				out.ByCategory[cat] = append(out.ByCategory[cat], norm)
			}
		}
	}
	out.TotalItems = len(out.Items)
	if n, err := strconv.Atoi(m["total_items"]); err == nil && n >= 0 {
		out.TotalItems = n
	}
	if rawCounts, ok := ntlv.GetMap(raw, "counts"); ok {
		for k, v := range rawCounts {
			switch num := v.(type) {
			case int32:
				out.Counts[k] = int(num)
			case int64:
				out.Counts[k] = int(num)
			case int:
				out.Counts[k] = num
			case string:
				if parsed, err := strconv.Atoi(num); err == nil {
					out.Counts[k] = parsed
				}
			}
		}
	}
	if rawHandles, ok := ntlv.GetList(raw, "redis_handles"); ok {
		for _, elem := range rawHandles {
			if hm, ok := normalizeNTLVValueForJSON(elem).(map[string]any); ok {
				out.RedisHandles = append(out.RedisHandles, hm)
			}
		}
	}
	if rawWarnings, ok := ntlv.GetStringSlice(raw, "warnings"); ok && len(rawWarnings) > 0 {
		out.Warnings = rawWarnings
	}
	return out
}

func normalizeNTLVValueForJSON(v any) any {
	switch x := v.(type) {
	case nil:
		return nil
	case []byte:
		return string(x)
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, val := range x {
			out[k] = normalizeNTLVValueForJSON(val)
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, item := range x {
			out[i] = normalizeNTLVValueForJSON(item)
		}
		return out
	default:
		return x
	}
}
