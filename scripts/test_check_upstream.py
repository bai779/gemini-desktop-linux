# SPDX-License-Identifier: MIT
import io
import json
import unittest
from contextlib import redirect_stderr, redirect_stdout
from unittest.mock import patch

import check_upstream


class CheckUpstreamTest(unittest.TestCase):
    def test_reports_newer_equal_older_and_failed_checks(self):
        def response_for(request, *, timeout):
            payload = json.loads(request.data)["request"]
            app, = payload["app"]
            arch = payload["os"]["arch"]
            self.assertEqual(app["version"], "0.0.0.0")
            self.assertEqual(payload["arch"], arch)
            version = {
                ("teamfood", "x64"): "1.24.10",
                ("teamfood", "arm64"): "1.24.6.0",
                ("dogfood", "x64"): "1.24.5",
                ("dogfood", "arm64"): None,
            }[app["ap"], arch]
            check = {"status": "ok", "manifest": {"version": version}} if version else {"status": "noupdate"}
            body = {"response": {"app": [{
                "appid": app["appid"],
                "cohortname": app["ap"],
                "status": "ok",
                "updatecheck": check,
            }]}}
            return io.BytesIO(b")]}'\n" + json.dumps(body).encode())

        stdout = io.StringIO()
        stderr = io.StringIO()
        with (
            patch.object(check_upstream, "PKGBUILD") as pkgbuild,
            patch.object(check_upstream, "urlopen", side_effect=response_for),
            redirect_stdout(stdout),
            redirect_stderr(stderr),
        ):
            pkgbuild.read_text.return_value = "pkgver=1.24.6\npkgrel=11\n"
            self.assertEqual(check_upstream.main(), 1)

        self.assertIn("teamfood / x64：1.24.10（有更新）", stdout.getvalue())
        self.assertIn("teamfood / arm64：1.24.6.0（无更新）", stdout.getvalue())
        self.assertIn("dogfood / x64：1.24.5（无更新）", stdout.getvalue())
        self.assertIn("dogfood / arm64：检查失败", stderr.getvalue())
