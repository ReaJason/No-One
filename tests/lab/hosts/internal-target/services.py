#!/usr/bin/env python3
"""Internal-only QA services: Range-capable HTTP file source and TCP banners."""

from __future__ import annotations

import hashlib
import http.server
import json
import re
import socketserver
import threading
import time

SMALL_BYTES = b"NoOne internal-target small sample payload (64 bytes exact!)\n"
_BLOCK = bytes((i * 29 + 13) & 0xFF for i in range(4096))
RANGE_BYTES = _BLOCK * 1024  # 4 MiB deterministic payload
RANGE_SHA256 = hashlib.sha256(RANGE_BYTES).hexdigest()
SMALL_SHA256 = hashlib.sha256(SMALL_BYTES).hexdigest()
_RANGE_RE = re.compile(r"^bytes=(\d*)-(\d*)$")


class InternalFileHandler(http.server.BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"

    def log_message(self, format: str, *args) -> None:  # noqa: A002
        return

    def _send_bytes(self, status: int, content_type: str, data: bytes, extra_headers: dict[str, str] | None = None) -> None:
        self.send_response(status)
        self.send_header("Content-Type", content_type)
        self.send_header("Content-Length", str(len(data)))
        self.send_header("Accept-Ranges", "bytes")
        if extra_headers:
            for k, v in extra_headers.items():
                self.send_header(k, v)
        self.end_headers()
        if self.command != "HEAD":
            self.wfile.write(data)

    def _serve_blob(self, data: bytes, content_type: str) -> None:
        total = len(data)
        range_hdr = self.headers.get("Range")
        if not range_hdr:
            self._send_bytes(200, content_type, data)
            return
        match = _RANGE_RE.match(range_hdr.strip())
        if not match:
            self._send_bytes(416, "text/plain", b"invalid range", {"Content-Range": f"bytes */{total}"})
            return
        start_s, end_s = match.groups()
        if start_s == "" and end_s == "":
            self._send_bytes(416, "text/plain", b"empty range", {"Content-Range": f"bytes */{total}"})
            return
        if start_s == "":
            suffix = int(end_s)
            start = max(0, total - suffix)
            end = total - 1
        else:
            start = int(start_s)
            end = int(end_s) if end_s else total - 1
        if start >= total or start > end:
            self._send_bytes(416, "text/plain", b"range not satisfiable", {"Content-Range": f"bytes */{total}"})
            return
        end = min(end, total - 1)
        chunk = data[start : end + 1]
        self._send_bytes(
            206,
            content_type,
            chunk,
            {"Content-Range": f"bytes {start}-{end}/{total}"},
        )

    def _handle(self) -> None:
        path = self.path.split("?", 1)[0]
        if path in ("/", "/healthz"):
            body = json.dumps({"service": "internal-fileserver", "ok": True}).encode()
            self._send_bytes(200, "application/json; charset=utf-8", body)
            return
        if path == "/files/small.txt":
            self._serve_blob(SMALL_BYTES, "text/plain; charset=utf-8")
            return
        if path == "/files/range-4mb.bin":
            self._serve_blob(RANGE_BYTES, "application/octet-stream")
            return
        if path == "/files/sha256.json":
            body = json.dumps(
                {
                    "small.txt": {"size": len(SMALL_BYTES), "sha256": SMALL_SHA256},
                    "range-4mb.bin": {"size": len(RANGE_BYTES), "sha256": RANGE_SHA256},
                }
            ).encode()
            self._send_bytes(200, "application/json; charset=utf-8", body)
            return
        if path == "/files/slow.txt":
            self.send_response(200)
            self.send_header("Content-Type", "text/plain; charset=utf-8")
            self.send_header("Transfer-Encoding", "chunked")
            self.end_headers()
            if self.command != "HEAD":
                for idx in range(4):
                    part = f"chunk-{idx}\n".encode()
                    self.wfile.write(f"{len(part):x}\r\n".encode() + part + b"\r\n")
                    self.wfile.flush()
                    time.sleep(0.15)
                self.wfile.write(b"0\r\n\r\n")
                self.wfile.flush()
            return
        self._send_bytes(404, "application/json", b'{"error":"not_found"}')

    def do_GET(self) -> None:  # noqa: N802
        self._handle()

    def do_HEAD(self) -> None:  # noqa: N802
        self._handle()


class ReusableTCPServer(socketserver.ThreadingMixIn, socketserver.TCPServer):
    allow_reuse_address = True
    daemon_threads = True


class SSHBannerHandler(socketserver.BaseRequestHandler):
    def handle(self) -> None:
        try:
            self.request.sendall(b"SSH-2.0-NoOneInternalLab_1.0\r\n")
        except OSError:
            return


class RedisResponderHandler(socketserver.BaseRequestHandler):
    def handle(self) -> None:
        self.request.settimeout(3.0)
        try:
            data = self.request.recv(1024)
            if b"PING" in data.upper():
                self.request.sendall(b"+PONG\r\n")
            else:
                self.request.sendall(b"-ERR noone-internal-redis-mock\r\n")
        except OSError:
            return


def main() -> None:
    http_srv = http.server.ThreadingHTTPServer(("0.0.0.0", 8000), InternalFileHandler)
    ssh_srv = ReusableTCPServer(("0.0.0.0", 2222), SSHBannerHandler)
    redis_srv = ReusableTCPServer(("0.0.0.0", 6379), RedisResponderHandler)
    for srv in (ssh_srv, redis_srv):
        threading.Thread(target=srv.serve_forever, daemon=True).start()
    http_srv.serve_forever()


if __name__ == "__main__":
    main()
