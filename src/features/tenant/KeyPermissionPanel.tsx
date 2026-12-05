import { useCallback, useEffect, useMemo, useState, type FormEvent } from 'react';
import { useTranslation } from 'react-i18next';
import { copyToClipboard } from '@/utils/clipboard';
import { useNotificationStore } from '@/stores/useNotificationStore';
import { tenantRequest } from './tenantApi';
import styles from './KeyPermissionPanel.module.scss';

type Kind = 'text' | 'image' | 'video' | 'voice';
export type TenantModel = {
  id: string;
  label: string;
  kind: Kind;
  enabled: boolean;
  provider: string;
};
export type TenantKey = {
  id: string;
  user_id: string;
  scoped?: boolean;
  status: string;
  name?: string;
  prefix: string;
  expires_at?: string;
};
export type TenantUser = { id: string; name: string; status: string };
type KeyGrant = { key_id: string; route_id: string; enabled: boolean };
type KeyDefault = { key_id: string; kind: Kind; route_id: string };
type Capabilities = {
  text_generate: boolean;
  image_generate: boolean;
  video_generate: boolean;
  voice_generate?: boolean;
  note?: string;
};
type CreatedKey = { id: string; api_key: string; prefix: string };
const groups: { kind: Kind; label: string; help: string }[] = [
  { kind: 'text', label: 'Văn bản', help: 'Gửi prompt và nhận văn bản từ model được phép.' },
  { kind: 'image', label: 'Hình ảnh', help: 'Tạo ảnh từ văn bản. Ảnh tham chiếu cần adapter riêng.' },
  { kind: 'video', label: 'Video', help: 'Chỉ khả dụng sau khi backend video có polling và lưu kết quả.' },
  { kind: 'voice', label: 'Voice', help: 'Tạo giọng nói TTS qua model đã xác minh. Tạo nhạc sẽ xuất hiện khi có provider tương thích.' },
];
const emptyDefaults: Record<Kind, string> = { text: '', image: '', video: '', voice: '' };
const getCapabilities = (): Promise<{ data: Capabilities }> => tenantRequest('/capabilities');
const isCapable = (cap: Capabilities | null, kind: Kind): boolean =>
  cap !== null && (kind === 'text' ? cap.text_generate : kind === 'image' ? cap.image_generate : kind === 'video' ? cap.video_generate : cap.voice_generate === true);

export function KeyPermissionPanel({
  users,
  models,
  keys,
  onChanged,
}: {
  users: TenantUser[];
  models: TenantModel[];
  keys: TenantKey[];
  onChanged: () => Promise<void>;
}) {
  const { t } = useTranslation();
  const showNotification = useNotificationStore((state) => state.showNotification);
  const copyKey = async (value: string) => {
    const copied = await copyToClipboard(value);
    showNotification(t(copied ? 'tenant_ui.copied' : 'notification.copy_failed'), copied ? 'success' : 'error');
  };
  const [mode, setMode] = useState<'new' | 'edit'>('new');
  const [userId, setUserId] = useState('');
  const [keyId, setKeyId] = useState('');
  const [keyName, setKeyName] = useState('');
  const [expiresAt, setExpiresAt] = useState('');
  const [monthlyLimit, setMonthlyLimit] = useState(0);
  const [rpm, setRpm] = useState(60);
  const [granted, setGranted] = useState<string[]>([]);
  const [defaults, setDefaults] = useState<Record<Kind, string>>(emptyDefaults);
  const [capabilities, setCapabilities] = useState<Capabilities | null>(null);
  const [scopeReady, setScopeReady] = useState(false);
  const [busy, setBusy] = useState(false);
  const [loadingKey, setLoadingKey] = useState(false);
  const [error, setError] = useState('');
  const [notice, setNotice] = useState('');
  const [secret, setSecret] = useState('');

  useEffect(() => {
    let active = true;
    void Promise.all([getCapabilities(), tenantRequest('/stats?range=all')])
      .then(([{ data }]) => { if (active) { setCapabilities(data); setScopeReady(true); } })
      .catch((e: unknown) => {
        if (active) { setScopeReady(false); setError(`CLI đang chạy chưa có API phân quyền theo từng khóa hoặc không tải được capability: ${String(e)}`); }
      });
    return () => { active = false; };
  }, []);

  const availableKeys = useMemo(
    () => keys.filter((key) => key.user_id === userId && key.status === 'active'),
    [keys, userId],
  );
  const scopedKey = availableKeys.find((key) => key.id === keyId);

  useEffect(() => {
    if (mode !== 'edit' || !keyId) return;
    let active = true;
    setLoadingKey(true);
    setError('');
    void Promise.all([
      tenantRequest<{ data: KeyGrant[] }>(`/keys/${keyId}/grants`),
      tenantRequest<{ data: KeyDefault[] }>(`/keys/${keyId}/defaults`),
    ]).then(([g, d]) => {
      if (!active) return;
      setGranted(g.data.filter((grant) => grant.enabled).map((grant) => grant.route_id));
      setDefaults({ ...emptyDefaults, ...Object.fromEntries(d.data.map((item) => [item.kind, item.route_id])) });
    }).catch((e: unknown) => { if (active) setError(String(e)); })
      .finally(() => { if (active) setLoadingKey(false); });
    return () => { active = false; };
  }, [mode, keyId]);

  const selectModel = (id: string, checked: boolean) => {
    setGranted((list) => checked ? [...new Set([...list, id])] : list.filter((value) => value !== id));
    if (!checked) {
      setDefaults((prior) => ({
        text: prior.text === id ? '' : prior.text,
        image: prior.image === id ? '' : prior.image,
        video: prior.video === id ? '' : prior.video,
        voice: prior.voice === id ? '' : prior.voice,
      }));
    }
  };

  const resetScope = useCallback(() => {
    setGranted([]);
    setDefaults(emptyDefaults);
    setSecret('');
    setNotice('');
    setError('');
  }, []);

  const save = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    if (busy || !scopeReady) return;
    setBusy(true);
    setError('');
    setNotice('');
    let created: CreatedKey | null = null;
    try {
      if (!userId || (mode === 'edit' && !keyId)) throw new Error('Hãy chọn khách hàng và API Key.');
      for (const group of groups) {
        const options = models.filter((m) => m.kind === group.kind && granted.includes(m.id));
        if (options.length && !defaults[group.kind]) throw new Error(`Hãy chọn model mặc định cho nhóm ${group.label}.`);
        if (options.length && !isCapable(capabilities, group.kind)) throw new Error(`Nhóm ${group.label} chưa có adapter được xác minh.`);
      }
      if (mode === 'new') {
        const expiration = expiresAt ? new Date(expiresAt).toISOString() : '';
        created = await tenantRequest<CreatedKey>(`/users/${userId}/keys/scoped`, 'POST', {
          name: keyName.trim(),
          expires_at: expiration,
          monthly_limit: monthlyLimit,
          requests_per_minute: rpm,
        });
      }
      const targetId = created?.id || keyId;
      // Explicitly remove grants for deselected models. A newly issued key starts deny-all.
      const existing = mode === 'edit'
        ? await tenantRequest<{ data: KeyGrant[] }>(`/keys/${targetId}/grants`)
        : { data: [] as KeyGrant[] };
      const existingIds = new Set(existing.data.filter((grant) => grant.enabled).map((grant) => grant.route_id));
      for (const model of models) {
        const intended = granted.includes(model.id);
        if (intended !== existingIds.has(model.id)) {
          await tenantRequest(`/keys/${targetId}/grants`, 'POST', { route_id: model.id, enabled: intended });
        }
      }
      for (const group of groups) {
        if (defaults[group.kind]) {
          await tenantRequest(`/keys/${targetId}/defaults`, 'POST', {
            kind: group.kind,
            route_id: defaults[group.kind],
          });
        } else {
          await tenantRequest(`/keys/${targetId}/defaults/${group.kind}`, 'DELETE');
        }
      }
      await onChanged();
      if (created) {
        setSecret(created.api_key);
        setNotice('API Key đã tạo và cấp quyền thành công. Có thể xem lại khóa tại trang Tài khoản API.');
      } else {
        setNotice('Đã cập nhật quyền và model mặc định. API Key không cần thay đổi.');
      }
    } catch (e) {
      if (created) {
        // Safely revoke a partially provisioned credential instead of leaving a wide-open key.
        try {
          await tenantRequest(`/keys/${created.id}/revoke`, 'POST', {});
        } catch {
          setError('Có lỗi cấp quyền và không thể xác nhận đã thu hồi khóa vừa tạo. Kiểm tra khóa trong danh sách quản trị ngay.');
          setBusy(false);
          return;
        }
      }
      setError(e instanceof Error ? e.message : String(e));
    } finally {
      setBusy(false);
    }
  };

  return (
    <section className={styles.panel} aria-label="Quản lý quyền API Key">
      <header className={styles.header}>
        <div><h2>Cấp khóa và quyền sử dụng</h2><p>Phân quyền theo từng API Key, không chia sẻ quyền giữa các khóa của cùng khách hàng.</p></div>
        <div className={styles.switcher}>
          <button type="button" className={mode === 'new' ? styles.selected : ''} onClick={() => { setMode('new'); resetScope(); }}>Tạo mới</button>
          <button type="button" className={mode === 'edit' ? styles.selected : ''} onClick={() => { setMode('edit'); resetScope(); }}>Chỉnh quyền</button>
        </div>
      </header>
      {!scopeReady && <div className={styles.warning}>Chức năng cấp quyền theo API Key cần bản CLI native đã được kiểm thử và triển khai. Dữ liệu hiện có vẫn được giữ nguyên, không tự chuyển sang quyền cấp theo khách hàng.</div>}
      <form onSubmit={(event) => void save(event)}>
        <div className={styles.fields}>
          <label>Khách hàng
            <select required value={userId} onChange={(event) => { setUserId(event.target.value); setKeyId(''); resetScope(); }}>
              <option value="">Chọn khách hàng</option>
              {users.filter((u) => u.status === 'active').map((u) => <option key={u.id} value={u.id}>{u.name}</option>)}
            </select>
          </label>
          {mode === 'new' ? <>
            <label>Tên API Key<input maxLength={100} value={keyName} onChange={(event) => setKeyName(event.target.value)} placeholder="Ví dụ: Website bán hàng" /></label>
            <label>Hết hạn (không bắt buộc)<input type="datetime-local" value={expiresAt} onChange={(event) => setExpiresAt(event.target.value)} /></label>
            <label>Quota credit/tháng (0 = không giới hạn)<input type="number" min={0} value={monthlyLimit} onChange={(event) => setMonthlyLimit(Number(event.target.value))} /></label>
            <label>Request/phút<input type="number" min={1} max={10000} value={rpm} onChange={(event) => setRpm(Number(event.target.value))} /></label>
          </> : <label>API Key cần chỉnh sửa
            <select required value={keyId} onChange={(event) => { setKeyId(event.target.value); resetScope(); }}>
              <option value="">Chọn API Key</option>
              {availableKeys.map((key) => <option key={key.id} value={key.id}>{key.name || key.prefix}{!key.scoped ? ' (khóa cũ)' : ''}</option>)}
            </select>
          </label>}
        </div>
        {mode === 'edit' && scopedKey && !scopedKey.scoped ? (
          <div className={styles.warning}>Khóa cũ đang kế thừa quyền cấp theo khách hàng. Không chỉnh quyền theo khóa trên màn hình này để tránh thay đổi quyền của khóa khác. Hãy tạo khóa phân quyền riêng và thu hồi khóa cũ khi phù hợp.</div>
        ) : <>
          <h3>Quyền theo bốn nhóm chức năng</h3>
          <div className={styles.groups}>
            {groups.map((group) => {
              const supported = isCapable(capabilities, group.kind);
              const options = models.filter((model) => model.kind === group.kind && model.enabled);
              return <fieldset key={group.kind} disabled={busy || loadingKey || !supported}>
                <legend>{group.label} <span>{supported ? 'Có adapter' : 'Chưa hỗ trợ'}</span></legend>
                <p>{group.help}</p>
                {options.length === 0 ? <small>Chưa có model đã bật thuộc nhóm này.</small> : options.map((model) =>
                  <label key={model.id} className={styles.check}>
                    <input type="checkbox" checked={granted.includes(model.id)} onChange={(event) => selectModel(model.id, event.target.checked)} />
                    <span>{model.label}<small>{model.id} · {model.provider}</small></span>
                  </label>,
                )}
                <label>Model mặc định
                  <select value={defaults[group.kind]} onChange={(event) => setDefaults((prior) => ({ ...prior, [group.kind]: event.target.value }))}>
                    <option value="">Chưa chọn</option>
                    {options.filter((model) => granted.includes(model.id)).map((model) => <option key={model.id} value={model.id}>{model.label}</option>)}
                  </select>
                </label>
              </fieldset>;
            })}
          </div>
          <button type="submit" className="btn btn-primary" disabled={busy || loadingKey || !scopeReady || !userId || (mode === 'edit' && !keyId)}>
            {busy ? 'Đang lưu…' : mode === 'new' ? 'Tạo khóa và cấp quyền' : 'Lưu quyền API Key'}
          </button>
        </>}
        {error && <p className={styles.error} role="alert">{error}</p>}
        {notice && <p className={styles.notice} role="status">{notice}</p>}
        {secret && <div className={styles.secret}><strong>Khóa bí mật</strong><code>{secret}</code>
          <button type="button" className="btn btn-secondary" onClick={() => void copyKey(secret)}>Sao chép API Key</button>
          <button type="button" className="btn btn-secondary" onClick={() => setSecret('')}>Ẩn khóa</button>
        </div>}
      </form>
    </section>
  );
}
