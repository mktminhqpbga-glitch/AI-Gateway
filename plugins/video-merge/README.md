# Plugin Ghép video

Plugin đăng ký mục **Ghép video** trong menu tiện ích của CLIProxyAPI.
Giao diện AI-Gateway cũng hiện nút mở plugin trên trang **Kho tác vụ** khi
plugin đã được bật và nạp thành công.

## Cài trên Mac Intel

Mở Terminal trong thư mục repo đang dùng. Ví dụ bên dưới dùng thư mục
`runtime/plugins` cho thư viện plugin. Nếu CLIProxyAPI đang dùng vị trí khác
trong `plugins.dir`, hãy đặt thư viện vào thư mục `darwin/amd64` bên trong
vị trí đó. Bước build dùng Bun, Python 3 và trình biên dịch C của Xcode Command
Line Tools.

```sh
(cd plugins/video-merge && bun install --frozen-lockfile && \
  python3 build.py --output-dir ../../runtime/plugins/darwin/amd64)
```

Trong cấu hình CLIProxyAPI, bật hệ thống plugin và mục `video-merge`.
Giữ các mục plugin hiện có khi thêm đoạn cấu hình.

```yaml
plugins:
  enabled: true
  configs:
    video-merge:
      enabled: true
```

Khởi động lại dịch vụ để nạp thư viện, rồi mở **Kho tác vụ → Ghép video**.
Bạn cũng có thể mở **Ghép video** bên dưới mục plugin ở thanh bên. Chế độ chạy
AI-Gateway với CLIProxyAPI riêng cài thư viện vào thư mục plugin của CLIProxyAPI.

Trên Linux, dùng cùng lệnh build với thư mục plugin ứng với hệ điều hành và
kiến trúc, ví dụ `../../runtime/plugins/linux/amd64`.

## Sử dụng

1. Chọn ít nhất hai tệp video từ máy. Với video trong Kho tác vụ, tải clip về
   trước rồi chọn các tệp vừa tải.
2. Dùng nút ↑ và ↓ để sắp thứ tự phát.
3. Bấm **Ghép video**, xem trước và bấm **Tải video MP4**.

Plugin chạy trong trình duyệt bằng WebAssembly. Clip được xử lý trên thiết bị
đang mở trang. Mỗi lần ghép hỗ trợ tối đa 12 clip, tổng dung lượng 150 MiB và
tổng thời lượng 10 phút. Tệp xuất dùng MP4 H.264/AAC ở 30 fps, theo khung hình
của clip đầu tiên với cạnh dài tối đa 1280 px. Clip khác tỷ lệ được đệm viền để
giữ trọn khung hình. Clip có tiếng giữ âm thanh và clip im lặng được ghép với
một đoạn âm thanh im lặng tương ứng.

Plugin dùng C ABI của CLIProxyAPI cho các tài nguyên tĩnh. Phiên bản
`@ffmpeg/core` được khóa trong `bun.lock`. Mã nguồn và giấy phép GPL của
FFmpeg WebAssembly nằm trong [repo FFmpeg.wasm](https://github.com/ffmpegwasm/ffmpeg.wasm).

## Kiểm thử

Sau khi build giao diện và plugin, chạy thử với executable CLIProxyAPI,
Chromium, Playwright cho Python và `ffmpeg`/`ffprobe` có sẵn trong PATH.
Phép thử dùng cấu hình tạm và tự tạo clip mẫu.

```sh
python3 plugins/video-merge/smoke_test.py \
  --server /duong/dan/cli-proxy-api \
  --plugin plugins/video-merge/dist/video-merge-v1.0.0.so
```
