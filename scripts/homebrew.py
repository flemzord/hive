"""Render the public CLI formula from a published, stable Hive release."""

import argparse
import json
import re
import subprocess
from pathlib import Path

parser = argparse.ArgumentParser(description=__doc__)
parser.add_argument("tag", help="Stable tag, such as v0.1.1")
parser.add_argument("output", type=Path, help="Path to Formula/hive.rb in the tap")
args = parser.parse_args()
if not re.fullmatch(r"v[0-9]+\.[0-9]+\.[0-9]+", args.tag):
    parser.error("Expected a stable vX.Y.Z tag")

release = json.loads(subprocess.check_output([
    "gh", "api", f"repos/flemzord/hive/releases/tags/{args.tag}",
]))
if release["tag_name"] != args.tag or release["draft"] or release["prerelease"]:
    parser.error("Expected a published stable release")

version = args.tag[1:]
formula = Path(__file__).with_name("hive.rb.in").read_text().replace("@VERSION@", version)
digests = {a["name"]: a["digest"] for a in release["assets"]}
for target in ("darwin_arm64", "darwin_amd64", "linux_arm64", "linux_amd64"):
    name = f"hive_{version}_{target}.tar.gz"
    digest = digests.get(name) or ""
    if not re.fullmatch(r"sha256:[0-9a-f]{64}", digest):
        parser.error(f"Missing SHA-256 digest for {name}")
    formula = formula.replace(f"@{target}@", digest.removeprefix("sha256:"))
args.output.write_text(formula)
