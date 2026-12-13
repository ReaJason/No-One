#!/usr/bin/env bash
set -euo pipefail

DIR="$(cd "$(dirname "$0")" && pwd)"
OUT="$DIR/generated"
PRIV="$OUT/ca-private"
SERVING="$OUT/serving"
mkdir -p "$OUT" "$PRIV" "$SERVING"
chmod 700 "$PRIV"

if [[ -f "$OUT/ca.crt" && -f "$SERVING/server.crt" && -f "$SERVING/selfsigned.crt" && -f "$OUT/other-ca.crt" ]]; then
  exit 0
fi

# 1. Lab Root CA (private key kept strictly inside ca-private/ and NEVER mounted into nginx)
openssl req -x509 -newkey rsa:2048 -nodes -days 365 \
  -keyout "$PRIV/ca.key" -out "$OUT/ca.crt" \
  -subj "/CN=NoOne Lab Root CA" 2>/dev/null

# 2. Server cert signed by Lab Root CA (SAN: 127.0.0.1, localhost)
cat > "$PRIV/san.cnf" <<'EOF'
[req]
distinguished_name = req_distinguished_name
req_extensions = v3_req
prompt = no

[req_distinguished_name]
CN = localhost

[v3_req]
subjectAltName = IP:127.0.0.1,DNS:localhost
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

chmod 600 "$PRIV"/*.key
chmod 644 "$OUT"/*.crt "$SERVING"/*.crt
chmod 600 "$SERVING"/*.key
echo "Generated lab TLS certs (CA keys isolated in $PRIV, serving leaf certs in $SERVING)"
