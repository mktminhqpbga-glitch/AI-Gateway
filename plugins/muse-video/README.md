# Muse Video worker

AI-Gateway sends jobs for the tenant model `muse-web-video` to this standalone worker over loopback. The worker uses a dedicated Chromium profile to submit prompts in Muse Web and save the resulting MP4.

## Start locally

Install the pinned dependency from this directory, then install Playwright Chromium or use an existing Chromium with `--chromium /path/to/chromium`.

```bash
python3 -m pip install -r requirements.txt
python3 -m playwright install chromium
python3 worker.py --state /path/to/private/muse-video --login
```

Complete sign-in in the Chromium window. When it finishes, press Enter in the terminal. Chromium keeps the session in `<state>/chromium`. Run the worker with the same `--state` path and proxy. If Muse asks you to sign in again, stop the worker and rerun `--login` with that same path. Run the worker on the same machine as AI-Gateway. Set `MUSE_VIDEO_PLUGIN_TOKEN` to the same private random value in both processes. The worker requires at least 24 characters.

```bash
python3 worker.py --state /path/to/private/muse-video
```

Set `MUSE_VIDEO_PLUGIN_URL=http://127.0.0.1:8765` in the AI-Gateway process, then restart AI-Gateway and choose **muse-web-video** under **Khách hàng & API**. Existing Toonflow clients continue to use their tenant API key. Use **Giá mỗi yêu cầu** for this route. The worker uses the Muse Web account already signed in to its browser profile.

For a configured network proxy, set `MUSE_VIDEO_BROWSER_PROXY` to the Chromium proxy server address. Optional authentication is read from `MUSE_VIDEO_PROXY_USER` and `MUSE_VIDEO_PROXY_PASSWORD`. Use the same configuration for sign-in and background runs. Keep the profile and worker state outside the repository.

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

## Verify

```bash
MUSE_TEST_CHROMIUM=/path/to/chromium python3 -m unittest discover -s . -v
```

The Chromium test uses a local fixture intercepted under the Muse URL. It exercises ordered uploads and reopens a profile with a synthetic session without signing in to Muse or generating paid media.

Muse composer and result selectors were adapted from [mac2API at 792b327](https://github.com/mktminhqpbga-glitch/mac2API/tree/792b3272048c605137723e07668c4783db5cd9ba). See [LICENSE.mac2API](LICENSE.mac2API).
