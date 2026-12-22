import { describe, expect, test } from 'bun:test';
import { createElement } from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import { I18nextProvider } from 'react-i18next';
import i18n from '@/i18n';
import { museSessionTranslationKey } from '@/features/authFiles/components/museSessionState';
import { MuseBrowserSessionView } from '@/features/authFiles/components/MuseBrowserSession';

describe('Muse Video browser session in auth files', () => {
  test('shows an independently verified browser session without pretending it is a JSON credential', () => {
    const vi = i18n.cloneInstance({ lng: 'vi' });
    const html = renderToStaticMarkup(
      createElement(I18nextProvider, { i18n: vi },
        createElement(MuseBrowserSessionView, { state: 'ready', onManage: () => {} }))
    );
    expect(html).toContain('Muse Video · Phiên Chromium');
    expect(html).toContain('Đã xác minh phiên Muse. Sẵn sàng tạo video.');
    expect(html).toContain('không phải tệp xác thực JSON');
    expect(html).toContain('Quản lý đăng nhập Muse Video');
    expect(html).not.toContain('meta-d10251e89f374120.json');
    expect(html).not.toContain('Xóa');
  });

  test('unknown worker states are not presented as a successful sign-in', () => {
    expect(museSessionTranslationKey('ready')).toBe('muse_video_login.ready');
    expect(museSessionTranslationKey('session_unverified'))
      .toBe('muse_video_login.session_unverified');
    expect(museSessionTranslationKey('unexpected')).toBe('muse_video_login.unavailable');
  });
});
