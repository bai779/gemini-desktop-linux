// SPDX-License-Identifier: MIT
(() => {
  'use strict';

  const FALLBACK_MESSAGES = {
    section_title: 'Custom scripts',
    master_label: 'Enable custom userscripts',
    master_desc: 'Inject local .js files into Gemini pages. Only enable scripts you trust.',
    master_env_forced: 'Forced on by GEMINI_ENABLE_USERSCRIPTS environment variable.',
    list_title: 'Userscripts folder',
    btn_open_folder: 'Open folder',
    btn_reload: 'Reload',
    empty_list: 'No .js scripts found. Drop .js files into the folder and click Reload.',
    target_main: 'main',
    target_minichat: 'minichat',
    error_prefix: 'Error: ',
    reload_done: 'Reloaded ($1 view(s)).',
    open_folder_failed: 'Failed to open folder: $1',
  };

  let refreshSeq = 0;
  let lastState = null;
  let statusNotice = null; // {text: string, isError: boolean} | null

  function msg(state, key) {
    return (state && state.messages && state.messages[key]) || FALLBACK_MESSAGES[key] || key;
  }

  function formatDisplayDir(fullDir) {
    if (typeof fullDir !== 'string' || !fullDir) return '';
    return fullDir.replace(/^\/home\/[^/]+(?=\/|$)/, '~');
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

  function ensureDomStructure() {
    const listEl = document.querySelector('#pane-general .settings-list');
    if (!listEl) return null;

    let header = document.getElementById('userscripts-section-header');
    if (!header) {
      header = document.createElement('div');
      header.className = 'settings-section-header';
      header.id = 'userscripts-section-header';
      listEl.appendChild(header);
    }

    let masterItem = document.getElementById('userscripts-enabled-item');
    if (!masterItem) {
      masterItem = document.createElement('div');
      masterItem.className = 'setting-item';
      masterItem.id = 'userscripts-enabled-item';

      const textBox = document.createElement('div');
      textBox.className = 'setting-text';

      const lbl = document.createElement('div');
      lbl.className = 'setting-label';
      lbl.id = 'label-userscripts-enabled';

      const sub = document.createElement('div');
      sub.className = 'setting-sublabel';
      sub.id = 'desc-userscripts-enabled';

      const envWarn = document.createElement('div');
      envWarn.className = 'inline-warning';
      envWarn.id = 'userscripts-env-forced-warning';
      envWarn.style.display = 'none';
      const envWarnSpan = document.createElement('span');
      envWarnSpan.id = 'text-userscripts-env-forced';
      envWarn.appendChild(envWarnSpan);

      textBox.appendChild(lbl);
      textBox.appendChild(sub);
      textBox.appendChild(envWarn);

      const sw = createSwitch('toggle-userscripts-enabled', false, false, async function () {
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
          if (lastState) {
            this.disabled = Boolean(lastState.envForced);
          } else {
            this.disabled = false;
          }
        }
      });

      masterItem.appendChild(textBox);
      masterItem.appendChild(sw.label);
      listEl.appendChild(masterItem);
    }

    let card = document.getElementById('userscripts-list-card');
    if (!card) {
      card = document.createElement('div');
      card.className = 'setting-item connected-folders-card';
      card.id = 'userscripts-list-card';

      const cardHeader = document.createElement('div');
      cardHeader.className = 'connected-folders-header';

      const headerText = document.createElement('div');
      headerText.className = 'setting-text';

      const title = document.createElement('div');
      title.className = 'setting-label';
      title.id = 'label-userscripts-folder';

      const dirSub = document.createElement('div');
      dirSub.className = 'setting-sublabel';
      dirSub.id = 'desc-userscripts-folder';
      dirSub.style.wordBreak = 'break-all';

      headerText.appendChild(title);
      headerText.appendChild(dirSub);

      const btnGroup = document.createElement('div');
      btnGroup.style.display = 'flex';
      btnGroup.style.alignItems = 'center';
      btnGroup.style.gap = '8px';
      btnGroup.style.flexShrink = '0';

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
            const tmpl = msg(lastState, 'open_folder_failed');
            statusNotice = {text: tmpl.replace('$1', String(res.error)), isError: true};
            renderStatusNotice();
          } else {
            statusNotice = null;
            renderStatusNotice();
          }
        } catch (err) {
          const tmpl = msg(lastState, 'open_folder_failed');
          statusNotice = {text: tmpl.replace('$1', err && err.message ? String(err.message) : String(err)), isError: true};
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
    }

    return {header, masterItem, card};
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

  function render(state) {
    if (!state || typeof state !== 'object') return;
    lastState = state;
    if (!ensureDomStructure()) return;

    const header = document.getElementById('userscripts-section-header');
    if (header) header.textContent = msg(state, 'section_title');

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

    const masterChk = document.getElementById('toggle-userscripts-enabled');
    if (masterChk) {
      masterChk.checked = state.enabled === true;
      masterChk.disabled = state.envForced === true;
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

    renderStatusNotice();

    const listContainer = document.getElementById('userscripts-list');
    if (!listContainer) return;
    while (listContainer.firstChild) listContainer.removeChild(listContainer.firstChild);

    const scripts = Array.isArray(state.scripts) ? state.scripts : [];
    const masterEnabled = state.enabled === true;

    if (scripts.length === 0) {
      const empty = document.createElement('div');
      empty.className = 'connected-folders-empty';
      empty.textContent = msg(state, 'empty_list');
      listContainer.appendChild(empty);
      return;
    }

    for (const script of scripts) {
      const row = document.createElement('div');
      row.className = 'connected-folder-row';
      row.style.opacity = masterEnabled ? '1' : '0.55';

      const info = document.createElement('div');
      info.className = 'connected-folder-info';

      const nameEl = document.createElement('div');
      nameEl.className = 'connected-folder-name';
      let displayName = script.name || script.filename;
      if (script.target === 'main') {
        displayName += ` [${msg(state, 'target_main')}]`;
      } else if (script.target === 'minichat') {
        displayName += ` [${msg(state, 'target_minichat')}]`;
      }
      nameEl.textContent = displayName;
      info.appendChild(nameEl);

      const metaParts = [script.filename];
      if (script.description) {
        metaParts.push(script.description);
      }
      const metaEl = document.createElement('div');
      metaEl.className = 'connected-folder-path';
      metaEl.textContent = metaParts.join(' — ');
      metaEl.title = metaParts.join(' — ');
      info.appendChild(metaEl);

      if (script.lastError) {
        const errBox = document.createElement('div');
        errBox.className = 'inline-warning';
        const errSpan = document.createElement('span');
        errSpan.textContent = `${msg(state, 'error_prefix')}${script.lastError}`;
        errBox.appendChild(errSpan);
        info.appendChild(errBox);
      }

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

      row.appendChild(info);
      row.appendChild(sw.label);
      listContainer.appendChild(row);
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
