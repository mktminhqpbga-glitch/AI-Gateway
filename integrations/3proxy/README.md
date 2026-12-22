# Dùng 3proxy với AI-Gateway

3proxy chạy cùng máy với AI-Gateway và cung cấp SOCKS5 tại `127.0.0.1:1080`. Kết nối ra ngoài dùng đường mạng của máy đó. Mọi ứng dụng trên cùng máy đều có thể kết nối vào cổng loopback này.

1. Cài 3proxy hoặc build theo [hướng dẫn chính thức cho macOS và Linux](https://github.com/3proxy/3proxy/blob/0.9.9.5/README.md). Từ thư mục gốc của AI-Gateway, mở một Terminal và chạy:

   ```bash
   3proxy integrations/3proxy/local.cfg
   ```

   Nếu dùng binary vừa build, thay `3proxy` bằng đường dẫn đến binary đó. Giữ Terminal mở trong lúc dùng proxy. Nếu cổng `1080` đang bận, đổi `-p1080` trong một bản sao cấu hình rồi dùng cổng mới trong URL Proxy.

2. Trong **Bảng cấu hình → Cấu hình mạng → URL Proxy**, nhập `socks5://127.0.0.1:1080` rồi lưu. Nếu chỉnh YAML, cập nhật khóa này trong mục `requests` hiện có:

   ```yaml
   requests:
     proxy-url: "socks5://127.0.0.1:1080"
   ```

   Credential có URL proxy riêng hoặc chọn `direct` vẫn dùng thiết lập của credential đó.

3. Nếu dùng Muse Video, đợi các tác vụ đang chạy hoàn tất rồi khởi động lại worker để đọc cấu hình mới. `MUSE_VIDEO_BROWSER_PROXY`, nếu đã được đặt, ưu tiên hơn URL Proxy của Gateway. [Cấu hình worker Muse Video](../../plugins/muse-video/README.md)

Để chỉ dùng 3proxy cho Muse Video, đặt `MUSE_VIDEO_BROWSER_PROXY=socks5://127.0.0.1:1080` trong môi trường khởi động worker. Gateway tiếp tục sử dụng URL Proxy chung đang có.

Để tắt 3proxy, khôi phục URL Proxy trước đó hoặc gỡ biến proxy đã đặt riêng cho Muse. Khởi động lại worker nếu có rồi dừng 3proxy bằng `Ctrl+C` trong Terminal đang chạy nó.
