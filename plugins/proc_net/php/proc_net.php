<?php
/**
 * NoOne Process & Port Collector Plugin (sys.proc_net v1.0.0) for PHP 5.3 - 8.x.
 * Linux reads /proc directly with single-pass inode->pid mapping; Windows/Unix fall back to CLI.
 */
return function ($action, $args) {
    if ($action === 'close') return array();
    if ($action !== 'exec') throw new InvalidArgumentException('unsupported action: ' . $action);

    $t0 = microtime(true);
    $argStr = function ($k, $def) use ($args) {
        if (!isset($args[$k]) || $args[$k] === '') return $def;
        $v = $args[$k];
        if (is_object($v) && isset($v->data)) return (string) $v->data;
        return is_scalar($v) ? (string) $v : $def;
    };
    $errOut = function ($code, $msg) {
        return array('ok' => '0', 'error_code' => $code, 'error_message' => (string) $msg);
    };

    $mode = strtolower(trim($argStr('m', 'all')));
    if ($mode !== 'proc' && $mode !== 'net') $mode = 'all';
    $tRaw = trim($argStr('t', '8000'));
    $timeoutMs = is_numeric($tRaw) ? (int) $tRaw : 8000;
    if ($timeoutMs < 1000) $timeoutMs = 1000;
    if ($timeoutMs > 20000) $timeoutMs = 20000;
    $deadline = $t0 + ($timeoutMs / 1000.0);
    $wantProc = ($mode !== 'net');
    $wantNet = ($mode !== 'proc');

    $isWin = (DIRECTORY_SEPARATOR === '\\');
    $hasProcFs = !$isWin && @is_dir('/proc/self');
    $osTag = $isWin ? 'windows' : ($hasProcFs ? 'linux' : (stripos(PHP_OS, 'darwin') !== false ? 'darwin' : 'unix'));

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

    $runCmd = function ($cmd, $allowExitOneEmpty = false) use ($canCall, $deadline) {
        if (microtime(true) >= $deadline) {
            return array('', 'command timed out');
        }
        if ($canCall('proc_open')) {
            $desc = array(
                0 => array('pipe', 'r'),
                1 => array('pipe', 'w'),
                2 => array('pipe', 'w'),
            );
            $pipes = array();
            $proc = @proc_open($cmd, $desc, $pipes);
            if (is_resource($proc)) {
                if (isset($pipes[0])) @fclose($pipes[0]);
                @stream_set_blocking($pipes[1], false);
                @stream_set_blocking($pipes[2], false);
                $out = '';
                $errBuf = '';
                $timedOut = false;
                $exitCode = -1;
                $open = array(1 => $pipes[1], 2 => $pipes[2]);
                while (count($open) > 0) {
                    $rem = $deadline - microtime(true);
                    if ($rem <= 0) {
                        $timedOut = true;
                        break;
                    }
                    $read = array_values($open);
                    $w = null;
                    $e = null;
                    $sec = (int) floor(min($rem, 0.2));
                    $usec = (int) ((min($rem, 0.2) - $sec) * 1000000);
                    $n = @stream_select($read, $w, $e, $sec, $usec);
                    if ($n === false) {
                        break;
                    }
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
                    if (is_array($st) && !$st['running']) {
                        if (isset($st['exitcode']) && $st['exitcode'] >= 0) {
                            $exitCode = (int) $st['exitcode'];
                        }
                    }
                }
                foreach ($open as $stream) {
                    @fclose($stream);
                }
                if ($timedOut) {
                    if ($canCall('proc_terminate')) @proc_terminate($proc);
                    @proc_close($proc);
                    return array('', 'command timed out');
                }
                $rc = @proc_close($proc);
                if ($exitCode < 0) $exitCode = (int) $rc;
                if ($exitCode !== 0) {
                    if ($allowExitOneEmpty && $exitCode === 1 && $out === '' && trim($errBuf) === '') {
                        return array('', '');
                    }
                    $detail = trim($errBuf);
                    $msg = 'command exited with code ' . $exitCode . ($detail !== '' ? (': ' . substr($detail, 0, 512)) : '');
                    return array('', $msg);
                }
                return array($out, '');
            }
        }
        if ($canCall('exec')) {
            $lines = array();
            $ret = 0;
            @exec($cmd, $lines, $ret);
            $out = substr(implode("\n", $lines) . (count($lines) > 0 ? "\n" : ''), 0, 1048576);
            if ($ret !== 0) {
                if ($allowExitOneEmpty && $ret === 1 && $out === '') {
                    return array('', '');
                }
                return array('', 'command exited with code ' . $ret);
            }
            return array($out, '');
        }
        if ($canCall('popen')) {
            $fp = @popen($cmd, 'r');
            if ($fp !== false) {
                $out = '';
                while (!feof($fp) && strlen($out) < 1048576) {
                    $c = @fread($fp, 8192);
                    if ($c === false || $c === '') break;
                    $out .= $c;
                }
                $rc = @pclose($fp);
                if (is_int($rc) && $rc !== 0) {
                    if ($allowExitOneEmpty && ($rc === 1 || $rc === 256) && $out === '') {
                        return array('', '');
                    }
                    return array('', 'command exited with code ' . $rc);
                }
                return array(substr($out, 0, 1048576), '');
            }
        }
        if ($canCall('shell_exec')) {
            $res = @shell_exec($cmd);
            if (!is_string($res)) {
                return array('', 'shell_exec failed');
            }
            return array(substr($res, 0, 1048576), '');
        }
        return array('', 'process execution functions disabled');
    };

    $pf = ''; $nf = ''; $backend = '';
    $procText = ''; $netText = ''; $uidText = '';
    $pw = ''; $nw = '';
    $truncated = false;

    if ($hasProcFs) {
        $backend = 'procfs';
        $netRows = array();
        $needInodes = array();

        if ($wantNet) {
            $nf = 'ln';
            $files = array(
                array('t', '/proc/net/tcp'),
                array('t6', '/proc/net/tcp6'),
                array('u', '/proc/net/udp'),
                array('u6', '/proc/net/udp6'),
            );
            foreach ($files as $pair) {
                $raw = @file_get_contents($pair[1]);
                if (!is_string($raw) || $raw === '') continue;
                $lines = explode("\n", $raw);
                $cnt = count($lines);
                for ($i = 1; $i < $cnt; $i++) {
                    $line = trim($lines[$i]);
                    if ($line === '') continue;
                    $cols = preg_split('/\s+/', $line);
                    if (!is_array($cols) || count($cols) < 10) continue;
                    if (count($netRows) >= 4096) { $truncated = true; break; }
                    $ino = $cols[9];
                    $netRows[] = array($pair[0], $cols[1], $cols[2], $cols[3], $ino);
                    if ($ino !== '0') $needInodes[$ino] = true;
                }
            }
        }

        $inodeToPid = array();
        $usedUids = array();
        $procLines = array();
        $procCount = 0;
        $procBytes = 0;
        $canReadlink = $canCall('readlink');
        $needCount = count($needInodes);

        $dh = @opendir('/proc');
        if ($dh !== false) {
            while (($pid = readdir($dh)) !== false) {
                if (!ctype_digit($pid)) continue;
                $dir = '/proc/' . $pid;
                if ($wantProc) {
                    if ($procCount < 2048 && $procBytes < 2097152) {
                        $st = @file_get_contents($dir . '/status', false, null, 0, 2048);
                        if (is_string($st) && $st !== '') {
                            $name = ''; $state = ''; $ppid = '0'; $uid = ''; $rss = '0';
                            foreach (explode("\n", $st) as $l) {
                                if (strpos($l, 'Name:') === 0) $name = str_replace(array("\t", "\r", "\n"), ' ', trim(substr($l, 5)));
                                elseif (strpos($l, 'State:') === 0) { $v = trim(substr($l, 6)); if ($v !== '') $state = $v[0]; }
                                elseif (strpos($l, 'PPid:') === 0) $ppid = trim(substr($l, 5));
                                elseif (strpos($l, 'Uid:') === 0) { $u = preg_split('/\s+/', trim(substr($l, 4))); if (!empty($u[0])) $uid = $u[0]; }
                                elseif (strpos($l, 'VmRSS:') === 0) { $r = preg_split('/\s+/', trim(substr($l, 6))); if (!empty($r[0])) $rss = $r[0]; }
                            }
                            if ($uid !== '') $usedUids[$uid] = true;
                            $cmd = @file_get_contents($dir . '/cmdline', false, null, 0, 4096);
                            $cmd = is_string($cmd) ? trim(str_replace(array("\0", "\t", "\r", "\n"), ' ', $cmd)) : '';
                            $line = $pid . "\t" . $ppid . "\t" . $uid . "\t" . $state . "\t" . $rss . "\t" . $name . "\t" . $cmd;
                            $procLines[] = $line;
                            $procBytes += strlen($line) + 1;
                            $procCount++;
                        }
                    } else {
                        $truncated = true;
                    }
                }
                if ($needCount > 0 && $canReadlink && count($inodeToPid) < $needCount) {
                    $fdh = @opendir($dir . '/fd');
                    if ($fdh !== false) {
                        while (($fd = readdir($fdh)) !== false) {
                            if ($fd === '.' || $fd === '..') continue;
                            $target = @readlink($dir . '/fd/' . $fd);
                            if (!is_string($target)) continue;
                            $pos = strpos($target, 'socket:[');
                            if ($pos === false) continue;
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

        if ($wantProc) {
            $pf = 'lp';
            $procText = count($procLines) > 0 ? implode("\n", $procLines) . "\n" : '';
        }
        if ($wantNet && count($netRows) > 0) {
            $netLines = array();
            foreach ($netRows as $row) {
                $pid = isset($inodeToPid[$row[4]]) ? $inodeToPid[$row[4]] : '0';
                $netLines[] = $row[0] . "\t" . $row[1] . "\t" . $row[2] . "\t" . $row[3] . "\t" . $pid;
            }
            $netText = implode("\n", $netLines) . "\n";
        }
        if (count($usedUids) > 0) {
            $pwRaw = @file_get_contents('/etc/passwd');
            if (is_string($pwRaw) && $pwRaw !== '') {
                $uLines = array();
                foreach (explode("\n", $pwRaw) as $l) {
                    $cols = explode(':', $l);
                    if (count($cols) >= 3 && isset($usedUids[$cols[2]])) {
                        $uLines[] = $cols[2] . "\t" . $cols[0];
                    }
                }
                if (count($uLines) > 0) $uidText = implode("\n", $uLines) . "\n";
            }
        }
    } elseif ($isWin) {
        $backend = 'win-cmd';
        if ($wantProc) {
            $pf = 'wt';
            $r = $runCmd('tasklist /FO CSV /NH');
            $procText = $r[0]; $pw = $r[1];
        }
        if ($wantNet) {
            $nf = 'wn';
            $r = $runCmd('netstat -ano');
            if ($r[1] !== '') {
                $nw = $r[1];
            } else {
                $keep = array();
                foreach (explode("\n", $r[0]) as $l) {
                    $t = trim($l);
                    if (strpos($t, 'TCP') === 0 || strpos($t, 'UDP') === 0) $keep[] = $t;
                }
                $netText = count($keep) > 0 ? implode("\n", $keep) . "\n" : '';
            }
        }
    } else {
        $backend = 'unix-cmd';
        if ($wantProc) {
            $pf = 'ps';
            $r = $runCmd('ps -axww -o pid=,ppid=,rss=,user=,args=');
            $procText = $r[0]; $pw = $r[1];
        }
        if ($wantNet) {
            $nf = 'lf';
            $r = $runCmd('lsof -nP -iTCP -iUDP -F pPnT', true);
            $netText = $r[0]; $nw = $r[1];
        }
    }

    if (($wantProc && $procText === '' && $pw !== '') && (!$wantNet || ($netText === '' && $nw !== ''))) {
        return $errOut('collect_failed', $pw !== '' ? $pw : $nw);
    }

    $zFlag = '0';
    $pPayload = $procText;
    $nPayload = $netText;
    if ((strlen($pPayload) + strlen($nPayload)) > 512 && $canCall('gzencode')) {
        $zp = $pPayload !== '' ? @gzencode($pPayload, 6) : '';
        $zn = $nPayload !== '' ? @gzencode($nPayload, 6) : '';
        if (is_string($zp) && is_string($zn) && (strlen($zp) + strlen($zn)) < (strlen($pPayload) + strlen($nPayload))) {
            $pPayload = $zp;
            $nPayload = $zn;
            $zFlag = 'g';
        }
    }

    $dur = (int) round((microtime(true) - $t0) * 1000);
    $res = array(
        'ok' => '1',
        'os' => $osTag,
        'pf' => $pf,
        'nf' => $nf,
        'p' => class_exists('NoOneBytes') ? new NoOneBytes($pPayload) : $pPayload,
        'n' => class_exists('NoOneBytes') ? new NoOneBytes($nPayload) : $nPayload,
        'z' => $zFlag,
        'b' => $backend,
        'ms' => (string) $dur,
    );
    if ($uidText !== '') $res['u'] = $uidText;
    if ($truncated) $res['tr'] = '1';
    if ($pw !== '') $res['pw'] = $pw;
    if ($nw !== '') $res['nw'] = $nw;
    return $res;
};
