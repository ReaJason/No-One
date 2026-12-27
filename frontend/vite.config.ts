import path from 'node:path';
import tailwindcss from '@tailwindcss/vite';
import { defineConfig, loadEnv } from 'vite';
import react from '@vitejs/plugin-react';

export default defineConfig(({ mode }) => {
  const env = loadEnv(mode, process.cwd(), 'NOONE_');
  return {
    plugins: [react(), tailwindcss()],
    resolve: {
      alias: {
        '@': path.resolve(import.meta.dirname, './src'),
      },
    },
    server: {
      host: '127.0.0.1',
      port: 5173,
      strictPort: true,
      proxy: {
        '/api': {
          target: env.NOONE_API_URL || 'http://127.0.0.1:18760',
          ws: true,
        },
      },
    },
    build: {
      outDir: 'dist',
      emptyOutDir: true,
      rolldownOptions: {
        output: {
          codeSplitting: {
            groups: [
              {
                name: 'react-vendor',
                test: /node_modules[\\/](?:react|react-dom|scheduler)[\\/]/,
              },
              {
                name: 'i18n-en',
                test: /src[\\/]lib[\\/]i18n[\\/]en\.ts$/,
              },
              {
                name: 'i18n-zh',
                test: /src[\\/]lib[\\/]i18n[\\/]zh\.ts$/,
              },
              {
                name: 'zh-segmenter',
                test: /node_modules[\\/]budoux[\\/]/,
              },
              {
                name: 'process-signatures',
                test: /src[\\/]lib[\\/]process[\\/]processSignaturesData\.ts$/,
              },
            ],
          },
        },
      },
    },
  };
});
