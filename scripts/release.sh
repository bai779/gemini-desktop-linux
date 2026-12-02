#!/usr/bin/env bash
# SPDX-License-Identifier: MIT
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_ROOT="$(cd "${SCRIPT_DIR}/.." && pwd)"
SRC_DIR="${REPO_ROOT}/gemini-desktop-bin"
PKGBUILD_PATH="${SRC_DIR}/PKGBUILD"
SRCINFO_PATH="${SRC_DIR}/.SRCINFO"
CACHE_DIR="${REPO_ROOT}/.tmp/cache"
AUR_OUT_DIR="${REPO_ROOT}/.tmp/aur-out"
AUR_REPO_DIR="${REPO_ROOT}/.tmp/aur-publish"
AUR_PACKAGES=(gemini-desktop-linux gemini-desktop-linux-bin gemini-desktop-linux-git)

require_cmd() {
  local cmd
  for cmd in "$@"; do
    if ! command -v "$cmd" >/dev/null 2>&1; then
      echo "Error: required command '$cmd' not found in PATH." >&2
      exit 1
    fi
  done
}

load_pkgbuild_meta() {
  local meta
  meta="$(
    CARCH=x86_64
    # shellcheck disable=SC1090
    source "$PKGBUILD_PATH"
    crx_spec="${source[0]}"
    printf 'PKGNAME=%q\n' "$pkgname"
    printf 'PKGVER=%q\n' "$pkgver"
    printf 'PKGREL=%q\n' "$pkgrel"
    printf 'CRX_FILE=%q\n' "${crx_spec%%::*}"
    printf 'CRX_URL=%q\n' "${crx_spec#*::}"
    printf 'CRX_SHA256=%q\n' "${sha256sums[0]}"
  )"
  eval "$meta"
}

ensure_clean_worktree() {
  if [[ -n "$(git -C "$REPO_ROOT" status --porcelain)" ]]; then
    echo "Error: git working tree is not clean. Commit or stash your changes first." >&2
    git -C "$REPO_ROOT" status -s >&2
    exit 1
  fi
}

verify_srcinfo_sync() {
  local expected
  expected="$(cd "$SRC_DIR" && makepkg --printsrcinfo)"
  if ! diff -u "$SRCINFO_PATH" <(printf '%s\n' "$expected"); then
    echo "Error: ${SRCINFO_PATH} is out of sync with PKGBUILD." >&2
    exit 1
  fi
}

cmd_bump() {
  require_cmd git makepkg node
  ensure_clean_worktree
  load_pkgbuild_meta

  local cur_pkgver="$PKGVER"
  local cur_pkgrel="$PKGREL"
  local new_pkgver="${PKGVER_OVERRIDE:-$cur_pkgver}"
  local new_pkgrel=""

  if [[ -n "${PKGREL_OVERRIDE:-}" ]]; then
    new_pkgrel="$PKGREL_OVERRIDE"
  elif [[ "$new_pkgver" != "$cur_pkgver" ]]; then
    new_pkgrel="1"
  else
    if [[ ! "$cur_pkgrel" =~ ^[0-9]+$ ]]; then
      echo "Error: current pkgrel '${cur_pkgrel}' is not an integer; pass PKGREL explicitly." >&2
      exit 1
    fi
    new_pkgrel="$((cur_pkgrel + 1))"
  fi

  local tag="v${new_pkgver}-${new_pkgrel}"
  if git -C "$REPO_ROOT" rev-parse -q --verify "refs/tags/${tag}" >/dev/null 2>&1; then
    echo "Error: tag '${tag}' already exists." >&2
    exit 1
  fi

  local new_crx_url="${CRX_URL_OVERRIDE:-}"
  local new_crx_sha="${CRX_SHA256_OVERRIDE:-}"
  if [[ -n "$new_crx_url" && -z "$new_crx_sha" ]]; then
    require_cmd curl
    local srcdest="${CACHE_DIR}/srcdest"
    local crx_dl="${srcdest}/Gemini-${new_pkgver}.crx3"
    mkdir -p "$srcdest"
    echo "Downloading ${new_crx_url} to compute sha256..."
    curl -fL --retry 3 -o "${crx_dl}.part" "$new_crx_url"
    mv "${crx_dl}.part" "$crx_dl"
    new_crx_sha="$(sha256sum "$crx_dl" | awk '{print $1}')"
  fi

  node -e '
const fs = require("node:fs");
const [pkgbuildPath, pkgver, pkgrel, crxUrl, crxSha] = process.argv.slice(1);
let text = fs.readFileSync(pkgbuildPath, "utf8");
text = text.replace(/^pkgver=.*$/m, `pkgver=${pkgver}`);
text = text.replace(/^pkgrel=.*$/m, `pkgrel=${pkgrel}`);
if (crxUrl) {
  text = text.replace(
    /^(\s*"Gemini-\$\{pkgver\}\.crx3::)[^"]+(")/m,
    `$1${crxUrl}$2`
  );
}
if (crxSha) {
  text = text.replace(
    /^(sha256sums=\(\s*'\'')[0-9a-fA-F]+('\'')/m,
    `$1${crxSha}$2`
  );
}
fs.writeFileSync(pkgbuildPath, text, "utf8");
' "$PKGBUILD_PATH" "$new_pkgver" "$new_pkgrel" "$new_crx_url" "$new_crx_sha"

  (cd "$SRC_DIR" && makepkg --printsrcinfo > .SRCINFO)
  verify_srcinfo_sync

  local commit_msg="chore(release): bump to ${tag}"
  local tag_msg="Release ${tag}"
  if [[ -n "${MSG:-}" ]]; then
    commit_msg="${commit_msg} - ${MSG}"
    tag_msg="${tag_msg}: ${MSG}"
  fi

  git -C "$REPO_ROOT" add gemini-desktop-bin/PKGBUILD gemini-desktop-bin/.SRCINFO
  git -C "$REPO_ROOT" commit -m "$commit_msg"
  git -C "$REPO_ROOT" tag -a "$tag" -m "$tag_msg"

  echo "Bumped version to ${new_pkgver}-${new_pkgrel} and created tag ${tag}."
  echo "Next: run 'make publish' to push main + ${tag}, publish AUR, and trigger GitHub Release."
}

cmd_publish() {
  require_cmd git makepkg
  ensure_clean_worktree
  load_pkgbuild_meta
  verify_srcinfo_sync

  local tag="v${PKGVER}-${PKGREL}"
  local head_commit tag_commit
  head_commit="$(git -C "$REPO_ROOT" rev-parse HEAD)"
  tag_commit="$(git -C "$REPO_ROOT" rev-parse -q --verify "refs/tags/${tag}^{commit}" || true)"
  if [[ -z "$tag_commit" || "$tag_commit" != "$head_commit" ]]; then
    echo "Error: HEAD (${head_commit}) does not match tag '${tag}' (${tag_commit:-missing}). Run 'make bump' first." >&2
    exit 1
  fi

  echo "Checking remote origin/main..."
  git -C "$REPO_ROOT" fetch origin
  if ! git -C "$REPO_ROOT" merge-base --is-ancestor origin/main HEAD; then
    echo "Error: origin/main has commits not in HEAD. Reconcile before publishing." >&2
    exit 1
  fi

  echo "Pushing main and ${tag} to origin..."
  git -C "$REPO_ROOT" push origin main
  git -C "$REPO_ROOT" push origin "$tag"

  echo ""
  echo "Publish complete (GitHub Actions will build Release assets and sync AUR):"
  echo "  Tag            : ${tag}"
  echo "  GitHub Actions : https://github.com/xxnuo/gemini-desktop-linux/actions"
  echo "  GitHub Release : https://github.com/xxnuo/gemini-desktop-linux/releases/tag/${tag}"
  local pkg
  for pkg in "${AUR_PACKAGES[@]}"; do
    echo "  AUR            : https://aur.archlinux.org/packages/${pkg}"
  done

  if command -v gh >/dev/null 2>&1; then
    gh run list --repo xxnuo/gemini-desktop-linux --workflow=release.yml --limit 3 2>/dev/null || true
  fi
}

cmd_publish_aur() {
  require_cmd git makepkg sha256sum
  load_pkgbuild_meta
  verify_srcinfo_sync

  local tag="v${PKGVER}-${PKGREL}"
  local pkg_name="${PKGNAME}-${PKGVER}-${PKGREL}-x86_64.pkg.tar.zst"
  local pkg_file="${BIN_PKG:-${REPO_ROOT}/dist/${pkg_name}}"

  if [[ ! -f "$pkg_file" ]]; then
    require_cmd curl
    local dl_dir="${REPO_ROOT}/.tmp/cache/release"
    mkdir -p "$dl_dir"
    pkg_file="${dl_dir}/${pkg_name}"
    local dl_url="https://github.com/xxnuo/gemini-desktop-linux/releases/download/${tag}/${pkg_name}"
    echo "Downloading ${dl_url}..."
    curl -fL --retry 3 -o "${pkg_file}.part" "$dl_url"
    mv "${pkg_file}.part" "$pkg_file"
  fi

  local bin_sha256
  bin_sha256="$(sha256sum "$pkg_file" | awk '{print $1}')"

  local pkg_list=("${AUR_PACKAGES[@]}")
  if [[ -n "${AUR_PKGS:-}" ]]; then
    read -r -a pkg_list <<< "$AUR_PKGS"
  fi

  rm -rf "$AUR_OUT_DIR"
  mkdir -p "$AUR_OUT_DIR"
  bash "${SCRIPT_DIR}/aur.sh" generate --out-dir "$AUR_OUT_DIR" --bin-sha256 "$bin_sha256" "${pkg_list[@]}"
  bash "${SCRIPT_DIR}/aur.sh" verify --out-dir "$AUR_OUT_DIR" --bin-pkg "$pkg_file" "${pkg_list[@]}"

  local push_args=(--out-dir "$AUR_OUT_DIR" --work-dir "$AUR_REPO_DIR")
  if [[ -n "${MSG:-}" ]]; then
    push_args+=(--msg "$MSG")
  fi
  bash "${SCRIPT_DIR}/aur.sh" push "${push_args[@]}" "${pkg_list[@]}"
}

main() {
  if [[ $# -ne 1 ]]; then
    echo "Usage: $0 {bump|publish|publish-aur}" >&2
    exit 1
  fi

  case "$1" in
    bump) cmd_bump ;;
    publish) cmd_publish ;;
    publish-aur) cmd_publish_aur ;;
    *)
      echo "Error: unknown command '$1'. Expected 'bump', 'publish', or 'publish-aur'." >&2
      exit 1
      ;;
  esac
}

main "$@"
