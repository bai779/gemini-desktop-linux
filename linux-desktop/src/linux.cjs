// SPDX-License-Identifier: MIT
'use strict';

const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');
const {spawn, execFileSync} = require('node:child_process');

let electron = null;
try {
  electron = require('electron');
} catch {
  electron = null;
}

const desktopId = 'com.google.Gemini.desktop';
const stateDir = () =>
  path.join(process.env.XDG_STATE_HOME || path.join(os.homedir(), '.local/state'), 'gemini-desktop');
const logDir = () => path.join(stateDir(), 'logs');
const crashDir = () => path.join(stateDir(), 'Crashpad');
const autostartFile = () =>
  path.join(process.env.XDG_CONFIG_HOME || path.join(os.homedir(), '.config'), 'autostart', desktopId);

if (electron && electron.app && typeof electron.app.setDesktopName === 'function') {
  electron.app.setDesktopName(desktopId);
}
if (electron && electron.app && electron.app.commandLine) {
  // Electron 44 uses this portal on Wayland. Preserve features from the system wrapper.
  const features = new Set(
    electron.app.commandLine.getSwitchValue('enable-features').split(',').filter(Boolean)
  );
  features.add('GlobalShortcutsPortal');
  electron.app.commandLine.appendSwitch('enable-features', [...features].join(','));
}

let emit = null;
let setting = null;
let translate = key => key;
let tray = null;
let native = null;
let mainShortcut = null;
let stcShortcut = null;
let minichatShortcut = null;
let quitting = false;

if (electron && electron.app && typeof electron.app.on === 'function') {
  electron.app.on('before-quit', () => {
    quitting = true;
  });
}

function addon() {
  if (!native) {
    native = require('./gemini_native.node');
  }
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

function resolveLauncherBinary() {
  if (process.env.GEMINI_DESKTOP_LAUNCHER) {
    return process.env.GEMINI_DESKTOP_LAUNCHER;
  }
  const localLauncher = path.resolve(__dirname, '../../gemini-desktop-linux');
  if (fs.existsSync(localLauncher)) {
    return localLauncher;
  }
  return '/usr/bin/gemini-desktop';
}

function setAutostart(enabled) {
  const filename = autostartFile();
  try {
    if (enabled) {
      fs.mkdirSync(path.dirname(filename), {recursive: true});
      const temporary = `${filename}.${process.pid}.tmp`;
      const launcher = resolveLauncherBinary();
      fs.writeFileSync(
        temporary,
        '[Desktop Entry]\nType=Application\nName=Gemini\n' +
          `Exec=${launcher} --hide\nTryExec=${launcher}\n` +
          'Icon=com.google.Gemini\nTerminal=false\nX-GNOME-Autostart-enabled=true\n',
        {mode: 0o600}
      );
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
  return shortcut
    .split('+')
    .map(key => ({Win: 'Super', Ctrl: 'Control'})[key] || key)
    .join('+');
}

function mainWindow() {
  if (!electron || !electron.BaseWindow) return null;
  return electron.BaseWindow.getAllWindows().find(
    win => !win.isDestroyed() && win.getTitle() === 'Gemini'
  );
}

function closeToTray(event) {
  if (quitting || !emit || !tray || tray.isDestroyed()) return false;
  event?.preventDefault?.();
  emit({cmd: 'HIDE'});
  return true;
}

function suppressShortcut() {
  if (!setting || !setting('disableShortcutInFullScreen', true)) return false;
  if (!electron || !electron.screen) return false;
  try {
    const info = addon().getForegroundAppInfo();
    if (!info.hwnd || info.processId === process.pid) return false;
    const b = info.bounds;
    return electron.screen.getAllDisplays().some(
      ({bounds: d}) =>
        Math.abs(b.x - d.x) <= 2 &&
        Math.abs(b.y - d.y) <= 2 &&
        b.width >= d.width - 2 &&
        b.height >= d.height - 2
    );
  } catch (error) {
    console.error('[linux] Cannot read foreground window:', error.message);
    return false;
  }
}

function registerMainShortcut() {
  if (!electron || !electron.globalShortcut) return;
  if (mainShortcut) electron.globalShortcut.unregister(mainShortcut);
  const shortcut = setting ? setting('shortcut', 'Ctrl+Alt+G') : 'Ctrl+Alt+G';
  mainShortcut = accelerator(shortcut);
  let registered = !mainShortcut;
  try {
    if (mainShortcut) {
      registered = electron.globalShortcut.register(mainShortcut, () => {
        if (suppressShortcut()) return;
        const win = mainWindow();
        emit?.({cmd: win?.isVisible() && win.isFocused() ? 'HIDE' : 'SHOW'});
      });
    }
  } catch (error) {
    console.error('[linux] Cannot register shortcut:', error.message);
  }
  emit?.({
    cmd: 'HOTKEY_STATUS',
    slot: 'main',
    shortcut,
    registered,
    error: registered ? null : 'REGISTRATION_FAILED',
  });
}

function registerStcShortcut() {
  if (!electron || !electron.globalShortcut) return;
  if (stcShortcut) electron.globalShortcut.unregister(stcShortcut);
  stcShortcut = null;
  if (process.env.GEMINI_ENABLE_SPEAK_TO_WINDOW !== 'true') return;
  const shortcut = setting ? setting('stcShortcut', 'Alt+Shift+D') : 'Alt+Shift+D';
  stcShortcut = accelerator(shortcut);
  if (!stcShortcut) return;
  let registered = false;
  try {
    registered = electron.globalShortcut.register(stcShortcut, () => {
      if (!suppressShortcut()) emit?.({cmd: 'STC_TRIGGER'});
    });
    if (!registered) console.error('[linux] Cannot register Speak to Window shortcut');
  } catch (error) {
    console.error('[linux] Cannot register Speak to Window shortcut:', error.message);
  }
  emit?.({
    cmd: 'HOTKEY_STATUS',
    slot: 'stc',
    shortcut,
    registered,
    error: registered ? null : 'REGISTRATION_FAILED',
  });
}

function registerMinichatShortcut() {
  if (!electron || !electron.globalShortcut) return;
  if (minichatShortcut) electron.globalShortcut.unregister(minichatShortcut);
  minichatShortcut = null;
  const shortcut = setting ? setting('minichatShortcut', 'None') : 'None';
  minichatShortcut = accelerator(shortcut);
  if (!minichatShortcut) return;
  let registered = false;
  try {
    registered = electron.globalShortcut.register(minichatShortcut, () => {
      if (!suppressShortcut()) emit?.({cmd: 'MINICHAT_TRIGGER'});
    });
  } catch (error) {
    console.error('[linux] Cannot register MiniChat shortcut:', error.message);
  }
  emit?.({
    cmd: 'HOTKEY_STATUS',
    slot: 'minichat',
    shortcut,
    registered,
    error: registered ? null : 'REGISTRATION_FAILED',
  });
}

function resolveCodeModeCommand() {
  if (process.env.AGY_CODE_MODE_CMD) {
    const parts = process.env.AGY_CODE_MODE_CMD.trim().split(/\s+/).filter(Boolean);
    if (parts.length > 0) return {cmd: parts[0], args: parts.slice(1)};
  }
  try {
    const resolved = execFileSync('which', ['agy'], {encoding: 'utf8', stdio: ['ignore', 'pipe', 'ignore']}).trim();
    if (resolved) return {cmd: resolved, args: ['--hub']};
  } catch {}
  return null;
}

function isCodeModeAvailable() {
  return resolveCodeModeCommand() !== null;
}

function openCodeMode() {
  const spec = resolveCodeModeCommand();
  if (!spec) {
    if (electron && electron.dialog) {
      electron.dialog.showMessageBox({
        type: 'info',
        message: 'Code Mode CLI not found',
        detail: 'Install `agy` on PATH or set AGY_CODE_MODE_CMD to launch Code Mode (agy --hub).',
      });
    }
    return false;
  }
  try {
    const child = spawn(spec.cmd, spec.args, {detached: true, stdio: 'ignore'});
    child.unref();
    return true;
  } catch (error) {
    console.error('[linux] Failed to launch Code Mode:', error.message);
    return false;
  }
}

function start(callback, getSetting, getTranslation) {
  if (emit) return;
  emit = callback;
  setting = getSetting;
  translate = typeof getTranslation === 'function' ? getTranslation : key => key;

  if (!setAutostart(!!(setting && setting('openAtLogin', true)))) {
    emit({cmd: 'CONFIG_CHANGED', key: 'openAtLogin', value: autostartStatus()});
  }

  if (electron && electron.Tray && electron.Menu && electron.nativeImage) {
    const iconPath = path.join(__dirname, '../assets/icon.png');
    const icon = electron.nativeImage.createFromPath(iconPath).resize({width: 24, height: 24});
    tray = new electron.Tray(icon);
    tray.setToolTip('Gemini');
    const menuTemplate = [
      {label: translate('tray_show'), click: () => emit?.({cmd: 'SHOW'})},
      {label: translate('tray_hide'), click: () => emit?.({cmd: 'HIDE'})},
      {type: 'separator'},
      {label: 'Tasks (Ctrl+Shift+T)', click: () => emit?.({cmd: 'TOGGLE_TASKS'})},
      ...(isCodeModeAvailable()
        ? [{label: 'Code Mode (agy --hub)', click: () => emit?.({cmd: 'OPEN_CODE_MODE'})}]
        : []),
      {type: 'separator'},
      {label: translate('tray_settings'), click: () => emit?.({cmd: 'OPEN_SETTINGS'})},
      {label: translate('switch_account'), click: () => emit?.({cmd: 'SWITCH_ACCOUNT'})},
      {label: translate('sign_out'), click: () => emit?.({cmd: 'SIGN_OUT'})},
      {type: 'separator'},
      {label: translate('tray_quit'), click: () => emit?.({cmd: 'QUIT'})},
    ];
    tray.setContextMenu(electron.Menu.buildFromTemplate(menuTemplate));
    tray.on('click', () => emit?.({cmd: 'SHOW'}));
  }

  registerMainShortcut();
  registerStcShortcut();
  registerMinichatShortcut();
}

function send(message) {
  if (!emit || !message || message.cmd !== 'CONFIG_CHANGED') return;
  switch (message.key) {
    case 'shortcut':
      registerMainShortcut();
      break;
    case 'stcShortcut':
    case 'speakToWindowEnabled':
      registerStcShortcut();
      break;
    case 'minichatShortcut':
      registerMinichatShortcut();
      break;
    case 'openAtLogin': {
      setAutostart(!!message.value);
      queueMicrotask(() =>
        emit?.({cmd: 'CONFIG_CHANGED', key: 'openAtLogin', value: autostartStatus()})
      );
      break;
    }
  }
}

function stop() {
  if (electron && electron.globalShortcut) {
    electron.globalShortcut.unregisterAll();
  }
  tray?.destroy();
  tray = null;
  emit = null;
  mainShortcut = null;
  stcShortcut = null;
  minichatShortcut = null;
}

function updates() {
  return Promise.resolve({
    status: 'unavailable',
    message: 'Updates are managed by your system package manager.',
  });
}

async function openSettings(kind) {
  if (kind === 'startupapps') {
    fs.mkdirSync(path.dirname(autostartFile()), {recursive: true});
    if (electron && electron.shell) {
      const error = await electron.shell.openPath(path.dirname(autostartFile()));
      if (!error) return true;
    }
  }
  const desktops = (process.env.XDG_CURRENT_DESKTOP || '').toLowerCase();
  const command = desktops.includes('kde')
    ? 'systemsettings'
    : desktops.includes('gnome')
      ? 'gnome-control-center'
      : desktops.includes('xfce')
        ? 'xfce4-settings-manager'
        : null;
  if (command) {
    const child = spawn(command, [], {detached: true, stdio: 'ignore'});
    child.once('error', () => {
      electron?.dialog?.showMessageBox({
        type: 'info',
        message: 'Open your desktop privacy settings.',
      });
    });
    child.unref();
    return true;
  }
  if (electron && electron.dialog) {
    await electron.dialog.showMessageBox({
      type: 'info',
      message: 'Open your desktop privacy settings.',
      detail:
        'Check camera and microphone access. You can also change site permissions in Gemini settings.',
    });
  }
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
    tasks: {x: 0, y: topBarActualHeight, width, height: Math.max(0, height - topBarActualHeight)},
  };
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
  autostartFile,
  autostartStatus,
  setAutostart,
  accelerator,
  updates,
  openSettings,
  openCodeMode,
  isCodeModeAvailable,
  desktopId,
};
