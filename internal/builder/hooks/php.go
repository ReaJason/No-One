package hooks

import (
	"fmt"
	"strings"

	"noone/internal/comm/traffic"
)

func GeneratePHPWithTrafficProfile(pskHex, siteBaseIDHex string, prependMode bool, tp traffic.TrafficProfile) *BuildResult {
	respPrefix, respSuffix := splitResponseTemplate(tp.Response)
	var rules strings.Builder
	rules.WriteString("array(")
	for index, rule := range tp.Request.Match {
		if phpStaticHeaderMatches(tp) {
			break
		}
		if index > 0 {
			rules.WriteString(", ")
		}
		fmt.Fprintf(&rules, "array(%s, %s, %s, %s)", QuotePHPString(strings.ToLower(strings.TrimSpace(rule.Location))), QuotePHPString(rule.Name), QuotePHPString(strings.ToLower(strings.TrimSpace(rule.Op))), QuotePHPString(rule.Value))
	}
	rules.WriteByte(')')
	var responseHeaders strings.Builder
	responseHeaders.WriteString("array(")
	for index, pair := range sortedHeaderPairs(tp.Response.Headers) {
		if index > 0 {
			responseHeaders.WriteString(", ")
		}
		fmt.Fprintf(&responseHeaders, "array(%s, %s)", QuotePHPString(pair[0]), QuotePHPString(pair[1]))
	}
	responseHeaders.WriteByte(')')
	configuration := fmt.Sprintf(`<?php
call_user_func(function () {
$cfg = array(
    'psk' => pack('H*', %s),
    'site' => pack('H*', %s),
    'method' => %s,
    'content_type' => %s,
    'match' => %s,
    'left' => %s, 'right' => %s, 'field' => %s,
    'max_req' => %d, 'status' => %d, 'resp_ct' => %s,
    'headers' => %s, 'has_cc' => %s, 'resp_field' => %s,
    'prefix' => %s, 'suffix' => %s
);
`, QuotePHPString(pskHex), QuotePHPString(siteBaseIDHex), QuotePHPString(tp.Request.Method), QuotePHPString(canonicalMediaType(tp.Request.ContentType)), rules.String(), QuotePHPString(tp.Request.Carrier.LeftAnchor), QuotePHPString(tp.Request.Carrier.RightAnchor), QuotePHPString(tp.Request.Carrier.FieldName), tp.MaxEncodedRequestBytes(), tp.Response.StatusCode, QuotePHPString(tp.Response.ContentType), responseHeaders.String(), boolLiteral(hasCacheControlHeader(tp.Response.Headers)), QuotePHPString(tp.Response.Carrier.FieldName), QuotePHPString(respPrefix), QuotePHPString(respSuffix))

	tail := fmt.Sprintf(`if (basename(__FILE__) === basename(isset($_SERVER['SCRIPT_FILENAME']) ? $_SERVER['SCRIPT_FILENAME'] : '')) {
    if (function_exists('http_response_code')) http_response_code(%d);
    else header('HTTP/1.1 %d', true, %d);
    if (%s !== '') header('Content-Type: ' . %s);
    echo %s;
}
`, tp.Response.FallbackStatus, tp.Response.FallbackStatus, tp.Response.FallbackStatus, QuotePHPString(tp.Response.FallbackContentType), QuotePHPString(tp.Response.FallbackContentType), QuotePHPString(tp.Response.FallbackBody))
	filename := "noone.php"
	profile := "standalone"
	if prependMode {
		tail = "// unmatched prepend request: fall through to host app\n"
		filename = "noone-prepend.php"
		profile = "prepend"
	}
	content := phpTemplateWhitespace(configuration + phpBootstrapTemplate + phpHTTPAdapter(tp) + tail + "});\n")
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

const phpBootstrapTemplate = `
$cfg['prk'] = hash_hmac('sha256', $cfg['psk'], $cfg['site'], true);
$cfg['magic'] = substr(hash_hmac('sha256', "nnep2/magic\x01", $cfg['prk'], true), 0, 2);
$cfg['decrypt'] = hash_hmac('sha256', "nnep2/c2e/enc\x01", $cfg['prk'], true);
$cfg['verify'] = hash_hmac('sha256', "nnep2/c2e/mac\x01", $cfg['prk'], true);
$cfg['encrypt'] = hash_hmac('sha256', "nnep2/e2c/enc\x01", $cfg['prk'], true);
$cfg['sign'] = hash_hmac('sha256', "nnep2/e2c/mac\x01", $cfg['prk'], true);
$cfg['tag'] = substr(hash_hmac('sha256', 'php-slot', $cfg['prk']), 0, 16);
$cfg['mem'] = '';
if (function_exists('apcu_store') && (!function_exists('apcu_enabled') || apcu_enabled())) $cfg['mem'] = 'apcu';
elseif (function_exists('apc_store')) $cfg['mem'] = 'apc';
$cfg['temp'] = rtrim(sys_get_temp_dir(), DIRECTORY_SEPARATOR);
$cfg['disk'] = $cfg['temp'] !== '' && @is_dir($cfg['temp']) && @is_writable($cfg['temp']);
$cfg['caps'] = $cfg['mem'] !== '' ? 1 : ($cfg['disk'] ? 2 : 0);
if (function_exists('gzdecode')) $cfg['caps'] |= 4;
$cfg['resident'] = extension_loaded('swoole') || extension_loaded('openswoole') || getenv('RR_MODE');

if (!function_exists('nooneBootstrapRequest')) {
function nooneRandomBytes($len) {
    $res = @file_get_contents('/dev/urandom', false, null, 0, $len);
    if (is_string($res) && strlen($res) === $len) return $res;
    if (function_exists('openssl_random_pseudo_bytes')) {
        $strong = false;
        $res = openssl_random_pseudo_bytes($len, $strong);
        if (is_string($res) && strlen($res) === $len && $strong) return $res;
    }
    throw new RuntimeException('secure random source unavailable');
}

function nooneSameBytes($left, $right) {
    if (!is_string($left) || !is_string($right) || strlen($left) !== strlen($right)) return false;
    $diff = 0;
    for ($i = 0; $i < strlen($left); $i++) $diff |= ord($left[$i]) ^ ord($right[$i]);
    return $diff === 0;
}

function nooneReadUint32($bytes, $off) {
    $v = unpack('Nnum', substr($bytes, $off, 4));
    return (float) sprintf('%u', $v['num']);
}

function nooneAddUint32($left, $right) {
    $lo = ($left & 0xffff) + ($right & 0xffff);
    $hi = (($left >> 16) & 0xffff) + (($right >> 16) & 0xffff) + ($lo >> 16);
    return (($hi & 0xffff) << 16) | ($lo & 0xffff);
}

function nooneRotateLeft($val, $cnt) {
    return (($val << $cnt) & 0xffffffff) | (($val >> (32 - $cnt)) & ((1 << $cnt) - 1));
}

function nooneQuarterRound(&$w, $a, $b, $c, $d) {
    $w[$a] = nooneAddUint32($w[$a], $w[$b]); $w[$d] = nooneRotateLeft($w[$d] ^ $w[$a], 16);
    $w[$c] = nooneAddUint32($w[$c], $w[$d]); $w[$b] = nooneRotateLeft($w[$b] ^ $w[$c], 12);
    $w[$a] = nooneAddUint32($w[$a], $w[$b]); $w[$d] = nooneRotateLeft($w[$d] ^ $w[$a], 8);
    $w[$c] = nooneAddUint32($w[$c], $w[$d]); $w[$b] = nooneRotateLeft($w[$b] ^ $w[$c], 7);
}

function nooneChaCha20Xor($key, $ctr, $nonce, $src) {
    $kw = array_values(unpack('V8', $key));
    $nw = array_values(unpack('V3', $nonce));
    $st = array(0x61707865, 0x3320646e, 0x79622d32, 0x6b206574,
        $kw[0], $kw[1], $kw[2], $kw[3], $kw[4], $kw[5], $kw[6], $kw[7], 0, $nw[0], $nw[1], $nw[2]);
    $out = '';
    for ($off = 0; $off < strlen($src); $off += 64) {
        $st[12] = $ctr++ & 0xffffffff;
        $w = $st;
        for ($r = 0; $r < 10; $r++) {
            nooneQuarterRound($w, 0, 4, 8, 12); nooneQuarterRound($w, 1, 5, 9, 13);
            nooneQuarterRound($w, 2, 6, 10, 14); nooneQuarterRound($w, 3, 7, 11, 15);
            nooneQuarterRound($w, 0, 5, 10, 15); nooneQuarterRound($w, 1, 6, 11, 12);
            nooneQuarterRound($w, 2, 7, 8, 13); nooneQuarterRound($w, 3, 4, 9, 14);
        }
        $blk = '';
        for ($i = 0; $i < 16; $i++) $blk .= pack('V', nooneAddUint32($w[$i], $st[$i]));
        $part = substr($src, $off, 64);
        $out .= $part ^ substr($blk, 0, strlen($part));
    }
    return $out;
}

function nooneMemoryKey($cfg, $slot) { return 'nn:' . $cfg['tag'] . ':' . $slot; }

function nooneCachePath($cfg, $slot) {
    return $cfg['temp'] . DIRECTORY_SEPARATOR . '.nn_' . $cfg['tag'] . '_' . $slot;
}

function nooneMemoryFetch($cfg, $slot, &$found) {
    return call_user_func_array($cfg['mem'] . '_fetch', array(nooneMemoryKey($cfg, $slot), &$found));
}

function nooneReadState($cfg, $slot, &$found) {
    $found = false;
    if ($cfg['mem'] !== '') {
        $val = nooneMemoryFetch($cfg, $slot, $found);
        return $found && is_string($val) ? $val : null;
    }
    if (!$cfg['disk']) return null;
    $path = nooneCachePath($cfg, $slot);
    if (!@is_file($path) || @is_link($path)) return null;
    $stored = @file_get_contents($path);
    if (!is_string($stored) || strlen($stored) < 28) return null;
    $body = substr($stored, 0, -16);
    if (!nooneSameBytes(substr(hash_hmac('sha256', $body, $cfg['sign'], true), 0, 16), substr($stored, -16))) return null;
    $found = true;
    return nooneChaCha20Xor($cfg['encrypt'], 1, substr($body, 0, 12), substr($body, 12));
}

function nooneWriteState($cfg, $slot, $plain, $ttl) {
    if ($cfg['mem'] !== '') {
        return call_user_func($cfg['mem'] . '_store', nooneMemoryKey($cfg, $slot), $plain, $ttl);
    }
    if (!$cfg['disk']) return false;
    $nonce = nooneRandomBytes(12);
    $body = $nonce . nooneChaCha20Xor($cfg['encrypt'], 1, $nonce, $plain);
    $stored = $body . substr(hash_hmac('sha256', $body, $cfg['sign'], true), 0, 16);
    $tmp = @tempnam($cfg['temp'], '.nt');
    if ($tmp === false) return false;
    @chmod($tmp, 0600);
    $written = @file_put_contents($tmp, $stored, LOCK_EX);
    $ok = $written === strlen($stored) && @rename($tmp, nooneCachePath($cfg, $slot));
    if (!$ok) @unlink($tmp);
    return $ok;
}

function nooneDeleteState($cfg, $slot) {
    if ($cfg['mem'] !== '') call_user_func($cfg['mem'] . '_delete', nooneMemoryKey($cfg, $slot));
    elseif ($cfg['disk']) @unlink(nooneCachePath($cfg, $slot));
}

function nooneAcceptBootstrapNonce($cfg, $nonce) {
    if (($cfg['caps'] & 3) === 0) return true;
    $lock = null;
    if ($cfg['mem'] === '' && $cfg['disk']) {
        $lock = @fopen(nooneCachePath($cfg, 'lock'), 'c');
        if ($lock === false) return false;
        if (!@flock($lock, LOCK_EX)) {
            fclose($lock);
            return false;
        }
    }
    $found = false;
    $enc = nooneReadState($cfg, 'replay', $found);
    $ring = $found ? json_decode($enc, true) : array();
    if (!is_array($ring)) $ring = array();
    $key = bin2hex($nonce);
    $now = time();
    foreach ($ring as $old => $ts) if (!is_int($ts) || $now - $ts > 240) unset($ring[$old]);
    $ok = !isset($ring[$key]);
    if ($ok) {
        if (count($ring) >= 256) {
            asort($ring, SORT_NUMERIC);
            $oldest = array_keys($ring);
            unset($ring[$oldest[0]]);
        }
        $ring[$key] = $now;
        $ok = nooneWriteState($cfg, 'replay', json_encode($ring), 300);
    }
    if (is_resource($lock)) {
        flock($lock, LOCK_UN);
        fclose($lock);
    }
    return $ok;
}

function noonePackBootstrap($cfg, $mode, $flags, $req, $plain) {
    $nonce = pack('N', time()) . nooneRandomBytes(8);
    $hdr = $cfg['magic'] . chr(32 | $mode) . chr($flags | 1) . $cfg['site'] . $req['worker'] . $nonce . $req['trace'] . pack('NN', 0, strlen($plain));
    $body = $hdr . nooneChaCha20Xor($cfg['encrypt'], 1, $nonce, $plain);
    return $body . substr(hash_hmac('sha256', $body, $cfg['sign'], true), 0, 16);
}

function nooneVerifyBootstrap($cfg, $wire) {
    $len = strlen($wire);
    if ($len < 72 || $len > 1048648 || substr($wire, 0, 2) !== $cfg['magic']) return null;
    $vm = ord($wire[2]);
    $plen = nooneReadUint32($wire, 52);
    if (($vm >> 4) !== 2 || ($vm & 15) > 7 || (ord($wire[3]) & 1) !== 0 || substr($wire, 4, 12) !== $cfg['site']) return null;
    if ($plen != $len - 72 || nooneReadUint32($wire, 48) != 0 || abs(time() - nooneReadUint32($wire, 20)) > 120) return null;
    $body = substr($wire, 0, -16);
    $tag = substr(hash_hmac('sha256', $body, $cfg['verify'], true), 0, 16);
    if (!nooneSameBytes($tag, substr($wire, -16))) return null;
    return array('mode' => $vm & 15, 'flags' => ord($wire[3]), 'worker' => substr($wire, 16, 4), 'nonce' => substr($wire, 20, 12), 'trace' => substr($wire, 32, 16), 'len' => (int) $plen);
}

function nooneConnectorInstance($cfg, $src, $mode) {
    if (!class_exists('NoOneConnector', false)) {
        try {
            eval($src);
        } catch (Throwable $e) {
            throw new RuntimeException('connector load failed');
        } catch (Exception $e) {
            throw new RuntimeException('connector load failed');
        }
    }
    return new NoOneConnector($cfg['psk'], $cfg['site'], 0, null, $mode);
}

function nooneCacheMode($cfg) {
    if ($cfg['mem'] !== '') return $cfg['mem'];
    return $cfg['resident'] ? 'process_mem' : 'ephemeral';
}

function nooneStageError($cfg, $req, $code) {
    return noonePackBootstrap($cfg, 0, 0x31, $req, "NNBS\x01\xff" . $code);
}

function nooneUnpackConnector($cfg, $data, $gz, $digest) {
    if ($gz) {
        if (($cfg['caps'] & 4) === 0) return null;
        $data = @gzdecode($data, 262145);
        if (!is_string($data) || strlen($data) > 262144) return null;
    }
    return strlen($data) <= 262144 && nooneSameBytes(hash('sha256', $data, true), $digest) ? $data : null;
}

function nooneStageChunk($cfg, $req, $plain) {
    if (($cfg['caps'] & 3) === 0 || strlen($plain) < 56 || ord($plain[7]) !== 0) return nooneStageError($cfg, $req, 'chunk_invalid');
    $staged = false;
    nooneReadState($cfg, 'source', $staged);
    if ($staged) return noonePackBootstrap($cfg, 0, 0x21, $req, "NNBS\x01\x01\x00\x00");
    $idx = ord($plain[16]) * 256 + ord($plain[17]);
    $total = ord($plain[18]) * 256 + ord($plain[19]);
    $decl = nooneReadUint32($plain, 20);
    if ($total < 1 || $total > 64 || $idx >= $total || $decl > 262144 || strlen($plain) === 56) return nooneStageError($cfg, $req, 'chunk_invalid');
    if ($decl != strlen($plain) - 56 && $total === 1) return nooneStageError($cfg, $req, 'chunk_invalid');
    if ($idx === 0 && $cfg['disk'] && $cfg['mem'] === '') {
        $active = glob(nooneCachePath($cfg, 'transfer_*'));
        if (is_array($active)) foreach ($active as $p) if (@filemtime($p) < time() - 60) @unlink($p);
    }
    $slot = 'transfer_' . bin2hex(substr($plain, 8, 8));
    if ($idx === 0 && $cfg['mem'] !== '') {
        $active = nooneMemoryFetch($cfg, 'active', $found);
        $active = $found ? explode(',', $active) : array();
        if (count($active) >= 4 && !in_array($slot, $active, true)) return nooneStageError($cfg, $req, 'too_many_transfers');
        if (!in_array($slot, $active, true)) $active[] = $slot;
        nooneWriteState($cfg, 'active', implode(',', $active), 90);
    }
    if ($idx === 0 && $cfg['mem'] === '' && $cfg['disk']) {
        $active = glob(nooneCachePath($cfg, 'transfer_*'));
        if (is_array($active) && count($active) >= 4) return nooneStageError($cfg, $req, 'too_many_transfers');
    }
    $found = false;
    $hdr = $idx === 0 ? pack('nn', 0, $total) . pack('N', $decl) . chr(ord($plain[6])) . substr($plain, 24, 32) : nooneReadState($cfg, $slot, $found);
    if (!is_string($hdr) || strlen($hdr) < 41 || ord($hdr[0]) * 256 + ord($hdr[1]) != $idx || ord($hdr[2]) * 256 + ord($hdr[3]) != $total || nooneReadUint32($hdr, 4) != $decl || ord($hdr[8]) !== ord($plain[6]) || substr($hdr, 9, 32) !== substr($plain, 24, 32)) {
        nooneDeleteState($cfg, $slot);
        return nooneStageError($cfg, $req, 'chunk_invalid');
    }
    $data = ($idx === 0 ? '' : substr($hdr, 41)) . substr($plain, 56);
    if (strlen($data) > $decl) {
        nooneDeleteState($cfg, $slot);
        return nooneStageError($cfg, $req, 'chunk_invalid');
    }
    if ($idx + 1 < $total) {
        $state = pack('n', $idx + 1) . substr($hdr, 2, 39) . $data;
        if (!nooneWriteState($cfg, $slot, $state, 90)) return nooneStageError($cfg, $req, 'storage_failed');
        return noonePackBootstrap($cfg, 0, 0x21, $req, "NNBS\x01\x00" . pack('n', $idx + 1));
    }
    nooneDeleteState($cfg, $slot);
    if (strlen($data) != $decl) return nooneStageError($cfg, $req, 'chunk_invalid');
    $src = nooneUnpackConnector($cfg, $data, ord($hdr[8]) === 1, substr($hdr, 9, 32));
    if ($src === null) return nooneStageError($cfg, $req, 'digest_mismatch');
    try {
        nooneConnectorInstance($cfg, $src, nooneCacheMode($cfg));
        nooneReadState($cfg, 'source', $found);
        if (!$found && !nooneWriteState($cfg, 'source', $src, 0)) return nooneStageError($cfg, $req, 'storage_failed');
    } catch (Throwable $e) {
        return nooneStageError($cfg, $req, 'load_failed');
    } catch (Exception $e) {
        return nooneStageError($cfg, $req, 'load_failed');
    }
    return noonePackBootstrap($cfg, 0, 0x21, $req, "NNBS\x01\x01\x00\x00");
}

function nooneStageInline($cfg, $req, $plain, $isBody) {
    if (($cfg['caps'] & 3) !== 0 || !$isBody || strlen($plain) < 60 || ord($plain[7]) !== 0 || ord($plain[16]) !== 0 || ord($plain[17]) !== 0 || ord($plain[18]) !== 0 || ord($plain[19]) !== 1) return nooneStageError($cfg, $req, 'inline_unavailable');
    $len = nooneReadUint32($plain, 56);
    if ($len > strlen($plain) - 60 || $len > 262144 || nooneReadUint32($plain, 20) != $len) return nooneStageError($cfg, $req, 'chunk_invalid');
    $src = nooneUnpackConnector($cfg, substr($plain, 60, $len), ord($plain[6]) === 1, substr($plain, 24, 32));
    if ($src === null) return nooneStageError($cfg, $req, 'digest_mismatch');
    $inner = substr($plain, 60 + $len);
    if (strlen($inner) < 72 || strlen($inner) > 1048648) return nooneStageError($cfg, $req, 'chunk_invalid');
    try {
        $conn = nooneConnectorInstance($cfg, $src, 'ephemeral');
        return $conn->handleInboundFrame($inner, time());
    } catch (Throwable $e) {
        return nooneStageError($cfg, $req, 'load_failed');
    } catch (Exception $e) {
        return nooneStageError($cfg, $req, 'load_failed');
    }
}

function nooneBootID($cfg) {
    static $boot = null;
    if ($boot !== null) return $boot;
    $found = false;
    $stored = nooneReadState($cfg, 'boot', $found);
    if ($found && strlen($stored) === 8) $boot = $stored;
    else {
        $boot = nooneRandomBytes(8);
        nooneWriteState($cfg, 'boot', $boot, 0);
    }
    return $boot;
}

function nooneBootstrapRequest($cfg, $wire, $isBody) {
    static $conn = null;
    if ($conn !== null && (ord($wire[3]) & 0x20) === 0) return $conn->handleInboundFrame($wire, time());
    $req = nooneVerifyBootstrap($cfg, $wire);
    if ($req === null) return null;
    if (($req['flags'] & 0x20) === 0) {
        $found = false;
        $src = nooneReadState($cfg, 'source', $found);
        if ($found && is_string($src)) {
            try {
                $conn = nooneConnectorInstance($cfg, $src, nooneCacheMode($cfg));
                return $conn->handleInboundFrame($wire, time());
            } catch (Throwable $e) {
                nooneDeleteState($cfg, 'source');
            } catch (Exception $e) {
                nooneDeleteState($cfg, 'source');
            }
        }
        if (!nooneAcceptBootstrapNonce($cfg, $req['nonce'])) return null;
        $ch = "NNBS\x01" . chr(4) . chr($cfg['caps']) . "\x00" . pack('NN', 0, 262144) . nooneBootID($cfg);
        return noonePackBootstrap($cfg, $req['mode'], 0x31, $req, $ch);
    }
    if (!nooneAcceptBootstrapNonce($cfg, $req['nonce'])) return null;
    $plain = nooneChaCha20Xor($cfg['decrypt'], 1, $req['nonce'], substr($wire, 56, $req['len']));
    if (strlen($plain) < 56 || substr($plain, 0, 5) !== "NNBS\x01") return nooneStageError($cfg, $req, 'chunk_invalid');
    $op = ord($plain[5]);
    if ($op === 1) return nooneStageChunk($cfg, $req, $plain);
    if ($op === 2) return nooneStageInline($cfg, $req, $plain, $isBody);
    return nooneStageError($cfg, $req, 'chunk_invalid');
}
}

`

func phpHTTPAdapter(tp traffic.TrafficProfile) string {
	var out strings.Builder
	out.WriteString(`$rawCT = isset($_SERVER['CONTENT_TYPE']) ? $_SERVER['CONTENT_TYPE'] : '';
$gate = strcasecmp(isset($_SERVER['REQUEST_METHOD']) ? $_SERVER['REQUEST_METHOD'] : 'GET', $cfg['method']) === 0;
if ($gate && $cfg['content_type'] !== '') {
    $parts = explode(';', $rawCT, 2);
    $gate = strtolower(trim($parts[0])) === $cfg['content_type'];
}
`)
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
if ($gate && isset($_SERVER['CONTENT_LENGTH']) && is_numeric($_SERVER['CONTENT_LENGTH']) && (int) $_SERVER['CONTENT_LENGTH'] <= $cfg['max_req']) {
    $st = @fopen('php://input', 'rb');
    if (is_resource($st)) {
        while (!feof($st)) $body .= fread($st, 8192);
        fclose($st);
    }
    if (strlen($body) > $cfg['max_req']) $body = null;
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
		out.WriteString("if ($gate && isset($_POST[$cfg['field']]) && is_string($_POST[$cfg['field']]) && (!isset($_SERVER['CONTENT_LENGTH']) || (int) $_SERVER['CONTENT_LENGTH'] <= $cfg['max_req'])) $carrier = $_POST[$cfg['field']];\n")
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
	out.WriteString(`if (is_string($wire) && strlen($wire) >= 72 && strlen($wire) <= 1048648) {
    $lvl = ob_get_level();
    ob_start();
    try { $out = nooneBootstrapRequest($cfg, $wire, $isBody); }
    catch (Throwable $e) { $out = null; }
    catch (Exception $e) { $out = null; }
    while (ob_get_level() > $lvl) ob_end_clean();
    if (is_string($out)) {
`)
	switch tp.Response.Encoding {
	case traffic.EncodingRaw:
		out.WriteString("$enc = $out;\n")
	case traffic.EncodingHex:
		out.WriteString("$enc = bin2hex($out);\n")
	case traffic.EncodingBase64:
		out.WriteString("$enc = base64_encode($out);\n")
	case traffic.EncodingBase64URL:
		out.WriteString("$enc = rtrim(strtr(base64_encode($out), '+/', '-_'), '=');\n")
	}
	if tp.Response.Carrier.Type == traffic.CarrierHeader || tp.Response.Carrier.Type == traffic.CarrierCookie {
		out.WriteString("if (strlen($enc) > 4096) { header('HTTP/1.1 500 Internal Server Error', true, 500); exit; }\n")
	}
	out.WriteString(`if (function_exists('http_response_code')) http_response_code($cfg['status']);
else header('HTTP/1.1 ' . $cfg['status'], true, $cfg['status']);
if (!$cfg['has_cc']) header('Cache-Control: no-store');
foreach ($cfg['headers'] as $h) header($h[0] . ': ' . $h[1]);
if ($cfg['resp_ct'] !== '') header('Content-Type: ' . $cfg['resp_ct']);
$rb = '';
`)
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
