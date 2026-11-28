#!/usr/bin/env bash
# SPDX-License-Identifier: MIT
# Builds a self-contained x86_64 AppImage for Gemini Desktop on Linux.
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_ROOT="$(cd "$SCRIPT_DIR/../.." && pwd)"

APP_VERSION="${APP_VERSION:-1.21.1}"
ELECTRON_VERSION="${ELECTRON_VERSION:-}"
SOURCE_DIR="${GEMINI_SOURCE_DIR:-}"
ASAR_PATH="${GEMINI_ASAR_PATH:-}"
INSTALLER_PATH="${GEMINI_INSTALLER_PATH:-}"
NATIVE_ADDON="${GEMINI_NATIVE_ADDON:-}"
OUT_DIR="${APPIMAGE_OUT_DIR:-$SCRIPT_DIR/dist}"
CACHE_DIR="${APPIMAGE_CACHE_DIR:-$REPO_ROOT/.tmp/appimage-cache}"
WORK_DIR="${APPIMAGE_WORK_DIR:-$REPO_ROOT/.tmp/appimage-build}"
SQUASHFS_COMP="${APPIMAGE_COMP:-zstd}"
TYPE2_RUNTIME_URL="${APPIMAGE_RUNTIME_URL:-https://github.com/AppImage/type2-runtime/releases/download/continuous/runtime-x86_64}"

usage() {
  cat <<'EOF'
Usage: build-appimage.sh [options]

Options:
  --version <ver>           Gemini Desktop version (default: 1.21.1)
  --electron-version <ver>  Official Electron Linux x64 version (default: auto or 45.3.3)
  --source <app_src_dir>    Path to extracted upstream app_src directory
  --asar <app.asar>         Path to upstream app.asar
  --installer <exe>         Path to Windows NSIS installer (GeminiSetup-*.exe)
  --native <file>           Prebuilt Linux gemini_native.node (skip cargo build)
  --out-dir <dir>           Output directory (default: packaging/appimage/dist)
  --cache-dir <dir>         Download cache directory (default: .tmp/appimage-cache)
  --comp <algo>             mksquashfs compressor: zstd|gzip|xz (default: zstd)
  -h, --help                Show this help
EOF
}

while [[ $# -gt 0 ]]; do
  case "$1" in
    --version)
      APP_VERSION="${2:?--version requires a value}"
      shift 2
      ;;
    --electron-version)
      ELECTRON_VERSION="${2:?--electron-version requires a value}"
      shift 2
      ;;
    --source)
      SOURCE_DIR="${2:?--source requires a path}"
      shift 2
      ;;
    --asar)
      ASAR_PATH="${2:?--asar requires a path}"
      shift 2
      ;;
    --installer)
      INSTALLER_PATH="${2:?--installer requires a path}"
      shift 2
      ;;
    --native)
      NATIVE_ADDON="${2:?--native requires a path}"
      shift 2
      ;;
    --out-dir)
      OUT_DIR="${2:?--out-dir requires a path}"
      shift 2
      ;;
    --cache-dir)
      CACHE_DIR="${2:?--cache-dir requires a path}"
      shift 2
      ;;
    --comp)
      SQUASHFS_COMP="${2:?--comp requires a value}"
      shift 2
      ;;
    -h|--help)
      usage
      exit 0
      ;;
    *)
      echo "Error: unknown argument: $1" >&2
      usage >&2
      exit 1
      ;;
  esac
done

require_cmd() {
  if ! command -v "$1" >/dev/null 2>&1; then
    echo "Error: required tool not found on PATH: $1" >&2
    exit 1
  fi
}

require_cmd mksquashfs
require_cmd curl
require_cmd unzip
require_cmd go
require_cmd node
require_cmd ast-grep
require_cmd sha256sum
if [[ -z "$NATIVE_ADDON" ]]; then
  require_cmd cargo
fi

# Resolve default upstream source directory if none specified
if [[ -z "$SOURCE_DIR" && -z "$ASAR_PATH" && -z "$INSTALLER_PATH" ]]; then
  DEFAULT_SRC="$REPO_ROOT/current/win-${APP_VERSION}/extracted/app_src"
  DEFAULT_EXE="$REPO_ROOT/current/win-${APP_VERSION}/GeminiSetup-${APP_VERSION}_uncompressed.exe"
  if [[ -f "$DEFAULT_SRC/src/main.js" ]]; then
    SOURCE_DIR="$DEFAULT_SRC"
  elif [[ -f "$DEFAULT_EXE" ]]; then
    INSTALLER_PATH="$DEFAULT_EXE"
  else
    echo "Error: upstream Windows ${APP_VERSION} source not found at $DEFAULT_SRC or $DEFAULT_EXE." >&2
    exit 1
  fi
fi

# Auto-detect Electron version from upstream extracted/version if available
if [[ -z "$ELECTRON_VERSION" ]]; then
  UPSTREAM_ELEC_VER_FILE="$REPO_ROOT/current/win-${APP_VERSION}/extracted/version"
  if [[ -r "$UPSTREAM_ELEC_VER_FILE" ]]; then
    ELECTRON_VERSION="$(tr -d '[:space:]' < "$UPSTREAM_ELEC_VER_FILE")"
  else
    ELECTRON_VERSION="45.3.3"
  fi
fi

mkdir -p "$CACHE_DIR" "$OUT_DIR"
rm -rf "$WORK_DIR"
mkdir -p "$WORK_DIR"

echo "=== Building Gemini Desktop AppImage ==="
echo "App version     : $APP_VERSION"
echo "Electron version: $ELECTRON_VERSION"
echo "Cache dir       : $CACHE_DIR"
echo "Work dir        : $WORK_DIR"
echo "Output dir      : $OUT_DIR"

# 1. Fetch & verify official AppImage type2-runtime
RUNTIME_BIN="$CACHE_DIR/runtime-x86_64"
if [[ ! -s "$RUNTIME_BIN" ]]; then
  echo "Downloading AppImage type2-runtime..."
  curl -fsSL --retry 3 -o "${RUNTIME_BIN}.part" "$TYPE2_RUNTIME_URL"
  mv "${RUNTIME_BIN}.part" "$RUNTIME_BIN"
fi
chmod +x "$RUNTIME_BIN"
if ! head -c 4 "$RUNTIME_BIN" | grep -q $'\x7fELF'; then
  echo "Error: $RUNTIME_BIN is not a valid ELF binary." >&2
  exit 1
fi

# 2. Fetch & SHA-256 verify official prebuilt Electron Linux x64 runtime
ELEC_ZIP="$CACHE_DIR/electron-v${ELECTRON_VERSION}-linux-x64.zip"
ELEC_SHA_FILE="$CACHE_DIR/electron-v${ELECTRON_VERSION}-SHASUMS256.txt"
ELEC_BASE_URL="https://github.com/electron/electron/releases/download/v${ELECTRON_VERSION}"

if [[ ! -s "$ELEC_SHA_FILE" ]]; then
  echo "Downloading Electron v${ELECTRON_VERSION} SHASUMS256.txt..."
  curl -fsSL --retry 3 -o "${ELEC_SHA_FILE}.part" "${ELEC_BASE_URL}/SHASUMS256.txt"
  mv "${ELEC_SHA_FILE}.part" "$ELEC_SHA_FILE"
fi

EXPECTED_ELEC_SHA="$(awk -v f="electron-v${ELECTRON_VERSION}-linux-x64.zip" '$2 == f || $2 == "*" f {print $1; exit}' "$ELEC_SHA_FILE")"
if [[ -z "$EXPECTED_ELEC_SHA" ]]; then
  echo "Error: could not find SHA-256 for electron-v${ELECTRON_VERSION}-linux-x64.zip in $ELEC_SHA_FILE." >&2
  exit 1
fi

if [[ -s "$ELEC_ZIP" ]]; then
  ACTUAL_ELEC_SHA="$(sha256sum "$ELEC_ZIP" | awk '{print $1}')"
  if [[ "$ACTUAL_ELEC_SHA" != "$EXPECTED_ELEC_SHA" ]]; then
    echo "Cached Electron zip SHA-256 mismatch; re-downloading..." >&2
    rm -f "$ELEC_ZIP"
  fi
fi

if [[ ! -s "$ELEC_ZIP" ]]; then
  echo "Downloading electron-v${ELECTRON_VERSION}-linux-x64.zip..."
  curl -fL --retry 3 -o "${ELEC_ZIP}.part" "${ELEC_BASE_URL}/electron-v${ELECTRON_VERSION}-linux-x64.zip"
  mv "${ELEC_ZIP}.part" "$ELEC_ZIP"
  ACTUAL_ELEC_SHA="$(sha256sum "$ELEC_ZIP" | awk '{print $1}')"
  if [[ "$ACTUAL_ELEC_SHA" != "$EXPECTED_ELEC_SHA" ]]; then
    echo "Error: Electron zip SHA-256 mismatch: expected $EXPECTED_ELEC_SHA, got $ACTUAL_ELEC_SHA" >&2
    rm -f "$ELEC_ZIP"
    exit 1
  fi
fi
echo "Verified Electron v${ELECTRON_VERSION} SHA-256: $EXPECTED_ELEC_SHA"

# 3. Extract installer if --installer was specified
if [[ -n "$INSTALLER_PATH" ]]; then
  require_cmd 7z
  echo "Extracting NSIS installer $INSTALLER_PATH..."
  7z x -y -tnsis "$INSTALLER_PATH" "-o$WORK_DIR/nsis" "app-${APP_VERSION}/resources/*" >/dev/null
  ASAR_PATH="$WORK_DIR/nsis/app-${APP_VERSION}/resources/app.asar"
fi

# 4. Build static Go agy-gemini binary (CGO_ENABLED=0)
echo "Building static agy-gemini connector binary (CGO_ENABLED=0)..."
AGY_BIN="$WORK_DIR/agy-gemini"
(
  cd "$REPO_ROOT/agy-gemini"
  CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build \
    -trimpath \
    -ldflags='-s -w' \
    -o "$AGY_BIN" \
    .
)
chmod 755 "$AGY_BIN"

# 5. Build Rust N-API native addon (gemini_native.node)
if [[ -z "$NATIVE_ADDON" ]]; then
  echo "Building Rust N-API native addon (gemini_native.node)..."
  CARGO_TARGET_DIR="$CACHE_DIR/cargo-target"
  if ! cargo build --release --locked --offline \
    --manifest-path "$REPO_ROOT/linux-desktop/native/Cargo.toml" \
    --target-dir "$CARGO_TARGET_DIR" 2>/dev/null; then
    cargo build --release --locked \
      --manifest-path "$REPO_ROOT/linux-desktop/native/Cargo.toml" \
      --target-dir "$CARGO_TARGET_DIR"
  fi
  NATIVE_ADDON="$CARGO_TARGET_DIR/release/libgemini_native.so"
fi
if [[ ! -f "$NATIVE_ADDON" ]]; then
  echo "Error: native addon not found at $NATIVE_ADDON." >&2
  exit 1
fi

# 6. Assemble AppDir
APPDIR="$WORK_DIR/AppDir"
mkdir -p \
  "$APPDIR/usr/bin" \
  "$APPDIR/usr/lib/electron" \
  "$APPDIR/usr/lib/gemini-desktop" \
  "$APPDIR/usr/share/applications" \
  "$APPDIR/usr/share/icons/hicolor/256x256/apps" \
  "$APPDIR/usr/share/licenses/gemini-desktop-linux"

echo "Unpacking Electron v${ELECTRON_VERSION} into AppDir..."
unzip -q "$ELEC_ZIP" -d "$APPDIR/usr/lib/electron"
chmod 755 "$APPDIR/usr/lib/electron/electron" "$APPDIR/usr/lib/electron/chrome_crashpad_handler"
if [[ -f "$APPDIR/usr/lib/electron/chrome-sandbox" ]]; then
  chmod 755 "$APPDIR/usr/lib/electron/chrome-sandbox"
fi

echo "Preparing patched Gemini Desktop app via linux-desktop/prepare.cjs..."
PREPARE_ARGS=(
  --out "$APPDIR/usr/lib/gemini-desktop"
  --native "$NATIVE_ADDON"
)
if [[ -n "$ASAR_PATH" ]]; then
  PREPARE_ARGS+=(--asar "$ASAR_PATH")
else
  PREPARE_ARGS+=(--source "$SOURCE_DIR")
fi
node "$REPO_ROOT/linux-desktop/prepare.cjs" "${PREPARE_ARGS[@]}"
rm -f "$APPDIR/usr/lib/gemini-desktop/assets/icon.ico"

# Read actual package.json version if available
DETECTED_VER="$(node -e '
const fs = require("node:fs");
try {
  const pkg = JSON.parse(fs.readFileSync(process.argv[1], "utf8"));
  if (pkg.version) process.stdout.write(String(pkg.version));
} catch {}
' "$APPDIR/usr/lib/gemini-desktop/package.json")"
if [[ -n "$DETECTED_VER" ]]; then
  APP_VERSION="$DETECTED_VER"
fi

# Install static agy-gemini binary
install -Dm755 "$AGY_BIN" "$APPDIR/usr/bin/agy-gemini"

# Install AppRun launcher
install -Dm755 "$SCRIPT_DIR/AppRun" "$APPDIR/AppRun"

# Install desktop entry (top-level + usr/share/applications)
sed "s/@APP_VERSION@/${APP_VERSION}/g" "$SCRIPT_DIR/com.google.Gemini.desktop" \
  > "$APPDIR/com.google.Gemini.desktop"
chmod 644 "$APPDIR/com.google.Gemini.desktop"
cp "$APPDIR/com.google.Gemini.desktop" \
  "$APPDIR/usr/share/applications/com.google.Gemini.desktop"

# Install icon (top-level + .DirIcon + hicolor)
ICON_SRC="$APPDIR/usr/lib/gemini-desktop/assets/icon.png"
if [[ ! -f "$ICON_SRC" ]]; then
  echo "Error: app icon not found at $ICON_SRC." >&2
  exit 1
fi
install -Dm644 "$ICON_SRC" "$APPDIR/com.google.Gemini.png"
ln -sf com.google.Gemini.png "$APPDIR/.DirIcon"
install -Dm644 "$ICON_SRC" "$APPDIR/usr/share/icons/hicolor/256x256/apps/com.google.Gemini.png"

# Install license notices if present in packaging/arch
for lic in LICENSE UPSTREAM-NOTICE; do
  if [[ -f "$REPO_ROOT/packaging/arch/$lic" ]]; then
    install -Dm644 "$REPO_ROOT/packaging/arch/$lic" \
      "$APPDIR/usr/share/licenses/gemini-desktop-linux/$lic"
  fi
done

# 7. Sanity check staged binaries and N-API addon inside bundled Electron
echo "Running pre-pack sanity checks inside bundled Electron..."
ELECTRON_RUN_AS_NODE=1 "$APPDIR/usr/lib/electron/electron" -e '
const addon = require(process.argv[1]);
const ping = addon.ping();
if (ping !== "gemini-native-linux") {
  throw new Error("Unexpected gemini_native.node ping: " + ping);
}
console.log("N-API check OK: ping=" + ping + ", electron=" + process.versions.electron + ", node=" + process.versions.node);
' "$APPDIR/usr/lib/gemini-desktop/src/gemini_native.node"
"$APPDIR/usr/bin/agy-gemini" --help >/dev/null

# 8. Build SquashFS and concatenate AppImage type2-runtime
SQUASHFS_IMG="$WORK_DIR/appdir.squashfs"
MKSQ_ARGS=(-root-owned -noappend -b 262144)
case "$SQUASHFS_COMP" in
  zstd)
    MKSQ_ARGS+=(-comp zstd -Xcompression-level 15)
    ;;
  gzip)
    MKSQ_ARGS+=(-comp gzip)
    ;;
  xz)
    MKSQ_ARGS+=(-comp xz -Xdict-size 100%)
    ;;
  *)
    echo "Error: unsupported compressor '$SQUASHFS_COMP' (use zstd, gzip, or xz)." >&2
    exit 1
    ;;
esac

echo "Creating SquashFS image (compressor: $SQUASHFS_COMP)..."
mksquashfs "$APPDIR" "$SQUASHFS_IMG" "${MKSQ_ARGS[@]}" -no-progress >/dev/null

OUT_APPIMAGE="$OUT_DIR/Gemini-Desktop-${APP_VERSION}-x86_64.AppImage"
rm -f "$OUT_APPIMAGE" "${OUT_APPIMAGE}.sha256"
cat "$RUNTIME_BIN" "$SQUASHFS_IMG" > "$OUT_APPIMAGE"
chmod 755 "$OUT_APPIMAGE"

SHA256="$(sha256sum "$OUT_APPIMAGE" | awk '{print $1}')"
printf '%s  %s\n' "$SHA256" "$(basename "$OUT_APPIMAGE")" > "${OUT_APPIMAGE}.sha256"
SIZE_BYTES="$(stat -c '%s' "$OUT_APPIMAGE")"
SIZE_HUMAN="$(du -h "$OUT_APPIMAGE" | awk '{print $1}')"

echo "=== AppImage Built Successfully ==="
echo "File    : $OUT_APPIMAGE"
echo "Size    : $SIZE_HUMAN ($SIZE_BYTES bytes)"
echo "SHA-256 : $SHA256"
echo "Electron: $ELECTRON_VERSION"
