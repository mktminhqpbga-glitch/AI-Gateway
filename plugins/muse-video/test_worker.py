import asyncio
import base64
import json
import os
from pathlib import Path
import socketserver
import tempfile
import sqlite3
import threading
import unittest
from unittest.mock import AsyncMock, patch
from urllib.error import HTTPError
from urllib.request import ProxyHandler, Request, build_opener, urlopen

from playwright.async_api import async_playwright

from browser import SESSION_URL, SITE, THREAD_SITE, MuseJobBrowser, MuseSessionError, create_video, launch, verify_session
from browser_proxy import HTTPProxyRelay
from worker import BrowserLogin, Jobs, ThreadingHTTPServer, load_browser_proxy, local_plugin_token, open_worker_listener, worker_http_handler

PNG = base64.b64decode("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+a6ioAAAAASUVORK5CYII=")
REFERENCE = "data:image/png;base64," + base64.b64encode(PNG).decode()
MP4 = b"\x00\x00\x00\x18ftypmp42new-video-fixture"
FIRST_ID = "a" * 32
SECOND_ID = "b" * 32


class WorkerTests(unittest.TestCase):
    def test_manual_listener_publishes_port_for_gateway_reconnection(self):
        with tempfile.TemporaryDirectory() as directory:
            state = Path(directory)
            port_path = state / "plugin.port"
            handler = worker_http_handler(Jobs(state), "test-muse-worker-token-long")
            with open_worker_listener(handler, 0, False, port_path) as worker:
                self.assertEqual(worker.server_address[0], "127.0.0.1")
                self.assertEqual(int(port_path.read_text()), worker.server_port)
                self.assertEqual(port_path.stat().st_mode & 0o777, 0o600)

    def test_managed_listener_reuses_a_free_port_after_conflict(self):
        with tempfile.TemporaryDirectory() as directory:
            state = Path(directory)
            port_path = state / "plugin.port"
            handler = worker_http_handler(Jobs(state), "test-muse-worker-token-long")
            with ThreadingHTTPServer(("127.0.0.1", 0), handler) as occupied:
                with self.assertRaises(OSError):
                    open_worker_listener(handler, occupied.server_port, False, port_path)
                with open_worker_listener(handler, occupied.server_port, True, port_path) as worker:
                    self.assertEqual(worker.server_address[0], "127.0.0.1")
                    self.assertNotEqual(worker.server_port, occupied.server_port)
                    self.assertEqual(int(port_path.read_text()), worker.server_port)
                    self.assertEqual(port_path.stat().st_mode & 0o777, 0o600)
                    address = worker.server_address
                with open_worker_listener(handler, occupied.server_port, True, port_path) as restarted:
                    self.assertEqual(restarted.server_address, address)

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

                async def finish(prompt, references, output, before_submit, thread_id):
                    self.assertEqual(prompt, "cat")
                    self.assertEqual(references, [("image/png", PNG)])
                    self.assertEqual(thread_id, "")
                    before_submit()
                    output.write_bytes(MP4)

                asyncio.run(jobs.execute(*claimed, finish))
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

                async def open_window(opened):
                    self.assertEqual(login.status(), "opening")
                    opened()
                    self.assertEqual(login.status(), "open")
                    self.assertFalse(login.queue())

                async def verify_window():
                    self.assertEqual(login.status(), "verifying")
                    self.assertFalse(login.queue())

                self.assertTrue(asyncio.run(login.run_pending(open_window, verify_window)))
                self.assertFalse(asyncio.run(login.run_pending(open_window, verify_window)))
                with urlopen(Request(url, headers=headers), timeout=2) as res:
                    self.assertEqual(json.load(res)["state"], "ready")
                self.assertTrue(login.queue())
                self.assertTrue(asyncio.run(login.run_pending(open_window, self.raise_expired_session)))
                self.assertEqual(login.status(), "needs_login")
                self.assertTrue(login.queue())
                self.assertTrue(asyncio.run(login.run_pending(lambda _: self.raise_login_error(), verify_window)))
                self.assertEqual(login.status(), "failed")
            finally:
                server.shutdown()
                server.server_close()
                thread.join()

    def test_headless_worker_reports_that_login_requires_a_desktop(self):
        with tempfile.TemporaryDirectory() as directory:
            jobs = Jobs(Path(directory))
            login = BrowserLogin(jobs.changed)
            token = "test-muse-worker-token-long"
            handler = worker_http_handler(jobs, token, login, desktop_available=False)
            with ThreadingHTTPServer(("127.0.0.1", 0), handler) as server:
                thread = threading.Thread(target=server.serve_forever)
                thread.start()
                try:
                    url = f"http://127.0.0.1:{server.server_port}/login"
                    headers = {"Authorization": "Bearer " + token}
                    with urlopen(Request(url, headers=headers), timeout=2) as response:
                        self.assertEqual(json.load(response), {"state": "idle", "desktop_available": False})
                    with self.assertRaises(HTTPError) as blocked:
                        urlopen(Request(url, method="POST", headers=headers), timeout=2)
                    with blocked.exception as response:
                        self.assertEqual(response.code, 409)
                        self.assertEqual(json.load(response)["state"], "desktop_required")
                    self.assertEqual(login.status(), "idle")
                finally:
                    server.shutdown()
                    thread.join()

    def test_auto_pairing_token_is_private_and_survives_worker_restarts(self):
        with tempfile.TemporaryDirectory() as directory:
            state = Path(directory)
            token = local_plugin_token(state)
            self.assertRegex(token, r"^[0-9a-f]{64}$")
            path = state / "plugin.token"
            self.assertEqual(path.stat().st_mode & 0o777, 0o600)
            self.assertEqual(local_plugin_token(state), token)
            path.chmod(0o644)
            with self.assertRaisesRegex(ValueError, "private"):
                local_plugin_token(state)

    @staticmethod
    def raise_login_error():
        raise RuntimeError("Chromium unavailable")

    @staticmethod
    def raise_expired_session():
        raise MuseSessionError("needs_login")

    def test_worker_reads_the_saved_gateway_proxy_and_supports_explicit_override(self):
        with tempfile.TemporaryDirectory() as directory:
            path = Path(directory) / "config.yaml"
            path.write_text("requests:\n  proxy-url: http://user:p%40ss@proxy.example:8080\n")
            with patch.dict(os.environ, {}, clear=True):
                self.assertEqual(load_browser_proxy(path), {
                    "server": "http://proxy.example:8080", "username": "user", "password": "p@ss",
                })
                with patch.dict(os.environ, {"MUSE_VIDEO_BROWSER_PROXY": "http://override.example:8180"}):
                    self.assertEqual(load_browser_proxy(path), {"server": "http://override.example:8180"})
                path.write_text("requests:\n  proxy-url: socks5h://user:password@proxy.example:1080\n")
                self.assertEqual(load_browser_proxy(path), {
                    "server": "socks5://proxy.example:1080", "username": "user", "password": "password",
                })
                path.write_text("requests:\n  proxy-url: invalid://proxy.example:8080\n")
                with self.assertRaisesRegex(ValueError, "Invalid Muse browser proxy URL"):
                    load_browser_proxy(path)

    def test_mac2api_relay_authenticates_to_the_configured_socks_proxy(self):
        destinations = []

        class SocksServer(socketserver.StreamRequestHandler):
            def handle(self):
                self.request.settimeout(3)
                if self.rfile.read(3) != b"\x05\x01\x02":
                    return
                self.wfile.write(b"\x05\x02")
                if self.rfile.read(14) != b"\x01\x04user\x07fixture":
                    self.wfile.write(b"\x01\x01")
                    return
                self.wfile.write(b"\x01\x00")
                if self.rfile.read(4) != b"\x05\x01\x00\x03":
                    return
                host = self.rfile.read(self.rfile.read(1)[0])
                port = int.from_bytes(self.rfile.read(2), "big")
                destinations.append((host, port))
                self.wfile.write(b"\x05\x00\x00\x01\x00\x00\x00\x00\x00\x00")
                while self.rfile.readline(4096) not in (b"\r\n", b"\n", b""):
                    pass
                self.wfile.write(b"HTTP/1.1 200 OK\r\nContent-Length: 2\r\nConnection: close\r\n\r\nOK")

        with socketserver.TCPServer(("127.0.0.1", 0), SocksServer) as server:
            thread = threading.Thread(target=server.serve_forever)
            thread.start()
            relay = HTTPProxyRelay({"server": f"socks5://127.0.0.1:{server.server_address[1]}",
                                    "username": "user", "password": "fixture"})
            try:
                opener = build_opener(ProxyHandler({"http": relay.url}))
                with opener.open("http://muse.invalid/video", timeout=4) as response:
                    self.assertEqual(response.read(), b"OK")
                self.assertEqual(destinations, [(b"muse.invalid", 80)])
            finally:
                relay.close()
                server.shutdown()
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



class BrowserTests(unittest.IsolatedAsyncioTestCase):
    async def test_ordinary_window_reuses_tab_until_idle_and_keeps_running_jobs_open(self):
        with tempfile.TemporaryDirectory() as directory:
            profile = Path(directory) / "profile"
            browser = MuseJobBrowser(profile, os.getenv("MUSE_TEST_CHROMIUM"), None, idle_seconds=0.08)
            destination = Path(directory) / "result.mp4"
            start = asyncio.Event()
            finish = asyncio.Event()
            pages = []

            async def create(page, prompt, *_args):
                pages.append(page)
                if prompt == "still rendering":
                    start.set()
                    await finish.wait()

            with patch("browser.verify_session", new=AsyncMock()), patch("browser.create_video", side_effect=create):
                try:
                    await browser.run("first", destination, lambda: None, 1000)
                    idle = browser.idle
                    task = asyncio.create_task(browser.run("still rendering", destination, lambda: None, 1000))
                    try:
                        await asyncio.wait_for(start.wait(), 5)
                        await asyncio.sleep(0.12)
                        self.assertTrue(idle.cancelled())
                        self.assertIs(pages[0], pages[1])
                        self.assertFalse(pages[0].is_closed())
                    finally:
                        finish.set()
                        await task
                    await asyncio.wait_for(asyncio.shield(browser.idle), 5)
                    self.assertTrue(pages[0].is_closed())
                    self.assertIsNone(browser.context)
                    await browser.run("next ordinary job", destination, lambda: None, 1000)
                    self.assertIsNot(pages[0], pages[2])
                finally:
                    await browser.close()

    async def test_only_tabs_for_the_same_explicit_thread_are_kept(self):
        with tempfile.TemporaryDirectory() as directory:
            profile = Path(directory) / "profile"
            browser = MuseJobBrowser(profile, os.getenv("MUSE_TEST_CHROMIUM"), None, idle_seconds=0.2)
            destination = Path(directory) / "result.mp4"
            start = asyncio.Event()
            finish = asyncio.Event()
            pages = []

            async def create(page, prompt, *_args):
                pages.append(page)
                if prompt == "pinned rendering":
                    start.set()
                    await finish.wait()

            with patch("browser.verify_session", new=AsyncMock()), patch("browser.create_video", side_effect=create):
                try:
                    await browser.run("ordinary", destination, lambda: None, 1000)
                    idle = browser.idle
                    task = asyncio.create_task(browser.run("pinned rendering", destination, lambda: None, 1000, thread_id="first-thread"))
                    try:
                        await asyncio.wait_for(start.wait(), 5)
                        await asyncio.wait_for(asyncio.shield(idle), 5)
                        self.assertTrue(pages[0].is_closed())
                        self.assertFalse(pages[1].is_closed())
                    finally:
                        finish.set()
                        await task
                    await browser.run("same thread", destination, lambda: None, 1000, thread_id="first-thread")
                    await browser.run("different thread", destination, lambda: None, 1000, thread_id="second-thread")
                    await asyncio.sleep(0.25)
                    self.assertIs(pages[1], pages[2])
                    self.assertIsNot(pages[1], pages[3])
                    self.assertFalse(pages[1].is_closed())
                    self.assertFalse(pages[3].is_closed())
                finally:
                    await browser.close()

    async def test_existing_thread_ignores_old_videos_inserted_after_send(self):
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
        async with async_playwright() as playwright:
            temporary = tempfile.TemporaryDirectory()
            self.addCleanup(temporary.cleanup)
            directory = temporary.name
            browser = await playwright.chromium.launch(executable_path=os.getenv("MUSE_TEST_CHROMIUM"))
            try:
                page = await browser.new_page()
                await page.route("https://**/*", lambda route: route.abort())
                await page.route(THREAD_SITE + "owned-thread", lambda route: route.fulfill(body=html, content_type="text/html"))
                requests = []

                async def serve_video(route):
                    requests.append(route.request.url)
                    await route.fulfill(body=MP4, content_type="video/mp4")

                await page.route("https://muse.ai/*.mp4", serve_video)
                destination = Path(directory) / "result.mp4"
                await create_video(page, "Continue the scene", destination, lambda: None, 5000, thread_id="owned-thread")
                self.assertEqual(page.url, THREAD_SITE + "owned-thread")
                self.assertEqual(requests, ["https://muse.ai/new.mp4"])
                self.assertEqual(destination.read_bytes(), MP4)

                await page.route(THREAD_SITE + "missing-thread", lambda route: route.fulfill(
                    body=html.replace("<main>", "<script>history.replaceState(null, '', '/thread/new')</script><main>"),
                    content_type="text/html"))
                receipts = []
                with self.assertRaisesRegex(RuntimeError, "configured conversation"):
                    await create_video(page, "Do not send", destination, lambda: receipts.append(True), 5000,
                                 thread_id="missing-thread")
                self.assertEqual(receipts, [])
            finally:
                await browser.close()

    async def test_chromium_reopens_the_same_login_profile(self):
        async with async_playwright() as playwright:
            temporary = tempfile.TemporaryDirectory()
            self.addCleanup(temporary.cleanup)
            directory = temporary.name
            chromium = playwright.chromium
            executable = os.getenv("MUSE_TEST_CHROMIUM")
            seen = []
            for headless in (not bool(os.getenv("DISPLAY")), True):
                context = await launch(chromium, Path(directory), executable, None, headless)
                try:
                    page = context.pages[0]
                    async def server(route):
                        seen.append(await route.request.header_value("cookie") or "")
                        await route.fulfill(body="fixture", headers={
                            "Set-Cookie": "fixture_session=example; Max-Age=3600; Path=/; Secure; HttpOnly",
                            "Content-Type": "text/html",
                        })
                    await page.route(SITE, server)
                    await page.goto(SITE)
                    await page.route(SESSION_URL, lambda route: route.fulfill(json={"status": "assigned"}))
                    await verify_session(page)
                finally:
                    await context.close()
            self.assertEqual(seen, ["", "fixture_session=example"])

    async def test_chromium_reports_expired_sessions_and_inconclusive_workspace_status(self):
        async with async_playwright() as playwright:
            temporary = tempfile.TemporaryDirectory()
            self.addCleanup(temporary.cleanup)
            directory = temporary.name
            context = await launch(playwright.chromium, Path(directory), os.getenv("MUSE_TEST_CHROMIUM"), None, True)
            try:
                page = context.pages[0]
                for status, body, expected in ((401, {}, "needs_login"), (407, {}, "proxy_failed"),
                                               (403, {}, "session_unverified"),
                                               (200, {"status": "pending"}, "session_unverified")):
                    await page.unroute(SESSION_URL)
                    await page.route(SESSION_URL, lambda route: route.fulfill(status=status, json=body))
                    with self.assertRaisesRegex(MuseSessionError, expected):
                        await verify_session(page)
            finally:
                await context.close()

    async def test_chromium_submits_once_and_ignores_stale_video(self):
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
        async with async_playwright() as playwright:
            temporary = tempfile.TemporaryDirectory()
            self.addCleanup(temporary.cleanup)
            directory = temporary.name
            browser = await playwright.chromium.launch(executable_path=os.getenv("MUSE_TEST_CHROMIUM"))
            try:
                page = await browser.new_page()
                await page.route("https://**/*", lambda route: route.abort())
                await page.route(SITE, lambda route: route.fulfill(body=html, content_type="text/html"))
                async def serve_video(route):
                    fixture.append(route.request.url)
                    await route.fulfill(body=MP4, content_type="video/mp4")

                await page.route("https://muse.ai/new.mp4", serve_video)
                destination = Path(directory) / "result.mp4"
                receipts = []
                await create_video(page, "A red circle", destination, lambda: receipts.append("saved"), 5000,
                             [("image/png", PNG), ("image/png", PNG + b"second")])
                self.assertEqual(receipts, ["saved"])
                self.assertEqual(await page.evaluate("window.submissions"), [["A red circle", 2]])
                self.assertEqual(await page.evaluate("window.uploads"), [["reference_1.png", 0], ["reference_2.png", 1]])
                self.assertEqual(destination.read_bytes(), MP4)
                self.assertEqual(set(fixture), {"https://muse.ai/new.mp4"})
            finally:
                await browser.close()


if __name__ == "__main__":
    unittest.main()
