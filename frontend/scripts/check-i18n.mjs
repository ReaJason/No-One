import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import ts from 'typescript';

const __filename = fileURLToPath(import.meta.url);
const __dirname = path.dirname(__filename);
const FRONTEND_DIR = path.resolve(__dirname, '..');
const SRC_DIR = path.join(FRONTEND_DIR, 'src');
const I18N_FILE = path.join(SRC_DIR, 'lib', 'i18n.tsx');

const CHECK_ATTRS = new Set(['title', 'aria-label', 'placeholder', 'alt']);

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
  'admin',
  'mcp',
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
  'X-NoOne-Gate',
  'MCP',
  '5s',
  '10s',
  '25s',
]);

// Files where locale branching is intentional infrastructure rather than UI copy.
const LOCALE_BRANCH_ALLOWLIST = new Set([
  path.join(SRC_DIR, 'lib', 'i18n.tsx'),
  path.join(SRC_DIR, 'lib', 'time.ts'),
  path.join(SRC_DIR, 'lib', 'trafficProfile.ts'),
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

function getLine(sf, node) {
  return sf.getLineAndCharacterOfPosition(node.getStart(sf)).line + 1;
}

function extractPlaceholders(str) {
  // Remove literal double-brace placeholders like {{payload}} before extracting single-brace params.
  const withoutDouble = str.replace(/\{\{[^{}]*\}\}/g, '');
  const set = new Set();
  for (const m of withoutDouble.matchAll(/\{(\w+)\}/g)) {
    set.add(m[1]);
  }
  return set;
}

function isTechnicalLiteral(raw) {
  const s = raw.trim();
  if (!s) return true;
  if (ALLOWED_EXACT_TEXT.has(s)) return true;
  // Pure symbols, numbers, units, or single-letter tokens
  if (!/[A-Za-z]{2,}/.test(s)) return true;
  // CLI command, file path, URL, PEM block, JSON literal, or code placeholder
  if (s.startsWith('./') || s.startsWith('/') || s.startsWith('http://') || s.startsWith('https://')) {
    return true;
  }
  if (s.startsWith('-----BEGIN ') || (s.startsWith('{') && s.endsWith('}'))) {
    return true;
  }
  // Template with only technical prefixes such as "MCP ${...}"
  if (/^(?:MCP|HTTP|SHA-256)\s+\$\{\.\.\.\}$/.test(s)) {
    return true;
  }
  // Single technical identifier with dots/underscores/slashes (e.g. "raw_body", "custom.probe", "v1.0.0")
  if (/^[a-z0-9_./:-]+$/i.test(s) && !/^[A-Z][a-z]{2,}$/.test(s)) {
    // Disallow single capitalized English words like "Default", "Reset", "None", "Empty", "Page", "Field", "Copy"
    if (/^[a-z]{3,}$/.test(s) && !['admin', 'mcp', 'raw', 'hex', 'base64', 'base64url', 'header', 'cookie', 'query', 'path', 'template', 'equals', 'prefix', 'contains', 'exists'].includes(s)) {
      return false;
    }
    return true;
  }
  return false;
}

function parseCatalog(errors) {
  const code = fs.readFileSync(I18N_FILE, 'utf8');
  const sf = ts.createSourceFile(I18N_FILE, code, ts.ScriptTarget.Latest, true, ts.ScriptKind.TSX);

  const catalogs = { EN_MESSAGES: null, ZH_MESSAGES: null };

  function extractObjectEntries(objNode, name) {
    const map = new Map();
    for (const prop of objNode.properties) {
      if (!ts.isPropertyAssignment(prop)) continue;
      let key;
      if (ts.isStringLiteral(prop.name) || ts.isNoSubstitutionTemplateLiteral(prop.name)) {
        key = prop.name.text;
      } else {
        errors.push(`src/lib/i18n.tsx:${getLine(sf, prop)} ${name} uses non-literal key`);
        continue;
      }
      if (map.has(key)) {
        errors.push(`src/lib/i18n.tsx:${getLine(sf, prop)} duplicate key "${key}" in ${name}`);
      }
      if (ts.isStringLiteral(prop.initializer) || ts.isNoSubstitutionTemplateLiteral(prop.initializer)) {
        const val = prop.initializer.text;
        if (!val.trim()) {
          errors.push(`src/lib/i18n.tsx:${getLine(sf, prop)} empty translation for "${key}" in ${name}`);
        }
        map.set(key, { value: val, line: getLine(sf, prop) });
      } else {
        errors.push(`src/lib/i18n.tsx:${getLine(sf, prop)} non-string value for "${key}" in ${name}`);
      }
    }
    return map;
  }

  function unwrapObject(expr) {
    if (!expr) return null;
    if (ts.isAsExpression(expr) || ts.isSatisfiesExpression(expr) || ts.isParenthesizedExpression(expr)) {
      return unwrapObject(expr.expression);
    }
    return ts.isObjectLiteralExpression(expr) ? expr : null;
  }

  function visit(node) {
    if (ts.isVariableDeclaration(node) && ts.isIdentifier(node.name)) {
      const name = node.name.text;
      if (name === 'EN_MESSAGES' || name === 'ZH_MESSAGES') {
        const obj = unwrapObject(node.initializer);
        if (obj) {
          catalogs[name] = extractObjectEntries(obj, name);
        }
      }
    }
    ts.forEachChild(node, visit);
  }
  visit(sf);

  if (!catalogs.EN_MESSAGES || !catalogs.ZH_MESSAGES) {
    errors.push('src/lib/i18n.tsx: failed to locate EN_MESSAGES and ZH_MESSAGES object literals');
    return { en: new Map(), zh: new Map() };
  }

  const en = catalogs.EN_MESSAGES;
  const zh = catalogs.ZH_MESSAGES;

  for (const [key, entry] of en.entries()) {
    if (!zh.has(key)) {
      errors.push(`src/lib/i18n.tsx:${entry.line} key "${key}" exists in EN_MESSAGES but is missing from ZH_MESSAGES`);
      continue;
    }
    const enParams = extractPlaceholders(entry.value);
    const zhEntry = zh.get(key);
    const zhParams = extractPlaceholders(zhEntry.value);
    for (const p of enParams) {
      if (!zhParams.has(p)) {
        errors.push(`src/lib/i18n.tsx:${zhEntry.line} key "${key}" in ZH_MESSAGES is missing placeholder {${p}}`);
      }
    }
    for (const p of zhParams) {
      if (!enParams.has(p)) {
        errors.push(`src/lib/i18n.tsx:${zhEntry.line} key "${key}" in ZH_MESSAGES has extra placeholder {${p}}`);
      }
    }
  }

  for (const [key, entry] of zh.entries()) {
    if (!en.has(key)) {
      errors.push(`src/lib/i18n.tsx:${entry.line} key "${key}" exists in ZH_MESSAGES but is missing from EN_MESSAGES`);
    }
  }

  return { en, zh };
}

function checkExpressionForHardcodedText(expr, sf, rel, contextLabel, errors) {
  if (!expr) return;
  if (ts.isCallExpression(expr)) {
    const callee = expr.expression.getText(sf);
    if (callee === 't' || callee.endsWith('.t') || callee === 'formatErrorHint') {
      return;
    }
  }
  if (ts.isBinaryExpression(expr)) {
    // Only inspect the value side of logical expressions (cond && "text") or comparison branches not inside condition
    if (
      expr.operatorToken.kind === ts.SyntaxKind.EqualsEqualsEqualsToken ||
      expr.operatorToken.kind === ts.SyntaxKind.ExclamationEqualsEqualsToken ||
      expr.operatorToken.kind === ts.SyntaxKind.EqualsEqualsToken ||
      expr.operatorToken.kind === ts.SyntaxKind.ExclamationEqualsToken
    ) {
      return;
    }
  }
  if (ts.isConditionalExpression(expr)) {
    // Skip condition, inspect both rendered branches.
    checkExpressionForHardcodedText(expr.whenTrue, sf, rel, contextLabel, errors);
    checkExpressionForHardcodedText(expr.whenFalse, sf, rel, contextLabel, errors);
    return;
  }
  if (ts.isStringLiteral(expr) || ts.isNoSubstitutionTemplateLiteral(expr)) {
    if (!isTechnicalLiteral(expr.text)) {
      errors.push(`${rel}:${getLine(sf, expr)} hardcoded visible text in ${contextLabel}: ${JSON.stringify(expr.text)}`);
    }
    return;
  }
  if (ts.isTemplateExpression(expr)) {
    const staticText = [expr.head.text, ...expr.templateSpans.map((s) => s.literal.text)].join(' ');
    const preview = expr.head.text + expr.templateSpans.map((s) => '${...}' + s.literal.text).join('');
    if (/[A-Za-z]{2,}/.test(staticText) && !isTechnicalLiteral(preview)) {
      errors.push(`${rel}:${getLine(sf, expr)} hardcoded visible template in ${contextLabel}: ${JSON.stringify(preview)}`);
    }
    return;
  }
  ts.forEachChild(expr, (child) => checkExpressionForHardcodedText(child, sf, rel, contextLabel, errors));
}

function checkFile(filePath, catalogKeys, errors) {
  const rel = relPath(filePath);
  const code = fs.readFileSync(filePath, 'utf8');
  const kind = filePath.endsWith('.tsx') ? ts.ScriptKind.TSX : ts.ScriptKind.TS;
  const sf = ts.createSourceFile(filePath, code, ts.ScriptTarget.Latest, true, kind);
  const isUiPrimitive = rel.startsWith('src/components/ui/') && rel !== 'src/components/ui/sidebar.tsx' && rel !== 'src/components/ui/spinner.tsx';

  function visit(node) {
    // 1. Validate t('...') keys exist in catalog
    if (ts.isCallExpression(node)) {
      const callee = node.expression.getText(sf);
      if ((callee === 't' || callee.endsWith('.t')) && node.arguments.length >= 1) {
        const arg0 = node.arguments[0];
        if (ts.isStringLiteral(arg0) || ts.isNoSubstitutionTemplateLiteral(arg0)) {
          if (!catalogKeys.has(arg0.text)) {
            errors.push(`${rel}:${getLine(sf, arg0)} unknown i18n key "${arg0.text}"`);
          }
        }
      }

      // 2. Disallow hardcoded visible strings in pushToast(...)
      if (callee === 'pushToast' && node.arguments.length >= 1) {
        checkExpressionForHardcodedText(node.arguments[0], sf, rel, 'pushToast()', errors);
      }
    }

    // 3. Disallow inline locale === 'zh' / isZh copy branching outside allowlist
    if (!LOCALE_BRANCH_ALLOWLIST.has(filePath)) {
      if (ts.isVariableDeclaration(node) && ts.isIdentifier(node.name) && node.name.text === 'isZh') {
        errors.push(`${rel}:${getLine(sf, node)} inline "isZh" branching is forbidden; move localized copy into src/lib/i18n.tsx`);
      }
      if (ts.isConditionalExpression(node)) {
        const condText = node.condition.getText(sf);
        if (/\blocale\s*===?\s*['"](?:zh|en)['"]/.test(condText) || /\bisZh\b/.test(condText)) {
          errors.push(`${rel}:${getLine(sf, node)} inline locale ternary is forbidden; use t(...) from src/lib/i18n.tsx`);
        }
      }
    }

    if (filePath !== I18N_FILE && !isUiPrimitive) {
      // 4. Disallow hardcoded visible text in JSX text nodes
      if (ts.isJsxText(node)) {
        const txt = node.getText(sf).replace(/\s+/g, ' ').trim();
        if (txt && !isTechnicalLiteral(txt)) {
          errors.push(`${rel}:${getLine(sf, node)} hardcoded JSX text: ${JSON.stringify(txt)}`);
        }
      }

      // 5. Disallow hardcoded visible text in title / aria-label / placeholder / alt attributes
      if (ts.isJsxAttribute(node)) {
        const attrName = node.name.getText(sf);
        if (CHECK_ATTRS.has(attrName) && node.initializer) {
          if (ts.isStringLiteral(node.initializer)) {
            if (!isTechnicalLiteral(node.initializer.text)) {
              errors.push(`${rel}:${getLine(sf, node)} hardcoded attribute ${attrName}=${JSON.stringify(node.initializer.text)}`);
            }
          } else if (ts.isJsxExpression(node.initializer) && node.initializer.expression) {
            checkExpressionForHardcodedText(
              node.initializer.expression,
              sf,
              rel,
              `attribute ${attrName}`,
              errors
            );
          }
        }
      }
    }

    ts.forEachChild(node, visit);
  }

  visit(sf);
}

const errors = [];
const { en } = parseCatalog(errors);

for (const file of walkSourceFiles(SRC_DIR).sort()) {
  checkFile(file, en, errors);
}

if (errors.length > 0) {
  console.error(`i18n check failed with ${errors.length} issue(s):`);
  for (const err of errors) {
    console.error(`  - ${err}`);
  }
  process.exit(1);
}

console.log(`i18n check passed (${en.size} EN/ZH keys verified, 0 hardcoded visible text violations).`);
