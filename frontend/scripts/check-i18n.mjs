import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { parseSync } from 'vite';

const __filename = fileURLToPath(import.meta.url);
const __dirname = path.dirname(__filename);
const FRONTEND_DIR = path.resolve(__dirname, '..');
const SRC_DIR = path.join(FRONTEND_DIR, 'src');
const I18N_FILE = path.join(SRC_DIR, 'lib', 'i18n.tsx');
const I18N_EN_FILE = path.join(SRC_DIR, 'lib', 'i18n', 'en.ts');
const I18N_ZH_FILE = path.join(SRC_DIR, 'lib', 'i18n', 'zh.ts');
const I18N_FILES = new Set([I18N_FILE, I18N_EN_FILE, I18N_ZH_FILE]);

const CHECK_ATTRS = new Set(['title', 'aria-label', 'placeholder', 'alt']);
const CATALOG_UI_COPY_FIELDS = new Set(['description', 'label', 'badge', 'title']);

// Strictly technical identifiers, brands, units, or wire-format examples that do not translate.
const ALLOWED_EXACT_TEXT = new Set([
  'NoOne',
  'GitHub',
  'Claude Code',
  'Cursor',
  'Codex',
  'JSON',
  'SHA-256',
  'RTT',
  'HTTP',
  'CPU',
  'RO',
  'R/W',
  'N/A',
  'UP',
  'DOWN',
  'ms',
  'px',
  'px ·',
  'EOF',
  '/bin/sh',
  '/bin/bash',
  'cmd.exe',
  'PowerShell',
  'Tomcat',
  'Spring MVC',
  'Jetty',
  'Undertow',
  'JDK 8',
  'JDK 11',
  'JDK 17',
  'JDK 21',
  'JSP (.jsp)',
  'Base64 (.b64.txt)',
  'Class (.class)',
  'application/json',
  'blob.bin',
  'custom.probe',
  'NoOnePlugin',
  'cache_hit=',
  'POST',
  'GET',
  'PUT',
  'PATCH',
  'raw_body',
  'form_field',
  'multipart_field',
  'header',
  'cookie',
  'query',
  'template',
  'raw',
  'base64',
  'base64url',
  'hex',
  'equals',
  'prefix',
  'contains',
  'exists',
  'path',
  'Content-Type',
  'User-Agent',
  'Authorization',
  'Cookie',
  '+ User-Agent',
  '+ Authorization',
  '+ Cookie',
  'X-NoOne-Gate',
  'MCP',
  'DEV',
  '5s',
  '10s',
  '25s',
]);

// Pre-existing static data/brand registries whose module-level labels are product names or persisted data.
const MODULE_CATALOG_ALLOWLIST = new Set([
  path.join(SRC_DIR, 'components', 'database', 'dbEngines.ts'),
  path.join(SRC_DIR, 'lib', 'process', 'processTagRules.ts'),
  path.join(SRC_DIR, 'lib', 'runtimeMeta.ts'),
  path.join(SRC_DIR, 'lib', 'process', 'processSignaturesData.ts'),
  path.join(SRC_DIR, 'lib', 'tlsFingerprint.ts'),
]);

// Files where locale branching is intentional infrastructure rather than UI copy.
const LOCALE_BRANCH_ALLOWLIST = new Set([
  path.join(SRC_DIR, 'lib', 'i18n.tsx'),
  path.join(SRC_DIR, 'lib', 'i18n', 'en.ts'),
  path.join(SRC_DIR, 'lib', 'i18n', 'zh.ts'),
  path.join(SRC_DIR, 'lib', 'locale.ts'),
  path.join(SRC_DIR, 'lib', 'time.ts'),
  path.join(SRC_DIR, 'lib', 'traffic', 'trafficProfile.ts'),
  path.join(SRC_DIR, 'lib', 'errors.ts'),
  path.join(SRC_DIR, 'components', 'LocaleSwitcher.tsx'),
]);

function walkSourceFiles(dir, out = []) {
  for (const entry of fs.readdirSync(dir, { withFileTypes: true })) {
    const full = path.join(dir, entry.name);
    if (entry.isDirectory()) {
      walkSourceFiles(full, out);
    } else if (full.endsWith('.ts') || full.endsWith('.tsx')) {
      out.push(full);
    }
  }
  return out;
}

function relPath(absPath) {
  return path.relative(FRONTEND_DIR, absPath).split(path.sep).join('/');
}

function computeLineStarts(code) {
  const starts = [0];
  for (let i = 0; i < code.length; i++) {
    if (code.charCodeAt(i) === 10) {
      starts.push(i + 1);
    }
  }
  return starts;
}

function getLine(lineStarts, node) {
  const pos = node.start ?? 0;
  let lo = 0;
  let hi = lineStarts.length - 1;
  while (lo <= hi) {
    const mid = (lo + hi) >> 1;
    if (lineStarts[mid] <= pos) {
      lo = mid + 1;
    } else {
      hi = mid - 1;
    }
  }
  return hi + 1;
}

function getText(code, node) {
  return code.slice(node.start, node.end);
}

function parseSource(filePath, code) {
  const result = parseSync(filePath, code);
  if (result.errors.length > 0) {
    throw new Error(`Failed to parse ${relPath(filePath)}: ${result.errors[0].message}`);
  }
  return result.program;
}

function forEachChild(node, cb) {
  if (!node || typeof node !== 'object') return;
  for (const value of Object.values(node)) {
    if (!value || typeof value !== 'object') continue;
    if (Array.isArray(value)) {
      for (const item of value) {
        if (item && typeof item === 'object' && typeof item.type === 'string') {
          cb(item);
        }
      }
    } else if (typeof value.type === 'string') {
      cb(value);
    }
  }
}

function getStaticStringValue(node) {
  if (!node) return null;
  if (node.type === 'Literal' && typeof node.value === 'string') {
    return node.value;
  }
  if (node.type === 'TemplateLiteral' && node.expressions.length === 0) {
    return node.quasis[0]?.value?.cooked ?? '';
  }
  return null;
}

export function extractTemplateParams(str) {
  // Remove literal double-brace placeholders like {{payload}} before extracting single-brace params.
  const withoutDouble = str.replace(/\{\{[^{}]*\}\}/g, '');
  const set = new Set();
  for (const m of withoutDouble.matchAll(/\{(\w+)\}/g)) {
    set.add(m[1]);
  }
  return [...set].sort((a, b) => a.localeCompare(b));
}

function extractPlaceholders(str) {
  return new Set(extractTemplateParams(str));
}

function isTechnicalLiteral(raw) {
  const s = raw.trim();
  if (!s) return true;
  if (ALLOWED_EXACT_TEXT.has(s)) return true;
  // Pure symbols, numbers, units, or single-letter tokens
  if (!/[A-Za-z]{2,}/.test(s)) return true;
  // CLI command, file path, URL, PEM block, JSON literal, or code placeholder
  if (
    s.startsWith('./') ||
    s.startsWith('/') ||
    s.startsWith('http://') ||
    s.startsWith('https://')
  ) {
    return true;
  }
  if (s.startsWith('-----BEGIN ') || (s.startsWith('{') && s.endsWith('}'))) {
    return true;
  }
  // Template with only technical prefixes such as "MCP ${...}" or "DEV ${...}"
  if (/^(?:MCP|DEV|HTTP|SHA-256)\s+\$\{\.\.\.\}$/.test(s)) {
    return true;
  }
  // Single technical identifier with dots/underscores/slashes (e.g. "raw_body", "custom.probe", "v1.0.0")
  if (/^[a-z0-9_./:-]+$/i.test(s) && !/^[A-Z][a-z]{2,}$/.test(s)) {
    // Disallow single capitalized English words like "Default", "Reset", "None", "Empty", "Page", "Field", "Copy"
    if (
      /^[a-z]{3,}$/.test(s) &&
      ![
        'raw',
        'hex',
        'base64',
        'base64url',
        'header',
        'cookie',
        'query',
        'path',
        'template',
        'equals',
        'prefix',
        'contains',
        'exists',
      ].includes(s)
    ) {
      return false;
    }
    return true;
  }
  return false;
}

function parseCatalog(errors) {
  const catalogs = { EN_MESSAGES: null, ZH_MESSAGES: null };

  function extractObjectEntries(objNode, name, relFile, lineStarts) {
    const map = new Map();
    for (const prop of objNode.properties) {
      if (prop.type !== 'Property') continue;
      const key = prop.computed ? null : getStaticStringValue(prop.key);
      if (key === null) {
        errors.push(`${relFile}:${getLine(lineStarts, prop)} ${name} uses non-literal key`);
        continue;
      }
      if (map.has(key)) {
        errors.push(`${relFile}:${getLine(lineStarts, prop)} duplicate key "${key}" in ${name}`);
      }
      const val = getStaticStringValue(prop.value);
      if (val !== null) {
        if (!val.trim()) {
          errors.push(
            `${relFile}:${getLine(lineStarts, prop)} empty translation for "${key}" in ${name}`
          );
        }
        map.set(key, { value: val, line: getLine(lineStarts, prop), file: relFile });
      } else {
        errors.push(
          `${relFile}:${getLine(lineStarts, prop)} non-string value for "${key}" in ${name}`
        );
      }
    }
    return map;
  }

  function unwrapObject(expr) {
    if (!expr) return null;
    if (
      expr.type === 'TSAsExpression' ||
      expr.type === 'TSSatisfiesExpression' ||
      expr.type === 'ParenthesizedExpression'
    ) {
      return unwrapObject(expr.expression);
    }
    return expr.type === 'ObjectExpression' ? expr : null;
  }

  function scanCatalogFile(filePath) {
    if (!fs.existsSync(filePath)) return;
    const code = fs.readFileSync(filePath, 'utf8');
    const lineStarts = computeLineStarts(code);
    const program = parseSource(filePath, code);
    const relFile = relPath(filePath);

    function visit(node) {
      if (node.type === 'VariableDeclarator' && node.id?.type === 'Identifier') {
        const name = node.id.name;
        if (name === 'EN_MESSAGES' || name === 'ZH_MESSAGES') {
          const obj = unwrapObject(node.init);
          if (obj) {
            catalogs[name] = extractObjectEntries(obj, name, relFile, lineStarts);
          }
        }
      }
      forEachChild(node, visit);
    }
    visit(program);
  }

  scanCatalogFile(I18N_EN_FILE);
  scanCatalogFile(I18N_ZH_FILE);
  if (!catalogs.EN_MESSAGES || !catalogs.ZH_MESSAGES) {
    scanCatalogFile(I18N_FILE);
  }

  if (!catalogs.EN_MESSAGES || !catalogs.ZH_MESSAGES) {
    errors.push(
      'src/lib/i18n/{en.ts,zh.ts}: failed to locate EN_MESSAGES and ZH_MESSAGES object literals'
    );
    return { en: new Map(), zh: new Map() };
  }

  const en = catalogs.EN_MESSAGES;
  const zh = catalogs.ZH_MESSAGES;

  for (const [key, entry] of en.entries()) {
    if (!zh.has(key)) {
      errors.push(
        `${entry.file}:${entry.line} key "${key}" exists in EN_MESSAGES but is missing from ZH_MESSAGES`
      );
      continue;
    }
    const enParams = extractPlaceholders(entry.value);
    const zhEntry = zh.get(key);
    const zhParams = extractPlaceholders(zhEntry.value);
    for (const p of enParams) {
      if (!zhParams.has(p)) {
        errors.push(
          `${zhEntry.file}:${zhEntry.line} key "${key}" in ZH_MESSAGES is missing placeholder {${p}}`
        );
      }
    }
    for (const p of zhParams) {
      if (!enParams.has(p)) {
        errors.push(
          `${zhEntry.file}:${zhEntry.line} key "${key}" in ZH_MESSAGES has extra placeholder {${p}}`
        );
      }
    }
  }

  for (const [key, entry] of zh.entries()) {
    if (!en.has(key)) {
      errors.push(
        `${entry.file}:${entry.line} key "${key}" exists in ZH_MESSAGES but is missing from EN_MESSAGES`
      );
    }
  }

  return { en, zh };
}

function checkExpressionForHardcodedText(expr, code, lineStarts, rel, contextLabel, errors) {
  if (!expr) return;
  if (expr.type === 'CallExpression') {
    const callee = getText(code, expr.callee);
    if (callee === 't' || callee.endsWith('.t') || callee === 'formatErrorHint') {
      return;
    }
  }
  if (expr.type === 'BinaryExpression') {
    // Only inspect the value side of logical expressions (cond && "text") or comparison branches not inside condition
    if (
      expr.operator === '===' ||
      expr.operator === '!==' ||
      expr.operator === '==' ||
      expr.operator === '!='
    ) {
      return;
    }
  }
  if (expr.type === 'ConditionalExpression') {
    // Skip condition, inspect both rendered branches.
    checkExpressionForHardcodedText(expr.consequent, code, lineStarts, rel, contextLabel, errors);
    checkExpressionForHardcodedText(expr.alternate, code, lineStarts, rel, contextLabel, errors);
    return;
  }
  const staticStr = getStaticStringValue(expr);
  if (staticStr !== null) {
    if (!isTechnicalLiteral(staticStr)) {
      errors.push(
        `${rel}:${getLine(lineStarts, expr)} hardcoded visible text in ${contextLabel}: ${JSON.stringify(staticStr)}`
      );
    }
    return;
  }
  if (expr.type === 'TemplateLiteral') {
    const staticText = expr.quasis.map((q) => q.value.cooked ?? '').join(' ');
    const preview = expr.quasis
      .map((q, i) => (i > 0 ? '${...}' : '') + (q.value.cooked ?? ''))
      .join('');
    if (/[A-Za-z]{2,}/.test(staticText) && !isTechnicalLiteral(preview)) {
      errors.push(
        `${rel}:${getLine(lineStarts, expr)} hardcoded visible template in ${contextLabel}: ${JSON.stringify(preview)}`
      );
    }
    return;
  }
  forEachChild(expr, (child) =>
    checkExpressionForHardcodedText(child, code, lineStarts, rel, contextLabel, errors)
  );
}

function unwrapExpression(expr) {
  let cur = expr;
  while (
    cur &&
    (cur.type === 'TSAsExpression' ||
      cur.type === 'TSSatisfiesExpression' ||
      cur.type === 'ParenthesizedExpression')
  ) {
    cur = cur.expression;
  }
  return cur;
}

function getPropertyKeyName(prop) {
  if (!prop || prop.computed) return null;
  if (prop.key?.type === 'Identifier') return prop.key.name;
  return getStaticStringValue(prop.key);
}

function checkModuleCatalogLiteral(expr, code, lineStarts, rel, errors) {
  const unwrapped = unwrapExpression(expr);
  if (!unwrapped) return;
  if (unwrapped.type === 'ArrayExpression') {
    for (const elem of unwrapped.elements) {
      if (!elem) continue;
      if (elem.type === 'SpreadElement') {
        checkModuleCatalogLiteral(elem.argument, code, lineStarts, rel, errors);
      } else {
        checkModuleCatalogLiteral(elem, code, lineStarts, rel, errors);
      }
    }
    return;
  }
  if (unwrapped.type === 'ObjectExpression') {
    let siblingCmd = null;
    for (const prop of unwrapped.properties) {
      if (prop.type === 'Property' && getPropertyKeyName(prop) === 'cmd') {
        siblingCmd = getStaticStringValue(prop.value);
        break;
      }
    }
    for (const prop of unwrapped.properties) {
      if (prop.type === 'SpreadElement') {
        checkModuleCatalogLiteral(prop.argument, code, lineStarts, rel, errors);
        continue;
      }
      if (prop.type !== 'Property') continue;
      const keyName = getPropertyKeyName(prop);
      if (keyName && CATALOG_UI_COPY_FIELDS.has(keyName)) {
        if (keyName === 'label' && siblingCmd !== null) {
          const labelVal = getStaticStringValue(prop.value);
          if (labelVal !== null && siblingCmd.includes(labelVal)) {
            continue;
          }
        }
        checkExpressionForHardcodedText(
          prop.value,
          code,
          lineStarts,
          rel,
          `module catalog property "${keyName}"`,
          errors
        );
      } else {
        checkModuleCatalogLiteral(prop.value, code, lineStarts, rel, errors);
      }
    }
  }
}

export function checkSourceCode(filePath, code, catalogKeys, errors) {
  const rel = relPath(filePath);
  const lineStarts = computeLineStarts(code);
  const program = parseSource(filePath, code);
  const isUiPrimitive =
    rel.startsWith('src/components/ui/') &&
    rel !== 'src/components/ui/sidebar.tsx' &&
    rel !== 'src/components/ui/spinner.tsx';
  const isTestFile = rel.endsWith('.test.ts') || rel.endsWith('.test.tsx');

  if (
    !I18N_FILES.has(filePath) &&
    !isUiPrimitive &&
    !isTestFile &&
    !LOCALE_BRANCH_ALLOWLIST.has(filePath) &&
    !MODULE_CATALOG_ALLOWLIST.has(filePath)
  ) {
    // 6. Disallow untranslated UI copy fields in module-level array/object literals
    for (const stmt of program.body ?? []) {
      const decl =
        stmt.type === 'ExportNamedDeclaration' && stmt.declaration?.type === 'VariableDeclaration'
          ? stmt.declaration
          : stmt.type === 'VariableDeclaration'
            ? stmt
            : null;
      if (!decl) continue;
      for (const declarator of decl.declarations ?? []) {
        if (declarator.init) {
          checkModuleCatalogLiteral(declarator.init, code, lineStarts, rel, errors);
        }
      }
    }
  }

  function visit(node) {
    // 1. Validate t('...') keys exist in catalog
    if (node.type === 'CallExpression') {
      const callee = getText(code, node.callee);
      if ((callee === 't' || callee.endsWith('.t')) && node.arguments.length >= 1) {
        const arg0 = node.arguments[0];
        const key = getStaticStringValue(arg0);
        if (key !== null) {
          if (!catalogKeys.has(key)) {
            errors.push(`${rel}:${getLine(lineStarts, arg0)} unknown i18n key "${key}"`);
          }
        }
      }

      // 2. Disallow hardcoded visible strings in pushToast(...)
      if (callee === 'pushToast' && node.arguments.length >= 1) {
        checkExpressionForHardcodedText(
          node.arguments[0],
          code,
          lineStarts,
          rel,
          'pushToast()',
          errors
        );
      }
    }

    // 3. Disallow inline locale === 'zh' / isZh copy branching outside allowlist
    if (!LOCALE_BRANCH_ALLOWLIST.has(filePath)) {
      if (
        node.type === 'VariableDeclarator' &&
        node.id?.type === 'Identifier' &&
        node.id.name === 'isZh'
      ) {
        errors.push(
          `${rel}:${getLine(lineStarts, node)} inline "isZh" branching is forbidden; move localized copy into src/lib/i18n.tsx`
        );
      }
      if (node.type === 'ConditionalExpression') {
        const condText = getText(code, node.test);
        if (/\blocale\s*===?\s*['"](?:zh|en)['"]/.test(condText) || /\bisZh\b/.test(condText)) {
          errors.push(
            `${rel}:${getLine(lineStarts, node)} inline locale ternary is forbidden; use t(...) from src/lib/i18n.tsx`
          );
        }
      }
    }

    if (!I18N_FILES.has(filePath) && !isUiPrimitive) {
      // 4. Disallow hardcoded visible text in JSX text nodes
      if (node.type === 'JSXText') {
        const txt = getText(code, node).replace(/\s+/g, ' ').trim();
        if (txt && !isTechnicalLiteral(txt)) {
          errors.push(
            `${rel}:${getLine(lineStarts, node)} hardcoded JSX text: ${JSON.stringify(txt)}`
          );
        }
      }

      // 5. Disallow hardcoded visible text in title / aria-label / placeholder / alt attributes
      if (node.type === 'JSXAttribute') {
        const attrName = getText(code, node.name);
        if (CHECK_ATTRS.has(attrName) && node.value) {
          if (node.value.type === 'Literal' && typeof node.value.value === 'string') {
            if (!isTechnicalLiteral(node.value.value)) {
              errors.push(
                `${rel}:${getLine(lineStarts, node)} hardcoded attribute ${attrName}=${JSON.stringify(node.value.value)}`
              );
            }
          } else if (
            node.value.type === 'JSXExpressionContainer' &&
            node.value.expression &&
            node.value.expression.type !== 'JSXEmptyExpression'
          ) {
            checkExpressionForHardcodedText(
              node.value.expression,
              code,
              lineStarts,
              rel,
              `attribute ${attrName}`,
              errors
            );
          }
        }
      }
    }

    forEachChild(node, visit);
  }

  visit(program);
}

function checkFile(filePath, catalogKeys, errors) {
  const code = fs.readFileSync(filePath, 'utf8');
  checkSourceCode(filePath, code, catalogKeys, errors);
}

function parseCliFilesArg(argv) {
  const idx = argv.indexOf('--files');
  if (idx < 0) return null;
  const rawFiles = [];
  for (let i = idx + 1; i < argv.length; i++) {
    if (argv[i].startsWith('--')) break;
    if (argv[i].trim()) {
      rawFiles.push(argv[i].trim());
    }
  }
  return rawFiles;
}

function resolveCliFilePath(rawArg) {
  if (path.isAbsolute(rawArg)) {
    return path.normalize(rawArg);
  }
  const fromCwd = path.resolve(process.cwd(), rawArg);
  if (fs.existsSync(fromCwd)) {
    return fromCwd;
  }
  const stripped = rawArg.replace(/^frontend[\\/]/, '');
  return path.resolve(FRONTEND_DIR, stripped);
}

const isMain = process.argv[1] && path.resolve(process.argv[1]) === __filename;
if (isMain) {
  const errors = [];
  const { en } = parseCatalog(errors);

  const cliFiles = parseCliFilesArg(process.argv.slice(2));
  let targetFiles;
  let incrementalMode = false;

  if (cliFiles !== null) {
    const resolvedCliFiles = cliFiles.map(resolveCliFilePath);
    const touchesCatalog = resolvedCliFiles.some((file) => I18N_FILES.has(file));
    if (!touchesCatalog) {
      incrementalMode = true;
      const srcPrefix = SRC_DIR + path.sep;
      const uniqueSrcFiles = new Set(
        resolvedCliFiles.filter(
          (file) =>
            file.startsWith(srcPrefix) &&
            (file.endsWith('.ts') || file.endsWith('.tsx')) &&
            fs.existsSync(file)
        )
      );
      targetFiles = [...uniqueSrcFiles].sort((a, b) => a.localeCompare(b));
    }
  }

  if (!targetFiles) {
    targetFiles = walkSourceFiles(SRC_DIR).sort((a, b) => a.localeCompare(b));
  }

  for (const file of targetFiles) {
    checkFile(file, en, errors);
  }

  if (errors.length > 0) {
    console.error(`i18n check failed with ${errors.length} issue(s):`);
    for (const err of errors) {
      console.error(`  - ${err}`);
    }
    process.exit(1);
  }

  if (incrementalMode) {
    console.log(
      `i18n incremental check passed (${en.size} EN/ZH keys & placeholders verified, ${targetFiles.length} file(s) scanned).`
    );
  } else {
    console.log(
      `i18n check passed (${en.size} EN/ZH keys verified, 0 hardcoded visible text violations).`
    );
  }
}
