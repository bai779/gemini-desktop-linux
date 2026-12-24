// SPDX-License-Identifier: MIT
'use strict';

const test = require('node:test');
const assert = require('node:assert/strict');
const EventEmitter = require('node:events');
const fs = require('node:fs');
const Module = require('node:module');
const path = require('node:path');

const REPO_TMP_ROOT = path.join(__dirname, '..', '.tmp');

function makeTempDir(t, prefix) {
  fs.mkdirSync(REPO_TMP_ROOT, {recursive: true});
  const dir = fs.mkdtempSync(path.join(REPO_TMP_ROOT, prefix));
  t.after(() => {
    try { fs.rmSync(dir, {recursive: true, force: true}); } catch {}
  });
  return dir;
}

function loadLinuxWithMocks(t, {extraEnv = {}, electronOverrides = {}, nativeAddon = null} = {}) {
  const linuxPath = path.join(__dirname, 'linux.cjs');
  const nativePath = path.join(__dirname, 'gemini_native.node');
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
  appEmitter.getPath = name => path.join(REPO_TMP_ROOT, `mock-${name}`);
  appEmitter.getLocale = () => 'en-US';
  appEmitter.isReady = () => true;
  appEmitter.whenReady = async () => {};

  const mockTrayInstances = [];
  class MockTray extends EventEmitter {
    constructor(icon) {
      super();
      this.icon = icon;
      this.destroyed = false;
      this.menu = null;
      mockTrayInstances.push(this);
    }
    setToolTip(tip) { this.tooltip = tip; }
    setContextMenu(menu) { this.menu = menu; }
    isDestroyed() { return this.destroyed; }
    destroy() { this.destroyed = true; }
  }

  const mockElectron = {
    app: appEmitter,
    BaseWindow: {getAllWindows: () => []},
    Menu: {buildFromTemplate: tpl => ({template: tpl, popup() {}})},
    Tray: MockTray,
    clipboard: {writeText: () => {}},
    desktopCapturer: {getSources: async () => []},
    globalShortcut: {
      register: () => true,
      unregister() {},
      unregisterAll() {},
      isRegistered: () => false,
    },
    nativeImage: {createFromPath: () => ({resize: () => ({})})},
    Notification: class MockNotification {
      static isSupported() { return true; }
      constructor(opts) { this.opts = opts; }
      show() {}
    },
    screen: {getAllDisplays: () => []},
    shell: {},
    dialog: {},
    webContents: {getAllWebContents: () => []},
    ...electronOverrides,
  };

  if (electronOverrides.app) {
    mockElectron.app = Object.assign(appEmitter, electronOverrides.app);
  }

  delete require.cache[linuxPath];
  Module._load = function patchedLoad(request, parent, isMain) {
    if (request === 'electron') return mockElectron;
    if (nativeAddon !== null && (request === './gemini_native.node' || request === nativePath)) {
      if (nativeAddon instanceof Error) throw nativeAddon;
      return nativeAddon;
    }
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

  return {linux: mod, mockElectron, appEmitter, mockTrayInstances};
}

test('resolveAutostartExec honors sanitized GEMINI_DESKTOP_EXEC and non-FHS fallback', t => {
  const {linux} = loadLinuxWithMocks(t);

  assert.equal(
    linux.resolveAutostartExec('  /nix/store/abc/bin/gemini-desktop\n', () => true),
    '/nix/store/abc/bin/gemini-desktop',
  );
  assert.equal(
    linux.resolveAutostartExec('/opt/gemini\nExec=evil', () => true),
    '/usr/bin/gemini-desktop',
  );
  assert.equal(
    linux.resolveAutostartExec('/opt/gemini\rExec=evil', () => false),
    'gemini-desktop',
  );
  assert.equal(
    linux.resolveAutostartExec('   \r\n  ', () => true),
    '/usr/bin/gemini-desktop',
  );
  assert.equal(
    linux.resolveAutostartExec('', () => false),
    'gemini-desktop',
  );
  assert.equal(
    linux.resolveAutostartExec(undefined, p => p === '/usr/bin/gemini-desktop'),
    '/usr/bin/gemini-desktop',
  );
});

test('setAutostart writes desktop entry with GEMINI_DESKTOP_EXEC and removes it on disable', t => {
  const xdgConfig = makeTempDir(t, 'test-autostart-');
  const {linux} = loadLinuxWithMocks(t, {
    extraEnv: {
      XDG_CONFIG_HOME: xdgConfig,
      GEMINI_DESKTOP_EXEC: '  /run/current-system/sw/bin/gemini-desktop  ',
    },
  });

  assert.equal(linux.setAutostart(true), true);
  assert.equal(linux.autostartStatus(), true);
  const desktopPath = path.join(xdgConfig, 'autostart', 'com.google.Gemini.desktop');
  const content = fs.readFileSync(desktopPath, 'utf8');
  assert.match(content, /^Exec=\/run\/current-system\/sw\/bin\/gemini-desktop --hide$/m);
  assert.match(content, /^TryExec=\/run\/current-system\/sw\/bin\/gemini-desktop$/m);

  assert.equal(linux.setAutostart(false), true);
  assert.equal(linux.autostartStatus(), false);
  assert.equal(fs.existsSync(desktopPath), false);
});
