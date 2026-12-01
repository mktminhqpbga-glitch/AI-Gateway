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

function apiOrigin(): string {
  const base = normalizeApiBase(useAuthStore.getState().apiBase);
  if (!base) throw new TenantApiError('Chưa có địa chỉ CLIProxyAPI. Hãy đăng nhập lại.', 0);
  return base;
}

export async function tenantRequest<T>(path: string, method = 'GET', data?: unknown): Promise<T> {
  const { managementKey } = useAuthStore.getState();
  if (!managementKey) throw new TenantApiError('Thiếu Management Key. Hãy đăng nhập lại.', 401);
  if (!path.startsWith('/') || path.startsWith('//')) throw new Error('Đường dẫn không hợp lệ');
  const response = await fetch(`${apiOrigin()}${TENANT_ADMIN_PREFIX}${path}`, {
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
    const error = (payload && typeof payload === 'object' && 'error' in payload) ?
      (payload as { error?: { message?: string } }).error?.message : undefined;
    const explanation = response.status === 404
      ? 'CLIProxyAPI chưa có tuyến quản trị đa khách hàng tại /v0/management/tenants. Hãy kiểm tra phiên bản CLI đang chạy.'
      : response.status === 401 || response.status === 403
        ? 'Management Key không có quyền truy cập. Hãy đăng nhập lại hoặc kiểm tra khóa quản trị.'
        : error || `Yêu cầu thất bại (HTTP ${response.status}).`;
    throw new TenantApiError(explanation, response.status);
  }
  if (!contentType.includes('application/json')) throw new TenantApiError('Máy chủ trả dữ liệu không phải JSON. Hãy kiểm tra URL backend.', 502);
  return payload as T;
}
