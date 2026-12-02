import { useAuthStore } from '@/stores/useAuthStore';
import { normalizeApiBase } from '@/utils/connection';

/** Native tenant API lives under /v0, unlike the CPAMC management API under /v8. */
export const TENANT_ADMIN_PREFIX = '/v0/management/tenants';

export class TenantApiError extends Error {
  constructor(message: string, public readonly status: number) {
    super(message);
    this.name = 'TenantApiError';
  }
}

/** The standalone local CPAMC preview on 6969 is not the CLI backend. */
export function resolveTenantOrigin(configuredBase: string, pageOrigin: string): string {
  const base = normalizeApiBase(configuredBase || pageOrigin);
  if (!base) return '';
  const url = new URL(base);
  const page = new URL(pageOrigin);
  const local = ['localhost', '127.0.0.1', '[::1]'];
  if (local.includes(url.hostname) && local.includes(page.hostname) &&
      url.port === '6969' && page.port === '6969') {
    url.port = '8317';
    return url.origin;
  }
  return url.origin;
}

function apiOrigin(): string {
  const base = resolveTenantOrigin(useAuthStore.getState().apiBase, window.location.origin);
  if (!base) throw new TenantApiError('Chưa có địa chỉ CLIProxyAPI. Hãy đăng nhập lại.', 0);
  return base;
}

export async function tenantRequest<T>(path: string, method = 'GET', data?: unknown): Promise<T> {
  const { managementKey } = useAuthStore.getState();
  if (!managementKey) throw new TenantApiError('Thiếu Management Key. Hãy đăng nhập lại.', 401);
  if (!path.startsWith('/') || path.startsWith('//')) throw new Error('Đường dẫn không hợp lệ');
  const endpoint = `${apiOrigin()}${TENANT_ADMIN_PREFIX}${path}`;
  const response = await fetch(endpoint, {
    method,
    cache: 'no-store',
    headers: {
      Authorization: `Bearer ${managementKey}`,
      ...(data === undefined ? {} : { 'Content-Type': 'application/json' }),
    },
    body: data === undefined ? undefined : JSON.stringify(data),
  });
  const contentType = response.headers.get('content-type') || '';
  const payload: unknown = contentType.includes('application/json') ? await response.json() : null;
  if (!response.ok) {
    const rawError = payload && typeof payload === 'object' && 'error' in payload
      ? payload.error
      : undefined;
    const error = typeof rawError === 'string'
      ? rawError
      : rawError && typeof rawError === 'object' && 'message' in rawError &&
          typeof rawError.message === 'string'
        ? rawError.message
        : undefined;
    const explanation = response.status === 404
      ? `Không tìm thấy tuyến quản trị đa khách hàng (HTTP 404): ${endpoint}. Hãy kiểm tra cổng và phiên bản CLI.`
      : response.status === 401 || response.status === 403
        ? 'Management Key không có quyền truy cập. Hãy đăng nhập lại hoặc kiểm tra khóa quản trị.'
        : error || `Yêu cầu thất bại (HTTP ${response.status}).`;
    throw new TenantApiError(explanation, response.status);
  }
  if (!contentType.includes('application/json')) throw new TenantApiError(`Máy chủ trả ${contentType || 'nội dung không xác định'} thay vì JSON tại ${endpoint}. Kiểm tra cấu hình proxy và CLI backend.`, 502);
  return payload as T;
}

export async function tenantMediaBlob(jobID: string, mediaID: string): Promise<Blob> {
  const { managementKey } = useAuthStore.getState();
  if (!managementKey) throw new TenantApiError('Thiếu Management Key. Hãy đăng nhập lại.', 401);
  const endpoint = `${apiOrigin()}${TENANT_ADMIN_PREFIX}/jobs/${encodeURIComponent(jobID)}/media/${encodeURIComponent(mediaID)}`;
  const response = await fetch(endpoint, { cache: 'no-store', headers: { Authorization: `Bearer ${managementKey}` } });
  if (!response.ok) throw new TenantApiError(`Không tải được tệp (HTTP ${response.status}).`, response.status);
  return response.blob();
}
