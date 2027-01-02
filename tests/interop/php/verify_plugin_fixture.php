<?php
require_once dirname(__FILE__) . '/../../../runtimes/connectors/php/NoOneConnector.php';
$fixturePath = isset($argv[1]) ? $argv[1] : dirname(__FILE__) . '/../vectors.json';
$outPath = isset($argv[2]) ? $argv[2] : dirname(__FILE__) . '/../testdata/plugin_out_php.json';
$v = json_decode(file_get_contents($fixturePath), true);
if (!is_dir(dirname($outPath))) mkdir(dirname($outPath), 0755, true);
$k = $v['keys']; $now = $v['frames']['timestamp_unix'];
$node = new NoOneConnector(pack('H*', $k['psk_hex']), pack('H*', $k['site_base_id_hex']), 0, null, 'process_mem');
$counter = 0; $responses = array();
function assertPlugin($condition, $message) { if (!$condition) throw new RuntimeException($message); }
function callPlugin($node, $req, $now, &$counter) {
    global $responses;
    $counter++;
    $name = isset($req['_name']) ? $req['_name'] : 'call_' . $counter;
    unset($req['_name']);
    $trace = ''; for ($i = 0; $i < 12; $i++) $trace .= chr(($counter + $i) & 255);
    $nonce = pack('N', $now); for ($i = 0; $i < 8; $i++) $nonce .= chr(($counter + $i + 1) & 255);
    $outer = ''; for ($i = 0; $i < 12; $i++) $outer .= chr(($counter * 17 + $i + 3) & 255);
    $plain = NoOneConnector::encodeMap($req);
    $suite = (PHP_VERSION_ID >= 70100 && function_exists('openssl_encrypt')) ? 1 : (function_exists('openssl_encrypt') ? 2 : 4);
    $n = strlen($plain);
    $len3 = chr(($n >> 16) & 255) . chr(($n >> 8) & 255) . chr($n & 255);
    $h = $node->magic . chr(0x50) . chr(0) . chr($suite) . $len3 . $node->siteBaseID . "\0\0\0\0" . $nonce . $trace;
    $inner = $h . $plain;
    $aad = NoOneConnector::buildImplicitAAD(0x50, 0, $suite, strlen($inner), $outer);
    $wire = NoOneConnector::sealSuite($suite, $node->c2eEncKey, $node->c2eMacKey, $outer, $aad, $inner);
    $resp = $node->handleInboundFrame($wire, $now);
    assertPlugin(is_string($resp) && strlen($resp) >= 76, 'request rejected: ' . $name);
    $rOuter = substr($resp, 0, 12);
    $rCt = substr($resp, 12, -16);
    $rTag = substr($resp, -16);
    $rAad = NoOneConnector::buildImplicitAAD(0x50, 1, $suite, strlen($rCt), $rOuter);
    $rInner = NoOneConnector::openSuite($suite, $node->e2cEncKey, $node->e2cMacKey, $rOuter, $rAad, $rCt, $rTag);
    assertPlugin($rInner !== null && strlen($rInner) >= 48, 'response auth failed: ' . $name);
    $outPlain = substr($rInner, 48);
    if ((ord($rInner[3]) & 8) !== 0 && strlen($outPlain) >= 18) $outPlain = @gzinflate(substr($outPlain, 10, -8));
    $result = NoOneConnector::decodeMap($outPlain);
    assertPlugin(is_array($result), 'invalid response NTLV: ' . $name);
    assertPlugin($result['status'] === 'ok', $name . ': ' . (isset($result['error']) ? $result['error'] : 'error') . ' ' . (isset($result['error_detail']) ? $result['error_detail'] : ''));
    $responses[$name] = bin2hex($resp);
    return $result;
}
$dir = sys_get_temp_dir() . '/noone-php-nnep2-' . getmypid();
if (!is_dir($dir)) mkdir($dir, 0700, true);
$path = $dir . '/binary.dat';
$content = "NoOne\0\x01\xfe\xff\nsecond line\n";
file_put_contents($path, $content);
$plugins = dirname(__FILE__) . '/../../../runtimes/plugins/';
$fs = file_get_contents($plugins . 'fs_manager/php/fs_manager.php');
$cmd = file_get_contents($plugins . 'cmd_exec/php/cmd_exec.php');
$diag = file_get_contents($plugins . 'diag_sys_info/php/diag_sys_info.php');
$portScan = file_get_contents($plugins . 'port_scan/php/port_scan.php');
$recon = file_get_contents($plugins . 'recon/php/recon.php');
$dbManager = file_get_contents($plugins . 'db_manager/php/db_manager.php');
$dbInspector = file_get_contents($plugins . 'db_inspector/php/db_inspector.php');
$archivePack = file_get_contents($plugins . 'archive_pack/php/archive_pack.php');
$nested = array('options' => array('path' => $dir, 'page_size' => 10, 'sort' => 'name'), 'metadata' => array('tags' => array('nested', 'binary')));
$list = callPlugin($node, array('_name' => 'fs_list', 'op' => 'plugin_exec', 'plugin_id' => 'fs.manager', 'plugin_ver' => '1.1.0', 'payload' => new NoOneBytes($fs), 'sha256' => new NoOneBytes(hash('sha256', $fs, true)), 'cache' => true, 'args' => array('action' => 'list', 'path' => $dir, 'page_size' => 10, 'options' => array('sort' => 'name'))), $now, $counter);
$listedEntries = json_decode($list['data']['entries'], true);
assertPlugin(is_array($listedEntries) && $listedEntries[0]['name'] === 'binary.dat', 'native directory list mismatch');
assertPlugin(is_array(json_decode($list['data']['entries'], true)), 'legacy entries compatibility missing');
$read = callPlugin($node, array('_name' => 'fs_read_cached', 'op' => 'plugin_exec', 'plugin_id' => 'fs.manager', 'plugin_ver' => '1.1.0', 'args' => array('action' => 'read', 'path' => $path, 'offset' => 0, 'limit' => 64)), $now, $counter);
assertPlugin($read['cache_hit'] === '1' && $read['data']['content']->data === $content, 'cached plugin or binary content mismatch');
assertPlugin(!isset($read['data']['content_hex']), 'raw content must not be duplicated as hex');

// Verify fs.manager copy action (file, overwrite guard, recursive dir, self-containment, symlink target safety, allowed_roots)
$copyDst = $dir . '/binary_copy.dat';
$cpFile = callPlugin($node, array('_name' => 'fs_copy_file', 'op' => 'plugin_exec', 'plugin_id' => 'fs.manager', 'plugin_ver' => '1.1.0', 'args' => array('action' => 'copy', 'path' => $path, 'new_path' => $copyDst, 'overwrite' => '0', 'allowed_roots' => $dir)), $now, $counter);
assertPlugin($cpFile['data']['ok'] === '1' && $cpFile['data']['copied_files'] === '1', 'php fs.manager copy file failed');
assertPlugin(file_get_contents($copyDst) === $content, 'php fs.manager copy file content mismatch');
$cpDup = callPlugin($node, array('_name' => 'fs_copy_dup', 'op' => 'plugin_exec', 'plugin_id' => 'fs.manager', 'plugin_ver' => '1.1.0', 'args' => array('action' => 'copy', 'path' => $path, 'new_path' => $copyDst, 'overwrite' => '0', 'allowed_roots' => $dir)), $now, $counter);
assertPlugin($cpDup['data']['ok'] === '0' && $cpDup['data']['error_code'] === 'already_exists', 'php fs.manager copy overwrite=0 expected already_exists');
$cpOver = callPlugin($node, array('_name' => 'fs_copy_over', 'op' => 'plugin_exec', 'plugin_id' => 'fs.manager', 'plugin_ver' => '1.1.0', 'args' => array('action' => 'copy', 'path' => $path, 'new_path' => $copyDst, 'overwrite' => '1', 'allowed_roots' => $dir)), $now, $counter);
assertPlugin($cpOver['data']['ok'] === '1', 'php fs.manager copy overwrite=1 failed');
$cpSrcDir = $dir . '/cp_src';
mkdir($cpSrcDir . '/sub', 0700, true);
file_put_contents($cpSrcDir . '/sub/f.txt', 'php-copy-tree');
$cpDstDir = $dir . '/cp_parent/dst';
$cpDir = callPlugin($node, array('_name' => 'fs_copy_dir', 'op' => 'plugin_exec', 'plugin_id' => 'fs.manager', 'plugin_ver' => '1.1.0', 'args' => array('action' => 'copy', 'path' => $cpSrcDir, 'new_path' => $cpDstDir, 'recursive' => '1', 'create_parents' => '1', 'overwrite' => '0', 'allowed_roots' => $dir)), $now, $counter);
assertPlugin($cpDir['data']['ok'] === '1' && $cpDir['data']['copied_files'] === '1', 'php fs.manager copy dir failed');
assertPlugin(file_get_contents($cpDstDir . '/sub/f.txt') === 'php-copy-tree', 'php fs.manager copy dir content mismatch');
$cpSelf = callPlugin($node, array('_name' => 'fs_copy_self', 'op' => 'plugin_exec', 'plugin_id' => 'fs.manager', 'plugin_ver' => '1.1.0', 'args' => array('action' => 'copy', 'path' => $cpSrcDir, 'new_path' => $cpSrcDir . '/inside', 'recursive' => '1', 'allowed_roots' => $dir)), $now, $counter);
assertPlugin($cpSelf['data']['ok'] === '0' && $cpSelf['data']['error_code'] === 'invalid_argument', 'php fs.manager copy self-contain expected invalid_argument');
$cpDenied = callPlugin($node, array('_name' => 'fs_copy_denied', 'op' => 'plugin_exec', 'plugin_id' => 'fs.manager', 'plugin_ver' => '1.1.0', 'args' => array('action' => 'copy', 'path' => $path, 'new_path' => '/noone-outside-php/copy.dat', 'allowed_roots' => $dir)), $now, $counter);
assertPlugin($cpDenied['data']['ok'] === '0' && $cpDenied['data']['error_code'] === 'permission_denied', 'php fs.manager copy outside allowed_roots expected permission_denied');
if (DIRECTORY_SEPARATOR === '/') {
    $victim = $dir . '/sym_victim.txt';
    $dstLink = $dir . '/dst_sym.txt';
    file_put_contents($victim, 'php-untouched');
    if (@symlink($victim, $dstLink)) {
        $cpSym = callPlugin($node, array('_name' => 'fs_copy_sym', 'op' => 'plugin_exec', 'plugin_id' => 'fs.manager', 'plugin_ver' => '1.1.0', 'args' => array('action' => 'copy', 'path' => $path, 'new_path' => $dstLink, 'overwrite' => '1', 'allowed_roots' => $dir)), $now, $counter);
        assertPlugin($cpSym['data']['ok'] === '1' && file_get_contents($victim) === 'php-untouched' && !is_link($dstLink), 'php fs.manager copy wrote through target symlink');
        @unlink($dstLink);
    }
    @unlink($victim);
}
@unlink($cpDstDir . '/sub/f.txt'); @rmdir($cpDstDir . '/sub'); @rmdir($cpDstDir); @rmdir($dir . '/cp_parent');
@unlink($cpSrcDir . '/sub/f.txt'); @rmdir($cpSrcDir . '/sub'); @rmdir($cpSrcDir);
@unlink($copyDst);

// Verify fs.manager v1.4.0 upload/download enhancements (node_id, expected_node_id, staging_mode, chunk_md5, with_chunk_md5, mtime)
$uplTarget = $dir . '/v14_target_dir.bin';
$uplId = 'php-v14-td-' . getmypid();
$uplProbe0 = callPlugin($node, array('_name' => 'fs_v14_probe0', 'op' => 'plugin_exec', 'plugin_id' => 'fs.manager', 'plugin_ver' => '1.1.0', 'args' => array('action' => 'upload', 'upload_id' => $uplId, 'path' => $uplTarget, 'probe' => '1', 'staging_mode' => 'target_dir', 'allowed_roots' => $dir)), $now, $counter);
assertPlugin($uplProbe0['data']['ok'] === '1' && $uplProbe0['data']['exists'] === '0' && $uplProbe0['data']['received_bytes'] === '0' && isset($uplProbe0['data']['node_id']) && preg_match('/^[0-9a-f]{16}$/', $uplProbe0['data']['node_id']) === 1, 'php fs.manager v1.4 probe0 failed: ' . json_encode($uplProbe0['data']));
$phpNodeId = $uplProbe0['data']['node_id'];
$wrongNodeId = ($phpNodeId === '0000000000000000') ? '1111111111111111' : '0000000000000000';
$uplNodeMismatch = callPlugin($node, array('_name' => 'fs_v14_node_mismatch', 'op' => 'plugin_exec', 'plugin_id' => 'fs.manager', 'plugin_ver' => '1.1.0', 'args' => array('action' => 'upload', 'upload_id' => $uplId, 'path' => $uplTarget, 'offset' => 0, 'is_last' => '0', 'staging_mode' => 'target_dir', 'expected_node_id' => $wrongNodeId, 'chunk' => new NoOneBytes('ignored'), 'allowed_roots' => $dir)), $now, $counter);
assertPlugin($uplNodeMismatch['data']['ok'] === '0' && $uplNodeMismatch['data']['error_code'] === 'node_mismatch', 'php fs.manager v1.4 expected node_mismatch: ' . json_encode($uplNodeMismatch['data']));
assertPlugin(!file_exists($dir . '/.upl-' . $uplId . '.part') && !file_exists($uplTarget), 'php fs.manager v1.4 node_mismatch must not touch disk');
$v14Chunk0 = "alpha-0123456789\0\xff";
$v14Chunk1 = "omega-9876543210\n";
$v14Full = $v14Chunk0 . $v14Chunk1;
$uplBadMd5 = callPlugin($node, array('_name' => 'fs_v14_chunk_bad_md5', 'op' => 'plugin_exec', 'plugin_id' => 'fs.manager', 'plugin_ver' => '1.1.0', 'args' => array('action' => 'upload', 'upload_id' => $uplId, 'path' => $uplTarget, 'offset' => 0, 'is_last' => '0', 'staging_mode' => 'target_dir', 'expected_node_id' => $phpNodeId, 'chunk' => new NoOneBytes($v14Chunk0), 'chunk_len' => (string) strlen($v14Chunk0), 'chunk_md5' => str_repeat('0', 32), 'allowed_roots' => $dir)), $now, $counter);
assertPlugin($uplBadMd5['data']['ok'] === '0' && $uplBadMd5['data']['error_code'] === 'chunk_corrupted', 'php fs.manager v1.4 bad chunk_md5 expected chunk_corrupted');
assertPlugin(!file_exists($dir . '/.upl-' . $uplId . '.part'), 'php fs.manager v1.4 chunk_corrupted must not write to disk');
$uplBadLen = callPlugin($node, array('_name' => 'fs_v14_chunk_bad_len', 'op' => 'plugin_exec', 'plugin_id' => 'fs.manager', 'plugin_ver' => '1.1.0', 'args' => array('action' => 'upload', 'upload_id' => $uplId, 'path' => $uplTarget, 'offset' => 0, 'is_last' => '0', 'staging_mode' => 'target_dir', 'expected_node_id' => $phpNodeId, 'chunk' => new NoOneBytes($v14Chunk0), 'chunk_len' => '999', 'allowed_roots' => $dir)), $now, $counter);
assertPlugin($uplBadLen['data']['ok'] === '0' && $uplBadLen['data']['error_code'] === 'chunk_corrupted', 'php fs.manager v1.4 bad chunk_len expected chunk_corrupted');
$uplC0 = callPlugin($node, array('_name' => 'fs_v14_chunk0', 'op' => 'plugin_exec', 'plugin_id' => 'fs.manager', 'plugin_ver' => '1.1.0', 'args' => array('action' => 'upload', 'upload_id' => $uplId, 'path' => $uplTarget, 'offset' => 0, 'is_last' => '0', 'staging_mode' => 'target_dir', 'expected_node_id' => $phpNodeId, 'chunk' => new NoOneBytes($v14Chunk0), 'chunk_len' => (string) strlen($v14Chunk0), 'chunk_md5' => md5($v14Chunk0), 'allowed_roots' => $dir)), $now, $counter);
assertPlugin($uplC0['data']['ok'] === '1' && $uplC0['data']['finished'] === '0' && $uplC0['data']['node_id'] === $phpNodeId && file_exists($dir . '/.upl-' . $uplId . '.part'), 'php fs.manager v1.4 target_dir chunk0 failed');
$uplProbe1 = callPlugin($node, array('_name' => 'fs_v14_probe1', 'op' => 'plugin_exec', 'plugin_id' => 'fs.manager', 'plugin_ver' => '1.1.0', 'args' => array('action' => 'upload', 'upload_id' => $uplId, 'path' => $uplTarget, 'probe' => '1', 'staging_mode' => 'target_dir', 'allowed_roots' => $dir)), $now, $counter);
assertPlugin($uplProbe1['data']['ok'] === '1' && $uplProbe1['data']['exists'] === '1' && $uplProbe1['data']['received_bytes'] === (string) strlen($v14Chunk0) && $uplProbe1['data']['node_id'] === $phpNodeId, 'php fs.manager v1.4 probe1 mismatch');
$targetMtime = 1700000000;
$uplC1 = callPlugin($node, array('_name' => 'fs_v14_chunk1', 'op' => 'plugin_exec', 'plugin_id' => 'fs.manager', 'plugin_ver' => '1.1.0', 'args' => array('action' => 'upload', 'upload_id' => $uplId, 'path' => $uplTarget, 'offset' => strlen($v14Chunk0), 'is_last' => '1', 'staging_mode' => 'target_dir', 'expected_node_id' => $phpNodeId, 'chunk' => new NoOneBytes($v14Chunk1), 'chunk_len' => (string) strlen($v14Chunk1), 'chunk_md5' => md5($v14Chunk1), 'expected_sha256' => hash('sha256', $v14Full), 'mtime' => (string) $targetMtime, 'allowed_roots' => $dir)), $now, $counter);
assertPlugin($uplC1['data']['ok'] === '1' && $uplC1['data']['finished'] === '1' && $uplC1['data']['node_id'] === $phpNodeId && $uplC1['data']['mtime'] === (string) $targetMtime, 'php fs.manager v1.4 commit failed: ' . json_encode($uplC1['data']));
clearstatcache(true, $uplTarget);
assertPlugin(file_get_contents($uplTarget) === $v14Full && !file_exists($dir . '/.upl-' . $uplId . '.part') && filemtime($uplTarget) === $targetMtime, 'php fs.manager v1.4 committed file or mtime mismatch');
$dlOff = 0; $dlBuf = ''; $dlChunks = 0;
while (true) {
    $dl = callPlugin($node, array('_name' => 'fs_v14_dl_' . $dlChunks, 'op' => 'plugin_exec', 'plugin_id' => 'fs.manager', 'plugin_ver' => '1.1.0', 'args' => array('action' => 'download', 'path' => $uplTarget, 'offset' => $dlOff, 'chunk_size' => 12, 'with_chunk_md5' => '1', 'with_sha256' => '1', 'allowed_roots' => $dir)), $now, $counter);
    assertPlugin($dl['data']['ok'] === '1', 'php fs.manager v1.4 download failed');
    $dc = $dl['data']['chunk']->data;
    assertPlugin($dl['data']['chunk_len'] === (string) strlen($dc) && $dl['data']['chunk_md5'] === md5($dc), 'php fs.manager v1.4 download chunk_len/chunk_md5 mismatch');
    $dlBuf .= $dc;
    $dlOff = (int) $dl['data']['next_offset'];
    $dlChunks++;
    if ($dl['data']['eof'] === '1') {
        assertPlugin($dl['data']['sha256'] === hash('sha256', $v14Full), 'php fs.manager v1.4 download sha256 mismatch');
        break;
    }
}
assertPlugin($dlBuf === $v14Full && $dlChunks >= 2, 'php fs.manager v1.4 download reassembled payload mismatch');
$v14StagingDir = $dir . '/custom_stage';
$uplTrav = callPlugin($node, array('_name' => 'fs_v14_custom_trav', 'op' => 'plugin_exec', 'plugin_id' => 'fs.manager', 'plugin_ver' => '1.1.0', 'args' => array('action' => 'upload', 'upload_id' => $uplId . 'c', 'path' => $dir . '/custom_out.bin', 'offset' => 0, 'is_last' => '1', 'staging_mode' => 'custom_dir', 'staging_dir' => $dir . '/../escape', 'chunk' => new NoOneBytes('x'), 'allowed_roots' => $dir)), $now, $counter);
assertPlugin($uplTrav['data']['ok'] === '0' && $uplTrav['data']['error_code'] === 'invalid_argument', 'php fs.manager v1.4 custom_dir traversal expected invalid_argument');
$uplCustom = callPlugin($node, array('_name' => 'fs_v14_custom_ok', 'op' => 'plugin_exec', 'plugin_id' => 'fs.manager', 'plugin_ver' => '1.1.0', 'args' => array('action' => 'upload', 'upload_id' => $uplId . 'c', 'path' => $dir . '/custom_out.bin', 'offset' => 0, 'is_last' => '1', 'staging_mode' => 'custom_dir', 'staging_dir' => $v14StagingDir, 'create_parents' => '1', 'chunk' => new NoOneBytes('custom-ok'), 'allowed_roots' => $dir)), $now, $counter);
assertPlugin($uplCustom['data']['ok'] === '1' && $uplCustom['data']['node_id'] === $phpNodeId && file_get_contents($dir . '/custom_out.bin') === 'custom-ok', 'php fs.manager v1.4 custom_dir failed');
$v14InPlace = $dir . '/inplace_out.bin';
$uplIp0 = callPlugin($node, array('_name' => 'fs_v14_inplace0', 'op' => 'plugin_exec', 'plugin_id' => 'fs.manager', 'plugin_ver' => '1.1.0', 'args' => array('action' => 'upload', 'upload_id' => $uplId . 'i', 'path' => $v14InPlace, 'offset' => 0, 'is_last' => '0', 'staging_mode' => 'in_place', 'chunk' => new NoOneBytes('in-'), 'allowed_roots' => $dir)), $now, $counter);
assertPlugin($uplIp0['data']['ok'] === '1' && $uplIp0['data']['node_id'] === $phpNodeId && file_get_contents($v14InPlace) === 'in-', 'php fs.manager v1.4 in_place chunk0 failed');
$uplIpProbe = callPlugin($node, array('_name' => 'fs_v14_inplace_probe', 'op' => 'plugin_exec', 'plugin_id' => 'fs.manager', 'plugin_ver' => '1.1.0', 'args' => array('action' => 'upload', 'upload_id' => $uplId . 'i', 'path' => $v14InPlace, 'probe' => '1', 'staging_mode' => 'in_place', 'allowed_roots' => $dir)), $now, $counter);
assertPlugin($uplIpProbe['data']['ok'] === '1' && $uplIpProbe['data']['exists'] === '1' && $uplIpProbe['data']['received_bytes'] === '3' && $uplIpProbe['data']['node_id'] === $phpNodeId, 'php fs.manager v1.4 in_place probe mismatch');
$uplIp1 = callPlugin($node, array('_name' => 'fs_v14_inplace1', 'op' => 'plugin_exec', 'plugin_id' => 'fs.manager', 'plugin_ver' => '1.1.0', 'args' => array('action' => 'upload', 'upload_id' => $uplId . 'i', 'path' => $v14InPlace, 'offset' => 3, 'is_last' => '1', 'staging_mode' => 'in_place', 'chunk' => new NoOneBytes('place'), 'expected_md5' => md5('in-place'), 'mtime' => (string) $targetMtime, 'allowed_roots' => $dir)), $now, $counter);
assertPlugin($uplIp1['data']['ok'] === '1' && $uplIp1['data']['finished'] === '1' && $uplIp1['data']['mtime'] === (string) $targetMtime && file_get_contents($v14InPlace) === 'in-place', 'php fs.manager v1.4 in_place commit failed');
$uplIpAbort = callPlugin($node, array('_name' => 'fs_v14_inplace_abort', 'op' => 'plugin_exec', 'plugin_id' => 'fs.manager', 'plugin_ver' => '1.1.0', 'args' => array('action' => 'upload', 'upload_id' => $uplId . 'i', 'path' => $v14InPlace, 'abort' => '1', 'abort_unlink' => '1', 'staging_mode' => 'in_place', 'allowed_roots' => $dir)), $now, $counter);
assertPlugin($uplIpAbort['data']['ok'] === '1' && $uplIpAbort['data']['aborted'] === '1' && $uplIpAbort['data']['node_id'] === $phpNodeId && !file_exists($v14InPlace), 'php fs.manager v1.4 in_place abort_unlink failed');
@unlink($uplTarget);
@unlink($dir . '/custom_out.bin');
@rmdir($v14StagingDir);
$api = callPlugin($node, array('_name' => 'fs_stat_api', 'op' => 'api.call', 'method' => 'fs.stat_read', 'args' => array('path' => $path, 'offset' => 1, 'limit' => 3, 'allowed_roots' => $dir)), $now, $counter);
assertPlugin($api['data']['content']->data === substr($content, 1, 3) && $api['data']['next_offset'] == 4, 'fs.stat_read mismatch');
$tail = callPlugin($node, array('_name' => 'log_tail', 'op' => 'api.call', 'method' => 'log.tail', 'args' => array('path' => $path, 'offset' => 4, 'limit' => 100, 'allowed_roots' => $dir)), $now, $counter);
assertPlugin($tail['data']['offset'] == 4 && $tail['data']['eof'] === true, 'log.tail offset mismatch');
$denied = $node; $before = $counter;
$cmdResult = callPlugin($node, array('_name' => 'cmd_exec', 'op' => 'plugin_exec', 'plugin_id' => 'cmd.exec', 'plugin_ver' => '1.0.0', 'payload' => new NoOneBytes($cmd), 'cache' => true, 'args' => array('cmd' => 'printf nested-ok', 'cwd' => $dir, 'options' => array('timeout_ms' => 1000))), $now, $counter);
assertPlugin($cmdResult['data']['ok'] === '1' && $cmdResult['data']['stdout'] === 'nested-ok', 'cmd.exec mismatch');
$diagResult = callPlugin($node, array('_name' => 'diag', 'op' => 'plugin_exec', 'plugin_id' => 'diag.sys_info', 'plugin_ver' => '1.0.0', 'payload' => new NoOneBytes($diag), 'cache' => true, 'args' => array('options' => array('scope' => 'handshake'))), $now, $counter);
$diagSnapshot = json_decode($diagResult['data']['data'], true);
assertPlugin($diagSnapshot['runtime']['language'] === 'php', 'nested diagnostic args mismatch');
assertPlugin(is_array($diagSnapshot), 'diagnostic JSON compatibility missing');
$fullDiag = callPlugin($node, array('_name' => 'diag_full', 'op' => 'plugin_exec', 'plugin_id' => 'diag.sys_info', 'plugin_ver' => '1.0.0', 'args' => array('scope' => 'full')), $now, $counter);
$fullSnapshot = json_decode($fullDiag['data']['data'], true);
assertPlugin(isset($fullSnapshot['host']['load_avg']) && (is_int($fullSnapshot['host']['load_avg'][0]) || is_float($fullSnapshot['host']['load_avg'][0])), 'diagnostic load_avg must be numeric');
$cached = callPlugin($node, array('_name' => 'diag_cached', 'op' => 'plugin_exec', 'plugin_id' => 'diag.sys_info', 'plugin_ver' => '1.0.0', 'args' => array('scope' => 'basic')), $now, $counter);
assertPlugin($cached['cache_hit'] === '1', 'diag cache miss');
$cachedFalse = callPlugin($node, array('_name' => 'diag_cached_false', 'op' => 'plugin_exec', 'plugin_id' => 'diag.sys_info', 'plugin_ver' => '1.0.0', 'cache' => false, 'args' => array('scope' => 'basic')), $now, $counter);
assertPlugin($cachedFalse['status'] === 'ok' && $cachedFalse['cache_hit'] === '1', 'diag cached exec with cache=false failed');
$openSrv = stream_socket_server('tcp://127.0.0.1:0', $psEn, $psEs);
$openName = stream_socket_get_name($openSrv, false);
$openPort = (int) substr($openName, strrpos($openName, ':') + 1);
$tmpSrv = stream_socket_server('tcp://127.0.0.1:0', $psEn2, $psEs2);
$closedName = stream_socket_get_name($tmpSrv, false);
$closedPort = (int) substr($closedName, strrpos($closedName, ':') + 1);
fclose($tmpSrv);
$psRes = callPlugin($node, array('_name' => 'port_scan', 'op' => 'plugin_exec', 'plugin_id' => 'net.port_scan', 'plugin_ver' => '1.0.0', 'payload' => new NoOneBytes($portScan), 'cache' => true, 'args' => array('ip' => '127.0.0.1', 'p' => new NoOneBytes(pack('nn', $openPort, $closedPort)), 't' => 500, 'c' => 8)), $now, $counter);
fclose($openSrv);
assertPlugin($psRes['data']['ok'] === '1' && $psRes['data']['b'] === 'stream' && $psRes['data']['n'] === '2', 'net.port_scan status mismatch');
assertPlugin(isset($psRes['data']['o']) && $psRes['data']['o']->data === pack('n', $openPort), 'net.port_scan open port mismatch');
$reconBad = callPlugin($node, array('_name' => 'recon_bad_action', 'op' => 'plugin_exec', 'plugin_id' => 'net.recon', 'plugin_ver' => '1.0.0', 'payload' => new NoOneBytes($recon), 'sha256' => new NoOneBytes(hash('sha256', $recon, true)), 'cache' => true, 'args' => array('a' => 'bogus_action')), $now, $counter);
assertPlugin($reconBad['data']['ok'] === '0' && $reconBad['data']['error_code'] === 'invalid_action', 'php net.recon invalid action mismatch');
$udpSrv = stream_socket_server('tcp://127.0.0.1:0', $udpEn, $udpEs);
$udpName = stream_socket_get_name($udpSrv, false);
$closedUdpPort = (int) substr($udpName, strrpos($udpName, ':') + 1);
fclose($udpSrv);
$reconUdp = callPlugin($node, array('_name' => 'recon_udp_probe', 'op' => 'plugin_exec', 'plugin_id' => 'net.recon', 'plugin_ver' => '1.0.0', 'args' => array('a' => 'udp_probe', 'h' => '127.0.0.1', 'p' => $closedUdpPort, 'ph' => '00ff', 't' => 200, 'm' => 256)), $now, $counter);
assertPlugin($reconUdp['data']['ok'] === '1' && $reconUdp['data']['b'] === 'php', 'php net.recon udp_probe status mismatch');
$reconUdpObj = json_decode($reconUdp['data']['result'], true);
assertPlugin(is_array($reconUdpObj) && $reconUdpObj['action'] === 'udp_probe' && $reconUdpObj['sent_bytes'] === 2 && isset($reconUdpObj['status']), 'php net.recon udp_probe payload mismatch');

$netFixturePath = getenv('NOONE_NET_FIXTURE_CONFIG');
$netFixture = ($netFixturePath && is_file($netFixturePath)) ? json_decode(file_get_contents($netFixturePath), true) : null;
if (is_array($netFixture)) {
    $nfPackPorts = function ($ports) { $b = ''; foreach ($ports as $p) $b .= pack('n', $p); return $b; };
    $nfUnpackPorts = function ($bytes) { $out = array(); $n = strlen($bytes); for ($i = 0; $i + 1 < $n; $i += 2) { $u = unpack('n', substr($bytes, $i, 2)); $out[] = $u[1]; } return $out; };
    $nfBytes = function ($v) { if (is_object($v) && isset($v->data)) return $v->data; return is_string($v) ? $v : ''; };
    $nfOpenPorts = array($netFixture['http_banner_port'], $netFixture['ssh_banner_port'], $netFixture['mysql_banner_port'], $netFixture['redis_banner_port']);
    sort($nfOpenPorts);
    $nfScanPorts = array_merge($nfOpenPorts, array($netFixture['closed_tcp_port']));
    $nfPs = callPlugin($node, array('_name' => 'port_scan_enhanced', 'op' => 'plugin_exec', 'plugin_id' => 'net.port_scan', 'plugin_ver' => '1.0.0', 'payload' => new NoOneBytes($portScan), 'cache' => true, 'args' => array(
        'ip' => $netFixture['host'], 'p' => new NoOneBytes($nfPackPorts($nfScanPorts)), 't' => '800', 'c' => '16', 'eh' => '5000',
        'gb' => '1', 'fp' => '1', 'ud' => '1', 'bt' => '1000', 'bb' => '2048',
        'up' => new NoOneBytes($nfPackPorts(array($netFixture['udp_echo_port'], $netFixture['udp_silent_port']))),
        'uh' => '68656c6c6f', 'ut' => '300', 'um' => '4096',
    )), $now, $counter);
    assertPlugin($nfPs['data']['ok'] === '1', 'php enhanced scan failed: ' . json_encode($nfPs['data']));
    assertPlugin($nfPs['data']['n'] === (string) count($nfScanPorts), 'php enhanced checked count mismatch');
    assertPlugin($nfUnpackPorts($nfBytes($nfPs['data']['o'])) === $nfOpenPorts, 'php enhanced open ports mismatch: ' . bin2hex($nfBytes($nfPs['data']['o'])));
    $nfBanners = json_decode($nfPs['data']['bn'], true);
    $nfFps = json_decode($nfPs['data']['fp'], true);
    $nfUdp = json_decode($nfPs['data']['ur'], true);
    assertPlugin(is_array($nfBanners) && count($nfBanners) === 4, 'php enhanced banners mismatch: ' . $nfPs['data']['bn']);
    assertPlugin(is_array($nfFps) && count($nfFps) === 4, 'php enhanced fingerprints mismatch: ' . $nfPs['data']['fp']);
    assertPlugin(is_array($nfUdp) && count($nfUdp) === 2, 'php enhanced udp mismatch: ' . $nfPs['data']['ur']);
    $nfExpectedFp = array(
        $netFixture['http_banner_port'] => array('http', 'nginx', '1.25.0'),
        $netFixture['ssh_banner_port'] => array('ssh', 'OpenSSH', '9.6p1'),
        $netFixture['mysql_banner_port'] => array('mysql', 'MySQL', $netFixture['mysql_version']),
        $netFixture['redis_banner_port'] => array('redis', 'Redis', '7.2.4'),
    );
    foreach ($nfBanners as $i => $b) {
        assertPlugin($b['port'] === $nfOpenPorts[$i], 'php enhanced banner order mismatch');
        assertPlugin(isset($b['banner']) && strlen($b['banner']) > 0 && isset($b['raw_hex']) && strlen($b['raw_hex']) > 0, 'php enhanced banner payload missing');
        if ($b['port'] === $netFixture['http_banner_port']) assertPlugin(strpos($b['banner'], 'Server: nginx/1.25.0') !== false, 'php http banner mismatch');
        if ($b['port'] === $netFixture['ssh_banner_port']) assertPlugin(strpos($b['banner'], 'SSH-2.0-OpenSSH_9.6p1') === 0, 'php ssh banner mismatch');
        if ($b['port'] === $netFixture['mysql_banner_port']) assertPlugin(strpos($b['raw_hex'], bin2hex($netFixture['mysql_version'])) !== false, 'php mysql banner mismatch');
        if ($b['port'] === $netFixture['redis_banner_port']) assertPlugin(strpos($b['banner'], 'redis_version:7.2.4') !== false, 'php redis banner mismatch');
    }
    foreach ($nfFps as $fp) {
        assertPlugin(isset($nfExpectedFp[$fp['port']]), 'php unexpected fingerprint port');
        $want = $nfExpectedFp[$fp['port']];
        assertPlugin($fp['service'] === $want[0] && $fp['product'] === $want[1] && $fp['version'] === $want[2] && $fp['confidence'] === 'high', 'php enhanced fingerprint mismatch: ' . json_encode($fp));
    }
    $nfEcho = null; $nfSilent = null;
    foreach ($nfUdp as $u) {
        if ($u['port'] === $netFixture['udp_echo_port']) $nfEcho = $u;
        if ($u['port'] === $netFixture['udp_silent_port']) $nfSilent = $u;
    }
    assertPlugin($nfEcho !== null && $nfSilent !== null, 'php enhanced udp results missing');
    assertPlugin($nfEcho['status'] === 'responded' && $nfEcho['sent_hex'] === '68656c6c6f' && $nfEcho['response_hex'] === '6563686f3a68656c6c6f' && $nfEcho['response_bytes'] === 10 && $nfEcho['response_text'] === 'echo:hello', 'php enhanced udp echo mismatch: ' . json_encode($nfEcho));
    assertPlugin($nfSilent['status'] === 'no_response' && $nfSilent['error_code'] === 'timeout', 'php enhanced udp silent mismatch: ' . json_encode($nfSilent));
    assertPlugin($nfUnpackPorts($nfBytes($nfPs['data']['u'])) === array($netFixture['udp_echo_port']), 'php enhanced responded udp port mismatch');

    $nfFpOnly = callPlugin($node, array('_name' => 'port_scan_fp_only', 'op' => 'plugin_exec', 'plugin_id' => 'net.port_scan', 'plugin_ver' => '1.0.0', 'args' => array(
        'ip' => $netFixture['host'], 'p' => new NoOneBytes($nfPackPorts($nfOpenPorts)), 't' => '800', 'c' => '8', 'eh' => '3000',
        'gb' => '0', 'fp' => '1', 'ud' => '0', 'bt' => '800', 'bb' => '2048',
    )), $now, $counter);
    assertPlugin($nfFpOnly['data']['ok'] === '1' && count(json_decode($nfFpOnly['data']['fp'], true)) === 4, 'php fp-only mismatch');
    assertPlugin($nfFpOnly['data']['bn'] === '' || !isset($nfFpOnly['data']['bn']) || $nfFpOnly['data']['bn'] === '[]', 'php fp-only should omit banners');
    $nfOff = callPlugin($node, array('_name' => 'port_scan_flags_off', 'op' => 'plugin_exec', 'plugin_id' => 'net.port_scan', 'plugin_ver' => '1.0.0', 'args' => array(
        'ip' => $netFixture['host'], 'p' => new NoOneBytes($nfPackPorts($nfOpenPorts)), 't' => '800', 'c' => '8', 'eh' => '3000',
        'gb' => 'true', 'fp' => 'yes', 'ud' => 'true',
    )), $now, $counter);
    assertPlugin($nfOff['data']['ok'] === '1' && (!isset($nfOff['data']['bn']) || $nfOff['data']['bn'] === '') && (!isset($nfOff['data']['fp']) || $nfOff['data']['fp'] === '') && (!isset($nfOff['data']['ur']) || $nfOff['data']['ur'] === ''), 'php flags not equal 1 must not enhance: ' . json_encode($nfOff['data']));
    $nfEmpty = callPlugin($node, array('_name' => 'port_scan_udp_empty', 'op' => 'plugin_exec', 'plugin_id' => 'net.port_scan', 'plugin_ver' => '1.0.0', 'args' => array(
        'ip' => $netFixture['host'], 'p' => new NoOneBytes($nfPackPorts(array($netFixture['closed_tcp_port']))), 't' => '500', 'c' => '4', 'eh' => '1500',
        'gb' => '0', 'fp' => '0', 'ud' => '1', 'up' => new NoOneBytes($nfPackPorts(array($netFixture['udp_echo_port']))), 'uh' => '', 'ut' => '300', 'um' => '4096',
    )), $now, $counter);
    $nfEmptyUdp = json_decode($nfEmpty['data']['ur'], true);
    assertPlugin($nfEmpty['data']['ok'] === '1' && $nfEmptyUdp[0]['sent_bytes'] === 0 && $nfEmptyUdp[0]['sent_hex'] === '' && $nfEmptyUdp[0]['status'] === 'responded' && $nfEmptyUdp[0]['response_hex'] === '6563686f3a', 'php empty udp payload mismatch: ' . $nfEmpty['data']['ur']);
    $nfBadHex = callPlugin($node, array('_name' => 'port_scan_udp_badhex', 'op' => 'plugin_exec', 'plugin_id' => 'net.port_scan', 'plugin_ver' => '1.0.0', 'args' => array(
        'ip' => $netFixture['host'], 'p' => new NoOneBytes($nfPackPorts(array($netFixture['closed_tcp_port']))), 't' => '500', 'c' => '4', 'eh' => '1500',
        'gb' => '0', 'fp' => '0', 'ud' => '1', 'up' => new NoOneBytes($nfPackPorts(array($netFixture['udp_echo_port']))), 'uh' => 'zz', 'ut' => '300', 'um' => '4096',
    )), $now, $counter);
    assertPlugin($nfBadHex['data']['ok'] === '0' && $nfBadHex['data']['error_code'] === 'invalid_udp_payload', 'php invalid udp hex mismatch');
    $nfLimit = callPlugin($node, array('_name' => 'port_scan_banner_limit', 'op' => 'plugin_exec', 'plugin_id' => 'net.port_scan', 'plugin_ver' => '1.0.0', 'args' => array(
        'ip' => $netFixture['host'], 'p' => new NoOneBytes($nfPackPorts(array($netFixture['http_banner_port']))), 't' => '500', 'c' => '4', 'eh' => '1500',
        'gb' => '1', 'fp' => '0', 'ud' => '0', 'bt' => '500', 'bb' => '64',
    )), $now, $counter);
    $nfLimitBanners = json_decode($nfLimit['data']['bn'], true);
    assertPlugin($nfLimit['data']['ok'] === '1' && $nfLimitBanners[0]['bytes_read'] === 64 && strlen($nfLimitBanners[0]['raw_hex']) === 128, 'php banner max bytes mismatch: ' . $nfLimit['data']['bn']);

    $nfDnsBase = array('s' => $netFixture['host'], 'sp' => (string) $netFixture['dns_port'], 't' => '2000');
    $nfRecordChecks = array(
        array('A', '10.20.30.40'), array('AAAA', '2001:db8::42'), array('CNAME', 'alias.recon.test'),
        array('NS', 'ns1.recon.test'), array('PTR', 'host.recon.test'), array('MX', 'mail.recon.test'),
        array('TXT', 'v=spf1 include:recon.test -all'), array('SOA', '2026122101'),
        array('SRV', '443 service.recon.test'), array('CAA', 'letsencrypt.org'), array('ANY', '10.20.30.40'),
    );
    foreach ($nfRecordChecks as $rc) {
        $resp = callPlugin($node, array('_name' => 'recon_dns_' . strtolower($rc[0]), 'op' => 'plugin_exec', 'plugin_id' => 'net.recon', 'plugin_ver' => '1.0.0', 'args' => array_merge($nfDnsBase, array('a' => 'dns_query', 'n' => $netFixture['dns_alpha_name'], 'rt' => $rc[0]))), $now, $counter);
        assertPlugin($resp['data']['ok'] === '1' && $resp['data']['b'] === 'php', 'php recon dns ' . $rc[0] . ' failed: ' . json_encode($resp['data']));
        $res = json_decode($resp['data']['result'], true);
        assertPlugin($res['status'] === 'ok' && $res['rcode'] === 0 && count($res['answers']) >= 1, 'php dns ' . $rc[0] . ' result mismatch: ' . $resp['data']['result']);
        $matched = false; foreach ($res['answers'] as $ans) { if (strpos($ans['data'], $rc[1]) !== false) $matched = true; }
        assertPlugin($matched, 'php dns ' . $rc[0] . ' data mismatch');
        if ($rc[0] === 'ANY') { assertPlugin(count($res['answers']) >= 4, 'php dns ANY answer count mismatch'); }
    }
    $truncResp = callPlugin($node, array('_name' => 'recon_dns_truncated', 'op' => 'plugin_exec', 'plugin_id' => 'net.recon', 'plugin_ver' => '1.0.0', 'args' => array_merge($nfDnsBase, array('a' => 'dns_query', 'n' => $netFixture['dns_truncated_name'], 'rt' => 'A'))), $now, $counter);
    $truncRes = json_decode($truncResp['data']['result'], true);
    assertPlugin($truncRes['status'] === 'ok' && $truncRes['truncated'] === false && $truncRes['answers'][0]['data'] === '10.20.30.41', 'php dns tcp fallback mismatch: ' . $truncResp['data']['result']);
    $missingResp = callPlugin($node, array('_name' => 'recon_dns_missing', 'op' => 'plugin_exec', 'plugin_id' => 'net.recon', 'plugin_ver' => '1.0.0', 'args' => array_merge($nfDnsBase, array('a' => 'dns_query', 'n' => $netFixture['dns_missing_name'], 'rt' => 'A'))), $now, $counter);
    $missingRes = json_decode($missingResp['data']['result'], true);
    assertPlugin($missingRes['status'] === 'nxdomain' && $missingRes['rcode'] === 3 && count($missingRes['answers']) === 0, 'php dns nxdomain mismatch');
    $failResp = callPlugin($node, array('_name' => 'recon_dns_fail', 'op' => 'plugin_exec', 'plugin_id' => 'net.recon', 'plugin_ver' => '1.0.0', 'args' => array_merge($nfDnsBase, array('a' => 'dns_query', 'n' => $netFixture['dns_fail_name'], 'rt' => 'A'))), $now, $counter);
    $failRes = json_decode($failResp['data']['result'], true);
    assertPlugin($failRes['status'] === 'servfail' && $failRes['rcode'] === 2, 'php dns servfail mismatch');
    $bulkResp = callPlugin($node, array('_name' => 'recon_dns_bulk_fixture', 'op' => 'plugin_exec', 'plugin_id' => 'net.recon', 'plugin_ver' => '1.0.0', 'args' => array_merge($nfDnsBase, array('a' => 'dns_bulk', 'ns' => json_encode(array($netFixture['dns_alpha_name'], $netFixture['dns_beta_name'], $netFixture['dns_missing_name'])), 'rt' => 'A', 'c' => '4'))), $now, $counter);
    $bulkRes = json_decode($bulkResp['data']['result'], true);
    assertPlugin($bulkRes['total'] === 3 && $bulkRes['resolved'] === 2 && $bulkRes['failed'] === 1, 'php dns bulk counters mismatch: ' . $bulkResp['data']['result']);
    $bulkByName = array(); foreach ($bulkRes['results'] as $item) $bulkByName[$item['name']] = $item;
    assertPlugin($bulkByName[$netFixture['dns_alpha_name']]['status'] === 'ok' && $bulkByName[$netFixture['dns_alpha_name']]['answers'][0]['data'] === $netFixture['dns_alpha_ipv4'], 'php dns bulk alpha mismatch');
    assertPlugin($bulkByName[$netFixture['dns_beta_name']]['status'] === 'ok' && $bulkByName[$netFixture['dns_beta_name']]['answers'][0]['data'] === $netFixture['dns_beta_ipv4'], 'php dns bulk beta mismatch');
    assertPlugin($bulkByName[$netFixture['dns_missing_name']]['status'] === 'nxdomain', 'php dns bulk missing mismatch');
    $systemDnsResp = callPlugin($node, array('_name' => 'recon_dns_system', 'op' => 'plugin_exec', 'plugin_id' => 'net.recon', 'plugin_ver' => '1.0.0', 'args' => array('a' => 'dns_query', 'n' => 'localhost', 'rt' => 'A', 'rm' => 'system', 't' => '1000')), $now, $counter);
    $systemDnsRes = json_decode($systemDnsResp['data']['result'], true);
    assertPlugin($systemDnsRes['resolver_mode'] === 'system' && $systemDnsRes['method'] === 'system_resolver', 'php dns system mode mismatch: ' . $systemDnsResp['data']['result']);
    assertPlugin($systemDnsRes['server'] === '' && $systemDnsRes['server_port'] === 0 && $systemDnsRes['status'] === 'ok', 'php dns system metadata mismatch');
    assertPlugin(is_array($systemDnsRes['addresses']) && count($systemDnsRes['addresses']) > 0 && $systemDnsRes['address_count'] === count($systemDnsRes['addresses']), 'php dns system addresses mismatch');
    $systemBulkResp = callPlugin($node, array('_name' => 'recon_dns_bulk_system', 'op' => 'plugin_exec', 'plugin_id' => 'net.recon', 'plugin_ver' => '1.0.0', 'args' => array('a' => 'dns_bulk', 'ns' => json_encode(array('localhost')), 'rt' => 'A', 'rm' => 'system', 'c' => '1', 't' => '1000')), $now, $counter);
    $systemBulkRes = json_decode($systemBulkResp['data']['result'], true);
    assertPlugin($systemBulkRes['resolver_mode'] === 'system' && $systemBulkRes['method'] === 'system_resolver' && $systemBulkRes['server'] === '' && $systemBulkRes['server_port'] === 0, 'php dns bulk system metadata mismatch');
    assertPlugin($systemBulkRes['total'] === 1 && $systemBulkRes['resolved'] === 1 && $systemBulkRes['results'][0]['address_count'] > 0, 'php dns bulk system result mismatch');
    $udpEchoResp = callPlugin($node, array('_name' => 'recon_udp_echo', 'op' => 'plugin_exec', 'plugin_id' => 'net.recon', 'plugin_ver' => '1.0.0', 'args' => array('a' => 'udp_probe', 'h' => $netFixture['host'], 'p' => $netFixture['udp_echo_port'], 'ph' => '68656c6c6f', 't' => '800', 'm' => '4096')), $now, $counter);
    $udpEchoRes = json_decode($udpEchoResp['data']['result'], true);
    assertPlugin($udpEchoRes['status'] === 'responded' && $udpEchoRes['response_hex'] === '6563686f3a68656c6c6f' && $udpEchoRes['response_text'] === 'echo:hello', 'php recon udp echo mismatch');
    $udpEmptyResp = callPlugin($node, array('_name' => 'recon_udp_empty', 'op' => 'plugin_exec', 'plugin_id' => 'net.recon', 'plugin_ver' => '1.0.0', 'args' => array('a' => 'udp_probe', 'h' => $netFixture['host'], 'p' => $netFixture['udp_echo_port'], 'ph' => '', 't' => '800', 'm' => '4096')), $now, $counter);
    $udpEmptyRes = json_decode($udpEmptyResp['data']['result'], true);
    assertPlugin($udpEmptyRes['status'] === 'responded' && $udpEmptyRes['sent_bytes'] === 0 && $udpEmptyRes['response_hex'] === '6563686f3a', 'php recon udp empty mismatch');
    $udpSilentResp = callPlugin($node, array('_name' => 'recon_udp_silent', 'op' => 'plugin_exec', 'plugin_id' => 'net.recon', 'plugin_ver' => '1.0.0', 'args' => array('a' => 'udp_probe', 'h' => $netFixture['host'], 'p' => $netFixture['udp_silent_port'], 'ph' => '68656c6c6f', 't' => '200', 'm' => '4096')), $now, $counter);
    $udpSilentRes = json_decode($udpSilentResp['data']['result'], true);
    assertPlugin($udpSilentRes['status'] === 'no_response' && $udpSilentRes['error_code'] === 'timeout', 'php recon udp silent mismatch');
    $udpSentResp = callPlugin($node, array('_name' => 'recon_udp_sent', 'op' => 'plugin_exec', 'plugin_id' => 'net.recon', 'plugin_ver' => '1.0.0', 'args' => array('a' => 'udp_probe', 'h' => $netFixture['host'], 'p' => $netFixture['udp_echo_port'], 'ph' => '68656c6c6f', 'er' => '0', 't' => '800', 'm' => '4096')), $now, $counter);
    $udpSentRes = json_decode($udpSentResp['data']['result'], true);
    assertPlugin($udpSentRes['status'] === 'sent' && $udpSentRes['expect_response'] === false && $udpSentRes['response_received'] === false && $udpSentRes['response_bytes'] === 0, 'php recon udp fire-and-forget mismatch');
    $tcpResp = callPlugin($node, array('_name' => 'recon_tcp', 'op' => 'plugin_exec', 'plugin_id' => 'net.recon', 'plugin_ver' => '1.0.0', 'args' => array('a' => 'tcp_probe', 'h' => $netFixture['host'], 'p' => $netFixture['http_banner_port'], 't' => '2000', 'm' => '4096')), $now, $counter);
    $tcpRes = json_decode($tcpResp['data']['result'], true);
    assertPlugin($tcpRes['status'] === 'connected' && $tcpRes['reachable'] === true && $tcpRes['connected'] === true && $tcpRes['read_response'] === true, 'php recon tcp connection mismatch: ' . $tcpResp['data']['result']);
    assertPlugin(strpos($tcpRes['response_text'], 'HTTP/1.1 200 OK') !== false, 'php recon tcp response mismatch');
    $icmpResp = callPlugin($node, array('_name' => 'recon_icmp', 'op' => 'plugin_exec', 'plugin_id' => 'net.recon', 'plugin_ver' => '1.0.0', 'args' => array('a' => 'icmp_probe', 'h' => '127.0.0.1', 't' => '1000')), $now, $counter);
    $icmpRes = json_decode($icmpResp['data']['result'], true);
    assertPlugin($icmpRes['action'] === 'icmp_probe' && $icmpRes['host'] === '127.0.0.1' && is_bool($icmpRes['reachable']), 'php recon icmp result mismatch: ' . $icmpResp['data']['result']);
    assertPlugin(is_string($icmpRes['status']) && $icmpRes['status'] !== '' && is_string($icmpRes['method']) && $icmpRes['method'] !== '' && $icmpRes['output_truncated'] === false, 'php recon icmp metadata mismatch');
    $smbResp = callPlugin($node, array('_name' => 'recon_smb', 'op' => 'plugin_exec', 'plugin_id' => 'net.recon', 'plugin_ver' => '1.0.0', 'args' => array('a' => 'smb_probe', 'h' => $netFixture['host'], 'p' => $netFixture['smb_port'], 't' => '2000')), $now, $counter);
    $smbRes = json_decode($smbResp['data']['result'], true);
    assertPlugin($smbRes['status'] === 'ok' && $smbRes['dialect'] === $netFixture['smb2_dialect'] && $smbRes['dialect_id'] === 0x0302 && $smbRes['signing_enabled'] === true && $smbRes['signing_required'] === false, 'php smb2 probe mismatch: ' . $smbResp['data']['result']);
    assertPlugin(strtoupper($smbRes['server_guid']) === strtoupper($netFixture['smb2_server_guid']) && $smbRes['security_blob_hex'] === bin2hex($netFixture['smb2_security']), 'php smb2 metadata mismatch');
    $smb1Resp = callPlugin($node, array('_name' => 'recon_smb1', 'op' => 'plugin_exec', 'plugin_id' => 'net.recon', 'plugin_ver' => '1.0.0', 'args' => array('a' => 'smb_probe', 'h' => $netFixture['host'], 'p' => $netFixture['smb1_port'], 't' => '2000')), $now, $counter);
    $smb1Res = json_decode($smb1Resp['data']['result'], true);
    assertPlugin($smb1Res['status'] === 'ok' && $smb1Res['smb_version'] === 'SMB1' && $smb1Res['dialect'] === 'NT LM 0.12', 'php smb1 fallback mismatch');
    $nbResp = callPlugin($node, array('_name' => 'recon_netbios', 'op' => 'plugin_exec', 'plugin_id' => 'net.recon', 'plugin_ver' => '1.0.0', 'args' => array('a' => 'netbios_probe', 'h' => $netFixture['host'], 'p' => $netFixture['netbios_port'], 't' => '1500')), $now, $counter);
    $nbRes = json_decode($nbResp['data']['result'], true);
    assertPlugin($nbRes['status'] === 'ok' && $nbRes['netbios_name'] === $netFixture['netbios_name'] && $nbRes['workgroup'] === $netFixture['netbios_workgroup'] && $nbRes['mac_address'] === $netFixture['netbios_mac'] && $nbRes['name_count'] === 2, 'php netbios probe mismatch: ' . $nbResp['data']['result']);
    $nbGroupOk = false; foreach ($nbRes['names'] as $nn) { if ($nn['name'] === $netFixture['netbios_workgroup'] && $nn['group'] === true && $nn['flags'] === 0x8400) $nbGroupOk = true; }
    assertPlugin($nbGroupOk, 'php netbios group flags mismatch: ' . $nbResp['data']['result']);
    $oxidResp = callPlugin($node, array('_name' => 'recon_oxid', 'op' => 'plugin_exec', 'plugin_id' => 'net.recon', 'plugin_ver' => '1.0.0', 'args' => array('a' => 'oxid_probe', 'h' => $netFixture['host'], 'p' => $netFixture['oxid_port'], 't' => '2000')), $now, $counter);
    $oxidRes = json_decode($oxidResp['data']['result'], true);
    assertPlugin($oxidRes['status'] === 'ok' && $oxidRes['binding_ack_result'] === 0 && $oxidRes['server_alive'] === true && $oxidRes['endpoint'] === $netFixture['oxid_endpoint'], 'php oxid probe mismatch: ' . $oxidResp['data']['result']);
    $ms17vResp = callPlugin($node, array('_name' => 'recon_ms17_vuln', 'op' => 'plugin_exec', 'plugin_id' => 'net.recon', 'plugin_ver' => '1.0.0', 'args' => array('a' => 'ms17_probe', 'h' => $netFixture['host'], 'p' => $netFixture['ms17_vuln_port'], 't' => '4000')), $now, $counter);
    $ms17vRes = json_decode($ms17vResp['data']['result'], true);
    assertPlugin($ms17vRes['status'] === 'vulnerable' && $ms17vRes['vulnerable'] === true && $ms17vRes['access_denied'] === false && $ms17vRes['smb1_negotiated'] === true && $ms17vRes['session_setup'] === true && $ms17vRes['tree_connect'] === true && $ms17vRes['pipe_probe_sent'] === true, 'php ms17 vulnerable mismatch: ' . $ms17vResp['data']['result']);
    $ms17pResp = callPlugin($node, array('_name' => 'recon_ms17_patched', 'op' => 'plugin_exec', 'plugin_id' => 'net.recon', 'plugin_ver' => '1.0.0', 'args' => array('a' => 'ms17_probe', 'h' => $netFixture['host'], 'p' => $netFixture['ms17_patched_port'], 't' => '4000')), $now, $counter);
    $ms17pRes = json_decode($ms17pResp['data']['result'], true);
    assertPlugin($ms17pRes['status'] === 'patched' && $ms17pRes['vulnerable'] === false && $ms17pRes['access_denied'] === true, 'php ms17 patched mismatch: ' . $ms17pResp['data']['result']);
}
callPlugin($node, array('_name' => 'recon_unload', 'op' => 'plugin_unload', 'plugin_id' => 'net.recon'), $now, $counter);
$eph = new NoOneConnector(pack('H*', $k['psk_hex']), pack('H*', $k['site_base_id_hex']), 0, null, 'ephemeral');
$inline = callPlugin($eph, array('_name' => 'inline_fs', 'op' => 'plugin_exec', 'plugin_id' => 'fs.manager', 'plugin_ver' => '1.1.0', 'payload' => new NoOneBytes($fs), 'cache' => false, 'args' => array('action' => 'read', 'path' => $path, 'offset' => 0, 'limit' => 64)), $now, $counter);
assertPlugin($inline['cache_hit'] === '0' && $inline['data']['content']->data === $content, 'inline execution failed');
$listed = callPlugin($eph, array('_name' => 'inline_list', 'op' => 'plugin_list'), $now, $counter);
assertPlugin((int) $listed['cache_count'] === 0 && $listed['cache_mode'] === 'none', 'inline plugin was cached');
$installed = function ($action, $args) {
    if ($action === 'close') return array();
    return array('data' => json_encode(array('runtime' => array('language' => 'php'), 'args' => $args)), 'installed' => true);
};
$installedNode = new NoOneConnector(pack('H*', $k['psk_hex']), pack('H*', $k['site_base_id_hex']), 0, $installed, 'ephemeral');
$installedResult = callPlugin($installedNode, array('_name' => 'installed_diag', 'op' => 'plugin_exec', 'plugin_id' => 'diag.sys_info', 'plugin_ver' => '1.0.0', 'payload' => new NoOneBytes($fs), 'cache' => true, 'args' => array('options' => array('scope' => 'custom'))), $now, $counter);
assertPlugin($installedResult['data']['installed'] === true && $installedResult['cache_hit'] === '0', 'installed diagnostic path mismatch');
$installedResult = callPlugin($installedNode, array('_name' => 'installed_env', 'op' => 'api.call', 'method' => 'sys.env_probe', 'args' => array('options' => array('scope' => 'basic'))), $now, $counter);
assertPlugin($installedResult['data']['installed'] === true, 'installed sys.env_probe path mismatch');
if (defined('PHP_VERSION_ID') && PHP_VERSION_ID >= 80000 && DIRECTORY_SEPARATOR === '/') {
    $osTag = (defined('PHP_OS_FAMILY') && PHP_OS_FAMILY === 'Linux') ? 'linux' : 'unix';
    $php8Node = new NoOneConnector(pack('H*', $k['psk_hex']), pack('H*', $k['site_base_id_hex']), 0, null, 'process_mem');
    $fs8 = file_get_contents($plugins . 'fs_manager/php/fs_manager_php8_unix.php');
    $cmd8 = file_get_contents($plugins . 'cmd_exec/php/cmd_exec_php8_unix.php');
    $pn8 = file_get_contents($plugins . 'proc_net/php/proc_net_php8_' . $osTag . '.php');
    $rFs8 = callPlugin($php8Node, array('_name' => 'php8_fs_read', 'op' => 'plugin_exec', 'plugin_id' => 'fs.manager', 'plugin_ver' => '1.1.0', 'payload' => new NoOneBytes($fs8), 'cache' => true, 'args' => array('action' => 'read', 'path' => $path, 'offset' => 0, 'limit' => 64)), $now, $counter);
    assertPlugin($rFs8['data']['content']->data === $content, 'php8 fs_manager read mismatch');
    $php8Copy = $dir . '/php8_copy.dat';
    $rFs8Copy = callPlugin($php8Node, array('_name' => 'php8_fs_copy', 'op' => 'plugin_exec', 'plugin_id' => 'fs.manager', 'plugin_ver' => '1.1.0', 'args' => array('action' => 'copy', 'path' => $path, 'new_path' => $php8Copy, 'overwrite' => '0', 'allowed_roots' => $dir)), $now, $counter);
    assertPlugin($rFs8Copy['data']['ok'] === '1' && file_get_contents($php8Copy) === $content, 'php8 fs_manager copy mismatch');
    @unlink($php8Copy);
    $php8Upl = $dir . '/php8_v14.bin';
    $php8UplId = 'php8-v14-' . getmypid();
    $rFs8Probe = callPlugin($php8Node, array('_name' => 'php8_fs_v14_probe', 'op' => 'plugin_exec', 'plugin_id' => 'fs.manager', 'plugin_ver' => '1.1.0', 'args' => array('action' => 'upload', 'upload_id' => $php8UplId, 'path' => $php8Upl, 'probe' => '1', 'staging_mode' => 'target_dir', 'allowed_roots' => $dir)), $now, $counter);
    assertPlugin($rFs8Probe['data']['ok'] === '1' && $rFs8Probe['data']['node_id'] === $phpNodeId, 'php8 fs_manager v1.4 node_id mismatch');
    $rFs8Mismatch = callPlugin($php8Node, array('_name' => 'php8_fs_v14_mismatch', 'op' => 'plugin_exec', 'plugin_id' => 'fs.manager', 'plugin_ver' => '1.1.0', 'args' => array('action' => 'upload', 'upload_id' => $php8UplId, 'path' => $php8Upl, 'offset' => 0, 'is_last' => '1', 'staging_mode' => 'target_dir', 'expected_node_id' => $wrongNodeId, 'chunk' => new NoOneBytes('x'), 'allowed_roots' => $dir)), $now, $counter);
    assertPlugin($rFs8Mismatch['data']['ok'] === '0' && $rFs8Mismatch['data']['error_code'] === 'node_mismatch', 'php8 fs_manager v1.4 node_mismatch expected');
    $rFs8BadChunk = callPlugin($php8Node, array('_name' => 'php8_fs_v14_bad_md5', 'op' => 'plugin_exec', 'plugin_id' => 'fs.manager', 'plugin_ver' => '1.1.0', 'args' => array('action' => 'upload', 'upload_id' => $php8UplId, 'path' => $php8Upl, 'offset' => 0, 'is_last' => '1', 'staging_mode' => 'target_dir', 'expected_node_id' => $phpNodeId, 'chunk' => new NoOneBytes('php8-data'), 'chunk_md5' => str_repeat('f', 32), 'allowed_roots' => $dir)), $now, $counter);
    assertPlugin($rFs8BadChunk['data']['ok'] === '0' && $rFs8BadChunk['data']['error_code'] === 'chunk_corrupted', 'php8 fs_manager v1.4 chunk_corrupted expected');
    $rFs8Upl = callPlugin($php8Node, array('_name' => 'php8_fs_v14_upl', 'op' => 'plugin_exec', 'plugin_id' => 'fs.manager', 'plugin_ver' => '1.1.0', 'args' => array('action' => 'upload', 'upload_id' => $php8UplId, 'path' => $php8Upl, 'offset' => 0, 'is_last' => '1', 'staging_mode' => 'target_dir', 'expected_node_id' => $phpNodeId, 'chunk' => new NoOneBytes('php8-data'), 'chunk_len' => '9', 'chunk_md5' => md5('php8-data'), 'mtime' => (string) $targetMtime, 'allowed_roots' => $dir)), $now, $counter);
    assertPlugin($rFs8Upl['data']['ok'] === '1' && $rFs8Upl['data']['node_id'] === $phpNodeId && $rFs8Upl['data']['mtime'] === (string) $targetMtime && file_get_contents($php8Upl) === 'php8-data', 'php8 fs_manager v1.4 upload failed');
    $rFs8Dl = callPlugin($php8Node, array('_name' => 'php8_fs_v14_dl', 'op' => 'plugin_exec', 'plugin_id' => 'fs.manager', 'plugin_ver' => '1.1.0', 'args' => array('action' => 'download', 'path' => $php8Upl, 'offset' => 0, 'chunk_size' => 64, 'with_chunk_md5' => '1', 'allowed_roots' => $dir)), $now, $counter);
    assertPlugin($rFs8Dl['data']['ok'] === '1' && $rFs8Dl['data']['chunk_len'] === '9' && $rFs8Dl['data']['chunk_md5'] === md5('php8-data'), 'php8 fs_manager v1.4 download mismatch');
    @unlink($php8Upl);
    $rCmd8 = callPlugin($php8Node, array('_name' => 'php8_cmd', 'op' => 'plugin_exec', 'plugin_id' => 'cmd.exec', 'plugin_ver' => '1.0.0', 'payload' => new NoOneBytes($cmd8), 'cache' => true, 'args' => array('cmd' => 'printf php8-ok', 'cwd' => $dir, 'timeout_ms' => 2000)), $now, $counter);
    assertPlugin($rCmd8['data']['ok'] === '1' && $rCmd8['data']['stdout'] === 'php8-ok', 'php8 cmd_exec mismatch');
    $rPn8 = callPlugin($php8Node, array('_name' => 'php8_proc_net', 'op' => 'plugin_exec', 'plugin_id' => 'sys.proc_net', 'plugin_ver' => '1.0.0', 'payload' => new NoOneBytes($pn8), 'cache' => false, 'args' => array('m' => 'proc')), $now, $counter);
    assertPlugin($rPn8['data']['ok'] === '1' && isset($rPn8['data']['p']), 'php8 proc_net mismatch');

    $probeSock = stream_socket_server('tcp://127.0.0.1:0', $he, $hes);
    $probeName = stream_socket_get_name($probeSock, false);
    $httpPort = (int) substr($probeName, strrpos($probeName, ':') + 1);
    fclose($probeSock);
    $routerPath = $dir . '/echo_router.php';
    file_put_contents($routerPath, '<?php header("Content-Type: application/json"); header("X-Echo-Method: " . $_SERVER["REQUEST_METHOD"]); echo json_encode(array("method" => $_SERVER["REQUEST_METHOD"], "body" => file_get_contents("php://input")));');
    $srvProc = proc_open(array(PHP_BINARY, '-S', '127.0.0.1:' . $httpPort, $routerPath), array(0 => array('pipe', 'r'), 1 => array('pipe', 'w'), 2 => array('pipe', 'w')), $srvPipes);
    try {
        for ($w = 0; $w < 40; $w++) {
            $c = @fsockopen('127.0.0.1', $httpPort, $ce, $ces, 0.1);
            if ($c !== false) { fclose($c); break; }
            usleep(50000);
        }
        $hr53 = file_get_contents($plugins . 'http_repeater/php/http_repeater.php');
        $rHr53 = callPlugin($node, array('_name' => 'php53_http_repeater', 'op' => 'plugin_exec', 'plugin_id' => 'net.http_repeater', 'plugin_ver' => '1.0.0', 'payload' => new NoOneBytes($hr53), 'cache' => false, 'args' => array('m' => 'PATCH', 'u' => 'http://127.0.0.1:' . $httpPort . '/echo', 'h' => "Content-Type: application/json\r\n", 'b' => new NoOneBytes('{"hello":"php53"}'), 't' => 5000)), $now, $counter);
        assertPlugin($rHr53['data']['ok'] === '1' && $rHr53['data']['sc'] === '200' && strpos($rHr53['data']['rb']->data, 'php53') !== false, 'php53 http_repeater mismatch');
    } finally {
        if (is_resource($srvProc)) {
            @proc_terminate($srvProc);
            foreach ($srvPipes as $pp) @fclose($pp);
            @proc_close($srvProc);
        }
        @unlink($routerPath);
    }
}
$decodeDbResp = function ($data) {
    $raw = is_object($data['rj']) && isset($data['rj']->data) ? $data['rj']->data : (string) $data['rj'];
    if (isset($data['z']) && $data['z'] === 'g') {
        $raw = gzdecode($raw);
        assertPlugin($raw !== false, 'db.manager gzip decode failed');
    }
    if (isset($data['sz'])) {
        assertPlugin(strlen($raw) === (int) $data['sz'], 'db.manager sz mismatch');
    }
    $decoded = json_decode($raw, true);
    assertPlugin(is_array($decoded), 'db.manager JSON decode failed');
    return $decoded;
};
$dbHello = callPlugin($node, array('_name' => 'db_hello', 'op' => 'plugin_exec', 'plugin_id' => 'db.manager', 'plugin_ver' => '1.0.0', 'payload' => new NoOneBytes($dbManager), 'sha256' => new NoOneBytes(hash('sha256', $dbManager, true)), 'cache' => true, 'args' => array('a' => 'hello')), $now, $counter);
assertPlugin($dbHello['data']['ok'] === '1' && $dbHello['data']['mode'] === 'stateless', 'php db.manager hello status mismatch');
$dbHelloObj = $decodeDbResp($dbHello['data']);
assertPlugin($dbHelloObj['kind'] === 'hello' && $dbHelloObj['runtime']['language'] === 'php', 'php db.manager hello payload mismatch');

$dbDrivers = callPlugin($node, array('_name' => 'db_drivers', 'op' => 'plugin_exec', 'plugin_id' => 'db.manager', 'plugin_ver' => '1.0.0', 'args' => array('a' => 'drivers')), $now, $counter);
assertPlugin($dbDrivers['data']['ok'] === '1', 'php db.manager drivers failed');
if (function_exists('gzencode') && (int) $dbDrivers['data']['sz'] > 512) {
    assertPlugin($dbDrivers['data']['z'] === 'g', 'php db.manager drivers expected gzip');
}
$dbDriversObj = $decodeDbResp($dbDrivers['data']);
assertPlugin($dbDriversObj['kind'] === 'drivers', 'php db.manager drivers kind mismatch');

$dbUnknown = callPlugin($node, array('_name' => 'db_unknown_action', 'op' => 'plugin_exec', 'plugin_id' => 'db.manager', 'plugin_ver' => '1.0.0', 'args' => array('a' => 'unknown_action')), $now, $counter);
assertPlugin($dbUnknown['data']['ok'] === '0' && $dbUnknown['data']['error_code'] === 'invalid_argument', 'php db.manager unknown action mismatch');

$dbMissing = callPlugin($node, array('_name' => 'db_driver_missing', 'op' => 'plugin_exec', 'plugin_id' => 'db.manager', 'plugin_ver' => '1.0.0', 'args' => array('a' => 'test', 'c' => array('engine' => 'oracle', 'driver' => 'nonexistent_driver', 'host' => '127.0.0.1'))), $now, $counter);
assertPlugin($dbMissing['data']['ok'] === '0' && $dbMissing['data']['error_code'] === 'driver_missing', 'php db.manager missing driver mismatch: ' . json_encode($dbMissing['data']));

$sqliteFile = $dir . '/interop.sqlite';
if (extension_loaded('pdo_sqlite') || extension_loaded('sqlite3')) {
    $sqliteSpec = array('engine' => 'sqlite', 'database' => $sqliteFile);
    $dbInit = callPlugin($node, array('_name' => 'db_sqlite_init', 'op' => 'plugin_exec', 'plugin_id' => 'db.manager', 'plugin_ver' => '1.0.0', 'args' => array('a' => 'exec', 'c' => $sqliteSpec, 'atomic' => true, 'st' => array('CREATE TABLE items (id INTEGER PRIMARY KEY, label TEXT, big_val TEXT, bin_val BLOB, note TEXT)'))), $now, $counter);
    assertPlugin($dbInit['data']['ok'] === '1', 'php sqlite init failed: ' . json_encode($dbInit['data']));

    $binBytes = "\x00\x01\x02\xfe\xff";
    $dbIns1 = callPlugin($node, array('_name' => 'db_sqlite_ins1', 'op' => 'plugin_exec', 'plugin_id' => 'db.manager', 'plugin_ver' => '1.0.0', 'args' => array('a' => 'exec', 'c' => $sqliteSpec, 'q' => 'INSERT INTO items (id, label, big_val, bin_val, note) VALUES (?, ?, ?, ?, ?)', 'p' => array(array('k' => 'int', 'v' => 1), array('k' => 'null'), array('k' => 'string', 'v' => '9007199254740993'), array('k' => 'binary', 'v' => base64_encode($binBytes)), array('k' => 'string', 'v' => '中文🚀')))), $now, $counter);
    assertPlugin($dbIns1['data']['ok'] === '1', 'php sqlite param insert 1 failed');

    $dbIns2 = callPlugin($node, array('_name' => 'db_sqlite_ins2', 'op' => 'plugin_exec', 'plugin_id' => 'db.manager', 'plugin_ver' => '1.0.0', 'args' => array('a' => 'exec', 'c' => $sqliteSpec, 'q' => 'INSERT INTO items (id, label, big_val, bin_val, note) VALUES (?, ?, ?, ?, ?)', 'p' => array(array('k' => 'int', 'v' => 2), array('k' => 'string', 'v' => 'NULL'), array('k' => 'string', 'v' => '9007199254740993'), array('k' => 'binary', 'v' => base64_encode($binBytes)), array('k' => 'string', 'v' => 'pad-' . str_repeat('z', 600) . '-中文🚀')))), $now, $counter);
    assertPlugin($dbIns2['data']['ok'] === '1', 'php sqlite param insert 2 failed');

    $dbQuery = callPlugin($node, array('_name' => 'db_sqlite_query', 'op' => 'plugin_exec', 'plugin_id' => 'db.manager', 'plugin_ver' => '1.0.0', 'args' => array('a' => 'query', 'c' => $sqliteSpec, 'q' => 'SELECT id, label, big_val, bin_val, note FROM items ORDER BY id')), $now, $counter);
    assertPlugin($dbQuery['data']['ok'] === '1', 'php sqlite query failed');
    if (function_exists('gzencode')) {
        assertPlugin($dbQuery['data']['z'] === 'g', 'php sqlite large query expected gzip');
    }
    $qObj = $decodeDbResp($dbQuery['data']);
    assertPlugin(count($qObj['rows']) === 2, 'php sqlite row count mismatch');
    assertPlugin($qObj['rows'][0][1] === null, 'php sqlite SQL NULL must be null');
    assertPlugin($qObj['rows'][1][1] === 'NULL', 'php sqlite literal NULL must be string NULL');
    assertPlugin((string) $qObj['rows'][0][2] === '9007199254740993', 'php sqlite BigInt mismatch');
    assertPlugin(is_array($qObj['rows'][0][3]) && base64_decode($qObj['rows'][0][3]['$bin']) === $binBytes, 'php sqlite $bin mismatch');
    assertPlugin($qObj['rows'][0][4] === '中文🚀', 'php sqlite Unicode mismatch');

    $dbRollback = callPlugin($node, array('_name' => 'db_sqlite_rollback', 'op' => 'plugin_exec', 'plugin_id' => 'db.manager', 'plugin_ver' => '1.0.0', 'args' => array('a' => 'exec', 'c' => $sqliteSpec, 'q' => 'UPDATE items SET note = ?', 'p' => array(array('k' => 'string', 'v' => 'should-rollback')), 'min_aff' => 1, 'max_aff' => 1)), $now, $counter);
    assertPlugin($dbRollback['data']['ok'] === '0' && $dbRollback['data']['error_code'] === 'constraint_violation', 'php sqlite min_aff/max_aff expected constraint_violation');

    $dbVerify = callPlugin($node, array('_name' => 'db_sqlite_verify_rb', 'op' => 'plugin_exec', 'plugin_id' => 'db.manager', 'plugin_ver' => '1.0.0', 'args' => array('a' => 'query', 'c' => $sqliteSpec, 'q' => 'SELECT note FROM items WHERE id = 1')), $now, $counter);
    $vObj = $decodeDbResp($dbVerify['data']);
    assertPlugin($vObj['rows'][0][0] === '中文🚀', 'php sqlite rollback did not preserve row');
    @unlink($sqliteFile);
}
$dbClose = callPlugin($node, array('_name' => 'db_close', 'op' => 'plugin_exec', 'plugin_id' => 'db.manager', 'plugin_ver' => '1.0.0', 'args' => array('a' => 'close')), $now, $counter);
assertPlugin($dbClose['data']['ok'] === '1', 'php db.manager close failed');
callPlugin($node, array('_name' => 'db_unload', 'op' => 'plugin_unload', 'plugin_id' => 'db.manager'), $now, $counter);

$envFile = $dir . '/.env';
file_put_contents($envFile, "DATABASE_URL=postgres://interop_user:interopPlainPass!@127.0.0.1:5432/interop_db\n");
$dbInsp = callPlugin($node, array('_name' => 'db_inspector', 'op' => 'plugin_exec', 'plugin_id' => 'db.inspector', 'plugin_ver' => '1.0.0', 'payload' => new NoOneBytes($dbInspector), 'sha256' => new NoOneBytes(hash('sha256', $dbInspector, true)), 'cache' => true, 'args' => array('a' => 'inspect', 'roots' => array($dir))), $now, $counter);
assertPlugin($dbInsp['data']['ok'] === '1' || $dbInsp['data']['ok'] === true, 'php db.inspector failed');
if (isset($dbInsp['data']['rj'])) {
    $dbInspObj = $decodeDbResp($dbInsp['data']);
    $dbInspRaw = json_encode($dbInspObj);
} else {
    $dRaw = is_object($dbInsp['data']['d']) && isset($dbInsp['data']['d']->data) ? $dbInsp['data']['d']->data : (string) $dbInsp['data']['d'];
    if (substr($dRaw, 0, 5) === 'gz64:') {
        $dRaw = gzdecode(base64_decode(trim(substr($dRaw, 5))));
    }
    $dbInspRaw = $dRaw;
    $dbInspObj = json_decode($dRaw, true);
}
assertPlugin(is_array($dbInspObj) && $dbInspObj['kind'] === 'site_db_inspection' && $dbInspObj['runtime']['language'] === 'php', 'php db.inspector payload mismatch');
assertPlugin(strpos($dbInspRaw, 'interopPlainPass!') !== false, 'php db.inspector omitted plaintext credential');
callPlugin($node, array('_name' => 'db_inspector_unload', 'op' => 'plugin_unload', 'plugin_id' => 'db.inspector'), $now, $counter);

$packZip = $dir . '/php_interop_bundle.zip';
$packRes = callPlugin($node, array('_name' => 'archive_pack', 'op' => 'plugin_exec', 'plugin_id' => 'archive.pack', 'plugin_ver' => '1.0.0', 'payload' => new NoOneBytes($archivePack), 'sha256' => new NoOneBytes(hash('sha256', $archivePack, true)), 'cache' => true, 'args' => array('action' => 'compress', 'paths' => $path, 'output' => $packZip, 'format' => 'zip', 'level' => '6', 'overwrite' => '0', 'include_root' => '1', 'allowed_roots' => $dir)), $now, $counter);
assertPlugin($packRes['data']['ok'] === '1', 'php archive.pack failed: ' . json_encode($packRes['data']));
assertPlugin($packRes['data']['files'] === '1', 'php archive.pack file count mismatch');
assertPlugin(file_exists($packZip), 'php archive.pack zip missing');
$zipRaw = file_get_contents($packZip);
assertPlugin(substr($zipRaw, 0, 4) === "PK\x03\x04", 'php archive.pack invalid PKZIP signature');
assertPlugin(strpos($zipRaw, 'binary.dat') !== false, 'php archive.pack missing binary.dat entry');
assertPlugin($packRes['data']['sha256'] === hash('sha256', $zipRaw), 'php archive.pack sha256 mismatch');
$packDup = callPlugin($node, array('_name' => 'archive_pack_exists', 'op' => 'plugin_exec', 'plugin_id' => 'archive.pack', 'plugin_ver' => '1.0.0', 'args' => array('action' => 'compress', 'paths' => $path, 'output' => $packZip, 'overwrite' => '0', 'allowed_roots' => $dir)), $now, $counter);
assertPlugin($packDup['data']['ok'] === '0' && $packDup['data']['error_code'] === 'output_exists', 'php archive.pack overwrite=0 expected output_exists');

$listZip = callPlugin($node, array('_name' => 'archive_pack_list', 'op' => 'plugin_exec', 'plugin_id' => 'archive.pack', 'plugin_ver' => '1.0.0', 'args' => array('action' => 'list', 'archive' => $packZip, 'allowed_roots' => $dir)), $now, $counter);
assertPlugin($listZip['data']['ok'] === '1' && $listZip['data']['safe'] === '1' && $listZip['data']['files'] === '1', 'php archive.pack list mismatch: ' . json_encode($listZip['data']));
$extractDir = $dir . '/php_extract';
$extZip = callPlugin($node, array('_name' => 'archive_pack_extract', 'op' => 'plugin_exec', 'plugin_id' => 'archive.pack', 'plugin_ver' => '1.0.0', 'args' => array('action' => 'extract', 'archive' => $packZip, 'output' => $extractDir, 'overwrite' => '0', 'allowed_roots' => $dir)), $now, $counter);
assertPlugin($extZip['data']['ok'] === '1' && $extZip['data']['files'] === '1', 'php archive.pack extract failed: ' . json_encode($extZip['data']));
assertPlugin(file_get_contents($extractDir . '/binary.dat') === $content, 'php archive.pack extracted content mismatch');
$extDup = callPlugin($node, array('_name' => 'archive_pack_extract_dup', 'op' => 'plugin_exec', 'plugin_id' => 'archive.pack', 'plugin_ver' => '1.0.0', 'args' => array('action' => 'extract', 'archive' => $packZip, 'output' => $extractDir, 'overwrite' => '0', 'allowed_roots' => $dir)), $now, $counter);
assertPlugin($extDup['data']['ok'] === '0' && $extDup['data']['error_code'] === 'already_exists', 'php archive.pack extract overwrite=0 expected already_exists');
$extOver = callPlugin($node, array('_name' => 'archive_pack_extract_over', 'op' => 'plugin_exec', 'plugin_id' => 'archive.pack', 'plugin_ver' => '1.0.0', 'args' => array('action' => 'extract', 'archive' => $packZip, 'output' => $extractDir, 'overwrite' => '1', 'allowed_roots' => $dir)), $now, $counter);
assertPlugin($extOver['data']['ok'] === '1', 'php archive.pack extract overwrite=1 failed');
@unlink($extractDir . '/binary.dat'); @rmdir($extractDir);

$outListDenied = callPlugin($node, array('_name' => 'archive_list_denied', 'op' => 'plugin_exec', 'plugin_id' => 'archive.pack', 'plugin_ver' => '1.0.0', 'args' => array('action' => 'list', 'archive' => '/noone-outside-php/denied.zip', 'allowed_roots' => $dir)), $now, $counter);
assertPlugin($outListDenied['data']['ok'] === '0' && $outListDenied['data']['error_code'] === 'permission_denied', 'php archive.pack list outside allowed_roots expected permission_denied');
$outExtDenied = callPlugin($node, array('_name' => 'archive_extract_denied', 'op' => 'plugin_exec', 'plugin_id' => 'archive.pack', 'plugin_ver' => '1.0.0', 'args' => array('action' => 'extract', 'archive' => $packZip, 'output' => '/noone-outside-php/out', 'allowed_roots' => $dir)), $now, $counter);
assertPlugin($outExtDenied['data']['ok'] === '0' && $outExtDenied['data']['error_code'] === 'permission_denied', 'php archive.pack extract outside allowed_roots expected permission_denied');

$buildRawZipPhp = function ($entries) {
    $body = ''; $cd = '';
    foreach ($entries as $e) {
        $name = $e[0]; $data = $e[1]; $mode = $e[2];
        $crc = crc32($data); if ($crc < 0) $crc += 4294967296;
        $off = strlen($body);
        $body .= pack('VvvvvvVVVvv', 0x04034b50, 20, 0x0800, 0, 0, 0x0021, $crc, strlen($data), strlen($data), strlen($name), 0) . $name . $data;
        $cd .= pack('VvvvvvvVVVvvvvvVV', 0x02014b50, (3 << 8) | 20, 20, 0x0800, 0, 0, 0x0021, $crc, strlen($data), strlen($data), strlen($name), 0, 0, 0, 0, ($mode << 16), $off) . $name;
    }
    $cdOff = strlen($body);
    return $body . $cd . pack('VvvvvVVv', 0x06054b50, 0, 0, count($entries), count($entries), strlen($cd), $cdOff, 0);
};
$malCases = array(
    'abs' => array(array('/etc/pwn.txt', 'x', 0100644)),
    'trav' => array(array('../escape.txt', 'x', 0100644)),
    'sym' => array(array('evil_link', '../../etc/passwd', 0120777)),
    'ctrl' => array(array("bad\x07name.txt", 'x', 0100644)),
    'case' => array(array('ReadMe.txt', 'a', 0100644), array('readme.txt', 'b', 0100644)),
);
foreach ($malCases as $tag => $entries) {
    $malZip = $dir . '/mal_' . $tag . '.zip';
    $malOut = $dir . '/mal_out_' . $tag;
    file_put_contents($malZip, $buildRawZipPhp($entries));
    $ml = callPlugin($node, array('_name' => 'archive_mal_list_' . $tag, 'op' => 'plugin_exec', 'plugin_id' => 'archive.pack', 'plugin_ver' => '1.0.0', 'args' => array('action' => 'list', 'archive' => $malZip, 'allowed_roots' => $dir)), $now, $counter);
    assertPlugin($ml['data']['ok'] === '1' && $ml['data']['safe'] === '0', 'php archive.pack mal list expected safe=0 for ' . $tag);
    $me = callPlugin($node, array('_name' => 'archive_mal_extract_' . $tag, 'op' => 'plugin_exec', 'plugin_id' => 'archive.pack', 'plugin_ver' => '1.0.0', 'args' => array('action' => 'extract', 'archive' => $malZip, 'output' => $malOut, 'overwrite' => '1', 'allowed_roots' => $dir)), $now, $counter);
    assertPlugin($me['data']['ok'] === '0' && $me['data']['error_code'] === 'unsafe_archive_entry', 'php archive.pack mal extract expected unsafe_archive_entry for ' . $tag);
    assertPlugin(!is_dir($malOut) || count(scandir($malOut)) <= 2, 'php archive.pack mal extract wrote files for ' . $tag);
    @rmdir($malOut); @unlink($malZip);
}

// ZipCrypto round-trip (UTF-8 password), password_required / invalid_password, encrypted symlink list, and Bit-3 Data Descriptor
$encPw = "p@ss-密码-php";
$encZip = $dir . '/enc_php.zip';
$encPack = callPlugin($node, array('_name' => 'archive_enc_pack', 'op' => 'plugin_exec', 'plugin_id' => 'archive.pack', 'plugin_ver' => '1.0.0', 'args' => array('action' => 'compress', 'paths' => $path, 'output' => $encZip, 'format' => 'zip', 'level' => '6', 'overwrite' => '1', 'password' => $encPw, 'allowed_roots' => $dir)), $now, $counter);
assertPlugin($encPack['data']['ok'] === '1' && $encPack['data']['encrypted'] === '1', 'php archive.pack encrypted compress failed: ' . json_encode($encPack['data']));
$encList = callPlugin($node, array('_name' => 'archive_enc_list', 'op' => 'plugin_exec', 'plugin_id' => 'archive.pack', 'plugin_ver' => '1.0.0', 'args' => array('action' => 'list', 'archive' => $encZip, 'allowed_roots' => $dir)), $now, $counter);
assertPlugin($encList['data']['ok'] === '1' && strpos($encList['data']['entries_json'], '"encrypted":true') !== false, 'php archive.pack encrypted list missing encrypted flag');
$encOut = $dir . '/enc_out_php';
$encNoPw = callPlugin($node, array('_name' => 'archive_enc_nopw', 'op' => 'plugin_exec', 'plugin_id' => 'archive.pack', 'plugin_ver' => '1.0.0', 'args' => array('action' => 'extract', 'archive' => $encZip, 'output' => $encOut, 'overwrite' => '1', 'allowed_roots' => $dir)), $now, $counter);
assertPlugin($encNoPw['data']['ok'] === '0' && $encNoPw['data']['error_code'] === 'password_required', 'php archive.pack expected password_required');
$encBadPw = callPlugin($node, array('_name' => 'archive_enc_badpw', 'op' => 'plugin_exec', 'plugin_id' => 'archive.pack', 'plugin_ver' => '1.0.0', 'args' => array('action' => 'extract', 'archive' => $encZip, 'output' => $encOut, 'overwrite' => '1', 'password' => 'wrong-pw', 'allowed_roots' => $dir)), $now, $counter);
assertPlugin($encBadPw['data']['ok'] === '0' && $encBadPw['data']['error_code'] === 'invalid_password', 'php archive.pack expected invalid_password');
$encOk = callPlugin($node, array('_name' => 'archive_enc_ok', 'op' => 'plugin_exec', 'plugin_id' => 'archive.pack', 'plugin_ver' => '1.0.0', 'args' => array('action' => 'extract', 'archive' => $encZip, 'output' => $encOut, 'overwrite' => '1', 'password' => $encPw, 'allowed_roots' => $dir)), $now, $counter);
assertPlugin($encOk['data']['ok'] === '1', 'php archive.pack encrypted extract failed: ' . json_encode($encOk['data']));
assertPlugin(file_get_contents($encOut . '/' . basename($path)) === file_get_contents($path), 'php archive.pack encrypted extracted content mismatch');
@unlink($encOut . '/' . basename($path)); @rmdir($encOut); @unlink($encZip);

$buildEncRawZipPhp = function ($name, $data, $mode, $password, $dataDescriptor) {
    $crc = crc32($data); if ($crc < 0) $crc += 4294967296;
    $crcHigh = ($crc >> 24) & 0xFF;
    $dosTime = ((($crcHigh ^ 0x55) & 0xFF) << 8) | 0x21;
    $checkByte = $dataDescriptor ? (($dosTime >> 8) & 0xFF) : $crcHigh;
    $flags = $dataDescriptor ? 0x0809 : 0x0801;
    $tbl = array();
    $poly = (0xEDB8 << 16) | 0x8320;
    for ($i = 0; $i < 256; $i++) {
        $c = $i;
        for ($k = 0; $k < 8; $k++) {
            $sh = ($c >> 1) & 0x7FFFFFFF;
            $c = (($c & 1) !== 0) ? ($poly ^ $sh) : $sh;
        }
        $tbl[$i] = $c;
    }
    $k0 = 0x12345678; $k1 = 0x23456789; $k2 = 0x34567890;
    $upd = function ($b) use (&$k0, &$k1, &$k2, $tbl) {
        $k0 = (($k0 >> 8) & 0x00FFFFFF) ^ $tbl[($k0 ^ $b) & 0xFF];
        $sLo = ($k1 & 0xFFFF) + ($k0 & 0xFF);
        $sHi = ((($k1 >> 16) & 0xFFFF) + ($sLo >> 16)) & 0xFFFF;
        $sLo = $sLo & 0xFFFF;
        $p0 = ($sLo & 0xFF) * 0x8405 + 1;
        $p1 = (($sLo >> 8) & 0xFF) * 0x8405 + ($p0 >> 8);
        $lo16 = ($p0 & 0xFF) | (($p1 & 0xFF) << 8);
        $hi16 = ((($sHi & 1) << 15) + $sHi * 0x0405 + $sLo * 0x0808 + ($p1 >> 8)) & 0xFFFF;
        $k1 = ($hi16 << 16) | $lo16;
        $k2 = (($k2 >> 8) & 0x00FFFFFF) ^ $tbl[($k2 ^ (($k1 >> 24) & 0xFF)) & 0xFF];
    };
    for ($i = 0; $i < strlen($password); $i++) $upd(ord($password[$i]));
    $plain = '';
    for ($i = 0; $i < 11; $i++) $plain .= chr(($i * 19 + 7) & 0xFF);
    $plain .= chr($checkByte) . $data;
    $enc = '';
    for ($i = 0; $i < strlen($plain); $i++) {
        $p = ord($plain[$i]);
        $t = ($k2 | 2) & 0xFFFF;
        $tLo = $t & 0xFF; $tHi = ($t >> 8) & 0xFF;
        $kb = (($tHi * ($tLo + ($tLo ^ 1))) + (($tLo * ($tLo ^ 1)) >> 8)) & 0xFF;
        $enc .= chr($p ^ $kb);
        $upd($p);
    }
    $body = pack('VvvvvvVVVvv', 0x04034b50, 20, $flags, 0, $dosTime, 0x0021, $dataDescriptor ? 0 : $crc, $dataDescriptor ? 0 : strlen($enc), $dataDescriptor ? 0 : strlen($data), strlen($name), 0) . $name . $enc;
    if ($dataDescriptor) {
        $body .= pack('VVVV', 0x08074b50, $crc, strlen($enc), strlen($data));
    }
    $cd = pack('VvvvvvvVVVvvvvvVV', 0x02014b50, (3 << 8) | 20, 20, $flags, 0, $dosTime, 0x0021, $crc, strlen($enc), strlen($data), strlen($name), 0, 0, 0, 0, ($mode << 16), 0) . $name;
    return $body . $cd . pack('VvvvvVVv', 0x06054b50, 0, 0, 1, 1, strlen($cd), strlen($body), 0);
};
$encSymZip = $dir . '/enc_sym_php.zip';
file_put_contents($encSymZip, $buildEncRawZipPhp('enc_link', 'target.txt', 0120777, 'sym-pw', false));
$esList = callPlugin($node, array('_name' => 'archive_enc_sym_list', 'op' => 'plugin_exec', 'plugin_id' => 'archive.pack', 'plugin_ver' => '1.0.0', 'args' => array('action' => 'list', 'archive' => $encSymZip, 'allowed_roots' => $dir)), $now, $counter);
assertPlugin($esList['data']['ok'] === '1' && $esList['data']['safe'] === '0' && strpos($esList['data']['entries_json'], 'encrypted_symlink') !== false, 'php archive.pack encrypted symlink list failed: ' . json_encode($esList['data']));
@unlink($encSymZip);

$bit3Zip = $dir . '/enc_bit3_php.zip';
$bit3Out = $dir . '/enc_bit3_out_php';
file_put_contents($bit3Zip, $buildEncRawZipPhp('bit3.txt', 'bit3-data-descriptor-payload', 0100644, $encPw, true));
$b3Ext = callPlugin($node, array('_name' => 'archive_bit3_extract', 'op' => 'plugin_exec', 'plugin_id' => 'archive.pack', 'plugin_ver' => '1.0.0', 'args' => array('action' => 'extract', 'archive' => $bit3Zip, 'output' => $bit3Out, 'overwrite' => '1', 'password' => $encPw, 'allowed_roots' => $dir)), $now, $counter);
assertPlugin($b3Ext['data']['ok'] === '1', 'php archive.pack bit3 extract failed: ' . json_encode($b3Ext['data']));
assertPlugin(file_get_contents($bit3Out . '/bit3.txt') === 'bit3-data-descriptor-payload', 'php archive.pack bit3 content mismatch');
@unlink($bit3Out . '/bit3.txt'); @rmdir($bit3Out); @unlink($bit3Zip);
callPlugin($node, array('_name' => 'archive_pack_unload', 'op' => 'plugin_unload', 'plugin_id' => 'archive.pack'), $now, $counter);
@unlink($packZip);
@unlink($envFile);
unlink($path); rmdir($dir);
file_put_contents($outPath, json_encode(array('runtime_name' => 'PHP ' . PHP_VERSION . ' (NNEP/4.0)', 'responses' => $responses)));
echo 'Verified PHP nested plugin args, built-in APIs, cache lifecycle and inline execution (' . count($responses) . " calls)\n";
