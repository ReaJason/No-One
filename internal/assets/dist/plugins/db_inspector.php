<?php
/**
 * NoOne Site Database Inspector Plugin (db.inspector v1.0.0) for PHP 5.3 - 8.x.
 * Strictly PHP 5.3 compatible syntax (long array() syntax, no [], no ??, no $this in closures).
 * Read-only, best-effort discovery of DB credentials, env vars, framework configs, extensions, and local DB files.
 */
return function ($action, $args) {
    if ($action === 'close') {
        return array();
    }
    if ($action !== 'exec') {
        throw new InvalidArgumentException('unsupported action: ' . $action);
    }

    $t0 = microtime(true);
    $MAX_SCAN_DEPTH = 4;
    $MAX_CONFIG_BYTES = 262144;
    $MAX_CANDIDATES = 128;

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
        if (is_string($v) && is_numeric(trim($v))) {
            return (int) trim($v);
        }
        return $def;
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

    $packResult = function ($payload) use ($jsonEncodeSafe, $canCall) {
        $jsonStr = $jsonEncodeSafe($payload);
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
            'ok' => true,
            'rj' => class_exists('NoOneBytes') ? new NoOneBytes($wire) : $wire,
            'z' => $z,
            'sz' => (string) $origSize,
        );
    };

    $packError = function ($code, $msg) {
        return array(
            'ok' => false,
            'error_code' => (string) $code,
            'error_message' => (string) $msg,
        );
    };

    $subAction = strtolower(trim($mapStr($args, 'a', 'inspect')));
    if ($subAction === '') {
        $subAction = 'inspect';
    }
    if ($subAction !== 'inspect') {
        return $packError('invalid_argument', 'unsupported action: ' . $subAction);
    }

    $maxFiles = $mapInt($args, 'max_files', 64);
    if ($maxFiles < 1) {
        $maxFiles = 1;
    }
    if ($maxFiles > 256) {
        $maxFiles = 256;
    }

    $rawRootsVal = $mapGet($args, 'roots', null);
    $roots = array();
    if (is_array($rawRootsVal)) {
        foreach ($rawRootsVal as $rv) {
            $s = trim((string) $unwrapVal($rv));
            if ($s !== '') {
                $rp = @realpath($s);
                $roots[] = $rp !== false ? $rp : $s;
            }
        }
    } elseif (is_scalar($rawRootsVal)) {
        $lines = preg_split('/\r?\n/', (string) $rawRootsVal);
        if (is_array($lines)) {
            foreach ($lines as $ln) {
                $s = trim($ln);
                if ($s !== '') {
                    $rp = @realpath($s);
                    $roots[] = $rp !== false ? $rp : $s;
                }
            }
        }
    }

    $isWin = (strtoupper(substr(PHP_OS, 0, 3)) === 'WIN');
    $isPathUnderRoots = function ($candPath) use ($roots, $isWin) {
        if (count($roots) === 0) {
            return true;
        }
        if ($candPath === '') {
            return false;
        }
        $rp = @realpath($candPath);
        $norm = $rp !== false ? $rp : $candPath;
        $cmpCand = $isWin ? strtolower(str_replace('/', '\\', $norm)) : $norm;
        $sep = $isWin ? '\\' : '/';
        foreach ($roots as $r) {
            $cmpRoot = $isWin ? strtolower(str_replace('/', '\\', $r)) : $r;
            if ($cmpCand === $cmpRoot) {
                return true;
            }
            $pfx = (substr($cmpRoot, -1) === $sep) ? $cmpRoot : ($cmpRoot . $sep);
            if (strpos($cmpCand, $pfx) === 0) {
                return true;
            }
        }
        return false;
    };

    $newCandidate = function ($sourceType, $sourceDetail, $confidence) {
        return array(
            'source_type' => $sourceType,
            'source_detail' => $sourceDetail,
            'confidence' => $confidence,
            'engine' => '',
            'name_hint' => '',
            'host' => '',
            'port' => 0,
            'database' => '',
            'schema' => '',
            'path' => '',
            'username' => '',
            'password' => '',
            'url' => '',
            'connection_string' => '',
            'driver_class' => '',
            'driver_libs' => array(),
            'pool_type' => '',
            'properties' => new stdClass(),
        );
    };

    $looksLikeDbUrl = function ($v) {
        $low = strtolower(trim($v));
        $schemes = array('mysql://', 'mariadb://', 'postgres://', 'postgresql://', 'pgsql://', 'sqlite://', 'sqlite3://', 'sqlserver://', 'mssql://', 'oracle://', 'oci8://', 'jdbc:');
        foreach ($schemes as $sc) {
            if (strpos($low, $sc) === 0) {
                return true;
            }
        }
        return false;
    };

    $normalizeEngine = function ($raw) {
        $low = strtolower(trim((string) $raw));
        if ($low === 'mysqli' || $low === 'pdo_mysql' || $low === 'mysql') return 'mysql';
        if ($low === 'mariadb') return 'mariadb';
        if ($low === 'pgsql' || $low === 'pdo_pgsql' || $low === 'postgres' || $low === 'postgresql') return 'postgresql';
        if ($low === 'sqlite' || $low === 'sqlite3' || $low === 'pdo_sqlite') return 'sqlite';
        if ($low === 'sqlsrv' || $low === 'pdo_sqlsrv' || $low === 'mssql' || $low === 'sqlserver' || $low === 'dblib' || $low === 'pdo_dblib') return 'sqlserver';
        if ($low === 'oci' || $low === 'oci8' || $low === 'pdo_oci' || $low === 'oracle') return 'oracle';
        if ($low === 'dm' || $low === 'dameng') return 'dm';
        if ($low === 'kingbase' || $low === 'kingbase8') return 'kingbase';
        if ($low === 'opengauss') return 'opengauss';
        if ($low === 'gaussdb') return 'gaussdb';
        return '';
    };

    $inferEngineFromPrefix = function ($pfx) {
        $up = strtoupper($pfx);
        if (strpos($up, 'MARIADB') !== false) return 'mariadb';
        if (strpos($up, 'MYSQL') !== false) return 'mysql';
        if (strpos($up, 'OPENGAUSS') !== false) return 'opengauss';
        if (strpos($up, 'GAUSS') !== false) return 'gaussdb';
        if (strpos($up, 'KINGBASE') !== false) return 'kingbase';
        if (strpos($up, 'POSTGRES') !== false || $up === 'PG' || strpos($up, 'PG_') === 0) return 'postgresql';
        if (strpos($up, 'SQLSERVER') !== false || strpos($up, 'MSSQL') !== false) return 'sqlserver';
        if (strpos($up, 'ORACLE') !== false || strpos($up, 'OCI') !== false) return 'oracle';
        if (strpos($up, 'SQLITE') !== false) return 'sqlite';
        if ($up === 'DM' || strpos($up, 'DM_') === 0 || strpos($up, 'DAMENG') !== false) return 'dm';
        return '';
    };

    $isKnownDbPrefix = function ($pfx) {
        $known = array(
            'DATABASE', 'DB', 'MYSQL', 'MARIADB', 'PG', 'POSTGRES', 'POSTGRESQL',
            'SQLSERVER', 'MSSQL', 'ORACLE', 'SQLITE', 'DM', 'DAMENG', 'KINGBASE', 'GAUSSDB', 'OPENGAUSS'
        );
        return in_array($pfx, $known, true);
    };

    $unquote = function ($s) {
        $s = trim($s);
        $len = strlen($s);
        if ($len >= 2) {
            if (($s[0] === '"' && $s[$len - 1] === '"') || ($s[0] === "'" && $s[$len - 1] === "'")) {
                return substr($s, 1, $len - 2);
            }
        }
        return $s;
    };

    $parsePort = function ($v) {
        $s = trim((string) $v);
        if ($s === '' || !preg_match('/^[0-9]+$/', $s)) return 0;
        $p = (int) $s;
        return ($p >= 1 && $p <= 65535) ? $p : 0;
    };

    $detectPdoDsnEngine = function ($v) {
        $low = strtolower(trim((string) $v));
        if (strpos($low, 'mysql:') === 0) return 'mysql';
        if (strpos($low, 'pgsql:') === 0) return 'postgresql';
        if (strpos($low, 'sqlsrv:') === 0) return 'sqlserver';
        if (strpos($low, 'oci:') === 0) return 'oracle';
        if (strpos($low, 'sqlite:') === 0) return 'sqlite';
        return '';
    };

    $candidates = array();
    $availableDrivers = array();
    $warnings = array();

    // 1. Loaded PHP database extensions / PDO drivers
    try {
        $seenDrv = array();
        if (class_exists('PDO')) {
            $pdoDrvs = @PDO::getAvailableDrivers();
            if (is_array($pdoDrvs)) {
                foreach ($pdoDrvs as $pd) {
                    $b = 'pdo_' . strtolower((string) $pd);
                    if (isset($seenDrv[$b])) continue;
                    $seenDrv[$b] = true;
                    $availableDrivers[] = array(
                        'driver_class' => 'PDO',
                        'jar_path' => '',
                        'engine_hint' => $normalizeEngine($b) !== '' ? $normalizeEngine($b) : 'generic',
                        'provider' => $b,
                        'backend' => $b,
                    );
                }
            }
        }
        $extMap = array(
            'mysqli' => 'mysql',
            'mysql' => 'mysql',
            'pgsql' => 'postgresql',
            'sqlite3' => 'sqlite',
            'oci8' => 'oracle',
            'sqlsrv' => 'sqlserver',
            'odbc' => 'generic',
        );
        foreach ($extMap as $ext => $eh) {
            if (@extension_loaded($ext) && !isset($seenDrv[$ext])) {
                $seenDrv[$ext] = true;
                $availableDrivers[] = array(
                    'driver_class' => '',
                    'jar_path' => '',
                    'engine_hint' => $eh,
                    'provider' => $ext,
                    'backend' => $ext,
                );
            }
        }
    } catch (Exception $ex) {
        $warnings[] = 'extension discovery: ' . $ex->getMessage();
    }

    // Helper: extract env/kv map into candidates
    $extractFromEnvMap = function ($kv, $sourceType, $detailPrefix, $conf) use (
        &$candidates, $newCandidate, $looksLikeDbUrl, $normalizeEngine, $inferEngineFromPrefix, $isKnownDbPrefix, $parsePort, $detectPdoDsnEngine, $MAX_CANDIDATES
    ) {
        $groups = array();
        $suffixes = array(
            '_JDBC_URL', '_CONNECTION_STRING', '_CONNSTR', '_CONNECTION',
            '_USERNAME', '_PASSWORD', '_DATABASE', '_HOSTNAME', '_DBNAME',
            '_SCHEMA', '_DRIVER', '_SERVER', '_URL', '_URI', '_DSN',
            '_HOST', '_PORT', '_USER', '_PASS', '_PWD', '_UID', '_DB', '_PATH', '_FILE'
        );
        foreach ($kv as $rawK => $rawV) {
            $k = trim((string) $rawK);
            $v = trim((string) $rawV);
            if ($k === '' || $v === '') continue;
            $up = strtoupper($k);

            if ($up === 'PGHOST' || $up === 'PGPORT' || $up === 'PGDATABASE' || $up === 'PGUSER' || $up === 'PGPASSWORD') {
                $fld = substr($up, 2);
                if (!isset($groups['PG'])) $groups['PG'] = array('__keys__' => array());
                if (!isset($groups['PG'][$fld])) $groups['PG'][$fld] = $v;
                $groups['PG']['__keys__'][] = $k;
                continue;
            }

            if ($looksLikeDbUrl($v)) {
                $matchedPfx = '';
                foreach (array('_JDBC_URL', '_CONNECTION_STRING', '_CONNSTR', '_URL', '_URI', '_DSN') as $us) {
                    if (substr($up, -strlen($us)) === $us && strlen($up) > strlen($us)) {
                        $matchedPfx = substr($up, 0, strlen($up) - strlen($us));
                        break;
                    }
                }
                if ($matchedPfx !== '') {
                    if (!isset($groups[$matchedPfx])) $groups[$matchedPfx] = array('__keys__' => array());
                    if (!isset($groups[$matchedPfx]['URL'])) $groups[$matchedPfx]['URL'] = $v;
                    $groups[$matchedPfx]['__keys__'][] = $k;
                } else {
                    $c = $newCandidate($sourceType, $detailPrefix . $k, $conf);
                    $c['name_hint'] = $k;
                    $c['url'] = $v;
                    $candidates[] = $c;
                }
                continue;
            }

            foreach ($suffixes as $suf) {
                $sl = strlen($suf);
                if (strlen($up) > $sl && substr($up, -$sl) === $suf) {
                    $pfx = substr($up, 0, strlen($up) - $sl);
                    $fld = substr($suf, 1);
                    if ($isKnownDbPrefix($pfx) || strpos($pfx, 'DB') !== false || strpos($pfx, 'SQL') !== false || strpos($pfx, 'PG') !== false || strpos($pfx, 'ORACLE') !== false) {
                        if (!isset($groups[$pfx])) $groups[$pfx] = array('__keys__' => array());
                        if (!isset($groups[$pfx][$fld])) $groups[$pfx][$fld] = $v;
                        $groups[$pfx]['__keys__'][] = $k;
                    }
                    break;
                }
            }
        }

        foreach ($groups as $pfx => $g) {
            if (count($candidates) >= $MAX_CANDIDATES) break;
            $url = isset($g['JDBC_URL']) ? $g['JDBC_URL'] : (isset($g['URL']) ? $g['URL'] : (isset($g['URI']) ? $g['URI'] : (isset($g['DSN']) ? $g['DSN'] : '')));
            $connStr = isset($g['CONNECTION_STRING']) ? $g['CONNECTION_STRING'] : (isset($g['CONNSTR']) ? $g['CONNSTR'] : '');
            $host = isset($g['HOST']) ? $g['HOST'] : (isset($g['HOSTNAME']) ? $g['HOSTNAME'] : (isset($g['SERVER']) ? $g['SERVER'] : ''));
            $port = isset($g['PORT']) ? $parsePort($g['PORT']) : 0;
            $db = isset($g['DATABASE']) ? $g['DATABASE'] : (isset($g['DB']) ? $g['DB'] : (isset($g['DBNAME']) ? $g['DBNAME'] : ''));
            $schema = isset($g['SCHEMA']) ? $g['SCHEMA'] : '';
            $path = isset($g['PATH']) ? $g['PATH'] : (isset($g['FILE']) ? $g['FILE'] : '');
            $user = isset($g['USERNAME']) ? $g['USERNAME'] : (isset($g['USER']) ? $g['USER'] : (isset($g['UID']) ? $g['UID'] : ''));
            $pass = isset($g['PASSWORD']) ? $g['PASSWORD'] : (isset($g['PASS']) ? $g['PASS'] : (isset($g['PWD']) ? $g['PWD'] : ''));
            $connType = isset($g['CONNECTION']) ? $g['CONNECTION'] : (isset($g['DRIVER']) ? $g['DRIVER'] : '');

            $pdoDsnEng = $detectPdoDsnEngine($connType);
            if ($pdoDsnEng !== '') {
                if ($connStr === '') $connStr = $connType;
                if ($url === '') $url = $connType;
            }

            $strong = ($url !== '') || ($connStr !== '') || ($path !== '') || ($host !== '' && ($isKnownDbPrefix($pfx) || $db !== '' || $user !== '' || $pass !== '' || $port > 0));
            if (!$strong) continue;

            $keysStr = implode(',', array_slice(array_unique($g['__keys__']), 0, 8));
            $c = $newCandidate($sourceType, $detailPrefix . ($keysStr !== '' ? $keysStr : ($pfx . '_*')), $conf);
            $c['name_hint'] = strtolower($pfx);
            $eng = $pdoDsnEng !== '' ? $pdoDsnEng : $normalizeEngine($connType);
            if ($eng === '') $eng = $inferEngineFromPrefix($pfx);
            if ($eng !== '') $c['engine'] = $eng;
            $c['url'] = $url;
            $c['connection_string'] = $connStr;
            $c['host'] = $host;
            $c['port'] = $port;
            $c['database'] = $db;
            $c['schema'] = $schema;
            $c['path'] = $path;
            $c['username'] = $user;
            $c['password'] = $pass;
            $candidates[] = $c;
        }
    };

    // 2. Environment variables ($_ENV, $_SERVER, getenv)
    try {
        $envKv = array();
        if ($canCall('getenv')) {
            $allEnv = @getenv();
            if (is_array($allEnv)) {
                foreach ($allEnv as $ek => $ev) {
                    if (is_scalar($ev) && (string) $ev !== '') {
                        $envKv[(string) $ek] = (string) $ev;
                    }
                }
            }
        }
        if (isset($_ENV) && is_array($_ENV)) {
            foreach ($_ENV as $ek => $ev) {
                if (is_scalar($ev) && (string) $ev !== '' && !isset($envKv[(string) $ek])) {
                    $envKv[(string) $ek] = (string) $ev;
                }
            }
        }
        if (isset($_SERVER) && is_array($_SERVER)) {
            foreach ($_SERVER as $sk => $sv) {
                if (is_scalar($sv) && (string) $sv !== '' && !isset($envKv[(string) $sk])) {
                    if (strpos((string) $sk, 'HTTP_') === 0) continue;
                    $envKv[(string) $sk] = (string) $sv;
                }
            }
        }
        // Fallback probe of common env keys on PHP 5.3-7.0 where getenv() with 0 args returns false
        if ($canCall('getenv')) {
            $probeKeys = array(
                'DATABASE_URL', 'DIRECT_URL', 'DB_CONNECTION', 'DB_HOST', 'DB_PORT', 'DB_DATABASE', 'DB_USERNAME', 'DB_PASSWORD',
                'MYSQL_URL', 'MYSQL_HOST', 'MYSQL_PORT', 'MYSQL_DATABASE', 'MYSQL_USER', 'MYSQL_PASSWORD',
                'POSTGRES_URL', 'POSTGRESQL_URL', 'PGHOST', 'PGPORT', 'PGDATABASE', 'PGUSER', 'PGPASSWORD',
                'SQLSERVER_URL', 'MSSQL_URL', 'ORACLE_URL', 'SQLITE_PATH'
            );
            foreach ($probeKeys as $pk) {
                if (!isset($envKv[$pk])) {
                    $gv = @getenv($pk);
                    if (is_string($gv) && $gv !== '') {
                        $envKv[$pk] = $gv;
                    }
                }
            }
        }
        $extractFromEnvMap($envKv, 'env_var', 'env:', 'high');
    } catch (Exception $ex) {
        $warnings[] = 'env inspection: ' . $ex->getMessage();
    }

    // 3. PHP ini_get defaults
    try {
        $iniHost = trim((string) @ini_get('mysqli.default_host'));
        $iniUser = trim((string) @ini_get('mysqli.default_user'));
        $iniPw = (string) @ini_get('mysqli.default_pw');
        $iniPort = $parsePort(@ini_get('mysqli.default_port'));
        if ($iniHost !== '' || $iniUser !== '' || $iniPw !== '') {
            $c = $newCandidate('framework_config', 'php.ini:mysqli.default_*', 'low');
            $c['engine'] = 'mysql';
            $c['name_hint'] = 'php.ini mysqli defaults';
            $c['host'] = $iniHost !== '' ? $iniHost : '127.0.0.1';
            $c['port'] = $iniPort > 0 ? $iniPort : 3306;
            $c['username'] = $iniUser;
            $c['password'] = $iniPw;
            $candidates[] = $c;
        }
    } catch (Exception $ex) {
        $warnings[] = 'ini_get inspection: ' . $ex->getMessage();
    }

    // Parsers for PHP framework config files (read-only regex/text parsing, never include/eval!)
    $parseDotEnv = function ($text, $filePath) use ($extractFromEnvMap, $unquote) {
        $kv = array();
        $lines = preg_split('/\r?\n/', $text);
        if (!is_array($lines)) return;
        foreach ($lines as $raw) {
            $line = trim($raw);
            if ($line === '' || $line[0] === '#') continue;
            if (strpos($line, 'export ') === 0) $line = trim(substr($line, 7));
            $eq = strpos($line, '=');
            if ($eq === false || $eq <= 0) continue;
            $k = trim(substr($line, 0, $eq));
            $v = $unquote(substr($line, $eq + 1));
            if ($k !== '' && $v !== '') $kv[$k] = $v;
        }
        $extractFromEnvMap($kv, 'config_file', $filePath . '#', 'high');
    };

    $parseWpConfig = function ($text, $filePath) use (&$candidates, $newCandidate, $parsePort) {
        $defs = array();
        if (preg_match_all('/define\s*\(\s*[\'"](DB_[A-Z0-9_]+)[\'"]\s*,\s*[\'"]([^\'"]*)[\'"]\s*\)/i', $text, $m, PREG_SET_ORDER)) {
            foreach ($m as $row) {
                $defs[strtoupper($row[1])] = $row[2];
            }
        }
        if (isset($defs['DB_HOST']) || isset($defs['DB_NAME'])) {
            $host = isset($defs['DB_HOST']) ? $defs['DB_HOST'] : 'localhost';
            $port = 3306;
            if (strpos($host, ':') !== false) {
                $hp = explode(':', $host, 2);
                $host = $hp[0];
                $parsedPort = $parsePort($hp[1]);
                if ($parsedPort > 0) $port = $parsedPort;
            }
            $c = $newCandidate('framework_config', $filePath, 'high');
            $c['engine'] = 'mysql';
            $c['name_hint'] = 'wordpress';
            $c['host'] = $host;
            $c['port'] = $port;
            $c['database'] = isset($defs['DB_NAME']) ? $defs['DB_NAME'] : '';
            $c['username'] = isset($defs['DB_USER']) ? $defs['DB_USER'] : '';
            $c['password'] = isset($defs['DB_PASSWORD']) ? $defs['DB_PASSWORD'] : '';
            $candidates[] = $c;
        }
    };

    $parsePhpDbArray = function ($text, $filePath) use (&$candidates, $newCandidate, $normalizeEngine, $parsePort) {
        $kv = array();
        $keys = array('driver', 'type', 'dbdriver', 'host', 'hostname', 'port', 'database', 'dbname', 'username', 'user', 'password', 'pass', 'pwd', 'dsn', 'url');
        foreach ($keys as $k) {
            if (preg_match('/[\'"]' . $k . '[\'"]\s*=>\s*[\'"]([^\'"]+)[\'"]/i', $text, $m)) {
                $kv[$k] = $m[1];
            } elseif (preg_match('/[\'"]' . $k . '[\'"]\s*=>\s*([0-9]+)/i', $text, $m2)) {
                $kv[$k] = $m2[1];
            }
        }
        $host = isset($kv['host']) ? $kv['host'] : (isset($kv['hostname']) ? $kv['hostname'] : '');
        $db = isset($kv['database']) ? $kv['database'] : (isset($kv['dbname']) ? $kv['dbname'] : '');
        $url = isset($kv['url']) ? $kv['url'] : (isset($kv['dsn']) ? $kv['dsn'] : '');
        if ($host === '' && $url === '' && $db === '') return;

        $c = $newCandidate('framework_config', $filePath, 'high');
        $engRaw = isset($kv['driver']) ? $kv['driver'] : (isset($kv['type']) ? $kv['type'] : (isset($kv['dbdriver']) ? $kv['dbdriver'] : ''));
        $c['engine'] = $normalizeEngine($engRaw);
        $c['name_hint'] = basename($filePath);
        $c['host'] = $host;
        $c['port'] = isset($kv['port']) ? $parsePort($kv['port']) : 0;
        $c['database'] = $db;
        $c['username'] = isset($kv['username']) ? $kv['username'] : (isset($kv['user']) ? $kv['user'] : '');
        $c['password'] = isset($kv['password']) ? $kv['password'] : (isset($kv['pass']) ? $kv['pass'] : (isset($kv['pwd']) ? $kv['pwd'] : ''));
        $c['url'] = $url;
        $candidates[] = $c;
    };

    $parseYamlDb = function ($text, $filePath) use (&$candidates, $newCandidate, $looksLikeDbUrl, $unquote, $parsePort) {
        $kv = array();
        $lines = preg_split('/\r?\n/', $text);
        if (!is_array($lines)) return;
        foreach ($lines as $raw) {
            $line = trim($raw);
            if ($line === '' || $line[0] === '#') continue;
            $col = strpos($line, ':');
            if ($col === false || $col <= 0) continue;
            $k = strtolower(trim(substr($line, 0, $col)));
            $v = $unquote(trim(substr($line, $col + 1)));
            if ($v === '' || $v[0] === '%' || $v[0] === '$') continue;
            $kv[$k] = $v;
        }
        $url = isset($kv['url']) ? $kv['url'] : (isset($kv['database_url']) ? $kv['database_url'] : '');
        $host = isset($kv['database_host']) ? $kv['database_host'] : (isset($kv['host']) ? $kv['host'] : '');
        if ($url === '' && $host === '') return;
        if ($url !== '' && !$looksLikeDbUrl($url) && $host === '') return;
        $c = $newCandidate('framework_config', $filePath, 'high');
        $c['name_hint'] = basename($filePath);
        $c['url'] = $url;
        $c['host'] = $host;
        $c['port'] = isset($kv['database_port']) ? $parsePort($kv['database_port']) : (isset($kv['port']) ? $parsePort($kv['port']) : 0);
        $c['database'] = isset($kv['database_name']) ? $kv['database_name'] : (isset($kv['dbname']) ? $kv['dbname'] : '');
        $c['username'] = isset($kv['database_user']) ? $kv['database_user'] : (isset($kv['user']) ? $kv['user'] : '');
        $c['password'] = isset($kv['database_password']) ? $kv['database_password'] : (isset($kv['password']) ? $kv['password'] : '');
        $candidates[] = $c;
    };

    $hasSqliteHeader = function ($path) {
        $fh = @fopen($path, 'rb');
        if (!$fh) return false;
        $hdr = @fread($fh, 18);
        @fclose($fh);
        if (!is_string($hdr) || strlen($hdr) < 18) return false;
        if (substr($hdr, 0, 15) !== 'SQLite format 3' || ord($hdr[15]) !== 0) return false;
        $pageSize = (ord($hdr[16]) << 8) | ord($hdr[17]);
        return $pageSize === 1 || ($pageSize >= 512 && ($pageSize & ($pageSize - 1)) === 0);
    };

    // 4. Filesystem scan (bounded, respecting roots)
    try {
        $scanRoots = array();
        if (count($roots) > 0) {
            foreach ($roots as $r) {
                if (@file_exists($r)) $scanRoots[] = $r;
            }
        } else {
            $cands = array();
            if (isset($_SERVER['DOCUMENT_ROOT']) && trim((string) $_SERVER['DOCUMENT_ROOT']) !== '') {
                $docRoot = trim((string) $_SERVER['DOCUMENT_ROOT']);
                $cands[] = $docRoot;
                $parent = @dirname($docRoot);
                if ($parent && $parent !== $docRoot && $parent !== '/' && @is_dir($parent)) {
                    $cands[] = $parent;
                }
            }
            $cwd = @getcwd();
            if (is_string($cwd) && $cwd !== '') {
                $cands[] = $cwd;
            }
            foreach ($cands as $d) {
                $rp = @realpath($d);
                $key = $rp !== false ? $rp : $d;
                if (@is_dir($key) && !in_array($key, $scanRoots, true)) {
                    $scanRoots[] = $key;
                }
            }
        }

        $scanned = 0;
        $visitedEntries = 0;
        $maxVisited = max($maxFiles * 16, 512);
        $visited = array();
        $inspectFile = function ($fp) use (
            &$scanned, &$candidates, $MAX_CONFIG_BYTES, $newCandidate, $hasSqliteHeader,
            $parseDotEnv, $parseWpConfig, $parsePhpDbArray, $parseYamlDb
        ) {
            $base = basename($fp);
            $low = strtolower($base);
            $normPath = str_replace('\\', '/', strtolower($fp));

            if (substr($low, -7) === '.sqlite' || substr($low, -8) === '.sqlite3' || substr($low, -3) === '.db') {
                if (!$hasSqliteHeader($fp)) return;
                $c = $newCandidate('local_db_file', $fp, 'high');
                $c['engine'] = 'sqlite';
                $c['name_hint'] = $base;
                $c['path'] = $fp;
                $candidates[] = $c;
                return;
            }

            $isEnv = ($low === '.env' || strpos($low, '.env.') === 0);
            $isWp = ($low === 'wp-config.php');
            $isPhpDb = ($low === 'database.php' || $low === 'db.php' || substr($normPath, -22) === '/sites/default/settings.php');
            $isYaml = ($low === 'doctrine.yaml' || $low === 'doctrine.yml' || $low === 'parameters.yml' || $low === 'parameters.yaml');
            if (!$isEnv && !$isWp && !$isPhpDb && !$isYaml) return;

            $sz = @filesize($fp);
            if ($sz === false || $sz <= 0 || $sz > $MAX_CONFIG_BYTES) return;
            $text = @file_get_contents($fp, false, null, 0, $MAX_CONFIG_BYTES);
            if (!is_string($text) || $text === '') return;
            $scanned++;

            if ($isEnv) $parseDotEnv($text, $fp);
            elseif ($isWp) $parseWpConfig($text, $fp);
            elseif ($isPhpDb) $parsePhpDbArray($text, $fp);
            elseif ($isYaml) $parseYamlDb($text, $fp);
        };

        $walkFs = function ($node, $depth) use (&$walkFs, &$scanned, &$visitedEntries, &$visited, &$candidates, $maxFiles, $maxVisited, $MAX_SCAN_DEPTH, $MAX_CANDIDATES, $inspectFile) {
            if ($scanned >= $maxFiles || $visitedEntries >= $maxVisited || count($candidates) >= $MAX_CANDIDATES) return;
            $visitedEntries++;
            if (@is_file($node)) {
                $inspectFile($node);
                return;
            }
            if (!@is_dir($node) || $depth > $MAX_SCAN_DEPTH) return;
            $rp = @realpath($node);
            $key = $rp !== false ? $rp : $node;
            if (isset($visited[$key])) return;
            $visited[$key] = true;

            $dname = strtolower(basename($key));
            if ($depth > 0 && ($dname === '.git' || $dname === 'vendor' || $dname === 'node_modules' || $dname === 'cache' || $dname === 'logs')) {
                return;
            }

            $entries = @scandir($key);
            if (!is_array($entries)) return;
            foreach ($entries as $ent) {
                if ($scanned >= $maxFiles || $visitedEntries >= $maxVisited || count($candidates) >= $MAX_CANDIDATES) break;
                if ($ent === '.' || $ent === '..') continue;
                $child = $key . DIRECTORY_SEPARATOR . $ent;
                if (@is_link($child)) {
                    $visitedEntries++;
                    continue;
                }
                if (@is_file($child)) {
                    $visitedEntries++;
                    $inspectFile($child);
                } elseif (@is_dir($child) && $depth < $MAX_SCAN_DEPTH) {
                    $walkFs($child, $depth + 1);
                } else {
                    $visitedEntries++;
                }
            }
        };

        foreach ($scanRoots as $sr) {
            if ($scanned >= $maxFiles || $visitedEntries >= $maxVisited || count($candidates) >= $MAX_CANDIDATES) break;
            $walkFs($sr, 0);
        }
    } catch (Exception $ex) {
        $warnings[] = 'filesystem inspection: ' . $ex->getMessage();
    }

    // 5. Enrich, filter by roots, deduplicate
    $finalCandidates = array();
    $seenKeys = array();
    foreach ($candidates as $c) {
        if (count($finalCandidates) >= $MAX_CANDIDATES) break;
        if ($c['url'] !== '') {
            $pdoEng = $detectPdoDsnEngine($c['url']);
            if ($pdoEng !== '' && strpos($c['url'], '://') === false) {
                if ($c['engine'] === '') $c['engine'] = $pdoEng;
                if ($c['connection_string'] === '') $c['connection_string'] = $c['url'];
                $colonPos = strpos($c['url'], ':');
                $dsnBody = $colonPos !== false ? substr($c['url'], $colonPos + 1) : '';
                if ($pdoEng === 'sqlite') {
                    if ($c['path'] === '' && $dsnBody !== '') $c['path'] = $dsnBody;
                } else {
                    foreach (explode(';', $dsnBody) as $seg) {
                        $eq = strpos($seg, '=');
                        if ($eq === false || $eq <= 0) continue;
                        $dk = strtolower(trim(substr($seg, 0, $eq)));
                        $dv = trim(substr($seg, $eq + 1));
                        if ($dv === '') continue;
                        if (($dk === 'host' || $dk === 'server') && $c['host'] === '') $c['host'] = $dv;
                        elseif ($dk === 'port' && $c['port'] <= 0) $c['port'] = $parsePort($dv);
                        elseif (($dk === 'dbname' || $dk === 'database') && $c['database'] === '') $c['database'] = $dv;
                        elseif (($dk === 'user' || $dk === 'uid') && $c['username'] === '') $c['username'] = $dv;
                        elseif (($dk === 'password' || $dk === 'pwd') && $c['password'] === '') $c['password'] = $dv;
                    }
                }
            } else {
                $parsed = @parse_url($c['url']);
                if (is_array($parsed)) {
                    if ($c['engine'] === '' && isset($parsed['scheme'])) {
                        $c['engine'] = $normalizeEngine($parsed['scheme']);
                    }
                    if ($c['host'] === '' && isset($parsed['host'])) $c['host'] = (string) $parsed['host'];
                    if ($c['port'] <= 0 && isset($parsed['port'])) $c['port'] = $parsePort($parsed['port']);
                    if ($c['username'] === '' && isset($parsed['user'])) $c['username'] = rawurldecode((string) $parsed['user']);
                    if ($c['password'] === '' && isset($parsed['pass'])) $c['password'] = rawurldecode((string) $parsed['pass']);
                    if (isset($parsed['path']) && $parsed['path'] !== '') {
                        if ($c['engine'] === 'sqlite') {
                            if ($c['path'] === '') $c['path'] = (string) $parsed['path'];
                        } elseif ($c['database'] === '') {
                            $c['database'] = ltrim((string) $parsed['path'], '/');
                        }
                    }
                }
            }
        }
        $c['port'] = $parsePort($c['port']);
        if ($c['engine'] === '') $c['engine'] = 'generic';

        if (count($roots) > 0) {
            if ($c['path'] !== '' && !$isPathUnderRoots($c['path'])) continue;
            if ($c['source_type'] === 'local_db_file' || $c['source_type'] === 'config_file' ||
                ($c['source_type'] === 'framework_config' && strpos($c['source_detail'], 'php.ini:') !== 0)) {
                $hashPos = strpos($c['source_detail'], '#');
                $fpart = $hashPos !== false ? substr($c['source_detail'], 0, $hashPos) : $c['source_detail'];
                if (!$isPathUnderRoots($fpart)) continue;
            }
        }

        $dkey = $c['engine'] . '|' . $c['url'] . '|' . $c['host'] . '|' . $c['port'] . '|' . $c['database'] . '|' . $c['path'] . '|' . $c['username'] . '|' . $c['source_type'];
        if (isset($seenKeys[$dkey])) continue;
        $seenKeys[$dkey] = true;
        $finalCandidates[] = $c;
    }

    return $packResult(array(
        'kind' => 'site_db_inspection',
        'runtime' => array(
            'language' => 'php',
            'version' => PHP_VERSION,
            'os' => PHP_OS,
        ),
        'candidates' => $finalCandidates,
        'available_drivers' => $availableDrivers,
        'warnings' => $warnings,
        'elapsed_ms' => (int) round((microtime(true) - $t0) * 1000),
    ));
};
