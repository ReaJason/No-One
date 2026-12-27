import test from 'node:test';
import assert from 'node:assert/strict';

import {
  OPSEC_OPERATION_LABEL_KEYS,
  OPSEC_OPERATION_WARNING_KEYS,
  opsecWarningOperationFromResponse,
} from './opsec.ts';

test('reads NO OPSEC operation from response headers', () => {
  const flagged = new Response('{}', {
    headers: { 'X-NoOne-OPSEC': 'no-opsec', 'X-NoOne-OPSEC-Operation': 'cmd.exec' },
  });
  assert.equal(opsecWarningOperationFromResponse(flagged), 'cmd.exec');
  const unflagged = new Response('{}');
  assert.equal(opsecWarningOperationFromResponse(unflagged), null);
  const missingOperation = new Response('{}', { headers: { 'X-NoOne-OPSEC': 'no-opsec' } });
  assert.equal(opsecWarningOperationFromResponse(missingOperation), 'unknown');
});

test('OPSEC label and warning key maps cover identical operation IDs without duplicate keys', () => {
  const labelIDs = Object.keys(OPSEC_OPERATION_LABEL_KEYS).sort();
  const warningIDs = Object.keys(OPSEC_OPERATION_WARNING_KEYS).sort();
  assert.deepEqual(warningIDs, labelIDs);

  const labelKeys = Object.values(OPSEC_OPERATION_LABEL_KEYS);
  const warningKeys = Object.values(OPSEC_OPERATION_WARNING_KEYS);
  assert.equal(new Set(labelKeys).size, labelKeys.length);
  assert.equal(new Set(warningKeys).size, warningKeys.length);
  assert.equal(OPSEC_OPERATION_LABEL_KEYS['net.tcp_probe'], 'opsec.op_net_tcp_probe');
  assert.equal(OPSEC_OPERATION_LABEL_KEYS['net.icmp_probe'], 'opsec.op_net_icmp_probe');
  assert.equal(OPSEC_OPERATION_WARNING_KEYS['net.tcp_probe'], 'opsec.op_net_tcp_probe_desc');
  assert.equal(OPSEC_OPERATION_WARNING_KEYS['net.icmp_probe'], 'opsec.op_net_icmp_probe_desc');
  assert.equal(
    OPSEC_OPERATION_LABEL_KEYS['java.code_exec.native_bof'],
    'opsec.op_java_code_exec_native_bof'
  );
  assert.equal(OPSEC_OPERATION_LABEL_KEYS['cmd.pty'], 'opsec.op_cmd_pty');
  assert.equal(OPSEC_OPERATION_LABEL_KEYS['linux.priv_audit'], 'opsec.op_linux_priv_audit');
  assert.equal(OPSEC_OPERATION_LABEL_KEYS['tunnel.reverse'], 'opsec.op.tunnel_reverse');
  assert.equal(OPSEC_OPERATION_WARNING_KEYS['tunnel.reverse'], 'opsec.warn.tunnel_reverse');
});
