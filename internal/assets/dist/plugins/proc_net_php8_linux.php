<?php
return function ($action, $args) {
    if ($action === 'close') return [];
    if ($action !== 'exec') throw new InvalidArgumentException('unsupported action: ' . $action);

    $t0 = microtime(true);
    $argStr = static function (string $k, string $def) use ($args): string {
        $v = $args[$k] ?? '';
        if ($v === '') return $def;
        if (is_object($v) && isset($v->data)) return (string) $v->data;
        return is_scalar($v) ? (string) $v : $def;
    };

    $mode = strtolower(trim($argStr('m', 'all')));
    if ($mode !== 'proc' && $mode !== 'net') $mode = 'all';
    $wantProc = ($mode !== 'net');
    $wantNet = ($mode !== 'proc');

    $disabled = [];
    foreach (explode(',', strtolower(trim((string) @ini_get('disable_functions')))) as $fn) {
        $fn = trim($fn);
        if ($fn !== '') $disabled[$fn] = true;
    }
    $canCall = static fn(string $fn): bool => function_exists($fn) && !isset($disabled[$fn]);

    $netRows = [];
    $needInodes = [];
    $truncated = false;

    if ($wantNet) {
        foreach ([['t', '/proc/net/tcp'], ['t6', '/proc/net/tcp6'], ['u', '/proc/net/udp'], ['u6', '/proc/net/udp6']] as [$tag, $file]) {
            $raw = @file_get_contents($file);
            if (!is_string($raw) || $raw === '') continue;
            $lines = explode("\n", $raw);
            for ($i = 1, $cnt = count($lines); $i < $cnt; $i++) {
                $line = trim($lines[$i]);
                if ($line === '') continue;
                $cols = preg_split('/\s+/', $line);
                if (!is_array($cols) || count($cols) < 10) continue;
                if (count($netRows) >= 4096) { $truncated = true; break; }
                $ino = $cols[9];
                $netRows[] = [$tag, $cols[1], $cols[2], $cols[3], $ino];
                if ($ino !== '0') $needInodes[$ino] = true;
            }
        }
    }

    $inodeToPid = [];
    $usedUids = [];
    $procLines = [];
    $procBytes = 0;
    $canReadlink = $canCall('readlink');
    $needCount = count($needInodes);

    $dh = @opendir('/proc');
    if ($dh !== false) {
        while (($pid = readdir($dh)) !== false) {
            if (!ctype_digit($pid)) continue;
            $dir = "/proc/$pid";
            if ($wantProc) {
                if (count($procLines) < 2048 && $procBytes < 2097152) {
                    $st = @file_get_contents("$dir/status", false, null, 0, 2048);
                    if (is_string($st) && $st !== '') {
                        $name = ''; $state = ''; $ppid = '0'; $uid = ''; $rss = '0';
                        foreach (explode("\n", $st) as $l) {
                            if (str_starts_with($l, 'Name:')) $name = str_replace(["\t", "\r", "\n"], ' ', trim(substr($l, 5)));
                            elseif (str_starts_with($l, 'State:')) { $v = trim(substr($l, 6)); if ($v !== '') $state = $v[0]; }
                            elseif (str_starts_with($l, 'PPid:')) $ppid = trim(substr($l, 5));
                            elseif (str_starts_with($l, 'Uid:')) { $u = preg_split('/\s+/', trim(substr($l, 4))); if (!empty($u[0])) $uid = $u[0]; }
                            elseif (str_starts_with($l, 'VmRSS:')) { $r = preg_split('/\s+/', trim(substr($l, 6))); if (!empty($r[0])) $rss = $r[0]; }
                        }
                        if ($uid !== '') $usedUids[$uid] = true;
                        $cmd = @file_get_contents("$dir/cmdline", false, null, 0, 4096);
                        $cmd = is_string($cmd) ? trim(str_replace(["\0", "\t", "\r", "\n"], ' ', $cmd)) : '';
                        $line = "$pid\t$ppid\t$uid\t$state\t$rss\t$name\t$cmd";
                        $procLines[] = $line;
                        $procBytes += strlen($line) + 1;
                    }
                } else {
                    $truncated = true;
                }
            }
            if ($needCount > 0 && $canReadlink && count($inodeToPid) < $needCount) {
                $fdh = @opendir("$dir/fd");
                if ($fdh !== false) {
                    while (($fd = readdir($fdh)) !== false) {
                        if ($fd === '.' || $fd === '..') continue;
                        $target = @readlink("$dir/fd/$fd");
                        if (!is_string($target) || !str_contains($target, 'socket:[')) continue;
                        $pos = strpos($target, 'socket:[');
                        $end = strpos($target, ']', $pos + 8);
                        if ($end === false) continue;
                        $ino = substr($target, $pos + 8, $end - ($pos + 8));
                        if (isset($needInodes[$ino]) && !isset($inodeToPid[$ino])) {
                            $inodeToPid[$ino] = $pid;
                        }
                    }
                    @closedir($fdh);
                }
            }
        }
        @closedir($dh);
    }

    $procText = ($wantProc && $procLines) ? implode("\n", $procLines) . "\n" : '';
    $netText = '';
    if ($wantNet && $netRows) {
        $netLines = [];
        foreach ($netRows as $r) {
            $pid = $inodeToPid[$r[4]] ?? '0';
            $netLines[] = "$r[0]\t$r[1]\t$r[2]\t$r[3]\t$pid";
        }
        $netText = implode("\n", $netLines) . "\n";
    }
    $uidText = '';
    if ($usedUids) {
        $pwRaw = @file_get_contents('/etc/passwd');
        if (is_string($pwRaw) && $pwRaw !== '') {
            $uLines = [];
            foreach (explode("\n", $pwRaw) as $l) {
                $cols = explode(':', $l);
                if (count($cols) >= 3 && isset($usedUids[$cols[2]])) $uLines[] = "$cols[2]\t$cols[0]";
            }
            if ($uLines) $uidText = implode("\n", $uLines) . "\n";
        }
    }

    $zFlag = '0';
    if ((strlen($procText) + strlen($netText)) > 512 && $canCall('gzencode')) {
        $zp = $procText !== '' ? @gzencode($procText, 6) : '';
        $zn = $netText !== '' ? @gzencode($netText, 6) : '';
        if (is_string($zp) && is_string($zn) && (strlen($zp) + strlen($zn)) < (strlen($procText) + strlen($netText))) {
            $procText = $zp;
            $netText = $zn;
            $zFlag = 'g';
        }
    }

    $res = [
        'ok' => '1',
        'os' => 'linux',
        'pf' => $wantProc ? 'lp' : '',
        'nf' => $wantNet ? 'ln' : '',
        'p' => class_exists('NoOneBytes') ? new NoOneBytes($procText) : $procText,
        'n' => class_exists('NoOneBytes') ? new NoOneBytes($netText) : $netText,
        'z' => $zFlag,
        'b' => 'procfs',
        'ms' => (string) ((int) round((microtime(true) - $t0) * 1000)),
    ];
    if ($uidText !== '') $res['u'] = $uidText;
    if ($truncated) $res['tr'] = '1';
    return $res;
};
