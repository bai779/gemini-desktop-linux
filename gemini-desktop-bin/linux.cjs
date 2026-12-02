// SPDX-License-Identifier: MIT
'use strict';

const {app, BaseWindow, Menu, Tray, globalShortcut, nativeImage, screen, shell, dialog} = require('electron');
const crypto = require('node:crypto');
const fs = require('node:fs');
const http = require('node:http');
const os = require('node:os');
const path = require('node:path');
const {spawn} = require('node:child_process');

const desktopId = 'com.google.Gemini.desktop';
const stateDir = () => path.join(process.env.XDG_STATE_HOME || path.join(os.homedir(), '.local', 'state'), 'gemini-desktop');
const configDir = () => path.join(process.env.XDG_CONFIG_HOME || path.join(os.homedir(), '.config'), 'gemini-desktop');
const logDir = () => path.join(stateDir(), 'logs');
const crashDir = () => path.join(stateDir(), 'Crashpad');
const connectorLogPath = () => path.join(stateDir(), 'connector.log');
const authFile = () => path.join(configDir(), 'connector-auth.json');
const sandboxConfigFile = () => path.join(configDir(), 'sandbox.json');
const autostartFile = () => path.join(process.env.XDG_CONFIG_HOME || path.join(os.homedir(), '.config'), 'autostart', desktopId);

function connectorSocketPath() {
  const runtimeDir = process.env.XDG_RUNTIME_DIR;
  if (runtimeDir && runtimeDir.trim()) {
    return path.join(runtimeDir.trim(), 'google-gemini-connector.sock');
  }
  const dir = stateDir();
  try { fs.mkdirSync(dir, {recursive: true, mode: 0o700}); } catch {}
  return path.join(dir, 'google-gemini-connector.sock');
}

function connectorPath() {
  const candidates = [
    path.join(__dirname, '..', 'gemini-connector'),
    path.join(__dirname, 'gemini-connector'),
    ...(process.resourcesPath ? [path.join(process.resourcesPath, 'gemini-connector')] : []),
    path.join(path.dirname(process.execPath), 'gemini-connector'),
    '/usr/lib/gemini-desktop/gemini-connector',
  ];
  for (const candidate of candidates) {
    try {
      if (fs.existsSync(candidate)) return candidate;
    } catch {}
  }
  return null;
}

app.setDesktopName(desktopId);
// Electron 44 uses this portal on Wayland. Preserve features from the system wrapper.
const features = new Set(app.commandLine.getSwitchValue('enable-features').split(',').filter(Boolean));
features.add('GlobalShortcutsPortal');
app.commandLine.appendSwitch('enable-features', [...features].join(','));

let emit;
let setting;
let translate = key => key;
let tray;
let native;
let mainShortcut;
let stcShortcut;
let minichatShortcut;
let shortcutState = {main: null, stc: null, minichat: null};
let quitting = false;

app.on('before-quit', () => {quitting = true;});

function addon() {
  if (!native) native = require('./gemini_native.node');
  return native;
}

function autostartStatus() {
  try {
    const text = fs.readFileSync(autostartFile(), 'utf8');
    return !/^Hidden\s*=\s*true\s*$/mi.test(text);
  } catch {
    return false;
  }
}

function setAutostart(enabled) {
  const filename = autostartFile();
  try {
    if (enabled) {
      fs.mkdirSync(path.dirname(filename), {recursive: true});
      const temporary = `${filename}.${process.pid}.tmp`;
      fs.writeFileSync(temporary, '[Desktop Entry]\nType=Application\nName=Gemini\n' +
        'Exec=/usr/bin/gemini-desktop --hide\nTryExec=/usr/bin/gemini-desktop\n' +
        'Icon=gemini-desktop\nTerminal=false\nX-GNOME-Autostart-enabled=true\n', {mode: 0o600});
      fs.renameSync(temporary, filename);
    } else {
      fs.rmSync(filename, {force: true});
    }
    return enabled === autostartStatus();
  } catch (error) {
    console.error('[linux] Cannot change autostart:', error.message);
    return false;
  }
}

function accelerator(shortcut) {
  if (!shortcut || shortcut === 'None') return null;
  return shortcut.split('+').map(key => ({Win: 'Super', Ctrl: 'Control'})[key] || key).join('+');
}

function mainWindow() {
  return BaseWindow.getAllWindows().find(win => !win.isDestroyed() && win.getTitle() === 'Gemini');
}

function closeToTray(event) {
  if (quitting || !emit || !tray || tray.isDestroyed()) return false;
  event.preventDefault();
  emit({cmd: 'HIDE'});
  return true;
}

function computeLayoutBounds(contentBounds, topBarHeight = 36, extraTopOffset = 0) {
  const width = Math.max(0, Math.round(Number(contentBounds?.width) || 0));
  const height = Math.max(0, Math.round(Number(contentBounds?.height) || 0));
  const tb = Math.max(0, Math.round(Number(topBarHeight) || 0));
  const extra = Math.max(0, Math.round(Number(extraTopOffset) || 0));
  const topBarActualHeight = Math.min(height, tb);
  const contentY = topBarActualHeight + extra;
  return {
    topBar: {x: 0, y: 0, width, height: topBarActualHeight},
    backBar: {x: 0, y: topBarActualHeight, width, height: Math.min(Math.max(0, height - topBarActualHeight), extra)},
    content: {x: 0, y: contentY, width, height: Math.max(0, height - contentY)},
  };
}

function suppressShortcut() {
  if (!setting('disableShortcutInFullScreen', true)) return false;
  try {
    const info = addon().getForegroundAppInfo();
    if (!info.hwnd || info.processId === process.pid) return false;
    const b = info.bounds;
    return screen.getAllDisplays().some(({bounds: d}) =>
      Math.abs(b.x - d.x) <= 2 && Math.abs(b.y - d.y) <= 2 &&
      b.width >= d.width - 2 && b.height >= d.height - 2);
  } catch (error) {
    console.error('[linux] Cannot read foreground window:', error.message);
    return false;
  }
}

function registerMainShortcut() {
  const shortcut = setting('shortcut', 'Alt+G');
  const nextAccel = accelerator(shortcut);
  const prev = shortcutState.main;
  if (prev && prev.accel === nextAccel && prev.registered && (!nextAccel || globalShortcut.isRegistered(nextAccel))) {
    return;
  }
  if (mainShortcut) globalShortcut.unregister(mainShortcut);
  mainShortcut = nextAccel;
  let registered = !mainShortcut;
  try {
    if (mainShortcut) registered = globalShortcut.register(mainShortcut, () => {
      if (suppressShortcut()) return;
      const win = mainWindow();
      emit({cmd: win?.isVisible() && win.isFocused() ? 'HIDE' : 'SHOW'});
    });
  } catch (error) {
    console.error('[linux] Cannot register shortcut:', error.message);
  }
  shortcutState.main = {accel: mainShortcut, registered};
  emit({cmd: 'HOTKEY_STATUS', slot: 'main', shortcut, registered, error: registered ? null : 'REGISTRATION_FAILED'});
}

function registerStcShortcut() {
  if (process.env.GEMINI_ENABLE_SPEAK_TO_WINDOW !== 'true') {
    if (stcShortcut) globalShortcut.unregister(stcShortcut);
    stcShortcut = null;
    shortcutState.stc = null;
    return;
  }
  const shortcut = setting('stcShortcut', 'Alt+Shift+D');
  const nextAccel = accelerator(shortcut);
  const prev = shortcutState.stc;
  if (prev && prev.accel === nextAccel && prev.registered && (!nextAccel || globalShortcut.isRegistered(nextAccel))) {
    return;
  }
  if (stcShortcut) globalShortcut.unregister(stcShortcut);
  stcShortcut = nextAccel;
  let registered = !stcShortcut;
  if (stcShortcut) {
    try {
      registered = globalShortcut.register(stcShortcut, () => {
        if (!suppressShortcut()) emit({cmd: 'STC_TRIGGER'});
      });
      if (!registered) console.error('[linux] Cannot register Speak to Window shortcut');
    } catch (error) {
      console.error('[linux] Cannot register Speak to Window shortcut:', error.message);
    }
  }
  shortcutState.stc = {accel: stcShortcut, registered};
  emit({cmd: 'HOTKEY_STATUS', slot: 'stc', shortcut, registered, error: registered ? null : 'REGISTRATION_FAILED'});
}

function registerMinichatShortcut() {
  const enabled = !!setting('minichatEnabled', false);
  if (!enabled) {
    if (minichatShortcut) globalShortcut.unregister(minichatShortcut);
    minichatShortcut = null;
    shortcutState.minichat = null;
    return;
  }
  const shortcut = setting('minichatShortcut', 'None');
  const nextAccel = accelerator(shortcut);
  const prev = shortcutState.minichat;
  if (prev && prev.enabled === enabled && prev.accel === nextAccel && prev.registered && (!nextAccel || globalShortcut.isRegistered(nextAccel))) {
    return;
  }
  if (minichatShortcut) globalShortcut.unregister(minichatShortcut);
  minichatShortcut = nextAccel;
  let registered = !minichatShortcut;
  if (minichatShortcut) {
    try {
      registered = globalShortcut.register(minichatShortcut, () => {
        if (!suppressShortcut()) emit({cmd: 'MINICHAT_TRIGGER'});
      });
      if (!registered) console.error('[linux] Cannot register Mini chat shortcut');
    } catch (error) {
      console.error('[linux] Cannot register Mini chat shortcut:', error.message);
    }
  }
  shortcutState.minichat = {enabled, accel: minichatShortcut, registered};
  emit({cmd: 'HOTKEY_STATUS', slot: 'minichat', shortcut, registered, error: registered ? null : 'REGISTRATION_FAILED'});
}

function start(callback, getSetting, getTranslation) {
  if (emit) return;
  emit = callback;
  setting = getSetting;
  translate = getTranslation;
  if (!setAutostart(!!setting('openAtLogin', true))) {
    emit({cmd: 'CONFIG_CHANGED', key: 'openAtLogin', value: autostartStatus()});
  }
  const icon = nativeImage.createFromPath(path.join(__dirname, '../assets/icon.png')).resize({width: 24, height: 24});
  tray = new Tray(icon);
  tray.setToolTip('Gemini');
  tray.setContextMenu(Menu.buildFromTemplate([
    {label: translate('tray_show'), click: () => emit({cmd: 'SHOW'})},
    {label: translate('tray_hide'), click: () => emit({cmd: 'HIDE'})},
    {type: 'separator'},
    {label: translate('tray_settings'), click: () => emit({cmd: 'OPEN_SETTINGS'})},
    {label: translate('switch_account'), click: () => emit({cmd: 'SWITCH_ACCOUNT'})},
    {label: translate('sign_out'), click: () => emit({cmd: 'SIGN_OUT'})},
    {type: 'separator'},
    {label: translate('tray_quit'), click: () => emit({cmd: 'QUIT'})}
  ]));
  tray.on('click', () => emit({cmd: 'SHOW'}));
  registerMainShortcut();
  registerStcShortcut();
  registerMinichatShortcut();
}

function send(message) {
  if (!emit || !message) return;
  if (message.cmd === 'ROTATE_LOGS') {
    queueMicrotask(() => emit?.({cmd: 'LOGS_ROTATED'}));
    return;
  }
  if (message.cmd !== 'CONFIG_CHANGED') return;
  const keys = String(message.key || '').split(',').filter(Boolean);
  for (const key of keys) {
    switch (key) {
      case 'shortcut': registerMainShortcut(); break;
      case 'stcShortcut':
      case 'speakToWindowEnabled': registerStcShortcut(); break;
      case 'minichatShortcut':
      case 'minichatEnabled': registerMinichatShortcut(); break;
      case 'openAtLogin': {
        setAutostart(!!message.value);
        // Match the result on disk. Do not report a failed write as success.
        queueMicrotask(() => emit?.({cmd: 'CONFIG_CHANGED', key: 'openAtLogin', value: autostartStatus()}));
        break;
      }
    }
  }
}

function stop() {
  globalShortcut.unregisterAll();
  mainShortcut = null;
  stcShortcut = null;
  minichatShortcut = null;
  shortcutState = {main: null, stc: null, minichat: null};
  tray?.destroy();
  tray = null;
  emit = null;
}

function updates() {
  return Promise.resolve({status: 'unavailable', message: 'Updates are managed by your system package manager.'});
}

async function openSettings(kind) {
  if (kind === 'startupapps') {
    fs.mkdirSync(path.dirname(autostartFile()), {recursive: true});
    const error = await shell.openPath(path.dirname(autostartFile()));
    if (!error) return true;
  }
  if (kind === 'windowsupdate') {
    await dialog.showMessageBox({
      type: 'info',
      title: 'Gemini',
      message: 'Updates and sandboxing are managed by your Linux system.',
      detail: 'Install bubblewrap (bwrap) via your package manager if isolated command sandboxing is unavailable.'
    });
    return true;
  }
  const desktops = (process.env.XDG_CURRENT_DESKTOP || '').toLowerCase();
  const command = desktops.includes('kde') ? 'systemsettings' : desktops.includes('gnome') ? 'gnome-control-center' : null;
  if (command) {
    const child = spawn(command, [], {detached: true, stdio: 'ignore'});
    child.once('error', () => dialog.showMessageBox({type: 'info', message: 'Open your desktop privacy settings.'}));
    child.unref();
  } else {
    await dialog.showMessageBox({type: 'info', message: 'Open your desktop privacy settings.',
      detail: 'Check camera and microphone access. You can also change site permissions in Gemini settings.'});
  }
  return true;
}

// --- Linux OAuth Loopback & Token Management for GeminiConnector ---

const OAUTH_AUTH_ENDPOINT = 'https://accounts.google.com/o/oauth2/auth';
const OAUTH_TOKEN_ENDPOINT = 'https://www.googleapis.com/oauth2/v4/token';
const OAUTH_USERINFO_ENDPOINT = 'https://www.googleapis.com/oauth2/v2/userinfo';
const OAUTH_DEFAULT_CLIENT_ID = '839509190550-l232s7lupkp6f57818eshd7u4sl4920h.apps.googleusercontent.com';
const OAUTH_SECRET_ENC = [
  0x1d, 0x15, 0x19, 0x09, 0x0a, 0x02, 0x77, 0x39, 0x3e, 0x3f, 0x38, 0x6a,
  0x1d, 0x19, 0x31, 0x0e, 0x17, 0x16, 0x03, 0x1c, 0x0e, 0x1f, 0x32, 0x11,
  0x1b, 0x69, 0x6b, 0x2a, 0x32, 0x1c, 0x19, 0x18, 0x08, 0x29, 0x34,
];
const OAUTH_DEFAULT_SCOPES = [
  'openid',
  'https://www.googleapis.com/auth/userinfo.email',
  'https://www.googleapis.com/auth/userinfo.profile',
  'https://www.googleapis.com/auth/assistant',
  'https://www.googleapis.com/auth/client_channel',
  'https://www.googleapis.com/auth/gemini',
  'https://www.googleapis.com/auth/experimentsandconfigs',
  'https://www.googleapis.com/auth/cclog',
  'https://www.googleapis.com/auth/supportcontent',
  'https://www.googleapis.com/auth/flexible-api',
].join(' ');

let authHooks = null;
let cachedAuth = null;
let refreshPromise = null;
let oauthPromise = null;
let lastRefreshAt = 0;

function oauthClientId() {
  return process.env.GEMINI_OAUTH_CLIENT_ID || OAUTH_DEFAULT_CLIENT_ID;
}

function oauthClientSecret() {
  return process.env.GEMINI_OAUTH_CLIENT_SECRET || Buffer.from(OAUTH_SECRET_ENC.map(b => b ^ 0x5a)).toString('utf8');
}

function computeAccountKey(subject) {
  return crypto.createHash('sha256').update(`gemini-linux-connector-acct-v1:${subject || 'default'}`, 'utf8').digest('hex');
}

function loadSavedAuth() {
  try {
    const raw = fs.readFileSync(authFile(), 'utf8');
    const parsed = JSON.parse(raw);
    if (parsed && typeof parsed === 'object' && !Array.isArray(parsed)) return parsed;
  } catch {}
  return null;
}

function saveAuth(data) {
  const filename = authFile();
  try {
    fs.mkdirSync(path.dirname(filename), {recursive: true, mode: 0o700});
    const tmp = `${filename}.${process.pid}.${Date.now()}.tmp`;
    fs.writeFileSync(tmp, JSON.stringify(data, null, 2), {mode: 0o600});
    fs.renameSync(tmp, filename);
  } catch (error) {
    console.error('[linux] Cannot save connector auth:', error.message);
  }
}

function pushTokenToConnector(auth) {
  if (!authHooks?.setToken) return;
  if (auth && auth.accessToken && auth.accountKey) {
    authHooks.setToken(auth.accessToken, Number(auth.expiresAtMs) || 0, auth.accountKey);
  } else {
    authHooks.setToken('', 0, '');
  }
  try {
    const res = authHooks.onAuthChanged?.();
    if (res && typeof res.catch === 'function') res.catch(() => {});
  } catch {}
}

function decodeJwtPayload(jwt) {
  if (typeof jwt !== 'string') return null;
  const parts = jwt.split('.');
  if (parts.length < 2) return null;
  try {
    return JSON.parse(Buffer.from(parts[1], 'base64url').toString('utf8'));
  } catch {
    return null;
  }
}

async function fetchAccountIdentity(accessToken, idToken) {
  const claims = decodeJwtPayload(idToken);
  if (claims && (claims.sub || claims.email)) {
    return {subject: String(claims.sub || claims.email), email: String(claims.email || '')};
  }
  try {
    const resp = await fetch(OAUTH_USERINFO_ENDPOINT, {
      headers: {Authorization: `Bearer ${accessToken}`},
    });
    if (resp.ok) {
      const info = await resp.json();
      if (info && (info.id || info.email)) {
        return {subject: String(info.id || info.email), email: String(info.email || '')};
      }
    }
  } catch {}
  return {subject: 'default', email: ''};
}

async function refreshConnectorToken(force = false) {
  if (process.env.GEMINI_ACCESS_TOKEN) {
    const envAuth = {
      accessToken: process.env.GEMINI_ACCESS_TOKEN,
      expiresAtMs: Date.now() + 3600_000,
      accountKey: computeAccountKey('env-token'),
    };
    cachedAuth = envAuth;
    pushTokenToConnector(envAuth);
    return true;
  }
  if (!cachedAuth) cachedAuth = loadSavedAuth();
  if (!cachedAuth?.refreshToken) return false;
  if (!force && cachedAuth.accessToken && cachedAuth.expiresAtMs > Date.now() + 60_000 && Date.now() - lastRefreshAt < 10_000) {
    pushTokenToConnector(cachedAuth);
    return true;
  }
  if (refreshPromise) return refreshPromise;
  refreshPromise = (async () => {
    try {
      const body = new URLSearchParams({
        grant_type: 'refresh_token',
        client_id: cachedAuth.clientId || oauthClientId(),
        client_secret: cachedAuth.clientSecret || oauthClientSecret(),
        refresh_token: cachedAuth.refreshToken,
      });
      const resp = await fetch(OAUTH_TOKEN_ENDPOINT, {
        method: 'POST',
        headers: {'Content-Type': 'application/x-www-form-urlencoded'},
        body: body.toString(),
      });
      const text = await resp.text();
      if (!resp.ok) {
        console.warn('[linux] Connector token refresh failed:', resp.status, text);
        if (resp.status === 400 || resp.status === 401) {
          let errCode = '';
          try { errCode = JSON.parse(text)?.error || ''; } catch {}
          if (errCode === 'invalid_grant' || errCode === 'unauthorized_client') {
            const oldKey = cachedAuth?.accountKey;
            cachedAuth = null;
            try { fs.rmSync(authFile(), {force: true}); } catch {}
            pushTokenToConnector(null);
            if (oldKey) authHooks?.clearAccount?.(oldKey);
          }
        }
        return false;
      }
      const tokenResp = JSON.parse(text);
      if (!tokenResp?.access_token) return false;
      const expiresIn = Number(tokenResp.expires_in) || 3600;
      cachedAuth = {
        ...cachedAuth,
        accessToken: tokenResp.access_token,
        expiresAtMs: Date.now() + expiresIn * 1000,
        ...(tokenResp.refresh_token ? {refreshToken: tokenResp.refresh_token} : {}),
        accountKey: cachedAuth.accountKey || computeAccountKey(cachedAuth.email || 'default'),
      };
      lastRefreshAt = Date.now();
      saveAuth(cachedAuth);
      pushTokenToConnector(cachedAuth);
      return true;
    } catch (error) {
      console.warn('[linux] Connector token refresh error:', error.message);
      return false;
    } finally {
      refreshPromise = null;
    }
  })();
  return refreshPromise;
}

function completionHtml(ok, message) {
  const title = ok ? 'Gemini Tasks Connected' : 'Authorization Failed';
  const detail = ok
    ? 'Authorization succeeded. You can close this browser tab and return to Gemini.'
    : (message || 'Unable to authorize local tasks. Please try again from Gemini.');
  const escapedDetail = String(detail).replace(/[&<>"']/g, ch => ({'&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;'}[ch]));
  return `<!doctype html><html><head><meta charset="utf-8"><title>${title}</title><style>body{font-family:system-ui,sans-serif;display:flex;align-items:center;justify-content:center;min-height:100vh;margin:0;background:#131314;color:#e3e3e3}.card{max-width:420px;padding:28px 32px;border-radius:16px;background:#1e1f20;border:1px solid #3c4043;text-align:center}h1{font-size:18px;margin:0 0 10px}p{font-size:14px;color:#c4c7c5;line-height:1.5;margin:0}</style></head><body><div class="card"><h1>${title}</h1><p>${escapedDetail}</p>${ok ? '<script>setTimeout(()=>window.close(),1500)</script>' : ''}</div></body></html>`;
}

async function authorizeTasks() {
  if (process.env.GEMINI_ACCESS_TOKEN) {
    await refreshConnectorToken(true);
    return {ok: true};
  }
  if (!cachedAuth) cachedAuth = loadSavedAuth();
  if (cachedAuth?.accessToken && cachedAuth.expiresAtMs > Date.now() + 60_000) {
    pushTokenToConnector(cachedAuth);
    return {ok: true};
  }
  if (cachedAuth?.refreshToken) {
    const refreshed = await refreshConnectorToken(true);
    if (refreshed) return {ok: true};
  }
  if (oauthPromise) return oauthPromise;

  oauthPromise = new Promise(resolve => {
    const verifier = crypto.randomBytes(32).toString('base64url');
    const challenge = crypto.createHash('sha256').update(verifier).digest('base64url');
    const state = crypto.randomBytes(16).toString('hex');
    const clientId = oauthClientId();
    const clientSecret = oauthClientSecret();
    let settled = false;
    let timer = null;

    const finish = (result) => {
      if (settled) return;
      settled = true;
      if (timer) clearTimeout(timer);
      try { server.close(); } catch {}
      oauthPromise = null;
      resolve(result);
    };

    const server = http.createServer(async (req, res) => {
      try {
        const reqUrl = new URL(req.url || '/', 'http://127.0.0.1');
        if (reqUrl.pathname !== '/') {
          res.writeHead(404);
          res.end();
          return;
        }
        const errParam = reqUrl.searchParams.get('error');
        if (errParam) {
          res.writeHead(200, {'Content-Type': 'text/html; charset=utf-8'});
          res.end(completionHtml(false, `OAuth error: ${errParam}`));
          finish({ok: false, error: errParam});
          return;
        }
        const code = reqUrl.searchParams.get('code');
        const gotState = reqUrl.searchParams.get('state');
        if (!code || gotState !== state) {
          res.writeHead(400, {'Content-Type': 'text/html; charset=utf-8'});
          res.end(completionHtml(false, 'Invalid or mismatched OAuth state.'));
          finish({ok: false, error: 'invalid_state'});
          return;
        }
        const port = server.address().port;
        const redirectUri = `http://127.0.0.1:${port}/`;
        const body = new URLSearchParams({
          grant_type: 'authorization_code',
          client_id: clientId,
          client_secret: clientSecret,
          code,
          code_verifier: verifier,
          redirect_uri: redirectUri,
        });
        const resp = await fetch(OAUTH_TOKEN_ENDPOINT, {
          method: 'POST',
          headers: {'Content-Type': 'application/x-www-form-urlencoded'},
          body: body.toString(),
        });
        const text = await resp.text();
        if (!resp.ok) {
          res.writeHead(500, {'Content-Type': 'text/html; charset=utf-8'});
          res.end(completionHtml(false, `Token exchange failed (${resp.status}).`));
          finish({ok: false, error: 'token_exchange_failed'});
          return;
        }
        const tokenResp = JSON.parse(text);
        if (!tokenResp?.access_token) {
          res.writeHead(500, {'Content-Type': 'text/html; charset=utf-8'});
          res.end(completionHtml(false, 'No access token returned.'));
          finish({ok: false, error: 'no_access_token'});
          return;
        }
        const identity = await fetchAccountIdentity(tokenResp.access_token, tokenResp.id_token);
        const accountKey = computeAccountKey(identity.subject);
        const expiresIn = Number(tokenResp.expires_in) || 3600;
        cachedAuth = {
          clientId,
          clientSecret,
          refreshToken: tokenResp.refresh_token || '',
          accessToken: tokenResp.access_token,
          expiresAtMs: Date.now() + expiresIn * 1000,
          accountKey,
          email: identity.email,
        };
        lastRefreshAt = Date.now();
        saveAuth(cachedAuth);
        pushTokenToConnector(cachedAuth);
        res.writeHead(200, {'Content-Type': 'text/html; charset=utf-8'});
        res.end(completionHtml(true));
        finish({ok: true});
      } catch (error) {
        try {
          res.writeHead(500, {'Content-Type': 'text/html; charset=utf-8'});
          res.end(completionHtml(false, error.message));
        } catch {}
        finish({ok: false, error: error.message});
      }
    });

    server.on('error', error => {
      finish({ok: false, error: error.message});
    });

    server.listen(0, '127.0.0.1', () => {
      const port = server.address().port;
      const redirectUri = `http://127.0.0.1:${port}/`;
      const params = new URLSearchParams({
        client_id: clientId,
        redirect_uri: redirectUri,
        response_type: 'code',
        scope: OAUTH_DEFAULT_SCOPES,
        code_challenge: challenge,
        code_challenge_method: 'S256',
        access_type: 'offline',
        prompt: 'consent',
        state,
      });
      shell.openExternal(`${OAUTH_AUTH_ENDPOINT}?${params.toString()}`).catch(error => {
        finish({ok: false, error: error.message});
      });
    });

    timer = setTimeout(() => {
      finish({ok: false, error: 'timeout'});
    }, 180_000);
    timer.unref?.();
  });
  return oauthPromise;
}

function clearConnectorAuth() {
  const oldKey = cachedAuth?.accountKey || loadSavedAuth()?.accountKey || '';
  cachedAuth = null;
  lastRefreshAt = 0;
  try { fs.rmSync(authFile(), {force: true}); } catch {}
  pushTokenToConnector(null);
  if (oldKey) authHooks?.clearAccount?.(oldKey);
}

function hasConnectorAuth() {
  return Boolean(authHooks?.isAuthenticated?.());
}

function connectorAuthStatus() {
  const saved = cachedAuth || loadSavedAuth();
  const authorized = hasConnectorAuth() || Boolean(process.env.GEMINI_ACCESS_TOKEN);
  const email = String(cachedAuth?.email || saved?.email || '').trim();
  return {authorized, email};
}

function isTruthyEnv(name) {
  const v = String(process.env[name] || '').trim().toLowerCase();
  return v === '1' || v === 'true' || v === 'yes' || v === 'on';
}

function loadRawSandboxPolicy() {
  const policy = {commandSandbox: true, restrictFileTools: true};
  try {
    const raw = fs.readFileSync(sandboxConfigFile(), 'utf8');
    const parsed = JSON.parse(raw);
    if (parsed && typeof parsed === 'object' && !Array.isArray(parsed)) {
      if (typeof parsed.commandSandbox === 'boolean') policy.commandSandbox = parsed.commandSandbox;
      if (typeof parsed.restrictFileTools === 'boolean') policy.restrictFileTools = parsed.restrictFileTools;
    }
  } catch {}
  return policy;
}

function getSandboxPolicy() {
  const policy = loadRawSandboxPolicy();
  if (isTruthyEnv('GEMINI_DISABLE_SANDBOX')) policy.commandSandbox = false;
  if (isTruthyEnv('GEMINI_UNRESTRICTED_FILES')) policy.restrictFileTools = false;
  return policy;
}

async function setSandboxPolicy(patch) {
  const next = loadRawSandboxPolicy();
  if (patch && typeof patch === 'object') {
    if (typeof patch.commandSandbox === 'boolean') next.commandSandbox = patch.commandSandbox;
    if (typeof patch.restrictFileTools === 'boolean') next.restrictFileTools = patch.restrictFileTools;
  }
  const filename = sandboxConfigFile();
  try {
    fs.mkdirSync(path.dirname(filename), {recursive: true, mode: 0o700});
    const tmp = `${filename}.${process.pid}.${Date.now()}.tmp`;
    fs.writeFileSync(tmp, `${JSON.stringify(next, null, 2)}\n`, {mode: 0o600});
    fs.renameSync(tmp, filename);
  } catch (error) {
    console.error('[linux] Cannot save sandbox policy:', error.message);
    return {ok: false, error: error.message, ...getSandboxPolicy()};
  }
  const effective = getSandboxPolicy();
  try {
    await authHooks?.sendSandboxPolicy?.(effective);
  } catch {}
  return {ok: true, ...effective};
}

function connectorAuthFields() {
  const status = connectorAuthStatus();
  const sandbox = getSandboxPolicy();
  return {
    tasksAuthorized: status.authorized,
    tasksAccountEmail: status.email,
    commandSandbox: sandbox.commandSandbox,
    restrictFileTools: sandbox.restrictFileTools,
  };
}

function initConnectorAuth(hooks) {
  authHooks = hooks;
  hooks?.onTokenRequest?.(() => {
    refreshConnectorToken(true).catch(() => {});
  });
  if (process.env.GEMINI_ACCESS_TOKEN) {
    refreshConnectorToken(true).catch(() => {});
    return;
  }
  cachedAuth = loadSavedAuth();
  if (cachedAuth?.accessToken && cachedAuth.expiresAtMs > Date.now() + 60_000 && cachedAuth.accountKey) {
    pushTokenToConnector(cachedAuth);
  } else if (cachedAuth?.refreshToken) {
    refreshConnectorToken(true).catch(() => {});
  }
}

module.exports = {
  start,
  send,
  stop,
  closeToTray,
  computeLayoutBounds,
  logDir,
  crashDir,
  stateDir,
  configDir,
  connectorLogPath,
  connectorSocketPath,
  connectorPath,
  autostartStatus,
  updates,
  openSettings,
  initConnectorAuth,
  authorizeTasks,
  refreshConnectorToken,
  clearConnectorAuth,
  hasConnectorAuth,
  connectorAuthStatus,
  connectorAuthFields,
  getSandboxPolicy,
  setSandboxPolicy,
};
