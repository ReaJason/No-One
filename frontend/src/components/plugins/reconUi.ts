import type { I18nKey } from '@/lib/i18n';
import type { ReconBuildErrorCode } from '@/lib/recon';
import type { ReconAction } from '@/types';

export const RECON_ACTION_ORDER: readonly ReconAction[] = [
  'dns_bulk',
  'dns_query',
  'tcp_probe',
  'icmp_probe',
  'udp_probe',
  'smb_probe',
  'netbios_probe',
  'oxid_probe',
  'ms17_probe',
];

export const RECON_ACTION_LABEL_KEY: Record<ReconAction, I18nKey> = {
  dns_bulk: 'plugins.recon_action_dns_bulk',
  dns_query: 'plugins.recon_action_dns_query',
  tcp_probe: 'plugins.recon_action_tcp_probe',
  icmp_probe: 'plugins.recon_action_icmp_probe',
  udp_probe: 'plugins.recon_action_udp_probe',
  smb_probe: 'plugins.recon_action_smb_probe',
  netbios_probe: 'plugins.recon_action_netbios_probe',
  oxid_probe: 'plugins.recon_action_oxid_probe',
  ms17_probe: 'plugins.recon_action_ms17_probe',
};

export const RECON_BUILD_ERROR_KEY: Record<ReconBuildErrorCode, I18nKey> = {
  invalid_name: 'plugins.recon_err_invalid_name',
  invalid_names: 'plugins.recon_err_invalid_names',
  too_many_names: 'plugins.recon_err_too_many_names',
  invalid_record_type: 'plugins.recon_err_invalid_record_type',
  invalid_server: 'plugins.recon_err_invalid_server',
  invalid_resolver_mode: 'plugins.recon_err_invalid_resolver_mode',
  invalid_host: 'plugins.recon_err_invalid_host',
  invalid_port: 'plugins.recon_err_invalid_port',
  invalid_payload: 'plugins.recon_err_invalid_payload',
  invalid_timeout: 'plugins.recon_err_invalid_timeout',
  invalid_concurrency: 'plugins.recon_err_invalid_concurrency',
  invalid_max_bytes: 'plugins.recon_err_invalid_max_bytes',
  unknown_action: 'plugins.recon_err_unknown_action',
};
