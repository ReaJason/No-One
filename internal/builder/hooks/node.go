package hooks

import (
	"fmt"
	"strings"

	"noone/internal/comm/traffic"
)

// ==================== Node.js (CJS / ESM) ====================

func GenerateNodeWithTrafficProfile(pskHex, siteBaseIDHex string, esm bool, tp traffic.TrafficProfile) *BuildResult {
	respPrefix, respSuffix := splitResponseTemplate(tp.Response)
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

	var carrierHelpers strings.Builder
	if tp.Request.Carrier.Type == traffic.CarrierTemplate {
		carrierHelpers.WriteString(`function nnAnchored(buffer,left,right){
const start=left?buffer.indexOf(left):0;
if(start<0)return null;
const offset=start+Buffer.byteLength(left),end=right?buffer.indexOf(right,offset):buffer.length;
return end<0?null:buffer.subarray(offset,end);
}
`)
	}
	if tp.Request.Carrier.Type == traffic.CarrierMultipartField {
		carrierHelpers.WriteString(`function nnMultipart(buffer,type,field){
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
	extractBody := "let encoded=body;"
	switch tp.Request.Carrier.Type {
	case traffic.CarrierTemplate:
		extractBody = "let encoded=body&&nnAnchored(body,left,right);"
	case traffic.CarrierFormField:
		extractBody = "let encoded=body&&Buffer.from(new URLSearchParams(body.toString()).get(field)||'');"
	case traffic.CarrierMultipartField:
		extractBody = "let encoded=body&&nnMultipart(body,req.headers['content-type'],field);"
	}

	content := preamble + fmt.Sprintf(`
const maxWire=%d,maxNonBody=%d,NOONE_PSK_HEX=%s,baseID=%s,installed=new WeakSet(),now=()=>Date.now()/1000|0;
const method=%s,contentType=%s,rules=%s,carrier=%s,field=%s,left=%s,right=%s,encoding=%s,limit=%d,respStatus=%d,respType=%s,respHeaders=%s,cacheControl=%t,respCarrier=%s,respField=%s,respLeft=%s,respRight=%s,respEncoding=%s,fbStatus=%d,fbType=%s,fbBody=%s;

function nnHeaders(req,name){
const raw=req.rawHeaders,values=[];name=name.toLowerCase();
if(!raw){const value=req.headers[name];return value===undefined?[]:[].concat(value).map(String);}
for(let index=0;index+1<raw.length;index+=2)if(raw[index].toLowerCase()===name)values.push(String(raw[index+1]));
return values;
}
function nnCookies(header){
const cookies=Object.create(null);
for(const part of String(header||'').split(';')){const separator=part.indexOf('=');if(separator<=0)continue;const name=part.slice(0,separator).trim();if(name)(cookies[name]||=[]).push(part.slice(separator+1).trim());}
return cookies;
}
function nnValues(req,url,cookies,location,name){
if(location==='header')return nnHeaders(req,name);
if(location==='query')return url.searchParams.getAll(name);
if(location==='cookie')return cookies[name]||[];
}
function nnMatch(actual,rule){
if(rule[2]==='exists')return actual!=null&&actual!=='';
if(actual==null)return false;
if(rule[2]==='exact')return actual===rule[3];
if(rule[2]==='prefix')return actual.startsWith(rule[3]);
return actual.includes(rule[3]);
}
function nnReplay(result,req){
if(result.body&&!req.readableEnded)req.unshift(result.body);
}
function nnGate(req,url,cookies,stream){
const actualType=String(req.headers['content-type']||'').toLowerCase();
if(!stream&&(req.method!==method||contentType&&actualType.split(';')[0].trim()!==contentType))return false;
for(const rule of rules){
let actual=nnValues(req,url,cookies,rule[0],rule[1]);
if(rule[0]==='content_type')actual=stream?'':actualType;
if(rule[0]==='path')actual=url.pathname;
if(![].concat(actual===undefined?[]:actual).some((value)=>nnMatch(value,rule)))return false;
}
return true;
}
%sfunction nnDecode(buffer,encoding){
if(!buffer||encoding==='raw')return buffer;
let text=buffer.toString().trim();
if(!text)return null;
if(encoding==='hex')return text.length%%2===0&&/^[\da-fA-F]+$/.test(text)?Buffer.from(text,'hex'):null;
if(encoding!=='base64'&&encoding!=='base64url')return null;
if(encoding==='base64url'){
if(/[+/]/.test(text))return null;
text=text.replace(/-/g,'+').replace(/_/g,'/').replace(/=+$/,'');
text+='='.repeat((4-text.length%%4)%%4);
}
return /^[A-Za-z\d+/=]+$/.test(text)?Buffer.from(text,'base64'):null;
}
function nnEncode(buffer,encoding){
if(encoding==='raw')return buffer;
if(encoding==='hex')return Buffer.from(buffer.toString('hex'));
const text=buffer.toString('base64');
if(encoding==='base64url')return Buffer.from(text.replace(/\+/g,'-').replace(/\//g,'_').replace(/=+$/,''));
return encoding==='base64'?Buffer.from(text):null;
}
function nnReply(res,wire){
const encoded=nnEncode(wire,respEncoding),headers={...respHeaders};let body;
if(respType)headers['Content-Type']=respType;
if(!encoded||respCarrier!=='raw_body'&&respCarrier!=='template'&&encoded.length>maxNonBody){res.writeHead(500);res.end();return;}
if(!cacheControl)headers['Cache-Control']='no-store';
if(respCarrier==='raw_body')body=encoded;
if(respCarrier==='template')body=Buffer.from(respLeft+encoded+respRight);
if(respCarrier==='header')headers[respField]=String(encoded);
if(respCarrier==='cookie')headers['Set-Cookie']=respField+'='+encoded+'; Path=/; HttpOnly';
headers['Content-Length']=body?body.length:0;res.writeHead(respStatus,headers);res.end(body);
}
function nnBody(req){
return new Promise((resolve)=>{
const chunks=[],expected=Number(req.headers['content-length']);let size=0,settled=false;
const finish=(valid)=>{
if(settled)return;settled=true;
req.off('readable',readable).off('end',done).off('aborted',aborted).off('error',aborted);
const body=Buffer.concat(chunks);
if(!valid&&body.length&&!req.readableEnded&&!req.destroyed)req.unshift(body);
resolve(valid?body:null);
};
const readable=()=>{
while(req.readableLength>0){const part=req.read();if(part===null)break;chunks.push(part);size+=part.length;if(size>limit){finish(false);return;}}
if(expected===size||req.complete&&!Number.isFinite(expected))finish(true);
};
const done=()=>finish(expected===size||req.complete&&!Number.isFinite(expected)),aborted=()=>finish(false);
if(req.readableEnded){resolve(null);return;}
req.on('readable',readable);req.once('end',done);req.once('aborted',aborted);req.once('error',aborted);readable();
});
}
async function nnCarrier(req,url,cookies){
const values=nnValues(req,url,cookies,carrier,field);
if(values)return {encoded:values.length&&values[0].length<=maxNonBody?Buffer.from(values[0]):null};
const length=Number(req.headers['content-length']);
if(Number.isFinite(length)&&length>=0&&length>limit)return {rejected:true};
let body;
try{body=await nnBody(req);}catch(_){}
%s
return {body,encoded};
}
`+exportFn+`
if(req.socket.server)hostServer=req.socket.server;
if(connector&&hostServer)connector.attachServer(hostServer);
const miss=()=>{
if(next){next();return;}
res.writeHead(fbStatus,{'Content-Type':fbType});res.end(fbBody);
};
const url=new URL(req.url||'/','http://localhost'),cookies=nnCookies(req.headers.cookie),bridge=connector&&connector.streamBridge;
if(bridge&&bridge.isStreamRequest(req)&&req.method==='POST'&&nnGate(req,url,cookies,true)){
try{if(await bridge.handleHTTP(req,res))return;}catch(_){}
miss();return;
}
if(!nnGate(req,url,cookies,false)){miss();return;}
const result=await nnCarrier(req,url,cookies);
if(!result){miss();return;}
if(result.rejected){nnReplay(result,req);miss();return;}
const wire=nnDecode(result.encoded,encoding);
if(wire&&wire.length>=72&&wire.length<=maxWire){
if(wire[3]&64){
if(bridge&&bridge.handleDuplexFrame)try{
const duplex=bridge.handleDuplexFrame(wire,req,res,{carrier:respCarrier,encoding:respEncoding,prefix:respLeft,suffix:respRight,headers:respHeaders,status:respStatus});
if(duplex===true)return;
if(Buffer.isBuffer(duplex)){nnReply(res,duplex);return;}
}catch(_){}
}else{
let output=null;
try{output=await nnFrame(wire);}catch(_){}
if(output){nnReply(res,output);return;}
}}
nnReplay(result,req);
miss();
}
async function nnFrame(wire){
if(connector&&!(wire[3]&32))return connector.handleInboundFrameAsync(wire,now());
const request=nnDecrypt(wire);if(!request)return null;
if(request.flags&32)return nnStage(request);
const plain=Buffer.alloc(24);plain.write('NNBS\x01',0,'latin1');plain[5]=3;plain[6]=5;plain.writeUInt32BE(262144,12);bootID.copy(plain,16);
return nnSeal(request,49,plain);
}
function nnWrap(next,previous,server){
return (req,res)=>{
const downstream=()=>{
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
installed.add(server);hostServer=server;
if(connector)connector.attachServer(server);
const previous=server.listeners('request');
for(const listener of previous)server.removeListener('request',listener);
server.on('request',nnWrap(next,previous,server));return server;
};
`, traffic.MaxWireFrameBytes, traffic.MaxNonBodyCarrierBytes, QuoteJSString(pskHex), QuoteJSString(siteBaseIDHex),
		QuoteJSString(tp.Request.Method), QuoteJSString(canonicalMediaType(tp.Request.ContentType)), requestRules.String(), QuoteJSString(tp.Request.Carrier.Type), QuoteJSString(tp.Request.Carrier.FieldName), QuoteJSString(tp.Request.Carrier.LeftAnchor), QuoteJSString(tp.Request.Carrier.RightAnchor), QuoteJSString(tp.Request.Encoding), tp.MaxEncodedRequestBytes(),
		tp.Response.StatusCode, QuoteJSString(tp.Response.ContentType), respHeaders.String(), hasCacheControlHeader(tp.Response.Headers), QuoteJSString(tp.Response.Carrier.Type), QuoteJSString(tp.Response.Carrier.FieldName), QuoteJSString(respPrefix), QuoteJSString(respSuffix), QuoteJSString(tp.Response.Encoding), tp.Response.FallbackStatus, QuoteJSString(tp.Response.FallbackContentType), QuoteJSString(tp.Response.FallbackBody),
		carrierHelpers.String(), extractBody,
	) + nodeBootstrapTemplate + footer

	return &BuildResult{
		Runtime: "nodejs", Profile: profile, Filename: filename, ContentType: "text/javascript; charset=utf-8", Content: content,
		DeployGuide:   "### Node.js (16+) Deployment Guide\n1. Register the generated middleware in the application entry point.\n2. Configure the endpoint URL and connection contract in NoOne Control.",
		RollbackGuide: "### Node.js Rollback Guide\n1. Remove the middleware registration and generated file, then restart the application.",
		SHA256:        SHA256HexString(content),
	}
}
