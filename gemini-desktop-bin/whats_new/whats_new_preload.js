// SPDX-License-Identifier: MIT
'use strict';

const {contextBridge, ipcRenderer} = require('electron');

contextBridge.exposeInMainWorld('whatsNewApi', {
  getData: () => ipcRenderer.invoke('whats-new:get-data'),
  close: () => ipcRenderer.send('whats-new:close'),
  navigateToSetting: target => ipcRenderer.invoke('whats-new:navigate', target),
  openExternal: url => ipcRenderer.invoke('whats-new:open-external', url),
});
