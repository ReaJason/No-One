package hooks

import "strings"

const nodeBootstrapBase = `
const C=require('crypto'),vm=require('vm'),zlib=require('zlib'),B=Buffer,identity=B.from(NOONE_PSK_HEX,'hex'),siteID=B.from(baseID,'hex'),replay=new Set(),transfers=new Map(),bootID=C.randomBytes(8),done=B.from('NNBS\x05\x01\x00\x00','latin1'),hmac=C.createHmac,eq=C.timingSafeEqual;
function nnHMAC(k,d){return hmac('sha256',k).update(d).digest();}
function nnDerive(l){return nnHMAC(prk,'nnep5/'+l+'\x01');}
const prk=nnHMAC(siteID,identity),magic=nnDerive('magic').subarray(0,2),keys={cEnc:nnDerive('c2e/enc'),cMac:nnDerive('c2e/mac'),eEnc:nnDerive('e2c/enc'),eMac:nnDerive('e2c/mac')};
let connector=null,connectorDigest=null,nonceCounter=0,hostServer=null;
function nnAad(dir,s,cl,on){const a=B.alloc(19);a[0]=80;a[1]=dir;a[2]=s;a.writeUInt32BE(cl,3);on.copy(a,7);return a;}
function nnCTR(k,n,d){if(!d.length)return B.alloc(0);const iv=B.alloc(16);n.copy(iv,0,0,12);iv.writeUInt32BE(1,12);const c=C.createCipheriv('aes-128-ctr',k.subarray(0,16),iv);return B.concat([c.update(d),c.final()]);}
function nnAEAD(enc,s,k,n,a,d,t){
const algo=s===1?'aes-128-gcm':'chacha20-poly1305',key=s===1?k.subarray(0,16):k,opts=s===1?undefined:{authTagLength:16};
const c=enc?C.createCipheriv(algo,key,n,opts):C.createDecipheriv(algo,key,n,opts);
c.setAAD(a);if(!enc)c.setAuthTag(t);
const out=d.length?B.concat([c.update(d),c.final()]):c.final();
return enc?B.concat([n,out,c.getAuthTag()]):out;
}
function nnDecrypt(w,resp){
if(!B.isBuffer(w)||w.length<76||w.length>1048652)return null;
const on=w.subarray(0,12),ct=w.subarray(12,-16),tg=w.subarray(-16),cl=ct.length;
const ek=resp?keys.eEnc:keys.cEnc,mk=resp?keys.eMac:keys.cMac,dir=resp?1:0;
let inner=null,ms=0;
for(const s of [1,3,2]){
const aad=nnAad(dir,s,cl,on);
try{
if(s===1||s===3){inner=nnAEAD(0,s,ek,on,aad,ct,tg);ms=s;break;}
if(eq(hmac('sha256',mk).update(aad).update(ct).digest().subarray(0,16),tg)){inner=nnCTR(ek,on,ct);ms=2;break;}
}catch(_){}
}
if(!inner||inner.length<48||!inner.subarray(0,2).equals(magic))return null;
const s=inner[4],p=(inner[5]<<16)|(inner[6]<<8)|inner[7],n=inner.subarray(24,36);
if(p!==inner.length-48||inner[2]>>4!==5||(inner[2]&15)>8||s!==ms||!!(inner[3]&1)!==!!resp||!inner.subarray(8,20).equals(siteID))return null;
if(!resp){
if(Math.abs(now()-n.readUInt32BE(0))>120)return null;
const k=n.toString('hex');if(replay.has(k))return null;if(replay.size===256)replay.delete(replay.values().next().value);replay.add(k);
}
return {mode:inner[2]&15,flags:inner[3],suite:s,worker:inner.subarray(20,24),nonce:n,traceID:inner.subarray(36,48),plain:inner.subarray(48)};
}
function nnSeal(r,f,p){
const s=r.suite||1,on=C.randomBytes(12),n=B.alloc(12),m=hmac('sha256',keys.eMac),inner=B.alloc(48+p.length);
n.writeUInt32BE(now());m.update(r.nonce).update(String(Date.now())).update(String(++nonceCounter));m.digest().copy(n,4,0,8);
magic.copy(inner);inner[2]=80|r.mode;inner[3]=f|1;inner[4]=s;inner[5]=(p.length>>>16)&255;inner[6]=(p.length>>>8)&255;inner[7]=p.length&255;
siteID.copy(inner,8);r.worker.copy(inner,20);n.copy(inner,24);r.traceID.copy(inner,36);p.copy(inner,48);
const aad=nnAad(1,s,inner.length,on);
if(s===1||s===3)return nnAEAD(1,s,keys.eEnc,on,aad,inner);
const ct=nnCTR(keys.eEnc,on,inner);return B.concat([on,ct,hmac('sha256',keys.eMac).update(aad).update(ct).digest().subarray(0,16)]);
}
function nnError(r,c){return nnSeal(r,49,B.from('NNBS\x05\xff'+c,'latin1'));}
function nnInvalid(r){return nnError(r,'chunk_invalid');}
//@@NN_ANY_BEGIN
function nnChallenge(r){const p=B.alloc(24);p.write('NNBS\x05',0,'latin1');p[5]=3;p[6]=5;p.writeUInt32BE(262144,12);bootID.copy(p,16);return nnSeal(r,49,p);}
function nnEvict(){const ts=Date.now();for(const [id,c] of transfers)if(ts-c.ts>60000)transfers.delete(id);return ts;}
//@@NN_END
//@@NN_RESP_BEGIN
function nnPullOut(r,id,buf,off){
const sl=buf.subarray(off,Math.min(off+1800,buf.length)),p=B.alloc(22+sl.length);
p.write('NNBS\x05\x04',0,'latin1');id.copy(p,6,0,8);p.writeUInt32BE(buf.length,14);p.writeUInt32BE(off,18);sl.copy(p,22);
return nnSeal(r,33,p);
}
function nnStashResp(w){
const m=nnDecrypt(w,true);
if(!m||(m.flags&32)!==0)return null;
const ts=nnEvict();if(transfers.size>=8)transfers.delete(transfers.keys().next().value);
const id=C.randomBytes(8);transfers.set('r:'+id.toString('hex'),{resp:w,ts});
return nnPullOut({mode:0,suite:m.suite,worker:m.worker,nonce:m.nonce,traceID:m.traceID},id,w,0);
}
function nnPullResp(r){
if(!connector)return nnChallenge(r);
const p=r.plain;if(p.length!==18)return nnInvalid(r);
const ts=nnEvict(),k='r:'+p.toString('hex',6,14),off=p.readUInt32BE(14),tr=transfers.get(k);
if(!tr||!tr.resp||off>=tr.resp.length)return nnInvalid(r);
tr.ts=ts;if(off+1800>=tr.resp.length)transfers.delete(k);
return nnPullOut(r,p.subarray(6,14),tr.resp,off);
}
//@@NN_END
function nnCore(raw,eph){
const rec={exports:{}};
new vm.Script("(function(module,exports,require){'use strict';"+raw.toString('utf8')+"\n})",{filename:'ext:connector'}).runInThisContext({timeout:2000})(rec,rec.exports,require);
const c=new rec.exports.NoOneConnector(identity,siteID);
if(!eph&&hostServer){c.attachServer(hostServer);c.setUpgradeGate((req)=>nnGate(req,true));}
return c;
}
function nnHash(raw,gz,dig){
raw=gz?zlib.gunzipSync(raw,{maxOutputLength:262144}):raw;
return raw.length<=262144&&eq(C.createHash('sha256').update(raw).digest(),dig)?raw:null;
}
function nnInline(r,st){
const p=st.p,l=p.readUInt32BE(0);
if(l!==st.l||p.length<4+l+76)return nnInvalid(r);
const raw=nnHash(p.subarray(4,4+l),st.z,st.d);
if(!raw)return nnError(r,'digest_mismatch');
return nnCore(raw,true).handleInboundFrameAsync(p.subarray(4+l),now());
}
function nnChunk(r,st){
if(connector&&connectorDigest&&eq(connectorDigest,st.d))return nnSeal(r,33,done);
const ts=Date.now();
for(const [id,c] of transfers)if(ts-c.ts>60000)transfers.delete(id);
let tr=transfers.get(st.id);
if(!tr){if(st.i!==0||transfers.size>=4)return nnInvalid(r);tr={c:new Array(st.t),s:st,ts};transfers.set(st.id,tr);}
const ex=tr.s;
if(ex.t!==st.t||ex.l!==st.l||ex.z!==st.z||!ex.d.equals(st.d)||tr.c[st.i]){transfers.delete(st.id);return nnInvalid(r);}
tr.c[st.i]=st.p;tr.ts=ts;
if(st.i+1<st.t){const nx=B.from('NNBS\x05\x00\x00\x00','latin1');nx.writeUInt16BE(st.i+1,6);return nnSeal(r,33,nx);}
transfers.delete(st.id);
for(let i=0;i<st.t;i++)if(!tr.c[i])return nnInvalid(r);
const all=B.concat(tr.c);
if(all.length!==st.l)return nnInvalid(r);
const raw=nnHash(all,st.z,st.d);
if(!raw)return nnError(r,'digest_mismatch');
const next=nnCore(raw,false),prev=connector;
connector=next;connectorDigest=B.from(st.d);
if(prev){
try{if(typeof prev.transportUnstage==='function')prev.transportUnstage();}catch(_){}
try{if(typeof prev.pluginUnloadAll==='function')prev.pluginUnloadAll();else if(prev.pluginCache&&prev.pluginCache.clear)prev.pluginCache.clear();}catch(_){}
C.randomFillSync(bootID);
}
return nnSeal(r,33,done);
}
//@@NN_REQ_BEGIN
async function nnFrameChunk(r,st){
if(!connector)return nnChallenge(r);
const ts=nnEvict(),k='f:'+st.id;
let tr=transfers.get(k);
if(!tr){if(st.i!==0||transfers.size>=8)return nnInvalid(r);tr={c:new Array(st.t),s:st,ts};transfers.set(k,tr);}
const ex=tr.s;
if(ex.t!==st.t||ex.l!==st.l||!ex.d.equals(st.d)||tr.c[st.i]){transfers.delete(k);return nnInvalid(r);}
tr.c[st.i]=st.p;tr.ts=ts;
if(st.i+1<st.t){const nx=B.from('NNBS\x05\x00\x00\x00','latin1');nx.writeUInt16BE(st.i+1,6);return nnSeal(r,33,nx);}
transfers.delete(k);
for(let i=0;i<st.t;i++)if(!tr.c[i])return nnInvalid(r);
const all=B.concat(tr.c);
if(all.length!==st.l)return nnInvalid(r);
if(!eq(C.createHash('sha256').update(all).digest(),st.d))return nnError(r,'digest_mismatch');
const out=await connector.handleInboundFrameAsync(all,now());
return out||nnError(r,'exec_failed');
}
//@@NN_END
function nnStage(r){
const p=r.plain;
//@@NN_RESP_BEGIN
if(p.length>=6&&p.toString('latin1',0,5)==='NNBS\x05'&&p[5]===4)return nnPullResp(r);
//@@NN_END
if(p.length<56||p.toString('latin1',0,5)!=='NNBS\x05')return nnInvalid(r);
const op=p[5],st={z:p[6]===1,id:p.toString('hex',8,16),i:p.readUInt16BE(16),t:p.readUInt16BE(18),l:p.readUInt32BE(20),d:p.subarray(24,56),p:p.subarray(56)};
//@@NN_REQ_BEGIN
if(op===3){
if(st.t<1||st.t>300||st.i>=st.t||st.l<76||st.l>524288||p[6]!==0||p[7]!==0)return nnInvalid(r);
try{return await nnFrameChunk(r,st);}catch(_){transfers.delete('f:'+st.id);return nnError(r,'exec_failed');}
}
//@@NN_END
if(st.t<1||st.t>64||st.i>=st.t||st.l>262144||p[7]!==0||op!==1&&op!==2||st.t!==1&&op===2)return nnInvalid(r);
try{return op===2?nnInline(r,st):nnChunk(r,st);}catch(_){transfers.delete(st.id);return nnError(r,'load_failed');}
}
`

func nodeBootstrapFor(needReqChunk, needRespPull bool) string {
	source := renderBootstrapTemplate(nodeBootstrapBase, needReqChunk, needRespPull)
	if needReqChunk {
		source = strings.Replace(source, "function nnStage(r){", "async function nnStage(r){", 1)
	}
	if needReqChunk || needRespPull {
		source = strings.Replace(source, "transfers.size>=4", "transfers.size>=8", 1)
	}
	return source
}
