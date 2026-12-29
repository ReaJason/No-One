<?php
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
    $parseAttrUint = function ($s) {
        $s = (string) $s;
        if ($s === '' || preg_match('/^[0-9]+$/', $s) !== 1) return false;
        $s = ltrim($s, '0');
        if ($s === '') return 0;
        $max = (string) PHP_INT_MAX;
        if (strlen($s) > strlen($max) || (strlen($s) === strlen($max) && strcmp($s, $max) > 0)) return false;
        return (int) $s;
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
            $at = @fileatime($full);
            $atime = ($at === false) ? 0 : (int) $at;
            $perms = @fileperms($full);
            $modeBits = ($perms === false) ? -1 : ((int) $perms & 07777);
            $entries[] = array(
                'name' => $name,
                'path' => $full,
                'type' => $type,
                'size' => $sz,
                'mtime' => $mt,
                'atime' => $atime,
                'mode' => $modeBits,
                'executable' => @is_executable($full),
                'readable' => @is_readable($full),
                'writable' => @is_writable($full),
                'symlink_target' => $symTarget,
            );
        }

        $mult = ($order === 'desc') ? -1 : 1;
        usort($entries, function ($a, $b) use ($sortBy, $mult) {
            $aDir = ($a['type'] === 'dir') ? 0 : 1;
            $bDir = ($b['type'] === 'dir') ? 0 : 1;
            if ($aDir !== $bDir) return $aDir - $bDir;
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
                    'content' => new NoOneBytes($probe),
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
                'content' => new NoOneBytes($out),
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
            'content' => new NoOneBytes($content),
        );
    }

    if ($op === 'write') {
        $rawPath = $argStr('path', '');
        if ($rawPath === '') return $errOut('invalid_argument', 'path is required');
        if ($isDanglingLink($rawPath)) return $errOut('permission_denied', 'refusing to write through unresolved symlink');
        $content = $argStr('content', '');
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
        $abortUpload = ($argStr('abort', '0') === '1');
        $probeUpload = ($argStr('probe', '0') === '1');
        $hn = @php_uname('n');
        if (!is_string($hn)) $hn = '';
        $nodeId = substr(md5($hn . '|' . sys_get_temp_dir()), 0, 16);
        $expectedNodeId = $argStr('expected_node_id', '');
        if ($expectedNodeId !== '' && strtolower($expectedNodeId) !== $nodeId) {
            return $errOut('node_mismatch', 'upload routed to different backend node: expected ' . $expectedNodeId . ', got ' . $nodeId);
        }
        if (preg_match('/^[A-Za-z0-9._-]{1,64}$/', $uploadId) !== 1) return $errOut('invalid_argument', 'invalid upload_id');

        $stagingMode = strtolower($argStr('staging_mode', 'system_tmp'));
        if ($stagingMode !== 'system_tmp' && $stagingMode !== 'target_dir' && $stagingMode !== 'custom_dir' && $stagingMode !== 'in_place') {
            return $errOut('invalid_argument', 'unsupported staging_mode: ' . $stagingMode);
        }

        $resolved = '';
        $parentDir = '';
        $resolvedStagingDir = '';
        $tmpPath = '';
        if ($stagingMode === 'system_tmp') {
            $tmpPath = rtrim(sys_get_temp_dir(), '/\\') . '/.upl-' . $uploadId . '.part';
        } elseif ($stagingMode === 'target_dir' || $stagingMode === 'in_place') {
            if ($rawPath === '') return $errOut('invalid_argument', 'path is required');
            if ($isDanglingLink($rawPath)) return $errOut('permission_denied', 'refusing to upload through unresolved symlink');
            $resolved = $resolvePath($rawPath);
            if (!$isWithinRoots($resolved, $allowedRoots)) {
                return $errOut('permission_denied', 'path outside allowed_roots');
            }
            $parentDir = str_replace('\\', '/', dirname($resolved));
            if ($stagingMode === 'target_dir') {
                $tmpPath = rtrim($parentDir, '/\\') . '/.upl-' . $uploadId . '.part';
            }
        } else {
            $stagingDir = $argStr('staging_dir', '');
            if ($stagingDir === '') return $errOut('invalid_argument', 'staging_dir is required');
            $hasTrav = false;
            foreach (explode('/', str_replace('\\', '/', $stagingDir)) as $seg) {
                if ($seg === '..') {
                    $hasTrav = true;
                    break;
                }
            }
            if ($hasTrav) return $errOut('invalid_argument', 'staging_dir must not contain traversal segments');
            if ($isDanglingLink($stagingDir)) return $errOut('permission_denied', 'refusing unresolved symlink staging_dir');
            $resolvedStagingDir = $resolvePath($stagingDir);
            if (!$isWithinRoots($resolvedStagingDir, $allowedRoots)) {
                return $errOut('permission_denied', 'staging_dir outside allowed_roots');
            }
            $tmpPath = rtrim($resolvedStagingDir, '/\\') . '/.upl-' . $uploadId . '.part';
        }

        if ($abortUpload) {
            if ($stagingMode === 'in_place') {
                if ($argStr('abort_unlink', '0') === '1' && @file_exists($resolved) && !@is_link($resolved) && @is_file($resolved)) {
                    @unlink($resolved);
                }
                return array('ok' => '1', 'aborted' => '1', 'node_id' => $nodeId);
            }
            if ($stagingMode === 'target_dir' && !@is_dir($parentDir)) {
                return array('ok' => '1', 'aborted' => '1', 'node_id' => $nodeId);
            }
            if ($stagingMode === 'custom_dir' && !@is_dir($resolvedStagingDir)) {
                return array('ok' => '1', 'aborted' => '1', 'node_id' => $nodeId);
            }
            if (@file_exists($tmpPath) && !@is_link($tmpPath)) @unlink($tmpPath);
            return array('ok' => '1', 'aborted' => '1', 'node_id' => $nodeId);
        }
        if ($probeUpload) {
            if ($stagingMode === 'in_place') {
                clearstatcache(true, $resolved);
                if (@is_link($resolved)) return $errOut('permission_denied', 'refusing symlink target file');
                if (!@file_exists($resolved)) return array('ok' => '1', 'exists' => '0', 'received_bytes' => '0', 'node_id' => $nodeId);
                if (!@is_file($resolved)) return $errOut('io_error', 'upload target path is not a regular file');
                $curSz = @filesize($resolved);
                if ($curSz === false) return $errOut('io_error', 'failed to stat upload target file');
                return array('ok' => '1', 'exists' => '1', 'received_bytes' => (string) ((int) $curSz), 'node_id' => $nodeId);
            }
            if ($stagingMode === 'target_dir' && !@is_dir($parentDir)) {
                return array('ok' => '1', 'exists' => '0', 'received_bytes' => '0', 'node_id' => $nodeId);
            }
            if ($stagingMode === 'custom_dir' && !@is_dir($resolvedStagingDir)) {
                return array('ok' => '1', 'exists' => '0', 'received_bytes' => '0', 'node_id' => $nodeId);
            }
            clearstatcache(true, $tmpPath);
            if (@is_link($tmpPath)) return $errOut('permission_denied', 'refusing symlink temp file');
            if (!@file_exists($tmpPath)) return array('ok' => '1', 'exists' => '0', 'received_bytes' => '0', 'node_id' => $nodeId);
            if (!@is_file($tmpPath)) return $errOut('io_error', 'upload temp path is not a regular file');
            $curSz = @filesize($tmpPath);
            if ($curSz === false) return $errOut('io_error', 'failed to stat upload temp file');
            return array('ok' => '1', 'exists' => '1', 'received_bytes' => (string) ((int) $curSz), 'node_id' => $nodeId);
        }

        $offset = $argInt('offset', -1);
        $isLast = ($argStr('is_last', '0') === '1');
        $expectedSha = strtolower($argStr('expected_sha256', ''));
        $expectedMd5 = strtolower($argStr('expected_md5', ''));
        $checksumAlgoReq = strtolower($argStr('checksum_algo', ''));
        $createParents = ($argStr('create_parents', '0') === '1');
        $overwrite = ($argStr('overwrite', '1') !== '0');
        $chunk = $argStr('chunk', '');
        $chunkLen = $byteLen($chunk);
        $chunkLenRaw = $argStr('chunk_len', '');
        $chunkMd5Req = $argStr('chunk_md5', '');

        if ($rawPath === '') return $errOut('invalid_argument', 'path is required');
        if ($isDanglingLink($rawPath)) return $errOut('permission_denied', 'refusing to upload through unresolved symlink');
        if ($offset < 0) return $errOut('invalid_range', 'offset must be >= 0');
        if ($chunkLen > $maxChunkBytes) return $errOut('payload_too_large', 'chunk exceeds 1 MiB');
        if ($chunkLenRaw !== '') {
            if (preg_match('/^[0-9]+$/', $chunkLenRaw) !== 1 || (int) $chunkLenRaw !== $chunkLen) {
                return $errOut('chunk_corrupted', 'chunk length mismatch: expected ' . $chunkLenRaw . ', got ' . $chunkLen);
            }
        }
        if ($chunkMd5Req !== '' && md5($chunk) !== strtolower($chunkMd5Req)) {
            return $errOut('chunk_corrupted', 'chunk md5 mismatch');
        }

        if ($resolved === '') {
            $resolved = $resolvePath($rawPath);
            if (!$isWithinRoots($resolved, $allowedRoots)) {
                return $errOut('permission_denied', 'path outside allowed_roots');
            }
        }
        if ($stagingMode !== 'in_place' && @is_link($tmpPath)) {
            return $errOut('permission_denied', 'refusing symlink temp file');
        }

        clearstatcache(true, $resolved);
        if ($stagingMode === 'in_place') {
            if ($offset === 0) {
                if (@is_dir($resolved)) return $errOut('not_a_file', 'target is a directory');
                if ((@file_exists($resolved) || @is_link($resolved)) && !$overwrite) {
                    return $errOut('already_exists', 'file already exists');
                }
                if (@is_link($resolved)) return $errOut('permission_denied', 'refusing symlink target file');
                if (!@is_dir($parentDir)) {
                    if (!$createParents) return $errOut('path_not_found', 'parent directory does not exist');
                    if (!@mkdir($parentDir, 0755, true)) return $errOut('permission_denied', 'failed to create parent directory');
                }
                if (@file_put_contents($resolved, $chunk, LOCK_EX) === false) {
                    return $errOut('io_error', 'failed to write upload file');
                }
            } else {
                if (@is_link($resolved)) return $errOut('permission_denied', 'refusing symlink target file');
                if (!@file_exists($resolved)) return $errOut('invalid_range', 'upload session not found');
                if (!@is_file($resolved)) return $errOut('io_error', 'upload target path is not a regular file');
                $curSz = (int) @filesize($resolved);
                if ($curSz !== $offset) return $errOut('invalid_range', 'expected offset ' . $curSz . ', got ' . $offset);
                if (@file_put_contents($resolved, $chunk, FILE_APPEND | LOCK_EX) === false) {
                    return $errOut('io_error', 'failed to append upload chunk');
                }
            }
        } else {
            if ($offset === 0) {
                if (@is_dir($resolved)) return $errOut('not_a_file', 'target is a directory');
                if ((@file_exists($resolved) || @is_link($resolved)) && !$overwrite) {
                    return $errOut('already_exists', 'file already exists');
                }
                $preParent = dirname($resolved);
                if (!@is_dir($preParent) && !$createParents) {
                    return $errOut('path_not_found', 'parent directory does not exist');
                }
                if ($stagingMode === 'target_dir' && !@is_dir($parentDir)) {
                    if (!$createParents) return $errOut('path_not_found', 'parent directory does not exist');
                    if (!@mkdir($parentDir, 0755, true)) return $errOut('permission_denied', 'failed to create parent directory');
                } elseif ($stagingMode === 'custom_dir') {
                    clearstatcache(true, $resolvedStagingDir);
                    if (@file_exists($resolvedStagingDir)) {
                        if (!@is_dir($resolvedStagingDir)) return $errOut('not_a_directory', 'staging_dir is not a directory');
                    } else {
                        if (!$createParents) return $errOut('path_not_found', 'staging_dir does not exist');
                        if (!@mkdir($resolvedStagingDir, 0755, true)) return $errOut('permission_denied', 'failed to create staging_dir');
                    }
                }
                if (@file_put_contents($tmpPath, $chunk, LOCK_EX) === false) {
                    return $errOut('io_error', 'failed to write upload temp file');
                }
                @chmod($tmpPath, 0600);
            } else {
                clearstatcache(true, $tmpPath);
                if (!@file_exists($tmpPath)) return $errOut('invalid_range', 'upload session not found');
                $curSz = (int) @filesize($tmpPath);
                if ($curSz !== $offset) return $errOut('invalid_range', 'expected offset ' . $curSz . ', got ' . $offset);
                if (@file_put_contents($tmpPath, $chunk, FILE_APPEND | LOCK_EX) === false) {
                    return $errOut('io_error', 'failed to append upload chunk');
                }
            }
        }
        $received = $offset + $chunkLen;
        if (!$isLast) {
            return array(
                'ok' => '1',
                'resolved_path' => $resolved,
                'received_bytes' => (string) $received,
                'finished' => '0',
                'node_id' => $nodeId,
            );
        }

        $hashPath = ($stagingMode === 'in_place') ? $resolved : $tmpPath;
        $algo = $checksumAlgoReq;
        if ($algo === '') {
            $algo = ($expectedMd5 !== '' && $expectedSha === '') ? 'md5' : 'sha256';
        } elseif ($algo !== 'none' && $algo !== 'md5' && $algo !== 'sha256') {
            @unlink($hashPath);
            return $errOut('invalid_argument', 'unsupported checksum_algo: ' . $algo);
        }
        if ($algo === 'none' && ($expectedSha !== '' || $expectedMd5 !== '')) {
            $algo = ($expectedMd5 !== '' && $expectedSha === '') ? 'md5' : 'sha256';
        }

        $actualSha = '';
        $actualMd5 = '';
        if ($algo === 'sha256') {
            $hashRes = @hash_file('sha256', $hashPath);
            if ($hashRes === false) {
                @unlink($hashPath);
                return $errOut('io_error', 'failed to compute sha256 digest');
            }
            $actualSha = (string) $hashRes;
            if ($expectedSha !== '' && $actualSha !== $expectedSha) {
                @unlink($hashPath);
                return $errOut('checksum_mismatch', 'sha256 mismatch');
            }
        } elseif ($algo === 'md5') {
            $hashRes = function_exists('hash_file') ? @hash_file('md5', $hashPath) : @md5_file($hashPath);
            if ($hashRes === false) {
                @unlink($hashPath);
                return $errOut('io_error', 'failed to compute md5 digest');
            }
            $actualMd5 = (string) $hashRes;
            if ($expectedMd5 !== '' && $actualMd5 !== $expectedMd5) {
                @unlink($hashPath);
                return $errOut('checksum_mismatch', 'md5 mismatch');
            }
        }

        if ($stagingMode !== 'in_place') {
            clearstatcache(true, $resolved);
            if (@is_dir($resolved)) {
                @unlink($tmpPath);
                return $errOut('not_a_file', 'target is a directory');
            }
            if ((@file_exists($resolved) || @is_link($resolved)) && !$overwrite) {
                @unlink($tmpPath);
                return $errOut('already_exists', 'file already exists');
            }

            $targetMode = null;
            if (@file_exists($resolved) && !@is_link($resolved)) {
                $perms = @fileperms($resolved);
                if ($perms !== false) {
                    $targetMode = $perms & 0777;
                }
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
                $localTmp = $parent . '/.fs-tmp-' . $uploadId;
                if (!@copy($tmpPath, $localTmp) || !@rename($localTmp, $resolved)) {
                    @unlink($localTmp);
                    @unlink($tmpPath);
                    $errCode = @is_writable($parent) ? 'io_error' : 'permission_denied';
                    return $errOut($errCode, 'failed to commit uploaded file');
                }
                @unlink($tmpPath);
            }
            // Staging temp file uses 0600 in shared tmpdir; restore target or umask-default mode on commit.
            @chmod($resolved, $targetMode !== null ? $targetMode : (0666 & ~umask()));
        }

        $mtimeRaw = $argStr('mtime', '');
        $mtimeResp = null;
        if ($mtimeRaw !== '') {
            $mtimeVal = $parseAttrUint($mtimeRaw);
            if ($mtimeVal !== false && $mtimeVal > 0 && $mtimeVal <= 253402300799) {
                @touch($resolved, $mtimeVal);
                clearstatcache(true, $resolved);
                $mtimeResp = (string) ((int) @filemtime($resolved));
            }
        }
        $real = @realpath($resolved) ?: $resolved;
        $resp = array(
            'ok' => '1',
            'resolved_path' => str_replace('\\', '/', $real),
            'received_bytes' => (string) $received,
            'finished' => '1',
            'checksum_algo' => $algo,
            'node_id' => $nodeId,
        );
        if ($mtimeResp !== null) {
            $resp['mtime'] = $mtimeResp;
        }
        if ($actualSha !== '') {
            $resp['sha256'] = $actualSha;
            $resp['checksum'] = $actualSha;
        } elseif ($actualMd5 !== '') {
            $resp['md5'] = $actualMd5;
            $resp['checksum'] = $actualMd5;
        }
        return $resp;
    }

    if ($op === 'download') {
        $rawPath = $argStr('path', '');
        if ($rawPath === '') return $errOut('invalid_argument', 'path is required');
        if ($isDanglingLink($rawPath)) return $errOut('permission_denied', 'refusing unresolved symlink');
        $offset = $argInt('offset', 0);
        $chunkSize = max(1, min($maxChunkBytes, $argInt('chunk_size', $defChunkBytes)));
        $withSha = ($argStr('with_sha256', '0') === '1');
        $withMd5 = ($argStr('with_md5', '0') === '1');
        $withChunkMd5 = ($argStr('with_chunk_md5', '0') === '1');

        $resolved = $resolvePath($rawPath);
        if (!$isWithinRoots($resolved, $allowedRoots)) {
            return $errOut('permission_denied', 'path outside allowed_roots');
        }
        clearstatcache(true, $resolved);
        if (!@file_exists($resolved)) return $errOut('path_not_found', 'path not found');
        if (@is_dir($resolved)) return $errOut('not_a_file', 'path is a directory');
        if (!@is_readable($resolved)) return $errOut('permission_denied', 'file not readable');

        $fileSizeRaw = @filesize($resolved);
        if ($fileSizeRaw === false) return $errOut('io_error', 'failed to stat file size');
        $fileSize = (int) $fileSizeRaw;
        $mtime = (int) (@filemtime($resolved) ?: 0);
        if ($offset < 0 || $offset > $fileSize) return $errOut('invalid_range', 'offset out of range');

        $toRead = min($chunkSize, $fileSize - $offset);
        $fp = @fopen($resolved, 'rb');
        if ($fp === false) return $errOut('permission_denied', 'cannot open file');
        if ($offset > 0 && @fseek($fp, $offset, SEEK_SET) !== 0) {
            fclose($fp);
            return $errOut('io_error', 'failed to seek file');
        }
        $chunk = '';
        if ($toRead > 0) {
            $readRes = @fread($fp, $toRead);
            if ($readRes === false) {
                fclose($fp);
                return $errOut('io_error', 'failed to read file chunk');
            }
            $chunk = $readRes;
        }
        fclose($fp);

        $chunkLen = $byteLen($chunk);
        $nextOffset = $offset + $chunkLen;
        $eof = ($nextOffset >= $fileSize);
        $resp = array(
            'ok' => '1',
            'resolved_path' => $resolved,
            'file_size' => (string) $fileSize,
            'mtime' => (string) $mtime,
            'offset' => (string) $offset,
            'next_offset' => (string) $nextOffset,
            'eof' => $eof ? '1' : '0',
            'chunk_len' => (string) $chunkLen,
            'chunk' => new NoOneBytes($chunk),
        );
        if ($withChunkMd5) {
            $resp['chunk_md5'] = md5($chunk);
        }
        if ($eof) {
            if ($withSha) {
                $hashRes = @hash_file('sha256', $resolved);
                if ($hashRes === false) return $errOut('io_error', 'failed to compute sha256 digest');
                $resp['sha256'] = (string) $hashRes;
            }
            if ($withMd5) {
                $hashRes = function_exists('hash_file') ? @hash_file('md5', $resolved) : @md5_file($resolved);
                if ($hashRes === false) return $errOut('io_error', 'failed to compute md5 digest');
                $resp['md5'] = (string) $hashRes;
            }
        }
        return $resp;
    }

    if ($op === 'hash') {
        $rawPath = $argStr('path', '');
        if ($rawPath === '') return $errOut('invalid_argument', 'path is required');
        if ($isDanglingLink($rawPath)) return $errOut('permission_denied', 'refusing unresolved symlink');
        $algo = strtolower($argStr('algo', 'sha256'));
        if ($algo !== 'sha256' && $algo !== 'md5') {
            return $errOut('invalid_argument', 'unsupported checksum algo: ' . $algo);
        }
        $resolved = $resolvePath($rawPath);
        if (!$isWithinRoots($resolved, $allowedRoots)) {
            return $errOut('permission_denied', 'path outside allowed_roots');
        }
        clearstatcache(true, $resolved);
        if (!@file_exists($resolved)) return $errOut('path_not_found', 'path not found');
        if (@is_dir($resolved)) return $errOut('not_a_file', 'path is a directory');
        if (!@is_readable($resolved)) return $errOut('permission_denied', 'file not readable');
        $fileSizeRaw = @filesize($resolved);
        if ($fileSizeRaw === false) return $errOut('io_error', 'failed to stat file size');
        $mtime = (int) (@filemtime($resolved) ?: 0);
        if ($algo === 'md5') {
            $digest = function_exists('hash_file') ? @hash_file('md5', $resolved) : @md5_file($resolved);
        } else {
            $digest = @hash_file('sha256', $resolved);
        }
        if ($digest === false) {
            return $errOut('io_error', 'failed to compute ' . $algo . ' digest');
        }
        $resp = array(
            'ok' => '1',
            'resolved_path' => $resolved,
            'file_size' => (string) ((int) $fileSizeRaw),
            'mtime' => (string) $mtime,
            'checksum_algo' => $algo,
            'checksum' => (string) $digest,
        );
        $resp[$algo] = (string) $digest;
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

    if ($op === 'copy') {
        $rawSrc = $argStr('path', '');
        $rawDst = $argStr('new_path', $argStr('dest_path', ''));
        if ($rawSrc === '' || $rawDst === '') return $errOut('invalid_argument', 'path and new_path are required');
        $overwrite = ($argStr('overwrite', '0') === '1');
        $recursive = ($argStr('recursive', '1') !== '0');
        $createParents = ($argStr('create_parents', '0') === '1');

        $srcAbs = $normPath($rawSrc);
        $dstAbs = $normPath($rawDst);
        if ($isRoot($srcAbs) || $isRoot($dstAbs)) {
            return $errOut('permission_denied', 'refusing to copy root directory');
        }
        $srcParentReal = $resolvePath(dirname($srcAbs));
        $srcBase = ($srcParentReal === '/') ? '' : rtrim($srcParentReal, '/');
        $srcTarget = $srcBase . '/' . basename($srcAbs);

        $dstParentReal = $resolvePath(dirname($dstAbs));
        $dstBase = ($dstParentReal === '/') ? '' : rtrim($dstParentReal, '/');
        $dstTarget = $dstBase . '/' . basename($dstAbs);

        if ($isRoot($srcTarget) || $isRoot($dstTarget)) {
            return $errOut('permission_denied', 'refusing to copy root directory');
        }
        if (
            !$isWithinRoots($srcParentReal, $allowedRoots) ||
            !$isWithinRoots($srcTarget, $allowedRoots) ||
            !$isWithinRoots($dstParentReal, $allowedRoots) ||
            !$isWithinRoots($dstTarget, $allowedRoots)
        ) {
            return $errOut('permission_denied', 'path outside allowed_roots');
        }

        clearstatcache();
        if (!@file_exists($srcTarget) && !@is_link($srcTarget)) {
            return $errOut('path_not_found', 'source path not found');
        }
        $srcReal = $srcTarget;
        if (@is_link($srcTarget)) {
            $rp = @realpath($srcTarget);
            if ($rp === false) return $errOut('permission_denied', 'refusing unresolved symlink');
            $srcReal = str_replace('\\', '/', $rp);
            if (!$isWithinRoots($srcReal, $allowedRoots)) {
                return $errOut('permission_denied', 'path outside allowed_roots');
            }
        }
        $isWin = (DIRECTORY_SEPARATOR === '\\');
        $samePath = $isWin
            ? (strcasecmp($srcTarget, $dstTarget) === 0 || strcasecmp($srcReal, $dstTarget) === 0)
            : ($srcTarget === $dstTarget || $srcReal === $dstTarget);
        if ($samePath) {
            return $errOut('invalid_argument', 'source and destination are the same');
        }
        if (@is_dir($srcReal)) {
            if (!$recursive) return $errOut('not_a_file', 'source is a directory; set recursive=1');
            $p1 = rtrim($srcTarget, '/') . '/';
            $p2 = rtrim($srcReal, '/') . '/';
            $inside = $isWin
                ? (stripos($dstTarget, $p1) === 0 || stripos($dstTarget, $p2) === 0)
                : (strpos($dstTarget, $p1) === 0 || strpos($dstTarget, $p2) === 0);
            if ($inside) return $errOut('invalid_argument', 'cannot copy directory into itself');
        }
        if (!@file_exists($dstParentReal)) {
            if (!$createParents) return $errOut('path_not_found', 'destination parent directory does not exist');
            if (!@mkdir($dstParentReal, 0755, true) && !@is_dir($dstParentReal)) {
                return $errOut('permission_denied', 'failed to create parent directory');
            }
            $dstParentReal = $resolvePath($dstParentReal);
            if (!$isWithinRoots($dstParentReal, $allowedRoots)) {
                return $errOut('permission_denied', 'path outside allowed_roots');
            }
            $dstBase = ($dstParentReal === '/') ? '' : rtrim($dstParentReal, '/');
            $dstTarget = $dstBase . '/' . basename($dstAbs);
        } elseif (!@is_dir($dstParentReal)) {
            return $errOut('not_a_directory', 'destination parent is not a directory');
        }
        if ((@file_exists($dstTarget) || @is_link($dstTarget)) && !$overwrite) {
            return $errOut('already_exists', 'destination already exists');
        }

        $stats = array(0, 0, 0);
        $copyErr = null;
        $copyTree = null;
        $copyTree = function ($src, $dst) use (&$copyTree, &$stats, &$copyErr, $overwrite, $allowedRoots, $isWithinRoots) {
            if ($stats[0] + $stats[1] >= 50000) {
                $copyErr = array('payload_too_large', 'copy exceeds 50000 entry cap');
                return false;
            }
            if (@is_link($src)) {
                $rp = @realpath($src);
                if ($rp === false) {
                    $copyErr = array('permission_denied', 'refusing unresolved symlink');
                    return false;
                }
                $real = str_replace('\\', '/', $rp);
                if (!$isWithinRoots($real, $allowedRoots)) {
                    $copyErr = array('permission_denied', 'path outside allowed_roots');
                    return false;
                }
                if (@is_dir($real)) {
                    $copyErr = array('permission_denied', 'refusing symlink directory during recursive copy');
                    return false;
                }
                $src = $real;
            }
            if (@is_dir($src)) {
                if (@is_link($dst)) {
                    if (!$overwrite) {
                        $copyErr = array('already_exists', 'destination already exists');
                        return false;
                    }
                    if (!@unlink($dst) && !@rmdir($dst)) {
                        $copyErr = array('permission_denied', 'failed to unlink destination symlink');
                        return false;
                    }
                    if (!@mkdir($dst, 0755)) {
                        $copyErr = array('permission_denied', 'failed to create directory');
                        return false;
                    }
                } elseif (@file_exists($dst)) {
                    if (!@is_dir($dst)) {
                        $copyErr = array('not_a_directory', 'destination is a file');
                        return false;
                    }
                } else {
                    if (!@mkdir($dst, 0755)) {
                        $copyErr = array('permission_denied', 'failed to create directory');
                        return false;
                    }
                }
                $stats[1]++;
                $items = @scandir($src);
                if ($items === false) {
                    $copyErr = array('permission_denied', 'cannot read source directory');
                    return false;
                }
                foreach ($items as $name) {
                    if ($name === '.' || $name === '..') continue;
                    if (!$copyTree($src . '/' . $name, $dst . '/' . $name)) return false;
                }
                return true;
            }
            if (!@is_file($src)) {
                $copyErr = array('not_a_file', 'unsupported source entry type');
                return false;
            }
            if (!@is_readable($src)) {
                $copyErr = array('permission_denied', 'source file not readable');
                return false;
            }
            if (@file_exists($dst) || @is_link($dst)) {
                if (!$overwrite) {
                    $copyErr = array('already_exists', 'destination already exists');
                    return false;
                }
                if (@is_link($dst)) {
                    if (!@unlink($dst) && !@rmdir($dst)) {
                        $copyErr = array('permission_denied', 'failed to unlink destination symlink');
                        return false;
                    }
                } elseif (@is_dir($dst)) {
                    $copyErr = array('not_a_file', 'destination is a directory');
                    return false;
                }
            }
            if (!@copy($src, $dst)) {
                $copyErr = array('permission_denied', 'failed to copy file');
                return false;
            }
            clearstatcache(true, $dst);
            $sz = @filesize($dst);
            $stats[0]++;
            $stats[2] += ($sz !== false ? (int) $sz : 0);
            return true;
        };

        if (!$copyTree($srcReal, $dstTarget)) {
            return $errOut($copyErr ? $copyErr[0] : 'io_error', $copyErr ? $copyErr[1] : 'copy failed');
        }
        $realDst = @realpath($dstTarget);
        return array(
            'ok' => '1',
            'resolved_path' => $realDst !== false ? str_replace('\\', '/', $realDst) : $dstTarget,
            'copied_files' => (string) $stats[0],
            'copied_dirs' => (string) $stats[1],
            'bytes_copied' => (string) $stats[2],
        );
    }

    if ($op === 'setattr') {
        $rawPath = $argStr('path', '');
        if ($rawPath === '') return $errOut('invalid_argument', 'path is required');
        $modeRaw = $argStr('mode', '');
        $mtimeRaw = $argStr('mtime', '');
        $atimeRaw = $argStr('atime', '');
        $hasMode = ($modeRaw !== '');
        $hasMtime = ($mtimeRaw !== '');
        $hasAtime = ($atimeRaw !== '');
        if (!$hasMode && !$hasMtime && !$hasAtime) {
            return $errOut('invalid_argument', 'one of mode, mtime or atime is required');
        }
        $modeVal = 0;
        $mtimeVal = 0;
        $atimeVal = 0;
        if ($hasMode) {
            $modeVal = $parseAttrUint($modeRaw);
            if ($modeVal === false || $modeVal > 4095) {
                return $errOut('invalid_argument', 'mode must be an integer from 0 to 4095');
            }
        }
        if ($hasMtime) {
            $mtimeVal = $parseAttrUint($mtimeRaw);
            if ($mtimeVal === false) return $errOut('invalid_argument', 'mtime must be a non-negative integer');
        }
        if ($hasAtime) {
            $atimeVal = $parseAttrUint($atimeRaw);
            if ($atimeVal === false) return $errOut('invalid_argument', 'atime must be a non-negative integer');
        }
        if ($isDanglingLink($rawPath)) return $errOut('permission_denied', 'refusing unresolved symlink');
        $resolved = $resolvePath($rawPath);
        if (!$isWithinRoots($resolved, $allowedRoots)) {
            return $errOut('permission_denied', 'path outside allowed_roots');
        }
        if ($resolved === '/' || preg_match('/^[A-Za-z]:[\\\/]?$/', $resolved) === 1) return $errOut('invalid_argument', 'cannot modify attributes of filesystem root');
        clearstatcache(true, $resolved);
        if (!@file_exists($resolved)) return $errOut('path_not_found', 'path not found');

        if ($hasMode) {
            if (!@chmod($resolved, $modeVal)) {
                return $errOut(@is_writable($resolved) ? 'io_error' : 'permission_denied', 'failed to change mode');
            }
        }
        if ($hasMtime || $hasAtime) {
            $curMtime = $hasMtime ? $mtimeVal : @filemtime($resolved);
            $curAtime = $hasAtime ? $atimeVal : @fileatime($resolved);
            if ($curMtime === false || $curAtime === false) {
                return $errOut('io_error', 'failed to stat timestamps');
            }
            if (!@touch($resolved, (int) $curMtime, (int) $curAtime)) {
                return $errOut(@is_writable($resolved) ? 'io_error' : 'permission_denied', 'failed to set timestamps');
            }
        }
        clearstatcache(true, $resolved);
        $st = @stat($resolved);
        if ($st === false) return $errOut('io_error', 'failed to stat path');
        return array(
            'ok' => '1',
            'resolved_path' => $resolved,
            'mode' => (string) ($st['mode'] & 07777),
            'mtime' => (string) ((int) $st['mtime']),
            'atime' => (string) ((int) $st['atime']),
        );
    }

    return $errOut('invalid_argument', 'unknown action: ' . $op);
};
