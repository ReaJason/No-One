package hooks

const nodeBootstrapTemplate = `
const crypto=require('crypto'),vm=require('vm'),zlib=require('zlib'),identity=Buffer.from(NOONE_PSK_HEX,'hex'),siteID=Buffer.from(baseID,'hex'),replay=new Set(),transfers=new Map(),bootID=crypto.randomBytes(8),done=Buffer.from('NNBS\x03\x01\x00\x00','latin1'),hmac=crypto.createHmac;
function nnHMAC(k,d){return hmac('sha256',k).update(d).digest();}
function nnDerive(l){return nnHMAC(prk,'nnep3/'+l+'\x01');}
const prk=nnHMAC(siteID,identity),magic=nnDerive('magic').subarray(0,2),keys={cEnc:nnDerive('c2e/enc'),cMac:nnDerive('c2e/mac'),eEnc:nnDerive('e2c/enc'),eMac:nnDerive('e2c/mac')};
let connector=null,nonceCounter=0,hostServer=null;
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
if(p!==w.length-64||h[2]>>4!==3||(h[2]&15)>8||!h.subarray(0,2).equals(magic)||Math.abs(now()-n.readUInt32BE(0))>120||!h.subarray(8,20).equals(siteID)||h[3]&1)return null;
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
magic.copy(h);h[2]=48|r.mode;h[3]=f;h[4]=s;h[5]=(p.length>>>16)&255;h[6]=(p.length>>>8)&255;h[7]=p.length&255;
siteID.copy(h,8);r.worker.copy(h,20);n.copy(h,24);r.traceID.copy(h,36);
if(s===1||s===3)return nnAEAD(1,s,keys.eEnc,n,h,p);
const ct=nnCTR(keys.eEnc,n,p);return Buffer.concat([h,ct,hmac('sha256',keys.eMac).update(h).update(ct).digest().subarray(0,16)]);
}
function nnError(r,c){return nnSeal(r,49,Buffer.from('NNBS\x03\xff'+c,'latin1'));}
function nnInvalid(r){return nnError(r,'chunk_invalid');}
function nnCore(raw,eph){
const rec={exports:{}};
new vm.Script('(function(module,exports,require){'+raw.toString('utf8')+'\n})',{filename:'noone:connector'}).runInThisContext({timeout:2000})(rec,rec.exports,require);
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
if(connector)return nnSeal(r,33,done);
const ts=Date.now();
for(const [id,c] of transfers)if(ts-c.touched>60000)transfers.delete(id);
let tr=transfers.get(st.id);
if(!tr){if(st.index!==0||transfers.size>=4)return nnInvalid(r);tr={chunks:new Array(st.total),stage:st,touched:ts};transfers.set(st.id,tr);}
const ex=tr.stage;
if(ex.total!==st.total||ex.totalLength!==st.totalLength||ex.compressed!==st.compressed||!ex.digest.equals(st.digest)||tr.chunks[st.index]){transfers.delete(st.id);return nnInvalid(r);}
tr.chunks[st.index]=st.payload;tr.touched=ts;
if(st.index+1<st.total){const nx=Buffer.from('NNBS\x03\x00\x00\x00','latin1');nx.writeUInt16BE(st.index+1,6);return nnSeal(r,33,nx);}
transfers.delete(st.id);
for(let i=0;i<st.total;i++)if(!tr.chunks[i])return nnInvalid(r);
const all=Buffer.concat(tr.chunks);
if(all.length!==st.totalLength)return nnInvalid(r);
const raw=nnHash(all,st.compressed,st.digest);
if(!raw)return nnError(r,'digest_mismatch');
connector=nnCore(raw,false);
return nnSeal(r,33,done);
}
function nnStage(r){
const p=r.plain;
if(p.length<56||p.toString('latin1',0,5)!=='NNBS\x03')return nnInvalid(r);
const op=p[5],st={compressed:p[6]===1,id:p.toString('hex',8,16),index:p.readUInt16BE(16),total:p.readUInt16BE(18),totalLength:p.readUInt32BE(20),digest:p.subarray(24,56),payload:p.subarray(56)};
if(st.total<1||st.total>64||st.index>=st.total||st.totalLength>262144||p[7]!==0||op!==1&&op!==2||st.total!==1&&op===2)return nnInvalid(r);
try{return op===2?nnInline(r,st):nnChunk(r,st);}catch(_){transfers.delete(st.id);return nnError(r,'load_failed');}
}
`
