"""Collect upstream license texts for Hive's six release targets."""

import json
import os
import re
import subprocess
from collections import defaultdict
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
OUTPUT = ROOT / "bin/THIRD-PARTY-NOTICES.txt"
# Keep the release targets and tags in sync with .goreleaser.yaml.
TARGETS = [(os_name, arch) for os_name in ("darwin", "linux", "windows") for arch in ("amd64", "arm64")]
# These development tools emit code into the shipped JavaScript, including
# Vite's modulepreload polyfill and the Babel regenerator runtime.
WEB_HELPERS = {
    "@babel/helpers", "@babel/runtime", "babel-plugin-jsx-dom-expressions",
    "babel-preset-solid", "esbuild", "rollup", "vite",
}
LICENSE = re.compile(r"(?:licen[cs]e|copying)(?:[-_][a-z0-9_-]+)?(?:\.md|\.txt)?", re.I)
EXTRA = re.compile(r"(?:notice|patents|copyright)(?:\.md|\.txt)?", re.I)


def license_files(base, directories, fallback=None):
    """Include nested notices along imported package paths, without unrelated examples."""
    files = set()
    for directory in directories:
        for path in directory.iterdir():
            if path.is_file() and (LICENSE.fullmatch(path.name) or EXTRA.fullmatch(path.name)):
                files.add(path)
    if not any(path.parent == base and LICENSE.fullmatch(path.name) for path in files):
        if fallback is None or not fallback.is_file():
            raise SystemExit(f"Missing license in {base}")
        files.add(fallback)
    return sorted(files)


def go_packages():
    env = json.loads(subprocess.check_output(["go", "env", "-json", "GOROOT", "GOVERSION"], cwd=ROOT))
    goroot = Path(env["GOROOT"])
    # Tab separation preserves spaces in local module cache paths.
    template = (
        "{{if .Standard}}Go\t{{.Dir}}"
        "{{else if not .Module.Main}}{{.Module.Path}} {{.Module.Version}}\t{{.Module.Dir}}\t{{.Dir}}{{end}}"
    )
    packages = defaultdict(set)
    for system, arch in TARGETS:
        for cmd, tags in (("hive", ""), ("hived", "ts_omit_logtail,ts_omit_netlog")):
            rows = subprocess.check_output(
                ["go", "list", "-mod=readonly", "-deps", f"-tags={tags}", "-f", template, f"./cmd/{cmd}"],
                cwd=ROOT, text=True, env=dict(os.environ, CGO_ENABLED="0", GOOS=system, GOARCH=arch),
            )
            for row in rows.splitlines():
                if row.startswith("Go\t"):
                    name, base, directory = env["GOVERSION"], goroot, Path(row.split("\t")[1])
                else:
                    name, module, source = row.split("\t")
                    base, directory = Path(module), Path(source)
                # Include package ancestors up to the module root, never the local cache.
                paths = packages[name, base]
                paths.add(directory)
                paths.update(base / parent for parent in directory.relative_to(base).parents)
    for (name, base), directories in sorted(packages.items()):
        # Nix strips GOROOT/LICENSE. Go vendors an identical Go Authors license.
        fallback = base / "src/vendor/golang.org/x/sys/LICENSE" if base == goroot else None
        yield name, base, license_files(base, directories, fallback)


def web_packages():
    web = ROOT / "web"
    lock = json.loads((web / "package-lock.json").read_text())
    for path, spec in sorted(lock["packages"].items()):
        if not path or (spec.get("dev") and path.rsplit("node_modules/", 1)[-1] not in WEB_HELPERS):
            continue
        base = web / path
        package = json.loads((base / "package.json").read_text())
        name = package["name"]
        if package["version"] != spec["version"]:
            raise SystemExit(f"Unexpected installed version of {name}. Run npm --prefix web ci.")
        if name == "@fontsource-variable/inter":
            if (base / "LICENSE").read_bytes() != (web / "static/Inter-LICENSE.txt").read_bytes():
                raise SystemExit("Update web/static/Inter-LICENSE.txt to match the bundled font")
            continue
        yield f"{name} {spec['version']}", base, license_files(base, [base])


def source_copyrights(base):
    """WireGuard and Wintun keep their MIT attributions in Go source headers."""
    lines = set()
    for path in base.rglob("*.go"):
        if path.name.endswith("_test.go"):
            continue
        with path.open(encoding="utf-8") as source:
            for line in source:
                if line.startswith("package "):
                    break
                header = line.lstrip(" /*").strip()
                if header.startswith("Copyright "):
                    lines.add(header)
    if not lines:
        raise SystemExit(f"Missing source copyright in {base}")
    return "\n".join(sorted(lines))


def notices():
    sections = [
        "Hive third-party notices",
        "This file covers the Go dependencies across all release platforms and the "
        "production dependencies and generated helpers of the embedded web app. "
        "See Inter-LICENSE.txt for the font.",
    ]
    sections.append((ROOT / "web/src/providers/LICENSE.txt").read_text(encoding="utf-8").strip())
    for name, base, files in (*go_packages(), *web_packages()):
        for path in files:
            text = path.read_text(encoding="utf-8").strip()
            if not text:
                raise SystemExit(f"Empty notice in {path}")
            if path == base / "LICENSE" and name.split()[0] in {
                "github.com/tailscale/wireguard-go", "golang.zx2c4.com/wintun",
            }:
                text = source_copyrights(base) + "\n\n" + text
            sections.extend((f"=== {name} / {path.relative_to(base).as_posix()} ===", text))
    return ("\n\n".join(sections) + "\n").encode()


if __name__ == "__main__":
    OUTPUT.parent.mkdir(parents=True, exist_ok=True)
    OUTPUT.write_bytes(notices())
    print(f"Wrote {OUTPUT.name}")
