# Muse HTTP và Studio cho AI-Gateway

Tích hợp trên nền AI-Gateway `c4062a29600b353db1987a054f64504c89c8cbe3`. Chỉ bật Muse trực tiếp khi đã cấu hình tài khoản. Giữ nguyên plugin `muse-web-video` và luồng AI Agent cũ. Chưa kiểm chứng với tài khoản Muse thật.

## Cấu hình quản trị

1. Dùng Go theo `backend/go.mod` để build server và Bun 1.4.3 để build giao diện. Khi bật Muse, tiến trình Gateway cũng cần tìm được Bun qua đường dẫn tuyệt đối trong PATH. Mã client được nhúng trong binary Go và chạy theo từng job, không cài Muse4AI, không mở cổng phụ, không gọi Copilot Cloud.
2. Chuẩn bị một khóa khách hàng hợp lệ trong Gateway. Lấy `key_id` từ `GET /v1/tenant/usage` bằng khóa đó. Đây là ID 32 ký tự hex, khác chuỗi bí mật `agw_…`.
3. Tạo file JSON riêng ngoài repo, chỉ chủ sở hữu được đọc và ghi (0600). Mỗi phần tử đại diện cho một tài khoản Muse được phép sử dụng. Giá trị `cookie` là nội dung Cookie của phiên hợp lệ, lưu dạng văn bản trên đĩa. Không đưa file vào Git, hồ sơ nhân viên, nhật ký hoặc giao diện. Mẫu dưới đây chỉ minh họa cấu trúc.

```json
[
  {
    "id": "studio-a",
    "key_id": "00000000000000000000000000000000",
    "cookie": "session=EXAMPLE",
    "proxy": "http://127.0.0.1:8080",
    "daily_limit": 20,
    "disabled": false
  }
]
```

4. Đặt `MUSE_HTTP_ACCOUNTS_FILE` trỏ tới tệp rồi khởi động lại Gateway. Một file nhận tối đa 64 mục. Proxy rỗng dùng kết nối trực tiếp. Proxy có cấu hình chỉ nhận HTTP với host và cổng. Cùng cấu hình được truyền cho HTTPS và WSS. Đổi cookie, proxy hoặc trạng thái cần khởi động lại. Không tái sử dụng ID tài khoản cho người khác. Dùng một khóa khách hàng cho một hoặc nhiều tài khoản độc lập.
5. Kiểm tra `GET /v8/management/tenants/muse-http/accounts` với xác thực quản trị. Trả số lượt đã cấp trong ngày UTC, ID và trạng thái cấu hình proxy. Không trả cookie hay URL proxy. Danh sách rỗng nếu chưa bật. Đây là bộ đếm cục bộ, không phản ánh số dư bên Muse.
6. Trong bảng tài khoản Muse, quản trị viên có thể tạm ngừng cấp việc mới hoặc hạ trần ngày bằng `PUT /v8/management/tenants/muse-http/accounts/{id}` với `{"paused":false,"limit":12}`. Số 0 dùng lại trần của tệp. Thay đổi này không hủy việc đã gửi.
7. Dùng danh mục quản trị để cấu hình model và cấp quyền cho khóa đã gắn. Chọn đơn vị `request` và `max_units=1`. Khi tạo khóa mới cần cập nhật `key_id` tương ứng. Kiểm tra bằng `GET /v1/tenant/models` của chính khóa đó, dùng trường `id` thực tế cho đường dẫn. Alias tạo bởi Gateway có thể có tiền tố `cli-video-`, `cli-image-` hoặc `cli-text-`.

| Upstream | Loại và thao tác | Nội dung |
| --- | --- | --- |
| muse-http-chat | text/generate | prompt hoặc messages dạng văn bản |
| muse-http-image | image/generate | prompt |
| muse-http-image | image/edit | prompt và references |
| muse-http-video | video/generate | prompt, references tùy chọn |
| muse-http-video-edit | video/generate | prompt, source_media_id, references tùy chọn |
| muse-http-video-extend | video/generate | prompt, source_media_id, references tùy chọn |

## Gửi và phục hồi

- Gửi ảnh PNG, JPEG, WebP qua `POST /v1/tenant/media`, multipart trường `file`. Dùng mảng ID trả về theo thứ tự. Tối đa 7 ảnh, 2 MiB mỗi ảnh, tổng 2.800.000 byte. Tệp MP4 đầu vào tối đa 20.000.000 byte, tải lên bằng `POST /v1/tenant/media?purpose=video-source`. Có thể dùng ID MP4 đầu ra còn lưu của cùng khóa. Tệp lớn hơn 2 MiB được tải theo từng phần vào workspace của Muse. Dữ liệu đã gửi sang tài khoản Muse có thể được giữ lại ở đó.
- Gửi `POST /v1/tenant/models/{id}/{kind}/{action}` với Authorization Bearer, Content-Type application/json, Idempotency-Key duy nhất 8–128 ký tự và JSON. Mẫu cho thao tác kéo dài video bên dưới. Trường seconds, aspect_ratio và resolution là yêu cầu bằng lời gửi tới Muse. Không có bảo đảm về độ dài, việc giữ nguyên khung gốc hay độ phân giải. Gateway lấy một đầu ra phù hợp mỗi job.

```json
{"prompt":"Nối thêm cảnh máy quay lùi ra xa","source_media_id":"ID_MP4","references":["ID_ANH"],"aspect_ratio":"9:16","seconds":10}
```

- Nhận HTTP 202 rồi đọc `GET /v1/tenant/jobs/{job_id}`. Tải bằng `GET /v1/tenant/media/{media_id}` với khóa ban đầu. Nếu Muse chỉ trả văn bản cho job media, Gateway đánh dấu lỗi, không trả video giả.
- Khi nhận việc, Gateway lưu nguyên tử ID phiên, tài khoản và một lượt hạn mức. Mỗi tài khoản chỉ chạy một việc đồng thời. Khi hết lượt, việc còn trong hàng đợi tới ngày UTC kế tiếp hoặc được hủy. Lượt cục bộ tính cả lần kết nối không thành công. Phí khách hàng vẫn theo cơ chế giữ chỗ và quyết toán của Gateway.
- Sau gián đoạn chỉ đọc phiên đã ghi. Nếu không thể xác nhận kết quả, giữ trạng thái unknown và khoản dự phòng. Quản trị viên có thể dùng `POST /v0/management/tenants/jobs/{job_id}/resume` để đọc lại. Không tự gửi lại prompt. Nếu crash xảy ra sau khi ghi phiên nhưng trước khi gửi, vẫn phải đối soát thủ công. Timeout chat và ảnh 10 phút, video 15 phút, chỉnh sửa và kéo dài 30 phút.
- Khi cần tắt, dừng nhận việc mới, xử lý các việc đang chạy, gỡ biến môi trường và khởi động lại. Không xóa file dữ liệu. Nếu dùng lại binary cũ, việc mới liên quan Muse và nhân viên cần được đối soát trước.

## AI Agent → Đội ngũ AI · Studio & Batch

Dùng khóa khách hàng đã có quyền, thêm nhân viên, nhập tên, vai trò, dự án, phong cách, ghi nhớ, kỹ năng, chọn model và lưu. Kiến thức chung được đưa vào từng prompt của đội và có thể tới các provider khác nhau. Không lưu bí mật trong các trường này. Ghi nhớ và kỹ năng ở bản này là văn bản do người dùng quản lý. Trường dự án trong hồ sơ là nhãn mặc định. Quy trình có không gian dự án riêng.

- `GET /v1/tenant/team` và `PUT /v1/tenant/team` dùng chung khóa. Mỗi lần ghi gửi version vừa đọc, nếu nhận 409 hãy xuất bản đang sửa và tải lại dữ liệu mới. File JSON xuất chứa hồ sơ và kiến thức, không bao gồm lịch sử tác vụ, tài khoản hoặc khóa. Nhập chỉ tạo bản nháp tới khi lưu.
- Gắn `?employee={id}` vào đường dẫn tạo job. Server kiểm tra quyền model, thêm hồ sơ, lưu dự án và giữ chỗ theo ngân sách nhân viên trong tháng UTC. Số 0 cho phép không giới hạn ở cấp nhân viên. Hạn mức người dùng và khóa vẫn áp dụng. Người sở hữu khóa có thể sửa hồ sơ và chạy job ngoài Studio, vì vậy cần dùng hạn mức khóa để giới hạn chi tiêu tổng.
- Studio hiển thị trạng thái theo polling, xem trước tệp khi người dùng yêu cầu. Batch tối đa 20 dòng, tuần tự ở trình duyệt. Đóng trang hoặc dừng sẽ ngừng lên lịch các dòng tiếp theo. Job đã nhận vẫn ở Gateway. Kiểm tra Kho tác vụ trước khi gửi lại nếu mất phản hồi.

## Dự án, Canvas và lịch chạy

1. Lưu hồ sơ đội. Vào **Dự án & Workflow**, đặt tên, nhập kiến thức chung của dự án và thêm bước. Tối đa 50 dự án mỗi khóa, 32 bước mỗi dự án. Kéo thanh tiêu đề hoặc dùng phím mũi tên để di chuyển bước. Chọn các bước cần hoàn thành trước trong phần chi tiết. Gateway từ chối vòng lặp.
2. Mỗi bước chạy với model và ngân sách của nhân viên được gán. Kết quả văn bản được đưa vào ngữ cảnh, ảnh có thể dùng làm tham chiếu và video có thể dùng làm nguồn cho bước sửa hoặc kéo dài. Chọn model phù hợp với dữ liệu đầu vào. Dùng Batch trong dự án để chuyển mỗi dòng thành một bước, tối đa 20 dòng mỗi lần. Lưu và chạy để Gateway tiếp tục xử lý khi đóng trang.
3. Với hội thoại, chọn nhân viên dùng model văn bản và thêm lượt theo thứ tự. Sau khi hoàn tất, gửi lượt tiếp trên dự án chưa thay đổi và không đặt lịch. Gateway giữ ID tác vụ cũ, chỉ gửi các bước mới. **Giám đốc AI** gọi một nhân viên văn bản để đề xuất tối đa 16 bước. Lần lập kế hoạch có thể tốn phí. Xem lại người thực hiện và quan hệ giữa các bước trước khi lưu và chạy.
4. Đặt thời điểm theo giờ máy, lưu dưới dạng RFC 3339. Khoảng lặp tính bằng phút, 0 chạy một lần. Gateway phải hoạt động để xử lý lịch. Nếu lỡ nhiều kỳ, chạy một lượt và tính kỳ kế tiếp theo mốc cũ. Lỗi quy trình hoặc thay đổi đội sẽ ngắt lịch. Tác vụ chưa rõ kết quả chặn việc chạy tiếp. Dừng sẽ xóa lịch, ngừng giao bước mới và yêu cầu hủy việc còn trong hàng đợi. Việc đã chuyển cho provider có thể vẫn phát sinh phí.
5. Canvas hiển thị tiến trình trực tiếp và cho mở chi tiết kết quả. Có thể xem tối đa 15 lượt trước trong lịch sử dự án. Việc tải lại media phụ thuộc thời hạn lưu của Gateway. Generative UI nhận JSON văn bản thuộc ba dạng bên dưới. Chọn một phương án để điền vào yêu cầu tiếp theo. Nội dung tự do được hiển thị dưới dạng văn bản.

```json
{"type":"table","headers":["Cảnh","Giây"],"rows":[["Mở đầu","5"]]}
```

```json
{"type":"options","options":["Viết ngắn hơn","Thêm chi tiết"]}
```

```json
{"type":"progress","label":"Dựng cảnh","value":50}
```

API theo khóa khách hàng dùng tiền tố `/v1/tenant`. Đọc danh sách bằng `GET /projects`, đọc hoặc lưu bằng `GET` và `PUT /projects/{id}`. Gửi `version` hiện tại cho các lệnh `POST /projects/{id}/start`, `stop`, `continue` và `delete`. Lệnh tiếp nối nhận thêm `members` và `message`. Nếu gặp 409, tải lại dự án và kiểm tra thay đổi trước khi ghi. Dùng `GET /projects/{id}/events` với Bearer để nhận SSE. Trình duyệt có thể đọc lại trạng thái nếu luồng bị ngắt.

## Trung tâm MCP

Cấu hình `GATEWAY_MCP_FILE` trỏ tới tệp JSON riêng có quyền 0600 ngoài repo. Khai báo máy chủ theo từng khóa và chỉ cấp tên công cụ cần thiết. Dùng HTTPS hoặc HTTP tại IP loopback. Mẫu sau dùng máy chủ thử nghiệm do quản trị viên tự chuẩn bị.

```json
[{"id":"demo","key_id":"00000000000000000000000000000000","endpoint":"http://127.0.0.1:8089/mcp","token":"","allow":["echo"]}]
```

Dùng `GET /v1/tenant/mcp` để liệt kê máy chủ. Gửi `{}` tới `POST /v1/tenant/mcp/demo` để đọc công cụ. Kiểm tra tham số và xác nhận trước khi gọi, ví dụ `{"tool":"echo","arguments":{"message":"Xin chào"},"approved":true}`. Token nếu có chỉ lưu tại backend. Kiểm tra nội dung kết quả trước khi thêm vào kiến thức dùng chung vì dữ liệu này có thể được gửi tới provider.

## Kiểm tra không tính phí

```sh
bun install --frozen-lockfile
bun run verify
cd backend
go test ./internal/tenantcli ./internal/musedirect ./internal/api
go test -race ./internal/tenantcli ./internal/musedirect
go build -o /tmp/ai-gateway-check ./cmd/server
```

Mã giao thức trong `backend/internal/musedirect/worker/gateway`, `museChoices.ts` và phần mô phỏng trong `protocol.test.ts` được điều chỉnh từ [AI-muse-4](https://github.com/mktminhqpbga-glitch/AI-muse-4/tree/5e8352403f98c2840b64e8db8b07f054b035210c/desktop), giữ thông báo MIT trong `worker/LICENSE`. Đăng nhập Muse và thay phiên hết hạn vẫn thực hiện thủ công. Trước khi bật cho người dùng, cần kiểm tra bằng tài khoản thử được phép, bao gồm proxy HTTP/WSS, quyền model, chi phí và chất lượng tệp media.
