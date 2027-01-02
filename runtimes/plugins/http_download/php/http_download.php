<?php

return function ($pluginAction, $args = array()) {
    if ($pluginAction === 'close') {
        return array();
    }
    if ($pluginAction !== 'exec') {
        throw new InvalidArgumentException('unsupported plugin action: ' . $pluginAction);
    }
    if (!is_array($args)) {
        $args = array();
    }

    $isWindows = (DIRECTORY_SEPARATOR === '\\');
    $maxActive = 8;
    $maxTerminal = 100;
    $maxEvents = 200;
    $maxSafeInt = 9007199254740991;
    $maxUrlBytes = 8192;
    $maxPathBytes = 4096;
    $maxHeaderBytes = 65536;
    $maxHeaderLines = 128;
    $maxResponseHeaderBytes = 131072;
    $maxResponseHeaderLine = 16384;
    $defaultSliceBytes = 4194304;
    $defaultSliceMs = 15000;

    $reservedHeaders = array(
        'host' => 1, 'range' => 1, 'if-range' => 1, 'accept-encoding' => 1,
        'proxy-authorization' => 1, 'proxy-connection' => 1, 'connection' => 1,
        'content-length' => 1, 'transfer-encoding' => 1, 'expect' => 1,
        'te' => 1, 'upgrade' => 1,
    );
    $redirectCodes = array(301 => 1, 302 => 1, 303 => 1, 307 => 1, 308 => 1);

    $argStr = function ($key, $def) use ($args) {
        if (!array_key_exists($key, $args) || $args[$key] === null) {
            return $def;
        }
        $v = $args[$key];
        if (is_object($v) && isset($v->data)) {
            $v = $v->data;
        }
        if (is_bool($v)) {
            return $v ? '1' : '0';
        }
        if (is_array($v)) {
            $parts = array();
            foreach ($v as $item) {
                if (is_object($item) && isset($item->data)) {
                    $item = $item->data;
                }
                if (is_scalar($item)) {
                    $parts[] = (string) $item;
                }
            }
            return implode("\n", $parts);
        }
        if (is_scalar($v)) {
            return (string) $v;
        }
        return $def;
    };

    $argPresent = function ($key) use ($argStr) {
        return trim($argStr($key, '')) !== '';
    };

    $fail = function ($code, $msg) {
        throw new RuntimeException($code . "\x1F" . (string) $msg);
    };

    $nowISO = function () {
        return gmdate('Y-m-d\TH:i:s') . sprintf('.%03dZ', (int) floor((microtime(true) - floor(microtime(true))) * 1000));
    };

    $utf8String = function ($s) {
        $s = (string) $s;
        if ($s === '' || @preg_match('//u', $s) === 1) {
            return $s;
        }
        $out = '';
        $len = strlen($s);
        for ($i = 0; $i < $len; $i++) {
            $b = ord($s[$i]);
            if ($b < 128) {
                $out .= chr($b);
            } elseif ($b < 2048) {
                $out .= chr(192 | ($b >> 6)) . chr(128 | ($b & 63));
            } else {
                $out .= chr(224 | ($b >> 12)) . chr(128 | (($b >> 6) & 63)) . chr(128 | ($b & 63));
            }
        }
        return $out;
    };

    $jsonReady = null;
    $jsonReady = function ($v) use (&$jsonReady, $utf8String) {
        if (is_string($v)) {
            return $utf8String($v);
        }
        if (is_array($v)) {
            $out = array();
            foreach ($v as $k => $item) {
                $nk = is_string($k) ? $utf8String($k) : $k;
                $out[$nk] = $jsonReady($item);
            }
            return $out;
        }
        return $v;
    };

    $jsonEncode = function ($v) use ($jsonReady) {
        $encoded = @json_encode($jsonReady($v));
        return $encoded === false ? 'null' : $encoded;
    };

    $parseBool = function ($key, $def) use ($argStr, $fail) {
        $raw = strtolower(trim($argStr($key, '')));
        if ($raw === '') {
            return $def;
        }
        if ($raw === '1' || $raw === 'true') {
            return true;
        }
        if ($raw === '0' || $raw === 'false') {
            return false;
        }
        $fail('invalid_argument', $key . ' must be a boolean');
    };

    $parseInt = function ($key, $def, $min, $max) use ($argStr, $fail) {
        $raw = trim($argStr($key, ''));
        if ($raw === '') {
            return $def;
        }
        if (!preg_match('/^-?[0-9]+$/', $raw)) {
            $fail('invalid_argument', $key . ' must be an integer');
        }
        $n = (float) $raw;
        if ($n < $min || $n > $max) {
            $fail('invalid_argument', $key . ' must be between ' . $min . ' and ' . $max);
        }
        return (int) $raw;
    };

    $containsControl = function ($s) {
        $len = strlen($s);
        for ($i = 0; $i < $len; $i++) {
            $b = ord($s[$i]);
            if ($b < 32 || $b === 127) {
                return true;
            }
        }
        return false;
    };

    $isWindowsAbsolute = function ($p) {
        return preg_match('/^[A-Za-z]:[\\\\\/]/', $p) === 1
            || substr($p, 0, 2) === '\\\\'
            || substr($p, 0, 2) === '//';
    };

    $validateTaskID = function ($id) use ($fail) {
        if (!preg_match('/^[A-Za-z0-9_-]{1,64}$/', $id)) {
            $fail('invalid_argument', 'task_id must match [A-Za-z0-9_-]{1,64}');
        }
    };

    $generateTaskID = function () {
        $raw = 'httpdl_' . str_replace('.', '', uniqid('', true)) . str_replace('.', '', uniqid('', true));
        $raw = preg_replace('/[^A-Za-z0-9_-]/', '', $raw);
        return substr($raw, 0, 40);
    };

    $validateURL = function ($raw) use ($maxUrlBytes, $fail) {
        if ($raw === '') {
            $fail('invalid_argument', 'url is required');
        }
        if (strlen($raw) > $maxUrlBytes) {
            $fail('invalid_argument', 'url exceeds 8192 bytes');
        }
        if (preg_match('/[\x00-\x20\x7f]/', $raw)) {
            $fail('invalid_argument', 'url contains control characters or whitespace');
        }
        $parsed = @parse_url($raw);
        if (!is_array($parsed) || !isset($parsed['scheme']) || !isset($parsed['host'])) {
            $fail('invalid_argument', 'invalid URL');
        }
        $scheme = strtolower($parsed['scheme']);
        if ($scheme !== 'http' && $scheme !== 'https') {
            $fail('invalid_argument', 'unsupported URL scheme: ' . $scheme);
        }
        if ($parsed['host'] === '') {
            $fail('invalid_argument', 'URL host is required');
        }
        if (isset($parsed['user']) || isset($parsed['pass'])) {
            $fail('invalid_argument', 'URL userinfo is not supported');
        }
        if (isset($parsed['port'])) {
            $port = (int) $parsed['port'];
            if ($port < 1 || $port > 65535) {
                $fail('invalid_argument', 'URL port is invalid');
            }
        }
        return $parsed;
    };

    $validateProxy = function ($raw) use ($maxUrlBytes, $fail) {
        if ($raw === '') {
            return null;
        }
        if (strlen($raw) > $maxUrlBytes) {
            $fail('invalid_argument', 'proxy_url exceeds 8192 bytes');
        }
        if (preg_match('/[\x00-\x20\x7f]/', $raw)) {
            $fail('invalid_argument', 'proxy_url contains control characters or whitespace');
        }
        $parsed = @parse_url($raw);
        if (!is_array($parsed) || !isset($parsed['scheme']) || !isset($parsed['host'])) {
            $fail('invalid_argument', 'invalid proxy_url');
        }
        if (strtolower($parsed['scheme']) !== 'http') {
            $fail('invalid_argument', 'proxy_url must use http://');
        }
        if (isset($parsed['user']) || isset($parsed['pass'])) {
            $fail('invalid_argument', 'proxy_url userinfo is not supported; use proxy_username and proxy_password');
        }
        if ((isset($parsed['path']) && $parsed['path'] !== '' && $parsed['path'] !== '/')
            || isset($parsed['query']) || isset($parsed['fragment'])) {
            $fail('invalid_argument', 'proxy_url must not contain a path, query, or fragment');
        }
        if (!isset($parsed['port']) || (int) $parsed['port'] < 1 || (int) $parsed['port'] > 65535) {
            $fail('invalid_argument', 'proxy_url requires a valid explicit port');
        }
        return $parsed;
    };

    $normalizeSHA256 = function ($raw) use ($fail) {
        $value = strtolower(trim($raw));
        if ($value === '') {
            return '';
        }
        if (!preg_match('/^[0-9a-f]{64}$/', $value)) {
            $fail('invalid_argument', 'expected_sha256 must contain 64 hexadecimal characters');
        }
        return $value;
    };

    $normalizeHeaders = function ($raw) use ($maxHeaderBytes, $maxHeaderLines, $reservedHeaders, $fail) {
        $out = array();
        if ($raw === '') {
            return $out;
        }
        if (strlen($raw) > $maxHeaderBytes) {
            $fail('invalid_argument', 'headers exceed 64 KiB');
        }
        $normalized = str_replace("\r\n", "\n", $raw);
        if (strpos($normalized, "\r") !== false) {
            $fail('invalid_argument', 'headers contain a bare carriage return');
        }
        $lines = explode("\n", $normalized);
        foreach ($lines as $line) {
            if ($line === '') {
                continue;
            }
            if (count($out) >= $maxHeaderLines) {
                $fail('invalid_argument', 'headers exceed 128 lines');
            }
            $colon = strpos($line, ':');
            if ($colon === false || $colon <= 0) {
                $fail('invalid_argument', 'invalid header line: ' . $line);
            }
            $name = trim(substr($line, 0, $colon));
            $value = trim(substr($line, $colon + 1));
            if (!preg_match('/^[!#$%&\'*+\-.^_`|~0-9A-Za-z]+$/', $name)) {
                $fail('invalid_argument', 'invalid header name: ' . $name);
            }
            if (isset($reservedHeaders[strtolower($name)])) {
                $fail('invalid_argument', 'header is reserved: ' . $name);
            }
            $vlen = strlen($value);
            for ($i = 0; $i < $vlen; $i++) {
                $b = ord($value[$i]);
                if ($b === 9) {
                    continue;
                }
                if ($b < 32 || $b === 127) {
                    $fail('invalid_argument', 'header contains control characters: ' . $name);
                }
            }
            $out[] = array('name' => $name, 'value' => $value);
        }
        return $out;
    };

    $validateWindowsSegment = function ($part) use ($fail) {
        if ($part === '') {
            return;
        }
        if ($part === '.' || $part === '..') {
            $fail('invalid_path', 'dest_path must not contain dot traversal segments');
        }
        if (preg_match('/[<>:"|?*]/', $part) || substr($part, -1) === '.' || substr($part, -1) === ' ') {
            $fail('invalid_path', 'dest_path contains characters or suffixes invalid on Windows');
        }
        $dot = strpos($part, '.');
        $stem = strtoupper($dot === false ? $part : substr($part, 0, $dot));
        if (preg_match('/^(CON|PRN|AUX|NUL|COM[1-9]|LPT[1-9])$/', $stem)) {
            $fail('invalid_path', 'dest_path uses a reserved Windows filename');
        }
    };

    $validateDestPath = function ($raw) use ($isWindows, $maxPathBytes, $containsControl, $isWindowsAbsolute, $validateWindowsSegment, $fail) {
        if ($raw === '') {
            $fail('invalid_path', 'dest_path is required');
        }
        if (strlen($raw) > $maxPathBytes) {
            $fail('invalid_path', 'dest_path exceeds 4096 bytes');
        }
        if ($containsControl($raw)) {
            $fail('invalid_path', 'dest_path contains control characters');
        }
        $last = substr($raw, -1);
        if ($last === '/' || ($isWindows && $last === '\\')) {
            $fail('invalid_path', 'dest_path must name a file');
        }
        $absolute = $isWindows ? $isWindowsAbsolute($raw) : (substr($raw, 0, 1) === '/');
        if (!$absolute) {
            $fail('invalid_path', 'dest_path must be absolute');
        }
        if ($isWindows) {
            $normalized = str_replace('/', '\\', $raw);
            $remainder = '';
            if (preg_match('/^[A-Za-z]:\\\\/', $normalized) === 1) {
                $remainder = ltrim(substr($normalized, 3), '\\');
            } elseif (substr($normalized, 0, 2) === '\\\\') {
                $uncParts = explode('\\', substr($normalized, 2), 3);
                if (count($uncParts) < 3 || $uncParts[0] === '' || $uncParts[1] === '') {
                    $fail('invalid_path', 'dest_path must name a file');
                }
                $validateWindowsSegment($uncParts[0]);
                $validateWindowsSegment($uncParts[1]);
                $remainder = ltrim($uncParts[2], '\\');
            } else {
                $fail('invalid_path', 'dest_path must be absolute');
            }
            if ($remainder === '') {
                $fail('invalid_path', 'dest_path must name a file');
            }
            $parts = explode('\\', $remainder);
            foreach ($parts as $part) {
                $validateWindowsSegment($part);
            }
        } else {
            $parts = explode('/', $raw);
            foreach ($parts as $part) {
                if ($part === '') {
                    continue;
                }
                if ($part === '.' || $part === '..') {
                    $fail('invalid_path', 'dest_path must not contain dot traversal segments');
                }
            }
        }
        $base = basename($raw);
        if ($base === '' || $base === '.' || $base === '..') {
            $fail('invalid_path', 'dest_path must name a file');
        }
        return $raw;
    };

    $parseAllowedRoots = function ($raw) use ($isWindows, $maxPathBytes, $containsControl, $isWindowsAbsolute, $fail) {
        if ($raw === '') {
            return array();
        }
        $normalized = str_replace("\r\n", "\n", $raw);
        if (strpos($normalized, "\r") !== false) {
            $fail('invalid_argument', 'allowed_roots contains a bare carriage return');
        }
        $roots = array();
        foreach (explode("\n", $normalized) as $line) {
            $root = trim($line);
            if ($root === '') {
                continue;
            }
            if (strlen($root) > $maxPathBytes || $containsControl($root)) {
                $fail('invalid_argument', 'allowed root is invalid: ' . $root);
            }
            $absolute = $isWindows ? $isWindowsAbsolute($root) : (substr($root, 0, 1) === '/');
            if (!$absolute) {
                $fail('invalid_argument', 'allowed root must be absolute: ' . $root);
            }
            $roots[] = $root;
        }
        return $roots;
    };

    $comparablePath = function ($p) use ($isWindows) {
        $n = $isWindows ? str_replace('\\', '/', $p) : (string) $p;
        while (strlen($n) > 1 && substr($n, -1) === '/') {
            $n = substr($n, 0, -1);
        }
        if ($isWindows) {
            $n = strtolower($n);
            if (preg_match('/^[a-z]:$/', $n) === 1) {
                $n .= '/';
            }
        }
        return $n;
    };

    $canonicalAllowMissing = function ($p) use ($isWindows) {
        $candidate = $p;
        $real = @realpath($candidate);
        if ($real !== false) {
            return $real;
        }
        $tail = array();
        $current = $candidate;
        for ($i = 0; $i < 128; $i++) {
            $parent = dirname($current);
            if ($parent === $current || $parent === '' || $parent === '.') {
                break;
            }
            $tail[] = basename($current);
            $current = $parent;
            $parentReal = @realpath($current);
            if ($parentReal !== false) {
                $tail = array_reverse($tail);
                return rtrim($parentReal, '/\\') . DIRECTORY_SEPARATOR . implode(DIRECTORY_SEPARATOR, $tail);
            }
        }
        return $candidate;
    };

    $withinRoot = function ($candidate, $root) use ($comparablePath) {
        $c = $comparablePath($candidate);
        $r = $comparablePath($root);
        if ($c === $r) {
            return true;
        }
        $prefix = substr($r, -1) === '/' ? $r : ($r . '/');
        return strpos($c, $prefix) === 0;
    };

    $withinAnyRoot = function ($candidate, $roots) use ($withinRoot) {
        foreach ($roots as $root) {
            if ($withinRoot($candidate, $root)) {
                return true;
            }
        }
        return false;
    };

    $partPath = function ($dest, $taskID) {
        return dirname($dest) . DIRECTORY_SEPARATOR . '.httpdl-' . $taskID . '.part';
    };

    $parseParams = function () use (
        $argStr, $argPresent, $parseBool, $parseInt, $validateURL, $validateProxy,
        $normalizeHeaders, $normalizeSHA256, $validateDestPath, $parseAllowedRoots,
        $validateTaskID, $defaultSliceBytes, $defaultSliceMs, $maxSafeInt, $fail,
        $canonicalAllowMissing, $withinAnyRoot
    ) {
        $actionRaw = strtolower(trim($argStr('action', 'start')));
        $action = $actionRaw === '' ? 'start' : $actionRaw;
        if (!in_array($action, array('start', 'probe', 'status', 'cancel', 'list'), true)) {
            $fail('invalid_argument', 'unsupported action: ' . $action);
        }
        $params = array(
            'action' => $action,
            'taskID' => trim($argStr('task_id', '')),
            'url' => $argStr('url', ''),
            'destPath' => $argStr('dest_path', ''),
            'overwrite' => $parseBool('overwrite', false),
            'createParents' => $parseBool('create_parents', false),
            'followRedirects' => $parseBool('follow_redirects', true),
            'maxRedirects' => $parseInt('max_redirects', 5, 0, 10),
            'connectTimeoutMS' => $parseInt('connect_timeout_ms', 10000, 500, 30000),
            'readTimeoutMS' => $parseInt('read_timeout_ms', 30000, 500, 30000),
            'verifyTLS' => $parseBool('verify_tls', true),
            'proxyURL' => trim($argStr('proxy_url', '')),
            'proxyUsername' => $argStr('proxy_username', ''),
            'proxyPassword' => $argStr('proxy_password', ''),
            'maxBytes' => $parseInt('max_bytes', 0, 0, $maxSafeInt),
            'expectedSHA256' => $normalizeSHA256($argStr('expected_sha256', '')),
            'resume' => $parseBool('resume', false),
            'restart' => $parseBool('restart', false),
            'resumeETag' => $argStr('resume_etag', ''),
            'resumeLastModified' => $argStr('resume_last_modified', ''),
            'expectedTotalBytes' => $parseInt('expected_total_bytes', 0, 0, $maxSafeInt),
            'sliceBytes' => $parseInt('slice_bytes', $defaultSliceBytes, 1, 67108864),
            'sliceMS' => $parseInt('slice_ms', $defaultSliceMs, 1, 30000),
            'allowedRoots' => $parseAllowedRoots($argStr('allowed_roots', '')),
            'chunked' => true,
        );
        $params['headersRaw'] = $argStr('headers', '');
        $params['headers'] = $normalizeHeaders($params['headersRaw']);
        if ($params['resume'] && $params['restart']) {
            $fail('invalid_argument', 'resume and restart cannot both be enabled');
        }
        if ($params['taskID'] !== '') {
            $validateTaskID($params['taskID']);
        }
        if ($action === 'status' || $action === 'cancel') {
            if ($params['taskID'] === '') {
                $fail('invalid_argument', 'task_id is required');
            }
            $validateDestPath($params['destPath']);
        }
        if ($action === 'start' || $action === 'probe') {
            $validateURL($params['url']);
            $validateProxy($params['proxyURL']);
            if (strpos($params['proxyUsername'], "\r") !== false || strpos($params['proxyUsername'], "\n") !== false
                || strpos($params['proxyPassword'], "\r") !== false || strpos($params['proxyPassword'], "\n") !== false) {
                $fail('invalid_argument', 'proxy credentials contain CR or LF');
            }
        }
        if ($action === 'start' || $action === 'status' || $action === 'cancel') {
            if ($action === 'start') {
                $validateDestPath($params['destPath']);
            }
        }
        $canonicalRoots = array();
        foreach ($params['allowedRoots'] as $root) {
            $canonicalRoots[] = $canonicalAllowMissing($root);
        }
        $params['canonicalAllowedRoots'] = $canonicalRoots;
        if (($action === 'start' || $action === 'status' || $action === 'cancel') && count($canonicalRoots) > 0) {
            if (!$withinAnyRoot($canonicalAllowMissing($params['destPath']), $canonicalRoots)) {
                $fail('path_outside_allowed_roots', 'destination path is outside allowed_roots');
            }
        }
        return $params;
    };

    $makeEvent = function ($level, $kind, $message, $data = null) use ($nowISO) {
        $event = array('timestamp' => $nowISO(), 'level' => $level, 'kind' => $kind, 'message' => $message);
        if (is_array($data) && count($data) > 0) {
            $event['data'] = $data;
        }
        return $event;
    };

    $addEvent = function (&$task, $level, $kind, $message, $data = null) use ($makeEvent, $maxEvents) {
        if (!isset($task['events']) || !is_array($task['events'])) {
            $task['events'] = array();
        }
        $task['events'][] = $makeEvent($level, $kind, $message, $data);
        if (count($task['events']) > $maxEvents) {
            $task['events'] = array_slice($task['events'], -$maxEvents);
        }
    };

    $snapshot = function ($params) {
        return array(
            'action' => 'start',
            'task_id' => $params['taskID'],
            'url' => $params['url'],
            'dest_path' => $params['destPath'],
            'overwrite' => $params['overwrite'],
            'create_parents' => $params['createParents'],
            'headers' => $params['headers'],
            'follow_redirects' => $params['followRedirects'],
            'max_redirects' => $params['maxRedirects'],
            'connect_timeout_ms' => $params['connectTimeoutMS'],
            'read_timeout_ms' => $params['readTimeoutMS'],
            'verify_tls' => $params['verifyTLS'],
            'proxy_url' => $params['proxyURL'],
            'proxy_username' => $params['proxyUsername'],
            'proxy_password' => $params['proxyPassword'],
            'max_bytes' => $params['maxBytes'],
            'expected_sha256' => $params['expectedSHA256'],
            'resume' => $params['resume'],
            'restart' => $params['restart'],
            'resume_etag' => $params['resumeETag'],
            'resume_last_modified' => $params['resumeLastModified'],
            'expected_total_bytes' => $params['expectedTotalBytes'],
            'slice_bytes' => $params['sliceBytes'],
            'slice_ms' => $params['sliceMS'],
            'allowed_roots' => $params['allowedRoots'],
        );
    };

    $newTask = function ($params, $taskID) use ($snapshot, $nowISO, $partPath) {
        $now = $nowISO();
        return array(
            'id' => $taskID,
            'status' => 'queued',
            'mode' => 'chunked',
            'request' => $snapshot($params),
            'part_path' => $partPath($params['destPath'], $taskID),
            'bytes_downloaded' => 0,
            'total_bytes' => $params['expectedTotalBytes'] > 0 ? $params['expectedTotalBytes'] : 0,
            'total_bytes_known' => $params['expectedTotalBytes'] > 0,
            'next_offset' => 0,
            'slice_completed' => false,
            'can_retry' => false,
            'resume_invalidated' => false,
            'http_status' => 0,
            'final_url' => '',
            'response_headers' => array(),
            'redirects' => array(),
            'accept_ranges' => false,
            'etag' => '',
            'last_modified' => '',
            'sha256' => '',
            'checksum_verified' => false,
            'error_code' => '',
            'error_message' => '',
            'events' => array(),
            'speed_bytes_per_sec' => 0,
            'created_at' => $now,
            'started_at' => '',
            'finished_at' => '',
            'updated_at' => $now,
            'retry_count' => 0,
        );
    };

    $flatResponse = function ($task, $extra = null) use ($jsonEncode) {
        $headers = isset($task['response_headers']) && is_array($task['response_headers']) ? $task['response_headers'] : array();
        $redirects = isset($task['redirects']) && is_array($task['redirects']) ? $task['redirects'] : array();
        $events = isset($task['events']) && is_array($task['events']) ? $task['events'] : array();
        $base = array(
            'ok' => '1',
            'error_code' => isset($task['error_code']) ? (string) $task['error_code'] : '',
            'error_message' => isset($task['error_message']) ? (string) $task['error_message'] : '',
            'status' => isset($task['status']) ? (string) $task['status'] : '',
            'task_id' => isset($task['id']) ? (string) $task['id'] : '',
            'mode' => isset($task['mode']) ? (string) $task['mode'] : 'chunked',
            'bytes_downloaded' => (string) (isset($task['bytes_downloaded']) ? $task['bytes_downloaded'] : 0),
            'total_bytes' => (string) (isset($task['total_bytes']) ? $task['total_bytes'] : 0),
            'next_offset' => (string) (isset($task['next_offset']) ? $task['next_offset'] : 0),
            'slice_completed' => !empty($task['slice_completed']) ? '1' : '0',
            'can_retry' => !empty($task['can_retry']) ? '1' : '0',
            'resume_invalidated' => !empty($task['resume_invalidated']) ? '1' : '0',
            'http_status' => (string) (isset($task['http_status']) ? $task['http_status'] : 0),
            'final_url' => isset($task['final_url']) ? (string) $task['final_url'] : '',
            'etag' => isset($task['etag']) ? (string) $task['etag'] : '',
            'last_modified' => isset($task['last_modified']) ? (string) $task['last_modified'] : '',
            'accept_ranges' => !empty($task['accept_ranges']) ? '1' : '0',
            'content_length' => (string) (isset($task['total_bytes']) ? $task['total_bytes'] : 0),
            'sha256' => isset($task['sha256']) ? (string) $task['sha256'] : '',
            'checksum_verified' => !empty($task['checksum_verified']) ? '1' : '0',
            'state_json' => $jsonEncode($task),
            'tasks_json' => '',
            'headers_json' => $jsonEncode($headers),
            'redirects_json' => $jsonEncode($redirects),
            'events_json' => $jsonEncode($events),
        );
        if (is_array($extra)) {
            foreach ($extra as $k => $v) {
                $base[$k] = $v;
            }
        }
        return $base;
    };

    $errorResponse = function ($code, $message, $task = null, $extra = null) use ($flatResponse) {
        if ($task !== null) {
            $base = $flatResponse($task, $extra);
        } else {
            $base = array(
                'ok' => '0', 'error_code' => '', 'error_message' => '', 'status' => '', 'task_id' => '',
                'mode' => 'chunked', 'bytes_downloaded' => '0', 'total_bytes' => '0', 'next_offset' => '0',
                'slice_completed' => '0', 'can_retry' => '0', 'resume_invalidated' => '0', 'http_status' => '0',
                'final_url' => '', 'etag' => '', 'last_modified' => '', 'accept_ranges' => '0',
                'content_length' => '0', 'sha256' => '', 'checksum_verified' => '0', 'state_json' => '',
                'tasks_json' => '', 'headers_json' => '[]', 'redirects_json' => '[]', 'events_json' => '[]',
            );
            if (is_array($extra)) {
                foreach ($extra as $k => $v) {
                    $base[$k] = $v;
                }
            }
        }
        $base['ok'] = '0';
        $base['error_code'] = (string) $code;
        $base['error_message'] = (string) $message;
        return $base;
    };

    $resolveFSPath = function ($params, $forStart, $createParents, $overwriteCheck) use ($isWindows, $canonicalAllowMissing, $withinAnyRoot, $partPath, $fail) {
        $dest = $params['destPath'];
        $parentLiteral = dirname($dest);
        $baseName = basename($dest);
        $roots = array();
        foreach ($params['allowedRoots'] as $root) {
            $roots[] = $canonicalAllowMissing($root);
        }
        $prospective = $canonicalAllowMissing($dest);
        if (count($roots) > 0 && !$withinAnyRoot($prospective, $roots)) {
            $fail('path_outside_allowed_roots', 'destination path is outside allowed_roots');
        }
        $parentStat = @lstat($parentLiteral);
        if ($parentStat === false) {
            if (!$forStart || !$createParents) {
                if ($forStart) {
                    $fail('path_not_found', 'destination parent does not exist');
                }
                $parentCanonical = $canonicalAllowMissing($parentLiteral);
                return array(
                    'destPath' => $parentCanonical . DIRECTORY_SEPARATOR . $baseName,
                    'parentDir' => $parentCanonical,
                    'partPath' => $partPath($parentCanonical . DIRECTORY_SEPARATOR . $baseName, $params['taskID']),
                    'parentExists' => false,
                );
            }
            if (!@mkdir($parentLiteral, 0755, true) && !@is_dir($parentLiteral)) {
                $fail('io_error', 'failed to create destination parent directory');
            }
            $parentStat = @lstat($parentLiteral);
        }
        if ($parentStat === false || @is_link($parentLiteral) || !@is_dir($parentLiteral)) {
            $fail('invalid_path', 'destination parent is not a directory');
        }
        $parentCanonical = @realpath($parentLiteral);
        if ($parentCanonical === false) {
            $fail('io_error', 'failed to resolve destination parent');
        }
        if (count($roots) > 0 && !$withinAnyRoot($parentCanonical, $roots)) {
            $fail('path_outside_allowed_roots', 'destination parent is outside allowed_roots');
        }
        $effective = rtrim($parentCanonical, '/\\') . DIRECTORY_SEPARATOR . $baseName;
        if (count($roots) > 0 && !$withinAnyRoot($effective, $roots)) {
            $fail('path_outside_allowed_roots', 'resolved destination path is outside allowed_roots');
        }
        if ($forStart) {
            $destStat = @lstat($effective);
            if ($destStat !== false) {
                if (@is_link($effective)) {
                    $fail('invalid_path', 'destination path is a symbolic link');
                }
                if (!@is_file($effective)) {
                    $fail('invalid_path', 'destination path is not a regular file');
                }
                if ($overwriteCheck && !$params['overwrite']) {
                    $fail('already_exists', 'destination file already exists: ' . $effective);
                }
            }
        }
        $part = $partPath($effective, $params['taskID']);
        $partStat = @lstat($part);
        if ($partStat !== false) {
            if (@is_link($part)) {
                $fail('invalid_path', 'part path is a symbolic link');
            }
            if (!@is_file($part)) {
                $fail('invalid_path', 'part path is not a regular file');
            }
            $partReal = @realpath($part);
            if ($partReal !== false && $partReal !== $part) {
                $fail('invalid_path', 'part path resolves outside its parent');
            }
            if (count($roots) > 0 && !$withinAnyRoot($partReal !== false ? $partReal : $part, $roots)) {
                $fail('path_outside_allowed_roots', 'part path is outside allowed_roots');
            }
        }
        return array(
            'destPath' => $effective,
            'parentDir' => $parentCanonical,
            'partPath' => $part,
            'parentExists' => true,
        );
    };

    $resolveDestCanonical = function ($dest, $roots) use ($canonicalAllowMissing, $withinAnyRoot, $fail) {
        if (count($roots) > 0 && !$withinAnyRoot($canonicalAllowMissing($dest), $roots)) {
            $fail('path_outside_allowed_roots', 'destination path is outside allowed_roots');
        }
        $parent = dirname($dest);
        $base = basename($dest);
        if (!@is_dir($parent) || @is_link($parent)) {
            $parentCanon = $canonicalAllowMissing($parent);
            return rtrim($parentCanon, '/\\') . DIRECTORY_SEPARATOR . $base;
        }
        $parentCanon = @realpath($parent);
        if ($parentCanon === false) {
            $parentCanon = $canonicalAllowMissing($parent);
        }
        $effective = rtrim($parentCanon, '/\\') . DIRECTORY_SEPARATOR . $base;
        if (count($roots) > 0 && !$withinAnyRoot($effective, $roots)) {
            $fail('path_outside_allowed_roots', 'destination path is outside allowed_roots');
        }
        return $effective;
    };

    $responseMetaFromHeaders = function ($headers, $fail) use ($maxResponseHeaderBytes, $maxResponseHeaderLine) {
        $bodyLength = 0;
        $hasContentLength = false;
        $isChunked = false;
        $contentRange = null;
        $contentLength = 0;
        $acceptRanges = false;
        $etag = '';
        $lastModified = '';
        $location = '';
        $contentDisposition = '';
        foreach ($headers as $h) {
            $name = strtolower($h['name']);
            $value = $h['value'];
            if ($name === 'transfer-encoding' && stripos($value, 'chunked') !== false) {
                $isChunked = true;
            } elseif ($name === 'content-length') {
                foreach (explode(',', $value) as $token) {
                    $t = trim($token);
                    if (!preg_match('/^[0-9]+$/', $t)) {
                        $fail('network_error', 'invalid Content-Length header: ' . $value);
                    }
                    $parsedLen = (float) $t > 9007199254740991 ? 9007199254740991 : (int) $t;
                    if ($hasContentLength && $parsedLen !== $bodyLength) {
                        $fail('network_error', 'conflicting Content-Length headers');
                    }
                    $bodyLength = $parsedLen;
                    $hasContentLength = true;
                }
            } elseif ($name === 'content-range') {
                if (preg_match('/^bytes\s+([0-9]+)-([0-9]+)\/([0-9]+|\*)$/i', trim($value), $m)) {
                    $start = (int) $m[1];
                    $end = (int) $m[2];
                    $total = $m[3] === '*' ? -1 : (int) $m[3];
                    if ($start >= 0 && $end >= $start && ($total < 0 || $end < $total)) {
                        $contentRange = array('start' => $start, 'end' => $end, 'total' => $total);
                    }
                }
            } elseif ($name === 'accept-ranges') {
                $acceptRanges = stripos($value, 'bytes') !== false;
            } elseif ($name === 'etag') {
                $etag = $value;
            } elseif ($name === 'last-modified') {
                $lastModified = $value;
            } elseif ($name === 'location') {
                $location = $value;
            } elseif ($name === 'content-disposition') {
                $contentDisposition = $value;
            }
        }
        if ($isChunked) {
            $bodyLength = 0;
            $hasContentLength = false;
        }
        if ($contentRange !== null) {
            $acceptRanges = true;
            $contentLength = $contentRange['total'] >= 0 ? $contentRange['total'] : 0;
        } else {
            $contentLength = $bodyLength;
        }
        return array(
            'headers' => $headers,
            'bodyLength' => $bodyLength,
            'hasContentLength' => $hasContentLength,
            'isChunked' => $isChunked,
            'contentLength' => $contentLength,
            'acceptRanges' => $acceptRanges,
            'etag' => $etag,
            'lastModified' => $lastModified,
            'location' => $location,
            'contentRange' => $contentRange,
            'contentDisposition' => $contentDisposition,
        );
    };

    $originOf = function ($parsed) {
        $scheme = strtolower($parsed['scheme']);
        $port = isset($parsed['port']) ? (int) $parsed['port'] : ($scheme === 'https' ? 443 : 80);
        return $scheme . '://' . strtolower($parsed['host']) . ':' . $port;
    };

    $stripSensitiveHeaders = function ($headers) {
        $out = array();
        foreach ($headers as $h) {
            $n = strtolower($h['name']);
            if ($n === 'authorization' || $n === 'cookie' || $n === 'proxy-authorization') {
                continue;
            }
            $out[] = $h;
        }
        return $out;
    };

    $hostHeaderFor = function ($parsed) {
        $scheme = strtolower($parsed['scheme']);
        $default = $scheme === 'https' ? 443 : 80;
        $host = $parsed['host'];
        if (isset($parsed['port']) && (int) $parsed['port'] !== $default) {
            return $host . ':' . (int) $parsed['port'];
        }
        return $host;
    };

    $wireHeaders = function ($sourceHeaders, $parsed, $extra, $proxyAuthValue) use ($hostHeaderFor) {
        $out = array();
        foreach ($sourceHeaders as $h) {
            $n = strtolower($h['name']);
            if ($n === 'host' || $n === 'connection' || $n === 'accept-encoding') {
                continue;
            }
            $out[] = array('name' => $h['name'], 'value' => $h['value']);
        }
        $out[] = array('name' => 'Host', 'value' => $hostHeaderFor($parsed));
        $out[] = array('name' => 'Connection', 'value' => 'close');
        $out[] = array('name' => 'Accept-Encoding', 'value' => 'identity');
        if (is_array($extra)) {
            foreach ($extra as $k => $v) {
                if ($v !== '') {
                    $out[] = array('name' => $k, 'value' => $v);
                }
            }
        }
        if ($proxyAuthValue !== '') {
            $out[] = array('name' => 'Proxy-Authorization', 'value' => $proxyAuthValue);
        }
        return $out;
    };

    $resolveURL = function ($baseURL, $location) use ($validateURL, $fail) {
        $location = trim($location);
        if ($location === '') {
            $fail('network_error', 'redirect location is empty');
        }
        if (preg_match('/^[A-Za-z][A-Za-z0-9+.-]*:/', $location)) {
            return $validateURL($location) ? $location : $location;
        }
        $base = @parse_url($baseURL);
        if (!is_array($base) || !isset($base['scheme']) || !isset($base['host'])) {
            $fail('network_error', 'invalid redirect base URL');
        }
        $scheme = strtolower($base['scheme']);
        $authority = $base['host'] . (isset($base['port']) ? ':' . $base['port'] : '');
        if (substr($location, 0, 2) === '//') {
            $resolved = $scheme . ':' . $location;
            $validateURL($resolved);
            return $resolved;
        }
        if (substr($location, 0, 1) === '/') {
            $resolved = $scheme . '://' . $authority . $location;
            $validateURL($resolved);
            return $resolved;
        }
        $basePath = isset($base['path']) && $base['path'] !== '' ? $base['path'] : '/';
        $dir = substr($basePath, 0, strrpos($basePath, '/') + 1);
        if ($dir === '') {
            $dir = '/';
        }
        $combined = $dir . $location;
        $hash = strpos($combined, '#');
        if ($hash !== false) {
            $combined = substr($combined, 0, $hash);
        }
        $qpos = strpos($combined, '?');
        $query = '';
        $pathPart = $combined;
        if ($qpos !== false) {
            $pathPart = substr($combined, 0, $qpos);
            $query = '?' . substr($combined, $qpos + 1);
        }
        $segments = explode('/', $pathPart);
        $stack = array();
        foreach ($segments as $seg) {
            if ($seg === '' || $seg === '.') {
                continue;
            }
            if ($seg === '..') {
                if (count($stack) > 0) {
                    array_pop($stack);
                }
                continue;
            }
            $stack[] = $seg;
        }
        $path = '/' . implode('/', $stack);
        if (substr($pathPart, -1) === '/' && substr($path, -1) !== '/') {
            $path .= '/';
        }
        $resolved = $scheme . '://' . $authority . $path . $query;
        $validateURL($resolved);
        return $resolved;
    };

    $filenameHint = function ($url, $headers, $contentDisposition) {
        if ($contentDisposition !== '') {
            if (preg_match('/filename\*\s*=\s*(?:UTF-8\'\')?([^;]+)/i', $contentDisposition, $m)) {
                $raw = trim($m[1], " \t\"");
                $decoded = @rawurldecode($raw);
                return $decoded !== false ? $decoded : $raw;
            }
            if (preg_match('/filename\s*=\s*"([^"]+)"|filename\s*=\s*([^;]+)/i', $contentDisposition, $m)) {
                $val = isset($m[1]) && $m[1] !== '' ? $m[1] : (isset($m[2]) ? $m[2] : '');
                return trim($val);
            }
        }
        $parsed = @parse_url($url);
        if (is_array($parsed) && isset($parsed['path'])) {
            $base = basename($parsed['path']);
            if ($base !== '' && $base !== '/' && $base !== '.') {
                return $base;
            }
        }
        return '';
    };

    $disabledSet = array();
    $disabledRaw = trim((string) @ini_get('disable_functions'));
    if ($disabledRaw !== '') {
        foreach (explode(',', $disabledRaw) as $fn) {
            $fn = strtolower(trim($fn));
            if ($fn !== '') {
                $disabledSet[$fn] = true;
            }
        }
    }
    $canCall = function ($fn) use ($disabledSet) {
        return function_exists($fn) && !isset($disabledSet[strtolower($fn)]);
    };

    $canUseCurl = $canCall('curl_init') && $canCall('curl_setopt') && $canCall('curl_exec')
        && $canCall('curl_close') && $canCall('curl_errno') && $canCall('curl_error');
    $canUseSocket = $canCall('stream_socket_client') && $canCall('fwrite') && $canCall('fread')
        && $canCall('fgets') && $canCall('fclose') && $canCall('stream_set_timeout')
        && $canCall('stream_context_create') && $canCall('stream_socket_enable_crypto')
        && $canCall('stream_get_meta_data');

    $classifyCurlError = function ($errno, $message, $proxyConfigured) {
        if ($proxyConfigured && stripos($message, 'CONNECT') !== false) {
            return 'proxy_connect_failed';
        }
        if ($errno === 28) {
            return 'timeout';
        }
        if ($proxyConfigured && ($errno === 5 || $errno === 6 || $errno === 7 || $errno === 97)) {
            return 'proxy_connect_failed';
        }
        if ($errno === 35 || $errno === 51 || $errno === 53 || $errno === 54 || $errno === 58
            || $errno === 59 || $errno === 60 || $errno === 66 || $errno === 77 || $errno === 80
            || $errno === 83 || $errno === 90 || $errno === 91) {
            return 'tls_failed';
        }
        return 'network_error';
    };

    $buildCurlHeaders = function ($wire) {
        $lines = array();
        foreach ($wire as $h) {
            $lines[] = $h['name'] . ': ' . $h['value'];
        }
        return $lines;
    };

    $buildRawRequest = function ($method, $target, $wire) {
        $req = $method . ' ' . $target . " HTTP/1.1\r\n";
        foreach ($wire as $h) {
            $req .= $h['name'] . ': ' . $h['value'] . "\r\n";
        }
        $req .= "\r\n";
        return $req;
    };

    $readLineFromStream = function ($sock, $maxLen) use ($fail) {
        $line = @fgets($sock, $maxLen + 1);
        if ($line === false) {
            return false;
        }
        if (strlen($line) > $maxLen && substr($line, -1) !== "\n") {
            $fail('network_error', 'HTTP response header line exceeds 16 KiB');
        }
        return $line;
    };

    $readHeaderBlockFromStream = function ($sock, $fail) use (
        $maxResponseHeaderBytes, $maxResponseHeaderLine, $readLineFromStream
    ) {
        $status = 0;
        $proto = 'HTTP/1.1';
        $headers = array();
        $total = 0;
        for ($guard = 0; $guard < 256; $guard++) {
            $line = $readLineFromStream($sock, $maxResponseHeaderLine + 2);
            if ($line === false) {
                $fail('network_error', 'connection closed before response headers');
            }
            $total += strlen($line);
            if ($total > $maxResponseHeaderBytes) {
                $fail('network_error', 'HTTP response headers exceed 128 KiB');
            }
            $trimmed = rtrim($line, "\r\n");
            if ($trimmed === '') {
                if ($status > 0) {
                    return array('status' => $status, 'proto' => $proto, 'headers' => $headers);
                }
                continue;
            }
            if (stripos($trimmed, 'HTTP/') === 0) {
                if (!preg_match('/^(HTTP\/[0-9.]+)\s+([0-9]{3})(?:\s+(.*))?$/i', $trimmed, $m)) {
                    $fail('network_error', 'invalid HTTP status line');
                }
                $proto = strtoupper($m[1]);
                $status = (int) $m[2];
                $headers = array();
                $total = strlen($line);
                continue;
            }
            $colon = strpos($trimmed, ':');
            if ($colon !== false && $colon > 0) {
                $headers[] = array(
                    'name' => trim(substr($trimmed, 0, $colon)),
                    'value' => trim(substr($trimmed, $colon + 1)),
                );
            }
        }
        $fail('network_error', 'invalid HTTP response headers');
    };

    $sendCurl = function ($params, $method, $url, $parsed, $sourceHeaders, $extra, $onHeaders, $onBody) use (
        $fail, $canUseCurl, $canCall, $buildCurlHeaders, $wireHeaders, $responseMetaFromHeaders, $classifyCurlError,
        $maxResponseHeaderBytes, $maxResponseHeaderLine
    ) {
        if (!$canUseCurl) {
            $fail('unsupported_feature', 'cURL is unavailable');
        }
        $wire = $wireHeaders($sourceHeaders, $parsed, $extra, '');
        $curlHeaders = $buildCurlHeaders($wire);
        $ch = @curl_init();
        if ($ch === false) {
            $fail('network_error', 'curl_init failed');
        }
        $proxyTunnel = $params['proxyURL'] !== '' && strtolower($parsed['scheme']) === 'https';
        $headerState = array(
            'status' => 0, 'headers' => array(), 'bytes' => 0, 'line' => 0,
            'skip' => false, 'tunnelPending' => $proxyTunnel,
        );
        $headerCalled = false;
        $abortBody = false;
        $headerTooLarge = false;
        $preError = null;
        $sinkAborted = false;
        $sinkReason = '';
        $writeFailed = false;
        $receivedBytes = 0;
        $lastDataAt = microtime(true);
        $sliceDeadline = $params['sliceMS'] / 1000.0;
        $timeSlice = false;
        $readTimedOut = false;
        $startedAt = microtime(true);
        $bodyHook = function ($chunk) use (&$sinkAborted, &$sinkReason, &$writeFailed, &$receivedBytes, &$lastDataAt, $onBody) {
            $n = strlen($chunk);
            if ($n === 0) {
                return 0;
            }
            $receivedBytes += $n;
            $lastDataAt = microtime(true);
            $accepted = $onBody($chunk);
            if ($accepted === false) {
                $writeFailed = true;
                return 0;
            }
            if ($accepted < $n) {
                $sinkAborted = true;
            }
            return $accepted;
        };
        $headerHook = function ($ch, $line) use (
            &$headerState, &$headerCalled, &$abortBody, &$headerTooLarge, &$preError, &$lastDataAt,
            $onHeaders, $maxResponseHeaderBytes, $maxResponseHeaderLine
        ) {
            $lineLen = strlen($line);
            if ($lineLen > $maxResponseHeaderLine + 2) {
                $headerTooLarge = true;
                return 0;
            }
            $trimmed = rtrim($line, "\r\n");
            if (stripos($trimmed, 'HTTP/') === 0) {
                if (!preg_match('/^HTTP\/[0-9.]+\s+([0-9]{3})(?:\s+.*)?$/i', $trimmed, $m)) {
                    $headerState['status'] = 0;
                    return $lineLen;
                }
                $status = (int) $m[1];
                $headerState['status'] = $status;
                $headerState['headers'] = array();
                $headerState['bytes'] = 0;
                $headerCalled = false;
                $abortBody = false;
                if ($headerState['tunnelPending']) {
                    $headerState['skip'] = true;
                    if ($status >= 200 && $status < 300) {
                        $headerState['tunnelPending'] = false;
                    }
                } else {
                    $headerState['skip'] = $status < 200;
                }
                return $lineLen;
            }
            if ($trimmed === '') {
                if ($headerState['status'] > 0 && !$headerCalled && !$headerState['skip']) {
                    $headerCalled = true;
                    try {
                        $ok = $onHeaders($headerState['status'], $headerState['headers']);
                        $abortBody = !$ok;
                    } catch (Exception $e) {
                        $preError = $e;
                        $abortBody = true;
                    }
                    if ($abortBody) {
                        return 0;
                    }
                }
                return $lineLen;
            }
            $headerState['bytes'] += $lineLen;
            if ($headerState['bytes'] > $maxResponseHeaderBytes) {
                $headerTooLarge = true;
                return 0;
            }
            $colon = strpos($trimmed, ':');
            if ($colon !== false && $colon > 0) {
                $headerState['headers'][] = array(
                    'name' => trim(substr($trimmed, 0, $colon)),
                    'value' => trim(substr($trimmed, $colon + 1)),
                );
            }
            $lastDataAt = microtime(true);
            return $lineLen;
        };
        $writeHook = function ($ch, $chunk) use (&$headerState, &$headerCalled, &$abortBody, &$preError, $bodyHook) {
            if ($abortBody) {
                return 0;
            }
            if ($headerState['skip'] || !$headerCalled) {
                return strlen($chunk);
            }
            return $bodyHook($chunk);
        };
        $progressHook = function ($a = 0, $b = 0, $c = 0, $d = 0, $e = 0) use (
            &$timeSlice, &$readTimedOut, &$lastDataAt, $sliceDeadline, $startedAt, $params
        ) {
            $now = microtime(true);
            if ($params['readTimeoutMS'] > 0 && ($now - $lastDataAt) * 1000 > $params['readTimeoutMS']) {
                $timeSlice = true;
                $readTimedOut = true;
                return 1;
            }
            if ($params['chunked'] && ($now - $startedAt) >= $sliceDeadline) {
                $timeSlice = true;
                return 1;
            }
            return 0;
        };
        $connectMs = $params['connectTimeoutMS'];
        $totalMs = $params['chunked'] ? $params['sliceMS'] : $params['readTimeoutMS'];
        @curl_setopt($ch, CURLOPT_URL, $url);
        @curl_setopt($ch, CURLOPT_RETURNTRANSFER, false);
        @curl_setopt($ch, CURLOPT_HEADER, false);
        @curl_setopt($ch, CURLOPT_FOLLOWLOCATION, false);
        @curl_setopt($ch, CURLOPT_MAXREDIRS, 0);
        @curl_setopt($ch, CURLOPT_HTTPHEADER, $curlHeaders);
        @curl_setopt($ch, CURLOPT_HEADERFUNCTION, $headerHook);
        @curl_setopt($ch, CURLOPT_WRITEFUNCTION, $writeHook);
        @curl_setopt($ch, CURLOPT_FAILONERROR, false);
        if (defined('CURLOPT_HTTP_VERSION') && defined('CURL_HTTP_VERSION_1_1')) {
            @curl_setopt($ch, CURLOPT_HTTP_VERSION, CURL_HTTP_VERSION_1_1);
        }
        if (defined('CURLOPT_CONNECTTIMEOUT_MS')) {
            @curl_setopt($ch, CURLOPT_CONNECTTIMEOUT_MS, $connectMs);
        } else {
            @curl_setopt($ch, CURLOPT_CONNECTTIMEOUT, (int) ceil($connectMs / 1000));
        }
        if (defined('CURLOPT_TIMEOUT_MS')) {
            @curl_setopt($ch, CURLOPT_TIMEOUT_MS, max(1, $totalMs));
        } else {
            @curl_setopt($ch, CURLOPT_TIMEOUT, max(1, (int) ceil($totalMs / 1000)));
        }
        if (defined('CURLOPT_PROGRESSFUNCTION')) {
            @curl_setopt($ch, CURLOPT_NOPROGRESS, false);
            @curl_setopt($ch, CURLOPT_PROGRESSFUNCTION, $progressHook);
        }
        @curl_setopt($ch, CURLOPT_SSL_VERIFYPEER, $params['verifyTLS'] ? true : false);
        @curl_setopt($ch, CURLOPT_SSL_VERIFYHOST, $params['verifyTLS'] ? 2 : 0);
        if ($params['proxyURL'] !== '') {
            @curl_setopt($ch, CURLOPT_PROXY, $params['proxyURL']);
            if ($params['proxyUsername'] !== '' || $params['proxyPassword'] !== '') {
                @curl_setopt($ch, CURLOPT_PROXYAUTH, CURLAUTH_BASIC);
                @curl_setopt($ch, CURLOPT_PROXYUSERPWD, $params['proxyUsername'] . ':' . $params['proxyPassword']);
            }
        }
        if ($method === 'HEAD') {
            @curl_setopt($ch, CURLOPT_NOBODY, true);
            @curl_setopt($ch, CURLOPT_CUSTOMREQUEST, 'HEAD');
        } else {
            @curl_setopt($ch, CURLOPT_HTTPGET, true);
        }
        $okExec = @curl_exec($ch);
        $errno = @curl_errno($ch);
        $errmsg = @curl_error($ch);
        @curl_close($ch);
        if ($preError !== null) {
            throw $preError;
        }
        if ($headerTooLarge) {
            $fail('network_error', 'HTTP response headers exceed limit');
        }
        $result = array(
            'status' => $headerState['status'],
            'headers' => $headerState['headers'],
            'error_code' => '',
            'error_message' => '',
            'timeSlice' => $timeSlice,
            'readTimedOut' => $readTimedOut,
            'sinkAborted' => $sinkAborted,
            'writeFailed' => $writeFailed,
            'abortedBody' => $abortBody,
        );
        if ($errno !== 0) {
            if ($sinkAborted || $abortBody) {
                return $result;
            }
            if ($timeSlice && $errno === 42) {
                if ($readTimedOut) {
                    $result['error_code'] = 'timeout';
                    $result['error_message'] = 'download timed out';
                }
                return $result;
            }
            if ($params['chunked'] && !$readTimedOut && $errno === 28 && $receivedBytes > 0) {
                $result['timeSlice'] = true;
                return $result;
            }
            if ($errno === 23 && $sinkAborted) {
                return $result;
            }
            $result['error_code'] = $classifyCurlError($errno, $errmsg, $params['proxyURL'] !== '');
            $result['error_message'] = $errmsg !== '' ? $errmsg : ('curl error ' . $errno);
            if ($timeSlice && $errno === 28) {
                $result['error_code'] = 'timeout';
                $result['error_message'] = 'download timed out';
            }
        }
        return $result;
    };

    $classifySocketConnect = function ($errstr, $proxyConfigured, $tlsPhase) use ($fail) {
        if ($tlsPhase) {
            return 'tls_failed';
        }
        if ($proxyConfigured) {
            return 'proxy_connect_failed';
        }
        if (stripos($errstr, 'timed out') !== false) {
            return 'timeout';
        }
        return 'network_error';
    };

    $sendSocket = function ($params, $method, $url, $parsed, $sourceHeaders, $extra, $onHeaders, $onBody) use (
        $fail, $canUseSocket, $canCall, $wireHeaders, $buildRawRequest, $readHeaderBlockFromStream,
        $readLineFromStream, $responseMetaFromHeaders, $classifySocketConnect, $maxResponseHeaderLine
    ) {
        if (!$canUseSocket) {
            $fail('unsupported_feature', 'stream_socket_client is unavailable');
        }
        $scheme = strtolower($parsed['scheme']);
        $host = $parsed['host'];
        $port = isset($parsed['port']) ? (int) $parsed['port'] : ($scheme === 'https' ? 443 : 80);
        $proxy = $params['proxyURL'] !== '' ? @parse_url($params['proxyURL']) : null;
        $proxyConfigured = $proxy !== null;
        $connectHost = $proxyConfigured ? $proxy['host'] : $host;
        $connectPort = $proxyConfigured ? (int) $proxy['port'] : $port;
        $proxyAuth = '';
        if ($proxyConfigured && ($params['proxyUsername'] !== '' || $params['proxyPassword'] !== '')) {
            $proxyAuth = 'Basic ' . base64_encode($params['proxyUsername'] . ':' . $params['proxyPassword']);
        }
        $contextOptions = array();
        if ($scheme === 'https') {
            $tlsHost = trim($host, '[]');
            $contextOptions['ssl'] = array(
                'verify_peer' => $params['verifyTLS'] ? true : false,
                'verify_peer_name' => $params['verifyTLS'] ? true : false,
                'allow_self_signed' => $params['verifyTLS'] ? false : true,
                'peer_name' => $tlsHost,
                'CN_match' => $tlsHost,
                'SNI_server_name' => $tlsHost,
                'SNI_enabled' => true,
            );
        }
        $context = stream_context_create($contextOptions);
        $sock = @stream_socket_client(
            'tcp://' . $connectHost . ':' . $connectPort,
            $errno,
            $errstr,
            $params['connectTimeoutMS'] / 1000.0,
            STREAM_CLIENT_CONNECT,
            $context
        );
        if ($sock === false) {
            $code = $classifySocketConnect((string) $errstr, $proxyConfigured, false);
            $fail($code, 'connect failed: ' . ($errstr !== '' ? $errstr : ('socket error ' . $errno)));
        }
        $setReadTimeout = function ($ms) use ($sock) {
            $ms = max(1, (int) $ms);
            @stream_set_timeout($sock, (int) floor($ms / 1000), (int) (($ms % 1000) * 1000));
        };
        if ($proxyConfigured && $scheme === 'https') {
            $authority = $host . ':' . $port;
            $connectHeaders = array(array('name' => 'Host', 'value' => $authority));
            if ($proxyAuth !== '') {
                $connectHeaders[] = array('name' => 'Proxy-Authorization', 'value' => $proxyAuth);
            }
            $connectReq = $buildRawRequest('CONNECT', $authority, $connectHeaders);
            $setReadTimeout($params['connectTimeoutMS']);
            $written = 0;
            $clen = strlen($connectReq);
            while ($written < $clen) {
                $n = @fwrite($sock, substr($connectReq, $written));
                if ($n === false || $n === 0) {
                    @fclose($sock);
                    $fail('proxy_connect_failed', 'failed to write proxy CONNECT request');
                }
                $written += $n;
            }
            try {
                $connectResp = $readHeaderBlockFromStream($sock, $fail);
            } catch (Exception $e) {
                @fclose($sock);
                $fail('proxy_connect_failed', 'proxy CONNECT failed: ' . str_replace("\x1F", ': ', $e->getMessage()));
            }
            if ($connectResp['status'] < 200 || $connectResp['status'] >= 300) {
                @fclose($sock);
                $fail('proxy_connect_failed', 'proxy CONNECT returned HTTP ' . $connectResp['status']);
            }
        }
        if ($scheme === 'https') {
            $setReadTimeout($params['connectTimeoutMS']);
            $cryptoMethod = STREAM_CRYPTO_METHOD_TLS_CLIENT;
            if (defined('STREAM_CRYPTO_METHOD_TLSv1_1_CLIENT')) {
                $cryptoMethod |= STREAM_CRYPTO_METHOD_TLSv1_1_CLIENT;
            }
            if (defined('STREAM_CRYPTO_METHOD_TLSv1_2_CLIENT')) {
                $cryptoMethod |= STREAM_CRYPTO_METHOD_TLSv1_2_CLIENT;
            }
            if (defined('STREAM_CRYPTO_METHOD_TLSv1_3_CLIENT')) {
                $cryptoMethod |= STREAM_CRYPTO_METHOD_TLSv1_3_CLIENT;
            }
            $cryptoOk = @stream_socket_enable_crypto($sock, true, $cryptoMethod);
            if ($cryptoOk !== true) {
                @fclose($sock);
                $fail('tls_failed', 'TLS handshake failed');
            }
        }
        $authority = $host . ':' . $port;
        $httpAuth = '';
        $target = (isset($parsed['path']) && $parsed['path'] !== '' ? $parsed['path'] : '/');
        if (isset($parsed['query']) && $parsed['query'] !== '') {
            $target .= '?' . $parsed['query'];
        }
        if ($proxyConfigured && $scheme === 'http') {
            $target = 'http://' . $authority . $target;
            $httpAuth = $proxyAuth;
        }
        $wire = $wireHeaders($sourceHeaders, $parsed, $extra, $httpAuth);
        $request = $buildRawRequest($method, $target, $wire);
        $setReadTimeout($params['readTimeoutMS']);
        $written = 0;
        $rlen = strlen($request);
        while ($written < $rlen) {
            $n = @fwrite($sock, substr($request, $written));
            if ($n === false || $n === 0) {
                @fclose($sock);
                $fail('network_error', 'failed to write HTTP request');
            }
            $written += $n;
        }
        if ($proxyConfigured && $scheme === 'http') {
            $setReadTimeout($params['readTimeoutMS']);
        }
        try {
            $head = $readHeaderBlockFromStream($sock, $fail);
        } catch (Exception $e) {
            @fclose($sock);
            $split = explode("\x1F", $e->getMessage(), 2);
            if (count($split) === 2) {
                $fail($split[0], $split[1]);
            }
            $fail('network_error', $e->getMessage());
        }
        $status = $head['status'];
        $headers = $head['headers'];
        while ($status >= 100 && $status < 200 && $status !== 101) {
            try {
                $head = $readHeaderBlockFromStream($sock, $fail);
            } catch (Exception $e) {
                @fclose($sock);
                $fail('network_error', $e->getMessage());
            }
            $status = $head['status'];
            $headers = $head['headers'];
        }
        try {
            $meta = $responseMetaFromHeaders($headers, $fail);
        } catch (Exception $e) {
            @fclose($sock);
            throw $e;
        }
        $continueBody = true;
        try {
            $continueBody = $onHeaders($status, $headers);
        } catch (Exception $e) {
            @fclose($sock);
            throw $e;
        }
        $result = array(
            'status' => $status,
            'headers' => $headers,
            'error_code' => '',
            'error_message' => '',
            'timeSlice' => false,
            'sinkAborted' => false,
            'writeFailed' => false,
            'abortedBody' => !$continueBody,
        );
        if (!$continueBody || $method === 'HEAD' || $status === 204 || $status === 304) {
            @fclose($sock);
            return $result;
        }
        $chunked = false;
        foreach ($headers as $h) {
            if (strtolower($h['name']) === 'transfer-encoding' && stripos($h['value'], 'chunked') !== false) {
                $chunked = true;
            }
        }
        $contentLength = $meta['bodyLength'];
        $sliceDeadline = microtime(true) + ($params['sliceMS'] / 1000.0);
        $bytesConsumed = 0;
        $sinkAborted = false;
        $writeFailed = false;
        $sliceTimedOut = false;
        $networkError = '';
        $readBodyChunk = null;
        $readBodyChunk = function ($want) use (
            $sock, $params, $onBody, &$setReadTimeout, $sliceDeadline, &$sliceTimedOut, &$networkError
        ) {
            $want = (int) $want;
            if ($want <= 0) {
                return 0;
            }
            $chunk = @fread($sock, min(8192, $want));
            if ($chunk === false) {
                $networkError = 'read failed';
                return -1;
            }
            $info = @stream_get_meta_data($sock);
            if ($chunk === '') {
                if (is_array($info) && !empty($info['timed_out'])) {
                    if ($params['chunked'] && microtime(true) >= $sliceDeadline) {
                        $sliceTimedOut = true;
                    } else {
                        $networkError = 'read timed out';
                    }
                }
                return -1;
            }
            return $chunk;
        };
        if ($chunked) {
            while (true) {
                $remainingSlice = $sliceDeadline - microtime(true);
                if ($params['chunked'] && $remainingSlice <= 0) {
                    $sliceTimedOut = true;
                    break;
                }
                $waitMs = $params['readTimeoutMS'];
                if ($params['chunked']) {
                    $waitMs = min($waitMs, max(1, (int) ceil($remainingSlice * 1000)));
                }
                $setReadTimeout($waitMs);
                $line = @fgets($sock, 1026);
                if ($line === false) {
                    $info = @stream_get_meta_data($sock);
                    if (is_array($info) && !empty($info['timed_out']) && $params['chunked'] && microtime(true) >= $sliceDeadline) {
                        $sliceTimedOut = true;
                    } else {
                        $networkError = 'connection closed while reading chunked response';
                    }
                    break;
                }
                $line = trim($line);
                $semi = strpos($line, ';');
                if ($semi !== false) {
                    $line = trim(substr($line, 0, $semi));
                }
                if (!preg_match('/^[0-9A-Fa-f]+$/', $line)) {
                    $networkError = 'invalid chunk size';
                    break;
                }
                $size = hexdec($line);
                if ($size === 0) {
                    $trailerTotal = 0;
                    while (true) {
                        $trailer = @fgets($sock, $maxResponseHeaderLine + 2);
                        if ($trailer === false) {
                            $networkError = 'connection closed while reading chunked trailers';
                            break;
                        }
                        $trailerTotal += strlen($trailer);
                        if ($trailerTotal > 131072) {
                            $networkError = 'chunked trailers exceed 128 KiB';
                            break;
                        }
                        if (trim($trailer) === '') {
                            break;
                        }
                    }
                    break;
                }
                $remaining = (int) $size;
                while ($remaining > 0) {
                    $chunk = $readBodyChunk($remaining);
                    if ($chunk === -1) {
                        if ($networkError === '' && !$sliceTimedOut) {
                            $networkError = 'unexpected EOF in chunked response body';
                        }
                        break 2;
                    }
                    $accepted = $onBody($chunk);
                    if ($accepted === false) {
                        $writeFailed = true;
                        break 2;
                    }
                    if ($accepted < strlen($chunk)) {
                        $sinkAborted = true;
                        break 2;
                    }
                    $remaining -= strlen($chunk);
                }
                $crlf = '';
                while (strlen($crlf) < 2) {
                    $part = @fread($sock, 2 - strlen($crlf));
                    if ($part === false || $part === '') {
                        if ($networkError === '' && !$sliceTimedOut) {
                            $networkError = 'unexpected EOF reading chunk terminator';
                        }
                        break 2;
                    }
                    $crlf .= $part;
                }
                if ($crlf !== "\r\n") {
                    $networkError = 'invalid chunk terminator';
                    break;
                }
            }
        } elseif ($contentLength > 0) {
            $remaining = $contentLength;
            while ($remaining > 0) {
                $remainingSlice = $sliceDeadline - microtime(true);
                if ($params['chunked'] && $remainingSlice <= 0) {
                    $sliceTimedOut = true;
                    break;
                }
                $waitMs = $params['readTimeoutMS'];
                if ($params['chunked']) {
                    $waitMs = min($waitMs, max(1, (int) ceil($remainingSlice * 1000)));
                }
                $setReadTimeout($waitMs);
                $chunk = $readBodyChunk($remaining);
                if ($chunk === -1) {
                    if ($networkError === '' && !$sliceTimedOut) {
                        $networkError = 'unexpected EOF before Content-Length was satisfied';
                    }
                    break;
                }
                $accepted = $onBody($chunk);
                if ($accepted === false) {
                    $writeFailed = true;
                    break;
                }
                if ($accepted < strlen($chunk)) {
                    $sinkAborted = true;
                    break;
                }
                $remaining -= strlen($chunk);
            }
        } elseif ($method !== 'HEAD') {
            while (true) {
                $remainingSlice = $sliceDeadline - microtime(true);
                if ($params['chunked'] && $remainingSlice <= 0) {
                    $sliceTimedOut = true;
                    break;
                }
                $waitMs = $params['readTimeoutMS'];
                if ($params['chunked']) {
                    $waitMs = min($waitMs, max(1, (int) ceil($remainingSlice * 1000)));
                }
                $setReadTimeout($waitMs);
                $chunk = $readBodyChunk(8192);
                if ($chunk === -1) {
                    if ($networkError === '' && !$sliceTimedOut) {
                        break;
                    }
                    break;
                }
                $accepted = $onBody($chunk);
                if ($accepted === false) {
                    $writeFailed = true;
                    break;
                }
                if ($accepted < strlen($chunk)) {
                    $sinkAborted = true;
                    break;
                }
            }
        }
        @fclose($sock);
        $result['sinkAborted'] = $sinkAborted;
        $result['writeFailed'] = $writeFailed;
        $result['timeSlice'] = $sliceTimedOut;
        if ($networkError !== '') {
            if (stripos($networkError, 'timed out') !== false) {
                $result['error_code'] = 'timeout';
                $result['error_message'] = $networkError;
            } elseif (!$sinkAborted) {
                $result['error_code'] = 'network_error';
                $result['error_message'] = $networkError;
            }
        }
        return $result;
    };

    $sendOnce = function ($params, $method, $url, $sourceHeaders, $extra, $onHeaders, $onBody) use (
        $canUseCurl, $canUseSocket, $validateURL, $sendCurl, $sendSocket, $fail
    ) {
        $parsed = $validateURL($url);
        if ($canUseCurl) {
            return $sendCurl($params, $method, $url, $parsed, $sourceHeaders, $extra, $onHeaders, $onBody);
        }
        if ($canUseSocket) {
            return $sendSocket($params, $method, $url, $parsed, $sourceHeaders, $extra, $onHeaders, $onBody);
        }
        $fail('unsupported_feature', 'no HTTP transport available');
    };

    $fetchToPart = function ($params, &$task, $destCtx) use (
        $sendOnce, $validateURL, $originOf, $stripSensitiveHeaders, $resolveURL, $responseMetaFromHeaders,
        $addEvent, $nowISO, $isWindows, $redirectCodes, $canCall, $fail
    ) {
        $part = $destCtx['partPath'];
        $dest = $destCtx['destPath'];
        $existingOffset = 0;
        if (!$params['restart'] && $params['resume']) {
            $st = @lstat($part);
            if ($st !== false) {
                if (@is_link($part) || !@is_file($part)) {
                    $fail('invalid_path', 'part path is not a regular file');
                }
                $existingOffset = (int) @filesize($part);
            }
        } else {
            $st = @lstat($part);
            if ($st !== false) {
                if (@is_link($part) || !@is_file($part)) {
                    $fail('invalid_path', 'part path is not a regular file');
                }
                if (!@unlink($part)) {
                    $fail('io_error', 'failed to reset part file');
                }
            }
        }
        if ($params['maxBytes'] > 0 && $existingOffset > $params['maxBytes']) {
            $fail('max_bytes_exceeded', 'existing part exceeds max_bytes');
        }
        $currentURL = $params['url'];
        $currentParsed = $validateURL($currentURL);
        $currentOrigin = $originOf($currentParsed);
        $sourceHeaders = $params['headers'];
        $redirectCount = 0;
        while (true) {
            $extra = array();
            if ($existingOffset > 0) {
                $extra['Range'] = 'bytes=' . $existingOffset . '-';
                $trimmedETag = trim($params['resumeETag']);
                $strongETag = ($trimmedETag !== '' && stripos($trimmedETag, 'W/') !== 0)
                    ? $trimmedETag : '';
                if ($strongETag !== '') {
                    $extra['If-Range'] = $strongETag;
                } elseif ($params['resumeLastModified'] !== '') {
                    $extra['If-Range'] = $params['resumeLastModified'];
                }
            }
            $attempt = array(
                'fp' => null,
                'offset' => $existingOffset,
                'written' => 0,
                'maxReached' => false,
                'sliceReached' => false,
                'writeError' => false,
                'pendingRedirect' => '',
                'redirectStatus' => 0,
            );
            $onHeaders = function ($status, $headers) use (
                &$task, &$attempt, $params, $existingOffset, $part, $dest, $currentURL, $currentParsed,
                $responseMetaFromHeaders, $redirectCodes, $fail
            ) {
                $meta = $responseMetaFromHeaders($headers, $fail);
                $task['http_status'] = $status;
                $task['final_url'] = $currentURL;
                $task['response_headers'] = $headers;
                if ($params['proxyURL'] !== '' && $status === 407) {
                    $fail('proxy_connect_failed', 'HTTP proxy returned 407');
                }
                if ($params['followRedirects'] && isset($redirectCodes[$status]) && $meta['location'] !== '') {
                    $attempt['pendingRedirect'] = $meta['location'];
                    $attempt['redirectStatus'] = $status;
                    return false;
                }
                if (isset($redirectCodes[$status])) {
                    $fail('http_status_error', 'HTTP redirect returned without following');
                }
                if ($existingOffset > 0) {
                    if ($status === 416) {
                        $task['resume_invalidated'] = true;
                        $fail('resume_invalidated', 'server rejected resume range');
                    }
                    if ($status === 200) {
                        $task['resume_invalidated'] = true;
                        $fail('resume_invalidated', 'server returned 200 for a resumed request');
                    }
                    if ($status !== 206) {
                        $fail('resume_invalidated', 'server returned HTTP ' . $status . ' for a resumed request');
                    }
                    $range = $meta['contentRange'];
                    if (!is_array($range) || $range['start'] !== $existingOffset) {
                        $task['resume_invalidated'] = true;
                        $fail('resume_invalidated', 'Content-Range start does not match the existing part offset');
                    }
                    if ($range['total'] >= 0 && $params['expectedTotalBytes'] > 0 && $range['total'] !== $params['expectedTotalBytes']) {
                        $task['resume_invalidated'] = true;
                        $fail('resume_invalidated', 'resource total size changed');
                    }
                    if ($params['resumeETag'] !== '' && $meta['etag'] !== '' && $meta['etag'] !== $params['resumeETag']) {
                        $task['resume_invalidated'] = true;
                        $fail('resume_invalidated', 'resource ETag changed');
                    }
                    if ($params['resumeLastModified'] !== '' && $meta['lastModified'] !== '' && $meta['lastModified'] !== $params['resumeLastModified']) {
                        $task['resume_invalidated'] = true;
                        $fail('resume_invalidated', 'resource Last-Modified changed');
                    }
                    $task['accept_ranges'] = $meta['acceptRanges'];
                    if ($meta['etag'] !== '') {
                        $task['etag'] = $meta['etag'];
                    }
                    if ($meta['lastModified'] !== '') {
                        $task['last_modified'] = $meta['lastModified'];
                    }
                    if ($range['total'] >= 0) {
                        $task['total_bytes'] = $range['total'];
                        $task['total_bytes_known'] = true;
                    }
                } else {
                    if ($status === 206) {
                        $range = $meta['contentRange'];
                        if (!is_array($range) || $range['start'] !== 0 || $range['total'] <= 0 || $range['end'] + 1 !== $range['total']) {
                            $fail('network_error', 'unexpected partial 206 response without Range request');
                        }
                    } elseif ($status !== 200) {
                        $fail('http_status_error', 'HTTP status ' . $status);
                    }
                    $task['accept_ranges'] = $meta['acceptRanges'];
                    $task['etag'] = $meta['etag'];
                    $task['last_modified'] = $meta['lastModified'];
                    if ($meta['contentLength'] > 0) {
                        $task['total_bytes'] = $meta['contentLength'];
                        $task['total_bytes_known'] = true;
                        if ($params['expectedTotalBytes'] > 0 && $params['expectedTotalBytes'] !== $meta['contentLength']) {
                            $task['resume_invalidated'] = true;
                            $fail('resume_invalidated', 'resource total size differs from expected_total_bytes');
                        }
                    }
                }
                $mode = $existingOffset > 0 ? 'ab' : 'wb';
                $fp = @fopen($part, $mode);
                if ($fp === false) {
                    $fail('io_error', 'failed to open part file');
                }
                $attempt['fp'] = $fp;
                $task['part_path'] = $part;
                if ($task['started_at'] === '') {
                    $task['started_at'] = gmdate('Y-m-d\TH:i:s') . sprintf('.%03dZ', (int) floor((microtime(true) - floor(microtime(true))) * 1000));
                }
                return true;
            };
            $onBody = function ($chunk) use (&$task, &$attempt, $params, $existingOffset, $nowISO) {
                $n = strlen($chunk);
                if ($n === 0) {
                    return 0;
                }
                $limit = $n;
                $reason = '';
                $used = $attempt['offset'] + $attempt['written'];
                if ($params['maxBytes'] > 0) {
                    $remMax = $params['maxBytes'] - $used;
                    if ($remMax <= 0) {
                        $attempt['maxReached'] = true;
                        return 0;
                    }
                    if ($remMax < $limit) {
                        $limit = $remMax;
                        $reason = 'max';
                    }
                }
                if ($params['chunked']) {
                    $remSlice = $params['sliceBytes'] - $attempt['written'];
                    if ($remSlice <= 0) {
                        $attempt['sliceReached'] = true;
                        return 0;
                    }
                    if ($remSlice < $limit) {
                        $limit = $remSlice;
                        $reason = 'slice';
                    }
                }
                if ($limit < $n) {
                    if ($reason === 'max') {
                        $attempt['maxReached'] = true;
                    } else {
                        $attempt['sliceReached'] = true;
                    }
                }
                $piece = substr($chunk, 0, $limit);
                $plen = strlen($piece);
                $pos = 0;
                while ($pos < $plen) {
                    $w = @fwrite($attempt['fp'], substr($piece, $pos));
                    if ($w === false || $w === 0) {
                        $attempt['writeError'] = true;
                        return 0;
                    }
                    $pos += $w;
                }
                $attempt['written'] += $plen;
                $task['bytes_downloaded'] = $existingOffset + $attempt['written'];
                $task['next_offset'] = $task['bytes_downloaded'];
                $task['updated_at'] = $nowISO();
                return $plen;
            };
            $sendResult = null;
            try {
                $sendResult = $sendOnce($params, 'GET', $currentURL, $sourceHeaders, $extra, $onHeaders, $onBody);
            } catch (Exception $e) {
                if (is_resource($attempt['fp'])) {
                    @fflush($attempt['fp']);
                    @fclose($attempt['fp']);
                }
                throw $e;
            }
            if ($attempt['pendingRedirect'] !== '') {
                if (is_resource($attempt['fp'])) {
                    @fclose($attempt['fp']);
                }
                if ($redirectCount >= $params['maxRedirects']) {
                    $fail('redirect_limit_exceeded', 'redirect limit exceeded');
                }
                $task['redirects'][] = array(
                    'url' => $currentURL,
                    'status_code' => $attempt['redirectStatus'],
                    'location' => $attempt['pendingRedirect'],
                );
                $nextURL = $resolveURL($currentURL, $attempt['pendingRedirect']);
                $nextParsed = $validateURL($nextURL);
                if ($originOf($nextParsed) !== $currentOrigin) {
                    $sourceHeaders = $stripSensitiveHeaders($sourceHeaders);
                }
                $task['final_url'] = $currentURL;
                $task['http_status'] = $attempt['redirectStatus'];
                $currentURL = $nextURL;
                $currentParsed = $nextParsed;
                $currentOrigin = $originOf($currentParsed);
                $redirectCount++;
                $addEvent($task, 'info', 'redirect', 'Following redirect', array(
                    'status_code' => (string) $attempt['redirectStatus'],
                    'location' => $nextURL,
                ));
                continue;
            }
            if ($attempt['writeError']) {
                if (is_resource($attempt['fp'])) {
                    @fclose($attempt['fp']);
                }
                $fail('io_error', 'failed writing part file');
            }
            if ($attempt['maxReached']) {
                if (is_resource($attempt['fp'])) {
                    @fflush($attempt['fp']);
                    @fclose($attempt['fp']);
                }
                $task['bytes_downloaded'] = $existingOffset + $attempt['written'];
                $task['next_offset'] = $task['bytes_downloaded'];
                $fail('max_bytes_exceeded', 'download exceeded max_bytes');
            }
            $readTimedOut = $sendResult !== null && !empty($sendResult['readTimedOut']);
            if ($sendResult !== null && $sendResult['error_code'] !== '' && !$attempt['sliceReached']
                && !($sendResult['timeSlice'] && $attempt['written'] > 0 && !$readTimedOut)) {
                if (is_resource($attempt['fp'])) {
                    @fclose($attempt['fp']);
                }
                $fail($sendResult['error_code'], $sendResult['error_message']);
            }
            if ($attempt['sliceReached'] || ($sendResult !== null && $sendResult['timeSlice'] && $attempt['written'] > 0 && !$readTimedOut)) {
                if (is_resource($attempt['fp'])) {
                    @fflush($attempt['fp']);
                    @fclose($attempt['fp']);
                }
                $task['status'] = 'running';
                $task['slice_completed'] = true;
                $task['bytes_downloaded'] = $existingOffset + $attempt['written'];
                $task['next_offset'] = $task['bytes_downloaded'];
                if ($task['started_at'] !== '') {
                    $elapsed = microtime(true) - strtotime(substr($task['started_at'], 0, 19) . ' UTC');
                    if ($elapsed < 0.001) {
                        $elapsed = 0.001;
                    }
                    $task['speed_bytes_per_sec'] = (int) round($task['bytes_downloaded'] / $elapsed);
                }
                $task['updated_at'] = $nowISO();
                return array('terminal' => false, 'sliceCompleted' => true);
            }
            if ($sendResult !== null && $sendResult['timeSlice'] && $attempt['written'] === 0) {
                if (is_resource($attempt['fp'])) {
                    @fclose($attempt['fp']);
                }
                $fail('timeout', 'download timed out');
            }
            if (is_resource($attempt['fp'])) {
                @fflush($attempt['fp']);
                $syncOk = true;
                if ($canCall('fsync')) {
                    $syncOk = @fsync($attempt['fp']);
                }
                @fclose($attempt['fp']);
                if (!$syncOk) {
                    $fail('io_error', 'failed to flush part file');
                }
            }
            $finalSize = $existingOffset + $attempt['written'];
            if (!empty($task['total_bytes_known']) && $task['total_bytes'] >= 0 && $finalSize !== $task['total_bytes']) {
                $fail('network_error', 'downloaded size does not match expected total size');
            }
            if (!$canCall('hash_file')) {
                $fail('unsupported_feature', 'hash_file is unavailable');
            }
            $sha = @hash_file('sha256', $part);
            if ($sha === false) {
                $fail('io_error', 'failed to hash part file');
            }
            $sha = strtolower($sha);
            $task['sha256'] = $sha;
            if ($params['expectedSHA256'] !== '' && $sha !== $params['expectedSHA256']) {
                $task['checksum_verified'] = false;
                $task['can_retry'] = true;
                $fail('checksum_mismatch', 'SHA-256 mismatch: expected ' . $params['expectedSHA256'] . ', got ' . $sha);
            }
            $task['checksum_verified'] = $params['expectedSHA256'] !== '';
            $destStat = @lstat($dest);
            if ($destStat !== false) {
                if (@is_link($dest) || !@is_file($dest)) {
                    $fail('invalid_path', 'destination path changed to a non-regular file');
                }
                if (!$params['overwrite']) {
                    $fail('already_exists', 'destination file appeared during download');
                }
            }
            $renamed = @rename($part, $dest);
            if (!$renamed && $params['overwrite']) {
                @unlink($dest);
                $renamed = @rename($part, $dest);
            }
            if (!$renamed) {
                $fail('io_error', 'atomic replace failed: ' . $dest);
            }
            $task['final_url'] = $currentURL;
            $task['status'] = 'completed';
            $task['slice_completed'] = true;
            $task['total_bytes'] = $finalSize;
            $task['total_bytes_known'] = true;
            $task['bytes_downloaded'] = $finalSize;
            $task['next_offset'] = $finalSize;
            $task['can_retry'] = false;
            $task['resume_invalidated'] = false;
            $task['finished_at'] = $nowISO();
            $task['updated_at'] = $task['finished_at'];
            $task['speed_bytes_per_sec'] = 0;
            $addEvent($task, 'info', 'complete', 'Download completed', array('bytes_downloaded' => (string) $finalSize));
            return array('terminal' => true, 'sliceCompleted' => true);
        }
    };

    $setTaskError = function (&$task, $code, $message) use ($addEvent, $nowISO) {
        $task['status'] = $code === 'canceled' ? 'canceled' : 'failed';
        $task['error_code'] = $code;
        $task['error_message'] = (string) $message;
        $task['finished_at'] = $nowISO();
        $task['updated_at'] = $task['finished_at'];
        $task['speed_bytes_per_sec'] = 0;
        $retryCodes = array(
            'canceled' => 1, 'interrupted' => 1, 'max_bytes_exceeded' => 1,
            'checksum_mismatch' => 1, 'network_error' => 1, 'timeout' => 1,
            'tls_failed' => 1, 'proxy_connect_failed' => 1, 'resume_invalidated' => 1,
        );
        $task['can_retry'] = isset($retryCodes[$code]);
        if ($code === 'resume_invalidated') {
            $task['resume_invalidated'] = true;
        }
        $addEvent($task, 'error', 'error', $task['error_message'], array('error_code' => $code));
    };

    $runStart = function ($params) use (
        $newTask, $generateTaskID, $validateTaskID, $resolveFSPath, $fetchToPart, $setTaskError,
        $flatResponse, $errorResponse, $addEvent, $nowISO, $fail
    ) {
        $taskID = $params['taskID'] !== '' ? $params['taskID'] : $generateTaskID();
        $validateTaskID($taskID);
        $params['taskID'] = $taskID;
        $destCtx = $resolveFSPath($params, true, $params['createParents'], true);
        $task = $newTask($params, $taskID);
        $task['part_path'] = $destCtx['partPath'];
        $task['status'] = 'running';
        $task['started_at'] = $nowISO();
        $task['updated_at'] = $task['started_at'];
        $addEvent($task, 'info', 'start', 'Download started', array(
            'url' => $params['url'],
            'dest_path' => $destCtx['destPath'],
        ));
        if (!$params['restart'] && $params['resume']) {
            $st = @lstat($destCtx['partPath']);
            if ($st !== false) {
                $size = (int) @filesize($destCtx['partPath']);
                $task['bytes_downloaded'] = $size;
                $task['next_offset'] = $size;
            }
        }
        try {
            $fetchToPart($params, $task, $destCtx);
            $task['updated_at'] = $nowISO();
            return $flatResponse($task);
        } catch (Exception $e) {
            $split = explode("\x1F", $e->getMessage(), 2);
            $code = count($split) === 2 ? $split[0] : 'io_error';
            $msg = count($split) === 2 ? $split[1] : $e->getMessage();
            $setTaskError($task, $code, $msg);
            return $errorResponse($code, $msg, $task);
        }
    };

    $runStatus = function ($params) use (
        $newTask, $resolveDestCanonical, $partPath, $flatResponse, $nowISO, $fail
    ) {
        $dest = $resolveDestCanonical($params['destPath'], $params['canonicalAllowedRoots']);
        $part = $partPath($dest, $params['taskID']);
        $partExists = false;
        $bytes = 0;
        $st = @lstat($part);
        if ($st !== false) {
            if (@is_link($part) || !@is_file($part)) {
                $fail('invalid_path', 'part path is not a regular file');
            }
            $partExists = true;
            $bytes = (int) @filesize($part);
        }
        $params['destPath'] = $dest;
        $task = $newTask($params, $params['taskID']);
        $task['status'] = $partExists ? 'running' : 'queued';
        $task['bytes_downloaded'] = $bytes;
        $task['next_offset'] = $bytes;
        $task['part_path'] = $part;
        $task['part_exists'] = $partExists;
        $task['updated_at'] = $nowISO();
        return $flatResponse($task);
    };

    $runCancel = function ($params) use (
        $resolveDestCanonical, $partPath, $newTask, $flatResponse, $errorResponse, $nowISO, $fail
    ) {
        $dest = $resolveDestCanonical($params['destPath'], $params['canonicalAllowedRoots']);
        $part = $partPath($dest, $params['taskID']);
        $st = @lstat($part);
        if ($st !== false) {
            if (@is_link($part) || !@is_file($part)) {
                $fail('invalid_path', 'part path is not a regular file');
            }
            if (!@unlink($part)) {
                $fail('io_error', 'failed to remove part file');
            }
        }
        $params['destPath'] = $dest;
        $task = $newTask($params, $params['taskID']);
        $task['status'] = 'canceled';
        $task['error_code'] = 'canceled';
        $task['error_message'] = 'download canceled';
        $task['can_retry'] = true;
        $task['finished_at'] = $nowISO();
        $task['updated_at'] = $task['finished_at'];
        return $flatResponse($task);
    };

    $runList = function ($jsonEncode) {
        $state = array(
            'tasks' => array(),
            'summary' => array(
                'total' => 0, 'active' => 0, 'queued' => 0, 'running' => 0,
                'completed' => 0, 'failed' => 0, 'canceled' => 0, 'canceling' => 0, 'interrupted' => 0,
            ),
        );
        return array(
            'ok' => '1', 'error_code' => '', 'error_message' => '',
            'tasks_json' => '[]', 'state_json' => $jsonEncode($state),
            'headers_json' => '[]', 'redirects_json' => '[]', 'events_json' => '[]',
        );
    };

    $probeAttempt = function ($params, $method, $rangeExtra) use (
        $sendOnce, $validateURL, $originOf, $stripSensitiveHeaders, $resolveURL, $responseMetaFromHeaders,
        $filenameHint, $makeEvent, $redirectCodes, $fail
    ) {
        $currentURL = $params['url'];
        $currentParsed = $validateURL($currentURL);
        $currentOrigin = $originOf($currentParsed);
        $sourceHeaders = $params['headers'];
        $redirects = array();
        $redirectCount = 0;
        while (true) {
            $record = array('status' => 0, 'headers' => array(), 'meta' => null, 'redirectLocation' => '');
            $onHeaders = function ($status, $headers) use (&$record) {
                $record['status'] = $status;
                $record['headers'] = $headers;
                return false;
            };
            $noop = function ($chunk) {
                return 0;
            };
            $send = $sendOnce($params, $method, $currentURL, $sourceHeaders, $rangeExtra, $onHeaders, $noop);
            $meta = $responseMetaFromHeaders($record['headers'], $fail);
            if ($params['followRedirects'] && isset($redirectCodes[$send['status']]) && $meta['location'] !== '') {
                if ($redirectCount >= $params['maxRedirects']) {
                    $fail('redirect_limit_exceeded', 'redirect limit exceeded');
                }
                $redirects[] = array('url' => $currentURL, 'status_code' => $send['status'], 'location' => $meta['location']);
                $nextURL = $resolveURL($currentURL, $meta['location']);
                $nextParsed = $validateURL($nextURL);
                if ($originOf($nextParsed) !== $currentOrigin) {
                    $sourceHeaders = $stripSensitiveHeaders($sourceHeaders);
                }
                $currentURL = $nextURL;
                $currentParsed = $nextParsed;
                $currentOrigin = $originOf($currentParsed);
                $redirectCount++;
                continue;
            }
            if ($send['error_code'] !== '') {
                return array(
                    'error' => $send['error_code'],
                    'message' => $send['error_message'],
                    'statusCode' => $send['status'],
                    'finalURL' => $currentURL,
                    'meta' => $meta,
                    'redirects' => $redirects,
                    'method' => $method,
                );
            }
            if ($params['proxyURL'] !== '' && $send['status'] === 407) {
                return array(
                    'error' => 'proxy_connect_failed',
                    'message' => 'HTTP proxy returned 407',
                    'statusCode' => $send['status'],
                    'finalURL' => $currentURL,
                    'meta' => $meta,
                    'redirects' => $redirects,
                    'method' => $method,
                );
            }
            if ($send['status'] < 200 || $send['status'] >= 300) {
                return array(
                    'error' => 'http_status_error',
                    'message' => 'HTTP status ' . $send['status'],
                    'statusCode' => $send['status'],
                    'finalURL' => $currentURL,
                    'meta' => $meta,
                    'redirects' => $redirects,
                    'method' => $method,
                );
            }
            return array(
                'error' => '',
                'message' => '',
                'statusCode' => $send['status'],
                'finalURL' => $currentURL,
                'meta' => $meta,
                'redirects' => $redirects,
                'method' => $method,
                'filenameHint' => $filenameHint($currentURL, $record['headers'], $meta['contentDisposition']),
            );
        }
    };

    $runProbe = function ($params) use (
        $probeAttempt, $jsonEncode, $makeEvent, $errorResponse, $flatResponse
    ) {
        $started = microtime(true);
        try {
            $res = $probeAttempt($params, 'HEAD', array());
            if ($res['error'] !== '' && ($res['statusCode'] === 405 || $res['statusCode'] === 501)) {
                $res = $probeAttempt($params, 'GET', array('Range' => 'bytes=0-0'));
            }
            if ($res['error'] !== '') {
                $headers = is_array($res['meta']) ? $res['meta']['headers'] : array();
                $events = array($makeEvent('error', 'probe', $res['message'], array('error_code' => $res['error'])));
                return array(
                    'ok' => '0',
                    'error_code' => $res['error'],
                    'error_message' => $res['message'],
                    'http_status' => (string) $res['statusCode'],
                    'final_url' => $res['finalURL'],
                    'headers_json' => $jsonEncode($headers),
                    'redirects_json' => $jsonEncode($res['redirects']),
                    'events_json' => $jsonEncode($events),
                    'content_length' => (string) ($res['meta'] ? $res['meta']['contentLength'] : 0),
                    'accept_ranges' => ($res['meta'] && $res['meta']['acceptRanges']) ? '1' : '0',
                    'etag' => $res['meta'] ? $res['meta']['etag'] : '',
                    'last_modified' => $res['meta'] ? $res['meta']['lastModified'] : '',
                    'filename_hint' => '',
                );
            }
            $duration = (int) round((microtime(true) - $started) * 1000);
            $events = array($makeEvent('info', 'probe', 'Probe completed', array(
                'method' => $res['method'],
                'duration_ms' => (string) $duration,
            )));
            return array(
                'ok' => '1',
                'error_code' => '',
                'error_message' => '',
                'status' => 'completed',
                'http_status' => (string) $res['statusCode'],
                'final_url' => $res['finalURL'],
                'content_length' => (string) $res['meta']['contentLength'],
                'accept_ranges' => $res['meta']['acceptRanges'] ? '1' : '0',
                'etag' => $res['meta']['etag'],
                'last_modified' => $res['meta']['lastModified'],
                'filename_hint' => isset($res['filenameHint']) ? $res['filenameHint'] : '',
                'headers_json' => $jsonEncode($res['meta']['headers']),
                'redirects_json' => $jsonEncode($res['redirects']),
                'events_json' => $jsonEncode($events),
                'duration_ms' => (string) $duration,
            );
        } catch (Exception $e) {
            $split = explode("\x1F", $e->getMessage(), 2);
            $code = count($split) === 2 ? $split[0] : 'network_error';
            $msg = count($split) === 2 ? $split[1] : $e->getMessage();
            $events = array($makeEvent('error', 'probe', $msg, array('error_code' => $code)));
            return $errorResponse($code, $msg, null, array('events_json' => $jsonEncode($events)));
        }
    };

    try {
        $params = $parseParams();
        if ($params['action'] === 'probe') {
            return $runProbe($params);
        }
        if ($params['action'] === 'start') {
            return $runStart($params);
        }
        if ($params['action'] === 'status') {
            return $runStatus($params);
        }
        if ($params['action'] === 'cancel') {
            return $runCancel($params);
        }
        if ($params['action'] === 'list') {
            return $runList($jsonEncode);
        }
        $fail('invalid_argument', 'unsupported action: ' . $params['action']);
    } catch (Exception $e) {
        $split = explode("\x1F", $e->getMessage(), 2);
        $code = count($split) === 2 ? $split[0] : 'invalid_argument';
        $msg = count($split) === 2 ? $split[1] : $e->getMessage();
        return $errorResponse($code, $msg);
    }
};
