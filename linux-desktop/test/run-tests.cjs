#!/usr/bin/env node
// SPDX-License-Identifier: MIT
'use strict';

const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const http = require('node:http');
const path = require('node:path');
const {execFileSync} = require('node:child_process');

const DESKTOP_DIR = path.resolve(__dirname, '..');
const REPO_ROOT = path.resolve(DESKTOP_DIR, '..');
const TMP_ROOT = path.join(REPO_ROOT, '.tmp', `desktop-tests-${process.pid}`);

fs.mkdirSync(TMP_ROOT, {recursive: true});
process.on('exit', () => {
  try {
    fs.rmSync(TMP_ROOT, {recursive: true, force: true});
  } catch {}
});

test('Rust N-API native addon loads and exposes all 1.21.1 exports', () => {
  const addonPath = path.join(DESKTOP_DIR, 'native', 'gemini_native.node');
  assert.ok(fs.existsSync(addonPath), 'gemini_native.node must exist');
  const native = require(addonPath);

  for (const fn of [
    'ping',
    'getMachineDeviceIdentifier',
    'captureWindowPng',
    'removeTreeBestEffort',
    'getForegroundAppInfo',
    'getCaretPosition',
    'getActiveWindowA11yTree',
    'getSelectedText',
    'setForegroundWindow',
    'injectUnicodeText',
    'pasteCtrlV',
  ]) {
    assert.equal(typeof native[fn], 'function', `Missing native export: ${fn}`);
  }

  assert.equal(native.ping(), 'gemini-native-linux');

  const machineId = native.getMachineDeviceIdentifier();
  assert.equal(typeof machineId, 'string');
  if (fs.existsSync('/etc/machine-id')) {
    const expected = fs.readFileSync('/etc/machine-id', 'utf8').trim();
    assert.equal(machineId, expected);
  }

  const invalidCap = native.captureWindowPng('0x0');
  assert.ok(Buffer.isBuffer(invalidCap));
  assert.equal(invalidCap.length, 0);

  // removeTreeBestEffort must refuse '/' and delete a nested temp directory
  assert.equal(native.removeTreeBestEffort('/'), false);
  const victim = path.join(TMP_ROOT, 'victim-tree', 'nested');
  fs.mkdirSync(victim, {recursive: true});
  fs.writeFileSync(path.join(victim, 'file.txt'), 'hello');
  const victimRoot = path.join(TMP_ROOT, 'victim-tree');
  assert.equal(native.removeTreeBestEffort(victimRoot), true);
  assert.equal(fs.existsSync(victimRoot), false);
});

test('connector-bridge.cjs full HTTP + SSE contract against local mock server', async () => {
  const {ConnectorClient, normalizePosixPath} = require(
    path.join(DESKTOP_DIR, 'src', 'connector-bridge.cjs')
  );

  // POSIX path preservation
  assert.equal(normalizePosixPath('/Home/User/MyProj/'), '/Home/User/MyProj');
  assert.equal(normalizePosixPath('/'), '/');
  assert.equal(normalizePosixPath('/tmp/CamelCase/Sub///'), '/tmp/CamelCase/Sub');

  const TOKEN = 'test-secret-bearer-token-12345';
  const mounted = new Map();
  const attached = new Map();
  let allowFolderSearch = true;
  const lifecycleCalls = [];
  const sseClients = new Set();
  const tasks = new Map();
  const schedules = new Map();
  const mcpServers = [];
  const approvals = [
    {
      id: 'apr_1',
      taskId: 'task_1',
      conversationId: 'c_1234',
      toolCallId: 'tc_1',
      toolName: 'run_command',
      intent: 'Run curl',
      args: {CommandLine: 'curl https://example.com', RequiresNetworkAccess: true},
      requiresNetwork: true,
      destructive: false,
    },
  ];
  const approvalDecisions = [];

  function readJson(req) {
    return new Promise(resolve => {
      const chunks = [];
      req.on('data', c => chunks.push(c));
      req.on('end', () => {
        try {
          resolve(JSON.parse(Buffer.concat(chunks).toString('utf8') || '{}'));
        } catch {
          resolve({});
        }
      });
    });
  }

  function broadcast(event, data) {
    const frame = `event: ${event}\ndata: ${JSON.stringify(data)}\n\n`;
    for (const res of sseClients) {
      res.write(frame);
    }
  }

  const server = http.createServer(async (req, res) => {
    if (req.headers.authorization !== `Bearer ${TOKEN}`) {
      res.writeHead(401, {'Content-Type': 'application/json'});
      res.end(JSON.stringify({ok: false, error: 'unauthorized'}));
      return;
    }

    const u = new URL(req.url, 'http://127.0.0.1');
    const pathname = u.pathname;
    const sendJson = (obj, code = 200) => {
      res.writeHead(code, {'Content-Type': 'application/json'});
      res.end(JSON.stringify(obj));
    };

    if (req.method === 'GET' && pathname === '/api/v1/events') {
      res.writeHead(200, {
        'Content-Type': 'text/event-stream; charset=utf-8',
        'Cache-Control': 'no-cache',
        Connection: 'keep-alive',
      });
      res.write(': connected\n\n');
      sseClients.add(res);
      req.on('close', () => sseClients.delete(res));
      return;
    }

    if (req.method === 'GET' && pathname === '/api/v1/status') {
      return sendJson({
        connected: true,
        deviceId: 'dev-uuid-v5',
        accountEmail: 'tester@example.com',
        mockCloud: true,
        sandboxAvailable: true,
        allowFolderSearch,
        toolCount: 42,
      });
    }

    if (req.method === 'GET' && pathname === '/api/v1/folders') {
      const chat = u.searchParams.get('chat') || '';
      return sendJson({
        mounted: [...mounted.values()],
        attached: [...(attached.get(chat) || [])],
        allowFolderSearch,
        sandboxAvailable: true,
      });
    }

    if (req.method === 'POST' && pathname === '/api/v1/folders/mount') {
      const body = await readJson(req);
      mounted.set(body.path, {id: body.path, path: body.path, name: path.basename(body.path)});
      if (body.chat) {
        const set = attached.get(body.chat) || new Set();
        set.add(body.path);
        attached.set(body.chat, set);
      }
      return sendJson({ok: true, status: 'NEWLY_CONNECTED'});
    }

    if (req.method === 'POST' && pathname === '/api/v1/folders/attach') {
      const body = await readJson(req);
      const set = attached.get(body.chat) || new Set();
      if (body.attached) set.add(body.path);
      else set.delete(body.path);
      attached.set(body.chat, set);
      return sendJson({ok: true, status: body.attached ? 'NEWLY_CONNECTED' : 'DETACHED'});
    }

    if (req.method === 'POST' && pathname === '/api/v1/folders/unmount') {
      const body = await readJson(req);
      mounted.delete(body.path);
      for (const set of attached.values()) set.delete(body.path);
      return sendJson({ok: true, status: 'UNMOUNTED'});
    }

    if (req.method === 'POST' && pathname === '/api/v1/folders/settings') {
      const body = await readJson(req);
      allowFolderSearch = body.allowFolderSearch === true;
      return sendJson({ok: true, status: 'OK', allowFolderSearch});
    }

    if (req.method === 'POST' && pathname === '/api/v1/turns/lifecycle') {
      const body = await readJson(req);
      lifecycleCalls.push(body);
      return sendJson({ok: true});
    }

    if (req.method === 'GET' && pathname === '/api/v1/tasks') {
      return sendJson({tasks: [...tasks.values()]});
    }

    if (req.method === 'POST' && pathname === '/api/v1/tasks') {
      const body = await readJson(req);
      const task = {
        id: 'task_1',
        conversationId: body.conversationId || 'c_abcd',
        title: body.prompt,
        prompt: body.prompt,
        status: 'in_progress',
        folderPaths: body.folderPaths || [],
        enableTools: body.enableTools !== false,
        messages: [{id: 'm1', role: 'user', text: body.prompt}],
        events: [],
      };
      tasks.set(task.id, task);
      return sendJson({ok: true, task});
    }

    if (req.method === 'GET' && pathname.startsWith('/api/v1/tasks/')) {
      const id = decodeURIComponent(pathname.slice('/api/v1/tasks/'.length));
      return sendJson({task: tasks.get(id) || null});
    }

    if (req.method === 'POST' && pathname.endsWith('/action')) {
      const id = decodeURIComponent(pathname.split('/')[4]);
      const body = await readJson(req);
      const task = tasks.get(id);
      if (task) task.status = body.action === 'pause' ? 'paused' : 'ready';
      return sendJson({ok: true, task});
    }

    if (req.method === 'GET' && pathname === '/api/v1/schedules') {
      return sendJson({schedules: [...schedules.values()]});
    }

    if (req.method === 'POST' && pathname === '/api/v1/schedules') {
      const body = await readJson(req);
      const s = {id: 'sched_1', ...body};
      schedules.set(s.id, s);
      return sendJson({ok: true, schedule: s});
    }

    if (req.method === 'POST' && pathname === '/api/v1/schedules/sched_1/execute') {
      return sendJson({ok: true, taskId: 'task_1'});
    }

    if (req.method === 'DELETE' && pathname === '/api/v1/schedules/sched_1') {
      schedules.delete('sched_1');
      return sendJson({ok: true});
    }

    if (req.method === 'GET' && pathname === '/api/v1/mcp/servers') {
      return sendJson({servers: mcpServers});
    }

    if (req.method === 'POST' && pathname === '/api/v1/mcp/servers') {
      const body = await readJson(req);
      const srv = {...body, status: 'connected', toolCount: 2};
      mcpServers.push(srv);
      return sendJson({ok: true, server: srv});
    }

    if (req.method === 'GET' && pathname === '/api/v1/tools') {
      return sendJson({tools: [{name: 'list_dir', group: 'device_tools_agent', enabled: true}]});
    }

    if (req.method === 'GET' && pathname === '/api/v1/approvals') {
      return sendJson({approvals});
    }

    if (req.method === 'POST' && pathname.startsWith('/api/v1/approvals/')) {
      const id = decodeURIComponent(pathname.slice('/api/v1/approvals/'.length));
      const body = await readJson(req);
      approvalDecisions.push({id, approved: body.approved});
      return sendJson({ok: true, id, approved: body.approved});
    }

    sendJson({ok: false, error: 'not found'}, 404);
  });

  await new Promise(resolve => server.listen(0, '127.0.0.1', resolve));
  const {port} = server.address();
  const baseUrl = `http://127.0.0.1:${port}`;

  const client = new ConnectorClient({
    url: baseUrl,
    token: TOKEN,
    reconnectBaseMs: 50,
    reconnectMaxMs: 100,
  });

  try {
    // Unauthorized client gets rejected
    const badClient = new ConnectorClient({url: baseUrl, token: 'wrong-token'});
    const badStatus = await badClient.getStatus();
    assert.equal(badStatus.connected, false);

    // Status
    const status = await client.getStatus();
    assert.equal(status.connected, true);
    assert.equal(status.mockCloud, true);
    assert.equal(status.toolCount, 42);

    // Connected folders lifecycle
    const mRes = await client.mountFolder('c_1234', '/home/xxnuo/Project/');
    assert.equal(mRes.ok, true);
    assert.equal(mRes.status, 'NEWLY_CONNECTED');

    let fl = await client.listFolders('c_1234');
    assert.equal(fl.mounted.length, 1);
    assert.equal(fl.mounted[0].path, '/home/xxnuo/Project');
    assert.deepEqual(fl.attached, ['/home/xxnuo/Project']);
    assert.equal(fl.sandboxAvailable, true);

    const dRes = await client.detachFolder('c_1234', '/home/xxnuo/Project');
    assert.equal(dRes.ok, true);
    assert.equal(dRes.status, 'DETACHED');

    const aRes = await client.attachFolder('c_1234', '/home/xxnuo/Project');
    assert.equal(aRes.ok, true);

    const sRes = await client.setAllowFolderSearch(false);
    assert.equal(sRes.ok, true);
    fl = await client.listFolders('c_1234');
    assert.equal(fl.allowFolderSearch, false);

    const uRes = await client.unmountFolder('/home/xxnuo/Project');
    assert.equal(uRes.ok, true);

    // Turn lifecycle
    const lcRes = await client.notifyTurnLifecycle({
      conversationId: 'c_1234',
      phase: 'start',
      clientTools: true,
      deviceId: 'dev-uuid-v5',
    });
    assert.equal(lcRes.ok, true);
    assert.equal(lifecycleCalls.length, 1);
    assert.equal(lifecycleCalls[0].conversationId, 'c_1234');
    assert.equal(lifecycleCalls[0].clientTools, true);

    // Tasks
    const created = await client.createTask({
      prompt: 'List files',
      folderPaths: ['/home/xxnuo/Project/'],
      enableTools: true,
    });
    assert.equal(created.ok, true);
    assert.equal(created.task.id, 'task_1');
    assert.deepEqual(created.task.folderPaths, ['/home/xxnuo/Project']);

    const list = await client.listTasks('all');
    assert.equal(list.length, 1);
    const detail = await client.getTask('task_1');
    assert.equal(detail.id, 'task_1');
    const paused = await client.taskAction('task_1', 'pause');
    assert.equal(paused.task.status, 'paused');

    // Schedules
    const sched = await client.createSchedule({name: 'Morning', cron: '0 9 * * *', prompt: 'Hi'});
    assert.equal(sched.ok, true);
    assert.equal((await client.listSchedules()).length, 1);
    assert.equal((await client.executeSchedule('sched_1')).taskId, 'task_1');
    await client.deleteSchedule('sched_1');
    assert.equal((await client.listSchedules()).length, 0);

    // MCP & Tools
    await client.addMcpServer({name: 'fs', command: 'npx', args: ['-y', 'mcp-fs']});
    assert.equal((await client.listMcpServers()).length, 1);
    assert.equal((await client.listTools())[0].name, 'list_dir');

    // Approvals
    assert.equal((await client.listApprovals()).length, 1);
    const apr = await client.resolveApproval('apr_1', true);
    assert.equal(apr.ok, true);
    assert.deepEqual(approvalDecisions, [{id: 'apr_1', approved: true}]);

    // SSE stream events + reset callback
    const folderEvents = [];
    const tokenEvents = [];
    const allEvents = [];
    let resetCount = 0;

    client.onFoldersChanged(chat => folderEvents.push(chat));
    client.onTokenRequest(() => tokenEvents.push(true));
    client.onEvent(e => allEvents.push(e));
    client.onReset(() => { resetCount++; });

    // Wait for SSE client connection
    for (let i = 0; i < 40 && sseClients.size === 0; i++) {
      await new Promise(r => setTimeout(r, 25));
    }
    assert.equal(sseClients.size, 1, 'SSE client should connect');

    broadcast('folders_changed', {chat: 'c_1234'});
    broadcast('token_request', {});
    broadcast('tool_call', {taskId: 'task_1', toolCallId: 'tc_9', toolName: 'list_dir', args: {}});
    broadcast('approval_required', {approval: approvals[0]});

    for (let i = 0; i < 40 && allEvents.length < 4; i++) {
      await new Promise(r => setTimeout(r, 25));
    }
    assert.deepEqual(folderEvents, ['c_1234']);
    assert.equal(tokenEvents.length, 1);
    assert.ok(allEvents.some(e => e.event === 'tool_call'));
    assert.ok(allEvents.some(e => e.event === 'approval_required'));

    // Disconnect SSE from server side -> triggers onReset
    for (const r of sseClients) r.end();
    for (let i = 0; i < 40 && resetCount === 0; i++) {
      await new Promise(r => setTimeout(r, 25));
    }
    assert.ok(resetCount >= 1, 'onReset should fire on SSE disconnect');
  } finally {
    client.stopEvents();
    for (const r of sseClients) r.destroy();
    await new Promise(resolve => server.close(resolve));
  }
});

test('linux.cjs XDG paths, autostart, accelerator, and updates', async () => {
  const prevState = process.env.XDG_STATE_HOME;
  const prevConfig = process.env.XDG_CONFIG_HOME;
  const xdgState = path.join(TMP_ROOT, 'xdg-state');
  const xdgConfig = path.join(TMP_ROOT, 'xdg-config');
  process.env.XDG_STATE_HOME = xdgState;
  process.env.XDG_CONFIG_HOME = xdgConfig;

  try {
    const linux = require(path.join(DESKTOP_DIR, 'src', 'linux.cjs'));
    assert.equal(linux.logDir(), path.join(xdgState, 'gemini-desktop', 'logs'));
    assert.equal(linux.crashDir(), path.join(xdgState, 'gemini-desktop', 'Crashpad'));
    assert.equal(linux.autostartStatus(), false);
    assert.equal(linux.setAutostart(true), true);
    assert.equal(linux.autostartStatus(), true);
    assert.equal(linux.setAutostart(false), true);
    assert.equal(linux.autostartStatus(), false);

    assert.equal(linux.accelerator('Ctrl+Alt+G'), 'Control+Alt+G');
    assert.equal(linux.accelerator('Win+Shift+G'), 'Super+Shift+G');
    assert.equal(linux.accelerator('None'), null);

    const upd = await linux.updates();
    assert.equal(upd.status, 'unavailable');

    // Non-overlapping top-bar / back-bar / main content / tasks layout math
    const normal = linux.computeLayoutBounds({x: 60, y: 60, width: 1200, height: 900}, 36, 0);
    assert.deepEqual(normal.topBar, {x: 0, y: 0, width: 1200, height: 36});
    assert.deepEqual(normal.content, {x: 0, y: 36, width: 1200, height: 864});
    assert.deepEqual(normal.tasks, {x: 0, y: 36, width: 1200, height: 864});
    assert.ok(normal.topBar.y + normal.topBar.height <= normal.content.y);
    assert.ok(normal.topBar.y + normal.topBar.height <= normal.tasks.y);

    const withBackBar = linux.computeLayoutBounds({width: 1200, height: 900}, 36, 44);
    assert.deepEqual(withBackBar.topBar, {x: 0, y: 0, width: 1200, height: 36});
    assert.deepEqual(withBackBar.backBar, {x: 0, y: 36, width: 1200, height: 44});
    assert.deepEqual(withBackBar.content, {x: 0, y: 80, width: 1200, height: 820});
    assert.deepEqual(withBackBar.tasks, {x: 0, y: 36, width: 1200, height: 864});
    assert.equal(
      withBackBar.topBar.height + withBackBar.backBar.height + withBackBar.content.height,
      900
    );

    const tiny = linux.computeLayoutBounds({width: 300, height: 20}, 36, 44);
    assert.deepEqual(tiny.topBar, {x: 0, y: 0, width: 300, height: 20});
    assert.equal(tiny.content.height, 0);
    assert.equal(tiny.tasks.height, 0);
    assert.ok(tiny.topBar.y + tiny.topBar.height <= tiny.content.y);
    assert.ok(tiny.topBar.y + tiny.topBar.height <= tiny.tasks.y);
  } finally {
    if (prevState === undefined) delete process.env.XDG_STATE_HOME;
    else process.env.XDG_STATE_HOME = prevState;
    if (prevConfig === undefined) delete process.env.XDG_CONFIG_HOME;
    else process.env.XDG_CONFIG_HOME = prevConfig;
  }
});

test('prepare.cjs builds patched 1.21.1 app cleanly and all JS/UI files validate', () => {
  const {prepare} = require(path.join(DESKTOP_DIR, 'prepare.cjs'));
  const outDir = path.join(TMP_ROOT, 'prepared-app');
  const result = prepare({outDir, quiet: true});
  assert.equal(result.rulesApplied, 57);

  const mainJs = fs.readFileSync(path.join(outDir, 'src', 'main.js'), 'utf8');
  assert.ok(mainJs.includes('require("./linux.cjs").start('));
  assert.ok(mainJs.includes('require("./connector-bridge.cjs").listFolders('));
  assert.ok(mainJs.includes('require("./connector-bridge.cjs").normalizePosixPath('));
  assert.ok(mainJs.includes('function Zm() { return true; }'));
  assert.ok(mainJs.includes('notifyTurnLifecycle('));
  assert.ok(mainJs.includes('require("./tasks-view.cjs").init('));
  assert.ok(mainJs.includes('CmdOrCtrl+Shift+T'));
  assert.ok(mainJs.includes('frame:!0,autoHideMenuBar:!0'));
  assert.equal(mainJs.includes('titleBarStyle:"hidden"'), false);
  assert.equal(mainJs.includes('titleBarOverlay:'), false);
  assert.equal(mainJs.includes('setTitleBarOverlay('), false);
  assert.ok(mainJs.includes('computeLayoutBounds(e.getContentBounds(),Me)'));
  assert.ok(mainJs.includes('computeLayoutBounds(h.getContentBounds(),Me,zl)'));
  assert.match(
    mainJs,
    /before-input-event.*?toLowerCase\(\)\s*===\s*"t".*?tasks-view\.cjs"\)\.toggle\(\)/
  );

  const tasksJs = fs.readFileSync(path.join(outDir, 'src', 'tasks-ui', 'tasks.js'), 'utf8');
  assert.ok(tasksJs.includes('res.ok === true && res.path'));
  assert.ok(tasksJs.includes('tool.destructive || tool.requiresApproval'));

  const pkg = JSON.parse(fs.readFileSync(path.join(outDir, 'package.json'), 'utf8'));
  assert.equal(pkg.version, '1.21.1');
  assert.equal(pkg.desktopName, 'com.google.Gemini.desktop');

  const topBarHtml = fs.readFileSync(path.join(outDir, 'src', 'top_bar', 'top_bar.html'), 'utf8');
  assert.ok(topBarHtml.includes('id="btn-tasks"'));
  assert.ok(topBarHtml.includes('id="btn-code-mode"'));
  assert.ok(topBarHtml.includes('--window-controls-width:0px'));
  assert.ok(topBarHtml.includes('inset-inline-end:0'));
  assert.ok(topBarHtml.includes('border-bottom:1px solid var(--border-bottom)'));

  // Syntax check all JS/CJS files in prepared app
  for (const rel of [
    'src/main.js',
    'src/linux.cjs',
    'src/connector-bridge.cjs',
    'src/tasks-view.cjs',
    'src/top_bar/top_bar_preload.js',
    'src/tasks-ui/tasks-preload.js',
    'src/tasks-ui/tasks.js',
  ]) {
    execFileSync(process.execPath, ['--check', path.join(outDir, rel)], {stdio: 'pipe'});
  }

  // Ensure zero emojis in tasks-ui files
  const emojiRe = /\p{Extended_Pictographic}/u;
  for (const rel of ['src/tasks-ui/index.html', 'src/tasks-ui/tasks.css', 'src/tasks-ui/tasks.js']) {
    const content = fs.readFileSync(path.join(outDir, rel), 'utf8');
    assert.equal(emojiRe.test(content), false, `Emoji found in ${rel}`);
  }
});

test('gemini-desktop-linux launcher spawns connector, parses ready line, and passes env to Electron', () => {
  const launcher = path.join(DESKTOP_DIR, 'gemini-desktop-linux');
  execFileSync('bash', ['-n', launcher], {stdio: 'pipe'});

  const fakeConnector = path.join(TMP_ROOT, 'fake-connector.sh');
  const fakeElectron = path.join(TMP_ROOT, 'fake-electron.sh');
  const capturedEnvFile = path.join(TMP_ROOT, 'captured-env.txt');

  fs.writeFileSync(
    fakeConnector,
    `#!/usr/bin/env bash
echo '{"type":"ready","url":"http://127.0.0.1:45678","token":"tok-abc-999","mockCloud":true}'
sleep 30
`,
    {mode: 0o755}
  );
  fs.writeFileSync(
    fakeElectron,
    `#!/usr/bin/env bash
printf "URL=%s\\nTOKEN=%s\\nDEVICE=%s\\nPACKAGED=%s\\nAPP=%s\\n" \\
  "$AGY_CONNECTOR_URL" "$AGY_CONNECTOR_TOKEN" "$AGY_DEVICE_ID" "$ELECTRON_FORCE_IS_PACKAGED" "$1" > "${capturedEnvFile}"
`,
    {mode: 0o755}
  );

  execFileSync(launcher, ['--mock-cloud', '--connector-bin', fakeConnector], {
    env: {
      ...process.env,
      GEMINI_ELECTRON: fakeElectron,
      AGY_CONNECTOR_URL: '',
      AGY_CONNECTOR_TOKEN: '',
    },
    stdio: 'pipe',
  });

  const captured = fs.readFileSync(capturedEnvFile, 'utf8');
  assert.match(captured, /^URL=http:\/\/127\.0\.0\.1:45678$/m);
  assert.match(captured, /^TOKEN=tok-abc-999$/m);
  assert.match(
    captured,
    /^DEVICE=[0-9a-f]{8}-[0-9a-f]{4}-5[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/m
  );
  assert.match(captured, /^PACKAGED=true$/m);
});

test('prepare.cjs pure-Node ASAR unpacker and CLI flags work end-to-end', () => {
  const asarPath = path.join(REPO_ROOT, 'current', 'win-1.21.1', 'extracted', 'resources', 'app.asar');
  assert.ok(fs.existsSync(asarPath), 'app.asar must exist for ASAR extraction test');

  const extractedDir = path.join(TMP_ROOT, 'asar-extracted');
  execFileSync(
    process.execPath,
    [path.join(DESKTOP_DIR, 'prepare.cjs'), '--extract-asar', asarPath, extractedDir, '--quiet'],
    {stdio: 'pipe'}
  );
  assert.ok(fs.existsSync(path.join(extractedDir, 'src', 'main.js')));
  assert.ok(fs.existsSync(path.join(extractedDir, 'assets', 'icon.png')));
  assert.ok(fs.existsSync(path.join(extractedDir, 'src', '_locales', 'en', 'messages.json')));

  const cliOutDir = path.join(TMP_ROOT, 'cli-prepared-app');
  execFileSync(
    process.execPath,
    [
      path.join(DESKTOP_DIR, 'prepare.cjs'),
      '--source',
      extractedDir,
      '--out',
      cliOutDir,
      '--native',
      path.join(DESKTOP_DIR, 'native', 'gemini_native.node'),
      '--quiet',
    ],
    {stdio: 'pipe'}
  );
  assert.ok(fs.existsSync(path.join(cliOutDir, 'src', 'main.js')));
  assert.ok(fs.existsSync(path.join(cliOutDir, 'src', 'gemini_native.node')));
  assert.ok(fs.existsSync(path.join(cliOutDir, 'src', 'tasks-ui', 'index.html')));

  const asarDirectOut = path.join(TMP_ROOT, 'asar-direct-app');
  execFileSync(
    process.execPath,
    [
      path.join(DESKTOP_DIR, 'prepare.cjs'),
      '--asar',
      asarPath,
      '--out',
      asarDirectOut,
      '--native',
      path.join(DESKTOP_DIR, 'native', 'gemini_native.node'),
      '--quiet',
    ],
    {stdio: 'pipe'}
  );
  assert.ok(fs.existsSync(path.join(asarDirectOut, 'src', 'tasks-view.cjs')));
});

test('gemini-desktop-linux supports --device-id, flags.conf, --no-connector, and installed mode', () => {
  const launcherSrc = path.join(DESKTOP_DIR, 'gemini-desktop-linux');
  const installedBinDir = path.join(TMP_ROOT, 'fake-usr-bin');
  const installedLauncher = path.join(installedBinDir, 'gemini-desktop');
  const fakeAppDir = path.join(TMP_ROOT, 'fake-installed-app');
  const xdgConfig = path.join(TMP_ROOT, 'xdg-cfg-launcher');
  const xdgRuntime = path.join(TMP_ROOT, 'xdg-rt-launcher');
  fs.mkdirSync(installedBinDir, {recursive: true});
  fs.mkdirSync(path.join(fakeAppDir, 'src'), {recursive: true});
  fs.mkdirSync(xdgConfig, {recursive: true});
  fs.mkdirSync(xdgRuntime, {recursive: true});
  fs.copyFileSync(launcherSrc, installedLauncher);
  fs.chmodSync(installedLauncher, 0o755);
  fs.writeFileSync(path.join(fakeAppDir, 'src', 'main.js'), '// stub\n');
  fs.writeFileSync(
    path.join(xdgConfig, 'gemini-desktop-flags.conf'),
    '# comment line\n\n--ozone-platform-hint=auto\n--enable-wayland-ime\n'
  );

  const fakeElectron = path.join(TMP_ROOT, 'fake-electron-installed.sh');
  const capturedFile = path.join(TMP_ROOT, 'captured-installed.txt');
  fs.writeFileSync(
    fakeElectron,
    `#!/usr/bin/env bash
printf "DEVICE=%s\\nURL=%s\\nARGS=%s\\n" "$AGY_DEVICE_ID" "\${AGY_CONNECTOR_URL:-}" "$*" > "${capturedFile}"
`,
    {mode: 0o755}
  );

  const customDevice = '11111111-2222-5333-8444-555555555555';
  execFileSync(
    installedLauncher,
    ['--no-connector', '--device-id', customDevice, '--open-settings'],
    {
      env: {
        ...process.env,
        GEMINI_APP_DIR: fakeAppDir,
        GEMINI_ELECTRON: fakeElectron,
        XDG_CONFIG_HOME: xdgConfig,
        XDG_RUNTIME_DIR: xdgRuntime,
        AGY_DEVICE_ID: '',
        AGY_CONNECTOR_URL: '',
      },
      stdio: 'pipe',
    }
  );

  const captured = fs.readFileSync(capturedFile, 'utf8');
  assert.match(captured, new RegExp(`^DEVICE=${customDevice}$`, 'm'));
  assert.match(captured, /^URL=$/m);
  assert.match(captured, /--ozone-platform-hint=auto/);
  assert.match(captured, /--enable-wayland-ime/);
  assert.match(captured, /--open-settings/);
});
