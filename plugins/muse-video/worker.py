"""Loopback worker for AI-Gateway Muse Web video jobs."""

import argparse
import base64
import binascii
from contextlib import contextmanager
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
import hmac
import json
import os
from pathlib import Path
import re
import shutil
import sqlite3
import threading

from browser import IMAGE_EXTENSIONS, run_video, sign_in

JOB_ID = re.compile(r"^[0-9a-f]{32}$")
MAX_REFERENCE_BYTES = 20_000_000
MAX_REQUEST = 27_000_000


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
                       (id TEXT PRIMARY KEY, prompt TEXT NOT NULL, state TEXT NOT NULL, refs TEXT NOT NULL DEFAULT '[]')""")
            if not any(column[1] == "refs" for column in db.execute("PRAGMA table_info(jobs)")):
                db.execute("ALTER TABLE jobs ADD COLUMN refs TEXT NOT NULL DEFAULT '[]'")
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

    def create(self, job_id, prompt, references=None):
        refs = json.dumps(references or [], separators=(",", ":"))
        with self.connect() as db:
            db.execute("INSERT OR IGNORE INTO jobs (id, prompt, state, refs) VALUES (?, ?, 'queued', ?)", (job_id, prompt, refs))
            old_prompt, old_refs, state = db.execute("SELECT prompt, refs, state FROM jobs WHERE id = ?", (job_id,)).fetchone()
        if old_prompt != prompt or old_refs != refs:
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
            row = db.execute("SELECT id, prompt, refs FROM jobs WHERE state = 'queued' ORDER BY rowid LIMIT 1").fetchone()
            if row:
                db.execute("UPDATE jobs SET state = 'preparing' WHERE id = ?", (row[0],))
        return row

    def execute(self, job_id, prompt, refs, run):
        submitted = False

        def before_submit():
            nonlocal submitted
            self.update(job_id, "submitting")
            submitted = True

        try:
            run(prompt, decode_references(json.loads(refs)), self.video_path(job_id), before_submit)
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
            if self.state in ("queued", "opening", "open"):
                return False
            self.state = "queued"
        self.changed.set()
        return True

    def set_state(self, state):
        with self.lock:
            self.state = state

    def run_pending(self, sign_in_to_profile):
        with self.lock:
            if self.state != "queued":
                return False
            self.state = "opening"
        try:
            sign_in_to_profile(lambda: self.set_state("open"))
        except Exception:
            self.set_state("failed")
        else:
            self.set_state("closed")
        return True


def worker_http_handler(jobs, token, login=None):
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
                status = 202 if login.queue() else 409
                self.reply_json(status, state=login.status())
                return
            parts = self.path.split("/")
            if len(parts) != 3 or parts[1] != "jobs" or not JOB_ID.fullmatch(parts[2]):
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
            except (KeyError, TypeError, ValueError, binascii.Error):
                self.reply_json(400, error="invalid job")
                return
            state = jobs.create(parts[2], prompt, refs)
            if state is None:
                self.reply_json(409, error="job already exists with different input")
                return
            self.reply_json(202, id=parts[2], status=state)

        def do_GET(self):
            if not self.authorized():
                return
            if self.path == "/login" and login is not None:
                self.reply_json(200, state=login.status())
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


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--login", action="store_true")
    parser.add_argument("--state", type=Path, required=True)
    parser.add_argument("--chromium")
    parser.add_argument("--port", type=int, default=8765)
    args = parser.parse_args()

    os.umask(0o077)
    args.state = args.state.resolve()
    args.state.mkdir(mode=0o700, parents=True, exist_ok=True)
    profile = args.state / "chromium"
    proxy_address = os.getenv("MUSE_VIDEO_BROWSER_PROXY")
    proxy = {"server": proxy_address} if proxy_address else None
    if proxy:
        for variable, field in (("MUSE_VIDEO_PROXY_USER", "username"), ("MUSE_VIDEO_PROXY_PASSWORD", "password")):
            if value := os.getenv(variable):
                proxy[field] = value

    # Hold the lock across login or the service lifetime to protect the profile and jobs.
    import fcntl
    with (args.state / "worker.lock").open("a") as lock:
        fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
        if args.login:
            sign_in(profile, args.chromium, proxy)
            return
        token = os.getenv("MUSE_VIDEO_PLUGIN_TOKEN", "")
        if len(token) < 24:
            parser.error("MUSE_VIDEO_PLUGIN_TOKEN must contain at least 24 characters")
        jobs = Jobs(args.state)
        login = BrowserLogin(jobs.changed)
        http = ThreadingHTTPServer(("127.0.0.1", args.port), worker_http_handler(jobs, token, login))
        http.timeout = 0.5
        thread = threading.Thread(target=http.serve_forever, daemon=True)
        thread.start()

        def run(prompt, references, destination, before_submit):
            run_video(profile, args.chromium, proxy, prompt, destination, before_submit, 8 * 60 * 1000, references)

        def sign_in_to_profile(window_opened):
            sign_in(profile, args.chromium, proxy, window_opened)

        try:
            while True:
                jobs.changed.clear()
                if login.run_pending(sign_in_to_profile):
                    continue
                if row := jobs.claim():
                    jobs.execute(*row, run)
                else:
                    jobs.changed.wait(1)
        except KeyboardInterrupt:
            pass
        finally:
            http.shutdown()
            http.server_close()
            thread.join()


if __name__ == "__main__":
    main()
