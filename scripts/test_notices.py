"""Regression tests for the files shipped with release binaries."""

import json
import tempfile
import unittest
from pathlib import Path
from unittest.mock import patch

import notices


class NoticesTest(unittest.TestCase):
    def setUp(self):
        temp = tempfile.TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        self.root = Path(temp.name)

    def test_nested_notices_and_no_source(self):
        nested = self.root / "subpackage"
        nested.mkdir()
        expected = ["COPYING", "LICENSE-3RD-PARTY.md", "NOTICE.txt", "PATENTS", "subpackage/LICENSE"]
        for name in [*expected, "license_test.go", "copyright_test.go"]:
            (self.root / name).write_text("example")
        files = notices.license_files(self.root, [nested, self.root])
        self.assertEqual(sorted(p.relative_to(self.root).as_posix() for p in files), expected)

    def test_nested_license_does_not_replace_missing_module_license(self):
        nested = self.root / "subpackage"
        nested.mkdir()
        (nested / "LICENSE").write_text("dependency")
        with self.assertRaisesRegex(SystemExit, "Missing license"):
            notices.license_files(self.root, [self.root, nested])

    def test_generated_helpers_are_included_even_as_dev_dependencies(self):
        web = self.root / "web"
        packages = {"node_modules/unbundled-test-tool": {"dev": True}}
        for name in ("vite", "esbuild", "@babel/helpers"):
            path = f"node_modules/{name}"
            packages[path] = {"dev": True, "version": "1"}
            base = web / path
            base.mkdir(parents=True)
            (base / "package.json").write_text(json.dumps({"name": name, "version": "1"}))
            (base / "LICENSE").write_text("example")
        (web / "package-lock.json").write_text(json.dumps({"packages": packages}))
        with patch.object(notices, "ROOT", self.root):
            names = [name for name, _, _ in notices.web_packages()]
        self.assertEqual(names, ["@babel/helpers 1", "esbuild 1", "vite 1"])

    def test_source_attribution_precedes_mit_terms(self):
        path = self.root / "LICENSE"
        path.write_text("MIT terms")
        (self.root / "device.go").write_text("/*\n * Copyright Example\n */\npackage device\n")
        packages = [("github.com/tailscale/wireguard-go v1", self.root, [path])]
        with patch.object(notices, "go_packages", return_value=packages), \
                patch.object(notices, "web_packages", return_value=[]):
            self.assertIn(b"Copyright Example\n\nMIT terms", notices.notices())

    def test_empty_license(self):
        path = self.root / "LICENSE"
        path.touch()
        packages = [("module v1.0", self.root, [path])]
        with patch.object(notices, "go_packages", return_value=packages), \
                patch.object(notices, "web_packages", return_value=[]), \
                self.assertRaisesRegex(SystemExit, "Empty notice"):
            notices.notices()


if __name__ == "__main__":
    unittest.main()
