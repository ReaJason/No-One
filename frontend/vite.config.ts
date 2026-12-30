import path from 'node:path';
import tailwindcss from '@tailwindcss/vite';
import { defineConfig, loadEnv, type Plugin } from 'vite';
import react from '@vitejs/plugin-react';

const MAX_JS_CHUNK_BYTES = 500 * 1024;

function enforceJsChunkBudget(maxBytes: number = MAX_JS_CHUNK_BYTES): Plugin {
  return {
    name: 'noone-js-chunk-budget',
    generateBundle(_options, bundle) {
      const oversized: string[] = [];
      for (const item of Object.values(bundle)) {
        if (item.type !== 'chunk' || !item.fileName.endsWith('.js')) continue;
        const size = Buffer.byteLength(item.code, 'utf8');
        if (size > maxBytes) {
          oversized.push(`${item.fileName} (${size} bytes > ${maxBytes} bytes)`);
        }
      }
      if (oversized.length > 0) {
        throw new Error(`JS chunk budget exceeded: ${oversized.join(', ')}`);
      }
    },
  };
}

export default defineConfig(({ mode }) => {
  const env = loadEnv(mode, process.cwd(), 'NOONE_');
  return {
    plugins: [react(), tailwindcss(), enforceJsChunkBudget()],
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
