import type { I18nKey } from './i18n';

export const OPSEC_WARNING_EVENT = 'noone:opsec-warning';
export const OPSEC_STATUS_CHANGED_EVENT = 'noone:opsec-status-changed';

export const OPSEC_OPERATION_LABEL_KEYS: Record<string, I18nKey> = {
  'cmd.exec': 'opsec.op_cmd_exec',
  'file.write': 'opsec.op_file_write',
  'file.upload': 'opsec.op_file_upload',
  'file.delete': 'opsec.op_file_delete',
  'file.mkdir': 'opsec.op_file_mkdir',
  'file.rename': 'opsec.op_file_rename',
  'file.setattr': 'opsec.op_file_setattr',
  'file.transfer': 'opsec.op_file_transfer',
  'net.port_scan': 'opsec.op_net_port_scan',
  'net.http_repeater': 'opsec.op_net_http_repeater',
  'java.container.list': 'opsec.op_java_container_list',
  'java.container.remove': 'opsec.op_java_container_remove',
  'privilege.elevate': 'opsec.op_privilege_elevate',
  'privilege.unelevate': 'opsec.op_privilege_unelevate',
  'plugin.load': 'opsec.op_plugin_load',
  'plugin.unload': 'opsec.op_plugin_unload',
  'plugin.exec': 'opsec.op_plugin_exec',
};

export interface OpsecWarningDetail {
  operation: string;
}

/**
 * Returns the NO OPSEC operation named by the backend response headers, or
 * null when the response carries no OPSEC warning.
 */
export function opsecWarningOperationFromResponse(res: Response): string | null {
  if (res.headers.get('X-NoOne-OPSEC') !== 'no-opsec') return null;
  return res.headers.get('X-NoOne-OPSEC-Operation')?.trim() || 'unknown';
}

/** Dispatch a global, explicit NO OPSEC warning for a flagged API response. */
export function notifyOpsecResponse(res: Response): void {
  const operation = opsecWarningOperationFromResponse(res);
  if (!operation || typeof window === 'undefined') return;
  window.dispatchEvent(
    new CustomEvent<OpsecWarningDetail>(OPSEC_WARNING_EVENT, { detail: { operation } })
  );
}
