#!/usr/bin/env python3
"""Print a Go executable that satisfies the version declared in go.mod."""

import argparse
from functools import partial
import hashlib
import json
import os
from pathlib import Path
import platform
import re
import shutil
import subprocess
import tarfile
import tempfile


VERSION = r"\d+\.\d+\.\d+"
DOWNLOADS = "https://go.dev/dl/"
SYSTEMS = {"Darwin": "darwin", "Linux": "linux"}
MACHINES = {"arm64": "arm64", "aarch64": "arm64", "x86_64": "amd64", "AMD64": "amd64"}


def version_tuple(version):
    return tuple(map(int, version.split(".")))


def required_version(manifest):
    match = re.search(rf"(?m)^go\s+({VERSION})\s*$", manifest.read_text(encoding="utf-8"))
    if not match:
        raise ValueError("Expected a stable Go version in go.mod, such as 1.26.11")
    return match.group(1)


def usable_go(path, required):
    if not path or not os.access(path, os.X_OK):
        return False
    try:
        result = subprocess.run(
            [path, "version"], capture_output=True, text=True, timeout=10,
            env={**os.environ, "GOTOOLCHAIN": "local"},
        )
    except (OSError, subprocess.TimeoutExpired):
        return False
    match = re.match(rf"^go version go({VERSION})\s", result.stdout)
    return result.returncode == 0 and bool(match and version_tuple(match.group(1)) >= required)


def download(url, destination):
    subprocess.run(
        ["curl", "-fLsS", "--proto", "=https", "--proto-redir", "=https",
         "--connect-timeout", "15", "--max-time", "180", "--retry", "2", "-o", destination, url],
        check=True, stdout=subprocess.DEVNULL,
    )


def install_release(tools, version):
    import fcntl

    system = SYSTEMS.get(platform.system())
    machine = MACHINES.get(platform.machine())
    if not system or not machine:
        raise ValueError("Automatic Go installation supports macOS and Linux on arm64 and amd64")
    destination = tools / f"go-{version}"
    binary = destination / "go" / "bin" / "go"
    tools.mkdir(mode=0o700, parents=True, exist_ok=True)
    with (tools / f".go-{version}.lock").open("ab") as lock:
        fcntl.flock(lock, fcntl.LOCK_EX)
        if usable_go(binary, version_tuple(version)):
            return binary
        if destination.exists():
            raise ValueError(f"Existing Go installation is unusable: {destination}")

        filename = f"go{version}.{system}-{machine}.tar.gz"
        with tempfile.TemporaryDirectory(prefix=".install-go-", dir=tools) as directory:
            temp = Path(directory)
            metadata = temp / "releases.json"
            download(DOWNLOADS + "?mode=json&include=all", metadata)
            releases = json.loads(metadata.read_bytes())
            release = next((r for r in releases if r["version"] == f"go{version}" and r["stable"]), None)
            files = release["files"] if release else []
            asset = next((f for f in files if f["filename"] == filename and f["kind"] == "archive"), None)
            expected = asset.get("sha256", "") if asset else ""
            if not re.fullmatch(r"[0-9a-f]{64}", expected):
                raise ValueError(f"The official Go catalog has no checksum for {filename}")

            archive = temp / filename
            download(DOWNLOADS + filename, archive)
            digest = hashlib.sha256()
            with archive.open("rb") as content:
                for chunk in iter(partial(content.read, 1024 * 1024), b""):
                    digest.update(chunk)
            if digest.hexdigest() != expected:
                raise ValueError(f"SHA-256 verification failed for {filename}")

            payload = temp / "payload"
            payload.mkdir()
            with tarfile.open(archive, "r:gz") as bundle:
                bundle.extractall(payload, filter="data")
            if not usable_go(payload / "go" / "bin" / "go", version_tuple(version)):
                raise ValueError(f"The Go executable in {filename} could not run")
            payload.rename(destination)
    return binary


def ensure_go(manifest, tools):
    version = required_version(manifest)
    minimum = version_tuple(version)
    candidates = [shutil.which("go"), "/usr/local/go/bin/go", "/opt/homebrew/bin/go", "/usr/local/bin/go"]
    candidates.extend(tools.glob("go-*/go/bin/go"))
    for candidate in candidates:
        if usable_go(candidate, minimum):
            return Path(candidate).resolve()
    return install_release(tools, version)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("manifest", type=Path)
    parser.add_argument("tools", type=Path)
    args = parser.parse_args()
    try:
        print(ensure_go(args.manifest, args.tools.resolve()))
    except (OSError, ValueError, KeyError, subprocess.SubprocessError, tarfile.TarError) as error:
        parser.exit(1, f"Go setup failed: {error}\n")


if __name__ == "__main__":
    main()
