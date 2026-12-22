import { useEffect, useState, useRef } from 'react';
import { useTranslation } from 'react-i18next';
import { useAuthStore } from '@/stores';
import { Button } from '@/components/ui/Button';
import { normalizeApiBase } from '@/utils/connection';
import { importMuseFile, museApi, type Account } from './museApi';
import styles from './TenantAccountsPanel.module.scss';

type Props = {
  keys: { id: string; prefix: string; user_id: string; status: string }[];
  users: { id: string; name: string; status: string }[];
};
const example = '[{"id":"video-01","daily_limit":10,"cookie":"session=EXAMPLE","proxy":""}]';
export function MuseAccounts({ keys, users }: Props) {
  const { t } = useTranslation();
  const [accounts, setAccounts] = useState<Account[]>([]);
  const [busy, setBusy] = useState(false);
  const [message, setMessage] = useState('');
  const [target, setTarget] = useState('');
  const [query, setQuery] = useState('');
  const file = useRef<HTMLInputElement>(null);
  const active = useRef<AbortController | null>(null);
  const base = useAuthStore((s) => s.apiBase);
  const secret = useAuthStore((s) => s.managementKey);
  const options = keys.filter(
    (k) => k.status === 'active' && users.some((u) => u.id === k.user_id && u.status === 'active')
  );
  const keySelected = options.some((k) => k.id === target);
  useEffect(() => {
    setAccounts([]);
    setTarget('');
    setBusy(false);
    setMessage('');
    setQuery('');
    if (file.current) file.current.value = '';
    return () => active.current?.abort();
  }, [base, secret]);
  async function refresh(row?: Account, upload?: File) {
    if (active.current && !active.current.signal.aborted) return;
    const ctrl = new AbortController();
    active.current = ctrl;
    setBusy(true);
    setMessage('');
    let imported = 0;
    try {
      if (upload && keySelected) {
        imported = await importMuseFile(
          normalizeApiBase(base) || window.location.origin,
          secret,
          target,
          upload,
          ctrl.signal
        );
        if (!ctrl.signal.aborted && file.current) file.current.value = '';
      }
      if (row) await museApi.change(row, ctrl.signal);
      const next = await museApi.list(ctrl.signal);
      if (!ctrl.signal.aborted) {
        setAccounts(next.map((a) => ({ ...a, limit: a.limit || a.daily_limit })));
        if (imported) setMessage(t('tenant_ui.muse_added') + ' ' + imported);
      }
    } catch (e) {
      if (!ctrl.signal.aborted) {
        const code = e instanceof Error ? e.message : '';
        setMessage(
          imported
            ? t('tenant_ui.muse_added') + ' ' + imported
            : t('tenant_ui.muse_error') + ' ' + (/^(400|403|413|409)$/.test(code) ? code : '')
        );
      }
    } finally {
      if (active.current === ctrl) {
        active.current = null;
        setBusy(false);
      }
    }
  }
  const visible = accounts.filter(
    (a) => (!target || target === a.key_id) && a.id.includes(query.trim().toLowerCase())
  );
  const remaining = visible.reduce(
    (sum, a) => sum + (a.paused ? 0 : Math.max(0, (a.limit || a.daily_limit) - a.used)),
    0
  );
  return (
    <details
      className={styles.list}
      onToggle={(e) => {
        if (e.currentTarget.open) void refresh();
      }}
    >
      <summary>Muse HTTP · {t('tenant_ui.muse_pool')}</summary>
      <fieldset disabled={busy} className={styles.musePanel}>
        <select
          className={styles.statusFilter}
          aria-label={t('tenant_ui.api_keys')}
          value={target}
          onChange={(e) => {
            setTarget(e.target.value);
            setMessage('');
            if (file.current) file.current.value = '';
          }}
        >
          <option value="">{t('tenant_ui.muse_choose')}</option>
          {options.map((k) => (
            <option key={k.id} value={k.id}>
              {users.find((u) => u.id === k.user_id)?.name} · {k.prefix} · {k.id.slice(0, 8)}
            </option>
          ))}
        </select>
        <small>{t('tenant_ui.muse_help')}</small>
        <code>{example}</code>
        <div className={styles.actions}>
          <input
            ref={file}
            type="file"
            aria-label={t('tenant_ui.muse_import') + ' JSON'}
            accept=".json,application/json"
            disabled={!keySelected}
          />
          <Button
            disabled={!keySelected}
            onClick={() => {
              const f = file.current?.files?.[0];
              if (f) void refresh(undefined, f);
              else setMessage(t('tenant_ui.muse_help'));
            }}
          >
            {t('tenant_ui.muse_import')}
          </Button>
          <Button variant="secondary" onClick={() => refresh()}>
            {t('common.refresh')}
          </Button>
        </div>
        {message && <p role="status">{message}</p>}
        <div className={styles.actions}>
          <input
            type="search"
            placeholder={t('tenant_ui.muse_search')}
            aria-label={t('tenant_ui.muse_search')}
            value={query}
            onChange={(e) => setQuery(e.target.value)}
          />
          <strong>
            {visible.length} / {accounts.length}
          </strong>
          <small>
            {t('tenant_ui.task_status.running')} {visible.filter((x) => x.running).length} ·{' '}
            {t('tenant_ui.muse_remaining')} {remaining}
          </small>
        </div>
        <div className={styles.customerList}>
          {visible.map((row) => (
            <div key={row.id} className={styles.actions}>
              <strong>{row.id}</strong>
              <small>
                {row.key_id.slice(0, 8)}… · Proxy {row.proxy_enabled ? '✓' : '—'} · {row.day} UTC ·{' '}
                {row.used} / {row.limit || row.daily_limit}{' '}
                {row.running ? ' · ' + t('tenant_ui.task_status.running') : ''}
              </small>
              <label>
                {t('tenant_ui.quota')}{' '}
                <input
                  type="number"
                  min={1}
                  max={row.daily_limit}
                  value={row.limit || ''}
                  onChange={(e) =>
                    setAccounts(
                      accounts.map((a) =>
                        a.id === row.id ? { ...a, limit: Number(e.target.value) } : a
                      )
                    )
                  }
                />
              </label>
              <label>
                <input
                  type="checkbox"
                  checked={row.paused}
                  onChange={(e) =>
                    setAccounts(
                      accounts.map((a) =>
                        a.id === row.id ? { ...a, paused: e.target.checked } : a
                      )
                    )
                  }
                />
                {t('tenant_ui.disabled')}
              </label>
              <Button
                disabled={
                  !Number.isSafeInteger(row.limit) || row.limit < 1 || row.limit > row.daily_limit
                }
                onClick={() => refresh(row)}
              >
                {t('common.save')}
              </Button>
            </div>
          ))}
        </div>
      </fieldset>
    </details>
  );
}
