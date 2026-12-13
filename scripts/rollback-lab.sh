#!/usr/bin/env bash
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
RUNTIME="$ROOT/lab/runtime"

echo "==> Removing deployed management scripts from all 4 runtimes"
rm -f "$RUNTIME/php/web/noone.php"
rm -f "$RUNTIME/java/web/noone.jsp"
rm -f "$RUNTIME/node/deploy/noone-middleware.js"
rm -f "$RUNTIME/dotnet/deploy/NoOneMiddleware.dll" "$RUNTIME/dotnet/deploy/NoOneMiddleware.cs"

echo "==> Verifying normal business pages remain intact after rollback"
curl -sf http://127.0.0.1:28081/ | grep -q '"business_ok":true'
curl -sf http://127.0.0.1:28082/ | grep -q '"business_ok":true'
curl -sf http://127.0.0.1:28084/ | grep -q '"business_ok":true'
curl -sf http://127.0.0.1:28085/ | grep -q '"business_ok":true'
echo "Rollback complete and all 4 baseline business pages verified!"
