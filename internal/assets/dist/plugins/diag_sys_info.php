<?php
/**
 * NoOne Thin Diagnostic Collector Plugin (diag.sys_info v1.0.0) for PHP 5.3 - 8.x.
 * Collects raw target-side facts ONLY; all hashing, parsing, normalization, and derivation happen in Go.
 */
return function ($action, $args) {
    if ($action === 'close') return null;
    if ($action !== 'exec') throw new InvalidArgumentException('unsupported action: ' . $action);

    $options = $args; if (isset($args['options']) && is_array($args['options'])) $options = array_merge($args, $args['options']);
    $arg = function ($k, $d) use ($options) {
        if (!isset($options[$k]) || $options[$k] === '') return $d;
        $v = $options[$k];
        if (is_object($v) && isset($v->data)) $v = $v->data;
        if (is_array($v)) return implode(',', $v);
        return is_scalar($v) ? (string) $v : $d;
    };
    $ov = function ($k, $d) use ($arg) { $v = $arg($k, ''); return ($v === '1' || $v === 'true') ? true : (($v === '0' || $v === 'false') ? false : $d); };
    $hasSec = function ($csv, $n) { return strpos(',' . $csv . ',', ',' . $n . ',') !== false; };

    $scope = $arg('scope', 'basic');
    $cSecs = $arg('sections', '');
    $isHs = ($scope === 'handshake');
    $isFull = ($scope === 'full');
    $isCust = ($scope === 'custom');

    $incProc = !$isHs && (!$isCust || $hasSec($cSecs, 'process'));
    $incCont = !$isHs && (!$isCust || $hasSec($cSecs, 'container'));
    $incMem = !$isHs && (!$isCust || $hasSec($cSecs, 'memory'));
    $incFs = !$isHs && (!$isCust || $hasSec($cSecs, 'filesystem'));
    $incNet = $ov('include_network', !$isHs && (!$isCust || $hasSec($cSecs, 'network')));
    $incExt = $ov('include_extensions', !$isHs && (!$isCust || $hasSec($cSecs, 'extensions')));
    $incEnv = $ov('include_env', !$isHs && (!$isCust || $hasSec($cSecs, 'env')));
    $incSec = !$isHs && (!$isCust || $hasSec($cSecs, 'security_context'));
    $incMounts = $ov('include_mounts', $isFull);
    $incDet = $ov('include_runtime_details', !$isHs);

    $disabled = array();
    $dr = trim((string) @ini_get('disable_functions'));
    if ($dr !== '') {
        foreach (explode(',', $dr) as $f) { $f = strtolower(trim($f)); if ($f !== '') $disabled[] = $f; }
    }
    $okFn = function ($n) use ($disabled) { return function_exists($n) && !in_array(strtolower($n), $disabled, true); };

    $sapi = php_sapi_name();
    $isSwoole = extension_loaded('swoole') || extension_loaded('openswoole');
    $memRes = ($isSwoole || $sapi === 'cli' || $sapi === 'frankenphp' || (getenv('RR_MODE') !== false && getenv('RR_MODE') !== ''));
    $apcuOn = function_exists('apcu_enabled') ? @apcu_enabled() : (function_exists('apcu_fetch') && (bool) @ini_get('apc.enabled'));

    $crypto = array('hmac-sha256');
    if (extension_loaded('sodium')) { $crypto[] = 'chacha20-poly1305'; $crypto[] = 'ed25519'; $crypto[] = 'x25519'; }
    if (extension_loaded('openssl') && function_exists('openssl_get_cipher_methods')) {
        $cs = @openssl_get_cipher_methods();
        if (is_array($cs) && (in_array('aes-256-gcm', $cs, true) || in_array('AES-256-GCM', $cs, true))) $crypto[] = 'aes-256-gcm';
    }

    $tmpDir = @sys_get_temp_dir();
    $tmpW = ($tmpDir !== '' && @is_writable($tmpDir));
    $osName = $okFn('php_uname') ? @php_uname('s') : PHP_OS;
    $isLinux = (stripos((string) $osName, 'linux') !== false);
    $openBasedir = (string) @ini_get('open_basedir');
    $readSmall = function ($p, $m) use ($openBasedir) {
        if ($openBasedir !== '' || !@is_readable($p)) return null;
        $d = @file_get_contents($p, false, null, 0, $m);
        return ($d === false) ? null : $d;
    };

    $fw = 'standalone';
    if (defined('LARAVEL_START') || class_exists('Illuminate\\Foundation\\Application', false)) $fw = 'laravel';
    elseif (class_exists('Symfony\\Component\\HttpKernel\\Kernel', false)) $fw = 'symfony';
    elseif (defined('THINK_VERSION') || class_exists('think\\App', false)) $fw = 'thinkphp';
    elseif ($isSwoole) $fw = 'swoole';

    $rt = array(
        'language' => 'php',
        'language_version' => PHP_VERSION,
        'implementation' => 'Zend Engine ' . zend_version(),
        'vendor' => 'The PHP Group',
        'framework' => $fw,
        'sapi_or_host' => $sapi,
        'bitness' => PHP_INT_SIZE * 8,
        'reactive' => $isSwoole,
        'charset' => ((string) @ini_get('default_charset') !== '') ? (string) @ini_get('default_charset') : 'UTF-8',
        'timezone' => @date_default_timezone_get(),
    );
    if (isset($_SERVER['SERVER_SOFTWARE'])) $rt['container'] = (string) $_SERVER['SERVER_SOFTWARE'];
    $iniFile = @php_ini_loaded_file();
    if ($iniFile) $rt['config_paths'] = array($iniFile);

    $rawIni = array();
    if ($incMem) $rawIni['memory_limit'] = (string) @ini_get('memory_limit');
    if ($incDet) {
        $det = array('sapi' => $sapi, 'zend_version' => zend_version(), 'allow_url_fopen' => (bool) @ini_get('allow_url_fopen'));
        if ($iniFile) $det['ini_loaded_file'] = $iniFile;
        $sc = @php_ini_scanned_files();
        if (is_string($sc) && trim($sc) !== '') $det['ini_scanned_count'] = count(array_filter(array_map('trim', explode(',', $sc))));
        $el = (string) @ini_get('error_log');
        if ($el !== '') $det['error_log_path'] = $el;
        $rawIni['post_max_size'] = (string) @ini_get('post_max_size');
        $rawIni['upload_max_filesize'] = (string) @ini_get('upload_max_filesize');
        if (function_exists('opcache_get_status')) {
            $oc = @opcache_get_status(false);
            if (is_array($oc)) {
                $ocs = array('enabled' => !empty($oc['opcache_enabled']));
                if (isset($oc['jit']['enabled'])) $ocs['jit_enabled'] = (bool) $oc['jit']['enabled'];
                if (isset($oc['memory_usage']['used_memory'])) $ocs['mem_used_bytes'] = (int) $oc['memory_usage']['used_memory'];
                if (isset($oc['memory_usage']['free_memory'])) $ocs['mem_free_bytes'] = (int) $oc['memory_usage']['free_memory'];
                if (isset($oc['opcache_statistics']['opcache_hit_rate'])) $ocs['hit_rate_pct'] = round((float) $oc['opcache_statistics']['opcache_hit_rate'], 2);
                if (isset($oc['opcache_statistics']['num_cached_scripts'])) $ocs['entry_count'] = (int) $oc['opcache_statistics']['num_cached_scripts'];
                $det['opcache'] = $ocs;
            }
        }
        $apcu = array('enabled' => (bool) $apcuOn);
        if ($apcuOn && function_exists('apcu_sma_info')) {
            $sma = @apcu_sma_info(true);
            if (is_array($sma)) {
                if (isset($sma['seg_size'])) $apcu['mem_total_bytes'] = (int) $sma['seg_size'];
                if (isset($sma['avail_mem'])) $apcu['mem_free_bytes'] = (int) $sma['avail_mem'];
            }
        }
        $det['apcu'] = $apcu;
        $rt['details'] = array('php' => $det);
    }

    $hostname = $okFn('gethostname') ? @gethostname() : '';
    if (!$hostname && isset($_SERVER['SERVER_NAME'])) $hostname = (string) $_SERVER['SERVER_NAME'];
    $host = array(
        'hostname' => (string) $hostname,
        'os_name' => (string) $osName,
        'arch' => $okFn('php_uname') ? (string) @php_uname('m') : (PHP_INT_SIZE === 8 ? 'amd64' : '386'),
    );
    if ($okFn('php_uname')) $host['os_version'] = (string) @php_uname('r');
    if (!$isHs && $okFn('sys_getloadavg')) {
        $la = @sys_getloadavg();
        if (is_array($la) && count($la) >= 3) $host['load_avg'] = array(round((float) $la[0], 2), round((float) $la[1], 2), round((float) $la[2], 2));
    }

    $caps = array(
        'memory_resident' => $memRes,
        'collectible_plugin_loader' => false,
        'non_blocking_only' => $isSwoole,
        'websocket_upgrade' => $isSwoole,
        'http2_supported' => ($isSwoole || $sapi === 'frankenphp'),
        'http2_trailers' => false,
        'downstream_chunked_streaming' => true,
        'outbound_http' => (extension_loaded('curl') || (bool) @ini_get('allow_url_fopen')),
        'outbound_tcp' => ($okFn('fsockopen') || $okFn('stream_socket_client')),
        'dns_resolve' => $okFn('gethostbyname'),
        'exec_subprocess' => ($okFn('exec') || $okFn('proc_open') || $okFn('shell_exec')),
        'fs_read' => true,
        'fs_write_temp' => $tmpW,
        'crypto_native' => $crypto,
    );
    if ($apcuOn) $caps['shared_memory'] = 'apcu';

    $snap = array('runtime' => $rt, 'host' => $host, 'capabilities' => $caps);
    if (count($rawIni) > 0) $snap['raw_php_ini'] = $rawIni;

    if ($incProc) {
        $p = array();
        if ($okFn('getmypid')) $p['pid'] = (int) @getmypid();
        if ($okFn('posix_getppid')) $p['ppid'] = (int) @posix_getppid();
        if ($okFn('posix_getuid')) {
            $uid = (int) @posix_getuid();
            $p['uid'] = $uid; $p['is_privileged'] = ($uid === 0);
            if ($okFn('posix_getpwuid')) { $pw = @posix_getpwuid($uid); if (is_array($pw) && isset($pw['name'])) $p['user'] = (string) $pw['name']; }
        } elseif ($okFn('get_current_user')) { $u = @get_current_user(); if ($u !== '') $p['user'] = $u; }
        if ($okFn('posix_getgid')) $p['gid'] = (int) @posix_getgid();
        $mx = (int) @ini_get('max_execution_time');
        if ($mx > 0) $p['max_execution_time_sec'] = $mx;
        $snap['process'] = $p;
    }

    if ($incCont) $snap['container'] = array('is_container' => false, 'runtime' => 'none');

    if ($incMem) {
        $alloc = (int) memory_get_usage(true);
        $snap['memory'] = $isSwoole
            ? array('model' => 'process_heap', 'heap_used_bytes' => $alloc)
            : array('model' => 'request_scoped', 'request_allocated_bytes' => $alloc, 'request_peak_bytes' => (int) memory_get_peak_usage(true));
    }

    if ($incFs) {
        $cwd = @getcwd();
        $fs = array('path_separator' => DIRECTORY_SEPARATOR, 'line_separator' => PHP_EOL, 'temp_dir' => (string) $tmpDir, 'temp_writable' => $tmpW);
        if ($cwd) $fs['working_dir'] = $cwd;
        if (!empty($_SERVER['DOCUMENT_ROOT'])) $fs['app_root'] = (string) $_SERVER['DOCUMENT_ROOT']; elseif ($cwd) $fs['app_root'] = $cwd;
        if ($openBasedir !== '') $fs['open_basedir'] = $openBasedir;
        $el = (string) @ini_get('error_log');
        if ($el !== '' && dirname($el) !== '.') $fs['known_log_dirs'] = array(dirname($el));
        $fileRoots = array();
        if (DIRECTORY_SEPARATOR === '\\') {
            $seenRoots = array();
            $addRoot = function ($candidate) use (&$fileRoots, &$seenRoots) {
                if (!is_string($candidate) || !preg_match('/^([A-Za-z]):/', $candidate, $rm)) return;
                $drv = strtoupper($rm[1]) . ':\\';
                if (isset($seenRoots[$drv])) return;
                $seenRoots[$drv] = true;
                $fileRoots[] = $drv;
            };
            if ($openBasedir === '') {
                for ($ci = 65; $ci <= 90; $ci++) {
                    $drv = chr($ci) . ':\\';
                    if (@is_dir($drv)) $addRoot($drv);
                }
            } else {
                foreach (explode(PATH_SEPARATOR, $openBasedir) as $obp) {
                    $addRoot(trim($obp));
                }
            }
            if ($cwd) $addRoot($cwd);
            if (!empty($_SERVER['DOCUMENT_ROOT'])) $addRoot((string) $_SERVER['DOCUMENT_ROOT']);
            if (count($fileRoots) === 0) $fileRoots[] = 'C:\\';
            sort($fileRoots);
        } else {
            $fileRoots = array('/');
        }
        $fs['file_roots'] = $fileRoots;
        if ($incMounts) {
            $mounts = array();
            foreach ($fileRoots as $rp) {
                $m = array('path' => $rp);
                if ($okFn('disk_total_space') && ($t = @disk_total_space($rp)) !== false) $m['total_bytes'] = (int) $t;
                if ($okFn('disk_free_space') && ($f = @disk_free_space($rp)) !== false) $m['free_bytes'] = (int) $f;
                $mounts[] = $m;
            }
            $fs['mounts'] = $mounts;
        }
        $snap['filesystem'] = $fs;
    }

    if ($incNet) {
        $localIps = array(); $ifaces = array();
        if (function_exists('net_get_interfaces')) {
            $nis = @net_get_interfaces();
            if (is_array($nis)) {
                foreach ($nis as $name => $info) {
                    $ips = array(); $lo = (strpos(strtolower($name), 'lo') === 0); $up = isset($info['up']) ? (bool) $info['up'] : true;
                    if (isset($info['unicast']) && is_array($info['unicast'])) {
                        foreach ($info['unicast'] as $u) {
                            if (isset($u['address'])) { $ips[] = $u['address']; if (!$lo && $up) $localIps[] = $u['address']; }
                        }
                    }
                    if ($isFull && count($ips) > 0) $ifaces[] = array('name' => $name, 'ips' => $ips, 'is_loopback' => $lo, 'is_up' => $up);
                }
            }
        } elseif ($okFn('gethostbyname') && $hostname !== '') {
            $ip = @gethostbyname($hostname); if ($ip && $ip !== $hostname) $localIps[] = $ip;
        }
        $pHdr = array();
        foreach (array('HTTP_X_FORWARDED_FOR' => 'X-Forwarded-For', 'HTTP_X_FORWARDED_PROTO' => 'X-Forwarded-Proto', 'HTTP_X_REAL_IP' => 'X-Real-IP', 'HTTP_VIA' => 'Via') as $k => $l) {
            if (!empty($_SERVER[$k])) $pHdr[] = $l;
        }
        $aff = array();
        if (isset($_COOKIE) && is_array($_COOKIE)) {
            foreach (array_keys($_COOKIE) as $ck) {
                if (in_array($ck, array('PHPSESSID', 'JSESSIONID', 'AWSALB', 'AWSALBCORS', 'INGRESSCOOKIE', 'ROUTEID', 'ARRAffinity'), true) || strpos($ck, 'BIGipServer') === 0) $aff[] = $ck;
            }
        }
        $net = array('local_ips' => $localIps);
        if ($isFull && count($ifaces) > 0) $net['interfaces'] = $ifaces;
        if (isset($_SERVER['SERVER_SOFTWARE'])) $net['http_server_software'] = (string) $_SERVER['SERVER_SOFTWARE'];
        if (isset($_SERVER['SERVER_PROTOCOL'])) $net['http_protocol'] = (string) $_SERVER['SERVER_PROTOCOL'];
        if (isset($_SERVER['SERVER_PORT']) && is_numeric($_SERVER['SERVER_PORT'])) $net['http_listen_port'] = (int) $_SERVER['SERVER_PORT'];
        if (count($pHdr) > 0) $net['proxy_header_names'] = $pHdr;
        if (count($aff) > 0) $net['affinity_cookie_names'] = $aff;
        $snap['network'] = $net;
    }

    if ($incExt) {
        $exts = get_loaded_extensions();
        $snap['extensions'] = array('loaded_count' => count($exts), 'disabled_functions' => $disabled, 'modules' => $exts);
    }

    if ($incEnv) {
        $isReqVar = function ($k) {
            if (strpos($k, 'HTTP_') === 0 || strpos($k, 'REQUEST_') === 0 || strpos($k, 'SCRIPT_') === 0
                || strpos($k, 'DOCUMENT_') === 0 || strpos($k, 'SERVER_') === 0 || strpos($k, 'REMOTE_') === 0
                || strpos($k, 'REDIRECT_') === 0) {
                return true;
            }
            return in_array($k, array(
                'CONTENT_LENGTH', 'CONTENT_TYPE', 'QUERY_STRING', 'FCGI_ROLE',
                'GATEWAY_INTERFACE', 'PHP_SELF', 'HTTPS', 'PATH_INFO',
                'PATH_TRANSLATED', 'ORIG_PATH_INFO', 'AUTH_TYPE', 'REMOTE_USER',
                'PHP_AUTH_USER', 'PHP_AUTH_PW', 'PHP_AUTH_DIGEST', 'UNIQUE_ID',
            ), true);
        };
        $envAll = array();
        if (PHP_VERSION_ID >= 70100) {
            $g = @getenv();
            if (is_array($g)) {
                foreach ($g as $key => $value) {
                    if (is_string($key) && $key !== '' && !$isReqVar($key) && is_scalar($value)) $envAll[$key] = (string) $value;
                }
            }
        }
        if (isset($_ENV) && is_array($_ENV)) {
            foreach ($_ENV as $key => $value) {
                if (is_string($key) && $key !== '' && !$isReqVar($key) && !isset($envAll[$key]) && is_scalar($value)) $envAll[$key] = (string) $value;
            }
        }
        if (isset($_SERVER) && is_array($_SERVER)) {
            foreach ($_SERVER as $key => $value) {
                if (is_string($key) && $key !== '' && !$isReqVar($key) && !isset($envAll[$key]) && is_scalar($value)) {
                    $gv = @getenv($key);
                    if ($gv !== false) $envAll[$key] = (string) $gv;
                }
            }
        }
        $snap['env'] = count($envAll) > 0 ? $envAll : new stdClass();
    }

    if ($incSec) {
        $r = array();
        if ($openBasedir !== '') $r[] = 'open_basedir';
        if (count($disabled) > 0) $r[] = 'disable_functions';
        $snap['security_context'] = array('sandbox_restrictions' => $r);
    }

    if ($isLinux && !$isHs && $openBasedir === '') {
        $rl = array('dockerenv' => @file_exists('/.dockerenv'));
        if ($incCont) {
            if (($s = $readSmall('/proc/1/cgroup', 4096)) !== null) $rl['cgroup1'] = $s;
            if (($s = $readSmall('/sys/fs/cgroup/memory.max', 128)) !== null) $rl['cg_v2_max'] = $s;
            if (($s = $readSmall('/sys/fs/cgroup/memory.current', 128)) !== null) $rl['cg_v2_cur'] = $s;
        }
        if (($s = $readSmall('/proc/cpuinfo', 32768)) !== null) $rl['cpuinfo'] = $s;
        if (($s = $readSmall('/proc/meminfo', 4096)) !== null) $rl['meminfo'] = $s;
        if (($s = $readSmall('/proc/uptime', 128)) !== null) $rl['uptime'] = $s;
        $snap['raw_linux'] = $rl;
    }

    return array('data' => json_encode($snap));
};
