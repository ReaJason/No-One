package dbmanager

import (
	"encoding/base64"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"
)

type countingWriter struct {
	w io.Writer
	n int64
}

func (c *countingWriter) Write(p []byte) (int, error) {
	n, err := c.w.Write(p)
	c.n += int64(n)
	return n, err
}

type exportFormatter interface {
	WriteHeader(cols []ColumnMeta) error
	WriteRow(cols []ColumnMeta, row []any) error
	Close() error
}

func newExportFormatter(format, family string, ref *ExportTableRef, opts ExportOptions, w io.Writer) (exportFormatter, error) {
	switch format {
	case "csv":
		return newCSVExportFormatter(opts, w), nil
	case "json":
		return &jsonExportFormatter{w: w}, nil
	case "jsonl":
		return &jsonlExportFormatter{w: w}, nil
	case "sql":
		return &sqlExportFormatter{family: family, ref: ref, opts: opts, w: w}, nil
	default:
		return nil, NewError(CodeInvalidArgument, "unsupported export format: "+format)
	}
}

type csvExportFormatter struct {
	w          io.Writer
	cw         *csv.Writer
	opts       ExportOptions
	includeHdr bool
}

func newCSVExportFormatter(opts ExportOptions, w io.Writer) *csvExportFormatter {
	cw := csv.NewWriter(w)
	if len(opts.Delimiter) == 1 {
		cw.Comma = rune(opts.Delimiter[0])
	}
	if opts.LineEnding == "\r\n" || strings.EqualFold(opts.LineEnding, "crlf") {
		cw.UseCRLF = true
	}
	incHdr := true
	if opts.IncludeHeader != nil {
		incHdr = *opts.IncludeHeader
	}
	return &csvExportFormatter{w: w, cw: cw, opts: opts, includeHdr: incHdr}
}

func (f *csvExportFormatter) WriteHeader(cols []ColumnMeta) error {
	if f.opts.IncludeBOM {
		if _, err := f.w.Write([]byte{0xEF, 0xBB, 0xBF}); err != nil {
			return err
		}
	}
	if !f.includeHdr {
		return nil
	}
	hdr := make([]string, len(cols))
	for i, c := range cols {
		if c.Label != "" {
			hdr[i] = c.Label
		} else {
			hdr[i] = c.Name
		}
	}
	return f.cw.Write(hdr)
}

func (f *csvExportFormatter) WriteRow(_ []ColumnMeta, row []any) error {
	rec := make([]string, len(row))
	for i, cell := range row {
		if cell == nil {
			rec[i] = f.opts.NullMarker
			continue
		}
		if mCell, ok := cell.(map[string]any); ok {
			if b64, hasBin := mCell["$bin"].(string); hasBin {
				rec[i] = b64
				continue
			}
		}
		rec[i] = fmt.Sprint(cell)
	}
	return f.cw.Write(rec)
}

func (f *csvExportFormatter) Close() error {
	f.cw.Flush()
	return f.cw.Error()
}

type jsonExportFormatter struct {
	w       io.Writer
	rowIdx  int
	started bool
}

func (f *jsonExportFormatter) WriteHeader(cols []ColumnMeta) error {
	colsBytes, err := json.Marshal(cols)
	if err != nil {
		return err
	}
	f.started = true
	_, err = fmt.Fprintf(f.w, `{"columns":%s,"rows":[`, string(colsBytes))
	return err
}

func formatCellJSON(col ColumnMeta, cell any) any {
	if cell == nil {
		return nil
	}
	switch v := cell.(type) {
	case bool:
		return v
	case map[string]any:
		return v
	case string:
		trimmed := strings.TrimSpace(v)
		switch col.Kind {
		case "bool":
			lower := strings.ToLower(trimmed)
			if lower == "true" || lower == "t" || lower == "1" {
				return true
			}
			if lower == "false" || lower == "f" || lower == "0" {
				return false
			}
		case "int":
			if iv, err := strconv.ParseInt(trimmed, 10, 64); err == nil && iv >= minJSSafeInt && iv <= maxJSSafeInt {
				return iv
			}
		case "float":
			if fv, err := strconv.ParseFloat(trimmed, 64); err == nil && !math.IsNaN(fv) && !math.IsInf(fv, 0) {
				return fv
			}
		case "decimal":
			if isValidJSONNumber(trimmed) && countSignificantDigits(trimmed) <= 15 {
				if fv, err := strconv.ParseFloat(trimmed, 64); err == nil && !math.IsNaN(fv) && !math.IsInf(fv, 0) {
					return json.Number(trimmed)
				}
			}
		}
		return v
	default:
		return v
	}
}

func isValidJSONNumber(s string) bool {
	if s == "" {
		return false
	}
	i := 0
	if s[i] == '-' {
		i++
		if i >= len(s) {
			return false
		}
	}
	switch {
	case s[i] == '0':
		i++
		if i < len(s) && s[i] >= '0' && s[i] <= '9' {
			return false
		}
	case s[i] >= '1' && s[i] <= '9':
		for i < len(s) && s[i] >= '0' && s[i] <= '9' {
			i++
		}
	default:
		return false
	}
	if i < len(s) && s[i] == '.' {
		i++
		if i >= len(s) || s[i] < '0' || s[i] > '9' {
			return false
		}
		for i < len(s) && s[i] >= '0' && s[i] <= '9' {
			i++
		}
	}
	if i < len(s) && (s[i] == 'e' || s[i] == 'E') {
		i++
		if i < len(s) && (s[i] == '+' || s[i] == '-') {
			i++
		}
		if i >= len(s) || s[i] < '0' || s[i] > '9' {
			return false
		}
		for i < len(s) && s[i] >= '0' && s[i] <= '9' {
			i++
		}
	}
	return i == len(s)
}

func countSignificantDigits(s string) int {
	digits := 0
	started := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == 'e' || c == 'E' {
			break
		}
		if c >= '0' && c <= '9' {
			if c != '0' || started {
				started = true
				digits++
			}
		}
	}
	return digits
}

func dedupeColumnKeys(cols []ColumnMeta) []string {
	used := make(map[string]int, len(cols))
	keys := make([]string, len(cols))
	for i, c := range cols {
		base := c.Label
		if base == "" {
			base = c.Name
		}
		if base == "" {
			base = fmt.Sprintf("col_%d", i+1)
		}
		if used[base] == 0 {
			used[base] = 1
			keys[i] = base
			continue
		}
		n := used[base] + 1
		for {
			cand := fmt.Sprintf("%s_%d", base, n)
			if used[cand] == 0 {
				used[base] = n
				used[cand] = 1
				keys[i] = cand
				break
			}
			n++
		}
	}
	return keys
}

func (f *jsonExportFormatter) WriteRow(cols []ColumnMeta, row []any) error {
	if f.rowIdx > 0 {
		if _, err := io.WriteString(f.w, ","); err != nil {
			return err
		}
	}
	typed := make([]any, len(row))
	for i, cell := range row {
		if i < len(cols) {
			typed[i] = formatCellJSON(cols[i], cell)
		} else {
			typed[i] = cell
		}
	}
	b, err := json.Marshal(typed)
	if err != nil {
		return err
	}
	f.rowIdx++
	_, err = f.w.Write(b)
	return err
}

func (f *jsonExportFormatter) Close() error {
	if !f.started {
		_, err := io.WriteString(f.w, `{"columns":[],"rows":[]}`+"\n")
		return err
	}
	_, err := io.WriteString(f.w, "]}\n")
	return err
}

type jsonlExportFormatter struct {
	w    io.Writer
	keys []string
}

func (f *jsonlExportFormatter) WriteHeader(cols []ColumnMeta) error {
	f.keys = dedupeColumnKeys(cols)
	return nil
}

func (f *jsonlExportFormatter) WriteRow(cols []ColumnMeta, row []any) error {
	keys := f.keys
	if len(keys) != len(cols) {
		keys = dedupeColumnKeys(cols)
	}
	obj := make(map[string]any, len(cols))
	for i, c := range cols {
		if i < len(row) {
			obj[keys[i]] = formatCellJSON(c, row[i])
		} else {
			obj[keys[i]] = nil
		}
	}
	b, err := json.Marshal(obj)
	if err != nil {
		return err
	}
	if _, err := f.w.Write(b); err != nil {
		return err
	}
	_, err = io.WriteString(f.w, "\n")
	return err
}

func (f *jsonlExportFormatter) Close() error { return nil }

type sqlExportFormatter struct {
	family    string
	ref       *ExportTableRef
	opts      ExportOptions
	w         io.Writer
	tableName string
	colList   string
	batch     []string
}

func (f *sqlExportFormatter) WriteHeader(cols []ColumnMeta) error {
	if f.ref != nil && strings.TrimSpace(f.ref.Table) != "" {
		f.tableName = QualifyTable(f.family, f.ref.Schema, f.ref.Table)
	} else {
		f.tableName = QuoteIdent(f.family, "exported_rows")
	}
	quoted := make([]string, len(cols))
	for i, c := range cols {
		name := c.Name
		if name == "" {
			name = c.Label
		}
		quoted[i] = QuoteIdent(f.family, name)
	}
	f.colList = strings.Join(quoted, ", ")
	return nil
}

func (f *sqlExportFormatter) formatCellSQL(col ColumnMeta, cell any) string {
	if cell == nil {
		return "NULL"
	}
	if mCell, ok := cell.(map[string]any); ok {
		if b64, hasBin := mCell["$bin"].(string); hasBin {
			raw, err := base64.StdEncoding.DecodeString(b64)
			if err == nil {
				return FormatBinaryLiteral(f.family, raw)
			}
			return QuoteStringLiteral(f.family, b64)
		}
	}
	str := fmt.Sprint(cell)
	switch col.Kind {
	case "int", "float", "decimal":
		if isNumericLiteral(str) {
			return str
		}
	case "bool":
		lower := strings.ToLower(str)
		if lower == "true" || lower == "false" {
			return strings.ToUpper(lower)
		}
	}
	return QuoteStringLiteral(f.family, str)
}

func isNumericLiteral(s string) bool {
	if s == "" {
		return false
	}
	start := 0
	if s[0] == '-' || s[0] == '+' {
		start = 1
	}
	if start >= len(s) {
		return false
	}
	dotSeen := false
	for i := start; i < len(s); i++ {
		if s[i] == '.' {
			if dotSeen {
				return false
			}
			dotSeen = true
		} else if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func (f *sqlExportFormatter) WriteRow(cols []ColumnMeta, row []any) error {
	vals := make([]string, len(cols))
	for i, c := range cols {
		var cell any
		if i < len(row) {
			cell = row[i]
		}
		vals[i] = f.formatCellSQL(c, cell)
	}
	tuple := "(" + strings.Join(vals, ", ") + ")"
	if f.opts.MultiRowInsert {
		batchSize := f.opts.BatchSize
		if batchSize <= 0 || batchSize > 500 {
			batchSize = 100
		}
		f.batch = append(f.batch, tuple)
		if len(f.batch) >= batchSize {
			return f.flushBatch()
		}
		return nil
	}
	_, err := fmt.Fprintf(f.w, "INSERT INTO %s (%s) VALUES %s;\n", f.tableName, f.colList, tuple)
	return err
}

func (f *sqlExportFormatter) flushBatch() error {
	if len(f.batch) == 0 {
		return nil
	}
	_, err := fmt.Fprintf(f.w, "INSERT INTO %s (%s) VALUES\n  %s;\n", f.tableName, f.colList, strings.Join(f.batch, ",\n  "))
	f.batch = f.batch[:0]
	return err
}

func (f *sqlExportFormatter) Close() error {
	return f.flushBatch()
}
