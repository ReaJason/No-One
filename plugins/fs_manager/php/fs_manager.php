<?php
/**
 * NoOne Official File Manager Plugin (fs.manager v1.0.0) for PHP 5.3 - 8.x.
 * Zero external dependencies; fully stateless for PHP-FPM compatibility.
 */
return function ($action, $args) {
    if ($action === 'close') return array();
    if ($action !== 'exec') throw new InvalidArgumentException('unsupported action: ' . $action);

    $maxWriteBytes = 524288;
    $maxReadBytes = 524288;
    $defReadBytes = 65536;
    $maxReadLines = 1000;
    $defReadLines = 200;
    $maxChunkBytes = 1048576;
    $defChunkBytes = 262144;
    $maxPageSize = 500;
    $defPageSize = 100;

    $argStr = function ($k, $def) use ($args) {
        return (isset($args[$k]) && $args[$k] !== '') ? (string) $args[$k] : $def;
    };
    $argInt = function ($k, $def) use ($argStr) {
        $s = $argStr($k, '');
        return ($s !== '' && is_numeric($s)) ? (int) $s : $def;
    };
    $errOut = function ($code, $msg) {
        return array('ok' => '0', 'error_code' => $code, 'error_message' => (string) $msg);
    };
    $byteLen = function ($s) {
        return function_exists('mb_strlen') ? mb_strlen($s, '8bit') : strlen($s);
    };
    $normPath = function ($p) {
        $p = str_replace('\\', '/', $p);
        $isAbs = (strlen($p) > 0 && $p[0] === '/');
        if (!$isAbs && !preg_match('/^[A-Za-z]:\//', $p)) {
            $cwd = @getcwd();
            if ($cwd) $p = str_replace('\\', '/', $cwd) . '/' . $p;
            $isAbs = (strlen($p) > 0 && $p[0] === '/');
        }
        $drive = '';
        if (preg_match('/^([A-Za-z]:)\/(.*)$/', $p, $m)) {
            $drive = $m[1];
            $p = '/' . $m[2];
            $isAbs = true;
        }
        $parts = explode('/', $p);
        $stack = array();
        foreach ($parts as $seg) {
            if ($seg === '' || $seg === '.') continue;
            if ($seg === '..') {
                if (count($stack) > 0) array_pop($stack);
            } else {
                $stack[] = $seg;
            }
        }
        return $drive . ($isAbs ? '/' : '') . implode('/', $stack);
    };
    $isDanglingLink = function ($p) use ($normPath) {
        $abs = $normPath($p !== '' ? $p : (@getcwd() ?: '/'));
        return (@is_link($abs) && @realpath($abs) === false);
    };
    $resolvePath = function ($p) use ($normPath) {
        $abs = $normPath($p !== '' ? $p : (@getcwd() ?: '/'));
        $real = @realpath($abs);
        if ($real !== false) return str_replace('\\', '/', $real);
        $segs = array();
        $cur = $abs;
        while (true) {
            $parent = dirname($cur);
            if ($parent === $cur) return $abs;
            array_unshift($segs, basename($cur));
            $cur = $parent;
            $rp = @realpath($cur);
            if ($rp !== false) {
                $base = rtrim(str_replace('\\', '/', $rp), '/');
                return ($base === '' ? '' : $base) . '/' . implode('/', $segs);
            }
        }
    };
    $isRoot = function ($p) {
        $p = str_replace('\\', '/', $p);
        return ($p === '/' || preg_match('/^[A-Za-z]:\/?$/', $p) === 1);
    };
    $isWithinRoots = function ($resolved, $allowedRaw) use ($resolvePath) {
        if ($allowedRaw === '') return true;
        $lines = explode("\n", $allowedRaw);
        $roots = array();
        foreach ($lines as $l) {
            $l = trim($l);
            if ($l !== '') $roots[] = $l;
        }
        if (count($roots) === 0) return true;
        $target = rtrim(str_replace('\\', '/', $resolved), '/');
        if ($target === '') $target = '/';
        foreach ($roots as $r) {
            $nr = rtrim($resolvePath($r), '/');
            if ($nr === '') $nr = '/';
            if ($target === $nr) return true;
            $prefix = ($nr === '/') ? '/' : ($nr . '/');
            if (strpos($target, $prefix) === 0) return true;
        }
        return false;
    };
    $detectBinary = function ($buf) use ($byteLen) {
        $n = min($byteLen($buf), 8192);
        if ($n === 0) return false;
        $ctrl = 0;
        for ($i = 0; $i < $n; $i++) {
            $b = ord($buf[$i]);
            if ($b === 0) return true;
            if ($b < 7 || ($b > 13 && $b < 32 && $b !== 27)) $ctrl++;
        }
        return ($ctrl / $n) > 0.1;
    };

    $op = $argStr('action', '');
    $allowedRoots = $argStr('allowed_roots', '');

    if ($op === 'list') {
        $rawPath = $argStr('path', '');
        if ($rawPath === '') $rawPath = @getcwd() ?: '/';
        $page = max(1, $argInt('page', 1));
        $pageSize = max(1, min($maxPageSize, $argInt('page_size', $defPageSize)));
        $sortBy = $argStr('sort', 'name');
        $order = ($argStr('order', 'asc') === 'desc') ? 'desc' : 'asc';

        $resolved = $resolvePath($rawPath);
        if (!$isWithinRoots($resolved, $allowedRoots)) {
            return $errOut('permission_denied', 'path outside allowed_roots');
        }
        if (!@file_exists($resolved)) return $errOut('path_not_found', 'path not found');
        if (!@is_dir($resolved)) return $errOut('not_a_directory', 'path is not a directory');
        $items = @scandir($resolved);
        if ($items === false) return $errOut('permission_denied', 'cannot read directory');
        if (count($items) > 50002) return $errOut('payload_too_large', 'directory exceeds 50000 entry listing cap');

        $entries = array();
        $base = ($resolved === '/') ? '' : rtrim($resolved, '/');
        foreach ($items as $name) {
            if ($name === '.' || $name === '..') continue;
            $full = $base . '/' . $name;
            $isLink = @is_link($full);
            $symTarget = $isLink ? ((string) @readlink($full)) : '';
            $isDir = @is_dir($full);
            $isFile = @is_file($full);
            $type = $isDir ? 'dir' : ($isFile ? 'file' : ($isLink ? 'symlink' : 'other'));
            $sz = $isDir ? 0 : (int) (@filesize($full) ?: 0);
            $mt = (int) (@filemtime($full) ?: 0);
            $entries[] = array(
                'name' => $name,
                'path' => $full,
                'type' => $type,
                'size' => $sz,
                'mtime' => $mt,
                'readable' => @is_readable($full),
                'writable' => @is_writable($full),
                'symlink_target' => $symTarget,
            );
        }

        $mult = ($order === 'desc') ? -1 : 1;
        usort($entries, function ($a, $b) use ($sortBy, $mult) {
            $cmp = 0;
            if ($sortBy === 'size') {
                $cmp = ($a['size'] < $b['size']) ? -1 : (($a['size'] > $b['size']) ? 1 : 0);
            } elseif ($sortBy === 'mtime') {
                $cmp = ($a['mtime'] < $b['mtime']) ? -1 : (($a['mtime'] > $b['mtime']) ? 1 : 0);
            } else {
                $cmp = strcmp($a['name'], $b['name']);
            }
            if ($cmp !== 0) return $cmp * $mult;
            return strcmp($a['name'], $b['name']);
        });

        $total = count($entries);
        $start = ($page - 1) * $pageSize;
        $slice = ($start < $total) ? array_slice($entries, $start, $pageSize) : array();
        $hasMore = ($start + count($slice)) < $total;
        $parentPath = $isRoot($resolved) ? '' : str_replace('\\', '/', dirname($resolved));

        return array(
            'ok' => '1',
            'resolved_path' => $resolved,
            'parent_path' => $parentPath,
            'total' => (string) $total,
            'page' => (string) $page,
            'page_size' => (string) $pageSize,
            'has_more' => $hasMore ? '1' : '0',
            'entries' => json_encode($slice),
        );
    }

    if ($op === 'read') {
        $rawPath = $argStr('path', '');
        if ($rawPath === '') return $errOut('invalid_argument', 'path is required');
        if ($isDanglingLink($rawPath)) return $errOut('permission_denied', 'refusing unresolved symlink');
        $mode = $argStr('mode', 'bytes');
        $resolved = $resolvePath($rawPath);
        if (!$isWithinRoots($resolved, $allowedRoots)) {
            return $errOut('permission_denied', 'path outside allowed_roots');
        }
        if (!@file_exists($resolved)) return $errOut('path_not_found', 'path not found');
        if (@is_dir($resolved)) return $errOut('not_a_file', 'path is a directory');
        if (!@is_readable($resolved)) return $errOut('permission_denied', 'file not readable');

        $fileSize = (int) @filesize($resolved);
        $fp = @fopen($resolved, 'rb');
        if ($fp === false) return $errOut('permission_denied', 'cannot open file');

        if ($mode === 'lines') {
            $startLine = max(1, $argInt('start_line', 1));
            $maxLines = max(1, min($maxReadLines, $argInt('limit', $defReadLines)));
            $probe = ($fileSize > 0) ? (string) @fread($fp, min(8192, $fileSize)) : '';
            if ($detectBinary($probe)) {
                fclose($fp);
                return array(
                    'ok' => '1',
                    'resolved_path' => $resolved,
                    'file_size' => (string) $fileSize,
                    'offset' => '0',
                    'next_offset' => (string) $byteLen($probe),
                    'eof' => ($byteLen($probe) >= $fileSize) ? '1' : '0',
                    'is_binary' => '1',
                    'encoding' => 'binary',
                    'content' => $probe,
                );
            }
            rewind($fp);
            $curLine = 1;
            $out = '';
            $outBytes = 0;
            $linesRead = 0;
            $hitCap = false;
            while (!feof($fp) && $linesRead < $maxLines) {
                $lineBuf = '';
                $lineLen = 0;
                $lineFinished = false;
                while (!feof($fp)) {
                    $seg = fgets($fp, 65537);
                    if ($seg === false) break;
                    $sl = $byteLen($seg);
                    $hasNL = ($sl > 0 && $seg[$sl - 1] === "\n");
                    if ($curLine >= $startLine) {
                        if ($lineLen + $sl > $maxReadBytes) {
                            if ($linesRead === 0) {
                                fclose($fp);
                                return $errOut('payload_too_large', 'single line exceeds 512 KiB; use bytes mode');
                            }
                            $hitCap = true;
                            break;
                        }
                        $lineBuf .= $seg;
                        $lineLen += $sl;
                    }
                    if ($hasNL) {
                        $lineFinished = true;
                        break;
                    }
                }
                if ($hitCap) break;
                if ($lineLen === 0 && !$lineFinished) break;
                if ($curLine >= $startLine) {
                    if ($outBytes + $lineLen > $maxReadBytes) {
                        if ($linesRead === 0) {
                            fclose($fp);
                            return $errOut('payload_too_large', 'single line exceeds 512 KiB; use bytes mode');
                        }
                        $hitCap = true;
                        break;
                    }
                    $out .= $lineBuf;
                    $outBytes += $lineLen;
                    $linesRead++;
                }
                $curLine++;
            }
            $atEof = feof($fp);
            if (!$hitCap && !$atEof) {
                $pos = ftell($fp);
                if ($pos !== false && $pos >= $fileSize) $atEof = true;
            }
            $eof = (!$hitCap && $atEof);
            fclose($fp);
            return array(
                'ok' => '1',
                'resolved_path' => $resolved,
                'file_size' => (string) $fileSize,
                'offset' => (string) $startLine,
                'next_offset' => (string) ($startLine + $linesRead),
                'eof' => $eof ? '1' : '0',
                'is_binary' => '0',
                'encoding' => 'utf-8',
                'content' => $out,
            );
        }

        $offset = $argInt('offset', 0);
        $limit = max(1, min($maxReadBytes, $argInt('limit', $defReadBytes)));
        if ($offset < 0 || $offset > $fileSize) {
            fclose($fp);
            return $errOut('invalid_range', 'offset out of range');
        }
        $toRead = min($limit, $fileSize - $offset);
        if ($offset > 0) fseek($fp, $offset, SEEK_SET);
        $content = ($toRead > 0) ? (string) @fread($fp, $toRead) : '';
        $isBin = $detectBinary($content);
        if (!$isBin && $offset > 0 && $fileSize > 0) {
            rewind($fp);
            $head = (string) @fread($fp, min(8192, $fileSize));
            $isBin = $detectBinary($head);
        }
        fclose($fp);
        $nextOffset = $offset + $byteLen($content);
        return array(
            'ok' => '1',
            'resolved_path' => $resolved,
            'file_size' => (string) $fileSize,
            'offset' => (string) $offset,
            'next_offset' => (string) $nextOffset,
            'eof' => ($nextOffset >= $fileSize) ? '1' : '0',
            'is_binary' => $isBin ? '1' : '0',
            'encoding' => $isBin ? 'binary' : 'utf-8',
            'content' => $content,
        );
    }

    if ($op === 'write') {
        $rawPath = $argStr('path', '');
        if ($rawPath === '') return $errOut('invalid_argument', 'path is required');
        if ($isDanglingLink($rawPath)) return $errOut('permission_denied', 'refusing to write through unresolved symlink');
        $content = isset($args['content']) ? (string) $args['content'] : '';
        $cLen = $byteLen($content);
        if ($cLen > $maxWriteBytes) return $errOut('payload_too_large', 'content exceeds 512 KiB');
        $createParents = ($argStr('create_parents', '0') === '1');
        $overwrite = ($argStr('overwrite', '1') !== '0');

        $resolved = $resolvePath($rawPath);
        if (!$isWithinRoots($resolved, $allowedRoots)) {
            return $errOut('permission_denied', 'path outside allowed_roots');
        }
        if (@is_dir($resolved)) return $errOut('not_a_file', 'target is a directory');
        if (@file_exists($resolved) && !$overwrite) return $errOut('already_exists', 'file already exists');

        $parent = dirname($resolved);
        if (!@is_dir($parent)) {
            if (!$createParents) return $errOut('path_not_found', 'parent directory does not exist');
            if (!@mkdir($parent, 0755, true)) return $errOut('permission_denied', 'failed to create parent directory');
        }
        $written = @file_put_contents($resolved, $content, LOCK_EX);
        if ($written === false) return $errOut('permission_denied', 'failed to write file');
        $real = @realpath($resolved) ?: $resolved;
        return array(
            'ok' => '1',
            'resolved_path' => str_replace('\\', '/', $real),
            'bytes_written' => (string) $written,
            'mtime' => (string) ((int) @filemtime($resolved)),
        );
    }

    if ($op === 'upload') {
        $rawPath = $argStr('path', '');
        $uploadId = $argStr('upload_id', '');
        $offset = $argInt('offset', -1);
        $isLast = ($argStr('is_last', '0') === '1');
        $expectedSha = strtolower($argStr('expected_sha256', ''));
        $createParents = ($argStr('create_parents', '0') === '1');
        $chunk = isset($args['chunk']) ? (string) $args['chunk'] : '';
        $chunkLen = $byteLen($chunk);

        if ($rawPath === '') return $errOut('invalid_argument', 'path is required');
        if ($isDanglingLink($rawPath)) return $errOut('permission_denied', 'refusing to upload through unresolved symlink');
        if (preg_match('/^[A-Za-z0-9._-]{1,64}$/', $uploadId) !== 1) return $errOut('invalid_argument', 'invalid upload_id');
        if ($offset < 0) return $errOut('invalid_range', 'offset must be >= 0');
        if ($chunkLen > $maxChunkBytes) return $errOut('payload_too_large', 'chunk exceeds 1 MiB');

        $resolved = $resolvePath($rawPath);
        if (!$isWithinRoots($resolved, $allowedRoots)) {
            return $errOut('permission_denied', 'path outside allowed_roots');
        }
        $tmpPath = rtrim(sys_get_temp_dir(), '/\\') . '/noone-upload-' . $uploadId . '.part';
        if ($offset === 0) {
            if (@file_put_contents($tmpPath, $chunk, LOCK_EX) === false) {
                return $errOut('io_error', 'failed to write upload temp file');
            }
        } else {
            if (!@file_exists($tmpPath)) return $errOut('invalid_range', 'upload session not found');
            $curSz = (int) @filesize($tmpPath);
            if ($curSz !== $offset) return $errOut('invalid_range', 'offset mismatch');
            if (@file_put_contents($tmpPath, $chunk, FILE_APPEND | LOCK_EX) === false) {
                return $errOut('io_error', 'failed to append upload chunk');
            }
        }
        $received = $offset + $chunkLen;
        if (!$isLast) {
            return array(
                'ok' => '1',
                'resolved_path' => $resolved,
                'received_bytes' => (string) $received,
                'finished' => '0',
            );
        }
        $actualSha = @hash_file('sha256', $tmpPath);
        if ($expectedSha !== '' && $actualSha !== $expectedSha) {
            @unlink($tmpPath);
            return $errOut('checksum_mismatch', 'sha256 mismatch');
        }
        $parent = dirname($resolved);
        if (!@is_dir($parent)) {
            if (!$createParents) {
                @unlink($tmpPath);
                return $errOut('path_not_found', 'parent directory does not exist');
            }
            if (!@mkdir($parent, 0755, true)) {
                @unlink($tmpPath);
                return $errOut('permission_denied', 'failed to create parent directory');
            }
        }
        if (!@rename($tmpPath, $resolved)) {
            $localTmp = $parent . '/.noone-tmp-' . $uploadId;
            if (!@copy($tmpPath, $localTmp) || !@rename($localTmp, $resolved)) {
                @unlink($localTmp);
                @unlink($tmpPath);
                return $errOut('permission_denied', 'failed to commit uploaded file');
            }
            @unlink($tmpPath);
        }
        $real = @realpath($resolved) ?: $resolved;
        return array(
            'ok' => '1',
            'resolved_path' => str_replace('\\', '/', $real),
            'received_bytes' => (string) $received,
            'finished' => '1',
            'sha256' => (string) $actualSha,
        );
    }

    if ($op === 'download') {
        $rawPath = $argStr('path', '');
        if ($rawPath === '') return $errOut('invalid_argument', 'path is required');
        $offset = $argInt('offset', 0);
        $chunkSize = max(1, min($maxChunkBytes, $argInt('chunk_size', $defChunkBytes)));
        $withSha = ($argStr('with_sha256', '0') === '1');

        $resolved = $resolvePath($rawPath);
        if (!$isWithinRoots($resolved, $allowedRoots)) {
            return $errOut('permission_denied', 'path outside allowed_roots');
        }
        if (!@file_exists($resolved)) return $errOut('path_not_found', 'path not found');
        if (@is_dir($resolved)) return $errOut('not_a_file', 'path is a directory');
        if (!@is_readable($resolved)) return $errOut('permission_denied', 'file not readable');

        $fileSize = (int) @filesize($resolved);
        $mtime = (int) @filemtime($resolved);
        if ($offset < 0 || $offset > $fileSize) return $errOut('invalid_range', 'offset out of range');

        $toRead = min($chunkSize, $fileSize - $offset);
        $fp = @fopen($resolved, 'rb');
        if ($fp === false) return $errOut('permission_denied', 'cannot open file');
        if ($offset > 0) fseek($fp, $offset, SEEK_SET);
        $chunk = ($toRead > 0) ? (string) @fread($fp, $toRead) : '';
        fclose($fp);

        $nextOffset = $offset + $byteLen($chunk);
        $eof = ($nextOffset >= $fileSize);
        $resp = array(
            'ok' => '1',
            'resolved_path' => $resolved,
            'file_size' => (string) $fileSize,
            'mtime' => (string) $mtime,
            'offset' => (string) $offset,
            'next_offset' => (string) $nextOffset,
            'eof' => $eof ? '1' : '0',
            'chunk' => $chunk,
        );
        if ($withSha && $eof) {
            $resp['sha256'] = (string) @hash_file('sha256', $resolved);
        }
        return $resp;
    }

    if ($op === 'delete') {
        $rawPath = $argStr('path', '');
        if ($rawPath === '') return $errOut('invalid_argument', 'path is required');
        $recursive = ($argStr('recursive', '0') === '1');

        $abs = $normPath($rawPath);
        if ($isRoot($abs)) return $errOut('permission_denied', 'refusing to delete root directory');
        $parentReal = $resolvePath(dirname($abs));
        $base = ($parentReal === '/') ? '' : rtrim($parentReal, '/');
        $target = $base . '/' . basename($abs);
        if ($isRoot($target)) return $errOut('permission_denied', 'refusing to delete root directory');
        if (!$isWithinRoots($parentReal, $allowedRoots) || !$isWithinRoots($target, $allowedRoots)) {
            return $errOut('permission_denied', 'path outside allowed_roots');
        }
        if (!@file_exists($target) && !@is_link($target)) {
            return $errOut('path_not_found', 'path not found');
        }
        if (@is_link($target) || !@is_dir($target)) {
            if (!@unlink($target)) return $errOut('permission_denied', 'failed to delete file');
            return array('ok' => '1', 'resolved_path' => $target, 'deleted_count' => '1');
        }
        $items = @scandir($target);
        if ($items === false) return $errOut('permission_denied', 'cannot read directory');
        $children = array();
        foreach ($items as $it) {
            if ($it !== '.' && $it !== '..') $children[] = $it;
        }
        if (count($children) > 0 && !$recursive) {
            return $errOut('dir_not_empty', 'directory is not empty');
        }
        $delTree = null;
        $delTree = function ($dir) use (&$delTree) {
            $cnt = 0;
            $list = @scandir($dir);
            if (is_array($list)) {
                foreach ($list as $it) {
                    if ($it === '.' || $it === '..') continue;
                    $sub = $dir . '/' . $it;
                    if (@is_dir($sub) && !@is_link($sub)) {
                        $cnt += $delTree($sub);
                    } else {
                        if (!@unlink($sub)) throw new RuntimeException('failed to delete ' . $sub);
                        $cnt++;
                    }
                }
            }
            if (!@rmdir($dir)) throw new RuntimeException('failed to remove dir ' . $dir);
            return $cnt + 1;
        };
        try {
            $cnt = $delTree($target);
            return array('ok' => '1', 'resolved_path' => $target, 'deleted_count' => (string) $cnt);
        } catch (Exception $e) {
            return $errOut('permission_denied', $e->getMessage());
        }
    }

    if ($op === 'mkdir') {
        $rawPath = $argStr('path', '');
        if ($rawPath === '') return $errOut('invalid_argument', 'path is required');
        if ($isDanglingLink($rawPath)) return $errOut('permission_denied', 'refusing unresolved symlink');
        $createParents = ($argStr('create_parents', '1') !== '0');

        $resolved = $resolvePath($rawPath);
        if (!$isWithinRoots($resolved, $allowedRoots)) {
            return $errOut('permission_denied', 'path outside allowed_roots');
        }
        if (@file_exists($resolved) || @is_link($resolved)) {
            return $errOut('already_exists', 'path already exists');
        }
        $parent = dirname($resolved);
        if (!@is_dir($parent)) {
            if (!$createParents) return $errOut('path_not_found', 'parent directory does not exist');
        }
        if (!@mkdir($resolved, 0755, $createParents)) {
            return $errOut('permission_denied', 'failed to create directory');
        }
        $real = @realpath($resolved) ?: $resolved;
        return array(
            'ok' => '1',
            'resolved_path' => str_replace('\\', '/', $real),
        );
    }

    if ($op === 'rename') {
        $rawSrc = $argStr('path', '');
        $rawDst = $argStr('new_path', '');
        if ($rawSrc === '' || $rawDst === '') return $errOut('invalid_argument', 'path and new_path are required');
        $overwrite = ($argStr('overwrite', '0') === '1');

        $srcAbs = $normPath($rawSrc);
        $dstAbs = $normPath($rawDst);
        if ($isRoot($srcAbs) || $isRoot($dstAbs)) {
            return $errOut('permission_denied', 'refusing to rename root directory');
        }
        $srcParentReal = $resolvePath(dirname($srcAbs));
        $srcBase = ($srcParentReal === '/') ? '' : rtrim($srcParentReal, '/');
        $srcTarget = $srcBase . '/' . basename($srcAbs);

        $dstParentReal = $resolvePath(dirname($dstAbs));
        $dstBase = ($dstParentReal === '/') ? '' : rtrim($dstParentReal, '/');
        $dstTarget = $dstBase . '/' . basename($dstAbs);

        if ($isRoot($srcTarget) || $isRoot($dstTarget)) {
            return $errOut('permission_denied', 'refusing to rename root directory');
        }
        if (
            !$isWithinRoots($srcParentReal, $allowedRoots) ||
            !$isWithinRoots($srcTarget, $allowedRoots) ||
            !$isWithinRoots($dstParentReal, $allowedRoots) ||
            !$isWithinRoots($dstTarget, $allowedRoots)
        ) {
            return $errOut('permission_denied', 'path outside allowed_roots');
        }
        if (!@file_exists($srcTarget) && !@is_link($srcTarget)) {
            return $errOut('path_not_found', 'source path not found');
        }
        if ($srcTarget === $dstTarget) {
            return array('ok' => '1', 'resolved_path' => $dstTarget);
        }
        if (!@is_dir($dstParentReal)) {
            return $errOut('path_not_found', 'destination parent directory does not exist');
        }
        if (@is_dir($srcTarget) && !@is_link($srcTarget) && strpos($dstTarget, rtrim($srcTarget, '/') . '/') === 0) {
            return $errOut('invalid_argument', 'cannot move directory into itself');
        }
        if ((@file_exists($dstTarget) || @is_link($dstTarget)) && !$overwrite) {
            return $errOut('already_exists', 'destination already exists');
        }
        if (!@rename($srcTarget, $dstTarget)) {
            return $errOut('permission_denied', 'failed to rename path');
        }
        return array(
            'ok' => '1',
            'resolved_path' => $dstTarget,
        );
    }

    return $errOut('invalid_argument', 'unknown action: ' . $op);
};
