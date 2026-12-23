import { expect, it } from 'bun:test';
import { createAgentClient } from '../src/features/agent/agentApi';
import {
  mentions,
  roomsFor,
  validFiles,
  modeFor,
  type Room,
} from '../src/features/conversations/threads';

it('sorts pinned conversations before projects and keeps trash separate', () => {
  const r = {
    title: 'Spring',
    project: 'Film',
    trash: false,
    pinned: false,
    updated: '2026',
  } as Room;
  expect(
    roomsFor([r, { ...r, pinned: true, title: 'Other' }, { ...r, trash: true }], 'film', false).map(
      (x) => x.title
    )
  ).toEqual(['Other', 'Spring']);
  expect(roomsFor([r, { ...r, trash: true }], 'spr', true)).toHaveLength(1);
});
it('routes only distinct configured mentions and rejects unknown staff', () => {
  const team = ['mai', 'lan'].map((id) => ({
    id,
    model: 'text',
    soul: '',
    memory: '',
    skills: '',
    project: '',
    identity: id,
    budget: 0,
  }));
  expect(mentions('@lan @mai @lan', team)).toEqual(['lan', 'mai']);
  expect(() => mentions('@unknown', team)).toThrow();
});
it('checks sources and references before submitting', () => {
  const pdf = new File(['test'], 'note.pdf');
  const clip = { media_id: 'id', mime: 'video/mp4' };
  expect(validFiles('text', [pdf], [])).toBe(true);
  expect(validFiles('image', [pdf], [])).toBe(false);
  expect(validFiles('edit', [], [])).toBe(false);
  expect(validFiles('extend', [], [clip])).toBe(true);
  expect(validFiles('video', [], [clip])).toBe(false);
  expect(
    modeFor({
      id: 'video',
      provider: 'muse-http',
      type: 'video',
      muse_operation: 'muse-http-video-extend',
      reference_upload_available: true,
      tenant_generation_available: true,
    })
  ).toBe('extend');
});
it('only sends thread identifiers to the tenant endpoint on opt-in', async () => {
  const prior = globalThis.fetch;
  const urls: string[] = [];
  try {
    globalThis.fetch = Object.assign(
      async (url: string) => {
        urls.push(url);
        return Response.json({ job_id: 'job' });
      },
      { preconnect: prior.preconnect }
    );
    const client = createAgentClient('http://localhost', 'fixture');
    await client.submit('m', 'text', { prompt: 'test' });
    await client.submit('m', 'text', { prompt: 'test' }, 'mai', false, 'abc');
    expect(urls).toEqual([
      'http://localhost/v1/tenant/models/m/text/generate',
      'http://localhost/v1/tenant/models/m/text/generate?employee=mai&conversation=abc',
    ]);
  } finally {
    globalThis.fetch = prior;
  }
});

it('lists models across providers by capability and only exposes supported attachments', async () => {
  const { chatModels, acceptsAttachments } = await import('../src/features/conversations/threads');
  const routes = ['text', 'image', 'video', 'voice'].map((type) => ({
    id: type,
    type,
    provider: 'other',
    tenant_generation_available: true,
    reference_upload_available: type === 'image',
  }));
  const models = chatModels([
    ...routes,
    { ...routes[0], id: 'other', provider: 'another' },
    { ...routes[0], id: 'disabled', tenant_generation_available: false },
  ]);
  expect(models.map(modeFor)).toEqual(['text', 'text', 'image', 'video', 'voice']);
  expect(models.map((m) => m.id)).not.toContain('disabled');
  expect(models.filter(acceptsAttachments).map((m) => m.id)).toEqual(['image']);
});

it('keeps management requests isolated and reports an invalid customer key', async () => {
  const prior = globalThis.fetch;
  const urls: string[] = [];
  try {
    globalThis.fetch = Object.assign(
      async (url: string, options: RequestInit) => {
        urls.push(url);
        const admin = url.includes('/management/');
        expect(new Headers(options.headers).get('Authorization')).toBe(
          admin ? 'Bearer admin' : 'Bearer bad'
        );
        expect(options.redirect).toBe('error');
        return new Response(null, { status: admin ? 204 : 401 });
      },
      { preconnect: prior.preconnect }
    );
    const signal = new AbortController().signal;
    await createAgentClient('http://localhost', 'admin', true).syncCatalog(signal);
    const tenant = createAgentClient('http://localhost', 'bad');
    await tenant.syncCatalog(signal);
    await expect(tenant.conversations(signal)).rejects.toMatchObject({ status: 401 });
    expect(urls).toEqual([
      'http://localhost/v0/management/tenants/workspace/open',
      'http://localhost/v1/tenant/conversations',
    ]);
  } finally {
    globalThis.fetch = prior;
  }
});
