'use strict';

const readline = require('readline');
const pluginPath = process.argv[2];
const plugin = require(pluginPath);

function b64(value) {
  return Buffer.from(String(value == null ? '' : value), 'utf8').toString('base64');
}

function valueText(value) {
  if (value === undefined || value === null) return '';
  if (Buffer.isBuffer(value)) return value.toString('utf8');
  if (typeof value === 'object') return JSON.stringify(value);
  return String(value);
}

const rl = readline.createInterface({ input: process.stdin, crlfDelay: Infinity });

(async () => {
  for await (const rawLine of rl) {
    const line = rawLine.trimEnd();
    if (line === 'CLOSE') {
      try {
        plugin.close();
        process.stdout.write('RESULT\tok=' + b64('1') + '\n');
      } catch (err) {
        process.stdout.write('RUNNER_ERROR\tmessage=' + b64(err && err.stack ? err.stack : err) + '\n');
      }
      continue;
    }
    if (!line.startsWith('RUN\t')) continue;
    try {
      const parts = line.split('\t');
      const args = {};
      for (let i = 1; i < parts.length; i++) {
        const colon = parts[i].indexOf(':');
        if (colon < 0) continue;
        const key = Buffer.from(parts[i].slice(0, colon), 'base64').toString('utf8');
        const val = Buffer.from(parts[i].slice(colon + 1), 'base64').toString('utf8');
        args[key] = val;
      }
      const result = await plugin.exec(args);
      const fields = ['RESULT'];
      if (result && typeof result === 'object') {
        for (const [key, value] of Object.entries(result)) {
          fields.push(b64(key) + ':' + b64(valueText(value)));
        }
      }
      process.stdout.write(fields.join('\t') + '\n');
    } catch (err) {
      process.stdout.write('RUNNER_ERROR\tmessage=' + b64(err && err.stack ? err.stack : err) + '\n');
    }
  }
})();
