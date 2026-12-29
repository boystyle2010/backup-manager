# Giới hạn đã biết / Known limits

These were looked at and accepted on purpose. What the app does about each one is in the table; the reasons
are below, in Vietnamese, in the words of the maintainer.

| Limit | What the app does |
|---|---|
| Power loss in the middle of a swap | The snapshot is not touched: restore again. See the steps below |
| The restore ceiling is very high | The entry limit also applies while backing up, so a backup that was made can be restored |
| Other containers that share the restored data | Named in the result of the restore; not restarted |
| A deleted network comes back without its subnet and fixed IPs | Named in the result of the restore |
| A fixed MAC address may be lost on recent Docker versions | Kept only when Docker reports it (`Config.MacAddress`) |
| A container that starts and fails afterwards | Watched for 5 seconds. If it dies, keeps restarting or is still not running, the result warns; container and data are not rolled back. Later failures and a red healthcheck are not detected |
| A disk mounted below `/DATA` while Backup Manager runs without `rslave` | Not seen: a restore moves its mount point into `.cbm-old-*` and the app finds an empty folder. Use `propagation: rslave` (README), or restart Backup Manager after mounting |
| Power loss while restoring an app with a mount inside its data | Entries are swapped one by one there, so old and restored data can be mixed. Restore the same snapshot again |
| A container without the app's compose project that writes into the app's folder | Nobody else backs that folder up, so it is packed and restored with the app |
| Damaged archives | Retention counts them, and a pull keeps a local archive of the same size as on the Cloud. Both only read the manifest; the scheduled verification reads the archive |
| A version folder without a manifest | Taken for a cut-off backup: retention deletes it once it is older than every version it keeps |
| A version whose name is not a date and time (`YYYYMMDD_HHMMSS`) | Neither uploaded (the push names it) nor taken from the Cloud. If one is there from before, every pull ends with an error that names it until it is deleted there. Retention never deletes one; one that is on the SSD already can still be restored |

## After a power loss during a restore

Restore the same snapshot again. Data from before may still lie beside the original folder:

```bash
sudo find /DATA /var/lib/docker/volumes \( -name '.cbm-old-*' -o -name '.cbm-stage-*' \) -prune -print
```

`.cbm-old-*` is the old data, `.cbm-stage-*` is usually a half-finished copy. Delete them only when the app works
again and no restore is running.

## Lý do

> Mất điện đúng lúc đổi chỗ phải xử lý tay là giới hạn vật lý thật: không có giao dịch nguyên tử xuyên nhiều thư mục trên cùng filesystem, và hướng dẫn tìm .cbm-old với .cbm-stage kèm khôi phục lại lần nữa đã đủ cho ca này, vì gói backup không bị đụng tới. Trần restore rất cao cũng vậy, nó đã thành trần chống ca cực đoan thuần túy từ khi trần entry áp cả lúc backup, hạ xuống sẽ đánh đổi với khả năng restore bản cũ lớn, không đáng. Container dùng chung dữ liệu cần khởi động lại đã được nêu tên trong kết quả khôi phục, đó là đúng mức: tự khởi động lại container khác thay người dùng là vượt quyền, vì container đó có thể đang phục vụ việc khác. Mạng bị xóa được tạo lại không có dải IP và IP cố định cũ là giới hạn thật trên máy mới, nhưng khôi phục dải IP cũ có rủi ro xung đột với mạng đang tồn tại trên máy đích, và IP cố định chỉ quan trọng với app nào hardcode địa chỉ của nhau; cảnh báo rõ trong kết quả khôi phục là đủ, nếu muốn làm thêm thì chỉ nên thử tạo lại đúng subnet khi subnet đó còn trống và báo rõ khi không làm được. MAC cố định không giữ được trên Docker mới là thay đổi phía Docker, app không kiểm soát được, ghi tài liệu là hết mức.
>
> Cái duy nhất mình thấy còn khoảng trống thật là container khởi động được rồi mới lỗi thì không tự quay lại. Start thành công chỉ nghĩa là tiến trình chính đã chạy, app có thể crash loop ngay sau đó vì dữ liệu khôi phục không hợp phiên bản, và lúc đó container cũ đã bị xóa. Nếu container có healthcheck, chờ healthy trong một khoảng giới hạn rồi mới xóa container cũ và dữ liệu cũ sẽ đóng được phần lớn ca này; container không có healthcheck thì chờ vài giây và kiểm tra còn đang chạy, không restart loop. Nhưng nó thêm thời gian chờ vào mọi lần restore và thêm một quyết định khó: healthcheck đỏ vì lý do không liên quan dữ liệu, như dịch vụ phụ chưa lên, thì quay lại dữ liệu cũ có khi tệ hơn. Nên nếu làm, mình đề xuất dạng tùy chọn tắt mặc định, hoặc chỉ cảnh báo trong kết quả khôi phục khi container chết trong ít giây đầu sau start, để người dùng tự quyết khôi phục lại hay giữ.

Với điểm cuối, bản 2.1.0 chọn cách thứ hai: chỉ cảnh báo.
