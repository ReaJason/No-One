'use strict';

/**
 * Node.js 16+ P0 Plugin & Diagnostic Verifier against Go-generated plugin_fixture_node.json.
 */
const fs = require('fs');
const path = require('path');
const { NoOneConnector } = require('../../../internal/assets/dist/NoOneConnector.js');

const fixturePath = process.argv[2] || path.join(__dirname, '..', 'testdata', 'plugin_fixture_node.json');
const outPath = process.argv[3] || path.join(__dirname, '..', 'testdata', 'plugin_out_node.json');

const fix = JSON.parse(fs.readFileSync(fixturePath, 'utf8'));
const psk = Buffer.from(fix.psk_hex, 'hex');
const nowUnix = fix.timestamp_unix >>> 0;

const node = new NoOneConnector(psk);
const responses = {};
for (const step of fix.steps) {
  const req = Buffer.from(step.wire_hex, 'hex');
  const resp = node.handleInboundFrame(req, nowUnix);
  if (resp === null) {
    throw new Error('Connector returned null for step ' + step.name);
  }
  responses[step.name] = resp.toString('hex');
}

const out = {
  runtime_name: 'Node.js ' + process.version + ' (single-file vm sandbox)',
  responses,
};
fs.writeFileSync(outPath, JSON.stringify(out, null, 2));
console.log('Verified P0 plugin suite on Node.js ' + process.version + ' (' + fix.steps.length + ' steps)');
