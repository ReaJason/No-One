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

    const reconPayload = fs.readFileSync(path.join(__dirname, '..', '..', '..', 'plugins', 'recon', 'node', 'recon.js'));
    async function asyncPluginExec(payload, pluginID, args) {
      const nonce = Buffer.alloc(12);
      nonce.writeUInt32BE(Math.floor(Date.now() / 1000), 0);
      nonce.writeBigUInt64BE(BigInt(nonceCounter++), 4);
      const wire = packFrame(keys, endpointID, 0, 0, nonce, crypto.randomBytes(16), 0, encodeNTLV({
        op: 'plugin_exec', plugin_id: pluginID, plugin_ver: '1.0.0', payload, cache: true, args,
      }));
      const respWire = await connector.handleInboundFrameAsync(wire, Math.floor(Date.now() / 1000));
      assert(respWire, pluginID + ' async response missing');
      const end = respWire.length - 16;
      const iv = Buffer.alloc(16); iv.writeUInt32LE(1, 0); respWire.copy(iv, 4, 20, 32);
      const dec = crypto.createDecipheriv('chacha20', keys.e2cEnc, iv);
      return decodeNTLV(Buffer.concat([dec.update(respWire.subarray(56, end)), dec.final()]), true);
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
      const hrPayload = fs.readFileSync(path.join(__dirname, '..', '..', '..', 'plugins', 'http_repeater', 'node', 'http_repeater.js'));
      const hrNonce = Buffer.alloc(12);
      hrNonce.writeUInt32BE(Math.floor(Date.now() / 1000), 0);
      hrNonce.writeBigUInt64BE(BigInt(nonceCounter++), 4);
      const hrWire = packFrame(keys, endpointID, 0, 0, hrNonce, crypto.randomBytes(16), 0, encodeNTLV({
        op: 'plugin_exec', plugin_id: 'net.http_repeater', plugin_ver: '1.0.0', payload: hrPayload, cache: true,
        args: { m: 'PATCH', u: `http://127.0.0.1:${echoPort}/api/test?k=1`, h: 'Content-Type: application/json\r\nX-Node: 16\r\n', b: Buffer.from('{"hello":"node16"}'), t: 5000 },
      }));
      const hrRespWire = await connector.handleInboundFrameAsync(hrWire, Math.floor(Date.now() / 1000));
      const hrIv = Buffer.alloc(16); hrIv.writeUInt32LE(1, 0); hrRespWire.copy(hrIv, 4, 20, 32);
      const hrDec = crypto.createDecipheriv('chacha20', keys.e2cEnc, hrIv);
      const hrResp = decodeNTLV(Buffer.concat([hrDec.update(hrRespWire.subarray(56, hrRespWire.length - 16)), hrDec.final()]), true);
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
      const fs20 = fs.readFileSync(path.join(__dirname, '..', '..', '..', 'plugins', 'fs_manager', 'node', 'fs_manager_node20_unix.js'));
      const fs20Res = request({ op: 'plugin_exec', plugin_id: 'fs.manager', plugin_ver: '1.1.0', payload: fs20, cache: true, args: { action: 'read', path: file, offset: 0, limit: 1024 } });
      assert.strictEqual(fs20Res.status, 'ok');
      assert.strictEqual(fs20Res.data.content.toString(), 'first\nsecond\n');
      const fs20CopyDst = path.join(temp, 'node20_copy.txt');
      const fs20CopyRes = request({ op: 'plugin_exec', plugin_id: 'fs.manager', plugin_ver: '1.1.0', args: { action: 'copy', path: file, new_path: fs20CopyDst, overwrite: '0', allowed_roots: temp } });
      assert.strictEqual(fs20CopyRes.data.ok, '1');
      assert.strictEqual(fs.readFileSync(fs20CopyDst, 'utf8'), 'first\nsecond\n');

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

      const pn20 = fs.readFileSync(path.join(__dirname, '..', '..', '..', 'plugins', 'proc_net', 'node', `proc_net_node20_${osTag}.js`));
      const pn20Res = request({ op: 'plugin_exec', plugin_id: 'sys.proc_net', plugin_ver: '1.0.0', payload: pn20, cache: false, args: { m: 'proc' } });
      assert.strictEqual(pn20Res.status, 'ok');
      assert.strictEqual(pn20Res.data.ok.toString(), '1');
      request({ op: 'plugin_unload', plugin_id: '*' });
    }

    const dbPayload = fs.readFileSync(path.join(__dirname, '..', '..', '..', 'plugins', 'db_manager', 'node', 'db_manager.js'));
    async function callDb(dbArgs, withPayload) {
      const n = Buffer.alloc(12);
      n.writeUInt32BE(Math.floor(Date.now() / 1000), 0);
      n.writeBigUInt64BE(BigInt(nonceCounter++), 4);
      const req = { op: 'plugin_exec', plugin_id: 'db.manager', plugin_ver: '1.0.0', cache: true, args: dbArgs };
      if (withPayload) req.payload = dbPayload;
      const w = packFrame(keys, endpointID, 0, 0, n, crypto.randomBytes(16), 0, encodeNTLV(req));
      const rw = await connector.handleInboundFrameAsync(w, Math.floor(Date.now() / 1000));
      assert(rw, 'db.manager async response missing');
      const iv = Buffer.alloc(16); iv.writeUInt32LE(1, 0); rw.copy(iv, 4, 20, 32);
      const dec = crypto.createDecipheriv('chacha20', keys.e2cEnc, iv);
      const parsed = decodeNTLV(Buffer.concat([dec.update(rw.subarray(56, rw.length - 16)), dec.final()]), true);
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

    const dbInspPayload = fs.readFileSync(path.join(__dirname, '..', '..', '..', 'plugins', 'db_inspector', 'node', 'db_inspector.js'));
    fs.writeFileSync(path.join(temp, '.env'), 'DATABASE_URL=postgres://interop_user:interopPlainPass!@127.0.0.1:5432/interop_db\n');
    const inspNonce = Buffer.alloc(12);
    inspNonce.writeUInt32BE(Math.floor(Date.now() / 1000), 0);
    inspNonce.writeBigUInt64BE(BigInt(nonceCounter++), 4);
    const inspWire = packFrame(keys, endpointID, 0, 0, inspNonce, crypto.randomBytes(16), 0, encodeNTLV({
      op: 'plugin_exec',
      plugin_id: 'db.inspector',
      plugin_ver: '1.0.0',
      cache: true,
      payload: dbInspPayload,
      args: { a: 'inspect', roots: [temp] },
    }));
    const inspRw = await connector.handleInboundFrameAsync(inspWire, Math.floor(Date.now() / 1000));
    assert(inspRw, 'db.inspector async response missing');
    const inspIv = Buffer.alloc(16); inspIv.writeUInt32LE(1, 0); inspRw.copy(inspIv, 4, 20, 32);
    const inspDec = crypto.createDecipheriv('chacha20', keys.e2cEnc, inspIv);
    const inspParsed = decodeNTLV(Buffer.concat([inspDec.update(inspRw.subarray(56, inspRw.length - 16)), inspDec.final()]), true);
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

    const archivePayload = fs.readFileSync(path.join(__dirname, '..', '..', '..', 'plugins', 'archive_pack', 'node', 'archive_pack.js'));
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
    assert.strictEqual(request({ op: 'plugin_unload', plugin_id: 'archive.pack' }).unloaded, 1);
  } finally {
    await new Promise((resolve) => openSrv.close(resolve));
    fs.rmSync(temp, { recursive: true, force: true });
    fs.rmSync(outsideRoot, { recursive: true, force: true });
    fs.rmSync(siblingRoot, { recursive: true, force: true });
  }
  console.log(JSON.stringify({ runtime: process.version, protocol: 2, handshake: true, declarative_api: true, plugin_lifecycle: true, port_scan: true, recon: true, multidimensional_args: true, mux_sequence_guard: true }));
})().catch((err) => { console.error(err); process.exit(1); });
