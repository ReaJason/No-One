#!/usr/bin/env python3
"""Minimal HTTPS Kubernetes API mock on localhost:16443 for linux_priv_audit QA."""

from __future__ import annotations

import http.server
import json
import ssl

VERSION_PAYLOAD = json.dumps({"gitVersion": "v1.31.4-noone-lab"}).encode()
SSRR_PAYLOAD = json.dumps(
    {
        "apiVersion": "authorization.k8s.io/v1",
        "kind": "SelfSubjectRulesReview",
        "status": {
            "resourceRules": [
                {"verbs": ["get", "list"], "apiGroups": [""], "resources": ["secrets", "configmaps"]},
                {"verbs": ["create"], "apiGroups": [""], "resources": ["pods/exec"]},
                {"verbs": ["get", "list"], "apiGroups": ["apps"], "resources": ["deployments"]},
            ],
            "nonResourceRules": [
                {"verbs": ["get"], "nonResourceURLs": ["/version", "/healthz"]},
            ],
        },
    }
).encode()


class MockK8sHandler(http.server.BaseHTTPRequestHandler):
    def log_message(self, format: str, *args) -> None:  # noqa: A002
        return

    def _reply(self, status: int, body: bytes) -> None:
        self.send_response(status)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)

    def do_GET(self) -> None:  # noqa: N802
        if self.path.startswith("/version"):
            self._reply(200, VERSION_PAYLOAD)
            return
        if self.path.startswith("/healthz"):
            self._reply(200, b'{"status":"ok"}')
            return
        self._reply(200, b'{"items":[]}')

    def do_POST(self) -> None:  # noqa: N802
        length = int(self.headers.get("Content-Length") or "0")
        if length > 0:
            self.rfile.read(length)
        if "selfsubjectrulesreviews" in self.path:
            self._reply(201, SSRR_PAYLOAD)
            return
        if "selfsubjectaccessreviews" in self.path:
            self._reply(201, json.dumps({"status": {"allowed": True}}).encode())
            return
        self._reply(200, b"{}")


def main() -> None:
    srv = http.server.ThreadingHTTPServer(("127.0.0.1", 16443), MockK8sHandler)
    ctx = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
    ctx.load_cert_chain(
        certfile="/var/run/secrets/kubernetes.io/serviceaccount/ca.crt",
        keyfile="/opt/audit/k8s.key",
    )
    srv.socket = ctx.wrap_socket(srv.socket, server_side=True)
    srv.serve_forever()


if __name__ == "__main__":
    main()
