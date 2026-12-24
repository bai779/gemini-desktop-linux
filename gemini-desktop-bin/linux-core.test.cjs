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

function loadAuthWithMocks(t, {electronMock = null} = {}) {
  const authPath = path.join(__dirname, 'linux-auth.cjs');
  const origLoad = Module._load;

  delete require.cache[authPath];
  Module._load = function patchedLoad(request, parent, isMain) {
    if (request === 'electron') {
      if (electronMock === null) {
        const err = new Error('Cannot find module electron');
        err.code = 'MODULE_NOT_FOUND';
        throw err;
      }
      return electronMock;
    }
    return origLoad.call(this, request, parent, isMain);
  };

  let auth;
  try {
    auth = require(authPath);
  } finally {
    // Keep patched _load active only while test calls lazy getElectron()
  }

  t.after(() => {
    Module._load = origLoad;
    delete require.cache[authPath];
  });

  return auth;
}

test('fetchWithTimeout uses electron.net.fetch with credentials: omit when ready', async t => {
  const calls = [];
  const auth = loadAuthWithMocks(t, {
    electronMock: {
      app: {isReady: () => true, whenReady: async () => {}},
      net: {
        async fetch(url, opts) {
          calls.push({url, opts});
          return {ok: true, status: 200, text: async () => 'ok'};
        },
      },
    },
  });

  const resp = await auth.fetchWithTimeout('https://example.test/token', {method: 'POST'}, 500);
  assert.equal(resp.ok, true);
  assert.equal(calls.length, 1);
  assert.equal(calls[0].url, 'https://example.test/token');
  assert.equal(calls[0].opts.method, 'POST');
  assert.equal(calls[0].opts.credentials, 'omit');
  assert.ok(calls[0].opts.signal instanceof AbortSignal);
  assert.equal(calls[0].opts.signal.aborted, false);
});

test('fetchWithTimeout awaits app.whenReady() before starting the request timeout timer', async t => {
  let ready = false;
  const calls = [];
  const auth = loadAuthWithMocks(t, {
    electronMock: {
      app: {
        isReady: () => ready,
        whenReady: () => new Promise(resolve => {
          setTimeout(() => {
            ready = true;
            resolve();
          }, 70);
        }),
      },
      net: {
        fetch(url, opts) {
          calls.push({url, opts});
          return new Promise((resolve, reject) => {
            const timer = setTimeout(() => resolve({ok: true, status: 200}), 50);
            opts.signal.addEventListener('abort', () => {
              clearTimeout(timer);
              reject(new DOMException('Aborted', 'AbortError'));
            }, {once: true});
          });
        },
      },
    },
  });

  // Total time ~120ms > 90ms timeoutMs, so this only passes if timeout starts AFTER whenReady()
  const resp = await auth.fetchWithTimeout('https://example.test/ready', {}, 90);
  assert.equal(resp.ok, true);
  assert.equal(calls.length, 1);
  assert.equal(calls[0].opts.credentials, 'omit');
});

test('fetchWithTimeout aborts electron.net.fetch when request exceeds timeoutMs', async t => {
  let aborted = false;
  const auth = loadAuthWithMocks(t, {
    electronMock: {
      app: {isReady: () => true, whenReady: async () => {}},
      net: {
        fetch(_url, opts) {
          return new Promise((_resolve, reject) => {
            opts.signal.addEventListener('abort', () => {
              aborted = true;
              reject(new DOMException('Aborted', 'AbortError'));
            }, {once: true});
          });
        },
      },
    },
  });

  await assert.rejects(
    () => auth.fetchWithTimeout('https://example.test/slow', {}, 40),
    err => err && err.name === 'AbortError',
  );
  assert.equal(aborted, true);
});

test('fetchWithTimeout bounds hanging whenReady() and falls back to global fetch', async t => {
  const origFetch = globalThis.fetch;
  const globalCalls = [];
  globalThis.fetch = async (url, opts) => {
    globalCalls.push({url, opts});
    return {ok: true, status: 200};
  };
  t.after(() => { globalThis.fetch = origFetch; });

  const auth = loadAuthWithMocks(t, {
    electronMock: {
      app: {
        isReady: () => false,
        whenReady: () => new Promise(() => {}),
      },
      net: {
        fetch: async () => { throw new Error('should not call net.fetch while not ready'); },
      },
    },
  });

  const resp = await auth.fetchWithTimeout('https://example.test/hang-ready', {method: 'GET'}, 40);
  assert.equal(resp.ok, true);
  assert.equal(globalCalls.length, 1);
  assert.equal(globalCalls[0].url, 'https://example.test/hang-ready');
  assert.ok(globalCalls[0].opts.signal instanceof AbortSignal);
});

test('fetchWithTimeout falls back to global fetch outside Electron and enforces timeout', async t => {
  const origFetch = globalThis.fetch;
  const globalCalls = [];
  globalThis.fetch = (url, opts) => {
    globalCalls.push({url, opts});
    if (url.endsWith('/ok')) {
      return Promise.resolve({ok: true, status: 200});
    }
    return new Promise((_resolve, reject) => {
      opts.signal.addEventListener('abort', () => {
        reject(new DOMException('Aborted', 'AbortError'));
      }, {once: true});
    });
  };
  t.after(() => { globalThis.fetch = origFetch; });

  const auth = loadAuthWithMocks(t, {electronMock: null});

  const okResp = await auth.fetchWithTimeout('https://example.test/ok', {method: 'GET'}, 200);
  assert.equal(okResp.ok, true);
  assert.equal(globalCalls.length, 1);
  assert.equal(globalCalls[0].opts.credentials, undefined);

  await assert.rejects(
    () => auth.fetchWithTimeout('https://example.test/timeout', {}, 35),
    err => err && err.name === 'AbortError',
  );
});

test('linux.cjs fallback refreshConnectorToken reuses electron.net.fetch via linux-auth.cjs', async t => {
  const xdgConfig = makeTempDir(t, 'test-proxy-refresh-');
  const authDir = path.join(xdgConfig, 'gemini-desktop');
  fs.mkdirSync(authDir, {recursive: true});
  fs.writeFileSync(path.join(authDir, 'connector-auth.json'), JSON.stringify({
    refreshToken: 'rt-test',
    accountKey: 'acct-key-1',
    email: 'user@example.test',
  }));

  const netCalls = [];
  const origLoad = Module._load;
  const authPath = path.join(__dirname, 'linux-auth.cjs');
  const linuxPath = path.join(__dirname, 'linux.cjs');

  const mockElectron = {
    app: Object.assign(new EventEmitter(), {
      setDesktopName() {},
      commandLine: {getSwitchValue: () => '', appendSwitch() {}, hasSwitch: () => false},
      setPath() {},
      getPath: name => path.join(REPO_TMP_ROOT, `mock-${name}`),
      getLocale: () => 'en-US',
      isReady: () => true,
      whenReady: async () => {},
    }),
    net: {
      async fetch(url, opts) {
        netCalls.push({url, opts});
        return {
          ok: true,
          status: 200,
          text: async () => JSON.stringify({access_token: 'new-token', expires_in: 3600}),
        };
      },
    },
    BaseWindow: {getAllWindows: () => []},
    Menu: {buildFromTemplate: () => ({popup() {}})},
    Tray: class {},
    clipboard: {writeText() {}},
    desktopCapturer: {getSources: async () => []},
    globalShortcut: {register: () => true, unregister() {}, unregisterAll() {}, isRegistered: () => false},
    nativeImage: {createFromPath: () => ({resize: () => ({})})},
    screen: {getAllDisplays: () => []},
    shell: {},
    dialog: {},
    webContents: {getAllWebContents: () => []},
  };

  const savedXdg = process.env.XDG_CONFIG_HOME;
  const savedAccessToken = process.env.GEMINI_ACCESS_TOKEN;
  process.env.XDG_CONFIG_HOME = xdgConfig;
  delete process.env.GEMINI_ACCESS_TOKEN;

  delete require.cache[authPath];
  delete require.cache[linuxPath];
  Module._load = function patchedLoad(request, parent, isMain) {
    if (request === 'electron') return mockElectron;
    return origLoad.call(this, request, parent, isMain);
  };

  t.after(() => {
    Module._load = origLoad;
    delete require.cache[authPath];
    delete require.cache[linuxPath];
    if (savedXdg === undefined) delete process.env.XDG_CONFIG_HOME;
    else process.env.XDG_CONFIG_HOME = savedXdg;
    if (savedAccessToken === undefined) delete process.env.GEMINI_ACCESS_TOKEN;
    else process.env.GEMINI_ACCESS_TOKEN = savedAccessToken;
  });

  const linux = require(linuxPath);
  const ok = await linux.refreshConnectorToken(true);
  assert.equal(ok, true);
  assert.equal(netCalls.length, 1);
  assert.equal(netCalls[0].url, 'https://www.googleapis.com/oauth2/v4/token');
  assert.equal(netCalls[0].opts.credentials, 'omit');
  assert.ok(netCalls[0].opts.signal instanceof AbortSignal);
});
