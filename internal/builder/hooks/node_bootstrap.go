package hooks

import "strings"

const nodeBootstrapBase = `
const crypto=require('crypto'),vm=require('vm'),zlib=require('zlib'),identity=Buffer.from(NOONE_PSK_HEX,'hex'),siteID=Buffer.from(baseID,'hex'),replay=new Set(),transfers=new Map(),bootID=crypto.randomBytes(8),done=Buffer.from('NNBS\x04\x01\x00\x00','latin1'),hmac=crypto.createHmac;
function nnHMAC(k,d){return hmac('sha256',k).update(d).digest();}
function nnDerive(l){return nnHMAC(prk,'nnep4/'+l+'\x01');}
const prk=nnHMAC(siteID,identity),magic=nnDerive('magic').subarray(0,2),keys={cEnc:nnDerive('c2e/enc'),cMac:nnDerive('c2e/mac'),eEnc:nnDerive('e2c/enc'),eMac:nnDerive('e2c/mac')};
let connector=null,connectorDigest=null,nonceCounter=0,hostServer=null;
function nnCTR(k,n,d){if(!d.length)return Buffer.alloc(0);const iv=Buffer.alloc(16);n.copy(iv,0,0,12);iv.writeUInt32BE(1,12);const c=crypto.createCipheriv('aes-128-ctr',k.subarray(0,16),iv);return Buffer.concat([c.update(d),c.final()]);}
function nnAEAD(enc,s,k,n,a,d,t){
const algo=s===1?'aes-128-gcm':'chacha20-poly1305',key=s===1?k.subarray(0,16):k,opts=s===1?undefined:{authTagLength:16};
const c=enc?crypto.createCipheriv(algo,key,n,opts):crypto.createDecipheriv(algo,key,n,opts);
c.setAAD(a);if(!enc)c.setAuthTag(t);
const out=d.length?Buffer.concat([c.update(d),c.final()]):c.final();
return enc?Buffer.concat([a,out,c.getAuthTag()]):out;
}
function nnDecrypt(w){
if(!Buffer.isBuffer(w)||w.length<64||w.length>maxWire)return null;
const h=w.subarray(0,48),s=h[4],p=(h[5]<<16)|(h[6]<<8)|h[7],n=h.subarray(24,36);
if(p!==w.length-64||h[2]>>4!==4||(h[2]&15)>8||!h.subarray(0,2).equals(magic)||Math.abs(now()-n.readUInt32BE(0))>120||!h.subarray(8,20).equals(siteID)||h[3]&1)return null;
let plain=null;const ct=w.subarray(48,-16),tg=w.subarray(-16);
try{
if(s===1||s===3)plain=nnAEAD(0,s,keys.cEnc,n,h,ct,tg);
else if(s===2&&crypto.timingSafeEqual(hmac('sha256',keys.cMac).update(h).update(ct).digest().subarray(0,16),tg))plain=nnCTR(keys.cEnc,n,ct);
}catch(_){return null;}
if(plain===null)return null;
const k=n.toString('hex');if(replay.has(k))return null;if(replay.size===256)replay.delete(replay.values().next().value);replay.add(k);
return {mode:h[2]&15,flags:h[3],suite:s,worker:h.subarray(20,24),nonce:n,traceID:h.subarray(36,48),plain};
}
function nnSeal(r,f,p){
const s=r.suite||1,n=Buffer.alloc(12),m=hmac('sha256',keys.eMac),h=Buffer.alloc(48);
n.writeUInt32BE(now());m.update(r.nonce).update(String(Date.now())).update(String(++nonceCounter));m.digest().copy(n,4,0,8);
magic.copy(h);h[2]=64|r.mode;h[3]=f;h[4]=s;h[5]=(p.length>>>16)&255;h[6]=(p.length>>>8)&255;h[7]=p.length&255;
siteID.copy(h,8);r.worker.copy(h,20);n.copy(h,24);r.traceID.copy(h,36);
if(s===1||s===3)return nnAEAD(1,s,keys.eEnc,n,h,p);
const ct=nnCTR(keys.eEnc,n,p);return Buffer.concat([h,ct,hmac('sha256',keys.eMac).update(h).update(ct).digest().subarray(0,16)]);
}
function nnError(r,c){return nnSeal(r,49,Buffer.from('NNBS\x04\xff'+c,'latin1'));}
function nnInvalid(r){return nnError(r,'chunk_invalid');}
//@@NN_ANY_BEGIN
function nnChallenge(r){const p=Buffer.alloc(24);p.write('NNBS\x04',0,'latin1');p[5]=3;p[6]=5;p.writeUInt32BE(262144,12);bootID.copy(p,16);return nnSeal(r,49,p);}
function nnEvict(){const ts=Date.now();for(const [id,c] of transfers)if(ts-c.touched>60000)transfers.delete(id);return ts;}
//@@NN_END
//@@NN_RESP_BEGIN
function nnStashResp(w){
const ts=nnEvict();if(transfers.size>=8)transfers.delete(transfers.keys().next().value);
const id=crypto.randomBytes(8);transfers.set('r:'+id.toString('hex'),{resp:w,touched:ts});
const slice=w.subarray(0,Math.min(1800,w.length)),plain=Buffer.alloc(22+slice.length);
plain.write('NNBS\x04\x04',0,'latin1');id.copy(plain,6);plain.writeUInt32BE(w.length,14);plain.writeUInt32BE(0,18);slice.copy(plain,22);
return nnSeal({mode:0,suite:w[4]||1,worker:w.subarray(20,24),nonce:w.subarray(24,36),traceID:w.subarray(36,48)},33,plain);
}
function nnPullResp(r){
if(!connector)return nnChallenge(r);
const p=r.plain;if(p.length!==18)return nnInvalid(r);
const ts=nnEvict(),k='r:'+p.toString('hex',6,14),off=p.readUInt32BE(14),tr=transfers.get(k);
if(!tr||!tr.resp||off>=tr.resp.length)return nnInvalid(r);
const end=Math.min(off+1800,tr.resp.length),slice=tr.resp.subarray(off,end);
tr.touched=ts;if(end>=tr.resp.length)transfers.delete(k);
const plain=Buffer.alloc(22+slice.length);
plain.write('NNBS\x04\x04',0,'latin1');p.copy(plain,6,6,14);plain.writeUInt32BE(tr.resp.length,14);plain.writeUInt32BE(off,18);slice.copy(plain,22);
return nnSeal(r,33,plain);
}
//@@NN_END
function nnCore(raw,eph){
const rec={exports:{}};
new vm.Script("(function(module,exports,require){'use strict';"+raw.toString('utf8')+"\n})",{filename:'noone:connector'}).runInThisContext({timeout:2000})(rec,rec.exports,require);
const c=new rec.exports.NoOneConnector(identity,siteID);
if(!eph&&hostServer){c.attachServer(hostServer);c.setUpgradeGate((req)=>nnGate(req,true));}
return c;
}
function nnHash(raw,gz,dig){
raw=gz?zlib.gunzipSync(raw,{maxOutputLength:262144}):raw;
return raw.length<=262144&&crypto.timingSafeEqual(crypto.createHash('sha256').update(raw).digest(),dig)?raw:null;
}
function nnInline(r,st){
const p=st.payload,l=p.readUInt32BE(0);
if(l!==st.totalLength||p.length<4+l+64)return nnInvalid(r);
const raw=nnHash(p.subarray(4,4+l),st.compressed,st.digest);
if(!raw)return nnError(r,'digest_mismatch');
return nnCore(raw,true).handleInboundFrameAsync(p.subarray(4+l),now());
}
function nnChunk(r,st){
if(connector&&connectorDigest&&crypto.timingSafeEqual(connectorDigest,st.digest))return nnSeal(r,33,done);
const ts=Date.now();
for(const [id,c] of transfers)if(ts-c.touched>60000)transfers.delete(id);
let tr=transfers.get(st.id);
if(!tr){if(st.index!==0||transfers.size>=4)return nnInvalid(r);tr={chunks:new Array(st.total),stage:st,touched:ts};transfers.set(st.id,tr);}
const ex=tr.stage;
if(ex.total!==st.total||ex.totalLength!==st.totalLength||ex.compressed!==st.compressed||!ex.digest.equals(st.digest)||tr.chunks[st.index]){transfers.delete(st.id);return nnInvalid(r);}
tr.chunks[st.index]=st.payload;tr.touched=ts;
if(st.index+1<st.total){const nx=Buffer.from('NNBS\x04\x00\x00\x00','latin1');nx.writeUInt16BE(st.index+1,6);return nnSeal(r,33,nx);}
transfers.delete(st.id);
for(let i=0;i<st.total;i++)if(!tr.chunks[i])return nnInvalid(r);
const all=Buffer.concat(tr.chunks);
if(all.length!==st.totalLength)return nnInvalid(r);
const raw=nnHash(all,st.compressed,st.digest);
if(!raw)return nnError(r,'digest_mismatch');
const next=nnCore(raw,false),prev=connector;
connector=next;connectorDigest=Buffer.from(st.digest);
if(prev){
try{if(typeof prev.transportUnstage==='function')prev.transportUnstage();}catch(_){}
try{if(typeof prev.pluginUnloadAll==='function')prev.pluginUnloadAll();else if(prev.pluginCache&&prev.pluginCache.clear)prev.pluginCache.clear();}catch(_){}
crypto.randomFillSync(bootID);
}
return nnSeal(r,33,done);
}
//@@NN_REQ_BEGIN
async function nnFrameChunk(r,st){
if(!connector)return nnChallenge(r);
const ts=nnEvict(),k='f:'+st.id;
let tr=transfers.get(k);
if(!tr){if(st.index!==0||transfers.size>=8)return nnInvalid(r);tr={chunks:new Array(st.total),stage:st,touched:ts};transfers.set(k,tr);}
const ex=tr.stage;
if(ex.total!==st.total||ex.totalLength!==st.totalLength||!ex.digest.equals(st.digest)||tr.chunks[st.index]){transfers.delete(k);return nnInvalid(r);}
tr.chunks[st.index]=st.payload;tr.touched=ts;
if(st.index+1<st.total){const nx=Buffer.from('NNBS\x04\x00\x00\x00','latin1');nx.writeUInt16BE(st.index+1,6);return nnSeal(r,33,nx);}
transfers.delete(k);
for(let i=0;i<st.total;i++)if(!tr.chunks[i])return nnInvalid(r);
const all=Buffer.concat(tr.chunks);
if(all.length!==st.totalLength)return nnInvalid(r);
if(!crypto.timingSafeEqual(crypto.createHash('sha256').update(all).digest(),st.digest))return nnError(r,'digest_mismatch');
const out=await connector.handleInboundFrameAsync(all,now());
return out||nnError(r,'exec_failed');
}
//@@NN_END
function nnStage(r){
const p=r.plain;
//@@NN_RESP_BEGIN
if(p.length>=6&&p.toString('latin1',0,5)==='NNBS\x04'&&p[5]===4)return nnPullResp(r);
//@@NN_END
if(p.length<56||p.toString('latin1',0,5)!=='NNBS\x04')return nnInvalid(r);
const op=p[5],st={compressed:p[6]===1,id:p.toString('hex',8,16),index:p.readUInt16BE(16),total:p.readUInt16BE(18),totalLength:p.readUInt32BE(20),digest:p.subarray(24,56),payload:p.subarray(56)};
//@@NN_REQ_BEGIN
if(op===3){
if(st.total<1||st.total>300||st.index>=st.total||st.totalLength<64||st.totalLength>524288||p[6]!==0||p[7]!==0)return nnInvalid(r);
try{return await nnFrameChunk(r,st);}catch(_){transfers.delete('f:'+st.id);return nnError(r,'exec_failed');}
}
//@@NN_END
if(st.total<1||st.total>64||st.index>=st.total||st.totalLength>262144||p[7]!==0||op!==1&&op!==2||st.total!==1&&op===2)return nnInvalid(r);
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
