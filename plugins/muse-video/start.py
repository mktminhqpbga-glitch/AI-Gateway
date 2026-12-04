"""Install this worker's private dependencies and run it next to AI-Gateway."""

import argparse
import fcntl
import os
from pathlib import Path
import shutil
import subprocess
import sys


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("config", type=Path, help="Path to the active AI-Gateway config.yaml")
    parser.add_argument("--chromium", type=Path, help="Use an installed Chromium or Chrome executable")
    parser.add_argument("--managed", action="store_true", help="Run as an AI-Gateway-managed worker")
    args = parser.parse_args()
    config = args.config.resolve()
    if not config.is_file():
        parser.error("AI-Gateway config file not found")
    if sys.version_info < (3, 10):
        parser.error("Muse Video requires Python 3.10 or later")

    os.umask(0o077)
    if args.managed:
        os.setsid()
    source = Path(__file__).resolve().parent
    state = config.parent / "muse-video"
    state.mkdir(mode=0o700, exist_ok=True)
    environment = state / "venv"
    python = environment / "bin" / "python"
    manifest = source / "requirements.txt"
    installed = environment / "muse-requirements.txt"
    chromium = str(args.chromium.resolve()) if args.chromium else shutil.which("chromium")
    if not chromium and args.managed and sys.platform == "darwin":
        for applications in (Path("/Applications"), Path.home() / "Applications"):
            for browser in ("Google Chrome", "Chromium"):
                executable = applications / f"{browser}.app" / "Contents" / "MacOS" / browser
                if os.access(executable, os.X_OK):
                    chromium = str(executable)
                    break
            if chromium:
                break
    if chromium and not os.access(chromium, os.X_OK):
        parser.error("The Chromium executable is not runnable")

    with (state / "setup.lock").open("a") as lock:
        fcntl.flock(lock, fcntl.LOCK_EX)
        if not python.is_file():
            subprocess.run([sys.executable, "-m", "venv", environment], check=True)
        if not installed.is_file() or installed.read_bytes() != manifest.read_bytes():
            subprocess.run([python, "-m", "pip", "install", "-r", manifest], check=True)
            shutil.copyfile(manifest, installed)
        if not chromium:
            subprocess.run([python, "-m", "playwright", "install", "chromium"], check=True)

    command = [str(python), "-B", str(source / "worker.py"), "--gateway-config", str(config)]
    if args.managed:
        command.append("--managed")
    if chromium:
        command.extend(["--chromium", chromium])
    print("Starting Muse Video worker. Open OAuth → Add Muse Video account in AI-Gateway.", flush=True)
    os.execv(python, command)


if __name__ == "__main__":
    main()
