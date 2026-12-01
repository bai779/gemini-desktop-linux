// SPDX-License-Identifier: MIT
'use strict';

const fs = require('node:fs');
const path = require('node:path');
const {createHash} = require('node:crypto');
const {execFileSync} = require('node:child_process');

const application = path.resolve(process.argv[2]);
const rules = JSON.parse(fs.readFileSync(process.argv[3], 'utf8'));
const mainPath = path.join(application, 'src/main.js');
const main = fs.readFileSync(mainPath);
const actual = createHash('sha256').update(main).digest('hex');
const expected = '03276884a73df2aab66e91ca502ae73531deaca7da4296332f3691263dd1296c';
if (actual !== expected) {
  throw new Error(
    `The upstream src/main.js bundle changed (expected sha256=${expected}, got ${actual}). Review the ast-grep rules.`
  );
}

function scan(rule, mode) {
  return execFileSync('ast-grep', [
    'scan', '--inline-rules', JSON.stringify(rule), mode, ...rule.files
  ], {cwd: application, encoding: 'utf8', maxBuffer: 32 * 1024 * 1024});
}

// Check every rule before the first edit. Each rule includes its expected count.
for (const rule of rules) {
  const count = JSON.parse(scan(rule, '--json=compact')).length;
  const expectedCount = Number(rule.metadata.expectedMatches);
  if (count !== expectedCount) {
    throw new Error(`${rule.id}: expected ${expectedCount} matches, found ${count}`);
  }
}

for (const rule of rules) {
  scan(rule, '--update-all');
  console.log(`Applied ast-grep rule: ${rule.id}`);
}

function resolveUpstreamVersion() {
  if (process.env.GEMINI_PKGVER && /^\d+(\.\d+)+/.test(process.env.GEMINI_PKGVER.trim())) {
    return process.env.GEMINI_PKGVER.trim();
  }
  const buildInfoCandidates = [
    path.join(application, '..', 'GEMINI_BUILD_INFO.txt'),
    path.join(application, '..', '..', 'GEMINI_BUILD_INFO.txt'),
  ];
  for (const candidate of buildInfoCandidates) {
    try {
      const text = fs.readFileSync(candidate, 'utf8');
      const match = /^version\s*=\s*([^\r\n]+)/m.exec(text);
      if (match && match[1].trim()) return match[1].trim();
    } catch {}
  }
  return '1.24.6';
}

const packageJsonPath = path.join(application, 'package.json');
const pkg = JSON.parse(fs.readFileSync(packageJsonPath, 'utf8'));
const patchedPkg = {
  name: pkg.name || 'gemini',
  version: pkg.version || resolveUpstreamVersion(),
  description: 'Google Gemini desktop client with Linux integration',
  main: pkg.main || 'src/main.js',
  private: true,
  author: pkg.author || 'Google',
  license: pkg.license || 'UNLICENSED',
  desktopName: 'com.google.Gemini.desktop',
  productName: 'Gemini',
};
fs.writeFileSync(packageJsonPath, `${JSON.stringify(patchedPkg, null, 2)}\n`, 'utf8');
console.log(`Patched package.json (version=${patchedPkg.version})`);

for (const filename of new Set([...rules.flatMap(rule => rule.files), 'package.json'])) {
  if (filename.endsWith('.json')) {
    JSON.parse(fs.readFileSync(path.join(application, filename), 'utf8'));
  }
}
