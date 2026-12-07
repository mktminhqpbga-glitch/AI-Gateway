# Muse Video worker

AI-Gateway sends jobs for the tenant model `muse-web-video` to this standalone worker over loopback. The worker uses a dedicated Chromium profile to submit prompts in Muse Web and save the resulting MP4.

## Start the worker on Mac or Linux

In the local AI-Gateway management panel, select **OAuth → Add Muse Video account → Open Muse Web login**. AI-Gateway starts the worker from the installed repository, then opens Muse for sign-in. The split deployment offers the same button at `/management/muse/`. This requires Python 3.10 or later and a desktop session on the worker machine. On Mac, the launcher can use an installed Google Chrome or Chromium. Otherwise it installs Playwright Chromium during first-time setup.

The managed worker reuses its saved local port when available and picks a free port if another app owns it. The worker continues running through a Gateway restart, and Gateway starts it again if needed. Its browser profile, job history, pairing token and startup log (`worker-start.log`) are stored in `muse-video/` beside the active config.

When updating the worker, let active jobs finish, then restart the worker from
the updated source with the same Gateway config and state directory.

To start the worker manually, run the following from the repository in a Terminal on the worker's desktop. Use the same config file as the running Gateway.

```bash
python3 plugins/muse-video/start.py /path/to/ai-gateway/config.yaml
```

The launcher prepares a private Python environment and uses the installed Chromium or sets up Playwright Chromium. To choose an existing Chrome or Chromium executable, add `--chromium /path/to/executable`. Keep the Terminal open while using Muse. Running the command again reuses the installed dependencies and session profile.

The manual launcher uses `127.0.0.1:8765` by default. The account dialog refreshes automatically and offers **Open Muse Web login** when the worker is ready to open a window.

For deployments that already set `MUSE_VIDEO_PLUGIN_URL` and `MUSE_VIDEO_PLUGIN_TOKEN`, those settings take precedence. Start the worker with the matching `MUSE_VIDEO_PLUGIN_TOKEN` and its existing `--state` directory if that deployment stores its profile elsewhere.

With `--gateway-config`, the worker reads AI-Gateway's saved `requests.proxy-url` at startup. The visible login window, the session check and the headless video browser use that same route. HTTP and SOCKS5 proxies, including authenticated SOCKS5, use the mac2API loopback relay. The worker stops with an error if the configured proxy cannot be set up. Restart the worker to pick up a proxy change in AI-Gateway.

To set a worker-specific proxy, set `MUSE_VIDEO_BROWSER_PROXY`, with optional `MUSE_VIDEO_PROXY_USER` and `MUSE_VIDEO_PROXY_PASSWORD`. This overrides the saved Gateway proxy. Run without `--gateway-config` for a standalone worker. Keep the profile and worker state outside the repository.

## Sign in from AI-Gateway

Open the management panel locally and go to **OAuth → Add Muse Video account → Open Muse Web login**. Sign in within the Chromium window that opens on the worker machine, then close the window. The worker checks the session before the panel shows **Ready**. It also checks a saved profile when restarted. A worker launched without a Linux desktop can process jobs with a valid saved profile. The panel explains that opening a new sign-in window requires a desktop session.

After signing in, select **muse-web-video** in **Khách hàng & API** and use **Giá mỗi yêu cầu** for this route. Toonflow uses the tenant API key. The worker uses the Muse Web account signed in to its browser profile.

## Behavior

The default is a new Muse conversation for each job. To reuse a conversation,
set `MUSE_VIDEO_PLUGIN_THREADS` in the Gateway process to a JSON object mapping
customer key IDs to private Muse thread URLs:

```bash
export MUSE_VIDEO_PLUGIN_THREADS='{"CUSTOMER_KEY_ID":"https://muse.ai/thread/THREAD_ID"}'
```

Fetch the key ID from `GET /v1/tenant/usage` authenticated with the customer key.
Clients select the bound conversation with `"muse_conversation": "existing"` in
the video request. The same thread cannot be assigned to multiple keys. The
signed-in worker profile must have access to the configured thread. The worker
checks that it reached that thread before sending and adds a short tracking
marker to distinguish the new result from historical videos.

The worker accepts text-to-video and up to seven PNG, JPEG or WebP reference images per request, with a combined limit of 20 MB. Upload images using `POST /v1/tenant/media` with the customer key. Pass the resulting IDs in the order you want, for example `"references": ["<first-media-id>", "<second-media-id>"]`. The worker waits for each image to appear in the composer before uploading the next one. In the prompt, `[image1]` is the first attachment, `[image2]` is the second, and so on. If the prompt does not say otherwise, the worker asks Muse to use the first image as the opening frame. Duration, ratio and resolution are included in the prompt as preferences. Muse controls the delivered dimensions and duration. The worker saves the new MP4 in its state directory and AI-Gateway copies it into its scoped media store. The worker state contains prompts, uploaded references and output files, so use a private directory and apply your local retention policy.

The worker binds to `127.0.0.1` and accepts one browser job at a time. A duplicate ID with the same prompt retrieves the existing job. The worker records submission before clicking Send. If Chromium is interrupted after that point and the MP4 is unavailable, the job is marked unknown for review, with any automatic resubmission disabled.

The worker opens a job tab on demand. The ordinary tab starts a fresh Muse
conversation for each new job and closes after 30 seconds without a job. The
timer starts after generation and download finish and resets if the tab receives
another job. An explicit `existing` request keeps a separate tab for its bound
conversation. A later request for that same conversation reuses that tab. Retained
tabs are released when the worker stops or opens a new sign-in session.

## Verify

```bash
MUSE_TEST_CHROMIUM=/path/to/chromium python3 -m unittest discover -s . -v
```

The Chromium test uses a local fixture intercepted under the Muse URL. It exercises ordered uploads and reopens a profile with a synthetic session without signing in to Muse or generating paid media.

The Muse composer, result selectors, proxy relay and session status check follow [mac2API at 792b327](https://github.com/mktminhqpbga-glitch/mac2API/tree/792b3272048c605137723e07668c4783db5cd9ba). See [LICENSE.mac2API](LICENSE.mac2API).
