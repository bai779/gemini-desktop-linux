# SPDX-License-Identifier: MIT
import io
import json
import plistlib
import unittest
from contextlib import redirect_stderr, redirect_stdout
from unittest.mock import Mock, patch

import check_upstream


class CheckUpstreamTest(unittest.TestCase):
    def test_reports_newer_equal_older_and_failed_checks(self):
        def response_for(request, *, timeout):
            payload = json.loads(request.data)["request"]
            app, = payload["app"]
            platform = payload["os"]["platform"]
            arch = payload["os"]["arch"]
            self.assertEqual(app["version"], "0.0.0.0")
            self.assertEqual(payload["arch"], arch)
            self.assertEqual(app["appid"], {
                "win": "{533DD80C-942A-4464-B6A9-2E59428D784E}",
                "mac": "com.google.GeminiMacOS",
            }[platform])
            version = {
                ("win", "teamfood", "x64"): "1.24.10",
                ("win", "teamfood", "arm64"): "1.24.6.0",
                ("win", "dogfood", "x64"): "1.24.5",
                ("win", "dogfood", "arm64"): None,
                ("mac", "m1-prod", "arm64"): "1.150.3.1601",
                ("mac", "m1-teamfood", "arm64"): "1.126.0.959",
                ("mac", "m1-dogfood", "arm64"): "1.151.0.1600",
            }[platform, app["ap"], arch]
            check = {"status": "ok", "manifest": {"version": version}} if version else {"status": "noupdate"}
            body = {"response": {"app": [{
                "appid": app["appid"],
                "cohortname": app["ap"].removeprefix("m1-").capitalize(),
                "status": "ok",
                "updatecheck": check,
            }]}}
            return io.BytesIO(b")]}'\n" + json.dumps(body).encode())

        stdout = io.StringIO()
        stderr = io.StringIO()
        with (
            patch.object(check_upstream, "PKGBUILD") as pkgbuild,
            patch.object(check_upstream, "MAC_SNAPSHOTS") as snapshots,
            patch.object(check_upstream, "urlopen", side_effect=response_for),
            redirect_stdout(stdout),
            redirect_stderr(stderr),
        ):
            pkgbuild.read_text.return_value = "pkgver=1.24.6\npkgrel=11\n"
            snapshots.glob.return_value = [
                Mock(read_bytes=Mock(return_value=plistlib.dumps({"CFBundleVersion": version})))
                for version in ("1.150.3.1601", "1.9.0.999")
            ]
            self.assertEqual(check_upstream.main(), 1)

        self.assertIn("Windows / teamfood / x64：1.24.10（有更新）", stdout.getvalue())
        self.assertIn("Windows / teamfood / arm64：1.24.6.0（无更新）", stdout.getvalue())
        self.assertIn("Windows / dogfood / x64：1.24.5（无更新）", stdout.getvalue())
        self.assertIn("Windows / dogfood / arm64：检查失败", stderr.getvalue())
        self.assertIn("macOS / prod / arm64：1.150.3.1601（无更新）", stdout.getvalue())
        self.assertIn("macOS / teamfood / arm64：1.126.0.959（无更新）", stdout.getvalue())
        self.assertIn("macOS / dogfood / arm64：1.151.0.1600（有更新）", stdout.getvalue())
