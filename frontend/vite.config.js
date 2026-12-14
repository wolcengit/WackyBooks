import tailwindcss from '@tailwindcss/vite';
import { fileURLToPath } from 'node:url';
import vue from '@vitejs/plugin-vue';
import { defineConfig } from 'vite';

const backend = process.env.WACKY_FRONTEND_BACKEND || 'http://127.0.0.1:8080';

export default defineConfig({
  plugins: [vue(), tailwindcss()],
  resolve: { alias: { '@': fileURLToPath(new URL('./src', import.meta.url)) } },
  build: {
    outDir: fileURLToPath(new URL('../internal/webui/dist', import.meta.url)),
    // The Go server also serves the reader bundles from this directory.
    emptyOutDir: false,
  },
  server: {
    host: '127.0.0.1',
    proxy: {
      '/api': backend,
      '/vendor': backend,
      '/prose-reader.js': backend,
    },
  },
});
