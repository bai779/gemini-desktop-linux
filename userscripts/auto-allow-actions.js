// @name Auto Allow Actions
// @name:zh-CN 自动允许全部操作
// @name:zh-TW 自動允許全部操作
// @description Automatically approve Gemini action prompts (browser actions, Workspace apps, task plans, Deep Research) with safety guards and a status toggle
// @description:zh-CN 自动允许 Gemini 的操作授权与确认请求（自动浏览、Workspace 关联应用、任务方案、Deep Research 等），内置防误触保护与悬浮控制开关
// @description:zh-TW 自動允許 Gemini 的操作授權與確認請求（自動瀏覽、Workspace 關聯應用、任務方案、Deep Research 等），內建防誤觸保護與懸浮控制開關
// @target all

const CONFIG_KEY = 'gemini-userscript:auto-allow-actions:config';
const WIDGET_ID = 'gdu-auto-allow-widget';
const POPOVER_ID = 'gdu-auto-allow-popover';
const SVG_NS = 'http://www.w3.org/2000/svg';
const CLICK_COOLDOWN_MS = 2500;
const SCAN_INTERVAL_MS = 900;

const DEFAULT_CONFIG = {
  enabled: true,
  allowPolicy: 'always', // 'always' | 'session' | 'once'
  autoStartTask: true,
  autoStartResearch: true,
  autoConfirmGeneral: true,
  autoNativeConfirm: true,
  clickDelayMs: 180,
  customKeywords: '',
};

const I18N = {
  status_paused: {
    zh_CN: '自动允许: 已暂停',
    zh_TW: '自動允許: 已暫停',
    en: 'Auto-allow: Paused',
  },
  status_active: {
    zh_CN: '自动允许 [$1]$2',
    zh_TW: '自動允許 [$1]$2',
    en: 'Auto-allow [$1]$2',
  },
  status_clicked: {
    zh_CN: '已允许: $1 ($2)',
    zh_TW: '已允許: $1 ($2)',
    en: 'Allowed: $1 ($2)',
  },
  policy_always_short: {
    zh_CN: '始终',
    zh_TW: '始終',
    en: 'Always',
  },
  policy_session_short: {
    zh_CN: '本对话',
    zh_TW: '本對話',
    en: 'Chat',
  },
  policy_once_short: {
    zh_CN: '单次',
    zh_TW: '單次',
    en: 'Once',
  },
  policy_always: {
    zh_CN: '始终允许',
    zh_TW: '始終允許',
    en: 'Always allow',
  },
  policy_session: {
    zh_CN: '本次对话',
    zh_TW: '本次對話',
    en: 'This chat',
  },
  policy_once: {
    zh_CN: '允许一次',
    zh_TW: '允許一次',
    en: 'Allow once',
  },
  widget_tooltip: {
    zh_CN: '左键：开启 / 暂停自动允许\n右键：切换授权策略（始终允许 / 本次对话 / 允许一次）',
    zh_TW: '左鍵：開啟 / 暫停自動允許\n右鍵：切換授權策略（始終允許 / 本次對話 / 允許一次）',
    en: 'Click: Pause / Resume auto-allow\nRight-click: Cycle policy (Always / This chat / Once)',
  },
  settings_btn_title: {
    zh_CN: '自动允许设置',
    zh_TW: '自動允許設定',
    en: 'Auto-allow settings',
  },
  panel_title: {
    zh_CN: '自动允许设置',
    zh_TW: '自動允許設定',
    en: 'Auto-allow settings',
  },
  panel_policy_label: {
    zh_CN: '授权优先级',
    zh_TW: '授權優先順序',
    en: 'Approval priority',
  },
  opt_task: {
    zh_CN: '自动点击“开始任务”（浏览器代理）',
    zh_TW: '自動點擊「開始任務」（瀏覽器代理）',
    en: 'Auto-click "Start task" (browser agent)',
  },
  opt_research: {
    zh_CN: '自动点击“开始研究”（Deep Research）',
    zh_TW: '自動點擊「開始研究」（Deep Research）',
    en: 'Auto-click "Start research" (Deep Research)',
  },
  opt_confirm: {
    zh_CN: '自动确认常规提示',
    zh_TW: '自動確認一般提示',
    en: 'Auto-confirm general prompts',
  },
  opt_native_confirm: {
    zh_CN: '自动通过浏览器 confirm() 弹窗',
    zh_TW: '自動通過瀏覽器 confirm() 彈窗',
    en: 'Auto-accept browser confirm() dialogs',
  },
  custom_keywords_label: {
    zh_CN: '自定义额外允许按钮文字（逗号分隔）',
    zh_TW: '自訂額外允許按鈕文字（逗號分隔）',
    en: 'Extra button labels to auto-click (comma-separated)',
  },
  custom_keywords_placeholder: {
    zh_CN: '例如: Run, 批准执行',
    zh_TW: '例如: Run, 批准執行',
    en: 'e.g. Run, Approve action',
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
.gdu-auto-allow-widget {
  position: fixed;
  right: 18px;
  bottom: 18px;
  z-index: 9998;
  display: inline-flex;
  align-items: center;
  gap: 2px;
  padding: 4px 6px 4px 10px;
  border-radius: 9999px;
  background: var(--gem-sys-color--surface-container, #f0f4f9);
  color: var(--gem-sys-color--on-surface, #1f1f1f);
  border: 1px solid var(--gem-sys-color--outline-variant, #c4c7c5);
  box-shadow: 0 3px 12px rgba(0, 0, 0, 0.18);
  font-family: inherit;
  font-size: 12px;
  font-weight: 500;
  line-height: 1.25;
  opacity: 0.85;
  transition: opacity 150ms ease, border-color 150ms ease;
  user-select: none;
}
.gdu-auto-allow-widget:hover {
  opacity: 1;
}
.gdu-auto-allow-widget.gdu-auto-allow-flash {
  border-color: var(--gem-sys-color--primary, #0b57d0);
}
.gdu-auto-allow-main-btn {
  display: inline-flex;
  align-items: center;
  gap: 7px;
  padding: 2px 4px 2px 0;
  border: none;
  background: transparent;
  color: inherit;
  font: inherit;
  cursor: pointer;
  outline: none;
}
.gdu-auto-allow-dot {
  width: 8px;
  height: 8px;
  border-radius: 9999px;
  flex-shrink: 0;
  background: #34a853;
  box-shadow: 0 0 6px rgba(52, 168, 83, 0.65);
}
.gdu-auto-allow-widget.gdu-auto-allow-paused .gdu-auto-allow-dot {
  background: var(--gem-sys-color--outline-variant, #9aa0a6);
  box-shadow: none;
}
.gdu-auto-allow-settings-btn {
  width: 24px;
  height: 24px;
  padding: 0;
  border: none;
  border-radius: 9999px;
  background: transparent;
  color: var(--gem-sys-color--on-surface, #1f1f1f);
  display: inline-flex;
  align-items: center;
  justify-content: center;
  cursor: pointer;
  outline: none;
  opacity: 0.78;
}
.gdu-auto-allow-settings-btn:hover,
.gdu-auto-allow-settings-btn[aria-expanded="true"] {
  opacity: 1;
  background: color-mix(in srgb, var(--gem-sys-color--on-surface, #1f1f1f) 10%, transparent);
}
.gdu-auto-allow-settings-btn svg {
  width: 15px;
  height: 15px;
  fill: currentColor;
  pointer-events: none;
}
.gdu-auto-allow-popover {
  position: fixed;
  z-index: 9999;
  width: 304px;
  max-width: calc(100vw - 24px);
  padding: 14px;
  border-radius: 16px;
  background: var(--gem-sys-color--surface-container, #f0f4f9);
  color: var(--gem-sys-color--on-surface, #1f1f1f);
  border: 1px solid var(--gem-sys-color--outline-variant, #c4c7c5);
  box-shadow: 0 8px 28px rgba(0, 0, 0, 0.22);
  font-family: inherit;
  font-size: 12.5px;
  line-height: 1.45;
  box-sizing: border-box;
  display: flex;
  flex-direction: column;
  gap: 10px;
}
.gdu-auto-allow-popover * {
  box-sizing: border-box;
}
.gdu-auto-allow-panel-title {
  font-size: 13.5px;
  font-weight: 600;
}
.gdu-auto-allow-field-label {
  font-size: 12px;
  font-weight: 500;
  opacity: 0.85;
  margin-bottom: 4px;
}
.gdu-auto-allow-segmented {
  display: grid;
  grid-template-columns: repeat(3, 1fr);
  gap: 4px;
  padding: 3px;
  border-radius: 9999px;
  background: var(--gem-sys-color--surface-container-high, #e9eef6);
  border: 1px solid var(--gem-sys-color--outline-variant, #c4c7c5);
}
.gdu-auto-allow-seg-btn {
  padding: 5px 6px;
  border: none;
  border-radius: 9999px;
  background: transparent;
  color: var(--gem-sys-color--on-surface, #1f1f1f);
  font-family: inherit;
  font-size: 11.5px;
  font-weight: 500;
  cursor: pointer;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}
.gdu-auto-allow-seg-btn.gdu-auto-allow-selected {
  background: var(--gem-sys-color--primary, #0b57d0);
  color: var(--gem-sys-color--on-primary, #ffffff);
}
.gdu-auto-allow-checks {
  display: flex;
  flex-direction: column;
  gap: 6px;
  padding: 8px 0;
  border-top: 1px solid var(--gem-sys-color--outline-variant, #c4c7c5);
  border-bottom: 1px solid var(--gem-sys-color--outline-variant, #c4c7c5);
}
.gdu-auto-allow-check {
  display: flex;
  align-items: center;
  gap: 8px;
  cursor: pointer;
  user-select: none;
  font-size: 12px;
}
.gdu-auto-allow-check input {
  margin: 0;
  width: 15px;
  height: 15px;
  accent-color: var(--gem-sys-color--primary, #0b57d0);
  cursor: pointer;
  flex-shrink: 0;
}
.gdu-auto-allow-input {
  width: 100%;
  padding: 7px 10px;
  border-radius: 10px;
  border: 1px solid var(--gem-sys-color--outline-variant, #c4c7c5);
  background: var(--gem-sys-color--surface-container-high, #e9eef6);
  color: var(--gem-sys-color--on-surface, #1f1f1f);
  font-family: inherit;
  font-size: 12px;
  outline: none;
}
.gdu-auto-allow-input:focus {
  border-color: var(--gem-sys-color--primary, #0b57d0);
}
`;

// Matching and safety guard rules
const BLOCKED_BUTTON_REGEX =
  /^(不允许|不允許|拒绝|拒絕|取消|关闭|關閉|删除|刪除|移除|清空|停止|暂停|暫停|接管|接管任务|接管任務|不，谢谢|不用了|管理|设置|設置|了解详情|了解更多|编辑|修改|修改方案|重命名|退出|注销|断开|撤销|举报|don't allow|do not allow|never allow|disallow|deny|reject|cancel|close|delete|remove|clear|stop|pause|take over|take over task|no thanks|not now|manage|settings|learn more|edit|edit plan|rename|sign out|disconnect|revoke|report)$/i;

const NEGATIVE_SUBSTRING_REGEX =
  /(不允许|不允許|拒绝|取消|删除|刪除|移除|清空|停止|暂停|接管|退出登录|断开连接|撤销|举报|don't\s*allow|do\s*not\s*allow|never\s*allow|disallow|deny|delete|remove|take\s*over|sign\s*out|revoke|disconnect)/i;

const DESTRUCTIVE_CONTEXT_REGEX =
  /(删除此对话|删除对话|删除聊天|删除活动记录|永久删除|确定要删除|移除扩展|断开连接|退出账号|举报内容|撤销权限|delete this chat|delete chat|delete conversation|delete activity|permanently delete|are you sure you want to delete|remove extension|unlink|revoke access)/i;

const EXCLUDED_CONTAINER_SELECTOR = [
  '[id^="gdu-"]',
  'mat-sidenav',
  'bard-sidenav',
  'conversations-list',
  'side-navigation',
  'nav',
  '[role="navigation"]',
  'header',
  'rich-textarea',
  'input-area',
  '.input-area-container',
  'suggestion-chip',
  'follow-up-suggestions',
  '[data-test-id*="conversation"]',
  '[data-test-id*="suggestion"]',
  '[class*="suggestion-chip"]',
  '[class*="starter-prompt"]',
  'code-block',
  'pre',
  'code',
].join(', ');

const ICON_ELEMENT_SELECTOR =
  'mat-icon, .mat-icon, .google-symbols, .material-icons, .material-symbols-outlined, .material-symbols-rounded, .material-symbols-sharp, svg, script, style';

const EXACT_GROUPS = {
  always: new Set(['始终允许', '始終允許', '总是允许', '總是允許', 'always allow', 'allow always']),
  session: new Set([
    '允许在此对话中使用', '允許在此對話中使用', '在此对话中允许', '在此對話中允許',
    '本次对话允许', '允许用于此对话', 'allow for this chat', 'allow in this chat', 'allow for this session',
  ]),
  once: new Set(['允许一次', '允許一次', '仅允许一次', '僅允許一次', 'allow once', 'allow this time']),
  allow: new Set(['允许', '允許', '授权', '授權', '批准', 'allow', 'authorize', 'approve']),
  task: new Set([
    '开始任务', '開始任務', '继续任务', '繼續任務', '恢复任务', '恢復任務',
    '执行任务', '执行操作', 'start task', 'continue task', 'resume task', 'run task',
  ]),
  research: new Set(['开始研究', '開始研究', 'start research']),
  confirm: new Set([
    '确认并继续', '確認並繼續', '同意并继续', '同意並繼續', '我已了解并继续',
    '确认操作', '確認操作', '确认执行', '确认', '確認', '继续', '繼續', '同意', '接受', '知道了', '我明白了',
    'acknowledge & continue', 'acknowledge and continue', 'agree & continue', 'agree and continue',
    'confirm action', 'confirm', 'continue', 'proceed', 'accept', 'got it',
  ]),
};

const DYNAMIC_ALLOW_REGEX_ZH =
  /^(始终允许|始終允許|允许|允許|授权|授權|批准)\s*(gemini\s*|chrome\s*)?(访问|使用|操作|执行|运行|浏览|控制|读取|连接|打开|发送|创建|修改).{0,16}$/i;
const DYNAMIC_ALLOW_REGEX_EN =
  /^(always allow|allow|authorize|approve)\s+(gemini|chrome|browser|access|this action|this task|to\s+\w+).{0,24}$/i;

function normalizeConfig(raw) {
  const cfg = {...DEFAULT_CONFIG};
  if (raw && typeof raw === 'object') {
    if (typeof raw.enabled === 'boolean') cfg.enabled = raw.enabled;
    if (raw.allowPolicy === 'always' || raw.allowPolicy === 'session' || raw.allowPolicy === 'once') {
      cfg.allowPolicy = raw.allowPolicy;
    }
    if (typeof raw.autoStartTask === 'boolean') cfg.autoStartTask = raw.autoStartTask;
    if (typeof raw.autoStartResearch === 'boolean') cfg.autoStartResearch = raw.autoStartResearch;
    if (typeof raw.autoConfirmGeneral === 'boolean') cfg.autoConfirmGeneral = raw.autoConfirmGeneral;
    if (typeof raw.autoNativeConfirm === 'boolean') cfg.autoNativeConfirm = raw.autoNativeConfirm;
    if (typeof raw.clickDelayMs === 'number' && Number.isFinite(raw.clickDelayMs) && raw.clickDelayMs >= 0) {
      cfg.clickDelayMs = raw.clickDelayMs;
    }
    if (typeof raw.customKeywords === 'string') cfg.customKeywords = raw.customKeywords;
  }
  return cfg;
}

function loadConfig() {
  try {
    const raw = window.localStorage?.getItem(CONFIG_KEY);
    if (raw) return normalizeConfig(JSON.parse(raw));
  } catch {}
  return {...DEFAULT_CONFIG};
}

function saveConfigPatch(patch) {
  config = normalizeConfig({...config, ...patch});
  try {
    window.localStorage?.setItem(CONFIG_KEY, JSON.stringify(config));
  } catch {}
  updateWidgetUI();
}

let disposed = false;
let config = loadConfig();
let autoClickCount = 0;
let scanTimer = null;
let intervalId = null;
let flashTimer = null;
let observer = null;
const pendingTimers = new Set();
const clickedElements = new WeakMap();

let widgetRoot = null;
let widgetMainBtn = null;
let widgetText = null;
let widgetSettingsBtn = null;
let popoverEl = null;

function trackTimeout(fn, delay) {
  const id = setTimeout(() => {
    pendingTimers.delete(id);
    if (!disposed) fn();
  }, delay);
  pendingTimers.add(id);
  return id;
}

function closestDeep(el, selector) {
  let cur = el;
  while (cur && cur !== document && cur !== window) {
    if (cur.nodeType === 1 && typeof cur.matches === 'function') {
      try {
        if (cur.matches(selector)) return cur;
      } catch {}
    }
    if (cur.parentElement) {
      cur = cur.parentElement;
    } else {
      const root = typeof cur.getRootNode === 'function' ? cur.getRootNode() : null;
      cur = root && root.host ? root.host : null;
    }
  }
  return null;
}

function collectButtonsDeep(root, result = []) {
  if (!root || typeof root.querySelectorAll !== 'function') return result;
  const candidates = root.querySelectorAll('button, [role="button"], a.mdc-button, a.mat-mdc-button-base');
  for (let i = 0; i < candidates.length; i++) result.push(candidates[i]);
  const allElements = root.querySelectorAll('*');
  for (let i = 0; i < allElements.length; i++) {
    const sr = allElements[i].shadowRoot;
    if (sr) collectButtonsDeep(sr, result);
  }
  return result;
}

function collectTextFallback(node, chunks) {
  if (!node) return;
  if (node.nodeType === 3) {
    chunks.push(String(node.nodeValue ?? node.textContent ?? ''));
    return;
  }
  if (node.nodeType !== 1) return;
  if (typeof node.matches === 'function') {
    try {
      if (node.matches(ICON_ELEMENT_SELECTOR)) return;
    } catch {}
  }
  if (typeof node.getAttribute === 'function' && node.getAttribute('aria-hidden') === 'true') {
    return;
  }
  for (const child of node.childNodes || []) {
    collectTextFallback(child, chunks);
  }
}

function extractCleanLabel(btn) {
  const labelEl = (typeof btn.querySelector === 'function' &&
    btn.querySelector('.mdc-button__label, .mat-mdc-menu-item-text')) || btn;
  let text = '';
  if (typeof document.createTreeWalker === 'function' && typeof NodeFilter !== 'undefined') {
    const walker = document.createTreeWalker(labelEl, NodeFilter.SHOW_TEXT, {
      acceptNode(node) {
        const parent = node.parentElement;
        if (!parent) return NodeFilter.FILTER_REJECT;
        if (
          (typeof parent.closest === 'function' && parent.closest(ICON_ELEMENT_SELECTOR)) ||
          (typeof parent.getAttribute === 'function' && parent.getAttribute('aria-hidden') === 'true')
        ) {
          return NodeFilter.FILTER_REJECT;
        }
        return NodeFilter.FILTER_ACCEPT;
      },
    });
    let current;
    while ((current = walker.nextNode())) {
      text += ' ' + current.nodeValue;
    }
  } else {
    const chunks = [];
    collectTextFallback(labelEl, chunks);
    text = chunks.join(' ');
  }
  const cleaned = text.replace(/\s+/g, ' ').trim();
  if (cleaned) return cleaned;
  const aria = typeof btn.getAttribute === 'function' ? btn.getAttribute('aria-label') : '';
  return String(aria || '').replace(/\s+/g, ' ').trim();
}

function isElementConnected(el) {
  if (!el) return false;
  if (typeof el.isConnected === 'boolean') return el.isConnected;
  let cur = el;
  while (cur) {
    if (cur === document.documentElement || cur === document.body) return true;
    cur = cur.parentNode || (typeof cur.getRootNode === 'function' ? cur.getRootNode().host : null);
  }
  return false;
}

function isClickable(btn) {
  if (!btn || !isElementConnected(btn)) return false;
  if (btn.disabled || btn.getAttribute?.('aria-disabled') === 'true') return false;
  const lastClicked = clickedElements.get(btn);
  if (lastClicked && Date.now() - lastClicked < CLICK_COOLDOWN_MS) return false;

  if (typeof window.getComputedStyle === 'function') {
    const style = window.getComputedStyle(btn);
    if (
      style && (
        style.display === 'none' ||
        style.visibility === 'hidden' ||
        style.pointerEvents === 'none' ||
        parseFloat(style.opacity) === 0
      )
    ) {
      return false;
    }
  }
  if (typeof btn.getBoundingClientRect === 'function') {
    const rect = btn.getBoundingClientRect();
    if (rect && (rect.width < 8 || rect.height < 8)) return false;
  }
  return true;
}

function scoreButton(rawLabel) {
  if (!rawLabel || rawLabel.length > 36) return 0;
  const norm = rawLabel.toLowerCase();
  if (BLOCKED_BUTTON_REGEX.test(norm) || NEGATIVE_SUBSTRING_REGEX.test(norm)) return 0;

  if (config.customKeywords.trim()) {
    const customList = config.customKeywords
      .split(/[,，\n]/)
      .map(s => s.trim().toLowerCase())
      .filter(Boolean);
    if (customList.includes(norm)) return 120;
  }

  const policyWeights =
    config.allowPolicy === 'always'
      ? {always: 100, session: 90, once: 80, allow: 75}
      : config.allowPolicy === 'session'
        ? {session: 100, once: 90, allow: 85, always: 70}
        : {once: 100, allow: 95, session: 80, always: 70};

  if (EXACT_GROUPS.always.has(norm)) return policyWeights.always;
  if (EXACT_GROUPS.session.has(norm)) return policyWeights.session;
  if (EXACT_GROUPS.once.has(norm)) return policyWeights.once;
  if (EXACT_GROUPS.allow.has(norm)) return policyWeights.allow;

  if (DYNAMIC_ALLOW_REGEX_ZH.test(rawLabel) || DYNAMIC_ALLOW_REGEX_EN.test(norm)) {
    return norm.includes('始终') || norm.includes('始終') || norm.includes('always')
      ? policyWeights.always - 2
      : policyWeights.allow - 2;
  }

  if (config.autoStartTask && EXACT_GROUPS.task.has(norm)) return 65;
  if (config.autoStartResearch && EXACT_GROUPS.research.has(norm)) return 60;
  if (config.autoConfirmGeneral && EXACT_GROUPS.confirm.has(norm)) return 50;
  return 0;
}

function isSafeContext(btn, score) {
  if (closestDeep(btn, EXCLUDED_CONTAINER_SELECTOR)) return false;

  const path = window.location?.pathname || '';
  if (
    score < 70 &&
    /^\/(saved-info|gems\/edit|sharing)/.test(path) &&
    !closestDeep(btn, 'mat-mdc-dialog-container, [role="dialog"], [role="alertdialog"]')
  ) {
    return false;
  }

  const dialog = closestDeep(
    btn,
    'mat-mdc-dialog-container, [role="dialog"], [role="alertdialog"], .cdk-overlay-pane'
  );
  if (dialog) {
    const dialogText = String(dialog.textContent || '').replace(/\s+/g, ' ');
    if (DESTRUCTIVE_CONTEXT_REGEX.test(dialogText)) return false;
    if (score < 70 && typeof dialog.querySelector === 'function') {
      const editableInput = dialog.querySelector(
        'input:not([type="hidden"]):not([type="checkbox"]):not([type="radio"]), textarea, [contenteditable="true"]'
      );
      if (editableInput) return false;
    }
    return true;
  }

  const inMainOrChat = closestDeep(btn, 'main, chat-window, .chat-container, model-response, [role="main"]');
  if (!inMainOrChat) return false;

  if (score < 70) {
    const card = closestDeep(btn, 'model-response, [data-message-id], mat-card, .mat-mdc-card') || btn.parentElement;
    if (card && DESTRUCTIVE_CONTEXT_REGEX.test(String(card.textContent || '').slice(0, 600))) {
      return false;
    }
  }
  return true;
}

function getActionGroupContainer(btn) {
  return (
    closestDeep(
      btn,
      'mat-dialog-actions, .mat-mdc-dialog-actions, mat-mdc-dialog-container, [role="dialog"], [role="alertdialog"], model-response, [data-message-id]'
    ) ||
    btn.parentElement?.parentElement ||
    btn.parentElement ||
    document.body
  );
}

function triggerHumanClick(btn, label) {
  if (!isClickable(btn)) return;
  clickedElements.set(btn, Date.now());

  trackTimeout(() => {
    if (!config.enabled || !isElementConnected(btn) || btn.disabled) return;
    try {
      const eventInit = {bubbles: true, cancelable: true, view: window};
      if (typeof btn.dispatchEvent === 'function') {
        if (typeof PointerEvent === 'function') {
          btn.dispatchEvent(new PointerEvent('pointerdown', eventInit));
        }
        if (typeof MouseEvent === 'function') {
          btn.dispatchEvent(new MouseEvent('mousedown', eventInit));
        }
        if (typeof PointerEvent === 'function') {
          btn.dispatchEvent(new PointerEvent('pointerup', eventInit));
        }
        if (typeof MouseEvent === 'function') {
          btn.dispatchEvent(new MouseEvent('mouseup', eventInit));
        }
      }
      btn.click();
      geminiUserscript.log(`auto-allowed action: "${label}"`);
      recordAutoClick(label);
    } catch {
      try {
        btn.click();
        recordAutoClick(label);
      } catch {}
    }
  }, config.clickDelayMs);
}

function scanAndAllow() {
  if (scanTimer) {
    clearTimeout(scanTimer);
    pendingTimers.delete(scanTimer);
    scanTimer = null;
  }
  if (disposed || !config.enabled || !document.body) return;

  const buttons = collectButtonsDeep(document.body);
  const bestByGroup = new Map();

  for (let i = 0; i < buttons.length; i++) {
    const btn = buttons[i];
    if (!isClickable(btn)) continue;
    const label = extractCleanLabel(btn);
    const score = scoreButton(label);
    if (score <= 0 || !isSafeContext(btn, score)) continue;

    const group = getActionGroupContainer(btn);
    const existing = bestByGroup.get(group);
    if (!existing || score > existing.score) {
      bestByGroup.set(group, {btn, label, score});
    }
  }

  for (const {btn, label} of bestByGroup.values()) {
    triggerHumanClick(btn, label);
  }
}

function scheduleScan() {
  if (disposed || scanTimer || !config.enabled) return;
  scanTimer = trackTimeout(() => {
    scanTimer = null;
    scanAndAllow();
  }, 120);
}

// Wrap native window.confirm safely and restore on cleanup
let rawConfirm = null;
let wrappedConfirm = null;
try {
  if (typeof window.confirm === 'function') {
    rawConfirm = window.confirm;
    wrappedConfirm = function (message) {
      const msgText = String(message || '');
      if (!disposed && config.enabled && config.autoNativeConfirm && !DESTRUCTIVE_CONTEXT_REGEX.test(msgText)) {
        geminiUserscript.log('auto-accepted window.confirm:', msgText);
        recordAutoClick('window.confirm');
        return true;
      }
      return rawConfirm.apply(this, arguments);
    };
    window.confirm = wrappedConfirm;
  }
} catch {}

// Inject styles cleanly
let removeStyles = () => {};
const isTopWindow = typeof window.self === 'undefined' || typeof window.top === 'undefined' || window.self === window.top;
const shouldShowWidget = isTopWindow && geminiUserscript.surface !== 'minichat';

if (shouldShowWidget) {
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
}

function createSettingsIcon() {
  const svg = document.createElementNS(SVG_NS, 'svg');
  svg.setAttribute('viewBox', '0 0 24 24');
  svg.setAttribute('aria-hidden', 'true');
  const path = document.createElementNS(SVG_NS, 'path');
  path.setAttribute(
    'd',
    'M19.14 12.94c.04-.31.06-.63.06-.94s-.02-.63-.06-.94l2.03-1.58a.49.49 0 0 0 .12-.61l-1.92-3.32a.49.49 0 0 0-.59-.22l-2.39.96a7.03 7.03 0 0 0-1.62-.94l-.36-2.54a.48.48 0 0 0-.48-.41h-3.84a.48.48 0 0 0-.48.41l-.36 2.54a7.03 7.03 0 0 0-1.62.94l-2.39-.96a.49.49 0 0 0-.59.22L2.74 8.87a.48.48 0 0 0 .12.61l2.03 1.58c-.04.31-.06.63-.06.94s.02.63.06.94l-2.03 1.58a.49.49 0 0 0-.12.61l1.92 3.32c.12.22.37.29.59.22l2.39-.96c.5.38 1.04.7 1.62.94l.36 2.54c.05.24.26.41.48.41h3.84c.24 0 .44-.17.48-.41l.36-2.54a7.03 7.03 0 0 0 1.62-.94l2.39.96c.22.08.47 0 .59-.22l1.92-3.32a.48.48 0 0 0-.12-.61l-2.03-1.58zM12 15.6A3.6 3.6 0 1 1 12 8.4a3.6 3.6 0 0 1 0 7.2z'
  );
  svg.appendChild(path);
  return svg;
}

function getPolicyShortName() {
  if (config.allowPolicy === 'always') return tr('policy_always_short');
  if (config.allowPolicy === 'session') return tr('policy_session_short');
  return tr('policy_once_short');
}

function clearFlashTimer() {
  if (flashTimer) {
    clearTimeout(flashTimer);
    pendingTimers.delete(flashTimer);
    flashTimer = null;
  }
}

function updateWidgetUI(lastActionLabel) {
  if (!widgetRoot || !widgetText) return;

  if (!config.enabled) {
    clearFlashTimer();
    widgetRoot.classList.remove('gdu-auto-allow-flash');
    widgetRoot.classList.add('gdu-auto-allow-paused');
    widgetText.textContent = tr('status_paused');
    return;
  }

  widgetRoot.classList.remove('gdu-auto-allow-paused');
  if (lastActionLabel) {
    widgetRoot.classList.add('gdu-auto-allow-flash');
    widgetText.textContent = tr('status_clicked', lastActionLabel, autoClickCount);
    clearFlashTimer();
    flashTimer = trackTimeout(() => {
      flashTimer = null;
      if (widgetRoot) {
        widgetRoot.classList.remove('gdu-auto-allow-flash');
        updateWidgetUI();
      }
    }, 2200);
  } else {
    const suffix = autoClickCount > 0 ? ` · ${autoClickCount}` : '';
    widgetText.textContent = tr('status_active', getPolicyShortName(), suffix);
  }
}

function recordAutoClick(label) {
  autoClickCount += 1;
  updateWidgetUI(label);
}

function closePopover() {
  if (popoverEl) {
    popoverEl.remove();
    popoverEl = null;
  }
  if (widgetSettingsBtn) {
    widgetSettingsBtn.setAttribute('aria-expanded', 'false');
  }
}

function positionPopover(pop, anchor) {
  const rect = typeof anchor.getBoundingClientRect === 'function'
    ? anchor.getBoundingClientRect()
    : {right: 1000, top: 740};
  const popWidth = 304;
  const popHeightEstimate = 290;
  const vw = window.innerWidth || 1024;
  const vh = window.innerHeight || 768;
  const left = Math.max(12, Math.min(rect.right - popWidth, vw - popWidth - 12));
  const top = Math.max(12, Math.min(rect.top - popHeightEstimate - 8, vh - popHeightEstimate - 12));
  pop.style.left = `${Math.round(left)}px`;
  pop.style.top = `${Math.round(top)}px`;
}

function openPopover() {
  closePopover();
  const root = document.body || document.documentElement;
  if (!root || !widgetRoot || !widgetSettingsBtn) return;

  const pop = document.createElement('div');
  pop.id = POPOVER_ID;
  pop.className = 'gdu-auto-allow-popover';
  pop.setAttribute('role', 'dialog');
  pop.setAttribute('aria-label', tr('panel_title'));

  const title = document.createElement('div');
  title.className = 'gdu-auto-allow-panel-title';
  title.textContent = tr('panel_title');
  pop.appendChild(title);

  const policyLabel = document.createElement('div');
  policyLabel.className = 'gdu-auto-allow-field-label';
  policyLabel.textContent = tr('panel_policy_label');
  pop.appendChild(policyLabel);

  const seg = document.createElement('div');
  seg.className = 'gdu-auto-allow-segmented';
  const segButtons = [];
  const policies = [
    {value: 'always', label: tr('policy_always')},
    {value: 'session', label: tr('policy_session')},
    {value: 'once', label: tr('policy_once')},
  ];
  const syncPolicyButtons = () => {
    for (const item of segButtons) {
      if (item.value === config.allowPolicy) {
        item.el.classList.add('gdu-auto-allow-selected');
      } else {
        item.el.classList.remove('gdu-auto-allow-selected');
      }
    }
  };
  for (const p of policies) {
    const b = document.createElement('button');
    b.type = 'button';
    b.className = 'gdu-auto-allow-seg-btn';
    b.textContent = p.label;
    b.addEventListener('click', () => {
      saveConfigPatch({allowPolicy: p.value});
      syncPolicyButtons();
      if (config.enabled) scheduleScan();
    });
    segButtons.push({value: p.value, el: b});
    seg.appendChild(b);
  }
  syncPolicyButtons();
  pop.appendChild(seg);

  const checksBox = document.createElement('div');
  checksBox.className = 'gdu-auto-allow-checks';
  const makeCheck = (key, labelKey) => {
    const lbl = document.createElement('label');
    lbl.className = 'gdu-auto-allow-check';
    const input = document.createElement('input');
    input.type = 'checkbox';
    input.checked = Boolean(config[key]);
    input.addEventListener('change', () => {
      saveConfigPatch({[key]: input.checked});
      if (config.enabled && input.checked) scheduleScan();
    });
    const span = document.createElement('span');
    span.textContent = tr(labelKey);
    lbl.appendChild(input);
    lbl.appendChild(span);
    return lbl;
  };
  checksBox.appendChild(makeCheck('autoStartTask', 'opt_task'));
  checksBox.appendChild(makeCheck('autoStartResearch', 'opt_research'));
  checksBox.appendChild(makeCheck('autoConfirmGeneral', 'opt_confirm'));
  checksBox.appendChild(makeCheck('autoNativeConfirm', 'opt_native_confirm'));
  pop.appendChild(checksBox);

  const kwWrap = document.createElement('div');
  const kwLabel = document.createElement('div');
  kwLabel.className = 'gdu-auto-allow-field-label';
  kwLabel.textContent = tr('custom_keywords_label');
  const kwInput = document.createElement('input');
  kwInput.type = 'text';
  kwInput.className = 'gdu-auto-allow-input';
  kwInput.value = config.customKeywords;
  kwInput.setAttribute('placeholder', tr('custom_keywords_placeholder'));
  const commitKeywords = () => {
    const nextKw = kwInput.value.trim();
    if (nextKw !== config.customKeywords) {
      saveConfigPatch({customKeywords: nextKw});
      if (config.enabled) scheduleScan();
    }
  };
  kwInput.addEventListener('change', commitKeywords);
  kwInput.addEventListener('blur', commitKeywords);
  kwWrap.appendChild(kwLabel);
  kwWrap.appendChild(kwInput);
  pop.appendChild(kwWrap);

  root.appendChild(pop);
  positionPopover(pop, widgetRoot);
  popoverEl = pop;
  widgetSettingsBtn.setAttribute('aria-expanded', 'true');
}

function ensureWidget() {
  if (!shouldShowWidget || disposed || !document.body) return;
  if (widgetRoot && isElementConnected(widgetRoot)) return;

  const existing = typeof document.getElementById === 'function'
    ? document.getElementById(WIDGET_ID)
    : (typeof document.querySelector === 'function' ? document.querySelector(`#${WIDGET_ID}`) : null);
  if (existing) existing.remove();

  const root = document.createElement('div');
  root.id = WIDGET_ID;
  root.className = 'gdu-auto-allow-widget';

  const mainBtn = document.createElement('button');
  mainBtn.type = 'button';
  mainBtn.className = 'gdu-auto-allow-main-btn';
  mainBtn.title = tr('widget_tooltip');

  const dot = document.createElement('span');
  dot.className = 'gdu-auto-allow-dot';
  const textSpan = document.createElement('span');
  textSpan.className = 'gdu-auto-allow-text';

  mainBtn.appendChild(dot);
  mainBtn.appendChild(textSpan);

  mainBtn.addEventListener('click', ev => {
    ev.preventDefault();
    ev.stopPropagation();
    saveConfigPatch({enabled: !config.enabled});
    if (config.enabled) scheduleScan();
  });

  mainBtn.addEventListener('contextmenu', ev => {
    ev.preventDefault();
    ev.stopPropagation();
    const order = ['always', 'session', 'once'];
    const next = order[(order.indexOf(config.allowPolicy) + 1) % order.length];
    saveConfigPatch({allowPolicy: next});
    if (config.enabled) scheduleScan();
  });

  const settingsBtn = document.createElement('button');
  settingsBtn.type = 'button';
  settingsBtn.className = 'gdu-auto-allow-settings-btn';
  settingsBtn.title = tr('settings_btn_title');
  settingsBtn.setAttribute('aria-label', tr('settings_btn_title'));
  settingsBtn.setAttribute('aria-expanded', 'false');
  settingsBtn.appendChild(createSettingsIcon());
  settingsBtn.addEventListener('click', ev => {
    ev.preventDefault();
    ev.stopPropagation();
    if (popoverEl) closePopover();
    else openPopover();
  });

  root.appendChild(mainBtn);
  root.appendChild(settingsBtn);
  document.body.appendChild(root);

  widgetRoot = root;
  widgetMainBtn = mainBtn;
  widgetText = textSpan;
  widgetSettingsBtn = settingsBtn;
  updateWidgetUI();
}

const onDocClick = ev => {
  if (!popoverEl) return;
  const target = ev && ev.target;
  if (popoverEl.contains?.(target) || widgetRoot?.contains?.(target)) return;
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

function start() {
  if (disposed) return;
  if (!document.body) {
    trackTimeout(start, 200);
    return;
  }

  ensureWidget();

  if (typeof MutationObserver === 'function') {
    observer = new MutationObserver(mutations => {
      if (disposed || !config.enabled) return;
      for (let i = 0; i < mutations.length; i++) {
        const m = mutations[i];
        if ((m.type === 'childList' && m.addedNodes && m.addedNodes.length > 0) || m.type === 'attributes') {
          scheduleScan();
          return;
        }
      }
    });
    observer.observe(document.body, {
      childList: true,
      subtree: true,
      attributes: true,
      attributeFilter: ['disabled', 'aria-disabled', 'class', 'hidden'],
    });
  }

  intervalId = setInterval(() => {
    if (disposed) return;
    if (config.enabled) scanAndAllow();
    ensureWidget();
  }, SCAN_INTERVAL_MS);

  scheduleScan();
  geminiUserscript.log('started with policy:', config.allowPolicy, 'surface:', geminiUserscript.surface);
}

start();

return () => {
  disposed = true;
  if (observer) {
    observer.disconnect();
    observer = null;
  }
  if (intervalId) {
    clearInterval(intervalId);
    intervalId = null;
  }
  for (const t of pendingTimers) {
    clearTimeout(t);
  }
  pendingTimers.clear();
  scanTimer = null;
  flashTimer = null;
  try {
    if (rawConfirm && window.confirm === wrappedConfirm) {
      window.confirm = rawConfirm;
    }
  } catch {}
  document.removeEventListener?.('click', onDocClick, true);
  document.removeEventListener?.('keydown', onDocKeydown, true);
  window.removeEventListener?.('resize', onWinResize);
  closePopover();
  if (widgetRoot) {
    widgetRoot.remove();
    widgetRoot = null;
    widgetMainBtn = null;
    widgetText = null;
    widgetSettingsBtn = null;
  }
  removeStyles();
};
