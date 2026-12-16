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
    $tRaw = trim($argStr('t', '8000'));
    $timeoutMs = max(1000, min(20000, is_numeric($tRaw) ? (int) $tRaw : 8000));
    $deadline = $t0 + ($timeoutMs / 1000.0);
    $wantProc = ($mode !== 'net');
    $wantNet = ($mode !== 'proc');

    $disabled = [];
    foreach (explode(',', strtolower(trim((string) @ini_get('disable_functions')))) as $fn) {
        $fn = trim($fn);
        if ($fn !== '') $disabled[$fn] = true;
    }
    $canCall = static fn(string $fn): bool => function_exists($fn) && !isset($disabled[$fn]);

    $runCmd = static function (array $argv, string $cmdStr, bool $allowExitOneEmpty = false) use ($canCall, $deadline): array {
        if (microtime(true) >= $deadline) {
            return ['', 'command timed out'];
        }
        if ($canCall('proc_open')) {
            $pipes = [];
            $proc = @proc_open($argv, [0 => ['pipe', 'r'], 1 => ['pipe', 'w'], 2 => ['pipe', 'w']], $pipes);
            if (is_resource($proc)) {
                if (isset($pipes[0])) @fclose($pipes[0]);
                @stream_set_blocking($pipes[1], false);
                @stream_set_blocking($pipes[2], false);
                $out = '';
                $errBuf = '';
                $timedOut = false;
                $exitCode = -1;
                $open = [1 => $pipes[1], 2 => $pipes[2]];
                while ($open !== []) {
                    $rem = $deadline - microtime(true);
                    if ($rem <= 0) {
                        $timedOut = true;
                        break;
                    }
                    $read = array_values($open);
                    $w = null;
                    $e = null;
                    $slice = min($rem, 0.2);
                    $sec = (int) floor($slice);
                    $usec = (int) (($slice - $sec) * 1000000);
                    if (@stream_select($read, $w, $e, $sec, $usec) === false) break;
                    foreach ($open as $idx => $stream) {
                        $chunk = @fread($stream, 8192);
                        if (is_string($chunk) && $chunk !== '') {
                            if ($idx === 1 && strlen($out) < 1048576) {
                                $out .= substr($chunk, 0, 1048576 - strlen($out));
                            } elseif ($idx === 2 && strlen($errBuf) < 4096) {
                                $errBuf .= substr($chunk, 0, 4096 - strlen($errBuf));
                            }
                        }
                        if (@feof($stream)) {
                            @fclose($stream);
                            unset($open[$idx]);
                        }
                    }
                    $st = @proc_get_status($proc);
                    if (is_array($st) && !$st['running'] && isset($st['exitcode']) && $st['exitcode'] >= 0) {
                        $exitCode = (int) $st['exitcode'];
                    }
                }
                foreach ($open as $stream) @fclose($stream);
                if ($timedOut) {
                    if ($canCall('proc_terminate')) @proc_terminate($proc);
                    @proc_close($proc);
                    return ['', 'command timed out'];
                }
                $rc = @proc_close($proc);
                if ($exitCode < 0) $exitCode = (int) $rc;
                if ($exitCode !== 0) {
                    if ($allowExitOneEmpty && $exitCode === 1 && $out === '' && trim($errBuf) === '') {
                        return ['', ''];
                    }
                    $detail = trim($errBuf);
                    return ['', 'command exited with code ' . $exitCode . ($detail !== '' ? ': ' . substr($detail, 0, 512) : '')];
                }
                return [$out, ''];
            }
        }
        if ($canCall('exec')) {
            $lines = [];
            $ret = 0;
            @exec($cmdStr, $lines, $ret);
            $out = substr(implode("\n", $lines) . ($lines ? "\n" : ''), 0, 1048576);
            if ($ret !== 0) {
                if ($allowExitOneEmpty && $ret === 1 && $out === '') return ['', ''];
                return ['', 'command exited with code ' . $ret];
            }
            return [$out, ''];
        }
        if ($canCall('popen')) {
            $fp = @popen($cmdStr, 'r');
            if ($fp !== false) {
                $out = '';
                while (!feof($fp) && strlen($out) < 1048576) {
                    $c = @fread($fp, 8192);
                    if ($c === false || $c === '') break;
                    $out .= $c;
                }
                $rc = @pclose($fp);
                if (is_int($rc) && $rc !== 0) {
                    if ($allowExitOneEmpty && ($rc === 1 || $rc === 256) && $out === '') return ['', ''];
                    return ['', 'command exited with code ' . $rc];
                }
                return [substr($out, 0, 1048576), ''];
            }
        }
        if ($canCall('shell_exec')) {
            $res = @shell_exec($cmdStr);
            if (!is_string($res)) return ['', 'shell_exec failed'];
            return [substr($res, 0, 1048576), ''];
        }
        return ['', 'process execution functions disabled'];
    };

    $procText = ''; $netText = ''; $pw = ''; $nw = '';
    if ($wantProc) [$procText, $pw] = $runCmd(['ps', '-axww', '-o', 'pid=,ppid=,rss=,user=,args='], 'ps -axww -o pid=,ppid=,rss=,user=,args=');
    if ($wantNet) [$netText, $nw] = $runCmd(['lsof', '-nP', '-iTCP', '-iUDP', '-F', 'pPnT'], 'lsof -nP -iTCP -iUDP -F pPnT', true);

    if (($wantProc && $procText === '' && $pw !== '') && (!$wantNet || ($netText === '' && $nw !== ''))) {
        return ['ok' => '0', 'error_code' => 'collect_failed', 'error_message' => $pw !== '' ? $pw : $nw];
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

    $osTag = stripos(PHP_OS, 'darwin') !== false ? 'darwin' : 'unix';
    $res = [
        'ok' => '1',
        'os' => $osTag,
        'pf' => $wantProc ? 'ps' : '',
        'nf' => $wantNet ? 'lf' : '',
        'p' => class_exists('NoOneBytes') ? new NoOneBytes($procText) : $procText,
        'n' => class_exists('NoOneBytes') ? new NoOneBytes($netText) : $netText,
        'z' => $zFlag,
        'b' => 'unix-cmd',
        'ms' => (string) ((int) round((microtime(true) - $t0) * 1000)),
    ];
    if ($pw !== '') $res['pw'] = $pw;
    if ($nw !== '') $res['nw'] = $nw;
    return $res;
};
