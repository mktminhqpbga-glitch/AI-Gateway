import { expect, test } from 'bun:test';
import { parseDirector, dependsOn, readFrames, widget } from '../src/features/agent/projects';

test('director must choose allowed staff, correct task ordering and no implicit tool calls', () => {
  const plan = parseDirector(
    JSON.stringify([
      { employee: 'mai', task: 'write', after: [], tool: 'ignore' },
      { employee: 'an', task: 'review', after: [1, 1] },
    ]),
    ['mai', 'an']
  );
  expect(plan[1].after).toEqual([plan[0].id]);
  expect(dependsOn(plan, plan[1].id, plan[0].id)).toBe(true);
  expect(dependsOn(plan, plan[0].id, plan[1].id)).toBe(false);
  expect(plan[0]).not.toHaveProperty('tool');
  for (const wrong of [
    { employee: 'mai', task: 'self', after: [1] },
    { employee: 'other', task: 'fake', after: [] },
  ]) {
    expect(() => parseDirector(JSON.stringify([wrong]), ['mai'])).toThrow();
  }
});
test('UI widgets accept bounded data and discard executable fields', () => {
  expect(widget('{"type":"options","options":["A","B"],"onclick":"ignore"}')).toEqual({
    type: 'options',
    options: ['A', 'B'],
  });
  expect(widget('{"type":"table","headers":["hi"],"rows":[["1","2"]]}')).toBeUndefined();
  expect(widget('{"type":"html","markup":"<script>bad</script>"}')).toBeUndefined();
  expect(widget('{"type":"progress","label":"x","value":101}')).toBeUndefined();
  expect(widget('{"type":"progress","label":"x","value":50}')?.type).toBe('progress');
});
test('SSE decodes separate snapshots, CRLF, fragmented UTF-8', async () => {
  const bytes = new TextEncoder().encode(
    'data: {"version":1,"name":"Thảo"}\r\n\r\ndata: {"version":2}\n\n'
  );
  const stream = new ReadableStream<Uint8Array>({
    start(c) {
      for (const b of bytes) c.enqueue(new Uint8Array([b]));
      c.close();
    },
  });
  const results: unknown[] = [];
  await readFrames(stream, (f) => results.push(f));
  expect(results).toEqual([{ version: 1, name: 'Thảo' }, { version: 2 }]);
});
