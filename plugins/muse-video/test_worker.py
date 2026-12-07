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

from browser import SITE, THREAD_SITE, create_video, launch
from worker import Jobs, ThreadingHTTPServer, worker_http_handler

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
            self.assertEqual(jobs.claim(), (FIRST_ID, "cat", "[]", ""))
            self.assertEqual(jobs.claim(), (SECOND_ID, "dog", "[]", ""))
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
                self.assertEqual(claimed, (FIRST_ID, "cat", json.dumps([REFERENCE]), ""))
                self.assertIsNone(jobs.claim())
                with self.assertRaises(HTTPError) as conflict:
                    urlopen(Request(url, b'{"prompt":"cat"}', headers=headers), timeout=2)
                self.assertEqual(conflict.exception.code, 409)

                def finish(prompt, references, output, before_submit, thread_id):
                    self.assertEqual(prompt, "cat")
                    self.assertEqual(references, [("image/png", PNG)])
                    self.assertEqual(thread_id, "")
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

    def test_worker_keeps_jobs_created_before_reference_support(self):
        with tempfile.TemporaryDirectory() as directory:
            path = Path(directory)
            with sqlite3.connect(path / "jobs.db") as db:
                db.execute("CREATE TABLE jobs(id TEXT PRIMARY KEY, prompt TEXT, state TEXT)")
                db.execute("INSERT INTO jobs VALUES (?, 'old prompt', 'queued')", (FIRST_ID,))
            jobs = Jobs(path)
            self.assertEqual(jobs.claim(), (FIRST_ID, "old prompt", "[]", ""))

    def test_existing_thread_is_persisted_and_part_of_idempotency(self):
        with tempfile.TemporaryDirectory() as directory:
            path = Path(directory)
            jobs = Jobs(path)
            token = "test-muse-worker-token-long"
            server = ThreadingHTTPServer(("127.0.0.1", 0), worker_http_handler(jobs, token))
            thread = threading.Thread(target=server.serve_forever)
            thread.start()
            try:
                url = f"http://127.0.0.1:{server.server_port}/jobs/{FIRST_ID}"
                headers = {"Authorization": "Bearer " + token}

                def submit(url, thread_id):
                    data = json.dumps({"prompt": "continue", "thread_id": thread_id}).encode()
                    return urlopen(Request(url, data, headers=headers), timeout=2)

                for endpoint, value in ((url, "owned-thread"), (url + "/thread", "../new")):
                    with self.assertRaises(HTTPError) as invalid:
                        submit(endpoint, value)
                    self.assertEqual(invalid.exception.code, 400)
                for _ in range(2):
                    with submit(url + "/thread", "owned-thread") as response:
                        self.assertEqual(response.status, 202)
                with self.assertRaises(HTTPError) as conflict:
                    submit(url + "/thread", "different-thread")
                self.assertEqual(conflict.exception.code, 409)
                self.assertEqual(Jobs(path).claim(), (FIRST_ID, "continue", "[]", "owned-thread"))
            finally:
                server.shutdown()
                server.server_close()
                thread.join()

    def test_existing_thread_ignores_old_videos_inserted_after_send(self):
        html = """<!doctype html><main>
          <section id="history"><div class="chat-user-bubble">Prior prompt</div></section>
          <form><textarea></textarea><button type="button" aria-label="Send">Send</button></form>
          <script>
          const card = path => {
            const el = document.createElement('div');
            el.dataset.testid = 'hatch-chat-attachment-presentation-video';
            el.innerHTML = '<video preload="none" src="' + path + '"></video>';
            return el;
          };
          document.querySelector('button').onclick = () => {
            const sent = document.createElement('div');
            sent.className = 'chat-user-bubble';
            sent.textContent = document.querySelector('textarea').value;
            document.querySelector('main').append(sent);
            document.querySelector('#history').append(card('/old.mp4'));
            setTimeout(() => document.querySelector('main').append(card('/new.mp4')), 150);
          };
          </script></main>"""
        with tempfile.TemporaryDirectory() as directory, sync_playwright() as playwright:
            browser = playwright.chromium.launch(executable_path=os.getenv("MUSE_TEST_CHROMIUM"))
            try:
                page = browser.new_page()
                page.route("https://**/*", lambda route: route.abort())
                page.route(THREAD_SITE + "owned-thread", lambda route: route.fulfill(body=html, content_type="text/html"))
                requests = []

                def serve_video(route):
                    requests.append(route.request.url)
                    route.fulfill(body=MP4, content_type="video/mp4")

                page.route("https://muse.ai/*.mp4", serve_video)
                destination = Path(directory) / "result.mp4"
                create_video(page, "Continue the scene", destination, lambda: None, 5000, thread_id="owned-thread")
                self.assertEqual(page.url, THREAD_SITE + "owned-thread")
                self.assertEqual(requests, ["https://muse.ai/new.mp4"])
                self.assertEqual(destination.read_bytes(), MP4)

                page.route(THREAD_SITE + "missing-thread", lambda route: route.fulfill(
                    body=html.replace("<main>", "<script>history.replaceState(null, '', '/thread/new')</script><main>"),
                    content_type="text/html"))
                receipts = []
                with self.assertRaisesRegex(RuntimeError, "configured conversation"):
                    create_video(page, "Do not send", destination, lambda: receipts.append(True), 5000,
                                 thread_id="missing-thread")
                self.assertEqual(receipts, [])
            finally:
                browser.close()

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
