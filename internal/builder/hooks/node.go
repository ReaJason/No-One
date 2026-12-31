package hooks

import (
	"fmt"
	"strings"

	"noone/internal/comm/traffic"
)

// ==================== Node.js (CJS / ESM) ====================

func GenerateNodeWithTrafficProfile(pskHex, siteBaseIDHex string, esm bool, tp traffic.TrafficProfile) *BuildResult {
	respPrefix, respSuffix := splitResponseTemplate(tp.Response)
	reqCT := canonicalMediaType(tp.Request.ContentType)
	var requestRules, respHeaders strings.Builder
	requestRules.WriteByte('[')
	respHeaders.WriteByte('{')
	for i, rule := range tp.Request.Match {
		if i > 0 {
			requestRules.WriteByte(',')
		}
		fmt.Fprintf(&requestRules, "[%s,%s,%s,%s]", QuoteJSString(strings.ToLower(rule.Location)), QuoteJSString(rule.Name), QuoteJSString(strings.ToLower(rule.Op)), QuoteJSString(rule.Value))
	}
	for i, pair := range sortedHeaderPairs(tp.Response.Headers) {
		if i > 0 {
			respHeaders.WriteByte(',')
		}
		fmt.Fprintf(&respHeaders, "%s:%s", QuoteJSString(pair[0]), QuoteJSString(pair[1]))
	}
	requestRules.WriteByte(']')
	respHeaders.WriteByte('}')

	preamble := "'use strict';\n"
	exportFn := "async function nooneMiddleware(req,res,next){"
	footer := "nooneMiddleware.handle=nooneMiddleware;module.exports=nooneMiddleware;\n"
	profile, filename := "cjs", "noone-middleware.js"
	if esm {
		preamble = "import{createRequire}from'node:module';const require=createRequire(import.meta.url);"
		exportFn = "export async function nooneMiddleware(req,res,next){"
		footer = "nooneMiddleware.handle=nooneMiddleware;export default nooneMiddleware;"
		profile, filename = "esm", "noone-middleware.mjs"
	}

	isBody := traffic.IsBodyCarrier(tp.Request.Carrier.Type)
	needReqChunk := !isBody
	needRespPull := tp.Response.Carrier.Type == traffic.CarrierHeader || tp.Response.Carrier.Type == traffic.CarrierCookie
	needMatch := len(tp.Request.Match) > 0
	needHeaders := tp.Request.Carrier.Type == traffic.CarrierHeader
	needCookies := tp.Request.Carrier.Type == traffic.CarrierCookie
	needQuery := tp.Request.Carrier.Type == traffic.CarrierQuery
	needPath := false
	for _, rule := range tp.Request.Match {
		switch strings.ToLower(strings.TrimSpace(rule.Location)) {
		case "header":
			needHeaders = true
		case "cookie":
			needCookies = true
		case "query":
			needQuery = true
		case "path":
			needPath = true
		}
	}
	needURL := needQuery || needPath

	var helpers strings.Builder
	if needHeaders {
		helpers.WriteString(`function nnHeaders(req,name){
const raw=req.rawHeaders,values=[];name=name.toLowerCase();
if(!raw){const value=req.headers[name];return value===undefined?[]:[].concat(value).map(String);}
for(let index=0;index+1<raw.length;index+=2)if(raw[index].toLowerCase()===name)values.push(String(raw[index+1]));
return values;
}
`)
	}
	if needCookies {
		helpers.WriteString(`function nnCookies(header){
const cookies=Object.create(null);
for(const part of String(header||'').split(';')){const separator=part.indexOf('=');if(separator<=0)continue;const name=part.slice(0,separator).trim();if(name)(cookies[name]||=[]).push(part.slice(separator+1).trim());}
return cookies;
}
`)
	}
	if needMatch {
		helpers.WriteString(`function nnMatch(actual,rule){
if(rule[2]==='exists')return actual!=null&&actual!=='';
if(actual==null)return false;
if(rule[2]==='exact')return actual===rule[3];
if(rule[2]==='prefix')return actual.startsWith(rule[3]);
return actual.includes(rule[3]);
}
`)
	}
	// nnGate(req, stream)
	helpers.WriteString("function nnGate(req,stream){\n")
	if reqCT != "" || needMatch {
		helpers.WriteString("const actualType=String(req.headers['content-type']||'').toLowerCase();\n")
	}
	if reqCT != "" {
		fmt.Fprintf(&helpers, "if(!stream&&(req.method!==method||actualType.split(';')[0].trim()!==%s))return false;\n", QuoteJSString(reqCT))
	} else {
		helpers.WriteString("if(!stream&&req.method!==method)return false;\n")
	}
	if needMatch {
		if needURL {
			helpers.WriteString("const url=new URL(req.url||'/','http://localhost');\n")
		}
		if needCookies {
			helpers.WriteString("const cookies=nnCookies(req.headers.cookie);\n")
		}
		fmt.Fprintf(&helpers, "for(const rule of %s){\nlet actual;\n", requestRules.String())
		if needHeaders {
			helpers.WriteString("if(rule[0]==='header')actual=nnHeaders(req,rule[1]);\n")
		}
		if needQuery {
			helpers.WriteString("if(rule[0]==='query')actual=url.searchParams.getAll(rule[1]);\n")
		}
		if needCookies {
			helpers.WriteString("if(rule[0]==='cookie')actual=cookies[rule[1]]||[];\n")
		}
		helpers.WriteString("if(rule[0]==='content_type')actual=stream?'':actualType;\n")
		if needPath {
			helpers.WriteString("if(rule[0]==='path')actual=url.pathname;\n")
		}
		helpers.WriteString("if(![].concat(actual===undefined?[]:actual).some((value)=>nnMatch(value,rule)))return false;\n}\n")
	}
	helpers.WriteString("return true;\n}\n")

	if tp.Request.Carrier.Type == traffic.CarrierTemplate {
		helpers.WriteString(`function nnAnchored(buffer,left,right){
const start=left?buffer.indexOf(left):0;
if(start<0)return null;
const offset=start+Buffer.byteLength(left),end=right?buffer.indexOf(right,offset):buffer.length;
return end<0?null:buffer.subarray(offset,end);
}
`)
	}
	if tp.Request.Carrier.Type == traffic.CarrierMultipartField {
		helpers.WriteString(`function nnMultipart(buffer,type,field){
const boundary=/boundary=(?:"([^"]+)"|([^\s;]+))/i.exec(type||'');
if(!boundary)return null;
const delimiter=Buffer.from('--'+(boundary[1]||boundary[2])),name='; name="'+field.replace(/\\/g,'\\\\').replace(/"/g,'\\"')+'"';
for(let position=buffer.indexOf(delimiter);position>=0;position=buffer.indexOf(delimiter,position+2)){
const start=position+delimiter.length+2,end=buffer.indexOf(delimiter,start);
if(end<0)break;
const headerEnd=buffer.indexOf('\r\n\r\n',start);
if(headerEnd>=0&&headerEnd<end&&buffer.toString('utf8',start,headerEnd).includes(name))return buffer.subarray(headerEnd+4,end-2);
}
return null;
}
`)
	}

	if tp.Request.Encoding != traffic.EncodingRaw {
		helpers.WriteString("function nnDecode(buffer){\nif(!buffer)return null;\nlet text=buffer.toString().trim();\nif(!text)return null;\n")
		switch tp.Request.Encoding {
		case traffic.EncodingHex:
			helpers.WriteString("return text.length%2===0&&/^[\\da-fA-F]+$/.test(text)?Buffer.from(text,'hex'):null;\n")
		case traffic.EncodingBase64:
			helpers.WriteString("return /^[A-Za-z\\d+/=]+$/.test(text)?Buffer.from(text,'base64'):null;\n")
		case traffic.EncodingBase64URL:
			helpers.WriteString("if(/[+/]/.test(text))return null;\ntext=text.replace(/-/g,'+').replace(/_/g,'/').replace(/=+$/,'');\ntext+='='.repeat((4-text.length%4)%4);\nreturn /^[A-Za-z\\d+/=]+$/.test(text)?Buffer.from(text,'base64'):null;\n")
		}
		helpers.WriteString("}\n")
	}

	if needRespPull {
		helpers.WriteString("function nnEnc(wire){\n")
		switch tp.Response.Encoding {
		case traffic.EncodingRaw:
			helpers.WriteString("return wire;\n}\n")
		case traffic.EncodingHex:
			helpers.WriteString("return Buffer.from(wire.toString('hex'));\n}\n")
		case traffic.EncodingBase64:
			helpers.WriteString("return Buffer.from(wire.toString('base64'));\n}\n")
		case traffic.EncodingBase64URL:
			helpers.WriteString("return Buffer.from(wire.toString('base64').replace(/\\+/g,'-').replace(/\\//g,'_').replace(/=+$/,''));\n}\n")
		}
	}
	helpers.WriteString("function nnReply(res,wire){\nif(res.headersSent||res.writableEnded||res.destroyed)return;\n")
	if needRespPull {
		helpers.WriteString("let encoded=nnEnc(wire);\n")
	} else {
		switch tp.Response.Encoding {
		case traffic.EncodingRaw:
			helpers.WriteString("const encoded=wire;\n")
		case traffic.EncodingHex:
			helpers.WriteString("const encoded=Buffer.from(wire.toString('hex'));\n")
		case traffic.EncodingBase64:
			helpers.WriteString("const encoded=Buffer.from(wire.toString('base64'));\n")
		case traffic.EncodingBase64URL:
			helpers.WriteString("const encoded=Buffer.from(wire.toString('base64').replace(/\\+/g,'-').replace(/\\//g,'_').replace(/=+$/,''));\n")
		}
	}
	if needRespPull {
		fmt.Fprintf(&helpers, "if(encoded.length>%d){const st=nnStashResp(wire);if(st){wire=st;encoded=nnEnc(wire);}}\n", traffic.MaxNonBodyCarrierBytes)
	}
	if len(tp.Response.Headers) > 0 {
		fmt.Fprintf(&helpers, "const headers={...%s};\n", respHeaders.String())
	} else {
		helpers.WriteString("const headers={};\n")
	}
	if tp.Response.ContentType != "" {
		fmt.Fprintf(&helpers, "headers['Content-Type']=%s;\n", QuoteJSString(tp.Response.ContentType))
	}
	if tp.Response.Carrier.Type == traffic.CarrierHeader || tp.Response.Carrier.Type == traffic.CarrierCookie {
		fmt.Fprintf(&helpers, "if(encoded.length>%d){res.writeHead(500);res.end();return;}\n", traffic.MaxNonBodyCarrierBytes)
	}
	if !hasCacheControlHeader(tp.Response.Headers) {
		helpers.WriteString("headers['Cache-Control']='no-store';\n")
	}
	switch tp.Response.Carrier.Type {
	case traffic.CarrierRawBody:
		helpers.WriteString("const body=encoded;\n")
	case traffic.CarrierTemplate:
		fmt.Fprintf(&helpers, "const body=Buffer.from(%s+encoded+%s);\n", QuoteJSString(respPrefix), QuoteJSString(respSuffix))
	case traffic.CarrierHeader:
		fmt.Fprintf(&helpers, "headers[%s]=String(encoded);const body=undefined;\n", QuoteJSString(tp.Response.Carrier.FieldName))
	case traffic.CarrierCookie:
		fmt.Fprintf(&helpers, "headers['Set-Cookie']=%s+'='+encoded+'; Path=/; HttpOnly';const body=undefined;\n", QuoteJSString(tp.Response.Carrier.FieldName))
	}
	fmt.Fprintf(&helpers, "headers['Content-Length']=body?body.length:0;res.writeHead(%d,headers);res.end(body);\n}\n", tp.Response.StatusCode)

	if isBody {
		fmt.Fprintf(&helpers, `function nnReplay(result,req){
if(result.body&&!req.readableEnded)req.unshift(result.body);
}
function nnBody(req){
return new Promise((resolve)=>{
const chunks=[],expected=Number(req.headers['content-length']);let size=0,settled=false;
const finish=(valid)=>{
if(settled)return;settled=true;
req.off('readable',readable).off('end',done).off('aborted',aborted).off('error',aborted).off('close',closed);
const body=Buffer.concat(chunks);
if(!valid&&body.length&&!req.readableEnded&&!req.destroyed)req.unshift(body);
resolve(valid?body:null);
};
const readable=()=>{
while(req.readableLength>0){const raw=req.read();if(raw===null)break;const part=Buffer.isBuffer(raw)?raw:Buffer.from(raw);chunks.push(part);size+=part.length;if(size>%d){finish(false);return;}}
if(expected===size||req.complete&&!Number.isFinite(expected))finish(true);
};
const done=()=>finish(expected===size||req.complete&&!Number.isFinite(expected)),aborted=()=>finish(false),closed=()=>{if(!req.complete)finish(false);};
if(req.readableEnded||req.destroyed&&!req.readableLength){
try{const p=req.rawBody??req.body,b=Buffer.isBuffer(p)?p:typeof p==='string'?Buffer.from(p):p&&typeof p==='object'?Buffer.from(JSON.stringify(p)):null;resolve(b&&b.length<=%d?b:null);}catch(_){resolve(null);}
return;
}
req.on('readable',readable);req.once('end',done);req.once('aborted',aborted);req.once('error',aborted);req.once('close',closed);readable();
});
}
async function nnCarrier(req){
const length=Number(req.headers['content-length']);
if(Number.isFinite(length)&&length>=0&&length>%d)return {rejected:true};
let body;
try{body=await nnBody(req);}catch(_){}
`, tp.MaxEncodedRequestBytes(), tp.MaxEncodedRequestBytes(), tp.MaxEncodedRequestBytes())
		switch tp.Request.Carrier.Type {
		case traffic.CarrierRawBody:
			helpers.WriteString("return {body,encoded:body};\n}\n")
		case traffic.CarrierTemplate:
			fmt.Fprintf(&helpers, "return {body,encoded:body&&nnAnchored(body,%s,%s)};\n}\n", QuoteJSString(tp.Request.Carrier.LeftAnchor), QuoteJSString(tp.Request.Carrier.RightAnchor))
		case traffic.CarrierFormField:
			fmt.Fprintf(&helpers, "const v=body?new URLSearchParams(body.toString()).get(%s):req.body?.[%s];return {body,encoded:typeof v==='string'&&v?Buffer.from(v):null};\n}\n", QuoteJSString(tp.Request.Carrier.FieldName), QuoteJSString(tp.Request.Carrier.FieldName))
		case traffic.CarrierMultipartField:
			fmt.Fprintf(&helpers, "return {body,encoded:body&&nnMultipart(body,req.headers['content-type'],%s)};\n}\n", QuoteJSString(tp.Request.Carrier.FieldName))
		}
	} else {
		helpers.WriteString("function nnCarrier(req){\n")
		switch tp.Request.Carrier.Type {
		case traffic.CarrierHeader:
			fmt.Fprintf(&helpers, "const values=nnHeaders(req,%s);\n", QuoteJSString(tp.Request.Carrier.FieldName))
		case traffic.CarrierCookie:
			fmt.Fprintf(&helpers, "const values=nnCookies(req.headers.cookie)[%s]||[];\n", QuoteJSString(tp.Request.Carrier.FieldName))
		case traffic.CarrierQuery:
			fmt.Fprintf(&helpers, "const values=new URL(req.url||'/','http://localhost').searchParams.getAll(%s);\n", QuoteJSString(tp.Request.Carrier.FieldName))
		}
		fmt.Fprintf(&helpers, "return {encoded:values.length&&values[0].length<=%d?Buffer.from(values[0]):null};\n}\n", traffic.MaxNonBodyCarrierBytes)
	}

	carrierCall := "await nnCarrier(req)"
	replayStmt := "nnReplay(result,req);"
	if !isBody {
		carrierCall = "nnCarrier(req)"
		replayStmt = ""
	}
	decodeExpr := "result.encoded"
	if tp.Request.Encoding != traffic.EncodingRaw {
		decodeExpr = "nnDecode(result.encoded)"
	}
	duplexFmt := fmt.Sprintf("{carrier:%s,encoding:%s,prefix:%s,suffix:%s,headers:%s,status:%d}",
		QuoteJSString(tp.Response.Carrier.Type),
		QuoteJSString(tp.Response.Encoding),
		QuoteJSString(respPrefix),
		QuoteJSString(respSuffix),
		respHeaders.String(),
		tp.Response.StatusCode)
	installUpgradeGate := ""
	if tp.EffectiveProtocol() == traffic.ProtocolWS {
		helpers.WriteString(`const guarded=new WeakSet();
function nnGuardUpgrade(server){
if(guarded.has(server))return;
guarded.add(server);
const initial=server.rawListeners('upgrade').map((fn)=>({once:typeof fn.listener==='function',fn:fn.listener||fn}));
server.removeAllListeners('upgrade');
const gate=(req,socket,head)=>{
if(req.headers['x-nnep-upgrade']!==undefined&&nnGate(req,true)&&(!connector||!connector.streamBridge)){
if(!socket.destroyed)socket.end('HTTP/1.1 403 Forbidden\r\nConnection: close\r\nContent-Length: 0\r\n\r\n');
return;
}
const dynamic=server.rawListeners('upgrade').filter((fn)=>fn!==gate);
for(const raw of dynamic){
if(typeof raw.listener==='function'){server.removeListener('upgrade',raw);raw.listener.call(server,req,socket,head);}else raw.call(server,req,socket,head);
}
for(const item of initial.slice()){
if(item.once){const index=initial.indexOf(item);if(index>=0)initial.splice(index,1);}
item.fn.call(server,req,socket,head);
}
};
server.on('upgrade',gate);
}
`)
		installUpgradeGate = "nnGuardUpgrade(server);\n"
	}

	content := preamble + fmt.Sprintf(`
const maxWire=%d,NOONE_PSK_HEX=%s,baseID=%s,installed=new WeakSet(),bound=new WeakSet(),now=()=>Date.now()/1000|0;
const method=%s,fbStatus=%d,fbType=%s,fbBody=%s;
function nnBind(server){
if(!server||typeof server.once!=='function'||bound.has(server))return;
bound.add(server);
server.once('close',()=>{
bound.delete(server);transfers.clear();
if(connector&&typeof connector.transportUnstage==='function')try{connector.transportUnstage();}catch(_){}
if(hostServer===server)hostServer=null;
});
}
%s`+exportFn+`
if(req.socket&&req.socket.server){hostServer=req.socket.server;nnBind(hostServer);}
if(connector&&hostServer)connector.attachServer(hostServer);
const miss=()=>{
if(res.headersSent||res.writableEnded||res.destroyed){if(!res.writableEnded&&!res.destroyed)res.end();return;}
if(next){next();return;}
res.writeHead(fbStatus,{'Content-Type':fbType});res.end(fbBody);
};
const bridge=connector&&connector.streamBridge;
if(bridge&&bridge.isStreamRequest(req)&&req.method==='POST'&&nnGate(req,true)){
try{if(await bridge.handleHTTP(req,res))return;}catch(_){}
miss();return;
}
if(!nnGate(req,false)){miss();return;}
const result=%s;
if(!result){miss();return;}
if(result.rejected){%smiss();return;}
const wire=%s;
if(wire&&wire.length>=52&&wire.length<=maxWire){
if(bridge&&bridge.handleDuplexFrame){
try{
const duplex=bridge.handleDuplexFrame(wire,req,res,%s);
if(duplex===true)return;
if(Buffer.isBuffer(duplex)){nnReply(res,duplex);return;}
}catch(_){}
}
if(wire.length>=76){
let output=null;
try{output=await nnFrame(wire);}catch(_){}
if(output){nnReply(res,output);return;}
}}
%smiss();
}
async function nnFrame(wire){
if(connector){
const out=await connector.handleInboundFrameAsync(wire,now());
if(out)return out;
}
const request=nnDecrypt(wire);if(!request)return null;
if(request.flags&32)return nnStage(request);
if(connector||(request.flags&64))return null;
const plain=Buffer.alloc(24);plain.write('NNBS\x05',0,'latin1');plain[5]=3;plain[6]=5;plain.writeUInt32BE(262144,12);bootID.copy(plain,16);
return nnSeal(request,49,plain);
}
function nnWrap(next,previous,server){
return (req,res)=>{
const downstream=()=>{
if(res.headersSent||res.writableEnded||res.destroyed){if(!res.writableEnded&&!res.destroyed)res.end();return;}
if(next){next(req,res);return;}
for(const listener of previous)listener.call(server,req,res);
if(!previous.length){res.writeHead(fbStatus,{'Content-Type':fbType});res.end(fbBody);}
};
nooneMiddleware(req,res,next?undefined:downstream).catch(downstream);
};
}
nooneMiddleware.install=function install(server,next){
if(!server||typeof server.on!=='function')throw new TypeError('server is required');
if(installed.has(server))return server;
installed.add(server);hostServer=server;nnBind(server);
%s
if(connector)connector.attachServer(server);
const previous=server.listeners('request');
for(const listener of previous)server.removeListener('request',listener);
server.on('request',nnWrap(next,previous,server));return server;
};
`, traffic.MaxWireFrameBytes, QuoteJSString(pskHex), QuoteJSString(siteBaseIDHex),
		QuoteJSString(tp.Request.Method), tp.Response.FallbackStatus, QuoteJSString(tp.Response.FallbackContentType), QuoteJSString(tp.Response.FallbackBody),
		helpers.String(), carrierCall, replayStmt, decodeExpr, duplexFmt, replayStmt, installUpgradeGate,
	) + nodeBootstrapFor(needReqChunk, needRespPull) + footer

	return &BuildResult{
		Runtime: "nodejs", Profile: profile, Filename: filename, ContentType: "text/javascript; charset=utf-8", Content: content,
		DeployGuide:   buildNodeDeployGuide(esm, filename),
		RollbackGuide: "### Node.js Rollback Guide\n1. Remove the middleware registration and generated file, then restart the application.",
		SHA256:        SHA256HexString(content),
	}
}

func buildNodeDeployGuide(esm bool, filename string) string {
	importLine := fmt.Sprintf("const noone = require('./%s');", filename)
	httpImport := "const http = require('node:http');"
	expressImport := "const express = require('express');"
	koaImport := "const Koa = require('koa');"
	startCmd := "node server.js"
	if esm {
		importLine = fmt.Sprintf("import noone from './%s';", filename)
		httpImport = "import http from 'node:http';"
		expressImport = "import express from 'express';"
		koaImport = "import Koa from 'koa';"
		startCmd = "node server.mjs"
	}
	return fmt.Sprintf(`### Node.js (16+) Deployment Guide
1. Save the generated file as `+"`./%s`"+` in your application root directory.
2. Register the middleware in your entry point:

#### Native `+"`node:http`"+`
`+"```js"+`
%s
%s

const server = http.createServer((req, res) => {
  res.writeHead(200, { 'Content-Type': 'text/plain' });
  res.end('ok');
});
noone.install(server);
server.listen(3000, '0.0.0.0'); // Use '127.0.0.1' for local-only loopback binding
`+"```"+`

#### Express
Register `+"`app.use(noone)`"+` **before** body-parsing middleware such as `+"`express.json()`"+`, `+"`express.urlencoded()`"+`, `+"`express.raw()`"+`, or `+"`multer`"+`, so raw request streams are inspected before downstream parsers consume them.
`+"```js"+`
%s
%s

const app = express();
app.use(noone); // Register before express.json() / express.urlencoded() / multer
app.use(express.json());
const server = app.listen(3000, '0.0.0.0'); // Use '127.0.0.1' for local-only loopback binding
noone.install(server);
`+"```"+`

#### Koa
`+"```js"+`
%s
%s
%s

const app = new Koa();
const server = http.createServer(app.callback());
noone.install(server);
server.listen(3000, '0.0.0.0'); // Use '127.0.0.1' for local-only loopback binding
`+"```"+`

3. Start the server (e.g. `+"`%s`"+`). Use `+"`0.0.0.0`"+` when running in containers or accepting remote connections, or `+"`127.0.0.1`"+` for local-only access. Then configure the Endpoint URL in NoOne (e.g. `+"`http://<host>:3000/`"+` or your mounted route path).`,
		filename, httpImport, importLine, expressImport, importLine, httpImport, koaImport, importLine, startCmd)
}
