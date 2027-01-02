#!/usr/bin/env bash
set -euo pipefail

# Build macOS NoOne.app and DMG (optional ZIP via --zip) with platform-matching javagen/
# injected into NoOne.app/Contents/Resources/javagen/, signed and notarized when credentials
# are configured, and verified.
#
# Usage:
#   ./scripts/build-macos.sh [options]
#
# Options:
#   --arch <csv>          Target macOS arch(s): arm64, amd64, or arm64,amd64 (default: host arch)
#   --sign <identity>     codesign identity (default: MACOS_SIGN_IDENTITY or "-" for ad-hoc)
#   --version <ver>       App/DMG version (default: version in mygo.json)
#   --out-dir <dir>       Output root directory (default: build)
#   --javagen-dir <dir>   Staged javagen payload directory (default: build/javagen)
#   --jre-root <dir>      Root of per-platform JREs <root>/<platform>/jre (default: build/jre)
#   --build-jre           Run ./scripts/build-jre.sh for target darwin arch(s) before building
#   --fetch-jmods         Pass --fetch-jmods when --build-jre is enabled
#   --skip-dmg            Pass -skip-dmg to mygo build and skip DMG verification/notarization
#   --zip                 Also create and verify the macOS app ZIP archive (omitted by default)
#   --skip-zip            Skip creating and verifying the macOS app ZIP (default)
#   --skip-build-command  Pass -skip-build-command to mygo build
#   --skip-notarize       Skip Apple notarization and stapling even when credentials exist
#   --without-jre         Bundle javagen payload without jre/ (output suffix -no-jre; uses host JDK 8+)
#   --without-javagen     Build macOS bundle without javagen/ (BuiltinProvider-only opt-in)
#   -h, --help            Show this help
#
# Notarization credentials:
#   API key:  APPLE_API_KEY_PATH (.p8 path) or APPLE_API_KEY_P8 (raw PEM or base64), plus
#             APPLE_API_KEY_ID and APPLE_API_ISSUER
#   Apple ID: APPLE_ID, APPLE_APP_SPECIFIC_PASSWORD, and APPLE_TEAM_ID

ROOT="$(cd "$(dirname "$0")/../.." && pwd)"
# shellcheck source=packaging/scripts/lib/packaging.sh
source "$ROOT/packaging/scripts/lib/packaging.sh"
APP_NAME="$(read_mygo_string_field "$ROOT" name "NoOne")"
APP_SLUG="$(read_mygo_string_field "$ROOT" slug "noone")"
APP_IDENTIFIER="$(read_mygo_string_field "$ROOT" identifier "io.noone.desktop")"

usage() {
  sed -n '/^# Usage:/,/^#   -h, --help/p' "$0" | sed 's/^# \{0,1\}//'
}

if [[ "$(uname -s)" != "Darwin" ]]; then
  echo "packaging/scripts/build-macos.sh must run on macOS (requires codesign and hdiutil)." >&2
  exit 1
fi

HOST_PLATFORM="$(detect_host_platform)"
HOST_ARCH="${HOST_PLATFORM#*-}"

ARCHS_CSV="$HOST_ARCH"
SIGN_IDENTITY="${MACOS_SIGN_IDENTITY:--}"
VERSION="${RELEASE_VERSION:-$(read_mygo_version "$ROOT")}"
OUT_DIR="$ROOT/build"
JAVAGEN_DIR="$ROOT/build/javagen"
JRE_ROOT="$ROOT/build/jre"
BUILD_JRE=0
FETCH_JMODS=0
SKIP_DMG=0
SKIP_ZIP=1
SKIP_BUILD_COMMAND=0
SKIP_NOTARIZE=0
WITHOUT_JRE=0
WITHOUT_JAVAGEN=0

while [[ $# -gt 0 ]]; do
  case "$1" in
    --arch|--archs)
      ARCHS_CSV="${2:?Missing value for $1}"
      shift 2
      ;;
    --sign)
      SIGN_IDENTITY="${2:?Missing value for $1}"
      shift 2
      ;;
    --version)
      VERSION="${2:?Missing value for $1}"
      shift 2
      ;;
    --out-dir|-o)
      OUT_DIR="${2:?Missing value for $1}"
      shift 2
      ;;
    --javagen-dir)
      JAVAGEN_DIR="${2:?Missing value for $1}"
      shift 2
      ;;
    --jre-root)
      JRE_ROOT="${2:?Missing value for $1}"
      shift 2
      ;;
    --build-jre)
      BUILD_JRE=1
      shift
      ;;
    --fetch-jmods)
      FETCH_JMODS=1
      shift
      ;;
    --skip-dmg)
      SKIP_DMG=1
      shift
      ;;
    --zip)
      SKIP_ZIP=0
      shift
      ;;
    --skip-zip)
      SKIP_ZIP=1
      shift
      ;;
    --skip-build-command)
      SKIP_BUILD_COMMAND=1
      shift
      ;;
    --skip-notarize)
      SKIP_NOTARIZE=1
      shift
      ;;
    --without-jre)
      WITHOUT_JRE=1
      shift
      ;;
    --without-javagen)
      WITHOUT_JAVAGEN=1
      shift
      ;;
    -h|--help)
      usage
      exit 0
      ;;
    *)
      echo "Unknown option: $1" >&2
      usage >&2
      exit 1
      ;;
  esac
done

validate_release_version "$VERSION"

ARCHS=()
PLATFORMS=()
MYGO_PLATFORMS=()
IFS=',' read -r -a RAW_ARCHS <<< "$ARCHS_CSV"
for raw_a in "${RAW_ARCHS[@]}"; do
  raw_a="$(printf '%s' "$raw_a" | sed -e 's/^[[:space:]]*//' -e 's/[[:space:]]*$//' | tr '[:upper:]' '[:lower:]')"
  if [[ -z "$raw_a" ]]; then
    continue
  fi
  case "$raw_a" in
    arm64|amd64)
      ARCHS+=("$raw_a")
      PLATFORMS+=("darwin-${raw_a}")
      MYGO_PLATFORMS+=("darwin/${raw_a}")
      ;;
    *)
      echo "Unsupported macOS arch: '$raw_a' (expected arm64 or amd64)." >&2
      exit 1
      ;;
  esac
done

if [[ "${#ARCHS[@]}" -eq 0 ]]; then
  echo "No target macOS architectures specified." >&2
  exit 1
fi
if [[ "$WITHOUT_JRE" == "1" && "$WITHOUT_JAVAGEN" == "1" ]]; then
  echo "--without-jre and --without-javagen are mutually exclusive." >&2
  exit 1
fi

STAGED_RES_DIRS=()
STAGED_RES_FILES=()
TEMP_AUTH_KEY=""
TEMP_NOTARY_DIR=""
cleanup() {
  local d f parent
  for f in "${STAGED_RES_FILES[@]+"${STAGED_RES_FILES[@]}"}"; do
    if [[ -n "$f" && -f "$f" ]]; then
      rm -f "$f"
    fi
  done
  for d in "${STAGED_RES_DIRS[@]+"${STAGED_RES_DIRS[@]}"}"; do
    if [[ -n "$d" && -d "$d" ]]; then
      rm -rf "$d"
      parent="$(dirname "$d")"
      rmdir "$parent" 2>/dev/null || true
    fi
  done
  if [[ -n "$TEMP_AUTH_KEY" ]]; then
    rm -f "$TEMP_AUTH_KEY"
  fi
  if [[ -n "$TEMP_NOTARY_DIR" ]]; then
    rm -rf "$TEMP_NOTARY_DIR"
  fi
  rmdir "$ROOT/resources" 2>/dev/null || true
}
trap cleanup EXIT

NOTARY_AUTH=()
NOTARIZE_ENABLED=0

prepare_notarization() {
  local key_path api_present apple_present
  api_present=0
  if [[ -n "${APPLE_API_KEY_PATH:-}" || -n "${APPLE_API_KEY_P8:-}" || -n "${APPLE_API_KEY_ID:-}" || -n "${APPLE_API_ISSUER:-}" ]]; then
    api_present=1
  fi
  apple_present=0
  if [[ -n "${APPLE_ID:-}" || -n "${APPLE_APP_SPECIFIC_PASSWORD:-}" || -n "${APPLE_TEAM_ID:-}" ]]; then
    apple_present=1
  fi

  if [[ "$api_present" == "1" ]]; then
    if [[ -z "${APPLE_API_KEY_ID:-}" || -z "${APPLE_API_ISSUER:-}" ]]; then
      echo "API key notarization requires APPLE_API_KEY_ID and APPLE_API_ISSUER" >&2
      return 1
    fi
    if [[ -n "${APPLE_API_KEY_PATH:-}" ]]; then
      key_path="$APPLE_API_KEY_PATH"
      if [[ ! -r "$key_path" ]]; then
        echo "APPLE_API_KEY_PATH is not readable: $key_path" >&2
        return 1
      fi
    else
      if [[ -z "${APPLE_API_KEY_P8:-}" ]]; then
        echo "API key notarization requires APPLE_API_KEY_PATH or APPLE_API_KEY_P8" >&2
        return 1
      fi
      key_path="$(mktemp "${TMPDIR:-/tmp}/noone-notary-key-XXXXXX")"
      TEMP_AUTH_KEY="$key_path"
      if [[ "$APPLE_API_KEY_P8" == *"BEGIN "* ]]; then
        printf '%s\n' "$APPLE_API_KEY_P8" > "$key_path"
      else
        if ! printf '%s' "$APPLE_API_KEY_P8" | python3 -I -c 'import base64,sys; data=b"".join(sys.stdin.buffer.read().split()); open(sys.argv[1],"wb").write(base64.b64decode(data + b"=" * (-len(data) % 4), validate=True))' "$key_path" 2>/dev/null; then
          echo "APPLE_API_KEY_P8 is neither a PEM key nor valid base64" >&2
          return 1
        fi
      fi
      chmod 600 "$key_path"
      if [[ ! -s "$key_path" ]]; then
        echo "Prepared Apple API key file is empty" >&2
        return 1
      fi
    fi
    NOTARY_AUTH=(--key "$key_path" --key-id "$APPLE_API_KEY_ID" --issuer "$APPLE_API_ISSUER")
    NOTARIZE_ENABLED=1
    return 0
  fi

  if [[ "$apple_present" == "1" ]]; then
    if [[ -z "${APPLE_ID:-}" || -z "${APPLE_APP_SPECIFIC_PASSWORD:-}" || -z "${APPLE_TEAM_ID:-}" ]]; then
      echo "Apple ID notarization requires APPLE_ID, APPLE_APP_SPECIFIC_PASSWORD, and APPLE_TEAM_ID" >&2
      return 1
    fi
    NOTARY_AUTH=(--apple-id "$APPLE_ID" --password "$APPLE_APP_SPECIFIC_PASSWORD" --team-id "$APPLE_TEAM_ID")
    NOTARIZE_ENABLED=1
    return 0
  fi

  echo "==> WARNING: Apple notarization credentials are not configured; shipping signed but unnotarized artifacts"
  NOTARIZE_ENABLED=0
  return 0
}

notarize_target() {
  local target="$1" output id status
  echo "  -> Submitting $target to Apple notary service"
  if ! output="$(xcrun notarytool submit "$target" "${NOTARY_AUTH[@]}" --wait --timeout 30m --output-format json)"; then
    echo "Apple notarization submission failed for $target" >&2
    return 1
  fi
  printf '%s\n' "$output"
  id="$(printf '%s' "$output" | python3 -I -c 'import json,sys; print(json.load(sys.stdin).get("id",""))' 2>/dev/null || true)"
  status="$(printf '%s' "$output" | python3 -I -c 'import json,sys; print(json.load(sys.stdin).get("status",""))' 2>/dev/null || true)"
  if [[ "$status" != "Accepted" ]]; then
    if [[ -n "$id" ]]; then
      xcrun notarytool log "$id" "${NOTARY_AUTH[@]}" || true
    fi
    echo "Apple notarization finished with status: ${status:-unknown} for $target" >&2
    return 1
  fi
  echo "  -> Apple notarization accepted: $target"
}

notarize_app_bundle() {
  local app_dir="$1" zip_path
  TEMP_NOTARY_DIR="$(mktemp -d "${TMPDIR:-/tmp}/noone-notarize-XXXXXX")"
  zip_path="$TEMP_NOTARY_DIR/$(basename "$app_dir").zip"
  ditto -c -k --keepParent "$app_dir" "$zip_path"
  notarize_target "$zip_path"
  rm -rf "$TEMP_NOTARY_DIR"
  TEMP_NOTARY_DIR=""
}

staple_with_retry() {
  local target="$1" attempt
  for attempt in 1 2 3 4 5; do
    if xcrun stapler staple "$target"; then
      return 0
    fi
    echo "  -> staple $target failed (try $attempt), retrying in $((attempt * 20))s"
    sleep $((attempt * 20))
  done
  echo "WARNING: $target is notarized but unstapled (Apple ticket service stayed unreachable)" >&2
  return 1
}

if [[ "$SKIP_NOTARIZE" == "1" ]]; then
  echo "==> Notarization skipped (--skip-notarize)"
elif [[ "$SIGN_IDENTITY" == "-" ]]; then
  echo "==> Ad-hoc signing selected; skipping Apple notarization"
else
  prepare_notarization
fi

if [[ -f "$ROOT/packaging/THIRD_PARTY_NOTICES" ]]; then
  mkdir -p "$ROOT/resources"
  cp -p "$ROOT/packaging/THIRD_PARTY_NOTICES" "$ROOT/resources/THIRD_PARTY_NOTICES"
  STAGED_RES_FILES+=("$ROOT/resources/THIRD_PARTY_NOTICES")
fi

VARIANT_SUFFIX=""
BUILD_OUT_DIR="$OUT_DIR"
if [[ "$WITHOUT_JRE" == "1" ]]; then
  VARIANT_SUFFIX="-no-jre"
  BUILD_OUT_DIR="$OUT_DIR/no-jre"
fi

if [[ "$WITHOUT_JAVAGEN" == "1" ]]; then
  echo "==> WARNING: --without-javagen enabled; NoOne.app will only support BuiltinProvider"
elif [[ "$WITHOUT_JRE" == "1" ]]; then
  echo "==> 1. Verifying javagen payload (--without-jre lightweight variant)"
  verify_javagen_payload "$JAVAGEN_DIR"

  echo "==> 2. Staging platform-specific resources/darwin-<arch>/javagen/ (payload only)"
  for arch in "${ARCHS[@]}"; do
    platform="darwin-${arch}"
    res_target="$ROOT/resources/${platform}/javagen"
    echo "  -> $platform: $res_target (without JRE)"
    stage_javagen_payload_only "$JAVAGEN_DIR" "$res_target"
    STAGED_RES_DIRS+=("$res_target")
  done
else
  echo "==> 1. Verifying javagen payload and macOS JRE(s)"
  verify_javagen_payload "$JAVAGEN_DIR"

  if [[ "$BUILD_JRE" == "1" ]]; then
    jre_platforms_csv="$(printf '%s\n' "${PLATFORMS[@]}" | paste -sd ',' -)"
    build_jre_args=(--platforms "$jre_platforms_csv" --out-root "$JRE_ROOT" --javagen-dir "$JAVAGEN_DIR")
    if [[ "$FETCH_JMODS" == "1" ]]; then
      build_jre_args+=(--fetch-jmods)
    fi
    "$ROOT/packaging/scripts/build-jre.sh" "${build_jre_args[@]}"
  fi

  echo "==> 2. Staging platform-specific resources/darwin-<arch>/javagen/"
  for arch in "${ARCHS[@]}"; do
    platform="darwin-${arch}"
    resolved_jre="$(resolve_platform_jre "$platform" "$JRE_ROOT" "$JAVAGEN_DIR")"
    res_target="$ROOT/resources/${platform}/javagen"
    echo "  -> $platform: $res_target (JRE: $resolved_jre)"
    stage_javagen_dir "$JAVAGEN_DIR" "$resolved_jre" "$platform" "$res_target"
    STAGED_RES_DIRS+=("$res_target")
  done
fi

MYGO_PLATFORM_ARG="$(printf '%s\n' "${MYGO_PLATFORMS[@]}" | paste -sd ',' -)"
MYGO_ARGS=(
  -platform "$MYGO_PLATFORM_ARG"
  -o "$BUILD_OUT_DIR"
  -version "$VERSION"
  -sign "$SIGN_IDENTITY"
  -skip-notarize
)
if [[ "$SKIP_DMG" == "1" ]]; then
  MYGO_ARGS+=(-skip-dmg)
fi
if [[ "$SKIP_BUILD_COMMAND" == "1" ]]; then
  MYGO_ARGS+=(-skip-build-command)
fi

echo "==> 3. Running go tool mygo build (${MYGO_PLATFORM_ARG}, sign=${SIGN_IDENTITY}, variant=${VARIANT_SUFFIX:-standard})"
mygo_ok=0
for attempt in 1 2 3; do
  if (cd "$ROOT" && go tool mygo build "${MYGO_ARGS[@]}"); then
    mygo_ok=1
    break
  fi
  if [[ "$SIGN_IDENTITY" == "-" || "$attempt" -eq 3 ]]; then
    exit 1
  fi
  echo "  -> mygo build failed (try $attempt; transient timestamp server retry in $((attempt * 10))s)"
  sleep $((attempt * 10))
done
if [[ "$mygo_ok" != "1" ]]; then
  exit 1
fi

echo "==> 4. Verifying NoOne.app bundle, javagen injection, signatures, notarization, and DMG"
for arch in "${ARCHS[@]}"; do
  platform="darwin-${arch}"
  mkdir -p "$OUT_DIR/${platform}"
  app_dir="$BUILD_OUT_DIR/${platform}/${APP_NAME}.app"
  raw_dmg_path="$BUILD_OUT_DIR/${platform}/${APP_SLUG}-${VERSION}-${arch}.dmg"
  dmg_path="$OUT_DIR/${platform}/${APP_SLUG}-${VERSION}-${arch}${VARIANT_SUFFIX}.dmg"
  zip_path="$OUT_DIR/${platform}/${APP_SLUG}-${VERSION}-darwin-${arch}${VARIANT_SUFFIX}.zip"

  if [[ ! -d "$app_dir" ]]; then
    echo "Expected app bundle not found: $app_dir" >&2
    exit 1
  fi
  verify_macos_app_bundle "$app_dir" "$VERSION" "$APP_IDENTIFIER"
  echo "  -> Verified $platform bundle icon, version, identifier, and executable"

  if [[ -f "$ROOT/packaging/THIRD_PARTY_NOTICES" && ! -f "$app_dir/Contents/Resources/THIRD_PARTY_NOTICES" ]]; then
    echo "Missing THIRD_PARTY_NOTICES in $app_dir/Contents/Resources/" >&2
    exit 1
  fi

  if [[ "$WITHOUT_JAVAGEN" != "1" ]]; then
    bundled_javagen="$app_dir/Contents/Resources/javagen"
    verify_javagen_payload "$bundled_javagen"
    if [[ "$WITHOUT_JRE" == "1" ]]; then
      if [[ -e "$bundled_javagen/jre" ]]; then
        echo "Unexpected JRE directory inside --without-jre bundle: $bundled_javagen/jre" >&2
        exit 1
      fi
      echo "  -> Verified $platform javagen/ payload (without JRE) injected in $bundled_javagen"
    else
      verify_jre_platform "$platform" "$bundled_javagen/jre"
      echo "  -> Verified $platform javagen/ injected in $bundled_javagen"
    fi
  fi

  echo "  -> Verifying bundle signature: codesign --verify --deep --strict $app_dir"
  codesign --verify --deep --strict --verbose=2 "$app_dir"

  if [[ "$WITHOUT_JAVAGEN" != "1" && "$WITHOUT_JRE" != "1" ]]; then
    bundled_java="$app_dir/Contents/Resources/javagen/jre/bin/java"
    echo "  -> Verifying nested JRE binary & dylib signatures"
    codesign --verify --strict --verbose=2 "$bundled_java"

    if [[ -f "$app_dir/Contents/Resources/javagen/jre/lib/jspawnhelper" ]]; then
      codesign --verify --strict "$app_dir/Contents/Resources/javagen/jre/lib/jspawnhelper"
    fi

    while IFS= read -r dylib; do
      codesign --verify --strict "$dylib"
    done < <(find "$app_dir/Contents/Resources/javagen/jre/lib" -type f -name '*.dylib' | LC_ALL=C sort)

    if [[ "$arch" == "$HOST_ARCH" ]]; then
      echo "  -> Smoke-testing signed bundled JVM ($bundled_java -version)"
      "$bundled_java" -version >/dev/null 2>&1
    fi
  fi

  if [[ "$SKIP_DMG" != "1" ]]; then
    if [[ ! -f "$raw_dmg_path" ]]; then
      echo "Expected DMG not found: $raw_dmg_path" >&2
      exit 1
    fi
    if [[ "$raw_dmg_path" != "$dmg_path" ]]; then
      mv -f "$raw_dmg_path" "$dmg_path"
    fi
    echo "  -> Verifying DMG integrity: $dmg_path"
    hdiutil verify "$dmg_path" >/dev/null
    if [[ "$SIGN_IDENTITY" != "-" ]]; then
      echo "  -> Verifying DMG signature: $dmg_path"
      codesign --verify --verbose=2 "$dmg_path"
    fi
  fi

  if [[ "$NOTARIZE_ENABLED" == "1" ]]; then
    echo "  -> Notarizing and stapling $platform artifacts"
    if [[ "$SKIP_DMG" != "1" ]]; then
      notarize_target "$dmg_path"
    else
      notarize_app_bundle "$app_dir"
    fi

    STAPLED=1
    if [[ "$SKIP_DMG" != "1" ]]; then
      if ! staple_with_retry "$dmg_path"; then
        STAPLED=0
      fi
    fi
    if ! staple_with_retry "$app_dir"; then
      STAPLED=0
    fi

    if [[ "$STAPLED" == "1" ]]; then
      echo "  -> Verifying Gatekeeper assessment for $platform"
      spctl --assess --type execute --verbose=2 "$app_dir"
      if [[ "$SKIP_DMG" != "1" ]]; then
        spctl --assess --type open --context context:primary-signature --verbose=2 "$dmg_path"
      fi
    else
      codesign --verify --deep --strict --verbose=2 "$app_dir"
      if [[ "$SKIP_DMG" != "1" ]]; then
        codesign --verify --strict --verbose=2 "$dmg_path"
      fi
    fi
  fi

  if [[ "$SKIP_ZIP" != "1" ]]; then
    echo "  -> Creating macOS ZIP: $zip_path"
    rm -f "$zip_path"
    COPYFILE_DISABLE=1 ditto -c -k --keepParent "$app_dir" "$zip_path"
    zip_entries=(
      "${APP_NAME}.app/Contents/Info.plist"
      "${APP_NAME}.app/Contents/MacOS/${APP_NAME}"
      "${APP_NAME}.app/Contents/Resources/AppIcon.icns"
    )
    if [[ -f "$ROOT/packaging/THIRD_PARTY_NOTICES" ]]; then
      zip_entries+=("${APP_NAME}.app/Contents/Resources/THIRD_PARTY_NOTICES")
    fi
    if [[ "$WITHOUT_JAVAGEN" != "1" ]]; then
      zip_entries+=(
        "${APP_NAME}.app/Contents/Resources/javagen/javagen-cli.jar"
        "${APP_NAME}.app/Contents/Resources/javagen/manifest.json"
      )
      if [[ "$WITHOUT_JRE" != "1" ]]; then
        zip_entries+=("${APP_NAME}.app/Contents/Resources/javagen/jre/bin/java")
      fi
    fi
    verify_zip_entries "$zip_path" "${zip_entries[@]}"
    if [[ "$WITHOUT_JRE" == "1" ]] && zip_list_entries "$zip_path" | grep -q "^${APP_NAME}.app/Contents/Resources/javagen/jre/"; then
      echo "ZIP verification failed: unexpected javagen/jre/ in no-jre archive $zip_path" >&2
      exit 1
    fi
    echo "  -> Verified $platform ZIP integrity and required entries"
  fi
done

echo "==> macOS packaging & verification complete:"
for arch in "${ARCHS[@]}"; do
  platform="darwin-${arch}"
  ls -ldh "$BUILD_OUT_DIR/${platform}/${APP_NAME}.app"
  if [[ "$SKIP_DMG" != "1" ]]; then
    ls -lh "$OUT_DIR/${platform}/${APP_SLUG}-${VERSION}-${arch}${VARIANT_SUFFIX}.dmg"
  fi
  if [[ "$SKIP_ZIP" != "1" ]]; then
    ls -lh "$OUT_DIR/${platform}/${APP_SLUG}-${VERSION}-darwin-${arch}${VARIANT_SUFFIX}.zip"
  fi
done
