// SPDX-License-Identifier: MIT
'use strict';

const test = require('node:test');
const assert = require('node:assert/strict');
const {EventEmitter} = require('node:events');
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');
const vm = require('node:vm');

const userscripts = require('./linux-userscripts.cjs');

function makeTempEnv(t) {
  const root = fs.mkdtempSync(path.join(os.tmpdir(), 'gemini-userscripts-test-'));
  t.after(() => {
    fs.rmSync(root, {recursive: true, force: true});
  });
  return {root, env: {XDG_CONFIG_HOME: root, LANG: 'en_US.UTF-8'}};
}

function makeVmWebContents(url) {
  const emitter = new EventEmitter();
  const silentConsole = {log() {}, warn() {}, error() {}};
  const windowObj = {
    setTimeout,
    clearTimeout,
    console: silentConsole,
    Promise,
  };
  windowObj.window = windowObj;
  windowObj.globalThis = windowObj;
  const ctx = vm.createContext(windowObj);

  emitter.getURL = () => url;
  emitter.isDestroyed = () => emitter._destroyed === true;
  emitter.executeJavaScript = async code => {
    const res = vm.runInContext(code, ctx);
    return await res;
  };
  emitter._ctx = ctx;
  emitter._window = windowObj;
  return emitter;
}

test('isAllowedTargetUrl strictly allows only https://gemini.google.com', () => {
  assert.equal(userscripts.isAllowedTargetUrl('https://gemini.google.com/app'), true);
  assert.equal(userscripts.isAllowedTargetUrl('https://gemini.google.com/u/1/mini'), true);

  assert.equal(userscripts.isAllowedTargetUrl('http://gemini.google.com/app'), false);
  assert.equal(userscripts.isAllowedTargetUrl('https://accounts.google.com/'), false);
  assert.equal(userscripts.isAllowedTargetUrl('https://gemini.google.com.evil.com/app'), false);
  assert.equal(userscripts.isAllowedTargetUrl('file:///etc/passwd'), false);
  assert.equal(userscripts.isAllowedTargetUrl('about:blank'), false);
  assert.equal(userscripts.isAllowedTargetUrl(''), false);
  assert.equal(userscripts.isAllowedTargetUrl('not-a-url'), false);
  assert.equal(userscripts.isAllowedTargetUrl(null), false);
});

test('detectSurface identifies main vs minichat paths', () => {
  assert.equal(userscripts.detectSurface('https://gemini.google.com/app'), 'main');
  assert.equal(userscripts.detectSurface('https://gemini.google.com/u/0/app'), 'main');
  assert.equal(userscripts.detectSurface('https://gemini.google.com/gem/123'), 'main');

  assert.equal(userscripts.detectSurface('https://gemini.google.com/mini'), 'minichat');
  assert.equal(userscripts.detectSurface('https://gemini.google.com/u/2/mini'), 'minichat');
  assert.equal(userscripts.detectSurface('https://gemini.google.com/mini/'), 'minichat');
});

test('parseScriptMetadata parses headers and falls back safely', () => {
  const full = [
    '// @name Auto Confirm',
    '// @description Automatically confirms safe prompts',
    '// @target minichat',
    'console.log(1);',
  ].join('\n');
  assert.deepEqual(userscripts.parseScriptMetadata(full, 'auto.js'), {
    name: 'Auto Confirm',
    description: 'Automatically confirms safe prompts',
    target: 'minichat',
  });

  const invalidTarget = '// @target sidebar\n// @name Bad Target\n';
  assert.deepEqual(userscripts.parseScriptMetadata(invalidTarget, 'bad.js'), {
    name: 'Bad Target',
    description: '',
    target: 'all',
  });

  assert.deepEqual(userscripts.parseScriptMetadata('console.log(1);', 'plain.js'), {
    name: 'plain.js',
    description: '',
    target: 'all',
  });
});

test('listScripts filters, ignores hidden/dirs/oversized files, and sorts deterministically', t => {
  const {env} = makeTempEnv(t);
  const mgr = userscripts._createManagerForTests({env});
  const dir = mgr.userscriptsDir();
  fs.mkdirSync(dir, {recursive: true});

  fs.writeFileSync(path.join(dir, 'z-last.js'), '// @name Zebra\n', 'utf8');
  fs.writeFileSync(path.join(dir, 'a-first.js'), '// @name Alpha\n', 'utf8');
  fs.writeFileSync(path.join(dir, '.hidden.js'), 'console.log(1);\n', 'utf8');
  fs.writeFileSync(path.join(dir, 'notes.txt'), 'not js\n', 'utf8');
  fs.mkdirSync(path.join(dir, 'nested.js'));
  fs.writeFileSync(path.join(dir, 'nested.js', 'inner.js'), 'console.log(1);\n', 'utf8');
  fs.writeFileSync(path.join(dir, 'huge.js'), Buffer.alloc(mgr.MAX_SCRIPT_BYTES + 1, 0x20));

  const scripts = mgr.listScripts();
  assert.deepEqual(scripts.map(s => s.filename), ['a-first.js', 'z-last.js']);
  assert.equal(scripts[0].name, 'Alpha');
  assert.equal(scripts[1].name, 'Zebra');
});

test('config persistence and GEMINI_ENABLE_USERSCRIPTS override', t => {
  const {root} = makeTempEnv(t);
  const env = {XDG_CONFIG_HOME: root};
  const mgr = userscripts._createManagerForTests({env});

  assert.equal(mgr.getConfig().enabled, false);
  assert.equal(mgr.getConfig().envForced, false);

  env.GEMINI_ENABLE_USERSCRIPTS = '1';
  const forcedCfg = mgr.getConfig();
  assert.equal(forcedCfg.enabled, true);
  assert.equal(forcedCfg.savedEnabled, false);
  assert.equal(forcedCfg.envForced, true);

  delete env.GEMINI_ENABLE_USERSCRIPTS;
  mgr.applyConfigPatch({enabled: true, toggleScript: {filename: 'foo.js', enabled: false}});
  const saved = mgr.loadRawConfig();
  assert.equal(saved.enabled, true);
  assert.deepEqual(saved.disabledScripts, ['foo.js']);
});

test('VM execution isolates scopes, supports trailing comments, cleanups, runtime and syntax errors', async t => {
  const {env} = makeTempEnv(t);
  const mgr = userscripts._createManagerForTests({
    env,
    console: {log() {}, warn() {}, error() {}},
  });
  const dir = mgr.userscriptsDir();
  fs.mkdirSync(dir, {recursive: true});

  // Same top-level const + await + trailing comment without newline + both cleanup hooks
  fs.writeFileSync(
    path.join(dir, '01-first.js'),
    [
      'const sharedName = await Promise.resolve(geminiUserscript.surface);',
      'window.__calls = window.__calls || [];',
      'window.__calls.push("first:" + sharedName + ":" + geminiUserscript.filename);',
      'geminiUserscript.onCleanup(() => window.__calls.push("cleanup-hook-1"));',
      'return () => window.__calls.push("cleanup-return-1");',
      '// trailing comment without newline',
    ].join('\n'),
    'utf8'
  );

  // Second script uses identical top-level const name
  fs.writeFileSync(
    path.join(dir, '02-second.js'),
    'const sharedName = "ok";\nwindow.__calls.push("second:" + sharedName);',
    'utf8'
  );

  // Syntax error script
  fs.writeFileSync(
    path.join(dir, '03-syntax-err.js'),
    'const broken = (;',
    'utf8'
  );

  // Runtime error script that also registers partial cleanup
  fs.writeFileSync(
    path.join(dir, '04-runtime-err.js'),
    [
      'geminiUserscript.onCleanup(() => window.__calls.push("partial-cleanup"));',
      'throw new Error("boom");',
    ].join('\n'),
    'utf8'
  );

  // Script after errors still executes
  fs.writeFileSync(
    path.join(dir, '05-after.js'),
    'window.__calls.push("after-ok");',
    'utf8'
  );

  mgr.saveConfig({enabled: true, disabledScripts: []});

  const wc = makeVmWebContents('https://gemini.google.com/app');
  const res1 = await mgr.injectIntoWebContents(wc);
  assert.equal(res1.ok, true);
  assert.deepEqual([...wc._window.__calls], [
    'first:main:01-first.js',
    'second:ok',
    'partial-cleanup',
    'after-ok',
  ]);

  const status = wc._window.__geminiUserscripts.status();
  assert.equal(status['01-first.js'].status, 'active');
  assert.equal(status['02-second.js'].status, 'active');
  assert.equal(status['04-runtime-err.js'].status, 'error');
  assert.equal(status['04-runtime-err.js'].error, 'boom');
  assert.equal(status['05-after.js'].status, 'active');

  const listed = mgr.listScripts();
  const syntaxItem = listed.find(s => s.filename === '03-syntax-err.js');
  const runtimeItem = listed.find(s => s.filename === '04-runtime-err.js');
  const okItem = listed.find(s => s.filename === '05-after.js');
  assert.ok(syntaxItem.lastError);
  assert.equal(runtimeItem.lastError, 'boom');
  assert.equal(okItem.lastError, null);

  // Re-injection runs cleanups in reverse order (return fn then onCleanup) before re-running
  wc._window.__calls.length = 0;
  await mgr.injectIntoWebContents(wc, {forceReload: true});
  assert.deepEqual([...wc._window.__calls].slice(0, 2), ['cleanup-return-1', 'cleanup-hook-1']);

  // Disabling calls cleanupAll
  wc._window.__calls.length = 0;
  mgr.saveConfig({enabled: false, disabledScripts: []});
  await mgr.injectIntoWebContents(wc, {forceReload: true, cleanupWhenDisabled: true});
  assert.deepEqual([...wc._window.__calls], ['cleanup-return-1', 'cleanup-hook-1']);
});

test('Electron lifecycle and Settings IPC handlers enforce auth, target filter, and reload', async t => {
  const {env} = makeTempEnv(t);
  const appEmitter = new EventEmitter();
  appEmitter.getLocale = () => 'zh_CN';

  const openedDirs = [];
  const mockElectron = {
    app: appEmitter,
    shell: {
      async openPath(dir) {
        openedDirs.push(dir);
        return '';
      },
    },
  };

  const mgr = userscripts._createManagerForTests({
    env,
    electron: mockElectron,
    console: {log() {}, warn() {}, error() {}},
  });

  const dir = mgr.userscriptsDir();
  fs.mkdirSync(dir, {recursive: true});
  fs.writeFileSync(path.join(dir, 'main-only.js'), '// @target main\nwindow.__hit = (window.__hit || 0) + 1;\n', 'utf8');
  fs.writeFileSync(path.join(dir, 'mini-only.js'), '// @target minichat\nwindow.__miniHit = (window.__miniHit || 0) + 1;\n', 'utf8');

  mgr.init(mockElectron);
  t.after(() => mgr.stopWatcher());

  const wcMain = makeVmWebContents('https://gemini.google.com/app');
  const wcMini = makeVmWebContents('https://gemini.google.com/u/0/mini');
  const wcOther = makeVmWebContents('https://accounts.google.com/ServiceLogin');

  appEmitter.emit('web-contents-created', {}, wcMain);
  appEmitter.emit('web-contents-created', {}, wcMini);
  appEmitter.emit('web-contents-created', {}, wcOther);

  const handlers = new Map();
  const ipcHelper = {
    handleIpc(channel, fn) {
      handlers.set(channel, fn);
    },
  };
  mgr.registerSettingsIpc(ipcHelper, ev => ev && ev.authorized === true);

  // Unauthorized rejected
  const unauthRes = await handlers.get('settings:get-userscripts')({authorized: false});
  assert.equal(unauthRes.ok, false);

  // Initial state disabled -> dom-ready does nothing
  wcMain.emit('dom-ready');
  wcMini.emit('dom-ready');
  wcOther.emit('dom-ready');
  await new Promise(r => setTimeout(r, 20));
  assert.equal(wcMain._window.__hit, undefined);
  assert.equal(wcMini._window.__miniHit, undefined);
  assert.equal(wcOther._window.__hit, undefined);

  // Enable via IPC -> reloads allowed views respecting @target
  const enabledState = await handlers.get('settings:set-userscripts-config')({authorized: true}, {enabled: true});
  assert.equal(enabledState.enabled, true);
  assert.equal(enabledState.messages.section_title, '自定义脚本');
  assert.equal(wcMain._window.__hit, 1);
  assert.equal(wcMain._window.__miniHit, undefined);
  assert.equal(wcMini._window.__miniHit, 1);
  assert.equal(wcMini._window.__hit, undefined);
  assert.equal(wcOther._window.__hit, undefined);

  // Reload via IPC
  const reloadRes = await handlers.get('settings:reload-userscripts')({authorized: true});
  assert.equal(reloadRes.injectedViews, 2);
  assert.equal(wcMain._window.__hit, 2);
  assert.equal(wcMini._window.__miniHit, 2);

  // Toggle single script off
  const toggledOff = await handlers.get('settings:set-userscripts-config')(
    {authorized: true},
    {toggleScript: {filename: 'main-only.js', enabled: false}}
  );
  assert.equal(toggledOff.scripts.find(s => s.filename === 'main-only.js').enabled, false);
  assert.equal(wcMain._window.__hit, 2); // did not re-run main-only.js

  // Open folder
  const openRes = await handlers.get('settings:open-userscripts-folder')({authorized: true});
  assert.equal(openRes.ok, true);
  assert.deepEqual(openedDirs, [dir]);

  // Destroyed view cleanup
  wcMini._destroyed = true;
  wcMini.emit('destroyed');
  const reloadAfterDestroy = await handlers.get('settings:reload-userscripts')({authorized: true});
  assert.equal(reloadAfterDestroy.injectedViews, 1);
});

test('autoReload config default, live runtime status aggregation, read/open/delete IPCs', async t => {
  const {env} = makeTempEnv(t);
  const appEmitter = new EventEmitter();
  appEmitter.getLocale = () => 'en_US';
  const openedPaths = [];
  const mockElectron = {
    app: appEmitter,
    shell: {
      async openPath(p) {
        openedPaths.push(p);
        return '';
      },
    },
  };

  const mgr = userscripts._createManagerForTests({
    env,
    electron: mockElectron,
    console: {log() {}, warn() {}, error() {}},
  });
  t.after(() => mgr.stopWatcher());

  assert.equal(mgr.getConfig().autoReload, true);

  const dir = mgr.userscriptsDir();
  fs.mkdirSync(dir, {recursive: true});
  fs.writeFileSync(
    path.join(dir, 'ok-main.js'),
    '// @target main\nwindow.__cleanups = 0;\nreturn () => { window.__cleanups += 1; };\n',
    'utf8'
  );
  fs.writeFileSync(path.join(dir, 'idle-mini.js'), '// @target minichat\nwindow.__mini = 1;\n', 'utf8');
  fs.writeFileSync(path.join(dir, 'broken.js'), 'throw new Error("live-fail");\n', 'utf8');
  fs.writeFileSync(path.join(dir, 'huge.js'), Buffer.alloc(mgr.MAX_SCRIPT_BYTES + 1, 0x20));
  fs.writeFileSync(path.join(dir, '.secret.js'), 'console.log(1);\n', 'utf8');

  mgr.init(mockElectron);
  const wcMain = makeVmWebContents('https://gemini.google.com/app');
  appEmitter.emit('web-contents-created', {}, wcMain);

  const handlers = new Map();
  mgr.registerSettingsIpc({handleIpc(ch, fn) { handlers.set(ch, fn); }}, ev => ev?.authorized === true);

  // Enable and disable broken? Keep enabled so all statuses show up
  const state = await handlers.get('settings:set-userscripts-config')(
    {authorized: true},
    {enabled: true, autoReload: false}
  );
  assert.equal(state.autoReload, false);

  const byName = new Map(state.scripts.map(s => [s.filename, s]));
  assert.equal(byName.get('ok-main.js').runtimeStatus, 'active');
  assert.equal(byName.get('idle-mini.js').runtimeStatus, 'idle');
  assert.equal(byName.get('broken.js').runtimeStatus, 'error');
  assert.equal(byName.get('broken.js').lastError, 'live-fail');

  // Disable single script -> status becomes disabled
  const disabledState = await handlers.get('settings:set-userscripts-config')(
    {authorized: true},
    {toggleScript: {filename: 'idle-mini.js', enabled: false}}
  );
  assert.equal(disabledState.scripts.find(s => s.filename === 'idle-mini.js').runtimeStatus, 'disabled');

  // Read script IPC + security checks
  assert.equal((await handlers.get('settings:read-userscript')({authorized: false}, 'ok-main.js')).ok, false);
  assert.equal((await handlers.get('settings:read-userscript')({authorized: true}, '../escape.js')).ok, false);
  assert.equal((await handlers.get('settings:read-userscript')({authorized: true}, '.secret.js')).ok, false);
  assert.equal((await handlers.get('settings:read-userscript')({authorized: true}, 'notes.txt')).ok, false);
  assert.equal((await handlers.get('settings:read-userscript')({authorized: true}, 'huge.js')).ok, false);

  const readOk = await handlers.get('settings:read-userscript')({authorized: true}, 'ok-main.js');
  assert.equal(readOk.ok, true);
  assert.match(readOk.content, /window\.__cleanups = 0/);

  // Open script file IPC + path traversal check
  assert.equal((await handlers.get('settings:open-userscript-file')({authorized: true}, '../ok-main.js')).ok, false);
  const openFileOk = await handlers.get('settings:open-userscript-file')({authorized: true}, 'ok-main.js');
  assert.equal(openFileOk.ok, true);
  assert.deepEqual(openedPaths, [path.join(dir, 'ok-main.js')]);

  // Delete script IPC -> removes file, cleans disabledScripts, and triggers cleanup on live view
  assert.equal((await handlers.get('settings:delete-userscript')({authorized: true}, '../ok-main.js')).ok, false);
  const afterDel = await handlers.get('settings:delete-userscript')({authorized: true}, 'ok-main.js');
  assert.equal(fs.existsSync(path.join(dir, 'ok-main.js')), false);
  assert.equal(afterDel.scripts.some(s => s.filename === 'ok-main.js'), false);
  assert.equal(wcMain._window.__cleanups, 1);

  const afterDelDisabled = await handlers.get('settings:delete-userscript')({authorized: true}, 'idle-mini.js');
  assert.equal(afterDelDisabled.disabledScripts.includes('idle-mini.js'), false);
});

test('fs.watch auto-reload reloads modified scripts and stops when disabled', async t => {
  const {env} = makeTempEnv(t);
  const appEmitter = new EventEmitter();
  const mockElectron = {app: appEmitter, shell: {async openPath() { return ''; }}};

  const mgr = userscripts._createManagerForTests({
    env,
    electron: mockElectron,
    console: {log() {}, warn() {}, error() {}},
  });
  t.after(() => mgr.stopWatcher());

  const dir = mgr.userscriptsDir();
  fs.mkdirSync(dir, {recursive: true});
  const scriptPath = path.join(dir, 'live.js');
  fs.writeFileSync(scriptPath, 'window.__ver = 1;\n', 'utf8');

  mgr.saveConfig({enabled: true, autoReload: true, disabledScripts: []});
  mgr.init(mockElectron);

  const wc = makeVmWebContents('https://gemini.google.com/app');
  appEmitter.emit('web-contents-created', {}, wc);
  wc.emit('dom-ready');
  await new Promise(r => setTimeout(r, 30));
  assert.equal(wc._window.__ver, 1);

  // Modify script on disk -> watcher debounces 300ms and reloads automatically
  fs.writeFileSync(scriptPath, 'window.__ver = 2;\n', 'utf8');
  const deadline = Date.now() + 2500;
  while (wc._window.__ver !== 2 && Date.now() < deadline) {
    await new Promise(r => setTimeout(r, 50));
  }
  assert.equal(wc._window.__ver, 2);

  // Turning off autoReload closes watcher
  mgr.applyConfigPatch({autoReload: false});
  assert.equal(mgr.syncWatcher(), false);
  fs.writeFileSync(scriptPath, 'window.__ver = 3;\n', 'utf8');
  await new Promise(r => setTimeout(r, 450));
  assert.equal(wc._window.__ver, 2);
});
