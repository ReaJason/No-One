'use strict';

const assert = require('assert');
const fs = require('fs');
const os = require('os');
const path = require('path');
const crypto = require('crypto');
const net = require('net');
const { NoOneConnector, encodeNTLV, decodeNTLV, packFrame, deriveKeys } = require(path.join(__dirname, '..', '..', '..', 'connectors', 'node', 'NoOneConnector.js'));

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
  const nonce = Buffer.alloc(12);
  nonce.writeUInt32BE(Math.floor(Date.now() / 1000), 0);
  nonce.writeBigUInt64BE(BigInt(nonceCounter++), 4);
  const wire = packFrame(keys, endpointID, mode || 0, 0, nonce, crypto.randomBytes(16), 0, encodeNTLV(req));
  const responseWire = connector.handleInboundFrame(wire, Math.floor(Date.now() / 1000));
  assert(responseWire, 'authenticated response');
  assert.strictEqual(responseWire[3] & 1, 1);
  const end = responseWire.length - 16;
  const expected = crypto.createHmac('sha256', keys.e2cMac).update(responseWire.subarray(0, end)).digest().subarray(0, 16);
  assert(crypto.timingSafeEqual(responseWire.subarray(end), expected));
  const iv = Buffer.alloc(16);
  iv.writeUInt32LE(1, 0);
  responseWire.copy(iv, 4, 20, 32);
  const cipher = crypto.createDecipheriv('chacha20', keys.e2cEnc, iv);
  const plain = Buffer.concat([cipher.update(responseWire.subarray(56, end)), cipher.final()]);
  const response = decodeNTLV(plain, true);
  assert(response, 'NTLV response');
  return response;
}

const handshake = request({ ver: 2 }, 1);
assert.strictEqual(handshake.status, 'ok');
assert.strictEqual(handshake.runtime.language, 'nodejs');
assert.strictEqual(handshake.capabilities.memory_resident, true);
assert.strictEqual(handshake.capabilities.stream_staged, false);
assert.strictEqual(handshake.capabilities.host_track, 'nodejs_http');
assert.strictEqual(handshake.capabilities.websocket_upgrade, false);
assert.deepStrictEqual(handshake.builtin_apis, ['sys.env_probe', 'fs.stat_read', 'log.tail']);
const payloadCheck = request({ op: 'transport_stage', mux_payload: Buffer.from('invalid'), mux_sha256: Buffer.alloc(32) });
assert.strictEqual(payloadCheck.error_code, 'digest_mismatch');
assert.strictEqual(request({ op: 'transport_stage', mux_payload: Buffer.from('invalid') }).error_code, 'digest_mismatch');
assert.strictEqual(request({ op: 'transport_stage', mux_payload: Buffer.from('throw new Error("bad")'), mux_sha256: crypto.createHash('sha256').update('throw new Error("bad")').digest() }).error_code, 'stage_failed');
assert.strictEqual(request({ ver: 1 }, 1).error, 'version_mismatch');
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
const stat = request({ op: 'api.call', method: 'fs.stat_read', args: { action: 'read', path: file, offset: 0, limit: 6, allowed_roots: temp } });
assert.strictEqual(stat.status, 'ok', stat.error_detail && stat.error_detail.toString());
assert.strictEqual(stat.data.content.toString(), 'first\n');
assert.strictEqual(stat.data.file_size, 13n);
assert.strictEqual(request({ op: 'api.call', method: 'fs.stat_read', args: { path: file, allowed_roots: path.dirname(temp) } }).status, 'ok');
const outsideRoot = fs.mkdtempSync(path.join(os.tmpdir(), 'noone-node-outside-'));
const outside = path.join(outsideRoot, 'outside.txt');
fs.writeFileSync(outside, 'outside');
const siblingRoot = fs.mkdtempSync(path.join(path.dirname(temp), path.basename(temp) + '-sibling-'));
const siblingFile = path.join(siblingRoot, 'sibling.txt');
fs.writeFileSync(siblingFile, 'sibling');
assert.strictEqual(request({ op: 'api.call', method: 'fs.stat_read', args: { action: 'stat', path: file } }).status, 'ok');
assert.strictEqual(request({ op: 'api.call', method: 'fs.stat_read', args: { action: 'stat', path: outside } }).error, 'permission_denied');
assert.strictEqual(request({ op: 'api.call', method: 'fs.stat_read', args: { action: 'stat', path: outside, allowed_roots: temp } }).error, 'permission_denied');
assert.strictEqual(request({ op: 'api.call', method: 'fs.stat_read', args: { action: 'stat', path: outside, allowed_roots: '' } }).error, 'permission_denied');
assert.strictEqual(request({ op: 'api.call', method: 'fs.stat_read', args: { action: 'stat', path: file, allowed_roots: '' } }).status, 'ok');
assert.strictEqual(request({ op: 'api.call', method: 'fs.stat_read', args: { action: 'stat', path: temp, allowed_roots: '' } }).status, 'ok');
assert.strictEqual(request({ op: 'api.call', method: 'fs.stat_read', args: { action: 'stat', path: siblingFile, allowed_roots: '' } }).error, 'permission_denied');
assert.strictEqual(request({ op: 'api.call', method: 'fs.stat_read', args: { action: 'stat', path: outside, allowed_roots: null } }).error, 'permission_denied');
assert.strictEqual(request({ op: 'api.call', method: 'fs.stat_read', args: { action: 'stat', path: outside, allowed_roots: '   ' } }).error, 'permission_denied');
assert.strictEqual(request({ op: 'api.call', method: 'fs.stat_read', args: { action: 'stat', path: outside, allowed_roots: ',' } }).error, 'permission_denied');
assert.strictEqual(request({ op: 'api.call', method: 'fs.stat_read', args: { action: 'stat', path: outside, allowed_roots: ['   '] } }).error, 'permission_denied');
assert.strictEqual(request({ op: 'api.call', method: 'fs.stat_read', args: { action: 'stat', path: outside, allowed_roots: [] } }).status, 'ok');
assert.strictEqual(request({ op: 'api.call', method: 'fs.stat_read', args: { path: file, offset: 14 } }).error, 'invalid_range');
const tail = request({ op: 'api.call', method: 'log.tail', args: { path: file, offset: 6, allowed_roots: [temp] } });
assert.strictEqual(tail.data.content.toString(), 'second\n', tail.error_detail && tail.error_detail.toString());

const payload = fs.readFileSync(path.join(__dirname, '..', '..', '..', 'plugins', 'fs_manager', 'node', 'fs_manager.js'));
const args = { action: 'read', path: file, offset: 0, limit: 1024 };
let result = request({ op: 'plugin_exec', plugin_id: 'fs.manager', plugin_ver: '2.0.0', payload, cache: true, args });
assert.strictEqual(result.status, 'ok');
assert.strictEqual(result.data.content.toString(), 'first\nsecond\n');
assert.strictEqual(result.cache_hit, '0');
result = request({ op: 'plugin_exec', plugin_id: 'fs.manager', plugin_ver: '2.0.0', args });
assert.strictEqual(result.cache_hit, '1');
assert.strictEqual(request({ op: 'plugin_list' }).plugins[0], 'fs.manager@2.0.0');
const muxPayload = fs.readFileSync(path.join(__dirname, '..', '..', '..', 'connectors', 'node', 'mux', 'node_mux_ext.js'));
const stage = request({ op: 'transport_stage', mux_payload: muxPayload, mux_sha256: crypto.createHash('sha256').update(muxPayload).digest() });
assert.strictEqual(stage.status, 'ok', stage.error_detail && stage.error_detail.toString());
assert.strictEqual(stage.stream_staged, true);
assert.strictEqual(stage.capabilities.host_track, 'nodejs_http');
assert.strictEqual(request({ op: 'transport_stage', mux_payload: muxPayload, mux_sha256: crypto.createHash('sha256').update(muxPayload).digest() }).status, 'ok');
const outboundFrames = [];
const session = connector.streamEngine.muxOpen('pipe', { write(wire) { outboundFrames.push(wire); }, close() {} }).session;
function streamFrame(mode, streamID, seq, payload, flags) {
  const nonce = Buffer.alloc(12);
  nonce.writeUInt32BE(streamID === 0 ? Math.floor(Date.now() / 1000) : 0xcafebabe, 0);
  nonce.writeBigUInt64BE(BigInt(seq), 4);
  return packFrame(keys, endpointID, mode, flags || 0, nonce, crypto.randomBytes(16), streamID, payload);
}
assert(session.feed(streamFrame(2, 1, 1, encodeNTLV({ target: 'echo', args: {} })), Math.floor(Date.now() / 1000)));
assert(session.feed(streamFrame(3, 1, 2, Buffer.from('stream-data'), 2), Math.floor(Date.now() / 1000)));
assert.strictEqual(session.streams.has(1), false);
assert.strictEqual(outboundFrames.length, 2);
assert.strictEqual(outboundFrames[0][2] & 15, 3);
assert.strictEqual(outboundFrames[1][2] & 15, 5);
assert.strictEqual(outboundFrames[1][3] & 2, 2);
assert.strictEqual(outboundFrames[0][3] & 1, 1);
assert(session.feed(streamFrame(0, 0, 0x1000000, encodeNTLV({ op: 'echo', data: Buffer.from('mux-unary') })), Math.floor(Date.now() / 1000)));
assert.strictEqual(outboundFrames.length, 3);
assert.strictEqual(outboundFrames[2][2] & 15, 0);
assert.strictEqual(outboundFrames[2].readUInt32BE(48), 0);
assert.strictEqual(session.feed(streamFrame(3, 1, 2, Buffer.from('replay')), Math.floor(Date.now() / 1000)), false);
connector.streamEngine.muxClose(session.id);
const unstage = request({ op: 'transport_unstage' });
assert.strictEqual(unstage.stream_staged, false);
assert.strictEqual(connector.streamBridge, null);
assert.strictEqual(session.closed, true);
assert.strictEqual(request({ op: 'plugin_unload', plugin_id: '*' }).unloaded, 1);

(async () => {
  const openSrv = net.createServer();
  await new Promise((resolve) => openSrv.listen(0, '127.0.0.1', resolve));
  const openPort = openSrv.address().port;
  const tmpSrv = net.createServer();
  await new Promise((resolve) => tmpSrv.listen(0, '127.0.0.1', resolve));
  const closedPort = tmpSrv.address().port;
  await new Promise((resolve) => tmpSrv.close(resolve));
  try {
    const psPayload = fs.readFileSync(path.join(__dirname, '..', '..', '..', 'plugins', 'port_scan', 'node', 'port_scan.js'));
    const packed = Buffer.alloc(4);
    packed.writeUInt16BE(openPort, 0);
    packed.writeUInt16BE(closedPort, 2);
    const nonce = Buffer.alloc(12);
    nonce.writeUInt32BE(Math.floor(Date.now() / 1000), 0);
    nonce.writeBigUInt64BE(BigInt(nonceCounter++), 4);
    const wire = packFrame(keys, endpointID, 0, 0, nonce, crypto.randomBytes(16), 0, encodeNTLV({
      op: 'plugin_exec', plugin_id: 'net.port_scan', plugin_ver: '1.0.0', payload: psPayload, cache: true,
      args: { ip: '127.0.0.1', p: packed, t: 500, c: 8 },
    }));
    const respWire = await connector.handleInboundFrameAsync(wire, Math.floor(Date.now() / 1000));
    assert(respWire, 'net.port_scan async response missing');
    const end = respWire.length - 16;
    const iv = Buffer.alloc(16);
    iv.writeUInt32LE(1, 0);
    respWire.copy(iv, 4, 20, 32);
    const decipher = crypto.createDecipheriv('chacha20', keys.e2cEnc, iv);
    const psResp = decodeNTLV(Buffer.concat([decipher.update(respWire.subarray(56, end)), decipher.final()]), true);
    assert.strictEqual(psResp.status, 'ok');
    assert.strictEqual(psResp.data.ok, '1');
    assert.strictEqual(psResp.data.b, 'net');
    assert.strictEqual(psResp.data.n, '2');
    assert(Buffer.isBuffer(psResp.data.o) && psResp.data.o.length === 2 && psResp.data.o.readUInt16BE(0) === openPort, 'net.port_scan open port mismatch');
    assert.strictEqual(request({ op: 'plugin_unload', plugin_id: '*' }).unloaded, 1);

    const nodeMajor = parseInt(process.versions.node.split('.')[0], 10);
    if (nodeMajor >= 20 && process.platform !== 'win32') {
      const osTag = process.platform === 'linux' ? 'linux' : 'unix';
      const fs20 = fs.readFileSync(path.join(__dirname, '..', '..', '..', 'plugins', 'fs_manager', 'node', 'fs_manager_node20_unix.js'));
      const fs20Res = request({ op: 'plugin_exec', plugin_id: 'fs.manager', plugin_ver: '1.1.0', payload: fs20, cache: true, args: { action: 'read', path: file, offset: 0, limit: 1024 } });
      assert.strictEqual(fs20Res.status, 'ok');
      assert.strictEqual(fs20Res.data.content.toString(), 'first\nsecond\n');

      const cmd20 = fs.readFileSync(path.join(__dirname, '..', '..', '..', 'plugins', 'cmd_exec', 'node', 'cmd_exec_node20_unix.js'));
      const cmd20Wire = packFrame(keys, endpointID, 0, 0, (() => { const n = Buffer.alloc(12); n.writeUInt32BE(Math.floor(Date.now() / 1000), 0); n.writeBigUInt64BE(BigInt(nonceCounter++), 4); return n; })(), crypto.randomBytes(16), 0, encodeNTLV({
        op: 'plugin_exec', plugin_id: 'cmd.exec', plugin_ver: '1.0.0', payload: cmd20, cache: true,
        args: { cmd: 'printf node20-ok', cwd: temp, timeout_ms: 3000 },
      }));
      const cmd20RespWire = await connector.handleInboundFrameAsync(cmd20Wire, Math.floor(Date.now() / 1000));
      const cmd20Iv = Buffer.alloc(16); cmd20Iv.writeUInt32LE(1, 0); cmd20RespWire.copy(cmd20Iv, 4, 20, 32);
      const cmd20Dec = crypto.createDecipheriv('chacha20', keys.e2cEnc, cmd20Iv);
      const cmd20Resp = decodeNTLV(Buffer.concat([cmd20Dec.update(cmd20RespWire.subarray(56, cmd20RespWire.length - 16)), cmd20Dec.final()]), true);
      assert.strictEqual(cmd20Resp.status, 'ok');
      assert.strictEqual(cmd20Resp.data.stdout.toString(), 'node20-ok');

      const ps20 = fs.readFileSync(path.join(__dirname, '..', '..', '..', 'plugins', 'port_scan', 'node', 'port_scan_node20.js'));
      const ps20Wire = packFrame(keys, endpointID, 0, 0, (() => { const n = Buffer.alloc(12); n.writeUInt32BE(Math.floor(Date.now() / 1000), 0); n.writeBigUInt64BE(BigInt(nonceCounter++), 4); return n; })(), crypto.randomBytes(16), 0, encodeNTLV({
        op: 'plugin_exec', plugin_id: 'net.port_scan', plugin_ver: '1.0.0', payload: ps20, cache: false,
        args: { ip: '127.0.0.1', p: packed, t: 500, c: 8 },
      }));
      const ps20RespWire = await connector.handleInboundFrameAsync(ps20Wire, Math.floor(Date.now() / 1000));
      const ps20Iv = Buffer.alloc(16); ps20Iv.writeUInt32LE(1, 0); ps20RespWire.copy(ps20Iv, 4, 20, 32);
      const ps20Dec = crypto.createDecipheriv('chacha20', keys.e2cEnc, ps20Iv);
      const ps20Resp = decodeNTLV(Buffer.concat([ps20Dec.update(ps20RespWire.subarray(56, ps20RespWire.length - 16)), ps20Dec.final()]), true);
      assert.strictEqual(ps20Resp.status, 'ok');
      assert.strictEqual(ps20Resp.data.ok.toString(), '1');
      assert(Buffer.isBuffer(ps20Resp.data.o) && ps20Resp.data.o.length === 2 && ps20Resp.data.o.readUInt16BE(0) === openPort);

      const pn20 = fs.readFileSync(path.join(__dirname, '..', '..', '..', 'plugins', 'proc_net', 'node', `proc_net_node20_${osTag}.js`));
      const pn20Res = request({ op: 'plugin_exec', plugin_id: 'sys.proc_net', plugin_ver: '1.0.0', payload: pn20, cache: false, args: { m: 'proc' } });
      assert.strictEqual(pn20Res.status, 'ok');
      assert.strictEqual(pn20Res.data.ok.toString(), '1');
      request({ op: 'plugin_unload', plugin_id: '*' });
    }
  } finally {
    await new Promise((resolve) => openSrv.close(resolve));
    fs.rmSync(temp, { recursive: true, force: true });
    fs.rmSync(outsideRoot, { recursive: true, force: true });
    fs.rmSync(siblingRoot, { recursive: true, force: true });
  }
  console.log(JSON.stringify({ runtime: process.version, protocol: 2, handshake: true, declarative_api: true, plugin_lifecycle: true, port_scan: true, multidimensional_args: true, mux_sequence_guard: true }));
})().catch((err) => { console.error(err); process.exit(1); });
