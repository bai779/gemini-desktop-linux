#!/usr/bin/env node
// SPDX-License-Identifier: MIT
'use strict';

const fs = require('node:fs');
const path = require('node:path');
const {createHash} = require('node:crypto');
const {execFileSync} = require('node:child_process');

const EXPECTED_MAIN_SHA256 =
  '7f34b41f12f9eedb15cf8c2991279c2c2095f0f52ec32be0cfa337c19e81144f';

function scan(application, rule, mode) {
  return execFileSync(
    'ast-grep',
    ['scan', '--inline-rules', JSON.stringify(rule), mode, ...rule.files],
    {
      cwd: application,
      encoding: 'utf8',
      maxBuffer: 32 * 1024 * 1024,
    }
  );
}

function safeJoin(baseDir, relPath) {
  const resolvedBase = path.resolve(baseDir);
  const resolved = path.resolve(resolvedBase, relPath);
  if (resolved !== resolvedBase && !resolved.startsWith(resolvedBase + path.sep)) {
    throw new Error(`Refusing to write outside destination directory: ${relPath}`);
  }
  return resolved;
}

function extractAsar(asarPath, destDir) {
  const absAsar = path.resolve(asarPath);
  const absDest = path.resolve(destDir);
  if (!fs.existsSync(absAsar)) {
    throw new Error(`ASAR archive not found: ${absAsar}`);
  }
  const unpackedDir = `${absAsar}.unpacked`;

  const fd = fs.openSync(absAsar, 'r');
  try {
    const headerPrefix = Buffer.alloc(16);
    const prefixRead = fs.readSync(fd, headerPrefix, 0, 16, 0);
    if (prefixRead < 16) {
      throw new Error(`Invalid ASAR archive (truncated header): ${absAsar}`);
    }
    const sizePicklePayload = headerPrefix.readUInt32LE(0);
    const headerSize = headerPrefix.readUInt32LE(4);
    const jsonByteLen = headerPrefix.readUInt32LE(12);
    if (sizePicklePayload !== 4 || headerSize < 8 || jsonByteLen > headerSize) {
      throw new Error(`Invalid ASAR header structure in ${absAsar}`);
    }

    const baseOffset = 8 + headerSize;
    const jsonBuf = Buffer.alloc(jsonByteLen);
    const jsonRead = fs.readSync(fd, jsonBuf, 0, jsonByteLen, 16);
    if (jsonRead < jsonByteLen) {
      throw new Error(`Invalid ASAR archive (truncated JSON header): ${absAsar}`);
    }
    const header = JSON.parse(jsonBuf.toString('utf8'));
    if (!header || typeof header.files !== 'object') {
      throw new Error(`Invalid ASAR root metadata in ${absAsar}`);
    }

    fs.rmSync(absDest, {recursive: true, force: true});
    fs.mkdirSync(absDest, {recursive: true});

    const walk = (node, relPrefix) => {
      if (!node || typeof node.files !== 'object') return;
      for (const [name, entry] of Object.entries(node.files)) {
        if (name === '.' || name === '..' || name.includes('/') || name.includes('\\')) {
          throw new Error(`Invalid ASAR entry name: ${name}`);
        }
        const relPath = relPrefix ? path.join(relPrefix, name) : name;
        const targetPath = safeJoin(absDest, relPath);

        if (entry && typeof entry.files === 'object') {
          fs.mkdirSync(targetPath, {recursive: true});
          walk(entry, relPath);
        } else if (entry && typeof entry.link === 'string') {
          fs.mkdirSync(path.dirname(targetPath), {recursive: true});
          fs.symlinkSync(entry.link, targetPath);
        } else if (entry && entry.unpacked === true) {
          const srcUnpacked = safeJoin(unpackedDir, relPath);
          if (!fs.existsSync(srcUnpacked)) {
            throw new Error(`Missing unpacked ASAR file: ${srcUnpacked}`);
          }
          fs.mkdirSync(path.dirname(targetPath), {recursive: true});
          fs.copyFileSync(srcUnpacked, targetPath);
          if (entry.executable) {
            fs.chmodSync(targetPath, 0o755);
          }
        } else if (entry && typeof entry.size === 'number') {
          const size = entry.size;
          const offset = Number(entry.offset || 0);
          if (!Number.isSafeInteger(offset) || offset < 0 || size < 0) {
            throw new Error(`Invalid ASAR entry offset/size for ${relPath}`);
          }
          fs.mkdirSync(path.dirname(targetPath), {recursive: true});
          const data = Buffer.alloc(size);
          let totalRead = 0;
          while (totalRead < size) {
            const n = fs.readSync(
              fd,
              data,
              totalRead,
              size - totalRead,
              baseOffset + offset + totalRead
            );
            if (n <= 0) {
              throw new Error(`Unexpected EOF reading ASAR entry ${relPath}`);
            }
            totalRead += n;
          }
          fs.writeFileSync(targetPath, data, {mode: entry.executable ? 0o755 : 0o644});
        }
      }
    };

    walk(header, '');
  } finally {
    fs.closeSync(fd);
  }

  return absDest;
}

function verifyMainHash(appDir) {
  const mainPath = path.join(appDir, 'src', 'main.js');
  if (!fs.existsSync(mainPath)) {
    throw new Error(`Upstream src/main.js not found at ${mainPath}`);
  }
  const upstreamMain = fs.readFileSync(mainPath);
  const actualHash = createHash('sha256').update(upstreamMain).digest('hex');
  if (actualHash !== EXPECTED_MAIN_SHA256) {
    throw new Error(
      `Upstream src/main.js SHA-256 mismatch: expected ${EXPECTED_MAIN_SHA256}, got ${actualHash}`
    );
  }
  return actualHash;
}

function prepare(options = {}) {
  const rootDir = options.rootDir || __dirname;
  const repoRoot = path.resolve(rootDir, '..');
  const asarPath = options.asarPath ? path.resolve(options.asarPath) : null;
  const upstreamDir = asarPath
    ? null
    : path.resolve(
        options.upstreamDir ||
          path.join(repoRoot, 'current', 'win-1.21.1', 'extracted', 'app_src')
      );
  const outDir = path.resolve(options.outDir || path.join(rootDir, 'app'));
  const patchesPath = path.resolve(
    options.patchesPath || path.join(rootDir, 'linux-patches.json')
  );
  const overlaySrcDir = path.resolve(options.overlaySrcDir || path.join(rootDir, 'src'));
  const nativeAddonPath = path.resolve(
    options.nativeAddonPath || path.join(rootDir, 'native', 'gemini_native.node')
  );
  const quiet = options.quiet === true;
  const log = msg => {
    if (!quiet) console.log(msg);
  };

  if (!fs.existsSync(patchesPath)) {
    throw new Error(`Patches file not found at ${patchesPath}`);
  }

  let actualHash;
  if (asarPath) {
    extractAsar(asarPath, outDir);
    actualHash = verifyMainHash(outDir);
    log(`Extracted ASAR archive from ${asarPath} into ${outDir}`);
  } else {
    if (!fs.existsSync(path.join(upstreamDir, 'src', 'main.js'))) {
      throw new Error(`Upstream app_src not found at ${upstreamDir}`);
    }
    actualHash = verifyMainHash(upstreamDir);
    // Clean reproducible copy
    fs.rmSync(outDir, {recursive: true, force: true});
    fs.cpSync(upstreamDir, outDir, {recursive: true});
  }

  // Replace Windows gemini_native.node with Linux N-API addon if built
  const destAddon = path.join(outDir, 'src', 'gemini_native.node');
  if (fs.existsSync(nativeAddonPath)) {
    fs.copyFileSync(nativeAddonPath, destAddon);
    fs.chmodSync(destAddon, 0o755);
    log(`Installed Linux native addon: ${destAddon}`);
  } else {
    fs.rmSync(destAddon, {force: true});
    log(`Warning: Linux native addon not found at ${nativeAddonPath}; removed Windows binary.`);
  }

  // Copy Linux overlay sources (linux.cjs, connector-bridge.cjs, tasks-view.cjs, tasks-ui/)
  fs.cpSync(overlaySrcDir, path.join(outDir, 'src'), {recursive: true, force: true});

  // Verify every ast-grep rule match count before applying any edits
  const rules = JSON.parse(fs.readFileSync(patchesPath, 'utf8'));
  for (const rule of rules) {
    const output = scan(outDir, rule, '--json=compact');
    const matches = JSON.parse(output);
    const expectedCount = Number(rule.metadata.expectedMatches);
    if (matches.length !== expectedCount) {
      throw new Error(
        `Rule ${rule.id}: expected ${expectedCount} matches, found ${matches.length}`
      );
    }
  }

  // Apply all ast-grep rules
  for (const rule of rules) {
    scan(outDir, rule, '--update-all');
    log(`Applied ast-grep rule: ${rule.id}`);
  }

  // Validate all modified JSON files and JS syntax
  for (const filename of new Set(rules.flatMap(r => r.files))) {
    const full = path.join(outDir, filename);
    if (filename.endsWith('.json')) {
      JSON.parse(fs.readFileSync(full, 'utf8'));
    } else if (filename.endsWith('.js') || filename.endsWith('.cjs')) {
      execFileSync(process.execPath, ['--check', full], {stdio: 'pipe'});
    }
  }

  log(`Prepared Linux Gemini Desktop app in ${outDir} (${rules.length} rules applied).`);
  return {outDir, rulesApplied: rules.length, sha256: actualHash};
}

function parseCliArgs(argv) {
  const options = {};
  const positional = [];
  for (let i = 0; i < argv.length; i++) {
    const arg = argv[i];
    const nextValue = flag => {
      if (i + 1 >= argv.length) {
        throw new Error(`Missing value for ${flag}`);
      }
      return argv[++i];
    };
    if (arg === '--extract-asar') {
      options.extractOnlyAsar = nextValue(arg);
      options.extractOnlyDest = nextValue(`${arg} <dest>`);
    } else if (arg === '--source') {
      options.upstreamDir = nextValue(arg);
    } else if (arg.startsWith('--source=')) {
      options.upstreamDir = arg.slice('--source='.length);
    } else if (arg === '--asar') {
      options.asarPath = nextValue(arg);
    } else if (arg.startsWith('--asar=')) {
      options.asarPath = arg.slice('--asar='.length);
    } else if (arg === '--out') {
      options.outDir = nextValue(arg);
    } else if (arg.startsWith('--out=')) {
      options.outDir = arg.slice('--out='.length);
    } else if (arg === '--native') {
      options.nativeAddonPath = nextValue(arg);
    } else if (arg.startsWith('--native=')) {
      options.nativeAddonPath = arg.slice('--native='.length);
    } else if (arg === '--patches') {
      options.patchesPath = nextValue(arg);
    } else if (arg.startsWith('--patches=')) {
      options.patchesPath = arg.slice('--patches='.length);
    } else if (arg === '--overlay') {
      options.overlaySrcDir = nextValue(arg);
    } else if (arg.startsWith('--overlay=')) {
      options.overlaySrcDir = arg.slice('--overlay='.length);
    } else if (arg === '--quiet') {
      options.quiet = true;
    } else if (arg === '--help' || arg === '-h') {
      options.help = true;
    } else if (arg.startsWith('-')) {
      throw new Error(`Unknown option: ${arg}`);
    } else {
      positional.push(arg);
    }
  }
  if (!options.outDir && positional[0]) options.outDir = positional[0];
  if (!options.patchesPath && positional[1]) options.patchesPath = positional[1];
  if (!options.upstreamDir && !options.asarPath && positional[2]) {
    options.upstreamDir = positional[2];
  }
  return options;
}

if (require.main === module) {
  const options = parseCliArgs(process.argv.slice(2));
  if (options.help) {
    console.log(
      'Usage: prepare.cjs [--source <app_src_dir> | --asar <app.asar>] [--out <out_dir>] [--native <gemini_native.node>] [--patches <file>] [--overlay <dir>] [--quiet]\n' +
        '       prepare.cjs --extract-asar <app.asar> <dest_dir>'
    );
    process.exit(0);
  }
  if (options.extractOnlyAsar) {
    const dest = extractAsar(options.extractOnlyAsar, options.extractOnlyDest);
    const hash = verifyMainHash(dest);
    if (!options.quiet) {
      console.log(`Extracted ASAR to ${dest} (src/main.js sha256=${hash})`);
    }
  } else {
    prepare(options);
  }
}

module.exports = {prepare, extractAsar, verifyMainHash, parseCliArgs, EXPECTED_MAIN_SHA256};
