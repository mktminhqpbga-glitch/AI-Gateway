import { test, expect } from 'bun:test';
import { parseBackup, tasksFor } from '../src/features/agent/team';

test('backup allows only profile fields and preserves local version', () => {
  const member = {
    id: 'writer',
    identity: 'Mai',
    model: 'model',
    project: 'Filming',
    skills: 'text',
    soul: 'friendly',
    memory: 'blue',
    budget: 5,
  };
  const data = {
    format: 'gateway-team-v1',
    version: 99,
    knowledge: 'shared',
    members: [{ ...member, cookie: 'fixture' }],
  };
  expect(parseBackup(JSON.stringify(data), 2)).toEqual({
    version: 2,
    knowledge: 'shared',
    members: [member],
  });
  expect(() => parseBackup(JSON.stringify({ ...data, members: [member, member] }), 1)).toThrow();
  expect(() => parseBackup('{}', 1)).toThrow();
});
test('batch requires explicit selection', () => {
  expect(tasksFor(' A\r\n\n B ', true)).toEqual(['A', 'B']);
  expect(tasksFor(' A\n B ', false)).toEqual(['A\n B']);
});
