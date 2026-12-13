<?php
/**
 * PHP 5.3+ ~ 8.x Interop Verifier against Go-generated deterministic fixture.json.
 * Usage: php verify_fixture.php ../testdata/fixture.json ../testdata/out_php.json
 */

require_once dirname(__FILE__) . '/../../../internal/assets/dist/NoOneConnector.php';

$fixturePath = isset($argv[1]) ? $argv[1] : dirname(__FILE__) . '/../testdata/fixture.json';
$outPath = isset($argv[2]) ? $argv[2] : dirname(__FILE__) . '/../testdata/out_php.json';

$fix = json_decode(file_get_contents($fixturePath), true);
if (!is_array($fix)) {
    fwrite(STDERR, "Failed to read fixture.json\n");
    exit(1);
}

$psk = pack('H*', $fix['psk_hex']);
$nowUnix = (int) $fix['timestamp_unix'];
$pingReq = pack('H*', $fix['ping_req_wire_hex']);
$echoReq = pack('H*', $fix['echo_req_wire_hex']);
$relayReq = pack('H*', $fix['relay_req_wire_hex']);

$node = new NoOneConnector($psk);

$passThroughOk = ($node->handleInboundFrame('hello standard http', $nowUnix) === null);

$pingResp = $node->handleInboundFrame($pingReq, $nowUnix);
$echoResp = $node->handleInboundFrame($echoReq, $nowUnix);
$relayResp = $node->handleInboundFrame($relayReq, $nowUnix);

$tampered = $echoReq;
$tampered[16] = chr(ord($tampered[16]) ^ 0x01);
$tamperOk = ($node->handleInboundFrame($tampered, $nowUnix) === null);
$replayOk = ($node->handleInboundFrame($echoReq, $nowUnix + 600) === null);

$loops = 200;
$t0 = microtime(true);
for ($i = 0; $i < $loops; $i++) {
    if ($node->handleInboundFrame($echoReq, $nowUnix) === null) {
        throw new RuntimeException('bench frame failed');
    }
}
$avgMicros = (int) round(((microtime(true) - $t0) * 1000000.0) / $loops);

$result = array(
    'runtime_name' => 'PHP ' . PHP_VERSION . ' (single-file pure-php53)',
    'pass_through_rejected' => $passThroughOk,
    'tamper_rejected' => $tamperOk,
    'replay_rejected' => $replayOk,
    'ping_resp_wire_hex' => bin2hex($pingResp),
    'echo_resp_wire_hex' => bin2hex($echoResp),
    'relay_resp_wire_hex' => bin2hex($relayResp),
    'avg_op_micros' => $avgMicros,
);

file_put_contents($outPath, json_encode($result));
echo 'Completed simplified PoC 1 verification on PHP ' . PHP_VERSION . ' (avg=' . $avgMicros . " us/round-trip)\n";
