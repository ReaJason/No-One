package hooks

import (
	"fmt"
	"strings"

	"noone/internal/comm/traffic"
)

func formatES3StringArray(items []string) string {
	var result strings.Builder
	result.WriteByte('[')
	for index, item := range items {
		if index > 0 {
			result.WriteString(", ")
		}
		result.WriteString(QuoteScriptBlockDoubleString(item))
	}
	result.WriteByte(']')
	return result.String()
}

func GenerateASPWithTrafficProfile(pskHex, siteBaseIDHex string, tp traffic.TrafficProfile) *BuildResult {
	return GenerateASPWithConnTag(pskHex, siteBaseIDHex, "default", tp)
}

func GenerateASPWithConnTag(pskHex, siteBaseIDHex, connTag string, tp traffic.TrafficProfile) *BuildResult {
	responsePrefix, responseSuffix := splitResponseTemplate(tp.Response)
	content := fmt.Sprintf(`<%%@ Language="JScript" %%><%%
(function () {
var NN_CONN_TAG = %s;
var NN_PSK_HEX = %s;
var NN_SITE_BASE_ID_HEX = %s;
var NN_REQ_METHOD = %s;
var NN_REQ_CT = %s;
var NN_REQ_MATCH = %s;
var NN_REQ_CARRIER = %s;
var NN_REQ_FIELD = %s;
var NN_REQ_LEFT = %s;
var NN_REQ_RIGHT = %s;
var NN_REQ_ENC = %s;
var NN_MAX_REQ = %d;
var NN_RESP_STATUS = %d;
var NN_RESP_CT = %s;
var NN_RESP_HEADERS = %s;
var NN_RESP_HAS_CC = %t;
var NN_RESP_CARRIER = %s;
var NN_RESP_FIELD = %s;
var NN_RESP_PREFIX = %s;
var NN_RESP_SUFFIX = %s;
var NN_RESP_ENC = %s;
var NN_FB_STATUS = %d;
var NN_FB_CT = %s;
var NN_FB_BODY = %s;
`, QuoteScriptBlockDoubleString(connTag), QuoteScriptBlockDoubleString(pskHex), QuoteScriptBlockDoubleString(siteBaseIDHex), QuoteScriptBlockDoubleString(tp.Request.Method), QuoteScriptBlockDoubleString(canonicalMediaType(tp.Request.ContentType)), formatES3StringArray(flattenMatchRules(tp.Request.Match)), QuoteScriptBlockDoubleString(tp.Request.Carrier.Type), QuoteScriptBlockDoubleString(tp.Request.Carrier.FieldName), QuoteScriptBlockDoubleString(tp.Request.Carrier.LeftAnchor), QuoteScriptBlockDoubleString(tp.Request.Carrier.RightAnchor), QuoteScriptBlockDoubleString(tp.Request.Encoding), tp.MaxEncodedRequestBytes(), tp.Response.StatusCode, QuoteScriptBlockDoubleString(tp.Response.ContentType), formatES3StringArray(flattenHeaderPairs(tp.Response.Headers)), hasCacheControlHeader(tp.Response.Headers), QuoteScriptBlockDoubleString(tp.Response.Carrier.Type), QuoteScriptBlockDoubleString(tp.Response.Carrier.FieldName), QuoteScriptBlockDoubleString(responsePrefix), QuoteScriptBlockDoubleString(responseSuffix), QuoteScriptBlockDoubleString(tp.Response.Encoding), tp.Response.FallbackStatus, QuoteScriptBlockDoubleString(tp.Response.FallbackContentType), QuoteScriptBlockDoubleString(tp.Response.FallbackBody)) + aspPrimitives(tp) + aspBootstrapRuntimePrefix + aspBootstrapHTTPSuffix(tp) + "\n})();\n%>\n"
	finalContent := compactTemplateWhitespace(aspRemoveUnusedConfiguration(content))
	return &BuildResult{Runtime: "asp", Profile: "standalone", Filename: "noone.asp", ContentType: "text/plain; charset=utf-8", Content: finalContent, DeployGuide: "### Classic ASP Deployment Guide\n1. Deploy noone.asp to the IIS Classic ASP application root.\n2. Configure the endpoint URL and connection contract in NoOne.", RollbackGuide: "### Classic ASP Rollback Guide\n1. Delete noone.asp from the IIS application root.", SHA256: SHA256HexString(finalContent)}
}

func aspRemoveUnusedConfiguration(source string) string {
	lines := strings.Split(source, "\n")
	for index, line := range lines {
		trimmed := strings.TrimSpace(line)
		if !strings.HasPrefix(trimmed, "var NN_") {
			continue
		}
		before, _, ok := strings.Cut(trimmed, " = ")
		if !ok {
			continue
		}
		name := strings.TrimPrefix(before, "var ")
		runtime := strings.Join(lines[index+1:], "\n")
		if !strings.Contains(runtime, name) {
			lines[index] = ""
		}
	}
	return strings.Join(lines, "\n")
}

const aspBootstrapPrimitives = `
var NN_SHA_K = [0x428a2f98,0x71374491,0xb5c0fbcf,0xe9b5dba5,0x3956c25b,0x59f111f1,0x923f82a4,0xab1c5ed5,0xd807aa98,0x12835b01,0x243185be,0x550c7dc3,0x72be5d74,0x80deb1fe,0x9bdc06a7,0xc19bf174,
0xe49b69c1,0xefbe4786,0x0fc19dc6,0x240ca1cc,0x2de92c6f,0x4a7484aa,0x5cb0a9dc,0x76f988da,0x983e5152,0xa831c66d,0xb00327c8,0xbf597fc7,0xc6e00bf3,0xd5a79147,0x06ca6351,0x14292967,
0x27b70a85,0x2e1b2138,0x4d2c6dfc,0x53380d13,0x650a7354,0x766a0abb,0x81c2c92e,0x92722c85,0xa2bfe8a1,0xa81a664b,0xc24b8b70,0xc76c51a3,0xd192e819,0xd6990624,0xf40e3585,0x106aa070,
0x19a4c116,0x1e376c08,0x2748774c,0x34b0bcb5,0x391c0cb3,0x4ed8aa4a,0x5b9cca4f,0x682e6ff3,0x748f82ee,0x78a5636f,0x84c87814,0x8cc70208,0x90befffa,0xa4506ceb,0xbef9a3f7,0xc67178f2];
function nnUtf8Bytes(s) {
var out = [], i, c;
for (i = 0; i < s.length; i++) {
c = s.charCodeAt(i);
if (c < 128) out.push(c);
else if (c < 2048) out.push(192 | c >> 6, 128 | c & 63);
else out.push(224 | c >> 12, 128 | c >> 6 & 63, 128 | c & 63);
}
return out;
}
function nnUtf8Text(b, off, n) {
var out = "", i = off, end = off + n, c;
while (i < end) {
c = b[i++] & 255;
if (c < 128) out += String.fromCharCode(c);
else if ((c & 224) === 192 && i < end) out += String.fromCharCode((c & 31) << 6 | b[i++] & 63);
else if ((c & 240) === 224 && i + 1 < end) out += String.fromCharCode((c & 15) << 12 | (b[i++] & 63) << 6 | b[i++] & 63);
else out += String.fromCharCode(c);
}
return out;
}
var nn1252 = {8364:128,8218:130,402:131,8222:132,8230:133,8224:134,8225:135,710:136,8240:137,352:138,8249:139,338:140,381:142,8216:145,8217:146,8220:147,8221:148,8226:149,8211:150,8212:151,732:152,8482:153,353:154,8250:155,339:156,382:158,376:159};
function nnRawBytes(s) {
var out = [], i, c;
for (i = 0; i < s.length; i++) { c = s.charCodeAt(i); out[i] = c > 255 ? (nn1252[c] || c & 255) : c; }
return out;
}
function nnRawText(b) {
var out = "", i;
for (i = 0; i < b.length; i++) out += String.fromCharCode(b[i] & 255);
return out;
}
function nnHexBytes(h) {
var out = [], i;
for (i = 0; i < h.length; i += 2) out.push(parseInt(h.substr(i, 2), 16));
return out;
}
function nnHexText(b) {
var a = "0123456789abcdef", out = "", i;
for (i = 0; i < b.length; i++) out += a.charAt(b[i] >> 4) + a.charAt(b[i] & 15);
return out;
}
function nnU32(b, o) { return b[o] * 16777216 + (b[o + 1] << 16) + (b[o + 2] << 8) + b[o + 3]; }
function nnPutU32(b, o, v) { b[o] = v >>> 24 & 255; b[o + 1] = v >>> 16 & 255; b[o + 2] = v >>> 8 & 255; b[o + 3] = v & 255; }
function nnRotR(v, n) { return v >>> n | v << 32 - n; }
function nnSha256(msg) {
var len = msg.length, plen = Math.floor((len + 72) / 64) * 64, p = msg.slice(0), w = [], i, o;
p[len] = 128;
for (i = len + 1; i < plen; i++) p[i] = 0;
nnPutU32(p, plen - 8, Math.floor(len / 536870912));
nnPutU32(p, plen - 4, len * 8);
var h = [0x6a09e667, 0xbb67ae85, 0x3c6ef372, 0xa54ff53a, 0x510e527f, 0x9b05688c, 0x1f83d9ab, 0x5be0cd19];
for (o = 0; o < plen; o += 64) {
for (i = 0; i < 16; i++) w[i] = nnU32(p, o + i * 4) | 0;
for (i = 16; i < 64; i++) {
var x = w[i - 15], y = w[i - 2];
w[i] = w[i - 16] + (nnRotR(x, 7) ^ nnRotR(x, 18) ^ x >>> 3) + w[i - 7] + (nnRotR(y, 17) ^ nnRotR(y, 19) ^ y >>> 10) | 0;
}
var a = h[0], b = h[1], c = h[2], d = h[3], e = h[4], f = h[5], g = h[6], k = h[7];
for (i = 0; i < 64; i++) {
var t1 = k + (nnRotR(e, 6) ^ nnRotR(e, 11) ^ nnRotR(e, 25)) + ((e & f) ^ (~e & g)) + NN_SHA_K[i] + w[i] | 0;
var t2 = (nnRotR(a, 2) ^ nnRotR(a, 13) ^ nnRotR(a, 22)) + ((a & b) ^ (a & c) ^ (b & c)) | 0;
k = g; g = f; f = e; e = d + t1 | 0; d = c; c = b; b = a; a = t1 + t2 | 0;
}
h[0] += a; h[1] += b; h[2] += c; h[3] += d; h[4] += e; h[5] += f; h[6] += g; h[7] += k;
}
var out = [];
for (i = 0; i < 8; i++) nnPutU32(out, i * 4, h[i]);
return out;
}
function nnHmac(key, data) {
if (key.length > 64) key = nnSha256(key);
var ip = [], op = [], i;
for (i = 0; i < 64; i++) { ip[i] = (i < key.length ? key[i] : 0) ^ 54; op[i] = (i < key.length ? key[i] : 0) ^ 92; }
return nnSha256(op.concat(nnSha256(ip.concat(data))));
}
function nnQR(w, a, b, c, d) {
w[a] += w[b]; w[d] ^= w[a]; w[d] = w[d] << 16 | w[d] >>> 16;
w[c] += w[d]; w[b] ^= w[c]; w[b] = w[b] << 12 | w[b] >>> 20;
w[a] += w[b]; w[d] ^= w[a]; w[d] = w[d] << 8 | w[d] >>> 24;
w[c] += w[d]; w[b] ^= w[c]; w[b] = w[b] << 7 | w[b] >>> 25;
}
function nnChaCha20(key, ctr, nonce, src) {
var st = [0x61707865, 0x3320646e, 0x79622d32, 0x6b206574, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0], out = [], o, i, r;
for (i = 0; i < 8; i++) st[i + 4] = key[i * 4] | key[i * 4 + 1] << 8 | key[i * 4 + 2] << 16 | key[i * 4 + 3] << 24;
for (i = 0; i < 3; i++) st[i + 13] = nonce[i * 4] | nonce[i * 4 + 1] << 8 | nonce[i * 4 + 2] << 16 | nonce[i * 4 + 3] << 24;
for (o = 0; o < src.length; o += 64) {
st[12] = ctr++;
var w = st.slice(0);
for (r = 0; r < 10; r++) {
nnQR(w, 0, 4, 8, 12); nnQR(w, 1, 5, 9, 13); nnQR(w, 2, 6, 10, 14); nnQR(w, 3, 7, 11, 15);
nnQR(w, 0, 5, 10, 15); nnQR(w, 1, 6, 11, 12); nnQR(w, 2, 7, 8, 13); nnQR(w, 3, 4, 9, 14);
}
for (i = 0; i < 64 && o + i < src.length; i++) out[o + i] = src[o + i] ^ ((w[i >>> 2] + st[i >>> 2]) >>> ((i & 3) << 3) & 255);
}
return out;
}
function nnReqBin(v) {
if (v && typeof v.length === "number") return v;
var s = Server.CreateObject("ADODB.Stream");
s.Type = 1; s.Open(); s.Write(v); s.Position = 0; s.Type = 2; s.Charset = "iso-8859-1";
var t = s.ReadText(); s.Close();
return nnRawBytes(t);
}
function nnRespBin(b) {
if (typeof Server === "undefined" || !Server || typeof Server.CreateObject === "undefined") return b;
var s = Server.CreateObject("ADODB.Stream");
s.Type = 2; s.Charset = "iso-8859-1"; s.Open(); s.WriteText(nnRawText(b)); s.Position = 0; s.Type = 1;
var out = s.Read(); s.Close();
return out;
}
function nnTrim(s) { return ("" + (s || "")).replace(/^\s+|\s+$/g, ""); }
`
const aspBase64Primitives = `
function nnB64Bytes(s) {
s = nnTrim(s).replace(/-/g, "+").replace(/_/g, "/");
while (s.length % 4) s += "=";
if (!/^[A-Za-z0-9+\/]+={0,2}$/.test(s)) return null;
var al = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/", out = [], i;
for (i = 0; i < s.length; i += 4) {
var a = al.indexOf(s.charAt(i)), b = al.indexOf(s.charAt(i + 1));
var c = s.charAt(i + 2) === "=" ? 0 : al.indexOf(s.charAt(i + 2));
var d = s.charAt(i + 3) === "=" ? 0 : al.indexOf(s.charAt(i + 3));
if (a < 0 || b < 0 || c < 0 || d < 0) return null;
out.push(a << 2 | b >> 4);
if (s.charAt(i + 2) !== "=") out.push((b & 15) << 4 | c >> 2);
if (s.charAt(i + 3) !== "=") out.push((c & 3) << 6 | d);
}
return out;
}
function nnB64Text(b, url) {
var al = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789" + (url ? "-_" : "+/"), out = "", i;
for (i = 0; i < b.length; i += 3) {
var a = b[i], x = i + 1 < b.length ? b[i + 1] : 0, c = i + 2 < b.length ? b[i + 2] : 0;
out += al.charAt(a >> 2) + al.charAt((a & 3) << 4 | x >> 4);
if (i + 1 < b.length) out += al.charAt((x & 15) << 2 | c >> 6); else if (!url) out += "=";
if (i + 2 < b.length) out += al.charAt(c & 63); else if (!url) out += "=";
}
return out;
}
`

func aspPrimitives(tp traffic.TrafficProfile) string {
	if tp.Request.Encoding == traffic.EncodingRaw && tp.Response.Encoding == traffic.EncodingRaw {
		return aspBootstrapPrimitives
	}
	return aspBootstrapPrimitives + aspBase64Primitives
}

const aspBootstrapRuntimePrefix = `
if (typeof Request === "undefined" || typeof Response === "undefined") return;
var psk = nnHexBytes(NN_PSK_HEX), siteID = nnHexBytes(NN_SITE_BASE_ID_HEX), prk = nnHmac(siteID, psk);
function derive(l) { return nnHmac(prk, nnUtf8Bytes("nnep5/" + l + "\x01")); }
var magic = derive("magic").slice(0, 2), decKey = derive("c2e/enc"), verKey = derive("c2e/mac"), encKey = derive("e2c/enc"), sigKey = derive("e2c/mac");
var slot = "", appOk = false, tmpDir = "", fso = null, caps = 0, inlineOnly = true, storeReady = false;
var respCtr = 0;
var procBoot = nnHexText(randBytes(8));
var memNonces = [], memPos = 0;
function nowSec() { return typeof NNEP_NOW_OVERRIDE === "number" ? NNEP_NOW_OVERRIDE : Math.floor(new Date().getTime() / 1000); }
function randBytes(n) {
respCtr++;
var seed = String(new Date().getTime()) + ":" + String(respCtr) + ":" + String(Math.random()) + ":" + String(Math.random());
return nnHmac(sigKey, nnUtf8Bytes(seed)).slice(0, n);
}
var appSetFn = null;
function appSet(k, v) {
try {
if (!appSetFn) appSetFn = new Function("a", "k", "v", "a(k)=v;");
appSetFn(Application, k, v);
return;
} catch (e) {}
Application.Contents[k] = v;
}
function initStore() {
if (storeReady) return;
storeReady = true;
var sp = srvVar("SCRIPT_NAME") || srvVar("URL") || "/";
var ap = srvVar("APPL_PHYSICAL_PATH") || srvVar("INSTANCE_ID") || srvVar("SERVER_PORT");
if (ap) sp = ap + ":" + sp;
slot = nnHexText(nnHmac(prk, nnUtf8Bytes("asp-slot-v4:" + NN_CONN_TAG + ":" + sp)).slice(0, 8));
if (typeof Server !== "undefined" && Server && typeof Server.CreateObject !== "undefined") {
var pf = "", pt = "", f = null;
try {
f = Server.CreateObject("Scripting.FileSystemObject");
var d = "" + f.GetSpecialFolder(2);
if (d.charAt(d.length - 1) !== "\\") d += "\\";
pf = d + ".nn_probe_" + slot;
pt = pf + ".tmp";
var ps = Server.CreateObject("ADODB.Stream");
ps.Type = 2; ps.Charset = "iso-8859-1"; ps.Open(); ps.WriteText("1"); ps.SaveToFile(pt, 2); ps.Close();
if (f.FileExists(pf)) f.DeleteFile(pf, true);
f.MoveFile(pt, pf);
ps.Open(); ps.LoadFromFile(pf);
var pv = ps.ReadText(); ps.Close();
f.DeleteFile(pf, true);
if (pv === "1") { fso = f; tmpDir = d; appOk = false; caps = 2; inlineOnly = false; return; }
} catch (e) {
if (f) {
try { if (pt && f.FileExists(pt)) f.DeleteFile(pt, true); } catch (e2) {}
try { if (pf && f.FileExists(pf)) f.DeleteFile(pf, true); } catch (e3) {}
}
fso = null; tmpDir = "";
}
}
if (typeof Application !== "undefined") {
try {
var pk = "nn_probe_" + slot;
Application.Lock();
appSet(pk, "1");
appOk = ("" + Application(pk)) === "1";
Application.Contents.Remove(pk);
Application.Unlock();
} catch (e) { appOk = false; try { Application.Unlock(); } catch (e2) {} }
}
if (appOk) { caps = 1; inlineOnly = false; } else { caps = 0; inlineOnly = true; }
}
function aadBytes(dir, s, cl, on) {
var a = [0x50, dir, s, 0, 0, 0, 0];
nnPutU32(a, 3, cl);
return a.concat(on);
}
function respNonces(reqNonce) {
respCtr++;
var ms = nnUtf8Bytes(String(new Date().getTime())), ctr = [0, 0, 0, 0], inN = [0, 0, 0, 0];
nnPutU32(inN, 0, nowSec());
nnPutU32(ctr, 0, respCtr);
var tail = reqNonce.concat(ms, ctr);
var outN = nnHmac(sigKey, nnUtf8Bytes("nnep5/resp/outer").concat(tail)).slice(0, 12);
return [outN, inN.concat(nnHmac(sigKey, tail).slice(0, 8))];
}
function eqBytes(l, r) {
if (!l || !r || l.length !== r.length) return false;
var d = 0, i;
for (i = 0; i < l.length; i++) d |= l[i] ^ r[i];
return d === 0;
}
function packFrame(mode, flags, req, plain) {
var ns = respNonces(req.nonce), outN = ns[0], inN = ns[1], n = plain.length;
var inner = magic.concat([0x50 | mode, flags | 1, 4, n >>> 16 & 255, n >>> 8 & 255, n & 255], siteID, req.worker, inN, req.trace, plain);
var aad = aadBytes(1, 4, inner.length, outN);
var ct = nnChaCha20(encKey, 1, outN, inner);
return outN.concat(ct, nnHmac(sigKey, aad.concat(ct)).slice(0, 16));
}
function appRead(name) {
if (!appOk) return null;
try { var v = Application("nn_" + slot + "_" + name); return v === undefined || v === null ? null : "" + v; } catch (e) { return null; }
}
function appBytes(name) {
var v = appRead(name);
return v === null || v === "" ? null : nnHexBytes(v);
}
function appWrite(name, v) {
if (!appOk) return false;
try { Application.Lock(); appSet("nn_" + slot + "_" + name, v); Application.Unlock(); return true; } catch (e) { try { Application.Unlock(); } catch (e2) {} return false; }
}
function statePath(name) { return tmpDir + ".nn_" + slot + "_" + name + ".bin"; }
function readState(name) {
if (appOk) return appBytes(name);
var p = statePath(name);
if (!fso || !fso.FileExists(p)) return null;
if (name === "source" || name === "boot") try {
var lm = fso.GetFile(p).DateLastModified;
var mt = typeof lm === "object" && lm && typeof lm.getTime === "function" ? lm.getTime() : new Date(lm).getTime();
if (mt / 1000 < nowSec() - 86400) { fso.DeleteFile(p, true); return null; }
} catch (e) {}
try {
var s = Server.CreateObject("ADODB.Stream");
s.Type = 2; s.Charset = "iso-8859-1"; s.Open(); s.LoadFromFile(p);
var raw = nnRawBytes(s.ReadText()); s.Close();
if (raw.length < 28) return null;
var body = raw.slice(0, raw.length - 16);
if (!eqBytes(nnHmac(sigKey, body).slice(0, 16), raw.slice(raw.length - 16))) return null;
return nnChaCha20(encKey, 1, body.slice(0, 12), body.slice(12));
} catch (e) { return null; }
}
function writeState(name, v) {
if (appWrite(name, nnHexText(v))) return true;
if (!fso) return false;
try {
var nonce = randBytes(12), body = nonce.concat(nnChaCha20(encKey, 1, nonce, v));
var raw = body.concat(nnHmac(sigKey, body).slice(0, 16));
var p = statePath(name), tmp = p + ".tmp", s = Server.CreateObject("ADODB.Stream");
s.Type = 2; s.Charset = "iso-8859-1"; s.Open(); s.WriteText(nnRawText(raw)); s.SaveToFile(tmp, 2); s.Close();
if (fso.FileExists(p)) fso.DeleteFile(p, true);
fso.MoveFile(tmp, p);
return true;
} catch (e) { try { if (tmp && fso.FileExists(tmp)) fso.DeleteFile(tmp, true); } catch (e2) {} return false; }
}
function delState(name) {
if (appOk) try { Application.Lock(); Application.Contents.Remove("nn_" + slot + "_" + name); Application.Unlock(); } catch (e) {}
if (fso) try { if (fso.FileExists(statePath(name))) fso.DeleteFile(statePath(name), true); } catch (e) {}
}
function acceptNonce(nonce) {
var k = nnHexText(nonce), i;
if (caps === 0 && inlineOnly) {
for (i = 0; i < memNonces.length; i++) if (memNonces[i] === k) return false;
memNonces[memPos] = k;
memPos = (memPos + 1) % 256;
return true;
}
var raw = readState("replay"), ring = raw && raw.length ? nnUtf8Text(raw, 0, raw.length).split(",") : [];
for (i = 0; i < ring.length; i++) if (ring[i] === k) return false;
ring.push(k);
if (ring.length > 256) ring.shift();
return writeState("replay", nnUtf8Bytes(ring.join(",")));
}
function verifyFrame(wire) {
if (!wire || wire.length < 76 || wire.length > 1048652) return null;
var outN = wire.slice(0, 12), ct = wire.slice(12, wire.length - 16), tag = wire.slice(wire.length - 16);
var aad = aadBytes(0, 4, ct.length, outN);
if (!eqBytes(nnHmac(verKey, aad.concat(ct)).slice(0, 16), tag)) return null;
var inner = nnChaCha20(decKey, 1, outN, ct);
if (inner.length < 48 || inner[0] !== magic[0] || inner[1] !== magic[1] || (inner[2] >>> 4) !== 5 || (inner[2] & 15) > 8 || (inner[3] & 1) || inner[4] !== 4) return null;
var len = (inner[5] << 16) | (inner[6] << 8) | inner[7], i;
if (len !== inner.length - 48 || Math.abs(nowSec() - nnU32(inner, 24)) > 120) return null;
for (i = 0; i < 12; i++) if (inner[i + 8] !== siteID[i]) return null;
return { mode: inner[2] & 15, flags: inner[3], worker: inner.slice(20, 24), nonce: inner.slice(24, 36), trace: inner.slice(36, 48), len: len, plain: inner.slice(48) };
}
function createConn(src) {
var h = "var nnepStrToBytes=arguments[1][0],nnepBytesToStr=arguments[1][1],nnepAspBinToBytes=arguments[1][2],nnepAspBytesToBin=arguments[1][3];";
h += "function nnepBin(v){v._bin=true;return v;}function nnepIsBin(v){return v&&typeof v.length==='number'&&v._bin===true;}function nnepStringBytes(v){return nnepBin(nnepStrToBytes(v));}function nnepMap(){return{};}function nnepText(v){return nnepIsBin(v)?nnepBytesToStr(v,0,v.length):(v===null||v===undefined?'':String(v));}";
var C = new Function("source", h + src + "\nNoOneConnector.prototype.installedOnly=true;return NoOneConnector;")(src, [nnUtf8Bytes, nnUtf8Text, nnReqBin, nnRespBin]);
return new C(psk, siteID, 0);
}
function errFrame(req, code) { return packFrame(0, 0x31, req, [78, 78, 66, 83, 5, 255].concat(nnUtf8Bytes(code))); }
function loadSrc(plain, data) {
if (plain[6] !== 0 || !data || data.length > 262144 || !eqBytes(nnSha256(data), plain.slice(24, 56))) return null;
return nnUtf8Text(data, 0, data.length);
}
function stageChunk(req, plain) {
if (!caps || plain.length < 57 || plain[7] !== 0) return errFrame(req, "chunk_invalid");
var existingSrc = readState("source");
if (existingSrc && eqBytes(nnSha256(existingSrc), plain.slice(24, 56))) return packFrame(0, 0x21, req, [78, 78, 66, 83, 5, 1, 0, 0]);
var idx = plain[16] * 256 + plain[17], total = plain[18] * 256 + plain[19];
var len = nnU32(plain, 20), tid = nnHexText(plain.slice(8, 16)), digHex = nnHexText(plain.slice(24, 56));
if (!total || total > 64 || idx >= total || len < 1 || len > 262144) return errFrame(req, "chunk_invalid");
var active = readState("transfers"), ids = active && active.length ? nnUtf8Text(active, 0, active.length).split(",") : [];
if (idx === 0) {
var upd = [], seen = false, i;
for (i = 0; i < ids.length; i++) {
var id = ids[i], sv = readState("transfer_" + id);
if (id === tid) seen = true;
if (sv && sv.length >= 80 && nowSec() - nnU32(sv, 12) <= 60) upd.push(id);
}
if (!seen && upd.length >= 4) return errFrame(req, "too_many_transfers");
if (!seen) upd.push(tid);
if (!writeState("transfers", nnUtf8Bytes(upd.join(",")))) return errFrame(req, "storage_failed");
}
var st = idx === 0 ? { next: 0, total: total, len: len, touched: nowSec(), dig: digHex, data: [] } : readState("transfer_" + tid);
if (idx > 0 && st && st.length >= 80) st = { next: nnU32(st, 0), total: nnU32(st, 4), len: nnU32(st, 8), touched: nnU32(st, 12), dig: nnUtf8Text(st, 16, 64), data: st.slice(80) };
else if (idx > 0) st = null;
if (!st || st.next !== idx || st.total !== total || st.len !== len || st.dig !== digHex || nowSec() - st.touched > 60) {
delState("transfer_" + tid);
return errFrame(req, "chunk_invalid");
}
st.data = st.data.concat(plain.slice(56));
st.next++;
st.touched = nowSec();
if (st.data.length > len) { delState("transfer_" + tid); return errFrame(req, "chunk_invalid"); }
if (idx + 1 < total) {
var h = [0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0];
nnPutU32(h, 0, st.next); nnPutU32(h, 4, total); nnPutU32(h, 8, len); nnPutU32(h, 12, st.touched);
if (!writeState("transfer_" + tid, h.concat(nnUtf8Bytes(st.dig), st.data))) return errFrame(req, "storage_failed");
return packFrame(0, 0x21, req, [78, 78, 66, 83, 5, 0, st.next >> 8 & 255, st.next & 255]);
}
delState("transfer_" + tid);
if (st.data.length !== len) return errFrame(req, "chunk_invalid");
var src = loadSrc(plain, st.data);
if (src === null) return errFrame(req, "digest_mismatch");
try { createConn(src); } catch (e) { return errFrame(req, "load_failed"); }
if (!writeState("source", nnUtf8Bytes(src)) || !writeState("boot", randBytes(8))) return errFrame(req, "storage_failed");
return packFrame(0, 0x21, req, [78, 78, 66, 83, 5, 1, 0, 0]);
}
function stageInline(req, plain, isBody) {
if (caps !== 0 || !inlineOnly || !isBody || plain.length < 136 || plain[7] || plain[16] || plain[17] || plain[18] || plain[19] !== 1) return errFrame(req, "inline_unavailable");
var slen = nnU32(plain, 56);
if (slen > plain.length - 60 || slen > 262144 || nnU32(plain, 20) !== slen) return errFrame(req, "chunk_invalid");
var src = loadSrc(plain, plain.slice(60, 60 + slen));
if (src === null) return errFrame(req, "digest_mismatch");
var inner = plain.slice(60 + slen);
if (inner.length < 76 || inner.length > 1048652) return errFrame(req, "chunk_invalid");
try { return createConn(src).handleInboundFrame(inner, nowSec()); } catch (e) { return errFrame(req, "load_failed"); }
}
function processFrame(wire, isBody) {
var req = verifyFrame(wire);
if (!req) return null;
initStore();
if (!(req.flags & 32)) {
var sb = readState("source");
if (sb) try {
var c = createConn(nnUtf8Text(sb, 0, sb.length));
c.allowInlineStageless = (req.flags & 4) !== 0;
return c.handleInboundFrame(wire, nowSec());
} catch (e) { delState("source"); }
if (!acceptNonce(req.nonce)) return null;
var ch = [78, 78, 66, 83, 5, 5, caps, 0, 0, 0, 0, 0, 0, 1, 0, 0];
var sbID = readState("boot"), bid = procBoot;
if (sbID && sbID.length === 8) bid = nnHexText(sbID);
else if (caps) { bid = nnHexText(randBytes(8)); writeState("boot", nnHexBytes(bid)); }
return packFrame(req.mode, 0x31, req, ch.concat(nnHexBytes(bid)));
}
if (!acceptNonce(req.nonce)) return null;
var plain = req.plain;
if (plain.length < 56 || nnUtf8Text(plain, 0, 5) !== "NNBS\x05") return errFrame(req, "chunk_invalid");
if (plain[5] === 1) return stageChunk(req, plain);
if (plain[5] === 2) return stageInline(req, plain, isBody);
return errFrame(req, "chunk_invalid");
}
`

func aspBootstrapHTTPSuffix(tp traffic.TrafficProfile) string {
	var helpers strings.Builder
	helpers.WriteString(`function srvVar(n) {
try {
var v = Request.ServerVariables(n);
if (v === undefined || v === null) return "";
if (typeof v !== "string" && typeof v.Count === "number") return v.Count > 0 ? "" + v : "";
var s = "" + v;
return s === "undefined" ? "" : s;
} catch (e) { return ""; }
}
`)
	needHeader := tp.Request.Carrier.Type == traffic.CarrierHeader
	needPairs := tp.Request.Carrier.Type == traffic.CarrierQuery || tp.Request.Carrier.Type == traffic.CarrierCookie || tp.Request.Carrier.Type == traffic.CarrierFormField
	for _, rule := range tp.Request.Match {
		if rule.Location == "header" {
			needHeader = true
		}
		if rule.Location == "query" || rule.Location == "cookie" {
			needPairs = true
		}
	}
	if needHeader {
		helpers.WriteString(`function hdrVals(n) {
var out = [], v = srvVar("HTTP_" + n.toUpperCase().replace(/-/g, "_"));
if (v) out.push(v);
if (n.toLowerCase() === "content-type" && srvVar("CONTENT_TYPE")) out.push(srvVar("CONTENT_TYPE"));
return out;
}
`)
	}
	if needPairs {
		helpers.WriteString(`function parsePairs(raw, sep, dec) {
var out = {}, ps = String(raw || "").split(sep), i;
for (i = 0; i < ps.length; i++) {
var p = dec ? ps[i] : nnTrim(ps[i]);
if (!p) continue;
var eq = p.indexOf("="), k = eq < 0 ? p : p.substring(0, eq), v = eq < 0 ? "" : p.substring(eq + 1);
if (dec) try { k = decodeURIComponent(k.replace(/\+/g, " ")); v = decodeURIComponent(v.replace(/\+/g, " ")); } catch (e) {}
else { k = nnTrim(k); v = nnTrim(v); }
if (k) { if (!out[k]) out[k] = []; out[k].push(v); }
}
return out;
}
`)
	}
	if len(tp.Request.Match) > 0 {
		helpers.WriteString(`function matchVal(a, op, exp) {
if (op === "exists") return typeof a === "string" && a.length > 0;
if (typeof a !== "string") return false;
if (op === "exact") return a === exp;
if (op === "prefix") return !exp || a.indexOf(exp) === 0;
if (op === "contains") return !exp || a.indexOf(exp) >= 0;
return false;
}
`)
	}
	if tp.Request.Carrier.Type == traffic.CarrierTemplate || tp.Request.Carrier.Type == traffic.CarrierMultipartField {
		helpers.WriteString(`function findBytes(b, nd, st) {
var i, j;
for (i = st; i + nd.length <= b.length; i++) {
var ok = true;
for (j = 0; j < nd.length; j++) if (b[i + j] !== nd[j]) { ok = false; break; }
if (ok) return i;
}
return -1;
}
`)
	}
	matchLoop := ""
	if len(tp.Request.Match) > 0 {
		matchLoop = `if (gate) for (i = 0; i + 3 < NN_REQ_MATCH.length; i += 4) {
var loc = NN_REQ_MATCH[i], name = NN_REQ_MATCH[i + 1], vals = [];
` + aspMatchLocations(tp) + `
var ok = false;
for (j = 0; j < vals.length; j++) if (matchVal(vals[j], NN_REQ_MATCH[i + 2], NN_REQ_MATCH[i + 3])) ok = true;
if (!ok) { gate = false; break; }
}
`
	}
	decodeFn, decodeCall := "", "carrier"
	if tp.Request.Encoding != traffic.EncodingRaw {
		decodeFn = "function decodeCarrier(bytes) {\n" + aspDecodeCarrier(tp) + "\n}\n"
		decodeCall = "decodeCarrier(carrier)"
	}
	encodeFn, encodeCall := "", "out"
	if tp.Response.Encoding != traffic.EncodingRaw {
		encodeFn = "function encodeCarrier(bytes) {\n" + aspEncodeCarrier(tp) + "\n}\n"
		encodeCall = "encodeCarrier(out)"
	}
	reqCTCheck := ""
	if canonicalMediaType(tp.Request.ContentType) != "" {
		reqCTCheck = `if (gate) gate = nnTrim(rawCT.split(";")[0]).toLowerCase() === NN_REQ_CT;` + "\n"
	}
	nonBodyLimit := "!enc"
	if tp.Response.Carrier.Type == traffic.CarrierHeader || tp.Response.Carrier.Type == traffic.CarrierCookie {
		nonBodyLimit = "!enc || enc.length > 4096"
	}
	ccLine := ""
	if !hasCacheControlHeader(tp.Response.Headers) {
		ccLine = `Response.AddHeader("Cache-Control", "no-store");` + "\n"
	}
	respHeadersLine := ""
	if len(tp.Response.Headers) > 0 {
		respHeadersLine = "for (i = 0; i + 1 < NN_RESP_HEADERS.length; i += 2) Response.AddHeader(NN_RESP_HEADERS[i], NN_RESP_HEADERS[i + 1]);\n"
	}
	respCTLine := ""
	if tp.Response.ContentType != "" {
		respCTLine = "Response.ContentType = NN_RESP_CT;\n"
	}
	fbCTLine := ""
	if tp.Response.FallbackContentType != "" {
		fbCTLine = "Response.ContentType = NN_FB_CT;\n"
	}
	fbBodyLine := ""
	if tp.Response.FallbackBody != "" {
		fbBodyLine = "Response.Write(NN_FB_BODY);\n"
	}
	return "\n" + helpers.String() + decodeFn + encodeFn +
		`var method = srvVar("REQUEST_METHOD") || "GET", rawCT = srvVar("CONTENT_TYPE") || srvVar("HTTP_CONTENT_TYPE"), i, j;
` + aspPairInitialization(tp) + `
var gate = method.toUpperCase() === NN_REQ_METHOD.toUpperCase();
` + reqCTCheck + matchLoop + "var carrier = null;\n" + aspRequestCarrier(tp) + `
var out = null, wire = ` + decodeCall + `;
if (wire && wire.length >= 76 && wire.length <= 1048652) try { out = processFrame(wire, ` + boolLiteral(traffic.IsBodyCarrier(tp.Request.Carrier.Type)) + `); } catch (e) { out = null; }
if (!out) { try { Response.Clear(); } catch (e) {} Response.Status = String(NN_FB_STATUS) + " Status"; ` + fbCTLine + fbBodyLine + `return; }
var enc = ` + encodeCall + `;
try { Response.Clear(); } catch (e) {}
if (` + nonBodyLimit + `) { Response.Status = "500 Internal Server Error"; return; }
Response.Status = String(NN_RESP_STATUS) + " Status";
` + ccLine + respHeadersLine + respCTLine + `var rbody = [];
` + aspResponseCarrier(tp) + `
Response.AddHeader("Content-Length", String(rbody.length));
if (rbody.length) Response.BinaryWrite(nnRespBin(rbody));
`
}

func aspDecodeCarrier(tp traffic.TrafficProfile) string {
	if tp.Request.Encoding == traffic.EncodingRaw {
		return "if (!bytes) return null; return bytes;"
	}
	out := `if (!bytes) return null; var t = nnTrim(nnUtf8Text(bytes, 0, bytes.length));`
	switch tp.Request.Encoding {
	case traffic.EncodingHex:
		out += ` if (t.length % 2 || /[^0-9a-fA-F]/.test(t)) return null; return nnHexBytes(t);`
	case traffic.EncodingBase64URL:
		out += ` if (t.indexOf("+") >= 0 || t.indexOf("/") >= 0) return null; return nnB64Bytes(t);`
	case traffic.EncodingBase64:
		out += " return nnB64Bytes(t);"
	}
	return out
}

func aspEncodeCarrier(tp traffic.TrafficProfile) string {
	switch tp.Response.Encoding {
	case traffic.EncodingRaw:
		return "return bytes;"
	case traffic.EncodingHex:
		return "return nnUtf8Bytes(nnHexText(bytes));"
	case traffic.EncodingBase64URL:
		return "return nnUtf8Bytes(nnB64Text(bytes, true));"
	case traffic.EncodingBase64:
		return "return nnUtf8Bytes(nnB64Text(bytes, false));"
	}
	return "return null;"
}

func aspPairInitialization(tp traffic.TrafficProfile) string {
	query := tp.Request.Carrier.Type == traffic.CarrierQuery
	cookies := tp.Request.Carrier.Type == traffic.CarrierCookie
	for _, rule := range tp.Request.Match {
		query = query || rule.Location == "query"
		cookies = cookies || rule.Location == "cookie"
	}
	var out strings.Builder
	if query {
		out.WriteString(`var query = parsePairs(srvVar("QUERY_STRING"), "&", true);`)
	}
	if cookies {
		out.WriteString(`var cookies = parsePairs(srvVar("HTTP_COOKIE"), ";", false);`)
	}
	return out.String()
}

func aspMatchLocations(tp traffic.TrafficProfile) string {
	seen := map[string]bool{}
	var out strings.Builder
	for _, rule := range tp.Request.Match {
		if seen[rule.Location] {
			continue
		}
		seen[rule.Location] = true
		prefix := "if"
		if out.Len() > 0 {
			prefix = "else if"
		}
		switch rule.Location {
		case "header":
			fmt.Fprintf(&out, `%s (loc === "header") vals = hdrVals(name);`, prefix)
		case "query":
			fmt.Fprintf(&out, `%s (loc === "query") vals = query[name] || [];`, prefix)
		case "cookie":
			fmt.Fprintf(&out, `%s (loc === "cookie") vals = cookies[name] || [];`, prefix)
		case "content_type":
			fmt.Fprintf(&out, `%s (loc === "content_type") vals = [rawCT];`, prefix)
		case "path":
			fmt.Fprintf(&out, `%s (loc === "path") vals = [srvVar("URL") || "/"];`, prefix)
		}
	}
	return out.String()
}

func aspRequestCarrier(tp traffic.TrafficProfile) string {
	if traffic.IsBodyCarrier(tp.Request.Carrier.Type) {
		body := `var tb = parseInt("" + Request.TotalBytes, 10);
if (gate && tb > 0 && tb <= NN_MAX_REQ) {
var body = nnReqBin(Request.BinaryRead(tb));
`
		switch tp.Request.Carrier.Type {
		case traffic.CarrierRawBody:
			body += "carrier = body;"
		case traffic.CarrierTemplate:
			body += `var st = 0, ed = body.length;
if (NN_REQ_LEFT) { st = findBytes(body, nnUtf8Bytes(NN_REQ_LEFT), 0); if (st >= 0) st += nnUtf8Bytes(NN_REQ_LEFT).length; }
if (NN_REQ_RIGHT) ed = findBytes(body, nnUtf8Bytes(NN_REQ_RIGHT), st);
if (st >= 0 && ed >= st) carrier = body.slice(st, ed);`
		case traffic.CarrierFormField:
			body += `var form = parsePairs(nnUtf8Text(body, 0, body.length), "&", true);
if (form[NN_REQ_FIELD]) carrier = nnUtf8Bytes(form[NN_REQ_FIELD][0]);`
		case traffic.CarrierMultipartField:
			body += `var bd = /boundary=(?:"([^"]+)"|([^;\s]+))/i.exec(rawCT);
if (bd) { var dl = nnUtf8Bytes("--" + (bd[1] || bd[2])), pos = findBytes(body, dl, 0);
while (pos >= 0) { var ps = pos + dl.length + 2, nx = findBytes(body, dl, ps); if (nx < 0) break;
var he = findBytes(body, [13, 10, 13, 10], ps);
if (he >= 0 && he < nx && nnUtf8Text(body, ps, he - ps).toLowerCase().indexOf("name=\"" + NN_REQ_FIELD.toLowerCase() + "\"") >= 0) { carrier = body.slice(he + 4, nx - 2); break; }
pos = nx; } }`
		}
		return body + "\n}"
	}
	switch tp.Request.Carrier.Type {
	case traffic.CarrierHeader:
		return `if (gate) { var hv = hdrVals(NN_REQ_FIELD); if (hv.length && hv[0].length <= 4096) carrier = nnUtf8Bytes(hv[0]); }`
	case traffic.CarrierCookie:
		return `if (gate && cookies[NN_REQ_FIELD] && cookies[NN_REQ_FIELD][0].length <= 4096) carrier = nnUtf8Bytes(cookies[NN_REQ_FIELD][0]);`
	case traffic.CarrierQuery:
		return `if (gate && query[NN_REQ_FIELD] && query[NN_REQ_FIELD][0].length <= 4096) carrier = nnUtf8Bytes(query[NN_REQ_FIELD][0]);`
	}
	return ""
}

func aspResponseCarrier(tp traffic.TrafficProfile) string {
	switch tp.Response.Carrier.Type {
	case traffic.CarrierRawBody:
		return "rbody = enc;"
	case traffic.CarrierTemplate:
		return "rbody = nnUtf8Bytes(NN_RESP_PREFIX).concat(enc, nnUtf8Bytes(NN_RESP_SUFFIX));"
	case traffic.CarrierHeader:
		return "Response.AddHeader(NN_RESP_FIELD, nnUtf8Text(enc, 0, enc.length));"
	case traffic.CarrierCookie:
		return `Response.AddHeader("Set-Cookie", NN_RESP_FIELD + "=" + nnUtf8Text(enc, 0, enc.length) + "; Path=/; HttpOnly");`
	}
	return ""
}
