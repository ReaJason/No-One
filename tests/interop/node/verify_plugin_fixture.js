'use strict';

const assert = require('assert');
const fs = require('fs');
const os = require('os');
const path = require('path');
const crypto = require('crypto');
const http = require('http');
const net = require('net');
const zlib = require('zlib');
const childProcess = require('child_process');
const dgram = require('dgram');
const { NoOneConnector, encodeNTLV, decodeNTLV, packFrame, unpackFrame, deriveKeys, deriveSessionKeys, sealAEAD, openAEAD } = require(path.join(__dirname, '..', '..', '..', 'runtimes', 'connectors', 'node', 'NoOneConnector.js'));

const temp = fs.mkdtempSync(path.join(os.tmpdir(), 'noone-node-interop-'));
const file = path.join(temp, 'sample.txt');
fs.writeFileSync(file, 'first\nsecond\n');
const psk = Buffer.alloc(32, 0x37);
const base = Buffer.alloc(12, 0x82);
const keys = deriveKeys(psk, base);
const endpointID = Buffer.concat([base, Buffer.alloc(4)]);
const connector = new NoOneConnector(psk, base, Buffer.alloc(4), { allowedRoots: [temp] });
let nonceCounter = 1;

function request(req, mode) {
  const now = Math.floor(Date.now() / 1000);
  const nonce = Buffer.alloc(12);
  nonce.writeUInt32BE(now, 0);
  nonce.writeBigUInt64BE(BigInt(nonceCounter++), 4);
  const wire = packFrame(keys, endpointID, mode || 0, 0, 1, nonce, crypto.randomBytes(12), encodeNTLV(req));
  const responseWire = connector.handleInboundFrame(wire, now);
  assert(responseWire, 'authenticated response');
  const unpacked = unpackFrame(keys, responseWire, true, now);
  assert(unpacked, 'authenticated response unpacked');
  const response = decodeNTLV(unpacked.plain, true);
  assert(response, 'NTLV response');
  return response;
}

const handshake = request({ ver: 5 }, 1);
assert.strictEqual(handshake.status, 'ok');
assert.strictEqual(handshake.runtime.language, 'nodejs');
assert.strictEqual(handshake.capabilities.memory_resident, true);
assert.strictEqual(handshake.capabilities.stream_staged, false);
assert.strictEqual(handshake.capabilities.host_track, 'nodejs_http');
assert.strictEqual(handshake.capabilities.websocket_upgrade, false);
assert.deepStrictEqual(handshake.builtin_apis, ['sys.env_probe']);
const payloadCheck = request({ op: 'transport_stage', mux_payload: Buffer.from('invalid'), mux_sha256: Buffer.alloc(32) });
assert.strictEqual(payloadCheck.error_code, 'digest_mismatch');
assert.strictEqual(request({ op: 'transport_stage', mux_payload: Buffer.from('invalid') }).error_code, 'digest_mismatch');
assert.strictEqual(request({ op: 'transport_stage', mux_payload: Buffer.from('throw new Error("bad")'), mux_sha256: crypto.createHash('sha256').update('throw new Error("bad")').digest() }).error_code, 'stage_failed');
assert.strictEqual(request({ ver: 2 }, 1).error, 'version_mismatch');
assert(handshake.builtin_apis.includes('sys.env_probe'));
const environment = request({ op: 'api.call', method: 'sys.env_probe', args: {} }).data;
assert(environment.runtime && environment.env && environment.mounts.length > 0);
assert(typeof environment.memory_bytes === 'bigint' && environment.memory_bytes > 0n);
assert.deepStrictEqual(request({ op: 'echo', data: Buffer.from([0, 1, 255]), meta: { list: [1, 4294967296, true] } }).meta.list, [1, 4294967296n, true]);
for (const value of [9007199254740992n, 9223372036854775807n, -9223372036854775808n]) {
  assert.deepStrictEqual(request({ op: 'echo', meta: { value } }).meta.value, value);
}
const encodedMax = encodeNTLV(9223372036854775807n);
assert.deepStrictEqual(decodeNTLV(encodedMax), 9223372036854775807n);
assert.throws(() => encodeNTLV(9223372036854775808n), /int64 range/);
const outsideRoot = fs.mkdtempSync(path.join(os.tmpdir(), 'noone-node-outside-'));
const siblingRoot = fs.mkdtempSync(path.join(path.dirname(temp), path.basename(temp) + '-sibling-'));
assert.strictEqual(request({ op: 'api.call', method: 'fs.stat_read', args: { path: file } }).error, 'unknown_api');
assert.strictEqual(request({ op: 'api.call', method: 'log.tail', args: { path: file } }).error, 'unknown_api');

const payload = fs.readFileSync(path.join(__dirname, '..', '..', '..', 'runtimes', 'plugins', 'fs_manager', 'node', 'fs_manager.js'));
const args = { action: 'read', path: file, offset: 0, limit: 1024 };
let result = request({ op: 'plugin_exec', plugin_id: 'fs.manager', plugin_ver: '2.0.0', payload, cache: true, args });
assert.strictEqual(result.status, 'ok');
assert.strictEqual(result.data.content.toString(), 'first\nsecond\n');
assert.strictEqual(result.cache_hit, '0');
result = request({ op: 'plugin_exec', plugin_id: 'fs.manager', plugin_ver: '2.0.0', args });
assert.strictEqual(result.cache_hit, '1');
result = request({ op: 'plugin_exec', plugin_id: 'fs.manager', plugin_ver: '2.0.0', cache: false, args });
assert.strictEqual(result.status, 'ok');
assert.strictEqual(result.cache_hit, '1');

// Verify fs.manager copy action (file, overwrite guard, recursive dir, self-containment, symlink target safety, allowed_roots)
const copyDst = path.join(temp, 'sample_copy.txt');
const cpFileRes = request({ op: 'plugin_exec', plugin_id: 'fs.manager', plugin_ver: '2.0.0', args: { action: 'copy', path: file, new_path: copyDst, overwrite: '0', allowed_roots: temp } });
assert.strictEqual(cpFileRes.data.ok, '1');
assert.strictEqual(cpFileRes.data.copied_files, '1');
assert.strictEqual(fs.readFileSync(copyDst, 'utf8'), 'first\nsecond\n');
const cpDupRes = request({ op: 'plugin_exec', plugin_id: 'fs.manager', plugin_ver: '2.0.0', args: { action: 'copy', path: file, new_path: copyDst, overwrite: '0', allowed_roots: temp } });
assert.strictEqual(cpDupRes.data.ok, '0');
assert.strictEqual(cpDupRes.data.error_code, 'already_exists');
const cpOverRes = request({ op: 'plugin_exec', plugin_id: 'fs.manager', plugin_ver: '2.0.0', args: { action: 'copy', path: file, new_path: copyDst, overwrite: '1', allowed_roots: temp } });
assert.strictEqual(cpOverRes.data.ok, '1');
const cpSrcDir = path.join(temp, 'cp_src');
fs.mkdirSync(path.join(cpSrcDir, 'nested'), { recursive: true });
fs.writeFileSync(path.join(cpSrcDir, 'nested', 'body.txt'), 'node-copy-tree', 'utf8');
const cpDstDir = path.join(temp, 'cp_parent', 'dst');
const cpDirRes = request({ op: 'plugin_exec', plugin_id: 'fs.manager', plugin_ver: '2.0.0', args: { action: 'copy', path: cpSrcDir, new_path: cpDstDir, recursive: '1', create_parents: '1', overwrite: '0', allowed_roots: temp } });
assert.strictEqual(cpDirRes.data.ok, '1');
assert.strictEqual(cpDirRes.data.copied_files, '1');
assert.strictEqual(fs.readFileSync(path.join(cpDstDir, 'nested', 'body.txt'), 'utf8'), 'node-copy-tree');
const cpSelfRes = request({ op: 'plugin_exec', plugin_id: 'fs.manager', plugin_ver: '2.0.0', args: { action: 'copy', path: cpSrcDir, new_path: path.join(cpSrcDir, 'inside'), recursive: '1', allowed_roots: temp } });
assert.strictEqual(cpSelfRes.data.ok, '0');
assert.strictEqual(cpSelfRes.data.error_code, 'invalid_argument');
const cpDeniedRes = request({ op: 'plugin_exec', plugin_id: 'fs.manager', plugin_ver: '2.0.0', args: { action: 'copy', path: file, new_path: path.join(outsideRoot, 'denied.txt'), allowed_roots: temp } });
assert.strictEqual(cpDeniedRes.data.ok, '0');
assert.strictEqual(cpDeniedRes.data.error_code, 'permission_denied');
if (process.platform !== 'win32') {
  const victim = path.join(temp, 'sym_victim.txt');
  const dstLink = path.join(temp, 'dst_sym.txt');
  fs.writeFileSync(victim, 'node-untouched', 'utf8');
  fs.symlinkSync(victim, dstLink);
  const cpSymRes = request({ op: 'plugin_exec', plugin_id: 'fs.manager', plugin_ver: '2.0.0', args: { action: 'copy', path: file, new_path: dstLink, overwrite: '1', allowed_roots: temp } });
  assert.strictEqual(cpSymRes.data.ok, '1');
  assert.strictEqual(fs.readFileSync(victim, 'utf8'), 'node-untouched');
  assert.strictEqual(fs.lstatSync(dstLink).isSymbolicLink(), false);
}

function verifyFsTransferV14(pluginVer, tag) {
  const expectedNodeId = crypto.createHash('md5').update((os.hostname() || '') + '|' + os.tmpdir(), 'utf8').digest('hex').slice(0, 16);
  const wrongNodeId = expectedNodeId === '0000000000000000' ? '1111111111111111' : '0000000000000000';
  const execFs = (a) => request({ op: 'plugin_exec', plugin_id: 'fs.manager', plugin_ver: pluginVer, args: a }).data;

  // node_id & expected_node_id (node_mismatch before touching disk)
  const mismatchTarget = path.join(temp, `${tag}_mismatch.bin`);
  const mismatchRes = execFs({
    action: 'upload',
    upload_id: `${tag}-mismatch`,
    path: mismatchTarget,
    offset: 0,
    is_last: '1',
    chunk: Buffer.from('should-not-write'),
    expected_node_id: wrongNodeId,
    allowed_roots: temp,
  });
  assert.strictEqual(mismatchRes.ok, '0');
  assert.strictEqual(mismatchRes.error_code, 'node_mismatch');
  assert.strictEqual(fs.existsSync(mismatchTarget), false);

  // Unknown staging_mode rejected
  const badModeRes = execFs({
    action: 'upload',
    upload_id: `${tag}-badmode`,
    path: mismatchTarget,
    staging_mode: 'bogus_mode',
    probe: '1',
    allowed_roots: temp,
  });
  assert.strictEqual(badModeRes.ok, '0');
  assert.strictEqual(badModeRes.error_code, 'invalid_argument');

  // staging_mode=target_dir + chunk_len/chunk_md5 + mtime + probe
  const tdDir = path.join(temp, `${tag}_target_dir`, 'nested');
  const tdDst = path.join(tdDir, 'uploaded.bin');
  const tdUploadId = `${tag}-td-1`;
  const tdProbeMissing = execFs({
    action: 'upload',
    upload_id: tdUploadId,
    path: tdDst,
    staging_mode: 'target_dir',
    probe: '1',
    allowed_roots: temp,
  });
  assert.strictEqual(tdProbeMissing.ok, '1');
  assert.strictEqual(tdProbeMissing.exists, '0');
  assert.strictEqual(tdProbeMissing.received_bytes, '0');
  assert.strictEqual(tdProbeMissing.node_id, expectedNodeId);

  const part1 = Buffer.from('hello-v14-');
  const part2 = Buffer.from('transfer-world!');
  const fullBuf = Buffer.concat([part1, part2]);
  const fullSha = crypto.createHash('sha256').update(fullBuf).digest('hex');
  const part1Md5 = crypto.createHash('md5').update(part1).digest('hex');
  const part2Md5 = crypto.createHash('md5').update(part2).digest('hex');

  const tdChunk1 = execFs({
    action: 'upload',
    upload_id: tdUploadId,
    path: tdDst,
    staging_mode: 'target_dir',
    create_parents: '1',
    offset: 0,
    is_last: '0',
    chunk: part1,
    chunk_len: String(part1.length),
    chunk_md5: part1Md5,
    expected_node_id: expectedNodeId,
    allowed_roots: temp,
  });
  assert.strictEqual(tdChunk1.ok, '1', tdChunk1.error_message);
  assert.strictEqual(tdChunk1.finished, '0');
  assert.strictEqual(tdChunk1.received_bytes, String(part1.length));
  assert.strictEqual(tdChunk1.node_id, expectedNodeId);
  const tdPartPath = path.join(tdDir, `.upl-${tdUploadId}.part`);
  assert.strictEqual(fs.existsSync(tdPartPath), true);

  const tdProbeMid = execFs({
    action: 'upload',
    upload_id: tdUploadId,
    path: tdDst,
    staging_mode: 'target_dir',
    probe: '1',
    expected_node_id: expectedNodeId,
    allowed_roots: temp,
  });
  assert.strictEqual(tdProbeMid.ok, '1');
  assert.strictEqual(tdProbeMid.exists, '1');
  assert.strictEqual(tdProbeMid.received_bytes, String(part1.length));
  assert.strictEqual(tdProbeMid.node_id, expectedNodeId);

  // Corrupted chunk_md5 & chunk_len rejected before writing to disk
  const badMd5Res = execFs({
    action: 'upload',
    upload_id: tdUploadId,
    path: tdDst,
    staging_mode: 'target_dir',
    offset: part1.length,
    is_last: '1',
    chunk: part2,
    chunk_md5: '00000000000000000000000000000000',
    expected_node_id: expectedNodeId,
    allowed_roots: temp,
  });
  assert.strictEqual(badMd5Res.ok, '0');
  assert.strictEqual(badMd5Res.error_code, 'chunk_corrupted');
  assert.strictEqual(fs.statSync(tdPartPath).size, part1.length);

  const badLenRes = execFs({
    action: 'upload',
    upload_id: tdUploadId,
    path: tdDst,
    staging_mode: 'target_dir',
    offset: part1.length,
    is_last: '1',
    chunk: part2,
    chunk_len: String(part2.length + 1),
    expected_node_id: expectedNodeId,
    allowed_roots: temp,
  });
  assert.strictEqual(badLenRes.ok, '0');
  assert.strictEqual(badLenRes.error_code, 'chunk_corrupted');
  assert.strictEqual(fs.statSync(tdPartPath).size, part1.length);

  const wantMtime = 1700000000;
  const tdChunk2 = execFs({
    action: 'upload',
    upload_id: tdUploadId,
    path: tdDst,
    staging_mode: 'target_dir',
    offset: part1.length,
    is_last: '1',
    chunk: part2,
    chunk_len: String(part2.length),
    chunk_md5: part2Md5,
    expected_sha256: fullSha,
    expected_node_id: expectedNodeId,
    mtime: String(wantMtime),
    allowed_roots: temp,
  });
  assert.strictEqual(tdChunk2.ok, '1', tdChunk2.error_message);
  assert.strictEqual(tdChunk2.finished, '1');
  assert.strictEqual(tdChunk2.node_id, expectedNodeId);
  assert.strictEqual(tdChunk2.sha256, fullSha);
  assert.strictEqual(tdChunk2.mtime, String(wantMtime));
  assert.strictEqual(fs.existsSync(tdPartPath), false);
  assert.deepStrictEqual(fs.readFileSync(tdDst), fullBuf);
  assert.strictEqual(Math.floor(fs.statSync(tdDst).mtimeMs / 1000), wantMtime);

  // staging_mode=custom_dir traversal + allowed_roots + round-trip
  const cdTravRes = execFs({
    action: 'upload',
    upload_id: `${tag}-cd-trav`,
    path: path.join(temp, `${tag}_cd.bin`),
    staging_mode: 'custom_dir',
    staging_dir: path.join(temp, '..', 'escape'),
    probe: '1',
    allowed_roots: temp,
  });
  assert.strictEqual(cdTravRes.ok, '0');
  const cdOutsideRes = execFs({
    action: 'upload',
    upload_id: `${tag}-cd-out`,
    path: path.join(temp, `${tag}_cd.bin`),
    staging_mode: 'custom_dir',
    staging_dir: outsideRoot,
    probe: '1',
    allowed_roots: temp,
  });
  assert.strictEqual(cdOutsideRes.ok, '0');
  assert.strictEqual(cdOutsideRes.error_code, 'permission_denied');
  const customDir = path.join(temp, `${tag}_staging`);
  const cdDst = path.join(temp, `${tag}_cd_ok.bin`);
  const cdCommit = execFs({
    action: 'upload',
    upload_id: `${tag}-cd-ok`,
    path: cdDst,
    staging_mode: 'custom_dir',
    staging_dir: customDir,
    create_parents: '1',
    offset: 0,
    is_last: '1',
    chunk: fullBuf,
    expected_sha256: fullSha,
    allowed_roots: temp,
  });
  assert.strictEqual(cdCommit.ok, '1', cdCommit.error_message);
  assert.strictEqual(cdCommit.node_id, expectedNodeId);
  assert.deepStrictEqual(fs.readFileSync(cdDst), fullBuf);

  // staging_mode=in_place probe, multi-chunk commit, and abort_unlink
  const ipDst = path.join(temp, `${tag}_inplace.bin`);
  const ipC1 = execFs({
    action: 'upload',
    upload_id: `${tag}-ip-1`,
    path: ipDst,
    staging_mode: 'in_place',
    offset: 0,
    is_last: '0',
    chunk: part1,
    allowed_roots: temp,
  });
  assert.strictEqual(ipC1.ok, '1', ipC1.error_message);
  assert.strictEqual(ipC1.node_id, expectedNodeId);
  assert.strictEqual(fs.existsSync(ipDst), true);
  const ipProbe = execFs({
    action: 'upload',
    upload_id: `${tag}-ip-1`,
    path: ipDst,
    staging_mode: 'in_place',
    probe: '1',
    allowed_roots: temp,
  });
  assert.strictEqual(ipProbe.ok, '1');
  assert.strictEqual(ipProbe.exists, '1');
  assert.strictEqual(ipProbe.received_bytes, String(part1.length));
  assert.strictEqual(ipProbe.node_id, expectedNodeId);
  const ipC2 = execFs({
    action: 'upload',
    upload_id: `${tag}-ip-1`,
    path: ipDst,
    staging_mode: 'in_place',
    offset: part1.length,
    is_last: '1',
    chunk: part2,
    expected_sha256: fullSha,
    mtime: String(wantMtime),
    allowed_roots: temp,
  });
  assert.strictEqual(ipC2.ok, '1', ipC2.error_message);
  assert.strictEqual(ipC2.node_id, expectedNodeId);
  assert.strictEqual(ipC2.mtime, String(wantMtime));
  assert.deepStrictEqual(fs.readFileSync(ipDst), fullBuf);

  const ipAbortDst = path.join(temp, `${tag}_inplace_abort.bin`);
  assert.strictEqual(execFs({
    action: 'upload',
    upload_id: `${tag}-ip-abort`,
    path: ipAbortDst,
    staging_mode: 'in_place',
    offset: 0,
    is_last: '0',
    chunk: part1,
    allowed_roots: temp,
  }).ok, '1');
  const ipAbortRes = execFs({
    action: 'upload',
    upload_id: `${tag}-ip-abort`,
    path: ipAbortDst,
    staging_mode: 'in_place',
    abort: '1',
    abort_unlink: '1',
    allowed_roots: temp,
  });
  assert.strictEqual(ipAbortRes.ok, '1');
  assert.strictEqual(ipAbortRes.aborted, '1');
  assert.strictEqual(ipAbortRes.node_id, expectedNodeId);
  assert.strictEqual(fs.existsSync(ipAbortDst), false);

  // download with_chunk_md5 & chunk_len
  const dlWithMd5 = execFs({
    action: 'download',
    path: tdDst,
    offset: 0,
    chunk_size: part1.length,
    with_chunk_md5: '1',
    allowed_roots: temp,
  });
  assert.strictEqual(dlWithMd5.ok, '1');
  assert.strictEqual(dlWithMd5.chunk_len, String(part1.length));
  assert.strictEqual(dlWithMd5.chunk_md5, part1Md5);
  assert.deepStrictEqual(dlWithMd5.chunk, part1);

  const dlNoMd5 = execFs({
    action: 'download',
    path: tdDst,
    offset: part1.length,
    chunk_size: part2.length,
    allowed_roots: temp,
  });
  assert.strictEqual(dlNoMd5.ok, '1');
  assert.strictEqual(dlNoMd5.chunk_len, String(part2.length));
  assert.strictEqual(dlNoMd5.chunk_md5, undefined);
  assert.deepStrictEqual(dlNoMd5.chunk, part2);
}

verifyFsTransferV14('2.0.0', 'std');
assert.strictEqual(request({ op: 'plugin_list' }).plugins[0], 'fs.manager@2.0.0');
const muxPayload = fs.readFileSync(path.join(__dirname, '..', '..', '..', 'runtimes', 'connectors', 'node', 'mux', 'node_mux_ext.js'));
const stage = request({ op: 'transport_stage', mux_payload: muxPayload, mux_sha256: crypto.createHash('sha256').update(muxPayload).digest() });
assert.strictEqual(stage.status, 'ok', stage.error_detail && stage.error_detail.toString());
assert.strictEqual(stage.stream_staged, true);
assert.strictEqual(stage.capabilities.host_track, 'nodejs_http');
assert.strictEqual(request({ op: 'transport_stage', mux_payload: muxPayload, mux_sha256: crypto.createHash('sha256').update(muxPayload).digest() }).status, 'ok');
const outboundFrames = [];
const session = connector.streamEngine.muxOpen('pipe', { write(wire) { outboundFrames.push(wire); }, close() {} }).session;
const nowHs = Math.floor(Date.now() / 1000);
const clientSalt = crypto.randomBytes(16);
const openNonce = Buffer.alloc(12); openNonce.writeUInt32BE(nowHs, 0); openNonce.writeBigUInt64BE(BigInt(nonceCounter++), 4);
assert(session.feed(packFrame(keys, endpointID, 1, 0, 1, openNonce, crypto.randomBytes(12), encodeNTLV({ op: 'session_open', suites: Buffer.from([1]), client_salt: clientSalt })), nowHs));
const hsOut = decodeNTLV(unpackFrame(keys, outboundFrames.shift(), true, nowHs).plain, true);
const sk = deriveSessionKeys(keys.prk, clientSalt, hsOut.server_salt, hsOut.suite);
let sendSeq = 0n;
function seqNonce(iv, seq) {
  const out = Buffer.from(iv);
  const hi = Number((seq >> 32n) & 0xffffffffn) >>> 0, lo = Number(seq & 0xffffffffn) >>> 0;
  out[4] ^= (hi >>> 24) & 255; out[5] ^= (hi >>> 16) & 255; out[6] ^= (hi >>> 8) & 255; out[7] ^= hi & 255;
  out[8] ^= (lo >>> 24) & 255; out[9] ^= (lo >>> 16) & 255; out[10] ^= (lo >>> 8) & 255; out[11] ^= lo & 255;
  return out;
}
function streamFrame(mode, streamID, payload, flags, overrideSeq) {
  const plain = payload || Buffer.alloc(0);
  const hdr = Buffer.alloc(9);
  hdr[0] = ((mode & 15) << 4) | ((flags || 0) & 15);
  hdr.writeUInt32BE(streamID >>> 0, 1);
  hdr.writeUInt32BE(plain.length >>> 0, 5);
  const seq = overrideSeq !== undefined ? overrideSeq : sendSeq++;
  const blk = Buffer.alloc(16);
  seqNonce(sk.c2eHdrIV, seq).copy(blk, 0, 0, 12);
  blk.writeUInt32BE(1, 12);
  const c = crypto.createCipheriv('aes-128-ecb', sk.c2eHdr.subarray(0, 16), null);
  c.setAutoPadding(false);
  const mask = Buffer.concat([c.update(blk), c.final()]);
  for (let i = 0; i < 9; i++) hdr[i] ^= mask[i];
  const { ct, tag } = sealAEAD(sk.suite, sk.c2eEnc, sk.c2eMac, seqNonce(sk.c2eIV, seq), hdr, plain, true);
  return Buffer.concat([hdr, ct, tag]);
}
const echoOpen = Buffer.concat([Buffer.from([0x00, 4]), Buffer.from('echo'), encodeNTLV({})]);
assert(session.feed(streamFrame(2, 1, echoOpen), nowHs));
assert(session.feed(streamFrame(3, 1, Buffer.from('stream-data'), 2), nowHs));
const rpcReq = Buffer.concat([Buffer.from([0, 0, 0, 1]), encodeNTLV({ op: 'echo', data: Buffer.from('mux-unary') })]);
assert(session.feed(streamFrame(0, 0, rpcReq), nowHs));
// Replaying old seq=0 fails AEAD authentication and closes session
assert.strictEqual(session.feed(streamFrame(3, 1, Buffer.from('replay'), 0, 0n), nowHs), false);
connector.streamEngine.muxClose(session.id);
const unstage = request({ op: 'transport_unstage' });
assert.strictEqual(unstage.stream_staged, false);
assert.strictEqual(connector.streamBridge, null);
assert.strictEqual(session.closed, true);
assert.strictEqual(request({ op: 'plugin_unload', plugin_id: '*' }).unloaded, 1);

(async () => {
  const netFixturePath = process.env['NOONE_NET_FIXTURE_CONFIG'];
  const netFixture = netFixturePath && fs.existsSync(netFixturePath) ? JSON.parse(fs.readFileSync(netFixturePath, 'utf8')) : null;
  function packPortList(ports) {
    const out = Buffer.alloc(ports.length * 2);
    for (let i = 0; i < ports.length; i++) out.writeUInt16BE(ports[i], i * 2);
    return out;
  }
  function unpackPortList(buf) {
    const b = Buffer.isBuffer(buf) ? buf : Buffer.from(buf && buf.data ? buf.data : buf || []);
    const out = [];
    for (let i = 0; i + 1 < b.length; i += 2) out.push(b.readUInt16BE(i));
    return out;
  }
  const openSrv = net.createServer();
  await new Promise((resolve) => openSrv.listen(0, '127.0.0.1', resolve));
  const openPort = openSrv.address().port;
  const tmpSrv = net.createServer();
  await new Promise((resolve) => tmpSrv.listen(0, '127.0.0.1', resolve));
  const closedPort = tmpSrv.address().port;
  await new Promise((resolve) => tmpSrv.close(resolve));
  try {
    const psPayload = fs.readFileSync(path.join(__dirname, '..', '..', '..', 'runtimes', 'plugins', 'port_scan', 'node', 'port_scan.js'));
    const packed = Buffer.alloc(4);
    packed.writeUInt16BE(openPort, 0);
    packed.writeUInt16BE(closedPort, 2);
    const nowPs = Math.floor(Date.now() / 1000);
    const nonce = Buffer.alloc(12);
    nonce.writeUInt32BE(nowPs, 0);
    nonce.writeBigUInt64BE(BigInt(nonceCounter++), 4);
    const wire = packFrame(keys, endpointID, 0, 0, 1, nonce, crypto.randomBytes(12), encodeNTLV({
      op: 'plugin_exec', plugin_id: 'net.port_scan', plugin_ver: '1.0.0', payload: psPayload, cache: true,
      args: { ip: '127.0.0.1', p: packed, t: 500, c: 8 },
    }));
    const respWire = await connector.handleInboundFrameAsync(wire, nowPs);
    assert(respWire, 'net.port_scan async response missing');
    const psResp = decodeNTLV(unpackFrame(keys, respWire, true, nowPs).plain, true);
    assert.strictEqual(psResp.status, 'ok');
    assert.strictEqual(psResp.data.ok, '1');
    assert.strictEqual(psResp.data.b, 'net');
    assert.strictEqual(psResp.data.n, '2');
    assert(Buffer.isBuffer(psResp.data.o) && psResp.data.o.length === 2 && psResp.data.o.readUInt16BE(0) === openPort, 'net.port_scan open port mismatch');

    const reconPayload = fs.readFileSync(path.join(__dirname, '..', '..', '..', 'runtimes', 'plugins', 'recon', 'node', 'recon.js'));
    async function asyncPluginExec(payload, pluginID, args) {
      const nowEx = Math.floor(Date.now() / 1000);
      const nonce = Buffer.alloc(12);
      nonce.writeUInt32BE(nowEx, 0);
      nonce.writeBigUInt64BE(BigInt(nonceCounter++), 4);
      const wire = packFrame(keys, endpointID, 0, 0, 1, nonce, crypto.randomBytes(12), encodeNTLV({
        op: 'plugin_exec', plugin_id: pluginID, plugin_ver: '1.0.0', payload, cache: true, args,
      }));
      const respWire = await connector.handleInboundFrameAsync(wire, nowEx);
      assert(respWire, pluginID + ' async response missing');
      return decodeNTLV(unpackFrame(keys, respWire, true, nowEx).plain, true);
    }

    if (netFixture) {
      const openPorts = [netFixture.http_banner_port, netFixture.ssh_banner_port, netFixture.mysql_banner_port, netFixture.redis_banner_port].sort((a, b) => a - b);
      const scanPorts = openPorts.concat([netFixture.closed_tcp_port]);
      const enhancedArgs = {
        ip: netFixture.host, p: packPortList(scanPorts), t: '800', c: '16', eh: '5000',
        gb: '1', fp: '1', ud: '1', bt: '1000', bb: '2048',
        up: packPortList([netFixture.udp_echo_port, netFixture.udp_silent_port]),
        uh: '68656c6c6f', ut: '300', um: '4096',
      };
      const enchResp = await asyncPluginExec(psPayload, 'net.port_scan', enhancedArgs);
      assert.strictEqual(enchResp.status, 'ok');
      assert.strictEqual(enchResp.data.ok, '1', enchResp.data.error_code + ':' + enchResp.data.error_message);
      assert.strictEqual(enchResp.data.n, String(scanPorts.length));
      assert.deepStrictEqual(unpackPortList(enchResp.data.o), openPorts, 'node enhanced open ports mismatch');
      const banners = JSON.parse(enchResp.data.bn);
      const fingerprints = JSON.parse(enchResp.data.fp);
      const udpResults = JSON.parse(enchResp.data.ur);
      assert.strictEqual(banners.length, 4);
      assert.strictEqual(fingerprints.length, 4);
      assert.strictEqual(udpResults.length, 2);
      const expectedFp = {};
      expectedFp[netFixture.http_banner_port] = { service: 'http', product: 'nginx', version: '1.25.0' };
      expectedFp[netFixture.ssh_banner_port] = { service: 'ssh', product: 'OpenSSH', version: '9.6p1' };
      expectedFp[netFixture.mysql_banner_port] = { service: 'mysql', product: 'MySQL', version: netFixture.mysql_version };
      expectedFp[netFixture.redis_banner_port] = { service: 'redis', product: 'Redis', version: '7.2.4' };
      for (let i = 0; i < banners.length; i++) {
        const b = banners[i];
        assert.strictEqual(b.port, openPorts[i], 'node banner port order mismatch');
        assert(typeof b.banner === 'string' && b.banner.length > 0, 'node banner text missing');
        assert(typeof b.raw_hex === 'string' && b.raw_hex.length > 0, 'node banner raw_hex missing');
        if (b.port === netFixture.http_banner_port) assert(b.banner.includes('Server: nginx/1.25.0'));
        if (b.port === netFixture.ssh_banner_port) assert(b.banner.startsWith('SSH-2.0-OpenSSH_9.6p1'));
        if (b.port === netFixture.mysql_banner_port) assert(b.raw_hex.includes(Buffer.from(netFixture.mysql_version).toString('hex')));
        if (b.port === netFixture.redis_banner_port) assert(b.banner.includes('redis_version:7.2.4'));
      }
      for (const fp of fingerprints) {
        const want = expectedFp[fp.port];
        assert(want, 'node unexpected fingerprint port ' + fp.port);
        assert.strictEqual(fp.service, want.service, 'node fp service ' + JSON.stringify(fp));
        assert.strictEqual(fp.product, want.product, 'node fp product ' + JSON.stringify(fp));
        assert.strictEqual(fp.version, want.version, 'node fp version ' + JSON.stringify(fp));
        assert.strictEqual(fp.confidence, 'high');
      }
      const echoRes = udpResults.find((u) => u.port === netFixture.udp_echo_port);
      const silentRes = udpResults.find((u) => u.port === netFixture.udp_silent_port);
      assert(echoRes && silentRes);
      assert.strictEqual(echoRes.status, 'responded');
      assert.strictEqual(echoRes.sent_hex, '68656c6c6f');
      assert.strictEqual(echoRes.response_hex, '6563686f3a68656c6c6f');
      assert.strictEqual(echoRes.response_bytes, 10);
      assert.strictEqual(echoRes.response_text, 'echo:hello');
      assert.strictEqual(silentRes.status, 'no_response');
      assert.strictEqual(silentRes.error_code, 'timeout');
      assert.deepStrictEqual(unpackPortList(enchResp.data.u), [netFixture.udp_echo_port], 'node responded udp port mismatch');

      const fpOnlyResp = await asyncPluginExec(psPayload, 'net.port_scan', {
        ip: netFixture.host, p: packPortList(openPorts), t: '800', c: '8', eh: '3000', gb: '0', fp: '1', ud: '0', bt: '800', bb: '2048',
      });
      assert.strictEqual(fpOnlyResp.data.ok, '1');
      assert.strictEqual(fpOnlyResp.data.bn, undefined, 'node fp-only should omit banners');
      assert.strictEqual(JSON.parse(fpOnlyResp.data.fp).length, 4);
      assert.strictEqual(fpOnlyResp.data.ur, undefined);

      const offResp = await asyncPluginExec(psPayload, 'net.port_scan', {
        ip: netFixture.host, p: packPortList(openPorts), t: '800', c: '8', eh: '3000', gb: 'true', fp: 'yes', ud: 'true',
      });
      assert.strictEqual(offResp.data.ok, '1');
      assert.strictEqual(offResp.data.bn, undefined);
      assert.strictEqual(offResp.data.fp, undefined);
      assert.strictEqual(offResp.data.ur, undefined);

      const emptyResp = await asyncPluginExec(psPayload, 'net.port_scan', {
        ip: netFixture.host, p: packPortList([netFixture.closed_tcp_port]), t: '500', c: '4', eh: '1500', gb: '0', fp: '0', ud: '1',
        up: packPortList([netFixture.udp_echo_port]), uh: '', ut: '300', um: '4096',
      });
      assert.strictEqual(emptyResp.data.ok, '1');
      const emptyUdp = JSON.parse(emptyResp.data.ur);
      assert.strictEqual(emptyUdp[0].sent_bytes, 0);
      assert.strictEqual(emptyUdp[0].sent_hex, '');
      assert.strictEqual(emptyUdp[0].status, 'responded');
      assert.strictEqual(emptyUdp[0].response_hex, '6563686f3a');

      const badHexResp = await asyncPluginExec(psPayload, 'net.port_scan', {
        ip: netFixture.host, p: packPortList([netFixture.closed_tcp_port]), t: '500', c: '4', eh: '1500', gb: '0', fp: '0', ud: '1',
        up: packPortList([netFixture.udp_echo_port]), uh: 'zz', ut: '300', um: '4096',
      });
      assert.strictEqual(badHexResp.data.ok, '0');
      assert.strictEqual(badHexResp.data.error_code, 'invalid_udp_payload');

      const limitResp = await asyncPluginExec(psPayload, 'net.port_scan', {
        ip: netFixture.host, p: packPortList([netFixture.http_banner_port]), t: '500', c: '4', eh: '1500', gb: '1', fp: '0', ud: '0', bt: '500', bb: '64',
      });
      assert.strictEqual(limitResp.data.ok, '1');
      const limitedBanners = JSON.parse(limitResp.data.bn);
      assert.strictEqual(limitedBanners.length, 1);
      assert.strictEqual(limitedBanners[0].bytes_read, 64, 'node banner max bytes mismatch');
      assert.strictEqual(limitedBanners[0].raw_hex.length, 128);
    }
    assert.strictEqual(request({ op: 'plugin_unload', plugin_id: '*' }).unloaded, 1);

    const reconBadResp = await asyncPluginExec(reconPayload, 'net.recon', { a: 'bogus_action' });
    assert.strictEqual(reconBadResp.status, 'ok');
    assert.strictEqual(reconBadResp.data.ok, '0');
    assert.strictEqual(reconBadResp.data.error_code, 'invalid_action');
    const closedUdpSock = dgram.createSocket('udp4');
    await new Promise((resolve) => closedUdpSock.bind(0, '127.0.0.1', resolve));
    const closedUdpPort = closedUdpSock.address().port;
    await new Promise((resolve) => closedUdpSock.close(resolve));
    const reconUdpResp = await asyncPluginExec(reconPayload, 'net.recon', { a: 'udp_probe', h: '127.0.0.1', p: closedUdpPort, ph: '00ff', t: 200, m: 256 });
    assert.strictEqual(reconUdpResp.status, 'ok');
    assert.strictEqual(reconUdpResp.data.ok, '1');
    assert.strictEqual(reconUdpResp.data.b, 'node');
    const reconUdpResult = JSON.parse(reconUdpResp.data.result);
    assert.strictEqual(reconUdpResult.action, 'udp_probe');
    assert.strictEqual(reconUdpResult.sent_bytes, 2);
    assert(typeof reconUdpResult.status === 'string' && reconUdpResult.status.length > 0);

    if (netFixture) {
      async function callReconFixture(args) {
        const resp = await asyncPluginExec(reconPayload, 'net.recon', args);
        assert.strictEqual(resp.status, 'ok', 'node recon transport ' + JSON.stringify(args));
        assert.strictEqual(resp.data.ok, '1', 'node recon ' + args.a + ' ' + resp.data.error_code + ':' + resp.data.error_message);
        assert.strictEqual(resp.data.b, 'node');
        return JSON.parse(resp.data.result);
      }
      const dnsBase = { s: netFixture.host, sp: String(netFixture.dns_port), t: '2000' };
      const recordChecks = [
        ['A', '10.20.30.40'], ['AAAA', '2001:db8::42'], ['CNAME', 'alias.recon.test'],
        ['NS', 'ns1.recon.test'], ['PTR', 'host.recon.test'], ['MX', 'mail.recon.test'],
        ['TXT', 'v=spf1 include:recon.test -all'], ['SOA', '2026122101'],
        ['SRV', '443 service.recon.test'], ['CAA', 'letsencrypt.org'], ['ANY', '10.20.30.40'],
      ];
      for (const rec of recordChecks) {
        const res = await callReconFixture(Object.assign({ a: 'dns_query', n: netFixture.dns_alpha_name, rt: rec[0] }, dnsBase));
        assert.strictEqual(res.action, 'dns_query');
        assert.strictEqual(res.status, 'ok', 'node dns ' + rec[0] + ' status ' + res.status);
        assert.strictEqual(res.rcode, 0);
        assert(res.answers.length >= 1, 'node dns ' + rec[0] + ' answers empty');
        assert(res.answers.some((ans) => ans.data.includes(rec[1])), 'node dns ' + rec[0] + ' data ' + JSON.stringify(res.answers));
        if (rec[0] === 'ANY') assert(res.answers.length >= 4 && res.answers.some((ans) => ans.type === 'TXT'));
      }
      const truncRes = await callReconFixture(Object.assign({ a: 'dns_query', n: netFixture.dns_truncated_name, rt: 'A' }, dnsBase));
      assert.strictEqual(truncRes.status, 'ok');
      assert.strictEqual(truncRes.truncated, false);
      assert(truncRes.answers.some((ans) => ans.data === '10.20.30.41'), 'node dns tcp fallback failed');
      const missingRes = await callReconFixture(Object.assign({ a: 'dns_query', n: netFixture.dns_missing_name, rt: 'A' }, dnsBase));
      assert.strictEqual(missingRes.status, 'nxdomain');
      assert.strictEqual(missingRes.rcode, 3);
      assert.strictEqual(missingRes.answers.length, 0);
      const failRes = await callReconFixture(Object.assign({ a: 'dns_query', n: netFixture.dns_fail_name, rt: 'A' }, dnsBase));
      assert.strictEqual(failRes.status, 'servfail');
      assert.strictEqual(failRes.rcode, 2);
      const bulkRes = await callReconFixture(Object.assign({
        a: 'dns_bulk', ns: JSON.stringify([netFixture.dns_alpha_name, netFixture.dns_beta_name, netFixture.dns_missing_name]), rt: 'A', c: '4',
      }, dnsBase));
      assert.strictEqual(bulkRes.total, 3);
      assert.strictEqual(bulkRes.resolved, 2);
      assert.strictEqual(bulkRes.failed, 1);
      const bulkByName = {};
      for (const item of bulkRes.results) bulkByName[item.name] = item;
      assert.strictEqual(bulkByName[netFixture.dns_alpha_name].status, 'ok');
      assert(bulkByName[netFixture.dns_alpha_name].answers.some((ans) => ans.data === netFixture.dns_alpha_ipv4));
      assert.strictEqual(bulkByName[netFixture.dns_beta_name].status, 'ok');
      assert(bulkByName[netFixture.dns_beta_name].answers.some((ans) => ans.data === netFixture.dns_beta_ipv4));
      assert.strictEqual(bulkByName[netFixture.dns_missing_name].status, 'nxdomain');
      const systemDns = await callReconFixture({ a: 'dns_query', n: 'localhost', rt: 'A', rm: 'system', t: '1000' });
      assert.strictEqual(systemDns.resolver_mode, 'system');
      assert.strictEqual(systemDns.method, 'system_resolver');
      assert.strictEqual(systemDns.server, '');
      assert.strictEqual(systemDns.server_port, 0);
      assert.strictEqual(systemDns.status, 'ok');
      assert(Array.isArray(systemDns.addresses) && systemDns.addresses.length > 0);
      assert.strictEqual(systemDns.address_count, systemDns.addresses.length);
      const systemBulk = await callReconFixture({ a: 'dns_bulk', ns: JSON.stringify(['localhost']), rt: 'A', rm: 'system', c: '1', t: '1000' });
      assert.strictEqual(systemBulk.resolver_mode, 'system');
      assert.strictEqual(systemBulk.method, 'system_resolver');
      assert.strictEqual(systemBulk.server, '');
      assert.strictEqual(systemBulk.server_port, 0);
      assert.strictEqual(systemBulk.total, 1);
      assert.strictEqual(systemBulk.resolved, 1);
      assert.strictEqual(systemBulk.results[0].address_count, systemBulk.results[0].addresses.length);
      const udpEcho = await callReconFixture({ a: 'udp_probe', h: netFixture.host, p: String(netFixture.udp_echo_port), ph: '68656c6c6f', t: '800', m: '4096' });
      assert.strictEqual(udpEcho.status, 'responded');
      assert.strictEqual(udpEcho.response_hex, '6563686f3a68656c6c6f');
      assert.strictEqual(udpEcho.response_text, 'echo:hello');
      const udpEmpty = await callReconFixture({ a: 'udp_probe', h: netFixture.host, p: String(netFixture.udp_echo_port), ph: '', t: '800', m: '4096' });
      assert.strictEqual(udpEmpty.status, 'responded');
      assert.strictEqual(udpEmpty.sent_bytes, 0);
      assert.strictEqual(udpEmpty.response_hex, '6563686f3a');
      const udpSilent = await callReconFixture({ a: 'udp_probe', h: netFixture.host, p: String(netFixture.udp_silent_port), ph: '68656c6c6f', t: '200', m: '4096' });
      assert.strictEqual(udpSilent.status, 'no_response');
      assert.strictEqual(udpSilent.error_code, 'timeout');
      const udpSent = await callReconFixture({ a: 'udp_probe', h: netFixture.host, p: String(netFixture.udp_echo_port), ph: '68656c6c6f', er: '0', t: '800', m: '4096' });
      assert.strictEqual(udpSent.status, 'sent');
      assert.strictEqual(udpSent.expect_response, false);
      assert.strictEqual(udpSent.response_received, false);
      assert.strictEqual(udpSent.response_bytes, 0);
      const tcp = await callReconFixture({ a: 'tcp_probe', h: netFixture.host, p: String(netFixture.http_banner_port), t: '2000', m: '4096' });
      assert.strictEqual(tcp.status, 'connected');
      assert.strictEqual(tcp.reachable, true);
      assert.strictEqual(tcp.connected, true);
      assert.strictEqual(tcp.read_response, true);
      assert(tcp.response_text.includes('HTTP/1.1 200 OK'), 'node tcp probe response ' + tcp.response_text);
      const icmp = await callReconFixture({ a: 'icmp_probe', h: '127.0.0.1', t: '1000' });
      assert.strictEqual(icmp.action, 'icmp_probe');
      assert.strictEqual(icmp.host, '127.0.0.1');
      assert.strictEqual(typeof icmp.reachable, 'boolean');
      assert.strictEqual(typeof icmp.status, 'string');
      assert(icmp.status.length > 0);
      assert.strictEqual(typeof icmp.method, 'string');
      assert(icmp.method.length > 0);
      assert.strictEqual(icmp.output_truncated, false);
      const smb = await callReconFixture({ a: 'smb_probe', h: netFixture.host, p: String(netFixture.smb_port), t: '2000' });
      assert.strictEqual(smb.status, 'ok');
      assert.strictEqual(smb.dialect, netFixture.smb2_dialect);
      assert.strictEqual(smb.dialect_id, 0x0302);
      assert.strictEqual(smb.signing_enabled, true);
      assert.strictEqual(smb.signing_required, false);
      assert.strictEqual(smb.server_guid, netFixture.smb2_server_guid.toUpperCase());
      assert.strictEqual(smb.security_blob_hex, Buffer.from(netFixture.smb2_security).toString('hex'));
      const smb1 = await callReconFixture({ a: 'smb_probe', h: netFixture.host, p: String(netFixture.smb1_port), t: '2000' });
      assert.strictEqual(smb1.status, 'ok');
      assert.strictEqual(smb1.smb_version, 'SMB1');
      assert.strictEqual(smb1.dialect, 'NT LM 0.12');
      const nb = await callReconFixture({ a: 'netbios_probe', h: netFixture.host, p: String(netFixture.netbios_port), t: '1500' });
      assert.strictEqual(nb.status, 'ok');
      assert.strictEqual(nb.netbios_name, netFixture.netbios_name);
      assert.strictEqual(nb.workgroup, netFixture.netbios_workgroup);
      assert.strictEqual(nb.mac_address, netFixture.netbios_mac);
      assert.strictEqual(nb.name_count, 2);
      assert(nb.names.some((n) => n.name === netFixture.netbios_workgroup && n.group === true && n.flags === 0x8400), 'node netbios group flags mismatch ' + JSON.stringify(nb.names));
      const oxid = await callReconFixture({ a: 'oxid_probe', h: netFixture.host, p: String(netFixture.oxid_port), t: '2000' });
      assert.strictEqual(oxid.status, 'ok');
      assert.strictEqual(oxid.binding_ack_result, 0);
      assert.strictEqual(oxid.server_alive, true);
      assert.strictEqual(oxid.endpoint, netFixture.oxid_endpoint);
      const ms17v = await callReconFixture({ a: 'ms17_probe', h: netFixture.host, p: String(netFixture.ms17_vuln_port), t: '4000' });
      assert.strictEqual(ms17v.status, 'vulnerable');
      assert.strictEqual(ms17v.vulnerable, true);
      assert.strictEqual(ms17v.access_denied, false);
      assert.strictEqual(ms17v.smb1_negotiated, true);
      assert.strictEqual(ms17v.session_setup, true);
      assert.strictEqual(ms17v.tree_connect, true);
      assert.strictEqual(ms17v.pipe_probe_sent, true);
      const ms17p = await callReconFixture({ a: 'ms17_probe', h: netFixture.host, p: String(netFixture.ms17_patched_port), t: '4000' });
      assert.strictEqual(ms17p.status, 'patched');
      assert.strictEqual(ms17p.vulnerable, false);
      assert.strictEqual(ms17p.access_denied, true);
    }
    assert.strictEqual(request({ op: 'plugin_unload', plugin_id: 'net.recon' }).unloaded, 1);

    const echoSrv = http.createServer((req, res) => {
      const chunks = [];
      req.on('data', (c) => chunks.push(c));
      req.on('end', () => {
        const body = Buffer.concat(chunks).toString('utf8');
        res.setHeader('Content-Type', 'application/json');
        res.setHeader('Set-Cookie', ['a=1', 'b=2']);
        res.setHeader('X-Echo-Method', req.method);
        res.end(JSON.stringify({ method: req.method, url: req.url, body }));
      });
    });
    await new Promise((resolve) => echoSrv.listen(0, '127.0.0.1', resolve));
    const echoPort = echoSrv.address().port;
    try {
      const hrPayload = fs.readFileSync(path.join(__dirname, '..', '..', '..', 'runtimes', 'plugins', 'http_repeater', 'node', 'http_repeater.js'));
      const hrNow = Math.floor(Date.now() / 1000);
      const hrNonce = Buffer.alloc(12);
      hrNonce.writeUInt32BE(hrNow, 0);
      hrNonce.writeBigUInt64BE(BigInt(nonceCounter++), 4);
      const hrWire = packFrame(keys, endpointID, 0, 0, 1, hrNonce, crypto.randomBytes(12), encodeNTLV({
        op: 'plugin_exec', plugin_id: 'net.http_repeater', plugin_ver: '1.0.0', payload: hrPayload, cache: true,
        args: { m: 'PATCH', u: `http://127.0.0.1:${echoPort}/api/test?k=1`, h: 'Content-Type: application/json\r\nX-Node: 16\r\n', b: Buffer.from('{"hello":"node16"}'), t: 5000 },
      }));
      const hrRespWire = await connector.handleInboundFrameAsync(hrWire, hrNow);
      const hrResp = decodeNTLV(unpackFrame(keys, hrRespWire, true, hrNow).plain, true);
      assert.strictEqual(hrResp.status, 'ok');
      assert.strictEqual(hrResp.data.ok, '1');
      assert.strictEqual(hrResp.data.sc, '200');
      assert(hrResp.data.rh.includes('Set-Cookie: a=1') && hrResp.data.rh.includes('Set-Cookie: b=2'), 'duplicate Set-Cookie missing');
      assert(hrResp.data.rb.toString('utf8').includes('hello') && hrResp.data.rb.toString('utf8').includes('PATCH'), 'http_repeater body mismatch');
      assert.strictEqual(request({ op: 'plugin_unload', plugin_id: '*' }).unloaded, 1);
    } finally {
      await new Promise((resolve) => echoSrv.close(resolve));
    }

    const nodeMajor = parseInt(process.versions.node.split('.')[0], 10);
    if (nodeMajor >= 20 && process.platform !== 'win32') {
      const osTag = process.platform === 'linux' ? 'linux' : 'unix';
      const fs20 = fs.readFileSync(path.join(__dirname, '..', '..', '..', 'runtimes', 'plugins', 'fs_manager', 'node', 'fs_manager_node20_unix.js'));
      const fs20Res = request({ op: 'plugin_exec', plugin_id: 'fs.manager', plugin_ver: '1.1.0', payload: fs20, cache: true, args: { action: 'read', path: file, offset: 0, limit: 1024 } });
      assert.strictEqual(fs20Res.status, 'ok');
      assert.strictEqual(fs20Res.data.content.toString(), 'first\nsecond\n');
      const fs20CopyDst = path.join(temp, 'node20_copy.txt');
      const fs20CopyRes = request({ op: 'plugin_exec', plugin_id: 'fs.manager', plugin_ver: '1.1.0', args: { action: 'copy', path: file, new_path: fs20CopyDst, overwrite: '0', allowed_roots: temp } });
      assert.strictEqual(fs20CopyRes.data.ok, '1');
      assert.strictEqual(fs.readFileSync(fs20CopyDst, 'utf8'), 'first\nsecond\n');
      verifyFsTransferV14('1.1.0', 'node20');

      const cmd20 = fs.readFileSync(path.join(__dirname, '..', '..', '..', 'runtimes', 'plugins', 'cmd_exec', 'node', 'cmd_exec_node20_unix.js'));
      const cmd20Now = Math.floor(Date.now() / 1000);
      const cmd20Nonce = Buffer.alloc(12); cmd20Nonce.writeUInt32BE(cmd20Now, 0); cmd20Nonce.writeBigUInt64BE(BigInt(nonceCounter++), 4);
      const cmd20Wire = packFrame(keys, endpointID, 0, 0, 1, cmd20Nonce, crypto.randomBytes(12), encodeNTLV({
        op: 'plugin_exec', plugin_id: 'cmd.exec', plugin_ver: '1.0.0', payload: cmd20, cache: true,
        args: { cmd: 'printf node20-ok', cwd: temp, timeout_ms: 3000 },
      }));
      const cmd20RespWire = await connector.handleInboundFrameAsync(cmd20Wire, cmd20Now);
      const cmd20Resp = decodeNTLV(unpackFrame(keys, cmd20RespWire, true, cmd20Now).plain, true);
      assert.strictEqual(cmd20Resp.status, 'ok');
      assert.strictEqual(cmd20Resp.data.stdout.toString(), 'node20-ok');

      const pn20 = fs.readFileSync(path.join(__dirname, '..', '..', '..', 'runtimes', 'plugins', 'proc_net', 'node', `proc_net_node20_${osTag}.js`));
      const pn20Res = request({ op: 'plugin_exec', plugin_id: 'sys.proc_net', plugin_ver: '1.0.0', payload: pn20, cache: false, args: { m: 'proc' } });
      assert.strictEqual(pn20Res.status, 'ok');
      assert.strictEqual(pn20Res.data.ok.toString(), '1');
      request({ op: 'plugin_unload', plugin_id: '*' });
    }

    const dbPayload = fs.readFileSync(path.join(__dirname, '..', '..', '..', 'runtimes', 'plugins', 'db_manager', 'node', 'db_manager.js'));
    async function callDb(dbArgs, withPayload) {
      const dbNow = Math.floor(Date.now() / 1000);
      const n = Buffer.alloc(12);
      n.writeUInt32BE(dbNow, 0);
      n.writeBigUInt64BE(BigInt(nonceCounter++), 4);
      const req = { op: 'plugin_exec', plugin_id: 'db.manager', plugin_ver: '1.0.0', cache: true, args: dbArgs };
      if (withPayload) req.payload = dbPayload;
      const w = packFrame(keys, endpointID, 0, 0, 1, n, crypto.randomBytes(12), encodeNTLV(req));
      const rw = await connector.handleInboundFrameAsync(w, dbNow);
      assert(rw, 'db.manager async response missing');
      const parsed = decodeNTLV(unpackFrame(keys, rw, true, dbNow).plain, true);
      assert.strictEqual(parsed.status, 'ok');
      return parsed.data;
    }
    function decodeDbJson(data) {
      let raw = Buffer.isBuffer(data.rj) ? data.rj : Buffer.from(String(data.rj || ''), 'utf8');
      if (data.z === 'g') raw = zlib.gunzipSync(raw);
      if (data.sz) assert.strictEqual(raw.length, parseInt(String(data.sz), 10), 'db.manager sz mismatch');
      return JSON.parse(raw.toString('utf8'));
    }

    const dbHello = await callDb({ a: 'hello' }, true);
    assert.strictEqual(dbHello.ok, '1');
    const helloObj = decodeDbJson(dbHello);
    assert.strictEqual(helloObj.kind, 'hello');
    assert.strictEqual(helloObj.runtime.language, 'nodejs');

    const dbDrivers = await callDb({ a: 'drivers' }, false);
    assert.strictEqual(dbDrivers.ok, '1');
    assert.strictEqual(dbDrivers.z, 'g', 'db.manager drivers should use gzip compression');
    const driversObj = decodeDbJson(dbDrivers);
    assert.strictEqual(driversObj.kind, 'drivers');

    const dbEmptyAction = await callDb({ a: '' }, false);
    assert.strictEqual(dbEmptyAction.ok, '0');
    assert.strictEqual(dbEmptyAction.error_code, 'invalid_argument');

    const dbBadAction = await callDb({ a: 'unknown_action' }, false);
    assert.strictEqual(dbBadAction.ok, '0');
    assert.strictEqual(dbBadAction.error_code, 'engine_unsupported');

    const sqlitePath = path.join(temp, 'interop.sqlite');
    const dbMissingCli = await callDb({
      a: 'test',
      c: { engine: 'sqlite', database: sqlitePath, props: { cli_path: '/nonexistent/noone-sqlite3' } },
    }, false);
    assert.strictEqual(dbMissingCli.ok, '0');
    assert.strictEqual(dbMissingCli.error_code, 'cli_missing');

    const sqliteCheck = childProcess.spawnSync('sqlite3', ['--version'], { encoding: 'utf8' });
    if (!sqliteCheck.error && sqliteCheck.status === 0) {
      const sqliteSpec = { engine: 'sqlite', database: sqlitePath };
      const initRes = await callDb({
        a: 'exec',
        c: sqliteSpec,
        atomic: true,
        st: [
          'CREATE TABLE items (id INTEGER PRIMARY KEY, label TEXT, big_val INTEGER, bin_val BLOB, note TEXT)',
          "INSERT INTO items (id, label, big_val, bin_val, note) VALUES (1, NULL, 9007199254740993, X'000102FEFF', '中文🚀')",
        ],
      }, false);
      assert.strictEqual(initRes.ok, '1', initRes.error_message);

      const paramInsert = await callDb({
        a: 'exec',
        c: sqliteSpec,
        q: 'INSERT INTO items (id, label, big_val, bin_val, note) VALUES (?, ?, ?, ?, ?)',
        p: [
          { k: 'int', v: '2' },
          { k: 'string', v: 'NULL' },
          { k: 'int', v: '9007199254740993' },
          { k: 'binary', v: Buffer.from([0x00, 0x01, 0x02, 0xfe, 0xff]).toString('base64') },
          { k: 'string', v: 'padding-' + 'x'.repeat(600) + '-中文🚀' },
        ],
      }, false);
      assert.strictEqual(paramInsert.ok, '1', paramInsert.error_message);

      const qRes = await callDb({
        a: 'query',
        c: sqliteSpec,
        q: 'SELECT id, label, big_val, bin_val, note FROM items ORDER BY id',
      }, false);
      assert.strictEqual(qRes.ok, '1', qRes.error_message);
      assert.strictEqual(qRes.z, 'g', 'large SQLite query response should be gzip compressed');
      const qObj = decodeDbJson(qRes);
      assert.strictEqual(qObj.kind, 'rows');
      assert.strictEqual(qObj.rows.length, 2);
      assert.strictEqual(qObj.rows[0][1], null, 'SQL NULL must decode to null');
      assert.strictEqual(qObj.rows[1][1], 'NULL', 'literal string NULL must stay string "NULL"');
      assert.strictEqual(String(qObj.rows[0][2]), '9007199254740993', 'BigInt precision lost');
      assert(qObj.rows[0][3] && typeof qObj.rows[0][3].$bin === 'string', 'binary cell $bin missing');
      assert.deepStrictEqual(Buffer.from(qObj.rows[0][3].$bin, 'base64'), Buffer.from([0x00, 0x01, 0x02, 0xfe, 0xff]));
      assert(qObj.rows[1][3] && typeof qObj.rows[1][3].$bin === 'string', 'param binary cell $bin missing');
      assert.deepStrictEqual(Buffer.from(qObj.rows[1][3].$bin, 'base64'), Buffer.from([0x00, 0x01, 0x02, 0xfe, 0xff]));
      assert.strictEqual(qObj.rows[0][4], '中文🚀');

      const rollbackRes = await callDb({
        a: 'exec',
        c: sqliteSpec,
        q: 'UPDATE items SET note = ?',
        p: [{ k: 'string', v: 'should-rollback' }],
        min_aff: 1,
        max_aff: 1,
      }, false);
      assert.strictEqual(rollbackRes.ok, '0', 'min_aff/max_aff violation must fail');

      const verifyRes = await callDb({
        a: 'query',
        c: sqliteSpec,
        q: 'SELECT note FROM items WHERE id = 1',
      }, false);
      assert.strictEqual(verifyRes.ok, '1');
      assert.strictEqual(decodeDbJson(verifyRes).rows[0][0], '中文🚀', 'out-of-bounds update was not rolled back');
    }

    const dbClose = await callDb({ a: 'close' }, false);
    assert.strictEqual(dbClose.ok, '1');
    assert.strictEqual(request({ op: 'plugin_unload', plugin_id: 'db.manager' }).unloaded, 1);

    const dbInspPayload = fs.readFileSync(path.join(__dirname, '..', '..', '..', 'runtimes', 'plugins', 'db_inspector', 'node', 'db_inspector.js'));
    fs.writeFileSync(path.join(temp, '.env'), 'DATABASE_URL=postgres://interop_user:interopPlainPass!@127.0.0.1:5432/interop_db\n');
    const inspNow = Math.floor(Date.now() / 1000);
    const inspNonce = Buffer.alloc(12);
    inspNonce.writeUInt32BE(inspNow, 0);
    inspNonce.writeBigUInt64BE(BigInt(nonceCounter++), 4);
    const inspWire = packFrame(keys, endpointID, 0, 0, 1, inspNonce, crypto.randomBytes(12), encodeNTLV({
      op: 'plugin_exec',
      plugin_id: 'db.inspector',
      plugin_ver: '1.0.0',
      cache: true,
      payload: dbInspPayload,
      args: { a: 'inspect', roots: [temp] },
    }));
    const inspRw = await connector.handleInboundFrameAsync(inspWire, inspNow);
    assert(inspRw, 'db.inspector async response missing');
    const inspParsed = decodeNTLV(unpackFrame(keys, inspRw, true, inspNow).plain, true);
    assert.strictEqual(inspParsed.status, 'ok');
    const inspData = inspParsed.data;
    assert(String(inspData.ok) === '1' || inspData.ok === true, 'node db.inspector ok mismatch');
    let inspJsonRaw;
    if (inspData.rj !== undefined && inspData.rj !== null) {
      let raw = Buffer.isBuffer(inspData.rj) ? inspData.rj : Buffer.from(String(inspData.rj), 'utf8');
      if (inspData.z === 'g') raw = zlib.gunzipSync(raw);
      inspJsonRaw = raw.toString('utf8');
    } else {
      const dStr = Buffer.isBuffer(inspData.d) ? inspData.d.toString('utf8') : String(inspData.d || '');
      inspJsonRaw = dStr.startsWith('gz64:') ? zlib.gunzipSync(Buffer.from(dStr.slice(5).trim(), 'base64')).toString('utf8') : dStr;
    }
    const inspObj = JSON.parse(inspJsonRaw);
    assert.strictEqual(inspObj.kind, 'site_db_inspection');
    assert.strictEqual(inspObj.runtime.language, 'nodejs');
    assert(inspJsonRaw.includes('interopPlainPass!'), 'node db.inspector omitted plaintext credential');
    assert.strictEqual(request({ op: 'plugin_unload', plugin_id: 'db.inspector' }).unloaded, 1);

    const archivePayload = fs.readFileSync(path.join(__dirname, '..', '..', '..', 'runtimes', 'plugins', 'archive_pack', 'node', 'archive_pack.js'));
    const packDir = path.join(temp, 'pack_src');
    fs.mkdirSync(path.join(packDir, 'nested'), { recursive: true });
    fs.writeFileSync(path.join(packDir, 'nested', 'hello.txt'), 'node-archive-pack-body', 'utf8');
    const zipOut = path.join(temp, 'interop_bundle.zip');
    const packRes = request({
      op: 'plugin_exec',
      plugin_id: 'archive.pack',
      plugin_ver: '1.0.0',
      payload: archivePayload,
      cache: true,
      args: {
        action: 'compress',
        paths: packDir,
        output: zipOut,
        format: 'zip',
        level: '6',
        overwrite: '0',
        include_root: '1',
        allowed_roots: temp,
      },
    });
    assert.strictEqual(packRes.status, 'ok');
    assert.strictEqual(packRes.data.ok, '1');
    assert.strictEqual(packRes.data.files, '1');
    const zipBytes = fs.readFileSync(zipOut);
    assert(zipBytes.length > 22 && zipBytes[0] === 0x50 && zipBytes[1] === 0x4b && zipBytes[2] === 0x03 && zipBytes[3] === 0x04, 'node archive.pack output is not PKZIP');
    assert(zipBytes.includes(Buffer.from('pack_src/nested/hello.txt')), 'node archive.pack missing entry name');
    assert.strictEqual(packRes.data.sha256, crypto.createHash('sha256').update(zipBytes).digest('hex'), 'node archive.pack sha256 mismatch');
    const packExistsRes = request({
      op: 'plugin_exec',
      plugin_id: 'archive.pack',
      plugin_ver: '1.0.0',
      args: {
        action: 'compress',
        paths: packDir,
        output: zipOut,
        overwrite: '0',
        allowed_roots: temp,
      },
    });
    assert.strictEqual(packExistsRes.status, 'ok');
    assert.strictEqual(packExistsRes.data.ok, '0');
    assert.strictEqual(packExistsRes.data.error_code, 'output_exists');

    const listZipRes = request({
      op: 'plugin_exec',
      plugin_id: 'archive.pack',
      plugin_ver: '1.0.0',
      args: { action: 'list', archive: zipOut, allowed_roots: temp },
    });
    assert.strictEqual(listZipRes.data.ok, '1');
    assert.strictEqual(listZipRes.data.safe, '1');
    assert.strictEqual(listZipRes.data.files, '1');
    const extractDir = path.join(temp, 'extract_out');
    const extractRes = request({
      op: 'plugin_exec',
      plugin_id: 'archive.pack',
      plugin_ver: '1.0.0',
      args: { action: 'extract', archive: zipOut, output: extractDir, overwrite: '0', allowed_roots: temp },
    });
    assert.strictEqual(extractRes.data.ok, '1');
    assert.strictEqual(extractRes.data.files, '1');
    assert.strictEqual(fs.readFileSync(path.join(extractDir, 'pack_src', 'nested', 'hello.txt'), 'utf8'), 'node-archive-pack-body');
    const extractDup = request({
      op: 'plugin_exec',
      plugin_id: 'archive.pack',
      plugin_ver: '1.0.0',
      args: { action: 'extract', archive: zipOut, output: extractDir, overwrite: '0', allowed_roots: temp },
    });
    assert.strictEqual(extractDup.data.ok, '0');
    assert.strictEqual(extractDup.data.error_code, 'already_exists');
    const extractOver = request({
      op: 'plugin_exec',
      plugin_id: 'archive.pack',
      plugin_ver: '1.0.0',
      args: { action: 'extract', archive: zipOut, output: extractDir, overwrite: '1', allowed_roots: temp },
    });
    assert.strictEqual(extractOver.data.ok, '1');

    const deniedList = request({
      op: 'plugin_exec',
      plugin_id: 'archive.pack',
      plugin_ver: '1.0.0',
      args: { action: 'list', archive: path.join(outsideRoot, 'denied.zip'), allowed_roots: temp },
    });
    assert.strictEqual(deniedList.data.ok, '0');
    assert.strictEqual(deniedList.data.error_code, 'permission_denied');
    const deniedExtract = request({
      op: 'plugin_exec',
      plugin_id: 'archive.pack',
      plugin_ver: '1.0.0',
      args: { action: 'extract', archive: zipOut, output: path.join(outsideRoot, 'out'), allowed_roots: temp },
    });
    assert.strictEqual(deniedExtract.data.ok, '0');
    assert.strictEqual(deniedExtract.data.error_code, 'permission_denied');

    function computeCrc32Node(buf) {
      let crc = 0xffffffff;
      for (let i = 0; i < buf.length; i++) {
        crc ^= buf[i];
        for (let b = 0; b < 8; b++) crc = (crc & 1) ? ((crc >>> 1) ^ 0xedb88320) : (crc >>> 1);
      }
      return (crc ^ 0xffffffff) >>> 0;
    }
    function buildRawZipNode(entries) {
      const bodyParts = [];
      const cdParts = [];
      let offset = 0;
      for (const [nameStr, contentStr, mode] of entries) {
        const name = Buffer.from(nameStr, 'utf8');
        const data = Buffer.from(contentStr, 'utf8');
        const crc = computeCrc32Node(data);
        const lfh = Buffer.alloc(30);
        lfh.writeUInt32LE(0x04034b50, 0);
        lfh.writeUInt16LE(20, 4);
        lfh.writeUInt16LE(0x0800, 6);
        lfh.writeUInt16LE(0, 8);
        lfh.writeUInt16LE(0, 10);
        lfh.writeUInt16LE(0x0021, 12);
        lfh.writeUInt32LE(crc, 14);
        lfh.writeUInt32LE(data.length, 18);
        lfh.writeUInt32LE(data.length, 22);
        lfh.writeUInt16LE(name.length, 26);
        lfh.writeUInt16LE(0, 28);
        bodyParts.push(lfh, name, data);

        const cd = Buffer.alloc(46);
        cd.writeUInt32LE(0x02014b50, 0);
        cd.writeUInt16LE((3 << 8) | 20, 4);
        cd.writeUInt16LE(20, 6);
        cd.writeUInt16LE(0x0800, 8);
        cd.writeUInt16LE(0, 10);
        cd.writeUInt16LE(0, 12);
        cd.writeUInt16LE(0x0021, 14);
        cd.writeUInt32LE(crc, 16);
        cd.writeUInt32LE(data.length, 20);
        cd.writeUInt32LE(data.length, 24);
        cd.writeUInt16LE(name.length, 28);
        cd.writeUInt16LE(0, 30);
        cd.writeUInt16LE(0, 32);
        cd.writeUInt16LE(0, 34);
        cd.writeUInt16LE(0, 36);
        cd.writeUInt32LE((mode << 16) >>> 0, 38);
        cd.writeUInt32LE(offset, 42);
        cdParts.push(cd, name);
        offset += lfh.length + name.length + data.length;
      }
      const cdBuf = Buffer.concat(cdParts);
      const eocd = Buffer.alloc(22);
      eocd.writeUInt32LE(0x06054b50, 0);
      eocd.writeUInt16LE(0, 4);
      eocd.writeUInt16LE(0, 6);
      eocd.writeUInt16LE(entries.length, 8);
      eocd.writeUInt16LE(entries.length, 10);
      eocd.writeUInt32LE(cdBuf.length, 12);
      eocd.writeUInt32LE(offset, 16);
      eocd.writeUInt16LE(0, 20);
      return Buffer.concat([...bodyParts, cdBuf, eocd]);
    }
    const malCases = [
      ['abs', [['/etc/pwn.txt', 'x', 0o100644]]],
      ['trav', [['../escape.txt', 'x', 0o100644]]],
      ['sym', [['evil_link', '../../etc/passwd', 0o120777]]],
      ['ctrl', [['bad\x07name.txt', 'x', 0o100644]]],
      ['case', [['ReadMe.txt', 'a', 0o100644], ['readme.txt', 'b', 0o100644]]],
    ];
    for (const [tag, entries] of malCases) {
      const malZip = path.join(temp, `mal_${tag}.zip`);
      const malOut = path.join(temp, `mal_out_${tag}`);
      fs.writeFileSync(malZip, buildRawZipNode(entries));
      const ml = request({ op: 'plugin_exec', plugin_id: 'archive.pack', plugin_ver: '1.0.0', args: { action: 'list', archive: malZip, allowed_roots: temp } });
      assert.strictEqual(ml.data.ok, '1', `mal list ${tag}`);
      assert.strictEqual(ml.data.safe, '0', `mal list safe=0 ${tag}`);
      const me = request({ op: 'plugin_exec', plugin_id: 'archive.pack', plugin_ver: '1.0.0', args: { action: 'extract', archive: malZip, output: malOut, overwrite: '1', allowed_roots: temp } });
      assert.strictEqual(me.data.ok, '0', `mal extract ok=0 ${tag}`);
      assert.strictEqual(me.data.error_code, 'unsafe_archive_entry', `mal extract code ${tag}`);
      assert(!fs.existsSync(malOut) || fs.readdirSync(malOut).length === 0, `mal extract wrote files ${tag}`);
    }

    // ZipCrypto round-trip (UTF-8 password), password_required / invalid_password, encrypted symlink list, and Bit-3 Data Descriptor
    const encPw = 'p@ss-密码-node';
    const encZip = path.join(temp, 'enc_node.zip');
    const encPack = request({ op: 'plugin_exec', plugin_id: 'archive.pack', plugin_ver: '1.0.0', args: { action: 'compress', paths: packDir, output: encZip, level: '6', overwrite: '1', password: encPw, allowed_roots: temp } });
    assert.strictEqual(encPack.data.ok, '1', 'node encrypted compress');
    assert.strictEqual(encPack.data.encrypted, '1', 'node encrypted flag');
    const encList = request({ op: 'plugin_exec', plugin_id: 'archive.pack', plugin_ver: '1.0.0', args: { action: 'list', archive: encZip, allowed_roots: temp } });
    assert.strictEqual(encList.data.ok, '1', 'node encrypted list');
    assert(encList.data.entries_json.includes('"encrypted":true'), 'node encrypted list missing encrypted flag');
    const encOut = path.join(temp, 'enc_out_node');
    const encNoPw = request({ op: 'plugin_exec', plugin_id: 'archive.pack', plugin_ver: '1.0.0', args: { action: 'extract', archive: encZip, output: encOut, overwrite: '1', allowed_roots: temp } });
    assert.strictEqual(encNoPw.data.ok, '0');
    assert.strictEqual(encNoPw.data.error_code, 'password_required');
    const encBadPw = request({ op: 'plugin_exec', plugin_id: 'archive.pack', plugin_ver: '1.0.0', args: { action: 'extract', archive: encZip, output: encOut, overwrite: '1', password: 'wrong-pw', allowed_roots: temp } });
    assert.strictEqual(encBadPw.data.ok, '0');
    assert.strictEqual(encBadPw.data.error_code, 'invalid_password');
    const encOk = request({ op: 'plugin_exec', plugin_id: 'archive.pack', plugin_ver: '1.0.0', args: { action: 'extract', archive: encZip, output: encOut, overwrite: '1', password: encPw, allowed_roots: temp } });
    assert.strictEqual(encOk.data.ok, '1', 'node encrypted extract');
    assert.strictEqual(fs.readFileSync(path.join(encOut, 'pack_src', 'nested', 'hello.txt'), 'utf8'), 'node-archive-pack-body');

    function buildEncryptedRawZipNode(entryName, payloadStr, mode, password, dataDescriptor) {
      const name = Buffer.from(entryName, 'utf8');
      const plain = Buffer.from(payloadStr, 'utf8');
      const pw = Buffer.from(password, 'utf8');
      const tbl = new Uint32Array(256);
      for (let i = 0; i < 256; i++) {
        let c = i;
        for (let k = 0; k < 8; k++) c = (c & 1) ? (0xedb88320 ^ (c >>> 1)) : (c >>> 1);
        tbl[i] = c >>> 0;
      }
      let crc = 0xffffffff;
      for (let i = 0; i < plain.length; i++) crc = tbl[(crc ^ plain[i]) & 0xff] ^ (crc >>> 8);
      crc = (crc ^ 0xffffffff) >>> 0;
      const crcHigh = (crc >>> 24) & 0xff;
      const dosTime = (((crcHigh ^ 0x55) & 0xff) << 8) | 0x21;
      const checkByte = dataDescriptor ? ((dosTime >>> 8) & 0xff) : crcHigh;
      const flags = dataDescriptor ? 0x0809 : 0x0801;
      let k0 = 0x12345678, k1 = 0x23456789, k2 = 0x34567890;
      const upd = (b) => {
        k0 = (tbl[(k0 ^ b) & 0xff] ^ (k0 >>> 8)) >>> 0;
        k1 = (Math.imul((k1 + (k0 & 0xff)) >>> 0, 134775813) + 1) >>> 0;
        k2 = (tbl[(k2 ^ ((k1 >>> 24) & 0xff)) & 0xff] ^ (k2 >>> 8)) >>> 0;
      };
      for (let i = 0; i < pw.length; i++) upd(pw[i]);
      const enc = Buffer.alloc(12 + plain.length);
      for (let i = 0; i < enc.length; i++) {
        const p = i < 11 ? ((i * 19 + 7) & 0xff) : (i === 11 ? checkByte : plain[i - 12]);
        const tmp = (k2 | 2) & 0xffff;
        const kb = (Math.imul(tmp, tmp ^ 1) >>> 8) & 0xff;
        enc[i] = p ^ kb;
        upd(p);
      }
      const lfh = Buffer.alloc(30);
      lfh.writeUInt32LE(0x04034b50, 0); lfh.writeUInt16LE(20, 4); lfh.writeUInt16LE(flags, 6);
      lfh.writeUInt16LE(0, 8); lfh.writeUInt16LE(dosTime, 10); lfh.writeUInt16LE(0x0021, 12);
      lfh.writeUInt32LE(dataDescriptor ? 0 : crc, 14);
      lfh.writeUInt32LE(dataDescriptor ? 0 : enc.length, 18);
      lfh.writeUInt32LE(dataDescriptor ? 0 : plain.length, 22);
      lfh.writeUInt16LE(name.length, 26); lfh.writeUInt16LE(0, 28);
      const dd = dataDescriptor ? Buffer.alloc(16) : Buffer.alloc(0);
      if (dataDescriptor) {
        dd.writeUInt32LE(0x08074b50, 0); dd.writeUInt32LE(crc, 4);
        dd.writeUInt32LE(enc.length, 8); dd.writeUInt32LE(plain.length, 12);
      }
      const body = Buffer.concat([lfh, name, enc, dd]);
      const cd = Buffer.alloc(46);
      cd.writeUInt32LE(0x02014b50, 0); cd.writeUInt16LE((3 << 8) | 20, 4); cd.writeUInt16LE(20, 6);
      cd.writeUInt16LE(flags, 8); cd.writeUInt16LE(0, 10); cd.writeUInt16LE(dosTime, 12); cd.writeUInt16LE(0x0021, 14);
      cd.writeUInt32LE(crc, 16); cd.writeUInt32LE(enc.length, 20); cd.writeUInt32LE(plain.length, 24);
      cd.writeUInt16LE(name.length, 28); cd.writeUInt32LE((mode << 16) >>> 0, 38); cd.writeUInt32LE(0, 42);
      const cdBuf = Buffer.concat([cd, name]);
      const eocd = Buffer.alloc(22);
      eocd.writeUInt32LE(0x06054b50, 0); eocd.writeUInt16LE(1, 8); eocd.writeUInt16LE(1, 10);
      eocd.writeUInt32LE(cdBuf.length, 12); eocd.writeUInt32LE(body.length, 16);
      return Buffer.concat([body, cdBuf, eocd]);
    }
    const encSymZip = path.join(temp, 'enc_sym_node.zip');
    fs.writeFileSync(encSymZip, buildEncryptedRawZipNode('enc_link', 'target.txt', 0o120777, 'sym-pw', false));
    const esList = request({ op: 'plugin_exec', plugin_id: 'archive.pack', plugin_ver: '1.0.0', args: { action: 'list', archive: encSymZip, allowed_roots: temp } });
    assert.strictEqual(esList.data.ok, '1', 'node encrypted symlink list');
    assert.strictEqual(esList.data.safe, '0', 'node encrypted symlink safe=0');
    assert(esList.data.entries_json.includes('encrypted_symlink'), 'node encrypted symlink unsafe_reason');

    const bit3Zip = path.join(temp, 'enc_bit3_node.zip');
    const bit3Out = path.join(temp, 'enc_bit3_out_node');
    fs.writeFileSync(bit3Zip, buildEncryptedRawZipNode('bit3.txt', 'bit3-data-descriptor-payload', 0o100644, encPw, true));
    const b3Ext = request({ op: 'plugin_exec', plugin_id: 'archive.pack', plugin_ver: '1.0.0', args: { action: 'extract', archive: bit3Zip, output: bit3Out, overwrite: '1', password: encPw, allowed_roots: temp } });
    assert.strictEqual(b3Ext.data.ok, '1', 'node bit3 extract');
    assert.strictEqual(fs.readFileSync(path.join(bit3Out, 'bit3.txt'), 'utf8'), 'bit3-data-descriptor-payload');
    assert.strictEqual(request({ op: 'plugin_unload', plugin_id: 'archive.pack' }).unloaded, 1);
  } finally {
    await new Promise((resolve) => openSrv.close(resolve));
    fs.rmSync(temp, { recursive: true, force: true });
    fs.rmSync(outsideRoot, { recursive: true, force: true });
    fs.rmSync(siblingRoot, { recursive: true, force: true });
  }
  console.log(JSON.stringify({ runtime: process.version, protocol: 5, handshake: true, declarative_api: true, plugin_lifecycle: true, port_scan: true, recon: true, multidimensional_args: true, mux_sequence_guard: true }));
})().catch((err) => { console.error(err); process.exit(1); });
