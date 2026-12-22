import { GatewayClient, type GatewayEnv, type SocketLike } from './gateway/client';
import {
  normaliseHistory,
  normaliseSessionList,
  sessionSaysDone,
  turnLooksDone,
} from './gateway/events';
import { uploadTarget, uploadToWorkspace, normaliseFsReply, fsBodyAllowed } from './gateway/upload';
import { publicMuseText } from './museChoices';

export type Input = {
  cookie: string;
  proxy?: string;
  session: string;
  turn?: number;
  prompt: string;
  fresh: boolean;
  kind: 'image' | 'text' | 'video';
  files: { path: string; mime: string }[];
};

export function environment(input: Input): GatewayEnv {
  const origin = 'https://muse.ai';
  const proxy = input.proxy || undefined;
  return {
    fetch(path, init) {
      if (!path.startsWith('/api/')) throw Error();
      return fetch(origin + path, {
        ...init,
        redirect: 'error',
        headers: { ...init.headers, origin, cookie: input.cookie },
        proxy,
        signal: AbortSignal.timeout(30000),
      });
    },
    openSocket(url) {
      if (!url.startsWith('wss://hatch.metaaivm.com/v1/noise?')) throw Error();
      return new WebSocket(url, { headers: { origin }, proxy }) as unknown as SocketLike;
    },
    randomUUID: () => crypto.randomUUID(),
    randomBytes: (n) => crypto.getRandomValues(new Uint8Array(n)),
    now: Date.now,
    setTimeout,
    clearTimeout: (timer) => clearTimeout(timer as ReturnType<typeof setTimeout>),
  };
}

async function attachments(c: GatewayClient, input: Input) {
  const items = [];
  for (const [index, ref] of input.files.entries()) {
    const file = Bun.file(ref.path);
    const image = ref.mime.startsWith('image/');
    const extension =
      ({ 'text/plain': 'txt', 'text/markdown': 'md' } as Record<string, string>)[ref.mime] ||
      ref.mime.split('/')[1];
    const filename = 'ref-' + (index + 1) + '.' + extension;
    const data = new Uint8Array(await file.arrayBuffer());
    if (data.length <= 2097152) {
      items.push({
        type: image ? 'image' : 'file',
        filename,
        mime_type: ref.mime,
        data_base64: Buffer.from(data).toString('base64'),
      });
    } else {
      if (image) throw Error();
      const uid = crypto.randomUUID();
      const path = await uploadToWorkspace(
        {
          fs: async (op, body) => {
            if (!fsBodyAllowed(op, body)) throw Error();
            const r = await c.json('POST', '/fs/' + op, body, 120000);
            return normaliseFsReply(r.status, r.data);
          },
          toBase64: (bytes) => Buffer.from(bytes).toString('base64'),
        },
        data,
        uploadTarget(filename, index, uid.slice(0, 8), uid)
      );
      items.push({ type: 'file_ref', path, filename, mime_type: ref.mime });
    }
  }
  items.push({ type: 'text', text: input.prompt });
  if (Buffer.byteLength(JSON.stringify(items)) > 3900000) throw Error();
  return items;
}

async function download(
  c: GatewayClient,
  path: string,
  expected: number | null,
  target = 'output',
  limit = 100000000
) {
  if (
    !path.startsWith('/workspace/') ||
    path.startsWith('/workspace/user/files/') ||
    /[\\%?#]/.test(path) ||
    Array.from(path).some((ch) => ch.charCodeAt(0) < 32) ||
    path.split('/').some((p) => p === '..' || p === '.')
  )
    throw Error();
  const id = await c.startFile(path.split('/').map(encodeURIComponent).join('/'), limit);
  const h = await c.fileHead(id, 60000);
  if (h.status !== 200 || h.reset) throw Error();
  const writer = Bun.file(target).writer();
  let size = 0;
  try {
    for (;;) {
      const part = await c.takeFile(id, 1048576, 20000);
      size += part.data.length;
      if (part.reset || part.timedOut || size > limit) throw Error();
      writer.write(part.data);
      await writer.flush();
      if (part.done) break;
    }
  } finally {
    await writer.end();
  }
  if (!size || (h.length !== null && size !== h.length) || (expected && expected !== size))
    throw Error();
}

export async function run(
  input: Input,
  c = new GatewayClient(environment(input)),
  pause = () => Bun.sleep(5000)
) {
  let attempted = !input.fresh;
  try {
    await c.connect();
    const turn = input.turn || 1;
    const historyPath =
      '/chat/history?session_id=' + encodeURIComponent(input.session) + '&limit=200';
    if (input.fresh) {
      if (turn > 1) {
        const before = await c.json('GET', historyPath, null);
        const previous = normaliseHistory(before.data);
        if (
          before.status !== 200 ||
          before.reset ||
          !previous ||
          previous.turns.length !== turn - 1
        )
          throw Error();
      }
      const items = await attachments(c, input);
      attempted = true;
      const id = await c.sendChat(input.session, items, 'ai-gateway');
      const ack = await c.wait(id, 30000);
      c.forget(id);
      if (ack?.status && [400, 401, 403, 413, 429].includes(ack.status)) return { state: 'failed' };
      if (ack?.last?.session_id && ack.last.session_id !== input.session) throw Error();
    }
    let previous = '';
    for (;;) {
      if (!c.isOpen()) await c.connect();
      const r = await c.json('GET', historyPath, null);
      const history = r.status === 200 && !r.reset ? normaliseHistory(r.data) : null;
      if (history && history.turns.length > turn) throw Error();
      const t = history?.turns[turn - 1];
      if (t && t.user.prompt !== input.prompt && t.user.text !== input.prompt) throw Error();
      let done = t && turnLooksDone(t);
      let marker = '';
      if (t && !done && t.files.length && !t.assistant?.text && !t.status) {
        const list = await c.json('GET', '/api/session/list?limit=50', null);
        const st =
          list.status === 200 &&
          !list.reset &&
          normaliseSessionList(list.data)?.find((x) => x.id === input.session);
        if (st && sessionSaysDone(st, t, t.files.length)) {
          if (st.status !== 'completed') return { state: 'failed' };
          marker = JSON.stringify([st.updatedAtMs, t.files]);
          done = marker === previous;
        }
      }
      previous = marker;
      if (t && done) {
        if (t.status && t.status !== 'completed') return { state: 'failed' };
        if (input.kind === 'text') {
          const text = publicMuseText(t.assistant?.text || '');
          const files: string[] = [];
          if (input.turn) {
            for (const file of t.files) {
              const ext = file.path
                .toLowerCase()
                .match(/\.(?:txt|csv|md|pdf|json|png|jpg|jpeg|webp|mp4)$/)?.[0];
              if (!ext || files.length >= 7) continue;
              const limit = ext === '.mp4' ? 20000000 : 2097152;
              if (file.byteLen && file.byteLen > limit) continue;
              await download(c, file.path, file.byteLen, 'output-' + files.length, limit);
              files.push(ext);
            }
          }
          if ((!text || !t.assistant?.ready) && !files.length) throw Error();
          return files.length ? { state: 'completed', text, files } : { state: 'completed', text };
        }
        const ext = input.kind === 'image' ? /\.(png|jpe?g|webp)$/i : /\.mp4$/i;
        const file = t.files.find((f) => ext.test(f.path) || f.mime?.startsWith(input.kind + '/'));
        if (!file) return { state: 'no_media' };
        await download(c, file.path, file.byteLen);
        return { state: 'completed' };
      }
      await pause();
    }
  } catch {
    return { state: attempted ? 'unknown' : 'not_sent' };
  } finally {
    c.close();
  }
}

if (import.meta.main) {
  const input = JSON.parse(await Bun.stdin.text());
  console.log(JSON.stringify(await run(input)));
}
