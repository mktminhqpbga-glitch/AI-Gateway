import { useEffect, useRef, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { apiClient } from '@/services/api';
import { useAuthStore } from '@/stores';
import { tenantRequest } from './tenantApi';
import styles from './TenantConnectionTest.module.scss';

type Check = { name: string; ok: boolean; milliseconds: number; info: string };
type ProbeKind = 'text' | 'image' | 'video';
const probeKinds: ProbeKind[] = ['text', 'image', 'video'];
type Model = {
  id: string;
  provider: string;
  image_generation?: boolean;
  video_generation?: boolean;
  tenant_video_generation?: boolean;
};

export function TenantConnectionTest() {
  const { t } = useTranslation();
  const apiBase = useAuthStore((state) => state.apiBase);
  const managementKey = useAuthStore((state) => state.managementKey);
  const [checks, setChecks] = useState<Check[]>([]);
  const [models, setModels] = useState<Model[]>([]);
  const [kind, setKind] = useState<ProbeKind>('text');
  const [model, setModel] = useState('');
  const [busy, setBusy] = useState(false);
  const sequence = useRef(0);
  const probeLabel = t(`tenant_tools.probe_${kind}`);
  const availableModels = models.filter((item) => {
    if (kind === 'image') return item.image_generation;
    if (kind === 'video') return item.video_generation;
    return !item.image_generation && !item.video_generation && !item.tenant_video_generation;
  });

  useEffect(() => {
    sequence.current++;
    setChecks([]);
    setModels([]);
    setModel('');
    setBusy(false);
    const invalidate = () => {
      sequence.current++;
    };
    return invalidate;
  }, [apiBase, managementKey]);

  const run = async (probeAI: boolean) => {
    const seq = ++sequence.current;
    const current = () => sequence.current === seq;
    const client = apiClient.captureConnection(current);
    setBusy(true);
    if (probeAI) {
      setChecks((rows) => rows.filter((row) => row.name !== probeLabel));
    } else {
      setChecks([]);
      setModels([]);
      setModel('');
    }
    const perform = async (name: string, operation: () => Promise<string>) => {
      const start = performance.now();
      try {
        const info = await operation();
        if (current())
          setChecks((rows) => [
            ...rows,
            { name, ok: true, milliseconds: Math.round(performance.now() - start), info },
          ]);
      } catch (error) {
        if (current())
          setChecks((rows) => [
            ...rows,
            {
              name,
              ok: false,
              milliseconds: Math.round(performance.now() - start),
              info: error instanceof Error ? error.message : String(error),
            },
          ]);
      }
    };
    if (probeAI) {
      await perform(probeLabel, async () => {
        const result = await client.post<{ ok: boolean; status: number; duration_ms: number; provider?: string; stage?: string; reason?: string }>(
          '/server/connection-test',
          { model, kind },
          { timeout: 130000 }
        ).catch((error: unknown) => {
          if (error instanceof Error && 'status' in error && error.status === 499) {
            throw new Error(t('tenant_tools.ai_probe_timeout'));
          }
          throw error;
        });
        if (!result.ok) {
          if (result.reason === 'probe_timeout' ||
              (result.status === 499 && result.reason === 'upstream_timeout')) {
            throw new Error(t('tenant_tools.ai_probe_timeout'));
          }
          const cause = result.reason === 'upstream_timeout'
            ? t('tenant_tools.ai_timeout', { defaultValue: 'Timed out waiting for the AI/provider route.' })
            : result.reason === 'provider_auth_rejected'
              ? t('tenant_tools.ai_auth_rejected', { defaultValue: 'The provider rejected authentication.' })
              : result.reason === 'provider_rate_limited'
                ? t('tenant_tools.ai_rate_limited', { defaultValue: 'The provider rate limited the request.' })
                : result.reason === 'invalid_ai_response'
                  ? t('tenant_tools.ai_invalid_response', { defaultValue: 'The provider returned no valid AI content.' })
                  : t('tenant_tools.ai_upstream_failed', { defaultValue: 'The AI/provider route failed.' });
          throw new Error(`${t('tenant_tools.ai_failed', { status: result.status })} ${cause} · ${model} · ${result.provider || 'unknown'} · ${result.stage || 'chat_completions'}`);
        }
        return t(kind === 'text' ? 'tenant_tools.ai_ok' : 'tenant_tools.media_ok', {
          model,
          ms: result.duration_ms,
        });
      });
    } else {
      await perform(t('tenant_tools.management'), async () => {
        await client.get('/config');
        return t('tenant_tools.management_ok');
      });
      if (!current()) return;
      await perform(t('tenant_tools.catalog'), async () => {
        const result = await tenantRequest<{ data: Model[] }>('/catalog');
        if (current()) {
          setModels(result.data);
          setModel('');
        }
        if (!result.data.length) throw new Error(t('tenant_tools.no_models'));
        return t('tenant_tools.model_count', { count: result.data.length });
      });
      if (!current()) return;
      await perform(t('tenant_tools.storage'), async () => {
        await tenantRequest('/task-storage');
        return t('tenant_tools.storage_ok');
      });
    }
    if (current()) setBusy(false);
  };

  return (
    <section className={styles.root}>
      <header>
        <div>
          <h2>{t('tenant_tools.test_title')}</h2>
          <p>{apiBase}</p>
        </div>
        <button className="btn btn-primary" disabled={busy} onClick={() => void run(false)}>
          {busy ? t('tenant_tools.testing') : t('tenant_tools.run_checks')}
        </button>
      </header>
      <p>{t('tenant_tools.check_description')}</p>
      <div className={styles.checks} aria-live="polite">
        {checks.map((check) => (
          <article key={check.name} className={styles.check}>
            <strong>{check.name}</strong>
            <span className={check.ok ? styles.success : styles.error}>
              {t(check.ok ? 'tenant_tools.passed' : 'tenant_tools.failed')} · {check.milliseconds}{' '}
              ms
            </span>
            <p>{check.info}</p>
          </article>
        ))}
      </div>
      <section className={styles.probe}>
        <h3>{t('tenant_tools.ai_test')}</h3>
        <p>{t('tenant_tools.cost_notice')}</p>
        <label>
          {t('tenant_tools.probe_kind')}
          <select
            value={kind}
            disabled={busy}
            onChange={(event) => {
              const nextKind = probeKinds.find((item) => item === event.target.value);
              if (!nextKind) return;
              setKind(nextKind);
              setModel('');
            }}
          >
            {probeKinds.map((item) => (
              <option key={item} value={item}>{t(`tenant_tools.probe_${item}`)}</option>
            ))}
          </select>
        </label>
        <label>
          {t('tenant_tools.probe_model')}
          <select value={model} disabled={busy} onChange={(event) => setModel(event.target.value)}>
            <option value="">{t('tenant_tools.select_model')}</option>
            {availableModels.map((item) => (
              <option key={item.id} value={item.id}>
                {item.id} ({item.provider})
              </option>
            ))}
          </select>
        </label>
        {models.length > 0 && availableModels.length === 0 && (
          <p>{t('tenant_tools.no_probe_models')}</p>
        )}
        <button
          className="btn btn-secondary"
          disabled={busy || !model}
          onClick={() => void run(true)}
        >
          {t('tenant_tools.run_ai')}
        </button>
      </section>
    </section>
  );
}
