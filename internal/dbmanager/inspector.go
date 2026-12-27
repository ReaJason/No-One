package dbmanager

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

	"noone/internal/comm/ntlv"
)

const (
	InspectorPluginID  = "db.inspector"
	InspectorPluginVer = "1.0.0"

	DefaultInspectorMaxFiles = 64
	MaxInspectorMaxFiles     = 256
)

type RuntimeInfo struct {
	Language string `json:"language,omitempty"`
	Version  string `json:"version,omitempty"`
	OS       string `json:"os,omitempty"`
}

type SiteInspectionRequest struct {
	Roots    []string `json:"roots,omitempty"`
	MaxFiles int      `json:"max_files,omitempty"`
}

type DiscoveredDriverInfo struct {
	DriverClass string `json:"driver_class,omitempty"`
	JarPath     string `json:"jar_path,omitempty"`
	EngineHint  string `json:"engine_hint,omitempty"`
	Provider    string `json:"provider,omitempty"`
	Backend     string `json:"backend,omitempty"`
}

type DiscoveredDatabaseCandidate struct {
	ID                  string            `json:"id"`
	SourceType          string            `json:"source_type"`
	SourceDetail        string            `json:"source_detail"`
	Confidence          string            `json:"confidence"`
	Engine              string            `json:"engine"`
	NameHint            string            `json:"name_hint"`
	Host                string            `json:"host,omitempty"`
	Port                int               `json:"port,omitempty"`
	Database            string            `json:"database,omitempty"`
	Schema              string            `json:"schema,omitempty"`
	Path                string            `json:"path,omitempty"`
	Username            string            `json:"username,omitempty"`
	Password            string            `json:"password,omitempty"`
	URL                 string            `json:"url,omitempty"`
	ConnectionString    string            `json:"connection_string,omitempty"`
	DriverClass         string            `json:"driver_class,omitempty"`
	DriverLibs          []string          `json:"driver_libs,omitempty"`
	PoolType            string            `json:"pool_type,omitempty"`
	Borrowable          bool              `json:"borrowable,omitempty"`
	PoolLocator         *PoolLocator      `json:"pool_locator,omitempty"`
	DecryptedVia        string            `json:"decrypted_via,omitempty"`
	RawEncryptedValue   string            `json:"raw_encrypted_value,omitempty"`
	Properties          map[string]string `json:"properties,omitempty"`
	SuggestedConfig     ConnectionConfig  `json:"suggested_config"`
	AlreadySaved        bool              `json:"already_saved"`
	MatchedConnectionID string            `json:"matched_connection_id,omitempty"`
}

type SiteInspectionResult struct {
	Kind             string                        `json:"kind,omitempty"`
	SiteID           string                        `json:"site_id"`
	Runtime          *RuntimeInfo                  `json:"runtime,omitempty"`
	Candidates       []DiscoveredDatabaseCandidate `json:"candidates"`
	AvailableDrivers []DiscoveredDriverInfo        `json:"available_drivers,omitempty"`
	Warnings         []string                      `json:"warnings,omitempty"`
	ElapsedMS        int64                         `json:"elapsed_ms,omitempty"`
}

type ParsedConnectionInfo struct {
	Engine                   string
	Host                     string
	Port                     int
	Database                 string
	Schema                   string
	Path                     string
	Username                 string
	Password                 string
	URLOverride              string
	ConnectionStringOverride string
	DriverClass              string
	Provider                 string
	OracleAddressMode        string
	SSLMode                  string
	Properties               map[string]string
}

func BuildInspectorPluginArgs(req SiteInspectionRequest) map[string]any {
	args := map[string]any{
		"a": "inspect",
	}
	if len(req.Roots) > 0 {
		roots := make([]any, 0, len(req.Roots))
		for _, r := range req.Roots {
			if trimmed := strings.TrimSpace(r); trimmed != "" {
				roots = append(roots, trimmed)
			}
		}
		if len(roots) > 0 {
			args["roots"] = roots
		}
	}
	maxFiles := req.MaxFiles
	if maxFiles <= 0 {
		maxFiles = DefaultInspectorMaxFiles
	}
	if maxFiles > MaxInspectorMaxFiles {
		maxFiles = MaxInspectorMaxFiles
	}
	args["max_files"] = maxFiles
	return args
}

func DecodeSiteInspectionResponse(data map[string]any) (*SiteInspectionResult, error) {
	if data == nil {
		return nil, NewError(CodeExecFailed, "empty db.inspector plugin response")
	}

	okStr := strings.TrimSpace(ntlv.ScalarString(data["ok"]))
	if okStr != "1" && !strings.EqualFold(okStr, "true") {
		errCode := strings.TrimSpace(ntlv.ScalarString(data["error_code"]))
		errMsg := ntlv.ScalarString(data["error_message"])
		if errMsg == "" {
			errMsg = ntlv.ScalarString(data["error"])
		}
		if errCode == "" && errMsg == "" {
			errCode = CodeExecFailed
			errMsg = "db.inspector plugin returned ok=" + okStr
		}
		return nil, ClassifyError(errCode, errMsg, "", "")
	}

	rawJSON, err := extractInspectorPayloadJSON(data)
	if err != nil {
		return nil, err
	}
	if len(bytes.TrimSpace(rawJSON)) == 0 {
		return &SiteInspectionResult{
			Kind:       "site_db_inspection",
			Candidates: []DiscoveredDatabaseCandidate{},
		}, nil
	}

	var res SiteInspectionResult
	dec := json.NewDecoder(bytes.NewReader(rawJSON))
	dec.UseNumber()
	if err := dec.Decode(&res); err != nil {
		return nil, NewError(CodeExecFailed, "decode db.inspector JSON: "+err.Error())
	}
	if res.Candidates == nil {
		res.Candidates = []DiscoveredDatabaseCandidate{}
	}
	return &res, nil
}

func extractInspectorPayloadJSON(data map[string]any) ([]byte, error) {
	var rjBytes []byte
	switch v := data["rj"].(type) {
	case []byte:
		rjBytes = v
	case string:
		rjBytes = []byte(v)
	case nil:
	default:
		rjBytes = []byte(ntlv.ScalarString(v))
	}

	if len(rjBytes) > 0 {
		zFlag := strings.ToLower(strings.TrimSpace(ntlv.ScalarString(data["z"])))
		szVal, hasSZ := asInt(data["sz"])
		if hasSZ && (szVal < 0 || szVal > MaxUncompressedJSONBytes) {
			return nil, NewError(CodeResultTooLarge, fmt.Sprintf("db.inspector reported uncompressed size %d exceeds %d byte limit", szVal, MaxUncompressedJSONBytes))
		}
		raw := rjBytes
		if zFlag == "g" {
			decompressed, err := gunzipLimited(rjBytes, MaxUncompressedJSONBytes)
			if err != nil {
				return nil, err
			}
			raw = decompressed
		}
		if len(raw) > MaxUncompressedJSONBytes {
			return nil, NewError(CodeResultTooLarge, fmt.Sprintf("db.inspector result size %d exceeds %d byte limit", len(raw), MaxUncompressedJSONBytes))
		}
		if hasSZ && szVal > 0 && len(raw) != szVal {
			return nil, NewError(CodeExecFailed, fmt.Sprintf("db.inspector result size mismatch: got %d bytes, sz=%d", len(raw), szVal))
		}
		return raw, nil
	}

	var dBytes []byte
	switch v := data["d"].(type) {
	case []byte:
		dBytes = v
	case string:
		dBytes = []byte(v)
	case nil:
		return nil, nil
	default:
		dBytes = []byte(ntlv.ScalarString(v))
	}
	if bytes.HasPrefix(dBytes, []byte("gz64:")) {
		encoded := bytes.TrimSpace(dBytes[len("gz64:"):])
		decoded, err := base64.StdEncoding.DecodeString(string(encoded))
		if err != nil {
			return nil, NewError(CodeExecFailed, "decode db.inspector gz64 payload: "+err.Error())
		}
		return gunzipLimited(decoded, MaxUncompressedJSONBytes)
	}
	if len(dBytes) > MaxUncompressedJSONBytes {
		return nil, NewError(CodeResultTooLarge, fmt.Sprintf("db.inspector result size %d exceeds %d byte limit", len(dBytes), MaxUncompressedJSONBytes))
	}
	return dBytes, nil
}

func gunzipLimited(compressed []byte, maxBytes int64) ([]byte, error) {
	gz, err := gzip.NewReader(bytes.NewReader(compressed))
	if err != nil {
		return nil, NewError(CodeExecFailed, "invalid gzip payload from db.inspector: "+err.Error())
	}
	defer gz.Close()
	out, err := io.ReadAll(io.LimitReader(gz, maxBytes+1))
	if err != nil {
		return nil, NewError(CodeExecFailed, "decompress db.inspector payload: "+err.Error())
	}
	if int64(len(out)) > maxBytes {
		return nil, NewError(CodeResultTooLarge, fmt.Sprintf("db.inspector decompressed result exceeds %d byte limit", maxBytes))
	}
	return out, nil
}

func (m *Manager) InspectSite(
	ctx context.Context,
	siteCtx *SiteContext,
	req SiteInspectionRequest,
	existingConns []Connection,
) (*SiteInspectionResult, error) {
	if siteCtx == nil || siteCtx.Invoke == nil {
		return nil, NewError(CodeExecFailed, "site context invoker is required")
	}
	args := BuildInspectorPluginArgs(req)
	started := time.Now()
	rawResp, err := siteCtx.Invoke(ctx, args, InvokeOptions{
		ForceUnary: !siteCtx.NativeWebSocket,
		TimeoutMS:  MaxTimeoutMS,
	})
	if err != nil {
		return nil, err
	}
	decoded, err := DecodeSiteInspectionResponse(rawResp.Data)
	if err != nil {
		return nil, err
	}
	if decoded.ElapsedMS == 0 {
		decoded.ElapsedMS = time.Since(started).Milliseconds()
	}
	return NormalizeSiteInspection(siteCtx.SiteID, siteCtx.Runtime, decoded, existingConns), nil
}

// ParseConnectionURL parses JDBC URLs, URI schemes, PHP PDO DSNs, and ADO.NET/ODBC key=value connection strings.

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if trimmed := strings.TrimSpace(v); trimmed != "" {
			return trimmed
		}
	}
	return ""
}

func cleanUniqueStrings(in []string) []string {
	var out []string
	for _, s := range in {
		if t := strings.TrimSpace(s); t != "" && !slices.Contains(out, t) {
			out = append(out, t)
		}
	}
	return out
}
