import { Studio } from './Studio';
import { useEffect, useMemo, useRef, useState } from 'react';
import { useTranslation } from 'react-i18next';
import {
  IconBot,
  IconChevronDown,
  IconChevronUp,
  IconDownload,
  IconKey,
  IconPlus,
  IconSlidersHorizontal,
  IconUpload,
  IconX,
} from '@/components/ui/icons';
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

function AgentMessage({ entry, download }: { entry: Entry; download: (media: string) => void }) {
  const { t } = useTranslation();
  const outgoing = entry.status === undefined;
  const [speaker, model] = entry.author.split(' · ', 2);
  const hasReply = Boolean(entry.result || entry.media);

  return (
    <article className={outgoing ? styles.outgoing : styles.incoming}>
      {!outgoing && (
        <div className={styles.avatar} data-agent={speaker} aria-hidden="true">
          {WORKERS.some((worker) => worker === speaker) ? speaker.charAt(0) : <IconBot size={17} />}
        </div>
      )}
      <div className={styles.message}>
        <header className={styles.messageHeader}>
          <strong>{speaker}</strong>
          {model && (
            <span className={styles.modelName} title={model}>
              {model}
            </span>
          )}
          {entry.status && (
            <span className={styles.status} data-status={entry.status}>
              {t('agent.status.' + entry.status, { defaultValue: entry.status })}
            </span>
          )}
        </header>
        <div className={styles.bubble}>
          {(outgoing || !hasReply) && <p>{entry.text}</p>}
          {entry.result && (outgoing ? <small>{entry.result}</small> : <p>{entry.result}</p>)}
          {entry.media && (
            <button className={styles.secondaryButton} onClick={() => download(entry.media!)}>
              <IconDownload size={16} /> {t('agent.download')}
            </button>
          )}
        </div>
        {!outgoing && (hasReply || entry.job) && (
          <details className={styles.task}>
            <summary>
              {t('agent.taskDetails')} <IconChevronDown size={13} />
            </summary>
            {hasReply && <p>{entry.text}</p>}
            {entry.job && (
              <small>
                {t('agent.job')} {entry.job}
              </small>
            )}
          </details>
        )}
      </div>
    </article>
  );
}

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
  const [session, setSession] = useState(0);
  const [models, setModels] = useState<AgentModel[]>([]);
  const [prompt, setPrompt] = useState('');
  const [video, setVideo] = useState<File>();
  const [references, setReferences] = useState<File[]>([]);
  const [mode, setMode] = useState<'team' | 'video'>('team');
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
  const transcript = useRef<HTMLDivElement>(null);
  const followTranscript = useRef(true);
  const modelSettings = useRef<HTMLDetailsElement>(null);
  const composerInput = useRef<HTMLTextAreaElement>(null);
  const room = rooms.find((item) => item.id === roomId);
  const selection = room?.selection ?? {};
  const approval = approvals[roomId];
  const client = useMemo(() => createAgentClient(origin, key), [origin, key]);

  useEffect(() => {
    if (followTranscript.current && transcript.current) {
      transcript.current.scrollTop = transcript.current.scrollHeight;
    }
  }, [room?.id, room?.entries]);

  useEffect(() => {
    const panel = transcript.current;
    if (!panel) return;
    const observer = new ResizeObserver(() => {
      if (followTranscript.current) panel.scrollTop = panel.scrollHeight;
    });
    observer.observe(panel);
    return () => observer.disconnect();
  }, [room?.id]);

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
      setSession((previous) => previous + 1);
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
    setName('');
    selectRoom(next.id);
  }

  function selectRoom(id: string) {
    if (id === roomId) return;
    followTranscript.current = true;
    setRoomId(id);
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
    if (!room || !brief || !key || busy || loading || approval || activeRun.current) return;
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
    followTranscript.current = true;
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

  const connectForm = (
    <form
      className={styles.connectForm}
      onSubmit={(event) => {
        event.preventDefault();
        void connect();
      }}
    >
      <label>
        {t('agent.key')}
        <input
          type="password"
          autoComplete="off"
          value={keyInput}
          disabled={busy || loading}
          onChange={(event) => setKeyInput(event.target.value)}
        />
      </label>
      <button className={styles.primaryButton} disabled={!keyInput.trim() || busy || loading}>
        {t(key ? 'agent.changeKey' : 'agent.connect')}
      </button>
    </form>
  );

  return (
    <section className={styles.page}>
      <header className={styles.pageHeader}>
        <div className={styles.pageIcon}>
          <IconBot size={26} />
        </div>
        <div>
          <h1>AI Agent</h1>
          <p>{t('agent.description')}</p>
        </div>
      </header>
      {key && <Studio key={session} client={client} models={models} />}
      <div className={key ? styles.workspace : styles.welcome}>
        {!key ? (
          <div className={styles.emptyState}>
            <div className={styles.emptyIcon}>
              <IconKey size={28} />
            </div>
            <h2>{t('agent.connect')}</h2>
            {connectForm}
            {error && (
              <p role="alert" className={styles.error}>
                {error}
              </p>
            )}
          </div>
        ) : (
          <>
            <aside className={styles.sidebar}>
              <div className={styles.sidebarTop}>
                <h2>{t('agent.rooms')}</h2>
                <form
                  className={styles.roomForm}
                  onSubmit={(event) => {
                    event.preventDefault();
                    addRoom();
                  }}
                >
                  <input
                    aria-label={t('agent.roomName')}
                    placeholder={t('agent.roomName')}
                    value={name}
                    maxLength={80}
                    disabled={busy || loading}
                    onChange={(event) => setName(event.target.value)}
                  />
                  <button
                    className={styles.addRoom}
                    aria-label={t('agent.createRoom')}
                    title={t('agent.createRoom')}
                    disabled={!name.trim() || busy || loading}
                  >
                    <IconPlus size={19} />
                  </button>
                </form>
              </div>
              <nav aria-label={t('agent.rooms')} className={styles.roomList}>
                {rooms.map((item) => (
                  <button
                    key={item.id}
                    type="button"
                    className={styles.roomButton}
                    aria-pressed={roomId === item.id}
                    disabled={busy || loading}
                    onClick={() => selectRoom(item.id)}
                  >
                    <span className={styles.roomIcon} aria-hidden="true">
                      <IconBot size={15} />
                    </span>
                    <span className={styles.roomName}>{item.name}</span>
                  </button>
                ))}
              </nav>
              <details className={styles.connection}>
                <summary>
                  <IconKey size={16} />
                  <span>{t('agent.modelCount', { total: models.length })}</span>
                  <IconChevronDown size={15} />
                </summary>
                <div className={styles.connectionForm}>{connectForm}</div>
              </details>
            </aside>
            <section className={styles.chat} aria-label={room?.name || t('agent.transcript')}>
              {room ? (
                <>
                  <header className={styles.chatHeader}>
                    <div className={styles.chatTitle}>
                      <div className={styles.chatIcon}>
                        <IconBot size={22} />
                      </div>
                      <div className={styles.chatIdentity}>
                        <h2>{room.name}</h2>
                        <div className={styles.participants}>
                          {WORKERS.filter((worker) => selection[worker]).join(' · ') ||
                            t('agent.transcript')}
                        </div>
                      </div>
                    </div>
                    {busy && (
                      <button
                        type="button"
                        className={styles.secondaryButton}
                        onClick={() => activeRun.current?.abort()}
                      >
                        {t('agent.stop')}
                      </button>
                    )}
                    <details key={room.id} ref={modelSettings} className={styles.settings}>
                      <summary>
                        <IconSlidersHorizontal size={17} />
                        <span>{t('agent.modelSettings')}</span>
                      </summary>
                      <div className={styles.modelOptions}>
                        {([...WORKERS, 'video'] as const).map((worker) => (
                          <label key={worker}>
                            {worker === 'video' ? t('agent.videoModel') : worker}
                            <select
                              aria-label={worker === 'video' ? t('agent.videoModel') : worker}
                              value={selection[worker] || ''}
                              disabled={busy || loading || Boolean(approval)}
                              onChange={(event) => {
                                const value = event.target.value;
                                setRooms((items) =>
                                  items.map((item) =>
                                    item.id === roomId
                                      ? {
                                          ...item,
                                          selection: { ...item.selection, [worker]: value },
                                        }
                                      : item
                                  )
                                );
                              }}
                            >
                              <option value="">{t('agent.chooseModel')}</option>
                              {models
                                .filter(
                                  (model) => model.type === (worker === 'video' ? 'video' : 'text')
                                )
                                .map((model) => (
                                  <option key={model.id} value={model.id}>
                                    {model.id} · {model.provider}
                                  </option>
                                ))}
                            </select>
                          </label>
                        ))}
                      </div>
                    </details>
                  </header>
                  <div
                    ref={transcript}
                    className={styles.transcript}
                    role="log"
                    tabIndex={room.entries.length ? 0 : undefined}
                    aria-label={t('agent.transcript')}
                    onScroll={(event) => {
                      const { scrollHeight, clientHeight, scrollTop } = event.currentTarget;
                      followTranscript.current = scrollHeight - clientHeight - scrollTop < 80;
                    }}
                  >
                    {room.entries.length > 0 ? (
                      <div className={styles.messages}>
                        {room.entries.map((entry) => (
                          <AgentMessage
                            key={entry.id}
                            entry={entry}
                            download={(media) =>
                              void client
                                .download(media)
                                .catch((reason) => setError(errorMessage(reason)))
                            }
                          />
                        ))}
                      </div>
                    ) : (
                      <div className={styles.emptyState}>
                        <div className={styles.emptyIcon}>
                          <IconBot size={30} />
                        </div>
                        <h3>{t('agent.startConversation')}</h3>
                        <p>{t('agent.mention')}</p>
                        {WORKERS.some((worker) => selection[worker]) ? (
                          <div className={styles.mentions}>
                            {WORKERS.filter((worker) => selection[worker]).map((worker) => (
                              <button
                                key={worker}
                                type="button"
                                className={styles.secondaryButton}
                                onClick={() => {
                                  setPrompt(
                                    (current) =>
                                      [current.trimEnd(), '@' + worker].filter(Boolean).join(' ') +
                                      ' '
                                  );
                                  composerInput.current?.focus();
                                }}
                              >
                                @{worker}
                              </button>
                            ))}
                          </div>
                        ) : (
                          <button
                            type="button"
                            className={styles.secondaryButton}
                            onClick={() => {
                              if (modelSettings.current) {
                                modelSettings.current.open = true;
                                modelSettings.current.querySelector('select')?.focus();
                              }
                            }}
                          >
                            <IconSlidersHorizontal size={16} /> {t('agent.chooseModel')}
                          </button>
                        )}
                      </div>
                    )}
                  </div>
                  <div className={styles.footer}>
                    {error && (
                      <p role="alert" className={styles.error}>
                        {error}
                      </p>
                    )}
                    {approval ? (
                      <div className={styles.approval}>
                        <label>
                          {t('agent.approval')}
                          <textarea
                            rows={5}
                            value={approval.script}
                            onChange={(event) =>
                              setApprovals((items) => ({
                                ...items,
                                [roomId]: { ...approval, script: event.target.value },
                              }))
                            }
                          />
                        </label>
                        <div className={styles.approvalActions}>
                          <button
                            className={styles.primaryButton}
                            disabled={busy || loading || !approval.script.trim()}
                            onClick={approve}
                          >
                            {t('agent.approve')}
                          </button>
                          <button
                            className={styles.secondaryButton}
                            disabled={busy}
                            onClick={clearApproval}
                          >
                            {t('agent.dismiss')}
                          </button>
                        </div>
                      </div>
                    ) : (
                      <form
                        key={room.id}
                        className={styles.composer}
                        onSubmit={(event) => {
                          event.preventDefault();
                          send();
                        }}
                      >
                        <textarea
                          ref={composerInput}
                          aria-label={t('agent.message')}
                          enterKeyHint="send"
                          rows={2}
                          maxLength={12_000}
                          value={prompt}
                          placeholder={t('agent.compose')}
                          disabled={busy || loading}
                          onChange={(event) => setPrompt(event.target.value)}
                          onKeyDown={(event) => {
                            if (
                              event.key === 'Enter' &&
                              !event.shiftKey &&
                              !event.nativeEvent.isComposing &&
                              event.nativeEvent.keyCode !== 229
                            ) {
                              event.preventDefault();
                              if (!event.repeat) event.currentTarget.form?.requestSubmit();
                            }
                          }}
                        />
                        {(video || references.length > 0) && (
                          <div className={styles.attachments}>
                            <span>
                              {[video?.name, ...references.map((file) => file.name)]
                                .filter(Boolean)
                                .join(' · ')}
                            </span>
                            <button
                              type="button"
                              aria-label={t('agent.clearAttachments')}
                              title={t('agent.clearAttachments')}
                              className={styles.removeAttachments}
                              disabled={busy}
                              onClick={() => {
                                setVideo(undefined);
                                setReferences([]);
                              }}
                            >
                              <IconX size={16} />
                            </button>
                          </div>
                        )}
                        <div className={styles.composerActions}>
                          <div className={styles.composerTools}>
                            <label className={styles.workflow}>
                              <IconSlidersHorizontal size={16} />
                              <select
                                aria-label={t('agent.workflow')}
                                value={mode}
                                disabled={busy || loading}
                                onChange={(event) => {
                                  setMode(event.target.value === 'video' ? 'video' : 'team');
                                  setReferences([]);
                                }}
                              >
                                <option value="team">{t('agent.teamWorkflow')}</option>
                                <option value="video">{t('agent.videoWorkflow')}</option>
                              </select>
                            </label>
                            <label className={styles.attach} title={t('agent.sample')}>
                              <IconUpload size={15} /> <span>{t('agent.sample')}</span>
                              <input
                                type="file"
                                accept="video/mp4,video/webm"
                                disabled={busy || loading}
                                onChange={(event) => {
                                  setVideo(event.target.files?.[0]);
                                  event.target.value = '';
                                }}
                              />
                            </label>
                            {mode === 'video' && (
                              <label className={styles.attach} title={t('agent.references')}>
                                <IconPlus size={15} /> <span>{t('agent.references')}</span>
                                <input
                                  type="file"
                                  multiple
                                  accept="image/png,image/jpeg,image/webp"
                                  disabled={busy || loading}
                                  onChange={(event) => {
                                    setReferences(Array.from(event.target.files || []));
                                    event.target.value = '';
                                  }}
                                />
                              </label>
                            )}
                          </div>
                          <button
                            className={styles.send}
                            aria-label={t('agent.send')}
                            title={t('agent.send')}
                            disabled={busy || loading || !prompt.trim()}
                          >
                            <IconChevronUp size={23} />
                          </button>
                        </div>
                      </form>
                    )}
                  </div>
                </>
              ) : (
                <div className={styles.emptyState}>
                  <div className={styles.emptyIcon}>
                    <IconBot size={30} />
                  </div>
                  <h3>{t('agent.empty')}</h3>
                  {error && (
                    <p role="alert" className={styles.error}>
                      {error}
                    </p>
                  )}
                </div>
              )}
            </section>
          </>
        )}
      </div>
    </section>
  );
}
