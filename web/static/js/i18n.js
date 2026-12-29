/*
 * Translation of server messages (the API answers in Vietnamese) and access to the UI strings (i18n/*.json).
 * Language: device choice in localStorage cbm_ui.lang, else Home OS' language when embedded, else browser.
 */
(function () {
  // UI strings: i18n/<lang>.json, built into static/js/strings.js (loaded first) by scripts/i18n.mjs.
  var S = window.CBM_STRINGS;

  // Verification issues come from the server in English
  var VERIFY_VI = [
    [/^sha256 mismatch$/, 'Sai mã băm SHA-256 (gói hỏng)'], [/^signature mismatch$/, 'Sai chữ ký (gói bị sửa?)'],
    [/^container_spec missing$/, 'Thiếu container_spec (đẩy lại lên Cloud để bổ sung)'], [/^plaintext container_spec on cloud$/, 'Còn container_spec chưa mã hoá trên Cloud: nên xoá bản này và đổi mật khẩu, token trong đó'],
    [/^not encrypted on cloud$/, 'Chưa mã hoá trên Cloud: ai vào được Cloud đều đọc được dữ liệu và mật khẩu trong bản này'],
    [/^archive missing$/, 'Thiếu gói dữ liệu'], [/^manifest missing$/, 'Thiếu manifest'],
    [/^size differs from SSD \((.+)\)$/, 'Dung lượng khác bản trên SSD ($1)'], [/^cannot list (.+)$/, 'Không đọc được $1'],
    [/^encrypted, no password set$/, 'Gói đã mã hoá nhưng chưa đặt mật khẩu'], [/^decrypt failed \(wrong password\?\)$/, 'Giải mã thất bại (sai mật khẩu?)'], [/^decrypt failed \(damaged or modified\)$/, 'Giải mã thất bại (gói bị hỏng hoặc bị sửa)'],
    [/^zstd not installed$/, 'Chưa cài zstd'], [/^zstd stream error$/, 'Lỗi giải nén zstd'],
    [/^missing in archive: (.+)$/, 'Thiếu trong gói: $1'], [/^archive unreadable: (.+)$/, 'Không đọc được gói: $1'],
    [/^unsigned \(older version\)$/, 'Chưa ký (bản cũ)'], [/^test read OK$/, 'Đọc thử OK']
  ];

  // Server messages are Vietnamese; translate the common ones for English UI.
  // ---- access guard: locked / blocked IPs ----
  Object.assign(S.vi, {
    err_too_many_attempts: 'Sai quá nhiều lần — địa chỉ IP này bị khoá 5 phút.',
    err_ip_blocked: 'Đây là trang web nội bộ. Bạn không có quyền truy cập trang web này. Vì lý do bảo mật, vui lòng liên hệ quản trị viên.',
    blockedPageTitle: 'Không có quyền truy cập',
    blockedPageBody: 'Đây là trang web nội bộ. Bạn không có quyền truy cập trang web này. Vì lý do bảo mật, vui lòng liên hệ quản trị viên.',
    blockedPageContact: 'Địa chỉ IP của bạn đã bị chặn do đăng nhập sai nhiều lần. Chỉ quản trị viên mới mở khoá được.',
    err_bad_ip: 'Địa chỉ IP không hợp lệ',
    hk_security: 'Bảo mật', sec_ip_blocked: 'Đã chặn IP lạ', sec_ip_locked: 'Tạm khoá IP 5 phút', sec_ip_unblocked: 'Đã mở khoá IP',
    why_login: 'sai mật khẩu', why_totp: 'sai mã xác thực', why_password: 'sai mật khẩu xác nhận', why_homeos: 'vé Home OS không hợp lệ', why_trusted: 'đánh dấu tin cậy',
    blockedTitle: 'IP bị chặn', blockedForever: 'Chặn hẳn', lockedUntil: 'Khoá tới', unblock: 'Mở khoá', trust: 'Tin cậy', thisIp: 'IP của bạn',
    unblockConfirm: 'Mở khoá IP này? Nó được thử đăng nhập lại.',
    trustConfirm: 'Mở khoá và tin cậy IP này (người quen)? Sau này IP này chỉ bị khoá tạm 5 phút khi nhập sai, không bị chặn hẳn.',
    ipUnblocked: 'Đã mở khoá IP', none: 'Không có',
    blockedFoot: 'Sai 3 lần: khoá IP 5 phút. Sai tiếp 3 lần trong 24 giờ: chặn hẳn IP lạ. IP đã từng đăng nhập thành công (hoặc được tin cậy) chỉ bị khoá tạm, không bao giờ bị chặn hẳn.'
  });
  Object.assign(S.en, {
    err_too_many_attempts: 'Too many failed attempts — this IP is locked for 5 minutes.',
    err_ip_blocked: 'This is an internal website. You do not have permission to access it. For security reasons, please contact the administrator.',
    blockedPageTitle: 'Access denied',
    blockedPageBody: 'This is an internal website. You do not have permission to access it. For security reasons, please contact the administrator.',
    blockedPageContact: 'Your IP address was blocked after repeated failed sign-ins. Only the administrator can unblock it.',
    err_bad_ip: 'Invalid IP address',
    hk_security: 'Security', sec_ip_blocked: 'Unknown IP blocked', sec_ip_locked: 'IP locked for 5 minutes', sec_ip_unblocked: 'IP unblocked',
    why_login: 'wrong password', why_totp: 'wrong verification code', why_password: 'wrong confirmation password', why_homeos: 'invalid Home OS ticket', why_trusted: 'marked as trusted',
    blockedTitle: 'Blocked IPs', blockedForever: 'Blocked', lockedUntil: 'Locked until', unblock: 'Unblock', trust: 'Trust', thisIp: 'Your IP',
    unblockConfirm: 'Unblock this IP? It may try to sign in again.',
    trustConfirm: 'Unblock and trust this IP (someone you know)? From now on it is only locked for 5 minutes after wrong attempts, never blocked.',
    ipUnblocked: 'IP unblocked', none: 'None',
    blockedFoot: '3 wrong attempts: the IP is locked for 5 minutes. 3 more within 24 hours: an unknown IP is blocked. An IP that has signed in before (or is trusted) is only ever locked for a while, never blocked.'
  });

  var RULES = [
    [/^đã dừng, chưa thay đổi dữ liệu nào: bản sao lưu này không chứa (.+) \(file bị bỏ qua.*$/i, 'Stopped, nothing was changed: this snapshot does not contain $1 (left out by file name when it was made). Confirm to restore the rest and keep the current file.'],
    [/^cảnh báo: không có trong bản sao lưu, giữ nguyên trên máy:\s*(.+)$/i, 'Warning: not in the snapshot, left as it is: $1'],
    [/^cảnh báo: container khởi động lại liên tục ngay sau khi khôi phục,.+$/i, 'Warning: the container keeps restarting since the restore, maybe the data does not fit the app version. Check its log, and restore another snapshot if needed.'],
    [/^cảnh báo: container dừng ngay sau khi khởi động \(mã thoát (\d+)\),.+$/i, 'Warning: the container stopped right after its start (exit code $1), maybe the data does not fit the app version. Check its log, and restore another snapshot if needed.'],
    [/^cảnh báo: container vẫn chưa chạy vài giây sau khi khởi động \(trạng thái (.*)\)\..+$/i, 'Warning: the container is still not running a few seconds after its start (state: $1). Check the container.'],
    [/^đang theo dõi container khởi động\.\.\.$/i, 'Watching the container start…'], [/^kiểm tra container còn chạy sau vài giây$/i, 'Checking that it still runs after a few seconds'],
    [/^không gồm thư mục được gắn \(mount\) riêng hoặc của app khác:\s*(.+)$/i, 'Not included, mounted separately or by another app: $1'],
    [/^giữ nguyên thư mục được gắn \(mount\) riêng hoặc của app khác:\s*(.+)$/i, 'Left as they are, mounted separately or by another app: $1'],
    [/^đã tải và kiểm tra (\d+) bản, giữ nguyên (\d+) bản đã có trên ssd$/i, 'Downloaded and checked: $1, already on the SSD: $2'],
    [/^không đọc được: (.+)$/i, 'Could not be read: $1'], [/^không nhận (\d+) bản: (.+)$/i, 'Refused $1: $2'],
    [/^không đọc được cloud: (.+)$/i, 'Could not read the Cloud: $1'], [/^không tìm thấy dữ liệu trên cloud$/i, 'Nothing found on the Cloud'],
    [/^không thể tải từ cloud: tên phiên bản không đúng dạng ngày giờ \(.+\)$/i, 'Not downloaded from the Cloud: the version name is not a date and time (YYYYMMDD_HHMMSS)'],
    [/^không thể tải từ cloud: (.+)$/i, 'Could not download from the Cloud: $1'], [/^đọc danh sách trên cloud$/i, 'Reading the Cloud listing'],
    [/^đang tải từ cloud\s*\((\d+\/\d+)\):\s*(.+)$/i, 'Pulling from Cloud ($1): $2'],
    [/^cảnh báo: chưa xoá hết dữ liệu cũ, hãy xoá tay:\s*(.+)$/i, 'Warning: old data was not fully deleted, delete it by hand: $1'],
    [/^cần khởi động lại vì dùng chung dữ liệu vừa khôi phục:\s*(.+)$/i, 'Restart these, they share the restored data: $1'],
    [/^chưa xoá được container cũ (.+), hãy xoá tay\.$/i, 'The old container $1 was not removed, delete it by hand.'],
    [/^đã tạo lại mạng còn thiếu với cấu hình mặc định \(.+\):\s*(.+)$/i, 'Missing networks were made anew with default settings (no custom subnet or fixed IP): $1'],
    [/^dữ liệu đã khôi phục xong nhưng chưa tạo được container:\s*(.+)$/i, 'The data was restored, but the container could not be created: $1'],
    [/^không tạo lại được container, đã giữ container cũ:\s*(.+)$/i, 'Could not recreate the container, the old one was kept: $1'],
    [/^không đẩy bản chưa hoàn tất: (.+?)\.?$/i, 'Unfinished versions not uploaded: $1'],
    [/^không đẩy bản có tên không đúng dạng ngày giờ \(.+?\): (.+?)\.?$/i, 'Not uploaded, the version name is not a date and time (YYYYMMDD_HHMMSS): $1'],
    [/^không có bản sao lưu nào đẩy được lên cloud\.?$/i, 'No backup could be uploaded to the Cloud'],
    [/^chưa đồng bộ$/i, 'Never synced'], [/^chưa có$/i, 'None'],
    [/sao lưu tự động theo lịch( trình)?\s*\(auto cron\)/i, 'Scheduled backup (cron)'],
    [/^sao lưu thủ công \(nhóm mục đã chọn\)$/i, 'Manual backup (selected apps)'],
    [/sao lưu tất cả ứng dụng\s*\(backup all\)/i, 'Back up all apps'],
    [/^sao lưu thủ công\s*\((.+)\)$/i, 'Manual backup ($1)'], [/^sao lưu tự động\s*\((.+)\)$/i, 'Scheduled backup ($1)'],
    [/^trạng thái khởi tạo hệ thống$/i, 'Initial state'],
    [/^đã tắt trong danh sách sao lưu tự động.*$/i, 'Excluded from automatic backups'],
    [/^đã hoàn tất phiên sao lưu!?$/i, 'Backup session completed'], [/^đã hủy tiến trình!?$/i, 'Task cancelled'],
    [/^người dùng đã dừng tác vụ$/i, 'Stopped by user'], [/^đã hủy sao lưu$/i, 'Backup cancelled'], [/^đã hủy khôi phục$/i, 'Restore cancelled'],
    [/^khôi phục hoàn tất!?$/i, 'Restore completed'], [/^lỗi khôi phục$/i, 'Restore failed'], [/^cần xác nhận khôi phục$/i, 'Confirmation needed'],
    [/^đẩy lên cloud hoàn tất!?$/i, 'Cloud push completed'], [/^tải từ cloud hoàn tất!?$/i, 'Cloud pull completed'],
    [/^lỗi đồng bộ cloud$/i, 'Cloud sync failed'], [/^lỗi tải từ cloud$/i, 'Cloud pull failed'],
    [/^đang cập nhật danh mục cloud\.\.\.$/i, 'Updating Cloud catalog…'], [/^lưu trạng thái đồng bộ\.\.\.$/i, 'Saving sync state…'],
    [/^đang cập nhật danh mục\.\.\.$/i, 'Updating catalog…'], [/^quét các gói vừa tải về\.\.\.$/i, 'Scanning downloaded archives…'],
    [/^kiểm tra dung lượng & đóng gói\.\.\.$/i, 'Checking size & archiving…'], [/^đo kích thước appdata & kiểm tra giới hạn ssd$/i, 'Measuring AppData & SSD guard'],
    [/^trích xuất cấu hình container_spec\.json$/i, 'Exporting container_spec.json'], [/^đang đóng gói các thư mục appdata$/i, 'Archiving AppData folders'],
    [/^mã hóa (chuẩn )?aes-256-(cbc|gcm)$/i, 'Encrypting (AES-256)'], [/^áp dụng chính sách retention trên ssd & cloud$/i, 'Applying retention on SSD & Cloud'],
    [/^xác thực mã băm sha-256$/i, 'Verifying SHA-256'], [/^giải mã aes-256-(cbc|gcm)$/i, 'Decrypting (AES-256)'],
    [/^tạm dừng container và khôi phục appdata$/i, 'Stopping container & restoring AppData'],
    [/^đang chuẩn bị\.\.\.$/i, 'Preparing…'], [/^chuẩn bị đẩy dữ liệu\.\.\.$/i, 'Preparing upload…'], [/^đang kết nối\.\.\.$/i, 'Connecting…'],
    [/^hệ thống đang chạy một tiến trình khác!?$/i, 'Another task is already running'], [/^hệ thống đang bận!?$/i, 'Another task is already running'],
    [/^khởi tạo sao lưu\s*\((.+)\)\.\.\.$/i, 'Starting backup ($1)…'], [/^đang kiểm tra dung lượng\s+(.+)\.\.\.$/i, 'Checking size of $1…'],
    [/^đang sao lưu\s*\((\d+\/\d+)\):\s*(.+)$/i, 'Backing up ($1): $2'], [/^đang sao lưu\s+(.+)\.\.\.$/i, 'Backing up $1…'],
    [/^đang nén dữ liệu\s+(.+)\.\.\.$/i, 'Compressing $1…'], [/^đang mã hóa\s+(.+)\.\.\.$/i, 'Encrypting $1…'],
    [/^đang tải\s+(.+)\s+lên cloud\.\.\.$/i, 'Uploading $1 to Cloud…'], [/^đồng bộ gói\s+(.+)\s+lên cloud$/i, 'Uploading $1 archive to Cloud'],
    [/^đang dọn bản cũ\s*\((.+)\)\.\.\.$/i, 'Pruning old versions ($1)…'], [/^hoàn tất sao lưu\s+(.+)!$/i, 'Backup completed: $1'],
    [/^phiên bản\s+(.+)\s+\((.+)\)$/i, 'Version $1 ($2)'], [/^hoàn tất\s+(\d+\/\d+)\s+ứng dụng$/i, 'Completed $1 apps'],
    [/^đã lưu\s+(\d+\/\d+)\s+app\.\s*bỏ qua:\s*(.+)$/i, 'Saved $1 apps. Skipped: $2'], [/^đã bỏ qua\s+(.+)$/i, 'Skipped $1'],
    [/^phình quá mức cho phép\s*\(nặng hơn\s*(.+)\s*gb\s*\/\s*giới hạn\s*(.+)\s*gb\)$/i, 'Over the size limit (more than $1 GB / limit $2 GB)'],
    [/^ổ ssd chỉ còn trống\s*(.+)\s*gb\s*\(dưới mức bảo vệ tối thiểu\s*(.+)\s*gb\)$/i, 'Only $1 GB free on SSD (below the $2 GB guard)'],
    [/^dữ liệu quá lớn so với dung lượng ssd còn trống\s*\(giữ tối thiểu\s*(.+)\s*gb\)$/i, 'Data too large for the free SSD space (keep $1 GB)'],
    [/^phát sinh file vượt ngưỡng\s*(.+)\s*gb khi đang nén.*$/i, 'Exceeded $1 GB while compressing (aborted & cleaned)'],
    [/^ổ ssd chạm ngưỡng đầy dưới\s*(.+)\s*gb khi đang nén.*$/i, 'SSD dropped below $1 GB free while compressing (aborted)'],
    [/^lỗi thực thi:\s*(.+)$/i, 'Error: $1'], [/^đang đẩy lên cloud\s*\((.+)\)\.\.\.$/i, 'Pushing to Cloud ($1)…'],
    [/^đồng bộ tới\s+(.+)$/i, 'Syncing to $1'], [/^đã đồng bộ\s*\[(.+)\]\s*lên\s+(.+?)( thành công!?)?$/i, 'Synced [$1] to $2'],
    [/^đang tải từ cloud\s*\((.+)\)\.\.\.$/i, 'Pulling from Cloud ($1)…'], [/^kéo dữ liệu từ\s+(.+)$/i, 'Fetching from $1'],
    [/^đã tải\s*\[(.+)\]\s*về ssd thành công$/i, 'Pulled [$1] to the SSD'], [/^đang tải\s*\[(.+)\]\s*từ cloud\.\.\.$/i, 'Downloading [$1] from Cloud…'],
    [/^tải phiên bản\s+(.+)\s+về ssd$/i, 'Downloading version $1'], [/^kiểm tra toàn vẹn\s*\[(.+)\]\.\.\.$/i, 'Verifying [$1]…'],
    [/^đang giải mã\s*\[(.+)\]\.\.\.$/i, 'Decrypting [$1]…'], [/^đang bung dữ liệu\s*\[(.+)\]\.\.\.$/i, 'Restoring [$1]…'],
    [/^đã phục hồi\s*\[(.+)\]\s*từ\s+(.+)\s*\(bản\s+(.+)\)\s*thành công!?$/i, 'Restored [$1] from $2 ($3)'],
    [/^đã tái tạo & phục hồi\s*\[(.+)\]\s*từ\s+(.+)\s*\(bản\s+(.+)\)\s*thành công!?$/i, 'Recreated & restored [$1] from $2 ($3)'],
    [/^sai tên đăng nhập hoặc mật khẩu$/i, 'Wrong username or password'], [/^thử sai quá nhiều lần.*$/i, 'Too many attempts. Wait 5 minutes.'],
    [/^mật khẩu hiện tại không đúng$/i, 'Current password is wrong'],
    [/^chữ ký gói sao lưu không hợp lệ.*$/i, 'Snapshot signature is invalid — it may have been modified. Restore refused.'],
    [/^bản sao lưu này chưa có chữ ký xác thực.*$/i, 'This snapshot is not signed (older version). Confirm to restore it.'],
    [/^đường dẫn khôi phục không được phép:\s*(.+?) — chỉ ghi được vào RESTORE_ROOTS \((.+?)\).*$/i, 'Restore path not allowed: $1 — a restore may only write to RESTORE_ROOTS ($2); add that folder to RESTORE_ROOTS and mount it into the Backup Manager container if it really belongs to this app'],
    [/^đường dẫn khôi phục không được phép:\s*(.+)$/i, 'Restore path not allowed: $1'],
    [/^khóa khôi phục không hợp lệ(.*)$/i, 'Invalid recovery key$1'], [/^cụm mật khẩu bảo vệ khoá.*$/i, 'The passphrase needs at least 8 characters'],
    [/^lỗi toàn vẹn dữ liệu.*$/i, 'Integrity error: SHA-256 mismatch'], [/^giải mã thất bại: gói sao lưu bị hỏng.*$/i, 'Decryption failed: the snapshot is damaged or was modified'], [/^giải mã thất bại.*$/i, 'Decryption failed: wrong password'],
    [/^tất cả ứng dụng$/i, 'All apps'],
    [/^kiểm tra bản sao lưu$/i, 'Backup verification'], [/^đang kiểm tra bản sao lưu\.\.\.$/i, 'Verifying backups…'],
    [/^kiểm tra\s*\((\d+\/\d+)\):\s*(.+)$/i, 'Verifying ($1): $2'], [/^kiểm tra cloud:?\s*(.*)$/i, 'Checking Cloud $1'],
    [/^kiểm tra hoàn tất$/i, 'Verification finished'], [/^kiểm tra: có lỗi$/i, 'Verification: problems found'],
    [/^đã hủy kiểm tra$/i, 'Verification cancelled'], [/^lỗi kiểm tra$/i, 'Verification failed'],
    [/^(\d+) kiểm tra, (\d+) lỗi$/i, '$1 checks, $2 problems'], [/^(\d+) kiểm tra, (\d+) lỗi, (\d+) bản chưa mã hoá trên cloud$/i, '$1 checks, $2 problems, $3 not encrypted on the Cloud'], [/^chưa có bản sao lưu nào$/i, 'No snapshots yet'],
    [/^đẩy lên cloud \(tất cả\)$/i, 'Cloud push (all)'], [/^đẩy lên cloud \((.+)\)$/i, 'Cloud push ($1)'],
    [/^tải từ cloud \(tất cả\)$/i, 'Cloud pull (all)'], [/^tải từ cloud \((.+)\)$/i, 'Cloud pull ($1)'],
    [/^(pre_cmd|post_cmd) lỗi \(exit (\d+)\):?\s*(.*)$/i, '$1 failed (exit $2): $3'],
    [/^đang chạy lệnh trước sao lưu \((.+)\)\.\.\.$/i, 'Running pre-backup command ($1)…'], [/^đang chạy lệnh sau sao lưu \((.+)\)\.\.\.$/i, 'Running post-backup command ($1)…'],
    [/^đang tạm dừng (.+)\.\.\.$/i, 'Pausing $1…'], [/^dừng container để dữ liệu nhất quán$/i, 'Stopping the container for consistent data']
  ];

  function pick() {
    var u = {}; try { u = JSON.parse(localStorage.getItem('cbm_ui') || '{}') || {}; } catch (e) {}
    var l = u.lang || (window.CBM_EMBED && window.CBM_EMBED.lang) || (navigator.language || 'vi');
    return String(l).toLowerCase().indexOf('vi') === 0 ? 'vi' : 'en';
  }
  window.CBM_I18N = {
    strings: S,
    lang: pick,
    t: function (lang, key) { return (S[lang] && S[lang][key]) || S.en[key] || key; },
    server: function (lang, txt) {
      if (!txt || typeof txt !== 'string' || lang === 'vi') return txt || '';
      var s = txt.trim();
      var parts = s.split(/\.? (?=Không gồm thư mục |Giữ nguyên thư mục |Không đọc được: |Không nhận \d+ bản: |Không đẩy bản |Cảnh báo: |Cần khởi động lại vì |Đã tạo lại mạng còn thiếu |Chưa xoá được container cũ )/); // result + notes
      if (parts.length > 1) return parts.map(function (p) { return window.CBM_I18N.server(lang, p); }).join('. ').replace(/\.\. /g, '. ');
      for (var i = 0; i < RULES.length; i++) if (RULES[i][0].test(s)) return s.replace(RULES[i][0], RULES[i][1]);
      return s;
    },
    verifyIssue: function (lang, txt) {
      if (!txt || lang !== 'vi') return txt || '';
      for (var i = 0; i < VERIFY_VI.length; i++) if (VERIFY_VI[i][0].test(txt)) return txt.replace(VERIFY_VI[i][0], VERIFY_VI[i][1]);
      return txt;
    }
  };
})();
