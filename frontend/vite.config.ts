import { defineConfig } from 'vite';
import tailwindcss from '@tailwindcss/vite';
export default defineConfig({
  plugins: [tailwindcss()],
  // Polling keeps `make dev` working when editors have used up the system's inotify watchers
  // (ENOSPC); the frontend is a handful of files, so a one-second poll is cheap.
  server: { watch: { usePolling: true, interval: 1000 } },
  build: { rollupOptions: { output: { manualChunks: { terminal: ['@xterm/xterm', '@xterm/addon-fit', '@xterm/addon-search'] } } } },
});
