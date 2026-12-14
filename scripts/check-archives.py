"""Verify the six Hive distributions produced by GoReleaser."""

import hashlib
import json
import tarfile
import zipfile
from pathlib import Path

root = Path(__file__).resolve().parents[1]
dist = root / "dist"
version = json.loads((dist / "metadata.json").read_text())["version"]
license_name = "Inter-LICENSE.txt"
license_text = (root / "web/static" / license_name).read_bytes()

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
            if sorted(archive.namelist()) != [license_name, "hive.exe", "hived.exe"]:
                raise SystemExit(f"{name}: unexpected contents {archive.namelist()}")
            bundled_license = archive.read(license_name)
    else:
        with tarfile.open(path, "r:gz") as archive:
            if sorted(archive.getnames()) != [license_name, "hive", "hived"]:
                raise SystemExit(f"{name}: unexpected contents {archive.getnames()}")
            bundled_license = archive.extractfile(license_name).read()
    if bundled_license != license_text:
        raise SystemExit(f"{name}: incorrect {license_name}")

if sorted((dist / "checksums.txt").read_text().splitlines()) != sorted(checksums):
    raise SystemExit("checksums.txt does not match the six release archives")
print("Verified all six Hive archives and their SHA-256 checksums.")
