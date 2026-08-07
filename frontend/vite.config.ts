import { defineConfig } from 'vite';
import react from '@vitejs/plugin-react';
import tailwindcss from '@tailwindcss/vite';

export default defineConfig({
  plugins: [react(), tailwindcss()],
  server: {
    port: 5173,
    // host:true binds 0.0.0.0 so the dev server is reachable from Windows when
    // Vite runs inside WSL, and from a phone on the same network — which matters
    // because this is a mobile-first interface and the mic needs testing there.
    host: true,
  },
  build: {
    target: 'es2022',
    sourcemap: true,
  },
});
