'use strict';

const fs = require('fs');
const http = require('http');

const PORT = parseInt(process.env.PORT || '3000', 10);
const SERVICE_NAME = process.env.SERVICE_NAME || 'lab-node22';
const DEPLOY_FILE = process.env.NOONE_DEPLOY_FILE || '/deploy/noone-middleware.js';

let cachedMtime = -1;
let cachedMiddleware = null;

function getMiddleware() {
  try {
    const st = fs.statSync(DEPLOY_FILE);
    if (st.mtimeMs !== cachedMtime || !cachedMiddleware) {
      delete require.cache[require.resolve(DEPLOY_FILE)];
      cachedMiddleware = require(DEPLOY_FILE);
      cachedMtime = st.mtimeMs;
    }
    return cachedMiddleware;
  } catch (_) {
    cachedMtime = -1;
    cachedMiddleware = null;
    return null;
  }
}

function normalBusinessHandler(req, res) {
  const payload = JSON.stringify({
    service: SERVICE_NAME,
    business_ok: true,
    method: req.method,
    path: req.url,
    node_version: process.version,
  });
  res.writeHead(200, {
    'Content-Type': 'application/json; charset=utf-8',
    'Content-Length': Buffer.byteLength(payload),
  });
  res.end(payload);
}

const server = http.createServer((req, res) => {
  const mw = getMiddleware();
  if (typeof mw === 'function') {
    Promise.resolve(mw(req, res, () => normalBusinessHandler(req, res))).catch(() => {
      if (!res.headersSent) normalBusinessHandler(req, res);
    });
    return;
  }
  normalBusinessHandler(req, res);
});

server.listen(PORT, '0.0.0.0', () => {
  console.log(`[${SERVICE_NAME}] listening on :${PORT}`);
});
