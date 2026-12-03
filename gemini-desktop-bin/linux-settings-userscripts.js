// SPDX-License-Identifier: MIT
(() => {
  'use strict';

  const FALLBACK_MESSAGES = {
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
  };

  let refreshSeq = 0;
  let lastState = null;
  let statusNotice = null; // {text: string, isError: boolean} | null
  const expandedPreviews = new Map(); // filename -> string (source code)
  const pendingDeletes = new Map(); // filename -> timeoutId

  function msg(state, key) {
    return (state && state.messages && state.messages[key]) || FALLBACK_MESSAGES[key] || key;
  }

  function formatDisplayDir(fullDir) {
    if (typeof fullDir !== 'string' || !fullDir) return '';
    return fullDir.replace(/^\/home\/[^/]+(?=\/|$)/, '~');
  }

  function formatSize(bytes) {
    const n = Number(bytes);
    if (!Number.isFinite(n) || n < 0) return '';
    if (n < 1024) return `${n} B`;
    if (n < 1024 * 1024) return `${(n / 1024).toFixed(1)} KB`;
    return `${(n / (1024 * 1024)).toFixed(2)} MB`;
  }

  function ensureStyles() {
    if (document.getElementById('linux-userscripts-styles')) return;
    const style = document.createElement('style');
    style.id = 'linux-userscripts-styles';
    style.textContent = `
.userscript-entry{display:flex;flex-direction:column;gap:8px;width:100%}
.userscript-header-actions{display:flex;align-items:center;gap:8px;flex-shrink:0;flex-wrap:wrap}
.userscript-title-line{display:flex;align-items:center;gap:8px;flex-wrap:wrap}
.userscript-badge{display:inline-flex;align-items:center;padding:2px 8px;border-radius:var(--shape-corner-full);font-size:11px;font-weight:500;line-height:1.4;white-space:nowrap}
.userscript-badge-active{background:color-mix(in srgb,#1ea446 16%,transparent);color:#146c2e}
.userscript-badge-error{background:var(--md-sys-color-error-container,#f9dedc);color:var(--md-sys-color-on-error-container,#410e0b)}
.userscript-badge-idle{background:var(--md-sys-color-surface-container-highest,#dde3ea);color:var(--text-secondary)}
.userscript-badge-disabled{background:var(--md-sys-color-surface-container-high,#e9eef6);color:var(--text-tertiary)}
.userscript-badge-target{background:var(--md-sys-color-primary-container,#d3e3fd);color:var(--md-sys-color-on-primary-container,#0842a0)}
.userscript-row-actions{display:flex;align-items:center;gap:6px;flex-shrink:0;flex-wrap:wrap}
.userscript-row-actions .btn-action{padding:4px 10px;font-size:11px}
.userscript-preview{background:var(--preview-bg);border:1px solid var(--card-border);border-radius:var(--shape-corner-md);padding:10px 12px;font-family:ui-monospace,SFMono-Regular,Menlo,Consolas,monospace;font-size:11.5px;line-height:1.45;color:var(--text-primary);max-height:240px;overflow:auto;white-space:pre;user-select:text;-webkit-user-select:text}
@media (prefers-color-scheme:dark){
  .userscript-badge-active{background:color-mix(in srgb,#81c995 18%,transparent);color:#9be69a}
}
@media (max-width:640px){
  .connected-folder-row.userscript-row{flex-direction:column;align-items:stretch}
  .userscript-row-actions{justify-content:flex-end}
}
`;
    (document.head || document.documentElement).appendChild(style);
  }

  function createSvgIcon() {
    const svg = document.createElementNS('http://www.w3.org/2000/svg', 'svg');
    svg.setAttribute('viewBox', '0 0 24 24');
    svg.setAttribute('aria-hidden', 'true');
    const pathEl = document.createElementNS('http://www.w3.org/2000/svg', 'path');
    pathEl.setAttribute('d', 'M9.4 16.6L4.8 12l4.6-4.6L8 6l-6 6 6 6 1.4-1.4zm5.2 0l4.6-4.6-4.6-4.6L16 6l6 6-6 6-1.4-1.4z');
    svg.appendChild(pathEl);
    return svg;
  }

  function createSwitch(id, checked, disabled, onChange) {
    const label = document.createElement('label');
    label.className = 'switch';
    const input = document.createElement('input');
    input.type = 'checkbox';
    if (id) input.id = id;
    input.checked = Boolean(checked);
    input.disabled = Boolean(disabled);
    input.addEventListener('change', onChange);
    const slider = document.createElement('span');
    slider.className = 'slider';
    label.appendChild(input);
    label.appendChild(slider);
    return {label, input};
  }

  function activateTab() {
    document.querySelectorAll('.tab-content').forEach(el => el.classList.remove('active'));
    document.querySelectorAll('.nav-item').forEach(el => el.classList.remove('active'));
    document.getElementById('pane-userscripts')?.classList.add('active');
    document.getElementById('btn-tab-userscripts')?.classList.add('active');
    refresh();
  }

  function clearPendingDelete(filename) {
    const timer = pendingDeletes.get(filename);
    if (timer) {
      clearTimeout(timer);
      pendingDeletes.delete(filename);
    }
  }

  function ensureDomStructure() {
    ensureStyles();
    const sidebar = document.querySelector('.sidebar');
    const modalBody = document.querySelector('.modal-body');
    if (!sidebar || !modalBody) return null;

    let navBtn = document.getElementById('btn-tab-userscripts');
    if (!navBtn) {
      navBtn = document.createElement('button');
      navBtn.type = 'button';
      navBtn.className = 'nav-item';
      navBtn.id = 'btn-tab-userscripts';
      navBtn.appendChild(createSvgIcon());
      const navLabel = document.createElement('span');
      navLabel.id = 'label-tab-userscripts';
      navLabel.textContent = msg(lastState, 'tab_label');
      navBtn.appendChild(navLabel);
      navBtn.addEventListener('click', activateTab);

      const aboutBtn = document.getElementById('btn-tab-about');
      if (aboutBtn && aboutBtn.parentNode === sidebar) {
        sidebar.insertBefore(navBtn, aboutBtn);
      } else {
        sidebar.appendChild(navBtn);
      }
    }

    let pane = document.getElementById('pane-userscripts');
    if (!pane) {
      pane = document.createElement('div');
      pane.className = 'tab-content';
      pane.id = 'pane-userscripts';

      const title = document.createElement('div');
      title.className = 'tab-title';
      title.id = 'title-pane-userscripts';

      const desc = document.createElement('div');
      desc.className = 'tab-desc';
      desc.id = 'desc-pane-userscripts';

      const listEl = document.createElement('div');
      listEl.className = 'settings-list';
      listEl.id = 'userscripts-settings-list';

      // 1. Master toggle
      const masterItem = document.createElement('div');
      masterItem.className = 'setting-item';
      masterItem.id = 'userscripts-enabled-item';

      const masterText = document.createElement('div');
      masterText.className = 'setting-text';
      const masterLbl = document.createElement('div');
      masterLbl.className = 'setting-label';
      masterLbl.id = 'label-userscripts-enabled';
      const masterSub = document.createElement('div');
      masterSub.className = 'setting-sublabel';
      masterSub.id = 'desc-userscripts-enabled';
      const envWarn = document.createElement('div');
      envWarn.className = 'inline-warning';
      envWarn.id = 'userscripts-env-forced-warning';
      envWarn.style.display = 'none';
      const envWarnSpan = document.createElement('span');
      envWarnSpan.id = 'text-userscripts-env-forced';
      envWarn.appendChild(envWarnSpan);
      masterText.appendChild(masterLbl);
      masterText.appendChild(masterSub);
      masterText.appendChild(envWarn);

      const masterSw = createSwitch('toggle-userscripts-enabled', false, false, async function () {
        const api = window.settingsApi;
        if (!api || typeof api.setUserscriptsConfig !== 'function') return;
        this.disabled = true;
        statusNotice = null;
        try {
          const next = await api.setUserscriptsConfig({enabled: this.checked});
          if (next && typeof next === 'object') {
            if (next.ok === false && next.error) {
              statusNotice = {text: String(next.error), isError: true};
            }
            render(next);
          }
        } catch (err) {
          statusNotice = {text: err && err.message ? String(err.message) : String(err), isError: true};
          render(lastState);
        } finally {
          this.disabled = lastState ? Boolean(lastState.envForced) : false;
        }
      });

      masterItem.appendChild(masterText);
      masterItem.appendChild(masterSw.label);
      listEl.appendChild(masterItem);

      // 2. Auto-reload toggle
      const autoItem = document.createElement('div');
      autoItem.className = 'setting-item';
      autoItem.id = 'userscripts-autoreload-item';

      const autoText = document.createElement('div');
      autoText.className = 'setting-text';
      const autoLbl = document.createElement('div');
      autoLbl.className = 'setting-label';
      autoLbl.id = 'label-userscripts-autoreload';
      const autoSub = document.createElement('div');
      autoSub.className = 'setting-sublabel';
      autoSub.id = 'desc-userscripts-autoreload';
      autoText.appendChild(autoLbl);
      autoText.appendChild(autoSub);

      const autoSw = createSwitch('toggle-userscripts-autoreload', true, true, async function () {
        const api = window.settingsApi;
        if (!api || typeof api.setUserscriptsConfig !== 'function') return;
        this.disabled = true;
        statusNotice = null;
        try {
          const next = await api.setUserscriptsConfig({autoReload: this.checked});
          if (next && typeof next === 'object') {
            if (next.ok === false && next.error) {
              statusNotice = {text: String(next.error), isError: true};
            }
            render(next);
          }
        } catch (err) {
          statusNotice = {text: err && err.message ? String(err.message) : String(err), isError: true};
          render(lastState);
        }
      });

      autoItem.appendChild(autoText);
      autoItem.appendChild(autoSw.label);
      listEl.appendChild(autoItem);

      // 3. Scripts folder & list card
      const card = document.createElement('div');
      card.className = 'setting-item connected-folders-card';
      card.id = 'userscripts-list-card';

      const cardHeader = document.createElement('div');
      cardHeader.className = 'connected-folders-header';

      const headerText = document.createElement('div');
      headerText.className = 'setting-text';
      const folderLbl = document.createElement('div');
      folderLbl.className = 'setting-label';
      folderLbl.id = 'label-userscripts-folder';
      const folderSub = document.createElement('div');
      folderSub.className = 'setting-sublabel';
      folderSub.id = 'desc-userscripts-folder';
      folderSub.style.wordBreak = 'break-all';
      headerText.appendChild(folderLbl);
      headerText.appendChild(folderSub);

      const btnGroup = document.createElement('div');
      btnGroup.className = 'userscript-header-actions';

      const btnOpen = document.createElement('button');
      btnOpen.type = 'button';
      btnOpen.className = 'btn-action btn-primary';
      btnOpen.id = 'btn-open-userscripts-folder';
      btnOpen.addEventListener('click', async () => {
        const api = window.settingsApi;
        if (!api || typeof api.openUserscriptsFolder !== 'function') return;
        btnOpen.disabled = true;
        try {
          const res = await api.openUserscriptsFolder();
          if (res && res.ok === false && res.error) {
            statusNotice = {text: msg(lastState, 'open_folder_failed').replace('$1', String(res.error)), isError: true};
            renderStatusNotice();
          } else {
            statusNotice = null;
            renderStatusNotice();
          }
        } catch (err) {
          statusNotice = {
            text: msg(lastState, 'open_folder_failed').replace('$1', err && err.message ? String(err.message) : String(err)),
            isError: true,
          };
          renderStatusNotice();
        } finally {
          btnOpen.disabled = false;
        }
      });

      const btnReload = document.createElement('button');
      btnReload.type = 'button';
      btnReload.className = 'btn-action btn-primary';
      btnReload.id = 'btn-reload-userscripts';
      btnReload.addEventListener('click', async () => {
        const api = window.settingsApi;
        if (!api || typeof api.reloadUserscripts !== 'function') return;
        btnReload.disabled = true;
        try {
          const res = await api.reloadUserscripts();
          if (res && typeof res === 'object') {
            if (res.ok === false && res.error) {
              statusNotice = {text: String(res.error), isError: true};
            } else {
              const count = Number.isFinite(Number(res.injectedViews)) ? String(res.injectedViews) : '0';
              statusNotice = {text: msg(res, 'reload_done').replace('$1', count), isError: false};
            }
            render(res);
          }
        } catch (err) {
          statusNotice = {text: err && err.message ? String(err.message) : String(err), isError: true};
          renderStatusNotice();
        } finally {
          btnReload.disabled = false;
        }
      });

      btnGroup.appendChild(btnOpen);
      btnGroup.appendChild(btnReload);
      cardHeader.appendChild(headerText);
      cardHeader.appendChild(btnGroup);

      const statusBox = document.createElement('div');
      statusBox.id = 'userscripts-status-notice';
      statusBox.style.display = 'none';

      const scriptsList = document.createElement('div');
      scriptsList.className = 'connected-folders-list';
      scriptsList.id = 'userscripts-list';

      card.appendChild(cardHeader);
      card.appendChild(statusBox);
      card.appendChild(scriptsList);
      listEl.appendChild(card);

      // Footer
      const footer = document.createElement('div');
      footer.className = 'modal-footer';
      footer.style.justifyContent = 'flex-end';
      const doneBtn = document.createElement('button');
      doneBtn.type = 'button';
      doneBtn.className = 'btn-done';
      doneBtn.id = 'btn-userscripts-done';
      doneBtn.addEventListener('click', () => {
        window.settingsApi?.closeWindow?.();
      });
      footer.appendChild(doneBtn);

      pane.appendChild(title);
      pane.appendChild(desc);
      pane.appendChild(listEl);
      pane.appendChild(footer);

      const aboutPane = document.getElementById('pane-about');
      if (aboutPane && aboutPane.parentNode === modalBody) {
        modalBody.insertBefore(pane, aboutPane);
      } else {
        modalBody.appendChild(pane);
      }
    }

    return {navBtn, pane};
  }

  function renderStatusNotice() {
    const box = document.getElementById('userscripts-status-notice');
    if (!box) return;
    while (box.firstChild) box.removeChild(box.firstChild);
    if (!statusNotice || !statusNotice.text) {
      box.className = '';
      box.style.display = 'none';
      return;
    }
    if (statusNotice.isError) {
      box.className = 'inline-warning';
      box.style.display = 'flex';
      const span = document.createElement('span');
      span.textContent = statusNotice.text;
      box.appendChild(span);
    } else {
      box.className = 'setting-sublabel';
      box.style.display = 'block';
      box.textContent = statusNotice.text;
    }
  }

  function statusBadgeMeta(state, runtimeStatus) {
    switch (runtimeStatus) {
      case 'active':
        return {cls: 'userscript-badge userscript-badge-active', label: msg(state, 'status_active')};
      case 'error':
        return {cls: 'userscript-badge userscript-badge-error', label: msg(state, 'status_error')};
      case 'disabled':
        return {cls: 'userscript-badge userscript-badge-disabled', label: msg(state, 'status_disabled')};
      default:
        return {cls: 'userscript-badge userscript-badge-idle', label: msg(state, 'status_idle')};
    }
  }

  function render(state) {
    if (!state || typeof state !== 'object') return;
    lastState = state;
    if (!ensureDomStructure()) return;

    const tabLabel = document.getElementById('label-tab-userscripts');
    if (tabLabel) tabLabel.textContent = msg(state, 'tab_label');

    const titlePane = document.getElementById('title-pane-userscripts');
    if (titlePane) titlePane.textContent = msg(state, 'tab_title');

    const descPane = document.getElementById('desc-pane-userscripts');
    if (descPane) descPane.textContent = msg(state, 'tab_desc');

    const masterLabel = document.getElementById('label-userscripts-enabled');
    if (masterLabel) masterLabel.textContent = msg(state, 'master_label');

    const masterDesc = document.getElementById('desc-userscripts-enabled');
    if (masterDesc) masterDesc.textContent = msg(state, 'master_desc');

    const envWarn = document.getElementById('userscripts-env-forced-warning');
    const envWarnText = document.getElementById('text-userscripts-env-forced');
    if (envWarn && envWarnText) {
      if (state.envForced) {
        envWarnText.textContent = msg(state, 'master_env_forced');
        envWarn.style.display = 'flex';
      } else {
        envWarn.style.display = 'none';
      }
    }

    const masterEnabled = state.enabled === true;
    const masterChk = document.getElementById('toggle-userscripts-enabled');
    if (masterChk) {
      masterChk.checked = masterEnabled;
      masterChk.disabled = state.envForced === true;
    }

    const autoItem = document.getElementById('userscripts-autoreload-item');
    if (autoItem) autoItem.style.opacity = masterEnabled ? '1' : '0.55';
    const autoLabel = document.getElementById('label-userscripts-autoreload');
    if (autoLabel) autoLabel.textContent = msg(state, 'auto_reload_label');
    const autoDesc = document.getElementById('desc-userscripts-autoreload');
    if (autoDesc) autoDesc.textContent = msg(state, 'auto_reload_desc');
    const autoChk = document.getElementById('toggle-userscripts-autoreload');
    if (autoChk) {
      autoChk.checked = state.autoReload !== false;
      autoChk.disabled = !masterEnabled;
    }

    const folderLabel = document.getElementById('label-userscripts-folder');
    if (folderLabel) folderLabel.textContent = msg(state, 'list_title');

    const folderDesc = document.getElementById('desc-userscripts-folder');
    if (folderDesc) {
      const fullDir = typeof state.dir === 'string' ? state.dir : '';
      folderDesc.textContent = formatDisplayDir(fullDir);
      folderDesc.title = fullDir;
    }

    const btnOpen = document.getElementById('btn-open-userscripts-folder');
    if (btnOpen) btnOpen.textContent = msg(state, 'btn_open_folder');

    const btnReload = document.getElementById('btn-reload-userscripts');
    if (btnReload) btnReload.textContent = msg(state, 'btn_reload');

    const btnDone = document.getElementById('btn-userscripts-done');
    if (btnDone) {
      const existingDone = document.querySelector('#pane-general .btn-done');
      btnDone.textContent = (existingDone && existingDone.textContent) || msg(state, 'btn_done');
    }

    renderStatusNotice();

    const listContainer = document.getElementById('userscripts-list');
    if (!listContainer) return;
    while (listContainer.firstChild) listContainer.removeChild(listContainer.firstChild);

    const scripts = Array.isArray(state.scripts) ? state.scripts : [];
    const presentFiles = new Set(scripts.map(s => s.filename));
    for (const cachedFile of [...expandedPreviews.keys()]) {
      if (!presentFiles.has(cachedFile)) expandedPreviews.delete(cachedFile);
    }

    if (scripts.length === 0) {
      const empty = document.createElement('div');
      empty.className = 'connected-folders-empty';
      empty.textContent = msg(state, 'empty_list');
      listContainer.appendChild(empty);
      return;
    }

    for (const script of scripts) {
      const entry = document.createElement('div');
      entry.className = 'userscript-entry';

      const row = document.createElement('div');
      row.className = 'connected-folder-row userscript-row';
      row.style.opacity = masterEnabled ? '1' : '0.55';

      const info = document.createElement('div');
      info.className = 'connected-folder-info';

      const titleLine = document.createElement('div');
      titleLine.className = 'userscript-title-line';

      const nameEl = document.createElement('span');
      nameEl.className = 'connected-folder-name';
      nameEl.textContent = script.name || script.filename;
      titleLine.appendChild(nameEl);

      const badgeMeta = statusBadgeMeta(state, script.runtimeStatus);
      const statusBadge = document.createElement('span');
      statusBadge.className = badgeMeta.cls;
      statusBadge.textContent = badgeMeta.label;
      titleLine.appendChild(statusBadge);

      if (script.target === 'main' || script.target === 'minichat') {
        const targetBadge = document.createElement('span');
        targetBadge.className = 'userscript-badge userscript-badge-target';
        targetBadge.textContent = script.target === 'main' ? msg(state, 'target_main') : msg(state, 'target_minichat');
        titleLine.appendChild(targetBadge);
      }

      info.appendChild(titleLine);

      const sizeText = formatSize(script.size);
      const fileInfo = sizeText ? `${script.filename} (${sizeText})` : script.filename;
      const metaText = script.description ? `${fileInfo} — ${script.description}` : fileInfo;
      const metaEl = document.createElement('div');
      metaEl.className = 'connected-folder-path';
      metaEl.textContent = metaText;
      metaEl.title = metaText;
      info.appendChild(metaEl);

      if (script.lastError) {
        const errBox = document.createElement('div');
        errBox.className = 'inline-warning';
        const errSpan = document.createElement('span');
        errSpan.textContent = `${msg(state, 'error_prefix')}${script.lastError}`;
        errBox.appendChild(errSpan);
        info.appendChild(errBox);
      }

      const actions = document.createElement('div');
      actions.className = 'userscript-row-actions';

      const isExpanded = expandedPreviews.has(script.filename);
      const btnView = document.createElement('button');
      btnView.type = 'button';
      btnView.className = 'btn-action btn-primary';
      btnView.textContent = isExpanded ? msg(state, 'btn_hide') : msg(state, 'btn_view');
      btnView.addEventListener('click', async () => {
        if (expandedPreviews.has(script.filename)) {
          expandedPreviews.delete(script.filename);
          render(lastState);
          return;
        }
        const api = window.settingsApi;
        if (!api || typeof api.readUserscript !== 'function') return;
        btnView.disabled = true;
        try {
          const res = await api.readUserscript(script.filename);
          if (res && res.ok) {
            expandedPreviews.set(script.filename, String(res.content || ''));
            statusNotice = null;
            render(lastState);
          } else {
            const errMsg = (res && res.error) || 'unknown';
            statusNotice = {text: msg(lastState, 'read_failed').replace('$1', String(errMsg)), isError: true};
            renderStatusNotice();
          }
        } catch (err) {
          statusNotice = {
            text: msg(lastState, 'read_failed').replace('$1', err && err.message ? String(err.message) : String(err)),
            isError: true,
          };
          renderStatusNotice();
        } finally {
          btnView.disabled = false;
        }
      });

      const btnOpenFile = document.createElement('button');
      btnOpenFile.type = 'button';
      btnOpenFile.className = 'btn-action btn-primary';
      btnOpenFile.textContent = msg(state, 'btn_open_file');
      btnOpenFile.addEventListener('click', async () => {
        const api = window.settingsApi;
        if (!api || typeof api.openUserscriptFile !== 'function') return;
        btnOpenFile.disabled = true;
        try {
          const res = await api.openUserscriptFile(script.filename);
          if (res && res.ok === false && res.error) {
            statusNotice = {text: msg(lastState, 'open_file_failed').replace('$1', String(res.error)), isError: true};
            renderStatusNotice();
          }
        } catch (err) {
          statusNotice = {
            text: msg(lastState, 'open_file_failed').replace('$1', err && err.message ? String(err.message) : String(err)),
            isError: true,
          };
          renderStatusNotice();
        } finally {
          btnOpenFile.disabled = false;
        }
      });

      const btnDelete = document.createElement('button');
      btnDelete.type = 'button';
      btnDelete.className = 'btn-action btn-danger';
      btnDelete.textContent = pendingDeletes.has(script.filename) ? msg(state, 'btn_confirm_delete') : msg(state, 'btn_delete');
      btnDelete.addEventListener('click', async () => {
        if (!pendingDeletes.has(script.filename)) {
          const timer = setTimeout(() => {
            pendingDeletes.delete(script.filename);
            if (btnDelete.isConnected) {
              btnDelete.textContent = msg(lastState, 'btn_delete');
            }
          }, 3000);
          pendingDeletes.set(script.filename, timer);
          btnDelete.textContent = msg(lastState, 'btn_confirm_delete');
          return;
        }
        clearPendingDelete(script.filename);
        const api = window.settingsApi;
        if (!api || typeof api.deleteUserscript !== 'function') return;
        btnDelete.disabled = true;
        try {
          const next = await api.deleteUserscript(script.filename);
          if (next && typeof next === 'object') {
            expandedPreviews.delete(script.filename);
            if (next.ok === false && next.error) {
              statusNotice = {text: msg(lastState, 'delete_failed').replace('$1', String(next.error)), isError: true};
            } else {
              statusNotice = null;
            }
            render(next);
          }
        } catch (err) {
          statusNotice = {
            text: msg(lastState, 'delete_failed').replace('$1', err && err.message ? String(err.message) : String(err)),
            isError: true,
          };
          renderStatusNotice();
        } finally {
          btnDelete.disabled = false;
        }
      });

      const sw = createSwitch(null, script.enabled === true, !masterEnabled, async function () {
        const api = window.settingsApi;
        if (!api || typeof api.setUserscriptsConfig !== 'function') return;
        this.disabled = true;
        statusNotice = null;
        try {
          const next = await api.setUserscriptsConfig({
            toggleScript: {
              filename: script.filename,
              enabled: this.checked,
            },
          });
          if (next && typeof next === 'object') {
            if (next.ok === false && next.error) {
              statusNotice = {text: String(next.error), isError: true};
            }
            render(next);
          }
        } catch (err) {
          statusNotice = {text: err && err.message ? String(err.message) : String(err), isError: true};
          render(lastState);
        }
      });

      actions.appendChild(btnView);
      actions.appendChild(btnOpenFile);
      actions.appendChild(btnDelete);
      actions.appendChild(sw.label);

      row.appendChild(info);
      row.appendChild(actions);
      entry.appendChild(row);

      if (isExpanded) {
        const pre = document.createElement('pre');
        pre.className = 'userscript-preview';
        pre.textContent = expandedPreviews.get(script.filename) || '';
        entry.appendChild(pre);
      }

      listContainer.appendChild(entry);
    }
  }

  async function refresh() {
    const api = window.settingsApi;
    if (!api || typeof api.getUserscripts !== 'function') return;
    const seq = ++refreshSeq;
    try {
      const state = await api.getUserscripts();
      if (seq !== refreshSeq) return;
      if (state && typeof state === 'object') {
        render(state);
      }
    } catch {}
  }

  function init() {
    ensureDomStructure();
    if (window.settingsApi && typeof window.settingsApi.onOpened === 'function') {
      window.settingsApi.onOpened(() => {
        statusNotice = null;
        refresh();
      });
    }
    refresh();
  }

  if (document.readyState === 'loading') {
    document.addEventListener('DOMContentLoaded', init);
  } else {
    init();
  }
})();
