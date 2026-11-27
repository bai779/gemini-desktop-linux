// SPDX-License-Identifier: MIT
'use strict';

const {contextBridge, ipcRenderer} = require('electron');

contextBridge.exposeInMainWorld('tasksApi', {
  getInfo: () => ipcRenderer.invoke('tasks:get-info'),
  getStatus: () => ipcRenderer.invoke('tasks:get-status'),
  listTasks: status => ipcRenderer.invoke('tasks:list', status),
  getTask: id => ipcRenderer.invoke('tasks:get', id),
  createTask: payload => ipcRenderer.invoke('tasks:create', payload),
  taskAction: (id, action) => ipcRenderer.invoke('tasks:action', {id, action}),
  listSchedules: () => ipcRenderer.invoke('tasks:list-schedules'),
  createSchedule: payload => ipcRenderer.invoke('tasks:create-schedule', payload),
  executeSchedule: id => ipcRenderer.invoke('tasks:execute-schedule', id),
  deleteSchedule: id => ipcRenderer.invoke('tasks:delete-schedule', id),
  listFolders: convId => ipcRenderer.invoke('tasks:list-folders', convId),
  pickFolder: () => ipcRenderer.invoke('tasks:pick-folder'),
  unmountFolder: folderPath => ipcRenderer.invoke('tasks:unmount-folder', folderPath),
  setAllowFolderSearch: allow => ipcRenderer.invoke('tasks:set-allow-folder-search', allow),
  listMcpServers: () => ipcRenderer.invoke('tasks:list-mcp'),
  addMcpServer: payload => ipcRenderer.invoke('tasks:add-mcp', payload),
  listTools: () => ipcRenderer.invoke('tasks:list-tools'),
  listApprovals: () => ipcRenderer.invoke('tasks:list-approvals'),
  resolveApproval: (id, approved) => ipcRenderer.invoke('tasks:resolve-approval', {id, approved}),
  openCodeMode: () => ipcRenderer.send('tasks:open-code-mode'),
  close: () => ipcRenderer.send('tasks:close'),
  onEvent: cb => {
    if (typeof cb !== 'function') return () => {};
    const handler = (_event, payload) => cb(payload);
    ipcRenderer.on('tasks:event', handler);
    return () => ipcRenderer.removeListener('tasks:event', handler);
  },
  onOpened: cb => {
    if (typeof cb !== 'function') return () => {};
    const handler = () => cb();
    ipcRenderer.on('tasks:opened', handler);
    return () => ipcRenderer.removeListener('tasks:opened', handler);
  },
});
