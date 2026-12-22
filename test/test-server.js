'use strict';

/*
 * Local test server for the download manager prototype.
 *
 * Serves a generated 64 MB file (testfile.bin beside this script) with
 * HEAD and Range (206) support. Each connection is throttled to a
 * configurable rate so multi-connection speed-up can be measured.
 *
 * Run:  node test-server.js [--throttle=<bytes-per-second>]
 *       THROTTLE_BPS=1048576 node test-server.js
 * Default throttle: 2 MB/s per connection (2097152 bytes/s). 0 = unlimited.
 *
 * URL:  http://127.0.0.1:18080/testfile.bin
 */

const http = require('http');
const fs = require('fs');
const path = require('path');
const crypto = require('crypto');

const HOST = '127.0.0.1';
const PORT = 18080;
const FILE_SIZE = 64 * 1024 * 1024; // 64 MB
const FILE_PATH = path.join(__dirname, 'testfile.bin');
const FILE_URL_PATH = '/testfile.bin';
const DEFAULT_THROTTLE_BPS = 2 * 1024 * 1024; // 2 MB/s per connection
const CHUNK_SIZE = 64 * 1024;

function parseThrottle() {
  const args = process.argv.slice(2);
  for (let i = 0; i < args.length; i++) {
    if (args[i].indexOf('--throttle=') === 0) {
      return parseRate(args[i].slice('--throttle='.length));
    }
    if (args[i] === '--throttle' && args[i + 1]) {
      return parseRate(args[i + 1]);
    }
  }
  if (process.env.THROTTLE_BPS) return parseRate(process.env.THROTTLE_BPS);
  if (process.env.TEST_THROTTLE_BPS) return parseRate(process.env.TEST_THROTTLE_BPS);
  return DEFAULT_THROTTLE_BPS;
}

function parseRate(value) {
  const n = parseInt(value, 10);
  if (!Number.isFinite(n) || n < 0) return DEFAULT_THROTTLE_BPS;
  return n;
}

const throttleBps = parseThrottle();

// ------------------------------------------------------------ file generation

function generateFile() {
  // Deterministic pseudo-random data (xorshift32) so the file content and
  // its sha256 are the same on every machine.
  let state = 0x9e3779b9;
  function nextByte() {
    state ^= state << 13;
    state ^= state >>> 17;
    state ^= state << 5;
    state = state >>> 0;
    return state & 0xff;
  }
  const fd = fs.openSync(FILE_PATH, 'w');
  try {
    const buffer = Buffer.alloc(CHUNK_SIZE);
    let written = 0;
    while (written < FILE_SIZE) {
      const n = Math.min(CHUNK_SIZE, FILE_SIZE - written);
      for (let i = 0; i < n; i++) buffer[i] = nextByte();
      fs.writeSync(fd, buffer, 0, n);
      written += n;
    }
  } finally {
    fs.closeSync(fd);
  }
}

function hashFile() {
  return new Promise((resolve, reject) => {
    const hash = crypto.createHash('sha256');
    const stream = fs.createReadStream(FILE_PATH);
    stream.on('data', (chunk) => hash.update(chunk));
    stream.on('end', () => resolve(hash.digest('hex')));
    stream.on('error', reject);
  });
}

async function ensureFile() {
  let needGenerate = true;
  try {
    const stat = fs.statSync(FILE_PATH);
    if (stat.size === FILE_SIZE) needGenerate = false;
  } catch (err) {
    needGenerate = true;
  }
  if (needGenerate) {
    console.log('[test-server] Generating ' + FILE_PATH + ' (' + FILE_SIZE + ' bytes)...');
    generateFile();
  }
  const sha256 = await hashFile();
  console.log('[test-server] File: ' + FILE_PATH);
  console.log('[test-server] Size: ' + FILE_SIZE + ' bytes');
  console.log('[test-server] SHA256: ' + sha256);
  return sha256;
}

// ------------------------------------------------------------ range handling

function parseRange(rangeHeader) {
  // Returns { start, end } inclusive, 'invalid', or null (serve full file).
  if (!rangeHeader) return null;
  if (rangeHeader.indexOf(',') !== -1) return null; // multi-range: serve full file
  const match = /^bytes=(\d*)-(\d*)$/.exec(rangeHeader.trim());
  if (!match) return null;
  const startText = match[1];
  const endText = match[2];
  if (startText === '' && endText === '') return null;

  let start;
  let end;
  if (startText === '') {
    // Suffix range: last N bytes.
    const suffixLength = parseInt(endText, 10);
    if (!Number.isFinite(suffixLength) || suffixLength <= 0) return 'invalid';
    start = Math.max(0, FILE_SIZE - suffixLength);
    end = FILE_SIZE - 1;
  } else {
    start = parseInt(startText, 10);
    end = endText === '' ? FILE_SIZE - 1 : parseInt(endText, 10);
    if (end >= FILE_SIZE) end = FILE_SIZE - 1;
  }
  if (!Number.isFinite(start) || !Number.isFinite(end) || start > end || start >= FILE_SIZE) {
    return 'invalid';
  }
  return { start: start, end: end };
}

// ------------------------------------------------------------ throttled send

function sendFile(req, res, start, end, isHead, statusCode) {
  const length = end - start + 1;
  const headers = {
    'Content-Type': 'application/octet-stream',
    'Content-Disposition': 'attachment; filename="testfile.bin"',
    'Accept-Ranges': 'bytes',
    'Content-Length': length,
  };
  if (statusCode === 206) {
    headers['Content-Range'] = 'bytes ' + start + '-' + end + '/' + FILE_SIZE;
  }
  res.writeHead(statusCode, headers);

  if (isHead) {
    res.end();
    return;
  }

  const stream = fs.createReadStream(FILE_PATH, {
    start: start,
    end: end,
    highWaterMark: CHUNK_SIZE,
  });
  let timer = null;
  let closed = false;

  function cleanup() {
    closed = true;
    if (timer) clearTimeout(timer);
    stream.destroy();
  }
  res.on('close', cleanup);
  req.on('aborted', cleanup);

  stream.on('data', (chunk) => {
    stream.pause();
    if (closed) return;
    const canContinue = res.write(chunk);
    const delay = throttleBps > 0 ? Math.max(1, Math.round((chunk.length / throttleBps) * 1000)) : 0;
    const resume = () => {
      if (!closed) stream.resume();
    };
    if (!canContinue) {
      res.once('drain', () => {
        timer = setTimeout(resume, delay);
      });
    } else {
      timer = setTimeout(resume, delay);
    }
  });
  stream.on('end', () => {
    if (!closed) res.end();
  });
  stream.on('error', (err) => {
    console.error('[test-server] Read error:', err.message);
    if (!closed) res.destroy();
  });
}

// ------------------------------------------------------------ server

let activeConnections = 0;
let totalConnections = 0;

const server = http.createServer((req, res) => {
  const pathname = (req.url || '/').split('?')[0];
  const isFilePath = pathname === FILE_URL_PATH || pathname === '/';

  if (!isFilePath) {
    res.writeHead(404, { 'Content-Type': 'text/plain; charset=utf-8' });
    res.end('Not found. Use ' + FILE_URL_PATH + '\n');
    return;
  }
  if (req.method !== 'GET' && req.method !== 'HEAD') {
    res.writeHead(405, { 'Content-Type': 'text/plain; charset=utf-8' });
    res.end('Method not allowed.\n');
    return;
  }

  activeConnections++;
  totalConnections++;
  const connectionId = totalConnections;
  const rangeHeader = req.headers.range || '';
  console.log(
    '[test-server] #' + connectionId + ' ' + req.method + ' ' + pathname +
    (rangeHeader ? ' Range: ' + rangeHeader : ' (full file)') +
    ' | active connections: ' + activeConnections
  );

  let counted = true;
  res.on('close', () => {
    if (counted) {
      counted = false;
      activeConnections--;
      console.log(
        '[test-server] #' + connectionId + ' closed | active connections: ' + activeConnections
      );
    }
  });

  const range = parseRange(rangeHeader);
  if (range === 'invalid') {
    res.writeHead(416, {
      'Content-Range': 'bytes */' + FILE_SIZE,
      'Content-Type': 'text/plain; charset=utf-8',
    });
    res.end('Range not satisfiable.\n');
    return;
  }
  if (range) {
    sendFile(req, res, range.start, range.end, req.method === 'HEAD', 206);
  } else {
    sendFile(req, res, 0, FILE_SIZE - 1, req.method === 'HEAD', 200);
  }
});

server.on('error', (err) => {
  console.error('[test-server] Server error:', err.message);
  process.exit(1);
});

ensureFile()
  .then(() => {
    server.listen(PORT, HOST, () => {
      console.log('[test-server] Listening on http://' + HOST + ':' + PORT + FILE_URL_PATH);
      console.log(
        '[test-server] Throttle per connection: ' +
        (throttleBps > 0 ? throttleBps + ' bytes/s' : 'unlimited')
      );
    });
  })
  .catch((err) => {
    console.error('[test-server] Failed to prepare test file:', err.message);
    process.exit(1);
  });
