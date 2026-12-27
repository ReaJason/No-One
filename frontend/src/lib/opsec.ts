import type { I18nKey } from './i18n';

export const OPSEC_WARNING_EVENT = 'noone:opsec-warning';
export const OPSEC_STATUS_CHANGED_EVENT = 'noone:opsec-status-changed';
const OPSEC_STATUS_CHANNEL = 'noone:opsec-status';

let opsecStatusChannel: BroadcastChannel | null | undefined;

function getOpsecStatusChannel(): BroadcastChannel | null {
  if (opsecStatusChannel !== undefined) return opsecStatusChannel;
  if (typeof window === 'undefined' || typeof BroadcastChannel === 'undefined') {
    opsecStatusChannel = null;
    return null;
  }
  try {
    const ch = new BroadcastChannel(OPSEC_STATUS_CHANNEL);
    ch.addEventListener('message', (ev: MessageEvent) => {
      if (ev.data && typeof ev.data.enabled === 'boolean') {
        window.dispatchEvent(
          new CustomEvent(OPSEC_STATUS_CHANGED_EVENT, { detail: { enabled: ev.data.enabled } })
        );
      }
    });
    opsecStatusChannel = ch;
  } catch {
    opsecStatusChannel = null;
  }
  return opsecStatusChannel;
}

if (typeof window !== 'undefined') {
  getOpsecStatusChannel();
}

export function notifyOpsecStatusChanged(enabled: boolean): void {
  if (typeof window === 'undefined') return;
  window.dispatchEvent(new CustomEvent(OPSEC_STATUS_CHANGED_EVENT, { detail: { enabled } }));
  const ch = getOpsecStatusChannel();
  if (ch) {
    try {
      // oxlint-disable-next-line unicorn/require-post-message-target-origin
      ch.postMessage({ enabled });
    } catch {
      // ignore closed channel errors
    }
  }
}

export const OPSEC_OPERATION_LABEL_KEYS: Record<string, I18nKey> = {
  'cmd.exec': 'opsec.op_cmd_exec',
  'cmd.pty': 'opsec.op_cmd_pty',
  'linux.priv_audit': 'opsec.op_linux_priv_audit',
  'file.write': 'opsec.op_file_write',
  'file.upload': 'opsec.op_file_upload',
  'file.delete': 'opsec.op_file_delete',
  'file.mkdir': 'opsec.op_file_mkdir',
  'file.rename': 'opsec.op_file_rename',
  'file.setattr': 'opsec.op_file_setattr',
  'file.transfer': 'opsec.op_file_transfer',
  'net.port_scan': 'opsec.op_net_port_scan',
  'net.procnet': 'opsec.op_net_procnet',
  'net.http_repeater': 'opsec.op_net_http_repeater',
  'net.http_download': 'opsec.op_net_http_download',
  'net.dns_bulk': 'opsec.op_net_dns_bulk',
  'net.dns_query': 'opsec.op_net_dns_query',
  'net.tcp_probe': 'opsec.op_net_tcp_probe',
  'net.icmp_probe': 'opsec.op_net_icmp_probe',
  'net.udp_probe': 'opsec.op_net_udp_probe',
  'net.smb_probe': 'opsec.op_net_smb_probe',
  'net.netbios_probe': 'opsec.op_net_netbios_probe',
  'net.oxid_probe': 'opsec.op_net_oxid_probe',
  'net.ms17_probe': 'opsec.op_net_ms17_probe',
  'transport.upgrade': 'opsec.op_transport_upgrade',
  'java.container.list': 'opsec.op_java_container_list',
  'java.container.remove': 'opsec.op_java_container_remove',
  'dotnet.container.list': 'opsec.op_dotnet_container_list',
  'dotnet.container.remove': 'opsec.op_dotnet_container_remove',
  'dotnet.native.read': 'opsec.op_dotnet_native_read',
  'dotnet.native.payload': 'opsec.op_dotnet_native_payload',
  'dotnet.code_exec.inspect': 'opsec.op_dotnet_code_exec_inspect',
  'dotnet.code_exec.assembly': 'opsec.op_dotnet_code_exec_assembly',
  'dotnet.code_exec.snippet': 'opsec.op_dotnet_code_exec_snippet',
  'dotnet.code_exec.compiler_install': 'opsec.op_dotnet_code_exec_compiler_install',
  'dotnet.code_exec.interop_runtime': 'opsec.op_dotnet_code_exec_interop_runtime',
  'dotnet.code_exec.native_library': 'opsec.op_dotnet_code_exec_native_library',
  'dotnet.code_exec.bundle_load': 'opsec.op_dotnet_code_exec_bundle_load',
  'dotnet.code_exec.bundle_invoke': 'opsec.op_dotnet_code_exec_bundle_invoke',
  'dotnet.code_exec.bundle_unload': 'opsec.op_dotnet_code_exec_bundle_unload',
  'java.code_exec.read': 'opsec.op_java_code_exec_read',
  'java.code_exec.bytecode': 'opsec.op_java_code_exec_bytecode',
  'java.code_exec.snippet': 'opsec.op_java_code_exec_snippet',
  'java.code_exec.jna_runtime': 'opsec.op_java_code_exec_jna_runtime',
  'java.code_exec.native_library': 'opsec.op_java_code_exec_native_library',
  'java.code_exec.jar_load': 'opsec.op_java_code_exec_jar_load',
  'java.code_exec.jar_invoke': 'opsec.op_java_code_exec_jar_invoke',
  'java.code_exec.jar_unload': 'opsec.op_java_code_exec_jar_unload',
  'java.code_exec.native_payload': 'opsec.op_java_code_exec_native_payload',
  'java.code_exec.native_bof': 'opsec.op_java_code_exec_native_bof',
  'java.code_exec.instrument': 'opsec.op_java_code_exec_instrument',
  'java.code_exec.secrets_read': 'opsec.op_java_code_exec_secrets_read',
  'java.code_exec.redis_read': 'opsec.op_java_code_exec_redis_read',
  'java.code_exec.redis_exec': 'opsec.op_java_code_exec_redis_exec',
  'java.inspector.read': 'opsec.op_java_inspector_read',
  'java.inspector.thread_interrupt': 'opsec.op_java_inspector_thread_interrupt',
  'java.inspector.heap_histogram': 'opsec.op_java_inspector_heap_histogram',
  'java.inspector.heap_dump': 'opsec.op_java_inspector_heap_dump',
  'privilege.elevate': 'opsec.op_privilege_elevate',
  'privilege.unelevate': 'opsec.op_privilege_unelevate',
  'plugin.load': 'opsec.op_plugin_load',
  'plugin.unload': 'opsec.op_plugin_unload',
  'plugin.exec': 'opsec.op_plugin_exec',
  'db.query': 'opsec.op_db_query',
  'db.exec': 'opsec.op_db_exec',
  'tunnel.policy': 'opsec.op.tunnel_policy',
  'tunnel.proxy': 'opsec.op.tunnel_proxy',
  'tunnel.reverse': 'opsec.op.tunnel_reverse',
};

export const OPSEC_OPERATION_WARNING_KEYS: Record<string, I18nKey> = {
  'cmd.exec': 'opsec.op_cmd_exec_desc',
  'cmd.pty': 'opsec.op_cmd_pty_desc',
  'linux.priv_audit': 'opsec.op_linux_priv_audit_desc',
  'file.write': 'opsec.op_file_write_desc',
  'file.upload': 'opsec.op_file_upload_desc',
  'file.delete': 'opsec.op_file_delete_desc',
  'file.mkdir': 'opsec.op_file_mkdir_desc',
  'file.rename': 'opsec.op_file_rename_desc',
  'file.setattr': 'opsec.op_file_setattr_desc',
  'file.transfer': 'opsec.op_file_transfer_desc',
  'net.port_scan': 'opsec.op_net_port_scan_desc',
  'net.procnet': 'opsec.op_net_procnet_desc',
  'net.http_repeater': 'opsec.op_net_http_repeater_desc',
  'net.http_download': 'opsec.op_net_http_download_desc',
  'net.dns_bulk': 'opsec.op_net_dns_bulk_desc',
  'net.dns_query': 'opsec.op_net_dns_query_desc',
  'net.tcp_probe': 'opsec.op_net_tcp_probe_desc',
  'net.icmp_probe': 'opsec.op_net_icmp_probe_desc',
  'net.udp_probe': 'opsec.op_net_udp_probe_desc',
  'net.smb_probe': 'opsec.op_net_smb_probe_desc',
  'net.netbios_probe': 'opsec.op_net_netbios_probe_desc',
  'net.oxid_probe': 'opsec.op_net_oxid_probe_desc',
  'net.ms17_probe': 'opsec.op_net_ms17_probe_desc',
  'transport.upgrade': 'opsec.op_transport_upgrade_desc',
  'java.container.list': 'opsec.op_java_container_list_desc',
  'java.container.remove': 'opsec.op_java_container_remove_desc',
  'dotnet.container.list': 'opsec.op_dotnet_container_list_desc',
  'dotnet.container.remove': 'opsec.op_dotnet_container_remove_desc',
  'dotnet.native.read': 'opsec.op_dotnet_native_read_desc',
  'dotnet.native.payload': 'opsec.op_dotnet_native_payload_desc',
  'dotnet.code_exec.inspect': 'opsec.op_dotnet_code_exec_inspect_desc',
  'dotnet.code_exec.assembly': 'opsec.op_dotnet_code_exec_assembly_desc',
  'dotnet.code_exec.snippet': 'opsec.op_dotnet_code_exec_snippet_desc',
  'dotnet.code_exec.compiler_install': 'opsec.op_dotnet_code_exec_compiler_install_desc',
  'dotnet.code_exec.interop_runtime': 'opsec.op_dotnet_code_exec_interop_runtime_desc',
  'dotnet.code_exec.native_library': 'opsec.op_dotnet_code_exec_native_library_desc',
  'dotnet.code_exec.bundle_load': 'opsec.op_dotnet_code_exec_bundle_load_desc',
  'dotnet.code_exec.bundle_invoke': 'opsec.op_dotnet_code_exec_bundle_invoke_desc',
  'dotnet.code_exec.bundle_unload': 'opsec.op_dotnet_code_exec_bundle_unload_desc',
  'java.code_exec.read': 'opsec.op_java_code_exec_read_desc',
  'java.code_exec.bytecode': 'opsec.op_java_code_exec_bytecode_desc',
  'java.code_exec.snippet': 'opsec.op_java_code_exec_snippet_desc',
  'java.code_exec.jna_runtime': 'opsec.op_java_code_exec_jna_runtime_desc',
  'java.code_exec.native_library': 'opsec.op_java_code_exec_native_library_desc',
  'java.code_exec.jar_load': 'opsec.op_java_code_exec_jar_load_desc',
  'java.code_exec.jar_invoke': 'opsec.op_java_code_exec_jar_invoke_desc',
  'java.code_exec.jar_unload': 'opsec.op_java_code_exec_jar_unload_desc',
  'java.code_exec.native_payload': 'opsec.op_java_code_exec_native_payload_desc',
  'java.code_exec.native_bof': 'opsec.op_java_code_exec_native_bof_desc',
  'java.code_exec.instrument': 'opsec.op_java_code_exec_instrument_desc',
  'java.code_exec.secrets_read': 'opsec.op_java_code_exec_secrets_read_desc',
  'java.code_exec.redis_read': 'opsec.op_java_code_exec_redis_read_desc',
  'java.code_exec.redis_exec': 'opsec.op_java_code_exec_redis_exec_desc',
  'java.inspector.read': 'opsec.op_java_inspector_read_desc',
  'java.inspector.thread_interrupt': 'opsec.op_java_inspector_thread_interrupt_desc',
  'java.inspector.heap_histogram': 'opsec.op_java_inspector_heap_histogram_desc',
  'java.inspector.heap_dump': 'opsec.op_java_inspector_heap_dump_desc',
  'privilege.elevate': 'opsec.op_privilege_elevate_desc',
  'privilege.unelevate': 'opsec.op_privilege_unelevate_desc',
  'plugin.load': 'opsec.op_plugin_load_desc',
  'plugin.unload': 'opsec.op_plugin_unload_desc',
  'plugin.exec': 'opsec.op_plugin_exec_desc',
  'db.query': 'opsec.op_db_query_desc',
  'db.exec': 'opsec.op_db_exec_desc',
  'tunnel.policy': 'opsec.warn.tunnel_policy',
  'tunnel.proxy': 'opsec.warn.tunnel_proxy',
  'tunnel.reverse': 'opsec.warn.tunnel_reverse',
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
