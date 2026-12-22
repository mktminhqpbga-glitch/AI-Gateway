import { randomBytes, randomUUID } from "node:crypto";
import { describe, expect, it } from "bun:test";
import { GatewayClient, MAX_FRAME_PAYLOAD, type GatewayEnv, type SocketLike } from "./worker/gateway/client";
import { normaliseEvent, normaliseHistory, turnLooksDone, workspacePath } from "./worker/gateway/events";
import { responderHandshake, type Transport } from "./worker/gateway/noise";
import { bytes, concat, decodeFields, fieldBytes, fieldString, fieldVarint, num, str } from "./worker/gateway/proto";

// A fake Muse gateway speaking Noise XX + the framed request protocol, over an in-memory socket (Build 2.0 P3a).

type Handler = (req: { method: string; path: string; body: unknown }, reply: (frames: { status?: number; headers?: [string, string][]; data?: Uint8Array; end?: boolean }[]) => void) => void;

function fakeGateway(opts: { handler: Handler; challenge?: boolean; tokenStatus?: number; vmStates?: string[]; calls?: { url: string; body?: string }[]; socketFails?: number; socketHangs?: number; socketSilent?: number; wakeNeverAnswers?: boolean }) {
  let server!: { onClient: (m: Uint8Array) => void };
  const states = opts.vmStates ? [...opts.vmStates] : null;
  /** The first `socketFails` sockets end in an error instead of opening: the machine behind them is not up yet. */
  let socketFails = opts.socketFails ?? 0;
  /** The first `socketHangs` sockets neither open nor fail; the first `socketSilent` open and never answer the handshake. */
  let socketHangs = opts.socketHangs ?? 0;
  let socketSilent = opts.socketSilent ?? 0;
  const env: GatewayEnv = {
    fetch: async (url, init) => {
      opts.calls?.push({ url, body: init?.body });
      if (url.startsWith("/api/session")) {
        const vm_state = states ? (states.length > 1 ? states.shift()! : states[0]) : "live";
        return { ok: true, status: 200, json: async () => ({ endpoint_url: "https://vm-123.metaaivm.com", vm_id: "vm-123", vm_state }) };
      }
      if (url === "/api/hatch/vm/wake") return opts.wakeNeverAnswers ? new Promise<never>(() => undefined) : { ok: true, status: 200, json: async () => ({}) };
      if (url.startsWith("/api/hatch/token")) return { ok: (opts.tokenStatus ?? 200) === 200, status: opts.tokenStatus ?? 200, json: async () => ({ token: "SECRET-TOKEN" }) };
      return { ok: false, status: 404, json: async () => ({}) };
    },
    openSocket: (url) => {
      expect(url).toContain("wss://hatch.metaaivm.com/v1/noise?");
      opts.calls?.push({ url: "socket" });
      if (socketFails > 0) {
        socketFails--;
        const dead: SocketLike = { binaryType: "", readyState: 3, send: () => undefined, close: () => undefined, onopen: null, onerror: null, onclose: null, onmessage: null };
        setTimeout(() => dead.onerror?.(), 0);
        return dead;
      }
      if (socketHangs > 0 || socketSilent > 0) {
        const quiet: SocketLike = { binaryType: "", readyState: 1, send: () => undefined, close: () => void (quiet.readyState = 3), onopen: null, onerror: null, onclose: null, onmessage: null };
        if (socketHangs > 0) socketHangs--;
        else {
          socketSilent--;
          setTimeout(() => quiet.onopen?.(), 0);
        }
        return quiet;
      }
      const sock: SocketLike = {
        binaryType: "",
        readyState: 1,
        send: (d) => server.onClient(d),
        close: () => {
          sock.readyState = 3;
        },
        onopen: null,
        onerror: null,
        onclose: null,
        onmessage: null,
      };
      const toClient = (m: Uint8Array) => setTimeout(() => sock.onmessage?.({ data: m }), 0);
      const inbox: Uint8Array[] = [];
      let waiter: ((m: Uint8Array) => void) | null = null;
      let tx: Transport | null = null;
      const receive = () => new Promise<Uint8Array>((res) => (inbox.length ? res(inbox.shift()!) : (waiter = res)));
      server = {
        onClient: (m) => {
          if (waiter) {
            const w = waiter;
            waiter = null;
            w(m);
          } else inbox.push(m);
        },
      };
      const serve = async (m: Uint8Array) => {
            const pt = await tx!.recv.decrypt(new Uint8Array(0), m);
            const f = decodeFields(pt);
            const outer = decodeFields(bytes(f, 4)!);
            const inner = decodeFields(bytes(outer, 2)!);
            const sid = num(inner, 1);
            const app = decodeFields(bytes(inner, 2)!);
            const bodyB = bytes(app, 4);
            const req = { method: str(app, 1), path: str(app, 2), body: bodyB ? JSON.parse(new TextDecoder().decode(bodyB)) : null };
            opts.handler(req, (frames) => {
              void (async () => {
                for (const fr of frames) {
                  let frame: Uint8Array;
                  if (fr.status !== undefined) {
                    let head = fieldVarint(1, fr.status);
                    for (const [k, v] of fr.headers ?? []) head = concat(head, fieldBytes(2, concat(fieldString(1, k), fieldString(2, v))));
                    if (fr.data) head = concat(head, fieldBytes(3, fr.data));
                    if (fr.end) head = concat(head, fieldVarint(4, 1));
                    frame = concat(fieldVarint(1, sid), fieldBytes(3, head));
                  } else {
                    let b = fr.data ? fieldBytes(1, fr.data) : new Uint8Array(0);
                    if (fr.end) b = concat(b, fieldVarint(2, 1));
                    frame = concat(fieldVarint(1, sid), fieldBytes(4, b));
                  }
                  const whole = fieldBytes(1, frame);
                  const total = Math.max(1, Math.ceil(whole.length / MAX_FRAME_PAYLOAD));
                  for (let i = 0; i < total; i++) {
                    const part = whole.subarray(i * MAX_FRAME_PAYLOAD, (i + 1) * MAX_FRAME_PAYLOAD);
                    toClient(await tx!.send.encrypt(new Uint8Array(0), concat(fieldVarint(1, 7), fieldVarint(2, i), fieldVarint(3, total), fieldBytes(4, part))));
                  }
                }
              })();
            });
      };
      setTimeout(() => sock.onopen?.(), 0);
      void (async () => {
        const payload2 = opts.challenge ? concat(fieldVarint(1, 1), fieldVarint(2, 1), fieldBytes(3, randomBytes(32))) : fieldVarint(1, 0);
        const r = await responderHandshake({ receive, send: toClient, payload2 });
        tx = r.transport;
        // Transport messages strictly in order (nonces), like a real socket.
        for (;;) await serve(await receive());
      })();
      return sock;
    },
    randomUUID: () => randomUUID(),
    randomBytes: (n) => new Uint8Array(randomBytes(n)),
    now: () => Date.now(),
    setTimeout: (fn, ms) => setTimeout(fn, ms),
    clearTimeout: (t) => clearTimeout(t as NodeJS.Timeout),
  };
  return env;
}

describe("Build 2.0 P3a — gateway client (Noise XX over WebCrypto, framed requests)", () => {
  it("connects, sends a JSON request, reassembles a reply larger than one frame", async () => {
    const big = "x".repeat(MAX_FRAME_PAYLOAD * 2 + 123);
    const env = fakeGateway({
      handler: (req, reply) => {
        if (req.path.startsWith("/chat/history")) reply([{ status: 200, headers: [["content-type", "application/json"]], data: new TextEncoder().encode(JSON.stringify({ result: { chat_events: [], big } })), end: true }]);
      },
    });
    const c = new GatewayClient(env);
    await c.connect();
    expect(c.isOpen()).toBe(true);
    const r = await c.json("GET", "/chat/history?session_id=x", null, 5_000);
    expect(r.status).toBe(200);
    expect((r.data as { result: { big: string } }).result.big).toHaveLength(big.length);
    expect(c.errors).toEqual([]);
  });

  it("streams NDJSON events (subscribe) and the final ack record of /chat/stream", async () => {
    const env = fakeGateway({
      handler: (req, reply) => {
        const enc = (o: unknown) => new TextEncoder().encode(`${JSON.stringify(o)}\n`);
        if (req.path === "/chat/stream") reply([{ status: 200, data: enc({ event: "message.user", payload: { session_id: (req.body as { session_id: string }).session_id } }) }, { data: new TextEncoder().encode(JSON.stringify({ session_id: (req.body as { session_id: string }).session_id, is_thread: true, ok: true })), end: true }]);
      },
    });
    const c = new GatewayClient(env);
    await c.connect();
    const sid = randomUUID();
    const id = await c.sendChat(sid, [{ type: "text", text: "hi" }], "test");
    const st = await c.wait(id, 5_000);
    expect(st?.done).toBe(true);
    expect(c.streamInfo(id)?.last).toMatchObject({ session_id: sid, is_thread: true });
    const d = c.drain(0);
    expect(d.events.map((e) => normaliseEvent(e).kind)).toEqual(["user", "other"]);
  });

  it("a server challenge or a refused token is a connect failure that never exposes the token", async () => {
    const c1 = new GatewayClient(fakeGateway({ handler: () => undefined, challenge: true }));
    await expect(c1.connect()).rejects.toMatchObject({ reason: "connect_failed", detail: { step: "challenge" } });
    const c2 = new GatewayClient(fakeGateway({ handler: () => undefined, tokenStatus: 401 }));
    const err = await c2.connect().catch((e) => e);
    expect(err).toMatchObject({ reason: "connect_failed", detail: { step: "token", status: 401 } });
    expect(String(err.message) + JSON.stringify(err)).not.toContain("SECRET-TOKEN");
  });

  it("a file larger than the limit is cut (never buffered past the cap)", async () => {
    const env = fakeGateway({
      handler: (req, reply) => {
        if (req.path.startsWith("/fs/raw")) reply([{ status: 200, headers: [["content-type", "video/mp4"]], data: new Uint8Array(5_000) }, { data: new Uint8Array(5_000), end: true }]);
      },
    });
    const c = new GatewayClient(env);
    await c.connect();
    const ok = await c.fetchFile("/workspace/a.mp4", 5_000, 20_000);
    expect(ok).toMatchObject({ status: 200, contentType: "video/mp4" });
    expect(ok.data.length).toBe(10_000);
    const cut = await c.fetchFile("/workspace/a.mp4", 5_000, 6_000);
    expect(cut.reset).toMatchObject({ reason: "too large" });
  });

  it("a streamed download hands out pieces of at most `max` bytes; taken bytes leave the client; the cap still cuts", async () => {
    const env = fakeGateway({
      handler: (req, reply) => {
        if (req.path.startsWith("/fs/raw")) reply([{ status: 200, headers: [["content-type", "video/mp4"], ["content-length", "10000"]], data: new Uint8Array(5_000).fill(1) }, { data: new Uint8Array(5_000).fill(2), end: true }]);
      },
    });
    const c = new GatewayClient(env);
    await c.connect();
    const id = await c.startFile("/workspace/a.mp4", 20_000);
    expect(await c.fileHead(id, 5_000)).toMatchObject({ status: 200, contentType: "video/mp4", length: 10_000, reset: null });
    const pieces: Uint8Array[] = [];
    for (let i = 0; i < 20; i++) {
      const r = await c.takeFile(id, 3_000, 5_000);
      if (r.data.length) pieces.push(r.data);
      if (r.done) break;
    }
    expect(pieces.every((p) => p.length <= 3_000)).toBe(true);
    const all = Buffer.concat(pieces);
    expect(all.length).toBe(10_000);
    expect(all[4_999]).toBe(1);
    expect(all[5_000]).toBe(2);
    const cutId = await c.startFile("/workspace/a.mp4", 6_000);
    await c.fileHead(cutId, 5_000);
    let last = await c.takeFile(cutId, 100_000, 5_000);
    while (!last.done) last = await c.takeFile(cutId, 100_000, 5_000);
    expect(last.reset).toMatchObject({ reason: "too large" });
  });
});

describe("Build 2.0 — gateway data normalisation", () => {
  it("history → turns with the final text, readiness and files of each turn; user attachments are not outputs", () => {
    const h = normaliseHistory({
      result: {
        chat_events: [
          { event_name: "message.user", display_text: "Câu 1", attachments: [{ path: "/workspace/in.csv" }] },
          { event_name: "message.assistant", display_text: "Phần 1", display_text_ready: true, display_text_updated_at_ms: 10, payload: { status: "completed", metadata: { message_kind: "message" } } },
          { event_name: "message.assistant", display_text: "Phần 2", display_text_ready: true, display_text_updated_at_ms: 20, payload: { status: "completed", metadata: { message_kind: "message" } }, presentation: { files: [{ path: "sandbox:///workspace/out/a.csv", mime: "text/csv", byte_len: 12 }] } },
          { event_name: "message.user", display_text: "Câu 2" },
          { event_name: "message.assistant", display_text: "", display_text_ready: false },
        ],
      },
    })!;
    expect(h.userMsgs).toBe(2);
    expect(h.turns[0].assistant).toEqual({ text: "Phần 1\n\nPhần 2", ready: true, final: true, updatedAtMs: 20 });
    expect(h.turns[0].files).toEqual([{ path: "/workspace/out/a.csv", mime: "text/csv", byteLen: 12, name: null }]);
    expect(turnLooksDone(h.turns[0])).toBe(true);
    expect(turnLooksDone(h.turns[1])).toBe(false);
    expect(normaliseHistory({ unexpected: true })).toBeNull();
    expect(workspacePath("https://x/fs/raw/workspace/b.png?sig=1")).toBe("/workspace/b.png");
  });

  it("live 01/11 long answer: a commentary preamble and the first streamed words are 'ready' but not done; the completed answer is, without the preamble", () => {
    const user = { event_name: "message.user", display_text: "Mã kiểm tra: C1. Viết bài 1200 từ" };
    const commentary = (text: string, ready: boolean, status?: string) => ({ event_name: "message.assistant", display_text: text, display_text_ready: ready, display_text_updated_at_ms: 100, payload: { ...(status ? { status } : {}), metadata: { message_kind: "commentary", public_commentary: true } } });
    const answer = (text: string, status?: string) => ({ event_name: "message.assistant", display_text: text, display_text_ready: true, display_text_updated_at_ms: 200, payload: { ...(status ? { status } : {}), metadata: { message_kind: "message" } } });
    const at = (...ev: unknown[]) => normaliseHistory({ result: { chat_events: [user, ...ev] } })!.turns[0];
    // Snapshots in the order the capture saw them (every 1.5 s).
    expect(turnLooksDone(at(commentary("", false)))).toBe(false);
    const pre = at(commentary("Mình sẽ viết bài khoảng 1200 từ…", true, "completed"));
    expect(pre.assistant).toMatchObject({ text: "Mình sẽ viết bài khoảng 1200 từ…", final: false });
    expect(turnLooksDone(pre)).toBe(false);
    const streaming = at(commentary("Mình sẽ viết bài khoảng 1200 từ…", true, "completed"), answer("Lịch s"));
    expect(streaming.assistant).toMatchObject({ text: "Lịch s", ready: true, final: false });
    expect(turnLooksDone(streaming)).toBe(false);
    const done = at(commentary("Mình sẽ viết bài khoảng 1200 từ…", true, "completed"), answer("Lịch sử …\ncode=C1", "completed"));
    expect(done.assistant).toEqual({ text: "Lịch sử …\ncode=C1", ready: true, final: true, updatedAtMs: 200 });
    expect(turnLooksDone(done)).toBe(true);
    // A second answer message still streaming after a finished one keeps the turn open.
    expect(turnLooksDone(at(answer("Phần 1", "completed"), answer("Phần")))).toBe(false);
  });
});

import { run, type Input } from "./worker/run";
describe("AI Gateway direct jobs", () => {
 for (const fresh of [true, false]) {
  it(fresh ? "sends once and waits for final text" : "restores a session without resending", async () => {
   const input: Input = {session: randomUUID(), prompt:"hello", cookie:"fixture", kind:"text", fresh, files:[]};
   let sends=0, reads=0;
   const env = fakeGateway({handler(req,reply) {
    if (req.path === "/chat/stream") {
      sends++;
      reply([{status:200,data:new TextEncoder().encode(JSON.stringify({session_id:input.session,ok:true})),end:true}]);
      return;
    }
    if (!req.path.startsWith("/chat/history?")) throw Error();
    reads++;
    const chat_events=[{event:"message.user",display_text:"hello"},{event:"message.assistant",display_text_ready:true,display_text:reads>1?"done":"partial",status:reads>1?"completed":"running"}];
    reply([{status:200,data:new TextEncoder().encode(JSON.stringify({result:{chat_events}})),end:true}]);
   }});
   const result=await run(input,new GatewayClient(env),async()=>{if (reads>2) throw Error()});
   expect(result).toEqual({state:"completed",text:"done"});
   expect(sends).toBe(fresh ? 1 : 0);
   expect(reads).toBe(2);
  });
 }
});

describe("Muse conversation turns",()=>{
 for(const fresh of [true,false]){
  it(fresh?"preflights and sends once":"recovers the second identical prompt read-only",async()=>{
    const input:Input={session:randomUUID(),turn:2,prompt:"same",kind:"text",fresh,cookie:"fixture",files:[]};
    let reads=0,sends=0;
    const env=fakeGateway({handler(req,reply){
      if(req.path==="/chat/stream"){
        sends++;
        reply([{status:200,data:new TextEncoder().encode(JSON.stringify({session_id:input.session,ok:true})),end:true}]);
        return;
      }
      reads++;
      const pair=(answer:string)=>[{event:"message.user",display_text:"same"},{event:"message.assistant",display_text_ready:true,status:"completed",display_text:answer}];
      const chat_events=[...pair("old"),...(reads>2?pair("current"):[])];
      reply([{status:200,data:new TextEncoder().encode(JSON.stringify({result:{chat_events}})),end:true}])
    }});
    expect(await run(input,new GatewayClient(env),async()=>{if(reads>3)throw Error()})).toEqual({state:"completed",text:"current"});
    expect(sends).toBe(fresh?1:0);
  })
 }
});

it("does not dispatch into a conversation whose remote history diverged",async()=>{
  let sent = 0;
  const env=fakeGateway({handler(req,reply){
    if(req.path==="/chat/stream")sent++;
    reply([{status:200,data:new TextEncoder().encode(JSON.stringify({result:{chat_events:[]}})),end:true}]);
  }});
  const result = await run({session:randomUUID(),turn:2,prompt:"follow-up",kind:"text",fresh:true,cookie:"fixture",files:[]},new GatewayClient(env));
  expect(result.state).toBe("not_sent");
  expect(sent).toBe(0);
});
