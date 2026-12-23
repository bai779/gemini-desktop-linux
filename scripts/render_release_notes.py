#!/usr/bin/env python3
# SPDX-License-Identifier: MIT
"""Render bilingual Markdown GitHub Release notes from release-notes.json."""

import argparse
import json
import sys
from pathlib import Path

DEFAULT_INPUT = Path(__file__).resolve().parents[1] / "gemini-desktop-bin" / "release-notes.json"
DEFAULT_REPO = "xxnuo/gemini-desktop-linux"


def pick_text(value, locale):
    if isinstance(value, str):
        return value
    if not isinstance(value, dict):
        return ""
    return value.get(locale) or value.get("en") or value.get("zh_CN") or ""


def render_section(release, locale):
    heading = pick_text(release.get("title"), locale)
    summary = pick_text(release.get("summary"), locale)
    highlights = release.get("highlights") or []
    notes_map = release.get("notes") or {}
    notes = notes_map.get(locale) or []

    lines = []
    if locale == "zh_CN":
        lines.append(f"## {heading}" if heading else "## 更新内容")
        where_label = "功能位置"
        notes_heading = "### 环境与依赖说明"
    else:
        lines.append(f"## {heading}" if heading else "## What's New")
        where_label = "Where to find"
        notes_heading = "### Requirements & Notes"

    if summary:
        lines.append("")
        lines.append(summary)

    if highlights:
        lines.append("")
        for item in highlights:
            title = pick_text(item.get("title"), locale)
            desc = pick_text(item.get("desc"), locale)
            loc = pick_text(item.get("location"), locale)
            bullet = f"- **{title}**：{desc}" if locale == "zh_CN" else f"- **{title}**: {desc}"
            if loc:
                if locale == "zh_CN":
                    bullet = f"{bullet.rstrip('。；，')}；{where_label}：`{loc}`"
                else:
                    bullet += f" {where_label}: `{loc}`"
            lines.append(bullet)

    if notes:
        lines.append("")
        lines.append(notes_heading)
        lines.append("")
        for note in notes:
            lines.append(f"- {note}")

    return "\n".join(lines)


def render_release_notes(data, tag, repo=None):
    releases = data.get("releases") or []
    match = next((r for r in releases if r.get("tag") == tag), None)
    if match is None:
        return None

    repo_url = (data.get("repoUrl") or "").rstrip("/")
    if repo:
        repo_url = f"https://github.com/{repo}"
    if not repo_url:
        repo_url = f"https://github.com/{DEFAULT_REPO}"

    parts = [
        render_section(match, "zh_CN"),
        "---",
        render_section(match, "en"),
        "---",
    ]
    footer = [
        "- 应用内查看功能入口与历史更新 / In-app guide & changelog: **主界面右上角桌面图标按钮** → **关于 → 更新内容与功能指南**（也可从系统托盘菜单打开）",
    ]
    prev_tag = match.get("previousTag")
    if prev_tag:
        footer.append(f"- **Full Changelog**: {repo_url}/compare/{prev_tag}...{tag}")
    parts.append("\n".join(footer))
    return "\n\n".join(parts) + "\n"


def main(argv=None):
    parser = argparse.ArgumentParser(description="Render GitHub Release notes from release-notes.json.")
    parser.add_argument("--tag", required=True, help="Release tag to render (e.g. v1.28.7-1)")
    parser.add_argument("--input", type=Path, default=DEFAULT_INPUT, help="Path to release-notes.json")
    parser.add_argument("--repo", default=DEFAULT_REPO, help="GitHub repository slug (owner/name)")
    parser.add_argument("--output", type=Path, help="Optional output markdown file")
    args = parser.parse_args(argv)

    data = json.loads(args.input.read_text(encoding="utf-8"))
    rendered = render_release_notes(data, args.tag, repo=args.repo)
    if rendered is None:
        print(f"Release tag '{args.tag}' not found in {args.input}", file=sys.stderr)
        return 2

    if args.output:
        args.output.parent.mkdir(parents=True, exist_ok=True)
        args.output.write_text(rendered, encoding="utf-8")
    else:
        sys.stdout.write(rendered)
    return 0


if __name__ == "__main__":
    sys.exit(main())
