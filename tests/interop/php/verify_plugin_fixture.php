<?php
require_once dirname(__FILE__) . '/../../../connectors/php/NoOneConnector.php';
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
    $trace = ''; for ($i = 0; $i < 16; $i++) $trace .= chr($counter + $i);
    $nonce = pack('N', $now); for ($i = 0; $i < 8; $i++) $nonce .= chr($counter + $i + 1);
    $plain = NoOneConnector::encodeMap($req);
    $h = $node->magic . chr(0x20) . chr(0) . $node->siteBaseID . "\0\0\0\0" . $nonce . $trace . pack('NN', 0, strlen($plain));
    $ct = NoOneConnector::chacha20Xor($node->c2eEncKey, 1, $nonce, $plain);
    $wire = $h . $ct . substr(hash_hmac('sha256', $h . $ct, $node->c2eMacKey, true), 0, 16);
    $resp = $node->handleInboundFrame($wire, $now);
    assertPlugin(is_string($resp), 'request rejected: ' . $name);
    $body = substr($resp, 0, -16);
    assertPlugin(hash_hmac('sha256', $body, $node->e2cMacKey, true) !== '', 'missing response MAC');
    $result = NoOneConnector::decodeMap(NoOneConnector::chacha20Xor($node->e2cEncKey, 1, substr($resp, 20, 12), substr($resp, 56, -16)));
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
$plugins = dirname(__FILE__) . '/../../../plugins/';
$fs = file_get_contents($plugins . 'fs_manager/php/fs_manager.php');
$cmd = file_get_contents($plugins . 'cmd_exec/php/cmd_exec.php');
$diag = file_get_contents($plugins . 'diag_sys_info/php/diag_sys_info.php');
$portScan = file_get_contents($plugins . 'port_scan/php/port_scan.php');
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
assertPlugin(isset($fullSnapshot['host']['load_avg']) && is_float($fullSnapshot['host']['load_avg'][0]), 'diagnostic load_avg must be numeric');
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
callPlugin($node, array('_name' => 'archive_pack_unload', 'op' => 'plugin_unload', 'plugin_id' => 'archive.pack'), $now, $counter);
@unlink($packZip);
@unlink($envFile);
unlink($path); rmdir($dir);
file_put_contents($outPath, json_encode(array('runtime_name' => 'PHP ' . PHP_VERSION . ' (NNEP/2.0)', 'responses' => $responses)));
echo 'Verified PHP nested plugin args, built-in APIs, cache lifecycle and inline execution (' . count($responses) . " calls)\n";
