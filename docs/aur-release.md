# AUR 发版与维护指南（gemini-desktop-linux）

本文档说明如何将 `gemini-desktop-bin/` 下的 Arch Linux 打包配置发布并更新到 AUR（Arch User Repository）。

## 基本信息

- **AUR 包名**：`gemini-desktop-linux`
- **AUR 页面**：`https://aur.archlinux.org/packages/gemini-desktop-linux`
- **AUR Git 仓库**：`ssh://aur@aur.archlinux.org/gemini-desktop-linux.git`（仅接受 `master` 分支）
- **GitHub 源码仓库**：`https://github.com/xxnuo/gemini-desktop-linux`（必须保持 Public）
- **本地打包目录**：`gemini-desktop-bin/`
- **隔离构建目录**：仓库根目录下的 `.tmp/aur-publish/`（避免污染工作树，且不要使用 `/tmp`）

`PKGBUILD` 采用标准源码构建策略：

1. 从 Google 官方地址下载指定版本的上游 Windows 安装包 `Gemini-${pkgver}.crx3`。
2. 从 GitHub 下载指定 `_commit` 的源码压缩包 `${pkgname}-${_commit}.tar.gz`。
3. AUR 仓库中仅存放 `PKGBUILD` 与 `.SRCINFO` 两个文件，不得提交任何源码、补丁脚本、tarball 或 `.pkg.tar.zst` 产物。

---

## 前置条件

1. **本机打包工具与依赖**

   需要安装 `base-devel`、`git`、`namcap`，以及 `PKGBUILD` 中 `makedepends` 列出的工具：
   - `7zip`
   - `asar`
   - `ast-grep`
   - `cargo`
   - `go`
   - `nodejs`

2. **AUR SSH 配置**

   - 已注册 AUR 账号并在 AUR 网页端绑定本机 SSH 公钥。
   - 测试 SSH 连通性：
     ```bash
     ssh -T aur@aur.archlinux.org
     ```
     成功时会返回类似 `Welcome to AUR, <username>!`。
   - `aur.archlinux.org` 的 ED25519 主机密钥指纹参考：
     `SHA256:RFzBCUItH9LZS0cKB5UE6ceAYhBD5C8GeOBip8Z11+4`

3. **GitHub 仓库可见性**

   - `https://github.com/xxnuo/gemini-desktop-linux` 必须为 **Public**，否则 AUR 用户通过 `https://github.com/xxnuo/gemini-desktop-linux/archive/${_commit}.tar.gz` 拉取源码时会遇到 404。

---

## 标准发版流程

### 1. 提交并推送功能代码到 GitHub

先确保所有需要进入新包的代码（例如 `gemini-desktop-bin/connector/`、`linux-patches.json`、`linux.cjs` 等）均已提交并推送到 GitHub `main` 分支，然后获取目标 40 位 commit hash：

```bash
git fetch origin
git rebase origin/main
git push origin main
git rev-parse HEAD
```

将该 commit hash 记为 `TARGET_COMMIT`。

> 注意：`PKGBUILD` 中的 `_commit` 应当指向**包含实际代码改动的 commit**，不要指向后续更新 `PKGBUILD` 自身的 commit，否则会产生循环哈希依赖。

### 2. 更新 `gemini-desktop-bin/PKGBUILD`

根据变更类型修改 `gemini-desktop-bin/PKGBUILD`：

- **仅改动本仓库封装代码 / Go Connector / 补丁规则**：
  - 保持 `pkgver` 不变
  - 递增 `pkgrel`（例如 `2` -> `3`）
  - 将 `_commit` 更新为上一步得到的 40 位 `TARGET_COMMIT`
- **跟随上游 Windows 新版本**：
  - 更新 `pkgver`（例如 `1.24.6` -> `1.25.0`）
  - 将 `pkgrel` 重置为 `1`
  - 更新 `source` 中 `Gemini-${pkgver}.crx3` 对应的 Omaha CRX3 下载地址
  - 将 `_commit` 更新为 `TARGET_COMMIT`

### 3. 更新校验和与 `.SRCINFO`

使用仓库内的 `.tmp/aur-publish/` 作为隔离的 `SRCDEST`、`BUILDDIR` 与 `PKGDEST`，既能复用已经下载过的 ~400MB `Gemini-${pkgver}.crx3` 缓存，又不会在 `gemini-desktop-bin/` 目录中留下构建产物或下载文件：

```bash
mkdir -p .tmp/aur-publish/{srcdest,build,pkg}
```

进入 `gemini-desktop-bin/` 生成新校验和并更新 `PKGBUILD` 与 `.SRCINFO`：

```bash
cd gemini-desktop-bin

# 查看最新 sha256sums（或安装 pacman-contrib 后使用 SRCDEST=... updpkgsums）
SRCDEST="$PWD/../.tmp/aur-publish/srcdest" makepkg -g
```

将输出的 `sha256sums=(...)` 填入 `gemini-desktop-bin/PKGBUILD`，然后重新生成 `.SRCINFO`：

```bash
makepkg --printsrcinfo > .SRCINFO
diff -u .SRCINFO <(makepkg --printsrcinfo)
```

确认 `diff` 无任何输出（退出码为 0）。

### 4. 本地隔离构建与 `namcap` 质量检查

在隔离目录中完成源码校验、完整构建、单元测试（`check()` 会执行 `node --check` 与 `go test ./...`）和 `namcap` 检查：

```bash
cd gemini-desktop-bin

SRCDEST="$PWD/../.tmp/aur-publish/srcdest" \
BUILDDIR="$PWD/../.tmp/aur-publish/build" \
PKGDEST="$PWD/../.tmp/aur-publish/pkg" \
  makepkg --verifysource

SRCDEST="$PWD/../.tmp/aur-publish/srcdest" \
BUILDDIR="$PWD/../.tmp/aur-publish/build" \
PKGDEST="$PWD/../.tmp/aur-publish/pkg" \
  makepkg -f --clean

namcap PKGBUILD "$PWD/../.tmp/aur-publish/pkg"/gemini-desktop-linux-*.pkg.tar.zst
```

核对标准：

- `makepkg --verifysource` 中两个源文件的 `sha256sums` 均显示 `通过`。
- `makepkg -f --clean` 正常走完 `prepare()`、`build()`、`check()`、`package()` 并生成 `.pkg.tar.zst`。
- `namcap` 无 `E:` 级别错误。（`gemini-connector` / `gemini_native.node` 的 PIE/RELRO 提示及 `electron44` / `xdg-utils` 的运行时脚本依赖警告属于预期内的 `W:` 警告。）

如果本机同时需要实机安装验证，可在仓库外或通过 `pacman -U` 安装刚才构建出的包：

```bash
sudo pacman -U .tmp/aur-publish/pkg/gemini-desktop-linux-*.pkg.tar.zst
```

### 5. 将 `PKGBUILD` 与 `.SRCINFO` 提交到 GitHub

在项目根目录检查 `git status`，确保没有把 `.tar.gz`、`.crx3` 或构建缓存带入工作树，随后提交并推送到 `origin/main`：

```bash
git fetch origin
git status -s
git add gemini-desktop-bin/PKGBUILD gemini-desktop-bin/.SRCINFO
git commit -m "chore(gemini-desktop-bin): bump gemini-desktop-linux to <pkgver>-<pkgrel>"
git rebase origin/main
git push origin main
```

### 6. 同步并推送到 AUR

若 `.tmp/aur-publish/aur-repo` 尚不存在，先从 AUR 克隆；已存在则切换到 `master` 并拉取最新提交：

```bash
# 首次克隆
git clone ssh://aur@aur.archlinux.org/gemini-desktop-linux.git .tmp/aur-publish/aur-repo

# 后续更新
cd .tmp/aur-publish/aur-repo
git checkout master
git pull --rebase origin master
```

仅拷贝 `PKGBUILD` 和 `.SRCINFO` 到 AUR 仓库：

```bash
cp ../../gemini-desktop-bin/PKGBUILD ../../gemini-desktop-bin/.SRCINFO .
```

推送前做三次核对：

```bash
ls -A                                    # 必须只有 .git PKGBUILD .SRCINFO
diff -u .SRCINFO <(makepkg --printsrcinfo)
git diff
```

确认无误后提交并推送到 AUR 的 `master` 分支：

```bash
git add PKGBUILD .SRCINFO
git commit -m "Update to <pkgver>-<pkgrel>: <brief summary>"
git push origin master
```

### 7. 线上验证

推送完成后，检查 AUR 远端引用、cgit 上的 `PKGBUILD` 内容及 RPC 接口返回的版本信息：

```bash
git ls-remote ssh://aur@aur.archlinux.org/gemini-desktop-linux.git
curl -fsSL "https://aur.archlinux.org/cgit/aur.git/plain/PKGBUILD?h=gemini-desktop-linux" | head -n 12
curl -fsSL "https://aur.archlinux.org/rpc/v5/info?arg[]=gemini-desktop-linux"
```

> 注：cgit 与 RPC 接口在刚推送后可能存在短时间缓存延迟（通常几秒到一分钟），若版本字段尚未刷新可稍等片刻重新查询。

---

## 注意事项与常见坑

1. **AUR 仅接受 `master` 分支**
   推送 `main` 或其他分支名会被 AUR 服务端钩子拒绝，请务必使用 `git push origin master`。

2. **AUR 仓库保持极简**
   AUR 仓库只允许保留 `PKGBUILD` 与 `.SRCINFO`（因为其余脚本和代码都已通过 GitHub `_commit` 压缩包拉取）。如果误加入了其他文件，请 `git rm` 并重新提交后再推送。

3. **`.SRCINFO` 必须严格同步**
   AUR 服务端 `pre-receive` 钩子会校验 `.SRCINFO` 的合法性与字段匹配。只要改过 `PKGBUILD`，都必须重新执行 `makepkg --printsrcinfo > .SRCINFO`。

4. **复用 `SRCDEST` 避免重复下载与工作树污染**
   切勿直接在 `gemini-desktop-bin/` 下不带环境变量运行 `makepkg -g` 或 `makepkg`，否则会将 `Gemini-${pkgver}.crx3`（~400MB）和 `${pkgname}-${_commit}.tar.gz` 下载到 `gemini-desktop-bin/` 目录内。统一通过 `SRCDEST` 指向 `.tmp/aur-publish/srcdest` 即可复用已缓存的安装包。

5. **关于 `_commit` 与 `PKGBUILD` 提交顺序**
   每次发版都是先推送代码改动（得到 `_commit`），再修改 `PKGBUILD` 与 `.SRCINFO` 中的 `_commit`、`pkgrel` 和 `sha256sums` 并单独提交。不要尝试在代码 commit 里提前填入自己的 commit hash。
