#!/usr/bin/env python3
"""Authenticated HTTP CONNECT and SOCKS5 outbound proxy for QA lab testing."""

from __future__ import annotations

import asyncio
import base64
import os
import socket
import struct
import urllib.parse

PROXY_USER = os.environ.get("PROXY_USER", "labproxy")
PROXY_PASS = os.environ.get("PROXY_PASS", "labproxy123")
HTTP_PORT = int(os.environ.get("HTTP_PROXY_PORT", "8888"))
SOCKS_PORT = int(os.environ.get("SOCKS_PROXY_PORT", "8889"))
EXPECTED_BASIC = "Basic " + base64.b64encode(f"{PROXY_USER}:{PROXY_PASS}".encode()).decode()


async def pipe_stream(reader: asyncio.StreamReader, writer: asyncio.StreamWriter) -> None:
    try:
        while True:
            chunk = await reader.read(65536)
            if not chunk:
                break
            writer.write(chunk)
            await writer.drain()
    except OSError:
        pass
    finally:
        try:
            writer.close()
        except OSError:
            pass


async def relay_bidirectional(
    c_reader: asyncio.StreamReader,
    c_writer: asyncio.StreamWriter,
    u_reader: asyncio.StreamReader,
    u_writer: asyncio.StreamWriter,
) -> None:
    t1 = asyncio.create_task(pipe_stream(c_reader, u_writer))
    t2 = asyncio.create_task(pipe_stream(u_reader, c_writer))
    await asyncio.wait({t1, t2}, return_when=asyncio.FIRST_COMPLETED)
    for task in (t1, t2):
        task.cancel()


async def handle_http_proxy(reader: asyncio.StreamReader, writer: asyncio.StreamWriter) -> None:
    try:
        head = await asyncio.wait_for(reader.readuntil(b"\r\n\r\n"), timeout=15)
    except Exception:
        writer.close()
        return

    lines = head.decode("iso-8859-1", errors="replace").split("\r\n")
    if not lines:
        writer.close()
        return
    parts = lines[0].split(" ", 2)
    if len(parts) != 3:
        writer.write(b"HTTP/1.1 400 Bad Request\r\nContent-Length: 0\r\n\r\n")
        await writer.drain()
        writer.close()
        return

    method, target, version = parts
    headers: dict[str, str] = {}
    raw_forward_headers: list[str] = []
    for line in lines[1:]:
        if not line:
            continue
        if ":" not in line:
            continue
        k, v = line.split(":", 1)
        lk = k.strip().lower()
        headers[lk] = v.strip()
        if lk != "proxy-authorization" and lk != "proxy-connection":
            raw_forward_headers.append(line)

    if headers.get("proxy-authorization") != EXPECTED_BASIC:
        writer.write(
            b"HTTP/1.1 407 Proxy Authentication Required\r\n"
            b'Proxy-Authenticate: Basic realm="NoOneLabProxy"\r\n'
            b"Content-Length: 0\r\n\r\n"
        )
        await writer.drain()
        writer.close()
        return

    if method.upper() == "CONNECT":
        host, _, port_s = target.rpartition(":")
        host = host.strip("[]")
        port = int(port_s) if port_s.isdigit() else 443
        try:
            u_reader, u_writer = await asyncio.wait_for(asyncio.open_connection(host, port), timeout=10)
        except Exception:
            writer.write(b"HTTP/1.1 502 Bad Gateway\r\nContent-Length: 0\r\n\r\n")
            await writer.drain()
            writer.close()
            return
        writer.write(b"HTTP/1.1 200 Connection Established\r\n\r\n")
        await writer.drain()
        await relay_bidirectional(reader, writer, u_reader, u_writer)
        return

    parsed = urllib.parse.urlsplit(target)
    host = parsed.hostname
    if not host:
        writer.write(b"HTTP/1.1 400 Bad Request\r\nContent-Length: 0\r\n\r\n")
        await writer.drain()
        writer.close()
        return
    port = parsed.port or (443 if parsed.scheme == "https" else 80)
    req_path = parsed.path or "/"
    if parsed.query:
        req_path += "?" + parsed.query
    try:
        u_reader, u_writer = await asyncio.wait_for(asyncio.open_connection(host, port), timeout=10)
    except Exception:
        writer.write(b"HTTP/1.1 502 Bad Gateway\r\nContent-Length: 0\r\n\r\n")
        await writer.drain()
        writer.close()
        return

    rebuilt = f"{method} {req_path} {version}\r\n" + "\r\n".join(raw_forward_headers) + "\r\n\r\n"
    u_writer.write(rebuilt.encode("iso-8859-1"))
    await u_writer.drain()
    await relay_bidirectional(reader, writer, u_reader, u_writer)


async def handle_socks5_proxy(reader: asyncio.StreamReader, writer: asyncio.StreamWriter) -> None:
    try:
        greeting = await asyncio.wait_for(reader.readexactly(2), timeout=15)
        ver, nmethods = greeting[0], greeting[1]
        methods = await asyncio.wait_for(reader.readexactly(nmethods), timeout=15)
        if ver != 5 or 2 not in methods:
            writer.write(b"\x05\xff")
            await writer.drain()
            writer.close()
            return
        writer.write(b"\x05\x02")
        await writer.drain()

        auth_ver = (await asyncio.wait_for(reader.readexactly(1), timeout=15))[0]
        ulen = (await asyncio.wait_for(reader.readexactly(1), timeout=15))[0]
        uname = (await asyncio.wait_for(reader.readexactly(ulen), timeout=15)).decode("utf-8", errors="replace")
        plen = (await asyncio.wait_for(reader.readexactly(1), timeout=15))[0]
        passwd = (await asyncio.wait_for(reader.readexactly(plen), timeout=15)).decode("utf-8", errors="replace")
        if auth_ver != 1 or uname != PROXY_USER or passwd != PROXY_PASS:
            writer.write(b"\x01\x01")
            await writer.drain()
            writer.close()
            return
        writer.write(b"\x01\x00")
        await writer.drain()

        req = await asyncio.wait_for(reader.readexactly(4), timeout=15)
        _, cmd, _, atyp = req
        if cmd != 1:
            writer.write(b"\x05\x07\x00\x01\x00\x00\x00\x00\x00\x00")
            await writer.drain()
            writer.close()
            return
        if atyp == 1:
            host = socket.inet_ntoa(await reader.readexactly(4))
        elif atyp == 3:
            dlen = (await reader.readexactly(1))[0]
            host = (await reader.readexactly(dlen)).decode("utf-8", errors="replace")
        elif atyp == 4:
            host = socket.inet_ntop(socket.AF_INET6, await reader.readexactly(16))
        else:
            writer.write(b"\x05\x08\x00\x01\x00\x00\x00\x00\x00\x00")
            await writer.drain()
            writer.close()
            return
        port = struct.unpack("!H", await reader.readexactly(2))[0]

        u_reader, u_writer = await asyncio.wait_for(asyncio.open_connection(host, port), timeout=10)
        writer.write(b"\x05\x00\x00\x01\x00\x00\x00\x00\x00\x00")
        await writer.drain()
        await relay_bidirectional(reader, writer, u_reader, u_writer)
    except Exception:
        try:
            writer.close()
        except OSError:
            pass


async def main() -> None:
    http_srv = await asyncio.start_server(handle_http_proxy, "0.0.0.0", HTTP_PORT)
    socks_srv = await asyncio.start_server(handle_socks5_proxy, "0.0.0.0", SOCKS_PORT)
    async with http_srv, socks_srv:
        await asyncio.gather(http_srv.serve_forever(), socks_srv.serve_forever())


if __name__ == "__main__":
    asyncio.run(main())
