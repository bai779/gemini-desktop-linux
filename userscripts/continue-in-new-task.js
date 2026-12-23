// @name Continue in New Task
// @name:zh-CN 带记录新开任务
// @name:zh-TW 帶紀錄新開任務
// @description Start a fresh Tasks session with the full current conversation attached as a Markdown file and connected folders restored. Entry sits above "Export conversation" in the conversation top-right menu (⋮).
// @description:zh-CN 一键携带当前完整对话记录（打包为 Markdown 附件）并恢复已关联的本地文件夹，新开任务会话继续工作。入口位于对话右上角更多菜单（⋮）中“导出对话”上方。
// @description:zh-TW 一鍵攜帶目前完整對話紀錄（打包為 Markdown 附件）並恢復已連結的本機資料夾，新開任務工作階段繼續工作。入口位於對話右上角更多選單（⋮）中「匯出對話」上方。
// @target main

const MENU_ITEM_ID = 'gdu-continue-task-menu-item';
const EXPORT_MENU_ITEM_SELECTOR = '#gdu-export-menu-item, .gdu-export-menu-item';
const TOAST_ID = 'gdu-continue-task-toast';
const HANDOFF_KEY = 'gemini-userscript:continue-in-new-task:pending';
const HANDOFF_TTL_MS = 90000;
const SVG_NS = 'http://www.w3.org/2000/svg';
const TASKS_TEXT_RE = /^(tasks?|任务|任務)$/i;

const I18N = {
  btn_title: {
    zh_CN: '带记录新开任务',
    zh_TW: '帶紀錄新開任務',
    en: 'Continue in new task',
  },
  untitled: {
    zh_CN: '未命名对话',
    zh_TW: '未命名對話',
    en: 'Untitled conversation',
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
  label_attachments: {
    zh_CN: '附件',
    zh_TW: '附件',
    en: 'Attachments',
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
  meta_exported_at: {
    zh_CN: '导出时间',
    zh_TW: '匯出時間',
    en: 'Exported at',
  },
  meta_folders: {
    zh_CN: '关联文件夹',
    zh_TW: '連結資料夾',
    en: 'Connected folders',
  },
  continuation_prompt: {
    zh_CN: '我新开了任务会话以继续之前的工作。请先完整阅读附件中的历史对话记录，梳理当前任务目标、已完成改动和待办事项，然后简短确认进度并继续执行。',
    zh_TW: '我新開了任務工作階段以繼續先前的工作。請先完整閱讀附件中的歷史對話紀錄，整理目前任務目標、已完成改動與待辦事項，然後簡短確認進度並繼續執行。',
    en: 'I started a fresh Task session to continue our previous work. Please read the attached conversation history carefully, briefly confirm the current goal, completed changes, and remaining items, and continue from where we left off.',
  },
  toast_loading: {
    zh_CN: '正在加载完整对话记录（已加载 $1 轮）…',
    zh_TW: '正在載入完整對話紀錄（已載入 $1 輪）…',
    en: 'Loading full conversation history ($1 turns loaded)...',
  },
  toast_empty: {
    zh_CN: '当前页面暂无可携带的对话记录',
    zh_TW: '目前頁面尚無可攜帶的對話紀錄',
    en: 'No conversation found on this page',
  },
  toast_switching: {
    zh_CN: '已整理 $1 轮对话，正在新开任务会话…',
    zh_TW: '已整理 $1 輪對話，正在新開任務工作階段…',
    en: 'Collected $1 turns, opening a new Task session...',
  },
  toast_done: {
    zh_CN: '已新开任务并挂载 $1 轮历史记录',
    zh_TW: '已新開任務並掛載 $1 輪歷史紀錄',
    en: 'New Task ready with $1 turns attached',
  },
  toast_done_folders: {
    zh_CN: '已新开任务并挂载 $1 轮记录（已恢复 $2 个文件夹）',
    zh_TW: '已新開任務並掛載 $1 輪紀錄（已恢復 $2 個資料夾）',
    en: 'New Task ready with $1 turns attached ($2 folders restored)',
  },
  toast_clipboard_fallback: {
    zh_CN: '未能自动挂载附件，已将 $1 轮历史记录复制到剪贴板',
    zh_TW: '無法自動掛載附件，已將 $1 輪歷史紀錄複製到剪貼簿',
    en: 'Could not attach file automatically; copied $1 turns to clipboard',
  },
  toast_failed: {
    zh_CN: '新开任务失败：$1',
    zh_TW: '新開任務失敗：$1',
    en: 'Failed to continue in new task: $1',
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
:root {
  --gdu-continue-task-font: "Google Sans Flex", "Google Sans", "Helvetica Neue", system-ui, -apple-system, "Segoe UI", Roboto, sans-serif;
}
.gdu-continue-task-menu-item {
  display: flex;
  align-items: center;
  gap: 8px;
  width: 100%;
  height: 38px;
  padding: 8px;
  border: none;
  border-radius: 12px;
  background: transparent;
  color: var(--gem-sys-color--on-surface, #1f1f1f);
  font-family: var(--gdu-continue-task-font);
  font-size: 13px;
  font-weight: 400;
  line-height: 21px;
  text-align: start;
  cursor: pointer;
  box-sizing: border-box;
  outline: none;
  transition: background-color 120ms cubic-bezier(0.2, 0, 0, 1);
}
.gdu-continue-task-menu-item:hover,
.gdu-continue-task-menu-item:focus-visible {
  background: color-mix(in srgb, var(--gem-sys-color--on-surface, #1f1f1f) 8%, transparent);
}
.gdu-continue-task-menu-item:active {
  background: color-mix(in srgb, var(--gem-sys-color--on-surface, #1f1f1f) 12%, transparent);
}
.gdu-continue-task-menu-item svg {
  width: 20px;
  height: 20px;
  fill: currentColor;
  flex-shrink: 0;
  pointer-events: none;
}
.gdu-continue-task-menu-item span {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.gdu-continue-task-toast {
  position: fixed;
  left: 50%;
  bottom: 24px;
  transform: translateX(-50%);
  z-index: 10001;
  padding: 10px 18px;
  border-radius: 9999px;
  background: var(--gem-sys-color--on-surface, #1f1f1f);
  color: var(--gem-sys-color--surface, #ffffff);
  font-family: var(--gdu-continue-task-font);
  font-size: 13px;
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

let disposed = false;
let handoffInProgress = false;
let observer = null;
let menuInjectTimer = null;
let toastEl = null;
let toastTimer = null;
const pendingTimers = new Set();

function trackTimeout(fn, delayMs) {
  const id = setTimeout(() => {
    pendingTimers.delete(id);
    fn();
  }, delayMs);
  pendingTimers.add(id);
  return id;
}

function sleep(ms) {
  return new Promise(resolve => {
    if (disposed) return resolve();
    trackTimeout(resolve, ms);
  });
}

async function waitFor(fn, timeoutMs, intervalMs = 80) {
  const deadline = Date.now() + timeoutMs;
  while (!disposed) {
    try {
      const val = fn();
      if (val) return val;
    } catch {}
    if (Date.now() >= deadline) return null;
    await sleep(intervalMs);
  }
  return null;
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
    matrix.push(cells.map(cell => escapeTableCell(childrenToMarkdown(cell, {...ctx, inTable: true}))));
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
  if (matchesSelector(node, NOISE_SELECTOR)) return '';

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

  if (tag === 'br') return ctx.inTable ? '<br>' : '\n';
  if (tag === 'hr') return '\n\n---\n\n';

  if (tag === 'blockquote') {
    const inner = normalizeMarkdown(childrenToMarkdown(node, ctx));
    if (!inner) return '';
    return `\n\n${inner.split('\n').map(line => (line ? `> ${line}` : '>')).join('\n')}\n\n`;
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
    return isSafeHref(href) ? `[${text || href}](${href})` : text;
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

function extractUserMessage(el) {
  const lines = typeof el.querySelectorAll === 'function' ? [...el.querySelectorAll('.query-text-line')] : [];
  let text = '';
  if (lines.length > 0) {
    text = lines.map(l => getCleanText(l).trimEnd()).join('\n').trim();
  } else {
    const qt = typeof el.querySelector === 'function' ? el.querySelector('.query-text') : null;
    text = normalizeMarkdown(nodeToMarkdown(qt || el));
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
    for (const img of el.querySelectorAll('img')) {
      if (!isMeaningfulImage(img)) continue;
      const label = (img.getAttribute?.('alt') || '').trim() || 'image';
      if (!seenAtt.has(label)) {
        seenAtt.add(label);
        attachments.push(label);
      }
    }
  }

  return {role: 'user', markdown: text, attachments};
}

function extractModelMessage(el) {
  let bodyEls = collectNonNested(el, 'message-content .markdown', THOUGHT_SELECTOR);
  if (bodyEls.length === 0) bodyEls = collectNonNested(el, 'message-content', THOUGHT_SELECTOR);
  if (bodyEls.length === 0) bodyEls = collectNonNested(el, '.response-container-content .markdown', THOUGHT_SELECTOR);

  const mdParts = [];
  for (const bEl of bodyEls) {
    const md = normalizeMarkdown(nodeToMarkdown(bEl));
    if (md) mdParts.push(md);
  }
  return {role: 'model', markdown: mdParts.join('\n\n').trim(), attachments: []};
}

function extractMessages(doc) {
  const messages = [];
  const containers = typeof doc.querySelectorAll === 'function'
    ? [...doc.querySelectorAll('.conversation-container')]
    : [];

  const pushNode = node => {
    const tag = String(node.tagName || '').toLowerCase();
    const msg = tag === 'user-query' ? extractUserMessage(node) : extractModelMessage(node);
    if (msg.markdown || (msg.attachments && msg.attachments.length > 0)) {
      messages.push(msg);
    }
  };

  if (containers.length > 0) {
    for (const container of containers) {
      if (matchesSelector(container, 'pending-request') || closestSelector(container, 'pending-request')) continue;
      for (const n of container.querySelectorAll?.('user-query, model-response') || []) {
        pushNode(n);
      }
    }
  }

  if (messages.length === 0 && typeof doc.querySelectorAll === 'function') {
    for (const n of doc.querySelectorAll('user-query, model-response')) {
      pushNode(n);
    }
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

function formatHandoffMarkdown(data, attachedFolders) {
  const metaLines = [
    `# ${data.title}`,
    '',
    `- ${tr('meta_exported_at')}: ${data.exportedAt}`,
  ];
  if (data.url) metaLines.push(`- ${tr('meta_source')}: ${data.url}`);
  metaLines.push(`- ${tr('meta_turns')}: ${data.turnCount}`);
  if (attachedFolders.length > 0) {
    metaLines.push(`- ${tr('meta_folders')}: ${attachedFolders.join(', ')}`);
  }
  metaLines.push('', '---');

  const blocks = [metaLines.join('\n')];
  for (const msg of data.messages) {
    const heading = msg.role === 'user' ? `## ${tr('label_user')}` : `## ${tr('label_model')}`;
    const parts = [heading];
    if (msg.attachments && msg.attachments.length > 0) {
      parts.push(`> ${tr('label_attachments')}: ${msg.attachments.join(', ')}`);
    }
    if (msg.markdown) parts.push(msg.markdown);
    blocks.push(parts.join('\n\n'));
  }
  return `${blocks.join('\n\n')}\n`;
}

function buildHandoffFilename(title) {
  const now = new Date();
  const pad = n => String(n).padStart(2, '0');
  const stamp = `${now.getFullYear()}${pad(now.getMonth() + 1)}${pad(now.getDate())}-${pad(now.getHours())}${pad(now.getMinutes())}`;
  const cleaned = String(title || 'conversation')
    .replace(/[\u0000-\u001f<>:"/\\|?*]+/g, ' ')
    .replace(/\s+/g, '-')
    .replace(/^-+|-+$/g, '')
    .slice(0, 50) || 'conversation';
  return `task-handoff-${cleaned}-${stamp}.md`;
}

const HISTORY_LOADER_SELECTOR =
  'mat-progress-bar, mat-progress-spinner, [role="progressbar"], .loading-history-spinner, bard-loading-indicator';
const HISTORY_LOADER_IGNORE_ANCESTOR =
  'user-query, model-response, bard-sidenav, side-navigation-content';

function findChatHistoryScroller(doc = document) {
  const direct = queryFirst(doc, [
    'infinite-scroller[data-test-id="chat-history-container"]',
    '#chat-history infinite-scroller',
    'chat-window infinite-scroller',
  ]);
  if (direct) return direct;

  if (typeof doc.querySelector === 'function') {
    try {
      const turn = doc.querySelector('user-query, model-response');
      const ancestor = turn ? closestSelector(turn, 'infinite-scroller') : null;
      if (ancestor) return ancestor;
    } catch {}
  }

  if (typeof doc.querySelectorAll === 'function') {
    try {
      for (const el of doc.querySelectorAll('infinite-scroller')) {
        if (el.querySelector?.('user-query, model-response')) return el;
      }
    } catch {}
  }

  return null;
}

function snapshotTurns(scroller) {
  const root = scroller && typeof scroller.querySelectorAll === 'function' ? scroller : document;
  const all = typeof root.querySelectorAll === 'function'
    ? [...root.querySelectorAll('user-query, model-response')]
    : [];
  const nodes = all.filter(n => !matchesSelector(n, 'pending-request') && !closestSelector(n, 'pending-request'));
  const roles = nodes.map(n => ({
    role: String(n.tagName || '').toLowerCase() === 'user-query' ? 'user' : 'model',
  }));
  return {count: nodes.length, firstNode: nodes[0] || null, turns: countTurns(roles)};
}

function hasHistoryLoader(scroller) {
  if (!scroller) return false;
  try {
    const parentScope = scroller.parentElement &&
      scroller.parentElement !== document.body &&
      scroller.parentElement !== document.documentElement
      ? scroller.parentElement
      : null;
    const scope = closestSelector(scroller, 'chat-window-content, chat-window') || parentScope || scroller;
    if (typeof scope.querySelectorAll === 'function') {
      for (const el of scope.querySelectorAll(HISTORY_LOADER_SELECTOR)) {
        if (!closestSelector(el, HISTORY_LOADER_IGNORE_ANCESTOR)) return true;
      }
      return false;
    }
    const hit = scope.querySelector?.(HISTORY_LOADER_SELECTOR);
    return Boolean(hit && !closestSelector(hit, HISTORY_LOADER_IGNORE_ANCESTOR));
  } catch {
    return false;
  }
}

async function waitForLoaderToClear(scroller, isCancelled, maxWaitMs = 2000) {
  const startedAt = Date.now();
  while (hasHistoryLoader(scroller)) {
    if (isCancelled?.()) return true;
    if (Date.now() - startedAt >= maxWaitMs) return false;
    await sleep(60);
    if (isCancelled?.()) return true;
  }
  return Boolean(isCancelled?.());
}

function dispatchScroll(scroller) {
  try {
    const ev = typeof Event === 'function' ? new Event('scroll') : {type: 'scroll'};
    scroller.dispatchEvent?.(ev);
  } catch {}
}

function waitForScrollerGrowth(scroller, before, isCancelled, timeoutMs, maxLoaderWaitMs) {
  return new Promise(resolve => {
    let settled = false;
    let mo = null;
    let pollTimer = null;
    let lastLoaderSeenAt = 0;
    const startedAt = Date.now();
    const finish = result => {
      if (settled) return;
      settled = true;
      if (mo) {
        try { mo.disconnect(); } catch {}
        mo = null;
      }
      if (pollTimer) {
        clearTimeout(pollTimer);
        pendingTimers.delete(pollTimer);
        pollTimer = null;
      }
      resolve(result);
    };
    const check = () => {
      if (settled) return;
      if (isCancelled?.()) return finish({grew: false, cancelled: true, timedOutWithLoader: false});
      const cur = snapshotTurns(scroller);
      if (cur.count > before.count || (cur.firstNode && cur.firstNode !== before.firstNode)) {
        return finish({grew: true, cancelled: false, timedOutWithLoader: false});
      }
      const now = Date.now();
      const loaderActive = hasHistoryLoader(scroller);
      if (loaderActive) lastLoaderSeenAt = now;
      const loaderGrace = loaderActive || (lastLoaderSeenAt > 0 && now - lastLoaderSeenAt < 450);
      const limit = loaderGrace ? maxLoaderWaitMs : timeoutMs;
      if (now - startedAt >= limit) {
        return finish({grew: false, cancelled: false, timedOutWithLoader: loaderActive});
      }
      pollTimer = trackTimeout(() => {
        pollTimer = null;
        check();
      }, 60);
    };
    if (typeof MutationObserver === 'function') {
      try {
        mo = new MutationObserver(check);
        mo.observe(scroller, {childList: true, subtree: true});
      } catch {}
    }
    check();
  });
}

async function loadFullConversationHistory(scroller, opts = {}) {
  if (!scroller || !(Number(scroller.scrollHeight) > 0)) {
    return {pagesLoaded: 0, cancelled: false, timedOut: false};
  }
  const isCancelled = opts.isCancelled;
  const onProgress = opts.onProgress;
  const debounceWaitMs = opts.debounceWaitMs ?? 160;
  const pageTimeoutMs = opts.pageTimeoutMs ?? 1500;
  const retryTimeoutMs = opts.retryTimeoutMs ?? 900;
  const maxLoaderWaitMs = opts.maxLoaderWaitMs ?? 12000;
  const settleMs = opts.settleMs ?? 200;
  const maxPages = opts.maxPages ?? 100;

  const origScrollTop = Number(scroller.scrollTop) || 0;
  const origScrollHeight = Number(scroller.scrollHeight) || 0;
  let pagesLoaded = 0;
  let idleAttempts = 0;
  let timedOut = false;

  try {
    for (let page = 0; page < maxPages; page++) {
      if (isCancelled?.()) return {pagesLoaded, cancelled: true, timedOut: false};
      if (await waitForLoaderToClear(scroller, isCancelled, 2000)) {
        return {pagesLoaded, cancelled: true, timedOut: false};
      }
      const before = snapshotTurns(scroller);
      scroller.scrollTop = 0;
      dispatchScroll(scroller);

      if (debounceWaitMs > 0) {
        await sleep(debounceWaitMs);
        if (isCancelled?.()) return {pagesLoaded, cancelled: true, timedOut: false};
      }

      if (Number(scroller.scrollTop) > 0 && !hasHistoryLoader(scroller)) {
        scroller.scrollTop = 0;
        dispatchScroll(scroller);
        if (debounceWaitMs > 0) {
          await sleep(debounceWaitMs);
          if (isCancelled?.()) return {pagesLoaded, cancelled: true, timedOut: false};
        }
      }

      const immediate = snapshotTurns(scroller);
      let grew = immediate.count > before.count || (immediate.firstNode && immediate.firstNode !== before.firstNode);
      let timedOutWithLoader = false;
      if (!grew) {
        const timeoutMs = idleAttempts === 0 ? pageTimeoutMs : retryTimeoutMs;
        const waited = await waitForScrollerGrowth(scroller, before, isCancelled, timeoutMs, maxLoaderWaitMs);
        if (waited.cancelled) return {pagesLoaded, cancelled: true, timedOut: false};
        grew = waited.grew;
        timedOutWithLoader = Boolean(waited.timedOutWithLoader);
      }

      if (grew) {
        if (settleMs > 0) {
          await sleep(settleMs);
          if (isCancelled?.()) return {pagesLoaded, cancelled: true, timedOut: false};
        }
        if (await waitForLoaderToClear(scroller, isCancelled, 2000)) {
          return {pagesLoaded, cancelled: true, timedOut: false};
        }
        pagesLoaded++;
        idleAttempts = 0;
        timedOut = false;
        const after = snapshotTurns(scroller);
        onProgress?.({turns: after.turns, count: after.count, pagesLoaded});
        continue;
      }

      if (timedOutWithLoader) {
        timedOut = true;
        break;
      }

      if (idleAttempts === 0) {
        idleAttempts = 1;
        scroller.scrollTop = Math.min(80, Math.floor((Number(scroller.scrollHeight) || 0) * 0.1));
        dispatchScroll(scroller);
        await sleep(120);
        if (isCancelled?.()) return {pagesLoaded, cancelled: true, timedOut: false};
        continue;
      }

      break;
    }
    return {pagesLoaded, cancelled: false, timedOut};
  } finally {
    try {
      const delta = (Number(scroller.scrollHeight) || 0) - origScrollHeight;
      scroller.scrollTop = Math.max(0, origScrollTop + Math.max(0, delta));
    } catch {}
  }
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

function clearToast() {
  if (toastTimer) {
    clearTimeout(toastTimer);
    pendingTimers.delete(toastTimer);
    toastTimer = null;
  }
  if (toastEl) {
    toastEl.remove();
    toastEl = null;
  }
}

function showToast(message, durationMs = 3500) {
  clearToast();
  const root = document.body || document.documentElement;
  if (!root) return;
  const el = document.createElement('div');
  el.id = TOAST_ID;
  el.className = 'gdu-continue-task-toast';
  el.setAttribute('role', 'status');
  el.textContent = message;
  root.appendChild(el);
  toastEl = el;
  if (durationMs > 0) {
    toastTimer = trackTimeout(() => {
      toastTimer = null;
      if (toastEl === el) {
        el.remove();
        toastEl = null;
      }
    }, durationMs);
  }
}

function createActionIcon() {
  const svg = document.createElementNS(SVG_NS, 'svg');
  svg.setAttribute('viewBox', '0 0 24 24');
  svg.setAttribute('aria-hidden', 'true');
  const path = document.createElementNS(SVG_NS, 'path');
  path.setAttribute('d', 'M14 2H6c-1.1 0-2 .9-2 2v16c0 1.1.9 2 2 2h12c1.1 0 2-.9 2-2V8l-6-6zm1 14h-2v2h-2v-2H9v-2h2v-2h2v2h2v2zm-2-7V3.5L18.5 9H13z');
  svg.appendChild(path);
  return svg;
}

function parseRouteInfo() {
  const pathname = String(location?.pathname || '');
  const chatMatch = /^(\/u\/\d+)?\/app\/([a-zA-Z0-9_-]+)/.exec(pathname);
  const userPrefix = chatMatch ? (chatMatch[1] || '') : ((/^(\/u\/\d+)/.exec(pathname) || [])[1] || '');
  const rawId = chatMatch ? chatMatch[2] : '';
  const cid = rawId ? (rawId.startsWith('c_') ? rawId : `c_${rawId}`) : '';
  return {userPrefix, rawId, cid};
}

function isNewAppRoute(userPrefix) {
  const p = String(location?.pathname || '').replace(/\/+$/, '') || '/';
  return p === `${userPrefix || ''}/app`;
}

function findEditor() {
  return queryFirst(document, [
    'rich-textarea .ql-editor',
    '.ql-editor[contenteditable="true"]',
    'rich-textarea [contenteditable="true"]',
  ]);
}

function findNewChatLink(userPrefix) {
  if (typeof document.querySelectorAll !== 'function') return null;
  const expectedPath = `${userPrefix || ''}/app`;
  let fallback = null;
  for (const a of document.querySelectorAll('a[href]')) {
    const rawHref = a.getAttribute?.('href') || a.href || '';
    if (!rawHref) continue;
    let resolved;
    try {
      resolved = new URL(rawHref, location.href);
    } catch {
      continue;
    }
    if (resolved.origin !== location.origin) continue;
    if ((resolved.pathname.replace(/\/+$/, '') || '/') !== expectedPath) continue;
    if (closestSelector(a, 'side-nav-action-button, [data-test-id*="new-chat"], bard-sidenav, nav')) {
      return a;
    }
    if (!fallback) fallback = a;
  }
  return fallback;
}

function findTasksSegment(toggle) {
  const byValue = toggle.querySelector?.('gem-segmented-button[data-value="40"]');
  if (byValue) {
    return {seg: byValue, btn: byValue.querySelector?.('button') || byValue};
  }
  for (const seg of toggle.querySelectorAll?.('gem-segmented-button') || []) {
    if (TASKS_TEXT_RE.test((seg.textContent || '').trim())) {
      return {seg, btn: seg.querySelector?.('button') || seg};
    }
  }
  return null;
}

function isTasksSelected(seg, btn) {
  return (
    btn.getAttribute?.('aria-pressed') === 'true' ||
    Boolean(seg.classList?.contains?.('gem-segmented-button-selected'))
  );
}

async function switchToTasksMode() {
  const toggle = await waitFor(() => document.querySelector?.('chat-spark-toggle'), 1500, 80);
  if (!toggle) return false;
  const delays = [120, 200, 350, 500];
  for (let i = 0; i <= delays.length && !disposed; i++) {
    const target = findTasksSegment(toggle);
    if (!target) return false;
    if (isTasksSelected(target.seg, target.btn)) return true;
    try { target.btn.click(); } catch {}
    if (isTasksSelected(target.seg, target.btn)) return true;
    if (i < delays.length) await sleep(delays[i]);
  }
  return false;
}

function findDocumentFileInput() {
  if (typeof document.querySelectorAll !== 'function') return null;
  const candidates = [
    ...document.querySelectorAll('input.hidden-file-input'),
    ...document.querySelectorAll('input[type="file"]'),
  ];
  const seen = new Set();
  for (const input of candidates) {
    if (!input || seen.has(input)) continue;
    seen.add(input);
    const accept = String(input.getAttribute?.('accept') || '').toLowerCase();
    if (/(^|,|\s)\.(md|markdown|txt)(,|\s|$)/.test(accept)) {
      return input;
    }
  }
  return null;
}

async function attachMarkdownFile(handoff) {
  const dt = typeof DataTransfer === 'function' ? new DataTransfer() : null;
  const file = typeof File === 'function'
    ? new File([handoff.markdown], handoff.filename, {type: 'text/markdown'})
    : null;
  if (dt && file) {
    dt.items.add(file);
    const input = await waitFor(findDocumentFileInput, 1500, 80);
    if (input) {
      try {
        input.files = dt.files;
        const ev = typeof Event === 'function' ? new Event('change', {bubbles: true}) : {type: 'change', bubbles: true};
        input.dispatchEvent?.(ev);
        return {attached: true, clipboardFallback: false};
      } catch (err) {
        geminiUserscript.warn('file input attach failed:', err?.message || err);
      }
    }
    const dropTarget = document.querySelector?.('[data-filedrop-id="chat-window-input-container"]');
    if (dropTarget && typeof DragEvent === 'function') {
      try {
        dropTarget.dispatchEvent(new DragEvent('drop', {bubbles: true, cancelable: true, dataTransfer: dt}));
        return {attached: true, clipboardFallback: false};
      } catch (err) {
        geminiUserscript.warn('file drop attach failed:', err?.message || err);
      }
    }
  }
  await copyToClipboard(handoff.markdown);
  return {attached: false, clipboardFallback: true};
}

function normPath(p) {
  return String(p || '').trim().replace(/\/+$/, '');
}

function stripHome(p) {
  return normPath(p).replace(/^\/home\/[^/]+(?=\/|$)/, '~');
}

async function restoreFolders(attachedFolders) {
  if (!Array.isArray(attachedFolders) || attachedFolders.length === 0) return 0;
  const chip = await waitFor(() => document.querySelector?.('connect-folder-button button.folder-chip'), 2000, 80);
  if (!chip) return 0;

  try { chip.click(); } catch { return 0; }
  const firstItem = await waitFor(() => document.querySelector?.('.connect-folder-card button.folder-menu-item'), 1500, 80);
  if (!firstItem) {
    try {
      if (document.querySelector?.('.connect-folder-card')) chip.click();
    } catch {}
    return 0;
  }

  let restored = 0;
  for (const targetPath of attachedFolders) {
    if (disposed) break;
    const card = document.querySelector?.('.connect-folder-card');
    if (!card) break;
    const items = [...(card.querySelectorAll?.('button.folder-menu-item') || [])];
    const normTarget = normPath(targetPath);
    const tildeTarget = stripHome(normTarget);
    const baseTarget = normTarget.split('/').pop() || '';

    let matched = items.find(btn => {
      const pEl = btn.querySelector?.('.folder-item-path');
      if (!pEl) return false;
      const itemNorm = normPath(pEl.textContent);
      return itemNorm === normTarget || itemNorm === tildeTarget || stripHome(itemNorm) === tildeTarget;
    }) || null;

    if (!matched && baseTarget) {
      const titleMatches = items.filter(btn => {
        if (btn.querySelector?.('.folder-item-path')) return false;
        const tEl = btn.querySelector?.('.folder-item-title');
        return tEl && String(tEl.textContent || '').trim() === baseTarget;
      });
      if (titleMatches.length === 1) matched = titleMatches[0];
    }

    if (matched) {
      if (!matched.querySelector?.('.folder-attached-check')) {
        try {
          matched.click();
          restored++;
          await sleep(80);
        } catch {}
      }
    }
  }

  try {
    const openCard = document.querySelector?.('.connect-folder-card');
    if (openCard) {
      chip.click();
      await sleep(40);
    }
    const stillOpen = document.querySelector?.('.connect-folder-card');
    if (stillOpen && typeof KeyboardEvent === 'function') {
      stillOpen.dispatchEvent(new KeyboardEvent('keydown', {key: 'Escape', bubbles: true}));
    }
  } catch {}

  return restored;
}

function prefillPrompt(editor, promptText) {
  if (!editor || !promptText) return false;
  if ((editor.textContent || '').trim()) return false;
  try { editor.focus?.(); } catch {}
  let inserted = false;
  if (typeof document.execCommand === 'function') {
    try {
      inserted = Boolean(document.execCommand('insertText', false, promptText));
    } catch {}
  }
  if (!inserted || !(editor.textContent || '').trim()) {
    while (editor.childNodes && editor.childNodes.length > 0) {
      editor.removeChild(editor.childNodes[0]);
    }
    const p = document.createElement('p');
    p.textContent = promptText;
    editor.appendChild(p);
    editor.classList?.remove?.('ql-blank');
    const ev = typeof InputEvent === 'function'
      ? new InputEvent('input', {bubbles: true, inputType: 'insertText', data: promptText})
      : (typeof Event === 'function' ? new Event('input', {bubbles: true}) : {type: 'input', bubbles: true});
    editor.dispatchEvent?.(ev);
  }
  return true;
}

function savePendingHandoff(handoff) {
  try {
    sessionStorage.setItem(HANDOFF_KEY, JSON.stringify(handoff));
  } catch {}
}

function readPendingHandoff() {
  try {
    const raw = sessionStorage.getItem(HANDOFF_KEY);
    if (!raw) return null;
    const parsed = JSON.parse(raw);
    if (!parsed || typeof parsed !== 'object') return null;
    if (!Number.isFinite(parsed.createdAt) || Date.now() - parsed.createdAt > HANDOFF_TTL_MS) {
      sessionStorage.removeItem(HANDOFF_KEY);
      return null;
    }
    if (typeof parsed.markdown !== 'string' || !parsed.markdown) {
      sessionStorage.removeItem(HANDOFF_KEY);
      return null;
    }
    return parsed;
  } catch {
    return null;
  }
}

function clearPendingHandoff() {
  try {
    sessionStorage.removeItem(HANDOFF_KEY);
  } catch {}
}

async function applyPendingHandoff(handoff) {
  const ready = await waitFor(() => {
    if (!isNewAppRoute(handoff.userPrefix)) return null;
    return findEditor();
  }, 6000, 80);
  if (!ready || disposed) return;

  clearPendingHandoff();

  await switchToTasksMode();
  if (disposed) return;

  const attachRes = await attachMarkdownFile(handoff);
  if (disposed) return;

  const restoredFolders = await restoreFolders(handoff.attachedFolders || []);
  if (disposed) return;

  const editor = findEditor() || ready;
  prefillPrompt(editor, tr('continuation_prompt'));

  if (attachRes.clipboardFallback) {
    showToast(tr('toast_clipboard_fallback', handoff.turnCount), 4500);
  } else if (restoredFolders > 0) {
    showToast(tr('toast_done_folders', handoff.turnCount, restoredFolders), 4000);
  } else {
    showToast(tr('toast_done', handoff.turnCount), 4000);
  }
}

function closeNativeConversationMenu(menu) {
  try {
    const popover = typeof menu.closest === 'function' ? menu.closest('.cdk-overlay-popover') : null;
    const backdrop = (popover && typeof popover.querySelector === 'function' && popover.querySelector('.cdk-overlay-backdrop')) ||
      (typeof document.querySelector === 'function' && document.querySelector('.cdk-overlay-backdrop'));
    if (backdrop && typeof backdrop.click === 'function') {
      backdrop.click();
      return;
    }
  } catch {}

  try {
    const iconHost = typeof menu.closest === 'function' ? menu.closest('conversation-actions-icon') : null;
    const triggerBtn = iconHost && typeof iconHost.querySelector === 'function'
      ? iconHost.querySelector('button:not([role="menuitem"])')
      : null;
    if (triggerBtn && triggerBtn !== menu && !menu.contains?.(triggerBtn) && typeof triggerBtn.click === 'function') {
      triggerBtn.click();
    }
  } catch {}
}

async function handleContinueInNewTask(menu) {
  if (handoffInProgress || disposed) return;
  handoffInProgress = true;
  closeNativeConversationMenu(menu);

  try {
    const {userPrefix, cid} = parseRouteInfo();
    const scroller = findChatHistoryScroller(document);
    const initialTurns = snapshotTurns(scroller).turns;
    if (scroller && Number(scroller.scrollHeight) > 0 && initialTurns > 0) {
      showToast(tr('toast_loading', initialTurns), 0);
      await loadFullConversationHistory(scroller, {
        isCancelled: () => disposed,
        onProgress: p => {
          if (!disposed) showToast(tr('toast_loading', p.turns), 0);
        },
      });
      if (disposed) return;
    }

    const messages = extractMessages(document);
    if (messages.length === 0) {
      showToast(tr('toast_empty'), 3000);
      return;
    }

    let attachedFolders = [];
    if (cid && typeof window.geminiNative?.listConnectedFolders === 'function') {
      try {
        const res = await window.geminiNative.listConnectedFolders(cid);
        if (Array.isArray(res?.attached)) {
          attachedFolders = res.attached.filter(p => typeof p === 'string' && p.trim());
        }
      } catch (err) {
        geminiUserscript.warn('failed to read connected folders:', err?.message || err);
      }
    }
    if (disposed) return;

    const title = extractTitle(document, messages);
    const turnCount = countTurns(messages);
    const data = {
      title,
      url: String(window.location?.href || ''),
      exportedAt: new Date().toISOString(),
      turnCount,
      messages,
    };
    const markdown = formatHandoffMarkdown(data, attachedFolders);
    const handoff = {
      title,
      turnCount,
      markdown,
      filename: buildHandoffFilename(title),
      attachedFolders,
      userPrefix,
      createdAt: Date.now(),
    };

    savePendingHandoff(handoff);
    showToast(tr('toast_switching', turnCount), 0);

    const link = findNewChatLink(userPrefix);
    if (!link) {
      location.assign(`${userPrefix}/app`);
      return;
    }
    link.click();
    await applyPendingHandoff(handoff);
  } catch (err) {
    clearPendingHandoff();
    showToast(tr('toast_failed', err && err.message ? err.message : String(err)), 4500);
  } finally {
    handoffInProgress = false;
  }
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

function positionMenuItem(menu, item) {
  const exportItem = typeof menu.querySelector === 'function'
    ? menu.querySelector(EXPORT_MENU_ITEM_SELECTOR)
    : null;
  if (exportItem && typeof menu.insertBefore === 'function') {
    const children = menu.children ? [...menu.children] : [];
    if (children.indexOf(item) === -1 || children.indexOf(item) !== children.indexOf(exportItem) - 1) {
      menu.insertBefore(item, exportItem);
    }
    return;
  }
  if (item.parentNode === menu) return;
  const deleteItem = typeof menu.querySelector === 'function'
    ? menu.querySelector('gem-menu-item[data-test-id="delete-button"]')
    : null;
  if (deleteItem && typeof menu.insertBefore === 'function') {
    menu.insertBefore(item, deleteItem);
  } else {
    menu.appendChild(item);
  }
}

function injectMenuItems() {
  if (typeof document.querySelectorAll !== 'function') return;
  const menus = document.querySelectorAll(
    'conversation-actions-icon gem-menu.conversation-actions-gem-menu, top-bar-actions gem-menu[role="menu"]'
  );
  for (const menu of menus) {
    const existing = typeof menu.querySelector === 'function'
      ? menu.querySelector(`.${MENU_ITEM_ID}, #${MENU_ITEM_ID}`)
      : null;
    if (existing) {
      positionMenuItem(menu, existing);
      continue;
    }
    const item = document.createElement('button');
    item.type = 'button';
    item.id = MENU_ITEM_ID;
    item.className = MENU_ITEM_ID;
    item.setAttribute('role', 'menuitem');
    item.appendChild(createActionIcon());
    const span = document.createElement('span');
    span.textContent = tr('btn_title');
    item.appendChild(span);
    item.addEventListener('click', ev => {
      ev.preventDefault?.();
      ev.stopPropagation?.();
      handleContinueInNewTask(menu);
    });
    positionMenuItem(menu, item);
  }
}

function removeInjectedMenuItems() {
  if (typeof document.querySelectorAll !== 'function') return;
  for (const item of document.querySelectorAll(`.${MENU_ITEM_ID}, #${MENU_ITEM_ID}`)) {
    item.remove();
  }
}

injectMenuItems();

const IGNORED_MUTATION_CONTAINERS =
  '#gdu-export-modal, #gdu-export-toast, #gdu-continue-task-toast, model-response, message-content, spark-thinking-steps, thinking-dots-animation, user-query';

function scheduleInjectMenuItems() {
  if (disposed || menuInjectTimer) return;
  menuInjectTimer = trackTimeout(() => {
    menuInjectTimer = null;
    if (!disposed) injectMenuItems();
  }, 80);
}

function hasRelevantMenuMutation(mutations) {
  if (!Array.isArray(mutations)) return true;
  for (let i = 0; i < mutations.length; i++) {
    const m = mutations[i];
    if (!m || !m.addedNodes || m.addedNodes.length === 0) continue;
    const target = m.target && m.target.nodeType === 1 ? m.target : m.target?.parentElement;
    if (target && typeof target.closest === 'function') {
      try {
        if (target.closest(IGNORED_MUTATION_CONTAINERS)) continue;
      } catch {}
    }
    for (let j = 0; j < m.addedNodes.length; j++) {
      if (m.addedNodes[j]?.nodeType === 1) return true;
    }
  }
  return false;
}

const observeTarget = document.body || document.documentElement;
if (typeof MutationObserver === 'function' && observeTarget) {
  observer = new MutationObserver(mutations => {
    if (hasRelevantMenuMutation(mutations)) {
      scheduleInjectMenuItems();
    }
  });
  observer.observe(observeTarget, {childList: true, subtree: true});
}

// Resume pending handoff after a full-page navigation fallback.
const pending = readPendingHandoff();
if (pending && isNewAppRoute(pending.userPrefix)) {
  handoffInProgress = true;
  applyPendingHandoff(pending).finally(() => {
    handoffInProgress = false;
  });
}

geminiUserscript.log('mounted continue-in-new-task menu integration');

return () => {
  disposed = true;
  for (const id of pendingTimers) {
    clearTimeout(id);
  }
  pendingTimers.clear();
  menuInjectTimer = null;
  if (observer) {
    observer.disconnect();
    observer = null;
  }
  removeInjectedMenuItems();
  clearToast();
  removeStyles();
};
