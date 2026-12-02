import { useEffect, useState, type FormEvent } from 'react';
import { copyToClipboard } from '@/utils/clipboard';
import { tenantRequest } from './tenantApi';
import styles from './TenantAccountsPanel.module.scss';

type Kind = 'text'|'image'|'video';
type User = {id:string;name:string;app_name?:string;status:string;monthly_limit:number};
type Key = {id:string;user_id:string;prefix:string;status:string};
type Model = {id:string;label:string;kind:Kind;enabled:boolean};
type Default = {user_id:string;kind:string;route_id:string};
type Catalog = {id:string;provider:string;image_generation?:boolean};
type Summary = {total:number;queued:number;running:number;completed:number;failed:number;unknown:number;charged_credits:number;reserved_credits:number;by_kind:Record<string,number>};
type Task = {id:string;model:string;type:string;status:string;created_at:string;error?:string};
const kinds:Kind[]=['text','image','video'];
const names:Record<Kind,string>={text:'Văn bản',image:'Hình ảnh',video:'Video'};

export function TenantAccountsPanel({users,keys,models,defaults,refresh,openTasks,createSignal}:{users:User[];keys:Key[];models:Model[];defaults:Default[];refresh:()=>Promise<void>;openTasks:(userId:string)=>void;createSignal:number}) {
 const [creating,setCreating]=useState(false);
 const [name,setName]=useState(''),[appName,setAppName]=useState(''),[quota,setQuota]=useState(1000),[rpm,setRpm]=useState(60);
 const [chosen,setChosen]=useState<Record<Kind,string>>({text:'',image:'',video:''});
 const [price,setPrice]=useState<Record<Kind,number>>({text:1,image:1,video:1});
 const [catalog,setCatalog]=useState<Catalog[]>([]),[catalogError,setCatalogError]=useState('');
 const [selected,setSelected]=useState(''),[summary,setSummary]=useState<Summary|null>(null),[recent,setRecent]=useState<Task[]>([]);
 const [secret,setSecret]=useState(''),[error,setError]=useState(''),[detailError,setDetailError]=useState(''),[busy,setBusy]=useState(false);
 const [search,setSearch]=useState('');
 const [keySecrets,setKeySecrets]=useState<{account:string;values:Record<string,string>}>();
 const [keyError,setKeyError]=useState('');
 const [copyFeedback,setCopyFeedback]=useState<{id:string;ok:boolean}>();
 useEffect(()=>{
  if(!selected)return;
  let alive=true;
  setKeySecrets(undefined);
  setKeyError('');
  setCopyFeedback(undefined);
  void tenantRequest<{data:Record<string,string>}>(`/accounts/${encodeURIComponent(selected)}/key-secrets`)
   .then(r=>{if(alive)setKeySecrets({account:selected,values:r.data})})
   .catch(()=>{if(alive)setKeyError('Không tải được khóa API đầy đủ.')});
  return()=>{alive=false};
 },[selected,keys]);
 const copyKey=async(id:string,value:string)=>setCopyFeedback({id,ok:await copyToClipboard(value)});
 useEffect(()=>{if(createSignal>0)setCreating(true)},[createSignal]);
 useEffect(()=>{let alive=true;if(creating){setCatalogError('');void tenantRequest<{data:Catalog[]}>('/catalog').then(r=>{if(alive)setCatalog(r.data||[])}).catch(e=>{if(alive)setCatalogError(String(e))});}return()=>{alive=false}},[creating]);
 useEffect(()=>{let alive=true;if(!selected){setSummary(null);setRecent([]);return}setDetailError('');void Promise.all([
   tenantRequest<Summary>(`/accounts/${encodeURIComponent(selected)}/overview`),
   tenantRequest<{data:Task[]}>(`/tasks?user_id=${encodeURIComponent(selected)}&limit=8`)
 ]).then(([a,b])=>{if(alive){setSummary(a);setRecent(b.data||[])}}).catch(e=>{if(alive)setDetailError(String(e))});return()=>{alive=false}},[selected,users]);
 const create=async(e:FormEvent)=>{
  e.preventDefault();if(busy)return;
  const selectedModels=kinds.filter(k=>chosen[k]).map(kind=>({kind,upstream_model:chosen[kind],price_credits:price[kind]}));
  if(chosen.image&&!catalog.some(m=>m.id===chosen.image&&m.image_generation)){
   setError('Model đã chọn không hỗ trợ tạo ảnh. Hãy chọn model ảnh khác hoặc chọn Không cấp.');return;
  }
  if(!selectedModels.length){setError('Hãy chọn ít nhất một mô hình.');return}
  if(selectedModels.some(m=>!Number.isSafeInteger(m.price_credits)||m.price_credits<0)){setError('Giá credit phải là số nguyên không âm.');return}
  setBusy(true);setError('');
  try{
   const r=await tenantRequest<{user:User;api_key:string}>('/accounts','POST',{name,app_name:appName,monthly_limit:quota,requests_per_minute:rpm,models:selectedModels});
   setSecret(r.api_key);setSelected(r.user.id);setCreating(false);setName('');setAppName('');setChosen({text:'',image:'',video:''});await refresh();
  }catch(err){setError(err instanceof Error?err.message:String(err))}finally{setBusy(false)}
 };
 const active=users.find(u=>u.id===selected);
 const format=(n:number|undefined)=>n===undefined?'—':n.toLocaleString('vi-VN');
 return <div className={styles.root}>
  <div className={styles.top}><div><h2>Tài khoản sử dụng API</h2><p>Tạo tài khoản, chọn model và theo dõi hoạt động trong cùng một nơi.</p></div><button className="btn btn-primary" onClick={()=>{setCreating(x=>!x);setError('')}}>+ Tạo tài khoản</button></div>
  {secret&&<div className={styles.secret}><strong>API Key đã tạo</strong><code>{secret}</code><button className="btn btn-secondary" onClick={()=>void copyKey("new",secret)}>{copyFeedback?.id==="new"?(copyFeedback.ok?"Đã sao chép":"Thử sao chép lại"):"Sao chép khóa"}</button><button className="btn btn-secondary" onClick={()=>setSecret('')}>Tôi đã lưu</button></div>}
  {creating&&<form className={styles.form} onSubmit={e=>void create(e)}><h3>Tạo tài khoản và chọn AI</h3><div className={styles.fields}><label>Tên tài khoản<input required maxLength={100} value={name} onChange={e=>setName(e.target.value)} placeholder="VD: Shop Minh"/></label><label>Tên ứng dụng<input maxLength={120} value={appName} onChange={e=>setAppName(e.target.value)} placeholder="Không bắt buộc"/></label><label>Credit/tháng<input min={0} type="number" value={quota} onChange={e=>setQuota(Number(e.target.value))}/></label><label>Yêu cầu/phút<input type="number" min={1} max={10000} value={rpm} onChange={e=>setRpm(Number(e.target.value))}/></label></div><div className={styles.choices}>{kinds.map(kind=><section key={kind}><h4>{names[kind]}</h4><label>Chọn mô hình<select aria-label={`Mô hình ${names[kind].toLowerCase()}`} value={chosen[kind]} onChange={e=>setChosen(old=>({...old,[kind]:e.target.value}))}><option value="">Không cấp</option>{catalog.filter(m=>kind!=='image'||m.image_generation).map(m=><option key={m.id} value={m.id}>{m.id} ({m.provider})</option>)}</select></label><label>Credit/yêu cầu<input disabled={!chosen[kind]} type="number" min={0} value={price[kind]} onChange={e=>setPrice(old=>({...old,[kind]:Number(e.target.value)}))}/></label>{kind==='image'&&!catalog.some(m=>m.image_generation)&&<small>Chưa có model hỗ trợ tạo ảnh trong danh mục CLI. Bạn có thể tạo tài khoản với model văn bản.</small>}{kind==='video'&&<small>Video tenant chưa xử lý tác vụ thực; sẽ trả 501 cho đến khi adapter sẵn sàng.</small>}</section>)}</div><p className={styles.hint}>Model được liệt kê từ CLI, nhưng khả năng Text/Ảnh/Video phải xác minh riêng. Tạo tài khoản không phát sinh tác vụ AI có phí.</p>{catalogError&&<p className={styles.error}>{catalogError}</p>}{error&&<p role="alert" className={styles.error}>{error}</p>}<button className="btn btn-primary" disabled={busy||catalog.length===0}>{busy?'Đang tạo…':'Tạo tài khoản + cấp mô hình + API Key'}</button><button type="button" className="btn btn-secondary" onClick={()=>setCreating(false)}>Hủy</button></form>}
  <div className={styles.columns}><section className={styles.list}><h3>Tài khoản ({users.length})</h3><input aria-label="Tìm tài khoản" placeholder="Tìm khách hàng…" value={search} onChange={e=>setSearch(e.target.value)}/>{users.filter(u=>(u.name+' '+(u.app_name||'')).toLowerCase().includes(search.toLowerCase())).map(u=><button key={u.id} className={`${styles.item} ${selected===u.id?styles.selected:''}`} onClick={()=>setSelected(u.id)}><strong>{u.name}</strong><small>{u.app_name||u.id.slice(0,12)} · {u.status==='active'?'Đang hoạt động':'Đã khóa'}</small></button>)}{users.length===0&&<p>Chưa có tài khoản.</p>}</section>
  <section className={styles.detail}>{active?<><div className={styles.top}><div><h3>{active.name}</h3><p>{active.app_name||'Tài khoản API'} · {active.status}</p></div><button className="btn btn-secondary" onClick={()=>openTasks(active.id)}>Xem tất cả tác vụ</button></div>{detailError&&<p role="alert" className={styles.error}>{detailError}</p>}<div className={styles.metrics}>{[['Tổng tác vụ',summary?.total],['Hoàn tất',summary?.completed],['Thất bại',summary?.failed],['Đang chờ/chạy',(summary?.queued||0)+(summary?.running||0)],['Credit đã tính',summary?.charged_credits],['Credit giữ trước',summary?.reserved_credits]].map(([label,n])=><div key={label}><span>{label}</span><strong>{format(n as number|undefined)}</strong></div>)}</div><h4>Mô hình được cấp</h4><div className={styles.grants}>{kinds.map(kind=>{const d=defaults.find(d=>d.user_id===active.id&&d.kind===kind);const m=models.find(m=>m.id===d?.route_id);return <div key={kind}><span>{names[kind]}</span><strong>{m?.label||'Chưa cấp'}</strong></div>})}</div><h4>Khóa API ({keys.filter(k=>k.user_id===active.id).length})</h4>{keyError&&<p role="alert" className={styles.error}>{keyError}</p>}
  {keys.filter(k=>k.user_id===active.id).map(k=>{
    const values=keySecrets?.account===active.id?keySecrets.values:undefined;
    const value=values?.[k.id];
    return <div className={styles.key} key={k.id}>
      <div><code>{value||`${k.prefix}••••••`}</code>
        {!value&&values&&k.status==='active'&&<small>Không có khóa đầy đủ. Có thể cấp khóa mới nếu cần.</small>}
      </div>
      <span>{k.status}</span>
      {value&&<button type="button" className="btn btn-secondary" onClick={()=>void copyKey(k.id,value)}>
        {copyFeedback?.id===k.id?(copyFeedback.ok?'Đã sao chép':'Thử sao chép lại'):'Sao chép khóa'}
      </button>}
    </div>;
  })}<div className={styles.top}><h4>Tác vụ gần đây</h4><button className="btn btn-secondary" onClick={()=>openTasks(active.id)}>Mở kho tác vụ</button></div>{recent.length===0?<p className={styles.hint}>Chưa có tác vụ nào trong dữ liệu tenant.</p>:<div className={styles.recent}>{recent.map(j=><div key={j.id}><span>{new Date(j.created_at).toLocaleString('vi-VN')}</span><strong>{j.model}</strong><span>{j.status}</span></div>)}</div>}</>:<div className={styles.empty}>Chọn tài khoản bên trái để xem lượt sử dụng, model, credit, tác vụ và lỗi.</div>}</section></div>
 </div>
}
