import { useEffect, useRef, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { useAuthStore } from '@/stores';
import { resolveTenantOrigin } from '@/features/tenant/tenantApi';
import { createAgentClient, readVideo, type AgentModel } from './agentApi';
import {
  extractReviewedScript,
  parsePlan,
  runPlan,
  videoSteps,
  WORKERS,
  type Step,
  type Worker,
} from './workflow';
import styles from './AgentPage.module.scss';

type Entry = {
  id: string;
  author: string;
  text: string;
  result?: string;
  status?: string;
  job?: string;
  media?: string;
};

type Selection = Partial<Record<Worker | 'video', string>>;
type Room = { id: string; name: string; entries: Entry[]; selection: Selection };
const newRoom = (name: string): Room => ({
  id: crypto.randomUUID(),
  name,
  entries: [],
  selection: {},
});
const errorMessage = (error: unknown) => (error instanceof Error ? error.message : String(error));

export function AgentPage() {
  const apiBase = useAuthStore((state) => state.apiBase);
  const managementKey = useAuthStore((state) => state.managementKey);
  // Remount on connection changes even if the user stays on this route.
  const [connection, setConnection] = useState({ apiBase, managementKey, generation: 0 });
  if (connection.apiBase !== apiBase || connection.managementKey !== managementKey) {
    setConnection({ apiBase, managementKey, generation: connection.generation + 1 });
    return null;
  }
  return (
    <AgentRooms
      key={connection.generation}
      origin={resolveTenantOrigin(apiBase, window.location.origin)}
    />
  );
}

function AgentRooms({ origin }: { origin: string }) {
  const { t } = useTranslation();
  const [rooms, setRooms] = useState<Room[]>([]);
  const [roomId, setRoomId] = useState('');
  const [name, setName] = useState('');
  const [keyInput, setKeyInput] = useState('');
  const [key, setKey] = useState('');
  const [models, setModels] = useState<AgentModel[]>([]);
  const [prompt, setPrompt] = useState('');
  const [video, setVideo] = useState<File>();
  const [references, setReferences] = useState<File[]>([]);
  const [mode, setMode] = useState<'team' | 'video'>('video');
  const [approvals, setApprovals] = useState<
    Record<
      string,
      {
        script: string;
        model: string;
        references: File[];
      }
    >
  >({});
  const [busy, setBusy] = useState(false);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState('');
  const activeRun = useRef<AbortController | null>(null);
  const modelRequest = useRef<AbortController | null>(null);
  const room = rooms.find((item) => item.id === roomId);
  const selection = room?.selection ?? {};
  const approval = approvals[roomId];
  const client = createAgentClient(origin, key);

  useEffect(
    () => () => {
      activeRun.current?.abort();
      modelRequest.current?.abort();
    },
    []
  );

  async function connect() {
    const secret = keyInput.trim();
    if (!secret || !origin) return;
    modelRequest.current?.abort();
    const request = new AbortController();
    modelRequest.current = request;
    setLoading(true);
    setError('');
    try {
      const next = await createAgentClient(origin, secret).models(request.signal);
      if (request.signal.aborted) return;
      setRooms([]);
      setRoomId('');
      setApprovals({});
      setPrompt('');
      setVideo(undefined);
      setReferences([]);
      setModels(next);
      setKey(secret);
      setKeyInput('');
      if (!next.length) setError(t('agent.noModels'));
    } catch (reason) {
      if (!request.signal.aborted) setError(errorMessage(reason));
    } finally {
      if (!request.signal.aborted) setLoading(false);
    }
  }

  function addRoom() {
    const next = newRoom(name.trim());
    if (!next.name) return;
    setRooms((items) => [...items, next]);
    setRoomId(next.id);
    setName('');
    setPrompt('');
    setVideo(undefined);
    setReferences([]);
  }

  function write(entry: Entry) {
    setRooms((items) =>
      items.map((item) => {
        if (item.id !== roomId) return item;
        const exists = item.entries.some((message) => message.id === entry.id);
        return {
          ...item,
          entries: exists
            ? item.entries.map((message) => (message.id === entry.id ? entry : message))
            : [...item.entries, entry],
        };
      })
    );
  }

  async function run(operation: (signal: AbortSignal) => Promise<void>) {
    if (activeRun.current) return;
    const controller = new AbortController();
    activeRun.current = controller;
    setBusy(true);
    setError('');
    try {
      await operation(controller.signal);
    } catch (reason) {
      if (!controller.signal.aborted) setError(errorMessage(reason));
    } finally {
      activeRun.current = null;
      setBusy(false);
    }
  }

  async function execute(
    entry: Entry,
    model: string,
    kind: 'text' | 'video',
    body: unknown,
    signal: AbortSignal
  ) {
    signal.throwIfAborted();
    write({ ...entry, status: 'submitting' });
    let jobId: string | undefined;
    let terminalStatus: string | undefined;
    try {
      jobId = await client.submit(model, kind, body);
      signal.throwIfAborted();
      const job = await client.wait(jobId, signal, (status) =>
        write({ ...entry, job: jobId, status })
      );
      terminalStatus = job.status;
      if (job.status !== 'completed') throw new Error(job.error || job.status);
      const result = job.output?.choices?.[0]?.message?.content;
      const media = job.output?.media_id;
      if (kind === 'text' ? !result?.trim() : !media) throw new Error(t('agent.noOutput'));
      write({ ...entry, job: jobId, status: 'completed', result, media });
      return result || '';
    } catch (reason) {
      if (signal.aborted) {
        write({ ...entry, job: jobId, status: 'stopped' });
        if (jobId) {
          try {
            await client.cancel(jobId);
            write({ ...entry, job: jobId, status: 'cancelled' });
          } catch {
            write({ ...entry, job: jobId, status: 'stopped', result: t('agent.cancelPending') });
          }
        }
      } else {
        const uncertain =
          terminalStatus === 'unknown' ||
          terminalStatus === 'settled_no_result' ||
          (!terminalStatus &&
            (Boolean(jobId) ||
              reason instanceof TypeError ||
              (reason instanceof DOMException && reason.name === 'TimeoutError')));
        const status = uncertain
          ? 'unknown'
          : terminalStatus === 'cancelled'
            ? 'cancelled'
            : 'failed';
        const result = uncertain
          ? `${errorMessage(reason)}. ${t('agent.checkJob')}`
          : errorMessage(reason);
        write({ ...entry, job: jobId, status, result });
      }
      throw reason;
    }
  }

  function send() {
    const brief = prompt.trim();
    if (!room || !brief || !key || busy || approval) return;
    const picked = WORKERS.filter((worker) => selection[worker]);
    const mentions = WORKERS.filter((worker) =>
      new RegExp(`(^|[^\\w@])@${worker}(?![\\w-])`, 'i').test(brief)
    );
    const direct = mentions.length > 0;
    const production = !direct && mode === 'video';
    if (
      !picked.length ||
      mentions.some((worker) => !selection[worker]) ||
      (production && (picked.length !== WORKERS.length || !selection.video || !video))
    ) {
      setError(t('agent.missingModels'));
      return;
    }
    if (
      video &&
      (!['video/mp4', 'video/webm'].includes(video.type) ||
        video.size > 14_000_000 ||
        !selection.Gemini ||
        (direct && !mentions.includes('Gemini')))
    ) {
      setError(t('agent.videoLimit'));
      return;
    }
    const videoModel = models.find((model) => model.id === selection.video);
    if (
      production &&
      references.length &&
      (!videoModel?.reference_upload_available ||
        references.length > 7 ||
        references.reduce((size, file) => size + file.size, 0) > 20_000_000 ||
        references.some((file) => !['image/png', 'image/jpeg', 'image/webp'].includes(file.type)))
    ) {
      setError(t('agent.referenceLimit'));
      return;
    }
    setPrompt('');
    setVideo(undefined);
    setReferences([]);
    write({
      id: crypto.randomUUID(),
      author: t('agent.you'),
      text: brief,
      result: [video?.name, ...(production ? references.map((file) => file.name) : [])]
        .filter(Boolean)
        .join(' · '),
    });
    const history = room.entries
      .slice(-10)
      .filter((entry) => !entry.status || entry.status === 'completed')
      .map((entry) => `${entry.author}: ${entry.text}\n${entry.result || ''}`)
      .join('\n')
      .slice(-16_000);
    void run(async (signal) => {
      const sample = video ? await readVideo(video) : undefined;
      const runId = crypto.randomUUID();
      const call = (step: Step, inputs: string[]) => {
        const task = `Reply in the language of the brief.\nBrief: ${brief}\nTask: ${step.task}\nEarlier conversation:\n${history}\nDependency results:\n${inputs.map((input) => input.slice(0, 20_000)).join('\n\n')}`;
        const content =
          sample && step.agent === 'Gemini'
            ? [
                { type: 'text', text: task },
                { type: 'video_url', video_url: { url: sample } },
              ]
            : task;
        return execute(
          {
            id: `${runId}-${step.id}`,
            author: `${step.agent} · ${selection[step.agent]}`,
            text: step.task,
          },
          selection[step.agent]!,
          'text',
          { messages: [{ role: 'user', content }] },
          signal
        );
      };
      let steps: Step[];
      if (direct) {
        steps = mentions.map((agent) => ({ id: agent, agent, task: brief, after: [] }));
      } else if (production) {
        steps = videoSteps;
      } else {
        const coordinator = selection.GPT || selection[picked[0]]!;
        const result = await execute(
          {
            id: `${runId}-plan`,
            author: `${t('agent.coordinator')} · ${coordinator}`,
            text: t('agent.planTask'),
          },
          coordinator,
          'text',
          {
            messages: [
              {
                role: 'user',
                content: `Plan this brief for the configured team: ${picked.join(', ')}. Return only a JSON array of 1–6 objects with agent, task and after (array of 1-based indexes of earlier steps). Independent tasks have after: [].${sample ? 'Assign video analysis to Gemini.' : ''} Never schedule media generation.\nBrief: ${brief}\nConversation: ${history}`,
              },
            ],
          },
          signal
        );
        steps = parsePlan(result, picked);
        if (sample && !steps.some((step) => step.agent === 'Gemini')) {
          throw new Error(t('agent.videoLimit'));
        }
      }
      for (const step of steps) {
        write({
          id: `${runId}-${step.id}`,
          author: `${step.agent} · ${selection[step.agent]}`,
          text: step.task,
          status: 'waiting',
        });
      }
      const results = await runPlan(steps, signal, call, (step) =>
        write({
          id: `${runId}-${step.id}`,
          author: `${step.agent} · ${selection[step.agent]}`,
          text: step.task,
          status: 'skipped',
        })
      );
      const review = results[2];
      if (production && review !== undefined && !signal.aborted) {
        const script = extractReviewedScript(review);
        if (!script) throw new Error(t('agent.noOutput'));
        setApprovals((items) => ({
          ...items,
          [roomId]: { script, model: selection.video!, references },
        }));
      }
    });
  }

  function clearApproval() {
    setApprovals(({ [roomId]: removed, ...rest }) => {
      void removed;
      return rest;
    });
  }

  function approve() {
    if (!approval?.script.trim() || busy) return;
    if (new TextEncoder().encode(approval.script.trim()).byteLength > 16_000) {
      setError(t('agent.scriptLimit'));
      return;
    }
    clearApproval();
    void run(async (signal) => {
      const entry = {
        id: crypto.randomUUID(),
        author: approval.model,
        text: approval.script.trim(),
      };
      write({ ...entry, status: 'waiting' });
      let ids: string[];
      try {
        ids = [];
        for (const file of approval.references) ids.push(await client.upload(file, signal));
      } catch (reason) {
        write({
          ...entry,
          status: signal.aborted ? 'stopped' : 'failed',
          result: errorMessage(reason),
        });
        throw reason;
      }
      await execute(
        entry,
        approval.model,
        'video',
        { prompt: entry.text, ...(ids.length ? { references: ids } : {}) },
        signal
      );
    });
  }

  return (
    <section className={styles.page}>
      <header>
        <h1>AI Agent</h1>
        <p>{t('agent.description')}</p>
      </header>
      <div className={styles.toolbar}>
        <label>
          {t('agent.key')}
          <input
            type="password"
            autoComplete="off"
            value={keyInput}
            disabled={busy}
            onChange={(event) => setKeyInput(event.target.value)}
          />
        </label>
        <button
          className="btn btn-secondary"
          disabled={!keyInput.trim() || busy || loading}
          onClick={() => void connect()}
        >
          {t(key ? 'agent.changeKey' : 'agent.connect')}
        </button>
        {key && <span>{t('agent.modelCount', { total: models.length })}</span>}
      </div>
      {error && (
        <p role="alert" className={styles.error}>
          {error}
        </p>
      )}
      {key && (
        <div className={styles.layout}>
          <aside className={styles.panel}>
            <form
              className={styles.stack}
              onSubmit={(event) => {
                event.preventDefault();
                addRoom();
              }}
            >
              <label>
                {t('agent.roomName')}
                <input
                  value={name}
                  maxLength={80}
                  onChange={(event) => setName(event.target.value)}
                />
              </label>
              <button className="btn btn-secondary" disabled={!name.trim() || busy || loading}>
                {t('agent.createRoom')}
              </button>
            </form>
            <nav aria-label={t('agent.rooms')} className={styles.stack}>
              {rooms.map((item) => (
                <button
                  key={item.id}
                  type="button"
                  className="btn btn-secondary"
                  aria-pressed={roomId === item.id}
                  disabled={busy || loading}
                  onClick={() => {
                    setRoomId(item.id);
                    setPrompt('');
                    setVideo(undefined);
                    setReferences([]);
                  }}
                >
                  {item.name}
                </button>
              ))}
            </nav>
            {room && (
              <div className={styles.stack}>
                {([...WORKERS, 'video'] as const).map((worker) => (
                  <label key={worker}>
                    {worker === 'video' ? t('agent.videoModel') : worker}
                    <select
                      aria-label={worker === 'video' ? t('agent.videoModel') : worker}
                      value={selection[worker] || ''}
                      disabled={busy || Boolean(approval)}
                      onChange={(event) =>
                        setRooms((items) =>
                          items.map((item) =>
                            item.id === roomId
                              ? {
                                  ...item,
                                  selection: { ...item.selection, [worker]: event.target.value },
                                }
                              : item
                          )
                        )
                      }
                    >
                      <option value="">{t('agent.chooseModel')}</option>
                      {models
                        .filter((model) => model.type === (worker === 'video' ? 'video' : 'text'))
                        .map((model) => (
                          <option key={model.id} value={model.id}>
                            {model.id} · {model.provider}
                          </option>
                        ))}
                    </select>
                  </label>
                ))}
              </div>
            )}
          </aside>
          {room ? (
            <section className={styles.panel}>
              <div className={styles.toolbar}>
                <h2>{room.name}</h2>
                {busy && (
                  <button className="btn btn-secondary" onClick={() => activeRun.current?.abort()}>
                    {t('agent.stop')}
                  </button>
                )}
              </div>
              <div className={styles.transcript} role="log" aria-label={t('agent.transcript')}>
                {room.entries.map((entry) => (
                  <article className={styles.message} key={entry.id}>
                    <header>
                      <strong>{entry.author}</strong>
                      {entry.status && (
                        <span>
                          {t(`agent.status.${entry.status}`, { defaultValue: entry.status })}
                        </span>
                      )}
                    </header>
                    <p>{entry.text}</p>
                    {entry.result && <p>{entry.result}</p>}
                    {entry.job && (
                      <small>
                        {t('agent.job')} {entry.job}
                      </small>
                    )}
                    {entry.media && (
                      <button
                        className="btn btn-secondary"
                        onClick={() =>
                          void client
                            .download(entry.media!)
                            .catch((reason) => setError(errorMessage(reason)))
                        }
                      >
                        {t('agent.download')}
                      </button>
                    )}
                  </article>
                ))}
              </div>
              {approval ? (
                <div className={styles.stack}>
                  <label>
                    {t('agent.approval')}
                    <textarea
                      rows={8}
                      value={approval.script}
                      onChange={(event) =>
                        setApprovals((items) => ({
                          ...items,
                          [roomId]: { ...approval, script: event.target.value },
                        }))
                      }
                    />
                  </label>
                  <div className={styles.toolbar}>
                    <button
                      className="btn btn-primary"
                      disabled={busy || loading || !approval.script.trim()}
                      onClick={approve}
                    >
                      {t('agent.approve')}
                    </button>
                    <button className="btn btn-secondary" disabled={busy} onClick={clearApproval}>
                      {t('agent.dismiss')}
                    </button>
                  </div>
                </div>
              ) : (
                <form
                  key={room.id}
                  className={styles.stack}
                  onSubmit={(event) => {
                    event.preventDefault();
                    send();
                  }}
                >
                  <label>
                    {t('agent.workflow')}
                    <select
                      value={mode}
                      disabled={busy}
                      onChange={(event) => {
                        setMode(event.target.value === 'video' ? 'video' : 'team');
                        setReferences([]);
                      }}
                    >
                      <option value="video">{t('agent.videoWorkflow')}</option>
                      <option value="team">{t('agent.teamWorkflow')}</option>
                    </select>
                  </label>
                  <label>
                    {t('agent.message')}
                    <textarea
                      rows={4}
                      maxLength={12_000}
                      value={prompt}
                      placeholder={t('agent.mention')}
                      disabled={busy || loading}
                      onChange={(event) => setPrompt(event.target.value)}
                    />
                  </label>
                  <div className={styles.toolbar}>
                    <label>
                      {t('agent.sample')}
                      <input
                        type="file"
                        accept="video/mp4,video/webm"
                        disabled={busy}
                        onChange={(event) => {
                          setVideo(event.target.files?.[0]);
                          event.target.value = '';
                        }}
                      />
                      {video?.name}
                    </label>
                    {mode === 'video' && (
                      <label>
                        {t('agent.references')}
                        <input
                          type="file"
                          multiple
                          accept="image/png,image/jpeg,image/webp"
                          disabled={busy}
                          onChange={(event) => {
                            setReferences(Array.from(event.target.files || []));
                            event.target.value = '';
                          }}
                        />
                        {references.map((file) => file.name).join(', ')}
                      </label>
                    )}
                  </div>
                  {(video || references.length > 0) && (
                    <button
                      type="button"
                      className="btn btn-secondary"
                      disabled={busy}
                      onClick={() => {
                        setVideo(undefined);
                        setReferences([]);
                      }}
                    >
                      {t('agent.clearAttachments')}
                    </button>
                  )}
                  <button className="btn btn-primary" disabled={busy || loading || !prompt.trim()}>
                    {t('agent.send')}
                  </button>
                </form>
              )}
            </section>
          ) : (
            <div className={styles.panel}>{t('agent.empty')}</div>
          )}
        </div>
      )}
    </section>
  );
}
