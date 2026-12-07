import { useCallback, useEffect, useState } from 'react';
import { tenantRequest } from './tenantApi';
import { KeyPermissionPanel } from './KeyPermissionPanel';
import { TenantTelemetryPanel } from './TenantTelemetryPanel';
import { Navigate, useNavigate, useSearchParams } from 'react-router-dom';
import { useTranslation } from 'react-i18next';
import { TenantAccountsPanel } from './TenantAccountsPanel';
import { TenantInformationPanel } from './TenantInformationPanel';
import { useAuthStore } from '@/stores';
import styles from './TenantPage.module.scss';

type User = { id:string; name:string; app_name?:string; notes?:string; status:string; monthly_limit:number; created_at?:string };
type Key = {id:string;user_id:string;prefix:string;status:string;monthly_limit:number;requests_per_minute:number;scoped?:boolean;name?:string;expires_at?:string};
type CatalogModel = {id:string;provider:string;tenant_voice_generation?:boolean;video_generation?:boolean};
type Model = {id:string;label:string;kind:'text'|'image'|'video'|'voice';provider:string;upstream_model:string;pool_id:string;max_concurrent:number;price_credits:number;pricing_unit:string;max_units:number;enabled:boolean;input_mimes:string[]};
type Grant = {user_id:string;route_id:string;enabled:boolean};
type Default = {user_id:string;kind:string;route_id:string};
type Price = {user_id:string;route_id:string;unit_price:number};
type TaskSummary = {total:number;queued:number;running:number;completed:number;failed:number;unknown:number};
type Plugin = {id:string;status:string;manifest:{engine:string;models:{id:string;kind:string}[]}};
type Overview = {users:number;keys:number;models:number;queued:number;running:number;mode:string};
const get=<T,>(path:string)=>tenantRequest<T>(path);
const post=<T,>(path:string,body:unknown)=>tenantRequest<T>(path,'POST',body);
const del=(path:string)=>tenantRequest(path,'DELETE');
const kinds=['text','image','video','voice'] as const;
const labels:Record<string,string>={text:'Văn bản',image:'Hình ảnh',video:'Video',voice:'Voice'};

const navigation = [
 {label:'customers_group',items:[['users','customers'],['advanced','keys'],['grants','permissions']]},
 {label:'operation_group',items:[['overview','overview'],['quota','quota'],['logs','logs']]},
 {label:'configuration_group',items:[['models','models'],['sources','sources'],['plugins','plugins'],['docs','docs'],['settings','settings']]},
] as const;
export function TenantPage(){
 const {t}=useTranslation();
 const navigate=useNavigate();
 const [params,setParams]=useSearchParams();
 const requestedSection=params.get('section')||'users';
 const section=navigation.some(group=>group.items.some(([id])=>id===requestedSection))?requestedSection:'users';
 const setSection=(next:string)=>setParams(next==='users'?{}:{section:next});

 const connection=useAuthStore(s=>s.connectionStatus);
 const apiBase=useAuthStore(s=>s.apiBase);
 const managementKey=useAuthStore(s=>s.managementKey);
 const [users,setUsers]=useState<User[]>([]),[keys,setKeys]=useState<Key[]>([]),[models,setModels]=useState<Model[]>([]),[grants,setGrants]=useState<Grant[]>([]),[defaults,setDefaults]=useState<Default[]>([]),[prices,setPrices]=useState<Price[]>([]),[taskSummary,setTaskSummary]=useState<TaskSummary|null>(null),[plugins,setPlugins]=useState<Plugin[]>([]);
 const [overview,setOverview]=useState<Overview|null>(null),[loading,setLoading]=useState(true),[busy,setBusy]=useState(false),[error,setError]=useState(''),[message,setMessage]=useState('');
 const [query,setQuery]=useState('');const [showCreate,setShowCreate]=useState(false);
 const [createSignal,setCreateSignal]=useState(0);
 useEffect(()=>{if(section!=='users')setCreateSignal(0);},[section]);
 const [appName,setAppName]=useState('');const [notes,setNotes]=useState('');
 const [editUser,setEditUser]=useState<User|null>(null);
 const [name,setName]=useState(''),[quota,setQuota]=useState(0),[selected,setSelected]=useState('');
 const [model,setModel]=useState<Model>({id:'',label:'',kind:'text',provider:'codex',upstream_model:'',pool_id:'codex',max_concurrent:1,price_credits:1,pricing_unit:'request',max_units:1,enabled:false,input_mimes:[]});
 const [manifest,setManifest]=useState('');
 const [catalog,setCatalog]=useState<CatalogModel[]>([]);
 const [catalogLoading,setCatalogLoading]=useState(false);
 const [chosenCatalog,setChosenCatalog]=useState('');
 const [catalogError,setCatalogError]=useState('');
 const discover=async()=>{
  setCatalogLoading(true);setCatalogError('');
  try{
   const response=await get<{data:CatalogModel[]}>('/catalog');
   setCatalog(response.data||[]);
  }catch(e){setCatalogError(e instanceof Error?e.message:String(e));}
  finally{setCatalogLoading(false);}
 };
 const importCatalog=(selected:string)=>{
  setChosenCatalog(selected);
  const found=catalog.find(item=>item.id===selected);
  if(!found)return;
  const aliasBase=('cli-'+selected.toLowerCase().replace(/[^a-z0-9-]/g,'-').replace(/-+/g,'-')).slice(0,56).replace(/-$/,'');
  const alias=aliasBase.length>=2?aliasBase:'cli-model';
  setModel({id:alias,label:found.id,kind:found.tenant_voice_generation?'voice':found.video_generation?'video':'text',provider:found.provider||'unknown',upstream_model:found.id,pool_id:alias,max_concurrent:1,price_credits:1,pricing_unit:'request',max_units:1,enabled:false,input_mimes:[]});
 };

 const load=useCallback(async()=>{
  const [u,k,m,g,d,p,j,pl,o]=await Promise.all([get<{data:User[]}>('/users'),get<{data:Key[]}>('/keys'),get<{data:Model[]}>('/models'),get<{data:Grant[]}>('/grants'),get<{data:Default[]}>('/defaults'),get<{data:Price[]}>('/prices'),get<TaskSummary>('/task-summary').catch(()=>null),get<{data:Plugin[]}>('/plugins'),get<Overview>('/overview')]);
  const session=useAuthStore.getState();
  if(session.apiBase!==apiBase||session.managementKey!==managementKey)return;
  setUsers(u.data||[]);setKeys(k.data||[]);setModels(m.data||[]);setGrants(g.data||[]);setDefaults(d.data||[]);setPrices(p.data||[]);setTaskSummary(j);setPlugins(pl.data||[]);setOverview(o);
 },[apiBase,managementKey]);
 useEffect(()=>{if(connection!=='connected'){setLoading(false);return;}let active=true;setLoading(true);setError('');void load().catch(e=>{if(active)setError(String(e?.message||e));}).finally(()=>{if(active)setLoading(false);});return()=>{active=false;};},[connection,load]);
 const perform=async(action:()=>Promise<unknown>,done='Đã cập nhật')=>{setBusy(true);setError('');setMessage('');try{await action();await load();setMessage(done);}catch(e){setError(e instanceof Error?e.message:String(e));}finally{setBusy(false);}};
 const allowed=(uid:string,id:string)=>grants.some(x=>x.user_id===uid&&x.route_id===id&&x.enabled);
 const chosenUser=users.find(u=>u.id===selected);
 const visibleUsers=users.filter(u=>(u.name+' '+u.id).toLowerCase().includes(query.toLowerCase()));
 const visibleModels=models.filter(m=>(m.label+' '+m.id+' '+m.provider).toLowerCase().includes(query.toLowerCase()));
 const warningJobs=taskSummary?.unknown??'—';
 const activeUsers=users.filter(u=>u.status==='active').length;
 if(requestedSection==='jobs')return <Navigate to="/tasks" replace/>;
 if(requestedSection==='test')return <Navigate to="/connection-test" replace/>;
 if(connection!=='connected')return <div className={styles.page}><h1>{t('tenant_ui.customers_title')}</h1><p>Hãy kết nối với CLIProxyAPI bằng khóa quản trị trong phần Đăng nhập trước.</p></div>;
 return <div className={styles.page}>
  <header className={styles.heading}><div><h1>{t('tenant_ui.customers_title')}</h1><p>{t('tenant_ui.customers_description')}</p></div><div className={styles.headerActions}><button className="btn btn-secondary" disabled={busy} onClick={()=>void perform(load,'Đã làm mới')}>Làm mới</button><button className="btn btn-primary" onClick={()=>{setSection('users');setCreateSignal(n=>n+1);}}>+ {t('tenant_ui.create_customer')}</button></div></header>
  {(section==='overview'||section==='users')&&<div className={styles.stats}>
    <div><span>{t('tenant_ui.customers')}</span><strong>{loading?'—':users.length}</strong></div>
    <div><span>{t('tenant_ui.active_customers')}</span><strong>{loading?'—':activeUsers}</strong></div>
    <div><span>{t('tenant_ui.api_keys')}</span><strong>{loading?'—':keys.length}</strong></div>
    <div><span>{t('tenant_ui.models')}</span><strong>{loading?'—':models.length}</strong></div>
  </div>}
  {error&&<p className={styles.error} role="alert">{error}</p>}{message&&<p className={styles.notice} role="status">{message}</p>}
  {loading?<div className={styles.loading}>Đang kết nối CLIProxyAPI và tải dữ liệu quản trị…</div>:<>
   <select className={styles.mobileNavigation} aria-label={t('tenant_ui.customer_navigation')} value={section} onChange={event=>setSection(event.target.value)}>
     {navigation.map(group=><optgroup key={group.label} label={t(`tenant_ui.${group.label}`)}>{group.items.map(([id,label])=><option key={id} value={id}>{t(`tenant_ui.${label}`)}</option>)}</optgroup>)}
   </select>
   <div className={styles.workspace}>
   <nav className={styles.navigation} aria-label={t('tenant_ui.customer_navigation')}>
     {navigation.map(group=><div className={styles.navGroup} key={group.label}>
       <span>{t(`tenant_ui.${group.label}`)}</span>
       {group.items.map(([id,label])=><button key={id} type="button" className={section===id?styles.active:''} aria-current={section===id?'page':undefined} onClick={()=>setSection(id)}>{t(`tenant_ui.${label}`)}</button>)}
     </div>)}
   </nav>
   <section className={styles.content}>
   {(section==='advanced'||section==='models')&&<div className={styles.toolbar}><input aria-label="Tìm kiếm" placeholder="Tìm theo tên, mã hoặc provider…" value={query} onChange={e=>setQuery(e.target.value)}/></div>}
   {section==='overview'&&<><TenantTelemetryPanel mode="overview" customerNames={Object.fromEntries(users.map(u=>[u.id,u.name]))}/><div className={styles.columns}>
     <section className={styles.panel}><h2>Hoạt động API</h2><div className={styles.summaryRows}><div><span>Đang chờ hàng đợi</span><strong>{taskSummary?.queued??overview?.queued??'—'}</strong></div><div><span>Đang chạy</span><strong>{taskSummary?.running??overview?.running??'—'}</strong></div><div><span>Hoàn tất</span><strong>{taskSummary?.completed??'—'}</strong></div><div><span>Cần đối soát</span><strong>{warningJobs}</strong></div><div><span>Thất bại / đã hủy</span><strong>{taskSummary?.failed??'—'}</strong></div><div><span>Tổng tác vụ</span><strong>{taskSummary?.total??'—'}</strong></div></div><p className={styles.muted}>Tác vụ không rõ kết quả phải đối soát trước khi tính hoặc hoàn credit.</p></section>
     <section className={styles.panel}><h2>Thiết lập nhanh</h2><p className={styles.muted}>Tạo khách hàng, cấp khóa riêng, chọn model được phép sử dụng và đặt giá theo từng khách hàng.</p><div className={styles.quickActions}><button className="btn btn-secondary" onClick={()=>{setSection('users');setCreateSignal(n=>n+1);}}>Tạo khách hàng</button><button className="btn btn-secondary" onClick={()=>setSection('models')}>Quản lý model</button><button className="btn btn-secondary" onClick={()=>setSection('grants')}>Phân quyền</button><button className="btn btn-secondary" onClick={()=>{navigate('/tasks');}}>Mở kho tác vụ</button></div></section>
     <section className={`${styles.panel} ${styles.wide}`}><div className={styles.sectionHeading}><h2>Khách hàng gần đây</h2><button className="btn btn-secondary" onClick={()=>setSection('users')}>Xem danh sách</button></div><div className={styles.scroll}><table><thead><tr><th>Khách hàng</th><th>Trạng thái</th><th>API Key</th><th>Quota tháng</th></tr></thead><tbody>{users.slice(-6).reverse().map(u=><tr key={u.id}><td><strong>{u.name}</strong><small>{u.id}</small></td><td>{u.status==='active'?'Hoạt động':u.status==='deleted'?'Đã xóa':'Đã khóa'}</td><td>{keys.filter(k=>k.user_id===u.id&&k.status==='active').length}</td><td>{u.monthly_limit===0?'Không giới hạn':u.monthly_limit}</td></tr>)}{users.length===0&&<tr><td colSpan={4}>Chưa có khách hàng. Hãy tạo khách hàng đầu tiên để bắt đầu cung cấp API.</td></tr>}</tbody></table></div></section>
   </div></>}
   {section==='quota'&&<TenantTelemetryPanel mode="quota" customerNames={Object.fromEntries(users.map(u=>[u.id,u.name]))}/>}
   {section==='logs'&&<TenantTelemetryPanel mode="logs" customerNames={Object.fromEntries(users.map(u=>[u.id,u.name]))}/>}
   {(section==='sources'||section==='docs'||section==='settings')&&<TenantInformationPanel mode={section as 'sources'|'docs'|'settings'} openModels={()=>setSection('models')}/>}
   {section==='users'&&<TenantAccountsPanel users={users} keys={keys} models={models} defaults={defaults as {user_id:string;kind:'text'|'image'|'video'|'voice';route_id:string}[]} refresh={load} createSignal={createSignal} openTasks={(userId)=>navigate(`/tasks?user_id=${encodeURIComponent(userId)}`)}/>}
   {section==='advanced'&&<div className={styles.columns}>
    {showCreate&&<form className={styles.panel} onSubmit={e=>{e.preventDefault();void perform(async()=>{await post('/users',{name,app_name:appName,notes,monthly_limit:quota});setName('');setAppName('');setNotes('');setShowCreate(false);},'Đã tạo khách hàng');}}><h2>Tạo khách hàng</h2><label>Tên khách hàng<input required maxLength={100} value={name} onChange={e=>setName(e.target.value)} placeholder="Tên công ty hoặc cá nhân"/></label><label>Tên ứng dụng<input maxLength={120} value={appName} onChange={e=>setAppName(e.target.value)} placeholder="Không bắt buộc"/></label><label>Ghi chú<textarea rows={3} maxLength={1000} value={notes} onChange={e=>setNotes(e.target.value)}/></label><label>Quota credit/tháng<input type="number" min={0} value={quota} onChange={e=>setQuota(Number(e.target.value))}/></label><button className="btn btn-primary" disabled={busy}>Tạo khách hàng</button><button className="btn btn-secondary" type="button" onClick={()=>setShowCreate(false)}>Hủy</button></form>}
    <KeyPermissionPanel users={users} models={models} keys={keys} onChanged={load} />
    {editUser&&<form className={styles.panel} onSubmit={e=>{e.preventDefault();void perform(async()=>{await tenantRequest(`/users/${editUser.id}`,'PUT',{name:editUser.name,app_name:editUser.app_name||'',notes:editUser.notes||''});setEditUser(null);},'Đã lưu thông tin khách hàng');}}><h2>Chỉnh sửa khách hàng</h2><label>Tên<input required maxLength={100} value={editUser.name} onChange={e=>setEditUser({...editUser,name:e.target.value})}/></label><label>Ứng dụng<input maxLength={120} value={editUser.app_name||''} onChange={e=>setEditUser({...editUser,app_name:e.target.value})}/></label><label>Ghi chú<textarea rows={3} maxLength={1000} value={editUser.notes||''} onChange={e=>setEditUser({...editUser,notes:e.target.value})}/></label><button className="btn btn-primary" disabled={busy}>Lưu</button><button type="button" className="btn btn-secondary" onClick={()=>setEditUser(null)}>Hủy</button></form>}
    <section className={`${styles.panel} ${styles.wide}`}><h2>Danh sách khách hàng</h2><div className={styles.scroll}><table><thead><tr><th>Khách hàng</th><th>Quota</th><th>Trạng thái</th><th>Thao tác</th></tr></thead><tbody>{visibleUsers.map(u=><tr key={u.id}><td>{u.name}<small>{u.id}</small></td><td>{u.monthly_limit===0?'Không giới hạn':u.monthly_limit}</td><td>{u.status==='active'?'Đang dùng':u.status==='deleted'?'Đã xóa':'Đã khóa'}</td><td>{u.status!=='deleted'&&<><button disabled={busy} onClick={()=>setEditUser({...u})}>Sửa</button><button disabled={busy} onClick={()=>void perform(()=>post(`/users/${u.id}/status`,{status:u.status==='active'?'disabled':'active'}))}>{u.status==='active'?'Khóa':'Mở'}</button><button disabled={busy} onClick={()=>{if(window.confirm(`Xóa quyền API của ${u.name}? Lịch sử tính phí sẽ được giữ lại.`))void perform(()=>del(`/users/${u.id}`));}}>Xóa</button></>}</td></tr>)}</tbody></table></div><h2>Danh sách khóa</h2><div className={styles.scroll}><table><thead><tr><th>Khóa</th><th>Khách hàng</th><th>Quota</th><th>Giới hạn/phút</th><th>Trạng thái</th><th></th></tr></thead><tbody>{keys.map(k=><tr key={k.id}><td><code>{k.prefix}••••••</code></td><td>{users.find(u=>u.id===k.user_id)?.name}</td><td>{k.monthly_limit===0?'∞':k.monthly_limit}</td><td>{k.requests_per_minute}</td><td>{k.status==='active'?'Đang dùng':'Đã thu hồi'}</td><td>{k.status==='active'&&<><button disabled={busy} onClick={()=>{const text=window.prompt('Quota credit/tháng mới (0 = không giới hạn):',String(k.monthly_limit));if(text===null)return;const number=Number(text);if(!Number.isSafeInteger(number)||number<0){setError('Quota không hợp lệ.');return;}void perform(()=>post(`/keys/${k.id}/quota`,{monthly_limit:number}),'Đã cập nhật quota API Key');}}>Quota</button><button disabled={busy} onClick={()=>{const text=window.prompt('Giới hạn request/phút mới:',String(k.requests_per_minute));if(text===null)return;const number=Number(text);if(!Number.isSafeInteger(number)||number<1||number>10000){setError('Giới hạn không hợp lệ.');return;}void perform(()=>post(`/keys/${k.id}/rate`,{requests_per_minute:number}),'Đã cập nhật tốc độ API Key');}}>RPM</button><button disabled={busy} onClick={()=>{if(window.confirm('Thu hồi khóa này?'))void perform(()=>post(`/keys/${k.id}/revoke`,{}));}}>Thu hồi</button></>}</td></tr>)}</tbody></table></div></section>
   </div>}
   {section==='models'&&<div className={styles.columns}><section className={`${styles.panel} ${styles.wide}`}><h2>Model hiện có trong CLIProxyAPI</h2><p>Danh mục AI hiện có của CLI và model đã cấp cho khách hàng là hai danh mục khác nhau. Hãy chọn model, kiểm tra loại/giá rồi bật và lưu vào kho khách hàng. Chưa gọi AI có phí.</p><div className={styles.headerActions}><button className="btn btn-secondary" disabled={catalogLoading} onClick={()=>void discover()}>{catalogLoading?'Đang đọc…':'Đọc danh mục model từ CLI'}</button><select aria-label="Chọn model CLI" value={chosenCatalog} onChange={e=>importCatalog(e.target.value)}><option value="">Chọn model có sẵn…</option>{catalog.map(item=><option key={item.id} value={item.id}>{item.id} · {item.provider}</option>)}</select></div><p>{catalog.length?`${catalog.length} model CLI được tìm thấy. Model được chọn sẽ điền vào biểu mẫu phía dưới.`:'Nhấn Đọc danh mục để lấy model hiện có.'}</p>{catalogError&&<p role="alert" className={styles.error}>{catalogError}</p>}</section><form className={styles.panel} onSubmit={e=>{e.preventDefault();if(model.kind==='voice'&&!catalog.some(c=>c.id===model.upstream_model&&c.provider===model.provider&&c.tenant_voice_generation)){setError('Model Voice chưa có adapter được xác minh trong danh mục CLI. Hãy tải lại danh mục và chọn model được hỗ trợ.');return;}void perform(()=>post('/models',model),'Đã lưu model');}}><h2>Đăng ký model cho khách hàng</h2><p>Vui lòng xác nhận đúng loại Text/Ảnh/Video/Voice, giá và giới hạn trước khi bật model. Voice chỉ dùng model có adapter TTS đã xác minh.</p><label>ID model<input required value={model.id} onChange={e=>setModel({...model,id:e.target.value})}/></label><label>Tên hiển thị<input required value={model.label} onChange={e=>setModel({...model,label:e.target.value})}/></label><label>Loại<select value={model.kind} onChange={e=>setModel({...model,kind:e.target.value as Model['kind'],pricing_unit:'request',max_units:1})}>{kinds.map(k=><option key={k} value={k}>{labels[k]}</option>)}</select></label><label>Provider<input required value={model.provider} onChange={e=>setModel({...model,provider:e.target.value})}/></label><label>Upstream model<input required value={model.upstream_model} onChange={e=>setModel({...model,upstream_model:e.target.value})}/></label><label>Pool ID<input required value={model.pool_id} onChange={e=>setModel({...model,pool_id:e.target.value})}/></label><label>Luồng đồng thời<input type="number" min={1} max={128} value={model.max_concurrent} onChange={e=>setModel({...model,max_concurrent:Number(e.target.value)})}/></label><label>Giá credit/đơn vị<input type="number" min={0} value={model.price_credits} onChange={e=>setModel({...model,price_credits:Number(e.target.value)})}/></label><label>Đơn vị tính phí<select value={model.pricing_unit} onChange={e=>setModel({...model,pricing_unit:e.target.value,max_units:e.target.value==='request'?1:100})}><option value="request">Theo yêu cầu</option>{model.kind==='text'&&<option value="k_tokens">1.000 token</option>}{model.kind==='image'&&<option value="image">Theo ảnh</option>}{model.kind==='video'&&<option value="video_second">Theo giây video</option>}</select></label><label>Đơn vị tối đa<input type="number" min={1} value={model.max_units} disabled={model.pricing_unit==='request'} onChange={e=>setModel({...model,max_units:Number(e.target.value)})}/></label><label className={styles.check}><input type="checkbox" checked={model.enabled} onChange={e=>setModel({...model,enabled:e.target.checked})}/> Bật model</label><button className="btn btn-primary" disabled={busy||(model.kind==='voice'&&!catalog.some(c=>c.id===model.upstream_model&&c.provider===model.provider&&c.tenant_voice_generation))}>Lưu model</button></form><section className={styles.panel}><h2>Model đã khai báo</h2><p>Chọn một model để chỉnh sửa. Video hỗ trợ route xAI, Muse hoặc Veo đã cấu hình; chỉnh ảnh dùng model có hỗ trợ ImagesEdits.</p>{visibleModels.map(m=><button key={m.id} className={styles.modelRow} onClick={()=>setModel({...m,input_mimes:m.input_mimes||[]})}><strong>{m.label}</strong><span>{labels[m.kind]} · {m.provider} · {m.enabled?'Đang bật':'Đang tắt'}</span><small>{m.upstream_model} · {m.price_credits} credit/{m.pricing_unit}</small></button>)}</section></div>}
   {section==='grants'&&<div className={styles.panel}><h2>Cấp quyền và AI mặc định</h2><label>Khách hàng<select value={selected} onChange={e=>setSelected(e.target.value)}><option value="">Chọn khách hàng</option>{users.filter(u=>u.status==='active').map(u=><option key={u.id} value={u.id}>{u.name}</option>)}</select></label>{models.length===0&&<p>Chưa có model được đăng ký. Vào Danh mục AI để chọn model từ CLI và lưu trước khi phân quyền.</p>}{chosenUser&&kinds.map(k=><section key={k} className={styles.grantGroup}><h3>{labels[k]}</h3><label>Model mặc định<select value={defaults.find(d=>d.user_id===selected&&d.kind===k)?.route_id||''} onChange={e=>void perform(()=>post('/defaults',{user_id:selected,kind:k,route_id:e.target.value}))}><option value="">Chưa chọn</option>{models.filter(m=>m.kind===k&&m.enabled&&allowed(selected,m.id)).map(m=><option key={m.id} value={m.id}>{m.label}</option>)}</select></label>{models.filter(m=>m.kind===k).map(m=><div key={m.id} className={styles.grantRow}><span>{m.label} <small>{m.enabled?'Đang bật':'Đang tắt'}</small></span><button disabled={busy||!m.enabled} onClick={()=>void perform(()=>post('/grants',{user_id:selected,route_id:m.id,enabled:!allowed(selected,m.id)}))}>{allowed(selected,m.id)?'Thu hồi quyền':'Cấp quyền'}</button><label>Giá riêng<input type="number" min={0} placeholder="Kế thừa giá chung" key={`${selected}:${m.id}:${prices.find(p=>p.user_id===selected&&p.route_id===m.id)?.unit_price??'default'}`} defaultValue={prices.find(p=>p.user_id===selected&&p.route_id===m.id)?.unit_price??''} onBlur={e=>{const raw=e.target.value;void perform(()=>post('/prices',{user_id:selected,route_id:m.id,unit_price:raw===''?null:Number(raw)}));}}/></label></div>)}</section>)}</div>}
   {section==='plugins'&&<div className={styles.columns}><form className={styles.panel} onSubmit={e=>{e.preventDefault();void perform(async()=>{await post('/plugins',JSON.parse(manifest));setManifest('');},'Đã đăng ký manifest');}}><h2>Đăng ký manifest plugin</h2><p>Chỉ đăng ký metadata, không tự chạy mã plugin bên ngoài.</p><textarea rows={12} required value={manifest} onChange={e=>setManifest(e.target.value)} placeholder='{"manifest_version":"0.1","id":"my-plugin",...}'/><button className="btn btn-primary" disabled={busy}>Đăng ký</button><p>Tài liệu chi tiết: <a href="http://127.0.0.1:8317/management/tenants/docs/plugin-contract.md" target="_blank" rel="noreferrer">Hợp đồng plugin CLI</a></p></form><section className={styles.panel}><h2>Plugin đã đăng ký</h2>{plugins.map(p=><div className={styles.pluginRow} key={p.id}><strong>{p.id}</strong><small>{p.manifest.engine} · {p.status} · {p.manifest.models.length} model</small>{p.status==='registered'&&p.manifest.engine==='cliproxyapi'&&<button onClick={()=>void perform(()=>post(`/plugins/${p.id}/approve`,{}))}>Phê duyệt</button>}{p.status!=='disabled'&&<button onClick={()=>void perform(()=>post(`/plugins/${p.id}/disable`,{}))}>Vô hiệu hóa</button>}</div>)}</section></div>}
   </section></div>
  </>}
 </div>;
}
