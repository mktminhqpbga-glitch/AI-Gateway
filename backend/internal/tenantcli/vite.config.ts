import { defineConfig } from 'vite';
import react from '@vitejs/plugin-react';
import { resolve } from 'node:path';
export default defineConfig({
 root: resolve(import.meta.dirname,'web'),
 plugins: [react()],
 base: '/management/tenants/',
 // Embedded API documentation lives in static/docs; never erase it on UI rebuild.
 build: { outDir: resolve(import.meta.dirname,'static'), emptyOutDir:false, assetsDir:'assets' },
});
