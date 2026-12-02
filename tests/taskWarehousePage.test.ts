import { describe, expect, test } from 'bun:test';
import { createElement } from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import { MemoryRouter } from 'react-router-dom';
import { createInstance } from 'i18next';
import { I18nextProvider } from 'react-i18next';
import { TaskWarehousePage } from '../src/features/tenant/TaskWarehousePage';
import vi from '../src/i18n/locales/vi.json';

describe('standalone task warehouse', () => {
  test('opens its own page directly with a customer filter', async () => {
    const language = createInstance();
    await language.init({ lng: 'vi', resources: { vi: { translation: vi } } });
    const html = renderToStaticMarkup(
      createElement(I18nextProvider, { i18n: language },
        createElement(MemoryRouter, { initialEntries: ['/tasks?user_id=customer-a'] },
          createElement(TaskWarehousePage)
        )
      )
    );
    expect(html).toContain('<h1>Kho tác vụ</h1>');
    expect(html).toContain('Lưu trữ yêu cầu, kết quả');
    expect(html).not.toContain('Khách hàng &amp; API');
  });
});
