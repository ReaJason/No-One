<?php
header('Content-Type: application/json; charset=UTF-8');
echo json_encode(array(
    'service' => getenv('SERVICE_NAME') ?: 'lab-php-fpm',
    'business_ok' => true,
    'method' => isset($_SERVER['REQUEST_METHOD']) ? $_SERVER['REQUEST_METHOD'] : 'GET',
    'sapi' => PHP_SAPI,
));
