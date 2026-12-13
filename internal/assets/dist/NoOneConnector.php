<?php
/**
 * NoOne Single-File PHP Connector (NNEP/1.0 + P0 Dynamic Plugin Engine).
 *
 * - Compatible with PHP 5.3.0 through PHP 8.x (32-bit and 64-bit).
 * - Requires only PHP Core `hash` extension (optionally uses APCu for cross-request Staging).
 * - Stateless PSK Encrypt-then-MAC (ChaCha20 + HMAC-SHA256) with minimal binary KV payload.
 * - Plugin ABI: script returns a Closure `function ($action, $args)` compiled in a static scope.
 */
class NoOneConnector
{
    const HEADER_SIZE = 15;
    const TAG_SIZE = 16;
    const MIN_FRAME_SIZE = 31;
    const PROTOCOL_VER = 1;
    const FLAG_RESPONSE = 0x01;

    const MAX_PAYLOAD_BYTES = 262144;
    const MAX_CACHED_PLUGINS = 16;
    const MAX_CACHE_BYTES = 2097152;
    const MAX_RESULT_BYTES = 4194304;
    const MAX_ERROR_DETAIL = 512;

    private $magic;
    private $encKey;
    private $macKey;
    private $cacheMode;
    private $apcuPrefix;
    private $pluginCache; // ordered associative array: oldest first, MRU last
    private $cacheBytes;

    private $installedCollector;

    public function __construct($psk, $forceCacheMode = null, $installedCollector = null)
    {
        if (!is_string($psk) || self::byteLen($psk) !== 32) throw new InvalidArgumentException('PSK must be 32 bytes');
        if (func_num_args() >= 3 && !($installedCollector instanceof Closure)) throw new InvalidArgumentException('missing installed collector');
        $this->installedCollector = $installedCollector;
        $this->magic = self::byteSub(hash('sha256', 'NNEP-TAG' . $psk, true), 0, 2);
        $this->encKey = hash_hmac('sha256', 'NNEP-ENC', $psk, true);
        $this->macKey = hash_hmac('sha256', 'NNEP-MAC', $psk, true);
        $this->cacheMode = ($forceCacheMode !== null) ? $forceCacheMode : self::detectCacheMode();
        $this->apcuPrefix = 'noone:' . bin2hex($this->magic) . ':';
        $this->pluginCache = array();
        $this->cacheBytes = 0;
    }

    private static function detectCacheMode()
    {
        if (function_exists('apcu_fetch') && function_exists('apcu_store')
            && (!function_exists('apcu_enabled') || apcu_enabled())) {
            return 'apcu';
        }
        $sapi = php_sapi_name();
        if ($sapi === 'cli' || $sapi === 'phpdbg' || extension_loaded('swoole') || extension_loaded('openswoole')) {
            return 'process_mem';
        }
        return 'ephemeral';
    }

    // ==================== 1. Frame Engine ====================

    public function handleInboundFrame($wire, $nowUnixSec)
    {
        if (!is_string($wire)) {
            return null;
        }
        $totalLen = self::byteLen($wire);
        if ($totalLen < self::MIN_FRAME_SIZE || self::byteSub($wire, 0, 2) !== $this->magic) {
            return null;
        }
        $verFlags = ord($wire[2]);
        $ver = ($verFlags >> 4) & 0x0f;
        $flags = $verFlags & 0x0f;
        if ($ver !== self::PROTOCOL_VER || ($flags & self::FLAG_RESPONSE) !== 0) {
            return null;
        }

        $reqTs = self::readU32($wire, 3);
        if ($nowUnixSec > 0 && abs((float) $nowUnixSec - $reqTs) > 300.0) {
            return null;
        }

        $ctEnd = $totalLen - self::TAG_SIZE;
        $macInput = self::byteSub($wire, 0, $ctEnd);
        $gotTag = self::byteSub($wire, $ctEnd, self::TAG_SIZE);
        $wantTag = self::byteSub(hash_hmac('sha256', $macInput, $this->macKey, true), 0, self::TAG_SIZE);
        if (!self::constantTimeEquals($gotTag, $wantTag)) {
            return null;
        }

        $reqNonce = self::byteSub($wire, 3, 12);
        $ct = self::byteSub($wire, self::HEADER_SIZE, $ctEnd - self::HEADER_SIZE);
        $plain = self::chacha20Xor($this->encKey, 1, $reqNonce, $ct);

        $req = self::decodeKV($plain);
        if ($req === null) {
            return null;
        }

        $resp = $this->dispatch($req);
        $respPlain = self::encodeKV($resp);
        $respTs = ($nowUnixSec > 0) ? (int) $nowUnixSec : (int) $reqTs;
        $respNonce = pack('N', $respTs) . self::randomBytes(8);
        $respHdr = $this->magic . chr((self::PROTOCOL_VER << 4) | self::FLAG_RESPONSE) . $respNonce;
        $respCt = self::chacha20Xor($this->encKey, 1, $respNonce, $respPlain);
        $respTag = self::byteSub(hash_hmac('sha256', $respHdr . $respCt, $this->macKey, true), 0, self::TAG_SIZE);
        return $respHdr . $respCt . $respTag;
    }

    private static function runtimeLabel()
    {
        return 'php ' . PHP_VERSION;
    }

    private function dispatch($req)
    {
        $op = isset($req['op']) ? $req['op'] : '';
        if ($op === 'ping') {
            return array('status' => 'ok', 'pong' => '1', 'runtime' => self::runtimeLabel());
        }
        if ($op === 'echo') {
            $resp = array('status' => 'ok', 'runtime' => self::runtimeLabel());
            if (isset($req['data'])) {
                $resp['data'] = $req['data'];
            }
            return $resp;
        }
        if ($this->installedCollector !== null) {
            if ($op !== 'plugin_exec' || !isset($req['plugin_id'], $req['plugin_ver']) || $req['plugin_id'] !== 'diag.sys_info'
                || $req['plugin_ver'] !== '1.0.0' || count($req) !== (isset($req['args']) ? 4 : 3)) return self::errResp('operation_denied', null);
            $args = isset($req['args']) ? self::decodeKV($req['args']) : array();
            if ($args === null) return self::errResp('invalid_payload', null);
            $start = microtime(true);
            $out = self::invokePluginSafe($this->installedCollector, 'exec', $args);
            if ($out['error'] !== null) return self::errResp('exec_failed', null);
            $result = self::encodeKV($out['value']);
            if (self::byteLen($result) > self::MAX_RESULT_BYTES) return self::errResp('result_too_large', null);
            return array('status' => 'ok', 'runtime' => self::runtimeLabel(), 'plugin_id' => $req['plugin_id'], 'plugin_ver' => $req['plugin_ver'],
                'cache_hit' => '0', 'duration_ms' => (string) round((microtime(true) - $start) * 1000), 'result' => $result);
        }
        if ($op === 'relay') {
            return $this->handleRelay($req);
        }
        if ($op === 'plugin_load') {
            return $this->handlePluginLoad($req);
        }
        if ($op === 'plugin_exec') {
            return $this->handlePluginExec($req);
        }
        if ($op === 'plugin_list') {
            return $this->handlePluginList();
        }
        if ($op === 'plugin_unload') {
            return $this->handlePluginUnload($req);
        }
        return self::errResp('unknown_op', null);
    }

    // ==================== 2. Real Blind HTTP Relay ====================

    private function handleRelay($req)
    {
        $inner = isset($req['frame']) ? $req['frame'] : '';
        $len = self::byteLen($inner);
        $target = isset($req['target']) ? (string) $req['target'] : '';
        if ($target === '') {
            return array('status' => 'ok', 'forwarded_bytes' => (string) $len);
        }
        if (strpos($target, 'http://') !== 0 && strpos($target, 'https://') !== 0) {
            return self::errResp('invalid_target', 'target must start with http:// or https://');
        }
        $timeoutMs = isset($req['timeout_ms']) ? (int) $req['timeout_ms'] : 5000;
        if ($timeoutMs < 500 || $timeoutMs > 30000) {
            $timeoutMs = 5000;
        }
        $ctx = stream_context_create(array(
            'http' => array(
                'method' => 'POST',
                'header' => "Content-Type: application/octet-stream\r\nContent-Length: " . $len . "\r\n",
                'content' => $inner,
                'timeout' => $timeoutMs / 1000.0,
                'ignore_errors' => true,
            ),
        ));
        $http_response_header = array();
        $body = @file_get_contents($target, false, $ctx);
        if ($body === false) {
            $err = error_get_last();
            return self::errResp('relay_failed', $err ? $err['message'] : 'http post failed');
        }
        if (self::byteLen($body) > self::MAX_RESULT_BYTES) {
            return self::errResp('result_too_large', 'relay response exceeds limit');
        }
        $statusCode = 200;
        if (isset($http_response_header[0]) && preg_match('/^HTTP\/\S+\s+(\d{3})/', $http_response_header[0], $m)) {
            $statusCode = (int) $m[1];
        }
        return array(
            'status' => 'ok',
            'forwarded_bytes' => (string) $len,
            'http_status' => (string) $statusCode,
            'frame' => $body,
        );
    }

    // ==================== 3. P0 Dynamic Plugin Engine ====================

    private function handlePluginLoad($req)
    {
        if ($this->cacheMode === 'ephemeral') {
            return self::errResp('cache_unsupported', 'ephemeral runtime does not support staging');
        }
        $id = isset($req['plugin_id']) ? $req['plugin_id'] : '';
        if (!self::isValidPluginId($id)) {
            return self::errResp('invalid_plugin_id', 'plugin_id must match [A-Za-z0-9._-]{1,64}');
        }
        $ver = isset($req['plugin_ver']) ? $req['plugin_ver'] : '';
        if (!self::isValidPluginVer($ver)) {
            return self::errResp('invalid_plugin_ver', 'plugin_ver must match [A-Za-z0-9._+-]{1,32}');
        }
        $payload = isset($req['payload']) ? $req['payload'] : '';
        $payloadLen = self::byteLen($payload);
        if ($payloadLen === 0) {
            return self::errResp('invalid_payload', 'missing payload');
        }
        if ($payloadLen > self::MAX_PAYLOAD_BYTES) {
            return self::errResp('payload_too_large', 'payload exceeds ' . self::MAX_PAYLOAD_BYTES . ' bytes');
        }
        $actualSha = hash('sha256', $payload, true);
        if (isset($req['sha256'])) {
            if (self::byteLen($req['sha256']) !== 32) {
                return self::errResp('invalid_payload', 'sha256 must be 32 bytes');
            }
            if (!self::constantTimeEquals($actualSha, $req['sha256'])) {
                return self::errResp('digest_mismatch', 'payload sha256 mismatch');
            }
        }

        $existing = $this->cacheGet($id, false);
        if ($existing !== null && $existing['ver'] === $ver && self::constantTimeEquals($existing['sha256'], $actualSha)) {
            $this->cacheTouch($id);
            return array(
                'status' => 'ok',
                'runtime' => self::runtimeLabel(),
                'plugin_id' => $id,
                'plugin_ver' => $ver,
                'already_loaded' => '1',
            );
        }

        $compiled = self::compilePluginSafe($payload);
        if ($compiled['error'] !== null) {
            return self::errResp($compiled['error_code'], $compiled['error']);
        }

        $entry = array(
            'id' => $id,
            'ver' => $ver,
            'sha256' => $actualSha,
            'size' => $payloadLen,
            'hits' => 0,
            'fn' => $compiled['fn'],
            'src' => ($this->cacheMode === 'apcu') ? $payload : null,
        );
        $evicted = $this->cachePut($id, $entry);

        $resp = array(
            'status' => 'ok',
            'runtime' => self::runtimeLabel(),
            'plugin_id' => $id,
            'plugin_ver' => $ver,
            'already_loaded' => '0',
        );
        if (count($evicted) > 0) {
            $resp['evicted'] = implode(',', $evicted);
        }
        return $resp;
    }

    private function handlePluginExec($req)
    {
        $id = isset($req['plugin_id']) ? $req['plugin_id'] : '';
        $ver = isset($req['plugin_ver']) ? $req['plugin_ver'] : '';
        $payload = isset($req['payload']) ? $req['payload'] : '';
        $payloadLen = self::byteLen($payload);
        $wantCache = (isset($req['cache']) && $req['cache'] === '1');

        $args = array();
        if (isset($req['args']) && self::byteLen($req['args']) > 0) {
            $args = self::decodeKV($req['args']);
            if ($args === null) {
                return self::errResp('invalid_payload', 'malformed args KV');
            }
        }

        $entry = null;
        $cacheHit = false;
        $ephemeral = false;

        if ($payloadLen > 0) {
            if ($payloadLen > self::MAX_PAYLOAD_BYTES) {
                return self::errResp('payload_too_large', 'payload exceeds ' . self::MAX_PAYLOAD_BYTES . ' bytes');
            }
            if ($wantCache) {
                if ($this->cacheMode === 'ephemeral') {
                    return self::errResp('cache_unsupported', 'ephemeral runtime does not support cache=1');
                }
                if (!self::isValidPluginId($id)) {
                    return self::errResp('invalid_plugin_id', 'plugin_id required when cache=1');
                }
                if (!self::isValidPluginVer($ver)) {
                    return self::errResp('invalid_plugin_ver', 'plugin_ver required when cache=1');
                }
            } elseif ($id !== '' && !self::isValidPluginId($id)) {
                return self::errResp('invalid_plugin_id', 'invalid plugin_id');
            }

            $actualSha = hash('sha256', $payload, true);
            if (isset($req['sha256'])) {
                if (self::byteLen($req['sha256']) !== 32) {
                    return self::errResp('invalid_payload', 'sha256 must be 32 bytes');
                }
                if (!self::constantTimeEquals($actualSha, $req['sha256'])) {
                    return self::errResp('digest_mismatch', 'payload sha256 mismatch');
                }
            }

            if ($wantCache) {
                $existing = $this->cacheGet($id, true);
                if ($existing !== null && $existing['ver'] === $ver && self::constantTimeEquals($existing['sha256'], $actualSha)) {
                    $this->cacheTouch($id);
                    $this->cacheIncrementHits($id);
                    $entry = $existing;
                    $cacheHit = true;
                } else {
                    $compiled = self::compilePluginSafe($payload);
                    if ($compiled['error'] !== null) {
                        return self::errResp($compiled['error_code'], $compiled['error']);
                    }
                    $entry = array(
                        'id' => $id,
                        'ver' => $ver,
                        'sha256' => $actualSha,
                        'size' => $payloadLen,
                        'hits' => 0,
                        'fn' => $compiled['fn'],
                        'src' => ($this->cacheMode === 'apcu') ? $payload : null,
                    );
                    $this->cachePut($id, $entry);
                }
            } else {
                $compiled = self::compilePluginSafe($payload);
                if ($compiled['error'] !== null) {
                    return self::errResp($compiled['error_code'], $compiled['error']);
                }
                $entry = array(
                    'id' => $id,
                    'ver' => $ver,
                    'sha256' => $actualSha,
                    'size' => $payloadLen,
                    'hits' => 0,
                    'fn' => $compiled['fn'],
                );
                $ephemeral = true;
            }
        } else {
            if (!self::isValidPluginId($id)) {
                return self::errResp('invalid_plugin_id', 'plugin_id required when payload is absent');
            }
            $entry = $this->cacheGet($id, true);
            if ($entry === null) {
                return self::errResp('plugin_not_found', 'plugin not cached: ' . $id);
            }
            if ($ver !== '' && $entry['ver'] !== $ver) {
                return self::errResp('plugin_version_mismatch', 'cached=' . $entry['ver'] . ' requested=' . $ver);
            }
            $this->cacheTouch($id);
            $this->cacheIncrementHits($id);
            $cacheHit = true;
        }

        $t0 = microtime(true);
        $execRes = self::invokePluginSafe($entry['fn'], 'exec', $args);
        $durMs = (int) round((microtime(true) - $t0) * 1000.0);

        if ($ephemeral) {
            self::invokePluginSafe($entry['fn'], 'close', array());
        }

        if ($execRes['error'] !== null) {
            return self::errResp($execRes['error_code'], $execRes['error']);
        }
        $outMap = $execRes['value'];
        if (!is_array($outMap)) {
            return self::errResp('abi_mismatch', 'plugin exec must return array');
        }

        $encodedResult = self::encodeKV($outMap);
        if (self::byteLen($encodedResult) > self::MAX_RESULT_BYTES) {
            return self::errResp('result_too_large', 'result exceeds ' . self::MAX_RESULT_BYTES . ' bytes');
        }

        $resp = array(
            'status' => 'ok',
            'runtime' => self::runtimeLabel(),
            'cache_hit' => $cacheHit ? '1' : '0',
            'duration_ms' => (string) $durMs,
            'result' => $encodedResult,
        );
        if ($entry['id'] !== '') {
            $resp['plugin_id'] = $entry['id'];
        }
        if ($entry['ver'] !== '') {
            $resp['plugin_ver'] = $entry['ver'];
        }
        return $resp;
    }

    private function handlePluginList()
    {
        $entries = $this->cacheListMRU();
        $lines = array();
        $totalBytes = 0;
        foreach ($entries as $e) {
            $totalBytes += $e['size'];
            $lines[] = $e['id'] . "\t" . $e['ver'] . "\t" . $e['size'] . "\t" . $e['hits'] . "\t" . bin2hex($e['sha256']);
        }
        return array(
            'status' => 'ok',
            'runtime' => self::runtimeLabel(),
            'cache_mode' => $this->cacheMode,
            'cache_count' => (string) count($entries),
            'cache_cap' => (string) self::MAX_CACHED_PLUGINS,
            'cache_bytes' => (string) $totalBytes,
            'cache_max_bytes' => (string) self::MAX_CACHE_BYTES,
            'max_payload_bytes' => (string) self::MAX_PAYLOAD_BYTES,
            'plugins' => implode("\n", $lines),
        );
    }

    private function handlePluginUnload($req)
    {
        $id = isset($req['plugin_id']) ? $req['plugin_id'] : '';
        if ($id !== '*' && !self::isValidPluginId($id)) {
            return self::errResp('invalid_plugin_id', 'plugin_id must be valid id or *');
        }
        $unloaded = $this->cacheUnload($id);
        return array(
            'status' => 'ok',
            'runtime' => self::runtimeLabel(),
            'unloaded' => (string) $unloaded,
        );
    }

    // ---- Cache Abstraction (L1 process_mem + L2 optional APCu) ----

    private function cacheGet($id, $needFn)
    {
        if (isset($this->pluginCache[$id])) {
            return $this->pluginCache[$id];
        }
        if ($this->cacheMode === 'apcu') {
            $ok = false;
            $raw = apcu_fetch($this->apcuPrefix . 'p:' . $id, $ok);
            if ($ok && is_array($raw)) {
                if ($needFn) {
                    $compiled = self::compilePluginSafe($raw['src']);
                    if ($compiled['error'] !== null) {
                        return null;
                    }
                    $raw['fn'] = $compiled['fn'];
                } else {
                    $raw['fn'] = null;
                }
                $this->pluginCache[$id] = $raw;
                return $raw;
            }
        }
        return null;
    }

    private function cacheTouch($id)
    {
        if (isset($this->pluginCache[$id])) {
            $e = $this->pluginCache[$id];
            unset($this->pluginCache[$id]);
            $this->pluginCache[$id] = $e;
        }
        if ($this->cacheMode === 'apcu') {
            $idx = $this->apcuReadIndex();
            $pos = array_search($id, $idx, true);
            if ($pos !== false) {
                array_splice($idx, $pos, 1);
                $idx[] = $id;
                apcu_store($this->apcuPrefix . '__idx', $idx);
            }
        }
    }

    private function cacheIncrementHits($id)
    {
        if (isset($this->pluginCache[$id])) {
            $this->pluginCache[$id]['hits']++;
        }
        if ($this->cacheMode === 'apcu') {
            $ok = false;
            $raw = apcu_fetch($this->apcuPrefix . 'p:' . $id, $ok);
            if ($ok && is_array($raw)) {
                $raw['hits']++;
                apcu_store($this->apcuPrefix . 'p:' . $id, $raw);
            }
        }
    }

    private function cachePut($id, $entry)
    {
        $evicted = array();
        if (isset($this->pluginCache[$id])) {
            $old = $this->pluginCache[$id];
            unset($this->pluginCache[$id]);
            $this->cacheBytes -= $old['size'];
            if ($this->cacheBytes < 0) {
                $this->cacheBytes = 0;
            }
            if (isset($old['fn']) && is_callable($old['fn'])) {
                self::invokePluginSafe($old['fn'], 'close', array());
            }
        }
        while (count($this->pluginCache) > 0
            && (count($this->pluginCache) >= self::MAX_CACHED_PLUGINS || ($this->cacheBytes + $entry['size']) > self::MAX_CACHE_BYTES)) {
            $keys = array_keys($this->pluginCache);
            $oldestId = $keys[0];
            $old = $this->pluginCache[$oldestId];
            unset($this->pluginCache[$oldestId]);
            $this->cacheBytes -= $old['size'];
            if ($this->cacheBytes < 0) {
                $this->cacheBytes = 0;
            }
            if (isset($old['fn']) && is_callable($old['fn'])) {
                self::invokePluginSafe($old['fn'], 'close', array());
            }
            $evicted[] = $oldestId;
            if ($this->cacheMode === 'apcu') {
                apcu_delete($this->apcuPrefix . 'p:' . $oldestId);
            }
        }
        $this->pluginCache[$id] = $entry;
        $this->cacheBytes += $entry['size'];

        if ($this->cacheMode === 'apcu') {
            $idx = $this->apcuReadIndex();
            $pos = array_search($id, $idx, true);
            if ($pos !== false) {
                array_splice($idx, $pos, 1);
            }
            foreach ($evicted as $evId) {
                $ep = array_search($evId, $idx, true);
                if ($ep !== false) {
                    array_splice($idx, $ep, 1);
                }
            }
            while (count($idx) >= self::MAX_CACHED_PLUGINS) {
                $drop = array_shift($idx);
                apcu_delete($this->apcuPrefix . 'p:' . $drop);
                if (!in_array($drop, $evicted, true)) {
                    $evicted[] = $drop;
                }
            }
            $idx[] = $id;
            $stored = $entry;
            $stored['fn'] = null;
            apcu_store($this->apcuPrefix . 'p:' . $id, $stored);
            apcu_store($this->apcuPrefix . '__idx', $idx);
        }
        return $evicted;
    }

    private function cacheListMRU()
    {
        if ($this->cacheMode === 'apcu') {
            $idx = $this->apcuReadIndex();
            $out = array();
            for ($i = count($idx) - 1; $i >= 0; $i--) {
                $ok = false;
                $raw = apcu_fetch($this->apcuPrefix . 'p:' . $idx[$i], $ok);
                if ($ok && is_array($raw)) {
                    $out[] = $raw;
                }
            }
            return $out;
        }
        $out = array();
        $vals = array_values($this->pluginCache);
        for ($i = count($vals) - 1; $i >= 0; $i--) {
            $out[] = $vals[$i];
        }
        return $out;
    }

    private function cacheUnload($id)
    {
        $count = 0;
        if ($id === '*') {
            foreach ($this->pluginCache as $e) {
                if (isset($e['fn']) && is_callable($e['fn'])) {
                    self::invokePluginSafe($e['fn'], 'close', array());
                }
                $count++;
            }
            $this->pluginCache = array();
            $this->cacheBytes = 0;
            if ($this->cacheMode === 'apcu') {
                $idx = $this->apcuReadIndex();
                $apcuCount = 0;
                foreach ($idx as $pid) {
                    if (apcu_delete($this->apcuPrefix . 'p:' . $pid)) {
                        $apcuCount++;
                    }
                }
                apcu_delete($this->apcuPrefix . '__idx');
                if ($apcuCount > $count) {
                    $count = $apcuCount;
                }
            }
            return $count;
        }
        if (isset($this->pluginCache[$id])) {
            $old = $this->pluginCache[$id];
            unset($this->pluginCache[$id]);
            $this->cacheBytes -= $old['size'];
            if ($this->cacheBytes < 0) {
                $this->cacheBytes = 0;
            }
            if (isset($old['fn']) && is_callable($old['fn'])) {
                self::invokePluginSafe($old['fn'], 'close', array());
            }
            $count = 1;
        }
        if ($this->cacheMode === 'apcu') {
            $idx = $this->apcuReadIndex();
            $pos = array_search($id, $idx, true);
            if ($pos !== false) {
                array_splice($idx, $pos, 1);
                apcu_store($this->apcuPrefix . '__idx', $idx);
                $count = 1;
            }
            if (apcu_delete($this->apcuPrefix . 'p:' . $id)) {
                $count = 1;
            }
        }
        return $count;
    }

    private function apcuReadIndex()
    {
        $ok = false;
        $idx = apcu_fetch($this->apcuPrefix . '__idx', $ok);
        return ($ok && is_array($idx)) ? $idx : array();
    }

    // ---- Isolated Static Plugin Compiler & Executor (zero access to $this) ----

    private static function compilePluginSafe($__rawSrc)
    {
        $__code = ltrim($__rawSrc);
        if (substr($__code, 0, 3) === "\xEF\xBB\xBF") {
            $__code = ltrim(substr($__code, 3));
        }
        if (substr($__code, 0, 5) === '<?php') {
            $__code = substr($__code, 5);
        } elseif (substr($__code, 0, 2) === '<?') {
            $__code = substr($__code, 2);
        }
        $__code = rtrim($__code);
        if (substr($__code, -2) === '?>') {
            $__code = substr($__code, 0, -2);
        }

        $__obLevel = ob_get_level();
        ob_start();
        $__capturedErr = null;
        set_error_handler(function ($errno, $errstr) use (&$__capturedErr) {
            if ($__capturedErr === null) {
                $__capturedErr = $errstr;
            }
            return true;
        });

        $__fn = null;
        $__errCode = null;
        $__errMsg = null;
        try {
            $__fn = @eval($__code);
            if ($__fn === false && $__capturedErr !== null) {
                $__errCode = 'load_failed';
                $__errMsg = $__capturedErr;
            }
        } catch (Throwable $__e) {
            $__errCode = 'load_failed';
            $__errMsg = $__e->getMessage();
        } catch (Exception $__e) {
            $__errCode = 'load_failed';
            $__errMsg = $__e->getMessage();
        }

        restore_error_handler();
        while (ob_get_level() > $__obLevel) {
            ob_end_clean();
        }

        if ($__errMsg !== null) {
            return array('fn' => null, 'error_code' => $__errCode, 'error' => $__errMsg);
        }
        if (!($__fn instanceof Closure)) {
            return array('fn' => null, 'error_code' => 'abi_mismatch', 'error' => 'php plugin must return a Closure');
        }
        return array('fn' => $__fn, 'error_code' => null, 'error' => null);
    }

    private static function invokePluginSafe($fn, $action, $args)
    {
        $obLevel = ob_get_level();
        ob_start();
        set_error_handler(function () {
            return true;
        });
        $val = null;
        $errCode = null;
        $errMsg = null;
        try {
            $val = call_user_func($fn, $action, $args);
        } catch (Throwable $e) {
            $errCode = 'exec_failed';
            $errMsg = get_class($e) . ': ' . $e->getMessage();
        } catch (Exception $e) {
            $errCode = 'exec_failed';
            $errMsg = get_class($e) . ': ' . $e->getMessage();
        }
        restore_error_handler();
        while (ob_get_level() > $obLevel) {
            ob_end_clean();
        }
        return array('value' => $val, 'error_code' => $errCode, 'error' => $errMsg);
    }

    private static function errResp($code, $detail)
    {
        $resp = array(
            'status' => 'error',
            'error' => $code,
            'runtime' => self::runtimeLabel(),
        );
        if ($detail !== null && $detail !== '') {
            $d = (string) $detail;
            if (self::byteLen($d) > self::MAX_ERROR_DETAIL) {
                $d = self::byteSub($d, 0, self::MAX_ERROR_DETAIL);
            }
            $resp['error_detail'] = $d;
        }
        return $resp;
    }

    private static function isValidPluginId($s)
    {
        return is_string($s) && preg_match('/^[A-Za-z0-9._-]{1,64}$/', $s) === 1;
    }

    private static function isValidPluginVer($s)
    {
        return is_string($s) && preg_match('/^[A-Za-z0-9._+-]{1,32}$/', $s) === 1;
    }

    // ==================== 3. Minimal Binary KV Codec ====================

    public static function encodeKV($map)
    {
        $out = '';
        foreach ($map as $k => $v) {
            $k = (string) $k;
            $v = (string) $v;
            $out .= pack('n', self::byteLen($k)) . $k . pack('N', self::byteLen($v)) . $v;
        }
        return $out;
    }

    public static function decodeKV($data)
    {
        $map = array();
        $off = 0;
        $len = self::byteLen($data);
        while ($off < $len) {
            if ($len - $off < 2) {
                return null;
            }
            $u = unpack('nv', self::byteSub($data, $off, 2));
            $kLen = $u['v'];
            $off += 2;
            if ($len - $off < $kLen + 4) {
                return null;
            }
            $key = self::byteSub($data, $off, $kLen);
            $off += $kLen;
            $vLen = (int) self::readU32($data, $off);
            $off += 4;
            if ($vLen < 0 || $vLen > $len - $off) {
                return null;
            }
            $map[$key] = self::byteSub($data, $off, $vLen);
            $off += $vLen;
        }
        return $map;
    }

    // ==================== 4. ChaCha20 & Utilities ====================

    private static function add32($a, $b)
    {
        $lo = ($a & 0xffff) + ($b & 0xffff);
        $hi = (($a >> 16) & 0xffff) + (($b >> 16) & 0xffff) + ($lo >> 16);
        return (($hi & 0xffff) << 16) | ($lo & 0xffff);
    }

    private static function rotl32($v, $n)
    {
        $left = ($v << $n) & 0xffffffff;
        $right = ($v >> (32 - $n)) & ((1 << $n) - 1);
        return $left | $right;
    }

    private static function qr(&$w, $a, $b, $c, $d)
    {
        $w[$a] = self::add32($w[$a], $w[$b]); $w[$d] = self::rotl32($w[$d] ^ $w[$a], 16);
        $w[$c] = self::add32($w[$c], $w[$d]); $w[$b] = self::rotl32($w[$b] ^ $w[$c], 12);
        $w[$a] = self::add32($w[$a], $w[$b]); $w[$d] = self::rotl32($w[$d] ^ $w[$a], 8);
        $w[$c] = self::add32($w[$c], $w[$d]); $w[$b] = self::rotl32($w[$b] ^ $w[$c], 7);
    }

    public static function chacha20Xor($key, $counter, $nonce, $src)
    {
        $k = array_values(unpack('V8', $key));
        $n = array_values(unpack('V3', $nonce));
        $s = array(
            0x61707865, 0x3320646e, 0x79622d32, 0x6b206574,
            $k[0], $k[1], $k[2], $k[3], $k[4], $k[5], $k[6], $k[7],
            0, $n[0], $n[1], $n[2]
        );
        $len = self::byteLen($src);
        $out = '';
        for ($off = 0; $off < $len; $off += 64) {
            $s[12] = $counter & 0xffffffff;
            $counter++;
            $w = $s;
            for ($r = 0; $r < 10; $r++) {
                self::qr($w, 0, 4, 8, 12);  self::qr($w, 1, 5, 9, 13);
                self::qr($w, 2, 6, 10, 14); self::qr($w, 3, 7, 11, 15);
                self::qr($w, 0, 5, 10, 15); self::qr($w, 1, 6, 11, 12);
                self::qr($w, 2, 7, 8, 13);  self::qr($w, 3, 4, 9, 14);
            }
            $block = '';
            for ($i = 0; $i < 16; $i++) {
                $block .= pack('V', self::add32($w[$i], $s[$i]));
            }
            $chunk = self::byteSub($src, $off, 64);
            $out .= ($chunk ^ self::byteSub($block, 0, self::byteLen($chunk)));
        }
        return $out;
    }

    private static function readU32($raw, $off)
    {
        $u = unpack('Nv', self::byteSub($raw, $off, 4));
        return (float) sprintf('%u', $u['v']);
    }

    private static function constantTimeEquals($a, $b)
    {
        if (function_exists('hash_equals')) {
            return hash_equals($a, $b);
        }
        $len = self::byteLen($a);
        if ($len !== self::byteLen($b)) {
            return false;
        }
        $diff = 0;
        for ($i = 0; $i < $len; $i++) {
            $diff |= ord($a[$i]) ^ ord($b[$i]);
        }
        return $diff === 0;
    }

    private static function randomBytes($length)
    {
        if (function_exists('random_bytes')) {
            return random_bytes($length);
        }
        if (function_exists('openssl_random_pseudo_bytes')) {
            $b = openssl_random_pseudo_bytes($length);
            if ($b !== false) {
                return $b;
            }
        }
        $out = '';
        for ($i = 0; $i < $length; $i++) {
            $out .= chr(mt_rand(0, 255));
        }
        return $out;
    }

    public static function byteLen($s)
    {
        return function_exists('mb_strlen') ? mb_strlen($s, '8bit') : strlen($s);
    }

    public static function byteSub($s, $offset, $length)
    {
        return function_exists('mb_substr') ? mb_substr($s, $offset, $length, '8bit') : substr($s, $offset, $length);
    }
}
