package hooks

import (
	"fmt"
	"slices"
	"strings"

	"noone/internal/comm/traffic"
)

// ==================== .NET (ASP.NET Core 8+ & IIS .ashx) ====================

const (
	DotNetTargetNet35 = "net35"
	DotNetTargetNet45 = "net45"
	DotNetTargetNet8  = "net8"

	DotNetFlagNet45 = 0x0100
	DotNetFlagNet8  = 0x0200
)

type DotNetOptions struct {
	Mode           string   `json:"mode,omitempty"`
	Container      string   `json:"container,omitempty"`
	Component      string   `json:"component,omitempty"`
	TargetVersion  string   `json:"target_version,omitempty"`
	Packer         string   `json:"packer,omitempty"`
	Async          bool     `json:"async,omitempty"`
	URLPattern     string   `json:"url_pattern,omitempty"`
	RoutePattern   string   `json:"route_pattern,omitempty"`
	HTTPMethods    []string `json:"http_methods,omitempty"`
	AllowedMethods []string `json:"allowed_methods,omitempty"`
	ActionName     string   `json:"action_name,omitempty"`
	Namespace      string   `json:"namespace,omitempty"`
	ClassName      string   `json:"class_name,omitempty"`
	AssemblyName   string   `json:"assembly_name,omitempty"`
}

func resolveDotNetAllowedMethods(tp traffic.TrafficProfile, opts *DotNetOptions) []string {
	var out []string
	if opts != nil {
		for _, raw := range opts.AllowedMethods {
			method := strings.ToUpper(strings.TrimSpace(raw))
			if method == "" {
				continue
			}
			duplicate := slices.Contains(out, method)
			if !duplicate {
				out = append(out, method)
			}
		}
	}
	if len(out) > 0 {
		return out
	}
	if method := strings.ToUpper(strings.TrimSpace(tp.Request.Method)); method != "" {
		return []string{method}
	}
	return []string{"POST"}
}

func dotnetMethodMatchExpr(methodExpr string, allowedMethods []string, scriptBlock bool) string {
	checks := make([]string, 0, len(allowedMethods))
	for index, method := range allowedMethods {
		target := "CfgReqMethod"
		if index > 0 {
			target = csharpQuote(method, scriptBlock)
		}
		checks = append(checks, fmt.Sprintf("string.Equals(%s,%s,StringComparison.OrdinalIgnoreCase)", methodExpr, target))
	}
	if len(checks) == 1 {
		return checks[0]
	}
	return "(" + strings.Join(checks, "||") + ")"
}

func ResolveDotNetTargetVersion(profile string, opts *DotNetOptions) (string, error) {
	prof := strings.ToLower(strings.TrimSpace(profile))
	ver := ""
	if opts != nil {
		ver = strings.ToLower(strings.TrimSpace(opts.TargetVersion))
	}
	switch prof {
	case "aspnet-core":
		if ver == "" {
			return DotNetTargetNet8, nil
		}
		if ver == DotNetTargetNet8 || ver == DotNetTargetNet35 {
			return ver, nil
		}
		return "", fmt.Errorf("%w: target_version %q is not allowed for aspnet-core (allowed: net8, net35)", ErrInvalidInput, ver)
	case "iis-ashx", "iis-aspx", "iis-asmx":
		if ver == "" {
			return DotNetTargetNet35, nil
		}
		if ver == DotNetTargetNet35 || ver == DotNetTargetNet45 {
			return ver, nil
		}
		return "", fmt.Errorf("%w: target_version %q is not allowed for %s (allowed: net35, net45)", ErrInvalidInput, ver, prof)
	default:
		return "", fmt.Errorf("%w: unsupported dotnet profile %q", ErrInvalidInput, profile)
	}
}

func DotNetTargetTier(targetVersion string) (string, uint8) {
	switch strings.ToLower(strings.TrimSpace(targetVersion)) {
	case DotNetTargetNet8:
		return "net8_modern", 0x01
	case DotNetTargetNet45:
		return "net45_iis_ws", 0x02
	default:
		return "net35_baseline", 0x02
	}
}

func formatCSharpStringArray(items []string, scriptBlock bool) string {
	if len(items) == 0 {
		return "new string[0]"
	}
	var b strings.Builder
	b.WriteString("new string[] { ")
	for i, s := range items {
		if i > 0 {
			b.WriteString(", ")
		}
		if scriptBlock {
			b.WriteString(QuoteScriptBlockDoubleString(s))
		} else {
			b.WriteString(QuoteDoubleString(s))
		}
	}
	b.WriteString(" }")
	return b.String()
}

func CsharpTrafficHelpers() string {
	return CsharpTrafficHelpersFor(traffic.TrafficProfile{
		Request: traffic.RequestSpec{Carrier: traffic.CarrierSpec{Type: traffic.CarrierMultipartField}},
	}, true)
}

func csharpNeedsPairs(tp traffic.TrafficProfile) bool {
	if tp.Request.Carrier.Type == traffic.CarrierFormField ||
		tp.Request.Carrier.Type == traffic.CarrierCookie ||
		tp.Request.Carrier.Type == traffic.CarrierQuery {
		return true
	}
	for _, r := range tp.Request.Match {
		loc := strings.ToLower(strings.TrimSpace(r.Location))
		if loc == "cookie" || loc == "query" {
			return true
		}
	}
	return false
}

func csharpQuote(s string, scriptBlock bool) string {
	if scriptBlock {
		return QuoteScriptBlockDoubleString(s)
	}
	return QuoteDoubleString(s)
}

func CsharpTrafficHelpersFor(tp traffic.TrafficProfile, includeAll bool) string {
	needAnchored := includeAll || tp.Request.Carrier.Type == traffic.CarrierTemplate
	needMultipart := includeAll || tp.Request.Carrier.Type == traffic.CarrierMultipartField
	needPairs := includeAll || csharpNeedsPairs(tp)
	needMatch := includeAll || len(tp.Request.Match) > 0
	var b strings.Builder
	b.WriteString(`static byte[] Bytes(string text) { return Encoding.UTF8.GetBytes(text); }
static void Copy(byte[] source, int offset, byte[] target, int start, int count) { System.Buffer.BlockCopy(source, offset, target, start, count); }
static byte[] Slice(byte[] data, int start, int count) {
byte[] result = new byte[count];
Copy(data, start, result, 0, count);
return result;
}
static int Hex(char value) {
if (value >= '0' && value <= '9') return value - '0';
if (value >= 'a' && value <= 'f') return value - 'a' + 10;
return value >= 'A' && value <= 'F' ? value - 'A' + 10 : -1;
}
static byte[] DecodeHex(string text) {
if (text == null || text.Length % 2 != 0) return null;
byte[] bytes = new byte[text.Length / 2];
for (int i = 0; i < bytes.Length; i++) {
int high = Hex(text[i * 2]), low = Hex(text[i * 2 + 1]);
if (high < 0 || low < 0) return null;
bytes[i] = (byte)(high << 4 | low);
}
return bytes;
}
`)
	if needMatch {
		b.WriteString(`static bool Matches(string actual, string op, string expected) {
if (op == "exists") return !string.IsNullOrEmpty(actual);
return actual != null && (op == "exact" && actual == expected || op == "prefix" && actual.StartsWith(expected, StringComparison.Ordinal) || op == "contains" && actual.IndexOf(expected, StringComparison.Ordinal) >= 0);
}
`)
	}
	if needPairs {
		b.WriteString(`static Dictionary<string, List<string>> Fields(string raw, char separator, bool encoded) {
Dictionary<string, List<string>> map = new Dictionary<string, List<string>>(StringComparer.Ordinal);
if (string.IsNullOrEmpty(raw)) return map;
if (raw[0] == '?') raw = raw.Substring(1);
string[] parts = raw.Split(separator);
for (int i = 0; i < parts.Length; i++) {
string part = parts[i].Trim();
int split = part.IndexOf('=');
if (split <= 0) continue;
string key = part.Substring(0, split).Trim(), value = part.Substring(split + 1).Trim();
if (encoded) try {
key = Uri.UnescapeDataString(key.Replace('+', ' '));
value = Uri.UnescapeDataString(value.Replace('+', ' '));
} catch (UriFormatException) { continue; }
List<string> values;
if (!map.TryGetValue(key, out values)) map[key] = values = new List<string>();
values.Add(value);
}
return map;
}
static Dictionary<string, List<string>> Cookies(string raw) { return Fields(raw, ';', false); }
static Dictionary<string, List<string>> Query(string raw) { return Fields(raw, '&', true); }
`)
	}
	if needAnchored || needMultipart {
		b.WriteString(`static int FindBytes(byte[] data, byte[] target, int from) {
for (int i = from; i <= data.Length - target.Length; i++) {
int offset = 0;
while (offset < target.Length && data[i + offset] == target[offset]) offset++;
if (offset == target.Length) return i;
}
return -1;
}
`)
	}
	if needAnchored {
		b.WriteString(`static byte[] ExtractAnchored(byte[] body, string left, string right) {
if (body == null) return null;
byte[] prefix = Bytes(left), suffix = Bytes(right);
int start = prefix.Length == 0 ? 0 : FindBytes(body, prefix, 0);
if (start < 0) return null;
start += prefix.Length;
int end = suffix.Length == 0 ? body.Length : FindBytes(body, suffix, start);
return end < start ? null : Slice(body, start, end - start);
}
`)
	}
	if needMultipart {
		b.WriteString(`static bool Disposition(string header, string field) {
int start = header.IndexOf("content-disposition:", StringComparison.OrdinalIgnoreCase);
if (start < 0) return false;
int end = header.IndexOf('\r', start);
string line = end < 0 ? header.Substring(start) : header.Substring(start, end - start), target = "name=\"" + field + "\"";
for (int from = 0;;) {
int index = line.IndexOf(target, from, StringComparison.Ordinal);
if (index < 0) return false;
if (index == 0 || line[index - 1] == ';' || line[index - 1] == ' ' || line[index - 1] == '\t') return true;
from = index + 1;
}
}
static byte[] ExtractMultipart(byte[] body, string type, string field) {
if (body == null || string.IsNullOrEmpty(type)) return null;
int marker = type.IndexOf("boundary=", StringComparison.OrdinalIgnoreCase);
if (marker < 0) return null;
string rest = type.Substring(marker + 9).Trim(), boundary;
if (rest[0] == '"') {
int end = rest.IndexOf('"', 1);
if (end < 0) return null;
boundary = rest.Substring(1, end - 1);
} else {
int end = rest.IndexOf(';');
boundary = (end < 0 ? rest : rest.Substring(0, end)).Trim();
}
if (boundary.Length == 0) return null;
byte[] delimiter = Bytes("--" + boundary), separator = new byte[]{13, 10, 13, 10};
for (int position = FindBytes(body, delimiter, 0); position >= 0;) {
int start = position + delimiter.Length;
if (start + 1 < body.Length && body[start] == 45 && body[start + 1] == 45) break;
if (start + 1 < body.Length && body[start] == 13 && body[start + 1] == 10) start += 2;
int next = FindBytes(body, delimiter, start);
if (next < 0) break;
int end = next, headerEnd = FindBytes(body, separator, start);
if (end >= 2 && body[end - 2] == 13 && body[end - 1] == 10) end -= 2;
if (headerEnd >= 0 && headerEnd < end && Disposition(Encoding.UTF8.GetString(body, start, headerEnd - start), field)) return Slice(body, headerEnd + 4, end - headerEnd - 4);
position = next;
}
return null;
}
`)
	}
	if includeAll {
		b.WriteString(`static byte[] Select(byte[] body, Dictionary<string, List<string>> cookies, Dictionary<string, List<string>> query, string header, string contentType) {
if (Carrier == "raw_body") return body;
if (Carrier == "template") return ExtractAnchored(body, Left, Right);
if (Carrier == "multipart_field") return ExtractMultipart(body, contentType, Field);
List<string> values = null;
if (Carrier == "form_field" && body != null) query = Query(Encoding.UTF8.GetString(body));
if (Carrier == "cookie") query = cookies;
if (Carrier == "header") return string.IsNullOrEmpty(header) ? null : Bytes(header);
if (Carrier != "query" && Carrier != "form_field" && Carrier != "cookie") return null;
if (query != null) query.TryGetValue(Field, out values);
return values != null && values.Count > 0 ? Bytes(values[0]) : null;
}
static byte[] DecodeCarrier(byte[] raw, string encoding) {
if (raw == null || encoding == "raw") return raw;
string text = Encoding.UTF8.GetString(raw).Trim();
if (text.Length == 0) return null;
try {
if (encoding == "base64") return Convert.FromBase64String(text);
if (encoding == "base64url") {
if (text.IndexOf('+') >= 0 || text.IndexOf('/') >= 0) return null;
text = text.Replace('-', '+').Replace('_', '/').TrimEnd('=');
return Convert.FromBase64String(text + new string('=', (4 - text.Length % 4) % 4));
}
if (encoding == "hex") return DecodeHex(text);
} catch { return null; }
return null;
}
static byte[] EncodeCarrier(byte[] raw, string encoding) {
if (raw == null || encoding == "raw") return raw;
if (encoding == "base64") return Bytes(Convert.ToBase64String(raw));
if (encoding == "base64url") return Bytes(Convert.ToBase64String(raw).Replace('+', '-').Replace('/', '_').TrimEnd('='));
if (encoding == "hex") {
byte[] bytes = new byte[raw.Length * 2];
for (int i = 0; i < raw.Length; i++) {
bytes[i * 2] = (byte)"0123456789abcdef"[raw[i] >> 4];
bytes[i * 2 + 1] = (byte)"0123456789abcdef"[raw[i] & 15];
}
return bytes;
}
return null;
}
static byte[] Respond(byte[] encoded) {
if (Output == "raw_body") return encoded;
byte[] prefix = Bytes(Prefix), suffix = Bytes(Suffix), body = new byte[prefix.Length + encoded.Length + suffix.Length];
Copy(prefix, 0, body, 0, prefix.Length);
Copy(encoded, 0, body, prefix.Length, encoded.Length);
Copy(suffix, 0, body, prefix.Length + encoded.Length, suffix.Length);
return body;
}
`)
	} else {
		if tp.Request.Encoding != traffic.EncodingRaw {
			b.WriteString("static byte[] DecodeCarrier(byte[] raw) {\nif (raw == null) return null;\nstring text = Encoding.UTF8.GetString(raw).Trim();\nif (text.Length == 0) return null;\ntry {\n")
			switch tp.Request.Encoding {
			case traffic.EncodingBase64:
				b.WriteString("return Convert.FromBase64String(text);\n")
			case traffic.EncodingBase64URL:
				b.WriteString("if (text.IndexOf('+') >= 0 || text.IndexOf('/') >= 0) return null;\ntext = text.Replace('-', '+').Replace('_', '/').TrimEnd('=');\nreturn Convert.FromBase64String(text + new string('=', (4 - text.Length % 4) % 4));\n")
			case traffic.EncodingHex:
				b.WriteString("return DecodeHex(text);\n")
			}
			b.WriteString("} catch { return null; }\n}\n")
		}
		if tp.Response.Encoding != traffic.EncodingRaw {
			b.WriteString("static byte[] EncodeCarrier(byte[] raw) {\n")
			switch tp.Response.Encoding {
			case traffic.EncodingBase64:
				b.WriteString("return Bytes(Convert.ToBase64String(raw));\n")
			case traffic.EncodingBase64URL:
				b.WriteString("return Bytes(Convert.ToBase64String(raw).Replace('+', '-').Replace('/', '_').TrimEnd('='));\n")
			case traffic.EncodingHex:
				b.WriteString("byte[] bytes = new byte[raw.Length * 2];\nfor (int i = 0; i < raw.Length; i++) {\nbytes[i * 2] = (byte)\"0123456789abcdef\"[raw[i] >> 4];\nbytes[i * 2 + 1] = (byte)\"0123456789abcdef\"[raw[i] & 15];\n}\nreturn bytes;\n")
			}
			b.WriteString("}\n")
		}
	}
	if needMatch {
		b.WriteString(`static bool Gate(string location, string name, string op, string expected, string contentType, string path, string header, Dictionary<string, List<string>> cookies, Dictionary<string, List<string>> query) {
if (location == "content_type") return Matches(contentType, op, expected);
if (location == "path") return Matches(path, op, expected);
if (location == "header") return Matches(header, op, expected);
Dictionary<string, List<string>> source = location == "cookie" ? cookies : query;
List<string> values = null;
if (source == null || !source.TryGetValue(name, out values)) return false;
for (int i = 0; i < values.Count; i++) if (Matches(values[i], op, expected)) return true;
return false;
}
`)
	}
	return b.String()
}

func csharpSelectExpr(tp traffic.TrafficProfile, scriptBlock bool) string {
	field := csharpQuote(tp.Request.Carrier.FieldName, scriptBlock)
	switch tp.Request.Carrier.Type {
	case traffic.CarrierRawBody:
		return "byte[] carrier = body;"
	case traffic.CarrierTemplate:
		return fmt.Sprintf("byte[] carrier = ExtractAnchored(body, %s, %s);",
			csharpQuote(tp.Request.Carrier.LeftAnchor, scriptBlock),
			csharpQuote(tp.Request.Carrier.RightAnchor, scriptBlock))
	case traffic.CarrierMultipartField:
		return fmt.Sprintf("byte[] carrier = ExtractMultipart(body, context.Request.ContentType ?? \"\", %s);", field)
	case traffic.CarrierHeader:
		return fmt.Sprintf("string hval = context.Request.Headers[%s];\nbyte[] carrier = string.IsNullOrEmpty(hval) ? null : Bytes(hval);", field)
	case traffic.CarrierFormField:
		return fmt.Sprintf("List<string> fvals = null;\nif (body != null) Query(Encoding.UTF8.GetString(body)).TryGetValue(%s, out fvals);\nbyte[] carrier = fvals != null && fvals.Count > 0 ? Bytes(fvals[0]) : null;", field)
	case traffic.CarrierCookie:
		return fmt.Sprintf("List<string> cvals = null;\ncookies.TryGetValue(%s, out cvals);\nbyte[] carrier = cvals != null && cvals.Count > 0 ? Bytes(cvals[0]) : null;", field)
	case traffic.CarrierQuery:
		return fmt.Sprintf("List<string> qvals = null;\nquery.TryGetValue(%s, out qvals);\nbyte[] carrier = qvals != null && qvals.Count > 0 ? Bytes(qvals[0]) : null;", field)
	default:
		return "byte[] carrier = null;"
	}
}

func csharpDuplexFormat(tp traffic.TrafficProfile, respPrefix, respSuffix string, scriptBlock bool) string {
	return fmt.Sprintf("new object[]{%s,%s,%s,%s,%s,%d}",
		csharpQuote(tp.Response.Carrier.Type, scriptBlock),
		csharpQuote(tp.Response.Encoding, scriptBlock),
		csharpQuote(respPrefix, scriptBlock),
		csharpQuote(respSuffix, scriptBlock),
		formatCSharpStringArray(flattenHeaderPairs(tp.Response.Headers), scriptBlock),
		tp.Response.StatusCode)
}

func csharpWriteResponseBody(tp traffic.TrafficProfile, respPrefix, respSuffix string, isCore bool) string {
	scriptBlock := !isCore
	var b strings.Builder
	if tp.Response.Encoding == traffic.EncodingRaw {
		b.WriteString("byte[] enc = outWire;\n")
	} else {
		b.WriteString("byte[] enc = EncodeCarrier(outWire);\n")
	}
	if !isCore {
		b.WriteString("context.Response.Clear();\n")
	}
	if tp.Response.Carrier.Type == traffic.CarrierHeader || tp.Response.Carrier.Type == traffic.CarrierCookie {
		fmt.Fprintf(&b, "if (enc != null && enc.Length > %d && (outWire[3] & 0x20) == 0) { outWire = StashResp(outWire); enc = EncodeCarrier(outWire); }\n", traffic.MaxNonBodyCarrierBytes)
		fmt.Fprintf(&b, "if (enc == null || enc.Length > %d) { context.Response.StatusCode = 500; return; }\n", traffic.MaxNonBodyCarrierBytes)
	} else if tp.Response.Encoding != traffic.EncodingRaw {
		b.WriteString("if (enc == null) { context.Response.StatusCode = 500; return; }\n")
	}
	fmt.Fprintf(&b, "context.Response.StatusCode = %d;\n", tp.Response.StatusCode)
	if !hasCacheControlHeader(tp.Response.Headers) {
		if isCore {
			b.WriteString("context.Response.Headers[\"Cache-Control\"] = \"no-store\";\n")
		} else {
			b.WriteString("context.Response.AppendHeader(\"Cache-Control\", \"no-store\");\n")
		}
	}
	for _, kv := range sortedHeaderPairs(tp.Response.Headers) {
		if isCore {
			fmt.Fprintf(&b, "context.Response.Headers[%s] = %s;\n", csharpQuote(kv[0], false), csharpQuote(kv[1], false))
		} else {
			fmt.Fprintf(&b, "context.Response.AppendHeader(%s, %s);\n", csharpQuote(kv[0], true), csharpQuote(kv[1], true))
		}
	}
	if tp.Response.ContentType != "" {
		fmt.Fprintf(&b, "context.Response.ContentType = %s;\n", csharpQuote(tp.Response.ContentType, scriptBlock))
	}
	switch tp.Response.Carrier.Type {
	case traffic.CarrierHeader:
		if isCore {
			fmt.Fprintf(&b, "context.Response.Headers[%s] = Encoding.UTF8.GetString(enc);\n", csharpQuote(tp.Response.Carrier.FieldName, false))
		} else {
			fmt.Fprintf(&b, "context.Response.AppendHeader(%s, Encoding.UTF8.GetString(enc));\n", csharpQuote(tp.Response.Carrier.FieldName, true))
		}
	case traffic.CarrierCookie:
		if isCore {
			fmt.Fprintf(&b, "context.Response.Headers.Append(\"Set-Cookie\", %s + \"=\" + Encoding.UTF8.GetString(enc) + \"; Path=/; HttpOnly\");\n", csharpQuote(tp.Response.Carrier.FieldName, false))
		} else {
			fmt.Fprintf(&b, "context.Response.AppendHeader(\"Set-Cookie\", %s + \"=\" + Encoding.UTF8.GetString(enc) + \"; Path=/; HttpOnly\");\n", csharpQuote(tp.Response.Carrier.FieldName, true))
		}
	case traffic.CarrierTemplate:
		fmt.Fprintf(&b, "byte[] pre = Bytes(%s), suf = Bytes(%s), body = new byte[pre.Length + enc.Length + suf.Length];\nCopy(pre, 0, body, 0, pre.Length); Copy(enc, 0, body, pre.Length, enc.Length); Copy(suf, 0, body, pre.Length + enc.Length, suf.Length);\n",
			csharpQuote(respPrefix, scriptBlock), csharpQuote(respSuffix, scriptBlock))
		if isCore {
			b.WriteString("context.Response.ContentLength = body.Length;\nif (body.Length > 0) await context.Response.Body.WriteAsync(body, context.RequestAborted);\n")
		} else {
			b.WriteString("context.Response.AddHeader(\"Content-Length\", body.Length.ToString());\nif (body.Length > 0) context.Response.OutputStream.Write(body, 0, body.Length);\n")
		}
	default:
		if isCore {
			b.WriteString("context.Response.ContentLength = enc.Length;\nif (enc.Length > 0) await context.Response.Body.WriteAsync(enc, context.RequestAborted);\n")
		} else {
			b.WriteString("context.Response.AddHeader(\"Content-Length\", enc.Length.ToString());\nif (enc.Length > 0) context.Response.OutputStream.Write(enc, 0, enc.Length);\n")
		}
	}
	return b.String()
}

type dotnetIISRequestParts struct {
	rulesDecl  string
	pairVars   string
	matchLoop  string
	bodyBlock  string
	selectExpr string
	decodeLine string
}

func dotnetIISRequestPartsFor(tp traffic.TrafficProfile, scriptBlock bool) dotnetIISRequestParts {
	needPairs := csharpNeedsPairs(tp)
	needMatch := len(tp.Request.Match) > 0
	isBody := traffic.IsBodyCarrier(tp.Request.Carrier.Type)
	parts := dotnetIISRequestParts{}
	if needMatch {
		parts.rulesDecl = "static readonly string[] Rules=" + formatCSharpStringArray(flattenMatchRules(tp.Request.Match), scriptBlock) + ";\n"
	}
	if needPairs {
		parts.pairVars = fmt.Sprintf("Dictionary<string,List<string>> cookies=Cookies(context.Request.Headers[%s]??\"\");\nDictionary<string,List<string>> query=Query(context.Request.Url!=null?context.Request.Url.Query:\"\");\n",
			csharpQuote("Cookie", scriptBlock))
	}
	if needMatch {
		cookieArg, queryArg := "null", "null"
		if needPairs {
			cookieArg, queryArg = "cookies", "query"
		}
		parts.matchLoop = fmt.Sprintf("for (int i=0;gateOk&&i+3<Rules.Length;i+=4)gateOk=Gate(Rules[i],Rules[i+1],Rules[i+2],Rules[i+3],rawCT,context.Request.Path??\"\",context.Request.Headers[Rules[i+1]],%s,%s);\n", cookieArg, queryArg)
	}
	if isBody {
		parts.bodyBlock = fmt.Sprintf(`byte[]body=null;
if (context.Request.ContentLength<=%d){
using (MemoryStream input=new MemoryStream()){
byte[]buffer=new byte[8192];
int total=0,read;
while ((read=context.Request.InputStream.Read(buffer,0,buffer.Length))>0){
total+=read;
if (total>%d)break;
input.Write(buffer,0,read);
}
if (total<=%d)body=input.ToArray();
}
}
`, tp.MaxEncodedRequestBytes(), tp.MaxEncodedRequestBytes(), tp.MaxEncodedRequestBytes())
	}
	parts.selectExpr = csharpSelectExpr(tp, scriptBlock)
	parts.decodeLine = "byte[]wire=carrier;"
	if tp.Request.Encoding != traffic.EncodingRaw {
		parts.decodeLine = "byte[]wire=DecodeCarrier(carrier);"
	}
	return parts
}

func dotnetIISProcessMethod(tp traffic.TrafficProfile, allowedMethods []string, scriptBlock bool) string {
	parts := dotnetIISRequestPartsFor(tp, scriptBlock)
	methodMatch := dotnetMethodMatchExpr("context.Request.HttpMethod", allowedMethods, scriptBlock)
	return fmt.Sprintf(`%sstatic void Process(HttpContext context)
{
byte[]outWire=null;
string rawCT=context.Request.ContentType??"";
%sbool gateOk=%s&&rawCT.Split(';')[0].Trim()==%s;
%sif (gateOk)
{
%s%s
%s
if (wire!=null&&wire.Length>=FrameMin&&wire.Length<=WireMax)
{
try {outWire=ProcessFrame(wire);}catch {outWire=null;}
}
}
if (outWire!=null)
{
WriteResponse(context,outWire);
return;
}
if(context.Request!=null&&context.Request.InputStream!=null&&context.Request.InputStream.CanSeek)context.Request.InputStream.Position=0;
WriteFallback(context);
}
`, parts.rulesDecl, parts.pairVars, methodMatch, csharpQuote(canonicalMediaType(tp.Request.ContentType), scriptBlock),
		parts.matchLoop, parts.bodyBlock, parts.selectExpr, parts.decodeLine)
}

func dotnetAshxTryProcessMethod(tp traffic.TrafficProfile, allowedMethods []string, net45WebSocket bool) string {
	parts := dotnetIISRequestPartsFor(tp, true)
	wsGuard := ""
	if net45WebSocket {
		wsGuard = "if (context.IsWebSocketRequest&&HandleWebSocket(context)){if(context.Items!=null)context.Items[HandledKey]=true;return true;}\n"
	}
	methodMatch := dotnetMethodMatchExpr("context.Request.HttpMethod", allowedMethods, true)
	return fmt.Sprintf(`%spublic bool TryProcessRequest(HttpContext context)
{
if (context==null)return false;
if (context.Items!=null&&context.Items.Contains(HandledKey))return true;
HttpContext previous=_containerContext;
_containerContext=context;
try
{
%sbyte[]outWire=null;
string rawCT=context.Request.ContentType??"";
%sbool gateOk=%s&&rawCT.Split(';')[0].Trim()==%s;
%sif (gateOk)
{
%s%s
%s
if (wire!=null&&wire.Length>=24&&wire.Length<=WireMax)
{
if((wire[3]&0x40)!=0){byte[][]ack=new byte[1][];if(HandleDuplex(context,wire,ack)){if(context.Items!=null)context.Items[HandledKey]=true;if(ack[0]==null)return true;outWire=ack[0];}}
else if(wire.Length>=FrameMin)try {outWire=ProcessFrame(wire);}catch {outWire=null;}
}
}
if (outWire!=null)
{
if (context.Items!=null)context.Items[HandledKey]=true;
WriteResponse(context,outWire);
if (context.ApplicationInstance!=null)context.ApplicationInstance.CompleteRequest();
return true;
}
if(context.Request!=null&&context.Request.InputStream!=null&&context.Request.InputStream.CanSeek)context.Request.InputStream.Position=0;
return false;
}
finally {_containerContext=previous;}
}
`, parts.rulesDecl, wsGuard, parts.pairVars, methodMatch, csharpQuote(canonicalMediaType(tp.Request.ContentType), true),
		parts.matchLoop, parts.bodyBlock, parts.selectExpr, parts.decodeLine)
}

func dotnetIISWriteMembers(tp traffic.TrafficProfile, scriptBlock bool) string {
	respPrefix, respSuffix := splitResponseTemplate(tp.Response)
	fbType := ""
	if tp.Response.FallbackContentType != "" {
		fbType = "context.Response.ContentType=" + csharpQuote(tp.Response.FallbackContentType, scriptBlock) + ";"
		if !strings.Contains(strings.ToLower(tp.Response.FallbackContentType), "charset=") {
			fbType += "context.Response.Charset=" + csharpQuote("", scriptBlock) + ";"
		}
	}
	return fmt.Sprintf(`static void WriteResponse(HttpContext context,byte[]outWire)
{
%s}
static void WriteFallback(HttpContext context)
{
byte[]fb=Bytes(%s);context.Response.Clear();context.Response.StatusCode=%d;%scontext.Response.AddHeader(%s,fb.Length.ToString());if(fb.Length>0)context.Response.OutputStream.Write(fb,0,fb.Length);
}
`, csharpWriteResponseBody(tp, respPrefix, respSuffix, false), csharpQuote(tp.Response.FallbackBody, scriptBlock), tp.Response.FallbackStatus, fbType, csharpQuote("Content-Length", scriptBlock))
}

func GenerateDotNetWithTrafficProfile(pskHex, keyTag, siteBaseIDHex string, tp traffic.TrafficProfile) *BuildResult {
	res, err := GenerateDotNetWithOptions(pskHex, keyTag, siteBaseIDHex, tp, nil)
	if err != nil {
		panic(err)
	}
	return res
}

func GenerateDotNetWithOptions(pskHex, keyTag, siteBaseIDHex string, tp traffic.TrafficProfile, opts *DotNetOptions) (*BuildResult, error) {
	targetVer, err := ResolveDotNetTargetVersion("aspnet-core", opts)
	if err != nil {
		return nil, err
	}
	modern := targetVer == DotNetTargetNet8
	runtimeFlags := 7
	if modern {
		runtimeFlags |= DotNetFlagNet8
	}
	respPrefix, respSuffix := splitResponseTemplate(tp.Response)
	reqCT := canonicalMediaType(tp.Request.ContentType)
	needReqChunk := !traffic.IsBodyCarrier(tp.Request.Carrier.Type)
	needRespPull := tp.Response.Carrier.Type == traffic.CarrierHeader || tp.Response.Carrier.Type == traffic.CarrierCookie
	bootstrap := dotnetBootstrapTemplateFor(runtimeFlags, modern, `static AssemblyLoadContext LoadContext;`, `AssemblyLoadContext alc=new AssemblyLoadContext("app-connector-"+Tag,isCollectible:true);
context=alc;
try {
using (MemoryStream input=new MemoryStream(raw,false))
{
Assembly assembly=alc.LoadFromStream(input);
Type connectorType=assembly.GetType("NoOneConnector",true);
if (inline) return Activator.CreateInstance(connectorType,new object[]{Psk,Site,RuntimeFlags,null});
StreamHost.HostHook hook=new StreamHost.HostHook();
object connector=Activator.CreateInstance(connectorType,new object[]{Psk,Site,RuntimeFlags,hook});
hook.Bind(connector,SiteID);
return connector;
}
} catch { alc.Unload(); context=null; throw; }`, `object oldConn=Connector;AssemblyLoadContext oldCtx=LoadContext;
Connector=created;ConnectorDigest=Slice(digest,0,32);LoadContext=(AssemblyLoadContext)nextCtx;
if(oldConn!=null)FillRandom(BootID);StreamHost.Uninstall();if(oldConn!=null)try{oldConn.Equals(new object[]{"shutdown"});}catch{}
oldCtx?.Unload();`, `if(inlineCtx!=null)((AssemblyLoadContext)inlineCtx).Unload();`, needReqChunk, needRespPull)

	needPairs := csharpNeedsPairs(tp)
	needMatch := len(tp.Request.Match) > 0
	isBody := traffic.IsBodyCarrier(tp.Request.Carrier.Type)

	rulesDecl := ""
	if needMatch {
		rulesDecl = "static readonly string[]Rules=" + formatCSharpStringArray(flattenMatchRules(tp.Request.Match), false) + ";\n"
	}
	pairVars := ""
	gateArgs := "context,isStream"
	gateSig := "HttpContext context,bool isStream"
	if needPairs {
		pairVars = "var cookies=Cookies(context.Request.Headers[\"Cookie\"].ToString());\nvar query=Query(context.Request.QueryString.Value??\"\");\n"
		gateArgs = "context,cookies,query,isStream"
		gateSig = "HttpContext context,Dictionary<string,List<string>>cookies,Dictionary<string,List<string>>query,bool isStream"
	}
	bodyBlock := ""
	rewindBlock := ""
	if isBody {
		bodyBlock = fmt.Sprintf(`byte[]body=null;
var declaredLen=context.Request.ContentLength;
if (declaredLen.HasValue&&declaredLen.Value>%d){await next();return;}
context.Request.EnableBuffering(bufferThreshold:%d);
using (var input=new MemoryStream()){
var buffer=new byte[8192];
int total=0,read;
while ((read=await context.Request.Body.ReadAsync(buffer.AsMemory(0,buffer.Length),context.RequestAborted))>0){
total+=read;
if (total>%d){body=null;break;}
input.Write(buffer,0,read);
}
if (total<=%d)body=input.ToArray();
}
`, tp.MaxEncodedRequestBytes(), tp.MaxEncodedRequestBytes(), tp.MaxEncodedRequestBytes(), tp.MaxEncodedRequestBytes())
		rewindBlock = "context.Request.Body.Position=0;\n"
	}
	decodeLine := "byte[]wire=carrier;"
	if tp.Request.Encoding != traffic.EncodingRaw {
		decodeLine = "byte[]wire=DecodeCarrier(carrier);"
	}
	matchLoop := ""
	if needMatch {
		cookieArg, queryArg := "null", "null"
		if needPairs {
			cookieArg, queryArg = "cookies", "query"
		}
		matchLoop = fmt.Sprintf(`for (int i=0;i+3<Rules.Length;i+=4){
if (isStream&&Rules[i]=="content_type")continue;
if (!Gate(Rules[i],Rules[i+1],Rules[i+2],Rules[i+3],rawCT,context.Request.Path.Value??"",context.Request.Headers[Rules[i+1]],%s,%s))return false;
}
`, cookieArg, queryArg)
	}

	allowedMethods := resolveDotNetAllowedMethods(tp, opts)
	methodMatch := dotnetMethodMatchExpr("context.Request.Method", allowedMethods, false)
	content := fmt.Sprintf(`using System;
using System.Collections.Generic;
using System.IO;
using System.IO.Compression;
using System.Reflection;
using System.Runtime.Loader;
using System.Security.Cryptography;
using System.Text;
using System.Threading;
using System.Threading.Tasks;
using Microsoft.AspNetCore.Http;
using Microsoft.AspNetCore.Routing;
namespace NoOne.Management
{
public static class NoOneManagementExtensions
{
const string Secret=%s;
const string SiteID=%s;
const string Tag=%s;
const int FrameMin=64;
const int WireMax=%d;
const string CfgReqMethod=%s;
static readonly object HandledKey=new object();
%spublic static void RegisterContainerComponent(object component){StreamHost.RegisterContainerComponent(component,SiteID);}
public static void RegisterManagedContainerComponent(object component){StreamHost.RegisterManagedContainerComponent(component,SiteID);}
public static object[] ContainerRegistrationSnapshot(){return StreamHost.ContainerRegistrationSnapshot();}
public static bool ContainerSetEnabled(object component,bool enabled){return StreamHost.ContainerSetEnabled(component,enabled);}
public static bool ContainerRemoveRegistration(object component){return StreamHost.ContainerRemoveRegistration(component);}
public static RequestDelegate UseNoOneManagement(this RequestDelegate next){if(next==null)throw new ArgumentNullException(nameof(next));return context=>HandleAsync(context,()=>next(context));}
public static async Task HandleAsync(HttpContext context,Func<Task>next)
{
if(context.Items.ContainsKey(HandledKey)){await next();return;}
context.Items[HandledKey]=true;
HttpContext previousContext=StreamHost.CurrentContext.Value;
StreamHost.CurrentContext.Value=context;
StreamHost.CaptureServices(context);
try {
bool isStream=StreamHost.IsStream(context);
%sif (!CheckGate(%s)){await next();return;}
if (isStream&&await StreamHost.HandleStream(context,next))return;
%s%s
%s
if (wire!=null&&wire.Length>=24&&wire.Length<=WireMax)
{
byte[]outWire=null;
byte[][]ack=new byte[1][];
if((wire[3]&0x40)!=0){if(await StreamHost.HandleDuplex(context,wire,ack)){if(ack[0]==null)return;outWire=ack[0];}}
else if(wire.Length>=FrameMin)try {outWire=ProcessFrame(wire);}catch {outWire=null;}
if (outWire!=null)
{
await WriteResponse(context,outWire);
return;
}
}
%sawait next();
}
finally {StreamHost.CurrentContext.Value=previousContext;context.Items.Remove(HandledKey);}
}
static object[] DuplexFormat(){return %s;}
static async Task WriteResponse(HttpContext context,byte[]outWire)
{
%s}
static bool CheckGate(%s)
{
string rawCT=context.Request.ContentType??"";
if (!isStream&&(!%s||rawCT.Split(';')[0].Trim()!=%s))return false;
%sreturn true;
}
%s%s%s}
}
`,
		QuoteDoubleString(pskHex),
		QuoteDoubleString(siteBaseIDHex),
		QuoteDoubleString(keyTag),
		traffic.MaxWireFrameBytes,
		QuoteDoubleString(allowedMethods[0]),
		rulesDecl,
		pairVars,
		gateArgs,
		bodyBlock,
		csharpSelectExpr(tp, false),
		decodeLine,
		rewindBlock,
		csharpDuplexFormat(tp, respPrefix, respSuffix, false),
		csharpWriteResponseBody(tp, respPrefix, respSuffix, true),
		gateSig,
		methodMatch,
		QuoteDoubleString(reqCT),
		matchLoop,
		CsharpTrafficHelpersFor(tp, false),
		dotnetCoreHostTemplate,
		bootstrap,
	)
	content = compactCSharpSource(content)
	deployGuide := `### ASP.NET Core Deployment Guide
1. Add ` + "`NoOneMiddleware.cs`" + ` to your ASP.NET Core project and import ` + "`NoOne.Management`" + `.
2. Register the middleware early in ` + "`Program.cs`" + ` (after ` + "`app.UseWebSockets()`" + ` when using a WebSocket stream profile, and before terminal endpoint routing such as ` + "`app.MapControllers()`" + ` / ` + "`app.MapGet(...)`" + `):

` + "```csharp" + `
using NoOne.Management;

var builder = WebApplication.CreateBuilder(args);
var app = builder.Build();

app.UseWebSockets(); // Required before middleware when WebSocket transport is enabled
app.Use(next => next.UseNoOneManagement());

app.MapGet("/", () => "ok");
app.Run();
` + "```" + `

3. Configure the application endpoint URL and connection contract in NoOne Control.`
	rollbackGuide := `### ASP.NET Core Rollback Guide
1. Remove ` + "`app.Use(next => next.UseNoOneManagement());`" + ` and ` + "`NoOneMiddleware.cs`" + ` from the project, then redeploy.`
	return &BuildResult{
		Runtime:       "dotnet",
		Profile:       "aspnet-core",
		Filename:      "NoOneMiddleware.cs",
		ContentType:   "text/plain; charset=utf-8",
		Content:       content,
		DeployGuide:   deployGuide,
		RollbackGuide: rollbackGuide,
		SHA256:        SHA256HexString(content),
	}, nil
}

func GenerateDotNetAshxWithTrafficProfile(pskHex, keyTag, siteBaseIDHex string, tp traffic.TrafficProfile) *BuildResult {
	res, err := GenerateDotNetAshxWithOptions(pskHex, keyTag, siteBaseIDHex, tp, nil)
	if err != nil {
		panic(err)
	}
	return res
}

func GenerateDotNetAshxWithOptions(pskHex, keyTag, siteBaseIDHex string, tp traffic.TrafficProfile, opts *DotNetOptions) (*BuildResult, error) {
	targetVer, err := ResolveDotNetTargetVersion("iis-ashx", opts)
	if err != nil {
		return nil, err
	}
	net45 := targetVer == DotNetTargetNet45
	runtimeFlags := 4
	if net45 {
		runtimeFlags |= DotNetFlagNet45
	}
	respPrefix, respSuffix := splitResponseTemplate(tp.Response)
	needReqChunk := !traffic.IsBodyCarrier(tp.Request.Carrier.Type)
	needRespPull := tp.Response.Carrier.Type == traffic.CarrierHeader || tp.Response.Carrier.Type == traffic.CarrierCookie
	bootstrap := dotnetBootstrapTemplateFor(runtimeFlags, false, "", `Assembly assembly=Assembly.Load(raw);
Type connectorType=assembly.GetType("NoOneConnector",true);
HostHook hook=inline?null:new HostHook();
object connector=Activator.CreateInstance(connectorType,new object[]{Psk,Site,RuntimeFlags,hook});
if(!inline)hook.Bind(connector,SiteID);
context=null;
return connector;`, `object oldConn=Connector;
Connector=created;ConnectorDigest=Slice(digest,0,32);
if(oldConn!=null)FillRandom(BootID);object oldBridge=_streamBridge;_streamBridge=null;if(oldBridge!=null)try{oldBridge.Equals(new object[]{"shutdown"});}catch{}if(oldConn!=null)try{oldConn.Equals(new object[]{"shutdown"});}catch{}`, "", needReqChunk, needRespPull)

	fbType := ""
	if tp.Response.FallbackContentType != "" {
		fbType = "context.Response.ContentType=" + QuoteScriptBlockDoubleString(tp.Response.FallbackContentType) + ";"
	}
	ashxHost := strings.NewReplacer(
		"%DUPLEX_FORMAT%", csharpDuplexFormat(tp, respPrefix, respSuffix, true),
		"%ASHX_WRITE_RESPONSE%", csharpWriteResponseBody(tp, respPrefix, respSuffix, false),
		"%FB_STATUS%", fmt.Sprintf("%d", tp.Response.FallbackStatus),
		"%FB_TYPE%", fbType,
		"%FB_BODY%", QuoteScriptBlockDoubleString(tp.Response.FallbackBody),
	).Replace(dotnetAshxHostTemplate)
	wsUsings := ""
	wsHelper := ""
	if net45 {
		wsUsings = "using System.Threading.Tasks;\nusing System.Web.WebSockets;\n"
		wsHelper = dotnetAshxNet45WsMethod
	}

	allowedMethods := resolveDotNetAllowedMethods(tp, opts)
	content := fmt.Sprintf(`<%%@ WebHandler Language="C#" Class="NoOneAspNetHandler" %%>
using System;
using System.Collections.Generic;
using System.IO;
using System.IO.Compression;
using System.Reflection;
using System.Security.Cryptography;
using System.Text;
using System.Threading;
%susing System.Web;
public sealed class NoOneAspNetHandler:IHttpHandler
{
const string Secret=%s;
const string SiteID=%s;
const string Tag=%s;
const int FrameMin=64;
const int WireMax=%d;
const string CfgReqMethod=%s;
private static readonly object HandledKey=new object();
public bool IsReusable{get{return true;}}
public void ProcessRequest(HttpContext context)
{
if (!TryProcessRequest(context))WriteFallback(context);
}
%s%s
%s%s%s}
`,
		wsUsings,
		QuoteScriptBlockDoubleString(pskHex),
		QuoteScriptBlockDoubleString(siteBaseIDHex),
		QuoteScriptBlockDoubleString(keyTag),
		traffic.MaxWireFrameBytes,
		QuoteScriptBlockDoubleString(allowedMethods[0]),
		wsHelper,
		dotnetAshxTryProcessMethod(tp, allowedMethods, net45),
		CsharpTrafficHelpersFor(tp, false),
		ashxHost,
		bootstrap,
	)
	content = compactCSharpSource(content)

	deployGuide := `### IIS Handler Deployment Guide
1. Deploy noone.ashx to the IIS application root.
2. Configure the handler URL and connection contract in NoOne Control.`
	rollbackGuide := `### IIS Handler Rollback Guide
1. Delete noone.ashx from the IIS application root.`
	return &BuildResult{
		Runtime:       "dotnet",
		Profile:       "iis-ashx",
		Filename:      "noone.ashx",
		ContentType:   "text/plain; charset=utf-8",
		Content:       content,
		DeployGuide:   deployGuide,
		RollbackGuide: rollbackGuide,
		SHA256:        SHA256HexString(content),
	}, nil
}

func GenerateDotNetAspxWithTrafficProfile(pskHex, keyTag, siteBaseIDHex string, tp traffic.TrafficProfile) *BuildResult {
	res, err := GenerateDotNetAspxWithOptions(pskHex, keyTag, siteBaseIDHex, tp, nil)
	if err != nil {
		panic(err)
	}
	return res
}

func GenerateDotNetAspxWithOptions(pskHex, keyTag, siteBaseIDHex string, tp traffic.TrafficProfile, opts *DotNetOptions) (*BuildResult, error) {
	targetVer, err := ResolveDotNetTargetVersion("iis-aspx", opts)
	if err != nil {
		return nil, err
	}
	runtimeFlags := 8
	if targetVer == DotNetTargetNet45 {
		runtimeFlags |= DotNetFlagNet45
	}
	needReqChunk := !traffic.IsBodyCarrier(tp.Request.Carrier.Type)
	needRespPull := tp.Response.Carrier.Type == traffic.CarrierHeader || tp.Response.Carrier.Type == traffic.CarrierCookie
	bootstrap := dotnetBootstrapTemplateFor(runtimeFlags, false, "", `Assembly assembly=Assembly.Load(raw);
Type connectorType=assembly.GetType("NoOneConnector",true);
context=null;
return Activator.CreateInstance(connectorType,new object[]{Psk,Site,RuntimeFlags,null});`, `object oldConn=Connector;
Connector=created;ConnectorDigest=Slice(digest,0,32);
if(oldConn!=null){FillRandom(BootID);try{oldConn.Equals(new object[]{"shutdown"});}catch{}}`, "", needReqChunk, needRespPull)
	allowedMethods := resolveDotNetAllowedMethods(tp, opts)
	content := fmt.Sprintf(`<%%@ Page Language="C#" %%>
<%%@ Import Namespace="System" %%>
<%%@ Import Namespace="System.Collections.Generic" %%>
<%%@ Import Namespace="System.IO" %%>
<%%@ Import Namespace="System.IO.Compression" %%>
<%%@ Import Namespace="System.Reflection" %%>
<%%@ Import Namespace="System.Security.Cryptography" %%>
<%%@ Import Namespace="System.Text" %%>
<%%@ Import Namespace="System.Web" %%>
<script runat="server">
const string Secret=%s;
const string SiteID=%s;
const string Tag=%s;
const int FrameMin=64;
const int WireMax=%d;
const string CfgReqMethod=%s;
protected void Page_Load(object sender,EventArgs e)
{
HttpContext context=HttpContext.Current;
if (context==null)return;
Process(context);
context.Response.End();
}
%s%s%s%s
</script>
`,
		QuoteScriptBlockDoubleString(pskHex),
		QuoteScriptBlockDoubleString(siteBaseIDHex),
		QuoteScriptBlockDoubleString(keyTag),
		traffic.MaxWireFrameBytes,
		QuoteScriptBlockDoubleString(allowedMethods[0]),
		dotnetIISProcessMethod(tp, allowedMethods, true),
		CsharpTrafficHelpersFor(tp, false),
		dotnetIISWriteMembers(tp, true),
		bootstrap,
	)
	content = compactCSharpSource(content)
	deployGuide := `### IIS Web Forms Deployment Guide
1. Deploy noone.aspx to the IIS application root.
2. Configure the page URL and connection contract in NoOne Control.`
	rollbackGuide := `### IIS Web Forms Rollback Guide
1. Delete noone.aspx from the IIS application root.`
	return &BuildResult{
		Runtime:       "dotnet",
		Profile:       "iis-aspx",
		Filename:      "noone.aspx",
		ContentType:   "text/plain; charset=utf-8",
		Content:       content,
		DeployGuide:   deployGuide,
		RollbackGuide: rollbackGuide,
		SHA256:        SHA256HexString(content),
	}, nil
}

func soapActionMethodAttr(tp traffic.TrafficProfile) string {
	for _, rule := range tp.Request.Match {
		if rule.Location == "header" && strings.EqualFold(strings.TrimSpace(rule.Name), "SOAPAction") {
			action := strings.Trim(strings.TrimSpace(rule.Value), `"`)
			if action != "" && action != "http://tempuri.org/Execute" {
				return "[SoapDocumentMethod(Action=" + QuoteDoubleString(action) + ")]\n"
			}
		}
	}
	return ""
}

func GenerateDotNetAsmxWithTrafficProfile(pskHex, keyTag, siteBaseIDHex string, tp traffic.TrafficProfile) *BuildResult {
	res, err := GenerateDotNetAsmxWithOptions(pskHex, keyTag, siteBaseIDHex, tp, nil)
	if err != nil {
		panic(err)
	}
	return res
}

func GenerateDotNetAsmxWithOptions(pskHex, keyTag, siteBaseIDHex string, tp traffic.TrafficProfile, opts *DotNetOptions) (*BuildResult, error) {
	targetVer, err := ResolveDotNetTargetVersion("iis-asmx", opts)
	if err != nil {
		return nil, err
	}
	runtimeFlags := 16
	if targetVer == DotNetTargetNet45 {
		runtimeFlags |= DotNetFlagNet45
	}
	needReqChunk := !traffic.IsBodyCarrier(tp.Request.Carrier.Type)
	needRespPull := tp.Response.Carrier.Type == traffic.CarrierHeader || tp.Response.Carrier.Type == traffic.CarrierCookie
	bootstrap := dotnetBootstrapTemplateFor(runtimeFlags, false, "", `Assembly assembly=Assembly.Load(raw);
Type connectorType=assembly.GetType("NoOneConnector",true);
context=null;
return Activator.CreateInstance(connectorType,new object[]{Psk,Site,RuntimeFlags,null});`, `object oldConn=Connector;
Connector=created;ConnectorDigest=Slice(digest,0,32);
if(oldConn!=null){FillRandom(BootID);try{oldConn.Equals(new object[]{"shutdown"});}catch{}}`, "", needReqChunk, needRespPull)
	allowedMethods := resolveDotNetAllowedMethods(tp, opts)
	content := fmt.Sprintf(`<%%@ WebService Language="C#" Class="NoOneAsmxService" %%>
using System;
using System.Collections.Generic;
using System.IO;
using System.IO.Compression;
using System.Reflection;
using System.Security.Cryptography;
using System.Text;
using System.Web;
using System.Web.Services;
using System.Web.Services.Protocols;
public sealed class NoOneSoapExtension : SoapExtension
{
public override object GetInitializer(Type serviceType){return null;}
public override object GetInitializer(LogicalMethodInfo methodInfo,SoapExtensionAttribute attribute){return null;}
public override void Initialize(object initializer){}
public override Stream ChainStream(Stream stream)
{
NoOneAsmxService.ProcessCurrentRequest();
return base.ChainStream(stream);
}
public override void ProcessMessage(SoapMessage message)
{
if (message.Stage==SoapMessageStage.BeforeDeserialize)NoOneAsmxService.ProcessCurrentRequest();
}
}
[AttributeUsage(AttributeTargets.Method)]
public sealed class NoOneSoapGateAttribute : SoapExtensionAttribute
{
public override Type ExtensionType{get{return typeof(NoOneSoapExtension);}}
public override int Priority{get{return 0;}set{}}
}
[WebService(Namespace="http://tempuri.org/")]
[WebServiceBinding(ConformsTo=WsiProfiles.BasicProfile1_1)]
public class NoOneAsmxService : WebService
{
const string Secret=%s;
const string SiteID=%s;
const string Tag=%s;
const int FrameMin=64;
const int WireMax=%d;
const string CfgReqMethod=%s;
static readonly object HandledKey=new object();
%s%s%s%s
internal static void ProcessCurrentRequest()
{
HttpContext context=HttpContext.Current;
if (context==null||context.Items[HandledKey]!=null)return;
context.Items[HandledKey]=true;
try {Process(context);}
finally {context.Items.Remove(HandledKey);}
context.Response.End();
}
[WebMethod]
%s[NoOneSoapGate]
public string Execute(){ProcessCurrentRequest();return "ok";}
}
`,
		QuoteDoubleString(pskHex),
		QuoteDoubleString(siteBaseIDHex),
		QuoteDoubleString(keyTag),
		traffic.MaxWireFrameBytes,
		QuoteDoubleString(allowedMethods[0]),
		dotnetIISProcessMethod(tp, allowedMethods, false),
		CsharpTrafficHelpersFor(tp, false),
		dotnetIISWriteMembers(tp, false),
		bootstrap,
		soapActionMethodAttr(tp),
	)
	content = compactCSharpSource(content)
	deployGuide := `### IIS SOAP Service Deployment Guide
1. Deploy noone.asmx to the IIS application root.
2. Configure the SOAP endpoint URL and connection contract in NoOne Control.`
	rollbackGuide := `### IIS SOAP Service Rollback Guide
1. Delete noone.asmx from the IIS application root.`
	return &BuildResult{
		Runtime:       "dotnet",
		Profile:       "iis-asmx",
		Filename:      "noone.asmx",
		ContentType:   "text/plain; charset=utf-8",
		Content:       content,
		DeployGuide:   deployGuide,
		RollbackGuide: rollbackGuide,
		SHA256:        SHA256HexString(content),
	}, nil
}
