# agy-gemini 开发记录

本文件记录「用 Gemini Desktop 的登录身份在 Linux 上驱动 `agy`」这一工作的完整过程：已验证的事实、失败过的路径、当前实现，以及剩余需要验证的一步。

- 时间：2026-11-26
- 环境：`Linux 7.3.5-arch1-1 x86_64`，原生 `agy` v1.5.17（`/usr/bin/agy`）
- 产物：`agy-gemini/`（Go，stdlib only）、`docs/gemini-desktop-linux-research.md`（逆向结论）、本记录

---

## 一、结论速览

| 问题 | 结论 | 证据强度 |
| :--- | :--- | :--- |
| Linux `agy` 能否被外部宿主供票 | **能**。`--hub` + 管道 stdin 提供 token 时，agy 立即通过 ConnectRPC 请求宿主 `GetOAuthToken` | 已实测，稳定复现 |
| 宿主协议能否复刻 | **能**。proto 已从二进制内嵌 `FileDescriptorProto` 完整还原，响应必须 `application/proto` | 已实测 |
| 桌面端启动 agy 的方式 | `--host_bridge_url=... --read_host_bridge_token_from_stdin` + `AGY_ENABLE_HUB=1`，token 写入 stdin | 从主程序 Swift 字符串还原，且与实测行为一致 |
| 桌面 client（`839509190550-l232...`）能否直接登录 | **能**。换票需 `client_secret`，已从 `Gemini` 主程序 `0x100caae54`（`0x10f6424f8` 处 35 字节 `XOR 0x5a`）静态还原并经 token 端点 oracle 验证 | 已静态还原 + oracle 实测 |
| 是否有替代 client 可拿 `auth/gemini` | **无需替代**（`1098991175725` 同意阶段对 `gemini` 报 `invalid_scope`） | 已实测（2026-11-26，见第七节） |
| 无 Mac 路径是否走得通 | **走得通**。已从安装包内静态还原应用级 `client_secret` 并内置于 `agy-gemini`，Linux 用户无需 Mac 即可直接 loopback 登录（待端到端实测） | 已验证 secret 与授权页（见第七节 5） |

---

## 二、文件与产物清单

| 路径 | 说明 |
| :--- | :--- |
| `agy-gemini/main.go` | 包装器实现（多账号 `login` / `cli` / `hub` / `accounts` / `use` / `remove` / `token` / `cookies`，内嵌 `assets/`） |
| `agy-gemini/main_test.go` | 单元测试（密钥还原、协议编码、参数解析、内嵌资源与状态预置） |
| `agy-gemini/assets/` | 从 `Gemini.app` 提取并 `//go:embed` 打包的 `auth_completion.html`、`sparkle.svg` 与 `antigravity_state.pbtxt` |
| `agy-gemini/go.mod` | module `agy-gemini`，go 1.27，无第三方依赖 |
| `docs/gemini-desktop-linux-research.md` | 逆向总结（第八节 HostBridge、第九节 Argo、第十节实现） |
| `.tmp/agy-linux.strings` | `/usr/bin/agy` 的 `strings -n 8` 结果 |
| `.tmp/agy-mac.strings` | `Gemini.app/Contents/Helpers/agy` 的 strings |
| `.tmp/gemini-mac.strings` | `Gemini.app/Contents/MacOS/Gemini` 的 strings |
| `.tmp/oauth_probe.py` | 真实授权码换票探针（PKCE + DPoP + 回调） |
| `.tmp/fst.py` / `.tmp/fst2.py` / `.tmp/fst3.py` | `scopedCredentialExchange` 探针 |
| `.tmp/logsrv.py` | 早期 HostBridge 日志服务器（返回 JSON，用于确认 agy 会请求宿主） |

`current/` 与 `.tmp/` 均在 `.gitignore` 中。

---

## 三、HostBridge 协议（已完全掌握）

### 1. Proto

```protobuf
syntax = "proto3";
package exa.host_bridge_pb;
import "google/protobuf/timestamp.proto";

service HostBridgeService {
  rpc GetUpdateStatus(GetUpdateStatusRequest) returns (GetUpdateStatusResponse);
  rpc ApplyUpdate(ApplyUpdateRequest) returns (ApplyUpdateResponse);
  rpc GetOAuthToken(GetOAuthTokenRequest) returns (GetOAuthTokenResponse);
}
message GetUpdateStatusRequest {}
message GetUpdateStatusResponse { UpdateStatus status = 1; }
message UpdateStatus {
  string current_version = 1;
  string latest_version = 2;
  bool update_available = 3;
}
message ApplyUpdateRequest {}
message ApplyUpdateResponse { bool accepted = 1; }
message GetOAuthTokenRequest {}
message GetOAuthTokenResponse { OAuthTokenInfo token_info = 1; }
message OAuthTokenInfo {
  string access_token = 1;
  string token_type = 2;
  string refresh_token = 3;
  google.protobuf.Timestamp expiry = 4;
  bool is_gcp_tos = 6;
}
```

### 2. 传输

- ConnectRPC unary，路径 `/exa.host_bridge_pb.HostBridgeService/<Method>`，仅 POST。
- agy 实际请求头：

```
POST /exa.host_bridge_pb.HostBridgeService/GetOAuthToken HTTP/1.1
Authorization: Bearer <stdin 里读到的那一行>
Connect-Protocol-Version: 1
Connect-Timeout-Ms: 29999
Content-Type: application/proto
Content-Length: 0
User-Agent: connect-go/1.21.0 (go1.28-20261102-RC01 cl/1012564305 +298f53e483 X:fieldtrack,boringcrypto,nogolistexportnewformat)
```

- 响应必须 `Content-Type: application/proto`，否则 agy 报
  `host bridge error: failed to ask the host for its oauth token: internal: invalid content-type: "application/json"; expecting application/proto`。

### 3. 触发条件（逐项实测）

| 启动方式 | 是否 attach |
| :--- | :--- |
| `agy -p "hi"` + bridge 参数 | 否 |
| 交互 TUI + bridge 参数 | 否 |
| `--hub`，pty（`script`）提供 stdin | 否（token 被行规程回显，agy 读不到） |
| `--hub`，**管道** stdin | **是** |

关键复现：

```bash
printf 'hubtok\n' | AGY_ENABLE_HUB=1 agy --hub \
  --gemini_dir=/path/to/empty \
  --host_bridge_url=http://127.0.0.1:18766 \
  --read_host_bridge_token_from_stdin \
  --use_host_auth=true
```

成功时 agy 输出 `Antigravity server is running.` / `Server version: 2.35.1` / `CLI version: 1.5.17` / `http://localhost:4400/#t=<32hex>`，并立刻调用 `GetOAuthToken`。

### 4. 相关隐藏 flag

- `--host_bridge_url`：`Loopback base URL of a host that serves HostBridgeService. If unset, no host is asked about itself.`
- `--read_host_bridge_token_from_stdin`：`Read bearer token for the host bridge from stdin`
- `--use_host_auth`（bool）：HostAuthProvider 开关
- `--hub`：headless hub 服务器
- `--host_bridge_token`：1.5.17 **已不存在**（旧版审计报告里出现过）
- `agy acp` 不接受上述参数

---

## 四、桌面端启动 agy 的方式（Swift 侧还原）

在主程序偏移约 `225689184` 处找到完整宿主实现字符串（`JetskiServerManager.swift`、`HostServer.swift`）：

- 参数只有两个：`--host_bridge_url=http://127.0.0.1:<port>`、`--read_host_bridge_token_from_stdin`；
- 环境变量：`AGY_ENABLE_HUB=1`；
- 预置 `antigravity_state.pbtxt`（`agent_onboarding_completed: AGENT_ONBOARDING_STATE_COMPLETED`）；
- spawn 后把随机 token 写入 stdin，等待 `[JetskiServer] Server is READY at`；
- 失败日志：`[JetskiServer] Failed to write token to stdin:`、`Failed to pass auth token to Antigravity server:`；
- HostServer 只处理 `/exa.host_bridge_pb.HostBridgeService/<Method>`，`Content-Type: application/proto`，支持 keep-alive，状态码 200/400/401/403/404/405/413/500（说明有 bearer 校验）。

包装器的 `run` 与上述逐项一致。

---

## 五、OAuth 调查

### 1. 五个 client

| Client ID | secret 是否已知 | `auth/gemini` | `auth/aicode` | `auth/cloud-platform` |
| :--- | :--- | :--- | :--- | :--- |
| `839509190550-l232s7lupkp6f57818eshd7u4sl4920h`（Desktop 主登录） | **是（XOR 0x5a 静态还原）** | 允许 | 允许 | 允许 |
| `839509190550-2rlon2is770e9fuk252ven6rdneak3gm`（Desktop 绑定） | 否 | — | — | — |
| `1071006060591-tmhssin2h21lcre235vtolojh4g403ep` | 是 | `restricted_client` | 允许 | 允许 |
| `1098991175725-mdu1oe5cbbe1ckggsebobh94toiap657` | 是 | `invalid_scope`（同意阶段） | 允许 | 允许 |
| `884354919052-36trc1jjb3tguiac32ov6cod268c5blh` | 是 | `restricted_client` | `restricted_client` | 允许 |

（“允许”指授权页 302 进入 `accounts.google.com/v3/signin/identifier`；“拒绝”指 302 到 `signin/oauth/error?...restricted_client`。）

### 2. secret ↔ client 配对方法

用 token 端点做判定：secret 错 → `401 invalid_client`；secret 对 → 进入 code 校验 → `400 invalid_grant`（用 dummy code 即可）。得到：

| client | secret |
| :--- | :--- |
| `839509190550-l232s7l…` | `GOCSPX-cdeb0GCkT…` |
| `1071006060591-tmhssin…` | `GOCSPX-K58FWR486…` |
| `1098991175725-mdu1oe5…` | `GOCSPX-j7Rn4pvp…` |
| `884354919052-36trc1j…` | `GOCSPX-9YQWpF7R…` |

三个 Antigravity secret 见 `/usr/bin/agy` 字符串；Desktop secret 以 `XOR 0x5a` 混淆存放在 `Gemini` 主程序文件偏移 `0xf6424f8` 处（35 字节），并由 `agy-gemini/main.go` 解码内置。

### 3. 桌面 client 的 secret 墙与还原（实测）

- 真实授权码（用户浏览器完成登录，code 73 字符）换票：
  - 无 secret → `invalid_request: client_secret is missing.`
  - 无 secret + DPoP proof → 同上
  - 任意 secret → `invalid_client: The provided client secret is invalid.`
- `oauth2.googleapis.com/token` 与 `www.googleapis.com/oauth2/v4/token` 行为一致。
- 三个 Antigravity secret 与两个 Desktop client id 交叉测试：全部 `invalid_client`。
- 全包 grep 明文 `GOCSPX-` 仅命中 `Contents/Helpers/agy`、`GOCSPX` 的 base64 形式（`R09DU1BY`）无命中、主程序内无 PEM 私钥——**原因在于 Desktop secret 在主程序内做了单字节 `XOR 0x5a` 混淆**。

### 4. `JANOAuthConfigHelper` 反汇编还原（替代早期“无 secret”误判）

早期认为 Argo 配置构造函数（`0x100caafa8`）不含 secret，后从 ObjC 元数据定位 `+[JANOAuthConfigHelper createOAuthClientsAsDataAndReturnError:]`（IMP `0x100caac00`）完整反汇编确认：

1. `0x100caac00` 调用 `0x100caafa8` 构造 `argo.OAuthClients` protobuf：
   - `0x100cab048..0x100cab068`：设置 `credential_context = 2`、`enable_fst = true`（`+0x48`）、`enable_cookie_exchange = true`（`+0x49`），而 `enable_dpop_for_new_tokens`（`+0x4a`）保持未设置（`2`，即不强制 DPoP）。
   - `0x100cab06c..0x100cab084`：调用 `0x100cabc2c` 写入 `client_id`（`839509190550-l232s7lupkp6f57818eshd7u4sl4920h.apps.googleusercontent.com`）。
   - `0x100cab088..0x100cab090`：调用 `0x100caae54` 解码 secret，再调用 `0x100cabc60` 写入 `client_secret`（`+0x38`）。
   - `0x100cab0a4..0x100cab3b4`：填入 `openid` 及 17 个 scope（含 `auth/gemini`、`auth/aicode`、`auth/cloud-platform` 等）。
2. `0x100caae54` 从 VA `0x10f6424d8 + 0x20`（`0x10f6424f8`，文件偏移 `0xf6424f8`）读取 35（`0x23`）字节，逐字节与 `0x5a` 异或，还原出 `GOCSPX-cdeb0GCkT…`。
3. 线上验证：
   - Token 端点 oracle：向 `https://www.googleapis.com/oauth2/v4/token` 和 `https://oauth2.googleapis.com/token` 发送 dummy code + 还原出的 `client_secret`，均返回 **`400 invalid_grant`**（而非 `401 invalid_client`），确认 secret 有效。
   - 授权端点验证：使用 Desktop client + `http://127.0.0.1:<port>/callback`（以及 `/`）+ 目标 scope 组合请求 `/o/oauth2/auth`，均 `302` 进入 Google 登录页。

（早期排除记录：运行期配置服务、ThinMint LOAS2、原生代码读 Google cookie 均已排除。）

### 5. FST / cookie exchange 探针

`POST https://accounts.google.com/webcredential/scopedCredentialExchange`：

| 请求 | 响应 |
| :--- | :--- |
| 无 Cookie，`refresh_token=` | `400 No FST tokens provided.` |
| 带 Google 会话 Cookie，`refresh_token=` | `400 FST token is empty.` |
| `refresh_token=x` | `500 server_error` |
| `refresh_token=<SID/HSID/SSID/APISID/SAPISID/__Secure-1PSID/…>` | `500 server_error`（逐个试遍） |
| `fst_token=<…>` 等参数名 | `400 No FST tokens provided.` |

配套字段 `is_fst`、`signin_cookies_expiration_time_ms` 说明该接口换回的是“FST 凭据”。从反汇编看，请求体核心是 `refresh_token=<已有 refresh_token>`（函数 `0x109b3e36c`，URL 引用点 `0x109b3e5ac`），属于“已有凭据 + cookies 降域”，不能替代首次登录。

Chrome cookie 解密（用于探针）：`~/.config/google-chrome/Default/Cookies`，密钥取自 libsecret（`application=chrome` → `Chrome Safe Storage`），`PBKDF2-HMAC-SHA1(secret, "saltysalt", 1, 16)` + AES-128-CBC（IV 为 16 个空格），明文为 `32 字节前缀 + 值`，末尾可能附 `SHA256(host_key)`。

---

## 六、当前实现

```bash
cd agy-gemini && go build -o agy-gemini .

# 登录：与 Gemini Desktop 一致的完整 19-scope FST 登录（未指定 -a 时自动按 email 分目录保存并设为 active）
./agy-gemini login
./agy-gemini -a work login                   # 显式指定账号别名

# 多账号管理与并行使用
./agy-gemini accounts                        # 列出已保存账号（* 为当前默认激活）
./agy-gemini use <name>                      # 切换默认激活账号
./agy-gemini remove <name>                   # 删除指定账号及其隔离目录
./agy-gemini -a acc1 -p "hi"                 # 临时指定账号（可多个终端同时运行不同账号）
./agy-gemini -a acc2 hub --hub-port 4401     # 不同账号同时起多个独立 Hub 实例

# 单独刷新/查看登录 Cookie（脱敏摘要）
./agy-gemini cookies

# 如需手工切换回其他 client / scope，可通过命令行参数或环境变量覆盖
./agy-gemini login --client-id <id> --client-secret <secret> --redirect https://antigravity.google/oauth-callback

# 启动原生 agy CLI（TUI / -p / models，默认模式；未登录时自动触发浏览器登录）
./agy-gemini
./agy-gemini -p "hi"
./agy-gemini models

# 启动 agy --hub WebUI（HostBridge 宿主模式，预置内嵌 antigravity_state.pbtxt 与完整参数）
./agy-gemini hub --hub-port 4401
```

- 多账号存储与并发隔离（根目录 `~/.config/agy-gemini/`）：
  - `active`（0600）：记录当前默认激活账号名；
  - `accounts/<name>/config.json`（0600，原子写入）：各账号独立凭据，字段 `client_id`、`client_secret`、`refresh_token`、`access_token`、`expiry`、`scopes`、`email`、`gaia_id`、`hosted_domain`、`granted_scopes`、`is_fst`、`signin_cookies`、`signin_cookies_expiry`；
  - `accounts/<name>/gemini/`：各账号独立的 `--gemini_dir`（独立 `antigravity-oauth-token`、`antigravity_state.pbtxt`、对话库与缓存），支持多账号同时运行 CLI 或多个 Hub 实例互不干扰；
  - 向后兼容：若无 `active` 文件且存在旧版 `~/.config/agy-gemini/config.json`，自动以 `default` 识别并沿用旧路径与 `~/.config/agy-gemini/gemini`；支持 `-a <name>` / `--account <name>` / `AGY_GEMINI_ACCOUNT` 与 `--config <path>`（单文件模式）。
- 默认使用与 `Gemini.app` 完全一致的 Argo OAuth 配置：
  - `client_id`：`839509190550-l232s7lupkp6f57818eshd7u4sl4920h.apps.googleusercontent.com` + `XOR 0x5a` 解码的静态 `client_secret`；
  - 完整 19 个 scope（`JANOAuthConfigHelper` 原顺序 18 个 scope + `auth_code_provider_localhost.cc` 在 `enable_fst=true` 时追加的 `https://www.googleapis.com/auth/flexible-api`）；
  - 端点：`https://accounts.google.com/o/oauth2/auth`、`https://www.googleapis.com/oauth2/v4/token`、`https://accounts.google.com/webcredential/scopedCredentialExchange`；支持 `AGY_GEMINI_CLIENT_ID` / `AGY_GEMINI_CLIENT_SECRET` 环境变量覆盖。
- `//go:embed` 内嵌资源（[assets/](file:///home/xxnuo/projects/gemini-desktop-linux/agy-gemini/assets/)）：
  - `auth_completion.html`（2547 B）与 `sparkle.svg`（11775 B）：提取自 `Gemini` 主程序偏移 `0xd9f5e20` 与 `0xd9f6815`，用于 loopback 登录完成页渲染；
  - `antigravity_state.pbtxt`：`agent_onboarding_completed: AGENT_ONBOARDING_STATE_COMPLETED`，在目标状态文件不存在时自动预置。
- `login`：PKCE(S256)；默认 `--redirect http://127.0.0.1`（对齐 `oauth_http_server.cc` 根路径回调）并校验随机 `state`，支持 `--hl`、`--login-hint`、`--no-cookie-exchange`；换票后解码 `id_token` 并向 `scopedCredentialExchange` 交换登录 Cookie（去掉 `)]}'` 前缀后落盘），未指定 `-a`/`--config` 时自动取 `id_token` 的 `email` 作为账号名并设为 `active`。
- `accounts`（`account`/`ls`）、`use`（`switch`）、`remove`（`rm`/`logout`）：管理已登录账号列表、切换默认账号、删除账号并回退 `active`。
- `token`：打印当前账号 access token（必要时刷新）。
- `cookies`：调用 `scopedCredentialExchange` 刷新并打印当前账号脱敏摘要（`is_fst`、cookie 数量与域名、过期时间）。
- `cli`（默认，含 `run` 别名）：走原生 `cliFileTokenStorage` 文件凭据回退通道直接拉起交互 `agy` CLI（TUI / `-p` / 子命令）：
  - 未登录时自动先执行 `login`；
  - 若未显式传入 `--gemini_dir`，默认使用当前账号专属的 `accounts/<name>/gemini`（兼容旧版 `gemini`，完全隔离用户原有 `~/.gemini`）；
  - 预置 `<geminiDir>/antigravity-cli/antigravity_state.pbtxt`，创建/刷新 `<geminiDir>/antigravity-cli/cache/antigravity-keyring-unavailable`（mtime 1 小时内 `agy` 自动跳过系统 keyring），并原子写入 `<geminiDir>/antigravity-cli/antigravity-oauth-token`（`0600`，`{"token":{...},"auth_method":"consumer","id_token_email":...}`）；
  - 后台 goroutine 定时续刷新 token 与标记文件 mtime，透传标准输入输出并忽略父进程 `SIGINT`（避免误杀 `agy` TUI），设置 `Pdeathsig: syscall.SIGTERM`。
- `hub`：随机 bearer token，127.0.0.1 随机端口，按 ConnectRPC 返回 `application/proto`；对齐 `JetskiServerManager.swift`，启动前预置 `<geminiDir>/antigravity/antigravity_state.pbtxt`，并传入 `--hub --use_host_auth --host_bridge_url=http://127.0.0.1:<port> --read_host_bridge_token_from_stdin --app_data_dir=antigravity --gemini_dir=<dir>` + `AGY_ENABLE_HUB=1`，透传未知 CLI 参数（如 `--hub-port 4401`），设置 `Pdeathsig: syscall.SIGTERM`。

已验证：
- Desktop client 真实 loopback 登录、`tokeninfo` 获批 scope、`loadCodeAssist` 返回 `200`（`allowedTiers: standard-tier`）；19-scope 授权 URL 返回 `302` 进入 Google 登录页；未带 `flexible-api` 的旧 refresh token 调 `scopedCredentialExchange` 实测返回 `400 Token is not an FST`（确认需重新 `./agy-gemini login` 升级为 19-scope FST 凭据）。
- 原生 CLI 模式（`./agy-gemini --gemini_dir=... models` 列出 27 个模型且 exit 0，预置 `antigravity_state.pbtxt`；`./agy-gemini --gemini_dir=... --model gemini-3.8-flash-low -p "Reply with ONLY the word OK"` 输出 `OK` 且 exit 0）。
- Hub 模式（`./agy-gemini hub --hub-port 4401 --gemini_dir=...` 预置 `antigravity/antigravity_state.pbtxt`、接受 `GetOAuthToken` 并启动 `localhost:4401`，`SIGTERM` 退出后端口自动释放）。
- 多账号隔离与并发：兼容本机旧 `config.json`（`default`）；`accounts`/`use` 切换及 `-a acc1 models` 与 `-a acc2 models` 双进程并行运行均返回 27 个模型且 exit 0，各自生成独立 `accounts/<name>/gemini/antigravity-cli`。

---

## 七、验证结果：无 Mac 路径失败（2026-11-26）

### 1. 过程

用 `1098991175725-mdu1oe5…`（secret 已知）构造授权 URL，浏览器登录后依次得到：

| scope 组合 | 结果 |
| :--- | :--- |
| `email profile openid userinfo.* gemini cloud-platform aicode experimentsandconfigs` | `400 invalid_scope` |
| 仅去掉 `gemini`（其余不变） | `400 invalid_scope` |
| agy 原生登录集（`openid userinfo.* cloud-platform cclog experimentsandconfigs aicode`） | `400 invalid_scope` |
| `openid cloud-platform`（最小集） | **通过**：进入“应用未经验证”警告页，可继续授权并拿到 code |
| 最小集 + `gemini` | `400 invalid_scope`（判定性实验） |

### 2. 判读

- 预登录阶段的 302 只表示“client 存在、需要登录”，**不代表 scope 已注册**；真正的注册校验发生在同意阶段，错误为 `invalid_scope`（与 `restricted_client` 是两道不同检查）。
- 单变量判定：最小集 `openid cloud-platform` 能进入同意页，仅追加 `auth/gemini` 即 `invalid_scope` → **`gemini` 未注册在该 client 上**，这也是 8-scope 组合失败的原因（`email`/`profile` 亦未注册）。
- `1098991175725` 的授权页属于项目 `pay-wallet-dev-mcp-support@google.com`，为 Google 内部测试 client（提示“未经验证的应用”），只注册了 cloud-platform 等基础 scope。
- `1071006060591` 是 agy 原生登录 client，可正常登录，但对 `auth/gemini` 返回 `restricted_client`。
- 唯一注册 `auth/gemini` 的是 Desktop client `839509190550-l232…`；其换票强制 `client_secret`，而该 secret 无法从包内或 Linux 侧获得。

### 3. 结论

无 Mac 路径在当前证据下**不可行**。包装器保留双 profile：默认使用 `1071006060591`（可用的 Antigravity 渠道），`--scopes` / 配置可切回 Desktop client，待 secret 到手再验证 Gemini 渠道。

### 4. 若回到 Mac 路径，成本判定

- 若能在 Mac 上导出**静态 client_secret**（应用级，同一版本内所有用户共用）→ 只需一台 Mac 一次，其他用户全程无需 Mac，各自浏览器登录、本机保存 refresh token。
- 若只能导出 **refresh token**（账号级，绑定 client）→ 每个用户、每次失效都需回 Mac，不可分发给他人。
- 若 secret 由 DeviceCheck/代码签名动态派生 → 无法分发，该路径终止。

### 5. 突破记录：静态还原 Desktop `client_secret`（2026-11-26）

在无 Mac 替代路径（`1098991175725`）因同意阶段 `invalid_scope` 失败后，重新检查 `Gemini.app/Contents/MacOS/Gemini` 的 ObjC 元数据与 ARM64 反汇编：

- 从 `+[JANOAuthConfigHelper createOAuthClientsAsDataAndReturnError:]`（IMP `0x100caac00`）进入构造器 `0x100caafa8`，发现 `0x100cab088` 调用解码函数 `0x100caae54` 并经 `0x100cabc60` 写入 `OAuthClient.client_secret`（之前遗漏了该调用）。
- `0x100caae54` 从文件偏移 `0xf6424f8` 读取 35 字节与 `0x5a` 逐字节异或，直接得到静态应用级 secret（`GOCSPX-cdeb0GCkT…`），既不是运行期下发，也不绑定单台 Mac 设备。
- 用 token 端点 oracle 验证返回 `400 invalid_grant`（而非 `invalid_client`），并确认授权页接受 `http://127.0.0.1:<port>/callback`。
- 端到端实测（2026-11-26）：
  - `./agy-gemini login` 浏览器授权并自动 loopback 换票成功。
  - `tokeninfo` 确认 `azp`/`aud` 为 Desktop client，获批 scope 含 `gemini`、`aicode`、`cloud-platform`、`cclog`、`experimentsandconfigs`、`userinfo.email`、`userinfo.profile`、`openid`。
  - `POST https://cloudcode-pa.googleapis.com/v1internal:loadCodeAssist` 返回 `200`（`allowedTiers` 包含 `standard-tier`，`ineligibleTiers` 中 `free-tier` 提示 `UNSUPPORTED_CLIENT`）。
  - `./agy-gemini --hub-port 4401 --gemini_dir=.tmp/e2e_hub` 成功透传 `--hub-port 4401`，多次 `[bridge] GetOAuthToken -> 258 bytes token`，`agy` 正常启动（`Server version: 2.35.1 / CLI version: 1.5.17`，监听 `localhost:4401`）；`SIGTERM` 退出后 `4401` 端口与子进程全部清理。
  - 原生 CLI 模式（`cliFileTokenStorage` 通道）：验证 `<gemini_dir>/antigravity-cli/cache/antigravity-keyring-unavailable` + `<gemini_dir>/antigravity-cli/antigravity-oauth-token`（`{"token":{...},"auth_method":"consumer"}`）可直接在保留系统 DBus / `XDG_CONFIG_HOME` 下跳过原生登录门禁；`./agy-gemini --gemini_dir=... models` 列出 27 个模型、`./agy-gemini --gemini_dir=... --model gemini-3.8-flash-low -p "Reply with ONLY the word OK"` 返回 `OK`（均为 exit 0）。

## 八、失败路径与教训

| 失败 | 原因 | 教训 |
| :--- | :--- | :--- |
| print/TUI 模式始终不 attach bridge | 只有 `--hub` + 非 pty stdin 才 attach | 不要用 `-p` 验证桥接 |
| pty 传 token 无效 | 行规程回显，agy 读到的不是 token | 必须管道 |
| `--host_bridge_token` 参数报错 | 1.5.17 已移除 | 旧资料不可直接照搬 |
| 静态找 `startHostBridge` 调用点失败 | 已被内联或经函数值传递 | 动态验证优先 |
| ADRP 交叉引用 0 命中 | 掩码写成 `0x9F00001F`（把 Rd 纳入） | arm64 ADRP 掩码应为 `0x9F000000` |
| 混淆“secret 在别处”与“secret 不存在” | 未先做配对判定 | 用 token 端点 `invalid_client`/`invalid_grant` 做 oracle |
| 直接 `grep 'GOCSPX-'` 认为主程序无 secret | secret 以 `XOR 0x5a` 混淆存放在 `0xf6424f8` 并运行时解码 | 从 ObjC 入口 `+[JANOAuthConfigHelper createOAuthClientsAsDataAndReturnError:]` 顺藤摸瓜看完整反汇编 |

---

## 九、复现命令集

```bash
# 1) 确认 agy 版本与能力
agy --version
strings -n 8 /usr/bin/agy | grep -E 'host_bridge|use_host_auth' | head

# 2) 起一个日志型宿主（可选，观察请求头）
python3 .tmp/logsrv.py 18765

# 3) 触发 bridge（管道 stdin 是关键）
printf 'tok\n' | AGY_ENABLE_HUB=1 agy --hub --gemini_dir=/tmp/empty \
  --host_bridge_url=http://127.0.0.1:18765 --read_host_bridge_token_from_stdin --use_host_auth=true

# 4) 包装器
cd agy-gemini && go build -o agy-gemini .
./agy-gemini help
./agy-gemini login
./agy-gemini accounts
./agy-gemini
```

---

## 十、工作进展里程碑（2026-11-26）

1. **静态还原 Gemini Desktop `client_secret`（`05d6ef4`）**：从 `Gemini.app` 主程序 `+[JANOAuthConfigHelper createOAuthClientsAsDataAndReturnError:]`（`0x100caac00`）→ `0x100caafa8` → `0x100caae54` 发现 `0x10f6424f8` 处 35 字节 `XOR 0x5a` 混淆的静态 `client_secret`，经 token 端点 `400 invalid_grant` oracle 验证并切回 Desktop client + loopback 登录。
2. **参数透传与进程生命周期修复（`5d8fb40`）**：实现未知 CLI 参数透传（如 `--hub-port 4401`）和 `Pdeathsig: syscall.SIGTERM`，清理测试残留孤儿进程并完成 `tokeninfo`、`loadCodeAssist`（`200` / `standard-tier`）与 `--hub` 端到端实测。
3. **默认拉起原生 `agy` CLI（`32407ac`）**：验证并接入 `cliFileTokenStorage` 文件回退通道（`antigravity-keyring-unavailable` + `antigravity-oauth-token`），在不触碰 `~/.gemini` 与系统 keyring 的前提下默认直接拉起终端 `agy` TUI / `-p` / `models`。
4. **完整 19-scope FST 登录与内嵌资源（`ae1e48c`）**：补全 `flexible-api`（19 个 scope）、`http://127.0.0.1` 根路径回调、`scopedCredentialExchange`（`cookies` 子命令）、`id_token` 解析与 `//go:embed` 内嵌资源（`auth_completion.html`、`sparkle.svg`、`antigravity_state.pbtxt`），并完整对齐 `JetskiServerManager` 启动参数（`--use_host_auth`、`--app_data_dir=antigravity`）。
5. **多账号并发隔离与完整帮助文档（`c5caa35` 及本次提交）**：实现 `accounts/<name>/{config.json,gemini/}` 独立存储、按 `email` 自动分账号保存、`accounts`/`use`/`remove` 管理命令、旧版 `config.json` 兼容、双账号并发运行验证，以及完整的 `help` / `-h` / `--help` 内置说明。
