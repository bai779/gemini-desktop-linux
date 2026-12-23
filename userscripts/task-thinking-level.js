// @name Task Thinking Level
// @name:zh-CN 任务模式思考程度
// @name:zh-TW 任務模式思考程度
// @description Unlock the native thinking level selector (Low / Medium / High) in Tasks mode by copying each model's Chat thinking policy in otAQ7b. Reloads Gemini pages when toggled.
// @description:zh-CN 为“任务”模式解锁官方原生的思考程度选择（低 / 中 / 高），将模型目录（otAQ7b）中对话模式的思考档位同步到任务模式。开启或关闭时会自动刷新页面生效。
// @description:zh-TW 為「任務」模式解鎖官方原生的思考程度選擇（低 / 中 / 高），將模型目錄（otAQ7b）中對話模式的思考檔位同步至任務模式。開啟或關閉時會自動重新整理頁面生效。
// @target all
// @run-at document-start

function isOtAQ7bUrl(rawUrl) {
  if (typeof rawUrl !== 'string' || !rawUrl) return false;
  try {
    const base = typeof location?.href === 'string' && location.href ? location.href : 'https://gemini.google.com';
    const url = new URL(rawUrl, base);
    if (!/\/_\/BardChatUi\/data\/batchexecute\/?$/.test(url.pathname)) return false;
    const rpcids = url.searchParams.get('rpcids');
    if (!rpcids) return false;
    return rpcids.split(',').some(id => id.trim() === 'otAQ7b');
  } catch {
    return false;
  }
}

function patchOtAQ7bPayload(payload) {
  if (!Array.isArray(payload) || !Array.isArray(payload[24]) || !Array.isArray(payload[24][1])) {
    return {changed: false, unlocked: 0};
  }
  const entries = payload[24][1];
  const chatPolicies = new Map();

  for (const entry of entries) {
    if (!Array.isArray(entry)) continue;
    const header = entry[0];
    const surfaces = entry[3];
    const levels = entry[1];
    if (!Array.isArray(header) || !Array.isArray(surfaces) || !surfaces.includes(1)) continue;
    const mode = header[1];
    if (typeof mode !== 'number' || mode <= 0 || header[14]) continue;
    if (!Array.isArray(levels) || levels.length <= 1) continue;
    const variant = typeof header[3] === 'string' ? header[3] : '';
    chatPolicies.set(`${mode}:${variant}`, {
      levels,
      style: header[15],
      title: header[16],
    });
  }

  let unlocked = 0;
  for (const entry of entries) {
    if (!Array.isArray(entry)) continue;
    const header = entry[0];
    const surfaces = entry[3];
    if (!Array.isArray(header) || !Array.isArray(surfaces)) continue;
    if (!surfaces.includes(2) || surfaces.includes(1)) continue;
    const mode = header[1];
    if (typeof mode !== 'number' || mode <= 0 || header[14]) continue;
    const variant = typeof header[3] === 'string' ? header[3] : '';
    const chat = chatPolicies.get(`${mode}:${variant}`);
    if (!chat) continue;
    if (Array.isArray(entry[1]) && entry[1].length >= chat.levels.length) continue;

    entry[1] = JSON.parse(JSON.stringify(chat.levels));
    if (chat.style !== undefined && chat.style !== null) {
      while (header.length < 16) header.push(null);
      header[15] = chat.style;
    }
    if (typeof chat.title === 'string' && chat.title) {
      while (header.length < 17) header.push(null);
      header[16] = chat.title;
    }
    unlocked++;
  }

  return {changed: unlocked > 0, unlocked};
}

function patchFrames(frames) {
  let changed = false;
  let unlocked = 0;
  if (!Array.isArray(frames)) return {changed, unlocked};
  for (const frame of frames) {
    if (!Array.isArray(frame) || frame[0] !== 'wrb.fr' || frame[1] !== 'otAQ7b' || typeof frame[2] !== 'string') {
      continue;
    }
    let payload;
    try {
      payload = JSON.parse(frame[2]);
    } catch {
      continue;
    }
    const res = patchOtAQ7bPayload(payload);
    if (res.changed) {
      frame[2] = JSON.stringify(payload);
      changed = true;
      unlocked += res.unlocked;
    }
  }
  return {changed, unlocked};
}

function patchBatchExecuteText(text) {
  if (typeof text !== 'string' || !text) return {changed: false, unlocked: 0};
  const prefixMatch = /^\)\]\}'\r?\n\r?\n|^\)\]\}'\r?\n/.exec(text);
  const prefix = prefixMatch ? prefixMatch[0] : '';
  const rest = prefix ? text.slice(prefix.length) : text;

  const trimmedLead = rest.trimStart();
  if (!trimmedLead) return {changed: false, unlocked: 0};

  // Non-chunked JSON array fallback.
  if (trimmedLead.startsWith('[')) {
    try {
      const lead = /^\s*/.exec(rest)[0];
      const trail = /\s*$/.exec(rest)[0];
      const frames = JSON.parse(rest);
      const res = patchFrames(frames);
      if (!res.changed) return {changed: false, unlocked: 0};
      return {
        changed: true,
        text: prefix + lead + JSON.stringify(frames) + trail,
        unlocked: res.unlocked,
      };
    } catch {
      return {changed: false, unlocked: 0};
    }
  }

  // Chunked rt=c format matching Gemini Web's Stc parser (UTF-16 code unit lengths).
  let pos = 0;
  let anyChanged = false;
  let totalUnlocked = 0;
  const outParts = [];

  while (pos < rest.length) {
    const chunkStart = pos;
    const nl = rest.indexOf('\n', pos);
    if (nl === -1) {
      if (rest.slice(pos).trim() === '') {
        outParts.push(rest.slice(pos));
        break;
      }
      return {changed: false, unlocked: 0};
    }
    if (nl === pos) {
      if (rest.slice(pos).trim() === '') {
        outParts.push(rest.slice(pos));
        break;
      }
      return {changed: false, unlocked: 0};
    }
    const lenRaw = rest.slice(pos, nl).trim();
    if (!/^\d+$/.test(lenRaw)) {
      return {changed: false, unlocked: 0};
    }
    const len = Number(lenRaw);
    if (!Number.isInteger(len) || len <= 0 || nl + len > rest.length) {
      return {changed: false, unlocked: 0};
    }
    const chunk = rest.slice(nl, nl + len);
    pos = nl + len;

    let frames = null;
    try {
      frames = JSON.parse(chunk);
    } catch {
      outParts.push(rest.slice(chunkStart, pos));
      continue;
    }

    const res = patchFrames(frames);
    if (res.changed) {
      const lead = /^\s*/.exec(chunk)[0];
      const trail = /\s*$/.exec(chunk)[0];
      const newChunk = lead + JSON.stringify(frames) + trail;
      outParts.push(String(newChunk.length) + newChunk);
      anyChanged = true;
      totalUnlocked += res.unlocked;
    } else {
      outParts.push(rest.slice(chunkStart, pos));
    }
  }

  if (!anyChanged) return {changed: false, unlocked: 0};
  return {
    changed: true,
    text: prefix + outParts.join(''),
    unlocked: totalUnlocked,
  };
}

const origFetch = window.fetch;
if (typeof origFetch !== 'function') {
  geminiUserscript.warn('window.fetch is unavailable; task-thinking-level inactive');
  return;
}

async function patchedFetch(input, init) {
  const resp = await origFetch.call(this, input, init);
  try {
    const reqUrl = typeof input === 'string'
      ? input
      : input && typeof input.href === 'string'
        ? input.href
        : input && typeof input.url === 'string'
          ? input.url
          : '';
    const respUrl = resp && typeof resp.url === 'string' ? resp.url : '';
    if (!resp || !resp.ok || (!isOtAQ7bUrl(reqUrl) && !isOtAQ7bUrl(respUrl))) {
      return resp;
    }
    const rawText = await resp.clone().text();
    const patched = patchBatchExecuteText(rawText);
    if (!patched.changed) {
      return resp;
    }
    const headers = new Headers(resp.headers);
    headers.delete('content-length');
    headers.delete('content-encoding');
    const nextResp = new Response(patched.text, {
      status: resp.status,
      statusText: resp.statusText,
      headers,
    });
    if (respUrl) {
      try {
        Object.defineProperty(nextResp, 'url', {value: respUrl});
      } catch {}
    }
    geminiUserscript.log('unlocked Task thinking levels for', patched.unlocked, 'model(s)');
    return nextResp;
  } catch (err) {
    geminiUserscript.warn('failed to patch otAQ7b response:', err?.message || err);
    return resp;
  }
}

window.fetch = patchedFetch;
return () => {
  if (window.fetch === patchedFetch) {
    window.fetch = origFetch;
  }
};
