#!/usr/bin/env bash
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
MODE="${1:-full}"

echo "==> 1. Generating lab TLS certificates"
chmod +x "$ROOT/lab/certs/gen-certs.sh" "$ROOT/scripts/seed-sandbox.sh" "$ROOT/scripts/rollback-lab.sh" 2>/dev/null || true
"$ROOT/lab/certs/gen-certs.sh"

echo "==> 2. Publishing ASP.NET Core 8 lab host"
if command -v dotnet >/dev/null 2>&1; then
  dotnet publish "$ROOT/lab/hosts/dotnet/NoOneLabHost.csproj" -c Release -o "$ROOT/lab/hosts/dotnet/publish" --nologo -v quiet
else
  docker run --rm \
    -v noone-dotnet-nuget-cache:/root/.nuget/packages \
    -v "$ROOT/lab/hosts/dotnet:/src" \
    -w /src \
    mcr.microsoft.com/dotnet/sdk:8.0-alpine \
    dotnet publish NoOneLabHost.csproj -c Release -o /src/publish --nologo -v quiet
fi

echo "==> 3. Seeding 4-runtime sandboxes and baseline business apps"
"$ROOT/scripts/seed-sandbox.sh"

echo "==> 4. Starting Docker Compose 4-runtime lab"
docker compose -f "$ROOT/lab/compose.yaml" up -d --wait

echo "==> 5. Verifying normal business pages (baseline before script deployment)"
curl -sf http://127.0.0.1:28081/ | grep -q '"business_ok":true'
curl -sf http://127.0.0.1:28082/ | grep -q '"business_ok":true'
curl -sfk https://127.0.0.1:28442/ | grep -q '"business_ok":true'
curl -sf http://127.0.0.1:28084/ | grep -q '"business_ok":true'
curl -sf http://127.0.0.1:28085/ | grep -q '"business_ok":true'
curl -sfk https://127.0.0.1:28445/ | grep -q '"business_ok":true'
echo "All 4 runtime containers healthy and serving baseline business pages!"

if [[ "$MODE" == "--up-only" ]]; then
  exit 0
fi

echo "==> 6. Building NoOne desktop binary and React frontend"
(cd "$ROOT" && CGO_ENABLED=0 go build -o "$ROOT/bin/noone-desktop" ./cmd/noone-desktop)
(cd "$ROOT/frontend" && pnpm build)

echo "==> 7. Lab ready! Start NoOne Desktop with:"
echo "    $ROOT/bin/noone-desktop -headless -workspace /tmp/noone-lab-ws -static-dir $ROOT/frontend/dist"
