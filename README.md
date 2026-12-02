# Gemini Desktop for Linux

Google Gemini 桌面客户端（基于官方 Windows `1.24.6` teamfood，`pkgrel=3`）的 Arch Linux（`x86_64`）打包与原生适配项目。核心构建与集成代码位于 [`gemini-desktop-bin/`](gemini-desktop-bin/)。

本项目通过系统 `electron44` 运行时加载解包后的官方 `app.asar`，在构建阶段使用 `prepare.cjs` 与 `linux-patches.json`（57 条 `ast-grep` 规则）自动注入 Linux 集成模块 `linux.cjs`，并搭配 Rust N-API 原生扩展（`gemini_native.node`）与零第三方依赖的 Go 本地连接器（`gemini-connector`），在 Linux 桌面上提供完整的窗口交互与本地 Tasks 能力。

## 主要特性

- **系统桌面集成**：
  - 系统托盘支持：关闭窗口时隐藏到托盘，通过托盘菜单展示、隐藏、打开设置、切换账号或退出。
  - 全局快捷键：默认 `Alt+G` 显示/隐藏窗口，支持在设置页自定义快捷键以及全屏时自动抑制触发。
  - 开机自启与 Mini Chat：支持通过 XDG autostart 管理开机自启（`--hide` 静默启动到托盘）及 Mini Chat 悬浮窗。
  - 窗口布局修复：启用 Linux 原生窗口边框（`frame: true`）并隐藏菜单栏，移除 Windows 顶部控件预留空白，修复顶部栏与 `WebContentsView` 重叠问题。
- **本地任务与连接目录（Tasks & Connected Folders）**：
  - 内置 Go 编写的 [`gemini-connector`](gemini-desktop-bin/connector/) 守护进程，通过 Unix Domain Socket（`$XDG_RUNTIME_DIR/google-gemini-connector.sock`，带 `SO_PEERCRED` 同用户 UID 校验）与 Electron 主进程使用 NDJSON 通信，并自动随宿主退出。
  - 通过零依赖 HTTP/2 gRPC 客户端对接云端 `GeminiNotifyService`（`RegisterDevice` 与 `ExecuteRemoteTools`），完整支持 12 个本地工具：`ListDir`、`ViewFile`、`WriteToFile`、`ReplaceFileContent`、`MultiReplaceFileContent`、`FindByName`、`GrepSearch`、`RunCommand`、`CommandStatus`、`SendCommandInput`、`FindFolders`、`ConnectFolders`。
  - 支持多账号维度持久化连接目录与搜索开关，编辑文件前自动生成原始备份。
- **沙箱隔离**：
  - 本地命令执行优先调用 `bubblewrap`（`bwrap`）进行命名空间隔离（隔离 PID/IPC/UTS 与按需隔离网络，仅按授权读写挂载已连接目录）。
  - 在未安装或无法启用用户命名空间的环境中，自动降级为受控工作目录与精简环境变量隔离。
- **OAuth 授权与代理支持**：
  - 在 `Settings -> Tasks` 中提供 `Authorize Tasks` / `Sign out Tasks` 按钮，通过本地 Loopback PKCE OAuth 完成授权并持久化令牌，也支持 `GEMINI_ACCESS_TOKEN` 环境变量直接供票。
  - `gemini-connector` 的 HTTP/2 gRPC 传输支持标准代理环境变量（`HTTPS_PROXY`、`HTTP_PROXY`、`NO_PROXY`）。

## 环境依赖

依据 [`gemini-desktop-bin/PKGBUILD`](gemini-desktop-bin/PKGBUILD)：

- **运行依赖（`depends`）**：`electron44`、`at-spi2-core`、`glib2`、`glibc`、`libgcc`、`bash`、`xdg-utils`、`hicolor-icon-theme`
- **构建依赖（`makedepends`）**：`7zip`、`asar`、`ast-grep`、`cargo`、`go`（`connector/go.mod` 声明 `go 1.27`）、`nodejs`
- **可选依赖（`optdepends`）**：
  - `bubblewrap`：本地命令沙箱隔离（强烈建议安装）
  - `xdg-desktop-portal`：Wayland 全局快捷键与屏幕共享
  - `pipewire`：Wayland 屏幕共享
  - `libappindicator`：系统托盘图标支持

## 构建与安装

```bash
sudo pacman -S --needed bubblewrap
cd gemini-desktop-bin
makepkg -si
```

`makepkg` 会自动下载官方 `Gemini-1.24.6.crx3` 并校验 SHA-256，提取 `app.asar` 后应用 `linux-patches.json` 补丁、编译 Rust 原生模块与 Go 连接器、运行 `node --check` 与 `go test ./...` 检查，最终打包安装至 `/usr/lib/gemini-desktop` 与 `/usr/bin/gemini-desktop`。

## 使用说明

- **启动应用**：在终端运行 `gemini-desktop`（或 `gemini-desktop --open-settings` 直接进入设置），或从桌面应用菜单启动 **Gemini**。应用需要联网并登录 Google 账号。
- **窗口与托盘**：按 `Alt+G` 显示或隐藏主窗口；关闭窗口将最小化至系统托盘，彻底退出请使用托盘菜单的退出选项。可在设置页调整快捷键、Mini Chat 与开机自启。
- **授权本地任务**：进入 `Settings -> Tasks`，点击 `Authorize Tasks` 在浏览器中完成 Google OAuth 授权（或启动时传入 `GEMINI_ACCESS_TOKEN`），随后即可连接本地文件夹并在对话中使用本地工具与命令执行。
- **实验性 Speak to Window**：
  ```bash
  GEMINI_ENABLE_SPEAK_TO_WINDOW=true gemini-desktop
  ```
  默认快捷键为 `Alt+Shift+D`，同时设置 `GEMINI_ENABLE_STW_DESKTOP_CONTEXT=true` 可开启桌面上下文读取。

## 配置、环境变量与目录路径

### Electron 启动参数

可在 `${XDG_CONFIG_HOME:-~/.config}/gemini-desktop-flags.conf` 中添加额外的 Electron 参数（每行一个参数，以 `#` 开头的行视为注释）。

### 环境变量

| 变量名 | 说明 |
| :--- | :--- |
| `GEMINI_ELECTRON` | 覆盖 Electron 可执行文件路径（默认 `/usr/bin/electron44`） |
| `GEMINI_ACCESS_TOKEN` | 直接为本地连接器提供静态 OAuth2 访问令牌 |
| `GEMINI_OAUTH_CLIENT_ID` | 覆盖本地任务 OAuth 客户端 ID |
| `GEMINI_OAUTH_CLIENT_SECRET` | 覆盖本地任务 OAuth 客户端密钥 |
| `GEMINI_ENABLE_SPEAK_TO_WINDOW` | 设为 `true` 以启用实验性 Speak to Window 功能 |
| `GEMINI_ENABLE_STW_DESKTOP_CONTEXT` | 设为 `true` 以开启 Speak to Window 桌面上下文 |
| `HTTPS_PROXY` / `HTTP_PROXY` / `NO_PROXY` | 配置 `gemini-connector` gRPC 连接所使用的代理 |

### 数据与日志路径

- 应用配置：`${XDG_CONFIG_HOME:-~/.config}/Gemini/`
- 连接器 OAuth 凭证：`${XDG_CONFIG_HOME:-~/.config}/gemini-desktop/connector-auth.json`
- 开机自启配置：`${XDG_CONFIG_HOME:-~/.config}/autostart/com.google.Gemini.desktop`
- 连接目录与任务数据：`${XDG_DATA_HOME:-~/.local/share}/gemini-desktop/`（包含 `connected_folders.json` 与 `tasks/`）
- 应用与连接器日志：`${XDG_STATE_HOME:-~/.local/state}/gemini-desktop/`（包含 `logs/gemini.log`、`connector.log` 与 `Crashpad/`）
- 连接器 IPC Socket：`$XDG_RUNTIME_DIR/google-gemini-connector.sock`（若未设置 `XDG_RUNTIME_DIR`，回退到上述 state 目录）

## Wayland / X11 说明与注意事项

- **Wayland 全局快捷键**：已默认开启 `GlobalShortcutsPortal` 特性，需要桌面环境提供支持 `GlobalShortcuts` 接口的 `xdg-desktop-portal` 后端。
- **Wayland 窗口与文本输入**：前台窗口信息读取与文本注入依赖目标应用的 AT-SPI 支持；`paste_ctrl_v` 键盘注入仅支持 X11 会话。
- **X11 文本注入**：在 X11 下回退使用剪贴板 + XTEST 注入文本时会覆盖当前剪贴板内容。
- **应用更新**：上游内置自动更新已禁用，请通过系统包管理器或 AUR 助手更新软件包。

## 目录结构

```text
gemini-desktop-bin/
├── PKGBUILD / .SRCINFO          # Arch Linux 打包配置与元数据
├── prepare.cjs                  # 校验上游 main.js 哈希、执行 ast-grep 补丁与修补 package.json
├── linux-patches.json           # 针对上游 app.asar 的 57 条 ast-grep 语义补丁规则
├── linux.cjs                    # Electron 主进程 Linux 集成（托盘、快捷键、自启、布局、OAuth）
├── Cargo.toml / Cargo.lock      # Rust N-API 原生模块构建配置
├── build.rs / native*.rs        # Rust 原生模块源码（IPC Socket、X11、AT-SPI、日志轮转）
├── connector/                   # Go 本地连接器源码（IPC、gRPC 客户端、本地工具与 bwrap 沙箱）
├── connector--*                 # 供 makepkg 源数组引用的扁平化软链接
├── gemini-desktop               # 启动包装脚本（读取 gemini-desktop-flags.conf）
├── com.google.Gemini.desktop    # XDG 桌面入口文件
├── README.md                    # 包内英文简明说明
├── LICENSE                      # Linux 集成与连接器 MIT 许可证
└── UPSTREAM-NOTICE              # 上游专有软件声明
```

仓库根目录下的 [`docs/`](docs/) 包含前期多平台安装包调研与开发记录。

## 许可证与声明

- Google Gemini 桌面应用本体为 Google 专有软件（`LicenseRef-proprietary` / `UNLICENSED`），受 [Google 服务条款](https://policies.google.com/terms) 约束，详见 [`gemini-desktop-bin/UPSTREAM-NOTICE`](gemini-desktop-bin/UPSTREAM-NOTICE)。
- 本仓库中的 Linux 集成脚本、Rust N-API 原生模块与 Go 本地连接器代码均采用 MIT 许可证，详见 [`gemini-desktop-bin/LICENSE`](gemini-desktop-bin/LICENSE)。
