import { useCallback, useEffect, useState } from 'react';
import { tenantRequest } from './tenantApi';
import styles from './TenantTelemetryPanel.module.scss';

type Range = 'today' | 'yesterday' | '7d' | '30d' | 'all';
type Stats = {
  users: number;
  active_users: number;
  disabled_users: number;
  keys: number;
  active_keys: number;
  models: number;
  jobs: number;
  by_kind: Record<string, number>;
  jobs_by_kind: Record<string, number>;
  job_statuses: Record<string, number>;
  by_provider: Record<string, number>;
  by_model: Record<string, number>;
  by_customer: Record<string, number>;
  credit_charged: number;
  credit_reserved: number;
  request_log_count: number;
  scope: string;
};
type RequestLog = {
  id: string;
  at: string;
  user_id?: string;
  key_id?: string;
  method: string;
  path: string;
  status: number;
  duration_ms: number;
  model_id?: string;
  job_id?: string;
};
const number = (value: number): string => value.toLocaleString('vi-VN');
const rangeOptions: { value: Range; label: string }[] = [
  { value: 'today', label: 'Hôm nay (UTC)' },
  { value: 'yesterday', label: 'Hôm qua (UTC)' },
  { value: '7d', label: '7 ngày (UTC)' },
  { value: '30d', label: '30 ngày (UTC)' },
  { value: 'all', label: 'Toàn bộ' },
];
function Bars({ title, values }: { title: string; values: Record<string, number> }) {
  const rows = Object.entries(values).sort((a, b) => b[1] - a[1]);
  const max = Math.max(...rows.map((row) => row[1]), 1);
  return <section className={styles.chart}><h3>{title}</h3>{rows.length === 0 ? <p>Chưa có dữ liệu ghi nhận.</p> : rows.slice(0, 12).map(([name, value]) =>
    <div className={styles.barRow} key={name}>
      <span title={name}>{name}</span><div className={styles.track}><div style={{ width: `${value / max * 100}%` }} /></div><strong>{number(value)}</strong>
    </div>,
  )}</section>;
}

export function TenantTelemetryPanel({ mode, customerNames }: { mode: 'overview' | 'quota' | 'logs'; customerNames: Record<string, string> }) {
  const [range, setRange] = useState<Range>('7d');
  const [stats, setStats] = useState<Stats | null>(null);
  const [logs, setLogs] = useState<RequestLog[]>([]);
  const [totalLogs, setTotalLogs] = useState(0);
  const [page, setPage] = useState(0);
  const [error, setError] = useState('');
  const [busy, setBusy] = useState(true);
  const load = useCallback(async () => {
    setBusy(true);
    setError('');
    try {
      const statsResponse = await tenantRequest<Stats>(`/stats?range=${range}`);
      setStats(statsResponse);
      if (mode === 'logs') {
        const response = await tenantRequest<{ data: RequestLog[]; total: number }>(`/request-logs?limit=50&offset=${page * 50}`);
        setLogs(response.data);
        setTotalLogs(response.total);
      }
    } catch (reason) {
      setStats(null);
      setError(reason instanceof Error ? reason.message : String(reason));
    } finally { setBusy(false); }
  }, [range, mode, page]);
  useEffect(() => { void load(); }, [load]);
  const exportCSV = () => {
    if (logs.length === 0) return;
    const columns = ['id', 'at', 'user_id', 'key_id', 'method', 'path', 'status', 'duration_ms', 'model_id', 'job_id'] as const;
    const quote = (value: unknown): string => `"${String(value ?? '').replace(/"/g, '""')}"`;
    const csv = [columns.join(','), ...logs.map((record) => columns.map((field) => quote(record[field])).join(','))].join('\r\n');
    const blob = new Blob(['\uFEFF', csv], { type: 'text/csv;charset=utf-8' });
    const url = URL.createObjectURL(blob);
    const a = document.createElement('a');
    a.href = url;
    a.download = `nhat-ky-api-trang-${page + 1}.csv`;
    a.click();
    URL.revokeObjectURL(url);
  };
  return <div className={styles.page}>
    <div className={styles.toolbar}><div><h2>{mode === 'logs' ? 'Nhật ký API' : mode === 'quota' ? 'Quota và credit' : 'Thống kê API'}</h2><small>Chỉ thống kê dữ liệu tenant đã được CLIProxyAPI ghi nhận, không gộp traffic legacy.</small></div><label>Khoảng thời gian
      <select value={range} onChange={(event) => { setRange(event.target.value as Range); setPage(0); }}>
        {rangeOptions.map((opt) => <option key={opt.value} value={opt.value}>{opt.label}</option>)}
      </select></label><button className="btn btn-secondary" onClick={() => void load()} disabled={busy}>Làm mới</button></div>
    {busy && <p role="status">Đang tải số liệu từ cơ sở dữ liệu CLIProxyAPI…</p>}
    {error && <p className={styles.error} role="alert">Không thể tải số liệu: {error}</p>}
    {!busy && stats && <>
      <div className={styles.metrics}>
        {[
          ['Khách hàng', stats.users], ['Đang hoạt động', stats.active_users], ['Khóa API', stats.active_keys],
          ['Tác vụ', stats.jobs], ['Request ghi nhật ký', stats.request_log_count],
          ['Credit quyết toán', stats.credit_charged], ['Credit đang giữ', stats.credit_reserved],
          ['Cần đối soát', (stats.job_statuses.unknown || 0) + (stats.job_statuses.resuming || 0)],
        ].map(([label, value]) => <div key={label} className={styles.metric}><span>{label}</span><strong>{number(Number(value))}</strong></div>)}
      </div>
      {mode === 'overview' && <div className={styles.charts}>
        <Bars title="Tác vụ theo loại" values={stats.jobs_by_kind} />
        <Bars title="Trạng thái tác vụ" values={stats.job_statuses} />
        <Bars title="Model được sử dụng" values={stats.by_model} />
        <Bars title="Provider xử lý" values={stats.by_provider} />
        <Bars title="Theo khách hàng" values={Object.fromEntries(Object.entries(stats.by_customer).map(([id, count]) => [customerNames[id] || id, count]))} />
      </div>}
      {mode === 'quota' && <div className={styles.charts}><section className={styles.chart}><h3>Đối soát credit</h3><p>Credit đang giữ là hạn mức dự kiến của tác vụ đang chờ, đang xử lý hoặc chưa rõ kết quả. Credit quyết toán là số credit đã ghi nhận hoàn tất. Không tự động xem credit là tiền đã thu.</p><p>Quota nguồn cung cấp được theo dõi trong mục Quản lý Quota của CPAMC và không được suy ra từ quota khách hàng.</p></section></div>}
      {mode === 'logs' && <section className={styles.chart}><div className={styles.tableHeader}><h3>Yêu cầu đã ghi nhật ký</h3><button className="btn btn-secondary" disabled={!logs.length} onClick={exportCSV}>Xuất CSV trang này</button></div><div className={styles.scroll}><table><thead><tr><th>Thời điểm</th><th>Request ID</th><th>Khách hàng</th><th>HTTP</th><th>Đường dẫn</th><th>Model</th><th>Độ trễ</th></tr></thead><tbody>{logs.map((log) => <tr key={log.id}><td>{new Date(log.at).toLocaleString('vi-VN')}</td><td><code title={log.id}>{log.id.slice(-12)}</code></td><td>{customerNames[log.user_id || ''] || log.user_id || 'Chưa xác thực'}</td><td>{log.status}</td><td><code>{log.method} {log.path}</code></td><td>{log.model_id || '—'}</td><td>{log.duration_ms} ms</td></tr>)}{logs.length === 0 && <tr><td colSpan={7}>Chưa có request tenant được ghi nhận.</td></tr>}</tbody></table></div><div className={styles.pagination}><span>Trang {page + 1} · Tổng {totalLogs} request</span><button disabled={page === 0} onClick={() => setPage((p) => p - 1)}>Trước</button><button disabled={(page + 1) * 50 >= totalLogs} onClick={() => setPage((p) => p + 1)}>Tiếp</button></div></section>}
    </>}
  </div>;
}
