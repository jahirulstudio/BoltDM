// Generates icons/icon16.png, icon48.png, icon128.png with a minimal
// hand-rolled PNG encoder (Node built-ins only: zlib for DEFLATE).
// Artwork: solid dark rounded square with a white down arrow drawn as
// rectangles / a triangle in raw RGBA pixels. Mirrors icons/icon.svg.
"use strict";
const fs = require("fs");
const path = require("path");
const zlib = require("zlib");

// --- CRC32 (PNG polynomial) -------------------------------------------------
const CRC_TABLE = (() => {
  const table = new Int32Array(256);
  for (let n = 0; n < 256; n++) {
    let c = n;
    for (let k = 0; k < 8; k++) c = c & 1 ? 0xedb88320 ^ (c >>> 1) : c >>> 1;
    table[n] = c;
  }
  return table;
})();

function crc32(buf) {
  let c = 0xffffffff;
  for (let i = 0; i < buf.length; i++) c = CRC_TABLE[(c ^ buf[i]) & 0xff] ^ (c >>> 8);
  return (c ^ 0xffffffff) >>> 0;
}

function chunk(type, data) {
  const len = Buffer.alloc(4);
  len.writeUInt32BE(data.length, 0);
  const typeBuf = Buffer.from(type, "ascii");
  const crc = Buffer.alloc(4);
  crc.writeUInt32BE(crc32(Buffer.concat([typeBuf, data])), 0);
  return Buffer.concat([len, typeBuf, data, crc]);
}

function encodePng(width, height, rgba) {
  const signature = Buffer.from([137, 80, 78, 71, 13, 10, 26, 10]);
  const ihdr = Buffer.alloc(13);
  ihdr.writeUInt32BE(width, 0);
  ihdr.writeUInt32BE(height, 4);
  ihdr[8] = 8; // bit depth
  ihdr[9] = 6; // color type 6 = RGBA
  ihdr[10] = 0; // compression
  ihdr[11] = 0; // filter
  ihdr[12] = 0; // interlace
  // Raw scanlines: filter byte 0 (None) before each row.
  const stride = width * 4;
  const raw = Buffer.alloc((stride + 1) * height);
  for (let y = 0; y < height; y++) {
    raw[y * (stride + 1)] = 0;
    rgba.copy(raw, y * (stride + 1) + 1, y * stride, (y + 1) * stride);
  }
  const idat = zlib.deflateSync(raw, { level: 9 });
  return Buffer.concat([signature, chunk("IHDR", ihdr), chunk("IDAT", idat), chunk("IEND", Buffer.alloc(0))]);
}

// --- Drawing ----------------------------------------------------------------
// Coordinates are authored on a 128 grid and scaled to the target size.
function drawIcon(size) {
  const rgba = Buffer.alloc(size * size * 4);
  const scale = size / 128;
  const dark = [17, 24, 39, 255]; // #111827
  const white = [255, 255, 255, 255];

  function setPx(x, y, color) {
    if (x < 0 || y < 0 || x >= size || y >= size) return;
    const i = (y * size + x) * 4;
    rgba[i] = color[0];
    rgba[i + 1] = color[1];
    rgba[i + 2] = color[2];
    rgba[i + 3] = color[3];
  }

  function inRoundedSquare(x, y) {
    // Square from 4..124 on the 128 grid, corner radius 24.
    const gx = x / scale;
    const gy = y / scale;
    if (gx < 4 || gx > 124 || gy < 4 || gy > 124) return false;
    const r = 24;
    const cx = Math.max(4 + r, Math.min(124 - r, gx));
    const cy = Math.max(4 + r, Math.min(124 - r, gy));
    const dx = gx - cx;
    const dy = gy - cy;
    return dx * dx + dy * dy <= r * r;
  }

  function inRect(x, y, x0, y0, x1, y1) {
    const gx = x / scale;
    const gy = y / scale;
    return gx >= x0 && gx <= x1 && gy >= y0 && gy <= y1;
  }

  function inArrowHead(x, y) {
    // Triangle with vertices (34,62), (94,62), (64,96) on the 128 grid.
    const gx = x / scale;
    const gy = y / scale;
    if (gy < 62 || gy > 96) return false;
    const t = (gy - 62) / (96 - 62); // 0 at top edge, 1 at tip
    const halfWidth = 30 * (1 - t);
    return Math.abs(gx - 64) <= halfWidth;
  }

  for (let y = 0; y < size; y++) {
    for (let x = 0; x < size; x++) {
      if (!inRoundedSquare(x, y)) continue; // transparent outside
      let color = dark;
      if (
        inRect(x, y, 56, 26, 72, 70) || // arrow shaft
        inArrowHead(x, y) || // arrow head
        inRect(x, y, 34, 100, 94, 108) // base bar
      ) {
        color = white;
      }
      setPx(x, y, color);
    }
  }
  return encodePng(size, size, rgba);
}

const outDir = path.join(__dirname, "icons");
fs.mkdirSync(outDir, { recursive: true });
for (const size of [16, 48, 128]) {
  const png = drawIcon(size);
  const file = path.join(outDir, `icon${size}.png`);
  fs.writeFileSync(file, png);
  const magicOk = png[0] === 0x89 && png[1] === 0x50 && png[2] === 0x4e && png[3] === 0x47;
  console.log(`${file}: ${png.length} bytes, PNG magic ${magicOk ? "OK" : "BAD"}`);
  if (!magicOk) process.exitCode = 1;
}
