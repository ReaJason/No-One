import assert from 'node:assert/strict';
import path from 'node:path';
import test from 'node:test';
import { fileURLToPath } from 'node:url';

// @ts-expect-error ESM script without .d.ts
import { checkSourceCode } from '../../scripts/check-i18n.mjs';
import { EN_MESSAGES } from './i18n/en.ts';

const __filename = fileURLToPath(import.meta.url);
const __dirname = path.dirname(__filename);
const FAKE_COMPONENT = path.resolve(__dirname, '..', 'components', 'SampleGuardrailView.tsx');
const CATALOG_KEYS = new Set(Object.keys(EN_MESSAGES));

test('check-i18n rejects untranslated UI copy in module-level array and object literals', () => {
  const errors: string[] = [];
  const code = `
    const CATALOG = [
      { name: 'tool_a', description: 'List active sites', badge: 'Base' },
    ];
    export const META = {
      nested: { label: 'Admin Panel', title: 'Overview' },
    };
  `;
  checkSourceCode(FAKE_COMPONENT, code, CATALOG_KEYS, errors);

  assert.equal(errors.length, 4);
  assert.ok(errors.some((e) => e.includes('module catalog property "description"')));
  assert.ok(errors.some((e) => e.includes('module catalog property "badge"')));
  assert.ok(errors.some((e) => e.includes('module catalog property "label"')));
  assert.ok(errors.some((e) => e.includes('module catalog property "title"')));
});

test('check-i18n allows technical identifiers and empty strings in module-level catalogs', () => {
  const errors: string[] = [];
  const code = `
    const CATALOG = [
      { name: 'tool_a', description: '', badge: 'diag:read', label: 'cmd:exec' },
    ];
  `;
  checkSourceCode(FAKE_COMPONENT, code, CATALOG_KEYS, errors);
  assert.deepEqual(errors, []);
});

test('check-i18n rejects raw admin and mcp text in JSX', () => {
  const errors: string[] = [];
  const code = `
    export function Sample() {
      return (
        <div>
          <span>admin</span>
          <span>mcp</span>
        </div>
      );
    }
  `;
  checkSourceCode(FAKE_COMPONENT, code, CATALOG_KEYS, errors);

  assert.equal(errors.length, 2);
  assert.ok(errors.some((e) => e.includes('"admin"')));
  assert.ok(errors.some((e) => e.includes('"mcp"')));
});
