<?php

/**
 * NoOne Archive Pack Plugin (archive.pack v1.1.0) for PHP 5.3 - 8.x.
 * Compresses, inspects, and safely extracts standard PKZIP archives with
 * zero external extensions required (uses ext-zlib when present, STORE fallback).
 */
return function ($pluginAction, $args = array()) {
    if ($pluginAction === 'close') {
        return array();
    }
    if ($pluginAction !== 'exec') {
        throw new InvalidArgumentException('unsupported plugin action: ' . $pluginAction);
    }
    $startMs = (int) round(microtime(true) * 1000);
    if (!is_array($args)) {
        $args = array();
    }
    if (isset($args['options']) && is_array($args['options'])) {
        $args = array_merge($args['options'], $args);
    }

    $argStr = function ($key, $default) use ($args) {
        if (!array_key_exists($key, $args) || $args[$key] === null) {
            return $default;
        }
        $v = $args[$key];
        if (is_object($v) && isset($v->data)) {
            return (string) $v->data;
        }
        if (is_bool($v)) {
            return $v ? '1' : '0';
        }
        if (is_scalar($v)) {
            return (string) $v;
        }
        return $default;
    };

    $errOut = function ($code, $msg) {
        return array(
            'ok' => '0',
            'error_code' => (string) $code,
            'error_message' => (string) $msg,
        );
    };

    $isWindows = (DIRECTORY_SEPARATOR === '\\');

    $parseBoolFlag = function ($raw) {
        $s = strtolower(trim($raw));
        if ($s === '' || $s === '1' || $s === 'true') {
            return 1;
        }
        if ($s === '0' || $s === 'false') {
            return 0;
        }
        return -1;
    };

    $parseLines = function ($raw) {
        $out = array();
        if ($raw === '') {
            return $out;
        }
        $lines = preg_split('/\r\n|\r|\n/', $raw);
        if (!is_array($lines)) {
            return $out;
        }
        foreach ($lines as $line) {
            $t = trim($line);
            if ($t !== '') {
                $out[] = $t;
            }
        }
        return $out;
    };

    $toAbsolutePath = function ($p) use ($isWindows) {
        $p = trim($p);
        if ($p === '') {
            return '';
        }
        $isAbs = false;
        if ($isWindows) {
            if (preg_match('/^[A-Za-z]:[\\\\\/]/', $p) || strpos($p, '\\\\') === 0 || strpos($p, '//') === 0) {
                $isAbs = true;
            }
        } else {
            if (substr($p, 0, 1) === '/') {
                $isAbs = true;
            }
        }
        if (!$isAbs) {
            $cwd = @getcwd();
            if ($cwd === false || $cwd === '') {
                $cwd = '.';
            }
            $p = rtrim($cwd, '/\\') . DIRECTORY_SEPARATOR . $p;
        }
        return $p;
    };

    $normalizeLexical = function ($p) use ($isWindows) {
        $p = str_replace('\\', '/', $p);
        $prefix = '';
        if ($isWindows) {
            if (preg_match('/^([A-Za-z]:)(\/.*)?$/', $p, $m)) {
                $prefix = $m[1] . '/';
                $p = isset($m[2]) ? $m[2] : '';
            } elseif (strpos($p, '//') === 0) {
                $prefix = '//';
                $p = substr($p, 2);
            }
        } else {
            if (substr($p, 0, 1) === '/') {
                $prefix = '/';
                $p = substr($p, 1);
            }
        }
        $parts = explode('/', $p);
        $stack = array();
        foreach ($parts as $part) {
            if ($part === '' || $part === '.') {
                continue;
            }
            if ($part === '..') {
                if (count($stack) > 0) {
                    array_pop($stack);
                }
                continue;
            }
            $stack[] = $part;
        }
        $joined = $prefix . implode('/', $stack);
        if ($joined === '') {
            return $prefix !== '' ? $prefix : '/';
        }
        return $joined;
    };

    $canonicalizeAllowMissing = function ($p) use ($toAbsolutePath, $normalizeLexical) {
        $abs = $normalizeLexical($toAbsolutePath($p));
        $real = @realpath($abs);
        if ($real !== false) {
            return str_replace('\\', '/', $real);
        }
        $tail = array();
        $cur = $abs;
        for ($i = 0; $i < 128; $i++) {
            $parent = dirname($cur);
            if ($parent === $cur || $parent === '' || $parent === '.') {
                break;
            }
            $tail[] = basename($cur);
            $cur = $parent;
            $parentReal = @realpath($cur);
            if ($parentReal !== false) {
                $base = rtrim(str_replace('\\', '/', $parentReal), '/');
                if ($base === '') {
                    $base = '/';
                }
                $tail = array_reverse($tail);
                return ($base === '/' ? '' : $base) . '/' . implode('/', $tail);
            }
        }
        return $abs;
    };

    $effectiveOutputPath = function ($p) use ($toAbsolutePath, $normalizeLexical, $canonicalizeAllowMissing) {
        $abs = $normalizeLexical($toAbsolutePath($p));
        $parent = dirname($abs);
        $name = basename($abs);
        $parentCanon = rtrim($canonicalizeAllowMissing($parent), '/');
        if ($parentCanon === '') {
            return '/' . $name;
        }
        return $parentCanon . '/' . $name;
    };

    $normalizeForCompare = function ($p) use ($isWindows) {
        $n = str_replace('\\', '/', $p);
        if (strlen($n) > 1 && !($isWindows && preg_match('/^[A-Za-z]:\/$/', $n))) {
            $n = rtrim($n, '/');
        }
        return $isWindows ? strtolower($n) : $n;
    };

    $withinOrEqual = function ($candidate, $root) {
        if ($candidate === $root) {
            return true;
        }
        $prefix = (substr($root, -1) === '/') ? $root : ($root . '/');
        return strpos($candidate, $prefix) === 0;
    };

    $withinAny = function ($candidate, $roots) use ($withinOrEqual) {
        foreach ($roots as $root) {
            if ($withinOrEqual($candidate, $root)) {
                return true;
            }
        }
        return false;
    };

    $sanitizeEntryPath = function ($raw) {
        $s = str_replace('\\', '/', $raw);
        while (substr($s, 0, 1) === '/') {
            $s = substr($s, 1);
        }
        $trailingSlash = (substr($s, -1) === '/');
        $trimmed = rtrim($s, '/');
        if ($trimmed === '') {
            return '';
        }
        $segs = explode('/', $trimmed);
        $clean = array();
        foreach ($segs as $seg) {
            if ($seg === '' || $seg === '.' || $seg === '..' || strpos($seg, "\0") !== false) {
                return '';
            }
            $clean[] = $seg;
        }
        $res = implode('/', $clean);
        return $trailingSlash ? ($res . '/') : $res;
    };

    $uniqueLabel = function ($base, &$used) {
        $clean = trim(str_replace(array('\\', '/'), '_', $base));
        if ($clean === '' || $clean === '.' || $clean === '..') {
            $clean = 'root';
        }
        if (!isset($used[$clean])) {
            $used[$clean] = true;
            return $clean;
        }
        $idx = 2;
        while (isset($used[$clean . '_' . $idx])) {
            $idx++;
        }
        $label = $clean . '_' . $idx;
        $used[$label] = true;
        return $label;
    };

    $dosDateTime = function ($mtime) {
        $ts = ($mtime > 0) ? (int) $mtime : time();
        $dt = @getdate($ts);
        if (!is_array($dt) || $dt['year'] < 1980) {
            return array(0, (1 << 5) | 1);
        }
        $year = $dt['year'];
        if ($year > 2107) {
            $year = 2107;
        }
        $dosTime = (($dt['hours'] & 0x1F) << 11) | (($dt['minutes'] & 0x3F) << 5) | (($dt['seconds'] >> 1) & 0x1F);
        $dosDate = ((($year - 1980) & 0x7F) << 9) | (($dt['mon'] & 0x0F) << 5) | ($dt['mday'] & 0x1F);
        return array($dosTime, $dosDate);
    };

    // -------------------- argument validation (no filesystem writes) --------------------
    $action = strtolower(trim($argStr('action', '')));
    if ($action === '') {
        $action = 'compress';
    }
    if ($action !== 'compress' && $action !== 'list' && $action !== 'extract') {
        return $errOut('invalid_action', 'unsupported action: ' . $action);
    }

    $format = strtolower(trim($argStr('format', '')));
    if ($format === '') {
        $format = 'zip';
    }
    if ($format !== 'zip') {
        return $errOut('unsupported_format', 'unsupported archive format: ' . $format);
    }

    $crc32Table = array();
    $crc32Poly = (0xEDB8 << 16) | 0x8320;
    for ($tblI = 0; $tblI < 256; $tblI++) {
        $tblC = $tblI;
        for ($tblJ = 0; $tblJ < 8; $tblJ++) {
            $shifted = ($tblC >> 1) & 0x7FFFFFFF;
            $tblC = (($tblC & 1) !== 0) ? ($crc32Poly ^ $shifted) : $shifted;
        }
        $crc32Table[$tblI] = $tblC;
    }

    // Traditional PKZIP (ZipCrypto) cipher, UTF-8 password bytes.
    // Arithmetic avoids 32-bit signed overflow so 32-bit and 64-bit PHP stay bit-identical.
    $createZipCrypto = function ($password) use ($crc32Table) {
        $key0 = 0x12345678;
        $key1 = 0x23456789;
        $key2 = 0x34567890;
        $plen = strlen($password);
        for ($i = 0; $i < $plen; $i++) {
            $b = ord($password[$i]);
            $key0 = (($key0 >> 8) & 0x00FFFFFF) ^ $crc32Table[($key0 ^ $b) & 0xFF];
            $sLo = ($key1 & 0xFFFF) + ($key0 & 0xFF);
            $sHi = ((($key1 >> 16) & 0xFFFF) + ($sLo >> 16)) & 0xFFFF;
            $sLo = $sLo & 0xFFFF;
            $p0 = ($sLo & 0xFF) * 0x8405 + 1;
            $p1 = (($sLo >> 8) & 0xFF) * 0x8405 + ($p0 >> 8);
            $lo16 = ($p0 & 0xFF) | (($p1 & 0xFF) << 8);
            $hi16 = ((($sHi & 1) << 15) + $sHi * 0x0405 + $sLo * 0x0808 + ($p1 >> 8)) & 0xFFFF;
            $key1 = ($hi16 << 16) | $lo16;
            $key2 = (($key2 >> 8) & 0x00FFFFFF) ^ $crc32Table[($key2 ^ (($key1 >> 24) & 0xFF)) & 0xFF];
        }
        return array(
            'encrypt' => function ($data) use (&$key0, &$key1, &$key2, $crc32Table) {
                $len = strlen($data);
                $out = '';
                for ($i = 0; $i < $len; $i++) {
                    $byte = ord($data[$i]);
                    $temp = ($key2 | 2) & 0xFFFF;
                    $tLo = $temp & 0xFF;
                    $tHi = ($temp >> 8) & 0xFF;
                    $keyByte = (($tHi * ($tLo + ($tLo ^ 1))) + (($tLo * ($tLo ^ 1)) >> 8)) & 0xFF;
                    $out .= chr($byte ^ $keyByte);
                    $key0 = (($key0 >> 8) & 0x00FFFFFF) ^ $crc32Table[($key0 ^ $byte) & 0xFF];
                    $sLo = ($key1 & 0xFFFF) + ($key0 & 0xFF);
                    $sHi = ((($key1 >> 16) & 0xFFFF) + ($sLo >> 16)) & 0xFFFF;
                    $sLo = $sLo & 0xFFFF;
                    $p0 = ($sLo & 0xFF) * 0x8405 + 1;
                    $p1 = (($sLo >> 8) & 0xFF) * 0x8405 + ($p0 >> 8);
                    $lo16 = ($p0 & 0xFF) | (($p1 & 0xFF) << 8);
                    $hi16 = ((($sHi & 1) << 15) + $sHi * 0x0405 + $sLo * 0x0808 + ($p1 >> 8)) & 0xFFFF;
                    $key1 = ($hi16 << 16) | $lo16;
                    $key2 = (($key2 >> 8) & 0x00FFFFFF) ^ $crc32Table[($key2 ^ (($key1 >> 24) & 0xFF)) & 0xFF];
                }
                return $out;
            },
            'decrypt' => function ($data) use (&$key0, &$key1, &$key2, $crc32Table) {
                $len = strlen($data);
                $out = '';
                for ($i = 0; $i < $len; $i++) {
                    $byte = ord($data[$i]);
                    $temp = ($key2 | 2) & 0xFFFF;
                    $tLo = $temp & 0xFF;
                    $tHi = ($temp >> 8) & 0xFF;
                    $keyByte = (($tHi * ($tLo + ($tLo ^ 1))) + (($tLo * ($tLo ^ 1)) >> 8)) & 0xFF;
                    $plain = $byte ^ $keyByte;
                    $key0 = (($key0 >> 8) & 0x00FFFFFF) ^ $crc32Table[($key0 ^ $plain) & 0xFF];
                    $sLo = ($key1 & 0xFFFF) + ($key0 & 0xFF);
                    $sHi = ((($key1 >> 16) & 0xFFFF) + ($sLo >> 16)) & 0xFFFF;
                    $sLo = $sLo & 0xFFFF;
                    $p0 = ($sLo & 0xFF) * 0x8405 + 1;
                    $p1 = (($sLo >> 8) & 0xFF) * 0x8405 + ($p0 >> 8);
                    $lo16 = ($p0 & 0xFF) | (($p1 & 0xFF) << 8);
                    $hi16 = ((($sHi & 1) << 15) + $sHi * 0x0405 + $sLo * 0x0808 + ($p1 >> 8)) & 0xFFFF;
                    $key1 = ($hi16 << 16) | $lo16;
                    $key2 = (($key2 >> 8) & 0x00FFFFFF) ^ $crc32Table[($key2 ^ (($key1 >> 24) & 0xFF)) & 0xFF];
                    $out .= chr($plain);
                }
                return $out;
            },
        );
    };

    if ($action === 'list' || $action === 'extract') {
        $dosToUnix = function ($dosTime, $dosDate) {
            $year = (($dosDate >> 9) & 0x7F) + 1980;
            $month = ($dosDate >> 5) & 0x0F;
            $day = $dosDate & 0x1F;
            $hour = ($dosTime >> 11) & 0x1F;
            $minute = ($dosTime >> 5) & 0x3F;
            $second = ($dosTime & 0x1F) * 2;
            if ($month < 1 || $month > 12 || $day < 1 || $day > 31) {
                return 0;
            }
            $ts = @gmmktime($hour, $minute, $second, $month, $day, $year);
            return ($ts !== false && $ts > 0) ? (int) $ts : 0;
        };

        $isValidUtf8 = function ($bytes) {
            $len = strlen($bytes);
            $i = 0;
            while ($i < $len) {
                $b0 = ord($bytes[$i]);
                if ($b0 <= 0x7F) {
                    $i++;
                    continue;
                }
                if ($b0 >= 0xC2 && $b0 <= 0xDF) {
                    if ($i + 1 >= $len || (ord($bytes[$i + 1]) & 0xC0) !== 0x80) return false;
                    $i += 2;
                    continue;
                }
                if ($b0 >= 0xE0 && $b0 <= 0xEF) {
                    if ($i + 2 >= $len) return false;
                    $b1 = ord($bytes[$i + 1]);
                    $b2 = ord($bytes[$i + 2]);
                    if (($b1 & 0xC0) !== 0x80 || ($b2 & 0xC0) !== 0x80) return false;
                    if ($b0 === 0xE0 && $b1 < 0xA0) return false;
                    if ($b0 === 0xED && $b1 >= 0xA0) return false;
                    $i += 3;
                    continue;
                }
                if ($b0 >= 0xF0 && $b0 <= 0xF4) {
                    if ($i + 3 >= $len) return false;
                    $b1 = ord($bytes[$i + 1]);
                    $b2 = ord($bytes[$i + 2]);
                    $b3 = ord($bytes[$i + 3]);
                    if (($b1 & 0xC0) !== 0x80 || ($b2 & 0xC0) !== 0x80 || ($b3 & 0xC0) !== 0x80) return false;
                    if ($b0 === 0xF0 && $b1 < 0x90) return false;
                    if ($b0 === 0xF4 && $b1 > 0x8F) return false;
                    $i += 4;
                    continue;
                }
                return false;
            }
            return true;
        };

        $hasControlChars = function ($str) {
            $len = strlen($str);
            for ($i = 0; $i < $len; $i++) {
                $b = ord($str[$i]);
                if ($b < 0x20 || $b === 0x7F) return true;
                if ($b === 0xC2 && $i + 1 < $len) {
                    $b1 = ord($str[$i + 1]);
                    if ($b1 >= 0x80 && $b1 <= 0x9F) return true;
                }
            }
            return false;
        };

        $readExact = function ($fh, $pos, $len) {
            if ($len === 0) return '';
            if (@fseek($fh, $pos, SEEK_SET) !== 0) return false;
            $out = '';
            $rem = $len;
            while ($rem > 0) {
                $chunk = @fread($fh, min(65536, $rem));
                if ($chunk === false || $chunk === '') return false;
                $out .= $chunk;
                $rem -= strlen($chunk);
            }
            return $out;
        };

        $readEntryPayload = function ($fh, $ent, $maxBytes, $password = null) use ($readExact, $errOut, $createZipCrypto) {
            if ($ent['comp_size'] === 0 && $ent['uncomp_size'] === 0) {
                if ($ent['crc32_hex'] !== '00000000') {
                    return array('err' => $errOut('corrupt_archive', 'CRC-32 mismatch for ' . $ent['name']));
                }
                return array('data' => '');
            }
            if ($ent['uncomp_size'] > $maxBytes) {
                return array('err' => $errOut('payload_too_large', 'entry exceeds max_total_bytes limit: ' . $ent['name']));
            }
            $compData = $readExact($fh, $ent['data_offset'], $ent['comp_size']);
            if ($compData === false || strlen($compData) !== $ent['comp_size']) {
                return array('err' => $errOut('corrupt_archive', 'truncated entry payload: ' . $ent['name']));
            }
            if (!empty($ent['encrypted'])) {
                if ($password === null || $password === '') {
                    return array('err' => $errOut('password_required', 'archive entry is encrypted; provide password: ' . $ent['name']));
                }
                if (strlen($compData) < 12) {
                    return array('err' => $errOut('corrupt_archive', 'truncated ZipCrypto header: ' . $ent['name']));
                }
                $cryptoState = $createZipCrypto($password);
                $encHeader = $cryptoState['decrypt'](substr($compData, 0, 12));
                $checkByte = (isset($ent['flags']) && (($ent['flags'] & 0x08) !== 0))
                    ? (($ent['dos_time'] >> 8) & 0xFF)
                    : hexdec(substr($ent['crc32_hex'], 0, 2));
                if (ord($encHeader[11]) !== $checkByte) {
                    return array('err' => $errOut('invalid_password', 'incorrect archive password for ' . $ent['name']));
                }
                $compData = $cryptoState['decrypt'](substr($compData, 12));
            }
            if ($ent['method'] === 0) {
                if (strlen($compData) !== $ent['uncomp_size']) {
                    return array('err' => $errOut('corrupt_archive', 'stored entry size mismatch: ' . $ent['name']));
                }
                $raw = $compData;
            } elseif ($ent['method'] === 8) {
                if (function_exists('inflate_init') && function_exists('inflate_add') && defined('ZLIB_ENCODING_RAW')) {
                    $ctx = @inflate_init(ZLIB_ENCODING_RAW);
                    if ($ctx === false) {
                        return array('err' => $errOut('io_error', 'failed initializing inflate stream'));
                    }
                    $raw = '';
                    $off = 0;
                    $clen = strlen($compData);
                    while ($off < $clen) {
                        $slice = substr($compData, $off, 65536);
                        $off += strlen($slice);
                        $mode = ($off >= $clen) ? ZLIB_FINISH : ZLIB_NO_FLUSH;
                        $part = @inflate_add($ctx, $slice, $mode);
                        if ($part === false) {
                            if (!empty($ent['encrypted'])) {
                                return array('err' => $errOut('invalid_password', 'incorrect archive password for ' . $ent['name']));
                            }
                            return array('err' => $errOut('corrupt_archive', 'failed to inflate entry: ' . $ent['name']));
                        }
                        $raw .= $part;
                        if (strlen($raw) > $maxBytes) {
                            return array('err' => $errOut('payload_too_large', 'decompressed data exceeds max_total_bytes limit'));
                        }
                    }
                } elseif (function_exists('gzinflate')) {
                    $raw = @gzinflate($compData, $maxBytes + 1);
                    if ($raw === false) {
                        if (!empty($ent['encrypted'])) {
                            return array('err' => $errOut('invalid_password', 'incorrect archive password for ' . $ent['name']));
                        }
                        return array('err' => $errOut('corrupt_archive', 'failed to inflate entry: ' . $ent['name']));
                    }
                    if (strlen($raw) > $maxBytes) {
                        return array('err' => $errOut('payload_too_large', 'decompressed data exceeds max_total_bytes limit'));
                    }
                } else {
                    return array('err' => $errOut('unsupported_format', 'zlib extension is required to extract deflated entries'));
                }
                if (strlen($raw) !== $ent['uncomp_size']) {
                    if (!empty($ent['encrypted'])) {
                        return array('err' => $errOut('invalid_password', 'incorrect archive password for ' . $ent['name']));
                    }
                    return array('err' => $errOut('corrupt_archive', 'inflated size mismatch for ' . $ent['name']));
                }
            } else {
                return array('err' => $errOut('unsupported_format', 'unsupported compression method: ' . $ent['method']));
            }
            $actualCrc = strtolower(hash('crc32b', $raw));
            if ($actualCrc !== $ent['crc32_hex']) {
                if (!empty($ent['encrypted'])) {
                    return array('err' => $errOut('invalid_password', 'incorrect archive password for ' . $ent['name']));
                }
                return array('err' => $errOut('corrupt_archive', 'CRC-32 mismatch for ' . $ent['name']));
            }
            return array('data' => $raw);
        };

        $parseZipArchive = function ($archiveCanon, $password = null, $forList = false) use ($readExact, $dosToUnix, $isValidUtf8, $readEntryPayload, $errOut) {
            if (!@file_exists($archiveCanon)) {
                return array('err' => $errOut('path_not_found', 'archive not found: ' . $archiveCanon));
            }
            if (!@is_file($archiveCanon)) {
                return array('err' => $errOut('invalid_argument', 'archive path is not a regular file: ' . $archiveCanon));
            }
            $fileSize = @filesize($archiveCanon);
            if ($fileSize === false || $fileSize < 22) {
                return array('err' => $errOut('corrupt_archive', 'archive is too small to be a valid ZIP file'));
            }
            $fh = @fopen($archiveCanon, 'rb');
            if ($fh === false) {
                return array('err' => $errOut('permission_denied', 'archive not readable: ' . $archiveCanon));
            }
            $tailLen = min($fileSize, 65557);
            $tailStart = $fileSize - $tailLen;
            $tailBuf = $readExact($fh, $tailStart, $tailLen);
            if ($tailBuf === false || strlen($tailBuf) !== $tailLen) {
                @fclose($fh);
                return array('err' => $errOut('corrupt_archive', 'failed reading archive EOCD'));
            }
            $eocdInTail = -1;
            for ($i = $tailLen - 22; $i >= 0; $i--) {
                if (substr($tailBuf, $i, 4) === "\x50\x4b\x05\x06") {
                    $u = unpack('vc', substr($tailBuf, $i + 20, 2));
                    if ($i + 22 + $u['c'] === $tailLen) {
                        $eocdInTail = $i;
                        break;
                    }
                }
            }
            if ($eocdInTail < 0) {
                @fclose($fh);
                return array('err' => $errOut('corrupt_archive', 'ZIP end of central directory signature not found'));
            }
            $eocdPos = $tailStart + $eocdInTail;
            $eocd = unpack('vdisk/vcd_disk/vdisk_cnt/vtot_cnt/Vcd_sz/Vcd_off', substr($tailBuf, $eocdInTail + 4, 16));
            if ($eocd['disk'] !== 0 || $eocd['cd_disk'] !== 0 || $eocd['disk_cnt'] !== $eocd['tot_cnt']) {
                @fclose($fh);
                return array('err' => $errOut('unsupported_format', 'multi-disk ZIP archives are not supported'));
            }
            if ($eocd['tot_cnt'] === 0xFFFF || $eocd['cd_sz'] === 0xFFFFFFFF || $eocd['cd_off'] === 0xFFFFFFFF) {
                @fclose($fh);
                return array('err' => $errOut('unsupported_format', 'ZIP64 archives are not supported'));
            }
            if ($eocd['cd_off'] + $eocd['cd_sz'] > $eocdPos) {
                @fclose($fh);
                return array('err' => $errOut('corrupt_archive', 'central directory extends beyond archive bounds'));
            }
            $cdBuf = $readExact($fh, $eocd['cd_off'], $eocd['cd_sz']);
            if ($cdBuf === false || strlen($cdBuf) !== $eocd['cd_sz']) {
                @fclose($fh);
                return array('err' => $errOut('corrupt_archive', 'failed reading central directory'));
            }

            $entries = array();
            $pos = 0;
            $cdSize = $eocd['cd_sz'];
            for ($idx = 0; $idx < $eocd['tot_cnt']; $idx++) {
                if ($pos + 46 > $cdSize) {
                    @fclose($fh);
                    return array('err' => $errOut('corrupt_archive', 'truncated central directory header'));
                }
                if (substr($cdBuf, $pos, 4) !== "\x50\x4b\x01\x02") {
                    @fclose($fh);
                    return array('err' => $errOut('corrupt_archive', 'invalid central directory signature'));
                }
                $hdr = unpack(
                    'vvm/vvn/vflg/vmth/vtm/vdt/Vcrc/Vcsz/Vusz/vnln/vxln/vcln/vdsk/via/Vxa/Vlo',
                    substr($cdBuf, $pos + 4, 42)
                );
                if ($pos + 46 + $hdr['nln'] + $hdr['xln'] + $hdr['cln'] > $cdSize) {
                    @fclose($fh);
                    return array('err' => $errOut('corrupt_archive', 'central directory entry extends past directory end'));
                }
                if ($hdr['mth'] !== 0 && $hdr['mth'] !== 8) {
                    @fclose($fh);
                    return array('err' => $errOut('unsupported_format', 'unsupported compression method: ' . $hdr['mth']));
                }
                if ($hdr['lo'] + 30 > $fileSize) {
                    @fclose($fh);
                    return array('err' => $errOut('corrupt_archive', 'local file header out of archive bounds'));
                }
                $lfhRaw = $readExact($fh, $hdr['lo'], 30);
                if ($lfhRaw === false || strlen($lfhRaw) !== 30 || substr($lfhRaw, 0, 4) !== "\x50\x4b\x03\x04") {
                    @fclose($fh);
                    return array('err' => $errOut('corrupt_archive', 'invalid local file header signature'));
                }
                $lfh = unpack('vnln/vxln', substr($lfhRaw, 26, 4));
                $dataOffset = $hdr['lo'] + 30 + $lfh['nln'] + $lfh['xln'];
                if ($dataOffset + $hdr['csz'] > $fileSize) {
                    @fclose($fh);
                    return array('err' => $errOut('corrupt_archive', 'entry payload extends past archive end'));
                }

                $nameBytes = substr($cdBuf, $pos + 46, $hdr['nln']);
                $validUtf8 = $isValidUtf8($nameBytes);
                $unixMode = ($hdr['xa'] >> 16) & 0xFFFF;
                $isSymlink = (($unixMode & 0xF000) === 0xA000);
                $lastChar = ($hdr['nln'] > 0) ? substr($nameBytes, -1) : '';
                $isDir = !$isSymlink && (
                    $lastChar === '/' ||
                    $lastChar === '\\' ||
                    (($unixMode & 0xF000) === 0x4000) ||
                    ($unixMode === 0 && (($hdr['xa'] & 0x10) !== 0) && $hdr['usz'] === 0)
                );
                $type = $isSymlink ? 'symlink' : ($isDir ? 'dir' : 'file');
                $crcHex = sprintf('%08x', $hdr['crc'] & 0xFFFFFFFF);
                $ent = array(
                    'name' => $nameBytes,
                    'valid_utf8' => $validUtf8,
                    'type' => $type,
                    'size' => (int) $hdr['usz'],
                    'compressed_size' => (int) $hdr['csz'],
                    'uncomp_size' => (int) $hdr['usz'],
                    'comp_size' => (int) $hdr['csz'],
                    'mtime' => $dosToUnix($hdr['tm'], $hdr['dt']),
                    'crc32_hex' => $crcHex,
                    'method' => (int) $hdr['mth'],
                    'method_name' => ($hdr['mth'] === 8) ? 'deflate' : 'store',
                    'mode' => ($unixMode !== 0) ? ($unixMode & 0x0FFF) : -1,
                    'data_offset' => (int) $dataOffset,
                    'symlink_target' => '',
                    'rel_path' => '',
                    'segments' => array(),
                    'unsafe_reason' => '',
                    'encrypted' => (($hdr['flg'] & 0x01) !== 0),
                    'flags' => (int) $hdr['flg'],
                    'dos_time' => (int) $hdr['tm'],
                );

                if ($isSymlink) {
                    if ($ent['uncomp_size'] > 4096) {
                        $ent['unsafe_reason'] = 'symlink_escape: symlink target exceeds maximum length';
                    } elseif ($forList && $ent['encrypted'] && ($password === null || $password === '')) {
                        $ent['unsafe_reason'] = 'encrypted_symlink: password required to inspect symlink target';
                    } else {
                        $pl = $readEntryPayload($fh, $ent, 4096, $password);
                        if (isset($pl['err'])) {
                            @fclose($fh);
                            return array('err' => $pl['err']);
                        }
                        if (!$isValidUtf8($pl['data'])) {
                            $ent['unsafe_reason'] = 'control_char: invalid UTF-8 in symlink target';
                        } else {
                            $ent['symlink_target'] = $pl['data'];
                        }
                    }
                }

                $entries[] = $ent;
                $pos += 46 + $hdr['nln'] + $hdr['xln'] + $hdr['cln'];
            }
            @fclose($fh);
            return array('entries' => $entries, 'file_size' => (int) $fileSize);
        };

        $validateEntries = function (&$entries) use ($hasControlChars, $isWindows) {
            $lowerExact = array();
            $lowerType = array();
            $symlinkRelByLower = array();
            $symlinkTargetByExact = array();

            $count = count($entries);
            for ($i = 0; $i < $count; $i++) {
                if ($entries[$i]['unsafe_reason'] !== '') continue;
                $name = $entries[$i]['name'];
                if (!$entries[$i]['valid_utf8']) {
                    $entries[$i]['unsafe_reason'] = 'control_char: invalid UTF-8 in entry name';
                    continue;
                }
                if ($hasControlChars($name)) {
                    $entries[$i]['unsafe_reason'] = 'control_char: entry name contains control character';
                    continue;
                }
                if (substr($name, 0, 1) === '/' || substr($name, 0, 1) === '\\' || preg_match('/^[A-Za-z]:/', $name) === 1) {
                    $entries[$i]['unsafe_reason'] = 'absolute_path: entry path must be relative';
                    continue;
                }
                $unified = str_replace('\\', '/', $name);
                $trimmed = (substr($unified, -1) === '/') ? substr($unified, 0, -1) : $unified;
                if ($trimmed === '') {
                    $entries[$i]['unsafe_reason'] = 'path_traversal: empty entry path';
                    continue;
                }
                $segs = explode('/', $trimmed);
                $segErr = '';
                foreach ($segs as $seg) {
                    if ($seg === '' || $seg === '.' || $seg === '..') {
                        $segErr = 'path_traversal: entry contains traversal or empty segment';
                        break;
                    }
                    if ($isWindows && preg_match('/[<>:"|?*]/', $seg) === 1) {
                        $segErr = 'control_char: entry contains invalid Windows filename character';
                        break;
                    }
                }
                if ($segErr !== '') {
                    $entries[$i]['unsafe_reason'] = $segErr;
                    continue;
                }
                $relPath = implode('/', $segs);
                $entries[$i]['rel_path'] = $relPath;
                $entries[$i]['segments'] = $segs;

                $prefix = '';
                $parentErr = '';
                $segCount = count($segs);
                for ($s = 0; $s < $segCount - 1; $s++) {
                    $prefix = ($prefix === '') ? $segs[$s] : ($prefix . '/' . $segs[$s]);
                    $lp = strtolower($prefix);
                    if (isset($lowerExact[$lp])) {
                        if ($lowerType[$lp] !== 'dir') {
                            $parentErr = 'case_conflict: parent directory collides with ' . $lowerType[$lp] . ' ' . $lowerExact[$lp];
                            break;
                        }
                        if ($lowerExact[$lp] !== $prefix) {
                            $parentErr = 'case_conflict: case-insensitive directory collision between ' . $lowerExact[$lp] . ' and ' . $prefix;
                            break;
                        }
                    } else {
                        $lowerExact[$lp] = $prefix;
                        $lowerType[$lp] = 'dir';
                    }
                }
                if ($parentErr !== '') {
                    $entries[$i]['unsafe_reason'] = $parentErr;
                    continue;
                }

                $lowRel = strtolower($relPath);
                $curType = $entries[$i]['type'];
                if (isset($lowerExact[$lowRel])) {
                    $prevExact = $lowerExact[$lowRel];
                    $prevType = $lowerType[$lowRel];
                    if ($curType === 'dir' && $prevType === 'dir') {
                        if ($prevExact !== $relPath) {
                            $entries[$i]['unsafe_reason'] = 'case_conflict: case-insensitive directory collision between ' . $prevExact . ' and ' . $relPath;
                            continue;
                        }
                    } elseif ($prevType !== $curType) {
                        $entries[$i]['unsafe_reason'] = 'case_conflict: path type collision between ' . $prevExact . ' (' . $prevType . ') and ' . $relPath . ' (' . $curType . ')';
                        continue;
                    } elseif ($prevExact !== $relPath) {
                        $entries[$i]['unsafe_reason'] = 'case_conflict: case-insensitive filename collision between ' . $prevExact . ' and ' . $relPath;
                        continue;
                    } else {
                        $entries[$i]['unsafe_reason'] = 'case_conflict: duplicate archive entry ' . $relPath;
                        continue;
                    }
                } else {
                    $lowerExact[$lowRel] = $relPath;
                    $lowerType[$lowRel] = $curType;
                }

                if ($curType === 'symlink') {
                    $target = $entries[$i]['symlink_target'];
                    if ($target === '') {
                        $entries[$i]['unsafe_reason'] = 'symlink_escape: empty symlink target';
                        continue;
                    }
                    if ($hasControlChars($target)) {
                        $entries[$i]['unsafe_reason'] = 'control_char: symlink target contains control character';
                        continue;
                    }
                    if (substr($target, 0, 1) === '/' || substr($target, 0, 1) === '\\' || preg_match('/^[A-Za-z]:/', $target) === 1) {
                        $entries[$i]['unsafe_reason'] = 'symlink_escape: absolute symlink target is forbidden';
                        continue;
                    }
                    $stack = array_slice($segs, 0, -1);
                    $tSegs = explode('/', str_replace('\\', '/', $target));
                    $escaped = false;
                    foreach ($tSegs as $part) {
                        if ($part === '' || $part === '.') continue;
                        if ($part === '..') {
                            if (count($stack) === 0) {
                                $escaped = true;
                                break;
                            }
                            array_pop($stack);
                        } else {
                            $stack[] = $part;
                        }
                    }
                    if ($escaped) {
                        $entries[$i]['unsafe_reason'] = 'symlink_escape: symlink target escapes archive root';
                        continue;
                    }
                    $symlinkRelByLower[$lowRel] = $relPath;
                    $symlinkTargetByExact[$relPath] = $target;
                }
            }

            for ($i = 0; $i < $count; $i++) {
                if ($entries[$i]['unsafe_reason'] !== '' || $entries[$i]['rel_path'] === '') continue;
                $segs = $entries[$i]['segments'];
                $segCount = count($segs);
                $prefix = '';
                for ($s = 0; $s < $segCount - 1; $s++) {
                    $prefix = ($prefix === '') ? $segs[$s] : ($prefix . '/' . $segs[$s]);
                    if (isset($symlinkRelByLower[strtolower($prefix)])) {
                        $entries[$i]['unsafe_reason'] = 'symlink_escape: entry traverses archive symlink ancestor ' . $prefix;
                        break;
                    }
                }
                if ($entries[$i]['unsafe_reason'] !== '') continue;

                if ($entries[$i]['type'] === 'symlink') {
                    $curPath = $entries[$i]['rel_path'];
                    $visited = array(strtolower($curPath) => true);
                    $hops = 0;
                    while ($hops < 32) {
                        if (!isset($symlinkTargetByExact[$curPath])) break;
                        $tgt = $symlinkTargetByExact[$curPath];
                        $baseSegs = array_slice(explode('/', $curPath), 0, -1);
                        $tSegs = explode('/', str_replace('\\', '/', $tgt));
                        $escaped = false;
                        foreach ($tSegs as $part) {
                            if ($part === '' || $part === '.') continue;
                            if ($part === '..') {
                                if (count($baseSegs) === 0) {
                                    $escaped = true;
                                    break;
                                }
                                array_pop($baseSegs);
                            } else {
                                $baseSegs[] = $part;
                            }
                        }
                        if ($escaped) {
                            $entries[$i]['unsafe_reason'] = 'symlink_escape: symlink chain escapes archive root';
                            break;
                        }
                        $resolvedRel = implode('/', $baseSegs);
                        $resolvedLow = strtolower($resolvedRel);
                        if (isset($symlinkRelByLower[$resolvedLow])) {
                            if (isset($visited[$resolvedLow])) {
                                $entries[$i]['unsafe_reason'] = 'symlink_escape: symlink target loop detected';
                                break;
                            }
                            $visited[$resolvedLow] = true;
                            $curPath = $symlinkRelByLower[$resolvedLow];
                            $hops++;
                        } else {
                            break;
                        }
                    }
                    if ($entries[$i]['unsafe_reason'] === '' && $hops >= 32) {
                        $entries[$i]['unsafe_reason'] = 'symlink_escape: symlink chain exceeds maximum depth';
                    }
                }
            }

            $files = 0;
            $dirs = 0;
            $symlinks = 0;
            $totalUncomp = 0;
            $violations = 0;
            $firstViolation = '';
            for ($i = 0; $i < $count; $i++) {
                $t = $entries[$i]['type'];
                if ($t === 'dir') $dirs++;
                elseif ($t === 'symlink') $symlinks++;
                else $files++;
                $totalUncomp += $entries[$i]['uncomp_size'];
                if ($entries[$i]['unsafe_reason'] !== '') {
                    $violations++;
                    if ($firstViolation === '') {
                        $firstViolation = $entries[$i]['name'] . ': ' . $entries[$i]['unsafe_reason'];
                    }
                }
            }
            return array(
                'files' => $files,
                'directories' => $dirs,
                'symlinks' => $symlinks,
                'total_uncomp' => $totalUncomp,
                'violation_count' => $violations,
                'first_violation' => $firstViolation,
            );
        };

        $allowedRaw = $parseLines($argStr('allowed_roots', ''));
        $allowedNorm = array();
        foreach ($allowedRaw as $r) {
            $allowedNorm[] = $normalizeForCompare($canonicalizeAllowMissing($r));
        }
        $restricted = (count($allowedNorm) > 0);

        $archiveRaw = trim($argStr('archive', ''));
        if ($archiveRaw === '') {
            $archiveRaw = trim($argStr('path', ''));
        }
        if ($archiveRaw === '') {
            return $errOut('invalid_argument', 'archive path is required');
        }
        $archiveAbs = $normalizeLexical($toAbsolutePath($archiveRaw));
        $archiveCanon = $canonicalizeAllowMissing($archiveAbs);
        if ($restricted && !$withinAny($normalizeForCompare($archiveCanon), $allowedNorm)) {
            return $errOut('permission_denied', 'archive path outside allowed_roots: ' . $archiveRaw);
        }

        if ($action === 'list') {
            $page = 1;
            $pageRaw = trim($argStr('page', ''));
            if ($pageRaw !== '') {
                if (!preg_match('/^\d+$/', $pageRaw) || (int) $pageRaw < 1) {
                    return $errOut('invalid_argument', 'page must be a positive integer');
                }
                $page = (int) $pageRaw;
            }
            $pageSize = 200;
            $pageSizeRaw = trim($argStr('page_size', ''));
            if ($pageSizeRaw !== '') {
                if (!preg_match('/^\d+$/', $pageSizeRaw) || (int) $pageSizeRaw < 1) {
                    return $errOut('invalid_argument', 'page_size must be a positive integer');
                }
                $pageSize = min(1000, (int) $pageSizeRaw);
            }
            $filter = strtolower(trim($argStr('filter', '')));
            $listPassword = $argStr('password', '');
            if (strlen($listPassword) > 1024) {
                return $errOut('invalid_argument', 'password must not exceed 1024 UTF-8 bytes');
            }
            $listPassword = ($listPassword === '') ? null : $listPassword;

            $parsed = $parseZipArchive($archiveCanon, $listPassword, true);
            if (isset($parsed['err'])) return $parsed['err'];
            $entries = $parsed['entries'];
            $summary = $validateEntries($entries);

            $filtered = array();
            if ($filter === '') {
                $filtered = $entries;
            } else {
                foreach ($entries as $e) {
                    if (strpos(strtolower($e['name']), $filter) !== false) {
                        $filtered[] = $e;
                    }
                }
            }
            $filteredCount = count($filtered);
            $start = ($page - 1) * $pageSize;
            $slice = ($start < $filteredCount) ? array_slice($filtered, $start, $pageSize) : array();
            $hasMore = ($start + count($slice)) < $filteredCount;

            $jsonItems = array();
            foreach ($slice as $e) {
                $safeName = $e['valid_utf8'] ? $e['name'] : preg_replace('/[\x80-\xFF]/', '?', $e['name']);
                $jsonItems[] = array(
                    'name' => $safeName,
                    'type' => $e['type'],
                    'size' => $e['size'],
                    'compressed_size' => $e['compressed_size'],
                    'mtime' => $e['mtime'],
                    'crc32' => $e['crc32_hex'],
                    'method' => $e['method_name'],
                    'mode' => $e['mode'],
                    'symlink_target' => $e['symlink_target'],
                    'unsafe_reason' => $e['unsafe_reason'],
                    'encrypted' => !empty($e['encrypted']),
                );
            }
            $encoded = json_encode($jsonItems);
            if ($encoded === false) $encoded = '[]';

            return array(
                'ok' => '1',
                'archive' => $archiveCanon,
                'format' => 'zip',
                'size' => (string) $parsed['file_size'],
                'total_entries' => (string) count($entries),
                'filtered_entries' => (string) $filteredCount,
                'files' => (string) $summary['files'],
                'directories' => (string) $summary['directories'],
                'symlinks' => (string) $summary['symlinks'],
                'total_uncompressed_bytes' => (string) $summary['total_uncomp'],
                'safe' => ($summary['violation_count'] === 0) ? '1' : '0',
                'violation_count' => (string) $summary['violation_count'],
                'first_violation' => $summary['first_violation'],
                'page' => (string) $page,
                'page_size' => (string) $pageSize,
                'has_more' => $hasMore ? '1' : '0',
                'entries_json' => $encoded,
            );
        }

        // action === 'extract'
        $extractPassword = $argStr('password', '');
        if (strlen($extractPassword) > 1024) {
            return $errOut('invalid_argument', 'password must not exceed 1024 UTF-8 bytes');
        }
        $extractPassword = ($extractPassword === '') ? null : $extractPassword;
        $outputRaw = trim($argStr('output', ''));
        if ($outputRaw === '') {
            $outputRaw = trim($argStr('dest', ''));
        }
        if ($outputRaw === '') {
            return $errOut('invalid_argument', 'output directory is required');
        }
        $overwriteRaw = strtolower(trim($argStr('overwrite', '')));
        if ($overwriteRaw === '' || $overwriteRaw === '0' || $overwriteRaw === 'false') {
            $overwrite = false;
        } elseif ($overwriteRaw === '1' || $overwriteRaw === 'true') {
            $overwrite = true;
        } else {
            return $errOut('invalid_argument', 'overwrite must be 1, 0, true or false');
        }

        $maxFiles = 200000;
        $maxFilesRaw = trim($argStr('max_files', ''));
        if ($maxFilesRaw !== '') {
            if (!preg_match('/^\d+$/', $maxFilesRaw)) return $errOut('invalid_argument', 'max_files must be a non-negative integer');
            $maxFiles = (int) $maxFilesRaw;
        }
        $maxTotalBytes = 536870912;
        $maxBytesRaw = trim($argStr('max_total_bytes', ''));
        if ($maxBytesRaw !== '') {
            if (!preg_match('/^\d+$/', $maxBytesRaw)) return $errOut('invalid_argument', 'max_total_bytes must be a non-negative integer');
            $maxTotalBytes = (int) $maxBytesRaw;
        }

        $outputAbs = $normalizeLexical($toAbsolutePath($outputRaw));
        $outputCanonFull = $canonicalizeAllowMissing($outputAbs);
        $outputEff = $effectiveOutputPath($outputAbs);
        if ($restricted && (!$withinAny($normalizeForCompare($outputCanonFull), $allowedNorm) || !$withinAny($normalizeForCompare($outputEff), $allowedNorm))) {
            return $errOut('permission_denied', 'output path outside allowed_roots: ' . $outputRaw);
        }

        clearstatcache();
        if (@is_link($outputAbs)) {
            return $errOut('unsafe_archive_entry', 'refusing to extract into symlink output path: ' . $outputAbs);
        }
        if (@file_exists($outputAbs) && !@is_dir($outputAbs)) {
            return $errOut('not_a_directory', 'output path exists and is not a directory: ' . $outputAbs);
        }

        $parsed = $parseZipArchive($archiveCanon, $extractPassword, false);
        if (isset($parsed['err'])) return $parsed['err'];
        $entries = $parsed['entries'];
        $summary = $validateEntries($entries);
        if ($summary['violation_count'] > 0) {
            return $errOut('unsafe_archive_entry', $summary['first_violation']);
        }
        if (($summary['files'] + $summary['symlinks']) > $maxFiles) {
            return $errOut('payload_too_large', 'archive exceeds max_files limit (' . $maxFiles . ')');
        }
        if ($summary['total_uncomp'] > $maxTotalBytes) {
            return $errOut('payload_too_large', 'archive exceeds max_total_bytes limit (' . $maxTotalBytes . ')');
        }

        $outputBase = rtrim($outputCanonFull, '/');
        if ($outputBase === '') $outputBase = '/';
        $outputBaseNorm = $normalizeForCompare($outputBase);
        $dirListingCache = array();

        foreach ($entries as $ent) {
            $targetPath = ($outputBase === '/' ? '' : $outputBase) . '/' . $ent['rel_path'];
            $targetNorm = $normalizeForCompare($targetPath);
            if (!$withinOrEqual($targetNorm, $outputBaseNorm) || ($restricted && !$withinAny($targetNorm, $allowedNorm))) {
                return $errOut('permission_denied', 'extracted path outside allowed boundary: ' . $ent['name']);
            }
            $cur = $outputBase;
            $segCount = count($ent['segments']);
            for ($s = 0; $s < $segCount; $s++) {
                $seg = $ent['segments'][$s];
                $next = ($cur === '/' ? '' : $cur) . '/' . $seg;
                if (@is_dir($cur)) {
                    if (!isset($dirListingCache[$cur])) {
                        $lmap = array();
                        $scanned = @scandir($cur);
                        if (is_array($scanned)) {
                            foreach ($scanned as $sn) {
                                if ($sn === '.' || $sn === '..') continue;
                                $lmap[strtolower($sn)] = $sn;
                            }
                        }
                        $dirListingCache[$cur] = $lmap;
                    }
                    $lowSeg = strtolower($seg);
                    if (isset($dirListingCache[$cur][$lowSeg]) && $dirListingCache[$cur][$lowSeg] !== $seg) {
                        return $errOut('unsafe_archive_entry', 'case_conflict: destination already has ' . $dirListingCache[$cur][$lowSeg] . ' conflicting with ' . $ent['name']);
                    }
                }
                $exists = (@file_exists($next) || @is_link($next));
                $isLast = ($s === $segCount - 1);
                if (!$isLast) {
                    if ($exists) {
                        if (@is_link($next)) {
                            return $errOut('unsafe_archive_entry', 'symlink_escape: existing symlink ancestor at ' . $next);
                        }
                        if (!@is_dir($next)) {
                            return $errOut('not_a_directory', 'existing non-directory ancestor at ' . $next);
                        }
                    }
                } elseif ($exists) {
                    if ($ent['type'] === 'dir') {
                        if (@is_link($next)) {
                            return $errOut('unsafe_archive_entry', 'symlink_escape: existing symlink at directory target ' . $next);
                        }
                        if (!@is_dir($next)) {
                            return $errOut('not_a_directory', 'existing file blocks directory extraction: ' . $next);
                        }
                    } else {
                        if (!$overwrite) {
                            return $errOut('already_exists', 'destination already exists: ' . $next);
                        }
                        if (@is_dir($next) && !@is_link($next)) {
                            return $errOut('not_a_file', 'cannot overwrite existing directory with file: ' . $next);
                        }
                    }
                }
                $cur = $next;
            }
        }

        if (!@is_dir($outputBase)) {
            if (!@mkdir($outputBase, 0755, true) && !@is_dir($outputBase)) {
                return $errOut('io_error', 'cannot create output directory: ' . $outputBase);
            }
        }
        $outputReal = $canonicalizeAllowMissing($outputBase);
        if ($restricted && !$withinAny($normalizeForCompare($outputReal), $allowedNorm)) {
            return $errOut('permission_denied', 'resolved output directory outside allowed_roots');
        }
        $outPrefix = rtrim($outputReal, '/');

        $fh = @fopen($archiveCanon, 'rb');
        if ($fh === false) {
            return $errOut('io_error', 'cannot open archive for extraction');
        }

        $filesExtracted = 0;
        $dirsExtracted = 0;
        $symlinksExtracted = 0;
        $bytesExtracted = 0;

        foreach ($entries as $ent) {
            if ($ent['type'] === 'symlink') continue;
            $targetPath = ($outPrefix === '' ? '' : $outPrefix) . '/' . $ent['rel_path'];
            if ($ent['type'] === 'dir') {
                if (!@is_dir($targetPath) && !@mkdir($targetPath, 0755, true) && !@is_dir($targetPath)) {
                    @fclose($fh);
                    return $errOut('io_error', 'failed to create directory: ' . $targetPath);
                }
                $dirsExtracted++;
                continue;
            }
            $parentDir = dirname($targetPath);
            if (!@is_dir($parentDir) && !@mkdir($parentDir, 0755, true) && !@is_dir($parentDir)) {
                @fclose($fh);
                return $errOut('io_error', 'failed to create parent directory: ' . $parentDir);
            }
            $rem = $maxTotalBytes - $bytesExtracted;
            $pl = $readEntryPayload($fh, $ent, $rem, $extractPassword);
            if (isset($pl['err'])) {
                @fclose($fh);
                return $pl['err'];
            }
            if (@is_link($targetPath)) {
                @unlink($targetPath);
            }
            if (@file_put_contents($targetPath, $pl['data'], LOCK_EX) === false) {
                @fclose($fh);
                return $errOut('io_error', 'failed to write extracted file: ' . $targetPath);
            }
            if ($ent['mode'] >= 0 && !$isWindows) {
                @chmod($targetPath, $ent['mode'] & 0777);
            }
            $filesExtracted++;
            $bytesExtracted += strlen($pl['data']);
        }
        @fclose($fh);

        foreach ($entries as $ent) {
            if ($ent['type'] !== 'symlink') continue;
            $targetPath = ($outPrefix === '' ? '' : $outPrefix) . '/' . $ent['rel_path'];
            $parentDir = dirname($targetPath);
            if (!@is_dir($parentDir) && !@mkdir($parentDir, 0755, true) && !@is_dir($parentDir)) {
                return $errOut('io_error', 'failed to create parent directory for symlink: ' . $parentDir);
            }
            if (@file_exists($targetPath) || @is_link($targetPath)) {
                @unlink($targetPath);
            }
            if (!@symlink($ent['symlink_target'], $targetPath)) {
                return $errOut('io_error', 'failed to create symlink: ' . $targetPath);
            }
            $symlinksExtracted++;
        }

        $durationMs = (int) round(microtime(true) * 1000) - $startMs;
        if ($durationMs < 0) $durationMs = 0;

        return array(
            'ok' => '1',
            'archive' => $archiveCanon,
            'output' => $outputReal,
            'format' => 'zip',
            'files' => (string) $filesExtracted,
            'directories' => (string) $dirsExtracted,
            'symlinks' => (string) $symlinksExtracted,
            'bytes_extracted' => (string) $bytesExtracted,
            'duration_ms' => (string) $durationMs,
        );
    }

    $level = 6;
    $levelRaw = trim($argStr('level', ''));
    if ($levelRaw !== '') {
        if (!preg_match('/^-?\d+$/', $levelRaw)) {
            return $errOut('invalid_argument', 'level must be an integer from 0 to 9');
        }
        $level = (int) $levelRaw;
        if ($level < 0 || $level > 9) {
            return $errOut('invalid_argument', 'level must be from 0 to 9');
        }
    }

    $overwriteFlag = $parseBoolFlag($argStr('overwrite', ''));
    if ($overwriteFlag < 0) {
        return $errOut('invalid_argument', 'overwrite must be 1, 0, true or false');
    }
    $overwrite = ($overwriteFlag !== 0);

    $includeRootFlag = $parseBoolFlag($argStr('include_root', ''));
    if ($includeRootFlag < 0) {
        return $errOut('invalid_argument', 'include_root must be 1, 0, true or false');
    }
    $includeRoot = ($includeRootFlag !== 0);

    $zipPasswordRaw = $argStr('password', '');
    if (strlen($zipPasswordRaw) > 1024) {
        return $errOut('invalid_argument', 'password must not exceed 1024 UTF-8 bytes');
    }
    $zipPassword = ($zipPasswordRaw === '') ? null : $zipPasswordRaw;

    $maxFiles = 200000;
    $maxFilesRaw = trim($argStr('max_files', ''));
    if ($maxFilesRaw !== '') {
        if (!preg_match('/^\d+$/', $maxFilesRaw)) {
            return $errOut('invalid_argument', 'max_files must be a non-negative integer');
        }
        $maxFiles = (int) $maxFilesRaw;
    }

    $pathsRaw = $argStr('paths', '');
    if (trim($pathsRaw) === '') {
        $pathsRaw = $argStr('path', '');
    }
    $pathArgs = $parseLines($pathsRaw);
    if (count($pathArgs) === 1 && strpos($pathArgs[0], ',') !== false) {
        $literal = $toAbsolutePath($pathArgs[0]);
        if (!@file_exists($literal) && !@is_link($literal)) {
            $split = array();
            foreach (explode(',', $pathArgs[0]) as $part) {
                $t = trim($part);
                if ($t !== '') {
                    $split[] = $t;
                }
            }
            if (count($split) > 0) {
                $pathArgs = $split;
            }
        }
    }
    if (count($pathArgs) === 0) {
        return $errOut('invalid_argument', 'paths is required (newline-separated)');
    }

    $outputRaw = trim($argStr('output', ''));
    if ($outputRaw === '') {
        return $errOut('invalid_argument', 'output is required');
    }
    $outputAbs = $normalizeLexical($toAbsolutePath($outputRaw));
    $outputName = basename($outputAbs);
    if ($outputName === '' || $outputName === '.' || $outputName === '..' || $outputAbs === '/') {
        return $errOut('invalid_argument', 'output path is not a file path');
    }
    $outLstat = @lstat($outputAbs);
    if ($outLstat !== false) {
        if (@is_dir($outputAbs) && !@is_link($outputAbs)) {
            return $errOut('invalid_argument', 'output path is a directory');
        }
        if (!@is_file($outputAbs) && !@is_link($outputAbs)) {
            return $errOut('invalid_argument', 'output path is not a regular file');
        }
    }

    // -------------------- canonical whitelist + input resolution --------------------
    $allowedRaw = $parseLines($argStr('allowed_roots', ''));
    $allowedNorm = array();
    foreach ($allowedRaw as $r) {
        $allowedNorm[] = $normalizeForCompare($canonicalizeAllowMissing($r));
    }
    $restricted = (count($allowedNorm) > 0);

    $inputOrig = array();
    $inputCanon = array();
    foreach ($pathArgs as $rawPath) {
        $absIn = $normalizeLexical($toAbsolutePath($rawPath));
        $canonIn = $canonicalizeAllowMissing($absIn);
        if ($restricted && !$withinAny($normalizeForCompare($canonIn), $allowedNorm)) {
            return $errOut('permission_denied', 'input path outside allowed_roots: ' . $rawPath);
        }
        $inputOrig[] = $absIn;
        $inputCanon[] = $canonIn;
    }

    $outputCanonFull = $canonicalizeAllowMissing($outputAbs);
    $outputEff = $effectiveOutputPath($outputAbs);
    $outputFullNorm = $normalizeForCompare($outputCanonFull);
    $outputEffNorm = $normalizeForCompare($outputEff);
    if ($restricted && (!$withinAny($outputFullNorm, $allowedNorm) || !$withinAny($outputEffNorm, $allowedNorm))) {
        return $errOut('permission_denied', 'output path outside allowed_roots: ' . $outputRaw);
    }

    foreach ($inputCanon as $inPath) {
        $inNorm = $normalizeForCompare($inPath);
        if ($inNorm === $outputFullNorm || $inNorm === $outputEffNorm) {
            return $errOut('invalid_argument', 'output path must not equal an input path');
        }
    }

    if (!$overwrite && ($outLstat !== false || @file_exists($outputAbs) || @is_link($outputAbs))) {
        return $errOut('output_exists', 'output already exists: ' . $outputAbs);
    }

    // -------------------- validate input roots and allocate unique labels --------------------
    $activeRoots = array();
    $usedLabels = array();
    $skipped = 0;

    $totalInputs = count($inputOrig);
    for ($i = 0; $i < $totalInputs; $i++) {
        $orig = $inputOrig[$i];
        $canon = $inputCanon[$i];
        $lst = @lstat($orig);
        if ($lst === false) {
            return $errOut('path_not_found', 'input path does not exist: ' . $orig);
        }
        if (@is_link($orig)) {
            $skipped++;
            continue;
        }
        if (!@file_exists($canon)) {
            return $errOut('path_not_found', 'input path does not exist: ' . $orig);
        }
        $isDir = @is_dir($canon);
        $isFile = @is_file($canon);
        if (!$isDir && !$isFile) {
            return $errOut('invalid_argument', 'input path is not a regular file or directory: ' . $orig);
        }
        if ($isDir) {
            $dh = @opendir($canon);
            if ($dh === false) {
                return $errOut('permission_denied', 'input directory is not readable: ' . $orig);
            }
            @closedir($dh);
        } else {
            $fh = @fopen($canon, 'rb');
            if ($fh === false) {
                return $errOut('permission_denied', 'input file is not readable: ' . $orig);
            }
            @fclose($fh);
        }
        $label = $uniqueLabel(basename($canon), $usedLabels);
        $activeRoots[] = array(
            'path' => $canon,
            'is_dir' => $isDir,
            'label' => $label,
        );
    }

    // -------------------- create parent directory and reserve temp archive --------------------
    $outParent = dirname($outputEff);
    if ($outParent === '' || $outParent === '.') {
        return $errOut('invalid_argument', 'output path has no parent directory');
    }
    if (!@is_dir($outParent)) {
        if (@file_exists($outParent) || @is_link($outParent)) {
            return $errOut('io_error', 'output parent is not a directory: ' . $outParent);
        }
        if (!@mkdir($outParent, 0755, true) && !@is_dir($outParent)) {
            return $errOut('io_error', 'cannot create output parent directory: ' . $outParent);
        }
    }

    $tmpPath = '';
    $fp = false;
    $stamp = (string) $startMs;
    for ($attempt = 0; $attempt < 1000; $attempt++) {
        $suffix = ($attempt === 0) ? '' : ('_' . $attempt);
        $candidate = rtrim($outParent, '/') . '/' . $outputName . '.part' . $stamp . $suffix;
        $fh = @fopen($candidate, 'xb+');
        if ($fh !== false) {
            $tmpPath = $candidate;
            $fp = $fh;
            break;
        }
    }
    if ($fp === false || $tmpPath === '') {
        return $errOut('io_error', 'cannot create temporary archive in ' . $outParent);
    }

    $tmpNorm = $normalizeForCompare($canonicalizeAllowMissing($tmpPath));

    // -------------------- PKZIP writer state --------------------
    $entries = array();
    $seenNames = array();
    $filesCount = 0;
    $dirsCount = 0;
    $offset = 0;
    $failCode = '';
    $failMsg = '';
    $canDeflateStream = ($level > 0 && function_exists('deflate_init') && function_exists('deflate_add') && defined('ZLIB_ENCODING_RAW'));
    $canGzDeflate = ($level > 0 && function_exists('gzdeflate'));

    $writeAll = function ($handle, $bytes) {
        $len = strlen($bytes);
        $written = 0;
        while ($written < $len) {
            $n = @fwrite($handle, $written === 0 ? $bytes : substr($bytes, $written));
            if ($n === false || $n === 0) {
                return false;
            }
            $written += $n;
        }
        return true;
    };

    $addDirEntry = function ($dirPath, $rawName) use (
        &$fp, &$entries, &$seenNames, &$dirsCount, &$skipped, &$offset, &$failCode, &$failMsg,
        $sanitizeEntryPath, $dosDateTime, $writeAll
    ) {
        $entryName = $sanitizeEntryPath(rtrim($rawName, '/') . '/');
        if ($entryName === '' || isset($seenNames[$entryName])) {
            $skipped++;
            return 0;
        }
        $mtime = @filemtime($dirPath);
        $dt = $dosDateTime($mtime !== false ? $mtime : 0);
        $nameLen = strlen($entryName);
        $localOffset = $offset;
        $lfh = pack(
            'VvvvvvVVVvv',
            0x04034B50,
            20,
            0x0800,
            0,
            $dt[0],
            $dt[1],
            0,
            0,
            0,
            $nameLen,
            0
        ) . $entryName;
        if (!$writeAll($fp, $lfh)) {
            $failCode = 'io_error';
            $failMsg = 'failed writing directory header to archive';
            return -1;
        }
        $offset += strlen($lfh);
        $seenNames[$entryName] = true;
        $entries[] = array(
            'name' => $entryName,
            'method' => 0,
            'dos_time' => $dt[0],
            'dos_date' => $dt[1],
            'crc_raw' => "\x00\x00\x00\x00",
            'comp_size' => 0,
            'uncomp_size' => 0,
            'ext_attr' => 0x10,
            'offset' => $localOffset,
            'flags' => 0x0800,
        );
        $dirsCount++;
        return 1;
    };

    $addEncryptedFileEntry = function ($filePath, $rawName) use (
        &$fp, &$entries, &$seenNames, &$filesCount, &$skipped, &$offset, &$failCode, &$failMsg,
        $maxFiles, $level, $sanitizeEntryPath, $dosDateTime, $writeAll, $zipPassword, $createZipCrypto
    ) {
        $entryName = $sanitizeEntryPath(rtrim($rawName, '/'));
        if ($entryName === '' || isset($seenNames[$entryName])) {
            $skipped++;
            return true;
        }
        if ($filesCount + 1 > $maxFiles) {
            $failCode = 'payload_too_large';
            $failMsg = 'file count exceeds max_files limit (' . $maxFiles . ')';
            return false;
        }
        $rawData = @file_get_contents($filePath);
        if ($rawData === false) {
            $skipped++;
            return true;
        }
        $mtime = @filemtime($filePath);
        $dt = $dosDateTime($mtime !== false ? $mtime : 0);
        $method = 0;
        $compData = $rawData;
        if (strlen($rawData) > 0 && $level > 0) {
            if (function_exists('gzdeflate')) {
                $d = @gzdeflate($rawData, $level);
                if ($d !== false) { $compData = $d; $method = 8; }
            } elseif (function_exists('deflate_init') && function_exists('deflate_add') && defined('ZLIB_ENCODING_RAW')) {
                $ctx = @deflate_init(ZLIB_ENCODING_RAW, array('level' => $level));
                if ($ctx !== false) {
                    $d = @deflate_add($ctx, $rawData, ZLIB_NO_FLUSH);
                    $tail = @deflate_add($ctx, '', ZLIB_FINISH);
                    if ($d !== false && $tail !== false) { $compData = $d . $tail; $method = 8; }
                }
            }
        }
        $crcRaw = strrev(hash('crc32b', $rawData, true));
        $checkByte = ord($crcRaw[3]);
        $modernRandomBytes = 'random_' . 'bytes';
        if (function_exists($modernRandomBytes)) {
            $encHeader = call_user_func($modernRandomBytes, 12);
        } elseif (function_exists('openssl_random_pseudo_bytes')) {
            $encHeader = openssl_random_pseudo_bytes(12);
        } else {
            $encHeader = '';
            for ($ri = 0; $ri < 12; $ri++) $encHeader .= chr(mt_rand(0, 255));
        }
        $encHeader[11] = chr($checkByte);
        $cryptoState = $createZipCrypto($zipPassword);
        $encHeader = $cryptoState['encrypt']($encHeader);
        $encData = $cryptoState['encrypt']($compData);
        $compSize = strlen($encHeader) + strlen($encData);
        $nameLen = strlen($entryName);
        $localOffset = $offset;
        $lfh = pack(
            'Vvvvvv',
            0x04034B50,
            20,
            0x0801,
            $method,
            $dt[0],
            $dt[1]
        ) . $crcRaw . pack('VVvv', $compSize, strlen($rawData), $nameLen, 0) . $entryName;
        if (!$writeAll($fp, $lfh) || !$writeAll($fp, $encHeader) || ($encData !== '' && !$writeAll($fp, $encData))) {
            $failCode = 'io_error';
            $failMsg = 'failed writing encrypted file entry to archive';
            return false;
        }
        $offset += strlen($lfh) + $compSize;
        $seenNames[$entryName] = true;
        $entries[] = array(
            'name' => $entryName,
            'method' => $method,
            'dos_time' => $dt[0],
            'dos_date' => $dt[1],
            'crc_raw' => $crcRaw,
            'comp_size' => $compSize,
            'uncomp_size' => strlen($rawData),
            'ext_attr' => 0,
            'offset' => $localOffset,
            'flags' => 0x0801,
        );
        $filesCount++;
        return true;
    };

    $addFileEntry = function ($filePath, $rawName) use (
        &$fp, &$entries, &$seenNames, &$filesCount, &$skipped, &$offset, &$failCode, &$failMsg,
        $maxFiles, $level, $canDeflateStream, $canGzDeflate,
        $sanitizeEntryPath, $dosDateTime, $writeAll, $zipPassword, $addEncryptedFileEntry
    ) {
        if ($zipPassword !== null) {
            return $addEncryptedFileEntry($filePath, $rawName);
        }
        $entryName = $sanitizeEntryPath(rtrim($rawName, '/'));
        if ($entryName === '' || isset($seenNames[$entryName])) {
            $skipped++;
            return true;
        }
        if ($filesCount + 1 > $maxFiles) {
            $failCode = 'payload_too_large';
            $failMsg = 'file count exceeds max_files limit (' . $maxFiles . ')';
            return false;
        }
        $inFp = @fopen($filePath, 'rb');
        if ($inFp === false) {
            $skipped++;
            return true;
        }
        $st = @fstat($inFp);
        $fileSize = (is_array($st) && isset($st['size'])) ? (int) $st['size'] : 0;
        $mtime = (is_array($st) && isset($st['mtime'])) ? (int) $st['mtime'] : 0;
        $dt = $dosDateTime($mtime);
        $nameLen = strlen($entryName);
        $localOffset = $offset;

        $useDeflate = false;
        $streamDeflate = false;
        $bufferedDeflated = null;
        $crcRaw = "\x00\x00\x00\x00";
        $compSize = 0;
        $uncompSize = 0;

        if ($fileSize > 0 && $level > 0) {
            if ($canDeflateStream) {
                $useDeflate = true;
                $streamDeflate = true;
            } elseif ($canGzDeflate && $fileSize <= 16777216) {
                $rawData = '';
                while (!feof($inFp)) {
                    $buf = @fread($inFp, 65536);
                    if ($buf === false) {
                        @fclose($inFp);
                        $skipped++;
                        return true;
                    }
                    $rawData .= $buf;
                }
                $uncompSize = strlen($rawData);
                $crcRaw = strrev(hash('crc32b', $rawData, true));
                $def = @gzdeflate($rawData, $level);
                if ($def !== false) {
                    $useDeflate = true;
                    $bufferedDeflated = $def;
                    $compSize = strlen($def);
                } else {
                    $bufferedDeflated = $rawData;
                    $compSize = $uncompSize;
                }
                @fclose($inFp);
                $inFp = false;
            }
        }

        $method = $useDeflate ? 8 : 0;
        $lfh = pack(
            'Vvvvvv',
            0x04034B50,
            20,
            0x0800,
            $method,
            $dt[0],
            $dt[1]
        ) . $crcRaw . pack('VVvv', $compSize, $uncompSize, $nameLen, 0) . $entryName;

        if (!$writeAll($fp, $lfh)) {
            if ($inFp !== false) {
                @fclose($inFp);
            }
            $failCode = 'io_error';
            $failMsg = 'failed writing file header to archive';
            return false;
        }
        $offset += strlen($lfh);

        if ($bufferedDeflated !== null) {
            if ($compSize > 0 && !$writeAll($fp, $bufferedDeflated)) {
                $failCode = 'io_error';
                $failMsg = 'failed writing compressed data to archive';
                return false;
            }
            $offset += $compSize;
        } else {
            $crcCtx = hash_init('crc32b');
            $defCtx = $streamDeflate ? @deflate_init(ZLIB_ENCODING_RAW, array('level' => $level)) : false;
            if ($streamDeflate && $defCtx === false) {
                @fclose($inFp);
                $failCode = 'io_error';
                $failMsg = 'failed initializing deflate stream';
                return false;
            }
            $dataStart = $offset;
            while (!feof($inFp)) {
                $chunk = @fread($inFp, 65536);
                if ($chunk === false) {
                    @fclose($inFp);
                    $failCode = 'io_error';
                    $failMsg = 'failed reading input file: ' . $filePath;
                    return false;
                }
                if ($chunk === '') {
                    continue;
                }
                hash_update($crcCtx, $chunk);
                $uncompSize += strlen($chunk);
                $outBytes = $streamDeflate ? @deflate_add($defCtx, $chunk, ZLIB_NO_FLUSH) : $chunk;
                if ($outBytes === false) {
                    @fclose($inFp);
                    $failCode = 'io_error';
                    $failMsg = 'deflate compression failed';
                    return false;
                }
                if ($outBytes !== '') {
                    if (!$writeAll($fp, $outBytes)) {
                        @fclose($inFp);
                        $failCode = 'io_error';
                        $failMsg = 'failed writing archive payload';
                        return false;
                    }
                    $offset += strlen($outBytes);
                }
            }
            @fclose($inFp);
            if ($streamDeflate) {
                $tail = @deflate_add($defCtx, '', ZLIB_FINISH);
                if ($tail === false) {
                    $failCode = 'io_error';
                    $failMsg = 'deflate finish failed';
                    return false;
                }
                if ($tail !== '') {
                    if (!$writeAll($fp, $tail)) {
                        $failCode = 'io_error';
                        $failMsg = 'failed writing deflate tail';
                        return false;
                    }
                    $offset += strlen($tail);
                }
            }
            $compSize = $offset - $dataStart;
            $crcRaw = strrev(hash_final($crcCtx, true));
            if (@fseek($fp, $localOffset + 14, SEEK_SET) !== 0
                || !$writeAll($fp, $crcRaw . pack('VV', $compSize, $uncompSize))
                || @fseek($fp, $offset, SEEK_SET) !== 0
            ) {
                $failCode = 'io_error';
                $failMsg = 'failed updating local file header';
                return false;
            }
        }

        $seenNames[$entryName] = true;
        $entries[] = array(
            'name' => $entryName,
            'method' => $method,
            'dos_time' => $dt[0],
            'dos_date' => $dt[1],
            'crc_raw' => $crcRaw,
            'comp_size' => $compSize,
            'uncomp_size' => $uncompSize,
            'ext_attr' => 0,
            'offset' => $localOffset,
            'flags' => 0x0800,
        );
        $filesCount++;
        return true;
    };

    $walkDir = null;
    $walkDir = function ($dirPath, $prefix, $checkOutput) use (
        &$walkDir, &$skipped, $outputEffNorm, $tmpNorm,
        $normalizeForCompare, $canonicalizeAllowMissing, $addDirEntry, $addFileEntry
    ) {
        $names = @scandir($dirPath);
        if (!is_array($names)) {
            $skipped++;
            return true;
        }
        sort($names, SORT_STRING);
        foreach ($names as $name) {
            if ($name === '.' || $name === '..') {
                continue;
            }
            $child = rtrim($dirPath, '/') . '/' . $name;
            $lst = @lstat($child);
            if ($lst === false || @is_link($child)) {
                $skipped++;
                continue;
            }
            if ($checkOutput) {
                $childNorm = $normalizeForCompare($canonicalizeAllowMissing($child));
                if ($childNorm === $outputEffNorm || $childNorm === $tmpNorm) {
                    $skipped++;
                    continue;
                }
            }
            $rel = ($prefix === '') ? $name : ($prefix . '/' . $name);
            if (@is_dir($child)) {
                $added = $addDirEntry($child, $rel);
                if ($added < 0) {
                    return false;
                }
                if ($added === 0) {
                    continue;
                }
                if (!$walkDir($child, $rel, $checkOutput)) {
                    return false;
                }
            } elseif (@is_file($child)) {
                if (!$addFileEntry($child, $rel)) {
                    return false;
                }
            } else {
                $skipped++;
            }
        }
        return true;
    };

    $ok = true;
    $activeCount = count($activeRoots);
    for ($i = 0; $i < $activeCount; $i++) {
        $root = $activeRoots[$i];
        $createTop = ($includeRoot || $activeCount > 1);
        $rootNorm = $normalizeForCompare($root['path']);
        $checkOutput = ($withinOrEqual($outputEffNorm, $rootNorm) || $withinOrEqual($tmpNorm, $rootNorm));
        if ($root['is_dir']) {
            $prefix = '';
            if ($createTop) {
                $added = $addDirEntry($root['path'], $root['label']);
                if ($added < 0) {
                    $ok = false;
                    break;
                }
                if ($added === 0) {
                    continue;
                }
                $prefix = $root['label'];
            }
            if (!$walkDir($root['path'], $prefix, $checkOutput)) {
                $ok = false;
                break;
            }
        } else {
            if (!$addFileEntry($root['path'], $root['label'])) {
                $ok = false;
                break;
            }
        }
    }

    if ($ok) {
        $cdOffset = $offset;
        $cdSize = 0;
        foreach ($entries as $ent) {
            $nameLen = strlen($ent['name']);
            $cdh = pack(
                'Vvvvvvv',
                0x02014B50,
                20,
                20,
                isset($ent['flags']) ? $ent['flags'] : 0x0800,
                $ent['method'],
                $ent['dos_time'],
                $ent['dos_date']
            ) . $ent['crc_raw'] . pack(
                'VVvvvvvVV',
                $ent['comp_size'],
                $ent['uncomp_size'],
                $nameLen,
                0,
                0,
                0,
                0,
                $ent['ext_attr'],
                $ent['offset']
            ) . $ent['name'];
            if (!$writeAll($fp, $cdh)) {
                $ok = false;
                $failCode = 'io_error';
                $failMsg = 'failed writing central directory';
                break;
            }
            $cdSize += strlen($cdh);
            $offset += strlen($cdh);
        }
        if ($ok) {
            $entryCount = count($entries);
            $eocd = pack(
                'VvvvvVVv',
                0x06054B50,
                0,
                0,
                $entryCount,
                $entryCount,
                $cdSize,
                $cdOffset,
                0
            );
            if (!$writeAll($fp, $eocd)) {
                $ok = false;
                $failCode = 'io_error';
                $failMsg = 'failed writing end of central directory';
            } else {
                $offset += strlen($eocd);
            }
        }
    }

    @fflush($fp);
    @fclose($fp);

    if (!$ok) {
        @unlink($tmpPath);
        return $errOut($failCode !== '' ? $failCode : 'io_error', $failMsg !== '' ? $failMsg : 'archive creation failed');
    }

    $digest = @hash_file('sha256', $tmpPath);
    if ($digest === false) {
        @unlink($tmpPath);
        return $errOut('io_error', 'failed hashing archive');
    }
    $archiveSize = @filesize($tmpPath);
    if ($archiveSize === false) {
        $archiveSize = $offset;
    }

    if (!$overwrite && (@file_exists($outputEff) || @is_link($outputEff))) {
        @unlink($tmpPath);
        return $errOut('output_exists', 'output already exists: ' . $outputEff);
    }

    $moved = @rename($tmpPath, $outputEff);
    if (!$moved && $overwrite) {
        @unlink($outputEff);
        $moved = @rename($tmpPath, $outputEff);
    }
    if (!$moved) {
        @unlink($tmpPath);
        return $errOut('io_error', 'failed to move archive into place: ' . $outputEff);
    }
    @chmod($outputEff, 0644);

    $durationMs = (int) round(microtime(true) * 1000) - $startMs;
    if ($durationMs < 0) {
        $durationMs = 0;
    }

    return array(
        'ok' => '1',
        'archive' => $outputEff,
        'format' => 'zip',
        'files' => (string) $filesCount,
        'directories' => (string) $dirsCount,
        'skipped' => (string) $skipped,
        'size' => (string) $archiveSize,
        'sha256' => strtolower($digest),
        'duration_ms' => (string) $durationMs,
        'encrypted' => ($zipPassword !== null) ? '1' : '0',
    );
};
