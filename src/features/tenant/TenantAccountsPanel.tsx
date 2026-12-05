import { useEffect, useState, type FormEvent } from 'react';
import { useTranslation } from 'react-i18next';
import { Modal } from '@/components/ui/Modal';
import { IconSearch, IconExternalLink } from '@/components/ui/icons';
import { copyToClipboard } from '@/utils/clipboard';
import { tenantRequest } from './tenantApi';
import styles from './TenantAccountsPanel.module.scss';

type Kind = 'text' | 'image' | 'video';
type User = { id: string; name: string; app_name?: string; status: string; monthly_limit: number; all_models?: boolean };
type Key = { id: string; user_id: string; prefix: string; status: string; monthly_limit: number };
type Model = { id: string; label: string; kind: Kind; enabled: boolean };
type Default = { user_id: string; kind: string; route_id: string };
type Catalog = {
  id: string;
  provider: string;
  image_generation?: boolean;
  video_generation?: boolean;
  tenant_video_generation?: boolean;
};
type Summary = {
  total: number;
  queued: number;
  running: number;
  completed: number;
  failed: number;
  charged_credits: number;
  reserved_credits: number;
};
type Task = { id: string; model: string; type: string; status: string; created_at: string };
type Props = {
  users: User[];
  keys: Key[];
  models: Model[];
  defaults: Default[];
  refresh: () => Promise<void>;
  openTasks: (userId: string) => void;
  createSignal: number;
};
const kinds: Kind[] = ['text', 'image', 'video'];

export function TenantAccountsPanel({
  users,
  keys,
  models,
  defaults,
  refresh,
  openTasks,
  createSignal,
}: Props) {
  const { t } = useTranslation();
  const [creating, setCreating] = useState(false);
  const [name, setName] = useState('');
  const [appName, setAppName] = useState('');
  const [quota, setQuota] = useState(0);
  const [allModels, setAllModels] = useState(false);
  const [rpm, setRpm] = useState(60);
  const [chosen, setChosen] = useState<Record<Kind, string>>({ text: '', image: '', video: '' });
  const [price, setPrice] = useState<Record<Kind, number>>({ text: 1, image: 1, video: 1 });
  const [catalog, setCatalog] = useState<Catalog[]>([]);
  const [catalogError, setCatalogError] = useState('');
  const [catalogLoading, setCatalogLoading] = useState(false);
  const [selected, setSelected] = useState('');
  const [accountData, setAccountData] = useState<{
    userId: string;
    summary: Summary;
    tasks: Task[];
  }>();
  const [secret, setSecret] = useState('');
  const [error, setError] = useState('');
  const [detailError, setDetailError] = useState('');
  const [busy, setBusy] = useState(false);
  const [quotaChange, setQuotaChange] = useState<{ userId: string; error?: string }>();
  const [search, setSearch] = useState('');
  const [status, setStatus] = useState('');
  const [keySecrets, setKeySecrets] = useState<{
    account: string;
    values: Record<string, string>;
  }>();
  const [keyError, setKeyError] = useState('');
  const [copyFeedback, setCopyFeedback] = useState<{ id: string; ok: boolean }>();

  useEffect(() => {
    if (!users.some((user) => user.id === selected)) {
      setSelected(users.find((user) => user.status === 'active')?.id || users[0]?.id || '');
    }
  }, [users, selected]);
  useEffect(() => {
    if (createSignal > 0) setCreating(true);
  }, [createSignal]);
  useEffect(() => {
    if (!selected) return;
    let active = true;
    setKeySecrets(undefined);
    setKeyError('');
    setCopyFeedback(undefined);
    void tenantRequest<{ data: Record<string, string> }>(
      `/accounts/${encodeURIComponent(selected)}/key-secrets`
    )
      .then((result) => {
        if (active) setKeySecrets({ account: selected, values: result.data });
      })
      .catch(() => {
        if (active) setKeyError(t('tenant_ui.keys_error'));
      });
    return () => {
      active = false;
    };
  }, [selected, keys, t]);
  useEffect(() => {
    if (!creating) return;
    let active = true;
    setError('');
    setCatalogError('');
    setCatalogLoading(true);
    void tenantRequest<{ data: Catalog[] }>('/catalog')
      .then((result) => {
        if (active) setCatalog(result.data || []);
      })
      .catch((failure: unknown) => {
        if (active) setCatalogError(String(failure));
      })
      .finally(() => {
        if (active) setCatalogLoading(false);
      });
    return () => {
      active = false;
    };
  }, [creating]);
  useEffect(() => {
    if (!selected) return;
    let active = true;
    setDetailError('');
    void Promise.all([
      tenantRequest<Summary>(`/accounts/${encodeURIComponent(selected)}/overview`),
      tenantRequest<{ data: Task[] }>(`/tasks?user_id=${encodeURIComponent(selected)}&limit=5`),
    ])
      .then(([summary, tasks]) => {
        if (active) setAccountData({ userId: selected, summary, tasks: tasks.data || [] });
      })
      .catch((failure: unknown) => {
        if (active) setDetailError(String(failure));
      });
    return () => {
      active = false;
    };
  }, [selected, users]);

  const create = async (event: FormEvent) => {
    event.preventDefault();
    if (busy) return;
    const selectedModels = kinds
      .filter((kind) => chosen[kind])
      .map((kind) => ({
        kind,
        upstream_model: chosen[kind],
        price_credits: price[kind],
      }));
    if (
      chosen.image &&
      !catalog.some((model) => model.id === chosen.image && model.image_generation)
    ) {
      setError(t('tenant_ui.image_invalid'));
      return;
    }
    if (chosen.video && !catalog.some((model) => model.id === chosen.video && model.tenant_video_generation)) {
      setError(t('tenant_ui.video_notice'));
      return;
    }
    if (!allModels && !selectedModels.length) {
      setError(t('tenant_ui.model_required'));
      return;
    }
    if (
      selectedModels.some(
        (model) => !Number.isSafeInteger(model.price_credits) || model.price_credits < 0
      )
    ) {
      setError(t('tenant_ui.price_invalid'));
      return;
    }
    setBusy(true);
    setError('');
    try {
      const result = await tenantRequest<{ user: User; api_key: string }>('/accounts', 'POST', {
        name,
        app_name: appName,
        monthly_limit: quota,
        all_models: allModels,
        requests_per_minute: rpm,
        models: selectedModels,
      });
      setSecret(result.api_key);
      setCreating(false);
      setName('');
      setAppName('');
      setQuota(0);
      setAllModels(false);
      setChosen({ text: '', image: '', video: '' });
      await refresh();
      setSelected(result.user.id);
    } catch (failure) {
      setError(failure instanceof Error ? failure.message : String(failure));
    } finally {
      setBusy(false);
    }
  };
  const copyKey = async (id: string, value: string) =>
    setCopyFeedback({ id, ok: await copyToClipboard(value) });
  const active = users.find((user) => user.id === selected);
  const details = accountData?.userId === selected ? accountData : undefined;
  const summary = details?.summary;
  const visibleUsers = users.filter(
    (user) =>
      (user.name + ' ' + (user.app_name || '')).toLowerCase().includes(search.toLowerCase()) &&
      (!status || user.status === status)
  );
  const accountKeys = keys.filter((key) => key.user_id === selected);
  const creditLimited = Boolean(
    active &&
      (active.monthly_limit !== 0 ||
        accountKeys.some((key) => key.status === 'active' && key.monthly_limit !== 0))
  );
  const changingQuota = quotaChange !== undefined && quotaChange.error === undefined;
  const updateAccountAccess = async (userId: string, modelAccess?: boolean) => {
    if (changingQuota) return;
    setQuotaChange({ userId });
    try {
      const path = `/users/${encodeURIComponent(userId)}`;
      if (modelAccess === undefined) {
        await tenantRequest(`${path}/quota/unlimited`, 'POST');
      } else {
        await tenantRequest(`${path}/model-access`, 'PUT', { all_models: modelAccess });
      }
      await refresh();
      setQuotaChange(undefined);
    } catch (failure) {
      setQuotaChange({
        userId,
        error: failure instanceof Error ? failure.message : String(failure),
      });
    }
  };
  const format = (value?: number) => (value === undefined ? '—' : value.toLocaleString('vi-VN'));
  const accountStatus = (value: string) =>
    t(
      value === 'active'
        ? 'tenant_ui.active'
        : value === 'deleted'
          ? 'tenant_ui.deleted'
          : 'tenant_ui.disabled'
    );

  return (
    <div className={styles.root}>
      {error && !creating && (
        <p role="alert" className={styles.error}>
          {error}
        </p>
      )}
      {secret && (
        <section className={styles.secret}>
          <strong>{t('tenant_ui.key_created')}</strong>
          <code>{secret}</code>
          <div className={styles.actions}>
            <button className="btn btn-secondary" onClick={() => void copyKey('new', secret)}>
              {t(
                copyFeedback?.id === 'new' && copyFeedback.ok
                  ? 'tenant_ui.copied'
                  : 'tenant_ui.copy_key'
              )}
            </button>
            <button className="btn btn-ghost" onClick={() => setSecret('')}>
              {t('tenant_ui.saved')}
            </button>
          </div>
        </section>
      )}
      <div className={styles.columns}>
        <aside className={styles.list}>
          <div className={styles.listHeading}>
            <h2>{t('tenant_ui.customers')}</h2>
            <span>{users.length}</span>
          </div>
          <div className={styles.search}>
            <IconSearch size={16} />
            <input
              aria-label={t('tenant_ui.find_customer')}
              placeholder={t('tenant_ui.find_customer')}
              value={search}
              onChange={(event) => setSearch(event.target.value)}
            />
          </div>
          <select
            className={styles.statusFilter}
            aria-label={t('tenant_ui.customer_status')}
            value={status}
            onChange={(event) => setStatus(event.target.value)}
          >
            <option value="">{t('tenant_ui.all_statuses')}</option>
            <option value="active">{t('tenant_ui.active')}</option>
            <option value="disabled">{t('tenant_ui.disabled')}</option>
            <option value="deleted">{t('tenant_ui.deleted')}</option>
          </select>
          <div className={styles.customerList}>
            {visibleUsers.map((user) => (
              <button
                key={user.id}
                type="button"
                className={`${styles.item} ${selected === user.id ? styles.selected : ''}`}
                aria-pressed={selected === user.id}
                onClick={() => setSelected(user.id)}
              >
                <span className={styles.avatar} aria-hidden="true">
                  {user.name.slice(0, 1).toUpperCase()}
                </span>
                <span className={styles.customerName}>
                  <strong>{user.name}</strong>
                  <small>{user.app_name || user.id.slice(0, 12)}</small>
                </span>
                <span
                  className={styles.statusDot}
                  data-active={user.status === 'active'}
                  title={accountStatus(user.status)}
                  aria-label={accountStatus(user.status)}
                />
              </button>
            ))}
            {!visibleUsers.length && <p className={styles.empty}>{t('tenant_ui.no_customers')}</p>}
          </div>
        </aside>
        <section className={styles.detail} aria-label={t('tenant_ui.customer_details')}>
          {active ? (
            <>
              <header className={styles.detailHeader}>
                <div className={styles.identity}>
                  <span className={styles.avatar} aria-hidden="true">
                    {active.name.slice(0, 1).toUpperCase()}
                  </span>
                  <div>
                    <h2>{active.name}</h2>
                    <p>{active.app_name || t('tenant_ui.api_account')}</p>
                  </div>
                </div>
                <span className={styles.status} data-active={active.status === 'active'}>
                  {accountStatus(active.status)}
                </span>
              </header>
              {detailError && (
                <p role="alert" className={styles.error}>
                  {detailError}
                </p>
              )}
              <div className={styles.metrics}>
                {[
                  [t('tenant_ui.tasks_total'), summary?.total],
                  [t('tenant_ui.tasks_completed'), summary?.completed],
                  [t('tenant_ui.tasks_failed'), summary?.failed],
                  [t('tenant_ui.credit_charged'), summary?.charged_credits],
                ].map(([label, value]) => (
                  <div key={label}>
                    <span>{label}</span>
                    <strong>{format(value as number | undefined)}</strong>
                  </div>
                ))}
              </div>
              <section className={styles.section}>
                <div className={styles.sectionHeading}>
                  <h3>{t('tenant_ui.api_keys')}</h3>
                  <span>{accountKeys.length}</span>
                </div>
                {keyError && (
                  <p role="alert" className={styles.error}>
                    {keyError}
                  </p>
                )}
                {!accountKeys.length && <p className={styles.hint}>{t('tenant_ui.no_keys')}</p>}
                {accountKeys.map((key) => {
                  const values = keySecrets?.account === active.id ? keySecrets.values : undefined;
                  const value = values?.[key.id];
                  return (
                    <div className={styles.key} key={key.id}>
                      <div className={styles.keyValue}>
                        <code>{value || `${key.prefix}••••••`}</code>
                        <small>
                          {key.status === 'active' ? t('tenant_ui.active') : t('tenant_ui.revoked')}
                        </small>
                        {!value && values && key.status === 'active' && (
                          <small>{t('tenant_ui.legacy_key')}</small>
                        )}
                      </div>
                      {value && (
                        <button
                          type="button"
                          className="btn btn-secondary"
                          onClick={() => void copyKey(key.id, value)}
                        >
                          {t(
                            copyFeedback?.id === key.id
                              ? copyFeedback.ok
                                ? 'tenant_ui.copied'
                                : 'tenant_ui.copy_retry'
                              : 'tenant_ui.copy_key'
                          )}
                        </button>
                      )}
                    </div>
                  );
                })}
              </section>
              <div className={styles.accountSettings}>
                <section className={styles.section}>
                  <div className={styles.sectionHeading}>
                    <h3>{t('tenant_ui.assigned_models')}</h3>
                    {active.status === 'active' && (
                      <button
                        type="button"
                        className="btn btn-secondary"
                        disabled={changingQuota}
                        onClick={() => void updateAccountAccess(active.id, !active.all_models)}
                      >
                        {t(active.all_models ? 'tenant_ui.use_selected_models' : 'tenant_ui.all_enabled_models')}
                      </button>
                    )}
                  </div>
                  {active.all_models && <p className={styles.hint}>{t('tenant_ui.all_enabled_models_hint')}</p>}
                  <div className={styles.grants}>
                    {kinds.map((kind) => {
                      const entry = defaults.find(
                        (item) => item.user_id === active.id && item.kind === kind
                      );
                      return (
                        <div key={kind}>
                          <span>{t(`tenant_ui.${kind}`)}</span>
                          <strong>
                            {active.all_models
                              ? format(models.filter((model) => model.enabled && model.kind === kind).length)
                              : models.find((model) => model.id === entry?.route_id)?.label ||
                                t('tenant_ui.not_assigned')}
                          </strong>
                        </div>
                      );
                    })}
                  </div>
                </section>
                <section className={styles.section}>
                  <div className={styles.sectionHeading}>
                    <h3>{t('tenant_ui.usage')}</h3>
                    {active.status === 'active' && creditLimited && (
                      <button
                        type="button"
                        className="btn btn-secondary"
                        disabled={changingQuota}
                        aria-describedby="tenant-credit-limit-scope"
                        onClick={() => void updateAccountAccess(active.id)}
                      >
                        {t('tenant_ui.remove_credit_limit')}
                      </button>
                    )}
                  </div>
                  {active.status === 'active' && creditLimited && (
                    <p id="tenant-credit-limit-scope" className={styles.hint}>
                      {t('tenant_ui.remove_credit_limit_scope')}
                    </p>
                  )}
                  {quotaChange?.userId === active.id && quotaChange.error && (
                    <p role="alert" className={styles.error}>
                      {quotaChange.error}
                    </p>
                  )}
                  <div className={styles.grants}>
                    <div>
                      <span>{t('tenant_ui.monthly_credit')}</span>
                      <strong>
                        {active.monthly_limit
                          ? format(active.monthly_limit)
                          : t('tenant_ui.unlimited')}
                      </strong>
                    </div>
                    <div>
                      <span>{t('tenant_ui.credit_reserved')}</span>
                      <strong>{format(summary?.reserved_credits)}</strong>
                    </div>
                    <div>
                      <span>{t('tenant_ui.pending')}</span>
                      <strong>{summary ? format(summary.queued + summary.running) : '—'}</strong>
                    </div>
                  </div>
                </section>
              </div>
              <section className={styles.section}>
                <div className={styles.sectionHeading}>
                  <h3>{t('tenant_ui.recent_activity')}</h3>
                  <button className="btn btn-ghost" onClick={() => openTasks(active.id)}>
                    {t('tenant_ui.open_warehouse')}{' '}
                    <IconExternalLink size={14} aria-hidden="true" />
                  </button>
                </div>
                {!details ? (
                  <p className={styles.hint}>{t('tenant_ui.loading')}</p>
                ) : !details.tasks.length ? (
                  <p className={styles.hint}>{t('tenant_ui.no_recent')}</p>
                ) : (
                  <div className={styles.recent}>
                    {details.tasks.map((task) => (
                      <div key={task.id}>
                        <strong title={task.model}>{task.model}</strong>
                        <time>{new Date(task.created_at).toLocaleString('vi-VN')}</time>
                        <span>
                          {t(`tenant_ui.task_status.${task.status}`, { defaultValue: task.status })}
                        </span>
                      </div>
                    ))}
                  </div>
                )}
              </section>
            </>
          ) : (
            <div className={styles.empty}>{t('tenant_ui.select_customer')}</div>
          )}
        </section>
      </div>
      <Modal
        open={creating}
        title={t('tenant_ui.create_customer')}
        width={920}
        onClose={() => setCreating(false)}
        closeDisabled={busy}
      >
        <form className={styles.form} onSubmit={(event) => void create(event)}>
          <div className={styles.fields}>
            <label>
              {t('tenant_ui.account_name')}
              <input
                required
                maxLength={100}
                value={name}
                onChange={(event) => setName(event.target.value)}
              />
            </label>
            <label>
              {t('tenant_ui.app_name')}
              <input
                maxLength={120}
                value={appName}
                onChange={(event) => setAppName(event.target.value)}
              />
            </label>
            <label>
              {t('tenant_ui.monthly_credit')}
              <input
                min={0}
                type="number"
                value={quota}
                onChange={(event) => setQuota(Number(event.target.value))}
              />
            </label>
            <label>
              {t('tenant_ui.requests_per_minute')}
              <input
                type="number"
                min={1}
                max={10000}
                value={rpm}
                onChange={(event) => setRpm(Number(event.target.value))}
              />
            </label>
          </div>
          <div>
            <label className={styles.modelAccess}>
              <input type="checkbox" checked={allModels} onChange={(event) => setAllModels(event.target.checked)} />
              {t('tenant_ui.all_enabled_models')}
            </label>
            {allModels && <p className={styles.hint}>{t('tenant_ui.all_enabled_models_hint')}</p>}
          </div>
          <div className={styles.choices}>
            {kinds.map((kind) => (
              <section key={kind}>
                <h3>{t(`tenant_ui.${kind}`)}</h3>
                <label>
                  {t('tenant_ui.choose_model')}
                  <select
                    aria-label={`${t('tenant_ui.choose_model')} ${t(`tenant_ui.${kind}`)}`}
                    value={chosen[kind]}
                    onChange={(event) =>
                      setChosen((old) => ({ ...old, [kind]: event.target.value }))
                    }
                  >
                    <option value="">{t('tenant_ui.not_assigned')}</option>
                    {catalog
                      .filter((model) => {
                        if (kind === 'image') return model.image_generation;
                        if (kind === 'video') return model.tenant_video_generation;
                        return !model.image_generation && !model.video_generation && !model.tenant_video_generation;
                      })
                      .map((model) => (
                        <option key={model.id} value={model.id}>
                          {model.id} ({model.provider})
                        </option>
                      ))}
                  </select>
                </label>
                <label>
                  {t('tenant_ui.credit_per_request')}
                  <input
                    disabled={!chosen[kind]}
                    type="number"
                    min={0}
                    value={price[kind]}
                    onChange={(event) =>
                      setPrice((old) => ({ ...old, [kind]: Number(event.target.value) }))
                    }
                  />
                </label>
                {kind === 'video' && <small>{t('tenant_ui.video_notice')}</small>}
                {kind === 'image' &&
                  !catalogLoading &&
                  !catalog.some((model) => model.image_generation) && (
                    <small>{t('tenant_ui.image_notice')}</small>
                  )}
              </section>
            ))}
          </div>
          {catalogLoading && <p role="status">{t('tenant_ui.loading')}</p>}
          {catalogError && (
            <p role="alert" className={styles.error}>
              {catalogError}
            </p>
          )}
          {error && (
            <p role="alert" className={styles.error}>
              {error}
            </p>
          )}
          <div className={styles.actions}>
            <button
              className="btn btn-secondary"
              type="button"
              disabled={busy}
              onClick={() => setCreating(false)}
            >
              {t('tenant_ui.cancel')}
            </button>
            <button
              className="btn btn-primary"
              disabled={busy || (!allModels && (catalogLoading || !catalog.length))}
            >
              {t(busy ? 'tenant_ui.creating' : 'tenant_ui.create_customer')}
            </button>
          </div>
        </form>
      </Modal>
    </div>
  );
}
