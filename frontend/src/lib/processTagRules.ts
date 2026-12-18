import type { I18nKey, TranslateFn } from '@/lib/i18n';

export type ProcessTagCategory =
  | 'hids'
  | 'tool'
  | 'suspicious'
  | 'remote'
  | 'service'
  | 'ops'
  | 'runtime'
  | 'custom';

export type ProcessTagTone = 'danger' | 'warn' | 'info' | 'success' | 'purple' | 'neutral';

export interface ProcessTagRule {
  id: string;
  label: string;
  pattern: string;
  category: ProcessTagCategory;
  tone: ProcessTagTone;
  caseSensitive: boolean;
  enabled: boolean;
  builtin?: boolean;
}

export interface CompiledProcessTagRule {
  rule: ProcessTagRule;
  regex: RegExp;
}

export interface ProcessTagMatchTarget {
  name?: string;
  command?: string;
}

export const PROCESS_TAG_RULES_STORAGE_KEY = 'noone-process-tag-rules';

export const PROCESS_TAG_CATEGORIES: readonly ProcessTagCategory[] = [
  'hids',
  'tool',
  'suspicious',
  'remote',
  'service',
  'ops',
  'runtime',
  'custom',
] as const;

export const PROCESS_TAG_TONES: readonly ProcessTagTone[] = [
  'danger',
  'warn',
  'info',
  'success',
  'purple',
  'neutral',
] as const;

const TONE_PRIORITY: Record<ProcessTagTone, number> = {
  danger: 0,
  warn: 1,
  purple: 2,
  info: 3,
  success: 4,
  neutral: 5,
};

const HIDS_PATTERN =
  '(?:^|[\\s/\\\\])(?:' +
  // Cloud & domestic HIDS / AV
  'AliYunDun\\w*|aegis|YDService|YDLive|BaradAgent|barad_agent|sgagent\\w*|yunjing\\w*|titanagent\\w*|' +
  'qaxsafe\\w*|tianqing|qaxbrowserhelper|edr_agent\\w*|edr_monitor\\w*|safedog\\w*|' +
  '360tray|360sd|360rp|zhudongfangyu|qhactivedefense|qqpcrtp|qqpctray|' +
  'hipstray|hipsdaemon|usysdiag|kxetray|kxescore|kxecenter|ravmond|ravtask|' +
  // Windows Defender / Sysmon / Security Center
  'msmpeng|mpdefendercore\\w*|defendersessionhelper|defenderaiplatformhost|mpcmdrun|nissrv|' +
  'mssense|senseir|securityhealthservice|securityhealthsystray|sysmon(?:64)?|' +
  // Enterprise EDR / XDR / AV
  'csfalcon\\w*|falcon-sensor\\w*|falconctl|sentinel(?:agent|servicehost|staticengine|helper|one\\w*)|' +
  'cytool|cytray|cyserver|cyuserserver|cysandbox|cyveraservice|cyveraconsole|cyreport|' +
  'tlaworker|tlaservice|twdservice|cortex-xdr-payload|xdrhealth|' +
  'carbonblack|cbdefense|cbsensor|cbdaemon|repmgr|reputils|cybereason\\w*|xagt|taniumclient|' +
  'mcshield|mfemms|masvc|mfevtps|mfeesp|mfefw|mfehcs|mfeatp|mfetp|mfeensppl|mfemactl|mfeconsole|' +
  'macmnsvc|macompatsvc|mctray|fcags?(?:wd)?|dlpsensor|edpa|auditmanagerservice|xclient\\w*|' +
  'sophos\\w*|savservice|sedservice|sspservice|mcsagent|mcsclient|hmpalert\\w*|hitmanpro\\w*|' +
  'avp(?:ui)?|kavfs|ekrn|egui(?:proxy)?|eraagent|avastsvc|avastui|aswidsagent|avgnt|avguard|' +
  'ccsvchst|rtvscan|ntrtscan|tmlisten|coreserviceshell|tmccsf|psanhost|vsserv|bdagent|bdservicehost|' +
  'cylancesvc|cylanceui|mbamservice|mbamtray|zsaservice|zsatray|threatsonar\\w*|intimesec\\w*|' +
  // Elastic / Vuln / Linux HIDS / IDS
  'elastic-endpoint|elastic-otel-collector|elastic-agent\\w*|qualysagent|qualys-cloud-agent|ir_agent|' +
  'wazuh\\w*|osqueryd|auditd|clamd|clamscan|freshclam|rkhunter|snort|suricata|zeek|nessusd|fail2ban-server' +
  ')(?:\\.exe)?(?:[\\s./\\\\:]|$)';

const SECURITY_TOOLS_PATTERN =
  '(?:^|[\\s/\\\\])(?:' +
  'nmap\\w*|zenmap|masscan|hydra|hashcat|mimikatz\\w*|psexec\\w*|psexesvc\\w*|rubeus|sharphound|seatbelt|' +
  'crackmapexec|netexec|nxc|fscan\\w*|nuclei\\w*|ffuf|gobuster|feroxbuster|dirsearch|wfuzz|' +
  'antsword|behinder|godzilla|sliver(?:-server|-client)?|evil-winrm\\w*|certipy\\w*|' +
  'pchunter|ida(?:64)?|idat64|x64dbg|x32dbg|ollydbg|dnspy|wireshark|tshark|dumpcap|tcpdump|fiddler' +
  ')(?:\\.exe)?(?:[\\s./\\\\:]|$)|' +
  '(?:^|[\\s/\\\\"\'-])(?:burpsuite|burp\\s+suite|sqlmap|msfconsole|msfvenom|metasploit|cobaltstrike|bloodhound|secretsdump|responder|mitmproxy|mitmweb)(?:[\\s._/-]|$)';

const SUSPICIOUS_PATTERN =
  '(?:nc(?:at)?|socat)\\b.*(?:-e\\b|/bin/(?:ba)?sh)|/dev/tcp/|bash\\s+-i\\b|' +
  'python[23]?\\s+-c\\s+.*(?:socket|pty)|xmrig|minerd|kinsing|kdevtmpfsi|' +
  '(?:curl|wget)\\b.*\\|\\s*(?:ba)?sh\\b|' +
  'certutil(?:\\.exe)?\\s+.*(?:-urlcache|-decode)|mshta(?:\\.exe)?\\s+https?://|' +
  'powershell(?:\\.exe)?\\s+.*(?:-enc(?:odedcommand)?\\b|downloadstring)|' +
  '\\.(?:pdf|doc|docx|xls|xlsx|txt|jpg|png|zip)\\.(?:exe|scr|com)\\b|\\.(?:exe|scr|com)\\.(?:exe|scr|com)\\b';

const TUNNEL_PATTERN =
  '(?:^|[\\s/\\\\])(?:\\./)?(?:' +
  'frpc|frps|frpmgr|ngrok\\w*|cloudflared|chisel\\w*|nps|npc|gost|proxifier|proxychains\\w*|' +
  'v2ray\\w*|xray(?:-core)?\\w*|clash\\w*' +
  ')(?:\\.exe)?(?:[\\s./\\\\:]|$)';

const REMOTE_PATTERN =
  '(?:^|[\\s/\\\\])(?:' +
  'teamviewer\\w*|lmiguardian\\w*|logmein\\w*|sunlogin\\w*|awesun\\w*|todesk\\w*|anydesk\\w*|rustdesk\\w*|' +
  'mstsc|rdpclip|rdpinit|xrdp\\w*|wsmprovhost|winvnc|tvnserver|uvnc_service|vncserver|' +
  'wfica32|wfcrun32|selfserviceplugin|dwrcs|dwrcst|cmrcservice|sshd|dropbear\\w*' +
  ')(?:\\.exe)?(?:[\\s./\\\\:]|$)';

const VPN_PATTERN =
  '(?:^|[\\s/\\\\])(?:' +
  'vpnagent|vpnui|csc_ui|globalprotect|pangpa|pangps|forticlient|fortisslvpndaemon|fortivpn|fortitray|' +
  'easyconnect|atrust(?:tray)?|openvpn\\w*|agent_ovpnconnect\\w*|ovpnhelper_service\\w*|' +
  'tailscale\\w*|zerotier\\w*|pulsesecureservice|pulseui|pulsetray|charon(?:-svc)?|xl2tpd|openconnect|' +
  'hamachi\\w*|snwlvpn' +
  ')(?:\\.exe)?(?:[\\s./\\\\:]|$)';

const CLOUD_PATTERN =
  '(?:^|[\\s/\\\\])(?:' +
  'AliYunDun\\w*|aliyun-service\\w*|aliyun_assist\\w*|assist_daemon|aegis|' +
  'barad_agent\\w*|BaradAgent|sgagent\\w*|yunjing\\w*|tat_agent\\w*|YDService|YDLive|' +
  'hostguard\\w*|uniagent\\w*|amazon-ssm-agent|ssm-agent-worker|waagent|walinuxagent|google_guest_agent' +
  ')(?:\\.exe)?(?:[\\s./\\\\:]|$)';

const WEB_PATTERN =
  '(?:^|[\\s/\\\\])(?:' +
  'nginx\\w*|httpd|apache2|w3wp|iisexpress|wmsvc|inetinfo|tomcat\\w*|caddy|lighttpd|' +
  'haproxy|traefik|envoy|varnishd|gunicorn|uwsgi|puma|gitea|gitlab-runner\\w*' +
  ')(?:\\.exe)?(?:[\\s./\\\\:]|$)';

const DATABASE_PATTERN =
  '(?:^|[\\s/\\\\])(?:' +
  'sqlservr|sqlagent|sqlbrowser|sqlwriter|msdtssrvr|msmdsrv|mysqld(?:_safe)?|mariadbd|' +
  'postgres\\w*|redis-server|mongod|mongos|oracle|tnslsnr|ora_\\w+|memcached|' +
  'influxd|clickhouse\\w*|tidb\\w*|tikv\\w*|etcd|consul\\w*' +
  ')(?:\\.exe)?(?:[\\s./\\\\:]|$)';

const CONTAINER_PATTERN =
  '(?:^|[\\s/\\\\])(?:' +
  'dockerd|docker-proxy|docker(?:-containerd)?|containerd\\w*|runc|podman|' +
  'kubelet|kube-proxy|kube-apiserver|kube-controller\\w*|kube-scheduler|k3s\\w*|calico\\w*|flanneld|cilium\\w*' +
  ')(?:\\.exe)?(?:[\\s./\\\\:]|$)';

const MAIL_FILE_PATTERN =
  '(?:^|[\\s/\\\\])(?:' +
  'microsoft\\.exchange\\w*|msexchange\\w*|edgetransport|umservice|umworkerprocess|dovecot\\w*|exim\\w*|' +
  'qmgr|pickup|postdrop|smbd|nmbd|winbindd|nfsd\\w*|rpcbind|vsftpd|proftpd|pure-ftpd\\w*' +
  ')(?:\\.exe)?(?:[\\s./\\\\:]|$)';

const MIDDLEWARE_PATTERN =
  '(?:^|[\\s/\\\\])(?:rabbitmq\\w*|kafka\\w*|zookeeper\\w*|beam\\.smp)(?:\\.exe)?(?:[\\s:]|$)';

const OPS_PATTERN =
  '(?:^|[\\s/\\\\])(?:' +
  'zabbix\\w*|nagios\\w*|nrpe\\w*|node_exporter|mysqld_exporter|redis_exporter|prometheus\\w*|grafana\\w*|' +
  'telegraf|collectd|netdata|datadog\\w*|filebeat|metricbeat|auditbeat|packetbeat|graylog-sidecar\\w*|' +
  'ccmexec|osqueryd|glpi-agent\\w*|fusioninventory-agent\\w*|nxlog|supervisord|monit|pm2\\w*|' +
  'salt-minion\\w*|salt-master\\w*|puppet\\w*|chef-client\\w*|ansible\\w*|cockpit\\w*|bt-panel\\w*|bt-task\\w*|1panel\\w*' +
  ')(?:\\.exe)?(?:[\\s./\\\\:]|$)';

const VM_PATTERN =
  '(?:^|[\\s/\\\\])(?:' +
  'vmtoolsd|vmtools|vm3dservice|vgauthservice|vmware-vmx|vmwaretray|vmwareuser|vmrc|vmware-remotemks|' +
  'vboxservice|vboxsvc|virtualboxvm|qemu-system\\w*|qemu-ga|vmmem|vmwp|vmms|vmcompute|wslhost|libvirtd|lxd|lxcfs' +
  ')(?:\\.exe)?(?:[\\s./\\\\:]|$)';

export const DEFAULT_PROCESS_TAG_RULES: readonly ProcessTagRule[] = [
  {
    id: 'builtin-hids',
    label: 'HIDS / EDR',
    pattern: HIDS_PATTERN,
    category: 'hids',
    tone: 'purple',
    caseSensitive: false,
    enabled: true,
    builtin: true,
  },
  {
    id: 'builtin-suspicious',
    label: 'Suspicious',
    pattern: SUSPICIOUS_PATTERN,
    category: 'suspicious',
    tone: 'danger',
    caseSensitive: false,
    enabled: true,
    builtin: true,
  },
  {
    id: 'builtin-security-tools',
    label: 'Security Tools',
    pattern: SECURITY_TOOLS_PATTERN,
    category: 'tool',
    tone: 'warn',
    caseSensitive: false,
    enabled: true,
    builtin: true,
  },
  {
    id: 'builtin-tunnel',
    label: 'Tunnel / Proxy',
    pattern: TUNNEL_PATTERN,
    category: 'remote',
    tone: 'warn',
    caseSensitive: false,
    enabled: true,
    builtin: true,
  },
  {
    id: 'builtin-remote',
    label: 'Remote Control',
    pattern: REMOTE_PATTERN,
    category: 'remote',
    tone: 'warn',
    caseSensitive: false,
    enabled: true,
    builtin: true,
  },
  {
    id: 'builtin-vpn',
    label: 'VPN / Zero Trust',
    pattern: VPN_PATTERN,
    category: 'remote',
    tone: 'info',
    caseSensitive: false,
    enabled: true,
    builtin: true,
  },
  {
    id: 'builtin-cloud',
    label: 'Cloud Agent',
    pattern: CLOUD_PATTERN,
    category: 'ops',
    tone: 'info',
    caseSensitive: false,
    enabled: true,
    builtin: true,
  },
  {
    id: 'builtin-web',
    label: 'Web Server',
    pattern: WEB_PATTERN,
    category: 'service',
    tone: 'success',
    caseSensitive: false,
    enabled: true,
    builtin: true,
  },
  {
    id: 'builtin-database',
    label: 'Database',
    pattern: DATABASE_PATTERN,
    category: 'service',
    tone: 'info',
    caseSensitive: false,
    enabled: true,
    builtin: true,
  },
  {
    id: 'builtin-container',
    label: 'Container / K8s',
    pattern: CONTAINER_PATTERN,
    category: 'service',
    tone: 'purple',
    caseSensitive: false,
    enabled: true,
    builtin: true,
  },
  {
    id: 'builtin-mail-file',
    label: 'Mail / File Share',
    pattern: MAIL_FILE_PATTERN,
    category: 'service',
    tone: 'neutral',
    caseSensitive: false,
    enabled: true,
    builtin: true,
  },
  {
    id: 'builtin-middleware',
    label: 'Middleware / MQ',
    pattern: MIDDLEWARE_PATTERN,
    category: 'service',
    tone: 'purple',
    caseSensitive: false,
    enabled: true,
    builtin: true,
  },
  {
    id: 'builtin-ops',
    label: 'Ops / Monitor',
    pattern: OPS_PATTERN,
    category: 'ops',
    tone: 'neutral',
    caseSensitive: false,
    enabled: true,
    builtin: true,
  },
  {
    id: 'builtin-vm',
    label: 'Virtualization',
    pattern: VM_PATTERN,
    category: 'ops',
    tone: 'neutral',
    caseSensitive: false,
    enabled: true,
    builtin: true,
  },
];

// Previous v1 (7-rule) and v2 (19-rule with language runtime presets) built-in preset IDs and patterns,
// used to transparently upgrade untouched defaults.
const LEGACY_V1_DEFAULT_RULES: readonly Pick<ProcessTagRule, 'id' | 'pattern'>[] = [
  {
    id: 'builtin-hids',
    pattern:
      '(?:^|[\\s/\\\\])(?:AliYunDun\\w*|aegis|YDService|YDLive|BaradAgent|sgagent|tat_agent|titanagent|qaxsafe|edr_agent|edr_monitor|falcon-sensor|osqueryd|wazuh-agent|auditd|sysmon|cbdaemon|sentinelone|qualys-cloud-agent|clamd|rkhunter)(?:[\\s./\\\\]|$)',
  },
  {
    id: 'builtin-suspicious',
    pattern:
      '(?:nc(?:at)?|socat)\\b.*(?:-e\\b|/bin/(?:ba)?sh)|/dev/tcp/|bash\\s+-i\\b|python[23]?\\s+-c\\s+.*(?:socket|pty)|xmrig|minerd|kinsing|kdevtmpfsi|(?:curl|wget)\\b.*\\|\\s*(?:ba)?sh\\b|(?:^|[\\s/\\\\])(?:\\./)?(?:frpc|frps|chisel|nps|npc|gost)(?:\\s|$)',
  },
  {
    id: 'builtin-java',
    pattern: '(?:^|[\\s/\\\\])java(?:\\.exe)?(?:\\s|$)',
  },
  {
    id: 'builtin-php',
    pattern: '(?:^|[\\s/\\\\])php(?:[0-9.]+|-fpm|-cgi)?(?:\\.exe)?(?:\\s|$)',
  },
  {
    id: 'builtin-nodejs',
    pattern: '(?:^|[\\s/\\\\])(?:node|nodejs|deno|bun)(?:\\.exe)?(?:\\s|$)',
  },
  {
    id: 'builtin-python',
    pattern: '(?:^|[\\s/\\\\])python(?:[23](?:\\.[0-9]+)?)?(?:\\.exe)?(?:\\s|$)',
  },
  {
    id: 'builtin-dotnet',
    pattern: '(?:^|[\\s/\\\\])(?:dotnet|w3wp|iisexpress)(?:\\.exe)?(?:\\s|$)',
  },
];

const LEGACY_V2_DEFAULT_RULES: readonly Pick<ProcessTagRule, 'id' | 'pattern'>[] = [
  { id: 'builtin-hids', pattern: HIDS_PATTERN },
  { id: 'builtin-suspicious', pattern: SUSPICIOUS_PATTERN },
  { id: 'builtin-security-tools', pattern: SECURITY_TOOLS_PATTERN },
  { id: 'builtin-tunnel', pattern: TUNNEL_PATTERN },
  { id: 'builtin-remote', pattern: REMOTE_PATTERN },
  { id: 'builtin-vpn', pattern: VPN_PATTERN },
  { id: 'builtin-cloud', pattern: CLOUD_PATTERN },
  { id: 'builtin-web', pattern: WEB_PATTERN },
  { id: 'builtin-database', pattern: DATABASE_PATTERN },
  { id: 'builtin-container', pattern: CONTAINER_PATTERN },
  { id: 'builtin-mail-file', pattern: MAIL_FILE_PATTERN },
  { id: 'builtin-ops', pattern: OPS_PATTERN },
  { id: 'builtin-vm', pattern: VM_PATTERN },
  { id: 'builtin-java', pattern: '(?:^|[\\s/\\\\])java(?:w|ws)?(?:\\.exe)?(?:\\s|$)' },
  {
    id: 'builtin-php',
    pattern: '(?:^|[\\s/\\\\])php(?:[0-9.]+|-fpm|-cgi)?(?:\\.exe)?(?:[\\s:]|$)',
  },
  { id: 'builtin-nodejs', pattern: '(?:^|[\\s/\\\\])(?:node|nodejs|deno|bun)(?:\\.exe)?(?:\\s|$)' },
  {
    id: 'builtin-python',
    pattern: '(?:^|[\\s/\\\\])python(?:[23](?:\\.[0-9]+)?|w)?(?:\\.exe)?(?:\\s|$)',
  },
  {
    id: 'builtin-dotnet',
    pattern: '(?:^|[\\s/\\\\])(?:dotnet|w3wp|iisexpress|smsvchost)(?:\\.exe)?(?:\\s|$)',
  },
  {
    id: 'builtin-middleware',
    pattern:
      '(?:^|[\\s/\\\\])(?:rabbitmq\\w*|kafka\\w*|zookeeper\\w*|beam\\.smp|ruby\\d*|perl\\d*)(?:\\.exe)?(?:[\\s:]|$)',
  },
];

const BUILTIN_RULE_LABEL_KEYS: Record<string, { canonical: string; labelKey: I18nKey }> = {
  'builtin-suspicious': {
    canonical: 'Suspicious',
    labelKey: 'settings.proc_tags_builtin_suspicious',
  },
  'builtin-security-tools': {
    canonical: 'Security Tools',
    labelKey: 'settings.proc_tags_builtin_security_tools',
  },
  'builtin-tunnel': {
    canonical: 'Tunnel / Proxy',
    labelKey: 'settings.proc_tags_builtin_tunnel',
  },
  'builtin-remote': {
    canonical: 'Remote Control',
    labelKey: 'settings.proc_tags_builtin_remote',
  },
  'builtin-vpn': {
    canonical: 'VPN / Zero Trust',
    labelKey: 'settings.proc_tags_builtin_vpn',
  },
  'builtin-cloud': {
    canonical: 'Cloud Agent',
    labelKey: 'settings.proc_tags_builtin_cloud',
  },
  'builtin-web': {
    canonical: 'Web Server',
    labelKey: 'settings.proc_tags_builtin_web',
  },
  'builtin-database': {
    canonical: 'Database',
    labelKey: 'settings.proc_tags_builtin_database',
  },
  'builtin-container': {
    canonical: 'Container / K8s',
    labelKey: 'settings.proc_tags_builtin_container',
  },
  'builtin-mail-file': {
    canonical: 'Mail / File Share',
    labelKey: 'settings.proc_tags_builtin_mail_file',
  },
  'builtin-ops': {
    canonical: 'Ops / Monitor',
    labelKey: 'settings.proc_tags_builtin_ops',
  },
  'builtin-vm': {
    canonical: 'Virtualization',
    labelKey: 'settings.proc_tags_builtin_vm',
  },
  'builtin-middleware': {
    canonical: 'Middleware / MQ',
    labelKey: 'settings.proc_tags_builtin_middleware',
  },
};

export function formatProcessTagRuleLabel(
  rule: Pick<ProcessTagRule, 'id' | 'label' | 'builtin'>,
  t: TranslateFn
): string {
  const builtin = BUILTIN_RULE_LABEL_KEYS[rule.id];
  if (rule.builtin !== false && builtin && rule.label.trim() === builtin.canonical) {
    return t(builtin.labelKey);
  }
  return rule.label;
}

export function cloneDefaultProcessTagRules(): ProcessTagRule[] {
  return DEFAULT_PROCESS_TAG_RULES.map((rule) => ({ ...rule }));
}

export function createProcessTagRuleId(): string {
  if (typeof crypto !== 'undefined' && typeof crypto.randomUUID === 'function') {
    return `proc-tag-${crypto.randomUUID().slice(0, 8)}`;
  }
  return `proc-tag-${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 6)}`;
}

export function validateProcessTagPattern(
  pattern: string,
  caseSensitive = false
): { valid: true; regex: RegExp } | { valid: false; error: string } {
  const trimmed = pattern.trim();
  if (!trimmed) {
    return { valid: false, error: 'empty_pattern' };
  }
  try {
    const regex = new RegExp(trimmed, caseSensitive ? '' : 'i');
    return { valid: true, regex };
  } catch (err) {
    return { valid: false, error: err instanceof Error ? err.message : String(err) };
  }
}

function isValidCategory(value: unknown): value is ProcessTagCategory {
  return (
    value === 'hids' ||
    value === 'tool' ||
    value === 'suspicious' ||
    value === 'remote' ||
    value === 'service' ||
    value === 'ops' ||
    value === 'runtime' ||
    value === 'custom'
  );
}

function isValidTone(value: unknown): value is ProcessTagTone {
  return (
    value === 'danger' ||
    value === 'warn' ||
    value === 'info' ||
    value === 'success' ||
    value === 'purple' ||
    value === 'neutral'
  );
}

function matchesLegacyPreset(
  rules: readonly ProcessTagRule[],
  preset: readonly Pick<ProcessTagRule, 'id' | 'pattern'>[]
): boolean {
  if (rules.length !== preset.length) return false;
  for (let i = 0; i < rules.length; i++) {
    const a = rules[i];
    const b = preset[i];
    if (a.id !== b.id || a.pattern !== b.pattern || !a.enabled || a.caseSensitive) {
      return false;
    }
  }
  return true;
}

export function isLegacyDefaultProcessTagRules(rules: readonly ProcessTagRule[]): boolean {
  return (
    matchesLegacyPreset(rules, LEGACY_V1_DEFAULT_RULES) ||
    matchesLegacyPreset(rules, LEGACY_V2_DEFAULT_RULES)
  );
}

export function normalizeProcessTagRules(raw: unknown): ProcessTagRule[] {
  if (!Array.isArray(raw)) {
    return cloneDefaultProcessTagRules();
  }
  const seen = new Set<string>();
  const out: ProcessTagRule[] = [];
  for (let i = 0; i < raw.length; i++) {
    const item = raw[i];
    if (!item || typeof item !== 'object') continue;
    const rec = item as Partial<ProcessTagRule>;
    const label = typeof rec.label === 'string' ? rec.label.trim() : '';
    const pattern = typeof rec.pattern === 'string' ? rec.pattern.trim() : '';
    if (!label || !pattern) continue;
    let id = typeof rec.id === 'string' ? rec.id.trim() : '';
    if (!id || seen.has(id)) {
      id = `proc-tag-${i + 1}`;
    }
    seen.add(id);
    out.push({
      id,
      label: label.slice(0, 40),
      pattern,
      category: isValidCategory(rec.category) ? rec.category : 'custom',
      tone: isValidTone(rec.tone) ? rec.tone : 'info',
      caseSensitive: Boolean(rec.caseSensitive),
      enabled: rec.enabled !== false,
      builtin: rec.builtin === true ? true : undefined,
    });
  }
  return out;
}

export function loadProcessTagRules(): ProcessTagRule[] {
  try {
    const raw = localStorage.getItem(PROCESS_TAG_RULES_STORAGE_KEY);
    if (raw === null) return cloneDefaultProcessTagRules();
    const parsed = normalizeProcessTagRules(JSON.parse(raw));
    if (isLegacyDefaultProcessTagRules(parsed)) {
      return cloneDefaultProcessTagRules();
    }
    return parsed;
  } catch {
    return cloneDefaultProcessTagRules();
  }
}

export function saveProcessTagRules(rules: ProcessTagRule[]): ProcessTagRule[] {
  const normalized = normalizeProcessTagRules(rules);
  try {
    localStorage.setItem(PROCESS_TAG_RULES_STORAGE_KEY, JSON.stringify(normalized));
  } catch {
    // ignore storage errors
  }
  return normalized;
}

export function isDefaultProcessTagRules(rules: readonly ProcessTagRule[]): boolean {
  if (rules.length !== DEFAULT_PROCESS_TAG_RULES.length) return false;
  for (let i = 0; i < rules.length; i++) {
    const a = rules[i];
    const b = DEFAULT_PROCESS_TAG_RULES[i];
    if (
      a.id !== b.id ||
      a.label !== b.label ||
      a.pattern !== b.pattern ||
      a.category !== b.category ||
      a.tone !== b.tone ||
      a.caseSensitive !== b.caseSensitive ||
      a.enabled !== b.enabled
    ) {
      return false;
    }
  }
  return true;
}

export function compareProcessTagPriority(a: ProcessTagRule, b: ProcessTagRule): number {
  const pa = TONE_PRIORITY[a.tone] ?? 99;
  const pb = TONE_PRIORITY[b.tone] ?? 99;
  if (pa !== pb) return pa - pb;
  return a.label.localeCompare(b.label);
}

export function compileProcessTagRules(rules: readonly ProcessTagRule[]): CompiledProcessTagRule[] {
  const compiled: CompiledProcessTagRule[] = [];
  for (const rule of rules) {
    if (!rule.enabled) continue;
    const res = validateProcessTagPattern(rule.pattern, rule.caseSensitive);
    if (res.valid) {
      compiled.push({ rule, regex: res.regex });
    }
  }
  compiled.sort((a, b) => compareProcessTagPriority(a.rule, b.rule));
  return compiled;
}

export function buildProcessMatchText(target: ProcessTagMatchTarget): string {
  const name = target.name?.trim() || '';
  const cmd = target.command?.trim() || '';
  if (name && cmd && name !== cmd) {
    return `${name} ${cmd}`;
  }
  return cmd || name;
}

export function matchProcessTags(
  target: ProcessTagMatchTarget,
  compiledRules: readonly CompiledProcessTagRule[]
): ProcessTagRule[] {
  if (compiledRules.length === 0) return [];
  const haystack = buildProcessMatchText(target);
  if (!haystack) return [];
  const matched: ProcessTagRule[] = [];
  for (const entry of compiledRules) {
    if (entry.regex.test(haystack)) {
      matched.push(entry.rule);
    }
  }
  return matched;
}

export interface ProcessTagMatchDetail {
  rule: ProcessTagRule;
  matchedText: string;
}

export function matchProcessTagDetails(
  target: ProcessTagMatchTarget,
  compiledRules: readonly CompiledProcessTagRule[]
): ProcessTagMatchDetail[] {
  if (compiledRules.length === 0) return [];
  const haystack = buildProcessMatchText(target);
  if (!haystack) return [];
  const matched: ProcessTagMatchDetail[] = [];
  for (const entry of compiledRules) {
    const m = entry.regex.exec(haystack);
    if (m) {
      const raw = (m[0] ?? '').trim();
      const matchedText = raw.length > 120 ? `${raw.slice(0, 117)}...` : raw;
      matched.push({ rule: entry.rule, matchedText });
    }
  }
  return matched;
}

export function processTagBadgeClass(tone: ProcessTagTone): string {
  switch (tone) {
    case 'danger':
      return 'border-destructive/35 bg-destructive/10 text-red-800 dark:border-destructive/40 dark:bg-destructive/15 dark:text-red-300';
    case 'warn':
      return 'border-status-warn/35 bg-status-warn/12 text-amber-800 dark:border-status-warn/40 dark:bg-status-warn/15 dark:text-amber-300';
    case 'info':
      return 'border-primary/35 bg-primary/10 text-sky-800 dark:border-primary/40 dark:bg-primary/15 dark:text-sky-300';
    case 'success':
      return 'border-status-ok/35 bg-status-ok/10 text-emerald-800 dark:border-status-ok/40 dark:bg-status-ok/15 dark:text-emerald-300';
    case 'purple':
      return 'border-violet-500/35 bg-violet-500/10 text-violet-700 dark:border-violet-400/40 dark:bg-violet-500/15 dark:text-violet-300';
    default:
      return 'border-border bg-muted/70 text-foreground/80 dark:text-muted-foreground';
  }
}

export function processTagDotClass(tone: ProcessTagTone): string {
  switch (tone) {
    case 'danger':
      return 'bg-destructive';
    case 'warn':
      return 'bg-status-warn';
    case 'info':
      return 'bg-primary';
    case 'success':
      return 'bg-status-ok';
    case 'purple':
      return 'bg-violet-500';
    default:
      return 'bg-muted-foreground';
  }
}

export function processTagRowAccentClass(
  tags: readonly ProcessTagRule[],
  heuristicSeverity?: 'high' | 'warn' | null
): string {
  const topTone = tags[0]?.tone;
  if (topTone === 'danger' || heuristicSeverity === 'high') {
    return 'bg-destructive/[0.06] hover:bg-destructive/[0.1]';
  }
  if (topTone === 'warn' || heuristicSeverity === 'warn') {
    return 'bg-status-warn/[0.07] hover:bg-status-warn/[0.11]';
  }
  if (topTone === 'purple') {
    return 'bg-violet-500/[0.06] hover:bg-violet-500/[0.1]';
  }
  return '';
}
