import { useCallback, useEffect, useMemo, useState } from 'react';
import { useAuthStore } from '@/stores/useAuthStore';
import { tenantRequest, resolveTenantOrigin } from './tenantApi';
import styles from './TenantInformationPanel.module.scss';

type Model = {id:string;provider:string};
type Capabilities = {text_generate:boolean;image_generate:boolean;image_edit:boolean;video_generate:boolean;voice_generate?:boolean;reference_upload:boolean;audio_input:boolean;document_input:boolean;note:string};

export function TenantInformationPanel({ mode, openModels }: {mode:'sources'|'docs'|'settings';openModels:()=>void}) {
 const [catalog,setCatalog]=useState<Model[]>([]);
 const [capabilities,setCapabilities]=useState<Capabilities|null>(null);
 const [error,setError]=useState('');
 const [loading,setLoading]=useState(true);
 const base=useAuthStore(s=>s.apiBase);
 const origin=resolveTenantOrigin(base,window.location.origin);
 const docsURL=`${origin}/management/tenants/docs/openapi.yaml`;
 const load=useCallback(async()=>{
  setLoading(true);setError('');
  try{
   const [c,m]=await Promise.all([tenantRequest<{data:Model[]}>('/catalog'),tenantRequest<{data:Capabilities}>('/capabilities')]);
   setCatalog(c.data||[]);setCapabilities(m.data);
  }catch(e){setError(e instanceof Error?e.message:String(e));}
  finally{setLoading(false)}
 },[]);
 useEffect(()=>{void load()},[load]);
 const providers=useMemo(()=>{
  const counts=new Map<string,number>();
  for(const model of catalog){const name=model.provider||'Chưa xác định';counts.set(name,(counts.get(name)||0)+1)}
  return [...counts.entries()].sort((a,b)=>b[1]-a[1]);
 },[catalog]);
 return <div className={styles.root}>
  <header><div><h2>{mode==='sources'?'Nguồn cung cấp AI':mode==='docs'?'Tài liệu API':'Cài đặt hệ thống Tenant'}</h2><p>Dữ liệu được đọc trực tiếp từ CLIProxyAPI chính, không chạy thêm dịch vụ.</p></div><button className="btn btn-secondary" disabled={loading} onClick={()=>void load()}>Làm mới</button></header>
  {loading&&<p role="status">Đang đọc cấu hình CLIProxyAPI…</p>}
  {error&&<p role="alert" className={styles.error}>{error}</p>}
  {!loading&&!error&&<>
   {mode==='sources'&&<section className={styles.panel}><h3>Model do CLI đang công bố</h3><p>{catalog.length} model thuộc {providers.length} nhà cung cấp trong catalog. Đây là danh sách được công bố, không phải bằng chứng provider có thể xử lý mọi loại ảnh/video.</p><div className={styles.providers}>{providers.map(([name,count])=><div key={name}><strong>{name}</strong><span>{count} model</span></div>)}</div><button className="btn btn-secondary" onClick={openModels}>Mở danh mục mô hình AI</button></section>}
   {mode==='docs'&&<><section className={styles.panel}><h3>Hợp đồng API dành cho ứng dụng bên ngoài</h3><p>Không cần website khách hàng. Quản trị viên tạo tài khoản và cấp API Key một lần; ứng dụng bên ngoài gọi các endpoint đã được cấp quyền.</p><p><a href={docsURL} target="_blank" rel="noopener noreferrer">Mở OpenAPI YAML của CLIProxyAPI</a></p><div className={styles.endpoint}><code>GET /v1/tenant/models</code><code>POST /v1/tenant/default/text/generate</code><code>POST /v1/tenant/media</code><code>POST /v1/tenant/default/image/edit</code><code>POST /v1/tenant/default/video/generate</code><code>POST /v1/tenant/default/voice/generate</code><code>GET /v1/tenant/jobs/{'{task_id}'}</code><code>GET /v1/tenant/media/{'{media_id}'}</code></div><p>Tất cả yêu cầu tạo mới nên có header Idempotency-Key riêng. Hệ thống nhận task bất đồng bộ và trả mã tác vụ để truy vấn kết quả.</p></section><section className={styles.panel}><h3>Giới hạn xác minh</h3><p>Ảnh tham chiếu được tải qua multipart field file, rồi gửi ID trong mảng references khi chỉnh ảnh hoặc tạo video. Video tenant hỗ trợ model xAI qua HTTP; các model chưa có adapter trả HTTP 501 trước khi tạo tác vụ.</p></section></>}
   {mode==='settings'&&<section className={styles.panel}><h3>Trạng thái năng lực adapter Tenant</h3>{capabilities&&<div className={styles.providers}>{[
    ['Tạo văn bản',capabilities.text_generate],['Tạo ảnh',capabilities.image_generate],['Chỉnh ảnh',capabilities.image_edit],['Tạo video',capabilities.video_generate],['Tạo giọng nói',capabilities.voice_generate === true],['Tệp tham chiếu',capabilities.reference_upload],['Âm thanh',capabilities.audio_input],['Tài liệu',capabilities.document_input],
   ].map(([label,enabled])=><div key={String(label)}><strong>{label}</strong><span>{enabled?'Có adapter cơ bản':'Chưa được xác minh'}</span></div>)}</div>}<p>{capabilities?.note}</p><p>Không có nút bật tính năng chưa được backend hỗ trợ. Thay đổi tài khoản, hạn mức và model thực hiện ở các mục quản trị tương ứng.</p></section>}
  </>}
 </div>;
}
