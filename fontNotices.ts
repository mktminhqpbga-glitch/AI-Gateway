import { readFileSync } from 'node:fs';
import { createRequire } from 'node:module';
import { dirname, join } from 'node:path';
import type { Plugin } from 'vite';

// Ship the Fontsource copyright notices and the common OFL with both offline UIs.
export function fontNotices(): Plugin {
  const resolve = createRequire(import.meta.url).resolve;
  return {
    name: 'local-font-notices',
    transformIndexHtml(html) {
      const licenses = ['anton', 'dm-sans', 'be-vietnam-pro'].map((name) =>
        readFileSync(join(dirname(resolve(`@fontsource/${name}/package.json`)), 'LICENSE'), 'utf8')
      );
      const notices = licenses.map((text) => text.split('\n')[0]).join('\n');
      const license = licenses[0].slice(licenses[0].indexOf('\n'));
      return html.replace(
        '</body>',
        () => `<template id="font-licenses">${notices}${license}</template>\n</body>`
      );
    },
  };
}
