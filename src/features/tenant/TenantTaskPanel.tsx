import { useCallback, useEffect, useState } from 'react';
import { tenantRequest } from './tenantApi';
import styles from './TenantTaskPanel.module.scss';

type Task = {
  id: string;
  user_id?: string;
  key_id?: string;
  model: string;
  provider?: string;
  type: string;
  action?: string;
  status: string;
  created_at: string;
  updated_at?: string;
  reserved_credits: number;
  charged_credits: number;
  pricing_unit?: string;
  billed_units?: number;
  upstream_task_id?: string;
  error?: string;
  output?: unknown;
};
type User = { id: string; name: string };
type Key = { id: string; name?: string; prefix: string; user_id: string };
const states: Record<string, string> = {
  queued: 'Đang chờ', running: 'Đang xử lý', completed: 'Hoàn tất', succeeded: 'Hoàn tất',
  failed: 'Thất bại', cancelled: 'Đã hủy', resuming: 'Cần đối soát', unknown: 'Cần đối soát',
  settled_no_result: 'Đã tính phí · thiếu kết quả',
};
const copy = (value: string) => void navigator.clipboard.writeText(value);
const safeURL = (value: unknown) => {
  if (typeof value !== 'string') return '';
  try { const u = new URL(value); return ['https:', 'http:'].includes(u.protocol) ? u.href : ''; }
  catch { return ''; }
};
export function TenantTaskPanel({ users, keys, initialUser = '' }: { users: User[]; keys: Key[]; initialUser?: string }) {
  const [tasks, setTasks] = useState<Task[]>([]);
  const [total, setTotal] = useState(0);
  const [counts, setCounts] = useState<{total:number;queued:number;running:number;completed:number;failed:number;unknown:number}|null>(null);
  const [loading, setLoading] = useState(true);
  const [listError, setListError] = useState('');
  const [search, setSearch] = useState('');
  const [user, setUser] = useState(initialUser);
  const [key, setKey] = useState('');
  const [status, setStatus] = useState('');
  const [kind, setKind] = useState('');
  const [page, setPage] = useState(0);
  const [detail, setDetail] = useState<Task | null>(null);
  const [detailError, setDetailError] = useState('');
  const [detailLoading, setDetailLoading] = useState(false);
  useEffect(() => { setUser(initialUser);setPage(0); }, [initialUser]);
  const load = useCallback(async () => {
    setLoading(true);setListError('');
    const params=new URLSearchParams({limit:'25',offset:String(page*25)});
    if(user)params.set('user_id',user);
    if(key)params.set('key_id',key);
    if(status)params.set('status',status);
    if(kind)params.set('kind',kind);
    if(search.trim())params.set('query',search.trim());
    try{
      const [pageData,overview]=await Promise.all([
        tenantRequest<{data:Task[];total:number}>(`/tasks?${params.toString()}`),
        tenantRequest<{total:number;queued:number;running:number;completed:number;failed:number;unknown:number}>('/task-summary'),
      ]);
      setTasks(pageData.data||[]);setTotal(pageData.total||0);setCounts(overview);
    }catch(e){setListError(e instanceof Error?e.message:String(e));setTasks([]);setTotal(0)}
    finally{setLoading(false)}
  },[page,user,key,status,kind,search]);
  useEffect(()=>{void load()},[load]);
  const selected=tasks;
  const open = async (taskId: string) => {
    setDetailLoading(true);
    setDetailError('');
    try { setDetail(await tenantRequest<Task>(`/jobs/${taskId}`)); }
    catch (error) { setDetail(null); setDetailError(error instanceof Error ? error.message : String(error)); }
    finally { setDetailLoading(false); }
  };
  const downloadJSON = () => {
    if (!detail) return;
    const blob = new Blob([JSON.stringify(detail.output ?? null, null, 2)], { type: 'application/json' });
    const url = URL.createObjectURL(blob);
    const anchor = document.createElement('a');
    anchor.href = url;
    anchor.download = `ket-qua-${detail.id}.json`;
    anchor.click();
    URL.revokeObjectURL(url);
  };
  const output = detail?.output;
  const outputObject = output && typeof output === 'object' && !Array.isArray(output) ? output as Record<string, unknown> : null;
  const choices = outputObject?.choices;
  const textResult = Array.isArray(choices) && choices[0] && typeof choices[0] === 'object'
    ? (choices[0] as { message?: { content?: unknown } }).message?.content : null;
  const imageData = Array.isArray(outputObject?.data)
    ? (outputObject.data as { b64_json?: unknown; url?: unknown }[]).filter((item) => typeof item.b64_json === 'string').slice(0, 4)
    : [];
  const imageURLs = Array.isArray(outputObject?.data) ?
    (outputObject.data as {url?: unknown}[]).map(item => safeURL(item.url)).filter(Boolean).slice(0, 8) : [];
  const videoObject = outputObject?.video && typeof outputObject.video === 'object' ? outputObject.video as Record<string, unknown> : null;
  const resultObject = outputObject?.result && typeof outputObject.result === 'object' ? outputObject.result as Record<string, unknown> : null;
  const videoURL = safeURL(outputObject?.url) || safeURL(videoObject?.url) || safeURL(resultObject?.url);
  return <div className={styles.root}>
    <div className={styles.summary}>{[
      ['Tổng tác vụ', counts?.total ?? '—'], ['Đang chờ', counts?.queued ?? '—'],
      ['Đang xử lý', counts?.running ?? '—'],
      ['Hoàn tất', counts?.completed ?? '—'],
      ['Thất bại', counts?.failed ?? '—'],
      ['Cần đối soát', counts?.unknown ?? '—'],
    ].map(([label, value]) => <div key={label}><span>{label}</span><strong>{value}</strong></div>)}</div>
    <section className={styles.panel}>
      <div className={styles.filter}>
        <label>Tìm ID / model / provider<input value={search} onChange={(event) => { setSearch(event.target.value); setPage(0); }} placeholder="Nhập nội dung tìm kiếm…" /></label>
        <label>Khách hàng<select value={user} onChange={(event) => { setUser(event.target.value); setKey(''); setPage(0); }}><option value="">Tất cả</option>{users.map((item) => <option key={item.id} value={item.id}>{item.name}</option>)}</select></label>
        <label>API Key<select value={key} onChange={(event) => { setKey(event.target.value); setPage(0); }}><option value="">Tất cả</option>{keys.filter((item) => !user || item.user_id === user).map((item) => <option key={item.id} value={item.id}>{item.name || item.prefix}</option>)}</select></label>
        <label>Loại<select value={kind} onChange={(event) => { setKind(event.target.value); setPage(0); }}><option value="">Tất cả</option><option value="text">Văn bản</option><option value="image">Ảnh</option><option value="video">Video</option></select></label>
        <label>Trạng thái<select value={status} onChange={(event) => { setStatus(event.target.value); setPage(0); }}><option value="">Tất cả</option>{Object.entries(states).map(([value, label]) => <option key={value} value={value}>{label}</option>)}</select></label>
      </div>
      <p className={styles.hint}>Kho tác vụ của tất cả tài khoản API tenant, phân trang từ CLI. Tác vụ của API legacy ngoài tenant chưa được ghi vào kho này.</p>
      <button className="btn btn-secondary" type="button" disabled={loading} onClick={()=>void load()}>Làm mới kho tác vụ</button>
      {loading&&<p role="status">Đang tải tác vụ…</p>}
      {listError&&<p role="alert" className={styles.error}>{listError}</p>}
      <div className={styles.scroll}><table><thead><tr><th>Tác vụ</th><th>Khách hàng</th><th>API Key</th><th>Model / Provider</th><th>Loại</th><th>Trạng thái</th><th>Credit</th><th>Thời điểm</th><th></th></tr></thead><tbody>{selected.map((task) => <tr key={task.id}>
        <td><code title={task.id}>{task.id.slice(0, 12)}</code></td>
        <td>{users.find((item) => item.id === task.user_id)?.name || task.user_id || '—'}</td>
        <td>{keys.find((item) => item.id === task.key_id)?.prefix || '—'}</td>
        <td>{task.model}<small>{task.provider || '—'}</small></td>
        <td>{task.type}</td>
        <td><span className={styles.status} data-status={task.status}>{states[task.status] || task.status}</span></td>
        <td>{task.charged_credits || task.reserved_credits || 0}</td>
        <td>{new Date(task.created_at).toLocaleString('vi-VN')}</td>
        <td><button onClick={() => void open(task.id)}>Chi tiết</button></td>
      </tr>)}{selected.length === 0 && <tr><td colSpan={9}>Không có tác vụ phù hợp.</td></tr>}</tbody></table></div>
      <div className={styles.pagination}><span>{total} tác vụ phù hợp</span><button disabled={page === 0} onClick={() => setPage((p) => p - 1)}>Trước</button><button disabled={(page + 1) * 25 >= total} onClick={() => setPage((p) => p + 1)}>Tiếp</button></div>
    </section>
    {(detail || detailLoading || detailError) && <section className={styles.panel}>
      <div className={styles.detailHeading}><h2>Chi tiết tác vụ</h2><button onClick={() => { setDetail(null); setDetailError(''); }}>Đóng</button></div>
      {detailLoading && <p>Đang tải chi tiết từ backend…</p>}
      {detailError && <p role="alert">{detailError}</p>}
      {detail && <><div className={styles.details}>{[
        ['Task ID', detail.id], ['Model', detail.model], ['Provider', detail.provider || 'Không xác định'],
        ['Provider Task ID', detail.upstream_task_id || 'Không có'], ['Trạng thái', states[detail.status] || detail.status],
        ['Credit giữ trước', detail.reserved_credits], ['Credit đã quyết toán', detail.charged_credits],
        ['Thời điểm tạo', new Date(detail.created_at).toLocaleString('vi-VN')],
      ].map(([label, value]) => <div key={label}><span>{label}</span><strong>{value}</strong></div>)}</div>
        <div className={styles.detailActions}><button onClick={() => copy(detail.id)}>Sao chép Task ID</button>{detail.error && <button onClick={() => copy(detail.error || '')}>Sao chép lỗi</button>}{output !== undefined && output !== null && <button onClick={downloadJSON}>Tải kết quả JSON</button>}</div>
        {detail.error && <p role="alert" className={styles.error}>{detail.error}</p>}
        {typeof textResult === 'string' && <section><h3>Kết quả văn bản</h3><pre>{textResult}</pre><button onClick={() => copy(textResult)}>Sao chép nội dung</button></section>}
        {imageData.length > 0 && <section><h3>Kết quả ảnh</h3><div className={styles.images}>{imageData.map((item, index) => <img key={index} alt={`Ảnh kết quả ${index + 1}`} src={`data:image/png;base64,${item.b64_json}`} />)}</div></section>}
        {imageURLs.length > 0 && <section><h3>Ảnh kết quả</h3><div className={styles.images}>{imageURLs.map((url,index) => <a key={index} href={url} target="_blank" rel="noopener noreferrer"><img loading="lazy" src={url} alt={`Ảnh kết quả ${index + 1}`}/></a>)}</div></section>}
        {videoURL && <section><h3>Video kết quả</h3><video controls preload="metadata" src={videoURL} style={{maxWidth:'100%',maxHeight:460}}/><p><a href={videoURL} target="_blank" rel="noopener noreferrer">Mở video kết quả</a></p></section>}
        {!textResult && imageData.length === 0 && imageURLs.length === 0 && !videoURL && <p className={styles.hint}>Không có nội dung xem trước đã được lưu hoặc định dạng kết quả chưa có trình xem tương ứng. Không tải lại tác vụ upstream.</p>}
      </>}
    </section>}
  </div>;
}
