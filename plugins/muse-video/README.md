# Muse Video worker

AI-Gateway sends jobs for the tenant model `muse-web-video` to this standalone worker over loopback. The worker opens headless Chromium, submits a prompt in a new Muse Web conversation and saves the new MP4. The worker is independent of the mac2API application and uses a dedicated Chromium profile.

## Start locally

Install the pinned dependency from this directory, then install Playwright Chromium or use an existing Chromium with `--chromium /path/to/chromium`.

```bash
python3 -m pip install -r requirements.txt
python3 -m playwright install chromium
python3 worker.py --state /path/to/private/muse-video --gateway-config /path/to/ai-gateway/config.yaml --login
```

Complete sign-in in the Chromium window. When it finishes, press Enter in the terminal. Chromium keeps the session in `<state>/chromium`. Run the worker with the same `--state` path and proxy. If Muse asks you to sign in again, stop the worker and rerun `--login` with that same path. Run the worker on the same machine as AI-Gateway. Set `MUSE_VIDEO_PLUGIN_TOKEN` to the same private random value in both processes. The worker requires at least 24 characters.

```bash
python3 worker.py --state /path/to/private/muse-video --gateway-config /path/to/ai-gateway/config.yaml
```

Set `MUSE_VIDEO_PLUGIN_URL=http://127.0.0.1:8765` in the AI-Gateway process, then restart AI-Gateway and choose **muse-web-video** under **Khách hàng & API**. Existing Toonflow clients continue to use their tenant API key. Use **Giá mỗi yêu cầu** for this route. The worker uses the Muse Web account already signed in to its browser profile.

With `--gateway-config`, the worker reads AI-Gateway's saved `requests.proxy-url` at startup. The visible login window, the session check and the headless video browser use that same route. HTTP and SOCKS5 proxies, including authenticated SOCKS5, use the mac2API loopback relay. The worker stops with an error if the configured proxy cannot be set up. Restart the worker to pick up a proxy change in AI-Gateway.

To set a worker-specific proxy, set `MUSE_VIDEO_BROWSER_PROXY`, with optional `MUSE_VIDEO_PROXY_USER` and `MUSE_VIDEO_PROXY_PASSWORD`. This overrides the saved Gateway proxy. Run without `--gateway-config` for a standalone worker. Keep the profile and worker state outside the repository.

## Sign in from AI-Gateway

With the worker running on a machine with a desktop session, open the management panel locally and go to **OAuth → Add Muse Video account → Open Muse Web login**. A Chromium window opens on the machine that runs the worker. Sign in and close that window to save the profile. The worker reopens the profile and checks the Muse session before the panel shows **Ready**. An expired session, a proxy failure and an unverified workspace have separate messages. The browser keeps its session in the worker's profile across restarts. If a video is in progress, the login window opens when that job releases the profile. The terminal `--login` flow above also works when the worker is stopped.

## Behavior

The worker accepts text-to-video and up to seven PNG, JPEG or WebP reference images per request, with a combined limit of 20 MB. Upload images using `POST /v1/tenant/media` with the customer key. Pass the resulting IDs in the order you want, for example `"references": ["<first-media-id>", "<second-media-id>"]`. The worker waits for each image to appear in the composer before uploading the next one. In the prompt, `[image1]` is the first attachment, `[image2]` is the second, and so on. If the prompt does not say otherwise, the worker asks Muse to use the first image as the opening frame. Duration, ratio and resolution are included in the prompt as preferences. Muse controls the delivered dimensions and duration. The worker saves the new MP4 in its state directory and AI-Gateway copies it into its scoped media store. The worker state contains prompts, uploaded references and output files, so use a private directory and apply your local retention policy.

The worker binds to `127.0.0.1` and accepts one browser job at a time. A duplicate ID with the same prompt retrieves the existing job. The worker records submission before clicking Send. If Chromium is interrupted after that point and the MP4 is unavailable, the job is marked unknown for review, with any automatic resubmission disabled.

## Verify

```bash
MUSE_TEST_CHROMIUM=/path/to/chromium python3 -m unittest discover -s . -v
```

The Chromium test uses a local fixture intercepted under the Muse URL. It exercises ordered uploads and reopens a profile with a synthetic session without signing in to Muse or generating paid media.

The Muse composer, result selectors, proxy relay and session status check follow [mac2API at 792b327](https://github.com/mktminhqpbga-glitch/mac2API/tree/792b3272048c605137723e07668c4783db5cd9ba). See [LICENSE.mac2API](LICENSE.mac2API).
