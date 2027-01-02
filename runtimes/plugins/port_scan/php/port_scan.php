<?php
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

    sort($open);
    $packed = '';
    foreach ($open as $p) {
        $packed .= pack('n', $p);
    }
    $dur = (int) round((microtime(true) - $t0) * 1000);
    $result = array(
        'ok' => '1',
        'o' => class_exists('NoOneBytes') ? new NoOneBytes($packed) : $packed,
        'n' => (string) $checked,
        'ms' => (string) $dur,
        'b' => $backend,
    );

    $enhanced = $argStr('gb', '') === '1' || $argStr('fp', '') === '1' || $argStr('ud', '') === '1';
    if (!$enhanced) return $result;

    $psSafeText = function ($s) {
        if (function_exists('preg_match') && @preg_match('//u', $s)) return $s;
        if (function_exists('iconv')) {
            $c = @iconv('UTF-8', 'UTF-8//IGNORE', $s);
            if ($c !== false) return $c;
        }
        return preg_replace('/[^\x09\x0A\x0D\x20-\x7E]/', '?', $s);
    };
    $psHex = function ($b) {
        $out = '';
        $n = strlen($b);
        for ($i = 0; $i < $n; $i++) $out .= sprintf('%02x', ord($b[$i]));
        return $out;
    };
    $psServiceForPort = function ($port) {
        $map = array(
            21 => 'ftp', 22 => 'ssh', 23 => 'telnet', 25 => 'smtp', 53 => 'dns',
            80 => 'http', 110 => 'pop3', 111 => 'rpcbind', 135 => 'msrpc', 139 => 'netbios-ssn',
            143 => 'imap', 443 => 'https', 445 => 'smb', 1433 => 'mssql', 1521 => 'oracle',
            2049 => 'nfs', 2375 => 'docker', 3306 => 'mysql', 3389 => 'rdp', 5432 => 'postgres',
            5900 => 'vnc', 6379 => 'redis', 8000 => 'http', 8008 => 'http', 8080 => 'http',
            8081 => 'http', 8443 => 'https', 8888 => 'http', 9200 => 'elasticsearch',
            11211 => 'memcached', 27017 => 'mongodb',
        );
        return isset($map[$port]) ? $map[$port] : 'unknown';
    };
    $psUdpService = function ($port) {
        $map = array(
            53 => 'domain', 67 => 'dhcp', 68 => 'dhcp', 69 => 'tftp', 111 => 'rpcbind',
            123 => 'ntp', 137 => 'netbios-ns', 138 => 'netbios-dgm', 161 => 'snmp',
            162 => 'snmptrap', 500 => 'isakmp', 514 => 'syslog', 1900 => 'ssdp',
            5353 => 'mdns', 5355 => 'llmnr', 11211 => 'memcache', 27017 => 'mongodb',
        );
        return isset($map[$port]) ? $map[$port] : '';
    };
    $psBannerProbe = function ($port) {
        if (in_array($port, array(80, 8000, 8008, 8080, 8081, 8888), true)) {
            return "HEAD / HTTP/1.0\r\nHost: localhost\r\nUser-Agent: NetRecon/1.0\r\nConnection: close\r\n\r\n";
        }
        if ($port === 6379) return "PING\r\n";
        if ($port === 11211) return "version\r\n";
        return '';
    };
    $grabBanners = isset($args['gb']) && $argStr('gb', '') === '1';
    $wantFingerprint = isset($args['fp']) && $argStr('fp', '') === '1';
    $wantUdp = isset($args['ud']) && $argStr('ud', '') === '1';
    $bannerTimeout = max(100, min(5000, $argInt('bt', 1200)));
    $bannerMaxBytes = max(64, min(8192, $argInt('bb', 2048)));
    $udpTimeout = max(100, min(10000, $argInt('ut', 1500)));
    $udpMaxBytes = max(64, min(65536, $argInt('um', 4096)));
    $enhBudget = max(300, min(15000, $argInt('eh', 6000)));
    $enhDeadline = microtime(true) + ($enhBudget / 1000.0);
    $udpPorts = array();
    $rawUdpPorts = $argBytes('up');
    if (strlen($rawUdpPorts) >= 2 && (strlen($rawUdpPorts) % 2) === 0) {
        $unpackedUdp = unpack('n*', $rawUdpPorts);
        if (is_array($unpackedUdp)) {
            foreach ($unpackedUdp as $up) {
                if ($up >= 1 && $up <= 65535 && !in_array($up, $udpPorts, true)) $udpPorts[] = (int) $up;
            }
        }
    }
    sort($udpPorts);
    $udpPayload = '';
    if ($wantUdp) {
        $uh = preg_replace('/[ \t\r\n\f\v]+/', '', $argStr('uh', ''));
        if ($uh !== null && $uh !== '') {
            if ((strlen($uh) % 2) !== 0 || !ctype_xdigit($uh)) return $errOut('invalid_udp_payload', 'udp payload hex is invalid');
            $udpPayload = pack('H*', $uh);
        }
    }

    $psCapture = function ($port, $timeoutMs, $maxBytes) use ($host, $psHex, $psBannerProbe, $psSafeText, $canCall) {
        $start = microtime(true);
        $raw = '';
        $errCode = '';
        $errMsg = '';
        $s = false;
        $errno = 0;
        $errstr = '';
        $sec = max(0.05, $timeoutMs / 1000.0);
        if ($canCall('stream_socket_client')) {
            $s = @stream_socket_client('tcp://' . $host . ':' . $port, $errno, $errstr, $sec);
        } elseif ($canCall('fsockopen')) {
            $s = @fsockopen($host, $port, $errno, $errstr, $sec);
        }
        if ($s === false) {
            $dur = (int) round((microtime(true) - $start) * 1000);
            $msg = $errstr !== '' ? $errstr : 'connection failed';
            return array('raw' => '', 'banner' => '', 'bytes' => 0, 'dur' => $dur, 'ec' => 'banner_connect_failed', 'em' => $msg);
        }
        @stream_set_blocking($s, false);
        $probe = $psBannerProbe($port);
        if ($probe !== '') @fwrite($s, $probe);
        $deadline = microtime(true) + ($timeoutMs / 1000.0);
        $timedOut = false;
        while (strlen($raw) < $maxBytes) {
            $rem = $deadline - microtime(true);
            if ($rem <= 0) { $timedOut = true; break; }
            $r = array($s); $w = null; $e = null;
            $secI = (int) floor($rem);
            $usecI = (int) (($rem - $secI) * 1000000);
            $sel = @stream_select($r, $w, $e, $secI, $usecI);
            if ($sel === false) break;
            if ($sel === 0) { $timedOut = true; break; }
            $chunk = @fread($s, min(4096, $maxBytes - strlen($raw)));
            if ($chunk === false || $chunk === '') {
                if (@feof($s)) break;
                if (microtime(true) >= $deadline) { $timedOut = true; break; }
                continue;
            }
            $raw .= $chunk;
        }
        @fclose($s);
        $dur = (int) round((microtime(true) - $start) * 1000);
        if (strlen($raw) === 0) {
            $errCode = $timedOut ? 'banner_timeout' : 'banner_empty';
            $errMsg = $timedOut ? 'banner capture timed out' : 'connection closed without banner data';
        }
        return array('raw' => $raw, 'banner' => $psSafeText($raw), 'bytes' => strlen($raw), 'dur' => $dur, 'ec' => $errCode, 'em' => $errMsg);
    };

    $psAnalyze = function ($port, $raw, $banner) use ($psServiceForPort) {
        $info = array('service' => 'unknown', 'product' => '', 'version' => '', 'confidence' => 'low', 'evidence' => array());
        $first = $banner;
        $nl = strpos($first, "\n");
        if ($nl !== false) $first = substr($first, 0, $nl);
        $first = rtrim($first, "\r\n");
        $head = strlen($banner) > 2048 ? substr($banner, 0, 2048) : $banner;
        if (strpos($banner, 'SSH-') === 0) {
            $info['service'] = 'ssh'; $info['confidence'] = 'high';
            $firstDash = strpos($first, '-');
            $secondDash = $firstDash === false ? false : strpos($first, '-', $firstDash + 1);
            $sw = $secondDash === false ? '' : substr($first, $secondDash + 1);
            $wsp = strpos($sw, ' '); if ($wsp !== false) $sw = substr($sw, 0, $wsp);
            if (preg_match('/^([A-Za-z0-9.]+)[_\/-]([0-9][^\s]*)$/', $sw, $sm)) {
                $info['product'] = $sm[1]; $info['version'] = $sm[2];
            } elseif ($sw !== '') { $info['product'] = $sw; }
            $info['evidence'][] = $first;
            return $info;
        }
        if (strpos($head, 'HTTP/') !== false || stripos($head, 'Server:') !== false) {
            $info['service'] = ($port === 443 || $port === 8443) ? 'https' : 'http'; $info['confidence'] = 'high';
            $lines = explode("\n", $banner);
            foreach ($lines as $line) {
                $line = rtrim($line, "\r");
                if (stripos($line, 'Server:') === 0) {
                    $sv = trim(substr($line, 7));
                    if ($sv !== '') {
                        $token = preg_split('/\s+/', $sv);
                        $firstToken = count($token) > 0 ? $token[0] : $sv;
                        $slash = strpos($firstToken, '/');
                        if ($slash !== false && $slash > 0) { $info['product'] = substr($firstToken, 0, $slash); $info['version'] = substr($firstToken, $slash + 1); }
                        else { $info['product'] = $firstToken; }
                        $info['evidence'][] = 'Server: ' . $sv;
                    }
                    break;
                }
            }
            if (preg_match('/<title>([^<]*)<\/title>/i', $head, $m)) {
                $t = trim($m[1]); if ($t !== '') $info['evidence'][] = 'title: ' . $t;
            }
            if (count($info['evidence']) === 0) $info['evidence'][] = $first;
            return $info;
        }
        foreach (array('vsFTPd', 'ProFTPD', 'FileZilla', 'Pure-FTPd', 'Microsoft FTP') as $prod) {
            if (stripos($head, $prod) !== false) {
                $info['service'] = 'ftp'; $info['product'] = $prod; $info['confidence'] = 'high'; $info['evidence'][] = $first; return $info;
            }
        }
        if (strpos($head, '220') === 0 && (stripos($head, 'ftp') !== false || $port === 21)) {
            $info['service'] = 'ftp'; $info['confidence'] = 'medium'; $info['evidence'][] = $first; return $info;
        }
        foreach (array('Postfix', 'Exim', 'Sendmail', 'Microsoft ESMTP', 'Exchange') as $prod) {
            if (stripos($head, $prod) !== false) {
                $info['service'] = 'smtp'; $info['product'] = $prod; $info['confidence'] = 'high'; $info['evidence'][] = $first; return $info;
            }
        }
        if (strpos($head, '220') === 0 && (stripos($head, 'smtp') !== false || stripos($head, 'esmtp') !== false || $port === 25)) {
            $info['service'] = 'smtp'; $info['confidence'] = 'medium'; $info['evidence'][] = $first; return $info;
        }
        if (strpos($head, '+OK') === 0 && $port === 110) { $info['service'] = 'pop3'; $info['confidence'] = 'medium'; $info['evidence'][] = $first; return $info; }
        if (strpos($head, '* OK') === 0 && $port === 143) { $info['service'] = 'imap'; $info['confidence'] = 'medium'; $info['evidence'][] = $first; return $info; }
        if (stripos($head, '+PONG') !== false || stripos($head, '-NOAUTH') !== false || ($port === 6379 && stripos($head, 'redis') !== false)) {
            $info['service'] = 'redis'; $info['product'] = 'Redis';
            if (preg_match('/redis_version:([^\s\r\n]+)/i', $head, $rm)) $info['version'] = $rm[1];
            $info['confidence'] = 'high'; $info['evidence'][] = $first; return $info;
        }
        if (preg_match('/^(?:STAT\s+)?VERSION\s+(\S+)/i', $first, $mm)) { $info['service'] = 'memcached'; $info['product'] = 'Memcached'; $info['version'] = $mm[1]; $info['confidence'] = 'high'; $info['evidence'][] = $first; return $info; }
        if (strpos($head, 'RFB ') === 0) { $info['service'] = 'vnc'; $info['product'] = 'VNC'; $rp = explode(' ', $first); if (count($rp) >= 2) $info['version'] = $rp[1]; $info['confidence'] = 'high'; $info['evidence'][] = $first; return $info; }
        if (strlen($raw) >= 5 && ord($raw[4]) === 0x0a) {
            $end = 5; $n = strlen($raw);
            while ($end < $n && ord($raw[$end]) !== 0 && $end < 128) $end++;
            if ($end > 5) { $info['service'] = 'mysql'; $info['product'] = 'MySQL'; $info['version'] = substr($raw, 5, $end - 5); $info['confidence'] = 'high'; $info['evidence'][] = 'mysql_handshake_version=' . $info['version']; return $info; }
        }
        if (strlen($raw) >= 4 && ord($raw[0]) === 0xfe && substr($raw, 1, 3) === 'SMB') { $info['service'] = 'smb'; $info['product'] = 'Microsoft SMB2'; $info['confidence'] = 'high'; $info['evidence'][] = 'SMB2 negotiate response'; return $info; }
        if (strlen($raw) >= 4 && ord($raw[0]) === 0xff && substr($raw, 1, 3) === 'SMB') { $info['service'] = 'smb'; $info['product'] = 'Microsoft SMB1'; $info['confidence'] = 'high'; $info['evidence'][] = 'SMB1 response'; return $info; }
        if (strlen($raw) >= 4 && ord($raw[0]) === 0x03 && ord($raw[1]) === 0x00 && ord($raw[2]) === 0x00) { $info['service'] = 'rdp'; $info['product'] = 'Microsoft RDP'; $info['confidence'] = 'medium'; $info['evidence'][] = 'TPKT/X.224 header'; return $info; }
        if (strlen($raw) >= 2 && ord($raw[0]) === 0x16 && ord($raw[1]) === 0x03) { $info['service'] = 'tls'; $info['product'] = 'TLS'; $info['confidence'] = 'medium'; $info['evidence'][] = 'TLS record header 16 03'; return $info; }
        $info['service'] = $psServiceForPort($port);
        $info['evidence'][] = $first !== '' ? $first : 'open_port';
        return $info;
    };

    $bannerItems = array();
    $fpItems = array();
    $udpItems = array();
    $rawByPort = array();
    $bannerByPort = array();
    $sortedOpen = array_values(array_unique($open));
    sort($sortedOpen);
    if ($grabBanners || $wantFingerprint) {
        foreach ($sortedOpen as $port) {
            $rem = $enhDeadline - microtime(true);
            if ($rem < 0.02) continue;
            $to = (int) max(50, min($bannerTimeout, $rem * 1000));
            $cap = $psCapture($port, $to, $bannerMaxBytes);
            $rawByPort[$port] = $cap['raw'];
            $bannerByPort[$port] = $cap['banner'];
            if ($grabBanners) {
                $item = array(
                    'port' => $port,
                    'banner' => $cap['banner'],
                    'bytes_read' => $cap['bytes'],
                    'duration_ms' => $cap['dur'],
                );
                if ($cap['raw'] !== '') $item['raw_hex'] = $psHex($cap['raw']);
                if ($cap['ec'] !== '') { $item['error_code'] = $cap['ec']; $item['error_message'] = $cap['em']; }
                $bannerItems[] = $item;
            }
        }
    }
    if ($wantFingerprint) {
        foreach ($sortedOpen as $port) {
            $raw = isset($rawByPort[$port]) ? $rawByPort[$port] : '';
            $bn = isset($bannerByPort[$port]) ? $bannerByPort[$port] : '';
            $info = $psAnalyze($port, $raw, $bn);
            $item = array('port' => $port, 'service' => $info['service']);
            if ($info['product'] !== '') $item['product'] = $info['product'];
            if ($info['version'] !== '') $item['version'] = $info['version'];
            $item['confidence'] = $info['confidence'];
            if (count($info['evidence']) > 0) $item['evidence'] = $info['evidence'];
            $fpItems[] = $item;
        }
    }
    $respondedUdp = array();
    if ($wantUdp && count($udpPorts) > 0) {
        foreach ($udpPorts as $up) {
            $rem = $enhDeadline - microtime(true);
            if ($rem < 0.02) {
                $udpItems[] = array(
                    'host' => $ip, 'port' => $up, 'status' => 'error', 'sent_hex' => $psHex($udpPayload),
                    'sent_bytes' => strlen($udpPayload), 'response_bytes' => 0,
                    'service' => $psUdpService($up), 'duration_ms' => 0,
                    'error_code' => 'budget_exhausted', 'error_message' => 'enhanced scan budget exhausted before UDP probe',
                );
                continue;
            }
            $start = microtime(true);
            $toMs = (int) max(50, min($udpTimeout, $rem * 1000));
            $timeoutSec = $toMs / 1000.0;
            $status = 'no_response'; $data = ''; $source = ''; $ec = ''; $em = '';
            $psUdpSockErr = function ($s, $checkSoErr) {
                $se = 0; $sm = '';
                if (is_resource($s) && function_exists('socket_import_stream')) {
                    $rs = @socket_import_stream($s);
                    if ($rs !== false) {
                        if ($checkSoErr && function_exists('socket_get_option') && defined('SOL_SOCKET') && defined('SO_ERROR')) {
                            $opt = @socket_get_option($rs, SOL_SOCKET, SO_ERROR);
                            if (is_int($opt) && $opt > 0) $se = $opt;
                        }
                        if ($se === 0 && function_exists('socket_last_error')) {
                            $le = @socket_last_error($rs);
                            if (is_int($le) && $le > 0) $se = $le;
                        }
                        if ($se > 0 && function_exists('socket_strerror')) {
                            $sm = trim((string) @socket_strerror($se));
                        }
                    }
                }
                return array($se, $sm);
            };
            $psUdpClassify = function ($phase, $en, $es, $lm, $se, $sm, $fb) {
                $eff = ($en > 0) ? $en : $se;
                $parts = array();
                foreach (array($es, $sm, $lm) as $p) {
                    $t = trim((string) $p);
                    if ($t !== '' && !in_array($t, $parts, true)) $parts[] = $t;
                }
                $comb = count($parts) > 0 ? implode('; ', $parts) : $fb;
                $low = strtolower($comb);
                $code = 'udp_error';
                if (in_array($eff, array(111, 61, 10061, 104, 54, 10054), true)
                    || strpos($low, 'connection refused') !== false
                    || strpos($low, 'connection reset') !== false
                    || strpos($low, 'port unreachable') !== false) {
                    $code = 'port_unreachable';
                } elseif (in_array($eff, array(13, 1, 10013), true)
                    || strpos($low, 'permission denied') !== false
                    || strpos($low, 'operation not permitted') !== false) {
                    $code = 'net_disabled';
                }
                $pref = 'UDP ' . $phase . ' failed';
                if ($eff > 0) $pref .= ' (errno=' . $eff . ')';
                return array($code, $comb !== '' ? ($pref . ': ' . $comb) : $pref);
            };
            $sock = false; $errno = 0; $errstr = '';
            if ($canCall('stream_socket_client')) {
                if (function_exists('error_clear_last')) @error_clear_last();
                $sock = @stream_socket_client('udp://' . $host . ':' . $up, $errno, $errstr, $timeoutSec);
            }
            if ($sock === false) {
                $last = error_get_last();
                $lm = (is_array($last) && isset($last['message'])) ? (string) $last['message'] : '';
                $cls = $psUdpClassify('connect', $errno, $errstr, $lm, 0, '', 'UDP socket creation failed');
                $status = 'error'; $ec = $cls[0]; $em = $cls[1];
            } else {
                @stream_set_blocking($sock, false);
                if (function_exists('error_clear_last')) @error_clear_last();
                $sent = function_exists('stream_socket_sendto') ? @stream_socket_sendto($sock, $udpPayload) : @fwrite($sock, $udpPayload);
                if ($sent === false) {
                    $last = error_get_last();
                    $lm = (is_array($last) && isset($last['message'])) ? (string) $last['message'] : '';
                    $se = $psUdpSockErr($sock, true);
                    $cls = $psUdpClassify('send', 0, '', $lm, $se[0], $se[1], 'UDP send failed');
                    $status = 'error'; $ec = $cls[0]; $em = $cls[1];
                } else {
                    $r = array($sock); $w = null; $e = null;
                    $secI = (int) floor($timeoutSec);
                    $usecI = (int) (($timeoutSec - $secI) * 1000000);
                    if (function_exists('error_clear_last')) @error_clear_last();
                    $sel = @stream_select($r, $w, $e, $secI, $usecI);
                    if ($sel === false) {
                        $last = error_get_last();
                        $lm = (is_array($last) && isset($last['message'])) ? (string) $last['message'] : '';
                        $se = $psUdpSockErr($sock, true);
                        $cls = $psUdpClassify('select', 0, '', $lm, $se[0], $se[1], 'UDP select failed');
                        $status = 'error'; $ec = $cls[0]; $em = $cls[1];
                    } elseif ($sel === 0) {
                        $status = 'no_response'; $ec = 'timeout'; $em = 'no UDP response received before timeout';
                    } else {
                        $soBefore = $psUdpSockErr($sock, true);
                        if ($soBefore[0] > 0) {
                            $cls = $psUdpClassify('receive', 0, '', '', $soBefore[0], $soBefore[1], 'UDP receive failed');
                            $status = 'error'; $ec = $cls[0]; $em = $cls[1];
                        } else {
                            $peer = '';
                            if (function_exists('error_clear_last')) @error_clear_last();
                            $data = @stream_socket_recvfrom($sock, 65536, 0, $peer);
                            if ($data === false || ($data === '' && ($peer === '' || $peer === null))) {
                                $last = error_get_last();
                                $lm = (is_array($last) && isset($last['message'])) ? (string) $last['message'] : '';
                                $se = $psUdpSockErr($sock, false);
                                if ($lm !== '' || $se[0] > 0) {
                                    $cls = $psUdpClassify('receive', 0, '', $lm, $se[0], $se[1], 'UDP receive failed');
                                    $status = 'error'; $ec = $cls[0]; $em = $cls[1];
                                } else {
                                    $status = 'no_response'; $ec = 'timeout'; $em = 'no UDP response received before timeout';
                                }
                            } else {
                                $status = 'responded'; $source = is_string($peer) ? $peer : '';
                                if (strlen($data) > $udpMaxBytes) $data = substr($data, 0, $udpMaxBytes);
                                $respondedUdp[] = $up;
                            }
                        }
                    }
                }
                @fclose($sock);
            }
            $dur = (int) round((microtime(true) - $start) * 1000);
            $item = array(
                'host' => $ip, 'port' => $up, 'status' => $status,
                'sent_hex' => $psHex($udpPayload), 'sent_bytes' => strlen($udpPayload),
                'response_bytes' => ($status === 'responded') ? strlen($data) : 0,
                'service' => $psUdpService($up), 'duration_ms' => $dur,
            );
            if ($status === 'responded') {
                $item['response_hex'] = $psHex($data);
                $item['response_base64'] = base64_encode($data);
                $item['response_text'] = $psSafeText($data);
                if ($source !== '') $item['source'] = $source;
            } elseif ($ec !== '') { $item['error_code'] = $ec; $item['error_message'] = $em; }
            $udpItems[] = $item;
        }
    }
    $result['bn'] = json_encode($bannerItems);
    $result['fp'] = json_encode($fpItems);
    $result['ur'] = json_encode($udpItems);
    $uPacked = '';
    foreach ($respondedUdp as $rp) $uPacked .= pack('n', $rp);
    $result['u'] = class_exists('NoOneBytes') ? new NoOneBytes($uPacked) : $uPacked;
    return $result;
};
