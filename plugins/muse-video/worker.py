"""Loopback worker for AI-Gateway Muse Web video jobs."""

import argparse
import asyncio
import base64
import binascii
from contextlib import ExitStack, contextmanager
import errno
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
import hmac
import json
import os
from pathlib import Path
import re
import secrets
import shutil
import sqlite3
import stat
import sys
import tempfile
import threading
from urllib.parse import unquote, urlsplit

import yaml

from browser import IMAGE_EXTENSIONS, MuseJobBrowser, MuseSessionError, check_profile, sign_in, valid_thread_id
from browser_proxy import HTTPProxyRelay

JOB_ID = re.compile(r"^[0-9a-f]{32}$")
MAX_REFERENCE_BYTES = 20_000_000
MAX_REQUEST = 27_000_000
DEFAULT_PORT = 8765


def local_plugin_token(state):
    path = state / "plugin.token"
    try:
        descriptor = os.open(path, os.O_RDONLY | os.O_NOFOLLOW | os.O_NONBLOCK)
    except FileNotFoundError:
        token = secrets.token_hex(32)
        descriptor = os.open(path, os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o600)
        with os.fdopen(descriptor, "w", encoding="ascii") as output:
            output.write(token + "\n")
        return token

    with os.fdopen(descriptor, "rb") as source:
        info = os.fstat(source.fileno())
        if not stat.S_ISREG(info.st_mode) or info.st_mode & 0o077 or info.st_size > 65:
            raise ValueError("Muse plugin token must be a private, regular file")
        token = source.read(65).strip()
    if not re.fullmatch(rb"[0-9a-f]{64}", token):
        raise ValueError("Invalid Muse plugin token file")
    return token.decode("ascii")


def open_worker_listener(handler, port, managed, port_path):
    if managed:
        try:
            descriptor = os.open(port_path, os.O_RDONLY | os.O_NOFOLLOW | os.O_NONBLOCK)
            with os.fdopen(descriptor, encoding="ascii") as saved_port:
                info = os.fstat(saved_port.fileno())
                previous = 0
                if stat.S_ISREG(info.st_mode) and not info.st_mode & 0o077 and info.st_size <= 6:
                    previous = int(saved_port.read(7).strip())
            if 0 < previous <= 65535:
                port = previous
        except (OSError, ValueError):
            pass
    try:
        server = ThreadingHTTPServer(("127.0.0.1", port), handler)
    except OSError as error:
        if not managed or error.errno != errno.EADDRINUSE:
            raise
        server = ThreadingHTTPServer(("127.0.0.1", 0), handler)
    # Publish the actual port for both managed and manually started workers.
    # Otherwise Gateway may try to launch a second worker while the first one
    # still holds worker.lock (e.g. a manual worker bound to port 8766).
    temporary = None
    try:
        with tempfile.NamedTemporaryFile(mode="w", dir=port_path.parent, delete=False) as temp:
            temporary = Path(temp.name)
            temp.write(f"{server.server_port}\n")
        temporary.replace(port_path)
    except OSError:
        server.server_close()
        raise
    finally:
        if temporary is not None:
            temporary.unlink(missing_ok=True)
    return server


def load_browser_proxy(gateway_config):
    raw = os.environ.get("MUSE_VIDEO_BROWSER_PROXY")
    username = password = None
    if raw is not None:
        username = os.getenv("MUSE_VIDEO_PROXY_USER")
        password = os.getenv("MUSE_VIDEO_PROXY_PASSWORD")
    elif gateway_config is not None:
        try:
            config = yaml.safe_load(gateway_config.read_text(encoding="utf-8"))
            raw = config.get("requests", {}).get("proxy-url", "")
        except (OSError, AttributeError, UnicodeError, yaml.YAMLError):
            raise ValueError("Cannot read requests.proxy-url from the AI-Gateway config") from None

    if raw is None:
        return None
    if not isinstance(raw, str):
        raise ValueError("Muse browser proxy must be a URL")
    raw = raw.strip()
    if raw.lower() in ("", "direct", "none"):
        return None

    # Separate credentials from the proxy origin, as mac2API does.
    try:
        proxy = urlsplit(raw if "://" in raw else "http://" + raw)
        scheme = "socks5" if proxy.scheme == "socks5h" else proxy.scheme
        port = proxy.port
        if (scheme not in ("http", "https", "socks5") or not proxy.hostname
                or port == 0 or proxy.path not in ("", "/") or proxy.query or proxy.fragment
                or any(c.isspace() for c in raw)):
            raise ValueError
        host = proxy.netloc.rsplit("@", 1)[-1]
        username = username or unquote(proxy.username or "", errors="strict")
        password = password or unquote(proxy.password or "", errors="strict")
    except (ValueError, UnicodeError):
        raise ValueError("Invalid Muse browser proxy URL") from None
    result = {"server": f"{scheme}://{host}"}
    if username:
        result["username"] = username
    if password:
        result["password"] = password
    return result


def decode_references(references):
    if references is None:
        return []
    if not isinstance(references, list) or len(references) > 7:
        raise ValueError("invalid reference list")
    decoded = []
    total = 0
    for raw in references:
        if not isinstance(raw, str):
            raise ValueError("invalid reference")
        prefix, marker, encoded = raw.partition(";base64,")
        mime = prefix.removeprefix("data:")
        if not marker or not prefix.startswith("data:") or mime not in IMAGE_EXTENSIONS:
            raise ValueError("invalid reference image format")
        data = base64.b64decode(encoded, validate=True)
        valid = {
            "image/png": data.startswith(b"\x89PNG\r\n\x1a\n"),
            "image/jpeg": data.startswith(b"\xff\xd8\xff"),
            "image/webp": data.startswith(b"RIFF") and data[8:12] == b"WEBP",
        }
        total += len(data)
        if not valid[mime] or total > MAX_REFERENCE_BYTES:
            raise ValueError("invalid or oversized reference image")
        decoded.append((mime, data))
    return decoded


class Jobs:
    def __init__(self, directory):
        self.directory = directory
        self.directory.mkdir(mode=0o700, parents=True, exist_ok=True)
        self.db = directory / "jobs.db"
        self.changed = threading.Event()
        with self.connect() as db:
            db.execute("""CREATE TABLE IF NOT EXISTS jobs
                       (id TEXT PRIMARY KEY, prompt TEXT NOT NULL, state TEXT NOT NULL,
                        refs TEXT NOT NULL DEFAULT '[]', thread_id TEXT NOT NULL DEFAULT '')""")
            columns = {column[1] for column in db.execute("PRAGMA table_info(jobs)")}
            if "refs" not in columns:
                db.execute("ALTER TABLE jobs ADD COLUMN refs TEXT NOT NULL DEFAULT '[]'")
            if "thread_id" not in columns:
                db.execute("ALTER TABLE jobs ADD COLUMN thread_id TEXT NOT NULL DEFAULT ''")
            # A restarted process cannot prove whether an interrupted click was accepted.
            interrupted = db.execute("SELECT id FROM jobs WHERE state = 'submitting'").fetchall()
            for (job_id,) in interrupted:
                state = "completed" if self.video_path(job_id).is_file() else "unknown"
                db.execute("UPDATE jobs SET state = ? WHERE id = ?", (state, job_id))
            db.execute("UPDATE jobs SET state = 'queued' WHERE state = 'preparing'")

    @contextmanager
    def connect(self):
        db = sqlite3.connect(self.db)
        try:
            with db:
                yield db
        finally:
            db.close()

    def create(self, job_id, prompt, references=None, thread_id=""):
        refs = json.dumps(references or [], separators=(",", ":"))
        with self.connect() as db:
            db.execute("INSERT OR IGNORE INTO jobs (id, prompt, state, refs, thread_id) VALUES (?, ?, 'queued', ?, ?)",
                       (job_id, prompt, refs, thread_id))
            old_prompt, old_refs, old_thread, state = db.execute(
                "SELECT prompt, refs, thread_id, state FROM jobs WHERE id = ?", (job_id,)).fetchone()
        if (old_prompt, old_refs, old_thread) != (prompt, refs, thread_id):
            return None
        self.changed.set()
        return state

    def state(self, job_id):
        with self.connect() as db:
            row = db.execute("SELECT state FROM jobs WHERE id = ?", (job_id,)).fetchone()
        return row[0] if row else None

    def update(self, job_id, state):
        with self.connect() as db:
            db.execute("UPDATE jobs SET state = ? WHERE id = ?", (state, job_id))

    def claim(self):
        with self.connect() as db:
            db.execute("BEGIN IMMEDIATE")
            row = db.execute("SELECT id, prompt, refs, thread_id FROM jobs WHERE state = 'queued' ORDER BY rowid LIMIT 1").fetchone()
            if row:
                db.execute("UPDATE jobs SET state = 'preparing' WHERE id = ?", (row[0],))
        return row

    async def execute(self, job_id, prompt, refs, thread_id, run):
        submitted = False

        def before_submit():
            nonlocal submitted
            self.update(job_id, "submitting")
            submitted = True

        try:
            await run(prompt, decode_references(json.loads(refs)), self.video_path(job_id), before_submit, thread_id)
        except MuseSessionError as error:
            self.update(job_id, "unknown" if submitted else error.state)
        except Exception:
            self.update(job_id, "unknown" if submitted else "failed")
        else:
            self.update(job_id, "completed")

    def video_path(self, job_id):
        return self.directory / (job_id + ".mp4")



class BrowserLogin:
    def __init__(self, changed):
        self.changed = changed
        self.lock = threading.Lock()
        self.state = "idle"

    def status(self):
        with self.lock:
            return self.state

    def queue(self):
        with self.lock:
            if self.state in ("queued", "opening", "open", "verifying"):
                return False
            self.state = "queued"
        self.changed.set()
        return True

    def set_state(self, state):
        with self.lock:
            self.state = state

    def session_changed(self, state):
        with self.lock:
            if self.state != "queued":
                self.state = state

    async def run_pending(self, sign_in_to_profile, verify_profile):
        with self.lock:
            if self.state != "queued":
                return False
            self.state = "opening"
        try:
            await sign_in_to_profile(lambda: self.set_state("open"))
        except MuseSessionError as error:
            self.set_state(error.state)
        except Exception:
            self.set_state("failed")
        else:
            await self.verify(verify_profile)
        return True

    async def verify(self, verify_profile):
        self.set_state("verifying")
        try:
            await verify_profile()
        except MuseSessionError as error:
            self.set_state(error.state)
        except Exception:
            self.set_state("session_unverified")
        else:
            self.set_state("ready")


def worker_http_handler(jobs, token, login=None, desktop_available=True):
    class Handler(BaseHTTPRequestHandler):
        def setup(self):
            self.request.settimeout(15)
            super().setup()

        def log_message(self, *_args):
            pass

        def reply_json(self, status_code, **body):
            data = json.dumps(body).encode()
            self.send_response(status_code)
            self.send_header("Content-Type", "application/json")
            self.send_header("Cache-Control", "no-store")
            self.send_header("Content-Length", str(len(data)))
            self.end_headers()
            self.wfile.write(data)

        def authorized(self):
            header = self.headers.get("Authorization", "").encode()
            if hmac.compare_digest(header, ("Bearer " + token).encode()):
                return True
            self.reply_json(401, error="unauthorized")
            return False

        def do_POST(self):
            if not self.authorized():
                return
            if self.path == "/login" and login is not None:
                if not desktop_available:
                    self.reply_json(409, state="desktop_required", desktop_available=False)
                    return
                status = 202 if login.queue() else 409
                self.reply_json(status, state=login.status(), desktop_available=True)
                return
            parts = self.path.split("/")
            existing = len(parts) == 4 and parts[3] == "thread"
            if (len(parts) != 3 and not existing) or parts[1] != "jobs" or not JOB_ID.fullmatch(parts[2]):
                self.reply_json(404, error="not found")
                return
            try:
                count = int(self.headers.get("Content-Length", "0"))
                if not 0 < count <= MAX_REQUEST:
                    raise ValueError("invalid length")
                params = json.loads(self.rfile.read(count))
                prompt = params["prompt"]
                if not isinstance(prompt, str) or not prompt.strip():
                    raise ValueError("invalid prompt")
                refs = params.get("references")
                decode_references(refs)
                thread_id = params.get("thread_id", "")
                if (existing and not valid_thread_id(thread_id)) or (not existing and "thread_id" in params):
                    raise ValueError("invalid conversation")
            except (KeyError, TypeError, ValueError, binascii.Error):
                self.reply_json(400, error="invalid job")
                return
            state = jobs.create(parts[2], prompt, refs, thread_id)
            if state is None:
                self.reply_json(409, error="job already exists with different input")
                return
            self.reply_json(202, id=parts[2], status=state)

        def do_GET(self):
            if not self.authorized():
                return
            if self.path == "/login" and login is not None:
                self.reply_json(200, state=login.status(), desktop_available=desktop_available)
                return
            if self.path == "/healthz":
                self.reply_json(200, status="ok")
                return
            parts = self.path.split("/")
            if len(parts) not in (3, 4) or parts[1] != "jobs" or not JOB_ID.fullmatch(parts[2]):
                self.reply_json(404, error="not found")
                return
            state = jobs.state(parts[2])
            if state is None:
                self.reply_json(404, error="job not found")
                return
            if len(parts) == 3:
                self.reply_json(200, id=parts[2], status=state)
                return
            if parts[3] != "video" or state != "completed":
                self.reply_json(404, error="video not available")
                return
            try:
                video = jobs.video_path(parts[2]).open("rb")
            except FileNotFoundError:
                self.reply_json(404, error="video not found")
                return
            with video:
                self.send_response(200)
                self.send_header("Content-Type", "video/mp4")
                self.send_header("Content-Length", str(os.fstat(video.fileno()).st_size))
                self.end_headers()
                shutil.copyfileobj(video, self.wfile)
    return Handler


async def serve_jobs(jobs, login, profile, executable, proxy, verify_saved_profile):
    browser = MuseJobBrowser(profile, executable, proxy)

    async def run(prompt, references, destination, before_submit, thread_id):
        try:
            await browser.run(prompt, destination, before_submit, 8 * 60 * 1000, references, thread_id)
        except MuseSessionError as error:
            login.session_changed(error.state)
            raise
        else:
            login.session_changed("ready")

    async def sign_in_to_profile(window_opened):
        # The visible login page needs exclusive access to the worker profile.
        await browser.close()
        await sign_in(profile, executable, proxy, window_opened)

    async def verify_profile():
        await check_profile(profile, executable, proxy)

    try:
        if verify_saved_profile:
            await login.verify(verify_profile)
        while True:
            jobs.changed.clear()
            if await login.run_pending(sign_in_to_profile, verify_profile):
                continue
            if row := jobs.claim():
                await jobs.execute(*row, run)
            else:
                await asyncio.to_thread(jobs.changed.wait, 1)
    finally:
        await browser.close()


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--login", action="store_true")
    parser.add_argument("--state", type=Path, help="Worker state directory (default: muse-video next to Gateway config)")
    parser.add_argument("--chromium")
    parser.add_argument("--port", type=int, default=DEFAULT_PORT)
    parser.add_argument("--managed", action="store_true")
    parser.add_argument("--gateway-config", type=Path, help="AI-Gateway YAML containing requests.proxy-url")
    args = parser.parse_args()

    os.umask(0o077)
    auto_state = (args.gateway_config.resolve().parent / "muse-video").resolve() if args.gateway_config else None
    if args.state is None:
        if auto_state is None:
            parser.error("Use --gateway-config or specify a --state directory")
        args.state = auto_state
    args.state = args.state.resolve()
    args.state.mkdir(mode=0o700, parents=True, exist_ok=True)
    profile = args.state / "chromium"
    try:
        proxy = load_browser_proxy(args.gateway_config)
    except ValueError as error:
        parser.error(str(error))

    # Hold the lock across login or the service lifetime to protect the profile and jobs.
    import fcntl
    with (args.state / "worker.lock").open("a") as lock, ExitStack() as cleanup:
        fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
        if proxy and urlsplit(proxy["server"]).scheme in ("http", "socks5"):
            try:
                relay = HTTPProxyRelay(proxy)
            except (ValueError, UnicodeError, OSError):
                parser.error("Could not start the Muse browser proxy relay")
            cleanup.callback(relay.close)
            proxy = {"server": relay.url}
        if args.login:
            try:
                asyncio.run(sign_in(profile, args.chromium, proxy))
                asyncio.run(check_profile(profile, args.chromium, proxy))
            except MuseSessionError as error:
                parser.exit(1, f"Muse session: {error.state}\n")
            except Exception:
                parser.exit(1, "Could not verify the Muse session\n")
            return
        token = os.getenv("MUSE_VIDEO_PLUGIN_TOKEN")
        if token is None and args.state == auto_state and (args.port == DEFAULT_PORT or args.managed):
            try:
                token = local_plugin_token(args.state)
            except (OSError, ValueError):
                parser.error("Could not load or create the private Muse plugin token")
        if token is None or len(token) < 24:
            parser.error("MUSE_VIDEO_PLUGIN_TOKEN must contain at least 24 characters")
        jobs = Jobs(args.state)
        login = BrowserLogin(jobs.changed)
        verify_saved_profile = profile.is_dir()
        if verify_saved_profile:
            login.set_state("verifying")
        desktop_available = not sys.platform.startswith("linux") or bool(os.getenv("DISPLAY") or os.getenv("WAYLAND_DISPLAY"))
        handler = worker_http_handler(jobs, token, login, desktop_available)
        http = open_worker_listener(handler, args.port, args.managed, args.state / "plugin.port")
        http.timeout = 0.5
        thread = threading.Thread(target=http.serve_forever, daemon=True)
        thread.start()

        try:
            asyncio.run(serve_jobs(jobs, login, profile, args.chromium, proxy, verify_saved_profile))
        except KeyboardInterrupt:
            pass
        finally:
            http.shutdown()
            http.server_close()
            thread.join()


if __name__ == "__main__":
    main()
