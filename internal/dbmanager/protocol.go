package dbmanager

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"

	"noone/internal/comm/ntlv"
	"noone/internal/comm/traffic"
)

type AffBounds struct {
	MinAff *int64
	MaxAff *int64
}

type ActionParams struct {
	Action          string
	SID             string
	ConnSpec        *PluginConnectionSpec
	SQL             string
	Params          []BindParam
	Statements      []string
	StatementBounds []AffBounds
	Atomic          bool
	MinAff          *int64
	MaxAff          *int64
	MaxRows         int
	MaxBytes        int
	PreviewBytes    int
	CursorID        string
	Op              string
	Cat             map[string]any
	Libs            []string
	TimeoutMS       int
	ReadOnly        bool
	AllowedRoots    []string
}

func BuildPluginArgs(p ActionParams) map[string]any {
	args := map[string]any{
		"a": strings.TrimSpace(p.Action),
	}
	if p.SID != "" {
		args["sid"] = p.SID
	}
	if p.ConnSpec != nil {
		args["c"] = p.ConnSpec.ToMap()
	}
	if p.SQL != "" {
		args["q"] = p.SQL
	}
	if len(p.Params) > 0 {
		list := make([]any, len(p.Params))
		for i, bp := range p.Params {
			item := map[string]any{"k": bp.Kind}
			if bp.Value != nil {
				item["v"] = normalizeNTLVBindValue(bp.Value)
			}
			list[i] = item
		}
		args["p"] = list
	}
	if len(p.Statements) > 0 {
		st := make([]any, len(p.Statements))
		for i, s := range p.Statements {
			st[i] = s
		}
		args["st"] = st
	}
	if len(p.StatementBounds) > 0 {
		bounds := make([]any, len(p.StatementBounds))
		for i, b := range p.StatementBounds {
			entry := map[string]any{}
			if b.MinAff != nil {
				entry["min_aff"] = *b.MinAff
			}
			if b.MaxAff != nil {
				entry["max_aff"] = *b.MaxAff
			}
			bounds[i] = entry
		}
		args["st_bounds"] = bounds
	}
	if p.Atomic {
		args["atomic"] = true
	}
	if p.MinAff != nil {
		args["min_aff"] = *p.MinAff
	}
	if p.MaxAff != nil {
		args["max_aff"] = *p.MaxAff
	}
	if p.MaxRows > 0 {
		mx := min(p.MaxRows, MaxRowsLimit)
		args["mx"] = mx
	} else if p.Action == "query" || p.Action == "fetch" {
		args["mx"] = DefaultMaxRows
	}
	bb := p.MaxBytes
	if bb <= 0 || bb > MaxBytesLimit {
		bb = DefaultMaxBytes
	}
	args["bb"] = bb

	if p.PreviewBytes > 0 {
		pb := min(p.PreviewBytes, MaxExportPreviewBytes)
		args["pb"] = pb
	} else {
		args["pb"] = DefaultPreviewBytes
	}
	if p.CursorID != "" {
		args["qid"] = p.CursorID
	}
	if p.Op != "" {
		args["op"] = p.Op
	}
	if len(p.Cat) > 0 {
		args["cat"] = p.Cat
	}
	if len(p.Libs) > 0 {
		libs := make([]any, len(p.Libs))
		for i, l := range p.Libs {
			libs[i] = l
		}
		args["libs"] = libs
	}
	to := p.TimeoutMS
	if to <= 0 {
		to = DefaultQueryTimeoutMS
	}
	if to > MaxTimeoutMS {
		to = MaxTimeoutMS
	}
	args["to"] = to
	if p.ReadOnly {
		args["ro"] = true
	}
	if len(p.AllowedRoots) > 0 {
		roots := make([]any, 0, len(p.AllowedRoots))
		for _, r := range p.AllowedRoots {
			if trimmed := strings.TrimSpace(r); trimmed != "" {
				roots = append(roots, trimmed)
			}
		}
		if len(roots) > 0 {
			args["allowed_roots"] = roots
		}
	}
	return args
}

func IsNonBodyCarrierType(ct string) bool {
	return ct == traffic.CarrierHeader || ct == traffic.CarrierCookie || ct == traffic.CarrierQuery
}

func IsNonBodyTrafficProfile(profile *traffic.TrafficProfile) bool {
	if profile == nil {
		return false
	}
	return IsNonBodyCarrierType(profile.Request.Carrier.Type) || IsNonBodyCarrierType(profile.Response.Carrier.Type)
}

func encodingExpansionNumeratorDenom(enc string) (int, int) {
	switch enc {
	case traffic.EncodingHex:
		return 2, 1
	case traffic.EncodingBase64, traffic.EncodingBase64URL:
		return 4, 3
	default:
		return 4, 3
	}
}

// EnforceCarrierBudget clamps response budget `bb` for non-body TrafficProfiles and rejects
// uplink payloads whose encoded wire frame would exceed the 4096-byte non-body carrier limit.
func EnforceCarrierBudget(args map[string]any, profile *traffic.TrafficProfile, streamUpgraded bool) error {
	if streamUpgraded || !IsNonBodyTrafficProfile(profile) {
		return nil
	}

	if curBB, ok := asInt(args["bb"]); !ok || curBB <= 0 || curBB > NonBodyCarrierMaxBytes {
		args["bb"] = NonBodyCarrierMaxBytes
	}
	if curPB, ok := asInt(args["pb"]); !ok || curPB <= 0 || curPB > NonBodyCarrierMaxBytes {
		args["pb"] = NonBodyCarrierMaxBytes
	}

	if !IsNonBodyCarrierType(profile.Request.Carrier.Type) {
		return nil
	}

	wrapped := map[string]any{
		"op":         "plugin_exec",
		"plugin_id":  PluginID,
		"plugin_ver": PluginVer,
		"args":       args,
	}
	raw, err := ntlv.Encode(wrapped)
	if err != nil {
		return NewError(CodeExecFailed, "encode plugin args: "+err.Error())
	}
	// NNEP frame adds 56-byte header + 16-byte AEAD tag + small padding.
	frameBytes := len(raw) + 72
	num, den := encodingExpansionNumeratorDenom(profile.Request.Encoding)
	encodedBytes := (frameBytes*num + den - 1) / den
	if encodedBytes > traffic.MaxNonBodyCarrierBytes {
		return NewError(
			CodePayloadExceedsCarrier,
			fmt.Sprintf("encoded request (~%d bytes) exceeds %d-byte non-body carrier limit (%s); switch to a body traffic profile, shorten SQL, or upgrade to a persistent stream", encodedBytes, traffic.MaxNonBodyCarrierBytes, profile.Request.Carrier.Type),
		)
	}
	return nil
}

type DecodedPluginResponse struct {
	Mode       string
	SID        string
	RawJSON    []byte
	Result     *QueryResult
	Inspection *InspectionResult
}

func DecodePluginResponse(data map[string]any) (*DecodedPluginResponse, error) {
	if data == nil {
		return nil, NewError(CodeExecFailed, "empty plugin response")
	}

	okStr := strings.TrimSpace(ntlv.ScalarString(data["ok"]))
	mode := strings.TrimSpace(ntlv.ScalarString(data["mode"]))
	sid := strings.TrimSpace(ntlv.ScalarString(data["sid"]))

	if okStr != "1" && !strings.EqualFold(okStr, "true") {
		errCode := strings.TrimSpace(ntlv.ScalarString(data["error_code"]))
		errMsg := ntlv.ScalarString(data["error_message"])
		if errMsg == "" {
			errMsg = ntlv.ScalarString(data["error"])
		}
		sqlState := strings.TrimSpace(ntlv.ScalarString(data["sql_state"]))
		vendorCode := strings.TrimSpace(ntlv.ScalarString(data["vendor_code"]))
		if errCode == "" && errMsg == "" {
			errCode = CodeExecFailed
			errMsg = "database plugin returned ok=" + okStr
		}
		dbErr := ClassifyError(errCode, errMsg, sqlState, vendorCode)
		if fi, ok := asInt(data["failed_index"]); ok && fi >= 0 {
			dbErr.FailedIndex = &fi
		}
		return nil, dbErr
	}

	var rjBytes []byte
	switch v := data["rj"].(type) {
	case []byte:
		rjBytes = v
	case string:
		rjBytes = []byte(v)
	case nil:
		rjBytes = nil
	default:
		rjBytes = []byte(ntlv.ScalarString(v))
	}

	zFlag := strings.ToLower(strings.TrimSpace(ntlv.ScalarString(data["z"])))
	szVal, hasSZ := asInt(data["sz"])
	if hasSZ && (szVal < 0 || szVal > MaxUncompressedJSONBytes) {
		return nil, NewError(CodeResultTooLarge, fmt.Sprintf("plugin reported uncompressed size %d exceeds %d byte limit", szVal, MaxUncompressedJSONBytes))
	}

	rawJSON := rjBytes
	if zFlag == "g" {
		gz, err := gzip.NewReader(bytes.NewReader(rjBytes))
		if err != nil {
			return nil, NewError(CodeExecFailed, "invalid gzip payload from database plugin: "+err.Error())
		}
		defer gz.Close()
		decompressed, err := io.ReadAll(io.LimitReader(gz, MaxUncompressedJSONBytes+1))
		if err != nil {
			return nil, NewError(CodeExecFailed, "decompress database plugin result: "+err.Error())
		}
		if len(decompressed) > MaxUncompressedJSONBytes {
			return nil, NewError(CodeResultTooLarge, fmt.Sprintf("decompressed result exceeds %d byte limit", MaxUncompressedJSONBytes))
		}
		rawJSON = decompressed
	}

	if hasSZ && szVal > 0 && len(rawJSON) != szVal {
		return nil, NewError(CodeExecFailed, fmt.Sprintf("result JSON size mismatch: got %d bytes, header sz=%d", len(rawJSON), szVal))
	}
	if len(rawJSON) > MaxBytesLimit {
		return nil, NewError(CodeResultTooLarge, fmt.Sprintf("result JSON size %d exceeds %d byte hard limit", len(rawJSON), MaxBytesLimit))
	}

	out := &DecodedPluginResponse{
		Mode:    mode,
		SID:     sid,
		RawJSON: rawJSON,
	}

	if len(bytes.TrimSpace(rawJSON)) == 0 {
		out.Result = &QueryResult{Kind: "ok", Mode: mode, SessionID: sid}
		return out, nil
	}

	var qr QueryResult
	dec := json.NewDecoder(bytes.NewReader(rawJSON))
	dec.UseNumber()
	if err := dec.Decode(&qr); err != nil {
		return nil, NewError(CodeExecFailed, "decode database plugin JSON: "+err.Error())
	}
	normalizeQueryResult(&qr, mode, sid)
	out.Result = &qr

	if qr.Kind == "drivers" {
		var insp InspectionResult
		if err := json.Unmarshal(rawJSON, &insp); err == nil {
			out.Inspection = &insp
		}
	}

	return out, nil
}

func normalizeQueryResult(qr *QueryResult, mode, sid string) {
	if qr.Mode == "" {
		qr.Mode = mode
	}
	if qr.SessionID == "" {
		qr.SessionID = sid
	}
	if qr.Session != nil {
		if qr.Session.Mode == "" {
			qr.Session.Mode = mode
		}
		if qr.Session.SessionID == "" {
			qr.Session.SessionID = sid
		}
	}
	for i := range qr.Rows {
		for j := range qr.Rows[i] {
			qr.Rows[i][j] = normalizeCell(qr.Rows[i][j])
		}
	}
	if qr.RowCount == 0 && len(qr.Rows) > 0 {
		qr.RowCount = len(qr.Rows)
	}
	for i := range qr.Results {
		for r := range qr.Results[i].Rows {
			for c := range qr.Results[i].Rows[r] {
				qr.Results[i].Rows[r][c] = normalizeCell(qr.Results[i].Rows[r][c])
			}
		}
		if qr.Results[i].RowCount == 0 && len(qr.Results[i].Rows) > 0 {
			qr.Results[i].RowCount = len(qr.Results[i].Rows)
		}
	}
}

func normalizeCell(v any) any {
	switch x := v.(type) {
	case nil:
		return nil
	case string:
		return x
	case json.Number:
		return x.String()
	case bool:
		return strconv.FormatBool(x)
	case map[string]any:
		if _, isBin := x["$bin"]; isBin {
			if n, ok := x["size"].(json.Number); ok {
				if iv, err := n.Int64(); err == nil {
					x["size"] = iv
				}
			}
			return x
		}
		b, _ := json.Marshal(x)
		return string(b)
	default:
		return fmt.Sprint(x)
	}
}

func normalizeNTLVBindValue(v any) any {
	switch x := v.(type) {
	case nil, bool, int, int32, int64, uint32, string, []byte:
		return x
	case uint64:
		if x <= math.MaxInt64 {
			return int64(x)
		}
		return strconv.FormatUint(x, 10)
	case json.Number:
		if iv, err := x.Int64(); err == nil {
			return iv
		}
		return x.String()
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	case float32:
		return strconv.FormatFloat(float64(x), 'f', -1, 32)
	case []any:
		out := make([]any, len(x))
		for i, elem := range x {
			out[i] = normalizeNTLVBindValue(elem)
		}
		return out
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, val := range x {
			out[k] = normalizeNTLVBindValue(val)
		}
		return out
	default:
		return fmt.Sprint(x)
	}
}

func asInt(v any) (int, bool) {
	switch x := v.(type) {
	case int:
		return x, true
	case int32:
		return int(x), true
	case int64:
		return int(x), true
	case uint32:
		return int(x), true
	case uint64:
		return int(x), true
	case float64:
		return int(x), true
	case json.Number:
		n, err := x.Int64()
		return int(n), err == nil
	case string:
		n, err := strconv.Atoi(strings.TrimSpace(x))
		return n, err == nil
	case []byte:
		n, err := strconv.Atoi(strings.TrimSpace(string(x)))
		return n, err == nil
	default:
		return 0, false
	}
}
