// SPDX-License-Identifier: MIT
(() => {
  'use strict';

  const FALLBACK_MESSAGES = {
    tab_label: 'Scripts',
    tab_title: 'Scripts',
    tab_desc: 'Manage built-in and custom userscripts, plus developer debugging options.',
    section_title: 'Custom scripts',
    master_label: 'Enable custom userscripts',
    master_desc: 'Inject enabled scripts into Gemini pages. Only enable custom scripts you trust.',
    master_env_forced: 'Forced on by GEMINI_ENABLE_USERSCRIPTS environment variable.',
    auto_reload_label: 'Auto-reload on file changes',
    auto_reload_desc: 'Watch the scripts folder and reload matching pages automatically when .js files change.',
    builtin_title: 'Built-in scripts',
    builtin_desc: 'Bundled scripts included with Gemini Desktop. Disabled by default; enable as needed.',
    builtin_badge: 'Built-in',
    builtin_empty: 'No built-in scripts found.',
    list_title: 'Custom userscripts',
    btn_open_folder: 'Open folder',
    btn_reload: 'Reload',
    btn_view: 'View',
    btn_hide: 'Hide',
    btn_open_file: 'Open',
    btn_delete: 'Delete',
    btn_confirm_delete: 'Confirm delete?',
    btn_copy: 'Copy',
    btn_copied: 'Copied',
    btn_done: 'Done',
    empty_list: 'No custom .js scripts found. Drop .js files into the folder and click Reload.',
    target_main: 'main',
    target_minichat: 'minichat',
    status_active: 'Active',
    status_error: 'Error',
    status_idle: 'Idle',
    status_disabled: 'Disabled',
    devtools_section_title: 'Developer tools',
    devtools_menu_label: 'Show developer tools menu',
    devtools_menu_desc: 'Show "Inspect Element" and "Open DevTools" in the tray and right-click menus (including MiniChat).',
    devtools_env_forced: 'Forced on by GEMINI_SHOW_DEVTOOLS environment variable.',
    cdp_label: 'Enable local CDP debugging (random port)',
    cdp_desc: 'Bind Chrome DevTools Protocol to a random 127.0.0.1 port so AI tools can inspect pages and develop scripts. Takes effect after restarting Gemini.',
    cdp_env_forced: 'Forced on by GEMINI_ENABLE_CDP environment variable.',
    cdp_restart_required: 'Restart Gemini to apply the CDP setting change.',
    cdp_restart_to_enable: 'Restart Gemini to start the local CDP debugging server.',
    cdp_restart_to_disable: 'CDP remains active in this session. Restart Gemini to stop it.',
    cdp_cli_override: 'CDP was started via CLI (--remote-debugging-port). This setting does not stop or change the current port.',
    cdp_active_endpoint: 'Listening on $1',
    cdp_active_pending: 'CDP enabled; waiting for active port...',
    cdp_inactive: 'CDP is currently inactive.',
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
  let copyTimer = null;
  const expandedPreviews = new Map(); // scriptId -> source
  const pendingDeletes = new Map(); // scriptId -> timeoutId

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

  function copyTextToClipboard(text) {
    if (!text) return Promise.resolve(false);
    if (navigator.clipboard && typeof navigator.clipboard.writeText === 'function') {
      return navigator.clipboard.writeText(text).then(() => true).catch(() => fallbackCopy(text));
    }
    return Promise.resolve(fallbackCopy(text));
  }

  function fallbackCopy(text) {
    try {
      const ta = document.createElement('textarea');
      ta.value = text;
      ta.setAttribute('readonly', '');
      ta.style.position = 'fixed';
      ta.style.opacity = '0';
      document.body.appendChild(ta);
      ta.select();
      const ok = document.execCommand('copy');
      ta.remove();
      return ok;
    } catch {
      return false;
    }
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
.userscript-badge-builtin{background:color-mix(in srgb,var(--primary-blue) 12%,transparent);color:var(--primary-blue)}
.userscript-row-actions{display:flex;align-items:center;gap:6px;flex-shrink:0;flex-wrap:wrap}
.userscript-row-actions .btn-action{padding:4px 10px;font-size:11px}
.userscript-preview{background:var(--preview-bg);border:1px solid var(--card-border);border-radius:var(--shape-corner-md);padding:10px 12px;font-family:ui-monospace,SFMono-Regular,Menlo,Consolas,monospace;font-size:11.5px;line-height:1.45;color:var(--text-primary);max-height:240px;overflow:auto;white-space:pre;user-select:text;-webkit-user-select:text}
.userscripts-cdp-endpoint-row{margin-top:6px;display:flex;align-items:center;gap:8px;flex-wrap:wrap}
.userscripts-cdp-endpoint{font-family:ui-monospace,SFMono-Regular,Menlo,Consolas,monospace;font-size:11.5px;padding:3px 8px;border-radius:var(--shape-corner-sm);background:var(--preview-bg);border:1px solid var(--card-border);color:var(--text-primary);user-select:text;-webkit-user-select:text}
.userscripts-cdp-endpoint-row .btn-action{padding:3px 10px;font-size:11px}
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

  function createToggleSettingItem({itemId, labelId, descId, warnId, warnSpanId, switchId, onToggle}) {
    const item = document.createElement('div');
    item.className = 'setting-item';
    item.id = itemId;

    const textBox = document.createElement('div');
    textBox.className = 'setting-text';

    const lbl = document.createElement('div');
    lbl.className = 'setting-label';
    lbl.id = labelId;

    const sub = document.createElement('div');
    sub.className = 'setting-sublabel';
    sub.id = descId;

    textBox.appendChild(lbl);
    textBox.appendChild(sub);

    if (warnId && warnSpanId) {
      const warn = document.createElement('div');
      warn.className = 'inline-warning';
      warn.id = warnId;
      warn.style.display = 'none';
      const warnSpan = document.createElement('span');
      warnSpan.id = warnSpanId;
      warn.appendChild(warnSpan);
      textBox.appendChild(warn);
    }

    const sw = createSwitch(switchId, false, false, onToggle);
    item.appendChild(textBox);
    item.appendChild(sw.label);
    return {item, textBox, input: sw.input};
  }

  async function applyConfigUpdate(patch, checkbox) {
    const api = window.settingsApi;
    if (!api || typeof api.setUserscriptsConfig !== 'function') return;
    if (checkbox) checkbox.disabled = true;
    statusNotice = null;
    try {
      const next = await api.setUserscriptsConfig(patch);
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
  }

  function activateTab() {
    document.querySelectorAll('.tab-content').forEach(el => el.classList.remove('active'));
    document.querySelectorAll('.nav-item').forEach(el => el.classList.remove('active'));
    document.getElementById('pane-userscripts')?.classList.add('active');
    document.getElementById('btn-tab-userscripts')?.classList.add('active');
    refresh();
  }

  function clearPendingDelete(scriptId) {
    const timer = pendingDeletes.get(scriptId);
    if (timer) {
      clearTimeout(timer);
      pendingDeletes.delete(scriptId);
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
      const masterToggle = createToggleSettingItem({
        itemId: 'userscripts-enabled-item',
        labelId: 'label-userscripts-enabled',
        descId: 'desc-userscripts-enabled',
        warnId: 'userscripts-env-forced-warning',
        warnSpanId: 'text-userscripts-env-forced',
        switchId: 'toggle-userscripts-enabled',
        onToggle() {
          applyConfigUpdate({enabled: this.checked}, this);
        },
      });
      listEl.appendChild(masterToggle.item);

      // 2. Auto-reload toggle
      const autoToggle = createToggleSettingItem({
        itemId: 'userscripts-autoreload-item',
        labelId: 'label-userscripts-autoreload',
        descId: 'desc-userscripts-autoreload',
        switchId: 'toggle-userscripts-autoreload',
        onToggle() {
          applyConfigUpdate({autoReload: this.checked}, this);
        },
      });
      listEl.appendChild(autoToggle.item);

      // 3. Built-in scripts card
      const builtinCard = document.createElement('div');
      builtinCard.className = 'setting-item connected-folders-card';
      builtinCard.id = 'userscripts-builtin-card';

      const builtinHeader = document.createElement('div');
      builtinHeader.className = 'connected-folders-header';
      const builtinText = document.createElement('div');
      builtinText.className = 'setting-text';
      const builtinLbl = document.createElement('div');
      builtinLbl.className = 'setting-label';
      builtinLbl.id = 'label-userscripts-builtin';
      const builtinSub = document.createElement('div');
      builtinSub.className = 'setting-sublabel';
      builtinSub.id = 'desc-userscripts-builtin';
      builtinText.appendChild(builtinLbl);
      builtinText.appendChild(builtinSub);
      builtinHeader.appendChild(builtinText);

      const builtinList = document.createElement('div');
      builtinList.className = 'connected-folders-list';
      builtinList.id = 'userscripts-builtin-list';

      builtinCard.appendChild(builtinHeader);
      builtinCard.appendChild(builtinList);
      listEl.appendChild(builtinCard);

      // 4. Custom scripts folder & list card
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

      // 5. Developer tools section
      const devHeader = document.createElement('div');
      devHeader.className = 'settings-section-header';
      devHeader.id = 'userscripts-devtools-header';
      listEl.appendChild(devHeader);

      const devMenuToggle = createToggleSettingItem({
        itemId: 'userscripts-devtools-menu-item',
        labelId: 'label-devtools-menu',
        descId: 'desc-devtools-menu',
        warnId: 'devtools-env-forced-warning',
        warnSpanId: 'text-devtools-env-forced',
        switchId: 'toggle-devtools-menu',
        onToggle() {
          applyConfigUpdate({showDevToolsMenu: this.checked}, this);
        },
      });
      listEl.appendChild(devMenuToggle.item);

      const cdpToggle = createToggleSettingItem({
        itemId: 'userscripts-cdp-item',
        labelId: 'label-cdp-enabled',
        descId: 'desc-cdp-enabled',
        warnId: 'cdp-restart-warning',
        warnSpanId: 'text-cdp-restart-warning',
        switchId: 'toggle-cdp-enabled',
        onToggle() {
          applyConfigUpdate({cdpEnabled: this.checked}, this);
        },
      });

      const cdpCliWarn = document.createElement('div');
      cdpCliWarn.className = 'inline-warning';
      cdpCliWarn.id = 'cdp-cli-override-warning';
      cdpCliWarn.style.display = 'none';
      const cdpCliSpan = document.createElement('span');
      cdpCliSpan.id = 'text-cdp-cli-override';
      cdpCliWarn.appendChild(cdpCliSpan);
      cdpToggle.textBox.appendChild(cdpCliWarn);

      const cdpEnvWarn = document.createElement('div');
      cdpEnvWarn.className = 'inline-warning';
      cdpEnvWarn.id = 'cdp-env-forced-warning';
      cdpEnvWarn.style.display = 'none';
      const cdpEnvSpan = document.createElement('span');
      cdpEnvSpan.id = 'text-cdp-env-forced';
      cdpEnvWarn.appendChild(cdpEnvSpan);
      cdpToggle.textBox.appendChild(cdpEnvWarn);

      const cdpStatusLine = document.createElement('div');
      cdpStatusLine.className = 'setting-sublabel';
      cdpStatusLine.id = 'cdp-status-line';
      cdpToggle.textBox.appendChild(cdpStatusLine);

      const cdpEndpointRow = document.createElement('div');
      cdpEndpointRow.className = 'userscripts-cdp-endpoint-row';
      cdpEndpointRow.id = 'cdp-endpoint-row';
      cdpEndpointRow.style.display = 'none';

      const cdpEndpointEl = document.createElement('code');
      cdpEndpointEl.className = 'userscripts-cdp-endpoint';
      cdpEndpointEl.id = 'cdp-endpoint-value';

      const cdpCopyBtn = document.createElement('button');
      cdpCopyBtn.type = 'button';
      cdpCopyBtn.className = 'btn-action btn-primary';
      cdpCopyBtn.id = 'btn-copy-cdp-endpoint';
      cdpCopyBtn.addEventListener('click', async () => {
        const url = lastState && lastState.cdp && lastState.cdp.url;
        if (!url) return;
        const ok = await copyTextToClipboard(url);
        if (!ok) return;
        if (copyTimer) clearTimeout(copyTimer);
        cdpCopyBtn.textContent = msg(lastState, 'btn_copied');
        copyTimer = setTimeout(() => {
          copyTimer = null;
          if (cdpCopyBtn.isConnected) {
            cdpCopyBtn.textContent = msg(lastState, 'btn_copy');
          }
        }, 1800);
      });

      cdpEndpointRow.appendChild(cdpEndpointEl);
      cdpEndpointRow.appendChild(cdpCopyBtn);
      cdpToggle.textBox.appendChild(cdpEndpointRow);

      listEl.appendChild(cdpToggle.item);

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

  function renderScriptList(container, scripts, state, emptyKey) {
    if (!container) return;
    while (container.firstChild) container.removeChild(container.firstChild);

    if (scripts.length === 0) {
      const empty = document.createElement('div');
      empty.className = 'connected-folders-empty';
      empty.textContent = msg(state, emptyKey);
      container.appendChild(empty);
      return;
    }

    const masterEnabled = state.enabled === true;

    for (const script of scripts) {
      const scriptId = script.id || script.filename;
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

      if (script.builtin) {
        const builtinBadge = document.createElement('span');
        builtinBadge.className = 'userscript-badge userscript-badge-builtin';
        builtinBadge.textContent = msg(state, 'builtin_badge');
        titleLine.appendChild(builtinBadge);
      }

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

      const isExpanded = expandedPreviews.has(scriptId);
      const btnView = document.createElement('button');
      btnView.type = 'button';
      btnView.className = 'btn-action btn-primary';
      btnView.textContent = isExpanded ? msg(state, 'btn_hide') : msg(state, 'btn_view');
      btnView.addEventListener('click', async () => {
        if (expandedPreviews.has(scriptId)) {
          expandedPreviews.delete(scriptId);
          render(lastState);
          return;
        }
        const api = window.settingsApi;
        if (!api || typeof api.readUserscript !== 'function') return;
        btnView.disabled = true;
        try {
          const res = await api.readUserscript(scriptId);
          if (res && res.ok) {
            expandedPreviews.set(scriptId, String(res.content || ''));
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
      actions.appendChild(btnView);

      if (!script.builtin) {
        const btnOpenFile = document.createElement('button');
        btnOpenFile.type = 'button';
        btnOpenFile.className = 'btn-action btn-primary';
        btnOpenFile.textContent = msg(state, 'btn_open_file');
        btnOpenFile.addEventListener('click', async () => {
          const api = window.settingsApi;
          if (!api || typeof api.openUserscriptFile !== 'function') return;
          btnOpenFile.disabled = true;
          try {
            const res = await api.openUserscriptFile(scriptId);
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
        btnDelete.textContent = pendingDeletes.has(scriptId) ? msg(state, 'btn_confirm_delete') : msg(state, 'btn_delete');
        btnDelete.addEventListener('click', async () => {
          if (!pendingDeletes.has(scriptId)) {
            const timer = setTimeout(() => {
              pendingDeletes.delete(scriptId);
              if (btnDelete.isConnected) {
                btnDelete.textContent = msg(lastState, 'btn_delete');
              }
            }, 3000);
            pendingDeletes.set(scriptId, timer);
            btnDelete.textContent = msg(lastState, 'btn_confirm_delete');
            return;
          }
          clearPendingDelete(scriptId);
          const api = window.settingsApi;
          if (!api || typeof api.deleteUserscript !== 'function') return;
          btnDelete.disabled = true;
          try {
            const next = await api.deleteUserscript(scriptId);
            if (next && typeof next === 'object') {
              expandedPreviews.delete(scriptId);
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

        actions.appendChild(btnOpenFile);
        actions.appendChild(btnDelete);
      }

      const sw = createSwitch(null, script.enabled === true, !masterEnabled, function () {
        applyConfigUpdate({
          toggleScript: {
            id: scriptId,
            filename: script.filename,
            enabled: this.checked,
          },
        }, this);
      });
      actions.appendChild(sw.label);

      row.appendChild(info);
      row.appendChild(actions);
      entry.appendChild(row);

      if (isExpanded) {
        const pre = document.createElement('pre');
        pre.className = 'userscript-preview';
        pre.textContent = expandedPreviews.get(scriptId) || '';
        entry.appendChild(pre);
      }

      container.appendChild(entry);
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

    const builtinLbl = document.getElementById('label-userscripts-builtin');
    if (builtinLbl) builtinLbl.textContent = msg(state, 'builtin_title');
    const builtinDesc = document.getElementById('desc-userscripts-builtin');
    if (builtinDesc) builtinDesc.textContent = msg(state, 'builtin_desc');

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

    renderStatusNotice();

    const allScripts = Array.isArray(state.scripts) ? state.scripts : [];
    const presentIds = new Set(allScripts.map(s => s.id || s.filename));
    for (const cachedId of [...expandedPreviews.keys()]) {
      if (!presentIds.has(cachedId)) expandedPreviews.delete(cachedId);
    }

    const builtinScripts = allScripts.filter(s => s.builtin === true);
    const customScripts = allScripts.filter(s => s.builtin !== true);
    renderScriptList(document.getElementById('userscripts-builtin-list'), builtinScripts, state, 'builtin_empty');
    renderScriptList(document.getElementById('userscripts-list'), customScripts, state, 'empty_list');

    // Developer tools section
    const devHeader = document.getElementById('userscripts-devtools-header');
    if (devHeader) devHeader.textContent = msg(state, 'devtools_section_title');

    const devMenuLbl = document.getElementById('label-devtools-menu');
    if (devMenuLbl) devMenuLbl.textContent = msg(state, 'devtools_menu_label');
    const devMenuDesc = document.getElementById('desc-devtools-menu');
    if (devMenuDesc) devMenuDesc.textContent = msg(state, 'devtools_menu_desc');
    const devMenuWarn = document.getElementById('devtools-env-forced-warning');
    const devMenuWarnText = document.getElementById('text-devtools-env-forced');
    if (devMenuWarn && devMenuWarnText) {
      if (state.devToolsEnvForced) {
        devMenuWarnText.textContent = msg(state, 'devtools_env_forced');
        devMenuWarn.style.display = 'flex';
      } else {
        devMenuWarn.style.display = 'none';
      }
    }
    const devMenuChk = document.getElementById('toggle-devtools-menu');
    if (devMenuChk) {
      devMenuChk.checked = state.showDevToolsMenu === true;
      devMenuChk.disabled = state.devToolsEnvForced === true;
    }

    const cdp = state.cdp || {};
    const cdpLbl = document.getElementById('label-cdp-enabled');
    if (cdpLbl) cdpLbl.textContent = msg(state, 'cdp_label');
    const cdpDesc = document.getElementById('desc-cdp-enabled');
    if (cdpDesc) cdpDesc.textContent = msg(state, 'cdp_desc');

    const cdpRestartWarn = document.getElementById('cdp-restart-warning');
    const cdpRestartText = document.getElementById('text-cdp-restart-warning');
    if (cdpRestartWarn && cdpRestartText) {
      if (cdp.restartRequired) {
        const key = cdp.enabled ? 'cdp_restart_to_enable' : 'cdp_restart_to_disable';
        cdpRestartText.textContent = msg(state, key) || msg(state, 'cdp_restart_required');
        cdpRestartWarn.style.display = 'flex';
      } else {
        cdpRestartWarn.style.display = 'none';
      }
    }

    const cdpCliWarn = document.getElementById('cdp-cli-override-warning');
    const cdpCliText = document.getElementById('text-cdp-cli-override');
    if (cdpCliWarn && cdpCliText) {
      if (cdp.source === 'cli') {
        cdpCliText.textContent = msg(state, 'cdp_cli_override');
        cdpCliWarn.style.display = 'flex';
      } else {
        cdpCliWarn.style.display = 'none';
      }
    }

    const cdpEnvWarn = document.getElementById('cdp-env-forced-warning');
    const cdpEnvText = document.getElementById('text-cdp-env-forced');
    if (cdpEnvWarn && cdpEnvText) {
      if (cdp.envForced) {
        cdpEnvText.textContent = msg(state, 'cdp_env_forced');
        cdpEnvWarn.style.display = 'flex';
      } else {
        cdpEnvWarn.style.display = 'none';
      }
    }

    const cdpChk = document.getElementById('toggle-cdp-enabled');
    if (cdpChk) {
      cdpChk.checked = cdp.enabled === true;
      cdpChk.disabled = cdp.envForced === true;
    }

    const cdpStatusLine = document.getElementById('cdp-status-line');
    const cdpEndpointRow = document.getElementById('cdp-endpoint-row');
    const cdpEndpointVal = document.getElementById('cdp-endpoint-value');
    const cdpCopyBtn = document.getElementById('btn-copy-cdp-endpoint');

    if (cdp.active && cdp.url) {
      if (cdpStatusLine) {
        cdpStatusLine.style.display = 'block';
        cdpStatusLine.textContent = msg(state, 'cdp_active_endpoint').replace('$1', cdp.url);
      }
      if (cdpEndpointRow && cdpEndpointVal) {
        cdpEndpointRow.style.display = 'flex';
        cdpEndpointVal.textContent = cdp.url;
        cdpEndpointVal.title = cdp.wsUrl || cdp.url;
      }
      if (cdpCopyBtn && !copyTimer) {
        cdpCopyBtn.textContent = msg(state, 'btn_copy');
      }
    } else if (cdp.active) {
      if (cdpStatusLine) {
        cdpStatusLine.style.display = 'block';
        cdpStatusLine.textContent = msg(state, 'cdp_active_pending');
      }
      if (cdpEndpointRow) cdpEndpointRow.style.display = 'none';
    } else {
      if (cdpStatusLine) {
        cdpStatusLine.style.display = 'block';
        cdpStatusLine.textContent = msg(state, 'cdp_inactive');
      }
      if (cdpEndpointRow) cdpEndpointRow.style.display = 'none';
    }

    const btnDone = document.getElementById('btn-userscripts-done');
    if (btnDone) {
      const existingDone = document.querySelector('#pane-general .btn-done');
      btnDone.textContent = (existingDone && existingDone.textContent) || msg(state, 'btn_done');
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
