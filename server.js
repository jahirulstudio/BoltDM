'use strict';

/*
 * Jahirul Download Manager - companion server
 *
 * Node.js built-in modules only. Listens on 127.0.0.1:16800 and drives a
 * local aria2c child process over JSON-RPC on 127.0.0.1:16801.
 *
 * Run:  node server.js
 * Set JDM_OPEN=1 to auto-open the UI in the default browser (start.bat does).
 */

const http = require('http');
const fs = require('fs');
const path = require('path');
const childProcess = require('child_process');
const os = require('os');
const url = require('url');

const HOST = '127.0.0.1';
const PORT = 16800;
const RPC_HOST = '127.0.0.1';
const RPC_PORT = 16801;

const BASE_DIR = __dirname;
const CONFIG_PATH = path.join(BASE_DIR, 'config.json');
const SESSION_PATH = path.join(BASE_DIR, 'aria2.session');
const UI_PATH = path.join(BASE_DIR, 'ui.html');
const UI_URL = 'http://' + HOST + ':' + PORT + '/';

// ---------------------------------------------------------------- settings

function defaultDownloadDir() {
  // os.homedir() is %USERPROFILE% on Windows and $HOME on Linux/macOS.
  return path.join(os.homedir(), 'Downloads');
}

function clampConnections(value, fallback) {
  const n = parseInt(value, 10);
  if (!Number.isFinite(n)) return fallback;
  if (n < 1) return 1;
  if (n > 32) return 32;
  return n;
}

function loadSettings() {
  const settings = { downloadDir: defaultDownloadDir(), connections: 16 };
  try {
    const raw = fs.readFileSync(CONFIG_PATH, 'utf8');
    const parsed = JSON.parse(raw);
    if (parsed && typeof parsed.downloadDir === 'string' && parsed.downloadDir.trim()) {
      settings.downloadDir = parsed.downloadDir;
    }
    if (parsed && parsed.connections !== undefined) {
      settings.connections = clampConnections(parsed.connections, settings.connections);
    }
  } catch (err) {
    // Missing or invalid config: fall through with defaults and persist them.
    if (err.code !== 'ENOENT') {
      console.error('[jdm] Could not read config.json, using defaults:', err.message);
    }
  }
  ensureDir(settings.downloadDir);
  saveSettings(settings);
  return settings;
}

function ensureDir(dir) {
  try {
    fs.mkdirSync(dir, { recursive: true });
    return true;
  } catch (err) {
    console.error('[jdm] Could not create download folder ' + dir + ':', err.message);
    return false;
  }
}

function saveSettings(settings) {
  try {
    fs.writeFileSync(
      CONFIG_PATH,
      JSON.stringify(
        { downloadDir: settings.downloadDir, connections: settings.connections },
        null,
        2
      ) + '\n',
      'utf8'
    );
  } catch (err) {
    console.error('[jdm] Could not write config.json:', err.message);
  }
}

const settings = loadSettings();

// ---------------------------------------------------------------- aria2 child

function makeSecret() {
  let out = '';
  for (let i = 0; i < 8; i++) {
    out += Math.floor(Math.random() * 0xffffffff)
      .toString(16)
      .padStart(8, '0');
  }
  return out + Date.now().toString(16);
}

const rpcSecret = makeSecret();
let aria2Child = null;
let aria2Ready = false;
let aria2Error = null;
let aria2Version = null;
let aria2RespawnCount = 0;
let shuttingDown = false;
let rpcId = 0;

function findAria2c() {
  const exeName = process.platform === 'win32' ? 'aria2c.exe' : 'aria2c';
  const beside = path.join(BASE_DIR, exeName);
  try {
    if (fs.existsSync(beside)) return beside;
  } catch (err) {
    // fall through to PATH lookup
  }
  return exeName; // resolved via PATH by the OS
}

function startAria2() {
  // aria2 expects the input file to exist; an empty file is fine.
  try {
    if (!fs.existsSync(SESSION_PATH)) fs.writeFileSync(SESSION_PATH, '', 'utf8');
  } catch (err) {
    console.error('[jdm] Could not create session file:', err.message);
  }

  const connections = String(settings.connections);
  const args = [
    '--enable-rpc=true',
    '--rpc-listen-all=false',
    '--rpc-listen-port=' + RPC_PORT,
    '--rpc-secret=' + rpcSecret,
    '--split=' + connections,
    '--max-connection-per-server=' + connections,
    '--min-split-size=1M',
    '--continue=true',
    '--max-concurrent-downloads=3',
    '--file-allocation=none',
    '--retry-wait=2',
    '--max-tries=5',
    '--connect-timeout=10',
    '--timeout=30',
    '--summary-interval=0',
    '--dir=' + settings.downloadDir,
    '--save-session=' + SESSION_PATH,
    '--input-file=' + SESSION_PATH,
    '--save-session-interval=5',
  ];

  const bin = findAria2c();
  let child;
  try {
    child = childProcess.spawn(bin, args, { stdio: ['ignore', 'pipe', 'pipe'] });
  } catch (err) {
    aria2Error = 'Failed to start aria2c: ' + err.message;
    console.error('[jdm] ' + aria2Error);
    return;
  }
  aria2Child = child;

  child.on('error', (err) => {
    aria2Ready = false;
    if (err.code === 'ENOENT') {
      aria2Error =
        'aria2c not found. Place aria2c' +
        (process.platform === 'win32' ? '.exe' : '') +
        ' beside server.js or install aria2 so it is on PATH.';
    } else {
      aria2Error = 'aria2c failed to start: ' + err.message;
    }
    console.error('[jdm] ' + aria2Error);
    if (aria2Child === child) aria2Child = null;
  });

  const spawnedAt = Date.now();
  child.on('exit', (code, signal) => {
    aria2Ready = false;
    if (aria2Child === child) aria2Child = null;
    if (!shuttingDown) {
      aria2Error =
        'aria2c exited unexpectedly (code ' + code + (signal ? ', signal ' + signal : '') + ').';
      console.error('[jdm] ' + aria2Error);
      // Fast exit right after spawn usually means the RPC port was still
      // held by a previous aria2c that is shutting down. Retry a few times.
      if (Date.now() - spawnedAt < 5000 && aria2RespawnCount < 6) {
        aria2RespawnCount += 1;
        console.log('[jdm] Retrying aria2c start (' + aria2RespawnCount + '/6)...');
        setTimeout(() => {
          if (!shuttingDown && !aria2Child) startAria2();
        }, 1000);
      }
    }
  });

  if (child.stdout) {
    child.stdout.on('data', (chunk) => {
      const text = String(chunk).trim();
      if (text) console.log('[aria2] ' + text);
    });
  }
  if (child.stderr) {
    child.stderr.on('data', (chunk) => {
      const text = String(chunk).trim();
      if (text) console.error('[aria2] ' + text);
    });
  }

  waitForRpc(0);
}

function waitForRpc(attempt) {
  if (shuttingDown || !aria2Child) return;
  rpc('aria2.getVersion', [])
    .then((result) => {
      aria2Ready = true;
      aria2Error = null;
      aria2RespawnCount = 0;
      aria2Version = result && result.version ? String(result.version) : null;
      console.log('[jdm] aria2c ready' + (aria2Version ? ' (version ' + aria2Version + ')' : '') + '.');
    })
    .catch(() => {
      if (attempt < 40 && aria2Child && !shuttingDown) {
        setTimeout(() => waitForRpc(attempt + 1), 250);
      } else if (aria2Child && !shuttingDown) {
        aria2Error = 'aria2c started but its RPC interface did not respond.';
        console.error('[jdm] ' + aria2Error);
      }
    });
}

function rpc(method, params) {
  return new Promise((resolve, reject) => {
    if (!aria2Child) {
      reject(new Error(aria2Error || 'aria2c is not running.'));
      return;
    }
    const body = JSON.stringify({
      jsonrpc: '2.0',
      id: String(++rpcId),
      method: method,
      params: ['token:' + rpcSecret].concat(params || []),
    });
    const req = http.request(
      {
        host: RPC_HOST,
        port: RPC_PORT,
        path: '/jsonrpc',
        method: 'POST',
        headers: {
          'Content-Type': 'application/json',
          'Content-Length': Buffer.byteLength(body),
        },
        timeout: 5000,
      },
      (res) => {
        let data = '';
        res.setEncoding('utf8');
        res.on('data', (chunk) => {
          data += chunk;
        });
        res.on('end', () => {
          let parsed;
          try {
            parsed = JSON.parse(data);
          } catch (err) {
            reject(new Error('Invalid response from aria2 RPC.'));
            return;
          }
          if (parsed.error) {
            reject(new Error(parsed.error.message || 'aria2 RPC error.'));
            return;
          }
          resolve(parsed.result);
        });
      }
    );
    req.on('timeout', () => {
      req.destroy(new Error('aria2 RPC request timed out.'));
    });
    req.on('error', (err) => reject(err));
    req.write(body);
    req.end();
  });
}

async function rpcOrNull(method, params) {
  try {
    return await rpc(method, params);
  } catch (err) {
    return null;
  }
}

async function shutdownAria2() {
  shuttingDown = true;
  const child = aria2Child;
  if (!child) return;
  await rpcOrNull('aria2.saveSession', []);
  await rpcOrNull('aria2.shutdown', []);
  await new Promise((resolve) => {
    let done = false;
    const finish = () => {
      if (!done) {
        done = true;
        resolve();
      }
    };
    child.once('exit', finish);
    setTimeout(() => {
      try {
        child.kill();
      } catch (err) {
        // already gone
      }
      setTimeout(finish, 500);
    }, 3000);
  });
  aria2Ready = false;
  aria2Child = null;
}

// ---------------------------------------------------------------- downloads mapping

function toInt(value) {
  const n = parseInt(value, 10);
  return Number.isFinite(n) ? n : 0;
}

function nameFromUri(uri) {
  if (!uri) return '';
  try {
    const parsed = new url.URL(uri);
    const parts = parsed.pathname.split('/').filter(Boolean);
    if (parts.length) return decodeURIComponent(parts[parts.length - 1]);
  } catch (err) {
    // not a parseable URL
  }
  return '';
}

function mapDownload(d) {
  const file = d.files && d.files.length ? d.files[0] : {};
  const uri = file.uris && file.uris.length ? file.uris[0].uri : '';
  let name = '';
  if (file.path) name = path.basename(file.path);
  if (!name) name = nameFromUri(uri);
  if (!name) name = 'download';

  const totalLength = toInt(d.totalLength);
  const completedLength = toInt(d.completedLength);
  const downloadSpeed = toInt(d.downloadSpeed);
  let etaSeconds = null;
  if (downloadSpeed > 0 && totalLength > completedLength) {
    etaSeconds = Math.ceil((totalLength - completedLength) / downloadSpeed);
  } else if (totalLength > 0 && completedLength >= totalLength) {
    etaSeconds = 0;
  }

  return {
    gid: d.gid || '',
    name: name,
    url: uri || '',
    status: d.status || 'waiting',
    totalLength: totalLength,
    completedLength: completedLength,
    downloadSpeed: downloadSpeed,
    etaSeconds: etaSeconds,
    dir: d.dir || settings.downloadDir,
    errorMessage: d.errorMessage || '',
  };
}

async function listDownloads() {
  const active = (await rpc('aria2.tellActive', [])) || [];
  const waiting = (await rpc('aria2.tellWaiting', [0, 1000])) || [];
  const stopped = (await rpc('aria2.tellStopped', [0, 1000])) || [];
  return active.concat(waiting, stopped).map(mapDownload);
}

// ---------------------------------------------------------------- HTTP helpers

function sendJson(res, statusCode, obj) {
  const body = JSON.stringify(obj);
  res.writeHead(statusCode, {
    'Content-Type': 'application/json; charset=utf-8',
    'Content-Length': Buffer.byteLength(body),
    'Access-Control-Allow-Origin': '*',
    'Access-Control-Allow-Methods': 'GET, POST, OPTIONS',
    'Access-Control-Allow-Headers': 'Content-Type',
    'Cache-Control': 'no-store',
  });
  res.end(body);
}

function sendError(res, statusCode, message) {
  sendJson(res, statusCode, { ok: false, error: String(message || 'Unknown error.') });
}

function readJsonBody(req) {
  return new Promise((resolve, reject) => {
    let data = '';
    req.setEncoding('utf8');
    req.on('data', (chunk) => {
      data += chunk;
      if (data.length > 1024 * 1024) {
        reject(new Error('Request body too large.'));
        req.destroy();
      }
    });
    req.on('end', () => {
      if (!data.trim()) {
        resolve({});
        return;
      }
      try {
        resolve(JSON.parse(data));
      } catch (err) {
        reject(new Error('Invalid JSON body.'));
      }
    });
    req.on('error', reject);
  });
}

function sanitizeFilename(name) {
  if (typeof name !== 'string') return '';
  const cleaned = name.replace(/\\/g, '/');
  const base = path.posix.basename(cleaned).trim();
  return base;
}

function buildHeaderArray(body) {
  const headers = [];
  if (typeof body.cookies === 'string' && body.cookies.trim()) {
    headers.push('Cookie: ' + body.cookies.trim());
  }
  if (typeof body.referer === 'string' && body.referer.trim()) {
    headers.push('Referer: ' + body.referer.trim());
  }
  if (Array.isArray(body.headers)) {
    body.headers.forEach((h) => {
      if (typeof h === 'string' && h.trim()) headers.push(h.trim());
    });
  } else if (body.headers && typeof body.headers === 'object') {
    Object.keys(body.headers).forEach((key) => {
      const value = body.headers[key];
      if (value !== undefined && value !== null && String(value).trim()) {
        headers.push(key + ': ' + String(value).trim());
      }
    });
  }
  return headers;
}

// ---------------------------------------------------------------- API handlers

async function handleStatus(req, res) {
  let active = 0;
  let waiting = 0;
  let stopped = 0;
  let totalSpeed = 0;
  let aria2 = false;

  if (aria2Child) {
    try {
      const stat = await rpc('aria2.getGlobalStat', []);
      aria2 = true;
      aria2Ready = true;
      aria2Error = null;
      active = toInt(stat.numActive);
      waiting = toInt(stat.numWaiting);
      stopped = toInt(stat.numStopped);
      totalSpeed = toInt(stat.downloadSpeed);
      if (!aria2Version) {
        const version = await rpcOrNull('aria2.getVersion', []);
        if (version && version.version) aria2Version = String(version.version);
      }
    } catch (err) {
      aria2 = false;
      aria2Ready = false;
      if (!aria2Error) aria2Error = 'aria2 RPC is not responding: ' + err.message;
    }
  }

  sendJson(res, 200, {
    ok: true,
    aria2: aria2,
    active: active,
    waiting: waiting,
    stopped: stopped,
    totalSpeed: totalSpeed,
    version: aria2 ? aria2Version : null,
    error: aria2 ? null : aria2Error || 'aria2c is not running.',
  });
}

async function handleDownloads(req, res) {
  if (!aria2Child) {
    sendJson(res, 200, {
      downloads: [],
      aria2: false,
      error: aria2Error || 'aria2c is not running.',
    });
    return;
  }
  try {
    const downloads = await listDownloads();
    sendJson(res, 200, { downloads: downloads });
  } catch (err) {
    sendError(res, 502, 'Could not list downloads: ' + err.message);
  }
}

async function handleAdd(req, res) {
  let body;
  try {
    body = await readJsonBody(req);
  } catch (err) {
    sendError(res, 400, err.message);
    return;
  }
  const targetUrl = typeof body.url === 'string' ? body.url.trim() : '';
  if (!targetUrl) {
    sendError(res, 400, 'A download url is required.');
    return;
  }
  if (!aria2Child) {
    sendError(res, 503, aria2Error || 'aria2c is not running.');
    return;
  }

  ensureDir(settings.downloadDir);
  const connections = String(settings.connections);
  const options = {
    dir: settings.downloadDir,
    split: connections,
    'max-connection-per-server': connections,
    'min-split-size': '1M',
    continue: 'true',
  };
  const filename = sanitizeFilename(body.filename);
  if (filename) options.out = filename;
  const headers = buildHeaderArray(body);
  if (headers.length) options.header = headers;

  try {
    const gid = await rpc('aria2.addUri', [[targetUrl], options]);
    sendJson(res, 200, { ok: true, gid: gid });
  } catch (err) {
    sendError(res, 502, 'aria2 could not add the download: ' + err.message);
  }
}

async function handleGidAction(req, res, action) {
  let body;
  try {
    body = await readJsonBody(req);
  } catch (err) {
    sendError(res, 400, err.message);
    return;
  }
  const gid = typeof body.gid === 'string' ? body.gid.trim() : '';
  if (!gid) {
    sendError(res, 400, 'A gid is required.');
    return;
  }
  if (!aria2Child) {
    sendError(res, 503, aria2Error || 'aria2c is not running.');
    return;
  }

  try {
    if (action === 'pause') {
      await rpc('aria2.pause', [gid]);
    } else if (action === 'resume') {
      await rpc('aria2.unpause', [gid]);
    } else if (action === 'remove') {
      await removeDownload(gid, body.deleteFile === true);
    }
    sendJson(res, 200, { ok: true, gid: gid });
  } catch (err) {
    sendError(res, 502, 'aria2 ' + action + ' failed: ' + err.message);
  }
}

async function removeDownload(gid, deleteFile) {
  let status = null;
  let filePath = '';
  const info = await rpcOrNull('aria2.tellStatus', [gid]);
  if (info) {
    status = info.status || null;
    if (info.files && info.files.length && info.files[0].path) {
      filePath = info.files[0].path;
    }
  }

  const isStopped = status === 'complete' || status === 'error' || status === 'removed';
  if (isStopped) {
    await rpc('aria2.removeDownloadResult', [gid]);
  } else {
    await rpc('aria2.remove', [gid]);
    // After remove, the entry becomes "removed"; clear it from the list too.
    await rpcOrNull('aria2.removeDownloadResult', [gid]);
  }

  if (deleteFile && filePath) {
    deleteFileQuietly(filePath);
    deleteFileQuietly(filePath + '.aria2');
  }
}

function deleteFileQuietly(filePath) {
  try {
    fs.unlinkSync(filePath);
  } catch (err) {
    if (err.code !== 'ENOENT') {
      console.error('[jdm] Could not delete ' + filePath + ':', err.message);
    }
  }
}

function handleGetSettings(req, res) {
  sendJson(res, 200, {
    downloadDir: settings.downloadDir,
    connections: settings.connections,
  });
}

async function handlePostSettings(req, res) {
  let body;
  try {
    body = await readJsonBody(req);
  } catch (err) {
    sendError(res, 400, err.message);
    return;
  }

  if (typeof body.downloadDir === 'string' && body.downloadDir.trim()) {
    const dir = body.downloadDir.trim();
    if (!ensureDir(dir)) {
      sendError(res, 400, 'Could not create download folder: ' + dir);
      return;
    }
    settings.downloadDir = dir;
  }
  if (body.connections !== undefined) {
    settings.connections = clampConnections(body.connections, settings.connections);
  }
  saveSettings(settings);

  if (aria2Child) {
    const connections = String(settings.connections);
    await rpcOrNull('aria2.changeGlobalOption', [
      {
        split: connections,
        'max-connection-per-server': connections,
        dir: settings.downloadDir,
      },
    ]);
  }

  sendJson(res, 200, {
    ok: true,
    downloadDir: settings.downloadDir,
    connections: settings.connections,
  });
}

function handleShutdown(req, res) {
  sendJson(res, 200, { ok: true });
  setTimeout(() => {
    shutdownAria2()
      .catch(() => {})
      .then(() => {
        server.close(() => process.exit(0));
        setTimeout(() => process.exit(0), 1000).unref();
      });
  }, 50);
}

function handleUi(req, res) {
  fs.readFile(UI_PATH, 'utf8', (err, html) => {
    if (err) {
      res.writeHead(500, { 'Content-Type': 'text/plain; charset=utf-8' });
      res.end('ui.html is missing beside server.js.');
      return;
    }
    res.writeHead(200, {
      'Content-Type': 'text/html; charset=utf-8',
      'Cache-Control': 'no-store',
    });
    res.end(html);
  });
}

// ---------------------------------------------------------------- server

const server = http.createServer((req, res) => {
  (async () => {
    try {
      const parsed = new url.URL(req.url || '/', UI_URL);
      const pathname = parsed.pathname;

      if (req.method === 'OPTIONS') {
        res.writeHead(204, {
          'Access-Control-Allow-Origin': '*',
          'Access-Control-Allow-Methods': 'GET, POST, OPTIONS',
          'Access-Control-Allow-Headers': 'Content-Type',
        });
        res.end();
        return;
      }

      if (req.method === 'GET' && (pathname === '/' || pathname === '/index.html' || pathname === '/ui.html')) {
        handleUi(req, res);
        return;
      }
      if (req.method === 'GET' && pathname === '/api/status') {
        await handleStatus(req, res);
        return;
      }
      if (req.method === 'GET' && pathname === '/api/downloads') {
        await handleDownloads(req, res);
        return;
      }
      if (req.method === 'GET' && pathname === '/api/settings') {
        handleGetSettings(req, res);
        return;
      }
      if (req.method === 'POST' && pathname === '/api/add') {
        await handleAdd(req, res);
        return;
      }
      if (req.method === 'POST' && pathname === '/api/pause') {
        await handleGidAction(req, res, 'pause');
        return;
      }
      if (req.method === 'POST' && pathname === '/api/resume') {
        await handleGidAction(req, res, 'resume');
        return;
      }
      if (req.method === 'POST' && pathname === '/api/remove') {
        await handleGidAction(req, res, 'remove');
        return;
      }
      if (req.method === 'POST' && pathname === '/api/settings') {
        await handlePostSettings(req, res);
        return;
      }
      if (req.method === 'POST' && pathname === '/api/shutdown') {
        handleShutdown(req, res);
        return;
      }

      sendError(res, 404, 'Not found: ' + req.method + ' ' + pathname);
    } catch (err) {
      console.error('[jdm] Request failed:', err);
      if (!res.headersSent) sendError(res, 500, 'Internal error: ' + err.message);
      else res.end();
    }
  })();
});

server.on('error', (err) => {
  console.error('[jdm] Server error:', err.message);
});

function openBrowser() {
  if (process.env.JDM_OPEN !== '1') return;
  try {
    let child;
    if (process.platform === 'win32') {
      child = childProcess.spawn('cmd', ['/c', 'start', '', UI_URL], {
        detached: true,
        stdio: 'ignore',
      });
    } else if (process.platform === 'darwin') {
      child = childProcess.spawn('open', [UI_URL], { detached: true, stdio: 'ignore' });
    } else {
      child = childProcess.spawn('xdg-open', [UI_URL], { detached: true, stdio: 'ignore' });
    }
    child.on('error', () => {});
    child.unref();
  } catch (err) {
    // Best effort only; the printed URL still works.
  }
}

function gracefulExit() {
  shutdownAria2()
    .catch(() => {})
    .then(() => process.exit(0));
}

process.on('SIGINT', gracefulExit);
process.on('SIGTERM', gracefulExit);
process.on('unhandledRejection', (err) => {
  console.error('[jdm] Unhandled rejection:', err && err.message ? err.message : err);
});

startAria2();

let listenAttempts = 0;
function listenWithRetry() {
  server.listen(PORT, HOST, () => {
    console.log('[jdm] Jahirul Download Manager UI: ' + UI_URL);
    console.log('[jdm] Download folder: ' + settings.downloadDir);
    console.log('[jdm] Connections per download: ' + settings.connections);
    if (!aria2Child && aria2Error) console.log('[jdm] ' + aria2Error);
    openBrowser();
  });
}
server.on('error', (err) => {
  if (err && err.code === 'EADDRINUSE' && listenAttempts < 10 && !shuttingDown) {
    listenAttempts += 1;
    console.log('[jdm] Port ' + PORT + ' busy, retrying (' + listenAttempts + '/10)...');
    setTimeout(listenWithRetry, 500);
  }
});
listenWithRetry();
