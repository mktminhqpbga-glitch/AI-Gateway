/**
 * 版本相关 API
 */

import { apiClient } from './client';

export type SourceUpdateStatus = {
  current: string;
  latest: string;
  state: 'idle' | 'building' | 'restarting' | 'failed' | 'blocked';
  branch?: string;
  reason?: 'source_unavailable' | 'non_fast_forward' | 'target_changed' | 'build_failed' | 'startup_failed';
};

export const versionApi = {
  sourceUpdate: () => apiClient.get<SourceUpdateStatus>('/server/source-update', { timeout: 4000 }),
  requestSourceUpdate: (commit: string) => apiClient.post('/server/source-update', { commit }),
  checkLatest: () => apiClient.get<Record<string, unknown>>('/server/latest-version'),
};
