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
  const builtinDir = path.join(root, 'empty-builtins');
  fs.mkdirSync(builtinDir, {recursive: true});
  t.after(() => {
    fs.rmSync(root, {recursive: true, force: true});
  });
  return {root, builtinDir, env: {XDG_CONFIG_HOME: root, LANG: 'en_US.UTF-8'}};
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
  const {env, builtinDir} = makeTempEnv(t);
  const mgr = userscripts._createManagerForTests({env, builtinDir});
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
  const {env, builtinDir} = makeTempEnv(t);
  const mgr = userscripts._createManagerForTests({
    env,
    builtinDir,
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
  const {env, builtinDir} = makeTempEnv(t);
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
    builtinDir,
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
  const {env, builtinDir} = makeTempEnv(t);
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
    builtinDir,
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
  const {env, builtinDir} = makeTempEnv(t);
  const appEmitter = new EventEmitter();
  const mockElectron = {app: appEmitter, shell: {async openPath() { return ''; }}};

  const mgr = userscripts._createManagerForTests({
    env,
    builtinDir,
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

test('built-in scripts discovery, isolation from same-named user scripts, and read/protect IPCs', async t => {
  const {root, env} = makeTempEnv(t);
  const builtinDir = path.join(root, 'builtins');
  fs.mkdirSync(builtinDir, {recursive: true});
  fs.writeFileSync(
    path.join(builtinDir, 'wide-chat.js'),
    '// @name Built-in Wide\nwindow.__builtinRan = (window.__builtinRan || 0) + 1;\n',
    'utf8'
  );

  const appEmitter = new EventEmitter();
  const mockElectron = {app: appEmitter, shell: {async openPath() { return ''; }}};
  const mgr = userscripts._createManagerForTests({
    env,
    builtinDir,
    electron: mockElectron,
    console: {log() {}, warn() {}, error() {}},
  });
  t.after(() => mgr.stopWatcher());

  const userDir = mgr.userscriptsDir();
  fs.mkdirSync(userDir, {recursive: true});
  fs.writeFileSync(
    path.join(userDir, 'wide-chat.js'),
    '// @name User Wide\nwindow.__userRan = (window.__userRan || 0) + 1;\n',
    'utf8'
  );

  mgr.init(mockElectron);
  const wc = makeVmWebContents('https://gemini.google.com/app');
  appEmitter.emit('web-contents-created', {}, wc);

  const handlers = new Map();
  mgr.registerSettingsIpc({handleIpc(ch, fn) { handlers.set(ch, fn); }}, () => true);

  // Built-in is disabled by default even when master toggle turns on
  let state = await handlers.get('settings:set-userscripts-config')({}, {enabled: true, autoReload: false});
  const builtinItem = state.scripts.find(s => s.id === 'builtin:wide-chat.js');
  const userItem = state.scripts.find(s => s.id === 'wide-chat.js');
  assert.equal(builtinItem.builtin, true);
  assert.equal(builtinItem.enabled, false);
  assert.equal(builtinItem.runtimeStatus, 'disabled');
  assert.equal(userItem.builtin, false);
  assert.equal(userItem.enabled, true);
  assert.equal(userItem.runtimeStatus, 'active');
  assert.equal(wc._window.__builtinRan, undefined);
  assert.equal(wc._window.__userRan, 1);

  // Enable built-in -> both run cleanly without ID collision
  state = await handlers.get('settings:set-userscripts-config')(
    {},
    {toggleScript: {id: 'builtin:wide-chat.js', filename: 'wide-chat.js', enabled: true}}
  );
  assert.equal(state.scripts.find(s => s.id === 'builtin:wide-chat.js').runtimeStatus, 'active');
  assert.equal(wc._window.__builtinRan, 1);
  assert.equal(wc._window.__userRan, 2);

  // Built-in allows read, rejects open/delete
  const readBuiltin = await handlers.get('settings:read-userscript')({}, 'builtin:wide-chat.js');
  assert.equal(readBuiltin.ok, true);
  assert.equal(readBuiltin.builtin, true);
  assert.match(readBuiltin.content, /__builtinRan/);

  const openBuiltin = await handlers.get('settings:open-userscript-file')({}, 'builtin:wide-chat.js');
  assert.equal(openBuiltin.ok, false);
  const delBuiltin = await handlers.get('settings:delete-userscript')({}, 'builtin:wide-chat.js');
  assert.equal(delBuiltin.ok, false);
  assert.equal(fs.existsSync(path.join(builtinDir, 'wide-chat.js')), true);
});

test('script i18n headers and runtime geminiUserscript.locale / t() helper', async t => {
  const {env, builtinDir} = makeTempEnv(t);
  const src = [
    '// @name Default Name',
    '// @name:zh-CN 中文名称',
    '// @name:zh-TW 繁體名稱',
    '// @description Default Desc',
    '// @description:zh-CN 中文说明',
    'window.__i18nResult = {',
    '  locale: geminiUserscript.locale,',
    '  label: geminiUserscript.t({"zh_CN": "确定", "zh-TW": "確定", "en": "OK"}, "Fallback"),',
    '  fallback: geminiUserscript.t({"ja": "はい"}, "DefaultLabel"),',
    '};',
  ].join('\n');

  assert.equal(userscripts.parseScriptMetadata(src, 'x.js', 'zh_CN').name, '中文名称');
  assert.equal(userscripts.parseScriptMetadata(src, 'x.js', 'zh_CN').description, '中文说明');
  assert.equal(userscripts.parseScriptMetadata(src, 'x.js', 'zh_TW').name, '繁體名稱');
  assert.equal(userscripts.parseScriptMetadata(src, 'x.js', 'zh_TW').description, 'Default Desc');
  assert.equal(userscripts.parseScriptMetadata(src, 'x.js', 'en').name, 'Default Name');

  const appEmitter = new EventEmitter();
  appEmitter.getLocale = () => 'zh-CN';
  const mgr = userscripts._createManagerForTests({
    env,
    builtinDir,
    electron: {app: appEmitter, shell: {async openPath() { return ''; }}},
    console: {log() {}, warn() {}, error() {}},
  });
  const dir = mgr.userscriptsDir();
  fs.mkdirSync(dir, {recursive: true});
  fs.writeFileSync(path.join(dir, 'i18n.js'), src, 'utf8');
  mgr.saveConfig({enabled: true, autoReload: false, disabledScripts: []});

  const wc = makeVmWebContents('https://gemini.google.com/app');
  await mgr.injectIntoWebContents(wc);
  assert.deepEqual(
    {...wc._window.__i18nResult},
    {locale: 'zh_CN', label: '确定', fallback: 'DefaultLabel'}
  );
});

test('showDevToolsMenu default false, change listener, and GEMINI_SHOW_DEVTOOLS env override', t => {
  const {root, builtinDir} = makeTempEnv(t);
  const env = {XDG_CONFIG_HOME: root};
  const mgr = userscripts._createManagerForTests({env, builtinDir});

  assert.equal(mgr.isDevToolsMenuEnabled(), false);

  const observed = [];
  const off = mgr.onDevToolsMenuChanged(val => observed.push(val));

  mgr.applyConfigPatch({showDevToolsMenu: true});
  assert.equal(mgr.isDevToolsMenuEnabled(), true);
  assert.deepEqual(observed, [true]);

  mgr.applyConfigPatch({showDevToolsMenu: false});
  assert.equal(mgr.isDevToolsMenuEnabled(), false);
  assert.deepEqual(observed, [true, false]);
  off();

  env.GEMINI_SHOW_DEVTOOLS = '1';
  assert.equal(mgr.isDevToolsMenuEnabled(), true);
  assert.equal(mgr.getConfig().devToolsEnvForced, true);
});

test('configureCdp handles CLI switch, setting-based random port 0, DevToolsActivePort, and restartRequired', async t => {
  // 1. CLI override mode
  {
    const {root, builtinDir, env} = makeTempEnv(t);
    const mockApp = {
      getPath: () => root,
      commandLine: {
        hasSwitch: name => name === 'remote-debugging-port',
        getSwitchValue: name => (name === 'remote-debugging-port' ? '9224' : ''),
        appendSwitch() { throw new Error('should not append when CLI switch present'); },
      },
    };
    const mgr = userscripts._createManagerForTests({env, builtinDir, userDataDir: root, electron: {app: mockApp}});
    const info = mgr.configureCdp();
    assert.equal(info.active, true);
    assert.equal(info.source, 'cli');
    assert.equal(info.port, 9224);
    assert.equal(info.url, 'http://127.0.0.1:9224');
    assert.equal(info.restartRequired, false);
  }

  // 2. Setting-based random port + stale DevToolsActivePort removal + fresh file parsing
  {
    const {root, builtinDir, env} = makeTempEnv(t);
    const activePortFile = path.join(root, 'DevToolsActivePort');
    fs.writeFileSync(activePortFile, '12345\n/devtools/browser/stale\n', 'utf8');

    const appended = [];
    let resolveReady;
    const readyPromise = new Promise(r => { resolveReady = r; });
    const mockApp = {
      getPath: () => root,
      whenReady: () => readyPromise,
      commandLine: {
        hasSwitch: () => false,
        getSwitchValue: () => '',
        appendSwitch(k, v) { appended.push([k, v]); },
      },
    };

    const mgr = userscripts._createManagerForTests({env, builtinDir, userDataDir: root, electron: {app: mockApp}});
    mgr.applyConfigPatch({cdpEnabled: true});

    const initialInfo = mgr.configureCdp();
    assert.equal(fs.existsSync(activePortFile), false);
    assert.deepEqual(appended, [
      ['remote-debugging-port', '0'],
      ['remote-debugging-address', '127.0.0.1'],
    ]);
    assert.equal(initialInfo.active, true);
    assert.equal(initialInfo.source, 'setting');
    assert.equal(initialInfo.port, 0);
    assert.equal(initialInfo.restartRequired, false);

    // Simulate Chromium writing fresh DevToolsActivePort after app ready
    fs.writeFileSync(activePortFile, '41987\n/devtools/browser/abc-123\n', 'utf8');
    resolveReady();
    await new Promise(r => setTimeout(r, 30));

    const updated = mgr.getCdpInfo();
    assert.equal(updated.port, 41987);
    assert.equal(updated.url, 'http://127.0.0.1:41987');
    assert.equal(updated.wsUrl, 'ws://127.0.0.1:41987/devtools/browser/abc-123');
    assert.equal(updated.restartRequired, false);

    // Toggling off flags restartRequired = true
    mgr.applyConfigPatch({cdpEnabled: false});
    assert.equal(mgr.getCdpInfo().restartRequired, true);
  }

  // 3. Starting disabled then enabling flags restartRequired = true + i18n keys
  {
    const {root, builtinDir, env} = makeTempEnv(t);
    let locale = 'en';
    const mockApp = {
      getLocale: () => locale,
      getPath: () => root,
      commandLine: {
        hasSwitch: () => false,
        getSwitchValue: () => '',
        appendSwitch() { throw new Error('should not append when cdpEnabled is false'); },
      },
    };
    const mgr = userscripts._createManagerForTests({env, builtinDir, userDataDir: root, electron: {app: mockApp}});
    const offInfo = mgr.configureCdp();
    assert.equal(offInfo.active, false);
    assert.equal(offInfo.restartRequired, false);

    mgr.applyConfigPatch({cdpEnabled: true});
    const enabledInfo = mgr.getCdpInfo();
    assert.equal(enabledInfo.enabled, true);
    assert.equal(enabledInfo.active, false);
    assert.equal(enabledInfo.restartRequired, true);

    for (const loc of ['en', 'zh-CN', 'zh-TW']) {
      locale = loc;
      const m = mgr.getState().messages;
      assert.ok(m.cdp_restart_to_enable && m.cdp_restart_to_enable.length > 0);
      assert.ok(m.cdp_restart_to_disable && m.cdp_restart_to_disable.length > 0);
      assert.ok(m.cdp_cli_override && m.cdp_cli_override.length > 0);
    }
  }
});

test('built-in scripts run independently of custom enabled flag', async t => {
  const {root, env} = makeTempEnv(t);
  const builtinDir = path.join(root, 'builtins');
  fs.mkdirSync(builtinDir, {recursive: true});
  fs.writeFileSync(
    path.join(builtinDir, 'builtin-only.js'),
    'window.__builtinCleaned = 0; window.__builtinActive = true; return () => { window.__builtinActive = false; window.__builtinCleaned++; };\n',
    'utf8'
  );

  const appEmitter = new EventEmitter();
  const mockElectron = {app: appEmitter, shell: {async openPath() { return ''; }}};
  const mgr = userscripts._createManagerForTests({
    env,
    builtinDir,
    electron: mockElectron,
    console: {log() {}, warn() {}, error() {}},
  });
  t.after(() => mgr.stopWatcher());

  const userDir = mgr.userscriptsDir();
  fs.mkdirSync(userDir, {recursive: true});
  fs.writeFileSync(
    path.join(userDir, 'custom.js'),
    'window.__customActive = true; return () => { window.__customActive = false; };\n',
    'utf8'
  );

  mgr.init(mockElectron);
  const wc = makeVmWebContents('https://gemini.google.com/app');
  appEmitter.emit('web-contents-created', {}, wc);

  const handlers = new Map();
  mgr.registerSettingsIpc({handleIpc(ch, fn) { handlers.set(ch, fn); }}, () => true);

  // Enable built-in while custom master toggle stays false
  let state = await handlers.get('settings:set-userscripts-config')(
    {},
    {toggleScript: {id: 'builtin:builtin-only.js', filename: 'builtin-only.js', enabled: true}}
  );
  assert.equal(state.enabled, false);
  assert.equal(wc._window.__builtinActive, true);
  assert.equal(wc._window.__customActive, undefined);
  assert.equal(state.scripts.find(s => s.id === 'builtin:builtin-only.js').runtimeStatus, 'active');
  assert.equal(state.scripts.find(s => s.id === 'custom.js').runtimeStatus, 'disabled');

  // Enable custom then disable custom -> built-in remains active
  await handlers.get('settings:set-userscripts-config')({}, {enabled: true, autoReload: false});
  assert.equal(wc._window.__builtinActive, true);
  assert.equal(wc._window.__customActive, true);

  state = await handlers.get('settings:set-userscripts-config')({}, {enabled: false});
  assert.equal(wc._window.__customActive, false);
  assert.equal(wc._window.__builtinActive, true);
  assert.equal(state.scripts.find(s => s.id === 'builtin:builtin-only.js').runtimeStatus, 'active');
  assert.equal(state.scripts.find(s => s.id === 'custom.js').runtimeStatus, 'disabled');
});

test('safe mode (env & CLI) pauses all built-in and custom scripts including env-forced custom scripts', async t => {
  // 1. Env safe mode overrides GEMINI_ENABLE_USERSCRIPTS and built-ins
  {
    const {root, env} = makeTempEnv(t);
    const builtinDir = path.join(root, 'builtins');
    fs.mkdirSync(builtinDir, {recursive: true});
    fs.writeFileSync(path.join(builtinDir, 'b.js'), 'window.__bRan = true;\n', 'utf8');

    env.GEMINI_ENABLE_USERSCRIPTS = '1';
    env.GEMINI_DISABLE_USERSCRIPTS = '1';
    const appEmitter = new EventEmitter();
    const mgr = userscripts._createManagerForTests({
      env,
      argv: ['node', 'app'],
      builtinDir,
      electron: {app: appEmitter},
      console: {log() {}, warn() {}, error() {}},
    });
    t.after(() => mgr.stopWatcher());

    const userDir = mgr.userscriptsDir();
    fs.mkdirSync(userDir, {recursive: true});
    fs.writeFileSync(path.join(userDir, 'u.js'), 'window.__uRan = true;\n', 'utf8');
    mgr.saveConfig({enabled: true, autoReload: true, enabledBuiltins: ['b.js']});
    mgr.init();

    assert.equal(mgr.isSafeMode(), true);
    assert.equal(mgr.syncWatcher(), false);

    const wc = makeVmWebContents('https://gemini.google.com/app');
    const res = await mgr.injectIntoWebContents(wc);
    assert.equal(res.injected, 0);
    assert.equal(wc._window.__bRan, undefined);
    assert.equal(wc._window.__uRan, undefined);

    const state = await mgr.getLiveState();
    assert.equal(state.safeMode.active, true);
    assert.equal(state.safeMode.source, 'env');
    assert.equal(state.scripts.find(s => s.id === 'builtin:b.js').runtimeStatus, 'paused');
    assert.equal(state.scripts.find(s => s.id === 'u.js').runtimeStatus, 'paused');
  }

  // 2. CLI --safe-mode & --disable-userscripts
  for (const flag of ['--safe-mode', '--disable-userscripts']) {
    const {builtinDir, env} = makeTempEnv(t);
    const mgr = userscripts._createManagerForTests({
      env,
      argv: ['electron', flag],
      builtinDir,
      electron: {app: {commandLine: {hasSwitch: () => false}}},
    });
    const info = mgr.getSafeModeInfo();
    assert.equal(info.active, true);
    assert.equal(info.source, 'cli');
    assert.equal(info.flag, flag);
  }
});

test('render-process-gone crash guard pauses scripts and supports resuming', async t => {
  const {env, builtinDir} = makeTempEnv(t);
  const appEmitter = new EventEmitter();
  let stateNotifications = 0;
  const mgr = userscripts._createManagerForTests({
    env,
    argv: ['node'],
    builtinDir,
    electron: {app: appEmitter, shell: {async openPath() { return ''; }}},
    console: {log() {}, warn() {}, error() {}},
  });
  t.after(() => mgr.stopWatcher());
  mgr.onStateChanged(() => { stateNotifications++; });

  const userDir = mgr.userscriptsDir();
  fs.mkdirSync(userDir, {recursive: true});
  fs.writeFileSync(path.join(userDir, 'crasher.js'), 'window.__runs = (window.__runs || 0) + 1;\n', 'utf8');
  mgr.saveConfig({enabled: true, autoReload: false});
  mgr.init();

  const wc1 = makeVmWebContents('https://gemini.google.com/app');
  appEmitter.emit('web-contents-created', {}, wc1);

  // clean-exit does not trip crash guard
  wc1.emit('render-process-gone', {}, {reason: 'clean-exit'});
  assert.equal(mgr.getState().crashGuard.paused, false);

  // Inject first, then emit non-clean crash
  wc1.emit('dom-ready');
  await new Promise(r => setTimeout(r, 30));
  assert.equal(wc1._window.__runs, 1);

  wc1.emit('render-process-gone', {}, {reason: 'crashed'});
  const guardedState = await mgr.getLiveState();
  assert.equal(guardedState.crashGuard.paused, true);
  assert.equal(guardedState.crashGuard.reason, 'crashed');
  assert.deepEqual(guardedState.crashGuard.scripts, ['crasher.js']);
  assert.equal(guardedState.scripts.find(s => s.id === 'crasher.js').runtimeStatus, 'paused');
  assert.ok(stateNotifications >= 1);

  // Subsequent dom-ready skips execution while paused
  const wc2 = makeVmWebContents('https://gemini.google.com/app');
  appEmitter.emit('web-contents-created', {}, wc2);
  wc2.emit('dom-ready');
  await new Promise(r => setTimeout(r, 30));
  assert.equal(wc2._window.__runs, undefined);

  // Resuming via IPC allows scripts again
  const handlers = new Map();
  mgr.registerSettingsIpc({handleIpc(ch, fn) { handlers.set(ch, fn); }}, () => true);
  const resumed = await handlers.get('settings:set-userscripts-config')({}, {resumeCrashGuard: true});
  assert.equal(resumed.crashGuard.paused, false);
  assert.equal(wc2._window.__runs, 1);
});

test('disableAllScripts turns off custom and built-in scripts, clears crashGuard, and notifies tray listeners', async t => {
  const {root, env} = makeTempEnv(t);
  const builtinDir = path.join(root, 'builtins');
  fs.mkdirSync(builtinDir, {recursive: true});
  fs.writeFileSync(path.join(builtinDir, 'b.js'), 'window.__b = true; return () => { window.__b = false; };\n', 'utf8');

  const appEmitter = new EventEmitter();
  const mgr = userscripts._createManagerForTests({
    env,
    argv: ['node'],
    builtinDir,
    electron: {app: appEmitter},
    console: {log() {}, warn() {}, error() {}},
  });
  t.after(() => mgr.stopWatcher());

  const userDir = mgr.userscriptsDir();
  fs.mkdirSync(userDir, {recursive: true});
  fs.writeFileSync(path.join(userDir, 'u.js'), 'window.__u = true; return () => { window.__u = false; };\n', 'utf8');
  mgr.saveConfig({enabled: true, autoReload: false, enabledBuiltins: ['b.js']});
  mgr.init();

  let trayRefreshes = 0;
  mgr.onStateChanged(() => { trayRefreshes++; });

  const wc = makeVmWebContents('https://gemini.google.com/app');
  let reloads = 0;
  wc.reload = () => { reloads++; };
  appEmitter.emit('web-contents-created', {}, wc);
  wc.emit('dom-ready');
  await new Promise(r => setTimeout(r, 30));
  assert.equal(wc._window.__b, true);
  assert.equal(wc._window.__u, true);

  // Trip crash guard first, then emergency-disable everything
  wc.emit('render-process-gone', {}, {reason: 'oom'});
  assert.equal(mgr.getState().crashGuard.paused, true);
  assert.equal(mgr.hasAnyEnabledScripts(), true);

  const afterDisable = await mgr.disableAllScripts({reloadPages: true});
  assert.equal(afterDisable.enabled, false);
  assert.deepEqual(afterDisable.enabledBuiltins, []);
  assert.equal(afterDisable.hasAnyEnabledScripts, false);
  assert.equal(afterDisable.crashGuard.paused, false);
  assert.equal(wc._window.__b, false);
  assert.equal(wc._window.__u, false);
  assert.equal(reloads, 1);
  assert.ok(trayRefreshes >= 2);
});
