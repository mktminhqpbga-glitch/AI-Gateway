const endpoint = '/v8/management/server/official-update';
const form = document.querySelector('#update');
const password = document.querySelector('#password');
const check = document.querySelector('#check');
const install = document.querySelector('#install');
const currentVersion = document.querySelector('#current');
const latestVersion = document.querySelector('#latest');
const message = document.querySelector('#status');

const failures = {
  install_failed: 'Tải hoặc xác minh bản phát hành thất bại.',
  preflight_failed: 'Bản mới chưa qua kiểm tra khởi động.',
  config_changed: 'Cấu hình cổng nội bộ đã thay đổi. Hãy kiểm tra trước khi cập nhật.',
  core_busy: 'Đang có yêu cầu hoặc tác vụ chạy. Hãy kiểm tra lại sau khi chúng hoàn tất.',
  rollback_unavailable: 'Thiếu tệp thực thi của phiên bản đang chạy để quay lại.',
  rolled_back: 'Bản mới khởi động thất bại. AI-Gateway đã khôi phục phiên bản trước.',
  rollback_failed: 'Cả hai lần khởi động đều thất bại. Hãy xem log của CLIProxyAPI.',
};
const busy = new Set(['staging', 'restarting']);
let selection = '';
let timer = 0;
let operation = 0;
let attempts = 0;
let target = '';

function newer(latest, current) {
  const a = latest.slice(1).split('.').map(Number);
  const b = current.slice(1).split('.').map(Number);
  for (let i = 0; i < 3; i++) if (a[i] !== b[i]) return a[i] > b[i];
  return false;
}

async function update(action) {
  clearTimeout(timer);
  timer = 0;
  if (action !== 'poll') attempts = 0;
  const run = ++operation;
  const key = password.value.trim();
  check.disabled = true;
  install.disabled = true;
  try {
    const headers = { Authorization: 'Bearer ' + key };
    const options = { headers, cache: 'no-store' };
    if (action === 'install') {
      target = selection;
      options.method = 'POST';
      headers['Content-Type'] = 'application/json';
      options.body = JSON.stringify({ tag: target });
      message.textContent = 'Đang gửi yêu cầu cập nhật…';
    }
    const url = action === 'check' ? endpoint + '?refresh=1' : endpoint;
    const response = await fetch(url, options);
    if (run !== operation) return;
    if (action === 'poll' && (response.status === 502 || response.status === 503) && attempts++ < 150) {
      message.textContent = 'CLIProxyAPI đang khởi động lại…';
      timer = setTimeout(() => update('poll'), 1600);
      return;
    }
    const info = await response.json();
    if (!response.ok) {
      message.textContent = info.error || 'Chưa kiểm tra được bản phát hành.';
      return;
    }

    currentVersion.value = info.current || 'Chưa rõ';
    latestVersion.value = info.latest || 'Chưa rõ';
    selection = info.latest || '';
    if (busy.has(info.state)) {
      message.textContent = info.state === 'staging'
        ? 'Đang tải và kiểm tra bản mới…' : 'CLIProxyAPI đang khởi động lại…';
      timer = setTimeout(() => update('poll'), 1600);
      return;
    }
    install.disabled = !newer(selection, info.current || '');
    if (info.state === 'failed' && action !== 'check') {
      message.textContent = failures[info.reason] || 'Cập nhật thất bại. Hãy kiểm tra lại.';
    } else if (target && target === info.current) {
      message.textContent = 'Đã cập nhật thành công.';
    } else if (!install.disabled) {
      message.textContent = 'Đã có bản phát hành mới.';
    } else {
      message.textContent = 'Bạn đang dùng phiên bản mới nhất.';
    }
  } catch {
    if (run === operation) message.textContent = 'Chưa kết nối được AI-Gateway. Hãy thử lại.';
  } finally {
    if (run === operation && !timer) check.disabled = false;
  }
}

form.addEventListener('submit', (event) => {
  event.preventDefault();
  target = '';
  update('check');
});
install.addEventListener('click', () => update('install'));
password.addEventListener('input', () => {
  clearTimeout(timer);
  timer = 0;
  operation++;
  target = '';
  selection = '';
  currentVersion.value = latestVersion.value = 'Chưa kiểm tra';
  check.disabled = false;
  install.disabled = true;
  message.textContent = 'Bấm Kiểm tra cập nhật để xác minh khóa quản trị.';
});
