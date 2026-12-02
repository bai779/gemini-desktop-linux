# Gemini Desktop for Linux

Google Gemini 桌面客户端的非官方 Linux 移植，面向 `x86_64`。项目以 Windows Teamfood `1.24.6` 为上游，通过 Electron 运行官方应用资源，并用 Rust 原生模块和 Go 连接器实现 Linux 桌面集成与本地 Tasks。

## 安装

Arch Linux 用户可以通过 AUR 安装 [`gemini-desktop-linux`](https://aur.archlinux.org/packages/gemini-desktop-linux)：

```bash
yay -S gemini-desktop-linux
```

也可从 [GitHub Releases](https://github.com/xxnuo/gemini-desktop-linux/releases) 选择对应发行版的构建产物。Arch 包使用系统 `electron44`，其余格式自带 Electron。

| 平台 | 包格式 | 安装或运行 |
| --- | --- | --- |
| Arch Linux | `.pkg.tar.zst` | `sudo pacman -U ./gemini-desktop-linux-*.pkg.tar.zst` |
| Debian / Ubuntu | `.deb` | `sudo apt install ./gemini-desktop-linux_*.deb` |
| Fedora | `.rpm` | `sudo dnf install ./gemini-desktop-linux-*.rpm` |
| 支持 AppImage 的发行版 | `.AppImage` | `chmod +x ./Gemini-Desktop-*.AppImage` 后直接运行 |

安装后从应用菜单打开 **Gemini**，或运行 `gemini-desktop`。上游内置更新已关闭，请通过原安装渠道更新。

## 桌面功能

- 托盘菜单支持显示和隐藏窗口、打开设置、切换账号和退出。默认按 `Alt+G` 显示或隐藏窗口，快捷键可在设置里修改。
- 支持 Mini Chat、开机自启和 `--hide` 静默启动。可用 `gemini-desktop --open-settings` 直接打开设置。
- Wayland 全局快捷键依赖桌面环境的 `xdg-desktop-portal` 后端提供 `GlobalShortcuts`。窗口上下文和文本输入依赖目标应用的 AT-SPI 支持。X11 可回退到剪贴板和 XTEST，回退输入会覆盖当前剪贴板内容。
- 实验性 **Speak to Window** 可用 `GEMINI_ENABLE_SPEAK_TO_WINDOW=true gemini-desktop` 启用，默认快捷键为 `Alt+Shift+D`。

## 本地 Tasks

登录 Google 账号后，进入 **设置 → Tasks → 授权 Tasks**，在浏览器里完成 OAuth 授权，再连接要交给任务访问的文件夹。连接器可自动刷新授权令牌，连接目录和搜索设置按账号保存。

- **文件与命令**支持目录浏览、查找、读写、内容替换、运行命令及查看命令状态。受支持的文件编辑会在写入前备份原文件。设置中可分别控制命令沙箱和文件访问范围，默认限制文件工具访问已连接目录。
- **Python** 使用 PATH 中的 `python3` 执行 `run_python`，沿用本地命令的沙箱设置。
- **本地 MCP** 通过 stdio 或 Streamable HTTP 启动或连接已配置的服务，并在 Tasks 中发现和调用它们的工具。在 `${XDG_CONFIG_HOME:-~/.config}/gemini-desktop/mcp_config.json` 中配置 `mcpServers`（也可在 **设置 → Tasks** 中开启接入 Antigravity `~/.gemini/config/mcp_config.json`）。每个服务填写 `command`（或远程 `url`/`serverUrl`），可选填写 `args`、`env`、`cwd`、`headers` 等。
- **浏览器工具**默认关闭。在 **设置 → Tasks** 中打开 **内置浏览器工具（CDP）** 后，Tasks 可通过本机 Chrome 或 Cromite 操作标签页、导航、点击、输入、获取页面快照和截图。脚本执行需另行打开 **允许 Gemini 在页面上运行脚本**。连接器会探测本机 `9222` 和 `9223` 端口，也可通过 `GEMINI_BROWSER_CDP_URL` 或 `browser.json` 中的 `cdpUrl` 指定端点。仅对可信的浏览器会话开放本机 CDP。

命令隔离使用 `bubblewrap`，建议安装并确保系统支持所需的命名空间。`bubblewrap` 不可用时，连接器会回退到受控工作目录和精简环境变量，此时缺少命名空间隔离。

## 配置与日志

| 位置或变量 | 用途 |
| --- | --- |
| `${XDG_CONFIG_HOME:-~/.config}/gemini-desktop/` | Tasks 授权、沙箱、MCP 和浏览器配置，以及 `electron/` 下的应用设置与会话数据 |
| `${XDG_DATA_HOME:-~/.local/share}/gemini-desktop/` | 已连接目录和任务数据 |
| `${XDG_STATE_HOME:-~/.local/state}/gemini-desktop/` | 应用日志 `logs/gemini.log` 和连接器日志 `connector.log` |
| `${XDG_CACHE_HOME:-~/.cache}/gemini-desktop/` | 云端技能缓存 |
| `${XDG_CONFIG_HOME:-~/.config}/gemini-desktop-flags.conf` | 额外 Electron 参数，每行一个，`#` 开头为注释 |
| `GEMINI_ACCESS_TOKEN` | 为本地连接器提供静态 OAuth 访问令牌 |
| `HTTPS_PROXY` / `HTTP_PROXY` / `NO_PROXY` | 配置连接器的 gRPC 代理 |

## 开发与打包

```bash
make help
make dev DEV_ISOLATED=1
make test
```

`make dev` 准备开发构建并启动 Electron，默认使用 CDP 端口 `9224`。`DEV_ISOLATED=1` 将开发配置、数据和日志放在 `.tmp/dev/home/`。`make test` 检查 JavaScript 语法、运行 Go 测试并执行 `cargo check`。

- `make build-arch`、`make build-deb`、`make build-rpm`、`make build-appimage` 分别构建对应格式，`make build` 构建全部格式，产物位于 `dist/`。
- 打包从 Google 的 Windows CRX3 分发包中提取 `app.asar`，校验下载并应用 Linux 补丁，再编译 Rust 原生模块和 Go 连接器。Arch 的构建依赖见 [`PKGBUILD`](gemini-desktop-bin/PKGBUILD)，其他格式的 CI 构建环境见 [发布工作流](.github/workflows/release.yml)。
- 主要实现位于 [`gemini-desktop-bin/`](gemini-desktop-bin/)。`prepare.cjs` 和 `linux-patches.json` 负责构建时补丁，`linux.cjs` 负责 Electron 主进程集成，`native*.rs` 负责原生桌面接口，`connector/` 负责本地任务。

## 许可证

本项目的 Linux 集成代码采用 [MIT 许可证](gemini-desktop-bin/LICENSE)。Google Gemini 桌面应用及其资源由 Google 提供，详见[上游软件声明](gemini-desktop-bin/UPSTREAM-NOTICE)和 [Google 服务条款](https://policies.google.com/terms)。
