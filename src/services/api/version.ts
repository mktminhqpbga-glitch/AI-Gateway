/**
 * 版本相关 API
 */

import { apiClient } from './client';

export type SourceUpdateStatus = {
  current: string;
  latest: string;
  state: 'idle' | 'queued' | 'building' | 'restarting' | 'failed' | 'blocked';
  branch?: string;
  reason?:
    | 'source_unavailable'
    | 'non_fast_forward'
    | 'target_changed'
    | 'build_failed'
    | 'startup_failed';
};

export const isSourceCommit = (value?: string) => /^[a-f0-9]{40}$/.test(value ?? '');
export const isSourceBuildVersion = (value?: string | null) =>
  /^(?:dev|(?:[\w./-]+-)?[a-f0-9]{7,40}(?:-dirty)?)$/i.test(value?.trim() ?? '');

export function panelNeedsReload(version: string, commit?: string): boolean {
  return (
    /^[a-f0-9]{7,40}$/i.test(version) &&
    isSourceCommit(commit) &&
    !commit?.startsWith(version.toLowerCase())
  );
}

export function sourceUpdateProgress(state?: SourceUpdateStatus['state']) {
  switch (state) {
    case 'queued':
      return 'system_info.source_update_queued';
    case 'building':
      return 'system_info.source_updating';
    case 'restarting':
      return 'system_info.source_update_restarting';
    default:
      return undefined;
  }
}

export const versionApi = {
  sourceUpdate: () => apiClient.get<SourceUpdateStatus>('/server/source-update', { timeout: 4000 }),
  requestSourceUpdate: (commit: string) => apiClient.post('/server/source-update', { commit }),
  checkLatest: () => apiClient.get<Record<string, unknown>>('/server/latest-version'),
  async checkForUpdate(serverVersion?: string | null) {
    const source = await versionApi.sourceUpdate().catch((error: unknown) => {
      if ((error as { status?: number })?.status === 404) return null;
      throw error;
    });
    if (source) return { type: 'source', source } as const;
    if (isSourceBuildVersion(serverVersion)) return { type: 'unmanaged-source' } as const;
    return { type: 'release', release: await versionApi.checkLatest() } as const;
  },
};
