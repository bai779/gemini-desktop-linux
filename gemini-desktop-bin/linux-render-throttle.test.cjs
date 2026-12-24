// SPDX-License-Identifier: MIT
'use strict';

const test = require('node:test');
const assert = require('node:assert/strict');
const EventEmitter = require('node:events');
const Module = require('node:module');
const path = require('node:path');

function loadLinuxWithMockElectron(t, extraEnv = {}, globalShortcutOverride = null) {
  const linuxPath = path.join(__dirname, 'linux.cjs');
  const origLoad = Module._load;
  const savedEnv = {};
  for (const k of Object.keys(extraEnv)) {
    savedEnv[k] = process.env[k];
    if (extraEnv[k] === undefined) delete process.env[k];
    else process.env[k] = extraEnv[k];
  }

  const appEmitter = new EventEmitter();
  appEmitter.setDesktopName = () => {};
  appEmitter.commandLine = {
    getSwitchValue: () => '',
    appendSwitch: () => {},
    hasSwitch: () => false,
  };
  appEmitter.setPath = () => {};
  appEmitter.getPath = name => path.join(__dirname, '..', '.tmp', `mock-${name}`);
  appEmitter.getLocale = () => 'en-US';

  const trayMenus = [];
  class MockTray extends EventEmitter {
    constructor() {
      super();
      this.destroyed = false;
    }
    setToolTip() {}
    setContextMenu(menu) { trayMenus.push(menu); }
    isDestroyed() { return this.destroyed; }
    destroy() { this.destroyed = true; }
  }

  const mockElectron = {
    app: appEmitter,
    BaseWindow: {getAllWindows: () => []},
    Menu: {buildFromTemplate: tpl => ({template: tpl, popup() {}})},
    Tray: MockTray,
    desktopCapturer: {getSources: async () => []},
    globalShortcut: globalShortcutOverride || {
      register: () => true,
      unregister() {},
      unregisterAll() {},
      isRegistered: () => false,
    },
    nativeImage: {createFromPath: () => ({resize: () => ({})})},
    screen: {getAllDisplays: () => []},
    shell: {},
    dialog: {},
    webContents: {getAllWebContents: () => []},
  };

  delete require.cache[linuxPath];
  Module._load = function patchedLoad(request, parent, isMain) {
    if (request === 'electron') return mockElectron;
    return origLoad.call(this, request, parent, isMain);
  };

  let mod;
  try {
    mod = require(linuxPath);
  } finally {
    Module._load = origLoad;
  }

  t.after(() => {
    try { mod.stop?.(); } catch {}
    delete require.cache[linuxPath];
    for (const k of Object.keys(extraEnv)) {
      if (savedEnv[k] === undefined) delete process.env[k];
      else process.env[k] = savedEnv[k];
    }
  });

  return {linux: mod, trayMenus};
}

test('render throttle bootstrap is removed and blur/focus never injects rAF or CSS throttling', async t => {
  const {linux} = loadLinuxWithMockElectron(t);
  assert.equal(linux._buildRenderThrottleBootstrap, undefined);

  const win = new EventEmitter();
  t.after(() => win.emit('closed'));
  let focused = true;
  win.isDestroyed = () => false;
  win.isFocused = () => focused;
  win.isVisible = () => true;
  win.isMinimized = () => false;
  win.isMaximized = () => false;
  win.isFullScreen = () => false;
  win.getBounds = () => ({x: 100, y: 100, width: 1000, height: 800});

  const wc = new EventEmitter();
  const executed = [];
  wc.isDestroyed = () => false;
  wc.getType = () => 'window';
  wc.getURL = () => 'https://gemini.google.com/app/test';
  wc.executeJavaScript = async code => { executed.push(code); };
  win.contentView = {children: [{webContents: wc}]};

  assert.equal(linux.attachWindowRenderThrottle(win), false);

  let boundsChanges = 0;
  linux.trackMainWindowBounds(win, () => { boundsChanges++; });

  wc.emit('dom-ready');
  focused = false;
  win.emit('blur');
  await new Promise(r => setTimeout(r, 50));
  focused = true;
  win.emit('focus');
  win.emit('show');
  linux.onCuaStatus({active: true});
  linux.onCuaStatus({active: false});

  assert.deepEqual(executed, [], 'must never inject rAF/CSS throttle scripts into renderer');
  assert.equal(boundsChanges, 0);
});

test('onCuaStatus registers temporary emergency-stop shortcut while active and honors GEMINI_CUA_STOP_SHORTCUT=none', t => {
  const registered = [];
  const unregistered = [];
  const callbacks = new Map();
  const mockShortcut = {
    register(accel, cb) {
      registered.push(accel);
      callbacks.set(accel, cb);
      return true;
    },
    unregister(accel) {
      unregistered.push(accel);
      callbacks.delete(accel);
    },
    unregisterAll() {},
    isRegistered: accel => callbacks.has(accel),
  };

  {
    const {linux} = loadLinuxWithMockElectron(t, {GEMINI_CUA_STOP_SHORTCUT: undefined}, mockShortcut);
    let stopped = 0;
    linux.initCuaControl({stopCua: () => { stopped++; }});
    linux.onCuaStatus({active: true});
    assert.deepEqual(registered, ['Control+Shift+Escape']);
    callbacks.get('Control+Shift+Escape')?.();
    assert.equal(stopped, 1);
    linux.onCuaStatus({active: false});
    assert.deepEqual(unregistered, ['Control+Shift+Escape']);
  }

  {
    registered.length = 0;
    unregistered.length = 0;
    const {linux} = loadLinuxWithMockElectron(t, {GEMINI_CUA_STOP_SHORTCUT: 'Ctrl+Alt+S'}, mockShortcut);
    let stopped = 0;
    linux.initCuaControl({stopCua: () => { stopped++; }});
    linux.onCuaStatus({active: true});
    assert.deepEqual(registered, ['Control+Alt+S']);
    callbacks.get('Control+Alt+S')?.();
    assert.equal(stopped, 1);
    linux.onCuaStatus({active: false});
    assert.deepEqual(unregistered, ['Control+Alt+S']);
  }

  {
    registered.length = 0;
    unregistered.length = 0;
    const {linux} = loadLinuxWithMockElectron(t, {GEMINI_CUA_STOP_SHORTCUT: 'none'}, mockShortcut);
    linux.onCuaStatus({active: true});
    assert.deepEqual(registered, []);
    linux.onCuaStatus({active: false});
    assert.deepEqual(unregistered, []);
  }
});
