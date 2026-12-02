import { afterEach, describe, expect, test } from 'bun:test';
import { copyToClipboard } from '../src/utils/clipboard';

const originalNavigator = Object.getOwnPropertyDescriptor(globalThis, 'navigator');
const originalDocument = Object.getOwnPropertyDescriptor(globalThis, 'document');

afterEach(() => {
  for (const [name, descriptor] of [['navigator', originalNavigator], ['document', originalDocument]] as const) {
    if (descriptor) Object.defineProperty(globalThis, name, descriptor);
    else Reflect.deleteProperty(globalThis, name);
  }
});

describe('clipboard fallback', () => {
  for (const mode of ['missing', 'denied'] as const) {
    test(`copies with the browser fallback when Clipboard API is ${mode}`, async () => {
      Object.defineProperty(globalThis, 'navigator', {
        configurable: true,
        value: mode === 'missing' ? {} : { clipboard: { writeText: async () => { throw new Error('NotAllowedError'); } } },
      });
      const textarea = { value: '', style: {}, setAttribute() {}, focus() {}, select() {}, setSelectionRange() {} };
      let mounted = false;
      let restored = false;
      let copied = '';
      Object.defineProperty(globalThis, 'document', {
        configurable: true,
        value: {
          body: { appendChild() { mounted = true; }, removeChild() { mounted = false; } },
          activeElement: { focus() { restored = true; } },
          createElement: () => textarea,
          execCommand(command: string) {
            expect(command).toBe('copy');
            expect(mounted).toBe(true);
            copied = textarea.value;
            return true;
          },
        },
      });
      expect(await copyToClipboard('sample-task-id')).toBe(true);
      expect(copied).toBe('sample-task-id');
      expect(mounted).toBe(false);
      expect(restored).toBe(true);
    });
  }

  test('reports failure when neither clipboard route is available', async () => {
    Object.defineProperty(globalThis, 'navigator', { configurable: true, value: {} });
    Object.defineProperty(globalThis, 'document', { configurable: true, value: undefined });
    expect(await copyToClipboard('sample-task-id')).toBe(false);
  });
});
