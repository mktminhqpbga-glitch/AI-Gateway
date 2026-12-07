import { expect, test } from 'bun:test';
import provider from './aiGateway';

const jobId = 'a'.repeat(32);
const imageId = 'b'.repeat(32);
const referenceId = 'c'.repeat(32);
const videoId = 'd'.repeat(32);
const audioId = 'e'.repeat(32);

const models = [
  {
    id: 'poster',
    type: 'image',
    default: true,
    tenant_generation_available: true,
    reference_upload_available: true,
  },
  {
    id: 'clip',
    type: 'video',
    provider: 'muse-web',
    tenant_generation_available: true,
    reference_upload_available: true,
  },
  {
    id: 'veo-clip',
    type: 'video',
    provider: 'vertex',
    tenant_generation_available: true,
    reference_upload_available: true,
  },
];

type ProviderContext = ThisParameterType<typeof provider.generateImage>;
type RecordedRequest = { path: string; options: RequestInit };

function fixture(audioFormats?: string[] | null) {
  const calls: RecordedRequest[] = [];
  const saved: Parameters<NonNullable<ProviderContext['saveTaskData']>>[0][] = [];
  const config = {
    gatewayUrl: 'http://127.0.0.1:8317/proxy/v1/tenant/',
    apiKey: 'agw_test_only',
    videoModel: 'clip',
    voiceModel: 'narrator',
  };
  const context: ProviderContext = {
    config,
    async saveTaskData(ticket) {
      saved.push(ticket);
    },
    tool: {
      fetch: (async (input, options = {}) => {
        const url = new URL(String(input));
        expect(url.origin).toBe('http://127.0.0.1:8317');
        expect(options.redirect).toBe('error');
        expect(new Headers(options.headers).get('Authorization')).toBe('Bearer agw_test_only');
        const path = url.pathname.slice('/proxy/v1/tenant'.length);
        calls.push({ path, options });
        if (path === '/models') return Response.json({
          data: audioFormats === null
            ? [...models, { id: 'narrator', type: 'voice', provider: 'gemini' }]
            : models,
        });
        if (path === '/capabilities') return Response.json({
          data: [{ model: 'narrator', type: 'voice', generate: true, audio_formats: audioFormats ?? undefined }],
        });
        if (path === '/media') return Response.json({ id: referenceId }, { status: 201 });
        if (path.startsWith('/models/')) return Response.json({ job_id: jobId }, { status: 202 });
        if (path === '/jobs/' + jobId) {
          expect(saved).toHaveLength(1);
          return Response.json({
            status: 'completed',
            output: {
              data: [{ media_id: imageId, url: 'https://untrusted.example/asset' }],
              media_id: saved[0]?.kind === 'voice' ? audioId : videoId,
            },
          });
        }
        if (path === '/media/' + imageId)
          return new Response('image', { headers: { 'Content-Type': 'image/png' } });
        if (path === '/media/' + videoId)
          return new Response('video', { headers: { 'Content-Type': 'video/mp4' } });
        if (path === '/media/' + audioId) {
          const mime = audioFormats?.[0] === 'mp3' ? 'audio/mpeg' : 'audio/wav';
          return new Response('audio', { headers: { 'Content-Type': mime } });
        }
        throw new Error('Unexpected path ' + path);
      }) as typeof fetch,
    },
  };
  return { calls, saved, context };
}

test.each([
  { provider: 'Gemini', formats: ['wav'], extension: 'wav', mime: 'audio/wav' },
  { provider: 'xAI', formats: ['mp3', 'wav'], extension: 'mp3', mime: 'audio/mpeg' },
  { provider: 'Gemini on an older Gateway', formats: null, extension: 'wav', mime: 'audio/wav' },
])('uses the supported format for $provider', async ({ formats, extension, mime }) => {
  const { calls, context, saved } = fixture(formats);
  const audio = await provider.generateAudio.call(context, { model: 'voice-default', text: 'Xin chào' });
  const submission = calls.find(({ path }) => path === '/models/narrator/voice/generate');
  expect(JSON.parse(String(submission?.options.body))).toMatchObject({
    input: 'Xin chào', response_format: extension,
  });
  expect(audio[0]).toMatchObject({ mediaType: 'audio', mimeType: mime, name: `${audioId}.${extension}` });
  calls.length = 0;
  expect(await provider.resumeTask.call(context, saved[0])).toEqual(audio);
  expect(calls.map(({ path }) => path)).toEqual(['/jobs/' + jobId, '/media/' + audioId]);
});

test('rejects an unsupported explicit Voice format before submitting', async () => {
  const { calls, context, saved } = fixture(['wav']);
  await expect(provider.generateAudio.call(context, {
    model: 'voice-default', text: 'Xin chào', format: 'mp3',
  })).rejects.toThrow('hỗ trợ định dạng wav');
  expect(calls.map(({ path }) => path)).toEqual(['/capabilities']);
  expect(saved).toHaveLength(0);
});

test('imports a reference image, chooses the scoped default and returns authenticated output bytes', async () => {
  const { calls, context, saved } = fixture();
  const results = await provider.generateImage.call(context, {
    model: 'image-default',
    prompt: 'Poster',
    ratio: '16:9',
    images: [{ type: 'base64', data: 'YWJj', mimeType: 'image/png' }],
  });
  expect(calls.map(({ path }) => path)).toEqual([
    '/models',
    '/media',
    '/models/poster/image/edit',
    '/jobs/' + jobId,
    '/media/' + imageId,
  ]);
  const upload = calls[1]!.options;
  const form = await new Response(upload.body, { headers: upload.headers }).formData();
  expect(await (form.get('file') as File).text()).toBe('abc');
  expect(JSON.parse(String(calls[2]!.options.body))).toEqual({
    prompt: 'Poster',
    aspect_ratio: '16:9',
    references: [referenceId],
  });
  expect(new Headers(calls[2]!.options.headers).get('Idempotency-Key')).toMatch(
    /^toonflow-.{8,120}$/
  );
  expect(saved).toEqual([
    { jobId, kind: 'image', gateway: 'http://127.0.0.1:8317/proxy/v1/tenant' },
  ]);
  expect(results[0]).toMatchObject({
    type: 'binary',
    mediaType: 'image',
    mimeType: 'image/png',
    name: imageId + '.png',
  });
  expect(new TextDecoder().decode(results[0]!.data)).toBe('image');
});

test('video submission forwards supported options and recovery only polls and downloads', async () => {
  const { calls, context, saved } = fixture();
  const result = await provider.generateVideo.call(context, {
    model: 'video-default',
    prompt: 'Pan left',
    duration: 6,
    resolution: '720p',
  });
  expect(calls[1]!.path).toBe('/models/clip/video/generate');
  expect(JSON.parse(String(calls[1]!.options.body))).toEqual({
    prompt: 'Pan left',
    seconds: 6,
    resolution: '720p',
  });
  calls.length = 0;
  expect(await provider.resumeTask.call(context, saved[0])).toEqual(result);
  expect(calls.map(({ path }) => path)).toEqual(['/jobs/' + jobId, '/media/' + videoId]);
  await expect(
    provider.resumeTask.call(context, {
      ...saved[0],
      gateway: 'https://different.example/v1/tenant',
    })
  ).rejects.toThrow('địa chỉ AI-Gateway đã thay đổi');
});

test('Muse conversation setting can be overridden for one video', async () => {
  const cases = [
    { configured: 'existing', override: 'default', expected: 'existing' },
    { configured: 'existing', override: 'new', expected: undefined },
    { configured: 'new', override: 'existing', expected: 'existing' },
  ];
  for (const { configured, override, expected } of cases) {
    const { context, calls } = fixture();
    await provider.generateVideo.call(
      { ...context, config: { ...context.config, museConversation: configured } },
      { model: 'video-default', prompt: 'Storyboard', other: { museConversation: override } }
    );
    expect(JSON.parse(String(calls[1]!.options.body)).muse_conversation).toBe(expected);
  }
});

test('the Veo node selects a granted Vertex route even when the default video setting points to Muse', async () => {
  const { context, calls } = fixture();
  await provider.generateVideo.call(context, {
    model: 'video-veo',
    prompt: 'Animate',
    duration: 8,
    resolution: '1080p',
    ratio: '16:9',
  });
  expect(calls[1]!.path).toBe('/models/veo-clip/video/generate');
  expect(JSON.parse(String(calls[1]!.options.body))).toEqual({
    prompt: 'Animate',
    aspect_ratio: '16:9',
    seconds: 8,
    resolution: '1080p',
  });
});

test('rejects a non-tenant key and an ungranted model before sending a generation request', async () => {
  const { calls, context } = fixture();
  await expect(
    provider.generateImage.call(
      { ...context, config: { ...context.config, apiKey: 'management-fixture' } },
      {
        model: 'image-default',
        prompt: 'Poster',
      }
    )
  ).rejects.toThrow('khóa khách hàng agw_');
  expect(calls).toHaveLength(0);

  await expect(
    provider.generateImage.call(context, { model: 'not-granted', prompt: 'Poster' })
  ).rejects.toThrow('chưa được cấp quyền');
  expect(calls.map(({ path }) => path)).toEqual(['/models']);
});

test('does not send arbitrary input URLs to the gateway or fetch them', async () => {
  const { calls, context } = fixture();
  await expect(
    provider.generateImage.call(context, {
      model: 'image-default',
      prompt: 'Poster',
      images: [{ type: 'url', url: 'https://example.invalid/external.png' }],
    })
  ).rejects.toThrow('tải vào dự án Toonflow');
  expect(calls.map(({ path }) => path)).toEqual(['/models']);
});

test('resumable outcomes and confirmed terminal failures stay distinct', async () => {
  const { context } = fixture();
  const ticket = { jobId, kind: 'image', gateway: 'http://127.0.0.1:8317/proxy/v1/tenant' };
  for (const status of ['unknown', 'failed', 'cancelled', 'settled_no_result']) {
    const replacement = {
      ...context,
      tool: { fetch: (async () => Response.json({ status })) as typeof fetch },
    };
    const result = await provider.resumeTask.call(replacement, ticket).catch((error) => error);
    expect(result).toBeInstanceOf(Error);
    expect(result.code).toBe(status === 'unknown' ? undefined : 'MEDIA_TASK_FAILED');
  }
});

test('abort during polling preserves the accepted job for later recovery', async () => {
  const { context, saved } = fixture();
  const controller = new AbortController();
  const original = context.tool.fetch;
  const replacement = {
    ...context,
    signal: controller.signal,
    tool: {
      fetch: (async (input, options) => {
        if (String(input).endsWith('/jobs/' + jobId)) return Response.json({ status: 'queued' });
        return original(input, options);
      }) as typeof fetch,
    },
    async saveTaskData(ticket) {
      saved.push(ticket);
      setTimeout(() => controller.abort(), 10);
    },
  } satisfies ProviderContext;
  const result = await provider.generateVideo
    .call(replacement, { model: 'video-default', prompt: 'Clip' })
    .catch((error) => error);
  expect(result?.name).toBe('AbortError');
  expect(saved[0]?.jobId).toBe(jobId);
});
