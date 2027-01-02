#!/bin/sh
set -eu

python3 /opt/internal/services.py &
exec php -S 0.0.0.0:8080 -t /var/www/html
