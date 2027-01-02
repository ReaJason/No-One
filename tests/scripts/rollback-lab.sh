#!/usr/bin/env bash
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/../.." && pwd)"
# Locked runners set this for their descendant scripts only.
if [[ "${NOONE_LAB_LOCK_HELD:-0}" != "1" ]]; then
  export NOONE_LAB_LOCK_HELD=1
  exec python3 -I "$ROOT/tests/scripts/with_lab_lock.py" -- "$0" "$@"
fi
RUNTIME="$ROOT/tests/lab/runtime"

echo "==> Removing deployed management scripts from all runtimes"
rm -f "$RUNTIME/php/web/noone.php" "$RUNTIME/php/web/noone-prepend.php"
rm -f "$RUNTIME/java/web/noone.jsp" "$RUNTIME/java/web/noone.jspx"
rm -f "$RUNTIME/node/deploy/noone-middleware.js"
rm -f "$RUNTIME/dotnet/deploy/NoOneMiddleware.dll" "$RUNTIME/dotnet/deploy/NoOneMiddleware.cs"
rm -f "$RUNTIME/java8/web/noone.jsp" "$RUNTIME/java8/web/noone.jspx"
rm -f "$RUNTIME/node-esm/deploy/noone-middleware.mjs"
rm -f "$RUNTIME/linux-audit/web/noone.jsp" "$RUNTIME/linux-audit/web/noone.jspx"
rm -f "$RUNTIME/internal-php/web/noone.php"

echo "==> Verifying normal business pages remain intact after rollback"
LAB_PUBLIC_HOST="${NOONE_LAB_PUBLIC_HOST:-127.0.0.1}"
check_business_ok() {
  local body
  body="$(curl "$@")"
  grep -q '"business_ok":true' <<<"$body"
}
check_business_ok -sf "http://${LAB_PUBLIC_HOST}:28081/"
check_business_ok -sf "http://${LAB_PUBLIC_HOST}:28082/"
check_business_ok -sf "http://${LAB_PUBLIC_HOST}:28084/"
check_business_ok -sf "http://${LAB_PUBLIC_HOST}:28085/"
if curl -sf "http://${LAB_PUBLIC_HOST}:28086/__lab_reload" >/dev/null 2>&1; then
  check_business_ok -sf "http://${LAB_PUBLIC_HOST}:28083/"
  check_business_ok -sf "http://${LAB_PUBLIC_HOST}:28086/"
  check_business_ok -sf "http://${LAB_PUBLIC_HOST}:28087/"
fi
echo "Rollback complete and baseline business pages verified!"
