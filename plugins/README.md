# Official CLIProxyAPI with AI-Gateway extensions

The split deployment runs two programs. CLIProxyAPI is the official release binary and handles provider authentication and execution. AI-Gateway exposes customer APIs and sends provider requests to the private CLIProxyAPI listener.

| Component | Responsibility |
| --- | --- |
| CLIProxyAPI | Official APIs, provider configuration, OAuth, and model catalog |
| AI-Gateway customer API | Scoped keys, model grants, credit reservation, stored jobs, media, and chat attachments |
| Muse Video worker | Browser profile, sign-in, proxy, ordered references, and video delivery. See [Muse Video](muse-video/README.md). |
| Video Merge | CLIProxyAPI plugin that joins local video files in the browser. See [Ghép video](video-merge/README.md). |
| Connection test | Admin-only text, image, and video checks against CLIProxyAPI with the existing timeout |

## Try the split deployment

Use a separate state directory while validating. The existing installer and active service can continue to use the deployment on port 8317. A second process must acquire the tenant database lock before it can use the same database.

1. Install the official binary. The installer verifies the release asset against GitHub's SHA-256 digest and saves it in a directory named for the tag and platform. Use Python 3.10 or later on Linux or macOS.

   ```sh
   python3 scripts/install-official-core.py --directory "$PWD/.local/cores" --tag v8.1.15
   ```

   Omit `--tag` to download the current stable release. The command prints the absolute path of the selected binary. Previously installed tags remain available.

2. Create a separate CLIProxyAPI v8 configuration. Set `server.host` to `127.0.0.1`, use a private port such as `18317`, and set `oauth.auth-dir` to an isolated directory for the trial. Add a dedicated value under `access.api-keys` for AI-Gateway, and configure `management.secret-key` if using the management endpoints. Use distinct client, worker, and administrator keys. Start the binary printed by the installer with `-config /absolute/path/to/core-config.yaml`.

3. Build and run the extension process. Set `AI_GATEWAY_CORE_KEY` in its environment to the dedicated core key from step 2.

   ```sh
   cd backend
   go build -o ai-gateway ./cmd/gateway
   ./ai-gateway -listen 127.0.0.1:18318 -core http://127.0.0.1:18317 -state-config /absolute/path/to/isolated-gateway/config.yaml
   ```

   `-state-config` locates `tenant-platform/` and the existing Muse worker state next to the indicated file. The core and the extension can have different config directories. To enable Muse, run its launcher with the Gateway state config, including any proxy for the worker in that file. Muse Video and the connection test are enabled by default. Set `-muse-video=false` or `-connection-test=false` to switch off either integration.

4. Confirm `GET /healthz` through AI-Gateway, log into the official panel at `/management.html`, and open `/management/tenants/` for the dedicated customer panel. The extension authenticates administrative APIs against the official core. Management endpoints accept requests from localhost. Customer API requests can come from other machines when the Gateway listener is configured for LAN access.

   Open `/management/muse/` to check the worker and sign in to Muse. **Mở đăng nhập Muse Web** becomes available when the worker reports a usable desktop and session state. The page uses the same CLIProxyAPI management key.

   Verify an ordinary CLI key against `/v1/models` and a scoped customer key against `/v1/models` and `/v1/chat/completions`. Verify existing customer model grants on a copy before using any existing state. The connection test endpoint is `POST /v8/management/server/connection-test`.

## Update the official core from AI-Gateway

The managed mode owns the CLIProxyAPI process. Stop a manually started core on the same private port before starting managed mode. Keep the Gateway state and the core configuration in their respective directories.

From the repository root, after installing the initial release and building the Gateway, start it with:

```sh
./backend/ai-gateway \
  -listen 127.0.0.1:18318 \
  -core http://127.0.0.1:18317 \
  -state-config /absolute/path/to/isolated-gateway/config.yaml \
  -managed-core-config /absolute/path/to/core-config.yaml \
  -core-releases "$PWD/.local/cores" \
  -core-installer "$PWD/scripts/install-official-core.py" \
  -initial-core-tag v8.1.15
```

Set `AI_GATEWAY_CORE_KEY` as in the trial above. The managed core uses a v8 configuration with `server.host: 127.0.0.1` and the same port as `-core`. A local process lock prevents two managers from using the same config. After an upgrade, the release recorded next to that config takes precedence over `-initial-core-tag`.

Open `/management/core-update/`, enter the CLIProxyAPI management key, and click **Kiểm tra cập nhật**. When a newer stable release is available, click **Cập nhật và khởi động lại**. The Gateway verifies the published SHA-256 digest and starts the candidate with an isolated config. Before switching on the configured private port, it checks for active tenant jobs and requests through the Gateway. The Gateway continues serving its own APIs during the switch. On failure, it starts the previous core again. Keep the previous release installed for this rollback.

Use a maintenance window for calls made directly to the private core and for outstanding native video jobs whose HTTP requests have already returned. The updater preserves the installed binaries and uses the runtime configuration in place. It rolls back the binary, not changes made independently to a core configuration or credentials.

## Production cutover

The standalone Gateway currently serves tenant text, images and Muse Video. The official native video API is available to ordinary CLI keys. Tenant Grok video in the split deployment needs a way to restore the selected upstream credential across a core restart. During this phase, the split Gateway declines to open a database with an enabled tenant video route that needs the integrated deployment. Use the integrated deployment for those models, including existing Grok or Veo configurations. Before migrating live data, stop new submissions, let active jobs finish, and make a complete backup of the state directories.
