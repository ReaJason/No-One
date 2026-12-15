package hooks

const nodeBootstrapTemplate = `
const crypto=require('crypto'),vm=require('vm'),zlib=require('zlib'),identity=Buffer.from(NOONE_PSK_HEX,'hex'),siteID=Buffer.from(baseID,'hex'),replay=new Set(),transfers=new Map(),bootID=crypto.randomBytes(8),done=Buffer.from('NNBS\x01\x01\x00\x00','latin1'),hmac=crypto.createHmac;
function nnHMAC(key,data){return hmac('sha256',key).update(data).digest();}
function nnIV(nonce){return Buffer.concat([Buffer.from([1,0,0,0]),nonce]);}
function nnDerive(label){return nnHMAC(prk,'nnep2/'+label+'\x01');}
const prk=nnHMAC(siteID,identity),magic=nnDerive('magic').subarray(0,2),keys={cEnc:nnDerive('c2e/enc'),cMac:nnDerive('c2e/mac'),eEnc:nnDerive('e2c/enc'),eMac:nnDerive('e2c/mac')};
let connector=null,nonceCounter=0,hostServer=null;

function nnDecrypt(wire){
if(!Buffer.isBuffer(wire)||wire.length>maxWire)return null;
const header=wire.subarray(0,56),nonce=header.subarray(20,32);
if(wire.length<72||header.readUInt32BE(52)!==wire.length-72||header[2]>>4!==2||!header.subarray(0,2).equals(magic))return null;
if(header.readUInt32BE(48)!==0||Math.abs(now()-nonce.readUInt32BE(0))>120)return null;
if(!header.subarray(4,16).equals(siteID)||header[3]&1)return null;
if(!crypto.timingSafeEqual(nnHMAC(keys.cMac,wire.subarray(0,-16)).subarray(0,16),wire.subarray(-16)))return null;
const key=nonce.toString('hex');if(replay.has(key))return null;if(replay.size===256)replay.delete(replay.values().next().value);replay.add(key);
const decipher=crypto.createDecipheriv('chacha20',keys.cEnc,nnIV(nonce));
return {mode:header[2]&15,flags:header[3],worker:header.subarray(16,20),nonce,traceID:header.subarray(32,48),plain:Buffer.concat([decipher.update(wire.subarray(56,-16)),decipher.final()])};
}
function nnSeal(request,flags,plain){
const nonce=Buffer.alloc(12),mac=hmac('sha256',keys.eMac),header=Buffer.alloc(56);
nonce.writeUInt32BE(now());mac.update(request.nonce).update(String(Date.now())).update(String(++nonceCounter));mac.digest().copy(nonce,4,0,8);
magic.copy(header);header[2]=32|request.mode;header[3]=flags;siteID.copy(header,4);request.worker.copy(header,16);nonce.copy(header,20);request.traceID.copy(header,32);header.writeUInt32BE(plain.length,52);
const cipher=crypto.createCipheriv('chacha20',keys.eEnc,nnIV(nonce)),body=Buffer.concat([header,cipher.update(plain),cipher.final()]);
return Buffer.concat([body,nnHMAC(keys.eMac,body).subarray(0,16)]);
}
function nnError(request,code){return nnSeal(request,49,Buffer.from('NNBS\x01\xff'+code,'latin1'));}
function nnInvalid(request){return nnError(request,'chunk_invalid');}
function nnCore(raw,ephemeral){
const record={exports:{}},factory=new vm.Script('(function(module,exports,require){'+raw.toString('utf8')+'\n})',{filename:'noone:connector'}).runInThisContext({timeout:2000});
factory(record,record.exports,require);
const created=new record.exports.NoOneConnector(identity,siteID);
if(!ephemeral&&hostServer){created.attachServer(hostServer);created.setUpgradeGate((req)=>nnGate(req,new URL(req.url||'/','http://localhost'),nnCookies(req.headers.cookie),true));}
return created;
}
function nnHash(raw,compressed,digest){
raw=compressed?zlib.gunzipSync(raw,{maxOutputLength:262144}):raw;
return raw.length<=262144&&crypto.timingSafeEqual(crypto.createHash('sha256').update(raw).digest(),digest)?raw:null;
}
function nnInline(request,stage){
const payload=stage.payload,length=payload.readUInt32BE(0);
if(length!==stage.totalLength||payload.length<4+length+72)return nnInvalid(request);
const raw=nnHash(payload.subarray(4,4+length),stage.compressed,stage.digest);
if(!raw)return nnError(request,'digest_mismatch');
return nnCore(raw,true).handleInboundFrame(payload.subarray(4+length),now());
}
function nnChunk(request,stage){
if(connector)return nnSeal(request,33,done);
const ts=Date.now();
for(const [id,candidate] of transfers)if(ts-candidate.touched>60000)transfers.delete(id);
let transfer=transfers.get(stage.id);
if(!transfer){if(stage.index!==0||transfers.size>=4)return nnInvalid(request);transfer={chunks:new Array(stage.total),stage,touched:ts};transfers.set(stage.id,transfer);}
const expected=transfer.stage;
if(['total','totalLength','compressed'].some((key)=>expected[key]!==stage[key])||!expected.digest.equals(stage.digest)||transfer.chunks[stage.index]){transfers.delete(stage.id);return nnInvalid(request);}
transfer.chunks[stage.index]=stage.payload;transfer.touched=ts;
if(stage.index+1<stage.total){const next=Buffer.from('NNBS\x01\x00\x00\x00','latin1');next.writeUInt16BE(stage.index+1,6);return nnSeal(request,33,next);}
transfers.delete(stage.id);
for(let i=0;i<stage.total;i++)if(!transfer.chunks[i])return nnInvalid(request);
const transmitted=Buffer.concat(transfer.chunks);
if(transmitted.length!==stage.totalLength)return nnInvalid(request);
const raw=nnHash(transmitted,stage.compressed,stage.digest);
if(!raw)return nnError(request,'digest_mismatch');
connector=nnCore(raw,false);
return nnSeal(request,33,done);
}
function nnStage(request){
const plain=request.plain;
if(plain.length<56||plain.toString('latin1',0,5)!=='NNBS\x01')return nnInvalid(request);
const operation=plain[5],stage={compressed:plain[6]===1,id:plain.toString('hex',8,16),index:plain.readUInt16BE(16),total:plain.readUInt16BE(18),totalLength:plain.readUInt32BE(20),digest:plain.subarray(24,56),payload:plain.subarray(56)};
if(stage.total<1||stage.total>64||stage.index>=stage.total||stage.totalLength>262144||plain[7]!==0||operation!==1&&operation!==2||stage.total!==1&&operation===2)return nnInvalid(request);
try{
return operation===2?nnInline(request,stage):nnChunk(request,stage);
}catch(_){transfers.delete(stage.id);return nnError(request,'load_failed');}
}
`
