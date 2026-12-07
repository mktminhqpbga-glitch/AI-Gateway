// Toonflow 2.0 — import this file as a custom media provider.
type Kind = 'image' | 'video' | 'voice';

type Reference =
  | { type: 'binary'; data: Uint8Array; mimeType: string }
  | { type: 'base64'; data: string; mimeType: string }
  | { type: 'url'; url: string };

type Request = {
  model: string;
  prompt: string;
  images?: Reference[];
  mask?: Reference;
  n?: number;
  ratio?: string;
  size?: string;
  quality?: string;
  outputFormat?: string;
  duration?: number;
  resolution?: string;
  firstFrame?: Reference;
  lastFrame?: Reference;
  videos?: Reference[];
  audios?: Reference[];
  generateAudio?: boolean;
  watermark?: boolean;
  other?: Record<string, unknown>;
};

type AudioRequest = {
  model: string;
  text?: string;
  prompt?: string;
  voice?: string;
  format?: string;
  speed?: number;
  volume?: number;
  pitch?: number;
  emotion?: string;
  language?: string;
  sampleRate?: number;
  bitrateKbps?: number;
  images?: Reference[];
  audios?: Reference[];
};

type Ticket = { gateway: string; jobId: string; kind: Kind };
type Context = {
  config: Record<string, unknown>;
  signal?: AbortSignal;
  tool: { fetch: typeof fetch };
  saveTaskData?: (ticket: Ticket) => Promise<void>;
};

type Model = {
  id: string;
  type: Kind;
  provider?: string;
  default?: boolean;
  tenant_generation_available?: boolean;
  reference_upload_available?: boolean;
};

function isVertexVideo(model: Model) {
  return model.type === 'video' && (model.provider === 'vertex' || model.provider === 'google');
}

type Job = {
  status: string;
  archive_expired?: boolean;
  output?: { media_id?: string; data?: { media_id?: string }[] };
};

const imageTypes = ['image/png', 'image/jpeg', 'image/webp'];
const mediaExtensions: Record<string, string> = {
  'image/png': 'png',
  'image/jpeg': 'jpg',
  'image/webp': 'webp',
  'video/mp4': 'mp4',
  'audio/mpeg': 'mp3',
  'audio/mp3': 'mp3',
  'audio/wav': 'wav',
  'audio/x-wav': 'wav',
  'audio/flac': 'flac',
  'audio/ogg': 'opus',
  'audio/opus': 'opus',
};
const mediaIdPattern = /^[a-f0-9]{32}$/;
const maxReferenceBytes = 20_000_000;
const maxDownloadBytes = 100_000_000;
const activeJobStates = new Set(['queued', 'dispatching', 'running', 'resuming']);

function setting(config: Context['config'], name: string) {
  const value = config[name];
  return typeof value === 'string' ? value.trim() : '';
}

function gatewayUrl(config: Context['config']) {
  let url: URL;
  try {
    url = new URL(setting(config, 'gatewayUrl'));
  } catch {
    throw new Error('Nhập địa chỉ AI-Gateway hợp lệ trong cấu hình nhà cung cấp.');
  }
  if (
    !['http:', 'https:'].includes(url.protocol) ||
    url.username ||
    url.password ||
    url.search ||
    url.hash
  ) {
    throw new Error(
      'Địa chỉ AI-Gateway phải dùng HTTP(S) và không chứa thông tin đăng nhập, query hoặc fragment.'
    );
  }
  url.pathname = url.pathname.replace(/\/+$/, '').replace(/\/v1(?:\/tenant)?$/, '') + '/v1/tenant';
  return url.href;
}

class GatewayError extends Error {
  constructor(readonly status: number) {
    const hint = (
      {
        401: 'Kiểm tra khóa khách hàng agw_ trong AI-Gateway.',
        403: 'Kiểm tra quyền của khóa đối với model.',
        404: 'Kiểm tra địa chỉ, model hoặc thời hạn lưu tác vụ.',
        409: 'Kiểm tra yêu cầu trùng hoặc trạng thái hiện tại trong Kho tác vụ.',
        429: 'Kiểm tra hạn mức hoặc tốc độ của khóa khách hàng.',
        501: 'Route media chưa có adapter được xác minh.',
      } as Record<number, string>
    )[status];
    super('AI-Gateway HTTP ' + status + '.' + (hint ? ' ' + hint : ''));
  }
}

function createClient(context: Context) {
  const gateway = gatewayUrl(context.config);
  const key = setting(context.config, 'apiKey');
  if (!/^agw_[A-Za-z0-9_-]+$/.test(key)) {
    throw new Error('Nhập khóa khách hàng agw_ từ mục Khách hàng & API của AI-Gateway.');
  }

  async function request(path: string, init: RequestInit = {}) {
    const timeout = AbortSignal.timeout(30_000);
    const response = await context.tool.fetch(gateway + path, {
      ...init,
      headers: { ...init.headers, Authorization: 'Bearer ' + key },
      signal: context.signal ? AbortSignal.any([context.signal, timeout]) : timeout,
      redirect: 'error',
    });
    if (!response.ok) {
      throw new GatewayError(response.status);
    }
    return response;
  }

  return { gateway, request };
}

type Client = ReturnType<typeof createClient>;

async function selectModel(
  client: Client,
  config: Context['config'],
  kind: Kind,
  requested: string
) {
  const response: { data: Model[] } = await (await client.request('/models')).json();
  if (!Array.isArray(response?.data))
    throw new Error('AI-Gateway trả về danh sách model không hợp lệ.');
  const veo = kind === 'video' && requested === 'video-veo';
  const models = response.data.filter(
    (model) =>
      model?.type === kind &&
      model.tenant_generation_available &&
      typeof model.id === 'string' &&
      (!veo || isVertexVideo(model))
  );
  const configured = setting(config, kind + 'Model');
  let id = requested && requested !== kind + '-default' ? requested : configured;
  if (veo) id = models.some((model) => model.id === configured) ? configured : '';
  const selected = id
    ? models.find((model) => model.id === id)
    : (models.find((model) => model.default) ?? (models.length === 1 ? models[0] : undefined));

  if (!selected) {
    if (veo) {
      throw new Error(
        'Cấp quyền model Veo cho khóa này và đặt làm mặc định hoặc nhập ID route Veo trong cấu hình Toonflow.'
      );
    }
    throw new Error(
      id
        ? 'Model ' + id + ' chưa được cấp quyền hoặc chưa bật tạo media cho khóa này.'
        : 'Chọn model ' +
            kind +
            ' trong cấu hình Toonflow hoặc đặt model mặc định cho khóa ở AI-Gateway.'
    );
  }
  return selected;
}

function referenceFile(input: Reference) {
  let mimeType: string;
  let bytes: Uint8Array<ArrayBuffer>;
  if (input.type === 'binary') {
    if (input.data.byteLength > maxReferenceBytes)
      throw new Error('Ảnh tham chiếu vượt quá 20 MB.');
    mimeType = input.mimeType;
    bytes = new Uint8Array(input.data);
  } else {
    const source = input.type === 'url' ? input.url : input.data;
    const dataUrl = /^data:([^;,]+);base64,/.exec(source);
    if (input.type === 'url' && !dataUrl) {
      throw new Error('Ảnh URL cần được tải vào dự án Toonflow trước khi dùng làm tham chiếu.');
    }
    mimeType = dataUrl?.[1] ?? (input.type === 'base64' ? input.mimeType : '');
    const encoded = dataUrl ? source.slice(dataUrl[0].length) : source;
    if (encoded.length > Math.ceil(maxReferenceBytes / 3) * 4) {
      throw new Error('Ảnh tham chiếu vượt quá 20 MB.');
    }
    try {
      bytes = Uint8Array.from(atob(encoded), (character) => character.charCodeAt(0));
    } catch {
      throw new Error('Dữ liệu ảnh tham chiếu không phải Base64 hợp lệ.');
    }
  }
  if (!imageTypes.includes(mimeType) || !bytes.byteLength) {
    throw new Error('AI-Gateway nhận ảnh tham chiếu PNG, JPEG hoặc WebP.');
  }
  return { mimeType, bytes };
}

function nonce() {
  return (
    Date.now().toString(36) +
    '-' +
    Math.random().toString(36).slice(2) +
    '-' +
    Math.random().toString(36).slice(2)
  );
}

async function uploadReferences(client: Client, model: Model, images: Reference[]) {
  if (!images.length) return [];
  if (!model.reference_upload_available) {
    throw new Error('Model đã chọn chưa hỗ trợ ảnh tham chiếu trên AI-Gateway.');
  }
  if (images.length > 7) throw new Error('Dùng tối đa 7 ảnh tham chiếu.');
  if (isVertexVideo(model) && images.length > 1) {
    throw new Error('Veo nhận tối đa một ảnh khung đầu PNG hoặc JPEG.');
  }
  const files = images.map(referenceFile);
  if (isVertexVideo(model) && files.some((file) => file.mimeType === 'image/webp')) {
    throw new Error('Veo nhận ảnh khung đầu định dạng PNG hoặc JPEG.');
  }
  if (files.reduce((total, file) => total + file.bytes.byteLength, 0) > maxReferenceBytes) {
    throw new Error('Tổng dung lượng ảnh tham chiếu vượt quá 20 MB.');
  }

  const ids: string[] = [];
  for (const file of files) {
    // Toonflow injects Blob in the provider VM. Build the single multipart field without FormData.
    const boundary = 'toonflow-' + nonce();
    const header =
      '--' +
      boundary +
      '\r\nContent-Disposition: form-data; name="file"; filename="reference.' +
      mediaExtensions[file.mimeType] +
      '"\r\nContent-Type: ' +
      file.mimeType +
      '\r\n\r\n';
    const body = new Blob([header, file.bytes, '\r\n--' + boundary + '--\r\n']);
    const result = await (
      await client.request('/media', {
        method: 'POST',
        headers: { 'Content-Type': 'multipart/form-data; boundary=' + boundary },
        body,
      })
    ).json();
    if (typeof result?.id !== 'string' || !mediaIdPattern.test(result.id)) {
      throw new Error('AI-Gateway không trả về mã ảnh tham chiếu hợp lệ.');
    }
    ids.push(result.id);
  }
  return ids;
}

function delay(milliseconds: number, signal?: AbortSignal) {
  signal?.throwIfAborted();
  return new Promise<void>((resolve, reject) => {
    const onAbort = () => {
      clearTimeout(timer);
      reject(signal?.reason);
    };
    const timer = setTimeout(() => {
      signal?.removeEventListener('abort', onAbort);
      resolve();
    }, milliseconds);
    signal?.addEventListener('abort', onAbort, { once: true });
  });
}

function taskFailed(message: string) {
  return Object.assign(new Error(message), { code: 'MEDIA_TASK_FAILED' });
}

async function download(client: Client, kind: Kind, id: string) {
  const response = await client.request('/media/' + id);
  const mimeType = response.headers.get('Content-Type')?.split(';')[0]?.trim().toLowerCase() ?? '';
  const supported =
    kind === 'video'
      ? mimeType === 'video/mp4'
      : kind === 'voice'
        ? Object.hasOwn(mediaExtensions, mimeType) && mimeType.startsWith('audio/')
        : imageTypes.includes(mimeType);
  if (!supported) {
    await response.body?.cancel();
    throw new Error('AI-Gateway trả về định dạng media khác với loại tác vụ.');
  }
  if (!response.body || Number(response.headers.get('Content-Length')) > maxDownloadBytes) {
    await response.body?.cancel();
    throw new Error('Kết quả media trống hoặc vượt quá 100 MB.');
  }

  const reader = response.body.getReader();
  const chunks: Uint8Array[] = [];
  let size = 0;
  try {
    while (true) {
      const { done, value } = await reader.read();
      if (done) break;
      size += value.byteLength;
      if (size > maxDownloadBytes) throw new Error('Kết quả media vượt quá 100 MB.');
      chunks.push(value);
    }
  } finally {
    await reader.cancel().catch(() => {});
  }
  if (!size) throw new Error('AI-Gateway trả về tệp media trống.');
  const data = new Uint8Array(size);
  let offset = 0;
  for (const chunk of chunks) {
    data.set(chunk, offset);
    offset += chunk.byteLength;
  }
  return {
    type: 'binary' as const,
    mediaType: kind === 'voice' ? 'audio' : kind,
    mimeType,
    data,
    name: id + '.' + mediaExtensions[mimeType],
  };
}

async function waitForJob(client: Client, ticket: Ticket, signal?: AbortSignal) {
  const deadline = Date.now() + 12 * 60_000;
  while (Date.now() < deadline) {
    signal?.throwIfAborted();
    const job: Job = await (await client.request('/jobs/' + ticket.jobId)).json();
    if (
      job?.archive_expired ||
      ['failed', 'cancelled', 'settled_no_result'].includes(job?.status)
    ) {
      throw taskFailed(
        'Tác vụ ' +
          ticket.jobId +
          ' không còn kết quả khả dụng. Kiểm tra Kho tác vụ của AI-Gateway.'
      );
    }
    if (job?.status === 'completed') {
      const ids =
        ticket.kind === 'video' || ticket.kind === 'voice'
          ? [job.output?.media_id]
          : Array.isArray(job.output?.data)
            ? job.output.data.map((item) => item?.media_id)
            : [];
      if (!ids.length || ids.some((id) => typeof id !== 'string' || !mediaIdPattern.test(id))) {
        throw new Error('Tác vụ đã hoàn tất nhưng AI-Gateway không trả về mã media hợp lệ.');
      }
      const results = [];
      for (const id of ids) results.push(await download(client, ticket.kind, id!));
      return results;
    }
    if (!activeJobStates.has(job?.status)) {
      throw new Error(
        'Chưa xác định được trạng thái tác vụ ' +
          ticket.jobId +
          '. Kiểm tra Kho tác vụ trước khi gửi lại.'
      );
    }
    await delay(2500, signal);
  }
  throw new Error(
    'Hết thời gian chờ tác vụ ' + ticket.jobId + '. Có thể khôi phục để kiểm tra lại.'
  );
}

async function generate(context: Context, kind: Kind, request: Request) {
  const prompt = request.prompt?.trim();
  if (!prompt) throw new Error('Nhập mô tả trước khi tạo ảnh hoặc video.');
  if (
    request.mask ||
    request.firstFrame ||
    request.lastFrame ||
    request.videos?.length ||
    request.audios?.length
  ) {
    throw new Error(
      'Plugin hỗ trợ ảnh tham chiếu; chế độ mask, khung đầu/cuối, video và âm thanh tham chiếu chưa khả dụng.'
    );
  }
  if (request.generateAudio === true || request.watermark === true) {
    throw new Error('Plugin chưa hỗ trợ yêu cầu tạo tiếng hoặc thêm watermark.');
  }
  if (request.n !== undefined && (kind !== 'image' || request.n !== 1)) {
    throw taskFailed('Mỗi yêu cầu chỉ hỗ trợ tạo một ảnh.');
  }
  if (request.other && Object.keys(request.other).some((name) =>
      !['museConversation', 'museSeconds', 'museAspectRatio', 'museResolution', 'quality'].includes(name))) {
    throw taskFailed('Plugin chưa hỗ trợ tham số tùy chỉnh đã chọn.');
  }
  if (kind === 'video' && request.other?.museSeconds !== undefined) {
    const seconds = Number(request.other.museSeconds);
    if (!Number.isInteger(seconds) || seconds < 1 || seconds > 10) {
      throw taskFailed(seconds === 0
        ? 'Thời lượng đang ở 0 giây (chưa tạo video). Chọn từ 1 đến 10 giây.'
        : 'Muse Video chỉ hỗ trợ mỗi đoạn từ 1 đến 10 giây.');
    }
  }

  const client = createClient(context);
  const model = await selectModel(client, context.config, kind, request.model);
  if (kind === 'video' && model.provider !== 'muse-web' && request.other &&
      Object.keys(request.other).some((name) => name.startsWith('muse'))) {
    throw taskFailed('Các tùy chọn Muse chỉ áp dụng cho model Muse Video.');
  }
  const references = await uploadReferences(client, model, request.images ?? []);
  const action = kind === 'image' && references.length ? 'edit' : 'generate';
  const body: Record<string, unknown> = { prompt };
  if (references.length) body.references = references;
  if (request.ratio) body.aspect_ratio = request.ratio;
  if (kind === 'image') {
    if (request.n !== undefined) body.n = request.n;
    if (request.size && request.size !== 'auto') body.size = request.size;
    if (request.other?.quality || request.quality) {
      const quality = String(request.other?.quality || request.quality).trim();
      if (!['auto', 'default', 'low', 'medium', 'high'].includes(quality)) {
        throw taskFailed('Mức chất lượng ảnh không hợp lệ.');
      }
      if (quality !== 'auto' && quality !== 'default') body.quality = quality;
    }
    if (request.outputFormat) body.output_format = request.outputFormat;
  } else {
    if (request.duration !== undefined) body.seconds = request.duration;
    if (request.resolution) body.resolution = request.resolution;
    if (model.provider === 'muse-web') {
      const customSeconds = request.other?.museSeconds;
      const seconds = customSeconds !== undefined ? Number(customSeconds) : request.duration;
      if (seconds !== undefined && (!Number.isInteger(seconds) || seconds < 1 || seconds > 10)) {
        throw taskFailed(seconds === 0
          ? 'Thời lượng đang ở 0 giây (chưa tạo video). Chọn từ 1 đến 10 giây.'
          : 'Muse Video chỉ hỗ trợ mỗi đoạn từ 1 đến 10 giây.');
      }
      if (seconds !== undefined) body.seconds = seconds;
      const aspect = request.other?.museAspectRatio;
      if (typeof aspect === 'string' && aspect.trim()) body.aspect_ratio = aspect.trim();
      const resolution = request.other?.museResolution;
      if (typeof resolution === 'string' && resolution.trim()) body.resolution = resolution.trim();
      const override = request.other?.museConversation;
      const mode =
        override === 'new' || override === 'existing'
          ? override
          : setting(context.config, 'museConversation');
      // Omission is the default new-conversation mode, including on older Gateways.
      if (mode === 'existing') body.muse_conversation = 'existing';
    }
  }

  let receipt: { job_id?: string };
  try {
    receipt = await (
      await client.request('/models/' + encodeURIComponent(model.id) + '/' + kind + '/' + action, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json', 'Idempotency-Key': 'toonflow-' + nonce() },
        body: JSON.stringify(body),
      })
    ).json();
  } catch (error) {
    if (
      error instanceof GatewayError &&
      error.status === 403 &&
      body.muse_conversation === 'existing'
    ) {
      throw new Error(
        'Không mở được cuộc trò chuyện Muse đã gán. Kiểm tra quyền model và cấu hình Muse cho ID khóa này trên AI-Gateway.',
        { cause: error }
      );
    }
    if (
      error instanceof GatewayError &&
      (error.status === 501 || (error.status < 500 && error.status !== 408))
    ) {
      throw error;
    }
    throw new Error(
      'Không xác nhận được AI-Gateway đã nhận tác vụ. Kiểm tra Kho tác vụ trước khi gửi lại.',
      { cause: error }
    );
  }
  if (typeof receipt?.job_id !== 'string' || !mediaIdPattern.test(receipt.job_id)) {
    throw new Error(
      'AI-Gateway không trả về mã tác vụ hợp lệ. Kiểm tra Kho tác vụ trước khi gửi lại.'
    );
  }
  const ticket = { gateway: client.gateway, jobId: receipt.job_id, kind };
  await context.saveTaskData?.(ticket);
  return waitForJob(client, ticket, context.signal);
}

async function generateVoice(context: Context, request: AudioRequest) {
  if (request.model === 'voice-chua-co-model-duoc-xac-minh') {
    throw taskFailed('Voice/Audio chưa được cấu hình. Chưa có tác vụ nào được gửi.');
  }
  const input = (request.text ?? request.prompt ?? '').trim();
  if (!input || input.length > 60_000) {
    throw taskFailed('Voice TTS cần nội dung từ 1 đến 60.000 ký tự.');
  }
  if (
    request.images?.length || request.audios?.length ||
    request.speed !== undefined || request.volume !== undefined ||
    request.pitch !== undefined || request.emotion || request.language ||
    request.sampleRate !== undefined || request.bitrateKbps !== undefined
  ) {
    throw taskFailed('TTS chưa hỗ trợ nhạc, âm thanh tham chiếu hoặc tùy chỉnh giọng nâng cao.');
  }
  const client = createClient(context);
  const response: {
    data?: { model: string; type: string; generate: boolean; audio_formats?: string[] }[];
  } =
    await (await client.request('/capabilities')).json();
  const capability = response.data?.find((item) =>
    item.model === request.model && item.type === 'voice' && item.generate === true
  );
  if (!capability) {
    throw taskFailed('Chưa có quyền dùng model Voice TTS được xác minh. Không gửi tác vụ.');
  }
  let formats = capability.audio_formats;
  if (!formats) {
    // Older Gateways expose the provider on the scoped model list.
    const catalog: { data?: Model[] } = await (await client.request('/models')).json();
    const route = catalog.data?.find((item) => item.type === 'voice' && item.id === request.model);
    formats = route?.provider === 'gemini' || route?.provider === 'google' ? ['wav'] : ['mp3', 'wav'];
  }
  const format = request.format?.trim().toLowerCase() || formats[0];
  if (!format || !formats.includes(format)) {
    throw taskFailed(`Route Voice TTS này hỗ trợ định dạng ${formats.join(', ')}.`);
  }
  const body: Record<string, string> = {
    prompt: input,
    input,
    task: 'tts',
    response_format: format,
  };
  if (request.voice?.trim()) body.voice = request.voice.trim();
  let receipt: { job_id?: string };
  try {
    receipt = await (await client.request(
      '/models/' + encodeURIComponent(request.model) + '/voice/generate',
      {
        method: 'POST',
        headers: { 'Content-Type': 'application/json', 'Idempotency-Key': 'toonflow-' + nonce() },
        body: JSON.stringify(body),
      }
    )).json();
  } catch (error) {
    if (error instanceof GatewayError && error.status < 500 && error.status !== 408) throw error;
    throw new Error('Chưa xác nhận được trạng thái tạo Voice. Kiểm tra Kho tác vụ trước khi gửi lại.', { cause: error });
  }
  if (typeof receipt?.job_id !== 'string' || !mediaIdPattern.test(receipt.job_id)) {
    throw new Error('Không nhận được ID tác vụ Voice. Kiểm tra Kho tác vụ trước khi gửi lại.');
  }
  const ticket: Ticket = { gateway: client.gateway, jobId: receipt.job_id, kind: 'voice' };
  await context.saveTaskData?.(ticket);
  return waitForJob(client, ticket, context.signal);
}

export default {
  id: 'aiGateway',
  label: 'AI-Gateway',
  version: '2.2.2',
  readme:
    'Kết nối ảnh, video và Voice TTS từ AI-Gateway bằng khóa khách hàng agw_. Voice chỉ gửi khi backend xác minh quyền và adapter TTS; tạo nhạc hiện chưa khả dụng.',
  rules: [
    {
      type: 'input',
      field: 'gatewayUrl',
      title: 'Địa chỉ AI-Gateway',
      value: 'http://127.0.0.1:8317',
      props: { placeholder: 'https://gateway.example.com' },
      validate: [{ required: true, message: 'Nhập địa chỉ AI-Gateway' }],
    },
    {
      type: 'input',
      field: 'apiKey',
      title: 'Khóa khách hàng AI-Gateway',
      value: '',
      props: { type: 'password', showPassword: true, autocomplete: 'off', placeholder: 'agw_…' },
      validate: [{ required: true, message: 'Nhập khóa khách hàng agw_' }],
    },
    {
      type: 'input',
      field: 'imageModel',
      title: 'ID model ảnh',
      value: '',
      props: { placeholder: 'Để trống để dùng model mặc định' },
    },
    {
      type: 'input',
      field: 'videoModel',
      title: 'ID model video',
      value: '',
      props: { placeholder: 'Để trống để dùng model mặc định' },
    },
    {
      type: 'input',
      field: 'voiceModel',
      title: 'ID route Voice TTS đã xác minh',
      value: '',
      props: { placeholder: 'Nhập route Voice đã được cấp trong Khách hàng & API' },
    },
    {
      type: 'select',
      field: 'museConversation',
      title: 'Mặc định cho cuộc trò chuyện Muse',
      value: 'new',
      options: [
        { label: 'Tạo cuộc trò chuyện mới', value: 'new' },
        { label: 'Dùng cuộc trò chuyện có sẵn', value: 'existing' },
      ],
    },
  ],
  models: [
    {
      id: 'image-default',
      label: 'AI-Gateway · Ảnh',
      type: 'image',
      imageSizes: ['auto'],
      mode: ['text', 'singleImage', 'multiReference'],
    },
    {
      id: 'video-veo',
      label: 'AI-Gateway · Google Veo',
      type: 'video',
      mode: ['text', ['imageReference:1']],
      durationResolutionMap: [
        { duration: [4, 6, 8], resolution: ['720p'], ratio: ['16:9', '9:16'] },
        { duration: [8], resolution: ['1080p'], ratio: ['16:9', '9:16'] },
      ],
    },
    {
      id: 'video-default',
      label: 'AI-Gateway · Video',
      type: 'video',
      mode: ['text', ['imageReference:7']],
      rules: [
        {
          type: 'inputNumber',
          field: 'museSeconds',
          title: 'Thời lượng Muse (0 = chưa tạo, 1–10 giây)',
          value: 10,
          props: { min: 0, max: 10, step: 1 },
        },
        {
          type: 'select',
          field: 'museConversation',
          title: 'Cuộc trò chuyện Muse',
          value: 'default',
          options: [
            { label: 'Dùng cấu hình nhà cung cấp', value: 'default' },
            { label: 'Tạo cuộc trò chuyện mới', value: 'new' },
            { label: 'Dùng cuộc trò chuyện có sẵn', value: 'existing' },
          ],
        },
      ],
    },
    {
      id: 'voice-default',
      label: 'AI-Gateway · Voice TTS (cần route đã xác minh)',
      type: 'audio',
      mode: ['text'],
      default: false,
    },
    {
      id: 'voice-chua-co-model-duoc-xac-minh',
      label: 'Voice / Audio — chưa có model TTS được xác minh',
      type: 'audio',
      disabled: true,
      tenant_generation_available: false,
      description: 'Mục trạng thái. Chỉ kích hoạt Voice với route TTS được xác minh; nhạc AI chưa hỗ trợ.',
    },
  ],
  async generateImage(this: Context, request: Request) {
    return generate(this, 'image', request);
  },
  async generateVideo(this: Context, request: Request) {
    return generate(this, 'video', request);
  },
  async generateAudio(this: Context, request: AudioRequest) {
    const model = request.model === 'voice-default'
      ? setting(this.config, 'voiceModel')
      : request.model;
    if (!model) throw taskFailed('Chưa cấu hình route Voice TTS cho khóa khách hàng.');
    return generateVoice(this, { ...request, model });
  },
  async resumeTask(this: Context, data: unknown) {
    const client = createClient(this);
    const ticket = data as Partial<Ticket> | null;
    if (
      !ticket ||
      typeof ticket.jobId !== 'string' ||
      !mediaIdPattern.test(ticket.jobId) ||
      (ticket.kind !== 'image' && ticket.kind !== 'video' && ticket.kind !== 'voice') ||
      ticket.gateway !== client.gateway
    ) {
      throw new Error('Dữ liệu khôi phục không hợp lệ hoặc địa chỉ AI-Gateway đã thay đổi.');
    }
    return waitForJob(
      client,
      { gateway: client.gateway, jobId: ticket.jobId, kind: ticket.kind },
      this.signal
    );
  },
};
