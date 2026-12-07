# AI-Gateway cho Toonflow 2.0

Bản tích hợp độc lập dưới dạng nhà cung cấp media tùy chỉnh. Các node ảnh và video
trong Toonflow gửi tác vụ đến AI-Gateway qua API khách hàng. AI-Gateway xử lý model,
phân quyền và quota. Toonflow nhận tệp kết quả để lưu trong dự án.

## Cùng một commit cho Local và Proxy

Khi cập nhật, dùng cùng commit AI-Gateway để build backend và lấy plugin. Trong
checkout dùng cho bản cập nhật, chạy `git rev-parse HEAD` để xem commit và đóng
gói cả hai chế độ từ đó bằng Python 3:

```sh
python3 integrations/toonflow/package.py --output-dir ~/Downloads
```

Hai ZIP có cùng mã commit trong tên tệp. `SOURCE.txt` trong mỗi ZIP ghi commit
đầy đủ và chế độ tương ứng. Có thể chọn commit cụ thể bằng `--ref <SHA>`.

| Chế độ | Địa chỉ plugin media | Địa chỉ AI văn bản |
| --- | --- | --- |
| Local | `http://127.0.0.1:8317` | `http://127.0.0.1:8317/v1` |
| Proxy HTTPS | `https://gateway.example.com` | `https://gateway.example.com/v1` |

Chọn Local khi máy chủ Toonflow truy cập được loopback của máy chạy Gateway.
Với Proxy, thay `gateway.example.com` bằng tên miền của bạn. Nếu dùng Caddy,
trỏ DNS về máy chủ Caddy rồi chạy cấu hình mẫu. Caddy dùng cổng 80 và 443 để
phục vụ HTTPS và cấp chứng chỉ. Có thể để Gateway lắng nghe `127.0.0.1:8317`
khi hai dịch vụ cùng máy. Nếu Caddy ở máy khác, đặt `AI_GATEWAY_UPSTREAM`
thành địa chỉ nội bộ và cổng mà Caddy truy cập được.
[Caddyfile](Caddyfile)

```sh
AI_GATEWAY_HOST=gateway.example.com caddy run --config Caddyfile --adapter caddyfile
```

## Cài đặt

1. Trong AI-Gateway, mở **Khách hàng & API**, tạo hoặc chọn một khóa khách hàng
   dạng `agw_…` và cấp quyền cho route ảnh, video cần dùng. Hãy chạy backend
   AI-Gateway có API `/v1/tenant`.
2. Trong Toonflow 2.0, mở **Settings → Media Models → Add Media Provider →
   Custom Provider → Import file**. Chọn **`aiGateway.ts`** và lưu nhà cung cấp.
   Nếu giao diện dùng tiếng Trung, đường dẫn là **设置 → 媒体模型 → 添加媒体供应商 →
   自定义供应商 → 文件导入**.
3. Mở cấu hình **AI-Gateway** vừa thêm. Điền địa chỉ backend
   (ví dụ `http://127.0.0.1:8317`) và khóa khách hàng. Ô mật khẩu nhận khóa trực tiếp.
   Nếu backend dùng reverse proxy, giữ nguyên phần tiền tố của URL.
   Khi Toonflow chạy trong Docker hoặc trên máy khác, nhập địa chỉ mà **máy chủ
   Toonflow** có thể truy cập. Dùng HTTPS khi gửi khóa qua mạng.
4. Đặt **ID model ảnh** và **ID model video** bằng ID route mà khóa được cấp trong
   AI-Gateway. Có thể để trống để dùng route mặc định của khóa. Nếu chỉ có một
   route cùng loại khả dụng, plugin sẽ chọn route đó.
5. Trong node ảnh hoặc video, chọn nhà cung cấp **AI-Gateway** rồi chọn
   **AI-Gateway · Ảnh** hoặc **AI-Gateway · Video**.

## Cuộc trò chuyện Muse Video

Plugin 2.1 cho phép chọn **Tạo cuộc trò chuyện mới** hoặc **Dùng cuộc trò chuyện có sẵn**.
Đặt chế độ mặc định trong cấu hình nhà cung cấp **AI-Gateway**. Trong từng node
video, mục **Cuộc trò chuyện Muse** có thể ghi đè mặc định cho lần chạy đó.

Dùng bản AI-Gateway có hỗ trợ tính năng này và worker trong thư mục
`muse-video/` của gói ZIP. Để dùng một cuộc trò chuyện có sẵn, quản trị viên
gán URL cuộc trò chuyện cho **ID khóa khách hàng** trong môi trường chạy của
AI-Gateway:

```bash
export MUSE_VIDEO_PLUGIN_THREADS='{"ID_KHOA":"https://muse.ai/thread/ID_CUOC_TRO_CHUYEN"}'
```

Lấy `key_id` từ `GET /v1/tenant/usage` với khóa `agw_…` đang dùng trong Toonflow.
Khởi động lại Gateway sau khi cấu hình và cập nhật worker. Tài khoản Muse đã
đăng nhập trong worker phải mở được cuộc trò chuyện. Mỗi URL chỉ gán cho một
khóa; nếu chưa gán, Gateway sẽ từ chối chế độ dùng cuộc trò chuyện có sẵn.

Cửa sổ của chế độ **Tạo cuộc trò chuyện mới** tự đóng sau 30 giây rảnh, tính
từ lúc tạo và tải video xong. Khi chọn **Dùng cuộc trò chuyện có sẵn**, worker
giữ riêng cửa sổ của cuộc trò chuyện đã gán để dùng tiếp ở lần gửi sau. Với
worker đang chạy riêng, đợi tác vụ hoàn tất rồi khởi động lại worker từ bản mới.

Chế độ tạo cuộc trò chuyện mới là mặc định và không cần khai báo URL. Chế độ dùng
cuộc trò chuyện có sẵn gửi thêm một mã theo dõi ngắn trong tin nhắn Muse để nhận
diện video của lần gửi hiện tại, kể cả khi video cũ tải muộn.

## Google Veo

Với plugin 2.2, chọn **AI-Gateway · Google Veo** trên node tạo video. AI-Gateway
cần route video Veo qua tài khoản dịch vụ Vertex AI, đã cấp cho khóa
`agw_…`. Nếu khóa có nhiều route Veo, đặt route mong muốn làm mặc định hoặc
điền ID route đó ở **ID model video**. Node hỗ trợ prompt, một ảnh khung đầu
PNG/JPEG, 720p ở 4/6/8 giây và 1080p ở 8 giây.

## Khả năng

- Tạo ảnh và video bằng prompt. Ảnh tham chiếu PNG, JPEG và WebP được hỗ trợ khi
  route báo hỗ trợ, tối đa 7 ảnh với tổng dung lượng 20 MB. Với ảnh URL, tải tệp
  vào dự án Toonflow trước khi chọn làm tham chiếu.
- Plugin gửi các thông số phổ biến như tỷ lệ khung hình và thời lượng. Kích thước,
  thời lượng và độ phân giải áp dụng theo adapter của route. Ví dụ, adapter Muse
  Video dùng prompt và ảnh tham chiếu, còn thông số đầu ra do worker Muse quyết định.
- Toonflow có thể khôi phục tác vụ đã nhận mã từ Gateway bằng **Resume**.
  Khôi phục chỉ truy vấn tác vụ cũ. Nếu đã gửi mà chưa nhận mã tác vụ, kiểm tra
  Kho tác vụ của AI-Gateway trước khi bấm tạo lại.
- Mask, khung đầu/cuối riêng, tham chiếu video hoặc audio, tùy chọn thêm tiếng vào
  video và watermark chưa có trong plugin này. Voice TTS là tác vụ riêng.

### Model văn bản

Muốn dùng AI-Gateway trong phần viết kịch bản hoặc Agent có sẵn của Toonflow, thêm
nhà cung cấp trong **Cài đặt → AI văn bản → Nhà cung cấp tùy chỉnh**.

1. Cập nhật backend AI-Gateway lên bản hỗ trợ chat bằng khóa khách hàng. Trong
   **Khách hàng & API**, cấp cho khóa `agw_…` quyền sử dụng route văn bản cần dùng.
2. Điền `https://địa-chỉ-gateway/v1` vào ô **Địa chỉ API**, chọn **OpenAI Completions**,
   rồi dán khóa `agw_…` vào ô **API Key**. Xóa mục `Authorization` trong header
   tùy chỉnh nếu mục này đang ghi đè khóa. Dùng địa chỉ mà máy chủ Toonflow truy
   cập được nếu chạy trong Docker hoặc trên máy khác.
3. Tải danh sách model, chọn ID route được cấp trong Gateway (ví dụ
   `cli-text-gpt-6-sol`) và thử gửi `hi`. Route chat dùng cùng quyền, quota và
   kho tác vụ của khóa khách hàng. Toonflow nhận phản hồi khi Gateway hoàn tất tác vụ.

Nếu vẫn gặp `401`, kiểm tra khóa còn hiệu lực trên đúng máy chủ AI-Gateway đã
điền ở bước 2. Khi cần **phân tích video**, chọn route văn bản Gemini có hỗ trợ
đầu vào video rồi đính kèm MP4 hoặc WebM. Route `cli-text-gpt-6-sol` dùng cho chat
văn bản. Node **Google Veo** ở phần media dùng để tạo video.

## Kiểm chứng

Đã thử với Toonflow 2.0 tại commit `2112d7c` bằng trình nạp nhà cung cấp thật.
Tạo ảnh, tạo video, tải ảnh tham chiếu và khôi phục đã được kiểm tra qua một
AI-Gateway mô phỏng cục bộ. Các model bên ngoài cần được cấp quyền và thử trên
máy của bạn.
[Toonflow 2.0](https://github.com/HBAI-Ltd/Toonflow-app/tree/2112d7cd65374d11ce67f64790705618c261f597)

Kiểm tra mã nguồn từ thư mục gốc của AI-Gateway bằng
`bun test integrations/toonflow/aiGateway.test.ts`.

## Điều chỉnh Muse Video và Voice trong bản tích hợp

### Thời lượng tạo video Muse

- Trường `museSeconds` dùng `inputNumber` (ô nhập với nút tăng/giảm) từ **0 đến 10 giây**, mặc định **10**, bước **1**. Giá trị **0** là trạng thái chưa tạo: không gửi lệnh tạo video.
- Không khai báo nút chọn thời lượng cố định khác, tránh hai bộ điều khiển chồng nhau. Với yêu cầu hợp lệ, provider chỉ gửi `seconds` từ **1 đến 10** tới API khách hàng.
- Muse Video hỗ trợ văn bản hoặc tối đa bảy ảnh tham chiếu trong adapter hiện tại. Chế độ tham chiếu được suy ra từ đầu vào thay vì yêu cầu chọn tay.
- Một video dài (ví dụ 60 giây) có thể được dựng từ nhiều đoạn dài tối đa 10 giây rồi ghép lại bằng công cụ biên tập; **plugin provider này chưa tự gửi nhiều tác vụ hoặc tự ghép video**. Không tự chạy lại tác vụ có trạng thái chưa xác định để tránh phát sinh phí.

**Lưu ý về giao diện:** phiên bản biểu mẫu ToonFlow hiện tại chưa đăng ký `ElSlider`, vì vậy trường `slider` chỉ hiển thị nhãn. `inputNumber` là điều khiển khả dụng không đòi hỏi sửa mã nguồn ToonFlow.

### Voice / Audio trong giao diện nhà cung cấp

- Trong cửa sổ chỉnh sửa nhà cung cấp AI-Gateway có thêm dòng **Voice / Audio — chưa có model TTS được xác minh**. Đây là **mục trạng thái không có quyền tạo media**, không phải mô hình thật. Không gửi tác vụ khi người dùng chọn mục này.
- Backend CLI có luồng `voice/generate` cho TTS xAI; khả năng sử dụng thực tế phụ thuộc route Voice được cấp và adapter được xác minh. Không tự chuyển `gemini-music` (hoặc model chat) sang giọng nói hay âm nhạc.
- Tệp provider cung cấp `generateAudio`: chỉ khi API `GET /v1/tenant/capabilities` chứng thực model `type: voice`, `generate: true`, adapter mới cho phép gửi `POST /v1/tenant/models/{model}/voice/generate`. Kết quả âm thanh trả qua `media_id` và lưu dưới dạng `audio`.
- Để kích hoạt thật, cần kết nối/cấp quyền xAI TTS trong CLI, tạo route Voice cho khách hàng, nhập **ID route Voice TTS đã xác minh** vào cấu hình Toonflow và chọn **AI-Gateway · Voice TTS**. Không yêu cầu API tạo thử có tính phí chỉ để kiểm tra model.
- API tạo nhạc vẫn chưa có adapter được xác minh và không được bật.

### Cấu hình mới và tính tương thích

- Plugin dùng ô **Địa chỉ AI-Gateway** để kết nối Local hoặc HTTPS Proxy. Khóa khách hàng `agw_` được nhập trong Toonflow, không đưa vào source.
- Node **AI-Gateway · Video** hỗ trợ tùy chọn trò chuyện Muse; node **Google Veo** chọn route Vertex phù hợp đã cấp quyền.
- Khi dùng Voice TTS, nhập **ID route Voice TTS đã xác minh** của khóa khách hàng. Mục trạng thái Voice mặc định bị vô hiệu hóa; không có route hợp lệ sẽ không phát tác vụ.
- Dữ liệu tác vụ Resume lưu cả địa chỉ Gateway để ngăn lấy nhầm kết quả ở server khác.
