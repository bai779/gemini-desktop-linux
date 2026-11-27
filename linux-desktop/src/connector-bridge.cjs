// SPDX-License-Identifier: MIT
'use strict';

const http = require('node:http');
const https = require('node:https');
const {URL} = require('node:url');

const DEFAULT_TIMEOUT_MS = 10_000;
const SSE_RECONNECT_BASE_MS = 500;
const SSE_RECONNECT_MAX_MS = 10_000;

function trimSlash(url) {
  return typeof url === 'string' ? url.replace(/\/+$/, '') : '';
}

function normalizePosixPath(p) {
  if (typeof p !== 'string') return '';
  if (p === '/') return '/';
  return p.replace(/\/+$/, '') || '/';
}

class ConnectorClient {
  constructor(options = {}) {
    this._baseUrl = trimSlash(options.url ?? process.env.AGY_CONNECTOR_URL ?? '');
    this._token = options.token ?? process.env.AGY_CONNECTOR_TOKEN ?? '';
    this._timeoutMs = options.timeoutMs ?? DEFAULT_TIMEOUT_MS;
    this._reconnectBaseMs = options.reconnectBaseMs ?? SSE_RECONNECT_BASE_MS;
    this._reconnectMaxMs = options.reconnectMaxMs ?? SSE_RECONNECT_MAX_MS;

    this._folderListeners = new Set();
    this._tokenListeners = new Set();
    this._resetListeners = new Set();
    this._eventListeners = new Set();

    this._sseReq = null;
    this._sseRes = null;
    this._sseConnected = false;
    this._sseReconnectTimer = null;
    this._sseAttempt = 0;
    this._sseStopped = false;
    this._sseStarted = false;
  }

  configure({url, token} = {}) {
    const nextUrl = url !== undefined ? trimSlash(url) : this._baseUrl;
    const nextToken = token !== undefined ? String(token) : this._token;
    const changed = nextUrl !== this._baseUrl || nextToken !== this._token;
    this._baseUrl = nextUrl;
    this._token = nextToken;
    if (changed && this._sseStarted) {
      this._reconnectSseNow();
    }
  }

  get baseUrl() {
    return this._baseUrl;
  }

  isConfigured() {
    return this._baseUrl.length > 0;
  }

  _headers(extra = {}) {
    const headers = {
      Accept: 'application/json',
      ...extra,
    };
    if (this._token) {
      headers.Authorization = `Bearer ${this._token}`;
    }
    return headers;
  }

  request(method, endpoint, body) {
    if (!this._baseUrl) {
      return Promise.reject(new Error('Connector URL not configured'));
    }
    let parsed;
    try {
      parsed = new URL(`${this._baseUrl}${endpoint}`);
    } catch (err) {
      return Promise.reject(err);
    }
    const transport = parsed.protocol === 'https:' ? https : http;
    const payload = body !== undefined ? JSON.stringify(body) : null;
    const headers = this._headers(
      payload !== null
        ? {
            'Content-Type': 'application/json',
            'Content-Length': Buffer.byteLength(payload),
          }
        : {}
    );

    return new Promise((resolve, reject) => {
      const req = transport.request(
        {
          protocol: parsed.protocol,
          hostname: parsed.hostname,
          port: parsed.port,
          path: parsed.pathname + parsed.search,
          method,
          headers,
          timeout: this._timeoutMs,
        },
        res => {
          const chunks = [];
          res.on('data', chunk => chunks.push(chunk));
          res.on('end', () => {
            const raw = Buffer.concat(chunks).toString('utf8');
            let data = null;
            if (raw.length > 0) {
              try {
                data = JSON.parse(raw);
              } catch {
                data = {raw};
              }
            }
            if (res.statusCode >= 200 && res.statusCode < 300) {
              resolve(data ?? {});
            } else {
              const msg =
                (data && typeof data.error === 'string' && data.error) ||
                `HTTP ${res.statusCode}`;
              const err = new Error(msg);
              err.statusCode = res.statusCode;
              err.data = data;
              reject(err);
            }
          });
        }
      );

      req.on('timeout', () => {
        req.destroy(new Error(`Connector request timed out (${method} ${endpoint})`));
      });
      req.on('error', reject);
      if (payload !== null) {
        req.write(payload);
      }
      req.end();
    });
  }

  // --- Win 1.21.1 Connector Stubs (ho, ia, $c, jc, Wp, Up, ra, Fp, sa) ---

  async listFolders(conversationId = '') {
    if (!this.isConfigured()) {
      return {mounted: [], attached: []};
    }
    try {
      const q = conversationId ? `?chat=${encodeURIComponent(conversationId)}` : '';
      const res = await this.request('GET', `/api/v1/folders${q}`);
      return {
        mounted: Array.isArray(res.mounted) ? res.mounted : [],
        attached: Array.isArray(res.attached) ? res.attached : [],
        ...(typeof res.allowFolderSearch === 'boolean'
          ? {allowFolderSearch: res.allowFolderSearch}
          : {}),
        ...(typeof res.sandboxAvailable === 'boolean'
          ? {sandboxAvailable: res.sandboxAvailable}
          : {}),
      };
    } catch {
      return {mounted: [], attached: []};
    }
  }

  async mountFolder(conversationId, folderPath) {
    if (!this.isConfigured()) {
      return {ok: false, status: 'FAILED_UNKNOWN', error: 'Connector unavailable'};
    }
    try {
      const res = await this.request('POST', '/api/v1/folders/mount', {
        chat: typeof conversationId === 'string' ? conversationId : '',
        path: normalizePosixPath(folderPath),
      });
      return {
        ok: res.ok === true,
        status: typeof res.status === 'string' ? res.status : res.ok ? 'NEWLY_CONNECTED' : 'FAILED_UNKNOWN',
        ...(res.error ? {error: String(res.error)} : {}),
      };
    } catch (err) {
      return {ok: false, status: 'FAILED_UNKNOWN', error: err.message};
    }
  }

  async setFolderAttached(conversationId, folderPath, attached) {
    if (!this.isConfigured()) {
      return {ok: false, status: 'FAILED_UNKNOWN', error: 'Connector unavailable'};
    }
    try {
      const res = await this.request('POST', '/api/v1/folders/attach', {
        chat: typeof conversationId === 'string' ? conversationId : '',
        path: normalizePosixPath(folderPath),
        attached: attached === true,
      });
      return {
        ok: res.ok === true,
        status:
          typeof res.status === 'string'
            ? res.status
            : res.ok
              ? attached
                ? 'NEWLY_CONNECTED'
                : 'DETACHED'
              : 'FAILED_UNKNOWN',
        ...(res.error ? {error: String(res.error)} : {}),
      };
    } catch (err) {
      return {ok: false, status: 'FAILED_UNKNOWN', error: err.message};
    }
  }

  attachFolder(conversationId, folderPath) {
    return this.setFolderAttached(conversationId, folderPath, true);
  }

  detachFolder(conversationId, folderPath) {
    return this.setFolderAttached(conversationId, folderPath, false);
  }

  async unmountFolder(folderPath) {
    if (!this.isConfigured()) {
      return {ok: false, status: 'FAILED_UNKNOWN', error: 'Connector unavailable'};
    }
    try {
      const res = await this.request('POST', '/api/v1/folders/unmount', {
        path: normalizePosixPath(folderPath),
      });
      return {
        ok: res.ok === true,
        status: typeof res.status === 'string' ? res.status : res.ok ? 'UNMOUNTED' : 'FAILED_UNKNOWN',
        ...(res.error ? {error: String(res.error)} : {}),
      };
    } catch (err) {
      return {ok: false, status: 'FAILED_UNKNOWN', error: err.message};
    }
  }

  async setAllowFolderSearch(allowFolderSearch) {
    if (!this.isConfigured()) {
      return {ok: false, status: 'FAILED_UNKNOWN', error: 'Connector unavailable'};
    }
    try {
      const res = await this.request('POST', '/api/v1/folders/settings', {
        allowFolderSearch: allowFolderSearch === true,
      });
      return {
        ok: res.ok === true,
        status: typeof res.status === 'string' ? res.status : res.ok ? 'OK' : 'FAILED_UNKNOWN',
        ...(res.error ? {error: String(res.error)} : {}),
      };
    } catch (err) {
      return {ok: false, status: 'FAILED_UNKNOWN', error: err.message};
    }
  }

  // --- Turn Lifecycle ---

  async notifyTurnLifecycle({conversationId, phase, clientTools, deviceId}) {
    if (!this.isConfigured()) {
      return {ok: false, error: 'Connector unavailable'};
    }
    try {
      const res = await this.request('POST', '/api/v1/turns/lifecycle', {
        conversationId: String(conversationId || ''),
        phase: String(phase || ''),
        clientTools: clientTools === true,
        deviceId: String(deviceId || ''),
      });
      return {ok: res.ok !== false};
    } catch (err) {
      return {ok: false, error: err.message};
    }
  }

  // --- Status / Tasks / Schedules / MCP / Tools / Approvals ---

  async getStatus() {
    if (!this.isConfigured()) {
      return {
        connected: false,
        deviceId: '',
        accountEmail: '',
        mockCloud: false,
        sandboxAvailable: false,
        allowFolderSearch: false,
        toolCount: 0,
      };
    }
    try {
      const res = await this.request('GET', '/api/v1/status');
      return {
        connected: res.connected === true,
        deviceId: String(res.deviceId || ''),
        accountEmail: String(res.accountEmail || ''),
        mockCloud: res.mockCloud === true,
        sandboxAvailable: res.sandboxAvailable === true,
        allowFolderSearch: res.allowFolderSearch === true,
        toolCount: Number.isFinite(res.toolCount) ? res.toolCount : 0,
      };
    } catch (err) {
      return {
        connected: false,
        deviceId: '',
        accountEmail: '',
        mockCloud: false,
        sandboxAvailable: false,
        allowFolderSearch: false,
        toolCount: 0,
        error: err.message,
      };
    }
  }

  async listTasks(status) {
    const q = status && status !== 'all' ? `?status=${encodeURIComponent(status)}` : '';
    const res = await this.request('GET', `/api/v1/tasks${q}`);
    return Array.isArray(res.tasks) ? res.tasks : [];
  }

  async getTask(id) {
    const res = await this.request('GET', `/api/v1/tasks/${encodeURIComponent(id)}`);
    return res.task ?? res;
  }

  async createTask({prompt, conversationId, folderPaths, enableTools = true}) {
    const body = {
      prompt: String(prompt || ''),
      folderPaths: Array.isArray(folderPaths) ? folderPaths.map(normalizePosixPath) : [],
      enableTools: enableTools !== false,
    };
    if (conversationId) body.conversationId = String(conversationId);
    return this.request('POST', '/api/v1/tasks', body);
  }

  async taskAction(id, action) {
    return this.request('POST', `/api/v1/tasks/${encodeURIComponent(id)}/action`, {
      action: String(action || ''),
    });
  }

  async listSchedules() {
    const res = await this.request('GET', '/api/v1/schedules');
    return Array.isArray(res.schedules) ? res.schedules : [];
  }

  async createSchedule(payload) {
    return this.request('POST', '/api/v1/schedules', payload);
  }

  async executeSchedule(id) {
    return this.request('POST', `/api/v1/schedules/${encodeURIComponent(id)}/execute`, {});
  }

  async deleteSchedule(id) {
    return this.request('DELETE', `/api/v1/schedules/${encodeURIComponent(id)}`);
  }

  async listMcpServers() {
    const res = await this.request('GET', '/api/v1/mcp/servers');
    return Array.isArray(res.servers) ? res.servers : [];
  }

  async addMcpServer(payload) {
    return this.request('POST', '/api/v1/mcp/servers', payload);
  }

  async listTools() {
    const res = await this.request('GET', '/api/v1/tools');
    return Array.isArray(res.tools) ? res.tools : [];
  }

  async listApprovals() {
    const res = await this.request('GET', '/api/v1/approvals');
    return Array.isArray(res.approvals) ? res.approvals : [];
  }

  async resolveApproval(id, approved) {
    return this.request('POST', `/api/v1/approvals/${encodeURIComponent(id)}`, {
      approved: approved === true,
    });
  }

  // --- SSE Event Subscriptions ---

  onFoldersChanged(cb) {
    if (typeof cb !== 'function') return () => {};
    this._folderListeners.add(cb);
    this.ensureEventsStarted();
    return () => this._folderListeners.delete(cb);
  }

  onTokenRequest(cb) {
    if (typeof cb !== 'function') return () => {};
    this._tokenListeners.add(cb);
    this.ensureEventsStarted();
    return () => this._tokenListeners.delete(cb);
  }

  onReset(cb) {
    if (typeof cb !== 'function') return () => {};
    this._resetListeners.add(cb);
    this.ensureEventsStarted();
    return () => this._resetListeners.delete(cb);
  }

  onEvent(cb) {
    if (typeof cb !== 'function') return () => {};
    this._eventListeners.add(cb);
    this.ensureEventsStarted();
    return () => this._eventListeners.delete(cb);
  }

  ensureEventsStarted() {
    if (this._sseStarted || this._sseStopped || !this.isConfigured()) return;
    this._sseStarted = true;
    this._connectSse();
  }

  stopEvents() {
    this._sseStopped = true;
    this._sseStarted = false;
    this._teardownSse(false);
  }

  _reconnectSseNow() {
    this._teardownSse(false);
    this._sseStopped = false;
    this._sseAttempt = 0;
    if (this.isConfigured()) {
      this._connectSse();
    }
  }

  _teardownSse(emitReset) {
    if (this._sseReconnectTimer) {
      clearTimeout(this._sseReconnectTimer);
      this._sseReconnectTimer = null;
    }
    const wasConnected = this._sseConnected;
    this._sseConnected = false;
    if (this._sseRes) {
      this._sseRes.removeAllListeners();
      this._sseRes.destroy();
      this._sseRes = null;
    }
    if (this._sseReq) {
      this._sseReq.removeAllListeners();
      this._sseReq.destroy();
      this._sseReq = null;
    }
    if (emitReset && wasConnected) {
      for (const cb of [...this._resetListeners]) {
        try { cb(); } catch {}
      }
      this._dispatchEvent('status_changed', {connected: false});
    }
  }

  _scheduleSseReconnect() {
    if (this._sseStopped || this._sseReconnectTimer || !this.isConfigured()) return;
    const delay = Math.min(
      this._reconnectBaseMs * Math.pow(2, this._sseAttempt),
      this._reconnectMaxMs
    );
    this._sseAttempt++;
    this._sseReconnectTimer = setTimeout(() => {
      this._sseReconnectTimer = null;
      if (!this._sseStopped) this._connectSse();
    }, delay);
    if (typeof this._sseReconnectTimer.unref === 'function') {
      this._sseReconnectTimer.unref();
    }
  }

  _connectSse() {
    if (this._sseStopped || !this.isConfigured()) return;
    let parsed;
    try {
      parsed = new URL(`${this._baseUrl}/api/v1/events`);
    } catch {
      return;
    }
    const transport = parsed.protocol === 'https:' ? https : http;
    const req = transport.request(
      {
        protocol: parsed.protocol,
        hostname: parsed.hostname,
        port: parsed.port,
        path: parsed.pathname + parsed.search,
        method: 'GET',
        headers: this._headers({
          Accept: 'text/event-stream',
          'Cache-Control': 'no-cache',
        }),
      },
      res => {
        if (res.statusCode !== 200) {
          res.resume();
          this._teardownSse(true);
          this._scheduleSseReconnect();
          return;
        }
        this._sseRes = res;
        this._sseConnected = true;
        this._sseAttempt = 0;

        let buffer = '';
        let eventName = 'message';
        let dataLines = [];

        const flushFrame = () => {
          if (dataLines.length === 0) {
            eventName = 'message';
            return;
          }
          const rawData = dataLines.join('\n');
          const evt = eventName || 'message';
          eventName = 'message';
          dataLines = [];
          let parsedData = rawData;
          try {
            parsedData = JSON.parse(rawData);
          } catch {}
          this._dispatchEvent(evt, parsedData);
        };

        res.setEncoding('utf8');
        res.on('data', chunk => {
          buffer += chunk;
          let idx;
          while ((idx = buffer.indexOf('\n')) !== -1) {
            let line = buffer.slice(0, idx);
            buffer = buffer.slice(idx + 1);
            if (line.endsWith('\r')) line = line.slice(0, -1);
            if (line === '') {
              flushFrame();
            } else if (line.startsWith(':')) {
              // SSE comment / heartbeat
            } else if (line.startsWith('event:')) {
              eventName = line.slice(6).trim();
            } else if (line.startsWith('data:')) {
              const val = line.slice(5);
              dataLines.push(val.startsWith(' ') ? val.slice(1) : val);
            }
          }
        });

        res.on('end', () => {
          this._teardownSse(true);
          this._scheduleSseReconnect();
        });

        res.on('error', () => {
          this._teardownSse(true);
          this._scheduleSseReconnect();
        });
      }
    );

    this._sseReq = req;
    req.on('error', () => {
      this._teardownSse(true);
      this._scheduleSseReconnect();
    });
    req.end();
  }

  _dispatchEvent(event, data) {
    if (event === 'folders_changed') {
      const chat = data && typeof data === 'object' && typeof data.chat === 'string' ? data.chat : '';
      for (const cb of [...this._folderListeners]) {
        try { cb(chat); } catch {}
      }
    } else if (event === 'token_request') {
      for (const cb of [...this._tokenListeners]) {
        try { cb(data); } catch {}
      }
    }
    for (const cb of [...this._eventListeners]) {
      try { cb({event, data}); } catch {}
    }
  }
}

const defaultClient = new ConnectorClient();

module.exports = {
  ConnectorClient,
  client: defaultClient,
  normalizePosixPath,
  // Direct drop-in bindings for win-1.21.1 stubs:
  listFolders: convId => defaultClient.listFolders(convId),
  mountFolder: (convId, folderPath) => defaultClient.mountFolder(convId, folderPath),
  attachFolder: (convId, folderPath) => defaultClient.attachFolder(convId, folderPath),
  detachFolder: (convId, folderPath) => defaultClient.detachFolder(convId, folderPath),
  unmountFolder: folderPath => defaultClient.unmountFolder(folderPath),
  setAllowFolderSearch: allow => defaultClient.setAllowFolderSearch(allow),
  onFoldersChanged: cb => defaultClient.onFoldersChanged(cb),
  onTokenRequest: cb => defaultClient.onTokenRequest(cb),
  onReset: cb => defaultClient.onReset(cb),
  onEvent: cb => defaultClient.onEvent(cb),
  notifyTurnLifecycle: payload => defaultClient.notifyTurnLifecycle(payload),
  getStatus: () => defaultClient.getStatus(),
  listTasks: status => defaultClient.listTasks(status),
  getTask: id => defaultClient.getTask(id),
  createTask: payload => defaultClient.createTask(payload),
  taskAction: (id, action) => defaultClient.taskAction(id, action),
  listSchedules: () => defaultClient.listSchedules(),
  createSchedule: payload => defaultClient.createSchedule(payload),
  executeSchedule: id => defaultClient.executeSchedule(id),
  deleteSchedule: id => defaultClient.deleteSchedule(id),
  listMcpServers: () => defaultClient.listMcpServers(),
  addMcpServer: payload => defaultClient.addMcpServer(payload),
  listTools: () => defaultClient.listTools(),
  listApprovals: () => defaultClient.listApprovals(),
  resolveApproval: (id, approved) => defaultClient.resolveApproval(id, approved),
  configure: opts => defaultClient.configure(opts),
  stopEvents: () => defaultClient.stopEvents(),
};
