# Bản đồ đầu vào và đầu ra của AI-Gateway

## Cấu hình cần có

| Thành phần | Đầu vào cần chuẩn bị | Đầu ra hoặc nơi sử dụng |
| --- | --- | --- |
| AI-Gateway | Tệp cấu hình CLIProxyAPI v8 và thư mục runtime có quyền ghi | Trang quản trị, API khách hàng và kho tác vụ |
| Quản trị | Management Key của CLIProxyAPI | Cấu hình provider, tài khoản khách, quyền model, quota, plugin và cập nhật |
| Toonflow hoặc ứng dụng khách | URL AI-Gateway có thể truy cập và khóa khách hàng `agw_…` đang hoạt động | Một khóa dùng chung cho các tuyến văn bản, ảnh và video đã cấp quyền |
| Model | Tuyến đã bật, quyền của khóa khách hàng và tài khoản provider tương ứng | Danh mục model riêng của khóa và khả năng từng model |
| Muse Video | Python ≥ 3.10, desktop trên máy chạy worker và tài khoản Muse Web đã đăng nhập | Phiên Chromium lưu trong runtime. AI-Gateway tự bật worker khi mở đăng nhập và Chromium tự đóng sau tác vụ |
| Veo qua Vertex AI | Bản AI-Gateway tích hợp, tài khoản dịch vụ có quyền Vertex AI, vùng và model Veo đã đăng ký | Tuyến Veo cho khóa khách hàng, theo dõi tác vụ và tải MP4 |
| CLIProxyAPI chính thức chạy riêng | Core trên cổng riêng, cấu hình core và khóa kết nối nội bộ của AI-Gateway | Bản core độc lập. Chế độ quản lý core có trang cập nhật tại `/management/core-update/` |

## Bảng API

Các tuyến khách hàng dùng `Authorization: Bearer <khóa khách hàng>`. Tác vụ qua `/v1/tenant/models/…` và `/v1/tenant/default/…` cần `Idempotency-Key` dài 8–128 ký tự. Khi gửi lại cùng tác vụ, dùng lại khóa đó với cùng nội dung.

| Luồng | Đầu vào | Đầu ra |
| --- | --- | --- |
| Xem model đã cấp | `GET /v1/tenant/models?available=true` | Danh sách model của khóa kèm loại đầu ra, khả năng tạo nội dung, ảnh tham chiếu và `modelInfo` nếu có |
| Chat và phân tích tư liệu | `POST /v1/chat/completions` với `model`, `messages` và các phần nội dung theo thứ tự. Dùng `image_url.url` cho ảnh, `file.file_data` cho tài liệu, `video_url.url` cho video trên model hỗ trợ | Phản hồi chat tương thích OpenAI, thường đọc văn bản tại `choices[0].message.content` khi dùng `stream: false` |
| Gửi tác vụ văn bản | `POST /v1/tenant/models/{model}/text/generate` với prompt hoặc `messages` | HTTP `202` và mã tác vụ. Kết quả văn bản nằm trong `output` khi tác vụ hoàn thành |
| Tải ảnh tham chiếu | `POST /v1/tenant/media` dạng `multipart/form-data`, trường `file` nhận PNG, JPEG hoặc WebP tối đa 20 MB | HTTP `201` với `id`, `mime` và `size`. Gửi các `id` theo thứ tự mong muốn trong `references` |
| Tạo hoặc sửa ảnh | `POST /v1/tenant/models/{model}/image/{action}` với `generate` hoặc `edit`, prompt và các tham số ảnh mà model hỗ trợ. Truyền `references` khi cần và khi adapter hỗ trợ | HTTP `202`. Tác vụ hoàn thành trả dữ liệu hoặc địa chỉ ảnh tùy adapter và kiểu phản hồi |
| Tạo video Muse | Model Muse đã cấp quyền, `/video/generate`, prompt và tối đa 7 ảnh tham chiếu PNG, JPEG hoặc WebP với tổng dung lượng 20 MB | HTTP `202`. Tác vụ hoàn thành trả `media_id` và đường dẫn tải MP4. Tỷ lệ, độ phân giải và thời lượng là chỉ dẫn gửi cho Muse |
| Tạo video Veo hoặc Grok | Model đã cấp quyền trong bản tích hợp, `/video/generate`, prompt và các lựa chọn thời lượng, tỷ lệ, độ phân giải có trong `modelInfo`. Veo hỗ trợ tối đa một ảnh PNG hoặc JPEG | HTTP `202`. Tác vụ hoàn thành trả `media_id` và đường dẫn tải MP4 |
| Lấy trạng thái hoặc tải kết quả | `GET /v1/tenant/jobs/{id}` và `GET /v1/tenant/media/{id}` bằng khóa sở hữu | JSON với `status`, `output`, `error` và credit của tác vụ, hoặc tệp ảnh/video |
| Xem quota | `GET /v1/tenant/quota` hoặc `GET /v1/tenant/usage` | Giới hạn và số credit sử dụng. `429` có thể đến từ credit, giới hạn tốc độ hoặc provider tùy tuyến |
| Test phản hồi AI | `POST /v8/management/server/connection-test` với Management Key, `model` và `kind` phù hợp | Kết quả test gồm `ok`, `status`, `duration_ms`, `stage` và `reason`. Gateway tự hết 120 giây thì trả HTTP `499` với `reason: probe_timeout` |

Chat hỗ trợ nhiều phần trong cùng tin nhắn `role: user`. Trần JSON là 20 MB khi có tệp đính kèm, tính cả mã hóa base64, và 1 MB cho yêu cầu chỉ có văn bản. PDF và video gốc kèm âm thanh phụ thuộc model. GPT hỗ trợ ảnh có thể đọc nhiều khung hình trích từ video.

```mermaid
flowchart LR
    A[Toonflow hoặc ứng dụng khách] --> B[Khóa khách hàng và quyền model]
    B --> C[Chat và phân tích]
    C --> D[Văn bản hoặc phản hồi chat]
    B --> E[Tác vụ tạo văn bản, ảnh hoặc video]
    E --> F[Mã tác vụ]
    F --> G[Provider hoặc worker Muse]
    G --> H[Trạng thái và kết quả]
    H --> I[Văn bản, ảnh hoặc MP4]
```

## Ràng buộc triển khai

- Bản tách phục vụ văn bản, ảnh và Muse Video bằng khóa khách hàng. Tuyến tenant Veo và Grok Video dùng bản tích hợp.
- Test phản hồi AI dùng danh mục model được hỗ trợ trên trang quản trị. Để kiểm tra `muse-web-video`, gửi tác vụ qua tuyến video của khóa khách hàng.
- Cổng web của AI-Gateway và cổng loopback của worker Muse là hai điểm kết nối riêng. Toonflow gọi AI-Gateway và lấy kết quả bằng khóa khách hàng.
- Nếu trạng thái video là `unknown`, kiểm tra tác vụ ở provider hoặc trang quản trị trước khi gửi một yêu cầu mới. `501` trên tuyến tenant có thể cho biết adapter chưa hỗ trợ thao tác đã chọn.
- Tài khoản, API key, dữ liệu tác vụ và phiên Muse nằm trong runtime. Mã nguồn và ví dụ cấu hình nằm trong Git.

Tài liệu kỹ thuật theo từng tuyến có trong [OpenAPI](../backend/internal/tenantcli/static/docs/openapi.yaml). Xem thêm [worker Muse](../plugins/muse-video/README.md) và [cách chạy core chính thức riêng](../plugins/README.md).
