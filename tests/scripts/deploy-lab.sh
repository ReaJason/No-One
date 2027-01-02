#!/usr/bin/env bash
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/../.." && pwd)"
TIER0=0
MODE="full"

for arg in "$@"; do
  case "$arg" in
    --tier0)
      TIER0=1
      ;;
    --up-only|full)
      MODE="$arg"
      ;;
    *)
      echo "Unsupported argument: $arg" >&2
      exit 2
      ;;
  esac
done

echo "==> 1. Generating lab TLS certificates"
chmod +x "$ROOT/tests/lab/certs/gen-certs.sh" "$ROOT/tests/scripts/seed-sandbox.sh" "$ROOT/tests/scripts/rollback-lab.sh" "$ROOT/tests/scripts/prepare-tier0-assets.sh" 2>/dev/null || true
"$ROOT/tests/lab/certs/gen-certs.sh"

echo "==> 2. Publishing ASP.NET Core 8 lab host"
publish_dotnet_docker() {
  docker run --rm \
    -v noone-dotnet-nuget-cache:/root/.nuget/packages \
    -v "$ROOT/tests/lab/hosts/dotnet:/src" \
    -w /src \
    mcr.microsoft.com/dotnet/sdk:8.0-alpine \
    dotnet publish NoOneLabHost.csproj -c Release -o /src/publish --nologo -v quiet
}
if [[ "${NOONE_DOTNET_USE_DOCKER:-0}" != "1" ]] && command -v dotnet >/dev/null 2>&1; then
  if ! dotnet publish "$ROOT/tests/lab/hosts/dotnet/NoOneLabHost.csproj" -c Release -o "$ROOT/tests/lab/hosts/dotnet/publish" --nologo -v quiet; then
    echo "==> Host dotnet publish failed; falling back to mcr.microsoft.com/dotnet/sdk:8.0-alpine"
    publish_dotnet_docker
  fi
else
  publish_dotnet_docker
fi

if [[ "$TIER0" -eq 1 ]]; then
  echo "==> 2b. Staging Tier 0 JDBC/ADO.NET driver artifacts"
  "$ROOT/tests/scripts/prepare-tier0-assets.sh"
fi

echo "==> 3. Seeding runtime sandboxes and baseline business apps"
if [[ "$TIER0" -eq 1 ]]; then
  "$ROOT/tests/scripts/seed-sandbox.sh" --tier0
else
  "$ROOT/tests/scripts/seed-sandbox.sh"
fi

echo "==> 4. Starting Docker Compose lab (tier0=$TIER0)"
if [[ "$TIER0" -eq 1 ]]; then
  docker compose -f "$ROOT/tests/lab/compose.yaml" --profile tier0 up -d --build --wait
else
  docker compose -f "$ROOT/tests/lab/compose.yaml" up -d --build --wait
fi

echo "==> 5. Verifying normal business pages (baseline before script deployment)"
LAB_PUBLIC_HOST="${NOONE_LAB_PUBLIC_HOST:-127.0.0.1}"
check_business_ok() {
  local body
  body="$(curl "$@")"
  grep -q '"business_ok":true' <<<"$body"
}
check_business_ok -sf "http://${LAB_PUBLIC_HOST}:28081/"
check_business_ok -sf "http://${LAB_PUBLIC_HOST}:28082/"
check_business_ok -sfk "https://${LAB_PUBLIC_HOST}:28442/"
check_business_ok -sf "http://${LAB_PUBLIC_HOST}:28084/"
check_business_ok -sf "http://${LAB_PUBLIC_HOST}:28085/"
check_business_ok -sf "http://${LAB_PUBLIC_HOST}:28085/mvc/hello"
check_business_ok -sfk "https://${LAB_PUBLIC_HOST}:28445/"

if [[ "$TIER0" -eq 1 ]]; then
  check_business_ok -sf "http://${LAB_PUBLIC_HOST}:28083/"
  check_business_ok -sfk "https://${LAB_PUBLIC_HOST}:28444/"
  check_business_ok -sf "http://${LAB_PUBLIC_HOST}:28086/"
  check_business_ok -sf "http://${LAB_PUBLIC_HOST}:28087/"
  check_business_ok -sf --cacert "$ROOT/tests/lab/certs/generated/ca.crt" \
    --cert "$ROOT/tests/lab/certs/generated/client.crt" \
    --key "$ROOT/tests/lab/certs/generated/client.key" \
    "https://${LAB_PUBLIC_HOST}:28446/"
  check_business_ok -sf "http://${LAB_PUBLIC_HOST}:28091/"
  echo "All Tier 0 containers healthy and serving baseline business pages!"
else
  echo "All 4 runtime containers healthy and serving baseline business pages!"
fi

if [[ "$MODE" == "--up-only" ]]; then
  exit 0
fi

echo "==> 6. Building NoOne desktop binary and React frontend"
mkdir -p "$ROOT/build/bin"
(cd "$ROOT" && CGO_ENABLED=0 go build -o "$ROOT/build/bin/noone-desktop" ./cmd/noone-desktop)
(cd "$ROOT/frontend" && pnpm build)

echo "==> 7. Lab ready! Start NoOne Desktop with:"
echo "    $ROOT/build/bin/noone-desktop -headless -workspace /tmp/noone-lab-ws -static-dir $ROOT/frontend/dist"
