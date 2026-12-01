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
