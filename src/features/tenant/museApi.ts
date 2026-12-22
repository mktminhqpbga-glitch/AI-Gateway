import { apiClient } from '@/services/api/client';
const endpoint = '/tenants/muse-http/accounts';
export type Account = {
  id: string;
  key_id: string;
  proxy_enabled: boolean;
  daily_limit: number;
  used: number;
  day: string;
  limit: number;
  paused: boolean;
  running?: boolean;
};
export const museApi = {
  async list(signal: AbortSignal) {
    return (await apiClient.get<{ data: Account[] }>(endpoint, { signal })).data;
  },
  async change(row: Account, signal: AbortSignal) {
    await apiClient.put(
      endpoint + '/' + encodeURIComponent(row.id),
      { limit: row.limit, paused: row.paused },
      { signal }
    );
  },
};

// Never put file contents into React state, local storage or exception details.
export async function importMuseFile(
  origin: string,
  key: string,
  customerKeyID: string,
  file: File,
  signal: AbortSignal
): Promise<number> {
  const base = new URL(origin);
  if (
    base.origin !== window.location.origin ||
    !['127.0.0.1', 'localhost', '[::1]'].includes(base.hostname) ||
    !/^[a-f0-9]{32}$/.test(customerKeyID) ||
    !key ||
    !file.size ||
    file.size > 4 * 1024 * 1024
  )
    throw Error('local');
  const result = await fetch(
    base.origin + '/v8/management' + endpoint + '/import/' + customerKeyID,
    {
      method: 'POST',
      headers: { Authorization: 'Bearer ' + key, 'Content-Type': 'application/json' },
      body: file,
      signal,
      cache: 'no-store',
      redirect: 'error',
      credentials: 'omit',
      mode: 'same-origin',
    }
  );
  if (!result.ok) throw Error(String(result.status));
  return (await result.json()).imported;
}
