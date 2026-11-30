---
name: service-usage
description: Kiểm tra mức sử dụng các dịch vụ của shop (Cloudinary, Render, TiDB Cloud, Google Vision, OpenAI, cron-job.org) so với giới hạn gói free, cảnh báo dịch vụ nào sắp hoặc đã vượt và tìm cách khắc phục. Dùng khi người dùng hỏi "check usage", "kiểm tra mức sử dụng", "có service nào vượt free không", "sao bị tính tiền", "/service-usage".
---

# Kiểm tra mức sử dụng dịch vụ & cảnh báo vượt free

Trả lời người dùng bằng **tiếng Việt**.

## 1. Kiểm tra giới hạn free còn đúng không

Giới hạn free nằm trong [services/usagecheck/limits.json](../../../services/usagecheck/limits.json) (được nhúng vào cả tool CLI và trang portal) (có `verified_at` và link nguồn cho từng dịch vụ).

- Nếu `verified_at` cách hôm nay **hơn 30 ngày**, hoặc người dùng nghi số liệu sai: dùng WebSearch tra lại giới hạn free của từng dịch vụ (ưu tiên trang chính thức trong `sources`), cập nhật `limits.json`, đổi `verified_at` thành hôm nay. Sau khi sửa phải deploy (theo `AGENTS.md`) để trang portal dùng số mới.
- Nếu các nguồn mâu thuẫn, chọn con số **chặt hơn** và ghi lại lý do trong `notes`.

## 2. Chạy tool

Cách nhanh nhất cho người dùng: trang portal **Dashboard → "Mức sử dụng dịch vụ"** (`/salev2/service-usage`, API `GET /salev2/api/service-usage?refresh=1`, cache 10 phút). Với agent, chạy CLI:

```bash
go run ./cmd/usage_check          # bảng
go run ./cmd/usage_check -json    # JSON để phân tích thêm
```

- Tool chỉ cần `RENDER_API_KEY`, có thể thêm `RENDER_SERVICE_ID` và `CRONJOB_API_KEY`, đặt trong file `.env` local (đã gitignore).
- Key Cloudinary và `DATABASE_DSN` được lấy từ biến môi trường của service trên Render, **không in ra màn hình**.
- Nếu thiếu `RENDER_API_KEY`, báo người dùng thêm vào `.env`. Không tự chép secret vào file được commit.

Trạng thái: ✅ OK · ⚠️ WARN (≥ `warn_ratio`, mặc định 80%) · 🔴 OVER (≥ 100%) · ❌ ERROR (không đọc được).

## 3. Với mỗi dòng WARN / OVER / ERROR: tìm nguyên nhân rồi đề xuất cách sửa

Báo cáo theo mẫu: **dịch vụ, chỉ số, đã dùng / giới hạn, nguyên nhân (có số liệu), cách khắc phục, ai làm (code hay người dùng thao tác trên web)**. Chỉ đưa đề xuất; sửa code hay đổi cấu hình thì phải hỏi người dùng trước.

### Cloudinary (credits tính theo 30 ngày gần nhất, 1 credit = 1 GB bandwidth = 1 GB storage = 1000 transformations)
- Xem bandwidth theo ngày: `GET https://api.cloudinary.com/v1_1/<cloud>/usage?date=YYYY-MM-DD` (chỉ nhận từ hôm qua trở về trước 3 tháng). Tìm những ngày tăng đột biến.
- Ngày có rất nhiều request mà ít GB: thường do ảnh lỗi bị tải lại liên tục (`<img @error>` lặp vô hạn), xem mixin `imgFallback` trong `resources/js/app.js`.
- Bandwidth cao: kiểm tra trang lưới có đang tải ảnh gốc thay vì thumbnail `w_400` không. Các link ảnh tạo qua `/storage/*` ([cmd/server/main.go](../../../cmd/server/main.go)) và `mediaURL` (handlers/salev2.go) chưa có `f_auto,q_auto`.
- Storage tăng (khoảng +2 GB/tháng): kiểm tra cron dọn ảnh lúc 03:00 (`/api/images/cleanup`, `CLOUDINARY_CLEANUP_ENABLED=true` trên Render) có chạy không. Shop **muốn giữ ảnh gốc**, nên không đề xuất nén ảnh gốc trừ khi người dùng hỏi.
- Muốn hạ gói trả phí về Free: Console → Settings → Billing → **Change plan → Free**, chọn áp dụng cuối chu kỳ. Chỉ hạ được khi tổng 30 ngày dưới 25 credits. **Không bấm Cancel** (sẽ khoá tài khoản, ảnh sản phẩm không hiển thị được nữa).

### Render (tính theo tháng dương lịch, cả workspace)
- **Instance hours**: cron-job.org gọi `/healthz` mỗi 10 phút để service không ngủ, nên tốn 720–744 giờ/tháng, sát mức 750. Thêm bất kỳ service free nào chạy liên tục là vượt. Cách sửa: chỉ giữ một service chạy 24/7; hoặc giãn keep-alive ra (chấp nhận khởi động chậm); hoặc nâng gói Starter cho service chính.
- **Build minutes**: quá nhiều lần deploy (Docker). Gộp commit trước khi deploy; deploy lại khi build không đổi vẫn tính phút.
- **Bandwidth**: tìm endpoint trả file lớn; ảnh phải đi qua Cloudinary (301), không trả từ Render.
- API Render **không cho xem hoá đơn**. Nếu người dùng nói bị tính tiền mà tool vẫn báo OK, nhờ họ mở Render Dashboard → Billing để xem dòng phí cụ thể, rồi đối chiếu.

### TiDB Cloud
- Tool chỉ đo được dung lượng lưu trữ. **Request Units** chỉ xem được trên TiDB Console. Nếu RU cao: tìm truy vấn chạy liên tục (polling ở frontend, cron) và query thiếu index.
- Khi hết quota free, đọc/ghi sẽ bị chậm lại (throttle) chứ không bị tính tiền, trừ khi đã đặt spend limit.

### Google Vision (đọc chữ trong ảnh, 1000 lượt/tháng miễn phí, sau đó $1.5/1000 lượt)
- Xem chi tiết theo tính năng: `SELECT day, feature, calls FROM api_usage_daily WHERE provider='google_vision' ORDER BY day DESC`.
- Copilot chỉ được đọc chữ khi một đoạn chat được mở. Nếu lượt dùng tăng, kiểm tra có chỗ nào gọi đọc chữ hàng loạt hoặc lặp lại cho cùng một ảnh không (nên cache kết quả theo URL ảnh).

### OpenAI (không có gói free, chỉ đặt ngân sách mềm trong limits.json)
- Xem chi phí theo tính năng trong `api_usage_daily` (`provider='openai'`). Nếu tăng: kiểm tra model (mặc định `gpt-4o-mini`), độ dài prompt và tính năng nào bị gọi lặp.

### cron-job.org
- Job bị tắt, hoặc `lastStatus != 1`: báo người dùng. Job dọn ảnh và keep-alive rất quan trọng (xem `INFRASTRUCTURE_AND_SYSTEM_DOCS.md`).
- Gói free giới hạn 100 lần gọi API mỗi ngày, nên đừng gọi API của cron-job.org lặp liên tục.

## 4. Kết thúc

Tóm tắt: dịch vụ nào OK, dịch vụ nào cần xử lý (sắp theo mức nghiêm trọng), việc gì cần người dùng tự làm trên web và việc gì có thể sửa trong code. Nếu đề xuất sửa code, hỏi người dùng trước khi làm. Khi sửa code xong, làm đủ quy trình deploy trong `AGENTS.md`.
