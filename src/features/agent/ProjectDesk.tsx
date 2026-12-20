import { useEffect, useRef, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { Button } from '@/components/ui/Button';
import type { AgentModel, createAgentClient, Job } from './agentApi';
import { tasksFor, type Team } from './team';
import {
  newNode,
  newProject,
  parseDirector,
  dependsOn,
  type Frame,
  type Project,
  type FlowNode,
} from './projects';
import { FlowBoard, TaskResult } from './FlowBoard';
import styles from './FlowBoard.module.scss';

type Client = ReturnType<typeof createAgentClient>;
type Props = { client: Client; models: AgentModel[]; team: Team; active: boolean };
function dateField(value: string) {
  if (!value) return '';
  const date = new Date(value);
  return new Date(date.getTime() - date.getTimezoneOffset() * 60000).toISOString().slice(0, 16);
}
export function ProjectDesk({ client, team, models, active }: Props) {
  const { t } = useTranslation();
  const d = (key: string) => t('agent.desk.' + key);
  const [list, setList] = useState<Awaited<ReturnType<Client['projects']>>>([]);
  const [p, setP] = useState<Project>(newProject);
  const [selected, select] = useState('');
  const [dirty, setDirty] = useState(false);
  const [frame, setFrame] = useState<Frame>();
  const [error, setError] = useState('');
  const [online, setOnline] = useState(false);
  const [busy, setBusy] = useState(false);
  const [brief, setBrief] = useState('');
  const [batchInput, setBatchInput] = useState('');
  const [batchMember, setBatchMember] = useState('');
  const [director, setDirector] = useState('');
  const [members, setMembers] = useState<string[]>([]);
  const [progress, setProgress] = useState('');
  const [draft, setDraft] = useState<FlowNode[]>([]);
  const [tasks, setTasks] = useState<Job[]>([]);
  const current = useRef<AbortController | null>(null);
  const run = p.run;
  const locked = run?.state === 'running' || run?.state === 'unknown';
  const node = p.nodes.find((n) => n.id === selected);
  const textMembers = team.members.filter((m) =>
    models.some((x) => x.id === m.model && x.type === 'text')
  );
  const employeeModel = models.find(
    (m) => m.id === team.members.find((x) => x.id === node?.employee)?.model
  );
  const needsSource = ['muse-http-video-extend', 'muse-http-video-edit'].includes(
    employeeModel?.muse_operation || ''
  );
  const projectId = p.version ? p.id : '';
  const stale = !!frame && frame.version !== p.version;
  const jobs = !dirty ? (frame?.jobs ?? {}) : {};
  const hasSchedule = Boolean(p.next);
  useEffect(() => () => current.current?.abort(), []);
  useEffect(() => {
    if (!active) return;
    const ctrl = new AbortController();
    void client
      .projects(ctrl.signal)
      .then((items) => {
        if (!ctrl.signal.aborted) setList(items);
      })
      .catch((e) => {
        if (!ctrl.signal.aborted) setError(String(e));
      });
    void client
      .jobs(ctrl.signal)
      .then((items) => {
        if (!ctrl.signal.aborted) setTasks(items);
      })
      .catch((e) => {
        if (!ctrl.signal.aborted) setError(String(e));
      });
    return () => ctrl.abort();
  }, [active, client, p.version]);
  useEffect(() => {
    if (!active || !projectId) return;
    const ctrl = new AbortController();
    let timer: ReturnType<typeof setTimeout>;
    const receive = (f: Frame) => {
      if (ctrl.signal.aborted) return;
      setFrame(f);
      if (!dirty && f.version > p.version) {
        void client
          .project(projectId, ctrl.signal)
          .then((next) => {
            if (!ctrl.signal.aborted)
              setP((old) => (old.id === next.id && old.version < next.version ? next : old));
          })
          .catch(() => {
            if (!ctrl.signal.aborted) setError(t('agent.checkJob'));
          });
      }
    };
    const retry = async () => {
      try {
        await client.events(projectId, ctrl.signal, (f) => {
          if (ctrl.signal.aborted) return;
          setOnline(true);
          receive(f);
        });
      } catch {
        if (ctrl.signal.aborted) return;
        setOnline(false);
        try {
          const snapshot = await client.project(projectId, ctrl.signal);
          const items = await Promise.all(
            Object.entries(snapshot.run?.jobs ?? {}).map(async ([id, jid]) => [
              id,
              await client.getJob(jid, ctrl.signal),
            ])
          );
          if (!ctrl.signal.aborted)
            receive({
              version: snapshot.version,
              next: snapshot.next,
              run: snapshot.run,
              jobs: Object.fromEntries(items),
            });
        } catch {
          if (!ctrl.signal.aborted) setError(t('agent.checkJob'));
        }
      }
      if (!ctrl.signal.aborted) timer = setTimeout(retry, 2500);
    };
    void retry();
    return () => {
      ctrl.abort();
      clearTimeout(timer);
    };
  }, [active, client, projectId, dirty, p.version, t]);
  async function perform(fn: (signal: AbortSignal) => Promise<void>) {
    if (current.current) return;
    const ctrl = new AbortController();
    current.current = ctrl;
    setBusy(true);
    setError('');
    try {
      await fn(ctrl.signal);
    } catch (e) {
      if (!ctrl.signal.aborted) setError(String(e));
    } finally {
      current.current = null;
      setBusy(false);
    }
  }
  function edit(patch: Partial<Project>) {
    if (locked) return;
    setP((old) => ({ ...old, ...patch }));
    setDirty(true);
  }
  function change(n: FlowNode) {
    edit({ nodes: p.nodes.map((x) => (x.id === n.id ? n : x)) });
  }
  function open(project: Project) {
    setP(project);
    select(project.nodes[0]?.id || '');
    setDirty(false);
    setFrame(undefined);
    setOnline(false);
    setBrief('');
    setDraft([]);
    setProgress('');
    setError('');
    setMembers([]);
    setBatchInput('');
    setBatchMember('');
  }
  function append(nodes: FlowNode[]) {
    if (!nodes.length || p.nodes.length + nodes.length > 32) {
      setError(d('invalid'));
      return;
    }
    edit({ nodes: [...p.nodes, ...nodes] });
    select(nodes[0].id);
  }
  async function command(action: 'stop' | 'start' | 'delete', signal: AbortSignal) {
    if (action === 'delete' && !window.confirm(d('remove'))) return;
    const next = await client.command(p, action, signal);
    if (action === 'delete') {
      open(newProject());
      setList(await client.projects(signal));
      return;
    }
    setP(next);
    setFrame(undefined);
  }
  async function continueChat(signal: AbortSignal) {
    const next = await client.continueDiscussion(p, members, brief, signal);
    setP(next);
    setFrame(undefined);
    setBrief('');
    select(next.nodes[next.nodes.length - 1].id);
  }
  function discussion() {
    const chosen = members.flatMap((id) => textMembers.filter((m) => m.id === id));
    const nodes: FlowNode[] = [];
    for (const m of chosen) {
      const x = newNode(m.id, brief, p.nodes.length + nodes.length);
      const prev = nodes[nodes.length - 1] ?? p.nodes[p.nodes.length - 1];
      if (prev) x.after = [prev.id];
      nodes.push(x);
    }
    append(nodes);
    setBrief('');
  }
  async function plan(signal: AbortSignal) {
    const chief = textMembers.find((m) => m.id === director);
    if (!chief) return;
    const roster = team.members.map((m) => ({
      employee: m.id,
      name: m.identity,
      skills: m.skills,
      kind: models.find((x) => x.id === m.model)?.type,
    }));
    const prompt = [
      'Plan the requested work for this roster. Return only a JSON array with 1 to 16 items. Each item must be {"employee":"exact employee ID","task":"concrete task in user language","after":[1]}. Dependencies use 1-based earlier item numbers only. Use [] for independent steps. Never invent IDs. Do not invoke tools.',
      JSON.stringify(roster),
      p.knowledge,
      brief,
    ].join('\n');
    setDraft([]);
    setProgress(t('agent.status.submitting'));
    const id = await client.submit(chief.model, 'text', { prompt }, director);
    const job = await client.wait(id, signal, (status) =>
      setProgress(id + ' · ' + t('agent.status.' + status, { defaultValue: status }))
    );
    if (job.status !== 'completed') throw Error(job.error || t('agent.checkJob'));
    try {
      setDraft(
        parseDirector(
          job.output?.choices?.[0]?.message?.content || '',
          roster.map((m) => m.employee)
        )
      );
    } catch {
      throw Error(d('invalid'));
    }
  }
  if (!active) return null;
  const switchTo = (id: string) => {
    if (dirty && !window.confirm(d('discard'))) return;
    if (!id) open(newProject());
    else void perform(async (s) => open(await client.project(id, s)));
  };
  const month = new Date().toISOString().slice(0, 7);
  return (
    <section className={styles.panel}>
      <fieldset disabled={busy}>
        <div className={styles.row}>
          <select
            style={{ width: 'min(100%,340px)' }}
            aria-label={d('projects')}
            value={projectId}
            onChange={(e) => switchTo(e.target.value)}
          >
            <option value="">{d('new')}</option>
            {list.map((x) => (
              <option key={x.id} value={x.id}>
                {x.name}
                {x.next ? ' ◷' : ''}
              </option>
            ))}
          </select>
          <Button variant="secondary" onClick={() => switchTo('')}>
            + {d('new')}
          </Button>
          {p.version > 0 && (
            <>
              <Button variant="secondary" onClick={() => switchTo(p.id)}>
                {t('agent.studio.refresh')}
              </Button>
              <Button
                variant="secondary"
                disabled={locked}
                onClick={() => perform((s) => command('delete', s))}
              >
                {d('delete')}
              </Button>
              <small aria-live="polite">{online ? '● ' + d('live') : '○ ' + d('sync')}</small>
            </>
          )}
        </div>
        {error && <p role="alert">{error}</p>}
        {(stale || (p.version > 0 && p.team_version !== team.version)) && (
          <p role="status">{d('stale')}</p>
        )}
        {run && (
          <p role="status">
            {t('agent.status.' + run.state, { defaultValue: run.state })} · {run.problem}{' '}
            {Object.keys(run.jobs).length} / {p.nodes.length}
          </p>
        )}
        <div className={styles.row}>
          <Button
            disabled={locked || !p.name.trim() || stale}
            onClick={() =>
              perform(async (signal) => {
                const next = await client.saveProject(p, signal);
                setP(next);
                setDirty(false);
                setFrame(undefined);
                setList(await client.projects(signal));
              })
            }
          >
            {d('save')}
            {dirty ? ' *' : ''}
          </Button>
          <Button
            disabled={
              locked ||
              dirty ||
              !p.nodes.length ||
              !p.version ||
              stale ||
              p.team_version !== team.version
            }
            onClick={() => perform((s) => command('start', s))}
          >
            {d('start')}
          </Button>
          {p.version > 0 && (locked || hasSchedule) && (
            <Button
              variant="danger"
              disabled={stale}
              onClick={() => perform((s) => command('stop', s))}
            >
              {d('stop')}
            </Button>
          )}
        </div>
        <fieldset disabled={locked || stale}>
          <div className={styles.grid}>
            <section>
              <label>
                {t('agent.studio.project')}
                <input value={p.name} onChange={(e) => edit({ name: e.target.value })} />
              </label>
              <label>
                {d('knowledge')}
                <textarea
                  rows={3}
                  value={p.knowledge}
                  onChange={(e) => edit({ knowledge: e.target.value })}
                />
              </label>
              <label>
                {d('file')}
                <input
                  type="file"
                  accept=".txt,.md"
                  onChange={(e) => {
                    const file = e.target.files?.[0];
                    e.target.value = '';
                    if (file)
                      void perform(async () => {
                        if (file.size > 6000) throw Error(d('invalid'));
                        edit({ knowledge: p.knowledge + '\n' + (await file.text()) });
                      });
                  }}
                />
              </label>
            </section>
            <section className={styles.controls}>
              <label>
                {d('schedule')}
                <input
                  type="datetime-local"
                  value={dateField(p.next)}
                  onChange={(e) =>
                    edit({ next: e.target.value ? new Date(e.target.value).toISOString() : '' })
                  }
                />
              </label>
              <label>
                {d('repeat')}
                <input
                  type="number"
                  min={0}
                  max={525600}
                  value={p.every_minutes}
                  onChange={(e) => edit({ every_minutes: Number(e.target.value) })}
                />
              </label>
              <small>{d('scheduleNote')}</small>
            </section>
          </div>
          <details>
            <summary>{t('agent.studio.batch')}</summary>
            <label>
              {t('agent.studio.member')}
              <select value={batchMember} onChange={(e) => setBatchMember(e.target.value)}>
                <option value="">—</option>
                {team.members.map((m) => (
                  <option key={m.id} value={m.id}>
                    {m.identity} · {m.model}
                  </option>
                ))}
              </select>
            </label>
            <label>
              {t('agent.studio.batch')}
              <textarea
                rows={3}
                value={batchInput}
                onChange={(e) => setBatchInput(e.target.value)}
              />
            </label>
            <Button
              variant="secondary"
              disabled={
                !batchMember || !batchInput.trim() || tasksFor(batchInput, true).length > 20
              }
              onClick={() => {
                const rows = tasksFor(batchInput, true);
                if (p.nodes.length + rows.length > 32) {
                  setError(d('invalid'));
                  return;
                }
                append(rows.map((task, i) => newNode(batchMember, task, p.nodes.length + i)));
                setBatchInput('');
              }}
            >
              + {d('step')} · {tasksFor(batchInput, true).length}
            </Button>
          </details>
          <details>
            <summary>{d('director')}</summary>
            <label>
              {t('agent.message')}
              <textarea value={brief} rows={3} onChange={(e) => setBrief(e.target.value)} />
            </label>
            <div className={styles.row}>
              {textMembers.map((m) => (
                <label key={m.id}>
                  <input
                    type="checkbox"
                    checked={members.includes(m.id)}
                    onChange={(e) =>
                      setMembers(
                        e.target.checked ? [...members, m.id] : members.filter((x) => x !== m.id)
                      )
                    }
                  />{' '}
                  {m.identity}
                </label>
              ))}
              {run?.state === 'completed' &&
              !dirty &&
              !p.next &&
              p.nodes.every((x) => textMembers.some((m) => m.id === x.employee)) ? (
                <Button
                  disabled={!brief.trim() || !members.length}
                  onClick={() => perform(continueChat)}
                >
                  {t('agent.send')} · {t('agent.transcript')}
                </Button>
              ) : (
                <Button
                  variant="secondary"
                  disabled={!brief.trim() || !members.length}
                  onClick={discussion}
                >
                  {d('discussion')}
                </Button>
              )}
            </div>
            <label>
              {t('agent.coordinator')}
              <select value={director} onChange={(e) => setDirector(e.target.value)}>
                <option value="">—</option>
                {textMembers.map((m) => (
                  <option key={m.id} value={m.id}>
                    {m.identity}
                  </option>
                ))}
              </select>
            </label>
            <Button disabled={!brief.trim() || !director} onClick={() => perform(plan)}>
              {d('plan')}
            </Button>
            <p>{progress}</p>
            {draft.length > 0 && (
              <>
                <ol>
                  {draft.map((n) => (
                    <li key={n.id}>
                      {team.members.find((m) => m.id === n.employee)?.identity} · {n.task}
                    </li>
                  ))}
                </ol>
                <Button
                  onClick={() => {
                    append(
                      draft.map((n) => ({ ...n, y: n.y + Math.ceil(p.nodes.length / 3) * 300 }))
                    );
                    setDraft([]);
                  }}
                >
                  {d('accept')}
                </Button>
              </>
            )}
          </details>
          <div className={styles.row}>
            <Button
              disabled={!team.members.length || p.nodes.length >= 32}
              onClick={() => append([newNode(team.members[0].id, '', p.nodes.length)])}
            >
              + {d('step')}
            </Button>
            <select
              style={{ width: 'min(100%,270px)' }}
              aria-label={d('step')}
              value={selected}
              onChange={(e) => select(e.target.value)}
            >
              {p.nodes.map((n, i) => (
                <option key={n.id} value={n.id}>
                  {i + 1} · {n.task.slice(0, 35)}
                </option>
              ))}
            </select>
          </div>
        </fieldset>
        <div className={styles.grid}>
          <section>
            <FlowBoard
              nodes={p.nodes}
              selected={selected}
              select={select}
              change={change}
              members={team.members}
              jobs={jobs}
              locked={locked || stale || busy}
              client={client}
              choose={setBrief}
            />
          </section>
          <section className={styles.controls}>
            {node ? (
              <fieldset disabled={locked || stale}>
                <label>
                  {t('agent.studio.member')}
                  <select
                    value={node.employee}
                    onChange={(e) =>
                      change({ ...node, employee: e.target.value, references: [], source: '' })
                    }
                  >
                    {team.members.map((m) => (
                      <option key={m.id} value={m.id}>
                        {m.identity} · {m.model}
                      </option>
                    ))}
                  </select>
                </label>
                <label>
                  {t('agent.message')}
                  <textarea
                    rows={5}
                    value={node.task}
                    onChange={(e) => change({ ...node, task: e.target.value })}
                  />
                </label>
                {employeeModel?.reference_upload_available && (
                  <label>
                    {t('agent.studio.images')}
                    <input
                      type="file"
                      multiple
                      accept="image/jpeg,image/png,image/webp"
                      key={node.id}
                      onChange={(e) => {
                        const files = Array.from(e.target.files ?? []);
                        void perform(async (s) => {
                          const ids = [];
                          for (const file of files) ids.push(await client.upload(file, s));
                          change({ ...node, references: ids });
                        });
                      }}
                    />
                    <small>{node.references?.join(', ')}</small>
                  </label>
                )}
                {needsSource && (
                  <label>
                    {t('agent.studio.source')}
                    <input
                      type="file"
                      accept="video/mp4"
                      key={node.id}
                      onChange={(e) => {
                        const f = e.target.files?.[0];
                        if (f)
                          void perform(async (s) =>
                            change({ ...node, source: await client.upload(f, s, true) })
                          );
                      }}
                    />
                    <small>{node.source}</small>
                  </label>
                )}
                <strong>{d('after')}</strong>
                {p.nodes.map(
                  (n, i) =>
                    n.id !== node.id && (
                      <label key={n.id}>
                        <input
                          type="checkbox"
                          checked={node.after.includes(n.id)}
                          disabled={dependsOn(p.nodes, n.id, node.id)}
                          onChange={(e) =>
                            change({
                              ...node,
                              after: e.target.checked
                                ? [...node.after, n.id]
                                : node.after.filter((x) => x !== n.id),
                            })
                          }
                        />{' '}
                        {i + 1} · {n.task.slice(0, 38)}
                      </label>
                    )
                )}
                <Button
                  variant="secondary"
                  onClick={() => {
                    const rest = p.nodes
                      .filter((n) => n.id !== selected)
                      .map((n) => ({ ...n, after: n.after.filter((x) => x !== selected) }));
                    edit({ nodes: rest });
                    select(rest[0]?.id || '');
                  }}
                >
                  {d('delete')}
                </Button>
              </fieldset>
            ) : (
              <p>
                {t('agent.studio.member')} → {d('step')} → {d('save')} → {d('start')}
              </p>
            )}
          </section>
        </div>
        <details>
          <summary>{d('history')}</summary>
          {p.history?.map((item) => (
            <details key={item.id}>
              <summary>
                {new Date(item.started).toLocaleString()} ·{' '}
                {t('agent.status.' + item.state, { defaultValue: item.state })}
              </summary>
              {Object.values(item.jobs).map((id) => (
                <TaskResult
                  key={id}
                  client={client}
                  job={tasks.find((j) => j.id === id) ?? { id, status: '' }}
                />
              ))}
            </details>
          ))}
        </details>
        <details>
          <summary>
            {t('agent.studio.budget')} · {month} UTC
          </summary>
          {team.members.map((m) => {
            const used = tasks
              .filter((j) => j.employee_id === m.id && j.created_at?.startsWith(month))
              .reduce((total, j) => total + (j.charged_credits || j.reserved_credits || 0), 0);
            return (
              <p key={m.id}>
                {m.identity} · {used} / {m.budget || '∞'}{' '}
                {m.budget > 0 && <progress max={m.budget} value={used} />}
              </p>
            );
          })}
        </details>
      </fieldset>
    </section>
  );
}
