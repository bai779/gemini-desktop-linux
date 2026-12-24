// SPDX-License-Identifier: MIT
'use strict';

const test = require('node:test');
const assert = require('node:assert/strict');
const vm = require('node:vm');
const path = require('node:path');
const {EventEmitter, once} = require('node:events');
const {PassThrough} = require('node:stream');
const {spawn, spawnSync} = require('node:child_process');
const {createInterface} = require('node:readline');
const {
  createCapture,
  resolvePythonExecutable,
  classifyMissingDependencyError,
  openPortal,
} = require('./linux-capture.cjs');

function fixture(t, options = {}) {
  const streams = [];
  const document = {
    documentElement: {dataset: {}},
    querySelector(selector) {
      if (selector === 'window-picker') return this.panel;
      if (selector === 'shared-window-chips') return this.chip;
    },
  };
  const frame = {executeJavaScript: async code => vm.runInNewContext(code, {document})};
  const defaultOpen = onEnd => {
    const stream = {
      preview: Promise.resolve(document.cancel ? null : {kind: streams.length ? 2 : 1, png: 'preview'}),
      current: 'initial',
      async grab() { return this.current; },
      close() { this.closed = true; onEnd(); },
    };
    streams.push(stream);
    return stream;
  };
  const capture = createCapture(
    kind => kind === 1 ? 'Screen' : 'Window',
    options.open || defaultOpen,
    options.captureOptions
  );
  t.after(capture.stopAll);
  const list = () => capture.listWindowSources(frame);
  return {
    streams, frame, list, document, capture,
    async open() {
      document.panel = {
        dataset: {}, addEventListener(type, fn) { this[type] = fn; },
        removeEventListener(type) { delete this[type]; },
        querySelector: selector => selector === '.window-tile[aria-pressed="true"]',
      };
      return (await list())[0];
    },
    async confirm(sharing = true) {
      document.panel.click({target: {closest: selector => selector === '.continue-button'}});
      document.panel = null;
      document.chip = sharing;
      return list();
    },
    grab: source => capture.captureWindowSource(frame, source.id),
  };
}

function fakeChildProcess() {
  const child = new EventEmitter();
  child.pid = 424242;
  child.exitCode = null;
  child.signalCode = null;
  child.stdin = new PassThrough();
  child.stdout = new PassThrough();
  child.stderr = new PassThrough();
  child.kill = () => { child.killed = true; };
  return child;
}

test('resolvePythonExecutable honors env override, prefers /usr/bin/python3, and falls back to python3', () => {
  assert.equal(
    resolvePythonExecutable({GEMINI_SCREEN_CAPTURE_PYTHON: '/nix/store/abc/bin/python3'}, () => true),
    '/nix/store/abc/bin/python3'
  );
  assert.equal(
    resolvePythonExecutable({GEMINI_SCREEN_CAPTURE_PYTHON: '  /custom/python3  '}, () => false),
    '/custom/python3'
  );
  assert.equal(
    resolvePythonExecutable({GEMINI_SCREEN_CAPTURE_PYTHON: '   '}, p => p === '/usr/bin/python3'),
    '/usr/bin/python3'
  );
  assert.equal(
    resolvePythonExecutable({}, p => p === '/usr/bin/python3'),
    '/usr/bin/python3'
  );
  assert.equal(
    resolvePythonExecutable({}, () => false),
    'python3'
  );
  assert.equal(
    resolvePythonExecutable({}, () => { throw new Error('fs error'); }),
    'python3'
  );
});

test('classifyMissingDependencyError identifies missing Python, PyGObject, GStreamer GI, and required plugins', () => {
  const enoent = Object.assign(new Error('spawn python3 ENOENT'), {
    code: 'ENOENT',
    syscall: 'spawn python3',
    path: 'python3',
  });
  const pyRes = classifyMissingDependencyError(enoent);
  assert.equal(pyRes?.kind, 'python');
  assert.match(pyRes?.reason || '', /python3.*ENOENT/);

  const eacces = Object.assign(new Error('spawn /custom/py EACCES'), {
    code: 'EACCES',
    syscall: 'spawn /custom/py',
    path: '/custom/py',
  });
  assert.equal(classifyMissingDependencyError(eacces)?.kind, 'python');

  const giErr = classifyMissingDependencyError({
    stderr: "Traceback (most recent call last):\n  File \"linux-capture.py\", line 10, in <module>\n    import gi\nModuleNotFoundError: No module named 'gi'\n",
  });
  assert.equal(giErr?.kind, 'pygobject');
  assert.match(giErr?.hint || '', /python-gobject/);

  const giPy2Style = classifyMissingDependencyError({stderr: 'ImportError: No module named gi\n'});
  assert.equal(giPy2Style?.kind, 'pygobject');

  const gstNs = classifyMissingDependencyError({
    stderr: 'ValueError: Namespace Gst not available\n',
  });
  assert.equal(gstNs?.kind, 'gstreamer-gi');

  const gstVideoNs = classifyMissingDependencyError({
    stderr: 'ValueError: Namespace GstVideo not available for version 1.0\n',
  });
  assert.equal(gstVideoNs?.kind, 'gstreamer-gi');

  const pwPlugin = classifyMissingDependencyError({
    stderr: 'missing-dependency: Missing GStreamer plugin element(s): pipewiresrc\n',
  });
  assert.equal(pwPlugin?.kind, 'gstreamer-plugin');
  assert.deepEqual(pwPlugin?.elements, ['pipewiresrc']);
  assert.match(pwPlugin?.hint || '', /gst-plugin-pipewire/);

  const parseNoElem = classifyMissingDependencyError({
    stderr: 'gi.repository.GLib.GError: gst_parse_error: no element "pipewiresrc" (1)\n',
  });
  assert.equal(parseNoElem?.kind, 'gstreamer-plugin');
  assert.deepEqual(parseNoElem?.elements, ['pipewiresrc']);

  const pngPlugin = classifyMissingDependencyError({
    stderr: 'missing-dependency: Missing GStreamer plugin element(s): videoconvert, pngenc\n',
  });
  assert.equal(pngPlugin?.kind, 'gstreamer-plugin');
  assert.deepEqual(pngPlugin?.elements, ['videoconvert', 'pngenc']);
  assert.match(pngPlugin?.hint || '', /gst-plugins-base/);
  assert.match(pngPlugin?.hint || '', /gst-plugins-good/);
});

test('classifyMissingDependencyError ignores cancellations, portal errors, stream failures, and optional GL', () => {
  assert.equal(classifyMissingDependencyError(null), null);
  assert.equal(classifyMissingDependencyError(undefined), null);
  assert.equal(classifyMissingDependencyError(new Error('Wayland capture failed. Check the portal and GStreamer dependencies.')), null);
  assert.equal(classifyMissingDependencyError({stderr: 'RuntimeError: SelectSources failed (2)\n'}), null);
  assert.equal(classifyMissingDependencyError({stderr: 'StartFailed: No initial PipeWire frame\n'}), null);
  assert.equal(classifyMissingDependencyError({stderr: 'DMA-BUF unavailable: gst_parse_error: no element "glupload" (1). Using system memory.\n'}), null);
  assert.equal(classifyMissingDependencyError({stderr: ''}), null);
});

test('openPortal classifies real ENOENT spawn failure as missing Python dependency', async () => {
  let ended = false;
  const stream = openPortal(() => { ended = true; }, {
    python: path.join(__dirname, '__missing_python_for_test__'),
    forwardStderr: false,
  });
  await assert.rejects(stream.preview, err => {
    assert.equal(err.code, 'ENOENT');
    assert.equal(err.missingDependency?.kind, 'python');
    return true;
  });
  assert.equal(ended, true);
});

test('openPortal distinguishes missing dependency exit, portal cancel exit, and portal runtime error', async () => {
  // Missing gi module on stderr + non-zero exit -> missingDependency attached
  {
    const child = fakeChildProcess();
    const stream = openPortal(() => {}, {
      python: 'python3',
      spawn: () => child,
      forwardStderr: false,
    });
    child.stderr.end("ModuleNotFoundError: No module named 'gi'\n");
    child.stdout.end();
    child.exitCode = 1;
    child.emit('close', 1, null);
    await assert.rejects(stream.preview, err => {
      assert.equal(err.missingDependency?.kind, 'pygobject');
      return true;
    });
  }

  // Clean exit 0 (user cancelled portal picker) -> resolves null, no error
  {
    const child = fakeChildProcess();
    const stream = openPortal(() => {}, {
      python: 'python3',
      spawn: () => child,
      forwardStderr: false,
    });
    child.stderr.end();
    child.stdout.end();
    child.exitCode = 0;
    child.emit('close', 0, null);
    assert.equal(await stream.preview, null);
  }

  // Non-dependency portal failure -> rejects without missingDependency
  {
    const child = fakeChildProcess();
    const stream = openPortal(() => {}, {
      python: 'python3',
      spawn: () => child,
      forwardStderr: false,
    });
    child.stderr.end('RuntimeError: SelectSources failed (2)\n');
    child.stdout.end();
    child.exitCode = 1;
    child.emit('close', 1, null);
    await assert.rejects(stream.preview, err => {
      assert.equal(err.missingDependency, undefined);
      assert.equal(classifyMissingDependencyError(err), null);
      return true;
    });
  }
});

test('createCapture falls back to desktopCapturer on missing dependency and latches fallback mode', async t => {
  let openCalls = 0;
  let fallbackListCalls = 0;
  let fallbackGrabCalls = 0;
  const fallbackEvents = [];
  const legacySource = {id: 'window:900001:0', name: 'Entire screen', thumbnailDataUrl: 'data:image/png;base64,legacy'};

  const f = fixture(t, {
    open(onEnd) {
      openCalls += 1;
      const err = new Error('Wayland capture helper missing dependency (PyGObject (gi))');
      err.missingDependency = classifyMissingDependencyError({stderr: "ModuleNotFoundError: No module named 'gi'\n"});
      return {
        preview: Promise.reject(err),
        async grab() { throw new Error('should not grab'); },
        close() { onEnd(); },
      };
    },
    captureOptions: {
      fallback: {
        async listWindowSources() {
          fallbackListCalls += 1;
          return [legacySource];
        },
        async captureWindowSource(_frame, id) {
          fallbackGrabCalls += 1;
          return `captured:${id}`;
        },
      },
      onFallback(missingDep) {
        fallbackEvents.push(missingDep);
      },
    },
  });

  const first = await f.open();
  assert.deepEqual(first, legacySource);
  assert.equal(openCalls, 1);
  assert.equal(fallbackListCalls, 1);
  assert.equal(fallbackEvents.length, 1);
  assert.equal(fallbackEvents[0].kind, 'pygobject');

  // Subsequent polls and grabs stay on fallback without respawning the helper.
  assert.deepEqual(await f.list(), [legacySource]);
  assert.equal(await f.grab(legacySource), 'captured:window:900001:0');
  assert.equal(openCalls, 1);
  assert.equal(fallbackListCalls, 2);
  assert.equal(fallbackGrabCalls, 1);
  assert.equal(fallbackEvents.length, 1);
});

test('createCapture does not fall back on user cancellation or non-dependency portal errors', async t => {
  let fallbackCalls = 0;
  const fallback = {
    async listWindowSources() { fallbackCalls += 1; return []; },
    async captureWindowSource() { fallbackCalls += 1; return ''; },
  };

  // User cancels portal picker -> returns empty without fallback
  const cancelled = fixture(t, {captureOptions: {fallback}});
  cancelled.document.cancel = true;
  assert.equal(await cancelled.open(), undefined);
  assert.equal(fallbackCalls, 0);

  // Portal/runtime error (not missing dependency) -> rethrows without fallback
  const failed = fixture(t, {
    open(onEnd) {
      return {
        preview: Promise.reject(new Error('Wayland capture failed. Check the portal and GStreamer dependencies.')),
        async grab() { throw new Error('unused'); },
        close() { onEnd(); },
      };
    },
    captureOptions: {fallback},
  });
  await assert.rejects(failed.open(), /Wayland capture failed/);
  assert.equal(fallbackCalls, 0);
});

test('each send samples the current frame without reopening the portal', async t => {
  const f = fixture(t);
  assert.deepEqual(await f.list(), []);
  const source = await f.open();
  assert.deepEqual(await f.list(), [source]);
  assert.deepEqual(await f.confirm(), [source]);
  assert.equal(await f.grab(source), 'initial');
  f.streams[0].current = 'edited';
  assert.deepEqual(await f.list(), [source]);
  assert.equal(await f.grab(source), 'edited');
  assert.equal(f.streams.length, 1);
  await assert.rejects(f.capture.captureWindowSource({}, source.id));
});

test('an accepted source survives a delayed chip but stops when the chip is removed', async t => {
  t.mock.timers.enable({apis: ['Date']});
  const f = fixture(t);
  const source = await f.open();
  assert.deepEqual(await f.confirm(false), [source]);
  t.mock.timers.tick(2500);
  f.document.chip = true;
  assert.equal(await f.grab(source), 'initial');
  f.document.chip = false;
  assert.deepEqual(await f.list(), []);
  assert.equal(f.streams[0].closed, true);
});

test('polling cannot extend the wait for a missing chip', async t => {
  t.mock.timers.enable({apis: ['Date']});
  const f = fixture(t);
  const source = await f.open();
  await f.confirm(false);
  t.mock.timers.tick(4999);
  assert.deepEqual(await f.list(), [source]);
  t.mock.timers.tick(1);
  assert.deepEqual(await f.list(), []);
  assert.equal(f.streams[0].closed, true);
});

test('cancel preserves the previous selection, replacement closes it and invalidates old IDs', async t => {
  const f = fixture(t);
  const screen = await f.open();
  await f.confirm();
  const cancelled = await f.open();
  f.document.panel = null;
  assert.deepEqual(await f.list(), [screen]);
  assert.equal(f.streams[1].closed, true);
  await assert.rejects(f.grab(cancelled));
  assert.equal(await f.grab(screen), 'initial');
  const window = await f.open();
  assert.equal(window.name, 'Window');
  assert.deepEqual(await f.confirm(), [window]);
  assert.equal(f.streams[0].closed, true);
  await assert.rejects(f.grab(screen));
  f.streams[2].close();
  assert.deepEqual(await f.list(), []);
  await assert.rejects(f.grab(window));
});

test('cancelling the portal restores the active tile in the same picker response', async t => {
  const f = fixture(t);
  const screen = await f.open();
  await f.confirm();
  f.document.cancel = true;
  assert.deepEqual(await f.open(), screen);
  assert.deepEqual(await f.list(), [screen]);
  assert.equal(f.streams.length, 2);
  assert.equal(f.streams[1].closed, true);
  assert.equal(await f.grab(screen), 'initial');
});

test('explicit retry reopens a cancelled portal without reopening on background refresh', async t => {
  const f = fixture(t);
  f.document.cancel = true;
  assert.equal(await f.open(), undefined);
  assert.deepEqual(await f.list(), []);
  f.document.cancel = false;
  f.document.panel.click({target: {closest: selector => selector.includes('.empty-status')}});
  const [retry] = await f.list();
  assert.ok(retry);
  assert.equal(f.streams.length, 2);
});

test('removing the chip or losing the frame releases capture without Gemini polling', async t => {
  const f = fixture(t);
  await f.open();
  await f.confirm();
  f.document.chip = false;
  await new Promise(resolve => setTimeout(resolve, 650));
  assert.equal(f.streams[0].closed, true);
  await f.open();
  f.frame.detached = true;
  await new Promise(resolve => setTimeout(resolve, 650));
  assert.equal(f.streams[1].closed, true);
});

test('shutdown closes a pending picker and a running stream, dropping in-flight frames', async t => {
  const f = fixture(t);
  const screen = await f.open();
  await f.confirm();
  await f.open();
  const {promise, resolve} = Promise.withResolvers();
  f.streams[0].grab = () => promise;
  const reading = f.grab(screen);
  await new Promise(done => setImmediate(done));
  f.capture.stopAll();
  resolve('stale');
  await assert.rejects(reading);
  assert.ok(f.streams.every(stream => stream.closed));
});

function withGStreamer(t, run) {
  const python = resolvePythonExecutable();
  const probe = spawnSync(python, ['-I', '-c', `
import gi
gi.require_version('Gst', '1.0')
gi.require_version('GstVideo', '1.0')
from gi.repository import Gst, GstVideo
Gst.init(None)
assert all(Gst.ElementFactory.find(name) for name in ('videotestsrc', 'pngenc'))`]);
  if (probe.status !== 0) return t.skip('Optional PyGObject and GStreamer plugins unavailable');
  return run(python);
}

test('frame rate negotiation and first-frame fallback', t => withGStreamer(t, python => {
  const rates = spawnSync(python, ['-IB', 'linux-capture.test.py'], {cwd: __dirname, encoding: 'utf8'});
  assert.equal(rates.status, 0, rates.stderr);
}));

test('GStreamer returns fresh PNGs from one stream and stops on EOF', {timeout: 12000}, t => withGStreamer(t, async python => {
  const child = spawn(python, ['-I', '-c', `
import runpy
capture = runpy.run_path('linux-capture.py')
Gst = capture['Gst']
Gst.init(None)
pipeline = Gst.parse_launch('videotestsrc is-live=true pattern=ball ! '
                            'video/x-raw,width=640,height=360 ! fakesink name=latest sync=false')
capture['serve'](pipeline, 1)`], {cwd: __dirname, stdio: ['pipe', 'pipe', 'inherit']});
  t.after(() => child.kill());
  const exit = once(child, 'exit');
  const lines = createInterface({input: child.stdout})[Symbol.asyncIterator]();
  async function read(width) {
    const {png} = JSON.parse((await lines.next()).value);
    const bytes = Buffer.from(png.split(',')[1], 'base64');
    assert.equal(bytes.toString('ascii', 1, 4), 'PNG');
    assert.equal(bytes.readUInt32BE(16), width);
    return png;
  }
  await read(320);
  child.stdin.write('frame\n');
  const first = await read(640);
  await new Promise(resolve => setTimeout(resolve, 180));
  child.stdin.write('frame\n');
  assert.ok(await read(640) !== first);
  child.stdin.end();
  assert.deepEqual(await exit, [0, null]);
}));
