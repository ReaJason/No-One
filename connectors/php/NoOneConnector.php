<?php
if (!class_exists('NoOneBytes', false)) {
    class NoOneBytes
    {
        public $data;
        public function __construct($data) { $this->data = $data; }
    }
}
if (!class_exists('NoOneInt64', false)) {
    class NoOneInt64
    {
        public $value;
        public function __construct($value) { $this->value = $value; }
    }
}
if (!class_exists('NoOneList', false)) {
    class NoOneList
    {
        public $items;
        public function __construct($items = array()) { $this->items = is_array($items) ? array_values($items) : array(); }
    }
}
class NoOneConnector
{
    const HEADER_SIZE = 48;
    const NONCE_SIZE = 12;
    const TAG_SIZE = 16;
    const MIN_FRAME_SIZE = 76;
    const PROTOCOL_VER = 5;
    const FLAG_RESPONSE = 0x01;
    const FLAG_GZIP = 0x08;
    const FLAG_BOOTSTRAP = 0x20;
    const FLAG_DUPLEX = 0x40;
    const DOMAIN_STATELESS = 0x50;
    const SUITE_AES_GCM = 1;
    const SUITE_AES_CTR_HMAC = 2;
    const SUITE_CHACHA_HMAC = 4;

    const MAX_PAYLOAD_BYTES = 262144;
    const MAX_CACHED_PLUGINS = 16;
    const MAX_CACHE_BYTES = 2097152;
    const MAX_RESULT_BYTES = 4194304;
    const MAX_ERROR_DETAIL = 512;
    const MAX_FRAME_PAYLOAD = 1048576;
    const MAX_SKEW_SEC = 120;
    const MAX_NTLV_DEPTH = 16;
    const MAX_NTLV_ELEMENTS = 16384;
    const MAX_SAFE_INT64 = 9007199254740991;
    const FLAG_INLINE = 4;
    const FLAG_ERROR = 16;
    const MODE_UNARY = 0;
    const MODE_HANDSHAKE = 1;
    const MODE_KEEPALIVE = 7;
    const MODE_POLICY = 8;

    public $siteBaseID;
    public $endpointID;
    public $c2eEncKey;
    public $c2eMacKey;
    public $e2cEncKey;
    public $e2cMacKey;
    public $bootInstanceID;
    private $runtimeFlags;
    private $replayRing;
    private $replayNext;
    private $replayCount;

    public $magic;
    public $encKey;
    public $macKey;
    private $cacheMode;
    private $apcuPrefix;
    private $pluginCache; // ordered associative array: oldest first, MRU last
    private $cacheBytes;

    private $installedCollector;

    public function __construct($psk, $siteBaseID = null, $runtimeFlags = 0, $installedCollector = null, $forceCacheMode = null)
    {
        if (!is_string($psk) || strlen($psk) !== 32) throw new InvalidArgumentException('PSK must be 32 bytes');
        if ($siteBaseID === 'process_mem' || $siteBaseID === 'ephemeral' || $siteBaseID === 'apcu' || $siteBaseID === 'apc') {
            $forceCacheMode = $siteBaseID;
            if ($runtimeFlags instanceof Closure) $installedCollector = $runtimeFlags;
            $siteBaseID = null;
            $runtimeFlags = 0;
        } elseif ($runtimeFlags instanceof Closure && $installedCollector === null) {
            $installedCollector = $runtimeFlags;
            $runtimeFlags = 0;
        }
        if ($installedCollector !== null && !($installedCollector instanceof Closure)) throw new InvalidArgumentException('installed collector must be Closure');
        if ($siteBaseID === null) $siteBaseID = substr(hash('sha256', 'NNEP2-EP' . $psk, true), 0, 12);
        if (!is_string($siteBaseID) || strlen($siteBaseID) !== 12) throw new InvalidArgumentException('SiteBaseID must be 12 bytes');
        $this->cacheMode = $forceCacheMode !== null ? $forceCacheMode : self::detectCacheMode();
        if ($this->cacheMode !== 'process_mem' && $this->cacheMode !== 'ephemeral' && $this->cacheMode !== 'apcu' && $this->cacheMode !== 'apc') throw new InvalidArgumentException('invalid cache mode');
        $this->siteBaseID = $siteBaseID;
        $this->runtimeFlags = (int) $runtimeFlags;
        $this->installedCollector = $installedCollector;
        $prk = hash_hmac('sha256', $psk, $siteBaseID, true);
        $this->magic = substr(hash_hmac('sha256', "nnep5/magic\x01", $prk, true), 0, 2);
        $this->c2eEncKey = hash_hmac('sha256', "nnep5/c2e/enc\x01", $prk, true);
        $this->c2eMacKey = hash_hmac('sha256', "nnep5/c2e/mac\x01", $prk, true);
        $this->e2cEncKey = hash_hmac('sha256', "nnep5/e2c/enc\x01", $prk, true);
        $this->e2cMacKey = hash_hmac('sha256', "nnep5/e2c/mac\x01", $prk, true);
        $this->endpointID = $siteBaseID . "\0\0\0\0";
        $this->bootInstanceID = bin2hex(self::randomBytes(8));
        $this->apcuPrefix = 'rt5:' . substr(hash('sha256', get_class($this) . ':' . $this->magic), 0, 16) . ':';
        $this->pluginCache = array();
        $this->cacheBytes = 0;
        $this->replayRing = array_fill(0, 256, null);
        $this->replayNext = 0;
        $this->replayCount = 0;
    }

    private static function detectCacheMode()
    {
        if (function_exists('apcu_fetch') && (!function_exists('apcu_enabled') || apcu_enabled())) return 'apcu';
        if (function_exists('apc_fetch')) return 'apc';
        if (extension_loaded('swoole') || extension_loaded('openswoole') || getenv('RR_MODE')) return 'process_mem';
        return 'ephemeral';
    }

    private function isResident() { return $this->cacheMode === 'process_mem'; }
    private function hasSharedCache() { return $this->cacheMode === 'apcu' || $this->cacheMode === 'apc'; }

    public static function openSuite($suite, $encKey, $macKey, $nonce, $aad, $ct, $tag)
    {
        $rawFlag = defined('OPENSSL_RAW_DATA') ? OPENSSL_RAW_DATA : true;
        if ($suite === self::SUITE_AES_GCM) {
            if (PHP_VERSION_ID < 70100 || !function_exists('openssl_decrypt')) return null;
            $plain = @openssl_decrypt($ct, 'aes-128-gcm', substr($encKey, 0, 16), $rawFlag, $nonce, $tag, $aad);
            return $plain === false ? null : $plain;
        }
        if ($suite === self::SUITE_AES_CTR_HMAC) {
            if (!function_exists('openssl_decrypt')) return null;
            $want = substr(hash_hmac('sha256', $aad . $ct, $macKey, true), 0, 16);
            if (!self::constantTimeEquals($want, $tag)) return null;
            if ($ct === '') return '';
            $plain = @openssl_decrypt($ct, 'aes-128-ctr', substr($encKey, 0, 16), $rawFlag, $nonce . "\x00\x00\x00\x01");
            return $plain === false ? null : $plain;
        }
        if ($suite === self::SUITE_CHACHA_HMAC) {
            $want = substr(hash_hmac('sha256', $aad . $ct, $macKey, true), 0, 16);
            if (!self::constantTimeEquals($want, $tag)) return null;
            return self::chacha20Xor($encKey, 1, $nonce, $ct);
        }
        return null;
    }

    public static function buildImplicitAAD($domain, $dir, $suite, $bodyLen, $outerNonce)
    {
        return chr($domain & 0xff) . chr($dir & 0xff) . chr($suite & 0xff) . pack('N', $bodyLen) . $outerNonce;
    }

    public static function sealSuite($suite, $encKey, $macKey, $nonce, $aad, $plain)
    {
        $rawFlag = defined('OPENSSL_RAW_DATA') ? OPENSSL_RAW_DATA : true;
        if ($suite === self::SUITE_AES_GCM) {
            $tag = '';
            $ct = @openssl_encrypt($plain, 'aes-128-gcm', substr($encKey, 0, 16), $rawFlag, $nonce, $tag, $aad, 16);
            if ($ct === false || strlen($tag) !== 16) throw new RuntimeException('aes-128-gcm encrypt failed');
            return $nonce . $ct . $tag;
        }
        if ($suite === self::SUITE_AES_CTR_HMAC) {
            $ct = $plain === '' ? '' : @openssl_encrypt($plain, 'aes-128-ctr', substr($encKey, 0, 16), $rawFlag, $nonce . "\x00\x00\x00\x01");
            if ($ct === false) throw new RuntimeException('aes-128-ctr encrypt failed');
            return $nonce . $ct . substr(hash_hmac('sha256', $aad . $ct, $macKey, true), 0, 16);
        }
        $ct = self::chacha20Xor($encKey, 1, $nonce, $plain);
        return $nonce . $ct . substr(hash_hmac('sha256', $aad . $ct, $macKey, true), 0, 16);
    }

    public function handleInboundFrame($wire, $nowUnixSec)
    {
        if (!is_string($wire)) return null;
        $len = strlen($wire);
        if ($len < self::MIN_FRAME_SIZE || $len > self::MIN_FRAME_SIZE + self::MAX_FRAME_PAYLOAD) return null;
        $outerNonce = substr($wire, 0, self::NONCE_SIZE);
        $innerLen = $len - self::NONCE_SIZE - self::TAG_SIZE;
        $ct = substr($wire, self::NONCE_SIZE, $innerLen);
        $tag = substr($wire, -self::TAG_SIZE);
        $inner = null;
        $suite = 0;
        $suites = array(self::SUITE_AES_GCM, self::SUITE_AES_CTR_HMAC, self::SUITE_CHACHA_HMAC);
        foreach ($suites as $cand) {
            $aad = self::buildImplicitAAD(self::DOMAIN_STATELESS, 0, $cand, $innerLen, $outerNonce);
            $dec = self::openSuite($cand, $this->c2eEncKey, $this->c2eMacKey, $outerNonce, $aad, $ct, $tag);
            if ($dec !== null && strlen($dec) === $innerLen && ord($dec[4]) === $cand) {
                $inner = $dec;
                $suite = $cand;
                break;
            }
        }
        if ($inner === null || substr($inner, 0, 2) !== $this->magic) return null;
        $vm = ord($inner[2]);
        $mode = $vm & 15;
        $inFlags = ord($inner[3]);
        if (($vm >> 4) !== self::PROTOCOL_VER || $mode > self::MODE_POLICY || ($inFlags & 1) !== 0 || ($inFlags & (self::FLAG_BOOTSTRAP | self::FLAG_DUPLEX)) !== 0 || substr($inner, 8, 12) !== $this->siteBaseID) return null;
        $payloadLen = (ord($inner[5]) << 16) | (ord($inner[6]) << 8) | ord($inner[7]);
        if ($payloadLen > self::MAX_FRAME_PAYLOAD || $payloadLen !== $innerLen - self::HEADER_SIZE) return null;
        $now = $nowUnixSec > 0 ? (float) $nowUnixSec : (float) time();
        $nonce = substr($inner, 24, 12);
        if (abs($now - self::readU32($inner, 24)) > 120.0) return null;
        if (!$this->acceptNonce($nonce)) return null;
        $plain = substr($inner, self::HEADER_SIZE);
        if (($inFlags & self::FLAG_GZIP) !== 0 && $plain !== '') {
            $plain = self::gunzipBounded($plain, self::MAX_FRAME_PAYLOAD);
            if ($plain === null) return null;
        }
        $trace = substr($inner, 36, 12);
        if ($mode === self::MODE_KEEPALIVE && $payloadLen === 0) return $this->packResponse($mode, $suite, '', 0, $trace, $now, $nonce);
        if ($mode !== self::MODE_UNARY && $mode !== self::MODE_HANDSHAKE) return null;
        $req = self::decodeMap($plain);
        if (!is_array($req)) return null;
        try {
            $resp = $mode === self::MODE_HANDSHAKE ? $this->handshake($req) : $this->dispatch($req);
        } catch (Throwable $e) {
            $resp = self::errResp('exec_failed', $e->getMessage());
        } catch (Exception $e) {
            $resp = self::errResp('exec_failed', $e->getMessage());
        }
        $resp['boot_instance_id'] = $this->bootInstanceID;
        $flags = (isset($resp['status']) && $resp['status'] === 'error') ? self::FLAG_ERROR : 0;
        $out = self::encodeMap($resp);
        if (strlen($out) > self::MAX_FRAME_PAYLOAD) {
            $out = self::encodeMap(self::errResp('result_too_large', null));
            $flags = self::FLAG_ERROR;
        }
        if ($mode === self::MODE_UNARY && strlen($out) >= 1024 && function_exists('gzencode')) {
            $gz = @gzencode($out, 1);
            if (is_string($gz) && strlen($gz) <= (int) ((strlen($out) * 85) / 100)) {
                $out = $gz;
                $flags |= self::FLAG_GZIP;
            }
        }
        return $this->packResponse($mode, $suite, $out, $flags, $trace, $now, $nonce);
    }

    private static function gunzipBounded($data, $maxBytes)
    {
        if (!is_string($data) || strlen($data) < 18 || ord($data[0]) !== 0x1f || ord($data[1]) !== 0x8b || ord($data[2]) !== 8) return null;
        if (PHP_VERSION_ID >= 50400 && function_exists('gzdecode')) {
            $out = @gzdecode($data, $maxBytes + 1);
            return (is_string($out) && strlen($out) <= $maxBytes) ? $out : null;
        }
        if (!function_exists('gzinflate')) return null;
        $flg = ord($data[3]);
        $off = 10;
        $len = strlen($data);
        if (($flg & 4) !== 0) {
            if ($off + 2 > $len) return null;
            $xlen = ord($data[$off]) | (ord($data[$off + 1]) << 8);
            $off += 2 + $xlen;
        }
        if (($flg & 8) !== 0) {
            $z = strpos($data, "\0", $off);
            if ($z === false) return null;
            $off = $z + 1;
        }
        if (($flg & 16) !== 0) {
            $z = strpos($data, "\0", $off);
            if ($z === false) return null;
            $off = $z + 1;
        }
        if (($flg & 2) !== 0) $off += 2;
        if ($off > $len - 8) return null;
        $out = @gzinflate(substr($data, $off, $len - 8 - $off), $maxBytes + 1);
        return (is_string($out) && strlen($out) <= $maxBytes) ? $out : null;
    }

    private function acceptNonce($nonce)
    {
        if ($this->hasSharedCache()) return $this->shmAdd($this->apcuPrefix . 'n:' . bin2hex($nonce), 1, 240);
        if (!$this->isResident()) return true;
        $key = bin2hex($nonce);
        $limit = $this->replayCount < 256 ? $this->replayCount : 256;
        for ($i = 0; $i < $limit; $i++) if ($this->replayRing[$i] === $key) return false;
        $this->replayRing[$this->replayNext] = $key;
        $this->replayNext = ($this->replayNext + 1) % 256;
        if ($this->replayCount < 256) $this->replayCount++;
        return true;
    }

    private function packResponse($mode, $suite, $plain, $flags, $trace, $now, $reqNonce)
    {
        $flags |= 1;
        $ts = $now > 0 ? (int) $now : self::readU32($reqNonce, 0);
        $nonce = pack('N', $ts) . self::randomBytes(8);
        $n = strlen($plain);
        $len3 = chr(($n >> 16) & 255) . chr(($n >> 8) & 255) . chr($n & 255);
        $h = $this->magic . chr((self::PROTOCOL_VER << 4) | $mode) . chr($flags) . chr($suite) . $len3 . $this->endpointID . $nonce . $trace;
        $inner = $h . $plain;
        $outerNonce = self::randomBytes(self::NONCE_SIZE);
        $aad = self::buildImplicitAAD(self::DOMAIN_STATELESS, 1, $suite, strlen($inner), $outerNonce);
        return self::sealSuite($suite, $this->e2cEncKey, $this->e2cMacKey, $outerNonce, $aad, $inner);
    }

    public function protocolKeys()
    {
        return array('magic' => $this->magic, 'c2e_enc' => $this->c2eEncKey, 'c2e_mac' => $this->c2eMacKey, 'e2c_enc' => $this->e2cEncKey, 'e2c_mac' => $this->e2cMacKey);
    }
    private static function runtimeLabel() { return 'php ' . PHP_VERSION; }

    private function handshake($req)
    {
        if (!isset($req['ver']) || self::numeric($req['ver']) !== 5.0) return self::errResp('version_mismatch', null);
        $swoole = extension_loaded('swoole') || extension_loaded('openswoole');
        $resident = $this->isResident();
        $caps = array(
            'memory_resident' => $resident,
            'local_cache_store' => $resident ? 'process_mem' : ($this->hasSharedCache() ? $this->cacheMode : 'none'),
            'websocket_upgrade' => false,
            'http2_trailers' => false,
            'chunked_streaming' => false,
            'reverse_outbound' => false,
            'stream_staged' => false,
            'host_track' => '',
            'gzip_supported' => function_exists('gzdecode') || function_exists('gzinflate'),
        );
        return array(
            'status' => 'ok', 'boot_instance_id' => $this->bootInstanceID,
            'runtime' => array('language' => 'php', 'version' => PHP_VERSION, 'container' => php_sapi_name(), 'os' => PHP_OS, 'arch' => PHP_INT_SIZE === 8 ? 'amd64' : '386', 'work_dir' => (string) getcwd(), 'path_sep' => DIRECTORY_SEPARATOR, 'worker_model' => $resident ? 'resident' : 'request', 'reactive' => $swoole || ($this->runtimeFlags & 1) !== 0),
            'capabilities' => $caps,
            'limits' => array('max_payload_bytes' => self::MAX_PAYLOAD_BYTES, 'max_cache_bytes' => self::MAX_CACHE_BYTES, 'max_cached_plugins' => self::MAX_CACHED_PLUGINS),
            'cached_plugins' => new NoOneList($this->cachedPluginIDs()),
            'cache_mode' => $this->cacheMode === 'ephemeral' ? 'none' : $this->cacheMode,
            'builtin_apis' => array('sys.env_probe', 'fs.stat_read', 'log.tail'),
        );
    }

    private function cachedPluginIDs()
    {
        $out = array();
        foreach ($this->cacheListMRU() as $e) $out[] = $e['id'] . '@' . $e['ver'];
        return $out;
    }

    private function dispatch($req)
    {
        $op = self::text(isset($req['op']) ? $req['op'] : '');
        if ($op === 'handshake') return $this->handshake($req);
        if ($op === 'ping') return array('status' => 'ok', 'pong' => '1', 'runtime' => self::runtimeLabel());
        if ($op === 'echo') { $r = $req; unset($r['op']); $r['status'] = 'ok'; $r['runtime'] = self::runtimeLabel(); return $r; }
        if ($op === 'transport_stage') return self::errResp('capability_unsupported', null);
        if ($this->installedCollector !== null && $op !== 'plugin_exec' && !($op === 'api.call' && self::text(isset($req['method']) ? $req['method'] : '') === 'sys.env_probe')) return self::errResp('operation_denied', null);
        if ($op === 'api.call') return $this->handleAPI(self::text(isset($req['method']) ? $req['method'] : ''), isset($req['args']) && is_array($req['args']) ? $req['args'] : array());
        if ($op === 'plugin_load') return $this->handlePluginLoad($req);
        if ($op === 'plugin_exec') return $this->handlePluginExec($req);
        if ($op === 'plugin_list') return $this->handlePluginList();
        if ($op === 'plugin_unload') return $this->handlePluginUnload($req);
        return self::errResp('unknown_op', null);
    }

    private function handleAPI($method, $args)
    {
        if ($method === 'sys.env_probe') {
            if ($this->installedCollector !== null) {
                $out = self::invokePluginSafe($this->installedCollector, 'exec', $args);
                if ($out['error'] !== null || !is_array($out['value'])) return self::errResp('exec_failed', null);
                return self::dataResp($out['value']);
            }
            $hs = $this->handshake(array('ver' => 5));
            $env = self::environment();
            $cwd = (string) getcwd();
            $data = array(
                'runtime' => $hs['runtime'], 'language' => 'php', 'version' => PHP_VERSION,
                'os' => PHP_OS, 'arch' => PHP_INT_SIZE === 8 ? 'amd64' : '386',
                'work_dir' => $cwd, 'path_sep' => DIRECTORY_SEPARATOR,
                'env' => $env, 'environment' => $env,
                'memory_bytes' => memory_get_usage(true), 'temp_dir' => sys_get_temp_dir(),
            );
            $total = @disk_total_space($cwd);
            $free = @disk_free_space($cwd);
            if ($total !== false && $free !== false) {
                $mount = $cwd;
                while (dirname($mount) !== $mount) $mount = dirname($mount);
                $data['disk_total_bytes'] = new NoOneInt64(sprintf('%.0f', $total));
                $data['disk_free_bytes'] = new NoOneInt64(sprintf('%.0f', $free));
                $data['mounts'] = array(array('path' => $mount, 'total_bytes' => new NoOneInt64(sprintf('%.0f', $total)), 'free_bytes' => new NoOneInt64(sprintf('%.0f', $free))));
            }
            return self::dataResp($data);
        }
        if ($method !== 'fs.stat_read' && $method !== 'log.tail') return self::errResp('unknown_api', null);
        $raw = self::text(isset($args['path']) ? $args['path'] : '');
        $action = self::text(isset($args['action']) ? $args['action'] : 'read');
        if ($raw === '' && !($method === 'fs.stat_read' && $action === 'list')) return self::errResp('invalid_argument', 'path is required');
        if ($raw === '') $raw = getcwd();
        $resolved = self::resolveAPIPath($raw);
        $roots = isset($args['allowed_roots']) ? $args['allowed_roots'] : '';
        if (!self::withinRoots($resolved, $roots)) return self::errResp('permission_denied', null);
        if (!file_exists($resolved)) return self::errResp('path_not_found', null);
        if (is_dir($resolved)) {
            if ($method !== 'fs.stat_read') return self::errResp('not_a_file', null);
            if ($action === 'stat') return self::dataResp(self::fileStat($resolved));
            $page = max(1, self::integer(isset($args['page']) ? $args['page'] : 1, 1));
            $pageSize = max(1, min(500, self::integer(isset($args['page_size']) ? $args['page_size'] : 100, 100)));
            $names = scandir($resolved); $entries = array();
            foreach ($names as $name) if ($name !== '.' && $name !== '..') $entries[] = self::fileStat($resolved . DIRECTORY_SEPARATOR . $name);
            $total = count($entries); $slice = array_slice($entries, ($page - 1) * $pageSize, $pageSize);
            return self::dataResp(array('ok' => '1', 'resolved_path' => $resolved, 'entries' => new NoOneList($slice), 'total' => $total, 'page' => $page, 'page_size' => $pageSize, 'has_more' => $page * $pageSize < $total));
        }
        $stat = self::fileStat($resolved);
        if ($method === 'fs.stat_read' && $action === 'stat') return self::dataResp($stat);
        if ($method === 'fs.stat_read' && $action === 'hash') { $stat['sha256'] = hash_file('sha256', $resolved); $stat['md5'] = md5_file($resolved); return self::dataResp($stat); }
        $offset = self::integer(isset($args['offset']) ? $args['offset'] : 0, 0);
        if ($offset === null) return self::errResp('invalid_argument', 'offset must be an integer');
        $limit = max(1, min(262144, self::integer(isset($args['limit']) ? $args['limit'] : (isset($args['length']) ? $args['length'] : 65536), 65536)));
        $size = (float) filesize($resolved);
        if ($offset < 0 || $offset > $size) return self::errResp('invalid_range', null);
        $fp = fopen($resolved, 'rb');
        if ($fp === false) return self::errResp('permission_denied', null);
        if (!self::seekFile($fp, $offset)) { fclose($fp); return self::errResp('io_error', null); }
        $content = $offset === $size ? '' : stream_get_contents($fp, (int) min($limit, $size - $offset));
        fclose($fp);
        if ($content === false) return self::errResp('io_error', null);
        $n = strlen($content);
        $stat['content'] = new NoOneBytes($content); $stat['content_hex'] = bin2hex($content);
        $stat['offset'] = $offset; $stat['next_offset'] = $offset + $n; $stat['eof'] = $offset + $n >= $size;
        return self::dataResp($stat);
    }

    private static function fileStat($path)
    {
        $isDir = is_dir($path);
        return array('ok' => '1', 'name' => basename($path), 'path' => $path, 'resolved_path' => $path, 'type' => $isDir ? 'dir' : (is_link($path) ? 'symlink' : 'file'), 'size' => $isDir ? 0 : (float) filesize($path), 'file_size' => $isDir ? 0 : (float) filesize($path), 'mtime' => (int) filemtime($path), 'readable' => is_readable($path), 'writable' => is_writable($path));
    }

    private static function environment()
    {
        $out = array();
        $names = array('APP_ENV', 'HOSTNAME', 'OS', 'PATH', 'HOME', 'USER', 'TEMP', 'TMP', 'COMPUTERNAME', 'PROCESSOR_ARCHITECTURE');
        foreach ($names as $name) { $v = getenv($name); if ($v !== false && $v !== '') $out[$name] = $v; }
        return $out;
    }

    private static function resolveAPIPath($path)
    {
        $real = realpath($path);
        if ($real !== false) return $real;
        if ($path === '') return false;
        if ($path[0] !== '/' && !preg_match('/^[A-Za-z]:[\\\\\/]/', $path)) $path = getcwd() . DIRECTORY_SEPARATOR . $path;
        return $path;
    }

    private static function withinRoots($path, $roots)
    {
        if ($roots === null) return true;
        if ($roots instanceof NoOneBytes || is_scalar($roots)) $roots = preg_split('/[\r\n,;]+/', self::text($roots));
        if (!is_array($roots)) return false;
        $path = rtrim(str_replace('\\', '/', $path), '/');
        $checked = 0;
        foreach ($roots as $value) {
            $raw = trim(self::text($value));
            if ($raw === '') continue;
            $checked++;
            $real = realpath($raw);
            if ($real === false) continue;
            $root = rtrim(str_replace('\\', '/', $real), '/');
            if ($root === '') $root = '/';
            if ($path === $root || strpos($path, $root === '/' ? '/' : $root . '/') === 0) return true;
        }
        return $checked === 0;
    }

    private static function dataResp($data) { return array('status' => 'ok', 'runtime' => self::runtimeLabel(), 'data' => $data); }
    private static function numeric($v) { return $v instanceof NoOneInt64 ? $v->value : (float) $v; }
    private static function text($v) { return $v instanceof NoOneBytes ? $v->data : (is_scalar($v) ? (string) $v : ''); }
    private static function integer($v, $default)
    {
        if ($v === null || $v === '') return $default;
        $text = $v instanceof NoOneInt64 ? $v->value : self::text($v);
        if (!is_int($text) && !is_float($text) && !is_string($text)) return $default;
        if (is_string($text) && preg_match('/^-?(?:0|[1-9][0-9]*)$/', $text) !== 1) return $default;
        $n = (float) $text;
        if (!is_finite($n) || floor($n) != $n || abs($n) > self::MAX_SAFE_INT64) return $default;
        return $n;
    }
    private static function seekFile($fp, $offset)
    {
        if ($offset <= 0) return true;
        if (PHP_INT_SIZE >= 8) return fseek($fp, (int) $offset, SEEK_SET) === 0;
        if (fseek($fp, 0, SEEK_SET) !== 0) return false;
        while ($offset > 1073741824.0) {
            if (fseek($fp, 1073741824, SEEK_CUR) !== 0) return false;
            $offset -= 1073741824.0;
        }
        return fseek($fp, (int) $offset, SEEK_CUR) === 0;
    }
    private static function boolArg($v) { return $v === true || $v === 1 || $v === '1' || $v === 'true'; }
    private static function argText($req, $key, $default) { return isset($req[$key]) ? self::text($req[$key]) : $default; }

    private function handlePluginLoad($req)
    {
        if (!$this->isResident() && !$this->hasSharedCache()) return self::errResp('cache_unsupported', null);
        $id = self::argText($req, 'plugin_id', ''); $ver = self::argText($req, 'plugin_ver', '');
        $payload = self::bytes(isset($req['payload']) ? $req['payload'] : null);
        $loaded = $this->loadPlugin($id, $ver, $payload, isset($req['sha256']) ? self::bytes($req['sha256']) : null);
        if (isset($loaded['error'])) return self::errResp($loaded['error'], $loaded['detail']);
        $r = array('status' => 'ok', 'runtime' => self::runtimeLabel(), 'plugin_id' => $id, 'plugin_ver' => $ver, 'already_loaded' => $loaded['loaded'] ? '0' : '1');
        if (count($loaded['evicted'])) $r['evicted'] = implode(',', $loaded['evicted']);
        return $r;
    }

    private function loadPlugin($id, $ver, $payload, $expect, $needFn = false)
    {
        if (!self::isValidPluginId($id)) return array('error' => 'invalid_plugin_id', 'detail' => null);
        if (!self::isValidPluginVer($ver)) return array('error' => 'invalid_plugin_ver', 'detail' => null);
        if ($payload === '' || strlen($payload) > self::MAX_PAYLOAD_BYTES) return array('error' => 'invalid_payload', 'detail' => null);
        $sha = hash('sha256', $payload, true);
        if ($expect !== null && (strlen($expect) !== 32 || !self::constantTimeEquals($sha, $expect))) return array('error' => 'digest_mismatch', 'detail' => null);
        $old = $this->cacheGet($id, $needFn);
        if ($old !== null && $old['ver'] === $ver && self::constantTimeEquals($old['sha256'], $sha)) { $this->cacheTouch($id); return array('entry' => $old, 'loaded' => false, 'evicted' => array()); }
        $compiled = self::compilePluginSafe($payload);
        if ($compiled['error'] !== null) return array('error' => $compiled['error_code'], 'detail' => $compiled['error']);
        $entry = array('id' => $id, 'ver' => $ver, 'sha256' => $sha, 'size' => strlen($payload), 'hits' => 0, 'fn' => $compiled['fn'], 'src' => $this->hasSharedCache() ? $payload : null);
        return array('entry' => $entry, 'loaded' => true, 'evicted' => $this->cachePut($id, $entry));
    }

    private function handlePluginExec($req)
    {
        $id = self::argText($req, 'plugin_id', ''); $ver = self::argText($req, 'plugin_ver', '');
        $args = isset($req['args']) && is_array($req['args']) ? $req['args'] : array();
        if ($this->installedCollector !== null) {
            if ($id !== 'diag.sys_info' || ($ver !== '1.0.0' && $ver !== '2.0.0')) return self::errResp('operation_denied', null);
            $start = microtime(true);
            $out = self::invokePluginSafe($this->installedCollector, 'exec', $args);
            if ($out['error'] !== null || !is_array($out['value'])) return self::errResp('exec_failed', $out['error']);
            $r = self::dataResp($out['value']);
            $r['plugin_id'] = $id; $r['plugin_ver'] = $ver; $r['cache_hit'] = '0'; $r['duration_ms'] = (string) round((microtime(true) - $start) * 1000); $r['result'] = $out['value'];
            return $r;
        }
        $payload = self::bytes(isset($req['payload']) ? $req['payload'] : null);
        $wantCache = self::boolArg(isset($req['cache']) ? $req['cache'] : false);
        $entry = null; $hit = false; $ephemeral = false;
        if ($payload !== '') {
            if ($wantCache && !$this->isResident() && !$this->hasSharedCache()) return self::errResp('cache_unsupported', null);
            if ($wantCache) {
                $loaded = $this->loadPlugin($id, $ver, $payload, isset($req['sha256']) ? self::bytes($req['sha256']) : null, true);
                if (isset($loaded['error'])) return self::errResp($loaded['error'], $loaded['detail']);
                $entry = $loaded['entry']; $hit = !$loaded['loaded'];
            } else {
                if (!self::isValidPluginId($id) || !self::isValidPluginVer($ver)) return self::errResp('invalid_plugin_id', null);
                if (strlen($payload) > self::MAX_PAYLOAD_BYTES) return self::errResp('payload_too_large', null);
                if (isset($req['sha256']) && !self::constantTimeEquals(hash('sha256', $payload, true), self::bytes($req['sha256']))) return self::errResp('digest_mismatch', null);
                $compiled = self::compilePluginSafe($payload);
                if ($compiled['error'] !== null) return self::errResp($compiled['error_code'], $compiled['error']);
                $entry = array('id' => $id, 'ver' => $ver, 'sha256' => hash('sha256', $payload, true), 'size' => strlen($payload), 'hits' => 0, 'fn' => $compiled['fn']); $ephemeral = true;
            }
        } else {
            if ($this->installedCollector !== null && $id === 'diag.sys_info' && ($ver === '1.0.0' || $ver === '2.0.0')) {
                $entry = array('id' => $id, 'ver' => $ver, 'hits' => 0, 'fn' => $this->installedCollector); $ephemeral = false;
            } else {
                $entry = $this->cacheGet($id, true);
                if ($entry === null) return self::errResp('plugin_not_staged', null);
                if ($ver !== '' && $entry['ver'] !== $ver) return self::errResp('plugin_version_mismatch', null);
                if (isset($req['sha256'])) { $exp = self::bytes($req['sha256']); if (strlen($exp) === 32 && !self::constantTimeEquals($entry['sha256'], $exp)) return self::errResp('plugin_version_mismatch', null); }
                $this->cacheTouch($id); $hit = true;
            }
        }
        $start = microtime(true);
        $out = self::invokePluginSafe($entry['fn'], 'exec', $args);
        if ($ephemeral) self::invokePluginSafe($entry['fn'], 'close', array());
        if ($out['error'] !== null) return self::errResp($out['error_code'], $out['error']);
        if (!is_array($out['value'])) return self::errResp('abi_mismatch', null);
        if (!$ephemeral) $this->cacheIncrementHits($id);
        $r = self::dataResp($out['value']);
        $r['cache_mode'] = $this->cacheMode === 'ephemeral' ? 'none' : $this->cacheMode; $r['cache_count'] = count($this->cacheListMRU());
        $r['plugin_id'] = $id; $r['plugin_ver'] = $entry['ver']; $r['cache_hit'] = $hit ? '1' : '0'; $r['duration_ms'] = (string) round((microtime(true) - $start) * 1000); $r['result'] = $out['value'];
        return $r;
    }

    private function handlePluginList()
    {
        $entries = $this->cacheListMRU(); $ids = array(); $details = array(); $bytes = 0;
        foreach ($entries as $e) { $ids[] = $e['id'] . '@' . $e['ver']; $bytes += $e['size']; $details[] = array('plugin_id' => $e['id'], 'plugin_ver' => $e['ver'], 'hits' => $e['hits'], 'size' => $e['size'], 'sha256' => bin2hex($e['sha256'])); }
        return array('status' => 'ok', 'runtime' => self::runtimeLabel(), 'cache_mode' => $this->cacheMode === 'ephemeral' ? 'none' : $this->cacheMode, 'cache_count' => count($ids), 'cache_cap' => 16, 'cache_bytes' => $bytes, 'cache_max_bytes' => self::MAX_CACHE_BYTES, 'max_payload_bytes' => self::MAX_PAYLOAD_BYTES, 'plugins' => new NoOneList($ids), 'plugin_details' => new NoOneList($details));
    }

    private function handlePluginUnload($req)
    {
        $id = self::argText($req, 'plugin_id', '');
        if ($id !== '*' && !self::isValidPluginId($id)) return self::errResp('invalid_plugin_id', null);
        return array('status' => 'ok', 'runtime' => self::runtimeLabel(), 'unloaded' => $this->cacheUnload($id));
    }

    // ---- Cache Abstraction (L1 process_mem + L2 optional APCu) ----

    private function cacheGet($id, $needFn)
    {
        if (isset($this->pluginCache[$id])) {
            if ($needFn && (!isset($this->pluginCache[$id]['fn']) || !is_callable($this->pluginCache[$id]['fn']))) {
                if (!isset($this->pluginCache[$id]['src']) || !is_string($this->pluginCache[$id]['src'])) {
                    return null;
                }
                $compiled = self::compilePluginSafe($this->pluginCache[$id]['src']);
                if ($compiled['error'] !== null) {
                    return null;
                }
                $this->pluginCache[$id]['fn'] = $compiled['fn'];
            }
            return $this->pluginCache[$id];
        }
        if ($this->hasSharedCache()) {
            $ok = false;
            $raw = $this->shmFetch($this->apcuPrefix . 'p:' . $id, $ok);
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
        if ($this->hasSharedCache()) {
            $idx = $this->apcuReadIndex();
            $pos = array_search($id, $idx, true);
            if ($pos !== false) {
                array_splice($idx, $pos, 1);
                $idx[] = $id;
                $this->shmStore($this->apcuPrefix . '__idx', $idx);
            }
        }
    }

    private function cacheIncrementHits($id)
    {
        if (isset($this->pluginCache[$id])) {
            $this->pluginCache[$id]['hits']++;
        }
        if ($this->hasSharedCache()) {
            $ok = false;
            $raw = $this->shmFetch($this->apcuPrefix . 'p:' . $id, $ok);
            if ($ok && is_array($raw)) {
                $raw['hits']++;
                $this->shmStore($this->apcuPrefix . 'p:' . $id, $raw);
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
            if ($this->hasSharedCache()) {
                $this->shmDelete($this->apcuPrefix . 'p:' . $oldestId);
            }
        }
        $this->pluginCache[$id] = $entry;
        $this->cacheBytes += $entry['size'];

        if ($this->hasSharedCache()) {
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
                $this->shmDelete($this->apcuPrefix . 'p:' . $drop);
                if (!in_array($drop, $evicted, true)) {
                    $evicted[] = $drop;
                }
            }
            $idx[] = $id;
            $stored = $entry;
            $stored['fn'] = null;
            $this->shmStore($this->apcuPrefix . 'p:' . $id, $stored);
            $this->shmStore($this->apcuPrefix . '__idx', $idx);
        }
        return $evicted;
    }

    private function cacheListMRU()
    {
        if ($this->hasSharedCache()) {
            $idx = $this->apcuReadIndex();
            $out = array();
            for ($i = count($idx) - 1; $i >= 0; $i--) {
                $ok = false;
                $raw = $this->shmFetch($this->apcuPrefix . 'p:' . $idx[$i], $ok);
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
            if ($this->hasSharedCache()) {
                $idx = $this->apcuReadIndex();
                $apcuCount = 0;
                foreach ($idx as $pid) {
                    if ($this->shmDelete($this->apcuPrefix . 'p:' . $pid)) {
                        $apcuCount++;
                    }
                }
                $this->shmDelete($this->apcuPrefix . '__idx');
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
        if ($this->hasSharedCache()) {
            $idx = $this->apcuReadIndex();
            $pos = array_search($id, $idx, true);
            if ($pos !== false) {
                array_splice($idx, $pos, 1);
                $this->shmStore($this->apcuPrefix . '__idx', $idx);
                $count = 1;
            }
            if ($this->shmDelete($this->apcuPrefix . 'p:' . $id)) {
                $count = 1;
            }
        }
        return $count;
    }

    private function apcuReadIndex()
    {
        $ok = false;
        $idx = $this->shmFetch($this->apcuPrefix . '__idx', $ok);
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


    private function shmFetch($key, &$ok)
    {
        if ($this->cacheMode === 'apcu') return apcu_fetch($key, $ok);
        if ($this->cacheMode === 'apc') { $v = apc_fetch($key, $ok); return $v; }
        $ok = false; return false;
    }
    private function shmStore($key, $value, $ttl = 0)
    {
        $ttl = $ttl > 0 ? $ttl : 3600;
        if ($this->cacheMode === 'apcu') return apcu_store($key, $value, $ttl);
        if ($this->cacheMode === 'apc') return apc_store($key, $value, $ttl);
        return false;
    }
    private function shmAdd($key, $value, $ttl)
    {
        if ($this->cacheMode === 'apcu') return apcu_add($key, $value, $ttl);
        if ($this->cacheMode === 'apc') return apc_add($key, $value, $ttl);
        return false;
    }
    private function shmDelete($key)
    {
        if ($this->cacheMode === 'apcu') return apcu_delete($key);
        if ($this->cacheMode === 'apc') return apc_delete($key);
        return false;
    }

    private static function errResp($code, $detail)
    {
        $r = array('status' => 'error', 'error' => $code, 'error_code' => $code, 'runtime' => self::runtimeLabel());
        if ($detail !== null && $detail !== '') $r['error_detail'] = substr((string) $detail, 0, self::MAX_ERROR_DETAIL);
        return $r;
    }
    private static function isValidPluginId($s) { return is_string($s) && preg_match('/^[A-Za-z0-9._-]{1,64}$/', $s) === 1; }
    private static function isValidPluginVer($s) { return is_string($s) && preg_match('/^[A-Za-z0-9._+-]{1,32}$/', $s) === 1; }
    private static function bytes($v) { return $v instanceof NoOneBytes ? $v->data : (is_string($v) ? $v : ''); }

    public static function encodeMap($map) { if (!is_array($map)) throw new InvalidArgumentException("map required"); return count($map) === 0 ? "\x07\0\0\0\0" : self::encodeNTLV($map); }
    public static function decodeMap($raw) { if (!is_string($raw) || $raw === '' || ord($raw[0]) !== 7) return null; $v = self::decodeNTLV($raw); return is_array($v) ? $v : null; }
    public static function encodeNTLV($value)
    {
        $elements = array(0); return self::ntlvWrite($value, 0, $elements);
    }
    private static function writeInt64($v)
    {
        if (is_int($v)) $decimal = (string) $v;
        elseif (is_float($v)) {
            if (!is_finite($v) || floor($v) != $v) throw new InvalidArgumentException('invalid int64');
            $decimal = sprintf('%.0f', $v);
        } elseif (is_string($v) && preg_match('/^-?(?:0|[1-9][0-9]*)$/', $v) === 1) $decimal = $v;
        else throw new InvalidArgumentException('invalid int64');
        if ($decimal === '-0') $decimal = '0';
        return "\x03" . self::decimalToInt64Bytes($decimal);
    }
    private static function decimalToInt64Bytes($decimal)
    {
        $negative = $decimal[0] === '-';
        $digits = $negative ? substr($decimal, 1) : $decimal;
        $limit = $negative ? '9223372036854775808' : '9223372036854775807';
        if (strlen($digits) > strlen($limit) || (strlen($digits) === strlen($limit) && strcmp($digits, $limit) > 0)) throw new InvalidArgumentException('int64 overflow');
        $bytes = array_fill(0, 8, 0);
        for ($i = 7; $i >= 0; $i--) {
            $quotient = '';
            $remainder = 0;
            for ($j = 0, $n = strlen($digits); $j < $n; $j++) {
                $value = $remainder * 10 + ord($digits[$j]) - 48;
                $digit = (int) ($value / 256);
                $remainder = $value % 256;
                if ($quotient !== '' || $digit !== 0) $quotient .= chr(48 + $digit);
            }
            $bytes[$i] = $remainder;
            $digits = $quotient === '' ? '0' : $quotient;
        }
        if ($negative) {
            $carry = 1;
            for ($i = 7; $i >= 0; $i--) {
                $value = 255 - $bytes[$i] + $carry;
                $bytes[$i] = $value & 255;
                $carry = $value >> 8;
            }
        }
        $out = '';
        for ($i = 0; $i < 8; $i++) $out .= chr($bytes[$i]);
        return $out;
    }
    private static function int64BytesToDecimal($raw)
    {
        $bytes = array();
        for ($i = 0; $i < 8; $i++) $bytes[$i] = ord($raw[$i]);
        $negative = ($bytes[0] & 128) !== 0;
        if ($negative) {
            $carry = 1;
            for ($i = 7; $i >= 0; $i--) {
                $value = 255 - $bytes[$i] + $carry;
                $bytes[$i] = $value & 255;
                $carry = $value >> 8;
            }
        }
        $decimal = '0';
        for ($i = 0; $i < 8; $i++) {
            $carry = $bytes[$i];
            $out = '';
            for ($j = strlen($decimal) - 1; $j >= 0; $j--) {
                $value = (ord($decimal[$j]) - 48) * 256 + $carry;
                $out = chr(48 + $value % 10) . $out;
                $carry = (int) ($value / 10);
            }
            while ($carry > 0) {
                $out = chr(48 + $carry % 10) . $out;
                $carry = (int) ($carry / 10);
            }
            $decimal = ltrim($out, '0');
            if ($decimal === '') $decimal = '0';
        }
        return $negative && $decimal !== '0' ? '-' . $decimal : $decimal;
    }
    private static function ntlvWrite($v, $depth, &$elements)
    {
        if ($depth > 16 || ++$elements[0] > 16384) throw new InvalidArgumentException('NTLV limits exceeded');
        if ($v === null) return "\0";
        if (is_bool($v)) return "\x01" . ($v ? "\x01" : "\0");
        if ($v instanceof NoOneInt64) return self::writeInt64($v->value);
        if ($v instanceof NoOneList) {
            $out = "\x06" . pack('N', count($v->items));
            foreach ($v->items as $item) $out .= self::ntlvWrite($item, $depth + 1, $elements);
            return $out;
        }
        if (is_int($v) || is_float($v)) {
            if (!is_finite((float) $v) || floor((float) $v) != (float) $v) throw new InvalidArgumentException('invalid integer');
            if ($v >= -2147483648 && $v <= 2147483647) return "\x02" . pack('N', (int) $v);
            return self::writeInt64($v);
        }
        if ($v instanceof NoOneBytes) return "\x05" . pack('N', strlen($v->data)) . $v->data;
        if (is_string($v)) return "\x04" . pack('N', strlen($v)) . $v;
        if (is_object($v)) $v = get_object_vars($v);
        if (is_array($v)) {
            $out = self::isList($v) ? "\x06" . pack('N', count($v)) : "\x07" . pack('N', count($v));
            if (self::isList($v)) { foreach ($v as $item) $out .= self::ntlvWrite($item, $depth + 1, $elements); return $out; }
            $keys = array(); foreach ($v as $k => $ignored) $keys[] = (string) $k; sort($keys, SORT_STRING);
            foreach ($keys as $k) { if (strlen($k) > 65535) throw new InvalidArgumentException('map key too long'); $out .= pack('n', strlen($k)) . $k . self::ntlvWrite($v[$k], $depth + 1, $elements); }
            return $out;
        }
        throw new InvalidArgumentException('unsupported NTLV type');
    }
    public static function decodeNTLV($raw)
    {
        if (!is_string($raw) || $raw === '') return null;
        $state = new stdClass(); $state->data = $raw; $state->off = 0; $state->elements = 0; $state->error = false;
        try { $v = self::ntlvRead($state, 0); } catch (Exception $e) { return null; }
        if ($state->error || $state->off != strlen($raw)) return null;
        return $v;
    }

    private static function ntlvRead($s, $depth)
    {
        $s->off = (int) $s->off;
        if ($depth > 16 || (++$s->elements) > 16384 || $s->off >= strlen($s->data)) throw new InvalidArgumentException('NTLV limits');
        $tag = ord($s->data[$s->off++]);
        if ($tag === 0) return null;
        if ($tag === 1) { if ($s->off >= strlen($s->data)) throw new InvalidArgumentException('bool'); $b = ord($s->data[$s->off++]); if ($b > 1) throw new InvalidArgumentException('bool'); return $b === 1; }
        if ($tag === 2) { if (strlen($s->data) - $s->off < 4) throw new InvalidArgumentException('int32'); $v = self::readU32($s->data, $s->off); $s->off += 4; return $v >= 2147483648 ? $v - 4294967296.0 : $v; }
        if ($tag === 3) {
            if (strlen($s->data) - $s->off < 8) throw new InvalidArgumentException('int64');
            $raw = substr($s->data, $s->off, 8);
            $s->off += 8;
            $decimal = self::int64BytesToDecimal($raw);
            $number = (float) $decimal;
            if (abs($number) <= self::MAX_SAFE_INT64) $value = $number;
            elseif (PHP_INT_SIZE >= 8) $value = (int) $decimal;
            else $value = $decimal;
            return new NoOneInt64($value);
        }
        if ($tag === 4 || $tag === 5) { if (strlen($s->data) - $s->off < 4) throw new InvalidArgumentException('length field'); $n = self::readU32($s->data, $s->off); $s->off += 4; if ($n > strlen($s->data) - $s->off) throw new InvalidArgumentException('length'); $v = substr($s->data, $s->off, $n); $s->off += $n; return $tag === 4 ? $v : new NoOneBytes($v); }
        if ($tag === 6 || $tag === 7) {
            if (strlen($s->data) - $s->off < 4) throw new InvalidArgumentException('container length field');
            $n = self::readU32($s->data, $s->off); $s->off += 4;
            if ($n * ($tag === 6 ? 1 : 3) > strlen($s->data) - $s->off) throw new InvalidArgumentException('container length');
            $out = array();
            for ($i = 0; $i < $n; $i++) {
                if ($tag === 6) $out[] = self::ntlvRead($s, $depth + 1);
                else { $kl = self::readU16($s->data, $s->off); $s->off += 2; if ($kl > strlen($s->data) - $s->off) throw new InvalidArgumentException('key'); $k = substr($s->data, $s->off, $kl); $s->off += $kl; $out[$k] = self::ntlvRead($s, $depth + 1); }
            }
            return $out;
        }
        throw new InvalidArgumentException('unknown tag');
    }
    private static function isList($a)
    {
        $i = 0; foreach ($a as $k => $v) if ($k !== $i++) return false; return $i > 0;
    }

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

    private static function readU16($raw, $off)
    {
        if ($off < 0 || strlen($raw) - $off < 2) throw new InvalidArgumentException('truncated uint16');
        $u = unpack('nv', substr($raw, $off, 2)); return (int) $u['v'];
    }
    public static function readPublicU32($raw, $off) { return self::readU32($raw, $off); }
    private static function readU32($raw, $off)
    {
        if ($off < 0 || strlen($raw) - $off < 4) throw new InvalidArgumentException('truncated uint32');
        $u = unpack('Nv', substr($raw, $off, 4));
        return (float) sprintf('%u', $u['v']);
    }

    private static function constantTimeEquals($a, $b)
    {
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
        $fp = @fopen('/dev/urandom', 'rb');
        if (is_resource($fp)) {
            $out = '';
            while (strlen($out) < $length && !feof($fp)) {
                $chunk = fread($fp, $length - strlen($out));
                if ($chunk === false) break;
                $out .= $chunk;
            }
            fclose($fp);
            if (strlen($out) === $length) return $out;
        }
        if (function_exists('openssl_random_pseudo_bytes')) {
            $strong = false;
            $out = openssl_random_pseudo_bytes($length, $strong);
            if (is_string($out) && strlen($out) === $length && $strong) return $out;
        }
        throw new RuntimeException('CSPRNG unavailable: /dev/urandom or OpenSSL required');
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
