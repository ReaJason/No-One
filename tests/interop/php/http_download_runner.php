<?php

$pluginPath = $argv[1];
$plugin = require $pluginPath;

function http_download_runner_b64($value)
{
    return base64_encode((string) $value);
}

function http_download_runner_value($value)
{
    if (is_array($value)) {
        return json_encode($value);
    }
    if (is_bool($value)) {
        return $value ? '1' : '0';
    }
    return (string) $value;
}

while (($line = fgets(STDIN)) !== false) {
    $line = rtrim($line, "\r\n");
    if ($line === 'CLOSE') {
        try {
            $plugin('close', array());
            echo "RESULT\tok=" . http_download_runner_b64('1') . "\n";
        } catch (Exception $e) {
            echo "RUNNER_ERROR\tmessage=" . http_download_runner_b64($e->getMessage()) . "\n";
        }
        flush();
        continue;
    }
    if (strpos($line, "RUN\t") !== 0) {
        continue;
    }
    try {
        $parts = explode("\t", $line);
        $args = array();
        for ($i = 1; $i < count($parts); $i++) {
            $colon = strpos($parts[$i], ':');
            if ($colon === false) {
                continue;
            }
            $key = base64_decode(substr($parts[$i], 0, $colon));
            $val = base64_decode(substr($parts[$i], $colon + 1));
            $args[$key] = $val;
        }
        $result = $plugin('exec', $args);
        $row = 'RESULT';
        if (is_array($result)) {
            foreach ($result as $key => $value) {
                $row .= "\t" . http_download_runner_b64($key) . ':' . http_download_runner_b64(http_download_runner_value($value));
            }
        }
        echo $row . "\n";
    } catch (Exception $e) {
        echo "RUNNER_ERROR\tmessage=" . http_download_runner_b64($e->getMessage()) . "\n";
    }
    flush();
}
