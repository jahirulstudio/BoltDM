# Download Manager — Binaries Report

Date: 2026-12-17 (Asia/Dhaka)
Sources: official only — github.com/aria2 releases, nodejs.org dist, Ubuntu noble archive (azure.archive.ubuntu.com, the system-configured apt mirror) for Linux .debs.

## 1. Linux aria2 (for testing)

- Method: `apt-get update && apt-get install -y aria2` was attempted first; apt update timed out twice on the duplicate azure+cogentco mirror config before lists committed. Fell back to the task-approved local extraction: downloaded the exact Ubuntu noble .debs from the system apt archive, verified SHA256 against the noble Packages index, extracted with `dpkg -x` into `tools/linux-aria2/`. No system packages were installed or changed.
- Packages (Ubuntu noble, amd64):
  - aria2 1.37.0+debian-1build3 — `pool/universe/a/aria2/aria2_1.37.0+debian-1build3_amd64.deb` — SHA256 `693a587e27898f8de0b69fc6a814cdac3acac01566656a4e0acefd46c453e727` (verified OK)
  - libaria2-0 1.37.0+debian-1build3 — SHA256 `1abd3db320f0717597f65b7d2fb4fa16aa6ff80f45c143478717b46b96303e25` (verified OK)
  - libssh2-1t64 1.11.0-4.1build2 — SHA256 `79d66dc67390c4531d28921ee62884e59dc3a32c64b405635d65fbfb65fd4964` (verified OK)
  - libcares2 1.27.0-1.0ubuntu1 — SHA256 `f84475f79e5b95c4caf98a7aef781bada3de44e9db05438b45b231da8fc7fc04` (verified OK)
- Real binary: `tools/linux-aria2/usr/bin/aria2c` — ELF 64-bit x86-64, SHA256 `86d88cbee95351235729d6884bb4ecda465b9ab8b10fe59cc53cbd3d6e412c29`
- Wrapper (sets LD_LIBRARY_PATH to the local libs): `tools/linux-aria2/aria2c`
  - Use: `~/workspace/download-manager/tools/linux-aria2/aria2c --version`
  - Direct binary needs: `LD_LIBRARY_PATH=~/workspace/download-manager/tools/linux-aria2/usr/lib/x86_64-linux-gnu ~/workspace/download-manager/tools/linux-aria2/usr/bin/aria2c --version`
- Verified: `aria2 version 1.37.0` (exit 0), ldd shows no missing libs with the wrapper path, and a functional download test completed OK (22 KB file, avg 243 KiB/s).

## 2. Windows aria2

- Release: aria2 1.37.0 (tag `release-1.37.0`, published 2023-11-15) — latest release per GitHub API `https://api.github.com/repos/aria2/aria2/releases/latest`
- Download URL: https://github.com/aria2/aria2/releases/download/release-1.37.0/aria2-1.37.0-win-64bit-build1.zip
- Zip: 2,475,379 bytes (2.4 MB), SHA256 `67d015301eef0b612191212d564c5bb0a14b5b9c4796b76454276a4d28d9b288`
- Extracted to: `bin/aria2c.exe`
  - Size: 5,649,408 bytes (5.4 MB)
  - SHA256: `be2099c214f63a3cb4954b09a0becd6e2e34660b886d4c898d260febfe9d70c2`
  - PE verification: first bytes `MZ`, PE signature `PE\0\0` at offset 0x80, Machine 0x8664 (x86-64); `file`: PE32+ executable (console) x86-64, for MS Windows, 10 sections
- License: `bin/aria2-LICENSE.txt` (the zip's `COPYING`, GNU GPL v2) — 18,092 bytes, SHA256 `8177f97513213526df2cf6184d8ff986c675afb514d4e68a404010521b880643`

## 3. Windows Node.js

- Version resolution: `https://nodejs.org/dist/index.json` — first LTS entry: v26.15.0, LTS codename "Lithium", dated 2026-12-07
- Download URL (standalone exe): https://nodejs.org/dist/v26.15.0/win-x64/node.exe
- Saved to: `bin/node.exe`
  - Size: 99,895,112 bytes (95.2 MiB / ~96 MB). Note: larger than the 60–90 MB range in the task brief, which fits older Node versions; this is the genuine v26.15.0 standalone exe, hash-verified below.
  - SHA256: `833569f1bb586ea2e7547383f02b5f1fc3fb70fd9204399c40625603c3794588`
  - Official hash check: matches `win-x64/node.exe` in https://nodejs.org/dist/v26.15.0/SHASUMS256.txt exactly
  - PE verification: first bytes `MZ`, PE signature `PE\0\0` at offset 0x78, Machine 0x8664 (x86-64); `file`: PE32+ executable (console) x86-64, for MS Windows, 10 sections
- License: `bin/node-LICENSE.txt` — 159,309 bytes, SHA256 `cbc91dba25c546898544155e1c0fce897f00e3f1df0afc795b8da891d38f92d9`
  - Source: extracted `LICENSE` from the official https://nodejs.org/dist/v26.15.0/node-v26.15.0-win-x64.zip (zip SHA256 `879421a4c4fc4c77a55c8e12ac1e1dadb3c4d4a52292d89d86a853468ba97f53`, matches SHASUMS256.txt). Note the zip's bundled node.exe (99,943,752 bytes) differs slightly from the standalone win-x64/node.exe; the standalone exe above is the one kept in `bin/`, per the task.

## Files in bin/

- `bin/aria2c.exe` (5,649,408 B)
- `bin/aria2-LICENSE.txt` (18,092 B)
- `bin/node.exe` (99,895,112 B)
- `bin/node-LICENSE.txt` (159,309 B)

Provenance kept in `tmp/`: aria2 zip + extract, node-index.json, SHASUMS256.txt, node win-x64 zip, apt-direct .debs and Packages indexes.
