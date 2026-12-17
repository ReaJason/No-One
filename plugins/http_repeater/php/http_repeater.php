<?php
/**
 * NoOne HTTP Repeater Plugin (net.http_repeater v1.0.0) for PHP 5.3 - 8.x.
 * Uses cURL when available, with automatic fallback to stream_socket_client HTTP/1.1 client.
 */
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

    $method = strtoupper(trim($argStr('m', 'GET')));
    $validMethods = array('GET' => 1, 'POST' => 1, 'PUT' => 1, 'DELETE' => 1, 'PATCH' => 1, 'HEAD' => 1, 'OPTIONS' => 1);
    if (!isset($validMethods[$method])) return $errOut('invalid_method', 'unsupported HTTP method: ' . $method);

    $rawUrl = trim($argStr('u', ''));
    if ($rawUrl === '') return $errOut('invalid_url', 'url is required');
    $parsed = @parse_url($rawUrl);
    if (!is_array($parsed) || !isset($parsed['scheme']) || !isset($parsed['host'])) {
        return $errOut('invalid_url', 'valid http/https URL is required');
    }
    $scheme = strtolower($parsed['scheme']);
    if ($scheme !== 'http' && $scheme !== 'https') {
        return $errOut('invalid_url', 'unsupported URL scheme: ' . $scheme);
    }

    $timeoutMs = max(500, min(25000, $argInt('t', 10000)));
    $followRedirects = trim($argStr('r', '0')) === '1';
    $insecureTls = trim($argStr('k', '1')) !== '0';
    $maxBody = max(1024, min(4194304, $argInt('mx', 2097152)));
    $reqBody = $argBytes('b');

    $reqHeaders = array();
    $rawHdrs = $argStr('h', '');
    if ($rawHdrs !== '') {
        foreach (preg_split('/\r?\n/', $rawHdrs) as $line) {
            $pos = strpos($line, ':');
            if ($pos === false || $pos <= 0) continue;
            $hk = trim(substr($line, 0, $pos));
            $hv = trim(substr($line, $pos + 1));
            if ($hk !== '' && strpos($hk, "\r") === false && strpos($hk, "\n") === false && strpos($hv, "\r") === false && strpos($hv, "\n") === false) {
                $reqHeaders[] = array($hk, $hv);
            }
        }
    }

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

    $statusCode = 0;
    $statusText = '';
    $protoVer = 'HTTP/1.1';
    $respHeaders = '';
    $respBody = '';
    $truncated = false;
    $finalUrl = $rawUrl;
    $backend = '';

    if ($canCall('curl_init') && $canCall('curl_exec')) {
        $backend = 'curl';
        $ch = @curl_init();
        if ($ch === false) return $errOut('request_failed', 'curl_init failed');
        $curlHdrs = array();
        $hasExpect = false;
        foreach ($reqHeaders as $pair) {
            $lk = strtolower($pair[0]);
            if ($lk === 'content-length') continue;
            if ($lk === 'expect') $hasExpect = true;
            $curlHdrs[] = $pair[0] . ': ' . $pair[1];
        }
        if (!$hasExpect) $curlHdrs[] = 'Expect:';

        @curl_setopt($ch, CURLOPT_URL, $rawUrl);
        @curl_setopt($ch, CURLOPT_CUSTOMREQUEST, $method);
        @curl_setopt($ch, CURLOPT_RETURNTRANSFER, false);
        @curl_setopt($ch, CURLOPT_HEADER, false);
        if (!@curl_setopt($ch, CURLOPT_HTTPHEADER, $curlHdrs)) {
            @curl_close($ch);
            return $errOut('invalid_header', 'failed to configure HTTP request headers');
        }
        @curl_setopt($ch, CURLOPT_TIMEOUT_MS, $timeoutMs);
        @curl_setopt($ch, CURLOPT_CONNECTTIMEOUT_MS, min($timeoutMs, 10000));
        @curl_setopt($ch, CURLOPT_FOLLOWLOCATION, $followRedirects);
        @curl_setopt($ch, CURLOPT_MAXREDIRS, 10);
        @curl_setopt($ch, CURLOPT_SSL_VERIFYPEER, !$insecureTls);
        @curl_setopt($ch, CURLOPT_SSL_VERIFYHOST, $insecureTls ? 0 : 2);
        if ($method === 'HEAD') {
            @curl_setopt($ch, CURLOPT_NOBODY, true);
        } elseif ($reqBody !== '' || $method === 'POST' || $method === 'PUT' || $method === 'PATCH') {
            @curl_setopt($ch, CURLOPT_POSTFIELDS, $reqBody);
        }

        $maxHeaderBytes = 131072;
        $headerLines = array();
        $headerBytes = 0;
        $headerTooLarge = false;
        $bodyLen = 0;
        @curl_setopt($ch, CURLOPT_HEADERFUNCTION, function ($curlHandle, $line) use (&$headerLines, &$headerBytes, &$headerTooLarge, $maxHeaderBytes) {
            $n = strlen($line);
            $trimmed = trim($line);
            if (stripos($trimmed, 'HTTP/') === 0) {
                $headerLines = array();
                $headerBytes = 0;
            }
            $headerBytes += $n;
            if ($headerBytes > $maxHeaderBytes) {
                $headerTooLarge = true;
                return 0;
            }
            if ($trimmed !== '') {
                $headerLines[] = $trimmed;
            }
            return $n;
        });
        @curl_setopt($ch, CURLOPT_WRITEFUNCTION, function ($curlHandle, $chunk) use (&$respBody, &$bodyLen, &$truncated, $maxBody) {
            $n = strlen($chunk);
            if ($bodyLen + $n > $maxBody) {
                $allow = $maxBody - $bodyLen;
                if ($allow > 0) {
                    $respBody .= substr($chunk, 0, $allow);
                    $bodyLen = $maxBody;
                }
                $truncated = true;
                return 0;
            }
            $respBody .= $chunk;
            $bodyLen += $n;
            return $n;
        });

        $okExec = @curl_exec($ch);
        $errno = @curl_errno($ch);
        $err = @curl_error($ch);
        $effUrl = @curl_getinfo($ch, CURLINFO_EFFECTIVE_URL);
        @curl_close($ch);

        if ($headerTooLarge) {
            return $errOut('decode_failed', 'HTTP response headers exceed maximum size');
        }
        if ($okExec === false && !($truncated && $errno === 23)) {
            $code = ($errno === 28) ? 'timeout' : (($errno === 35 || $errno === 51 || $errno === 60) ? 'tls_failed' : 'request_failed');
            return $errOut($code, $err !== '' ? $err : ('curl error ' . $errno));
        }

        if (is_string($effUrl) && $effUrl !== '') $finalUrl = $effUrl;

        if (count($headerLines) === 0 || !preg_match('/^(HTTP\/[0-9.]+)\s+(\d{3})(?:\s+(.*))?$/i', $headerLines[0], $m)) {
            return $errOut('decode_failed', 'invalid HTTP status line');
        }
        $protoVer = strtoupper($m[1]);
        $statusCode = (int) $m[2];
        $statusText = isset($m[3]) ? trim($m[3]) : '';
        if ($statusCode < 100 || $statusCode > 599) {
            return $errOut('decode_failed', 'HTTP status code out of range: ' . $statusCode);
        }
        for ($i = 1; $i < count($headerLines); $i++) {
            $ln = $headerLines[$i];
            if ($ln === '') continue;
            $c = strpos($ln, ':');
            if ($c === false || $c <= 0 || trim(substr($ln, 0, $c)) === '') {
                return $errOut('decode_failed', 'malformed HTTP response header: ' . $ln);
            }
            $respHeaders .= $ln . "\r\n";
        }
    } elseif ($canCall('stream_socket_client')) {
        $backend = 'stream';
        $curUrl = $rawUrl;
        $curMethod = $method;
        $curBody = $reqBody;
        $deadline = $t0 + ($timeoutMs / 1000.0);
        $hops = 0;

        while (true) {
            $p = @parse_url($curUrl);
            if (!is_array($p) || !isset($p['host'])) return $errOut('invalid_url', 'invalid redirect URL');
            $sc = isset($p['scheme']) ? strtolower($p['scheme']) : 'http';
            $host = $p['host'];
            $port = isset($p['port']) ? (int) $p['port'] : ($sc === 'https' ? 443 : 80);
            $path = isset($p['path']) && $p['path'] !== '' ? $p['path'] : '/';
            if (isset($p['query']) && $p['query'] !== '') $path .= '?' . $p['query'];

            $rem = $deadline - microtime(true);
            if ($rem <= 0) return $errOut('timeout', 'request timed out');

            $ctxOpts = array('ssl' => array('verify_peer' => !$insecureTls, 'verify_peer_name' => !$insecureTls, 'allow_self_signed' => $insecureTls));
            $ctx = @stream_context_create($ctxOpts);
            $dialHost = (strpos($host, ':') !== false && $host[0] !== '[') ? ('[' . $host . ']') : $host;
            $proto = ($sc === 'https') ? 'tls://' : 'tcp://';
            $errno = 0; $errstr = '';
            $fp = @stream_socket_client($proto . $dialHost . ':' . $port, $errno, $errstr, min($rem, 10.0), STREAM_CLIENT_CONNECT, $ctx);
            if ($fp === false) {
                return $errOut('request_failed', $errstr !== '' ? $errstr : ('connect failed: ' . $errno));
            }
            @stream_set_timeout($fp, (int) floor($rem), (int) (($rem - floor($rem)) * 1000000));

            $hasHost = false; $hasConn = false; $hasLen = false;
            foreach ($reqHeaders as $pair) {
                $lk = strtolower($pair[0]);
                if ($lk === 'host') $hasHost = true;
                elseif ($lk === 'connection') $hasConn = true;
                elseif ($lk === 'content-length') $hasLen = true;
            }
            $wire = $curMethod . ' ' . $path . " HTTP/1.1\r\n";
            if (!$hasHost) {
                $defPort = ($sc === 'http' && $port === 80) || ($sc === 'https' && $port === 443);
                $wire .= 'Host: ' . $host . ($defPort ? '' : (':' . $port)) . "\r\n";
            }
            if (!$hasConn) $wire .= "Connection: close\r\n";
            if (!$hasLen && ($curBody !== '' || $curMethod === 'POST' || $curMethod === 'PUT' || $curMethod === 'PATCH')) {
                $wire .= 'Content-Length: ' . strlen($curBody) . "\r\n";
            }
            foreach ($reqHeaders as $pair) {
                $wire .= $pair[0] . ': ' . $pair[1] . "\r\n";
            }
            $wire .= "\r\n" . $curBody;
            @fwrite($fp, $wire);

            $raw = '';
            $meta = array();
            while (!feof($fp)) {
                $chunk = @fread($fp, 8192);
                if ($chunk === false || $chunk === '') {
                    $meta = @stream_get_meta_data($fp);
                    if (isset($meta['timed_out']) && $meta['timed_out']) {
                        @fclose($fp);
                        return $errOut('timeout', 'request timed out');
                    }
                    break;
                }
                $raw .= $chunk;
                if (strlen($raw) > $maxBody + 131072) break;
            }
            @fclose($fp);

            $sep = strpos($raw, "\r\n\r\n");
            $sepLen = 4;
            if ($sep === false) { $sep = strpos($raw, "\n\n"); $sepLen = 2; }
            if ($sep === false) return $errOut('decode_failed', 'malformed HTTP response');

            $hdrPart = substr($raw, 0, $sep);
            $bodyPart = substr($raw, $sep + $sepLen);
            $lines = preg_split('/\r?\n/', $hdrPart);
            $statusCode = 0; $statusText = ''; $protoVer = 'HTTP/1.1'; $respHeaders = '';
            $chunked = false; $location = ''; $contentLength = -1;
            if (!is_array($lines) || count($lines) === 0 || !preg_match('/^(HTTP\/[0-9.]+)\s+(\d{3})(?:\s+(.*))?$/i', trim($lines[0]), $m)) {
                return $errOut('decode_failed', 'invalid HTTP status line');
            }
            $protoVer = strtoupper($m[1]);
            $statusCode = (int) $m[2];
            $statusText = isset($m[3]) ? trim($m[3]) : '';
            if ($statusCode < 100 || $statusCode > 599) {
                return $errOut('decode_failed', 'HTTP status code out of range: ' . $statusCode);
            }
            for ($i = 1; $i < count($lines); $i++) {
                $ln = trim($lines[$i]);
                if ($ln === '') continue;
                $c = strpos($ln, ':');
                if ($c === false || $c <= 0) {
                    return $errOut('decode_failed', 'malformed HTTP response header: ' . $ln);
                }
                $hkRaw = trim(substr($ln, 0, $c));
                if ($hkRaw === '') {
                    return $errOut('decode_failed', 'empty HTTP response header name: ' . $ln);
                }
                $respHeaders .= $ln . "\r\n";
                $hk = strtolower($hkRaw);
                $hv = trim(substr($ln, $c + 1));
                if ($hk === 'content-length') {
                    if (!preg_match('/^\d+$/', $hv)) {
                        return $errOut('decode_failed', 'invalid Content-Length header: ' . $hv);
                    }
                    $contentLength = (int) $hv;
                } elseif ($hk === 'transfer-encoding' && stripos($hv, 'chunked') !== false) {
                    $chunked = true;
                } elseif ($hk === 'location' && $location === '') {
                    $location = $hv;
                }
            }

            if ($followRedirects && $location !== '' && $hops < 10 && ($statusCode === 301 || $statusCode === 302 || $statusCode === 303 || $statusCode === 307 || $statusCode === 308)) {
                if (preg_match('/^https?:\/\//i', $location)) {
                    $curUrl = $location;
                } elseif (substr($location, 0, 1) === '/') {
                    $defPort = ($sc === 'http' && $port === 80) || ($sc === 'https' && $port === 443);
                    $curUrl = $sc . '://' . $host . ($defPort ? '' : (':' . $port)) . $location;
                } else {
                    $baseDir = substr($path, 0, strrpos($path, '/') + 1);
                    $defPort = ($sc === 'http' && $port === 80) || ($sc === 'https' && $port === 443);
                    $curUrl = $sc . '://' . $host . ($defPort ? '' : (':' . $port)) . $baseDir . $location;
                }
                if ($statusCode === 303 || (($statusCode === 301 || $statusCode === 302) && $curMethod === 'POST')) {
                    $curMethod = 'GET';
                    $curBody = '';
                }
                $finalUrl = $curUrl;
                $hops++;
                continue;
            }

            if ($curMethod === 'HEAD' || $statusCode === 204 || $statusCode === 304) {
                $bodyPart = '';
            } elseif ($chunked) {
                $decoded = '';
                $pos = 0;
                $len = strlen($bodyPart);
                $sawZero = false;
                while (true) {
                    if ($pos >= $len) {
                        return $errOut('decode_failed', 'unexpected EOF reading chunk size');
                    }
                    $nl = strpos($bodyPart, "\n", $pos);
                    if ($nl === false) {
                        return $errOut('decode_failed', 'unexpected EOF reading chunk size');
                    }
                    $szLine = trim(substr($bodyPart, $pos, $nl - $pos));
                    $semi = strpos($szLine, ';');
                    if ($semi !== false) $szLine = trim(substr($szLine, 0, $semi));
                    if ($szLine === '' || !preg_match('/^[0-9a-fA-F]+$/', $szLine)) {
                        return $errOut('decode_failed', 'invalid chunk size: ' . $szLine);
                    }
                    $csz = (int) hexdec($szLine);
                    $pos = $nl + 1;
                    if ($csz === 0) {
                        $sawZero = true;
                        break;
                    }
                    $need = $maxBody - strlen($decoded);
                    if ($csz > $need) {
                        if ($pos + $need > $len) {
                            return $errOut('decode_failed', 'unexpected EOF reading chunk body');
                        }
                        if ($need > 0) $decoded .= substr($bodyPart, $pos, $need);
                        $truncated = true;
                        break;
                    }
                    if ($pos + $csz > $len) {
                        return $errOut('decode_failed', 'unexpected EOF reading chunk body');
                    }
                    $decoded .= substr($bodyPart, $pos, $csz);
                    $pos += $csz;
                    if (substr($bodyPart, $pos, 2) === "\r\n") {
                        $pos += 2;
                    } elseif (substr($bodyPart, $pos, 1) === "\n") {
                        $pos += 1;
                    } else {
                        return $errOut('decode_failed', 'invalid chunk terminator');
                    }
                }
                if (!$truncated && !$sawZero) {
                    return $errOut('decode_failed', 'unexpected EOF before terminating chunk');
                }
                $bodyPart = $decoded;
            } elseif ($contentLength >= 0) {
                $targetLen = $contentLength > $maxBody ? $maxBody : $contentLength;
                if ($contentLength > $maxBody) {
                    $truncated = true;
                }
                if (strlen($bodyPart) < $targetLen) {
                    return $errOut('decode_failed', 'unexpected EOF reading response body');
                }
                $bodyPart = substr($bodyPart, 0, $targetLen);
            }
            if (strlen($bodyPart) > $maxBody) {
                $respBody = substr($bodyPart, 0, $maxBody);
                $truncated = true;
            } else {
                $respBody = $bodyPart;
            }
            break;
        }
    } else {
        return $errOut('net_disabled', 'PHP outbound HTTP functions (curl / stream_socket_client) are unavailable.');
    }

    $origSize = strlen($respBody);
    $wireBody = $respBody;
    $zipFlag = '';
    if ($origSize > 512 && $canCall('gzencode')) {
        $gz = @gzencode($respBody, 6);
        if (is_string($gz) && strlen($gz) < $origSize) {
            $wireBody = $gz;
            $zipFlag = 'g';
        }
    }

    $dur = (int) round((microtime(true) - $t0) * 1000);
    return array(
        'ok' => '1',
        'sc' => (string) $statusCode,
        'st' => $statusText,
        'pv' => $protoVer,
        'rh' => $respHeaders,
        'rb' => class_exists('NoOneBytes') ? new NoOneBytes($wireBody) : $wireBody,
        'z' => $zipFlag,
        'sz' => (string) $origSize,
        'tr' => $truncated ? '1' : '0',
        'ms' => (string) $dur,
        'b' => $backend,
        'fu' => $finalUrl,
    );
};
