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

function prepare(options = {}) {
  const rootDir = options.rootDir || __dirname;
  const repoRoot = path.resolve(rootDir, '..');
  const upstreamDir = path.resolve(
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

  if (!fs.existsSync(path.join(upstreamDir, 'src', 'main.js'))) {
    throw new Error(`Upstream app_src not found at ${upstreamDir}`);
  }
  if (!fs.existsSync(patchesPath)) {
    throw new Error(`Patches file not found at ${patchesPath}`);
  }

  const upstreamMain = fs.readFileSync(path.join(upstreamDir, 'src', 'main.js'));
  const actualHash = createHash('sha256').update(upstreamMain).digest('hex');
  if (actualHash !== EXPECTED_MAIN_SHA256) {
    throw new Error(
      `Upstream src/main.js SHA-256 mismatch: expected ${EXPECTED_MAIN_SHA256}, got ${actualHash}`
    );
  }

  // Clean reproducible copy
  fs.rmSync(outDir, {recursive: true, force: true});
  fs.cpSync(upstreamDir, outDir, {recursive: true});

  // Replace Windows gemini_native.node with Linux N-API addon if built
  const destAddon = path.join(outDir, 'src', 'gemini_native.node');
  if (fs.existsSync(nativeAddonPath)) {
    fs.copyFileSync(nativeAddonPath, destAddon);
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

if (require.main === module) {
  const args = process.argv.slice(2);
  const options = {};
  if (args[0]) options.outDir = args[0];
  if (args[1]) options.patchesPath = args[1];
  if (args[2]) options.upstreamDir = args[2];
  prepare(options);
}

module.exports = {prepare, EXPECTED_MAIN_SHA256};
