'use strict';
const fs = require('fs');
const crypto = require('crypto');
const API = 'http://127.0.0.1:16800';
const URL = 'http://127.0.0.1:18080/testfile.bin';
const EXPECTED_SHA = '8bb7390b79b48ca24354ca16de9a869c75ded3bb9a24a01befdd53481d4309fe';
const DL = '/home/hatch/workspace/download-manager/test/downloads';

async function j(path, opts) {
  const r = await fetch(API + path, opts);
  const t = await r.text();
  try { return JSON.parse(t); } catch { throw new Error(path + ' -> ' + r.status + ' ' + t); }
}
const post = (path, body) => j(path, { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body || {}) });
const sleep = ms => new Promise(r => setTimeout(r, ms));

async function waitStatus(gid, want, timeoutMs) {
  const t0 = Date.now();
  let last = null;
  while (Date.now() - t0 < timeoutMs) {
    const { downloads } = await j('/api/downloads');
    const d = downloads.find(x => x.gid === gid);
    if (d) {
      last = d;
      if (want.includes(d.status)) return { d, ms: Date.now() - t0 };
      if (d.status === 'error') throw new Error('download error: ' + JSON.stringify(d));
    }
    await sleep(500);
  }
  throw new Error('timeout waiting ' + want + ' last=' + JSON.stringify(last));
}

function sha(file) {
  return crypto.createHash('sha256').update(fs.readFileSync(file)).digest('hex');
}

(async () => {
  const out = {};
  // --- Segmentation: 1 connection ---
  await post('/api/settings', { downloadDir: DL, connections: 1 });
  let t0 = Date.now();
  let { gid } = await post('/api/add', { url: URL, filename: 'test-1conn.bin' });
  let r = await waitStatus(gid, ['complete'], 120000);
  out.oneConn = { seconds: (Date.now() - t0) / 1000, gid };
  out.oneConn.shaOk = sha(DL + '/test-1conn.bin') === EXPECTED_SHA;

  // --- Segmentation: 16 connections ---
  await post('/api/settings', { connections: 16 });
  t0 = Date.now();
  ({ gid } = await post('/api/add', { url: URL, filename: 'test-16conn.bin' }));
  r = await waitStatus(gid, ['complete'], 120000);
  out.sixteenConn = { seconds: (Date.now() - t0) / 1000, gid };
  out.sixteenConn.shaOk = sha(DL + '/test-16conn.bin') === EXPECTED_SHA;

  // --- API surface: list / pause / resume / remove ---
  const list = await j('/api/downloads');
  out.apiListCount = list.downloads.length;
  await post('/api/settings', { connections: 1 });
  ({ gid } = await post('/api/add', { url: URL, filename: 'test-resume.bin' }));
  // wait until ~20% done then pause
  while (true) {
    const { downloads } = await j('/api/downloads');
    const d = downloads.find(x => x.gid === gid);
    if (d && d.completedLength > 12 * 1024 * 1024) break;
    await sleep(300);
  }
  await post('/api/pause', { gid });
  r = await waitStatus(gid, ['paused'], 15000);
  out.pausedAtBytes = r.d.completedLength;
  out.resumeGid = gid;
  fs.writeFileSync('/home/hatch/workspace/download-manager/test/resume-gid.txt', gid);
  console.log(JSON.stringify(out, null, 2));
})().catch(e => { console.error('TEST FAIL:', e.message); process.exit(1); });
