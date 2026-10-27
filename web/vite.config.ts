import { defineConfig } from 'vite';
import react from '@vitejs/plugin-react';
import { env } from 'node:process';

const apiProxy = env.AXIOMDAM_API_PROXY ?? 'http://localhost:8080';

export default defineConfig({
  plugins: [react()],
  server: { proxy: { '/api': apiProxy } },
  build: { sourcemap: false },
});