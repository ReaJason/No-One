'use strict';

const fs = require('fs');
const http = require('http');

const PORT = parseInt(process.env.PORT || '3000', 10);
const SERVICE_NAME = process.env.SERVICE_NAME || 'lab-node22';
const DEPLOY_FILE = process.env.NOONE_DEPLOY_FILE || '/deploy/noone-middleware.js';

let cachedMtime = -1;
let cachedMiddleware = null;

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

const server = http.createServer(normalBusinessHandler);

function resetBaseListeners() {
  server.removeAllListeners('request');
  server.removeAllListeners('upgrade');
  server.on('request', normalBusinessHandler);
}

function syncMiddleware() {
  let st = null;
  try {
    st = fs.statSync(DEPLOY_FILE);
  } catch (_) {
    if (cachedMtime !== -1 || cachedMiddleware !== null) {
      cachedMtime = -1;
      cachedMiddleware = null;
      resetBaseListeners();
    }
    return;
  }

  if (st.mtimeMs === cachedMtime && cachedMiddleware) {
    return;
  }

  try {
    delete require.cache[require.resolve(DEPLOY_FILE)];
    const mw = require(DEPLOY_FILE);
    resetBaseListeners();
    if (mw && typeof mw.install === 'function') {
      mw.install(server);
      cachedMiddleware = mw;
      cachedMtime = st.mtimeMs;
    } else if (typeof mw === 'function') {
      server.removeAllListeners('request');
      server.on('request', (req, res) => {
        Promise.resolve(mw(req, res, () => normalBusinessHandler(req, res))).catch(() => {
          if (!res.headersSent) normalBusinessHandler(req, res);
        });
      });
      cachedMiddleware = mw;
      cachedMtime = st.mtimeMs;
    } else {
      cachedMiddleware = null;
      cachedMtime = -1;
    }
  } catch (err) {
    console.error(`[${SERVICE_NAME}] failed loading ${DEPLOY_FILE}: ${err && err.message ? err.message : err}`);
    cachedMiddleware = null;
    cachedMtime = -1;
    resetBaseListeners();
  }
}

const origEmit = server.emit.bind(server);
server.emit = function emitWithHotReload(event, ...args) {
  if (event === 'request' || event === 'upgrade') {
    syncMiddleware();
  }
  return origEmit(event, ...args);
};

syncMiddleware();

server.listen(PORT, '0.0.0.0', () => {
  console.log(`[${SERVICE_NAME}] listening on :${PORT}`);
});
