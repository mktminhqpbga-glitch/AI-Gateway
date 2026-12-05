import { useEffect, useState } from 'react';
import { Link, useNavigate, useSearchParams } from 'react-router-dom';
import { useTranslation } from 'react-i18next';
import { useAuthStore } from '@/stores';
import { tenantRequest } from './tenantApi';
import { TenantTaskPanel } from './TenantTaskPanel';
import styles from './TenantPage.module.scss';

type User = { id: string; name: string };
type Key = { id: string; name?: string; prefix: string; user_id: string };

export function TaskWarehousePage({ videoMergeRoute }: { videoMergeRoute?: string }) {
  const { t } = useTranslation();
  const navigate = useNavigate();
  const [params] = useSearchParams();
  const apiBase = useAuthStore((state) => state.apiBase);
  const managementKey = useAuthStore((state) => state.managementKey);
  const [users, setUsers] = useState<User[]>([]);
  const [keys, setKeys] = useState<Key[]>([]);
  const [error, setError] = useState('');
  const [loading, setLoading] = useState(true);
  const [revision, setRevision] = useState(0);

  useEffect(() => {
    let active = true;
    setLoading(true);
    setError('');
    void Promise.all([
      tenantRequest<{ data: User[] }>('/users'),
      tenantRequest<{ data: Key[] }>('/keys'),
    ])
      .then(([customers, credentials]) => {
        if (active) {
          setUsers(customers.data);
          setKeys(credentials.data);
        }
      })
      .catch((failure: unknown) => {
        if (active) setError(failure instanceof Error ? failure.message : String(failure));
      })
      .finally(() => {
        if (active) setLoading(false);
      });
    return () => {
      active = false;
    };
  }, [apiBase, managementKey, revision]);

  return (
    <div className={styles.page}>
      <header className={styles.heading}>
        <div>
          <h1>{t('tenant_ui.warehouse')}</h1>
          <p>{t('tenant_ui.warehouse_description')}</p>
        </div>
        {videoMergeRoute && (
          <Link className="btn btn-secondary" to={videoMergeRoute}>
            {t('tenant_ui.merge_videos')}
          </Link>
        )}
      </header>
      {loading && (
        <p role="status" className={styles.loading}>
          {t('tenant_ui.loading')}
        </p>
      )}
      {error && (
        <div role="alert" className={styles.error}>
          <p>{error}</p>
          <button className="btn btn-secondary" onClick={() => setRevision((value) => value + 1)}>
            {t('tenant_ui.retry')}
          </button>
        </div>
      )}
      {!loading && !error && (
        <TenantTaskPanel
          key={apiBase}
          users={users}
          keys={keys}
          initialUser={params.get('user_id') || ''}
          openLogs={() => navigate('/tenants?section=logs')}
        />
      )}
    </div>
  );
}
