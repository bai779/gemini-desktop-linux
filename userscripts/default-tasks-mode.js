// @name Default to Tasks Mode
// @name:zh-CN 默认使用任务模式
// @name:zh-TW 預設使用任務模式
// @description Automatically switch new conversations in the main window and Mini Chat to Tasks mode. You can still switch back to Chat mode manually at any time.
// @description:zh-CN 在主窗口和 Mini Chat 发起新对话时自动切换到“任务”模式，仍可随时手动切回“对话”模式。
// @description:zh-TW 在主視窗與 Mini Chat 發起新對話時自動切換至「任務」模式，仍可隨時手動切回「對話」模式。
// @target all

const TASKS_TEXT_RE = /^(tasks?|任务|任務)$/i;
const RETRY_DELAYS_MS = [120, 250, 500, 1000];

let disposed = false;
let observer = null;
let applyTimer = null;
let isAutoClicking = false;
let activeToggle = null;
let lastHref = '';
let handledToggles = new WeakSet();
let userOverriddenToggles = new WeakSet();
let retryCounts = new WeakMap();

const pendingTimers = new Set();
const unsubscribers = [];

function safeHref() {
  try {
    return typeof location?.href === 'string' ? location.href : '';
  } catch {
    return '';
  }
}

function trackTimeout(fn, delayMs) {
  if (disposed) return null;
  const id = setTimeout(() => {
    pendingTimers.delete(id);
    if (!disposed) fn();
  }, delayMs);
  pendingTimers.add(id);
  return id;
}

function clearTrackedTimeout(id) {
  if (!id) return;
  clearTimeout(id);
  pendingTimers.delete(id);
}

function isElementConnected(el) {
  if (!el) return false;
  if (typeof el.isConnected === 'boolean') return el.isConnected;
  return Boolean(document.body && document.body.contains(el));
}

function findTasksSegment(toggle) {
  const byValue = toggle.querySelector('gem-segmented-button[data-value="40"]');
  if (byValue) {
    return {seg: byValue, btn: byValue.querySelector('button') || byValue};
  }
  const segs = toggle.querySelectorAll('gem-segmented-button');
  for (const seg of segs) {
    const label = (seg.textContent || '').trim();
    if (TASKS_TEXT_RE.test(label)) {
      return {seg, btn: seg.querySelector('button') || seg};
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

function isTasksSegment(seg) {
  if (!seg) return false;
  if (seg.getAttribute?.('data-value') === '40') return true;
  return TASKS_TEXT_RE.test((seg.textContent || '').trim());
}

function resetSessionState() {
  handledToggles = new WeakSet();
  userOverriddenToggles = new WeakSet();
  retryCounts = new WeakMap();
  activeToggle = null;
  clearTrackedTimeout(applyTimer);
  applyTimer = null;
}

function scheduleApply(delayMs = 60) {
  if (disposed) return;
  clearTrackedTimeout(applyTimer);
  applyTimer = trackTimeout(() => {
    applyTimer = null;
    trySwitchToTasks();
  }, delayMs);
}

function trySwitchToTasks() {
  if (disposed) return;

  const currentHref = safeHref();
  if (currentHref !== lastHref) {
    lastHref = currentHref;
    resetSessionState();
  }

  const toggle = document.querySelector('chat-spark-toggle');
  if (!toggle) return;
  activeToggle = toggle;

  if (userOverriddenToggles.has(toggle) || handledToggles.has(toggle)) return;

  const target = findTasksSegment(toggle);
  if (!target) return;
  const {seg, btn} = target;

  if (isTasksSelected(seg, btn)) {
    handledToggles.add(toggle);
    return;
  }

  isAutoClicking = true;
  try {
    btn.click();
  } catch (err) {
    geminiUserscript.warn('failed to click Tasks mode button:', err?.message || err);
  } finally {
    isAutoClicking = false;
  }

  if (isTasksSelected(seg, btn)) {
    handledToggles.add(toggle);
    geminiUserscript.log('switched to Tasks mode on surface:', geminiUserscript.surface);
    return;
  }

  const attempt = retryCounts.get(toggle) || 0;
  if (attempt < RETRY_DELAYS_MS.length) {
    retryCounts.set(toggle, attempt + 1);
    trackTimeout(() => {
      if (disposed || userOverriddenToggles.has(toggle) || handledToggles.has(toggle)) return;
      if (isTasksSelected(seg, btn)) {
        handledToggles.add(toggle);
        geminiUserscript.log('switched to Tasks mode on surface:', geminiUserscript.surface);
        return;
      }
      trySwitchToTasks();
    }, RETRY_DELAYS_MS[attempt]);
  } else {
    handledToggles.add(toggle);
  }
}

function onDocClick(ev) {
  if (disposed || isAutoClicking) return;
  const target = ev?.target;
  if (!target || typeof target.closest !== 'function') return;
  const toggle = target.closest('chat-spark-toggle');
  if (!toggle) return;
  const seg = target.closest('gem-segmented-button');
  if (!seg || isTasksSegment(seg)) return;
  userOverriddenToggles.add(toggle);
  handledToggles.add(toggle);
}

function onPopState() {
  if (disposed) return;
  lastHref = safeHref();
  resetSessionState();
  scheduleApply(60);
}

function startObserver() {
  if (disposed || observer || typeof MutationObserver !== 'function') return;
  if (!document.body) {
    trackTimeout(startObserver, 100);
    return;
  }
  observer = new MutationObserver(() => {
    if (disposed) return;
    if (
      safeHref() === lastHref &&
      activeToggle &&
      isElementConnected(activeToggle) &&
      (handledToggles.has(activeToggle) || userOverriddenToggles.has(activeToggle))
    ) {
      return;
    }
    scheduleApply(60);
  });
  observer.observe(document.body, {childList: true, subtree: true});
}

lastHref = safeHref();
document.addEventListener?.('click', onDocClick, true);
window.addEventListener?.('popstate', onPopState);

try {
  const unsubReset = window.geminiNative?.onResetMiniChat?.(() => {
    if (disposed) return;
    lastHref = safeHref();
    resetSessionState();
    scheduleApply(80);
    trackTimeout(() => {
      if (!disposed) trySwitchToTasks();
    }, 250);
  });
  if (typeof unsubReset === 'function') unsubscribers.push(unsubReset);

  const unsubShown = window.geminiNative?.onMiniChatShown?.(() => {
    if (disposed) return;
    scheduleApply(60);
  });
  if (typeof unsubShown === 'function') unsubscribers.push(unsubShown);
} catch (err) {
  geminiUserscript.warn('failed to subscribe to Mini Chat events:', err?.message || err);
}

startObserver();
scheduleApply(60);

return () => {
  disposed = true;
  if (observer) {
    observer.disconnect();
    observer = null;
  }
  for (const id of pendingTimers) {
    clearTimeout(id);
  }
  pendingTimers.clear();
  applyTimer = null;
  document.removeEventListener?.('click', onDocClick, true);
  window.removeEventListener?.('popstate', onPopState);
  for (const unsub of unsubscribers) {
    try {
      unsub();
    } catch {}
  }
  unsubscribers.length = 0;
};
