// SPDX-License-Identifier: MIT
'use strict';

const defaultFs = require('node:fs');
const os = require('node:os');
const path = require('node:path');

const MAX_SCRIPT_BYTES = 2 * 1024 * 1024;
const METADATA_SCAN_LINES = 30;
const VALID_TARGETS = new Set(['all', 'main', 'minichat']);

const MESSAGES = {
  en: {
    tab_label: 'Scripts',
    tab_title: 'Scripts',
    tab_desc: 'Manage local custom userscripts injected into Gemini pages.',
    section_title: 'Custom scripts',
    master_label: 'Enable custom userscripts',
    master_desc: 'Inject local .js files into Gemini pages. Only enable scripts you trust.',
    master_env_forced: 'Forced on by GEMINI_ENABLE_USERSCRIPTS environment variable.',
    auto_reload_label: 'Auto-reload on file changes',
    auto_reload_desc: 'Watch the scripts folder and reload matching pages automatically when .js files change.',
    list_title: 'Userscripts folder',
    btn_open_folder: 'Open folder',
    btn_reload: 'Reload',
    btn_view: 'View',
    btn_hide: 'Hide',
    btn_open_file: 'Open',
    btn_delete: 'Delete',
    btn_confirm_delete: 'Confirm delete?',
    btn_done: 'Done',
    empty_list: 'No .js scripts found. Drop .js files into the folder and click Reload.',
    target_main: 'main',
    target_minichat: 'minichat',
    status_active: 'Active',
    status_error: 'Error',
    status_idle: 'Idle',
    status_disabled: 'Disabled',
    error_prefix: 'Error: ',
    reload_done: 'Reloaded ($1 view(s)).',
    open_folder_failed: 'Failed to open folder: $1',
    open_file_failed: 'Failed to open file: $1',
    read_failed: 'Failed to read script: $1',
    delete_failed: 'Failed to delete script: $1',
  },
  zh_CN: {
    tab_label: '脚本',
    tab_title: '脚本',
    tab_desc: '管理注入到 Gemini 页面的本地自定义用户脚本。',
    section_title: '自定义脚本',
    master_label: '启用自定义用户脚本',
    master_desc: '将本地 .js 脚本注入 Gemini 页面。请仅启用您信任的脚本。',
    master_env_forced: '已通过环境变量 GEMINI_ENABLE_USERSCRIPTS 强制启用。',
    auto_reload_label: '监听文件改动自动热重载',
    auto_reload_desc: '当脚本目录中的 .js 文件发生变化时，自动重新加载匹配页面中的脚本。',
    list_title: '脚本目录',
    btn_open_folder: '打开目录',
    btn_reload: '重载脚本',
    btn_view: '查看',
    btn_hide: '收起',
    btn_open_file: '打开',
    btn_delete: '删除',
    btn_confirm_delete: '确认删除？',
    btn_done: '完成',
    empty_list: '未找到 .js 脚本。将 .js 文件放入该目录后点击“重载脚本”。',
    target_main: '主窗口',
    target_minichat: '迷你聊天',
    status_active: '已生效',
    status_error: '报错',
    status_idle: '待命中',
    status_disabled: '已禁用',
    error_prefix: '错误：',
    reload_done: '已重载（$1 个视图）。',
    open_folder_failed: '打开目录失败：$1',
    open_file_failed: '打开文件失败：$1',
    read_failed: '读取脚本失败：$1',
    delete_failed: '删除脚本失败：$1',
  },
  zh_TW: {
    tab_label: '腳本',
    tab_title: '腳本',
    tab_desc: '管理注入至 Gemini 頁面的本機自訂使用者腳本。',
    section_title: '自訂腳本',
    master_label: '啟用自訂使用者腳本',
    master_desc: '將本機 .js 腳本注入 Gemini 頁面。請僅啟用您信任的腳本。',
    master_env_forced: '已透過環境變數 GEMINI_ENABLE_USERSCRIPTS 強制啟用。',
    auto_reload_label: '監聽檔案變更自動熱重載',
    auto_reload_desc: '當腳本目錄中的 .js 檔案發生變化時，自動重新載入對應頁面中的腳本。',
    list_title: '腳本目錄',
    btn_open_folder: '開啟目錄',
    btn_reload: '重新載入',
    btn_view: '檢視',
    btn_hide: '收起',
    btn_open_file: '開啟',
    btn_delete: '刪除',
    btn_confirm_delete: '確定刪除？',
    btn_done: '完成',
    empty_list: '找不到 .js 腳本。將 .js 檔案放入該目錄後點擊「重新載入」。',
    target_main: '主視窗',
    target_minichat: '迷你聊天',
    status_active: '已生效',
    status_error: '錯誤',
    status_idle: '待命中',
    status_disabled: '已停用',
    error_prefix: '錯誤：',
    reload_done: '已重新載入（$1 個檢視）。',
    open_folder_failed: '開啟目錄失敗：$1',
    open_file_failed: '開啟檔案失敗：$1',
    read_failed: '讀取腳本失敗：$1',
    delete_failed: '刪除腳本失敗：$1',
  },
};

const BOOTSTRAP_CODE = `(() => {
  const existing = window.__geminiUserscripts;
  if (existing && existing.version === 1) return true;
  const loaded = Object.create(null);
  function cleanupScript(id) {
    const entry = loaded[id];
    if (!entry) return false;
    delete loaded[id];
    const cleanups = Array.isArray(entry.cleanups) ? entry.cleanups.splice(0) : [];
    for (let i = cleanups.length - 1; i >= 0; i--) {
      const fn = cleanups[i];
      if (typeof fn === 'function') {
        try {
          fn();
        } catch (err) {
          console.error('[gemini-userscript:' + id + '] cleanup error:', err);
        }
      }
    }
    return true;
  }
  function cleanupAll() {
    for (const id of Object.keys(loaded)) {
      cleanupScript(id);
    }
  }
  function status() {
    const out = Object.create(null);
    for (const id of Object.keys(loaded)) {
      const entry = loaded[id];
      out[id] = {
        filename: entry.filename,
        name: entry.name,
        surface: entry.surface,
        status: entry.status,
        error: entry.error || null,
        cleanupCount: Array.isArray(entry.cleanups) ? entry.cleanups.length : 0,
      };
    }
    return out;
  }
  Object.defineProperty(window, '__geminiUserscripts', {
    value: Object.freeze({
      version: 1,
      loaded,
      cleanupScript,
      cleanupAll,
      status,
    }),
    configurable: false,
    writable: false,
    enumerable: false,
  });
  return true;
})();`;

function normalizeLocale(raw) {
  const norm = String(raw || '').split('.')[0].trim().replace(/-/g, '_').toLowerCase();
  if (!norm) return null;
  if (norm === 'zh' || norm === 'zh_cn' || norm === 'zh_sg' || norm.startsWith('zh_hans')) return 'zh_CN';
  if (norm === 'zh_tw' || norm === 'zh_hk' || norm === 'zh_mo' || norm.startsWith('zh_hant')) return 'zh_TW';
  if (norm === 'en' || norm.startsWith('en_')) return 'en';
  return null;
}

function isTruthyEnvValue(raw) {
  const v = String(raw || '').trim().toLowerCase();
  return v === '1' || v === 'true' || v === 'yes' || v === 'on';
}

function isAllowedTargetUrl(rawUrl) {
  if (typeof rawUrl !== 'string' || !rawUrl) return false;
  try {
    const parsed = new URL(rawUrl);
    return parsed.protocol === 'https:' && parsed.hostname === 'gemini.google.com';
  } catch {
    return false;
  }
}

function detectSurface(rawUrl) {
  if (typeof rawUrl !== 'string' || !rawUrl) return 'main';
  try {
    const parsed = new URL(rawUrl);
    return /^(\/u\/\d+)?\/mini(\/|$)/.test(parsed.pathname) ? 'minichat' : 'main';
  } catch {
    return 'main';
  }
}

function parseScriptMetadata(source, filename) {
  const meta = {
    name: filename,
    description: '',
    target: 'all',
  };
  if (typeof source !== 'string' || !source) return meta;
  const lines = source.split(/\r?\n/, METADATA_SCAN_LINES);
  for (const line of lines) {
    const match = /^\s*\/\/\s*@(name|description|target)\s+(.+?)\s*$/.exec(line);
    if (!match) continue;
    const key = match[1];
    const value = match[2].trim();
    if (!value) continue;
    if (key === 'name') {
      meta.name = value;
    } else if (key === 'description') {
      meta.description = value;
    } else if (key === 'target') {
      const normalized = value.toLowerCase();
      meta.target = VALID_TARGETS.has(normalized) ? normalized : 'all';
    }
  }
  return meta;
}

function buildScriptCode(script, surface) {
  const idLit = JSON.stringify(script.filename);
  const nameLit = JSON.stringify(script.name || script.filename);
  const surfaceLit = JSON.stringify(surface || 'main');
  const sourceUrl = encodeURIComponent(script.filename);

  return `(async () => {
  const __reg = window.__geminiUserscripts;
  const __id = ${idLit};
  const __name = ${nameLit};
  const __surface = ${surfaceLit};
  if (__reg && typeof __reg.cleanupScript === 'function') {
    __reg.cleanupScript(__id);
  }
  const __cleanups = [];
  const __entry = {
    filename: __id,
    name: __name,
    surface: __surface,
    status: 'running',
    error: null,
    cleanups: __cleanups,
  };
  if (__reg && __reg.loaded) {
    __reg.loaded[__id] = __entry;
  }
  const __ctx = Object.freeze({
    filename: __id,
    name: __name,
    surface: __surface,
    onCleanup(fn) {
      if (typeof fn === 'function') {
        __cleanups.push(fn);
      }
    },
    log(...args) {
      console.log('[gemini-userscript:' + __id + ']', ...args);
    },
    warn(...args) {
      console.warn('[gemini-userscript:' + __id + ']', ...args);
    },
    error(...args) {
      console.error('[gemini-userscript:' + __id + ']', ...args);
    },
  });
  try {
    const __ret = await (async function(geminiUserscript) {
${script.source}
    }).call(window, __ctx);
    if (typeof __ret === 'function') {
      __cleanups.push(__ret);
    }
    __entry.status = 'active';
    __entry.error = null;
    return {ok: true, error: null};
  } catch (err) {
    const __msg = err && err.message ? String(err.message) : String(err);
    __entry.status = 'error';
    __entry.error = __msg;
    while (__cleanups.length > 0) {
      const fn = __cleanups.pop();
      if (typeof fn === 'function') {
        try { fn(); } catch {}
      }
    }
    console.error('[gemini-userscript:' + __id + '] execution error:', err);
    return {ok: false, error: __msg};
  }
})();
//# sourceURL=gemini-userscript://${sourceUrl}`;
}

function createUserscriptsManager(deps = {}) {
  const fs = deps.fs || defaultFs;
  const env = deps.env || process.env;
  const homedir = deps.homedir || os.homedir;
  const logger = deps.console || console;

  let cachedElectron = deps.electron || null;
  function getElectron() {
    if (!cachedElectron) {
      cachedElectron = require('electron');
    }
    return cachedElectron;
  }

  function configDir() {
    if (deps.configDir) return deps.configDir;
    const xdg = String(env.XDG_CONFIG_HOME || '').trim();
    const base = xdg || path.join(homedir(), '.config');
    return path.join(base, 'gemini-desktop');
  }

  function userscriptsDir() {
    return path.join(configDir(), 'userscripts');
  }

  function userscriptsConfigFile() {
    return path.join(configDir(), 'userscripts.json');
  }

  function normalizeConfig(parsed) {
    const cfg = {
      enabled: false,
      autoReload: true,
      disabledScripts: [],
    };
    if (parsed && typeof parsed === 'object' && !Array.isArray(parsed)) {
      if (typeof parsed.enabled === 'boolean') {
        cfg.enabled = parsed.enabled;
      }
      if (typeof parsed.autoReload === 'boolean') {
        cfg.autoReload = parsed.autoReload;
      }
      if (Array.isArray(parsed.disabledScripts)) {
        const seen = new Set();
        for (const item of parsed.disabledScripts) {
          if (typeof item === 'string' && item && path.basename(item) === item && !seen.has(item)) {
            seen.add(item);
            cfg.disabledScripts.push(item);
          }
        }
      }
    }
    return cfg;
  }

  function loadRawConfig() {
    try {
      const raw = fs.readFileSync(userscriptsConfigFile(), 'utf8');
      return normalizeConfig(JSON.parse(raw));
    } catch {
      return {enabled: false, autoReload: true, disabledScripts: []};
    }
  }

  function getConfig() {
    const raw = loadRawConfig();
    const envForced = isTruthyEnvValue(env.GEMINI_ENABLE_USERSCRIPTS);
    return {
      enabled: envForced ? true : raw.enabled,
      savedEnabled: raw.enabled,
      autoReload: raw.autoReload,
      envForced,
      disabledScripts: raw.disabledScripts,
    };
  }

  function saveConfig(nextCfg) {
    const normalized = normalizeConfig(nextCfg);
    const filename = userscriptsConfigFile();
    fs.mkdirSync(path.dirname(filename), {recursive: true, mode: 0o700});
    const tmp = `${filename}.${process.pid}.${Date.now()}.tmp`;
    fs.writeFileSync(tmp, `${JSON.stringify(normalized, null, 2)}\n`, {mode: 0o600});
    fs.renameSync(tmp, filename);
    return normalized;
  }

  const trackedContents = new Set();
  const injectSeq = new WeakMap();
  const lastErrors = new Map();
  let initialized = false;
  let ipcRegistered = false;
  let dirWatcher = null;
  let watchTimer = null;
  const WATCH_DEBOUNCE_MS = 300;

  function resolveLocale() {
    let raw = '';
    try {
      const electron = getElectron();
      raw = electron.app?.getLocale?.() || '';
    } catch {}
    if (!raw) {
      raw = env.LC_ALL || env.LC_MESSAGES || env.LANG || '';
    }
    return normalizeLocale(raw) || 'en';
  }

  function getMessages() {
    return {...(MESSAGES[resolveLocale()] || MESSAGES.en)};
  }

  function readScriptsInternal(cfg = getConfig(), includeSource = false) {
    const dir = userscriptsDir();
    let entries;
    try {
      entries = fs.readdirSync(dir, {withFileTypes: true});
    } catch {
      return [];
    }
    const disabledSet = new Set(cfg.disabledScripts || []);
    const scripts = [];
    for (const entry of entries) {
      const filename = entry && entry.name;
      if (typeof filename !== 'string' || !filename) continue;
      if (filename.startsWith('.')) continue;
      if (!filename.endsWith('.js')) continue;
      if (path.basename(filename) !== filename) continue;

      const fullPath = path.join(dir, filename);
      let stat;
      try {
        if (entry.isDirectory?.()) continue;
        stat = fs.statSync(fullPath);
        if (!stat.isFile()) continue;
      } catch {
        continue;
      }
      if (stat.size > MAX_SCRIPT_BYTES) continue;

      let source;
      try {
        source = fs.readFileSync(fullPath, 'utf8');
      } catch (err) {
        lastErrors.set(filename, err && err.message ? err.message : String(err));
        continue;
      }
      const meta = parseScriptMetadata(source, filename);
      const item = {
        filename,
        name: meta.name,
        description: meta.description,
        target: meta.target,
        enabled: !disabledSet.has(filename),
        size: stat.size,
        mtimeMs: stat.mtimeMs,
        lastError: lastErrors.get(filename) || null,
      };
      if (includeSource) {
        item.source = source;
      }
      scripts.push(item);
    }
    scripts.sort((a, b) => a.filename.localeCompare(b.filename, 'en'));
    return scripts;
  }

  function listScripts(cfg = getConfig()) {
    return readScriptsInternal(cfg, false);
  }

  function getState() {
    const cfg = getConfig();
    const scripts = listScripts(cfg);
    return {
      ok: true,
      enabled: cfg.enabled,
      savedEnabled: cfg.savedEnabled,
      autoReload: cfg.autoReload,
      envForced: cfg.envForced,
      disabledScripts: cfg.disabledScripts,
      dir: userscriptsDir(),
      messages: getMessages(),
      scripts,
    };
  }

  async function getLiveState() {
    const state = getState();
    const byScript = new Map();
    const targets = [...trackedContents].filter(isLiveAllowedWebContents);

    await Promise.all(targets.map(async wc => {
      if (typeof wc.executeJavaScript !== 'function') return;
      const surface = detectSurface(wc.getURL());
      try {
        const statusMap = await wc.executeJavaScript(
          '(() => { try { return window.__geminiUserscripts?.status?.() || null; } catch { return null; } })()'
        );
        if (!statusMap || typeof statusMap !== 'object') return;
        for (const [id, entry] of Object.entries(statusMap)) {
          if (!entry || typeof entry !== 'object') continue;
          let list = byScript.get(id);
          if (!list) {
            list = [];
            byScript.set(id, list);
          }
          list.push({
            surface: entry.surface || surface,
            status: entry.status || 'idle',
            error: entry.error || null,
            cleanupCount: Number(entry.cleanupCount) || 0,
          });
        }
      } catch {}
    }));

    state.scripts = state.scripts.map(script => {
      const runtimeViews = byScript.get(script.filename) || [];
      let runtimeStatus = 'idle';
      let lastError = script.lastError || null;
      const errView = runtimeViews.find(v => v.status === 'error');
      if (!lastError && errView && errView.error) {
        lastError = errView.error;
      }
      if (!state.enabled || !script.enabled) {
        runtimeStatus = 'disabled';
      } else if (lastError || errView) {
        runtimeStatus = 'error';
      } else if (runtimeViews.some(v => v.status === 'active')) {
        runtimeStatus = 'active';
      }
      return {
        ...script,
        lastError,
        runtimeStatus,
        runtimeViews,
      };
    });

    return state;
  }

  function resolveScriptPath(filename) {
    if (typeof filename !== 'string' || !filename) return null;
    if (filename.startsWith('.')) return null;
    if (!filename.endsWith('.js')) return null;
    if (path.basename(filename) !== filename) return null;
    const baseDir = path.resolve(userscriptsDir());
    const fullPath = path.resolve(baseDir, filename);
    if (path.dirname(fullPath) !== baseDir) return null;
    return fullPath;
  }

  function isLiveAllowedWebContents(wc) {
    if (!wc) return false;
    try {
      if (typeof wc.isDestroyed === 'function' && wc.isDestroyed()) return false;
      const url = typeof wc.getURL === 'function' ? wc.getURL() : '';
      return isAllowedTargetUrl(url);
    } catch {
      return false;
    }
  }

  async function injectIntoWebContents(wc, options = {}) {
    const forceReload = options.forceReload === true;
    const cleanupWhenDisabled = options.cleanupWhenDisabled === true;
    if (!isLiveAllowedWebContents(wc)) {
      return {ok: true, skipped: true, injected: 0};
    }

    const seq = (injectSeq.get(wc) || 0) + 1;
    injectSeq.set(wc, seq);
    const isStale = () => injectSeq.get(wc) !== seq || !isLiveAllowedWebContents(wc);

    const cfg = getConfig();
    if (!cfg.enabled) {
      lastErrors.clear();
      if (cleanupWhenDisabled && typeof wc.executeJavaScript === 'function') {
        try {
          await wc.executeJavaScript('(() => { try { window.__geminiUserscripts?.cleanupAll?.(); } catch {} return true; })()');
        } catch {}
      }
      return {ok: true, skipped: false, injected: 0};
    }

    const url = wc.getURL();
    const surface = detectSurface(url);
    const allScripts = readScriptsInternal(cfg, true);
    const activeScripts = allScripts.filter(s => s.enabled && (s.target === 'all' || s.target === surface));

    for (const s of allScripts) {
      if (!s.enabled) {
        lastErrors.delete(s.filename);
      }
    }

    if (typeof wc.executeJavaScript !== 'function') {
      return {ok: false, skipped: true, injected: 0};
    }

    try {
      await wc.executeJavaScript(BOOTSTRAP_CODE);
    } catch (err) {
      logger.warn('[userscripts] Failed to bootstrap page runtime:', err?.message || err);
      return {ok: false, skipped: false, injected: 0};
    }
    if (isStale()) return {ok: true, skipped: true, injected: 0};

    const activeIdsJson = JSON.stringify(activeScripts.map(s => s.filename));
    const cleanupCode = forceReload
      ? '(() => { try { window.__geminiUserscripts?.cleanupAll?.(); } catch {} return true; })()'
      : `(() => {
  try {
    const reg = window.__geminiUserscripts;
    if (!reg || !reg.loaded) return true;
    const keep = new Set(${activeIdsJson});
    for (const id of Object.keys(reg.loaded)) {
      if (!keep.has(id)) reg.cleanupScript(id);
    }
  } catch {}
  return true;
})()`;

    try {
      await wc.executeJavaScript(cleanupCode);
    } catch {}
    if (isStale()) return {ok: true, skipped: true, injected: 0};

    let injected = 0;
    for (const script of activeScripts) {
      if (isStale()) break;
      const code = buildScriptCode(script, surface);
      try {
        const res = await wc.executeJavaScript(code);
        if (res && res.ok === false) {
          lastErrors.set(script.filename, String(res.error || 'Unknown script error'));
        } else {
          lastErrors.delete(script.filename);
        }
        injected++;
      } catch (err) {
        const msg = err && err.message ? String(err.message) : String(err);
        lastErrors.set(script.filename, msg);
        logger.warn(`[userscripts] Failed to execute ${script.filename}:`, msg);
      }
    }
    return {ok: true, skipped: false, injected};
  }

  async function reloadAll(options = {}) {
    const opts = {
      forceReload: options.forceReload !== false,
      cleanupWhenDisabled: options.cleanupWhenDisabled !== false,
    };
    const targets = [...trackedContents].filter(isLiveAllowedWebContents);
    let injectedViews = 0;
    await Promise.all(targets.map(async wc => {
      const res = await injectIntoWebContents(wc, opts);
      if (res && !res.skipped && res.ok !== false) {
        injectedViews++;
      }
    }));
    return {ok: true, injectedViews};
  }

  function attachWebContents(wc) {
    if (!wc || trackedContents.has(wc)) return;
    trackedContents.add(wc);
    if (typeof wc.once === 'function') {
      wc.once('destroyed', () => {
        trackedContents.delete(wc);
      });
    }
    if (typeof wc.on === 'function') {
      wc.on('dom-ready', () => {
        injectIntoWebContents(wc, {forceReload: false, cleanupWhenDisabled: false}).catch(err => {
          logger.warn('[userscripts] dom-ready injection error:', err?.message || err);
        });
      });
    }
  }

  function stopWatcher() {
    if (watchTimer) {
      clearTimeout(watchTimer);
      watchTimer = null;
    }
    if (dirWatcher) {
      try {
        dirWatcher.close();
      } catch {}
      dirWatcher = null;
    }
  }

  function scheduleWatchReload() {
    if (watchTimer) clearTimeout(watchTimer);
    watchTimer = setTimeout(() => {
      watchTimer = null;
      const cfg = getConfig();
      if (!cfg.enabled || !cfg.autoReload) return;
      reloadAll({forceReload: true, cleanupWhenDisabled: true}).catch(err => {
        logger.warn('[userscripts] Auto-reload error:', err?.message || err);
      });
    }, WATCH_DEBOUNCE_MS);
    watchTimer.unref?.();
  }

  function syncWatcher() {
    const cfg = getConfig();
    if (!initialized || !cfg.enabled || !cfg.autoReload) {
      stopWatcher();
      return false;
    }
    if (dirWatcher) return true;
    const dir = userscriptsDir();
    try {
      fs.mkdirSync(dir, {recursive: true, mode: 0o700});
      dirWatcher = fs.watch(dir, {persistent: false}, (_eventType, rawFilename) => {
        if (typeof rawFilename === 'string' && rawFilename) {
          if (rawFilename.startsWith('.') || !rawFilename.endsWith('.js')) return;
        }
        scheduleWatchReload();
      });
      dirWatcher.on?.('error', err => {
        logger.warn('[userscripts] Directory watcher error:', err?.message || err);
        stopWatcher();
      });
      return true;
    } catch (err) {
      logger.warn('[userscripts] Failed to watch userscripts directory:', err?.message || err);
      stopWatcher();
      return false;
    }
  }

  function init(electronMod) {
    if (electronMod) cachedElectron = electronMod;
    if (initialized) return;
    const electron = getElectron();
    const app = electron?.app;
    if (!app || typeof app.on !== 'function') return;
    initialized = true;
    app.on('web-contents-created', (_ev, wc) => {
      attachWebContents(wc);
    });
    app.once?.('before-quit', stopWatcher);
    syncWatcher();
  }

  function applyConfigPatch(patch) {
    const next = loadRawConfig();
    if (patch && typeof patch === 'object') {
      if (typeof patch.enabled === 'boolean') {
        next.enabled = patch.enabled;
      }
      if (typeof patch.autoReload === 'boolean') {
        next.autoReload = patch.autoReload;
      }
      if (patch.toggleScript && typeof patch.toggleScript === 'object') {
        const fname = patch.toggleScript.filename;
        const enableScript = patch.toggleScript.enabled === true;
        if (typeof fname === 'string' && fname && path.basename(fname) === fname) {
          const disabledSet = new Set(next.disabledScripts);
          if (enableScript) {
            disabledSet.delete(fname);
          } else {
            disabledSet.add(fname);
          }
          next.disabledScripts = [...disabledSet];
        }
      }
    }
    saveConfig(next);
    return getConfig();
  }

  function registerSettingsIpc(ipcHelper, isAuthorized) {
    if (ipcRegistered) return;
    if (!ipcHelper || typeof ipcHelper.handleIpc !== 'function') return;
    ipcRegistered = true;

    const guard = ev => (typeof isAuthorized === 'function' ? isAuthorized(ev) : true);

    ipcHelper.handleIpc('settings:get-userscripts', async ev => {
      if (!guard(ev)) return {ok: false, error: 'Unauthorized.'};
      return getLiveState();
    });

    ipcHelper.handleIpc('settings:set-userscripts-config', async (ev, patch) => {
      if (!guard(ev)) return {ok: false, error: 'Unauthorized.'};
      try {
        applyConfigPatch(patch);
        syncWatcher();
        await reloadAll({forceReload: true, cleanupWhenDisabled: true});
        return getLiveState();
      } catch (err) {
        return {ok: false, error: err && err.message ? err.message : String(err), ...(await getLiveState())};
      }
    });

    ipcHelper.handleIpc('settings:reload-userscripts', async ev => {
      if (!guard(ev)) return {ok: false, error: 'Unauthorized.'};
      syncWatcher();
      const res = await reloadAll({forceReload: true, cleanupWhenDisabled: true});
      return {...(await getLiveState()), injectedViews: res.injectedViews};
    });

    ipcHelper.handleIpc('settings:open-userscripts-folder', async ev => {
      if (!guard(ev)) return {ok: false, error: 'Unauthorized.'};
      const dir = userscriptsDir();
      try {
        fs.mkdirSync(dir, {recursive: true, mode: 0o700});
        const electron = getElectron();
        const errText = await electron.shell.openPath(dir);
        if (errText) {
          return {ok: false, dir, error: errText};
        }
        return {ok: true, dir};
      } catch (err) {
        return {ok: false, dir, error: err && err.message ? err.message : String(err)};
      }
    });

    ipcHelper.handleIpc('settings:read-userscript', async (ev, filename) => {
      if (!guard(ev)) return {ok: false, error: 'Unauthorized.'};
      const fullPath = resolveScriptPath(filename);
      if (!fullPath) return {ok: false, error: 'Invalid script filename.'};
      try {
        const stat = fs.statSync(fullPath);
        if (!stat.isFile()) return {ok: false, error: 'Not a regular file.'};
        if (stat.size > MAX_SCRIPT_BYTES) return {ok: false, error: 'Script file exceeds size limit.'};
        const content = fs.readFileSync(fullPath, 'utf8');
        return {ok: true, filename, content, size: stat.size, mtimeMs: stat.mtimeMs};
      } catch (err) {
        return {ok: false, error: err && err.message ? err.message : String(err)};
      }
    });

    ipcHelper.handleIpc('settings:open-userscript-file', async (ev, filename) => {
      if (!guard(ev)) return {ok: false, error: 'Unauthorized.'};
      const fullPath = resolveScriptPath(filename);
      if (!fullPath) return {ok: false, error: 'Invalid script filename.'};
      try {
        const stat = fs.statSync(fullPath);
        if (!stat.isFile()) return {ok: false, error: 'Not a regular file.'};
        const electron = getElectron();
        const errText = await electron.shell.openPath(fullPath);
        if (errText) {
          return {ok: false, path: fullPath, error: errText};
        }
        return {ok: true, path: fullPath};
      } catch (err) {
        return {ok: false, path: fullPath, error: err && err.message ? err.message : String(err)};
      }
    });

    ipcHelper.handleIpc('settings:delete-userscript', async (ev, filename) => {
      if (!guard(ev)) return {ok: false, error: 'Unauthorized.'};
      const fullPath = resolveScriptPath(filename);
      if (!fullPath) return {ok: false, error: 'Invalid script filename.'};
      try {
        fs.rmSync(fullPath, {force: true});
        lastErrors.delete(filename);
        const cfg = loadRawConfig();
        if (cfg.disabledScripts.includes(filename)) {
          cfg.disabledScripts = cfg.disabledScripts.filter(f => f !== filename);
          saveConfig(cfg);
        }
        await reloadAll({forceReload: true, cleanupWhenDisabled: true});
        return getLiveState();
      } catch (err) {
        return {ok: false, error: err && err.message ? err.message : String(err), ...(await getLiveState())};
      }
    });
  }

  return {
    BOOTSTRAP_CODE,
    MAX_SCRIPT_BYTES,
    configDir,
    userscriptsDir,
    userscriptsConfigFile,
    isAllowedTargetUrl,
    detectSurface,
    parseScriptMetadata,
    buildScriptCode,
    loadRawConfig,
    getConfig,
    saveConfig,
    applyConfigPatch,
    listScripts,
    getState,
    getLiveState,
    init,
    syncWatcher,
    stopWatcher,
    attachWebContents,
    injectIntoWebContents,
    reloadAll,
    registerSettingsIpc,
    _trackedContents: trackedContents,
    _lastErrors: lastErrors,
  };
}

const defaultManager = createUserscriptsManager();

module.exports = {
  ...defaultManager,
  createUserscriptsManager,
  _createManagerForTests: createUserscriptsManager,
};
