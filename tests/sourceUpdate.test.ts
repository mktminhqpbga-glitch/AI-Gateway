import { describe, expect, test } from 'bun:test';
import {
  isSourceBuildVersion,
  panelNeedsReload,
  sourceUpdateProgress,
} from '../src/services/api/version';

describe('source updates', () => {
  const commit = '88d21a8fa052f251c1c1e45d8c42be1c2e2628aa';

  test('recognizes branch builds before comparing release versions', () => {
    expect(isSourceBuildVersion('dev')).toBe(true);
    expect(isSourceBuildVersion('work-fedde77c2b1c')).toBe(true);
    expect(isSourceBuildVersion('source-88d21a8-dirty')).toBe(true);
    expect(isSourceBuildVersion('v8.2.1')).toBe(false);
    expect(isSourceBuildVersion(undefined)).toBe(false);
  });

  test('recognizes an older panel and accepts both lengths of the updated commit', () => {
    expect(panelNeedsReload('2e2029c06', commit)).toBe(true);
    expect(panelNeedsReload('88d21a8', commit)).toBe(false);
    expect(panelNeedsReload(commit, commit)).toBe(false);
    expect(panelNeedsReload('dev', commit)).toBe(false);
  });

  test('reports separate stages while an update is running', () => {
    expect(sourceUpdateProgress('queued')).toBe('system_info.source_update_queued');
    expect(sourceUpdateProgress('building')).toBe('system_info.source_updating');
    expect(sourceUpdateProgress('restarting')).toBe('system_info.source_update_restarting');
    expect(sourceUpdateProgress('idle')).toBeUndefined();
  });
});
