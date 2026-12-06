import { describe, expect, test } from 'bun:test';
import {
  applyLogPage,
  buildLogsQuery,
  emptyLogBuffer,
  shouldCatchUp,
  LOG_PAGE_SIZE,
} from '../src/features/logs/model/logBuffer';

describe('cursor log buffer', () => {
  test('preserves identical lines and stable IDs across pages', () => {
    const first = applyLogPage(emptyLogBuffer(), { lines: ['A'], nextCursor: 'one' });
    const second = applyLogPage(first, { lines: ['A'], nextCursor: 'two' }, 'one');
    expect(second.buffer).toEqual(['A', 'A']);
    expect(second.bufferStart).toBe(0);
    expect(second.nextId).toBe(2);
  });
  test('idle polls preserve the buffer for the log parser and filters', () => {
    const state = applyLogPage(emptyLogBuffer(), { lines: ['A', 'B'], nextCursor: 'one' });
    expect(applyLogPage(state, { lines: [], nextCursor: 'one' }, 'one')).toBe(state);

    const advanced = applyLogPage(state, { lines: [], nextCursor: 'two' }, 'one');
    expect(advanced.cursor).toBe('two');
    expect(advanced.buffer).toBe(state.buffer);
    expect(advanced.nextId).toBe(state.nextId);

    const reset = applyLogPage(state, { lines: [], nextCursor: 'one', cursorReset: true }, 'one');
    expect(reset.buffer).toEqual([]);
    expect(reset.nextId).toBe(state.nextId);
  });
  test('reset replaces history and advances identity', () => {
    const first = applyLogPage(emptyLogBuffer(), { lines: ['old'], nextCursor: 'one' });
    const reset = applyLogPage(
      first,
      { lines: ['new'], cursorReset: true, nextCursor: 'two' },
      'one'
    );
    expect(reset.buffer).toEqual(['new']);
    expect(reset.bufferStart).toBe(1);
  });
  test('bounds both line count and text footprint without truncating a line', () => {
    let state = applyLogPage(emptyLogBuffer(), { lines: ['a', 'bb', 'ccc'] }, undefined, 2, 100);
    expect(state.buffer).toEqual(['bb', 'ccc']);
    expect(state.bufferStart).toBe(1);
    state = applyLogPage(state, { lines: ['oversized'], nextCursor: 'next' }, 'cursor', 2, 4);
    expect(state.buffer).toEqual(['oversized']);
    expect(state.evicted).toBe(3);
    expect(state.textUnits).toBe(10);
  });
  test('missing cursor tails rather than guessing timestamps or deduplicating', () => {
    expect(buildLogsQuery()).toEqual({ limit: LOG_PAGE_SIZE });
    expect(buildLogsQuery('opaque')).toEqual({ limit: LOG_PAGE_SIZE, cursor: 'opaque' });
    const state = applyLogPage(emptyLogBuffer(), { lines: ['old'] });
    expect(applyLogPage(state, { lines: ['new'] }).buffer).toEqual(['new']);
  });
  test('only advancing full cursor pages trigger bounded catch-up', () => {
    const page = { lines: Array(LOG_PAGE_SIZE).fill('A'), nextCursor: 'next' };
    expect(shouldCatchUp(page, 'old')).toBe(true);
    expect(shouldCatchUp(page, 'next')).toBe(false);
    expect(shouldCatchUp(page)).toBe(false);
    expect(shouldCatchUp({ ...page, cursorReset: true }, 'old')).toBe(false);
    expect(shouldCatchUp({ ...page, lines: [] }, 'old')).toBe(false);
  });
});
