<?php

/**
 * NoOne Archive Pack Plugin (archive.pack v1.0.0) for PHP 5.3 - 8.x.
 * Compresses target files and directories into a standard PKZIP archive with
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
    if ($action !== 'compress') {
        return $errOut('invalid_action', 'unsupported action: ' . $action);
    }

    $format = strtolower(trim($argStr('format', '')));
    if ($format === '') {
        $format = 'zip';
    }
    if ($format !== 'zip') {
        return $errOut('unsupported_format', 'unsupported archive format: ' . $format);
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
        );
        $dirsCount++;
        return 1;
    };

    $addFileEntry = function ($filePath, $rawName) use (
        &$fp, &$entries, &$seenNames, &$filesCount, &$skipped, &$offset, &$failCode, &$failMsg,
        $maxFiles, $level, $canDeflateStream, $canGzDeflate,
        $sanitizeEntryPath, $dosDateTime, $writeAll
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
                0x0800,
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
    );
};
