"""Check both download paths without publishing a release or using credentials."""

import unittest
from unittest.mock import patch

import homebrew


class HomebrewTest(unittest.TestCase):
    def setUp(self):
        self.targets = ("darwin_arm64", "darwin_amd64", "linux_arm64", "linux_amd64")
        self.release = {
            "tag_name": "v1.2.3",
            "draft": False,
            "prerelease": False,
            "assets": [
                {"name": f"hive_1.2.3_{target}.tar.gz", "digest": "sha256:" + str(i) * 64}
                for i, target in enumerate(self.targets)
            ],
        }
        self.responses = {
            "": {"visibility": "public"},
            "/releases/tags/v1.2.3": self.release,
            "/contents?ref=v1.2.3": [{"name": "LICENSE"}],
        }
        github = patch.object(homebrew, "github", side_effect=self.responses.__getitem__)
        github.start()
        self.addCleanup(github.stop)

    def test_public(self):
        formula = homebrew.render("v1.2.3")
        self.assertNotIn("@", formula)
        self.assertNotIn("PrivateRelease", formula)
        self.assertNotIn('"gh"', formula)
        self.assertIn('license "Apache-2.0"', formula)
        self.assertIn('prefix.install "LICENSE", "THIRD-PARTY-NOTICES.txt", "Inter-LICENSE.txt"', formula)
        self.assertIn('bin.install "hive"', formula)
        self.assertNotIn("hived", formula)
        for i, target in enumerate(self.targets):
            self.assertIn(f'_{target}.tar.gz"\n      sha256 "{str(i) * 64}"', formula)

    def test_private(self):
        self.responses[""]["visibility"] = "private"
        formula = homebrew.render("v1.2.3")
        self.assertIn("class PrivateRelease", formula)
        self.assertEqual(formula.count("using: PrivateRelease"), 4)
        self.assertIn('license "Apache-2.0"', formula)

    def test_older_release(self):
        self.responses["/contents?ref=v1.2.3"] = [{"name": "README.md"}]
        formula = homebrew.render("v1.2.3")
        self.assertNotIn("Apache-2.0", formula)
        self.assertNotIn("prefix.install", formula)

    def test_missing_digest(self):
        self.release["assets"][0]["digest"] = None
        with self.assertRaisesRegex(ValueError, "Missing SHA-256 digest"):
            homebrew.render("v1.2.3")

    def test_prerelease(self):
        self.release["prerelease"] = True
        with self.assertRaisesRegex(ValueError, "stable release"):
            homebrew.render("v1.2.3")


if __name__ == "__main__":
    unittest.main()
