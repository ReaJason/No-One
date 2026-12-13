<?php
/**
 * PHP 5.3+ ~ 8.x P0 Plugin & Diagnostic Verifier against Go-generated plugin_fixture_php.json.
 */
require_once dirname(__FILE__) . '/../../../internal/assets/dist/NoOneConnector.php';

$fixturePath = isset($argv[1]) ? $argv[1] : dirname(__FILE__) . '/../testdata/plugin_fixture_php.json';
$outPath = isset($argv[2]) ? $argv[2] : dirname(__FILE__) . '/../testdata/plugin_out_php.json';

$fix = json_decode(file_get_contents($fixturePath), true);
if (!is_array($fix)) {
    fwrite(STDERR, "Failed to read plugin_fixture_php.json\n");
    exit(1);
}

$psk = pack('H*', $fix['psk_hex']);
$nowUnix = (int) $fix['timestamp_unix'];

// 1. Persistent process_mem connector
$node = new NoOneConnector($psk, 'process_mem');
$responses = array();
foreach ($fix['steps'] as $step) {
    $req = pack('H*', $step['wire_hex']);
    $resp = $node->handleInboundFrame($req, $nowUnix);
    if ($resp === null) {
        fwrite(STDERR, "Connector returned null for step " . $step['name'] . "\n");
        exit(1);
    }
    $responses[$step['name']] = bin2hex($resp);
}

// 2. Ephemeral (PHP-FPM without APCu) connector
$ephResponses = array();
if (isset($fix['ephemeral_steps']) && is_array($fix['ephemeral_steps'])) {
    $ephNode = new NoOneConnector($psk, 'ephemeral');
    foreach ($fix['ephemeral_steps'] as $step) {
        $req = pack('H*', $step['wire_hex']);
        $resp = $ephNode->handleInboundFrame($req, $nowUnix);
        if ($resp === null) {
            fwrite(STDERR, "Ephemeral connector returned null for step " . $step['name'] . "\n");
            exit(1);
        }
        $ephResponses[$step['name']] = bin2hex($resp);
    }
}

$out = array(
    'runtime_name' => 'PHP ' . PHP_VERSION . ' (single-file php53+)',
    'responses' => $responses,
    'ephemeral_responses' => $ephResponses,
);
file_put_contents($outPath, json_encode($out));
echo 'Verified P0 plugin suite on PHP ' . PHP_VERSION . ' (' . count($responses) . ' steps + ' . count($ephResponses) . " ephemeral steps)\n";
