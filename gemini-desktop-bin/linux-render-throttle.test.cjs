// SPDX-License-Identifier: MIT
'use strict';

const test = require('node:test');
const assert = require('node:assert/strict');
const EventEmitter = require('node:events');
const Module = require('node:module');
const path = require('node:path');
const vm = require('node:vm');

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
  appEmitter.getPath = () => '/tmp';

  const mockElectron = {
    app: appEmitter,
    BaseWindow: {getAllWindows: () => []},
    Menu: {buildFromTemplate: () => ({popup() {}})},
    Tray: class {},
    desktopCapturer: {getSources: async () => []},
    globalShortcut: globalShortcutOverride || {register: () => true, unregister() {}, unregisterAll() {}, isRegistered: () => false},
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
    delete require.cache[linuxPath];
    for (const k of Object.keys(extraEnv)) {
      if (savedEnv[k] === undefined) delete process.env[k];
      else process.env[k] = savedEnv[k];
    }
  });

  return mod;
}

function createFakePageContext() {
  const docListeners = new Map();
  const appended = [];
  const classSet = new Set();
  const rootEl = {
    classList: {
      toggle(cls, force) {
        if (force === undefined) {
          if (classSet.has(cls)) classSet.delete(cls);
          else classSet.add(cls);
          return classSet.has(cls);
        }
        if (force) classSet.add(cls);
        else classSet.delete(cls);
        return Boolean(force);
      },
      contains(cls) {
        return classSet.has(cls);
      },
    },
  };
  const headEl = {
    appendChild(node) {
      appended.push(node);
      return node;
    },
  };
  const document = {
    hidden: false,
    documentElement: rootEl,
    head: headEl,
    getElementById(id) {
      return appended.find(n => n.id === id) || null;
    },
    createElement(tag) {
      return {tagName: tag.toUpperCase(), id: '', textContent: ''};
    },
    addEventListener(type, fn) {
      if (!docListeners.has(type)) docListeners.set(type, new Set());
      docListeners.get(type).add(fn);
    },
    dispatchVisibilityChange(hidden) {
      document.hidden = Boolean(hidden);
      for (const fn of (docListeners.get('visibilitychange') || [])) fn();
    },
  };

  let nativeSeq = 0;
  const nativeCallbacks = new Map();
  const win = {
    setTimeout,
    clearTimeout,
    console: {log() {}, warn() {}, error() {}},
    performance: {now: () => Date.now()},
    document,
    requestAnimationFrame(cb) {
      const id = ++nativeSeq;
      nativeCallbacks.set(id, cb);
      return id;
    },
    cancelAnimationFrame(id) {
      nativeCallbacks.delete(id);
    },
  };
  win.window = win;

  const flushNativeFrames = (ts = 100) => {
    const batch = Array.from(nativeCallbacks.entries());
    nativeCallbacks.clear();
    for (const [, cb] of batch) cb(ts);
    return batch.length;
  };

  const ctx = vm.createContext(win);
  return {win, ctx, document, appended, nativeCallbacks, flushNativeFrames};
}

test('buildRenderThrottleBootstrap injects CSS, passes through focused rAF, throttles unfocused rAF, and handles cancel/visibility', async t => {
  const linux = loadLinuxWithMockElectron(t);
  const {win, ctx, document, appended, nativeCallbacks, flushNativeFrames} = createFakePageContext();

  const bootstrap = linux._buildRenderThrottleBootstrap(40);
  vm.runInContext(bootstrap, ctx);
  // Idempotent second run
  vm.runInContext(bootstrap, ctx);

  assert.equal(appended.length, 1);
  assert.equal(appended[0].id, 'gemini-linux-perf-throttle-style');
  assert.match(appended[0].textContent, /contain:\s*layout paint/);
  assert.match(appended[0].textContent, /animation-play-state:\s*paused !important/);

  const ctrl = win.__geminiLinuxRenderThrottle;
  assert.ok(ctrl);
  assert.equal(ctrl.isUnfocused(), false);

  // Focused mode delegates directly to native requestAnimationFrame
  let calls = [];
  win.requestAnimationFrame(ts => calls.push(['focused-1', ts]));
  const cancelFocusedId = win.requestAnimationFrame(ts => calls.push(['focused-canceled', ts]));
  win.cancelAnimationFrame(cancelFocusedId);
  assert.equal(nativeCallbacks.size, 1);
  flushNativeFrames(10);
  assert.deepEqual(calls, [['focused-1', 10]]);

  // Switch to unfocused -> toggles class, queues rAF behind 40ms timer, isolates exceptions
  ctrl.setUnfocused(true);
  assert.equal(ctrl.isUnfocused(), true);
  assert.equal(document.documentElement.classList.contains('gemini-linux-unfocused'), true);

  calls = [];
  win.requestAnimationFrame(() => { throw new Error('boom'); });
  const canceledQueuedId = win.requestAnimationFrame(() => calls.push('queued-canceled'));
  win.requestAnimationFrame(ts => calls.push(['queued-ok', ts]));
  win.cancelAnimationFrame(canceledQueuedId);

  // Before timer expires, nothing should have scheduled on native rAF yet
  assert.equal(nativeCallbacks.size, 0);
  await new Promise(r => setTimeout(r, 70));
  assert.equal(nativeCallbacks.size, 1, 'throttled timer should schedule one native flush rAF');
  flushNativeFrames(55);
  assert.deepEqual(calls, [['queued-ok', 55]]);

  // Switching back to focus while queued flushes immediately without waiting for timer
  calls = [];
  win.requestAnimationFrame(ts => calls.push(['resume-flush', ts]));
  assert.equal(nativeCallbacks.size, 0);
  ctrl.setUnfocused(false);
  assert.equal(document.documentElement.classList.contains('gemini-linux-unfocused'), false);
  assert.equal(nativeCallbacks.size, 1);
  flushNativeFrames(77);
  assert.deepEqual(calls, [['resume-flush', 77]]);

  // When unfocused becomes hidden, queued timer yields immediately to native rAF so Chromium suspends it
  ctrl.setUnfocused(true);
  calls = [];
  win.requestAnimationFrame(ts => calls.push(['hidden-handoff', ts]));
  assert.equal(nativeCallbacks.size, 0);
  document.dispatchVisibilityChange(true);
  assert.equal(nativeCallbacks.size, 1);
  flushNativeFrames(99);
  assert.deepEqual(calls, [['hidden-handoff', 99]]);
});

test('attachWindowRenderThrottle debounces blur (400ms), cancels on focus, syncs dom-ready, and honors GEMINI_DISABLE_BLUR_THROTTLE', async t => {
  {
    const linux = loadLinuxWithMockElectron(t, {GEMINI_DISABLE_BLUR_THROTTLE: ''});
    const win = new EventEmitter();
    t.after(() => win.emit('closed'));
    let focused = true;
    win.isDestroyed = () => false;
    win.isFocused = () => focused;

    const wc = new EventEmitter();
    const executed = [];
    let currentUrl = 'file:///app/src/loading.html';
    wc.isDestroyed = () => false;
    wc.getType = () => 'window';
    wc.getURL = () => currentUrl;
    wc.executeJavaScript = async code => { executed.push(code); };
    win.contentView = {children: [{webContents: wc}]};

    assert.equal(linux.attachWindowRenderThrottle(win), true);
    assert.equal(linux.attachWindowRenderThrottle(win), false, 'should not attach twice');
    assert.equal(executed.length, 0, 'non-Gemini loading URL should be skipped');

    // Navigate to Gemini main URL -> dom-ready injects and syncs current focused state
    currentUrl = 'https://gemini.google.com/app/test';
    wc.emit('dom-ready');
    assert.equal(executed.length, 1);
    assert.match(executed[0], /setUnfocused\(false\)/);

    // Quick blur then focus within 400ms should not trigger unfocused state
    focused = false;
    win.emit('blur');
    await new Promise(r => setTimeout(r, 150));
    focused = true;
    win.emit('focus');
    const afterFocusCount = executed.length;
    await new Promise(r => setTimeout(r, 320));
    assert.equal(
      executed.slice(afterFocusCount).some(c => c.includes('setUnfocused(true)')),
      false,
      'short blur followed by focus must not apply blur throttle'
    );

    // Sustained blur > 400ms applies setUnfocused(true)
    focused = false;
    win.emit('blur');
    await new Promise(r => setTimeout(r, 460));
    assert.match(executed[executed.length - 1], /setUnfocused\(true\)/);

    // Focus restores immediately
    focused = true;
    win.emit('focus');
    assert.match(executed[executed.length - 1], /setUnfocused\(false\)/);

    win.emit('closed');
  }

  // Opt-out env var disables attachment cleanly
  {
    const linux = loadLinuxWithMockElectron(t, {GEMINI_DISABLE_BLUR_THROTTLE: '1'});
    const win = new EventEmitter();
    win.isDestroyed = () => false;
    win.isFocused = () => true;
    win.contentView = {children: []};
    assert.equal(linux.attachWindowRenderThrottle(win), false);
  }
});

test('onCuaStatus suspends blur throttle while CUA is active and resumes when idle', async t => {
  const linux = loadLinuxWithMockElectron(t, {GEMINI_DISABLE_BLUR_THROTTLE: ''});
  const win = new EventEmitter();
  t.after(() => {
    linux.onCuaStatus({active: false});
    win.emit('closed');
  });
  let focused = false;
  win.isDestroyed = () => false;
  win.isFocused = () => focused;

  const wc = new EventEmitter();
  const executed = [];
  wc.isDestroyed = () => false;
  wc.getType = () => 'window';
  wc.getURL = () => 'https://gemini.google.com/app/cua';
  wc.executeJavaScript = async code => { executed.push(code); };
  win.contentView = {children: [{webContents: wc}]};

  assert.equal(linux.attachWindowRenderThrottle(win), true);
  assert.match(executed[executed.length - 1], /setUnfocused\(true\)/);

  // Activating CUA immediately unthrottles even though window is unfocused.
  linux.onCuaStatus({active: true});
  assert.match(executed[executed.length - 1], /setUnfocused\(false\)/);

  // Blur events while CUA is active must not re-engage throttling.
  const countDuringCua = executed.length;
  win.emit('blur');
  await new Promise(r => setTimeout(r, 460));
  assert.equal(
    executed.slice(countDuringCua).some(c => c.includes('setUnfocused(true)')),
    false,
    'blur throttle must stay suspended while CUA is active'
  );

  // Ending CUA while still unfocused re-engages throttling after grace period.
  const countAfterStop = executed.length;
  linux.onCuaStatus({active: false});
  await new Promise(r => setTimeout(r, 460));
  assert.equal(
    executed.slice(countAfterStop).some(c => c.includes('setUnfocused(true)')),
    true,
    'blur throttle should resume after CUA stops while unfocused'
  );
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
    const linux = loadLinuxWithMockElectron(t, {GEMINI_CUA_STOP_SHORTCUT: undefined}, mockShortcut);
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
    const linux = loadLinuxWithMockElectron(t, {GEMINI_CUA_STOP_SHORTCUT: 'none'}, mockShortcut);
    linux.onCuaStatus({active: true});
    assert.deepEqual(registered, []);
    linux.onCuaStatus({active: false});
    assert.deepEqual(unregistered, []);
  }
});
