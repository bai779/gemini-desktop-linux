# SPDX-License-Identifier: MIT
import json
import plistlib
import re
import sys
from http.client import HTTPException
from pathlib import Path
from urllib.request import Request, urlopen
from xml.parsers.expat import ExpatError

OMAHA_URL = "https://update.googleapis.com/service/update2/json"
REPO_ROOT = Path(__file__).resolve().parents[1]
PKGBUILD = REPO_ROOT / "gemini-desktop-bin" / "PKGBUILD"
MAC_SNAPSHOTS = REPO_ROOT / "current"


def version_key(version):
    if not isinstance(version, str) or not re.fullmatch(r"[0-9]+(?:\.[0-9]+){0,3}", version):
        raise ValueError(f"无效版本号 {version!r}")
    parts = tuple(map(int, version.split(".")))
    return parts + (0,) * (4 - len(parts))


def windows_baseline():
    match = re.search(r"^pkgver=(.+)$", PKGBUILD.read_text(encoding="utf-8"), re.MULTILINE)
    if match is None:
        raise ValueError("PKGBUILD 缺少 pkgver")
    return match[1].strip()


def mac_baseline():
    snapshots = MAC_SNAPSHOTS.glob("mac-*/Gemini.app/Contents/Info.plist")
    versions = (plistlib.loads(path.read_bytes())["CFBundleVersion"] for path in snapshots)
    return max(versions, key=version_key, default=None)


def upstream_version(platform, channel, arch):
    if platform == "win":
        app_id, os_version, tag = "{533DD80C-942A-4464-B6A9-2E59428D784E}", "10.0.26100.0", channel
    else:
        app_id, os_version, tag = "com.google.GeminiMacOS", "15.6.0", f"m1-{channel}"

    body = {
        "request": {
            "protocol": "3.1",
            "updater": "updater",
            "updaterversion": "159.0.8140.0",
            "ismachine": False,
            "arch": arch,
            "os": {"platform": platform, "version": os_version, "arch": arch},
            "app": [{
                "appid": app_id,
                # Ask for the channel's offered version even when it is older than the baseline.
                "version": "0.0.0.0",
                "ap": tag,
                "lang": "en-US",
                "updatecheck": {},
            }],
        },
    }
    request = Request(OMAHA_URL, json.dumps(body).encode(), {"Content-Type": "application/json"})
    with urlopen(request, timeout=15) as response:
        data = json.loads(response.read().removeprefix(b")]}'\n"))

    try:
        app, = data["response"]["app"]
        if app["appid"].lower() != app_id.lower() or app["cohortname"].lower() != channel:
            raise ValueError("Omaha 返回了其他应用或渠道")
        if app["status"] != "ok":
            raise ValueError(f"Omaha 应用状态为 {app['status']!r}")
        check = app["updatecheck"]
        if check["status"] == "noupdate":
            return None
        if check["status"] != "ok":
            raise ValueError(f"Omaha 未提供版本，更新状态为 {check['status']!r}")
        return check["manifest"]["version"]
    except (AttributeError, KeyError, TypeError) as exc:
        raise ValueError("Omaha 响应缺少有效的应用或版本信息") from exc


def main():
    exit_code = 0
    platforms = (
        ("win", "Windows", windows_baseline, ("prod", "teamfood", "dogfood", "dev"), ("x64", "arm64")),
        ("mac", "macOS", mac_baseline, ("prod", "teamfood", "dogfood"), ("arm64",)),
    )
    for platform, name, read_baseline, channels, arches in platforms:
        local_key = None
        try:
            baseline = read_baseline()
            if baseline is not None:
                local_key = version_key(baseline)
                print(f"{name} 本地基线：{baseline}", flush=True)
        except (OSError, KeyError, TypeError, ValueError, plistlib.InvalidFileException, ExpatError) as exc:
            print(f"{name}：读取本地版本失败（{exc}）", file=sys.stderr)
            exit_code = 1

        for channel in channels:
            for arch in arches:
                label = f"{name} / {channel} / {arch}"
                try:
                    version = upstream_version(platform, channel, arch)
                    if version is None:
                        print(f"{label}：暂无可用版本", flush=True)
                        continue
                    remote_key = version_key(version)
                    status = "无本地基线"
                    if local_key is not None:
                        status = "有更新" if remote_key > local_key else "无更新"
                    print(f"{label}：{version}（{status}）", flush=True)
                except (OSError, HTTPException, ValueError) as exc:
                    print(f"{label}：检查失败（{exc}）", file=sys.stderr)
                    exit_code = 1
    return exit_code


if __name__ == "__main__":
    sys.exit(main())
