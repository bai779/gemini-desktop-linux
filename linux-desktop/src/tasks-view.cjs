// SPDX-License-Identifier: MIT
'use strict';

const path = require('node:path');
const {WebContentsView, ipcMain, dialog, nativeTheme} = require('electron');
const connector = require('./connector-bridge.cjs');
const linux = require('./linux.cjs');

let mainWin = null;
let tasksView = null;
let topBarView = null;
let topBarHeight = 36;
let getDeviceIdFn = () => '';
let visible = false;
let ipcRegistered = false;
let unsubscribeEvents = null;

function bgColor() {
  return nativeTheme.shouldUseDarkColors ? '#131314' : '#ffffff';
}

function layout() {
  if (!mainWin || mainWin.isDestroyed() || mainWin.isMinimized?.() || !tasksView) return;
  const {tasks} = linux.computeLayoutBounds(mainWin.getContentBounds(), topBarHeight);
  tasksView.setBounds(tasks);
}

function notifyTopBar() {
  if (topBarView && !topBarView.webContents.isDestroyed()) {
    try {
      topBarView.webContents.send('topbar:tasks-state', {
        visible,
        codeModeAvailable: linux.isCodeModeAvailable(),
      });
    } catch {}
  }
}

function ensureView() {
  if (tasksView && !tasksView.webContents.isDestroyed()) return tasksView;
  if (!mainWin || mainWin.isDestroyed()) return null;

  tasksView = new WebContentsView({
    webPreferences: {
      preload: path.join(__dirname, 'tasks-ui', 'tasks-preload.js'),
      nodeIntegration: false,
      contextIsolation: true,
      sandbox: true,
    },
  });
  tasksView.setBackgroundColor(bgColor());
  tasksView.setVisible(false);
  mainWin.contentView.addChildView(tasksView);
  layout();

  tasksView.webContents.loadURL('app://bundle/src/tasks-ui/index.html');
  tasksView.webContents.on('before-input-event', (event, input) => {
    if (input.type === 'keyDown' && input.key === 'Escape') {
      hide();
    } else if (
      input.type === 'keyDown' &&
      (input.control || input.meta) &&
      input.shift &&
      input.key.toLowerCase() === 't'
    ) {
      event.preventDefault();
      toggle();
    }
  });

  if (!unsubscribeEvents) {
    unsubscribeEvents = connector.onEvent(evt => {
      if (tasksView && !tasksView.webContents.isDestroyed()) {
        try {
          tasksView.webContents.send('tasks:event', evt);
        } catch {}
      }
    });
  }
  return tasksView;
}

function registerIpc() {
  if (ipcRegistered) return;
  ipcRegistered = true;

  const isAuthorized = event =>
    tasksView && !tasksView.webContents.isDestroyed() && event.sender === tasksView.webContents;

  ipcMain.handle('tasks:get-info', async event => {
    if (!isAuthorized(event)) return null;
    return {
      deviceId: typeof getDeviceIdFn === 'function' ? getDeviceIdFn() : '',
      connectorConfigured: connector.client.isConfigured(),
      codeModeAvailable: linux.isCodeModeAvailable(),
    };
  });

  ipcMain.handle('tasks:get-status', async event => {
    if (!isAuthorized(event)) return null;
    return connector.getStatus();
  });

  ipcMain.handle('tasks:list', async (event, status) => {
    if (!isAuthorized(event)) return [];
    try {
      return await connector.listTasks(status);
    } catch {
      return [];
    }
  });

  ipcMain.handle('tasks:get', async (event, id) => {
    if (!isAuthorized(event)) return null;
    try {
      return await connector.getTask(String(id || ''));
    } catch (err) {
      return {error: err.message};
    }
  });

  ipcMain.handle('tasks:create', async (event, payload) => {
    if (!isAuthorized(event)) return {ok: false, error: 'Unauthorized'};
    try {
      return await connector.createTask(payload || {});
    } catch (err) {
      return {ok: false, error: err.message};
    }
  });

  ipcMain.handle('tasks:action', async (event, {id, action} = {}) => {
    if (!isAuthorized(event)) return {ok: false, error: 'Unauthorized'};
    try {
      return await connector.taskAction(String(id || ''), String(action || ''));
    } catch (err) {
      return {ok: false, error: err.message};
    }
  });

  ipcMain.handle('tasks:list-schedules', async event => {
    if (!isAuthorized(event)) return [];
    try {
      return await connector.listSchedules();
    } catch {
      return [];
    }
  });

  ipcMain.handle('tasks:create-schedule', async (event, payload) => {
    if (!isAuthorized(event)) return {ok: false, error: 'Unauthorized'};
    try {
      return await connector.createSchedule(payload || {});
    } catch (err) {
      return {ok: false, error: err.message};
    }
  });

  ipcMain.handle('tasks:execute-schedule', async (event, id) => {
    if (!isAuthorized(event)) return {ok: false, error: 'Unauthorized'};
    try {
      return await connector.executeSchedule(String(id || ''));
    } catch (err) {
      return {ok: false, error: err.message};
    }
  });

  ipcMain.handle('tasks:delete-schedule', async (event, id) => {
    if (!isAuthorized(event)) return {ok: false, error: 'Unauthorized'};
    try {
      return await connector.deleteSchedule(String(id || ''));
    } catch (err) {
      return {ok: false, error: err.message};
    }
  });

  ipcMain.handle('tasks:list-folders', async (event, convId) => {
    if (!isAuthorized(event)) return {mounted: [], attached: []};
    return connector.listFolders(typeof convId === 'string' ? convId : '');
  });

  ipcMain.handle('tasks:pick-folder', async event => {
    if (!isAuthorized(event)) return {canceled: true, ok: false};
    const res = await dialog.showOpenDialog(mainWin && !mainWin.isDestroyed() ? mainWin : undefined, {
      properties: ['openDirectory', 'createDirectory'],
    });
    if (res.canceled || !res.filePaths || res.filePaths.length === 0) {
      return {canceled: true, ok: false};
    }
    const pickedPath = res.filePaths[0];
    const mounted = await connector.mountFolder('', pickedPath);
    return {canceled: false, path: pickedPath, ...mounted};
  });

  ipcMain.handle('tasks:unmount-folder', async (event, folderPath) => {
    if (!isAuthorized(event)) return {ok: false};
    return connector.unmountFolder(String(folderPath || ''));
  });

  ipcMain.handle('tasks:set-allow-folder-search', async (event, allow) => {
    if (!isAuthorized(event)) return {ok: false};
    return connector.setAllowFolderSearch(allow === true);
  });

  ipcMain.handle('tasks:list-mcp', async event => {
    if (!isAuthorized(event)) return [];
    try {
      return await connector.listMcpServers();
    } catch {
      return [];
    }
  });

  ipcMain.handle('tasks:add-mcp', async (event, payload) => {
    if (!isAuthorized(event)) return {ok: false, error: 'Unauthorized'};
    try {
      return await connector.addMcpServer(payload || {});
    } catch (err) {
      return {ok: false, error: err.message};
    }
  });

  ipcMain.handle('tasks:list-tools', async event => {
    if (!isAuthorized(event)) return [];
    try {
      return await connector.listTools();
    } catch {
      return [];
    }
  });

  ipcMain.handle('tasks:list-approvals', async event => {
    if (!isAuthorized(event)) return [];
    try {
      return await connector.listApprovals();
    } catch {
      return [];
    }
  });

  ipcMain.handle('tasks:resolve-approval', async (event, {id, approved} = {}) => {
    if (!isAuthorized(event)) return {ok: false, error: 'Unauthorized'};
    try {
      return await connector.resolveApproval(String(id || ''), approved === true);
    } catch (err) {
      return {ok: false, error: err.message};
    }
  });

  ipcMain.on('tasks:close', event => {
    if (isAuthorized(event)) hide();
  });

  ipcMain.on('tasks:open-code-mode', event => {
    if (isAuthorized(event)) linux.openCodeMode();
  });

  ipcMain.on('topbar:toggle-tasks', () => {
    toggle();
  });

  ipcMain.on('topbar:open-code-mode', () => {
    linux.openCodeMode();
  });
}

function init(windowRef, options = {}) {
  mainWin = windowRef;
  if (typeof options.topBarHeight === 'number') topBarHeight = options.topBarHeight;
  if (typeof options.getDeviceId === 'function') getDeviceIdFn = options.getDeviceId;

  registerIpc();

  const onResize = () => layout();
  const onTheme = () => {
    const color = bgColor();
    if (tasksView && !tasksView.webContents.isDestroyed()) {
      tasksView.setBackgroundColor(color);
    }
    if (topBarView && !topBarView.webContents.isDestroyed()) {
      topBarView.setBackgroundColor(color);
    }
  };

  if (mainWin && !mainWin.isDestroyed()) {
    mainWin.on('resize', onResize);
    mainWin.on('maximize', onResize);
    mainWin.on('unmaximize', onResize);
    mainWin.on('restore', onResize);
    mainWin.on('enter-full-screen', onResize);
    mainWin.on('leave-full-screen', onResize);
    mainWin.contentView?.on?.('bounds-changed', onResize);
    mainWin.on('closed', () => {
      nativeTheme.removeListener('updated', onTheme);
      tasksView = null;
      topBarView = null;
      mainWin = null;
      visible = false;
    });
  }
  nativeTheme.on('updated', onTheme);
}

function attachTopBar(view) {
  topBarView = view;
  if (topBarView && !topBarView.webContents.isDestroyed()) {
    try {
      topBarView.setBackgroundColor(bgColor());
    } catch {}
    topBarView.webContents.on('dom-ready', () => notifyTopBar());
    notifyTopBar();
  }
}

function show() {
  const view = ensureView();
  if (!view || !mainWin || mainWin.isDestroyed()) return;
  // Re-append so Tasks stays above main web chat view while keeping top_bar above or at y=0..36.
  try {
    mainWin.contentView.addChildView(view);
  } catch {}
  layout();
  view.setVisible(true);
  view.webContents.focus();
  visible = true;
  notifyTopBar();
  try {
    view.webContents.send('tasks:opened');
  } catch {}
}

function hide() {
  if (!visible) return;
  visible = false;
  if (tasksView && !tasksView.webContents.isDestroyed()) {
    tasksView.setVisible(false);
  }
  notifyTopBar();
}

function toggle() {
  if (visible) {
    hide();
  } else {
    show();
  }
}

function isVisible() {
  return visible;
}

module.exports = {
  init,
  attachTopBar,
  show,
  hide,
  toggle,
  isVisible,
};
