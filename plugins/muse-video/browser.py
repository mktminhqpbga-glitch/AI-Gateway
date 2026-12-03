"""Muse Video browser driver. Muse UI selectors adapted from mac2API (MIT)."""

import base64
from pathlib import Path

from playwright.sync_api import Error as PlaywrightError, sync_playwright

SITE = "https://muse.ai/thread/new"
MAX_VIDEO = 100_000_000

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
VIDEO_SOURCES = """() => [...document.querySelectorAll(
  '[data-testid^="hatch-chat-attachment-presentation-"] video, video[data-testid^="hatch-chat-attachment-presentation-"], div[class*="hatch-agent-bubble-bg"] video'
)].filter(el => !el.closest('form,div[class*="chat-user-bubble"],div[class*="group/msg"]'))
 .map(el => el.currentSrc || el.src).filter(Boolean)"""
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


def launch(chromium, profile, executable, proxy, headless):
    options = {"headless": headless}
    if executable:
        options["executable_path"] = executable
    if proxy:
        options["proxy"] = proxy
    return chromium.launch_persistent_context(str(profile), **options)


def sign_in(profile, executable, proxy):
    with sync_playwright() as playwright:
        context = launch(playwright.chromium, profile, executable, proxy, False)
        try:
            page = context.pages[0] if context.pages else context.new_page()
            page.goto(SITE, wait_until="domcontentloaded")
            input("Complete sign-in in Chromium, then press Enter here to save and close the profile. ")
        finally:
            context.close()


def create_video(page, prompt, destination: Path, before_submit, timeout_ms):
    page.goto(SITE, wait_until="domcontentloaded", timeout=30_000)
    composer = page.wait_for_function(COMPOSER, timeout=30_000).as_element()
    if composer is None:
        raise RuntimeError("Muse composer not ready")
    composer.fill(prompt)
    send = page.wait_for_function(SEND, arg=composer, timeout=10_000).as_element()
    if send is None:
        raise RuntimeError("Muse Send unavailable")

    previous = page.evaluate(VIDEO_SOURCES)
    before_submit()
    send.click(timeout=10_000)
    source = page.wait_for_function(
        f"previous => ({VIDEO_SOURCES})().find(src => !previous.includes(src)) || null",
        arg=previous, timeout=timeout_ms,
    ).json_value()
    temporary = destination.with_suffix(".part")
    try:
        try:
            encoded = page.evaluate(DOWNLOAD, {"src": source, "maxBytes": MAX_VIDEO, "timeout": 45_000})
        except PlaywrightError:
            # Some video URLs are only downloadable through the result card.
            button = page.evaluate_handle("""src => {
              const video = [...document.querySelectorAll("video")].find(el => (el.currentSrc || el.src) === src);
              const card = video?.closest('[data-testid^="hatch-chat-attachment-presentation-"]');
              const group = card?.closest('[class*="group/widget-presentation"]') || card;
              return [...(group?.querySelectorAll('button,[role="button"]') || [])]
                .find(el => /download|tải xuống|下载|下載/i.test(el.getAttribute("aria-label") || ""));
            }""", source).as_element()
            if button is None:
                raise
            with page.expect_download(timeout=20_000) as pending:
                button.click(timeout=5_000)
            pending.value.save_as(temporary)
        else:
            temporary.write_bytes(base64.b64decode(encoded, validate=True))

        with temporary.open("rb") as video:
            header = video.read(12)
        if len(header) < 12 or header[4:8] != b"ftyp" or temporary.stat().st_size > MAX_VIDEO:
            raise RuntimeError("Muse did not return a supported MP4")
        temporary.replace(destination)
    finally:
        temporary.unlink(missing_ok=True)


def run_video(profile, executable, proxy, prompt, destination, before_submit, timeout_ms):
    with sync_playwright() as playwright:
        context = launch(playwright.chromium, profile, executable, proxy, True)
        try:
            page = context.pages[0] if context.pages else context.new_page()
            create_video(page, prompt, destination, before_submit, timeout_ms)
        finally:
            context.close()
