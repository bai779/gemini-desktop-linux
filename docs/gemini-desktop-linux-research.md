# Gemini Desktop Linux 适配调研总结

本文档汇总对官方 Gemini Desktop（macOS 与 Windows 安装包）的实测拆解结果、Linux 适配路线评估、Windows 端 Antigravity 能力核查、macOS 移植可行性分析，以及内置 `agy` 与 CLI `agy` 登录通道差异的调查记录。

测试环境：`Linux 7.3.5-arch1-1 x86_64`，本机已安装原生 `agy` v1.5.17（`/usr/bin/agy`）。

---

## 一、核心结论总览

| 评估维度 | 实测结论 |
| :--- | :--- |
| **macOS 版（`Gemini.dmg` v1.150.3.1601）** | 纯原生 **Swift / AppKit / Metal** 应用，**ARM64 单架构**（无 x86_64 切片），硬链接 107 个苹果闭源框架。在 x86_64 Linux 上无论通过兼容层（Darling）还是 KVM 虚拟机均**无法运行**。 |
| **Windows 版（`GeminiSetup.exe` -> v1.21.1）** | 标准 **Electron 45.3.3** 应用。`app.asar` 仅 473 KB、无加密、无额外 `node_modules`；两个 Win32 原生组件中的 `gemini_native.node` 已在主进程内置降级逻辑。**高度适合通过“解包 `app.asar` + Linux 原生 Electron 45”移植到 Linux**。 |
| **Windows 版是否具备 Antigravity 模式** | **不具备**。当前 Windows `1.21.1` 正式版完全不包含 Antigravity、Cowork、MCP、AgentBrowser 或 CUA 实现，仅预留了未激活的 Tasks / Connected Folders 设置页壳子与空 stub。 |
| **`Gemini.app` 内置 `agy` 与独立 CLI `agy` 差异** | 两者内核同源（Go 编译），但**登录渠道不同**：`Gemini.app` 走自身 Argo OAuth 申请含 `auth/aicode` 的全套 Scope，再通过本地 `HostBridgeService/GetOAuthToken` 给 `Helpers/agy` 供票；独立 CLI `agy` 走 Antigravity CLI 专属 OAuth 通道。Linux 上应使用官方原生 `agy` 自身登录渠道。 |

---

## 二、双平台官方安装包实测拆解

### 1. macOS 安装包：`current/Gemini.dmg`（v1.150.3.1601）

- **镜像格式**：UDIF XZ 压缩 DMG（171 MiB），内含 HFS+ 分区 `Gemini 1.150.3.1601/Gemini.app`。
- **平台限制**：`Info.plist` 声明 `CFBundleIdentifier=com.google.GeminiMacOS`、`KSChannelID=m1-prod`、`LSMinimumSystemVersion=15.0`（SDK `macosx27.0`）。
- **主程序二进制**：`Contents/MacOS/Gemini`（302,509,184 B），`Mach-O 64-bit` ARM64 单架构（`magic=0xfeedfacf`、`cputype=0x100000c`、`LC_BUILD_VERSION` 最低 15.0.0），硬链接 **107 个**苹果系统动态库/框架，包含：
  - UI 与图形：`SwiftUI`、`AppKit`、`Cocoa`、`QuartzCore`、`CoreGraphics`、`CoreText`、`Metal`、`MetalKit`、`CoreImage`、`IOSurface`、`WebKit`、`_AVKit_SwiftUI`，以及 9 个预编译 `.metallib` GPU 着色器。
  - 采集与自动化：`ScreenCaptureKit`、`Accessibility`、`Carbon`、`AVFoundation`、`CoreAudio`、`IOKit`、`FinderSync`、`EventKit`。
  - 安全与系统服务：`DeviceCheck`、`Security`、`AuthenticationServices`、`SwiftData`、`AppIntents`、`WidgetKit`、`UserNotifications`、`XPC`。
- **内置 Agent 与本地工具组件**：
  - `Contents/Helpers/agy`（211,051,120 B，Go 编译，ARM64 Mach-O）。
  - 5 个 MCP Server：`apple_apps_mcp_server`、`git_mcp_server`（Go）、`obsidian_mcp_server`、`blender_mcp_server`、`autodesk_mcp_server`，以及 `Resources/janus_blender_bridge.py`（26,367 B）。
  - `Contents/Resources/FirstPartyToolSchemas.bundle/`：4 个工具定义 JSON（`client_workspace_agent.json`、`desktop_browser_tools_agent.json`、`desktop_computer_use_agent.json`、`device_tools_agent.json`）。
  - `Contents/Resources/AntigravityLogo.bundle`、`Contents/XPCServices/backup_manager.xpc`、`Contents/PlugIns/{FinderSyncExtension,GeminiWidgetExtension}.appex`。

### 2. Windows 安装包：`current/GeminiSetup.exe` -> v1.21.1

- **外层引导器**：`current/GeminiSetup.exe`（12.4 MiB，PE32 x86）是 Google Updater（Omaha4 `159.0.8140.0`）在线安装引导器，内置 Omaha 标签：
  - `appguid={533DD80C-942A-4464-B6A9-2E59428D784E}&appname=Gemini&needsadmin=false&ap=prod`
- **实际下载载荷**：向 `https://update.googleapis.com/service/update2/json` 查询返回的官方载荷信息：
  - 版本：`1.21.1`
  - CRX3 地址：`https://dl.google.com/release2/Google%20DeepMind/fhheknqyrtgwd75yu4em6epbjy_1.21.1/-533dd80c-942a-4464-b6a9-2e59428d784e-_1.21.1_all_adaidkzg6wzsq25boxsr4erc3o4q.crx3`
  - 大小与校验：`390713670` 字节，SHA-256 `5899dd919b920d210d9f00234a28cd2fc949208d8f4baa56f81f361bdfac9edf`
  - 内部为 NSIS-3 Unicode 未压缩安装包 `GeminiSetup-1.21.1_uncompressed.exe`（390,710,296 B），将文件解包到 `app-1.21.1/`。
- **核心架构**：
  - Electron 版本：`45.3.3`（`app-1.21.1/version`）。
  - `resources/app.asar` 仅 **473,088 B**（473 KB），无加密、无第三方 `node_modules`；`package.json` 入口为 `src/main.js`（225,319 B）。
  - 本质是 `https://gemini.google.com/app` 的增强桌面壳：在 `src/preload.js` 注入 `window.geminiNative` API，将 `app.userAgentFallback` 改写为 `GeminiWindowsApp/<version> (prod)`，提供 MiniChat 悬浮窗、Settings 设置页、Top Bar / Back Bar / Find Bar、STC 语音输入浮层、窗口截屏以及 Crashpad/Streamz 上报。
- **Win32 专属依赖（共 2 处）**：
  1. `resources/app.asar.unpacked/src/gemini_native.node`（7,282,176 B，N-API 原生模块）：提供 `argoLib` 原生 OAuth 凭据管理、窗口 PNG 截图、前台窗口信息、UI Automation 树/选区读取、光标定位与 Unicode 文本注入。`src/main.js` 的 `ee()` 加载函数明确内置了降级逻辑（`gemini_native addon unavailable; Will use fallbacks`）：缺失时窗口截图回退到 Electron `desktopCapturer`，设备 ID 回退到随机 UUID，跳过原生 `argoLib` 认证。
  2. `GeminiAppLauncher.exe`（`app-1.21.1/` 内为 1,400,472 B 后台守护进程，外层引导存根 419,056 B）：通过 Win32 Named Pipe 与 Electron 主进程通信，负责系统托盘、全局快捷键与开机自启注册表管理。

---

## 三、Linux 适配方案对比与推荐路线

| 方案 | 可行性 | 维护成本 | 能力覆盖与说明 |
| :--- | :--- | :--- | :--- |
| **方案 1（推荐）：解包 Windows `app.asar` + Linux 原生 Electron 45** | **高** | 低 | 1. 基于 `app.asar` 解包源码与 `app.asar.unpacked` 资源（字体、图标、多语言）在 Linux 原生 Electron 45 上直接启动。<br>2. 将 `GeminiAppLauncher.exe` 的 Named Pipe 逻辑替换为 Electron 原生 `Tray` + `globalShortcut`（以及 `.desktop` 自启）。<br>3. 按需补齐 `gemini_native` 的 Linux JS/CLI polyfill（如 X11/Wayland 窗口捕获回退、选区读取/文本注入）。 |
| **方案 2：Chromium / Chrome PWA** | **高** | 零 | 将 `https://gemini.google.com/app` 安装为 PWA 或用 `--app=` 启动。无 `window.geminiNative`、MiniChat、窗口截屏与本地连接目录能力。 |
| **方案 3（不推荐）：Wine / Proton 或 Windows VM** | **低** | 高 | Wine 跑 Electron 45 需关闭沙箱与硬件加速且系统托盘、全局热键、DPAPI 易异常；KVM 虚拟机占用资源高且无法直接捕获 Linux 宿主机窗口。 |

**推荐组合路线**：日常 Gemini 桌面端采用 **方案 1**；本地 Agent / 编码 / MCP 能力直接使用官方原生支持 Linux 的 **`agy`（Antigravity CLI）**，后续也可在方案 1 的 Electron 壳内通过标准本地 HTTP/ACP 桥接方式整合 `agy`。

---

## 四、Windows 版是否具备 Antigravity 模式核查

经完整扫描 Windows `1.21.1` 的 `app.asar`、`en/messages.json`、`zh_CN/messages.json`、`gemini_native.node` 与 `GeminiAppLauncher.exe`，结论为 **不具备**：

1. **零 Antigravity / Cowork / MCP / CUA 代码与资源**：整个安装包内不存在 `Antigravity`、`agy`、`Cowork`、`AgentBrowser`、`MCP` 或 `Computer Use` 相关代码、二进制或文案。
2. **Tasks / Connected Folders 仅为未启用的空壳**：
   - `en/messages.json` 中存在 `settings_tab_tasks`、`settings_tasks_sandbox_warning`（提示需要 Windows 11 24H2+ 才支持本地目录与端侧任务沙箱）等文案，且 `zh_CN/messages.json` 中这些键值仍为未翻译的英文。
   - NSIS 脚本虽在升级/卸载时有 `taskkill /F /IM "connector_win.exe" /T`，但安装包本身**并未打包** `connector_win.exe`。
   - `src/main.js` 中对应的连接器函数 `ho`、`ia`、`$c`、`jc`、`Wp`、`Up` 全部被编译为返回空数组或 `FAILED_UNKNOWN` 的空 stub。
3. **OAuth Scope 不包含 `aicode`**：扫描 `gemini_native.node` 中的 Google OAuth Scope，仅包含 `assistant`、`cclog`、`experimentsandconfigs`、`flexible-api`、`supportcontent`、`userinfo.email`、`userinfo.profile`，不含 `auth/aicode` 与 `auth/gemini`。

---

## 五、macOS 版移植可行性深度分析

虽然 macOS 与 Linux 同属类 Unix / POSIX 系统，但 `Gemini.app` 的阻塞点在 POSIX 之上的系统栈，而非系统调用层：

1. **指令集与虚拟化双重阻断**：`Contents/MacOS/Gemini` 为 ARM64-only Mach-O；在 x86_64 Linux 宿主机上，不仅不能直接运行，连 QEMU/KVM 跑 Intel macOS 虚拟机也无法运行该程序（x86_64 模拟 ARM64 macOS 15+ 在工程上不可用）。
2. **闭源且深度绑定 107 个 Apple 框架**：`SwiftUI`、`AppKit`、`Metal`（9 个 `.metallib`）、`ScreenCaptureKit`、`Accessibility`、`DeviceCheck`、`AuthenticationServices`、`XPC` 等在 Linux 上均无对应 ABI 或兼容层（Darling 目前远无法支撑 ARM64 + macOS 15 SwiftUI/Metal 应用）。
3. **前后端分离的可借鉴部分**：真正承担 Antigravity 能力的 `Contents/Helpers/agy` 是 Go 编写的跨平台引擎（内部自带 `XDG_RUNTIME_DIR`、`WSL_DISTRO_NAME` 等跨平台适配），且 Google 已直接提供 Linux 原生 `/usr/bin/agy`；`FirstPartyToolSchemas.bundle` 和 `janus_blender_bridge.py` 也是跨平台可读资产。因此正确路径是复用跨平台协议与原生 Linux `agy`，而不是移植 `Gemini.app` 二进制。

---

## 六、`Gemini.app` 内置 `agy` 与独立 CLI `agy` 的登录渠道差异

实测比对 `Gemini.app/Contents/Helpers/agy` 与本机 Linux `/usr/bin/agy` 的字符串、环境变量、OAuth Client ID 与 Protobuf 定义后，确认两者**引擎同源，但供票通道不同**：

1. **二进制同源性**：两个 `agy` 二进制中均内置完全相同的 3 个 Antigravity OAuth Client ID：
   - `1071006060591-tmhssin2h21lcre235vtolojh4g403ep.apps.googleusercontent.com`
   - `1098991175725-mdu1oe5cbbe1ckggsebobh94toiap657.apps.googleusercontent.com`
   - `884354919052-36trc1jjb3tguiac32ov6cod268c5blh.apps.googleusercontent.com`
2. **`Gemini.app` 的 HostBridge 供票链路**：
   - `Contents/MacOS/Gemini` 使用 **Gemini Desktop 专属 OAuth Client ID**（`839509190550-2rlon2is770e9fuk252ven6rdneak3gm.apps.googleusercontent.com`、`839509190550-l232s7lupkp6f57818eshd7u4sl4920h.apps.googleusercontent.com`），通过内置 Argo OAuth 一次性申请包括 `auth/gemini`、`auth/aicode`、`auth/cloud-platform`、`auth/drive`、`auth/calendar` 等在内的全套 Scope。
   - 主程序在本地回环启动 ConnectRPC 服务 `/exa.host_bridge_pb.HostBridgeService/`（提供 `GetOAuthToken` 接口），拉起 `Contents/Helpers/agy` 时传入：
     - `--host_bridge_url=http://127.0.0.1:<port>`
     - `--read_host_bridge_token_from_stdin`
   - 于是 `Helpers/agy` 跳过 CLI 自身的 OAuth 登录，直接通过 `HostBridgeService/GetOAuthToken` 从宿主获取 `access_token` 去调用 `aicode.googleapis.com` / `cloudcode-pa.googleapis.com`。
3. **对 Linux 适配的约束**：本机 `/usr/bin/agy` 同样内置了 `HostBridgeService/GetOAuthToken` 客户端代码。但 `Gemini.app` 自身使用的 OAuth Client 与 `DeviceCheck` 等设备校验绑定在官方客户端内，Linux 侧无法也不应冒用该客户端凭据，应继续通过 Linux 原生 `agy` 的官方登录通道获取授权。

---

## 七、`current/` 归档清单

`current/` 目录已在 `.gitignore` 中忽略（不提交大二进制到 Git 历史），本地保留以下文件与解包产物供后续开发与对照：

- `current/Gemini.dmg`（171 MiB）：macOS `1.150.3.1601` 原始安装包。
- `current/mac-1.150.3.1601/Gemini.app/`（完整解包，659 MiB，含 3546 个文件）：
  - `Contents/MacOS/Gemini`（302,509,184 B，Swift 主程序二进制）
  - `Contents/Helpers/agy`（211,051,120 B，Go Antigravity 引擎）、5 个 `*_mcp_server`、`crashpad_handler` 与 `GeminiAppLauncher.app`
  - `Contents/Frameworks/libswiftCompatibilitySpan.dylib`
  - `Contents/XPCServices/backup_manager.xpc` 与 `Contents/PlugIns/{FinderSyncExtension,GeminiWidgetExtension}.appex`
  - `Contents/Info.plist`、`Contents/Resources/Gemini-expanded.entitlements`、`Contents/Resources/FirstPartyToolSchemas.bundle/*.json` 与 `Contents/Resources/janus_blender_bridge.py`
- `current/GeminiSetup.exe`（13 MiB）：Windows Omaha4 在线引导器。
- `current/win-1.21.1/`：通过 Omaha API 拉取校验后的 Windows `1.21.1` 完整包与核心解包内容：
  - `GeminiSetup-1.21.1_uncompressed.exe`（390,710,296 B，完整 NSIS 安装包）
  - `manifest.json`
  - `extracted/version`（`45.3.3`）
  - `extracted/GEMINI_BUILD_INFO.txt`
  - `extracted/GeminiAppLauncher.exe`（后台托盘/热键守护进程，1,400,472 B）与 `extracted/launcher_stub/GeminiAppLauncher.exe`（419,056 B）
  - `extracted/resources/app.asar` 及 `extracted/resources/app.asar.unpacked/`（含 `src/gemini_native.node`、字体、图标与 `_locales`）
  - `extracted/app_src/`（已通过 `asar extract` 解包，含 `package.json`、`src/main.js`、`src/preload.js` 及各子窗口源码）
