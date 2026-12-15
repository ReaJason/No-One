<?php
/**
 * NoOne Official Command Execution Plugin (cmd.exec v1.0.0) for PHP 5.3 - 8.x.
 * Automatically inspects disable_functions and selects the safest available execution backend.
 */
return function ($action, $args) {
    if ($action === 'close') return array();
    if ($action !== 'exec') throw new InvalidArgumentException('unsupported action: ' . $action);

    $t0 = microtime(true);
    $options = $args; if (isset($args['options']) && is_array($args['options'])) $options = array_merge($args, $args['options']);
    $argStr = function ($k, $def) use ($options) {
        if (!isset($options[$k]) || $options[$k] === '') return $def;
        $v = $options[$k];
        if (is_object($v) && isset($v->data)) return (string) $v->data;
        return is_scalar($v) ? (string) $v : $def;
    };
    $argInt = function ($k, $def) use ($argStr) {
        $s = $argStr($k, '');
        return ($s !== '' && is_numeric($s)) ? (int) $s : $def;
    };
    $errOut = function ($code, $msg) {
        return array('ok' => '0', 'error_code' => $code, 'error_message' => (string) $msg);
    };

    $cmd = trim($argStr('cmd', ''));
    if ($cmd === '') return $errOut('invalid_command', 'command is required');

    $cwdArg = trim($argStr('cwd', ''));
    $timeoutMs = $argInt('timeout_ms', 10000);
    if ($timeoutMs < 500) $timeoutMs = 500;
    if ($timeoutMs > 25000) $timeoutMs = 25000;

    $maxStdout = 262144;
    $maxStderr = 131072;

    $origCwd = @getcwd();
    if ($origCwd === false) $origCwd = '.';
    $cwd = $cwdArg !== '' ? $cwdArg : $origCwd;
    if (!@is_dir($cwd)) {
        return $errOut('invalid_cwd', 'working directory does not exist: ' . $cwd);
    }
    $resolvedCwd = @realpath($cwd);
    if ($resolvedCwd === false) $resolvedCwd = $cwd;

    // Handle standalone "cd <dir>" cleanly
    $isStandaloneCd = ($cmd === 'cd') || (
        strpos($cmd, 'cd ') === 0
        && strpos($cmd, '&&') === false
        && strpos($cmd, '||') === false
        && strpos($cmd, ';') === false
        && strpos($cmd, '|') === false
        && strpos($cmd, "\n") === false
    );
    if ($isStandaloneCd) {
        $target = trim(substr($cmd, 2));
        if (strlen($target) >= 2 && (($target[0] === '"' && substr($target, -1) === '"') || ($target[0] === "'" && substr($target, -1) === "'"))) {
            $target = substr($target, 1, -1);
        }
        if ($target === '' || $target === '~') {
            $home = @getenv('HOME');
            $nextDir = ($home !== false && $home !== '') ? $home : $resolvedCwd;
        } else {
            $isAbs = ($target[0] === '/' || preg_match('/^[A-Za-z]:[\\\\\/]/', $target));
            $nextDir = $isAbs ? $target : ($resolvedCwd . DIRECTORY_SEPARATOR . $target);
        }
        $realNext = @realpath($nextDir);
        $dur = (int) round((microtime(true) - $t0) * 1000);
        if ($realNext === false || !@is_dir($realNext)) {
            return array(
                'ok' => '1', 'exit_code' => '1', 'stdout' => '',
                'stderr' => 'cd: no such directory: ' . $target . "\n",
                'cwd' => $resolvedCwd, 'backend' => 'builtin-cd',
                'duration_ms' => (string) $dur, 'truncated' => '0',
            );
        }
        return array(
            'ok' => '1', 'exit_code' => '0', 'stdout' => '', 'stderr' => '',
            'cwd' => $realNext, 'backend' => 'builtin-cd',
            'duration_ms' => (string) $dur, 'truncated' => '0',
        );
    }

    $disabledRaw = trim((string) @ini_get('disable_functions'));
    $disabledSet = array();
    if ($disabledRaw !== '') {
        foreach (explode(',', $disabledRaw) as $fn) {
            $fn = strtolower(trim($fn));
            if ($fn !== '') $disabledSet[$fn] = true;
        }
    }
    $canCall = function ($fn) use ($disabledSet) {
        return function_exists($fn) && !isset($disabledSet[strtolower($fn)]);
    };

    $capBytes = function ($s, $cap, &$truncated) {
        if (strlen($s) > $cap) {
            $truncated = true;
            return substr($s, 0, $cap);
        }
        return $s;
    };

    $truncated = false;

    // 1. Preferred: proc_open (separated stdout/stderr, exit code, hard timeout)
    if ($canCall('proc_open')) {
        $descriptors = array(
            0 => array('pipe', 'r'),
            1 => array('pipe', 'w'),
            2 => array('pipe', 'w'),
        );
        $pipes = array();
        $proc = @proc_open($cmd, $descriptors, $pipes, $resolvedCwd);
        if (is_resource($proc)) {
            if (isset($pipes[0])) @fclose($pipes[0]);
            if (isset($pipes[1])) @stream_set_blocking($pipes[1], false);
            if (isset($pipes[2])) @stream_set_blocking($pipes[2], false);

            $stdout = '';
            $stderr = '';
            $deadline = $t0 + ($timeoutMs / 1000.0);
            $timedOut = false;
            $exitCode = -1;

            while (true) {
                $status = @proc_get_status($proc);
                $read = array();
                if (isset($pipes[1]) && !feof($pipes[1])) $read[] = $pipes[1];
                if (isset($pipes[2]) && !feof($pipes[2])) $read[] = $pipes[2];

                if (count($read) > 0) {
                    $w = null; $e = null;
                    $remSec = max(0.0, $deadline - microtime(true));
                    $sec = (int) floor(min(0.05, $remSec));
                    $usec = (int) ((min(0.05, $remSec) - $sec) * 1000000);
                    @stream_select($read, $w, $e, $sec, $usec);
                    foreach ($read as $r) {
                        $chunk = @fread($r, 8192);
                        if ($chunk === false || $chunk === '') continue;
                        if ($r === $pipes[1]) {
                            if (strlen($stdout) < $maxStdout) {
                                $stdout .= substr($chunk, 0, $maxStdout - strlen($stdout));
                                if (strlen($stdout) >= $maxStdout) $truncated = true;
                            } else {
                                $truncated = true;
                            }
                        } else {
                            if (strlen($stderr) < $maxStderr) {
                                $stderr .= substr($chunk, 0, $maxStderr - strlen($stderr));
                                if (strlen($stderr) >= $maxStderr) $truncated = true;
                            } else {
                                $truncated = true;
                            }
                        }
                    }
                }
                if (!$status['running']) {
                    $exitCode = (int) $status['exitcode'];
                    // Drain remaining bytes
                    if (isset($pipes[1])) {
                        while (!feof($pipes[1])) {
                            $c = @fread($pipes[1], 8192);
                            if ($c === false || $c === '') break;
                            if (strlen($stdout) < $maxStdout) $stdout .= substr($c, 0, $maxStdout - strlen($stdout));
                            else $truncated = true;
                        }
                    }
                    if (isset($pipes[2])) {
                        while (!feof($pipes[2])) {
                            $c = @fread($pipes[2], 8192);
                            if ($c === false || $c === '') break;
                            if (strlen($stderr) < $maxStderr) $stderr .= substr($c, 0, $maxStderr - strlen($stderr));
                            else $truncated = true;
                        }
                    }
                    break;
                }
                if (microtime(true) >= $deadline) {
                    $timedOut = true;
                    @proc_terminate($proc, 9);
                    break;
                }
                if (count($read) === 0) usleep(15000);
            }

            if (isset($pipes[1])) @fclose($pipes[1]);
            if (isset($pipes[2])) @fclose($pipes[2]);
            $closeCode = @proc_close($proc);
            if ($exitCode < 0 && is_int($closeCode)) $exitCode = $closeCode;
            $dur = (int) round((microtime(true) - $t0) * 1000);

            if ($timedOut) {
                return array(
                    'ok' => '0', 'error_code' => 'exec_timeout',
                    'error_message' => 'command exceeded timeout (' . $timeoutMs . ' ms)',
                    'stdout' => $stdout, 'stderr' => $stderr,
                    'cwd' => $resolvedCwd, 'backend' => 'proc_open',
                    'duration_ms' => (string) $dur, 'truncated' => $truncated ? '1' : '0',
                );
            }
            return array(
                'ok' => '1', 'exit_code' => (string) $exitCode,
                'stdout' => $stdout, 'stderr' => $stderr,
                'cwd' => $resolvedCwd, 'backend' => 'proc_open',
                'duration_ms' => (string) $dur, 'truncated' => $truncated ? '1' : '0',
            );
        }
    }

    // Fallback backends: switch cwd temporarily and restore after execution
    @chdir($resolvedCwd);
    $stdout = '';
    $stderr = '';
    $exitCode = 0;
    $backend = '';

    if ($canCall('exec')) {
        $lines = array();
        $ret = 0;
        @exec($cmd . ' 2>&1', $lines, $ret);
        $stdout = count($lines) > 0 ? implode("\n", $lines) . "\n" : '';
        $exitCode = (int) $ret;
        $backend = 'exec';
    } elseif ($canCall('shell_exec')) {
        $res = @shell_exec($cmd . ' 2>&1');
        $stdout = is_string($res) ? $res : '';
        $backend = 'shell_exec';
    } elseif ($canCall('passthru')) {
        ob_start();
        $ret = 0;
        @passthru($cmd . ' 2>&1', $ret);
        $stdout = (string) ob_get_clean();
        $exitCode = (int) $ret;
        $backend = 'passthru';
    } elseif ($canCall('system')) {
        ob_start();
        $ret = 0;
        @system($cmd . ' 2>&1', $ret);
        $stdout = (string) ob_get_clean();
        $exitCode = (int) $ret;
        $backend = 'system';
    } elseif ($canCall('popen')) {
        $fp = @popen($cmd . ' 2>&1', 'r');
        if ($fp !== false) {
            while (!feof($fp)) {
                $c = @fread($fp, 8192);
                if ($c === false || $c === '') break;
                if (strlen($stdout) < $maxStdout) $stdout .= substr($c, 0, $maxStdout - strlen($stdout));
                else $truncated = true;
            }
            $rc = @pclose($fp);
            $exitCode = is_int($rc) ? (($rc >> 8) & 0xff) : 0;
            $backend = 'popen';
        }
    }
    @chdir($origCwd);

    if ($backend === '') {
        return $errOut(
            'exec_disabled',
            'All PHP process execution functions (proc_open, exec, shell_exec, passthru, system, popen) are disabled by disable_functions.'
        );
    }

    $stdout = $capBytes($stdout, $maxStdout, $truncated);
    $dur = (int) round((microtime(true) - $t0) * 1000);
    return array(
        'ok' => '1', 'exit_code' => (string) $exitCode,
        'stdout' => $stdout, 'stderr' => $stderr,
        'cwd' => $resolvedCwd, 'backend' => $backend,
        'duration_ms' => (string) $dur, 'truncated' => $truncated ? '1' : '0',
    );
};
