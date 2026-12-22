const endpoint = '/v8/management/oauth/muse-video';
const form = document.querySelector('#session');
const password = document.querySelector('#password');
const checkButton = document.querySelector('#check');
const openButton = document.querySelector('#open');
const message = document.querySelector('#status');
const setup = document.querySelector('#setup');
const command = document.querySelector('#command');

const labels = {
  idle: 'Worker đang chạy. Bấm Mở đăng nhập Muse Web để thêm tài khoản.',
  ready: 'Phiên Muse đã được xác minh. Tài khoản sẵn sàng tạo video.',
  needs_login: 'Phiên Muse cần đăng nhập lại.',
  queued: 'Worker đang chuẩn bị cửa sổ đăng nhập.',
  opening: 'Đang mở cửa sổ Chromium trên máy chạy worker.',
  open: 'Đăng nhập Muse trong cửa sổ Chromium rồi đóng cửa sổ để kiểm tra phiên.',
  closed: 'Cửa sổ đã đóng. Đang chờ kiểm tra phiên.',
  verifying: 'Đang kiểm tra phiên Muse.',
  unavailable: 'Chưa kết nối được worker Muse.',
  unconfigured: 'Hãy khởi động worker Muse trước để mở đăng nhập.',
  worker_starting: 'Đang khởi động worker Muse Video. Lần đầu có thể mất vài phút.',
  worker_start_failed: 'Khởi động worker Muse Video thất bại. Kiểm tra Python và tệp muse-video/worker-start.log.',
  desktop_required: 'Máy chạy worker cần phiên desktop để mở cửa sổ đăng nhập mới.',
  proxy_failed: 'Kiểm tra proxy dành cho worker rồi thử lại.',
  session_unverified: 'Chưa xác minh được phiên Muse. Hãy kiểm tra lại.',
  failed: 'Không mở được cửa sổ đăng nhập Muse.',
};
const waitingStates = new Set(['worker_starting', 'queued', 'opening', 'open', 'closed', 'verifying']);
const actionableStates = new Set(['ready', 'idle', 'needs_login', 'failed', 'session_unverified']);
let timer = 0;
let operation = 0;

async function update(method) {
  clearTimeout(timer);
  const current = ++operation;
  const key = password.value.trim();
  openButton.disabled = true;
  checkButton.disabled = true;
  setup.hidden = true;
  if (method === 'POST') message.textContent = labels.queued;
  try {
    const response = await fetch(endpoint, {
      method,
      headers: { Authorization: 'Bearer ' + key },
      cache: 'no-store',
    });
    if (current !== operation) return;
    if (response.status === 401 || response.status === 403) {
      message.textContent = 'Kiểm tra lại khóa quản trị CLIProxyAPI.';
      return;
    }
    const result = await response.json();
    const { state, desktop_available: desktop, setup_config_path: configPath, can_start_worker: canStart } = result;
    message.textContent = canStart && (state === 'unconfigured' || state === 'unavailable')
      ? 'Bấm Mở đăng nhập Muse Web để tự khởi động worker.'
      : labels[state] || 'Chưa đọc được trạng thái Muse Video.';
    if (desktop === false && actionableStates.has(state)) {
      message.textContent += ' Mở đăng nhập mới cần phiên desktop trên máy chạy worker.';
    }
    openButton.disabled = !(canStart || actionableStates.has(state)) || desktop === false;
    if (!canStart && typeof configPath === 'string' && configPath) {
      command.textContent = "python3 plugins/muse-video/start.py '" + configPath.replaceAll("'", "'\\''") + "'";
      setup.hidden = false;
    }
    if (waitingStates.has(state)) timer = setTimeout(() => update('GET'), 1500);
  } catch {
    if (current === operation) message.textContent = 'Chưa kết nối được AI-Gateway. Hãy thử lại.';
  } finally {
    if (current === operation) checkButton.disabled = false;
  }
}

form.addEventListener('submit', (event) => {
  event.preventDefault();
  update('GET');
});
openButton.addEventListener('click', () => update('POST'));
password.addEventListener('input', () => {
  clearTimeout(timer);
  operation++;
  openButton.disabled = true;
  checkButton.disabled = false;
  setup.hidden = true;
  message.textContent = 'Kiểm tra phiên bằng khóa quản trị vừa nhập.';
});
