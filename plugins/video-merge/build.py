"""Pack the offline editor as a CLIProxyAPI C ABI plugin."""

import argparse
import base64
import gzip
import json
import os
from pathlib import Path
import platform
import shlex
import subprocess
from tempfile import TemporaryDirectory

ROOT = Path(__file__).resolve().parent
PLUGIN_ID = "video-merge"
CORE = ROOT / "node_modules/@ffmpeg/core/dist/esm"
CONTENT_POLICY = (
    "default-src 'none'; script-src 'self' 'wasm-unsafe-eval'; "
    "worker-src 'self'; style-src 'self'; connect-src 'self'; "
    "media-src blob:; base-uri 'none'; form-action 'none'"
)
ASSETS = [
    ("index.html", ROOT / "web", "text/html; charset=utf-8"),
    ("style.css", ROOT / "web", "text/css; charset=utf-8"),
    ("app.js", ROOT / "web", "text/javascript; charset=utf-8"),
    ("merge-worker.js", ROOT / "web", "text/javascript; charset=utf-8"),
    ("ffmpeg-core.js", CORE, "text/javascript; charset=utf-8"),
    ("ffmpeg-core.wasm", CORE, "application/wasm"),
]


def envelope(result):
    return json.dumps({"ok": True, "result": result}, ensure_ascii=True, separators=(",", ":"))


def literal(handle, label, value):
    handle.write(f"static const char {label}[] =\n")
    # Keep C source lines short while letting the compiler lay out one string.
    for index in range(0, len(value), 4096):
        handle.write(json.dumps(value[index:index + 4096]) + "\n")
    handle.write(";\n")


def generate_header(path, version):
    resources = []
    with path.open("w", encoding="utf-8") as handle:
        literal(handle, "registration", envelope({
            "schema_version": 1,
            "metadata": {
                "Name": "Ghép video",
                "Version": version,
                "Author": "AI-Gateway",
                "GitHubRepository": "https://github.com/mktminhqpbga-glitch/AI-Gateway",
            },
            "capabilities": {"management_api": True},
        }))
        for index, (name, folder, content_type) in enumerate(ASSETS):
            resource = {"Path": "/" + name}
            if name == "index.html":
                resource.update(Menu="Ghép video", Description="Sắp xếp clip và tải video MP4")
            resources.append(resource)

            data = (folder / name).read_bytes()
            headers = {
                "Content-Type": [content_type],
                "Content-Security-Policy": [CONTENT_POLICY],
                "Cache-Control": ["no-cache"],
                "X-Content-Type-Options": ["nosniff"],
                "Referrer-Policy": ["no-referrer"],
            }
            if name.endswith(".wasm"):
                data = gzip.compress(data, compresslevel=6, mtime=0)
                headers["Content-Encoding"] = ["gzip"]
            literal(handle, f"asset_{index}", envelope({
                "StatusCode": 200,
                "Headers": headers,
                "Body": base64.b64encode(data).decode("ascii"),
            }))

        literal(handle, "resource_registration", envelope({"resources": resources}))
        handle.write("static const asset assets[] = {\n")
        for index, (name, _, _) in enumerate(ASSETS):
            match = f'"Path":"/v0/resource/plugins/{PLUGIN_ID}/{name}"'
            handle.write(f"  {{{json.dumps(match)}, asset_{index}, sizeof(asset_{index}) - 1}},\n")
        handle.write("};\n")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--output-dir", type=Path, default=ROOT / "dist")
    parser.add_argument("--platform", choices=["darwin", "linux", "windows"])
    args = parser.parse_args()
    target = args.platform or platform.system().lower()
    extension = {"darwin": "dylib", "linux": "so", "windows": "dll"}.get(target)
    if extension is None:
        parser.error("unsupported platform")

    if not (CORE / "ffmpeg-core.wasm").exists():
        parser.error("install the locked plugin dependencies first with bun install --frozen-lockfile")

    version = json.loads((ROOT / "package.json").read_text())["version"]
    args.output_dir.mkdir(parents=True, exist_ok=True)
    destination = (args.output_dir / f"{PLUGIN_ID}-v{version}.{extension}").resolve()
    compiler = shlex.split(os.environ.get("CC") or "cc")
    flags = ["-O2", "-std=c11", "-Wall", "-Wextra", "-fvisibility=hidden"]
    flags += ["-dynamiclib", "-mmacosx-version-min=13.0"] if target == "darwin" else ["-shared"]
    if target == "linux":
        flags.append("-fPIC")

    with TemporaryDirectory() as directory:
        generate_header(Path(directory) / "assets.h", version)
        # Build next to the final file so a failed or interrupted build leaves the old plugin intact.
        with TemporaryDirectory(dir=destination.parent) as output:
            candidate = Path(output) / destination.name
            subprocess.run([
                *compiler, *flags, "-I", directory, str(ROOT / "plugin.c"), "-o", str(candidate),
            ], check=True)
            candidate.replace(destination)
    print(destination)


if __name__ == "__main__":
    main()
