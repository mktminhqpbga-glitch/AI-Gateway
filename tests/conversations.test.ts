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
