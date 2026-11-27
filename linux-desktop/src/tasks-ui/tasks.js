// SPDX-License-Identifier: MIT
'use strict';

(() => {
  const api = window.tasksApi;
  if (!api) return;

  const state = {
    section: 'tasks',
    filter: 'all',
    status: {connected: false, mockCloud: false, toolCount: 0, deviceId: ''},
    tasks: [],
    selectedTaskId: null,
    selectedTask: null,
    attachedFolders: [],
    mountedFolders: [],
    allowFolderSearch: false,
    schedules: [],
    mcpServers: [],
    tools: [],
    approvals: [],
  };

  const $ = id => document.getElementById(id);

  function basename(p) {
    if (!p) return '';
    const cleaned = p.replace(/\/+$/, '');
    const parts = cleaned.split('/');
    return parts[parts.length - 1] || cleaned || '/';
  }

  function formatStatus(s) {
    const map = {
      in_progress: 'In progress',
      needs_attention: 'Needs attention',
      ready: 'Ready',
      paused: 'Paused',
      completed: 'Ready',
      failed: 'Needs attention',
      archived: 'Archived',
    };
    return map[s] || s || 'Ready';
  }

  function matchesFilter(task, filter) {
    if (filter === 'all') return task.status !== 'archived';
    if (filter === 'ready') return task.status === 'ready' || task.status === 'completed';
    if (filter === 'needs_attention') {
      return (
        task.status === 'needs_attention' ||
        task.status === 'failed' ||
        (task.pendingApprovals && task.pendingApprovals > 0)
      );
    }
    return task.status === filter;
  }

  function renderStatus() {
    const connBadge = $('badge-conn');
    const mockBadge = $('badge-mock');
    const toolsBadge = $('badge-tools');
    if (state.status.connected) {
      connBadge.textContent = state.status.accountEmail
        ? `Connected (${state.status.accountEmail})`
        : 'Connected';
      connBadge.className = 'status-badge connected';
    } else {
      connBadge.textContent = 'Disconnected';
      connBadge.className = 'status-badge disconnected';
    }
    mockBadge.hidden = !state.status.mockCloud;
    toolsBadge.textContent = `${state.status.toolCount || 0} tools`;
    if (state.status.deviceId) {
      $('device-meta').textContent = `Device: ${state.status.deviceId}`;
    }
  }

  function renderApprovals() {
    const banner = $('approval-banner');
    banner.textContent = '';
    if (!state.approvals || state.approvals.length === 0) {
      banner.hidden = true;
      return;
    }
    banner.hidden = false;
    for (const item of state.approvals) {
      const row = document.createElement('div');
      row.className = 'approval-item';

      const info = document.createElement('div');
      info.className = 'approval-info';

      const title = document.createElement('div');
      title.className = 'approval-title';
      const flags = [];
      if (item.requiresNetwork) flags.push('network access');
      if (item.destructive) flags.push('destructive action');
      title.textContent = `Approval required: ${item.toolName || 'tool'}${flags.length ? ` (${flags.join(', ')})` : ''}`;

      const desc = document.createElement('div');
      desc.className = 'approval-desc';
      desc.textContent = item.intent || item.reason || 'This tool call requires your confirmation before running.';

      info.appendChild(title);
      info.appendChild(desc);

      if (item.args && Object.keys(item.args).length > 0) {
        const pre = document.createElement('pre');
        pre.className = 'approval-args';
        pre.textContent = JSON.stringify(item.args, null, 2);
        info.appendChild(pre);
      }

      const btns = document.createElement('div');
      btns.className = 'approval-buttons';

      const approveBtn = document.createElement('button');
      approveBtn.type = 'button';
      approveBtn.className = 'btn-primary-pill';
      approveBtn.textContent = 'Approve';
      approveBtn.addEventListener('click', async () => {
        approveBtn.disabled = true;
        denyBtn.disabled = true;
        await api.resolveApproval(item.id, true);
        state.approvals = state.approvals.filter(a => a.id !== item.id);
        renderApprovals();
      });

      const denyBtn = document.createElement('button');
      denyBtn.type = 'button';
      denyBtn.className = 'btn-danger-outline';
      denyBtn.textContent = 'Deny';
      denyBtn.addEventListener('click', async () => {
        approveBtn.disabled = true;
        denyBtn.disabled = true;
        await api.resolveApproval(item.id, false);
        state.approvals = state.approvals.filter(a => a.id !== item.id);
        renderApprovals();
      });

      btns.appendChild(approveBtn);
      btns.appendChild(denyBtn);

      row.appendChild(info);
      row.appendChild(btns);
      banner.appendChild(row);
    }
  }

  function renderTaskList() {
    const list = $('task-list');
    list.textContent = '';
    const filtered = state.tasks.filter(t => matchesFilter(t, state.filter));
    if (filtered.length === 0) {
      const hint = document.createElement('div');
      hint.className = 'empty-hint';
      hint.textContent = 'No tasks match this filter.';
      list.appendChild(hint);
      return;
    }
    for (const task of filtered) {
      const btn = document.createElement('button');
      btn.type = 'button';
      btn.className = `task-row${task.id === state.selectedTaskId ? ' active' : ''}`;

      const title = document.createElement('div');
      title.className = 'task-row-title';
      title.textContent = task.title || task.prompt || task.id;

      const meta = document.createElement('div');
      meta.className = 'task-row-meta';
      const st = document.createElement('span');
      st.textContent = formatStatus(task.status);
      const count = document.createElement('span');
      count.textContent = task.pendingApprovals > 0 ? `${task.pendingApprovals} pending` : '';
      meta.appendChild(st);
      meta.appendChild(count);

      btn.appendChild(title);
      btn.appendChild(meta);
      btn.addEventListener('click', () => selectTask(task.id));
      list.appendChild(btn);
    }
  }

  function renderAttachedPills() {
    const wrap = $('attached-pills');
    wrap.textContent = '';
    for (const p of state.attachedFolders) {
      const pill = document.createElement('span');
      pill.className = 'folder-pill';
      pill.title = p;
      const lbl = document.createElement('span');
      lbl.textContent = basename(p);
      const rm = document.createElement('button');
      rm.type = 'button';
      rm.textContent = 'x';
      rm.setAttribute('aria-label', `Remove ${p}`);
      rm.addEventListener('click', () => {
        state.attachedFolders = state.attachedFolders.filter(item => item !== p);
        renderAttachedPills();
      });
      pill.appendChild(lbl);
      pill.appendChild(rm);
      wrap.appendChild(pill);
    }
  }

  function renderTimeline() {
    const task = state.selectedTask;
    const header = $('task-detail-header');
    const empty = $('empty-state');
    const items = $('timeline-items');
    items.textContent = '';

    if (!task) {
      header.hidden = true;
      empty.hidden = false;
      return;
    }

    header.hidden = false;
    empty.hidden = true;
    $('detail-title').textContent = task.title || task.prompt || task.id;
    $('detail-sub').textContent = `${formatStatus(task.status)}${task.conversationId ? ` | ${task.conversationId}` : ''}`;

    const isPaused = task.status === 'paused';
    $('btn-task-pause').hidden = isPaused || task.status === 'completed' || task.status === 'ready';
    $('btn-task-resume').hidden = !isPaused;

    const messages = Array.isArray(task.messages) ? task.messages : [];
    for (const msg of messages) {
      const card = document.createElement('div');
      card.className = `msg-card ${msg.role === 'user' ? 'user' : 'assistant'}`;
      if (msg.role !== 'user') {
        const role = document.createElement('div');
        role.className = 'msg-role';
        role.textContent = msg.role || 'assistant';
        card.appendChild(role);
      }
      const body = document.createElement('div');
      body.textContent = msg.text || '';
      card.appendChild(body);
      items.appendChild(card);
    }

    const events = Array.isArray(task.events) ? task.events : [];
    for (const ev of events) {
      if (ev.kind !== 'tool_call' && ev.kind !== 'tool_result') continue;
      const card = document.createElement('div');
      card.className = 'tool-card';

      const hdr = document.createElement('div');
      hdr.className = 'tool-card-header';
      const left = document.createElement('span');
      left.textContent = ev.toolName || 'tool';
      const right = document.createElement('span');
      right.textContent = ev.status || (ev.result ? (ev.result.ok ? 'done' : 'error') : 'running');
      hdr.appendChild(left);
      hdr.appendChild(right);
      card.appendChild(hdr);

      const body = document.createElement('div');
      body.className = 'tool-card-body';

      if (ev.args && Object.keys(ev.args).length > 0) {
        const pre = document.createElement('pre');
        pre.className = 'code-block';
        pre.textContent = JSON.stringify(ev.args, null, 2);
        body.appendChild(pre);
      }

      if (ev.result) {
        const outputParts = [];
        if (ev.result.text) outputParts.push(ev.result.text);
        if (ev.result.stdout) outputParts.push(ev.result.stdout);
        if (ev.result.stderr) outputParts.push(`[stderr]\n${ev.result.stderr}`);
        if (ev.result.error) outputParts.push(`[error] ${ev.result.error}`);
        if (outputParts.length > 0) {
          const out = document.createElement('pre');
          out.className = 'code-block';
          out.textContent = outputParts.join('\n');
          body.appendChild(out);
        }
        if (Array.isArray(ev.result.images)) {
          for (const img of ev.result.images) {
            if (!img || !img.dataBase64) continue;
            const el = document.createElement('img');
            el.className = 'tool-image';
            el.alt = 'Tool output image';
            el.src = `data:${img.mimeType || 'image/png'};base64,${img.dataBase64}`;
            body.appendChild(el);
          }
        }
      }

      card.appendChild(body);
      items.appendChild(card);
    }

    const scroll = $('timeline-scroll');
    scroll.scrollTop = scroll.scrollHeight;
  }

  function renderSchedules() {
    const list = $('schedules-list');
    list.textContent = '';
    if (state.schedules.length === 0) {
      const hint = document.createElement('div');
      hint.className = 'empty-hint';
      hint.textContent = 'No scheduled tasks configured.';
      list.appendChild(hint);
      return;
    }
    for (const sched of state.schedules) {
      const row = document.createElement('div');
      row.className = 'list-row';

      const info = document.createElement('div');
      info.className = 'list-row-info';
      const title = document.createElement('div');
      title.className = 'list-row-title';
      title.textContent = `${sched.name || sched.id} (${sched.cron || ''})`;
      const sub = document.createElement('div');
      sub.className = 'list-row-sub';
      sub.textContent = sched.prompt || '';
      info.appendChild(title);
      info.appendChild(sub);

      const actions = document.createElement('div');
      actions.className = 'list-row-actions';

      const runBtn = document.createElement('button');
      runBtn.type = 'button';
      runBtn.className = 'btn-outline';
      runBtn.textContent = 'Run now';
      runBtn.addEventListener('click', async () => {
        await api.executeSchedule(sched.id);
        await refreshTasks();
      });

      const delBtn = document.createElement('button');
      delBtn.type = 'button';
      delBtn.className = 'btn-danger-outline';
      delBtn.textContent = 'Delete';
      delBtn.addEventListener('click', async () => {
        await api.deleteSchedule(sched.id);
        await refreshSchedules();
      });

      actions.appendChild(runBtn);
      actions.appendChild(delBtn);
      row.appendChild(info);
      row.appendChild(actions);
      list.appendChild(row);
    }
  }

  function renderFolders() {
    $('toggle-folder-search').checked = state.allowFolderSearch === true;
    const list = $('folders-list');
    list.textContent = '';
    if (state.mountedFolders.length === 0) {
      const hint = document.createElement('div');
      hint.className = 'empty-hint';
      hint.textContent = 'No folders connected yet.';
      list.appendChild(hint);
      return;
    }
    for (const f of state.mountedFolders) {
      const folderPath = typeof f === 'string' ? f : f.path;
      const folderName = (typeof f === 'object' && f.name) || basename(folderPath);
      const row = document.createElement('div');
      row.className = 'list-row';

      const info = document.createElement('div');
      info.className = 'list-row-info';
      const title = document.createElement('div');
      title.className = 'list-row-title';
      title.textContent = folderName;
      const sub = document.createElement('div');
      sub.className = 'list-row-sub';
      sub.textContent = folderPath;
      info.appendChild(title);
      info.appendChild(sub);

      const actions = document.createElement('div');
      actions.className = 'list-row-actions';

      const attachBtn = document.createElement('button');
      attachBtn.type = 'button';
      attachBtn.className = 'btn-outline';
      attachBtn.textContent = state.attachedFolders.includes(folderPath) ? 'Attached' : 'Use in task';
      attachBtn.addEventListener('click', () => {
        if (!state.attachedFolders.includes(folderPath)) {
          state.attachedFolders.push(folderPath);
          renderAttachedPills();
        }
        switchSection('tasks');
      });

      const disconnectBtn = document.createElement('button');
      disconnectBtn.type = 'button';
      disconnectBtn.className = 'btn-danger-outline';
      disconnectBtn.textContent = 'Disconnect';
      disconnectBtn.addEventListener('click', async () => {
        await api.unmountFolder(folderPath);
        state.attachedFolders = state.attachedFolders.filter(p => p !== folderPath);
        renderAttachedPills();
        await refreshFolders();
      });

      actions.appendChild(attachBtn);
      actions.appendChild(disconnectBtn);
      row.appendChild(info);
      row.appendChild(actions);
      list.appendChild(row);
    }
  }

  function renderMcpAndTools() {
    const mcpList = $('mcp-list');
    mcpList.textContent = '';
    if (state.mcpServers.length === 0) {
      const hint = document.createElement('div');
      hint.className = 'empty-hint';
      hint.textContent = 'No custom MCP servers configured.';
      mcpList.appendChild(hint);
    } else {
      for (const srv of state.mcpServers) {
        const row = document.createElement('div');
        row.className = 'list-row';
        const info = document.createElement('div');
        info.className = 'list-row-info';
        const title = document.createElement('div');
        title.className = 'list-row-title';
        title.textContent = `${srv.name} (${srv.status || 'configured'})`;
        const sub = document.createElement('div');
        sub.className = 'list-row-sub';
        sub.textContent = [srv.command, ...(Array.isArray(srv.args) ? srv.args : [])].join(' ');
        info.appendChild(title);
        info.appendChild(sub);

        const badge = document.createElement('span');
        badge.className = 'status-badge neutral';
        badge.textContent = `${srv.toolCount || 0} tools`;

        row.appendChild(info);
        row.appendChild(badge);
        mcpList.appendChild(row);
      }
    }

    const toolsList = $('tools-list');
    toolsList.textContent = '';
    if (state.tools.length === 0) {
      const hint = document.createElement('div');
      hint.className = 'empty-hint';
      hint.textContent = 'No tools reported by connector.';
      toolsList.appendChild(hint);
    } else {
      for (const tool of state.tools) {
        const tile = document.createElement('div');
        tile.className = 'tool-tile';
        const name = document.createElement('div');
        name.className = 'tool-tile-name';
        name.textContent = tool.name;
        const grp = document.createElement('div');
        grp.className = 'tool-tile-group';
        grp.textContent = `${tool.group || tool.source || 'tool'}${tool.destructive || tool.requiresApproval ? ' | approval' : ''}`;
        tile.appendChild(name);
        tile.appendChild(grp);
        toolsList.appendChild(tile);
      }
    }
  }

  function switchSection(section) {
    state.section = section;
    const titles = {
      tasks: 'Tasks',
      schedules: 'Schedules',
      folders: 'Connected Folders',
      mcp: 'MCP & Tools',
    };
    $('header-title').textContent = titles[section] || 'Tasks';
    document.querySelectorAll('.nav-tab').forEach(btn => {
      btn.classList.toggle('active', btn.dataset.section === section);
    });
    document.querySelectorAll('.main-section').forEach(sec => {
      sec.classList.toggle('active', sec.id === `section-${section}`);
    });
    $('sidebar-tasks-panel').hidden = section !== 'tasks';
    if (section === 'schedules') refreshSchedules();
    if (section === 'folders') refreshFolders();
    if (section === 'mcp') refreshMcpAndTools();
  }

  async function selectTask(id) {
    state.selectedTaskId = id;
    renderTaskList();
    if (!id) {
      state.selectedTask = null;
      renderTimeline();
      return;
    }
    const detail = await api.getTask(id);
    if (detail && !detail.error) {
      state.selectedTask = detail;
      if (Array.isArray(detail.folderPaths)) {
        state.attachedFolders = [...detail.folderPaths];
        renderAttachedPills();
      }
      renderTimeline();
    }
  }

  async function refreshStatus() {
    const [info, status] = await Promise.all([api.getInfo(), api.getStatus()]);
    if (info) {
      $('btn-code-mode').hidden = !info.codeModeAvailable;
      if (info.deviceId) $('device-meta').textContent = `Device: ${info.deviceId}`;
    }
    if (status) {
      state.status = status;
      renderStatus();
    }
  }

  async function refreshTasks() {
    const tasks = await api.listTasks('all');
    state.tasks = Array.isArray(tasks) ? tasks : [];
    renderTaskList();
    if (state.selectedTaskId) {
      await selectTask(state.selectedTaskId);
    }
  }

  async function refreshApprovals() {
    const approvals = await api.listApprovals();
    state.approvals = Array.isArray(approvals) ? approvals : [];
    renderApprovals();
  }

  async function refreshFolders() {
    const res = await api.listFolders('');
    state.mountedFolders = Array.isArray(res?.mounted) ? res.mounted : [];
    state.allowFolderSearch = res?.allowFolderSearch === true;
    renderFolders();
  }

  async function refreshSchedules() {
    const res = await api.listSchedules();
    state.schedules = Array.isArray(res) ? res : [];
    renderSchedules();
  }

  async function refreshMcpAndTools() {
    const [servers, tools] = await Promise.all([api.listMcpServers(), api.listTools()]);
    state.mcpServers = Array.isArray(servers) ? servers : [];
    state.tools = Array.isArray(tools) ? tools : [];
    renderMcpAndTools();
  }

  async function refreshAll() {
    await Promise.all([
      refreshStatus(),
      refreshTasks(),
      refreshApprovals(),
      refreshFolders(),
    ]);
  }

  function handleSseEvent({event, data} = {}) {
    if (!event) return;
    switch (event) {
      case 'status_changed':
        state.status = {...state.status, ...(data || {})};
        renderStatus();
        break;
      case 'folders_changed':
        refreshFolders();
        break;
      case 'task_update': {
        const t = data?.task || data;
        if (t && t.id) {
          const idx = state.tasks.findIndex(item => item.id === t.id);
          if (idx >= 0) state.tasks[idx] = {...state.tasks[idx], ...t};
          else state.tasks.unshift(t);
          renderTaskList();
          if (state.selectedTask && state.selectedTask.id === t.id) {
            state.selectedTask = {...state.selectedTask, ...t};
            renderTimeline();
          }
        }
        break;
      }
      case 'turn_chunk': {
        if (state.selectedTask && data && data.taskId === state.selectedTask.id) {
          state.selectedTask.messages = state.selectedTask.messages || [];
          let msg = state.selectedTask.messages.find(m => m.id === data.messageId);
          if (!msg) {
            msg = {id: data.messageId || `m_${Date.now()}`, role: 'assistant', text: ''};
            state.selectedTask.messages.push(msg);
          }
          msg.text += String(data.delta || '');
          renderTimeline();
        }
        break;
      }
      case 'tool_call': {
        if (state.selectedTask && data && data.taskId === state.selectedTask.id) {
          state.selectedTask.events = state.selectedTask.events || [];
          state.selectedTask.events.push({
            id: data.toolCallId || `tc_${Date.now()}`,
            kind: 'tool_call',
            toolCallId: data.toolCallId,
            toolName: data.toolName,
            args: data.args,
            status: 'running',
            timestamp: data.timestamp,
          });
          renderTimeline();
        }
        break;
      }
      case 'tool_result': {
        if (state.selectedTask && data && data.taskId === state.selectedTask.id) {
          state.selectedTask.events = state.selectedTask.events || [];
          const existing = state.selectedTask.events.find(
            ev => ev.toolCallId && ev.toolCallId === data.toolCallId
          );
          const resultObj = {
            ok: data.ok !== false,
            stdout: data.stdout || '',
            stderr: data.stderr || '',
            text: data.text || '',
            error: data.error || '',
            images: Array.isArray(data.images) ? data.images : [],
          };
          if (existing) {
            existing.status = resultObj.ok ? 'done' : 'error';
            existing.result = resultObj;
          } else {
            state.selectedTask.events.push({
              id: data.toolCallId || `tr_${Date.now()}`,
              kind: 'tool_result',
              toolCallId: data.toolCallId,
              toolName: data.toolName,
              status: resultObj.ok ? 'done' : 'error',
              result: resultObj,
              timestamp: data.timestamp,
            });
          }
          renderTimeline();
        }
        break;
      }
      case 'approval_required': {
        const item = data?.approval || data;
        if (item && item.id && !state.approvals.some(a => a.id === item.id)) {
          state.approvals.push(item);
          renderApprovals();
        }
        break;
      }
      case 'approval_resolved': {
        if (data?.id) {
          state.approvals = state.approvals.filter(a => a.id !== data.id);
          renderApprovals();
        }
        break;
      }
    }
  }

  // Event bindings
  document.querySelectorAll('.nav-tab').forEach(btn => {
    btn.addEventListener('click', () => switchSection(btn.dataset.section));
  });

  document.querySelectorAll('.filter-chip').forEach(btn => {
    btn.addEventListener('click', () => {
      state.filter = btn.dataset.filter;
      document.querySelectorAll('.filter-chip').forEach(c => c.classList.toggle('active', c === btn));
      renderTaskList();
    });
  });

  $('btn-new-task').addEventListener('click', () => {
    switchSection('tasks');
    state.selectedTaskId = null;
    state.selectedTask = null;
    renderTaskList();
    renderTimeline();
    $('prompt-input').focus();
  });

  $('btn-back-chat').addEventListener('click', () => api.close());
  $('btn-refresh').addEventListener('click', () => refreshAll());
  $('btn-code-mode').addEventListener('click', () => api.openCodeMode());

  $('btn-attach-folder').addEventListener('click', async () => {
    const res = await api.pickFolder();
    if (res && !res.canceled && res.ok === true && res.path) {
      if (!state.attachedFolders.includes(res.path)) {
        state.attachedFolders.push(res.path);
        renderAttachedPills();
      }
      refreshFolders();
    }
  });

  async function sendTaskPrompt() {
    const input = $('prompt-input');
    const prompt = input.value.trim();
    if (!prompt) return;
    input.value = '';
    const res = await api.createTask({
      prompt,
      conversationId: state.selectedTask?.conversationId || undefined,
      folderPaths: state.attachedFolders,
      enableTools: $('chk-enable-tools').checked,
    });
    if (res && res.task && res.task.id) {
      state.selectedTaskId = res.task.id;
      state.selectedTask = res.task;
      await refreshTasks();
    }
  }

  $('btn-send-task').addEventListener('click', sendTaskPrompt);
  $('prompt-input').addEventListener('keydown', e => {
    if (e.key === 'Enter' && !e.shiftKey) {
      e.preventDefault();
      sendTaskPrompt();
    }
  });

  $('btn-task-pause').addEventListener('click', async () => {
    if (!state.selectedTaskId) return;
    await api.taskAction(state.selectedTaskId, 'pause');
    await refreshTasks();
  });

  $('btn-task-resume').addEventListener('click', async () => {
    if (!state.selectedTaskId) return;
    await api.taskAction(state.selectedTaskId, 'resume');
    await refreshTasks();
  });

  $('btn-task-stop').addEventListener('click', async () => {
    if (!state.selectedTaskId) return;
    await api.taskAction(state.selectedTaskId, 'stop');
    await refreshTasks();
  });

  $('btn-task-archive').addEventListener('click', async () => {
    if (!state.selectedTaskId) return;
    await api.taskAction(state.selectedTaskId, 'archive');
    state.selectedTaskId = null;
    state.selectedTask = null;
    await refreshTasks();
  });

  $('btn-create-schedule').addEventListener('click', async () => {
    const name = $('sched-name').value.trim();
    const cron = $('sched-cron').value.trim();
    const prompt = $('sched-prompt').value.trim();
    if (!name || !cron || !prompt) return;
    await api.createSchedule({
      name,
      cron,
      prompt,
      enabled: true,
      folderPaths: state.attachedFolders,
    });
    $('sched-name').value = '';
    $('sched-cron').value = '';
    $('sched-prompt').value = '';
    await refreshSchedules();
  });

  $('btn-add-folder').addEventListener('click', async () => {
    await api.pickFolder();
    await refreshFolders();
  });

  $('toggle-folder-search').addEventListener('change', async e => {
    await api.setAllowFolderSearch(e.target.checked);
    await refreshFolders();
  });

  $('btn-add-mcp').addEventListener('click', async () => {
    const name = $('mcp-name').value.trim();
    const command = $('mcp-command').value.trim();
    const argsRaw = $('mcp-args').value.trim();
    if (!name || !command) return;
    const args = argsRaw ? argsRaw.split(/\s+/).filter(Boolean) : [];
    await api.addMcpServer({name, command, args, enabled: true});
    $('mcp-name').value = '';
    $('mcp-command').value = '';
    $('mcp-args').value = '';
    await refreshMcpAndTools();
  });

  api.onEvent(handleSseEvent);
  api.onOpened(() => refreshAll());
  refreshAll();
})();
