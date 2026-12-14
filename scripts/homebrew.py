"""Render the Homebrew CLI formula for a published stable Hive release."""

import argparse
import json
import re
import subprocess
from pathlib import Path


def github(path):
    return json.loads(subprocess.check_output(["gh", "api", f"repos/flemzord/hive{path}"]))


def render(tag):
    if not re.fullmatch(r"v[0-9]+\.[0-9]+\.[0-9]+", tag):
        raise ValueError("Expected a stable vX.Y.Z tag")

    release = github(f"/releases/tags/{tag}")
    if release["tag_name"] != tag or release["draft"] or release["prerelease"]:
        raise ValueError("Expected a published stable release")

    version = tag[1:]
    formula = Path(__file__).with_name("hive.rb.in").read_text().replace("@VERSION@", version)
    digests = {a["name"]: a["digest"] for a in release["assets"]}
    for target in ("darwin_arm64", "darwin_amd64", "linux_arm64", "linux_amd64"):
        name = f"hive_{version}_{target}.tar.gz"
        digest = digests.get(name) or ""
        if not re.fullmatch(r"sha256:[0-9a-f]{64}", digest):
            raise ValueError(f"Missing SHA-256 digest for {name}")
        formula = formula.replace(f"@{target}@", digest.removeprefix("sha256:"))

    # Keep authenticated downloads until the repository is public.
    private = github("")["visibility"] != "public"
    strategy = Path(__file__).with_name("hive-private.rb.in").read_text() if private else ""
    formula = formula.replace("@PRIVATE_RELEASE@\n", strategy + "\n" if private else "")
    formula = formula.replace("@STRATEGY@", ", using: PrivateRelease" if private else "")

    # Older tags predate Apache licensing and do not bundle the notices.
    licensed = any(entry["name"] == "LICENSE" for entry in github(f"/contents?ref={tag}"))
    formula = formula.replace("@LICENSE@\n", '  license "Apache-2.0"\n' if licensed else "")
    notices = '    prefix.install "LICENSE", "THIRD-PARTY-NOTICES.txt", "Inter-LICENSE.txt"\n'
    return formula.replace("@NOTICES@\n", notices if licensed else "")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("tag", help="Stable tag, such as v0.1.2")
    parser.add_argument("output", type=Path, help="Path to Formula/hive.rb in the tap")
    args = parser.parse_args()
    try:
        args.output.write_text(render(args.tag))
    except ValueError as error:
        parser.error(str(error))


if __name__ == "__main__":
    main()
