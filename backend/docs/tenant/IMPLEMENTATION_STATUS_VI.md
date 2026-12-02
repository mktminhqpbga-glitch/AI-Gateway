# Báo cáo triển khai Trung tâm cung cấp API — 01/12/2026

**Trạng thái: PARTIAL — đang phát triển, chưa triển khai vào binary chạy production.**

## Phạm vi và kiến trúc

- CLIProxyAPI là **backend duy nhất** xử lý AI, phục vụ client API và management API trên cổng chính `8317`.
- CPAMC là giao diện quản trị React/Vite hiện có, đang chạy ở cổng `6969`; không tạo backend Gateway mới, không chạy thêm gateway `18741`.
- Dữ liệu tenant được lưu cùng môi trường CLI trong Bolt DB ở `tenant-platform/tenants.db`; các bucket mới `key_grants`, `key_defaults`, `request_logs` được tự tạo khi mở DB, không ghi đè các bucket cũ.
- Không thay đổi config, cookies, tài khoản OAuth, khóa upstream, dữ liệu hoặc binary production trong đợt sửa mã nguồn này.
- Tất cả kết quả tự động của bản vá đều được chạy với DB tạm, model offline và **không gọi Provider có phí**.

## Nguyên nhân lỗi JSON tại CPAMC

- Frontend CPAMC chạy ở `127.0.0.1:6969`; backend quản trị tenant thực sự ở `127.0.0.1:8317/v0/management/tenants`.
- Gọi `GET /v0/management/tenants/overview` qua cổng `6969` cho HTTP **404**, không có JSON. Cùng endpoint tại `8317` với Management Key hợp lệ trả HTTP **200 + application/json**.
- API client quản trị CPAMC mặc định thêm tiền tố `/v8/management`, không tương thích đường tenant `/v0/management/tenants` của bản CLI v8.1.8 native đang dùng.
- Đã sửa client tenant riêng để không tự thêm `/v8`, xử lý rõ lỗi Content-Type/404, và với CPAMC preview loopback `6969` đi trực tiếp tới CLI loopback `8317`. Máy chủ từ xa không tự đổi port.
- Bản mới cần build/khởi động lại frontend để xác nhận tương tác trình duyệt. Không tuyên bố đã kiểm thử browser click end-to-end.

## Thành phần đã thêm / thay đổi

| Trạng thái | Thành phần | Kết quả |
| --- | --- | --- |
| PASS (unit/integration offline) | Phân quyền riêng theo từng API Key | Mỗi khóa mới mặc định không có model; cấp/thu hồi model độc lập với khóa khác; khóa cũ giữ cơ chế quyền theo khách hàng. |
| PASS (unit/integration offline) | Model mặc định riêng theo API Key | Text/Ảnh/Video có default riêng; default bắt buộc thuộc model đã cấp. |
| PASS (unit/integration offline) | Hạn sử dụng API Key | Key đã hết hạn bị từ chối khi xác thực. |
| PASS (unit/integration offline) | Cách ly tác vụ theo khóa | Khóa khác không thể liệt kê, xem hoặc hủy task không thuộc mình. |
| PASS (unit/integration offline) | Quota / rate / trạng thái | Giới hạn và quyền tại backend; kiểm tra trong transaction khi nhận job. |
| PARTIAL | Tạo/chỉnh khách hàng | Hỗ trợ tên, tên ứng dụng, ghi chú, quota. Chưa có audit thao tác Admin hoặc profile đầy đủ. |
| PARTIAL | Quản lý API Key | Cấp nhiều key, cấp scope mới, sửa quota/RPM, thu hồi; chưa có thao tác rotate bảo toàn scope nguyên tử. |
| PARTIAL | Đo thống kê | Đếm jobs, request log, trạng thái, model, provider, credit từ DB thật. Chưa có usage chi tiết toàn bộ legacy API và token/cache breakdown. |
| PARTIAL | Nhật ký API | Ghi metadata an toàn cho `/v1/tenant/*`, Request ID, mã HTTP, latency và task liên quan; giữ giới hạn 20.000 mục. Chưa log mọi endpoint legacy API. |
| PARTIAL | Trang Tác vụ | Lọc, phân trang client trên 500 job gần nhất, chi tiết, text và ảnh b64 khi có dữ liệu. Không giả tạo tiến độ. Chưa có lưu video, tiến độ và hàng đợi thống nhất cho legacy. |
| PARTIAL | Credit | Có reservation/settlement/reconciliation trong Bolt. Chưa có ví nạp tiền, chính sách credit bật/tắt theo khách hàng, đối soát upstream tự động. |
| PARTIAL | Plugin | Registry manifest, phê duyệt metadata; chưa chạy plugin bên ngoài chưa được kiểm duyệt. |
| BLOCKED | Video/ảnh tham chiếu/audio/PDF | Adapter tenant chưa có quy trình media, lưu file, polling id, xác thực ownership. Trả HTTP 501 thay vì gửi API mù quáng. |
| BLOCKED | API chuẩn `/v1/*` theo khóa tenant | Khóa `agw_*` hiện sử dụng `/v1/tenant/*`; endpoint CLI legacy vẫn giữ cơ chế auth cũ. Cần tích hợp middleware một cách không phá compatibility. |
| NOT STARTED | Thanh toán ngân hàng / subscription | Ngoài phạm vi hiện tại. |
| BLOCKED | Provider image/video thực, browser E2E | Chưa gọi request AI có phí, chưa có phê duyệt vận hành production. |

## Endpoint native đã có / bổ sung

**Quản trị, bắt buộc Management Key:**

- `GET /v0/management/tenants/users`, `POST /users`, `PUT /users/{id}`, `POST /users/{id}/quota`, `POST /users/{id}/status`, `DELETE /users/{id}`.
- `POST /users/{id}/keys` (legacy), `POST /users/{id}/keys/scoped` (khóa mới có scope riêng).
- `GET /keys`, `POST /keys/{id}/revoke`, `POST /keys/{id}/quota`, `POST /keys/{id}/rate`.
- `GET/POST /keys/{id}/grants`, `GET/POST /keys/{id}/defaults`, `DELETE /keys/{id}/defaults/{kind}`.
- `GET/POST /models`, `GET/POST /grants`, `GET/POST /defaults`, `GET/POST /prices`.
- `GET /capabilities`, `GET /overview`, `GET /stats?range=today|yesterday|7d|30d|all`, `GET /request-logs?limit=50&offset=0`.
- `GET /jobs`, `GET /jobs/{id}`, `POST /jobs/{id}/reconcile`, `GET /billing`, `GET /usage`, `GET/POST /plugins`, các lệnh approve/disable.

**Khách hàng, bắt buộc `Authorization: Bearer agw_...`:**

- `GET /v1/tenant/models`, `GET /v1/tenant/capabilities`, `GET /v1/tenant/quota`, `GET /v1/tenant/usage`.
- `GET /v1/tenant/jobs`, `GET /v1/tenant/jobs/{id}`, `POST /v1/tenant/jobs/{id}/cancel`.
- `POST /v1/tenant/models/{model}/{text|image|video}/generate`, `POST /v1/tenant/default/{kind}/generate`.
- Alias `text-default`, `image-default`, `video-default` trong đường dẫn models (chỉ trỏ model đã cấp quyền).
- Các lệnh video/chỉnh ảnh tham chiếu hiện trả 501, không được coi đã triển khai.

## Hướng dẫn sử dụng hiện tại

1. Vào giao diện CPAMC → **Khách hàng & API**, sử dụng Management Key CLI đã kết nối.
2. Tạo khách hàng và khai báo quota tháng.
3. Trong **Danh mục AI**, cấu hình model upstream có adapter khả dụng và bật model phù hợp.
4. Trong mục cấp khóa riêng, chọn khách hàng, nhập tên và thời hạn khóa, chọn model Text/Ảnh/Video được phép và model mặc định. Không chọn model Video nếu adapter chưa xác minh.
5. Sau khi tạo thành công, sao chép `agw_*` ngay. Chỉ hash lưu trong DB.
6. Client dùng Base URL `http://127.0.0.1:8317` trong môi trường local. Gửi `Authorization: Bearer agw_...` và `Idempotency-Key: <id duy nhất>`. Ví dụ POST đến `/v1/tenant/default/text/generate` với JSON `{ "prompt": "Xin chào" }` và GET `/v1/tenant/jobs/{id}` để đọc kết quả khi hoàn tất.
7. Theo dõi **Quota & Credit**, **Tác vụ**, **Nhật ký API** để đối soát. Không coi credit nội bộ là thanh toán thật.
8. Muốn mở cho khách hàng ngoài Internet, phải thiết lập HTTPS, firewall, CORS theo domain, quyền data, chính sách retention và kiểm thử production trước.

## Kiểm thử nghiệm thu theo yêu cầu

| Nhóm | Kết quả | Ghi chú |
| --- | --- | --- |
| Ba khách hàng A (Text), B (Text+Ảnh), C (Text+Ảnh+Video) | PASS offline | Model giả lập offline, lọc model theo từng khóa. |
| Khóa API thật được sinh an toàn / auth / thu hồi | PASS offline | Hash SHA-256 của secret ngẫu nhiên; không trả hash admin. |
| Phân quyền, model default, chống chéo Key | PASS offline | HTTP 403/404 cho model/task không thuộc quyền. |
| Quota và giới hạn pool | PASS offline | Transaction Bolt và test Claim đồng thời. |
| Trạng thái queue/idempotency/restart | PASS offline | Không gửi POST lại khi kết quả không rõ. |
| Nhật ký API, request ID và thống kê DB | PASS offline | Backend chỉ nhận và xử lý HTTP giả lập. |
| Tạo Text upstream thật | BLOCKED | Không gửi request AI có phí. |
| Tạo ảnh/video upstream thật | BLOCKED | Không gửi AI có phí; video adapter tenant còn 501. |
| Xem/tải ảnh hoặc video thật | BLOCKED | Không có kết quả provider được thử thực tế. |
| Kiểm tra browser click e2e và production | BLOCKED | Chưa triển khai binary/giao diện mới vào môi trường đang vận hành. |
| Tổng số liệu mọi legacy endpoint/Provider | PARTIAL | Mới thống kê request log tenant, không đồng nhất toàn bộ traffic CLI. |
| Bảo mật log và sở hữu task | PASS offline | Không log secrets, key kiểm tra ownership. |
| Thanh toán, file storage/media/polling | NOT STARTED / BLOCKED | Cần thiết kế/kiểm chứng thêm trước khi phục vụ thương mại. |

## Những hạn chế cần giải quyết trước khi mở bán API

- Áp đặt quyền khóa tenant lên các endpoint chuẩn `/v1/chat/completions`, `/v1/images`, `/v1/videos` nhưng không ảnh hưởng khóa legacy đang dùng.
- Kết nối toàn bộ catalog và capability model thực tế từ CLI để không phải tạo model thủ công hoặc suy đoán hỗ trợ.
- Tích hợp data quota nguồn cấp từ hệ thống Quota hiện có mà không sửa hệ thống upstream.
- Bổ sung metric token đầu vào/đầu ra, ảnh/video và thời lượng khi có usage thật.
- Xử lý file upload và storage riêng tư, metadata, signed URLs, retention, ownership, tải kết quả media.
- Bổ sung ghi nhật ký mọi request sau middleware và history dài hạn có chỉ mục/pagination server-side.
- Xây dựng resume GET polling theo upstream ID và credit ledger đảm bảo idempotency khi mất kết nối.
- Kiểm tra an toàn trình duyệt thực với role admin, không gọi AI paid để test.

**Không push mã nguồn, không triển khai công khai, không thay đổi dữ liệu production ở giai đoạn này.**

## Danh sách file và kết quả build đã xác nhận

**CLIProxyAPI-Source** (commit `61ac9c1`, nhánh `feat/cli-tenant-native`):

- `internal/tenantcli/key_scope.go` — KeyGrant/KeyDefault/expiry và phép giao model riêng mỗi khóa.
- `internal/tenantcli/store.go` — buckets mới, metadata người dùng/API Key, auth scope, quyền job, sửa hồ sơ.
- `internal/tenantcli/extra.go` — quota API Key và kiểm tra sở hữu khi hủy job.
- `internal/tenantcli/http.go` — endpoint scoped key, thống kê, nhật ký, admin job details, client quota/usage/task.
- `internal/tenantcli/reporting.go` — scan số liệu tenant thật, request audit metadata giới hạn dung lượng.
- `internal/tenantcli/safety_test.go` — kiểm thử quyền từng khóa, expiry, chống xem/hủy task chéo.
- `internal/tenantcli/integration_scope_test.go` — kiểm thử A/B/C giả lập offline, không gọi upstream.
- `docs/tenant/openapi.yaml`, `internal/tenantcli/static/docs/openapi.yaml` — hợp đồng API mới.
- `docs/tenant/IMPLEMENTATION_STATUS_VI.md` — bản báo cáo này.

**AI-Gateway/CPAMC** (commit `31e2682`, nhánh `main`, chỉ sửa giao diện CPAMC, không thêm backend):

- `src/features/tenant/tenantApi.ts` — kết nối đúng CLI 8317 khi frontend local 6969, chẩn đoán 404/non-JSON.
- `src/features/tenant/KeyPermissionPanel.tsx` và `.module.scss` — tạo/chỉnh scoped API Key, chọn model theo ba nhóm, chặn khi server chưa hỗ trợ.
- `src/features/tenant/TenantTelemetryPanel.tsx` và `.module.scss` — thống kê từ DB thật, quota, log và xuất CSV trang hiện tại.
- `src/features/tenant/TenantTaskPanel.tsx` và `.module.scss` — lọc task, xem chi tiết, copy lỗi, tải JSON đầu ra.
- `src/features/tenant/TenantPage.tsx` — kết nối các panel vào tab hiện có.
- `tests/tenantApiOrigin.test.ts` — ba tình huống localhost/remote Base URL.

**Lệnh thực thi và bằng chứng:**

- `go test -count=1 ./internal/tenantcli ./internal/api -run '^TestTenant'`: PASS.
- `go test -run '^TestTenantThreeCustomers' -v ./internal/tenantcli`: PASS (3 khách, model scopes và task isolation offline).
- `go vet ./internal/tenantcli`: PASS.
- `go build -o .../cli-proxy-api-tenant-staged-final ./cmd/server`: PASS (binary staging ~107 MB).
- Cổng staging `18317`: `/healthz`, `/management.html`, `/management/tenants/`, `/stats`, `/request-logs`, `/keys` HTTP 200 đúng loại nội dung; admin không có key bị 401. Cổng staging đã dừng.
- `bun run type-check`, `bun run build`, `bun test tests/tenantApiOrigin.test.ts`: PASS (3/3 bài test local origin).
- `bun run lint` toàn CPAMC: FAILED bởi 3 lỗi đã có trong thư mục `extensions/tenant-gateway/` chưa được đưa vào phạm vi sửa; lint các file tenant mới đạt. Không chỉnh sửa extension cũ.
- Backend production `8317` vẫn trả `/healthz` HTTP 200, phiên bản cũ chưa có `/stats` và `/request-logs` (404 với Management Key hợp lệ).
- Frontend CPAMC `6969` trả HTTP 200 và bản bundle đã chứa mã giao diện mới, nhưng chưa nghiệm thu thao tác nhấn/ghi thực trên trình duyệt.

**Quyết định triển khai:** Chưa thay binary production, không ghi data tenant thử vào DB sản xuất, không push GitHub. Cần kiểm thử quyền và tích hợp `/v1` chuẩn, media, provider quota trước khi phát hành cho khách hàng thực.


## Vòng kiểm thử bổ sung ngày 01/12/2026 — API chuẩn và đối soát

- **PASS offline:** `StandardAPIKeyGuard` được đăng ký tại `/v1` trước middleware legacy. `GET /v1/models` bằng khóa `agw_*` trả danh sách model đã cấp cho Key, còn khóa legacy vẫn đi qua middleware cũ. Các POST `/v1/chat/completions`, `/v1/images/generations`, `/v1/videos` bằng khóa tenant trả **501**, không gọi API upstream chưa được đo/bảo vệ. Test `TestTenantStandardAPIKeyGuardIsolation` đã chạy thành công.
- **PASS offline:** `Reconcile(settle)` với upstream đã ghi nhận mức sử dụng nhưng không có kết quả ghi trạng thái `settled_no_result`, tính credit theo snapshot giá của chính job; `Usage()` và `Stats()` tính credit đã quyết toán thay vì làm mất phí trong trạng thái `failed`. Test `TestTenantReconcileChargesOnceWithoutUpstreamResult` và `TestTenantReconcileReleaseCannotDoubleRefund` PASS.
- **PASS:** `go test -count=1 ./internal/tenantcli ./internal/api -run '^TestTenant'`, `go vet ./internal/tenantcli ./internal/api` và `go build -o .../cli-proxy-api-tenant-v2 ./cmd/server` thành công. Binary staging `cli-proxy-api-tenant-v2` ở thư mục `.tools/build`, không thay bản chạy `8317`.
- **PASS:** CPAMC chạy `bun test tests/tenantApiOrigin.test.ts`, ESLint file panel thay đổi, và `bun run build` thành công. Trạng thái `settled_no_result` hiện được dịch là **Đã tính phí · thiếu kết quả** trong chi tiết task.
- **PARTIAL / BLOCKED:** Một lệnh kiểm thử HTTP staging tạo khách hàng và khóa thử bị hệ thống công cụ chặn trước khi thực thi; không coi đó là PASS. Bài kiểm thử HTTP Gin dùng DB riêng đã PASS, nhưng không thay thế nghiệm thu browser hoặc kiểm thử Provider thật.
- **An toàn:** Cổng thử `18317` đã dừng; production `8317`, config, OAuth, cookies và dữ liệu khách hàng không bị sửa. Chưa push GitHub.

**Chưa đạt:** full OpenAI-compatible synchronous responses/streaming cho khóa tenant; toàn bộ `/v1` tương thích cần bảo đảm usage và provider mapping; upload media, task polling, thời lượng video, quota nguồn Provider và billing production.

### Bảo toàn khóa legacy trùng tiền tố (kiểm tra hồi quy bổ sung)

- Bộ định tuyến `/v1` chỉ chặn hoặc xử lý các khóa thực sự nằm trong sổ khóa tenant đã cấp; khóa legacy trùng tiền tố `agw_` nhưng không có trong tenant DB vẫn được đưa tới middleware xác thực CLI cũ.
- API Key tenant đã bị thu hồi/hết hạn vẫn nằm trong sổ khóa và tiếp tục bị từ chối ngay từ middleware.
- Test `TestTenantStandardAPIKeyGuardIsolation` kiểm tra cả ba trường hợp: scoped key, khóa tenant sai/thu hồi và khóa legacy (kể cả tiền tố trùng) để không phá hệ thống xác thực cũ.
- `go test -count=1 -run '^TestTenant' ./internal/tenantcli ./internal/api`, `go vet ./internal/tenantcli ./internal/api` và build binary staging cuối: PASS. Chưa đưa staging vào tiến trình production.

## 01/12/2026 — Trung tâm tài khoản và kho tác vụ

- Thêm giao diện **Tài khoản API**: một form duy nhất có tên tài khoản, tên ứng dụng, quota, tốc độ và 3 lựa chọn Text / Hình ảnh / Video từ danh mục model CLI hiện có. Có tùy chọn không cấp từng loại; cần chọn ít nhất một loại. Mỗi lựa chọn có giá credit/yêu cầu.
- `POST /v0/management/tenants/accounts`: route bảo vệ bằng Management Key; xác minh model upstream trong catalog CLI đang chạy; `Store.CreateAccount` ghi user, key scoped, model, grants, default và giá riêng theo user trong **một transaction Bolt**. Trả secret một lần, không đưa plaintext/hash vào danh sách key.
- `GET /v0/management/tenants/accounts/:user/overview`: thống kê riêng của tài khoản từ dữ liệu tenant. `GET /task-summary`: tổng số tác vụ, trạng thái, credit của mọi tài khoản tenant. `GET /tasks`: lọc user/key/type/status/query, phân trang server-side limit tối đa 100; không giới hạn truy xuất ở 500 tác vụ gần đây.
- Giao diện **Kho tác vụ** lấy dữ liệu thực qua `/tasks`, có tìm kiếm/lọc/trạng thái, nút mở chi tiết; `/jobs/:job` quản trị trả thông tin, lỗi và kết quả đã lưu. UI hỗ trợ xem văn bản, ảnh base64/HTTP và video HTTP khi có URL hợp lệ. Không phát sinh lại POST upstream khi xem kết quả.
- Chuyển thao tác tạo tài khoản sang tab Tài khoản API. Các thao tác cấp key riêng/điều chỉnh trước đây còn trong **Quản lý nâng cao**.
- PASS: TestTenantAccountCreateAtomicModelsAndKey, TestTenantAccountCreateRollbackOnInvalidConfiguration, TestTenantTaskWarehousePaginationAndSummary; Go tenant/api tests, vet và build binary.
- PASS: TypeScript, ESLint các file tenant thay đổi, Vite production bundle. CPAMC `6969` tải bundle có tính năng mới.
- PASS: staging `/task-summary`, `/tasks` trả JSON 200, thiếu quản trị trả 401. Production CLI đã backup binary/tenant DB/config và nâng cấp lên PID `67843`, port `8317`, xác minh legacy UI/model list + endpoint mới + catalog 36 models; không thay OAuth/cookie/key.
- Hạn chế: những tác vụ từ các khóa CLI legacy chưa tự thuộc khách hàng tenant và **không có trong kho tenant**; catalog CLI không xác nhận khả năng ảnh/video từng model, video adapter tenant vẫn HTTP 501. Chưa thực hiện AI paid test hoặc browser E2E click đầy đủ.
- Sao lưu production: `/Users/phamminh/Desktop/app/.tools/tenant-backups/cli-account-hub-20261201-1812`.

## 01/12/2026 — Nâng cấp Quản trị, lịch sử lỗi và dashboard (bản v4)

### Đã thực hiện trong mã nguồn thực

- Giữ nguyên mô hình một CLIProxyAPI tại port `8317` và CPAMC tại `6969`, không tạo Gateway/website khách hàng.
- `/v0/management/tenants/request-logs` hỗ trợ phân trang và bộ lọc theo khách hàng, API Key, mã HTTP, khoảng thời gian UTC và `errors_only=true`; nhật ký giữ metadata request, endpoint dạng mẫu, HTTP status, duration, Job ID nếu có, mã lỗi suy ra từ HTTP khi backend không trả mã rõ ràng. Rejected/failed request **không tự tạo một tác vụ AI mới** để tránh đếm phí nhầm.
- `/stats` có thêm `request_successful`, `request_rejected`, `request_errors`, `request_success_rate`, `average_latency_ms` dựa trên bản ghi thực. Đếm yêu cầu HTTP khác đếm tác vụ tạo nội dung. Chỉ số không bao gồm traffic API legacy chưa thuộc tenant.
- Lưu các chuyển trạng thái thực của tác vụ mới trong `Job.Timeline` (queue/running/completed/unknown/cancelled/reconcile). Tác vụ cũ không có event trước đây thì không hiển thị timeline giả. Mỗi mốc lưu UTC time; giới hạn 64 mốc mỗi tác vụ.
- Chặn JSON request chứa trường cấu trúc credential (authorization, cookie, password, API key, token xác thực...), không lưu request đó vào DB. Che các trường nhạy cảm trong JSON kết quả provider trước khi ghi vào DB. Đây không phải công cụ phát hiện mọi chuỗi secret tự do nằm trong prompt.
- Ngừng tự động xóa 2.000 nhật ký khi vượt 20.000 bản ghi. Chính sách retention/dọn dữ liệu sẽ cần cấu hình rõ và backup trước khi thực thi; theo dõi dung lượng DB vẫn là việc cần bổ sung.
- CPAMC: thêm trang Nguồn cung cấp AI, Tài liệu API, Cài đặt có dữ liệu thực từ catalog và capabilities; không tạo nút bật giả. Kho tác vụ hiển thị timeline, yêu cầu gốc (chỉ admin), kết quả đã lưu; trang Nhật ký có bộ lọc lỗi/khách hàng/mã HTTP và CSV; Tổng quan hiển thị latency, success rate và bộ lọc ngày tùy chỉnh. Theme vẫn dùng biến CSS chung.
- API OpenAPI trong nguồn và bản nhúng đã được cập nhật cho tham số filter nhật ký.

### Kiểm thử / trạng thái giới hạn

- PASS offline: `TestTenantRequestLogFiltersAndMeasuredStats`, `TestTenantPersistedJobTimeline`, `TestTenantCredentialsCannotEnterTaskDatabase`, cùng bộ Go test tenant/api trước đó. Không gửi AI paid request.
- PASS staging: CLI cách ly `18317` HTTP 200 ở `/stats`, `/request-logs`, `/tasks`, OpenAPI; thiếu Management Key trả 401. Dữ liệu production không dùng cho các kiểm thử này.
- PASS frontend: ESLint các file tenant thay đổi, TypeScript, Vite singlefile bundle. Không thay đổi thư mục extension cũ có sửa đổi riêng.
- Chưa hoàn thành: media storage có kiểm soát, mô hình image/video có capability xác minh theo từng model, token/image/video usage thật, polling có khả năng khôi phục, API chuẩn `/v1` hoàn toàn tương thích cho tenant key, audit thao tác admin và browser click E2E. Các adapter chưa chứng minh được vẫn fail-closed.
- Không xóa/migrate tài khoản legacy hoặc dữ liệu task cũ. Bảo toàn các thay đổi chưa commit có từ trước trong working tree.

### Kiểm tra production cuối — native tenant request audit

- Sau khi Go tenant tests/vet và build binary v5 PASS, đã sao lưu binary/config và database khi CLI đã dừng vào `/Users/phamminh/Desktop/app/.tools/tenant-backups/cli-request-audit-20261201`.
- Đã thay binary và khởi động lại CLI chính: PID `74259`, cổng `8317`, `/healthz`, `/management.html`, `/management/tenants/` đều HTTP 200.
- Đã kiểm tra `/users` có 2 tài khoản được giữ nguyên; catalog CLI có 36 model; `/stats`, `/request-logs`, `/tasks` trả JSON 200; gọi Management API không có key trả HTTP 401. CPAMC `6969` HTTP 200.
- `StandardAPIKeyGuard` bổ sung ghi Request ID và metadata HTTP cho khóa tenant thật qua `/v1/*` (đặc biệt các POST chưa hỗ trợ trả 501). Không chuyển khóa API legacy vào tenant guard và không đọc request body hay Authorization header để ghi log.
- Giao diện Kho tác vụ có thêm bảng HTTP error/rejected requests, tách biệt tác vụ tạo nội dung; các bản ghi này không tự tạo Job ID và không tính credit. Frontend đã chạy TypeScript + Vite build thành công, kiểm tra bundle HTTP tại `6969` chứa các phần mới.
- Chrome debugger cục bộ không truy cập được trong phiên này, nên **chưa xác nhận click-through/console bằng Chrome hiện có**; không mở profile Chrome mới.
- Không gọi AI thực có phí, không push GitHub; không can thiệp ứng dụng khác. Giữ nguyên các thay đổi chưa commit tồn tại trước phiên này.

### Bổ sung 2026-12-01 22:10 — tra cứu model chuẩn theo khóa tenant

- Đã mở an toàn `GET /v1/models/{model}` cho API Key tenant: chỉ trả model thực sự được cấp quyền, model khác trả 404; không đi qua middleware/handler legacy. `GET /v1/models` tiếp tục hoạt động; POST chuẩn vẫn trả 501 cho tenant để tránh bypass quota/billing.
- Đã bổ sung regression test cho model được cấp quyền, model không được cấp, không lọt handler legacy; mở rộng kiểm tra số dòng request audit. Hai bản OpenAPI (docs và static nhúng) được cập nhật đồng bộ.
- PASS `go test -count=1 ./internal/tenantcli ./internal/api -run '^TestTenant'`, `go vet ./internal/tenantcli ./internal/api`, build `./cmd/server` và `git diff --check`. Không gọi nhà cung cấp AI có phí.
- Backup binary/config và bản DB sau khi dừng CLI: `/Users/phamminh/Desktop/app/.tools/tenant-backups/cli-model-detail-20261201-2209/`. Đã triển khai binary v6 vào CLI thực; PID `75897`, cổng `8317`, `/healthz`, `/management.html`, docs và các API quản trị users/catalog/tasks/request-logs đều trả HTTP 200. Vẫn giữ 2 users, 36 catalog models; CPAMC `6969` HTTP 200.
- **PARTIAL**: chỉ mở thêm tra cứu model; tính tương thích POST sync/stream của `/v1/chat/completions`, media, usage thực và E2E trên Chrome chưa hoàn thiện. Chưa push GitHub và không sửa dữ liệu xác thực.
