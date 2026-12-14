"""Verify the six Hive distributions produced by GoReleaser."""

import hashlib
import json
import tarfile
import zipfile
from pathlib import Path

from notices import notices

root = Path(__file__).resolve().parents[1]
dist = root / "dist"
version = json.loads((dist / "metadata.json").read_text())["version"]
documents = {
    "LICENSE": (root / "LICENSE").read_bytes(),
    "Inter-LICENSE.txt": (root / "web/static/Inter-LICENSE.txt").read_bytes(),
    "THIRD-PARTY-NOTICES.txt": notices(),
}

archives = {
    f"hive_{version}_{system}_{arch}.{extension}"
    for system, extension in [("linux", "tar.gz"), ("darwin", "tar.gz"), ("windows", "zip")]
    for arch in ["amd64", "arm64"]
}
actual = {p.name for p in dist.iterdir() if p.name.endswith((".tar.gz", ".zip"))}
if actual != archives:
    raise SystemExit(f"Missing archives: {archives - actual}. Unexpected archives: {actual - archives}")

checksums = []
for name in sorted(archives):
    path = dist / name
    with path.open("rb") as file:
        digest = hashlib.file_digest(file, "sha256").hexdigest()
    checksums.append(f"{digest}  {name}")

    if path.suffix == ".zip":
        with zipfile.ZipFile(path) as archive:
            if sorted(archive.namelist()) != sorted([*documents, "hive.exe", "hived.exe"]):
                raise SystemExit(f"{name}: unexpected contents {archive.namelist()}")
            bundled = {key: archive.read(key) for key in documents}
    else:
        with tarfile.open(path, "r:gz") as archive:
            if sorted(archive.getnames()) != sorted([*documents, "hive", "hived"]):
                raise SystemExit(f"{name}: unexpected contents {archive.getnames()}")
            bundled = {key: archive.extractfile(key).read() for key in documents}
    for key, expected in documents.items():
        if bundled[key] != expected:
            raise SystemExit(f"{name}: incorrect {key}")

if sorted((dist / "checksums.txt").read_text().splitlines()) != sorted(checksums):
    raise SystemExit("checksums.txt does not match the six release archives")
print("Verified all six Hive archives and their SHA-256 checksums.")
