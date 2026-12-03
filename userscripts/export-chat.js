// @name Export Conversation
// @name:zh-CN 导出对话
// @name:zh-TW 匯出對話
// @description Export or copy the current Gemini conversation as Markdown, JSON, or plain text
// @description:zh-CN 将当前 Gemini 对话导出或复制为 Markdown、JSON 或纯文本（支持代码块、表格、公式与思考过程）
// @description:zh-TW 將目前 Gemini 對話匯出或複製為 Markdown、JSON 或純文字（支援程式碼區塊、表格、公式與思考過程）
// @target main

const PREFS_KEY = 'gemini-userscript:export-chat:prefs';
const HOST_ID = 'gdu-export-host';
const POPOVER_ID = 'gdu-export-popover';
const TOAST_ID = 'gdu-export-toast';
const SVG_NS = 'http://www.w3.org/2000/svg';

const I18N = {
  btn_title: {
    zh_CN: '导出对话',
    zh_TW: '匯出對話',
    en: 'Export conversation',
  },
  menu_title: {
    zh_CN: '导出对话',
    zh_TW: '匯出對話',
    en: 'Export conversation',
  },
  untitled: {
    zh_CN: '未命名对话',
    zh_TW: '未命名對話',
    en: 'Untitled conversation',
  },
  stats: {
    zh_CN: '$1 轮对话 · $2 条消息',
    zh_TW: '$1 輪對話 · $2 則訊息',
    en: '$1 turns · $2 messages',
  },
  empty_notice: {
    zh_CN: '当前页面暂无可导出的对话',
    zh_TW: '目前頁面尚無可匯出的對話',
    en: 'No conversation found on this page',
  },
  scroll_hint: {
    zh_CN: '长对话如有更早历史未加载，请先滚动到顶部后再导出',
    zh_TW: '長對話若有較早歷史未載入，請先捲動至頂部後再匯出',
    en: 'For long chats, scroll to the top first if older messages are not loaded',
  },
  opt_thoughts: {
    zh_CN: '包含思考过程',
    zh_TW: '包含思考過程',
    en: 'Include thinking process',
  },
  opt_meta: {
    zh_CN: '包含元数据头',
    zh_TW: '包含中繼資料標頭',
    en: 'Include metadata header',
  },
  act_download_md: {
    zh_CN: '下载 Markdown (.md)',
    zh_TW: '下載 Markdown (.md)',
    en: 'Download Markdown (.md)',
  },
  act_copy_md: {
    zh_CN: '复制 Markdown',
    zh_TW: '複製 Markdown',
    en: 'Copy Markdown',
  },
  act_download_json: {
    zh_CN: '下载 JSON (.json)',
    zh_TW: '下載 JSON (.json)',
    en: 'Download JSON (.json)',
  },
  act_download_txt: {
    zh_CN: '下载纯文本 (.txt)',
    zh_TW: '下載純文字 (.txt)',
    en: 'Download Plain Text (.txt)',
  },
  label_user: {
    zh_CN: '用户',
    zh_TW: '使用者',
    en: 'User',
  },
  label_model: {
    zh_CN: 'Gemini',
    zh_TW: 'Gemini',
    en: 'Gemini',
  },
  label_thoughts: {
    zh_CN: '思考过程',
    zh_TW: '思考過程',
    en: 'Thinking process',
  },
  label_attachments: {
    zh_CN: '附件',
    zh_TW: '附件',
    en: 'Attachments',
  },
  meta_exported_at: {
    zh_CN: '导出时间',
    zh_TW: '匯出時間',
    en: 'Exported at',
  },
  meta_source: {
    zh_CN: '来源',
    zh_TW: '來源',
    en: 'Source',
  },
  meta_turns: {
    zh_CN: '轮次',
    zh_TW: '輪次',
    en: 'Turns',
  },
  toast_exported: {
    zh_CN: '已导出 $1',
    zh_TW: '已匯出 $1',
    en: 'Exported $1',
  },
  toast_copied: {
    zh_CN: '已复制 Markdown 到剪贴板',
    zh_TW: '已複製 Markdown 至剪貼簿',
    en: 'Copied Markdown to clipboard',
  },
  toast_copy_failed: {
    zh_CN: '复制失败，请重试',
    zh_TW: '複製失敗，請重試',
    en: 'Failed to copy to clipboard',
  },
  toast_export_failed: {
    zh_CN: '导出失败：$1',
    zh_TW: '匯出失敗：$1',
    en: 'Export failed: $1',
  },
};

function tr(key, ...args) {
  const dict = I18N[key];
  let text = geminiUserscript.t(dict, dict ? dict.en : key);
  for (let i = 0; i < args.length; i++) {
    text = text.replace(`$${i + 1}`, String(args[i]));
  }
  return text;
}

const CSS = `
.gdu-export-host {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  margin-inline-end: 4px;
  vertical-align: middle;
}
.gdu-export-host.gdu-export-floating {
  position: fixed;
  right: 16px;
  top: 64px;
  z-index: 9999;
  margin: 0;
  border-radius: 9999px;
  background: var(--gem-sys-color--surface-container, #f0f4f9);
  border: 1px solid var(--gem-sys-color--outline-variant, #c4c7c5);
  box-shadow: 0 2px 8px rgba(0, 0, 0, 0.16);
}
.gdu-export-btn {
  width: 40px;
  height: 40px;
  padding: 0;
  border: none;
  border-radius: 9999px;
  background: transparent;
  color: var(--gem-sys-color--on-surface, #1f1f1f);
  display: inline-flex;
  align-items: center;
  justify-content: center;
  cursor: pointer;
  transition: background-color 150ms ease;
  outline: none;
}
.gdu-export-btn:hover,
.gdu-export-btn[aria-expanded="true"] {
  background: color-mix(in srgb, var(--gem-sys-color--on-surface, #1f1f1f) 8%, transparent);
}
.gdu-export-btn:focus-visible {
  box-shadow: 0 0 0 2px var(--gem-sys-color--primary, #0b57d0);
}
.gdu-export-btn svg {
  width: 20px;
  height: 20px;
  fill: currentColor;
  pointer-events: none;
}
.gdu-export-popover {
  position: fixed;
  z-index: 10000;
  width: 292px;
  max-width: calc(100vw - 24px);
  padding: 14px;
  border-radius: 16px;
  background: var(--gem-sys-color--surface-container, #f0f4f9);
  color: var(--gem-sys-color--on-surface, #1f1f1f);
  border: 1px solid var(--gem-sys-color--outline-variant, #c4c7c5);
  box-shadow: 0 6px 24px rgba(0, 0, 0, 0.18);
  font-family: inherit;
  font-size: 13px;
  line-height: 1.45;
  box-sizing: border-box;
  display: flex;
  flex-direction: column;
  gap: 10px;
}
.gdu-export-popover * {
  box-sizing: border-box;
}
.gdu-export-head {
  display: flex;
  flex-direction: column;
  gap: 3px;
}
.gdu-export-menu-title {
  font-size: 13px;
  font-weight: 600;
  color: var(--gem-sys-color--on-surface, #1f1f1f);
}
.gdu-export-chat-title {
  font-size: 12.5px;
  font-weight: 500;
  color: var(--gem-sys-color--on-surface, #1f1f1f);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}
.gdu-export-stats {
  font-size: 12px;
  opacity: 0.78;
}
.gdu-export-hint {
  font-size: 11.5px;
  line-height: 1.4;
  padding: 7px 9px;
  border-radius: 10px;
  background: var(--gem-sys-color--surface-container-high, #e9eef6);
  color: var(--gem-sys-color--on-surface, #1f1f1f);
  opacity: 0.9;
}
.gdu-export-options {
  display: flex;
  flex-direction: column;
  gap: 6px;
  padding: 6px 0;
  border-top: 1px solid var(--gem-sys-color--outline-variant, #c4c7c5);
  border-bottom: 1px solid var(--gem-sys-color--outline-variant, #c4c7c5);
}
.gdu-export-check {
  display: flex;
  align-items: center;
  gap: 8px;
  font-size: 12.5px;
  cursor: pointer;
  user-select: none;
}
.gdu-export-check input {
  margin: 0;
  width: 15px;
  height: 15px;
  accent-color: var(--gem-sys-color--primary, #0b57d0);
  cursor: pointer;
}
.gdu-export-actions {
  display: flex;
  flex-direction: column;
  gap: 6px;
}
.gdu-export-action-btn {
  width: 100%;
  padding: 8px 12px;
  border-radius: 9999px;
  border: 1px solid var(--gem-sys-color--outline-variant, #c4c7c5);
  background: var(--gem-sys-color--surface-container-high, #e9eef6);
  color: var(--gem-sys-color--on-surface, #1f1f1f);
  font-family: inherit;
  font-size: 12.5px;
  font-weight: 500;
  text-align: center;
  cursor: pointer;
  transition: filter 120ms ease, opacity 120ms ease;
}
.gdu-export-action-btn:hover:not(:disabled) {
  filter: brightness(0.95);
}
.gdu-export-action-btn.gdu-export-primary {
  background: var(--gem-sys-color--primary, #0b57d0);
  color: var(--gem-sys-color--on-primary, #ffffff);
  border-color: transparent;
}
.gdu-export-action-btn:disabled {
  opacity: 0.45;
  cursor: not-allowed;
}
.gdu-export-toast {
  position: fixed;
  left: 50%;
  bottom: 24px;
  transform: translateX(-50%);
  z-index: 10001;
  padding: 9px 16px;
  border-radius: 9999px;
  background: var(--gem-sys-color--on-surface, #1f1f1f);
  color: var(--gem-sys-color--surface, #ffffff);
  font-family: inherit;
  font-size: 12.5px;
  font-weight: 500;
  box-shadow: 0 4px 16px rgba(0, 0, 0, 0.24);
  pointer-events: none;
  max-width: calc(100vw - 32px);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}
`;

const THOUGHT_SELECTOR = [
  'spark-thinking-steps',
  '.spark-thinking-container',
  'model-thoughts',
  '.thoughts-container',
  '.thoughts-wrapper',
  '.thoughts-content',
  '[data-test-id="thoughts-content"]',
].join(', ');

const NOISE_SELECTOR = [
  'script',
  'style',
  'noscript',
  'button',
  'mat-icon',
  'gem-icon',
  '.cdk-visually-hidden',
  '.sr-only',
  'tts-control',
  'message-actions',
  '.response-container-header',
  '.response-container-footer',
  '.code-block-decoration',
  '.buttons',
  'copy-button',
  THOUGHT_SELECTOR,
  'model-response-disclaimers',
].join(', ');

const THOUGHT_NOISE_SELECTOR = [
  'script',
  'style',
  'noscript',
  'button',
  'mat-icon',
  'gem-icon',
  '.step-marker',
  '.chevron-icon',
  '.cdk-visually-hidden',
  '.sr-only',
  'tts-control',
  'message-actions',
  '.code-block-decoration',
  '.buttons',
  'copy-button',
].join(', ');

function loadPrefs() {
  const defaults = {includeThoughts: true, includeMeta: true};
  try {
    const raw = window.localStorage?.getItem(PREFS_KEY);
    if (!raw) return defaults;
    const parsed = JSON.parse(raw);
    if (parsed && typeof parsed === 'object') {
      return {
        includeThoughts: typeof parsed.includeThoughts === 'boolean' ? parsed.includeThoughts : true,
        includeMeta: typeof parsed.includeMeta === 'boolean' ? parsed.includeMeta : true,
      };
    }
  } catch {}
  return defaults;
}

function savePrefs(prefs) {
  try {
    window.localStorage?.setItem(PREFS_KEY, JSON.stringify({
      includeThoughts: Boolean(prefs.includeThoughts),
      includeMeta: Boolean(prefs.includeMeta),
    }));
  } catch {}
}

function matchesSelector(el, selector) {
  return Boolean(el && el.nodeType === 1 && typeof el.matches === 'function' && el.matches(selector));
}

function closestSelector(el, selector) {
  if (!el || el.nodeType !== 1 || typeof el.closest !== 'function') return null;
  return el.closest(selector);
}

function queryFirst(root, selectors) {
  if (!root || typeof root.querySelector !== 'function') return null;
  for (const sel of selectors) {
    try {
      const hit = root.querySelector(sel);
      if (hit) return hit;
    } catch {}
  }
  return null;
}

function getCleanText(node) {
  if (!node) return '';
  return String(node.textContent || '').replace(/\u00a0/g, ' ');
}

function computeFence(text, minLen = 3) {
  let maxRun = 0;
  const matches = String(text || '').match(/`+/g);
  if (matches) {
    for (const m of matches) {
      if (m.length > maxRun) maxRun = m.length;
    }
  }
  return '`'.repeat(Math.max(minLen, maxRun + 1));
}

function extractMathTex(el) {
  if (!el) return '';
  const dataMath = typeof el.getAttribute === 'function' ? el.getAttribute('data-math') : '';
  if (dataMath && dataMath.trim()) return dataMath.trim();
  const ann = typeof el.querySelector === 'function'
    ? el.querySelector('annotation[encoding="application/x-tex"], annotation')
    : null;
  if (ann && ann.textContent && ann.textContent.trim()) {
    return ann.textContent.trim();
  }
  return getCleanText(el).trim();
}

function extractCodeBlock(el) {
  let lang = '';
  const deco = typeof el.querySelector === 'function'
    ? el.querySelector('.code-block-decoration span, .code-block-decoration')
    : null;
  if (deco) {
    const rawLang = getCleanText(deco).trim().split(/\s+/)[0] || '';
    if (rawLang && !/^(copy|复制|複製)$/i.test(rawLang)) {
      lang = rawLang.toLowerCase();
    }
  }
  const codeEl = typeof el.querySelector === 'function' ? el.querySelector('pre code, code') : null;
  if (!lang && codeEl && typeof codeEl.className === 'string') {
    const m = /language-([A-Za-z0-9_+-]+)/.exec(codeEl.className);
    if (m) lang = m[1].toLowerCase();
  }
  const sourceEl = codeEl || (typeof el.querySelector === 'function' ? el.querySelector('pre') : null) || el;
  let code = getCleanText(sourceEl).replace(/\r\n/g, '\n');
  if (code.endsWith('\n')) code = code.slice(0, -1);
  return {lang, code};
}

function escapeTableCell(text) {
  return String(text || '')
    .trim()
    .replace(/\r?\n+/g, '<br>')
    .replace(/\|/g, '\\|');
}

function tableToMarkdown(el, ctx) {
  const tableEl = (el.tagName && el.tagName.toLowerCase() === 'table')
    ? el
    : (typeof el.querySelector === 'function' ? el.querySelector('table') : null);
  if (!tableEl || typeof tableEl.querySelectorAll !== 'function') return '';
  const rows = [...tableEl.querySelectorAll('tr')];
  if (rows.length === 0) return '';

  const matrix = [];
  for (const row of rows) {
    const cells = [...(row.querySelectorAll ? row.querySelectorAll('th, td') : [])];
    if (cells.length === 0) continue;
    matrix.push(cells.map(cell => {
      const inner = childrenToMarkdown(cell, {...ctx, inTable: true});
      return escapeTableCell(inner);
    }));
  }
  if (matrix.length === 0) return '';

  const colCount = matrix.reduce((max, r) => Math.max(max, r.length), 0);
  if (colCount === 0) return '';

  const padRow = row => {
    const out = row.slice();
    while (out.length < colCount) out.push('');
    return `| ${out.join(' | ')} |`;
  };

  const lines = [padRow(matrix[0]), `| ${Array(colCount).fill('---').join(' | ')} |`];
  for (let i = 1; i < matrix.length; i++) {
    lines.push(padRow(matrix[i]));
  }
  return `\n\n${lines.join('\n')}\n\n`;
}

function listToMarkdown(el, ordered, ctx) {
  const items = [];
  const listDepth = ctx.listDepth || 0;
  const indent = '  '.repeat(listDepth);
  const startAttr = ordered && typeof el.getAttribute === 'function' ? Number(el.getAttribute('start')) : 1;
  let index = Number.isInteger(startAttr) && startAttr > 0 ? startAttr : 1;

  for (const child of el.childNodes || []) {
    if (child.nodeType !== 1 || !child.tagName || child.tagName.toLowerCase() !== 'li') continue;
    const prefix = ordered ? `${index}. ` : '- ';
    index++;
    const raw = childrenToMarkdown(child, {...ctx, listDepth: listDepth + 1}).trim();
    if (!raw) continue;
    const lines = raw.split('\n');
    const first = `${indent}${prefix}${lines[0]}`;
    const rest = lines.slice(1).map(l => (l ? `${indent}  ${l}` : '')).join('\n');
    items.push(rest ? `${first}\n${rest}` : first);
  }
  if (items.length === 0) return '';
  return listDepth === 0 ? `\n\n${items.join('\n')}\n\n` : `\n${items.join('\n')}`;
}

function isSafeHref(href) {
  if (!href || typeof href !== 'string') return false;
  const trimmed = href.trim();
  if (!trimmed || trimmed.startsWith('#') || /^javascript:/i.test(trimmed)) return false;
  return /^(https?:|mailto:|\/)/i.test(trimmed);
}

function isMeaningfulImage(el) {
  const src = typeof el.getAttribute === 'function' ? (el.getAttribute('src') || '').trim() : '';
  if (!src || /^data:image\/svg\+xml/i.test(src)) return false;
  const w = Number(el.getAttribute?.('width') || el.width || 0);
  const h = Number(el.getAttribute?.('height') || el.height || 0);
  if ((w > 0 && w <= 24) || (h > 0 && h <= 24)) return false;
  return true;
}

function childrenToMarkdown(el, ctx) {
  let out = '';
  for (const child of el.childNodes || []) {
    out += nodeToMarkdown(child, ctx);
  }
  return out;
}

function nodeToMarkdown(node, ctx = {}) {
  if (!node) return '';
  if (node.nodeType === 3) {
    return String(node.nodeValue ?? node.textContent ?? '').replace(/\u00a0/g, ' ');
  }
  if (node.nodeType !== 1) return '';

  const noiseSel = ctx.allowThoughts ? THOUGHT_NOISE_SELECTOR : NOISE_SELECTOR;
  if (matchesSelector(node, noiseSel)) return '';

  const tag = String(node.tagName || '').toLowerCase();

  if (matchesSelector(node, '.math-block, .math-inline, .katex-display, .katex, [data-math]')) {
    const tex = extractMathTex(node);
    if (!tex) return '';
    const isBlock = matchesSelector(node, '.math-block, .katex-display') ||
      Boolean(typeof node.querySelector === 'function' && node.querySelector('.katex-display'));
    return isBlock ? `\n\n$$\n${tex}\n$$\n\n` : `$${tex}$`;
  }

  if (tag === 'code-block' || (tag === 'pre' && !closestSelector(node, 'code-block'))) {
    const {lang, code} = extractCodeBlock(node);
    const fence = computeFence(code, 3);
    return `\n\n${fence}${lang}\n${code}\n${fence}\n\n`;
  }

  if (tag === 'table-block' || (tag === 'table' && !closestSelector(node, 'table-block'))) {
    return tableToMarkdown(node, ctx);
  }

  if (/^h[1-6]$/.test(tag)) {
    const level = Number(tag.slice(1));
    const inner = childrenToMarkdown(node, ctx).trim().replace(/\n+/g, ' ');
    return inner ? `\n\n${'#'.repeat(level)} ${inner}\n\n` : '';
  }

  if (tag === 'p') {
    const inner = childrenToMarkdown(node, ctx).trim();
    return inner ? `\n\n${inner}\n\n` : '';
  }

  if (tag === 'br') {
    return ctx.inTable ? '<br>' : '\n';
  }

  if (tag === 'hr') {
    return '\n\n---\n\n';
  }

  if (tag === 'blockquote') {
    const inner = normalizeMarkdown(childrenToMarkdown(node, ctx));
    if (!inner) return '';
    const quoted = inner.split('\n').map(line => (line ? `> ${line}` : '>')).join('\n');
    return `\n\n${quoted}\n\n`;
  }

  if (tag === 'ul') return listToMarkdown(node, false, ctx);
  if (tag === 'ol') return listToMarkdown(node, true, ctx);

  if (tag === 'strong' || tag === 'b') {
    const inner = childrenToMarkdown(node, ctx).trim();
    return inner ? `**${inner}**` : '';
  }

  if (tag === 'em' || tag === 'i') {
    const inner = childrenToMarkdown(node, ctx).trim();
    return inner ? `*${inner}*` : '';
  }

  if (tag === 'del' || tag === 's') {
    const inner = childrenToMarkdown(node, ctx).trim();
    return inner ? `~~${inner}~~` : '';
  }

  if (tag === 'code') {
    const text = getCleanText(node);
    if (!text) return '';
    const fence = computeFence(text, 1);
    const pad = text.startsWith('`') || text.endsWith('`') ? ' ' : '';
    return `${fence}${pad}${text}${pad}${fence}`;
  }

  if (tag === 'a') {
    const href = typeof node.getAttribute === 'function' ? node.getAttribute('href') : '';
    const text = childrenToMarkdown(node, ctx).trim().replace(/\s+/g, ' ');
    if (isSafeHref(href)) {
      return `[${text || href}](${href})`;
    }
    return text;
  }

  if (tag === 'img') {
    if (!isMeaningfulImage(node)) return '';
    const src = node.getAttribute('src') || '';
    const alt = (node.getAttribute('alt') || 'image').replace(/[\[\]]/g, '');
    return `![${alt}](${src})`;
  }

  return childrenToMarkdown(node, ctx);
}

function normalizeMarkdown(raw) {
  return String(raw || '')
    .replace(/\r\n/g, '\n')
    .replace(/[ \t]+\n/g, '\n')
    .replace(/\n{3,}/g, '\n\n')
    .trim();
}

function stripLeadingUserPrefix(text) {
  return String(text || '').replace(/^(You said|你说|你說)\s*[:：]?\s*\n?/i, '').trim();
}

function extractUserMessage(el) {
  const lines = typeof el.querySelectorAll === 'function' ? [...el.querySelectorAll('.query-text-line')] : [];
  let text = '';
  if (lines.length > 0) {
    text = lines.map(l => getCleanText(l).trimEnd()).join('\n').trim();
  } else {
    const qt = typeof el.querySelector === 'function' ? el.querySelector('.query-text') : null;
    if (qt) {
      text = normalizeMarkdown(nodeToMarkdown(qt));
    } else {
      text = normalizeMarkdown(nodeToMarkdown(el));
    }
  }
  text = stripLeadingUserPrefix(text);

  const attachments = [];
  const seenAtt = new Set();
  if (typeof el.querySelectorAll === 'function') {
    const fileEls = el.querySelectorAll('[data-test-id="file-name"], .file-name, .uploader-file-preview-container .file-title');
    for (const f of fileEls) {
      const name = getCleanText(f).trim();
      if (name && !seenAtt.has(name)) {
        seenAtt.add(name);
        attachments.push(name);
      }
    }
    const imgs = el.querySelectorAll('img');
    for (const img of imgs) {
      if (!isMeaningfulImage(img)) continue;
      const label = (img.getAttribute?.('alt') || '').trim() || 'image';
      if (!seenAtt.has(label)) {
        seenAtt.add(label);
        attachments.push(label);
      }
    }
  }

  return {
    role: 'user',
    markdown: text,
    text,
    thoughts: '',
    attachments,
  };
}

function collectNonNested(root, selector, excludeSelector) {
  if (!root || typeof root.querySelectorAll !== 'function') return [];
  const all = [...root.querySelectorAll(selector)];
  return all.filter(el => {
    if (excludeSelector && closestSelector(el, excludeSelector)) return false;
    let p = el.parentElement;
    while (p && p !== root) {
      if (matchesSelector(p, selector)) return false;
      p = p.parentElement;
    }
    return true;
  });
}

function extractSparkThinking(el) {
  const parts = [];
  const headerEl = typeof el.querySelector === 'function' ? el.querySelector('.thinking-header') : null;
  if (headerEl) {
    const headerText = normalizeMarkdown(nodeToMarkdown(headerEl, {allowThoughts: true})).replace(/\s+/g, ' ').trim();
    if (headerText) parts.push(`**${headerText}**`);
  }

  const rows = typeof el.querySelectorAll === 'function' ? [...el.querySelectorAll('.step-row')] : [];
  if (rows.length > 0) {
    const lines = [];
    for (const row of rows) {
      const textParts = [];
      const stepTextEl = typeof row.querySelector === 'function' ? row.querySelector('.step-text') : null;
      const subagentEl = typeof row.querySelector === 'function' ? row.querySelector('.subagent-description') : null;
      if (stepTextEl) {
        const s = normalizeMarkdown(nodeToMarkdown(stepTextEl, {allowThoughts: true})).replace(/\s+/g, ' ').trim();
        if (s) textParts.push(s);
      }
      if (subagentEl) {
        const sub = normalizeMarkdown(nodeToMarkdown(subagentEl, {allowThoughts: true})).replace(/\s+/g, ' ').trim();
        if (sub) textParts.push(sub);
      }
      if (textParts.length === 0) {
        const fallback = normalizeMarkdown(nodeToMarkdown(row, {allowThoughts: true})).replace(/\s+/g, ' ').trim();
        if (fallback) textParts.push(fallback);
      }
      const line = textParts.join(' — ').trim();
      if (line) lines.push(`- ${line}`);
    }
    if (lines.length > 0) parts.push(lines.join('\n'));
  } else if (typeof el.querySelector === 'function') {
    const inner = el.querySelector('.markdown, message-content');
    if (inner) {
      const md = normalizeMarkdown(nodeToMarkdown(inner, {allowThoughts: true}));
      if (md) parts.push(md);
    }
  }

  return parts.join('\n\n').trim();
}

function extractModelMessage(el) {
  const thoughtParts = [];
  const thoughtEls = collectNonNested(el, THOUGHT_SELECTOR);
  for (const tEl of thoughtEls) {
    if (matchesSelector(tEl, 'spark-thinking-steps, .spark-thinking-container')) {
      const sparkMd = extractSparkThinking(tEl);
      if (sparkMd) thoughtParts.push(sparkMd);
      continue;
    }
    const innerTarget = (typeof tEl.querySelector === 'function' &&
      tEl.querySelector('.thoughts-content, .markdown, message-content')) || tEl;
    const md = normalizeMarkdown(nodeToMarkdown(innerTarget, {allowThoughts: true}));
    if (md) thoughtParts.push(md);
  }
  const thoughts = thoughtParts.join('\n\n').trim();

  let bodyEls = collectNonNested(el, 'message-content .markdown', THOUGHT_SELECTOR);
  if (bodyEls.length === 0) {
    bodyEls = collectNonNested(el, 'message-content', THOUGHT_SELECTOR);
  }
  if (bodyEls.length === 0) {
    bodyEls = collectNonNested(el, '.response-container-content .markdown', THOUGHT_SELECTOR);
  }

  const mdParts = [];
  for (const bEl of bodyEls) {
    const md = normalizeMarkdown(nodeToMarkdown(bEl));
    if (md) mdParts.push(md);
  }
  const markdown = mdParts.join('\n\n').trim();

  return {
    role: 'model',
    markdown,
    text: markdown,
    thoughts,
    attachments: [],
  };
}

function extractMessages(doc) {
  const messages = [];
  const containers = typeof doc.querySelectorAll === 'function'
    ? [...doc.querySelectorAll('.conversation-container')]
    : [];

  const pushNode = node => {
    const tag = String(node.tagName || '').toLowerCase();
    const msg = tag === 'user-query' ? extractUserMessage(node) : extractModelMessage(node);
    if (msg.markdown || msg.thoughts || (msg.attachments && msg.attachments.length > 0)) {
      messages.push(msg);
    }
  };

  if (containers.length > 0) {
    for (const container of containers) {
      if (matchesSelector(container, 'pending-request') || closestSelector(container, 'pending-request')) {
        continue;
      }
      const nodes = typeof container.querySelectorAll === 'function'
        ? [...container.querySelectorAll('user-query, model-response')]
        : [];
      for (const n of nodes) pushNode(n);
    }
  }

  if (messages.length === 0 && typeof doc.querySelectorAll === 'function') {
    const fallbackNodes = [...doc.querySelectorAll('user-query, model-response')];
    for (const n of fallbackNodes) pushNode(n);
  }

  return messages;
}

function extractTitle(doc, messages = []) {
  const titleEl = queryFirst(doc, [
    '.conversation-title-container .conversation-title',
    '[data-test-id="conversation-title"]',
    'conversations-list .selected .conversation-title',
    '.conversation.selected .conversation-title',
  ]);
  if (titleEl) {
    const t = getCleanText(titleEl).trim();
    if (t) return t;
  }

  const rawDocTitle = String(doc.title || '').trim();
  if (rawDocTitle && !/^(Google\s+)?Gemini$/i.test(rawDocTitle)) {
    return rawDocTitle.replace(/\s*[-–|]\s*(Google\s+)?Gemini$/i, '').trim() || rawDocTitle;
  }

  const firstUser = messages.find(m => m.role === 'user' && m.markdown);
  if (firstUser) {
    const line = firstUser.markdown.split('\n')[0].trim();
    if (line) return line.slice(0, 40);
  }

  return tr('untitled');
}

function countTurns(messages) {
  let turns = 0;
  let openTurn = false;
  for (const m of messages) {
    if (m.role === 'user') {
      turns++;
      openTurn = true;
    } else if (!openTurn) {
      turns++;
      openTurn = false;
    } else {
      openTurn = false;
    }
  }
  return turns;
}

function collectConversation(doc = document) {
  const messages = extractMessages(doc);
  const title = extractTitle(doc, messages);
  const turnCount = countTurns(messages);
  return {
    title,
    url: String(window.location?.href || ''),
    exportedAt: new Date().toISOString(),
    turnCount,
    messageCount: messages.length,
    messages,
  };
}

function formatMarkdown(data, opts = {}) {
  const includeThoughts = opts.includeThoughts !== false;
  const includeMeta = opts.includeMeta !== false;
  const blocks = [];

  if (includeMeta) {
    const metaLines = [
      `# ${data.title}`,
      '',
      `- ${tr('meta_exported_at')}: ${data.exportedAt}`,
    ];
    if (data.url) metaLines.push(`- ${tr('meta_source')}: ${data.url}`);
    metaLines.push(`- ${tr('meta_turns')}: ${data.turnCount}`);
    metaLines.push('', '---');
    blocks.push(metaLines.join('\n'));
  }

  for (const msg of data.messages) {
    const heading = msg.role === 'user' ? `## ${tr('label_user')}` : `## ${tr('label_model')}`;
    const parts = [heading];

    if (msg.attachments && msg.attachments.length > 0) {
      parts.push(`> ${tr('label_attachments')}: ${msg.attachments.join(', ')}`);
    }
    if (includeThoughts && msg.thoughts) {
      parts.push(`<details>\n<summary>${tr('label_thoughts')}</summary>\n\n${msg.thoughts}\n\n</details>`);
    }
    if (msg.markdown) {
      parts.push(msg.markdown);
    }
    blocks.push(parts.join('\n\n'));
  }

  return `${blocks.join('\n\n')}\n`;
}

function formatJson(data, opts = {}) {
  const includeThoughts = opts.includeThoughts !== false;
  const includeMeta = opts.includeMeta !== false;
  const messages = data.messages.map(m => {
    const entry = {
      role: m.role,
      content: m.markdown,
    };
    if (includeThoughts && m.thoughts) {
      entry.thoughts = m.thoughts;
    }
    if (m.attachments && m.attachments.length > 0) {
      entry.attachments = m.attachments;
    }
    return entry;
  });
  const payload = includeMeta
    ? {
        title: data.title,
        url: data.url,
        exportedAt: data.exportedAt,
        turnCount: data.turnCount,
        messageCount: data.messageCount,
        messages,
      }
    : {messages};
  return `${JSON.stringify(payload, null, 2)}\n`;
}

function formatPlainText(data, opts = {}) {
  const includeThoughts = opts.includeThoughts !== false;
  const includeMeta = opts.includeMeta !== false;
  const lines = [];

  if (includeMeta) {
    lines.push(data.title);
    lines.push(`${tr('meta_exported_at')}: ${data.exportedAt}`);
    if (data.url) lines.push(`${tr('meta_source')}: ${data.url}`);
    lines.push('========================================');
    lines.push('');
  }

  for (let i = 0; i < data.messages.length; i++) {
    const msg = data.messages[i];
    const label = msg.role === 'user' ? tr('label_user') : tr('label_model');
    lines.push(`[${label}]`);
    if (msg.attachments && msg.attachments.length > 0) {
      lines.push(`${tr('label_attachments')}: ${msg.attachments.join(', ')}`);
    }
    if (includeThoughts && msg.thoughts) {
      lines.push(`[${tr('label_thoughts')}]`);
      lines.push(msg.thoughts);
      lines.push(`[/${tr('label_thoughts')}]`);
    }
    if (msg.text) {
      lines.push(msg.text);
    }
    if (i < data.messages.length - 1) {
      lines.push('');
      lines.push('----------------------------------------');
      lines.push('');
    }
  }

  return `${lines.join('\n')}\n`;
}

function buildFilename(title, ext) {
  const now = new Date();
  const pad = n => String(n).padStart(2, '0');
  const stamp = `${now.getFullYear()}${pad(now.getMonth() + 1)}${pad(now.getDate())}-${pad(now.getHours())}${pad(now.getMinutes())}`;
  const cleaned = String(title || 'gemini-conversation')
    .replace(/[\u0000-\u001f<>:"/\\|?*]+/g, ' ')
    .replace(/\s+/g, '-')
    .replace(/^-+|-+$/g, '')
    .slice(0, 60) || 'gemini-conversation';
  return `${cleaned}-${stamp}.${ext}`;
}

async function copyToClipboard(text) {
  if (!text) return false;
  if (navigator.clipboard && typeof navigator.clipboard.writeText === 'function') {
    try {
      await navigator.clipboard.writeText(text);
      return true;
    } catch {}
  }
  try {
    const ta = document.createElement('textarea');
    ta.value = text;
    ta.setAttribute('readonly', '');
    ta.style.position = 'fixed';
    ta.style.opacity = '0';
    ta.style.pointerEvents = 'none';
    (document.body || document.documentElement).appendChild(ta);
    ta.select();
    const ok = typeof document.execCommand === 'function' ? document.execCommand('copy') : false;
    ta.remove();
    return Boolean(ok);
  } catch {
    return false;
  }
}

function createDownloadIcon() {
  const svg = document.createElementNS(SVG_NS, 'svg');
  svg.setAttribute('viewBox', '0 0 24 24');
  svg.setAttribute('aria-hidden', 'true');
  const path = document.createElementNS(SVG_NS, 'path');
  path.setAttribute('d', 'M5 20h14v-2H5v2zm7-18v11.17l3.59-3.58L17 11l-5 5-5-5 1.41-1.41L11 13.17V2h1z');
  svg.appendChild(path);
  return svg;
}

// Inject stylesheet
let removeStyles = () => {};
if (typeof CSSStyleSheet === 'function' && Array.isArray(document.adoptedStyleSheets)) {
  const sheet = new CSSStyleSheet();
  sheet.replaceSync(CSS);
  document.adoptedStyleSheets = [...document.adoptedStyleSheets, sheet];
  removeStyles = () => {
    document.adoptedStyleSheets = document.adoptedStyleSheets.filter(s => s !== sheet);
  };
} else {
  const style = document.createElement('style');
  style.setAttribute('data-gemini-userscript', geminiUserscript.filename);
  style.textContent = CSS;
  (document.head || document.documentElement).appendChild(style);
  removeStyles = () => {
    style.remove();
  };
}

// Runtime state & resources to clean up on disable/reload
let prefs = loadPrefs();
let hostEl = null;
let btnEl = null;
let popoverEl = null;
let toastEl = null;
let toastTimer = null;
let mountTimer = null;
const revokeTimers = new Set();
const objectUrls = new Set();

function clearToast() {
  if (toastTimer) {
    clearTimeout(toastTimer);
    toastTimer = null;
  }
  if (toastEl) {
    toastEl.remove();
    toastEl = null;
  }
}

function showToast(message) {
  clearToast();
  const root = document.body || document.documentElement;
  if (!root) return;
  const el = document.createElement('div');
  el.id = TOAST_ID;
  el.className = 'gdu-export-toast';
  el.setAttribute('role', 'status');
  el.textContent = message;
  root.appendChild(el);
  toastEl = el;
  toastTimer = setTimeout(() => {
    toastTimer = null;
    if (toastEl === el) {
      el.remove();
      toastEl = null;
    }
  }, 2500);
}

function downloadFile(content, filename, mime) {
  const blob = new Blob([content], {type: `${mime};charset=utf-8`});
  const url = URL.createObjectURL(blob);
  objectUrls.add(url);
  const a = document.createElement('a');
  a.href = url;
  a.download = filename;
  a.style.display = 'none';
  (document.body || document.documentElement).appendChild(a);
  a.click();
  a.remove();
  const t = setTimeout(() => {
    revokeTimers.delete(t);
    objectUrls.delete(url);
    try { URL.revokeObjectURL(url); } catch {}
  }, 10000);
  revokeTimers.add(t);
}

function closePopover() {
  if (popoverEl) {
    popoverEl.remove();
    popoverEl = null;
  }
  if (btnEl) {
    btnEl.setAttribute('aria-expanded', 'false');
  }
}

function positionPopover(pop, anchor) {
  const rect = typeof anchor.getBoundingClientRect === 'function'
    ? anchor.getBoundingClientRect()
    : {left: 0, right: 300, bottom: 48, top: 8};
  const popWidth = 292;
  const vw = window.innerWidth || 1024;
  const vh = window.innerHeight || 768;
  const left = Math.max(12, Math.min(rect.right - popWidth, vw - popWidth - 12));
  const top = Math.max(12, Math.min(rect.bottom + 8, vh - 320));
  pop.style.left = `${Math.round(left)}px`;
  pop.style.top = `${Math.round(top)}px`;
}

function createCheckboxRow(labelText, checked, onChange) {
  const label = document.createElement('label');
  label.className = 'gdu-export-check';
  const input = document.createElement('input');
  input.type = 'checkbox';
  input.checked = Boolean(checked);
  input.addEventListener('change', () => onChange(input.checked));
  const span = document.createElement('span');
  span.textContent = labelText;
  label.appendChild(input);
  label.appendChild(span);
  return {label, input};
}

function openPopover() {
  closePopover();
  const root = document.body || document.documentElement;
  if (!root || !btnEl) return;

  const data = collectConversation(document);
  const hasMessages = data.messageCount > 0;

  const pop = document.createElement('div');
  pop.id = POPOVER_ID;
  pop.className = 'gdu-export-popover';
  pop.setAttribute('role', 'dialog');
  pop.setAttribute('aria-label', tr('menu_title'));

  const head = document.createElement('div');
  head.className = 'gdu-export-head';

  const menuTitle = document.createElement('div');
  menuTitle.className = 'gdu-export-menu-title';
  menuTitle.textContent = tr('menu_title');

  const chatTitle = document.createElement('div');
  chatTitle.className = 'gdu-export-chat-title';
  chatTitle.textContent = data.title;
  chatTitle.title = data.title;

  const stats = document.createElement('div');
  stats.className = 'gdu-export-stats';
  stats.textContent = hasMessages
    ? tr('stats', data.turnCount, data.messageCount)
    : tr('empty_notice');

  head.appendChild(menuTitle);
  head.appendChild(chatTitle);
  head.appendChild(stats);
  pop.appendChild(head);

  const scroller = typeof document.querySelector === 'function' ? document.querySelector('infinite-scroller') : null;
  if (hasMessages && scroller && Number(scroller.scrollTop) > 80) {
    const hint = document.createElement('div');
    hint.className = 'gdu-export-hint';
    hint.textContent = tr('scroll_hint');
    pop.appendChild(hint);
  }

  const optsBox = document.createElement('div');
  optsBox.className = 'gdu-export-options';
  const thoughtsRow = createCheckboxRow(tr('opt_thoughts'), prefs.includeThoughts, val => {
    prefs = {...prefs, includeThoughts: val};
    savePrefs(prefs);
  });
  const metaRow = createCheckboxRow(tr('opt_meta'), prefs.includeMeta, val => {
    prefs = {...prefs, includeMeta: val};
    savePrefs(prefs);
  });
  optsBox.appendChild(thoughtsRow.label);
  optsBox.appendChild(metaRow.label);
  pop.appendChild(optsBox);

  const getActivePrefs = () => {
    const next = {
      includeThoughts: Boolean(thoughtsRow.input.checked),
      includeMeta: Boolean(metaRow.input.checked),
    };
    prefs = next;
    savePrefs(next);
    return next;
  };

  const actions = document.createElement('div');
  actions.className = 'gdu-export-actions';

  const makeAction = (label, isPrimary, handler) => {
    const b = document.createElement('button');
    b.type = 'button';
    b.className = isPrimary ? 'gdu-export-action-btn gdu-export-primary' : 'gdu-export-action-btn';
    b.textContent = label;
    b.disabled = !hasMessages;
    b.addEventListener('click', handler);
    return b;
  };

  actions.appendChild(makeAction(tr('act_download_md'), true, () => {
    try {
      const md = formatMarkdown(data, getActivePrefs());
      const filename = buildFilename(data.title, 'md');
      downloadFile(md, filename, 'text/markdown');
      closePopover();
      showToast(tr('toast_exported', filename));
    } catch (err) {
      showToast(tr('toast_export_failed', err && err.message ? err.message : String(err)));
    }
  }));

  actions.appendChild(makeAction(tr('act_copy_md'), false, async () => {
    const md = formatMarkdown(data, getActivePrefs());
    const ok = await copyToClipboard(md);
    closePopover();
    showToast(ok ? tr('toast_copied') : tr('toast_copy_failed'));
  }));

  actions.appendChild(makeAction(tr('act_download_json'), false, () => {
    try {
      const json = formatJson(data, getActivePrefs());
      const filename = buildFilename(data.title, 'json');
      downloadFile(json, filename, 'application/json');
      closePopover();
      showToast(tr('toast_exported', filename));
    } catch (err) {
      showToast(tr('toast_export_failed', err && err.message ? err.message : String(err)));
    }
  }));

  actions.appendChild(makeAction(tr('act_download_txt'), false, () => {
    try {
      const txt = formatPlainText(data, getActivePrefs());
      const filename = buildFilename(data.title, 'txt');
      downloadFile(txt, filename, 'text/plain');
      closePopover();
      showToast(tr('toast_exported', filename));
    } catch (err) {
      showToast(tr('toast_export_failed', err && err.message ? err.message : String(err)));
    }
  }));

  pop.appendChild(actions);
  root.appendChild(pop);
  positionPopover(pop, btnEl);
  popoverEl = pop;
  btnEl.setAttribute('aria-expanded', 'true');
}

function ensureHostElement() {
  if (hostEl && btnEl) return hostEl;
  const host = document.createElement('div');
  host.id = HOST_ID;
  host.className = 'gdu-export-host';

  const btn = document.createElement('button');
  btn.type = 'button';
  btn.className = 'gdu-export-btn';
  btn.setAttribute('aria-label', tr('btn_title'));
  btn.setAttribute('aria-expanded', 'false');
  btn.title = tr('btn_title');
  btn.appendChild(createDownloadIcon());
  btn.addEventListener('click', ev => {
    ev.stopPropagation();
    if (popoverEl) closePopover();
    else openPopover();
  });

  host.appendChild(btn);
  hostEl = host;
  btnEl = btn;
  return host;
}

function ensureMounted() {
  const host = ensureHostElement();
  const rightSection = typeof document.querySelector === 'function'
    ? document.querySelector('top-bar-actions .right-section')
    : null;

  if (rightSection) {
    host.className = 'gdu-export-host';
    if (host.parentElement !== rightSection) {
      const firstContainer = typeof rightSection.querySelector === 'function'
        ? rightSection.querySelector('.buttons-container')
        : null;
      if (firstContainer && typeof rightSection.insertBefore === 'function') {
        rightSection.insertBefore(host, firstContainer);
      } else {
        rightSection.appendChild(host);
      }
    }
    return;
  }

  const fallbackRoot = document.body || document.documentElement;
  if (fallbackRoot) {
    host.className = 'gdu-export-host gdu-export-floating';
    if (host.parentElement !== fallbackRoot) {
      fallbackRoot.appendChild(host);
    }
  }
}

function scheduleMount() {
  if (mountTimer) return;
  mountTimer = setTimeout(() => {
    mountTimer = null;
    ensureMounted();
  }, 150);
}

const onDocClick = ev => {
  if (!popoverEl) return;
  const target = ev && ev.target;
  if (popoverEl.contains?.(target) || hostEl?.contains?.(target)) return;
  closePopover();
};

const onDocKeydown = ev => {
  if (ev && ev.key === 'Escape' && popoverEl) {
    ev.preventDefault();
    closePopover();
  }
};

const onWinResize = () => {
  if (popoverEl) closePopover();
};

document.addEventListener?.('click', onDocClick, true);
document.addEventListener?.('keydown', onDocKeydown, true);
window.addEventListener?.('resize', onWinResize);

ensureMounted();

let observer = null;
const observeTarget = document.body || document.documentElement;
if (typeof MutationObserver === 'function' && observeTarget) {
  observer = new MutationObserver(() => {
    scheduleMount();
  });
  observer.observe(observeTarget, {childList: true, subtree: true});
}

geminiUserscript.log('mounted conversation export control');

return () => {
  if (observer) {
    observer.disconnect();
    observer = null;
  }
  if (mountTimer) {
    clearTimeout(mountTimer);
    mountTimer = null;
  }
  for (const t of revokeTimers) {
    clearTimeout(t);
  }
  revokeTimers.clear();
  for (const url of objectUrls) {
    try { URL.revokeObjectURL(url); } catch {}
  }
  objectUrls.clear();
  document.removeEventListener?.('click', onDocClick, true);
  document.removeEventListener?.('keydown', onDocKeydown, true);
  window.removeEventListener?.('resize', onWinResize);
  closePopover();
  clearToast();
  if (hostEl) {
    hostEl.remove();
    hostEl = null;
    btnEl = null;
  }
  removeStyles();
};
