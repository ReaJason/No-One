<?php
function recon_arg_str($args, $key, $def) {
    if (!is_array($args) || !array_key_exists($key, $args)) return $def;
    $v = $args[$key];
    if (is_object($v) && isset($v->data)) $v = $v->data;
    $s = is_string($v) ? $v : strval($v);
    return $s === '' ? $def : $s;
}
function recon_arg_int($args, $key, $def) {
    $s = trim(recon_arg_str($args, $key, ''));
    if ($s === '') return $def;
    if (!preg_match('/^-?\d+$/', $s)) return $def;
    return intval($s, 10);
}
function recon_arg_bool($args, $key, $def) {
    $s = strtolower(trim(recon_arg_str($args, $key, '')));
    if ($s === '') return $def;
    if ($s === '1' || $s === 'true' || $s === 'yes' || $s === 'on') return true;
    if ($s === '0' || $s === 'false' || $s === 'no' || $s === 'off') return false;
    return $def;
}
function recon_clamp_int($v, $lo, $hi) {
    if ($v < $lo) return $lo;
    if ($v > $hi) return $hi;
    return $v;
}
function recon_utf8_safe($s) {
    if ($s === '' || recon_valid_utf8($s)) return $s;
    if (function_exists('iconv')) {
        $c = @iconv('GBK', 'UTF-8//IGNORE', $s);
        if ($c !== false && $c !== '' && recon_valid_utf8($c)) return $c;
        $c = @iconv('ISO-8859-1', 'UTF-8//IGNORE', $s);
        if ($c !== false && $c !== '' && recon_valid_utf8($c)) return $c;
    }
    return preg_replace('/[\x80-\xFF]/', '', $s);
}
function recon_truncate_chars($s, $max) {
    if ($s === '') return $s;
    if (function_exists('mb_substr') && function_exists('mb_strlen')) {
        if (mb_strlen($s, 'UTF-8') > $max) return mb_substr($s, 0, $max, 'UTF-8');
        return $s;
    }
    if (strlen($s) <= $max) return $s;
    $cut = substr($s, 0, $max);
    while ($cut !== '' && !recon_valid_utf8($cut)) $cut = substr($cut, 0, -1);
    return $cut;
}
function recon_hex($s) { return bin2hex($s); }
function recon_strip_hex_whitespace($s) {
    $cleaned = preg_replace('/[ \t\r\n\f\v]+/', '', $s);
    return $cleaned === null ? '' : $cleaned;
}
function recon_now_ms() { return intval(floor(microtime(true) * 1000)); }
function recon_valid_utf8($s) { return preg_match('//u', $s) === 1; }
function recon_text($s) { return $s === '' ? '' : (recon_valid_utf8($s) ? $s : ''); }
function recon_u16($buf, $off) { $u = unpack('n', substr($buf, $off, 2)); return $u[1]; }
function recon_u32be($buf, $off) { $u = unpack('N', substr($buf, $off, 4)); return $u[1]; }
function recon_le16($buf, $off) { $u = unpack('v', substr($buf, $off, 2)); return $u[1]; }
function recon_le32($buf, $off) { $u = unpack('V', substr($buf, $off, 4)); if ($u[1] < 0) return $u[1] + 4294967296.0; return $u[1]; }
function recon_netbios_frame($payload) {
    $len = strlen($payload);
    return chr(0) . chr(($len >> 16) & 0xff) . chr(($len >> 8) & 0xff) . chr($len & 0xff) . $payload;
}
function recon_server_default() {
    $candidates = array('/etc/resolv.conf', '/etc/resolver/resolv.conf');
    foreach ($candidates as $f) {
        if (@is_readable($f)) {
            $lines = @file($f);
            if (is_array($lines)) {
                foreach ($lines as $line) {
                    if (preg_match('/^\s*nameserver\s+([^\s#;]+)/', $line, $m)) {
                        $s = trim($m[1]);
                        if (strpos($s, '%') !== false) $s = substr($s, 0, strpos($s, '%'));
                        if ($s !== '') return $s;
                    }
                }
            }
        }
    }
    return '8.8.8.8';
}
function recon_stream_target($host, $port) {
    if (strpos($host, ':') !== false && substr($host, 0, 1) !== '[') return '[' . $host . ']:' . $port;
    return $host . ':' . $port;
}
function recon_connect_tcp($host, $port, $timeout_ms) {
    if (!function_exists('stream_socket_client')) return array(false, 'net_disabled', 'stream_socket_client is disabled');
    $ctx = stream_context_create(array('socket' => array('tcp_nodelay' => true)));
    $errno = 0; $errstr = '';
    $fp = @stream_socket_client('tcp://' . recon_stream_target($host, $port), $errno, $errstr, max(0.1, $timeout_ms / 1000.0), STREAM_CLIENT_CONNECT, $ctx);
    if ($fp === false) {
        $code = ($errno === 111 || $errno === 61 || $errno === 10061 || stripos($errstr, 'refused') !== false) ? 'refused' : 'error';
        return array(false, $code, $errstr !== '' ? $errstr : ('connect failed code ' . $errno));
    }
    stream_set_blocking($fp, false);
    return array($fp, '', '');
}
function recon_wait_readable($fp, $deadline_ms) {
    $rem = $deadline_ms - recon_now_ms();
    if ($rem <= 0) return false;
    $r = array($fp); $w = null; $e = null;
    $sec = intval($rem / 1000);
    $usec = ($rem % 1000) * 1000;
    $n = @stream_select($r, $w, $e, $sec, $usec);
    return $n > 0;
}
function recon_read_exact($fp, $n, $deadline_ms, &$buf) {
    $buf = '';
    while (strlen($buf) < $n) {
        if (recon_now_ms() >= $deadline_ms) return 'timeout';
        if (!recon_wait_readable($fp, $deadline_ms)) {
            if (feof($fp)) return 'closed';
            continue;
        }
        $chunk = @fread($fp, $n - strlen($buf));
        if ($chunk === false) return 'error';
        if ($chunk === '') {
            if (feof($fp)) return 'closed';
            continue;
        }
        $buf .= $chunk;
    }
    return '';
}
function recon_read_netbios_frame($fp, $deadline_ms, &$frame, &$err_code, &$err_msg) {
    while (true) {
        if (recon_now_ms() >= $deadline_ms) { $err_code = 'timeout'; $err_msg = 'read timeout'; return false; }
        $hdr = '';
        $st = recon_read_exact($fp, 4, $deadline_ms, $hdr);
        if ($st !== '') {
            $err_code = $st === 'closed' ? 'closed' : $st;
            $err_msg = $st === 'timeout' ? 'read timeout' : 'connection closed or read failed';
            return false;
        }
        $type = ord($hdr[0]);
        $len = (ord($hdr[1]) << 16) | (ord($hdr[2]) << 8) | ord($hdr[3]);
        if ($len > 16777216) { $err_code = 'error'; $err_msg = 'invalid SMB frame length'; return false; }
        $body = '';
        $st = recon_read_exact($fp, $len, $deadline_ms, $body);
        if ($st !== '') { $err_code = $st === 'closed' ? 'closed' : $st; $err_msg = 'read timeout or connection closed'; return false; }
        if ($type === 0x85) continue;
        if ($type !== 0) { $err_code = 'error'; $err_msg = 'unexpected NetBIOS session type'; return false; }
        if (recon_now_ms() >= $deadline_ms) { $err_code = 'timeout'; $err_msg = 'read timeout'; return false; }
        $frame = $hdr . $body;
        return true;
    }
}
function recon_udp_socket_err($fp, $check_so_error = false) {
    $sockErr = 0; $sockMsg = '';
    if (is_resource($fp) && function_exists('socket_import_stream')) {
        $rawSock = @socket_import_stream($fp);
        if ($rawSock !== false) {
            if ($check_so_error && function_exists('socket_get_option') && defined('SOL_SOCKET') && defined('SO_ERROR')) {
                $opt = @socket_get_option($rawSock, SOL_SOCKET, SO_ERROR);
                if (is_int($opt) && $opt > 0) $sockErr = $opt;
            }
            if ($sockErr === 0 && function_exists('socket_last_error')) {
                $se = @socket_last_error($rawSock);
                if (is_int($se) && $se > 0) $sockErr = $se;
            }
            if ($sockErr > 0 && function_exists('socket_strerror')) {
                $sockMsg = trim((string) @socket_strerror($sockErr));
            }
        }
    }
    return array($sockErr, $sockMsg);
}
function recon_udp_classify_error($phase, $errno, $errstr, $lastMsg, $sockErr, $sockMsg, $fallback) {
    $effErrno = ($errno > 0) ? $errno : $sockErr;
    $details = array();
    foreach (array($errstr, $sockMsg, $lastMsg) as $part) {
        $p = trim((string) $part);
        if ($p !== '' && !in_array($p, $details, true)) $details[] = $p;
    }
    $combined = count($details) > 0 ? implode('; ', $details) : $fallback;
    $lower = strtolower($combined);
    $code = 'udp_error';
    if (in_array($effErrno, array(111, 61, 10061, 104, 54, 10054), true)
        || strpos($lower, 'connection refused') !== false
        || strpos($lower, 'connection reset') !== false
        || strpos($lower, 'port unreachable') !== false) {
        $code = 'port_unreachable';
    } elseif (in_array($effErrno, array(13, 1, 10013), true)
        || strpos($lower, 'permission denied') !== false
        || strpos($lower, 'operation not permitted') !== false) {
        $code = 'net_disabled';
    } elseif (strpos($lower, 'getaddrinfo') !== false
        || strpos($lower, 'php_network_getaddresses') !== false
        || strpos($lower, 'name or service not known') !== false
        || strpos($lower, 'nodename nor servname') !== false
        || strpos($lower, 'no such host') !== false
        || strpos($lower, 'temporary failure in name resolution') !== false) {
        $code = 'resolve_failed';
    }
    $prefix = 'UDP ' . $phase . ' failed';
    if ($effErrno > 0) $prefix .= ' (errno=' . $effErrno . ')';
    $msg = $combined !== '' ? ($prefix . ': ' . $combined) : $prefix;
    return array($code, $msg);
}
function recon_udp_exchange($host, $port, $payload, $timeout_ms, $expect_response = true) {
    $out = array('status' => 'error', 'data' => '', 'source' => '', 'error_code' => '', 'error_message' => '');
    if (!function_exists('stream_socket_client') || !function_exists('stream_socket_recvfrom')) {
        $out['error_code'] = 'net_disabled'; $out['error_message'] = 'UDP socket functions are disabled'; return $out;
    }
    $errno = 0; $errstr = '';
    if (function_exists('error_clear_last')) @error_clear_last();
    $fp = @stream_socket_client('udp://' . recon_stream_target($host, $port), $errno, $errstr, max(0.1, $timeout_ms / 1000.0));
    if ($fp === false) {
        $last = error_get_last();
        $lastMsg = (is_array($last) && isset($last['message'])) ? (string) $last['message'] : '';
        $cls = recon_udp_classify_error('connect', $errno, $errstr, $lastMsg, 0, '', 'UDP socket creation failed');
        $out['error_code'] = $cls[0];
        $out['error_message'] = $cls[1];
        return $out;
    }
    stream_set_blocking($fp, false);
    if (function_exists('error_clear_last')) @error_clear_last();
    $w = function_exists('stream_socket_sendto') ? @stream_socket_sendto($fp, $payload) : @fwrite($fp, $payload);
    if ($w === false) {
        $last = error_get_last();
        $lastMsg = (is_array($last) && isset($last['message'])) ? (string) $last['message'] : '';
        $se = recon_udp_socket_err($fp, true);
        @fclose($fp);
        $cls = recon_udp_classify_error('send', 0, '', $lastMsg, $se[0], $se[1], 'UDP send failed');
        $out['error_code'] = $cls[0]; $out['error_message'] = $cls[1]; return $out;
    }
    if (!$expect_response) {
        @fclose($fp);
        $out['status'] = 'sent';
        return $out;
    }
    $deadline = recon_now_ms() + $timeout_ms;
    $data = '';
    $peer = '';
    while (true) {
        $rem = $deadline - recon_now_ms();
        if ($rem <= 0) break;
        $r = array($fp); $warr = null; $e = null;
        if (function_exists('error_clear_last')) @error_clear_last();
        $n = @stream_select($r, $warr, $e, intval($rem / 1000), ($rem % 1000) * 1000);
        if ($n === false) {
            $last = error_get_last();
            $lastMsg = (is_array($last) && isset($last['message'])) ? (string) $last['message'] : '';
            $se = recon_udp_socket_err($fp, true);
            @fclose($fp);
            $cls = recon_udp_classify_error('select', 0, '', $lastMsg, $se[0], $se[1], 'UDP select failed');
            $out['error_code'] = $cls[0]; $out['error_message'] = $cls[1]; return $out;
        }
        if ($n === 0) break;
        $soBefore = recon_udp_socket_err($fp, true);
        if ($soBefore[0] > 0) {
            @fclose($fp);
            $cls = recon_udp_classify_error('receive', 0, '', '', $soBefore[0], $soBefore[1], 'UDP receive failed');
            $out['error_code'] = $cls[0]; $out['error_message'] = $cls[1]; return $out;
        }
        if (function_exists('error_clear_last')) @error_clear_last();
        $chunk = @stream_socket_recvfrom($fp, 65536, 0, $peer);
        if ($chunk === false) {
            $last = error_get_last();
            $lastMsg = (is_array($last) && isset($last['message'])) ? (string) $last['message'] : '';
            $se = recon_udp_socket_err($fp, false);
            $meta = @stream_get_meta_data($fp);
            @fclose($fp);
            if ($lastMsg !== '' || $se[0] > 0) {
                $cls = recon_udp_classify_error('receive', 0, '', $lastMsg, $se[0], $se[1], 'UDP receive failed');
                $out['error_code'] = $cls[0]; $out['error_message'] = $cls[1]; return $out;
            }
            if (is_array($meta) && !empty($meta['timed_out'])) {
                $out['status'] = 'no_response';
                $out['error_code'] = 'timeout';
                $out['error_message'] = 'no UDP response received before timeout';
                return $out;
            }
            $out['error_code'] = 'udp_error';
            $out['error_message'] = 'UDP receive failed';
            return $out;
        }
        $data = $chunk;
        break;
    }
    @fclose($fp);
    if ($data === '' && ($peer === '' || $peer === null)) {
        $out['status'] = 'no_response';
        $out['error_code'] = 'timeout';
        $out['error_message'] = 'no UDP response received before timeout';
        return $out;
    }
    $out['status'] = 'responded';
    $out['data'] = $data;
    $out['source'] = is_string($peer) ? $peer : '';
    return $out;
}

$GLOBALS['recon_qt'] = array('A' => 1, 'NS' => 2, 'CNAME' => 5, 'SOA' => 6, 'PTR' => 12, 'MX' => 15, 'TXT' => 16, 'AAAA' => 28, 'SRV' => 33, 'ANY' => 255, 'CAA' => 257);
$GLOBALS['recon_qt_names'] = array(1 => 'A', 2 => 'NS', 5 => 'CNAME', 6 => 'SOA', 12 => 'PTR', 15 => 'MX', 16 => 'TXT', 28 => 'AAAA', 33 => 'SRV', 255 => 'ANY', 257 => 'CAA');
$GLOBALS['recon_rcode'] = array(0 => 'NOERROR', 1 => 'FORMERR', 2 => 'SERVFAIL', 3 => 'NXDOMAIN', 4 => 'NOTIMP', 5 => 'REFUSED');
$GLOBALS['recon_udp_services'] = array(53 => 'domain', 67 => 'dhcp', 68 => 'dhcp', 69 => 'tftp', 111 => 'rpcbind', 123 => 'ntp', 137 => 'netbios-ns', 138 => 'netbios-dgm', 161 => 'snmp', 162 => 'snmptrap', 500 => 'isakmp', 514 => 'syslog', 1900 => 'ssdp', 5353 => 'mdns', 5355 => 'llmnr', 11211 => 'memcache', 27017 => 'mongodb');

function recon_dns_encode_name($name) {
    $name = rtrim($name, '.');
    $parts = $name === '' ? array() : explode('.', $name);
    $out = '';
    foreach ($parts as $part) {
        $len = strlen($part);
        if ($len === 0) continue;
        $out .= chr($len) . $part;
    }
    return $out . "\x00";
}
function recon_dns_build_query($id, $name, $qtype) {
    $h = pack('nnnnnn', $id, 0x0100, 1, 0, 0, 0);
    return $h . recon_dns_encode_name($name) . pack('nn', $qtype, 1);
}
function recon_dns_read_name($buf, $offset) {
    $labels = array();
    $len = strlen($buf);
    $pos = $offset;
    $next = -1;
    $jumps = 0;
    while ($pos < $len) {
        $l = ord($buf[$pos]);
        if ($l === 0) {
            $pos++;
            if ($next < 0) $next = $pos;
            break;
        }
        if (($l & 0xc0) === 0xc0) {
            if ($pos + 1 >= $len) throw new Exception('truncated DNS compression pointer');
            if ($next < 0) $next = $pos + 2;
            $pos = (($l & 0x3f) << 8) | ord($buf[$pos + 1]);
            $jumps++;
            if ($jumps > 128) throw new Exception('DNS compression pointer loop');
            continue;
        }
        if ($l > 63 || $pos + 1 + $l > $len) throw new Exception('invalid DNS label');
        $labels[] = substr($buf, $pos + 1, $l);
        $pos += 1 + $l;
    }
    if ($next < 0) $next = $pos;
    return array(count($labels) ? implode('.', $labels) : '.', $next);
}
function recon_dns_parse($buf, $id) {
    if (strlen($buf) < 12) throw new Exception('DNS response shorter than 12 bytes');
    $rid = recon_u16($buf, 0);
    $flags = recon_u16($buf, 2);
    if ($rid !== $id) throw new Exception('DNS transaction id mismatch');
    $qd = recon_u16($buf, 4); $an = recon_u16($buf, 6); $ns = recon_u16($buf, 8); $ar = recon_u16($buf, 10);
    $rcode = $flags & 0x0f;
    $truncated = ($flags & 0x0200) !== 0;
    $out = array('rcode' => $rcode, 'truncated' => $truncated, 'answers' => array(), 'authorities' => array(), 'additionals' => array());
    $off = 12;
    for ($i = 0; $i < $qd; $i++) {
        $r = recon_dns_read_name($buf, $off);
        $off = $r[1] + 4;
        if ($off > strlen($buf)) throw new Exception('truncated DNS question');
    }
    $total = $an + $ns + $ar;
    $types = $GLOBALS['recon_qt_names'];
    for ($i = 0; $i < $total; $i++) {
        $rn = recon_dns_read_name($buf, $off);
        $name = $rn[0]; $off = $rn[1];
        if ($off + 10 > strlen($buf)) throw new Exception('truncated DNS record header');
        $type = recon_u16($buf, $off);
        $rclass = recon_u16($buf, $off + 2);
        $ttl = recon_u32be($buf, $off + 4);
        $rdlen = recon_u16($buf, $off + 8);
        $off += 10;
        if ($off + $rdlen > strlen($buf)) throw new Exception('truncated DNS rdata');
        $rdata = substr($buf, $off, $rdlen);
        $data = '';
        $rawHex = '';
        try {
            if ($type === 1) {
                if ($rdlen === 4) $data = long2ip(recon_u32be($rdata, 0));
                else $rawHex = bin2hex($rdata);
            } elseif ($type === 28) {
                if ($rdlen === 16) $data = inet_ntop($rdata);
                else $rawHex = bin2hex($rdata);
            } elseif ($type === 2 || $type === 5 || $type === 12) {
                $nm = recon_dns_read_name($buf, $off); $data = $nm[0];
            } elseif ($type === 15) {
                if ($rdlen >= 3) { $nm = recon_dns_read_name($buf, $off + 2); $data = recon_u16($rdata, 0) . ' ' . $nm[0]; }
            } elseif ($type === 16) {
                $p = 0; $chunks = array();
                while ($p < strlen($rdata)) {
                    $l = ord($rdata[$p]); $p++;
                    if ($p + $l > strlen($rdata)) break;
                    $chunks[] = substr($rdata, $p, $l); $p += $l;
                }
                $data = implode('', $chunks);
            } elseif ($type === 6) {
                $mn = recon_dns_read_name($buf, $off);
                $rn2 = recon_dns_read_name($buf, $mn[1]);
                $p = $rn2[1];
                if ($p + 20 <= strlen($buf)) {
                    $nums = array();
                    for ($k = 0; $k < 5; $k++) { $nums[] = recon_u32be($buf, $p); $p += 4; }
                    $data = $mn[0] . ' ' . $rn2[0] . ' ' . implode(' ', $nums);
                }
            } elseif ($type === 33) {
                if ($rdlen >= 7) {
                    $tg = recon_dns_read_name($buf, $off + 6);
                    $data = recon_u16($rdata, 0) . ' ' . recon_u16($rdata, 2) . ' ' . recon_u16($rdata, 4) . ' ' . $tg[0];
                }
            } elseif ($type === 257) {
                if ($rdlen >= 2) {
                    $flagsB = ord($rdata[0]); $tagLen = ord($rdata[1]);
                    if (2 + $tagLen <= $rdlen) {
                        $tag = substr($rdata, 2, $tagLen);
                        $val = substr($rdata, 2 + $tagLen);
                        $data = strval($flagsB) . ' ' . $tag . ' "' . $val . '"';
                    }
                }
            }
        } catch (Exception $e) { $data = ''; }
        if ($data === '' && $rawHex === '') $rawHex = bin2hex($rdata);
        $rec = array('name' => $name, 'type' => isset($types[$type]) ? $types[$type] : ('TYPE' . $type), 'class' => 'IN', 'ttl' => $ttl, 'data' => $data);
        if ($rawHex !== '') $rec['raw_hex'] = $rawHex;
        if ($i < $an) $out['answers'][] = $rec;
        elseif ($i < $an + $ns) $out['authorities'][] = $rec;
        else $out['additionals'][] = $rec;
        $off += $rdlen;
    }
    return $out;
}
function recon_dns_tcp_query($server, $port, $query, $timeout_ms) {
    $res = recon_connect_tcp($server, $port, $timeout_ms);
    if (!$res[0]) throw new Exception($res[2]);
    $fp = $res[0];
    $deadline = recon_now_ms() + $timeout_ms;
    $frame = pack('n', strlen($query)) . $query;
    $written = 0;
    while ($written < strlen($frame)) {
        if (recon_now_ms() >= $deadline) { @fclose($fp); throw new Exception('DNS TCP query timed out'); }
        $n = @fwrite($fp, substr($frame, $written));
        if (!$n) { @fclose($fp); throw new Exception('DNS TCP write failed'); }
        $written += $n;
    }
    $h = ''; $st = recon_read_exact($fp, 2, $deadline, $h);
    if ($st !== '') { @fclose($fp); throw new Exception('DNS TCP response header read ' . $st); }
    $len = recon_u16($h, 0);
    $body = ''; $st = recon_read_exact($fp, $len, $deadline, $body);
    @fclose($fp);
    if ($st !== '') throw new Exception('DNS TCP response body read ' . $st);
    return $body;
}
function recon_system_resolve($name) {
    $addresses = array();
    $seen = array();
    if (function_exists('socket_addrinfo_lookup')) {
        $infos = @socket_addrinfo_lookup($name, null, array());
        if (is_array($infos)) {
            foreach ($infos as $info) {
                $ex = @socket_addrinfo_explain($info);
                if (!is_array($ex) || !isset($ex['ai_addr']) || !is_array($ex['ai_addr'])) continue;
                $addr = '';
                if (isset($ex['ai_addr']['sin_addr']) && is_string($ex['ai_addr']['sin_addr'])) $addr = $ex['ai_addr']['sin_addr'];
                elseif (isset($ex['ai_addr']['sin6_addr']) && is_string($ex['ai_addr']['sin6_addr'])) $addr = $ex['ai_addr']['sin6_addr'];
                if ($addr === '' || isset($seen[$addr]) || count($addresses) >= 64) continue;
                $seen[$addr] = true;
                $addresses[] = $addr;
            }
        }
    }
    if (!count($addresses)) {
        $v4 = @gethostbynamel($name);
        if (is_array($v4)) {
            foreach ($v4 as $addr) {
                $addr = is_string($addr) ? trim($addr) : '';
                if ($addr === '' || isset($seen[$addr]) || count($addresses) >= 64) continue;
                $seen[$addr] = true;
                $addresses[] = $addr;
            }
        }
    }
    if (!count($addresses) && function_exists('dns_get_record')) {
        $v6 = @dns_get_record($name, DNS_AAAA);
        if (is_array($v6)) {
            foreach ($v6 as $rec) {
                $addr = (is_array($rec) && isset($rec['ipv6']) && is_string($rec['ipv6'])) ? trim($rec['ipv6']) : '';
                if ($addr === '' || isset($seen[$addr]) || count($addresses) >= 64) continue;
                $seen[$addr] = true;
                $addresses[] = $addr;
            }
        }
    }
    if (!count($addresses)) return array(array(), 'resolver returned no addresses for ' . substr($name, 0, 200));
    return array($addresses, '');
}
function recon_dns_system_core($name, $record_type, $timeout_ms) {
    $t0 = recon_now_ms();
    $rt = strtoupper($record_type);
    $qname = rtrim($name, '.');
    $result = array('action' => 'dns_query', 'query' => $qname, 'record_type' => $rt, 'resolver_mode' => 'system',
        'method' => 'system_resolver', 'server' => '', 'server_port' => 0, 'status' => 'error', 'rcode' => 0,
        'rcode_name' => '', 'answers' => array(), 'addresses' => array(), 'address_count' => 0,
        'authorities' => array(), 'additionals' => array(), 'truncated' => false, 'duration_ms' => 0);
    $resolved = recon_system_resolve($qname);
    $addresses = $resolved[0];
    $err = $resolved[1];
    if (!count($addresses)) {
        $result['error_code'] = 'resolve_failed';
        $result['error_message'] = $err;
        $result['duration_ms'] = recon_now_ms() - $t0;
        return $result;
    }
    $answers = array();
    foreach ($addresses as $addr) {
        $answers[] = array('name' => $qname, 'type' => (strpos($addr, ':') !== false ? 'AAAA' : 'A'), 'class' => 'IN', 'ttl' => 0, 'data' => $addr);
    }
    $result['status'] = 'ok';
    $result['rcode'] = 0;
    $result['rcode_name'] = 'NOERROR';
    $result['addresses'] = $addresses;
    $result['address_count'] = count($addresses);
    $result['answers'] = $answers;
    $result['duration_ms'] = recon_now_ms() - $t0;
    return $result;
}
function recon_dns_query_core($name, $record_type, $server_raw, $port, $timeout_ms, $resolver_mode = 'dns') {
    if ($resolver_mode === 'system') return recon_dns_system_core($name, $record_type, $timeout_ms);

    $t0 = recon_now_ms();
    $server = $server_raw !== '' ? $server_raw : recon_server_default();
    $rt = strtoupper($record_type);
    $qt = $GLOBALS['recon_qt'];
    $qtype = isset($qt[$rt]) ? $qt[$rt] : 1;
    $qname = rtrim($name, '.');
    $result = array('action' => 'dns_query', 'query' => $qname, 'record_type' => $rt, 'resolver_mode' => 'dns',
        'method' => 'dns_udp', 'server' => $server, 'server_port' => $port,
        'status' => 'error', 'rcode' => 0, 'rcode_name' => '', 'answers' => array(), 'authorities' => array(), 'additionals' => array(),
        'truncated' => false, 'duration_ms' => 0);
    $id = mt_rand(0, 65535);
    $query = recon_dns_build_query($id, $qname, $qtype);
    $resp = '';
    $gotResp = false;
    try {
        $u = recon_udp_exchange($server, $port, $query, $timeout_ms);
        if ($u['status'] === 'no_response') {
            $result['status'] = 'timeout'; $result['error_code'] = 'dns_timeout'; $result['error_message'] = 'DNS query timed out';
        } elseif ($u['status'] !== 'responded') {
            $result['status'] = 'error'; $result['error_code'] = ($u['error_code'] === 'net_disabled') ? 'net_disabled' : 'dns_error'; $result['error_message'] = $u['error_message'];
        } else {
            $resp = $u['data']; $gotResp = true;
            $trunc = strlen($resp) >= 4 && (recon_u16($resp, 2) & 0x0200) !== 0;
            if ($trunc) {
                $remaining = max(100, $timeout_ms - (recon_now_ms() - $t0));
                $resp = recon_dns_tcp_query($server, $port, $query, $remaining);
            }
        }
    } catch (Exception $e) {
        $result['status'] = 'error'; $result['error_code'] = 'dns_error'; $result['error_message'] = $e->getMessage();
    }
    if ($gotResp) {
        $result['raw_response_hex'] = bin2hex($resp);
        try {
            $p = recon_dns_parse($resp, $id);
            $result['rcode'] = $p['rcode'];
            $rc = $GLOBALS['recon_rcode'];
            $result['rcode_name'] = isset($rc[$p['rcode']]) ? $rc[$p['rcode']] : ('RCODE' . $p['rcode']);
            $result['answers'] = $p['answers']; $result['authorities'] = $p['authorities']; $result['additionals'] = $p['additionals'];
            $result['truncated'] = $p['truncated'];
            if ($p['rcode'] === 0) $result['status'] = 'ok';
            elseif ($p['rcode'] === 3) $result['status'] = 'nxdomain';
            elseif ($p['rcode'] === 2) $result['status'] = 'servfail';
            elseif ($p['rcode'] === 5) $result['status'] = 'refused';
            else $result['status'] = 'error';
        } catch (Exception $e) {
            $result['status'] = 'error'; $result['error_code'] = 'dns_error'; $result['error_message'] = $e->getMessage();
        }
    }
    $result['duration_ms'] = recon_now_ms() - $t0;
    return $result;
}
function recon_handle_dns_query($args) {
    $name = trim(recon_arg_str($args, 'n', ''));
    $rt = strtoupper(trim(recon_arg_str($args, 'rt', 'A')));
    $mode = strtolower(trim(recon_arg_str($args, 'rm', 'dns')));
    $server = trim(recon_arg_str($args, 's', ''));
    $sp_raw = trim(recon_arg_str($args, 'sp', ''));
    $timeout = max(100, recon_arg_int($args, 't', 3000));
    if ($name === '') return array('ok' => false, 'error_code' => 'invalid_name', 'error_message' => 'DNS name is required');
    if ($mode !== 'dns' && $mode !== 'system') return array('ok' => false, 'error_code' => 'invalid_resolver_mode', 'error_message' => 'resolver_mode must be dns or system');
    if ($mode === 'system') {
        $port = $sp_raw === '' ? 0 : recon_arg_int($args, 'sp', -1);
        if ($server !== '' || $port !== 0) return array('ok' => false, 'error_code' => 'invalid_resolver_mode', 'error_message' => 'server and server_port cannot be set when resolver_mode is system');
        $result = recon_dns_query_core($name, $rt, '', 0, $timeout, 'system');
    } else {
        $port = $sp_raw === '' ? 53 : recon_arg_int($args, 'sp', 53);
        $result = recon_dns_query_core($name, $rt, $server, $port, $timeout, 'dns');
    }
    if (isset($result['error_code']) && $result['error_code'] === 'net_disabled') return array('ok' => false, 'error_code' => 'net_disabled', 'error_message' => $result['error_message']);
    return array('ok' => true, 'result' => $result);
}
function recon_handle_dns_bulk($args) {
    $t0 = recon_now_ms();
    $raw = recon_arg_str($args, 'ns', '[]');
    $decoded = json_decode($raw, true);
    if (!is_array($decoded)) return array('ok' => false, 'error_code' => 'invalid_names', 'error_message' => 'names must be a JSON array');
    $names = array();
    foreach ($decoded as $x) $names[] = strval($x);
    $rt = strtoupper(trim(recon_arg_str($args, 'rt', 'A')));
    $mode = strtolower(trim(recon_arg_str($args, 'rm', 'dns')));
    if ($mode !== 'dns' && $mode !== 'system') return array('ok' => false, 'error_code' => 'invalid_resolver_mode', 'error_message' => 'resolver_mode must be dns or system');
    $server_raw = trim(recon_arg_str($args, 's', ''));
    $sp_raw = trim(recon_arg_str($args, 'sp', ''));
    if ($mode === 'system') {
        $port = $sp_raw === '' ? 0 : recon_arg_int($args, 'sp', -1);
        if ($server_raw !== '' || $port !== 0) return array('ok' => false, 'error_code' => 'invalid_resolver_mode', 'error_message' => 'server and server_port cannot be set when resolver_mode is system');
        $server = '';
        $port = 0;
    } else {
        $server = $server_raw === '' ? recon_server_default() : $server_raw;
        $port = $sp_raw === '' ? 53 : recon_arg_int($args, 'sp', 53);
    }
    $timeout = max(100, recon_arg_int($args, 't', 3000));
    $results = array();
    $resolved = 0;
    foreach ($names as $name) {
        $q = recon_dns_query_core($name, $rt, $server, $port, $timeout, $mode);
        if (isset($q['error_code']) && $q['error_code'] === 'net_disabled') return array('ok' => false, 'error_code' => 'net_disabled', 'error_message' => $q['error_message']);
        $item = array('name' => $name, 'status' => $q['status'], 'rcode' => $q['rcode'], 'rcode_name' => $q['rcode_name'], 'answers' => $q['answers'], 'duration_ms' => $q['duration_ms']);
        if ($mode === 'system') {
            $item['addresses'] = isset($q['addresses']) ? $q['addresses'] : array();
            $item['address_count'] = isset($q['address_count']) ? $q['address_count'] : 0;
        }
        if (isset($q['error_code'])) $item['error_code'] = $q['error_code'];
        if (isset($q['error_message'])) $item['error_message'] = $q['error_message'];
        if ($q['status'] === 'ok') $resolved++;
        $results[] = $item;
    }
    $total = count($names);
    return array('ok' => true, 'result' => array('action' => 'dns_bulk', 'record_type' => $rt, 'resolver_mode' => $mode,
        'method' => ($mode === 'system' ? 'system_resolver' : 'dns_udp'), 'server' => $server, 'server_port' => $port,
        'total' => $total, 'resolved' => $resolved, 'failed' => $total - $resolved, 'duration_ms' => recon_now_ms() - $t0, 'results' => $results));
}
function recon_handle_udp_probe($args) {
    $host = trim(recon_arg_str($args, 'h', ''));
    $port = recon_arg_int($args, 'p', 0);
    $payload_hex = recon_strip_hex_whitespace(recon_arg_str($args, 'ph', ''));
    $expect_response = recon_arg_bool($args, 'er', true);
    $timeout = max(50, recon_arg_int($args, 't', 1500));
    $max_bytes = max(64, min(65536, recon_arg_int($args, 'm', 4096)));
    if ($host === '') return array('ok' => false, 'error_code' => 'invalid_host', 'error_message' => 'host is required');
    if ($port < 1 || $port > 65535) return array('ok' => false, 'error_code' => 'invalid_port', 'error_message' => 'port is required');
    $payload = '';
    if ($payload_hex !== '') {
        if (!preg_match('/^[0-9a-fA-F]*$/', $payload_hex) || (strlen($payload_hex) % 2) !== 0) return array('ok' => false, 'error_code' => 'invalid_payload', 'error_message' => 'payload hex is invalid');
        $payload = pack('H*', $payload_hex);
    }
    $t0 = recon_now_ms();
    $services = $GLOBALS['recon_udp_services'];
    $u = recon_udp_exchange($host, $port, $payload, $timeout, $expect_response);
    if ($u['status'] === 'error' && $u['error_code'] === 'net_disabled') return array('ok' => false, 'error_code' => 'net_disabled', 'error_message' => $u['error_message']);
    $res = array('action' => 'udp_probe', 'host' => $host, 'port' => $port, 'status' => $u['status'],
        'expect_response' => $expect_response, 'response_received' => false,
        'sent_hex' => bin2hex($payload), 'sent_bytes' => strlen($payload),
        'response_hex' => '', 'response_base64' => '', 'response_text' => '', 'response_bytes' => 0,
        'service' => isset($services[$port]) ? $services[$port] : '', 'duration_ms' => 0);
    if ($u['status'] === 'responded') {
        $data = substr($u['data'], 0, $max_bytes);
        $res['response_received'] = true;
        $res['response_hex'] = bin2hex($data);
        $res['response_base64'] = base64_encode($data);
        $res['response_text'] = recon_text($data);
        $res['response_bytes'] = strlen($data);
        if ($u['source'] !== '') $res['source'] = $u['source'];
    } elseif ($u['status'] === 'sent') {
    } elseif ($u['status'] === 'no_response') {
        $res['error_code'] = 'timeout'; $res['error_message'] = $u['error_message'];
    } else {
        $res['status'] = 'error'; $res['error_code'] = $u['error_code']; $res['error_message'] = $u['error_message'];
    }
    $res['duration_ms'] = recon_now_ms() - $t0;
    return array('ok' => true, 'result' => $res);
}
function recon_write_all($fp, $data, $deadline_ms, &$err_code, &$err_msg) {
    $err_code = ''; $err_msg = '';
    $len = strlen($data); $written = 0;
    while ($written < $len) {
        $rem = $deadline_ms - recon_now_ms();
        if ($rem <= 0) { $err_code = 'write_failed'; $err_msg = 'write timed out'; return false; }
        $r = array(); $w = array($fp); $e = array();
        $n = @stream_select($r, $w, $e, intval($rem / 1000), ($rem % 1000) * 1000);
        if ($n === false) { $err_code = 'write_failed'; $err_msg = 'write select failed'; return false; }
        if ($n === 0) { $err_code = 'write_failed'; $err_msg = 'write timed out'; return false; }
        $chunk = @fwrite($fp, substr($data, $written));
        if ($chunk === false) { $err_code = 'write_failed'; $err_msg = 'write failed'; return false; }
        if ($chunk === 0) {
            if (feof($fp)) { $err_code = 'write_failed'; $err_msg = 'connection closed during write'; return false; }
            continue;
        }
        $written += $chunk;
    }
    return true;
}
function recon_read_until($fp, $max_bytes, $deadline_ms, &$buf, &$truncated, &$err_code, &$err_msg) {
    $buf = ''; $truncated = false; $err_code = ''; $err_msg = '';
    while (strlen($buf) < $max_bytes) {
        $rem = $deadline_ms - recon_now_ms();
        if ($rem <= 0) {
            if ($buf !== '') break;
            $err_code = 'read_timeout'; $err_msg = 'timed out waiting for response';
            return false;
        }
        $r = array($fp); $w = array(); $e = array();
        $n = @stream_select($r, $w, $e, intval($rem / 1000), ($rem % 1000) * 1000);
        if ($n === false) { $err_code = 'read_failed'; $err_msg = 'read select failed'; return false; }
        if ($n === 0) {
            if (feof($fp) || $buf !== '') break;
            $err_code = 'read_timeout'; $err_msg = 'timed out waiting for response';
            return false;
        }
        $chunk = @fread($fp, $max_bytes - strlen($buf));
        if ($chunk === false) { $err_code = 'read_failed'; $err_msg = 'read failed'; return false; }
        if ($chunk === '') {
            if (feof($fp)) break;
            continue;
        }
        $buf .= $chunk;
    }
    if (strlen($buf) >= $max_bytes) $truncated = true;
    return true;
}
function recon_tcp_connect_failure($code, $msg) {
    $lower = strtolower($msg);
    if ($code === 'refused' || strpos($lower, 'connection refused') !== false) return array('refused', 'connection_refused', $msg);
    if (strpos($lower, 'timed out') !== false || strpos($lower, 'timeout') !== false) return array('timeout', 'timeout', $msg);
    if (strpos($lower, 'getaddrinfo') !== false || strpos($lower, 'unknown host') !== false
        || strpos($lower, 'name or service not known') !== false || strpos($lower, 'nodename nor servname') !== false
        || strpos($lower, 'no such host') !== false || strpos($lower, 'php_network_getaddresses') !== false) {
        return array('resolve_failed', 'resolve_failed', $msg);
    }
    if (strpos($lower, 'permission denied') !== false || strpos($lower, 'operation not permitted') !== false) return array('error', 'permission_denied', $msg);
    if (strpos($lower, 'no route') !== false || strpos($lower, 'network is unreachable') !== false || strpos($lower, 'host is unreachable') !== false) {
        return array('error', 'no_route', $msg);
    }
    return array('error', 'connect_failed', $msg);
}
function recon_handle_tcp_probe($args) {
    $host = trim(recon_arg_str($args, 'h', ''));
    $port = recon_arg_int($args, 'p', 0);
    $payload_hex = recon_strip_hex_whitespace(recon_arg_str($args, 'ph', ''));
    $read_response = recon_arg_bool($args, 'rr', true);
    $timeout = recon_clamp_int(recon_arg_int($args, 't', 3000), 100, 15000);
    $max_bytes = recon_clamp_int(recon_arg_int($args, 'm', 8192), 64, 65536);
    if ($host === '') return array('ok' => false, 'error_code' => 'invalid_host', 'error_message' => 'host is required');
    if ($port < 1 || $port > 65535) return array('ok' => false, 'error_code' => 'invalid_port', 'error_message' => 'port is required');
    $payload = '';
    if ($payload_hex !== '') {
        if (!preg_match('/^[0-9a-fA-F]*$/', $payload_hex) || (strlen($payload_hex) % 2) !== 0) {
            return array('ok' => false, 'error_code' => 'invalid_payload', 'error_message' => 'payload hex is invalid');
        }
        $payload = pack('H*', $payload_hex);
    }
    if (strlen($payload) > 1048576) return array('ok' => false, 'error_code' => 'invalid_payload', 'error_message' => 'payload exceeds maximum (1048576 bytes)');
    $t0 = recon_now_ms();
    $res = array('action' => 'tcp_probe', 'host' => $host, 'port' => $port, 'status' => 'error',
        'reachable' => false, 'connected' => false, 'latency_ms' => 0, 'local_address' => '',
        'sent_hex' => bin2hex($payload), 'sent_bytes' => strlen($payload), 'read_response' => $read_response,
        'response_hex' => '', 'response_base64' => '', 'response_text' => '', 'response_bytes' => 0,
        'response_truncated' => false, 'duration_ms' => 0);
    $conn = recon_connect_tcp($host, $port, $timeout);
    if ($conn[0] === false) {
        $failure = recon_tcp_connect_failure($conn[1], $conn[2]);
        $res['status'] = $failure[0];
        $res['error_code'] = $failure[1];
        $res['error_message'] = $failure[2];
        $elapsed = recon_now_ms() - $t0;
        $res['latency_ms'] = $elapsed; $res['duration_ms'] = $elapsed;
        return array('ok' => true, 'result' => $res);
    }
    $fp = $conn[0];
    $res['status'] = 'connected'; $res['reachable'] = true; $res['connected'] = true;
    $res['latency_ms'] = recon_now_ms() - $t0;
    $local = @stream_socket_get_name($fp, false);
    if (is_string($local) && $local !== '') $res['local_address'] = $local;
    $deadline = $t0 + $timeout;
    if (strlen($payload) > 0) {
        $werr = ''; $wmsg = '';
        if (!recon_write_all($fp, $payload, $deadline, $werr, $wmsg)) {
            $res['error_code'] = 'write_failed';
            $res['error_message'] = $wmsg !== '' ? $wmsg : 'write failed';
            @fclose($fp);
            $res['duration_ms'] = recon_now_ms() - $t0;
            return array('ok' => true, 'result' => $res);
        }
    }
    if ($read_response) {
        $buf = ''; $truncated = false; $rerr = ''; $rmsg = '';
        $ok = recon_read_until($fp, $max_bytes, $deadline, $buf, $truncated, $rerr, $rmsg);
        $res['response_hex'] = bin2hex($buf);
        $res['response_base64'] = base64_encode($buf);
        $res['response_text'] = recon_text($buf);
        $res['response_bytes'] = strlen($buf);
        $res['response_truncated'] = $truncated;
        if (!$ok) {
            $res['error_code'] = $rerr;
            if ($rerr === 'read_timeout') $res['error_message'] = 'timed out waiting for response after ' . $timeout . ' ms';
            else $res['error_message'] = $rmsg !== '' ? $rmsg : 'read failed';
        }
    }
    @fclose($fp);
    $res['duration_ms'] = recon_now_ms() - $t0;
    return array('ok' => true, 'result' => $res);
}
function recon_ping_append(&$capture, $chunk, $cap) {
    if ($chunk === false || $chunk === '' || strlen($capture) >= $cap) return;
    $room = $cap - strlen($capture);
    $capture .= strlen($chunk) <= $room ? $chunk : substr($chunk, 0, $room);
}
function recon_ping_succeeded($exit_code, $lower) {
    if (strpos($lower, 'ttl=') !== false || strpos($lower, 'bytes from') !== false) return true;
    if ($exit_code === 0) {
        if (strpos($lower, 'unreachable') !== false) return false;
        if (strpos($lower, '100% packet loss') !== false) return false;
        if (strpos($lower, '100% loss') !== false) return false;
        return true;
    }
    return false;
}
function recon_ping_resolve_failure($lower) {
    $markers = array('unknown host', 'cannot resolve', 'name or service not known', 'nodename nor servname',
        'could not find host', 'no such host', 'temporary failure in name resolution', 'unable to resolve', 'bad address');
    foreach ($markers as $m) if (strpos($lower, $m) !== false) return true;
    return false;
}
function recon_ping_unavailable($spawn_failed, $exit_code, $output) {
    if ($spawn_failed) return true;
    if ($exit_code === 127) return true;
    if (stripos(PHP_OS, 'WIN') === 0 && $exit_code === 9009) return true;
    $lower = strtolower($output);
    if (strpos($lower, 'ttl=') !== false || strpos($lower, 'bytes from') !== false) return false;
    if (strpos($lower, 'not recognized') !== false || strpos($lower, 'command not found') !== false
        || strpos($lower, 'no such file or directory') !== false) return true;
    if (preg_match('/(^|[^a-z])ping(\.exe)?:\s*not found/', $lower)) return true;
    return strpos($lower, 'ping not found') !== false;
}
function recon_host_unresolvable($host) {
    if (filter_var($host, FILTER_VALIDATE_IP) !== false) return false;
    $resolved = recon_system_resolve($host);
    return !count($resolved[0]);
}
function recon_run_ping($host, $timeout_ms) {
    $out = array('spawn_failed' => false, 'timed_out' => false, 'exit_code' => null, 'output' => '');
    if (!function_exists('proc_open')) { $out['spawn_failed'] = true; return $out; }
    $sysname = strtolower(php_uname('s') . ' ' . PHP_OS);
    $seconds = max(1, intval(ceil($timeout_ms / 1000.0)));
    if (stripos(PHP_OS, 'WIN') === 0 || strpos($sysname, 'windows') !== false || strpos($sysname, 'mingw') !== false) {
        $cmd = 'ping -n 1 -w ' . $timeout_ms . ' ' . escapeshellarg($host);
    } elseif (strpos($sysname, 'darwin') !== false || strpos($sysname, 'freebsd') !== false
        || strpos($sysname, 'openbsd') !== false || strpos($sysname, 'netbsd') !== false
        || strpos($sysname, 'bsd') !== false) {
        $cmd = 'ping -c 1 -t ' . $seconds . ' ' . escapeshellarg($host);
    } else {
        $cmd = 'ping -c 1 -W ' . $seconds . ' ' . escapeshellarg($host);
    }
    $descriptors = array(0 => array('pipe', 'r'), 1 => array('pipe', 'w'), 2 => array('pipe', 'w'));
    $pipes = array();
    $proc = @proc_open($cmd, $descriptors, $pipes);
    if (!is_resource($proc)) { $out['spawn_failed'] = true; return $out; }
    @fclose($pipes[0]);
    @stream_set_blocking($pipes[1], false);
    @stream_set_blocking($pipes[2], false);
    $capture = '';
    $deadline = recon_now_ms() + $timeout_ms;
    $exit_code = null;
    $timed_out = false;
    while (true) {
        foreach (array(1, 2) as $idx) {
            if (!isset($pipes[$idx]) || !is_resource($pipes[$idx])) continue;
            $chunk = @fread($pipes[$idx], 8192);
            if ($chunk !== false) recon_ping_append($capture, $chunk, 16384);
        }
        $status = @proc_get_status($proc);
        if (!is_array($status) || empty($status['running'])) {
            if (is_array($status) && isset($status['exitcode']) && $status['exitcode'] >= 0) $exit_code = intval($status['exitcode']);
            break;
        }
        if (recon_now_ms() >= $deadline) {
            $timed_out = true;
            @proc_terminate($proc);
            break;
        }
        usleep(15000);
    }
    $drain_until = recon_now_ms() + ($timed_out ? 300 : 100);
    $idle = 0;
    while (recon_now_ms() < $drain_until && $idle < 3) {
        $got = false;
        foreach (array(1, 2) as $idx) {
            if (!isset($pipes[$idx]) || !is_resource($pipes[$idx])) continue;
            $chunk = @fread($pipes[$idx], 8192);
            if ($chunk !== false && $chunk !== '') { recon_ping_append($capture, $chunk, 16384); $got = true; }
        }
        if ($got) $idle = 0; else { $idle++; usleep(10000); }
    }
    if ($timed_out) {
        $status = @proc_get_status($proc);
        if (is_array($status) && !empty($status['running'])) @proc_terminate($proc, 9);
    }
    foreach ($pipes as $pipe) if (is_resource($pipe)) @fclose($pipe);
    $close_code = @proc_close($proc);
    if (!$timed_out && $exit_code === null && is_int($close_code) && $close_code >= 0) $exit_code = $close_code;
    $out['timed_out'] = $timed_out;
    $out['exit_code'] = $exit_code;
    $out['output'] = $capture;
    return $out;
}
function recon_icmp_tcp_fallback($host, $timeout_ms, $overall_t0) {
    $started = recon_now_ms();
    $remaining = max(1, $timeout_ms - (recon_now_ms() - $overall_t0));
    $res = array('action' => 'icmp_probe', 'host' => $host, 'status' => 'unreachable', 'reachable' => false,
        'method' => 'tcp_echo', 'output' => '', 'output_truncated' => false, 'latency_ms' => 0, 'duration_ms' => 0);
    $conn = recon_connect_tcp($host, 7, $remaining);
    if ($conn[0] !== false) {
        @fclose($conn[0]);
        $res['status'] = 'reachable'; $res['reachable'] = true;
        $res['latency_ms'] = recon_now_ms() - $started;
    } else {
        $res['latency_ms'] = recon_now_ms() - $started;
        $failure = recon_tcp_connect_failure($conn[1], $conn[2]);
        if ($failure[0] === 'refused') {
            $res['status'] = 'reachable';
            $res['reachable'] = true;
            $res['method'] = 'tcp_rst';
            $res['output'] = 'TCP port 7 returned connection refused (TCP RST), confirming host stack is reachable (' . $failure[2] . ')';
        } elseif ($failure[0] === 'resolve_failed') {
            $res['status'] = 'resolve_failed'; $res['error_code'] = 'resolve_failed'; $res['error_message'] = $failure[2];
        } elseif ($failure[0] === 'timeout') {
            $res['status'] = 'timeout'; $res['error_code'] = 'timeout'; $res['error_message'] = $failure[2];
        } else {
            $res['status'] = 'unreachable'; $res['error_code'] = 'unreachable'; $res['error_message'] = $failure[2];
        }
    }
    $res['duration_ms'] = recon_now_ms() - $overall_t0;
    return $res;
}
function recon_handle_icmp_probe($args) {
    $host = trim(recon_arg_str($args, 'h', ''));
    $timeout = recon_clamp_int(recon_arg_int($args, 't', 3000), 100, 15000);
    if ($host === '') return array('ok' => false, 'error_code' => 'invalid_host', 'error_message' => 'host is required');
    $t0 = recon_now_ms();
    $ping = recon_run_ping($host, $timeout);
    if (recon_ping_unavailable($ping['spawn_failed'], $ping['exit_code'], $ping['output'])) {
        return array('ok' => true, 'result' => recon_icmp_tcp_fallback($host, $timeout, $t0));
    }
    $output = recon_utf8_safe(trim($ping['output']));
    $truncated = false;
    if (function_exists('mb_strlen')) {
        if (mb_strlen($output, 'UTF-8') > 2000) { $output = recon_truncate_chars($output, 2000); $truncated = true; }
    } elseif (strlen($output) > 2000) { $output = recon_truncate_chars($output, 2000); $truncated = true; }
    $lower = strtolower($output);
    $latency = recon_now_ms() - $t0;
    $res = array('action' => 'icmp_probe', 'host' => $host, 'status' => 'unreachable', 'reachable' => false,
        'method' => 'system_ping', 'output' => $output, 'output_truncated' => $truncated,
        'latency_ms' => $latency, 'duration_ms' => $latency);
    if (!$ping['timed_out'] && $ping['exit_code'] !== null) $res['exit_code'] = $ping['exit_code'];
    if (!$ping['timed_out'] && recon_ping_succeeded($ping['exit_code'], $lower)) {
        $res['status'] = 'reachable'; $res['reachable'] = true;
        return array('ok' => true, 'result' => $res);
    }
    if ($ping['timed_out']) {
        $res['status'] = 'timeout'; $res['error_code'] = 'timeout';
        $res['error_message'] = 'ping did not complete within ' . $timeout . ' ms';
        return array('ok' => true, 'result' => $res);
    }
    if (recon_ping_resolve_failure($lower) || recon_host_unresolvable($host)) {
        $res['status'] = 'resolve_failed'; $res['error_code'] = 'resolve_failed';
        $res['error_message'] = $output !== '' ? recon_truncate_chars($output, 400) : 'host could not be resolved';
        return array('ok' => true, 'result' => $res);
    }
    $res['status'] = 'unreachable'; $res['error_code'] = 'unreachable';
    $res['error_message'] = $output !== '' ? recon_truncate_chars($output, 400) : ('ping exit code ' . strval($ping['exit_code']));
    return array('ok' => true, 'result' => $res);
}
function recon_format_guid($b) {
    if (strlen($b) < 16) return '';
    $d1 = strtoupper(bin2hex(strrev(substr($b, 0, 4))));
    $d2 = strtoupper(bin2hex(strrev(substr($b, 4, 2))));
    $d3 = strtoupper(bin2hex(strrev(substr($b, 6, 2))));
    $d4 = strtoupper(bin2hex(substr($b, 8, 2)));
    $d5 = strtoupper(bin2hex(substr($b, 10, 6)));
    return $d1 . '-' . $d2 . '-' . $d3 . '-' . $d4 . '-' . $d5;
}
function recon_filetime($b) {
    if (strlen($b) < 8) return '';
    $lo = recon_le32($b, 0);
    $hi = recon_le32($b, 4);
    $v = $hi * 4294967296.0 + $lo;
    $unix = $v / 10000000.0 - 11644473600.0;
    if ($unix < 0) return '';
    return gmdate("Y-m-d\TH:i:s\Z", intval($unix));
}
function recon_smb2_negotiate_request() {
    $header = str_repeat("\x00", 64);
    $header = substr_replace($header, "\xfeSMB", 0, 4);
    $header = substr_replace($header, pack('v', 64), 4, 2);
    $header = substr_replace($header, pack('v', 1), 14, 2);
    $dialects = array(0x0202, 0x0210, 0x0300, 0x0302);
    $body = pack('vvv', 36, count($dialects), 1) . "\x00\x00";
    $body .= str_repeat('G', 16);
    $body .= pack('V', 0);
    foreach ($dialects as $d) $body .= pack('v', $d);
    return recon_netbios_frame($header . $body);
}
function recon_smb1_negotiate_request($mid) {
    $bytes = "\x02NT LM 0.12\x00\x02LANMAN2.1\x00";
    $h = "\xffSMB" . chr(0x72) . str_repeat("\x00", 4) . chr(0x18) . pack('v', 0xc853);
    $h .= str_repeat("\x00", 18);
    $h .= pack('v', $mid);
    return recon_netbios_frame($h . "\x00" . pack('v', strlen($bytes)) . $bytes);
}
function recon_smb1_parse_negotiate($payload) {
    if (strlen($payload) < 33 || substr($payload, 0, 4) !== "\xffSMB") return null;
    if (ord($payload[4]) !== 0x72) return null;
    $status = recon_le32($payload, 5);
    $out = array('status' => $status, 'dialect_index' => -1, 'security_mode' => 0, 'capabilities' => 0, 'server_time' => '');
    if (ord($payload[32]) === 17 && strlen($payload) >= 33 + 34) {
        $p = 33;
        $out['dialect_index'] = recon_le16($payload, $p);
        $out['security_mode'] = recon_le16($payload, $p + 2);
        $out['max_buffer_size'] = recon_le32($payload, $p + 6);
        $out['capabilities'] = recon_le32($payload, $p + 18);
        $out['server_time'] = recon_filetime(substr($payload, $p + 22, 8));
    }
    return $out;
}
function recon_smb2_parse_negotiate($payload) {
    $out = array('status' => recon_le32($payload, 8), 'dialect_id' => 0, 'dialect' => '', 'capabilities' => 0,
        'max_transact' => 0, 'max_read' => 0, 'max_write' => 0, 'server_guid' => '', 'server_time' => '',
        'security_blob' => '', 'signing_enabled' => false, 'signing_required' => false);
    if (strlen($payload) < 128) return $out;
    $body = substr($payload, 64);
    if (recon_le16($body, 0) !== 65) return $out;
    $secMode = recon_le16($body, 2);
    $out['signing_enabled'] = ($secMode & 1) !== 0;
    $out['signing_required'] = ($secMode & 2) !== 0;
    $out['dialect_id'] = recon_le16($body, 4);
    $map = array(0x0202 => 'SMB 2.0.2', 0x0210 => 'SMB 2.1', 0x0300 => 'SMB 3.0', 0x0302 => 'SMB 3.0.2', 0x0311 => 'SMB 3.1.1', 0x02ff => 'SMB 2.???');
    $out['dialect'] = isset($map[$out['dialect_id']]) ? $map[$out['dialect_id']] : sprintf('0x%04x', $out['dialect_id']);
    $out['server_guid'] = recon_format_guid(substr($body, 8, 16));
    $out['capabilities'] = recon_le32($body, 24);
    $out['max_transact'] = recon_le32($body, 28);
    $out['max_read'] = recon_le32($body, 32);
    $out['max_write'] = recon_le32($body, 36);
    $out['server_time'] = recon_filetime(substr($body, 40, 8));
    $secOff = recon_le16($body, 56); $secLen = recon_le16($body, 58);
    if ($secOff >= 64 && $secLen > 0 && $secOff + $secLen <= strlen($payload)) $out['security_blob'] = substr($payload, $secOff, $secLen);
    return $out;
}
function recon_tcp_netbios_exchange($host, $port, $request, $timeout_ms) {
    $res = recon_connect_tcp($host, $port, $timeout_ms);
    if (!$res[0]) return array(false, null, $res[1], $res[2]);
    $fp = $res[0];
    $deadline = recon_now_ms() + $timeout_ms;
    $written = 0;
    while ($written < strlen($request)) {
        if (recon_now_ms() >= $deadline) { @fclose($fp); return array(false, null, 'timeout', 'write timed out'); }
        $n = @fwrite($fp, substr($request, $written));
        if (!$n) { @fclose($fp); return array(false, null, 'error', 'write failed'); }
        $written += $n;
    }
    $frame = ''; $ec = ''; $em = '';
    $ok = recon_read_netbios_frame($fp, $deadline, $frame, $ec, $em);
    @fclose($fp);
    if (!$ok) {
        $code = ($ec === 'timeout') ? 'timeout' : (($ec === 'net_disabled') ? 'net_disabled' : 'error');
        return array(false, null, $code, $em);
    }
    return array(true, $frame, '', '');
}
function recon_handle_smb_probe($args) {
    $t0 = recon_now_ms();
    $host = trim(recon_arg_str($args, 'h', ''));
    $port = recon_arg_int($args, 'p', 445);
    $timeout = max(100, min(15000, recon_arg_int($args, 't', 3000)));
    $result = array('action' => 'smb_probe', 'host' => $host, 'port' => $port, 'status' => 'error',
        'signing_enabled' => false, 'signing_required' => false, 'evidence' => array(), 'duration_ms' => 0);
    $req2 = recon_smb2_negotiate_request();
    $result['request_hex'] = bin2hex($req2);
    $lastErr = null;
    $ex = recon_tcp_netbios_exchange($host, $port, $req2, $timeout);
    if ($ex[0]) {
        $frame = $ex[1];
        $result['response_hex'] = bin2hex($frame);
        $payload = substr($frame, 4);
        if (strlen($payload) >= 64 && substr($payload, 0, 4) === "\xfeSMB") {
            $p = recon_smb2_parse_negotiate($payload);
            $result['smb_status'] = $p['status'];
            $result['smb_status_hex'] = sprintf('0x%08x', $p['status']);
            $result['dialect_id'] = $p['dialect_id'];
            $result['dialect'] = $p['dialect'];
            $result['smb_version'] = $p['dialect_id'] >= 0x0300 ? 'SMB3' : 'SMB2';
            $result['signing_enabled'] = $p['signing_enabled'];
            $result['signing_required'] = $p['signing_required'];
            $result['server_guid'] = $p['server_guid'];
            $result['capabilities'] = $p['capabilities'];
            $result['max_transact_size'] = $p['max_transact'];
            $result['max_read_size'] = $p['max_read'];
            $result['max_write_size'] = $p['max_write'];
            $result['server_time'] = $p['server_time'];
            $result['security_blob_hex'] = bin2hex($p['security_blob']);
            $result['status'] = $p['status'] === 0 ? 'ok' : 'no_smb';
            $result['evidence'][] = 'SMB2 NEGOTIATE status=' . $result['smb_status_hex'];
            if ($p['dialect'] !== '') $result['evidence'][] = 'dialect=' . $p['dialect'];
            $result['evidence'][] = 'signing_enabled=' . ($p['signing_enabled'] ? 'true' : 'false');
            $result['evidence'][] = 'signing_required=' . ($p['signing_required'] ? 'true' : 'false');
            if (strlen($p['security_blob']) > 0) $result['evidence'][] = 'security_blob_bytes=' . strlen($p['security_blob']);
            if ($result['status'] === 'ok') { $result['duration_ms'] = recon_now_ms() - $t0; return array('ok' => true, 'result' => $result); }
        }
    } else {
        $lastErr = array($ex[2], $ex[3]);
        if ($ex[2] === 'net_disabled') return array('ok' => false, 'error_code' => 'net_disabled', 'error_message' => $ex[3]);
    }
    if ($lastErr === null) {
        $req1 = recon_smb1_negotiate_request(1);
        $ex1 = recon_tcp_netbios_exchange($host, $port, $req1, $timeout);
        if ($ex1[0]) {
            $p1 = recon_smb1_parse_negotiate(substr($ex1[1], 4));
            if ($p1 !== null) {
                $result['request_hex'] = bin2hex($req1);
                $result['response_hex'] = bin2hex($ex1[1]);
                $result['status'] = $p1['status'] === 0 ? 'ok' : 'no_smb';
                $result['smb_version'] = 'SMB1';
                $result['dialect'] = 'NT LM 0.12';
                $result['dialect_id'] = 0x0101;
                $result['smb_status'] = $p1['status'];
                $result['smb_status_hex'] = sprintf('0x%08x', $p1['status']);
                $result['signing_enabled'] = ($p1['security_mode'] & 1) !== 0;
                $result['signing_required'] = ($p1['security_mode'] & 2) !== 0;
                $result['capabilities'] = $p1['capabilities'];
                $result['server_time'] = $p1['server_time'];
                $result['evidence'][] = 'SMB1 NEGOTIATE status=' . $result['smb_status_hex'];
                $result['evidence'][] = 'dialect_index=' . $p1['dialect_index'];
                $result['duration_ms'] = recon_now_ms() - $t0;
                return array('ok' => true, 'result' => $result);
            }
            $result['status'] = 'no_smb';
            $result['evidence'][] = 'service responded but did not return an SMB negotiate response';
        } elseif ($ex1[2] === 'net_disabled') {
            return array('ok' => false, 'error_code' => 'net_disabled', 'error_message' => $ex1[3]);
        } else {
            $lastErr = array($ex1[2], $ex1[3]);
        }
    }
    if ($lastErr !== null) {
        if ($lastErr[0] === 'timeout') { $result['status'] = 'timeout'; $result['error_code'] = 'timeout'; }
        elseif ($lastErr[0] === 'refused') { $result['status'] = 'refused'; $result['error_code'] = 'connection_refused'; }
        else { $result['status'] = 'error'; $result['error_code'] = 'socket_error'; }
        $result['error_message'] = $lastErr[1];
    }
    $result['duration_ms'] = recon_now_ms() - $t0;
    return array('ok' => true, 'result' => $result);
}
function recon_build_nbstat_query() {
    $tid = mt_rand(0, 65535);
    $header = pack('nnnnnn', $tid, 0, 1, 0, 0, 0);
    $name16 = str_repeat("\x00", 16);
    $name16[0] = "\x2a";
    $enc = '';
    for ($i = 0; $i < 16; $i++) {
        $b = ord($name16[$i]);
        $enc .= chr(0x41 + (($b >> 4) & 0x0f)) . chr(0x41 + ($b & 0x0f));
    }
    return array($tid, $header . chr(32) . $enc . "\x00" . "\x00\x21\x00\x01");
}
function recon_parse_nbstat($buf, $tid) {
    if (strlen($buf) < 12) throw new Exception('NetBIOS response too short');
    $rtid = recon_u16($buf, 0); $flags = recon_u16($buf, 2);
    $qd = recon_u16($buf, 4); $an = recon_u16($buf, 6);
    if (($flags & 0x8000) === 0) throw new Exception('NetBIOS packet is not a response');
    if ($rtid !== $tid) throw new Exception('NetBIOS transaction id mismatch');
    if ($an < 1) throw new Exception('NetBIOS response contains no answers');
    $off = 12;
    for ($i = 0; $i < $qd; $i++) { $q = recon_dns_read_name($buf, $off); $off = $q[1] + 4; }
    $out = array('tid' => $rtid, 'flags' => $flags, 'names' => array(), 'mac' => '', 'stats' => array());
    $len = strlen($buf);
    for ($i = 0; $i < $an; $i++) {
        $nm = recon_dns_read_name($buf, $off); $off = $nm[1];
        if ($off + 10 > $len) throw new Exception('truncated NetBIOS answer');
        $type = recon_u16($buf, $off); $cls = recon_u16($buf, $off + 2); $ttl = recon_u32be($buf, $off + 4); $rdlen = recon_u16($buf, $off + 8);
        $off += 10;
        if ($off + $rdlen > $len) throw new Exception('truncated NetBIOS rdata');
        if ($type === 0x21 && $cls === 1 && $rdlen >= 1) {
            $p = $off; $count = ord($buf[$p]); $p++;
            for ($n = 0; $n < $count; $n++) {
                if ($p + 18 > $off + $rdlen) break;
                $raw = rtrim(substr($buf, $p, 15), "\x00 ");
                $suffix = ord($buf[$p + 15]);
                $nflags = recon_u16($buf, $p + 16);
                $out['names'][] = array('name' => $raw, 'suffix' => $suffix, 'flags' => $nflags, 'group' => ($nflags & 0x8000) !== 0);
                $p += 18;
            }
            if ($p + 6 <= $off + $rdlen) {
                $mac = substr($buf, $p, 6); $p += 6;
                $out['mac'] = implode(':', str_split(bin2hex($mac), 2));
                while ($p + 4 <= $off + $rdlen) { $out['stats'][] = recon_u32be($buf, $p); $p += 4; }
            }
        }
        $off += $rdlen;
    }
    return $out;
}
function recon_handle_netbios_probe($args) {
    $t0 = recon_now_ms();
    $host = trim(recon_arg_str($args, 'h', ''));
    $port = recon_arg_int($args, 'p', 137);
    $timeout = max(100, min(15000, recon_arg_int($args, 't', 2500)));
    $result = array('action' => 'netbios_probe', 'host' => $host, 'port' => $port, 'status' => 'error', 'name_count' => 0,
        'names' => array(), 'evidence' => array(), 'duration_ms' => 0);
    $q = recon_build_nbstat_query();
    $result['request_hex'] = bin2hex($q[1]);
    $u = recon_udp_exchange($host, $port, $q[1], $timeout);
    if ($u['status'] === 'responded') {
        $result['response_hex'] = bin2hex($u['data']);
        try {
            $p = recon_parse_nbstat($u['data'], $q[0]);
            $result['transaction_id'] = $p['tid'];
            $result['flags'] = $p['flags'];
            $result['names'] = $p['names'];
            $result['name_count'] = count($p['names']);
            $result['mac_address'] = $p['mac'];
            $result['statistics'] = $p['stats'];
            if ($u['source'] !== '') { $parts = explode(':', $u['source']); $result['source_ip'] = trim($parts[0], '[]'); }
            $primary = null; $group = null;
            foreach ($p['names'] as $nm) {
                if ($primary === null && !$nm['group'] && $nm['suffix'] === 0) $primary = $nm;
                if ($group === null && $nm['group'] && $nm['suffix'] === 0) $group = $nm;
            }
            if ($primary === null) { foreach ($p['names'] as $nm) { if (!$nm['group']) { $primary = $nm; break; } } }
            if ($group === null) { foreach ($p['names'] as $nm) { if ($nm['group']) { $group = $nm; break; } } }
            if ($primary !== null) $result['netbios_name'] = $primary['name'];
            if ($group !== null) $result['workgroup'] = $group['name'];
            $result['status'] = 'ok';
            $result['evidence'][] = 'nbstat_names=' . count($p['names']);
            if ($primary !== null) $result['evidence'][] = 'netbios_name=' . $primary['name'];
            if ($group !== null) $result['evidence'][] = 'workgroup=' . $group['name'];
            if ($p['mac'] !== '') $result['evidence'][] = 'mac_address=' . $p['mac'];
        } catch (Exception $e) {
            $result['status'] = 'error'; $result['error_code'] = 'netbios_error'; $result['error_message'] = $e->getMessage();
        }
    } elseif ($u['status'] === 'no_response') {
        $result['status'] = 'timeout'; $result['error_code'] = 'timeout'; $result['error_message'] = 'NetBIOS node status query timed out';
    } elseif ($u['error_code'] === 'net_disabled') {
        return array('ok' => false, 'error_code' => 'net_disabled', 'error_message' => $u['error_message']);
    } else {
        $uCode = isset($u['error_code']) ? $u['error_code'] : '';
        $result['status'] = 'error';
        $result['error_code'] = ($uCode === 'port_unreachable' || $uCode === 'resolve_failed') ? $uCode : 'netbios_error';
        $result['error_message'] = $u['error_message'];
    }
    $result['duration_ms'] = recon_now_ms() - $t0;
    return array('ok' => true, 'result' => $result);
}
function recon_uuid_bytes($uuid) {
    $hex = str_replace('-', '', $uuid);
    $raw = pack('H*', $hex);
    $out = substr($raw, 0, 4);
    $out = $out[3] . $out[2] . $out[1] . $out[0] . $raw[5] . $raw[4] . $raw[7] . $raw[6] . substr($raw, 8, 8);
    return $out;
}
function recon_oxid_bind_request() {
    $oxid = recon_uuid_bytes('e1af8308-5d1f-11c9-91a4-08002b14a0fa');
    $ndr = recon_uuid_bytes('8a885d04-1ceb-11c9-9fe8-08002b104860');
    $body = pack('vvV', 4280, 4280, 0) . "\x01\x00\x00\x00";
    $elem = pack('v', 0) . "\x01\x00" . $oxid . pack('V', 3) . $ndr . pack('V', 2);
    $body .= $elem;
    $total = 16 + strlen($body);
    $pdu = "\x05\x00\x0b\x03\x10\x00\x00\x00" . pack('vvV', $total, 0, 1) . $body;
    return $pdu;
}
function recon_rpc_request($assoc, $call_id) {
    return "\x05\x00\x00\x03\x10\x00\x00\x00" . pack('vvV', 24, 0, $call_id) . pack('Vvv', 0, 0, 5);
}
function recon_parse_bind_ack($pdu) {
    $out = array('ptype' => strlen($pdu) > 2 ? ord($pdu[2]) : 0, 'result' => 0xffff, 'reason' => 0, 'assoc' => 0, 'sec_addr' => '', 'max_xmit' => 0, 'max_recv' => 0);
    if (strlen($pdu) < 16) return $out;
    if ($pdu[2] !== "\x0c") {
        if ($pdu[2] === "\x0d" && strlen($pdu) >= 18) { $out['result'] = 2; $out['reason'] = recon_le16($pdu, 16); }
        return $out;
    }
    if (strlen($pdu) >= 26) {
        $out['max_xmit'] = recon_le16($pdu, 16); $out['max_recv'] = recon_le16($pdu, 18);
        $out['assoc'] = recon_le32($pdu, 20);
        $secLen = recon_le16($pdu, 24);
        if (26 + $secLen <= strlen($pdu)) $out['sec_addr'] = substr($pdu, 26, $secLen);
    }
    $ndr = recon_uuid_bytes('8a885d04-1ceb-11c9-9fe8-08002b104860');
    $idx = strpos($pdu, $ndr, 4);
    if ($idx !== false && $idx >= 4) {
        $out['result'] = recon_le16($pdu, $idx - 4);
        $out['reason'] = recon_le16($pdu, $idx - 2);
    }
    return $out;
}
function recon_handle_oxid_probe($args) {
    $t0 = recon_now_ms();
    $host = trim(recon_arg_str($args, 'h', ''));
    $port = recon_arg_int($args, 'p', 135);
    $timeout = max(100, min(15000, recon_arg_int($args, 't', 3000)));
    $result = array('action' => 'oxid_probe', 'host' => $host, 'port' => $port, 'status' => 'error',
        'interface_uuid' => 'e1af8308-5d1f-11c9-91a4-08002b14a0fa', 'interface_version' => 3,
        'binding_ack_result' => 0, 'server_alive' => false, 'evidence' => array(), 'duration_ms' => 0);
    $bindReq = recon_oxid_bind_request();
    $result['request_hex'] = bin2hex($bindReq);
    $conn = recon_connect_tcp($host, $port, $timeout);
    if (!$conn[0]) {
        if ($conn[1] === 'net_disabled') return array('ok' => false, 'error_code' => 'net_disabled', 'error_message' => $conn[2]);
        $ts = $conn[1];
        $result['status'] = $ts === 'refused' ? 'refused' : 'error';
        $result['error_code'] = $ts === 'refused' ? 'connection_refused' : 'rpc_error';
        $result['error_message'] = $conn[2];
        $result['duration_ms'] = recon_now_ms() - $t0;
        return array('ok' => true, 'result' => $result);
    }
    $fp = $conn[0];
    $deadline = recon_now_ms() + $timeout;
    $written = 0;
    while ($written < strlen($bindReq)) {
        $n = @fwrite($fp, substr($bindReq, $written));
        if (!$n) break;
        $written += $n;
    }
    $hdr = ''; $st = recon_read_exact($fp, 16, $deadline, $hdr);
    if ($st !== '') {
        @fclose($fp);
        $result['status'] = ($st === 'timeout') ? 'timeout' : 'error';
        $result['error_code'] = ($st === 'timeout') ? 'timeout' : 'rpc_error';
        $result['error_message'] = 'DCE/RPC bind response read ' . $st;
        $result['duration_ms'] = recon_now_ms() - $t0;
        return array('ok' => true, 'result' => $result);
    }
    $fragLen = recon_le16($hdr, 8);
    if ($fragLen < 16 || $fragLen > 65535) {
        @fclose($fp);
        $result['status'] = 'error'; $result['error_code'] = 'rpc_error'; $result['error_message'] = 'invalid DCE/RPC fragment length';
        $result['duration_ms'] = recon_now_ms() - $t0;
        return array('ok' => true, 'result' => $result);
    }
    $rest = ''; $st2 = ($fragLen > 16) ? recon_read_exact($fp, $fragLen - 16, $deadline, $rest) : '';
    $bindResp = $hdr . $rest;
    $result['response_hex'] = bin2hex($bindResp);
    if ($st2 !== '') {
        @fclose($fp);
        $result['status'] = ($st2 === 'timeout') ? 'timeout' : 'error';
        $result['error_code'] = ($st2 === 'timeout') ? 'timeout' : 'rpc_error';
        $result['error_message'] = 'DCE/RPC bind body read ' . $st2;
        $result['duration_ms'] = recon_now_ms() - $t0;
        return array('ok' => true, 'result' => $result);
    }
    $ack = recon_parse_bind_ack($bindResp);
    $result['binding_ack_result'] = $ack['result'];
    $result['endpoint'] = $ack['sec_addr'];
    $reasonMap = array(0 => 'acceptance', 1 => 'user_rejection', 2 => 'provider_rejection', 3 => 'negotiate_ack', 4 => 'address_error', 5 => 'protocol_version_mismatch');
    $result['binding_ack_reason'] = isset($reasonMap[$ack['reason']]) ? $reasonMap[$ack['reason']] : ('reason_' . $ack['reason']);
    if ($ack['ptype'] !== 0x0c || $ack['result'] !== 0) {
        @fclose($fp);
        $result['status'] = 'dcom_unavailable'; $result['error_code'] = 'bind_rejected';
        $result['error_message'] = 'DCE/RPC bind rejected: ' . $result['binding_ack_reason'];
        $result['evidence'][] = 'bind_ack_result=' . $ack['result'];
        $result['evidence'][] = 'bind_ack_reason=' . $result['binding_ack_reason'];
        $result['duration_ms'] = recon_now_ms() - $t0;
        return array('ok' => true, 'result' => $result);
    }
    $result['status'] = 'ok';
    if ($result['endpoint'] === '') $result['endpoint'] = 'ncacn_ip_tcp:' . $host . '[' . $port . ']';
    $result['evidence'][] = 'bind_ack=' . $result['binding_ack_reason'];
    $result['evidence'][] = 'endpoint=' . $result['endpoint'];
    $aliveReq = recon_rpc_request($ack['assoc'], 2);
    @fwrite($fp, $aliveReq);
    $ah = ''; $ast = recon_read_exact($fp, 16, $deadline, $ah);
    if ($ast === '') {
        $alen = recon_le16($ah, 8);
        $abody = '';
        $ast2 = ($alen > 16) ? recon_read_exact($fp, $alen - 16, $deadline, $abody) : '';
        if ($ast2 === '') {
            $aliveResp = $ah . $abody;
            $result['evidence'][] = 'server_alive2_request_hex=' . bin2hex($aliveReq);
            $result['evidence'][] = 'server_alive2_response_hex=' . bin2hex($aliveResp);
            $ptype = ord($ah[2]);
            if ($ptype === 0x02) { $result['server_alive'] = true; $result['evidence'][] = 'server_alive2_response_bytes=' . strlen($aliveResp); }
            elseif ($ptype === 0x03) $result['evidence'][] = 'server_alive2_fault_response=true';
            else $result['evidence'][] = 'server_alive2_pdu_type=' . sprintf('0x%02x', $ptype);
        } else {
            $result['evidence'][] = 'server_alive2_error=' . $ast2 . ' ' . $ast;
        }
    } else {
        $result['evidence'][] = 'server_alive2_error=' . $ast;
    }
    @fclose($fp);
    $result['duration_ms'] = recon_now_ms() - $t0;
    return array('ok' => true, 'result' => $result);
}
function recon_smb1_header($cmd, $status, $flags, $flags2, $tid, $uid, $mid) {
    $h = "\xffSMB" . chr($cmd) . pack('V', $status) . chr($flags) . pack('v', $flags2);
    $h .= str_repeat("\x00", 12);
    $h .= pack('v', $tid) . pack('v', 0) . pack('v', $uid) . pack('v', $mid);
    return $h;
}
function recon_ntlm_type1() {
    return "NTLMSSP\x00" . pack('V', 1) . pack('V', 0xe20882b7) . str_repeat("\x00", 16);
}
function recon_ntlm_type3($flags) {
    $b = "NTLMSSP\x00" . pack('V', 3);
    for ($i = 0; $i < 5; $i++) $b .= pack('vvV', 0, 0, 64);
    $f = ($flags | 0x00008000 | 0x00000200 | 0x00000001) & 0xffffffff;
    $b .= pack('V', $f);
    return $b;
}
function recon_session_setup_request($mid, $blob) {
    $words = "\xff\x00\x00\x00" . pack('v', 4356) . pack('v', 50) . pack('v', 0) . pack('V', 0) . pack('v', strlen($blob)) . pack('V', 0) . pack('V', 0x80000044);
    $h = recon_smb1_header(0x73, 0, 0x18, 0xc853, 0, 0, $mid);
    return recon_netbios_frame($h . chr(12) . $words . pack('v', strlen($blob)) . $blob);
}
function recon_tree_connect_request($mid, $uid, $tid, $host) {
    $words = "\xff\x00\x00\x00" . pack('v', 0) . pack('v', 1);
    $data = "\x00" . '\\\\' . $host . "\\IPC$\x00?????\x00";
    $h = recon_smb1_header(0x75, 0, 0x18, 0xc853, $tid, $uid, $mid);
    return recon_netbios_frame($h . chr(4) . $words . pack('v', strlen($data)) . $data);
}
function recon_peek_trans_request($mid, $uid, $tid) {
    $setup = "\x23\x00\x00\x00";
    $data = "\\PIPE\\\x00";
    $params = str_repeat("\x00", 4);
    $h = recon_smb1_header(0x25, 0, 0x18, 0xc853, $tid, $uid, $mid);
    $wc = chr(16);
    $paramStart = 32 + 1 + 32 + 2 + 1;
    $paramOffset = $paramStart;
    $dataOffset = $paramOffset + strlen($params);
    $words = pack('vvvv', 0, 0, 0, 0) . "\x00\x00" . pack('v', 0) . pack('V', 0) . pack('v', 0);
    $words .= pack('vvvv', strlen($params), $paramOffset, strlen($data), $dataOffset) . chr(2) . "\x00";
    $pad = "\x00";
    $bc = pack('v', strlen($pad) + strlen($params) + strlen($data));
    return recon_netbios_frame($h . $wc . $words . $setup . $bc . $pad . $params . $data);
}
function recon_smb1_status($frame) {
    if (strlen($frame) < 36) return null;
    return recon_le32($frame, 4 + 5);
}
function recon_smb1_uid($frame) { return strlen($frame) >= 36 ? recon_le16($frame, 4 + 28) : 0; }
function recon_smb1_tid($frame) { return strlen($frame) >= 36 ? recon_le16($frame, 4 + 24) : 0; }
function recon_smb1_security_blob($frame) {
    $payload = substr($frame, 4);
    if (strlen($payload) < 34) return '';
    $wc = ord($payload[32]);
    $off = 33 + $wc * 2;
    if ($off + 2 > strlen($payload)) return '';
    $byteCount = recon_le16($payload, $off);
    $off += 2;
    $blobLen = $byteCount;
    if ($wc >= 4 && 33 + 8 <= strlen($payload)) {
        $declared = recon_le16($payload, 33 + 6);
        if ($declared > 0) $blobLen = $declared;
    }
    if ($blobLen > $byteCount) $blobLen = $byteCount;
    if ($off + $blobLen > strlen($payload)) $blobLen = strlen($payload) - $off;
    if ($blobLen < 0) return '';
    return substr($payload, $off, $blobLen);
}
function recon_ntlm_type2_flags($blob) {
    if (strlen($blob) < 32 || substr($blob, 0, 8) !== "NTLMSSP\x00") return null;
    if (recon_le32($blob, 8) !== 2) return null;
    return strlen($blob) >= 64 ? recon_le32($blob, 60) : 0;
}
function recon_nt_status_name($code) {
    $names = array(0 => 'STATUS_SUCCESS', 0xc0000016 => 'STATUS_MORE_PROCESSING_REQUIRED', 0xc0000022 => 'STATUS_ACCESS_DENIED',
        0xc0000008 => 'STATUS_INVALID_HANDLE', 0xc0000205 => 'STATUS_INSUFF_SERVER_RESOURCES', 0xc000006d => 'STATUS_LOGON_FAILURE',
        0xc00000bb => 'STATUS_NOT_SUPPORTED', 0xc000000d => 'STATUS_INVALID_PARAMETER');
    if (isset($names[$code])) return $names[$code];
    return 'NT_STATUS_' . sprintf('0x%08x', $code);
}
function recon_handle_ms17_probe($args) {
    $t0 = recon_now_ms();
    $host = trim(recon_arg_str($args, 'h', ''));
    $port = recon_arg_int($args, 'p', 445);
    $timeout = max(200, min(15000, recon_arg_int($args, 't', 4000)));
    $result = array('action' => 'ms17_probe', 'host' => $host, 'port' => $port, 'status' => 'error',
        'access_denied' => false, 'smb1_negotiated' => false, 'session_setup' => false,
        'tree_connect' => false, 'pipe_probe_sent' => false, 'frames' => array(), 'evidence' => array(), 'duration_ms' => 0);
    $hasNtStatus = false;
    $conn = recon_connect_tcp($host, $port, $timeout);
    if (!$conn[0]) {
        if ($conn[1] === 'net_disabled') return array('ok' => false, 'error_code' => 'net_disabled', 'error_message' => $conn[2]);
        $failure = recon_tcp_connect_failure($conn[1], $conn[2]);
        $result['status'] = ($failure[0] === 'refused' || $failure[0] === 'timeout') ? $failure[0] : 'error';
        $result['error_code'] = ($failure[1] === 'connection_refused' || $failure[1] === 'timeout' || $failure[1] === 'resolve_failed') ? $failure[1] : 'smb_error';
        $result['error_message'] = $conn[2];
        $result['duration_ms'] = recon_now_ms() - $t0;
        return array('ok' => true, 'result' => $result);
    }
    $fp = $conn[0];
    $deadline = recon_now_ms() + $timeout;
    $uid = 0; $tid = 0; $mid = 1;
    $setNtStatus = function ($st) use (&$result, &$hasNtStatus) {
        $hasNtStatus = true;
        $result['nt_status'] = $st;
        $result['nt_status_hex'] = sprintf('0x%08x', $st);
        $result['nt_status_name'] = recon_nt_status_name($st);
    };
    $sendRecv = function ($request, $step) use ($fp, $deadline, &$result, $setNtStatus) {
        $written = 0;
        while ($written < strlen($request)) {
            if (recon_now_ms() >= $deadline) return array(false, 'timeout', 'write timed out');
            $n = @fwrite($fp, substr($request, $written));
            if (!$n) return array(false, 'error', 'write failed');
            $written += $n;
        }
        $frame = ''; $ec = ''; $em = '';
        $ok = recon_read_netbios_frame($fp, $deadline, $frame, $ec, $em);
        if (!$ok) {
            if ($ec === 'timeout') $code = 'timeout'; elseif ($ec === 'closed') $code = 'closed'; else $code = 'error';
            return array(false, $code, $em !== '' ? $em : 'read failed');
        }
        $status = recon_smb1_status($frame);
        if ($status === null) $status = 0xffffffff;
        $setNtStatus($status);
        $entry = array('step' => $step, 'request_hex' => bin2hex($request), 'response_hex' => bin2hex($frame), 'status' => $status,
            'status_hex' => sprintf('0x%08x', $status), 'detail' => recon_nt_status_name($status));
        $result['frames'][] = $entry;
        return array(true, $frame, '');
    };
    $finish = function ($status, $code, $msg) use ($fp, &$result, &$hasNtStatus, $t0) {
        @fclose($fp);
        $result['status'] = $status;
        if ($hasNtStatus && $status !== 'refused' && $status !== 'timeout' && $status !== 'error') {
            if (!array_key_exists('vulnerable', $result)) $result['vulnerable'] = ($status === 'vulnerable');
        } else {
            unset($result['vulnerable']);
        }
        if (!$hasNtStatus) {
            unset($result['nt_status'], $result['nt_status_hex'], $result['nt_status_name'], $result['vulnerable']);
        }
        if ($code !== '') $result['error_code'] = $code;
        if ($msg !== '') { $result['error_message'] = $msg; $result['evidence'][] = 'transport error: ' . $msg; }
        $result['duration_ms'] = recon_now_ms() - $t0;
        return array('ok' => true, 'result' => $result);
    };
    $negReq = recon_smb1_negotiate_request($mid++);
    $r = $sendRecv($negReq, 'negotiate');
    if (!$r[0]) return $finish($r[1] === 'timeout' ? 'timeout' : ($result['frames'] ? 'inconclusive' : 'error'), $r[1] === 'timeout' ? 'timeout' : 'smb_error', $r[2]);
    $negFrame = $r[1];
    $negStatus = recon_smb1_status($negFrame);
    if ($negStatus === null) $negStatus = 0xffffffff;
    $negParsed = recon_smb1_parse_negotiate(substr($negFrame, 4));
    $result['request_hex'] = bin2hex($negReq);
    $result['response_hex'] = bin2hex($negFrame);
    if ($negStatus !== 0 || $negParsed === null) {
        $disabled = ($negStatus === 0xc00000bb) || (substr($negFrame, 4, 4) !== "\xffSMB");
        $result['status'] = $disabled ? 'smb1_disabled' : 'inconclusive';
        $result['vulnerable'] = false;
        $setNtStatus($negStatus);
        $result['evidence'][] = 'SMB1 negotiate failed: ' . $result['nt_status_name'];
        if ($disabled) $result['evidence'][] = 'SMB1 dialect negotiation unavailable or rejected';
        return $finish($result['status'], '', '');
    }
    $result['smb1_negotiated'] = true;
    $result['evidence'][] = 'SMB1 negotiate succeeded with dialect NT LM 0.12';
    $ss1Req = recon_session_setup_request($mid++, recon_ntlm_type1());
    $r = $sendRecv($ss1Req, 'session_setup_negotiate');
    if (!$r[0]) return $finish('inconclusive', $r[1] === 'timeout' ? 'timeout' : 'smb_error', $r[2]);
    $ss1Resp = $r[1];
    $ss1Status = recon_smb1_status($ss1Resp);
    if ($ss1Status === null) $ss1Status = 0xffffffff;
    $uid = recon_smb1_uid($ss1Resp);
    $type2Flags = recon_ntlm_type2_flags(recon_smb1_security_blob($ss1Resp));
    if ($type2Flags === null || ($ss1Status !== 0 && $ss1Status !== 0xc0000016)) {
        $result['vulnerable'] = false;
        $setNtStatus($ss1Status);
        $result['evidence'][] = 'NTLMSSP challenge unavailable or session setup rejected: ' . $result['nt_status_name'];
        return $finish('inconclusive', '', '');
    }
    $ss2Req = recon_session_setup_request($mid++, recon_ntlm_type3($type2Flags));
    $r = $sendRecv($ss2Req, 'session_setup_authenticate');
    if (!$r[0]) return $finish('inconclusive', $r[1] === 'timeout' ? 'timeout' : 'smb_error', $r[2]);
    $ss2Resp = $r[1];
    $ss2Status = recon_smb1_status($ss2Resp);
    if ($ss2Status === null) $ss2Status = 0xffffffff;
    $newUid = recon_smb1_uid($ss2Resp);
    if ($newUid !== 0) $uid = $newUid;
    if ($ss2Status !== 0) {
        $result['vulnerable'] = false;
        $result['access_denied'] = ($ss2Status === 0xc0000022);
        $setNtStatus($ss2Status);
        $result['evidence'][] = 'anonymous NTLMSSP session setup failed: ' . $result['nt_status_name'];
        return $finish('inconclusive', '', '');
    }
    $result['session_setup'] = true;
    $result['evidence'][] = 'anonymous NTLMSSP session established';
    $tcReq = recon_tree_connect_request($mid++, $uid, 0, $host);
    $r = $sendRecv($tcReq, 'tree_connect_ipc');
    if (!$r[0]) return $finish('inconclusive', $r[1] === 'timeout' ? 'timeout' : 'smb_error', $r[2]);
    $tcResp = $r[1];
    $tcStatus = recon_smb1_status($tcResp);
    if ($tcStatus === null) $tcStatus = 0xffffffff;
    $tid = recon_smb1_tid($tcResp);
    if ($tcStatus !== 0) {
        $result['vulnerable'] = false;
        $result['access_denied'] = ($tcStatus === 0xc0000022);
        $setNtStatus($tcStatus);
        $result['evidence'][] = 'IPC$ tree connect failed: ' . $result['nt_status_name'];
        return $finish('inconclusive', '', '');
    }
    $result['tree_connect'] = true;
    $result['evidence'][] = 'IPC$ tree connected';
    $peekReq = recon_peek_trans_request($mid++, $uid, $tid);
    $result['pipe_probe_sent'] = true;
    $r = $sendRecv($peekReq, 'peek_named_pipe');
    if (!$r[0]) {
        if ($r[1] === 'timeout') return $finish('timeout', 'timeout', $r[2]);
        return $finish('inconclusive', 'smb_error', $r[2]);
    }
    $peekResp = $r[1];
    $peekStatus = recon_smb1_status($peekResp);
    if ($peekStatus === null) $peekStatus = 0xffffffff;
    $result['request_hex'] = bin2hex($peekReq);
    $result['response_hex'] = bin2hex($peekResp);
    $setNtStatus($peekStatus);
    if ($peekStatus === 0xc0000205) {
        $result['vulnerable'] = true;
        $result['evidence'][] = 'PeekNamedPipe transaction returned STATUS_INSUFF_SERVER_RESOURCES (MS17-010 vulnerable response)';
        return $finish('vulnerable', '', '');
    } elseif ($peekStatus === 0xc0000022) {
        $result['vulnerable'] = false;
        $result['access_denied'] = true;
        $result['evidence'][] = 'PeekNamedPipe transaction returned STATUS_ACCESS_DENIED (MS17-010 patched response)';
        return $finish('patched', '', '');
    } elseif ($peekStatus === 0xc0000008) {
        $result['vulnerable'] = false;
        $result['evidence'][] = 'PeekNamedPipe transaction returned STATUS_INVALID_HANDLE (MS17-010 patched response)';
        return $finish('patched', '', '');
    }
    $result['vulnerable'] = false;
    $result['evidence'][] = 'PeekNamedPipe transaction returned ' . $result['nt_status_name'] . '; classification inconclusive';
    return $finish('inconclusive', '', '');
}
function recon_main($action, $args) {
    $t0 = recon_now_ms();
    if ($action === 'dns_query') $out = recon_handle_dns_query($args);
    elseif ($action === 'dns_bulk') $out = recon_handle_dns_bulk($args);
    elseif ($action === 'udp_probe') $out = recon_handle_udp_probe($args);
    elseif ($action === 'tcp_probe') $out = recon_handle_tcp_probe($args);
    elseif ($action === 'icmp_probe') $out = recon_handle_icmp_probe($args);
    elseif ($action === 'smb_probe') $out = recon_handle_smb_probe($args);
    elseif ($action === 'netbios_probe') $out = recon_handle_netbios_probe($args);
    elseif ($action === 'oxid_probe') $out = recon_handle_oxid_probe($args);
    elseif ($action === 'ms17_probe') $out = recon_handle_ms17_probe($args);
    else return array('ok' => '0', 'error_code' => 'invalid_action', 'error_message' => 'unsupported action ' . $action);
    if (!$out['ok']) return array('ok' => '0', 'error_code' => $out['error_code'], 'error_message' => $out['error_message']);
    $result = $out['result'];
    $result['action'] = $action;
    $encoded = json_encode($result);
    if ($encoded === false) return array('ok' => '0', 'error_code' => 'encode_failed', 'error_message' => 'failed to encode result JSON');
    return array('ok' => '1', 'action' => $action, 'result' => $encoded, 'ms' => strval(recon_now_ms() - $t0), 'b' => 'php');
}
return function ($action, $args) {
    if ($action === 'close') return array();
    if ($action === 'exec') {
        $a = recon_arg_str($args, 'a', '');
        return recon_main($a, $args);
    }
    return array('ok' => '0', 'error_code' => 'invalid_action', 'error_message' => 'unsupported action ' . $action);
};
