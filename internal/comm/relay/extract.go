package relay

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"golang.org/x/net/html"
)

type extractSourceData struct {
	text    string
	headers http.Header
	cookies []*http.Cookie
	found   bool
}

func executeExtract(
	phase, stepID string,
	spec *ExtractStepSpec,
	src extractSourceData,
	eval func(string) string,
) (string, error) {
	val, found, err := extractValue(spec, src, eval)
	if err != nil {
		return "", &RelayError{
			Code:    ErrCodeStepFailed,
			Phase:   phase,
			StepID:  stepID,
			Message: err.Error(),
			Err:     err,
		}
	}
	if found {
		return val, nil
	}
	if spec.Optional {
		return eval(spec.DefaultValue), nil
	}
	return "", &RelayError{
		Code:    ErrCodeExtractNotFound,
		Phase:   phase,
		StepID:  stepID,
		Message: fmt.Sprintf("extract %s (%s) did not match", spec.From, spec.Mode),
	}
}

func extractValue(spec *ExtractStepSpec, src extractSourceData, eval func(string) string) (string, bool, error) {
	if !src.found {
		return "", false, nil
	}
	switch spec.Mode {
	case ExtractRaw:
		return src.text, true, nil
	case ExtractHeader:
		name := eval(spec.Name)
		if name == "" {
			return "", false, nil
		}
		if src.headers != nil {
			v, ok := lookupHeaderCI(src.headers, name)
			return v, ok, nil
		}
		return src.text, src.found, nil
	case ExtractCookie:
		name := eval(spec.Name)
		if name == "" {
			return "", false, nil
		}
		if src.cookies != nil {
			v, ok := lookupCookieExact(src.cookies, name)
			return v, ok, nil
		}
		return src.text, src.found, nil
	case ExtractRegex:
		pattern := eval(spec.Pattern)
		re, err := regexp.Compile(pattern)
		if err != nil {
			return "", false, fmt.Errorf("invalid regex %q: %w", pattern, err)
		}
		matches := re.FindStringSubmatch(src.text)
		if matches == nil {
			return "", false, nil
		}
		idx := spec.Group
		if idx == 0 && len(matches) > 1 {
			idx = 1
		}
		if idx < 0 || idx >= len(matches) {
			return "", false, nil
		}
		return matches[idx], true, nil
	case ExtractJSONPath:
		path := eval(spec.Path)
		return extractJSONPath(src.text, path)
	case ExtractHTMLAttr:
		selector := eval(spec.Selector)
		if selector == "" && spec.Name != "" {
			selector = fmt.Sprintf("input[name=%s]", eval(spec.Name))
		}
		attr := eval(spec.Attr)
		if attr == "" {
			attr = "value"
		}
		val, ok := extractHTMLAttr(src.text, selector, attr)
		return val, ok, nil
	case ExtractHTMLMeta:
		targetName := eval(spec.Name)
		selector := eval(spec.Selector)
		attr := eval(spec.Attr)
		if attr == "" {
			attr = "content"
		}
		val, ok := extractHTMLMeta(src.text, targetName, selector, attr)
		return val, ok, nil
	default:
		return "", false, fmt.Errorf("unsupported extract mode %q", spec.Mode)
	}
}

func lookupHeaderCI(headers http.Header, name string) (string, bool) {
	if headers == nil || name == "" {
		return "", false
	}
	if vals, ok := headers[http.CanonicalHeaderKey(name)]; ok && len(vals) > 0 {
		return vals[0], true
	}
	for k, vals := range headers {
		if strings.EqualFold(k, name) && len(vals) > 0 {
			return vals[0], true
		}
	}
	return "", false
}

func lookupCookieExact(cookies []*http.Cookie, name string) (string, bool) {
	for _, c := range slices.Backward(cookies) {
		if c != nil && c.Name == name {
			return c.Value, true
		}
	}
	return "", false
}

type jsonSegment struct {
	key     string
	index   int
	isIndex bool
}

func parseJSONPath(path string) ([]jsonSegment, error) {
	s := strings.TrimSpace(path)
	s = strings.TrimPrefix(s, "$")
	s = strings.TrimPrefix(s, ".")
	if s == "" {
		return nil, nil
	}
	var segs []jsonSegment
	for i := 0; i < len(s); {
		switch s[i] {
		case '.':
			i++
		case '[':
			end := strings.IndexByte(s[i+1:], ']')
			if end < 0 {
				return nil, fmt.Errorf("unclosed bracket in json_path %q", path)
			}
			inner := strings.TrimSpace(s[i+1 : i+1+end])
			i = i + 1 + end + 1
			if len(inner) >= 2 && ((inner[0] == '"' && inner[len(inner)-1] == '"') || (inner[0] == '\'' && inner[len(inner)-1] == '\'')) {
				segs = append(segs, jsonSegment{key: inner[1 : len(inner)-1]})
				continue
			}
			idx, err := strconv.Atoi(inner)
			if err != nil || idx < 0 {
				return nil, fmt.Errorf("invalid array index %q in json_path %q", inner, path)
			}
			segs = append(segs, jsonSegment{index: idx, isIndex: true})
		default:
			start := i
			for i < len(s) && s[i] != '.' && s[i] != '[' {
				i++
			}
			segs = append(segs, jsonSegment{key: s[start:i]})
		}
	}
	return segs, nil
}

func decodeJSONDocument(src string) (any, bool) {
	dec := json.NewDecoder(bytes.NewReader([]byte(src)))
	dec.UseNumber()
	var doc any
	if err := dec.Decode(&doc); err != nil {
		return nil, false
	}
	return doc, true
}

func extractJSONPath(src, path string) (string, bool, error) {
	doc, ok := decodeJSONDocument(src)
	if !ok {
		return "", false, nil
	}
	segs, err := parseJSONPath(path)
	if err != nil {
		return "", false, err
	}
	cur := doc
	for _, seg := range segs {
		if seg.isIndex {
			arr, ok := cur.([]any)
			if !ok || seg.index < 0 || seg.index >= len(arr) {
				return "", false, nil
			}
			cur = arr[seg.index]
			continue
		}
		obj, ok := cur.(map[string]any)
		if !ok {
			return "", false, nil
		}
		next, exists := obj[seg.key]
		if !exists {
			return "", false, nil
		}
		cur = next
	}
	if cur == nil {
		return "", false, nil
	}
	switch v := cur.(type) {
	case string:
		return v, true, nil
	case json.Number:
		return v.String(), true, nil
	case bool:
		return strconv.FormatBool(v), true, nil
	default:
		encoded, err := json.Marshal(v)
		if err != nil {
			return "", false, err
		}
		return string(encoded), true, nil
	}
}

type htmlAttrMatcher struct {
	key      string
	value    string
	hasValue bool
}

type htmlSelectorSpec struct {
	tag     string
	id      string
	classes []string
	attrs   []htmlAttrMatcher
}

func parseSimpleSelector(raw string) htmlSelectorSpec {
	s := strings.TrimSpace(raw)
	// Support descendant chains by matching the final compound selector when spaces exist outside brackets.
	if parts := splitSelectorOutsideBrackets(s); len(parts) > 0 {
		s = parts[len(parts)-1]
	}
	var spec htmlSelectorSpec
	i := 0
	for i < len(s) {
		switch s[i] {
		case '#':
			i++
			start := i
			for i < len(s) && s[i] != '.' && s[i] != '#' && s[i] != '[' {
				i++
			}
			spec.id = s[start:i]
		case '.':
			i++
			start := i
			for i < len(s) && s[i] != '.' && s[i] != '#' && s[i] != '[' {
				i++
			}
			if cls := s[start:i]; cls != "" {
				spec.classes = append(spec.classes, cls)
			}
		case '[':
			i++
			start := i
			inQuote := byte(0)
			for i < len(s) {
				c := s[i]
				if inQuote != 0 {
					if c == inQuote {
						inQuote = 0
					}
					i++
					continue
				}
				if c == '"' || c == '\'' {
					inQuote = c
					i++
					continue
				}
				if c == ']' {
					break
				}
				i++
			}
			expr := strings.TrimSpace(s[start:i])
			if i < len(s) && s[i] == ']' {
				i++
			}
			if expr == "" {
				continue
			}
			if k, v, hasEq := strings.Cut(expr, "="); hasEq {
				k = strings.ToLower(strings.TrimSpace(k))
				v = strings.TrimSpace(v)
				if len(v) >= 2 && ((v[0] == '"' && v[len(v)-1] == '"') || (v[0] == '\'' && v[len(v)-1] == '\'')) {
					v = v[1 : len(v)-1]
				}
				spec.attrs = append(spec.attrs, htmlAttrMatcher{key: k, value: v, hasValue: true})
			} else {
				spec.attrs = append(spec.attrs, htmlAttrMatcher{key: strings.ToLower(expr)})
			}
		default:
			start := i
			for i < len(s) && s[i] != '.' && s[i] != '#' && s[i] != '[' {
				i++
			}
			tag := strings.ToLower(strings.TrimSpace(s[start:i]))
			if tag != "" && tag != "*" {
				spec.tag = tag
			}
		}
	}
	return spec
}

func splitSelectorOutsideBrackets(s string) []string {
	var parts []string
	var cur strings.Builder
	depth := 0
	inQuote := byte(0)
	for i := 0; i < len(s); i++ {
		c := s[i]
		if inQuote != 0 {
			cur.WriteByte(c)
			if c == inQuote {
				inQuote = 0
			}
			continue
		}
		if c == '"' || c == '\'' {
			inQuote = c
			cur.WriteByte(c)
			continue
		}
		if c == '[' {
			depth++
			cur.WriteByte(c)
			continue
		}
		if c == ']' && depth > 0 {
			depth--
			cur.WriteByte(c)
			continue
		}
		if depth == 0 && (c == ' ' || c == '\t' || c == '>') {
			if cur.Len() > 0 {
				parts = append(parts, cur.String())
				cur.Reset()
			}
			continue
		}
		cur.WriteByte(c)
	}
	if cur.Len() > 0 {
		parts = append(parts, cur.String())
	}
	return parts
}

func matchesHTMLNode(n *html.Node, sel htmlSelectorSpec) bool {
	if n.Type != html.ElementNode {
		return false
	}
	if sel.tag != "" && !strings.EqualFold(n.Data, sel.tag) {
		return false
	}
	if sel.id != "" {
		v, ok := getHTMLAttr(n, "id")
		if !ok || v != sel.id {
			return false
		}
	}
	if len(sel.classes) > 0 {
		rawClass, ok := getHTMLAttr(n, "class")
		if !ok {
			return false
		}
		nodeClasses := strings.Fields(rawClass)
		for _, want := range sel.classes {
			if !slices.Contains(nodeClasses, want) {
				return false
			}
		}
	}
	for _, want := range sel.attrs {
		got, ok := getHTMLAttr(n, want.key)
		if !ok {
			return false
		}
		if want.hasValue && got != want.value {
			return false
		}
	}
	return true
}

func getHTMLAttr(n *html.Node, key string) (string, bool) {
	for _, a := range n.Attr {
		if strings.EqualFold(a.Key, key) {
			return a.Val, true
		}
	}
	return "", false
}

func extractHTMLAttr(src, selector, attr string) (string, bool) {
	doc, err := html.Parse(strings.NewReader(src))
	if err != nil {
		return "", false
	}
	sel := parseSimpleSelector(selector)
	var result string
	var found bool
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if found {
			return
		}
		if matchesHTMLNode(n, sel) {
			if val, ok := getHTMLAttr(n, attr); ok {
				result = html.UnescapeString(val)
				found = true
				return
			}
		}
		for c := n.FirstChild; c != nil && !found; c = c.NextSibling {
			walk(c)
		}
	}
	walk(doc)
	return result, found
}

func extractHTMLMeta(src, targetName, selector, attr string) (string, bool) {
	if targetName == "" && selector != "" && (strings.Contains(selector, "[") || strings.Contains(selector, "#") || strings.Contains(selector, ".")) {
		return extractHTMLAttr(src, selector, attr)
	}
	name := targetName
	if name == "" {
		name = selector
	}
	doc, err := html.Parse(strings.NewReader(src))
	if err != nil {
		return "", false
	}
	var result string
	var found bool
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if found {
			return
		}
		if n.Type == html.ElementNode && strings.EqualFold(n.Data, "meta") {
			metaName, hasName := getHTMLAttr(n, "name")
			metaProp, hasProp := getHTMLAttr(n, "property")
			metaEquiv, hasEquiv := getHTMLAttr(n, "http-equiv")
			if (hasName && strings.EqualFold(metaName, name)) ||
				(hasProp && strings.EqualFold(metaProp, name)) ||
				(hasEquiv && strings.EqualFold(metaEquiv, name)) {
				if val, ok := getHTMLAttr(n, attr); ok {
					result = html.UnescapeString(val)
					found = true
					return
				}
			}
		}
		for c := n.FirstChild; c != nil && !found; c = c.NextSibling {
			walk(c)
		}
	}
	walk(doc)
	return result, found
}
