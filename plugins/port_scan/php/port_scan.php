<?php
/**
 * NoOne Official Risk Port Scan Plugin (net.port_scan v1.0.0) for PHP 5.3 - 8.x.
 * Uses non-blocking stream_socket_client + stream_select for concurrent TCP probing,
 * with automatic fallback to fsockopen when stream_socket_client is disabled.
 */
return function ($action, $args) {
    if ($action === 'close') return array();
    if ($action !== 'exec') throw new InvalidArgumentException('unsupported action: ' . $action);

    $t0 = microtime(true);
    $argBytes = function ($k) use ($args) {
        if (!isset($args[$k])) return '';
        $v = $args[$k];
        if (is_object($v) && isset($v->data)) return (string) $v->data;
        return is_string($v) ? $v : '';
    };
    $argStr = function ($k, $def) use ($args) {
        if (!isset($args[$k]) || $args[$k] === '') return $def;
        $v = $args[$k];
        if (is_object($v) && isset($v->data)) return (string) $v->data;
        return is_scalar($v) ? (string) $v : $def;
    };
    $argInt = function ($k, $def) use ($argStr) {
        $s = trim($argStr($k, ''));
        return ($s !== '' && is_numeric($s)) ? (int) $s : $def;
    };
    $errOut = function ($code, $msg) {
        return array('ok' => '0', 'error_code' => $code, 'error_message' => (string) $msg);
    };

    $ip = trim($argStr('ip', ''));
    if ($ip === '') return $errOut('invalid_ip', 'ip is required');

    $ports = array();
    $rawPorts = $argBytes('p');
    if (strlen($rawPorts) >= 2 && (strlen($rawPorts) % 2) === 0) {
        $unpacked = unpack('n*', $rawPorts);
        if (is_array($unpacked)) {
            foreach ($unpacked as $p) {
                if ($p >= 1 && $p <= 65535) $ports[] = (int) $p;
            }
        }
    } else {
        $csv = trim($argStr('ports', ''));
        if ($csv !== '') {
            foreach (preg_split('/[\s,]+/', $csv) as $tok) {
                if ($tok !== '' && ctype_digit($tok)) {
                    $p = (int) $tok;
                    if ($p >= 1 && $p <= 65535) $ports[] = $p;
                }
            }
        }
    }
    $total = count($ports);
    if ($total === 0) return $errOut('invalid_ports', 'ports list is required');
    if ($total > 1024) return $errOut('invalid_ports', 'too many ports');

    $timeoutMs = max(100, min(5000, $argInt('t', 800)));
    $conc = max(1, min(128, $argInt('c', 64)));
    if ($conc > $total) $conc = $total;
    $deadlineMs = max(500, min(25000, $argInt('d', 15000)));
    $timeoutSec = $timeoutMs / 1000.0;
    $hardDeadline = $t0 + ($deadlineMs / 1000.0);

    $disabledRaw = trim((string) @ini_get('disable_functions'));
    $disabled = array();
    if ($disabledRaw !== '') {
        foreach (explode(',', $disabledRaw) as $fn) {
            $fn = strtolower(trim($fn));
            if ($fn !== '') $disabled[$fn] = true;
        }
    }
    $canCall = function ($fn) use ($disabled) {
        return function_exists($fn) && !isset($disabled[strtolower($fn)]);
    };

    $host = (strpos($ip, ':') !== false && $ip[0] !== '[') ? ('[' . $ip . ']') : $ip;
    $open = array();
    $checked = 0;
    $backend = '';

    if ($canCall('stream_socket_client') && $canCall('stream_select')) {
        $backend = 'stream';
        $active = array();
        $meta = array();
        $idx = 0;
        $flags = STREAM_CLIENT_ASYNC_CONNECT | STREAM_CLIENT_CONNECT;

        while ($idx < $total || count($active) > 0) {
            $now = microtime(true);
            if ($now >= $hardDeadline) break;

            while ($idx < $total && count($active) < $conc) {
                $now = microtime(true);
                if ($now >= $hardDeadline) break;
                $port = $ports[$idx++];
                $errno = 0; $errstr = '';
                $s = @stream_socket_client('tcp://' . $host . ':' . $port, $errno, $errstr, 0, $flags);
                if ($s === false) {
                    $checked++;
                    continue;
                }
                @stream_set_blocking($s, 0);
                $id = (int) $s;
                $active[$id] = $s;
                $exp = $now + $timeoutSec;
                $meta[$id] = array($port, $exp > $hardDeadline ? $hardDeadline : $exp);
            }

            if (count($active) === 0) break;

            $now = microtime(true);
            $wait = $hardDeadline - $now;
            if ($wait <= 0) break;
            foreach ($meta as $m) {
                $rem = $m[1] - $now;
                if ($rem < $wait) $wait = $rem;
            }
            if ($wait > 0.05) $wait = 0.05;
            if ($wait < 0.0) $wait = 0.0;

            $r = null;
            $w = array_values($active);
            $e = array_values($active);
            $sec = (int) floor($wait);
            $usec = (int) (($wait - $sec) * 1000000);
            $n = @stream_select($r, $w, $e, $sec, $usec);

            if ($n > 0) {
                if (is_array($e)) {
                    foreach ($e as $s) {
                        $id = (int) $s;
                        if (isset($active[$id])) {
                            unset($active[$id], $meta[$id]);
                            @fclose($s);
                            $checked++;
                        }
                    }
                }
                if (is_array($w)) {
                    foreach ($w as $s) {
                        $id = (int) $s;
                        if (!isset($active[$id])) continue;
                        if (@stream_socket_get_name($s, true) !== false) {
                            $open[] = $meta[$id][0];
                        }
                        unset($active[$id], $meta[$id]);
                        @fclose($s);
                        $checked++;
                    }
                }
            }

            $now = microtime(true);
            foreach ($meta as $id => $m) {
                if ($now >= $m[1]) {
                    @fclose($active[$id]);
                    unset($active[$id], $meta[$id]);
                    $checked++;
                }
            }
        }

        foreach ($active as $s) {
            @fclose($s);
        }
    } elseif ($canCall('fsockopen')) {
        $backend = 'fsockopen';
        foreach ($ports as $port) {
            $rem = $hardDeadline - microtime(true);
            if ($rem <= 0) break;
            $errno = 0; $errstr = '';
            $s = @fsockopen($host, $port, $errno, $errstr, min($timeoutSec, $rem));
            $checked++;
            if ($s !== false) {
                $open[] = $port;
                @fclose($s);
            }
        }
    } else {
        return $errOut('net_disabled', 'PHP outbound socket functions are disabled by disable_functions.');
    }

    $packed = '';
    foreach ($open as $p) {
        $packed .= pack('n', $p);
    }
    $dur = (int) round((microtime(true) - $t0) * 1000);
    return array(
        'ok' => '1',
        'o' => class_exists('NoOneBytes') ? new NoOneBytes($packed) : $packed,
        'n' => (string) $checked,
        'ms' => (string) $dur,
        'b' => $backend,
    );
};
