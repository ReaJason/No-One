<?php
return function ($action, $args) {
    if ($action === 'close') {
        return array();
    }
    if ($action !== 'exec') {
        throw new InvalidArgumentException('unsupported action: ' . $action);
    }

    $t0 = microtime(true);

    $disabledRaw = trim((string) @ini_get('disable_functions'));
    $disabled = array();
    if ($disabledRaw !== '') {
        foreach (explode(',', $disabledRaw) as $fn) {
            $fn = strtolower(trim($fn));
            if ($fn !== '') {
                $disabled[$fn] = true;
            }
        }
    }
    $canCall = function ($fn) use ($disabled) {
        return function_exists($fn) && !isset($disabled[strtolower($fn)]);
    };

    $unwrapVal = function ($v) {
        if (is_object($v)) {
            if (isset($v->data)) {
                return (string) $v->data;
            }
            if (isset($v->value)) {
                return $v->value;
            }
            if (isset($v->items) && is_array($v->items)) {
                return $v->items;
            }
        }
        return $v;
    };

    $mapGet = function ($m, $k, $def) use ($unwrapVal) {
        if (!is_array($m) || !array_key_exists($k, $m)) {
            return $def;
        }
        $v = $unwrapVal($m[$k]);
        return $v === null ? $def : $v;
    };

    $mapStr = function ($m, $k, $def) use ($mapGet) {
        $v = $mapGet($m, $k, null);
        if ($v === null) {
            return $def;
        }
        if (is_bool($v)) {
            return $v ? '1' : '0';
        }
        return is_scalar($v) ? (string) $v : $def;
    };

    $mapInt = function ($m, $k, $def) use ($mapGet) {
        $v = $mapGet($m, $k, null);
        if ($v === null || $v === '') {
            return $def;
        }
        if (is_int($v) || is_float($v)) {
            return (int) $v;
        }
        if (is_string($v)) {
            $s = trim($v);
            if ($s !== '' && is_numeric($s)) {
                return (int) $s;
            }
        }
        return $def;
    };

    $mapOptInt = function ($m, $k) use ($mapGet) {
        $v = $mapGet($m, $k, null);
        if ($v === null || $v === '') {
            return null;
        }
        if (is_int($v) || is_float($v)) {
            return (int) $v;
        }
        if (is_string($v)) {
            $s = trim($v);
            if ($s !== '' && is_numeric($s)) {
                return (int) $s;
            }
        }
        return null;
    };

    $mapBool = function ($m, $k, $def) use ($mapGet) {
        $v = $mapGet($m, $k, null);
        if ($v === null || $v === '') {
            return $def;
        }
        if (is_bool($v)) {
            return $v;
        }
        if (is_int($v) || is_float($v)) {
            return ((int) $v) !== 0;
        }
        $s = strtolower(trim((string) $v));
        if ($s === '1' || $s === 'true' || $s === 'yes' || $s === 'on') {
            return true;
        }
        if ($s === '0' || $s === 'false' || $s === 'no' || $s === 'off') {
            return false;
        }
        return $def;
    };

    $mapList = function ($m, $k) use ($mapGet) {
        $v = $mapGet($m, $k, null);
        return is_array($v) ? array_values($v) : array();
    };

    $mapArr = function ($m, $k) use ($mapGet) {
        $v = $mapGet($m, $k, null);
        return is_array($v) ? $v : array();
    };

    $propStr = function ($props, $keys, $def) use ($unwrapVal) {
        if (!is_array($props)) {
            return $def;
        }
        foreach ($keys as $k) {
            if (isset($props[$k])) {
                $val = (string) $unwrapVal($props[$k]);
                if ($val !== '') {
                    return $val;
                }
            }
            $lk = strtolower($k);
            foreach ($props as $pk => $pv) {
                if (strtolower((string) $pk) === $lk) {
                    $val = (string) $unwrapVal($pv);
                    if ($val !== '') {
                        return $val;
                    }
                }
            }
        }
        return $def;
    };

    $clamp = function ($v, $lo, $hi) {
        if ($v < $lo) {
            return $lo;
        }
        if ($v > $hi) {
            return $hi;
        }
        return $v;
    };

    $sanitizeUtf8 = function ($str) {
        $s = (string) $str;
        if ($s === '') {
            return '';
        }
        if (preg_match('//u', $s) === 1) {
            return $s;
        }
        if (function_exists('iconv')) {
            $conv = @iconv('UTF-8', 'UTF-8//IGNORE', $s);
            if (is_string($conv)) {
                return $conv;
            }
        }
        return preg_replace('/[\x80-\xFF]/', '?', $s);
    };

    $truncateUtf8 = function ($str, $maxBytes) use ($sanitizeUtf8) {
        $s = $sanitizeUtf8($str);
        if (strlen($s) <= $maxBytes) {
            return array('text' => $s, 'truncated' => false);
        }
        $end = $maxBytes;
        while ($end > 0 && (ord($s[$end]) & 0xC0) === 0x80) {
            $end--;
        }
        return array('text' => substr($s, 0, $end), 'truncated' => true);
    };

    $encodeBinaryCell = function ($rawBytes, $previewBytes, $knownTotalSize = -1) {
        $raw = (string) $rawBytes;
        $len = strlen($raw);
        $total = $knownTotalSize >= $len ? (int) $knownTotalSize : $len;
        $truncated = $total > $previewBytes || $len > $previewBytes;
        $slice = $len > $previewBytes ? substr($raw, 0, $previewBytes) : $raw;
        return array(
            '$bin' => base64_encode($slice),
            'size' => $total,
            'truncated' => $truncated,
        );
    };

    $decodeParamBytes = function ($val) use ($unwrapVal) {
        if (is_object($val) && isset($val->data)) {
            return (string) $val->data;
        }
        $v = $unwrapVal($val);
        if (is_array($v) && isset($v['$bin'])) {
            $dec = base64_decode((string) $v['$bin'], true);
            return $dec === false ? '' : $dec;
        }
        if (is_string($v)) {
            if (substr($v, 0, 2) === '\\x' && preg_match('/^\\\\x[0-9a-fA-F]*$/', $v)) {
                return pack('H*', substr($v, 2));
            }
            $dec = base64_decode($v, true);
            return $dec === false ? $v : $dec;
        }
        return '';
    };

    $jsonEncodeSafe = function ($val) use (&$jsonEncodeSafe) {
        $encoded = @json_encode($val);
        if (is_string($encoded)) {
            return $encoded;
        }
        if ($val === null) {
            return 'null';
        }
        if (is_bool($val)) {
            return $val ? 'true' : 'false';
        }
        if (is_int($val) || is_float($val)) {
            return is_finite($val) ? (string) $val : 'null';
        }
        if (is_string($val)) {
            $out = '"';
            $n = strlen($val);
            for ($i = 0; $i < $n; $i++) {
                $ch = $val[$i];
                $o = ord($ch);
                if ($ch === '"') {
                    $out .= '\\"';
                } elseif ($ch === '\\') {
                    $out .= '\\\\';
                } elseif ($o === 8) {
                    $out .= '\\b';
                } elseif ($o === 12) {
                    $out .= '\\f';
                } elseif ($o === 10) {
                    $out .= '\\n';
                } elseif ($o === 13) {
                    $out .= '\\r';
                } elseif ($o === 9) {
                    $out .= '\\t';
                } elseif ($o < 32) {
                    $out .= sprintf('\\u%04x', $o);
                } else {
                    $out .= $ch;
                }
            }
            return $out . '"';
        }
        if (is_array($val)) {
            $isList = true;
            $idx = 0;
            foreach ($val as $k => $unused) {
                if ($k !== $idx) {
                    $isList = false;
                    break;
                }
                $idx++;
            }
            $parts = array();
            if ($isList) {
                foreach ($val as $item) {
                    $parts[] = $jsonEncodeSafe($item);
                }
                return '[' . implode(',', $parts) . ']';
            }
            foreach ($val as $k => $item) {
                $parts[] = $jsonEncodeSafe((string) $k) . ':' . $jsonEncodeSafe($item);
            }
            return '{' . implode(',', $parts) . '}';
        }
        return 'null';
    };

    $packResult = function ($payloadObj) use ($jsonEncodeSafe, $canCall) {
        $jsonStr = $jsonEncodeSafe($payloadObj);
        $origSize = strlen($jsonStr);
        $wire = $jsonStr;
        $z = '';
        if ($origSize > 512 && $canCall('gzencode')) {
            $gz = @gzencode($jsonStr, 6);
            if (is_string($gz) && strlen($gz) < $origSize) {
                $wire = $gz;
                $z = 'g';
            }
        }
        return array(
            'ok' => '1',
            'mode' => 'stateless',
            'sid' => '',
            'rj' => class_exists('NoOneBytes') ? new NoOneBytes($wire) : $wire,
            'z' => $z,
            'sz' => (string) $origSize,
        );
    };

    $packError = function ($code, $msg, $sqlState = '', $vendorCode = '', $failedIndex = null) use ($sanitizeUtf8) {
        $out = array(
            'ok' => '0',
            'mode' => 'stateless',
            'sid' => '',
            'error_code' => (string) $code,
            'error_message' => $sanitizeUtf8((string) $msg),
        );
        if ($sqlState !== '') {
            $out['sql_state'] = (string) $sqlState;
        }
        if ($vendorCode !== '') {
            $out['vendor_code'] = (string) $vendorCode;
        }
        if ($failedIndex !== null) {
            $out['failed_index'] = (string) ((int) $failedIndex);
        }
        return $out;
    };

    $classifyError = function ($msg, $sqlState = '', $vendorCode = '', $fallback = 'exec_failed') {
        $code = $fallback;
        $ss = strtoupper(trim((string) $sqlState));
        $vc = trim((string) $vendorCode);
        $m = (string) $msg;

        if ($ss !== '') {
            $cls = substr($ss, 0, 2);
            if ($ss === '42501') {
                $code = 'permission_denied';
            } elseif ($ss === '42P01' || $ss === '42703' || $ss === '42S02' || $ss === '42S22') {
                $code = 'object_not_found';
            } elseif ($ss === '57014') {
                $code = stripos($m, 'timeout') !== false ? 'timeout' : 'cancelled';
            } elseif ($ss === '55P03' || $ss === '40001' || $ss === '40P01') {
                $code = 'transaction_conflict';
            } elseif ($ss === '25006') {
                $code = 'read_only_violation';
            } elseif ($ss === '25P02') {
                $code = 'transaction_state_error';
            } elseif ($ss === 'IM002' || $ss === 'IM003') {
                $code = 'provider_missing';
            } elseif ($ss === 'HYT00' || $ss === 'HYT01') {
                $code = 'timeout';
            } elseif ($cls === '08') {
                $code = 'connect_failed';
            } elseif ($cls === '28') {
                $code = 'auth_failed';
            } elseif ($cls === '23') {
                $code = 'constraint_violation';
            } elseif ($cls === '40') {
                $code = 'transaction_conflict';
            } elseif ($cls === '42') {
                $code = 'sql_syntax_error';
            }
        }
        if ($vc !== '' && is_numeric($vc)) {
            $vn = (int) $vc;
            if ($vn === 1045 || $vn === 1044 || $vn === 1251 || $vn === 2059 || $vn === 1017) {
                $code = 'auth_failed';
            } elseif ($vn === 1064) {
                $code = 'sql_syntax_error';
            } elseif ($vn === 1146 || $vn === 1054 || $vn === 1049 || $vn === 942) {
                $code = 'object_not_found';
            } elseif ($vn === 1062 || $vn === 1451 || $vn === 1452 || $vn === 1048 || $vn === 19 || $vn === 1) {
                $code = 'constraint_violation';
            } elseif ($vn === 1213 || $vn === 1205 || $vn === 5) {
                $code = 'transaction_conflict';
            } elseif ($vn === 1317 || $vn === 1013) {
                $code = 'cancelled';
            } elseif ($vn === 1142 || $vn === 1143) {
                $code = 'permission_denied';
            } elseif ($vn === 1290 || $vn === 1792 || $vn === 8) {
                $code = 'read_only_violation';
            } elseif ($vn === 3024 || $vn === 2002 || $vn === 2006) {
                $code = $vn === 3024 ? 'timeout' : 'connect_failed';
            }
        }
        if ($code === $fallback) {
            if (preg_match('/UNIQUE constraint|FOREIGN KEY constraint|NOT NULL constraint|CHECK constraint|constraint failed|duplicate key/i', $m)) {
                $code = 'constraint_violation';
            } elseif (preg_match('/no such table|no such column|doesn\'t exist|does not exist|ORA-00942/i', $m)) {
                $code = 'object_not_found';
            } elseif (preg_match('/syntax error|ORA-00933|ORA-00900/i', $m)) {
                $code = 'sql_syntax_error';
            } elseif (preg_match('/readonly database|read-only|read only transaction/i', $m)) {
                $code = 'read_only_violation';
            } elseif (preg_match('/access denied|authentication failed|password authentication|ORA-01017|login failed/i', $m)) {
                $code = 'auth_failed';
            } elseif (preg_match('/SSL|TLS|certificate/i', $m)) {
                $code = 'tls_failed';
            } elseif (preg_match('/timed out|timeout|deadlock|database is locked/i', $m)) {
                $code = stripos($m, 'lock') !== false ? 'transaction_conflict' : 'timeout';
            } elseif (preg_match('/could not find driver|Data source name not found|driver not found/i', $m)) {
                $code = 'driver_missing';
            } elseif (preg_match('/unable to open database|connection refused|could not connect|No such file/i', $m)) {
                $code = 'connect_failed';
            }
        }
        return $code;
    };

    $detectBackends = function () {
        $pdoDrivers = array();
        if (class_exists('PDO')) {
            try {
                $pdoDrivers = PDO::getAvailableDrivers();
            } catch (Exception $ignored) {
                $pdoDrivers = array();
            }
        }
        $hasPdo = function ($name) use ($pdoDrivers) {
            return in_array($name, $pdoDrivers, true);
        };
        $isPhp7Plus = (defined('PHP_MAJOR_VERSION') && PHP_MAJOR_VERSION >= 7) || (defined('PHP_VERSION_ID') && PHP_VERSION_ID >= 70000);
        $list = array(
            array('name' => 'mysqli', 'backend' => 'mysqli', 'available' => extension_loaded('mysqli') && function_exists('mysqli_init'), 'version' => extension_loaded('mysqli') ? (string) phpversion('mysqli') : '', 'engines' => array('mysql', 'mariadb', 'gaussdb_mysql')),
            array('name' => 'pdo_mysql', 'backend' => 'pdo_mysql', 'available' => $hasPdo('mysql'), 'version' => extension_loaded('pdo_mysql') ? (string) phpversion('pdo_mysql') : '', 'engines' => array('mysql', 'mariadb', 'gaussdb_mysql')),
        );
        if (!$isPhp7Plus) {
            $list[] = array('name' => 'mysql', 'backend' => 'mysql', 'available' => extension_loaded('mysql') && function_exists('mysql_connect'), 'version' => extension_loaded('mysql') ? (string) phpversion('mysql') : '', 'engines' => array('mysql', 'mariadb'));
        }
        $list = array_merge($list, array(
            array('name' => 'pgsql', 'backend' => 'pgsql', 'available' => extension_loaded('pgsql') && function_exists('pg_connect'), 'version' => extension_loaded('pgsql') ? (string) phpversion('pgsql') : '', 'engines' => array('postgresql', 'opengauss', 'gaussdb', 'kingbase')),
            array('name' => 'pdo_pgsql', 'backend' => 'pdo_pgsql', 'available' => $hasPdo('pgsql'), 'version' => extension_loaded('pdo_pgsql') ? (string) phpversion('pdo_pgsql') : '', 'engines' => array('postgresql', 'opengauss', 'gaussdb', 'kingbase')),
            array('name' => 'oci8', 'backend' => 'oci8', 'available' => extension_loaded('oci8') && function_exists('oci_connect'), 'version' => extension_loaded('oci8') ? (string) phpversion('oci8') : '', 'engines' => array('oracle')),
            array('name' => 'pdo_oci', 'backend' => 'pdo_oci', 'available' => $hasPdo('oci'), 'version' => extension_loaded('pdo_oci') ? (string) phpversion('pdo_oci') : '', 'engines' => array('oracle')),
            array('name' => 'sqlsrv', 'backend' => 'sqlsrv', 'available' => extension_loaded('sqlsrv') && function_exists('sqlsrv_connect'), 'version' => extension_loaded('sqlsrv') ? (string) phpversion('sqlsrv') : '', 'engines' => array('sqlserver')),
            array('name' => 'pdo_sqlsrv', 'backend' => 'pdo_sqlsrv', 'available' => $hasPdo('sqlsrv'), 'version' => extension_loaded('pdo_sqlsrv') ? (string) phpversion('pdo_sqlsrv') : '', 'engines' => array('sqlserver')),
            array('name' => 'sqlite3', 'backend' => 'sqlite3', 'available' => class_exists('SQLite3'), 'version' => extension_loaded('sqlite3') ? (string) phpversion('sqlite3') : '', 'engines' => array('sqlite')),
            array('name' => 'pdo_sqlite', 'backend' => 'pdo_sqlite', 'available' => $hasPdo('sqlite'), 'version' => extension_loaded('pdo_sqlite') ? (string) phpversion('pdo_sqlite') : '', 'engines' => array('sqlite')),
            array('name' => 'pdo_odbc', 'backend' => 'pdo_odbc', 'available' => $hasPdo('odbc'), 'version' => extension_loaded('pdo_odbc') ? (string) phpversion('pdo_odbc') : '', 'engines' => array('dm', 'gaussdb', 'kingbase', 'oracle', 'sqlserver', 'postgresql', 'mysql', 'generic')),
            array('name' => 'odbc', 'backend' => 'odbc', 'available' => extension_loaded('odbc') && function_exists('odbc_connect'), 'version' => extension_loaded('odbc') ? (string) phpversion('odbc') : '', 'engines' => array('dm', 'gaussdb', 'kingbase', 'oracle', 'sqlserver', 'postgresql', 'mysql', 'generic')),
        ));
        return array('backends' => $list, 'pdo_drivers' => $pdoDrivers);
    };

    $resolveBackend = function ($engine, $family, $explicit, $dsn, $connstr) use ($detectBackends) {
        $det = $detectBackends();
        $avail = array();
        foreach ($det['backends'] as $item) {
            $avail[$item['backend']] = $item['available'];
        }
        if ($explicit !== '') {
            $explicitList = explode(',', $explicit);
            foreach ($explicitList as $rawCand) {
                $cand = strtolower(trim($rawCand));
                if ($cand !== '' && isset($avail[$cand]) && $avail[$cand]) {
                    return array('backend' => $cand, 'error' => '');
                }
            }
            return array('backend' => '', 'error' => 'requested PHP database backend is unavailable: ' . $explicit);
        }
        $candidates = array();
        if (stripos($dsn, 'odbc:') === 0) {
            $candidates = array('pdo_odbc', 'odbc');
        } elseif ($engine === 'sqlite' || $family === 'sqlite') {
            $candidates = array('sqlite3', 'pdo_sqlite');
        } elseif ($engine === 'mysql' || $engine === 'mariadb' || $engine === 'gaussdb_mysql' || $family === 'mysql') {
            $isPhp7Plus = (defined('PHP_MAJOR_VERSION') && PHP_MAJOR_VERSION >= 7) || (defined('PHP_VERSION_ID') && PHP_VERSION_ID >= 70000);
            $candidates = $isPhp7Plus ? array('mysqli', 'pdo_mysql', 'pdo_odbc', 'odbc') : array('mysqli', 'pdo_mysql', 'mysql', 'pdo_odbc', 'odbc');
        } elseif ($engine === 'postgresql' || $engine === 'opengauss' || $engine === 'gaussdb' || $engine === 'kingbase' || $family === 'postgresql') {
            $candidates = array('pgsql', 'pdo_pgsql', 'pdo_odbc', 'odbc');
        } elseif ($engine === 'oracle') {
            $candidates = array('oci8', 'pdo_oci', 'pdo_odbc', 'odbc');
        } elseif ($engine === 'sqlserver' || $family === 'sqlserver') {
            $candidates = array('sqlsrv', 'pdo_sqlsrv', 'pdo_odbc', 'odbc');
        } elseif ($engine === 'dm' || $engine === 'generic' || $family === 'oracle') {
            $candidates = array('pdo_odbc', 'odbc');
        } elseif ($connstr !== '') {
            $candidates = array('pdo_odbc', 'odbc');
        }
        foreach ($candidates as $cand) {
            if (!empty($avail[$cand])) {
                return array('backend' => $cand, 'error' => '');
            }
        }
        return array('backend' => '', 'error' => 'no available PHP extension for engine ' . $engine . ' (tried: ' . implode(', ', $candidates) . ')');
    };

    $mapKindByTypeName = function ($nativeType) {
        $t = strtolower(trim((string) $nativeType));
        if ($t === '') {
            return 'unknown';
        }
        if (strpos($t, 'bool') !== false || $t === 'bit') {
            return 'bool';
        }
        if (strpos($t, 'json') !== false) {
            return 'json';
        }
        if (strpos($t, 'uuid') !== false || strpos($t, 'uniqueidentifier') !== false) {
            return 'uuid';
        }
        if (strpos($t, 'blob') !== false || strpos($t, 'binary') !== false || strpos($t, 'bytea') !== false || strpos($t, 'raw') !== false || strpos($t, 'image') !== false) {
            return 'binary';
        }
        if (strpos($t, 'timestamptz') !== false || strpos($t, 'with time zone') !== false || strpos($t, 'datetimeoffset') !== false) {
            return 'timestamp_tz';
        }
        if (strpos($t, 'timestamp') !== false || strpos($t, 'datetime') !== false) {
            return 'timestamp';
        }
        if ($t === 'date') {
            return 'date';
        }
        if (strpos($t, 'time') !== false) {
            return 'time';
        }
        if (strpos($t, 'dec') !== false || strpos($t, 'num') !== false || strpos($t, 'money') !== false) {
            return 'decimal';
        }
        if (strpos($t, 'float') !== false || strpos($t, 'double') !== false || strpos($t, 'real') !== false) {
            return 'float';
        }
        if (strpos($t, 'int') !== false || strpos($t, 'serial') !== false || $t === 'oid' || $t === 'year') {
            return 'int';
        }
        if (strpos($t, 'geom') !== false || strpos($t, 'point') !== false || strpos($t, 'polygon') !== false) {
            return 'geometry';
        }
        if (substr($t, 0, 1) === '_' || strpos($t, 'array') !== false) {
            return 'array';
        }
        if (strpos($t, 'char') !== false || strpos($t, 'text') !== false || strpos($t, 'clob') !== false || strpos($t, 'str') !== false || strpos($t, 'xml') !== false) {
            return 'text';
        }
        return 'unknown';
    };

    $enforceBudgetOnRows = function ($baseObj, $rows, $byteBudget) use ($jsonEncodeSafe) {
        $shell = $baseObj;
        $shell['rows'] = array();
        $shell['row_count'] = 0;
        $used = strlen($jsonEncodeSafe($shell)) + 64;
        $accepted = array();
        $budgetExhausted = false;
        $n = count($rows);
        for ($i = 0; $i < $n; $i++) {
            $rb = strlen($jsonEncodeSafe($rows[$i])) + (count($accepted) > 0 ? 1 : 0);
            if ($used + $rb > $byteBudget) {
                $budgetExhausted = true;
                break;
            }
            $accepted[] = $rows[$i];
            $used += $rb;
        }
        return array('rows' => $accepted, 'budget_exhausted' => $budgetExhausted);
    };

    $checkAffBounds = function ($aff, $minAff, $maxAff) {
        if ($minAff !== null && $aff < $minAff) {
            return 'affected rows ' . $aff . ' below min_aff ' . $minAff;
        }
        if ($maxAff !== null && $aff > $maxAff) {
            return 'affected rows ' . $aff . ' exceeds max_aff ' . $maxAff;
        }
        return '';
    };

    $subAction = strtolower(trim($mapStr($args, 'a', '')));
    if ($subAction === '') {
        return $packError('invalid_argument', 'action (a) is required');
    }

    if ($subAction === 'close') {
        return $packResult(array(
            'kind' => 'ok',
            'elapsed_ms' => (int) round((microtime(true) - $t0) * 1000),
        ));
    }

    if ($subAction === 'hello') {
        $det = $detectBackends();
        return $packResult(array(
            'kind' => 'hello',
            'plugin_id' => 'db.manager',
            'plugin_ver' => '1.0.0',
            'runtime' => array(
                'language' => 'php',
                'version' => PHP_VERSION,
                'sapi' => php_sapi_name(),
                'os' => PHP_OS,
                'arch' => PHP_INT_SIZE === 8 ? 'amd64' : '386',
            ),
            'backends' => $det['backends'],
            'pdo_drivers' => $det['pdo_drivers'],
            'capabilities' => array(
                'transactions_interactive' => false,
                'transactions_batch' => true,
                'cursors' => false,
                'cancel' => false,
                'ddl_extract' => true,
                'binary_cells' => true,
                'read_only_session' => true,
                'structured_mutate' => true,
                'meta_fallback' => false,
            ),
            'elapsed_ms' => (int) round((microtime(true) - $t0) * 1000),
        ));
    }

    if ($subAction === 'drivers') {
        $det = $detectBackends();
        $candidates = array();
        foreach ($det['backends'] as $b) {
            $candidates[] = array(
                'driver' => $b['backend'],
                'loaded' => $b['available'],
                'source' => 'php_extension',
                'compatible' => $b['available'],
                'version' => $b['version'],
            );
        }
        return $packResult(array(
            'kind' => 'drivers',
            'runtime' => array(
                'language' => 'php',
                'version' => PHP_VERSION,
                'sapi' => php_sapi_name(),
                'os' => PHP_OS,
            ),
            'backends' => $det['backends'],
            'pdo_drivers' => $det['pdo_drivers'],
            'candidates' => $candidates,
            'elapsed_ms' => (int) round((microtime(true) - $t0) * 1000),
        ));
    }

    if ($subAction === 'tx' || $subAction === 'fetch' || $subAction === 'close_cursor' || $subAction === 'cancel' || $subAction === 'meta_fallback') {
        return $packError('capability_unsupported', 'action ' . $subAction . ' is not supported on stateless PHP runtime');
    }

    if ($subAction !== 'open' && $subAction !== 'test' && $subAction !== 'ping' && $subAction !== 'query' && $subAction !== 'exec') {
        return $packError('invalid_argument', 'unsupported action: ' . $subAction);
    }

    $c = $mapArr($args, 'c');
    $engine = strtolower(trim($mapStr($c, 'engine', '')));
    $family = strtolower(trim($mapStr($c, 'family', '')));
    if ($family === '') {
        if ($engine === 'mysql' || $engine === 'mariadb' || $engine === 'gaussdb_mysql') {
            $family = 'mysql';
        } elseif ($engine === 'postgresql' || $engine === 'opengauss' || $engine === 'gaussdb' || $engine === 'kingbase') {
            $family = 'postgresql';
        } elseif ($engine === 'sqlite') {
            $family = 'sqlite';
        } elseif ($engine === 'oracle' || $engine === 'dm') {
            $family = 'oracle';
        } elseif ($engine === 'sqlserver') {
            $family = 'sqlserver';
        }
    }
    $explicitBackend = strtolower(trim($mapStr($c, 'backend', '')));
    $dsn = $mapStr($c, 'dsn', '');
    $connstr = $mapStr($c, 'connstr', '');
    $url = $mapStr($c, 'url', '');
    $host = $mapStr($c, 'host', '127.0.0.1');
    $port = $mapInt($c, 'port', 0);
    $database = $mapStr($c, 'database', '');
    $schema = $mapStr($c, 'schema', '');
    $user = $mapStr($c, 'user', '');
    $pass = $mapStr($c, 'pass', '');
    $props = $mapArr($c, 'props');
    $after = $mapList($c, 'after');
    $connectTimeoutMs = $clamp($mapInt($c, 'connect_timeout_ms', 10000), 200, 30000);
    $queryTimeoutMs = $clamp($mapInt($args, 'to', $mapInt($c, 'query_timeout_ms', 15000)), 200, 30000);
    $readOnly = $mapBool($args, 'ro', $mapBool($c, 'read_only', false));
    $previewBytes = $clamp($mapInt($args, 'pb', $mapInt($c, 'preview_bytes', 16384)), 64, 65536);
    $maxRows = $clamp($mapInt($args, 'mx', 200), 0, 1000);
    $byteBudget = $clamp($mapInt($args, 'bb', 524288), 256, 524288);
    $q = trim($mapStr($args, 'q', ''));
    $params = $mapList($args, 'p');
    $stList = $mapList($args, 'st');
    $stBoundsRaw = $mapList($args, 'st_bounds');
    $stBounds = array();
    $hasStBounds = false;
    $sbLen = count($stBoundsRaw);
    for ($sbi = 0; $sbi < $sbLen; $sbi++) {
        $sbItem = $unwrapVal($stBoundsRaw[$sbi]);
        if (is_array($sbItem)) {
            $bMin = $mapOptInt($sbItem, 'min_aff');
            $bMax = $mapOptInt($sbItem, 'max_aff');
            if ($bMin !== null || $bMax !== null) {
                $stBounds[$sbi] = array('min_aff' => $bMin, 'max_aff' => $bMax);
                $hasStBounds = true;
                continue;
            }
        }
        $stBounds[$sbi] = null;
    }
    $checkStmtBound = function ($idx, $item) use ($stBounds, $checkAffBounds) {
        if (!isset($stBounds[$idx]) || !is_array($stBounds[$idx])) {
            return '';
        }
        $aff = isset($item['affected_rows']) ? (int) $item['affected_rows'] : (isset($item['row_count']) ? (int) $item['row_count'] : 0);
        return $checkAffBounds($aff, $stBounds[$idx]['min_aff'], $stBounds[$idx]['max_aff']);
    };
    $atomic = $mapBool($args, 'atomic', false);
    $minAff = $mapOptInt($args, 'min_aff');
    $maxAff = $mapOptInt($args, 'max_aff');

    $resolved = $resolveBackend($engine, $family, $explicitBackend, $dsn, $connstr);
    if ($resolved['backend'] === '') {
        return $packError('driver_missing', $resolved['error']);
    }
    $backend = $resolved['backend'];

    $capabilities = array(
        'transactions_interactive' => false,
        'transactions_batch' => true,
        'cursors' => false,
        'cancel' => false,
        'ddl_extract' => true,
        'binary_cells' => true,
        'read_only_session' => ($backend !== 'odbc' && ($backend === 'sqlite3' || $backend === 'pdo_sqlite' || $family === 'mysql' || $family === 'postgresql' || $family === 'oracle')),
        'structured_mutate' => true,
        'meta_fallback' => false,
    );
    $sessionInfo = array('mode' => 'stateless', 'transaction' => 'none', 'read_only' => ($readOnly && !empty($capabilities['read_only_session'])));
    $appendBatchResult = function (&$results, &$usedBytes, &$batchTruncated, &$batchBudgetExhausted, $item, $budget) {
        if (!empty($item['truncated'])) {
            $batchTruncated = true;
        }
        if (!empty($item['budget_exhausted'])) {
            $batchBudgetExhausted = true;
        }
        if ($batchBudgetExhausted) {
            $batchTruncated = true;
            return;
        }
        $enc = json_encode($item);
        $itemBytes = ($enc !== false ? strlen($enc) : 128) + (count($results) > 0 ? 1 : 0);
        if ($usedBytes + $itemBytes + 384 > $budget) {
            $batchTruncated = true;
            $batchBudgetExhausted = true;
            return;
        }
        $results[] = $item;
        $usedBytes += $itemBytes;
    };

    $normalizeMysqlCharset = function ($raw) {
        $cs = trim((string) $raw);
        if ($cs === '') {
            return 'utf8mb4';
        }
        $low = strtolower($cs);
        if ($low === 'utf-8' || $low === 'utf_8' || $low === 'utf8mb4') {
            return 'utf8mb4';
        }
        if ($low === 'cp1252' || $low === 'windows-1252' || $low === 'iso-8859-1' || $low === 'iso8859_1' || $low === 'iso8859-1') {
            return 'latin1';
        }
        if ($low === 'us-ascii') {
            return 'ascii';
        }
        if ($low === 'iso-8859-2' || $low === 'iso8859_2') {
            return 'latin2';
        }
        if ($low === 'iso-8859-9' || $low === 'iso8859_9') {
            return 'latin5';
        }
        if ($low === 'iso-8859-13' || $low === 'iso8859_13') {
            return 'latin7';
        }
        if ($low === 'iso-8859-7' || $low === 'iso8859_7') {
            return 'greek';
        }
        if ($low === 'iso-8859-8' || $low === 'iso8859_8') {
            return 'hebrew';
        }
        if ($low === 'euc_cn' || $low === 'euc-cn') {
            return 'gb2312';
        }
        if ($low === 'shift_jis') {
            return 'sjis';
        }
        if ($low === 'ms932' || $low === 'windows-31j') {
            return 'cp932';
        }
        if ($low === 'euc_jp' || $low === 'euc-jp') {
            return 'ujis';
        }
        if ($low === 'euc_kr' || $low === 'euc-kr') {
            return 'euckr';
        }
        if ($low === 'koi8_r' || $low === 'koi8-r') {
            return 'koi8r';
        }
        if ($low === 'koi8_u' || $low === 'koi8-u') {
            return 'koi8u';
        }
        if ($low === 'utf-16' || $low === 'utf_16') {
            return 'utf16';
        }
        if ($low === 'utf-16le' || $low === 'utf_16le') {
            return 'utf16le';
        }
        if ($low === 'utf-32' || $low === 'utf_32') {
            return 'utf32';
        }
        return $cs;
    };

    $buildPdoDsn = function () use ($backend, $dsn, $connstr, $host, $port, $database, $props, $propStr, $normalizeMysqlCharset) {
        if ($dsn !== '') {
            if ($backend === 'pdo_mysql' && stripos($dsn, 'mysql:') === 0) {
                $prefix = substr($dsn, 0, 6);
                $body = substr($dsn, 6);
                $segs = explode(';', $body);
                $changed = false;
                for ($i = 0; $i < count($segs); $i++) {
                    $eq = strpos($segs[$i], '=');
                    if ($eq === false) {
                        continue;
                    }
                    $k = substr($segs[$i], 0, $eq);
                    if (strtolower(trim($k)) !== 'charset') {
                        continue;
                    }
                    $v = trim(substr($segs[$i], $eq + 1));
                    $norm = $normalizeMysqlCharset($v);
                    if ($norm !== '' && $norm !== $v) {
                        $segs[$i] = $k . '=' . $norm;
                        $changed = true;
                    }
                }
                if ($changed) {
                    return $prefix . implode(';', $segs);
                }
            }
            return $dsn;
        }
        if ($backend === 'pdo_sqlite') {
            return 'sqlite:' . $database;
        }
        if ($backend === 'pdo_mysql') {
            $p = $port > 0 ? $port : 3306;
            $cs = $normalizeMysqlCharset($propStr($props, array('charset', 'characterEncoding'), 'utf8mb4'));
            $out = 'mysql:host=' . $host . ';port=' . $p;
            if ($database !== '') {
                $out .= ';dbname=' . $database;
            }
            if ($cs !== '') {
                $out .= ';charset=' . $cs;
            }
            return $out;
        }
        if ($backend === 'pdo_pgsql') {
            $p = $port > 0 ? $port : 5432;
            $out = 'pgsql:host=' . $host . ';port=' . $p;
            if ($database !== '') {
                $out .= ';dbname=' . $database;
            }
            $sslMode = $propStr($props, array('ssl_mode', 'sslmode', 'sslMode'), '');
            if ($sslMode !== '') {
                $out .= ';sslmode=' . $sslMode;
            }
            $caPath = $propStr($props, array('ca_cert_path', 'sslrootcert'), '');
            if ($caPath !== '') {
                $out .= ';sslrootcert=' . $caPath;
            }
            return $out;
        }
        if ($backend === 'pdo_sqlsrv') {
            $srv = $port > 0 ? ($host . ',' . $port) : $host;
            $out = 'sqlsrv:Server=' . $srv;
            if ($database !== '') {
                $out .= ';Database=' . $database;
            }
            $encProp = $propStr($props, array('encrypt', 'Encrypt'), '');
            if ($encProp !== '') {
                $out .= ';Encrypt=' . (($encProp === '1' || strtolower($encProp) === 'true') ? '1' : '0');
            }
            $tscProp = $propStr($props, array('trustServerCertificate', 'TrustServerCertificate'), '');
            if ($tscProp !== '') {
                $out .= ';TrustServerCertificate=' . (($tscProp === '1' || strtolower($tscProp) === 'true') ? '1' : '0');
            }
            return $out;
        }
        if ($backend === 'pdo_oci') {
            $p = $port > 0 ? $port : 1521;
            $svc = $database !== '' ? ('/' . $database) : '';
            $oraCs = $propStr($props, array('oracle_charset', 'charset'), 'AL32UTF8');
            if ($oraCs === '' || strtoupper(str_replace('-', '', $oraCs)) === 'UTF8' || strtoupper(str_replace('-', '', $oraCs)) === 'UTF8MB4') {
                $oraCs = 'AL32UTF8';
            }
            return 'oci:dbname=//' . $host . ':' . $p . $svc . ';charset=' . $oraCs;
        }
        if ($backend === 'pdo_odbc') {
            return 'odbc:' . ($connstr !== '' ? $connstr : $database);
        }
        return '';
    };

    $runPdo = function () use (
        $backend, $engine, $family, $subAction, $buildPdoDsn, $user, $pass, $props, $propStr, $connectTimeoutMs, $queryTimeoutMs,
        $readOnly, $after, $q, $params, $stList, $hasStBounds, $checkStmtBound, $atomic, $minAff, $maxAff, $maxRows, $byteBudget, $previewBytes,
        $t0, $capabilities, $sessionInfo, $unwrapVal, $mapStr, $decodeParamBytes, $truncateUtf8, $encodeBinaryCell,
        $mapKindByTypeName, $enforceBudgetOnRows, $checkAffBounds, $packResult, $packError, $classifyError, $database, $appendBatchResult
    ) {
        $pdoDsn = $buildPdoDsn();
        if ($backend === 'pdo_sqlite') {
            $sqliteTarget = trim($database);
            if ($sqliteTarget === '' && stripos($pdoDsn, 'sqlite:') === 0) {
                $sqliteTarget = trim(substr($pdoDsn, 7));
            }
            if ($sqliteTarget === '') {
                return $packError('invalid_argument', 'sqlite database path is required');
            }
            $sqliteLower = strtolower($sqliteTarget);
            if ($sqliteLower === ':memory:' || strpos($sqliteLower, 'file::memory:') === 0) {
                return $packError('capability_unsupported', ':memory: is not supported in stateless PHP mode; specify a persistent file path');
            }
        }
        $opts = array(
            PDO::ATTR_ERRMODE => PDO::ERRMODE_EXCEPTION,
            PDO::ATTR_TIMEOUT => max(1, (int) ceil($connectTimeoutMs / 1000)),
        );
        if (defined('PDO::ATTR_STRINGIFY_FETCHES')) {
            $opts[PDO::ATTR_STRINGIFY_FETCHES] = false;
        }
        if ($backend === 'pdo_mysql') {
            $sslMode = strtoupper($propStr($props, array('ssl_mode', 'sslMode', 'sslmode'), ''));
            $caPath = $propStr($props, array('ca_cert_path', 'sslca'), '');
            $sslVerify = strtolower($propStr($props, array('ssl_verify', 'tls_verify'), ''));
            if ($caPath !== '' && defined('PDO::MYSQL_ATTR_SSL_CA')) {
                $opts[PDO::MYSQL_ATTR_SSL_CA] = $caPath;
            }
            if (defined('PDO::MYSQL_ATTR_SSL_VERIFY_SERVER_CERT')) {
                if ($sslMode === 'VERIFY_CA' || $sslMode === 'VERIFY_IDENTITY' || $sslMode === 'VERIFY_FULL' || $sslVerify === 'true' || $sslVerify === '1') {
                    $opts[PDO::MYSQL_ATTR_SSL_VERIFY_SERVER_CERT] = true;
                } elseif ($sslMode === 'REQUIRED' || $sslMode === 'PREFERRED') {
                    $opts[PDO::MYSQL_ATTR_SSL_VERIFY_SERVER_CERT] = false;
                }
            }
        }
        $pdo = new PDO($pdoDsn, $user, $pass, $opts);
        try {
            $pdo->setAttribute(PDO::ATTR_EMULATE_PREPARES, false);
        } catch (Exception $ignored) {
        }

        $ver = '';
        $prod = $engine !== '' ? $engine : $backend;
        try {
            $ver = (string) $pdo->getAttribute(PDO::ATTR_SERVER_VERSION);
        } catch (Exception $ignored) {
        }
        try {
            $drv = (string) $pdo->getAttribute(PDO::ATTR_DRIVER_NAME);
            if ($drv === 'sqlite') {
                $prod = 'SQLite';
            } elseif ($drv === 'mysql') {
                $prod = stripos($ver, 'mariadb') !== false ? 'MariaDB' : 'MySQL';
            } elseif ($drv === 'pgsql') {
                $prod = 'PostgreSQL';
            } elseif ($drv === 'sqlsrv') {
                $prod = 'SQL Server';
            } elseif ($drv === 'oci') {
                $prod = 'Oracle';
            }
        } catch (Exception $ignored) {
        }
        $server = array(
            'product' => $prod,
            'version' => $ver,
            'driver' => 'PDO/' . $backend,
            'driver_version' => (string) phpversion($backend),
            'backend' => $backend,
        );

        $openWarnings = array();
        if ($backend === 'pdo_sqlite') {
            @$pdo->exec('PRAGMA busy_timeout = ' . (int) $queryTimeoutMs);
            if ($readOnly) {
                try {
                    if ($pdo->exec('PRAGMA query_only = ON') === false) {
                        $sessionInfo['read_only'] = false;
                        $capabilities['read_only_session'] = false;
                        $openWarnings[] = 'PRAGMA query_only = ON failed; read-only not guaranteed';
                    }
                } catch (Exception $roErr) {
                    $sessionInfo['read_only'] = false;
                    $capabilities['read_only_session'] = false;
                    $openWarnings[] = 'PRAGMA query_only = ON failed: ' . $roErr->getMessage();
                }
            }
        } elseif ($family === 'postgresql') {
            try {
                $pdo->exec('SET statement_timeout = ' . (int) $queryTimeoutMs);
            } catch (Exception $ignored) {
            }
            if ($readOnly) {
                try {
                    if ($pdo->exec('SET default_transaction_read_only = on') === false) {
                        $sessionInfo['read_only'] = false;
                        $capabilities['read_only_session'] = false;
                        $openWarnings[] = 'SET default_transaction_read_only = on failed; read-only not guaranteed';
                    }
                } catch (Exception $roErr) {
                    $sessionInfo['read_only'] = false;
                    $capabilities['read_only_session'] = false;
                    $openWarnings[] = 'SET default_transaction_read_only = on failed: ' . $roErr->getMessage();
                }
            }
        } elseif ($family === 'mysql' && $readOnly) {
            try {
                if ($pdo->exec('SET SESSION TRANSACTION READ ONLY') === false) {
                    $sessionInfo['read_only'] = false;
                    $capabilities['read_only_session'] = false;
                    $openWarnings[] = 'SET SESSION TRANSACTION READ ONLY failed; read-only not guaranteed';
                }
            } catch (Exception $roErr) {
                $sessionInfo['read_only'] = false;
                $capabilities['read_only_session'] = false;
                $openWarnings[] = 'SET SESSION TRANSACTION READ ONLY failed: ' . $roErr->getMessage();
            }
        } elseif ($family === 'oracle' && $readOnly) {
            try {
                if ($pdo->exec('SET TRANSACTION READ ONLY') === false) {
                    $sessionInfo['read_only'] = false;
                    $capabilities['read_only_session'] = false;
                    $openWarnings[] = 'SET TRANSACTION READ ONLY failed; read-only not guaranteed';
                }
            } catch (Exception $roErr) {
                $sessionInfo['read_only'] = false;
                $capabilities['read_only_session'] = false;
                $openWarnings[] = 'SET TRANSACTION READ ONLY failed: ' . $roErr->getMessage();
            }
        } elseif ($readOnly) {
            $sessionInfo['read_only'] = false;
            $capabilities['read_only_session'] = false;
            $openWarnings[] = 'read-only session mode unsupported on backend ' . $backend;
        }
        foreach ($after as $asql) {
            $as = trim((string) $unwrapVal($asql));
            if ($as !== '') {
                try {
                    $pdo->exec($as);
                } catch (Exception $ignored) {
                }
            }
        }

        if ($subAction === 'open' || $subAction === 'test' || $subAction === 'ping') {
            $pdo = null;
            $okPayload = array(
                'kind' => 'ok',
                'server' => $server,
                'session' => $sessionInfo,
                'capabilities' => $capabilities,
                'elapsed_ms' => (int) round((microtime(true) - $t0) * 1000),
            );
            if (count($openWarnings) > 0) {
                $okPayload['warnings'] = $openWarnings;
            }
            return $packResult($okPayload);
        }

        $bindPdoParams = function ($stmt, $pList) use ($unwrapVal, $mapStr, $decodeParamBytes) {
            $n = count($pList);
            for ($i = 0; $i < $n; $i++) {
                $item = $pList[$i];
                $kind = strtolower(trim($mapStr($item, 'k', 'text')));
                $rawV = is_array($item) && array_key_exists('v', $item) ? $item['v'] : null;
                $v = $unwrapVal($rawV);
                if ($kind === 'null' || $v === null) {
                    $stmt->bindValue($i + 1, null, PDO::PARAM_NULL);
                } elseif ($kind === 'int') {
                    $s = trim((string) $v);
                    if (is_numeric($s) && abs((float) $s) <= 2147483647) {
                        $stmt->bindValue($i + 1, (int) $s, PDO::PARAM_INT);
                    } else {
                        $stmt->bindValue($i + 1, $s, PDO::PARAM_STR);
                    }
                } elseif ($kind === 'bool') {
                    $bv = ($v === true || $v === 1 || $v === '1' || strtolower((string) $v) === 'true');
                    $stmt->bindValue($i + 1, $bv, PDO::PARAM_BOOL);
                } elseif ($kind === 'binary') {
                    $stmt->bindValue($i + 1, $decodeParamBytes($rawV), PDO::PARAM_LOB);
                } else {
                    $stmt->bindValue($i + 1, (string) $v, PDO::PARAM_STR);
                }
            }
        };

        $readPdoResult = function ($stmt) use (
            $maxRows, $byteBudget, $previewBytes, $mapKindByTypeName, $truncateUtf8, $encodeBinaryCell, $enforceBudgetOnRows
        ) {
            $colCount = $stmt->columnCount();
            if ($colCount <= 0) {
                return array('kind' => 'update', 'affected_rows' => (int) $stmt->rowCount());
            }
            $columns = array();
            $binCols = array();
            for ($i = 0; $i < $colCount; $i++) {
                $meta = false;
                try {
                    $meta = @$stmt->getColumnMeta($i);
                } catch (Exception $ignored) {
                    $meta = false;
                }
                $name = is_array($meta) && isset($meta['name']) ? (string) $meta['name'] : ('col_' . $i);
                $native = is_array($meta) && isset($meta['native_type']) ? (string) $meta['native_type'] : '';
                $declType = is_array($meta) && isset($meta['sqlite:decl_type']) ? (string) $meta['sqlite:decl_type'] : '';
                $typeForKind = $declType !== '' ? $declType : $native;
                $kind = $mapKindByTypeName($typeForKind);
                if (is_array($meta) && isset($meta['flags']) && is_array($meta['flags'])) {
                    if (in_array('blob', $meta['flags'], true) && ($kind === 'unknown' || $kind === 'text')) {
                        $kind = 'binary';
                    }
                }
                $binCols[$i] = ($kind === 'binary');
                $columns[] = array(
                    'name' => $name,
                    'label' => $name,
                    'kind' => $kind,
                    'native_type' => $typeForKind !== '' ? $typeForKind : 'UNKNOWN',
                    'precision' => is_array($meta) && isset($meta['len']) ? (int) $meta['len'] : 0,
                    'scale' => is_array($meta) && isset($meta['precision']) ? (int) $meta['precision'] : 0,
                    'nullable' => true,
                    'schema' => '',
                    'table' => is_array($meta) && isset($meta['table']) ? (string) $meta['table'] : '',
                );
            }
            $rows = array();
            $hasMore = false;
            $truncated = false;
            if ($maxRows === 0) {
                $peek = $stmt->fetch(PDO::FETCH_NUM);
                if ($peek !== false) {
                    $hasMore = true;
                }
            } else {
                while (true) {
                    $rawRow = $stmt->fetch(PDO::FETCH_NUM);
                    if ($rawRow === false) {
                        break;
                    }
                    if (count($rows) >= $maxRows) {
                        $hasMore = true;
                        break;
                    }
                    $outRow = array();
                    for ($i = 0; $i < $colCount; $i++) {
                        $val = array_key_exists($i, $rawRow) ? $rawRow[$i] : null;
                        if ($val === null) {
                            $outRow[] = null;
                        } elseif (is_resource($val)) {
                            $chunk = stream_get_contents($val, $previewBytes + 1);
                            $isMore = strlen($chunk) > $previewBytes;
                            $enc = $encodeBinaryCell($isMore ? substr($chunk, 0, $previewBytes) : $chunk, $previewBytes, $isMore ? $previewBytes + 1 : strlen($chunk));
                            if ($enc['truncated']) {
                                $truncated = true;
                            }
                            $outRow[] = $enc;
                        } elseif ($binCols[$i] || (is_string($val) && (strpos($val, "\x00") !== false || preg_match('//u', $val) !== 1))) {
                            $enc = $encodeBinaryCell($val, $previewBytes);
                            if ($enc['truncated']) {
                                $truncated = true;
                            }
                            if ($columns[$i]['kind'] === 'unknown') {
                                $columns[$i]['kind'] = 'binary';
                            }
                            $outRow[] = $enc;
                        } elseif (is_bool($val)) {
                            $outRow[] = $val ? 'true' : 'false';
                        } else {
                            $dec = $truncateUtf8((string) $val, $previewBytes);
                            if ($dec['truncated']) {
                                $truncated = true;
                            }
                            $outRow[] = $dec['text'];
                        }
                    }
                    $rows[] = $outRow;
                }
            }
            $stmt->closeCursor();
            $res = array(
                'kind' => 'rows',
                'columns' => $columns,
                'rows' => array(),
                'row_count' => 0,
                'has_more' => $hasMore,
                'truncated' => $truncated,
                'budget_exhausted' => false,
            );
            $budgeted = $enforceBudgetOnRows($res, $rows, $byteBudget);
            if (count($rows) > 0 && count($budgeted['rows']) === 0 && $budgeted['budget_exhausted']) {
                return array('_error' => array('code' => 'result_too_large', 'msg' => 'single row exceeds response byte budget (' . $byteBudget . ' bytes)'));
            }
            $res['rows'] = $budgeted['rows'];
            $res['row_count'] = count($budgeted['rows']);
            if ($budgeted['budget_exhausted']) {
                $res['has_more'] = true;
                $res['truncated'] = true;
                $res['budget_exhausted'] = true;
            }
            return $res;
        };

        if ($subAction === 'exec' && count($stList) > 0) {
            $results = array();
            $totalAff = 0;
            $usedBatchBytes = 256;
            $batchTruncated = false;
            $batchBudgetExhausted = false;
            $inTx = $atomic || $hasStBounds;
            if ($inTx) {
                if ($pdo->beginTransaction() === false) {
                    $pdo = null;
                    return $packError('transaction_state_error', 'PDO beginTransaction failed');
                }
            }
            $currentIdx = null;
            try {
                $n = count($stList);
                for ($i = 0; $i < $n; $i++) {
                    $sql = trim((string) $unwrapVal($stList[$i]));
                    if ($sql === '') {
                        continue;
                    }
                    $currentIdx = $i;
                    $stmt = $pdo->prepare($sql);
                    $stmt->execute();
                    $r = $readPdoResult($stmt);
                    if (isset($r['_error'])) {
                        if ($inTx && $pdo->inTransaction()) {
                            try {
                                $pdo->rollBack();
                            } catch (Exception $ignored) {
                            }
                        }
                        $pdo = null;
                        return $packError($r['_error']['code'], $r['_error']['msg'], '', '', $i);
                    }
                    $boundErr = $checkStmtBound($i, $r);
                    if ($boundErr !== '') {
                        if ($inTx && $pdo->inTransaction()) {
                            try {
                                $pdo->rollBack();
                            } catch (Exception $ignored) {
                            }
                        }
                        $pdo = null;
                        return $packError('constraint_violation', $boundErr, '', '', $i);
                    }
                    $r['index'] = $i;
                    if (isset($r['affected_rows'])) {
                        $totalAff += (int) $r['affected_rows'];
                    }
                    $appendBatchResult($results, $usedBatchBytes, $batchTruncated, $batchBudgetExhausted, $r, $byteBudget);
                }
                $currentIdx = null;
                if ($inTx && $pdo->inTransaction()) {
                    if ($pdo->commit() === false) {
                        try {
                            $pdo->rollBack();
                        } catch (Exception $ignored) {
                        }
                        $pdo = null;
                        return $packError('transaction_conflict', 'PDO commit failed');
                    }
                }
            } catch (Exception $e) {
                if ($inTx && $pdo->inTransaction()) {
                    try {
                        $pdo->rollBack();
                    } catch (Exception $ignored) {
                    }
                }
                $pdo = null;
                $ss = '';
                $vc = '';
                if ($e instanceof PDOException && isset($e->errorInfo) && is_array($e->errorInfo)) {
                    $ss = isset($e->errorInfo[0]) ? (string) $e->errorInfo[0] : '';
                    $vc = isset($e->errorInfo[1]) ? (string) $e->errorInfo[1] : '';
                }
                $msg = $e->getMessage();
                return $packError($classifyError($msg, $ss, $vc), $msg, $ss, $vc, $currentIdx);
            }
            $pdo = null;
            $batchPayload = array(
                'kind' => 'batch',
                'server' => $server,
                'session' => $sessionInfo,
                'affected_rows' => $totalAff,
                'results' => $results,
                'elapsed_ms' => (int) round((microtime(true) - $t0) * 1000),
                'capabilities' => $capabilities,
            );
            if ($batchTruncated) {
                $batchPayload['truncated'] = true;
            }
            if ($batchBudgetExhausted) {
                $batchPayload['budget_exhausted'] = true;
            }
            return $packResult($batchPayload);
        }

        if ($q === '') {
            $pdo = null;
            return $packError('invalid_argument', 'q or st is required');
        }

        $checkBounds = ($subAction === 'exec') && ($minAff !== null || $maxAff !== null);
        if ($checkBounds) {
            if ($pdo->beginTransaction() === false) {
                $pdo = null;
                return $packError('transaction_state_error', 'PDO beginTransaction failed');
            }
        }
        try {
            $stmt = $pdo->prepare($q);
            $bindPdoParams($stmt, $params);
            $stmt->execute();
            $res = $readPdoResult($stmt);
            if (isset($res['_error'])) {
                if ($checkBounds && $pdo->inTransaction()) {
                    try {
                        $pdo->rollBack();
                    } catch (Exception $ignored) {
                    }
                }
                $pdo = null;
                return $packError($res['_error']['code'], $res['_error']['msg']);
            }
            if ($checkBounds) {
                $aff = isset($res['affected_rows']) ? (int) $res['affected_rows'] : (isset($res['row_count']) ? (int) $res['row_count'] : 0);
                $boundErr = $checkAffBounds($aff, $minAff, $maxAff);
                if ($boundErr !== '') {
                    if ($pdo->inTransaction()) {
                        $pdo->rollBack();
                    }
                    $pdo = null;
                    return $packError('constraint_violation', $boundErr);
                }
                if ($pdo->inTransaction()) {
                    if ($pdo->commit() === false) {
                        try {
                            $pdo->rollBack();
                        } catch (Exception $ignored) {
                        }
                        $pdo = null;
                        return $packError('transaction_conflict', 'PDO commit failed');
                    }
                }
            }
        } catch (Exception $e) {
            if ($checkBounds && $pdo->inTransaction()) {
                try {
                    $pdo->rollBack();
                } catch (Exception $ignored) {
                }
            }
            $pdo = null;
            throw $e;
        }
        $pdo = null;
        $res['server'] = $server;
        $res['session'] = $sessionInfo;
        $res['capabilities'] = $capabilities;
        $res['elapsed_ms'] = (int) round((microtime(true) - $t0) * 1000);
        return $packResult($res);
    };

    $runSqlite3Native = function () use (
        $database, $readOnly, $queryTimeoutMs, $after, $subAction, $q, $params, $stList, $hasStBounds, $checkStmtBound, $atomic,
        $minAff, $maxAff, $maxRows, $byteBudget, $previewBytes, $t0, $capabilities, $sessionInfo,
        $unwrapVal, $mapStr, $decodeParamBytes, $truncateUtf8, $encodeBinaryCell, $enforceBudgetOnRows,
        $checkAffBounds, $packResult, $packError, $classifyError, $appendBatchResult
    ) {
        $sqliteTarget = trim($database);
        if ($sqliteTarget === '') {
            return $packError('invalid_argument', 'sqlite database path is required');
        }
        $sqliteLower = strtolower($sqliteTarget);
        if ($sqliteLower === ':memory:' || strpos($sqliteLower, 'file::memory:') === 0) {
            return $packError('capability_unsupported', ':memory: is not supported in stateless PHP mode; specify a persistent file path');
        }
        $flags = $readOnly ? SQLITE3_OPEN_READONLY : (SQLITE3_OPEN_READWRITE | SQLITE3_OPEN_CREATE);
        $db = new SQLite3($database, $flags);
        $db->busyTimeout($queryTimeoutMs);
        $verInfo = SQLite3::version();
        $server = array(
            'product' => 'SQLite',
            'version' => isset($verInfo['versionString']) ? (string) $verInfo['versionString'] : '',
            'driver' => 'sqlite3',
            'driver_version' => (string) phpversion('sqlite3'),
            'backend' => 'sqlite3',
        );

        foreach ($after as $asql) {
            $as = trim((string) $unwrapVal($asql));
            if ($as !== '') {
                @$db->exec($as);
            }
        }

        if ($subAction === 'open' || $subAction === 'test' || $subAction === 'ping') {
            $db->close();
            return $packResult(array(
                'kind' => 'ok',
                'server' => $server,
                'session' => $sessionInfo,
                'capabilities' => $capabilities,
                'elapsed_ms' => (int) round((microtime(true) - $t0) * 1000),
            ));
        }

        $execOne = function ($sql, $pList) use (
            $db, $maxRows, $byteBudget, $previewBytes, $unwrapVal, $mapStr, $decodeParamBytes,
            $truncateUtf8, $encodeBinaryCell, $enforceBudgetOnRows, $classifyError
        ) {
            $stmt = @$db->prepare($sql);
            if ($stmt === false) {
                $code = $db->lastErrorCode();
                $msg = $db->lastErrorMsg();
                return array('error' => array('code' => $classifyError($msg, '', (string) $code), 'msg' => $msg, 'vendor' => (string) $code));
            }
            $n = count($pList);
            for ($i = 0; $i < $n; $i++) {
                $item = $pList[$i];
                $kind = strtolower(trim($mapStr($item, 'k', 'text')));
                $rawV = is_array($item) && array_key_exists('v', $item) ? $item['v'] : null;
                $v = $unwrapVal($rawV);
                if ($kind === 'null' || $v === null) {
                    $stmt->bindValue($i + 1, null, SQLITE3_NULL);
                } elseif ($kind === 'int') {
                    $stmt->bindValue($i + 1, (int) $v, SQLITE3_INTEGER);
                } elseif ($kind === 'float') {
                    $stmt->bindValue($i + 1, (float) $v, SQLITE3_FLOAT);
                } elseif ($kind === 'bool') {
                    $bv = ($v === true || $v === 1 || $v === '1' || strtolower((string) $v) === 'true') ? 1 : 0;
                    $stmt->bindValue($i + 1, $bv, SQLITE3_INTEGER);
                } elseif ($kind === 'binary') {
                    $stmt->bindValue($i + 1, $decodeParamBytes($rawV), SQLITE3_BLOB);
                } else {
                    $stmt->bindValue($i + 1, (string) $v, SQLITE3_TEXT);
                }
            }
            $res = @$stmt->execute();
            if ($res === false) {
                $code = $db->lastErrorCode();
                $msg = $db->lastErrorMsg();
                $stmt->close();
                return array('error' => array('code' => $classifyError($msg, '', (string) $code), 'msg' => $msg, 'vendor' => (string) $code));
            }
            $colCount = $res->numColumns();
            if ($colCount <= 0) {
                $aff = (int) $db->changes();
                $res->finalize();
                $stmt->close();
                return array('result' => array('kind' => 'update', 'affected_rows' => $aff));
            }
            $columns = array();
            for ($i = 0; $i < $colCount; $i++) {
                $cname = (string) $res->columnName($i);
                $columns[] = array(
                    'name' => $cname,
                    'label' => $cname,
                    'kind' => 'unknown',
                    'native_type' => 'DYNAMIC',
                    'precision' => 0,
                    'scale' => 0,
                    'nullable' => true,
                    'schema' => 'main',
                    'table' => '',
                );
            }
            $rows = array();
            $hasMore = false;
            $truncated = false;
            while (true) {
                $rawRow = $res->fetchArray(SQLITE3_NUM);
                if ($rawRow === false) {
                    break;
                }
                if ($maxRows === 0 || count($rows) >= $maxRows) {
                    $hasMore = true;
                    break;
                }
                $outRow = array();
                for ($i = 0; $i < $colCount; $i++) {
                    $ctype = $res->columnType($i);
                    $val = $rawRow[$i];
                    if ($ctype === SQLITE3_NULL || $val === null) {
                        $outRow[] = null;
                    } elseif ($ctype === SQLITE3_BLOB) {
                        if ($columns[$i]['kind'] === 'unknown') {
                            $columns[$i]['kind'] = 'binary';
                            $columns[$i]['native_type'] = 'BLOB';
                        }
                        $enc = $encodeBinaryCell($val, $previewBytes);
                        if ($enc['truncated']) {
                            $truncated = true;
                        }
                        $outRow[] = $enc;
                    } elseif ($ctype === SQLITE3_INTEGER) {
                        if ($columns[$i]['kind'] === 'unknown') {
                            $columns[$i]['kind'] = 'int';
                            $columns[$i]['native_type'] = 'INTEGER';
                        }
                        $outRow[] = (string) $val;
                    } elseif ($ctype === SQLITE3_FLOAT) {
                        if ($columns[$i]['kind'] === 'unknown') {
                            $columns[$i]['kind'] = 'float';
                            $columns[$i]['native_type'] = 'REAL';
                        }
                        $outRow[] = (string) $val;
                    } else {
                        $sval = (string) $val;
                        if (strpos($sval, "\x00") !== false || preg_match('//u', $sval) !== 1) {
                            if ($columns[$i]['kind'] === 'unknown') {
                                $columns[$i]['kind'] = 'binary';
                                $columns[$i]['native_type'] = 'BLOB';
                            }
                            $enc = $encodeBinaryCell($sval, $previewBytes);
                            if ($enc['truncated']) {
                                $truncated = true;
                            }
                            $outRow[] = $enc;
                        } else {
                            if ($columns[$i]['kind'] === 'unknown') {
                                $columns[$i]['kind'] = 'text';
                                $columns[$i]['native_type'] = 'TEXT';
                            }
                            $dec = $truncateUtf8($sval, $previewBytes);
                            if ($dec['truncated']) {
                                $truncated = true;
                            }
                            $outRow[] = $dec['text'];
                        }
                    }
                }
                $rows[] = $outRow;
            }
            $res->finalize();
            $stmt->close();
            $out = array(
                'kind' => 'rows',
                'columns' => $columns,
                'rows' => array(),
                'row_count' => 0,
                'has_more' => $hasMore,
                'truncated' => $truncated,
                'budget_exhausted' => false,
            );
            $budgeted = $enforceBudgetOnRows($out, $rows, $byteBudget);
            if (count($rows) > 0 && count($budgeted['rows']) === 0 && $budgeted['budget_exhausted']) {
                return array('error' => array('code' => 'result_too_large', 'msg' => 'single row exceeds response byte budget (' . $byteBudget . ' bytes)', 'vendor' => ''));
            }
            $out['rows'] = $budgeted['rows'];
            $out['row_count'] = count($budgeted['rows']);
            if ($budgeted['budget_exhausted']) {
                $out['has_more'] = true;
                $out['truncated'] = true;
                $out['budget_exhausted'] = true;
            }
            return array('result' => $out);
        };

        if ($subAction === 'exec' && count($stList) > 0) {
            $inTx = $atomic || $hasStBounds;
            if ($inTx) {
                if (!@$db->exec('BEGIN IMMEDIATE')) {
                    $code = $db->lastErrorCode();
                    $msg = $db->lastErrorMsg();
                    $db->close();
                    return $packError($classifyError($msg, '', (string) $code), $msg !== '' ? $msg : 'BEGIN IMMEDIATE failed', '', (string) $code);
                }
            }
            $results = array();
            $totalAff = 0;
            $usedBatchBytes = 256;
            $batchTruncated = false;
            $batchBudgetExhausted = false;
            $n = count($stList);
            for ($i = 0; $i < $n; $i++) {
                $sql = trim((string) $unwrapVal($stList[$i]));
                if ($sql === '') {
                    continue;
                }
                $r = $execOne($sql, array());
                if (isset($r['error'])) {
                    if ($inTx) {
                        @$db->exec('ROLLBACK');
                    }
                    $db->close();
                    return $packError($r['error']['code'], $r['error']['msg'], '', $r['error']['vendor'], $i);
                }
                $item = $r['result'];
                $boundErr = $checkStmtBound($i, $item);
                if ($boundErr !== '') {
                    if ($inTx) {
                        @$db->exec('ROLLBACK');
                    }
                    $db->close();
                    return $packError('constraint_violation', $boundErr, '', '', $i);
                }
                $item['index'] = $i;
                if (isset($item['affected_rows'])) {
                    $totalAff += (int) $item['affected_rows'];
                }
                $appendBatchResult($results, $usedBatchBytes, $batchTruncated, $batchBudgetExhausted, $item, $byteBudget);
            }
            if ($inTx) {
                if (!@$db->exec('COMMIT')) {
                    $code = $db->lastErrorCode();
                    $msg = $db->lastErrorMsg();
                    @$db->exec('ROLLBACK');
                    $db->close();
                    return $packError($classifyError($msg, '', (string) $code), $msg !== '' ? $msg : 'COMMIT failed', '', (string) $code);
                }
            }
            $db->close();
            $batchPayload = array(
                'kind' => 'batch',
                'server' => $server,
                'session' => $sessionInfo,
                'affected_rows' => $totalAff,
                'results' => $results,
                'elapsed_ms' => (int) round((microtime(true) - $t0) * 1000),
                'capabilities' => $capabilities,
            );
            if ($batchTruncated) {
                $batchPayload['truncated'] = true;
            }
            if ($batchBudgetExhausted) {
                $batchPayload['budget_exhausted'] = true;
            }
            return $packResult($batchPayload);
        }

        if ($q === '') {
            $db->close();
            return $packError('invalid_argument', 'q or st is required');
        }
        $checkBounds = ($subAction === 'exec') && ($minAff !== null || $maxAff !== null);
        if ($checkBounds) {
            if (!@$db->exec('BEGIN IMMEDIATE')) {
                $code = $db->lastErrorCode();
                $msg = $db->lastErrorMsg();
                $db->close();
                return $packError($classifyError($msg, '', (string) $code), $msg !== '' ? $msg : 'BEGIN IMMEDIATE failed', '', (string) $code);
            }
        }
        $r = $execOne($q, $params);
        if (isset($r['error'])) {
            if ($checkBounds) {
                @$db->exec('ROLLBACK');
            }
            $db->close();
            return $packError($r['error']['code'], $r['error']['msg'], '', $r['error']['vendor']);
        }
        $res = $r['result'];
        if ($checkBounds) {
            $aff = isset($res['affected_rows']) ? (int) $res['affected_rows'] : 0;
            $boundErr = $checkAffBounds($aff, $minAff, $maxAff);
            if ($boundErr !== '') {
                @$db->exec('ROLLBACK');
                $db->close();
                return $packError('constraint_violation', $boundErr);
            }
            if (!@$db->exec('COMMIT')) {
                $code = $db->lastErrorCode();
                $msg = $db->lastErrorMsg();
                @$db->exec('ROLLBACK');
                $db->close();
                return $packError($classifyError($msg, '', (string) $code), $msg !== '' ? $msg : 'COMMIT failed', '', (string) $code);
            }
        }
        $db->close();
        $res['server'] = $server;
        $res['session'] = $sessionInfo;
        $res['capabilities'] = $capabilities;
        $res['elapsed_ms'] = (int) round((microtime(true) - $t0) * 1000);
        return $packResult($res);
    };

    $runMysqli = function () use (
        $host, $port, $database, $user, $pass, $props, $connectTimeoutMs, $queryTimeoutMs, $readOnly, $after,
        $subAction, $q, $params, $stList, $hasStBounds, $checkStmtBound, $atomic, $minAff, $maxAff, $maxRows, $byteBudget, $previewBytes,
        $t0, $capabilities, $sessionInfo, $propStr, $normalizeMysqlCharset, $unwrapVal, $mapStr, $decodeParamBytes, $truncateUtf8,
        $encodeBinaryCell, $enforceBudgetOnRows, $checkAffBounds, $packResult, $packError, $classifyError, $appendBatchResult
    ) {
        if (function_exists('mysqli_report')) {
            @mysqli_report(MYSQLI_REPORT_OFF);
        }
        $mysqli = @mysqli_init();
        if (!$mysqli) {
            return $packError('connect_failed', 'mysqli_init failed');
        }
        @mysqli_options($mysqli, MYSQLI_OPT_CONNECT_TIMEOUT, max(1, (int) ceil($connectTimeoutMs / 1000)));
        if (defined('MYSQLI_OPT_READ_TIMEOUT')) {
            @mysqli_options($mysqli, MYSQLI_OPT_READ_TIMEOUT, max(1, (int) ceil($queryTimeoutMs / 1000)));
        }
        if (defined('MYSQLI_OPT_LOCAL_INFILE')) {
            @mysqli_options($mysqli, MYSQLI_OPT_LOCAL_INFILE, 0);
        }
        $sslMode = strtoupper(str_replace('-', '_', $propStr($props, array('ssl_mode', 'sslMode', 'sslmode'), '')));
        $caPath = $propStr($props, array('ca_cert_path', 'sslca'), '');
        $sslVerify = strtolower($propStr($props, array('ssl_verify', 'tls_verify'), ''));
        $flags = 0;
        if ($caPath !== '' && function_exists('mysqli_ssl_set')) {
            @mysqli_ssl_set($mysqli, null, null, $caPath, null, null);
        }
        if ($sslMode === 'REQUIRE' || $sslMode === 'REQUIRED' || $sslMode === 'VERIFY_CA' || $sslMode === 'VERIFY_IDENTITY' || $sslMode === 'VERIFY_FULL' || $sslVerify === 'true' || $sslVerify === '1') {
            $flags |= MYSQLI_CLIENT_SSL;
            $needVerify = ($sslMode === 'VERIFY_CA' || $sslMode === 'VERIFY_IDENTITY' || $sslMode === 'VERIFY_FULL' || $sslVerify === 'true' || $sslVerify === '1');
            if (!$needVerify && defined('MYSQLI_CLIENT_SSL_DONT_VERIFY_SERVER_CERT')) {
                $flags |= MYSQLI_CLIENT_SSL_DONT_VERIFY_SERVER_CERT;
            }
        }
        $p = $port > 0 ? $port : 3306;
        if (!@mysqli_real_connect($mysqli, $host, $user, $pass, $database !== '' ? $database : null, $p, null, $flags)) {
            $errno = mysqli_connect_errno();
            $err = mysqli_connect_error();
            @mysqli_close($mysqli);
            return $packError($classifyError($err, '', (string) $errno, 'connect_failed'), $err, '', (string) $errno);
        }
        $cs = $normalizeMysqlCharset($propStr($props, array('charset', 'characterEncoding'), 'utf8mb4'));
        if (!@mysqli_set_charset($mysqli, $cs)) {
            @mysqli_set_charset($mysqli, 'utf8');
        }
        $ver = (string) mysqli_get_server_info($mysqli);
        $server = array(
            'product' => stripos($ver, 'mariadb') !== false ? 'MariaDB' : 'MySQL',
            'version' => $ver,
            'driver' => 'mysqli',
            'driver_version' => (string) phpversion('mysqli'),
            'backend' => 'mysqli',
        );
        $openWarnings = array();
        if ($readOnly) {
            if (@mysqli_query($mysqli, 'SET SESSION TRANSACTION READ ONLY') === false) {
                $sessionInfo['read_only'] = false;
                $capabilities['read_only_session'] = false;
                $openWarnings[] = 'SET SESSION TRANSACTION READ ONLY failed: ' . (string) mysqli_error($mysqli);
            }
        }
        foreach ($after as $asql) {
            $as = trim((string) $unwrapVal($asql));
            if ($as !== '') {
                @mysqli_query($mysqli, $as);
            }
        }

        if ($subAction === 'open' || $subAction === 'test' || $subAction === 'ping') {
            @mysqli_close($mysqli);
            $okPayload = array(
                'kind' => 'ok',
                'server' => $server,
                'session' => $sessionInfo,
                'capabilities' => $capabilities,
                'elapsed_ms' => (int) round((microtime(true) - $t0) * 1000),
            );
            if (count($openWarnings) > 0) {
                $okPayload['warnings'] = $openWarnings;
            }
            return $packResult($okPayload);
        }

        $mapMysqliField = function ($f) {
            $isBin = (isset($f->charsetnr) && (int) $f->charsetnr === 63);
            $t = isset($f->type) ? (int) $f->type : 253;
            $kind = 'text';
            $native = 'VARCHAR';
            if ($t === 0 || $t === 246) {
                $kind = 'decimal'; $native = 'DECIMAL';
            } elseif ($t === 1 || $t === 2 || $t === 3 || $t === 8 || $t === 9 || $t === 13) {
                $kind = 'int'; $native = $t === 8 ? 'BIGINT' : 'INT';
            } elseif ($t === 4 || $t === 5) {
                $kind = 'float'; $native = $t === 5 ? 'DOUBLE' : 'FLOAT';
            } elseif ($t === 7 || $t === 12) {
                $kind = 'timestamp'; $native = $t === 7 ? 'TIMESTAMP' : 'DATETIME';
            } elseif ($t === 10) {
                $kind = 'date'; $native = 'DATE';
            } elseif ($t === 11) {
                $kind = 'time'; $native = 'TIME';
            } elseif ($t === 16) {
                $kind = 'binary'; $native = 'BIT';
            } elseif ($t === 245) {
                $kind = 'json'; $native = 'JSON';
            } elseif ($t >= 249 && $t <= 252) {
                $kind = $isBin ? 'binary' : 'text'; $native = $isBin ? 'BLOB' : 'TEXT';
            } elseif ($t === 253 || $t === 254) {
                $kind = $isBin ? 'binary' : 'text'; $native = $isBin ? 'VARBINARY' : 'VARCHAR';
            } elseif ($t === 255) {
                $kind = 'geometry'; $native = 'GEOMETRY';
            }
            return array(
                'meta' => array(
                    'name' => isset($f->orgname) && $f->orgname !== '' ? (string) $f->orgname : (string) $f->name,
                    'label' => (string) $f->name,
                    'kind' => $kind,
                    'native_type' => $native,
                    'precision' => isset($f->length) ? (int) $f->length : 0,
                    'scale' => isset($f->decimals) ? (int) $f->decimals : 0,
                    'nullable' => !(isset($f->flags) && ($f->flags & MYSQLI_NOT_NULL_FLAG)),
                    'schema' => isset($f->db) ? (string) $f->db : '',
                    'table' => isset($f->orgtable) && $f->orgtable !== '' ? (string) $f->orgtable : (isset($f->table) ? (string) $f->table : ''),
                ),
                'binary' => ($kind === 'binary'),
            );
        };

        $execMysqliOne = function ($sql, $pList) use (
            $mysqli, $maxRows, $byteBudget, $previewBytes, $mapMysqliField, $unwrapVal, $mapStr,
            $decodeParamBytes, $truncateUtf8, $encodeBinaryCell, $enforceBudgetOnRows, $classifyError
        ) {
            if (count($pList) > 0) {
                $stmt = @mysqli_prepare($mysqli, $sql);
                if (!$stmt) {
                    $errno = mysqli_errno($mysqli);
                    $ss = (string) mysqli_sqlstate($mysqli);
                    $err = mysqli_error($mysqli);
                    return array('error' => array('code' => $classifyError($err, $ss, (string) $errno), 'msg' => $err, 'ss' => $ss, 'vendor' => (string) $errno));
                }
                $types = '';
                $vals = array();
                $n = count($pList);
                for ($i = 0; $i < $n; $i++) {
                    $item = $pList[$i];
                    $kind = strtolower(trim($mapStr($item, 'k', 'text')));
                    $rawV = is_array($item) && array_key_exists('v', $item) ? $item['v'] : null;
                    $v = $unwrapVal($rawV);
                    if ($kind === 'null' || $v === null) {
                        $types .= 's';
                        $vals[] = null;
                    } elseif ($kind === 'int') {
                        $s = trim((string) $v);
                        if (is_numeric($s) && abs((float) $s) <= 2147483647) {
                            $types .= 'i';
                            $vals[] = (int) $s;
                        } else {
                            $types .= 's';
                            $vals[] = $s;
                        }
                    } elseif ($kind === 'float') {
                        $types .= 'd';
                        $vals[] = (float) $v;
                    } elseif ($kind === 'bool') {
                        $types .= 'i';
                        $vals[] = ($v === true || $v === 1 || $v === '1' || strtolower((string) $v) === 'true') ? 1 : 0;
                    } elseif ($kind === 'binary') {
                        $types .= 's';
                        $vals[] = $decodeParamBytes($rawV);
                    } else {
                        $types .= 's';
                        $vals[] = (string) $v;
                    }
                }
                $bindArgs = array($types);
                for ($i = 0; $i < $n; $i++) {
                    $bindArgs[] = &$vals[$i];
                }
                call_user_func_array(array($stmt, 'bind_param'), $bindArgs);
                if (!@mysqli_stmt_execute($stmt)) {
                    $errno = mysqli_stmt_errno($stmt);
                    $ss = (string) mysqli_stmt_sqlstate($stmt);
                    $err = mysqli_stmt_error($stmt);
                    @mysqli_stmt_close($stmt);
                    return array('error' => array('code' => $classifyError($err, $ss, (string) $errno), 'msg' => $err, 'ss' => $ss, 'vendor' => (string) $errno));
                }
                $meta = @mysqli_stmt_result_metadata($stmt);
                if (!$meta) {
                    $aff = (int) mysqli_stmt_affected_rows($stmt);
                    @mysqli_stmt_close($stmt);
                    return array('result' => array('kind' => 'update', 'affected_rows' => $aff));
                }
                $fields = mysqli_fetch_fields($meta);
                mysqli_free_result($meta);
                $columns = array();
                $binCols = array();
                $rowBuf = array();
                $bindOut = array();
                $colCount = count($fields);
                for ($i = 0; $i < $colCount; $i++) {
                    $fm = $mapMysqliField($fields[$i]);
                    $columns[] = $fm['meta'];
                    $binCols[$i] = $fm['binary'];
                    $rowBuf[$i] = null;
                    $bindOut[] = &$rowBuf[$i];
                }
                call_user_func_array(array($stmt, 'bind_result'), $bindOut);
                $rows = array();
                $hasMore = false;
                $truncated = false;
                while (mysqli_stmt_fetch($stmt)) {
                    if ($maxRows === 0 || count($rows) >= $maxRows) {
                        $hasMore = true;
                        break;
                    }
                    $outRow = array();
                    for ($i = 0; $i < $colCount; $i++) {
                        $val = $rowBuf[$i];
                        if ($val === null) {
                            $outRow[] = null;
                        } elseif ($binCols[$i]) {
                            $enc = $encodeBinaryCell($val, $previewBytes);
                            if ($enc['truncated']) {
                                $truncated = true;
                            }
                            $outRow[] = $enc;
                        } else {
                            $dec = $truncateUtf8((string) $val, $previewBytes);
                            if ($dec['truncated']) {
                                $truncated = true;
                            }
                            $outRow[] = $dec['text'];
                        }
                    }
                    $rows[] = $outRow;
                }
                @mysqli_stmt_close($stmt);
                $out = array(
                    'kind' => 'rows', 'columns' => $columns, 'rows' => array(), 'row_count' => 0,
                    'has_more' => $hasMore, 'truncated' => $truncated, 'budget_exhausted' => false,
                );
                $budgeted = $enforceBudgetOnRows($out, $rows, $byteBudget);
                if (count($rows) > 0 && count($budgeted['rows']) === 0 && $budgeted['budget_exhausted']) {
                    return array('error' => array('code' => 'result_too_large', 'msg' => 'single row exceeds response byte budget (' . $byteBudget . ' bytes)', 'ss' => '', 'vendor' => ''));
                }
                $out['rows'] = $budgeted['rows'];
                $out['row_count'] = count($budgeted['rows']);
                if ($budgeted['budget_exhausted']) {
                    $out['has_more'] = true; $out['truncated'] = true; $out['budget_exhausted'] = true;
                }
                return array('result' => $out);
            }

            if (!@mysqli_real_query($mysqli, $sql)) {
                $errno = mysqli_errno($mysqli);
                $ss = (string) mysqli_sqlstate($mysqli);
                $err = mysqli_error($mysqli);
                return array('error' => array('code' => $classifyError($err, $ss, (string) $errno), 'msg' => $err, 'ss' => $ss, 'vendor' => (string) $errno));
            }
            $res = @mysqli_use_result($mysqli);
            if ($res === false) {
                if (mysqli_errno($mysqli) !== 0) {
                    $errno = mysqli_errno($mysqli);
                    $ss = (string) mysqli_sqlstate($mysqli);
                    $err = mysqli_error($mysqli);
                    return array('error' => array('code' => $classifyError($err, $ss, (string) $errno), 'msg' => $err, 'ss' => $ss, 'vendor' => (string) $errno));
                }
                return array('result' => array('kind' => 'update', 'affected_rows' => (int) mysqli_affected_rows($mysqli)));
            }
            $fields = mysqli_fetch_fields($res);
            $columns = array();
            $binCols = array();
            $colCount = count($fields);
            for ($i = 0; $i < $colCount; $i++) {
                $fm = $mapMysqliField($fields[$i]);
                $columns[] = $fm['meta'];
                $binCols[$i] = $fm['binary'];
            }
            $rows = array();
            $hasMore = false;
            $truncated = false;
            while (true) {
                $rawRow = mysqli_fetch_row($res);
                if ($rawRow === null) {
                    break;
                }
                if ($maxRows === 0 || count($rows) >= $maxRows) {
                    $hasMore = true;
                    break;
                }
                $outRow = array();
                for ($i = 0; $i < $colCount; $i++) {
                    $val = $rawRow[$i];
                    if ($val === null) {
                        $outRow[] = null;
                    } elseif ($binCols[$i]) {
                        $enc = $encodeBinaryCell($val, $previewBytes);
                        if ($enc['truncated']) {
                            $truncated = true;
                        }
                        $outRow[] = $enc;
                    } else {
                        $dec = $truncateUtf8((string) $val, $previewBytes);
                        if ($dec['truncated']) {
                            $truncated = true;
                        }
                        $outRow[] = $dec['text'];
                    }
                }
                $rows[] = $outRow;
            }
            mysqli_free_result($res);
            while (mysqli_more_results($mysqli) && mysqli_next_result($mysqli)) {
                $extra = mysqli_use_result($mysqli);
                if ($extra instanceof mysqli_result) {
                    mysqli_free_result($extra);
                }
            }
            $out = array(
                'kind' => 'rows', 'columns' => $columns, 'rows' => array(), 'row_count' => 0,
                'has_more' => $hasMore, 'truncated' => $truncated, 'budget_exhausted' => false,
            );
            $budgeted = $enforceBudgetOnRows($out, $rows, $byteBudget);
            if (count($rows) > 0 && count($budgeted['rows']) === 0 && $budgeted['budget_exhausted']) {
                return array('error' => array('code' => 'result_too_large', 'msg' => 'single row exceeds response byte budget (' . $byteBudget . ' bytes)', 'ss' => '', 'vendor' => ''));
            }
            $out['rows'] = $budgeted['rows'];
            $out['row_count'] = count($budgeted['rows']);
            if ($budgeted['budget_exhausted']) {
                $out['has_more'] = true; $out['truncated'] = true; $out['budget_exhausted'] = true;
            }
            return array('result' => $out);
        };

        if ($subAction === 'exec' && count($stList) > 0) {
            $inTx = $atomic || $hasStBounds;
            if ($inTx) {
                if (!@mysqli_query($mysqli, 'START TRANSACTION')) {
                    $errno = mysqli_errno($mysqli);
                    $ss = (string) mysqli_sqlstate($mysqli);
                    $err = mysqli_error($mysqli);
                    @mysqli_close($mysqli);
                    return $packError($classifyError($err, $ss, (string) $errno), $err !== '' ? $err : 'START TRANSACTION failed', $ss, (string) $errno);
                }
            }
            $results = array();
            $totalAff = 0;
            $usedBatchBytes = 256;
            $batchTruncated = false;
            $batchBudgetExhausted = false;
            $n = count($stList);
            for ($i = 0; $i < $n; $i++) {
                $sql = trim((string) $unwrapVal($stList[$i]));
                if ($sql === '') {
                    continue;
                }
                $r = $execMysqliOne($sql, array());
                if (isset($r['error'])) {
                    if ($inTx) {
                        @mysqli_query($mysqli, 'ROLLBACK');
                    }
                    @mysqli_close($mysqli);
                    return $packError($r['error']['code'], $r['error']['msg'], $r['error']['ss'], $r['error']['vendor'], $i);
                }
                $item = $r['result'];
                $boundErr = $checkStmtBound($i, $item);
                if ($boundErr !== '') {
                    if ($inTx) {
                        @mysqli_query($mysqli, 'ROLLBACK');
                    }
                    @mysqli_close($mysqli);
                    return $packError('constraint_violation', $boundErr, '', '', $i);
                }
                $item['index'] = $i;
                if (isset($item['affected_rows'])) {
                    $totalAff += (int) $item['affected_rows'];
                }
                $appendBatchResult($results, $usedBatchBytes, $batchTruncated, $batchBudgetExhausted, $item, $byteBudget);
            }
            if ($inTx) {
                if (!@mysqli_query($mysqli, 'COMMIT')) {
                    $errno = mysqli_errno($mysqli);
                    $ss = (string) mysqli_sqlstate($mysqli);
                    $err = mysqli_error($mysqli);
                    @mysqli_query($mysqli, 'ROLLBACK');
                    @mysqli_close($mysqli);
                    return $packError($classifyError($err, $ss, (string) $errno), $err !== '' ? $err : 'COMMIT failed', $ss, (string) $errno);
                }
            }
            @mysqli_close($mysqli);
            $batchPayload = array(
                'kind' => 'batch', 'server' => $server, 'session' => $sessionInfo,
                'affected_rows' => $totalAff, 'results' => $results,
                'elapsed_ms' => (int) round((microtime(true) - $t0) * 1000),
                'capabilities' => $capabilities,
            );
            if ($batchTruncated) {
                $batchPayload['truncated'] = true;
            }
            if ($batchBudgetExhausted) {
                $batchPayload['budget_exhausted'] = true;
            }
            return $packResult($batchPayload);
        }

        if ($q === '') {
            @mysqli_close($mysqli);
            return $packError('invalid_argument', 'q or st is required');
        }
        $checkBounds = ($subAction === 'exec') && ($minAff !== null || $maxAff !== null);
        if ($checkBounds) {
            if (!@mysqli_query($mysqli, 'START TRANSACTION')) {
                $errno = mysqli_errno($mysqli);
                $ss = (string) mysqli_sqlstate($mysqli);
                $err = mysqli_error($mysqli);
                @mysqli_close($mysqli);
                return $packError($classifyError($err, $ss, (string) $errno), $err !== '' ? $err : 'START TRANSACTION failed', $ss, (string) $errno);
            }
        }
        $r = $execMysqliOne($q, $params);
        if (isset($r['error'])) {
            if ($checkBounds) {
                @mysqli_query($mysqli, 'ROLLBACK');
            }
            @mysqli_close($mysqli);
            return $packError($r['error']['code'], $r['error']['msg'], $r['error']['ss'], $r['error']['vendor']);
        }
        $res = $r['result'];
        if ($checkBounds) {
            $aff = isset($res['affected_rows']) ? (int) $res['affected_rows'] : 0;
            $boundErr = $checkAffBounds($aff, $minAff, $maxAff);
            if ($boundErr !== '') {
                @mysqli_query($mysqli, 'ROLLBACK');
                @mysqli_close($mysqli);
                return $packError('constraint_violation', $boundErr);
            }
            if (!@mysqli_query($mysqli, 'COMMIT')) {
                $errno = mysqli_errno($mysqli);
                $ss = (string) mysqli_sqlstate($mysqli);
                $err = mysqli_error($mysqli);
                @mysqli_query($mysqli, 'ROLLBACK');
                @mysqli_close($mysqli);
                return $packError($classifyError($err, $ss, (string) $errno), $err !== '' ? $err : 'COMMIT failed', $ss, (string) $errno);
            }
        }
        @mysqli_close($mysqli);
        $res['server'] = $server;
        $res['session'] = $sessionInfo;
        $res['capabilities'] = $capabilities;
        $res['elapsed_ms'] = (int) round((microtime(true) - $t0) * 1000);
        return $packResult($res);
    };

    $runPgsqlNative = function () use (
        $host, $port, $database, $schema, $user, $pass, $props, $connectTimeoutMs, $queryTimeoutMs, $readOnly, $after,
        $subAction, $q, $params, $stList, $hasStBounds, $checkStmtBound, $atomic, $minAff, $maxAff, $maxRows, $byteBudget, $previewBytes,
        $t0, $capabilities, $sessionInfo, $propStr, $unwrapVal, $mapStr, $decodeParamBytes, $truncateUtf8,
        $encodeBinaryCell, $mapKindByTypeName, $enforceBudgetOnRows, $checkAffBounds, $packResult, $packError, $classifyError, $appendBatchResult
    ) {
        $pgEsc = function ($v) {
            return "'" . str_replace(array('\\', "'"), array('\\\\', "\\'"), (string) $v) . "'";
        };
        $p = $port > 0 ? $port : 5432;
        $parts = array(
            'host=' . $pgEsc($host),
            'port=' . (int) $p,
            'connect_timeout=' . max(1, (int) ceil($connectTimeoutMs / 1000)),
        );
        if ($database !== '') {
            $parts[] = 'dbname=' . $pgEsc($database);
        }
        if ($user !== '') {
            $parts[] = 'user=' . $pgEsc($user);
        }
        if ($pass !== '') {
            $parts[] = 'password=' . $pgEsc($pass);
        }
        $sslMode = $propStr($props, array('ssl_mode', 'sslmode', 'sslMode'), '');
        if ($sslMode !== '') {
            $parts[] = 'sslmode=' . $pgEsc($sslMode);
        }
        $caPath = $propStr($props, array('ca_cert_path', 'sslrootcert'), '');
        if ($caPath !== '') {
            $parts[] = 'sslrootcert=' . $pgEsc($caPath);
        }
        $conn = @pg_connect(implode(' ', $parts), PGSQL_CONNECT_FORCE_NEW);
        if (!$conn) {
            return $packError('connect_failed', 'pg_connect failed');
        }
        $pgCharset = $propStr($props, array('charset', 'client_encoding'), 'UTF8');
        if ($pgCharset === '' || strtoupper(str_replace(array('-', '_'), '', $pgCharset)) === 'UTF8' || strtoupper(str_replace(array('-', '_'), '', $pgCharset)) === 'UTF8MB4') {
            $pgCharset = 'UTF8';
        }
        @pg_set_client_encoding($conn, $pgCharset);
        @pg_query($conn, 'SET statement_timeout = ' . (int) $queryTimeoutMs);
        if ($schema !== '') {
            @pg_query($conn, 'SET search_path TO "' . str_replace('"', '""', $schema) . '"');
        }
        $openWarnings = array();
        if ($readOnly) {
            if (@pg_query($conn, 'SET default_transaction_read_only = on') === false) {
                $sessionInfo['read_only'] = false;
                $capabilities['read_only_session'] = false;
                $openWarnings[] = 'SET default_transaction_read_only = on failed: ' . (string) pg_last_error($conn);
            }
        }
        foreach ($after as $asql) {
            $as = trim((string) $unwrapVal($asql));
            if ($as !== '') {
                @pg_query($conn, $as);
            }
        }
        $vinfo = @pg_version($conn);
        $ver = is_array($vinfo) && isset($vinfo['server']) ? (string) $vinfo['server'] : '';
        $server = array(
            'product' => 'PostgreSQL',
            'version' => $ver,
            'driver' => 'pgsql',
            'driver_version' => (string) phpversion('pgsql'),
            'backend' => 'pgsql',
        );
        if ($subAction === 'open' || $subAction === 'test' || $subAction === 'ping') {
            @pg_close($conn);
            $okPayload = array(
                'kind' => 'ok', 'server' => $server, 'session' => $sessionInfo,
                'capabilities' => $capabilities, 'elapsed_ms' => (int) round((microtime(true) - $t0) * 1000),
            );
            if (count($openWarnings) > 0) {
                $okPayload['warnings'] = $openWarnings;
            }
            return $packResult($okPayload);
        }

        $execPgOne = function ($sql, $pList) use (
            $conn, $maxRows, $byteBudget, $previewBytes, $unwrapVal, $mapStr, $decodeParamBytes,
            $truncateUtf8, $encodeBinaryCell, $mapKindByTypeName, $enforceBudgetOnRows, $classifyError
        ) {
            if (count($pList) > 0) {
                $bound = array();
                $n = count($pList);
                for ($i = 0; $i < $n; $i++) {
                    $item = $pList[$i];
                    $kind = strtolower(trim($mapStr($item, 'k', 'text')));
                    $rawV = is_array($item) && array_key_exists('v', $item) ? $item['v'] : null;
                    $v = $unwrapVal($rawV);
                    if ($kind === 'null' || $v === null) {
                        $bound[] = null;
                    } elseif ($kind === 'binary') {
                        $bound[] = pg_escape_bytea($conn, $decodeParamBytes($rawV));
                    } elseif ($kind === 'bool') {
                        $bound[] = ($v === true || $v === 1 || $v === '1' || strtolower((string) $v) === 'true') ? 'true' : 'false';
                    } else {
                        $bound[] = (string) $v;
                    }
                }
                $res = @pg_query_params($conn, $sql, $bound);
            } else {
                $res = @pg_query($conn, $sql);
            }
            if ($res === false) {
                $msg = (string) pg_last_error($conn);
                return array('error' => array('code' => $classifyError($msg), 'msg' => $msg, 'ss' => ''));
            }
            $numFields = pg_num_fields($res);
            if ($numFields <= 0) {
                $aff = (int) pg_affected_rows($res);
                pg_free_result($res);
                return array('result' => array('kind' => 'update', 'affected_rows' => $aff));
            }
            $columns = array();
            $binCols = array();
            for ($i = 0; $i < $numFields; $i++) {
                $cname = (string) pg_field_name($res, $i);
                $ftype = (string) pg_field_type($res, $i);
                $kind = $mapKindByTypeName($ftype);
                $binCols[$i] = ($kind === 'binary');
                $columns[] = array(
                    'name' => $cname, 'label' => $cname, 'kind' => $kind, 'native_type' => $ftype,
                    'precision' => 0, 'scale' => 0, 'nullable' => true, 'schema' => '', 'table' => '',
                );
            }
            $rows = array();
            $hasMore = false;
            $truncated = false;
            $totalRows = pg_num_rows($res);
            for ($r = 0; $r < $totalRows; $r++) {
                if ($maxRows === 0 || count($rows) >= $maxRows) {
                    $hasMore = true;
                    break;
                }
                $rawRow = pg_fetch_row($res, $r);
                $outRow = array();
                for ($i = 0; $i < $numFields; $i++) {
                    if (pg_field_is_null($res, $r, $i) === 1 || $rawRow[$i] === null) {
                        $outRow[] = null;
                    } elseif ($binCols[$i]) {
                        $bytes = pg_unescape_bytea($rawRow[$i]);
                        $enc = $encodeBinaryCell($bytes, $previewBytes);
                        if ($enc['truncated']) {
                            $truncated = true;
                        }
                        $outRow[] = $enc;
                    } else {
                        $dec = $truncateUtf8((string) $rawRow[$i], $previewBytes);
                        if ($dec['truncated']) {
                            $truncated = true;
                        }
                        $outRow[] = $dec['text'];
                    }
                }
                $rows[] = $outRow;
            }
            pg_free_result($res);
            $out = array(
                'kind' => 'rows', 'columns' => $columns, 'rows' => array(), 'row_count' => 0,
                'has_more' => $hasMore, 'truncated' => $truncated, 'budget_exhausted' => false,
            );
            $budgeted = $enforceBudgetOnRows($out, $rows, $byteBudget);
            if (count($rows) > 0 && count($budgeted['rows']) === 0 && $budgeted['budget_exhausted']) {
                return array('error' => array('code' => 'result_too_large', 'msg' => 'single row exceeds response byte budget (' . $byteBudget . ' bytes)', 'ss' => ''));
            }
            $out['rows'] = $budgeted['rows'];
            $out['row_count'] = count($budgeted['rows']);
            if ($budgeted['budget_exhausted']) {
                $out['has_more'] = true; $out['truncated'] = true; $out['budget_exhausted'] = true;
            }
            return array('result' => $out);
        };

        if ($subAction === 'exec' && count($stList) > 0) {
            $inTx = $atomic || $hasStBounds;
            if ($inTx) {
                if (@pg_query($conn, 'BEGIN') === false) {
                    $msg = (string) pg_last_error($conn);
                    @pg_close($conn);
                    return $packError($classifyError($msg), $msg !== '' ? $msg : 'BEGIN failed');
                }
            }
            $results = array();
            $totalAff = 0;
            $usedBatchBytes = 256;
            $batchTruncated = false;
            $batchBudgetExhausted = false;
            $n = count($stList);
            for ($i = 0; $i < $n; $i++) {
                $sql = trim((string) $unwrapVal($stList[$i]));
                if ($sql === '') {
                    continue;
                }
                $r = $execPgOne($sql, array());
                if (isset($r['error'])) {
                    if ($inTx) {
                        @pg_query($conn, 'ROLLBACK');
                    }
                    @pg_close($conn);
                    return $packError($r['error']['code'], $r['error']['msg'], $r['error']['ss'], '', $i);
                }
                $item = $r['result'];
                $boundErr = $checkStmtBound($i, $item);
                if ($boundErr !== '') {
                    if ($inTx) {
                        @pg_query($conn, 'ROLLBACK');
                    }
                    @pg_close($conn);
                    return $packError('constraint_violation', $boundErr, '', '', $i);
                }
                $item['index'] = $i;
                if (isset($item['affected_rows'])) {
                    $totalAff += (int) $item['affected_rows'];
                }
                $appendBatchResult($results, $usedBatchBytes, $batchTruncated, $batchBudgetExhausted, $item, $byteBudget);
            }
            if ($inTx) {
                if (@pg_query($conn, 'COMMIT') === false) {
                    $msg = (string) pg_last_error($conn);
                    @pg_query($conn, 'ROLLBACK');
                    @pg_close($conn);
                    return $packError($classifyError($msg), $msg !== '' ? $msg : 'COMMIT failed');
                }
            }
            @pg_close($conn);
            $batchPayload = array(
                'kind' => 'batch', 'server' => $server, 'session' => $sessionInfo,
                'affected_rows' => $totalAff, 'results' => $results,
                'elapsed_ms' => (int) round((microtime(true) - $t0) * 1000),
                'capabilities' => $capabilities,
            );
            if ($batchTruncated) {
                $batchPayload['truncated'] = true;
            }
            if ($batchBudgetExhausted) {
                $batchPayload['budget_exhausted'] = true;
            }
            return $packResult($batchPayload);
        }

        if ($q === '') {
            @pg_close($conn);
            return $packError('invalid_argument', 'q or st is required');
        }
        $checkBounds = ($subAction === 'exec') && ($minAff !== null || $maxAff !== null);
        if ($checkBounds) {
            if (@pg_query($conn, 'BEGIN') === false) {
                $msg = (string) pg_last_error($conn);
                @pg_close($conn);
                return $packError($classifyError($msg), $msg !== '' ? $msg : 'BEGIN failed');
            }
        }
        $r = $execPgOne($q, $params);
        if (isset($r['error'])) {
            if ($checkBounds) {
                @pg_query($conn, 'ROLLBACK');
            }
            @pg_close($conn);
            return $packError($r['error']['code'], $r['error']['msg'], $r['error']['ss']);
        }
        $res = $r['result'];
        if ($checkBounds) {
            $aff = isset($res['affected_rows']) ? (int) $res['affected_rows'] : 0;
            $boundErr = $checkAffBounds($aff, $minAff, $maxAff);
            if ($boundErr !== '') {
                @pg_query($conn, 'ROLLBACK');
                @pg_close($conn);
                return $packError('constraint_violation', $boundErr);
            }
            if (@pg_query($conn, 'COMMIT') === false) {
                $msg = (string) pg_last_error($conn);
                @pg_query($conn, 'ROLLBACK');
                @pg_close($conn);
                return $packError($classifyError($msg), $msg !== '' ? $msg : 'COMMIT failed');
            }
        }
        @pg_close($conn);
        $res['server'] = $server;
        $res['session'] = $sessionInfo;
        $res['capabilities'] = $capabilities;
        $res['elapsed_ms'] = (int) round((microtime(true) - $t0) * 1000);
        return $packResult($res);
    };

    $runOci8 = function () use (
        $host, $port, $database, $user, $pass, $props, $dsn, $queryTimeoutMs, $readOnly, $after,
        $subAction, $q, $params, $stList, $hasStBounds, $checkStmtBound, $atomic, $minAff, $maxAff, $maxRows, $byteBudget, $previewBytes,
        $t0, $capabilities, $sessionInfo, $propStr, $unwrapVal, $mapStr, $decodeParamBytes, $truncateUtf8,
        $encodeBinaryCell, $mapKindByTypeName, $enforceBudgetOnRows, $checkAffBounds, $packResult, $packError, $classifyError, $appendBatchResult
    ) {
        $p = $port > 0 ? $port : 1521;
        $connStr = $dsn !== '' ? $dsn : ('//' . $host . ':' . $p . ($database !== '' ? ('/' . $database) : ''));
        if (stripos($connStr, 'oci:dbname=') === 0) {
            $rest = substr($connStr, 11);
            $semi = strpos($rest, ';');
            $connStr = $semi !== false ? substr($rest, 0, $semi) : $rest;
        }
        $logon = strtolower($propStr($props, array('internal_logon'), ''));
        $sessMode = OCI_DEFAULT;
        if ($logon === 'sysdba' && defined('OCI_SYSDBA')) {
            $sessMode = OCI_SYSDBA;
        } elseif ($logon === 'sysoper' && defined('OCI_SYSOPER')) {
            $sessMode = OCI_SYSOPER;
        }
        $oraCs = $propStr($props, array('oracle_charset', 'charset'), 'AL32UTF8');
        if ($oraCs === '' || strtoupper(str_replace('-', '', $oraCs)) === 'UTF8' || strtoupper(str_replace('-', '', $oraCs)) === 'UTF8MB4') {
            $oraCs = 'AL32UTF8';
        }
        $conn = @oci_new_connect($user, $pass, $connStr, $oraCs, $sessMode);
        if (!$conn) {
            $e = oci_error();
            $msg = is_array($e) && isset($e['message']) ? $e['message'] : 'oci_connect failed';
            $vc = is_array($e) && isset($e['code']) ? (string) $e['code'] : '';
            return $packError($classifyError($msg, '', $vc, 'connect_failed'), $msg, '', $vc);
        }
        if (function_exists('oci_set_call_timeout')) {
            @oci_set_call_timeout($conn, $queryTimeoutMs);
        }
        $openWarnings = array();
        if ($readOnly) {
            $roSt = @oci_parse($conn, 'SET TRANSACTION READ ONLY');
            if (!$roSt || !@oci_execute($roSt, OCI_NO_AUTO_COMMIT)) {
                $sessionInfo['read_only'] = false;
                $capabilities['read_only_session'] = false;
                $openWarnings[] = 'SET TRANSACTION READ ONLY failed on oci8; read-only not guaranteed';
            }
            if ($roSt) {
                @oci_free_statement($roSt);
            }
        }
        $server = array(
            'product' => 'Oracle',
            'version' => (string) @oci_server_version($conn),
            'driver' => 'oci8',
            'driver_version' => (string) phpversion('oci8'),
            'backend' => 'oci8',
        );
        foreach ($after as $asql) {
            $as = trim((string) $unwrapVal($asql));
            if ($as !== '') {
                $st = @oci_parse($conn, $as);
                if ($st) {
                    @oci_execute($st, OCI_COMMIT_ON_SUCCESS);
                    @oci_free_statement($st);
                }
            }
        }
        if ($subAction === 'open' || $subAction === 'test' || $subAction === 'ping') {
            @oci_close($conn);
            $okPayload = array(
                'kind' => 'ok', 'server' => $server, 'session' => $sessionInfo,
                'capabilities' => $capabilities, 'elapsed_ms' => (int) round((microtime(true) - $t0) * 1000),
            );
            if (count($openWarnings) > 0) {
                $okPayload['warnings'] = $openWarnings;
            }
            return $packResult($okPayload);
        }

        $execOciOne = function ($sql, $pList, $inTx) use (
            $conn, $maxRows, $byteBudget, $previewBytes, $unwrapVal, $mapStr, $decodeParamBytes,
            $truncateUtf8, $encodeBinaryCell, $mapKindByTypeName, $enforceBudgetOnRows, $classifyError
        ) {
            $stmt = @oci_parse($conn, $sql);
            if (!$stmt) {
                $e = oci_error($conn);
                return array('error' => array('code' => $classifyError($e['message'], '', (string) $e['code']), 'msg' => $e['message'], 'vendor' => (string) $e['code']));
            }
            $boundVals = array();
            $n = count($pList);
            for ($i = 0; $i < $n; $i++) {
                $item = $pList[$i];
                $kind = strtolower(trim($mapStr($item, 'k', 'text')));
                $rawV = is_array($item) && array_key_exists('v', $item) ? $item['v'] : null;
                $v = $unwrapVal($rawV);
                $boundVals[$i] = ($kind === 'null' || $v === null) ? null : ($kind === 'binary' ? $decodeParamBytes($rawV) : (string) $v);
                @oci_bind_by_name($stmt, ':p' . ($i + 1), $boundVals[$i], -1);
            }
            $mode = $inTx ? OCI_NO_AUTO_COMMIT : OCI_COMMIT_ON_SUCCESS;
            if (!@oci_execute($stmt, $mode)) {
                $e = oci_error($stmt);
                @oci_free_statement($stmt);
                return array('error' => array('code' => $classifyError($e['message'], '', (string) $e['code']), 'msg' => $e['message'], 'vendor' => (string) $e['code']));
            }
            $colCount = oci_num_fields($stmt);
            if ($colCount <= 0) {
                $aff = (int) oci_num_rows($stmt);
                @oci_free_statement($stmt);
                return array('result' => array('kind' => 'update', 'affected_rows' => $aff));
            }
            $columns = array();
            $binCols = array();
            for ($i = 1; $i <= $colCount; $i++) {
                $cname = (string) oci_field_name($stmt, $i);
                $ctype = (string) oci_field_type($stmt, $i);
                $kind = $mapKindByTypeName($ctype);
                $binCols[$i - 1] = ($kind === 'binary');
                $columns[] = array(
                    'name' => $cname, 'label' => $cname, 'kind' => $kind, 'native_type' => $ctype,
                    'precision' => (int) oci_field_precision($stmt, $i), 'scale' => (int) oci_field_scale($stmt, $i),
                    'nullable' => (bool) oci_field_is_null($stmt, $i), 'schema' => '', 'table' => '',
                );
            }
            $rows = array();
            $hasMore = false;
            $truncated = false;
            while (true) {
                $rawRow = @oci_fetch_array($stmt, OCI_NUM + OCI_RETURN_NULLS);
                if ($rawRow === false) {
                    break;
                }
                if ($maxRows === 0 || count($rows) >= $maxRows) {
                    $hasMore = true;
                    break;
                }
                $outRow = array();
                for ($i = 0; $i < $colCount; $i++) {
                    $val = array_key_exists($i, $rawRow) ? $rawRow[$i] : null;
                    if ($val === null) {
                        $outRow[] = null;
                    } elseif (is_object($val) && method_exists($val, 'read')) {
                        $sz = method_exists($val, 'size') ? (int) $val->size() : -1;
                        $chunk = (string) $val->read($previewBytes);
                        if ($binCols[$i]) {
                            $enc = $encodeBinaryCell($chunk, $previewBytes, $sz);
                            if ($enc['truncated']) {
                                $truncated = true;
                            }
                            $outRow[] = $enc;
                        } else {
                            $dec = $truncateUtf8($chunk, $previewBytes);
                            if ($dec['truncated'] || ($sz > strlen($chunk))) {
                                $truncated = true;
                            }
                            $outRow[] = $dec['text'];
                        }
                    } elseif ($binCols[$i]) {
                        $enc = $encodeBinaryCell((string) $val, $previewBytes);
                        if ($enc['truncated']) {
                            $truncated = true;
                        }
                        $outRow[] = $enc;
                    } else {
                        $dec = $truncateUtf8((string) $val, $previewBytes);
                        if ($dec['truncated']) {
                            $truncated = true;
                        }
                        $outRow[] = $dec['text'];
                    }
                }
                $rows[] = $outRow;
            }
            @oci_free_statement($stmt);
            $out = array(
                'kind' => 'rows', 'columns' => $columns, 'rows' => array(), 'row_count' => 0,
                'has_more' => $hasMore, 'truncated' => $truncated, 'budget_exhausted' => false,
            );
            $budgeted = $enforceBudgetOnRows($out, $rows, $byteBudget);
            if (count($rows) > 0 && count($budgeted['rows']) === 0 && $budgeted['budget_exhausted']) {
                return array('error' => array('code' => 'result_too_large', 'msg' => 'single row exceeds response byte budget (' . $byteBudget . ' bytes)', 'vendor' => ''));
            }
            $out['rows'] = $budgeted['rows'];
            $out['row_count'] = count($budgeted['rows']);
            if ($budgeted['budget_exhausted']) {
                $out['has_more'] = true; $out['truncated'] = true; $out['budget_exhausted'] = true;
            }
            return array('result' => $out);
        };

        if ($subAction === 'exec' && count($stList) > 0) {
            $inTx = $atomic || $hasStBounds;
            $results = array();
            $totalAff = 0;
            $usedBatchBytes = 256;
            $batchTruncated = false;
            $batchBudgetExhausted = false;
            $n = count($stList);
            for ($i = 0; $i < $n; $i++) {
                $sql = trim((string) $unwrapVal($stList[$i]));
                if ($sql === '') {
                    continue;
                }
                $r = $execOciOne($sql, array(), $inTx);
                if (isset($r['error'])) {
                    if ($inTx) {
                        @oci_rollback($conn);
                    }
                    @oci_close($conn);
                    return $packError($r['error']['code'], $r['error']['msg'], '', $r['error']['vendor'], $i);
                }
                $item = $r['result'];
                $boundErr = $checkStmtBound($i, $item);
                if ($boundErr !== '') {
                    if ($inTx) {
                        @oci_rollback($conn);
                    }
                    @oci_close($conn);
                    return $packError('constraint_violation', $boundErr, '', '', $i);
                }
                $item['index'] = $i;
                if (isset($item['affected_rows'])) {
                    $totalAff += (int) $item['affected_rows'];
                }
                $appendBatchResult($results, $usedBatchBytes, $batchTruncated, $batchBudgetExhausted, $item, $byteBudget);
            }
            if ($inTx) {
                if (!@oci_commit($conn)) {
                    $e = oci_error($conn);
                    $msg = is_array($e) && isset($e['message']) ? $e['message'] : 'oci_commit failed';
                    $vc = is_array($e) && isset($e['code']) ? (string) $e['code'] : '';
                    @oci_rollback($conn);
                    @oci_close($conn);
                    return $packError($classifyError($msg, '', $vc), $msg, '', $vc);
                }
            }
            @oci_close($conn);
            $batchPayload = array(
                'kind' => 'batch', 'server' => $server, 'session' => $sessionInfo,
                'affected_rows' => $totalAff, 'results' => $results,
                'elapsed_ms' => (int) round((microtime(true) - $t0) * 1000),
                'capabilities' => $capabilities,
            );
            if ($batchTruncated) {
                $batchPayload['truncated'] = true;
            }
            if ($batchBudgetExhausted) {
                $batchPayload['budget_exhausted'] = true;
            }
            return $packResult($batchPayload);
        }

        if ($q === '') {
            @oci_close($conn);
            return $packError('invalid_argument', 'q or st is required');
        }
        $checkBounds = ($subAction === 'exec') && ($minAff !== null || $maxAff !== null);
        $r = $execOciOne($q, $params, $checkBounds);
        if (isset($r['error'])) {
            if ($checkBounds) {
                @oci_rollback($conn);
            }
            @oci_close($conn);
            return $packError($r['error']['code'], $r['error']['msg'], '', $r['error']['vendor']);
        }
        $res = $r['result'];
        if ($checkBounds) {
            $aff = isset($res['affected_rows']) ? (int) $res['affected_rows'] : 0;
            $boundErr = $checkAffBounds($aff, $minAff, $maxAff);
            if ($boundErr !== '') {
                @oci_rollback($conn);
                @oci_close($conn);
                return $packError('constraint_violation', $boundErr);
            }
            if (!@oci_commit($conn)) {
                $e = oci_error($conn);
                $msg = is_array($e) && isset($e['message']) ? $e['message'] : 'oci_commit failed';
                $vc = is_array($e) && isset($e['code']) ? (string) $e['code'] : '';
                @oci_rollback($conn);
                @oci_close($conn);
                return $packError($classifyError($msg, '', $vc), $msg, '', $vc);
            }
        }
        @oci_close($conn);
        $res['server'] = $server;
        $res['session'] = $sessionInfo;
        $res['capabilities'] = $capabilities;
        $res['elapsed_ms'] = (int) round((microtime(true) - $t0) * 1000);
        return $packResult($res);
    };

    $runSqlsrv = function () use (
        $host, $port, $database, $user, $pass, $props, $connectTimeoutMs, $queryTimeoutMs, $readOnly, $after,
        $subAction, $q, $params, $stList, $hasStBounds, $checkStmtBound, $atomic, $minAff, $maxAff, $maxRows, $byteBudget, $previewBytes,
        $t0, $capabilities, $sessionInfo, $propStr, $unwrapVal, $mapStr, $decodeParamBytes, $truncateUtf8,
        $encodeBinaryCell, $enforceBudgetOnRows, $checkAffBounds, $packResult, $packError, $classifyError, $appendBatchResult
    ) {
        $srv = $port > 0 ? ($host . ',' . $port) : $host;
        $info = array(
            'CharacterSet' => 'UTF-8',
            'ReturnDatesAsStrings' => true,
            'LoginTimeout' => max(1, (int) ceil($connectTimeoutMs / 1000)),
        );
        if ($database !== '') {
            $info['Database'] = $database;
        }
        if ($user !== '') {
            $info['UID'] = $user;
            $info['PWD'] = $pass;
        }
        $encProp = $propStr($props, array('encrypt', 'Encrypt'), '');
        if ($encProp !== '') {
            $info['Encrypt'] = ($encProp === '1' || strtolower($encProp) === 'true') ? 1 : 0;
        }
        $tscProp = $propStr($props, array('trustServerCertificate', 'TrustServerCertificate'), '');
        if ($tscProp !== '') {
            $info['TrustServerCertificate'] = ($tscProp === '1' || strtolower($tscProp) === 'true') ? 1 : 0;
        }
        $openWarnings = array();
        if ($readOnly) {
            $sessionInfo['read_only'] = false;
            $capabilities['read_only_session'] = false;
            $openWarnings[] = 'read-only session mode unsupported on sqlsrv backend';
        }
        $conn = @sqlsrv_connect($srv, $info);
        if (!$conn) {
            $errs = sqlsrv_errors();
            $e0 = is_array($errs) && isset($errs[0]) ? $errs[0] : array();
            $msg = isset($e0['message']) ? $e0['message'] : 'sqlsrv_connect failed';
            $ss = isset($e0['SQLSTATE']) ? (string) $e0['SQLSTATE'] : '';
            $vc = isset($e0['code']) ? (string) $e0['code'] : '';
            return $packError($classifyError($msg, $ss, $vc, 'connect_failed'), $msg, $ss, $vc);
        }
        $sinfo = @sqlsrv_server_info($conn);
        $server = array(
            'product' => 'SQL Server',
            'version' => is_array($sinfo) && isset($sinfo['SQLServerVersion']) ? (string) $sinfo['SQLServerVersion'] : '',
            'driver' => 'sqlsrv',
            'driver_version' => (string) phpversion('sqlsrv'),
            'backend' => 'sqlsrv',
        );
        foreach ($after as $asql) {
            $as = trim((string) $unwrapVal($asql));
            if ($as !== '') {
                @sqlsrv_query($conn, $as);
            }
        }
        if ($subAction === 'open' || $subAction === 'test' || $subAction === 'ping') {
            @sqlsrv_close($conn);
            $okPayload = array(
                'kind' => 'ok', 'server' => $server, 'session' => $sessionInfo,
                'capabilities' => $capabilities, 'elapsed_ms' => (int) round((microtime(true) - $t0) * 1000),
            );
            if (count($openWarnings) > 0) {
                $okPayload['warnings'] = $openWarnings;
            }
            return $packResult($okPayload);
        }

        $execSqlsrvOne = function ($sql, $pList) use (
            $conn, $queryTimeoutMs, $maxRows, $byteBudget, $previewBytes, $unwrapVal, $mapStr,
            $decodeParamBytes, $truncateUtf8, $encodeBinaryCell, $enforceBudgetOnRows, $classifyError
        ) {
            $bound = array();
            $n = count($pList);
            for ($i = 0; $i < $n; $i++) {
                $item = $pList[$i];
                $kind = strtolower(trim($mapStr($item, 'k', 'text')));
                $rawV = is_array($item) && array_key_exists('v', $item) ? $item['v'] : null;
                $v = $unwrapVal($rawV);
                if ($kind === 'null' || $v === null) {
                    $bound[] = null;
                } elseif ($kind === 'binary') {
                    $bound[] = array($decodeParamBytes($rawV), SQLSRV_PARAM_IN, SQLSRV_PHPTYPE_STRING(SQLSRV_ENC_BINARY));
                } else {
                    $bound[] = (string) $v;
                }
            }
            $stmt = @sqlsrv_query($conn, $sql, $bound, array('QueryTimeout' => max(1, (int) ceil($queryTimeoutMs / 1000))));
            if ($stmt === false) {
                $errs = sqlsrv_errors();
                $e0 = is_array($errs) && isset($errs[0]) ? $errs[0] : array();
                $msg = isset($e0['message']) ? $e0['message'] : 'sqlsrv_query failed';
                $ss = isset($e0['SQLSTATE']) ? (string) $e0['SQLSTATE'] : '';
                $vc = isset($e0['code']) ? (string) $e0['code'] : '';
                return array('error' => array('code' => $classifyError($msg, $ss, $vc), 'msg' => $msg, 'ss' => $ss, 'vendor' => $vc));
            }
            $meta = @sqlsrv_field_metadata($stmt);
            if (!is_array($meta) || count($meta) === 0) {
                $aff = (int) @sqlsrv_rows_affected($stmt);
                @sqlsrv_free_stmt($stmt);
                return array('result' => array('kind' => 'update', 'affected_rows' => $aff));
            }
            $columns = array();
            $binCols = array();
            $colCount = count($meta);
            for ($i = 0; $i < $colCount; $i++) {
                $m = $meta[$i];
                $st = isset($m['Type']) ? (int) $m['Type'] : 0;
                $isBin = ($st === -2 || $st === -3 || $st === -4);
                $binCols[$i] = $isBin;
                $columns[] = array(
                    'name' => isset($m['Name']) ? (string) $m['Name'] : ('col_' . $i),
                    'label' => isset($m['Name']) ? (string) $m['Name'] : ('col_' . $i),
                    'kind' => $isBin ? 'binary' : 'text',
                    'native_type' => (string) $st,
                    'precision' => isset($m['Precision']) ? (int) $m['Precision'] : 0,
                    'scale' => isset($m['Scale']) ? (int) $m['Scale'] : 0,
                    'nullable' => !isset($m['Nullable']) || $m['Nullable'] !== 0,
                    'schema' => '', 'table' => '',
                );
            }
            $rows = array();
            $hasMore = false;
            $truncated = false;
            while (true) {
                $rawRow = @sqlsrv_fetch_array($stmt, SQLSRV_FETCH_NUMERIC);
                if ($rawRow === null || $rawRow === false) {
                    break;
                }
                if ($maxRows === 0 || count($rows) >= $maxRows) {
                    $hasMore = true;
                    break;
                }
                $outRow = array();
                for ($i = 0; $i < $colCount; $i++) {
                    $val = array_key_exists($i, $rawRow) ? $rawRow[$i] : null;
                    if ($val === null) {
                        $outRow[] = null;
                    } elseif ($binCols[$i]) {
                        $enc = $encodeBinaryCell((string) $val, $previewBytes);
                        if ($enc['truncated']) {
                            $truncated = true;
                        }
                        $outRow[] = $enc;
                    } else {
                        $dec = $truncateUtf8((string) $val, $previewBytes);
                        if ($dec['truncated']) {
                            $truncated = true;
                        }
                        $outRow[] = $dec['text'];
                    }
                }
                $rows[] = $outRow;
            }
            @sqlsrv_free_stmt($stmt);
            $out = array(
                'kind' => 'rows', 'columns' => $columns, 'rows' => array(), 'row_count' => 0,
                'has_more' => $hasMore, 'truncated' => $truncated, 'budget_exhausted' => false,
            );
            $budgeted = $enforceBudgetOnRows($out, $rows, $byteBudget);
            if (count($rows) > 0 && count($budgeted['rows']) === 0 && $budgeted['budget_exhausted']) {
                return array('error' => array('code' => 'result_too_large', 'msg' => 'single row exceeds response byte budget (' . $byteBudget . ' bytes)', 'ss' => '', 'vendor' => ''));
            }
            $out['rows'] = $budgeted['rows'];
            $out['row_count'] = count($budgeted['rows']);
            if ($budgeted['budget_exhausted']) {
                $out['has_more'] = true; $out['truncated'] = true; $out['budget_exhausted'] = true;
            }
            return array('result' => $out);
        };

        if ($subAction === 'exec' && count($stList) > 0) {
            $inTx = $atomic || $hasStBounds;
            if ($inTx) {
                if (!@sqlsrv_begin_transaction($conn)) {
                    $errs = sqlsrv_errors();
                    $e0 = is_array($errs) && isset($errs[0]) ? $errs[0] : array();
                    $msg = isset($e0['message']) ? $e0['message'] : 'sqlsrv_begin_transaction failed';
                    $ss = isset($e0['SQLSTATE']) ? (string) $e0['SQLSTATE'] : '';
                    $vc = isset($e0['code']) ? (string) $e0['code'] : '';
                    @sqlsrv_close($conn);
                    return $packError($classifyError($msg, $ss, $vc), $msg, $ss, $vc);
                }
            }
            $results = array();
            $totalAff = 0;
            $usedBatchBytes = 256;
            $batchTruncated = false;
            $batchBudgetExhausted = false;
            $n = count($stList);
            for ($i = 0; $i < $n; $i++) {
                $sql = trim((string) $unwrapVal($stList[$i]));
                if ($sql === '') {
                    continue;
                }
                $r = $execSqlsrvOne($sql, array());
                if (isset($r['error'])) {
                    if ($inTx) {
                        @sqlsrv_rollback($conn);
                    }
                    @sqlsrv_close($conn);
                    return $packError($r['error']['code'], $r['error']['msg'], $r['error']['ss'], $r['error']['vendor'], $i);
                }
                $item = $r['result'];
                $boundErr = $checkStmtBound($i, $item);
                if ($boundErr !== '') {
                    if ($inTx) {
                        @sqlsrv_rollback($conn);
                    }
                    @sqlsrv_close($conn);
                    return $packError('constraint_violation', $boundErr, '', '', $i);
                }
                $item['index'] = $i;
                if (isset($item['affected_rows'])) {
                    $totalAff += (int) $item['affected_rows'];
                }
                $appendBatchResult($results, $usedBatchBytes, $batchTruncated, $batchBudgetExhausted, $item, $byteBudget);
            }
            if ($inTx) {
                if (!@sqlsrv_commit($conn)) {
                    $errs = sqlsrv_errors();
                    $e0 = is_array($errs) && isset($errs[0]) ? $errs[0] : array();
                    $msg = isset($e0['message']) ? $e0['message'] : 'sqlsrv_commit failed';
                    $ss = isset($e0['SQLSTATE']) ? (string) $e0['SQLSTATE'] : '';
                    $vc = isset($e0['code']) ? (string) $e0['code'] : '';
                    @sqlsrv_rollback($conn);
                    @sqlsrv_close($conn);
                    return $packError($classifyError($msg, $ss, $vc), $msg, $ss, $vc);
                }
            }
            @sqlsrv_close($conn);
            $batchPayload = array(
                'kind' => 'batch', 'server' => $server, 'session' => $sessionInfo,
                'affected_rows' => $totalAff, 'results' => $results,
                'elapsed_ms' => (int) round((microtime(true) - $t0) * 1000),
                'capabilities' => $capabilities,
            );
            if ($batchTruncated) {
                $batchPayload['truncated'] = true;
            }
            if ($batchBudgetExhausted) {
                $batchPayload['budget_exhausted'] = true;
            }
            return $packResult($batchPayload);
        }
        if ($q === '') {
            @sqlsrv_close($conn);
            return $packError('invalid_argument', 'q or st is required');
        }
        $checkBounds = ($subAction === 'exec') && ($minAff !== null || $maxAff !== null);
        if ($checkBounds) {
            if (!@sqlsrv_begin_transaction($conn)) {
                $errs = sqlsrv_errors();
                $e0 = is_array($errs) && isset($errs[0]) ? $errs[0] : array();
                $msg = isset($e0['message']) ? $e0['message'] : 'sqlsrv_begin_transaction failed';
                $ss = isset($e0['SQLSTATE']) ? (string) $e0['SQLSTATE'] : '';
                $vc = isset($e0['code']) ? (string) $e0['code'] : '';
                @sqlsrv_close($conn);
                return $packError($classifyError($msg, $ss, $vc), $msg, $ss, $vc);
            }
        }
        $r = $execSqlsrvOne($q, $params);
        if (isset($r['error'])) {
            if ($checkBounds) {
                @sqlsrv_rollback($conn);
            }
            @sqlsrv_close($conn);
            return $packError($r['error']['code'], $r['error']['msg'], $r['error']['ss'], $r['error']['vendor']);
        }
        $res = $r['result'];
        if ($checkBounds) {
            $aff = isset($res['affected_rows']) ? (int) $res['affected_rows'] : 0;
            $boundErr = $checkAffBounds($aff, $minAff, $maxAff);
            if ($boundErr !== '') {
                @sqlsrv_rollback($conn);
                @sqlsrv_close($conn);
                return $packError('constraint_violation', $boundErr);
            }
            if (!@sqlsrv_commit($conn)) {
                $errs = sqlsrv_errors();
                $e0 = is_array($errs) && isset($errs[0]) ? $errs[0] : array();
                $msg = isset($e0['message']) ? $e0['message'] : 'sqlsrv_commit failed';
                $ss = isset($e0['SQLSTATE']) ? (string) $e0['SQLSTATE'] : '';
                $vc = isset($e0['code']) ? (string) $e0['code'] : '';
                @sqlsrv_rollback($conn);
                @sqlsrv_close($conn);
                return $packError($classifyError($msg, $ss, $vc), $msg, $ss, $vc);
            }
        }
        @sqlsrv_close($conn);
        $res['server'] = $server;
        $res['session'] = $sessionInfo;
        $res['capabilities'] = $capabilities;
        $res['elapsed_ms'] = (int) round((microtime(true) - $t0) * 1000);
        return $packResult($res);
    };

    $runOdbcNative = function () use (
        $engine, $dsn, $connstr, $user, $pass, $readOnly, $after, $subAction, $q, $params, $stList, $hasStBounds, $checkStmtBound, $atomic,
        $minAff, $maxAff, $maxRows, $byteBudget, $previewBytes, $t0, $capabilities, $sessionInfo,
        $unwrapVal, $mapStr, $decodeParamBytes, $truncateUtf8, $encodeBinaryCell, $mapKindByTypeName,
        $enforceBudgetOnRows, $checkAffBounds, $packResult, $packError, $classifyError, $appendBatchResult
    ) {
        $cs = $connstr !== '' ? $connstr : $dsn;
        if (stripos($cs, 'odbc:') === 0) {
            $cs = substr($cs, 5);
        }
        $conn = @odbc_connect($cs, $user, $pass);
        if (!$conn) {
            $ss = (string) @odbc_error();
            $msg = (string) @odbc_errormsg();
            return $packError($classifyError($msg, $ss, '', 'connect_failed'), $msg !== '' ? $msg : 'odbc_connect failed', $ss);
        }
        $openWarnings = array();
        if ($readOnly) {
            $sessionInfo['read_only'] = false;
            $capabilities['read_only_session'] = false;
            $openWarnings[] = 'read-only session mode unsupported on native odbc backend';
        }
        $server = array(
            'product' => $engine !== '' ? $engine : 'ODBC',
            'version' => '',
            'driver' => 'odbc',
            'driver_version' => (string) phpversion('odbc'),
            'backend' => 'odbc',
        );
        foreach ($after as $asql) {
            $as = trim((string) $unwrapVal($asql));
            if ($as !== '') {
                @odbc_exec($conn, $as);
            }
        }
        if ($subAction === 'open' || $subAction === 'test' || $subAction === 'ping') {
            @odbc_close($conn);
            $okPayload = array(
                'kind' => 'ok', 'server' => $server, 'session' => $sessionInfo,
                'capabilities' => $capabilities, 'elapsed_ms' => (int) round((microtime(true) - $t0) * 1000),
            );
            if (count($openWarnings) > 0) {
                $okPayload['warnings'] = $openWarnings;
            }
            return $packResult($okPayload);
        }

        $execOdbcOne = function ($sql, $pList) use (
            $conn, $maxRows, $byteBudget, $previewBytes, $unwrapVal, $mapStr, $decodeParamBytes,
            $truncateUtf8, $encodeBinaryCell, $mapKindByTypeName, $enforceBudgetOnRows, $classifyError
        ) {
            if (count($pList) > 0) {
                $stmt = @odbc_prepare($conn, $sql);
                if (!$stmt) {
                    $ss = (string) @odbc_error($conn);
                    $msg = (string) @odbc_errormsg($conn);
                    return array('error' => array('code' => $classifyError($msg, $ss), 'msg' => $msg, 'ss' => $ss));
                }
                $bound = array();
                $n = count($pList);
                for ($i = 0; $i < $n; $i++) {
                    $item = $pList[$i];
                    $kind = strtolower(trim($mapStr($item, 'k', 'text')));
                    $rawV = is_array($item) && array_key_exists('v', $item) ? $item['v'] : null;
                    $v = $unwrapVal($rawV);
                    $bound[] = ($kind === 'null' || $v === null) ? null : ($kind === 'binary' ? $decodeParamBytes($rawV) : (string) $v);
                }
                if (!@odbc_execute($stmt, $bound)) {
                    $ss = (string) @odbc_error($conn);
                    $msg = (string) @odbc_errormsg($conn);
                    @odbc_free_result($stmt);
                    return array('error' => array('code' => $classifyError($msg, $ss), 'msg' => $msg, 'ss' => $ss));
                }
            } else {
                $stmt = @odbc_exec($conn, $sql);
                if (!$stmt) {
                    $ss = (string) @odbc_error($conn);
                    $msg = (string) @odbc_errormsg($conn);
                    return array('error' => array('code' => $classifyError($msg, $ss), 'msg' => $msg, 'ss' => $ss));
                }
            }
            $numFields = (int) @odbc_num_fields($stmt);
            if ($numFields <= 0) {
                $aff = (int) @odbc_num_rows($stmt);
                @odbc_free_result($stmt);
                return array('result' => array('kind' => 'update', 'affected_rows' => $aff));
            }
            $columns = array();
            $binCols = array();
            for ($i = 1; $i <= $numFields; $i++) {
                $cname = (string) @odbc_field_name($stmt, $i);
                $ftype = (string) @odbc_field_type($stmt, $i);
                $kind = $mapKindByTypeName($ftype);
                $binCols[$i] = ($kind === 'binary');
                $columns[] = array(
                    'name' => $cname, 'label' => $cname, 'kind' => $kind, 'native_type' => $ftype,
                    'precision' => (int) @odbc_field_len($stmt, $i), 'scale' => 0, 'nullable' => true,
                    'schema' => '', 'table' => '',
                );
            }
            $rows = array();
            $hasMore = false;
            $truncated = false;
            while (@odbc_fetch_row($stmt)) {
                if ($maxRows === 0 || count($rows) >= $maxRows) {
                    $hasMore = true;
                    break;
                }
                $outRow = array();
                for ($i = 1; $i <= $numFields; $i++) {
                    $val = @odbc_result($stmt, $i);
                    if ($val === null || $val === false) {
                        $outRow[] = null;
                    } elseif ($binCols[$i]) {
                        $enc = $encodeBinaryCell((string) $val, $previewBytes);
                        if ($enc['truncated']) {
                            $truncated = true;
                        }
                        $outRow[] = $enc;
                    } else {
                        $dec = $truncateUtf8((string) $val, $previewBytes);
                        if ($dec['truncated']) {
                            $truncated = true;
                        }
                        $outRow[] = $dec['text'];
                    }
                }
                $rows[] = $outRow;
            }
            @odbc_free_result($stmt);
            $out = array(
                'kind' => 'rows', 'columns' => $columns, 'rows' => array(), 'row_count' => 0,
                'has_more' => $hasMore, 'truncated' => $truncated, 'budget_exhausted' => false,
            );
            $budgeted = $enforceBudgetOnRows($out, $rows, $byteBudget);
            if (count($rows) > 0 && count($budgeted['rows']) === 0 && $budgeted['budget_exhausted']) {
                return array('error' => array('code' => 'result_too_large', 'msg' => 'single row exceeds response byte budget (' . $byteBudget . ' bytes)', 'ss' => ''));
            }
            $out['rows'] = $budgeted['rows'];
            $out['row_count'] = count($budgeted['rows']);
            if ($budgeted['budget_exhausted']) {
                $out['has_more'] = true; $out['truncated'] = true; $out['budget_exhausted'] = true;
            }
            return array('result' => $out);
        };

        if ($subAction === 'exec' && count($stList) > 0) {
            $inTx = $atomic || $hasStBounds;
            if ($inTx) {
                if (!@odbc_autocommit($conn, false)) {
                    $ss = (string) @odbc_error($conn);
                    $msg = (string) @odbc_errormsg($conn);
                    @odbc_close($conn);
                    return $packError($classifyError($msg, $ss), $msg !== '' ? $msg : 'odbc_autocommit(false) failed', $ss);
                }
            }
            $results = array();
            $totalAff = 0;
            $usedBatchBytes = 256;
            $batchTruncated = false;
            $batchBudgetExhausted = false;
            $n = count($stList);
            for ($i = 0; $i < $n; $i++) {
                $sql = trim((string) $unwrapVal($stList[$i]));
                if ($sql === '') {
                    continue;
                }
                $r = $execOdbcOne($sql, array());
                if (isset($r['error'])) {
                    if ($inTx) {
                        @odbc_rollback($conn);
                    }
                    @odbc_close($conn);
                    return $packError($r['error']['code'], $r['error']['msg'], $r['error']['ss'], '', $i);
                }
                $item = $r['result'];
                $boundErr = $checkStmtBound($i, $item);
                if ($boundErr !== '') {
                    if ($inTx) {
                        @odbc_rollback($conn);
                    }
                    @odbc_close($conn);
                    return $packError('constraint_violation', $boundErr, '', '', $i);
                }
                $item['index'] = $i;
                if (isset($item['affected_rows'])) {
                    $totalAff += (int) $item['affected_rows'];
                }
                $appendBatchResult($results, $usedBatchBytes, $batchTruncated, $batchBudgetExhausted, $item, $byteBudget);
            }
            if ($inTx) {
                if (!@odbc_commit($conn)) {
                    $ss = (string) @odbc_error($conn);
                    $msg = (string) @odbc_errormsg($conn);
                    @odbc_rollback($conn);
                    @odbc_close($conn);
                    return $packError($classifyError($msg, $ss), $msg !== '' ? $msg : 'odbc_commit failed', $ss);
                }
            }
            @odbc_close($conn);
            $batchPayload = array(
                'kind' => 'batch', 'server' => $server, 'session' => $sessionInfo,
                'affected_rows' => $totalAff, 'results' => $results,
                'elapsed_ms' => (int) round((microtime(true) - $t0) * 1000),
                'capabilities' => $capabilities,
            );
            if ($batchTruncated) {
                $batchPayload['truncated'] = true;
            }
            if ($batchBudgetExhausted) {
                $batchPayload['budget_exhausted'] = true;
            }
            return $packResult($batchPayload);
        }
        if ($q === '') {
            @odbc_close($conn);
            return $packError('invalid_argument', 'q or st is required');
        }
        $checkBounds = ($subAction === 'exec') && ($minAff !== null || $maxAff !== null);
        if ($checkBounds) {
            if (!@odbc_autocommit($conn, false)) {
                $ss = (string) @odbc_error($conn);
                $msg = (string) @odbc_errormsg($conn);
                @odbc_close($conn);
                return $packError($classifyError($msg, $ss), $msg !== '' ? $msg : 'odbc_autocommit(false) failed', $ss);
            }
        }
        $r = $execOdbcOne($q, $params);
        if (isset($r['error'])) {
            if ($checkBounds) {
                @odbc_rollback($conn);
            }
            @odbc_close($conn);
            return $packError($r['error']['code'], $r['error']['msg'], $r['error']['ss']);
        }
        $res = $r['result'];
        if ($checkBounds) {
            $aff = isset($res['affected_rows']) ? (int) $res['affected_rows'] : 0;
            $boundErr = $checkAffBounds($aff, $minAff, $maxAff);
            if ($boundErr !== '') {
                @odbc_rollback($conn);
                @odbc_close($conn);
                return $packError('constraint_violation', $boundErr);
            }
            if (!@odbc_commit($conn)) {
                $ss = (string) @odbc_error($conn);
                $msg = (string) @odbc_errormsg($conn);
                @odbc_rollback($conn);
                @odbc_close($conn);
                return $packError($classifyError($msg, $ss), $msg !== '' ? $msg : 'odbc_commit failed', $ss);
            }
        }
        @odbc_close($conn);
        $res['server'] = $server;
        $res['session'] = $sessionInfo;
        $res['capabilities'] = $capabilities;
        $res['elapsed_ms'] = (int) round((microtime(true) - $t0) * 1000);
        return $packResult($res);
    };

    $runMysqlLegacy = function () use (
        $host, $port, $database, $user, $pass, $readOnly, $after, $subAction, $q, $stList, $hasStBounds, $checkStmtBound, $atomic,
        $minAff, $maxAff, $maxRows, $byteBudget, $previewBytes, $t0, $capabilities, $sessionInfo,
        $unwrapVal, $truncateUtf8, $encodeBinaryCell, $mapKindByTypeName, $enforceBudgetOnRows,
        $checkAffBounds, $packResult, $packError, $classifyError, $appendBatchResult
    ) {
        $addr = $port > 0 ? ($host . ':' . $port) : $host;
        $conn = @mysql_connect($addr, $user, $pass, true);
        if (!$conn) {
            $errno = @mysql_errno();
            $msg = (string) @mysql_error();
            return $packError($classifyError($msg, '', (string) $errno, 'connect_failed'), $msg, '', (string) $errno);
        }
        if ($database !== '' && !@mysql_select_db($database, $conn)) {
            $errno = @mysql_errno($conn);
            $msg = (string) @mysql_error($conn);
            @mysql_close($conn);
            return $packError($classifyError($msg, '', (string) $errno), $msg, '', (string) $errno);
        }
        if (function_exists('mysql_set_charset')) {
            @mysql_set_charset('utf8', $conn);
        }
        $server = array(
            'product' => 'MySQL',
            'version' => (string) @mysql_get_server_info($conn),
            'driver' => 'mysql',
            'driver_version' => (string) phpversion('mysql'),
            'backend' => 'mysql',
        );
        $openWarnings = array();
        if ($readOnly) {
            if (@mysql_query('SET SESSION TRANSACTION READ ONLY', $conn) === false) {
                $sessionInfo['read_only'] = false;
                $capabilities['read_only_session'] = false;
                $openWarnings[] = 'SET SESSION TRANSACTION READ ONLY failed: ' . (string) @mysql_error($conn);
            }
        }
        foreach ($after as $asql) {
            $as = trim((string) $unwrapVal($asql));
            if ($as !== '') {
                @mysql_query($as, $conn);
            }
        }
        if ($subAction === 'open' || $subAction === 'test' || $subAction === 'ping') {
            @mysql_close($conn);
            $okPayload = array(
                'kind' => 'ok', 'server' => $server, 'session' => $sessionInfo,
                'capabilities' => $capabilities, 'elapsed_ms' => (int) round((microtime(true) - $t0) * 1000),
            );
            if (count($openWarnings) > 0) {
                $okPayload['warnings'] = $openWarnings;
            }
            return $packResult($okPayload);
        }
        $execLegacyOne = function ($sql) use (
            $conn, $maxRows, $byteBudget, $previewBytes, $truncateUtf8, $encodeBinaryCell, $mapKindByTypeName, $enforceBudgetOnRows, $classifyError
        ) {
            $res = @mysql_query($sql, $conn);
            if ($res === false) {
                $errno = @mysql_errno($conn);
                $msg = (string) @mysql_error($conn);
                return array('error' => array('code' => $classifyError($msg, '', (string) $errno), 'msg' => $msg, 'vendor' => (string) $errno));
            }
            if ($res === true) {
                return array('result' => array('kind' => 'update', 'affected_rows' => (int) @mysql_affected_rows($conn)));
            }
            $numFields = @mysql_num_fields($res);
            $columns = array();
            $binCols = array();
            for ($i = 0; $i < $numFields; $i++) {
                $cname = (string) @mysql_field_name($res, $i);
                $ftype = (string) @mysql_field_type($res, $i);
                $kind = $mapKindByTypeName($ftype);
                $binCols[$i] = ($kind === 'binary');
                $columns[] = array(
                    'name' => $cname, 'label' => $cname, 'kind' => $kind, 'native_type' => $ftype,
                    'precision' => 0, 'scale' => 0, 'nullable' => true, 'schema' => '', 'table' => '',
                );
            }
            $rows = array();
            $hasMore = false;
            $truncated = false;
            while (($rawRow = @mysql_fetch_row($res)) !== false) {
                if ($maxRows === 0 || count($rows) >= $maxRows) {
                    $hasMore = true;
                    break;
                }
                $outRow = array();
                for ($i = 0; $i < $numFields; $i++) {
                    $val = $rawRow[$i];
                    if ($val === null) {
                        $outRow[] = null;
                    } elseif ($binCols[$i]) {
                        $enc = $encodeBinaryCell($val, $previewBytes);
                        if ($enc['truncated']) {
                            $truncated = true;
                        }
                        $outRow[] = $enc;
                    } else {
                        $dec = $truncateUtf8((string) $val, $previewBytes);
                        if ($dec['truncated']) {
                            $truncated = true;
                        }
                        $outRow[] = $dec['text'];
                    }
                }
                $rows[] = $outRow;
            }
            @mysql_free_result($res);
            $out = array(
                'kind' => 'rows', 'columns' => $columns, 'rows' => array(), 'row_count' => 0,
                'has_more' => $hasMore, 'truncated' => $truncated, 'budget_exhausted' => false,
            );
            $budgeted = $enforceBudgetOnRows($out, $rows, $byteBudget);
            if (count($rows) > 0 && count($budgeted['rows']) === 0 && $budgeted['budget_exhausted']) {
                return array('error' => array('code' => 'result_too_large', 'msg' => 'single row exceeds response byte budget (' . $byteBudget . ' bytes)', 'vendor' => ''));
            }
            $out['rows'] = $budgeted['rows'];
            $out['row_count'] = count($budgeted['rows']);
            if ($budgeted['budget_exhausted']) {
                $out['has_more'] = true; $out['truncated'] = true; $out['budget_exhausted'] = true;
            }
            return array('result' => $out);
        };

        if ($subAction === 'exec' && count($stList) > 0) {
            $inTx = $atomic || $hasStBounds;
            if ($inTx) {
                if (!@mysql_query('START TRANSACTION', $conn)) {
                    $errno = @mysql_errno($conn);
                    $msg = (string) @mysql_error($conn);
                    @mysql_close($conn);
                    return $packError($classifyError($msg, '', (string) $errno), $msg !== '' ? $msg : 'START TRANSACTION failed', '', (string) $errno);
                }
            }
            $results = array();
            $totalAff = 0;
            $usedBatchBytes = 256;
            $batchTruncated = false;
            $batchBudgetExhausted = false;
            $n = count($stList);
            for ($i = 0; $i < $n; $i++) {
                $sql = trim((string) $unwrapVal($stList[$i]));
                if ($sql === '') {
                    continue;
                }
                $r = $execLegacyOne($sql);
                if (isset($r['error'])) {
                    if ($inTx) {
                        @mysql_query('ROLLBACK', $conn);
                    }
                    @mysql_close($conn);
                    return $packError($r['error']['code'], $r['error']['msg'], '', $r['error']['vendor'], $i);
                }
                $item = $r['result'];
                $boundErr = $checkStmtBound($i, $item);
                if ($boundErr !== '') {
                    if ($inTx) {
                        @mysql_query('ROLLBACK', $conn);
                    }
                    @mysql_close($conn);
                    return $packError('constraint_violation', $boundErr, '', '', $i);
                }
                $item['index'] = $i;
                if (isset($item['affected_rows'])) {
                    $totalAff += (int) $item['affected_rows'];
                }
                $appendBatchResult($results, $usedBatchBytes, $batchTruncated, $batchBudgetExhausted, $item, $byteBudget);
            }
            if ($inTx) {
                if (!@mysql_query('COMMIT', $conn)) {
                    $errno = @mysql_errno($conn);
                    $msg = (string) @mysql_error($conn);
                    @mysql_query('ROLLBACK', $conn);
                    @mysql_close($conn);
                    return $packError($classifyError($msg, '', (string) $errno), $msg !== '' ? $msg : 'COMMIT failed', '', (string) $errno);
                }
            }
            @mysql_close($conn);
            $batchPayload = array(
                'kind' => 'batch', 'server' => $server, 'session' => $sessionInfo,
                'affected_rows' => $totalAff, 'results' => $results,
                'elapsed_ms' => (int) round((microtime(true) - $t0) * 1000),
                'capabilities' => $capabilities,
            );
            if ($batchTruncated) {
                $batchPayload['truncated'] = true;
            }
            if ($batchBudgetExhausted) {
                $batchPayload['budget_exhausted'] = true;
            }
            return $packResult($batchPayload);
        }
        if ($q === '') {
            @mysql_close($conn);
            return $packError('invalid_argument', 'q or st is required');
        }
        $checkBounds = ($subAction === 'exec') && ($minAff !== null || $maxAff !== null);
        if ($checkBounds) {
            if (!@mysql_query('START TRANSACTION', $conn)) {
                $errno = @mysql_errno($conn);
                $msg = (string) @mysql_error($conn);
                @mysql_close($conn);
                return $packError($classifyError($msg, '', (string) $errno), $msg !== '' ? $msg : 'START TRANSACTION failed', '', (string) $errno);
            }
        }
        $r = $execLegacyOne($q);
        if (isset($r['error'])) {
            if ($checkBounds) {
                @mysql_query('ROLLBACK', $conn);
            }
            @mysql_close($conn);
            return $packError($r['error']['code'], $r['error']['msg'], '', $r['error']['vendor']);
        }
        $res = $r['result'];
        if ($checkBounds) {
            $aff = isset($res['affected_rows']) ? (int) $res['affected_rows'] : 0;
            $boundErr = $checkAffBounds($aff, $minAff, $maxAff);
            if ($boundErr !== '') {
                @mysql_query('ROLLBACK', $conn);
                @mysql_close($conn);
                return $packError('constraint_violation', $boundErr);
            }
            if (!@mysql_query('COMMIT', $conn)) {
                $errno = @mysql_errno($conn);
                $msg = (string) @mysql_error($conn);
                @mysql_query('ROLLBACK', $conn);
                @mysql_close($conn);
                return $packError($classifyError($msg, '', (string) $errno), $msg !== '' ? $msg : 'COMMIT failed', '', (string) $errno);
            }
        }
        @mysql_close($conn);
        $res['server'] = $server;
        $res['session'] = $sessionInfo;
        $res['capabilities'] = $capabilities;
        $res['elapsed_ms'] = (int) round((microtime(true) - $t0) * 1000);
        return $packResult($res);
    };

    set_error_handler(function ($errno, $errstr, $errfile, $errline) {
        if ((error_reporting() & $errno) === 0) {
            return false;
        }
        throw new ErrorException($errstr, 0, $errno, $errfile, $errline);
    });

    $outResp = null;
    try {
        if (strpos($backend, 'pdo_') === 0) {
            $outResp = $runPdo();
        } elseif ($backend === 'sqlite3') {
            $outResp = $runSqlite3Native();
        } elseif ($backend === 'mysqli') {
            $outResp = $runMysqli();
        } elseif ($backend === 'pgsql') {
            $outResp = $runPgsqlNative();
        } elseif ($backend === 'oci8') {
            $outResp = $runOci8();
        } elseif ($backend === 'sqlsrv') {
            $outResp = $runSqlsrv();
        } elseif ($backend === 'odbc') {
            $outResp = $runOdbcNative();
        } elseif ($backend === 'mysql') {
            $outResp = $runMysqlLegacy();
        } else {
            $outResp = $packError('engine_unsupported', 'unsupported PHP backend: ' . $backend);
        }
    } catch (\Throwable $e) {
        $ss = '';
        $vc = '';
        if ($e instanceof PDOException && isset($e->errorInfo) && is_array($e->errorInfo)) {
            $ss = isset($e->errorInfo[0]) ? (string) $e->errorInfo[0] : '';
            $vc = isset($e->errorInfo[1]) ? (string) $e->errorInfo[1] : '';
        } elseif (method_exists($e, 'getCode')) {
            $cVal = $e->getCode();
            if (is_string($cVal) && strlen($cVal) === 5) {
                $ss = $cVal;
            } elseif (is_int($cVal) && $cVal !== 0) {
                $vc = (string) $cVal;
            }
        }
        $msg = $e->getMessage();
        $outResp = $packError($classifyError($msg, $ss, $vc), $msg, $ss, $vc);
    } catch (\Exception $e) {
        $ss = '';
        $vc = '';
        if ($e instanceof PDOException && isset($e->errorInfo) && is_array($e->errorInfo)) {
            $ss = isset($e->errorInfo[0]) ? (string) $e->errorInfo[0] : '';
            $vc = isset($e->errorInfo[1]) ? (string) $e->errorInfo[1] : '';
        } elseif (method_exists($e, 'getCode')) {
            $cVal = $e->getCode();
            if (is_string($cVal) && strlen($cVal) === 5) {
                $ss = $cVal;
            } elseif (is_int($cVal) && $cVal !== 0) {
                $vc = (string) $cVal;
            }
        }
        $msg = $e->getMessage();
        $outResp = $packError($classifyError($msg, $ss, $vc), $msg, $ss, $vc);
    }
    restore_error_handler();
    return $outResp;
};
