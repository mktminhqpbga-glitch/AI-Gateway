# AI-Gateway provider cho ToonFlow

`aiGateway.ts` là **mã nguồn plugin tích hợp** AI-Gateway/CLIProxyAPI với xưởng tạo media ToonFlow. Bản được quản lý Git nằm tại đây, tách khỏi cấu hình chạy thật và không chứa khóa API.

Cài đặt hoặc cập nhật vào thư mục **providers** đang dùng của ToonFlow (chỉ sao chép tệp nguồn, không sao chép dữ liệu đăng nhập):

```bash
cp integrations/toonflow/aiGateway.ts /duong-dan/runtimeData/toonflow/providers/aiGateway.ts
```

Cấu hình AI-Gateway nằm tại `http://127.0.0.1:8317`. API Key khách hàng được nhập riêng trong cài đặt provider của ToonFlow, **không** ghi vào tệp mã nguồn và không đưa lên Git. Cấu hình runtime, cookies, khóa, cơ sở dữ liệu và media đều nằm ngoài repo này.

## Thời lượng tạo video Muse

- Trường `museSeconds` hiện dùng `inputNumber` (ô nhập với nút tăng/giảm) từ **0 đến 10 giây**, mặc định **10**, bước **1**. Giá trị **0** là trạng thái chưa tạo: không gửi lệnh tạo video.
- Không khai báo nút chọn thời lượng cố định khác, tránh hai bộ điều khiển chồng nhau. Với yêu cầu hợp lệ, provider chỉ gửi `seconds` từ **1 đến 10** tới API khách hàng.
- Muse Video hỗ trợ văn bản hoặc tối đa bảy ảnh tham chiếu trong adapter hiện tại. Chế độ tham chiếu được suy ra từ đầu vào thay vì yêu cầu chọn tay.
- Một video dài (ví dụ 60 giây) có thể được dựng từ nhiều đoạn dài tối đa 10 giây rồi ghép lại bằng công cụ biên tập; **plugin này chưa tự gửi nhiều tác vụ hoặc tự ghép video**. Không tự chạy lại tác vụ có trạng thái chưa xác định để tránh phát sinh phí.

**Lưu ý về giao diện:** phiên bản biểu mẫu ToonFlow hiện tại chưa đăng ký `ElSlider`, vì vậy trường `slider` chỉ hiển thị nhãn. `inputNumber` là điều khiển khả dụng không đòi hỏi sửa mã nguồn ToonFlow.
