import { useCallback, useEffect, useRef, useState, type FormEvent } from 'react';
import { createRoot } from 'react-dom/client';
import '../../../../../src/styles/global.scss';
import './tenant.scss';

type MediaKind='text'|'image'|'video'|'voice';
type User={id:string;name:string;status:string;monthly_limit:number};
type PricingUnit='request'|'k_tokens'|'image'|'video_second';
type Route={id:string;label:string;kind:MediaKind;provider:string;upstream_model:string;pool_id:string;max_concurrent:number;price_credits:number;pricing_unit:PricingUnit;max_units:number;enabled:boolean;input_mimes:string[]};
type Key={id:string;user_id:string;prefix:string;status:string;monthly_limit:number|null;requests_per_minute:number};
type Grant={user_id:string;route_id:string;enabled:boolean};
type Plugin={id:string;version:string;status:string;created_at:string;manifest:{
  engine:string;provider:string;description?:string;models:Array<{id:string;kind:MediaKind;actions:string[]}>
}};
type ModelDefault={user_id:string;kind:MediaKind;route_id:string};
type Job={id:string;model:string;type:string;status:string;error:string|null;created_at:string;updated_at:string;reserved_credits:number;charged_credits:number;billed_units:number;pricing_unit:string};
type KeyUsage={key_id:string;user_id:string;spent_or_reserved_credits:number;limit:number|null};
type UserPrice={user_id:string;route_id:string;unit_price:number};
type BillingEvent={id:string;job_id:string;user_id:string;key_id:string;event:string;credits:number;recorded_at:string};
type Capabilities={text_generate:boolean;image_generate:boolean;image_edit:boolean;video_generate:boolean;voice_generate?:boolean;reference_upload:boolean;audio_input:boolean;document_input:boolean;note:string};
const categories=[{id:'text',label:'Văn bản',icon:'T'},{id:'image',label:'Hình ảnh',icon:'I'},{id:'video',label:'Video',icon:'V'},{id:'voice',label:'Voice',icon:'A'}] as const;

export function App() {
  const [token,setToken]=useState('');
  const [ready,setReady]=useState(false);
  const session = useRef(new AbortController());
  const [section,setSection]=useState('overview');
  const [search,setSearch]=useState('');
  const [jobFilter,setJobFilter]=useState('all');
  const [modelFilter,setModelFilter]=useState('all');
  const [saving,setSaving]=useState(false);
  const [notice,setNotice]=useState('');
  const [error,setError]=useState('');
  const [users,setUsers]=useState<User[]>([]);
  const [routes,setRoutes]=useState<Route[]>([]);
  const [keys,setKeys]=useState<Key[]>([]);
  const [keyUsage,setKeyUsage]=useState<KeyUsage[]>([]);
  const [grants,setGrants]=useState<Grant[]>([]);
  const [plugins,setPlugins]=useState<Plugin[]>([]);
  const [modelDefaults,setModelDefaults]=useState<ModelDefault[]>([]);
  const [userPrices,setUserPrices]=useState<UserPrice[]>([]);
  const [billingEvents,setBillingEvents]=useState<BillingEvent[]>([]);
  const [priceDrafts,setPriceDrafts]=useState<Record<string,string>>({});
  const [jobs,setJobs]=useState<Job[]>([]);
  const [overview,setOverview]=useState<Record<string,unknown>>({});
  const [capabilities,setCapabilities]=useState<Capabilities|null>(null);
  const [name,setName]=useState('');
  const [quota,setQuota]=useState(1000);
  const [userId,setUserId]=useState('');
  const [modelId,setModelId]=useState('');
  const [routeName,setRouteName]=useState('');
  const [provider,setProvider]=useState('codex');
  const [upstream,setUpstream]=useState('');
  const [pool,setPool]=useState('codex');
  const [kind,setKind]=useState<MediaKind>('text');
  const [concurrent,setConcurrent]=useState(1);
  const [price,setPrice]=useState(1);
  const [pricingUnit,setPricingUnit]=useState<PricingUnit>('request');
  const [maxUnits,setMaxUnits]=useState(1);
  const [inputMimes,setInputMimes]=useState('');
  const [enabled,setEnabled]=useState(false);
  const [newKey,setNewKey]=useState('');
  const [manifestText,setManifestText]=useState('');
  const [keyQuota,setKeyQuota]=useState('');
  const [keyRate,setKeyRate]=useState(60);
  const [editQuota,setEditQuota]=useState<Record<string,string>>({});

  const api = useCallback(async <T,>(path:string,method='GET',body?:unknown):Promise<T> => {
    const { signal } = session.current;
    const resp=await fetch(path,{
      method,headers:{Authorization:'Bearer '+token,...(body!==undefined?{'Content-Type':'application/json'}:{})},
      body:body!==undefined?JSON.stringify(body):undefined,
      cache:'no-store',signal,
    });
    const value=await resp.json();
    signal.throwIfAborted();
    if(!resp.ok)throw new Error(value?.error?.message||'Yêu cầu thất bại.');
    return value as T;
  }, [token]);
  const refresh = useCallback(async () => {
    const { signal } = session.current;
    const [u,r,k,g,j,o,usage,d,pluginData,prices,billing,available]=await Promise.all([
      api<{data:User[]}>('/v0/management/tenants/users'),api<{data:Route[]}>('/v0/management/tenants/models'),
      api<{data:Key[]}>('/v0/management/tenants/keys'),api<{data:Grant[]}>('/v0/management/tenants/grants'),
      api<{data:Job[]}>('/v0/management/tenants/jobs'),api<Record<string,unknown>>('/v0/management/tenants/overview'),
      api<{keys:KeyUsage[]}>('/v0/management/tenants/usage'),
      api<{data:ModelDefault[]}>('/v0/management/tenants/defaults'),
      api<{data:Plugin[]}>('/v0/management/tenants/plugins'),
      api<{data:UserPrice[]}>('/v0/management/tenants/prices'),
      api<{data:BillingEvent[]}>('/v0/management/tenants/billing'),
      api<{data:Capabilities}>('/v0/management/tenants/capabilities'),
    ]);
    signal.throwIfAborted();
    setUsers(u.data);setRoutes(r.data);setKeys(k.data);setGrants(g.data);setJobs(j.data);setOverview(o);
    setKeyUsage(usage.keys);setModelDefaults(d.data);setPlugins(pluginData.data);
    setUserPrices(prices.data);setBillingEvents(billing.data);setCapabilities(available.data);
    setReady(true);
  }, [api]);
  useEffect(()=>{if(ready){const t=setInterval(()=>void refresh().catch(()=>{}),10000);return ()=>clearInterval(t);}},[ready,refresh]);

  function resetSession(nextToken = '') {
    session.current.abort();
    session.current = new AbortController();
    setToken(nextToken);
    setReady(false);
    setNewKey('');
    setError('');
    setNotice('');
    setSaving(false);
    setEditQuota({});
    setPriceDrafts({});
  }

  async function perform(operation:()=>Promise<unknown>, success='Đã cập nhật') {
    if(saving)return;
    const { signal } = session.current;
    setSaving(true);setError('');setNotice('');
    try{await operation();signal.throwIfAborted();setNotice(success);await refresh();}
    catch(e){if(!signal.aborted)setError(e instanceof Error?e.message:String(e));}
    finally{if(!signal.aborted)setSaving(false);}
  }
  async function connect(e:FormEvent) {
    e.preventDefault();
    if(saving)return;
    const { signal } = session.current;
    setError('');
    setSaving(true);
    try{await refresh();}
    catch(e){if(!signal.aborted)setError(e instanceof Error?e.message:String(e));}
    finally{if(!signal.aborted)setSaving(false);}
  }
  function selectKind(next:MediaKind){
    setKind(next);setProvider(next==='video'||next==='voice'?'xai':'codex');setPool(next==='video'||next==='voice'?'xai':'codex');
    setPricingUnit('request');setMaxUnits(1);
  }
  const granted=(uid:string,rid:string)=>grants.some(g=>g.user_id===uid&&g.route_id===rid&&g.enabled);
  const button=(text:string,action:()=>void,extra='')=><button type="button" disabled={saving} className={'btn btn-secondary '+extra} onClick={action}>{text}</button>;
  const visibleUsers=users.filter(u=>(u.name+' '+u.id).toLowerCase().includes(search.toLowerCase()));
  const visibleRoutes=routes.filter(r=>(modelFilter==='all'||r.kind===modelFilter)&&(r.label+' '+r.id+' '+r.provider).toLowerCase().includes(search.toLowerCase()));
  const visibleJobs=jobs.filter(j=>(jobFilter==='all'||j.status===jobFilter)&&(j.id+' '+j.model).toLowerCase().includes(search.toLowerCase()));
  const totalReserved=jobs.filter(j=>['queued','running','unknown','resuming'].includes(j.status)).reduce((sum,j)=>sum+(j.reserved_credits||0),0);
  const totalCharged=jobs.filter(j=>j.status==='completed').reduce((sum,j)=>sum+(j.charged_credits||0),0);

  if(!ready)return <main className="tg-login">
    <div className="card tg-login-card">
      <span className="tg-brand">CLIPROXYAPI / NGƯỜI DÙNG</span>
      <h1>Quản trị API trên CLIProxyAPI</h1>
      <p>Nhập khóa quản trị CLIProxyAPI hiện tại để sử dụng chung quyền quản trị.</p>
      <form onSubmit={connect}>
        <label htmlFor="adminToken">Management Key CLIProxyAPI</label>
        <input id="adminToken" type="password" className="input" autoComplete="off" value={token} onChange={e=>resetSession(e.target.value)} placeholder="Management Key hiện có" required/>
        {error&&<p className="tg-error" role="alert">{error}</p>}
        <button className="btn btn-primary" type="submit" disabled={saving}>Mở bảng điều khiển</button>
      </form>
      <p className="tg-hint">Dùng khóa quản trị CLIProxyAPI đang có. Khóa không được ghi vào trình duyệt.</p>
    </div>
  </main>;

  return <div className="tg-app">
    <aside className="tg-side">
      <div className="tg-brand">CLIProxyAPI <small>TRUNG TÂM CUNG CẤP API</small></div>
      <div className="tg-side-label">DANH MỤC</div>
      {[
        ['overview','Tổng quan','▤'],
        ['users','Khách hàng & API Key','▦'],
        ['models','Danh mục AI','◈'],
        ['grants','Phân quyền model','◎'],
        ['pricing','Bảng giá & credit','◉'],
        ['jobs','Hàng chờ & tác vụ','◷'],
        ['plugins','Plugin & kết nối','⬡'],
        ['docs','Tài liệu API','▣'],
      ].map(([id,label,icon])=><button key={id} className={'tg-nav '+(section===id?'tg-active':'')} onClick={()=>setSection(id)}><span>{icon}</span>{label}</button>)}
      <div className="tg-side-footer">
        <span className="tg-dot"/>{overview.mode==='native-cli'?'CHẠY TRONG CLI CHÍNH':'CHƯA KẾT NỐI'}
        <button type="button" className="btn btn-secondary" onClick={()=>resetSession()}>Khóa giao diện</button>
      </div>
    </aside>
    <main className="tg-main">
      <header className="tg-top">
        <div><p className="tg-eyebrow">CÙNG TIẾN TRÌNH CLI PROXY API</p><h1>{{overview:'Trung tâm cung cấp API',users:'Khách hàng & API Key',models:'Danh mục AI',grants:'Phân quyền model',pricing:'Bảng giá & credit',jobs:'Hàng chờ & tác vụ',plugins:'Plugin & kết nối',docs:'Tài liệu API'}[section]||'Quản trị API'}</h1></div>
        <div className="tg-top-actions"><a className="btn btn-secondary" href="/management/tenants/docs/openapi.yaml" target="_blank" rel="noopener noreferrer">Tài liệu API</a>{button('Làm mới',()=>void perform(refresh,'Đã làm mới dữ liệu'))}</div>
      </header>
      {(notice||error)&&<div className={error?'tg-alert tg-error':'tg-alert tg-success'} role="status">{error||notice}</div>}
      {section!=='docs'&&<div className="tg-toolbar"><label htmlFor="tenantSearch">Tìm kiếm</label><input id="tenantSearch" className="input" placeholder="Tìm khách hàng, model hoặc mã tác vụ…" value={search} onChange={e=>setSearch(e.target.value)}/><span className="tg-toolbar-count">{users.length} khách hàng · {routes.length} model · {jobs.length} tác vụ</span></div>}
      <div className="tg-metrics">
        <div className="card"><span>Người dùng</span><strong>{users.length}</strong></div>
        <div className="card"><span>Model cấu hình</span><strong>{routes.length}</strong></div>
        <div className="card"><span>Khóa API</span><strong>{keys.filter(x=>x.status==='active').length}</strong></div>
        <div className="card"><span>Chờ xử lý</span><strong>{jobs.filter(x=>x.status==='queued').length}</strong></div>
      </div>
      {capabilities&&section!=='docs'&&<div className="tg-capability-bar"><strong>Khả năng tenant:</strong><span className="tg-on">Văn bản {capabilities.text_generate?'có adapter':'chưa hỗ trợ'}</span><span className={capabilities.image_generate?'tg-on':'tg-off'}>Tạo ảnh {capabilities.image_generate?'có adapter':'chưa hỗ trợ'}</span><span className={capabilities.video_generate?'tg-on':'tg-off'}>Video {capabilities.video_generate?'có adapter':'chưa hỗ trợ'}</span><span className={capabilities.voice_generate?'tg-on':'tg-off'}>Voice {capabilities.voice_generate?'có adapter TTS':'chưa hỗ trợ'}</span><span className={capabilities.reference_upload?'tg-on':'tg-off'}>Tệp tham chiếu {capabilities.reference_upload?'có adapter':'chưa hỗ trợ'}</span></div>}
      {section==='overview'&&<div className="tg-two">
        <section className="card tg-span tg-overview-intro"><div><h2>Hệ thống API đa khách hàng</h2><p>Một CLIProxyAPI, một cổng 8317. Khách hàng chỉ truy cập những model đã được cấp và sử dụng API Key của riêng họ.</p></div><a className="btn btn-primary" href="/management/tenants/docs/openapi.yaml" target="_blank" rel="noopener noreferrer">Xem hợp đồng API</a></section>
        <section className="card"><h2>Trạng thái vận hành</h2><div className="tg-overview-grid"><div><small>Đang chạy</small><strong>{jobs.filter(j=>j.status==='running').length}</strong></div><div><small>Chờ xử lý</small><strong>{jobs.filter(j=>j.status==='queued').length}</strong></div><div><small>Chưa rõ kết quả</small><strong>{jobs.filter(j=>['unknown','resuming'].includes(j.status)).length}</strong></div><div><small>Hoàn thành</small><strong>{jobs.filter(j=>j.status==='completed').length}</strong></div></div><p className="tg-hint">Tác vụ chưa rõ kết quả không được gửi POST lại tự động; cần đối soát với upstream trước khi giải phóng quota.</p></section>
        <section className="card"><h2>Credit trong lịch sử tác vụ</h2><div className="tg-overview-grid"><div><small>Đã tính</small><strong>{totalCharged}</strong></div><div><small>Đang giữ</small><strong>{totalReserved}</strong></div></div><p className="tg-hint">Các giá trị tính từ lịch sử hiện có. Đây là credit nội bộ, không phải tiền đã thu.</p><div className="tg-overview-actions">{button('Bảng giá',()=>setSection('pricing'))}{button('Nhật ký tác vụ',()=>setSection('jobs'))}</div></section>
        <section className="card tg-span"><h2>Khách hàng gần đây</h2><div className="tg-scroll"><table><thead><tr><th>Tên khách hàng</th><th>Trạng thái</th><th>API Key</th><th>Quota tháng</th></tr></thead><tbody>{visibleUsers.slice(-8).reverse().map(u=><tr key={u.id}><td><strong>{u.name}</strong><small>{u.id}</small></td><td>{u.status==='active'?'Hoạt động':u.status==='deleted'?'Đã xóa':'Đã khóa'}</td><td>{keys.filter(k=>k.user_id===u.id&&k.status==='active').length}</td><td>{u.monthly_limit===0?'Không giới hạn':u.monthly_limit}</td></tr>)}{users.length===0&&<tr><td colSpan={4}>Chưa có khách hàng. Bắt đầu bằng việc tạo khách hàng và cấp khóa API.</td></tr>}</tbody></table></div></section>
      </div>}
      {section==='users'&&<div className="tg-two">
        <section className="card">
          <h2>Thêm người dùng</h2>
          <p>Mỗi người được cấp quyền Text / Image / Video / Voice riêng.</p>
          <form onSubmit={e=>{e.preventDefault();void perform(async()=>{await api('/v0/management/tenants/users','POST',{name,monthly_limit:quota});setName('');},'Đã tạo người dùng');}}>
            <label htmlFor="newName">Tên người dùng</label><input id="newName" className="input" value={name} onChange={e=>setName(e.target.value)} required placeholder="Ví dụ: Công ty A"/>
            <label htmlFor="quota">Quota tháng (credit)</label><input id="quota" className="input" type="number" min="0" step="1" value={quota} onChange={e=>setQuota(Number(e.target.value))}/>
            <button className="btn btn-primary" type="submit">Tạo người dùng</button>
          </form>
        </section>
        <section className="card">
          <h2>Cấp API Key cho người dùng</h2>
          <p>Khóa bí mật chỉ hiển thị đúng một lần sau khi tạo.</p>
          <label htmlFor="keyUser">Chọn người dùng</label>
          <select id="keyUser" className="input" value={userId} onChange={e=>setUserId(e.target.value)}>
            <option value="">-- Chọn --</option>{users.filter(u=>u.status==='active').map(u=><option key={u.id} value={u.id}>{u.name}</option>)}
          </select>
          <label htmlFor="keyQuota">Quota riêng cho API Key (credit/tháng, bỏ trống = không giới hạn riêng)</label>
          <input id="keyQuota" className="input" type="number" min="0" value={keyQuota} onChange={e=>setKeyQuota(e.target.value)}/>
          <label htmlFor="keyRate">Yêu cầu tối đa mỗi phút</label>
          <input id="keyRate" className="input" type="number" min="1" max="10000" value={keyRate} onChange={e=>setKeyRate(Number(e.target.value))}/>
          <button className="btn btn-primary" disabled={!userId} onClick={()=>void perform(async()=>{
            const data=await api<{api_key:string}>('/v0/management/tenants/users/'+userId+'/keys','POST',{monthly_limit:keyQuota===''?null:Number(keyQuota),requests_per_minute:keyRate});
            setNewKey(data.api_key);
          },'Đã cấp API Key')}>Tạo API Key</button>
          {newKey&&<div className="tg-key"><label>Khóa mới (hãy lưu ngay)</label><code>{newKey}</code>{button('Sao chép',()=>void navigator.clipboard.writeText(newKey))}{button('Ẩn khóa',()=>setNewKey(''))}</div>}
        </section>
        <section className="card tg-span">
          <h2>Danh sách người dùng</h2>
          <div className="tg-scroll"><table><thead><tr><th>Người dùng</th><th>Quota tháng</th><th>Trạng thái</th><th>Thao tác</th></tr></thead><tbody>
            {visibleUsers.map(u=><tr key={u.id}><td><strong>{u.name}</strong><small>{u.id}</small></td><td><input className="input tg-inline-quota" aria-label={'Quota '+u.name} type="number" min="0" disabled={u.status==='deleted'} value={editQuota[u.id]??String(u.monthly_limit)} onChange={e=>setEditQuota(prev=>({...prev,[u.id]:e.target.value}))}/>{u.status!=='deleted'&&button('Lưu quota',()=>void perform(()=>api('/v0/management/tenants/users/'+u.id+'/quota','POST',{monthly_limit:Number(editQuota[u.id]??u.monthly_limit)})))}</td><td>{u.status==='active'?'Đang dùng':u.status==='deleted'?'Đã xóa':'Đã khóa'}</td><td>{u.status!=='deleted'&&<>{button(u.status==='active'?'Khóa':'Mở khóa',()=>void perform(()=>api('/v0/management/tenants/users/'+u.id+'/status','POST',{status:u.status==='active'?'disabled':'active'})))}{button('Xóa',()=>{if(window.confirm('Xóa quyền truy cập của '+u.name+'? Khóa API sẽ bị thu hồi, lịch sử và hóa đơn vẫn được lưu.'))void perform(()=>api('/v0/management/tenants/users/'+u.id,'DELETE'));})}</>}</td></tr>)}
          </tbody></table></div>
        </section>
        <section className="card tg-span">
          <h2>API Key đã cấp</h2><div className="tg-scroll"><table><thead><tr><th>Key</th><th>Người sở hữu</th><th>Đã dùng / quota</th><th>Tốc độ</th><th>Trạng thái</th><th>Thao tác</th></tr></thead><tbody>
            {keys.map(k=><tr key={k.id}><td><code>{k.prefix}••••••••</code></td><td>{users.find(u=>u.id===k.user_id)?.name}</td><td>{keyUsage.find(x=>x.key_id===k.id)?.spent_or_reserved_credits??0} / {k.monthly_limit===0?'∞':k.monthly_limit}</td><td>{k.requests_per_minute}/phút</td><td>{k.status==='active'?'Đang dùng':'Đã thu hồi'}</td><td>{k.status==='active'&&<>{button('Giới hạn/phút',()=>{const next=window.prompt('Số yêu cầu tối đa mỗi phút (1–10000):',String(k.requests_per_minute));if(next===null)return;const value=Number(next);if(!Number.isInteger(value)||value<1||value>10000){setError('Giới hạn không hợp lệ.');return;}void perform(()=>api('/v0/management/tenants/keys/'+k.id+'/rate','POST',{requests_per_minute:value}),'Đã đổi giới hạn tốc độ');})}{button('Thu hồi',()=>{if(window.confirm('Thu hồi khóa API này? Các tác vụ còn trong hàng chờ sẽ bị hủy.'))void perform(()=>api('/v0/management/tenants/keys/'+k.id+'/revoke','POST',{}));})}</>}</td></tr>)}
          </tbody></table></div>
        </section>
      </div>}
      {section==='models'&&<div className="tg-two">
        <section className="card">
          <h2>Thêm model vào kho</h2>
          <p>Model chỉ hoạt động khi được bật, cấp quyền và adapter tenant hỗ trợ. Model video có thể cấu hình nhưng chưa thể gửi tác vụ.</p>
          <div className="tg-categories">{categories.map(cat=><button key={cat.id} className={'tg-cat '+(kind===cat.id?'tg-cat-active':'')} onClick={()=>selectKind(cat.id)}><b>{cat.icon}</b>{cat.label}</button>)}</div>
          <form onSubmit={e=>{e.preventDefault();void perform(()=>api('/v0/management/tenants/models','POST',{id:modelId,label:routeName,kind,provider,upstream_model:upstream,pool_id:pool,max_concurrent:concurrent,price_credits:price,pricing_unit:pricingUnit,max_units:maxUnits,enabled,input_mimes:inputMimes.split(',').map(s=>s.trim()).filter(Boolean)}),'Đã lưu cấu hình model');}}>
            <label htmlFor="modelId">Mã model công khai</label><input id="modelId" className="input" value={modelId} onChange={e=>setModelId(e.target.value)} required placeholder="gemini-image"/>
            <label htmlFor="routeName">Tên hiển thị</label><input id="routeName" className="input" value={routeName} onChange={e=>setRouteName(e.target.value)} required placeholder="Gemini tạo ảnh"/>
            <label htmlFor="provider">Nhà cung cấp (provider)</label><input id="provider" className="input" value={provider} onChange={e=>setProvider(e.target.value)} required/>
            <label htmlFor="upstream">Model upstream thực tế</label><input id="upstream" className="input" value={upstream} onChange={e=>setUpstream(e.target.value)} required placeholder="gpt-image-2"/>
            <div className="tg-grid2">
              <div><label htmlFor="pool">Pool hàng chờ</label><input id="pool" className="input" value={pool} onChange={e=>setPool(e.target.value)} required/></div>
              <div><label htmlFor="conc">Số tác vụ đồng thời</label><input id="conc" className="input" type="number" min="1" max="128" value={concurrent} onChange={e=>setConcurrent(Number(e.target.value))}/></div>
              <div><label htmlFor="price">Đơn giá (credit/đơn vị)</label><input id="price" className="input" type="number" min="0" value={price} onChange={e=>setPrice(Number(e.target.value))}/></div>
              <div><label htmlFor="enabled">Cho phép dùng</label><select id="enabled" className="input" value={enabled?'1':'0'} onChange={e=>setEnabled(e.target.value==='1')}><option value="0">Tắt</option><option value="1">Bật</option></select></div>
              <div><label htmlFor="pricingUnit">Đơn vị tính phí</label>
                <select id="pricingUnit" className="input" value={pricingUnit} onChange={e=>{const u=e.target.value as PricingUnit;setPricingUnit(u);setMaxUnits(u==='request'?1:u==='k_tokens'?4000:u==='image'?4:30);}}>
                  <option value="request">Mỗi lượt yêu cầu</option>
                  {kind==='text'&&<option value="k_tokens">Mỗi 1.000 token</option>}
                  {kind==='image'&&<option value="image">Mỗi ảnh</option>}
                  {kind==='video'&&<option value="video_second">Mỗi giây video</option>}
                </select>
              </div>
              <div><label htmlFor="maxUnits">Tối đa đơn vị được giữ quota</label>
                <input id="maxUnits" className="input" type="number" min="1" max="1000000" disabled={pricingUnit==='request'} value={maxUnits} onChange={e=>setMaxUnits(Number(e.target.value))}/></div>
            </div>
            <label htmlFor="mimes">MIME tham chiếu (phân cách dấu phẩy)</label><input id="mimes" className="input" value={inputMimes} onChange={e=>setInputMimes(e.target.value)} placeholder="image/png, image/jpeg, video/mp4"/>
            <button className="btn btn-primary" type="submit">Lưu model</button>
          </form>
        </section>
        <section className="card">
          <div className="tg-section-title"><h2>Model đã cấu hình</h2><select className="input" aria-label="Lọc loại model" value={modelFilter} onChange={e=>setModelFilter(e.target.value)}><option value="all">Tất cả loại</option>{categories.map(cat=><option key={cat.id} value={cat.id}>{cat.label}</option>)}</select></div>
          {visibleRoutes.map(r=><div className="tg-route" key={r.id}>
            <span className="tg-type">{r.kind.toUpperCase()}</span>
            <div><strong>{r.label}</strong><small>{r.id} · {r.provider} / {r.upstream_model}</small><small>Pool {r.pool_id} · {r.max_concurrent} luồng · {r.price_credits} credit/{r.pricing_unit} · tối đa {r.max_units}</small></div>
            <span className={r.enabled?'tg-on':'tg-off'}>{r.enabled?'Bật':'Tắt'}</span><button type="button" className="btn btn-secondary" onClick={()=>{setModelId(r.id);setRouteName(r.label);setKind(r.kind);setProvider(r.provider);setUpstream(r.upstream_model);setPool(r.pool_id);setConcurrent(r.max_concurrent);setPrice(r.price_credits);setPricingUnit(r.pricing_unit);setMaxUnits(r.max_units);setEnabled(r.enabled);setInputMimes((r.input_mimes||[]).join(', '));}}>Sửa</button>
          </div>)}
          {!routes.length&&<p>Chưa có model. Hãy cấu hình và bật model khi đã xác nhận upstream có quyền sử dụng.</p>}
        </section>
      </div>}
      {section==='grants'&&<section className="card">
        <h2>Cấp AI riêng cho từng người</h2>
        <p>Mặc định cả bốn nhóm Text / Image / Video / Voice đều có mặt, nhưng không ai được quyền dùng model trước khi được cấp.</p>
        <label htmlFor="grantUser">Người dùng</label>
        <select className="input tg-short" id="grantUser" value={userId} onChange={e=>setUserId(e.target.value)}><option value="">Chọn người dùng</option>{users.map(u=><option key={u.id} value={u.id}>{u.name}</option>)}</select>
        {categories.map(cat=><div key={cat.id} className="tg-grant-group"><h3>{cat.label}</h3>
          <label htmlFor={'default-'+cat.id}>AI mặc định cho {cat.label.toLowerCase()}</label>
          <select id={'default-'+cat.id} className="input tg-short" disabled={!userId} value={modelDefaults.find(d=>d.user_id===userId&&d.kind===cat.id)?.route_id||''} onChange={e=>void perform(()=>api('/v0/management/tenants/defaults','POST',{user_id:userId,kind:cat.id,route_id:e.target.value}),'Đã chọn AI mặc định')}>
            <option value="">Chưa chọn mặc định</option>
            {routes.filter(r=>r.kind===cat.id&&r.enabled&&granted(userId,r.id)).map(r=><option key={r.id} value={r.id}>{r.label}</option>)}
          </select>
          {routes.filter(r=>r.kind===cat.id).length===0?<p>Chưa có model {cat.label.toLowerCase()} được khai báo.</p>:routes.filter(r=>r.kind===cat.id).map(r=><div className="tg-grant-row" key={r.id}>
          <div><strong>{r.label}</strong><small>{r.id} · {r.enabled?'Đang bật':'Model đang tắt'}</small></div>
          <button className={'btn '+(granted(userId,r.id)?'btn-secondary':'btn-primary')} disabled={!userId||!r.enabled} onClick={()=>void perform(()=>api('/v0/management/tenants/grants','POST',{user_id:userId,route_id:r.id,enabled:!granted(userId,r.id)}))}>{granted(userId,r.id)?'Thu hồi quyền':'Cấp quyền'}</button>
        </div>)}</div>)}
        <div className="tg-grant-group">
          <h3>Đơn giá riêng cho người dùng đã chọn</h3>
          <p>Để trống và nhấn Lưu để dùng giá chung. Giá ở đây chỉ áp dụng cho các tác vụ mới của người dùng này.</p>
          {routes.map(r=><div className="tg-grant-row" key={'price-'+r.id}>
            <div><strong>{r.label}</strong><small>Giá chung: {r.price_credits} credit/{r.pricing_unit}</small></div>
            <div className="tg-price-edit">
              <input className="input" aria-label={'Giá riêng '+r.label} type="number" min="0"
                placeholder="Kế thừa"
                disabled={!userId}
                value={priceDrafts[userId+':'+r.id]??String(userPrices.find(p=>p.user_id===userId&&p.route_id===r.id)?.unit_price??'')}
                onChange={e=>setPriceDrafts(prev=>({...prev,[userId+':'+r.id]:e.target.value}))}/>
              <button type="button" className="btn btn-secondary" disabled={!userId}
                onClick={()=>void perform(async()=>{
                  const draft=priceDrafts[userId+':'+r.id];
                  const current=userPrices.find(p=>p.user_id===userId&&p.route_id===r.id);
                  const raw=draft??(current?String(current.unit_price):'');
                  await api('/v0/management/tenants/prices','POST',{user_id:userId,route_id:r.id,unit_price:raw===''?null:Number(raw)});
                },'Đã lưu đơn giá riêng')}>Lưu giá</button>
            </div>
          </div>)}
        </div>
      </section>}
      {section==='pricing'&&<div className="tg-two">
        <section className="card"><h2>Bảng giá chung của model</h2><p>Giá credit được thiết lập theo đơn vị: lượt yêu cầu, 1.000 token, số ảnh hoặc giây video. Giá mới chỉ áp dụng cho tác vụ mới.</p><div className="tg-scroll"><table><thead><tr><th>Model</th><th>Loại</th><th>Đơn giá</th><th>Đơn vị</th></tr></thead><tbody>{routes.map(r=><tr key={r.id}><td><strong>{r.label}</strong><small>{r.id}</small></td><td>{categories.find(c=>c.id===r.kind)?.label}</td><td>{r.price_credits}</td><td>{r.pricing_unit}</td></tr>)}{routes.length===0&&<tr><td colSpan={4}>Chưa có model. Hãy cấu hình model ở mục Danh mục AI.</td></tr>}</tbody></table></div>{button('Thiết lập giá model',()=>setSection('models'))}</section>
        <section className="card"><h2>Giá riêng theo khách hàng</h2><p>Chọn người dùng rồi điều chỉnh giá trong mục Phân quyền model. Giá kế thừa không phải giá bằng 0.</p><div className="tg-scroll"><table><thead><tr><th>Khách hàng</th><th>Model</th><th>Đơn giá riêng</th></tr></thead><tbody>{userPrices.map(p=><tr key={p.user_id+':'+p.route_id}><td>{users.find(u=>u.id===p.user_id)?.name||p.user_id}</td><td>{routes.find(r=>r.id===p.route_id)?.label||p.route_id}</td><td>{p.unit_price}</td></tr>)}{userPrices.length===0&&<tr><td colSpan={3}>Đang sử dụng giá chung cho mọi khách hàng.</td></tr>}</tbody></table></div>{button('Đi tới phân quyền và giá riêng',()=>setSection('grants'))}</section>
        <section className="card tg-span"><h2>Nhật ký credit</h2><p>Phân biệt rõ các sự kiện giữ quota, quyết toán, hoàn quota và đối soát. Không tự động chuyển credit thành khoản tiền đã thu.</p><div className="tg-scroll"><table><thead><tr><th>Ngày</th><th>Người dùng</th><th>Tác vụ</th><th>Sự kiện</th><th>Credit</th></tr></thead><tbody>{billingEvents.map(ev=><tr key={ev.id}><td>{new Date(ev.recorded_at).toLocaleString('vi-VN')}</td><td>{users.find(u=>u.id===ev.user_id)?.name||ev.user_id}</td><td><small>{ev.job_id}</small></td><td>{ev.event}</td><td>{ev.credits}</td></tr>)}{billingEvents.length===0&&<tr><td colSpan={5}>Chưa có giao dịch credit.</td></tr>}</tbody></table></div></section>
      </div>}
      {section==='jobs'&&<div className="tg-two"><section className="card tg-span"><div className="tg-section-title"><div><h2>Hàng chờ và lịch sử tác vụ</h2><p>Các tác vụ được xử lý theo giới hạn đồng thời của từng pool.</p></div><select className="input" aria-label="Lọc trạng thái tác vụ" value={jobFilter} onChange={e=>setJobFilter(e.target.value)}><option value="all">Tất cả trạng thái</option>{['queued','running','resuming','unknown','completed','failed','cancelled'].map(s=><option key={s} value={s}>{{queued:'Đang chờ',running:'Đang chạy',resuming:'Cần đối soát',unknown:'Chưa rõ kết quả',completed:'Hoàn tất',failed:'Thất bại',cancelled:'Đã hủy'}[s]}</option>)}</select></div><div className="tg-scroll"><table><thead><tr><th>ID tác vụ</th><th>Model</th><th>Trạng thái</th><th>Credit giữ / tính</th><th>Thời gian</th><th>Thao tác</th></tr></thead><tbody>{visibleJobs.map(j=><tr key={j.id}><td><code>{j.id.slice(0,12)}</code><small>{j.type}</small></td><td>{j.model}</td><td><span className={j.status==='completed'?'tg-on':'tg-off'}>{{queued:'Đang chờ',running:'Đang chạy',resuming:'Cần đối soát',unknown:'Chưa rõ kết quả',completed:'Hoàn tất',failed:'Thất bại',cancelled:'Đã hủy'}[j.status]||j.status}</span>{j.error&&<small title={j.error}>{j.error}</small>}</td><td>{j.reserved_credits||0} / {j.charged_credits||0}</td><td>{new Date(j.created_at).toLocaleString('vi-VN')}</td><td>{(j.status==='unknown'||j.status==='resuming')&&button('Đối soát',()=>{const action=window.prompt('Chỉ đối soát khi có bằng chứng từ upstream. Nhập release để giải phóng, hoặc settle để quyết toán:');if(action!=='release'&&action!=='settle')return;const entered=action==='settle'?window.prompt('Số đơn vị sử dụng đã xác minh:'):null;const units=action==='settle'?Number(entered):0;if(action==='settle'&&(!Number.isInteger(units)||units<1))return;if(window.confirm('Xác nhận đã kiểm tra kết quả upstream và muốn '+action+' tác vụ này?'))void perform(()=>api('/v0/management/tenants/jobs/'+j.id+'/reconcile','POST',{action,units}),'Đã đối soát tác vụ');})}</td></tr>)}{visibleJobs.length===0&&<tr><td colSpan={6}>Không có tác vụ phù hợp.</td></tr>}</tbody></table></div></section></div>}
      {section==='docs'&&<div className="tg-two"><section className="card"><h2>Tài liệu API dành cho khách hàng</h2><p>Mỗi khách hàng dùng API Key của riêng mình. Không gửi Management Key hoặc cookie provider cho khách hàng.</p><div className="tg-doc-links"><a href="/management/tenants/docs/openapi.yaml" target="_blank" rel="noopener noreferrer">OpenAPI YAML</a><a href="/management/tenants/docs/plugin.md" target="_blank" rel="noopener noreferrer">Hướng dẫn plugin</a></div><h3>Đường dẫn API</h3><code className="tg-endpoint">GET /v1/tenant/models</code><code className="tg-endpoint">POST /v1/tenant/models/:model/:kind/:action</code><code className="tg-endpoint">POST /v1/tenant/default/:kind/:action</code><code className="tg-endpoint">POST /v1/tenant/media</code><code className="tg-endpoint">GET /v1/tenant/jobs/:job</code><code className="tg-endpoint">GET /v1/tenant/media/:media</code><h3>Xác thực</h3><pre className="tg-code">Authorization: Bearer agw_...{'\n'}Idempotency-Key: unique-request-id</pre></section><section className="card"><h2>Hướng dẫn cho AI viết plugin</h2><p>Mô tả engine, provider, model, action, MIME, vai trò tệp tham chiếu, giới hạn concurrency và cách polling tác vụ.</p><div className="tg-doc-links"><a href="/management/tenants/docs/plugin-contract.md" target="_blank" rel="noopener noreferrer">Đặc tả plugin</a><a href="/management/tenants/docs/plugin-manifest.schema.json" target="_blank" rel="noopener noreferrer">JSON Schema</a><a href="/management/tenants/docs/example-plugin-manifest.json" target="_blank" rel="noopener noreferrer">Manifest mẫu</a></div><h3>Khả năng hiện tại</h3><p>Text và tạo ảnh có adapter CLI. Video qua model xAI HTTP và chỉnh ảnh qua model được CLI xác minh đã có adapter tenant. Ảnh tham chiếu được tải lên trước và kiểm tra quyền theo API Key; audio và PDF vẫn chưa có adapter.</p><h3>Vòng đời tác vụ</h3><p>queued → running → completed / failed / unknown. Kết quả chưa rõ phải được kiểm chứng trước khi đối soát hoặc thực hiện yêu cầu mới.</p></section></div>}
      {section==='plugins'&&<div className="tg-two">
        <section className="card">
          <h2>Đăng ký manifest plugin</h2>
          <p>Nhận JSON theo hợp đồng v0.1. Không tự tải hoặc chạy mã do AI bên ngoài tạo ra. Model mới sẽ <strong>tắt mặc định</strong>, chỉ có quyền mở sau kiểm duyệt.</p>
          <div className="tg-doc-links">
            <a href="/management/tenants/docs/plugin-contract.md" target="_blank" rel="noopener noreferrer">Đặc tả cho AI</a>
            <a href="/management/tenants/docs/plugin-manifest.schema.json" target="_blank" rel="noopener noreferrer">JSON Schema</a>
            <a href="/management/tenants/docs/example-plugin-manifest.json" target="_blank" rel="noopener noreferrer">Manifest mẫu</a>
          </div>
          <form onSubmit={e=>{
            e.preventDefault();
            void perform(async()=>{
              const payload=JSON.parse(manifestText);
              await api('/v0/management/tenants/plugins','POST',payload);
              setManifestText('');
            },'Đã đăng ký plugin dưới dạng metadata — chưa bật thực thi');
          }}>
            <label htmlFor="pluginManifest">Nội dung manifest JSON</label>
            <textarea id="pluginManifest" className="input tg-manifest" rows={13} spellCheck={false}
              value={manifestText} onChange={e=>setManifestText(e.target.value)}
              placeholder='{"manifest_version":"0.1","id":"my-provider", ...}' required/>
            <button className="btn btn-primary" type="submit">Kiểm tra và đăng ký</button>
          </form>
        </section>
        <section className="card">
          <h2>Các plugin đã đăng ký</h2>
          <p>Phê duyệt chỉ áp dụng với cấu hình sử dụng engine CLIProxyAPI. Plugin custom HTTP hoặc local cần executor riêng được kiểm toán trước.</p>
          {plugins.length===0&&<p>Chưa có plugin. Bạn có thể đưa tài liệu hợp đồng cho AI khác tạo manifest.</p>}
          {plugins.map(plugin=><div className="tg-plugin" key={plugin.id}>
            <div className="tg-plugin-head">
              <strong>{plugin.id}</strong>
              <span className={plugin.status==='approved'?'tg-on':'tg-off'}>{plugin.status==='approved'?'Đã phê duyệt':plugin.status==='disabled'?'Đã vô hiệu hóa':'Chờ duyệt'}</span>
            </div>
            <small>v{plugin.version} · {plugin.manifest.engine} · {plugin.manifest.provider}</small>
            <div className="tg-plugin-models">{plugin.manifest.models.map(model=>
              <span className="tg-type" key={model.id}>{model.kind.toUpperCase()} · {model.id}</span>)}</div>
            <div className="tg-plugin-actions">
              {plugin.status==='registered'&&plugin.manifest.engine==='cliproxyapi'&&
                button('Phê duyệt metadata',()=>void perform(()=>api('/v0/management/tenants/plugins/'+plugin.id+'/approve','POST',{}),'Đã phê duyệt metadata'))}
              {plugin.status!=='disabled'&&button('Vô hiệu hóa',()=>void perform(()=>api('/v0/management/tenants/plugins/'+plugin.id+'/disable','POST',{}),'Đã vô hiệu hóa plugin'))}
            </div>
          </div>)}
        </section>
      </div>}
    </main>
  </div>;
}
createRoot(document.getElementById('root')!).render(<App/>);
