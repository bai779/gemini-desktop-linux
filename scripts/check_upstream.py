# SPDX-License-Identifier: MIT
import json
import re
import sys
from http.client import HTTPException
from pathlib import Path
from urllib.request import Request, urlopen

APP_ID = "{533DD80C-942A-4464-B6A9-2E59428D784E}"
OMAHA_URL = "https://update.googleapis.com/service/update2/json"
PKGBUILD = Path(__file__).resolve().parents[1] / "gemini-desktop-bin" / "PKGBUILD"


def version_key(version):
    if not isinstance(version, str) or not re.fullmatch(r"[0-9]+(?:\.[0-9]+){0,3}", version):
        raise ValueError(f"无效版本号 {version!r}")
    parts = tuple(map(int, version.split(".")))
    return parts + (0,) * (4 - len(parts))


def upstream_version(channel, arch):
    body = {
        "request": {
            "protocol": "3.1",
            "updater": "updater",
            "updaterversion": "159.0.8140.0",
            "ismachine": False,
            "arch": arch,
            "os": {"platform": "win", "version": "10.0.26100.0", "arch": arch},
            "app": [{
                "appid": APP_ID,
                # Ask for the channel's offered version even when it is older than pkgver.
                "version": "0.0.0.0",
                "ap": channel,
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
        if app["appid"].upper() != APP_ID or app["cohortname"] != channel:
            raise ValueError("Omaha 返回了其他应用或渠道")
        if app["status"] != "ok":
            raise ValueError(f"Omaha 应用状态为 {app['status']!r}")
        check = app["updatecheck"]
        if check["status"] != "ok":
            raise ValueError(f"Omaha 未提供版本，更新状态为 {check['status']!r}")
        return check["manifest"]["version"]
    except (AttributeError, KeyError, TypeError) as exc:
        raise ValueError("Omaha 响应缺少有效的应用或版本信息") from exc


def main():
    try:
        match = re.search(r"^pkgver=(.+)$", PKGBUILD.read_text(encoding="utf-8"), re.MULTILINE)
        if match is None:
            raise ValueError("PKGBUILD 缺少 pkgver")
        local_version = match[1].strip()
        local_key = version_key(local_version)
    except (OSError, ValueError) as exc:
        print(f"读取本地版本失败：{exc}", file=sys.stderr)
        return 1

    print(f"本地上游基线（PKGBUILD）：{local_version}", flush=True)
    exit_code = 0
    for channel in ("teamfood", "dogfood"):
        for arch in ("x64", "arm64"):
            try:
                version = upstream_version(channel, arch)
                status = "有更新" if version_key(version) > local_key else "无更新"
                print(f"{channel} / {arch}：{version}（{status}）", flush=True)
            except (OSError, HTTPException, ValueError) as exc:
                print(f"{channel} / {arch}：检查失败（{exc}）", file=sys.stderr)
                exit_code = 1
    return exit_code


if __name__ == "__main__":
    sys.exit(main())
