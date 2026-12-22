import { test, expect } from 'bun:test';
import { runStudioBatch } from '../src/features/agent/team';

test('Muse batch tracks up to three accepted receipts in order', async () => {
  const calls: string[] = [];
  await runStudioBatch(
    ['a', 'b', 'c', 'd'],
    true,
    new AbortController().signal,
    async (row) => {
      calls.push('+' + row);
      return row;
    },
    async (id) => {
      calls.push('-' + id);
    },
    async () => {
      throw Error();
    }
  );
  expect(calls).toEqual(['+a', '+b', '+c', '-a', '-b', '-c', '+d', '-d']);
});
test('Muse stops before starting another wave on unknown and never repeats a request', async () => {
  const ids: string[] = [];
  await expect(
    runStudioBatch(
      ['a', 'b', 'c', 'd'],
      true,
      new AbortController().signal,
      async (row) => {
        ids.push(row);
        return row;
      },
      async (id) => {
        if (id === 'a') throw Error('unknown');
      },
      async () => {}
    )
  ).rejects.toThrow('unknown');
  expect(ids).toEqual(['a', 'b', 'c']);
});
test('Stop cancels only accepted receipts even when a submit is in flight', async () => {
  const ctrl = new AbortController();
  const cancelled: string[] = [];
  await expect(
    runStudioBatch(
      ['a', 'b', 'c'],
      true,
      ctrl.signal,
      async (row) => {
        if (row === 'b') ctrl.abort();
        return row;
      },
      async () => {},
      async (id) => {
        cancelled.push(id);
      }
    )
  ).rejects.toThrow();
  expect(cancelled).toEqual(['a', 'b']);
});
