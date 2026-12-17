'use strict';

/**
 * NoOne Thin Diagnostic Collector Plugin (diag.sys_info v1.0.0) for Node.js 16+.
 * Collects raw target-side facts ONLY; all hashing, parsing, normalization, and derivation happen in Go.
 */
const os = require('os');
const v8 = require('v8');
const fs = require('fs');
const path = require('path');
const crypto = require('crypto');

function readSmall(p, max) {
  try {
    const fd = fs.openSync(p, 'r');
    try {
      const b = Buffer.allocUnsafe(max);
      const n = fs.readSync(fd, b, 0, max, 0);
      return b.subarray(0, n).toString('utf8');
    } finally {
      fs.closeSync(fd);
    }
  } catch (_) {
    return null;
  }
}

module.exports = {
  exec(args) {
    const warnings = [];
    const arg = (k, d) => {
      if (!args || args[k] === undefined || args[k] === null) return d;
      return Buffer.isBuffer(args[k]) ? (args[k].length ? args[k].toString('utf8') : d) : String(args[k]);
    };
    const ov = (k, d) => { const v = arg(k, ''); return v === '1' || v === 'true' ? true : (v === '0' || v === 'false' ? false : d); };
    const hasSec = (csv, n) => (',' + csv + ',').indexOf(',' + n + ',') !== -1;

    const scope = arg('scope', 'basic');
    const cSecs = arg('sections', '');
    const isHs = scope === 'handshake';
    const isFull = scope === 'full';
    const isCust = scope === 'custom';

    const incProc = !isHs && (!isCust || hasSec(cSecs, 'process'));
    const incCont = !isHs && (!isCust || hasSec(cSecs, 'container'));
    const incMem = !isHs && (!isCust || hasSec(cSecs, 'memory'));
    const incFs = !isHs && (!isCust || hasSec(cSecs, 'filesystem'));
    const incNet = ov('include_network', !isHs && (!isCust || hasSec(cSecs, 'network')));
    const incExt = ov('include_extensions', !isHs && (!isCust || hasSec(cSecs, 'extensions')));
    const incEnv = ov('include_env', !isHs && (!isCust || hasSec(cSecs, 'env')));
    const incSec = !isHs && (!isCust || hasSec(cSecs, 'security_context'));
    const incMounts = ov('include_mounts', isFull);
    const incDet = ov('include_runtime_details', !isHs);

    const ciphers = new Set(crypto.getCiphers().map((c) => c.toLowerCase()));
    const cryptoNative = ['hmac-sha256'];
    if (ciphers.has('aes-256-gcm')) cryptoNative.push('aes-256-gcm');
    if (ciphers.has('chacha20-poly1305')) cryptoNative.push('chacha20-poly1305');
    if (typeof crypto.diffieHellman === 'function') cryptoNative.push('x25519', 'p256');
    if (typeof crypto.verify === 'function') cryptoNative.push('ed25519');

    const tmpDir = os.tmpdir();
    let tmpW = false;
    try { fs.accessSync(tmpDir, fs.constants.W_OK); tmpW = true; } catch (_) {}
    const cwd = process.cwd();

    let tz = null;
    try { tz = Intl.DateTimeFormat().resolvedOptions().timeZone; } catch (_) {}
    const rt = {
      language: 'nodejs',
      language_version: process.version,
      implementation: 'V8 ' + (process.versions.v8 || ''),
      vendor: 'Node.js Foundation',
      sapi_or_host: 'node-eventloop',
      reactive: true,
      charset: 'UTF-8',
    };
    if (tz) rt.timezone = tz;
    if (incDet) {
      const mu = process.memoryUsage();
      const det = {
        v8_version: process.versions.v8,
        uv_version: process.versions.uv,
        openssl_version: process.versions.openssl,
        modules_abi: process.versions.modules,
        worker_threads_available: true,
        vm_available: true,
        external_bytes: mu.external,
        array_buffers_bytes: mu.arrayBuffers,
      };
      if (isFull) {
        try {
          if (typeof process._getActiveHandles === 'function') det.active_handles_count = process._getActiveHandles().length;
          if (typeof process._getActiveRequests === 'function') det.active_requests_count = process._getActiveRequests().length;
        } catch (_) {}
      }
      rt.details = { node: det };
    }

    const host = {
      hostname: os.hostname() || '',
      os_name: os.type(),
      os_version: os.release(),
      arch: process.arch,
    };
    if (!isHs) {
      host.cpu_cores = os.cpus().length;
      host.load_avg = os.loadavg();
      host.total_memory_bytes = os.totalmem();
      host.free_memory_bytes = os.freemem();
      host.uptime_sec = Math.floor(os.uptime());
    }

    const snap = {
      runtime: rt,
      host,
      capabilities: {
        memory_resident: true,
        collectible_plugin_loader: true,
        non_blocking_only: true,
        websocket_upgrade: true,
        http2_supported: true,
        http2_trailers: true,
        downstream_chunked_streaming: true,
        outbound_http: true,
        outbound_tcp: true,
        dns_resolve: true,
        exec_subprocess: true,
        fs_read: true,
        fs_write_temp: tmpW,
        crypto_native: cryptoNative,
      },
    };

    if (incProc) {
      const p = { pid: process.pid, ppid: process.ppid, uptime_sec: Math.floor(process.uptime()) };
      try { p.user = os.userInfo().username; } catch (_) { warnings.push('process.user:unavailable'); }
      if (typeof process.getuid === 'function') { p.uid = process.getuid(); p.is_privileged = (p.uid === 0); }
      if (typeof process.getgid === 'function') p.gid = process.getgid();
      try { const cu = process.cpuUsage(); p.cpu_time_ms = Math.floor((cu.user + cu.system) / 1000); } catch (_) {}
      snap.process = p;
    }

    if (incCont) snap.container = { is_container: false, runtime: 'none' };

    if (incMem) {
      const mu = process.memoryUsage();
      const hs = v8.getHeapStatistics();
      snap.memory = {
        model: 'process_heap',
        heap_used_bytes: mu.heapUsed,
        heap_committed_bytes: mu.heapTotal,
        heap_max_bytes: hs.heap_size_limit || mu.heapTotal,
        rss_bytes: mu.rss,
      };
    }

    if (incFs) {
      const f = { path_separator: path.sep, line_separator: os.EOL, working_dir: cwd, app_root: cwd, temp_dir: tmpDir, temp_writable: tmpW };
      const fileRoots = [];
      if (process.platform === 'win32') {
        const seenRoots = new Set();
        const addRoot = (candidate) => {
          const m = typeof candidate === 'string' && candidate.match(/^([A-Za-z]):/);
          if (!m) return;
          const drv = m[1].toUpperCase() + ':\\';
          if (seenRoots.has(drv)) return;
          seenRoots.add(drv);
          fileRoots.push(drv);
        };
        for (let ci = 65; ci <= 90; ci++) {
          const drv = String.fromCharCode(ci) + ':\\';
          try {
            fs.statSync(drv);
            addRoot(drv);
          } catch (e) {
            if (e && (e.code === 'EACCES' || e.code === 'EPERM')) addRoot(drv);
          }
        }
        try { addRoot(path.parse(cwd).root); } catch (_) {}
        if (fileRoots.length === 0) fileRoots.push('C:\\');
        fileRoots.sort();
      } else {
        fileRoots.push('/');
      }
      f.file_roots = fileRoots;
      if (incMounts) {
        const mounts = [];
        for (const rp of fileRoots) {
          const m = { path: rp };
          if (typeof fs.statfsSync === 'function') {
            try {
              const st = fs.statfsSync(rp);
              m.total_bytes = st.blocks * st.bsize;
              m.free_bytes = st.bavail * st.bsize;
            } catch (_) {}
          }
          mounts.push(m);
        }
        f.mounts = mounts;
      }
      snap.filesystem = f;
    }

    if (incNet) {
      const nis = os.networkInterfaces();
      const localIps = [], ifaces = [];
      for (const name of Object.keys(nis)) {
        const ips = [];
        let lo = false;
        for (const it of (nis[name] || [])) {
          if (it.internal) lo = true;
          if (it.address) { ips.push(it.address); if (!it.internal) localIps.push(it.address); }
        }
        if (isFull && ips.length > 0) ifaces.push({ name, ips, is_loopback: lo, is_up: true });
      }
      const net = { local_ips: localIps };
      if (isFull && ifaces.length > 0) net.interfaces = ifaces;
      snap.network = net;
    }

    if (incExt) {
      let mods = [];
      try {
        const starts = [];
        if (cwd) starts.push(cwd);
        if (process.argv && process.argv[1]) {
          const entryDir = path.dirname(path.resolve(process.argv[1]));
          if (entryDir && starts.indexOf(entryDir) < 0) starts.push(entryDir);
        }
        const seenDirs = {};
        let pkgRaw = null;
        for (let i = 0; i < starts.length && !pkgRaw; i++) {
          let cur = starts[i];
          for (let depth = 0; depth < 4 && cur; depth++) {
            if (seenDirs[cur]) break;
            seenDirs[cur] = true;
            pkgRaw = readSmall(path.join(cur, 'package.json'), 65536);
            if (pkgRaw) break;
            const parent = path.dirname(cur);
            if (!parent || parent === cur) break;
            cur = parent;
          }
        }
        if (pkgRaw) {
          const pkg = JSON.parse(pkgRaw);
          mods = Object.keys(Object.assign({}, pkg.dependencies || {}, pkg.optionalDependencies || {}));
        }
      } catch (_) {}
      snap.extensions = { loaded_count: mods.length, modules: mods };
    }

    if (incEnv) {
      snap.env = {};
      for (const key of Object.keys(process.env)) {
        if (process.env[key] !== undefined) snap.env[key] = String(process.env[key]);
      }
    }
    if (incSec) snap.security_context = { sandbox_restrictions: ['node_vm_sandbox'] };

    if (process.platform === 'linux' && !isHs && incCont) {
      const rl = { dockerenv: fs.existsSync('/.dockerenv') };
      let s;
      if ((s = readSmall('/proc/1/cgroup', 4096)) !== null) rl.cgroup1 = s;
      if ((s = readSmall('/sys/fs/cgroup/memory.max', 128)) !== null) rl.cg_v2_max = s;
      if ((s = readSmall('/sys/fs/cgroup/memory.current', 128)) !== null) rl.cg_v2_cur = s;
      snap.raw_linux = rl;
    }

    if (warnings.length > 0) snap.warnings = warnings;
    return { data: JSON.stringify(snap) };
  },
  close() {},
};
