import { useEffect, useId, useRef, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { Button } from '@/components/ui/Button';
import type { Job, createAgentClient } from './agentApi';
import { Output, Preview } from './Output';
import type { FlowNode } from './projects';
import type { Member } from './team';
import styles from './FlowBoard.module.scss';
type Client = ReturnType<typeof createAgentClient>;

export function TaskResult({
  job,
  client,
  choose,
}: {
  job: Job;
  client: Client;
  choose?: (s: string) => void;
}) {
  const { t } = useTranslation();
  const [detail, setDetail] = useState<Job>();
  const [error, setError] = useState('');
  const [visible, show] = useState(false);
  const active = useRef<AbortController | null>(null);
  useEffect(() => () => active.current?.abort(), []);
  async function load() {
    active.current?.abort();
    const ac = new AbortController();
    active.current = ac;
    try {
      const current = await client.getJob(job.id, ac.signal);
      if (!ac.signal.aborted) {
        setDetail(current);
        show(true);
        setError('');
      }
    } catch (e) {
      if (!ac.signal.aborted) setError(String(e));
    }
  }
  const media = detail?.output?.media_id || detail?.output?.data?.[0]?.media_id;
  return (
    <>
      <small>{job.id}</small>
      {job.error && <p>{job.error}</p>}
      <div className={styles.row}>
        <Button
          variant="secondary"
          size="sm"
          onClick={() => (visible ? show(false) : void load())}
          aria-expanded={visible}
        >
          {t('agent.taskDetails')}
        </Button>
        {job.status === 'queued' && (
          <Button
            size="sm"
            variant="secondary"
            onClick={() => {
              void client.cancel(job.id).catch((e) => setError(String(e)));
            }}
          >
            {t('agent.stop')}
          </Button>
        )}
      </div>
      {error && <p role="alert">{error}</p>}
      {visible && detail && (
        <>
          <small>
            {t('agent.desk.credits')} · {detail.charged_credits ?? 0} /{' '}
            {detail.reserved_credits ?? 0}
          </small>
          <Output
            text={detail.output?.choices?.[0]?.message?.content || detail.error || ''}
            choose={choose}
          />
          {media && <Preview id={media} client={client} />}
        </>
      )}
    </>
  );
}

type Props = {
  nodes: FlowNode[];
  members: Member[];
  jobs: Record<string, Job>;
  selected: string;
  select: (id: string) => void;
  change: (n: FlowNode) => void;
  locked: boolean;
  client: Client;
  choose: (s: string) => void;
};
const bound = (value: number) => Math.max(0, Math.min(8000, Math.round(value)));
export function FlowBoard({
  nodes,
  members,
  jobs,
  selected,
  select,
  change,
  locked,
  client,
  choose,
}: Props) {
  const { t } = useTranslation();
  const [zoom, setZoom] = useState(1);
  const [drag, setDrag] = useState<{ id: string; dx: number; dy: number }>();
  const plane = useRef<HTMLDivElement>(null);
  const w = Math.max(1020, ...nodes.map((n) => n.x + 360));
  const h = Math.max(450, ...nodes.map((n) => n.y + 350));
  const marker = useId();
  return (
    <>
      <div className={styles.row}>
        <strong>Canvas · {nodes.length}</strong>
        <Button
          size="sm"
          variant="secondary"
          onClick={() => setZoom((z) => Math.max(0.4, z - 0.1))}
        >
          −
        </Button>
        <Button size="sm" variant="secondary" onClick={() => setZoom(1)}>
          {Math.round(zoom * 100)}%
        </Button>
        <Button
          size="sm"
          variant="secondary"
          onClick={() => setZoom((z) => Math.min(1.6, z + 0.1))}
        >
          +
        </Button>
        <span>{t('agent.desk.drag')}</span>
      </div>
      <div className={styles.window}>
        <div style={{ width: w * zoom, height: h * zoom, overflow: 'hidden' }}>
          <div
            className={styles.plane}
            ref={plane}
            style={{ width: w, height: h, transform: 'scale(' + zoom + ')' }}
          >
            <svg width={w} height={h} aria-hidden="true">
              <defs>
                <marker
                  id={marker}
                  markerWidth="7"
                  markerHeight="7"
                  refX="6"
                  refY="3"
                  orient="auto"
                >
                  <path d="M0,0 L6,3 L0,6 Z" fill="currentColor" />
                </marker>
              </defs>
              {nodes.flatMap((n) =>
                n.after.map((dep) => {
                  const from = nodes.find((d) => d.id === dep);
                  if (!from) return null;
                  const x = from.x + 268,
                    y = from.y + 32,
                    off = Math.max(22, Math.abs(n.x - x) / 2);
                  return (
                    <path
                      key={dep + n.id}
                      fill="none"
                      stroke="currentColor"
                      strokeWidth={2}
                      d={`M${x} ${y} C${x + off} ${y},${n.x - off} ${n.y + 32},${n.x} ${n.y + 32}`}
                      markerEnd={'url(#' + marker + ')'}
                    />
                  );
                })
              )}
            </svg>
            {nodes.map((n, i) => {
              const job = jobs[n.id];
              return (
                <article
                  key={n.id}
                  className={styles.node}
                  data-current={n.id === selected}
                  style={{ left: n.x, top: n.y }}
                >
                  <button
                    type="button"
                    className={styles.grip}
                    onClick={() => select(n.id)}
                    onPointerDown={(e) => {
                      select(n.id);
                      if (locked || !plane.current) return;
                      const rect = plane.current.getBoundingClientRect();
                      e.currentTarget.setPointerCapture(e.pointerId);
                      setDrag({
                        id: n.id,
                        dx: (e.clientX - rect.left) / zoom - n.x,
                        dy: (e.clientY - rect.top) / zoom - n.y,
                      });
                    }}
                    onPointerMove={(e) => {
                      if (locked || drag?.id !== n.id || !plane.current) return;
                      const r = plane.current.getBoundingClientRect();
                      change({
                        ...n,
                        x: bound((e.clientX - r.left) / zoom - drag.dx),
                        y: bound((e.clientY - r.top) / zoom - drag.dy),
                      });
                    }}
                    onLostPointerCapture={() => setDrag(undefined)}
                    onKeyDown={(e) => {
                      if (
                        locked ||
                        !['ArrowDown', 'ArrowUp', 'ArrowLeft', 'ArrowRight'].includes(e.key)
                      )
                        return;
                      e.preventDefault();
                      change({
                        ...n,
                        x: bound(
                          n.x + (e.key === 'ArrowLeft' ? -20 : e.key === 'ArrowRight' ? 20 : 0)
                        ),
                        y: bound(
                          n.y + (e.key === 'ArrowUp' ? -20 : e.key === 'ArrowDown' ? 20 : 0)
                        ),
                      });
                    }}
                  >
                    {i + 1} · {members.find((m) => m.id === n.employee)?.identity || n.employee}
                  </button>
                  <div className={styles.cardBody}>
                    <p>{n.task}</p>
                    <strong>
                      {t('agent.status.' + (job?.status || 'waiting'), {
                        defaultValue: job?.status || '',
                      })}
                    </strong>
                    {job && <TaskResult key={job.id} job={job} client={client} choose={choose} />}
                  </div>
                </article>
              );
            })}
          </div>
        </div>
      </div>
    </>
  );
}
