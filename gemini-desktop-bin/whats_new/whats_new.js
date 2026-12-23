// SPDX-License-Identifier: MIT
(() => {
  'use strict';

  let payload = null;
  let activeTab = 'whats-new';

  function clearEl(el) {
    while (el.firstChild) el.removeChild(el.firstChild);
  }

  function makeEl(tag, className, text) {
    const el = document.createElement(tag);
    if (className) el.className = className;
    if (text !== undefined && text !== null) el.textContent = text;
    return el;
  }

  function makeItemCard(item, labels, showDefault) {
    const card = makeEl('div', 'item-card');
    const content = makeEl('div', 'item-content');
    content.appendChild(makeEl('div', 'item-title', item.title));
    if (item.desc) {
      content.appendChild(makeEl('div', 'item-desc', item.desc));
    }
    const meta = makeEl('div', 'item-meta');
    if (item.location) {
      meta.appendChild(makeEl('span', 'meta-pill', `${labels.location_prefix}${item.location}`));
    }
    if (showDefault && item.defaultState) {
      meta.appendChild(makeEl('span', 'meta-pill meta-pill-subtle', `${labels.default_badge}${item.defaultState}`));
    }
    if (meta.childNodes.length > 0) content.appendChild(meta);
    card.appendChild(content);

    if (item.target && item.target.tab) {
      const btn = makeEl('button', 'btn-jump', labels.btn_open_setting);
      btn.type = 'button';
      btn.addEventListener('click', () => {
        window.whatsNewApi?.navigateToSetting?.(item.target);
      });
      card.appendChild(btn);
    }
    return card;
  }

  function renderWhatsNew(body, data) {
    const rel = data.currentRelease;
    const labels = data.labels;
    if (!rel) {
      body.appendChild(makeEl('div', 'release-summary', labels.empty_highlights));
      return;
    }
    if (rel.summary) {
      body.appendChild(makeEl('div', 'release-summary', rel.summary));
    }
    const items = Array.isArray(rel.highlights) ? rel.highlights : [];
    if (items.length === 0) {
      body.appendChild(makeEl('div', 'release-summary', labels.empty_highlights));
    } else {
      for (const item of items) {
        body.appendChild(makeItemCard(item, labels, false));
      }
    }
    const notes = Array.isArray(rel.notes) ? rel.notes : [];
    if (notes.length > 0) {
      const box = makeEl('div', 'notes-box');
      box.appendChild(makeEl('div', 'notes-title', labels.notes_heading));
      const ul = makeEl('ul', 'notes-list');
      for (const note of notes) {
        ul.appendChild(makeEl('li', '', note));
      }
      box.appendChild(ul);
      body.appendChild(box);
    }
  }

  function renderGuide(body, data) {
    const labels = data.labels;
    for (const group of data.guide || []) {
      body.appendChild(makeEl('div', 'section-heading', group.title));
      for (const item of group.items || []) {
        body.appendChild(makeItemCard(item, labels, true));
      }
    }
  }

  function renderChangelog(body, data) {
    const labels = data.labels;
    for (const rel of data.releases || []) {
      const card = makeEl('div', 'changelog-card');
      const head = makeEl('div', 'changelog-head');
      const left = makeEl('div', 'title-row');
      left.appendChild(makeEl('span', 'version-badge', rel.tag || `v${rel.version}`));
      left.appendChild(makeEl('span', 'item-title', rel.title));
      head.appendChild(left);
      if (rel.date) {
        head.appendChild(makeEl('span', 'changelog-date', rel.date));
      }
      card.appendChild(head);
      if (rel.summary) {
        card.appendChild(makeEl('div', 'item-desc', rel.summary));
      }
      for (const item of rel.highlights || []) {
        const line = makeEl('div', 'item-desc', `• ${item.title}${item.location ? ` (${item.location})` : ''}`);
        card.appendChild(line);
      }
      body.appendChild(card);
    }
    if ((data.releases || []).length === 0) {
      body.appendChild(makeEl('div', 'release-summary', labels.empty_highlights));
    }
  }

  function setTab(tab) {
    activeTab = tab;
    const map = {
      'whats-new': document.getElementById('tab-whats-new'),
      guide: document.getElementById('tab-guide'),
      changelog: document.getElementById('tab-changelog'),
    };
    for (const [key, btn] of Object.entries(map)) {
      if (!btn) continue;
      const isActive = key === tab;
      btn.classList.toggle('active', isActive);
      btn.setAttribute('aria-selected', isActive ? 'true' : 'false');
    }
    const body = document.getElementById('dialog-body');
    if (!body || !payload) return;
    clearEl(body);
    body.scrollTop = 0;
    if (tab === 'guide') renderGuide(body, payload);
    else if (tab === 'changelog') renderChangelog(body, payload);
    else renderWhatsNew(body, payload);
  }

  function renderHeader(data) {
    const labels = data.labels;
    const titleEl = document.getElementById('dialog-title');
    if (titleEl) {
      if (data.mode === 'welcome') titleEl.textContent = labels.dialog_title_welcome;
      else if (data.mode === 'upgrade') titleEl.textContent = labels.dialog_title_upgrade;
      else titleEl.textContent = labels.dialog_title_manual;
    }
    const badge = document.getElementById('version-badge');
    if (badge) badge.textContent = `v${data.version}`;
    const sub = document.getElementById('dialog-subtitle');
    if (sub && data.currentRelease) {
      const datePart = data.currentRelease.date ? `${labels.version_date_sep}${data.currentRelease.date}` : '';
      sub.textContent = `${data.currentRelease.title}${datePart}`;
    }
    const tabWN = document.getElementById('tab-whats-new');
    const tabGuide = document.getElementById('tab-guide');
    const tabLog = document.getElementById('tab-changelog');
    if (tabWN) tabWN.textContent = labels.tab_whats_new;
    if (tabGuide) tabGuide.textContent = labels.tab_guide;
    if (tabLog) tabLog.textContent = labels.tab_changelog;
    const btnClose = document.getElementById('btn-close');
    if (btnClose) btnClose.setAttribute('aria-label', labels.btn_close);
    const btnReleases = document.getElementById('btn-releases');
    if (btnReleases) btnReleases.textContent = labels.btn_releases;
    const btnGotIt = document.getElementById('btn-got-it');
    if (btnGotIt) btnGotIt.textContent = labels.btn_got_it;
  }

  function closeDialog() {
    window.whatsNewApi?.close?.();
  }

  async function init() {
    document.getElementById('btn-close')?.addEventListener('click', closeDialog);
    document.getElementById('btn-got-it')?.addEventListener('click', closeDialog);
    document.getElementById('backdrop')?.addEventListener('click', ev => {
      if (ev.target === ev.currentTarget) closeDialog();
    });
    document.getElementById('btn-releases')?.addEventListener('click', () => {
      if (payload?.releasesUrl) window.whatsNewApi?.openExternal?.(payload.releasesUrl);
    });
    document.getElementById('tab-whats-new')?.addEventListener('click', () => setTab('whats-new'));
    document.getElementById('tab-guide')?.addEventListener('click', () => setTab('guide'));
    document.getElementById('tab-changelog')?.addEventListener('click', () => setTab('changelog'));
    document.addEventListener('keydown', ev => {
      if (ev.key === 'Escape') {
        ev.preventDefault();
        closeDialog();
      }
    });

    try {
      payload = await window.whatsNewApi?.getData?.();
    } catch {
      payload = null;
    }
    if (!payload) return;
    renderHeader(payload);
    setTab(payload.mode === 'welcome' ? 'guide' : 'whats-new');
    document.getElementById('btn-got-it')?.focus?.();
  }

  if (document.readyState === 'loading') {
    document.addEventListener('DOMContentLoaded', init);
  } else {
    init();
  }
})();
