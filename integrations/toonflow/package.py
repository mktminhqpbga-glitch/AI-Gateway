"""Package both Toonflow connection modes from one Git commit."""

import argparse
from pathlib import Path
import subprocess
from tempfile import TemporaryDirectory
from zipfile import ZIP_DEFLATED, ZipFile


REPO = Path(__file__).resolve().parents[2]
SOURCE = "https://github.com/mktminhqpbga-glitch/AI-Gateway/commit"
TOONFLOW = "integrations/toonflow"
COMMON_FILES = {
    "aiGateway.ts": f"{TOONFLOW}/aiGateway.ts",
    "README.md": f"{TOONFLOW}/README.md",
    "LICENSE": "LICENSE",
    **{
        f"muse-video/{name}": f"plugins/muse-video/{name}"
        for name in ("worker.py", "browser.py", "browser_proxy.py", "start.py", "requirements.txt", "README.md", "LICENSE.mac2API")
    },
}


def git(*args):
    return subprocess.check_output(["git", "-C", str(REPO), *args])


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--ref", default="HEAD", help="Git commit or ref to package")
    parser.add_argument("--output-dir", type=Path, default=Path.cwd(), help="directory for the two ZIPs")
    args = parser.parse_args()

    commit = git("rev-parse", "--verify", "--end-of-options", f"{args.ref}^{{commit}}").decode().strip()
    files = {name: git("show", f"{commit}:{path}") for name, path in COMMON_FILES.items()}
    proxy_config = git("show", f"{commit}:{TOONFLOW}/Caddyfile")
    args.output_dir.mkdir(parents=True, exist_ok=True)

    with TemporaryDirectory(dir=args.output_dir) as staging:
        drafts = []
        for mode in ("local", "proxy"):
            draft = Path(staging) / f"ai-gateway-toonflow-{commit[:12]}-{mode}.zip"
            with ZipFile(draft, mode="w", compression=ZIP_DEFLATED) as archive:
                archive.writestr("SOURCE.txt", f"{SOURCE}/{commit}\nChế độ {mode}\n")
                for name, content in files.items():
                    archive.writestr(name, content)
                if mode == "proxy":
                    archive.writestr("Caddyfile", proxy_config)
            drafts.append(draft)
        for draft in drafts:
            target = args.output_dir / draft.name
            draft.replace(target)
            print(target)


if __name__ == "__main__":
    main()
