import fs from 'node:fs';
import http from 'node:http';
import { pathToFileURL } from 'node:url';

const PORT = parseInt(process.env.PORT || '3000', 10);
const SERVICE_NAME = process.env.SERVICE_NAME || 'lab-node22-esm';
const DEPLOY_FILE = process.env.NOONE_DEPLOY_FILE || '/deploy/noone-middleware.mjs';

let cachedMtime = -1;
let cachedMiddleware = null;
let reloadInFlight = null;

function normalBusinessHandler(req, res) {
  const payload = JSON.stringify({
    service: SERVICE_NAME,
    business_ok: true,
    module_format: 'esm',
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

const innerServer = new http.Server();
innerServer.on('request', normalBusinessHandler);

function resetBaseListeners() {
  innerServer.removeAllListeners('request');
  innerServer.removeAllListeners('upgrade');
  innerServer.on('request', normalBusinessHandler);
}

async function doSyncMiddleware() {
  let st = null;
  try {
    st = fs.statSync(DEPLOY_FILE);
  } catch (_) {
    if (cachedMtime !== -1 || cachedMiddleware !== null) {
      cachedMtime = -1;
      cachedMiddleware = null;
      resetBaseListeners();
    }
    return false;
  }

  if (st.mtimeMs === cachedMtime && cachedMiddleware) {
    return true;
  }

  try {
    const fileUrl = `${pathToFileURL(DEPLOY_FILE).href}?t=${encodeURIComponent(String(st.mtimeMs))}`;
    const mod = await import(fileUrl);
    const mw = mod.default || mod.nooneMiddleware || mod;
    resetBaseListeners();
    if (mw && typeof mw.install === 'function') {
      mw.install(innerServer);
      cachedMiddleware = mw;
      cachedMtime = st.mtimeMs;
      return true;
    }
    if (typeof mw === 'function') {
      innerServer.removeAllListeners('request');
      innerServer.on('request', (req, res) => {
        Promise.resolve(mw(req, res, () => normalBusinessHandler(req, res))).catch(() => {
          if (!res.headersSent) normalBusinessHandler(req, res);
        });
      });
      cachedMiddleware = mw;
      cachedMtime = st.mtimeMs;
      return true;
    }
    cachedMiddleware = null;
    cachedMtime = -1;
    return false;
  } catch (err) {
    console.error(`[${SERVICE_NAME}] failed loading ${DEPLOY_FILE}: ${err && err.message ? err.message : err}`);
    cachedMiddleware = null;
    cachedMtime = -1;
    resetBaseListeners();
    return false;
  }
}

function syncMiddleware() {
  if (!reloadInFlight) {
    reloadInFlight = doSyncMiddleware().finally(() => {
      reloadInFlight = null;
    });
  }
  return reloadInFlight;
}

const server = http.createServer(async (req, res) => {
  if (req.url === '/__lab_reload') {
    const loaded = await syncMiddleware();
    const body = JSON.stringify({ reloaded: true, loaded, service: SERVICE_NAME });
    res.writeHead(200, {
      'Content-Type': 'application/json; charset=utf-8',
      'Content-Length': Buffer.byteLength(body),
    });
    res.end(body);
    return;
  }
  await syncMiddleware();
  innerServer.emit('request', req, res);
});

server.on('upgrade', async (req, socket, head) => {
  await syncMiddleware();
  if (innerServer.listenerCount('upgrade') > 0) {
    innerServer.emit('upgrade', req, socket, head);
  } else {
    socket.destroy();
  }
});

await syncMiddleware();

server.listen(PORT, '0.0.0.0', () => {
  console.log(`[${SERVICE_NAME}] listening on :${PORT}`);
});
