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
