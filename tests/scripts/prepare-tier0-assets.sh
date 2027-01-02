#!/usr/bin/env bash
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/../.." && pwd)"
DRIVERS_DIR="$ROOT/tests/lab/runtime/drivers"
CACHE_DIR="${NOONE_DB_LAB_JAR_DIR:-$HOME/.cache/noone/db-lab-jars}"
mkdir -p "$DRIVERS_DIR" "$CACHE_DIR"

stage_jar() {
  local target_name="$1"
  local maven_rel="$2"
  shift 2
  local dst="$DRIVERS_DIR/$target_name"
  if [[ -f "$dst" && -s "$dst" ]]; then
    return 0
  fi

  local pattern candidate=""
  for pattern in "$@"; do
    for match in $pattern; do
      if [[ -f "$match" && -s "$match" ]]; then
        candidate="$match"
      fi
    done
    if [[ -n "$candidate" ]]; then
      break
    fi
  done

  if [[ -n "$candidate" ]]; then
    cp "$candidate" "$dst"
    chmod 644 "$dst"
    echo "[tier0-assets] staged $target_name from $candidate"
    return 0
  fi

  local cached="$CACHE_DIR/$target_name"
  if [[ ! -f "$cached" || ! -s "$cached" ]]; then
    echo "[tier0-assets] downloading $target_name from Maven Central"
    curl -fsSL "https://repo1.maven.org/maven2/$maven_rel" -o "$cached.tmp"
    mv "$cached.tmp" "$cached"
  fi
  cp "$cached" "$dst"
  chmod 644 "$dst"
  echo "[tier0-assets] staged $target_name from $cached"
}

stage_jar "postgresql.jar" \
  "org/postgresql/postgresql/42.7.4/postgresql-42.7.4.jar" \
  "$CACHE_DIR/postgresql-42.*.jar" \
  "$HOME/.m2/repository/org/postgresql/postgresql/42.7.*/postgresql-42.7.*.jar" \
  "$HOME/.m2/repository/org/postgresql/postgresql/42.*/postgresql-42.*.jar"

stage_jar "mysql-connector-j.jar" \
  "com/mysql/mysql-connector-j/8.4.0/mysql-connector-j-8.4.0.jar" \
  "$CACHE_DIR/mysql-connector-j-8.*.jar" \
  "$HOME/.m2/repository/com/mysql/mysql-connector-j/8.*/mysql-connector-j-8.*.jar"

stage_jar "sqlite-jdbc.jar" \
  "org/xerial/sqlite-jdbc/3.46.1.3/sqlite-jdbc-3.46.1.3.jar" \
  "$CACHE_DIR/sqlite-jdbc-3.*.jar" \
  "$HOME/.m2/repository/org/xerial/sqlite-jdbc/3.4*/sqlite-jdbc-3.4*.jar" \
  "$HOME/.m2/repository/org/xerial/sqlite-jdbc/3.*/sqlite-jdbc-3.*.jar"

if [[ -f "$CACHE_DIR/Npgsql-8.0.5-net8.0.dll" ]]; then
  cp "$CACHE_DIR/Npgsql-8.0.5-net8.0.dll" "$DRIVERS_DIR/Npgsql.dll"
  chmod 644 "$DRIVERS_DIR/Npgsql.dll"
fi
