package hooks

import (
	"fmt"
	"strings"

	"noone/internal/comm/traffic"
)

func GeneratePHPWithTrafficProfile(pskHex, siteBaseIDHex string, prependMode bool, tp traffic.TrafficProfile) *BuildResult {
	respPrefix, respSuffix := splitResponseTemplate(tp.Response)
	reqCT := canonicalMediaType(tp.Request.ContentType)
	var cfgEntries strings.Builder
	fmt.Fprintf(&cfgEntries, "'psk' => pack('H*', %s),\n'site' => pack('H*', %s),\n'method' => %s,\n'max_req' => %d,\n'status' => %d",
		QuotePHPString(pskHex), QuotePHPString(siteBaseIDHex), QuotePHPString(tp.Request.Method), tp.MaxEncodedRequestBytes(), tp.Response.StatusCode)
	if reqCT != "" {
		fmt.Fprintf(&cfgEntries, ",\n'content_type' => %s", QuotePHPString(reqCT))
	}
	if len(tp.Request.Match) > 0 && !phpStaticHeaderMatches(tp) {
		var rules strings.Builder
		rules.WriteString("array(")
		for index, rule := range tp.Request.Match {
			if index > 0 {
				rules.WriteString(", ")
			}
			fmt.Fprintf(&rules, "array(%s, %s, %s, %s)", QuotePHPString(strings.ToLower(strings.TrimSpace(rule.Location))), QuotePHPString(rule.Name), QuotePHPString(strings.ToLower(strings.TrimSpace(rule.Op))), QuotePHPString(rule.Value))
		}
		rules.WriteByte(')')
		fmt.Fprintf(&cfgEntries, ",\n'match' => %s", rules.String())
	}
	if tp.Request.Carrier.Type == traffic.CarrierTemplate {
		fmt.Fprintf(&cfgEntries, ",\n'left' => %s, 'right' => %s", QuotePHPString(tp.Request.Carrier.LeftAnchor), QuotePHPString(tp.Request.Carrier.RightAnchor))
	}
	if tp.Request.Carrier.Type != traffic.CarrierRawBody && tp.Request.Carrier.Type != traffic.CarrierTemplate {
		fmt.Fprintf(&cfgEntries, ",\n'field' => %s", QuotePHPString(tp.Request.Carrier.FieldName))
	}
	if len(tp.Response.Headers) > 0 {
		var responseHeaders strings.Builder
		responseHeaders.WriteString("array(")
		for index, pair := range sortedHeaderPairs(tp.Response.Headers) {
			if index > 0 {
				responseHeaders.WriteString(", ")
			}
			fmt.Fprintf(&responseHeaders, "array(%s, %s)", QuotePHPString(pair[0]), QuotePHPString(pair[1]))
		}
		responseHeaders.WriteByte(')')
		fmt.Fprintf(&cfgEntries, ",\n'headers' => %s", responseHeaders.String())
	}
	if tp.Response.Carrier.Type == traffic.CarrierHeader || tp.Response.Carrier.Type == traffic.CarrierCookie {
		fmt.Fprintf(&cfgEntries, ",\n'resp_field' => %s", QuotePHPString(tp.Response.Carrier.FieldName))
	}
	if tp.Response.Carrier.Type == traffic.CarrierTemplate {
		fmt.Fprintf(&cfgEntries, ",\n'prefix' => %s, 'suffix' => %s", QuotePHPString(respPrefix), QuotePHPString(respSuffix))
	}
	configuration := "<?php\ncall_user_func(function () {\n$cfg = array(\n" + cfgEntries.String() + "\n);\n"

	fbCT := ""
	if tp.Response.FallbackContentType != "" {
		fbCT = fmt.Sprintf("header('Content-Type: ' . %s);\n", QuotePHPString(tp.Response.FallbackContentType))
	}
	tail := fmt.Sprintf(`if (basename(__FILE__) === basename(isset($_SERVER['SCRIPT_FILENAME']) ? $_SERVER['SCRIPT_FILENAME'] : '')) {
    if (function_exists('http_response_code')) http_response_code(%d);
    else header('HTTP/1.1 %d', true, %d);
    %secho %s;
}
`, tp.Response.FallbackStatus, tp.Response.FallbackStatus, tp.Response.FallbackStatus, fbCT, QuotePHPString(tp.Response.FallbackBody))
	filename := "noone.php"
	profile := "standalone"
	if prependMode {
		tail = "// unmatched prepend request: fall through to host app\n"
		filename = "noone-prepend.php"
		profile = "prepend"
	}
	needReqChunk := !traffic.IsBodyCarrier(tp.Request.Carrier.Type)
	needRespPull := tp.Response.Carrier.Type == traffic.CarrierHeader || tp.Response.Carrier.Type == traffic.CarrierCookie
	content := compactPHPSource(configuration + phpBootstrapFor(needReqChunk, needRespPull) + phpHTTPAdapter(tp) + tail + "});\n")
	return &BuildResult{Runtime: "php", Profile: profile, Filename: filename, ContentType: "text/plain; charset=utf-8", Content: content, DeployGuide: "### PHP Deployment Guide\n1. Deploy the generated file to the configured web root or auto_prepend_file path.\n2. Configure the endpoint URL and connection contract in NoOne Control.", RollbackGuide: "### PHP Rollback Guide\n1. Remove the generated file and any auto_prepend_file or require_once registration.", SHA256: SHA256HexString(content)}
}

func boolLiteral(value bool) string {
	if value {
		return "true"
	}
	return "false"
}

func phpTemplateWhitespace(source string) string {
	var out strings.Builder
	for _, line := range strings.Split(source, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		out.WriteString(line)
		out.WriteByte('\n')
	}
	return out.String()
}

const phpBootstrapBase = `
$cfg['prk'] = hash_hmac('sha256', $cfg['psk'], $cfg['site'], true);
foreach (array('magic' => 'magic', 'decrypt' => 'c2e/enc', 'verify' => 'c2e/mac', 'encrypt' => 'e2c/enc', 'sign' => 'e2c/mac') as $k => $l) $cfg[$k] = hash_hmac('sha256', "nnep4/$l\x01", $cfg['prk'], true);
$cfg['magic'] = substr($cfg['magic'], 0, 2);
$cfg['tag'] = substr(hash_hmac('sha256', 'php-slot-v4', $cfg['prk']), 0, 16);
$cfg['mem'] = '';
if (function_exists('apcu_store') && (!function_exists('apcu_enabled') || apcu_enabled())) $cfg['mem'] = 'apcu';
elseif (function_exists('apc_store')) $cfg['mem'] = 'apc';
$base = rtrim(sys_get_temp_dir(), DIRECTORY_SEPARATOR);
$cfg['temp'] = $base !== '' ? $base . DIRECTORY_SEPARATOR . '.nn_' . $cfg['tag'] : '';
$cfg['disk'] = $base !== '' && @is_dir($base) && @is_writable($base) && (!@file_exists($cfg['temp']) || (!@is_link($cfg['temp']) && @is_dir($cfg['temp']) && @is_writable($cfg['temp'])));
$cfg['caps'] = ($cfg['mem'] !== '' ? 1 : ($cfg['disk'] ? 2 : 0)) | (function_exists('gzdecode') ? 4 : 0);
$cfg['resident'] = extension_loaded('swoole') || extension_loaded('openswoole') || getenv('RR_MODE');

if (!function_exists('nooneBootstrapRequest')) {
function nnRand($len) {
    if (function_exists('random_bytes')) {
        try { $r = call_user_func('random_bytes', $len); if (is_string($r) && strlen($r) === $len) return $r; } catch (Throwable $e) {} catch (Exception $e) {}
    }
    $r = @file_get_contents('/dev/urandom', false, null, 0, $len);
    if (is_string($r) && strlen($r) === $len) return $r;
    if (function_exists('openssl_random_pseudo_bytes')) { $st = false; $r = openssl_random_pseudo_bytes($len, $st); if (is_string($r) && strlen($r) === $len && $st) return $r; }
    throw new RuntimeException('rng');
}
function nnEq($l, $r) {
    if (!is_string($l) || !is_string($r) || strlen($l) !== strlen($r)) return false;
    $d = 0; for ($i = 0; $i < strlen($l); $i++) $d |= ord($l[$i]) ^ ord($r[$i]);
    return $d === 0;
}
function nnU32($b, $o) { $v = unpack('N', substr($b, $o, 4)); return (float) sprintf('%u', $v[1]); }
function nnAdd32($l, $r) { $lo = ($l & 0xffff) + ($r & 0xffff); $hi = (($l >> 16) & 0xffff) + (($r >> 16) & 0xffff) + ($lo >> 16); return (($hi & 0xffff) << 16) | ($lo & 0xffff); }
function nnRotL($v, $n) { return (($v << $n) & 0xffffffff) | (($v >> (32 - $n)) & ((1 << $n) - 1)); }
function nnQR(&$w, $a, $b, $c, $d) {
    $w[$a] = nnAdd32($w[$a], $w[$b]); $w[$d] = nnRotL($w[$d] ^ $w[$a], 16);
    $w[$c] = nnAdd32($w[$c], $w[$d]); $w[$b] = nnRotL($w[$b] ^ $w[$c], 12);
    $w[$a] = nnAdd32($w[$a], $w[$b]); $w[$d] = nnRotL($w[$d] ^ $w[$a], 8);
    $w[$c] = nnAdd32($w[$c], $w[$d]); $w[$b] = nnRotL($w[$b] ^ $w[$c], 7);
}
function nnChaCha($key, $ctr, $nonce, $src) {
    $st = array_merge(array(0x61707865, 0x3320646e, 0x79622d32, 0x6b206574), array_values(unpack('V8', $key)), array(0), array_values(unpack('V3', $nonce)));
    $out = '';
    for ($off = 0; $off < strlen($src); $off += 64) {
        $st[12] = $ctr++ & 0xffffffff; $w = $st;
        for ($r = 0; $r < 10; $r++) {
            nnQR($w, 0, 4, 8, 12); nnQR($w, 1, 5, 9, 13); nnQR($w, 2, 6, 10, 14); nnQR($w, 3, 7, 11, 15);
            nnQR($w, 0, 5, 10, 15); nnQR($w, 1, 6, 11, 12); nnQR($w, 2, 7, 8, 13); nnQR($w, 3, 4, 9, 14);
        }
        $blk = ''; for ($i = 0; $i < 16; $i++) $blk .= pack('V', nnAdd32($w[$i], $st[$i]));
        $part = substr($src, $off, 64); $out .= $part ^ substr($blk, 0, strlen($part));
    }
    return $out;
}
function nnDir($cfg) {
    if (!$cfg['disk']) return false;
    $d = $cfg['temp'];
    if (@is_link($d)) return false;
    if (!@is_dir($d)) { if (!@mkdir($d, 0700, true) && !@is_dir($d)) return false; @chmod($d, 0700); }
    return !@is_link($d) && @is_dir($d) && @is_writable($d);
}
function nnPath($cfg, $slot) { return $cfg['temp'] . DIRECTORY_SEPARATOR . $slot; }
function nnLock($cfg, $timeout) {
    if (!nnDir($cfg)) return false;
    $p = nnPath($cfg, 'lock');
    if (@is_link($p)) return false;
    $fp = @fopen($p, 'c'); if (!is_resource($fp)) return false;
    @chmod($p, 0600); $dl = microtime(true) + $timeout;
    while (true) {
        if (@flock($fp, LOCK_EX | LOCK_NB)) return $fp;
        if (microtime(true) >= $dl) { @fclose($fp); return false; }
        usleep(5000);
    }
}
function nnRead($cfg, $slot, &$found) {
    $found = false;
    if ($cfg['mem'] !== '') { $v = call_user_func_array($cfg['mem'] . '_fetch', array('nn:' . $cfg['tag'] . ':' . $slot, &$found)); return $found && is_string($v) ? $v : null; }
    if (!$cfg['disk']) return null;
    $p = nnPath($cfg, $slot);
    if (!@is_file($p) || @is_link($p)) return null;
    $st = @file_get_contents($p);
    if (!is_string($st) || strlen($st) < 28) return null;
    $b = substr($st, 0, -16);
    if (!nnEq(substr(hash_hmac('sha256', $b, $cfg['sign'], true), 0, 16), substr($st, -16))) return null;
    $found = true;
    return nnChaCha($cfg['encrypt'], 1, substr($b, 0, 12), substr($b, 12));
}
function nnWrite($cfg, $slot, $plain, $ttl) {
    if ($cfg['mem'] !== '') return call_user_func($cfg['mem'] . '_store', 'nn:' . $cfg['tag'] . ':' . $slot, $plain, $ttl);
    if (!nnDir($cfg)) return false;
    $n = nnRand(12); $b = $n . nnChaCha($cfg['encrypt'], 1, $n, $plain);
    $st = $b . substr(hash_hmac('sha256', $b, $cfg['sign'], true), 0, 16);
    $tmp = @tempnam($cfg['temp'], '.nt'); if ($tmp === false) return false;
    @chmod($tmp, 0600); $dst = nnPath($cfg, $slot);
    $ok = @file_put_contents($tmp, $st, LOCK_EX) === strlen($st);
    if ($ok) { $ok = @rename($tmp, $dst); if (!$ok && DIRECTORY_SEPARATOR === '\\') { @unlink($dst); $ok = @rename($tmp, $dst); } }
    if (!$ok) @unlink($tmp);
    return $ok;
}
function nnDel($cfg, $slot) {
    if ($cfg['mem'] !== '') call_user_func($cfg['mem'] . '_delete', 'nn:' . $cfg['tag'] . ':' . $slot);
    elseif ($cfg['disk']) @unlink(nnPath($cfg, $slot));
}
function nnAcceptNonce($cfg, $nonce) {
    if (($cfg['caps'] & 3) === 0) return true;
    $lock = null;
    if ($cfg['mem'] === '' && $cfg['disk']) { $lock = nnLock($cfg, 2.0); if ($lock === false) return false; }
    $ok = false;
    try {
        $f = false; $enc = nnRead($cfg, 'replay', $f); $ring = $f ? json_decode($enc, true) : array();
        if (!is_array($ring)) $ring = array();
        $k = bin2hex($nonce); $now = time();
        foreach ($ring as $o => $ts) if (!is_int($ts) || $now - $ts > 240) unset($ring[$o]);
        $ok = !isset($ring[$k]);
        if ($ok) {
            if (count($ring) >= 256) { asort($ring, SORT_NUMERIC); $ks = array_keys($ring); unset($ring[$ks[0]]); }
            $ring[$k] = $now; $ok = nnWrite($cfg, 'replay', json_encode($ring), 300);
        }
    } catch (Throwable $e) { $ok = false; } catch (Exception $e) { $ok = false; }
    if (is_resource($lock)) { @flock($lock, LOCK_UN); @fclose($lock); }
    return $ok;
}

function nnOpenSuite($s, $e, $m, $n, $a, $c, $t) {
    $r = defined('OPENSSL_RAW_DATA') ? OPENSSL_RAW_DATA : true;
    if ($s === 1) {
        if (PHP_VERSION_ID < 70100 || !function_exists('openssl_decrypt')) return null;
        $p = @openssl_decrypt($c, 'aes-128-gcm', substr($e, 0, 16), $r, $n, $t, $a);
        return $p === false ? null : $p;
    }
    if ($s !== 2 && $s !== 4) return null;
    if (!nnEq(substr(hash_hmac('sha256', $a . $c, $m, true), 0, 16), $t)) return null;
    if ($s === 4) return nnChaCha($e, 1, $n, $c);
    if (!function_exists('openssl_decrypt')) return null;
    if ($c === '') return '';
    $p = @openssl_decrypt($c, 'aes-128-ctr', substr($e, 0, 16), $r, $n . "\x00\x00\x00\x01");
    return $p === false ? null : $p;
}

function nnPack($cfg, $mode, $flags, $req, $plain) {
    $s = $req['suite'];
    $n = pack('N', time()) . nnRand(8);
    $l = strlen($plain);
    $h = $cfg['magic'] . chr(64 | $mode) . chr($flags | 1) . chr($s) . chr(($l >> 16) & 255) . chr(($l >> 8) & 255) . chr($l & 255) . $cfg['site'] . $req['worker'] . $n . $req['trace'];
    $r = defined('OPENSSL_RAW_DATA') ? OPENSSL_RAW_DATA : true;
    if ($s === 1) { $t = ''; $c = @openssl_encrypt($plain, 'aes-128-gcm', substr($cfg['encrypt'], 0, 16), $r, $n, $t, $h, 16); return $h . $c . $t; }
    $c = $s === 2 ? ($l === 0 ? '' : @openssl_encrypt($plain, 'aes-128-ctr', substr($cfg['encrypt'], 0, 16), $r, $n . "\x00\x00\x00\x01")) : nnChaCha($cfg['encrypt'], 1, $n, $plain);
    return $h . $c . substr(hash_hmac('sha256', $h . $c, $cfg['sign'], true), 0, 16);
}

function nnVerify($cfg, $w) {
    $len = strlen($w);
    if ($len < 64 || $len > 1048640 || substr($w, 0, 2) !== $cfg['magic']) return null;
    $vm = ord($w[2]); $s = ord($w[4]);
    $pl = (ord($w[5]) << 16) | (ord($w[6]) << 8) | ord($w[7]);
    if (($vm >> 4) !== 4 || ($vm & 15) > 8 || (ord($w[3]) & 1) !== 0 || substr($w, 8, 12) !== $cfg['site'] || $pl !== $len - 64 || abs(time() - nnU32($w, 24)) > 120) return null;
    $n = substr($w, 24, 12);
    $p = nnOpenSuite($s, $cfg['decrypt'], $cfg['verify'], $n, substr($w, 0, 48), substr($w, 48, $pl), substr($w, -16));
    if ($p === null) return null;
    return array('mode' => $vm & 15, 'flags' => ord($w[3]), 'suite' => $s, 'worker' => substr($w, 20, 4), 'nonce' => $n, 'trace' => substr($w, 36, 12), 'len' => $pl, 'plain' => $p);
}
function nnConn($cfg, $src, $mode) {
    if (!class_exists('NoOneConnector', false)) { try { eval($src); } catch (Throwable $e) { throw new RuntimeException('load'); } catch (Exception $e) { throw new RuntimeException('load'); } }
    return new NoOneConnector($cfg['psk'], $cfg['site'], 0, null, $mode);
}
function nnErr($cfg, $req, $code) { return nnPack($cfg, 0, 0x31, $req, "NNBS\x04\xff" . $code); }
function nnUnpack($cfg, $d, $gz, $dig) {
    if ($gz) { if (($cfg['caps'] & 4) === 0) return null; $d = @gzdecode($d, 262145); if (!is_string($d) || strlen($d) > 262144) return null; }
    return strlen($d) <= 262144 && nnEq(hash('sha256', $d, true), $dig) ? $d : null;
}
function nnStageChunk($cfg, $req, $p) {
    if (($cfg['caps'] & 3) === 0 || strlen($p) < 56 || ord($p[7]) !== 0) return nnErr($cfg, $req, 'chunk_invalid');
    $st = false; nnRead($cfg, 'source', $st);
    if ($st) return nnPack($cfg, 0, 0x21, $req, "NNBS\x04\x01\x00\x00");
    $idx = ord($p[16]) * 256 + ord($p[17]); $tot = ord($p[18]) * 256 + ord($p[19]); $decl = nnU32($p, 20);
    if ($tot < 1 || $tot > 64 || $idx >= $tot || $decl > 262144 || strlen($p) === 56 || ($decl != strlen($p) - 56 && $tot === 1)) return nnErr($cfg, $req, 'chunk_invalid');
    $slot = 'transfer_' . bin2hex(substr($p, 8, 8));
    if ($idx === 0 && $cfg['mem'] !== '') {
        $act = call_user_func_array($cfg['mem'] . '_fetch', array('nn:' . $cfg['tag'] . ':active', &$f));
        $act = $f ? explode(',', $act) : array();
        if (count($act) >= 4 && !in_array($slot, $act, true)) return nnErr($cfg, $req, 'too_many_transfers');
        if (!in_array($slot, $act, true)) $act[] = $slot;
        nnWrite($cfg, 'active', implode(',', $act), 90);
    } elseif ($idx === 0 && $cfg['disk']) {
        $act = glob(nnPath($cfg, 'transfer_*')); $live = 0;
        if (is_array($act)) foreach ($act as $fp) { if (@filemtime($fp) < time() - 60) @unlink($fp); else $live++; }
        if ($live >= 4) return nnErr($cfg, $req, 'too_many_transfers');
    }
    $f = false;
    $h = $idx === 0 ? pack('nnN', 0, $tot, $decl) . $p[6] . substr($p, 24, 32) : nnRead($cfg, $slot, $f);
    if (!is_string($h) || strlen($h) < 41 || ord($h[0]) * 256 + ord($h[1]) != $idx || ord($h[2]) * 256 + ord($h[3]) != $tot || nnU32($h, 4) != $decl || $h[8] !== $p[6] || substr($h, 9, 32) !== substr($p, 24, 32)) { nnDel($cfg, $slot); return nnErr($cfg, $req, 'chunk_invalid'); }
    $d = ($idx === 0 ? '' : substr($h, 41)) . substr($p, 56);
    if (strlen($d) > $decl) { nnDel($cfg, $slot); return nnErr($cfg, $req, 'chunk_invalid'); }
    if ($idx + 1 < $tot) {
        if (!nnWrite($cfg, $slot, pack('n', $idx + 1) . substr($h, 2, 39) . $d, 90)) return nnErr($cfg, $req, 'storage_failed');
        return nnPack($cfg, 0, 0x21, $req, "NNBS\x04\x00" . pack('n', $idx + 1));
    }
    nnDel($cfg, $slot);
    if (strlen($d) != $decl) return nnErr($cfg, $req, 'chunk_invalid');
    $src = nnUnpack($cfg, $d, ord($h[8]) === 1, substr($h, 9, 32));
    if ($src === null) return nnErr($cfg, $req, 'digest_mismatch');
    $mode = $cfg['mem'] !== '' ? $cfg['mem'] : ($cfg['resident'] ? 'process_mem' : 'ephemeral');
    try {
        nnConn($cfg, $src, $mode); nnRead($cfg, 'source', $f);
        if (!$f && !nnWrite($cfg, 'source', $src, 0)) return nnErr($cfg, $req, 'storage_failed');
    } catch (Throwable $e) { return nnErr($cfg, $req, 'load_failed'); } catch (Exception $e) { return nnErr($cfg, $req, 'load_failed'); }
    return nnPack($cfg, 0, 0x21, $req, "NNBS\x04\x01\x00\x00");
}
function nnStageInline($cfg, $req, $p, $isBody) {
    if (($cfg['caps'] & 3) !== 0 || !$isBody || strlen($p) < 60 || ord($p[7]) !== 0 || ord($p[16]) !== 0 || ord($p[17]) !== 0 || ord($p[18]) !== 0 || ord($p[19]) !== 1) return nnErr($cfg, $req, 'inline_unavailable');
    $len = nnU32($p, 56);
    if ($len > strlen($p) - 60 || $len > 262144 || nnU32($p, 20) != $len) return nnErr($cfg, $req, 'chunk_invalid');
    $src = nnUnpack($cfg, substr($p, 60, $len), ord($p[6]) === 1, substr($p, 24, 32));
    if ($src === null) return nnErr($cfg, $req, 'digest_mismatch');
    $in = substr($p, 60 + $len);
    if (strlen($in) < 64 || strlen($in) > 1048640) return nnErr($cfg, $req, 'chunk_invalid');
    try { return nnConn($cfg, $src, 'ephemeral')->handleInboundFrame($in, time()); } catch (Throwable $e) { return nnErr($cfg, $req, 'load_failed'); } catch (Exception $e) { return nnErr($cfg, $req, 'load_failed'); }
}
//@@NN_RESP_BEGIN
function nnStashResp($cfg, $outWire) {
    if (($cfg['caps'] & 3) === 0) return null;
    $id = nnRand(8);
    if (!nnWrite($cfg, 'resp_' . bin2hex($id), $outWire, 90)) return null;
    $slice = substr($outWire, 0, 1800);
    $req = array('suite' => ord($outWire[4]), 'worker' => substr($outWire, 20, 4), 'trace' => substr($outWire, 36, 12));
    return nnPack($cfg, 0, 0x20, $req, "NNBS\x04\x04" . $id . pack('NN', strlen($outWire), 0) . $slice);
}
function nnPullResp($cfg, $req, $p) {
    if (($cfg['caps'] & 3) === 0 || strlen($p) !== 18) return nnErr($cfg, $req, 'chunk_invalid');
    $slot = 'resp_' . bin2hex(substr($p, 6, 8));
    $off = (int) nnU32($p, 14);
    $f = false; $data = nnRead($cfg, $slot, $f);
    if (!$f || !is_string($data) || $off < 0 || $off >= strlen($data)) return nnErr($cfg, $req, 'chunk_invalid');
    $slice = substr($data, $off, 1800);
    if ($off + strlen($slice) >= strlen($data)) nnDel($cfg, $slot);
    return nnPack($cfg, 0, 0x20, $req, "NNBS\x04\x04" . substr($p, 6, 8) . pack('NN', strlen($data), $off) . $slice);
}
//@@NN_END
//@@NN_REQ_BEGIN
function nnFrameChunk($cfg, $req, $p, $conn) {
    if (($cfg['caps'] & 3) === 0 || strlen($p) <= 56 || ord($p[6]) !== 0 || ord($p[7]) !== 0) return nnErr($cfg, $req, 'chunk_invalid');
    $idx = ord($p[16]) * 256 + ord($p[17]); $tot = ord($p[18]) * 256 + ord($p[19]); $decl = (int) nnU32($p, 20);
    if ($tot < 1 || $tot > 300 || $idx >= $tot || $decl < 64 || $decl > 524288 || ($decl !== strlen($p) - 56 && $tot === 1)) return nnErr($cfg, $req, 'chunk_invalid');
    $slot = 'ftransfer_' . bin2hex(substr($p, 8, 8));
    if ($idx === 0 && $cfg['disk'] && $cfg['mem'] === '') {
        $act = glob(nnPath($cfg, 'ftransfer_*')); $live = 0;
        if (is_array($act)) foreach ($act as $fp) { if (@filemtime($fp) < time() - 60) @unlink($fp); else $live++; }
        if ($live >= 8) return nnErr($cfg, $req, 'too_many_transfers');
    }
    $f = false;
    $h = $idx === 0 ? pack('nnN', 0, $tot, $decl) . $p[6] . substr($p, 24, 32) : nnRead($cfg, $slot, $f);
    if (!is_string($h) || strlen($h) < 41 || ord($h[0]) * 256 + ord($h[1]) !== $idx || ord($h[2]) * 256 + ord($h[3]) !== $tot || (int) nnU32($h, 4) !== $decl || $h[8] !== $p[6] || substr($h, 9, 32) !== substr($p, 24, 32)) { if ($idx === 0) nnDel($cfg, $slot); return nnErr($cfg, $req, 'chunk_invalid'); }
    $d = ($idx === 0 ? '' : substr($h, 41)) . substr($p, 56);
    if (strlen($d) > $decl) { nnDel($cfg, $slot); return nnErr($cfg, $req, 'chunk_invalid'); }
    if ($idx + 1 < $tot) {
        if (!nnWrite($cfg, $slot, pack('n', $idx + 1) . substr($h, 2, 39) . $d, 90)) return nnErr($cfg, $req, 'storage_failed');
        return nnPack($cfg, 0, 0x21, $req, "NNBS\x04\x00" . pack('n', $idx + 1));
    }
    nnDel($cfg, $slot);
    if (strlen($d) !== $decl) return nnErr($cfg, $req, 'chunk_invalid');
    if (!nnEq(hash('sha256', $d, true), substr($h, 9, 32))) return nnErr($cfg, $req, 'digest_mismatch');
    $out = $conn->handleInboundFrame($d, time());
    return is_string($out) ? $out : nnErr($cfg, $req, 'exec_failed');
}
//@@NN_END
function nooneBootstrapRequest($cfg, $w, $isBody) {
    static $conn = null, $boot = null;
    if ($conn !== null && (ord($w[3]) & 0x20) === 0) return $conn->handleInboundFrame($w, time());
    $req = nnVerify($cfg, $w); if ($req === null) return null;
    if (($req['flags'] & 0x20) === 0) {
        $f = false; $src = nnRead($cfg, 'source', $f);
        if ($f && is_string($src)) {
            $m = $cfg['mem'] !== '' ? $cfg['mem'] : ($cfg['resident'] ? 'process_mem' : 'ephemeral');
            try { $conn = nnConn($cfg, $src, $m); return $conn->handleInboundFrame($w, time()); } catch (Throwable $e) { nnDel($cfg, 'source'); } catch (Exception $e) { nnDel($cfg, 'source'); }
        }
        if (!nnAcceptNonce($cfg, $req['nonce'])) return null;
        if ($boot === null) { $st = nnRead($cfg, 'boot', $f); if ($f && strlen($st) === 8) $boot = $st; else { $boot = nnRand(8); nnWrite($cfg, 'boot', $boot, 0); } }
        return nnPack($cfg, $req['mode'], 0x31, $req, "NNBS\x04\x04" . chr($cfg['caps']) . "\x00" . pack('NN', 0, 262144) . $boot);
    }
    if (!nnAcceptNonce($cfg, $req['nonce'])) return null;
    $p = $req['plain'];
    if (strlen($p) < 6 || substr($p, 0, 5) !== "NNBS\x04") return nnErr($cfg, $req, 'chunk_invalid');
    $op = ord($p[5]);
//@@NN_ANY_BEGIN
    if (%NN_CHUNK_OP_COND%) {
        if ($conn === null) {
            $f = false; $src = nnRead($cfg, 'source', $f);
            if ($f && is_string($src)) {
                $m = $cfg['mem'] !== '' ? $cfg['mem'] : ($cfg['resident'] ? 'process_mem' : 'ephemeral');
                try { $conn = nnConn($cfg, $src, $m); } catch (Throwable $e) { nnDel($cfg, 'source'); $conn = null; } catch (Exception $e) { nnDel($cfg, 'source'); $conn = null; }
            }
        }
        if ($conn === null) {
            $f = false;
            if ($boot === null) { $st = nnRead($cfg, 'boot', $f); if ($f && strlen($st) === 8) $boot = $st; else { $boot = nnRand(8); nnWrite($cfg, 'boot', $boot, 0); } }
            return nnPack($cfg, $req['mode'], 0x31, $req, "NNBS\x04\x04" . chr($cfg['caps']) . "\x00" . pack('NN', 0, 262144) . $boot);
        }
        return %NN_CHUNK_OP_RETURN%;
    }
//@@NN_END
    if (strlen($p) < 56) return nnErr($cfg, $req, 'chunk_invalid');
    if ($op === 1) return nnStageChunk($cfg, $req, $p);
    if ($op === 2) return nnStageInline($cfg, $req, $p, $isBody);
    return nnErr($cfg, $req, 'chunk_invalid');
}
}
`

func phpBootstrapFor(needReqChunk, needRespPull bool) string {
	source := renderBootstrapTemplate(phpBootstrapBase, needReqChunk, needRespPull)
	if needReqChunk || needRespPull {
		condition := "$op === 3 || $op === 4"
		result := "$op === 4 ? nnPullResp($cfg, $req, $p) : nnFrameChunk($cfg, $req, $p, $conn)"
		if needReqChunk && !needRespPull {
			condition = "$op === 3"
			result = "nnFrameChunk($cfg, $req, $p, $conn)"
		} else if !needReqChunk && needRespPull {
			condition = "$op === 4"
			result = "nnPullResp($cfg, $req, $p)"
		}
		source = strings.Replace(source, "%NN_CHUNK_OP_COND%", condition, 1)
		source = strings.Replace(source, "%NN_CHUNK_OP_RETURN%", result, 1)
	}
	return source
}

func phpHTTPAdapter(tp traffic.TrafficProfile) string {
	var out strings.Builder
	reqCT := canonicalMediaType(tp.Request.ContentType)
	out.WriteString(`$gate = strcasecmp(isset($_SERVER['REQUEST_METHOD']) ? $_SERVER['REQUEST_METHOD'] : 'GET', $cfg['method']) === 0;
`)
	if reqCT != "" || len(tp.Request.Match) > 0 {
		out.WriteString("$rawCT = isset($_SERVER['CONTENT_TYPE']) ? $_SERVER['CONTENT_TYPE'] : '';\n")
	}
	if reqCT != "" {
		out.WriteString(`if ($gate) {
    $parts = explode(';', $rawCT, 2);
    $gate = strtolower(trim($parts[0])) === $cfg['content_type'];
}
`)
	}
	if len(tp.Request.Match) > 0 && !phpStaticHeaderMatches(tp) {
		out.WriteString(`$matchValue = function ($actual, $op, $exp) {
if ($op === 'exists') return is_string($actual) && $actual !== '';
if (!is_string($actual)) return false;
if ($op === 'exact') return $actual === $exp;
if ($op === 'prefix') return $exp === '' || strpos($actual, $exp) === 0;
if ($op === 'contains') return $exp === '' || strpos($actual, $exp) !== false;
return false;
};
`)
	}
	needPairs := tp.Request.Carrier.Type == traffic.CarrierCookie || tp.Request.Carrier.Type == traffic.CarrierQuery
	for _, location := range phpMatchLocations(tp) {
		if location == "query" || location == "cookie" {
			needPairs = true
		}
	}
	if needPairs {
		out.WriteString(`$pairs = function ($raw, $sep) {
$res = array();
foreach (explode($sep, (string) $raw) as $part) {
$pos = strpos($part, '=');
$k = urldecode($pos === false ? $part : substr($part, 0, $pos));
if ($k !== '') $res[$k] = urldecode($pos === false ? '' : substr($part, $pos + 1));
}
return $res;
};
`)
	}
	needHeader := tp.Request.Carrier.Type == traffic.CarrierHeader
	for _, rule := range tp.Request.Match {
		if rule.Location == "header" {
			needHeader = true
		}
	}
	if needHeader {
		out.WriteString(`$header = function ($name) {
$k = 'HTTP_' . strtoupper(str_replace('-', '_', $name));
if (isset($_SERVER[$k])) return (string) $_SERVER[$k];
return strtolower($name) === 'content-type' && isset($_SERVER['CONTENT_TYPE']) ? (string) $_SERVER['CONTENT_TYPE'] : '';
};
`)
	}
	if phpStaticHeaderMatches(tp) {
		for _, rule := range tp.Request.Match {
			fmt.Fprintf(&out, "if ($gate) $gate = $header(%s) === %s;\n", QuotePHPString(rule.Name), QuotePHPString(rule.Value))
		}
	}
	if len(tp.Request.Match) > 0 && !phpStaticHeaderMatches(tp) {
		out.WriteString(`if ($gate) foreach ($cfg['match'] as $rule) {
    $actual = '';
`)
		for _, location := range phpMatchLocations(tp) {
			fmt.Fprintf(&out, "if ($rule[0] === '%s') $actual = ", location)
			switch location {
			case "header":
				out.WriteString("$header($rule[1]);\n")
			case "query":
				out.WriteString("isset($pairs(isset($_SERVER['QUERY_STRING']) ? $_SERVER['QUERY_STRING'] : '', '&')[$rule[1]]) ? $pairs($_SERVER['QUERY_STRING'], '&')[$rule[1]] : '';\n")
			case "cookie":
				out.WriteString("isset($pairs(isset($_SERVER['HTTP_COOKIE']) ? str_replace('; ', '&', $_SERVER['HTTP_COOKIE']) : '', '&')[$rule[1]]) ? $pairs(str_replace('; ', '&', $_SERVER['HTTP_COOKIE']), '&')[$rule[1]] : '';\n")
			case "content_type":
				out.WriteString("$rawCT;\n")
			case "path":
				out.WriteString("isset($_SERVER['REQUEST_URI']) ? parse_url($_SERVER['REQUEST_URI'], PHP_URL_PATH) : '/';\n")
			}
		}
		out.WriteString("if (!$matchValue($actual, $rule[2], $rule[3])) { $gate = false; break; }\n}\n")
	}
	out.WriteString("$carrier = null;\n")
	body := traffic.IsBodyCarrier(tp.Request.Carrier.Type)
	fmt.Fprintf(&out, "$isBody = %s;\n", boolLiteral(body))
	if body && tp.Request.Carrier.Type != traffic.CarrierMultipartField && tp.Request.Carrier.Type != traffic.CarrierFormField {
		out.WriteString(`$body = '';
$cl = isset($_SERVER['CONTENT_LENGTH']) ? trim((string) $_SERVER['CONTENT_LENGTH']) : '';
if ($gate && ($cl === '' || (is_numeric($cl) && (int) $cl <= $cfg['max_req']))) {
    $st = @fopen('php://input', 'rb');
    if (is_resource($st)) {
        while (!feof($st)) {
            $chunk = fread($st, 8192);
            if ($chunk === false) { $body = null; break; }
            if ($chunk === '') break;
            $body .= $chunk;
            if (strlen($body) > $cfg['max_req']) { $body = null; break; }
        }
        fclose($st);
    }
}
`)
	}
	switch tp.Request.Carrier.Type {
	case traffic.CarrierRawBody:
		out.WriteString("$carrier = $body;\n")
	case traffic.CarrierTemplate:
		out.WriteString(`if (is_string($body)) {
    $s = 0;
    if ($cfg['left'] !== '') {
        $p = strpos($body, $cfg['left']);
        if ($p !== false) $s = $p + strlen($cfg['left']);
        else $body = null;
    }
    if (is_string($body)) {
        $e = $cfg['right'] === '' ? strlen($body) : strpos($body, $cfg['right'], $s);
        if ($e !== false) $carrier = substr($body, $s, $e - $s);
    }
}
`)
	case traffic.CarrierFormField:
		out.WriteString("if ($gate && isset($_POST[$cfg['field']]) && is_string($_POST[$cfg['field']]) && (!isset($_SERVER['CONTENT_LENGTH']) || trim((string) $_SERVER['CONTENT_LENGTH']) === '' || (is_numeric($_SERVER['CONTENT_LENGTH']) && (int) $_SERVER['CONTENT_LENGTH'] <= $cfg['max_req']))) $carrier = $_POST[$cfg['field']];\n")
	case traffic.CarrierMultipartField:
		out.WriteString(`$f = $cfg['field'];
if ($gate && isset($_FILES[$f]['tmp_name']) && (!isset($_FILES[$f]['error']) || (int) $_FILES[$f]['error'] === UPLOAD_ERR_OK)) $carrier = @file_get_contents($_FILES[$f]['tmp_name']);
elseif ($gate && isset($_POST[$f]) && is_string($_POST[$f])) $carrier = $_POST[$f];
`)
	case traffic.CarrierHeader:
		out.WriteString("if ($gate) $carrier = $header($cfg['field']);\n")
	case traffic.CarrierCookie:
		out.WriteString("if ($gate) { $cp = $pairs(isset($_SERVER['HTTP_COOKIE']) ? str_replace('; ', '&', $_SERVER['HTTP_COOKIE']) : '', '&'); if (isset($cp[$cfg['field']])) $carrier = $cp[$cfg['field']]; }\n")
	case traffic.CarrierQuery:
		out.WriteString("if ($gate) { $qp = $pairs(isset($_SERVER['QUERY_STRING']) ? $_SERVER['QUERY_STRING'] : '', '&'); if (isset($qp[$cfg['field']])) $carrier = $qp[$cfg['field']]; }\n")
	}
	out.WriteString("if ($gate && is_string($carrier) && strlen($carrier) <= $cfg['max_req']) {\n")
	switch tp.Request.Encoding {
	case traffic.EncodingRaw:
		out.WriteString("$wire = $carrier;\n")
	case traffic.EncodingHex:
		out.WriteString("$carrier = trim($carrier);\n$wire = strlen($carrier) % 2 === 0 && preg_match('/^[0-9a-fA-F]+$/', $carrier) ? pack('H*', $carrier) : null;\n")
	case traffic.EncodingBase64, traffic.EncodingBase64URL:
		out.WriteString("$carrier = trim($carrier);\n")
		if tp.Request.Encoding == traffic.EncodingBase64URL {
			out.WriteString("$carrier = strtr($carrier, '-_', '+/');\n$carrier .= str_repeat('=', (4 - strlen($carrier) % 4) % 4);\n")
		}
		out.WriteString("$wire = base64_decode($carrier, true);\n")
	}
	out.WriteString(`if (is_string($wire) && strlen($wire) >= 64 && strlen($wire) <= 1048640) {
    $lvl = ob_get_level();
    ob_start();
    set_error_handler(function () { return true; });
    try { $out = nooneBootstrapRequest($cfg, $wire, $isBody); }
    catch (Throwable $e) { $out = null; }
    catch (Exception $e) { $out = null; }
    restore_error_handler();
    while (ob_get_level() > $lvl && @ob_end_clean()) {}
    if (is_string($out)) {
        @ini_set('display_errors', '0');
        @ini_set('zlib.output_compression', '0');
        while (ob_get_level() > 0 && @ob_end_clean()) {}
`)
	phpEncExpr := "$out"
	switch tp.Response.Encoding {
	case traffic.EncodingRaw:
		phpEncExpr = "$out"
	case traffic.EncodingHex:
		phpEncExpr = "bin2hex($out)"
	case traffic.EncodingBase64:
		phpEncExpr = "base64_encode($out)"
	case traffic.EncodingBase64URL:
		phpEncExpr = "rtrim(strtr(base64_encode($out), '+/', '-_'), '=')"
	}
	fmt.Fprintf(&out, "$enc = %s;\n", phpEncExpr)
	if tp.Response.Carrier.Type == traffic.CarrierHeader || tp.Response.Carrier.Type == traffic.CarrierCookie {
		fmt.Fprintf(&out, "if (strlen($enc) > 4096 && (ord($out[3]) & 0x20) === 0 && ($cfg['caps'] & 3) !== 0) { $stashed = nnStashResp($cfg, $out); if (is_string($stashed)) { $out = $stashed; $enc = %s; } }\n", phpEncExpr)
		out.WriteString("if (strlen($enc) > 4096) { header('HTTP/1.1 500 Internal Server Error', true, 500); exit; }\n")
	}
	out.WriteString(`if (function_exists('http_response_code')) http_response_code($cfg['status']);
else header('HTTP/1.1 ' . $cfg['status'], true, $cfg['status']);
`)
	if !hasCacheControlHeader(tp.Response.Headers) {
		out.WriteString("header('Cache-Control: no-store');\n")
	}
	if len(tp.Response.Headers) > 0 {
		out.WriteString("foreach ($cfg['headers'] as $h) header($h[0] . ': ' . $h[1]);\n")
	}
	if tp.Response.ContentType != "" {
		fmt.Fprintf(&out, "header('Content-Type: ' . %s);\n", QuotePHPString(tp.Response.ContentType))
	}
	out.WriteString("$rb = '';\n")
	switch tp.Response.Carrier.Type {
	case traffic.CarrierRawBody:
		out.WriteString("$rb = $enc;\n")
	case traffic.CarrierTemplate:
		out.WriteString("$rb = $cfg['prefix'] . $enc . $cfg['suffix'];\n")
	case traffic.CarrierHeader:
		out.WriteString("header($cfg['resp_field'] . ': ' . $enc);\n")
	case traffic.CarrierCookie:
		out.WriteString("header('Set-Cookie: ' . $cfg['resp_field'] . '=' . $enc . '; Path=/; HttpOnly', false);\n")
	}
	out.WriteString("header('Content-Length: ' . strlen($rb));\necho $rb;\nexit;\n}\n}\n}\n")
	return out.String()
}

func phpStaticHeaderMatches(tp traffic.TrafficProfile) bool {
	if len(tp.Request.Match) == 0 {
		return false
	}
	for _, rule := range tp.Request.Match {
		if rule.Location != "header" || rule.Op != "exact" {
			return false
		}
	}
	return true
}

func phpMatchLocations(tp traffic.TrafficProfile) []string {
	seen := make(map[string]bool)
	var locations []string
	for _, rule := range tp.Request.Match {
		location := strings.ToLower(strings.TrimSpace(rule.Location))
		if !seen[location] {
			seen[location] = true
			locations = append(locations, location)
		}
	}
	return locations
}
