# Gemini Desktop Linux <-> agy-gemini Connector HTTP/SSE Contract (v1)

This document defines the exact loopback HTTP + Server-Sent Events (SSE) API contract between the Linux Electron shell (`linux-desktop/src/connector-bridge.cjs` + `linux-desktop/src/tasks-ui/`) and the `agy-gemini connector` daemon.

## 1. Transport, Discovery, and Authentication

- **Bind address**: Loopback only (`http://127.0.0.1:<port>`), ephemeral port chosen by `agy-gemini connector`.
- **Environment variables passed to Electron**:
  - `AGY_CONNECTOR_URL`: Base URL without trailing slash (e.g. `http://127.0.0.1:43210`).
  - `AGY_CONNECTOR_TOKEN`: Per-process random bearer token (e.g. 32 bytes hex or base64url).
- **Launcher stdout readiness handshake**:
  When spawned by `linux-desktop/gemini-desktop-linux`:
  ```bash
  agy-gemini connector --device-id <uuid> [--mock-cloud]
  ```
  `agy-gemini connector` emits a single newline-delimited JSON object on stdout as soon as its HTTP server is listening:
  ```json
  {"type":"ready","url":"http://127.0.0.1:43210","token":"<secret>","deviceId":"<uuid>","mockCloud":false}
  ```
- **HTTP Headers**:
  - All endpoints (including SSE `/api/v1/events`) require:
    `Authorization: Bearer <AGY_CONNECTOR_TOKEN>`
  - Requests with a JSON body include `Content-Type: application/json`.
  - Unauthorized requests return `401 Unauthorized` with `{"ok":false,"error":"unauthorized"}`.

## 2. Device & Status

### `GET /api/v1/status`
Returns connector health, identity, and capability flags.

Response `200 OK`:
```json
{
  "connected": true,
  "deviceId": "xxxxxxxx-xxxx-5xxx-xxxx-xxxxxxxxxxxx",
  "accountEmail": "user@example.com",
  "mockCloud": false,
  "sandboxAvailable": true,
  "allowFolderSearch": true,
  "toolCount": 52
}
```

## 3. Connected Folders (Backs `win-1.21.1` Stubs `ho`/`ia`/`$c`/`jc`/`Wp`/`Up`)

All folder paths on Linux are POSIX absolute paths (case-sensitive, forward slashes, no trailing slash except `/`).

### `GET /api/v1/folders?chat=<convId>`
- `chat`: optional conversation ID (`c_<hex>`, `__draft_<wcId>__`, or empty `""` for global).
- Backs `ho(convId)`.

Response `200 OK`:
```json
{
  "mounted": [
    {"id": "folder-1", "path": "/home/user/project", "name": "project"}
  ],
  "attached": ["/home/user/project"],
  "allowFolderSearch": true,
  "sandboxAvailable": true
}
```

### `POST /api/v1/folders/mount`
- Mounts a folder globally and (when `chat` is non-empty) attaches it to `chat`.
- Backs `ia(convId, folderPath)`.

Request:
```json
{"chat": "c_1234abcd", "path": "/home/user/project"}
```
Response `200 OK`:
```json
{"ok": true, "status": "NEWLY_CONNECTED", "error": ""}
```
Status values: `"NEWLY_CONNECTED" | "ALREADY_CONNECTED" | "FAILED_ACCESS_DENIED" | "FAILED_UNKNOWN"`.

### `POST /api/v1/folders/attach`
- Attaches or detaches a mounted folder for a conversation.
- Backs `$c(convId, folderPath)` (`attached: true`) and `jc(convId, folderPath)` (`attached: false`).

Request:
```json
{"chat": "c_1234abcd", "path": "/home/user/project", "attached": true}
```
Response `200 OK`:
```json
{"ok": true, "status": "NEWLY_CONNECTED"}
```
Status values: `"NEWLY_CONNECTED" | "ALREADY_CONNECTED" | "DETACHED" | "NOT_ATTACHED" | "FAILED_ACCESS_DENIED" | "FAILED_UNKNOWN"`.

### `POST /api/v1/folders/unmount`
- Unmounts a folder globally and detaches it from all conversations.
- Backs `Wp(folderPath)`.

Request:
```json
{"path": "/home/user/project"}
```
Response `200 OK`:
```json
{"ok": true, "status": "UNMOUNTED"}
```

### `POST /api/v1/folders/settings`
- Toggles folder search discovery (`find_folders`).
- Backs `Up(allowFolderSearch)`.

Request:
```json
{"allowFolderSearch": true}
```
Response `200 OK`:
```json
{"ok": true, "status": "OK", "allowFolderSearch": true}
```

## 4. Turn Lifecycle (Backs `notifyTurnLifecycle` -> `ExecuteRemoteTools`)

### `POST /api/v1/turns/lifecycle`
Called whenever `gemini.google.com` invokes `window.geminiNative.notifyTurnLifecycle(conversationId, phase, clientTools)`. When `phase === "start"` and `clientTools === true`, `agy-gemini connector` opens (or keeps open) the `GeminiNotifyService/ExecuteRemoteTools` stream for `conversationId` + `deviceId`.

Request:
```json
{
  "conversationId": "c_1234abcd",
  "phase": "start",
  "clientTools": true,
  "deviceId": "xxxxxxxx-xxxx-5xxx-xxxx-xxxxxxxxxxxx"
}
```
Response `200 OK`:
```json
{"ok": true}
```

## 5. Tasks

### `GET /api/v1/tasks`
Optional query: `?status=all|in_progress|needs_attention|ready|paused|completed|failed|archived`.

Response `200 OK`:
```json
{
  "tasks": [
    {
      "id": "task_01",
      "conversationId": "c_1234abcd",
      "title": "Inspect repository build",
      "prompt": "Check the build status",
      "status": "in_progress",
      "folderPaths": ["/home/user/project"],
      "enableTools": true,
      "createdAt": "2026-11-28T00:00:00Z",
      "updatedAt": "2026-11-28T00:00:10Z",
      "pendingApprovals": 0
    }
  ]
}
```

### `GET /api/v1/tasks/:id`
Returns full task detail including conversation messages and tool execution timeline.

Response `200 OK`:
```json
{
  "task": {
    "id": "task_01",
    "conversationId": "c_1234abcd",
    "title": "Inspect repository build",
    "prompt": "Check the build status",
    "status": "in_progress",
    "folderPaths": ["/home/user/project"],
    "enableTools": true,
    "createdAt": "2026-11-28T00:00:00Z",
    "updatedAt": "2026-11-28T00:00:10Z",
    "pendingApprovals": 0,
    "messages": [
      {"id": "m1", "role": "user", "text": "Check the build status", "timestamp": "2026-11-28T00:00:00Z"},
      {"id": "m2", "role": "assistant", "text": "Checking now...", "timestamp": "2026-11-28T00:00:02Z"}
    ],
    "events": [
      {
        "id": "ev1",
        "kind": "tool_call",
        "toolCallId": "tc1",
        "toolName": "list_dir",
        "args": {"DirectoryPath": "/home/user/project"},
        "status": "done",
        "result": {
          "ok": true,
          "stdout": "README.md\nsrc/\n",
          "stderr": "",
          "text": "Listed 2 entries",
          "images": []
        },
        "timestamp": "2026-11-28T00:00:03Z"
      }
    ]
  }
}
```

### `POST /api/v1/tasks`
Creates a new task or sends a follow-up prompt on an existing `conversationId`.

Request:
```json
{
  "prompt": "Summarize git status",
  "conversationId": "c_1234abcd",
  "folderPaths": ["/home/user/project"],
  "enableTools": true
}
```
Response `200 OK`:
```json
{"ok": true, "task": {"id": "task_01", "...": "..."}}
```

### `POST /api/v1/tasks/:id/action`
Request:
```json
{"action": "pause"}
```
Allowed actions: `"pause" | "resume" | "stop" | "archive" | "delete"`.

Response `200 OK`:
```json
{"ok": true, "task": {"id": "task_01", "status": "paused"}}
```

## 6. Schedules

- `GET /api/v1/schedules` -> `{"schedules": [{"id","name","prompt","cron","enabled","folderPaths","lastRunAt","nextRunAt"}]}`
- `POST /api/v1/schedules` -> Request: `{"name","prompt","cron","enabled":true,"folderPaths":[]}` -> Response: `{"ok":true,"schedule":{...}}`
- `POST /api/v1/schedules/:id/execute` -> Response: `{"ok":true,"taskId":"..."}`
- `DELETE /api/v1/schedules/:id` -> Response: `{"ok":true}`

## 7. MCP Servers & Tools

- `GET /api/v1/mcp/servers` -> `{"servers": [{"name","command","args":[],"env":{},"enabled":true,"status":"connected","toolCount":4,"error":""}]}`
- `POST /api/v1/mcp/servers` -> Request: `{"name","command","args":[],"env":{},"enabled":true}` -> Response: `{"ok":true,"server":{...}}`
- `GET /api/v1/tools` -> `{"tools": [{"name","group","description","destructive":false,"requiresApproval":false,"enabled":true,"source":"first_party"}]}`

## 8. Tool Approvals

- `GET /api/v1/approvals` -> `{"approvals": [{"id","taskId","conversationId","toolCallId","toolName","intent","reason","args":{},"destructive":false,"requiresNetwork":false,"createdAt"}]}`
- `POST /api/v1/approvals/:id` -> Request: `{"approved": true}` -> Response: `{"ok": true, "id": "...", "approved": true}`

## 9. Server-Sent Events (`GET /api/v1/events`)

`Content-Type: text/event-stream; charset=utf-8`. Each event uses standard SSE `event:` + `data:` JSON frames:

| Event name | Payload |
| --- | --- |
| `status_changed` | Same shape as `GET /api/v1/status` |
| `folders_changed` | `{"chat": "<convId or ''>"}` (triggers `ra` callback in Electron) |
| `task_update` | `{"task": <TaskSummary>}` |
| `turn_chunk` | `{"taskId":"...","conversationId":"...","messageId":"...","delta":"...","done":false}` |
| `tool_call` | `{"taskId":"...","conversationId":"...","toolCallId":"...","toolName":"...","args":{},"timestamp":"..."}` |
| `tool_result` | `{"taskId":"...","conversationId":"...","toolCallId":"...","toolName":"...","ok":true,"stdout":"","stderr":"","text":"","error":"","images":[{"mimeType":"image/png","dataBase64":"..."}],"timestamp":"..."}` |
| `approval_required` | `{"approval": <ApprovalItem>}` |
| `approval_resolved` | `{"id":"...","taskId":"...","approved":true}` |
| `token_request` | `{}` (optional; triggers `Fp` callback in Electron) |
