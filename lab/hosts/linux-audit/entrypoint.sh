#!/bin/sh
set -eu

python3 /opt/audit/mock_k8s_api.py &
exec catalina.sh run
