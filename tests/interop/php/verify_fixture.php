<?php
require_once dirname(__FILE__) . '/../../../connectors/php/NoOneConnector.php';
$vectorPath = isset($argv[1]) ? $argv[1] : dirname(__FILE__) . '/../vectors.json';
$outPath = isset($argv[2]) ? $argv[2] : dirname(__FILE__) . '/../testdata/out_php.json';
$v = json_decode(file_get_contents($vectorPath), true);
if (!is_dir(dirname($outPath))) mkdir(dirname($outPath), 0755, true);
if (!is_array($v) || !isset($v['keys'], $v['frames'], $v['ntlv'])) throw new RuntimeException('NNEP/2.0 golden vectors are required');
$k = $v['keys']; $f = $v['frames']; $n = $v['ntlv']; $neg = $v['negative'];
$node = new NoOneConnector(pack('H*', $k['psk_hex']), pack('H*', $k['site_base_id_hex']), 0, null, 'process_mem');
function assertVector($condition, $message) { if (!$condition) throw new RuntimeException($message); }
function vectorEquals($a, $b) { if (strlen($a) !== strlen($b)) return false; $d = 0; for ($i = 0; $i < strlen($a); $i++) $d |= ord($a[$i]) ^ ord($b[$i]); return $d === 0; }
assertVector(bin2hex($node->magic) === $k['magic_hex'], 'magic mismatch');
assertVector(bin2hex($node->c2eEncKey) === $k['c2e_enc_key_hex'], 'C2E encryption key mismatch');
assertVector(bin2hex($node->e2cMacKey) === $k['e2c_mac_key_hex'], 'E2C MAC key mismatch');
assertVector(bin2hex(NoOneConnector::encodeMap(NoOneConnector::decodeMap(pack('H*', $n['all_tags_hex'])))) === $n['all_tags_hex'], 'all-tag NTLV round trip mismatch');
assertVector(bin2hex(NoOneConnector::encodeMap(NoOneConnector::decodeMap(pack('H*', $n['int_boundaries_hex'])))) === $n['int_boundaries_hex'], 'int boundary NTLV mismatch');
assertVector(bin2hex(NoOneConnector::encodeMap(NoOneConnector::decodeMap(pack('H*', $n['nested_handshake_hex'])))) === $n['nested_handshake_hex'], 'nested handshake NTLV mismatch');
assertVector(NoOneConnector::decodeNTLV(pack('H*', $neg['ntlv_depth_exceeded_hex'])) === null, 'depth limit not enforced');
assertVector(NoOneConnector::decodeNTLV(pack('H*', $neg['ntlv_length_overflow_hex'])) === null, 'length limit not enforced');
$now = $f['timestamp_unix'];
$hsWire = pack('H*', $f['handshake_req_wire_hex']); $echoWire = pack('H*', $f['unary_echo_req_wire_hex']);
$hs = $node->handleInboundFrame($hsWire, $now); $echo = $node->handleInboundFrame($echoWire, $now);
assertVector(is_string($hs) && is_string($echo), 'valid frame rejected');
assertVector($node->handleInboundFrame($hsWire, $now) === null, 'replayed nonce accepted');
assertVector($node->handleInboundFrame(pack('H*', $neg['tampered_aad_wire_hex']), $now) === null, 'tampered AAD accepted');
assertVector($node->handleInboundFrame(pack('H*', $neg['tampered_ciphertext_wire_hex']), $now) === null, 'tampered ciphertext accepted');
assertVector($node->handleInboundFrame(pack('H*', $neg['tampered_tag_wire_hex']), $now) === null, 'tampered tag accepted');
assertVector($node->handleInboundFrame($echoWire, $neg['expired_timestamp_unix']) === null, 'expired timestamp accepted');
assertVector($node->handleInboundFrame('ordinary HTTP request', $now) === null, 'ordinary request consumed');
function unpackResponse($node, $wire, $req, $now) {
    assertVector(strlen($wire) >= 72 && substr($wire, 0, 2) === $node->magic, 'response header');
    assertVector((ord($wire[2]) >> 4) === 2 && (ord($wire[3]) & 1) === 1, 'response direction');
    assertVector(substr($wire, 32, 16) === substr($req, 32, 16), 'TraceID mismatch');
    assertVector(strlen($wire) - 72 === (int) NoOneConnector::readPublicU32($wire, 52), 'response length');
    $body = substr($wire, 0, -16);
    assertVector(vectorEquals(substr(hash_hmac('sha256', $body, $node->e2cMacKey, true), 0, 16), substr($wire, -16)), 'E2C MAC mismatch');
    return NoOneConnector::decodeMap(self_chacha($node->e2cEncKey, substr($wire, 20, 12), substr($wire, 56, -16)));
}
function self_chacha($key, $nonce, $data) { return NoOneConnector::chacha20Xor($key, 1, $nonce, $data); }
$hsMap = unpackResponse($node, $hs, $hsWire, $now); $echoMap = unpackResponse($node, $echo, $echoWire, $now);
assertVector($hsMap['status'] === 'ok' && $hsMap['runtime']['language'] === 'php', 'handshake response mismatch');
assertVector(in_array('sys.env_probe', $hsMap['builtin_apis'], true) && in_array('fs.stat_read', $hsMap['builtin_apis'], true) && in_array('log.tail', $hsMap['builtin_apis'], true), 'builtin API list mismatch');
assertVector($echoMap['text'] === 'NoOne NNEP/2.0' && $echoMap['data']->data === "\0\1\2\xfe\xff", 'echo nested response mismatch');
$defaultNode = new NoOneConnector(pack('H*', $k['psk_hex']));
assertVector(bin2hex($defaultNode->siteBaseID) === $k['default_site_base_id_hex'], 'default SiteBaseID mismatch');
$result = array(
    'runtime_name' => 'PHP ' . PHP_VERSION . ' (NNEP/2.0)',
    'pass_through_rejected' => true, 'tamper_rejected' => true, 'replay_rejected' => true,
    'replayed_request_rejected' => true, 'tampered_aad_rejected' => true,
    'handshake_resp_wire_hex' => bin2hex($hs), 'ping_resp_wire_hex' => bin2hex($hs),
    'echo_resp_wire_hex' => bin2hex($echo),
    'ntlv_all_tags_hex' => bin2hex(NoOneConnector::encodeMap(NoOneConnector::decodeMap(pack('H*', $n['all_tags_hex'])))),
    'ntlv_int_boundaries_hex' => bin2hex(NoOneConnector::encodeMap(NoOneConnector::decodeMap(pack('H*', $n['int_boundaries_hex'])))),
    'avg_op_micros' => 0,
);
file_put_contents($outPath, json_encode($result));
echo 'Verified NNEP/2.0 PHP golden vectors, directional frames and nested NTLV on PHP ' . PHP_VERSION . "\n";
