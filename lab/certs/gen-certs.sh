#!/usr/bin/env bash
set -euo pipefail

DIR="$(cd "$(dirname "$0")" && pwd)"
OUT="$DIR/generated"
PRIV="$OUT/ca-private"
SERVING="$OUT/serving"
mkdir -p "$OUT" "$PRIV" "$SERVING"
chmod 700 "$PRIV"

SAN_ENTRIES="IP:127.0.0.1,DNS:localhost"
if [[ -n "${LAB_EXTRA_SAN_IP:-}" ]]; then
  IFS=',' read -ra _extra_ips <<< "$LAB_EXTRA_SAN_IP"
  for _ip in "${_extra_ips[@]}"; do
    _ip="${_ip//[[:space:]]/}"
    [[ -n "$_ip" ]] && SAN_ENTRIES="${SAN_ENTRIES},IP:${_ip}"
  done
fi
if [[ -n "${LAB_EXTRA_SAN_DNS:-}" ]]; then
  IFS=',' read -ra _extra_dns <<< "$LAB_EXTRA_SAN_DNS"
  for _dns in "${_extra_dns[@]}"; do
    _dns="${_dns//[[:space:]]/}"
    [[ -n "$_dns" ]] && SAN_ENTRIES="${SAN_ENTRIES},DNS:${_dns}"
  done
fi

if [[ "${LAB_FORCE_REGEN_CERTS:-0}" == "1" || ! -f "$OUT/ca.crt" || ! -f "$SERVING/server.crt" || ! -f "$SERVING/selfsigned.crt" || ! -f "$OUT/other-ca.crt" ]]; then
  # 1. Lab Root CA (private key kept strictly inside ca-private/ and NEVER mounted into nginx)
  openssl req -x509 -newkey rsa:2048 -nodes -days 365 \
    -keyout "$PRIV/ca.key" -out "$OUT/ca.crt" \
    -subj "/CN=NoOne Lab Root CA" 2>/dev/null

  # 2. Server cert signed by Lab Root CA (SAN: 127.0.0.1, localhost + optional remote SANs)
  cat > "$PRIV/san.cnf" <<EOF
[req]
distinguished_name = req_distinguished_name
req_extensions = v3_req
prompt = no

[req_distinguished_name]
CN = localhost

[v3_req]
subjectAltName = ${SAN_ENTRIES}
basicConstraints = CA:FALSE
keyUsage = digitalSignature, keyEncipherment
extendedKeyUsage = serverAuth
EOF

  openssl req -newkey rsa:2048 -nodes \
    -keyout "$SERVING/server.key" -out "$PRIV/server.csr" \
    -config "$PRIV/san.cnf" 2>/dev/null

  openssl x509 -req -in "$PRIV/server.csr" \
    -CA "$OUT/ca.crt" -CAkey "$PRIV/ca.key" -CAcreateserial \
    -out "$SERVING/server.crt" -days 365 \
    -extensions v3_req -extfile "$PRIV/san.cnf" 2>/dev/null

  # 3. Self-signed server cert
  openssl req -x509 -newkey rsa:2048 -nodes -days 365 \
    -keyout "$SERVING/selfsigned.key" -out "$SERVING/selfsigned.crt" \
    -config "$PRIV/san.cnf" -extensions v3_req 2>/dev/null

  # 4. Unrelated CA cert (for negative mismatched CA test in A04)
  openssl req -x509 -newkey rsa:2048 -nodes -days 365 \
    -keyout "$PRIV/other-ca.key" -out "$OUT/other-ca.crt" \
    -subj "/CN=NoOne Unrelated CA" 2>/dev/null
fi

# 5. Public CA copy inside serving/ for mTLS client verification (ca.key remains isolated in ca-private/)
cp "$OUT/ca.crt" "$SERVING/ca.crt"

# 6. Client cert signed by Lab Root CA for mTLS testing
if [[ ! -f "$OUT/client.crt" || ! -f "$OUT/client.key" ]]; then
  cat > "$PRIV/client.cnf" <<'EOF'
[req]
distinguished_name = req_distinguished_name
req_extensions = v3_req
prompt = no

[req_distinguished_name]
CN = noone-lab-client

[v3_req]
basicConstraints = CA:FALSE
keyUsage = digitalSignature, keyEncipherment
extendedKeyUsage = clientAuth
EOF

  openssl req -newkey rsa:2048 -nodes \
    -keyout "$OUT/client.key" -out "$PRIV/client.csr" \
    -config "$PRIV/client.cnf" 2>/dev/null

  openssl x509 -req -in "$PRIV/client.csr" \
    -CA "$OUT/ca.crt" -CAkey "$PRIV/ca.key" -CAcreateserial \
    -out "$OUT/client.crt" -days 365 \
    -extensions v3_req -extfile "$PRIV/client.cnf" 2>/dev/null
fi

chmod 600 "$PRIV"/*.key "$OUT/client.key"
chmod 644 "$OUT"/*.crt "$SERVING"/*.crt
chmod 600 "$SERVING"/*.key
echo "Generated lab TLS certs (CA keys isolated in $PRIV, serving leaf certs + public CA in $SERVING, mTLS client cert in $OUT)"
