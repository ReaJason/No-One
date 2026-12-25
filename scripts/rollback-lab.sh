#!/usr/bin/env bash
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
# Locked runners set this for their descendant scripts only.
if [[ "${NOONE_LAB_LOCK_HELD:-0}" != "1" ]]; then
  export NOONE_LAB_LOCK_HELD=1
  exec python3 -I "$ROOT/scripts/with_lab_lock.py" -- "$0" "$@"
fi
RUNTIME="$ROOT/lab/runtime"

echo "==> Removing deployed management scripts from all 4 runtimes"
rm -f "$RUNTIME/php/web/noone.php"
rm -f "$RUNTIME/java/web/noone.jsp" "$RUNTIME/java/web/noone.jspx"
rm -f "$RUNTIME/node/deploy/noone-middleware.js"
rm -f "$RUNTIME/dotnet/deploy/NoOneMiddleware.dll" "$RUNTIME/dotnet/deploy/NoOneMiddleware.cs"

echo "==> Verifying normal business pages remain intact after rollback"
check_business_ok() {
  local body
  body="$(curl "$@")"
  grep -q '"business_ok":true' <<<"$body"
}
check_business_ok -sf http://127.0.0.1:28081/
check_business_ok -sf http://127.0.0.1:28082/
check_business_ok -sf http://127.0.0.1:28084/
check_business_ok -sf http://127.0.0.1:28085/
echo "Rollback complete and all 4 baseline business pages verified!"
