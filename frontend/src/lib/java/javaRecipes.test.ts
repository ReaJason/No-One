import assert from 'node:assert/strict';
import test from 'node:test';

import {
  JAVA_EXEC_RECIPES,
  LEGACY_TYPO_SCRIPTED_PLUGINS_STORAGE_KEY,
  SCRIPTED_PLUGINS_STORAGE_KEY,
  buildReflectionCallTemplate,
  clearLegacyScriptedPluginsStorage,
  createEmptyScriptPluginParamDraft,
  exportScriptedPluginsJson,
  formatRecipeDefaultParams,
  getRecipeById,
  loadScriptedPlugins,
  normalizeScriptedPluginArgsSchema,
  parseScriptedPluginsImportJson,
  pluginArgsSchemaToDrafts,
  serializeScriptPluginParamDrafts,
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

test('loads and normalizes scripted plugins from legacy storage without losing schema fields', () => {
  const storage = createMemoryStorage();
  assert.deepEqual(loadScriptedPlugins(storage), []);

  storage.setItem(
    SCRIPTED_PLUGINS_STORAGE_KEY,
    JSON.stringify([
      {
        id: 'script_env_dump_1',
        name: 'Env Dump',
        description: 'Dump filtered environment keys',
        source: 'return System.getenv(params.get("key"));',
        method: 'run',
        created_at: '2026-01-01T00:00:00.000Z',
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
      {
        id: 'script_env_dump_1',
        name: 'Duplicate Should Be Skipped',
        description: 'Duplicate',
        source: 'return "dup";',
        args_schema: [],
      },
      {
        id: '',
        name: 'Invalid Missing Id',
        source: 'return "bad";',
      },
    ])
  );

  const loaded = loadScriptedPlugins(storage);
  assert.equal(loaded.length, 1);
  assert.equal(loaded[0].id, 'script_env_dump_1');
  assert.equal(loaded[0].name, 'Env Dump');
  assert.equal(loaded[0].method, 'run');
  assert.equal(loaded[0].args_schema.length, 1);
  assert.equal(loaded[0].args_schema[0].key, 'key');
  assert.equal(loaded[0].args_schema[0].required, true);
  assert.equal(loaded[0].args_schema[0].default, 'PATH');
});

test('recovers safely from corrupted storage payloads', () => {
  const storage = createMemoryStorage();
  storage.setItem(SCRIPTED_PLUGINS_STORAGE_KEY, '{not-valid-json');
  assert.deepEqual(loadScriptedPlugins(storage), []);

  storage.setItem(SCRIPTED_PLUGINS_STORAGE_KEY, JSON.stringify({ not: 'array' }));
  assert.deepEqual(loadScriptedPlugins(storage), []);
});

test('exports scripted plugins JSON envelope that round-trips through parseScriptedPluginsImportJson', () => {
  const storage = createMemoryStorage();
  storage.setItem(
    SCRIPTED_PLUGINS_STORAGE_KEY,
    JSON.stringify([
      {
        id: 'script_one',
        name: 'Script One',
        description: 'First',
        source: 'return "1";',
        args_schema: [{ key: 'a', type: 'number', label: 'A', default: '10' }],
        created_at: '2026-01-01T00:00:00.000Z',
      },
      {
        id: 'script_two',
        name: 'Script Two',
        description: 'Second',
        source: 'return "2";',
        args_schema: [],
        created_at: '2026-01-02T00:00:00.000Z',
      },
    ])
  );

  const loaded = loadScriptedPlugins(storage);
  assert.equal(loaded.length, 2);

  const exported = exportScriptedPluginsJson(loaded);
  const envelope = JSON.parse(exported) as {
    schema_version: number;
    kind: string;
    plugins: unknown[];
  };
  assert.equal(envelope.schema_version, 1);
  assert.equal(envelope.kind, 'noone.java_scripted_plugins');
  assert.equal(envelope.plugins.length, 2);

  const parsed = parseScriptedPluginsImportJson(exported);
  assert.equal(parsed.error, undefined);
  assert.equal(parsed.plugins.length, 2);
  assert.equal(parsed.plugins.find((p) => p.id === 'script_one')?.name, 'Script One');
  assert.equal(parsed.plugins.find((p) => p.id === 'script_two')?.name, 'Script Two');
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
  assert.ok(
    objectTpl.includes(
      'ClassLoader cl = cls.getClassLoader() != null ? cls.getClassLoader() : Thread.currentThread().getContextClassLoader();'
    )
  );

  const objectMethodTpl = buildReflectionCallTemplate({
    className: 'java.util.HashMap',
    methodName: 'getOrDefault',
    params: ['java.lang.Object', 'com.example.AppValue'],
    objectHandle: 'obj_bootstrap1',
    objectPath: '$root.cache',
  });
  assert.ok(
    objectMethodTpl.includes(
      'ClassLoader cl = cls.getClassLoader() != null ? cls.getClassLoader() : Thread.currentThread().getContextClassLoader();'
    )
  );
  assert.ok(
    objectMethodTpl.includes(
      'for (Class<?> cur = cls; cur != null && m == null; cur = cur.getSuperclass())'
    )
  );
  assert.ok(
    objectMethodTpl.includes(
      'cur.getDeclaredMethod("getOrDefault", Class.forName("java.lang.Object", false, cl), Class.forName("com.example.AppValue", false, cl))'
    )
  );
  assert.ok(
    objectMethodTpl.includes(
      'if (m == null) { m = cls.getMethod("getOrDefault", Class.forName("java.lang.Object", false, cl), Class.forName("com.example.AppValue", false, cl)); }'
    )
  );
  assert.ok(objectMethodTpl.includes('m.setAccessible(true);'));

  const objectZeroArgTpl = buildReflectionCallTemplate({
    className: 'com.sun.proxy.$Proxy42',
    methodName: 'getConnection',
    params: [],
    objectHandle: 'obj_proxy1',
  });
  assert.ok(objectZeroArgTpl.includes('cur.getDeclaredMethod("getConnection")'));
  assert.ok(objectZeroArgTpl.includes('if (m == null) { m = cls.getMethod("getConnection"); }'));
  assert.ok(objectZeroArgTpl.includes('Object res = m.invoke(instance);'));
});

test('parses scripted plugins import JSON directly without merging external lists', () => {
  const envelope = JSON.stringify({
    schema_version: 1,
    plugins: [
      {
        id: 'script_alpha',
        name: 'Alpha',
        description: 'Desc',
        source: 'return params.get("mode");',
        parent_spec: { kind: 'loader', loader_id: 'webapp@1:2' },
        target_release: 11,
        args_schema: [
          {
            key: 'mode',
            type: 'select',
            label: 'Mode',
            placeholder: 'Choose mode',
            description: 'Execution mode',
            options: ['fast', 'full'],
            default: 'fast',
          },
        ],
      },
    ],
  });
  const parsedEnvelope = parseScriptedPluginsImportJson(envelope);
  assert.equal(parsedEnvelope.error, undefined);
  assert.equal(parsedEnvelope.plugins.length, 1);
  assert.equal(parsedEnvelope.plugins[0].id, 'script_alpha');
  assert.deepEqual(parsedEnvelope.plugins[0].parent_spec, {
    kind: 'loader',
    loader_id: 'webapp@1:2',
  });
  assert.equal(parsedEnvelope.plugins[0].target_release, 11);
  assert.deepEqual(parsedEnvelope.plugins[0].args_schema[0].options, [
    { value: 'fast' },
    { value: 'full' },
  ]);
  assert.equal(parsedEnvelope.plugins[0].args_schema[0].placeholder, 'Choose mode');
  assert.equal(parsedEnvelope.plugins[0].args_schema[0].description, 'Execution mode');

  const rawArray = JSON.stringify([
    { id: 'script_beta', name: 'Beta', source: 'return "b";', args_schema: [] },
    { id: 'script_beta', name: 'Beta Override', source: 'return "b2";', args_schema: [] },
  ]);
  const parsedArray = parseScriptedPluginsImportJson(rawArray);
  assert.equal(parsedArray.error, undefined);
  assert.equal(parsedArray.plugins.length, 1);
  assert.equal(parsedArray.plugins[0].name, 'Beta Override');

  assert.equal(parseScriptedPluginsImportJson('{bad').error, 'invalid_json');
  assert.equal(parseScriptedPluginsImportJson('{}').error, 'invalid_format');
  assert.equal(parseScriptedPluginsImportJson('[{"id":""}]').error, 'no_valid_plugins');
});

test('clears both primary and legacy typo scripted plugin storage keys', () => {
  const map = new Map<string, string>([
    [SCRIPTED_PLUGINS_STORAGE_KEY, '[{"id":"a"}]'],
    [LEGACY_TYPO_SCRIPTED_PLUGINS_STORAGE_KEY, '[{"id":"b"}]'],
  ]);
  const storage: StorageLike = {
    getItem: (key) => map.get(key) ?? null,
    setItem: (key, val) => {
      map.set(key, val);
    },
    removeItem: (key) => {
      map.delete(key);
    },
  };
  clearLegacyScriptedPluginsStorage(storage);
  assert.equal(storage.getItem(SCRIPTED_PLUGINS_STORAGE_KEY), null);
  assert.equal(storage.getItem(LEGACY_TYPO_SCRIPTED_PLUGINS_STORAGE_KEY), null);
});

test('creates empty param draft and serializes drafts with exact filtering, trimming, and option rules', () => {
  assert.deepEqual(createEmptyScriptPluginParamDraft(), {
    key: '',
    label: '',
    type: 'string',
    defaultValue: '',
    options: '',
    required: false,
  });

  const serialized = serializeScriptPluginParamDrafts([
    {
      key: '   ',
      label: 'Ignored',
      type: 'string',
      defaultValue: 'x',
      options: 'a, b',
      required: true,
    },
    {
      key: '  host  ',
      label: '   ',
      type: 'string',
      defaultValue: '  localhost  ',
      options: 'ignored, because, string',
      placeholder: '  enter host  ',
      description: '  target hostname  ',
      required: false,
    },
    {
      key: 'mode',
      label: '  Execution Mode  ',
      type: 'select',
      defaultValue: '  ',
      options: ' fast , , full,  deep  , ',
      placeholder: '   ',
      description: '',
      required: true,
    },
    {
      key: 'emptySelect',
      label: 'Empty Select',
      type: 'select',
      defaultValue: '',
      options: ' , , ',
      required: false,
    },
  ]);

  assert.deepEqual(serialized, [
    {
      key: 'host',
      label: 'host',
      type: 'string',
      default: 'localhost',
      placeholder: 'enter host',
      description: 'target hostname',
    },
    {
      key: 'mode',
      label: 'Execution Mode',
      type: 'select',
      required: true,
      options: ['fast', 'full', 'deep'],
    },
    {
      key: 'emptySelect',
      label: 'Empty Select',
      type: 'select',
    },
  ]);
});

test('round-trips PluginArgDefinition schema through drafts preserving placeholder, description, and select options', () => {
  assert.deepEqual(pluginArgsSchemaToDrafts(undefined), []);
  assert.deepEqual(pluginArgsSchemaToDrafts(null), []);

  const drafts = pluginArgsSchemaToDrafts([
    {
      key: 'mode',
      type: 'select',
      label: 'Mode',
      default: 'fast',
      required: true,
      placeholder: 'Choose mode',
      description: 'Controls execution depth',
      options: [{ value: ' fast ' }, { value: '' }, { value: 'full', label: 'Full' }],
    },
    {
      key: 'limit',
      type: 'number',
      label: 'Limit',
    },
  ]);

  assert.deepEqual(drafts, [
    {
      key: 'mode',
      label: 'Mode',
      type: 'select',
      defaultValue: 'fast',
      options: 'fast, full',
      placeholder: 'Choose mode',
      description: 'Controls execution depth',
      required: true,
    },
    {
      key: 'limit',
      label: 'Limit',
      type: 'number',
      defaultValue: '',
      options: '',
      placeholder: undefined,
      description: undefined,
      required: false,
    },
  ]);

  assert.deepEqual(serializeScriptPluginParamDrafts(drafts), [
    {
      key: 'mode',
      label: 'Mode',
      type: 'select',
      default: 'fast',
      required: true,
      placeholder: 'Choose mode',
      description: 'Controls execution depth',
      options: ['fast', 'full'],
    },
    {
      key: 'limit',
      label: 'Limit',
      type: 'number',
    },
  ]);
});
