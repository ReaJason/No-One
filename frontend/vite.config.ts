import path from 'node:path';
import tailwindcss from '@tailwindcss/vite';
import { defineConfig, loadEnv, type Plugin } from 'vite';
import react from '@vitejs/plugin-react';

const MAX_JS_CHUNK_BYTES = 500 * 1024;
const STRICT_JS_CHUNK_BUDGET_BYTES = 500_000;
const FORBIDDEN_BOOT_PRELOAD_PREFIXES = ['i18n-en-', 'i18n-zh-', 'zh-segmenter-'];

function extractBootJsAssets(indexHtml: string): string[] {
  const matches = [...indexHtml.matchAll(/(?:href|src)="(?:\/|\.?\/)?assets\/([^"]+\.js)"/g)].map(
    (match) => match[1]
  );
  return [...new Set(matches)];
}

function enforceJsChunkBudget(maxBytes: number = MAX_JS_CHUNK_BYTES): Plugin {
  const effectiveBudget = Math.min(maxBytes, STRICT_JS_CHUNK_BUDGET_BYTES);
  return {
    name: 'noone-js-chunk-budget',
    enforce: 'post',
    generateBundle: {
      order: 'post',
      handler(_options, bundle) {
        const oversized: string[] = [];
        for (const item of Object.values(bundle)) {
          if (item.type !== 'chunk' || !item.fileName.endsWith('.js')) continue;
          const size = Buffer.byteLength(item.code, 'utf8');
          if (size > effectiveBudget) {
            oversized.push(`${item.fileName} (${size} bytes > ${effectiveBudget} bytes)`);
          }
        }
        if (oversized.length > 0) {
          throw new Error(`JS chunk budget exceeded: ${oversized.join(', ')}`);
        }

        const htmlAsset = bundle['index.html'];
        if (!htmlAsset || htmlAsset.type !== 'asset') {
          throw new Error('Expected index.html asset in Vite bundle during generateBundle');
        }
        const indexHtml =
          typeof htmlAsset.source === 'string'
            ? htmlAsset.source
            : Buffer.from(htmlAsset.source).toString('utf8');
        const forbiddenBootAssets = extractBootJsAssets(indexHtml).filter((asset) =>
          FORBIDDEN_BOOT_PRELOAD_PREFIXES.some((prefix) => asset.startsWith(prefix))
        );
        if (forbiddenBootAssets.length > 0) {
          throw new Error(
            `Forbidden lazy chunk preloaded on boot in index.html: ${forbiddenBootAssets.join(', ')}`
          );
        }
      },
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
