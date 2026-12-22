import { describe, expect, test } from 'bun:test';
import { createElement } from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import { I18nextProvider } from 'react-i18next';
import i18n from '@/i18n';
import { KeyPermissionPanel } from '@/features/tenant/KeyPermissionPanel';

describe('Tenant Voice category', () => {
  test('shows Voice independently of existing text, image, and video permissions', () => {
    const vi = i18n.cloneInstance({ lng: 'vi' });
    const html = renderToStaticMarkup(
      createElement(I18nextProvider, { i18n: vi },
        createElement(KeyPermissionPanel, {
          users: [],
          models: [],
          keys: [],
          onChanged: async () => {},
        }))
    );
    expect(html).toContain('Quyền theo bốn nhóm chức năng');
    for (const label of ['Văn bản', 'Hình ảnh', 'Video', 'Voice']) {
      expect(html).toContain(label);
    }
    expect(html).toContain('Tạo nhạc sẽ xuất hiện khi có provider tương thích.');
    expect(html).not.toContain('API Key đã tạo và cấp quyền thành công.');
  });
});
