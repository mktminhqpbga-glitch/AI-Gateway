"""Muse Video browser driver. Muse UI selectors adapted from mac2API (MIT)."""

import asyncio
import base64
from contextlib import suppress
from pathlib import Path
import re
from secrets import token_hex
from tempfile import TemporaryDirectory
import time
from urllib.parse import urlsplit

from playwright.async_api import Error as PlaywrightError, async_playwright

THREAD_SITE = "https://muse.ai/thread/"
SITE = THREAD_SITE + "new"
SESSION_URL = "https://muse.ai/api/session"
THREAD_ID = re.compile(r"^[A-Za-z0-9][A-Za-z0-9_-]{0,127}$")
MAX_VIDEO = 100_000_000
IDLE_SECONDS = 30

# Scope the composer and Send button to the current input, away from history.
COMPOSER = """() => {
  if (!["muse.ai", "www.muse.ai"].includes(location.hostname)) return null;
  const hidden = el => !el.getClientRects().length || getComputedStyle(el).visibility !== "visible";
  if (document.querySelector('[data-hatch-shell-hydration-state]:not([data-hatch-shell-hydration-state="hydrated"])')) return null;
  return [...document.querySelectorAll("textarea")].find(el => !hidden(el) && !el.disabled &&
    !el.readOnly && !el.closest('aside,nav,dialog,[inert],[role=dialog],[aria-disabled=true],div[class*="chat-user-bubble"],div[class*="group/msg"],div[class*="hatch-chat-groupable-bubble"]')) || null;
}"""
SEND = """composer => {
  const name = /^(?:send(?: message)?|gửi(?: tin nhắn)?|发送(?:消息)?|傳送(?:訊息)?|發送(?:訊息)?)$/iu;
  const id = /^(?:hatch-composer-send-button|composer-send-button|send-button)$/i;
  for (let p = composer.parentElement; p && p !== document.body; p = p.parentElement) {
    const button = [...p.querySelectorAll('button,[role="button"]')].find(el =>
      el.getClientRects().length && getComputedStyle(el).visibility !== "hidden" &&
      !el.disabled && !el.closest('[inert],[aria-disabled=true],div[class*="chat-user-bubble"],div[class*="group/msg"],div[class*="hatch-chat-groupable-bubble"]') &&
      (id.test(el.getAttribute("data-testid") || "") ||
        name.test((el.getAttribute("aria-label") || el.innerText || "").trim())));
    if (button) return button;
    if (p.matches('form,main,[role="main"]')) break;
  }
  return null;
}"""
# Mac2API uploads one file at a time, waiting for each composer preview.
COMPOSER_ROOTS = """
  const composer = (""" + COMPOSER + """)();
  if (!composer) return [];
  const form = composer.closest("form");
  if (form) return [form];
  const roots = [];
  for (let el = composer.parentElement; el && el !== document.body && roots.length < 4; el = el.parentElement) {
    roots.push(el);
  }
  return roots;
"""
FILE_INPUT = """() => {
  const roots = (() => {""" + COMPOSER_ROOTS + """})();
  for (const root of roots) {
    const input = root.querySelector('input[type="file"]:not([disabled])');
    if (input) return input;
  }
  return null;
}"""
ATTACHMENTS = """(readyOnly) => {
  const roots = (() => {""" + COMPOSER_ROOTS + r"""})();
  const messages = 'div[class*="chat-user-bubble"],div[class*="group/msg"],div[class*="hatch-chat-groupable-bubble"]';
  const cardSelector = '[data-testid^="hatch-composer-attachment"],[data-testid*="attachment-preview"]';
  const removeLabel = /^(?:remove (?:attachment|image|file)|xóa (?:tệp đính kèm|ảnh)|移除附件|删除附件|移除圖片|移除圖片附件)/iu;
  const uploading = '[aria-busy=true],[data-uploading=true]';
  for (const root of roots) {
    const buttons = [...root.querySelectorAll('button[aria-label],button[title]')].filter(el =>
      !el.closest(messages) && removeLabel.test(el.getAttribute('aria-label') || el.title || ''));
    const previews = [...root.querySelectorAll('img')].filter(el => {
      if (el.closest(messages) || !el.getClientRects().length) return false;
      return el.closest(cardSelector) || /^(blob:|data:image\/)/i.test(el.currentSrc || el.src);
    });
    if (buttons.length || previews.length) {
      const isReady = el => !el.closest(uploading);
      const readyPreviews = readyOnly ? previews.filter(el => isReady(el) && el.complete && el.naturalWidth > 0) : previews;
      const previewCount = new Set(readyPreviews.map(el => el.closest(cardSelector) || el)).size;
      if (previews.length) return previewCount;
      return readyOnly ? buttons.filter(isReady).length : buttons.length;
    }
  }
  return 0;
}"""
IMAGE_EXTENSIONS = {"image/png": ".png", "image/jpeg": ".jpg", "image/webp": ".webp"}
VIDEO_SOURCES = """({marker, threadId} = {}) => {
  let message = null;
  if (marker) {
    if (location.protocol !== "https:" || !["muse.ai", "www.muse.ai"].includes(location.host) ||
        location.pathname.replace(/\\/$/, "") !== "/thread/" + threadId) return [];
    message = [...document.querySelectorAll('div[class*="chat-user-bubble"]')]
      .find(el => el.textContent.includes(marker));
    if (!message) return [];
  }
  return [...document.querySelectorAll(
    '[data-testid^="hatch-chat-attachment-presentation-"] video, video[data-testid^="hatch-chat-attachment-presentation-"], div[class*="hatch-agent-bubble-bg"] video'
  )].filter(el => !el.closest('form,div[class*="chat-user-bubble"],div[class*="group/msg"]') &&
    (!message || message.compareDocumentPosition(el) & Node.DOCUMENT_POSITION_FOLLOWING))
   .map(el => el.currentSrc || el.src).filter(Boolean);
}"""
DOWNLOAD = """async ({src, maxBytes, timeout}) => {
  const url = new URL(src, location.href);
  if (!["https:", "blob:"].includes(url.protocol)) throw new Error("Unexpected video URL");
  const response = await fetch(url, {signal: AbortSignal.timeout(timeout)});
  if (!response.ok || !response.body) throw new Error("Video unavailable");
  const reader = response.body.getReader();
  const chunks = [];
  let size = 0;
  try {
    while (true) {
      const {done, value} = await reader.read();
      if (done) break;
      size += value.length;
      if (size > maxBytes) {
        await reader.cancel();
        throw new Error("Video too large");
      }
      chunks.push(value);
    }
  } finally {
    reader.releaseLock();
  }
  const strings = [];
  for (const chunk of chunks) {
    for (let i = 0; i < chunk.length; i += 32768) {
      strings.push(String.fromCharCode(...chunk.subarray(i, i + 32768)));
    }
  }
  return btoa(strings.join(""));
}"""


class MuseSessionError(RuntimeError):
    def __init__(self, state):
        super().__init__(state)
        self.state = state


async def open_muse_page(page, url, timeout):
    try:
        response = await page.goto(url, wait_until="domcontentloaded", timeout=timeout)
    except PlaywrightError as error:
        if any(code in str(error) for code in ("ERR_PROXY_", "ERR_TUNNEL_", "ERR_NO_SUPPORTED_PROXIES",
                                                "ERR_INVALID_AUTH_CREDENTIALS", "ERR_SOCKS_")):
            raise MuseSessionError("proxy_failed") from None
        raise
    if response is not None and response.status == 407:
        raise MuseSessionError("proxy_failed")
    return response


async def verify_session(page):
    # Match mac2API's session check. The browser sends and updates its own cookies.
    try:
        response = await open_muse_page(page, SESSION_URL, 15_000)
    except PlaywrightError:
        raise MuseSessionError("session_unverified") from None
    if response is None or response.url != SESSION_URL:
        raise MuseSessionError("session_unverified")
    if response.status == 401:
        raise MuseSessionError("needs_login")
    if response.status != 200:
        raise MuseSessionError("session_unverified")
    try:
        session = await response.json()
    except (ValueError, PlaywrightError):
        raise MuseSessionError("session_unverified") from None
    if not isinstance(session, dict) or session.get("status") != "assigned":
        raise MuseSessionError("session_unverified")


def launch(chromium, profile, executable, proxy, headless):
    options = {"headless": headless}
    if executable:
        options["executable_path"] = executable
    if proxy:
        options["proxy"] = proxy
    return chromium.launch_persistent_context(str(profile), **options)


async def sign_in(profile, executable, proxy, window_opened=None):
    async with async_playwright() as playwright:
        context = await launch(playwright.chromium, profile, executable, proxy, False)
        try:
            page = context.pages[0] if context.pages else await context.new_page()
            await open_muse_page(page, SITE, 30_000)
            if window_opened is None:
                await asyncio.to_thread(input, "Complete sign-in in Chromium, then press Enter here to save and close the profile. ")
            else:
                window_opened()
                await page.wait_for_event("close", timeout=10 * 60 * 1000)
        finally:
            await context.close()


async def check_profile(profile, executable, proxy):
    async with async_playwright() as playwright:
        context = await launch(playwright.chromium, profile, executable, proxy, True)
        try:
            await verify_session(context.pages[0] if context.pages else await context.new_page())
        finally:
            await context.close()


async def attach_images(page, references, directory):
    initial = await page.evaluate(ATTACHMENTS, False)
    if initial:
        raise RuntimeError("Muse composer has attachments from an earlier request")
    deadline = time.monotonic() + 45
    for number, (mime, data) in enumerate(references, 1):
        path = directory / f"reference_{number}{IMAGE_EXTENSIONS[mime]}"
        path.write_bytes(data)
        remaining = max(1, int((deadline - time.monotonic()) * 1000))
        input_element = (await page.wait_for_function(FILE_INPUT, timeout=remaining)).as_element()
        if input_element is None:
            raise RuntimeError("Muse file input unavailable")
        await input_element.set_input_files(path, timeout=remaining)
        remaining = max(1, int((deadline - time.monotonic()) * 1000))
        await page.wait_for_function(
            f"number => ({ATTACHMENTS})(true) === number && ({ATTACHMENTS})(false) === number",
            arg=number, timeout=remaining,
        )


def valid_thread_id(thread_id):
    return isinstance(thread_id, str) and THREAD_ID.fullmatch(thread_id) is not None and thread_id.lower() != "new"


def verify_thread(page, thread_id):
    if not thread_id:
        return
    current = urlsplit(page.url)
    if current.scheme != "https" or current.netloc not in ("muse.ai", "www.muse.ai") or \
            current.path.rstrip("/") != "/thread/" + thread_id:
        raise RuntimeError("Muse did not open the configured conversation")


async def create_video(page, prompt, destination: Path, before_submit, timeout_ms, references=(), thread_id=""):
    with TemporaryDirectory(prefix="references-", dir=destination.parent) as directory:
        await submit_video(page, prompt, destination, before_submit, timeout_ms, references, Path(directory), thread_id)


async def submit_video(page, prompt, destination, before_submit, timeout_ms, references, directory, thread_id):
    if thread_id and not valid_thread_id(thread_id):
        raise ValueError("invalid Muse conversation ID")
    await open_muse_page(page, THREAD_SITE + thread_id if thread_id else SITE, 30_000)
    verify_thread(page, thread_id)
    composer = (await page.wait_for_function(COMPOSER, timeout=30_000)).as_element()
    if composer is None:
        raise RuntimeError("Muse composer not ready")
    if references:
        await attach_images(page, references, directory)
        composer = (await page.wait_for_function(COMPOSER, timeout=10_000)).as_element()
        if composer is None:
            raise RuntimeError("Muse composer not ready after upload")
    elif await page.evaluate(ATTACHMENTS, False):
        raise RuntimeError("Muse composer has attachments from an earlier request")
    # In an existing conversation, identify this user message even if older media loads after Send.
    marker = "[AI-Gateway: " + token_hex(8) + "]" if thread_id else ""
    if marker:
        prompt += "\n\nTracking marker (do not include in the video): " + marker
    await composer.fill(prompt)
    send = (await page.wait_for_function(SEND, arg=composer, timeout=10_000)).as_element()
    if send is None:
        raise RuntimeError("Muse Send unavailable")

    previous = await page.evaluate(VIDEO_SOURCES, {})
    if await page.evaluate(ATTACHMENTS, True) != len(references) or await page.evaluate(ATTACHMENTS, False) != len(references):
        raise RuntimeError("Muse attachments changed before submission")
    verify_thread(page, thread_id)
    before_submit()
    await send.click(timeout=10_000)
    result = await page.wait_for_function(
        f"({{previous, marker, threadId}}) => ({VIDEO_SOURCES})({{marker, threadId}})"
        ".find(src => !previous.includes(src)) || null",
        arg={"previous": previous, "marker": marker, "threadId": thread_id}, timeout=timeout_ms,
    )
    source = await result.json_value()
    temporary = destination.with_suffix(".part")
    try:
        try:
            encoded = await page.evaluate(DOWNLOAD, {"src": source, "maxBytes": MAX_VIDEO, "timeout": 45_000})
        except PlaywrightError:
            # Some video URLs are only downloadable through the result card.
            button = (await page.evaluate_handle("""src => {
              const video = [...document.querySelectorAll("video")].find(el => (el.currentSrc || el.src) === src);
              const card = video?.closest('[data-testid^="hatch-chat-attachment-presentation-"]');
              const group = card?.closest('[class*="group/widget-presentation"]') || card;
              return [...(group?.querySelectorAll('button,[role="button"]') || [])]
                .find(el => /download|tải xuống|下载|下載/i.test(el.getAttribute("aria-label") || ""));
            }""", source)).as_element()
            if button is None:
                raise
            async with page.expect_download(timeout=20_000) as pending:
                await button.click(timeout=5_000)
            download = await pending.value
            await download.save_as(temporary)
        else:
            temporary.write_bytes(base64.b64decode(encoded, validate=True))

        with temporary.open("rb") as video:
            header = video.read(12)
        if len(header) < 12 or header[4:8] != b"ftyp" or temporary.stat().st_size > MAX_VIDEO:
            raise RuntimeError("Muse did not return a supported MP4")
        temporary.replace(destination)
    finally:
        temporary.unlink(missing_ok=True)


class MuseJobBrowser:
    """Keep the ordinary job tab warm and reserve retained tabs by thread ID."""

    def __init__(self, profile, executable, proxy, idle_seconds=IDLE_SECONDS):
        self.profile = profile
        self.executable = executable
        self.proxy = proxy
        self.idle_seconds = idle_seconds
        self.playwright = None
        self.context = None
        self.pages = {}
        self.idle = None
        self.lock = asyncio.Lock()

    async def run(self, prompt, destination, before_submit, timeout_ms, references=(), thread_id=""):
        if thread_id and not valid_thread_id(thread_id):
            raise ValueError("invalid Muse conversation ID")
        try:
            async with self.lock:
                if not thread_id:
                    self.cancel_idle()
                page = await self.page_for(thread_id)
            await verify_session(page)
            # New jobs still navigate to /thread/new, even when reusing the tab.
            await create_video(page, prompt, destination, before_submit, timeout_ms, references, thread_id)
        except Exception:
            async with self.lock:
                await self.close_page(thread_id)
            raise
        if not thread_id:
            self.idle = asyncio.create_task(self.expire_ordinary_page())

    async def page_for(self, thread_id):
        if self.context is not None and not self.context.pages:
            await self.close_context()
        if self.context is None:
            self.playwright = await async_playwright().start()
            try:
                self.context = await launch(self.playwright.chromium, self.profile, self.executable, self.proxy, True)
            except BaseException:
                await self.close_context()
                raise
        page = self.pages.get(thread_id)
        if page is None or page.is_closed():
            unopened = self.context.pages if not self.pages else []
            page = unopened[0] if unopened else await self.context.new_page()
            self.pages[thread_id] = page
        return page

    def cancel_idle(self):
        if self.idle is not None:
            self.idle.cancel()
            self.idle = None

    async def expire_ordinary_page(self):
        await asyncio.sleep(self.idle_seconds)
        async with self.lock:
            self.idle = None
            await self.close_page("")

    async def close_page(self, thread_id):
        page = self.pages.pop(thread_id, None)
        if page is not None and not page.is_closed():
            with suppress(PlaywrightError):
                await page.close()
        self.pages = {key: page for key, page in self.pages.items() if not page.is_closed()}
        if not self.pages:
            await self.close_context()

    async def close_context(self):
        self.pages.clear()
        context, self.context = self.context, None
        playwright, self.playwright = self.playwright, None
        if context is not None:
            with suppress(PlaywrightError):
                await context.close()
        if playwright is not None:
            with suppress(PlaywrightError):
                await playwright.stop()

    async def close(self):
        async with self.lock:
            self.cancel_idle()
            await self.close_context()
