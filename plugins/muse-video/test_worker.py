import base64
import json
import os
from pathlib import Path
import tempfile
import sqlite3
import threading
import unittest
from urllib.error import HTTPError
from urllib.request import Request, urlopen

from playwright.sync_api import sync_playwright

from browser import SITE, create_video, launch
from worker import BrowserLogin, Jobs, ThreadingHTTPServer, worker_http_handler

PNG = base64.b64decode("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+a6ioAAAAASUVORK5CYII=")
REFERENCE = "data:image/png;base64," + base64.b64encode(PNG).decode()
MP4 = b"\x00\x00\x00\x18ftypmp42new-video-fixture"
FIRST_ID = "a" * 32
SECOND_ID = "b" * 32


class WorkerTests(unittest.TestCase):
    def test_recovery_distinguishes_not_submitted_and_ambiguous(self):
        with tempfile.TemporaryDirectory() as directory:
            directory = Path(directory)
            jobs = Jobs(directory)
            jobs.create(FIRST_ID, "cat")
            jobs.create(SECOND_ID, "dog")
            self.assertEqual(jobs.claim(), (FIRST_ID, "cat", "[]"))
            self.assertEqual(jobs.claim(), (SECOND_ID, "dog", "[]"))
            jobs.update(SECOND_ID, "submitting")
            recovered = Jobs(directory)
            self.assertEqual(recovered.state(SECOND_ID), "unknown")
            self.assertEqual(recovered.state(FIRST_ID), "queued")
            self.assertEqual(recovered.create(SECOND_ID, "dog"), "unknown")
            self.assertIsNone(recovered.create(SECOND_ID, "different"))
            recovered.update(SECOND_ID, "submitting")
            recovered.video_path(SECOND_ID).write_bytes(MP4)
            self.assertEqual(Jobs(directory).state(SECOND_ID), "completed")

    def test_http_scope_and_idempotency(self):
        with tempfile.TemporaryDirectory() as directory:
            jobs = Jobs(Path(directory))
            token = "test-muse-worker-token-long"
            server = ThreadingHTTPServer(("127.0.0.1", 0), worker_http_handler(jobs, token))
            thread = threading.Thread(target=server.serve_forever)
            thread.start()
            try:
                url = f"http://127.0.0.1:{server.server_port}/jobs/{FIRST_ID}"
                with self.assertRaises(HTTPError) as missing:
                    urlopen(url, timeout=2)
                self.assertEqual(missing.exception.code, 401)
                headers = {"Authorization": "Bearer " + token}
                request_body = json.dumps({"prompt": "cat", "references": [REFERENCE]}).encode()
                for _ in range(2):
                    with urlopen(Request(url, request_body, headers=headers), timeout=2) as res:
                        self.assertEqual(res.status, 202)
                        self.assertEqual(json.load(res)["id"], FIRST_ID)
                claimed = jobs.claim()
                self.assertEqual(claimed, (FIRST_ID, "cat", json.dumps([REFERENCE])))
                self.assertIsNone(jobs.claim())
                with self.assertRaises(HTTPError) as conflict:
                    urlopen(Request(url, b'{"prompt":"cat"}', headers=headers), timeout=2)
                self.assertEqual(conflict.exception.code, 409)

                def finish(prompt, references, output, before_submit):
                    self.assertEqual(prompt, "cat")
                    self.assertEqual(references, [("image/png", PNG)])
                    before_submit()
                    output.write_bytes(MP4)

                jobs.execute(*claimed, finish)
                with urlopen(Request(url + "/video", headers=headers), timeout=2) as res:
                    self.assertEqual(res.headers["Content-Type"], "video/mp4")
                    self.assertEqual(res.read(), MP4)
            finally:
                server.shutdown()
                server.server_close()
                thread.join()

    def test_worker_login_requires_token_and_queues_once(self):
        with tempfile.TemporaryDirectory() as directory:
            jobs = Jobs(Path(directory))
            login = BrowserLogin(jobs.changed)
            token = "test-muse-worker-token-long"
            server = ThreadingHTTPServer(("127.0.0.1", 0), worker_http_handler(jobs, token, login))
            thread = threading.Thread(target=server.serve_forever)
            thread.start()
            try:
                url = f"http://127.0.0.1:{server.server_port}/login"
                with self.assertRaises(HTTPError) as missing:
                    urlopen(Request(url, method="POST"), timeout=2)
                self.assertEqual(missing.exception.code, 401)
                headers = {"Authorization": "Bearer " + token}
                with urlopen(Request(url, method="POST", headers=headers), timeout=2) as res:
                    self.assertEqual(res.status, 202)
                    self.assertEqual(json.load(res)["state"], "queued")
                with self.assertRaises(HTTPError) as conflict:
                    urlopen(Request(url, method="POST", headers=headers), timeout=2)
                self.assertEqual(conflict.exception.code, 409)

                def open_window(opened):
                    self.assertEqual(login.status(), "opening")
                    opened()
                    self.assertEqual(login.status(), "open")
                    self.assertFalse(login.queue())

                self.assertTrue(login.run_pending(open_window))
                self.assertFalse(login.run_pending(open_window))
                with urlopen(Request(url, headers=headers), timeout=2) as res:
                    self.assertEqual(json.load(res)["state"], "closed")
                self.assertTrue(login.queue())
                self.assertTrue(login.run_pending(lambda _: self.raise_login_error()))
                self.assertEqual(login.status(), "failed")
            finally:
                server.shutdown()
                server.server_close()
                thread.join()

    @staticmethod
    def raise_login_error():
        raise RuntimeError("Chromium unavailable")

    def test_worker_keeps_jobs_created_before_reference_support(self):
        with tempfile.TemporaryDirectory() as directory:
            path = Path(directory)
            with sqlite3.connect(path / "jobs.db") as db:
                db.execute("CREATE TABLE jobs(id TEXT PRIMARY KEY, prompt TEXT, state TEXT)")
                db.execute("INSERT INTO jobs VALUES (?, 'old prompt', 'queued')", (FIRST_ID,))
            jobs = Jobs(path)
            self.assertEqual(jobs.claim(), (FIRST_ID, "old prompt", "[]"))

    def test_chromium_reopens_the_same_login_profile(self):
        with tempfile.TemporaryDirectory() as directory, sync_playwright() as playwright:
            chromium = playwright.chromium
            executable = os.getenv("MUSE_TEST_CHROMIUM")
            seen = []
            for headless in (True, True):
                context = launch(chromium, Path(directory), executable, None, headless)
                try:
                    page = context.pages[0]
                    def server(route):
                        seen.append(route.request.header_value("cookie") or "")
                        route.fulfill(body="fixture", headers={
                            "Set-Cookie": "fixture_session=example; Max-Age=3600; Path=/; Secure; HttpOnly",
                            "Content-Type": "text/html",
                        })
                    page.route(SITE, server)
                    page.goto(SITE)
                finally:
                    context.close()
            self.assertEqual(seen, ["", "fixture_session=example"])

    def test_chromium_submits_once_and_ignores_stale_video(self):
        html = """<!doctype html><main>
          <div data-testid="hatch-chat-attachment-presentation-video">
            <video src="/stale.mp4"></video>
          </div>
          <form><textarea></textarea><input type="file" hidden><button type="button" data-testid="hatch-composer-send-button">Send</button></form>
          <script>
          window.submissions = [];
          window.uploads = [];
          document.querySelector('input').onchange = event => {
            const previous = document.querySelectorAll('[data-testid="hatch-composer-attachment"]').length;
            const file = event.target.files[0];
            window.uploads.push([file.name, previous]);
            setTimeout(() => {
              const preview = document.createElement('div');
              preview.dataset.testid = 'hatch-composer-attachment';
              const image = document.createElement('img');
              image.src = URL.createObjectURL(file);
              preview.append(image);
              document.querySelector('form').append(preview);
            }, 100);
          };
          document.querySelector('button').onclick = () => {
            window.submissions.push([document.querySelector('textarea').value,
              document.querySelectorAll('[data-testid="hatch-composer-attachment"]').length]);
            const card = document.createElement('div');
            card.dataset.testid = 'hatch-chat-attachment-presentation-video';
            card.innerHTML = '<img src="/poster.png"><video src="/new.mp4"></video>';
            document.querySelector('main').append(card);
          };
          </script></main>"""
        fixture = []
        with tempfile.TemporaryDirectory() as directory, sync_playwright() as playwright:
            browser = playwright.chromium.launch(executable_path=os.getenv("MUSE_TEST_CHROMIUM"))
            try:
                page = browser.new_page()
                page.route("https://**/*", lambda route: route.abort())
                page.route(SITE, lambda route: route.fulfill(body=html, content_type="text/html"))
                def serve_video(route):
                    fixture.append(route.request.url)
                    route.fulfill(body=MP4, content_type="video/mp4")

                page.route("https://muse.ai/new.mp4", serve_video)
                destination = Path(directory) / "result.mp4"
                receipts = []
                create_video(page, "A red circle", destination, lambda: receipts.append("saved"), 5000,
                             [("image/png", PNG), ("image/png", PNG + b"second")])
                self.assertEqual(receipts, ["saved"])
                self.assertEqual(page.evaluate("window.submissions"), [["A red circle", 2]])
                self.assertEqual(page.evaluate("window.uploads"), [["reference_1.png", 0], ["reference_2.png", 1]])
                self.assertEqual(destination.read_bytes(), MP4)
                self.assertEqual(set(fixture), {"https://muse.ai/new.mp4"})
            finally:
                browser.close()


if __name__ == "__main__":
    unittest.main()
