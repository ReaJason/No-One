package scriptgen

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"noone/internal/comm/ntlv"
)

func TestStatelessTransportCapabilitySubprocesses(t *testing.T) {
	phpBin, phpErr := exec.LookPath("php")
	nodeBin, nodeErr := exec.LookPath("node")
	if phpErr != nil && nodeErr != nil {
		t.Skip("PHP and Node.js runtimes are unavailable")
	}
	vectorPath := filepath.Join(t.TempDir(), "vectors.json")
	if err := ntlv.WriteGoldenVectorsJSON(vectorPath); err != nil {
		t.Fatal(err)
	}

	phpSource := `<?php
$vectors = json_decode(file_get_contents($argv[1]), true);
require_once $argv[2];
$conn = new NoOneConnector(pack('H*', $vectors['keys']['psk_hex']), pack('H*', $vectors['keys']['site_base_id_hex']), 0, null, 'ephemeral');
function transportRequest($conn, $request, $mode, $now, $sequence) {
    $plain = NoOneConnector::encodeMap($request);
    $nonce = pack('N', $now);
    $outer = '';
    for ($i = 0; $i < 8; $i++) $nonce .= chr($sequence + $i);
    for ($i = 0; $i < 12; $i++) $outer .= chr(($sequence * 13 + $i) & 255);
    $trace = str_repeat("\0", 12);
    $n = strlen($plain);
    $len3 = chr(($n >> 16) & 255) . chr(($n >> 8) & 255) . chr($n & 255);
    $header = $conn->magic . chr(0x50 | $mode) . "\0" . chr(4) . $len3 . $conn->endpointID . $nonce . $trace;
    $inner = $header . $plain;
    $aad = NoOneConnector::buildImplicitAAD(0x50, 0, 4, strlen($inner), $outer);
    $wire = NoOneConnector::sealSuite(4, $conn->c2eEncKey, $conn->c2eMacKey, $outer, $aad, $inner);
    return $conn->handleInboundFrame($wire, $now);
}
function transportResponse($conn, $wire) {
    if (!is_string($wire) || strlen($wire) < 76) throw new RuntimeException('missing encrypted response');
    $outer = substr($wire, 0, 12);
    $ct = substr($wire, 12, -16);
    $tag = substr($wire, -16);
    $aad = NoOneConnector::buildImplicitAAD(0x50, 1, 4, strlen($ct), $outer);
    $inner = NoOneConnector::openSuite(4, $conn->e2cEncKey, $conn->e2cMacKey, $outer, $aad, $ct, $tag);
    if ($inner === null || strlen($inner) < 48) throw new RuntimeException('failed to decrypt response');
    return NoOneConnector::decodeMap(substr($inner, 48));
}
$now = $vectors['frames']['timestamp_unix'];
$handshake = transportResponse($conn, transportRequest($conn, array('ver' => 5), 1, $now, 1));
$stage = transportResponse($conn, transportRequest($conn, array('op' => 'transport_stage'), 0, $now, 2));
if (!isset($handshake['capabilities']) || !array_key_exists('stream_staged', $handshake['capabilities']) || $handshake['capabilities']['stream_staged'] !== false || !array_key_exists('host_track', $handshake['capabilities']) || $handshake['capabilities']['host_track'] !== '') throw new RuntimeException('PHP capabilities mismatch');
if (isset($handshake['runtime']['stream_staged']) || isset($handshake['runtime']['host_track'])) throw new RuntimeException('PHP capability field leaked into runtime');
if (!isset($stage['error_code']) || $stage['error_code'] !== 'capability_unsupported') throw new RuntimeException('PHP transport_stage mismatch');
echo "PHP_STATELESS_OK\n";
`
	aspSource := `const fs = require('fs');
const vm = require('vm');
const vectors = JSON.parse(fs.readFileSync(process.argv[2], 'utf8'));
const raw = fs.readFileSync(process.argv[3], 'utf8');
const host = {};
vm.createContext(host);
vm.runInContext(raw.match(/^<%@\s*Language="JScript"\s*%><%([\s\S]*)%>\s*$/)[1], host);
const hex = value => Array.from(Buffer.from(value, 'hex'));
const conn = new host.NoOneConnector(hex(vectors.keys.psk_hex), hex(vectors.keys.site_base_id_hex), 'ephemeral');
const now = vectors.frames.timestamp_unix;
let sequence = 0;
function exchange(request, mode) {
  sequence++;
  const plain = host.nnepEncodeMap(request);
  const nonce = [0, 0, 0, 0];
  host.nnepWriteBE32(nonce, 0, now);
  for (let i = 0; i < 8; i++) nonce.push(sequence + i);
  const outer = [];
  for (let i = 0; i < 12; i++) outer.push((sequence * 17 + i) & 255);
  const trace = [];
  for (let i = 0; i < 12; i++) trace.push(0);
  const len3 = [(plain.length >>> 16) & 255, (plain.length >>> 8) & 255, plain.length & 255];
  const header = conn.magic.concat([0x50 | mode, 0, 4], len3, conn.endpointID, nonce, trace);
  const inner = header.concat(plain);
  const aad = host.nnepBuildAAD(0x50, 0, 4, inner.length, outer);
  const ct = host.nnepChaCha20Xor(conn.c2eEncKey, 1, outer, inner);
  const tag = host.nnepHmacSha256(conn.c2eMacKey, aad.concat(ct)).slice(0, 16);
  const response = conn.handleInboundFrame(outer.concat(ct, tag), now);
  const respOuter = response.slice(0, 12);
  const respCt = response.slice(12, -16);
  const respInner = host.nnepChaCha20Xor(conn.e2cEncKey, 1, respOuter, respCt);
  return host.nnepDecodeMap(respInner.slice(48));
}
const handshake = exchange({ ver: 5 }, 1);
const caps = host.nnepGet(handshake, 'capabilities');
const runtime = host.nnepGet(handshake, 'runtime');
if (host.nnepGet(caps, 'stream_staged') !== false || host.nnepGetStr(caps, 'host_track') !== '') throw new Error('ASP capabilities mismatch');
if (host.nnepGet(runtime, 'stream_staged') !== null || host.nnepGet(runtime, 'host_track') !== null) throw new Error('ASP capability field leaked into runtime');
const stage = exchange({ op: 'transport_stage' }, 0);
if (host.nnepGetStr(stage, 'error_code') !== 'capability_unsupported') throw new Error('ASP transport_stage mismatch');
console.log('ASP_STATELESS_OK');
`
	run := func(name, bin, source string, connector string) {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			dir := t.TempDir()
			sourcePath := filepath.Join(dir, "verify"+filepath.Ext(connector))
			if err := os.WriteFile(sourcePath, []byte(source), 0o600); err != nil {
				t.Fatal(err)
			}
			command := exec.CommandContext(ctx, bin, sourcePath, vectorPath, connector)
			output, err := command.CombinedOutput()
			if err != nil {
				t.Fatalf("%s subprocess: %v\n%s", name, err, output)
			}
		})
	}
	if phpErr == nil {
		run("php", phpBin, phpSource, filepath.Join("..", "..", "runtimes", "connectors", "php", "NoOneConnector.php"))
	}
	if nodeErr == nil {
		run("asp", nodeBin, aspSource, filepath.Join("..", "..", "runtimes", "connectors", "asp", "NoOneConnector.asp"))
	}
}
