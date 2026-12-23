import { fontNotices } from '../../../../fontNotices.ts';
import { fileURLToPath } from 'node:url';
import react from '@vitejs/plugin-react';
import { defineConfig } from 'vite';

export default defineConfig({
  root: fileURLToPath(new URL('.', import.meta.url)),
  base: '/management/tenants/',
  plugins: [react(), fontNotices()],
  build: {
    outDir: '../static',
    // Keep the OpenAPI and plugin documentation embedded alongside the UI.
    emptyOutDir: false,
    rolldownOptions: {
      output: {
        entryFileNames: 'assets/index-tenant.js',
        assetFileNames: 'assets/index-tenant[extname]',
      },
    },
  },
});
