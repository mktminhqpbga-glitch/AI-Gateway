import { useEffect, useMemo, useRef, useState, useCallback } from 'react';
import { useTranslation } from 'react-i18next';
import {
  IconBot,
  IconCopy,
  IconPencil,
  IconPlus,
  IconRefreshCw,
  IconSlidersHorizontal,
  IconTrash2,
  IconUpload,
  IconX,
} from '@/components/ui/icons';
import { useAuthStore, useNotificationStore } from '@/stores';
import { resolveTenantOrigin } from '../tenant/tenantApi';
import { createAgentClient, GatewayError, type AgentModel } from '../agent/agentApi';
import { Preview } from '../agent/Output';
import { parseDirector, type FlowNode } from '../agent/projects';
import type { Member, Team } from '../agent/team';
import { EmployeeDialog } from './EmployeeDialog';
import {
  acceptsAttachments,
  chatModels,
  answer,
  contextOf,
  mentions,
  modeFor,
  modes,
  pending,
  roomsFor,
  validFiles,
  type Account,
  type Asset,
  type Directory,
  type Mode,
  type Room,
  type Transcript,
} from './threads';
import base from '../agent/AgentPage.module.scss';
import styles from './ConversationsPage.module.scss';

type Client = ReturnType<typeof createAgentClient>;
const timeout = () => AbortSignal.timeout(30000);
const message = (e: unknown) => (e instanceof Error ? e.message : '');
function accountInfo(a: Account) {
  return (
    a.id +
    ' · ' +
    Math.max(0, (a.limit || a.daily_limit) - a.used) +
    ' / ' +
    (a.limit || a.daily_limit) +
    (a.proxy_enabled ? ' · Proxy' : '') +
    (a.paused ? ' ⏸' : a.running ? ' ●' : '')
  );
}
export function ConversationsPage() {
  const apiBase = useAuthStore((s) => s.apiBase);
  const managementKey = useAuthStore((s) => s.managementKey);
  const [session, setSession] = useState({ apiBase, managementKey, rev: 0 });
  if (apiBase !== session.apiBase || managementKey !== session.managementKey) {
    setSession({ apiBase, managementKey, rev: session.rev + 1 });
    return null;
  }
  return (
    <Connection key={session.rev} origin={resolveTenantOrigin(apiBase, window.location.origin)} />
  );
}
function ModelPicker({
  models,
  value,
  choose,
}: {
  models: AgentModel[];
  value: string;
  choose: (id: string) => void;
}) {
  const { t } = useTranslation();
  const groups = new Map<string, AgentModel[]>();
  for (const m of models) {
    if (!groups.has(m.provider)) groups.set(m.provider, []);
    groups.get(m.provider)!.push(m);
  }
  return (
    <label>
      {t('agent.chooseModel')}
      <select value={value} onChange={(e) => choose(e.target.value)} disabled={!models.length}>
        {!value && (
          <option value="" disabled>
            {t(models.length ? 'agent.chooseModel' : 'agent.noModels')}
          </option>
        )}
        {[...groups].map(([provider, entries]) => (
          <optgroup key={provider} label={provider}>
            {entries.map((m) => (
              <option key={m.id} value={m.id}>
                {provider} · {m.label || m.id} · {t('threads.' + modeFor(m))}
              </option>
            ))}
          </optgroup>
        ))}
      </select>
    </label>
  );
}
function Connection({ origin }: { origin: string }) {
  const { t } = useTranslation();
  const [secret, setSecret] = useState('');
  const managementKey = useAuthStore((s) => s.managementKey);
  const [session, setSession] = useState<{ key: string; management: boolean }>();
  const [failure, setFailure] = useState('');
  const disconnect = useCallback((reason = '') => {
    setFailure(reason);
    setSession(undefined);
  }, []);
  const client = useMemo(
    () => session && createAgentClient(origin, session.key, session.management),
    [origin, session]
  );
  return (
    <div className={base.page}>
      <header className={styles.top}>
        <h1>{t('nav.conversations')}</h1>
        {client && <button onClick={() => disconnect()}>{t('threads.disconnect')}</button>}
      </header>
      {!client ? (
        <form
          className={styles.connect}
          onSubmit={(e) => {
            e.preventDefault();
            if (origin && secret.trim()) {
              const key = secret.trim().replace(/^Bearer\s+/i, '');
              if (key === managementKey) setFailure(t('threads.denied'));
              else setSession({ key, management: false });
              setSecret('');
            }
          }}
        >
          <IconBot size={32} />
          <h2>{t('agent.startConversation')}</h2>
          {failure && <small role="alert">{failure}</small>}
          <button
            type="button"
            className={styles.primary}
            disabled={!origin || !managementKey}
            onClick={() => {
              setSecret('');
              setSession({ key: managementKey, management: true });
            }}
          >
            {t('threads.gateway')}
          </button>
          <small>{t('threads.scope')}</small>
          <label>
            {t('agent.key')}
            <input
              required
              type="password"
              autoComplete="off"
              value={secret}
              onChange={(e) => setSecret(e.target.value)}
            />
          </label>
          <button disabled={!origin || !secret.trim()}>{t('agent.connect')}</button>
        </form>
      ) : (
        <Workspace client={client} disconnect={disconnect} management={!!session?.management} />
      )}
    </div>
  );
}
function Workspace({
  client,
  disconnect,
  management,
}: {
  client: Client;
  disconnect: (reason: string) => void;
  management: boolean;
}) {
  const { t } = useTranslation();
  const [index, setIndex] = useState<Directory>({ data: [], accounts: [] });
  const [models, setModels] = useState<AgentModel[]>([]);
  const [team, setTeam] = useState<Team>({ version: 0, knowledge: '', members: [] });
  const [editor, setEditor] = useState<{ team: Team; member?: Member }>();
  const showNotification = useNotificationStore((s) => s.showNotification);
  function updateTeam(next: Team) {
    setTeam((old) => (old.version > next.version ? old : next));
  }
  const [error, setError] = useState('');
  const [selected, setSelected] = useState('');
  const [search, setSearch] = useState('');
  const [choice, setChoice] = useState('');
  const chosen = choice ? models.find((m) => m.id === choice) : models[0];
  const [account, setAccount] = useState('');
  const [trash, setTrash] = useState(false);
  const [draft, setDraft] = useState('');
  const [settings, setSettings] = useState(true);
  const [working, setWorking] = useState(false);
  const [ready, setReady] = useState(false);
  const revision = useRef(0);
  const reload = useCallback(
    async (sync = false) => {
      const rev = ++revision.current;
      try {
        const signal = timeout();
        if (sync) await client.syncCatalog(signal);
        const [data, list, profiles] = await Promise.all([
          client.conversations(signal),
          client.models(signal),
          client.getTeam(signal),
        ]);
        if (rev !== revision.current) return;
        setIndex(data);
        setModels(chatModels(list));
        updateTeam(profiles);
        setError('');
        setReady(true);
      } catch (e) {
        if (rev !== revision.current) return;
        if (e instanceof GatewayError && (e.status === 401 || e.status === 403)) {
          disconnect(t(management ? 'threads.adminDenied' : 'threads.denied'));
          return;
        }
        setError(message(e));
      }
    },
    [client, disconnect, management, t]
  );
  useEffect(() => {
    void reload(true);
    const activeRevision = revision;
    return () => {
      activeRevision.current++;
    };
  }, [reload]);
  const rooms = roomsFor(index.data, search, trash);
  function open(id: string) {
    setSelected(id);
    setDraft('');
    setError('');
  }
  async function save(patch: Partial<Room>) {
    setWorking(true);
    try {
      const r = await client.saveConversation(patch, timeout());
      revision.current++;
      setIndex((old) => ({ ...old, data: [r, ...old.data.filter((s) => s.id !== r.id)] }));
      setError('');
      setTrash(false);
      setSearch('');
      setSelected(r.trash ? '' : r.id);
    } catch (e) {
      setError(message(e) + ' · ' + t('agent.desk.stale'));
      void reload();
    } finally {
      setWorking(false);
    }
  }
  if (!ready)
    return (
      <section className={styles.connect}>
        {error ? (
          <>
            <p role="alert">{error}</p>
            <button onClick={() => void reload(true)}>{t('agent.studio.refresh')}</button>
          </>
        ) : (
          <p role="status">{t('common.loading')}</p>
        )}
      </section>
    );
  const current = index.data.find((r) => r.id === selected);
  return (
    <>
      {error && <p role="alert">{error}</p>}
      {editor && (
        <EmployeeDialog
          team={editor.team}
          member={editor.member}
          preferredModel={current?.model ?? chosen?.id}
          project={current?.project ?? ''}
          models={models}
          client={client}
          onClose={() => setEditor(undefined)}
          onConflict={() => void reload()}
          onSaved={(next, id) => {
            updateTeam(next);
            setEditor(undefined);
            setSettings(true);
            showNotification(t('threads.memberSaved', { id }), 'success');
          }}
        />
      )}
      <div className={styles.grid} data-settings={settings}>
        <aside>
          <div className={styles.row}>
            <button
              className={styles.primary}
              onClick={() => {
                open('');
                setTrash(false);
                setSearch('');
                setAccount('');
              }}
            >
              <IconPlus size={16} />
              {t('threads.new')}
            </button>
            <button
              title={t('agent.studio.refresh')}
              aria-label={t('agent.studio.refresh')}
              onClick={() => void reload(true)}
            >
              <IconRefreshCw size={16} />
            </button>
          </div>
          <button onClick={() => setEditor({ team })}>
            <IconPlus size={16} />
            {t('threads.addMember')}
          </button>
          <input
            type="search"
            aria-label={t('threads.search')}
            placeholder={t('threads.search')}
            value={search}
            onChange={(e) => setSearch(e.target.value)}
          />
          <div className={styles.list}>
            {rooms.map((r, i) => (
              <div key={r.id}>
                {(i === 0 ||
                  rooms[i - 1].project !== r.project ||
                  rooms[i - 1].pinned !== r.pinned) && (
                  <small>
                    {r.pinned ? '★ ' : ''}
                    {r.project || t('agent.rooms')}
                  </small>
                )}
                <button aria-current={r.id === selected} onClick={() => open(r.id)}>
                  {r.title}
                </button>
              </div>
            ))}
          </div>
          <button
            aria-pressed={trash}
            onClick={() => {
              open('');
              setTrash(!trash);
            }}
          >
            <IconTrash2 size={15} />
            {trash ? t('agent.rooms') : t('threads.trash')}
          </button>
        </aside>
        {!current ? (
          <section className={styles.empty}>
            <IconBot size={44} />
            <h2>{t('threads.new')}</h2>
            <form
              onSubmit={(e) => {
                e.preventDefault();
                const data = new FormData(e.currentTarget);
                if (!chosen) return;
                void save({
                  model: chosen.id,
                  title: String(data.get('title')).trim() || t('threads.new'),
                  project: String(data.get('project')),
                  account: chosen.provider === 'muse-http' ? account : '',
                });
              }}
            >
              <label>
                {t('agent.roomName')}
                <input name="title" maxLength={90} placeholder={t('threads.new')} />
              </label>
              <label>
                {t('agent.studio.project')}
                <input name="project" maxLength={36} />
              </label>
              <ModelPicker
                models={models}
                value={chosen?.id ?? ''}
                choose={(id) => {
                  setChoice(id);
                  setAccount('');
                }}
              />
              {!models.length && <small>{t('agent.noModels')}</small>}
              {chosen?.provider === 'muse-http' && (
                <label>
                  {t('threads.account')}
                  <select value={account} onChange={(e) => setAccount(e.target.value)}>
                    <option value="">{t('threads.auto')}</option>
                    {index.accounts.map((a) => (
                      <option key={a.id} disabled={a.paused} value={a.id}>
                        {accountInfo(a)}
                      </option>
                    ))}
                  </select>
                </label>
              )}
              {draft && <blockquote>{draft.slice(0, 180)}</blockquote>}
              <button
                className={styles.primary}
                disabled={
                  working ||
                  !chosen ||
                  (!!account && !index.accounts.some((a) => a.id === account && !a.paused))
                }
              >
                {t('agent.createRoom')}
              </button>
            </form>
          </section>
        ) : (
          <RoomView
            key={current.id}
            initial={current}
            draft={draft}
            client={client}
            models={models}
            team={team.members}
            editMember={(member) => setEditor({ team, member })}
            accounts={index.accounts}
            settings={settings}
            toggle={() => setSettings(!settings)}
            save={save}
            reload={reload}
            fork={(text) => {
              open('');
              setTrash(false);
              setAccount('');
              setDraft(text);
            }}
          />
        )}
      </div>
    </>
  );
}

type Props = {
  initial: Room;
  draft: string;
  client: Client;
  models: AgentModel[];
  team: Member[];
  editMember: (member: Member) => void;
  accounts: Account[];
  settings: boolean;
  toggle: () => void;
  save: (patch: Room) => Promise<void>;
  reload: () => Promise<void>;
  fork: (text: string) => void;
};
function Reply({ value }: { value: string }) {
  if (value?.trim().startsWith('[')) {
    let items: unknown;
    try {
      items = JSON.parse(value);
    } catch {
      items = null;
    }
    if (
      Array.isArray(items) &&
      items.length > 0 &&
      items.length <= 6 &&
      items.every(
        (v) =>
          typeof v?.employee === 'string' && typeof v.task === 'string' && Array.isArray(v.after)
      )
    ) {
      return (
        <ol>
          {items.map((v, i) => (
            <li key={i}>
              <strong>@{v.employee}</strong> · {v.task}
            </li>
          ))}
        </ol>
      );
    }
  }
  return <>{value}</>;
}
function RoomView({
  initial,
  draft,
  client,
  models,
  team,
  editMember,
  accounts,
  settings,
  toggle,
  save,
  reload,
  fork,
}: Props) {
  const { t } = useTranslation();
  const [data, setData] = useState<Transcript>();
  const [error, setError] = useState('');
  const [text, setText] = useState(draft);
  const first =
    models.find((m) => m.id === initial.model) ??
    (initial.account
      ? models.find((m) => m.provider === 'muse-http' && m.type === 'text')
      : models[0]);
  const [mode, setMode] = useState<Mode>(first ? modeFor(first) || 'text' : 'text');
  const [modelId, setModelId] = useState(initial.model || first?.id || '');
  const [files, setFiles] = useState<File[]>([]);
  const [assets, setAssets] = useState<Asset[]>([]);
  const [director, setDirector] = useState('');
  const [plan, setPlan] = useState<FlowNode[]>([]);
  const [running, setRunning] = useState(false);
  const [tick, setTick] = useState(0);
  const [edit, setEdit] = useState(false);
  const operation = useRef<AbortController | null>(null);
  const input = useRef<HTMLInputElement>(null);
  const bottom = useRef<HTMLDivElement>(null);
  const room = data && data.room.version >= initial.version ? data.room : initial;
  const turns = data?.turns ?? [];
  const last = turns[turns.length - 1];
  const busy = pending(last);
  const available = models.filter((m) => modeFor(m) === mode);
  const model = available.find((m) => m.id === modelId);
  const canAttach = acceptsAttachments(model);
  const members = team.filter((m) => models.some((a) => a.id === m.model && a.type === 'text'));
  const account = accounts.find((a) => a.id === room.account);
  const refresh = () => setTick((n) => n + 1);
  useEffect(() => {
    const controller = new AbortController();
    let timer: number | undefined;
    async function read(previous?: { id: string; status: string }) {
      try {
        if (previous) {
          const job = await client.getJob(previous.id, controller.signal);
          if (controller.signal.aborted) return;
          if (job.status === previous.status && pending(job)) {
            timer = window.setTimeout(() => void read(job), 2500);
            return;
          }
          void reload();
        }
        const next = await client.transcript(initial.id, controller.signal);
        if (controller.signal.aborted) return;
        setData(next);
        const latest = next.turns[next.turns.length - 1];
        if (pending(latest)) timer = window.setTimeout(() => void read(latest), 2500);
      } catch (e) {
        if (!controller.signal.aborted) setError(message(e));
      }
    }
    void read();
    return () => {
      controller.abort();
      window.clearTimeout(timer);
    };
  }, [client, initial.id, initial.version, tick, reload]);
  useEffect(() => () => operation.current?.abort(), []);
  useEffect(() => {
    const node = bottom.current;
    if (node?.parentElement) node.parentElement.scrollTop = node.offsetTop;
  }, [turns.length, last?.status]);
  function resetAttachments() {
    setFiles([]);
    setAssets([]);
  }
  function changeMode(value: Mode) {
    setMode(value);
    setModelId(models.find((m) => modeFor(m) === value)?.id || '');
    resetAttachments();
    setPlan([]);
  }
  function attach(list: FileList | null) {
    if (!list?.length) return;
    if (!canAttach) {
      setError(t('threads.noFiles'));
      return;
    }
    const next = [...files, ...Array.from(list)];
    if (next.length > 8) {
      setError(t('threads.limits'));
      return;
    }
    setFiles(next);
  }
  async function stop() {
    operation.current?.abort();
    if (last?.status === 'queued') {
      try {
        await client.cancel(last.id);
      } catch {
        setError(t('agent.cancelPending'));
      }
    } else setError(t('agent.cancelPending'));
    refresh();
  }
  async function submit(action: 'send' | 'plan' | 'execute') {
    if (!data || operation.current || busy || room.trash || last?.status === 'unknown') return;
    const ctrl = new AbortController();
    operation.current = ctrl;
    const signal = ctrl.signal;
    setRunning(true);
    setError('');
    try {
      const brief = text.trim();
      const assigned = action === 'send' && mode === 'text' ? mentions(brief, members) : [];
      const planInstruction =
        action === 'plan'
          ? 'Plan the following request. Return only JSON, an array of 1-6 objects with employee (one of ' +
            members.map((m) => m.id).join(', ') +
            '), task in the user language, after (1-based earlier step indices). Request: '
          : '';
      const steps =
        action === 'execute'
          ? plan
          : action === 'plan'
            ? [{ employee: director, task: brief }]
            : (assigned.length ? assigned : ['']).map((employee) => ({ employee, task: brief }));
      const refs = assets.filter((a) => a.mime !== 'video/mp4').map((a) => a.media_id);
      let source = assets.find((a) => a.mime === 'video/mp4')?.media_id;
      if (
        !validFiles(mode, files, assets) ||
        ((files.length || assets.length) &&
          (action !== 'send' || assigned.length > 0 || !canAttach))
      ) {
        setError(t('threads.limits'));
        return;
      }
      for (const file of files) {
        const video = /\.mp4$/i.test(file.name);
        const id = await client.upload(
          file,
          signal,
          video ? true : /\.(txt|md|csv|json|pdf)$/i.test(file.name) ? 'document' : false
        );
        if (video) source = id;
        else refs.push(id);
      }
      let context = contextOf(turns);
      for (const step of steps) {
        signal.throwIfAborted();
        const chosen = step.employee
          ? models.find((m) => m.id === members.find((a) => a.id === step.employee)?.model)
          : model;
        if (!chosen) throw Error(t('agent.missingModels'));
        const history =
          chosen.type === 'text' && (chosen.provider !== 'muse-http' || step.employee) && context
            ? 'Earlier conversation:\n' + context + '\n\nRequest:\n'
            : '';
        const id = await client.submit(
          chosen.id,
          chosen.type as 'text' | 'video' | 'image' | 'voice',
          {
            prompt: step.task,
            conversation_context: history + planInstruction || undefined,
            references: refs.length ? refs : undefined,
            source_media_id: source,
          },
          step.employee,
          mode === 'image' && !!refs.length,
          room.id
        );
        if (signal.aborted) {
          await client.cancel(id).catch(() => {});
          return;
        }
        setText('');
        setPlan([]);
        resetAttachments();
        refresh();
        if (steps.length === 1 && action === 'send') break;
        const job = await client.wait(id, signal, () => {});
        if (job.status !== 'completed' || !answer(job)) throw Error(t('agent.checkJob'));
        context = (context + '\n' + step.employee + ' · ' + answer(job)).slice(-3000);
        if (action === 'plan') {
          const nodes = parseDirector(
            answer(job),
            members.map((m) => m.id)
          );
          if (nodes.length > 6) throw Error();
          setPlan(nodes);
        }
      }
    } catch (e) {
      if (!signal.aborted)
        setError((message(e) || t('threads.invalid')) + ' · ' + t('agent.checkJob'));
    } finally {
      operation.current = null;
      setRunning(false);
      refresh();
      void reload();
    }
  }
  function media(a: Asset) {
    const video = a.mime === 'video/mp4';
    const nextMode = video ? 'extend' : 'video';
    const target = models.find((m) => modeFor(m) === nextMode && acceptsAttachments(m));
    if (a.mime.startsWith('audio/'))
      return <Preview key={a.media_id} client={client} id={a.media_id} />;
    return (
      <div className={styles.media} key={a.media_id}>
        {video || a.mime.startsWith('image/') ? (
          <>
            <Preview client={client} id={a.media_id} />
            {target && (
              <button
                onClick={() => {
                  changeMode(nextMode);
                  setModelId(target.id);
                  setAssets([a]);
                }}
              >
                {video ? t('threads.extend') : t('threads.use')}
              </button>
            )}
            {video && models.some((m) => modeFor(m) === 'edit') && (
              <button
                onClick={() => {
                  changeMode('edit');
                  setAssets([a]);
                }}
              >
                {t('threads.edit')}
              </button>
            )}
          </>
        ) : (
          <button
            onClick={() =>
              void client.download(a.media_id, a.mime).catch(() => setError(t('agent.checkJob')))
            }
          >
            {t('agent.studio.download')} · {a.mime}
          </button>
        )}
      </div>
    );
  }
  return (
    <>
      <section
        className={styles.center}
        onDragOver={(e) => e.preventDefault()}
        onDrop={(e) => {
          e.preventDefault();
          attach(e.dataTransfer.files);
        }}
      >
        <header className={styles.row}>
          <strong>
            {room.title}
            {model && (
              <small>
                {model.provider} · {model.label || model.id}
              </small>
            )}
          </strong>
          <button
            title={t('agent.roomName')}
            aria-label={t('agent.roomName')}
            onClick={() => setEdit(!edit)}
          >
            <IconPencil size={15} />
          </button>
          <button
            title={t('threads.pin')}
            aria-label={t('threads.pin')}
            aria-pressed={room.pinned}
            onClick={() => void save({ ...room, pinned: !room.pinned })}
          >
            {room.pinned ? '★' : '☆'}
          </button>
          <button
            title={t('threads.trash')}
            aria-label={t('threads.trash')}
            disabled={busy || running}
            onClick={() => void save({ ...room, trash: !room.trash })}
          >
            {room.trash ? t('threads.restore') : <IconTrash2 size={16} />}
          </button>
          <button
            title={t('agent.modelSettings')}
            aria-label={t('agent.modelSettings')}
            aria-expanded={settings}
            onClick={toggle}
          >
            <IconSlidersHorizontal size={16} />
          </button>
        </header>
        {edit && (
          <form
            className={styles.row}
            onSubmit={(e) => {
              e.preventDefault();
              const f = new FormData(e.currentTarget);
              void save({
                ...room,
                title: String(f.get('title')),
                project: String(f.get('project')),
              });
              setEdit(false);
            }}
          >
            <input
              name="title"
              aria-label={t('agent.roomName')}
              maxLength={90}
              defaultValue={room.title}
              required
            />
            <input
              name="project"
              aria-label={t('agent.studio.project')}
              maxLength={36}
              defaultValue={room.project}
            />
            <button>{t('agent.studio.save')}</button>
          </form>
        )}
        <div className={styles.feed}>
          {data && !turns.length && (
            <div className={styles.welcome}>
              <IconBot size={38} />
              <h2>{t('agent.startConversation')}</h2>
              <p>{t('threads.hint')}</p>
            </div>
          )}
          {turns.map((turn) => (
            <article key={turn.id}>
              <div className={styles.bubble}>
                {turn.prompt || t('threads.expired')}
                {(turn.references || []).map((id) => (
                  <small key={id}>📎 {id.slice(0, 8)}</small>
                ))}
              </div>
              <small>
                {turn.employee ? '@' + turn.employee + ' · ' : ''}
                {models.find((m) => m.id === turn.model)?.label || turn.model} ·{' '}
                {t('agent.status.' + turn.status, { defaultValue: turn.status })}
              </small>
              <div className={styles.reply}>
                <Reply value={answer(turn) || turn.error || ''} />
              </div>
              {turn.output?.media_id &&
                media({
                  media_id: turn.output.media_id,
                  mime:
                    turn.type === 'video'
                      ? 'video/mp4'
                      : turn.type === 'voice'
                        ? turn.output.mime || 'audio/wav'
                        : 'image/png',
                })}
              {Array.isArray(turn.output?.data) &&
                turn.output.data.map(
                  (item) => item?.media_id && media({ media_id: item.media_id, mime: 'image/png' })
                )}
              {Array.isArray(turn.output?.files) && turn.output.files.map(media)}
              {answer(turn) && (
                <div className={styles.row}>
                  <button
                    title={t('threads.copy')}
                    aria-label={t('threads.copy')}
                    onClick={() =>
                      void navigator.clipboard
                        .writeText(answer(turn))
                        .catch(() => setError(t('threads.invalid')))
                    }
                  >
                    <IconCopy size={14} />
                  </button>
                  <button onClick={() => fork(answer(turn))}>{t('threads.fork')}</button>
                </div>
              )}
            </article>
          ))}
          <div ref={bottom} />
        </div>
        {error && (
          <div role="alert">
            {error}{' '}
            <button
              onClick={() => {
                setError('');
                refresh();
              }}
            >
              {t('agent.studio.refresh')}
            </button>
          </div>
        )}
        {!room.trash && (
          <div className={styles.composer}>
            {plan.length > 0 && (
              <div className={styles.plan}>
                {plan.map((n) => (
                  <p key={n.id}>
                    @{n.employee} · {n.task}
                  </p>
                ))}
                <button disabled={running || busy} onClick={() => void submit('execute')}>
                  {t('threads.approve')}
                </button>
                <button onClick={() => setPlan([])}>{t('agent.stop')}</button>
              </div>
            )}
            <div className={styles.row}>
              {files.map((f, i) => (
                <button key={i} onClick={() => setFiles(files.filter((_, j) => j !== i))}>
                  {f.name}
                  <IconX size={14} />
                </button>
              ))}
              {assets.map((a) => (
                <button key={a.media_id} onClick={() => setAssets([])}>
                  {a.mime} · {a.media_id.slice(0, 8)}
                  <IconX size={14} />
                </button>
              ))}
            </div>
            <textarea
              rows={3}
              placeholder={t('agent.compose')}
              aria-label={t('agent.message')}
              value={text}
              disabled={running}
              onChange={(e) => setText(e.target.value)}
              onPaste={(e) => {
                if (e.clipboardData.files.length) {
                  e.preventDefault();
                  attach(e.clipboardData.files);
                }
              }}
              onKeyDown={(e) => {
                if (e.key === 'Enter' && !e.shiftKey && !e.nativeEvent.isComposing) {
                  e.preventDefault();
                  if (text.trim() && model && !busy && last?.status !== 'unknown')
                    void submit('send');
                }
              }}
            />
            <div className={styles.row}>
              <input
                ref={input}
                type="file"
                multiple
                hidden
                accept=".png,.jpeg,.jpg,.webp,.mp4,.pdf,.csv,.json,.md,.txt"
                onChange={(e) => {
                  attach(e.target.files);
                  e.target.value = '';
                }}
              />
              <button
                disabled={!canAttach}
                title={t(canAttach ? 'threads.limits' : 'threads.noFiles')}
                aria-label={t('threads.attach')}
                onClick={() => input.current?.click()}
              >
                <IconUpload size={16} />
              </button>
              <select
                aria-label={t('threads.mode')}
                value={mode}
                onChange={(e) => changeMode(e.target.value as Mode)}
              >
                {modes
                  .filter((m) => m === mode || models.some((item) => modeFor(item) === m))
                  .map((m) => (
                    <option key={m} value={m}>
                      {t('threads.' + m)}
                    </option>
                  ))}
              </select>
              {busy || running ? (
                <button onClick={() => void stop()}>{t('agent.stop')}</button>
              ) : (
                <button
                  className={styles.primary}
                  disabled={!data || !text.trim() || !model || last?.status === 'unknown'}
                  onClick={() => void submit('send')}
                >
                  {t('agent.send')}
                </button>
              )}
            </div>
            {!model && <small>{t('agent.noModels')}</small>}
          </div>
        )}
      </section>
      {settings && (
        <aside>
          <strong>{t('agent.modelSettings')}</strong>
          <ModelPicker
            models={available}
            value={model?.id || ''}
            choose={(id) => {
              setModelId(id);
              resetAttachments();
              setPlan([]);
            }}
          />
          {model?.provider === 'muse-http' && (
            <>
              <small>{t('threads.account')}</small>
              <strong>{account ? accountInfo(account) : room.account || t('threads.auto')}</strong>
              <small>{t('threads.limits')}</small>
            </>
          )}
          {mode === 'text' && members.length > 0 && (
            <>
              <strong>{t('agent.studio.member')}</strong>
              {members.map((m) => (
                <div className={styles.memberRow} key={m.id}>
                  <button title={m.identity} onClick={() => setText((v) => '@' + m.id + ' ' + v)}>
                    @{m.id} · {m.identity}
                  </button>
                  <button
                    title={t('threads.editMember', { id: m.id })}
                    aria-label={t('threads.editMember', { id: m.id })}
                    onClick={() => editMember(m)}
                    disabled={running || busy}
                  >
                    <IconPencil size={14} />
                  </button>
                </div>
              ))}
              <label>
                {t('agent.coordinator')}
                <select
                  aria-label={t('agent.coordinator')}
                  value={director}
                  onChange={(e) => setDirector(e.target.value)}
                >
                  <option value="">—</option>
                  {members.map((m) => (
                    <option key={m.id} value={m.id}>
                      {m.identity}
                    </option>
                  ))}
                </select>
              </label>
              <button
                disabled={
                  !director ||
                  !text.trim() ||
                  running ||
                  busy ||
                  room.trash ||
                  last?.status === 'unknown'
                }
                onClick={() => void submit('plan')}
              >
                {t('agent.desk.plan')}
              </button>
            </>
          )}
        </aside>
      )}
    </>
  );
}
