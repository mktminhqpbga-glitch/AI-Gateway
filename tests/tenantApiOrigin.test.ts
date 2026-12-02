import { describe, expect, test } from 'bun:test';
import { resolveTenantOrigin } from '../src/features/tenant/tenantApi';

describe('CLI tenant API origin', () => {
  test('local CPAMC preview uses actual CLI port rather than SPA server', () => {
    expect(resolveTenantOrigin('http://127.0.0.1:6969', 'http://127.0.0.1:6969'))
      .toBe('http://127.0.0.1:8317');
  });
  test('correct configured backend remains unchanged', () => {
    expect(resolveTenantOrigin('http://127.0.0.1:8317', 'http://127.0.0.1:6969'))
      .toBe('http://127.0.0.1:8317');
  });
  test('remote servers are never silently rerouted to a different port', () => {
    expect(resolveTenantOrigin('https://api.example.com:6969', 'https://cpamc.example.com:6969'))
      .toBe('https://api.example.com:6969');
  });
});

describe('tenant API error responses', () => {
  test('keeps both plain-string and structured backend explanations', async () => {
    const { tenantRequest } = await import('../src/features/tenant/tenantApi');
    const { useAuthStore } = await import('../src/stores/useAuthStore');
    const originalFetch = globalThis.fetch;
    const originalStorage = Object.getOwnPropertyDescriptor(globalThis, 'localStorage');
    Object.defineProperty(globalThis, 'localStorage', { configurable: true, value: {
      getItem: () => null, setItem: () => {}, removeItem: () => {},
    } });
    const originalWindow = Object.getOwnPropertyDescriptor(globalThis, 'window');
    const originalState = useAuthStore.getState();
    Object.defineProperty(globalThis, 'window', {
      configurable: true,
      value: { location: { origin: 'http://localhost:8317' } },
    });
    useAuthStore.setState({ managementKey: 'test-management-key', apiBase: 'http://localhost:8317' });
    const message = 'Model này không hỗ trợ endpoint tạo ảnh hiện tại; hãy chọn model ảnh đã xác minh.';
    try {
      for (const error of [message, { message }]) {
        globalThis.fetch = (async () => Response.json({ error }, { status: 400 })) as typeof fetch;
        await expect(tenantRequest('/accounts', 'POST', {})).rejects.toThrow(message);
      }
      globalThis.fetch = (async () => Response.json({ error: null }, { status: 400 })) as typeof fetch;
      await expect(tenantRequest('/accounts', 'POST', {})).rejects.toThrow('Yêu cầu thất bại (HTTP 400).');
    } finally {
      globalThis.fetch = originalFetch;
      if (originalWindow) Object.defineProperty(globalThis, 'window', originalWindow);
      else Reflect.deleteProperty(globalThis, 'window');
      useAuthStore.setState(originalState);
      if (originalStorage) Object.defineProperty(globalThis, 'localStorage', originalStorage);
      else Reflect.deleteProperty(globalThis, 'localStorage');
    }
  });
});
