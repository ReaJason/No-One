<?php
return function ($action, $args) {
    if ($action === 'close') return [];
    if ($action !== 'exec') throw new InvalidArgumentException('unsupported action: ' . $action);

    $options = isset($args['options']) && is_array($args['options']) ? array_merge($args, $args['options']) : $args;
    $argStr = static function (string $k, string $def) use ($options): string {
        $v = $options[$k] ?? '';
        if ($v === '') return $def;
        if (is_object($v) && isset($v->data)) return (string) $v->data;
        return is_scalar($v) ? (string) $v : $def;
    };
    $argInt = static function (string $k, int $def) use ($argStr): int {
        $s = $argStr($k, '');
        return ($s !== '' && is_numeric($s)) ? (int) $s : $def;
    };
    $parseAttrUint = static function (string $s): ?int {
        if (preg_match('/^[0-9]+$/', $s) !== 1) return null;
        $s = ltrim($s, '0');
        if ($s === '') return 0;
        $max = (string) PHP_INT_MAX;
        if (strlen($s) > strlen($max) || (strlen($s) === strlen($max) && strcmp($s, $max) > 0)) return null;
        return (int) $s;
    };
    $errOut = static fn(string $code, string $msg): array => ['ok' => '0', 'error_code' => $code, 'error_message' => $msg];

    $normPath = static function (string $p): string {
        $p = str_replace('\\', '/', $p);
        $isAbs = ($p !== '' && $p[0] === '/');
        if (!$isAbs && preg_match('/^[A-Za-z]:\//', $p) !== 1) {
            $cwd = str_replace('\\', '/', @getcwd() ?: 'C:/');
            $p = ($p === '') ? $cwd : "$cwd/$p";
            $isAbs = ($p !== '' && $p[0] === '/');
        }
        $drive = '';
        if (preg_match('/^([A-Za-z]:)\/(.*)$/', $p, $m) === 1) {
            $drive = $m[1];
            $p = '/' . $m[2];
            $isAbs = true;
        }
        $stack = [];
        foreach (explode('/', $p) as $seg) {
            if ($seg === '' || $seg === '.') continue;
            if ($seg === '..') array_pop($stack);
            else $stack[] = $seg;
        }
        return $drive . ($isAbs ? '/' : '') . implode('/', $stack);
    };
    $isRoot = static fn(string $p): bool => ($s = str_replace('\\', '/', $p)) === '/' || preg_match('/^[A-Za-z]:\/?$/', $s) === 1;
    $isDanglingLink = static function (string $p) use ($normPath): bool {
        $abs = $normPath($p);
        return @is_link($abs) && @realpath($abs) === false;
    };
    $resolvePath = static function (string $p) use ($normPath): string {
        $abs = $normPath($p);
        $real = @realpath($abs);
        if ($real !== false) return str_replace('\\', '/', $real);
        $segs = [];
        $cur = $abs;
        while (true) {
            $parent = str_replace('\\', '/', dirname($cur));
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
    $isWithinRoots = static function (string $resolved, string $allowedRaw) use ($resolvePath): bool {
        if ($allowedRaw === '') return true;
        $roots = array_values(array_filter(array_map('trim', explode("\n", $allowedRaw)), static fn($l) => $l !== ''));
        if (!$roots) return true;
        $target = strtolower(rtrim(str_replace('\\', '/', $resolved), '/') ?: '/');
        foreach ($roots as $r) {
            $nr = strtolower(rtrim($resolvePath($r), '/') ?: '/');
            if ($target === $nr || str_starts_with($target, $nr === '/' ? '/' : "$nr/")) return true;
        }
        return false;
    };
    $detectBinary = static function (string $buf): bool {
        $n = min(strlen($buf), 8192);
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
        $resolved = $resolvePath($argStr('path', ''));
        if (!$isWithinRoots($resolved, $allowedRoots)) return $errOut('permission_denied', 'path outside allowed_roots');
        if (!@file_exists($resolved)) return $errOut('path_not_found', 'path not found');
        if (!@is_dir($resolved)) return $errOut('not_a_directory', 'path is not a directory');
        $items = @scandir($resolved);
        if ($items === false) return $errOut('permission_denied', 'cannot read directory');
        if (count($items) > 50002) return $errOut('payload_too_large', 'directory exceeds 50000 entry listing cap');

        $entries = [];
        $base = rtrim($resolved, '/');
        foreach ($items as $name) {
            if ($name === '.' || $name === '..') continue;
            $full = "$base/$name";
            $isLink = @is_link($full);
            $isDir = @is_dir($full);
            $perms = @fileperms($full);
            $at = @fileatime($full);
            $entries[] = [
                'name' => $name, 'path' => $full,
                'type' => $isDir ? 'dir' : (@is_file($full) ? 'file' : ($isLink ? 'symlink' : 'other')),
                'size' => $isDir ? 0 : (int) (@filesize($full) ?: 0),
                'mtime' => (int) (@filemtime($full) ?: 0),
                'atime' => ($at === false) ? 0 : (int) $at,
                'mode' => ($perms === false) ? -1 : ((int) $perms & 07777),
                'executable' => @is_executable($full),
                'readable' => @is_readable($full), 'writable' => @is_writable($full),
                'symlink_target' => $isLink ? ((string) @readlink($full)) : '',
            ];
        }

        $sortBy = $argStr('sort', 'name');
        $mult = ($argStr('order', 'asc') === 'desc') ? -1 : 1;
        usort($entries, static function (array $a, array $b) use ($sortBy, $mult): int {
            $d = (($a['type'] === 'dir') ? 0 : 1) <=> (($b['type'] === 'dir') ? 0 : 1);
            if ($d !== 0) return $d;
            $cmp = match ($sortBy) {
                'size' => $a['size'] <=> $b['size'],
                'mtime' => $a['mtime'] <=> $b['mtime'],
                default => strcasecmp($a['name'], $b['name']),
            };
            return $cmp !== 0 ? ($cmp * $mult) : strcasecmp($a['name'], $b['name']);
        });

        $page = max(1, $argInt('page', 1));
        $pageSize = max(1, min(500, $argInt('page_size', 100)));
        $total = count($entries);
        $start = ($page - 1) * $pageSize;
        $slice = ($start < $total) ? array_slice($entries, $start, $pageSize) : [];
        return [
            'ok' => '1', 'resolved_path' => $resolved,
            'parent_path' => $isRoot($resolved) ? '' : str_replace('\\', '/', dirname($resolved)),
            'total' => (string) $total, 'page' => (string) $page, 'page_size' => (string) $pageSize,
            'has_more' => (($start + count($slice)) < $total) ? '1' : '0',
            'entries' => json_encode($slice),
        ];
    }

    if ($op === 'read') {
        $rawPath = $argStr('path', '');
        if ($rawPath === '') return $errOut('invalid_argument', 'path is required');
        if ($isDanglingLink($rawPath)) return $errOut('permission_denied', 'refusing unresolved symlink');
        $resolved = $resolvePath($rawPath);
        if (!$isWithinRoots($resolved, $allowedRoots)) return $errOut('permission_denied', 'path outside allowed_roots');
        if (!@file_exists($resolved)) return $errOut('path_not_found', 'path not found');
        if (@is_dir($resolved)) return $errOut('not_a_file', 'path is a directory');
        if (!@is_readable($resolved)) return $errOut('permission_denied', 'file not readable');

        $fileSize = (int) @filesize($resolved);
        $fp = @fopen($resolved, 'rb');
        if ($fp === false) return $errOut('permission_denied', 'cannot open file');

        if ($argStr('mode', 'bytes') === 'lines') {
            $startLine = max(1, $argInt('start_line', 1));
            $maxLines = max(1, min(1000, $argInt('limit', 200)));
            $probe = ($fileSize > 0) ? (string) @fread($fp, min(8192, $fileSize)) : '';
            if ($detectBinary($probe)) {
                fclose($fp);
                return ['ok' => '1', 'resolved_path' => $resolved, 'file_size' => (string) $fileSize, 'offset' => '0', 'next_offset' => (string) strlen($probe), 'eof' => (strlen($probe) >= $fileSize) ? '1' : '0', 'is_binary' => '1', 'encoding' => 'binary', 'content' => new NoOneBytes($probe)];
            }
            rewind($fp);
            $curLine = 1; $out = ''; $linesRead = 0; $hitCap = false;
            while (!feof($fp) && $linesRead < $maxLines) {
                $lineBuf = ''; $lineFinished = false;
                while (!feof($fp)) {
                    $seg = fgets($fp, 65537);
                    if ($seg === false) break;
                    $hasNL = str_ends_with($seg, "\n");
                    if ($curLine >= $startLine) {
                        if (strlen($lineBuf) + strlen($seg) > 524288) {
                            if ($linesRead === 0) { fclose($fp); return $errOut('payload_too_large', 'single line exceeds 512 KiB; use bytes mode'); }
                            $hitCap = true; break;
                        }
                        $lineBuf .= $seg;
                    }
                    if ($hasNL) { $lineFinished = true; break; }
                }
                if ($hitCap || ($lineBuf === '' && !$lineFinished && $curLine >= $startLine)) break;
                if ($curLine >= $startLine) {
                    if (strlen($out) + strlen($lineBuf) > 524288) {
                        if ($linesRead === 0) { fclose($fp); return $errOut('payload_too_large', 'single line exceeds 512 KiB; use bytes mode'); }
                        $hitCap = true; break;
                    }
                    $out .= $lineBuf;
                    $linesRead++;
                } elseif (!$lineFinished && feof($fp)) {
                    break;
                }
                $curLine++;
            }
            $atEof = feof($fp) || (($pos = ftell($fp)) !== false && $pos >= $fileSize);
            fclose($fp);
            return ['ok' => '1', 'resolved_path' => $resolved, 'file_size' => (string) $fileSize, 'offset' => (string) $startLine, 'next_offset' => (string) ($startLine + $linesRead), 'eof' => (!$hitCap && $atEof) ? '1' : '0', 'is_binary' => '0', 'encoding' => 'utf-8', 'content' => new NoOneBytes($out)];
        }

        $offset = $argInt('offset', 0);
        $limit = max(1, min(524288, $argInt('limit', 65536)));
        if ($offset < 0 || $offset > $fileSize) { fclose($fp); return $errOut('invalid_range', 'offset out of range'); }
        $toRead = min($limit, $fileSize - $offset);
        if ($offset > 0) fseek($fp, $offset, SEEK_SET);
        $content = ($toRead > 0) ? (string) @fread($fp, $toRead) : '';
        $isBin = $detectBinary($content);
        if (!$isBin && $offset > 0 && $fileSize > 0) {
            rewind($fp);
            $isBin = $detectBinary((string) @fread($fp, min(8192, $fileSize)));
        }
        fclose($fp);
        $nextOffset = $offset + strlen($content);
        return ['ok' => '1', 'resolved_path' => $resolved, 'file_size' => (string) $fileSize, 'offset' => (string) $offset, 'next_offset' => (string) $nextOffset, 'eof' => ($nextOffset >= $fileSize) ? '1' : '0', 'is_binary' => $isBin ? '1' : '0', 'encoding' => $isBin ? 'binary' : 'utf-8', 'content' => new NoOneBytes($content)];
    }

    if ($op === 'write') {
        $rawPath = $argStr('path', '');
        if ($rawPath === '') return $errOut('invalid_argument', 'path is required');
        if ($isDanglingLink($rawPath)) return $errOut('permission_denied', 'refusing to write through unresolved symlink');
        $content = $argStr('content', '');
        if (strlen($content) > 524288) return $errOut('payload_too_large', 'content exceeds 512 KiB');
        $resolved = $resolvePath($rawPath);
        if (!$isWithinRoots($resolved, $allowedRoots)) return $errOut('permission_denied', 'path outside allowed_roots');
        if (@is_dir($resolved)) return $errOut('not_a_file', 'target is a directory');
        if (@file_exists($resolved) && $argStr('overwrite', '1') === '0') return $errOut('already_exists', 'file already exists');

        $parent = dirname($resolved);
        if (!@is_dir($parent)) {
            if ($argStr('create_parents', '0') !== '1') return $errOut('path_not_found', 'parent directory does not exist');
            if (!@mkdir($parent, 0777, true)) return $errOut('permission_denied', 'failed to create parent directory');
        }
        $written = @file_put_contents($resolved, $content, LOCK_EX);
        if ($written === false) return $errOut('permission_denied', 'failed to write file');
        $real = @realpath($resolved);
        return ['ok' => '1', 'resolved_path' => $real !== false ? str_replace('\\', '/', $real) : $resolved, 'bytes_written' => (string) $written, 'mtime' => (string) ((int) @filemtime($resolved))];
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
            return $errOut('node_mismatch', "upload routed to different backend node: expected $expectedNodeId, got $nodeId");
        }
        if (preg_match('/^[A-Za-z0-9._-]{1,64}$/', $uploadId) !== 1) return $errOut('invalid_argument', 'invalid upload_id');

        $stagingMode = strtolower($argStr('staging_mode', 'system_tmp'));
        if (!in_array($stagingMode, ['system_tmp', 'target_dir', 'custom_dir', 'in_place'], true)) {
            return $errOut('invalid_argument', "unsupported staging_mode: $stagingMode");
        }

        $resolved = '';
        $parentDir = '';
        $resolvedStagingDir = '';
        $tmpPath = '';
        if ($stagingMode === 'system_tmp') {
            $tmpPath = rtrim(str_replace('\\', '/', sys_get_temp_dir()), '/') . "/.upl-$uploadId.part";
        } elseif ($stagingMode === 'target_dir' || $stagingMode === 'in_place') {
            if ($rawPath === '') return $errOut('invalid_argument', 'path is required');
            if ($isDanglingLink($rawPath)) return $errOut('permission_denied', 'refusing to upload through unresolved symlink');
            $resolved = $resolvePath($rawPath);
            if (!$isWithinRoots($resolved, $allowedRoots)) return $errOut('permission_denied', 'path outside allowed_roots');
            $parentDir = str_replace('\\', '/', dirname($resolved));
            if ($stagingMode === 'target_dir') {
                $tmpPath = rtrim($parentDir, '/\\') . "/.upl-$uploadId.part";
            }
        } else {
            $stagingDir = $argStr('staging_dir', '');
            if ($stagingDir === '') return $errOut('invalid_argument', 'staging_dir is required');
            if (in_array('..', explode('/', str_replace('\\', '/', $stagingDir)), true)) {
                return $errOut('invalid_argument', 'staging_dir must not contain traversal segments');
            }
            if ($isDanglingLink($stagingDir)) return $errOut('permission_denied', 'refusing unresolved symlink staging_dir');
            $resolvedStagingDir = $resolvePath($stagingDir);
            if (!$isWithinRoots($resolvedStagingDir, $allowedRoots)) return $errOut('permission_denied', 'staging_dir outside allowed_roots');
            $tmpPath = rtrim($resolvedStagingDir, '/\\') . "/.upl-$uploadId.part";
        }

        if ($abortUpload) {
            if ($stagingMode === 'in_place') {
                if ($argStr('abort_unlink', '0') === '1' && @file_exists($resolved) && !@is_link($resolved) && @is_file($resolved)) {
                    @unlink($resolved);
                }
                return ['ok' => '1', 'aborted' => '1', 'node_id' => $nodeId];
            }
            if (($stagingMode === 'target_dir' && !@is_dir($parentDir)) || ($stagingMode === 'custom_dir' && !@is_dir($resolvedStagingDir))) {
                return ['ok' => '1', 'aborted' => '1', 'node_id' => $nodeId];
            }
            if (@file_exists($tmpPath) && !@is_link($tmpPath)) @unlink($tmpPath);
            return ['ok' => '1', 'aborted' => '1', 'node_id' => $nodeId];
        }
        if ($probeUpload) {
            if ($stagingMode === 'in_place') {
                clearstatcache(true, $resolved);
                if (@is_link($resolved)) return $errOut('permission_denied', 'refusing symlink target file');
                if (!@file_exists($resolved)) return ['ok' => '1', 'exists' => '0', 'received_bytes' => '0', 'node_id' => $nodeId];
                if (!@is_file($resolved)) return $errOut('io_error', 'upload target path is not a regular file');
                $curSz = @filesize($resolved);
                if ($curSz === false) return $errOut('io_error', 'failed to stat upload target file');
                return ['ok' => '1', 'exists' => '1', 'received_bytes' => (string) ((int) $curSz), 'node_id' => $nodeId];
            }
            if (($stagingMode === 'target_dir' && !@is_dir($parentDir)) || ($stagingMode === 'custom_dir' && !@is_dir($resolvedStagingDir))) {
                return ['ok' => '1', 'exists' => '0', 'received_bytes' => '0', 'node_id' => $nodeId];
            }
            clearstatcache(true, $tmpPath);
            if (@is_link($tmpPath)) return $errOut('permission_denied', 'refusing symlink temp file');
            if (!@file_exists($tmpPath)) return ['ok' => '1', 'exists' => '0', 'received_bytes' => '0', 'node_id' => $nodeId];
            if (!@is_file($tmpPath)) return $errOut('io_error', 'upload temp path is not a regular file');
            $curSz = @filesize($tmpPath);
            if ($curSz === false) return $errOut('io_error', 'failed to stat upload temp file');
            return ['ok' => '1', 'exists' => '1', 'received_bytes' => (string) ((int) $curSz), 'node_id' => $nodeId];
        }

        $offset = $argInt('offset', -1);
        $chunk = $argStr('chunk', '');
        $chunkLen = strlen($chunk);
        $chunkLenRaw = $argStr('chunk_len', '');
        $chunkMd5Req = $argStr('chunk_md5', '');
        $overwrite = ($argStr('overwrite', '1') !== '0');
        $createParents = ($argStr('create_parents', '0') === '1');
        if ($rawPath === '') return $errOut('invalid_argument', 'path is required');
        if ($isDanglingLink($rawPath)) return $errOut('permission_denied', 'refusing to upload through unresolved symlink');
        if ($offset < 0) return $errOut('invalid_range', 'offset must be >= 0');
        if ($chunkLen > 1048576) return $errOut('payload_too_large', 'chunk exceeds 1 MiB');
        if ($chunkLenRaw !== '' && (preg_match('/^[0-9]+$/', $chunkLenRaw) !== 1 || (int) $chunkLenRaw !== $chunkLen)) {
            return $errOut('chunk_corrupted', "chunk length mismatch: expected $chunkLenRaw, got $chunkLen");
        }
        if ($chunkMd5Req !== '' && md5($chunk) !== strtolower($chunkMd5Req)) {
            return $errOut('chunk_corrupted', 'chunk md5 mismatch');
        }

        if ($resolved === '') {
            $resolved = $resolvePath($rawPath);
            if (!$isWithinRoots($resolved, $allowedRoots)) return $errOut('permission_denied', 'path outside allowed_roots');
        }
        if ($stagingMode !== 'in_place' && @is_link($tmpPath)) return $errOut('permission_denied', 'refusing symlink temp file');

        clearstatcache(true, $resolved);
        if ($stagingMode === 'in_place') {
            if ($offset === 0) {
                if (@is_dir($resolved)) return $errOut('not_a_file', 'target is a directory');
                if ((@file_exists($resolved) || @is_link($resolved)) && !$overwrite) return $errOut('already_exists', 'file already exists');
                if (@is_link($resolved)) return $errOut('permission_denied', 'refusing symlink target file');
                if (!@is_dir($parentDir)) {
                    if (!$createParents) return $errOut('path_not_found', 'parent directory does not exist');
                    if (!@mkdir($parentDir, 0777, true)) return $errOut('permission_denied', 'failed to create parent directory');
                }
                if (@file_put_contents($resolved, $chunk, LOCK_EX) === false) return $errOut('io_error', 'failed to write upload file');
            } else {
                if (@is_link($resolved)) return $errOut('permission_denied', 'refusing symlink target file');
                if (!@file_exists($resolved)) return $errOut('invalid_range', 'upload session not found');
                if (!@is_file($resolved)) return $errOut('io_error', 'upload target path is not a regular file');
                $curSz = (int) @filesize($resolved);
                if ($curSz !== $offset) return $errOut('invalid_range', "expected offset $curSz, got $offset");
                if (@file_put_contents($resolved, $chunk, FILE_APPEND | LOCK_EX) === false) return $errOut('io_error', 'failed to append upload chunk');
            }
        } else {
            if ($offset === 0) {
                if (@is_dir($resolved)) return $errOut('not_a_file', 'target is a directory');
                if ((@file_exists($resolved) || @is_link($resolved)) && !$overwrite) return $errOut('already_exists', 'file already exists');
                if (!@is_dir(dirname($resolved)) && !$createParents) return $errOut('path_not_found', 'parent directory does not exist');
                if ($stagingMode === 'target_dir' && !@is_dir($parentDir)) {
                    if (!$createParents) return $errOut('path_not_found', 'parent directory does not exist');
                    if (!@mkdir($parentDir, 0777, true)) return $errOut('permission_denied', 'failed to create parent directory');
                } elseif ($stagingMode === 'custom_dir') {
                    clearstatcache(true, $resolvedStagingDir);
                    if (@file_exists($resolvedStagingDir)) {
                        if (!@is_dir($resolvedStagingDir)) return $errOut('not_a_directory', 'staging_dir is not a directory');
                    } else {
                        if (!$createParents) return $errOut('path_not_found', 'staging_dir does not exist');
                        if (!@mkdir($resolvedStagingDir, 0777, true)) return $errOut('permission_denied', 'failed to create staging_dir');
                    }
                }
                if (@file_put_contents($tmpPath, $chunk, LOCK_EX) === false) return $errOut('io_error', 'failed to write upload temp file');
            } else {
                clearstatcache(true, $tmpPath);
                if (!@file_exists($tmpPath)) return $errOut('invalid_range', 'upload session not found');
                $curSz = (int) @filesize($tmpPath);
                if ($curSz !== $offset) return $errOut('invalid_range', "expected offset $curSz, got $offset");
                if (@file_put_contents($tmpPath, $chunk, FILE_APPEND | LOCK_EX) === false) return $errOut('io_error', 'failed to append upload chunk');
            }
        }
        $received = $offset + $chunkLen;
        if ($argStr('is_last', '0') !== '1') {
            return ['ok' => '1', 'resolved_path' => $resolved, 'received_bytes' => (string) $received, 'finished' => '0', 'node_id' => $nodeId];
        }

        $hashPath = ($stagingMode === 'in_place') ? $resolved : $tmpPath;
        $expectedSha = strtolower($argStr('expected_sha256', ''));
        $expectedMd5 = strtolower($argStr('expected_md5', ''));
        $algo = strtolower($argStr('checksum_algo', ''));
        if ($algo === '' || ($algo === 'none' && ($expectedSha !== '' || $expectedMd5 !== ''))) {
            $algo = ($expectedMd5 !== '' && $expectedSha === '') ? 'md5' : 'sha256';
        } elseif (!in_array($algo, ['none', 'md5', 'sha256'], true)) {
            @unlink($hashPath);
            return $errOut('invalid_argument', "unsupported checksum_algo: $algo");
        }

        $digest = '';
        if ($algo === 'sha256' || $algo === 'md5') {
            $h = @hash_file($algo, $hashPath);
            if ($h === false) { @unlink($hashPath); return $errOut('io_error', "failed to compute $algo digest"); }
            $digest = (string) $h;
            $expect = ($algo === 'sha256') ? $expectedSha : $expectedMd5;
            if ($expect !== '' && $digest !== $expect) { @unlink($hashPath); return $errOut('checksum_mismatch', "$algo mismatch"); }
        }

        if ($stagingMode !== 'in_place') {
            clearstatcache(true, $resolved);
            if (@is_dir($resolved)) { @unlink($tmpPath); return $errOut('not_a_file', 'target is a directory'); }
            if ((@file_exists($resolved) || @is_link($resolved)) && !$overwrite) { @unlink($tmpPath); return $errOut('already_exists', 'file already exists'); }

            $parent = dirname($resolved);
            if (!@is_dir($parent)) {
                if (!$createParents) { @unlink($tmpPath); return $errOut('path_not_found', 'parent directory does not exist'); }
                if (!@mkdir($parent, 0777, true)) { @unlink($tmpPath); return $errOut('permission_denied', 'failed to create parent directory'); }
            }
            if (!@rename($tmpPath, $resolved)) {
                $localTmp = "$parent/.fs-tmp-$uploadId";
                if (!@copy($tmpPath, $localTmp) || !@rename($localTmp, $resolved)) {
                    @unlink($localTmp); @unlink($tmpPath);
                    return $errOut(@is_writable($parent) ? 'io_error' : 'permission_denied', 'failed to commit uploaded file');
                }
                @unlink($tmpPath);
            }
        }

        $mtimeRaw = $argStr('mtime', '');
        $mtimeResp = null;
        if ($mtimeRaw !== '') {
            $mtimeVal = $parseAttrUint($mtimeRaw);
            if ($mtimeVal !== null && $mtimeVal > 0 && $mtimeVal <= 253402300799) {
                @touch($resolved, $mtimeVal);
                clearstatcache(true, $resolved);
                $mtimeResp = (string) ((int) @filemtime($resolved));
            }
        }
        $real = @realpath($resolved);
        $resp = ['ok' => '1', 'resolved_path' => $real !== false ? str_replace('\\', '/', $real) : $resolved, 'received_bytes' => (string) $received, 'finished' => '1', 'checksum_algo' => $algo, 'node_id' => $nodeId];
        if ($mtimeResp !== null) $resp['mtime'] = $mtimeResp;
        if ($digest !== '') { $resp[$algo] = $digest; $resp['checksum'] = $digest; }
        return $resp;
    }

    if ($op === 'download') {
        $rawPath = $argStr('path', '');
        if ($rawPath === '') return $errOut('invalid_argument', 'path is required');
        if ($isDanglingLink($rawPath)) return $errOut('permission_denied', 'refusing unresolved symlink');
        $offset = $argInt('offset', 0);
        $chunkSize = max(1, min(1048576, $argInt('chunk_size', 262144)));
        $resolved = $resolvePath($rawPath);
        if (!$isWithinRoots($resolved, $allowedRoots)) return $errOut('permission_denied', 'path outside allowed_roots');
        clearstatcache(true, $resolved);
        if (!@file_exists($resolved)) return $errOut('path_not_found', 'path not found');
        if (@is_dir($resolved)) return $errOut('not_a_file', 'path is a directory');
        if (!@is_readable($resolved)) return $errOut('permission_denied', 'file not readable');

        $fileSizeRaw = @filesize($resolved);
        if ($fileSizeRaw === false) return $errOut('io_error', 'failed to stat file size');
        $fileSize = (int) $fileSizeRaw;
        if ($offset < 0 || $offset > $fileSize) return $errOut('invalid_range', 'offset out of range');

        $toRead = min($chunkSize, $fileSize - $offset);
        $fp = @fopen($resolved, 'rb');
        if ($fp === false) return $errOut('permission_denied', 'cannot open file');
        if ($offset > 0 && @fseek($fp, $offset, SEEK_SET) !== 0) { fclose($fp); return $errOut('io_error', 'failed to seek file'); }
        $chunk = '';
        if ($toRead > 0) {
            $r = @fread($fp, $toRead);
            if ($r === false) { fclose($fp); return $errOut('io_error', 'failed to read file chunk'); }
            $chunk = $r;
        }
        fclose($fp);

        $chunkLen = strlen($chunk);
        $nextOffset = $offset + $chunkLen;
        $eof = ($nextOffset >= $fileSize);
        $resp = [
            'ok' => '1', 'resolved_path' => $resolved, 'file_size' => (string) $fileSize,
            'mtime' => (string) ((int) (@filemtime($resolved) ?: 0)),
            'offset' => (string) $offset, 'next_offset' => (string) $nextOffset,
            'eof' => $eof ? '1' : '0', 'chunk_len' => (string) $chunkLen, 'chunk' => new NoOneBytes($chunk),
        ];
        if ($argStr('with_chunk_md5', '0') === '1') {
            $resp['chunk_md5'] = md5($chunk);
        }
        if ($eof) {
            if ($argStr('with_sha256', '0') === '1') {
                $h = @hash_file('sha256', $resolved);
                if ($h === false) return $errOut('io_error', 'failed to compute sha256 digest');
                $resp['sha256'] = (string) $h;
            }
            if ($argStr('with_md5', '0') === '1') {
                $h = @hash_file('md5', $resolved);
                if ($h === false) return $errOut('io_error', 'failed to compute md5 digest');
                $resp['md5'] = (string) $h;
            }
        }
        return $resp;
    }

    if ($op === 'hash') {
        $rawPath = $argStr('path', '');
        if ($rawPath === '') return $errOut('invalid_argument', 'path is required');
        if ($isDanglingLink($rawPath)) return $errOut('permission_denied', 'refusing unresolved symlink');
        $algo = strtolower($argStr('algo', 'sha256'));
        if ($algo !== 'sha256' && $algo !== 'md5') return $errOut('invalid_argument', "unsupported checksum algo: $algo");
        $resolved = $resolvePath($rawPath);
        if (!$isWithinRoots($resolved, $allowedRoots)) return $errOut('permission_denied', 'path outside allowed_roots');
        clearstatcache(true, $resolved);
        if (!@file_exists($resolved)) return $errOut('path_not_found', 'path not found');
        if (@is_dir($resolved)) return $errOut('not_a_file', 'path is a directory');
        if (!@is_readable($resolved)) return $errOut('permission_denied', 'file not readable');
        $sz = @filesize($resolved);
        $digest = @hash_file($algo, $resolved);
        if ($sz === false || $digest === false) return $errOut('io_error', "failed to compute $algo digest");
        return ['ok' => '1', 'resolved_path' => $resolved, 'file_size' => (string) ((int) $sz), 'mtime' => (string) ((int) (@filemtime($resolved) ?: 0)), 'checksum_algo' => $algo, 'checksum' => (string) $digest, $algo => (string) $digest];
    }

    if ($op === 'delete') {
        $rawPath = $argStr('path', '');
        if ($rawPath === '') return $errOut('invalid_argument', 'path is required');
        $abs = $normPath($rawPath);
        if ($isRoot($abs)) return $errOut('permission_denied', 'refusing to delete root directory');
        $parentReal = $resolvePath(str_replace('\\', '/', dirname($abs)));
        $target = rtrim($parentReal, '/') . '/' . basename($abs);
        if ($isRoot($target)) return $errOut('permission_denied', 'refusing to delete root directory');
        if (!$isWithinRoots($parentReal, $allowedRoots) || !$isWithinRoots($target, $allowedRoots)) return $errOut('permission_denied', 'path outside allowed_roots');
        if (!@file_exists($target) && !@is_link($target)) return $errOut('path_not_found', 'path not found');
        if (@is_link($target) || !@is_dir($target)) {
            if (!@unlink($target)) return $errOut('permission_denied', 'failed to delete file');
            return ['ok' => '1', 'resolved_path' => $target, 'deleted_count' => '1'];
        }
        $items = @scandir($target);
        if ($items === false) return $errOut('permission_denied', 'cannot read directory');
        $hasChild = false;
        foreach ($items as $it) { if ($it !== '.' && $it !== '..') { $hasChild = true; break; } }
        if ($hasChild && $argStr('recursive', '0') !== '1') return $errOut('dir_not_empty', 'directory is not empty');

        $delTree = static function (string $dir) use (&$delTree): int {
            $cnt = 0;
            foreach (@scandir($dir) ?: [] as $it) {
                if ($it === '.' || $it === '..') continue;
                $sub = "$dir/$it";
                if (@is_dir($sub) && !@is_link($sub)) $cnt += $delTree($sub);
                else { if (!@unlink($sub)) throw new RuntimeException("failed to delete $sub"); $cnt++; }
            }
            if (!@rmdir($dir)) throw new RuntimeException("failed to remove dir $dir");
            return $cnt + 1;
        };
        try {
            return ['ok' => '1', 'resolved_path' => $target, 'deleted_count' => (string) $delTree($target)];
        } catch (Throwable $e) {
            return $errOut('permission_denied', $e->getMessage());
        }
    }

    if ($op === 'mkdir') {
        $rawPath = $argStr('path', '');
        if ($rawPath === '') return $errOut('invalid_argument', 'path is required');
        if ($isDanglingLink($rawPath)) return $errOut('permission_denied', 'refusing unresolved symlink');
        $createParents = ($argStr('create_parents', '1') !== '0');
        $resolved = $resolvePath($rawPath);
        if (!$isWithinRoots($resolved, $allowedRoots)) return $errOut('permission_denied', 'path outside allowed_roots');
        if (@file_exists($resolved) || @is_link($resolved)) return $errOut('already_exists', 'path already exists');
        if (!@is_dir(dirname($resolved)) && !$createParents) return $errOut('path_not_found', 'parent directory does not exist');
        if (!@mkdir($resolved, 0777, $createParents)) return $errOut('permission_denied', 'failed to create directory');
        $real = @realpath($resolved);
        return ['ok' => '1', 'resolved_path' => $real !== false ? str_replace('\\', '/', $real) : $resolved];
    }

    if ($op === 'rename') {
        $rawSrc = $argStr('path', '');
        $rawDst = $argStr('new_path', '');
        if ($rawSrc === '' || $rawDst === '') return $errOut('invalid_argument', 'path and new_path are required');
        $srcAbs = $normPath($rawSrc);
        $dstAbs = $normPath($rawDst);
        if ($isRoot($srcAbs) || $isRoot($dstAbs)) return $errOut('permission_denied', 'refusing to rename root directory');

        $srcParentReal = $resolvePath(str_replace('\\', '/', dirname($srcAbs)));
        $srcTarget = rtrim($srcParentReal, '/') . '/' . basename($srcAbs);
        $dstParentReal = $resolvePath(str_replace('\\', '/', dirname($dstAbs)));
        $dstTarget = rtrim($dstParentReal, '/') . '/' . basename($dstAbs);
        if ($isRoot($srcTarget) || $isRoot($dstTarget)) return $errOut('permission_denied', 'refusing to rename root directory');
        if (!$isWithinRoots($srcParentReal, $allowedRoots) || !$isWithinRoots($srcTarget, $allowedRoots) ||
            !$isWithinRoots($dstParentReal, $allowedRoots) || !$isWithinRoots($dstTarget, $allowedRoots)) {
            return $errOut('permission_denied', 'path outside allowed_roots');
        }
        if (!@file_exists($srcTarget) && !@is_link($srcTarget)) return $errOut('path_not_found', 'source path not found');
        if (strcasecmp($srcTarget, $dstTarget) === 0 && $srcTarget === $dstTarget) return ['ok' => '1', 'resolved_path' => $dstTarget];
        if (!@is_dir($dstParentReal)) return $errOut('path_not_found', 'destination parent directory does not exist');
        if (@is_dir($srcTarget) && !@is_link($srcTarget) && str_starts_with(strtolower($dstTarget), strtolower(rtrim($srcTarget, '/')) . '/')) {
            return $errOut('invalid_argument', 'cannot move directory into itself');
        }
        if ((@file_exists($dstTarget) || @is_link($dstTarget)) && $argStr('overwrite', '0') !== '1') {
            return $errOut('already_exists', 'destination already exists');
        }
        if (!@rename($srcTarget, $dstTarget)) return $errOut('permission_denied', 'failed to rename path');
        return ['ok' => '1', 'resolved_path' => $dstTarget];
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
        if ($isRoot($srcAbs) || $isRoot($dstAbs)) return $errOut('permission_denied', 'refusing to copy root directory');
        $srcParentReal = $resolvePath(str_replace('\\', '/', dirname($srcAbs)));
        $srcTarget = rtrim($srcParentReal, '/') . '/' . basename($srcAbs);
        $dstParentReal = $resolvePath(str_replace('\\', '/', dirname($dstAbs)));
        $dstTarget = rtrim($dstParentReal, '/') . '/' . basename($dstAbs);
        if ($isRoot($srcTarget) || $isRoot($dstTarget)) return $errOut('permission_denied', 'refusing to copy root directory');
        if (!$isWithinRoots($srcParentReal, $allowedRoots) || !$isWithinRoots($srcTarget, $allowedRoots) ||
            !$isWithinRoots($dstParentReal, $allowedRoots) || !$isWithinRoots($dstTarget, $allowedRoots)) {
            return $errOut('permission_denied', 'path outside allowed_roots');
        }
        clearstatcache();
        if (!@file_exists($srcTarget) && !@is_link($srcTarget)) return $errOut('path_not_found', 'source path not found');
        $srcReal = $srcTarget;
        if (@is_link($srcTarget)) {
            $rp = @realpath($srcTarget);
            if ($rp === false) return $errOut('permission_denied', 'refusing unresolved symlink');
            $srcReal = str_replace('\\', '/', $rp);
            if (!$isWithinRoots($srcReal, $allowedRoots)) return $errOut('permission_denied', 'path outside allowed_roots');
        }
        if (strcasecmp($srcTarget, $dstTarget) === 0 || strcasecmp($srcReal, $dstTarget) === 0) return $errOut('invalid_argument', 'source and destination are the same');
        if (@is_dir($srcReal)) {
            if (!$recursive) return $errOut('not_a_file', 'source is a directory; set recursive=1');
            $dstLow = strtolower($dstTarget);
            if (str_starts_with($dstLow, strtolower(rtrim($srcTarget, '/')) . '/') || str_starts_with($dstLow, strtolower(rtrim($srcReal, '/')) . '/')) {
                return $errOut('invalid_argument', 'cannot copy directory into itself');
            }
        }
        if (!@file_exists($dstParentReal)) {
            if (!$createParents) return $errOut('path_not_found', 'destination parent directory does not exist');
            if (!@mkdir($dstParentReal, 0777, true) && !@is_dir($dstParentReal)) return $errOut('permission_denied', 'failed to create parent directory');
            $dstParentReal = $resolvePath($dstParentReal);
            if (!$isWithinRoots($dstParentReal, $allowedRoots)) return $errOut('permission_denied', 'path outside allowed_roots');
            $dstTarget = rtrim($dstParentReal, '/') . '/' . basename($dstAbs);
        } elseif (!@is_dir($dstParentReal)) {
            return $errOut('not_a_directory', 'destination parent is not a directory');
        }
        if ((@file_exists($dstTarget) || @is_link($dstTarget)) && !$overwrite) return $errOut('already_exists', 'destination already exists');

        $stats = [0, 0, 0];
        $copyErr = null;
        $copyTree = static function (string $src, string $dst) use (&$copyTree, &$stats, &$copyErr, $overwrite, $allowedRoots, $isWithinRoots): bool {
            if ($stats[0] + $stats[1] >= 50000) { $copyErr = ['payload_too_large', 'copy exceeds 50000 entry cap']; return false; }
            if (@is_link($src)) {
                $rp = @realpath($src);
                if ($rp === false) { $copyErr = ['permission_denied', 'refusing unresolved symlink']; return false; }
                $real = str_replace('\\', '/', $rp);
                if (!$isWithinRoots($real, $allowedRoots)) { $copyErr = ['permission_denied', 'path outside allowed_roots']; return false; }
                if (@is_dir($real)) { $copyErr = ['permission_denied', 'refusing symlink directory during recursive copy']; return false; }
                $src = $real;
            }
            if (@is_dir($src)) {
                if (@is_link($dst)) {
                    if (!$overwrite) { $copyErr = ['already_exists', 'destination already exists']; return false; }
                    if ((!@unlink($dst) && !@rmdir($dst)) || !@mkdir($dst, 0777)) { $copyErr = ['permission_denied', 'failed to replace symlink']; return false; }
                } elseif (@file_exists($dst)) {
                    if (!@is_dir($dst)) { $copyErr = ['not_a_directory', 'destination is a file']; return false; }
                } elseif (!@mkdir($dst, 0777)) {
                    $copyErr = ['permission_denied', 'failed to create directory']; return false;
                }
                $stats[1]++;
                $items = @scandir($src);
                if ($items === false) { $copyErr = ['permission_denied', 'cannot read source directory']; return false; }
                foreach ($items as $name) {
                    if ($name === '.' || $name === '..') continue;
                    if (!$copyTree("$src/$name", "$dst/$name")) return false;
                }
                return true;
            }
            if (!@is_file($src)) { $copyErr = ['not_a_file', 'unsupported source entry type']; return false; }
            if (!@is_readable($src)) { $copyErr = ['permission_denied', 'source file not readable']; return false; }
            if (@file_exists($dst) || @is_link($dst)) {
                if (!$overwrite) { $copyErr = ['already_exists', 'destination already exists']; return false; }
                if (@is_link($dst)) { if (!@unlink($dst) && !@rmdir($dst)) { $copyErr = ['permission_denied', 'failed to unlink symlink']; return false; } }
                elseif (@is_dir($dst)) { $copyErr = ['not_a_file', 'destination is a directory']; return false; }
            }
            if (!@copy($src, $dst)) { $copyErr = ['permission_denied', 'failed to copy file']; return false; }
            clearstatcache(true, $dst);
            $stats[0]++;
            $stats[2] += (int) (@filesize($dst) ?: 0);
            return true;
        };
        if (!$copyTree($srcReal, $dstTarget)) return $errOut($copyErr[0] ?? 'io_error', $copyErr[1] ?? 'copy failed');
        $real = @realpath($dstTarget);
        return ['ok' => '1', 'resolved_path' => $real !== false ? str_replace('\\', '/', $real) : $dstTarget, 'copied_files' => (string) $stats[0], 'copied_dirs' => (string) $stats[1], 'bytes_copied' => (string) $stats[2]];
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
        if (!$hasMode && !$hasMtime && !$hasAtime) return $errOut('invalid_argument', 'one of mode, mtime or atime is required');
        $modeVal = 0; $mtimeVal = 0; $atimeVal = 0;
        if ($hasMode) {
            $parsedMode = $parseAttrUint($modeRaw);
            if ($parsedMode === null || $parsedMode > 4095) return $errOut('invalid_argument', 'mode must be an integer from 0 to 4095');
            $modeVal = $parsedMode;
        }
        if ($hasMtime) {
            $parsedMtime = $parseAttrUint($mtimeRaw);
            if ($parsedMtime === null) return $errOut('invalid_argument', 'mtime must be a non-negative integer');
            $mtimeVal = $parsedMtime;
        }
        if ($hasAtime) {
            $parsedAtime = $parseAttrUint($atimeRaw);
            if ($parsedAtime === null) return $errOut('invalid_argument', 'atime must be a non-negative integer');
            $atimeVal = $parsedAtime;
        }
        if ($isDanglingLink($rawPath)) return $errOut('permission_denied', 'refusing unresolved symlink');
        $resolved = $resolvePath($rawPath);
        if (!$isWithinRoots($resolved, $allowedRoots)) return $errOut('permission_denied', 'path outside allowed_roots');
        if ($resolved === '/' || preg_match('/^[A-Za-z]:[\\\/]?$/', $resolved) === 1) return $errOut('invalid_argument', 'cannot modify attributes of filesystem root');
        clearstatcache(true, $resolved);
        if (!@file_exists($resolved)) return $errOut('path_not_found', 'path not found');

        if ($hasMode && !@chmod($resolved, $modeVal)) {
            return $errOut(@is_writable($resolved) ? 'io_error' : 'permission_denied', 'failed to change mode');
        }
        if ($hasMtime || $hasAtime) {
            $curMtime = $hasMtime ? $mtimeVal : @filemtime($resolved);
            $curAtime = $hasAtime ? $atimeVal : @fileatime($resolved);
            if ($curMtime === false || $curAtime === false) return $errOut('io_error', 'failed to stat timestamps');
            if (!@touch($resolved, (int) $curMtime, (int) $curAtime)) {
                return $errOut(@is_writable($resolved) ? 'io_error' : 'permission_denied', 'failed to set timestamps');
            }
        }
        clearstatcache(true, $resolved);
        $st = @stat($resolved);
        if ($st === false) return $errOut('io_error', 'failed to stat path');
        return [
            'ok' => '1', 'resolved_path' => $resolved,
            'mode' => (string) ($st['mode'] & 07777),
            'mtime' => (string) ((int) $st['mtime']),
            'atime' => (string) ((int) $st['atime']),
        ];
    }

    return $errOut('invalid_argument', "unknown action: $op");
};
