<?php
require_once dirname(__FILE__) . '/../../../connectors/php/NoOneConnector.php';

function assertReview($condition, $message)
{
    if (!$condition) throw new RuntimeException($message);
}

assertReview(bin2hex(NoOneConnector::encodeNTLV(array())) === '0700000000', 'empty Map was encoded as a List');

foreach (array(4, 5, 6, 7) as $tag) {
    for ($length = 0; $length < 4; $length++) {
        $raw = substr(pack('CN', $tag, 0), 0, $length + 1);
        assertReview(NoOneConnector::decodeNTLV($raw) === null, 'truncated length accepted for NTLV tag ' . $tag . ' at ' . $length . ' bytes');
    }
}

assertReview(bin2hex(NoOneConnector::encodeNTLV(new NoOneInt64(6442450944.0))) === '030000000180000000', 'Int64 low word 0x80000000 was encoded incorrectly');
assertReview(bin2hex(NoOneConnector::encodeNTLV(new NoOneInt64(4294967295.0))) === '0300000000ffffffff', 'Int64 low word 0xffffffff was encoded incorrectly');
assertReview(bin2hex(NoOneConnector::encodeNTLV(new NoOneInt64(-1.0))) === '03ffffffffffffffff', 'Int64 negative boundary was encoded incorrectly');

$source = file_get_contents(dirname(__FILE__) . '/../../../connectors/php/NoOneConnector.php');
assertReview(substr_count($source, '// @mux:begin') === 1 && substr_count($source, '// @mux:end') === 1, 'PHP mux markers must be paired');
$int64Vectors = array(
    array('9007199254740992', '030020000000000000'),
    array('-9007199254740993', '03ffdfffffffffffff'),
    array('9223372036854775807', '037fffffffffffffff'),
    array('-9223372036854775808', '038000000000000000'),
);
foreach ($int64Vectors as $case) {
    $encoded = NoOneConnector::encodeNTLV(new NoOneInt64($case[0]));
    assertReview(bin2hex($encoded) === $case[1], 'Int64 encoding mismatch for ' . $case[0] . ': ' . bin2hex($encoded));
    $decoded = NoOneConnector::decodeNTLV($encoded);
    assertReview($decoded instanceof NoOneInt64 && NoOneConnector::encodeNTLV($decoded) === $encoded, 'Int64 exact round trip failed for ' . $case[0]);
}
foreach (array('9223372036854775808', '-9223372036854775809') as $overflow) {
    $rejected = false;
    try {
        NoOneConnector::encodeNTLV(new NoOneInt64($overflow));
    } catch (Exception $e) {
        $rejected = true;
    }
    assertReview($rejected, 'out-of-range Int64 accepted: ' . $overflow);
}

$vectorPath = isset($argv[1]) ? $argv[1] : dirname(__FILE__) . '/../vectors.json';
$vectors = json_decode(file_get_contents($vectorPath), true);
assertReview(is_array($vectors) && isset($vectors['keys'], $vectors['frames']), 'real NNEP vectors are required');
$conn = new NoOneConnector(pack('H*', $vectors['keys']['psk_hex']), pack('H*', $vectors['keys']['site_base_id_hex']), 0, null, 'ephemeral');
function reviewRequest($conn, $request, $mode, $now, $sequence)
{
    $plain = NoOneConnector::encodeMap($request);
    $nonce = pack('N', $now);
    for ($i = 0; $i < 8; $i++) $nonce .= chr($sequence + $i);
    $trace = '';
    for ($i = 0; $i < 16; $i++) $trace .= chr($sequence + $i + 16);
    $header = $conn->magic . chr(0x20 | $mode) . "\x04" . $conn->endpointID . $nonce . $trace . pack('NN', 0, strlen($plain));
    $ciphertext = NoOneConnector::chacha20Xor($conn->c2eEncKey, 1, $nonce, $plain);
    $body = $header . $ciphertext;
    $wire = $body . substr(hash_hmac('sha256', $body, $conn->c2eMacKey, true), 0, 16);
    return $conn->handleInboundFrame($wire, $now);
}
function reviewResponse($conn, $response)
{
    assertReview(is_string($response), 'authenticated request frame rejected');
    $plain = NoOneConnector::chacha20Xor($conn->e2cEncKey, 1, substr($response, 20, 12), substr($response, 56, -16));
    $decoded = NoOneConnector::decodeMap($plain);
    assertReview(is_array($decoded), 'invalid response NTLV: ' . bin2hex($plain));
    return $decoded;
}
$now = $vectors['frames']['timestamp_unix'];
$badHandshake = reviewResponse($conn, reviewRequest($conn, array('ver' => 1), 1, $now, 1));
assertReview(is_array($badHandshake) && $badHandshake['status'] === 'error' && $badHandshake['error'] === 'version_mismatch', 'handshake did not enforce ver == 2: ' . json_encode($badHandshake));
$goodHandshake = reviewResponse($conn, reviewRequest($conn, array('ver' => 2), 1, $now, 32));
assertReview(is_array($goodHandshake) && $goodHandshake['status'] === 'ok' && $goodHandshake['runtime']['language'] === 'php', 'valid ver == 2 handshake rejected');
$probe = reviewResponse($conn, reviewRequest($conn, array('op' => 'api.call', 'method' => 'sys.env_probe', 'args' => array()), 0, $now, 40));
assertReview($probe['status'] === 'ok' && $probe['data']['runtime']['language'] === 'php', 'sys.env_probe runtime missing');
assertReview(isset($probe['data']['environment']) && $probe['data']['environment'] === $probe['data']['env'], 'sys.env_probe environment aliases differ');
assertReview(isset($probe['data']['memory_bytes']) && $probe['data']['memory_bytes'] > 0, 'sys.env_probe memory metric missing');
assertReview(isset($probe['data']['mounts'][0]['path'], $probe['data']['disk_total_bytes'], $probe['data']['disk_free_bytes']), 'sys.env_probe filesystem metrics missing');
$dir = sys_get_temp_dir() . '/noone-php-review-' . getmypid();
assertReview(is_dir($dir) || mkdir($dir, 0700), 'unable to create review fixture directory');
$path = $dir . '/large.dat';
$fp = fopen($path, 'wb');
assertReview($fp !== false, 'unable to create sparse fixture');
$offset = '4294967312';
$length = 4294967328.0;
$expected = "large-file-tail\n";
assertReview(fseek($fp, (int) $offset, SEEK_SET) === 0, 'sparse fixture seek failed');
assertReview(fwrite($fp, $expected) === strlen($expected), 'sparse fixture content failed');
fclose($fp);
$size = filesize($path);
assertReview(sprintf('%.0f', $size) === '4294967328', 'filesystem does not preserve sparse fixture size: ' . sprintf('%.0f', $size));
$request = array('op' => 'api.call', 'method' => 'fs.stat_read', 'args' => array('path' => $path, 'offset' => $offset, 'limit' => 64));
$result = reviewResponse($conn, reviewRequest($conn, $request, 0, $now, 64));
assertReview(is_array($result) && $result['status'] === 'ok', 'large-file request failed: ' . (isset($result['error']) ? $result['error'] : 'invalid response'));
assertReview($result['data']['content']->data === $expected, 'large-file content read from the wrong offset');
assertReview($result['data']['offset'] instanceof NoOneInt64 && $result['data']['offset']->value == 4294967312.0, 'large-file offset is not the expected Int64');
assertReview($result['data']['next_offset'] instanceof NoOneInt64 && $result['data']['next_offset']->value == $length && $result['data']['eof'] === true, 'large-file next offset or EOF mismatch');
$allowed = reviewResponse($conn, reviewRequest($conn, array('op' => 'api.call', 'method' => 'fs.stat_read', 'args' => array('action' => 'stat', 'path' => $path, 'allowed_roots' => array($dir))), 0, $now, 65));
assertReview($allowed['status'] === 'ok' && $allowed['data']['file_size'] instanceof NoOneInt64 && $allowed['data']['file_size']->value == $length && !isset($allowed['data']['content']), 'fs.stat_read stat or list allowed_roots mismatch');
$denied = reviewResponse($conn, reviewRequest($conn, array('op' => 'api.call', 'method' => 'fs.stat_read', 'args' => array('action' => 'stat', 'path' => $path, 'allowed_roots' => array($dir . '/missing'))), 0, $now, 66));
assertReview($denied['status'] === 'error' && $denied['error'] === 'permission_denied', 'missing allowed root must not widen access');
$tail = reviewResponse($conn, reviewRequest($conn, array('op' => 'api.call', 'method' => 'log.tail', 'args' => array('path' => $path, 'offset' => $offset, 'limit' => 64, 'allowed_roots' => array($dir))), 0, $now, 67));
assertReview($tail['status'] === 'ok' && $tail['data']['content']->data === $expected && $tail['data']['file_size'] instanceof NoOneInt64 && $tail['data']['file_size']->value == $length, 'log.tail range contract mismatch');
unlink($path);
rmdir($dir);

echo "Verified PHP full-range Int64, low-word boundaries, empty Map, truncated NTLV, mux markers, built-in APIs and >2 GiB file reads\n";
