# AI-Gateway — CPAMC + CLIProxyAPI (bản hợp nhất)

Repository này lưu **mã nguồn** của hệ thống quản trị CPAMC và backend CLIProxyAPI dùng chung trên máy Mac.

- **CPAMC:** mã React/TypeScript tại `src/`, chạy giao diện quản trị, quản lý provider, plugin, model và khách hàng API.
- **CLIProxyAPI:** mã Go tại [`backend/`](backend/), phục vụ API `/v1`, quản trị, xác thực, định tuyến và tenant API.
- **Triển khai hiện tại:** backend phục vụ giao diện CPAMC từ `http://127.0.0.1:8317/management.html`; **không cần chạy** Vite Preview cổng 6969.
- **Build UI:** `bun install && bun run build`; sau đó chép `dist/index.html` vào thư mục `static/management.html` của CLIProxyAPI runtime.
- **Build backend:** dùng Go 1.26.11 trở lên và chạy `cd backend && go build -o cli-proxy-api ./cmd/server`. Quản lý cấu hình và dữ liệu chạy trong runtime riêng.
- **Toonflow:** Dùng cùng commit cho plugin và backend. [Cấu hình Toonflow](integrations/toonflow/README.md).
- **Muse HTTP và Studio** — [Nhập nhiều tài khoản, chia việc và theo dõi quota](docs/muse-direct-studio.vi.md).
- **3proxy:** Tùy chọn dùng SOCKS5 nội bộ cho kết nối tới nhà cung cấp và Muse Video. [Cấu hình 3proxy](integrations/3proxy/README.md).

**OAuth Antigravity:** đặt `CLIPROXY_ANTIGRAVITY_OAUTH_CLIENT_ID` và
`CLIPROXY_ANTIGRAVITY_OAUTH_CLIENT_SECRET` của OAuth client được cấp quyền trong
môi trường của tiến trình Gateway hoặc trong tệp `.env` tại thư mục Gateway
được khởi chạy. Nếu dùng trình giám sát, đặt tệp tại `runtime/.env` của lần
triển khai đó. Dùng client hỗ trợ callback `http://localhost:51121/oauth-callback`
rồi khởi động lại Gateway và bắt đầu phiên đăng nhập mới.

Xem [bản đồ đầu vào và đầu ra](docs/luong-dau-vao-dau-ra.md) cho Toonflow, API khách hàng, Muse và bảng quản trị.

**Bảo mật:** không đưa API Key, cookie, OAuth credentials, cấu hình `config.yaml` thực, tenant database hoặc dữ liệu runtime lên GitHub. Đây là mã nguồn, **không phải bản sao dữ liệu máy Mac**.

---

<div align="center">

<img src="./logo.jpg" alt="CLI Proxy API" width="144">

# CLI Proxy API Management Center

**Your proxy, at a glance. Your configuration, in control.**

A lightweight Web UI for CLI Proxy API.<br>
Manage providers, credentials, quotas, and logs — from a single HTML file.

[![Backend: v8](https://img.shields.io/badge/Backend-v8-5865F2?style=flat-square)](https://github.com/router-for-me/CLIProxyAPI)
[![Single-file build](https://img.shields.io/badge/Build-single_HTML-0F766E?style=flat-square)](#deployment)
[![License: MIT](https://img.shields.io/badge/License-MIT-64748B?style=flat-square)](LICENSE)

**English** · [简体中文](README_CN.md)

[Get started](#quick-start) · [Features](#features) · [Development](#development) · [Releases](https://github.com/router-for-me/Cli-Proxy-API-Management-Center/releases)

</div>

---

## One place to manage your instance

From everyday configuration to troubleshooting, keep the essentials close at hand.

| Configure | Connect | Observe |
| --- | --- | --- |
| Edit settings visually or in YAML, with a diff before saving. | Manage provider keys, auth files, and OAuth flows. | Check instance status, provider quotas, and request logs. |

**Single-file deployment** · **Responsive layout** · **Four UI languages**

> [!IMPORTANT]
> Requires **CLI Proxy API ≥ 8.0.0**; the latest v8 release is recommended. This repository is the management UI, not the proxy — it does not forward traffic. It uses the **v8 Management API** (`/v8/management`) and v8 configuration layout, with no v0 fallback. Plugin resources and custom extensions retain their backend-declared paths.

## Quick start

The UI is bundled with [CLI Proxy API](https://github.com/router-for-me/CLIProxyAPI). No separate frontend deployment is needed for the standard setup.

1. Start your CLI Proxy API service.
2. Open `http://<host>:<api_port>/management.html`.
3. Enter your **management key** and connect.

The API address is detected from the page URL and can be changed manually.

> [!NOTE]
> The **management key** signs you into this UI. Client keys in `access.api-keys` authorize requests to the proxy — they are not interchangeable.

<details>
<summary><strong>Connection settings & remote access</strong></summary>

The UI accepts addresses such as `localhost:8317`, `https://example.com:8317`, or `http://example.com:8317/v8/management`; the management suffix is removed automatically.

Management requests use `Authorization: Bearer <MANAGEMENT_KEY>`. Remote access may require `management.allow-remote: true` on the server. See the [backend documentation](https://github.com/router-for-me/CLIProxyAPI) for authentication rules and server-side limits.

</details>

<details>
<summary><strong>Upgrading from v7</strong></summary>

Upgrade the backend first and back up `config.yaml`. The backend returns the v8 configuration layout on reads; a successful v8 configuration write migrates the stored file. The editor only writes v8 fields:

- `access.api-keys`: client keys for accessing the proxy.
- Top-level `api-keys`: upstream provider groups.

</details>

## Features

| Area | What you can do |
| --- | --- |
| **Dashboard** | See connection status, server version, build date, and model availability at a glance. |
| **Configuration** | Edit common settings and client keys visually, or use the YAML editor with search, highlighting, and a save diff preview. |
| **AI providers** | Configure Gemini, Codex, Claude, Vertex, and OpenAI-compatible providers; manage keys, headers, proxies, and model mappings. |
| **Auth files & OAuth** | Upload, download, and organize credentials; connect supported providers with OAuth or device flows; manage model aliases and exclusions. |
| **Quotas** | Inspect quota and usage information for supported providers, including Claude, Antigravity, Codex, Kimi, and xAI/Grok. |
| **Logs** | Follow logs with auto-refresh, search, hide management traffic, and download request error logs. |
| **Plugins** | Access plugin management when the connected backend advertises support. |
| **System** | Check for updates, inspect available models, and clear local login data. |

Supports **English, 简体中文, 繁體中文, and Русский**, with browser-language detection and a manual language switch. Responsive layouts support desktop, tablet, and mobile use in modern Chrome, Firefox, Safari, and Edge.

## Deployment

To build your own single-file UI, use **Bun 1.4.3**:

```bash
bun install --frozen-lockfile
bun run build
```

The output is **`dist/index.html`**, with JavaScript, CSS, and bundled assets inlined. The release workflow renames it to `management.html` for backend hosting.

Use `bun run preview` to preview locally. Prefer an HTTP server over opening the file via `file://`, which can encounter browser CORS restrictions.

<details>
<summary><strong>Release details</strong></summary>

- Tags matching `vX.Y.Z` trigger [the release workflow](.github/workflows/release.yml).
- The UI version is injected at build time from `VERSION`, then git tags, then the package version, with `dev` as the final fallback.
- Hash routing and an ES2020 build target keep deployment simple.

</details>

## Development

```bash
bun install --frozen-lockfile
bun run dev
```

Open `http://localhost:5173` and connect to your backend instance.

**Built with** React 19 · TypeScript 6 · Vite 8 · Zustand · Axios · React Router 7 · Motion · CodeMirror 6 · SCSS Modules · i18next.

| Command | Purpose |
| --- | --- |
| `bun run dev` | Start the Vite dev server |
| `bun run build` | TypeScript compilation + production build |
| `bun run preview` | Serve the build locally |
| `bun run test` | Run Bun tests |
| `bun run lint` | Run ESLint; warnings are not treated as failures |
| `bun run type-check` | Run `tsc --noEmit` |
| `bun run verify` | Run tests, lint, and build |
| `bun run format` | Format source files with Prettier |

Issues and PRs are welcome. Include reproduction steps, backend and UI versions, screenshots for UI changes, and verification results. See [AGENTS.md](AGENTS.md) for repository conventions.

### Thử nghiệm AI Agent

Mở **AI Agent** trong thanh bên và nhập khóa API từ **Khách hàng & API**. Chọn
các model đã cấp quyền cho khóa và tạo phòng. Lịch sử phòng được giữ khi trang
AI Agent còn mở. Gateway lưu từng tác vụ trong **Kho tác vụ**.

- **Làm video quảng cáo** chuyển video mẫu qua Gemini, bản phân tích qua GPT và
  kịch bản qua Claude. Duyệt hoặc chỉnh kịch bản trước khi gửi yêu cầu video.
  Khi tác vụ hoàn tất, tải MP4 từ cuộc trò chuyện.
- **Để AI điều phối phân công** lập tối đa sáu bước. Có thể gọi trực tiếp
  bằng `@Gemini`, `@GPT` hoặc `@Claude`. Nút **Dừng** ngăn các bước tiếp theo
  và yêu cầu hủy những tác vụ còn trong hàng đợi.
- Để chọn `muse-web-video`, cấu hình [worker Muse Video](plugins/muse-video/README.md)
  và cấp quyền cho khóa khách hàng. Quy trình cũng dùng được các model video
  khác mà Gateway công bố cho khóa đó.

### Tạo video Google Veo

AI-Gateway gọi Veo qua **Vertex AI**. Dùng dự án Google Cloud đã bật Vertex AI,
có quyền tạo video Veo và tài khoản dịch vụ được cấp quyền. Google hiện giới
hạn luồng tạo video này ở nền tảng Vertex AI.
[SDK Google Gen AI](https://github.com/googleapis/python-genai#veo)

1. Nhập khóa tài khoản dịch vụ bằng `cli-proxy-api -config config.yaml -vertex-import /path/to/service-account.json`.
2. Trong file xác thực Vertex vừa nhập, thêm các trường sau ở cấp gốc, cùng
   các trường xác thực đã có. Chọn vùng dự án hỗ trợ Veo. Ví dụ:

   ```json
   {
     "location": "us-central1",
     "models": ["veo-3.1-generate-001", "veo-3.1-fast-generate-001"]
   }
   ```

3. Mở **Khách hàng & API**, cấp một trong các model trên cho khóa khách hàng
   trong phần **Video**, với giá theo yêu cầu. Trong **AI Agent**, dùng khóa đó
   và chọn route Veo ở **Model tạo video**. Trong Toonflow 2.2, chọn
   **AI-Gateway · Google Veo**. Route hỗ trợ prompt, tối đa một ảnh khung đầu
   PNG/JPEG, tỷ lệ 16:9 hoặc 9:16 và thời lượng 4, 6 hoặc 8 giây. Dùng 8 giây
   cho 1080p. Adapter hiện tạo video không kèm âm thanh.


<a id="bat-cap-nhat-tu-web"></a>
### Tạo giọng nói Gemini trong Voice

Thêm một khóa **Gemini API** trong **AI Provider**. Trong **Khách hàng & API**,
tải lại danh mục CLI và chọn `gemini-3.8-flash-tts` hoặc
`gemini-3.8-flash-lite-tts` ở mục **Voice**. Các model Gemini 2.5 Flash/Pro TTS
cũng dùng được nếu khóa còn quyền. Nếu khóa Gemini có danh sách model riêng,
thêm ID TTS cần dùng vào danh sách đó. Với Gateway kết nối tới CLIProxyAPI
riêng, model cần có trong danh mục của CLIProxyAPI. Gemini 3.8 TTS dùng
Gemini Interactions qua `/v1beta/interactions`.

Cấp quyền route Voice cho khóa khách hàng. Gửi `POST /v1/tenant/models/{id}/voice/generate`
với `Idempotency-Key` và khóa khách hàng dạng `Authorization: Bearer`, rồi theo
dõi tác vụ và tải file tại `output.url`. Gemini mặc định dùng giọng `Kore` và
trả WAV mono 24 kHz. Ví dụ nội dung yêu cầu:

```json
{"input":"Xin chào, mời bạn nghe phần giới thiệu.","voice":"Kore","response_format":"wav","task":"tts"}
```

[Tạo giọng nói qua Gemini API](https://ai.google.dev/gemini-api/docs/speech-generation)

### Bật cập nhật từ web trên Mac hoặc Linux

Chỉ dùng quy trình cập nhật qua GitHub khi nhánh nguồn đã chứa cả lịch sử bản đang chạy và mã mới. Nếu còn báo `non_fast_forward`, giữ nguyên bản đang chạy, không ép ghi đè. Khi gọi không tham số, script mặc định theo dõi `main`.

Nếu trang **Hệ thống** hiện `dev` hoặc `source-…` và yêu cầu bật trình giám sát, hãy chuyển sang cách chạy dưới đây một lần. Chuẩn bị Git, Python 3 và Bun. Dừng tiến trình AI-Gateway cũ đang giữ cổng trước khi chạy lệnh. Từ thư mục repo đang chứa `runtime/config.yaml`:

```bash
git fetch --no-tags origin refs/heads/main &&
  git show FETCH_HEAD:scripts/cloud-supervise.sh > runtime/cloud-supervise.sh &&
  bash runtime/cloud-supervise.sh
```

Trình giám sát build bản `main` từ GitHub và chạy với cùng `runtime/config.yaml`. Nếu có `runtime/management-key.txt`, trình giám sát dùng khóa đó khi `MANAGEMENT_PASSWORD` chưa được đặt. Giữ Terminal chạy trình giám sát. Khi thấy phiên bản `main-…` trên trang **Hệ thống**, các lần cập nhật tiếp theo dùng nút **Cập nhật và khởi động lại**.

Trong trang **Hệ thống**, **So sánh phiên bản** mở diff giữa bản đang chạy và
nhánh cập nhật của AI-Gateway. Trình giám sát theo dõi nhánh của checkout, hoặc
nhánh trong `AI_GATEWAY_UPDATE_BRANCH` nếu được đặt. Khi checkout đang ở một
commit tách rời và chưa chỉ định nhánh, trình giám sát dùng `main`.
**Cập nhật và khởi động lại** bật khi nhánh đó có commit kế tiếp trong cùng lịch sử.

Nếu đang chạy phiên bản `work-…` với trình giám sát cũ, tải script mới một lần
từ nhánh `main` sau khi đã hợp nhất cả hai lịch sử. Đặt `repo`, `tools` và `runtime` thành các đường dẫn đang
dùng trên máy của bạn:

```bash
git -C "$repo" fetch --no-tags origin refs/heads/main &&
  git -C "$repo" show FETCH_HEAD:scripts/cloud-supervise.sh > "$runtime/cloud-supervise.sh"
```

Dừng trình giám sát cũ bằng cách bạn dùng để quản lý nó. Sau đó khởi động
script mới với biến môi trường chứa khóa quản trị hiện có và cùng cấu hình:

```bash
AI_GATEWAY_UPDATE_BRANCH=main bash "$runtime/cloud-supervise.sh" \
  "$repo" "$tools" "$runtime" "$runtime/config.yaml"
```

Runtime phải là thư mục riêng có tệp cấu hình hiện có. Backend lắng nghe
`127.0.0.1:8317` theo mặc định. Nếu dùng cổng khác trong cấu hình, đặt
`AI_GATEWAY_UPDATE_PORT` tương ứng khi khởi động trình giám sát. Trình giám sát build ứng viên
trong runtime, kiểm tra `/healthz` và bản HTML trước khi ghi nhận commit đang
chạy, và khởi động lại bản trước nếu ứng viên không lên. Nhật ký build ở
`update/build.log` trong runtime. Checkout Git và dữ liệu tenant được giữ ở chỗ
cũ. Mỗi bản quản lý phục vụ giao diện từ thư mục build của chính nó.

Trình giám sát tìm Go đáp ứng phiên bản trong `backend/go.mod`, kể cả Go cài trong `/usr/local/go` hoặc Homebrew trên Mac. Nếu thiếu, trình giám sát tải gói Go chính thức, kiểm tra SHA-256 và lưu trong `runtime/update-tools` hoặc thư mục công cụ đã chỉ định. Nếu trình giám sát cũ báo `go: command not found`, tải lại script theo bước trên.

Khóa API tenant phát hành mới hiển thị trong trang **Khách hàng & API → Tài
khoản API**. Sao lưu tệp `tenants.db.key` cùng cơ sở dữ liệu tenant và bảo vệ
quyền truy cập vào tệp khóa. Khóa đời cũ chỉ có hash nên cần cấp lại nếu đã mất
bản gốc.

### Tạo video Veo bằng khóa khách hàng

Chế độ chạy backend tích hợp dùng **Vertex AI** với tài khoản dịch vụ có quyền gọi Veo trong dự án và vùng đã cấu hình. Tuyến Veo dành cho khóa khách hàng được phục vụ ở chế độ này. Sau khi nhập tài khoản bằng tùy chọn `-vertex-import` hoặc API quản trị hiện có, đặt `location` thành vùng hỗ trợ Veo của dự án và thêm `openapi_models` vào **bản ghi xác thực Vertex trong thư mục auth của CLIProxyAPI**. Giữ nguyên thông tin xác thực có sẵn. Ví dụ trường cần thêm, không kèm thông tin xác thực:

```json
{"location":"us-central1","openapi_models":["veo-3.1-generate-001","veo-3.1-fast-generate-001"]}
```

Dùng ID model gốc khi đăng ký cho tài khoản dịch vụ. Sau khi danh mục tải lại, chọn Veo trong mục **Khách hàng & API** và tải lại danh sách model trong Toonflow. Yêu cầu video dùng tuyến tenant hiện có, ví dụ `POST /v1/tenant/models/cli-video-veo-3-1-fast-generate-001/video/generate` với khóa khách hàng và `Idempotency-Key`:

```json
{"prompt":"A red circle moving on a white background","seconds":8,"aspect_ratio":"9:16","resolution":"720p"}
```

Bản tích hợp tạo một video từ văn bản hoặc từ một ảnh PNG/JPEG đã tải qua `/v1/tenant/media`. Trường `references` là mảng chứa mã ảnh do API trả về. Chọn 4, 6 hoặc 8 giây và tỷ lệ 16:9 hoặc 9:16. Chế độ 1080p yêu cầu 8 giây. Theo dõi tác vụ qua `GET /v1/tenant/jobs/:job` và tải video từ đường dẫn trong kết quả với cùng khóa khách hàng.

## Security

Treat the management key as a secret. When **remember password** is enabled, it is persisted in browser storage using reversible obfuscation — **not encryption**.

Use a trusted device or dedicated browser profile. Enable remote management only after evaluating the exposure of your server.

## Troubleshooting

<details>
<summary><strong>Connection or authentication problems</strong></summary>

- **Cannot connect / 401:** check the API address and management key. Remote connections may require remote management to be enabled.
- **Repeated authentication failures:** the server may temporarily block remote IPs.

</details>

<details>
<summary><strong>Missing pages, unsupported features, or failed tests</strong></summary>

- **Logs page missing:** enable “Logging to file” in Basic Settings.
- **Feature unsupported:** check the backend version and whether the relevant endpoint is enabled. Some capabilities depend on backend support.
- **Model list unavailable:** querying `/v1/models` requires at least one proxy API key.
- **OpenAI provider test fails:** this test runs in the browser and depends on the provider's network reachability and CORS policy. Failure does not necessarily mean the backend cannot reach it.

</details>

---

<div align="center">

[CLI Proxy API](https://github.com/router-for-me/CLIProxyAPI) · [Report an issue](https://github.com/router-for-me/Cli-Proxy-API-Management-Center/issues) · [MIT License](LICENSE)

</div>

### Test kết nối và lưu trữ tác vụ

Trong **Khách hàng & API → Test kết nối**, chạy kiểm tra quyền quản trị, danh mục
model và kho tác vụ. Nút test AI gửi một yêu cầu văn bản thật qua tuyến model
đang chọn và có thể phát sinh phí nhà cung cấp.

Kho tác vụ nằm ở mục riêng trong menu chính, tại tuyến `/tasks`. Từ hồ sơ khách
hàng có thể mở kho kèm bộ lọc khách hàng. Trang Khách hàng & API mở mặc định
danh sách khách hàng, với biểu mẫu tạo tài khoản trong hộp thoại.

Kho tác vụ hiển thị thẻ cố định, phân trang và sắp xếp từ cũ đến mới hoặc ngược
lại. Chi tiết gồm yêu cầu gốc, kết quả, lịch sử trạng thái và những lần gửi HTTP
được transport ghi nhận. Dấu gửi gồm URL đã bỏ thông tin xác thực và query,
HTTP status và JSON gửi đi khi transport cung cấp bản đọc lại, tối đa 1 MB mỗi
lần và 20 lần gửi gần nhất. Các trường khóa bí mật được che trong JSON.
WebSocket sau bước bắt tay không cung cấp dấu nội dung frame qua transport này.

Cứ mỗi phút và khi khởi động, hệ thống dọn nội dung tác vụ đã kết thúc quá
72 giờ tính từ lúc tạo. Nếu tổng dữ liệu tác vụ đang lưu vượt 7.000.000.000
byte, tác vụ đã kết thúc cũ nhất được dọn trước. Các tác vụ đang chạy hoặc cần
đối soát được giữ lại. Biên nhận nhỏ dùng cho hạn mức và chống gửi trùng được
giữ riêng trong bản ghi đã hết hạn. Nội dung đã dọn không xuất hiện trong danh
sách kho. Chỉ số dung lượng tính theo bản ghi tác vụ chưa hết hạn, gồm request,
result và trace. bbolt tái sử dụng các trang dữ liệu được giải phóng, tệp database
đã cấp phát có thể giữ nguyên kích thước trên đĩa.
