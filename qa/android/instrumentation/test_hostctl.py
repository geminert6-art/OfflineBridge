#!/usr/bin/env python3
"""Host helper regression only: fake opener, no emulator, no sockets."""
import importlib.util
import json
import os
import pathlib
import tempfile
import unittest
from unittest.mock import patch


class HostHelperTest(unittest.TestCase):
    def test_named_profile_action(self):
        with tempfile.TemporaryDirectory(prefix="ob-hostctl-test-") as folder:
            run = pathlib.Path(folder)
            (run / ".offlinebridge-qa").touch()
            (run / "ready.json").write_text(json.dumps({
                "url": "http://127.0.0.1:1/?open=disposable-fixture"
            }))
            with patch.dict(os.environ, {"OB_HOST_RUN": str(run)}):
                spec = importlib.util.spec_from_file_location(
                    "hostctl_test_fixture", pathlib.Path(__file__).with_name("hostctl.py"))
                module = importlib.util.module_from_spec(spec)
                spec.loader.exec_module(module)
                outer = self

                class Response:
                    def read(self):
                        return b'{"ok":true}'

                class FakeOpener:
                    def open(self, request, timeout):
                        outer.assertEqual(request.full_url, "http://127.0.0.1:1/api/action")
                        outer.assertEqual(json.loads(request.data), {
                            "action": "addProfile", "name": "Synthetic folder", "peerId": "fixture"
                        })
                        return Response()

                module.opener = FakeOpener()
                self.assertEqual(module.action("addProfile", name="Synthetic folder", peerId="fixture"),
                                 {"ok": True})


if __name__ == "__main__":
    unittest.main()
