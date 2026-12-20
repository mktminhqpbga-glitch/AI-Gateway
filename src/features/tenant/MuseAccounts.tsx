import { useEffect, useState, useRef } from 'react';
import { useTranslation } from 'react-i18next';
import { useAuthStore } from '@/stores';
import { Button } from '@/components/ui/Button';
import { museApi, type Account } from './museApi';
import styles from './TenantAccountsPanel.module.scss';

export function MuseAccounts() {
  const { t } = useTranslation();
  const [accounts, setAccounts] = useState<Account[]>([]);
  const [busy, setBusy] = useState(false);
  const [message, setMessage] = useState('');
  const active = useRef<AbortController | null>(null);
  const base = useAuthStore((s) => s.apiBase);
  const secret = useAuthStore((s) => s.managementKey);
  useEffect(() => {
    setAccounts([]);
    setBusy(false);
    setMessage('');
    return () => active.current?.abort();
  }, [base, secret]);
  async function refresh(row?: Account) {
    active.current?.abort();
    const ctrl = new AbortController();
    active.current = ctrl;
    setBusy(true);
    setMessage('');
    try {
      if (row) await museApi.change(row, ctrl.signal);
      const next = await museApi.list(ctrl.signal);
      if (!ctrl.signal.aborted) {
        setAccounts(next);
        if (!next.length) setMessage('MUSE_HTTP_ACCOUNTS_FILE · 0');
      }
    } catch (e) {
      if (!ctrl.signal.aborted) setMessage(String(e));
    } finally {
      if (!ctrl.signal.aborted) setBusy(false);
    }
  }
  return (
    <details
      className={styles.list}
      onToggle={(e) => {
        if (e.currentTarget.open) void refresh();
      }}
    >
      <summary>Muse HTTP · {t('tenant_ui.quota')}</summary>
      <Button variant="secondary" disabled={busy} onClick={() => refresh()}>
        {t('common.refresh')}
      </Button>
      {message && <p role="status">{message}</p>}
      {accounts.map((row, index) => (
        <div key={row.id} className={styles.actions}>
          <strong>{row.id}</strong>
          <small>
            {row.key_id.slice(0, 8)}… · Proxy {row.proxy_enabled ? '✓' : '—'} · {row.day} UTC ·{' '}
            {row.used} / {row.limit || row.daily_limit}
          </small>
          <label>
            {t('tenant_ui.quota')}{' '}
            <input
              type="number"
              min={1}
              max={row.daily_limit}
              disabled={busy}
              value={row.limit || row.daily_limit}
              onChange={(e) =>
                setAccounts(
                  accounts.map((x, i) =>
                    index === i ? { ...x, limit: Number(e.target.value) } : x
                  )
                )
              }
            />
          </label>
          <label>
            <input
              type="checkbox"
              disabled={busy}
              checked={row.paused}
              onChange={(e) =>
                setAccounts(
                  accounts.map((x, i) => (index === i ? { ...x, paused: e.target.checked } : x))
                )
              }
            />{' '}
            {t('tenant_ui.disabled')}
          </label>
          <Button
            disabled={busy || row.limit < 0 || row.limit > row.daily_limit}
            onClick={() => refresh(row)}
          >
            {t('common.save')}
          </Button>
        </div>
      ))}
    </details>
  );
}
