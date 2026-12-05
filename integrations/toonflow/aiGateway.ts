type MediaKind = "image" | "video" | "voice";
type OutputKind = "image" | "video" | "audio";
type SavedTask = { jobId: string; kind: MediaKind };
type Context = {
  config: { apiKey?: string };
  tool: { fetch: typeof fetch };
  signal?: AbortSignal;
  saveTaskData?: (data: SavedTask) => Promise<void>;
};
type ImageInput =
  | { type: "url"; url: string; mimeType?: string }
  | { type: "base64"; data: string; mimeType: string }
  | { type: "binary"; data: Uint8Array; mimeType: string };
type ImageRequest = {
  model: string; prompt: string; n?: number; images?: ImageInput[]; mask?: unknown;
  ratio?: string; size?: string; quality?: string; outputFormat?: string;
  other?: Record<string, unknown>;
};
type VideoRequest = {
  model: string; prompt: string; mode?: unknown; images?: ImageInput[]; videos?: unknown[];
  audios?: unknown[]; firstFrame?: unknown; lastFrame?: unknown; duration?: number;
  ratio?: string; resolution?: string; generateAudio?: boolean; watermark?: boolean;
  other?: Record<string, unknown>;
};
type AudioRequest = {
  model: string; text?: string; prompt?: string; voice?: string;
  format?: string; speed?: number; volume?: number; pitch?: number;
  emotion?: string; language?: string; sampleRate?: number; bitrateKbps?: number;
  images?: ImageInput[]; audios?: unknown[];
};
type Asset = { type: "binary"; mediaType: OutputKind; data: Uint8Array; mimeType: string };
type MediaItem = { media_id?: unknown };
type Job = {
  type?: MediaKind; status?: string; archive_expired?: boolean;
  output?: MediaItem & { data?: MediaItem[] };
};

const base = "http://127.0.0.1:8317";
const idPattern = /^[a-f0-9]{32}$/;
const terminal = ["failed", "canceled", "cancelled"];

function signalFor(context: Context): AbortSignal {
  const timeout = AbortSignal.timeout(10 * 60 * 1000);
  return context.signal ? AbortSignal.any([timeout, context.signal]) : timeout;
}

async function gatewayFetch(context: Context, path: string, signal: AbortSignal, body?: object, contentType = "application/json"): Promise<Response> {
  const key = context.config.apiKey?.trim();
  if (!key) throw new Error("请填写 AI-Gateway 客户 API Key。");
  const headers: Record<string, string> = { Authorization: "Bearer " + key };
  if (body) {
    headers["Content-Type"] = contentType;
    headers["Idempotency-Key"] = "toonflow-" + Date.now() + "-" + Math.random().toString(36).slice(2);
  }
  signal.throwIfAborted();
  const response = await context.tool.fetch(base + path, {
    method: body ? "POST" : "GET",
    headers,
    body: body instanceof Blob ? body : body ? JSON.stringify(body) : undefined,
    signal,
    redirect: "error",
  });
  if (response.status === 401 || response.status === 403) throw new Error("客户密钥无效，或未获得该模型的权限。");
  if (response.status === 501) {
    const failure = await response.json().catch(() => null) as { error?: { code?: string } } | null;
    if (failure?.error?.code === "upstream_adapter_not_verified") {
      throw new Error("AI-Gateway chưa hỗ trợ tác vụ này cho model đã chọn. Với video, hãy chọn Grok Imagine Video đã được cấp quyền. Yêu cầu chưa được gửi tới nhà cung cấp.");
    }
  }
  if (response.status === 429) throw new Error("已达到请求频率或额度限制。");
  if (response.status === 400) {
    const failure = await response.json().catch(() => null) as { error?: { message?: unknown } } | null;
    if (typeof failure?.error?.message === "string") throw new Error(failure.error.message);
  }
  if (!response.ok) throw new Error("AI-Gateway 请求失败（HTTP " + response.status + "）。");
  return response;
}

function wait(signal: AbortSignal): Promise<void> {
  signal.throwIfAborted();
  return new Promise((resolve, reject) => {
    const abort = () => {
      clearTimeout(timer);
      reject(signal.reason);
    };
    const timer = setTimeout(() => {
      signal.removeEventListener("abort", abort);
      resolve();
    }, 2000);
    signal.addEventListener("abort", abort, { once: true });
  });
}

async function readAsset(context: Context, item: MediaItem, kind: MediaKind, signal: AbortSignal): Promise<Asset> {
  if (typeof item.media_id !== "string" || !idPattern.test(item.media_id)) {
    throw new Error("AI-Gateway 未返回有效的媒体文件编号。");
  }
  const res = await gatewayFetch(context, "/v1/tenant/media/" + item.media_id, signal);
  const mimeType = (res.headers.get("content-type") ?? "").split(";")[0].trim();
  const outputKind: OutputKind = kind === "voice" ? "audio" : kind;
  if (!mimeType.startsWith(outputKind + "/")) throw new Error("AI-Gateway trả về loại tệp âm thanh hoặc video không phù hợp.");
  const data = new Uint8Array(await res.arrayBuffer());
  if (data.length === 0) throw new Error("AI-Gateway 返回了空文件。");
  return { type: "binary", mediaType: outputKind, data, mimeType };
}

async function finish(context: Context, task: SavedTask, signal: AbortSignal): Promise<Asset[]> {
  for (;;) {
    const res = await gatewayFetch(context, "/v1/tenant/jobs/" + task.jobId, signal);
    const job = await res.json() as Job;
    if (job.type !== task.kind) throw new Error("Tác vụ trả về không đúng loại phương tiện.");
    if (job.archive_expired || terminal.includes(job.status ?? "")) {
      throw Object.assign(new Error("AI-Gateway 任务失败、已取消或结果已过期。"), { code: "MEDIA_TASK_FAILED" });
    }
    if (job.status === "completed") {
      const items = task.kind === "image" ? job.output?.data : job.output ? [job.output] : undefined;
      if (!Array.isArray(items) || items.length === 0) throw new Error("AI-Gateway 未返回可下载的媒体。");
      const assets: Asset[] = [];
      for (const item of items) assets.push(await readAsset(context, item, task.kind, signal));
      return assets;
    }
    if (!["queued", "running", "resuming"].includes(job.status ?? "")) {
      throw new Error("任务状态待确认，请在 AI-Gateway 检查原任务。");
    }
    await wait(signal);
  }
}

const maxReferenceBytes = 20_000_000;

// Lỗi kiểm tra tham số xảy ra trước mọi POST tạo video: không cần đối soát phí.
function rejectedBeforeSubmission(message: string): Error {
  return Object.assign(new Error(message), { code: "MEDIA_TASK_FAILED" });
}

async function loadReference(context: Context, image: ImageInput, signal: AbortSignal, remaining: number): Promise<Blob> {
  signal.throwIfAborted();
  if (image.type === "binary") {
    if (image.data.byteLength === 0 || image.data.byteLength > remaining) throw new Error("Ảnh tham chiếu rỗng hoặc vượt giới hạn 20 MB.");
    return new Blob([new Uint8Array(image.data)]);
  }
  if (image.type === "base64" || (image.type === "url" && image.url.startsWith("data:"))) {
    const encoded = image.type === "base64" ? image.data : /^data:image\/[a-z0-9.+-]+;base64,(.*)$/is.exec(image.url)?.[1];
    if (!encoded || encoded.length > Math.ceil(remaining / 3) * 4) throw new Error("Ảnh tham chiếu không hợp lệ hoặc vượt giới hạn 20 MB.");
    const bytes = Uint8Array.from(atob(encoded), (character) => character.charCodeAt(0));
    if (bytes.length === 0 || bytes.length > remaining) throw new Error("Ảnh tham chiếu rỗng hoặc vượt giới hạn 20 MB.");
    return new Blob([bytes]);
  }
  const url = new URL(image.url);
  if (!["http:", "https:"].includes(url.protocol) || url.username || url.password) {
    throw new Error("Địa chỉ ảnh tham chiếu phải là HTTP hoặc HTTPS.");
  }
  const response = await context.tool.fetch(url.href, { signal, redirect: "error" });
  if (!response.ok || !response.body) throw new Error("Không tải được ảnh tham chiếu.");
  const reader = response.body.getReader();
  const chunks: Uint8Array<ArrayBuffer>[] = [];
  let size = 0;
  try {
    for (;;) {
      const chunk = await reader.read();
      if (chunk.done) break;
      size += chunk.value.byteLength;
      if (size > remaining) {
        await reader.cancel();
        throw new Error("Tổng ảnh tham chiếu vượt giới hạn 20 MB.");
      }
      chunks.push(new Uint8Array(chunk.value));
    }
  } finally {
    reader.releaseLock();
  }
  if (size === 0) throw new Error("Ảnh tham chiếu rỗng.");
  return new Blob(chunks);
}

async function uploadReferences(context: Context, model: string, kind: MediaKind, images: ImageInput[], signal: AbortSignal): Promise<string[]> {
  if (images.length > 20) throw new Error("AI-Gateway nhận tối đa 20 ảnh tham chiếu.");
  const capabilities = await gatewayFetch(context, "/v1/tenant/capabilities", signal);
  const available = await capabilities.json() as { data?: { model: string; type: string; edit: boolean; generate?: boolean; references?: boolean }[] };
  if (!available.data?.some((entry) => entry.model === model && entry.type === kind &&
      (kind === "image" ? entry.edit : entry.generate && entry.references))) {
    throw new Error("Model này chưa được cấp quyền hoặc chưa hỗ trợ ảnh tham chiếu cho tác vụ đã chọn.");
  }

  const references: string[] = [];
  let remaining = maxReferenceBytes;
  for (const image of images) {
    const file = await loadReference(context, image, signal, remaining);
    remaining -= file.size;
    const boundary = "toonflow-" + Date.now() + "-" + Math.random().toString(36).slice(2);
    const multipart = new Blob([
      "--" + boundary + "\r\nContent-Disposition: form-data; name=\"file\"; filename=\"reference\"\r\nContent-Type: application/octet-stream\r\n\r\n",
      file,
      "\r\n--" + boundary + "--\r\n",
    ]);
    const response = await gatewayFetch(context, "/v1/tenant/media", signal, multipart, "multipart/form-data; boundary=" + boundary);
    const uploaded = await response.json() as { id?: unknown };
    if (typeof uploaded.id !== "string" || !idPattern.test(uploaded.id)) {
      throw new Error("AI-Gateway không trả về mã ảnh tham chiếu hợp lệ.");
    }
    references.push(uploaded.id);
  }
  return references;
}

async function generate(context: Context, model: string, prompt: string, kind: MediaKind, fields: object, images: ImageInput[] = []): Promise<Asset[]> {
  if (!model?.trim() || !prompt?.trim()) throw new Error("请选择模型并填写提示词。");
  const signal = signalFor(context);
  const references = images.length ? await uploadReferences(context, model, kind, images, signal) : undefined;
  const action = references && kind === "image" ? "edit" : "generate";
  const res = await gatewayFetch(context, "/v1/tenant/models/" + encodeURIComponent(model) + "/" + kind + "/" + action,
    signal, { prompt, ...fields, references });
  const receipt = await res.json() as { job_id?: unknown };
  if (typeof receipt.job_id !== "string" || !idPattern.test(receipt.job_id)) {
    throw new Error("AI-Gateway 未返回有效任务编号。请确认原请求状态再重试。");
  }
  const task = { jobId: receipt.job_id, kind };
  await context.saveTaskData?.(task);
  return finish(context, task, signal);
}

export default {
  id: "aiGateway",
  label: "AI-Gateway",
  version: "2.0.5",
  apiUrl: "http://127.0.0.1:8317/v1",
  modelsUrl: "http://127.0.0.1:8317/v1/tenant/models?available=true",
  protocol: "openai-completions",
  readme: "Dùng API key khách hàng được cấp quyền cho các model cần dùng. Sau khi lưu khóa, tải danh sách model. Hỗ trợ ảnh, video và kiến trúc tạo giọng nói Voice/Audio. Mục Voice/Audio đang ở trạng thái CHƯA KÍCH HOẠT vì CLI chưa có model TTS đã xác minh hoặc được cấp quyền. Không tạo nhạc hay giọng nói bằng model khác để thay thế.",
  rules: [{ type: "input", field: "apiKey", title: "API key khách hàng", value: "", props: { type: "password", autocomplete: "off" } }],
  models: [
    {
      "id": "cli-image-gpt-image-2-5-flare",
      "label": "cli-image-gpt-image-2-5-flare",
      "type": "image",
      "rules": [
        {
          "field": "quality",
          "options": [
            {
              "label": "Mặc định",
              "value": ""
            },
            {
              "label": "low",
              "value": "low"
            },
            {
              "label": "medium",
              "value": "medium"
            },
            {
              "label": "high",
              "value": "high"
            }
          ],
          "title": "Chất lượng ảnh",
          "type": "select",
          "value": ""
        }
      ],
      "imageSizes": [
        "1024x1024",
        "1536x1024",
        "1024x1536"
      ],
      "imageRatios": [
        "1:1",
        "3:2",
        "2:3"
      ],
      "default": true,
      "object": "model",
      "price_credits": 1,
      "pricing_unit": "request",
      "provider": "openai",
      "reference_upload_available": true,
      "tenant_generation_available": true,
      "mode": [
        "text",
        "singleImage",
        "multiReference"
      ]
    },
    {
      "id": "cli-text-gpt-6-sol",
      "label": "cli-text-gpt-6-sol",
      "type": "text",
      "default": true,
      "object": "model",
      "price_credits": 1,
      "pricing_unit": "request",
      "provider": "openai",
      "reference_upload_available": false,
      "tenant_generation_available": true
    },
    {
      "id": "cli-video-muse-web-video",
      "label": "cli-video-muse-web-video",
      "type": "video",
      "rules": [
        {
          "field": "museAspectRatio",
          "options": [
            {
              "label": "Mặc định",
              "value": ""
            },
            {
              "label": "16:9",
              "value": "16:9"
            },
            {
              "label": "9:16",
              "value": "9:16"
            },
            {
              "label": "1:1",
              "value": "1:1"
            }
          ],
          "title": "Tỷ lệ yêu cầu trong prompt",
          "type": "select",
          "value": ""
        },
        {
          "field": "museResolution",
          "options": [
            {
              "label": "Mặc định",
              "value": ""
            },
            {
              "label": "480p",
              "value": "480p"
            },
            {
              "label": "720p",
              "value": "720p"
            },
            {
              "label": "1080p",
              "value": "1080p"
            }
          ],
          "title": "Độ phân giải yêu cầu trong prompt",
          "type": "select",
          "value": ""
        },
        {
          "field": "museSeconds",
          "options": [
            {
              "label": "Mặc định",
              "value": ""
            },
            {
              "label": "1",
              "value": "1"
            },
            {
              "label": "2",
              "value": "2"
            },
            {
              "label": "3",
              "value": "3"
            },
            {
              "label": "4",
              "value": "4"
            },
            {
              "label": "5",
              "value": "5"
            },
            {
              "label": "6",
              "value": "6"
            },
            {
              "label": "7",
              "value": "7"
            },
            {
              "label": "8",
              "value": "8"
            },
            {
              "label": "9",
              "value": "9"
            },
            {
              "label": "10",
              "value": "10"
            },
            {
              "label": "11",
              "value": "11"
            },
            {
              "label": "12",
              "value": "12"
            },
            {
              "label": "13",
              "value": "13"
            },
            {
              "label": "14",
              "value": "14"
            },
            {
              "label": "15",
              "value": "15"
            }
          ],
          "title": "Thời lượng yêu cầu trong prompt (giây)",
          "type": "select",
          "value": ""
        }
      ],
      "durationResolutionMap": [
        {
          "duration": [],
          "resolution": [],
          "ratio": [
            "16:9",
            "9:16",
            "1:1"
          ]
        }
      ],
      "default": true,
      "object": "model",
      "price_credits": 1,
      "pricing_unit": "request",
      "provider": "muse-web",
      "reference_upload_available": true,
      "tenant_generation_available": true,
      "mode": [
        "text",
        "singleImage",
        [
          "imageReference:7"
        ]
      ]
    },
    {
      "id": "voice-chua-co-model-duoc-xac-minh",
      "label": "Voice / Audio — chưa có model TTS được xác minh",
      "type": "audio",
      "default": false,
      "provider": "unconfigured",
      "tenant_generation_available": false,
      "reference_upload_available": false,
      "disabled": true,
      "description": "Chỉ là mục trạng thái, không phải model tạo âm thanh. Cần cấu hình nhà cung cấp TTS xAI và cấp quyền Voice trong Khách hàng & API; tạo nhạc AI chưa có adapter xác minh."
    }
  ],
  async generateImage(this: Context, request: ImageRequest): Promise<Asset[]> {
    if (request.mask) {
      throw new Error("Tuyến khách hàng của AI-Gateway hỗ trợ ảnh tham chiếu nhưng chưa nhận mặt nạ.");
    }
    if (request.n != null && request.n !== 1) {
      throw new Error("Hãy chọn tạo một ảnh mỗi lần để phù hợp với giới hạn của tài khoản khách hàng.");
    }
    const options = request.other ?? {};
    if (Object.keys(options).some((field) => field !== "quality")) {
      throw new Error("Plugin chưa hỗ trợ tham số ảnh tùy chỉnh của nhà cung cấp.");
    }

    const fields: Record<string, string | number> = { n: 1 };
    const ratio = request.ratio?.trim().toLowerCase();
    const size = request.size?.trim().toLowerCase().replace(/×/g, "x");
    const quality = (String(options.quality ?? "").trim() || request.quality)?.trim().toLowerCase();
    const format = request.outputFormat?.trim().toLowerCase();
    if (ratio && ratio !== "auto" && ratio !== "default") {
      if (!/^[1-9][0-9]*:[1-9][0-9]*$/.test(ratio)) throw new Error("Tỷ lệ ảnh không hợp lệ.");
      fields.aspect_ratio = ratio;
    }
    if (size && size !== "auto" && size !== "default") {
      if (size === "1k" || size === "2k") {
        fields.resolution = size;
      } else if (/^[1-9][0-9]{1,4}x[1-9][0-9]{1,4}$/.test(size)) {
        fields.size = size;
      } else {
        throw new Error("Hãy chọn kích thước 1K, 2K hoặc nhập dạng chiều rộng x chiều cao.");
      }
    }
    if (quality && quality !== "auto" && quality !== "default") {
      if (!["low", "medium", "high"].includes(quality)) throw new Error("Mức chất lượng ảnh không hợp lệ.");
      fields.quality = quality;
    }
    if (format && format !== "auto" && format !== "default") {
      if (!["png", "jpeg", "jpg", "webp"].includes(format)) throw new Error("Định dạng ảnh không hợp lệ.");
      fields.output_format = format === "jpg" ? "jpeg" : format;
    }
    return generate(this, request.model, request.prompt, "image", fields, request.images);
  },
  async generateVideo(this: Context, request: VideoRequest): Promise<Asset[]> {
    const images: ImageInput[] = [
      ...(request.firstFrame ? [request.firstFrame as ImageInput] : []),
      ...(request.images ?? []),
      ...(request.lastFrame ? [request.lastFrame as ImageInput] : []),
    ];
    // Mode được tự suy ra từ file thực tế; mode cũ trên canvas không còn ràng buộc.
    const options = request.other ?? {};
    const customFields = ["museAspectRatio", "museResolution", "museSeconds"];
    if (request.videos?.length || request.audios?.length) {
      throw rejectedBeforeSubmission("Muse Video hiện hỗ trợ văn bản và tối đa 7 ảnh. Video/âm thanh tham chiếu cần một model tương thích khác.");
    }
    if (request.generateAudio === true || request.watermark === true || Object.keys(options).some((field) => !customFields.includes(field))) {
      throw rejectedBeforeSubmission("Tuyến video chưa hỗ trợ tùy chọn âm thanh, watermark hoặc tham số tùy chỉnh.");
    }
    if (images.length > 7) throw rejectedBeforeSubmission("Muse Video hiện chỉ nhận tối đa 7 ảnh tham chiếu; không ảnh nào bị tự động loại bỏ.");

    const fields: Record<string, string> = {};
    const museSeconds = String(options.museSeconds ?? "").trim();
    const duration = museSeconds ? Number(museSeconds) : request.duration ?? 10;
    if (!Number.isInteger(duration) || duration < 1 || duration > 10) {
      throw rejectedBeforeSubmission(duration === 0
        ? "Thanh kéo đang ở 0 giây (chưa tạo video). Hãy chọn từ 1 đến 10 giây trước khi gửi."
        : "Muse Video được cấu hình tạo từng đoạn từ 1 đến 10 giây. Hãy kéo thanh thời lượng về tối đa 10 giây; yêu cầu chưa được gửi.");
    }
    fields.seconds = String(duration);

    const ratios = ["1:1", "16:9", "9:16"];
    const ratio = (String(options.museAspectRatio ?? "").trim() || request.ratio)?.trim().toLowerCase();
    if (ratio && ratio !== "auto" && ratio !== "default") {
      if (!ratios.includes(ratio)) throw rejectedBeforeSubmission("Muse Video chỉ hỗ trợ tỷ lệ 16:9, 9:16 hoặc 1:1.");
      fields.aspect_ratio = ratio;
    }

    const resolution = (String(options.museResolution ?? "").trim() || request.resolution)
      ?.trim().toLowerCase().replace(/\s/g, "").replace(/×/g, "x");
    if (resolution && resolution !== "auto" && resolution !== "default") {
      const dimensions = /^(\d{3,4})x(\d{3,4})$/.exec(resolution);
      if (dimensions) {
        const width = Number(dimensions[1]);
        const height = Number(dimensions[2]);
        const matchingRatio = ratios.find((item) => {
          const [w, h] = item.split(":").map(Number);
          return Math.abs(width * h / (height * w) - 1) < 0.01;
        });
        if (!matchingRatio || (fields.aspect_ratio && fields.aspect_ratio !== matchingRatio)) {
        throw rejectedBeforeSubmission("Kích thước video không khớp với tỷ lệ khung hình đã chọn.");
        }
        fields.aspect_ratio ??= matchingRatio;
        fields.resolution = Math.min(width, height) + "p";
      } else {
        const names: Record<string, string> = {
          "480": "480p", "720": "720p", "1080": "1080p", "hd": "720p", "fhd": "1080p", "fullhd": "1080p",
        };
        fields.resolution = Object.hasOwn(names, resolution) ? names[resolution] : resolution;
      }
      if (!["480p", "720p", "1080p"].includes(fields.resolution)) {
        throw rejectedBeforeSubmission("Muse Video chỉ hỗ trợ độ phân giải 480p, 720p hoặc 1080p. Không có yêu cầu tạo video nào được gửi.");
      }
    }

    return generate(this, request.model, request.prompt, "video", fields, images);
  },
  async generateAudio(this: Context, request: AudioRequest): Promise<Asset[]> {
    // Mục Voice trạng thái tuyệt đối không được gửi tác vụ hoặc trừ credit.
    if (request.model === "voice-chua-co-model-duoc-xac-minh") {
      throw rejectedBeforeSubmission("Voice/Audio chưa khả dụng: AI-Gateway chưa có model TTS đã xác minh. Hãy cấu hình xAI TTS trong CLI rồi cấp quyền Voice cho API key khách hàng. Không có tác vụ nào được gửi.");
    }
    const text = (request.text ?? request.prompt ?? "").trim();
    if (!text || text.length > 60000) {
      throw rejectedBeforeSubmission("Voice TTS cần văn bản từ 1 đến 60.000 ký tự.");
    }
    if (request.images?.length || request.audios?.length || request.speed != null || request.volume != null ||
        request.pitch != null || request.emotion || request.language || request.sampleRate != null || request.bitrateKbps != null) {
      throw rejectedBeforeSubmission("Voice TTS hiện chỉ nhận văn bản, tên giọng và định dạng xuất. Các chế độ âm thanh tham chiếu, nhạc và điều chỉnh giọng nâng cao chưa có adapter được xác minh.");
    }
    const format = (request.format || "mp3").trim().toLowerCase();
    if (!["mp3", "wav", "flac", "opus"].includes(format)) {
      throw rejectedBeforeSubmission("Voice TTS chỉ hỗ trợ định dạng mp3, wav, flac hoặc opus.");
    }
    const signal = signalFor(this);
    // Kiểm tra bằng GET trước mọi POST tạo âm thanh; chưa có model sẽ không phát sinh phí.
    const response = await gatewayFetch(this, "/v1/tenant/capabilities", signal);
    const data = await response.json() as { data?: { model?: string; type?: string; generate?: boolean }[] };
    if (!data.data?.some(item => item.model === request.model && item.type === "voice" && item.generate === true)) {
      throw rejectedBeforeSubmission("Model Voice chưa được cấp quyền hoặc chưa có nhà cung cấp TTS đã xác minh trong CLI. Không có tác vụ âm thanh nào được gửi.");
    }
    const fields: Record<string, string> = { input: text, task: "tts", response_format: format };
    if (request.voice?.trim()) fields.voice = request.voice.trim();
    return generate(this, request.model, text, "voice", fields);
  },
  async resumeTask(this: Context, data: Record<string, unknown>): Promise<Asset[]> {
    if (typeof data?.jobId !== "string" || !idPattern.test(data.jobId) || (data.kind !== "image" && data.kind !== "video" && data.kind !== "voice")) {
      throw new Error("无法恢复：任务编号或类型无效。");
    }
    return finish(this, { jobId: data.jobId, kind: data.kind }, signalFor(this));
  },
};
