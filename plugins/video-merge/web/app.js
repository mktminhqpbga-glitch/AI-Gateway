const input = document.querySelector('#videos');
const list = document.querySelector('#clips');
const merge = document.querySelector('#merge');
const cancel = document.querySelector('#cancel');
const status = document.querySelector('#status');
const alert = document.querySelector('#error');
const result = document.querySelector('#result');
const preview = document.querySelector('#preview');
const download = document.querySelector('#download');

const maxClips = 12;
const maxBytes = 150 * 1024 * 1024;
let clips = [];
let worker;
let outputURL;

function showError(message = '') {
  alert.textContent = message;
  alert.hidden = !message;
}

function clearVideo() {
  if (outputURL) URL.revokeObjectURL(outputURL);
  outputURL = undefined;
  preview.removeAttribute('src');
  preview.load();
  download.removeAttribute('href');
  result.hidden = true;
}

function editClips(focusIndex) {
  clearVideo();
  showError();
  status.textContent = '';
  render();
  if (focusIndex !== undefined) {
    const target = list.children[Math.min(focusIndex, clips.length - 1)];
    (target?.querySelector('button:not(:disabled)') ?? input).focus();
  }
}

function clipButton(label, name, disabled, action) {
  const button = document.createElement('button');
  button.type = 'button';
  button.textContent = label;
  button.setAttribute('aria-label', name);
  button.disabled = Boolean(worker) || disabled;
  button.addEventListener('click', action);
  return button;
}

function move(index, offset) {
  const other = index + offset;
  [clips[index], clips[other]] = [clips[other], clips[index]];
  editClips(other);
}

function render() {
  input.disabled = Boolean(worker);
  merge.disabled = Boolean(worker) || clips.length < 2;
  cancel.hidden = !worker;
  list.replaceChildren(...clips.map((file, index) => {
    const item = document.createElement('li');
    const row = document.createElement('div');
    row.className = 'clip';
    const name = document.createElement('span');
    name.className = 'name';
    name.textContent = file.name;
    const buttons = document.createElement('div');
    buttons.className = 'buttons';
    buttons.append(
      clipButton('↑', `Đưa clip ${index + 1} lên`, index === 0, () => move(index, -1)),
      clipButton('↓', `Đưa clip ${index + 1} xuống`, index === clips.length - 1, () => move(index, 1)),
      clipButton('Bỏ', `Bỏ clip ${index + 1}`, false, () => {
        clips.splice(index, 1);
        editClips(index);
      }),
    );
    row.append(name, buttons);
    item.append(row);
    return item;
  }));
}

input.addEventListener('change', () => {
  const added = Array.from(input.files ?? []);
  input.value = '';
  if (added.length === 0) return;
  const next = [...clips, ...added];
  if (next.length > maxClips || next.reduce((sum, file) => sum + file.size, 0) > maxBytes) {
    showError('Mỗi lần ghép hỗ trợ tối đa 12 clip và tổng tệp 150 MiB.');
    return;
  }
  clips = next;
  editClips();
});

function stop() {
  worker?.terminate();
  worker = undefined;
  render();
}

merge.addEventListener('click', () => {
  clearVideo();
  showError();
  status.textContent = 'Đang tải bộ xử lý video…';
  try {
    const job = new Worker(new URL('./merge-worker.js', import.meta.url), { type: 'module' });
    worker = job;
    render();
    cancel.focus();
    job.addEventListener('message', ({ data }) => {
      if (job !== worker) return;
      if (data.stage === 'read') {
        status.textContent = `Đang đọc clip ${data.index}/${clips.length}…`;
      } else if (data.stage === 'encode') {
        status.textContent = `Đang xử lý clip ${data.index}/${clips.length}…`;
      } else if (data.stage === 'join') {
        status.textContent = 'Đang ghép và đóng gói MP4…';
      } else if (data.stage === 'complete') {
        outputURL = URL.createObjectURL(new Blob([data.bytes], { type: 'video/mp4' }));
        preview.src = outputURL;
        download.href = outputURL;
        result.hidden = false;
        status.textContent = 'Đã ghép video.';
        stop();
        download.focus();
      } else if (data.stage === 'failed') {
        stop();
        status.textContent = '';
        showError(data.message);
        merge.focus();
      }
    });
    job.addEventListener('error', () => {
      if (job !== worker) return;
      stop();
      status.textContent = '';
      showError('Không tải được bộ xử lý video. Hãy tải lại trang rồi thử lại.');
      merge.focus();
    });
    job.postMessage(clips);
  } catch {
    stop();
    status.textContent = '';
    showError('Trình duyệt không khởi động được bộ xử lý video.');
  }
});

cancel.addEventListener('click', () => {
  stop();
  status.textContent = 'Đã hủy ghép.';
  merge.focus();
});

window.addEventListener('pagehide', ({ persisted }) => {
  if (!persisted) {
    worker?.terminate();
    if (outputURL) URL.revokeObjectURL(outputURL);
  }
});
