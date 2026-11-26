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
| 桌面 client（`839509190550-l232...`）能否直接登录 | **不能**。换票强制 `client_secret`，包内无明文、无运行期拉取通道 | 已实测（真实授权码） |
| 是否有替代 client 可拿 `auth/gemini` | **没有**。`1098991175725` 预登录 302 只是“需要登录”，同意阶段对任何 scope 组合都报 `invalid_scope` | 已实测（2026-11-26，见第七节） |
| 无 Mac 路径是否走得通 | **走不通**。唯一注册 `auth/gemini` 的仍是 Desktop client，其 secret 无法获得 | 已验证（见第七节） |

---

## 二、文件与产物清单

| 路径 | 说明 |
| :--- | :--- |
| `agy-gemini/main.go` | 包装器实现（`login` / `token` / `run`） |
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
| `839509190550-l232s7lupkp6f57818eshd7u4sl4920h`（Desktop 主登录） | 否 | 允许 | 允许 | 允许 |
| `839509190550-2rlon2is770e9fuk252ven6rdneak3gm`（Desktop 绑定） | 否 | — | — | — |
| `1071006060591-tmhssin2h21lcre235vtolojh4g403ep` | 是 | `restricted_client` | 允许 | 允许 |
| `1098991175725-mdu1oe5cbbe1ckggsebobh94toiap657` | 是 | **允许** | 允许 | 允许 |
| `884354919052-36trc1jjb3tguiac32ov6cod268c5blh` | 是 | `restricted_client` | `restricted_client` | 允许 |

（“允许”指授权页 302 进入 `accounts.google.com/v3/signin/identifier`；“拒绝”指 302 到 `signin/oauth/error?...restricted_client`。）

### 2. secret ↔ client 配对方法

用 token 端点做判定：secret 错 → `401 invalid_client`；secret 对 → 进入 code 校验 → `400 invalid_grant`（用 dummy code 即可）。得到：

| client | secret |
| :--- | :--- |
| `1071006060591-tmhssin…` | `GOCSPX-K58FWR486…` |
| `1098991175725-mdu1oe5…` | `GOCSPX-j7Rn4pvp…` |
| `884354919052-36trc1j…` | `GOCSPX-9YQWpF7R…` |

完整 secret 见 `/usr/bin/agy` 字符串与 `agy-gemini/main.go` 默认值。

### 3. 桌面 client 的 secret 墙（实测）

- 真实授权码（用户浏览器完成登录，code 73 字符）换票：
  - 无 secret → `invalid_request: client_secret is missing.`
  - 无 secret + DPoP proof → 同上
  - 任意 secret → `invalid_client: The provided client secret is invalid.`
- `oauth2.googleapis.com/token` 与 `www.googleapis.com/oauth2/v4/token` 行为一致。
- 三个 Antigravity secret 与两个 Desktop client id 交叉测试：全部 `invalid_client`。
- 全包 grep `GOCSPX-` 仅命中 `Contents/Helpers/agy`；`GOCSPX` 的 base64 形式（`R09DU1BY`）无命中；主程序内无 PEM 私钥。

### 4. 排除“运行期拉取”

| 假设 | 排查 | 结论 |
| :--- | :--- | :--- |
| 从配置服务拉 OAuth 配置 | 提取主程序全部含 oauth/client/config/auth 的 URL，无任何配置服务端点；`API_OAUTH_CONFIG_*` 只是 scope 名 | 排除 |
| ThinMint 秘钥托管 | 330 条 thinmint 字符串全为 LOAS2 证书/身份校验（`thinmint::Verifier`、`THINMINT_CERTIFICATE`、keyset），`http://go/thinmint-missing-key` 为 LOAS2 错误页 | 排除 |
| 原生代码读 Google cookie | `SAPISID`/`HSID`/`APISID`/`1PSID`/`SIDTS`/`SIDCC` 出现 0 次 | 排除 |
| 加密容器内嵌 | `argo/crypt` 仅见 keystore 校验字符串，未找到可解容器 | 未证实 |

Argo 配置构造函数（`0x100caafa8`）只写入 `client_id`、17 个 scope、三个开关（`enable_fst`、`enable_cookie_exchange`、`enable_dpop_for_new_tokens`），**无 secret 字段**。据此判断：桌面 client 的 secret 要么以混淆形式藏在包内，要么官方首次登录实际走 cookie/FST 路径而不使用它。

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

# 登录：该 client 不允许 loopback，走“打印 URL + 粘贴回调”
./agy-gemini login --no-open
./agy-gemini login --code 'https://antigravity.google/oauth-callback?code=...'

# 启动 agy（HostBridge 宿主）
./agy-gemini                 # 等价于 ./agy-gemini run
./agy-gemini run -- --gemini_dir=~/.gemini/antigravity-cli
```

- 配置：`~/.config/agy-gemini/config.json`（0600），字段 `client_id`、`client_secret`、`refresh_token`、`access_token`、`expiry`、`scopes`。
- 未提供配置时使用内置默认：`1098991175725-mdu1oe5...` + 对应 secret + scope
  `email profile openid userinfo.email userinfo.profile gemini cloud-platform aicode experimentsandconfigs`。
- `login`：PKCE(S256)；`--redirect` 为 loopback 时起本地 HTTP 服务器收 code，否则打印 URL 并把 verifier 存到 `config.json.pending`，随后用 `--code` 完成换票。
- `token`：打印当前 access token（必要时刷新）。
- `run`：随机 bearer token，127.0.0.1 随机端口，按 ConnectRPC 返回 `application/proto`；启动 agy 并写 stdin。

已验证：agy 启动即两次 `GetOAuthToken`，接受响应，进入 hub 模式。
未验证：真实登录后的端到端可用性（见下）。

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

## 八、失败路径与教训

| 失败 | 原因 | 教训 |
| :--- | :--- | :--- |
| print/TUI 模式始终不 attach bridge | 只有 `--hub` + 非 pty stdin 才 attach | 不要用 `-p` 验证桥接 |
| pty 传 token 无效 | 行规程回显，agy 读到的不是 token | 必须管道 |
| `--host_bridge_token` 参数报错 | 1.5.17 已移除 | 旧资料不可直接照搬 |
| 静态找 `startHostBridge` 调用点失败 | 已被内联或经函数值传递 | 动态验证优先 |
| ADRP 交叉引用 0 命中 | 掩码写成 `0x9F00001F`（把 Rd 纳入） | arm64 ADRP 掩码应为 `0x9F000000` |
| 混淆“secret 在别处”与“secret 不存在” | 未先做配对判定 | 用 token 端点 `invalid_client`/`invalid_grant` 做 oracle |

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
./agy-gemini login --no-open
./agy-gemini login --code '<回调 URL>'
./agy-gemini
```
