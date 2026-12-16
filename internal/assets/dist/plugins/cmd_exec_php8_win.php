<?php
return function ($action, $args) {
    if ($action === 'close') return [];
    if ($action !== 'exec') throw new InvalidArgumentException('unsupported action: ' . $action);

    $t0 = microtime(true);
    $options = isset($args['options']) && is_array($args['options']) ? array_merge($args, $args['options']) : $args;
    $argStr = static function (string $k, string $def) use ($options): string {
        $v = $options[$k] ?? '';
        if ($v === '') return $def;
        if (is_object($v) && isset($v->data)) return (string) $v->data;
        return is_scalar($v) ? (string) $v : $def;
    };
    $argInt = static function (string $k, int $def) use ($argStr): int {
        $s = $argStr($k, '');
        return ($s !== '' && is_numeric($s)) ? (int) $s : $def;
    };
    $errOut = static fn(string $code, string $msg): array => ['ok' => '0', 'error_code' => $code, 'error_message' => $msg];

    $cmd = trim($argStr('cmd', ''));
    if ($cmd === '') return $errOut('invalid_command', 'command is required');

    $cwdArg = trim($argStr('cwd', ''));
    $shell = strtolower(trim($argStr('shell', 'auto')));
    $timeoutMs = max(500, min(25000, $argInt('timeout_ms', 10000)));
    $maxStdout = 262144;
    $maxStderr = 131072;

    $origCwd = @getcwd() ?: '.';
    $cwd = $cwdArg !== '' ? $cwdArg : $origCwd;
    if (!@is_dir($cwd)) return $errOut('invalid_cwd', 'working directory does not exist: ' . $cwd);
    $resolvedCwd = @realpath($cwd) ?: $cwd;

    $isStandaloneCd = (strcasecmp($cmd, 'cd') === 0) || (
        stripos($cmd, 'cd ') === 0
        && !str_contains($cmd, '&&')
        && !str_contains($cmd, '||')
        && !str_contains($cmd, ';')
        && !str_contains($cmd, '|')
        && !str_contains($cmd, "\n")
    );
    if ($isStandaloneCd) {
        $target = trim(substr($cmd, 2));
        if (strlen($target) >= 2 && (($target[0] === '"' && str_ends_with($target, '"')) || ($target[0] === "'" && str_ends_with($target, "'")))) {
            $target = substr($target, 1, -1);
        }
        if ($target === '' || $target === '~') {
            $home = @getenv('USERPROFILE') ?: @getenv('HOME');
            $nextDir = ($home !== false && $home !== '') ? $home : $resolvedCwd;
        } else {
            $isAbs = ($target[0] === '/' || $target[0] === '\\' || preg_match('/^[A-Za-z]:[\\\\\/]/', $target) === 1);
            $nextDir = $isAbs ? $target : ($resolvedCwd . '\\' . $target);
        }
        $realNext = @realpath($nextDir);
        $dur = (string) ((int) round((microtime(true) - $t0) * 1000));
        if ($realNext === false || !@is_dir($realNext)) {
            return ['ok' => '1', 'exit_code' => '1', 'stdout' => '', 'stderr' => "cd: no such directory: $target\n", 'cwd' => $resolvedCwd, 'backend' => 'builtin-cd', 'duration_ms' => $dur, 'truncated' => '0'];
        }
        return ['ok' => '1', 'exit_code' => '0', 'stdout' => '', 'stderr' => '', 'cwd' => $realNext, 'backend' => 'builtin-cd', 'duration_ms' => $dur, 'truncated' => '0'];
    }

    $disabled = [];
    foreach (explode(',', strtolower(trim((string) @ini_get('disable_functions')))) as $fn) {
        $fn = trim($fn);
        if ($fn !== '') $disabled[$fn] = true;
    }
    $canCall = static fn(string $fn): bool => function_exists($fn) && !isset($disabled[$fn]);
    $truncated = false;

    if ($canCall('proc_open')) {
        $argv = ($shell === 'powershell')
            ? ['powershell.exe', '-NoProfile', '-NonInteractive', '-Command', $cmd]
            : ['cmd.exe', '/c', $cmd];
        $pipes = [];
        $proc = @proc_open($argv, [0 => ['pipe', 'r'], 1 => ['pipe', 'w'], 2 => ['pipe', 'w']], $pipes, $resolvedCwd, null, ['bypass_shell' => true]);
        if (is_resource($proc)) {
            if (isset($pipes[0])) @fclose($pipes[0]);
            @stream_set_blocking($pipes[1], false);
            @stream_set_blocking($pipes[2], false);

            $stdout = '';
            $stderr = '';
            $deadline = $t0 + ($timeoutMs / 1000.0);
            $timedOut = false;
            $exitCode = -1;

            while (true) {
                $status = @proc_get_status($proc);
                $read = [];
                if (!feof($pipes[1])) $read[] = $pipes[1];
                if (!feof($pipes[2])) $read[] = $pipes[2];
                if ($read) {
                    $w = null; $e = null;
                    $wait = min(0.05, max(0.0, $deadline - microtime(true)));
                    $sec = (int) floor($wait);
                    @stream_select($read, $w, $e, $sec, (int) (($wait - $sec) * 1000000));
                    foreach ($read as $r) {
                        $c = @fread($r, 8192);
                        if ($c === false || $c === '') continue;
                        if ($r === $pipes[1]) {
                            if (strlen($stdout) < $maxStdout) $stdout .= substr($c, 0, $maxStdout - strlen($stdout));
                            else $truncated = true;
                        } else {
                            if (strlen($stderr) < $maxStderr) $stderr .= substr($c, 0, $maxStderr - strlen($stderr));
                            else $truncated = true;
                        }
                    }
                }
                if (!$status['running']) {
                    $exitCode = (int) $status['exitcode'];
                    while (!feof($pipes[1]) && ($c = @fread($pipes[1], 8192)) !== false && $c !== '') {
                        if (strlen($stdout) < $maxStdout) $stdout .= substr($c, 0, $maxStdout - strlen($stdout));
                        else $truncated = true;
                    }
                    while (!feof($pipes[2]) && ($c = @fread($pipes[2], 8192)) !== false && $c !== '') {
                        if (strlen($stderr) < $maxStderr) $stderr .= substr($c, 0, $maxStderr - strlen($stderr));
                        else $truncated = true;
                    }
                    break;
                }
                if (microtime(true) >= $deadline) {
                    $timedOut = true;
                    @proc_terminate($proc);
                    break;
                }
                if (!$read) usleep(10000);
            }
            @fclose($pipes[1]);
            @fclose($pipes[2]);
            $rc = @proc_close($proc);
            if ($exitCode < 0 && is_int($rc)) $exitCode = $rc;
            $dur = (string) ((int) round((microtime(true) - $t0) * 1000));
            if ($timedOut) {
                return ['ok' => '0', 'error_code' => 'exec_timeout', 'error_message' => "command exceeded timeout ($timeoutMs ms)", 'stdout' => $stdout, 'stderr' => $stderr, 'cwd' => $resolvedCwd, 'backend' => 'proc_open', 'duration_ms' => $dur, 'truncated' => $truncated ? '1' : '0'];
            }
            return ['ok' => '1', 'exit_code' => (string) $exitCode, 'stdout' => $stdout, 'stderr' => $stderr, 'cwd' => $resolvedCwd, 'backend' => 'proc_open', 'duration_ms' => $dur, 'truncated' => $truncated ? '1' : '0'];
        }
    }

    @chdir($resolvedCwd);
    $stdout = ''; $exitCode = 0; $backend = '';
    if ($canCall('exec')) {
        $lines = []; $ret = 0; @exec($cmd . ' 2>&1', $lines, $ret);
        $stdout = $lines ? implode("\n", $lines) . "\n" : ''; $exitCode = (int) $ret; $backend = 'exec';
    } elseif ($canCall('shell_exec')) {
        $res = @shell_exec($cmd . ' 2>&1'); $stdout = is_string($res) ? $res : ''; $backend = 'shell_exec';
    }
    @chdir($origCwd);
    if ($backend === '') return $errOut('exec_disabled', 'All PHP process execution functions are disabled by disable_functions.');
    if (strlen($stdout) > $maxStdout) { $truncated = true; $stdout = substr($stdout, 0, $maxStdout); }
    return ['ok' => '1', 'exit_code' => (string) $exitCode, 'stdout' => $stdout, 'stderr' => '', 'cwd' => $resolvedCwd, 'backend' => $backend, 'duration_ms' => (string) ((int) round((microtime(true) - $t0) * 1000)), 'truncated' => $truncated ? '1' : '0'];
};
