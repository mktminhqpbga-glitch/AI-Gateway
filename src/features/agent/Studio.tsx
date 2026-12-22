import { Output, Preview } from './Output';
import { ProjectDesk } from './ProjectDesk';
import { ToolHub } from './ToolHub';
import { useEffect, useRef, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { Button } from '@/components/ui/Button';
import type { AgentModel, Job, createAgentClient } from './agentApi';
import { parseBackup, tasksFor, runStudioBatch, type Team, type Member } from './team';
import styles from './Studio.module.scss';

type Client = ReturnType<typeof createAgentClient>;
export function Studio({ client, models }: { client: Client; models: AgentModel[] }) {
  const { t } = useTranslation();
  const [tab, setTab] = useState('studio');
  const [team, setTeam] = useState<Team>();
  const [selected, select] = useState('');
  const [dirty, setDirty] = useState(false);
  const [prompt, setPrompt] = useState('');
  const [parallel, setParallel] = useState(false);
  const [batch, setBatch] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const [jobs, setJobs] = useState<Job[]>([]);
  const [refs, setRefs] = useState<File[]>([]);
  const [source, setSource] = useState<File>();
  const current = useRef<AbortController | null>(null);
  const member = team?.members.find((m) => m.id === selected);
  const model = models.find((m) => m.id === member?.model);
  const needsSource = ['muse-http-video-edit', 'muse-http-video-extend'].includes(
    model?.muse_operation ?? ''
  );
  const canParallel = batch && model?.provider === 'muse-http' && model.type === 'video';
  const rows = tasksFor(prompt, batch);
  useEffect(() => () => current.current?.abort(), []);
  async function perform(work: (signal: AbortSignal) => Promise<void>) {
    if (current.current) return;
    const ctrl = new AbortController();
    current.current = ctrl;
    setBusy(true);
    setError('');
    try {
      await work(ctrl.signal);
    } catch (e) {
      setError(
        (ctrl.signal.aborted ? t('agent.cancelPending') : String(e)) + ' ' + t('agent.checkJob')
      );
    } finally {
      current.current = null;
      setBusy(false);
    }
  }
  function update(next: Team) {
    setTeam(next);
    setDirty(true);
  }
  function change(patch: Partial<Member>) {
    if (!team) return;
    update({
      ...team,
      members: team.members.map((m) => (m.id === selected ? { ...m, ...patch } : m)),
    });
  }
  function pick(id: string) {
    setParallel(false);
    select(id);
    setSource(undefined);
    setRefs([]);
    setPrompt('');
  }
  function add() {
    if (!team) return;
    const id = 'emp-' + crypto.randomUUID();
    update({
      ...team,
      members: [
        ...team.members,
        { id, identity: '', soul: '', memory: '', skills: '', model: '', project: '', budget: 0 },
      ],
    });
    pick(id);
  }
  function exportTeam() {
    if (!team) return;
    const a = document.createElement('a');
    a.href = URL.createObjectURL(
      new Blob(
        [
          JSON.stringify(
            { format: 'gateway-team-v1', members: team.members, knowledge: team.knowledge },
            null,
            2
          ),
        ],
        { type: 'application/json' }
      )
    );
    a.download = 'gateway-team.json';
    a.click();
    setTimeout(() => URL.revokeObjectURL(a.href), 10000);
  }
  const refresh = async (signal: AbortSignal) => {
    const data = await client.jobs(signal);
    setJobs(data.filter((j) => j.employee_id).slice(0, 100));
  };
  function record(job: Job) {
    setJobs((prev) =>
      [{ ...job, employee_id: selected }, ...prev.filter((j) => j.id !== job.id)].slice(0, 100)
    );
  }
  async function submit(signal: AbortSignal) {
    if (
      !member ||
      dirty ||
      !model ||
      !rows.length ||
      rows.length > 20 ||
      !['text', 'video', 'image'].includes(model.type)
    )
      return;
    if (
      model.muse_operation &&
      (refs.length > 7 ||
        refs.some((file) => file.size > 2097152) ||
        refs.reduce((sum, file) => sum + file.size, 0) > 2800000 ||
        (source && source.size > 20000000))
    ) {
      throw Error(t('agent.studio.limits'));
    }
    const input: Record<string, unknown> = {};
    if (needsSource && source) input.source_media_id = await client.upload(source, signal, true);
    const images = [];
    if (model.reference_upload_available)
      for (const f of refs) images.push(await client.upload(f, signal));
    if (images.length) input.references = images;
    await runStudioBatch(
      rows,
      Boolean(canParallel && parallel),
      signal,
      async (row, index) => {
        signal.throwIfAborted();
        const id = await client.submit(
          model.id,
          model.type as 'text' | 'image' | 'video',
          { ...input, prompt: row },
          member.id,
          model.type === 'image' && images.length > 0
        );
        setPrompt(rows.slice(index + 1).join('\n'));
        record({ id, status: 'queued' });
        return id;
      },
      async (id) => {
        const job = await client.wait(id, signal, (status) => record({ id, status }));
        record(job);
        if (job.status !== 'completed') throw Error(job.error || job.status);
      },
      (id) => client.cancel(id)
    );
    setPrompt('');
  }
  return (
    <details
      className={styles.studio}
      onToggle={(e) => {
        if (e.currentTarget.open && !team && !busy)
          void perform(async (signal) => {
            const data = await client.getTeam(signal);
            setTeam(data);
            pick(data.members[0]?.id ?? '');
            await refresh(signal);
          });
      }}
    >
      <summary>{t('agent.studio.title')}</summary>
      {error && <p role="alert">{error}</p>}
      {busy && <Button onClick={() => current.current?.abort()}>{t('agent.stop')}</Button>}
      {team && (
        <>
          <div className={styles.tabs}>
            {['studio', 'projects', 'mcp'].map((id) => (
              <Button
                key={id}
                disabled={busy}
                variant={tab === id ? 'primary' : 'secondary'}
                aria-pressed={tab === id}
                onClick={() => setTab(id)}
              >
                {t('agent.desk.' + id)}
              </Button>
            ))}
          </div>
          <div hidden={tab !== 'projects'}>
            {tab === 'projects' && dirty && <p>{t('agent.desk.saveFirst')}</p>}
            <ProjectDesk
              active={tab === 'projects' && !dirty}
              client={client}
              models={models}
              team={team}
            />
          </div>
          <div hidden={tab !== 'mcp'}>
            <ToolHub
              client={client}
              active={tab === 'mcp'}
              onAdd={(value) => {
                update({ ...team, knowledge: [team.knowledge, value].filter(Boolean).join('\n') });
                setTab('studio');
              }}
            />
          </div>
          <div hidden={tab !== 'studio'}>
            <fieldset disabled={busy} className={styles.layout}>
              <section>
                <div className={styles.actions}>
                  <Button onClick={add} disabled={team.members.length >= 50}>
                    + {t('agent.studio.member')}
                  </Button>
                  {member && (
                    <Button
                      variant="secondary"
                      onClick={() => {
                        if (!window.confirm(t('agent.desk.remove'))) return;
                        const members = team.members.filter((x) => x.id !== selected);
                        update({ ...team, members });
                        pick(members[0]?.id ?? '');
                      }}
                    >
                      {t('agent.desk.delete')}
                    </Button>
                  )}
                  <Button variant="secondary" onClick={exportTeam}>
                    {t('agent.studio.export')}
                  </Button>
                </div>
                <label>
                  {t('agent.studio.import')}
                  <input
                    type="file"
                    accept=".json"
                    onChange={(e) => {
                      const f = e.target.files?.[0];
                      e.target.value = '';
                      if (f)
                        void perform(async () => {
                          if (f.size > 512000) throw Error(t('agent.studio.invalid'));
                          try {
                            const next = parseBackup(await f.text(), team.version);
                            update(next);
                            pick(next.members[0]?.id ?? '');
                          } catch {
                            throw Error(t('agent.studio.invalid'));
                          }
                        });
                    }}
                  />
                </label>
                <label>
                  {t('agent.studio.knowledge')}
                  <textarea
                    value={team.knowledge}
                    onChange={(e) => update({ ...team, knowledge: e.target.value })}
                  />
                </label>
                <label>
                  {t('agent.studio.member')}
                  <select value={selected} onChange={(e) => pick(e.target.value)}>
                    {team.members.map((m) => (
                      <option key={m.id} value={m.id}>
                        {m.project} · {m.identity || m.id}
                      </option>
                    ))}
                  </select>
                </label>
                {member && (
                  <>
                    {(['identity', 'project', 'soul', 'memory', 'skills'] as const).map((field) => (
                      <label key={field}>
                        {t('agent.studio.' + field)}
                        <input
                          value={member[field]}
                          onChange={(e) => change({ [field]: e.target.value })}
                        />
                      </label>
                    ))}
                    <label>
                      {t('agent.studio.budget')}
                      <input
                        type="number"
                        min={0}
                        value={member.budget}
                        onChange={(e) => change({ budget: Number(e.target.value) })}
                      />
                    </label>
                    <label>
                      {t('agent.chooseModel')}
                      <select
                        value={member.model}
                        onChange={(e) => {
                          change({ model: e.target.value });
                          setSource(undefined);
                          setRefs([]);
                        }}
                      >
                        <option value="">{t('agent.chooseModel')}</option>
                        {models.map((m) => (
                          <option key={m.id} value={m.id}>
                            {m.provider} · {m.id}
                          </option>
                        ))}
                      </select>
                    </label>
                  </>
                )}
                <Button
                  disabled={
                    !dirty ||
                    team.members.some(
                      (m) => !m.identity.trim() || !models.some((x) => x.id === m.model)
                    )
                  }
                  onClick={() =>
                    perform(async (signal) => {
                      const saved = await client.saveTeam(team, signal);
                      setTeam({ ...team, version: saved.version });
                      setDirty(false);
                    })
                  }
                >
                  {t('agent.studio.save')}
                  {dirty ? ' *' : ''}
                </Button>
              </section>
              <section>
                <div key={selected + member?.model}>
                  {needsSource && (
                    <label>
                      {t('agent.studio.source')}
                      <input
                        type="file"
                        accept="video/mp4"
                        onChange={(e) => setSource(e.target.files?.[0])}
                      />
                    </label>
                  )}
                  {model?.reference_upload_available && (
                    <label>
                      {t('agent.studio.images')}
                      <input
                        type="file"
                        accept="image/png,image/jpeg,image/webp"
                        multiple
                        onChange={(e) => setRefs(Array.from(e.target.files ?? []))}
                      />
                    </label>
                  )}
                </div>
                <label>
                  {t('agent.message')}
                  <textarea rows={5} value={prompt} onChange={(e) => setPrompt(e.target.value)} />
                </label>
                <label>
                  <input
                    type="checkbox"
                    checked={batch}
                    onChange={(e) => {
                      setBatch(e.target.checked);
                      setParallel(false);
                    }}
                  />{' '}
                  {t('agent.studio.batch')}
                </label>
                {canParallel && (
                  <label>
                    <input
                      type="checkbox"
                      checked={parallel}
                      onChange={(e) => setParallel(e.target.checked)}
                    />{' '}
                    {t('tenant_ui.muse_parallel')}
                  </label>
                )}
                <div className={styles.actions}>
                  <Button
                    disabled={
                      dirty ||
                      !model ||
                      !rows.length ||
                      rows.length > 20 ||
                      (needsSource && !source)
                    }
                    onClick={() => perform(submit)}
                  >
                    {t('agent.send')} · {rows.length}
                  </Button>
                  <Button variant="secondary" onClick={() => perform(refresh)}>
                    {t('agent.studio.refresh')}
                  </Button>
                </div>
                <div className={styles.canvas} aria-live="polite">
                  {jobs
                    .filter((j) => j.employee_id === selected)
                    .map((j) => {
                      const media = j.output?.media_id || j.output?.data?.[0]?.media_id;
                      return (
                        <article key={j.id}>
                          <strong>
                            {t('agent.status.' + j.status, { defaultValue: j.status })}
                          </strong>
                          <small>{j.id}</small>
                          <Output
                            text={j.output?.choices?.[0]?.message?.content || j.error || ''}
                            choose={setPrompt}
                          />
                          {media ? (
                            <Preview client={client} id={media} />
                          ) : (
                            !j.output && (
                              <Button
                                variant="secondary"
                                onClick={() =>
                                  perform(async (signal) =>
                                    record(await client.getJob(j.id, signal))
                                  )
                                }
                              >
                                {t('agent.taskDetails')}
                              </Button>
                            )
                          )}
                        </article>
                      );
                    })}
                </div>
              </section>
            </fieldset>
          </div>
        </>
      )}
    </details>
  );
}
