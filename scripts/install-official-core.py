#!/usr/bin/env python3
"""Install a verified CLIProxyAPI binary next to other installed releases."""

import argparse
import hashlib
import json
import os
import platform
import re
import shutil
import tarfile
import tempfile
from pathlib import Path
from urllib.request import Request, urlopen


REPOSITORY = "router-for-me/CLIProxyAPI"
SYSTEMS = {"Darwin": "darwin", "Linux": "linux"}
MACHINES = {
    "aarch64": "aarch64",
    "arm64": "aarch64",
    "amd64": "amd64",
    "x86_64": "amd64",
}


def fetch(url):
    request = Request(url, headers={"User-Agent": "AI-Gateway-release-installer"})
    return urlopen(request, timeout=45)


def stable_release(tag):
    selector = f"tags/{tag}" if tag else "latest"
    endpoint = f"https://api.github.com/repos/{REPOSITORY}/releases/{selector}"
    with fetch(endpoint) as source:
        release = json.load(source)
    version = release["tag_name"]
    if (
        not re.fullmatch(r"v[0-9]+\.[0-9]+\.[0-9]+", version)
        or release["draft"]
        or release["prerelease"]
        or (tag and tag != version)
    ):
        raise ValueError("Expected a stable CLIProxyAPI release")
    return release


def install_release(directory, tag):
    system = SYSTEMS.get(platform.system())
    machine = MACHINES.get(platform.machine())
    if not system or not machine:
        raise ValueError("This installer supports macOS and Linux on amd64 and arm64")
    release = stable_release(tag)
    version = release["tag_name"]
    filename = f"CLIProxyAPI_{version[1:]}_{system}_{machine}.tar.gz"
    asset = next((item for item in release["assets"] if item["name"] == filename), None)
    if asset is None:
        raise ValueError(f"Release {version} has no {filename} asset")
    digest = asset.get("digest") or ""
    if not re.fullmatch(r"sha256:[0-9a-f]{64}", digest):
        raise ValueError("GitHub did not publish a SHA-256 digest for this asset")

    destination = directory / version / f"{system}-{machine}"
    destination.mkdir(mode=0o700, parents=True, exist_ok=True)
    binary = destination / "cli-proxy-api"
    asset_url = f"https://github.com/{REPOSITORY}/releases/download/{version}/{filename}"
    with tempfile.TemporaryDirectory(prefix=".install-", dir=destination) as temp:
        archive = Path(temp) / filename
        hasher = hashlib.sha256()
        with fetch(asset_url) as source, archive.open("wb") as output:
            while chunk := source.read(1024 * 1024):
                hasher.update(chunk)
                output.write(chunk)
        actual = hasher.hexdigest()
        if f"sha256:{actual}" != digest:
            raise ValueError(f"SHA-256 verification failed for {filename}")

        candidate = Path(temp) / binary.name
        with tarfile.open(archive, "r:gz") as bundle:
            entry = bundle.getmember("cli-proxy-api")
            if not entry.isfile() or entry.size <= 0:
                raise ValueError("Missing executable in the verified archive")
            with bundle.extractfile(entry) as executable, candidate.open("xb") as output:
                shutil.copyfileobj(executable, output)
        candidate.chmod(0o700)
        os.replace(candidate, binary)
    return binary


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--directory", type=Path, help="Versioned binary directory")
    parser.add_argument("--latest-tag", action="store_true", help="Print the latest stable release tag")
    parser.add_argument("--tag", help="Stable release tag. Defaults to the latest stable release.")
    args = parser.parse_args()
    if args.tag and not re.fullmatch(r"v[0-9]+\.[0-9]+\.[0-9]+", args.tag):
        parser.error("--tag must be a stable release tag such as v8.1.15")
    if args.latest_tag and (args.directory or args.tag):
        parser.error("--latest-tag is a separate operation")
    if not args.latest_tag and not args.directory:
        parser.error("--directory is required when installing")
    try:
        if args.latest_tag:
            print(stable_release(None)["tag_name"])
        else:
            print(install_release(args.directory.resolve(), args.tag))
    except (ValueError, OSError, KeyError, tarfile.TarError) as error:
        parser.exit(1, f"CLIProxyAPI install failed: {error}\n")


if __name__ == "__main__":
    main()
