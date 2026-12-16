<?php
return function ($action, $args) {
    if ($action === 'close') return [];
    if ($action !== 'exec') throw new InvalidArgumentException('unsupported action: ' . $action);

    $t0 = microtime(true);
    $argBytes = static function (string $k) use ($args): string {
        $v = $args[$k] ?? null;
        if (is_object($v) && isset($v->data)) return (string) $v->data;
        return is_string($v) ? $v : '';
    };
    $argStr = static function (string $k, string $def) use ($args): string {
        $v = $args[$k] ?? '';
        if ($v === '') return $def;
        if (is_object($v) && isset($v->data)) return (string) $v->data;
        return is_scalar($v) ? (string) $v : $def;
    };
    $argInt = static function (string $k, int $def) use ($argStr): int {
        $s = trim($argStr($k, ''));
        return ($s !== '' && is_numeric($s)) ? (int) $s : $def;
    };
    $errOut = static fn(string $code, string $msg): array => ['ok' => '0', 'error_code' => $code, 'error_message' => $msg];

    $ip = trim($argStr('ip', ''));
    if ($ip === '') return $errOut('invalid_ip', 'ip is required');

    $ports = [];
    $rawPorts = $argBytes('p');
    if (strlen($rawPorts) >= 2 && (strlen($rawPorts) & 1) === 0) {
        foreach (unpack('n*', $rawPorts) ?: [] as $p) {
            if ($p >= 1 && $p <= 65535) $ports[] = (int) $p;
        }
    } else {
        $csv = trim($argStr('ports', ''));
        if ($csv !== '') {
            foreach (preg_split('/[\s,]+/', $csv) ?: [] as $tok) {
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

    $timeoutSec = max(100, min(5000, $argInt('t', 800))) / 1000.0;
    $conc = min($total, max(1, min(128, $argInt('c', 64))));
    $hardDeadline = $t0 + (max(500, min(25000, $argInt('d', 15000))) / 1000.0);

    $disabled = [];
    foreach (explode(',', strtolower(trim((string) @ini_get('disable_functions')))) as $fn) {
        $fn = trim($fn);
        if ($fn !== '') $disabled[$fn] = true;
    }
    $canCall = static fn(string $fn): bool => function_exists($fn) && !isset($disabled[$fn]);

    $host = (str_contains($ip, ':') && !str_starts_with($ip, '[')) ? "[$ip]" : $ip;
    $open = [];
    $checked = 0;
    $backend = '';

    if ($canCall('stream_socket_client') && $canCall('stream_select')) {
        $backend = 'stream';
        $active = [];
        $meta = [];
        $idx = 0;
        $flags = STREAM_CLIENT_ASYNC_CONNECT | STREAM_CLIENT_CONNECT;

        while ($idx < $total || count($active) > 0) {
            if (microtime(true) >= $hardDeadline) break;

            while ($idx < $total && count($active) < $conc) {
                $now = microtime(true);
                if ($now >= $hardDeadline) break;
                $port = $ports[$idx++];
                $errno = 0;
                $errstr = '';
                $s = @stream_socket_client("tcp://$host:$port", $errno, $errstr, 0, $flags);
                if ($s === false) {
                    $checked++;
                    continue;
                }
                @stream_set_blocking($s, false);
                $id = get_resource_id($s);
                $active[$id] = $s;
                $meta[$id] = [$port, min($hardDeadline, $now + $timeoutSec)];
            }
            if (count($active) === 0) break;

            $now = microtime(true);
            $wait = $hardDeadline - $now;
            if ($wait <= 0) break;
            foreach ($meta as $m) {
                $wait = min($wait, $m[1] - $now);
            }
            $wait = max(0.0, min(0.05, $wait));
            $r = null;
            $w = array_values($active);
            $e = array_values($active);
            $sec = (int) floor($wait);
            $n = @stream_select($r, $w, $e, $sec, (int) (($wait - $sec) * 1000000));

            if ($n > 0) {
                foreach ($e ?? [] as $s) {
                    $id = get_resource_id($s);
                    if (isset($active[$id])) {
                        unset($active[$id], $meta[$id]);
                        @fclose($s);
                        $checked++;
                    }
                }
                foreach ($w ?? [] as $s) {
                    $id = get_resource_id($s);
                    if (!isset($active[$id])) continue;
                    if (@stream_socket_get_name($s, true) !== false) {
                        $open[] = $meta[$id][0];
                    }
                    unset($active[$id], $meta[$id]);
                    @fclose($s);
                    $checked++;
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
        foreach ($active as $s) @fclose($s);
    } elseif ($canCall('fsockopen')) {
        $backend = 'fsockopen';
        foreach ($ports as $port) {
            $rem = $hardDeadline - microtime(true);
            if ($rem <= 0) break;
            $errno = 0;
            $errstr = '';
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

    $packed = $open ? pack('n*', ...$open) : '';
    return [
        'ok' => '1',
        'o' => class_exists('NoOneBytes') ? new NoOneBytes($packed) : $packed,
        'n' => (string) $checked,
        'ms' => (string) ((int) round((microtime(true) - $t0) * 1000)),
        'b' => $backend,
    ];
};
