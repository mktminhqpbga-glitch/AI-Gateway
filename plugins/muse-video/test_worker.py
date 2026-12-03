import json
import os
from pathlib import Path
import tempfile
import threading
import unittest
from urllib.error import HTTPError
from urllib.request import Request, urlopen

from playwright.sync_api import sync_playwright

from browser import SITE, create_video
from worker import Jobs, ThreadingHTTPServer, worker_http_handler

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
            self.assertEqual(jobs.claim(), (FIRST_ID, "cat"))
            self.assertEqual(jobs.claim(), (SECOND_ID, "dog"))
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
                for _ in range(2):
                    with urlopen(Request(url, b'{"prompt":"cat"}', headers=headers), timeout=2) as res:
                        self.assertEqual(res.status, 202)
                        self.assertEqual(json.load(res)["id"], FIRST_ID)
                self.assertEqual(jobs.claim(), (FIRST_ID, "cat"))
                self.assertIsNone(jobs.claim())

                def finish(prompt, output, before_submit):
                    self.assertEqual(prompt, "cat")
                    before_submit()
                    output.write_bytes(MP4)

                jobs.execute(FIRST_ID, "cat", finish)
                with urlopen(Request(url + "/video", headers=headers), timeout=2) as res:
                    self.assertEqual(res.headers["Content-Type"], "video/mp4")
                    self.assertEqual(res.read(), MP4)
            finally:
                server.shutdown()
                server.server_close()
                thread.join()

    def test_chromium_submits_once_and_ignores_stale_video(self):
        html = """<!doctype html><main>
          <div data-testid="hatch-chat-attachment-presentation-video">
            <video src="/stale.mp4"></video>
          </div>
          <form><textarea></textarea><button type="button" data-testid="hatch-composer-send-button">Send</button></form>
          <script>
          window.submissions = [];
          document.querySelector('button').onclick = () => {
            window.submissions.push(document.querySelector('textarea').value);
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
                page.route("**/*", lambda route: route.abort())
                page.route(SITE, lambda route: route.fulfill(body=html, content_type="text/html"))
                def serve_video(route):
                    fixture.append(route.request.url)
                    route.fulfill(body=MP4, content_type="video/mp4")

                page.route("https://muse.ai/new.mp4", serve_video)
                destination = Path(directory) / "result.mp4"
                receipts = []
                create_video(page, "A red circle", destination, lambda: receipts.append("saved"), 5000)
                self.assertEqual(receipts, ["saved"])
                self.assertEqual(page.evaluate("window.submissions"), ["A red circle"])
                self.assertEqual(destination.read_bytes(), MP4)
                self.assertEqual(set(fixture), {"https://muse.ai/new.mp4"})
            finally:
                browser.close()


if __name__ == "__main__":
    unittest.main()
