import { useCallback, useEffect, useRef, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { copyToClipboard } from '@/utils/clipboard';
import { downloadBlob } from '@/utils/download';
import { useNotificationStore } from '@/stores/useNotificationStore';
import { tenantMediaBlob, tenantRequest } from './tenantApi';
import styles from './TenantTaskPanel.module.scss';

type Task = {
  id: string;
  upstream_model?: string;
  archive_expired?: boolean;
  dispatches?: {at:string;method:string;url:string;status:number;body?:unknown;body_truncated?:boolean}[];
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
  input?: unknown;
  timeline?: {at:string;status:string}[];
  output?: unknown;
};
type FailedRequest = {id:string;at:string;user_id?:string;key_id?:string;status:number;method:string;path:string;error_code?:string;job_id?:string;duration_ms:number};
type User = { id: string; name: string };
type Key = { id: string; name?: string; prefix: string; user_id: string };
const states: Record<string, string> = {
  queued: 'Đang chờ', running: 'Đang xử lý', completed: 'Hoàn tất', succeeded: 'Hoàn tất',
  failed: 'Thất bại', cancelled: 'Đã hủy', resuming: 'Cần đối soát', unknown: 'Cần đối soát',
  settled_no_result: 'Đã tính phí · thiếu kết quả',
};
const safeURL = (value: unknown) => {
  if (typeof value !== 'string') return '';
  try { const u = new URL(value); return ['https:', 'http:'].includes(u.protocol) ? u.href : ''; }
  catch { return ''; }
};
export function TenantTaskPanel({ users, keys, initialUser = '', openLogs }: { users: User[]; keys: Key[]; initialUser?: string; openLogs: () => void }) {
  const { t } = useTranslation();
  const showNotification = useNotificationStore((state) => state.showNotification);
  const copy = async (value: string) => {
    const copied = await copyToClipboard(value);
    showNotification(t(copied ? 'tenant_ui.copied' : 'notification.copy_failed'), copied ? 'success' : 'error');
  };
  const [order, setOrder] = useState('asc');
  const [storage, setStorage] = useState<{bytes:number;limit_bytes:number;retention_days:number;active_bytes:number}>();
  const [tasks, setTasks] = useState<Task[]>([]);
  const [total, setTotal] = useState(0);
  const [counts, setCounts] = useState<{total:number;queued:number;running:number;completed:number;failed:number;unknown:number}|null>(null);
  const [loading, setLoading] = useState(true);
  const [listError, setListError] = useState('');
  const [rejected, setRejected] = useState<FailedRequest[]>([]);
  const [rejectedTotal, setRejectedTotal] = useState(0);
  const [rejectedPage, setRejectedPage] = useState(0);
  const [showRejected,setShowRejected] = useState(false);
  const [rejectedError,setRejectedError] = useState('');

  const [search, setSearch] = useState('');
  const [user, setUser] = useState(initialUser);
  const [key, setKey] = useState('');
  const [status, setStatus] = useState('');
  const [kind, setKind] = useState('');
  const [page, setPage] = useState(0);
  const [detail, setDetail] = useState<Task | null>(null);
  const [detailError, setDetailError] = useState('');
  const [detailLoading, setDetailLoading] = useState(false);
  const [detailTab, setDetailTab] = useState<'input'|'output'|'error'|'timeline'|'dispatches'>('output');
  const detailSequence = useRef(0);
  const detailRef = useRef<HTMLElement>(null);
  const listSequence = useRef(0);
  useEffect(() => { if (detail || detailLoading || detailError) detailRef.current?.scrollIntoView({block:'nearest'}); }, [detail, detailLoading, detailError]);
  useEffect(() => { setUser(initialUser);setPage(0); }, [initialUser]);
  const load = useCallback(async () => {
    const seq=++listSequence.current;
    setLoading(true);setListError('');
    const params=new URLSearchParams({limit:'24',offset:String(page*24),order});
    if(user)params.set('user_id',user);
    if(key)params.set('key_id',key);
    if(status)params.set('status',status);
    if(kind)params.set('kind',kind);
    if(search.trim())params.set('query',search.trim());
    try{
      const [pageData,overview,archive]=await Promise.all([
        tenantRequest<{data:Task[];total:number}>(`/tasks?${params.toString()}`),
        tenantRequest<{total:number;queued:number;running:number;completed:number;failed:number;unknown:number}>('/task-summary'),
        tenantRequest<{bytes:number;limit_bytes:number;retention_days:number;active_bytes:number}>('/task-storage').catch(()=>undefined),
      ]);
      if(seq===listSequence.current){setTasks(pageData.data||[]);setTotal(pageData.total||0);setCounts(overview);setStorage(archive);}
    }catch(e){if(seq===listSequence.current){setListError(e instanceof Error?e.message:String(e));setTasks([]);setTotal(0);setCounts(null);}}
    finally{if(seq===listSequence.current)setLoading(false)}
  },[page,user,key,status,kind,search,order]);
  useEffect(()=>{void load();return()=>{
    // This ref is a monotonically increasing request counter, not a DOM node.
    // eslint-disable-next-line react-hooks/exhaustive-deps
    listSequence.current++;
  }},[load]);
  useEffect(()=>{
    if(!showRejected)return;
    let alive=true;
    const query=new URLSearchParams({errors_only:'true',limit:'25',offset:String(rejectedPage*25)});
    if(user)query.set('user_id',user);
    if(key)query.set('key_id',key);
    setRejectedError('');
    void tenantRequest<{data:FailedRequest[];total:number}>(`/request-logs?${query.toString()}`)
      .then(data=>{if(alive){setRejected(data.data||[]);setRejectedTotal(data.total||0)}})
      .catch(err=>{if(alive)setRejectedError(err instanceof Error?err.message:String(err))});
    return()=>{alive=false};
  },[showRejected,rejectedPage,user,key]);
  const selected=tasks;
  const open = async (taskId: string) => {
    const seq=++detailSequence.current;
    setDetail(null);setDetailLoading(true);setDetailError('');setDetailTab('output');
    try { const result=await tenantRequest<Task>(`/jobs/${encodeURIComponent(taskId)}`); if(seq===detailSequence.current){setDetail(result);setDetailTab(result.error?'error':'output');} }
    catch (error) { if(seq===detailSequence.current){setDetail(null);setDetailError(error instanceof Error ? error.message : String(error));} }
    finally { if(seq===detailSequence.current)setDetailLoading(false); }
  };
  const downloadJSON = (part: 'input'|'output' = 'output') => {
    if (!detail) return;
    const blob = new Blob([JSON.stringify(detail[part] ?? null, null, 2)], { type: 'application/json' });
    const url = URL.createObjectURL(blob);
    const anchor = document.createElement('a');
    anchor.href = url;
    anchor.download = `${part==='input'?'yeu-cau':'ket-qua'}-${detail.id}.json`;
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
  const mediaIDs = [
    ...(Array.isArray(outputObject?.data) ? (outputObject.data as {media_id?:unknown}[]).map(item=>item.media_id) : []),
    outputObject?.media_id,
  ].filter((value):value is string=>typeof value==='string' && /^[a-f0-9]{32}$/.test(value));
  const downloadMedia = async (mediaID:string, index:number) => {
    if (!detail) return;
    try {
      const blob = await tenantMediaBlob(detail.id, mediaID);
      const extension = blob.type.startsWith('video/') ? 'mp4' : blob.type==='image/jpeg' ? 'jpg' : blob.type==='image/webp' ? 'webp' : 'png';
      downloadBlob({filename:`ket-qua-${detail.id}-${index+1}.${extension}`,blob});
    } catch(error) {
      showNotification(error instanceof Error ? error.message : String(error),'error');
    }
  };
  return <div className={styles.root}>
    <div className={styles.summary}>{[
      ['Tổng tác vụ', counts?.total ?? '—'], ['Đang chờ', counts?.queued ?? '—'],
      ['Đang xử lý', counts?.running ?? '—'],
      ['Hoàn tất', counts?.completed ?? '—'],
      ['Thất bại', counts?.failed ?? '—'],
      ['Cần đối soát', counts?.unknown ?? '—'],
    ].map(([label, value]) => <div key={label}><span>{label}</span><strong>{value}</strong></div>)}</div>
    <section className={styles.panel}>
      <div className={styles.detailHeading}><div><h2>Danh sách tác vụ</h2><p className={styles.hint}>Tất cả tài khoản API tenant · {total.toLocaleString('vi-VN')} kết quả theo bộ lọc</p></div><button type="button" onClick={openLogs}>Nhật ký yêu cầu HTTP</button></div>
      <p className={styles.hint}>{t('tenant_tools.retention')}</p>
      {storage&&<p className={styles.hint}>{t('tenant_tools.storage_size',{size:(storage.bytes/1_000_000_000).toFixed(3),limit:storage.limit_bytes/1_000_000_000})}{storage.bytes>storage.limit_bytes&&` · ${t('tenant_tools.active_protected')}`}</p>}
      <div className={styles.filter}>
        <label>{t('tenant_tools.order')}<select aria-label={t('tenant_tools.order')} value={order} onChange={event=>{setOrder(event.target.value);setPage(0);}}><option value="asc">{t('tenant_tools.oldest')}</option><option value="desc">{t('tenant_tools.newest')}</option></select></label>
        <label>Tìm ID / model / provider<input value={search} onChange={(event) => { setSearch(event.target.value); setPage(0); }} placeholder="Nhập nội dung tìm kiếm…" /></label>
        <label>Khách hàng<select aria-label="Khách hàng" value={user} onChange={(event) => { setUser(event.target.value); setKey(''); setPage(0); }}><option value="">Tất cả</option>{users.map((item) => <option key={item.id} value={item.id}>{item.name}</option>)}</select></label>
        <label>API Key<select aria-label="API Key" value={key} onChange={(event) => { setKey(event.target.value); setPage(0); }}><option value="">Tất cả</option>{keys.filter((item) => !user || item.user_id === user).map((item) => <option key={item.id} value={item.id}>{item.name || item.prefix}</option>)}</select></label>
        <label>Loại<select aria-label="Loại" value={kind} onChange={(event) => { setKind(event.target.value); setPage(0); }}><option value="">Tất cả</option><option value="text">Văn bản</option><option value="image">Ảnh</option><option value="video">Video</option><option value="voice">Voice</option></select></label>
        <label>Trạng thái<select aria-label="Trạng thái" value={status} onChange={(event) => { setStatus(event.target.value); setPage(0); }}><option value="">Tất cả</option>{Object.entries(states).map(([value, label]) => <option key={value} value={value}>{label}</option>)}</select></label>
      </div>
      <p className={styles.hint}>Kho tác vụ của tất cả tài khoản API tenant, phân trang từ CLI. Tác vụ của API legacy ngoài tenant chưa được ghi vào kho này.</p>
      <div className={styles.detailActions}><button type="button" className="btn btn-secondary" aria-expanded={showRejected} onClick={()=>{setShowRejected(x=>!x);setRejectedPage(0)}}>{showRejected?'Ẩn yêu cầu bị từ chối':'Xem yêu cầu bị từ chối / lỗi HTTP'}</button><button className="btn btn-secondary" type="button" disabled={loading} onClick={()=>void load()}>Làm mới kho tác vụ</button><button type="button" onClick={()=>{setSearch('');setUser('');setKey('');setStatus('');setKind('');setPage(0);}}>Xóa bộ lọc</button></div>
      {loading&&<p role="status">Đang tải tác vụ…</p>}
      {listError&&<p role="alert" className={styles.error}>{listError}</p>}
      <div className={styles.taskGrid}>
        {selected.map((task) => (
          <article className={styles.taskCard} key={task.id}>
            <div className={styles.cardTop}><span>{{text:'Văn bản',image:'Hình ảnh',video:'Video',voice:'Voice'}[task.type]||task.type}</span><span className={styles.status} data-status={task.status}>{states[task.status]||task.status}</span></div>
            <h3 title={task.model}>{task.model}</h3>
            <div className={styles.cardMeta}>
              <span title={users.find(item=>item.id===task.user_id)?.name||task.user_id}>{users.find(item=>item.id===task.user_id)?.name||task.user_id||'—'}</span>
              <span title={task.provider}>{task.provider||'—'} · {keys.find(item=>item.id===task.key_id)?.prefix||'—'}</span>
              <time dateTime={task.created_at}>{new Date(task.created_at).toLocaleString('vi-VN')}</time>
              <code title={task.id}>{task.id.slice(0,12)}</code>
            </div>
            <footer><span>{task.charged_credits||task.reserved_credits||0} credit</span><button type="button" className="btn btn-secondary" onClick={()=>void open(task.id)}>{t('tenant_tools.detail')}</button></footer>
          </article>
        ))}
      </div>
      {!loading&&!selected.length&&<p>{t('tenant_tools.empty')}</p>}
      <div className={styles.pagination}><span>{total} tác vụ phù hợp</span><button disabled={page === 0} onClick={() => setPage((p) => p - 1)}>Trước</button><button disabled={(page + 1) * 24 >= total} onClick={() => setPage((p) => p + 1)}>Tiếp</button></div>
    </section>
    {showRejected&&<section className={styles.panel} aria-label="Yêu cầu bị từ chối và lỗi HTTP"><h2>Yêu cầu API bị từ chối hoặc lỗi</h2><p className={styles.hint}>Đây là nhật ký HTTP không tạo Task ID mới. Không tính phí và không gửi lại yêu cầu AI. Danh sách có thể gồm polling và thao tác đọc lỗi.</p>{rejectedError&&<p className={styles.error} role="alert">{rejectedError}</p>}<div className={styles.scroll}><table><thead><tr><th>Thời điểm</th><th>Khách hàng</th><th>Request ID</th><th>HTTP</th><th>Endpoint</th><th>Mã lỗi</th><th>Độ trễ</th></tr></thead><tbody>{rejected.map(item=><tr key={item.id}><td>{new Date(item.at).toLocaleString('vi-VN')}</td><td>{users.find(u=>u.id===item.user_id)?.name||item.user_id||'Chưa xác thực'}</td><td><code title={item.id}>{item.id.slice(-12)}</code></td><td>{item.status}</td><td><code>{item.method} {item.path}</code></td><td>{item.error_code||'—'}</td><td>{item.duration_ms} ms</td></tr>)}{!rejected.length&&<tr><td colSpan={7}>Chưa có yêu cầu lỗi nào được ghi nhận trong bộ lọc này.</td></tr>}</tbody></table></div><div className={styles.pagination}><span>{rejectedTotal} yêu cầu lỗi</span><button disabled={rejectedPage===0} onClick={()=>setRejectedPage(p=>p-1)}>Trước</button><button disabled={(rejectedPage+1)*25>=rejectedTotal} onClick={()=>setRejectedPage(p=>p+1)}>Tiếp</button></div></section>}
    {(detail || detailLoading || detailError) && <section ref={detailRef} className={styles.panel} aria-label="Chi tiết tác vụ">
      <div className={styles.detailHeading}><h2>Chi tiết tác vụ</h2><button onClick={() => { detailSequence.current++;setDetail(null); setDetailError('');setDetailLoading(false); }}>Đóng</button></div>
      {detailLoading && <p>Đang tải chi tiết từ backend…</p>}
      {detailError && <p role="alert">{detailError}</p>}
      {detail && <><div className={styles.details}>{[
        ['Mã tác vụ', detail.id], ['Khách hàng', users.find(u=>u.id===detail.user_id)?.name||detail.user_id||'—'], ['API Key', keys.find(k=>k.id===detail.key_id)?.prefix||'—'], ['Mô hình', detail.model], ['Nhà cung cấp', detail.provider || 'Không xác định'],
        ['Model upstream', detail.upstream_model || '—'],
        ['Provider Task ID', detail.upstream_task_id || 'Không có'], ['Trạng thái', states[detail.status] || detail.status],
        ['Credit giữ trước', detail.reserved_credits], ['Credit đã quyết toán', detail.charged_credits],
        ['Thời điểm tạo', new Date(detail.created_at).toLocaleString('vi-VN')], ['Cập nhật',detail.updated_at?new Date(detail.updated_at).toLocaleString('vi-VN'):'—'],
      ].map(([label, value]) => <div key={label}><span>{label}</span><strong>{value}</strong></div>)}</div>
        <div className={styles.detailActions}><button onClick={() => copy(detail.id)}>Sao chép Task ID</button>{detail.error && <button onClick={() => copy(detail.error || '')}>Sao chép lỗi</button>}{output !== undefined && output !== null && <button onClick={()=>downloadJSON('output')}>Tải kết quả JSON</button>}{detail.status==='unknown'&&detail.type==='video'&&detail.upstream_task_id&&<button onClick={async()=>{try{await tenantRequest(`/jobs/${encodeURIComponent(detail.id)}/resume`,'POST');await open(detail.id);await load()}catch(error){showNotification(error instanceof Error?error.message:String(error),'error')}}}>Đối soát video</button>}</div>
        <nav className={styles.detailTabs} aria-label="Nội dung tác vụ">{([['input','Yêu cầu gốc'],['output','Kết quả'],['error','Lỗi & trạng thái'],['timeline','Nhật ký xử lý'],['dispatches',t('tenant_tools.dispatches')]] as const).map(([id,label])=><button type="button" key={id} aria-pressed={detailTab===id} onClick={()=>setDetailTab(id)}>{label}</button>)}</nav>
        {detail.archive_expired&&<p className={styles.hint}>{t('tenant_tools.expired')}</p>}
        {detailTab==='dispatches'&&<section>
          <h3>{t('tenant_tools.dispatches')}</h3>
          <p className={styles.hint}>{t('tenant_tools.trace_notice')}</p>
          {detail.dispatches?.length?detail.dispatches.map((attempt,index)=><details key={index} open={index===detail.dispatches!.length-1}>
            <summary>{attempt.method} {attempt.url} · {attempt.status||t('tenant_tools.no_response')}</summary>
            <p>{new Date(attempt.at).toLocaleString('vi-VN')}</p>
            {attempt.body!==undefined?<pre>{JSON.stringify(attempt.body,null,2)}</pre>:<p>{t('tenant_tools.no_body')}</p>}
            {attempt.body_truncated&&<p>{t('tenant_tools.body_limit')}</p>}
          </details>):<p>{t('tenant_tools.no_trace')}</p>}
        </section>}
        {detailTab==='input'&&<section><h3>Nội dung yêu cầu đã lưu</h3>{detail.input!==undefined&&detail.input!==null?<><pre>{JSON.stringify(detail.input,null,2)}</pre><div className={styles.detailActions}><button onClick={()=>copy(JSON.stringify(detail.input,null,2))}>Sao chép yêu cầu</button><button onClick={()=>downloadJSON('input')}>Tải yêu cầu JSON</button></div></>:<p className={styles.hint}>Backend chưa cung cấp nội dung yêu cầu cho tác vụ này.</p>}</section>}
        {detailTab==='timeline'&&<section><h3>Lịch sử chuyển trạng thái</h3>{detail.timeline?.length?<ol className={styles.timeline}>{detail.timeline.map((event,i)=><li key={`${event.at}-${i}`}><time>{new Date(event.at).toLocaleString('vi-VN')}</time><strong>{states[event.status]||event.status}</strong></li>)}</ol>:<p className={styles.hint}>Tác vụ này chưa lưu các sự kiện chuyển trạng thái. Không tạo timeline giả.</p>}</section>}
        {detailTab==='error'&&<section><h3>Lỗi và trạng thái xử lý</h3>{detail.error?<p role="alert" className={styles.error}>{detail.error}</p>:<p className={styles.hint}>Không có lỗi được lưu cho tác vụ này.</p>}<p className={styles.hint}>Không tự gửi lại yêu cầu AI. Với tác vụ cần đối soát, kiểm tra trạng thái nguồn trước khi xử lý.</p></section>}
        {detailTab==='output'&&<>
        {typeof textResult === 'string' && <section><h3>Kết quả văn bản</h3><pre>{textResult}</pre><button onClick={() => copy(textResult)}>Sao chép nội dung</button></section>}
        {imageData.length > 0 && <section><h3>Kết quả ảnh</h3><div className={styles.images}>{imageData.map((item, index) => <img key={index} alt={`Ảnh kết quả ${index + 1}`} src={`data:image/png;base64,${item.b64_json}`} />)}</div></section>}
        {imageURLs.length > 0 && <section><h3>Ảnh kết quả</h3><div className={styles.images}>{imageURLs.map((url,index) => <a key={index} href={url} target="_blank" rel="noopener noreferrer"><img loading="lazy" src={url} alt={`Ảnh kết quả ${index + 1}`}/></a>)}</div></section>}
        {videoURL && <section><h3>Video kết quả</h3><video controls preload="metadata" src={videoURL} style={{maxWidth:'100%',maxHeight:460}}/><p><a href={videoURL} target="_blank" rel="noopener noreferrer">Mở video kết quả</a></p></section>}
        {mediaIDs.length>0&&<section><h3>Tệp kết quả đã lưu</h3><div className={styles.detailActions}>{mediaIDs.map((id,index)=><button key={id} onClick={()=>void downloadMedia(id,index)}>Tải tệp {index+1}</button>)}</div></section>}
        {!textResult && imageData.length === 0 && imageURLs.length === 0 && !videoURL && <p className={styles.hint}>Không có nội dung xem trước đã được lưu hoặc định dạng kết quả chưa có trình xem tương ứng. Không tải lại tác vụ upstream.</p>}
        {output!==undefined&&output!==null&&<details><summary>JSON kết quả gốc</summary><pre>{JSON.stringify(output,null,2)}</pre></details>}
        </>}
      </>}
    </section>}
  </div>;
}
