// SPDX-License-Identifier: MIT
'use strict';

const {spawn} = require('node:child_process');
const fs = require('node:fs');
const path = require('node:path');
const readline = require('node:readline');

const MAX_STDERR_BYTES = 16 * 1024;
const REQUIRED_GST_ELEMENTS = new Set([
  'pipewiresrc',
  'capsfilter',
  'fakesink',
  'videoconvert',
  'videoscale',
  'pngenc',
]);

function resolvePythonExecutable(env = process.env, existsSync = fs.existsSync) {
  const override = typeof env?.GEMINI_SCREEN_CAPTURE_PYTHON === 'string'
    ? env.GEMINI_SCREEN_CAPTURE_PYTHON.trim()
    : '';
  if (override) return override;
  try {
    if (existsSync('/usr/bin/python3')) return '/usr/bin/python3';
  } catch {}
  return 'python3';
}

function firstMatchingLine(text, regex) {
  for (const line of String(text || '').split(/\r?\n/)) {
    const trimmed = line.trim();
    if (trimmed && regex.test(trimmed)) return trimmed;
  }
  return '';
}

function gstreamerPluginHints(elements) {
  const hints = [];
  const add = hint => {
    if (!hints.includes(hint)) hints.push(hint);
  };
  for (const element of elements) {
    if (element === 'pipewiresrc') {
      add('gst-plugin-pipewire (Arch) / gstreamer1.0-pipewire (Debian/Ubuntu) / pipewire-gstreamer (Fedora)');
    } else if (element === 'pngenc') {
      add('gst-plugins-good (Arch) / gstreamer1.0-plugins-good (Debian/Ubuntu) / gstreamer1-plugins-good (Fedora)');
    } else if (element === 'videoconvert' || element === 'videoscale') {
      add('gst-plugins-base (Arch) / gstreamer1.0-plugins-base (Debian/Ubuntu) / gstreamer1-plugins-base (Fedora)');
    } else if (element === 'capsfilter' || element === 'fakesink') {
      add('gstreamer (Arch) / gstreamer1.0-plugins-base (Debian/Ubuntu) / gstreamer1 (Fedora)');
    }
  }
  return hints.length
    ? hints.join('; ')
    : 'gstreamer, gst-plugin-pipewire, gst-plugins-base, and gst-plugins-good';
}

function classifyMissingDependencyError(input) {
  if (!input) return null;
  if (typeof input === 'object' && input.missingDependency && typeof input.missingDependency === 'object') {
    return input.missingDependency;
  }

  const err = input instanceof Error ? input : (input.error ?? input);
  const python = typeof input.python === 'string' ? input.python : (err?.path || '');

  if (err && typeof err === 'object') {
    const code = err.code;
    const syscall = typeof err.syscall === 'string' ? err.syscall : '';
    if ((code === 'ENOENT' || code === 'EACCES' || code === 'ENOTDIR') && (!syscall || syscall.startsWith('spawn'))) {
      const target = python || 'python3';
      return {
        kind: 'python',
        dependency: 'Python 3',
        reason: `Python executable "${target}" unavailable (${code})`,
        hint: 'python3 (or set GEMINI_SCREEN_CAPTURE_PYTHON)',
      };
    }
  }

  const text = typeof input === 'string'
    ? input
    : (typeof input.stderr === 'string' && input.stderr.trim()
      ? input.stderr
      : (typeof err?.stderr === 'string' && err.stderr.trim()
        ? err.stderr
        : (typeof err?.message === 'string' ? err.message : '')));

  if (!text) return null;

  const missingElementsMatch = text.match(/missing-dependency:\s*Missing GStreamer plugin element\(s\):\s*([^\r\n]+)/i);
  if (missingElementsMatch) {
    const elements = missingElementsMatch[1]
      .split(',')
      .map(s => s.trim())
      .filter(s => REQUIRED_GST_ELEMENTS.has(s));
    if (elements.length > 0) {
      return {
        kind: 'gstreamer-plugin',
        dependency: `GStreamer plugin(s): ${elements.join(', ')}`,
        elements,
        reason: `Missing GStreamer plugin element(s): ${elements.join(', ')}`,
        hint: gstreamerPluginHints(elements),
      };
    }
  }

  const noElementMatch = text.match(/no element ["'](pipewiresrc|capsfilter|fakesink|videoconvert|videoscale|pngenc)["']/i);
  if (noElementMatch) {
    const element = noElementMatch[1].toLowerCase();
    return {
      kind: 'gstreamer-plugin',
      dependency: `GStreamer plugin (${element})`,
      elements: [element],
      reason: `Missing GStreamer plugin element: ${element}`,
      hint: gstreamerPluginHints([element]),
    };
  }

  const giMissingRe = /\b(?:ModuleNotFoundError|ImportError):\s*No module named ['"]?gi(?:\.[^'"\s]+)?['"]?/i;
  if (giMissingRe.test(text)) {
    return {
      kind: 'pygobject',
      dependency: 'PyGObject (gi)',
      reason: firstMatchingLine(text, giMissingRe) || 'Python module "gi" (PyGObject) is not installed',
      hint: 'python-gobject (Arch) / python3-gi (Debian/Ubuntu) / python3-gobject (Fedora)',
    };
  }

  const gioMissingRe = /\b(?:ValueError:\s*Namespace\s+(?:Gio|GLib)\s+not available|ImportError:\s*cannot import name ['"]?(?:Gio|GLib)['"]?)/i;
  if (gioMissingRe.test(text)) {
    return {
      kind: 'pygobject',
      dependency: 'PyGObject (Gio/GLib)',
      reason: firstMatchingLine(text, gioMissingRe) || 'GObject Introspection Gio/GLib namespace unavailable',
      hint: 'python-gobject (Arch) / python3-gi (Debian/Ubuntu) / python3-gobject (Fedora)',
    };
  }

  const gstNamespaceRe = /\b(?:ValueError:\s*Namespace\s+Gst(?:Video)?\s+not available|ImportError:\s*cannot import name ['"]?Gst(?:Video)?['"]?|libgst(?:reamer|video)-1\.0\.so[^\r\n]*cannot open shared object file)/i;
  if (gstNamespaceRe.test(text)) {
    return {
      kind: 'gstreamer-gi',
      dependency: 'GStreamer GObject Introspection bindings (Gst/GstVideo)',
      reason: firstMatchingLine(text, gstNamespaceRe) || 'GStreamer GObject Introspection namespace unavailable',
      hint: 'gstreamer and gst-plugins-base (Arch) / gir1.2-gst-plugins-base-1.0 (Debian/Ubuntu) / gstreamer1-plugins-base (Fedora)',
    };
  }

  return null;
}

function decorateSpawnError(error, python) {
  const err = error instanceof Error ? error : new Error(String(error));
  const missingDep = classifyMissingDependencyError({error: err, python});
  if (missingDep) err.missingDependency = missingDep;
  return err;
}

function buildHelperExitError(code, signal, stderrText, python) {
  const missingDep = classifyMissingDependencyError({stderr: stderrText, python});
  const message = missingDep
    ? `Wayland capture helper missing dependency (${missingDep.dependency}): ${missingDep.reason}`
    : 'Wayland capture failed. Check the portal and GStreamer dependencies.';
  const err = new Error(message);
  if (missingDep) err.missingDependency = missingDep;
  err.exitCode = code;
  err.signal = signal;
  if (stderrText) err.stderr = stderrText;
  return err;
}

// One process owns one portal session and its restricted PipeWire fd.
function openPortal(onEnd, options = {}) {
  const python = options.python || resolvePythonExecutable();
  const scriptPath = options.scriptPath || path.join(__dirname, 'linux-capture.py');
  const spawnFn = options.spawn || spawn;
  const forwardStderr = options.forwardStderr !== false;
  const child = spawnFn(python, ['-I', scriptPath], {
    stdio: ['pipe', 'pipe', 'pipe'],
  });
  const lines = readline.createInterface({input: child.stdout});
  let pending;
  let closed = false;
  let stderrText = '';
  let stderrBytes = 0;

  if (child.stderr) {
    child.stderr.on('data', chunk => {
      if (forwardStderr) {
        try { process.stderr.write(chunk); } catch {}
      }
      if (stderrBytes < MAX_STDERR_BYTES) {
        const buf = Buffer.isBuffer(chunk) ? chunk : Buffer.from(String(chunk));
        const remaining = MAX_STDERR_BYTES - stderrBytes;
        const slice = buf.length > remaining ? buf.subarray(0, remaining) : buf;
        stderrText += slice.toString('utf8');
        stderrBytes += slice.length;
      }
    });
    child.stderr.on('error', () => {});
  }

  function close(error) {
    if (closed) return;
    closed = true;
    if (pending) {
      clearTimeout(pending.timer);
      if (error instanceof Error) pending.reject(error);
      else pending.resolve(null);
      pending = null;
    }
    lines.close();
    try { child.stdin?.end(); } catch {}
    // Allow the helper to send Session.Close. Bound shutdown if the backend stalls.
    if (child.pid && child.exitCode === null && !child.signalCode) {
      const kill = setTimeout(() => {
        try { child.kill(); } catch {}
      }, 1000);
      kill.unref();
      child.once('exit', () => clearTimeout(kill));
    }
    onEnd();
  }
  function receive(timeout) {
    if (closed || pending) throw new Error('Capture unavailable.');
    const {promise, resolve, reject} = Promise.withResolvers();
    pending = {resolve, reject, timer: setTimeout(() => close(), timeout)};
    return promise;
  }
  lines.on('line', line => {
    if (!pending || closed) return;
    try {
      const message = JSON.parse(line);
      if (!message.png?.startsWith('data:image/png;base64,')) return close();
      clearTimeout(pending.timer);
      pending.resolve(message);
      pending = null;
    } catch { close(); }
  });
  child.on('error', err => close(decorateSpawnError(err, python)));
  child.on('close', (code, signal) => {
    close(code || signal ? buildHelperExitError(code, signal, stderrText, python) : null);
  });
  child.stdin?.on('error', err => close(err));
  child.stdout?.on('error', err => close(err));
  return {
    preview: receive(120_000),
    async grab() {
      const response = receive(6000);
      child.stdin.write('frame\n');
      const frame = await response;
      if (!frame) throw new Error('Screen sharing ended.');
      return frame.png;
    },
    close,
  };
}

// Gemini polls the same IPC endpoint it uses to open the picker. Mark each
// panel once, and distinguish accepting a replacement from dismissing it.
function pickerState(mark) {
  const root = document.documentElement;
  const panel = document.querySelector('window-picker');
  const opened = !!(mark && panel && !panel.dataset.geminiPortalRequested);
  if (opened) {
    panel.dataset.geminiPortalRequested = mark;
    panel.addEventListener('click', function onClick(event) {
      if (event.target.closest('.empty-status gem-button, .error-status gem-button')) {
        delete panel.dataset.geminiPortalRequested;
        panel.removeEventListener('click', onClick, true);
        return;
      }
      if (event.target.closest('.continue-button') && panel.querySelector('.window-tile[aria-pressed="true"]')) {
        root.dataset.geminiPortalAccepted = mark;
      }
    }, true);
  }
  return {
    opened, panel: panel?.dataset.geminiPortalRequested,
    accepted: root.dataset.geminiPortalAccepted,
    sharing: !!document.querySelector('shared-window-chips'),
  };
}

function createCapture(sourceName, open = openPortal, options = {}) {
  const sessions = new Map();
  const fallback = options?.fallback || null;
  const onFallback = typeof options?.onFallback === 'function' ? options.onFallback : null;
  let usingFallback = false;
  let nextId = 900000;
  const inspect = async (frame, mark = '') => {
    let timer;
    try {
      return await Promise.race([
        frame.executeJavaScript(`(${pickerState})(${JSON.stringify(mark)})`),
        new Promise((_, reject) => {
          timer = setTimeout(() => reject(new Error('Capture page unresponsive.')), 5000);
        }),
      ]);
    } finally { clearTimeout(timer); }
  };

  function stop(frame, state) {
    if (sessions.get(frame) !== state) return;
    sessions.delete(frame);
    clearInterval(state.timer);
    state.candidate?.stream.close();
    state.active?.stream.close();
  }

  function reconcile(frame, state, ui) {
    if (sessions.get(frame) !== state) return;
    const pending = state.candidate;
    if (pending) {
      if (ui.panel === pending.id) return;
      const accepted = ui.accepted === pending.id && pending.source;
      // Gemini can unmount the picker seconds before mounting the first chip.
      if (accepted && !ui.panel && !ui.sharing) {
        pending.chipDeadline ??= Date.now() + 5000;
        if (Date.now() < pending.chipDeadline) return;
      }
      state.candidate = null;
      if (accepted && ui.sharing) {
        const previous = state.active;
        state.active = pending;
        previous?.stream.close();
      } else {
        pending.stream.close();
      }
    }
    if (!ui.sharing || !state.active) stop(frame, state);
  }

  function watch(frame) {
    const state = {active: null, candidate: null};
    sessions.set(frame, state);
    // Poll independently of Gemini: it stops polling when the chip is removed.
    state.timer = setInterval(async () => {
      if (state.checking) return;
      state.checking = true;
      try {
        if (frame.detached || frame.isDestroyed?.()) return stop(frame, state);
        const candidate = state.candidate;
        const ui = await inspect(frame);
        if (state.candidate === candidate) reconcile(frame, state, ui);
      } catch {
        stop(frame, state);
      } finally { state.checking = false; }
    }, 500);
    state.timer.unref();
    return state;
  }

  async function listWindowSources(frame) {
    if (usingFallback && fallback) return fallback.listWindowSources(frame);
    if (!frame) return [];
    const id = `window:${++nextId}:0`;
    const ui = await inspect(frame, id);
    let state = sessions.get(frame);
    if (state) reconcile(frame, state, ui);
    state = sessions.get(frame);
    if (!ui.opened) {
      const entry = state?.candidate || state?.active;
      return entry?.source ? [entry.source] : [];
    }
    state ||= watch(frame);
    const entry = {id};
    state.candidate = entry;
    entry.stream = open(() => {
      if (state.candidate === entry) state.candidate = null;
      if (state.active === entry) state.active = null;
      if (!state.candidate && !state.active) stop(frame, state);
    });
    try {
      const preview = await entry.stream.preview;
      if (!preview) {
        entry.stream.close();
        // Cancelling a replacement leaves the original source selected.
        return sessions.get(frame) === state && !state.candidate && state.active ? [state.active.source] : [];
      }
      if (state.candidate !== entry) return [];
      entry.source = {id, name: sourceName(preview.kind), thumbnailDataUrl: preview.png};
      return [entry.source];
    } catch (error) {
      entry.stream.close();
      const missingDep = classifyMissingDependencyError(error);
      if (missingDep && fallback) {
        const firstFallback = !usingFallback;
        usingFallback = true;
        stopAll();
        if (firstFallback) onFallback?.(missingDep, error);
        return fallback.listWindowSources(frame);
      }
      throw error;
    }
  }

  async function captureWindowSource(frame, id) {
    if (usingFallback && fallback) return fallback.captureWindowSource(frame, id);
    const state = sessions.get(frame);
    if (!state) throw new Error('Invalid window source.');
    reconcile(frame, state, await inspect(frame));
    const entry = state.candidate?.id === id ? state.candidate : state.active;
    if (!entry?.source || entry.id !== id || sessions.get(frame) !== state) throw new Error('Invalid window source.');
    const png = await entry.stream.grab();
    if (sessions.get(frame) !== state || (entry !== state.active && entry !== state.candidate)) {
      throw new Error('Screen sharing ended.');
    }
    return png;
  }

  function stopAll() {
    for (const [frame, state] of sessions) stop(frame, state);
  }
  return {listWindowSources, captureWindowSource, stopAll};
}

module.exports = {
  createCapture,
  resolvePythonExecutable,
  classifyMissingDependencyError,
  openPortal,
};
