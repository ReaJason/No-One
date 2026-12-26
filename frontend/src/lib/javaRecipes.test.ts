import assert from 'node:assert/strict';
import test from 'node:test';

import {
  JAVA_EXEC_RECIPES,
  SCRIPTED_PLUGINS_STORAGE_KEY,
  buildReflectionCallTemplate,
  deleteScriptedPlugin,
  exportScriptedPluginsJson,
  formatRecipeDefaultParams,
  getRecipeById,
  importScriptedPluginsJson,
  loadScriptedPlugins,
  normalizeScriptedPluginArgsSchema,
  saveScriptedPlugins,
  upsertScriptedPlugin,
  type StorageLike,
} from './javaRecipes.ts';

function createMemoryStorage(): StorageLike {
  const map = new Map<string, string>();
  return {
    getItem(key: string): string | null {
      return map.has(key) ? (map.get(key) ?? null) : null;
    },
    setItem(key: string, value: string): void {
      map.set(key, value);
    },
  };
}

test('provides all 6 practical built-in Java recipes with unique IDs and runnable source', () => {
  assert.equal(JAVA_EXEC_RECIPES.length, 6);
  const expectedIds = [
    'code_source_locator',
    'agent_detector',
    'jdbc_datasource_enum',
    'spring_env_reader',
    'classloader_webcontext_enum',
    'top_cpu_blocked_threads',
  ];
  assert.deepEqual(
    JAVA_EXEC_RECIPES.map((r) => r.id),
    expectedIds
  );

  for (const recipe of JAVA_EXEC_RECIPES) {
    assert.equal(getRecipeById(recipe.id)?.id, recipe.id);
    assert.ok(recipe.nameKey.startsWith('je.recipe_'));
    assert.ok(recipe.descKey.startsWith('je.recipe_'));
    assert.ok(recipe.source.trim().length > 80);
    assert.ok(recipe.source.includes('return '));
  }

  assert.equal(
    formatRecipeDefaultParams(getRecipeById('code_source_locator')?.defaultParams),
    'class_name=javax.servlet.http.HttpServlet'
  );
  assert.equal(formatRecipeDefaultParams(undefined), '');
});

test('persists, updates, and deletes scripted plugins in storage without losing schema fields', () => {
  const storage = createMemoryStorage();
  assert.deepEqual(loadScriptedPlugins(storage), []);

  const created = upsertScriptedPlugin(
    {
      name: 'Env Dump',
      description: 'Dump filtered environment keys',
      source: 'return System.getenv(params.get("key"));',
      method: 'run',
      args_schema: [
        {
          key: 'key',
          type: 'string',
          label: 'Env Key',
          default: 'PATH',
          required: true,
        },
        {
          key: '  ',
          type: 'string',
          label: 'Ignored Blank Key',
        },
      ],
    },
    storage
  );

  assert.ok(created.id.startsWith('script_env_dump_'));
  assert.equal(created.args_schema.length, 1);
  assert.equal(created.args_schema[0].key, 'key');
  assert.equal(created.args_schema[0].required, true);
  assert.equal(created.args_schema[0].default, 'PATH');

  const loaded = loadScriptedPlugins(storage);
  assert.equal(loaded.length, 1);
  assert.equal(loaded[0].id, created.id);
  assert.equal(loaded[0].method, 'run');

  const updated = upsertScriptedPlugin(
    {
      id: created.id,
      name: 'Env Dump v2',
      description: 'Updated description',
      source: 'return String.valueOf(System.getenv());',
      args_schema: [{ key: 'prefix', type: 'string', label: 'Prefix' }],
    },
    storage
  );
  assert.equal(updated.id, created.id);
  assert.equal(updated.created_at, created.created_at);
  assert.equal(loadScriptedPlugins(storage).length, 1);
  assert.equal(loadScriptedPlugins(storage)[0].name, 'Env Dump v2');

  const remaining = deleteScriptedPlugin(created.id, storage);
  assert.equal(remaining.length, 0);
  assert.deepEqual(loadScriptedPlugins(storage), []);
});

test('recovers safely from corrupted storage payloads', () => {
  const storage = createMemoryStorage();
  storage.setItem(SCRIPTED_PLUGINS_STORAGE_KEY, '{not-valid-json');
  assert.deepEqual(loadScriptedPlugins(storage), []);

  storage.setItem(SCRIPTED_PLUGINS_STORAGE_KEY, JSON.stringify({ not: 'array' }));
  assert.deepEqual(loadScriptedPlugins(storage), []);
});

test('exports and imports scripted plugins JSON with deduplication and validation', () => {
  const storage = createMemoryStorage();
  const p1 = upsertScriptedPlugin(
    {
      id: 'script_one',
      name: 'Script One',
      description: 'First',
      source: 'return "1";',
      args_schema: [{ key: 'a', type: 'number', label: 'A', default: '10' }],
    },
    storage
  );
  const p2 = upsertScriptedPlugin(
    {
      id: 'script_two',
      name: 'Script Two',
      description: 'Second',
      source: 'return "2";',
      args_schema: [],
    },
    storage
  );

  const exported = exportScriptedPluginsJson([p1, p2]);
  const res = importScriptedPluginsJson(exported, [
    { ...p1, name: 'Old Name' },
    {
      id: 'script_existing',
      name: 'Existing',
      description: '',
      source: 'return "0";',
      args_schema: [],
      created_at: '2026-01-01T00:00:00.000Z',
    },
  ]);

  assert.equal(res.error, undefined);
  assert.equal(res.importedCount, 2);
  assert.equal(res.plugins.length, 3);
  assert.equal(res.plugins.find((p) => p.id === 'script_one')?.name, 'Script One');

  saveScriptedPlugins(res.plugins, storage);
  assert.equal(loadScriptedPlugins(storage).length, 3);

  assert.equal(importScriptedPluginsJson('broken', []).error, 'invalid_json');
  assert.equal(importScriptedPluginsJson('{}', []).error, 'invalid_format');
  assert.equal(importScriptedPluginsJson('[{"id":""}]', []).error, 'no_valid_plugins');
});

test('normalizes scripted plugin arg definitions and deduplicates keys', () => {
  const norm = normalizeScriptedPluginArgsSchema([
    { key: 'host', type: 'string', label: 'Host', required: true },
    { key: 'host', type: 'number', label: 'Duplicate Host' },
    { key: 'verbose', type: 'boolean', label: '', default: '1' },
    { key: 'badType', type: 'unknown' as never, label: 'Fallback' },
  ]);
  assert.equal(norm.length, 3);
  assert.equal(norm[0].key, 'host');
  assert.equal(norm[0].type, 'string');
  assert.equal(norm[1].label, 'verbose');
  assert.equal(norm[2].type, 'string');
});

test('builds reflection invocation templates for static methods, instance methods, and object paths', () => {
  const staticTpl = buildReflectionCallTemplate({
    className: 'com.example.AppConfig',
    methodName: 'getSecret',
    params: ['java.lang.String', 'int'],
    modifiers: 'public static',
    loaderId: 'org.apache.catalina.loader.WebappClassLoader@1a2b:3c4d',
  });
  assert.ok(staticTpl.includes('Class.forName("com.example.AppConfig", false, cl)'));
  assert.ok(staticTpl.includes('getDeclaredMethod("getSecret"'));
  assert.ok(staticTpl.includes('int.class'));
  assert.ok(staticTpl.includes('m.invoke(null, new Object[] { null, null })'));
  assert.ok(staticTpl.includes('WebappClassLoader@1a2b:3c4d'));

  const instanceTpl = buildReflectionCallTemplate({
    className: 'com.example.Service',
    methodName: 'ping',
    params: [],
    modifiers: 'public',
  });
  assert.ok(instanceTpl.includes('cls.getDeclaredConstructor().newInstance()'));
  assert.ok(instanceTpl.includes('m.invoke(target)'));

  const objectTpl = buildReflectionCallTemplate({
    className: 'com.zaxxer.hikari.HikariDataSource',
    objectPath: '$root.dataSource',
    rootKind: 'spring_context',
    objectHandle: 'obj_a1b2c3d4',
  });
  assert.ok(objectTpl.includes('$root.dataSource'));
  assert.ok(objectTpl.includes('com.zaxxer.hikari.HikariDataSource'));
  assert.ok(objectTpl.includes('Object instance = target;'));
  assert.ok(objectTpl.includes('obj_a1b2c3d4'));
});
